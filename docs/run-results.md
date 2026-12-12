# Run results and troubleshooting

Use this guide after the [quick start](quick-start.md) or a run configured with
the [configuration reference](configuration.md). Artifacts are private and may
contain task or model content.

## Inspect a run

For the one-task profile:

```sh
run_dir="$(ls -1dt runs/*-openclaw-tb2-fix-git-deepseek | head -1)"
cat "$run_dir/live-validation.json"
cat "$run_dir/run-result.json"
task_id="$(jq -er '.tasks[0].task_id' "$run_dir/run-result.json")"
task_dir="$run_dir/$task_id"
cat "$task_dir/evaluation/reward.txt"
cat "$task_dir/bridge/tool-calls.jsonl"
test ! -f "$task_dir/bridge/ssh_raw.log" || cat "$task_dir/bridge/ssh_raw.log"
test ! -f "$task_dir/bridge/grpc_raw.log" || cat "$task_dir/bridge/grpc_raw.log"
cat "$task_dir/harness/openclaw.json"
cat "$run_dir/infrastructure/bridge/monitor/index.json"
cat "$run_dir/aries.log"
```

For the SGLang example, select its run and inspect the managed runtime logs
when applicable:

```sh
run_dir="$(ls -1dt runs/*-openclaw-tb2-fix-git-sglang | head -1)"
cat "$run_dir/live-validation.json"
cat "$run_dir/run-result.json"
task_id="$(jq -er '.tasks[0].task_id' "$run_dir/run-result.json")"
task_dir="$run_dir/$task_id"
cat "$run_dir/aries.log"
jq 'select(.component == "gpu")' "$task_dir/monitor/resources.jsonl"
cat "$task_dir/monitor/index.json"
test ! -d "$run_dir/sglang" || ls -l "$run_dir/sglang"
```

For a multi-task profile, `run-result.json` contains one result per task and
each task has its own readable directory:

```sh
run_dir="$(ls -1dt runs/*-openclaw-tb2-five-deepseek | head -1)"
find "$run_dir" -maxdepth 2 -type d | sort
find "$run_dir" -path '*/evaluation/reward.txt' -print -exec cat {} \;
```

A successful task has:

- successful model validation;
- successful harness, confirmed isolation, successful evaluation and cleanup
  outcomes in `run-result.json`; inspect the independent observer status too
  (a disabled observer reports `not_enabled`; an unavailable measurement capability
  reports `unsupported` with a reason and zero samples);
- reward `1`; and
- completed tool calls in `bridge/tool-calls.jsonl`.

When a task fails, its `error` field in `run-result.json` joins every failure in
that task, including a preparation failure that leaves the harness
`not_started`; the task's `task finished` line in `aries.log` carries the same
error. List failed tasks with:

```sh
jq -r '.tasks[] | select(.error) | "\(.task_id): \(.error)"' "$run_dir/run-result.json"
```

Also inspect the run's `infrastructure` object. It records shared bridge and
network identities, the effective network policy, the bridge observer outcome,
startup/cleanup durations, and confirmed shared cleanup. Shared failures remain
visible there even when individual tasks succeed or startup admits no tasks.
These results are finalized before `run-result.json` is written; shared
infrastructure does not appear as a fabricated task or alter task counts.

A benchmark that evaluates in a fresh sandbox, such as SWE-bench Pro, keeps that
sandbox's container logs in the task's `evaluation-sandbox/` directory and its
resource samples under the `evaluation-sandbox` component in
`monitor/resources.jsonl`.

## Measurement availability

Read observer status and `monitor/index.json` before interpreting resource data.
An initial deployment capability gap is recorded as `unsupported` with a `reason`
and `sample_count: 0`; `resources.jsonl` contains no fabricated zero measurements.
This allows task execution and evaluation to continue. Discovery errors,
permission errors, and later sampling failures remain failures rather than being
reclassified as unsupported. A successful observation whose counters are zero is
still a real sample with status `succeeded`.

Each sample's `second`, and the index's `first_second` and `last_second`, are
whole seconds elapsed since monitoring started, not a count of samples
(`schema_version` 5). Docker is sampled every second. The Kubernetes source
reads Prometheus, whose figures the kubelet refreshes on its housekeeping
interval (10 seconds by default), and records a sample only when the scraped
observation advances. See
[Kubernetes resource measurements](implementation/kubernetes.md#resource-measurements).
Apptainer is sampled every second from `/proc`, because an unprivileged user has no
cgroup per instance; its memory is the processes' proportional set size, which
excludes the page cache. See
[Apptainer resource measurement](implementation/apptainer.md#resource-measurement).

Docker sampling can overlap runtime teardown. If a stats response lacks its
observation timestamp, ARIES checks the same runtime again and skips that sample
only when the runtime is confirmed stopped or removed. Invalid stats from a
running runtime, or failure to confirm its state, remain observer errors.

The shared bridge is measured once for the run, including idle periods between
tasks. Its samples and index are under
`infrastructure/bridge/monitor/`, with component `bridge`, `scope: "run"`, and
`run_id`; they contain no `task_id`. Per-task monitor files contain only that
task's harness, sandbox, evaluation sandbox, and configured GPU observations,
with `scope: "task"`, `run_id`, and `task_id`. The index `scope` field distinguishes
the two scopes. CPU percentages use differences between cumulative CPU usage
and observation times; the first sample for each runtime is a zero baseline.
Shared costs are not duplicated or apportioned across tasks. See the
[measurement schema limits](design.md#measurement-meaning-and-current-gaps) for
first CPU baselines and GPU-only fields.

## Hermes Gateway artifacts

Hermes text and voice-transcribe now submit tasks through the native Gateway.
Historical CLI artifacts map as follows:

| Historical CLI artifact | Gateway artifact and meaning |
| --- | --- |
| `hermes_stdout.log` | `gateway-output.txt`: native run `output`, rather than process standard output. |
| `hermes_stderr.log` | Removed; service diagnostics are retained in bounded, redacted `container.log`. |
| `session-outcome.json` with `exit_code` | Same filename, with `run_id`, `session_id`, native `end_reason`, and ARIES `status`; no CLI exit code. Timing covers submission through terminal observation, separately from voice preparation. |
| `telemetry/sessions.jsonl` | Retained native message-level session export. |
| `telemetry/otel-spans.jsonl` | Tool, model, and API timing from the pinned `hermes-otel` plugin; see [collection limits](implementation/harnesses.md#hermes). |
| `config.yaml`, voice artifacts | Retained private configuration, audio, transcript, and voice result. |

A completed native run is a harness outcome. Check isolation, evaluation, and
cleanup separately in `run-result.json`. Historical CLI runs used
`--ignore-rules`; the [compatibility note](implementation/harnesses.md#pinned-gateway-compatibility)
describes the Gateway differences relevant to comparisons.

## Bridge evidence

The raw log is named after the run's transport: `bridge/ssh_raw.log` for SSH
bridge types and `bridge/grpc_raw.log` for `hermes-grpc`.
`bridge/ssh_raw.log` is an opt-in mode-0600 sensitive audit. It is written only
when a profile sets `bridge.retain_raw_log` to `true`; an omitted or `false`
value drops it, so the file is absent by default. When retained it contains
human-readable text records between full-line
`--- ARIES SSH CALL BEGIN ---` and `--- ARIES SSH CALL END ---` delimiters.
Fixed-order `key=value` lines include the decoded wire command when available,
exact payload and stdin byte counts, and escaped exact payload/stdin. Printable
UTF-8 appears literally; backslash, newline, carriage return, tab, other
controls, and invalid UTF-8 use explicit escapes. The file is neither JSON nor
base64. Records are lossless up to 16 MiB per input. SSH stdin above that
bound fails the command. It may contain exact wire-supplied values; keep the
run directory private and do not publish this artifact without review.

`bridge/grpc_raw.log` has the same opt-in, mode, escapes, and privacy rules.
Its records are between `--- ARIES GRPC CALL BEGIN ---` and
`--- ARIES GRPC CALL END ---`. They keep the `Exec` script and stdin and the
`WriteFile` content, but only the path, byte count, and digest of a read. An
`Exec` with stdin above 16 MiB is refused. A `WriteFile` above 16 MiB runs, but
its record keeps only the byte count and sha256. See
[gRPC evidence](implementation/grpc-bridge.md#evidence) for its fields.

`bridge/tool-calls.jsonl` remains valid line-delimited JSON. Printable Unicode
and HTML characters such as `&&`, `<`, and `>` appear literally, while quotes,
backslashes, and newlines retain required JSON escaping. Printable stdin stays
inline; binary or control-bearing stdin is replaced by a concise
`binary-omitted` marker and exact byte count, with the retained bytes kept only
in the transport’s raw log. SSH stdin is always relayed in full, but both SSH files retain at most
16 MiB of it per record: a longer stream keeps that prefix in each, with its exact
`stdin_bytes` and `stdin_truncated: true`, so neither file is then a complete
input record. If the cut splits a multibyte character, only that partial
character is left out of the readable `tool-calls.jsonl` text.
Structured lifecycle logs and tool-call records continue to
omit environment values and stdout/stderr bodies for both transports.
gRPC records also have `sha256`, `truncated`, and the read window fields
`max_bytes`, `first_line`, `max_lines`, `max_line_bytes`, and `total_lines`, and
keep written file content as `stdin`; see
[gRPC evidence](implementation/grpc-bridge.md#evidence). The `operation_class`
values differ by transport: gRPC uses the
[E2B operation classes](implementation/grpc-bridge.md#e2b-operation-classes)
`exec`, `stat`, `read`, and `write` (a label, not E2B compatibility), and SSH
keeps the classes of its dialect. Only gRPC
records can have `tool_call_id`, the id of the harness tool call that the
sandbox call serves. It is absent when the id is not known.

Both bridge logs identify the `sandbox_id` and a sequence number local to that
sandbox's writer, with run/task and exact backend runtime metadata. In
`tool-calls.jsonl`, `started_at` is the time the bridge started the call, and
`timestamp` is the time it recorded the call after the call ended. A refused
call has a `started_at` at the time of the refusal. One harness
tool call may produce several SSH requests or gRPC calls. Each session has its own listener
and logs even though the service container is shared. Releasing one sandbox
closes its bridge access and finalizes its evidence without stopping the service
or other sessions. `bridge/runtime.json` records that sandbox's binding;
`infrastructure/bridge/runtime.json` records the shared service runtime.

Each OpenClaw task directory contains the exact placeholder-only rendered
`harness/openclaw.json`, OpenClaw logs and telemetry when available, replayable
SSH tool inputs, Docker sandbox logs, one-second CPU and memory samples,
verifier stdout/stderr, and CTRF output. `aries.log` is the structured Logrus
run log.

A run with `harness.plugins` also writes `harness/plugins.json` for either
harness: each package's pin, tree hash, staged files and bytes, skills, and MCP
servers.

OpenClaw text mode writes `harness/agent-result.json`. Realtime mode instead writes the
private `harness/voice-instruction.txt`, `harness/voice-instruction.wav`, its
metadata, and `harness/realtime-result.json`. These mode-specific harness and
bridge artifacts may contain task or model content; review them before sharing.

## After a crash

A run removes its runtimes and networks as it ends. If its `aries` process stops
without doing so, as after `kill -9`, an out-of-memory kill or a lost node, they
keep running. Remove them with the run's profile and its ID, which is the name
of its run directory in the profile's `output_dir` (`runs/` by default):

```sh
./bin/aries cleanup --dry-run profiles/openclaw-tb2-fix-git-deepseek.json RUN_ID
./bin/aries cleanup profiles/openclaw-tb2-fix-git-deepseek.json RUN_ID
```

`--dry-run` lists what would be removed. Cleanup finds what the run left by the
marks ARIES puts on it, not from the run directory: containers and networks on
Docker by their `aries.managed` and `aries.run` labels; instances and the bridge
process on Apptainer by the same labels in their records in `state_dir`, since
Apptainer has no daemon to hold labels; and a managed SGLang server by
`ARIES_MANAGED=true` and `ARIES_RUN=<run ID>` in its environment. Linux shows a
process's environment only to its own user, so run cleanup as the user that ran
ARIES: as another user, it does not see the server at all. It reads this host's
`/proc` and this host's `state_dir`, so run it on the host that ran ARIES. From
another host it finds none of those processes, and `--force` there reports
nothing to remove while the run's server and instances keep running. Where
hosts share a `state_dir`, as on a cluster filesystem, it does find the bridge
records there: no process on this host holds them, so it removes the files and
reports the bridge removed while it still runs on the host that started it. It removes each with
the operation the run itself uses at its end, allowing a server `stop_timeout`
before it forces it to stop. It reports every removal and fails if anything it
found is left; running it again is safe. It leaves alone what ARIES did not start, such as the SGLang server
that [`scripts/apptainer-example.pbs`](../scripts/apptainer-example.pbs) starts
itself for a profile with an external runtime. The one exception is below:
`--all --force` stops an Apptainer instance whose name begins with `aries-`
and which no record names, and the name alone does not prove ARIES started it. Kubernetes is not supported yet:
there, the run's pods, Service and network policies carry its `aries.run`
annotation.

To start clean after something went wrong, `--all` takes the place of the run
ID and does the same for every run that left something on the profile's backend
(the Docker daemon it selects, or its Apptainer `state_dir`) or a managed SGLang
server of this user. On Apptainer it also lists the instances Apptainer itself
reports under an `aries-` name with no record in `state_dir`. A run writes that
record before it starts the instance, so a crash between the two does not leave
one; what does is a `state_dir` that was removed or is not the one the run used,
another ARIES on this host that keeps its records elsewhere, or an instance
someone else named `aries-...`. Nothing says which run those belong to, so they
are reported, and `--force` stops them whether or not ARIES started them. Leftovers on another backend, or under
another `state_dir`, need a cleanup with a profile that uses it:

```sh
./bin/aries cleanup --dry-run --all profiles/openclaw-tb2-fix-git-deepseek.json
./bin/aries cleanup --all profiles/openclaw-tb2-fix-git-deepseek.json
```

Each run writes `runner.json` to its directory with the host, PID and start time
of its `aries` process, and cleanup refuses while that process is still running.
Without that file, or from another host, it cannot tell, so it refuses unless
`--force` is given; check that the run has stopped first. With `--all` it checks
each run in the profile's `output_dir`, skips and reports a run that it cannot
confirm has stopped, removes the rest, and fails if it skipped any. A run whose
directory is elsewhere, or a leftover without a run label, is skipped the same
way. With `--force` it checks nothing and removes everything it finds, a live
run's included. A crashed run's results stay incomplete: cleanup only removes
what the run left running.

## Troubleshooting

- **Docker permission or socket error:** run `docker info` against the configured
  daemon. ARIES requires a local Unix socket; the default is `/var/run/docker.sock`.
- **Missing `aries-ssh-client` error on OpenClaw:** rebuild with `make build`
  and keep `bin/aries-ssh-client` beside `bin/aries`.
- **ARIES Hermes image build failure:** check the build output. The base image
  must contain Hermes 0.21 or newer. A seam failure means its source no longer
  has the anchors that `seam.py` expects. The image recipe applies the seam at
  build time, before any task container starts. See
  [Hermes over gRPC](implementation/harnesses.md#hermes-over-grpc).
- **Credential error:** check ownership, owner read access, absence of group or
  world permissions, and one-line formatting of `DEEPSEEK_API.key`.
- **Model error:** inspect `live-validation.json` for authentication, rate
  limit, connectivity, or missing-model categories.
- **Realtime TTS error:** confirm `OPENAI_API_KEY` is set and that the provider,
  model, and voice in `harness.realtime.tts` are available to that account.
- **OpenClaw Gateway or realtime session error:** inspect the task's
  `harness/gateway.log`, `harness/realtime-result.json`, and
  `harness/telemetry.index.json`, then correlate the harness status in the run's
  `run-result.json`. Keep these private artifacts out of issue reports unless
  their task and model content has been reviewed.
- **Hermes Gateway error:** inspect `harness/session-outcome.json`,
  `harness/container.log`, and `harness/gateway-output.txt`, then compare the
  independent harness, isolation, evaluation, and cleanup outcomes.
- **SGLang configuration error:** confirm that the YAML uses only the supported
  fields and that its served model and port match the profile in managed mode.
  External mode does not validate the native YAML file.
- **SGLang readiness error:** inspect `sglang/stderr.log`, confirm that
  `model.base_url` ends in `/v1`, and test `/health` and `/v1/models` from the
  host. A server reachable only through loopback is not reachable from
  OpenClaw's container.
- **Managed SGLang exits early:** confirm that `runtime.config.executable` is
  the Python executable from the SGLang environment and that the selected GPU
  has enough free memory.
- **GPU monitor error:** confirm `nvidia-smi` is available and every configured
  `runtime.config.gpu_indices` entry exists. GPU indices must be unique and
  non-negative.
- **Unknown task or invalid task image:** choose a task directory from the
  pinned checkout and ensure its `task.toml` declares a valid explicit image
  tag. Digest-bearing or implicit-`latest` task references are rejected.
- **Terminal-Bench revision mismatch:** move the stale checkout aside, then
  rerun the profile command (or the optional setup prewarm). ARIES never
  deletes it automatically.
- **SSH or gRPC timeout:** confirm the harness and bridge containers share the run
  network and the harness can reach the bridge container's advertised address
  and port. Tool traffic uses that container address; control uses host loopback.
- **Suspected leak:** inspect `docker ps -a --filter label=aries.managed=true`
  and `docker network ls --filter label=aries.managed=true`. To remove what a
  crashed run left, see [after a crash](#after-a-crash).

For architecture and security boundaries, see [the architecture guide](design.md).
For the exact implementation matrix and configuration pointers, see
[supported implementations](supported.md).
