"""Operator-only two-tool native qualification. Never releases without publishing."""
import argparse
import contextlib
import hashlib
import io
import ipaddress
import json
import os
from pathlib import Path
import subprocess
import time
import tomllib
from urllib.parse import urlsplit

from live_boundary import ROOT, assess, before, boundary, identity, write_receipt
from runpy import run_path


def fixture_reply(command, env):
    result = subprocess.run(command, env=env, capture_output=True, timeout=5)
    if (result.returncode, result.stdout, result.stderr) != (17, b'original', b'diagnostic'):
        raise ValueError('exact fixture CLI stdout, stderr, or exit 17 unavailable')
    return dict(exit_code=result.returncode,
                stdout_sha256=hashlib.sha256(result.stdout).hexdigest(),
                stderr_sha256=hashlib.sha256(result.stderr).hexdigest())


def run(a):
    from checkpoint import Pilot, FREIGHT_CENSUS, FREIGHT_SEED, bind, progress_allows_pause

    a.url = tomllib.loads((a.service/'xdg/aenv/credentials').read_text())['url'].rstrip('/')
    if not ipaddress.ip_address(urlsplit(a.url).hostname).is_loopback:
        raise ValueError('fixture requires the dedicated loopback service')
    a.snapshot, a.step, a.phase, a.pack_census = FREIGHT_SEED, 4, 'trace-before', False
    a.kvm_slot_log = None
    a.freight_live_trace, a.freight_disposable_arm = 'on', 'stock'
    a.output.mkdir(mode=0o700)
    write_receipt(a.output/'freight-live-pins.json', json.loads(a.pins.read_bytes()))
    locate = run_path(str(Path(__file__).with_name('run-pilot.py')))['binding']
    socket = locate(a.service/'server.log', a.sandbox)
    write_receipt(a.output/'bindings.json', {'workload': dict(
        generation=1, socket=socket, allow_zero=False, sandbox_id=a.sandbox)})
    pilot = Pilot(a)
    if {p.stem for p in (pilot.store/'catalog/records').glob('*.json')} != {FREIGHT_SEED}:
        raise ValueError('fixture requires a fresh repository with only the seed')
    cli = a.service.parent/'cli-bundle/aenv'
    env = {**os.environ, 'XDG_CONFIG_HOME': str(a.service/'xdg')}

    def census():
        return subprocess.check_output([cli, 'exec', a.sandbox, 'sh', '-ec', FREIGHT_CENSUS],
                                       env=env, timeout=5, stderr=subprocess.DEVNULL).decode().splitlines()

    idle = census()
    progress_allows_pause(idle, idle)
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
    run(p.parse_args())
