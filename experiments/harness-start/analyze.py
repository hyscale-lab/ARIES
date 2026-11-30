#!/usr/bin/env python3
"""Summarise a harness-start sweep: per level, the harness start and the CPU
and memory the harness used during it.

    python3 experiments/harness-start/analyze.py RESULTS_DIR

RESULTS_DIR holds sweep.tsv and runs/<run id>/ copied from the worker. Writes
starts.csv (one row per run) and prints a table of means per level.
"""

import csv
import datetime
import json
import os
import statistics
import sys


def parse(stamp):
    # Go writes up to nine fractional digits; Python takes six.
    head, _, rest = stamp.partition(".")
    if not rest:
        return datetime.datetime.fromisoformat(stamp)
    count = len(rest) - len(rest.lstrip("0123456789"))
    digits, zone = rest[:count], rest[count:]
    return datetime.datetime.fromisoformat(head + "." + digits[:6].ljust(6, "0") + (zone or "+00:00").replace("Z", "+00:00"))


def phase_window(task, name):
    phases = task["phases"]
    for index, phase in enumerate(phases):
        if phase["name"] == name:
            following = [parse(p["started_at"]) for p in phases[index + 1:] if parse(p["started_at"]) >= parse(phase["started_at"])]
            return parse(phase["started_at"]), min(following) if following else None
    return None, None


def harness_usage(run_dir, task_id, start, end):
    """CPU-seconds and peak memory of the harness between start and end, from
    the cumulative counter at the samples just outside the window."""
    path = os.path.join(run_dir, task_id, "monitor", "resources.jsonl")
    samples = []
    with open(path) as f:
        for line in f:
            row = json.loads(line)
            if row.get("component") == "harness":
                samples.append((parse(row["time"]), row["cpu_usage_nanoseconds"], row["memory_usage_bytes"]))
    samples.sort()
    before = [s for s in samples if s[0] <= start]
    after = [s for s in samples if s[0] >= end]
    inside = [s for s in samples if start <= s[0] <= end]
    if not after:
        return None, None
    first = before[-1] if before else (samples[0] if samples else None)
    cpu = (after[0][1] - first[1]) / 1e9 if first else None
    peak = max((s[2] for s in inside + after[:1]), default=None)
    return cpu, peak / 2**20 if peak else None


def main():
    root = sys.argv[1]
    rows = []
    with open(os.path.join(root, "sweep.tsv")) as f:
        for entry in csv.DictReader(f, delimiter="\t"):
            run_dir = os.path.join(root, "runs", os.path.basename(entry["run_dir"]))
            result_path = os.path.join(run_dir, "run-result.json")
            row = dict(harness=entry["harness"], cpus=float(entry["cpus"]), memory_mib=int(entry["memory_mib"]),
                       repetition=int(entry["repetition"]), exit=int(entry["exit"]), run=os.path.basename(entry["run_dir"]))
            if entry["exit"] == "0" and os.path.exists(result_path):
                task = json.load(open(result_path))["tasks"][0]
                start, end = phase_window(task, "harness_start")
                prep_start, prep_end = phase_window(task, "harness_prepare")
                if start and end:
                    row["harness_start_s"] = (end - start).total_seconds()
                    row["harness_prepare_s"] = (prep_end - prep_start).total_seconds() if prep_end else None
                    cpu, peak = harness_usage(run_dir, task["task_id"], start, end)
                    row["cpu_seconds"] = cpu
                    row["peak_memory_mib"] = peak
            rows.append(row)
    fields = ["harness", "cpus", "memory_mib", "repetition", "exit", "harness_prepare_s", "harness_start_s", "cpu_seconds", "peak_memory_mib", "run"]
    with open(os.path.join(root, "starts.csv"), "w", newline="") as f:
        writer = csv.DictWriter(f, fieldnames=fields)
        writer.writeheader()
        for row in rows:
            writer.writerow({k: row.get(k) for k in fields})

    print("| Harness | CPUs | Memory (MiB) | Runs ok | Harness start (s) | CPU-seconds in start | Cores busy | Peak memory (MiB) |")
    print("|---|---|---|---|---|---|---|---|")
    levels = sorted({(r["harness"], r["memory_mib"], r["cpus"]) for r in rows})
    for harness, memory, cpus in levels:
        group = [r for r in rows if (r["harness"], r["memory_mib"], r["cpus"]) == (harness, memory, cpus)]
        ok = [r for r in group if r.get("harness_start_s") is not None]

        def stat(key):
            values = [r[key] for r in ok if r.get(key) is not None]
            if not values:
                return "–"
            spread = statistics.stdev(values) if len(values) > 1 else 0
            return "%.2f ± %.2f" % (statistics.mean(values), spread)

        busy = [r["cpu_seconds"] / r["harness_start_s"] for r in ok if r.get("cpu_seconds") is not None]
        print("| %s | %g | %d | %d/%d | %s | %s | %s | %s |" % (
            harness, cpus, memory, len(ok), len(group), stat("harness_start_s"), stat("cpu_seconds"),
            "%.2f" % statistics.mean(busy) if busy else "–", stat("peak_memory_mib")))


if __name__ == "__main__":
    main()
