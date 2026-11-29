# Profiles and credentials

Start from `profiles/*.json`; consult the [schema](../pkg/config/config.go),
[configuration reference](../docs/configuration.md), and [support matrix](../docs/supported.md).
Use `configs/versions.json` for pins; do not duplicate the field inventory here.

- Keep role selection separate from placement. With Docker, harness and sandbox share
  a local daemon and one run network; each run has one managed Docker bridge container.
  On Kubernetes all three components share one namespace and backend. With Apptainer,
  harness, sandbox and bridge share one configuration and the run's private namespace,
  and the bridge is a process. Reject unsupported or mixed backends and explicit
  embedded mode before effects.
- Declare `overrides_file` explicitly (`""` disables overrides). Keep harness and
  sandbox resource limits independent; preserve omission/default semantics and
  explicit model request settings without silently changing their meaning. Judges
  share model fields; preserve independent evaluation defaults and validation.
- Match model IDs to the served catalog. Keep credential values out of profiles,
  metadata, logs, and results; use configured environment-variable references.
- Preserve [DeepSeek credential-file validation and fallback](../docs/configuration.md#external-deepseek).
- For managed SGLang, validate endpoint and measurement settings using full option
  names; reject aliases and abbreviations that bypass those checks, keys containing
  `=`, and scalar values or list items starting with `-` unless numeric. Pass other
  native options through for SGLang to validate.
- Remove model credentials from managed SGLang's child environment. Use HTTPS for
  remote/credentialed endpoints; local HTTP uses a non-secret placeholder. URL
  validation does not enforce this [transport policy](../docs/implementation/model-runtime.md#implementation-gap-http-transport-policy).
- `aries setup PROFILE` only prepares pinned data/images; it must not contact
  model endpoints or start a model runtime. `aries PROFILE` runs the experiment
  or [replay](../docs/configuration.md#sandbox-call-replay).
- Require historical response checks unless the replay profile disables them.
  Admit [request-only Harbor evidence](../docs/design/replayer.md#harbor-response-comparison)
  and [foreground Bash stdout spills](../docs/replay-limitations.md#harbor-conversion-limits)
  only when both the export `response_check` and profile `replay.response_check`
  are `false`. Validate source integrity and request evidence in all modes.
  Do not treat request-only evidence as historical dispatch or completion.
- [Convert Harbor ATIF](../docs/quick-start.md#replay-a-harbor-atif-recording)
  before replay. Reconvert Harbor v1 sources from the original ATIF. The app
  and scheduler consume only the converted source. Keep import inputs separate
  from replay outputs.

`profiles/experiments/` holds the paper-reproduction profiles; their settings are
documented in [configuration](../docs/configuration.md#paper-reproduction-profiles).

Human references: [configuration](../docs/configuration.md),
[quick start](../docs/quick-start.md),
[runtime](../docs/design/runtime.md), [support matrix](../docs/supported.md).
