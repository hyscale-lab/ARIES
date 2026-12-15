# Spoken tasks and the voice frontend

ARIES can run tasks whose input and answer are speech, and can measure a
realtime voice frontend that talks to the user while a text agent does the
work. This page explains how that fits the [four-role design](../design.md):
what the contracts gained, where each part runs, who owns it, and what a
measurement means. Configuration and artifacts are in the
[voice guide](../voice_mode.md#voice-frontend); per-harness mechanics are in
[harness implementations](../implementation/harnesses.md).

## Requirements

- **Measure the deployed design, not a copy.** The frontend is
  [qwen-audio-agent](https://github.com/QwenAudio/qwen-audio-agent)'s Gateway at
  a pinned release (`qwen_audio_agent` in
  [`configs/versions.json`](../../configs/versions.json)), run unmodified. ARIES
  supplies the user, the agent, the task environment and the evaluation around it.
- **Keep the agent comparable with text runs.** The backend agent keeps the
  configuration, tools, bridge and sandbox of the harness's text route. What
  the Gateway or the agent protocol changes regardless (a prompt prefix, a
  reasoning setting) is recorded as a method difference, not hidden.
- **Evaluate what the user heard.** The answer is the audio that would have
  reached a listener, on the instruction audio's timeline, recorded by ARIES
  code the agent cannot reach, and scored by the benchmark after both
  isolation gates.
- **Leave other benchmarks and modes unchanged.** Spoken input and the
  recorded response are optional parts of the contracts; a text benchmark and a
  text harness see no difference.
- **Write it once.** The Gateway client, simulated user, session driver and
  launch rendering are shared by every harness that supports the mode; each
  harness supplies only how its agent becomes the Gateway's backend.

## Architecture

Voice adds no Runner role. The Gateway and the backend agent run inside the
harness's runtime, so `AgentHarness.Stop` covers both; the simulated user runs
in the ARIES process as part of the harness's `Run`.

```mermaid
flowchart LR
    subgraph Host[ARIES process]
        R[Runner]
        B[Benchmark<br/>ResponseEvaluator]
        subgraph H[Agent harness: voice-frontend]
            HM[Harness manager]
            U[Simulated user<br/>and recorder]
        end
    end
    subgraph RT[Harness runtime container]
        G[qwen-audio Gateway<br/>port 3101]
        A[Backend agent<br/>Hermes, OpenClaw,<br/>Codex or DSH]
    end
    P[Realtime voice provider]
    M[Model API]
    TB[Tool bridge]
    S[Tool sandbox]

    R -. Start, Run, Stop .-> HM
    HM --> U
    U <-->|WebSocket: audio, events,<br/>playback receipts| G
    G <-->|realtime audio| P
    G ==>|ACP prompt per Task| A
    A ==>|LLM calls| M
    A ==>|tool calls| TB
    TB ==> S
    U -->|response.wav| R
    R -->|after isolation gates| B
```

In `delegated`, the default condition, the frontend hears the task and calls
`spawn_thinking`; the Gateway turns that into a Task and prompts the backend
agent over the Agent Client Protocol (ACP). The agent works through its
usual bridge, the Gateway announces the result, and the frontend speaks it.
The other conditions are controls; see [conditions](#conditions).

## Contract changes

| Element | Change |
| --- | --- |
| `core.Task.Audio` | A benchmark may give a task a WAV recording it owns on the host; `Instruction` may then be empty. |
| `core.HarnessRequest.Audio` | Runner passes the recording to the harness. Only a mode that plays audio accepts it; every other mode refuses it at `Start` through `harness.RejectAudio`. |
| `core.HarnessResult.Response` | A harness that records speech returns it: `AudioPath` (mono PCM16 WAV), `StreamStart` (the timeline origin) and an optional `EventsPath`. Nil when nothing was heard. |
| `runner.ResponseEvaluator` | Optional benchmark interface. Runner calls `EvaluateResponse` with the response instead of `Evaluate`, and only after both isolation gates; a benchmark without it is called exactly as before. |

The [benchmark contract](benchmark.md#spoken-tasks-and-responses) states the
obligations on each side; the [harness contract](harness.md) states which modes
accept audio.

## Ownership

| Code | Owns |
| --- | --- |
| [`pkg/core`](../../pkg/core/types.go), [`pkg/runner`](../../pkg/runner/interfaces.go) | The fields and the optional interface above, and their place in the task lifecycle. |
| [`pkg/audio`](../../pkg/audio) | Reading supported WAV input as PCM16 mono, converting sample rates, and writing the response WAV. |
| [`pkg/harness/qwenaudio`](../../pkg/harness/qwenaudio) | Mode options and conditions, launch rendering (Gateway settings, launcher, frontend-direct relays), readiness, the session driver `Run` and its artifacts, and Task-to-backend correlation. |
| [`qwenaudio/gateway`](../../pkg/harness/qwenaudio/gateway) | The Gateway's client protocol: handshake, capabilities, events, commands and health. |
| [`qwenaudio/user`](../../pkg/harness/qwenaudio/user) | The simulated user: input streaming, playback, the recording and the session's end. |
| `pkg/harness/{hermes,openclaw,codex,dsh}` (`voicefrontend.go`) | The derived runtime image, how the agent is started as the Gateway's ACP backend, readiness, and the harness's usual evidence. |
| [`internal/app/wiring/harness`](../../internal/app/wiring/harness) | Mapping `harness.voice_frontend` to the shared options and preparing the derived images. |

## One task, end to end

```mermaid
sequenceDiagram
    participant R as Runner
    participant H as Harness and simulated user
    participant G as Gateway
    participant P as Voice provider
    participant A as Backend agent
    participant S as Bridge and sandbox
    participant B as Benchmark

    R->>H: Start (sandbox and bridge already up)
    H->>G: start runtime, wait for health with backend READY
    R->>H: Run
    H->>G: connect, session.hello, wait for voice.ready
    loop real time, 20 ms chunks, then 1.5 s silence
        H->>G: input audio
        G->>P: audio
    end
    P-->>G: spawn_thinking(objective)
    G->>A: ACP prompt for the new Task
    A->>S: tool calls through the bridge
    A-->>G: result, Task completed
    G->>P: Task result to announce
    P-->>G: speech
    G-->>H: audio.delta, then task.notification.delivered
    H->>G: playback.started and ended as the audio plays
    Note over H: settled or listen_after: truncate, write response.wav
    H-->>R: HarnessResult with Response
    R->>H: Stop (Gateway and agent gone)
    R->>S: revoke bridge
    R->>B: EvaluateResponse(task, sandbox, response)
```

A closed session, cancellation, a voice connection that stays unavailable, or
the listening limit reached during an outage ends the run early and fails it.
A Gateway `error` event does not end the session, so the recording stays
complete, but it fails the run. A successful run therefore had no Gateway
error. In every case the recording made until the end is still returned,
because evaluation is independent of harness success.

## The simulated user and the timeline

The simulated user stands in for a benchmark's pre-recorded user and for a
loudspeaker client. It does not react to what it hears.

- **Input.** The instruction plays in real time, each chunk due at its offset
  from `StreamStart`, so sending delays do not accumulate. A task without a
  recording has its text synthesized first, in conditions where the frontend
  listens.
- **Output.** Frontend audio is placed on the same timeline at the later of its
  arrival and the end of earlier audio, as a playback queue would. An
  interruption drops only the interrupted response's audio not yet played; a clear
  drops all of it. Audio still scheduled when the session ends was never heard
  and is cut. The recording starts at `StreamStart`, so a benchmark can measure
  response latency and the reply window directly on it.
- **Receipts.** `playback.started` and `playback.ended` go out as a response
  becomes audible and finishes, because the Gateway waits for them before
  announcing Task results. Backend questions are declined; permission
  requests are granted for the Task.
- **Ending.** The session settles once the input has played, nothing is playing
  or queued, no frontend tool call is running, every Task is final and
  announced, and the Gateway has been quiet for `quiet_duration`. `listen_after`
  and the agent timeout bound it regardless.

The user runs in the ARIES process rather than the runtime so the recorder is
outside the agent's reach and its clock is the one the benchmark measures
against. Its account of the session is `frontend-result.json`; every event it
received is in `frontend-events.jsonl`.

## Conditions

Each condition keeps the same task, sandbox and evaluation and changes one
thing, so differences between them can be attributed:

| Condition | Frontend | Backend agent | Isolates |
| --- | --- | --- | --- |
| `delegated` | hears the task, delegates | runs each Task | the full system |
| `frontend-direct` | calls the task's MCP tools itself, through loopback relays | none | what the frontend achieves alone |
| `backend-direct` | skipped; the text instruction is submitted as a Task | runs the Task | the agent behind the Gateway, without speech |

`backend-direct` plays and records nothing, so it refuses a recorded task, and a
benchmark that scores speech should reject it at validation.

## Isolation and trust

- The Gateway's own web, knowledge, memory, scheduling and computer-use tools
  are off. In `delegated`, the frontend can therefore only talk and delegate,
  and cannot answer a task without the backend. In `frontend-direct`, it also
  calls the task's MCP tools, through loopback relays to the task's own
  servers and nothing else.
- The backend agent reaches the sandbox only through its bridge, as in text
  mode.
- The Gateway and agent run as an unprivileged user, except with DSH, whose
  runtime runs as root in voice-frontend mode as in text mode; the frontend
  key and the per-task Gateway token are staged as private files, never as rendered
  configuration, environment metadata or results.
- The recorded response is untrusted candidate output. Runner exposes it only
  after the harness is confirmed stopped and the bridge revoked, and the
  benchmark bounds and copies it before use.

## Telemetry

Every harness keeps the Gateway's own log (timed Task, realtime-response and
tool-call events) beside the session artifacts. Hermes also keeps its OTel
spans, including one per ACP request, and writes `frontend-tasks.json`, which
links each Gateway Task to the ACP requests that served it. The pinned Gateway
sends no Task ID to its backend, so the link is made by time, and only where it
is unambiguous: a request that more than one Task could have issued is listed
with those Tasks instead of being assigned. OpenClaw and Codex record their
sessions as in text mode, without OTel.

## Substitution and current limits

- **Another harness** supplies a derived image with the pinned Gateway, the
  command and settings that make its agent an ACP backend while keeping the
  text route's configuration, and its evidence collection; it reuses
  `qwenaudio` for everything else.
- **Another frontend release** needs the client protocol, capabilities and
  backend health semantics checked against the new pin; the Gateway is not an
  interchangeable component.
- **Another benchmark** sets `Task.Audio` and implements `ResponseEvaluator` if
  it scores speech; it should reject modes that do not play audio at
  validation.
- The mode is Docker-only, and the realtime provider is contacted as soon as a
  session opens. Method differences from text runs, per harness, are listed in
  the [voice guide](../voice_mode.md#voice-frontend-per-harness).
