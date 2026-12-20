#!/usr/bin/env python3
"""P3: many OpenClaw VMs restored at once from one snapshot.

    sudo python3 clones.py --work DIR --name s1aries --counts 1,2,4,8,16 --reps 3

Needs the snapshot made by `fcbench.py --config aries snapshot`, run from the
directory that holds DIR (the snapshot names its drives by relative path).
fake_model.py must listen on all of the host's addresses, on 18081 and 18082.

Every clone gets the same guest network as the snapshot (172.16.0.2 on tap0)
inside its own network namespace, fc<i>:
  - its tap has the MAC of the host's tap0, the one the snapshot was taken
    behind (see host_tap_mac);
  - a veth pair links the namespace (10.200.<i>.2) to the host (10.200.<i>.1);
  - the namespace forwards the gateway (18789) and the guest agent (18800)
    from 10.200.<i>.2 to the guest;
  - it forwards the guest's model traffic (172.16.0.1:18081-18082) to the
    host, masqueraded.
Its own copy of the snapshot's disk sits under DIR/clones/<i>/, made before the
clock starts. Firecracker runs with that directory as its working directory,
so the snapshot's relative drive paths resolve to the copy. All clones map the
same memory file privately: pages they only read are shared in the host's page
cache.

Per count and repetition, all clones are started together. Each:
  1. loads and resumes the snapshot;
  2. waits for /readyz;
  3. is given its task through the guest agent: clock, sandbox target, its
     own token by secrets.reload, as fcbench's target-secret;
  4. sends two requests.
Each clone's times go to DIR/clones.jsonl, with:
  - the host's memory before and after;
  - each Firecracker process's RSS and PSS, and its private and shared pages;
  - identity checks: the response ids, the guest's boot_id and a kernel random
    UUID read through the guest agent, and the gateway's device id;
  - random state: Node and OpenSSL values from the guest agent's process, and
    the client random and key share of a TLS ClientHello it sends to a listener
    here (port 18443).
"""
import argparse
import base64
import hashlib
import json
import os
import shutil
import socket
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import fcbench as fb  # noqa: E402


def sh(*cmd, check=True):
    return subprocess.run(cmd, check=check, capture_output=True, text=True).stdout


TLS_PORT = 18443
HELLOS = {}  # clone's address -> {"random", "key_share"}


def parse_hello(data):
    """The client random and the key_share extension of a TLS ClientHello record."""
    random = data[11:43]
    pos = 43
    pos += 1 + data[pos]                                        # session id
    pos += 2 + int.from_bytes(data[pos:pos + 2], "big")         # cipher suites
    pos += 1 + data[pos]                                        # compression
    end = pos + 2 + int.from_bytes(data[pos:pos + 2], "big")
    pos += 2
    share = b""
    while pos + 4 <= end:
        kind, size = int.from_bytes(data[pos:pos + 2], "big"), int.from_bytes(data[pos + 2:pos + 4], "big")
        if kind == 51:
            share = data[pos + 4:pos + 4 + size]
        pos += 4 + size
    return {"random": random.hex(), "key_share": hashlib.sha256(share).hexdigest() if share else None}


def hello_listener():
    server = socket.create_server(("0.0.0.0", TLS_PORT), backlog=64)

    def serve():
        while True:
            conn, peer = server.accept()
            with conn:
                conn.settimeout(5)
                try:
                    data = b""
                    while len(data) < 5 or len(data) < 5 + int.from_bytes(data[3:5], "big"):
                        chunk = conn.recv(65536)
                        if not chunk:
                            break
                        data += chunk
                    HELLOS[peer[0]] = parse_hello(data)
                except (OSError, IndexError):
                    pass
    threading.Thread(target=serve, daemon=True).start()


def host_tap_mac():
    """The MAC of the tap the snapshot was taken behind.

    The restored guest has it in its ARP cache: a tap with any other MAC gets
    no replies until that entry expires, about 9 s.
    """
    return json.loads(sh("ip", "-j", "link", "show", fb.TAP))[0]["address"]


def netns_up(i):
    ns, host, inner = f"fc{i}", f"10.200.{i}.1", f"10.200.{i}.2"
    if subprocess.run(["ip", "netns", "pids", ns], capture_output=True).returncode == 0:
        sh("ip", "netns", "exec", ns, "ip", "link", "set", fb.TAP, "address", host_tap_mac())
        return inner
    sh("ip", "netns", "add", ns)
    sh("ip", "link", "add", f"vfc{i}", "type", "veth", "peer", "name", "veth0", "netns", ns)
    sh("ip", "addr", "add", f"{host}/30", "dev", f"vfc{i}")
    sh("ip", "link", "set", f"vfc{i}", "up")
    run = lambda *c: sh("ip", "netns", "exec", ns, *c)  # noqa: E731
    run("ip", "link", "set", "lo", "up")
    run("ip", "addr", "add", f"{inner}/30", "dev", "veth0")
    run("ip", "link", "set", "veth0", "up")
    run("ip", "tuntap", "add", "dev", fb.TAP, "mode", "tap")
    run("ip", "link", "set", fb.TAP, "address", host_tap_mac())
    run("ip", "addr", "add", f"{fb.HOST_IP}/30", "dev", fb.TAP)
    run("ip", "link", "set", fb.TAP, "up")
    run("ip", "neigh", "replace", fb.GUEST_IP, "lladdr", fb.GUEST_MAC, "nud", "permanent", "dev", fb.TAP)
    run("sysctl", "-q", "-w", "net.ipv4.ip_forward=1")
    run("sysctl", "-q", "-w", "net.ipv4.conf.all.route_localnet=1")
    rules = f"""
table ip aries {{
  chain pre {{
    type nat hook prerouting priority dstnat;
    iifname "veth0" tcp dport {{ 18789, 18800 }} dnat to {fb.GUEST_IP}
    iifname "{fb.TAP}" ip daddr {fb.HOST_IP} tcp dport {{ 18081, 18082, {TLS_PORT} }} dnat to {host}
  }}
  chain post {{
    type nat hook postrouting priority srcnat;
    oifname "veth0" masquerade
    oifname "{fb.TAP}" masquerade
  }}
}}
"""
    subprocess.run(["ip", "netns", "exec", ns, "nft", "-f", "-"], input=rules, text=True, check=True)
    return inner


class Clone:
    def __init__(self, args, i):
        self.args, self.i = args, i
        self.dir = os.path.abspath(os.path.join(args.work, "clones", str(i)))
        self.addr = netns_up(i)
        self.sock = os.path.join(self.dir, "fc.sock")
        self.console = os.path.join(self.dir, "console.log")
        self.proc = None
        self.result = {"clone": i}

    def prepare(self):
        """Copies the snapshot's disk and configuration drive to the paths it recorded, relative to self.dir."""
        work = os.path.join(self.dir, os.path.relpath(self.args.work, self.args.base))
        os.makedirs(work, exist_ok=True)
        sh("cp", "--sparse=always", os.path.join(self.args.work, f"{self.args.name}.disk.ext4"),
           os.path.join(work, f"{self.args.name}-disk.ext4"))
        shutil.copy(os.path.join(self.args.work, "cfg.ext4"), os.path.join(work, "cfg.ext4"))

    def http(self, port, method, path, token=None, body=None, timeout=30):
        request = urllib.request.Request(f"http://{self.addr}:{port}{path}", method=method)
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

    def agent(self, method, path, body=None):
        status, data = self.http(fb.AGENT_PORT, method, path, self.args.agent_token, body, timeout=90)
        return json.loads(data or b"{}")

    def ready(self):
        status, body = self.http(18789, "GET", "/readyz", timeout=1)
        try:
            return status == 200 and json.loads(body).get("ready") is True
        except ValueError:
            return False

    def chat(self, token):
        begin = time.time()
        status, body = self.http(18789, "POST", "/v1/chat/completions", token,
                                 {"model": "openclaw", "messages": [{"role": "user", "content": "say ok"}]}, timeout=120)
        try:
            ident = json.loads(body).get("id")
        except ValueError:
            ident = None
        return [status, round(time.time() - begin, 3), ident]

    def run(self, start, barrier):
        r, t0 = self.result, None
        try:
            barrier.wait()
            t0 = time.time()
            r["start_skew_s"] = round(t0 - start, 3)
            if os.path.exists(self.sock):
                os.remove(self.sock)
            log = open(self.console, "w")
            self.proc = subprocess.Popen(["ip", "netns", "exec", f"fc{self.i}", "firecracker", "--api-sock", self.sock],
                                         cwd=self.dir, stdin=subprocess.DEVNULL, stdout=log, stderr=subprocess.STDOUT)
            while not os.path.exists(self.sock):
                time.sleep(0.002)
            out = sh("curl", "-sS", "--unix-socket", self.sock, "-X", "PUT", "http://localhost/snapshot/load",
                     "-H", "Content-Type: application/json", "-w", "%{http_code}", "-d", json.dumps({
                         "snapshot_path": os.path.abspath(os.path.join(self.args.work, f"{self.args.name}.vmstate")),
                         "mem_backend": {"backend_type": "File",
                                         "backend_path": os.path.abspath(os.path.join(self.args.work, f"{self.args.name}.mem"))},
                         "resume_vm": True}))
            if not out.endswith("204"):
                raise RuntimeError(f"snapshot load: {out}")
            r["load_resume_s"] = round(time.time() - t0, 3)
            deadline = time.time() + 120
            while not self.ready() and time.time() < deadline:
                time.sleep(0.005)
            r["ready_s"] = round(time.time() - t0, 3)
            if self.args.reseed:
                begin = time.time()
                r["reseed"] = self.agent("POST", "/reseed")
                r["reseed_s"] = round(time.time() - begin, 3)
            self.agent("POST", "/clock", {"epoch_ms": int(time.time() * 1000)})
            task_token = "task-" + os.urandom(12).hex()
            secrets = {"modelKeyA": "key-neutral", "modelKeyB": "key-task", "tokenA": task_token, "tokenB": "token-b"}
            config = fb.aries_config(f"aries@10.0.1.4:{41000 + self.i}", "/tokenA")
            enc = lambda v: base64.b64encode(v.encode()).decode()  # noqa: E731
            self.agent("POST", "/files", {"files": {"secrets.json": {"content": enc(json.dumps(secrets)), "mode": 0o600}}})
            self.agent("POST", "/files", {"files": {"openclaw.json": {"content": enc(json.dumps(config)), "mode": 0o600}}})
            r["secrets_reload_ms"] = self.agent("POST", "/secrets-reload", {"token": fb.SNAPSHOT_TOKEN}).get("ms")
            deadline = time.time() + 60
            while time.time() < deadline:
                if self.http(18789, "GET", "/v1/models", task_token, timeout=2)[0] == 200 and \
                        self.http(18789, "GET", "/v1/models", fb.SNAPSHOT_TOKEN, timeout=2)[0] == 401:
                    break
                time.sleep(0.01)
            r["applied_s"] = round(time.time() - t0, 3)
            r["first_request"] = self.chat(task_token)
            r["first_answer_s"] = round(time.time() - t0, 3)
            r["second_request"] = self.chat(task_token)
            r["done_s"] = round(time.time() - t0, 3)
            r["ok"] = r["first_request"][0] == 200 and r["second_request"][0] == 200
        except Exception as error:  # noqa: BLE001
            r["error"] = repr(error)

    def identity(self):
        """What should differ between clones, read inside the guest."""
        out = {}
        reading = self.agent("POST", "/read", {"paths": ["/proc/sys/kernel/random/boot_id",
                                                          "/proc/sys/kernel/random/uuid",
                                                          "/home/node/.openclaw/identity/device.json"]})
        files = reading.get("files", {})
        out["boot_id"] = files.get("/proc/sys/kernel/random/boot_id", "").strip()
        out["kernel_uuid"] = files.get("/proc/sys/kernel/random/uuid", "").strip()
        try:
            out["device_id"] = json.loads(files.get("/home/node/.openclaw/identity/device.json", "{}")).get("deviceId")
        except ValueError:
            out["device_id"] = None
        for key in ("node_uuid", "node_uuid_uncached", "openssl_bytes", "math_random"):
            out[key] = reading.get(key)
        HELLOS.pop(self.addr, None)
        self.agent("POST", "/tls-hello", {"host": fb.HOST_IP, "port": TLS_PORT})
        hello = HELLOS.get(self.addr, {})
        out["tls_random"], out["tls_key_share"] = hello.get("random"), hello.get("key_share")
        return out

    def memory(self):
        pid = self.vmm_pid()
        mem = {}
        with open(f"/proc/{pid}/smaps_rollup") as handle:
            for line in handle:
                parts = line.split()
                if parts[0].rstrip(":") in ("Rss", "Pss", "Shared_Clean", "Shared_Dirty", "Private_Clean",
                                            "Private_Dirty", "Anonymous"):
                    mem[parts[0].rstrip(":").lower() + "_mib"] = round(int(parts[1]) / 1024, 1)
        with open(f"/proc/{pid}/stat") as handle:
            fields = handle.read().rsplit(")", 1)[1].split()
        mem["cpu_s"] = (int(fields[11]) + int(fields[12])) / fb.TICK
        return mem

    def vmm_pid(self):
        # `ip netns exec` execs firecracker, so the PID is Firecracker's.
        return self.proc.pid

    def stop(self):
        if self.proc and self.proc.poll() is None:
            self.proc.kill()
            self.proc.wait()


def meminfo():
    values = {}
    with open("/proc/meminfo") as handle:
        for line in handle:
            key, value = line.split(":")
            values[key] = int(value.split()[0]) / 1024
    return {"used_mib": round(values["MemTotal"] - values["MemFree"] - values["Buffers"] - values["Cached"]
                              - values["SReclaimable"], 1),
            "cached_mib": round(values["Cached"], 1), "available_mib": round(values["MemAvailable"], 1)}


def round_of(args, count, rep):
    clones = [Clone(args, i) for i in range(count)]
    for clone in clones:
        clone.prepare()
    sh("sync")
    before = meminfo()
    barrier = threading.Barrier(count)
    start = time.time()
    threads = [threading.Thread(target=clone.run, args=(start, barrier)) for clone in clones]
    for thread in threads:
        thread.start()
    for thread in threads:
        thread.join()
    wall = round(time.time() - start, 3)
    after = meminfo()
    rows = []
    try:
        for clone in clones:
            row = {"phase": "clones", "count": count, "rep": rep, **clone.result}
            if clone.proc and clone.proc.poll() is None:
                row.update(clone.memory())
                try:
                    row.update(clone.identity())
                except Exception as error:  # noqa: BLE001
                    row["identity_error"] = repr(error)
            rows.append(row)
    finally:
        for clone in clones:
            clone.stop()
    summary = {"phase": "round", "count": count, "rep": rep, "wall_s": wall, "mem_before": before, "mem_after": after,
               "host_used_delta_mib": round(after["used_mib"] - before["used_mib"], 1),
               "ok": sum(1 for row in rows if row.get("ok")),
               "distinct_first_ids": len({row.get("first_request", [None] * 3)[2] for row in rows}),
               "distinct_node_uuid": len({row.get("node_uuid") for row in rows}),
               "distinct_node_uuid_uncached": len({row.get("node_uuid_uncached") for row in rows}),
               "distinct_openssl_bytes": len({row.get("openssl_bytes") for row in rows}),
               "distinct_math_random": len({row.get("math_random") for row in rows}),
               "distinct_tls_random": len({row.get("tls_random") for row in rows}),
               "distinct_tls_key_share": len({row.get("tls_key_share") for row in rows}),
               "distinct_kernel_uuid": len({row.get("kernel_uuid") for row in rows}),
               "distinct_boot_id": len({row.get("boot_id") for row in rows}),
               "distinct_device_id": len({row.get("device_id") for row in rows})}
    with open(os.path.join(args.work, "clones.jsonl"), "a") as handle:
        for row in rows + [summary]:
            handle.write(json.dumps(row) + "\n")
            print(json.dumps(row), flush=True)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--work", required=True)
    parser.add_argument("--name", default="s1aries")
    parser.add_argument("--counts", default="1,2,4,8,16")
    parser.add_argument("--reps", type=int, default=3)
    parser.add_argument("--reseed", action="store_true",
                        help="first raise each guest's /dev/sysgenid counter (needs the snapsafe.Dockerfile image)")
    args = parser.parse_args()
    args.base = os.getcwd()
    with open(fb.agent_token_path(args.work)) as handle:
        args.agent_token = handle.read().strip()
    # Keep the snapshot's files in the page cache, as a host serving clones would.
    for name in (f"{args.name}.mem", f"{args.name}.vmstate"):
        sh("dd", f"if={os.path.join(args.work, name)}", "of=/dev/null", "bs=4M", check=False)
    hello_listener()
    for count in [int(c) for c in args.counts.split(",")]:
        for rep in range(args.reps):
            round_of(args, count, rep)
            time.sleep(2)


if __name__ == "__main__":
    main()
