# F1A local recheck: hold `5ec33f43`

**The named regressions pass. One malformed unfinished/resumed pair still qualifies.** This fails the F1A requirement to reject malformed interior records. Keep native staging and I2 on hold.

Verified commit `5ec33f43ecb41e3e53d3568441912a6c53fc55b8` and all ten entries of `F1A-framing-pins.sha256`. Manifest SHA-256: `3fc6dd2a76a597146489dbd2ce11bcf9f60ad174f1a47541ddd7b24f1c48cd9d`. The seven pinned direct tests passed on local aarch64. These included the normal binary reply, kernel exec, root terminal, caps and abort-only controls.

I also used a fresh local `zero` capture. For each case I preserved its receipt, first exec, root terminal, offsets and byte count. I replaced only the interior rows, padding the first PID column. The verifier rejected a bare `write(`, an orphan resume, wrong-task and wrong-syscall resumes, an unfinished call at terminal, and an unclosed FD annotation. It accepted a correctly paired read with `? ERESTARTSYS` and an interleaved child with `? <unavailable>`.

## Remaining blocker

Repeat the same-size test in `test_direct.py` with these two interior bodies, using the original root PID for both:

```text
getuid() = 0 <unfinished ...>
<... getuid resumed>
```

Expected: refusal. Observed: `qualify(call, identity, fixture, 0)` returned success. The first record already contains a complete call and return value before the unfinished marker. The resume adds nothing. The verifier joins the halves and validates only the reconstructed `getuid() = 0`. Matching PID and syscall name does not validate the split. Add this as a negative alongside the valid interleaved restart case.

Cancellation and host timeout still require an independent abort outcome; a later complete capture cannot replace it. The static x86-64 artifacts were hash-checked only. No source edits, SSH, worker staging or native execution.
