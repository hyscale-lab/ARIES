#!/usr/bin/env python3
"""An OpenAI-compatible model server that records which endpoint was called.

It listens on every port given and answers each chat completion with "ok",
streaming or not. Each request is printed as one JSON line with the time, the
port it arrived on, the bearer key and the model, so a test can tell which
configuration the gateway used.

    fake_model.py 18081 18082 > requests.jsonl
"""
import json
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

lock = threading.Lock()


def record(entry):
    with lock:
        print(json.dumps(entry), flush=True)


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def reply(self, body, status=200, content_type="application/json"):
        data = body.encode() if isinstance(body, str) else body
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        if self.path.rstrip("/").endswith("/models"):
            self.reply(json.dumps({"object": "list", "data": []}))
        else:
            self.reply("{}", 404)

    def do_POST(self):
        length = int(self.headers.get("Content-Length") or 0)
        request = json.loads(self.rfile.read(length) or b"{}")
        auth = self.headers.get("Authorization", "")
        record({
            "t": time.time(),
            "port": self.server.server_address[1],
            "path": self.path,
            "key": auth.removeprefix("Bearer "),
            "model": request.get("model"),
            "stream": bool(request.get("stream")),
        })
        model = request.get("model") or "fake"
        created = int(time.time())
        if not request.get("stream"):
            self.reply(json.dumps({
                "id": "fake", "object": "chat.completion", "created": created, "model": model,
                "choices": [{"index": 0, "finish_reason": "stop",
                             "message": {"role": "assistant", "content": "ok"}}],
                "usage": {"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
            }))
            return
        chunks = [
            {"choices": [{"index": 0, "delta": {"role": "assistant", "content": "ok"}, "finish_reason": None}]},
            {"choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}],
             "usage": {"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2}},
        ]
        body = "".join(
            "data: " + json.dumps({"id": "fake", "object": "chat.completion.chunk", "created": created,
                                   "model": model, **chunk}) + "\n\n"
            for chunk in chunks
        ) + "data: [DONE]\n\n"
        self.reply(body, content_type="text/event-stream")


def main():
    servers = [ThreadingHTTPServer(("0.0.0.0", int(port)), Handler) for port in sys.argv[1:]]
    for server in servers[1:]:
        threading.Thread(target=server.serve_forever, daemon=True).start()
    servers[0].serve_forever()


if __name__ == "__main__":
    main()
