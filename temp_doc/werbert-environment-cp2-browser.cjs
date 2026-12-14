/* Authorized Codemob CP2 authoring probe. Never starts work or edits other definitions. */
const fs = require('fs');
const path = require('path');
const crypto = require('crypto');
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright');
const origin = new URL(process.env.BASE_URL || 'http://127.0.0.1:18080').origin;
const factory = '4afb4ae414fd8aa51b47f93c0bb11b00';
const api = `/api/v1/foreman/factories/${factory}/blueprint`;
const expectedRevision = '067f0042e38c9b6a73269f83fe56477a607e66978f22a9437bfdc321e134efea';
const entryId = 'a89b1419-a4b3-40cf-b7e4-ddd30a57aa85';
const environmentId = '151ba46f52c9f7b1b627611a47c3086c';
const output = process.env.OUTPUT_DIR || path.join(process.cwd(), 'environment-cp2-evidence');
const results = { origin, factory, started: new Date().toISOString(), passed: [], failed: [], untested: [], observations: {}, pageErrors: [], getFailures: [], abortedGets: [], consoleErrors: [], blockedPresence: 0, artifacts: [] };
let browser, context, page, original, latest, currentPhase = '', submitted = [];

function canonical(value) {
  if (Array.isArray(value)) return value.map(canonical);
  if (value && typeof value === 'object') {
    if (value.mode === 'fixed' && value.environment_id === undefined) value = { ...value, environment_id: '' };
    return Object.fromEntries(Object.keys(value).sort().map(k => [k, canonical(value[k])]));
  }
  return value;
}
function same(a, b) { return JSON.stringify(canonical(a)) === JSON.stringify(canonical(b)); }
function assert(value, message) { if (!value) throw new Error(message); }
function pass(label, extra) { results.passed.push({ label, ...(extra || {}) }); persist(); }
function persist() { fs.writeFileSync(path.join(output, 'results.json'), JSON.stringify(results, null, 2)); }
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
async function inspector() {
  const panel = page.getByLabel('Blueprint inspector', { exact: true });
  await panel.waitFor({ state: 'visible', timeout: 30000 });
  return panel;
}
async function openEntry() {
  await page.locator(`.react-flow__node[data-id="${entryId}"]`).waitFor({ state: 'visible', timeout: 30000 });
  await page.locator(`.react-flow__node[data-id="${entryId}"]`).click();
  const panel = await inspector();
  const section = panel.getByLabel('Entry point environment', { exact: true });
  await section.waitFor({ state: 'visible', timeout: 15000 });
  return { panel, section };
}
async function reloadEntry() {
  await page.reload({ waitUntil: 'domcontentloaded' });
  return openEntry();
}
async function save(phase) {
  currentPhase = phase;
  const saveButton = page.getByRole('button', { name: 'Save', exact: true });
  await saveButton.waitFor({ state: 'visible', timeout: 15000 });
  const [response] = await Promise.all([
    page.waitForResponse(r => r.request().method() === 'PUT' && new URL(r.url()).pathname === api, { timeout: 30000 }),
    saveButton.click({ timeout: 15000 })
  ]);
  const text = await response.text();
  event('ui-response', { phase, status: response.status(), body: text.slice(0, 5000) });
  assert(response.ok(), `${phase} save HTTP ${response.status()}: ${text.slice(0, 1000)}`);
  const request = response.request().postDataJSON();
  assert(request.definition && request.operation_id, `${phase} request missing definition or operation ID`);
  latest = await pollDefinition(request.definition, `${phase} publication`);
  const captured = submitted.find(item => item.body.operation_id === request.operation_id);
  if (captured) captured.published = true;
  const state = page.locator('.bp-save-state:visible').filter({ hasText: /^\s*Saved\s*$/i });
  await state.first().waitFor({ state: 'visible', timeout: 30000 });
  results.observations[phase] = { revision: latest.revision, valid: latest.valid, diagnostics: latest.diagnostics, definition: latest.definition, operation_id: request.operation_id };
  persist();
  return { request, published: latest };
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
      try {
        const body = request.postDataJSON();
        submitted.push({ phase: currentPhase, definition: body.definition, body });
        event('ui-request', { phase: currentPhase, url: safeUrl(request.url()), body });
      } catch (error) { results.failed.push({ step: 'record request', error: error.message }); persist(); }
    });

    original = await getBlueprint();
    file('original-blueprint.json', JSON.stringify(original, null, 2));
    assert(original.revision === expectedRevision && original.definition.schema_version === 1, 'Original Blueprint revision/schema differs; refusing to edit');
    results.observations.original = { id: original.id, revision: original.revision };
    await page.goto(`${origin}/foreman#/factory/${factory}/blueprint`, { waitUntil: 'domcontentloaded' });
    let { section } = await openEntry();
    await section.getByText('Legacy workspace', { exact: true }).waitFor({ state: 'visible', timeout: 15000 });
    await screenshot('desktop-legacy-inspector.png');
    pass('Legacy workspace loads in entry inspector');

    await section.getByRole('button', { name: 'Configure environment', exact: true }).click();
    const selection = section.getByLabel('Selection', { exact: true });
    await selection.waitFor({ state: 'visible', timeout: 15000 });
    await selection.selectOption('fixed');
    const environment = section.getByLabel('Environment', { exact: true });
    await environment.selectOption(environmentId);
    assert((await getBlueprint()).revision === original.revision, 'Configuring draft unexpectedly changed persisted revision');
    const fixed = await save('fixed');
    assert(fixed.published.definition.schema_version === 2, 'Fixed adoption did not publish schema 2');
    assert(JSON.stringify(fixed.published.definition).includes(environmentId), 'Fixed definition does not contain selected environment ID');
    assert(fixed.published.id === original.id, 'Blueprint identity changed');
    ({ section } = await reloadEntry());
    assert(await section.locator('select').nth(0).inputValue() === 'fixed', 'Reload lost fixed selection');
    assert(await section.locator('select').nth(1).inputValue() === environmentId, 'Reload lost fixed environment');
    await screenshot('desktop-fixed-inspector.png');
    pass('Fixed environment adoption saved and reloaded', { revision: fixed.published.revision });

    // Replaying exactly the captured operation is safe; no new operation ID is generated.
    event('fixed-replay-request', { url: `${origin}${api}`, body: fixed.request });
    const replay = await context.request.put(`${origin}${api}`, { data: fixed.request, headers: { Origin: origin, 'X-Foreman-Intent': '1' } });
    const replayText = await replay.text();
    event('fixed-replay-response', { status: replay.status(), body: replayText.slice(0, 5000) });
    assert(replay.ok(), `Fixed replay HTTP ${replay.status()}: ${replayText.slice(0, 1000)}`);
    const replayed = await pollDefinition(fixed.request.definition, 'replayed fixed definition');
    assert(replayed.id === fixed.published.id && replayed.revision === fixed.published.revision, 'Replay changed Blueprint identity or revision');
    pass('Fixed save operation replay preserved identity and revision');

    await section.locator('select').nth(0).selectOption('input_match');
    const matched = await save('inputMatch');
    assert(matched.published.definition.schema_version === 2 && JSON.stringify(matched.published.definition).includes('input_match'), 'Input-match selection absent from schema 2 definition');
    ({ section } = await reloadEntry());
    assert(await section.locator('select').nth(0).inputValue() === 'input_match', 'Reload lost input-match selection');
    pass('Input-match selection saved and reloaded', { revision: matched.published.revision });

    await section.locator('select').nth(0).selectOption('fixed');
    await section.locator('select').nth(1).selectOption('');
    const empty = await save('emptyFixed');
    assert(empty.published.definition.schema_version === 2, 'Empty fixed definition was not schema 2');
    assert(Array.isArray(empty.published.diagnostics) && empty.published.diagnostics.length > 0, 'Empty fixed definition has no diagnostics');
    ({ section } = await reloadEntry());
    assert(await section.locator('select').nth(0).inputValue() === 'fixed' && await section.locator('select').nth(1).inputValue() === '', 'Reload lost empty fixed draft');
    pass('Empty fixed selection saved, diagnosed and reloaded', { diagnostics: empty.published.diagnostics });
    await page.setViewportSize({ width: 390, height: 844 });
    await section.waitFor({ state: 'visible', timeout: 15000 });
    await screenshot('mobile-entry-inspector.png');
    const width = await page.evaluate(() => ({ scrollWidth: document.documentElement.scrollWidth, clientWidth: document.documentElement.clientWidth }));
    results.observations.mobileWidth = width;
    assert(width.scrollWidth <= width.clientWidth, `Mobile document overflow: ${JSON.stringify(width)}`);
    pass('Mobile inspector shown without document-level horizontal overflow');

    // Compare every original non-environment node field recursively, preserving IDs and geometry.
    // The exact persisted definitions are retained as artifacts for further inspection.
    const stripEnvironment = value => {
      if (Array.isArray(value)) return value.map(stripEnvironment);
      if (value && typeof value === 'object') return Object.fromEntries(Object.entries(value).filter(([key]) => !/environment/i.test(key) && key !== 'schema_version').map(([key, v]) => [key, stripEnvironment(v)]));
      return value;
    };
    assert(same(stripEnvironment(original.definition), stripEnvironment(empty.published.definition)), 'Non-environment Blueprint structure changed during authoring');
    pass('Non-environment structure, including IDs and geometry, retained');
  } catch (error) {
    results.failed.push({ step: currentPhase || 'setup or navigation', error: error.stack || String(error) });
    results.untested.push('Remaining checks after probe stopped');
    if (page) { try { await screenshot('failure.png'); } catch (_) {} try { await diagnostics(); } catch (_) {} }
  } finally {
    // Restore only if the latest persisted definition is byte-equivalent as JSON
    // to a definition submitted by this probe. Never overwrite a concurrent edit.
    if (original && context && submitted.length) {
      try {
        // A request may still publish after an earlier UI timeout. Settle the
        // last observed operation before deciding whether restoration is safe.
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
              const state = operation.state || operation.operation?.state;
              if (['failed', 'rejected', 'conflict'].includes(state)) { settled = true; break; }
            }
            await new Promise(resolve => setTimeout(resolve, 500));
          }
          assert(settled, 'Last UI mutation did not settle within 30 seconds; manual recovery required');
        }
        const current = await getBlueprint();
        if (same(current.definition, original.definition)) {
          results.observations.restore = { status: 'already original', revision: current.revision };
        } else if (!submitted.some(item => same(item.definition, current.definition))) {
          results.observations.restore = { status: 'refused', revision: current.revision, reason: 'Current definition is not one of this probe’s submitted definitions' };
          results.failed.push({ step: 'restore', error: 'Refused to overwrite an unknown concurrent definition; manual recovery required' });
        } else {
          const body = { operation_id: crypto.randomUUID(), expected_revision: current.revision, definition: original.definition };
          event('restore-request', { url: `${origin}${api}`, body });
          const response = await context.request.put(`${origin}${api}`, { data: body, headers: { Origin: origin, 'X-Foreman-Intent': '1' } });
          const text = await response.text();
          event('restore-response', { status: response.status(), body: text.slice(0, 5000) });
          assert(response.ok(), `Restore HTTP ${response.status()}: ${text.slice(0, 1000)}`);
          const restored = await pollDefinition(original.definition, 'original Blueprint restoration');
          results.observations.restore = { status: 'restored exact original definition', id: restored.id, revision: restored.revision };
          assert(restored.id === original.id, 'Restored Blueprint ID differs from original');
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
