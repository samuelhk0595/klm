// Actual installed Pi extension/active catalog and pre-dispatch hook; no model.
import {mkdtemp,mkdir,readFile,writeFile,rm} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join,resolve} from 'node:path';
import {spawn} from 'node:child_process';
import {createServer} from 'node:http';
import {createInterface} from 'node:readline';
import assert from 'node:assert/strict';
const pkg=resolve(process.argv[2]);
const source=await readFile(new URL('../pi-permissions.ts',import.meta.url),'utf8');
const root=await mkdtemp(join(tmpdir(),'klm-analysis-pi-'));
const tools=['evidence_read','selected_skill_read','ext_fixture'].map(name=>({name,description:'Fixture',external:name==='ext_fixture',inputSchema:{type:'object',properties:{}}}));
const server=createServer(async(req,res)=>{let raw='';for await(const b of req)raw+=b;const m=JSON.parse(raw);assert.equal(req.headers.authorization,'Bearer fixture');assert.equal(m.method,'tools/list');res.setHeader('content-type','application/json');res.end(JSON.stringify({jsonrpc:'2.0',id:m.id,result:{tools:req.url.includes('helper')?tools.filter(tool=>!tool.external):tools}}));});
await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
try {
 for(const parent of [false,true]) {
  const dir=join(root,String(parent));await mkdir(dir);await mkdir(join(dir,'agent'));
  const selectedTools=tools.filter(tool=>parent||!tool.external);
  const config={runner:true,sessionAnalysis:true,delegation:parent,url:`http://127.0.0.1:${server.address().port}/${parent?'parent':'helper'}/mcp`,libraryUrl:`http://127.0.0.1:${server.address().port}/${parent?'parent':'helper'}/library`,token:'fixture',libraryToken:'fixture',tools:selectedTools,toolTimeoutMs:10000};
  await writeFile(join(dir,'owned.ts'),source.replace('/*KLM_LINKED_CONFIG*/{}',JSON.stringify(config)));
  await writeFile(join(dir,'probe.ts'),`import owned from './owned.ts';import assert from 'node:assert/strict';export default function(pi){let gate;const proxy=new Proxy(pi,{get(target,key){if(key==='on')return(name,fn)=>{if(name==='tool_call')gate=fn;return target.on(name,fn)};return target[key]}});if(${parent})pi.registerTool({name:'subagent_run',label:'Fixture helper',description:'Fixture',parameters:{type:'object',properties:{}},execute:async()=>({content:[]})});owned(proxy);pi.on('session_start',async(_e,ctx)=>{const names=pi.getActiveTools();assert.deepEqual([...names].sort(),${JSON.stringify(['ask_user',...selectedTools.map(t=>t.name),...(parent?['subagent_run']:[])].sort())});for(const toolName of ['bash','read','write','edit','grep','find','ls','shell_start','job_read','task','subagent','apply_patch','unknown',...(${parent}?[]:['ext_fixture'])]){assert.equal((await gate({toolName,input:{},toolCallId:'fixture'},ctx))?.block,true,toolName)}if(!${parent})assert.equal((await gate({toolName:'subagent_run',input:{}},ctx))?.block,true);for(const toolName of ${JSON.stringify(['ask_user',...selectedTools.map(t=>t.name),...(parent?['subagent_run']:[])])})assert.equal(await gate({toolName,input:{}},ctx),undefined,toolName);ctx.ui.notify('analysis-probe-passed','info')})}`);
  const child=spawn(process.execPath,[join(pkg,'dist/cli.js'),'--mode','rpc','--offline','--no-extensions','--no-skills','--no-prompt-templates','--no-themes','--extension',join(dir,'probe.ts'),'--session',join(dir,'session.jsonl')],{cwd:dir,env:{...process.env,PI_CODING_AGENT_DIR:join(dir,'agent'),KLM_USER_SKILLS_DIR:join(root,'skills')},stdio:['pipe','pipe','pipe'],windowsHide:true});
  const lines=createInterface({input:child.stdout});let diagnostic='';child.stderr.on('data',b=>diagnostic+=b);
  try {await new Promise((resolve,reject)=>{const timer=setTimeout(()=>reject(new Error('Pi analysis startup deadline '+diagnostic)),20000);child.on('exit',code=>{clearTimeout(timer);reject(new Error('Pi exited '+code+' '+diagnostic))});lines.on('line',line=>{const frame=JSON.parse(line);if(frame.message==='analysis-probe-passed'){clearTimeout(timer);resolve()}if(frame.type==='extension_error'){clearTimeout(timer);reject(new Error(JSON.stringify(frame)))}})});}finally{lines.close();child.kill();await new Promise(resolve=>child.once('close',resolve));}
 }
 console.log('Pi analysis native probe passed: parent/helper exact active catalogs, question and selected external tools, stale/direct native command/read/write/job/delegation denial. No inference.');
}finally{await new Promise(resolve=>server.close(resolve));await rm(root,{recursive:true,force:true});}
