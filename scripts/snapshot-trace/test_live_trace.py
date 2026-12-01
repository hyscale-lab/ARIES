"""Local controls for the decision-time guest export."""
from collections import Counter
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import Mock, patch

HERE = Path(__file__).resolve().parent
NONCE = 'a'*64


class OptimisticRuleTest(unittest.TestCase):
    def test_bound_current_trace_vetoes_only_decoded_successful_mutation(self):
        from classify import FILE_LIMIT, RULES
        from live_boundary import MAPPING_RULE, OPTIMISTIC_RULE, assess, boundary, classify_frame

        boot = 'c8c72add-b37a-4d42-ae14-0f215d2a6948'
        binding = dict(nonce=NONCE, boot_id=boot, sandbox_id='vm', parent_snapshot_id='parent',
                       generation=2, vmm_pid=88, vmm_ticks=12)
        observer = dict(binding=NONCE, boot_id=boot, root_pid=10, tracer_pid=55, verified_tracer_pid=55,
                        tracer_ticks=10, file_limit_bytes=FILE_LIMIT, attach_outcome='attached',
                        collector_profile=RULES, armed=True, expired=False, begin_ms=1, armed_ms=2, end_ms=3,
                        armed_unix_ns=1000000000, exit=0, signal=0, ptracer_errno=0, cpu_us=0,
                        max_rss_kib=0, supervisor_cpu_us=0, supervisor_max_rss_kib=0)
        terminal = dict(binding=NONCE, supervisor_pid=66, supervisor_ticks=11,
                        supervisor_exit=0, supervisor_signal=0)
        files = {'observer.json': json.dumps(observer).encode(), 'terminal.json': json.dumps(terminal).encode(),
                 'diagnostics': b'strace: Process 10 attached\n'}

        def decision(syscall, *, row_changes=None, exit_code=0, carried=False, frame_files=files, sentinel=None,
                     publish=False, rule=OPTIMISTIC_RULE, bound_rule=None):
            row = binding | dict(status='trace_exported', observer_drained=True, residue_removed=True)
            row.update(row_changes or {})
            body = {'syscalls': ('10 1.000001 execve("/bin/tool", [], []) = 0\n'
                                  f'10 1.000002 {syscall}\n'
                                  '10 1.000003 +++ exited with 0 +++\n').encode()} | frame_files
            if row['status'] == 'trace_missing':
                body = {}
            if publish:
                with tempfile.TemporaryDirectory() as d:
                    pilot = Mock()
                    pilot.a.output, pilot.a.step = Path(d), 4
                    prior = binding | dict(host_ns=1, call_id='call_fixture', argv_sha256='b'*64)
                    if rule != OPTIMISTIC_RULE:
                        prior['rule'] = bound_rule or rule
                    (pilot.a.output/'freight-trace-before-4.json').write_text(json.dumps(prior))
                    dispatch = dict(source_call_id='call_fixture', monotonic_ns=2, sequence=1, step_id=4)
                    reply = dispatch | dict(monotonic_ns=3, exit_code=exit_code)
                    current = {k: v for k, v in binding.items() if k != 'nonce'}
                    with patch('live_boundary.export', return_value=(row, body, 1)), patch(
                        'live_boundary.identity', return_value=current,
                    ):
                        boundary(pilot, None, dispatch, reply, optimistic=True, sentinel=sentinel, rule=rule)
                    return json.loads((pilot.a.output/'freight-trace-boundary-4.json').read_text())
            classify_frame(row, body, exit_code, optimistic=True, sentinel=sentinel, rule=rule)
            if not row_changes and frame_files is files and exit_code == 0:
                self.assertEqual(row['coverage']['exit_comparison'], 'match')
            return assess(binding, row, optimistic=True, carried=carried, rule=rule) | {
                'sentinel_mutation': row.get('coverage', {}).get('sentinel_mutation', False),
            }

        for protection, flags, fd, returned, veto in (
            ('PROT_READ|PROT_WRITE', 'MAP_SHARED', '5</work/canary>', '0x1000', True),
            ('PROT_WRITE', 'MAP_SHARED_VALIDATE|MAP_FIXED', '5</work/canary>', '0x1000', True),
            ('PROT_WRITE', 'MAP_SHARED|MAP_ANONYMOUS', '-1', '0x1000', True),
            ('PROT_WRITE', 'MAP_SHARED', '5</work/canary>', '-1 EACCES (Permission denied)', False),
            ('PROT_WRITE', 'MAP_PRIVATE', '5</work/MAP_SHARED>', '0x1000', False),
            ('PROT_READ', 'MAP_SHARED', '5</work/PROT_WRITE>', '0x1000', False),
        ):
            syscall = f'mmap(NULL, 4096, {protection}, {flags}, {fd}, 0) = {returned}'
            with self.subTest(syscall=syscall):
                result = decision(syscall, publish=True, rule=MAPPING_RULE)
                self.assertEqual(result['rule'], MAPPING_RULE)
                self.assertEqual(result['candidate'], not veto)
                self.assertEqual(result['possible_writes'], {'writable-shared-mapping': 1} if veto else {})
                self.assertEqual(result['candidate_reason'],
                                 'possible_write' if veto else 'no_concrete_effect_observed')
                self.assertFalse(result['concrete_effects'])
                self.assertNotIn('/work', json.dumps(result))
                self.assertTrue(decision(syscall)['candidate'])

        for syscall in (
            'write(5</work/log>, ""..., 12) = 12',
            'openat(AT_FDCWD, "relative", O_WRONLY|O_TRUNC) = 5</work/log>',
            'openat(AT_FDCWD, "relative", O_CREAT|O_EXCL|O_WRONLY, 0600) = 5</work/log>',
            'renameat(4</work>, "old", 4</work>, "new") = 0',
            'copy_file_range(4</source>, NULL, 5</work/log>, NULL, 5, 0) = 5',
            'unlink("/tmp/x") = 0',
            'unlink("/tmp/x")' + ' '*24 + '= 0',
            'unlinkat(4</workspace>, "state", 0)         = 0',
            'unlinkat(AT_FDCWD</workspace>, "state", 0)   = 0',
        ):
            with self.subTest(syscall=syscall):
                result = decision(syscall)
                self.assertFalse(result['candidate'])
                self.assertTrue(result['concrete_effects'])
                self.assertNotIn('/work', json.dumps(result))
        for syscall in (
            'write(5</work/log>, ""..., 12) = -1 ENOSPC (No space left on device)',
            'openat(AT_FDCWD, "/work/log", O_WRONLY|O_CREAT, 0600) = 5</work/log>',
            'write(5</dev/null<char 1:3>>, ""..., 12) = 12',
            'read(5<pipe:[124]>, ""..., 1) = 1',
            'lseek(5</work/log>, 1, SEEK_CUR) = 2',
            'connect(4<TCP:[101]>, {}, 16) = 0',
            'unknown_syscall(123) = 0',
            'unlink("/tmp/x")' + ' '*24 + '= -1 ENOENT (No such file or directory)',
            'unlinkat(AT_FDCWD</workspace>, "state", 0)   = -1 ENOENT (No such file or directory)',
        ):
            with self.subTest(syscall=syscall):
                result = decision(syscall)
                self.assertTrue(result['candidate'])
                self.assertIn('event-feed-outside-lineage', result['gaps'])
                self.assertFalse(result['reuse_authorized'])
        for controls in (dict(exit_code=1), dict(carried=True),
                         dict(row_changes={'observer_drained': False}),
                         dict(row_changes={'nonce': 'b'*64}),
                         dict(row_changes={'evidence_limited': True}),
                         dict(row_changes={'vmm_ticks': 9}),
                         dict(row_changes={'status': 'trace_missing'}),
                         dict(frame_files={k: v for k, v in files.items() if k != 'terminal.json'})):
            self.assertFalse(decision('getuid() = 0', **controls)['candidate'])
        for record, gap in (
            ('getuid() = 0\ncorrupt interior record', 'unsupported-trace-record'),
            ('write(5</work/log>, ""..., 12) = not-a-result', 'unavailable-syscall-result'),
            ('write(5</work/log>, ""..., 12 = 12', 'unavailable-syscall-result'),
            ('<... read resumed>"", 12) = 0', 'unpaired-syscall'),
            ('write(5</workspace/state>, ""..., 12 <unfinished ...>', 'unfinished-syscall'),
        ):
            with self.subTest(gap=gap):
                result = decision(record)
                self.assertIn(gap, result['gaps'])
                self.assertEqual(result['candidate_reason'], 'unqualified_observation')
                self.assertFalse(result['candidate'])

        from live_native_fixture import require_write_veto

        sentinel = '/tmp/control-private-canary'
        write = f'write(5<{sentinel}>, ""..., 9)    = 9'
        qualified = decision(write, sentinel=sentinel)
        require_write_veto(qualified)
        for rejected in (
            decision('write(5</tmp/runtime-log>, ""..., 9) = 9', sentinel=sentinel),
            decision(write.replace('= 9', '= -1 ENOSPC (No space left on device)'), sentinel=sentinel),
            decision(write, sentinel=sentinel, row_changes={'evidence_limited': True}),
            qualified | {'candidate': True},
        ):
            with self.assertRaisesRegex(ValueError, 'sentinel veto'):
                require_write_veto(rejected)
        self.assertNotIn(sentinel, json.dumps(qualified))

        records = [
            'read(5<pipe:[124]>,  <unfinished ...>',
            '<... read resumed>0x123, 1) = ? ERESTARTSYS (To be restarted if SA_RESTART is set)',
            'rt_sigreturn({mask=[]}) = -1 EINTR (Interrupted system call)',
            'restart_syscall(<... resuming interrupted read ...>) = 0',
            'exit_group(0) = ?',
            'openat(AT_FDCWD, "canary = name", O_RDONLY) = 5</tmp/canary = name>',
            'read(5</tmp/canary>, 0x123, 1) = ?',
            'getuid() = ? <unavailable>',
            'private-canary bare record',
            'getuid()',
            'write(5</tmp/canary>, ""..., 12 = 12',
            'getuid() = bogus',
        ]
        result = decision('\n10 1.000002 '.join(records), publish=True, row_changes={
            'coverage': {'unavailable_syscall_result': {'counts': {'private-canary': 1}, 'saturated': False}},
        })
        self.assertEqual(result['coverage']['unavailable_syscall_result'], {
            'counts': {'restart-pseudo-result': 1, 'fd-annotation-separator': 1, 'unknown-return': 2,
                       'unrecognized-call-shape': 1, 'missing-result-separator': 1,
                       'invalid-call-end': 1, 'other-return-shape': 1},
            'saturated': False,
        })
        self.assertEqual(result['candidate_reason'], 'unqualified_observation')
        self.assertFalse(result['candidate'])
        self.assertFalse(result['concrete_effects'])
        self.assertIn('unavailable-syscall-result', result['gaps'])
        self.assertNotIn('canary', json.dumps(result))
        without_restart = decision('\n10 1.000002 '.join(r for r in records if not r.startswith('restart_syscall(')),
                                   publish=True)
        self.assertEqual(without_restart['coverage']['unavailable_syscall_result'],
                         result['coverage']['unavailable_syscall_result'])
        for count, saturated in ((255, False), (256, True)):
            with self.subTest(count=count):
                row = decision('\n10 1.000002 '.join(['getuid() = ?']*count), publish=True)
                self.assertEqual(row['coverage']['unavailable_syscall_result'], {
                    'counts': {'unknown-return': 255}, 'saturated': saturated,
                })
        incomplete = decision('write(5</tmp/canary>, ""..., 12 <unfinished ...>', publish=True)
        self.assertIn('unfinished-syscall', incomplete['gaps'])

        from classify import TOOL_PROFILE
        from live_boundary import TOOL_RULE

        tool_files = files | {'observer.json': json.dumps(observer | {'collector_profile': TOOL_PROFILE}).encode()}
        late_exec = tool_files | {'syscalls': (
            b'10 1.000001 write(5</work/canary>, ""..., 12) = 12\n'
            b'10 1.000002 execve("/bin/tool", [], []) = 0\n'
            b'10 1.000003 +++ exited with 0 +++\n'
        )}
        with self.subTest(control='missing gate exec before observed write'):
            result = decision('getuid() = 0', frame_files=late_exec, rule=TOOL_RULE, publish=True)
            self.assertFalse(result['candidate'])
            self.assertIn('unverified-tool-start', result['gaps'])
            self.assertEqual(result['concrete_effects'], {'file-data-change': 1})
            self.assertEqual(result['effect_scope'], 'unverified-capture')

        for name in ('mmap', 'mmap2'):
            with self.subTest(control='mapping without offset', syscall=name):
                syscall = f'{name}(NULL, 4096, PROT_READ, MAP_PRIVATE, 5</work/canary>) = 0x1000'
                result = decision(syscall, frame_files=tool_files, rule=TOOL_RULE, publish=True)
                self.assertFalse(result['candidate'])
                self.assertIn('unsupported-trace-record', result['gaps'])
                self.assertFalse(result['possible_writes'])
        for protection, flags, offset, returned, possible in (
            ('PROT_WRITE', 'MAP_SHARED', '0x1000', '0x2000', True),
            ('PROT_WRITE', 'MAP_SHARED_VALIDATE', '0', '0x2000', True),
            ('PROT_WRITE', 'MAP_PRIVATE', '0', '0x2000', False),
            ('PROT_READ', 'MAP_SHARED', '0', '0x2000', False),
            ('PROT_WRITE', 'MAP_SHARED', '0', '-1 EACCES (Permission denied)', False),
            ('PROT_WRITE', 'MAP_SHARED', 'bad', '0x2000', None),
        ):
            syscall = f'mmap(NULL, 4096, {protection}, {flags}, 5</tmp/map,canary>, {offset}) = {returned}'
            with self.subTest(syscall=syscall):
                result = decision(syscall, frame_files=tool_files, rule=TOOL_RULE, publish=True)
                self.assertEqual('unsupported-trace-record' in result['gaps'], possible is None)
                self.assertEqual(result['possible_writes'], {'writable-shared-mapping': 1} if possible else {})
                self.assertFalse(result['concrete_effects'])

        for intact in ('write(5</tmp/test>, "x", 1) = 1', 'read(5</tmp/test>, 0x12, 1) = ?'):
            with self.subTest(control='unterminated FD', syscall=intact):
                result = decision(intact.replace('/tmp/test>', '/tmp/test'),
                                  frame_files=tool_files, rule=TOOL_RULE, publish=True)
                self.assertFalse(result['candidate'])
                self.assertIn('unavailable-syscall-result', result['gaps'])
                self.assertFalse(result['concrete_effects'])
                self.assertEqual(result['coverage']['unavailable_syscall_result']['counts'], {'invalid-call-end': 1})
                valid = decision(intact, frame_files=tool_files, rule=TOOL_RULE, publish=True)
                self.assertNotIn('unavailable-syscall-result', valid['gaps'])
                if intact.startswith('write'):
                    self.assertEqual(valid['concrete_effects'], {'file-data-change': 1})
                else:
                    self.assertEqual(valid['coverage']['unavailable_syscall_result']['counts'], {'unknown-return': 1})

        unknown = ('getuid() = ? <unavailable>\n10 1.000002 '
                   'read(5<pipe:[124]>, 0x12, 1) = ? ERESTARTSYS (To be restarted if SA_RESTART is set)')
        result = decision(unknown, frame_files=tool_files, rule=TOOL_RULE, publish=True)
        self.assertFalse(result['candidate'])
        self.assertIn('unverified-tool-start', result['gaps'])
        self.assertNotIn('unavailable-syscall-result', result['gaps'])
        self.assertEqual(result['rule'], TOOL_RULE)
        self.assertEqual(result['coverage']['unavailable_syscall_result'], {
            'counts': {'unknown-return': 1, 'restart-pseudo-result': 1}, 'saturated': False,
        })
        with self.assertRaisesRegex(ValueError, 'rule pin'):
            decision(unknown, frame_files=tool_files, rule=TOOL_RULE, publish=True, bound_rule=MAPPING_RULE)
        self.assertFalse(decision(unknown, rule=TOOL_RULE, publish=True)['candidate'])
        no_exec = tool_files | {'syscalls': b'10 1.000002 getuid() = ?\n10 1.000003 +++ exited with 0 +++\n'}
        result = decision(unknown, frame_files=no_exec, rule=TOOL_RULE, publish=True)
        self.assertFalse(result['candidate'])
        self.assertIn('missing-initial-exec', result['gaps'])
        bad_exec = no_exec | {'syscalls': b'10 1.000002 execve() = 0\n10 1.000003 +++ exited with 0 +++\n'}
        self.assertFalse(decision(unknown, frame_files=bad_exec, rule=TOOL_RULE, publish=True)['candidate'])
        gate = tool_files | {'syscalls': (b'10 1.000000 getuid() = ?\n'
                                          b'10 1.000001 execve("/bin/tool", [], []) = 0\n'
                                          b'10 1.000003 +++ exited with 0 +++\n')}
        result = decision(unknown, frame_files=gate, rule=TOOL_RULE, publish=True)
        self.assertFalse(result['candidate'])
        self.assertEqual(result['effect_scope'], 'unverified-capture')
        result = decision(unknown, frame_files=tool_files, rule=TOOL_RULE, row_changes={'vmm_ticks': 7})
        self.assertFalse(result['candidate'])
        for syscall, gap in (
            ('read((0x123, 1) = ?', 'unavailable-syscall-result'),
            ('read(0x123, , 1) = ?', 'unavailable-syscall-result'),
            ('getuid() extra) = ?', 'unavailable-syscall-result'),
            ('getuid() = ? ERESTARTSYS invalid', 'unavailable-syscall-result'),
            ('getuid() = ? ERESTARTSYS (invalid)', 'unavailable-syscall-result'),
            ('getuid() = 0 invalid', 'unavailable-syscall-result'),
            ('getuid(\x00) = ?', 'unsupported-trace-record'),
            ('<... read resumed>0x123, 1) = ?', 'unpaired-syscall'),
            ('corrupt\nbad record', 'unsupported-trace-record'),
            ('clone(child_stack=NULL, flags=SIGCHLD) = 11', 'missing-descendant-exit'),
        ):
            with self.subTest(syscall=syscall):
                result = decision(f'{unknown}\n10 1.000002 {syscall}',
                                  frame_files=tool_files, rule=TOOL_RULE, publish=True)
                self.assertFalse(result['candidate'])
                self.assertIn(gap, result['gaps'])
                self.assertNotIn('canary', json.dumps(result))
        self.assertNotIn('unavailable_syscall_result', incomplete['coverage'])
        self.assertFalse(incomplete['candidate'])


class LiveExportTest(unittest.TestCase):
    @unittest.skipUnless(shutil.which('strace') and shutil.which('go'), 'requires local strace and Go')
    def test_diagnostic_export_watchdog_leaves_standard_bounds(self):
        nonce = 'a'*64
        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            root.chmod(0o700)
            tool = root/'live-export'
            subprocess.run(['go', 'build', '-trimpath', '-o', tool, './scripts/snapshot-trace/live-export'],
                           cwd=HERE.parent.parent, check=True, timeout=30)
            for name in ('guest-trace', 'strace', 'activity'):
                (root/name).write_bytes(b'fixture')
            (root/'activity').chmod(0o600)
            (root/'calls').mkdir(mode=0o700)
            expected = {name: hashlib.sha256((root/name).read_bytes()).hexdigest()
                        for name in ('guest-trace', 'strace', 'live-export')}
            base = ['strace', '-f', '-o', os.devnull]

            def capture(delay, *args):
                return subprocess.run([*base, '-P', root/'guest-trace', '-e', 'trace=openat',
                                       '-e', f'inject=openat:delay_enter={delay}', tool, root, *args],
                                      stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=10)

            standard = capture('1500ms')
            self.assertEqual((standard.returncode, standard.stdout), (124, b''))
            diagnostic = capture('1500ms', '--diagnostic-identity')
            self.assertEqual(diagnostic.returncode, 0)
            report = json.loads(diagnostic.stdout)
            self.assertEqual(report['pins'], expected)
            self.assertEqual(report['boot_id'], Path('/proc/sys/kernel/random/boot_id').read_text().strip())
            self.assertGreater(report['guest_elapsed_ns'], 1_000_000_000)
            watchdog = capture('6s', '--diagnostic-identity')
            self.assertEqual((watchdog.returncode, watchdog.stdout), (124, b''))
            def collect(delay, *args):
                return subprocess.run([*base, '-e', 'trace=write', '-e',
                                       f'inject=write:delay_enter={delay}:when=1', tool, root, nonce, *args],
                                      stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=10)

            collection = collect('1500ms')
            self.assertEqual((collection.returncode, collection.stdout), (124, b''))
            diagnostic = collect('1500ms', '--diagnostic-collection')
            self.assertEqual(diagnostic.returncode, 0)
            self.assertEqual(json.loads(diagnostic.stdout)['nonce'], nonce)
            watchdog = collect('6s', '--diagnostic-collection')
            self.assertEqual((watchdog.returncode, watchdog.stdout), (124, b''))
            invalid = subprocess.run([tool, root, nonce, '--diagnostic-identity'], capture_output=True, timeout=3)
            self.assertEqual((invalid.returncode, invalid.stdout, invalid.stderr), (1, b'', b''))

    def test_only_explicit_diagnostic_extends_host_export_wait(self):
        import live_boundary as live

        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            pilot = Mock()
            pilot.a.output, pilot.a.service = root, root/'service'
            pilot.a.sandbox, pilot.a.snapshot = 'vm', 'parent'
            pilot.a.step, pilot.a.trace_call_id, pilot.a.trace_argv_sha256 = 4, 'call_test', 'b'*64
            pilot.work = dict(sandbox_id='vm', generation=1, allow_zero=False, socket='/unused')
            pins = {name: 'b'*64 for name in ('guest-trace', 'strace', 'live-export')}
            (root/'freight-live-pins.json').write_text(json.dumps(pins))
            frame = json.dumps(dict(pins=pins, boot_id='c8c72add-b37a-4d42-ae14-0f215d2a6948'))
            popen = subprocess.Popen
            calls = []

            def spawn(argv, **kwargs):
                child = popen([sys.executable, '-c', f'print({frame!r})'], **kwargs)
                wait = child.wait

                def record(timeout=None):
                    if timeout is not None:
                        calls.append((argv[5:], timeout))
                    return wait(timeout=timeout)

                child.wait = record
                return child

            def bind(_):
                return None, os.open(os.devnull, os.O_RDONLY), 12, 34

            with patch('live_boundary.subprocess.Popen', side_effect=spawn), patch(
                'live_boundary.time.monotonic', return_value=1,
            ):
                self.assertEqual(set(live.before(pilot, bind, diagnostic_identity=True)), {'nonce'})
                live.identity(pilot, bind)
                live.export(pilot, NONCE)
                live.export(pilot, NONCE, '--diagnostic-collection')
            self.assertEqual(calls, [(['--diagnostic-identity'], 7), ([], 2), ([NONCE], 2),
                                     ([NONCE, '--diagnostic-collection'], 7)])

    def test_diagnostic_boundary_names_export_failure_and_requires_complete_frame(self):
        import live_boundary as live

        boot = 'c8c72add-b37a-4d42-ae14-0f215d2a6948'
        pins = {name: 'b'*64 for name in ('guest-trace', 'strace', 'live-export')}
        capture = json.dumps(dict(nonce=NONCE, boot_id=boot, status='trace_missing',
                                  observer_drained=True, residue_removed=True)) + '\n'
        identity = json.dumps(dict(boot_id=boot, pins=pins)) + '\n'
        cases = ((False, 'nonce-collection', 'exporter-eof-wait'), (True, None, None),
                 (True, 'nonce-collection', 'exporter-read'), (True, 'post-capture-identity', 'exporter-eof-wait'))
        for extended, failure, check in cases:
            with self.subTest(extended=extended, failure=failure, check=check), tempfile.TemporaryDirectory() as d:
                root = Path(d)
                pilot = Mock()
                pilot.a.output, pilot.a.service = root, root/'private-service'
                pilot.a.sandbox, pilot.a.snapshot, pilot.a.step = 'private-vm', 'private-parent', 4
                pilot.work = dict(sandbox_id=pilot.a.sandbox, generation=1, allow_zero=False, socket='/unused')
                prior = dict(nonce=NONCE, boot_id=boot, call_id='call_test', argv_sha256='b'*64, host_ns=1,
                             sandbox_id=pilot.a.sandbox, parent_snapshot_id=pilot.a.snapshot, generation=1,
                             vmm_pid=12, vmm_ticks=34)
                (root/'freight-trace-before-4.json').write_text(json.dumps(prior))
                (root/'freight-live-pins.json').write_text(json.dumps(pins))
                dispatch = dict(source_call_id='call_test', monotonic_ns=2, sequence=1, step_id=4)
                reply = dispatch | dict(monotonic_ns=3, exit_code=0)
                popen = subprocess.Popen
                calls = []

                def spawn(argv, **kwargs):
                    collecting = argv[5:6] == [NONCE]
                    calls.append(argv[5:])
                    label = 'nonce-collection' if collecting else 'post-capture-identity'
                    frame = capture if collecting else identity
                    if not extended or failure == label:
                        script = f'import os,time; print({frame!r}, end="", flush=True);'
                        if check == 'exporter-eof-wait':
                            script += 'os.close(1);'
                        script += 'time.sleep(30)'
                    else:
                        script = f'import time; time.sleep(.2); print({frame!r}, end="")'
                    return popen([sys.executable, '-c', script], **kwargs)

                def bind(_):
                    return None, os.open(os.devnull, os.O_RDONLY), 12, 34

                with patch('live_boundary.subprocess.Popen', side_effect=spawn), patch(
                    'live_boundary.HOST_TIMEOUT_S', .12,
                ), patch('live_boundary.DIAGNOSTIC_EXPORT_TIMEOUT_S', .7):
                    kwargs = dict(optimistic=True, diagnostic_exports=extended)
                    if failure:
                        error = subprocess.TimeoutExpired if check == 'exporter-eof-wait' else ValueError
                        with self.assertRaises(error), live.failure_diagnostic() as diagnostic:
                            live.boundary(pilot, bind, dispatch, reply, **kwargs)
                        expected = dict(failed_check=check, exporter_exit=None)
                        if extended:
                            expected['export_phase'] = failure
                        self.assertEqual(diagnostic, expected)
                        self.assertFalse((root/'freight-trace-boundary-4.json').exists())
                        pilot.event.assert_not_called()
                    else:
                        with live.failure_diagnostic() as diagnostic:
                            result = live.boundary(pilot, bind, dispatch, reply, **kwargs)
                        self.assertFalse(result['candidate'])
                        self.assertEqual(result['status'], 'trace_missing')
                        self.assertEqual(diagnostic, {})
                expected = [[NONCE, '--diagnostic-collection']] if extended else [[NONCE]]
                if extended and failure != 'nonce-collection':
                    expected.append(['--diagnostic-identity'])
                self.assertEqual(calls, expected)

    def test_pre_capture_reports_only_fixed_checks_and_observed_export_exit(self):
        import live_boundary as live

        cases = (
            ('provider-detail', None), ('snapshot-catalog', None), ('workload-binding', None),
            ('vmm-bind', None), ('exporter-spawn', None), ('exporter-eof-wait', 17),
            ('exporter-eof-wait', 124),
            ('exporter-eof-wait', None), ('exporter-read', None), ('exporter-frame', 0),
            ('pins-file', 0), ('pins-boot', 0), ('trace-receipt-write', 0), ('trace-event-append', 0),
            ('success', 0),
        )
        for index, (check, expected_exit) in enumerate(cases):
            with self.subTest(check=check, exit=expected_exit), tempfile.TemporaryDirectory() as d:
                root = Path(d)
                pilot = Mock()
                pilot.a.output, pilot.a.service = root, root/'service'
                pilot.a.step, pilot.a.sandbox, pilot.a.snapshot = 4, 'private-vm', 'private-parent'
                pilot.a.trace_call_id, pilot.a.trace_argv_sha256 = 'private-call', 'a'*64
                pilot.work = dict(sandbox_id=pilot.a.sandbox, generation=1, allow_zero=False, socket='/private-socket')
                pins = {name: 'b'*64 for name in ('guest-trace', 'strace', 'live-export')}
                if check != 'pins-file':
                    (root/'freight-live-pins.json').write_text(json.dumps(pins))
                frame = json.dumps(dict(pins=pins, boot_id='private-invalid' if check == 'pins-boot' else
                                        'c8c72add-b37a-4d42-ae14-0f215d2a6948'))+'\n'
                if check == 'exporter-frame':
                    frame = 'private-malformed\n'
                if check == 'trace-receipt-write':
                    (root/'freight-trace-before-4.json').touch()
                for label, method in (('provider-detail', pilot.detail), ('snapshot-catalog', pilot.record),
                                      ('trace-event-append', pilot.event)):
                    if check == label:
                        method.side_effect = OSError('private-error')
                if check == 'workload-binding':
                    pilot.work['allow_zero'] = True

                def bind(_):
                    if check == 'vmm-bind':
                        raise OSError('private-error')
                    return None, os.open(os.devnull, os.O_RDONLY), 12, 34

                popen = subprocess.Popen

                def spawn(_, **kwargs):
                    if check == 'exporter-spawn':
                        raise OSError('private-error')
                    if check == 'exporter-eof-wait' and expected_exit is None:
                        code = 'import os,time; os.close(1); time.sleep(30)'
                    elif check == 'exporter-read':
                        code = 'import time; time.sleep(30)'
                    else:
                        code = f'print({frame!r}, end=""); raise SystemExit({expected_exit or 0})'
                    return popen([sys.executable, '-c', code], **kwargs)

                with patch('live_boundary.subprocess.Popen', side_effect=spawn) as exported, patch(
                    'live_boundary.HOST_TIMEOUT_S', .6 if check in ('exporter-eof-wait', 'exporter-read')
                    and expected_exit is None else 2,
                ):
                    if check == 'success':
                        with live.failure_diagnostic() as diagnostic:
                            self.assertEqual(set(live.before(pilot, bind)), {'nonce'})
                        self.assertEqual(diagnostic, {})
                        self.assertEqual(set(json.loads((root/'freight-trace-before-4.json').read_text())),
                                         {'sandbox_id', 'parent_snapshot_id', 'boot_id', 'generation', 'vmm_pid',
                                          'vmm_ticks', 'identity_duration_ns', 'nonce', 'call_id', 'argv_sha256',
                                          'host_ns'})
                    else:
                        error = (subprocess.TimeoutExpired if check == 'exporter-eof-wait' and expected_exit is None
                                 else ValueError if check in ('workload-binding', 'exporter-eof-wait', 'exporter-read',
                                                              'exporter-frame', 'pins-boot') else OSError)
                        with self.assertRaises(error), live.failure_diagnostic() as diagnostic:
                            live.before(pilot, bind)
                        self.assertEqual(diagnostic, dict(failed_check=check, exporter_exit=expected_exit))
                    self.assertEqual(exported.call_count, int(index >= 4))

    @unittest.skipUnless(shutil.which('strace'), 'requires local strace')
    def test_reason_counts_on_real_strace_output(self):
        from classify import LINE, parse_trace

        script = r'''
import os, signal, time
fd = os.open('synthetic = path', os.O_CREAT | os.O_WRONLY, 0o600)
os.close(fd)
r, w = os.pipe()
parent = os.getpid()
signal.signal(signal.SIGUSR1, lambda *_: None)
signal.siginterrupt(signal.SIGUSR1, False)
child = os.fork()
if not child:
    for _ in range(3):
        time.sleep(.05)
        os.kill(parent, signal.SIGUSR1)
    os.write(w, b'x')
    os._exit(0)
os.read(r, 1)
os.waitpid(child, 0)
child = os.fork()
if not child:
    os.read(r, 1)
    os._exit(0)
time.sleep(.10)
os.kill(child, signal.SIGKILL)
os.waitpid(child, 0)
'''
        with tempfile.TemporaryDirectory() as d:
            trace = Path(d)/'trace'
            subprocess.run(['strace', '-f', '-I', '2', '-ttt', '-yy', '-s', '0', '-e', 'trace=all',
                            '--syscall-limit=50000', '-o', trace, sys.executable, '-c', script],
                           cwd=d, env={**os.environ, 'LC_ALL': 'C'}, capture_output=True, check=True, timeout=5)
            raw = trace.read_text()
        root = int(LINE.fullmatch(raw.splitlines()[0])[1])
        gaps, effects, coverage = parse_trace(raw, root, 0, concrete=Counter())
        self.assertEqual((gaps, effects), parse_trace(raw, root, 0)[:2])
        self.assertIn('unavailable-syscall-result', gaps)
        self.assertEqual(coverage['exit_comparison'], 'match')
        reasons = coverage['unavailable_syscall_result']
        self.assertFalse(reasons['saturated'])
        for label in ('restart-pseudo-result', 'fd-annotation-separator', 'unknown-return'):
            self.assertGreater(reasons['counts'].get(label, 0), 0, label)
        self.assertNotIn('synthetic', json.dumps(reasons))

    def test_fixture_census_reader_keeps_markers_separate_from_cli_result(self):
        from live_native_fixture import read_census

        cli = r'''
import os, sys, time
mode = sys.argv[1]
prefix = b"freight-census-v1 " + b"a" * 64 + b" "
if mode == "buffered-timeout":
    sys.stderr.buffer.write(prefix + b"entry\n" + prefix + b"end\n")
    time.sleep(60)
if mode == "buffered":
    sys.stderr.buffer.write(prefix + b"entry\n" + prefix + b"end\n")
else:
    os.write(2, b"private stderr canary\n" + prefix[:40])
    time.sleep(.02)
    os.write(2, prefix[40:] + b"entry\n" + b"x"*250 + prefix + b"ipv4\n")
    os.write(2, b"freight-census-v1 " + b"b"*64 + b" ipv6\n" + prefix + b"bad-stage\n" + prefix + b"end\n")
os.write(1, b"private stdout canary\n")
if mode == "buffered":
    sys.exit(0)
if mode == "open":
    time.sleep(60)
os.close(1)
os.close(2)
if mode == "closed":
    time.sleep(60)
sys.exit(17 if mode == "nonzero" else 0)
'''
        outcomes = {
            'ok': ('success', 0, True, None),
            'buffered': ('success', 0, True, None),
            'nonzero': ('nonzero', 17, True, subprocess.CalledProcessError),
            'open': ('deadline', None, False, subprocess.TimeoutExpired),
            'closed': ('deadline', None, True, subprocess.TimeoutExpired),
            'buffered-timeout': ('deadline', None, False, subprocess.TimeoutExpired),
        }
        for mode, (outcome, exit_code, eof, error) in outcomes.items():
            with self.subTest(mode=mode), tempfile.TemporaryDirectory() as d:
                path = Path(d)/'receipt.json'
                timeout = .8 if error is subprocess.TimeoutExpired else 3
                run = lambda: read_census([sys.executable, '-c', cli, mode], None, path, NONCE, timeout=timeout)
                if error is None:
                    self.assertEqual(run(), ['private stdout canary'])
                else:
                    with self.assertRaises(error) as raised:
                        run()
                    self.assertNotIn('private stderr', str(raised.exception))
                    self.assertNotIn('private stdout', str(raised.exception))
                row = json.loads(path.read_text())
                self.assertEqual((row['outcome'], row['exit_code'], row['nonce']), (outcome, exit_code, NONCE))
                self.assertEqual(row['stdout_eof_ns'] is not None, eof)
                self.assertEqual(row['stderr_eof_ns'] is not None, eof)
                self.assertEqual(row['exit_ns'] is not None, exit_code is not None)
                self.assertEqual(row['deadline_ns'] is not None, outcome == 'deadline')
                self.assertEqual(list(row['markers']), [] if mode == 'buffered-timeout' else ['entry', 'end'])
                self.assertLessEqual(row['issue_ns'], row['spawn_ns'])
                self.assertNotIn('private', json.dumps(row))

    def test_control_frame_is_bounded_and_visibility_refuses_host_guard(self):
        from live_boundary import boundary, decode, failure_diagnostic

        frame = b'{"sizes":[2,-1,3,0]}\n{}abc'
        self.assertEqual(decode(frame), ({'sizes': [2, -1, 3, 0]}, {
            'observer.json': b'{}', 'diagnostics': b'abc', 'syscalls': b'',
        }))
        for invalid in (frame[:-1], frame+b'extra', b'{"sizes":[4097,0,0,0]}\n'):
            with self.assertRaises(ValueError):
                decode(invalid)
        with tempfile.TemporaryDirectory() as d:
            out = Path(d)
            before = dict(nonce=NONCE, boot_id='boot', call_id='call', host_ns=10)
            (out/'freight-trace-before-4.json').write_text(json.dumps(before))
            pilot = Mock()
            pilot.a.output, pilot.a.step = out, 4
            dispatch = dict(source_call_id='call', monotonic_ns=11, sequence=1, step_id=4)
            reply = dispatch | dict(monotonic_ns=12, exit_code=17)
            for status, extended in (('observer_active', True), ('observer_unverified', False)):
                row = dict(nonce=NONCE, boot_id='boot', status=status, observer_drained=False, residue_removed=False)
                with patch('live_boundary.export', return_value=(row, {}, 1)):
                    with self.assertRaisesRegex(ValueError, 'drain'), failure_diagnostic() as diagnostic:
                        boundary(pilot, None, dispatch, reply, diagnostic_exports=extended)
                    expected = dict(failed_check='trace-binding', exporter_exit=None)
                    if extended:
                        expected['export_phase'] = 'nonce-collection'
                    self.assertEqual(diagnostic, expected)
                self.assertFalse((out/'freight-trace-boundary-4.json').exists())
            self.assertEqual([event.args[0] for event in pilot.event.call_args_list],
                             ['freight_trace_refused', 'freight_trace_refused'])
            pilot.a.step = 5
            with self.assertRaises(FileNotFoundError), failure_diagnostic() as diagnostic:
                boundary(pilot, None, dispatch, reply)
            self.assertEqual(diagnostic, dict(failed_check='trace-receipt-read', exporter_exit=None))

    def test_native_fixture_rejects_mixed_cli_diagnostics(self):
        from live_native_fixture import fixture_reply

        command = ['unchanged']
        for status, stdout, stderr in ((17, b'original', b'CLI: diagnostic'),
                                        (17, b'original\n', b'diagnostic'), (1, b'original', b'diagnostic')):
            with patch('live_native_fixture.subprocess.run', return_value=subprocess.CompletedProcess(
                command, status, stdout, stderr,
            )):
                with self.assertRaisesRegex(ValueError, 'unavailable'):
                    fixture_reply(command, {})
        with patch('live_native_fixture.subprocess.run', return_value=subprocess.CompletedProcess(
            command, 17, b'original', b'diagnostic',
        )):
            reply = fixture_reply(command, {})
        self.assertEqual(reply['exit_code'], 17)
        self.assertEqual(set(reply), {'exit_code', 'stdout_sha256', 'stderr_sha256'})

    def test_stale_envelope_is_unknown_but_never_authorizes_release(self):
        from live_boundary import assess, decode

        binding = dict(nonce=NONCE, boot_id='c8c72add-b37a-4d42-ae14-0f215d2a6948')
        current = binding | dict(status='trace_received', observer_drained=True, effects={}, gaps=[],
                                 residue_removed=True)
        for rejected in (current | {'nonce': 'b'*64}, current | {'boot_id': 'wrong'}):
            self.assertEqual(assess(binding, rejected)['status'], 'trace_unknown')
            self.assertFalse(assess(binding, rejected)['reuse_authorized'])
        self.assertTrue(assess(binding, current, scoped=True)['candidate'])
        self.assertFalse(assess(binding, current, scoped=True, carried=True)['candidate'])
        self.assertFalse(assess(binding, current)['candidate'])
        self.assertFalse(assess(binding, current | {'effects': {'pipe-consumption': 1}}, scoped=True)['candidate'])
        for invalid in (b'{"nonce":"one","nonce":"two"}\n', b'{}\n{}\n', b'{}', b' '*16384+b'\n'):
            with self.assertRaises(ValueError):
                decode(invalid)

    def test_signal_receipt_is_not_a_clean_trace(self):
        from live_boundary import classify_frame

        boot_id = Path('/proc/sys/kernel/random/boot_id').read_text().strip()
        row = dict(nonce=NONCE, boot_id=boot_id, status='trace_exported')
        files = {
            'terminal.json': json.dumps(dict(
                binding=NONCE, supervisor_pid=88, supervisor_ticks=12, supervisor_exit=-1, supervisor_signal=9,
            )).encode(),
            'observer.json': json.dumps(dict(
                binding=NONCE, boot_id=boot_id,
                tracer_pid=55, verified_tracer_pid=55, tracer_ticks=10,
            )).encode(),
        }
        classify_frame(row, files, 17)
        self.assertIn('unverified-terminal-observer', row['gaps'])
        self.assertNotIn('terminal', row)

    def test_launcher_retains_real_supervisor_status_and_original_reply(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            launcher = root/'guest-trace'
            subprocess.run(['cc', '-std=c11', '-O2', '-Wall', '-Wextra', '-Werror',
                            HERE/'guest-trace.c', '-o', launcher], check=True)
            (root/'calls').mkdir()
            (root/'activity').touch(mode=0o600)
            result = subprocess.run([launcher, '--live', root, NONCE, '/bin/sh', '-c',
                                     'printf original; printf error >&2; exit 17'],
                                    capture_output=True, timeout=3)
            self.assertEqual((result.returncode, result.stdout, result.stderr), (17, b'original', b'error'))
            seal = root/'calls'/NONCE/'terminal.json'
            deadline = time.monotonic()+2
            while not seal.exists() and time.monotonic() < deadline:
                time.sleep(.01)
            row = json.loads(seal.read_bytes())
            self.assertEqual(row['binding'], NONCE)
            self.assertEqual(row['supervisor_exit'], 0)
            self.assertGreater(row['supervisor_pid'], 0)
            self.assertGreater(row['supervisor_ticks'], 0)
            self.assertNotEqual(row['supervisor_pid'], os.getpid())

    @unittest.skipUnless(shutil.which('strace'), 'requires local strace')
    def test_real_trace_frame_uses_shared_parser_without_exposing_raw_trace(self):
        from live_boundary import FILES, classify_frame, decode

        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            launcher = root/'guest-trace'
            subprocess.run(['cc', '-std=c11', '-O2', '-Wall', '-Wextra', '-Werror',
                            HERE/'guest-trace.c', '-o', launcher], check=True)
            shutil.copyfile(shutil.which('strace'), root/'strace')
            (root/'strace').chmod(0o700)
            (root/'calls').mkdir()
            (root/'activity').touch(mode=0o600)
            secret = 'raw_path_canary'
            result = subprocess.run([launcher, '--live', root, NONCE, '/bin/sh', '-c',
                                     f'printf canary; stat /{secret} 2>/dev/null; exit 17'],
                                    capture_output=True, timeout=3)
            self.assertEqual((result.returncode, result.stdout, result.stderr), (17, b'canary', b''))
            deadline = time.monotonic()+2
            call = root/'calls'/NONCE
            while not (call/'terminal.json').exists() and time.monotonic() < deadline:
                time.sleep(.01)
            blobs = [(call/name).read_bytes() for name in FILES]
            boot = Path('/proc/sys/kernel/random/boot_id').read_text().strip()
            header = dict(nonce=NONCE, boot_id=boot, status='trace_exported', sizes=list(map(len, blobs)))
            row, files = decode(json.dumps(header).encode()+b'\n'+b''.join(blobs))
            del row['sizes']
            classify_frame(row, files, 17)
            self.assertIn(row['status'], ('trace_received', 'trace_unknown'))
            self.assertGreater(row['coverage']['trace_bytes'], 0)
            self.assertEqual(row['coverage']['exit_comparison'], 'match')
            self.assertNotIn(secret, json.dumps(row))

    @unittest.skipUnless(shutil.which('strace'), 'requires local strace')
    def test_tool_runs_only_after_verified_attach_and_retains_descendant_effects(self):
        from live_boundary import FILES, TOOL_RULE, assess, classify_frame

        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            launcher = root/'guest-trace'
            subprocess.run(['cc', '-std=c11', '-O2', '-Wall', '-Wextra', '-Werror',
                            HERE/'guest-trace.c', '-o', launcher], check=True)
            (root/'calls').mkdir()
            (root/'activity').touch(mode=0o600)
            target = root/'tool-canary'
            argv = [launcher, '--live-tool', root, NONCE, '/bin/sh', '-c',
                    '(/bin/sh -c \'printf data >"$1"\' sh "$1") & wait; printf original; exit 17',
                    'sh', target]
            failed = subprocess.run(argv, capture_output=True, timeout=3)
            self.assertEqual((failed.returncode, failed.stdout, failed.stderr), (125, b'', b''))
            self.assertFalse(target.exists())

            shutil.copyfile(shutil.which('strace'), root/'strace')
            (root/'strace').chmod(0o700)
            argv[3] = 'b'*64
            result = subprocess.run(argv, capture_output=True, timeout=3)
            self.assertEqual((result.returncode, result.stdout, result.stderr), (17, b'original', b''))
            self.assertEqual(target.read_bytes(), b'data')
            deadline = time.monotonic()+2
            call = root/'calls'/argv[3]
            while not (call/'terminal.json').exists() and time.monotonic() < deadline:
                time.sleep(.01)
            files = {name: (call/name).read_bytes() for name in FILES}
            boot = Path('/proc/sys/kernel/random/boot_id').read_text().strip()
            # This local seam checks classification, not independent guest drain.
            row = dict(nonce=argv[3], boot_id=boot, status='trace_exported',
                       observer_drained=True, residue_removed=True)
            classify_frame(row, files, result.returncode, optimistic=True, rule=TOOL_RULE)
            self.assertGreater(row['coverage']['descendants'], 0)
            self.assertEqual(row['coverage']['exit_comparison'], 'match')
            decision = assess({}, row, optimistic=True, rule=TOOL_RULE)
            self.assertFalse(decision['candidate'])
            self.assertIn('unverified-tool-start', decision['gaps'])
            self.assertTrue(decision['concrete_effects']['file-data-change'])
            self.assertNotIn('tool-canary', json.dumps(decision))

            nonce = 'c'*64
            result = subprocess.run([launcher, '--live-tool', root, nonce, '/bin/true'],
                                    capture_output=True, timeout=3)
            self.assertEqual((result.returncode, result.stdout, result.stderr), (0, b'', b''))
            deadline = time.monotonic()+2
            call = root/'calls'/nonce
            while not (call/'terminal.json').exists() and time.monotonic() < deadline:
                time.sleep(.01)
            files = {name: (call/name).read_bytes() for name in FILES}
            row = dict(nonce=nonce, boot_id=boot, status='trace_exported',
                       observer_drained=True, residue_removed=True)
            classify_frame(row, files, 0, optimistic=True, rule=TOOL_RULE)
            decision = assess({}, row, optimistic=True, rule=TOOL_RULE)
            self.assertFalse(decision['candidate'])
            self.assertIn('unverified-tool-start', decision['gaps'])
            self.assertFalse(decision['reuse_authorized'])


class DirectTraceTest(unittest.TestCase):
    BOOT = 'c8c72add-b37a-4d42-ae14-0f215d2a6948'
    IDENTITY = dict(sandbox_id='vm', parent_snapshot_id='parent', boot_id=BOOT, generation=2, vmm_pid=88, vmm_ticks=12)
    HEAD = '10 1730000000.000000 execve("/bin/bash", ["...", "...", "..."], 0x7ffc0000 /* 3 vars */) = 0\n'
    CLEAN = HEAD + ('10 1730000000.000001 write(1<pipe:[1]>, "...", 5) = 5\n'
                    '10 1730000000.000002 +++ exited with 0 +++\n')
    VETO = HEAD + ('10 1730000000.000001 open("/tmp/x", O_WRONLY|O_CREAT|O_TRUNC, 0666) = 3</tmp/x>\n'
                   '10 1730000000.000002 +++ exited with 0 +++\n')

    def direct(self, syscalls, verifier_exit, *, call_id='call_x', exit_code=0):
        """Run direct_before and direct_boundary against a mocked guest.

        Return the verdict, the exported row, the guest command list and the exported syscalls bytes.
        """
        from live_boundary import DIRECT_CALL, DIRECT_PYTHON, DIRECT_VERIFIER, direct_before, direct_boundary

        with tempfile.TemporaryDirectory() as directory, \
                patch('live_boundary.direct_identity', return_value=self.IDENTITY), \
                patch('live_boundary.guest_exec') as guest:
            root = Path(directory)
            a = Mock(output=root, step=5, sandbox='vm', snapshot='parent', trace_call_id=call_id,
                     trace_argv_sha256='b'*64, trace_tool='/bin/bash')
            pilot = Mock(a=a, work={'generation': 2})
            raw = syscalls.encode()
            receipt = {'tracer': [9, 1], 'root': [10, 2], 'exit': 0, 'drained': True,
                       'files': {'syscalls': {'bytes': len(raw), 'sha256': hashlib.sha256(raw).hexdigest()}}}

            def in_guest(_pilot, *argv):
                if argv[:2] == (DIRECT_PYTHON, '-B'):
                    # The proof must name this call directory, nonce and sequence.
                    self.assertEqual(argv[2:7], (DIRECT_VERIFIER, DIRECT_CALL.format(sequence=1, nonce=nonce),
                                                 nonce, 1, 2))
                    failed = verifier_exit != 0
                    return subprocess.CompletedProcess(argv, verifier_exit, b'' if failed else json.dumps(receipt).encode(),
                                                       b'Malformed syscall delimiter' if failed else b'')
                return subprocess.CompletedProcess(argv, 0, (self.BOOT+'\n' if argv[1].endswith('boot_id') else syscalls).encode(), b'')
            guest.side_effect = in_guest
            nonce = direct_before(pilot, None)['nonce']
            moment = time.monotonic_ns()+10**9
            dispatch = dict(source_call_id='call_x', sequence=1, step_id=5, monotonic_ns=moment)
            reply = dict(source_call_id='call_x', sequence=1, step_id=5, monotonic_ns=moment, exit_code=exit_code)
            if call_id != 'call_x':
                with self.assertRaises(ValueError):
                    direct_boundary(pilot, None, dispatch, reply)
                return None, None, [], None
            verdict = direct_boundary(pilot, None, dispatch, reply)
            exported = root/f'freight-direct-1-{nonce}.syscalls'
            row = json.loads((root/f'freight-direct-1-{nonce}.json').read_bytes())
            return (verdict, row, [c.args[1:] for c in guest.call_args_list],
                    exported.read_bytes() if exported.exists() else None)

    def test_direct_verdict_needs_the_call_receipt_and_keeps_every_veto(self):
        from live_boundary import DIRECT_PROFILE, TOOL_RULE

        refused, _, _, _ = self.direct(self.CLEAN, 1)
        self.assertIs(refused['candidate'], False)
        # The tracer exited with the normal reply, so the stock transition continues after a refusal.
        self.assertEqual((refused['candidate_reason'], refused['verifier_exit'], refused['observer_drained']),
                         ('unqualified_observation', 1, True))
        self.assertIn('unverified-tool-start', refused['gaps'])
        running, _, calls, _ = self.direct(self.CLEAN, 0, exit_code=-1)
        self.assertEqual((running['candidate'], running['observer_drained'], calls), (False, False, []))
        self.assertIn('unverified-tool-start', running['gaps'])
        candidate, row, _, _ = self.direct(self.CLEAN, 0)
        self.assertEqual((candidate['candidate'], candidate['candidate_reason'], candidate['rule'], candidate['profile'],
                          candidate['effects'], candidate['observer_drained']),
                         (True, 'no_concrete_effect_observed', TOOL_RULE, DIRECT_PROFILE, {'pipe-write': 1}, True))
        self.assertNotIn('unverified-tool-start', candidate['gaps'])
        self.assertEqual((row['candidate'], row['syscalls_export']['verifier_bound']), (True, True))
        self.assertIsNone(self.direct(self.CLEAN, 0, call_id='call_stale')[0])
        blocked, _, _, _ = self.direct(self.VETO, 0)
        self.assertEqual((blocked['candidate'], blocked['candidate_reason'], blocked['concrete_effects']),
                         (False, 'concrete_effect', {'file-truncate-or-create': 1}))

    def test_direct_export_precedes_the_verifier_and_keeps_a_refused_trace(self):
        from live_boundary import DIRECT_CALL, DIRECT_PYTHON

        verdict, row, calls, exported = self.direct(self.CLEAN, 1)
        call_dir = DIRECT_CALL.format(sequence=1, nonce=verdict['nonce'])
        self.assertEqual(exported, self.CLEAN.encode())
        self.assertEqual((calls[0], calls[1][:2]), (('cat', call_dir+'/syscalls'), (DIRECT_PYTHON, '-B')))
        self.assertEqual((row['status'], row['candidate'], row['verifier_exit'], row['verifier_error']),
                         ('trace_unknown', False, 1, 'Malformed syscall delimiter'))
        self.assertEqual(row['syscalls_export'], {'bytes': len(exported), 'verifier_bound': False,
                                                  'sha256': hashlib.sha256(exported).hexdigest()})

    def test_unknown_mmap_flag_bits_parse_numerically(self):
        from classify import parse_trace

        def verdict(row):
            possible = Counter()
            gaps, _, coverage = parse_trace(self.HEAD + '10 1730000000.000001 ' + row + '\n'
                                            '10 1730000000.000002 +++ exited with 0 +++\n', 10, 0,
                                            possible_writes=possible, tool_only=True, tool_start_verified=True)
            return sorted(gaps), dict(possible), coverage.get('unknown_mmap_flags', False)

        self.assertEqual(verdict('mmap(NULL, 4096, PROT_READ|PROT_WRITE, 0x8 /* MAP_??? */|MAP_ANONYMOUS, -1, 0) = 0x7fa8f5e8c000'),
                         ([], {}, True))
        self.assertEqual(verdict('mmap(NULL, 4096, PROT_READ|PROT_WRITE, MAP_PRIVATE|MAP_ANONYMOUS|0x100000 /* MAP_??? */, -1, 0) = 0x7f0000000000'),
                         ([], {}, True))
        self.assertEqual(verdict('mmap(NULL, 4096, PROT_READ|PROT_WRITE, MAP_SHARED|MAP_ANONYMOUS, -1, 0) = 0x7f0000000000'),
                         ([], {'writable-shared-mapping': 1}, False))
        self.assertEqual(verdict('mmap(NULL, 4096, PROT_READ|PROT_WRITE, 0x1 /* MAP_??? */|MAP_ANONYMOUS, -1, 0) = 0x7f0000000000'),
                         ([], {'writable-shared-mapping': 1}, True))
        self.assertEqual(verdict('mmap(NULL, 4096, PROT_READ|PROT_WRITE, MAP_SHARED_VALIDATE|MAP_ANONYMOUS|0x8 /* MAP_??? */, -1, 0) = 0x7f0000000000'),
                         ([], {'writable-shared-mapping': 1}, True))
        self.assertEqual(verdict('mmap(NULL, 4096, PROT_READ|PROT_WRITE, MAP_SHARED|MAP_ANONYMOUS, -1, 0) = -1 ENOMEM (Cannot allocate memory)'),
                         ([], {}, False))
        self.assertEqual(verdict('mmap(NULL, 4096, PROT_READ|PROT_WRITE, MAP_SHARED|MAP_ANONYMOUS|MAP_FROBNICATE, -1, 0) = 0x7f0000000000'),
                         (['unsupported-trace-record'], {}, False))
        self.assertEqual(verdict('mmap(NULL, 4096, PROT_READ|PROT_WRITE, 0x8 /* MAP_??? */|MAP_ANONYMOUS, -1) = 0x7f0000000000'),
                         (['unsupported-trace-record'], {}, False))

    def test_real_arrow_rows_parse_without_an_unavailable_result(self):
        from classify import parse_trace

        rows = ('10 1730000000.000001 clone3({flags=CLONE_VM|CLONE_FS|CLONE_FILES|CLONE_SIGHAND|CLONE_THREAD|CLONE_SYSVSEM|'
                'CLONE_SETTLS|CLONE_PARENT_SETTID|CLONE_CHILD_CLEARTID, child_tid=0x7f98f5608990, parent_tid=0x7f98f5608990,'
                ' exit_signal=0, stack=0x7f98f4e08000, stack_size=0x7fff40, tls=0x7f98f56086c0} => {parent_tid=[11]}, 88) = 11\n'
                '10 1730000000.000002 getsockname(3<TCP:[19283123]>, <unfinished ...>\n'
                '11 1730000000.000003 +++ exited with 0 +++\n'
                '10 1730000000.000004 <... getsockname resumed>{sa_family=AF_INET, sin_port=htons(42221), '
                'sin_addr=inet_addr("127.0.0.1")}, [128 => 16]) = 0\n'
                '10 1730000000.000005 +++ exited with 0 +++\n')
        gaps, _, coverage = parse_trace(self.HEAD + rows, 10, 0, tool_only=True, tool_start_verified=True)
        self.assertNotIn('unavailable-syscall-result', gaps)
        self.assertEqual((coverage['descendants'], coverage['exit_comparison']), (1, 'match'))


if __name__ == '__main__':
    unittest.main()
