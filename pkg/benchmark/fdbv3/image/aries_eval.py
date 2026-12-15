#!/usr/bin/env python3
"""Run FDB-v3's per-example post-processing and scoring on one ARIES response.

The pinned upstream v3 scripts live in /opt/fdbv3/v3 and run unchanged:

1. run_tool_benchmark.process_single builds result_<provider>.json exactly as
   upstream does after inference: input ASR and user speech end, audio
   latency, output ASR, perceived latency, and the tool-call join from
   /tmp/agent_tool_calls.log by room name, relative to the stream start.
   The only function replaced is run_livekit_inference, the LiveKit round
   trip ARIES's harness already performed: here it writes the recorded
   response into upstream's recording window (24 kHz mono PCM16, exactly
   the input's duration, zero-padded) and returns the room and stream start.
   The ASR model is loaded as load_asr_model does, except that it moves to
   CUDA only when CUDA is available (upstream calls .cuda() unconditionally).
2. evaluate_tool_calls.py and evaluate_pass_rate.py run as subprocesses on
   the one-example results directory, with --use-llm when the judge is on.
3. analyze_tool_latency.py runs unchanged when the judge is on. Without a
   judge it cannot start (it constructs an OpenAI client unconditionally), so
   its own compute_latencies and aggregate_stats run with client=None, which
   is upstream's no-LLM path inside that function.

With the judge on, each script runs through JUDGE_LAUNCHER: every request
upstream makes for gpt-4o goes to the profile's judge model instead (the
prompt, temperature and max_tokens unchanged), and every request that fails
is counted. Upstream catches a failed judge call and falls back without
saying so (exact match for arguments, 0 for the response), so the count is
printed for ARIES to record.
"""

import argparse
import json
import os
import subprocess
import sys
import wave
from pathlib import Path

import numpy as np

UPSTREAM = Path("/opt/fdbv3/v3")
CAPTURE_SAMPLE_RATE = 24000  # livekit_inference.CAPTURE_SAMPLE_RATE
TELEMETRY_PATH = Path("/tmp/agent_tool_calls.log")  # lk_agent_tool.log_tool_call
HEARTBEAT_PATH = Path("/tmp/agent_heartbeat.log")  # lk_agent_tool.LatencyTracker
UPSTREAM_JUDGE_MODEL = "gpt-4o"  # the model every upstream judge call names
JUDGE_FAILURES_MARKER = "aries_judge_failed_calls="

# Runs one upstream script (argv: model, failure log, script, script args)
# with the OpenAI client sending upstream's gpt-4o requests to the judge
# model and logging each request that raises.
JUDGE_LAUNCHER = r"""
import runpy, sys
from openai.resources.chat.completions import Completions
model, failures, script = sys.argv[1:4]
create = Completions.create
def judged(self, *args, **kwargs):
    if kwargs.get("model") == "gpt-4o":
        kwargs["model"] = model
    try:
        return create(self, *args, **kwargs)
    except Exception:
        with open(failures, "a", encoding="utf-8") as log:
            log.write("1\n")
        raise
Completions.create = judged
sys.argv = [script, *sys.argv[4:]]
sys.path.insert(0, script.rsplit("/", 1)[0])
runpy.run_path(script, run_name="__main__")
"""


def window_response(source: Path, destination: Path, target_samples: int) -> None:
    """Write upstream's output buffer: target_samples of 24 kHz mono PCM16."""
    with wave.open(str(source), "rb") as wf:
        rate, channels, width = wf.getframerate(), wf.getnchannels(), wf.getsampwidth()
        frames = wf.readframes(wf.getnframes())
    if channels != 1 or width != 2:
        raise ValueError(f"response must be mono PCM16, got {channels} channels of {width} bytes")
    if rate != CAPTURE_SAMPLE_RATE and frames:
        # LiveKit's AudioStream resamples the agent track to the requested
        # capture rate; ffmpeg does the same here.
        frames = subprocess.run(
            ["ffmpeg", "-nostdin", "-v", "error", "-f", "s16le", "-ar", str(rate), "-ac", "1", "-i", "pipe:0",
             "-f", "s16le", "-acodec", "pcm_s16le", "-ar", str(CAPTURE_SAMPLE_RATE), "-ac", "1", "pipe:1"],
            input=frames, capture_output=True, check=True,
        ).stdout
    samples = np.frombuffer(frames, dtype=np.int16)[:target_samples]
    buffer = np.zeros(target_samples, dtype=np.int16)
    buffer[: len(samples)] = samples
    with wave.open(str(destination), "wb") as wf:
        wf.setnchannels(1)
        wf.setsampwidth(2)
        wf.setframerate(CAPTURE_SAMPLE_RATE)
        wf.writeframes(buffer.tobytes())


def latency_without_judge(example_dir: Path, provider: str, output: Path) -> None:
    """analyze_tool_latency.main for one file, with client=None."""
    import analyze_tool_latency as latency

    result_path = example_dir / f"result_{provider}.json"
    with open(result_path, "r", encoding="utf-8") as f:
        data = json.load(f)
    metrics = latency.compute_latencies(data, client=None)
    if metrics is None:
        raise RuntimeError("analyze_tool_latency.compute_latencies found no user_speech_end_rel")
    metrics["example_id"] = data.get("example_id", example_dir.name)
    metrics["provider"] = provider
    with open(example_dir / f"latency_tool_analysis_{provider}.json", "w", encoding="utf-8") as f:
        json.dump(metrics, f, indent=2, ensure_ascii=False)
    stats = latency.aggregate_stats([metrics])
    stats["provider"] = provider
    with open(output, "w", encoding="utf-8") as f:
        json.dump({"aggregate": stats, "per_scenario": [metrics]}, f, indent=2, ensure_ascii=False)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--params", required=True)
    params = json.loads(Path(parser.parse_args().params).read_text(encoding="utf-8"))

    work = Path(params["work_dir"])
    root = work / "fdb_v3_data_released"
    folder = params["example_folder"]
    provider = params["provider"]
    room = params["room"]
    stream_start = params.get("stream_start_time")
    use_llm = bool(params["use_llm"])
    os.chdir(work)

    # Upstream's agent appends {"room", "call"} lines to this file and
    # process_single keeps the lines for its room.
    for path in (TELEMETRY_PATH, HEARTBEAT_PATH):
        path.unlink(missing_ok=True)
    with open(params["calls_path"], "r", encoding="utf-8") as calls, open(TELEMETRY_PATH, "w", encoding="utf-8") as out:
        for line in calls:
            if line.strip():
                out.write(json.dumps({"room": room, "call": json.loads(line)}) + "\n")

    sys.path.insert(0, str(UPSTREAM))
    import run_tool_benchmark as pipeline
    import run_tool_benchmark_all_released as released

    data = released.load_data_released()
    inputs = released.discover_inputs_released(root)
    if released._PER_FOLDER_DATA:
        data = {**data, **released._PER_FOLDER_DATA}
    selected = [(speaker, example, path) for speaker, example, path in inputs if path.parent.name == folder]
    if len(selected) != 1:
        raise RuntimeError(f"expected one input for {folder}, found {len(selected)}")
    speaker_id, example_id, input_path = selected[0]

    def recorded_inference(_input_path, output_path, _provider):
        window_response(Path(params["response_path"]), Path(output_path), int(params["target_samples"]))
        return room, stream_start

    pipeline.run_livekit_inference = recorded_inference

    import nemo.collections.asr as nemo_asr
    import torch

    asr_model = nemo_asr.models.ASRModel.from_pretrained(model_name=pipeline.ASR_MODEL_NAME)
    if torch.cuda.is_available():
        asr_model = asr_model.cuda()

    result = pipeline.process_single(speaker_id, example_id, input_path, provider, data, asr_model, asr_only=False, force=True)
    if result is None or result.get("status") != "completed":
        raise RuntimeError(f"process_single did not complete: {None if result is None else result.get('status')}")

    common = ["--benchmark", str(UPSTREAM / "benchmark_data_v2.json"), "--results-dir", str(root), "--provider", provider]
    judge = ["--use-llm"] if use_llm else []
    failures = work / "judge_failures.log"

    def upstream(script: str, *args: str) -> list:
        if not use_llm:
            return [sys.executable, str(UPSTREAM / script), *args]
        model = params.get("judge_model") or UPSTREAM_JUDGE_MODEL
        return [sys.executable, "-c", JUDGE_LAUNCHER, model, str(failures), str(UPSTREAM / script), *args]

    subprocess.run(upstream("evaluate_tool_calls.py", *common,
                            "--output", str(work / f"{provider}_evaluation_report.json"), *judge), check=True)
    subprocess.run(upstream("evaluate_pass_rate.py", *common,
                            "--output", str(work / f"{provider}_pass_rate_report.json"), *judge), check=True)
    latency_report = work / f"{provider}_latency_report.json"
    if use_llm:
        subprocess.run(upstream("analyze_tool_latency.py", "--results-dir", str(root),
                                "--provider", provider, "--output", str(latency_report)), check=True)
        failed = len(failures.read_text(encoding="utf-8").splitlines()) if failures.exists() else 0
        print(f"{JUDGE_FAILURES_MARKER}{failed}")
    else:
        latency_without_judge(input_path.parent, provider, latency_report)
    return 0


if __name__ == "__main__":
    sys.exit(main())
