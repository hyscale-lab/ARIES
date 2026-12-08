"""Local arm64 controls for the v2 kit rerun: paired Bash dry control,
denied exec, and watchdog mocks.

This script uses the pinned arm64 tracer and fixture. It prints summary
fields only. It writes the denied-exec receipt to WORK/denied-exec-local.json.
It does not touch the source worktree, the v1 kit, or the v2 kit.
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

KIT, TRACER, FIXTURE, WORK = (Path(x).resolve() for x in sys.argv[1:5])
sys.path.insert(0, str(KIT))
import verify  # the kit copy of verify.py (pin 3648b2e3...)

BOOT = Path("/proc/sys/kernel/random/boot_id").read_text().strip()
NONCE = os.urandom(32).hex()
STDOUT = b"A\x00B\n"
STDERR = b"strace: tool\x00stderr\n"
summary = {}


def task(pid):
    """(state, field 22 start ticks) of a task, or (None, None) when absent."""
    try:
        fields = Path(f"/proc/{pid}/stat").read_text().rsplit(")", 1)[1].split()
    except (FileNotFoundError, ProcessLookupError):
        return None, None
    return fields[0], fields[19]


def temp():
    return Path(tempfile.mkdtemp(dir="/tmp/opencode", prefix="f1-rerun-"))


def paired():
    root = temp()
    body = (KIT / "late.bash").read_bytes().rstrip(b"\n")  # command substitution strips the final LF
    late_out = root / "late-out"
    late_out.mkdir()
    marker_path = late_out / "late"
    tool = ["/bin/bash", "-c", body, "f1-late", str(late_out)]
    call = root / f"call-6-{NONCE}"
    arms, live = {}, None
    for arm in ("stock", "wrapped"):
        argv = [str(TRACER), "--freight-evidence", str(call), NONCE, "6", "1", "--", *tool] \
            if arm == "wrapped" else tool
        with subprocess.Popen(argv, cwd=root, stdin=subprocess.DEVNULL,
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE) as proc:
            if arm == "wrapped":
                time.sleep(1)
                children = Path(f"/proc/{proc.pid}/task/{proc.pid}/children").read_text().split()
                assert len(children) == 1, children
                live = {"tracer": (proc.pid, task(proc.pid)[1]), "root": (int(children[0]), task(int(children[0]))[1])}
            out, err = proc.communicate(timeout=60)
        replied = time.monotonic()
        at_reply = marker_path.read_bytes() if marker_path.exists() else None
        while not marker_path.exists():
            assert time.monotonic() - replied < 15, "late marker did not appear"
            time.sleep(0.02)
        arms[arm] = {
            "exit": proc.returncode, "stdout": out, "stderr": err,
            "marker_at_reply": at_reply, "marker": marker_path.read_bytes(),
            "marker_delay_after_reply_s": round(time.monotonic() - replied, 3),
        }
        assert (proc.returncode, out, err) == (23, STDOUT, STDERR), arms[arm]
        assert arms[arm]["marker"] == b"x", arms[arm]
        if arm == "stock":
            assert at_reply is None, "stock replied after the late marker"
            marker_path.unlink()  # owned residue of the stock arm
            assert not any(late_out.iterdir()), "late-out not empty before the wrapped arm"
        else:
            assert at_reply == b"x", "wrapped replied before the late marker"

    receipt = (call / "receipt").read_text().splitlines()
    fork = receipt[1].split()
    assert (int(fork[1]), fork[2], int(fork[3]), fork[4]) == (*live["tracer"], *live["root"]), receipt[1]
    received = verify.qualify(call, (NONCE, 6, 1, BOOT), "/bin/bash", 23)
    assert received["drained"] is True

    rows = [(int(m[1]), m[2]) for m in map(verify.ROW.fullmatch, (call / "syscalls").read_bytes().splitlines(keepends=True)) if m]
    root_pid = received["root"][0]
    # Entry rows only. The second execve can split into an unfinished entry and a resumed row.
    execs = [i for i, (pid, text) in enumerate(rows)
             if pid == root_pid and text.startswith(b'execve("/bin/bash"')]
    terminal = next(i for i, (pid, text) in enumerate(rows) if pid == root_pid and text == b"+++ exited with 23 +++")
    writes = [(i, pid) for i, (pid, text) in enumerate(rows)
              if pid != root_pid and re.fullmatch(rb'write\(1<[^>]*late>, .*\) = 1', text)]
    assert len(execs) == 2 and execs[0] < execs[1] < terminal, execs
    assert len(writes) == 1 and writes[0][0] > terminal, writes
    writer = writes[0][1]
    opens = [i for i, (pid, text) in enumerate(rows)
             if pid == writer and text.startswith(b"openat(") and b'/late-out/late", O_WRONLY|O_CREAT|O_TRUNC' in text]
    assert len(opens) == 1 and terminal < opens[0] < writes[0][0], opens
    writer_terminal = [i for i, (pid, text) in enumerate(rows) if pid == writer and text == b"+++ exited with 7 +++"]
    assert len(writer_terminal) == 1 and writer_terminal[0] > writes[0][0], writer_terminal
    assert task(live["tracer"][0])[0] is None, "tracer still present"
    assert task(live["root"][0])[0] is None, "root still present"
    assert task(writer)[0] is None, "writer still present"
    assert not (call / "diagnostics").read_bytes()

    shutil.rmtree(root)
    summary["paired"] = {
        "argv_sha256": hashlib.sha256(b"\0".join(x if isinstance(x, bytes) else x.encode() for x in tool)).hexdigest(),
        "cwd": "one private directory for both arms",
        "stock": {k: (v.hex() if isinstance(v, bytes) else v) for k, v in arms["stock"].items()},
        "wrapped": {k: (v.hex() if isinstance(v, bytes) else v) for k, v in arms["wrapped"].items()},
        "wrapped_live_identity_matched_receipt": True,
        "root_execve_entries_same_path": len(execs),
        "root_terminal_row": terminal,
        "writer_open_row": opens[0],
        "writer_pid_distinct_from_root": True,
        "writer_write_row": writes[0][0],
        "writer_terminal": "+++ exited with 7 +++",
        "tracer_root_writer_absent_after_reply": True,
        "verified": {"exit": received["exit"], "drained": received["drained"],
                     "files": {name: info["bytes"] for name, info in received["files"].items()}},
        "diagnostics_bytes": 0,
        "temporary_directory_removed": not root.exists(),
    }


def denied():
    root = temp()
    nonexec = root / "nonexec"
    shutil.copyfile(FIXTURE, nonexec)
    nonexec.chmod(0o600)
    mode = oct(nonexec.stat().st_mode & 0o777)
    deny = root / "deny"
    deny.mkdir()
    call = root / f"call-7-{NONCE}"
    argv = [str(TRACER), "--freight-evidence", str(call), NONCE, "7", "1", "--", str(nonexec), "mark"]
    reply = subprocess.run(argv, cwd=deny, stdin=subprocess.DEVNULL, capture_output=True, timeout=30)
    receipt = (call / "receipt").read_bytes()
    trace = (call / "syscalls").read_bytes()
    diag = (call / "diagnostics").read_bytes()
    lines = receipt.decode().splitlines()
    head = lines[0].split()
    drain = lines[4].split()
    counted_trace, counted_diag = int(drain[4]), int(drain[5])
    identity_ok = (head[1], int(head[2]), int(head[3]), head[4]) == (NONCE, 7, 1, BOOT)
    assert (reply.returncode, reply.stdout, reply.stderr) == (1, b"", b""), reply
    assert not (deny / "started").exists()
    assert lines[2] == "exec 0 0 0" and lines[3].startswith("terminal 256 "), lines
    assert drain[:4] == ["drain", "1", "0", "0"] and drain[6:] == ["0", "0"], drain
    assert (counted_trace, counted_diag) == (len(trace), len(diag)), (counted_trace, counted_diag, len(trace), len(diag))
    assert b"Permission denied" in diag, diag
    refusals = {}
    for label, status in (("no_independent_status", None), ("observed_exit_1", reply.returncode)):
        try:
            verify.qualify(call, (NONCE, 7, 1, BOOT), str(nonexec), status)
            refusals[label] = "QUALIFIED (unexpected)"
        except ValueError as error:
            refusals[label] = str(error)
    assert refusals == {"no_independent_status": "No independent normal exit",
                        "observed_exit_1": "Invalid receipt or incomplete capture"}, refusals
    record = {
        "scope": "local arm64 only",
        "commit": "746401ef5be4efc7a8e84c9333d5e5dfde05102d",
        "tracer_sha256": hashlib.sha256(TRACER.read_bytes()).hexdigest(),
        "verifier_sha256": hashlib.sha256((KIT / "verify.py").read_bytes()).hexdigest(),
        "case": "non-executable copy of fixture, mode 0600, mark argument",
        "sequence": 7,
        "generation": 1,
        "executor_exit": reply.returncode,
        "stdout_bytes": len(reply.stdout),
        "stderr_bytes": len(reply.stderr),
        "started_marker": False,
        "permission_denied_diagnostic": True,
        "call_identity_matched": identity_ok,
        "exec_record": lines[2],
        "terminal_record": lines[3],
        "drain_record": lines[4],
        "files": {
            "syscalls": {"counted_bytes": counted_trace, "actual_bytes": len(trace),
                         "sha256": hashlib.sha256(trace).hexdigest()},
            "diagnostics": {"counted_bytes": counted_diag, "actual_bytes": len(diag),
                            "sha256": hashlib.sha256(diag).hexdigest()},
            "receipt": {"actual_bytes": len(receipt), "sha256": hashlib.sha256(receipt).hexdigest()},
        },
        "refusals": refusals,
        "qualified": False,
    }
    shutil.rmtree(root)
    record["temporary_directory_removed"] = not root.exists()
    assert record["temporary_directory_removed"] and identity_ok
    (WORK / "denied-exec-local.json").write_text(json.dumps(record, indent=2) + "\n")
    summary["denied"] = {
        "executor_exit": reply.returncode, "stdout_bytes": 0, "stderr_bytes": 0, "started_marker": False,
        "nonexec_mode": mode, "nonexec_path_chars": len(str(nonexec)),
        "tracer_argv0_chars": len(str(TRACER)), "environment_vars": len(os.environ),
        "exec_record": lines[2], "terminal_record": lines[3], "drain_record": lines[4],
        "refusals": refusals, "qualified": False,
        "temporary_directory_removed": record["temporary_directory_removed"],
    }


# Exact text of the runbook section 5 watchdog block. Only the two deadlines change in the scaled mocks.
WATCHDOG = """(
    umask 077
    set -C
    timeout --signal=KILL --verbose {outer} \\
      timeout --foreground --signal=TERM --verbose {inner} \\
      /bin/bash -c 'exec "$@" 2>&3 3>&-' f1-cli "${ARGV[@]}" \\
      </dev/null >"$OUT/stdout" 3>"$OUT/stderr" 2>"$OUT/watchdog"
)
"""


def watchdog(name, inner, outer, argv, out=None):
    fresh = out is None
    out = out or WORK / f"watchdog-{name}"
    if fresh:
        out.mkdir(mode=0o700)
    script = WORK / f"watchdog-{name}.sh"
    script.write_text('#!/bin/bash\nOUT=$1\nshift\nARGV=("$@")\n'
                      + WATCHDOG.replace("{inner}", inner).replace("{outer}", outer))
    started = time.monotonic()
    run = subprocess.run(["/bin/bash", str(script), str(out), *argv], stdin=subprocess.DEVNULL,
                         capture_output=True, timeout=120)
    files = {f: (out / f).read_bytes() for f in ("stdout", "stderr", "watchdog") if (out / f).exists()}
    info = {"exit": run.returncode, "elapsed_s": round(time.monotonic() - started, 2),
            "stdout": files.get("stdout", b"").hex(), "stderr": files.get("stderr", b"").hex(),
            "watchdog": files.get("watchdog", b"").decode(),
            "caller_stderr": run.stderr.decode().strip()}
    script.unlink()
    if fresh:
        shutil.rmtree(out)
        info["temporary_directory_removed"] = not out.exists()
    return info, files


def watchdogs():
    tool = ["/bin/bash", "-c", "printf 'A\\000B\\n'; printf 'strace: tool\\000stderr\\n' >&2; exit 23"]
    # Read the tool shell's own descriptors ($$). No command substitution: it uses a descriptor.
    fds = ["/bin/bash", "-c", 'for n in 0 1 2 3; do printf "%s=" "$n"; readlink /proc/$$/fd/$n || echo closed; done; exit 7']
    results = {}
    results["normal_900_960"] = watchdog("normal", "900s", "960s", tool)[0]
    n = results["normal_900_960"]
    assert (n["exit"], bytes.fromhex(n["stdout"]), bytes.fromhex(n["stderr"])) == (23, STDOUT, STDERR), n
    assert n["watchdog"] == "" and n["caller_stderr"] == "", n

    results["tool_descriptors_900_960"] = watchdog("fds", "900s", "960s", fds)[0]
    f = results["tool_descriptors_900_960"]
    listing = dict(line.split("=", 1) for line in bytes.fromhex(f["stdout"]).decode().splitlines())
    assert f["exit"] == 7 and bytes.fromhex(f["stderr"]) == b"" and f["watchdog"] == "", f
    assert listing["0"] == "/dev/null" and listing["1"].endswith("/stdout"), listing
    assert listing["2"].endswith("/stderr") and listing["3"] == "closed", listing
    f["descriptor_summary"] = {"0": listing["0"], "1": "call spool stdout", "2": "call spool stderr", "3": listing["3"]}

    results["inner_timeout_scaled"] = watchdog("inner", "2s", "30s", ["/bin/sleep", "30"])[0]
    i = results["inner_timeout_scaled"]
    assert i["exit"] == 124 and "sending signal TERM to command" in i["watchdog"] and "KILL" not in i["watchdog"], i
    assert bytes.fromhex(i["stdout"]) == b"" and bytes.fromhex(i["stderr"]) == b"", i

    outer_out = WORK / "watchdog-outer"
    outer_out.mkdir(mode=0o700)
    pidfile = outer_out / "mock.pid"
    mock = ["/bin/bash", "-c", 'echo $$ > "$0"; trap "" TERM; /bin/sleep 4; exit 0', str(pidfile)]
    o, _ = watchdog("outer", "60s", "2s", mock, out=outer_out)
    results["outer_watchdog_scaled"] = o
    assert o["exit"] == 137 and "sending signal KILL to command" in o["watchdog"] and "TERM" not in o["watchdog"], o
    assert bytes.fromhex(o["stdout"]) == b"" and bytes.fromhex(o["stderr"]) == b"", o
    # The outer timeout has no --foreground. It signals its process group. The group holds the
    # inner timeout, the tool shell and its descendants: the host command scope only.
    mock_pid = int(pidfile.read_text())
    state, _ = task(mock_pid)
    o["term_ignoring_mock_descendant_state_after_outer_watchdog"] = state or "absent"
    o["outer_kill_reached_host_command_scope"] = state in (None, "Z")
    assert o["outer_kill_reached_host_command_scope"], o
    o["caller_stderr_has_bash_killed_notice"] = "Killed" in o["caller_stderr"]
    shutil.rmtree(outer_out)
    o["temporary_directory_removed"] = not outer_out.exists()

    spool = WORK / "watchdog-clobber"
    spool.mkdir(mode=0o700)
    first, files = watchdog("clobber", "900s", "960s", tool, out=spool)
    assert (first["exit"], files.get("stdout"), files.get("stderr")) == (23, STDOUT, STDERR), first
    again, files2 = watchdog("clobber", "900s", "960s", tool, out=spool)
    assert again["exit"] != 0 and "cannot overwrite existing file" in again["caller_stderr"], again
    assert again["watchdog"] == "" and files2 == files, (again, files2)
    shutil.rmtree(spool)
    results["clobber_refuses_reused_spool"] = {
        "first_exit": first["exit"], "second_exit": again["exit"], "caller_stderr": again["caller_stderr"],
        "prior_outputs_unchanged": True, "temporary_directory_removed": not spool.exists(),
    }
    results["guest_scope_note"] = "Guest workload tasks are not in the host process group. The outer KILL does not prove guest termination."
    results["refusal_rule"] = "Any exit other than the independent tool status, or any watchdog notice, is a refusal. It is never a tool terminal result."
    results["deadlines"] = "900 s and 960 s for the normal and descriptor cases; scaled 2 s/30 s and 60 s/2 s for the timeout cases. Not native timing."
    summary["watchdog"] = results


if __name__ == "__main__":
    paired()
    denied()
    watchdogs()
    print(json.dumps(summary, indent=2))
