"""ARIES terminal backend for Hermes.

The plugin runs commands and file calls through the ARIES gRPC tool bridge.
Commands use process.Process/Start of the grant listener. File tools use the
seam in BaseEnvironment.get_file_operations(), filesystem.Filesystem for stat
and aries.sandbox.v1.FileTransfer for reads and writes. The plugin computes
the line window of read_file over a streamed read. Nothing is synced into the
task sandbox.
"""

import base64
import json
import os
import posixpath
import signal
import threading
import time
from types import SimpleNamespace

try:
    import grpc
except ImportError:
    grpc = None
if grpc is not None:
    from . import filesystem_pb2
    from . import filesystem_pb2_grpc
    from . import process_pb2
    from . import process_pb2_grpc
    from . import transfer_pb2
    from . import transfer_pb2_grpc

FILE_CHUNK_BYTES = 64 << 10
MAX_EXEC_OUTPUT_BYTES = 16 << 20
MAX_MESSAGE_BYTES = 64 << 20
TRANSPORT_FAILURE_EXIT = 255
# Hermes reports a command that its deadline stopped with this exit code and
# text (_wait_for_process). The end event of the bridge usually arrives before
# that deadline check, so the plugin repeats them.
TIMEOUT_EXIT = 124
TIMEOUT_NOTICE = "\n[Command timed out after {}s]"
# A refused control is no failure when the end event of the child follows it.
# The bridge sends that event when the child exits, far within this wait. A
# refusal with a child that is alive reports after the wait.
CONTROL_GRACE_SECONDS = 2
# The status of a child that a signal stopped is the text of Go
# ProcessState.String() in the guest helper. The name gives the exit code of
# a shell: 128 and the number of the signal.
SIGNALS = {
    "hangup": signal.SIGHUP, "interrupt": signal.SIGINT, "quit": signal.SIGQUIT,
    "illegal instruction": signal.SIGILL, "trace/breakpoint trap": signal.SIGTRAP,
    "aborted": signal.SIGABRT, "bus error": signal.SIGBUS,
    "floating point exception": signal.SIGFPE, "killed": signal.SIGKILL,
    "user defined signal 1": signal.SIGUSR1, "segmentation fault": signal.SIGSEGV,
    "user defined signal 2": signal.SIGUSR2, "broken pipe": signal.SIGPIPE,
    "alarm clock": signal.SIGALRM, "terminated": signal.SIGTERM,
    "stack fault": signal.SIGSTKFLT, "CPU time limit exceeded": signal.SIGXCPU,
    "file size limit exceeded": signal.SIGXFSZ, "virtual timer expired": signal.SIGVTALRM,
    "profiling timer expired": signal.SIGPROF, "I/O possible": signal.SIGIO,
    "power failure": signal.SIGPWR, "bad system call": signal.SIGSYS,
}
# A typed file call has a timeout of the Hermes terminal timeout multiplied by
# this factor. One call can run several Docker or Kubernetes operations in the
# sandbox (for example access check, transfer and rename), but Hermes gives
# each single shell command only the terminal timeout.
FILE_TIMEOUT_FACTOR = 3
FILE_EXIT = {
    grpc.StatusCode.NOT_FOUND: 1,
    grpc.StatusCode.PERMISSION_DENIED: 2,
    grpc.StatusCode.INVALID_ARGUMENT: 3,
    grpc.StatusCode.RESOURCE_EXHAUSTED: 4,
    grpc.StatusCode.FAILED_PRECONDITION: 5,
} if grpc else {}


class LineWindow:
    """The line window of the legacy ReadLines, over the chunks of a streamed
    read: lines first to first + count - 1, the body of each cut at clamp
    bytes (zero: no cut) and followed by its newline. A line ends at a
    newline byte only; a carriage return is a plain byte. total counts the
    newline bytes: a last line without a newline is in a window, but the
    legacy call did not count it as a line."""

    def __init__(self, first, count, clamp):
        self.first, self.count, self.clamp = first, count, clamp
        self.pieces, self.total, self.kept, self.last = [], 0, 0, b""

    def feed(self, chunk):
        if not chunk:
            return
        newlines = chunk.count(b"\n")
        # A chunk that holds no line of the window only counts its newlines.
        if self.total + newlines + (not chunk.endswith(b"\n")) < self.first or self.total >= self.first + self.count - 1:
            self.total, self.last = self.total + newlines, chunk[-1:]
            return
        while chunk:
            end = chunk.find(b"\n")
            piece, chunk = (chunk[:end + 1], chunk[end + 1:]) if end >= 0 else (chunk, b"")
            newline = piece.endswith(b"\n")
            if self.first <= self.total + 1 < self.first + self.count:
                body = piece[:-1] if newline else piece
                if self.clamp > 0:
                    body = body[:max(self.clamp - self.kept, 0)]
                self.pieces.append((body + b"\n") if newline else body)
                self.kept += len(body)
            if newline:
                self.total, self.kept = self.total + 1, 0
            self.last = piece[-1:]

    def summary(self):
        return {"total_lines": self.total, "ends_with_newline": self.last == b"\n",
                "more": self.total - self.first >= self.count}

    def content(self):
        return b"".join(self.pieces)


def register(ctx):
    # Imported here so an incompatible Hermes fails this plugin with one log
    # line instead of breaking the loader.
    from agent.terminal_env_provider import TerminalEnvironmentProvider
    from tools.binary_extensions import BINARY_EXTENSIONS
    from tools.environments.base import BaseEnvironment, _ThreadedProcessHandle
    from tools.file_operations import (
        ExecuteResult, ReadResult, ShellFileOperations, _detect_line_ending, _strip_bom,
        describe_binary_file, normalize_read_pagination,
    )
    from tools.tool_output_limits import get_max_line_length
    # Hermes binds the id of the running tool call here, also on the threads
    # that run a command, and leaves it empty outside a tool call.
    from tools.approval import _approval_tool_call_id

    grpc_target = ctx.get_config("grpc_target")

    def call_metadata():
        tool_call_id = _approval_tool_call_id.get()
        return (("aries-tool-call-id", tool_call_id),) if tool_call_id else ()

    def rpc_error(error):
        code = error.code().name.title().replace("_", "")
        return f"aries: rpc error: code = {code} desc = {error.details()}\n"

    class AriesFileOperations(ShellFileOperations):
        """Reads, probes and the atomic write go through the bridge's typed
        file procedures; the tool methods above them (syntax gate, lint,
        patching, formatting) are Hermes's own. Still on the shell: search,
        patch reads, delete, move, the similar-name suggestions, the UTF-16
        rescue, and write_file's sha256 check and lint.

        A failure that Hermes would otherwise read as "no data" raises
        instead, so a broken bridge surfaces as a tool error and never as a
        silent fallback to the shell."""

        def _file(self, operation, *args, data=None, accept=(0,)):
            timeout = self.env.timeout * FILE_TIMEOUT_FACTOR
            path = args[-1]
            flags = dict(zip(args[:-1:2], args[1:-1:2]))
            metadata = call_metadata()
            output, report, code, entry, header = b"", None, 0, None, None
            channel = self.env._connect()
            if not posixpath.isabs(path):
                # The grant services resolve a relative path against the home
                # of the execution user. The legacy service refused it. Hermes
                # resolves a relative path before this call, so the plugin
                # keeps the refusal.
                code, report = FILE_EXIT[grpc.StatusCode.INVALID_ARGUMENT], b"aries: path must be absolute\n"
            else:
                try:
                    if operation == "stat":
                        stub = filesystem_pb2_grpc.FilesystemStub(channel)
                        entry = stub.Stat(filesystem_pb2.StatRequest(path=path), timeout=timeout, metadata=metadata).entry
                        # A link has its own entry: its size is the length of
                        # the link text, and its type and mode are those of
                        # its target. The legacy Stat reported the target.
                        if entry.is_symlink and entry.type != filesystem_pb2.FILE_TYPE_UNSPECIFIED:
                            entry = stub.Stat(filesystem_pb2.StatRequest(path=entry.symlink_target), timeout=timeout, metadata=metadata).entry
                    elif operation == "read":
                        pieces = []
                        # A limit of zero bytes reads the whole file.
                        for message in self._stream(channel, path, int(flags.get("--max-bytes", 0)) or None, timeout, metadata):
                            if message.WhichOneof("part") == "header":
                                header = message.header
                            else:
                                pieces.append(message.chunk)
                        if header is None:
                            raise RuntimeError("aries: stream ended without a header")
                        output = b"".join(pieces)
                        report = {"size": header.size, "truncated": header.size > len(output)}
                    elif operation == "lines":
                        window = LineWindow(int(flags["--first"]), int(flags["--max"]), int(flags.get("--max-line-bytes", 0)))
                        for message in self._stream(channel, path, None, timeout, metadata):
                            if message.WhichOneof("part") == "header":
                                header = message.header
                            elif message.WhichOneof("part") == "chunk":
                                window.feed(message.chunk)
                        if header is None:
                            raise RuntimeError("aries: stream ended without a header")
                        output = window.content()
                        report = {**window.summary(), "size": header.size}
                    elif operation == "write":
                        size = int(flags["--size"])
                        def requests():
                            yield transfer_pb2.WriteFilesRequest(header=transfer_pb2.WriteFilesHeader(path=path, size=size))
                            for offset in range(0, len(data), FILE_CHUNK_BYTES):
                                yield transfer_pb2.WriteFilesRequest(chunk=data[offset:offset + FILE_CHUNK_BYTES])
                            yield transfer_pb2.WriteFilesRequest(end=transfer_pb2.WriteFileEnd())
                        reply = transfer_pb2_grpc.FileTransferStub(channel).WriteFiles(requests(), timeout=timeout, metadata=metadata)
                        report = {"bytes_written": reply.entries[0].size}
                    else:
                        raise ValueError(f"unknown file operation: {operation}")
                except grpc.RpcError as error:
                    if error.code() == grpc.StatusCode.DEADLINE_EXCEEDED:
                        raise RuntimeError(f"aries: file {operation} timed out after {timeout}s") from None
                    if operation == "stat" and error.code() == grpc.StatusCode.NOT_FOUND:
                        # An absent path is an answer, not a failure, as in the legacy Stat.
                        entry = filesystem_pb2.EntryInfo()
                    elif operation == "read" and error.code() == grpc.StatusCode.OUT_OF_RANGE:
                        # A range that starts at the end of the file reads nothing. Only the head of an empty file gives it.
                        report = {"size": 0, "truncated": False}
                    else:
                        code = FILE_EXIT.get(error.code(), TRANSPORT_FAILURE_EXIT)
                        report = f"aries: {error.details()}\n".encode()
                if entry is not None:
                    types = {filesystem_pb2.FILE_TYPE_FILE: "regular", filesystem_pb2.FILE_TYPE_DIRECTORY: "directory"}
                    kind = types.get(entry.type, "")
                    # The helper reports a FIFO, a socket or a device as a
                    # file (the first letters of the Go mode text). The legacy
                    # Stat reported them as other.
                    if kind == "regular" and entry.permissions[:1] in ("D", "p", "S"):
                        kind = "other"
                    output = (json.dumps({"exists": bool(kind), "type": kind, "size": entry.size if kind == "regular" else 0,
                                          "mode": f"{entry.mode:04o}"}) + "\n").encode()
            if isinstance(report, dict):
                report = (json.dumps(report) + "\n").encode()
            proc = SimpleNamespace(stdout=output, stderr=report or b"", returncode=code)
            if code not in accept:
                raise RuntimeError(proc.stderr.decode("utf-8", "replace").strip())
            return proc

        def _stream(self, channel, path, length, timeout, metadata):
            """The messages of one FileTransfer.ReadFile call: the header,
            then the chunks. The stream is cancelled when the caller stops,
            so a call that Hermes ended does not hold the helper of the
            sandbox."""
            call = transfer_pb2_grpc.FileTransferStub(channel).ReadFile(
                transfer_pb2.RangeReadRequest(path=path, length=length), timeout=timeout, metadata=metadata)
            try:
                yield from call
            finally:
                call.cancel()

        def _absolute(self, path):
            path = self._expand_path(path)
            return path if posixpath.isabs(path) else posixpath.join(self.env.cwd, path)

        def _head(self, path, length):
            """The first length bytes, or None when the file is absent."""
            proc = self._file("read", "--max-bytes", str(length), self._absolute(path), accept=(0, 1))
            return proc.stdout if proc.returncode == 0 else None

        def _stat(self, path):
            return json.loads(self._file("stat", path).stdout)

        def _read_all(self, path):
            return self._file("read", path).stdout

        def _is_binary(self, path, sample):
            return os.path.splitext(path)[1].lower() in BINARY_EXTENSIONS or self._is_likely_binary_bytes(sample)

        def _sample_file_bytes(self, path, length=1000):
            return self._head(path, length) or b""

        def _file_has_bom(self, path, pre_content=None):
            head = self._head(path, 3)
            return bool(head) and head.startswith(b"\xef\xbb\xbf")

        def _detect_file_line_ending(self, path, pre_content=None):
            if pre_content:
                return _detect_line_ending(pre_content)
            head = self._head(path, 4096)
            return _detect_line_ending(head.decode("utf-8", "replace")) if head else None

        def _atomic_write(self, path, content):
            data = content.encode("utf-8", "surrogateescape")
            proc = self._file("write", "--size", str(len(data)), self._absolute(path), data=data, accept=range(256))
            return ExecuteResult(stdout=proc.stderr.decode("utf-8", "replace").strip(), exit_code=proc.returncode)

        def read_file_bytes(self, path, max_bytes=None):
            path = self._absolute(path)
            stat = self._stat(path)
            if not stat["exists"]:
                return ReadResult(error=f"File not found: {path}")
            if stat["type"] != "regular":
                return self._not_regular_error(path)
            if max_bytes is not None and stat["size"] > max_bytes:
                return ReadResult(file_size=stat["size"],
                                  error=f"File is too large ({stat['size']:,} bytes, limit is {max_bytes:,})")
            content = self._read_all(path)
            return ReadResult(base64_content=base64.b64encode(content).decode(), file_size=stat["size"], is_binary=True)

        def read_file_raw(self, path):
            path = self._absolute(path)
            stat = self._stat(path)
            if not stat["exists"]:
                return self._suggest_similar_files(path)
            if stat["type"] != "regular":
                return self._not_regular_error(path)
            if self._is_image(path):
                return ReadResult(is_image=True, is_binary=True, file_size=stat["size"])
            sample = self._sample_file_bytes(path)
            if self._is_binary(path, sample):
                return ReadResult(is_binary=True, file_size=stat["size"], error=describe_binary_file(sample, stat["size"]))
            text, _ = _strip_bom(self._read_all(path).decode("utf-8", "replace"))
            return ReadResult(content=text, file_size=stat["size"])

        def read_file(self, path, offset=1, limit=2000):
            path = self._absolute(path)
            offset, limit = normalize_read_pagination(offset, limit)
            stat = self._stat(path)
            if not stat["exists"]:
                variant = self._unicode_variant_match(path)
                if variant is not None:
                    result = self.read_file(variant, offset=offset, limit=limit)
                    note = (f"Note: '{path}' not found byte-for-byte; resolved to the unicode-equivalent "
                            f"file '{variant}' (invisible encoding difference: NFC/NFD or special space/quote characters).")
                    result.hint = f"{note} {result.hint}" if result.hint else note
                    return result
                return self._suggest_similar_files(path)
            if stat["type"] != "regular":
                return self._not_regular_error(path)
            size = stat["size"]
            if self._is_image(path):
                return ReadResult(is_image=True, is_binary=True, file_size=size, hint=(
                    "Image file detected. Automatically redirected to vision_analyze tool. "
                    "Use vision_analyze with this file path to inspect the image contents."))
            sample = self._sample_file_bytes(path)
            if self._is_binary(path, sample):
                rescued = self._try_read_utf16(path, offset, limit, size)
                if rescued is not None:
                    return rescued
                return ReadResult(is_binary=True, file_size=size, error=describe_binary_file(sample, size))

            proc = self._file("lines", "--first", str(offset), "--max", str(limit),
                              "--max-line-bytes", str(4 * get_max_line_length() + 1), path)
            window = json.loads(proc.stderr)
            text = proc.stdout.decode("utf-8", "replace")
            if offset == 1:
                text, _ = _strip_bom(text)
            # Hermes's own rule, kept exactly: an untruncated window of a file
            # with no final newline loses its last newline.
            if not window["more"] and not window["ends_with_newline"] and text.endswith("\n"):
                text = text[:-1]
            total, end_line = window["total_lines"], offset + limit - 1
            if size == 0:
                return ReadResult(content="", total_lines=0, file_size=0, hint="File is empty (0 bytes).")
            if offset > total > 0:
                return ReadResult(content="", total_lines=total, file_size=size, hint=(
                    f"Note: offset {offset} is beyond the end of the file ({total} lines total). "
                    f"Retry with offset <= {total}."))
            hint = None
            if window["more"]:
                hint = f"Use offset={end_line + 1} to continue reading (showing {offset}-{end_line} of {total} lines)"
            return ReadResult(content=self._add_line_numbers(text, offset), total_lines=total,
                              file_size=size, truncated=window["more"], hint=hint)

    # The name must not contain ssh, docker, singularity, modal, daytona or
    # local: Hermes classifies environments by class-name substring before it
    # reads the stamped backend name.
    class AriesEnvironment(BaseEnvironment):
        def __init__(self, cwd, timeout):
            super().__init__(cwd=cwd, timeout=timeout)
            self._channel = None
            self._channel_lock = threading.Lock()
            self.init_session()

        def _connect(self):
            with self._channel_lock:
                if self._channel is None:
                    if not isinstance(grpc_target, str) or not grpc_target.strip():
                        raise RuntimeError("gRPC target is not set")
                    self._channel = grpc.insecure_channel(grpc_target, options=(
                        ("grpc.enable_http_proxy", 0),
                        ("grpc.max_send_message_length", MAX_MESSAGE_BYTES),
                        ("grpc.max_receive_message_length", MAX_MESSAGE_BYTES),
                    ))
                return self._channel

        def _run_bash(self, cmd_string, *, login=False, timeout=120, stdin_data=None):
            # Hermes bounds the call and kills this handle when the command times out.
            initial = stdin_data.encode("utf-8", "surrogateescape") if stdin_data is not None else b""
            # One command is one Start. The shell is the one that the legacy
            # Exec handler ran. A child without stdin data reads /dev/null,
            # which gives it the end of its input at once, as the closed pipe
            # of the legacy path did.
            request = process_pb2.StartRequest(
                process=process_pb2.ProcessConfig(cmd="/bin/bash", args=(["-l"] if login else []) + ["-c", cmd_string]),
                stdin=bool(initial))
            metadata = call_metadata()
            # The guest helper stops the child with SIGKILL when this timer fires.
            limit = int(timeout * 1000) if timeout and timeout > 0 else 0
            if limit:
                metadata += (("connect-timeout-ms", str(limit)),)
            started, failure = time.monotonic(), []
            ended = threading.Event()
            try:
                stub = process_pb2_grpc.ProcessStub(self._connect())
                call = stub.Start(request, metadata=metadata)
            except Exception as error:
                message = f"aries: {error}\n"
                return _ThreadedProcessHandle(lambda: (message, TRANSPORT_FAILURE_EXIT))

            def feed(pid):
                # A child can exit while its input is on the way. The bridge then
                # refuses the control, and the end event reports the result. The
                # bridge sends that event after the exit, so it can also come
                # after the refusal: the command fails only when no end event
                # follows the refusal.
                selector = process_pb2.ProcessSelector(pid=pid)
                try:
                    stub.SendInput(process_pb2.SendInputRequest(process=selector, input=process_pb2.ProcessInput(stdin=initial)),
                                   metadata=metadata)
                    stub.CloseStdin(process_pb2.CloseStdinRequest(process=selector), metadata=metadata)
                except Exception as error:
                    if isinstance(error, grpc.RpcError) and error.code() in (grpc.StatusCode.NOT_FOUND, grpc.StatusCode.FAILED_PRECONDITION):
                        return
                    if not ended.wait(CONTROL_GRACE_SECONDS):
                        failure.append((rpc_error(error) if isinstance(error, grpc.RpcError) else f"aries: {error}\n",
                                        TRANSPORT_FAILURE_EXIT))
                        call.cancel()

            def execute():
                stdout, stderr = bytearray(), bytearray()
                streams = {"stdout": stdout, "stderr": stderr}
                pid, end, feeder = None, None, None
                try:
                    for message in call:
                        event = message.event
                        kind = event.WhichOneof("event")
                        if pid is None and kind == "start":
                            pid = event.start.pid
                            if initial:
                                # Input goes from its own thread. A child that
                                # writes before it reads must not wait for this
                                # thread, which the blocked input call holds.
                                feeder = threading.Thread(target=feed, args=(pid,), daemon=True)
                                feeder.start()
                        elif pid is not None and end is None and kind == "data":
                            source = event.data.WhichOneof("output")
                            dest, data = streams.get(source), getattr(event.data, source) if source else b""
                            if dest is None or len(dest) + len(data) > MAX_EXEC_OUTPUT_BYTES:
                                raise ValueError("invalid command output")
                            dest.extend(data)
                        elif pid is not None and end is None and kind == "end":
                            end = event.end
                            ended.set()
                        elif kind != "keepalive":
                            raise ValueError("unexpected command event")
                    if end is None:
                        raise ValueError("stream ended without end event")
                except grpc.RpcError as error:
                    return failure[0] if failure else (rpc_error(error), TRANSPORT_FAILURE_EXIT)
                except ValueError as error:
                    call.cancel()
                    return failure[0] if failure else (f"aries: {error}\n", TRANSPORT_FAILURE_EXIT)
                if feeder is not None:
                    feeder.join()
                if failure:
                    return failure[0]
                output = bytes(stdout + stderr)
                # An error of the guest helper is a notice before the exit code. A
                # child that a signal stopped has the signal text as its error too;
                # that text is no notice.
                if end.HasField("error") and end.error != end.status:
                    output += f"aries: {end.error}\n".encode()
                if end.exited:
                    return output.decode("utf-8", "replace"), end.exit_code
                # The guest helper stops a timed-out child with SIGKILL. The
                # child started after the Start call, so a child that SIGKILL
                # stopped after its timeout is a child that the timer stopped.
                if limit and end.status == "signal: killed" and time.monotonic() - started >= timeout:
                    text = output.decode("utf-8", "replace") + TIMEOUT_NOTICE.format(timeout)
                    return (text if output else text.lstrip()), TIMEOUT_EXIT
                # The legacy path gave the exit code of a signaled child and no notice.
                code = SIGNALS.get(end.status.removeprefix("signal: ").removesuffix(" (core dumped)"))
                return output.decode("utf-8", "replace"), end.exit_code if code is None else 128 + code

            return _ThreadedProcessHandle(execute, cancel_fn=call.cancel)

        def cleanup(self):
            if self._channel is not None:
                self._channel.close()

        def get_file_operations(self):
            return AriesFileOperations(self)

    class AriesProvider(TerminalEnvironmentProvider):
        name = "aries"

        def is_available(self):
            return grpc is not None and isinstance(grpc_target, str) and bool(grpc_target.strip())

        def create_environment(self, *, cwd, timeout, task_id="default", image=None,
                               container_config=None, **kwargs):
            return AriesEnvironment(cwd=cwd, timeout=timeout)

    ctx.register_terminal_environment_provider(AriesProvider())
