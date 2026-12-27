"""Local fake gRPC bridge for the Hermes plugin check."""
import os
import select
import signal
import stat
import subprocess
import sys
import tempfile
import threading
from concurrent import futures

import grpc
from aries_plugin import filesystem_pb2, filesystem_pb2_grpc, process_pb2, process_pb2_grpc
from aries_plugin import sandbox_pb2_grpc
from aries_plugin import transfer_pb2, transfer_pb2_grpc

CHUNK_BYTES = 64 << 10
# The types of the mounts that the guest helper refuses to read: procfs,
# sysfs, cgroup v1 and cgroup v2 (internal/guestfs/transfer_linux.go).
VIRTUAL_MOUNTS = {"proc", "sysfs", "cgroup", "cgroup2"}
# The status that the bridge gives a call it refuses before the sandbox.
UNSUPPORTED = "backend docker does not support {} in mode virtual-file"
# The mode that the helper gives a new file (internal/guestfs, newFileMode).
NEW_FILE_MODE = 0o644
POLL_SECONDS = 0.05
# A scripted launch can hold its end event until a control was refused.
CONTROL_WAIT_SECONDS = 10
# The status text of the guest helper (Go ProcessState.String()) for the
# signals that a check causes. A scripted launch has no child; 1 is the first
# pid of a PID namespace.
SIGNALS = {signal.SIGKILL: "killed", signal.SIGTERM: "terminated"}
SCRIPT_PID = 1


def reply(event):
    return process_pb2.StartResponse(event=event)


class Legacy(sandbox_pb2_grpc.SandboxServicer):
    """The legacy Sandbox service. The plugin must not call it, so each
    procedure records the call and refuses it."""

    def __init__(self, sandbox):
        self.sandbox = sandbox

    def refuse(self, context, operation):
        self.sandbox.legacy.append(operation)
        context.abort(grpc.StatusCode.UNIMPLEMENTED, f"legacy {operation} is not served")

    def Exec(self, requests, context):
        self.refuse(context, "exec")

    def Stat(self, request, context):
        self.refuse(context, "stat")

    def ReadFile(self, request, context):
        self.refuse(context, "read")

    def ReadLines(self, request, context):
        self.refuse(context, "lines")

    def WriteFile(self, requests, context):
        self.refuse(context, "write")


def mount_type(path):
    """The type of the mount that holds path, from /proc/mounts. This Python
    has no os.statfs."""
    mounts = [line.split()[:3] for line in open("/proc/mounts")]
    point = max((m for m in mounts if m[1] == "/" or path == m[1] or path.startswith(m[1].rstrip("/") + "/")),
                key=lambda m: len(m[1]))
    return point[2]


def permission_prefix(mode):
    """The first letters of Go FileMode.String() for a file that is not a
    directory, a link or a regular file: a FIFO, a socket, a character device
    and a block device."""
    for test, prefix in ((stat.S_ISFIFO, "p"), (stat.S_ISSOCK, "S"), (stat.S_ISCHR, "Dc"), (stat.S_ISBLK, "Db")):
        if test(mode):
            return prefix
    return "-"


def entry(path, info):
    """The EntryInfo of the guest helper (internal/guestfs/files_linux.go) for
    the lstat info of a path. A link takes its type and mode from its target
    and keeps its own size. A dangling link has no type."""
    link = stat.S_ISLNK(info.st_mode)
    result = filesystem_pb2.EntryInfo(name=os.path.basename(path), path=path, size=info.st_size,
                                      permissions=("L" if link else permission_prefix(info.st_mode)) + stat.filemode(info.st_mode)[1:],
                                      is_symlink=link)
    if link:
        try:
            info, result.symlink_target = os.stat(path), os.path.realpath(path)
        except OSError:
            return result
    result.type = filesystem_pb2.FILE_TYPE_DIRECTORY if stat.S_ISDIR(info.st_mode) else filesystem_pb2.FILE_TYPE_FILE
    result.mode = stat.S_IMODE(info.st_mode)
    return result


class Sandbox(process_pb2_grpc.ProcessServicer, filesystem_pb2_grpc.FilesystemServicer, transfer_pb2_grpc.FileTransferServicer):
    def __init__(self):
        self.calls = []
        # legacy holds each call of the legacy service. fresh() does not clear it.
        self.legacy = []
        self.cancelled = threading.Event()
        self.running = threading.Event()
        self.stall = False
        self.refusal = None
        # headerless drops the header of the next ReadFile stream.
        self.headerless = False
        # write_frames names the parts of the last WriteFiles stream.
        self.write_frames = []
        self.workdir = "/work"
        self.starts = 0
        self.last_pid = None
        # script replaces the child with fixed events after the start event.
        self.script = None
        self.break_after_start = False
        self.omit_end = False
        self.control_refusal = None
        self.end_after_control = False
        self.controlled = threading.Event()
        self.signals = 0
        # processes holds the live children, which the controls accept.
        self.processes = {}
        self.exits = {}

    def record(self, context, operation, **fields):
        self.calls.append((operation, dict(context.invocation_metadata()).get("aries-tool-call-id"), fields))

    def Start(self, request, context):
        metadata = dict(context.invocation_metadata())
        config = request.process
        self.starts += 1
        self.record(context, "start", cmd=config.cmd, args=list(config.args),
                    stdin=request.stdin if request.HasField("stdin") else None,
                    cwd=config.cwd, envs=dict(config.envs), timeout_ms=metadata.get("connect-timeout-ms"))
        if self.refusal is not None:
            context.abort(self.refusal, "bridge refused the call")
        if self.script is not None:
            self.last_pid = SCRIPT_PID
            yield reply(process_pb2.ProcessEvent(start=process_pb2.ProcessEvent.StartEvent(pid=SCRIPT_PID)))
            if self.end_after_control:
                self.controlled.wait(CONTROL_WAIT_SECONDS)
                self.end_after_control = False
            yield from map(reply, self.script)
            return
        pipe = not request.HasField("stdin") or request.stdin
        proc = subprocess.Popen([config.cmd, *config.args], stdin=subprocess.PIPE if pipe else subprocess.DEVNULL,
                                stdout=subprocess.PIPE, stderr=subprocess.PIPE, cwd=config.cwd or self.workdir)
        pid = proc.pid
        self.processes[pid], self.last_pid = proc, pid
        # An observer that goes away does not stop the command.
        context.add_callback(self.cancelled.set)
        if metadata.get("connect-timeout-ms"):
            timer = threading.Timer(int(metadata["connect-timeout-ms"]) / 1000, proc.kill)
            timer.daemon = True
            timer.start()
        yield reply(process_pb2.ProcessEvent(start=process_pb2.ProcessEvent.StartEvent(pid=pid)))
        self.running.set()
        if self.break_after_start:
            self.break_after_start = False
            context.abort(grpc.StatusCode.UNAVAILABLE, "observer stream broke")
        # Like the guest helper, forward the output until the direct child
        # exits, then the bytes still in the pipes.
        streams = {proc.stdout: "stdout", proc.stderr: "stderr"}
        while streams and proc.poll() is None and context.is_active():
            for stream in select.select(list(streams), [], [], POLL_SECONDS)[0]:
                data = os.read(stream.fileno(), CHUNK_BYTES)
                if data:
                    yield reply(process_pb2.ProcessEvent(data=process_pb2.ProcessEvent.DataEvent(**{streams[stream]: data})))
                else:
                    del streams[stream]
        if not context.is_active():
            return
        for stream, name in list(streams.items()):
            os.set_blocking(stream.fileno(), False)
            try:
                while data := os.read(stream.fileno(), CHUNK_BYTES):
                    yield reply(process_pb2.ProcessEvent(data=process_pb2.ProcessEvent.DataEvent(**{name: data})))
            except BlockingIOError:
                pass
        del self.processes[pid]
        self.exits[pid] = proc
        if not self.omit_end:
            code = proc.wait()
            if code < 0:
                # Like the guest helper: cmd.Wait reports the signal as an error too.
                status = f"signal: {SIGNALS.get(-code, signal.Signals(-code).name.lower())}"
                end = {"exit_code": -1, "exited": False, "status": status, "error": status}
            else:
                end = {"exit_code": code, "exited": True, "status": f"exit status {code}"}
            yield reply(process_pb2.ProcessEvent(end=process_pb2.ProcessEvent.EndEvent(**end)))

    def child(self, selector, context):
        if self.control_refusal is not None:
            self.controlled.set()
            context.abort(self.control_refusal, "bridge refused the call")
        proc = self.processes.get(selector.pid)
        if proc is None:
            context.abort(grpc.StatusCode.NOT_FOUND, "process not found")
        return proc

    def SendInput(self, request, context):
        self.record(context, "send_input", pid=request.process.pid, stdin=request.input.stdin)
        if request.input.WhichOneof("input") != "stdin":
            context.abort(grpc.StatusCode.FAILED_PRECONDITION, "wrong input channel")
        proc = self.child(request.process, context)
        if proc.stdin is None:
            context.abort(grpc.StatusCode.FAILED_PRECONDITION, "input channel unavailable")
        try:
            proc.stdin.write(request.input.stdin)
            proc.stdin.flush()
        except (OSError, ValueError):
            context.abort(grpc.StatusCode.FAILED_PRECONDITION, "input channel unavailable")
        return process_pb2.SendInputResponse()

    def SendSignal(self, request, context):
        self.signals += 1
        self.record(context, "send_signal", pid=request.process.pid, signal=request.signal)
        context.abort(grpc.StatusCode.UNIMPLEMENTED, "the plugin sends no signal")

    def CloseStdin(self, request, context):
        self.record(context, "close_stdin", pid=request.process.pid)
        proc = self.child(request.process, context)
        if proc.stdin is not None:
            proc.stdin.close()
        return process_pb2.CloseStdinResponse()

    def absolute(self, path, context):
        if not os.path.isabs(path):
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, "path must be absolute")

    def failure(self, context, error):
        """The status of a failed file access, as the guest helper maps it."""
        code = {FileNotFoundError: grpc.StatusCode.NOT_FOUND, PermissionError: grpc.StatusCode.PERMISSION_DENIED}.get(type(error), grpc.StatusCode.INTERNAL)
        context.abort(code, str(error))

    def lstat(self, path, context):
        try:
            return os.lstat(path)
        except OSError as error:
            self.failure(context, error)

    def Stat(self, request, context):
        self.record(context, "stat", path=request.path)
        self.absolute(request.path, context)
        return filesystem_pb2.StatResponse(entry=entry(request.path, self.lstat(request.path, context)))

    def ReadFile(self, request, context):
        self.record(context, "read", path=request.path, offset=request.offset,
                    length=request.length if request.HasField("length") else None)
        self.absolute(request.path, context)
        if self.refusal is not None:
            context.abort(self.refusal, "bridge refused the call")
        # The order of the guest helper (internal/guestfs/transfer_linux.go):
        # stat, regular file, open, virtual mount, then the range.
        try:
            info = os.stat(request.path)
            if not stat.S_ISREG(info.st_mode):
                context.abort(grpc.StatusCode.FAILED_PRECONDITION, "expected a regular file")
            source = open(request.path, "rb")
        except OSError as error:
            self.failure(context, error)
        if mount_type(request.path) in VIRTUAL_MOUNTS:
            context.abort(grpc.StatusCode.UNIMPLEMENTED, UNSUPPORTED.format("ReadFile"))
        remaining = info.st_size - request.offset
        if remaining < 0 or (remaining == 0 and request.HasField("length") and request.length > 0):
            context.abort(grpc.StatusCode.OUT_OF_RANGE, "range outside file")
        if request.HasField("length"):
            remaining = min(remaining, request.length)
        if self.stall:
            threading.Event().wait(10)
        if self.headerless:
            self.headerless = False
        else:
            yield transfer_pb2.RangeReadResponse(header=transfer_pb2.RangeReadHeader(size=info.st_size, entry=entry(request.path, info)))
        source.seek(request.offset)
        while remaining > 0:
            data = source.read(min(CHUNK_BYTES, remaining))
            yield transfer_pb2.RangeReadResponse(chunk=data)
            remaining -= len(data)

    def publish(self, path, data):
        """The publication of the helper: a stage beside the destination, then
        a rename over it. An existing file gives its full mode to the new
        file, the setuid, setgid and sticky bits included. A new file gets
        0644. A link to a regular file is replaced at its target."""
        target = os.path.realpath(path)
        os.makedirs(os.path.dirname(target), exist_ok=True)
        mode = stat.S_IMODE(os.stat(target).st_mode) if os.path.exists(target) else NEW_FILE_MODE
        stage = tempfile.NamedTemporaryFile(dir=os.path.dirname(target), prefix=".aries-transfer-", delete=False)
        try:
            stage.write(data)
        finally:
            stage.close()
        os.chmod(stage.name, mode)
        os.replace(stage.name, target)
        return entry(target, os.lstat(target))

    def WriteFiles(self, requests, context):
        frames = iter(requests)
        first = next(frames, None)
        if first is None or first.WhichOneof("part") != "header":
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, "invalid file boundaries or size")
        header = first.header
        self.record(context, "write", path=header.path, size=header.size)
        self.absolute(header.path, context)
        data, remaining, self.write_frames = bytearray(), header.size, ["header"]
        for frame in frames:
            part = frame.WhichOneof("part")
            self.write_frames.append(part)
            if part == "chunk" and len(frame.chunk) <= remaining:
                data += frame.chunk
                remaining -= len(frame.chunk)
            elif part == "end" and remaining == 0:
                if os.path.islink(header.path) and not os.path.exists(header.path):
                    context.abort(grpc.StatusCode.FAILED_PRECONDITION, "dangling destination link")
                return transfer_pb2.WriteFilesResponse(entries=[self.publish(header.path, bytes(data))])
            else:
                break
        context.abort(grpc.StatusCode.INVALID_ARGUMENT, "invalid file boundaries or size")


def start():
    sandbox = Sandbox()
    server = grpc.server(futures.ThreadPoolExecutor(max_workers=8))
    sandbox_pb2_grpc.add_SandboxServicer_to_server(Legacy(sandbox), server)
    process_pb2_grpc.add_ProcessServicer_to_server(sandbox, server)
    filesystem_pb2_grpc.add_FilesystemServicer_to_server(sandbox, server)
    transfer_pb2_grpc.add_FileTransferServicer_to_server(sandbox, server)
    port = server.add_insecure_port("127.0.0.1:0")
    server.start()
    # A failed check must still end. A live child holds a thread of the
    # server, and the interpreter joins these threads at its exit.
    report = sys.excepthook

    def report_then_exit(*args):
        report(*args)
        os._exit(1)

    sys.excepthook = report_then_exit
    return sandbox, server, f"127.0.0.1:{port}"
