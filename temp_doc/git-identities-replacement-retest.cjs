const { spawn } = require('child_process');
const { chromium } = require('C:/Users/Samuel/AppData/Roaming/npm/node_modules/@playwright/cli/node_modules/playwright');
const path = require('path');
const root = path.resolve(__dirname, '..');
const children = [];
function start(exe, args, options) {
  const p = spawn(exe, args, { ...options, stdio: ['ignore', 'pipe', 'pipe'] });
  children.push(p);
  p.stdout.on('data', d => process.stdout.write(d));
  p.stderr.on('data', d => process.stderr.write(d));
  return p;
}
function assert(value, message) { if (!value) throw Error(message); }
async function wait(url) {
  for (let i = 0; i < 120; i++) {
    try { if ((await fetch(url)).ok) return; } catch {}
    if (children.some(p => p.exitCode !== null)) throw Error('Fixture process exited during startup');
    await new Promise(r => setTimeout(r, 1000));
  }
  throw Error('Timeout waiting for ' + url);
}
(async () => {
  start('go', ['test', '-tags', 'dev', '-overlay', '../temp_doc/git-identity-overlay.json', '-run', '^TestDisposableGitIdentityBrowserFixture$', '-v', '.'], { cwd: path.join(root, 'engine') });
  start(process.execPath, [path.join(root, 'clients/desktop/node_modules/vite/bin/vite.js'), '--config', path.join(root, 'temp_doc/git-identities-vite.config.mjs'), '--host', '127.0.0.1', '--port', '19452', '--strictPort'], { cwd: root, env: { ...process.env, VITE_ENGINE_URL: 'http://127.0.0.1:19451' } });
  await Promise.all([wait('http://127.0.0.1:19451/api/projects/project/git-identities'), wait('http://127.0.0.1:19452/temp_doc/git-identities-browser.html')]);
  const browser = await chromium.launch({ headless: true, executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe' });
  try {
    const page = await browser.newPage({ viewport: { width: 1280, height: 850 } });
    const duplicateKeys = [], pageErrors = [];
    page.on('console', m => { if (m.type() === 'error') { console.log('CONSOLE', m.text()); if (m.text().includes('same key')) duplicateKeys.push(m.text()); } });
    page.on('pageerror', e => { pageErrors.push(e.message); console.log('PAGE ERROR', e.message); });
    page.on('response', r => { if (new URL(r.url()).pathname.startsWith('/api/projects/project/git-identities')) console.log('HTTP', r.request().method(), new URL(r.url()).pathname, r.status()); });
    await page.goto('http://127.0.0.1:19452/temp_doc/git-identities-browser.html');
    await page.getByRole('button', { name: 'Git identities' }).click();
    await page.getByRole('button', { name: 'Add', exact: true }).click();
    const alias = page.getByLabel('Alias'), token = page.getByLabel('GitHub token');
    await alias.fill('Work_1'); await token.fill('klm-synthetic-github-alice');
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await page.getByText('@synthetic-alice').waitFor();
    await page.getByText('Work_1', { exact: true }).click();
    await page.getByText('Replace token', { exact: true }).click();
    await token.fill('rejected-synthetic-token');
    await page.getByRole('button', { name: 'Replace', exact: true }).click();
    await page.getByRole('group').getByRole('button', { name: 'Replace', exact: true }).click();
    await page.getByRole('alert').waitFor();
    assert(await token.inputValue() === 'rejected-synthetic-token', 'Failed replacement draft lost before navigation');
    await page.getByRole('button', { name: 'General', exact: true }).click();
    await page.getByRole('button', { name: 'Git identities', exact: true }).click();
    assert(await token.isVisible() && await token.inputValue() === 'rejected-synthetic-token', 'Failed replacement draft lost on section navigation');
    assert(await page.getByRole('alert').isVisible(), 'Failed replacement error lost on section navigation');
    console.log('PASS failed replacement draft and error survive General → Git identities');
    await token.fill('klm-synthetic-github-bob');
    await page.getByRole('button', { name: 'Replace', exact: true }).click();
    await page.getByRole('group').getByRole('button', { name: 'Replace', exact: true }).click();
    await page.getByText('@synthetic-bob').waitFor();
    await page.screenshot({ path: path.join(__dirname, 'git-identities-replacement-retest.png') });
    await page.getByText('Work_1', { exact: true }).click();
    await page.getByRole('button', { name: 'Test', exact: true }).click();
    await page.getByText('Verified as @synthetic-bob').waitFor();
    await page.getByText('Replace token', { exact: true }).click();
    assert(await token.inputValue() === '', 'Successful replacement candidate retained on reopening');
    assert(duplicateKeys.length === 0, 'Duplicate key warning occurred');
    assert(pageErrors.length === 0, 'Page error occurred');
    console.log('PASS successful replacement, saved test verifies Bob, candidate cleared, no duplicate-key warning or page error');
  } finally { await browser.close(); }
})().catch(e => { console.error('FAIL', e.stack); process.exitCode = 1; }).finally(() => { for (const p of children) { try { spawn('taskkill', ['/pid', String(p.pid), '/T', '/F'], { stdio: 'ignore' }); } catch {} } });
