"""Compare cancellation at the original process and direct tracer CLI seam."""

import os
from pathlib import Path
import select
import signal
import subprocess
import sys
import tempfile


FIXTURE = """
import os
import signal
import time

def stop(_signum, _frame):
    os.write(1, b'term\\x00out\\n')
    os.write(2, b'term\\x00err\\n')
    raise SystemExit(42)

signal.signal(signal.SIGTERM, stop)
os.write(1, b'ready\\n')
time.sleep(1)
with open("progress", "wb") as marker:
    marker.write(b"tool continued\\n")
raise SystemExit(23)
"""


def run(tracer, mode, cut):
    with tempfile.TemporaryDirectory(prefix="f1a-cancel-", dir="/tmp/opencode") as directory:
        trace = Path(directory) / "syscalls"
        tool = [sys.executable, "-I", "-c", FIXTURE]
        argv = tool if mode is None else [tracer, "-f", "-q", *mode, "-o", str(trace), "--", *tool]
        with subprocess.Popen(argv, cwd=directory, stdin=subprocess.DEVNULL,
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE) as proc:
            try:
                assert select.select([proc.stdout], [], [], 3)[0], "Missing ready marker"
                ready = os.read(proc.stdout.fileno(), len(b"ready\n"))
                assert ready == b"ready\n", "Invalid ready marker"
                proc.send_signal(cut)
                stdout, stderr = proc.communicate(timeout=4)
            except BaseException:
                proc.kill()
                proc.communicate(timeout=4)
                raise
        text = trace.read_bytes() if trace.exists() else b""
        return ((proc.returncode, stdout, stderr), b"+++ exited with 42 +++" in text,
                (Path(directory) / "progress").exists())


if __name__ == "__main__":
    tracer = str(Path(sys.argv[1]).resolve())
    stock, _, progress = run(tracer, None, signal.SIGTERM)
    assert stock == (42, b"term\x00out\n", b"term\x00err\n"), stock
    assert not progress
    for label, mode in (("default", []), ("-I 2", ["-I", "2"]), ("-I 1", ["-I", "1"])):
        result, terminal, progress = run(tracer, mode, signal.SIGTERM)
        print(f"TERM {label}: stock={stock[0]}, direct={result[0]}, "
              f"streams_match={result[1:] == stock[1:]}, root_exit_42_in_trace={terminal}, "
              f"continued={progress}")
        assert result != stock, f"{label}: cancellation matches; reassess the blocker"

    stock, _, stock_progress = run(tracer, None, signal.SIGKILL)
    direct, _, direct_progress = run(tracer, ["-I", "2"], signal.SIGKILL)
    assert stock == (-9, b"", b""), stock
    assert direct == (-9, b"", b""), direct
    print(f"KILL -I 2: stock={stock[0]}, direct={direct[0]}, "
          f"stock_continued={stock_progress}, direct_continued={direct_progress}")
    assert not stock_progress and direct_progress
