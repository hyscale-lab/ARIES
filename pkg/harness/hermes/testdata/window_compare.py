"""Compare the line window of the ARIES Hermes plugin with the legacy ReadLines
of the bridge, on the real bridge. The Go test writes the fixtures into the
sandbox and passes their directory. The script prints one summary line of the
comparisons, one COST line for each large file, the line of the deadline case,
and WINDOW_COMPARE_OK at the end."""
import importlib
import json
import sys
import time

from hermes_cli.plugins import discover_plugins
discover_plugins()
from tools.file_tools import _get_file_ops
from tools.tool_output_limits import get_max_line_length

ops = _get_file_ops("window-compare")
# The bindings are those of the loaded plugin package. The plugin no longer
# imports the legacy bindings, so the control imports them itself.
plugin = sys.modules[type(ops).__module__]
sandbox_pb2 = importlib.import_module(plugin.__name__ + ".sandbox_pb2")
sandbox_pb2_grpc = importlib.import_module(plugin.__name__ + ".sandbox_pb2_grpc")
transfer_pb2_grpc = plugin.transfer_pb2_grpc
legacy = sandbox_pb2_grpc.SandboxStub(ops.env._connect())
root = sys.argv[1]
clamp = 4 * get_max_line_length() + 1
# sent counts the chunk bytes that the plugin receives from FileTransfer.ReadFile.
# The generated stub binds its calls in __init__, so the counter wraps that.
class Counted:
    """A ReadFile call that counts its chunk bytes and keeps cancel()."""

    def __init__(self, call):
        self.call = call

    def __iter__(self):
        for message in self.call:
            if message.WhichOneof("part") == "chunk":
                sent["bytes"] += len(message.chunk)
            yield message

    def cancel(self):
        self.call.cancel()


sent = {"bytes": 0}
stub_init = transfer_pb2_grpc.FileTransferStub.__init__


def counting_init(self, channel):
    stub_init(self, channel)
    read_file = self.ReadFile
    self.ReadFile = lambda request, **options: Counted(read_file(request, **options))


transfer_pb2_grpc.FileTransferStub.__init__ = counting_init


def old(path, first, count, cut):
    """The legacy ReadLines: the window and its summary."""
    window, size = b"", 0
    for message in legacy.ReadLines(sandbox_pb2.ReadLinesRequest(path=path, first_line=first, max_lines=count, max_line_bytes=cut)):
        if message.WhichOneof("part") == "chunk":
            window, size = window + message.chunk, size + len(message.chunk)
        else:
            summary = message.summary
    return window, {"total_lines": summary.total_lines, "more": summary.more, "ends_with_newline": summary.ends_with_newline, "size": summary.size}, size


def new(path, first, count, cut):
    """The line window of the plugin over the streamed read."""
    proc = ops._file("lines", "--first", str(first), "--max", str(count), "--max-line-bytes", str(cut), path)
    return proc.stdout, json.loads(proc.stderr), sent["bytes"]


def run(call, path, *arguments):
    """The result of one call and its time in ms. sent["bytes"] then holds the
    chunk bytes that the plugin received."""
    sent["bytes"], started = 0, time.monotonic()
    result = call(path, *arguments)
    return result, (time.monotonic() - started) * 1000


fixtures = ["lf", "nolf", "blank-tail", "blank", "empty", "crlf", "mixed", "cr", "cr-lf", "bom", "utf8",
            "huge-line", "long-chunk", "straddle", "many"]
# (1, 1) puts the start of a chunk inside the last line of the window on long-chunk.
windows = [(1, 2000, clamp), (2, 1, clamp), (1, 2, clamp), (3, 5, clamp), (5999, 5, clamp), (6000, 10, clamp),
           (1, 2000, 0), (1, 3, 5), (3000, 7, 40), (1, 1, clamp)]
equal, legacy_calls = 0, 0
for name in fixtures:
    for first, count, cut in windows:
        (old_window, old_summary, _), _ = run(old, f"{root}/{name}.txt", first, count, cut)
        legacy_calls += 1
        (new_window, new_summary, _), _ = run(new, f"{root}/{name}.txt", first, count, cut)
        if old_window == new_window and old_summary == new_summary:
            equal += 1
        else:
            print(f"DIFF {name} {first} {count} {cut} old={old_window[:80]!r} {old_summary} new={new_window[:80]!r} {new_summary}")
print(f"WINDOWS {equal} of {len(fixtures) * len(windows)} equal, clamp {clamp}")

# The cost of the window. The legacy ReadLines sent only the window; the
# plugin reads the whole file, because total_lines needs all lines. Each
# number is the best of three runs.
RUNS = 3
for name in ("one-mib", "64-mib"):
    path = f"{root}/{name}.txt"
    old_runs, new_runs = [], []
    for _ in range(RUNS):
        (old_result, old_ms) = run(old, path, 1, 2000, clamp)
        legacy_calls += 1
        old_runs.append((old_result[2], old_ms))
        _, new_ms = run(lambda p: ops.read_file(p), path)
        new_runs.append((sent["bytes"], new_ms))
    old_bytes, old_ms = min(old_runs)
    new_bytes, new_ms = min(new_runs)
    print(f"COST {name} legacy_read_lines_bytes={old_bytes} legacy_ms={old_ms:.0f} read_file_bytes={new_bytes} read_file_ms={new_ms:.0f}")
_, whole_ms = run(lambda p: ops._file("read", p).stdout, f"{root}/64-mib.txt")
print(f"COST 64-mib whole_read_bytes={sent['bytes']} whole_read_ms={whole_ms:.0f}")
# The audit must hold one legacy read for each call of the control.
print(f"LEGACY_CALLS {legacy_calls}")

# A deadline ends the call of Hermes. The plugin must cancel the stream; the
# bridge then records the call as canceled. The deadline is 0.1 s: one third
# of the factor of the plugin, so that the text of the timeout is exact.
ops.env.timeout = 1 / 30
try:
    ops._file("read", f"{root}/64-mib.txt")
except RuntimeError as error:
    print(f"DEADLINE {error}")
else:
    print("DEADLINE none")
ops.env.timeout = 120
print("WINDOW_COMPARE_OK")
