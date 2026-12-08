#!/usr/bin/env python3
"""Fourth column: syscalls of the programs' own work, after process start. Read-only.

Per trace: join strace's split lines (<unfinished ...> / <... resumed>) per pid, cut the shell
startup as syscall_split.py does, then take every exec segment of a non-helper program and keep
only its own work:
  A. process start ends at the munmap that releases the ld.so.cache mapping (dynamic programs);
     a program that does not open ld.so.cache has no loader phase and starts at once;
  B. from what remains, drop the C library initialization and locale loading by name and path:
     getrandom, brk, and any record that names locale-archive or /gconv/.
Signal and exit notices are not syscalls and are not listed.
"""
import json, re, sys
from pathlib import Path

work = Path(sys.argv[1])
LINE = re.compile(r'^(\d+)\s+(\d+\.\d+)\s+(.*)')
CALL = re.compile(r'^([A-Za-z0-9_]+)\((.*)')
RESUMED = re.compile(r'^<\.\.\. ([A-Za-z0-9_]+) resumed>\s?(.*)')
UNFINISHED = ' <unfinished ...>'
HELP = {'/usr/bin/id', '/usr/bin/run-parts'}
MASK = ('rt_sigprocmask', 'rt_sigaction', 'rt_sigreturn')
LIBC_INIT = {'getrandom', 'brk'}
LOCALE = ('locale-archive', '/gconv/')


def records(path):
    """Return [(pid, name, text)] with split lines joined; text is everything after the name."""
    out, pending = [], {}
    for line in path.read_text().splitlines():
        m = LINE.match(line)
        if not m:
            continue
        pid, body = int(m[1]), m[3]
        r = RESUMED.match(body)
        if r:
            entry = pending.pop(pid, None)
            if entry is None or not entry.startswith(r[1] + '('):
                raise ValueError('unmatched resume')
            body = entry + r[2]
        c = CALL.match(body)
        if not c:
            continue  # signal or exit notice
        if body.endswith(UNFINISHED):
            pending[pid] = body[:-len(UNFINISHED)]
            continue
        out.append((pid, c[1], c[2]))
    return out


def loader_end(seg):
    """Index of the munmap of the ld.so.cache mapping, or None when there is no loader phase."""
    cache, fd, size = None, None, None
    for i, (n, t) in enumerate(seg):
        if n == 'openat' and '/etc/ld.so.cache' in t and '= ' in t:
            fd = re.search(r'= (\d+)<', t)
        elif fd and n == 'mmap' and t.startswith('NULL, ') and t.split(',')[3].strip() == 'MAP_PRIVATE' and t.split(',')[4].strip().startswith(fd.group(1) + '<'):
            size = t.split(',')[1].strip()
            cache = re.search(r'= (0x[0-9a-f]+)$', t)
        elif cache and n == 'munmap' and t.startswith(cache.group(1) + ', ' + size):
            return i
    return None


def own_work(recs, cut):
    """Distinct names and record count of the programs' own work in the command part."""
    names, count, programs, segments = set(), 0, [], 0
    current = None  # (pid, program, [records]) of the latest execve of each pid
    latest = {}
    for i, (pid, n, t) in enumerate(recs):
        if i < cut or pid in latest and latest[pid][1] in HELP:
            continue
        if n == 'execve':
            current = [pid, t.split(',')[0].strip('"'), []]
            latest[pid] = current
            programs.append(current[1])
            segments += 1
            continue
        if pid in latest:
            latest[pid][2].append((n, t))
    for pid, program, seg in (v for v in latest.values()):
        # only the part of each pid's segment that lies in the command part is in `seg`
        if program in HELP:
            continue
        end = loader_end(seg)
        for n, t in seg[(end is not None) and end + 1:]:
            if n in LIBC_INIT or any(k in t for k in LOCALE):
                continue
            names.add(n)
            count += 1
    return sorted(names), count, segments, sorted(set(programs))


out = []
for row in json.loads((work / 'execute-joined.json').read_text()):
    seq = row['call']['sequence']
    if not row['trace']:
        out.append(dict(seq=seq, own_names=None))
        continue
    recs = records(work / 'execute-traces' / row['trace']['file'])
    execs = [(i, p, t.split(',')[0].strip('"')) for i, (p, n, t) in enumerate(recs) if n == 'execve']
    assert execs[0][2] == '/bin/bash', seq
    main, helpers = execs[0][1], {p for _, p, t in execs if t in HELP}
    close = [i for i, (p, n, t) in enumerate(recs) if p == main and n == 'close' and t.startswith('3</root/.bashrc>')]
    assert len(close) == 1, seq
    cut = close[0] + 1
    while cut < len(recs) and recs[cut][0] == main and recs[cut][1] in MASK:
        cut += 1
    names, count, segments, programs = own_work(recs, cut)
    assert set(names) <= set(row['trace']['syscalls']), seq
    out.append(dict(seq=seq, own_names=names, own_records=count, segments=segments, programs=programs))
json.dump(out, (work / 'syscall-program.json').open('w'), indent=1)
for x in out:
    if x['own_names'] is None:
        print(f"call {x['seq']:2d}: no trace")
    else:
        print(f"call {x['seq']:2d}: own names {len(x['own_names']):2d} | own records {x['own_records']:6d} | exec segments {x['segments']:3d} | programs {len(x['programs']):2d}")
