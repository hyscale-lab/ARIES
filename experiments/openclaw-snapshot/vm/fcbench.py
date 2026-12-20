#!/usr/bin/env python3
"""P2: OpenClaw's gateway in a Firecracker VM: fresh boot, snapshot, restore.

    sudo python3 fcbench.py --work DIR boot --reps 5
    sudo python3 fcbench.py --work DIR snapshot
    sudo python3 fcbench.py --work DIR restore --reps 5 [--drop-caches]
    sudo python3 fcbench.py --work DIR --name s1aries --config aries snapshot
    sudo python3 fcbench.py --work DIR --name s1aries inject --variant target-token --reps 5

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
inject    (P4) per repetition: restore, then give the clone a task through
          the guest agent (vm/guest-agent.js) as ARIES would after a fork:
            target        the task's sandbox SSH target only
            target-token  the target and the task's own gateway token under a
                          new secret id, which OpenClaw applies with an
                          in-process restart
            target-secret the target, and the task's token as the new value
                          of the snapshot's secret id, applied with
                          `openclaw secrets reload` (no restart)
          and time it until the gateway accepts the task's token and answers
          a request. Needs a snapshot of the "aries" configuration.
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
GUEST_MAC = "06:00:ac:10:00:02"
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
    # A permanent neighbour entry: when a VM exits, the host's entry for the
    # guest fails, and the next restore's first packets wait about 1 s for ARP
    # to retry. An orchestrator knows each clone's MAC and can do the same.
    run("ip", "neigh", "replace", GUEST_IP, "lladdr", GUEST_MAC, "nud", "permanent", "dev", TAP)


AGENT_PORT = 18800
SNAPSHOT_TOKEN = "token-a"
PLACEHOLDER_TARGET = "aries@192.0.2.1:22"  # TEST-NET-1: nothing answers


def aries_config(target, token_id):
    """The run's configuration as ARIES writes it, with the token as a file SecretRef.

    The model, tools and SSH sandbox are the run's (the same for every task);
    the sandbox target and the token's secret id are the task's.
    """
    cfg = rt.config(HOST_IP, ssh_target=target)
    cfg["gateway"]["auth"]["token"]["id"] = token_id
    return cfg


def config_drive(work, kind="neutral", agent_token=None):
    """A small ext4 image with openclaw.json and secrets.json, the guest's /run/aries."""
    path = os.path.join(work, "cfg.ext4")
    staging = os.path.join(work, "cfg")
    shutil.rmtree(staging, ignore_errors=True)
    os.makedirs(staging)
    cfg = rt.config(HOST_IP) if kind == "neutral" else aries_config(PLACEHOLDER_TARGET, "/tokenA")
    with open(os.path.join(staging, "openclaw.json"), "w") as handle:
        json.dump(cfg, handle, indent=2)
    with open(os.path.join(staging, "secrets.json"), "w") as handle:
        json.dump({"modelKeyA": "key-neutral", "modelKeyB": "key-task", "tokenA": SNAPSHOT_TOKEN, "tokenB": "token-b"}, handle)
    if agent_token:
        with open(os.path.join(staging, "agent.token"), "w") as handle:
            handle.write(agent_token)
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
        "network-interfaces": [{"iface_id": "eth0", "host_dev_name": TAP, "guest_mac": GUEST_MAC}],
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


def chat(token=SNAPSHOT_TOKEN):
    begin = time.time()
    status, _ = http("POST", "/v1/chat/completions", token,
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


def agent_token_path(work):
    return os.path.join(work, "agent.token")


def snapshot(args):
    agent_token = None
    if args.config == "aries":
        agent_token = os.urandom(16).hex()
        with open(agent_token_path(args.work), "w") as handle:
            handle.write(agent_token)
    cfg = config_drive(args.work, args.config, agent_token)
    disk = fresh_disk(args.work, f"{args.name}-disk")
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
                                           "snapshot_path": os.path.join(args.work, f"{args.name}.vmstate"),
                                           "mem_file_path": os.path.join(args.work, f"{args.name}.mem")})
        t2 = time.time()
        result.update({"pause_s": round(t1 - t0, 3), "create_s": round(t2 - t1, 3)})
    finally:
        vm.stop()
    # The snapshot names its disk by path: keep this one as the pristine copy.
    run("cp", "--sparse=always", disk, os.path.join(args.work, f"{args.name}.disk.ext4"))
    result["name"], result["config"] = args.name, args.config
    for name in (f"{args.name}.vmstate", f"{args.name}.mem", f"{args.name}.disk.ext4"):
        path = os.path.join(args.work, name)
        result[f"{name}_mib"] = round(os.stat(path).st_size / 2**20, 1)
        result[f"{name}_allocated_mib"] = round(os.stat(path).st_blocks * 512 / 2**20, 1)
    result["snapshot_disk_path"] = disk
    record(args.work, result)


def restore_vm(args, name="restore"):
    """Copies the snapshot's disk back to the path it recorded, then loads and resumes it."""
    run("cp", "--sparse=always", os.path.join(args.work, f"{args.name}.disk.ext4"),
        os.path.join(args.work, f"{args.name}-disk.ext4"))
    vm = VM(args.work, name)
    begin = time.time()
    vm.start()
    vm.api("PUT", "/snapshot/load", {"snapshot_path": os.path.join(args.work, f"{args.name}.vmstate"),
                                     "mem_backend": {"backend_type": "File",
                                                     "backend_path": os.path.join(args.work, f"{args.name}.mem")},
                                     "resume_vm": True})
    return vm, begin


def agent(method, path, token, body=None):
    request = urllib.request.Request(f"http://{GUEST_IP}:{AGENT_PORT}{path}", method=method)
    request.add_header("Authorization", "Bearer " + token)
    data = None
    if body is not None:
        data = json.dumps(body).encode()
        request.add_header("Content-Type", "application/json")
    try:
        with urllib.request.urlopen(request, data=data, timeout=90) as response:
            return json.loads(response.read())
    except urllib.error.HTTPError as error:
        return {"status": error.code, **json.loads(error.read() or b"{}")}


def b64(value):
    import base64
    return base64.b64encode(value.encode()).decode()


def inject(args):
    with open(agent_token_path(args.work)) as handle:
        agent_token = handle.read().strip()
    for rep in range(args.reps):
        task_token = "task-" + os.urandom(12).hex()
        target = f"aries@10.0.1.4:{40000 + rep}"
        token_id = f"/task{rep}" if args.variant == "target-token" else "/tokenA"
        secrets = {"modelKeyA": "key-neutral", "modelKeyB": "key-task", "tokenA": SNAPSHOT_TOKEN, "tokenB": "token-b",
                   f"task{rep}": task_token}
        if args.variant == "target-secret":
            secrets["tokenA"] = task_token
        files = {"secrets.json": {"content": b64(json.dumps(secrets)), "mode": 0o600},
                 "openclaw.json": {"content": b64(json.dumps(aries_config(target, token_id), indent=2)), "mode": 0o600}}
        use_token = SNAPSHOT_TOKEN if args.variant == "target" else task_token
        vm, begin = restore_vm(args, "inject")
        try:
            loaded = time.time()
            ok = wait_ready(timeout=60, step=0.005)
            readyz = time.time()
            ready_cpu = vm.cpu()
            clock = None
            if args.set_clock:
                clock = agent("POST", "/clock", agent_token, {"epoch_ms": int(time.time() * 1000)})
            clocked = time.time()
            # Secrets first: the configuration names the new secret id.
            agent("POST", "/files", agent_token, {"files": {"secrets.json": files["secrets.json"]}})
            done = agent("POST", "/files", agent_token, {"files": {"openclaw.json": files["openclaw.json"]}})
            written = time.time()
            reload = None
            if args.variant == "target-secret":
                reload = agent("POST", "/secrets-reload", agent_token, {"token": SNAPSHOT_TOKEN, "cli": args.cli})

            def accepted():
                status, _ = http("GET", "/v1/models", use_token, timeout=2)
                return status == 200 and ready()

            applied_ok = wait_until_ok(accepted, 60)
            applied = time.time()
            applied_cpu = vm.cpu()
            if args.variant != "target":
                # The restart is not instant: wait until the old token is refused too.
                wait_until_ok(lambda: http("GET", "/v1/models", SNAPSHOT_TOKEN, timeout=2)[0] == 401, 10)
            first = chat(use_token)
            answered = time.time()
            second = chat(use_token)
            result = {"phase": "inject", "variant": args.variant, "rep": rep, "ready": ok, "applied_ok": applied_ok,
                      "load_resume_s": round(loaded - begin, 3), "ready_s": round(readyz - begin, 3),
                      "clock_s": round(clocked - readyz, 3), "inject_s": round(written - clocked, 3),
                      "applied_s": round(applied - begin, 3), "secrets_reload": reload,
                      "ready_cpu_s": ready_cpu, "applied_cpu_s": applied_cpu,
                      "guest_clock_behind_s": round((clocked - clock["before"] / 1000) if clock else (written - done["at"] / 1000), 1),
                      "guest_clock_after_s": round(done["at"] / 1000 - written, 3),
                      "first_request": first, "first_answer_s": round(answered - begin, 3), "second_request": second,
                      "old_token_status": http("GET", "/v1/models", SNAPSHOT_TOKEN, timeout=2)[0],
                      "new_token_status": http("GET", "/v1/models", use_token, timeout=2)[0],
                      "cpu_s": vm.cpu(), "rss_mib": vm.rss_mib()}
            listing = agent("GET", "/ls?dir=agents/main/sessions", agent_token)["files"]
            result["session_files"] = len(listing)
            result["session_transcripts"] = sum(1 for f in listing if f["path"].endswith(".jsonl")
                                                and not f["path"].endswith("trajectory.jsonl"))
        finally:
            vm.stop()
        # What the gateway logged about the change (ANSI colours stripped).
        import re
        with open(vm.console, errors="replace") as handle:
            text = re.sub(r"\x1b\[[0-9;]*m", "", handle.read())
        result["reload_log"] = [line.strip()[:200] for line in text.splitlines()
                                if re.search(r"config change|reload|restart|SIGUSR1|\[gateway\] ready", line)]
        record(args.work, result)


def wait_until_ok(predicate, timeout, step=0.01):
    deadline = time.time() + timeout
    while time.time() < deadline:
        if predicate():
            return True
        time.sleep(step)
    return False


def restore(args):
    pristine = os.path.join(args.work, f"{args.name}.disk.ext4")
    disk = os.path.join(args.work, f"{args.name}-disk.ext4")  # the path the snapshot recorded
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
            vm.api("PUT", "/snapshot/load", {"snapshot_path": os.path.join(args.work, f"{args.name}.vmstate"),
                                             "mem_backend": {"backend_type": "File",
                                                             "backend_path": os.path.join(args.work, f"{args.name}.mem")},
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
    parser.add_argument("--name", default="s1", help="the snapshot's file names in the work directory")
    parser.add_argument("--config", choices=("neutral", "aries"), default="neutral",
                        help="snapshot: the configuration the VM boots with")
    sub = parser.add_subparsers(dest="command", required=True)
    p = sub.add_parser("boot")
    p.add_argument("--reps", type=int, default=5)
    p = sub.add_parser("snapshot")
    p.add_argument("--settle", type=float, default=30)
    p = sub.add_parser("inject")
    p.add_argument("--reps", type=int, default=5)
    p.add_argument("--variant", choices=("target", "target-token", "target-secret"), default="target-token")
    p.add_argument("--cli", action="store_true",
                   help="target-secret: reload through the openclaw CLI, not the agent's warm gateway client")
    p.add_argument("--no-clock", dest="set_clock", action="store_false",
                   help="leave the guest's clock at the snapshot's time")
    p = sub.add_parser("restore")
    p.add_argument("--reps", type=int, default=5)
    p.add_argument("--drop-caches", action="store_true")
    args = parser.parse_args()
    ensure_tap()
    {"boot": boot, "snapshot": snapshot, "restore": restore, "inject": inject}[args.command](args)


if __name__ == "__main__":
    main()
