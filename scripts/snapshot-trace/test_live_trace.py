"""Local controls for the decision-time guest export."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import time
import unittest
from unittest.mock import Mock, patch

HERE = Path(__file__).resolve().parent
NONCE = 'a'*64


class LiveExportTest(unittest.TestCase):
    def test_control_frame_is_bounded_and_visibility_refuses_host_guard(self):
        from live_boundary import boundary, decode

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
            for status in ('observer_active', 'observer_unverified'):
                row = dict(nonce=NONCE, boot_id='boot', status=status, observer_drained=False, residue_removed=False)
                with patch('live_boundary.export', return_value=(row, {}, 1)):
                    with self.assertRaisesRegex(ValueError, 'drain'):
                        boundary(pilot, None, dispatch, reply)
                self.assertFalse((out/'freight-trace-boundary-4.json').exists())
            self.assertEqual([event.args[0] for event in pilot.event.call_args_list],
                             ['freight_trace_refused', 'freight_trace_refused'])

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


if __name__ == '__main__':
    unittest.main()
