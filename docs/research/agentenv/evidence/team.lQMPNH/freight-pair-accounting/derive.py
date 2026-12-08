import collections,gzip,json,statistics
from pathlib import Path as P
J=lambda p:json.loads(P(p).read_bytes());write=lambda p,x:P(p).write_text(json.dumps(x,indent=2,allow_nan=False)+'\n');groups={};calls={};points={};windows=[];io=[];sizes=[];numbers={};trace=[];absence=[]
for arm in ('off','on'):
 g=collections.defaultdict(list)
 for r in map(json.loads,gzip.open(arm+'.jsonl.gz')):g[r['kind']].append(r)
 aud=P('..')/(arm+'-native-audit');calls[arm]=J(aud/'calls.json');pts={(v['step'],v['phase']):v for v in g['point']};assert len(pts)==len(g['point']);points[arm]=pts;tm=g['windows'][0];periods={k:v for k,v in tm.items() if isinstance(v,list)};periods['runner_to_session']=[tm['initial'][1],tm['session'][0]]
 for line in J(aud/'lineage.json'):
  child=line['publication']['snapshot_id'];beg=line['exit']['time_ns'];end=line['restore_post_begin_ns'];periods['absence_'+child]=[beg,end];edges=[v for v in g['event_cut'] if v['snapshot']==child and v.get('bound_process_absent') is True and beg<=v['begin_ns']<=v['end_ns']<=end];absence.append(dict(arm=arm,child=child,eligible_ns=end-beg,cuts=edges));assert len(edges)==2
 for phase,(a,b) in periods.items():
  for typ,key in [('service','current'),('work_vmm','pss_bytes'),('recorder','pss_bytes'),('periodic_files','selected_cached')]:
   prev=None;covered=0;area=0;vals=[]
   for row in g[typ]:
    v=row.get(key);ok=v is not None and a<=row['begin_ns']<=row['end_ns']<=b;sig=None
    if typ in ('work_vmm','recorder'):sig=(row.get('generation'),row.get('pid'),row.get('start_ticks'),row['status']);ok &= row['status'] in ('live','exited')
    if typ=='periodic_files':sig=row['scope'];ok &= bool(sig and row['cache_status']=='observed')
    if not ok:prev=None;continue
    t=(row['begin_ns']+row['end_ns'])//2;vals.append(v)
    if prev and sig==prev[2] and 0<t-prev[0]<2500000000:dt=t-prev[0];covered+=dt;area+=dt*(prev[1]+v)/2
    prev=t,v,sig
   windows.append(dict(arm=arm,phase=phase,metric=key if typ=='service' else typ,begin_ns=a,end_ns=b,eligible_ns=b-a,covered_ns=covered,coverage=covered/(b-a),points=len(vals),observed_peak_bytes=max(vals,default=None),covered_mean_bytes=area/covered if covered else None,covered_GiB_s=area/(1e9*2**30) if covered else None))
  vs=[v for v in g['service'] if a<=v['begin_ns']<=v['end_ns']<=b];devices=sorted({k for v in vs for k in v['io'] or {}}|{'8:0'})
  for device in devices:
   delta=None;ends=None
   if len(vs)>=2:
    x,y=vs[0],vs[-1];ends=[[x['begin_ns'],x['end_ns']],[y['begin_ns'],y['end_ns']]];one,two=[(v['io'] or {}).get(device,{}) for v in (x,y)];keys=('rbytes','wbytes');
    if all(k in one and k in two and two[k]>=one[k] for k in keys):delta={k:two[k]-one[k] for k in keys}
   io.append(dict(arm=arm,phase=phase,device=device,eligible_ns=b-a,endpoint_brackets=ends,bracket_midpoint_span_ns=(sum(ends[1])-sum(ends[0]))//2 if ends and delta is not None else None,delta=delta))
 for snap in g['snapshot']:
  assert snap['differential_snapshot_bytes']==snap['differential_layer_bytes']+sum(snap['snapshot_artifacts'].values());sizes.append(snap|{'prefetch':next(v for v in g['prefetch'] if v['snapshot_id']==snap['snapshot_id'])})
 for c in calls[arm]:
  step=c['step'];f=lambda typ:next((x for x in g[typ] if x['step']==step),None);x=f('trace_export');trace.append(dict(arm=arm,sequence=c['sequence'],call_id=c['source_call_id'],step=step,status=c['boundary']['trace_status'],bind=f('trace_bind'),export=x,hook_brackets=[v for v in g['hook'] if v['step']==step],consider_ns=c['boundary']['time_ns']-c['boundary']['begin_ns']))
 numbers[arm]=dict(session_s=(tm['session'][1]-tm['session'][0])/1e9,requests=len(calls[arm]),point_count=len(pts),publication_count=len(g['snapshot']),differential_snapshot_bytes=sum(s['differential_snapshot_bytes'] for s in g['snapshot']),host_export_ns=sum(s['export_ns'] for s in g['trace_export']) if g['trace_export'] else None,export_count=len(g['trace_export']))
paired=[]
for a,b in zip(calls['off'],calls['on'],strict=True):
 assert a['source_call_id']==b['source_call_id'] and a['step']==b['step'];row={'call_id':a['source_call_id'],'sequence':a['sequence'],'step':a['step']}
 for arm,c in [('off',a),('on',b)]:
  r=c['first_reply'];row[arm]=dict(request_to_first_reply_ns=r['monotonic_ns']-c['request']['monotonic_ns'],dispatch_to_first_reply_ns=r['monotonic_ns']-c['dispatch']['monotonic_ns'],exit=r['exit_code'],stdout_sha256=r['stdout_sha256'],stderr_sha256=r['stderr_sha256'],passive=c['process_events'])
 row['differences']=[k for k in ('exit','stdout_sha256','stderr_sha256') if row['off'][k]!=row['on'][k]];paired.append(row)
pairpoints=[]
for step,phase in sorted(points['off'].keys()|points['on'].keys()):
 point={k:points[k].get((step,phase)) for k in points};call=next((c for c in paired if c['step']==step),{});pairpoints.append(dict(step=step,phase=phase,call_id=call.get('call_id'),**point))
for arm in numbers:numbers[arm]['median_request_to_first_reply_ns']=statistics.median(v[arm]['request_to_first_reply_ns'] for v in paired)
for path,data in [('summary',numbers),('calls',paired),('guest-points',pairpoints),('host-windows',windows),('io-brackets',io),('snapshot-bytes',sizes),('trace-cost',trace),('absence-cuts',absence)]:write(path+'.json',data)
print(numbers);print('matched points',sum(r['off'] is not None and r['on'] is not None for r in pairpoints));print([x for x in io if x['phase']=='session' and x['device']=='8:0'])
