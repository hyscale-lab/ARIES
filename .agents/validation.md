# Validation

- Choose checks for the changed behavior; reuse coverage and avoid trivial
  forwarding tests. Assert observable contract behavior, not incidental wrappers
  or structure. Existing tests alone do not justify an extra policy. The full
  suite is for release validation, not every edit.
- Release checks: `make build`, `make test`, `make test-race`, `make lint`,
  `make integration`. Unit/race tests require neither Docker nor paid APIs;
  integration uses real containers and a deterministic fake model endpoint.
- When changing `pkg/deployment/apptainer`, also run `make integration-apptainer`
  on a host with Apptainer; see [its tests](../docs/implementation/apptainer.md#tests).
- Make configures local Go caches; direct Go commands may need
  `GOCACHE=$PWD/.cache/go-build GOMODCACHE=$PWD/.cache/go-mod`.
- Documentation-only edits need content/link/anchor checks and `git diff --check`.
- Paid runs require authorization. Use the existing
  `profiles/{hermes,openclaw}-tb2-fix-git-deepseek.json` smoke profiles when relevant.
  Inspect `runs/<run-id>/run-result.json`: harness outcome, evaluation score,
  confirmed isolation, task cleanup/errors, and shared infrastructure observation
  and cleanup/errors. Exit status alone is insufficient.
- After runtime work, check for leaked containers, networks, processes, listeners,
  and credential files. Scan private artifacts without printing secrets.
- With `--record-for-replay`, check the private Hermes gRPC audit before live
  evaluation. Aggregate audit failure leaves revocation unconfirmed; block live
  evaluation and report cleanup truthfully. See
  [capture failure rules](../docs/replay-limitations.md#size-and-capture-bounds).
- Test replay with synthetic evidence and no agent or grader. Check execution,
  response status, and cleanup independently in the
  [replay results](../docs/run-results.md#sandbox-call-replay-results).
- Use synthetic ATIF to check
  [Harbor import](../docs/quick-start.md#replay-a-harbor-atif-recording) for a
  complete run and one occurrence. Check zero calls with comparisons enabled,
  Bash with comparisons disabled, source provenance, and preflight rejection
  of incompatible evidence and Harbor v1. Check unchecked request-only `Read`
  without an observation and rejection of linked errors or contradictions.
  Check that an offset-only `Read` requires linked EOF evidence and reads to
  the live end of the file, not the historical line count.
  Check acceptance of an unchecked final Bash request with no result or
  timeout. Check rejection if any call follows it in raw ATIF order, even
  if the converter omits that call. For foreground spills, check
  unchecked-only admission, complete fresh stdout without stderr, and
  visibility to the next call. Check that failure or cancellation cannot
  publish a partial destination. Check that an unconfirmed prepare or
  publication stops replay. A valid spill audit must retain the normal
  ATIF timing limitation. Run Go preflight on the synthetic export.
- Keep credentials, datasets, and run artifacts ignored. Report actual evidence
  and validation gaps.

Details: [Makefile](../Makefile), [run/artifact guide](../docs/run-results.md).
