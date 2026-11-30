"""Operator-only native qualification in a fresh disposable service."""
import argparse
import contextlib
import hashlib
import io
import ipaddress
import json
import os
from pathlib import Path
import secrets
import selectors
import subprocess
import time
import tomllib
from urllib.parse import urlsplit

from live_boundary import ROOT, SHA256, assess, before, boundary, identity, write_receipt
from runpy import run_path

CENSUS_LIMIT = 65536
CENSUS_STAGES = {'entry', 'ipv4', 'ipv6', 'separate-namespaces', 'end'} | {
    f'{role}-{stage}' for role in ('zb-workload', 'zb-event-feed')
    for stage in ('lookup', 'membership', 'counts')
}


def marked_census(census, nonce):
    if not SHA256.fullmatch(nonce):
        raise ValueError('invalid census marker nonce')
    emit = f"""freight_mark() {{ printf 'freight-census-v1 {nonce} %s\\n' "$1" >&2 || :; }}"""
    for anchor, marker in (
        ('export LC_ALL=C', f'{emit}\nfreight_mark entry'),
        ('    test -n "$id"', '    freight_mark "$n-lookup"'),
        ('    if [ -n "$children" ]; then shape=nonleaf; fi', '    freight_mark "$n-membership"'),
        ('    threads=$(wc -l <"$root/cgroup.threads")', '    freight_mark "$n-counts"'),
        ('    tcp=$(tcp_count /proc/$id/net/tcp 8)', '    freight_mark ipv4'),
        ('    tcp6=$(tcp_count /proc/$id/net/tcp6 32)', '    freight_mark ipv6'),
        ("    echo 'inflight unchecked'", '    freight_mark separate-namespaces'),
    ):
        anchor += '\n'
        if census.count(anchor) != 1:
            raise ValueError('baseline census marker anchor changed')
        census = census.replace(anchor, f'{anchor}{marker}\n')
    return census + '\nfreight_mark end\n'


def read_census(cmd, env, receipt, nonce, *, timeout=5):
    """Retain host observations and exact marker labels, not command output."""
    frames = {f'freight-census-v1 {nonce} {stage}'.encode(): stage for stage in CENSUS_STAGES}
    now = time.monotonic_ns
    row = dict(nonce=nonce, issue_ns=now(), spawn_ns=None, exit_ns=None, exit_code=None,
               stdout_eof_ns=None, stderr_eof_ns=None, deadline_ns=None, markers={}, outcome='error')
    cutoff = row['cutoff_ns'] = row['issue_ns'] + int(timeout * 1e9)
    stdout, pending, stderr_bytes = bytearray(), b'', 0
    try:
        # Use the same bounded selector pattern as the live point diagnostic.
        with subprocess.Popen(cmd, env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE) as child:
            row['spawn_ns'] = now()
            try:
                with os.fdopen(os.pidfd_open(child.pid), 'rb') as exited, selectors.DefaultSelector() as ready:
                    for stream, label in ((child.stdout, 'stdout'), (child.stderr, 'stderr'), (exited, 'exit')):
                        ready.register(stream, selectors.EVENT_READ, label)
                    while ready.get_map():
                        remaining = (cutoff - now()) / 1e9
                        events = ready.select(max(0, remaining))
                        if not events or now() >= cutoff:
                            row.update(outcome='deadline', deadline_ns=now())
                            raise subprocess.TimeoutExpired('Freight baseline census', timeout)
                        for key, _ in events:
                            label = key.data
                            if label == 'exit':
                                row.update(exit_code=child.wait(), exit_ns=now())
                                ready.unregister(key.fileobj)
                                continue
                            chunk = os.read(key.fd, 4096)
                            if not chunk:
                                row[f'{label}_eof_ns'] = now()
                                ready.unregister(key.fileobj)
                                continue
                            if label == 'stdout':
                                stdout.extend(chunk)
                                if len(stdout) > CENSUS_LIMIT:
                                    raise ValueError('baseline census stdout limit')
                                continue
                            stderr_bytes += len(chunk)
                            if stderr_bytes > CENSUS_LIMIT:
                                raise ValueError('baseline census diagnostic limit')
                            parts = chunk.split(b'\n')
                            for index, part in enumerate(parts):
                                # Discard the entire oversized line, even across reads.
                                if pending is not None:
                                    pending = pending + part
                                    if len(pending) > 128:
                                        pending = None
                                if index < len(parts) - 1:
                                    if pending in frames:
                                        row['markers'].setdefault(frames[pending], now())
                                    pending = b''
                if now() >= cutoff:
                    row.update(outcome='deadline', deadline_ns=now())
                    raise subprocess.TimeoutExpired('Freight baseline census', timeout)
                if row['exit_code'] != 0:
                    row['outcome'] = 'nonzero'
                    raise subprocess.CalledProcessError(row['exit_code'], 'Freight baseline census')
                rows = stdout.decode().splitlines()
                row['outcome'] = 'success'
                return rows
            finally:
                if child.poll() is None:
                    child.kill()
    finally:
        write_receipt(receipt, row)


def fixture_reply(command, env):
    result = subprocess.run(command, env=env, capture_output=True, timeout=5)
    if (result.returncode, result.stdout, result.stderr) != (17, b'original', b'diagnostic'):
        raise ValueError('exact fixture CLI stdout, stderr, or exit 17 unavailable')
    return dict(exit_code=result.returncode,
                stdout_sha256=hashlib.sha256(result.stdout).hexdigest(),
                stderr_sha256=hashlib.sha256(result.stderr).hexdigest())


def require_write_veto(receipt):
    if (receipt.get('candidate') is not False or receipt.get('candidate_reason') != 'concrete_effect'
            or receipt.get('sentinel_mutation') is not True):
        raise ValueError('fixture lacks a qualified sentinel veto')


def optimistic_fixture(a, pilot, bind, cli, env, roster):
    """Require a real file veto, then a real candidate and no-publication release."""
    from checkpoint import Pilot

    a.nomination_block, a.carried_trace, a.progress, a.proposed = '', False, 'eligible', 'checkpoint'
    write_receipt(a.output/'freight-roster.json', roster)
    suffix = 'printf original; printf diagnostic >&2; exit 17'
    path = '/tmp/aries-freight-optimistic-control'
    change = f'(set -C; printf committed > {path})'
    verify = f'test "$(cat {path})" = committed'
    runc = ('runc', 'exec', '--cwd', '/workspace', 'zb-workload', '/bin/sh', '-ec')
    pilot.live_probe('staged-ready')
    pilot.event('freight_fixture_stage', stage='reference')
    reference = fixture_reply([cli, 'exec', a.sandbox, *runc, suffix], env)
    old = None
    for seq, command in enumerate((change, verify), 1):
        a.step, a.phase, a.trace_call_id = seq+3, 'trace-before', f'call_control{seq}'
        argv = (*runc, f'{command}; {suffix}')
        a.trace_argv_sha256 = hashlib.sha256(json.dumps(argv).encode()).hexdigest()
        pilot.event('freight_fixture_stage', stage='pre-tool')
        pilot.live_probe('pre-tool')
        nonce = before(pilot, bind)['nonce']
        if old is not None:
            current = identity(pilot, bind) | {'nonce': nonce}
            if assess(current, old, optimistic=True)['gaps'] != ['current-trace-identity-mismatch']:
                raise ValueError('fixture accepted stale trace on the replacement')
            pilot.event('freight_fixture_stale_rejected', prior_vm=old['sandbox_id'], current_vm=a.sandbox)
        call = dict(sequence=seq, step_id=a.step, source_call_id=a.trace_call_id)
        with (a.output/'events.jsonl').open('a') as events:
            print(json.dumps(dict(event='tool_dispatch', monotonic_ns=time.monotonic_ns(), **call)), file=events, flush=True)
            reply = fixture_reply([cli, 'exec', a.sandbox, f'{ROOT}/guest-trace', '--live', ROOT, nonce, *argv], env)
            if reply != reference:
                raise ValueError('fixture streams or exit differed from the unwrapped command')
            print(json.dumps(dict(event='tool_reply', monotonic_ns=time.monotonic_ns(), **call, **reply)), file=events)
        a.phase, a.next_request_ns = 'consider', time.monotonic_ns()+30_000_000_000
        expected = 'checkpoint' if seq == 1 else 'skip'
        pilot.event('freight_fixture_stage', stage='consider')
        # The fixture exercises the actual provider gate. Expected actions do not enter its rule.
        if pilot.consider(sentinel=path if seq == 1 else None) != dict(action=expected):
            raise ValueError('fixture did not select its required control action')
        old = json.loads((a.output/f'freight-trace-boundary-{a.step}.json').read_bytes())
        if seq == 1:
            require_write_veto(old)
        elif old['candidate'] is not True:
            raise ValueError('fixture lacks its required observed candidate')
        a.phase = expected
        with contextlib.redirect_stdout(io.StringIO()) as ack:
            result = (pilot.checkpoint if seq == 1 else pilot.skip)()
        if ack.getvalue().strip() != '{"suspended": true}':
            raise ValueError('fixture release or pause recheck was not confirmed')
        prior, a.snapshot = a.snapshot, result['snapshot']
        if (a.snapshot == prior) != (seq == 2):
            raise ValueError('fixture changed the wrong publication pointer')
        a.phase, a.step = 'restore', a.step+1
        replacement = pilot.restore()
        if replacement['snapshot'] != a.snapshot or replacement['sandbox'] == a.sandbox:
            raise ValueError('fixture restore did not return a fresh VM on its retained snapshot')
        a.sandbox = replacement['sandbox']
        pilot = Pilot(a)

    a.phase, a.step = 'audit', 0
    pilot.event('freight_fixture_stage', stage='inspect')
    retained = fixture_reply([cli, 'exec', a.sandbox, *runc, f'{verify}; {suffix}'], env)
    if retained != reference:
        raise ValueError('fixture child did not preserve the first change')
    pilot.audit()
    write_receipt(a.output/'fixture-result.json', dict(sandbox_id=a.sandbox, snapshot_id=a.snapshot,
                  actual_tools=2, unwrapped_controls=1, retained_change_verified=True, full_session=False, score=None))


def run(a):
    from checkpoint import FREIGHT_SEED

    a.url = tomllib.loads((a.service/'xdg/aenv/credentials').read_text())['url'].rstrip('/')
    if not ipaddress.ip_address(urlsplit(a.url).hostname).is_loopback:
        raise ValueError('fixture requires the dedicated loopback service')
    a.snapshot, a.step, a.phase, a.pack_census = FREIGHT_SEED, 4, 'trace-before', False
    a.kvm_slot_log = None
    a.freight_live_trace = 'optimistic-execute' if a.optimistic else 'on'
    a.freight_disposable_arm = 'stock'
    a.output.mkdir(mode=0o700)
    if not a.optimistic:
        return run_bound(a)
    from checkpoint import provider_lock

    with provider_lock(a):
        return run_bound(a)


def run_bound(a):
    from checkpoint import Pilot, FREIGHT_CENSUS, FREIGHT_SEED, bind, progress_allows_pause

    write_receipt(a.output/'freight-live-pins.json', json.loads(a.pins.read_bytes()))
    locate = run_path(str(Path(__file__).with_name('run-pilot.py')))['binding']
    socket = locate(a.service/'server.log', a.sandbox)
    write_receipt(a.output/'bindings.json', {'workload': dict(
        generation=1, socket=socket, allow_zero=False, sandbox_id=a.sandbox)})
    pilot = Pilot(a)
    pilot.event('freight_fixture_stage', stage='initial_binding')
    if {p.stem for p in (pilot.store/'catalog/records').glob('*.json')} != {FREIGHT_SEED}:
        raise ValueError('fixture requires a fresh repository with only the seed')
    cli = a.service.parent/'cli-bundle/aenv'
    env = {**os.environ, 'XDG_CONFIG_HOME': str(a.service/'xdg')}

    def census():
        return subprocess.check_output([cli, 'exec', a.sandbox, 'sh', '-ec', FREIGHT_CENSUS],
                                       env=env, timeout=5, stderr=subprocess.DEVNULL).decode().splitlines()

    pilot.event('freight_fixture_stage', stage='baseline_census')
    if a.optimistic:
        nonce = secrets.token_hex(32)
        idle = read_census([cli, 'exec', a.sandbox, 'sh', '-ec', marked_census(FREIGHT_CENSUS, nonce)],
                           env, a.output/'baseline-census-progress.json', nonce, timeout=15)
    else:
        idle = census()
    progress_allows_pause(idle, idle)
    if a.optimistic:
        return optimistic_fixture(a, pilot, bind, cli, env, idle)
    argv = ('/bin/sh', '-ec', 'printf original; printf diagnostic >&2; exit 17')
    begin = time.monotonic_ns()
    reference = fixture_reply([cli, 'exec', a.sandbox, *argv], env)
    pilot.event('freight_fixture_unwrapped_reference', begin_ns=begin, sandbox_id=a.sandbox, **reference)
    old = None
    for seq in (1, 2):
        a.phase = 'trace-before'
        a.step, a.trace_call_id = seq+3, f'local-fixture-{seq}'
        a.trace_argv_sha256 = hashlib.sha256(json.dumps(argv).encode()).hexdigest()
        pilot.live_probe('pre-tool')
        nonce = before(pilot, bind)['nonce']
        if old is not None:
            current = identity(pilot, bind) | {'nonce': nonce}
            if assess(current, old)['status'] != 'trace_unknown':
                raise ValueError('prior live generation evidence passed the new binding')
            pilot.event('freight_fixture_stale_rejected', prior_vm=old['sandbox_id'], current_vm=a.sandbox)
        call = dict(sequence=seq, step_id=a.step, source_call_id=a.trace_call_id)
        dispatch = call | {'monotonic_ns': time.monotonic_ns()}
        reply = fixture_reply([cli, 'exec', a.sandbox, f'{ROOT}/guest-trace', '--live', ROOT, nonce, *argv], env)
        end = call | reply | {'monotonic_ns': time.monotonic_ns()}
        if reply != reference:
            raise ValueError('fixture streams or exit differed from the unwrapped command')
        pilot.event('freight_fixture_tool_reply', dispatch_ns=dispatch['monotonic_ns'], **end)
        pilot.live_probe('first-reply')
        if not progress_allows_pause(census(), idle):
            raise ValueError('fixture progress refused before export')
        old = boundary(pilot, bind, dispatch, end)
        if (old['coverage'].get('exit_comparison') != 'match' or not old.get('terminal')
                or not progress_allows_pause(census(), idle)):
            raise ValueError('fixture lacks terminal native trace or post-export progress proof')
        if seq == 1:
            pilot.live_probe('pre-publish')
            if not progress_allows_pause(census(), idle):
                raise ValueError('fixture progress refused before publish')
            a.phase = 'checkpoint'
            # The stock provider emits only an exit ACK here. Never print a token.
            with contextlib.redirect_stdout(io.StringIO()) as ack:
                saved = pilot.checkpoint()
            if json.loads(ack.getvalue()) != {'suspended': True} or saved['snapshot'] == a.snapshot:
                raise ValueError('fixture stock publication or source exit unverified')
            a.snapshot, a.phase, a.step = saved['snapshot'], 'restore', 5
            restored = pilot.restore()
            if restored['snapshot'] != a.snapshot or restored['sandbox'] == a.sandbox:
                raise ValueError('fixture stock restore did not produce a fresh replacement')
            a.sandbox = restored['sandbox']
            pilot = Pilot(a)
    a.phase, a.step = 'audit', 0
    pilot.audit()
    write_receipt(a.output/'fixture-result.json', dict(sandbox_id=a.sandbox, snapshot_id=a.snapshot,
                                                      actual_tools=2, unwrapped_controls=1,
                                                      full_session=False, score=None))


if __name__ == '__main__':
    from checkpoint import uid

    os.umask(0o077)
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('service', type=Path)
    p.add_argument('sandbox', type=uid)
    p.add_argument('output', type=Path)
    p.add_argument('pins', type=Path)
    p.add_argument('--optimistic', action='store_true')
    args = p.parse_args()
    try:
        run(args)
    except Exception as error:
        if not args.optimistic:
            raise
        p.exit(1, f'Freight optimistic control stopped: {type(error).__name__}\n')
