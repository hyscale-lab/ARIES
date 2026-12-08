# F1 native run plan: local tester checks

**Result: HOLD**

I ran local checks only. I did not contact the worker or change the plan.

## Code checks

- The plan has 32 Bash blocks. Raw `bash -n` passed 28 blocks.
- Blocks 21, 22, and 28 fail raw parsing because they contain plan placeholders:
  `SEQ=<1..7>`, `<step 21 here>`, and `<F1B ARGS>`. Each passed after replacing
  its placeholder with a valid sample value.
- Block 31 also fails after placeholder handling. The E1 absence check puts
  `&&` inside a Bash array assignment. Bash reports a syntax error near `&&`.
  This block needs a command form that passes the two tests as one command
  argument, such as a `sh -c` command.
- I found six embedded Python snippets. All pass
  `ast.parse(..., feature_version=(3, 9))`. This includes the socket peer
  snippet and both guest Python scripts.
- The watchdog payload in plan section 1 equals the RUNBOOK section 5 payload
  after removing the function wrapper and normalizing indentation.

## jq and byte checks

I ran all six jq expressions against small mock inputs: empty roster, detail
object, singleton roster, provider log span, process roster, and verifier
receipt. Each returned the expected result. The singleton-roster expression
also rejected a different sandbox ID.

Step 19 preflight bytes match the stated hashes:

- Stdout: 4 bytes, hex `4100420a`, SHA-256
  `a2e9768fee6bf5a0338f228bb28865c7eedd0345e5f104066c475442a1e31faa`.
- Stderr: 20 bytes, hex `7374726163653a20746f6f6c007374646572720a`, SHA-256
  `8a089f105ec782e08ab8b43100a542bcda7d591eea85447ecc62f10db91474cf`.

## Values and decisions not defined by the plan

- **Step 1:** `SCOPE` has no path or launcher text. The plan says the lead must
  supply the launcher or name F1C. Credential access for the operator also
  depends on that decision.
- **Step 10:** The required held-pidfd process is not implemented or specified
  as executable commands. The plan leaves this open to F1C or lead text.
- **Step 13:** `JOIN_SRC` is used but never declared or assigned. The local
  source path and transfer route for the kit files are also not stated.
- **Step 21:** The actual `runc ps --format json` schema is not fixed. The plan
  says to stop if `.processes[].pid` does not match; the field must be confirmed
  from the run output.
- **Step 25:** `JOIN` and `<F1B ARGS>` are placeholders in the plan. The
  updated F1B handoff now supplies these values, but the plan still says that
  handoff does not exist. More importantly, the plan extracts
  `.files.receipt.sha256` into `RECEIPT`. The join requires the
  `.files.syscalls.sha256` digest. Passing the receipt-file digest will refuse.
- **Step 28:** Disposal requires a VMM-holder exit result. That result depends
  on the unresolved holder from step 10.

Other values such as `VM`, `BOOT`, `WUID`, `WGID`, `STATUS`, and per-call
nonces have steps that obtain them. They are runtime results, not missing
plan inputs.
