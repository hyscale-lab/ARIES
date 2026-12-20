#!/usr/bin/env python3
"""P1: can a warm OpenClaw gateway take a task's configuration without a cold start?

Each repetition starts a fresh gateway container from a neutral configuration,
times its cold start, sends three warm-up requests, and then applies one
change (the variant) by rewriting openclaw.json:

  none         no change: the control for the request loop's own cost
  models       the model endpoint, model id and model key (hot-applied fields)
  tools        the tool deny list only (hot-applied)
  hot-all      models and tools together: everything per task except the token
  restart-all  hot-all plus the gateway token, a restart-class field, at once
  token        the gateway token only: what a restart costs by itself
  sandbox      the sandbox's SSH target only, the one field ARIES's
               configuration changes per task within a run; both
               configurations use the SSH sandbox backend, and no requests
               are sent because no sandbox is behind either target

Two modes measure what follows the write:

  loop  chat completions back to back for --window seconds, as if requests
        were in flight while the change lands. OpenClaw defers a restart
        until in-flight operations finish, so here a restart can starve.
  idle  what a freshly forked clone would see: no requests until the gateway
        logs that it applied the change (hot reload applied, or ready again
        after a restart), then --idle seconds more without requests, to catch
        background work, then three requests.

Each request records when it started, how long it took, and which endpoint and
model the fake model server saw. The container's cgroup gives CPU-seconds and memory for
the cold start and for each phase.

Run on a Docker host with fake_model.py listening on the two model ports:

    sudo python3 reload_test.py --image aries-local/openclaw:snap --host-ip 172.17.0.1 \
        --model-log requests.jsonl --mode idle --reps 5 --out results.jsonl --log-dir logs
"""
import argparse
import json
import os
import shutil
import subprocess
import tempfile
import time
import urllib.error
import urllib.request

GATEWAY_PORT = 18789
NEUTRAL_PORT, TASK_PORT = 18081, 18082
DENY = ["read", "write", "edit", "apply_patch", "sessions_spawn", "sessions_yield"]
TASK_DENY = DENY + ["exec", "process"]
VARIANTS = ("none", "models", "tools", "hot-all", "restart-all", "token", "sandbox")
SSH_SANDBOX = {"mode": "all", "scope": "shared", "backend": "ssh", "workspaceAccess": "rw",
               "ssh": {"command": "ssh", "workspaceRoot": "/aries/openclaw",
                       "strictHostKeyChecking": False, "updateHostKeys": False}}


def config(host_ip, task_model=False, task_tools=False, task_token=False, ssh_target=None):
    port, model, key_id = (TASK_PORT, "task-model", "/modelKeyB") if task_model else (NEUTRAL_PORT, "neutral", "/modelKeyA")
    return {
        "gateway": {
            "mode": "local",
            "auth": {"mode": "token", "token": {"source": "file", "provider": "aries",
                                                "id": "/tokenB" if task_token else "/tokenA"}},
            "reload": {"mode": "hybrid", "debounceMs": 300},
            "http": {"endpoints": {"chatCompletions": {"enabled": True}}},
        },
        "secrets": {"providers": {"aries": {"source": "file", "path": "/run/aries/secrets.json", "mode": "json"}}},
        "models": {"mode": "merge", "providers": {"aries": {
            "baseUrl": f"http://{host_ip}:{port}/v1",
            "apiKey": {"source": "file", "provider": "aries", "id": key_id},
            "api": "openai-completions",
            "models": [{"id": model, "name": model}],
        }}},
        "agents": {"defaults": {"model": {"primary": "aries/" + model},
                                "sandbox": ({**SSH_SANDBOX, "ssh": {**SSH_SANDBOX["ssh"], "target": ssh_target}}
                                            if ssh_target else {"mode": "off"})}},
        "tools": {"deny": TASK_DENY if task_tools else DENY},
    }


def variant_config(host_ip, variant):
    return {
        "none": lambda: config(host_ip),
        "models": lambda: config(host_ip, task_model=True),
        "tools": lambda: config(host_ip, task_tools=True),
        "hot-all": lambda: config(host_ip, task_model=True, task_tools=True),
        "restart-all": lambda: config(host_ip, task_model=True, task_tools=True, task_token=True),
        "token": lambda: config(host_ip, task_token=True),
        "sandbox": lambda: config(host_ip, ssh_target="aries@10.255.0.2:40002"),
    }[variant]()


def base_config(host_ip, variant):
    if variant == "sandbox":
        return config(host_ip, ssh_target="aries@10.255.0.1:40001")
    return config(host_ip)


def write_json(path, value):
    tmp = path + ".tmp"
    with open(tmp, "w") as handle:
        json.dump(value, handle, indent=2)
    os.chown(tmp, 1000, 1000)
    os.chmod(tmp, 0o600)
    os.replace(tmp, path)


def http(method, path, token=None, body=None, timeout=30):
    request = urllib.request.Request(f"http://127.0.0.1:{GATEWAY_PORT}{path}", method=method)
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
    if status != 200:
        return False
    try:
        return json.loads(body).get("ready") is True
    except ValueError:
        return False


def chat(token):
    return http("POST", "/v1/chat/completions", token,
                {"model": "openclaw", "messages": [{"role": "user", "content": "say ok"}]}, timeout=60)[0]


def cpu_usec(container_id):
    with open(f"/sys/fs/cgroup/system.slice/docker-{container_id}.scope/cpu.stat") as handle:
        for line in handle:
            if line.startswith("usage_usec"):
                return int(line.split()[1])
    return 0


def memory_mib(container_id):
    """The container's memory now and at its peak, and the anonymous and file parts now."""
    base = f"/sys/fs/cgroup/system.slice/docker-{container_id}.scope/"
    with open(base + "memory.current") as handle:
        now = int(handle.read())
    with open(base + "memory.peak") as handle:
        peak = int(handle.read())
    stat = {}
    with open(base + "memory.stat") as handle:
        for line in handle:
            key, value = line.split()
            stat[key] = int(value)
    mib = 1 << 20
    return {"current": round(now / mib), "peak": round(peak / mib),
            "anon": round(stat["anon"] / mib), "file": round(stat["file"] / mib)}


def model_hits(log_path, since, until):
    with open(log_path) as handle:
        entries = [json.loads(line) for line in handle if line.strip()]
    return [entry for entry in entries if since <= entry["t"] <= until]


def wait_until(predicate, timeout, step=0.05):
    deadline = time.time() + timeout
    while time.time() < deadline:
        if predicate():
            return True
        time.sleep(step)
    return False


def request_loop(args, tokens, origin):
    """Chat completions back to back until the window ends; the first token that is accepted wins."""
    records = []
    while time.time() - origin < args.window:
        begin = time.time()
        status = None
        for token in tokens:
            status = chat(token)
            if status not in (401, 403):
                break
        end = time.time()
        hits = model_hits(args.model_log, begin, end + 0.05)
        records.append({
            "start": round(begin - origin, 3), "duration": round(end - begin, 3), "status": status,
            "port": hits[-1]["port"] if hits else None, "model": hits[-1]["model"] if hits else None,
        })
        if status is None:
            time.sleep(0.1)
    return records


APPLIED = ("config hot reload applied", "config reload skipped")


def gateway_log(container):
    logs = subprocess.run(["docker", "logs", container], capture_output=True, text=True)
    return logs.stdout + logs.stderr


def wait_applied(container, variant, timeout=60):
    """Seconds until the gateway logs that it applied the change, or None."""
    begin = time.time()
    while time.time() - begin < timeout:
        log = gateway_log(container)
        if variant in ("restart-all", "token"):
            if log.count("[gateway] ready") >= 2:
                return time.time() - begin
        elif variant in ("models", "hot-all", "tools", "sandbox"):
            after = log.split("config change detected", 1)
            if len(after) == 2 and any(marker in after[1] for marker in APPLIED):
                return time.time() - begin
        time.sleep(0.05)
    return None


def idle_phase(args, container, variant, tokens, origin, result):
    applied = wait_applied(container, variant) if variant != "none" else 0.0
    result["applied_s"] = round(applied, 3) if applied is not None else None
    result["applied_cpu_s"] = (cpu_usec(container) - result["_cpu_before"]) / 1e6
    time.sleep(args.idle)
    result["idle_cpu_s"] = (cpu_usec(container) - result["_cpu_before"]) / 1e6 - result["applied_cpu_s"]
    records = []
    for _ in range(0 if variant == "sandbox" else 3):
        begin = time.time()
        status = None
        for token in tokens:
            status = chat(token)
            if status not in (401, 403):
                break
        end = time.time()
        hits = model_hits(args.model_log, begin, end + 0.05)
        records.append({
            "start": round(begin - origin, 3), "duration": round(end - begin, 3), "status": status,
            "port": hits[-1]["port"] if hits else None, "model": hits[-1]["model"] if hits else None,
        })
    return records


def one_rep(args, variant, rep):
    workdir = tempfile.mkdtemp(prefix="oc-p1-")
    os.chown(workdir, 1000, 1000)
    secrets = {"modelKeyA": "key-neutral", "modelKeyB": "key-task", "tokenA": f"token-a-{rep}", "tokenB": f"token-b-{rep}"}
    cfg_path = os.path.join(workdir, "openclaw.json")
    write_json(os.path.join(workdir, "secrets.json"), secrets)
    write_json(cfg_path, base_config(args.host_ip, variant))
    result = {"variant": variant, "rep": rep}

    started = time.time()
    container = subprocess.run(
        ["docker", "run", "-d", "--rm", "--cpus", str(args.cpus), "--memory", f"{args.memory_mib}m",
         "-p", f"127.0.0.1:{GATEWAY_PORT}:{GATEWAY_PORT}", "-v", f"{workdir}:/run/aries",
         "-e", "OPENCLAW_CONFIG_PATH=/run/aries/openclaw.json", args.image,
         "openclaw", "gateway", "run", "--port", str(GATEWAY_PORT), "--bind", "lan"],
        check=True, capture_output=True, text=True).stdout.strip()
    try:
        if not wait_until(ready, 180):
            raise RuntimeError("gateway never became ready")
        result["cold_s"] = round(time.time() - started, 3)
        result["cold_cpu_s"] = cpu_usec(container) / 1e6
        result["cold_mem_mib"] = memory_mib(container)

        warmup = []
        for _ in range(0 if variant == "sandbox" else 3):
            begin = time.time()
            chat(secrets["tokenA"])
            warmup.append(round(time.time() - begin, 3))
        result["warmup_s"] = warmup
        result["warm_mem_mib"] = memory_mib(container)
        time.sleep(args.settle)

        cpu_before = cpu_usec(container)
        result["_cpu_before"] = cpu_before
        origin = time.time()
        write_json(cfg_path, variant_config(args.host_ip, variant))
        tokens = [secrets["tokenB"], secrets["tokenA"]]
        if args.mode == "loop":
            records = request_loop(args, tokens, origin)
        else:
            records = idle_phase(args, container, variant, tokens, origin, result)
        del result["_cpu_before"]
        result["window_cpu_s"] = (cpu_usec(container) - cpu_before) / 1e6
        result["requests"] = records
        task = [r for r in records if r["port"] == TASK_PORT and r["model"] == "task-model" and r["status"] == 200]
        result["first_task_request_end_s"] = round(task[0]["start"] + task[0]["duration"], 3) if task else None
        result["stale_requests"] = sum(1 for r in records if variant in ("models", "hot-all", "restart-all")
                                       and r["port"] == NEUTRAL_PORT and r["start"] > 0.5)
        result["mode"] = args.mode
        result["old_token_status"] = http("GET", "/v1/models", secrets["tokenA"], timeout=2)[0]
        with open(os.path.join(args.log_dir, f"gateway-{args.mode}-{variant}-{rep}.log"), "w") as handle:
            handle.write(gateway_log(container))
    finally:
        subprocess.run(["docker", "rm", "-f", container], capture_output=True)
        shutil.rmtree(workdir, ignore_errors=True)
    return result


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--image", required=True)
    parser.add_argument("--host-ip", required=True, help="address the container reaches fake_model.py on")
    parser.add_argument("--model-log", required=True, help="fake_model.py's output")
    parser.add_argument("--variants", default=",".join(VARIANTS))
    parser.add_argument("--reps", type=int, default=5)
    parser.add_argument("--mode", choices=("loop", "idle"), default="idle")
    parser.add_argument("--window", type=float, default=20, help="loop mode: seconds of requests after the change")
    parser.add_argument("--idle", type=float, default=15, help="idle mode: idle seconds after the change is applied")
    parser.add_argument("--settle", type=float, default=5, help="idle seconds between warm-up and the change")
    parser.add_argument("--cpus", type=float, default=2)
    parser.add_argument("--memory-mib", type=int, default=4096)
    parser.add_argument("--out", required=True)
    parser.add_argument("--log-dir", required=True)
    args = parser.parse_args()
    variants = args.variants.split(",")
    for variant in variants:
        if variant not in VARIANTS:
            parser.error(f"unknown variant {variant}")
    os.makedirs(args.log_dir, exist_ok=True)
    with open(args.out, "a") as out:
        for rep in range(args.reps):
            for variant in variants:  # round-robin, so drift spreads across variants
                result = one_rep(args, variant, rep)
                summary = {k: v for k, v in result.items() if k != "requests"}
                print(json.dumps(summary), flush=True)
                out.write(json.dumps(result) + "\n")
                out.flush()


if __name__ == "__main__":
    main()
