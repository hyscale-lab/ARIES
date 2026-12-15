# Voice Modes

Four voice-oriented harness modes are currently supported. In each voice mode, the task prompt is synthesized into `voice-instruction.wav` at the start of the task run, unless the benchmark supplies a recording (`Task.Audio`), which only `voice-frontend` accepts. A recording may be 16-, 24- or 32-bit integer or 32-bit float PCM, mono or stereo; stereo is averaged to mono as `ffmpeg -ac 1` does, and files with more channels or another channel mask are refused.

## OpenClaw `realtime`

Use:

```json
"harness": {
  "type": "openclaw",
  "mode": "realtime",
  "realtime": {
    "provider": "openai",
    "model": "gpt-realtime",
    "tts": {
      "provider": "openai",
      "api_key_env": "OPENAI_API_KEY"
    }
  }
}
```

This is OpenClaw’s realtime Talk mode. Synthesized audio chunks are streamed to the OpenClaw Gateway, which relays them to the realtime voice provider. The recognized request is then always forwarded to the OpenClaw agent via `agent-consult`, as `force-agent-consult` is enabled in our setup. Rather than providing a direct transcription, the realtime provider generates a request for the downstream agent. Consequently, the original spoken request may be reformulated, summarized, or transformed into an agent-oriented instruction before reaching the agent.

For OpenClaw, the ASR/realtime provider and model are the top-level `harness.realtime.provider` and `harness.realtime.model` fields; they are sent as gateway session parameters. `harness.realtime.tts` configures only
synthesis of the task prompt into WAV before the task run starts.

**Timeout semantics:** OpenClaw `realtime` is bounded as one end-to-end realtime session. Audio streaming, realtime speech recognition, provider output, tool call handling, and any nested agent consult all share the harness agent timeout.

Main artifacts:

- `harness/voice-instruction.txt` - text used to synthesize the task audio.
- `harness/voice-instruction.wav` - synthesized task audio.
- `harness/voice-instruction.wav.meta.json` - TTS provider/model/voice metadata.
- `harness/realtime-result.json` - realtime session result, transcript, events
  when enabled, tool calls, and errors.

## OpenClaw `voice-transcribe`

Use:

```json
"harness": {
  "type": "openclaw",
  "mode": "voice-transcribe",
  "voice_transcribe": {
    "provider": "openai",
    "model": "gpt-realtime",
    "tts": {
      "provider": "openai",
      "api_key_env": "OPENAI_API_KEY",
      "timeout": "5m"
    }
  }
}
```

This mode uses OpenClaw’s realtime transcription mode. Synthesized audio chunks are streamed to the OpenClaw Gateway, which performs streaming speech recognition and returns the resulting transcript without generating a conversational response. The transcript is then passed to the OpenClaw agent as a regular text input, reproducing the default text-based pipeline.

Main artifacts are the same as in `realtime` mode.

**Timeout semantics:** OpenClaw `voice-transcribe` uses a separate STT timeout for the streaming transcription session. After the transcript is ready, ARIES closes the realtime gateway connection and starts the agent over a fresh response-only gateway connection with the full harness agent timeout.

OpenClaw currently does not expose a recording-level "transcription complete"signal for this path. ARIES therefore treats the transcription as complete after receiving at least one finalized `transcript.done` segment and then observing no further relevant events during `quiet_duration`, bounded by `listen_duration`.

## Hermes `voice-transcribe`

Use:

```json
"harness": {
  "type": "hermes",
  "mode": "voice-transcribe",
  "voice_transcribe": {
    "tts": {
      "provider": "openai",
      "api_key_env": "OPENAI_API_KEY"
    },
    "stt": {
      "provider": "openai",
      "model": "gpt-4o-mini-transcribe",
      "timeout": "5m"
    }
  }
}
```

This mode follows Hermes’ voice interaction pipeline. The synthesized audio is passed as a complete utterance to the configured Hermes ASR engine for transcription. The resulting transcript is then used as input to a Hermes agent run. ARIES calls the pinned `transcribe_recording(wav_path, model=None)` API directly and retains its dictionary result. Hermes configuration selects the provider and local language; native hallucination filtering remains active.

**Timeout semantics:** `harness.voice_transcribe.stt.timeout` bounds only the speech-to-text step: the time ARIES waits for Hermes to transcribe the synthesized audio before starting the agent. It does not limit the later agent run; that is still controlled by the task/harness agent timeout. This matches OpenClaw `voice-transcribe` semantics: speech recognition and agent execution have separate budgets.

Main artifacts:

- `harness/voice-instruction.txt` - text used to synthesize the task audio.
- `harness/voice-instruction.wav` - synthesized task audio.
- `harness/voice-instruction.wav.meta.json` - TTS provider/model/voice metadata.
- `harness/voice-transcript.txt` - final transcript passed to the agent.
- `harness/voice-result.json` - STT result, transcript, agent input, and agent
  output.

## `voice-frontend`

Hermes, OpenClaw, Codex, and DSH support this mode, paired with their usual bridge. Use:

```json
"harness": {
  "type": "hermes",
  "mode": "voice-frontend",
  "voice_frontend": {
    "condition": "delegated",
    "frontend": { "provider": "openai", "model": "gpt-realtime-2.1" },
    "tts": { "provider": "openai" }
  }
}
```

This mode measures a realtime voice frontend that keeps talking to the user and
delegates work to a backend agent, the design of
[qwen-audio-agent](https://github.com/QwenAudio/qwen-audio-agent). Its place in
the ARIES architecture is described in
[spoken tasks and the voice frontend](design/voice.md). Its Gateway
runs in the harness runtime with the pinned release and reaches the harness's
agent as its ACP backend. The agent keeps the configuration ARIES renders for
the text route, so its tool calls still reach the sandbox through the harness's
bridge; [per harness](#voice-frontend-per-harness) says how. ARIES's simulated
user connects to the Gateway as a client over its WebSocket protocol.

The simulated user plays the instruction audio in real time, in 20 ms chunks
followed by 1.5 s of silence, and does not react to what it hears, like a
benchmark's pre-recorded user. It plays the frontend's audio as a loudspeaker
would, acknowledging playback so that the Gateway announces Task results;
declines questions from the backend; and records what it heard on the
instruction audio's timeline. That recording is the run's
[spoken response](design/benchmark.md#spoken-tasks-and-responses), passed to the
benchmark for evaluation even when the run fails.

Conditions:

- `delegated` (default): the frontend hears the task and decides whether and
  how to delegate it with its `spawn_thinking` tool. The delegated text is the
  frontend's rewording, recorded in `frontend-result.json`.
- `frontend-direct`: no agent runs; the frontend calls the task's MCP tools
  itself, through a loopback relay to the sandbox's servers. Each call is
  limited to the server's `timeout_seconds`, capped at 30 s, the most the
  pinned qwen-audio-agent accepts (30 s when unset); a task may relay at most
  eight MCP servers with at most 64 tools each.
- `backend-direct`: a control that skips the frontend: the text instruction is
  submitted to the agent as a Gateway Task. Nothing is played or recorded, so
  the run has no spoken response, and a task that brings a recording is
  refused.

The session ends when the input has been played, nothing is playing, no
frontend tool call is running, every Task is final with its result announced,
and the Gateway has been quiet for `quiet_duration`; or when `listen_after` has
passed since the input ended; or at the agent timeout. Audio the frontend sent
that had not played by then is not part of the recording. The session fails if
the frontend's voice connection stays unavailable for 15 s (the Gateway blocks
a provider after a fatal error, such as a rejected key, without closing the
session), or if the listening limit is reached while it is unavailable. A
Gateway `error` event does not end the session, but it fails the run; the
recording is kept either way. With a backend, the harness outcome is a success
only if a Task completed. The Gateway reports a backend model failure as a completed Task
whose result is the error, so read the result text as well as the status.

The frontend can only talk, delegate, and in `frontend-direct` call the task's
MCP tools: the Gateway's web search, URL fetch, knowledge, notes, recall,
reminders, memory extraction, and computer use are off. The Gateway still prefixes the delegated text with its own backend profile
(about 1.4 KB); record that, and each harness's differences below, as method
differences when comparing with text runs.

**Timeout semantics:** one end-to-end session, like OpenClaw `realtime`. The
realtime provider is contacted as soon as the session opens, even in
`backend-direct`.

Main artifacts, besides the harness's own:

- `harness/voice-instruction.{txt,wav,wav.meta.json}` - only when the task had
  no recording and the instruction was synthesized.
- `harness/response.wav` - what the simulated user heard, mono PCM16 at the
  frontend's output rate, starting at the first instruction chunk; absent when
  none of the frontend's audio played. Playback receipts go out as each
  response becomes audible and finishes, as a loudspeaker client's would. An interrupted response loses only its own
  audio not yet played; later responses move up as a client's playback queue would.
- `harness/frontend-events.jsonl` - every Gateway event with its receive time;
  audio payloads are replaced by their size.
- `harness/frontend-result.json` - the condition, input and output rates, stream
  start, input end, first frontend audio, first delegation, end reason, user
  and frontend transcripts, tool calls, delegated texts, final Task snapshots,
  declined backend questions, and errors.
- The Gateway's own log, with its timed Task, realtime-response and tool-call
  events: `harness/container.log` for Hermes, `harness/gateway.log` for
  OpenClaw (shared with OpenClaw's Gateway) and Codex.
- `harness/frontend-tasks.json` (Hermes) - each Gateway Task with the ACP
  requests that served it, their windows, Hermes session ID and OTel trace and
  span IDs. The pinned Gateway passes no Task ID to its backend, so requests
  are matched to Tasks by time: a request joins the one Task whose run window
  contains its start or, if none does, the one window within one second of it,
  which absorbs clock skew. A request that more than one Task could have
  issued (overlapping windows) is listed under `ambiguous_turns` with those
  Tasks; one near no window is under `unmatched_turns`.

### `voice-frontend` per harness

- **Hermes.** The Gateway starts Hermes over ACP (`hermes acp`) with the
  rendered configuration. The image patches the pinned ACP adapter so ACP
  sessions use ARIES's `platform_toolsets` and `disabled_toolsets` instead of
  its fixed `hermes-acp` set, which keeps the tools those of the text route, and
  so that ACP agents keep the configured `agent.max_turns` limit.
  The Gateway also gives Hermes its coordination tools (`session_start`,
  `session_send`, and others) over MCP. See
  [the implementation](implementation/harnesses.md#hermes-voice-frontend).
- **OpenClaw.** ARIES starts its own OpenClaw Gateway exactly as in text mode:
  same rendered configuration, sandbox, MCP servers, and `NoSandboxTools`. The
  qwen-audio Gateway reaches it as an external backend through OpenClaw's ACP
  bridge (`openclaw acp`), so the agent runs inside ARIES's Gateway and is
  offered the same tools as the text route. OpenClaw's system prompt for these
  sessions adds a WebChat conversation-context block and elevated-exec notes
  (about 1 KB). Set `model.reasoning_effort` explicitly: the text route can send
  a per-request thinking level, which the ACP route cannot. See
  [the implementation](implementation/harnesses.md#openclaw-voice-frontend).
- **Codex.** The Gateway starts the `codex-acp` adapter (pinned), which runs the
  staged pinned CLI as `codex app-server` with ARIES's `CODEX_HOME`, so the
  rendered configuration and the `codex-ssh` remote executor apply unchanged,
  and a task without sandbox tools gets no shell. The Gateway also gives Codex
  its coordination tools over MCP. Differences from `codex exec`: `codex-acp`
  always sends a reasoning effort (the profile's, else `medium`) and reasoning
  summary `auto`, marks the workdir trusted, and the App Server makes one extra
  tool-less model request per turn. `codex-acp` 1.13.1 targets Codex 0.156;
  its use with 0.157.1 rests on ARIES's integration tests. See
  [the implementation](implementation/harnesses.md#codex-voice-frontend).
- **DSH.** The Gateway's native DeepSeek backend starts DSH's own ACP profile
  (`dsh --profile acp`). ARIES's rendered configuration is DSH's home-level
  patch layer, which every profile reads, so the ACP agent keeps the model,
  native SSH providers, task MCP servers and tool restrictions of the headless
  route; the ACP server's own provider and model are set to the profile's.
  The Gateway also gives DSH its coordination tools over MCP. As in text mode,
  the runtime runs as root. See
  [the implementation](implementation/harnesses.md#dsh-voice-frontend).
