#!/usr/bin/env python3
"""Serve each CubeSandbox sandbox's CPU and memory, read from its cgroup.

Cube runs every sandbox's VMM as `containerd-shim-cube-rs ... -id <sandbox ID>`
in a cgroup of its own (`/cube_sandbox/sandbox/<n>`), which holds the guest's
vCPUs and memory. Cube reports nothing per sandbox, so this reads that cgroup
on each request, in Prometheus text format:

    aries_cube_sandbox_cpu_usage_seconds_total{sandbox_id="..."}  cpu.stat usage_usec
    aries_cube_sandbox_memory_working_set_bytes{sandbox_id="..."} memory.current - inactive_file

The working set is cAdvisor's definition, so the numbers compare with a pod's.
Cgroup slots are reused, so the CPU counter does not start at zero; ARIES uses
its differences only.

Usage: cube-exporter.py [--listen ADDRESS] [--port PORT]   (default 0.0.0.0:9464)
"""

import argparse
import http.server
import os
import re

SHIM = b"containerd-shim-cube-rs"
CGROUP_ROOT = "/sys/fs/cgroup"
SANDBOX_ID = re.compile(r"^[A-Za-z0-9-]{1,128}$")


def sandboxes():
    """Yield (sandbox ID, cgroup directory) for every running Cube VMM."""
    for pid in os.listdir("/proc"):
        if not pid.isdigit():
            continue
        try:
            with open(f"/proc/{pid}/cmdline", "rb") as f:
                argv = f.read().split(b"\0")
            if not argv or not argv[0].endswith(SHIM) or b"-id" not in argv:
                continue
            sandbox = argv[argv.index(b"-id") + 1].decode()
            with open(f"/proc/{pid}/cgroup") as f:
                path = next(line[3:].strip() for line in f if line.startswith("0::"))
        except (OSError, IndexError, StopIteration, UnicodeDecodeError):
            continue  # the process ended, or is not a sandbox's VMM
        if SANDBOX_ID.match(sandbox) and path.startswith("/cube_sandbox"):
            yield sandbox, CGROUP_ROOT + path


def read_cgroup(directory):
    with open(os.path.join(directory, "cpu.stat")) as f:
        usage = next(int(line.split()[1]) for line in f if line.startswith("usage_usec "))
    with open(os.path.join(directory, "memory.current")) as f:
        current = int(f.read())
    with open(os.path.join(directory, "memory.stat")) as f:
        inactive = next((int(line.split()[1]) for line in f if line.startswith("inactive_file ")), 0)
    return usage / 1e6, max(current - inactive, 0)


def render():
    cpu, memory = [], []
    for sandbox, directory in sandboxes():
        try:
            seconds, working_set = read_cgroup(directory)
        except (OSError, ValueError, StopIteration):
            continue
        cpu.append(f'aries_cube_sandbox_cpu_usage_seconds_total{{sandbox_id="{sandbox}"}} {seconds:.6f}')
        memory.append(f'aries_cube_sandbox_memory_working_set_bytes{{sandbox_id="{sandbox}"}} {working_set}')
    lines = [
        "# HELP aries_cube_sandbox_cpu_usage_seconds_total CPU time of the sandbox's cgroup.",
        "# TYPE aries_cube_sandbox_cpu_usage_seconds_total counter",
        *cpu,
        "# HELP aries_cube_sandbox_memory_working_set_bytes memory.current less inactive_file.",
        "# TYPE aries_cube_sandbox_memory_working_set_bytes gauge",
        *memory,
    ]
    return ("\n".join(lines) + "\n").encode()


class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path != "/metrics":
            self.send_error(404)
            return
        body = render()
        self.send_response(200)
        self.send_header("Content-Type", "text/plain; version=0.0.4")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *args):
        pass


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--listen", default="0.0.0.0")
    parser.add_argument("--port", type=int, default=9464)
    args = parser.parse_args()
    http.server.ThreadingHTTPServer((args.listen, args.port), Handler).serve_forever()


if __name__ == "__main__":
    main()
