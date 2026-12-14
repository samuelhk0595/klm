const { spawn } = require('child_process');
const { chromium } = require('C:/Users/Samuel/AppData/Roaming/npm/node_modules/@playwright/cli/node_modules/playwright');
const path = require('path');
const root = path.resolve(__dirname, '..');
const children = [];
function start(exe, args, options) { const p = spawn(exe, args, { ...options, stdio: ['ignore','pipe','pipe'] }); children.push(p); p.stdout.on('data', d => process.stdout.write(d)); p.stderr.on('data', d => process.stderr.write(d)); return p; }
const assert = (value, message) => { if (!value) throw Error(message); };
async function wait(url) { for (let i=0;i<120;i++) { try { await fetch(url); return; } catch {} await new Promise(r=>setTimeout(r,1000)); } throw Error('Timeout waiting for '+url); }
(async () => {
  start('go', ['test','-tags','dev','-overlay','../temp_doc/git-identity-overlay.json','-run','^TestDisposableGitIdentityBrowserFixture$','-v','.'], {cwd:path.join(root,'engine')});
  start(process.execPath, [path.join(root,'clients/desktop/node_modules/vite/bin/vite.js'),'--config',path.join(root,'temp_doc/git-identities-vite.config.mjs'),'--host','127.0.0.1','--port','19452','--strictPort'], {cwd:root,env:{...process.env,VITE_ENGINE_URL:'http://127.0.0.1:19451'}});
  await Promise.all([wait('http://127.0.0.1:19451/api/projects/project/git-identities'),wait('http://127.0.0.1:19452/temp_doc/git-identities-browser.html')]);
  const browser = await chromium.launch({headless:true, executablePath:'C:/Program Files/Google/Chrome/Application/chrome.exe'});
  try {
    const page = await browser.newPage({viewport:{width:1280,height:850}});
    page.on('pageerror', e=>console.log('PAGE ERROR',e.message));
    page.on('console', m=>{if(m.type()==='error') console.log('CONSOLE ERROR',m.text())});
    page.on('response', r=>{if(r.url().includes('git-identities')) console.log('HTTP',r.request().method(),new URL(r.url()).pathname,r.status())});
    await page.goto('http://127.0.0.1:19452/temp_doc/git-identities-browser.html');
    await page.getByRole('button',{name:'Git identities'}).click();
    await page.getByText('No Git identities. New work uses the shared Git account.').waitFor();
    console.log('PASS empty state');
    await page.screenshot({path:path.join(__dirname,'git-identities-empty.png')});
    await page.getByRole('button',{name:'Add',exact:true}).click();
    const alias = page.getByLabel('Alias'); const token = page.getByLabel('GitHub token');
    assert(await token.getAttribute('type')==='password','token not masked');
    await alias.fill('_bad'); await token.fill('klm-synthetic-github-alice'); await page.getByRole('button',{name:'Save',exact:true}).click();
    await page.getByText('Use 1–40 letters, digits, _ or -, starting with a letter or digit.').waitFor();
    await alias.fill('Work_1'); await page.getByRole('button',{name:'Test',exact:true}).click(); await page.getByText('Verified as @synthetic-alice').waitFor();
    await page.getByRole('button',{name:'Save',exact:true}).click(); await page.getByText('@synthetic-alice').waitFor();
    console.log('PASS validation, masked candidate, candidate test, first creation');
    await page.getByRole('button',{name:'Add',exact:true}).click(); await alias.fill('work_1'); await token.fill('klm-synthetic-github-bob'); await page.getByRole('button',{name:'Save',exact:true}).click(); await page.getByText('This alias is already in use.').waitFor();
    await alias.fill('Personal'); await page.getByRole('button',{name:'Save',exact:true}).click(); await page.getByText('@synthetic-bob').waitFor();
    console.log('PASS duplicate validation and second account');
    await page.screenshot({path:path.join(__dirname,'git-identities-list.png')});
    if (process.env.VISUAL_ONLY) return;
    await page.getByText('Work_1', {exact:true}).click();
    await page.getByRole('button',{name:'Test',exact:true}).click(); await page.getByText('Verified as @synthetic-alice').waitFor();
    await page.getByText('Replace token',{exact:true}).click(); await token.fill('rejected-synthetic-token');
    await page.getByRole('button',{name:'Replace',exact:true}).click(); await page.getByText('Replace token for Work_1?').waitFor();
    await page.getByRole('group').getByRole('button',{name:'Replace',exact:true}).click(); await page.getByRole('alert').waitFor();
    assert(await token.inputValue()==='rejected-synthetic-token','failed replacement draft lost');
    if (process.env.NAV_REPRO) {
      await page.getByRole('button',{name:'General',exact:true}).click(); await page.getByRole('button',{name:'Git identities',exact:true}).click();
      await page.waitForTimeout(1000); console.log('AFTER NAV',await page.locator('dialog').innerText());
      assert(await token.isVisible() && await token.inputValue()==='rejected-synthetic-token','section navigation draft lost');
    }
    await page.getByRole('button',{name:'Back',exact:true}).click(); await page.getByText('Work_1',{exact:true}).click();
    assert(await token.inputValue()==='rejected-synthetic-token','editor navigation draft lost');
    const stores = await page.evaluate(() => JSON.stringify({local:{...localStorage},session:{...sessionStorage}}));
    assert(!stores.includes('rejected-synthetic-token')&&!stores.includes('klm-synthetic-github-alice')&&!stores.includes('klm-synthetic-github-bob'),'token found in browser storage');
    await page.getByText('Replace token',{exact:true}).click(); await page.getByRole('button',{name:'Test',exact:true}).click(); await page.getByText('Verified as @synthetic-alice').waitFor();
    console.log('PASS saved test, failed replacement preservation, editor draft and storage');
    await page.getByRole('button',{name:'Back',exact:true}).click(); await page.getByText('Personal',{exact:true}).click();
    await page.getByRole('button',{name:'Set default',exact:true}).click(); await page.getByText('Make Personal the default?').waitFor();
    await page.getByRole('group').getByRole('button',{name:'Cancel',exact:true}).click(); await page.getByRole('button',{name:'Set default',exact:true}).click(); await page.getByRole('group').getByRole('button',{name:'Set default',exact:true}).click();
    await page.getByText('Default',{exact:true}).waitFor(); await page.getByRole('button',{name:'Back',exact:true}).click();
    await page.getByText('Personal',{exact:true}).click(); await page.getByRole('button',{name:'Remove',exact:true}).click(); await page.getByText('The oldest remaining identity will become the default.').waitFor();
    await page.getByRole('group').getByRole('button',{name:'Remove',exact:true}).click(); await page.getByText('Work_1',{exact:true}).waitFor();
    await page.getByText('Work_1',{exact:true}).click(); await page.getByText('Default',{exact:true}).waitFor(); await page.getByRole('button',{name:'Remove',exact:true}).click(); await page.getByText('New work will use the shared Git account.').waitFor();
    await page.getByRole('group').getByRole('button',{name:'Remove',exact:true}).click(); await page.getByText('No Git identities. New work uses the shared Git account.').waitFor();
    console.log('PASS default confirmation, cancellation, promotion, final removal');
    await page.getByRole('button',{name:'Add',exact:true}).click(); await alias.fill('Draft'); await token.fill('klm-synthetic-github-alice');
    await page.getByRole('button',{name:'Close project settings'}).click(); await page.getByRole('button',{name:'Open settings'}).click(); await page.getByRole('button',{name:'Git identities'}).click(); await page.getByRole('button',{name:'Add',exact:true}).click();
    assert(await token.inputValue()==='','token retained after close');
    console.log('PASS close clears candidate');
  } finally { await browser.close(); }
})().catch(e=>{ console.error('FAIL',e.stack); process.exitCode=1; }).finally(()=>{for(const p of children) { try {spawn('taskkill',['/pid',String(p.pid),'/T','/F'],{stdio:'ignore'});} catch {} }});
