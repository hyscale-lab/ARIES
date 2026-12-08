import json,os,subprocess as sp,time,pathlib,hashlib,statistics
P=pathlib.Path;os.umask(0o077);p=P('/local/full-stock-shadow-v1');p.mkdir(mode=0o700);r=P('/local/freight-optimistic-pair.zCxOIi');b=P('/local/zb-study3-stock');kit=r/'v2';sha=lambda f:hashlib.file_digest(f.open('rb'),'sha256').hexdigest();daemon=b/'server-bundle/ublk/uvm-ublk-daemon';assert sha(daemon)=='0d6208edc21679243eee3165aea17a341b80f703eb5b3b57738a93b878380897';out={};seed=json.loads((r/'parent-seed.json').read_bytes())
for n,orig in [('a','stock'),('b','stock')]:
 w=p/n;w.mkdir();org=r/orig
 for x in ['registry','xdg/aenv','tmp','run','home/ublk','home/snapshot-store/repository/catalog/aliases']:(w/x).mkdir(parents=True,exist_ok=True)
 for x in ('home/deps','registry/data'):sp.run(['cp','-a','--reflink=never',org/x,w/x],check=True)
 for rel,h in seed['manifest'].items():
  dest=w/'home/snapshot-store/repository'/rel;dest.parent.mkdir(parents=True,exist_ok=True);sp.run(['cp','--reflink=never','--sparse=always',org/'home/snapshot-store/repository'/rel,dest],check=True);assert sha(dest)==h
  with dest.open('rb') as f: os.fsync(f.fileno());os.posix_fadvise(f.fileno(),0,0,os.POSIX_FADV_DONTNEED)
 sp.run(['install','-m500',daemon,w/'home/ublk/uvm-ublk-daemon'],check=True);assert sha(w/'home/ublk/uvm-ublk-daemon')==sha(daemon);(w/'registry/config.yml').write_text((org/'registry/config.yml').read_text().replace(str(org/'registry/data'),str(w/'registry/data')));sp.run(['cp',org/'pack.toml',w/'pack.toml'],check=True)

(p/'cli-bundle').symlink_to(b/'cli-bundle',target_is_directory=True)
for n in ('a','b'):
 w=p/n;home=w/'home';src=b/'pack-watcher/home/image-cache';dest=home/'image-cache';sp.run(['cp','-a','--reflink=never',src,dest],check=True)
 for f in (dest/'configs').glob('*.json'):
  z=f.read_text();f.write_text(z.replace(str(src),str(dest)))
 for f in dest.rglob('*'):
  if f.is_symlink():assert f.resolve().is_relative_to(dest)
 print(n,'one parent record, private storage, verified daemon',flush=True)
