#!/usr/bin/env python3
"""Exploratory: find the end of the dynamic-loader phase after each execve. Read-only."""
import json, re, sys
from pathlib import Path

work = Path(sys.argv[1])
rows = json.loads((work / 'execute-joined.json').read_text())
pat = re.compile(r'^(\d+)\s+(\d+\.\d+)\s+([A-Za-z0-9_]+)\((.*)')


def segments(recs):
    segs, cur = [], {}
    for p, n, a in recs:
        if n == 'execve':
            segs.append([p, a.split(',')[0].strip('"'), []])
            cur[p] = segs[-1]
        elif p in cur:
            cur[p][2].append((n, a))
    return segs


def loader_end(r2):
    """Index of the munmap that releases the ld.so.cache mapping, or None."""
    cache, seen = None, None
    for i, (n, a) in enumerate(r2):
        if n == 'openat' and 'ld.so.cache' in a:
            seen = i
        if n == 'mmap' and cache is None and seen is not None and i - seen <= 3 and a.startswith('NULL, ') and 'PROT_READ, MAP_PRIVATE, ' in a:
            m = re.search(r'= (0x[0-9a-f]+)$', a)
            if m:
                cache = (m.group(1), a.split(',')[1].strip())
        if cache and n == 'munmap' and a.startswith(cache[0] + ', ' + cache[1]):
            return i
    return None


tot = found = static = 0
loader_names = set()
for r in rows:
    if not r['trace']:
        continue
    recs = []
    for line in (work / 'execute-traces' / r['trace']['file']).read_text().splitlines():
        m = pat.match(line)
        if m:
            recs.append((int(m[1]), m[3], m[4]))
    for pid, prog, r2 in segments(recs):
        tot += 1
        dynamic = any(n == 'openat' and 'ld.so.cache' in a for n, a in r2[:12])
        if not dynamic:
            static += 1
            continue
        e = loader_end(r2)
        if e is None:
            print('NO LOADER END', r['call']['sequence'], prog)
            continue
        found += 1
        loader_names.update(n for n, _ in r2[:e + 1])
print(f'exec segments: {tot} | dynamic with a loader end: {found} | without dynamic loader: {static}')
print(f'loader-phase names ({len(loader_names)}):', ' '.join(sorted(loader_names)))

r = next(x for x in rows if x['call']['sequence'] == 3)
recs = []
for line in (work / 'execute-traces' / r['trace']['file']).read_text().splitlines():
    m = pat.match(line)
    if m:
        recs.append((int(m[1]), m[3], m[4]))
cat = [s for s in segments(recs) if s[1] == '/usr/bin/cat'][0]
e = loader_end(cat[2])
print(f'\ncall 3, cat: {len(cat[2])} records after execve; loader phase = first {e + 1}; after loader = {len(cat[2]) - e - 1}')
print('after the loader:')
for n, a in cat[2][e + 1:]:
    print(f'   {n}({a[:78]}')
