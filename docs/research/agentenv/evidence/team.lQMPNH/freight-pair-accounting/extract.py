"""Read retained host files only. Emit allowlisted accounting values to stdout."""
import hashlib,json,sys
from pathlib import Path
A=sys.argv[1];w=Path('/local/full-stock-shadow-v1')/dict(off='a',on='b')[A];p=w/'prepared/out';J=lambda f:json.loads(f.read_bytes());lines=lambda f:map(json.loads,f.open());emit=lambda k,**v:print(json.dumps(dict(arm=A,kind=k,**v),separators=(',',':')));sel=lambda x,ks:{k:x[k] for k in ks.split() if k in x};L=list(lines(p/'lifecycle.jsonl'));E=list(lines(p/'events.jsonl'));r=J(w/'prepared/result.json');start,end=[next(e['monotonic_ns'] for e in E if e['event']==n) for n in ('session_start','session_end')];emit('windows',setup=[J(w/'accounting/launch.json')['request_ns'],r['started_ns']],initial=[r['started_ns'],r['runner_begin_ns']],session=[start,end],inspection_oracle=[end,r['oracle_end_ns']],cleanup=[r['oracle_end_ns'],r['end_ns']],retention=[r['end_ns'],r['retention_end_ns']]);
for e in L:
 if e['event']=='freight_known_live_probe':
  n=e['nonce'];m=J(p/f'memory-{n}.json');c=J(p/f'checked-point-{n}.json');j=m['point'];mem={k:int(v.split()[0])*1024 for k,v in (line.split(':',1) for line in j['Meminfo'].splitlines()) if v.split()[-1]=='kB'};roles={v['Cgroup']:int(v['Current']) for v in j['Roles']};assert c['ok'] and c['final_provider_match'] and c['ack_match'];emit('point',step=e['step'],phase=e['probe_phase'],generation=e['generation'],join=hashlib.sha256(n.encode()).hexdigest(),mem_total=mem['MemTotal'],mem_available=mem['MemAvailable'],guest_estimate=mem['MemTotal']-mem['MemAvailable'],workload=roles['/zb-workload'],feed=roles['/zb-event-feed'],cli=m['host_ns'],callback=c['callback_ns'],provider=[c['final_provider_begin_ns'],c['final_provider_end_ns']],guest=[j['Begin'],j['End']],bytes=m['response_bytes'])
 if e['event']=='pack_built':emit('snapshot',**sel(e,'step snapshot_id parent_snapshot_id differential_snapshot_bytes differential_layer_bytes snapshot_artifacts'))
 if e['event']=='prefetch':emit('prefetch',**sel(e,'snapshot_id restore_step restore_phase requested_bytes read_bytes manifest_sha256'))
 if e['event']=='freight_trace_bound':emit('trace_bind',**sel(e,'step call_id generation identity_duration_ns'))
 if e['event']=='freight_trace_decision':emit('trace_export',**sel(e,'step sequence call_id generation status effect_status export_ns identity_duration_ns guest_elapsed_ns observer_drained residue_removed'),observer=sel(e.get('coverage',{}).get('observer',{}),'cpu_us max_rss_kib supervisor_cpu_us supervisor_max_rss_kib'),payload=sel(e.get('coverage',{}),'trace_bytes diagnostic_bytes'))
 if e['event']=='freight_operation_end' and e['phase'] in ('trace-before','trace-probe'):emit('hook',**sel(e,'phase step begin_ns time_ns ok'))
for z in lines(p/'host.jsonl'):
 for k,x in [('work_vmm',z),('recorder',z['recording_vmm'])]:emit(k,**sel(x,'begin_ns end_ns generation pid start_ticks pss_bytes status'))
seen={};scope_seen=set()
def cache_rows(x):
 c=x.get('cache',{});keys=[]
 for f in c.get('files',[]):
  k=(f['device'],f['inode'],f['logical_bytes']);keys.append(k)
  if k not in seen:
   seen[k]=len(seen)+1;emit('inode',index=seen[k],dev=k[0],ino=k[1],logical_bytes=k[2],family='managed-commit' if f['path'].endswith('.commit') else Path(f['path']).name,child=Path(f['path']).parent.name if '/snapshots/' in f['path'] else None)
 ids=[seen[k] for k in keys];sig=hashlib.sha256(json.dumps(sorted(ids)).encode()).hexdigest() if ids else None
 if sig and sig not in scope_seen:scope_seen.add(sig);emit('inode_scope',scope=sig,ids=sorted(ids))
 return dict(cache_status=c.get('status'),scope=sig,file_count=len(ids),selected_cached=c.get('observed_cached_bytes'),allocated=sum(f['allocated_bytes'] for f in c['files']) if ids and all(f.get('allocated_bytes') is not None for f in c['files']) else None)
for x in lines(p/'host-cuts.jsonl'):emit('event_cut',**sel(x,'phase step generation snapshot begin_ns end_ns bound_process_absent source_identity memory_current'),**cache_rows(x))
for x in lines(w/'accounting/cgroup.jsonl'):
 m=x.get('metrics',{});io={}
 for line in m.get('io.stat','').splitlines():
  dev,*pairs=line.split();io[dev]={k:int(v) for k,v in (kv.split('=') for kv in pairs) if k in ('rbytes','wbytes')}
 emit('service',**sel(x,'begin_ns end_ns'),current=int(m['memory.current']) if 'memory.current' in m else None,io=io if 'io.stat' in m else None);f=x.get('file_scope',{});emit('periodic_files',**sel(f,'begin_ns end_ns'),**cache_rows(f))
def tree(rows):
 for x in rows:
  emit('device',**sel(x,'name maj:min type pkname'));tree(x.get('children',[]))
tree(J(w/'accounting/devices.json')['blockdevices'])
