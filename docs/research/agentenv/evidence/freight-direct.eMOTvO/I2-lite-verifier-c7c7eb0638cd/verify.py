"""Verify F1A framing and task evidence. This module does not authorize skip.

I2-lite copy of the kit verifier (SHA-256 3648b2e3...). One change: the tokenizer accepts the
strace arrow "value => returned value" as a plain token, only where a value ended and a returned
value starts. Every framing, pairing, delimiter and result check is as strict as before.
"""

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
SIGNAL = re.compile(rb"--- SIG[A-Z0-9_]+ \{.*\} ---")
CALL = re.compile(rb"([a-zA-Z0-9_]+)\(")
RESUME = re.compile(rb"<\.\.\. ([a-zA-Z0-9_]+) resumed>")
UNFINISHED = b" <unfinished ...>"
# Socket descriptions can contain an arrow inside an FD annotation.
ANGLE_TEXT = rb"(?:->|-(?!>)|[^<>-])"
ANGLE = rb"<(?:" + ANGLE_TEXT + rb"|<" + ANGLE_TEXT + rb"*>)+>"
TOKEN = re.compile(rb'"(?:[^"\\]|\\.)*"|/\*.*?\*/|/\*|=>|' + ANGLE + rb'|[()[\]{},"<>]')
STRING_OR_COMMENT = re.compile(rb'"(?:[^"\\]|\\.)*"|/\*.*?\*/')
CLOSERS = {b"(": b")", b"[": b"]", b"{": b"}"}
RESULT = re.compile(
    rb"[ \t]+=[ \t]+(?:"
    rb"\?(?: <unavailable>| ERESTART(?:SYS(?: \(To be restarted if SA_RESTART is set\))?"
    rb"|NOINTR(?: \(To be restarted\))?|NOHAND(?: \(To be restarted if no handler\))?"
    rb"|_RESTARTBLOCK(?: \(Interrupted by signal\))?))?"
    rb"|(?:-?\d+|0x[0-9a-f]+)(?:" + ANGLE + rb")?(?: (?:[A-Z][A-Z0-9_]+ )?(?P<annotation>\(.+\)))?)"
)


def delimiter_end(body, start, *, arguments=False):
    """Return the end of a group after its opening parenthesis, or None if still open."""
    # Blank comments, not strings: offsets stay valid and the arrow check sees only values.
    scan = STRING_OR_COMMENT.sub(lambda m: m[0] if m[0][:1] == b'"' else b" " * len(m[0]), body)
    stack, arg = [b")"], start
    for token in TOKEN.finditer(scan, start):
        text = token[0]
        if text == b"=>":
            # strace prints "value => returned value" for an in/out struct, pointer or buffer length:
            # clone3({...} => {parent_tid=[375]}, 88) and getsockname(..., [128 => 16]).
            # Accept it only where a value ended and a returned value starts. An empty tail is an
            # unfinished entry; the caller already handles that case.
            before, after = scan[:token.start()].rstrip(), scan[token.end():].lstrip()
            if (not before or before[-1:] in (b",", b"(", b"[", b"{") or before.endswith(b"=>")
                    or after[:1] in (b",", b")", b"]", b"}", b">") or after.startswith(b"=>")):
                raise ValueError("Malformed syscall delimiter")
            continue
        if text in CLOSERS:
            stack.append(CLOSERS[text])
        elif arguments and text == b"," and len(stack) == 1:
            if not body[arg:token.start()].strip():
                raise ValueError("Empty syscall argument")
            arg = token.end()
        elif text in (b")", b"]", b"}"):
            if text != stack.pop():
                raise ValueError("Unbalanced syscall delimiters")
            if not stack:
                if arg != start and not body[arg:token.start()].strip():
                    raise ValueError("Empty syscall argument")
                return token.end()
        elif text in (b'"', b"<", b">", b"/*"):
            raise ValueError("Malformed syscall delimiter")
    return None


def complete_call(body, start):
    end = delimiter_end(body, start, arguments=True)
    if end is None or not (result := RESULT.fullmatch(body, end)):
        return False
    annotation = result.start("annotation")
    return annotation == -1 or delimiter_end(body, annotation + 1) == len(body)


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

    seen, ended, pending = set(), set(), {}
    for line in trace.splitlines(keepends=True):
        row = ROW.fullmatch(line)
        if not row or row[1] in ended:
            raise ValueError("Malformed row or ambiguous task lifetime")
        pid, body = row.groups()
        seen.add(pid)
        if body.startswith(b"+++"):
            if not TERMINAL.fullmatch(body):
                raise ValueError("Non-normal task terminal")
            if pid in pending:
                raise ValueError("Unfinished syscall at task terminal")
            ended.add(pid)
            continue
        if SIGNAL.fullmatch(body):
            continue
        if resume := RESUME.match(body):
            entry = pending.pop(pid, None)
            suffix = body[resume.end():]
            if entry is None or not entry.startswith(resume[1] + b"("):
                raise ValueError("Unmatched syscall resume")
            if not suffix.strip():
                raise ValueError("Empty syscall resume")
            body = entry + suffix
        elif pid in pending:
            raise ValueError("New syscall before resume")
        elif body.endswith(UNFINISHED) and (head := CALL.match(body)):
            entry = body.removesuffix(UNFINISHED)
            if delimiter_end(entry, head.end(), arguments=True) is not None:
                raise ValueError("Closed syscall arguments before unfinished marker")
            pending[pid] = entry
            continue
        head = CALL.match(body)
        if not head or not complete_call(body, head.end()):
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
