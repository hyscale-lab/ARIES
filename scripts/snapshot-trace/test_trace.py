import errno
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


def classify(work, *groups, passive=None, ids=True, identity=None, boot_id=None, observer_fields=None,
             diagnostic_pid=10):
    rows = [{"event": "shadow_trace_configuration", "binding": "a" * 64,
             "generation": "S0", "sandbox_id": "guest", "calls": len(groups)}]
    for seq, (lines, reply) in enumerate(groups, 1):
        rows.extend([
            {"event": "tool_dispatch", "sequence": seq, "step_id": 2 * seq, "monotonic_ns": 10 * seq},
            {"event": "tool_reply", "sequence": seq, "step_id": 2 * seq, "monotonic_ns": 10 * seq + 7,
             "exit_code": reply},
        ])
        if ids:
            for row in rows[-2:]:
                row["source_call_id"] = f"fixture-{seq}"
        if lines is None:
            continue
        trace = work / str(seq)
        trace.mkdir()
        raw = "".join(f"{pid} {stamp[0] if stamp else '123.000001'} {event}\n"
                      for pid, event, *stamp in lines)
        (trace / "syscalls").write_text(raw)
        (trace / "diagnostics").write_text(f"strace: Process {diagnostic_pid} attached\n")
        (trace / "observer.json").write_text(json.dumps({
            "collector_profile": "e2.1-strace-6.8-v3",
            "binding": "a" * 64 + f":{seq}", "root_pid": 10, "armed": True, "expired": False,
            "ptracer_errno": 0, "attach_outcome": "attached", "verified_tracer_pid": 9,
            "boot_id": boot_id,
            "exit": 0, "signal": 0, "begin_ms": 10, "armed_ms": 20, "end_ms": 30,
            "armed_unix_ns": 123000000000, "cpu_us": 40,
            "max_rss_kib": 50, "supervisor_cpu_us": 60, "supervisor_max_rss_kib": 70,
            "file_limit_bytes": 8 * 1024 * 1024,
            **(observer_fields or {}),
        }))
    if passive is not None:
        rows.extend({"event": "passive_process_completion", "sequence": seq,
                     **({"source_call_id": f"fixture-{seq}"} if ids else {}), **fields}
                    for seq, fields in passive.items())
    return receipts(work, rows, identity=identity)


def receipts(work, rows, *, identity=None):
    for row in rows:
        if row["event"] == "shadow_trace_configuration":
            row["attempt_kind"] = "fixture"
    events = work / "events.jsonl"
    events.write_text("".join(json.dumps(row) + "\n" for row in rows))
    extra = []
    if identity is not None:
        evidence = work / "identity.json"
        evidence.write_text(json.dumps(identity))
        extra = ["--identity-evidence", evidence]
    result = subprocess.check_output(
        [sys.executable, HERE / "classify.py", events, work, "guest", "S0", "a" * 64, "--fixture", *extra],
        text=True,
    )
    return [json.loads(line) for line in result.splitlines()]


EXEC = (10, 'execve("/bin/bash", [""...], 0x1 /* 10 vars */) = 0')
EXIT = (10, "+++ exited with 0 +++")


class ShadowReceipt(unittest.TestCase):
    def test_freight_rejects_fixture_and_wrong_trial_or_call_count(self):
        binding = "a" * 64
        config = {"event": "shadow_trace_configuration", "binding": binding,
                  "generation": "S0", "sandbox_id": "guest", "attempt_kind": "freight"}
        trial = "fa1d8385-d7d0-4701-b73e-024703e6b34a"
        replay = {
            "event": "replay_configuration", "task": "freight-dispatch-shift",
            "trial_id": trial, "sandbox_id": "guest",
            "trajectory_sha256": "9608586b29c936f380fcf5fe0c794e9c3d50065b81ef3af58ad922414ff16cc5",
            "rollout_sha256": "4d7eceddbb8536243ea37d17d60fb4feb0c69039f07cca1c608c97b157b82d84",
        }
        with tempfile.TemporaryDirectory(dir=HERE) as tmp:
            work = Path(tmp)
            event_log = work / "events"
            for fields in ({"attempt_kind": "fixture", "trial_id": trial, "calls": 15},
                           {"trial_id": "wrong-trial", "calls": 15}, {"trial_id": trial, "calls": 1},
                           {"trial_id": trial, "calls": 15, "source_call_ids": ["call_wrong"] * 15}):
                with self.subTest(fields=fields):
                    event_log.write_text(json.dumps(config | fields) + "\n" + json.dumps(replay) + "\n")
                    run = subprocess.run(
                        [sys.executable, HERE / "classify.py", event_log, work, "guest", "S0", binding],
                        capture_output=True, text=True,
                    )
                    self.assertNotEqual(run.returncode, 0)
                    self.assertEqual(run.stdout, "")

    def test_later_clean_trace_does_not_clear_missing_evidence(self):
        with tempfile.TemporaryDirectory(dir=HERE) as tmp:
            first, second = classify(Path(tmp), (None, 0), ([EXEC, EXIT], 0))
        self.assertEqual(first["first_unresolved"], {"sequence": 1, "reason": "missing-trace"})
        self.assertEqual(second["first_unresolved"], first["first_unresolved"])
        self.assertEqual(second["scope"], "fixture-process-and-descendants")
        self.assertNotIn("event-feed-outside-lineage", second["coverage_gaps"])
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

    def test_missing_ids_never_clear_pending_even_with_matching_exit(self):
        with tempfile.TemporaryDirectory(dir=HERE) as tmp:
            yielded, later = classify(
                Path(tmp), ([EXEC, EXIT], -1), ([EXEC, EXIT], 0), ids=False,
                passive={1: {"monotonic_ns": 19, "status_basis": "guest_stream_returned", "exit_code": 0}},
            )
        self.assertEqual(yielded["first_reply"], {"host_ns": 17, "exit_code": -1})
        self.assertEqual(yielded["passive_completion"]["host_ns"], 19)
        self.assertIsNone(yielded["passive_completion"]["after_first_reply_ns"])
        self.assertIn("unconfirmed-passive-completion", yielded["coverage_gaps"])
        self.assertEqual(later["pending_at_dispatch"], [1])

    def test_signal_and_missing_exits_are_not_a_match(self):
        with tempfile.TemporaryDirectory(dir=HERE) as tmp:
            signaled, missing, matched = classify(
                Path(tmp), ([EXEC, (10, "+++ killed by SIGTERM +++")], None),
                ([EXEC], None), ([EXEC, EXIT], 0),
            )
        self.assertEqual(signaled["coverage"]["root_exit"], {"kind": "signal", "signal": "SIGTERM"})
        self.assertIsNone(missing["coverage"]["root_exit"])
        self.assertEqual(signaled["coverage"]["exit_comparison"], "unknown")
        self.assertEqual(missing["coverage"]["exit_comparison"], "unknown")
        self.assertEqual(matched["coverage"]["exit_comparison"], "match")

    def test_identity_requires_independent_brackets_and_matching_trace_boot(self):
        boot = "c8c72add-b37a-4d42-ae14-0f215d2a6948"
        observed = {"sandbox_id": "guest", "template_id": "S0", "boot_id": boot}
        evidence = {"binding": "a" * 64,
                    "before": observed | {"host_ns": 1},
                    "after": observed | {"host_ns": 30}}
        cases = (
            (None, boot, "unavailable"),
            (evidence, None, "unavailable"),
            (evidence, "c8c72add-b37a-4d42-ae14-0f215d2a6949", "mismatch"),
            (evidence | {"after": observed | {"host_ns": 12}}, boot, "mismatch"),
            (evidence, boot, "matched-independent-observations"),
        )
        for identity, trace_boot, expected in cases:
            with self.subTest(expected=expected), tempfile.TemporaryDirectory(dir=HERE) as tmp:
                [row] = classify(Path(tmp), ([EXEC, EXIT], 0), identity=identity, boot_id=trace_boot)
                self.assertEqual(row["identity"]["status"], expected)
                self.assertEqual(row["requested_identity"], {"sandbox_id": "guest", "generation": "S0"})
                self.assertNotIn("generation", row)
                self.assertFalse(row["reuse_authorized"])

    def test_collector_match_requires_independently_read_binary_pins(self):
        boot = "c8c72add-b37a-4d42-ae14-0f215d2a6948"
        pins = {"launcher_sha256": "c" * 64, "strace_sha256": "d" * 64}
        observed = {"sandbox_id": "guest", "template_id": "S0", "boot_id": boot} | pins
        evidence = {"binding": "a" * 64, "expected_binaries": pins,
                    "before": observed | {"host_ns": 1},
                    "after": observed | {"host_ns": 30}}
        for identity, expected in ((evidence, "matched-staged-pins"),
                                   (evidence | {"expected_binaries": {}}, "unavailable"),
                                   (evidence | {"after": evidence["after"] | {"strace_sha256": "e" * 64}}, "mismatch")):
            with self.subTest(expected=expected), tempfile.TemporaryDirectory(dir=HERE) as tmp:
                [row] = classify(Path(tmp), ([EXEC, EXIT], 0), identity=identity, boot_id=boot)
                self.assertEqual(row["identity"]["collector_binaries"], expected)
                self.assertEqual(row["coverage"]["interior_event_completeness"], "unverified")

    def test_wrong_attach_and_reversed_arm_exec_clock_remain_unknown(self):
        with tempfile.TemporaryDirectory(dir=HERE) as tmp:
            [row] = classify(Path(tmp), ([EXEC, (10, "unlink(\"/fixture\") = 0"), EXIT], 0), diagnostic_pid=99,
                             observer_fields={"armed_unix_ns": 124_000_000_000})
        self.assertIn("root-attach-mismatch", row["coverage_gaps"])
        self.assertIn("exec-before-observer-arm", row["coverage_gaps"])
        self.assertEqual(row["coverage"]["trace_log_receipt"], "unconfirmed")
        self.assertEqual(row["coverage"]["exit_comparison"], "unknown")
        self.assertEqual(row["call_effect"], "unknown")

    def test_root_exit_before_exec_invalidates_guest_status_and_elapsed(self):
        exec_at = (*EXEC, "123.000003")
        with tempfile.TemporaryDirectory(dir=HERE) as tmp:
            reversed_root, rounded, concurrent = classify(
                Path(tmp), ([exec_at, (*EXIT, "123.000001")], 0),
                ([exec_at, (*EXIT, "123.000002")], 0),
                ([exec_at, (10, "clone(flags=SIGCHLD) = 11", "123.000005"),
                  (11, "+++ exited with 0 +++", "123.000004"), (*EXIT, "123.000006")], 0),
            )
        self.assertIn("root-exit-before-exec", reversed_root["coverage_gaps"])
        self.assertEqual(reversed_root["coverage"]["exit_comparison"], "unknown")
        self.assertIsNone(reversed_root["coverage"]["root_exec_to_exit_us"])
        self.assertEqual(reversed_root["first_reply"], {"host_ns": 17, "exit_code": 0})
        self.assertEqual(reversed_root["dispatch_to_reply_ns"], 7)
        self.assertNotIn("root-exit-before-exec", rounded["coverage_gaps"])
        self.assertIsNone(rounded["coverage"]["root_exec_to_exit_us"])
        self.assertEqual(concurrent["coverage"]["exit_comparison"], "match")
        self.assertEqual(concurrent["coverage"]["root_exec_to_exit_us"], 3)

    def test_endpoints_do_not_prove_interior_event_completeness(self):
        consuming = (10, 'read(9<pipe:[17]>, ""..., 1) = 1')
        with tempfile.TemporaryDirectory(dir=HERE) as tmp:
            full, filtered = classify(Path(tmp), ([EXEC, consuming, EXIT], 0), ([EXEC, EXIT], 0))
        for row in (full, filtered):
            self.assertEqual(row["coverage"]["trace_log_receipt"], "received")
            self.assertEqual(row["coverage"]["interior_event_completeness"], "unverified")
            self.assertIn("interior-event-completeness-unverified", row["coverage_gaps"])
            self.assertFalse(row["candidate"])
        self.assertIn("pipe-consumption", full["possible_effects"])
        self.assertNotIn("pipe-consumption", filtered["possible_effects"])

    def test_private_raw_values_and_over_limit_logs_are_not_emitted(self):
        with tempfile.TemporaryDirectory(dir=HERE) as tmp:
            work = Path(tmp)
            secret = "PRIVATE_PATH_OR_PAYLOAD"
            syscall = (10, f'write(7</{secret}>, "{secret}", 1) = 1')
            [row] = classify(work, ([EXEC, syscall, EXIT], 0),
                             passive={1: {"status_basis": secret, "exit_code": secret}})
            self.assertNotIn(secret, json.dumps(row))
            raw = work / "1/syscalls"
            with raw.open("r+b") as stream:
                stream.truncate(8 * 1024 * 1024 + 1)
            events = (work / "events.jsonl").read_text().splitlines()
            [oversize] = receipts(work, [json.loads(line) for line in events])
            self.assertIn("unreadable-or-oversize-trace", oversize["coverage_gaps"])
            self.assertFalse(oversize["candidate"])
            raw.unlink()
            other = work / "unrelated-local-file"
            other.write_text("10 123.000001 unlink(\"/fixture\") = 0\n")
            raw.symlink_to(other)
            [linked] = receipts(work, [json.loads(line) for line in events])
            self.assertIn("unreadable-or-oversize-trace", linked["coverage_gaps"])
            self.assertEqual(linked["possible_effects"], {})

    def test_lease_and_missing_child_exit_do_not_confirm_coverage(self):
        with tempfile.TemporaryDirectory(dir=HERE) as tmp:
            [row] = classify(Path(tmp), ([EXEC, (10, "clone(flags=SIGCHLD) = 11"), EXIT], 0),
                             observer_fields={"expired": True})
        self.assertIn("observer-lease-expired", row["coverage_gaps"])
        self.assertIn("missing-descendant-exit", row["coverage_gaps"])
        self.assertEqual(row["coverage"]["trace_log_receipt"], "unconfirmed")
        self.assertFalse(row["reuse_authorized"])

    def test_unavailable_prctl_is_distinct_from_unverified_kernel_attach(self):
        with tempfile.TemporaryDirectory(dir=HERE) as tmp:
            [row] = classify(Path(tmp), ([EXEC, EXIT], 0),
                             observer_fields={"ptracer_errno": errno.EINVAL, "verified_tracer_pid": 0})
        self.assertEqual(row["coverage"]["observer"]["ptracer_errno"], errno.EINVAL)
        self.assertIn("kernel-attach-unverified", row["coverage_gaps"])
        self.assertEqual(row["coverage"]["trace_log_receipt"], "unconfirmed")
        self.assertEqual(row["coverage"]["exit_comparison"], "unknown")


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

    def test_attach_uses_kernel_evidence_when_optional_prctl_is_unavailable(self):
        # On a restrictive development host, the test can register the same
        # named observer before simulating EINVAL. The production build has no shim.
        subprocess.run(
            ["cc", "-std=c11", "-O2", "-Wall", "-Wextra", "-Werror", "-Wl,--wrap=prctl",
             HERE / "guest-trace.c", HERE / "prctl-test.c", "-o", self.launcher],
            check=True,
        )
        denied = self.work / "denied-strace"
        denied.write_text("#!/bin/sh\nfor root do :; done\n"
                          "printf 'strace: attach: ptrace(PTRACE_SEIZE, %s): Operation not permitted\\n' \"$root\" >&2\n"
                          "exit 1\n")
        spoofed = self.work / "spoofed-strace"
        spoofed.write_text("#!/bin/sh\nfor root do :; done\n"
                           "printf 'strace: Process %s attached\\n' \"$root\" >&2\nexec sleep 3\n")
        denied.chmod(0o700)
        spoofed.chmod(0o700)
        cases = [(STRACE, "grant-then-einval", "attached", errno.EINVAL),
                 (denied, "einval", "attach-denied", errno.EINVAL),
                 (spoofed, "einval", "attach-timeout", errno.EINVAL),
                 (spoofed, "eperm", "ptracer-prctl-failed", errno.EPERM)]
        yama = Path("/proc/sys/kernel/yama/ptrace_scope")
        caps = next(line.split()[1] for line in Path("/proc/self/status").read_text().splitlines()
                    if line.startswith("CapEff:"))
        if yama.exists() and yama.read_text().strip() == "1" and not int(caps, 16) & (1 << 19):
            cases.append((STRACE, "einval", "attach-denied", errno.EINVAL))
        binding = "a" * 64
        rows = [{"event": "shadow_trace_configuration", "binding": binding,
                 "generation": "S0", "sandbox_id": "guest", "calls": len(cases)}]
        for idx, (tracer, mode, outcome, expected_errno) in enumerate(cases, 1):
            with self.subTest(outcome=outcome):
                trace = self.work / str(idx)
                result = subprocess.run(
                    [self.launcher, tracer, trace, f"{binding}:{idx}", "/bin/sh", "-c", "printf once; exit 17"],
                    capture_output=True, env=dict(os.environ, E2_TEST_PRCTL=mode), timeout=2,
                )
                self.assertEqual((result.returncode, result.stdout, result.stderr), (17, b"once", b""))
                receipt = self.observer(trace)
                self.assertEqual(receipt["ptracer_errno"], expected_errno)
                self.assertEqual(receipt["attach_outcome"], outcome)
                self.assertEqual(receipt["armed"], outcome == "attached")
                self.assertEqual(receipt["verified_tracer_pid"] > 0, outcome == "attached")
                if outcome == "attached":
                    self.assertIn("execve(", (trace / "syscalls").read_text())
                if outcome == "ptracer-prctl-failed":
                    self.assertEqual((trace / "diagnostics").stat().st_size, 0)
                rows += [
                    {"event": "tool_dispatch", "sequence": idx, "step_id": idx,
                     "source_call_id": f"fixture-{idx}", "monotonic_ns": idx * 10},
                    {"event": "tool_reply", "sequence": idx, "step_id": idx, "exit_code": 17,
                     "source_call_id": f"fixture-{idx}", "monotonic_ns": idx * 10 + 7},
                ]
        for row, (_, _, outcome, _) in zip(receipts(self.work, rows), cases, strict=True):
            self.assertFalse(row["reuse_authorized"])
            if outcome == "attached":
                self.assertEqual(row["coverage"]["exit_comparison"], "match")
            else:
                self.assertEqual(row["call_reason"], outcome)
                self.assertEqual(row["coverage"]["exit_comparison"], "unknown")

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

    def one_receipt(self, binding, exit_code=0):
        return receipts(self.work, [
            {"event": "shadow_trace_configuration", "binding": binding,
             "generation": "S0", "sandbox_id": "guest", "calls": 1},
            {"event": "tool_dispatch", "sequence": 1, "step_id": 2, "monotonic_ns": 10,
             "source_call_id": "fixture-1"},
            {"event": "tool_reply", "sequence": 1, "step_id": 2, "monotonic_ns": 17,
             "source_call_id": "fixture-1", "exit_code": exit_code},
        ])

    def test_preserves_command_and_does_not_hold_reply_for_descendant(self):
        work = self.work
        trace = work / "1"
        binding = "a" * 64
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
                [self.launcher, STRACE, trace, binding + ":1", *command],
                cwd=work, env=dict(env, ARM="on"), capture_output=True, timeout=4,
            )
            self.assertEqual((stock.returncode, stock.stdout, stock.stderr), (23, b"out\x00\n", b"err\xff\n"))
            self.assertEqual((traced.returncode, traced.stdout, traced.stderr),
                             (stock.returncode, stock.stdout, stock.stderr))
            self.assertFalse((trace / "observer.json").exists())
        finally:
            (work / "release-on").touch()
        observer = self.observer(trace)
        self.assertEqual(observer["binding"], binding + ":1")
        self.assertTrue(observer["armed"])
        self.assertEqual(observer["exit"], 0)
        raw = (trace / "syscalls").read_text()
        self.assertIn("execve(", raw)
        self.assertIn("+++ exited with 23 +++", raw)
        self.assertIn("+++ exited with 0 +++", raw)
        [row] = self.one_receipt(binding, 23)
        self.assertIn("descendant-observed-after-root-exit", row["coverage_gaps"])
        self.assertGreaterEqual(row["coverage"]["tracee_reports_after_root_exit"], 1)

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

    @unittest.skipUnless(os.environ.get("E2_TEST_FULL_LEASE"), "requires a 30-second lease")
    def test_actual_lease_detaches_without_killing_root(self):
        trace = self.work / "1"
        binding = "a" * 64
        result = subprocess.run(
            [self.launcher, STRACE, trace, binding + ":1", "/bin/sh", "-c", "sleep 31; printf survived"],
            capture_output=True, timeout=40,
        )
        self.assertEqual((result.returncode, result.stdout, result.stderr), (0, b"survived", b""))
        self.assertTrue(self.observer(trace)["expired"])
        [row] = self.one_receipt(binding)
        self.assertIn("observer-lease-expired", row["coverage_gaps"])
        self.assertIn("missing-or-mismatched-root-exit", row["coverage_gaps"])
        self.assertFalse(row["reuse_authorized"])


if __name__ == "__main__":
    unittest.main()
