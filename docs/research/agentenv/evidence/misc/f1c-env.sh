# env of the F1 run: plan section 1 text (variables and functions)
set -uo pipefail        # [change R3] no -e: C5, D1 and D5 end with expected non-zero statuses
AENV=/local/zb-study3-stock/cli-bundle/aenv
SEED=01a22655-3ec1-79b1-bdff-6e8f54771b9b
STRACE=d8debd7edd4ddbb4d1e7719f261c31865b1df31d9800872721cc845b759faccf
FIXTURE=13a4b414f40c6e0a5355852fd04e62182fa8f302cc8a764bb25a4b0c7239da86
VERIFY=3648b2e32abdc943faf6b74b26f6181d61baebe98a86cb4c58909d4352716740
JOIN=d675d485d684299d37db75898d5f24a1f68c092ffd32fd6c857dbf913ef44b50
RUN=ed181d516037826fd48d7e11b171e236b3b9132ac41c9be89c8be685d71f0b3f   # [change P5] literal
SCOPE=/local/zb-study3-stock/f1-$RUN
ROOT=/opt/freight-f1-$RUN
GROOT=/workload/rootfs$ROOT
f1cli()        { local OUT=$1; "$SPOOL/f1c/F1C-f1cli.sh" "$SCOPE" "$OUT" cli "${ARGV[@]}"; }
f1cli_detail() { "$SPOOL/f1c/F1C-f1cli.sh" "$SCOPE" "$1" detail "$2"; }
f1cli_code()   { "$SPOOL/f1c/F1C-f1cli.sh" "$SCOPE" "$1" code "$2"; }
f1cli_manifest() { "$SPOOL/f1c/F1C-f1cli.sh" "$SCOPE" "$1" manifest "$2" "sha256:$3"; }
peer_bind() { local out=$1    # [change P7] the step 9 text; step 9 and step 28 call it
sudo -n python3 -B - "$VM" "$SCOPE" <<'PY' | tee "$out"
import json, os, socket, struct, sys
from pathlib import Path
vm, scope = sys.argv[1], sys.argv[2]
# Socket path from the provider log span of this launch (run-pilot.py:31-46, worker copy).
paths = set()
for line in open(scope + "/server.log", encoding="utf-8", errors="replace"):
    try:
        d = json.loads(line)
    except ValueError:
        continue
    spans = [*d.get("spans", []), d.get("span", {})]
    if not any(isinstance(s, dict) and s.get("sandbox_id") == vm for s in spans):
        continue
    if d.get("fields", {}).get("message") == "starting sandbox from snapshot config":
        paths.add(str(Path(d["fields"]["fc_cwd"]) / "firecracker.socket"))
if len(paths) != 1:
    raise SystemExit("stop: expected one attributed restored Firecracker socket, found %d" % len(paths))
logged = Path(paths.pop()).resolve()   # the form in the server namespace (/mnt/...)
path = logged
# class c: /mnt is the short bind of the launcher. The host read uses the scope path.
if str(path).startswith("/mnt/"):
    path = Path(scope + str(path)[len("/mnt"):])
# Cross-check (tb41-arm.sh:47-51): one firecracker child of the scope server, with a kvm-vcpu fd.
spid = int(Path(scope + "/server.pid").read_text())
# [change P8] Start ticks of the scope server must equal server.start (PID reuse guard).
want = int(Path(scope + "/server.start").read_text())
if int(open("/proc/%d/stat" % spid).read().rsplit(")", 1)[1].split()[19]) != want:
    raise SystemExit("stop: the scope server start ticks differ from server.start")
if os.readlink("/proc/%d/exe" % spid) != "/local/zb-study3-stock/server-bundle/server":
    raise SystemExit("stop: the scope server executable differs")
vmms = []
for p in os.listdir("/proc"):
    if not p.isdigit():
        continue
    try:
        if open("/proc/" + p + "/comm").read().strip() != "firecracker":
            continue
        if int(open("/proc/" + p + "/stat").read().rsplit(")", 1)[1].split()[1]) != spid:
            continue
        if not any("kvm-vcpu" in os.readlink("/proc/" + p + "/fd/" + fd) for fd in os.listdir("/proc/" + p + "/fd")):
            continue
    except OSError:
        continue
    vmms.append(int(p))
if len(vmms) != 1:
    raise SystemExit("stop: expected one firecracker child of the scope server, found %d" % len(vmms))
# Peer binding (host_sample.py:71-93).
with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as peer:
    peer.settimeout(0.1)
    directory = os.open(path.parent, os.O_DIRECTORY)
    try:
        peer.connect("/proc/self/fd/%d/%s" % (directory, path.name))
    finally:
        os.close(directory)
    pid, _, _ = struct.unpack("3i", peer.getsockopt(socket.SOL_SOCKET, socket.SO_PEERCRED, 12))
if pid != vmms[0]:
    raise SystemExit("stop: the peer differs from the cross-check VMM")
procfd = os.open("/proc/%d" % pid, os.O_DIRECTORY)
proc = Path("/proc/self/fd") / str(procfd)
fields = (proc / "stat").read_text().rsplit(")", 1)[1].split()
args = (proc / "cmdline").read_bytes().split(b"\0")
if args.count(b"--api-sock") != 1:
    raise SystemExit("stop: --api-sock count")
arg = args[args.index(b"--api-sock") + 1]
if not arg.startswith(b"/"):
    # A relative argument is resolved against the peer cwd (review R7).
    arg = os.readlink("/proc/%d/cwd" % pid).encode() + b"/" + arg
if os.path.normpath(os.fsdecode(arg)) != str(logged):
    raise SystemExit("stop: the peer does not have the bound --api-sock argument")
print("PEER", pid, "PEER_TICKS", int(fields[19]), "state", fields[0])
print("ns", os.readlink(proc / "ns/net"), os.readlink(proc / "ns/mnt"))
print("cgroup", open("/proc/%d/cgroup" % pid).read().strip())
PY
PEER=$(awk '/^PEER /{print $2}' "$out"); PEER_TICKS=$(awk '/^PEER /{print $4}' "$out")
}
SPOOL="$HOME/f1-native-$RUN"
KIT=$SPOOL/F1-native-746401ef-v2-rerun-glm54
VM=$(cat "$SPOOL/vm-id.txt" 2>/dev/null)
PEER=$(cut -d" " -f1 "$SPOOL/peer.txt" 2>/dev/null)
PEER_TICKS=$(cut -d" " -f2 "$SPOOL/peer.txt" 2>/dev/null)
BOOT=$(cat "$SPOOL/boot-id.txt" 2>/dev/null)
GEN=1
WUID=0
WGID=0
