/* Continuation of the authorized Codemob CP1 probe; never creates an environment. */
const fs = require('fs');
const path = require('path');
const crypto = require('crypto');
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright');
const origin = new URL(process.env.BASE_URL || 'http://127.0.0.1:18080').origin;
const factory = '4afb4ae414fd8aa51b47f93c0bb11b00';
const api = `/api/v1/foreman/factories/${factory}`;
const output = process.env.OUTPUT_DIR || path.join(process.cwd(), 'environment-cp1-evidence');
const id = '151ba46f52c9f7b1b627611a47c3086c';
const originalRevision = '1bf53463287ae76828f2457df23d6b83458bdc0581ed7c3c6c1e4e02df82db50';
const operation = '6ea67766-0c0e-4b5e-9f95-cd053c43516b';
const name = 'Environment checkpoint validation';
const editedName = `${name} edited`;
const originalDefinition = { schema_version: 1, name, repositories: [{ path: '.', repository: 'github.com/samuelhk0595/klm', remote: 'origin', branch: 'main' }] };
const results = { origin, factory, started: new Date().toISOString(), priorRunObservations: ['Opened Environments; discovered root origin/main; used editor discovery; no-included-branch submission did not save; create later published successfully (parent-provided evidence).'], passed: [], failed: [], untested: [], observations: {}, pageErrors: [], getFailures: [], consoleErrors: [], blockedPresence: 0, artifacts: [] };
let browser, context, page;
function assert(value, message) { if (!value) throw new Error(message); }
function pass(label, data) { results.passed.push({ label, ...(data || {}) }); }
function saveResults() { fs.writeFileSync(path.join(output, 'results.json'), JSON.stringify(results, null, 2)); }
function recordMutation(kind, data) {
  fs.appendFileSync(path.join(output, 'mutation-requests.jsonl'), JSON.stringify({ time: new Date().toISOString(), kind, ...data }) + '\n');
  if (!results.artifacts.includes('mutation-requests.jsonl')) results.artifacts.push('mutation-requests.jsonl');
  saveResults();
}
function safeUrl(url) { const u = new URL(url); return `${u.origin}${u.pathname}`; }
async function screenshot(file) { await page.screenshot({ path: path.join(output, file), fullPage: true }); results.artifacts.push(file); saveResults(); }
async function inventory() {
  const response = await context.request.get(`${origin}${api}/environments`);
  assert(response.ok(), `Inventory HTTP ${response.status()}`);
  const data = await response.json();
  assert(Array.isArray(data.environments), 'Missing environments inventory');
  return data.environments;
}
async function pollEnvironment(predicate, label) {
  const deadline = Date.now() + 30000;
  let last;
  while (Date.now() < deadline) {
    last = (await inventory()).find(e => e.id === id);
    if (last && predicate(last)) return last;
    await new Promise(resolve => setTimeout(resolve, 500));
  }
  throw new Error(`Timed out waiting for ${label}; last observation: ${JSON.stringify(last)}`);
}
async function unique(locator, description) {
  await locator.first().waitFor({ state: 'visible', timeout: 15000 });
  const visible = [];
  for (let i = 0; i < await locator.count(); i++) if (await locator.nth(i).isVisible()) visible.push(locator.nth(i));
  assert(visible.length === 1, `Expected one visible ${description}, found ${visible.length}`);
  return visible[0];
}
async function snapshotUi() {
  const snapshot = await page.evaluate(() => ({ url: location.href, body: document.body.innerText.slice(0, 30000), controls: Array.from(document.querySelectorAll('button,input,select,textarea,[role="tab"]')).map(el => ({ tag: el.tagName, role: el.getAttribute('role'), type: el.getAttribute('type'), label: el.getAttribute('aria-label'), placeholder: el.getAttribute('placeholder'), text: (el.innerText || '').slice(0, 300), value: el.type === 'password' ? '[redacted]' : el.value, disabled: !!el.disabled })).slice(0, 250) }));
  fs.writeFileSync(path.join(output, 'ui-diagnostics.json'), JSON.stringify(snapshot, null, 2));
  results.artifacts.push('ui-diagnostics.json');
}
async function openTab() {
  await (await unique(page.getByRole('tab', { name: /^environments$/i }).or(page.getByRole('button', { name: /^environments$/i })), 'Environments tab')).click();
}
async function savedUi() {
  await page.getByText('Saving environment…', { exact: true }).waitFor({ state: 'hidden', timeout: 30000 });
  await page.getByText(/^saved$/i, { exact: true }).first().waitFor({ state: 'visible', timeout: 30000 });
}

(async () => {
  fs.mkdirSync(output, { recursive: true });
  saveResults();
  try {
    browser = await chromium.launch({ channel: 'msedge', headless: true });
    context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
    await context.route('**/*', async route => {
      const request = route.request();
      if (request.method() === 'POST' && /\/presence(?:\/|\?|$)/i.test(request.url())) { results.blockedPresence++; return route.fulfill({ status: 204, body: '' }); }
      return route.continue();
    });
    page = await context.newPage();
    page.on('pageerror', error => results.pageErrors.push(error.message));
    page.on('console', message => { if (message.type() === 'error') results.consoleErrors.push(message.text().slice(0, 1000)); });
    page.on('response', response => { if (response.request().method() === 'GET' && response.status() >= 400) results.getFailures.push({ url: safeUrl(response.url()), status: response.status() }); });
    page.on('requestfailed', request => { if (request.method() === 'GET') results.getFailures.push({ url: safeUrl(request.url()), error: request.failure()?.errorText }); });
    page.on('request', request => {
      if (request.method() !== 'PUT' || new URL(request.url()).pathname !== `${api}/environments/${id}`) return;
      try { recordMutation('ui-save', { url: safeUrl(request.url()), body: request.postDataJSON() }); } catch (error) { results.failed.push({ step: 'persist UI request', error: error.message }); }
    });

    const before = await inventory();
    const env = before.find(e => e.id === id);
    assert(env && env.revision === originalRevision && env.definition?.name === name, 'Exact checkpoint environment is missing or changed; refusing to mutate it');
    const repos = env.definition.repositories;
    assert(Array.isArray(repos) && repos.length === 1 && Object.entries(originalDefinition.repositories[0]).every(([key, value]) => repos[0][key] === value), 'Checkpoint repositories differ from expected original; refusing to mutate');
    results.observations.initial = { id, revision: env.revision, definition: env.definition, count: before.length };
    saveResults();

    await page.goto(`${origin}/foreman#/factory/${factory}/settings`, { waitUntil: 'domcontentloaded' });
    await openTab();
    await (await unique(page.getByRole('button', { name, exact: true }), 'checkpoint environment')).click();
    const field = await unique(page.getByLabel('Name', { exact: true }), 'name field');
    const branch = await unique(page.getByLabel('Branch for .', { exact: true }), 'root branch select');
    assert(await field.inputValue() === name && await branch.inputValue() === 'main', 'Loaded editor did not show saved name and main');
    await screenshot('desktop-editor.png');
    pass('Opened exact saved environment with name and main branch');

    const replayBody = { operation_id: operation, definition: originalDefinition };
    recordMutation('original-create-replay', { url: `${origin}${api}/environments`, body: replayBody });
    const replay = await context.request.post(`${origin}${api}/environments`, { data: replayBody, headers: { Origin: origin, 'X-Foreman-Intent': '1' } });
    const replayText = await replay.text();
    let receipt; try { receipt = JSON.parse(replayText); } catch (_) { receipt = { raw: replayText.slice(0, 2000) }; }
    results.observations.replay = { status: replay.status(), receipt };
    saveResults();
    assert(replay.ok() && receipt.id === id, `Original operation replay failed or conflicted (HTTP ${replay.status()}): ${replayText.slice(0, 1000)}`);
    const afterReplay = await inventory();
    assert(afterReplay.length === before.length && afterReplay.filter(e => e.id === id).length === 1, 'Replay changed inventory count or checkpoint identity');
    pass('Original create replay returned the same ID without a duplicate');

    await page.reload({ waitUntil: 'domcontentloaded' });
    await openTab();
    await (await unique(page.getByRole('button', { name, exact: true }), 'checkpoint after reload')).click();
    const edit = await unique(page.getByLabel('Name', { exact: true }), 'name field after reload');
    const branchSelect = await unique(page.getByLabel('Branch for .', { exact: true }), 'branch after reload');
    assert(await edit.inputValue() === name && await branchSelect.inputValue() === 'main', 'Reload lost saved name or branch');
    pass('Browser reload retained saved name and branch');

    await Promise.all([
      page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === `${api}/repositories/discover`),
      page.getByRole('button', { name: 'Discover repositories', exact: true }).click(),
    ]);
    await branchSelect.locator('option[value="release/0.6.4"]').waitFor({ state: 'attached' });
    await edit.fill(editedName);
    const options = await branchSelect.locator('option').evaluateAll(nodes => nodes.map(n => ({ value: n.value, text: n.textContent.trim(), disabled: n.disabled })));
    const target = options.find(o => !o.disabled && (o.value === 'release/0.6.4' || o.text === 'release/0.6.4'));
    if (target) await branchSelect.selectOption(target.value);
    else results.untested.push('Branch edit: release/0.6.4 was not an enabled option');
    results.observations.branchOptions = options;
    const [refresh] = await Promise.all([
      page.waitForResponse(response => response.request().method() === 'GET' && new URL(response.url()).pathname.startsWith(`${api}/repositories/`) && new URL(response.url()).pathname.endsWith('/branches'), { timeout: 30000 }),
      page.getByRole('button', { name: 'Refresh remote branches for .', exact: true }).click(),
    ]);
    assert(refresh.ok(), `Branch refresh HTTP ${refresh.status()}`);
    assert(await edit.inputValue() === editedName, 'Dirty name was lost during branch refresh');
    if (target) assert(await branchSelect.inputValue() === target.value, 'Dirty branch was lost during branch refresh');
    pass('Dirty draft survived successful branch refresh', { status: refresh.status() });
    await screenshot('desktop-dirty-editor.png');

    await (await unique(page.getByRole('button', { name: 'Save environment', exact: true }), 'save environment')).click();
    const published = await pollEnvironment(e => e.revision !== originalRevision && e.definition?.name === editedName && (!target || e.definition.repositories.some(r => r.branch === target.value)), 'edited environment publication');
    results.observations.afterEdit = { id, revision: published.revision, definition: published.definition };
    saveResults();
    await savedUi();
    pass('Edited name and selected branch published and UI shows Saved', { revision: published.revision, branch: target?.value || null });

    const dirtyName = `${editedName} unsaved`;
    await edit.fill(dirtyName);
    await (await unique(page.getByRole('button', { name: 'Reload saved', exact: true }), 'Reload saved')).click();
    const dialog = await unique(page.getByRole('dialog', { name: 'Reload environment?' }), 'reload dialog');
    await dialog.getByRole('button', { name: 'Keep editing', exact: true }).click();
    assert(await edit.inputValue() === dirtyName, 'Keep editing did not retain dirty name');
    pass('Reload confirmation: Keep editing retains draft');
    await (await unique(page.getByRole('button', { name: 'Reload saved', exact: true }), 'Reload saved')).click();
    const discardDialog = await unique(page.getByRole('dialog', { name: 'Reload environment?' }), 'reload dialog');
    await discardDialog.getByRole('button', { name: 'Discard edits and reload', exact: true }).click();
    await page.waitForFunction(value => [...document.querySelectorAll('input')].some(input => input.value === value), editedName);
    assert(await edit.inputValue() === editedName, 'Discard edits did not restore saved name');
    pass('Reload confirmation: Discard edits restores saved name');

    await page.setViewportSize({ width: 390, height: 844 });
    await screenshot('mobile-editor.png');
    results.observations.mobileOverflow = await page.evaluate(() => ({ scrollWidth: document.documentElement.scrollWidth, clientWidth: document.documentElement.clientWidth }));
    if (results.observations.mobileOverflow.scrollWidth <= results.observations.mobileOverflow.clientWidth) pass('Mobile editor has no document-level horizontal overflow');
    else results.failed.push({ step: 'mobile layout', error: 'Document has horizontal overflow', ...results.observations.mobileOverflow });
    await page.setViewportSize({ width: 1440, height: 900 });

    // Only the exact checkpoint is modified. Preserve a dirty UI draft while
    // publishing a competing version with the last observed expected revision.
    await edit.fill(`${editedName} conflict draft`);
    const conflictName = `${editedName} conflict publication`;
    const conflictBody = { operation_id: crypto.randomUUID(), expected_revision: published.revision, definition: { ...published.definition, id, name: conflictName } };
    recordMutation('conflict-publication', { url: `${origin}${api}/environments/${id}`, body: conflictBody });
    const conflictResponse = await context.request.put(`${origin}${api}/environments/${id}`, { data: conflictBody, headers: { Origin: origin, 'X-Foreman-Intent': '1' } });
    const conflictText = await conflictResponse.text();
    results.observations.conflictRequest = { status: conflictResponse.status(), response: conflictText.slice(0, 3000) };
    saveResults();
    assert(conflictResponse.ok(), `Conflict publication failed: HTTP ${conflictResponse.status()} ${conflictText.slice(0, 1000)}`);
    const competing = await pollEnvironment(e => e.revision !== published.revision && e.definition?.name === conflictName, 'competing publication');
    results.observations.final = { id, revision: competing.revision, definition: competing.definition };
    saveResults();
    const conflictMessage = page.getByText('The saved environment changed. Your edits are retained. Reload saved data before saving.', { exact: true });
    let conflictVisible = false;
    try { await conflictMessage.waitFor({ state: 'visible', timeout: 30000 }); conflictVisible = true; }
    catch (error) { results.untested.push(`Conflict banner: no reliable observed background refresh within 30 seconds (${error.message.split('\n')[0]})`); }
    if (conflictVisible) {
      assert(await edit.inputValue() === `${editedName} conflict draft`, 'Conflict refresh lost the dirty draft');
      pass('Background refresh reported revision conflict and retained draft');
    }
    results.observations.note = 'Branch discovery lists locally cached tracking refs; no remote freshness claim.';
  } catch (error) {
    results.failed.push({ step: 'probe stopped', error: error.stack || String(error) });
    results.untested.push('Remaining checks after probe stopped');
    if (page) { try { await screenshot('failure.png'); } catch (_) {} try { await snapshotUi(); } catch (_) {} }
  } finally {
    results.finished = new Date().toISOString();
    saveResults();
    if (browser) await browser.close();
    console.log(JSON.stringify(results, null, 2));
    if (results.failed.length || results.pageErrors.length || results.getFailures.length) process.exitCode = 1;
  }
})().catch(error => { console.error(error); process.exitCode = 1; });
