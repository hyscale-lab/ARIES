"""Emit private E2.1 shadow receipts. Never use these receipts for release."""

import argparse
from collections import Counter
import errno
import hashlib
import json
import os
from pathlib import Path
import re
import stat


RULES = "e2.1-strace-6.8-v3"
TOOL_PROFILE = "freight-tool-strace-6.8-v1"
FREIGHT_TRIAL = "fa1d8385-d7d0-4701-b73e-024703e6b34a"
FREIGHT_STEPS = (4, 5, 6, 7, 8, 9, 11, 12, 13, 14, 16, 17, 18, 19, 20)
FREIGHT_MAP_SHA256 = "e964f6f302221ea3e501ef2c1e0185b546d75c56465b0b4839fb91aea07105d8"
FREIGHT_SOURCE = (
    "9608586b29c936f380fcf5fe0c794e9c3d50065b81ef3af58ad922414ff16cc5",
    "4d7eceddbb8536243ea37d17d60fb4feb0c69039f07cca1c608c97b157b82d84",
)
FILE_LIMIT = 8 * 1024 * 1024
EVENT_LOG_LIMIT = 64 * 1024 * 1024
DIRECTORY_FLAGS = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC
BOOT_ID = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}")
SHA256 = re.compile(r"[0-9a-f]{64}")
LABEL = re.compile(r"[a-zA-Z0-9_-]{1,128}")
CALL_ID = re.compile(r"call_[a-zA-Z0-9]{1,128}")
SCOPE_GAPS = [
    "event-feed-outside-lineage",
    "independent-writers-and-observers-unverified",
    "runtime-and-workload-effects-not-separated",
    "async-and-shared-memory-effects-unverified",
    "inherited-descriptors-not-enumerated",
    "no-kernel-loss-counter",
    "interior-event-completeness-unverified",
]
LINE = re.compile(r"([1-9]\d*)\s+(\d+\.\d{6})\s+(.+)")
CALL = re.compile(r"([a-z_][a-z_0-9]*)\((.*)", re.ASCII)
RESUME = re.compile(r"<\.\.\. ([a-z_][a-z_0-9]*) resumed>(.*)", re.ASCII)
TERMINAL = re.compile(r"\+\+\+ (?:exited with (\d+)|killed by (SIG[A-Z0-9]+)(?: \(core dumped\))?) \+\+\+")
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
STRACE_ARG = re.compile(r'(?:[^,"<>]|"(?:\\.|[^"\\])*"|<[^,<>]*>)+(?=,|\Z)')
PATH_ARG = re.compile(r'"([a-zA-Z0-9_./+ -]+)"')
PATH_FD = re.compile(r'\d+<(/[a-zA-Z0-9_./+ -]+)>')
PATH_DIR = re.compile(r'(?:\d+|AT_FDCWD)<(/[a-zA-Z0-9_./+ -]+)>')
RESULT_COUNT_LIMIT = 255
FD_RESULT_SEPARATOR = re.compile(r"\)\s+=\s+\d+<[^<>]* = [^<>]*>\s*\Z")
RESTART_RESULT = re.compile(r"\? ERESTART(?:SYS|NOINTR|NOHAND|_RESTARTBLOCK)(?=\s|\Z)")
TOOL_RESTART_RESULT = re.compile(
    r"\? ERESTART(?:SYS(?: \(To be restarted if SA_RESTART is set\))?"
    r"|NOINTR(?: \(To be restarted\))?|NOHAND(?: \(To be restarted if no handler\))?"
    r"|_RESTARTBLOCK(?: \(Interrupted by signal\))?)"
)
ANGLE_ANNOTATION = r"<(?:[^<>]|<[^<>]*>)+>"
TOOL_RESULT_SUFFIX = re.compile(rf"(?:{ANGLE_ANNOTATION}| (?:E[A-Z0-9_]+ )?\([^\r\n]*\))?")
# "=>" is the strace "value => returned value" arrow (clone3({...} => {...}), [128 => 16]). split_arguments
# skips it like any non-single-character token, so the delimiter checks stay as strict as before.
STRACE_SYNTAX = re.compile(rf'"(?:[^"\\]|\\.)*"|{ANGLE_ANNOTATION}|=>|[\[\]{{}}(),"><]')
MMAP_ADDRESS = re.compile(r"NULL|0x[0-9a-f]+")
MMAP_NUMBER = re.compile(r"0x[0-9a-f]+|\d+")
# The tracer prints flag bits it cannot name as 0x8 /* MAP_??? */. The comment is decoration.
MMAP_FLAGS = re.compile(r"(?:[A-Z][A-Z_0-9]*|(?:0x[0-9a-f]+|\d+)(?: /\*.*?\*/)?|0)"
                        r"(?:\|(?:[A-Z][A-Z_0-9]*|(?:0x[0-9a-f]+|\d+)(?: /\*.*?\*/)?|0))*")
MMAP_DESCRIPTOR = re.compile(rf"-?\d+(?:{ANGLE_ANNOTATION})?")
# Linux x86-64 values. Shared is bit 0x1: MAP_SHARED and MAP_SHARED_VALIDATE. Write is bit 0x2 of the protection.
MAP_VALUES = {
    "MAP_SHARED": 0x01, "MAP_PRIVATE": 0x02, "MAP_SHARED_VALIDATE": 0x03, "MAP_TYPE": 0x0F, "MAP_FIXED": 0x10,
    "MAP_ANONYMOUS": 0x20, "MAP_32BIT": 0x40, "MAP_GROWSDOWN": 0x0100, "MAP_DENYWRITE": 0x0800,
    "MAP_EXECUTABLE": 0x1000, "MAP_LOCKED": 0x2000, "MAP_NORESERVE": 0x4000, "MAP_POPULATE": 0x8000,
    "MAP_NONBLOCK": 0x10000, "MAP_STACK": 0x20000, "MAP_HUGETLB": 0x40000, "MAP_SYNC": 0x80000,
    "MAP_FIXED_NOREPLACE": 0x100000, "MAP_UNINITIALIZED": 0x4000000, "MAP_DROPPABLE": 0x8000000,
}
PROT_VALUES = {"PROT_NONE": 0x0, "PROT_READ": 0x1, "PROT_WRITE": 0x2, "PROT_EXEC": 0x4, "PROT_SEM": 0x8,
               "PROT_GROWSDOWN": 0x01000000, "PROT_GROWSUP": 0x02000000}
MAP_HUGE = re.compile(r"MAP_HUGE_(\d+)([KMG])B")


def split_arguments(args):
    """Return complete top-level arguments, or None for malformed syntax."""
    stack = [")"]
    pairs = {"(": ")", "[": "]", "{": "}"}
    fields = []
    start = 0
    for token in STRACE_SYNTAX.finditer(args):
        text = token[0]
        if len(text) != 1:
            continue
        if text == ",":
            if len(stack) == 1:
                field = args[start:token.start()].strip()
                if not field:
                    return None
                fields.append(field)
                start = token.end()
        elif text in pairs:
            stack.append(pairs[text])
        elif not stack or text != stack.pop():
            return None
        if not stack:
            field = args[start:token.start()].strip()
            if token.end() != len(args) or (fields and not field):
                return None
            return [*fields, field] if field else []
    return None


def mapping_arguments(fields):
    patterns = (MMAP_ADDRESS, MMAP_NUMBER, MMAP_FLAGS, MMAP_FLAGS, MMAP_DESCRIPTOR, MMAP_NUMBER)
    return len(fields) == len(patterns) and all(p.fullmatch(s) for p, s in zip(patterns, fields))


def flag_tokens(field):
    return [token.strip() for token in re.sub(r"/\*.*?\*/", "", field).split("|")]


def flag_bits(field, table):
    """Return the numeric value of a strace flag field, or None when a token has no known value."""
    value = 0
    for token in flag_tokens(field):
        huge = MAP_HUGE.fullmatch(token)
        if MMAP_NUMBER.fullmatch(token):
            value |= int(token, 16 if token.startswith("0x") else 10)
        elif token in table:
            value |= table[token]
        elif huge:
            value |= (int(huge[1]) * {"K": 1 << 10, "M": 1 << 20, "G": 1 << 30}[huge[2]]).bit_length() - 1 << 26
        else:
            return None
    return value


def unknown_flag_bits(field):
    """True when the tracer printed a nonzero numeric flag token, which is a bit it could not name."""
    return any(MMAP_NUMBER.fullmatch(token) and int(token, 16 if token.startswith("0x") else 10)
               for token in flag_tokens(field))


def unavailable_result_reason(call, args, separator, value):
    if not call:
        return "unrecognized-call-shape"
    if not separator:
        return "missing-result-separator"
    if not args.endswith(")"):
        if FD_RESULT_SEPARATOR.search(call[2]):
            return "fd-annotation-separator"
        return "invalid-call-end"
    if RESTART_RESULT.match(value):
        return "restart-pseudo-result"
    if value in ("?", "? <unavailable>"):
        return "unknown-return"
    return "other-return-shape"


def relevant_path(path):
    # Do not infer a path through aliases or unresolved mount-relative components.
    return (path.startswith("/") and not {"..", "."}.intersection(path.split("/"))
            and path.split("/")[1] not in ("proc", "sys", "dev"))


def concrete_effect(name, args, result, value):
    """Recognize successful changes with a decoded filesystem target."""
    if result is None or result < 0:
        return None
    if name in {"write", "writev", "pwrite64", "pwritev", "pwritev2", "sendfile", "copy_file_range", "splice"}:
        index = 2 if name in {"copy_file_range", "splice"} else 0
        target = args.split(", ", index + 1)
        if result > 0 and len(target) > index and (fd := PATH_FD.fullmatch(target[index])) and relevant_path(fd[1]):
            return "file-data-change", fd[1]
    elif name in {"open", "openat", "openat2", "creat"}:
        fd = PATH_FD.fullmatch(value.strip())
        flags = args[args.rfind('"') + 1:]
        if fd and relevant_path(fd[1]):
            if name == "creat" or re.search(r'\bO_TRUNC\b', flags):
                return "file-truncate-or-create", fd[1]
            if all(re.search(r'\bO_' + flag + r'\b', flags) for flag in ("CREAT", "EXCL")):
                return "file-create", fd[1]
    elif name in MUTATION and result == 0:
        # Decode top-level arguments only. Quotes in later xattr values or symlink targets are not paths.
        positions = ({"renameat": (1, 3), "renameat2": (1, 3), "linkat": (3,), "symlinkat": (2,),
                      "rename": (0, 1), "link": (1,), "symlink": (1,)}.get(
                          name, (1,) if name.endswith("at") or name == "fchmodat2" else (0,)))
        parts = []
        for _ in range(max(positions) + 1):
            if not (part := STRACE_ARG.match(args)):
                break
            parts.append(part[0])
            args = args[part.end():].removeprefix(", ")
        for index in positions:
            if index >= len(parts):
                break
            fd = PATH_FD.fullmatch(parts[index])
            path = PATH_ARG.fullmatch(parts[index])
            directory = PATH_DIR.fullmatch(parts[index-1]) if index else None
            target = (fd[1] if fd else path[1] if path and path[1].startswith("/")
                      else f"{directory[1]}/{path[1]}" if directory and path and not path[1].startswith("/")
                      else "")
            if relevant_path(target):
                return "file-metadata-or-name-change", target
    return None


def open_regular(path, limit, dir_fd=None):
    fd = os.open(path, os.O_RDONLY | os.O_NONBLOCK | os.O_NOFOLLOW | os.O_CLOEXEC, dir_fd=dir_fd)
    try:
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode) or info.st_size > limit:
            raise ValueError("unsupported input file")
        return os.fdopen(fd, "rb")
    except BaseException:
        os.close(fd)
        raise


def bounded_file(path, limit, dir_fd=None):
    with open_regular(path, limit, dir_fd) as stream:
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


def parse_trace(raw, root, expected_exit, *, concrete=None, sentinel=None, possible_writes=None,
                tool_only=False, tool_start_verified=False):
    gaps, effects = set(), Counter()
    unavailable, saturated = Counter(), False
    pending, terminals = {}, {}
    seen, children = set(), set()
    exec_time, root_end = None, None
    after_root = set()
    sentinel_mutation = False
    unknown_flags = False
    if tool_only and not tool_start_verified:
        # The outer collector cannot attest the exact exec at the gate.
        # Only the direct verifier receipt of the same call directory, nonce and sequence may clear this gap.
        gaps.add("unverified-tool-start")
    if raw and not raw.endswith("\n"):
        gaps.add("partial-record")
    if tool_only and re.search(r"[^\t\n -~]", raw):
        gaps.add("unsupported-trace-record")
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
            terminals[pid] = ({"kind": "exit", "code": int(ended[1])} if ended[1]
                              else {"kind": "signal", "signal": ended[2]})
            if pid == root:
                root_end = timestamp
            continue
        if record.startswith("--- SIG") and record.endswith(" ---"):
            if tool_only and not re.fullmatch(r"--- SIG[A-Z0-9]+ \{.*\} ---", record):
                gaps.add("unsupported-trace-record")
            if tool_only or exec_time is not None:
                effects["signal"] += 1
            continue
        resumed = RESUME.fullmatch(record)
        if resumed:
            start = pending.pop(pid, "")
            if not start.startswith(resumed[1] + "("):
                gaps.add("unpaired-syscall")
                continue
            record = start + resumed[2]
        elif tool_only and pid in pending:
            gaps.add("unpaired-syscall")
        if record.endswith("<unfinished ...>"):
            if pid in pending:
                gaps.add("unpaired-syscall")
            pending[pid] = record.removesuffix("<unfinished ...>")
            continue
        call = CALL.fullmatch(record)
        args, sep, value = call[2].rpartition(" = ") if call else ("", "", "")
        args, value = args.rstrip(), value.lstrip()
        number = re.match(r"(0x[0-9a-f]+|-?\d+)(?=\s|<|\Z)", value)
        fields = split_arguments(args) if tool_only and sep else None
        complete = sep and args.endswith(")") and (not tool_only or fields is not None)
        bits = None
        if tool_only and complete and call[1] in {"mmap", "mmap2"}:
            # Validate all six arguments, then read the protection and flag bits. An unparsable value stays a gap.
            bits = (flag_bits(fields[2], PROT_VALUES), flag_bits(fields[3], MAP_VALUES)) if mapping_arguments(fields) else None
            if bits is None or None in bits:
                gaps.add("unsupported-trace-record")
                continue
            unknown_flags = unknown_flags or unknown_flag_bits(fields[3])
        if tool_only and number and not TOOL_RESULT_SUFFIX.fullmatch(value[number.end():]):
            number = None
        if not complete or not (number or (call[1] in {"exit", "exit_group"} and value == "?")):
            reason = unavailable_result_reason(call, args, sep, value)
            if tool_only and fields is None and sep and args.endswith(")"):
                reason = "invalid-call-end"
            tolerated = tool_only and complete and (reason == "unknown-return" or TOOL_RESTART_RESULT.fullmatch(value))
            if not tolerated:
                gaps.add("unavailable-syscall-result")
            if tool_only and call and call[1] in FORKS:
                gaps.add("ambiguous-descendant-lineage")
            if concrete is not None:
                if unavailable[reason] < RESULT_COUNT_LIMIT:
                    unavailable[reason] += 1
                else:
                    saturated = True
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
                if tool_only and not re.match(r'"(?:[^"\\]|\\.)*", ', args):
                    gaps.add("unsupported-trace-record")
                exec_time = timestamp
            elif not tool_only:
                continue  # Handshake syscalls are not tool evidence.
        found = effect(name, args, result)
        if found == "unsupported-or-unresolved-syscall" or found in {"undecoded-write", "undecoded-read"}:
            gaps.add(found)
        elif found:
            effects[found] += 1
        if possible_writes is not None and name in {"mmap", "mmap2"} and result is not None and result >= 0:
            if tool_only:
                # A failed mmap never reaches here. Unknown extra bits do not matter without the shared bit.
                writable, shared = bits[0] & 0x2, bits[1] & 0x1
            else:
                # Protection and flags are before the descriptor annotation.
                fields = args.split(", ", 4)
                writable = len(fields) >= 5 and "PROT_WRITE" in fields[2].split("|")
                shared = len(fields) >= 5 and bool({"MAP_SHARED", "MAP_SHARED_VALIDATE"}.intersection(fields[3].split("|")))
            if writable and shared:
                possible_writes["writable-shared-mapping"] += 1
        if concrete is not None and (found := concrete_effect(name, args.removesuffix(")"), result, value)):
            label, target = found
            concrete[label] += 1
            if label == "file-data-change" and target == sentinel:
                sentinel_mutation = True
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
    outcome = terminals.get(root)
    comparison = "unknown"
    if outcome and type(expected_exit) is int and outcome["kind"] == "exit" and "ambiguous-pid-lifetime" not in gaps:
        comparison = "match" if outcome["code"] == expected_exit else "mismatch"
    if outcome is None or comparison == "mismatch":
        gaps.add("missing-or-mismatched-root-exit")
    if comparison == "unknown":
        gaps.add("root-exit-comparison-unknown")
    return gaps, effects, {
        "descendants": len(children), "tracee_reports_after_root_exit": len(after_root),
        "initial_exec_unix": None if tool_only else exec_time,
        **({"observed_root_exec_unix": exec_time} if tool_only else {}),
        "root_exit_unix": root_end, "root_exit": outcome,
        "exit_comparison": comparison,
        **({"sentinel_mutation": sentinel_mutation} if sentinel is not None else {}),
        **({"unavailable_syscall_result": {"counts": dict(unavailable), "saturated": saturated}} if unavailable else {}),
        **({"unknown_mmap_flags": True} if unknown_flags else {}),
    }


def observe(root_fd, seq, binding, reply, *, read_file=None, concrete=None, sentinel=None, possible_writes=None,
            tool_only=False):
    gaps, effects = set(), Counter()
    coverage = {"trace_bytes": None, "diagnostic_bytes": None, "descendants": None,
                "first_guest_event": None, "last_guest_event": None, "observer": None,
                "initial_exec_unix": None, "root_exit_unix": None, "root_exit": None,
                "exit_comparison": "unknown", "root_exec_to_exit_us": None,
                "tracee_reports_after_root_exit": None, "trace_boot_id": None,
                "trace_log_receipt": "unconfirmed", "collector_profile_matches": False,
                "interior_event_completeness": "unverified"}
    call_fd = None
    try:
        if read_file is None:
            call_fd = os.open(str(seq), DIRECTORY_FLAGS, dir_fd=root_fd)
            def read_file(name, limit):
                return bounded_file(name, limit, call_fd)
        observer = json.loads(read_file("observer.json", 4096))
        if not isinstance(observer, dict) or observer.get("binding") != binding:
            return {"trace-binding-mismatch"}, effects, coverage
        fields = ("root_pid", "exit", "signal", "begin_ms", "armed_ms", "end_ms", "armed_unix_ns",
                  "cpu_us", "max_rss_kib", "supervisor_cpu_us", "supervisor_max_rss_kib",
                  "file_limit_bytes", "ptracer_errno", "verified_tracer_pid")
        if any(type(observer.get(label)) is not int for label in fields) or observer["root_pid"] <= 0:
            return {"invalid-observer-receipt"}, effects, coverage
        coverage["observer"] = {label: observer[label] for label in fields}
        outcome = observer.get("attach_outcome")
        if outcome not in ("attached", "attach-denied", "attach-timeout", "attach-unconfirmed", "ptracer-prctl-failed"):
            return {"invalid-observer-receipt"}, effects, coverage
        coverage["observer"]["attach_outcome"] = outcome
        kernel_attach = (outcome == "attached" and observer["verified_tracer_pid"] > 0
                         and observer["verified_tracer_pid"] != observer["root_pid"]
                         and observer["ptracer_errno"] in (0, errno.EINVAL, errno.ENOSYS))
        if not kernel_attach:
            gaps.add("kernel-attach-unverified")
            if outcome != "attached":
                gaps.add(outcome)
        if observer.get("collector_profile") == (TOOL_PROFILE if tool_only else RULES):
            coverage["collector_profile_matches"] = True
        else:
            gaps.add("unexpected-collector-profile")
        if isinstance(observer.get("boot_id"), str) and BOOT_ID.fullmatch(observer["boot_id"]):
            coverage["trace_boot_id"] = observer["boot_id"]
        if observer.get("armed") is not True:
            gaps.add("observer-not-armed")
        elif not (0 <= observer["begin_ms"] <= observer["armed_ms"] <= observer["end_ms"]
                  and observer["armed_unix_ns"] > 0):
            gaps.add("invalid-observer-clock")
        if observer.get("expired") is not False:
            gaps.add("observer-lease-expired")
        if observer["exit"] != 0 or observer["signal"] != 0:
            gaps.add("observer-failure")
        diagnostic_bytes = read_file("diagnostics", FILE_LIMIT)
        coverage["diagnostic_bytes"] = len(diagnostic_bytes)
        diagnostic = diagnostic_bytes.decode("ascii", "replace")
        root_attach = f"strace: Process {observer['root_pid']} attached"
        attach_lines = diagnostic.splitlines()
        if not attach_lines or attach_lines[0] != root_attach or attach_lines.count(root_attach) != 1:
            gaps.add("root-attach-mismatch")
        if not re.fullmatch(r"(?:strace: Process [1-9]\d* attached\n)+", diagnostic):
            gaps.add("observer-diagnostics")
        raw = read_file("syscalls", FILE_LIMIT)
        coverage["trace_bytes"] = len(raw)
        if FILE_LIMIT in (len(raw), len(diagnostic_bytes)) or observer["file_limit_bytes"] != FILE_LIMIT:
            gaps.add("trace-file-limit")
        text = raw.decode("ascii", "strict" if tool_only else "replace")
        first = LINE.fullmatch(text.partition("\n")[0])
        last = LINE.fullmatch(text.rstrip("\n").rpartition("\n")[-1])
        for key, match in (("first_guest_event", first), ("last_guest_event", last)):
            if match:
                coverage[key] = match[2]
        parsed, effects, lineage = parse_trace(text, observer["root_pid"], reply, concrete=concrete,
                                               sentinel=sentinel, possible_writes=possible_writes, tool_only=tool_only)
        coverage.update(lineage)
        exec_at = lineage["observed_root_exec_unix" if tool_only else "initial_exec_unix"]
        root_exit_at = lineage["root_exit_unix"]
        root_elapsed = None
        if exec_at is not None and observer.get("armed") is True:
            exec_us = int(exec_at.replace(".", ""))
            # strace displays microseconds. Do not compare guest and host clocks.
            if exec_us * 1000 + 1000 < observer["armed_unix_ns"]:
                gaps.add("exec-before-observer-arm")
            if root_exit_at is not None:
                root_elapsed = int(root_exit_at.replace(".", "")) - exec_us
                if root_elapsed < -1:
                    gaps.add("root-exit-before-exec")
        if not gaps:
            coverage["trace_log_receipt"] = "received"
            if root_elapsed is not None and root_elapsed >= 0 and "ambiguous-pid-lifetime" not in parsed:
                coverage["root_exec_to_exit_us"] = root_elapsed
        if gaps.intersection({"root-attach-mismatch", "exec-before-observer-arm",
                              "root-exit-before-exec", "observer-not-armed", "kernel-attach-unverified",
                              "invalid-observer-clock", "unexpected-collector-profile"}):
            coverage["exit_comparison"] = "unknown"
            effects.clear()
        gaps.update(parsed)
    except FileNotFoundError:
        gaps.add("missing-trace")
    except (OSError, ValueError):
        gaps.add("unreadable-or-oversize-trace")
    finally:
        if call_fd is not None:
            os.close(call_fd)
    return gaps, effects, coverage


def read_identity(path):
    if path is None:
        return None
    try:
        value = json.loads(bounded_file(path, 4096))
        if isinstance(value, dict) and all(isinstance(value.get(key), dict) for key in ("before", "after")):
            return value
    except (OSError, ValueError):
        pass
    return None


def identity_status(identity, boot, sandbox, generation, binding, start, end):
    if identity is None or boot is None or type(start) is not int or type(end) is not int or end < start:
        return "unavailable"
    if identity.get("binding") != binding:
        return "mismatch"
    before, after = identity["before"], identity["after"]
    for row in (before, after):
        if (type(row.get("host_ns")) is not int or not isinstance(row.get("boot_id"), str)
                or not BOOT_ID.fullmatch(row["boot_id"])
                or not row.get("sandbox_id") or not row.get("template_id")):
            return "unavailable"
        if (row["sandbox_id"], row["template_id"], row["boot_id"]) != (sandbox, generation, boot):
            return "mismatch"
    if not 0 < before["host_ns"] <= start <= end <= after["host_ns"]:
        return "mismatch"
    return "matched-independent-observations"


def collector_status(identity, coverage, identity_result):
    if identity_result == "mismatch":
        return "mismatch"
    if identity_result != "matched-independent-observations":
        return "unavailable"
    pins = identity.get("expected_binaries")
    for name in ("strace_sha256", "launcher_sha256"):
        pin = pins.get(name) if isinstance(pins, dict) else None
        if not isinstance(pin, str) or not SHA256.fullmatch(pin):
            return "unavailable"
        for row in (identity["before"], identity["after"]):
            if not isinstance(row.get(name), str) or not SHA256.fullmatch(row[name]):
                return "unavailable"
            if row[name] != pin:
                return "mismatch"
    return "matched-staged-pins" if coverage["collector_profile_matches"] else "mismatch"


def event_lines(stream):
    total = 0
    while raw := stream.readline(FILE_LIMIT + 1):
        total += len(raw)
        if len(raw) > FILE_LIMIT or total > EVENT_LOG_LIMIT:
            raise ValueError("event log exceeds bound")
        yield raw


def numeric(value):
    return value if type(value) is int else None


def matches_freight_map(ids):
    if (not isinstance(ids, list) or len(ids) != len(FREIGHT_STEPS)
            or not all(isinstance(item, str) and CALL_ID.fullmatch(item) for item in ids)):
        return False
    mapping = "".join(f"{seq}\t{step}\t{item}\n"
                      for seq, (step, item) in enumerate(zip(FREIGHT_STEPS, ids), 1))
    return hashlib.sha256(mapping.encode("ascii")).hexdigest() == FREIGHT_MAP_SHA256


def receipts(events, root_fd, sandbox, generation, binding, fixture, identity):
    config, source, rows = None, None, {}
    for line in events:
        row = json.loads(line)
        if not isinstance(row, dict):
            raise ValueError("invalid event")
        kind = row.get("event")
        if kind == "shadow_trace_configuration":
            if config is not None:
                raise ValueError("duplicate trace configuration")
            config = row
        if kind == "replay_configuration":
            if source is not None:
                raise ValueError("duplicate replay configuration")
            source = row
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
    source_ids = config.get("source_call_ids")
    if type(count) is not int or not 1 <= count <= 15 or any(seq > count for seq in rows):
        raise ValueError("unexpected call count")
    if fixture:
        if config.get("attempt_kind") != "fixture" or config.get("trial_id") is not None or source is not None:
            raise ValueError("fixture mode requires fixture-only inputs")
    elif (config.get("attempt_kind") != "freight" or config.get("trial_id") != FREIGHT_TRIAL
          or count != len(FREIGHT_STEPS)
          or not matches_freight_map(source_ids)
          or source is None or source.get("task") != "freight-dispatch-shift"
          or source.get("trial_id") != FREIGHT_TRIAL or source.get("sandbox_id") != sandbox
          or (source.get("trajectory_sha256"), source.get("rollout_sha256")) != FREIGHT_SOURCE):
        raise ValueError("expected exact pinned Freight replay with 15 calls")
    first_unresolved, previous_group, outstanding = None, 0, {}
    for seq in range(1, count + 1):
        call = rows.get(seq, {})
        start, end = call.get("tool_dispatch", {}), call.get("tool_reply", {})
        group, exit_code = start.get("step_id"), end.get("exit_code")
        start_ns, reply_ns = start.get("monotonic_ns"), end.get("monotonic_ns")
        late = call.get("passive_process_completion")
        late_ns = late.get("monotonic_ns") if late else None
        late_exit = late.get("exit_code") if late else None
        call_id = start.get("source_call_id")
        group_bound = (type(group) is int and group > previous_group and group == end.get("step_id")
                       and (fixture or (group == FREIGHT_STEPS[seq - 1] and call_id == source_ids[seq - 1]))
                       and isinstance(call_id, str) and bool(call_id.strip())
                       and call_id == end.get("source_call_id"))
        interval_bound = type(start_ns) is int and type(reply_ns) is int and reply_ns >= start_ns > 0
        completed = (
            group_bound and interval_bound and end.get("native_error") is None
            and type(exit_code) is int and exit_code == -1 and late
            and late.get("status_basis") == "guest_stream_returned"
            and late.get("source_call_id") == call_id
            and type(late_ns) is int and late_ns > reply_ns
            and type(late_exit) is int and late_exit >= 0
        )
        terminal_exit = late_exit if completed else (
            exit_code if group_bound and interval_bound and end.get("native_error") is None
            and type(exit_code) is int and exit_code >= 0 else None
        )
        gaps, effects, coverage = observe(root_fd, seq, f"{binding}:{seq}", terminal_exit)
        if not group_bound:
            gaps.add("unconfirmed-tool-group")
        else:
            previous_group = group
        elapsed = None
        if interval_bound:
            elapsed = reply_ns - start_ns
        pending_at_dispatch = [pid for pid, until in outstanding.items()
                               if until is None or type(start_ns) is not int or until > start_ns]
        if type(exit_code) is int and exit_code == -1:
            gaps.add("running-at-first-reply")
            outstanding[seq] = late_ns if completed else None
            if not completed:
                gaps.add("unconfirmed-passive-completion")
        elif terminal_exit is None:
            gaps.add("unconfirmed-terminal-tool-reply")
            if start:
                outstanding[seq] = None
        elif late:
            gaps.add("unexpected-passive-completion")
        identity_result = identity_status(
            identity, coverage["trace_boot_id"], sandbox, generation, binding, start_ns,
            late_ns if completed else reply_ns if terminal_exit is not None else None,
        )
        if identity_result != "matched-independent-observations":
            gaps.add("identity-evidence-" + identity_result)
        collector_result = collector_status(identity, coverage, identity_result)
        if collector_result != "matched-staged-pins":
            gaps.add("collector-pins-" + collector_result)
        pending_at_reply = [pid for pid, until in outstanding.items()
                            if until is None or type(reply_ns) is not int or until > reply_ns]
        if pending_at_dispatch or any(pid != seq for pid in pending_at_reply):
            gaps.add("previous-tool-still-active")
        reason = next((reason for reason in (
            "attach-denied", "attach-timeout", "ptracer-prctl-failed", "attach-unconfirmed", "missing-trace",
        ) if reason in gaps), min(gaps, default="interior-event-completeness-unverified"))
        if first_unresolved is None:
            first_unresolved = {"sequence": seq, "reason": reason}
        yield {
            "rules": RULES, "requested_identity": {"sandbox_id": sandbox, "generation": generation},
            "identity": {"status": identity_result, "collector_binaries": collector_result},
            "trial_id": config.get("trial_id"), "binding": binding,
            "attempt_kind": config["attempt_kind"], "sequence": seq, "group": numeric(group),
            "scope": "fixture-process-and-descendants" if fixture else "runc-and-descendants",
            "candidate": False, "reuse_authorized": False, "pause_permission": "unknown",
            "call_effect": "possible-effect" if effects else "unknown",
            "first_unresolved": first_unresolved, "call_reason": reason,
            "coverage_gaps": sorted(gaps.union(SCOPE_GAPS if not fixture else SCOPE_GAPS[1:])),
            "possible_effects": dict(effects),
            "dispatch_host_ns": numeric(start_ns), "dispatch_to_reply_ns": elapsed, "coverage": coverage,
            "first_reply": {"host_ns": numeric(reply_ns), "exit_code": numeric(exit_code)},
            "passive_completion": {
                "host_ns": numeric(late_ns), "exit_code": numeric(late_exit),
                "status": late["status_basis"] if late.get("status_basis") in (
                    "guest_stream_returned", "still_running_at_session_end", "completion_unverified") else "unknown",
                "after_first_reply_ns": late_ns - reply_ns if completed else None,
            } if late else None,
            "pending_at_dispatch": pending_at_dispatch, "pending_at_first_reply": pending_at_reply,
            "source_exit_code": numeric(end.get("expected_exit_code")),
            "source_output_comparison": end["output_comparison"] if end.get("output_comparison") in (
                "source_truncated", "matched_ignoring_trailing_newlines", "differed", "interleaving_unavailable",
            ) else None,
        }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("events", type=Path)
    parser.add_argument("recovered_trace_root", type=Path)
    parser.add_argument("sandbox")
    parser.add_argument("generation")
    parser.add_argument("binding")
    parser.add_argument("--fixture", action="store_true")
    parser.add_argument("--identity-evidence", type=Path)
    args = parser.parse_args()
    if not SHA256.fullmatch(args.binding) or not LABEL.fullmatch(args.sandbox) or not LABEL.fullmatch(args.generation):
        parser.error("invalid sandbox, generation or attempt binding format")
    root_fd = None
    try:
        root_fd = os.open(args.recovered_trace_root, DIRECTORY_FLAGS)
        with open_regular(args.events, EVENT_LOG_LIMIT) as stream:
            for receipt in receipts(event_lines(stream), root_fd, args.sandbox,
                                    args.generation, args.binding, args.fixture,
                                    read_identity(args.identity_evidence)):
                print(json.dumps(receipt, sort_keys=True))
    except (OSError, ValueError, TypeError, KeyError):
        parser.exit(2, "Invalid shadow input; no qualified Freight observation.\n")
    finally:
        if root_fd is not None:
            os.close(root_fd)


if __name__ == "__main__":
    main()
