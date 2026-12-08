"""F1B local arm64 control: the wrapped late.bash call, then verify.py, then join.py.

This script uses the pinned arm64 tracer from the F1A worktree cache and the
kit late.bash. It writes F1B-local-control.json to WORK. The receipt holds
counts, hashes and fixed refusal reasons only. It removes the raw trace.
It does not modify the source worktree, the F1A worktree, the kit or any receipt.
"""

import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import time

SOURCE, TRACER, FIXTURE, KIT, WORK = (Path(x).resolve() for x in sys.argv[1:6])
DIRECT = SOURCE / "scripts/snapshot-trace/freight-direct"
sys.path.insert(0, str(DIRECT))
import join as join_module  # the worktree copy under test

BOOT = Path("/proc/sys/kernel/random/boot_id").read_text().strip()
NONCE = os.urandom(32).hex()
STDOUT, STDERR = b"A\x00B\n", b"strace: tool\0stderr\n"
IDENTITY = [NONCE, "6", "1", BOOT]


def sha256(path):
    return hashlib.sha256(Path(path).read_bytes()).hexdigest()


def run(script, *arguments):
    result = subprocess.run([sys.executable, "-B", str(DIRECT / script), *map(str, arguments)],
                            cwd=DIRECT, stdin=subprocess.DEVNULL, capture_output=True, timeout=60)
    return result.returncode, result.stdout.decode(), result.stderr.decode()


pins = {
    "tracer": sha256(TRACER) == "d7a4ad9a458a25853e467bb5d6dc28839d9027e8bc0cd846ef2ea8afdbde9078",
    "fixture": sha256(FIXTURE) == "33264f5fe32c3dfef4e5478ffee8c0ff990bd68ddb452b7e4b0e52b3f932910e",
    "verify_matches_kit": sha256(DIRECT / "verify.py") == sha256(KIT / "verify.py") == "3648b2e32abdc943faf6b74b26f6181d61baebe98a86cb4c58909d4352716740",
    "kit_sums": subprocess.run(["sha256sum", "-c", "SHA256SUMS"], cwd=KIT, capture_output=True, timeout=60).returncode == 0,
}
assert all(pins.values()), pins

root = Path(tempfile.mkdtemp(dir="/tmp/opencode", prefix="f1b-control-"))
late_out = root / "late-out"
late_out.mkdir()
marker = late_out / "late"
body = (KIT / "late.bash").read_bytes().rstrip(b"\n")  # command substitution strips the final LF
tool = ["/bin/bash", "-c", body, "f1-late", str(late_out)]
call = root / f"call-6-{NONCE}"
argv = [str(TRACER), "--freight-evidence", str(call), NONCE, "6", "1", "--", *tool]
receipt = {}
try:
    started = time.monotonic()
    with subprocess.Popen(argv, cwd=root, stdin=subprocess.DEVNULL,
                          stdout=subprocess.PIPE, stderr=subprocess.PIPE) as proc:
        out, err = proc.communicate(timeout=60)
    replied = time.monotonic() - started
    at_reply = marker.read_bytes() if marker.exists() else None
    while not marker.exists():
        assert time.monotonic() - started < 40, "late marker did not appear"
        time.sleep(0.02)
    reply = {"exit": proc.returncode, "stdout": out.hex(), "stderr": err.hex(),
             "marker_at_reply": at_reply.hex() if at_reply is not None else None,
             "marker": marker.read_bytes().hex(), "reply_after_s": round(replied, 3)}
    assert (proc.returncode, out, err) == (23, STDOUT, STDERR), reply
    assert reply["marker"] == "78", reply

    code, verifier_receipt, verifier_stderr = run("verify.py", call, *IDENTITY, "/bin/bash", 23)
    assert code == 0 and not verifier_stderr, (code, verifier_stderr)
    verified = json.loads(verifier_receipt)
    digest = verified["files"]["syscalls"]["sha256"]

    code, joined, join_stderr = run("join.py", call, *IDENTITY, "/bin/bash", 23, marker, digest)
    assert code == 0 and not join_stderr and len(joined.encode()) <= 16 << 10, (code, join_stderr)
    joined = json.loads(joined)
    assert joined["syscalls_sha256"] == digest, joined

    refusals = {}
    for label, arguments in (("timeout_none", ["none", marker, digest]),
                             ("stale_digest", [23, marker, "0" * 64]),
                             ("invalid_digest", [23, marker, digest.upper()]),
                             ("other_marker_path", [23, late_out / "other", digest])):
        code, out, reason = run("join.py", call, *IDENTITY, "/bin/bash", *arguments)
        refusals[label] = {"exit": code, "stdout_bytes": len(out), "reason": reason.strip()}
    assert all(r["exit"] != 0 and not r["stdout_bytes"] for r in refusals.values()), refusals
    assert [r["reason"] for r in refusals.values()] == ["No independent normal exit", "Stale syscalls digest",
                                                        "Invalid receipt digest",
                                                        "Expected exactly one write to the marker"], refusals
    assert not (DIRECT / "__pycache__").exists()

    # Counts and shape checks only. The raw rows go to the console, never to the receipt.
    trace = (call / "syscalls").read_bytes()
    rows = list(join_module.walk(trace))  # signal rows are not yielded; row indices stay line numbers
    by_row = {i: (pid, body) for i, pid, body in rows}
    root_pid, writer = joined["root"], joined["writer"]
    fork_rows = [body for i, pid, body in rows if pid == root_pid
                 and re.fullmatch(rb"(fork|vfork|clone|clone3)\(.*\) = [1-9]\d*", body)]
    fork_call, fork_body = by_row[joined["fork_row"]]
    write_body = by_row[joined["write_row"]][1]
    for i, pid, body in rows:
        if i in (joined["fork_row"], joined["write_row"], joined["root_terminal_row"], joined["writer_terminal_row"]):
            print(f"row {i} pid {pid}: {body.decode().replace(str(root), '$ROOT')}")
    shapes = {
        "fork": fork_call == root_pid and bool(re.fullmatch(
            rb"clone\(child_stack=NULL, flags=CLONE_CHILD_CLEARTID\|CLONE_CHILD_SETTID\|SIGCHLD, child_tidptr=0x[0-9a-f]+\) = [1-9]\d*", fork_body)),
        "write": bool(re.fullmatch(rb'write\(1<[^>]*late-out/late>, ""\.\.\., 1\) = 1', write_body)),
        "root_terminal": by_row[joined["root_terminal_row"]][1] == b"+++ exited with 23 +++",
        "writer_terminal": by_row[joined["writer_terminal_row"]][1] == b"+++ exited with 7 +++",
    }
    counts = {
        "rows": trace.count(b"\n"),
        "signal_rows": sum(1 for m in map(join_module.verify.ROW.fullmatch, trace.splitlines(keepends=True))
                           if m and join_module.verify.SIGNAL.fullmatch(m[2])),
        "tasks": len({pid for _, pid, _ in rows}),
        "root_fork_calls": len(fork_rows),
        "root_fork_call_names": sorted({join_module.FORK.fullmatch(body)[1].decode() for body in fork_rows}),
        "unfinished_rows": sum(1 for line in trace.splitlines() if line.endswith(join_module.verify.UNFINISHED)),
        "rows_between_root_terminal_and_write": joined["write_row"] - joined["root_terminal_row"] - 1,
        "fork_row_before_root_terminal": joined["fork_row"] < joined["root_terminal_row"],
        "fork_row_is_split_entry": trace.splitlines(keepends=True)[joined["fork_row"]].rstrip(b"\n").endswith(join_module.verify.UNFINISHED),
        "write_row_is_split_entry": trace.splitlines(keepends=True)[joined["write_row"]].rstrip(b"\n").endswith(join_module.verify.UNFINISHED),
        "root_matching_writes_before_terminal": sum(1 for i, pid, body in rows if pid == root_pid and i < joined["root_terminal_row"]
                                                    and re.fullmatch(rb"write\(\d+<" + re.escape(os.fsencode(marker)) + rb">, .+, 1\) = 1", body)),
        "writer_distinct_from_root": writer != root_pid,
    }
    receipt = {
        "scope": "local arm64 only; same argv and cwd as the kit control (F1-native-746401ef-v2-rerun-glm54-work/local-controls.py paired)",
        "source_commit": subprocess.run(["git", "rev-parse", "HEAD"], cwd=SOURCE, capture_output=True, text=True).stdout.strip(),
        "join_sha256": sha256(DIRECT / "join.py"),
        "verify_sha256": sha256(DIRECT / "verify.py"),
        "bytecode_residue_after_run": (DIRECT / "__pycache__").exists(),
        "python": sys.version.split()[0],
        "pins": pins,
        "argv_sha256": hashlib.sha256(b"\0".join(x.encode() if isinstance(x, str) else x for x in tool)).hexdigest(),
        "reply": reply,
        "verifier_receipt": verified,
        "join_receipt": joined,
        "refusals": refusals,
        "shapes_match_tests": shapes,
        "counts": counts,
        "passed": True,
    }
    assert all(shapes.values()) and counts["root_fork_calls"] >= 1, (shapes, counts)
finally:
    shutil.rmtree(root)
    receipt["temporary_directory_removed"] = not root.exists()

(WORK / "F1B-local-control.json").write_text(json.dumps(receipt, indent=2) + "\n")
print(json.dumps(receipt, indent=2))
