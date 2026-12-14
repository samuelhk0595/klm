"""Read-only target evidence; emit only identity, boundary and content-match metadata."""
import json
import subprocess

REMOTE = r'''
import sqlite3,json,datetime,hashlib
from pathlib import Path
k=sqlite3.connect('file:/var/lib/klm/.config/klm/engine/engine.sqlite3?mode=ro',uri=True)
k.execute('pragma query_only=on')
c='1d42da3f9f7b00081f53e2ce8f7e9cca';i='d1045ac108c9f8896fff07404ce80481';t='3843744bd81e5d95ab8ebf38d83118bd'
x=json.loads(k.execute('select body from runner_executions where id=?',(c,)).fetchone()[0])
input_state,input_body=k.execute('select state,body from runner_inputs where id=?',(i,)).fetchone()
v=json.loads(input_body)
out={'observed_at':datetime.datetime.now(datetime.timezone.utc).isoformat(),'execution':{a:x.get(a) for a in ('id','session_id','turn_id','generation','state')},'harness':x['applied']['harness'],'input':{a:v.get(a) for a in ('id','state','turn_id','source_kind','source_id','mode')}}
out['input']['sql_state']=input_state
def record(table,key):
 return json.loads(b''.join(bytes(r[0]) for r in k.execute('select body from data_'+table+'_chunks where record_key=? order by chunk',(key,))))
n=record('native_sessions',x['session_id']);out['native']=n
out['runner_events']=[]
for seq,kind,at,raw in k.execute("select seq,type,at,body from runner_events where execution_id=? and at>='2026-12-10T03:23:00Z' and at<'2026-12-10T03:27:00Z' and type<>'history_changed' order by seq limit 100",(c,)):
 b=json.loads(raw);out['runner_events'].append({'seq':seq,'type':kind,'at':at,**{a:b.get(a) for a in ('id','state','turn_id','input_ids','source_kind','source_id') if a in b}})
out['session_event_metadata']=[dict(zip(('id','position','kind','created_at'),r)) for r in k.execute("select record_id,position,kind,created_at from data_session_events where owner_id=? order by position desc limit 30",(x['session_id'],))]
path=n.get('path') or n.get('Path')
if path:
 p=Path(path);out['native_file_exists']=p.is_file()
 if p.is_file():
  out['native_file_bytes']=p.stat().st_size;out['native_matches']=[]
  for line_no,line in enumerate(p.open(),1):
   try:b=json.loads(line)
   except Exception:continue
   if i not in line:continue
   m=b.get('message',{});content=m.get('content',[])
   text=content if isinstance(content,str) else '\n'.join(p.get('text','') for p in content if isinstance(p,dict))
   out['native_matches'].append({'line':line_no,'type':b.get('type'),'id':b.get('id'),'parentId':b.get('parentId'),'timestamp':b.get('timestamp'),'role':m.get('role'),'customType':m.get('customType'),'has_exact_input_marker':('Input '+i+' (') in text,'has_exact_input_text':v.get('text','') in text,'content_json_bytes':len(json.dumps(content).encode()),'text_bytes':len(text.encode()),'marker_offset':text.find('Input '+i+' ('),'sha256':hashlib.sha256(line.encode()).hexdigest(),'top_keys':list(b)})
print(json.dumps(out,indent=2))
'''

command = ['ssh','-T','-i','C:/Users/Samuel/.ssh/codemob_vps',
           '-o','BatchMode=yes','-o','IdentitiesOnly=yes',
           '-o','StrictHostKeyChecking=yes','-o','ConnectTimeout=15',
           '-o','ServerAliveInterval=30','-o','ServerAliveCountMax=3',
           'root@187.77.43.129','python3','-']
result=subprocess.run(command,input=REMOTE,text=True,capture_output=True,timeout=90)
print(result.stdout)
if result.returncode:
    print(result.stderr)
raise SystemExit(result.returncode)
