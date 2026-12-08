"""Verify F1A framing and task evidence. This module does not authorize skip."""

import hashlib
import os
import re
import stat
import sys
from pathlib import Path


STREAM_LIMIT = 8 << 20
RECEIPT = re.compile(
    rb"F1A1 ([0-9a-f]{64}) (0|[1-9][0-9]{0,17}) (0|[1-9][0-9]{0,17}) "
    rb"([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})\n"
    rb"fork ([1-9]\d{0,9}) ([1-9]\d{0,19}) ([1-9]\d{0,9}) ([1-9]\d{0,19})\n"
    rb"exec 263551 0 ([1-9]\d{0,7})\n"  # (PTRACE_EVENT_EXEC << 16) | SIGTRAP wait stop.
    rb"terminal (0|[1-9]\d{0,4}) ([1-9]\d{0,7}) ([1-9]\d{0,7})\n"
    rb"drain 1 0 1 ([1-9]\d{0,7}) (0|[1-9]\d{0,7}) 0 0\n"
)
ROW = re.compile(rb"([1-9]\d{0,9}) +\d+\.\d{6} ([\t -~]+)\n")
TERMINAL = re.compile(rb"\+\+\+ exited with (0|[1-9]\d{0,2}) \+\+\+")
BODY = re.compile(rb"(?:[a-zA-Z0-9_]+\(|<\.\.\. [a-zA-Z0-9_]+ resumed>|--- SIG)")


def bounded(path, limit):
    fd = os.open(path, os.O_RDONLY | os.O_NONBLOCK | os.O_NOFOLLOW)
    with os.fdopen(fd, "rb") as stream:
        if not stat.S_ISREG(os.fstat(fd).st_mode):
            raise ValueError(f"{path.name} is not a regular file")
        data = stream.read(limit + 1)
    if len(data) > limit:
        raise ValueError(f"{path.name} exceeds its limit")
    return data


def qualify(call, identity, executable, normal_exit):
    """Require independent normal exit; pass None on cancellation, timeout, or no reply."""
    if type(normal_exit) is not int or not 0 <= normal_exit <= 255:
        raise ValueError("No independent normal exit")
    try:
        receipt = bounded(call / "receipt", 16 << 10)
        match = RECEIPT.fullmatch(receipt)
        if not match:
            raise ValueError("Invalid receipt or incomplete capture")
        nonce, seq, generation, boot = match.groups()[:4]
        if (nonce.decode(), int(seq), int(generation), boot.decode()) != identity:
            raise ValueError("Wrong call identity")
        tracer, tracer_ticks, root, root_ticks, exec_end, status, term_start, term_end, trace_size, diag_size = (
            int(field) for field in match.groups()[4:]
        )
        trace = bounded(call / "syscalls", STREAM_LIMIT)
        diag = bounded(call / "diagnostics", STREAM_LIMIT)
    except OSError as error:
        raise ValueError("Missing or unreadable evidence") from error
    if len(trace) != trace_size or len(diag) != diag_size or diag:
        raise ValueError("Lost evidence or tracer diagnostics")
    if not (tracer != root and tracer_ticks <= root_ticks and status == normal_exit << 8
            and 0 < exec_end < term_start < term_end <= trace_size):
        raise ValueError("Invalid task lifetime or terminal status")

    initial = ROW.fullmatch(trace[:exec_end])
    target = rb'execve\("' + re.escape(os.fsencode(executable)) + rb'", [^\n]+\) += 0'
    if not initial or int(initial[1]) != root or not re.fullmatch(target, initial[2]):
        raise ValueError("Initial kernel exec does not match its syscall record")
    terminal = ROW.fullmatch(trace[term_start:term_end])
    if not terminal or trace[term_start - 1] != 10 or int(terminal[1]) != root or (
        terminal[2] != f"+++ exited with {normal_exit} +++".encode()
    ):
        raise ValueError("Root terminal does not match its syscall-stream record")

    seen, ended = set(), set()
    for line in trace.splitlines(keepends=True):
        row = ROW.fullmatch(line)
        if not row or row[1] in ended:
            raise ValueError("Malformed row or ambiguous task lifetime")
        seen.add(row[1])
        if row[2].startswith(b"+++"):
            if not TERMINAL.fullmatch(row[2]):
                raise ValueError("Non-normal task terminal")
            ended.add(row[1])
        elif not BODY.match(row[2]):
            raise ValueError("Malformed syscall-stream record")
    if seen != ended:
        raise ValueError("Missing task terminal")
    return {
        "tracer": (tracer, tracer_ticks),
        "root": (root, root_ticks),
        "exit": normal_exit,
        "drained": True,
        "files": {name: {"bytes": len(data), "sha256": hashlib.sha256(data).hexdigest()}
                  for name, data in (("syscalls", trace), ("diagnostics", diag), ("receipt", receipt))},
    }


if __name__ == "__main__":
    import json

    call, nonce, seq, generation, boot, executable, status = sys.argv[1:]
    try:
        print(json.dumps(qualify(Path(call), (nonce, int(seq), int(generation), boot),
                                 executable, int(status) if status != "none" else None)))
    except ValueError as error:
        sys.exit(str(error))
