import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
from textwrap import dedent
import time
import unittest


HERE = Path(__file__).resolve().parent


def classify(work, *groups, passive=None):
    rows = [{"event": "shadow_trace_configuration", "binding": "a" * 64,
             "generation": "S0", "sandbox_id": "guest", "calls": len(groups)}]
    for seq, (lines, reply) in enumerate(groups, 1):
        rows.extend([
            {"event": "tool_dispatch", "sequence": seq, "step_id": 2 * seq, "monotonic_ns": 10 * seq},
            {"event": "tool_reply", "sequence": seq, "step_id": 2 * seq, "monotonic_ns": 10 * seq + 7,
             "exit_code": reply},
        ])
        if lines is None:
            continue
        trace = work / str(seq)
        trace.mkdir()
        raw = "".join(f"{pid} 123.000001 {event}\n" for pid, event in lines)
        (trace / "syscalls").write_text(raw)
        (trace / "diagnostics").write_text("strace: Process 10 attached\n")
        (trace / "observer.json").write_text(json.dumps({
            "binding": "a" * 64 + f":{seq}", "root_pid": 10, "armed": True, "expired": False,
            "exit": 0, "signal": 0, "begin_ms": 10, "armed_ms": 20, "end_ms": 30,
            "armed_unix_ns": 123000000000, "cpu_us": 40,
            "max_rss_kib": 50, "supervisor_cpu_us": 60, "supervisor_max_rss_kib": 70,
            "file_limit_bytes": 8 * 1024 * 1024,
        }))
    if passive is not None:
        rows.extend({"event": "passive_process_completion", "sequence": seq, **fields}
                    for seq, fields in passive.items())
    return receipts(work, rows)


def receipts(work, rows):
    events = work / "events.jsonl"
    events.write_text("".join(json.dumps(row) + "\n" for row in rows))
    result = subprocess.check_output(
        [sys.executable, HERE / "classify.py", events, work, "guest", "S0", "a" * 64],
        text=True,
    )
    return [json.loads(line) for line in result.splitlines()]


EXEC = (10, 'execve("/bin/bash", [""...], 0x1 /* 10 vars */) = 0')
EXIT = (10, "+++ exited with 0 +++")


class ShadowReceipt(unittest.TestCase):
    def test_later_clean_trace_does_not_clear_missing_evidence(self):
        with tempfile.TemporaryDirectory(dir=HERE) as tmp:
            first, second = classify(Path(tmp), (None, 0), ([EXEC, EXIT], 0))
        self.assertEqual(first["first_unresolved"], {"sequence": 1, "reason": "missing-trace"})
        self.assertEqual(second["first_unresolved"], first["first_unresolved"])
        self.assertEqual(second["scope"], "runc-and-descendants")
        self.assertIn("event-feed-outside-lineage", second["coverage_gaps"])
        self.assertFalse(second["candidate"])
        self.assertFalse(second["reuse_authorized"])

    def test_records_observed_effects_even_when_a_descendant_is_unresolved(self):
        trace = [
            EXEC,
            (10, "clone(child_stack=NULL, flags=SIGCHLD) = 11"),
            (11, 'read(9<pipe:[17]>, ""..., 1) = 1'),
            (11, 'read(9<pipe:[17]>, "", 1) = 0'),
            (11, 'openat(AT_FDCWD, "/fixture/in", O_RDONLY) = 8</fixture/in>'),
            (11, 'read(8</fixture/in>, ""..., 1) = 1'),
            (11, 'write(7</fixture/out>, ""..., 4) = 4'),
            (11, "mmap(NULL, 4096, PROT_WRITE, MAP_SHARED, 7</fixture/out>, 0) = 0x7abc"),
            (11, 'inotify_add_watch(6<anon_inode:inotify>, "/fixture/in", IN_ACCESS) = 1'),
            (11, 'sendto(5<TCP:[127.0.0.1:50001->127.0.0.1:8080]>, ""..., 2, 0, NULL, 0) = 2'),
            (11, "io_uring_enter(4, 0, 0, 0, NULL, 0) = 0"),
            (11, "clock_nanosleep(CLOCK_MONOTONIC, 0,  <unfinished ...>"),
            EXIT,
        ]
        with tempfile.TemporaryDirectory(dir=HERE) as tmp:
            [row] = classify(Path(tmp), (trace, 0))
        self.assertEqual(row["call_effect"], "possible-effect")
        self.assertEqual(row["coverage"]["descendants"], 1)
        self.assertIn("missing-descendant-exit", row["coverage_gaps"])
        self.assertIn("unfinished-syscall", row["coverage_gaps"])
        self.assertNotIn("unavailable-syscall-result", row["coverage_gaps"])
        self.assertEqual(row["possible_effects"], {
            "pipe-consumption": 1, "open-observer-unresolved": 1,
            "path-read-observer-unresolved": 1, "path-write": 1, "writable-shared-mapping": 1,
            "notification-observer": 1, "ipc": 1, "asynchronous-io": 1,
        })

    def test_keeps_running_first_reply_distinct_from_passive_completion(self):
        with tempfile.TemporaryDirectory(dir=HERE) as tmp:
            running, subsequent, later = classify(
                Path(tmp), ([EXEC, EXIT], -1), ([EXEC, EXIT], 0), ([EXEC, EXIT], 0),
                passive={1: {"monotonic_ns": 28, "status_basis": "guest_stream_returned", "exit_code": 0}},
            )
        self.assertEqual(running["first_reply"], {"host_ns": 17, "exit_code": -1})
        self.assertEqual(running["passive_completion"], {
            "host_ns": 28, "exit_code": 0, "status": "guest_stream_returned", "after_first_reply_ns": 11,
        })
        self.assertIn("running-at-first-reply", running["coverage_gaps"])
        self.assertNotIn("missing-or-mismatched-root-exit", running["coverage_gaps"])
        self.assertEqual(subsequent["pending_at_dispatch"], [1])
        self.assertEqual(subsequent["pending_at_first_reply"], [1])
        self.assertEqual(later["pending_at_dispatch"], [])
        self.assertEqual(later["first_unresolved"], running["first_unresolved"])


STRACE = os.environ.get("STRACE_FIXTURE") or shutil.which("strace")


@unittest.skipUnless(sys.platform == "linux" and STRACE, "requires Linux strace")
class GuestTrace(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory(dir=HERE)
        self.addCleanup(tmp.cleanup)
        self.work = Path(tmp.name)
        self.launcher = self.work / "guest-trace"
        subprocess.run(
            ["cc", "-std=c11", "-O2", "-Wall", "-Wextra", "-Werror",
             str(HERE / "guest-trace.c"), "-o", self.launcher],
            check=True,
        )

    def observer(self, trace):
        for _ in range(100):
            if (trace / "observer.json").exists():
                break
            time.sleep(0.02)
        return json.loads((trace / "observer.json").read_text())

    def test_file_read_can_notify_an_independent_observer(self):
        import ctypes

        item = self.work / "input"
        item.write_bytes(b"AB")
        libc = ctypes.CDLL(None, use_errno=True)
        fd = libc.inotify_init1(os.O_NONBLOCK | os.O_CLOEXEC)
        self.assertGreaterEqual(fd, 0)
        self.addCleanup(os.close, fd)
        self.assertGreaterEqual(libc.inotify_add_watch(fd, os.fsencode(item), 1), 0)  # IN_ACCESS
        binding = "a" * 64
        command = [self.launcher, STRACE, self.work / "1", binding + ":1", "/bin/cat", item]
        result = subprocess.run(command, capture_output=True, timeout=4)
        self.assertEqual((result.returncode, result.stdout, result.stderr), (0, b"AB", b""))
        self.assertTrue(os.read(fd, 4096))
        self.observer(self.work / "1")
        [row] = self.one_receipt(binding)
        self.assertGreater(row["possible_effects"]["path-read-observer-unresolved"], 0)
        self.assertIn("independent-writers-and-observers-unverified", row["coverage_gaps"])
        self.assertNotIn("observer-diagnostics", row["coverage_gaps"])
        self.assertNotIn("missing-or-mismatched-root-exit", row["coverage_gaps"])
        self.assertFalse(row["candidate"])

    def one_receipt(self, binding):
        return receipts(self.work, [
            {"event": "shadow_trace_configuration", "binding": binding,
             "generation": "S0", "sandbox_id": "guest", "calls": 1},
            {"event": "tool_dispatch", "sequence": 1, "step_id": 2, "monotonic_ns": 10},
            {"event": "tool_reply", "sequence": 1, "step_id": 2, "monotonic_ns": 17, "exit_code": 0},
        ])

    def test_preserves_command_and_does_not_hold_reply_for_descendant(self):
        work = self.work
        trace = work / "trace"
        script = r"""
            import os, signal, sys, time
            assert sys.argv[1:] == ['two words', 'a\nb', '']
            assert os.environ['E2_TEST'] == 'unchanged'
            assert os.getcwd() == sys.argv[0]
            ready, write_ready = os.pipe()
            if os.fork() == 0:
                os.close(ready)
                fd = os.open('/dev/null', os.O_RDWR)
                for stream in (0, 1, 2):
                    os.dup2(fd, stream)
                signal.alarm(10)
                os.write(write_ready, b'1')
                while not os.path.exists(sys.argv[0] + '/release-' + os.environ['ARM']):
                    time.sleep(0.01)
                os._exit(0)
            os.close(write_ready)
            assert os.read(ready, 1) == b'1'
            os.write(1, b'out\x00\n')
            os.write(2, b'err\xff\n')
            sys.exit(23)
        """
        # The child must exit after its parent's reply in both arms.
        prefix = "import sys; sys.argv[0] = sys.argv.pop(1);\n"
        command = [sys.executable, "-c", prefix + dedent(script), work, "two words", "a\nb", ""]
        env = dict(os.environ, E2_TEST="unchanged")
        stock = subprocess.run(command, cwd=work, env=dict(env, ARM="off"), capture_output=True, timeout=4)
        (work / "release-off").touch()
        try:
            traced = subprocess.run(
                [self.launcher, STRACE, trace, "abc:1", *command],
                cwd=work, env=dict(env, ARM="on"), capture_output=True, timeout=4,
            )
            self.assertEqual((stock.returncode, stock.stdout, stock.stderr), (23, b"out\x00\n", b"err\xff\n"))
            self.assertEqual((traced.returncode, traced.stdout, traced.stderr),
                             (stock.returncode, stock.stdout, stock.stderr))
            self.assertFalse((trace / "observer.json").exists())
        finally:
            (work / "release-on").touch()
        observer = self.observer(trace)
        self.assertEqual(observer["binding"], "abc:1")
        self.assertTrue(observer["armed"])
        self.assertEqual(observer["exit"], 0)
        raw = (trace / "syscalls").read_text()
        self.assertIn("execve(", raw)
        self.assertIn("+++ exited with 23 +++", raw)
        self.assertIn("+++ exited with 0 +++", raw)

    def test_syscall_limit_reports_loss_without_stopping_command(self):
        trace = self.work / "1"
        binding = "a" * 64
        result = subprocess.run(
            [self.launcher, STRACE, trace, binding + ":1", sys.executable, "-c",
             "import os; [os.getuid() for _ in range(51000)]; print('end')"],
            capture_output=True, timeout=10,
        )
        self.assertEqual((result.returncode, result.stdout, result.stderr), (0, b"end\n", b""))
        observer = self.observer(trace)
        self.assertTrue(observer["armed"])
        [row] = self.one_receipt(binding)
        self.assertIn("missing-or-mismatched-root-exit", row["coverage_gaps"])
        self.assertIsNotNone(row["coverage"]["initial_exec_unix"])
        self.assertGreater(row["coverage"]["trace_bytes"], 0)
        self.assertFalse(row["candidate"])


if __name__ == "__main__":
    unittest.main()
