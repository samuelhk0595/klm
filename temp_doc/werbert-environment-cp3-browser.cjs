/* Authorized Codemob CP3 authoring probe. No run, ticket, or work actions. */
const fs = require('fs');
const path = require('path');
const crypto = require('crypto');
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright');
const origin = new URL(process.env.BASE_URL || 'http://127.0.0.1:18080').origin;
const factory = '4afb4ae414fd8aa51b47f93c0bb11b00';
const api = `/api/v1/foreman/factories/${factory}/blueprint`;
const expectedRevision = '067f0042e38c9b6a73269f83fe56477a607e66978f22a9437bfdc321e134efea';
const entryId = 'a89b1419-a4b3-40cf-b7e4-ddd30a57aa85';
const instructions = 'Select the captured environment named CP2 runtime 20261209 mixed and explain the match.';
const model = 'openai-codex/gpt-6.1-sol';
const output = process.env.OUTPUT_DIR || path.join(process.cwd(), 'environment-cp3-evidence');
const results = { origin, factory, started: new Date().toISOString(), passed: [], failed: [], untested: [], observations: {}, pageErrors: [], getFailures: [], abortedGets: [], consoleErrors: [], blockedPresence: 0, artifacts: [] };
let browser, context, page, original, currentPhase = '', submitted = [];

function canonical(value) {
  if (Array.isArray(value)) return value.map(canonical);
  if (value && typeof value === 'object') {
    if (value.mode === 'fixed' && value.environment_id === undefined) value = { ...value, environment_id: '' };
    if (value.mode === 'agent') {
      value = { ...value };
      for (const key of ['instructions', 'harness', 'model', 'effort']) if (value[key] === undefined) value[key] = '';
    }
    return Object.fromEntries(Object.keys(value).sort().map(k => [k, canonical(value[k])]));
  }
  return value;
}
function same(a, b) { return JSON.stringify(canonical(a)) === JSON.stringify(canonical(b)); }
function assert(value, message) { if (!value) throw new Error(message); }
function persist() { fs.writeFileSync(path.join(output, 'results.json'), JSON.stringify(results, null, 2)); }
function pass(label, data) { results.passed.push({ label, ...(data || {}) }); persist(); }
function file(name, data) { fs.writeFileSync(path.join(output, name), data); if (!results.artifacts.includes(name)) results.artifacts.push(name); persist(); }
function event(kind, data) {
  fs.appendFileSync(path.join(output, 'mutations.jsonl'), JSON.stringify({ time: new Date().toISOString(), kind, ...data }) + '\n');
  if (!results.artifacts.includes('mutations.jsonl')) results.artifacts.push('mutations.jsonl');
  persist();
}
function safeUrl(url) { const u = new URL(url); return `${u.origin}${u.pathname}`; }
async function screenshot(name) { await page.screenshot({ path: path.join(output, name), fullPage: true }); if (!results.artifacts.includes(name)) results.artifacts.push(name); persist(); }
async function getBlueprint() {
  const response = await context.request.get(`${origin}${api}`);
  assert(response.ok(), `Blueprint GET HTTP ${response.status()}`);
  const data = await response.json();
  assert(data.blueprint?.definition && data.blueprint.revision, 'Malformed Blueprint GET');
  return data.blueprint;
}
async function pollDefinition(definition, label) {
  const until = Date.now() + 30000;
  let observed;
  while (Date.now() < until) {
    observed = await getBlueprint();
    if (same(observed.definition, definition)) return observed;
    await new Promise(resolve => setTimeout(resolve, 500));
  }
  throw new Error(`Timed out waiting for ${label}; latest revision ${observed?.revision}`);
}
async function openEntry() {
  const node = page.locator(`.react-flow__node[data-id="${entryId}"]`);
  await node.waitFor({ state: 'visible', timeout: 30000 });
  await node.click();
  const panel = page.getByLabel('Blueprint inspector', { exact: true });
  await panel.waitFor({ state: 'visible', timeout: 30000 });
  const section = panel.getByLabel('Entry point environment', { exact: true });
  await section.waitFor({ state: 'visible', timeout: 15000 });
  return section;
}
async function reloadEntry() { await page.reload({ waitUntil: 'domcontentloaded' }); return openEntry(); }
async function option(select, value, label) {
  await select.waitFor({ state: 'visible', timeout: 30000 });
  // Wait for real catalog data, and refuse to synthesize an option.
  const until = Date.now() + 30000;
  let found = false;
  while (Date.now() < until) {
    found = await select.evaluate((el, wanted) => el.tagName === 'SELECT' && Array.from(el.options).some(item => item.value === wanted && !item.disabled), value);
    if (found) break;
    await new Promise(resolve => setTimeout(resolve, 300));
  }
  assert(found, `${label} catalog did not provide enabled option ${value}`);
  await select.selectOption(value);
}
async function save(phase) {
  currentPhase = phase;
  const button = page.getByRole('button', { name: 'Save', exact: true });
  await button.waitFor({ state: 'visible', timeout: 15000 });
  const [response] = await Promise.all([
    page.waitForResponse(r => r.request().method() === 'PUT' && new URL(r.url()).pathname === api, { timeout: 30000 }),
    button.click({ timeout: 15000 })
  ]);
  const text = await response.text();
  event('ui-response', { phase, status: response.status(), body: text.slice(0, 5000) });
  assert(response.ok(), `${phase} save HTTP ${response.status()}: ${text.slice(0, 1000)}`);
  const request = response.request().postDataJSON();
  assert(request.definition && request.operation_id, `${phase} request missing definition or operation ID`);
  const published = await pollDefinition(request.definition, `${phase} publication`);
  const captured = submitted.find(item => item.body.operation_id === request.operation_id);
  if (captured) captured.published = true;
  await page.locator('.bp-save-state:visible').filter({ hasText: /^\s*Saved\s*$/i }).first().waitFor({ state: 'visible', timeout: 30000 });
  results.observations[phase] = { revision: published.revision, valid: published.valid, diagnostics: published.diagnostics, definition: published.definition, operation_id: request.operation_id };
  persist();
  return { request, published };
}
async function diagnostics() {
  const dom = await page.evaluate(() => ({ url: location.href, body: document.body.innerText.slice(0, 30000), controls: Array.from(document.querySelectorAll('button,input,select,textarea,[role="dialog"]')).map(el => ({ tag: el.tagName, role: el.getAttribute('role'), label: el.getAttribute('aria-label'), text: (el.innerText || '').slice(0, 300), value: el.type === 'password' ? '[redacted]' : el.value, disabled: !!el.disabled })).slice(0, 250) }));
  file('ui-diagnostics.json', JSON.stringify(dom, null, 2));
}

(async () => {
  fs.mkdirSync(output, { recursive: true });
  persist();
  try {
    browser = await chromium.launch({ channel: 'msedge', headless: true });
    context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
    await context.route('**/*', async route => {
      const req = route.request();
      if (req.method() === 'POST' && /\/presence(?:\/|\?|$)/i.test(req.url())) { results.blockedPresence++; return route.fulfill({ status: 204, body: '' }); }
      return route.continue();
    });
    page = await context.newPage();
    page.on('pageerror', error => results.pageErrors.push(error.message));
    page.on('console', message => { if (message.type() === 'error') results.consoleErrors.push(message.text().slice(0, 1000)); });
    page.on('response', response => { if (response.request().method() === 'GET' && response.status() >= 400) results.getFailures.push({ url: safeUrl(response.url()), status: response.status() }); });
    page.on('requestfailed', request => {
      if (request.method() !== 'GET') return;
      const failure = { url: safeUrl(request.url()), error: request.failure()?.errorText };
      if (/ERR_ABORTED|NS_BINDING_ABORTED/i.test(failure.error || '')) results.abortedGets.push(failure); else results.getFailures.push(failure);
    });
    page.on('request', request => {
      if (request.method() !== 'PUT' || new URL(request.url()).pathname !== api) return;
      try { const body = request.postDataJSON(); submitted.push({ phase: currentPhase, definition: body.definition, body }); event('ui-request', { phase: currentPhase, url: safeUrl(request.url()), body }); }
      catch (error) { results.failed.push({ step: 'record request', error: error.message }); persist(); }
    });

    original = await getBlueprint();
    file('original-blueprint.json', JSON.stringify(original, null, 2));
    assert(original.revision === expectedRevision && original.definition.schema_version === 1, 'Original Blueprint revision/schema differs; refusing to edit');
    results.observations.original = { id: original.id, revision: original.revision };
    await page.goto(`${origin}/foreman#/factory/${factory}/blueprint`, { waitUntil: 'domcontentloaded' });
    let section = await openEntry();
    await section.getByText('Legacy workspace', { exact: true }).waitFor({ state: 'visible', timeout: 15000 });
    await section.getByRole('button', { name: 'Configure environment', exact: true }).click();
    await section.getByLabel('Selection', { exact: true }).selectOption('agent');
    const incomplete = await save('incompleteAgent');
    assert(incomplete.published.definition.schema_version === 2, 'Incomplete agent draft was not schema 2');
    assert(Array.isArray(incomplete.published.diagnostics) && incomplete.published.diagnostics.length > 0, 'Incomplete agent draft has no diagnostics');
    section = await reloadEntry();
    assert(await section.getByLabel('Selection', { exact: true }).inputValue() === 'agent', 'Reload lost agent selection');
    for (const label of ['Selection instructions', 'Harness']) await section.getByLabel(label, { exact: true }).waitFor({ state: 'visible', timeout: 15000 });
    assert(!(await section.getByText('Invalid', { exact: true }).isVisible()), 'Incomplete agent controls show Invalid');
    await screenshot('desktop-incomplete-agent.png');
    pass('Incomplete agent draft saved, diagnosed and reloaded without Invalid text', { revision: incomplete.published.revision, diagnostics: incomplete.published.diagnostics });

    const prompt = section.getByLabel('Selection instructions', { exact: true });
    await prompt.fill(instructions);
    await option(section.getByLabel('Harness', { exact: true }), 'pi', 'Harness');
    await option(section.getByLabel('Model', { exact: true }), model, 'Model');
    await option(section.getByLabel('Effort', { exact: true }), 'high', 'Effort');
    const complete = await save('completeAgent');
    assert(complete.published.id === original.id && complete.published.definition.schema_version === 2, 'Agent save changed identity or schema');
    section = await reloadEntry();
    assert(await section.getByLabel('Selection', { exact: true }).inputValue() === 'agent', 'Reload lost agent selection');
    assert(await section.getByLabel('Selection instructions', { exact: true }).inputValue() === instructions, 'Reload lost instructions');
    for (const [label, value] of [['Harness', 'pi'], ['Model', model], ['Effort', 'high']]) {
      const control = section.getByLabel(label, { exact: true });
      await control.waitFor({ state: 'visible', timeout: 30000 });
      const deadline = Date.now() + 30000;
      while (Date.now() < deadline && await control.inputValue() !== value) await new Promise(resolve => setTimeout(resolve, 300));
      assert(await control.inputValue() === value, `Reload lost ${label}: expected ${value}`);
    }
    await screenshot('desktop-complete-agent.png');
    pass('Complete agent configuration saved and reloaded', { revision: complete.published.revision });

    event('replay-request', { url: `${origin}${api}`, body: complete.request });
    const replay = await context.request.put(`${origin}${api}`, { data: complete.request, headers: { Origin: origin, 'X-Foreman-Intent': '1' } });
    const text = await replay.text();
    event('replay-response', { status: replay.status(), body: text.slice(0, 5000) });
    assert(replay.ok(), `Replay HTTP ${replay.status()}: ${text.slice(0, 1000)}`);
    const replayed = await pollDefinition(complete.request.definition, 'replay');
    assert(replayed.id === complete.published.id && replayed.revision === complete.published.revision, 'Replay changed Blueprint identity or revision');
    pass('Same-operation replay preserved identity and revision');

    await page.setViewportSize({ width: 390, height: 844 });
    await section.getByLabel('Selection instructions', { exact: true }).scrollIntoViewIfNeeded();
    await screenshot('mobile-agent-inspector.png');
    const layout = await page.evaluate(() => ({ scrollWidth: document.documentElement.scrollWidth, clientWidth: document.documentElement.clientWidth }));
    results.observations.mobileWidth = layout;
    assert(layout.scrollWidth <= layout.clientWidth, `Mobile document overflow: ${JSON.stringify(layout)}`);
    for (const label of ['Selection instructions', 'Harness', 'Model', 'Effort']) {
      const control = section.getByLabel(label, { exact: true });
      await control.scrollIntoViewIfNeeded();
      assert(await control.isVisible(), `Mobile ${label} is not visible after scrolling`);
    }
    pass('Mobile agent controls are scroll-visible without document overflow');
  } catch (error) {
    results.failed.push({ step: currentPhase || 'setup or navigation', error: error.stack || String(error) });
    results.untested.push('Remaining checks after probe stopped');
    if (page) { try { await screenshot('failure.png'); } catch (_) {} try { await diagnostics(); } catch (_) {} }
  } finally {
    if (original && context && submitted.length) {
      try {
        // A timed-out request may still publish; settle before deciding whether to restore.
        const pending = submitted[submitted.length - 1];
        if (!pending.published) {
          const deadline = Date.now() + 30000;
          let settled = false;
          while (Date.now() < deadline) {
            const observed = await getBlueprint();
            if (same(observed.definition, pending.definition)) { settled = true; break; }
            const lookup = await context.request.get(`${origin}/api/v1/foreman/factories/${factory}/operations/${encodeURIComponent(pending.body.operation_id)}`);
            if (lookup.ok()) {
              const operation = await lookup.json();
              if (['failed', 'rejected', 'conflict'].includes(operation.state || operation.operation?.state)) { settled = true; break; }
            }
            await new Promise(resolve => setTimeout(resolve, 500));
          }
          assert(settled, 'Last UI mutation did not settle within 30 seconds; manual recovery required');
        }
        const current = await getBlueprint();
        if (same(current.definition, original.definition)) results.observations.restore = { status: 'already original', revision: current.revision };
        else if (!submitted.some(item => same(item.definition, current.definition))) {
          results.observations.restore = { status: 'refused', revision: current.revision, reason: 'Current definition is not one of this probe’s submitted versions' };
          results.failed.push({ step: 'restore', error: 'Refused to overwrite unknown concurrent definition; manual recovery required' });
        } else {
          const body = { operation_id: crypto.randomUUID(), expected_revision: current.revision, definition: original.definition };
          event('restore-request', { url: `${origin}${api}`, body });
          const response = await context.request.put(`${origin}${api}`, { data: body, headers: { Origin: origin, 'X-Foreman-Intent': '1' } });
          const text = await response.text();
          event('restore-response', { status: response.status(), body: text.slice(0, 5000) });
          assert(response.ok(), `Restore HTTP ${response.status()}: ${text.slice(0, 1000)}`);
          const restored = await pollDefinition(original.definition, 'original restoration');
          assert(restored.id === original.id, 'Restored Blueprint ID differs from original');
          results.observations.restore = { status: 'restored original definition', id: restored.id, revision: restored.revision };
        }
      } catch (error) { results.failed.push({ step: 'restore', error: error.stack || String(error) }); results.observations.restore = { ...(results.observations.restore || {}), status: 'failed; manual recovery required' }; }
    } else results.observations.restore = { status: 'no UI mutation observed' };
    results.finished = new Date().toISOString();
    persist();
    if (browser) await browser.close();
    console.log(JSON.stringify(results, null, 2));
    if (results.failed.length || results.pageErrors.length || results.getFailures.length) process.exitCode = 1;
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
