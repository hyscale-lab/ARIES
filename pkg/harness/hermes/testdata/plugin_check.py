"""Check the ARIES plugin against a local gRPC bridge in the Hermes image."""
import importlib.util
import json
import os
import signal
import sys
import time

spec = importlib.util.spec_from_file_location("aries_plugin", "/plugin/__init__.py")
plugin = importlib.util.module_from_spec(spec)
sys.modules[spec.name] = plugin
spec.loader.exec_module(plugin)
from fake_aries_grpc import CHUNK_BYTES, start
sandbox, server, target = start()
os.environ.pop("ARIES_GRPC_TARGET", None)


class Context:
    def __init__(self, target=None):
        self.target = target

    def get_config(self, key, default=None):
        assert key == "grpc_target", key
        return self.target if self.target is not None else default

    def register_terminal_environment_provider(self, provider):
        self.provider = provider


context = Context(target)
plugin.register(context)
os.makedirs("/work/sub", exist_ok=True)
env = context.provider.create_environment(cwd="/work", timeout=30)
assert env.cwd == "/work", env.cwd
assert context.provider.is_available()
loaded_grpc = plugin.grpc
plugin.grpc = None
assert not context.provider.is_available()
plugin.grpc = loaded_grpc
from tools.environments.base import _ThreadedProcessHandle
handle = env._run_bash("printf ported", stdin_data="input")
assert isinstance(handle, _ThreadedProcessHandle), type(handle)
assert handle.wait(10) == 0, handle.stdout.read()
assert handle.stdout.read() == "ported"
channel = env._channel
assert channel is not None

# The seam's own wiring is proven against the real bridge in
# TestPluginRunsHermesToolsThroughTheGRPCBridge; here the adapter is taken
# from the environment the way the seam takes it.
ops = env.get_file_operations()
assert type(ops).__name__ == "AriesFileOperations", type(ops)

executed = []
original = env.execute
env.execute = lambda command, *a, **k: executed.append(command) or original(command, *a, **k)


def fresh():
    executed.clear()
    sandbox.calls.clear()


# write_file: the bytes land through FileTransfer.WriteFiles, as one header,
# chunks of 64 KiB and one end frame, not through the atomic-write script.
fresh()
result = ops.write_file("/work/sub/a.txt", "one\ntwo\nthree")
assert result.error is None, result
assert open("/work/sub/a.txt", "rb").read() == b"one\ntwo\nthree"
assert env._channel is channel
assert [call for call in sandbox.calls if call[0] == "write"] == [("write", None, {"path": "/work/sub/a.txt", "size": len(b"one\ntwo\nthree")})], sandbox.calls
assert sandbox.write_frames == ["header", "chunk", "end"], sandbox.write_frames
# A new file has mode 0644. A replaced file keeps its mode, the setuid bit included.
assert ops.write_file("/work/mode.txt", "one\n").error is None
mode = lambda: os.stat("/work/mode.txt").st_mode & 0o7777
assert mode() == 0o644, oct(mode())
os.chmod("/work/mode.txt", 0o4640)
assert ops.write_file("/work/mode.txt", "two\n").error is None and mode() == 0o4640, oct(mode())
assert not any("mktemp" in command or "cat >" in command for command in executed), executed

# A BOM and CRLF line endings survive a rewrite, decided from typed probes.
open("/work/bom.txt", "wb").write(b"\xef\xbb\xbfa\r\nb\r\n")
result = ops.write_file("/work/bom.txt", "x\ny\n")
assert result.error is None, result
assert open("/work/bom.txt", "rb").read() == b"\xef\xbb\xbfx\r\ny\r\n", open("/work/bom.txt", "rb").read()

# Reads must match stock Hermes exactly: ShellFileOperations over a local
# environment on the same files is the oracle.
from tools.environments.local import LocalEnvironment  # noqa: E402
from tools.file_operations import ShellFileOperations  # noqa: E402
stock = ShellFileOperations(LocalEnvironment(cwd="/work"), cwd="/work")
READ_LIMIT = 2000
samples = {
    "/work/lf.txt": b"one\ntwo\nthree\n",
    "/work/nolf.txt": b"one\ntwo\nthree",
    "/work/blank-tail.txt": b"a\n\n\n",
    "/work/blank.txt": b"\n\n",
    "/work/empty.txt": b"",
    "/work/crlf.txt": b"a\r\nb\r\n",
    "/work/mixed.txt": b"a\r\nb\nc\r\n",
    "/work/cr.txt": b"a\rb\rc\n",
    "/work/bom-read.txt": b"\xef\xbb\xbfhead\nbody\n",
    "/work/long.txt": ("x" * 5000 + "\nshort\n").encode(),
    # One line of 20000 bytes, more than the clamp of the window.
    "/work/huge-line.txt": b"y" * 20000 + b"\nend\n",
    # One line of three chunks, so that the clamp of the window acts on a
    # line that crosses the boundary of two chunks.
    "/work/long-chunk.txt": b"y" * (3 * CHUNK_BYTES) + b"\nend\n",
    "/work/utf8.txt": "h\u00e9llo w\u00f6rld \u00fcn\u00efcode\nsecond \u2713\n".encode(),
    "/work/invalid-utf8.txt": b"caf\xe9\nok\n",
    # More lines than the limit of read_file.
    "/work/many.txt": b"".join(f"line {i}\n".encode() for i in range(3 * READ_LIMIT)),
}
# (1, 1) puts the start of a chunk inside the last line of the window on the line of three chunks.
WINDOWS = [(1, 2000), (2, 1), (1, 2), (3, 5), (9, 3), (2000, 2000), (2999, 5), (5999, 5), (6000, 10), (1, 1)]
for name, data in samples.items():
    open(name, "wb").write(data)
for name in list(samples) + ["/work/sub", "/work/missing.txt", "/"]:
    for window in [(1, 2000), (2, 1), (1, 2), (3, 5), (9, 3), (2000, 2000), (5999, 5)]:
        fresh()
        mine, theirs = ops.read_file(name, *window).to_dict(), stock.read_file(name, *window).to_dict()
        assert mine == theirs, (name, window, mine, theirs)
        # The suggestions for a missing file and the UTF-16 rescue of a
        # binary file run on the shell, as before.
        assert executed == [] or name in ("/work/missing.txt", "/work/invalid-utf8.txt"), (name, executed)
    assert ops.read_file_raw(name).to_dict() == stock.read_file_raw(name).to_dict(), name


def legacy_window(data, first, count, clamp):
    """The line rule as a plain reference, over the whole file: it was the rule
    of the ReadLines call that the bridge removed. The window is lines first
    to first + count - 1, the body of each cut at clamp bytes and followed by
    its newline. total_lines counts the newline bytes, so a last line without
    a newline is not in the total."""
    parts = data.split(b"\n")
    lines = [part + b"\n" for part in parts[:-1]] + ([parts[-1]] if parts[-1] else [])
    window = b""
    for number, line in enumerate(lines, start=1):
        if first <= number < first + count:
            body, newline = (line[:-1], b"\n") if line.endswith(b"\n") else (line, b"")
            window += body[:clamp] + newline if clamp else body + newline
    total = data.count(b"\n")
    return window, {"total_lines": total, "ends_with_newline": data.endswith(b"\n"), "more": total - first >= count}


# The plugin computes the line window over a streamed read. The reference is
# the line rule above for the same file and the same arguments.
from tools.tool_output_limits import get_max_line_length  # noqa: E402
clamp = 4 * get_max_line_length() + 1
assert clamp < 20000, clamp
for name, data in samples.items():
    for first, count in WINDOWS:
        for cut in (clamp, 0):
            proc = ops._file("lines", "--first", str(first), "--max", str(count), "--max-line-bytes", str(cut), name)
            window, summary = legacy_window(data, first, count, cut)
            assert proc.stdout == window, (name, first, count, cut, proc.stdout, window)
            assert json.loads(proc.stderr) == {**summary, "size": len(data)}, (name, first, count, cut, proc.stderr, summary)
# The line window of the plugin against the golden file. That file holds what
# the legacy ReadLines call of the real bridge answered on Docker for these 15
# files and 150 windows, before that call left the bridge. The fixtures are the
# fixture scripts of that run, as code; the fake holds them where the real
# bridge held them. A record with "bytes" expects that byte range of the file.
# A record with "content" expects that text: a cut made a window that is not a
# byte range of the file.
# To make the file again: check out 12d92091. In its window_compare.py, print
# one JSON object per window of the legacy ReadLines, in the order of the run,
# with the keys in the order of this file. Run there
# TestPluginLineWindowEqualsLegacyReadLinesOnDocker and keep the lines. A window
# that occurs in its file is "bytes", its first occurrence. Any other window is
# "content", the window as UTF-8.
WINDOW_ROOT = "/work/c2"
# The lines of straddle.txt are 0 to 96 bytes longer each 97 lines, so that the
# lines cross the chunks of 64 KiB at each length.
STRADDLE_CYCLE = 97
window_fixtures = {
    "lf.txt": samples["/work/lf.txt"],
    "nolf.txt": samples["/work/nolf.txt"],
    "blank-tail.txt": samples["/work/blank-tail.txt"],
    "blank.txt": samples["/work/blank.txt"],
    "empty.txt": samples["/work/empty.txt"],
    "crlf.txt": samples["/work/crlf.txt"],
    "mixed.txt": samples["/work/mixed.txt"],
    "cr.txt": samples["/work/cr.txt"],
    "cr-lf.txt": b"a\rb\n",
    "bom.txt": samples["/work/bom-read.txt"],
    "utf8.txt": samples["/work/utf8.txt"],
    "huge-line.txt": samples["/work/huge-line.txt"],
    "long-chunk.txt": samples["/work/long-chunk.txt"],
    "many.txt": b"0123456789\n" * (3 * READ_LIMIT),
    "straddle.txt": "".join(f"{i}{'x' * (i % STRADDLE_CYCLE)}\n" for i in range(3 * READ_LIMIT)).encode(),
}
# (first line, line count, cut in bytes) of each window of that run.
window_arguments = {(1, 2000, clamp), (2, 1, clamp), (1, 2, clamp), (3, 5, clamp), (5999, 5, clamp), (6000, 10, clamp),
                    (1, 2000, 0), (1, 3, 5), (3000, 7, 40), (1, 1, clamp)}
os.makedirs(WINDOW_ROOT, exist_ok=True)
for name, data in window_fixtures.items():
    with open(f"{WINDOW_ROOT}/{name}", "wb") as fixture:
        fixture.write(data)
golden_path = os.path.join(os.path.dirname(os.path.abspath(__file__)), "read_lines_windows.jsonl")
with open(golden_path, encoding="utf-8") as source:
    golden = [json.loads(line) for line in source if line.strip()]
assert len(golden) == len(window_fixtures) * len(window_arguments), len(golden)
assert {(r["path"], r["first_line"], r["max_lines"], r["max_line_bytes"]) for r in golden} == {
    (f"{WINDOW_ROOT}/{name}", first, count, cut) for name in window_fixtures for first, count, cut in window_arguments}, "golden file coverage"
for record in golden:
    where = (record["path"], record["first_line"], record["max_lines"], record["max_line_bytes"])
    assert ("bytes" in record) != ("content" in record), where
    proc = ops._file("lines", "--first", str(record["first_line"]), "--max", str(record["max_lines"]), "--max-line-bytes", str(record["max_line_bytes"]), record["path"])
    if "bytes" in record:
        start, end = record["bytes"]
        expected = window_fixtures[os.path.basename(record["path"])][start:end]
    else:
        expected = record["content"].encode("utf-8")
    assert proc.stdout == expected, (where, proc.stdout[:80], expected[:80])
    assert json.loads(proc.stderr) == {key: record[key] for key in ("total_lines", "more", "ends_with_newline", "size")}, (where, proc.stderr)

# One read_file of a text file is a stat, a ranged read of the first 1000
# bytes, and a streamed read of the whole file for the window.
fresh()
ops.read_file("/work/lf.txt")
assert [(op, fields) for op, _, fields in sandbox.calls] == [
    ("stat", {"path": "/work/lf.txt"}), ("read", {"path": "/work/lf.txt", "offset": 0, "length": 1000}),
    ("read", {"path": "/work/lf.txt", "offset": 0, "length": None})], sandbox.calls

# read_file_raw and read_file_bytes: whole content, no shell.
fresh()
assert ops.read_file_raw("/work/sub/a.txt").content == "one\ntwo\nthree"
open("/work/blob.bin", "wb").write(bytes(range(256)))
import base64  # noqa: E402
assert base64.b64decode(ops.read_file_bytes("/work/blob.bin").base64_content) == bytes(range(256))
assert executed == [], executed

# Binary, directory and missing paths keep Hermes's own results.
assert ops.read_file("/work/blob.bin").is_binary
assert ops.read_file("/work/sub").error
# The container root is a directory: stock Hermes gives its not-regular error.
assert "Cannot read '/': not a regular file" in ops.read_file("/").error, ops.read_file("/").error
assert ops.read_file_bytes("/work/none").error == "File not found: /work/none"

# The stat report keeps the shape of the former bridge stat: an absent path and a
# dangling link do not exist, a directory has size 0, mode and size are those
# of the file, and a FIFO is other. A link reports its target.
assert ops._stat("/work/none") == {"exists": False, "type": "", "size": 0, "mode": "0000"}, ops._stat("/work/none")
directory = ops._stat("/work/sub")
assert directory["exists"] and directory["type"] == "directory" and directory["size"] == 0, directory
os.chmod("/work/lf.txt", 0o640)
assert ops._stat("/work/lf.txt") == {"exists": True, "type": "regular", "size": len(samples["/work/lf.txt"]), "mode": "0640"}, ops._stat("/work/lf.txt")
os.symlink("/work/lf.txt", "/work/link.txt")
os.symlink("/work/none-target", "/work/dead.txt")
assert ops._stat("/work/link.txt") == ops._stat("/work/lf.txt"), (ops._stat("/work/link.txt"), ops._stat("/work/lf.txt"))
assert ops.read_file("/work/link.txt").to_dict() == ops.read_file("/work/lf.txt").to_dict()
assert ops._stat("/work/dead.txt") == {"exists": False, "type": "", "size": 0, "mode": "0000"}, ops._stat("/work/dead.txt")
assert ops.read_file("/work/dead.txt").to_dict() == stock.read_file("/work/dead.txt").to_dict()
# A write through a link replaces the target and keeps the link.
assert ops.write_file("/work/link.txt", "via link\n").error is None
assert os.path.islink("/work/link.txt") and open("/work/lf.txt", "rb").read() == b"via link\n"
os.mkfifo("/work/pipe")
assert ops._stat("/work/pipe") == {"exists": True, "type": "other", "size": 0, "mode": "0644"}, ops._stat("/work/pipe")
fresh()
assert "not a regular file" in ops.read_file("/work/pipe").error, ops.read_file("/work/pipe").error
assert [op for op, _, _ in sandbox.calls] == ["stat"], sandbox.calls
# The guest helper sees /proc and tmpfs. It refuses a file on a virtual mount
# and reads a file on a tmpfs.
assert ops._stat("/proc/version") == {"exists": True, "type": "regular", "size": 0, "mode": "0444"}, ops._stat("/proc/version")
fresh()
try:
    ops.read_file("/proc/version")
except RuntimeError as error:
    assert str(error) == "aries: backend docker does not support ReadFile in mode virtual-file", error
else:
    raise AssertionError("a read of a procfs file did not fail")
assert [op for op, _, _ in sandbox.calls] == ["stat", "read"], sandbox.calls
# Each status that is not a file status gives 255 with the text of the bridge.
assert ops._file("read", "/proc/version", accept=range(256)).returncode == 255, ops._file("read", "/proc/version", accept=range(256))
from fake_aries_grpc import mount_type  # noqa: E402
assert mount_type("/dev/shm") == "tmpfs", "the check needs a tmpfs at /dev/shm"
assert ops.write_file("/dev/shm/c2.txt", "tmpfs\n").error is None
assert open("/dev/shm/c2.txt", "rb").read() == b"tmpfs\n"
assert ops.read_file("/dev/shm/c2.txt").to_dict() == stock.read_file("/dev/shm/c2.txt").to_dict()
# Atomic replacement: a reader of the old file keeps the old bytes, and a
# failed write leaves the contents of the last good write.
open("/work/atomic.txt", "wb").write(b"old\n")
reader = open("/work/atomic.txt", "rb")
assert ops.write_file("/work/atomic.txt", "new\n").error is None
assert reader.read() == b"old\n" and open("/work/atomic.txt", "rb").read() == b"new\n"
assert ops._file("write", "--size", "9", "/work/atomic.txt", data=b"bad", accept=range(256)).returncode == 3
assert open("/work/atomic.txt", "rb").read() == b"new\n"

# File streams keep exact bytes and send one chunk per bounded message.
large = bytes(range(256)) * (3 * CHUNK_BYTES // len(bytes(range(256))) + 1)
fresh()
assert ops._file("write", "--size", str(len(large)), "/work/large.bin", data=large).returncode == 0
# One chunk per message of 64 KiB, then the end frame.
assert sandbox.write_frames == ["header"] + ["chunk"] * -(-len(large) // CHUNK_BYTES) + ["end"], sandbox.write_frames
assert ops._file("read", "/work/large.bin").stdout == large
assert ops._file("read", "--max-bytes", str(len(large) // 2), "/work/large.bin").stdout == large[:len(large) // 2]
# A write that does not match its header changes nothing.
assert ops._file("write", "--size", str(len(large) + 1), "/work/large.bin", data=large,
                 accept=range(256)).returncode == 3
assert open("/work/large.bin", "rb").read() == large
assert ops._file("read", "/work/none", accept=(0, 1)).returncode == 1
assert ops._file("read", "/work/sub", accept=range(256)).returncode == 5
# A read of an empty file with a limit reads nothing.
assert ops._head("/work/empty.txt", 1000) == b""
sandbox.headerless = True
try:
    ops._file("read", "/work/sub/a.txt")
except RuntimeError as error:
    assert "without a header" in str(error), error
else:
    raise AssertionError("a read stream without a header did not fail")

# The ContextVar supplies metadata for command and file calls, not environment variables.
from tools.approval import _approval_tool_call_id  # noqa: E402
token = _approval_tool_call_id.set("call_1")
fresh()
ops.read_file("/work/sub/a.txt")
ops._file("write", "--size", str(len(b"x")), "/work/id.txt", data=b"x")
env.execute("true")
env._run_bash("cat", stdin_data="x").wait(10)
_approval_tool_call_id.reset(token)
assert {entry[0] for entry in sandbox.calls} >= {"start", "send_input", "close_stdin", "stat", "read", "write"}, sandbox.calls
assert all(entry[1] == "call_1" for entry in sandbox.calls), sandbox.calls
fresh()
ops.read_file("/work/sub/a.txt")
env.execute("true")
assert all(entry[1] is None for entry in sandbox.calls), sandbox.calls

# A Hermes without the ContextVar fails the plugin at load, not per call.
import tools.approval  # noqa: E402
del tools.approval._approval_tool_call_id
try:
    plugin.register(Context())
except ImportError:
    pass
else:
    raise AssertionError("register() accepted a Hermes without the tool call id ContextVar")
finally:
    tools.approval._approval_tool_call_id = _approval_tool_call_id

# A refused file call raises; absent files keep the read-head semantics.
assert ops._head("/work/none", len(b"probe")) is None
# The plugin refuses a relative path before the bridge: the grant services
# would resolve it against the home of the execution user.
fresh()
try:
    ops._file("stat", "relative")
except RuntimeError as error:
    assert str(error) == "aries: path must be absolute", error
else:
    raise AssertionError("a rejected file call did not raise")
assert sandbox.calls == [], sandbox.calls

# A gRPC deadline cancels a stalled call and reports the file timeout.
env.timeout = 1
sandbox.stall = True
try:
    ops._sample_file_bytes("/work/sub/a.txt")
except RuntimeError as error:
    assert str(error) == "aries: file read timed out after 3s", error
else:
    raise AssertionError("a stalled bridge did not time out")
sandbox.stall = False

# Each command is one process.Process/Start call. The bridge starts /bin/bash
# with -c, with -l first for a login shell, in the workdir of the grant: the
# plugin sends no directory, environment, or terminal.
import grpc
from aries_plugin import process_pb2
event = process_pb2.ProcessEvent
start_record = {"cmd": "/bin/bash", "stdin": False, "cwd": "", "envs": {}, "timeout_ms": "120000"}
fresh()
handle = env._run_bash("pwd; printf ok")
assert handle.wait(10) == 0, handle.stdout.read()
assert handle.stdout.read() == "/work\nok"
assert sandbox.calls == [("start", None, {**start_record, "args": ["-c", "pwd; printf ok"]})], sandbox.calls

# The timeout of the command goes to the bridge in milliseconds. A timeout
# that is not a positive number sends no header.
fresh()
for timeout, header in ((4, "4000"), (0, None), (None, None)):
    handle = env._run_bash("true", timeout=timeout)
    assert handle.wait(10) == 0, handle.stdout.read()
    assert sandbox.calls[-1][2]["timeout_ms"] == header, sandbox.calls[-1]

# A command without stdin data reads the end of its input at once, as before.
fresh()
handle = env._run_bash("cat; echo read=$?")
assert handle.wait(10) == 0 and handle.stdout.read() == "read=0\n", handle.stdout.read()
assert sandbox.calls[0][2]["stdin"] is False and [entry[0] for entry in sandbox.calls] == ["start"], sandbox.calls

# Stdin follows the start event: one input, then the end of the pipe, both
# for the pid of that launch.
fresh()
handle = env._run_bash("cat", stdin_data="in\n")
assert handle.wait(10) == 0 and handle.stdout.read() == "in\n", handle.stdout.read()
pid = sandbox.last_pid
assert [(entry[0], entry[2]) for entry in sandbox.calls] == [
    ("start", {**start_record, "args": ["-c", "cat"], "stdin": True}),
    ("send_input", {"pid": pid, "stdin": b"in\n"}), ("close_stdin", {"pid": pid})], sandbox.calls

# Output that the child writes before it reads stdin does not hold the input.
# The input is larger than the pipe buffer (64 KiB). The output is larger than
# the transport buffers between the child and the plugin: they take a burst of
# 3 MiB. With 4 MiB, a plugin that sends the input on the reader thread does
# not end (measured in this image).
OUTPUT_BEFORE_INPUT = 8 << 20
INPUT_AFTER_OUTPUT = 200000
fresh()
handle = env._run_bash(f"head -c {OUTPUT_BEFORE_INPUT} /dev/zero | tr '\\0' x; cat", stdin_data="i" * INPUT_AFTER_OUTPUT)
code = handle.wait(30)
# A handle that did not end has no output to read: the read would wait.
assert code == 0, "the command did not end" if code is None else handle.stdout.read()
assert handle.stdout.read() == "x" * OUTPUT_BEFORE_INPUT + "i" * INPUT_AFTER_OUTPUT

# A child that exits without reading its stdin keeps its result.
fresh()
handle = env._run_bash("exit 5", stdin_data="ignored")
assert handle.wait(10) == 5 and handle.stdout.read() == "", handle.stdout.read()

# A control that the bridge refuses does not change the result of a child that
# exited. The real bridge answers UNAVAILABLE when the child exits while the
# control is on its way. The refusal can come before or after the end event.
fresh()
sandbox.script = [event(end=event.EndEvent(exit_code=0, exited=True, status="exit status 0"))]
sandbox.control_refusal = grpc.StatusCode.UNAVAILABLE
handle = env._run_bash("true", stdin_data="x")
assert handle.wait(10) == 0 and handle.stdout.read() == "", handle.stdout.read()
fresh()
# The first case set the latch of the fake. Clear it, or the fake sends the
# end event before any refusal.
sandbox.controlled.clear()
sandbox.end_after_control = True
handle = env._run_bash("true", stdin_data="x")
assert handle.wait(10) == 0 and handle.stdout.read() == "", handle.stdout.read()
sandbox.script = sandbox.control_refusal = None

# The feeder reports each exception of a control as a failure of the command.
# The stub binds its calls in __init__, so the broken call replaces one there.
from aries_plugin import process_pb2_grpc
stub_init = process_pb2_grpc.ProcessStub.__init__


def broken_stub_init(self, channel):
    stub_init(self, channel)

    def broken_send_input(*args, **kwargs):
        raise ValueError("Cannot invoke RPC on closed channel!")
    self.SendInput = broken_send_input


process_pb2_grpc.ProcessStub.__init__ = broken_stub_init
try:
    handle = env._run_bash("cat", stdin_data="x")
    assert handle.wait(10) == plugin.TRANSPORT_FAILURE_EXIT, handle.returncode
    assert handle.stdout.read() == "aries: Cannot invoke RPC on closed channel!\n"
finally:
    process_pb2_grpc.ProcessStub.__init__ = stub_init
sandbox.processes[sandbox.last_pid].kill()

# The process handle returns stdout then stderr, keeps the exit code, and
# ignores keepalive events. A launch that the script replaces has no child,
# so its records end with the start.
outputs = [event(data=event.DataEvent(stderr=b"err")), event(keepalive=event.KeepAlive()),
           event(data=event.DataEvent(stdout=b"out"))]
fresh()
sandbox.script = outputs + [event(end=event.EndEvent(exit_code=7, exited=True, status="exit status 7"))]
handle = env._run_bash("exit 7", login=True)
assert handle.wait(10) == 7, handle.stdout.read()
assert handle.stdout.read() == "outerr"
assert sandbox.calls == [("start", None, {**start_record, "args": ["-l", "-c", "exit 7"]})], sandbox.calls
# An error in the end event is a notice before the exit code.
sandbox.script = [event(end=event.EndEvent(exit_code=3, exited=True, status="exit status 3", error="guest input close failed"))]
handle = env._run_bash("true")
assert handle.wait(10) == 3 and handle.stdout.read() == "aries: guest input close failed\n", handle.stdout.read()
# The client limit of one output source is still a failure.
sandbox.script = [event(data=event.DataEvent(stdout=b"x" * (plugin.MAX_EXEC_OUTPUT_BYTES + 1)))]
handle = env._run_bash("true")
assert handle.wait(30) == plugin.TRANSPORT_FAILURE_EXIT, handle.stdout.read()
assert handle.stdout.read() == "aries: invalid command output\n"
# A stream that ends without an end event is a failure.
sandbox.script = []
handle = env._run_bash("true")
assert handle.wait(10) == plugin.TRANSPORT_FAILURE_EXIT, handle.stdout.read()
assert handle.stdout.read() == "aries: stream ended without end event\n"
sandbox.script = None

# One command is one Start. A broken observer stream does not start the
# command again, and the input still addresses the pid of that launch.
fresh()
starts = sandbox.starts
sandbox.break_after_start = True
handle = env._run_bash("cat; sleep 30", stdin_data="piped")
assert handle.wait(10) == plugin.TRANSPORT_FAILURE_EXIT, handle.stdout.read()
assert handle.stdout.read() == "aries: rpc error: code = Unavailable desc = observer stream broke\n"
pid = sandbox.last_pid
deadline = time.monotonic() + 10
while len(sandbox.calls) < 3 and time.monotonic() < deadline:
    time.sleep(0.01)
assert sandbox.starts == starts + 1, sandbox.starts
assert [(entry[0], entry[2]) for entry in sandbox.calls[1:]] == [
    ("send_input", {"pid": pid, "stdin": b"piped"}), ("close_stdin", {"pid": pid})], sandbox.calls
assert sandbox.processes[pid].poll() is None, "the broken observer stopped the command"
sandbox.processes[pid].kill()

# A signal that is not the timer keeps the exit code of a shell, 128 and the
# signal number, and adds no notice.
fresh()
handle = env._run_bash("kill -9 $$")
assert handle.wait(10) == 128 + signal.SIGKILL, handle.stdout.read()
assert handle.stdout.read() == ""

# The end event follows the direct child, also when a background child keeps
# the output open. The child holds it for 2 s, and the call ends before that.
fresh()
started = time.monotonic()
handle = env._run_bash("sleep 2 &")
assert handle.wait(10) == 0, handle.stdout.read()
assert time.monotonic() - started < 1.5, time.monotonic() - started

# Hermes owns the background session. Its launcher and poller use normal calls.
from tools.process_registry import ProcessRegistry
registry = ProcessRegistry()
session = registry.spawn_via_env(env, "printf background-output; exit 7", cwd=env.cwd)
assert session.pid is not None, session.output_buffer
registry.wait(session.id, timeout=15)
polled = registry.poll(session.id)
assert polled["status"] == "exited" and polled["exit_code"] == 7, polled
assert "background-output" in polled["output_preview"], polled

# A bridge refusal is a transport failure, not a sandbox exit code.
sandbox.refusal = grpc.StatusCode.RESOURCE_EXHAUSTED
handle = env._run_bash("true")
assert handle.wait(10) == plugin.TRANSPORT_FAILURE_EXIT, handle.returncode
assert "aries: rpc error: code = ResourceExhausted desc = bridge refused the call\n" == handle.stdout.read()
assert ops._file("read", "/work/sub/a.txt", accept=range(256)).returncode == 4
sandbox.refusal = grpc.StatusCode.PERMISSION_DENIED
assert ops._file("read", "/work/sub/a.txt", accept=range(256)).returncode == 2
sandbox.refusal = None
# A control that the bridge refuses for another reason fails the command.
sandbox.control_refusal = grpc.StatusCode.UNAVAILABLE
handle = env._run_bash("cat", stdin_data="x")
assert handle.wait(10) == plugin.TRANSPORT_FAILURE_EXIT, handle.returncode
assert handle.stdout.read() == "aries: rpc error: code = Unavailable desc = bridge refused the call\n"
sandbox.processes[sandbox.last_pid].kill()
sandbox.control_refusal = None

# Cancellation reaches the server through the Start stream only. It sends no
# signal and does not stop the command.
fresh()
sandbox.cancelled.clear()
sandbox.running.clear()
handle = env._run_bash("sleep 30")
assert sandbox.running.wait(10), "server did not start the command"
handle.kill()
assert sandbox.cancelled.wait(10), "server did not receive cancellation"
assert handle.wait(10) == plugin.TRANSPORT_FAILURE_EXIT, handle.returncode
assert "aries:" in handle.stdout.read()
pid = sandbox.last_pid
assert [entry[0] for entry in sandbox.calls] == ["start"], sandbox.calls
assert sandbox.processes[pid].poll() is None, "cancellation stopped the command"
sandbox.processes[pid].kill()
assert sandbox.signals == 0, "the plugin sent a signal"

# A timeout stops the child and returns what Hermes returned for a timed-out
# command. The command needs 5 s and stops at about 1 s.
fresh()
started = time.monotonic()
handle = env._run_bash("sleep 5", timeout=1)
assert handle.wait(10) == 124, handle.stdout.read()
assert handle.stdout.read() == "[Command timed out after 1s]"
assert time.monotonic() - started < 4, time.monotonic() - started
assert sandbox.calls[0][2]["timeout_ms"] == "1000", sandbox.calls[0]
assert sandbox.exits[sandbox.last_pid].returncode == -signal.SIGKILL, "the child was not stopped"
fresh()
timed = env.execute("sleep 5", timeout=1)
assert timed["returncode"] == 124 and "timed out" in timed["output"], timed

# A revoked bridge returns 255 rather than a command exit code.
server.stop(0).wait()
handle = env._run_bash("true")
assert handle.wait(10) == plugin.TRANSPORT_FAILURE_EXIT
assert "aries:" in handle.stdout.read()

# A missing target disables the provider, even if the old environment name is set.
env.cleanup()
env._channel = None
os.environ["ARIES_GRPC_TARGET"] = target
missing = Context()
plugin.register(missing)
assert not missing.provider.is_available()
missing_env = missing.provider.create_environment(cwd="/work", timeout=30)
handle = missing_env._run_bash("true")
assert handle.wait(10) == plugin.TRANSPORT_FAILURE_EXIT, handle.returncode
assert "gRPC target is not set" in handle.stdout.read()
assert sandbox.signals == 0, "the plugin sent a signal"
print("PLUGIN_CHECK_OK")
