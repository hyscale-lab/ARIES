L="$SPOOL/e1-roster"; mkdir -m 0700 "$L"
ARGV=("$AENV" exec "$VM" runc ps --format json zb-workload); f1cli "$L" && crc=0 || crc=$?      # only the container init; if legitimate descendants remain, wait for them
L="$SPOOL/e1-rehash"; mkdir -m 0700 "$L"
ARGV=("$AENV" exec "$VM" runc exec --cwd /workspace zb-workload /usr/bin/python3 -B -c '
import hashlib, os, re, stat, sys
root = sys.argv[2]; names = []
def l(n): return os.lstat(os.path.join(root, n))
s = l(""); assert stat.S_ISDIR(s.st_mode) and stat.S_IMODE(s.st_mode) == 0o700
for item in sys.argv[3:]:
    name, mode, digest = item.split(":"); s = l(name)
    assert stat.S_IMODE(s.st_mode) == int(mode, 8), name
    if digest != "dir":
        p = os.path.join(root, name)
        assert stat.S_ISREG(s.st_mode) and hashlib.sha256(open(p, "rb").read()).hexdigest() == digest, name
    names.append(name); print(name, oct(s.st_mode & 0o7777), s.st_uid, s.st_gid)
for e in os.listdir(root):
    if e not in names:
        assert re.fullmatch(r"call-[1-7]-[0-9a-f]{64}", e) and stat.S_ISDIR(l(e).st_mode), e
        names.append(e)
assert sorted(names) == sorted(os.listdir(root))
for d, dirs, fs in os.walk(root):
    assert "__pycache__" not in dirs + fs, d
assert os.listdir(os.path.join(root, "late-out")) == ["late"]
assert open(os.path.join(root, "late-out", "late"), "rb").read() == b"x"
print("residue-clean", len(names))
' f1-e1 "$ROOT" "strace:0500:$STRACE" "fixture:0500:$FIXTURE" "verify.py:0400:$VERIFY" "join.py:0400:$JOIN" "nonexec:0600:$FIXTURE" "late-out:0700:dir" "deny:0700:dir")
f1cli "$L" && crc=0 || crc=$?
