"""Five-arm kit: focused synthetic checks (ticket items 1 to 6).

Usage (scratch copy of the new kit only):
  FIVE_ARM_KIT=<scratch kit> FIVE_ARM_CONTROL=<scratch copy of the control kit> \
  PYTHONPATH=<scratch kit>/scripts/zb-trace/stock python3 -B FIVE-ARM-check.py -v
Internal use by item 6 (one pilot.py run under a mocked CLI):
  python3 -B FIVE-ARM-check.py probe <pilot.py> <kit> <scope> <arm>
"""
import ast
import difflib
import hashlib
import json
import os
import re
import shutil
import signal
import stat
import subprocess
import sys
import tempfile
import time
import types
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

import checkpoint
import live_boundary
from checkpoint import FREIGHT_SEED, FREIGHT_STEPS, Pilot
from test_freight_release import IDLE_ROSTER

KIT = Path(os.environ['FIVE_ARM_KIT']).resolve()
assert Path(checkpoint.__file__).resolve() == KIT/'scripts/zb-trace/stock/checkpoint.py', checkpoint.__file__
assert Path(live_boundary.__file__).resolve().parent == Path(checkpoint.__file__).resolve().parent
DROOT = '/opt/aries-freight-direct'   # the tracer path inside the workload container
PILOT_DROOT = '/workload/rootfs/opt/aries-freight-direct'   # the same directory for the stock CLI upload (pilot.py)
VARIABLES = ('FREIGHT_POLICY', 'FREIGHT_REMOVE_CALL_DIR')
# Pilot arm -> (runner --freight-live-trace, FREIGHT_POLICY, FREIGHT_REMOVE_CALL_DIR, tracer staged at DROOT/strace)
TABLE = {'resident': ('off', 'resident', None, None), 'stock-all': ('off', 'no-deadline', None, None),
         'machinery': ('direct-execute', 'resident', None, 'trace-wrap'),
         'direct-execute': ('direct-execute', None, None, 'strace'),
         'direct-execute-clean': ('direct-execute', None, '1', 'strace')}
BOOT = '11e96a76-fc54-4bf2-a36e-ae9976ca027d'
CLEAN_ENV = {k: v for k, v in os.environ.items() if k not in VARIABLES}


def make_pilot(root, mode, step, replies, *, progress='eligible', proposed='checkpoint', next_request_ns=0):
    """One Pilot fixture. replies: (sequence, step_id, exit_code) rows of the runner events."""
    a = SimpleNamespace(phase='consider', service=root, output=root, url='http://127.0.0.1:1', sandbox='vm',
                        snapshot='own-child', step=step, freight_live_trace=mode, proposed=proposed, progress=progress,
                        nomination_block='', carried_trace=False, next_request_ns=next_request_ns,
                        trace_call_id='call_abc', trace_argv_sha256='a'*64, trace_tool='/bin/true')
    credentials = root/'xdg/aenv/credentials'
    credentials.parent.mkdir(parents=True)
    credentials.write_text(f'url = "{a.url}"\n')
    (root/'bindings.json').write_text(json.dumps({'workload': dict(
        sandbox_id=a.sandbox, generation=2, socket='/vm.socket', allow_zero=False)}))
    (root/'freight-roster.json').write_text(json.dumps(IDLE_ROSTER))
    with (root/'events.jsonl').open('w') as stream:
        for sequence, step_id, exit_code in replies:
            for event in ('tool_request', 'tool_dispatch', 'tool_reply'):
                stream.write(json.dumps(dict(event=event, step_id=step_id, sequence=sequence, source_call_id='call_abc',
                                             exit_code=exit_code, monotonic_ns=2**62))+'\n')
    pilot = Pilot(a)
    records = pilot.store/'catalog/records'
    records.mkdir(parents=True)
    for snapshot in (FREIGHT_SEED, a.snapshot):
        (records/f'{snapshot}.json').write_text(json.dumps(dict(
            id=snapshot, committed={'memory_startup': True}, source={'Sandbox': {'source_sandbox_id': 'seed-vm'}})))
    return pilot


def events(pilot):
    return [json.loads(line) for line in pilot.events.read_text().splitlines()]


def devnull_bind(_socket):
    return '/proc/88', os.open(os.devnull, os.O_RDONLY), 88, 25


# 1. FREIGHT_POLICY=resident with off *********************************************************************************
class ResidentOffTest(unittest.TestCase):
    def check(self, root, now_value, deadline, progress, proposed, probes):
        pilot = make_pilot(root, 'off', FREIGHT_STEPS[1], [(1, FREIGHT_STEPS[0], 0), (2, FREIGHT_STEPS[1], 0)],
                           progress=progress, proposed=proposed, next_request_ns=deadline)
        env = {'FREIGHT_POLICY': 'resident', 'FREIGHT_LIVE_PROBE': '/kit/callback.py' if probes else '',
               'POINT_BINDINGS': '/prep/role-bindings' if probes else ''}
        with patch('checkpoint.now', return_value=now_value), patch(
            'live_boundary.boundary', side_effect=AssertionError('boundary must not run'),
        ), patch('live_boundary.direct_boundary', side_effect=AssertionError('direct_boundary must not run')), patch.object(
            pilot, 'census', side_effect=AssertionError('no pause census under the resident policy'),
        ), patch.object(pilot, 'live_probe', wraps=pilot.live_probe) as probe, patch.object(
            pilot, 'host_cut', wraps=pilot.host_cut) as cut, patch('probe_adapter.measured') as measured, patch(
            'host_cut.edge') as edge, patch.dict('os.environ', env, clear=True):
            result = pilot.consider()
        self.assertEqual(result, {'action': 'live'})
        receipt = events(pilot)[-1]
        self.assertEqual((receipt['event'], receipt['action'], receipt['reason']), ('freight_boundary', 'live', 'resident_policy'))
        self.assertEqual(receipt['trace_status'], 'off')
        self.assertNotIn('trace_nonce', receipt)
        self.assertNotIn('call_dirs_removed', receipt)
        self.assertEqual([c.args[0] for c in probe.call_args_list], ['first-reply'])   # no pre-publish probe
        self.assertEqual([c.args[0] for c in cut.call_args_list], ['first-reply'])
        if probes:
            self.assertEqual([c.args[1] for c in measured.call_args_list], ['first-reply'])
            self.assertEqual([c.args[1] for c in edge.call_args_list], ['first-reply'])
        else:
            measured.assert_not_called()
            edge.assert_not_called()

    def test_consider_is_live_with_the_first_reply_probe_and_cut(self):
        for label, now_value, deadline in (('before deadline', 100, 101), ('at deadline', 101, 101), ('no deadline', 100, 0)):
            for progress, proposed in (('eligible', 'checkpoint'), ('tool_progress', 'live'), ('no_following_work', 'live')):
                for probes in (False, True):
                    with self.subTest(case=label, progress=progress, probes=probes), tempfile.TemporaryDirectory() as directory:
                        self.check(Path(directory), now_value, deadline, progress, proposed, probes)

    def run_phase(self, phase, mode, policy, *extra, step='0'):
        """checkpoint.py __main__ with a service directory that does not exist: no file, guest or provider access is possible."""
        with tempfile.TemporaryDirectory() as directory:
            argv = [sys.executable, '-B', str(KIT/'scripts/zb-trace/stock/checkpoint.py'), phase, '/nonexistent-service',
                    directory, 'http://127.0.0.1:1', '11111111-2222-4333-8444-555555555555', FREIGHT_SEED, step,
                    '--freight-disposable-arm', 'stock']
            argv += ['--freight-live-trace', mode] if mode else []
            argv += list(extra)
            env = dict(CLEAN_ENV, PYTHONDONTWRITEBYTECODE='1')
            if policy:
                env['FREIGHT_POLICY'] = policy
            done = subprocess.run(argv, env=env, capture_output=True, text=True, timeout=60)
            return done.returncode, done.stderr

    def test_mutating_phases_are_refused_before_pilot_construction(self):
        cases = [('checkpoint', 'off'), ('restore', 'off'), ('inspection', 'off'), ('prefix-audit', ''),
                 ('checkpoint', 'direct-execute'), ('restore', 'direct-execute'), ('inspection', 'direct-execute'),
                 ('skip', 'direct-execute')]
        for phase, mode in cases:
            with self.subTest(phase=phase, mode=mode):
                code, err = self.run_phase(phase, mode, 'resident')
                self.assertEqual(code, 2, err)
                self.assertIn('the resident policy refuses a mutating phase', err)
                self.assertNotIn('FileNotFoundError', err)
        # The allowed phases pass the guard and stop at the first file read of Pilot().
        for mode, phase, extra in (('off', 'audit', ()), ('off', 'trace-probe', ()),
                                   ('off', 'consider', ('--progress', 'eligible', '--proposed', 'checkpoint')),
                                   ('direct-execute', 'trace-before', ('--trace-call-id', 'call_abc', '--trace-argv-sha256', 'a'*64,
                                                                      '--trace-tool', '/bin/true')),
                                   ('direct-execute', 'consider', ('--progress', 'eligible', '--proposed', 'checkpoint'))):
            with self.subTest(allowed=phase, mode=mode):
                code, err = self.run_phase(phase, mode, 'resident', *extra, step='4')
                self.assertEqual(code, 1, err)
                self.assertIn('FileNotFoundError', err)
                self.assertNotIn('refuses a mutating phase', err)
        # Without the policy the mutating phases are not refused by the guard.
        for phase, mode in cases[:3]:
            with self.subTest(unset=phase):
                code, err = self.run_phase(phase, mode, None)
                self.assertEqual(code, 1, err)
                self.assertIn('FileNotFoundError', err)

    def test_audit_is_read_only_with_zero_publications(self):
        detail = dict(sandboxID='vm', templateID='own-child', state='Running', envdAccessToken='t')
        for mode in ('off', 'direct-execute'):
            with self.subTest(mode=mode), tempfile.TemporaryDirectory() as directory:
                pilot = make_pilot(Path(directory), mode, FREIGHT_STEPS[-1], [(n, s, 0) for n, s in enumerate(FREIGHT_STEPS, 1)])
                pilot.event('freight_boundary', sequence=1, action='live', reason='resident_policy')
                with patch.object(pilot, 'census', return_value=IDLE_ROSTER), patch.object(
                        pilot, 'api', return_value=detail) as api, patch('urllib.request.urlopen') as urlopen, patch.dict(
                        'os.environ', {'FREIGHT_POLICY': 'resident'}, clear=True):
                    urlopen.side_effect = AssertionError('network')
                    result = pilot.audit()
                self.assertEqual(result, {})
                self.assertEqual([tuple(c.args) for c in api.call_args_list], [] if mode == 'off' else [('GET', '/sandboxes/vm')])
                names = [e['event'] for e in events(pilot)]
                self.assertFalse(set(names) & {'published', 'source_exit', 'restore_created', 'pack_built', 'freight_skip_begin'})
                self.assertEqual(pilot.work['sandbox_id'], pilot.a.sandbox)   # the runner writes this id after audit
                self.assertFalse(pilot.work['allow_zero'])
                if mode == 'direct-execute':
                    ready = [e for e in events(pilot) if e['event'] == 'freight_oracle_ready']
                    self.assertEqual([(e['sandbox_id'], e['snapshot_id']) for e in ready], [(pilot.a.sandbox, pilot.a.snapshot)])
                else:
                    self.assertEqual(names, ['freight_boundary'])


# 2. FREIGHT_POLICY=resident with direct-execute ***********************************************************************
class ResidentDirectTest(unittest.TestCase):
    def test_export_and_verifier_run_as_in_direct_boundary(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            step = FREIGHT_STEPS[0]
            pilot = make_pilot(root, 'direct-execute', step, [(1, step, 0)])
            calls = []

            def guest_exec(_pilot, *argv):
                calls.append(list(argv))
                if argv[:2] == ('cat', '/proc/sys/kernel/random/boot_id'):
                    return SimpleNamespace(returncode=0, stdout=(BOOT+'\n').encode(), stderr=b'')
                if argv[0] == 'cat':
                    return SimpleNamespace(returncode=0, stdout=b'', stderr=b'')      # the wrapper's empty syscalls file
                return SimpleNamespace(returncode=1, stdout=b'', stderr=b'Invalid receipt or incomplete capture')

            with patch('checkpoint.bind', side_effect=devnull_bind), patch.object(pilot, 'api', return_value=dict(
                    sandboxID='vm', templateID='own-child', state='Running', envdAccessToken='t')), patch(
                    'live_boundary.guest_exec', side_effect=guest_exec), patch('checkpoint.now', return_value=100):
                nonce = pilot.trace_before()['nonce']
                with patch.object(pilot, 'census', side_effect=AssertionError('no pause census')), patch.object(
                        pilot, 'live_probe', wraps=pilot.live_probe) as probe, patch.dict('os.environ', {'FREIGHT_POLICY': 'resident'}, clear=True):
                    result = pilot.consider()
            self.assertEqual(result, {'action': 'live'})
            self.assertEqual([c.args[0] for c in probe.call_args_list], ['first-reply'])
            exports = [c for c in calls if c[0] == 'cat' and c[1].endswith('/syscalls')]
            verifiers = [c for c in calls if c[0] == '/usr/bin/python3']
            self.assertEqual(exports, [['cat', DROOT + f'/call-1-{nonce}/syscalls']])
            self.assertEqual(verifiers, [['/usr/bin/python3', '-B', DROOT + '/verify.py', DROOT + f'/call-1-{nonce}', nonce, 1, 2, BOOT, '/bin/true', 0]])
            self.assertEqual(sorted(p.name for p in root.iterdir() if p.name.startswith('freight-')), sorted([
                'freight-roster.json', 'freight-trace-before-4.json', 'freight-trace-boundary-4.json',
                f'freight-direct-1-{nonce}.json', f'freight-direct-1-{nonce}.syscalls']))
            self.assertEqual((root/f'freight-direct-1-{nonce}.syscalls').read_bytes(), b'')
            row = json.loads((root/f'freight-direct-1-{nonce}.json').read_bytes())
            self.assertEqual((row['verifier_exit'], row['syscalls_export']['bytes'], row['status']), (1, 0, 'trace_unknown'))
            decision = json.loads((root/'freight-trace-boundary-4.json').read_bytes())
            self.assertEqual((decision['nonce'], decision['status'], decision['candidate']), (nonce, 'trace_unknown', False))
            self.assertEqual([e['event'] for e in events(pilot)], ['freight_trace_bound', 'freight_trace_decision', 'freight_boundary'])
            receipt = events(pilot)[-1]
            self.assertEqual((receipt['action'], receipt['reason'], receipt['mode'], receipt['trace_status']),
                             ('live', 'resident_policy', 'direct-execute', 'trace_unknown'))
            self.assertEqual(receipt['trace_nonce'], nonce)
            self.assertNotIn('call_dirs_removed', receipt)

    def test_running_first_reply_skips_the_boundary(self):
        for mode in ('direct-execute', 'off'):
            with self.subTest(mode=mode), tempfile.TemporaryDirectory() as directory:
                pilot = make_pilot(Path(directory), mode, FREIGHT_STEPS[0], [(1, FREIGHT_STEPS[0], -1)])
                with patch('live_boundary.direct_boundary', side_effect=AssertionError('the tracer still runs')), patch(
                        'live_boundary.guest_exec', side_effect=AssertionError('no guest call')), patch.object(
                        pilot, 'census', side_effect=AssertionError('no pause census')), patch('checkpoint.now', return_value=100), patch.dict(
                        'os.environ', {'FREIGHT_POLICY': 'resident'}, clear=True):
                    self.assertEqual(pilot.consider(), {'action': 'live'})
                receipt = events(pilot)[-1]
                # The first reply still runs: the reason of the control kit, in every mode, so a report can tell this
                # boundary from a resident-policy one. The boundary does not run; the action stays live.
                self.assertEqual((receipt['action'], receipt['reason']), ('live', 'first_reply_running'))
                self.assertEqual(receipt['trace_status'], 'not_acquired' if mode == 'direct-execute' else 'off')
                self.assertNotIn('call_dirs_removed', receipt)


# 3. FREIGHT_POLICY=no-deadline with off ******************************************************************************
class NoDeadlineTest(unittest.TestCase):
    def check(self, root, now_value, deadline, policy):
        pilot = make_pilot(root, 'off', FREIGHT_STEPS[0], [(1, FREIGHT_STEPS[0], 0)], next_request_ns=deadline)
        env = dict(CLEAN_ENV, FREIGHT_LIVE_PROBE='', POINT_BINDINGS='')
        if policy:
            env['FREIGHT_POLICY'] = policy
        with patch('checkpoint.now', return_value=now_value), patch(
            'live_boundary.boundary', side_effect=AssertionError('boundary must not run'),
        ), patch('live_boundary.direct_boundary', side_effect=AssertionError('direct_boundary must not run')), patch.object(
            pilot, 'census', return_value=IDLE_ROSTER), patch.object(pilot, 'live_probe', wraps=pilot.live_probe) as probe, patch.dict(
            'os.environ', env, clear=True):
            result = pilot.consider()
        return result, events(pilot)[-1], [c.args[0] for c in probe.call_args_list]

    def test_elapsed_deadline_does_not_veto(self):
        for label, now_value, deadline in (('before', 100, 101), ('at', 101, 101), ('after', 102, 101)):
            for policy in ('no-deadline', None):
                expected = ('checkpoint', 'stock_checkpoint') if policy == 'no-deadline' or now_value < deadline else (
                    'live', 'next_request_already_due')
                with self.subTest(case=label, policy=policy), tempfile.TemporaryDirectory() as directory:
                    result, receipt, probes = self.check(Path(directory), now_value, deadline, policy)
                    self.assertEqual(result, {'action': expected[0]})
                    self.assertEqual((receipt['action'], receipt['reason']), expected)
                    self.assertEqual(probes, ['first-reply', 'pre-publish'])
                    self.assertEqual(receipt['trace_status'], 'off')

    def test_deadline_stays_in_the_helper_arguments(self):
        with tempfile.TemporaryDirectory() as directory:
            pilot = make_pilot(Path(directory), 'off', FREIGHT_STEPS[0], [(1, FREIGHT_STEPS[0], 0)], next_request_ns=101)
            with patch('checkpoint.now', return_value=101), patch.object(pilot, 'census', return_value=IDLE_ROSTER), patch.dict(
                    'os.environ', dict(CLEAN_ENV, FREIGHT_POLICY='no-deadline'), clear=True):
                self.assertEqual(pilot.consider(), {'action': 'checkpoint'})
            self.assertEqual(pilot.a.next_request_ns, 101)

    def test_bad_values_are_refused_before_pilot(self):
        invalid, mixed = 'invalid FREIGHT_POLICY or FREIGHT_REMOVE_CALL_DIR', 'FREIGHT_REMOVE_CALL_DIR=1 requires a direct mode and no resident policy'
        cases = (   # (variables, --freight-live-trace, message on stderr)
            ({'FREIGHT_POLICY': 'resident,'}, 'off', invalid),
            ({'FREIGHT_POLICY': 'no_deadline'}, 'off', invalid),
            ({'FREIGHT_REMOVE_CALL_DIR': 'true'}, 'off', invalid),
            ({'FREIGHT_REMOVE_CALL_DIR': '1'}, 'off', mixed),                       # not a direct mode
            ({'FREIGHT_REMOVE_CALL_DIR': '1', 'FREIGHT_POLICY': ''}, 'off', mixed),
            ({'FREIGHT_REMOVE_CALL_DIR': '1', 'FREIGHT_POLICY': 'resident'}, 'direct-execute', mixed),   # the resident policy never removes
        )
        for variables, mode, message in cases:
            with self.subTest(variables=variables, mode=mode), tempfile.TemporaryDirectory() as directory:
                env = dict(CLEAN_ENV, PYTHONDONTWRITEBYTECODE='1', **variables)
                done = subprocess.run([sys.executable, '-B', str(KIT/'scripts/zb-trace/stock/checkpoint.py'), 'audit',
                                       '/nonexistent-service', directory, 'http://127.0.0.1:1', '11111111-2222-4333-8444-555555555555',
                                       FREIGHT_SEED, '0', '--freight-disposable-arm', 'stock', '--freight-live-trace', mode],
                                      env=env, capture_output=True, text=True, timeout=60)
                self.assertEqual(done.returncode, 2, done.stderr)
                self.assertIn(message, done.stderr)
                self.assertNotIn('FileNotFoundError', done.stderr)
        accepted = (   # (variables, mode): the guard admits these; Pilot() then stops at the first missing file
            ({'FREIGHT_REMOVE_CALL_DIR': '1'}, 'direct-execute'),
            ({'FREIGHT_REMOVE_CALL_DIR': '1', 'FREIGHT_POLICY': 'no-deadline'}, 'direct-execute'),
            ({'FREIGHT_POLICY': 'resident'}, 'direct-execute'),
        )
        for variables, mode in accepted:
            with self.subTest(accepted=variables, mode=mode), tempfile.TemporaryDirectory() as directory:
                env = dict(CLEAN_ENV, PYTHONDONTWRITEBYTECODE='1', **variables)
                done = subprocess.run([sys.executable, '-B', str(KIT/'scripts/zb-trace/stock/checkpoint.py'), 'audit', '/nonexistent-service',
                                       directory, 'http://127.0.0.1:1', '11111111-2222-4333-8444-555555555555', FREIGHT_SEED, '0',
                                       '--freight-disposable-arm', 'stock', '--freight-live-trace', mode],
                                      env=env, capture_output=True, text=True, timeout=60)
                self.assertEqual((done.returncode, 'FileNotFoundError' in done.stderr), (1, True))


# 4. FREIGHT_REMOVE_CALL_DIR=1 *****************************************************************************************
class RemoveCallDirTest(unittest.TestCase):
    NONCE = {n: format(n, '064x') for n in range(1, 7)}
    REPLIES = [(1, FREIGHT_STEPS[0], 0), (2, FREIGHT_STEPS[1], -1), (3, FREIGHT_STEPS[2], 0)]
    OK, FAILED, RAISED, NOEXPORT = {'bytes': 10, 'sha256': '0'*64}, {'error': 'export failed'}, ..., None   # export state of a decision JSON

    def decision(self, root, sequence, export):
        """The decision JSON of one call as direct_boundary leaves it. NOEXPORT: the tracer still ran at the boundary (observer_drained
        false), so no export was attempted. RAISED: the tracer was gone and the export step raised, so there is no syscalls_export key."""
        row = dict(call_dir=DROOT + f'/call-{sequence}-{self.NONCE[sequence]}', observer_drained=export is not self.NOEXPORT)
        if export is not self.NOEXPORT and export is not self.RAISED:
            row['syscalls_export'] = export
        (root/f'freight-direct-{sequence}-{self.NONCE[sequence]}.json').write_text(json.dumps(row))

    def fixture(self, root, export, earlier, removed=(), decisions=None):
        """earlier: (sequence, exit code of the first reply, passive completion exit code or None).
        decisions: {sequence: export of that earlier call}; a call without a key has no decision file (no boundary ran for it)."""
        pilot = make_pilot(root, 'direct-execute', FREIGHT_STEPS[2], self.REPLIES)
        trace = dict(status='trace_unknown', candidate=False, nonce=self.NONCE[3], sequence=3)
        self.decision(root, 3, export)
        for sequence, decision in (decisions or {}).items():
            self.decision(root, sequence, decision)
        with pilot.events.open('a') as stream:
            for sequence, _, _ in earlier:
                stream.write(json.dumps(dict(event='freight_trace_bound', step=FREIGHT_STEPS[sequence-1], phase='trace-before',
                                             time_ns=1, nonce=self.NONCE[sequence]))+'\n')
            for sequence in removed:
                stream.write(json.dumps(dict(event='freight_call_dir_removed', step=0, phase='consider', time_ns=2,
                                             sequence=sequence, call_dir=DROOT + f'/call-{sequence}-{self.NONCE[sequence]}'))+'\n')
        with (root/'events.jsonl').open('a') as stream:
            for sequence, _, passive in earlier:
                if passive is not None:
                    stream.write(json.dumps(dict(event='passive_process_completion', sequence=sequence,
                                                 step_id=FREIGHT_STEPS[sequence-1], exit_code=passive, monotonic_ns=2**62))+'\n')
        return pilot, trace

    def consider(self, pilot, trace, variable, rm_code=0, error=None):
        rms = []

        def guest_exec(_pilot, *argv):
            rms.append(list(argv))
            if error is not None:
                raise error
            return SimpleNamespace(returncode=rm_code, stdout=b'', stderr=b'')
        env = dict(CLEAN_ENV)
        if variable:
            env['FREIGHT_REMOVE_CALL_DIR'] = variable
        with patch('checkpoint.now', return_value=100), patch('live_boundary.direct_boundary', return_value=trace), patch.object(
                pilot, 'census', return_value=IDLE_ROSTER), patch('live_boundary.guest_exec', side_effect=guest_exec), patch.dict(
                'os.environ', env, clear=True):
            result = pilot.consider()
        self.assertEqual(result, {'action': 'checkpoint'})
        return rms, events(pilot)

    def d(self, n):
        return DROOT + f'/call-{n}-{self.NONCE[n]}'

    def test_removal_rules(self):
        cases = (   # (export of the current call, earlier calls, already removed sequences, decisions of earlier calls, deleted call sequences, label)
            (self.OK, [], [], {}, [3], 'current call: export ok'),
            (self.FAILED, [], [], {}, [], 'current call: export failed: skipped, kept as evidence'),
            (self.OK, [(1, 0, None)], [], {}, [1, 3], 'earlier call: first reply complete, no decision file'),
            (self.OK, [(2, -1, None)], [], {}, [3], 'earlier call: still running'),
            (self.OK, [(2, -1, 0)], [], {}, [2, 3], 'earlier call: passive completion'),
            (self.OK, [(2, -1, 1)], [], {}, [2, 3], 'earlier call: passive completion with a nonzero exit'),
            (self.OK, [(1, 0, None)], [1], {}, [3], 'earlier call: already removed'),
            (self.OK, [(1, 0, None), (2, -1, 0)], [1], {}, [2, 3], 'two earlier calls, one removed before'),
            (self.OK, [], [], {}, [], 'variable unset'),
            (self.OK, [], [], {}, [], 'variable 0'),
            (self.OK, [(1, 0, None)], [], {1: self.FAILED}, [3], 'earlier call: export failed: skipped, kept as evidence'),
            (self.OK, [(1, 0, None)], [], {1: self.RAISED}, [3], 'earlier call: export step raised, no syscalls_export key: skipped, kept'),
            (self.OK, [(1, 0, None)], [], {1: self.OK}, [1, 3], 'earlier call: export ok: the host copy exists'),
            (self.OK, [(2, -1, 0)], [], {2: self.NOEXPORT}, [2, 3], 'earlier call: no export attempt at its boundary (D4)'),
            (self.OK, [(2, -1, None)], [], {2: self.NOEXPORT}, [3], 'earlier call: no export attempt, still running'),
            (self.OK, [(1, 0, None), (2, -1, 0)], [], {1: self.FAILED, 2: self.OK}, [2, 3], 'two earlier calls: one kept, one deleted'),
        )
        for export, earlier, removed, decisions, expected, label in cases:
            with self.subTest(case=label), tempfile.TemporaryDirectory() as directory:
                pilot, trace = self.fixture(Path(directory), export, earlier, removed, decisions)
                unset = 'unset' in label or label == 'variable 0'
                rms, life = self.consider(pilot, trace, None if 'unset' in label else '0' if label == 'variable 0' else '1')
                self.assertEqual(rms, [['rm', '-rf', self.d(n)] for n in expected])
                receipt = life[-1]
                self.assertEqual((receipt['action'], receipt['reason']), ('checkpoint', 'final_oracle_stock'))
                if unset:
                    self.assertNotIn('call_dirs_removed', receipt)
                    self.assertFalse([e for e in life if e['event'].startswith('freight_call_dir_')])
                    continue
                self.assertEqual(receipt['call_dirs_removed'], [self.d(n) for n in expected])
                fresh = [e for e in life if e['time_ns'] == 100 and e['event'].startswith('freight_call_dir_')]
                self.assertEqual([(e['sequence'], e['call_dir']) for e in fresh if e['event'] == 'freight_call_dir_removed'],
                                 [(n, self.d(n)) for n in expected])
                kept = {n for n, decision in {**decisions, 3: export}.items() if decision in (self.FAILED, self.RAISED)}
                skipped = [(e['sequence'], e['call_dir'], e['reason'], e['phase']) for e in fresh if e['event'] == 'freight_call_dir_remove_skipped']
                self.assertEqual(skipped, [(n, self.d(n), 'export_failed', 'consider') for n in sorted(kept)])
                self.assertFalse([e for e in fresh if e['event'] == 'freight_call_dir_remove_failed'])
        # A removal step that raises is handled like a non-zero status: one event with the error class, the replay continues.
        for error, name in ((subprocess.TimeoutExpired(['aenv', 'exec'], 120), 'TimeoutExpired'), (FileNotFoundError('aenv'), 'FileNotFoundError'),
                            (ValueError('direct guest command output exceeds its limit'), 'ValueError')):
            with self.subTest(case=f'rm raises {name}'), tempfile.TemporaryDirectory() as directory:
                pilot, trace = self.fixture(Path(directory), self.OK, [(1, 0, None)], [], {})
                rms, life = self.consider(pilot, trace, '1', error=error)
                self.assertEqual(rms, [['rm', '-rf', self.d(1)], ['rm', '-rf', self.d(3)]])
                self.assertEqual([(e['sequence'], e['call_dir'], e['error'], e['phase']) for e in life if e['time_ns'] == 100 and e['event'] == 'freight_call_dir_remove_failed'],
                                 [(1, self.d(1), name, 'consider'), (3, self.d(3), name, 'consider')])
                self.assertTrue(all('status' not in e for e in life if e['time_ns'] == 100 and e['event'] == 'freight_call_dir_remove_failed'))
                self.assertEqual((life[-1]['action'], life[-1]['reason'], life[-1]['call_dirs_removed']), ('checkpoint', 'final_oracle_stock', []))
                self.assertFalse([e for e in life if e['time_ns'] == 100 and e['event'] in ('freight_call_dir_removed', 'freight_call_dir_remove_skipped')])
        with self.subTest(case='rm fails'):  # a non-zero status: the same removals are attempted; the decision does not change
            def run(rm_code):
                with tempfile.TemporaryDirectory() as directory:
                    pilot, trace = self.fixture(Path(directory), self.OK, [(1, 0, None)], [], {})
                    return self.consider(pilot, trace, '1', rm_code=rm_code)
            rms_ok, life_ok = run(0)
            rms_bad, life_bad = run(1)
            self.assertEqual(rms_bad, rms_ok)
            dirs = [argv[2] for argv in rms_bad]
            self.assertEqual([(e['sequence'], e['call_dir'], e['status'], e['phase'], e['step'])
                              for e in life_bad if e['event'] == 'freight_call_dir_remove_failed'],
                             [(int(d.split('/call-')[1].split('-')[0]), d, 1, 'consider', FREIGHT_STEPS[2]) for d in dirs])
            self.assertTrue(all('error' not in e for e in life_bad if e['event'] == 'freight_call_dir_remove_failed'))
            self.assertFalse([e for e in life_bad if e['time_ns'] == 100 and e['event'] == 'freight_call_dir_removed'])
            decision = lambda life: {k: v for k, v in life[-1].items() if k not in ('time_ns', 'call_dirs_removed')}   # noqa: E731
            self.assertEqual(decision(life_bad), decision(life_ok))
            self.assertEqual((life_bad[-1]['action'], life_bad[-1]['reason']), ('checkpoint', 'final_oracle_stock'))
            self.assertEqual(life_bad[-1]['call_dirs_removed'], [])
            self.assertEqual(life_ok[-1]['call_dirs_removed'], dirs)

    def boundaries(self, root, steps, outcomes, decisions=None):
        """Run one consider per entry of outcomes: sequence -> (rm status or an exception to raise). Return the rm calls and the events."""
        pilot = make_pilot(root, 'direct-execute', steps[1], [(1, steps[0], 0), (2, steps[1], 0)])
        rms, outcome = [], None
        for sequence, decision in (decisions or {}).items():
            self.decision(root, sequence, decision)

        def guest_exec(_pilot, *argv):
            rms.append(list(argv))
            if isinstance(outcome, BaseException):
                raise outcome
            return SimpleNamespace(returncode=outcome, stdout=b'', stderr=b'')

        def trace(sequence):
            self.decision(root, sequence, self.OK)
            return dict(status='trace_unknown', candidate=False, nonce=self.NONCE[sequence], sequence=sequence)

        with pilot.events.open('a') as stream:
            for sequence, step in enumerate(steps, 1):
                stream.write(json.dumps(dict(event='freight_trace_bound', step=step, phase='trace-before', time_ns=1,
                                             nonce=self.NONCE[sequence]))+'\n')
        for sequence, result in outcomes.items():
            outcome, pilot.a.step, before = result, steps[sequence-1], len(rms)
            if sequence > 2:
                with (root/'events.jsonl').open('a') as stream:
                    for event in ('tool_request', 'tool_dispatch', 'tool_reply'):
                        stream.write(json.dumps(dict(event=event, step_id=steps[sequence-1], sequence=sequence,
                                                     source_call_id='call_abc', exit_code=0, monotonic_ns=2**62))+'\n')
            with patch('checkpoint.now', return_value=100), patch('live_boundary.direct_boundary', return_value=trace(sequence)), patch.object(
                    pilot, 'census', return_value=IDLE_ROSTER), patch('live_boundary.guest_exec', side_effect=guest_exec), patch.dict(
                    'os.environ', dict(CLEAN_ENV, FREIGHT_REMOVE_CALL_DIR='1'), clear=True):
                self.assertEqual(pilot.consider(), {'action': 'checkpoint'})
            yield sequence, (rms[before:], events(pilot))

    def test_failed_removal_is_tried_again_and_recorded_again(self):
        with tempfile.TemporaryDirectory() as directory:
            root, steps = Path(directory), FREIGHT_STEPS[:6]
            runs = dict(self.boundaries(root, steps, {2: 1, 3: subprocess.TimeoutExpired(['aenv'], 120), 4: 0, 5: 0, 6: 0}))
            d = self.d
            # Boundary 2: both fail with a status. Boundary 3: both are tried again and raise; the new one raises too.
            self.assertEqual(runs[2][0], [['rm', '-rf', d(1)], ['rm', '-rf', d(2)]])
            self.assertEqual(runs[3][0], [['rm', '-rf', d(1)], ['rm', '-rf', d(2)], ['rm', '-rf', d(3)]])
            # Boundary 4: all succeed once. Boundary 5 and 6: nothing that was removed is tried again; only the new call.
            self.assertEqual(runs[4][0], [['rm', '-rf', d(1)], ['rm', '-rf', d(2)], ['rm', '-rf', d(3)], ['rm', '-rf', d(4)]])
            self.assertEqual(runs[5][0], [['rm', '-rf', d(5)]])
            life = runs[6][1]
            self.assertEqual([(e['sequence'], e['call_dir'], e.get('status'), e.get('error')) for e in life if e['event'] == 'freight_call_dir_remove_failed'],
                             [(1, d(1), 1, None), (2, d(2), 1, None),                                   # every attempt of boundary 2
                              (1, d(1), None, 'TimeoutExpired'), (2, d(2), None, 'TimeoutExpired'),          # every attempt of boundary 3
                              (3, d(3), None, 'TimeoutExpired')])
            self.assertEqual([(e['sequence'], e['call_dir']) for e in life if e['event'] == 'freight_call_dir_removed'],
                             [(1, d(1)), (2, d(2)), (3, d(3)), (4, d(4)), (5, d(5)), (6, d(6))])
            self.assertEqual([e['call_dirs_removed'] for e in life if e['event'] == 'freight_boundary'],
                             [[], [], [d(1), d(2), d(3), d(4)], [d(5)], [d(6)]])
            self.assertEqual([(e['action'], e['reason']) for e in life if e['event'] == 'freight_boundary'],
                             [('checkpoint', 'final_oracle_stock')]*5)

    def test_kept_directory_is_reported_once_and_never_deleted(self):
        with tempfile.TemporaryDirectory() as directory:
            root, steps = Path(directory), FREIGHT_STEPS[:4]
            # Call 1 had a boundary whose export failed: its directory is the only evidence and stays.
            runs = dict(self.boundaries(root, steps, {2: 1, 3: 1, 4: 0}, decisions={1: self.FAILED}))
            d = self.d
            self.assertEqual(runs[2][0], [['rm', '-rf', d(2)]])      # never call 1
            self.assertEqual(runs[3][0], [['rm', '-rf', d(2)], ['rm', '-rf', d(3)]])
            self.assertEqual(runs[4][0], [['rm', '-rf', d(2)], ['rm', '-rf', d(3)], ['rm', '-rf', d(4)]])
            life = runs[4][1]
            self.assertEqual([(e['sequence'], e['call_dir'], e['reason']) for e in life if e['event'] == 'freight_call_dir_remove_skipped'],
                             [(1, d(1), 'export_failed')])                                 # once, at the first boundary that sees it
            self.assertFalse([e for e in life if e['event'] == 'freight_call_dir_removed' and e['call_dir'] == d(1)])
            self.assertTrue(all(d(1) not in e['call_dirs_removed'] for e in life if e['event'] == 'freight_boundary'))

    def test_unset_runs_no_removal_code(self):
        with tempfile.TemporaryDirectory() as directory:
            pilot, trace = self.fixture(Path(directory), self.OK, [(1, 0, None), (2, 0, None)])
            with patch.object(Pilot, 'remove_call_dirs', side_effect=AssertionError('no deletion code runs')) as remove, patch(
                    'live_boundary.guest_exec', side_effect=AssertionError('no guest call')), patch('checkpoint.now', return_value=100), patch(
                    'live_boundary.direct_boundary', return_value=trace), patch.object(pilot, 'census', return_value=IDLE_ROSTER), patch.dict(
                    'os.environ', CLEAN_ENV, clear=True):
                self.assertEqual(pilot.consider(), {'action': 'checkpoint'})
            remove.assert_not_called()
            self.assertNotIn('call_dirs_removed', events(pilot)[-1])


class RealBoundaryRemovalTest(unittest.TestCase):
    """The real direct_boundary (live_boundary.py) writes the decision file; remove_call_dirs reads it."""
    DETAIL = dict(sandboxID='vm', templateID='own-child', state='Running', envdAccessToken='t')

    def boundary(self, pilot, step, export):
        """trace_before and consider for the call of step, with the real direct_boundary. export: what the syscalls export step does."""
        calls = []

        def guest_exec(_pilot, *argv):
            calls.append(list(argv))
            if argv[:2] == ('cat', '/proc/sys/kernel/random/boot_id'):
                return SimpleNamespace(returncode=0, stdout=(BOOT+'\n').encode(), stderr=b'')
            if argv[0] == 'cat':
                if isinstance(export, BaseException):
                    raise export
                return export
            if argv[0] == 'rm':
                return SimpleNamespace(returncode=0, stdout=b'', stderr=b'')
            return SimpleNamespace(returncode=1, stdout=b'', stderr=b'Invalid receipt or incomplete capture')   # the verifier refuses
        pilot.a.step = step
        with patch('checkpoint.bind', side_effect=devnull_bind), patch.object(pilot, 'api', return_value=self.DETAIL), patch.object(
                pilot, 'census', return_value=IDLE_ROSTER), patch('live_boundary.guest_exec', side_effect=guest_exec), patch(
                'checkpoint.now', return_value=100), patch.dict('os.environ', dict(CLEAN_ENV, FREIGHT_REMOVE_CALL_DIR='1'), clear=True):
            nonce = pilot.trace_before()['nonce']
            result = pilot.consider()
        return nonce, result, calls, events(pilot)

    def test_export_failure_keeps_the_directory(self):
        too_big = SimpleNamespace(returncode=0, stdout=b'x'*(live_boundary.FILE_LIMIT + 1), stderr=b'')
        cases = (   # (what the export step does, the syscalls_export key of the decision file, label)
            (subprocess.TimeoutExpired(['aenv', 'exec'], 120), None, 'TimeoutExpired from the export step: no syscalls_export key'),
            (FileNotFoundError('aenv'), None, 'OSError from the export step: no syscalls_export key'),
            (ValueError('direct guest command output exceeds its limit'), None, 'ValueError from the export step: no syscalls_export key'),
            (too_big, 'error', 'output above FILE_LIMIT: syscalls_export has error'),
            (SimpleNamespace(returncode=1, stdout=b'', stderr=b'cat: read error'), 'error', 'cat exits with 1: syscalls_export has error'),
        )
        for export, key, label in cases:
            with self.subTest(case=label), tempfile.TemporaryDirectory() as directory:
                root, step = Path(directory), FREIGHT_STEPS[0]
                pilot = make_pilot(root, 'direct-execute', step, [(1, step, 0)])
                nonce, result, calls, life = self.boundary(pilot, step, export)
                row = json.loads((root/f'freight-direct-1-{nonce}.json').read_bytes())
                self.assertEqual((row['observer_drained'], row['syscalls_export'].get(key) if key else None), (True, 'export failed or exceeds the limit' if key else None))
                self.assertEqual('syscalls_export' in row, key is not None)   # the decision file as the real direct_boundary writes it
                self.assertFalse((root/f'freight-direct-1-{nonce}.syscalls').exists())   # no host copy: the directory is the only trace
                self.assertEqual(result, {'action': 'checkpoint'})
                self.assertFalse([c for c in calls if c[0] == 'rm'])                      # kept
                self.assertEqual([(e['sequence'], e['call_dir'], e['reason']) for e in life if e['event'] == 'freight_call_dir_remove_skipped'],
                                 [(1, DROOT + f'/call-1-{nonce}', 'export_failed')])
                self.assertEqual(life[-1]['call_dirs_removed'], [])

    def test_running_at_the_boundary_is_deleted_after_its_completion(self):
        with tempfile.TemporaryDirectory() as directory:
            root, step1, step2 = Path(directory), FREIGHT_STEPS[0], FREIGHT_STEPS[1]
            pilot = make_pilot(root, 'direct-execute', step1, [(1, step1, -1)])   # the first reply still runs at the boundary
            nonce1, result, calls, life = self.boundary(pilot, step1, AssertionError('no export while the tracer runs'))
            row = json.loads((root/f'freight-direct-1-{nonce1}.json').read_bytes())
            self.assertEqual((row['observer_drained'], row['exit_code'], 'syscalls_export' in row), (False, -1, False))
            self.assertEqual([c for c in calls if c[0] == 'cat' and c[1].endswith('/syscalls')], [])   # no export attempted
            self.assertFalse([c for c in calls if c[0] == 'rm'])                                      # the tracer still runs: not yet
            self.assertFalse([e for e in life if e['event'] == 'freight_call_dir_remove_skipped'])
            self.assertEqual(life[-1]['call_dirs_removed'], [])
            # The call completes passively. The next boundary deletes its directory (D4) and, after its export, the new call.
            with (root/'events.jsonl').open('a') as stream:
                stream.write(json.dumps(dict(event='passive_process_completion', sequence=1, step_id=step1, exit_code=0, monotonic_ns=2**62))+'\n')
                for event in ('tool_request', 'tool_dispatch', 'tool_reply'):
                    stream.write(json.dumps(dict(event=event, step_id=step2, sequence=2, source_call_id='call_abc', exit_code=0, monotonic_ns=2**62))+'\n')
            nonce2, result, calls, life = self.boundary(pilot, step2, SimpleNamespace(returncode=0, stdout=b'<syscall rows>\n', stderr=b''))
            self.assertTrue((root/f'freight-direct-2-{nonce2}.syscalls').exists())   # the host copy of the second call
            self.assertEqual([c for c in calls if c[0] == 'rm'], [['rm', '-rf', DROOT + f'/call-1-{nonce1}'], ['rm', '-rf', DROOT + f'/call-2-{nonce2}']])
            self.assertEqual([(e['sequence'], e['call_dir']) for e in life if e['event'] == 'freight_call_dir_removed'],
                             [(1, DROOT + f'/call-1-{nonce1}'), (2, DROOT + f'/call-2-{nonce2}')])
            self.assertEqual(life[-1]['call_dirs_removed'], [DROOT + f'/call-1-{nonce1}', DROOT + f'/call-2-{nonce2}'])
            self.assertFalse([e for e in life if e['event'] == 'freight_call_dir_remove_skipped'])


# 5. The pass-through wrapper *****************************************************************************************
class WrapperTest(unittest.TestCase):
    def setUp(self):
        self.base = tempfile.TemporaryDirectory()
        self.root = Path(self.base.name)
        self.wrapper = str(KIT/'trace-wrap')
        self.nonce = 'ab'*32

    def tearDown(self):
        self.base.cleanup()

    def argv(self, call, tool, *args):
        return [self.wrapper, '--freight-evidence', str(call), self.nonce, '3', '2', '--', tool, *args]

    def test_passthrough_arguments_environment_cwd_streams_and_status(self):
        call = self.root/'call-a'
        work = self.root/'work dir'
        work.mkdir()
        env = dict(CLEAN_ENV, TRACE_WRAP_SENTINEL='sentinel-value')
        script = 'printf "%s|%s|%s|%s|%s\\n" "$#" "$1" "$TRACE_WRAP_SENTINEL" "$PWD" "$(cat)"; printf "err\\n" >&2; exit 23'
        done = subprocess.run(self.argv(call, '/bin/sh', '-c', script, 'sh', 'arg with space', '<&>'), cwd=work, env=env,
                              input=b'stdin-line\n', capture_output=True, timeout=30)
        self.assertEqual(done.returncode, 23)
        self.assertEqual(done.stdout, f'2|arg with space|sentinel-value|{work}|stdin-line\n'.encode())
        self.assertEqual(done.stderr, b'err\n')
        self.assertEqual(sorted(p.name for p in call.iterdir()), ['diagnostics', 'receipt', 'syscalls'])
        sizes = {p.name: p.stat().st_size for p in call.iterdir()}
        self.assertEqual((sizes['diagnostics'], sizes['syscalls']), (0, 0))
        self.assertGreater(sizes['receipt'], 0)
        self.assertEqual({p.name: stat.S_IMODE(p.stat().st_mode) for p in call.iterdir()}, {'diagnostics': 0o600, 'receipt': 0o600, 'syscalls': 0o600})
        self.assertEqual(stat.S_IMODE(call.stat().st_mode), 0o700)
        # SIGPIPE has its default disposition in the tool (the kit tracer does not ignore it; Python does).
        done = subprocess.run(self.argv(self.root/'call-pipe', '/bin/sh', '-c', 'kill -PIPE $$; echo survived'), capture_output=True, timeout=30)
        self.assertEqual((done.returncode, done.stdout, done.stderr), (141, b'', b''))

    def test_receipt_framing_with_real_pids_ticks_and_boot(self):
        call = self.root/'call-b'
        tool = ('import os, time; fields = open(f"/proc/{os.getpid()}/stat").read().rpartition(")")[2].split();'
                ' parent = open(f"/proc/{os.getppid()}/stat").read().rpartition(")")[2].split();'
                ' print(os.getpid(), fields[19], os.getppid(), parent[19], flush=True); time.sleep(1)')
        child = subprocess.Popen(self.argv(call, sys.executable, '-I', '-c', tool), stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        pid, ticks, wrapper_pid, wrapper_ticks = map(int, child.stdout.readline().split())
        self.assertEqual(child.wait(timeout=30), 0)
        self.assertEqual(child.stderr.read(), b'')
        child.stdout.close()
        child.stderr.close()
        self.assertEqual(wrapper_pid, child.pid)
        boot = Path('/proc/sys/kernel/random/boot_id').read_text().strip()
        expected = (f'F1A1 {self.nonce} 3 2 {boot}\nfork {wrapper_pid} {wrapper_ticks} {pid} {ticks}\n'
                    'exec 0 0 0\nterminal -1 0 0\ndrain 0 0 0 0 0 0 0\n').encode()
        self.assertEqual((call/'receipt').read_bytes(), expected)
        self.assertRegex(expected, rb'F1A1 [0-9a-f]{64} (0|[1-9][0-9]{0,17}) (0|[1-9][0-9]{0,17}) [0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}\n'
                         rb'fork [1-9][0-9]* [1-9][0-9]* [1-9][0-9]* [1-9][0-9]*\nexec 0 0 0\nterminal -1 0 0\ndrain 0 0 0 0 0 0 0\n')
        # The kit verifier refuses the wrapper's receipt (D14): no syscall record, no exec witness.
        done = subprocess.run([sys.executable, '-B', str(KIT/'verify.py'), str(call), self.nonce, '3', '2', boot, '/bin/true', '0'],
                              capture_output=True, text=True, timeout=30)
        self.assertEqual((done.returncode, done.stderr.strip(), done.stdout), (1, 'Invalid receipt or incomplete capture', ''))
        self.assertFalse(list(self.root.rglob('__pycache__')))

    def test_handlers_exist_before_the_fork(self):
        # Structure: the TERM and INT handlers exist before the fork, both signals are blocked across it, and the child
        # gets the dispositions of the wrapper start back. A signal in the window cannot kill the wrapper and orphan the tool.
        source = (KIT/'trace-wrap').read_text()
        main = source[source.index('def main():'):source.index("if __name__ == '__main__':")]
        fork, handler, block, unblock = (main.index('pid = os.fork()'), main.index('signal.signal(signal.SIGTERM, forward)'),
                                         main.index('signal.pthread_sigmask(signal.SIG_BLOCK, SIGNALS)'), main.index('signal.pthread_sigmask(signal.SIG_UNBLOCK, SIGNALS)'))
        self.assertLess(block, handler)
        self.assertLess(handler, fork)
        self.assertLess(fork, unblock)
        self.assertIn('original = {signum: signal.getsignal(signum) for signum in SIGNALS}', main)
        self.assertLess(main.index('original = {signum: signal.getsignal'), fork)
        run_tool = source[source.index('def run_tool'):source.index('def main():')]
        self.assertLess(run_tool.index('signal.signal(signum, disposition)'), run_tool.index('os.execv(tool, args)'))
        self.assertLess(run_tool.index('signal.pthread_sigmask(signal.SIG_UNBLOCK, SIGNALS)'), run_tool.index('os.execv(tool, args)'))
        # Behavior: the wrapper handles TERM and INT from the first moment of the tool; the tool itself has the start dispositions.
        term, intr = 1 << (15 - 1), 1 << (2 - 1)
        masks = ('/bin/grep', '-E', '^(SigCgt|SigIgn)', '/proc/self/status')   # the tool is grep: it catches no signal
        parent = ('import os, re, time; status = open(f"/proc/{os.getppid()}/status").read();'
                  ' mask = lambda key: int(re.search(key + r":\s*(\S+)", status)[1], 16);'
                  ' print(mask("SigCgt"), mask("SigIgn"), flush=True); time.sleep(0.5)')
        for label, preexec, tool_ignored in (('default start', None, False),
                                             ('TERM ignored at the start', lambda: signal.signal(signal.SIGTERM, signal.SIG_IGN), True)):
            with self.subTest(start=label):
                done = subprocess.run(self.argv(self.root/f'call-masks-{tool_ignored}', *masks), preexec_fn=preexec,
                                      capture_output=True, timeout=30)
                self.assertEqual(done.returncode, 0, done.stderr)
                tool_masks = {line.split(':')[0]: int(line.split()[1], 16) for line in done.stdout.decode().splitlines()}
                tool_cgt, tool_ign = tool_masks['SigCgt'], tool_masks['SigIgn']
                self.assertEqual(tool_cgt & (term | intr), 0, hex(tool_cgt))            # not caught in the tool
                self.assertEqual(bool(tool_ign & term), tool_ignored, hex(tool_ign))    # the start disposition: ignored stays ignored
                self.assertEqual(tool_ign & intr, 0, hex(tool_ign))
                child = subprocess.Popen(self.argv(self.root/f'call-parent-{tool_ignored}', sys.executable, '-I', '-c', parent),
                                         preexec_fn=preexec, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
                wrap_cgt, wrap_ign = map(int, child.stdout.readline().split())
                self.assertEqual(child.wait(timeout=30), 0)
                child.stdout.close()
                child.stderr.close()
                self.assertEqual(wrap_cgt & term and wrap_cgt & intr, term and intr, hex(wrap_cgt))   # both handled while the tool runs
        # A TERM that arrives at the start of the wrapper, before the tool can run: the wrapper ends with the status of the tool
        # (the tool got the signal or completed), or the signal kills the wrapper before the fork (then there is no tool).
        # An orphaned tool is impossible: the tool exists only after the handlers exist.
        for n in range(30):
            call = self.root/f'call-early-{n}'
            child = subprocess.Popen(self.argv(call, '/bin/sh', '-c', 'sleep 0.2; echo done; exit 4'), stdout=subprocess.PIPE, stderr=subprocess.PIPE)
            os.kill(child.pid, signal.SIGTERM)
            out = child.stdout.read()
            self.assertIn(child.wait(timeout=30), (4, -signal.SIGTERM))
            self.assertEqual(out == b'done\n', child.returncode == 4)
            child.stdout.close()
            child.stderr.close()

    def test_signaled_tool_and_forwarded_signals(self):
        ready = 'import time; print("ready", flush=True); time.sleep(5)'
        cases = (   # (signal, exit expected from the wrapper, tool code, who receives the signal)
            (signal.SIGKILL, 137, ready, 'tool'),                 # the tool is killed: 128 plus the signal
            (signal.SIGKILL, 137, ready, 'tool'),
            (signal.SIGTERM, 143, ready, 'wrapper'),              # forwarded to the tool, which dies
            (signal.SIGINT, 130, ready, 'wrapper'),
            (signal.SIGTERM, 3, 'import signal, sys, time; signal.signal(signal.SIGTERM, lambda *a: sys.exit(3)); ' + ready, 'wrapper'),
            (signal.SIGINT, 4, 'import signal, sys, time; signal.signal(signal.SIGINT, lambda *a: sys.exit(4)); ' + ready, 'wrapper'),
        )
        for n, (signum, expected, code, target) in enumerate(cases):
            with self.subTest(signal=signum, target=target, code=code[:40]):
                call = self.root/f'call-{n}-{signum}-{target}-{expected}'
                child = subprocess.Popen(self.argv(call, sys.executable, '-I', '-c', code), stdout=subprocess.PIPE, stderr=subprocess.PIPE)
                self.assertEqual(child.stdout.readline(), b'ready\n')
                os.kill(child.pid if target == 'wrapper' else int(subprocess.check_output(['pgrep', '-P', str(child.pid)])), signum)
                self.assertEqual(child.wait(timeout=30), expected)
                self.assertTrue((call/'receipt').is_file())
                child.stdout.read()   # the orphaned tool ends by itself after a direct SIGKILL
                child.stdout.close()
                child.stderr.close()

    def test_bad_argv_is_refused(self):
        good = self.argv(self.root/'call-x', '/bin/true')
        bad = [[self.wrapper], [self.wrapper, '--freight-evidence'], [self.wrapper, '--strace', *good[2:]],
               good[:3] + ['AB'*32] + good[4:], good[:3] + [self.nonce[:-1]] + good[4:], good[:3] + ['A' + self.nonce[1:]] + good[4:], good[:4] + ['03'] + good[5:],
               good[:4] + ['3', 'x'] + good[6:], good[:5] + ['3', '2', '/bin/true'], good[:6] + ['bin/true'],
               good[:6], good[:6] + ['', 'x']]
        for argv in bad:
            with self.subTest(argv=argv[1:4]):
                done = subprocess.run(argv, capture_output=True, timeout=30, cwd=self.root)
                self.assertEqual((done.returncode, done.stdout, done.stderr), (125, b'', b''))
                self.assertFalse((self.root/'call-x').exists())
        existing = self.root/'call-exists'
        existing.mkdir()
        (existing/'marker').write_text('keep')
        done = subprocess.run(self.argv(existing, '/bin/true'), capture_output=True, timeout=30)
        self.assertEqual((done.returncode, sorted(p.name for p in existing.iterdir())), (125, ['marker']))
        for closed in (0, 1, 2):
            with self.subTest(closed=closed):
                child = subprocess.Popen(self.argv(self.root/f'call-closed{closed}', '/bin/true'), stdin=subprocess.DEVNULL,
                                         stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, preexec_fn=lambda: os.close(closed))
                self.assertEqual(child.wait(timeout=30), 125)
                self.assertFalse((self.root/f'call-closed{closed}').exists())

    def test_exec_failure_is_reported_through_diagnostics(self):
        call = self.root/'call-exec'
        done = subprocess.run(self.argv(call, '/nonexistent/tool'), capture_output=True, timeout=30, cwd=self.root)
        self.assertEqual((done.returncode, done.stdout, done.stderr), (1, b'', b''))
        self.assertIn(b'exec /nonexistent/tool: No such file or directory', (call/'diagnostics').read_bytes())
        self.assertEqual((call/'syscalls').read_bytes(), b'')
        self.assertTrue((call/'receipt').read_bytes().startswith(f'F1A1 {self.nonce} 3 2 '.encode()))

    def test_umask_and_interpreter_flags(self):
        for mask in (0o077, 0o022, 0o000):
            with self.subTest(umask=oct(mask)):
                call = self.root/f'call-umask{mask:o}'
                child = subprocess.Popen(self.argv(call, '/bin/true'), preexec_fn=lambda: os.umask(mask))
                self.assertEqual(child.wait(timeout=30), 0)
                self.assertEqual(stat.S_IMODE(call.stat().st_mode), 0o700)
                self.assertEqual({p.name: stat.S_IMODE(p.stat().st_mode) for p in call.iterdir()},
                                 {'diagnostics': 0o600, 'receipt': 0o600, 'syscalls': 0o600})
        self.assertEqual((KIT/'trace-wrap').read_bytes().split(b'\n')[0], b'#!/usr/bin/python3 -ISB')
        done = subprocess.run([sys.executable, '-ISB', '-c', 'import sys; print(sys.flags.isolated, sys.flags.no_site, sys.flags.dont_write_bytecode)'],
                              capture_output=True, text=True)
        self.assertEqual(done.stdout.strip(), '1 1 1')


# 6. Arm mapping ******************************************************************************************************
class ArmMappingTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.work = tempfile.TemporaryDirectory()
        cls.root = Path(cls.work.name)
        cls.new = cls.root/'new'
        shutil.copytree(KIT, cls.new)
        cls.ctl = cls.root/'ctl'
        shutil.copytree(Path(os.environ['FIVE_ARM_CONTROL']).resolve(), cls.ctl)
        cls.scope = cls.root/'scope'
        records = cls.scope/'home/snapshot-store/repository/catalog/records'
        records.mkdir(parents=True)
        (records/f'{FREIGHT_SEED}.json').write_text('{}')
        cls.records = {}
        for kit, arms in ((cls.ctl, ('off', 'direct-shadow', 'direct-execute')), (cls.new, (*TABLE, 'off', 'direct-shadow', 'direct-execute'))):
            for arm in arms:
                for stray in ({}, {'FREIGHT_POLICY': 'resident', 'FREIGHT_REMOVE_CALL_DIR': '1'}):
                    shutil.rmtree(kit/'prepared', ignore_errors=True)
                    env = dict(CLEAN_ENV, **stray)
                    done = subprocess.run([sys.executable, '-B', __file__, 'probe', str(kit/'pilot.py'), str(kit), str(cls.scope), arm],
                                          env=env, capture_output=True, text=True, timeout=120)
                    assert done.returncode == 0, done.stderr
                    cls.records[(kit.name, arm, bool(stray))] = json.loads(done.stdout)

    @classmethod
    def tearDownClass(cls):
        cls.work.cleanup()

    def test_existing_arms_are_identical_to_the_control_kit(self):
        for arm in ('off', 'direct-shadow', 'direct-execute'):
            with self.subTest(arm=arm, stray=False):   # as the control kit when the two variables are unset
                self.assertEqual(self.records[('new', arm, False)], self.records[('ctl', arm, False)])
            with self.subTest(arm=arm, stray=True):    # a stray value in the operator shell never changes an arm
                self.assertEqual(self.records[('new', arm, True)], self.records[('new', arm, False)])
                self.assertIsNone(self.records[('new', arm, True)]['runner']['env']['FREIGHT_POLICY'])
                self.assertIsNone(self.records[('new', arm, True)]['runner']['env']['FREIGHT_REMOVE_CALL_DIR'])
                # The control kit passed the stray values through to the runner. The new kit removes them.
                self.assertEqual(self.records[('ctl', arm, True)]['runner']['env']['FREIGHT_POLICY'], 'resident')
                self.assertEqual(self.records[('ctl', arm, True)]['runner']['env']['FREIGHT_REMOVE_CALL_DIR'], '1')

    def test_each_arm_gives_the_table_tuple(self):
        for arm, (trace, policy, remove, tracer) in TABLE.items():
            with self.subTest(arm=arm):
                r = self.records[('new', arm, False)]
                runner = r['runner']
                self.assertEqual(runner['argv'][-2:], ['--freight-live-trace', trace])
                self.assertEqual(runner['argv'][:-2], self.records[('ctl', 'direct-execute', False)]['runner']['argv'][:-2])
                self.assertEqual(runner['env'], dict(STOCK_REPLAY_BINARY='KIT/runner', POINT_BINDINGS='KIT/prepared/role-bindings',
                                                     FREIGHT_LIVE_PROBE='KIT/scripts/zb-trace/stock/callback.py',
                                                     FREIGHT_POLICY=policy, FREIGHT_REMOVE_CALL_DIR=remove))   # None is unset
                staged = {call[3].replace(PILOT_DROOT, DROOT): Path(call[2]).name for call in r['calls'] if call[0] == 'upload' and call[3].startswith(PILOT_DROOT)}
                chmods = sorted(call[3] for call in r['calls'] if call[0] == 'exec' and call[2] == 'chmod' and call[4].startswith(PILOT_DROOT))
                if tracer is None:
                    self.assertEqual((staged, chmods), ({}, []))
                    self.assertIn('prepared/freight-live-pins.json', r['prepared'])
                    self.assertNotIn('prepared/direct-staging.txt', r['prepared'])
                    self.assertIsNone(r['direct_staging'])
                else:
                    self.assertEqual(staged, {DROOT + '/strace': tracer, DROOT + '/verify.py': 'verify.py'})
                    self.assertEqual(chmods, ['400', '500'])
                    self.assertNotIn('prepared/freight-live-pins.json', r['prepared'])
                result = {k: v for k, v in r['result'].items() if k in ('arm', 'mode', 'policy', 'freight_env')}
                if arm == 'direct-execute':   # an existing arm: result.json does not change
                    self.assertEqual(result, dict(arm=arm, mode=trace))
                else:
                    self.assertEqual(result, dict(arm=arm, mode=trace, policy=policy, freight_env={
                        n: v for n, v in (('FREIGHT_POLICY', policy), ('FREIGHT_REMOVE_CALL_DIR', remove)) if v is not None}))
                self.assertEqual(self.records[('new', arm, True)]['runner']['env'], runner['env'])   # stray values never change an arm
                self.assertEqual(self.records[('new', arm, True)]['result'], r['result'])
        for arm in ('off', 'direct-shadow', 'direct-execute'):
            self.assertNotIn('freight_env', self.records[('new', arm, False)]['result'])
            self.assertNotIn('policy', self.records[('new', arm, False)]['result'])

    def test_machinery_stages_the_wrapper_and_measures_its_startup(self):
        r, direct = self.records[('new', 'machinery', False)], self.records[('new', 'direct-execute', False)]
        uploaded = [Path(call[2]).name for call in r['calls'] if call[0] == 'upload' and call[3] == PILOT_DROOT + '/strace']
        self.assertEqual(uploaded, ['trace-wrap'])
        sums = [call for call in r['calls'] if call[2:4] == ['sha256sum', PILOT_DROOT + '/strace']]
        self.assertEqual(len(sums), 1)
        chown = [c for c in r['calls'] if c[2:4] == ['runc', 'exec'] and '--user' in c]
        self.assertEqual(chown, [c for c in direct['calls'] if c[2:4] == ['runc', 'exec'] and '--user' in c])
        measured = [c for c in r['calls'] if '/usr/bin/python3' in c]
        self.assertEqual(measured, [['exec', r['result']['source_vm'], 'runc', 'exec', 'zb-workload', '/usr/bin/python3', '-I', '-B', '-c', 'STARTUP']])
        self.assertEqual([c for c in direct['calls'] if '/usr/bin/python3' in c], [])
        self.assertTrue(r['direct_staging'].startswith('total 0\nwrapper-startup '))
        self.assertTrue(direct['direct_staging'].startswith('total 0\n'))
        self.assertNotIn('wrapper-startup', direct['direct_staging'])
        self.assertEqual(set(r['prepared']), set(direct['prepared']))

    def test_clean_arm_shares_the_direct_execute_path(self):
        clean, direct = self.records[('new', 'direct-execute-clean', False)], self.records[('new', 'direct-execute', False)]
        self.assertEqual((clean['calls'], clean['runner']['argv'], clean['prepared'], clean['direct_staging']),
                         (direct['calls'], direct['runner']['argv'], direct['prepared'], direct['direct_staging']))
        self.assertEqual(clean['runner']['env']['FREIGHT_REMOVE_CALL_DIR'], '1')
        self.assertIsNone(clean['runner']['env']['FREIGHT_POLICY'])

    def test_direct_execute_statements_are_identical_to_the_control_kit(self):
        ctl, new = (self.ctl/'pilot.py').read_text(), (self.new/'pilot.py').read_text()
        ops = [op for op in difflib.SequenceMatcher(None, ctl.splitlines(), new.splitlines(), autojunk=False).get_opcodes() if op[0] != 'equal']
        self.assertEqual([op[0] for op in ops], ['replace', 'replace', 'insert', 'insert', 'insert'], ops)
        replaced = [(ctl.splitlines()[op[1]:op[2]], new.splitlines()[op[3]:op[4]]) for op in ops if op[0] == 'replace']
        self.assertEqual([len(a) for a, _ in replaced], [1, 1])
        self.assertTrue(replaced[0][0][0].startswith('Usage: pilot.py KIT SCOPE RUN'))
        self.assertIn('[off|direct-shadow|direct-execute|resident|stock-all|machinery|direct-execute-clean]', replaced[0][1][0])
        self.assertTrue(replaced[1][0][0].startswith("MODE = sys.argv[4]"))
        self.assertTrue(replaced[1][1][0].endswith("assert MODE in ('off', 'direct-shadow', 'direct-execute', 'resident', 'stock-all', 'machinery', 'direct-execute-clean')"))
        ctl_tree, new_tree = ast.parse(ctl), ast.parse(new)

        def body(tree):
            return next(n for n in tree.body if isinstance(n, ast.Try)).body

        test = ast.dump(ast.parse("MODE == 'off'", mode='eval').body)
        ctl_if = next(n for n in body(ctl_tree) if isinstance(n, ast.If) and ast.dump(n.test) == test)
        new_if = next(n for n in body(new_tree) if isinstance(n, ast.If) and ast.dump(n.test) == test)
        self.assertEqual([ast.dump(s) for s in new_if.body], [ast.dump(s) for s in ctl_if.body])           # the off body
        self.assertEqual([ast.get_source_segment(new, s) for s in new_if.body], [ast.get_source_segment(ctl, s) for s in ctl_if.body])
        self.assertEqual(len(new_if.orelse), 1)
        machinery = new_if.orelse[0]
        self.assertEqual(ast.dump(machinery.test), ast.dump(ast.parse("ARM == 'machinery'", mode='eval').body))
        self.assertEqual([ast.dump(s) for s in machinery.orelse], [ast.dump(s) for s in ctl_if.orelse])   # the direct body
        self.assertEqual([ast.get_source_segment(new, s) for s in machinery.orelse], [ast.get_source_segment(ctl, s) for s in ctl_if.orelse])
        self.assertEqual([ast.get_source_segment(new, s) for s in body(new_tree) if s is not new_if],
                         [ast.get_source_segment(ctl, s) for s in body(ctl_tree) if s is not ctl_if])   # every other statement of the try
        # Module level: the control statements are all present, unchanged, in order, except the two replaced lines and the try.
        dumps = lambda tree: [ast.dump(s) for s in tree.body]   # noqa: E731
        old, fresh = dumps(ctl_tree), dumps(new_tree)
        added = [d for d in fresh if d not in old]
        changed = [d for d in old if d not in fresh]
        self.assertEqual(len(added), 10, [a[:50] for a in added])   # WRAPPER, FIVE, ARM/MODE, STARTUP, the For and If of the variables, the try, the two replaced
        self.assertEqual(len(changed), 3)
        self.assertEqual([d for d in fresh if d in old], [d for d in old if d in fresh])

    def test_checkpoint_diff_has_only_the_described_hunks(self):
        ctl, new = (self.ctl/'scripts/zb-trace/stock/checkpoint.py').read_text(), (self.new/'scripts/zb-trace/stock/checkpoint.py').read_text()

        def parts(text):
            out = {}
            for node in ast.parse(text).body:
                if isinstance(node, ast.ClassDef):
                    for item in node.body:
                        if isinstance(item, ast.FunctionDef):
                            out[f'{node.name}.{item.name}'] = ast.get_source_segment(text, item)
                elif isinstance(node, ast.FunctionDef):
                    out[node.name] = ast.get_source_segment(text, node)
                elif isinstance(node, ast.If):
                    out['__main__'] = ast.get_source_segment(text, node)
                else:
                    out[f'module:{node.lineno}'] = ast.dump(node)
            return out
        old, fresh = parts(ctl), parts(new)
        self.assertEqual(sorted(set(fresh) - set(old)), ['Pilot.remove_call_dirs'])
        self.assertFalse(set(old) - set(fresh))
        self.assertEqual(sorted(k for k in old if old[k] != fresh[k]), ['Pilot.consider', '__main__'])
        self.assertEqual(len([k for k in old if k.startswith('module:')]), 29)
        hunks = [l for l in difflib.unified_diff(ctl.splitlines(), new.splitlines(), lineterm='', n=0) if l.startswith('@@')]
        self.assertEqual(len(hunks), 8, hunks)


# Extra: the guest measurement script of pilot.py, run on this host ***********************************************
class StartupScriptTest(unittest.TestCase):
    def test_startup_script_runs_20_plus_20_times_and_cleans_up(self):
        tree = ast.parse((KIT/'pilot.py').read_text())
        script = next(ast.literal_eval(n.value) for n in tree.body if isinstance(n, ast.Assign)
                      and getattr(n.targets[0], 'id', '') == 'STARTUP')
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root/'strace').write_bytes((KIT/'trace-wrap').read_bytes())
            os.chmod(root/'strace', 0o500)
            code = script.replace("'/opt/aries-freight-direct/startup-%d'", repr(str(root/'startup-%d'))).replace(
                "'/opt/aries-freight-direct/strace'", repr(str(root/'strace')))
            done = subprocess.run([sys.executable, '-I', '-B', '-c', code], capture_output=True, text=True, timeout=300)
            self.assertEqual(done.returncode, 0, done.stderr)
            report = json.loads(done.stdout)
            self.assertEqual(sorted(report), ['bare', 'wrapped'])
            for series in report.values():
                self.assertEqual(len(series['ns']), 20)
                self.assertEqual(series['exit_codes'], [0]*20)
                self.assertEqual(series['median_ns'], (sorted(series['ns'])[9] + sorted(series['ns'])[10]) / 2)
                self.assertTrue(all(n > 0 for n in series['ns']))
            self.assertEqual(sorted(p.name for p in root.iterdir()), ['strace'])
            self.assertGreater(report['wrapped']['median_ns'], report['bare']['median_ns'])


# Internal: one pilot.py run under a mocked CLI ***********************************************************************
def probe(pilot_path, kit, scope, arm):
    import pathlib
    import runpy
    kit, scope = pathlib.Path(kit).resolve(), pathlib.Path(scope)
    vm = '11111111-2222-4333-8444-555555555555'
    record = dict(calls=[], runner=None)
    state = dict(started=False, deleted=False, uploads={})
    fake = {'metadata.json': b'metadata', 'trajectory': b'trajectory', 'rollout': b'rollout'}
    digests = {b'metadata': 'b84924656e9ad59cdff56650a616132f83b4743723faafebb5611c7271ecd63f',
               b'trajectory': '9608586b29c936f380fcf5fe0c794e9c3d50065b81ef3af58ad922414ff16cc5',
               b'rollout': '4d7eceddbb8536243ea37d17d60fb4feb0c69039f07cca1c608c97b157b82d84'}
    real_sha256, real_read = hashlib.sha256, pathlib.Path.read_bytes

    class StopRun(Exception):
        pass

    def read_bytes(self):
        return fake[self.name] if str(self).startswith('/local/zb-study3-stock/freight-dispatch-shift/') else real_read(self)

    def sha256(data=b'', **kwargs):
        return types.SimpleNamespace(hexdigest=lambda: digests[data]) if data in digests else real_sha256(data, **kwargs)

    def check_output(argv, **kwargs):
        argv = [str(a) for a in argv]
        if argv[0] == 'ip':
            return b''
        assert argv[0] == '/local/zb-study3-stock/cli-bundle/aenv', argv
        record['calls'].append(argv[1:])
        sub = argv[1]
        if sub == 'list':
            return json.dumps([] if not state['started'] or state['deleted'] else [dict(sandboxID=vm, templateID=FREIGHT_SEED)]).encode()
        if sub == 'start':
            state['started'] = True
            return (vm+'\n').encode()
        if sub == 'delete':
            state['deleted'] = True
            return b''
        if sub == 'upload':
            state['uploads'][argv[4]] = argv[3]   # guest path -> kit file
            return b''
        if sub == 'exec' and argv[3] == 'sha256sum':   # aenv exec VM sha256sum GUEST_PATH: the digest of the uploaded kit file
            return f'{real_sha256(pathlib.Path(state["uploads"][argv[4]]).read_bytes()).hexdigest()}  {argv[4]}\n'.encode()
        if sub == 'exec' and argv[3:5] == ['runc', 'exec'] and '--user' in argv:
            return b'total 0\n'
        if sub == 'exec' and '/usr/bin/python3' in argv:
            return b'{"wrapped": {"ns": [], "exit_codes": [], "median_ns": 1}, "bare": {"ns": [], "exit_codes": [], "median_ns": 1}}\n'
        return b''

    def run(argv, **kwargs):
        if argv[0] == 'sha256sum':
            return types.SimpleNamespace(returncode=0)
        record['runner'] = dict(argv=[str(a) for a in argv], env={k: os.environ.get(k) for k in (
            'STOCK_REPLAY_BINARY', 'POINT_BINDINGS', 'FREIGHT_LIVE_PROBE', *VARIABLES)})
        raise StopRun()

    import subprocess as sp
    import time
    sys.path.insert(0, str(kit))   # pilot.py imports pair_cleanup from the kit directory
    sp.check_output, sp.run, hashlib.sha256, pathlib.Path.read_bytes, time.sleep = check_output, run, sha256, read_bytes, lambda s: None
    sys.argv = [str(pilot_path), str(kit), str(scope), 'r1', arm]
    try:
        runpy.run_path(str(pilot_path), run_name='__main__')
    except SystemExit as error:
        record['exit'] = error.code
    norm = lambda text: text.replace(str(kit), 'KIT')   # noqa: E731
    record['calls'] = [[norm(c) if isinstance(c, str) else c for c in call] for call in record['calls']]
    for call in record['calls']:
        if call[0] == 'exec' and '/usr/bin/python3' in call:
            call[-1] = 'STARTUP'
    if record['runner'] is None:   # the pilot stopped before the runner: report why
        print(json.dumps(dict(stopped=json.loads((kit/'prepared/result.json').read_text()).get('first_error'))))
        return
    record['runner']['argv'] = [norm(a) for a in record['runner']['argv']]
    record['runner']['env'] = {k: norm(v) if v else v for k, v in record['runner']['env'].items()}
    record['prepared'] = sorted(str(p.relative_to(kit)) for p in (kit/'prepared').rglob('*'))
    result = json.loads((kit/'prepared/result.json').read_text())
    record['result'] = {k: v for k, v in result.items() if not k.endswith('_ns')}
    record['result']['scope'] = 'SCOPE'
    staging = kit/'prepared/direct-staging.txt'
    record['direct_staging'] = norm(staging.read_text()) if staging.exists() else None
    print(json.dumps(record))


if __name__ == '__main__' and len(sys.argv) > 1 and sys.argv[1] == 'probe':
    probe(*sys.argv[2:])
elif __name__ == '__main__':
    assert not set(os.environ) & set(VARIABLES), 'run this check with the two variables unset'
    unittest.main()
