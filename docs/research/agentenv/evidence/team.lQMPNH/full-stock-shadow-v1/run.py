import json,hashlib,os,sys,time,subprocess as sp
from pathlib import Path as P
os.umask(0o077);n=sys.argv[1];assert n in ('a','b');kit=P('/local/full-stock-shadow-kit');base=P('/local/full-stock-shadow-v1');w=base/n;arm={'a':'off','b':'on'}[n];assert (kit/('approved-'+n)).read_text().strip()==arm;unit='full-stock-shadow-v1-'+n;cg=P('/sys/fs/cgroup/system.slice')/(unit+'.service');meter=P('/local/freight-optimistic-pair.zCxOIi/v2/scope-fence.py');assert hashlib.sha256(meter.read_bytes()).hexdigest()=='bfda302941c44802c8e8b58c415b3c74aa7c846119ef2bac7b2b1ca1c275cfc7';repo=w/'home/snapshot-store/repository';seed=json.loads(P('/local/freight-optimistic-pair.zCxOIi/parent-seed.json').read_bytes());assert [p.stem for p in (repo/'catalog/records').glob('*.json')]==[seed['template']];sys.path.insert(0,str(kit/'scripts/zb-trace'));from backing_residency import cached
out=w/'accounting';out.mkdir();files={str(repo/f):'seed' for f in seed['manifest']};files.update({str(x):'launch' for x in [kit/'runner',w/'home/ublk/uvm-ublk-daemon',w/'home/deps/firecracker/1.15.1-patch-v2/firecracker',P('/local/zb-study3-stock/server-bundle/server'),P('/local/zb-study3-stock/os-packages/usr/bin/docker-registry')]});rows=[]
for path,role in files.items():
 with open(path,'rb',buffering=0) as f:
  s=os.fstat(f.fileno());row=dict(role=role,path=path,dev=s.st_dev,ino=s.st_ino,size=s.st_size,resident=cached(f.fileno(),s.st_size) if s.st_size else 0)
  if role=='seed':
   rel=P(path).relative_to(repo);other=base/('b' if n=='a' else 'a')/'home/snapshot-store/repository'/rel;z=other.stat();assert (z.st_dev,z.st_ino)!=(s.st_dev,s.st_ino) and z.st_size==s.st_size;row.update(staging_sha256=seed['manifest'][str(rel)],other_dev=z.st_dev,other_ino=z.st_ino)
  rows.append(row)
(out/'prelaunch-residency.json').write_text(json.dumps(dict(ns=time.monotonic_ns(),files=rows)));src=P('/local/zb-study3-stock/freight-dispatch-shift');assert [hashlib.sha256((src/f).read_bytes()).hexdigest() for f in ('trajectory','rollout')]==['9608586b29c936f380fcf5fe0c794e9c3d50065b81ef3af58ad922414ff16cc5','4d7eceddbb8536243ea37d17d60fb4feb0c69039f07cca1c608c97b157b82d84'];sp.run(['lsblk','-J','-o','NAME,MAJ:MIN,TYPE,PKNAME'],stdout=(out/'devices.json').open('x'),check=True);(out/'launch.json').write_text(json.dumps(dict(arm=arm,service=unit,source='fa1d8385-d7d0-4701-b73e-024703e6b34a',request_ns=time.monotonic_ns(),template=seed['template'])));sp.run(['systemd-run','--quiet','--unit',unit,'-p','MemoryAccounting=yes','-p','CPUAccounting=yes','-p','IOAccounting=yes','/usr/bin/unshare','--mount','--net','--propagation','private','/bin/bash',str(kit/'service.sh'),n],check=True)
sys.path.insert(0,str(kit/'scripts/zb-trace/stock'));from host_cut import cut
with (out/'cgroup.jsonl').open('x') as f:
 while cg.exists():
  begin=time.monotonic_ns()
  try:r=json.loads(sp.check_output(['python3',meter,cg,'pilot'],timeout=2));r['received_ns']=time.monotonic_ns()
  except (sp.SubprocessError,ValueError,OSError) as e:r=dict(begin_ns=begin,end_ns=time.monotonic_ns(),unavailable=type(e).__name__)
  r['file_scope']=cut(w/'prepared/out',repo,cg,'periodic',seed['template']);print(json.dumps(r),file=f,flush=True);time.sleep(max(.01,1-(time.monotonic_ns()-begin)/1e9))
p=w/'prepared/result.json';res=json.loads(p.read_bytes()) if p.exists() else {};print(json.dumps({k:v for k,v in res.items() if k in ('source_vm','exit','oracle_match','empty_after','retention_end_ns')}));assert res.get('exit')==0 and res.get('oracle_match') and res.get('empty_after') and res.get('retention_end_ns')
