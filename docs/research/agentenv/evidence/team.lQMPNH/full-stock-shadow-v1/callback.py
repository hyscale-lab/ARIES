#!/usr/bin/python3
import hashlib,json,os,re,selectors,subprocess as sp,sys,time
from pathlib import Path

FIELDS='MemTotal MemFree MemAvailable AnonPages Cached Shmem Slab SReclaimable SUnreclaim'.split()
def validate(raw,token,bind):
 def unique(items):
  d=dict(items)
  if len(d)!=len(items):raise ValueError('duplicate field')
  return d
 j=json.loads(raw,object_pairs_hook=unique)
 if j['Token']!=token or j['Boot']!=bind['boot'] or not (0<j['Begin']<=j['End']):raise ValueError('unbound point')
 names=['/zb-workload','/zb-event-feed'];mem=dict(s.split(':',1) for s in j['Meminfo'].splitlines());
 if any(not re.fullmatch(r'\s*\d+ kB',mem[k]) for k in FIELDS):raise ValueError('meminfo incomplete')
 for name,r in zip(names,j['Roles'],strict=True):
  if [r['PID'],r['Start']]!=bind['roles'][name] or r['Cgroup']!=name or not r['Current'].strip().isdecimal():raise ValueError('role identity/data mismatch')
  stats=dict(s.split() for s in r['Stat'].splitlines());
  if not all(stats[k].isdecimal() for k in ('anon','file')):raise ValueError('memory.stat incomplete')
 return j

def run():
 os.umask(0o077);now=time.monotonic_ns;t=now();phase,step,vm,parent,gen,pid,ticks,nonce,ack=sys.argv[1:];ack=Path(ack);assert re.fullmatch('[0-9a-f]{64}',nonce) and ack.name=='freight-probe-'+nonce+'.ack' and not ack.exists();log=ack.parent/('point-'+nonce+'.jsonl');root=Path(os.environ['POINT_BINDINGS']);bind=json.loads((root/(vm+'.json')).read_bytes());identity=[vm,parent,int(gen),int(pid),int(ticks)];assert bind['live_identity']==identity
 def mark(stage,**kv):
  with log.open('a') as f: print(json.dumps(dict(stage=stage,ns=now(),**kv)),file=f)
 def hostcheck():
  if Path('/proc',pid,'stat').read_text().rsplit(')',1)[1].split()[19]!=ticks:raise ValueError('stale VMM')
 token=hashlib.sha256(json.dumps(['point-v1',identity,phase,step,nonce,bind['boot'],bind['roles']],sort_keys=True,separators=(',',':')).encode()).hexdigest();args=[str(y) for k in ('/zb-workload','/zb-event-feed') for y in bind['roles'][k]];cmd=[os.environ['FIXTURE_CLI'],'exec',vm,'/run/aries-freight-live/guest-point',token,bind['boot'],*args];p=None;raw=bytearray();stderr=0;rc=None;mark('entry',identity=identity,phase=phase,step=step);hostcheck();start=now();deadline=start+1_600_000_000
 try:
  p=sp.Popen(cmd,stdout=sp.PIPE,stderr=sp.PIPE);mark('client_spawned');
  with selectors.DefaultSelector() as sel:
   sel.register(p.stdout,1);sel.register(p.stderr,1)
   while sel.get_map():
    remaining=(deadline-now())/1e9
    if remaining<=0:raise TimeoutError('CLI deadline')
    for k,_ in sel.select(remaining):
     chunk=os.read(k.fd,16384)
     if not chunk:sel.unregister(k.fileobj);continue
     if k.fileobj==p.stderr:stderr+=len(chunk);raise ValueError('unexpected stderr')
     if not raw:mark('first stdout')
     raw.extend(chunk)
     if len(raw)>65536:raise ValueError('point too large')
  rc=p.wait(timeout=max(0,(deadline-now())/1e9));end=now();mark('CLI returned',rc=rc,bytes=len(raw),stderr_bytes=stderr)
  if rc!=0 or end>deadline:raise ValueError('late or failed CLI')
  j=validate(raw,token,bind);hostcheck();assert json.loads((root/(vm+'.json')).read_bytes())==bind
  with (ack.parent/('memory-'+nonce+'.json')).open('x') as f:json.dump(dict(point=j,binding=bind,phase=phase,step=step,host_ns=[start,end],tracer_cgroup='unattributed',response_bytes=len(raw)),f)
  mark('validated');assert now()-t<2_000_000_000
  with ack.open('x') as f:f.write(nonce+'\n')
 except BaseException as e:
  mark('no_ack',error=type(e).__name__,bytes=len(raw),stderr_bytes=stderr,cli_exit=rc,remote_completion='not confirmed');raise
 finally:
  if p and p.poll() is None:p.kill();p.wait()
if __name__=='__main__':run()
