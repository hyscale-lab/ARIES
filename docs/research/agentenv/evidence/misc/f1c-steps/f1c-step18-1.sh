OUT="$SPOOL/c4"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" exec "$VM" runc exec --cwd /workspace zb-workload /usr/bin/python3 -B -c '
import hashlib, os, stat, sys
root = sys.argv[2]
st = os.lstat(root)
assert stat.S_ISDIR(st.st_mode) and stat.S_IMODE(st.st_mode) == 0o700, "root mode"
print("root", oct(st.st_mode & 0o7777), st.st_uid, st.st_gid)
names = []
for item in sys.argv[3:]:
    name, mode, digest = item.split(":")
    s = os.lstat(os.path.join(root, name))
    assert stat.S_IMODE(s.st_mode) == int(mode, 8), (name, oct(s.st_mode))
    if digest == "dir":
        assert stat.S_ISDIR(s.st_mode) and not os.listdir(os.path.join(root, name)), name
    else:
        assert stat.S_ISREG(s.st_mode), name
        assert hashlib.sha256(open(os.path.join(root, name), "rb").read()).hexdigest() == digest, name
    names.append(name)
    print(name, oct(s.st_mode & 0o7777), s.st_uid, s.st_gid, digest[:12])
assert sorted(os.listdir(root)) == sorted(names), "entry set"
' f1-c4 "$ROOT" "strace:0500:$STRACE" "fixture:0500:$FIXTURE" "verify.py:0400:$VERIFY" "join.py:0400:$JOIN" "nonexec:0600:$FIXTURE" "late-out:0700:dir" "deny:0700:dir")
f1cli "$OUT" && crc=0 || crc=$?
