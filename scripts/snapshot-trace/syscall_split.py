#!/usr/bin/env python3
"""Split each retained syscall trace into shell startup and the command. Read-only.

Rule: the startup part ends right after the shell process (the first execve, /bin/bash) closes
/root/.bashrc, plus the signal-mask records that follow it. The startup part also holds every
record of the two helper programs that the login scripts run (/usr/bin/id, /usr/bin/run-parts).
The command part is everything else: the command's programs with all descendants, and the shell's
own work for the command (pipes, redirections, here-documents, forks, waits).
"""
import json, re, sys
from pathlib import Path

work = Path(sys.argv[1])
pat = re.compile(r'^(\d+)\s+(\d+\.\d+)\s+([A-Za-z0-9_]+)\((.*)')
HELP = {'/usr/bin/id', '/usr/bin/run-parts'}
MASK = ('rt_sigprocmask', 'rt_sigaction', 'rt_sigreturn')
out = []
for row in json.loads((work / 'execute-joined.json').read_text()):
    seq = row['call']['sequence']
    if not row['trace']:
        out.append(dict(seq=seq, command_names=None))
        continue
    recs = []
    for line in (work / 'execute-traces' / row['trace']['file']).read_text().splitlines():
        m = pat.match(line)
        if m:
            recs.append((int(m[1]), m[3], m[4]))
    execs = [(i, p, a.split(',')[0].strip('"')) for i, (p, n, a) in enumerate(recs) if n == 'execve']
    assert execs[0][2] == '/bin/bash', seq
    main, helpers = execs[0][1], {p for _, p, t in execs if t in HELP}
    close = [i for i, (p, n, a) in enumerate(recs) if p == main and n == 'close' and a.startswith('3</root/.bashrc>')]
    assert len(close) == 1, seq
    cut = close[0] + 1
    while cut < len(recs) and recs[cut][0] == main and recs[cut][1] in MASK:
        cut += 1
    first_command = next(e for e in execs if e[2] not in HELP | {'/bin/bash'})
    assert cut <= first_command[0], seq
    startup = [(p, n) for i, (p, n, a) in enumerate(recs) if i < cut or p in helpers]
    command = [(p, n) for i, (p, n, a) in enumerate(recs) if i >= cut and p not in helpers]
    startup_names = sorted({n for _, n in startup})
    command_names = sorted({n for _, n in command})
    # The two parts partition the full list that the report already shows.
    assert sorted(set(startup_names) | set(command_names)) == row['trace']['syscalls'], seq
    out.append(dict(seq=seq, file=row['trace']['file'], records=len(recs), startup_records=len(startup),
                    startup_names=startup_names, command_records=len(command), command_names=command_names,
                    new_names=sorted(set(command_names) - set(startup_names)),
                    command_pids=sorted({p for p, _ in command}), first_program=first_command[2]))
json.dump(out, (work / 'syscall-split.json').open('w'), indent=1)
sets = {tuple(x['startup_names']) for x in out if x.get('startup_names')}
print('calls with a trace:', sum(1 for x in out if x.get('records')), '| one startup set:', len(sets) == 1,
      '| startup names:', len(next(iter(sets))), '| startup records:',
      min(x['startup_records'] for x in out if x.get('records')), '-', max(x['startup_records'] for x in out if x.get('records')))
