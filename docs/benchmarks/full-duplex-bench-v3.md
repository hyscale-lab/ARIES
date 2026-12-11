# Full-Duplex-Bench v3

[Full-Duplex-Bench v3](https://github.com/DanielLin94144/Full-Duplex-Bench/tree/main/v3)
(FDB-v3; code and data CC BY-NC 4.0) plays a human recording of a spoken
request, with natural disfluencies, to a voice agent that has 12 mock tools,
and scores its tool calls, its spoken reply, and three latencies. 100 examples
cover 79 scenarios, 12 speakers, and four domains; easy, medium, and hard
examples need one, two, and three tool calls. ARIES runs it with Hermes, OpenClaw, Codex, or DSH in
[`harness.mode: "voice-frontend"`](../voice_mode.md#voice-frontend) on the
Docker backend in the `delegated` or `frontend-direct` condition; profile
validation rejects any other mode, and `backend-direct` (which needs a text
instruction), before anything starts.

```sh
export OPENAI_API_KEY DEEPSEEK_API_KEY
./bin/aries setup profiles/hermes-fdbv3-smoke1-gpt-realtime-2.1.json
./bin/aries profiles/hermes-fdbv3-smoke1-gpt-realtime-2.1.json
```

`profiles/openclaw-fdbv3-smoke1-gpt-realtime-2.1.json`,
`profiles/codex-fdbv3-smoke1-gpt-realtime-2.1.json` and
`profiles/dsh-fdbv3-smoke1-gpt-realtime-2.1.json` run the same example with
OpenClaw, Codex and DSH. All FDB-v3 profiles set `model.reasoning_effort` to `low`
explicitly, so the harnesses are compared at the same effort (Codex also needs
a Responses API endpoint and its [prepared CLI](../codex.md)).

The run is paid: the realtime frontend and the gpt-4o judge use the OpenAI key,
and the agent uses DeepSeek.

Licence: FDB-v3's code and data are CC BY-NC 4.0 (non-commercial, with
attribution). The data is downloaded at setup and never committed. Two
upstream excerpts are in this repository and stay under that licence: the
tool descriptions in `pkg/benchmark/fdbv3/image/tool_server.py`, and the agent
instructions in the FDB-v3 profiles' `harness.voice_frontend.frontend.instructions`.

## Setup and tasks

`aries setup` downloads the pinned code tarball and the Drive data archive
(`configs/versions.json` → `fdbv3`), verifies both SHA-256s, and extracts only
`fdb_v3_data_released/<example>_<speaker>/{input.wav,metadata.json}` under
`benchmark.root` (default `.cache/fdbv3`), with a manifest whose file hashes are
checked again at task load and evaluation. The data never enters the
repository. It needs about 1.7 GB free at peak. Setup builds two images: the
tool server (`aries-fdbv3-tools`) and the evaluator (`aries-fdbv3-eval`: ffmpeg,
NeMo, and `parakeet-tdt-0.6b-v2` at a pinned revision, run offline).

`benchmark.tasks` names example folders, such as
`travel_01_62a885d5b6af18b3d4579e1b`. Each task's recording is its audio input
and its text instruction is empty; the expected calls and the dialogue stay
private to the benchmark. The harness converts the recording to mono PCM16 as
upstream's ffmpeg step does (the recordings are 32-bit 48 kHz, some stereo, or
16-bit 16 kHz): bit-identical for 90 of the 100, and within one least
significant bit on about one sample in 100,000 for the 10 stereo files, where
ffmpeg mixes in 32-bit float.

## Tools

An MCP server named `fdbv3` (streamable HTTP, port 8400, `/mcp`) in the task
sandbox serves upstream's 12 tools with upstream's names, descriptions,
parameters, and defaults, backed by upstream's `mock_apis.py` with its
`instant` latency profile. It logs each call with wall-clock start and end
times to `/var/lib/aries-fdbv3/tool_calls.jsonl`, outside the workdir. Tasks
withhold the harness's sandbox tools, so the agent acts only through these.
In `delegated`, Hermes calls them; in `frontend-direct`, the frontend does,
which is closest to upstream, where the realtime model called them itself.

## Evaluation

After harness stop and bridge revocation, the adapter downloads the call log
(bounded) and takes the harness's recorded response, cut or zero-padded to the
input's duration at 24 kHz, upstream's recording window; no response is scored
as silence. A fresh evaluation sandbox runs upstream's `process_single` with
only its LiveKit inference step replaced, then `evaluate_tool_calls.py`,
`evaluate_pass_rate.py`, and `analyze_tool_latency.py`, unchanged.

`Score` and `Reward` are upstream's strict pass (1 or 0).
`evaluation/fdbv3_evaluation.json` holds tool F1, recall, precision, argument
and response accuracy, first-response, tool-call and task-completion latency,
both transcripts, judge settings, the upstream revision, and method notes.

`benchmark.judge` is required: name a judge model, or set `{"enabled":
false}`. Upstream's judge is `gpt-4o`, which the checked-in profiles use;
another `id` takes its place, with upstream's prompts and fixed settings
(temperature 0; `max_tokens` 200 for argument and response judging, 500 in
`analyze_tool_latency.py`), so `reasoning_effort`, `max_tokens` and
`temperature` must be unset. The model must accept those settings on the Chat Completions API: a
request it rejects falls back as upstream does (exact match for arguments, 0
for the response), and `judge.failed_calls` in the artifact counts such
requests. The key and base URL reach only the evaluator process.
`{"enabled": false}` runs upstream without `--use-llm`: exact-match arguments,
and no response accuracy or task-completion latency.

## Integration tests

The Hermes, OpenClaw and Codex voice-frontend integration tests, and DSH's MCP
test, run in FDB-v3's
tool image, so `make integration` needs a prepared FDB-v3 root first:

```sh
OPENAI_API_KEY=unused ./bin/aries setup profiles/hermes-fdbv3-smoke1-gpt-realtime-2.1.json
```

Setup downloads the pinned upstream code and data and builds the images; it
contacts no model, so the judge key variable only has to be set.

## Differences from upstream

Each is recorded in the evaluation artifact's method notes, except the frontend
settings, which the run's harness configuration records.

- The ARIES simulated user and the qwen-audio Gateway replace LiveKit and its
  agent worker: the response window starts at the first streamed chunk, and
  latencies include a different transport.
- The frontend model is `gpt-realtime-2.1`; upstream's GPT Realtime run used
  `gpt-realtime-1.5`, which the pinned qwen-audio-agent cannot use with audio
  input and tools. Upstream's agent instructions go in
  `harness.voice_frontend.frontend.instructions`, which sets the frontend
  persona but not its core prompt.
- In `delegated`, the frontend rewords the request before Hermes sees it, and
  Hermes's reply returns through the frontend's speech, usually after the
  recording window has closed.
- Tools are served over MCP; the model may see prefixed names, while the log
  records upstream's names.
- Tool-call times use the sandbox clock and the stream start the harness
  host's, which coincide on one Docker host.
- ASR runs on CPU unless CUDA is present.
- A judge other than `gpt-4o` replaces upstream's in every judge request, so
  argument accuracy, response accuracy and the pass rate cannot be compared
  with upstream's results.
