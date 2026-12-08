#!/usr/bin/env python3
"""F1C-vmm-holder.py: held lifetime handle of addendum B2. Read-only.

Usage: F1C-vmm-holder.py PID START_TICKS FILE

Open os.pidfd_open on PID. Refuse when PID is gone or is not a thread group
leader. Refuse when field 22 of /proc/PID/stat is not START_TICKS (PID reuse).
Print "held <pid> <start ticks> <monotonic_ns>" and append it to FILE. Then
poll the pidfd with no timeout. When poll reports POLLIN, the task has exited:
write "exited <monotonic_ns>" to FILE and print it. No signal. No wait.

Actor: the operator, unprivileged. Python 3.9 or later. Standard library only.
"""

import os
import select
import sys
import time


def start_ticks(pid):
    """Field 22 of /proc/PID/stat. The comm field can hold spaces or ')'.
    Same rule as host_sample.py:96-99."""
    with open("/proc/%d/stat" % pid, "rb") as stream:
        fields = stream.read().rsplit(b")", 1)[1].split()
    return int(fields[19])


def emit(path, line):
    with open(path, "a") as stream:
        stream.write(line + "\n")
    print(line, flush=True)


def main(argv):
    if len(argv) != 4:
        sys.exit("usage: F1C-vmm-holder.py PID START_TICKS FILE")
    try:
        pid, want = int(argv[1]), int(argv[2])
    except ValueError:
        sys.exit("refused: PID and START_TICKS must be integers")
    if pid <= 0:
        sys.exit("refused: PID must be positive")
    try:
        fd = os.pidfd_open(pid)
    except OSError as error:
        sys.exit("refused: pidfd_open: %s" % error.strerror)
    try:
        got = start_ticks(pid)
    except OSError:
        os.close(fd)
        sys.exit("refused: task gone before its start ticks were read")
    if got != want:
        os.close(fd)
        sys.exit("refused: start ticks %d differ from %d" % (got, want))
    held = time.monotonic_ns()
    emit(argv[3], "held %d %d %d" % (pid, got, held))
    poller = select.poll()
    poller.register(fd, select.POLLIN)
    events = poller.poll()
    os.close(fd)
    if not events or not events[0][1] & select.POLLIN:
        sys.exit("refused: poll gave no POLLIN: %r" % (events,))
    exited = time.monotonic_ns()
    emit(argv[3], "exited %d" % exited)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
