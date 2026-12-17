#!/usr/bin/env python3
"""Which threads do the work after a models change? Per-thread CPU of the gateway.

Starts a gateway from the neutral configuration, waits until it is ready and
quiet, rewrites openclaw.json with the task's model (as reload_test.py's
"models" variant), and records each thread's CPU-seconds (by thread name) in
the --window seconds after the change, plus threads that appeared.

    sudo python3 thread_probe.py --image IMAGE --host-ip 172.17.0.1
"""
import argparse
import collections
import json
import os
import shutil
import subprocess
import tempfile
import time

import reload_test as rt

TICK = os.sysconf("SC_CLK_TCK")


def threads(pid):
    """{tid: (name, cpu_seconds)} for every thread of every process in the container."""
    result = {}
    for proc in os.listdir("/proc"):
        if not proc.isdigit():
            continue
        try:
            with open(f"/proc/{proc}/status") as handle:
                ns = next((line for line in handle if line.startswith("NSpid")), "")
        except OSError:
            continue
        if not ns or not in_container(int(proc), pid):
            continue
        for tid in os.listdir(f"/proc/{proc}/task"):
            try:
                with open(f"/proc/{proc}/task/{tid}/stat") as handle:
                    stat = handle.read()
            except OSError:
                continue
            name = stat[stat.index("(") + 1:stat.rindex(")")]
            fields = stat[stat.rindex(")") + 2:].split()
            result[int(tid)] = (name, (int(fields[11]) + int(fields[12])) / TICK)
    return result


def in_container(proc, init_pid):
    try:
        return os.readlink(f"/proc/{proc}/ns/pid") == os.readlink(f"/proc/{init_pid}/ns/pid")
    except OSError:
        return False


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--image", required=True)
    parser.add_argument("--host-ip", required=True)
    parser.add_argument("--window", type=float, default=15)
    args = parser.parse_args()
    workdir = tempfile.mkdtemp(prefix="oc-probe-")
    os.chown(workdir, 1000, 1000)
    cfg = os.path.join(workdir, "openclaw.json")
    rt.write_json(os.path.join(workdir, "secrets.json"),
                  {"modelKeyA": "key-neutral", "modelKeyB": "key-task", "tokenA": "a", "tokenB": "b"})
    rt.write_json(cfg, rt.config(args.host_ip))
    container = subprocess.run(
        ["docker", "run", "-d", "--rm", "--cpus", "2", "--memory", "4096m",
         "-p", f"127.0.0.1:{rt.GATEWAY_PORT}:{rt.GATEWAY_PORT}", "-v", f"{workdir}:/run/aries",
         "-e", "OPENCLAW_CONFIG_PATH=/run/aries/openclaw.json", args.image,
         "openclaw", "gateway", "run", "--port", str(rt.GATEWAY_PORT), "--bind", "lan"],
        check=True, capture_output=True, text=True).stdout.strip()
    try:
        pid = int(subprocess.run(["docker", "inspect", "-f", "{{.State.Pid}}", container],
                                 capture_output=True, text=True).stdout)
        rt.wait_until(rt.ready, 180)
        for _ in range(3):
            rt.chat("a")
        time.sleep(30)  # let start-up's own background work finish
        before = threads(pid)
        cgroup_before = rt.cpu_usec(container)
        rt.write_json(cfg, rt.config(args.host_ip, task_model=True))
        samples = []
        begin = time.time()
        while time.time() - begin < args.window:
            time.sleep(1)
            samples.append((round(time.time() - begin, 1), threads(pid)))
        cgroup_cpu = (rt.cpu_usec(container) - cgroup_before) / 1e6
        after = samples[-1][1]
        by_name = collections.Counter()
        for tid, (name, cpu) in after.items():
            by_name[name] += cpu - before.get(tid, (name, 0.0))[1]
        new = sorted({name for tid, (name, _) in after.items() if tid not in before})
        seen = {tid for _, snap in samples for tid in snap}
        transient = sorted({snap[tid][0] for _, snap in samples for tid in snap if tid not in before and tid not in after})
        print(json.dumps({
            "cgroup_cpu_s": round(cgroup_cpu, 2),
            "cpu_by_thread_name": {k: round(v, 2) for k, v in by_name.most_common() if v > 0.05},
            "threads_before": len(before), "threads_after": len(after), "threads_seen": len(seen),
            "new_thread_names": new, "short_lived_thread_names": transient,
            "cpu_per_second": [round(sum(c for _, c in snap.values()) - sum(c for _, c in before.values()), 1)
                               for _, snap in samples],
        }, indent=1))
        logs = subprocess.run(["docker", "logs", container], capture_output=True, text=True)
        print("\n".join(line[:200] for line in (logs.stdout + logs.stderr).splitlines()
                        if "reload" in line or "worker" in line.lower())[-3000:])
    finally:
        subprocess.run(["docker", "rm", "-f", container], capture_output=True)
        shutil.rmtree(workdir, ignore_errors=True)


if __name__ == "__main__":
    main()
