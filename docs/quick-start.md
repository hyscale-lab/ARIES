# Quick start: OpenClaw + Terminal-Bench 2

Run one checked-in task with either DeepSeek or a local SGLang model. Choose
one option below, then inspect its result. The commands below use Docker for the
harness, sandbox, and bridge. Run commands from the repository root.

## Prerequisites

- Linux with a running **local Docker Engine** and access to `/var/run/docker.sock`.
  Harness and sandbox must use the same local daemon. Remote Docker servers,
  Docker Desktop, rootless networking, and mixed deployment backends are unsupported.
- Go 1.26.5, Git, and Make. Go's toolchain selection can download 1.26.5 when
  an older Go launcher is installed.
- Network access to GitHub, GHCR, Docker Hub, and the configured model endpoint.

From your ARIES checkout:

```sh
docker info >/dev/null
make bridge-image
```

Keep `bin/aries-ssh-client` beside `bin/aries` for OpenClaw runs.
`make bridge-image` builds `bin/aries`, `bin/aries-ssh-client`, and
`bin/aries-bridge`, then builds the pinned bridge image.

## Option A: DeepSeek

You need a DeepSeek API key with access to the profile's model. This option can
incur model API charges.

### Configure the credential

The example profile already selects the model and endpoint. Store your key in
the ignored repository-root `DEEPSEEK_API.key` file. In Bash:

```sh
echo 'api_key' > DEEPSEEK_API.key
chmod 600 DEEPSEEK_API.key
```

The file must be owned by you, regular (not a symlink), owner-readable, and have
no group/world permissions. Keep the key out of profile JSON and shared output.
For environment credentials and other model backends, see
[model configuration](configuration.md#model-backends).

### Run one task

```sh
./bin/aries profiles/openclaw-tb2-fix-git-deepseek.json
```

ARIES prepares the pinned benchmark checkout and required images, validates the
model, and starts one shared network and bridge service for the run. Each task
uses a separate sandbox session. The first run can take longer because of downloads.
After agent execution it confirms harness stop and bridge revocation, evaluates
the same sandbox, and cleans up. Preparation refuses to replace a checkout at a
different revision.

Optional: prewarm benchmark data and images without contacting the model service:

```sh
./bin/aries setup profiles/openclaw-tb2-fix-git-deepseek.json
```

## Option B: Local SGLang

ARIES can start and stop a local SGLang process for the experiment. You need a
Python environment with SGLang installed, NVIDIA drivers and `nvidia-smi`, and a
GPU with enough memory for `Qwen/Qwen3-8B`. Make the model weights available to
that environment beforehand; ARIES does not install SGLang or prepare weights.

### Create a managed profile

The checked-in SGLang profile selects external mode. Copy it before making
changes:

```sh
mkdir -p .cache
cp profiles/openclaw-tb2-fix-git-sglang.json .cache/openclaw-tb2-fix-git-sglang.json
```

Open `.cache/openclaw-tb2-fix-git-sglang.json` in your editor. Replace its
`runtime` and `model` sections with the following, keeping the rest of the
profile unchanged. This is a profile fragment, not a complete file:

```json
{
  "runtime": {
    "backend": "sglang",
    "mode": "managed",
    "config": {
      "file": "../configs/sglang/qwen3-8b-local.yaml",
      "executable": "/absolute/path/to/venv/bin/python",
      "startup_timeout": "15m",
      "stop_timeout": "1m",
      "gpu_indices": [0]
    }
  },
  "model": {
    "base_url": "http://sglang.local:30000/v1",
    "api_key_env": "SGLANG_API_KEY",
    "id": "Qwen/Qwen3-8B"
  }
}
```

Set `runtime.config.executable` to the Python executable in your SGLang
environment. Replace `sglang.local` in `model.base_url` with this machine's
hostname or IP reachable from both the ARIES host and Docker harness containers.
Do not use `localhost` or `127.0.0.1`: inside a harness container, those addresses
refer to the container itself.

This uses the checked-in YAML for `Qwen/Qwen3-8B` on GPU 0, listening on port
30000. Keep that port free and reachable from the containers. The HTTP example
is for a trusted local network with a non-secret placeholder credential; use
HTTPS for remote or credentialed endpoints. The YAML binds to `0.0.0.0`, so
restrict access to the model server to your trusted network.

### Run one task

```sh
export SGLANG_API_KEY=unused-local-token
./bin/aries .cache/openclaw-tb2-fix-git-sglang.json
```

Do not launch SGLang separately for this option. ARIES starts the server, waits
for health and model validation, runs the task, and stops the server afterward.
The first launch can take time to load the model. Server logs are saved under
`sglang/stdout.log` and `sglang/stderr.log` in the run directory.

See [managed SGLang configuration](configuration.md#managed-sglang) for GPU
selection, model changes, and timeout rules. If you already operate a server,
use [external SGLang](configuration.md#external-sglang) instead.

## Record a source task

Source recording is CLI-only and opt-in. For a live Hermes gRPC source run:

```sh
./bin/aries --record-for-replay profiles/hermes-tb2-fix-git-grpc-deepseek.json
```

Put flags before the profile. This live run uses the model credential and can
incur API charges. The enabled recording flag is invalid with setup or a replay
profile. Recording can still produce an incompatible source; check the
[recording requirements](configuration.md#cli-recording-intent).

## Replay a recorded task

Create a replay profile from the [configuration example](configuration.md#sandbox-call-replay).
Replay needs no model key, harness, or recording flag.
Replay checks historical responses by default. Set `replay.response_check`
to `false` only to skip those comparisons, not request validation or cleanup.

```sh
./bin/aries profiles/REPLACE_WITH_REPLAY_PROFILE.json
```

Keep source artifacts, bridge audits, `aries.log`, and stderr private. Replay reuses
a historical grade; it does not run a fresh verifier or judge. Check
[replay results](run-results.md#sandbox-call-replay-results) and
[replay limits](replay-limitations.md) before comparing grades.

## Replay a Harbor ATIF recording

Run from the ARIES repository root on Linux with Python 3.10 or later,
`renameat2` support, and a local Docker daemon. Use only trusted recordings:
replay executes their recorded commands in fresh task sandboxes.

Set `HARBOR_RUN` to a complete Harbor job for Terminal-Bench 2.1 with
supported evidence. Set `TRIAL_ID` to one of its trial directory names.
For the example profile below, use a job for the `fix-git` logical task.
Each trial needs the original ATIF at `agent/trajectory.json`.
Reconvert Harbor v1 sources from the original ATIF; ARIES no longer loads v1.

```sh
HARBOR_RUN=/path/to/harbor/job
TRIAL_ID=fix-git__replace_with_trial_id
mkdir -p runs/harbor-import

# Convert a complete job with supported tool calls.
python3 scripts/convert_harbor.py --harbor-run "$HARBOR_RUN" \
  --drop-response-check --output-dir runs/harbor-import/job

# Alternative: convert one trial directly. Do not pass both input flags.
python3 scripts/convert_harbor.py --harbor-trial "$HARBOR_RUN/$TRIAL_ID" \
  --drop-response-check --output-dir runs/harbor-import/trial
```

Each destination must be new and its parent must exist. The converter rejects
unsupported or incomplete evidence without publishing a partial source.
The supported Bash results lack an exit code or captured process output.
The final ATIF request can be Bash with no linked result. It needs the
comparison opt-out but does not need a reported timeout.
Verified foreground Bash spills also need the comparison opt-out. Replay
publishes fresh stdout at the recorded sandbox path. See the
[destination and utility requirements](replay-limitations.md#harbor-conversion-limits).
Supported `Read` requests need the comparison opt-out. A path-only `Read`
reads the entire live file, even when the historical result is absent or
partial. An explicit `limit` keeps the requested line window. An offset
without a limit needs linked evidence that the historical read reached
the end of the file. Replay then reads to the live end of the file.
The supported Codex `view_image` form also needs the opt-out. Replay reads
the whole live file but does not display or compare the image.
An empty-old `Edit` needs the opt-out even with a valid patch. The patch
proves the write body, not a comparable write response.
Other Edit results without a comparison patch, supported Codex `Add File`
and `Update File` results, and supported Codex shell wrappers also need
the opt-out. A shell wrapper needs an absolute `workdir`.
If it omits `login`, replay uses ARIES's
non-login default. An explicit boolean `login` takes precedence. The
default does not establish the historical shell setting. For wrapper replay,
use Docker task images with the
[pinned wrapper runtime](design/replayer.md#94-harbor-conversion-and-replay).
ARIES does not install it.
For these results, use `--drop-response-check` and set
`"response_check": false` in the replay profile, as shown below.
For a complete zero-call source or a source with only checked Edit calls,
omit the flag and the profile field to keep checks enabled. Edit needs a stable
target and path during each operation. It publishes the replacement atomically.
Add File and Update File also need stable paths. They write in place and
preserve hard links. Update File requires an existing regular file.
Neither mode accepts a missing trace or an unsupported operation.
See the [Harbor conversion limits](replay-limitations.md#harbor-conversion-limits)
and [profile options](configuration.md#sandbox-call-replay).
Build the bridge image from the same ARIES version as the CLI before replay.

Save this complete Docker profile as `runs/harbor-import/whole.json`.
Use the target benchmark catalog and list every selected logical task in
`benchmark.tasks`. Put logical task IDs there, not Harbor trial IDs.
The target sandbox workdir must match the recorded `Exec` workdir.

```json
{
  "name": "harbor-replay",
  "versions_file": "../../configs/versions.json",
  "overrides_file": "",
  "execution": { "concurrency": 2 },
  "benchmark": {
    "type": "terminalbench2",
    "root": ".cache/terminal-bench-2-1",
    "tasks": ["fix-git"]
  },
  "sandbox": { "deployment": { "backend": "docker" } },
  "bridge": {
    "type": "hermes-grpc",
    "mode": "managed",
    "deployment": { "backend": "docker" }
  },
  "replay": {
    "source": "job",
    "response_check": false,
    "deployment": { "backend": "docker" }
  },
  "output_dir": "runs/harbor-replayed"
}
```

```sh
make bridge-image
./bin/aries runs/harbor-import/whole.json
```

For one occurrence, copy the profile to `runs/harbor-import/one.json` and set
`replay.source` to `job/<trial-id>` using the actual trial directory name.
You can also set it to `trial` to replay the single-trial conversion above.
Keep the parent `run-result.json` in place in both cases. Run the same command
with the new profile:

```sh
./bin/aries runs/harbor-import/one.json
```

`replay.source` is relative to the profile; `output_dir` is relative to the
working directory. The converted source stays unchanged. Read
`runs/harbor-replayed/<run-id>/run-result.json` and `aries.log`, even if ARIES
exits with an error. Check replay status, responses, timing, grade provenance,
caller stop, bridge revocation, and cleanup separately. No harness, model,
verifier, or judge runs. See [replay results](run-results.md#sandbox-call-replay-results).

## Inspect the result

Results are saved under `runs/`, in a directory named with the run timestamp and
profile name. List the directories, newest first:

```sh
ls -1dt runs/*/
```

Choose the directory for your DeepSeek or SGLang run, then replace the placeholder
below with its name:

```sh
run_dir="runs/REPLACE_WITH_RUN_DIRECTORY"
cat "$run_dir/live-validation.json"
cat "$run_dir/run-result.json"
```

Check each outcome separately: harness success does not imply task correctness.
A passing task has confirmed isolation, successful evaluation with reward `1`,
and successful cleanup. Use [run results and troubleshooting](run-results.md)
for task logs, telemetry, verifier output, and failure diagnosis. Artifacts may
contain private task or model content; review them before sharing.

## Next experiments

- **Hermes:** run `profiles/hermes-tb2-fix-git-deepseek.json` with the same key.
- **Codex:** follow the [Codex guide](codex.md), then run
  `profiles/codex-tb2-fix-git-openai.json` against a Responses API server.
- **More tasks:** run `profiles/openclaw-tb2-five-deepseek.json`; it pulls more
  images, uses concurrent execution, and can incur more API charges.
- **Local or other model services:** configure [external SGLang](configuration.md#external-sglang)
  or an [OpenAI-compatible endpoint](configuration.md#external-openai-compatible-server).
- **Custom experiments:** use the [configuration reference](configuration.md)
  for deployment, resource limits, task arrivals, and harness settings.
- **Other benchmarks and modes:** see [supported implementations](supported.md).
