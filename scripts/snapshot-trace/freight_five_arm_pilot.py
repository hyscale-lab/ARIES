#!/usr/bin/env python3
"""S1 shadow pilot: one full Freight replay with the direct tool trace, in the F1C scope.

Runs as root inside the namespaces of the F1 scope (the way the earlier kits ran
inside their service). Model: optimistic-real-freight-pair-v2/pilot.py.
Usage: pilot.py KIT SCOPE RUN [off|direct-shadow|direct-execute|resident|stock-all|machinery|direct-execute-clean]
"""
import ast, hashlib, json, os, pwd, subprocess as sp, sys, time
from pathlib import Path as P
from pair_cleanup import canonical, cleanup

os.umask(0o077)
kit, scope, run = P(sys.argv[1]).resolve(), P(sys.argv[2]), sys.argv[3]
MODE = sys.argv[4] if len(sys.argv) > 4 else 'direct-shadow'; assert MODE in ('off', 'direct-shadow', 'direct-execute', 'resident', 'stock-all', 'machinery', 'direct-execute-clean')
base = P('/local/zb-study3-stock'); src = base/'freight-dispatch-shift'
snap = '01a22655-3ec1-79b1-bdff-6e8f54771b9b'
ARTIFACT = 'c9b3af973c3ae78b1f16e9a84066676136d6c62a6d1206ee260cabded38f6363  /workspace/dispatch'
INDEPENDENT = 'b043a4953bb3c2b6c7404d67ca84446e477bca34d3ec676094c130743bd7be95'
META = 'b84924656e9ad59cdff56650a616132f83b4743723faafebb5611c7271ecd63f'
TRACER = 'd8debd7edd4ddbb4d1e7719f261c31865b1df31d9800872721cc845b759faccf'
VERIFIER = 'c7c7eb0638cdf8d6caa1fb7977349e761513a0d5aec426529fdeb95420381bc9'
POINTS = {'guest-point': '9ebfa528c6f82467cd7e6d3e121005f53fe58d784e6aad83de899cc29f49659a',
          'live-export': '6ed5815c711c58af745a4bd02d9937af6e6c0636061cd40a2f3bab0ca304510e'}
DROOT = '/workload/rootfs/opt/aries-freight-direct'   # inside the container: /opt/aries-freight-direct
LIVE = '/run/aries-freight-live'                        # the existing guest probes of the earlier kits
WRAPPER = '15ee17c623c61e3ed341e313b0637a02ba14e03a9cd2deb47d32eed5ad118995'   # kit trace-wrap, staged as the tracer of arm machinery
# Five-arm set: arm -> (runner --freight-live-trace, FREIGHT_POLICY, FREIGHT_REMOVE_CALL_DIR); None is unset.
# The existing arms do not change: their name is the trace mode and the two variables are not touched.
FIVE = {'resident': ('off', 'resident', None), 'stock-all': ('off', 'no-deadline', None),
        'machinery': ('direct-execute', 'resident', None), 'direct-execute-clean': ('direct-execute', None, '1')}
ARM = MODE; MODE, POLICY, REMOVE = FIVE.get(MODE, (MODE, None, None))
# The wrapper's startup cost in the guest: 20 runs around a no-op tool, then 20 runs of the bare tool.
STARTUP = r'''import json, shutil, statistics, subprocess, time
root, tracer = '/opt/aries-freight-direct/startup-%d', '/opt/aries-freight-direct/strace'
def elapsed(cmd):
    begin = time.monotonic_ns()
    done = subprocess.run(cmd, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    return time.monotonic_ns() - begin, done.returncode
def series(wrapped):
    rows, codes = [], []
    for n in range(20):
        call = root % n
        cmd = [tracer, '--freight-evidence', call, '0' * 64, '0', '0', '--', '/bin/true'] if wrapped else ['/bin/true']
        ns, code = elapsed(cmd); rows.append(ns); codes.append(code)
        if wrapped:
            shutil.rmtree(call, ignore_errors=True)
    return dict(ns=rows, exit_codes=codes, median_ns=statistics.median(rows))
print(json.dumps(dict(wrapped=series(True), bare=series(False))))'''

prep = kit/'prepared'; assert not prep.exists(); prep.mkdir(mode=0o700); out = prep/'out'
cli = str(base/'cli-bundle/aenv'); env = dict(os.environ, XDG_CONFIG_HOME=str(scope/'xdg'))
def call(*a, timeout=180):
    return sp.check_output([cli, *map(str, a)], env=env, timeout=timeout, stderr=sp.PIPE)
def ls(): return json.loads(call('list', '--output', 'json'))
def records(): return sorted(p.stem for p in (scope/'home/snapshot-store/repository/catalog/records').glob('*.json'))
sha = lambda p: hashlib.sha256(P(p).read_bytes()).hexdigest()
assert not ls(); assert records() == [snap]
assert not sp.check_output(['ip', 'route', 'show', 'default']).strip() and not sp.check_output(['ip', '-6', 'route', 'show', 'default']).strip()
sp.run(['sha256sum', '--quiet', '-c', 'sha256sums'], cwd=kit, check=True)
assert sha(src/'metadata.json') == META and sha(kit/'runner') == 'a14157174c2346239eabf0b7fb8758c51ff6ac3f70101d16a1343ba3c8ffcfbc'
assert [sha(src/f) for f in ('trajectory', 'rollout')] == ['9608586b29c936f380fcf5fe0c794e9c3d50065b81ef3af58ad922414ff16cc5', '4d7eceddbb8536243ea37d17d60fb4feb0c69039f07cca1c608c97b157b82d84']
r = dict(arm=MODE, mode=MODE, catalog_before=records(), started_ns=time.monotonic_ns(), scope=str(scope), run=run)
# The runner inherits the two variables. A stray value in the operator shell must never change an arm: remove both
# for every arm, then set what the arm needs (nothing for the three existing arms).
for name, value in (('FREIGHT_POLICY', POLICY), ('FREIGHT_REMOVE_CALL_DIR', REMOVE)):
    os.environ.pop(name, None)
    if value is not None: os.environ[name] = value
if ARM in FIVE:
    r.update(arm=ARM, policy=POLICY, freight_env={n: os.environ[n] for n in ('FREIGHT_POLICY', 'FREIGHT_REMOVE_CALL_DIR') if n in os.environ})
def dump():
    tmp = prep/'result.tmp'; tmp.write_text(json.dumps(r, indent=2)); tmp.replace(prep/'result.json')
dump(); vm = None; issued = False; stage = 'initial-start'; failed = False
try:
    issued = True; r['start_issued'] = True; dump()
    vm = canonical(call('start', '-d', '--timeout', '1800', snap).decode().strip()); r['source_vm'] = vm; dump(); stage = 'setup'
    assert next(x['templateID'] for x in ls() if x['sandboxID'] == vm) == snap
    call('exec', vm, 'runc', 'exec', 'zb-workload', 'sh', '-ec',
         'test ! -e /workspace/dispatch; python3 -c "import urllib.request as u; assert u.urlopen(\'http://event-feed:8080/health\', timeout=2).status == 200"')
    probe = next(ast.literal_eval(x.value) for x in ast.parse((kit/'scripts/zb-trace/stock/checkpoint.py').read_text()).body
                 if isinstance(x, ast.Assign) and getattr(x.targets[0], 'id', '') == 'FREIGHT_CENSUS')
    roster = call('exec', vm, 'sh', '-ec', probe).decode().splitlines()
    (prep/'roster.json').write_text(json.dumps(roster)); (prep/'restored-id').write_text(vm); (prep/'snapshot.txt').write_text('Created snapshot ' + snap)
    r['staged_ns'] = time.monotonic_ns(); dump(); stage = 'stage-probes'
    call('exec', vm, 'sh', '-ec', f'umask 077; mkdir -m700 {LIVE}; mount -t tmpfs -o size=64m,mode=0700,nosuid,nodev tmpfs {LIVE}; mkdir -m700 {LIVE}/calls; : >{LIVE}/activity; chmod 600 {LIVE}/activity')
    for name, h in POINTS.items():
        assert sha(kit/name) == h; call('upload', vm, kit/name, LIVE + '/' + name); call('exec', vm, 'chmod', '500', LIVE + '/' + name)
        assert call('exec', vm, 'sha256sum', LIVE + '/' + name).decode().split()[0] == h
    stage = 'stage-direct'
    if MODE == 'off':
        # run-pilot.py copies this document for every non-direct mode, and off never reads it (the only reader is live_boundary.py:208, inside identity(), which only Pilot.audit calls, in the optimistic modes).
        (prep/'freight-live-pins.json').write_text(json.dumps({'live-export': POINTS['live-export'], 'strace': TRACER}))
    elif ARM == 'machinery':
        # The pass-through wrapper takes the tracer path; verify.py is the kit file. No ptrace runs in this arm.
        call('exec', vm, 'sh', '-ec', f'test -d /workload/rootfs/opt && test ! -e {DROOT} && mkdir -m 700 {DROOT}')
        for name, mode, h, source in (('strace', '500', WRAPPER, 'trace-wrap'), ('verify.py', '400', VERIFIER, 'verify.py')):
            call('upload', vm, kit/source, DROOT + '/' + name); call('exec', vm, 'chmod', mode, DROOT + '/' + name)
            assert call('exec', vm, 'sha256sum', DROOT + '/' + name).decode().split()[0] == h
        # C1b pattern: owner equal to the workload UID, so the tracer can create call directories.
        staged = call('exec', vm, 'runc', 'exec', '--user', '0:0', 'zb-workload', 'sh', '-ec',
                      f'[ "$(id -u)" = 0 ] && [ ! -L /opt/aries-freight-direct ] && chown 0:0 /opt/aries-freight-direct /opt/aries-freight-direct/strace /opt/aries-freight-direct/verify.py && chmod 700 /opt/aries-freight-direct && ls -lan /opt/aries-freight-direct && test -w /opt/aries-freight-direct')
        # D14: the wrapper's startup cost, measured in the guest as the same user that runs the tracer.
        measured = call('exec', vm, 'runc', 'exec', 'zb-workload', '/usr/bin/python3', '-I', '-B', '-c', STARTUP)
        (prep/'direct-staging.txt').write_bytes(staged + b'wrapper-startup ' + measured); r['direct_staged_ns'] = time.monotonic_ns(); dump()
    else:
        call('exec', vm, 'sh', '-ec', f'test -d /workload/rootfs/opt && test ! -e {DROOT} && mkdir -m 700 {DROOT}')
        for name, mode, h in (('strace', '500', TRACER), ('verify.py', '400', VERIFIER)):
            call('upload', vm, kit/name, DROOT + '/' + name); call('exec', vm, 'chmod', mode, DROOT + '/' + name)
            assert call('exec', vm, 'sha256sum', DROOT + '/' + name).decode().split()[0] == h
        # C1b pattern: owner equal to the workload UID, so the tracer can create call directories.
        staged = call('exec', vm, 'runc', 'exec', '--user', '0:0', 'zb-workload', 'sh', '-ec',
                      f'[ "$(id -u)" = 0 ] && [ ! -L /opt/aries-freight-direct ] && chown 0:0 /opt/aries-freight-direct /opt/aries-freight-direct/strace /opt/aries-freight-direct/verify.py && chmod 700 /opt/aries-freight-direct && ls -lan /opt/aries-freight-direct && test -w /opt/aries-freight-direct')
        (prep/'direct-staging.txt').write_bytes(staged); r['direct_staged_ns'] = time.monotonic_ns(); dump()
    (prep/'role-bindings').mkdir(mode=0o700)
    os.environ.update(STOCK_REPLAY_BINARY=str(kit/'runner'), POINT_BINDINGS=str(prep/'role-bindings'),
                      FREIGHT_LIVE_PROBE=str(kit/'scripts/zb-trace/stock/callback.py'))
    time.sleep(30); r['runner_begin_ns'] = time.monotonic_ns(); dump(); stage = 'replay'
    with (prep/'pilot.log').open('xb') as log:
        r['exit'] = sp.run([sys.executable, '-B', str(kit/'scripts/zb-trace/stock/run-pilot.py'), str(prep), str(out),
                            '--base', str(base), '--service', scope.name, '--tb41-dir', str(src), '--checkpoint',
                            '--freight-disposable-arm', 'stock', '--freight-live-trace', MODE],
                           stdout=log, stderr=sp.STDOUT).returncode
    r['replay_end_ns'] = time.monotonic_ns(); r['catalog_after'] = records(); assert r['exit'] == 0; stage = 'final-oracle'
    final = (out/'final-sandbox-id').read_text().strip(); r['inspection_vm'] = final; r['oracle_begin_ns'] = time.monotonic_ns()
    r['independent_check'] = hashlib.sha256(call('exec', final, 'runc', 'exec', '--cwd', '/workspace', 'zb-workload', 'bash', '-lc',
                                                 json.loads((src/'metadata.json').read_bytes())['final_script'], timeout=600)).hexdigest()
    r['artifact'] = (out/'output.sha256').read_text().strip()
    r['oracle_match'] = r['artifact'] == ARTIFACT; r['oracle_end_ns'] = time.monotonic_ns()
    assert r['oracle_match'] and r['independent_check'] == INDEPENDENT
except Exception as e:
    failed = True; r.setdefault('first_error', {'stage': stage, 'error': type(e).__name__, 'text': str(e)[:300]}); dump()
finally:
    life = out/'lifecycle.jsonl'
    def evidence(): return [json.loads(l) for l in life.read_bytes().splitlines() if l.endswith(b'}')] if life.is_file() else []
    try:
        cleaned = cleanup(r, dump, vm, issued, snap, evidence, ls, lambda owner: call('delete', owner), records, time.monotonic_ns)
    except Exception as e:
        cleaned = False; r['cleanup_error'] = {'stage': 'lineage', 'error': type(e).__name__, 'text': str(e)[:300]}; dump()
    r['retention_begin_ns'] = time.monotonic_ns(); dump()
    if cleaned and not failed: time.sleep(30)
    r['retention_end_ns'] = time.monotonic_ns(); dump()
    # hand the prepared tree to the operator (class a: root created it, the operator reads it)
    try:
        uid, gid = int(os.environ['SUDO_UID']), int(os.environ['SUDO_GID'])
        for p in [prep, *prep.rglob('*')]: os.chown(p, uid, gid)
    except (KeyError, ValueError, OSError) as e:
        r['handover_error'] = type(e).__name__; dump()
sys.exit(0 if cleaned and not failed and r.get('empty_after') else 1)
