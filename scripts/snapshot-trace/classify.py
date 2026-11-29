"""Emit private E2.1 shadow receipts. Never use these receipts for release."""

import argparse
from collections import Counter
import json
from pathlib import Path
import re


RULES = "e2.1-strace-6.8-v1"
FILE_LIMIT = 8 * 1024 * 1024
SCOPE_GAPS = [
    "event-feed-outside-lineage",
    "independent-writers-and-observers-unverified",
    "runtime-and-workload-effects-not-separated",
    "async-and-shared-memory-effects-unverified",
    "inherited-descriptors-not-enumerated",
    "no-kernel-loss-counter",
]
LINE = re.compile(r"([1-9]\d*)\s+(\d+\.\d{6})\s+(.+)")
CALL = re.compile(r"([a-z_][a-z_0-9]*)\((.*)", re.ASCII)
RESUME = re.compile(r"<\.\.\. ([a-z_][a-z_0-9]*) resumed>(.*)", re.ASCII)
TERMINAL = re.compile(r"\+\+\+ (?:exited with (\d+)|killed by SIG[A-Z0-9]+(?: \(core dumped\))?) \+\+\+")
FORKS = {"clone", "clone3", "fork", "vfork"}
IO = {
    "read", "readv", "pread64", "preadv", "preadv2",
    "write", "writev", "pwrite64", "pwritev", "pwritev2",
}
MUTATION = {
    "rename", "renameat", "renameat2", "unlink", "unlinkat", "mkdir", "mkdirat",
    "rmdir", "link", "linkat", "symlink", "symlinkat", "mknod", "mknodat",
    "truncate", "ftruncate", "fallocate", "chmod", "fchmod", "fchmodat", "fchmodat2",
    "chown", "fchown", "lchown", "fchownat", "utime", "utimes", "futimesat", "utimensat",
    "setxattr", "lsetxattr", "fsetxattr", "removexattr", "lremovexattr", "fremovexattr",
}
IPC = {
    "connect", "bind", "accept", "accept4", "listen", "socket", "socketpair", "sendto",
    "sendmsg", "sendmmsg", "recvfrom", "recvmsg", "recvmmsg", "shutdown", "setsockopt",
    "msgget", "msgsnd", "msgrcv", "msgctl", "semget", "semop", "semtimedop", "semctl",
    "shmget", "shmat", "shmdt", "shmctl", "mq_open", "mq_unlink", "mq_timedsend",
    "mq_timedreceive", "flock", "futex", "futex_waitv", "eventfd", "eventfd2",
}
ASYNC = {
    "io_uring_setup", "io_uring_enter", "io_uring_register", "io_setup", "io_submit",
    "io_cancel", "io_getevents", "io_pgetevents",
}
SIMPLE = {
    "arch_prctl", "brk", "exit", "exit_group", "getcwd", "getegid", "geteuid", "getgid",
    "getpid", "getppid", "gettid", "getuid", "munmap", "rseq", "set_tid_address",
    "set_robust_list", "uname", "wait4", "waitid",
}
FD = re.compile(r"^-?\d+(?:<(.+?)>(?=,|\Z))?")


def bounded_file(path, limit):
    with path.open("rb") as stream:
        data = stream.read(limit + 1)
    if len(data) > limit:
        raise ValueError("file limit exceeded")
    return data


def file_effect(args, write):
    fd = FD.match(args)
    name = fd.group(1) if fd else None
    if not name:
        return "undecoded-write" if write else "undecoded-read"
    if name.startswith("pipe:["):
        return "pipe-write" if write else "pipe-consumption"
    if re.match(r"(?:UNIX|TCP|UDP|NETLINK|PACKET|SCTP|RAW|VSOCK|socket)", name):
        return "socket-io"
    if name.startswith(("anon_inode:", "/proc/", "/sys/", "/dev/")):
        return "kernel-object-io"
    if name.startswith("/"):
        return "path-write" if write else "path-read-observer-unresolved"
    return "undecoded-write" if write else "undecoded-read"


def effect(name, args, value):
    if "CLONE_UNTRACED" in args and name in FORKS:
        return "untraced-child-request"
    if name in ASYNC:
        return "asynchronous-io"
    if name in IPC:
        return "ipc"
    if name in IO:
        found = file_effect(args, "write" in name)
        if found in {"pipe-consumption", "pipe-write"} and value <= 0:
            return None
        return found
    if name in MUTATION or name in {"splice", "tee", "vmsplice", "sendfile", "copy_file_range"}:
        return "mutation-or-transfer"
    if name.startswith(("inotify_", "fanotify_")):
        return "notification-observer"
    if name in {"open", "openat", "openat2", "creat"}:
        # The pathname can contain flag names. Inspect only the part after the quoted path.
        flags = args[args.rfind('"') + 1:]
        if name == "creat" or re.search(r"\bO_(CREAT|TRUNC|TMPFILE|WRONLY|RDWR)\b", flags):
            return "write-capable-open"
        return "open-observer-unresolved"
    if name in {"mmap", "mmap2"}:
        if "MAP_SHARED" in args or "MAP_SHARED_VALIDATE" in args:
            return "writable-shared-mapping" if "PROT_WRITE" in args else "shared-mapping"
        return None
    if name in FORKS | SIMPLE | {"execve", "execveat"}:
        return None
    return "unsupported-or-unresolved-syscall"


def parse_trace(raw, root, expected_exit):
    gaps, effects = set(), Counter()
    pending, terminals = {}, {}
    seen, children = set(), set()
    exec_time, root_end = None, None
    after_root = set()
    if raw and not raw.endswith("\n"):
        gaps.add("partial-record")
    for line in raw.splitlines():
        row = LINE.fullmatch(line)
        if not row:
            gaps.add("unsupported-trace-record")
            continue
        pid, timestamp, record = int(row[1]), row[2], row[3]
        seen.add(pid)
        if root_end is not None and pid != root:
            after_root.add(pid)
        if pid in terminals:
            gaps.add("ambiguous-pid-lifetime")
        ended = TERMINAL.fullmatch(record)
        if ended:
            terminals[pid] = int(ended[1]) if ended[1] else None
            if pid == root:
                root_end = timestamp
            continue
        if record.startswith("--- SIG") and record.endswith(" ---"):
            if exec_time is not None:
                effects["signal"] += 1
            continue
        resumed = RESUME.fullmatch(record)
        if resumed:
            start = pending.pop(pid, "")
            if not start.startswith(resumed[1] + "("):
                gaps.add("unpaired-syscall")
                continue
            record = start + resumed[2]
        if record.endswith("<unfinished ...>"):
            if pid in pending:
                gaps.add("unpaired-syscall")
            pending[pid] = record.removesuffix("<unfinished ...>")
            continue
        call = CALL.fullmatch(record)
        args, sep, value = call[2].rpartition(" = ") if call else ("", "", "")
        number = re.match(r"(0x[0-9a-f]+|-?\d+)(?=\s|<|\Z)", value)
        if not sep or not (number or (call[1] in {"exit", "exit_group"} and value == "?")):
            gaps.add("unavailable-syscall-result")
            continue
        name = call[1]
        result = int(number[0], 16 if number[0].startswith("0x") else 10) if number else None
        if name in FORKS and result is not None and result > 0:
            child = result
            if child == root or child in children or "CLONE_UNTRACED" in args:
                gaps.add("ambiguous-descendant-lineage")
            children.add(child)
        if exec_time is None:
            if pid == root and name == "execve" and result == 0:
                exec_time = timestamp
            else:
                continue  # Handshake syscalls are not tool evidence.
        found = effect(name, args, result)
        if found == "unsupported-or-unresolved-syscall" or found in {"undecoded-write", "undecoded-read"}:
            gaps.add(found)
        elif found:
            effects[found] += 1
    if exec_time is None:
        gaps.add("missing-initial-exec")
    if pending:
        gaps.add("unfinished-syscall")
    if seen - (children | {root}):
        gaps.add("unattributed-tracee")
    if children - terminals.keys():
        gaps.add("missing-descendant-exit")
    if after_root:
        gaps.add("descendant-observed-after-root-exit")
    if root not in terminals or terminals[root] != expected_exit:
        gaps.add("missing-or-mismatched-root-exit")
    return gaps, effects, {
        "descendants": len(children), "tracee_reports_after_root_exit": len(after_root),
        "initial_exec_unix": exec_time, "root_exit_unix": root_end,
    }


def observe(path, binding, reply):
    gaps, effects = set(), Counter()
    coverage = {"trace_bytes": None, "diagnostic_bytes": None, "descendants": None,
                "first_guest_event": None, "last_guest_event": None, "observer": None,
                "initial_exec_unix": None, "root_exit_unix": None,
                "tracee_reports_after_root_exit": None}
    try:
        observer = json.loads(bounded_file(path / "observer.json", 4096))
        if not isinstance(observer, dict) or observer.get("binding") != binding:
            return {"trace-binding-mismatch"}, effects, coverage
        fields = ("root_pid", "exit", "signal", "begin_ms", "armed_ms", "end_ms", "armed_unix_ns",
                  "cpu_us", "max_rss_kib", "supervisor_cpu_us", "supervisor_max_rss_kib",
                  "file_limit_bytes")
        if any(type(observer.get(label)) is not int for label in fields) or observer["root_pid"] <= 0:
            return {"invalid-observer-receipt"}, effects, coverage
        coverage["observer"] = {label: observer[label] for label in fields}
        if observer.get("armed") is not True:
            gaps.add("observer-not-armed")
        elif not (0 <= observer["begin_ms"] <= observer["armed_ms"] <= observer["end_ms"]
                  and observer["armed_unix_ns"] > 0):
            gaps.add("invalid-observer-clock")
        if observer.get("expired") is not False:
            gaps.add("observer-lease-expired")
        if observer["exit"] != 0 or observer["signal"] != 0:
            gaps.add("observer-failure")
        diagnostic_bytes = bounded_file(path / "diagnostics", FILE_LIMIT)
        coverage["diagnostic_bytes"] = len(diagnostic_bytes)
        diagnostic = diagnostic_bytes.decode("ascii", "replace")
        if not re.fullmatch(r"(?:strace: Process [1-9]\d* attached\n)+", diagnostic):
            gaps.add("observer-diagnostics")
        raw = bounded_file(path / "syscalls", FILE_LIMIT)
        coverage["trace_bytes"] = len(raw)
        if FILE_LIMIT in (len(raw), len(diagnostic_bytes)) or observer["file_limit_bytes"] != FILE_LIMIT:
            gaps.add("trace-file-limit")
        text = raw.decode("ascii", "replace")
        first = LINE.fullmatch(text.partition("\n")[0])
        last = LINE.fullmatch(text.rstrip("\n").rpartition("\n")[-1])
        for key, match in (("first_guest_event", first), ("last_guest_event", last)):
            if match:
                coverage[key] = match[2]
        parsed, effects, lineage = parse_trace(text, observer["root_pid"], reply)
        coverage.update(lineage)
        gaps.update(parsed)
    except FileNotFoundError:
        gaps.add("missing-trace")
    except (OSError, ValueError):
        gaps.add("unreadable-or-oversize-trace")
    return gaps, effects, coverage


def receipts(events, root, sandbox, generation, binding):
    config, rows = None, {}
    for line in events:
        row = json.loads(line)
        kind = row.get("event")
        if kind == "shadow_trace_configuration":
            if config is not None:
                raise ValueError("duplicate trace configuration")
            config = row
        if kind in {"tool_dispatch", "tool_reply", "passive_process_completion"}:
            seq = row["sequence"]
            if type(seq) is not int or not 1 <= seq <= 15:
                raise ValueError("unsupported call sequence")
            call = rows.setdefault(seq, {})
            if kind in call:
                raise ValueError("duplicate tool event")
            call[kind] = row
    if config is None or (config.get("sandbox_id"), config.get("generation"), config.get("binding")) != (
            sandbox, generation, binding):
        raise ValueError("events do not match the operator's sandbox and generation binding")
    count = config.get("calls")
    if type(count) is not int or not 1 <= count <= 15 or any(seq > count for seq in rows):
        raise ValueError("unexpected call count")
    first_unresolved, previous_group, outstanding = None, 0, {}
    for seq in range(1, count + 1):
        call = rows.get(seq, {})
        start, end = call.get("tool_dispatch", {}), call.get("tool_reply", {})
        group, exit_code = start.get("step_id"), end.get("exit_code")
        start_ns, reply_ns = start.get("monotonic_ns"), end.get("monotonic_ns")
        late = call.get("passive_process_completion")
        late_ns = late.get("monotonic_ns") if late else None
        late_exit = late.get("exit_code") if late else None
        completed = (
            exit_code == -1 and late and late.get("status_basis") == "guest_stream_returned"
            and late.get("source_call_id") == end.get("source_call_id")
            and type(reply_ns) is int and type(late_ns) is int and late_ns > reply_ns
            and type(late_exit) is int and late_exit >= 0
        )
        terminal_exit = late_exit if completed else exit_code
        gaps, effects, coverage = observe(root / str(seq), f"{binding}:{seq}", terminal_exit)
        if (type(group) is not int or group <= previous_group or group != end.get("step_id")
                or start.get("source_call_id") != end.get("source_call_id")):
            gaps.add("unconfirmed-tool-group")
        else:
            previous_group = group
        elapsed = None
        if type(start_ns) is int and type(reply_ns) is int and reply_ns >= start_ns > 0:
            elapsed = reply_ns - start_ns
        pending_at_dispatch = [pid for pid, until in outstanding.items()
                               if until is None or type(start_ns) is not int or until > start_ns]
        if (elapsed is None or type(exit_code) is not int or exit_code < -1
                or end.get("native_error") is not None):
            gaps.add("unconfirmed-terminal-tool-reply")
            if start:
                outstanding[seq] = None
        elif exit_code == -1:
            gaps.add("running-at-first-reply")
            outstanding[seq] = late_ns if completed else None
            if not completed:
                gaps.add("unconfirmed-passive-completion")
        elif late:
            gaps.add("unexpected-passive-completion")
        pending_at_reply = [pid for pid, until in outstanding.items()
                            if until is None or type(reply_ns) is not int or until > reply_ns]
        if pending_at_dispatch or any(pid != seq for pid in pending_at_reply):
            gaps.add("previous-tool-still-active")
        reason = ("missing-trace" if "missing-trace" in gaps else
                  sorted(gaps)[0] if gaps else SCOPE_GAPS[0])
        if first_unresolved is None:
            first_unresolved = {"sequence": seq, "reason": reason}
        yield {
            "rules": RULES, "sandbox_id": sandbox, "generation": generation,
            "trial_id": config.get("trial_id"), "binding": binding,
            "sequence": seq, "group": group, "scope": "runc-and-descendants",
            "candidate": False, "reuse_authorized": False, "pause_permission": "unknown",
            "call_effect": "possible-effect" if effects else "unknown",
            "first_unresolved": first_unresolved, "call_reason": reason,
            "coverage_gaps": sorted(gaps.union(SCOPE_GAPS)), "possible_effects": dict(effects),
            "dispatch_host_ns": start_ns, "dispatch_to_reply_ns": elapsed, "coverage": coverage,
            "first_reply": {"host_ns": reply_ns, "exit_code": exit_code},
            "passive_completion": {
                "host_ns": late_ns, "exit_code": late_exit, "status": late.get("status_basis"),
                "after_first_reply_ns": late_ns - reply_ns if completed else None,
            } if late else None,
            "pending_at_dispatch": pending_at_dispatch, "pending_at_first_reply": pending_at_reply,
            "source_exit_code": end.get("expected_exit_code"),
            "source_output_comparison": end.get("output_comparison"),
        }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("events", type=Path)
    parser.add_argument("recovered_trace_root", type=Path)
    parser.add_argument("sandbox")
    parser.add_argument("generation")
    parser.add_argument("binding")
    args = parser.parse_args()
    if not re.fullmatch("[0-9a-f]{64}", args.binding):
        parser.error("expected a 64-digit hexadecimal binding")
    with args.events.open() as stream:
        for receipt in receipts(stream, args.recovered_trace_root, args.sandbox, args.generation, args.binding):
            print(json.dumps(receipt, sort_keys=True))


if __name__ == "__main__":
    main()
