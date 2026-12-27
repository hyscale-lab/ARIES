"""Local fake gRPC bridge for the Hermes plugin check."""
import os
import select
import signal
import subprocess
import sys
import threading
from concurrent import futures

import grpc
from aries_plugin import process_pb2, process_pb2_grpc
from aries_plugin import sandbox_pb2 as pb
from aries_plugin import sandbox_pb2_grpc

CHUNK_BYTES = 64 << 10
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


class Sandbox(sandbox_pb2_grpc.SandboxServicer, process_pb2_grpc.ProcessServicer):
    def __init__(self):
        self.calls = []
        self.cancelled = threading.Event()
        self.running = threading.Event()
        self.stall = False
        self.refusal = None
        self.summaryless = False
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

    def Exec(self, requests, context):
        self.record(context, "exec")
        context.abort(grpc.StatusCode.UNIMPLEMENTED, "legacy Exec is not served")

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

    def Stat(self, request, context):
        self.record(context, "stat", path=request.path)
        if not os.path.isabs(request.path):
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, "path must be absolute")
        if not os.path.lexists(request.path):
            return pb.StatResponse()
        info = os.stat(request.path)
        kind = pb.FILE_TYPE_REGULAR if os.path.isfile(request.path) else pb.FILE_TYPE_DIRECTORY if os.path.isdir(request.path) else pb.FILE_TYPE_OTHER
        return pb.StatResponse(exists=True, type=kind, size=info.st_size if kind == pb.FILE_TYPE_REGULAR else 0, mode=info.st_mode & 0o7777)

    def read(self, path, context):
        if self.refusal is not None:
            context.abort(self.refusal, "bridge refused the call")
        if not os.path.isabs(path):
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, "path must be absolute")
        if not os.path.exists(path):
            context.abort(grpc.StatusCode.NOT_FOUND, "no such file")
        if not os.path.isfile(path):
            context.abort(grpc.StatusCode.FAILED_PRECONDITION, "not a regular file")
        if self.stall:
            threading.Event().wait(10)
        with open(path, "rb") as handle:
            return handle.read()

    def ReadFile(self, request, context):
        self.record(context, "read", path=request.path, max_bytes=request.max_bytes)
        data = self.read(request.path, context)
        limit = request.max_bytes or len(data)
        yield pb.ReadFileResponse(header=pb.ReadFileHeader(size=len(data), truncated=limit < len(data)))
        content = data[:limit]
        for offset in range(0, len(content), CHUNK_BYTES):
            yield pb.ReadFileResponse(chunk=content[offset:offset + CHUNK_BYTES])

    def ReadLines(self, request, context):
        self.record(context, "lines", path=request.path, first=request.first_line, max=request.max_lines, max_line_bytes=request.max_line_bytes)
        data = self.read(request.path, context)
        parts = data.split(b"\n")
        lines = [part + b"\n" for part in parts[:-1]] + ([parts[-1]] if parts[-1] else [])
        for number, line in enumerate(lines, start=1):
            if request.first_line <= number < request.first_line + request.max_lines:
                body, newline = (line[:-1], b"\n") if line.endswith(b"\n") else (line, b"")
                body = body[:request.max_line_bytes] if request.max_line_bytes else body
                yield pb.ReadLinesResponse(chunk=body + newline)
        total = data.count(b"\n")
        if not self.summaryless:
            yield pb.ReadLinesResponse(summary=pb.ReadLinesSummary(total_lines=total, size=len(data), ends_with_newline=data.endswith(b"\n"), more=total > request.first_line + request.max_lines - 1))

    def WriteFile(self, requests, context):
        iterator = iter(requests)
        header = next(iterator).header
        self.record(context, "write", path=header.path, size=header.size)
        if not os.path.isabs(header.path):
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, "path must be absolute")
        data = b"".join(message.chunk for message in iterator)
        if len(data) != header.size:
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, "write stream does not match its header")
        created = not os.path.exists(header.path)
        os.makedirs(os.path.dirname(header.path), exist_ok=True)
        with open(header.path, "wb") as target:
            target.write(data)
        return pb.WriteFileResponse(bytes_written=len(data), created=created)


def start():
    sandbox = Sandbox()
    server = grpc.server(futures.ThreadPoolExecutor(max_workers=8))
    sandbox_pb2_grpc.add_SandboxServicer_to_server(sandbox, server)
    process_pb2_grpc.add_ProcessServicer_to_server(sandbox, server)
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
