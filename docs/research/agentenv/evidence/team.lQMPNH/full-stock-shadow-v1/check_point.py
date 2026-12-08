"""Check a point returned by the pinned callback, then check its live provider binding."""
import hashlib
import json
import time
from callback import validate


def check_point(directory, nonce, binding, phase, step, callback_ns, rc, detail, receipt):
    begin,end=callback_ns
    if rc!=0 or not 0<=end-begin<2_000_000_000:raise ValueError('callback exit or deadline')
    if (directory/f'freight-probe-{nonce}.ack').read_bytes()!=(nonce+'\n').encode():raise ValueError('nonce ACK')
    p=json.loads((directory/f'memory-{nonce}.json').read_bytes())
    if p['binding']!=binding or (p['phase'],p['step'])!=(phase,step):raise ValueError('point binding')
    start,stop=p['host_ns']
    if not (begin<=start<=stop<=end and stop-start<1_600_000_000):raise ValueError('CLI deadline or chronology')
    ident=binding['live_identity'];token=hashlib.sha256(json.dumps(['point-v1',ident,phase,step,nonce,binding['boot'],binding['roles']],sort_keys=True,separators=(',',':')).encode()).hexdigest()
    validate(json.dumps(p['point']),token,binding)
    receipt.update(ack_match=True,point_token_match=True,final_provider_begin_ns=time.monotonic_ns(),final_provider_match=False)
    try:
        row=detail()  # Fresh provider GET after callback and ACK, inside the caller's live lock.
        receipt['final_provider']={k:row[k] for k in ('sandboxID','templateID','state')}
        receipt['final_provider']['autoResume']=row.get('lifecycle',{}).get('autoResume')
        if (row['sandboxID'],row['templateID'],row['state'].lower())!=(ident[0],ident[1],'running') or receipt['final_provider']['autoResume']:raise ValueError('provider binding changed')
        receipt['final_provider_match']=True
    finally:
        receipt['final_provider_end_ns']=time.monotonic_ns()
