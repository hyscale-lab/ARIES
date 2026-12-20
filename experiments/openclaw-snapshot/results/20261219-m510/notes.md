# Snapshot-safe randomness in clones

2026-12-19, a new set of CloudLab Utah m510 nodes (SMT and turbo on, unlike
`../20261217-m510`, so compare times only within this page). Firecracker
v1.18.0 and guest kernel 6.1.155, as before. OpenClaw 2026.7.1, fake model.

**Question:** does AWS's snapshot-safe OpenSSL (`openssl-snapsafe-libs`) give
each clone its own random state on our Firecracker host?

**Answer:** yes, but only together with a reseed call after each restore.
Request ids also need Node's own cache turned off.

## Why the original image cannot use it

OpenClaw's image has the official Node 24.16.0, which has OpenSSL 3.5.6 built
in (`node_shared_openssl` is `false`). `vm/snapsafe.Dockerfile` puts the same
OpenClaw on Amazon Linux 2023, whose Node 24.24.0 uses the system's OpenSSL
3.5.8.

## Results

8 clones at once, 3 rounds each (`clones.jsonl`). Each cell is the number of
different values among the 8 clones; every round gave the same counts.

| | TLS client random and key share | `randomBytes` | Gateway completion ids | `Math.random()` |
| --- | --- | --- | --- | --- |
| 1. Original image | **1** | 1 | 1 | 1 |
| 2. Snapshot-safe OpenSSL only | **1** | 1 | 1 | 1 |
| 3. …and a reseed after the restore | **8** | 8 | 1 | 1 |
| 4. …and Node's random caches off | **8** | 8 | 8 | 1 |

In variants 3 and 4 the key shares also differ across all 24 clones.

- **The TLS risk is real:** with the original image, all 24 clones sent the
  same client random and the same key share, so they held the same ephemeral
  private key.
- **The swap alone does nothing (2).** The library reseeds when the counter
  in `/dev/sysgenid` changes. The guest kernel has that device
  (`CONFIG_SYSGENID=y`), but a restore did not change the counter. Without
  the device the library also says nothing and acts as normal OpenSSL.
- **The reseed (3):** `vm/sysgenid-bump.c` raises the counter. The guest
  agent runs it on `POST /reseed`, before the clone gets its task.
- **The caches (4):** `randomUUID()` and `randomInt()` answer from blocks
  drawn before the snapshot. `vm/uncached-random.js`, preloaded with
  `NODE_OPTIONS`, makes them draw fresh bytes.
- **Permissions:** `/dev/sysgenid` is root-only, and the library aborts Node
  if it cannot open it. `vm/aries-init` makes it readable.

## Cost

| Mean of 24 clones | Ready | Reseed | First answer | RSS |
| --- | --- | --- | --- | --- |
| 1. Original image | 0.16 s | n/a | 3.99 s | 481 MiB |
| 4. All three parts | 0.19 s | 0.08 s | 4.11 s | 483 MiB |

## Limits

- The TLS handshake came from the guest agent's process, not the gateway's.
  The gateway's OpenSSL did reseed: its completion ids differ in variant 4.
- **A window remains** between the restore and the reseed (about 0.3 s here,
  since the agent is called after `/readyz`). Anything a process draws in it
  still repeats.
- `Math.random()` still repeats. A traced run of the original image in Docker
  (start, a failed model call and its retry, two tool calls, two answers)
  used it only for markers inside two glob libraries, a debug-log label per
  model call, and the retry's delay. OpenTelemetry trace ids, gRPC channel
  ids and some MCP login ids would use it too.
- TLS connections and keys made before the snapshot stay shared, and so does
  the gateway's device identity, a key pair. From OpenClaw's code, it is used
  to pair with other gateways and devices, and to pick when heartbeats run
  (so clones' heartbeats would coincide).
- Only a fake model was used, over HTTP. No ARIES task was run on the Amazon
  Linux image.
