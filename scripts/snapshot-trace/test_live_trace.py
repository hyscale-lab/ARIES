"""Local controls for the decision-time guest export."""
import fcntl
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import time
import unittest

from live_export import inspect

HERE = Path(__file__).resolve().parent
NONCE = 'a'*64


class LiveExportTest(unittest.TestCase):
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

    def test_terminal_receipt_does_not_override_live_witness(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root/'calls').mkdir()
            (root/'activity').touch()
            call = root/'calls'/NONCE
            call.mkdir()
            (call/'terminal.json').write_text('{}')
            with (root/'activity').open('rb') as lock:
                fcntl.flock(lock, fcntl.LOCK_SH)
                self.assertEqual(inspect(root, NONCE, 17)['status'], 'observer_active')
            self.assertEqual(inspect(root, NONCE, 17)['status'], 'trace_unknown')
            self.assertEqual(inspect(root, 'b'*64, 17)['status'], 'trace_missing')

    def test_signal_receipt_is_not_a_clean_trace(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root/'calls').mkdir()
            (root/'activity').touch()
            call = root/'calls'/NONCE
            call.mkdir()
            (call/'terminal.json').write_text(json.dumps(dict(
                binding=NONCE, supervisor_pid=88, supervisor_ticks=12, supervisor_exit=-1, supervisor_signal=9,
            )))
            (call/'observer.json').write_text(json.dumps(dict(
                binding=NONCE, boot_id=Path('/proc/sys/kernel/random/boot_id').read_text().strip(),
                tracer_pid=55, verified_tracer_pid=55, tracer_ticks=10,
            )))
            row = inspect(root, NONCE, 17)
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
    def test_observed_tool_export_never_returns_raw_trace(self):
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
            while True:
                row = inspect(root, NONCE, 17, cleanup=True)
                if row['status'] != 'observer_active' or time.monotonic() >= deadline:
                    break
                time.sleep(.01)
            self.assertIn(row['status'], ('trace_received', 'trace_unknown'))
            self.assertGreater(row['coverage']['trace_bytes'], 0)
            self.assertEqual(row['coverage']['exit_comparison'], 'match')
            self.assertTrue(row['observer_drained'])
            self.assertTrue(row['residue_removed'])
            self.assertNotIn(secret, json.dumps(row))


if __name__ == '__main__':
    unittest.main()
