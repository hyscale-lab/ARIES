#!/usr/bin/env python3
"""Summarises reload_test.py results as Markdown tables, one per mode.

    python3 analyze.py results.jsonl [more.jsonl ...]
"""
import json
import statistics
import sys

ORDER = ("none", "tools", "sandbox", "models", "hot-all", "token", "restart-all")


def stat(values, digits=1):
    values = [v for v in values if v is not None]
    if not values:
        return "—"
    if len(values) == 1:
        return f"{values[0]:.{digits}f}"
    return f"{statistics.mean(values):.{digits}f} ± {statistics.stdev(values):.{digits}f}"


def main():
    rows = []
    for path in sys.argv[1:]:
        with open(path) as handle:
            rows += [json.loads(line) for line in handle if line.strip()]
    cold = [r["cold_s"] for r in rows]
    cold_cpu = [r["cold_cpu_s"] for r in rows]
    warm_first = [r["warmup_s"][0] for r in rows if r["warmup_s"]]
    warm_later = [v for r in rows for v in r["warmup_s"][1:]]
    print(f"Cold start to /readyz: {stat(cold, 2)} s, {stat(cold_cpu)} CPU-s (n={len(cold)})")
    print(f"First request after ready: {stat(warm_first, 2)} s; later requests: {stat(warm_later, 2)} s\n")

    for mode in ("loop", "idle"):
        subset = [r for r in rows if r.get("mode", "loop") == mode]
        if not subset:
            continue
        print(f"### {mode} mode\n")
        if mode == "loop":
            print("| Change | n | Task endpoint reached (s) | Slowest request (s) | Requests in 20 s | CPU-s in 20 s |")
            print("| --- | --- | --- | --- | --- | --- |")
        else:
            print("| Change | n | Applied (s) | CPU-s to applied | CPU-s in next 15 s idle | First request after (s) | Endpoint |")
            print("| --- | --- | --- | --- | --- | --- | --- |")
        for variant in ORDER:
            group = [r for r in subset if r["variant"] == variant]
            if not group:
                continue
            if mode == "loop":
                reached = [r["first_task_request_end_s"] for r in group]
                missing = sum(1 for v in reached if v is None)
                reached_text = stat(reached)
                if variant in ("models", "hot-all", "restart-all") and missing:
                    reached_text += f" ({missing} of {len(group)} never)"
                print(f"| {variant} | {len(group)} | {reached_text} | "
                      f"{stat([max(x['duration'] for x in r['requests']) for r in group])} | "
                      f"{stat([len(r['requests']) for r in group])} | {stat([r['window_cpu_s'] for r in group])} |")
            else:
                ports = sorted({r["requests"][0]["port"] for r in group if r["requests"]})
                endpoint = ", ".join("task" if p == 18082 else "neutral" for p in ports) or "no requests"
                first = [r["requests"][0]["duration"] for r in group if r["requests"]]
                print(f"| {variant} | {len(group)} | {stat([r['applied_s'] for r in group], 2)} | "
                      f"{stat([r['applied_cpu_s'] for r in group])} | {stat([r['idle_cpu_s'] for r in group])} | "
                      f"{stat(first, 2)} | {endpoint} |")
        print()


if __name__ == "__main__":
    main()
