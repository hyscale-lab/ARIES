#!/usr/bin/env python3
"""P2: OpenClaw's gateway in a Firecracker VM: fresh boot, snapshot, restore.

    sudo python3 fcbench.py --work DIR boot --reps 5
    sudo python3 fcbench.py --work DIR snapshot
    sudo python3 fcbench.py --work DIR restore --reps 5 [--drop-caches]

DIR holds rootfs.ext4 from build-rootfs.sh and vmlinux. The guest gets 2 vCPUs
and 4 GiB, as the harness pod does, and reaches the host at 172.16.0.1 through
tap0, where fake_model.py should listen on 18081 and 18082. Its configuration
drive holds the neutral configuration from p1/reload_test.py.

boot      a fresh VM per repetition: Firecracker started until /readyz is
          ready, then one request (a gateway's first, which sets up its
          workspace) and a second one.
snapshot  boots once, sends two warm-up requests, idles --settle seconds so
          start-up's background work ends, then pauses the VM and writes a
          full snapshot (VM state and guest memory). This is S1: warm, with
          the run's model configuration, before any task.
restore   per repetition, a new Firecracker process loads the snapshot,
          resumes it, and is timed until /readyz is ready and until a request
          is answered. Its disk is a fresh copy of the one the snapshot was
          taken with, made before the clock starts.
Every result is printed and appended to DIR/results.jsonl. The Firecracker
process's CPU-seconds include its vCPU threads.
"""
import argparse
import json
import os
import shutil
import subprocess
import sys
import time
import urllib.error
import urllib.request

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "p1"))
import reload_test as rt  # noqa: E402

HOST_IP, GUEST_IP = "172.16.0.1", "172.16.0.2"
TAP = "tap0"
GATEWAY = f"http://{GUEST_IP}:18789"
TICK = os.sysconf("SC_CLK_TCK")
BOOT_ARGS = ("console=ttyS0 reboot=k panic=1 pci=off root=/dev/vda rw init=/aries/init "
             f"ip={GUEST_IP}::{HOST_IP}:255.255.255.252:openclaw:eth0:off")


def run(*cmd, **kw):
    return subprocess.run(cmd, check=True, capture_output=True, text=True, **kw).stdout


def ensure_tap():
    if subprocess.run(["ip", "link", "show", TAP], capture_output=True).returncode != 0:
        run("ip", "tuntap", "add", "dev", TAP, "mode", "tap")
        run("ip", "addr", "add", f"{HOST_IP}/30", "dev", TAP)
    run("ip", "link", "set", TAP, "up")


def config_drive(work):
    """A small ext4 image with openclaw.json and secrets.json, the guest's /run/aries."""
    path = os.path.join(work, "cfg.ext4")
    staging = os.path.join(work, "cfg")
    shutil.rmtree(staging, ignore_errors=True)
    os.makedirs(staging)
    with open(os.path.join(staging, "openclaw.json"), "w") as handle:
        json.dump(rt.config(HOST_IP), handle, indent=2)
    with open(os.path.join(staging, "secrets.json"), "w") as handle:
        json.dump({"modelKeyA": "key-neutral", "modelKeyB": "key-task", "tokenA": "token-a", "tokenB": "token-b"}, handle)
    if os.path.exists(path):
        os.remove(path)
    run("truncate", "-s", "16M", path)
    run("mkfs.ext4", "-q", "-F", "-d", staging, path)
    return path


def vm_config(work, disk, cfg):
    return {
        "boot-source": {"kernel_image_path": os.path.join(work, "vmlinux"), "boot_args": BOOT_ARGS},
        "drives": [
            {"drive_id": "rootfs", "path_on_host": disk, "is_root_device": True, "is_read_only": False},
            {"drive_id": "cfg", "path_on_host": cfg, "is_root_device": False, "is_read_only": True},
        ],
        "machine-config": {"vcpu_count": 2, "mem_size_mib": 4096, "smt": False},
        "network-interfaces": [{"iface_id": "eth0", "host_dev_name": TAP, "guest_mac": "06:00:ac:10:00:02"}],
        "entropy": {},
    }


class VM:
    def __init__(self, work, name):
        self.work, self.name = work, name
        self.sock = os.path.join(work, f"{name}.sock")
        self.console = os.path.join(work, f"{name}.console.log")
        self.proc = None

    def start(self, config=None):
        if os.path.exists(self.sock):
            os.remove(self.sock)
        args = ["firecracker", "--api-sock", self.sock]
        if config is not None:
            path = os.path.join(self.work, f"{self.name}.json")
            with open(path, "w") as handle:
                json.dump(config, handle, indent=2)
            args += ["--config-file", path]
        log = open(self.console, "w")
        self.proc = subprocess.Popen(args, stdin=subprocess.DEVNULL, stdout=log, stderr=subprocess.STDOUT)
        deadline = time.time() + 5
        while not os.path.exists(self.sock) and time.time() < deadline:
            time.sleep(0.002)

    def api(self, method, path, body=None):
        cmd = ["curl", "-sS", "--unix-socket", self.sock, "-X", method, f"http://localhost{path}",
               "-H", "Content-Type: application/json", "-w", "\n%{http_code}"]
        if body is not None:
            cmd += ["-d", json.dumps(body)]
        out = run(*cmd).rsplit("\n", 1)
        if not out[-1].startswith("2"):
            raise RuntimeError(f"{method} {path}: {out}")
        return out[0]

    def cpu(self):
        with open(f"/proc/{self.proc.pid}/stat") as handle:
            fields = handle.read().rsplit(")", 1)[1].split()
        return (int(fields[11]) + int(fields[12])) / TICK

    def rss_mib(self):
        with open(f"/proc/{self.proc.pid}/status") as handle:
            for line in handle:
                if line.startswith("VmRSS"):
                    return int(line.split()[1]) / 1024
        return None

    def stop(self):
        if self.proc and self.proc.poll() is None:
            self.proc.kill()
            self.proc.wait()


def http(method, path, token=None, body=None, timeout=60):
    request = urllib.request.Request(GATEWAY + path, method=method)
    if token:
        request.add_header("Authorization", "Bearer " + token)
    data = None
    if body is not None:
        data = json.dumps(body).encode()
        request.add_header("Content-Type", "application/json")
    try:
        with urllib.request.urlopen(request, data=data, timeout=timeout) as response:
            return response.status, response.read()
    except urllib.error.HTTPError as error:
        return error.code, error.read()
    except (urllib.error.URLError, ConnectionError, TimeoutError, OSError):
        return None, b""


def ready():
    status, body = http("GET", "/readyz", timeout=1)
    try:
        return status == 200 and json.loads(body).get("ready") is True
    except ValueError:
        return False


def wait_ready(timeout=240, step=0.02):
    deadline = time.time() + timeout
    while time.time() < deadline:
        if ready():
            return True
        time.sleep(step)
    return False


def chat():
    begin = time.time()
    status, _ = http("POST", "/v1/chat/completions", "token-a",
                     {"model": "openclaw", "messages": [{"role": "user", "content": "say ok"}]})
    return status, round(time.time() - begin, 3)


def record(work, result):
    print(json.dumps(result), flush=True)
    with open(os.path.join(work, "results.jsonl"), "a") as handle:
        handle.write(json.dumps(result) + "\n")


def fresh_disk(work, name):
    disk = os.path.join(work, f"{name}.ext4")
    run("cp", "--sparse=always", os.path.join(work, "rootfs.ext4"), disk)
    return disk


def boot(args):
    cfg = config_drive(args.work)
    for rep in range(args.reps):
        disk = fresh_disk(args.work, "boot")
        vm = VM(args.work, "boot")
        try:
            begin = time.time()
            vm.start(vm_config(args.work, disk, cfg))
            ok = wait_ready()
            result = {"phase": "boot", "rep": rep, "ready": ok, "ready_s": round(time.time() - begin, 3),
                      "ready_cpu_s": vm.cpu()}
            result["first_request"] = chat()
            result["second_request"] = chat()
            result["rss_mib"] = vm.rss_mib()
            result["guest_init_line"] = next((line.strip() for line in open(vm.console) if "aries-init" in line), None)
        finally:
            vm.stop()
        record(args.work, result)


def snapshot(args):
    cfg = config_drive(args.work)
    disk = fresh_disk(args.work, "snap-disk")
    vm = VM(args.work, "snap")
    try:
        begin = time.time()
        vm.start(vm_config(args.work, disk, cfg))
        if not wait_ready():
            raise RuntimeError("gateway never became ready")
        result = {"phase": "snapshot", "ready_s": round(time.time() - begin, 3)}
        result["warmup"] = [chat(), chat()]
        time.sleep(args.settle)
        result["rss_mib_before"] = vm.rss_mib()
        t0 = time.time()
        vm.api("PATCH", "/vm", {"state": "Paused"})
        t1 = time.time()
        vm.api("PUT", "/snapshot/create", {"snapshot_type": "Full",
                                           "snapshot_path": os.path.join(args.work, "s1.vmstate"),
                                           "mem_file_path": os.path.join(args.work, "s1.mem")})
        t2 = time.time()
        result.update({"pause_s": round(t1 - t0, 3), "create_s": round(t2 - t1, 3)})
    finally:
        vm.stop()
    # The snapshot names its disk by path: keep this one as the pristine copy.
    run("cp", "--sparse=always", disk, os.path.join(args.work, "s1.disk.ext4"))
    for name in ("s1.vmstate", "s1.mem", "s1.disk.ext4"):
        path = os.path.join(args.work, name)
        result[f"{name}_mib"] = round(os.stat(path).st_size / 2**20, 1)
        result[f"{name}_allocated_mib"] = round(os.stat(path).st_blocks * 512 / 2**20, 1)
    result["snapshot_disk_path"] = disk
    record(args.work, result)


def restore(args):
    pristine = os.path.join(args.work, "s1.disk.ext4")
    disk = os.path.join(args.work, "snap-disk.ext4")  # the path the snapshot recorded
    for rep in range(args.reps):
        run("cp", "--sparse=always", pristine, disk)
        if args.drop_caches:
            run("sync")
            with open("/proc/sys/vm/drop_caches", "w") as handle:
                handle.write("3\n")
        vm = VM(args.work, "restore")
        try:
            begin = time.time()
            vm.start()
            started = time.time()
            vm.api("PUT", "/snapshot/load", {"snapshot_path": os.path.join(args.work, "s1.vmstate"),
                                             "mem_backend": {"backend_type": "File",
                                                             "backend_path": os.path.join(args.work, "s1.mem")},
                                             "resume_vm": True})
            loaded = time.time()
            ok = wait_ready(timeout=60, step=0.005)
            readyz = time.time()
            result = {"phase": "restore", "rep": rep, "drop_caches": args.drop_caches, "ready": ok,
                      "process_s": round(started - begin, 3), "load_resume_s": round(loaded - begin, 3),
                      "ready_s": round(readyz - begin, 3), "ready_cpu_s": vm.cpu()}
            result["first_request"] = chat()
            result["second_request"] = chat()
            result["rss_mib"] = vm.rss_mib()
        finally:
            vm.stop()
        record(args.work, result)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--work", required=True)
    sub = parser.add_subparsers(dest="command", required=True)
    p = sub.add_parser("boot")
    p.add_argument("--reps", type=int, default=5)
    p = sub.add_parser("snapshot")
    p.add_argument("--settle", type=float, default=30)
    p = sub.add_parser("restore")
    p.add_argument("--reps", type=int, default=5)
    p.add_argument("--drop-caches", action="store_true")
    args = parser.parse_args()
    ensure_tap()
    {"boot": boot, "snapshot": snapshot, "restore": restore}[args.command](args)


if __name__ == "__main__":
    main()
