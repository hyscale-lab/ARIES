#!/usr/bin/env python3
"""Stock POSIX checkpoint lifecycle. stdout is a private pipe to the replay process."""
import argparse
from contextlib import contextmanager
import fcntl
from concurrent.futures import ThreadPoolExecutor, wait
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import re
import select
import subprocess
import time
import tomllib
from urllib.error import HTTPError
from urllib.parse import urlsplit
import urllib.request
from uuid import UUID

from checkpoint_classes import collect, composition
from host_sample import bind, process_status

now = time.monotonic_ns
FREIGHT_STEPS = (4, 5, 6, 7, 8, 9, 11, 12, 13, 14, 16, 17, 18, 19, 20)
FREIGHT_SEED = '01a22655-3ec1-79b1-bdff-6e8f54771b9b'
FREIGHT_ARMS = ('stock', 'release-pin-unsafe')
# I2-lite prototype: the direct tracer runs inside runc exec (live_boundary.DIRECT_MODES). It reuses the
# optimistic Consider, release and restore path with its own trace source.
DIRECT_MODES = ('direct-shadow', 'direct-execute')
OPTIMISTIC_MODES = ('optimistic-shadow', 'optimistic-execute', *DIRECT_MODES)
EXECUTE_MODES = ('optimistic-execute', 'direct-execute')
FREIGHT_CENSUS = r'''set -eu
export LC_ALL=C
tcp_count() {
    # An exact final marker proves the table ended with a newline and the read succeeded.
    { if cat "$1"; then printf ".\n"; else printf "read failure\n"; fi; } | awk -v address_size="$2" '
        function hex(s, n) { return length(s) == n && s ~ /^[0-9A-F]+$/ }
        function pair(s, x, y, a) {
            return split(s, a, ":") == 2 && hex(a[1], x) && hex(a[2], y)
        }
        NR == 1 {
            endpoint = address_size == 8 ? "rem_address" : "remote_address"
            if (NF != 12 || $1 != "sl" || $2 != "local_address" || $3 != endpoint || $4 != "st" ||
                $5 != "tx_queue" || $6 != "rx_queue" || $7 != "tr" || $8 != "tm->when" ||
                $9 != "retrnsmt" || $10 != "uid" || $11 != "timeout" || $12 != "inode") bad = 1
            next
        }
        $0 == "." { if (footer) bad = 1; footer = 1; next }
        {
            short = $4 ~ /^(03|06|0C)$/
            if (footer || (NF != 17 && !(NF == 12 && short)) ||
                $1 !~ /^[0-9]+:$/ || !pair($2, address_size, 4) || !pair($3, address_size, 4) ||
                $4 !~ /^0[1-9ABC]$/ || !pair($5, 8, 8) || !pair($6, 2, 8) || !hex($7, 8) ||
                $8 !~ /^[0-9]+$/ || $9 !~ /^[0-9]+$/ || $10 !~ /^[0-9]+$/ ||
                $11 !~ /^[0-9]+$/ || $12 !~ /^[0-9A-Fa-f]+$/) bad = 1
            if (NF == 17) {
                for (i = 13; i <= 17; i++) if ($i !~ /^-?[0-9]+$/) bad = 1
            }
            if ($4 !~ /^(06|07|0A)$/) n++
        }
        END { if (bad || !footer) exit 1; print n+0 }
    '
}
work_net=
for n in zb-workload zb-event-feed;do
    state=$(runc state "$n")
    id=$(printf '%s\n' "$state"|sed -n 's/.*"pid": *\([0-9]*\).*/\1/p')
    test -n "$id"
    cg=$(awk -F: '$1==0{print $3}' /proc/$id/cgroup)
    test "${cg#/}" != "$cg"
    root="/sys/fs/cgroup$cg"
    children=$(find "$root" -mindepth 1 -maxdepth 1 -type d -print)
    shape=leaf
    if [ -n "$children" ]; then shape=nonleaf; fi
    ns=$(readlink "/proc/$id/ns/net")
    procs=$(wc -l <"$root/cgroup.procs")
    threads=$(wc -l <"$root/cgroup.threads")
    echo "$n $id $cg $procs $threads $shape $ns"
    if [ "$n" = zb-workload ]; then work_net=$ns; fi
done
if [ "$work_net" = "$ns" ]; then
    tcp=$(tcp_count /proc/$id/net/tcp 8)
    tcp6=$(tcp_count /proc/$id/net/tcp6 32)
    echo "inflight $((tcp + tcp6))"
else
    echo 'inflight unchecked'
fi'''


def uid(value):
    if str(UUID(value)) != value:
        raise ValueError("expected a canonical stock UUID")
    return value


def atomic(path, obj):
    temp = path.with_name(path.name + ".tmp")
    temp.write_text(json.dumps(obj) + "\n")
    temp.replace(path)


def progress_allows_pause(current, expected):
    def parse(roster):
        if len(roster) != 3:
            raise ValueError('expected both Freight roles and the TCP census')
        identities, counts, shapes, namespaces = [], [], [], []
        for row, role in zip(roster[:2], ('zb-workload', 'zb-event-feed')):
            name, pid, cgroup, processes, threads, shape, namespace = row.split()
            if (name != role or int(pid) < 1 or not cgroup.startswith('/')
                    or int(processes) < 1 or int(threads) < int(processes)
                    or shape not in ('leaf', 'nonleaf') or not re.fullmatch(r'net:\[[1-9][0-9]*\]', namespace)):
                raise ValueError('invalid Freight process roster')
            identities.append((name, pid, cgroup))
            counts.extend((int(processes), int(threads)))
            shapes.append(shape)
            namespaces.append(namespace)
        marker, count = roster[2].split()
        shared = namespaces[0] == namespaces[1]
        if marker != 'inflight' or (int(count) < 0 if shared else count != 'unchecked'):
            raise ValueError('invalid Freight TCP census')
        idle = shared and shapes == ['leaf', 'leaf'] and counts == [1, 1, 1, 1] and int(count) == 0
        return identities, idle

    baseline = parse(expected)
    actual = parse(current)
    if baseline[0] != actual[0] or not baseline[1]:
        raise ValueError('Freight role identity or baseline is unverified')
    return actual[1]


def rows_after(log, start, end=None):
    with log.open('rb') as f:
        f.seek(start)
        while end is None or f.tell() < end:
            line = f.readline()
            if not line.endswith(b'\n'):
                break
            yield json.loads(line)


def workload_socket(rows, sandbox):
    dirs = {row['fields']['fc_cwd'] for row in rows
            if row['fields'].get('message') == 'starting sandbox from snapshot config'
            and any(s.get('sandbox_id') == sandbox for s in [*row.get('spans', []), row.get('span', {})])}
    if len(dirs) != 1:
        raise ValueError(f'expected one workload socket for {sandbox}, got {len(dirs)}')
    return str(Path(dirs.pop()) / 'firecracker.socket')


def recorder_socket(rows, sandbox):
    dirs = {Path(r['fields']['dir']) for r in rows if r['fields'].get('message') == 'startup pack recording started'
            and Path(r['fields']['dir']).parent.name == sandbox}
    sockets = {str(Path(r['fields']['fc_cwd']) / 'firecracker.socket') for r in rows
               if r['fields'].get('message') == 'starting sandbox from snapshot config'
               and Path(r['fields']['vm_state_path']).parent in dirs}
    if len(sockets) > 1 or len(dirs) > 1:
        raise ValueError('ambiguous startup recorder VM')
    return next(iter(sockets), None)


def managed_layers(record):
    c = record['committed']
    refs = list(c['rootfs_layers'])
    for drive in c['attached_drives']:
        refs.extend(drive['Overlaybd']['layers'])
    for volume in c['volume_snapshots']:
        refs.extend(volume['layers'])
    layers = list(c['memory_layers'])
    for ref in refs:
        if set(ref) == {'Managed'}:
            layers.append(ref['Managed'])
        elif set(ref) != {'External'}:
            raise ValueError('unsupported stock disk layer')
    result = {}
    for layer in layers:
        key, size = layer['digest'], layer['size']
        if not re.fullmatch(r'sha256:[a-f0-9]{64}', key) or type(size) is not int or size < 0:
            raise ValueError('invalid managed layer descriptor')
        if result.setdefault(key, size) != size:
            raise ValueError('inconsistent managed layer sizes')
    return result


def differential(store, before, parent, child):
    old, layers = managed_layers(parent), managed_layers(child)
    delta = {}
    for digest, size in layers.items():
        name = digest.replace(':', '_') + '.overlaybd.commit'
        if digest in old or name in before:
            continue
        if (store/'managed-layers'/name).stat().st_size != size:
            raise ValueError('managed layer size differs from committed descriptor')
        delta[digest] = size
    artifacts = store/'snapshots'/child['id']
    metadata = {n: (artifacts/n).stat().st_size for n in ('vm_state.bin', 'firecracker-manifest.json')}
    return dict(new_managed_layers=delta, differential_layer_bytes=sum(delta.values()), snapshot_artifacts=metadata,
                differential_snapshot_bytes=sum(delta.values()) + sum(metadata.values()))


def prefetch(rows, sandbox, planned):
    # The drain itself has no sandbox ID in v0.2.5. Require an exclusive launch in the bounded log slice.
    starts = [row for row in rows if row['fields'].get('message') == 'creating sandbox']
    drained = [row for row in rows if row['fields'].get('message') == 'memory device startup prefetch drained']
    if (len(starts) != 1 or starts[0].get('span', {}).get('sandbox_id') != sandbox
            or any(r['fields'].get('message') == 'resuming sandbox' for r in rows)
            or len(drained) != 1 or drained[0]['timestamp'] < starts[0]['timestamp']):
        raise ValueError('ambiguous or absent stock local prefetch completion')
    fields = drained[0]['fields']
    if fields['requested_bytes'] != planned or not 0 <= fields['read_bytes'] <= planned:
        raise ValueError('stock prefetch plan differs from the retained manifest')
    return dict(requested_bytes=planned, read_bytes=fields['read_bytes'], native_timestamp=drained[0]['timestamp'])


@contextmanager
def provider_lock(a):
    if a.freight_live_trace not in OPTIMISTIC_MODES:
        yield
        return
    with (a.output/'freight-optimistic.lock').open('a') as guard:
        fcntl.flock(guard, fcntl.LOCK_EX | fcntl.LOCK_NB)
        yield


class Pilot:
    def __init__(self, a):
        self.a = a
        self.store = a.service/'home/snapshot-store/repository'
        self.log = a.service/'server.log'
        self.bindings = a.output/'bindings.json'
        self.events = a.output/'lifecycle.jsonl'
        self.credentials = tomllib.loads((a.service/'xdg/aenv/credentials').read_text())
        if self.credentials['url'].rstrip('/') != a.url:
            raise ValueError('service URL differs from replay URL')
        self.roles = json.loads(self.bindings.read_text())
        self.work = self.roles['workload']

    def event(self, event, **fields):
        with self.events.open('a') as f:
            f.write(json.dumps(dict(event=event, step=self.a.step, phase=self.a.phase, time_ns=now(), **fields)) + '\n')

    def api(self, method, path, body=None):
        request = urllib.request.Request(self.a.url + path, method=method,
                data=json.dumps(body).encode() if body is not None else None,
                headers={'X-API-Key': self.credentials['api_key'], 'Content-Type': 'application/json'})
        metered = getattr(self.a, 'freight_disposable_arm', None) and method != 'GET'
        if metered:
            start = now()
            self.event('freight_api_begin', method=method, path=path, begin_ns=start)
        ok = False
        try:
            with urllib.request.urlopen(request, timeout=240) as response:
                raw = response.read()
                result = json.loads(raw) if raw else {}
                ok = True
                return result
        finally:
            if metered:
                self.event('freight_api_end', method=method, path=path, begin_ns=start, ok=ok)

    def detail(self, sandbox, snapshot):
        row = self.api('GET', '/sandboxes/' + sandbox)
        if (row['sandboxID'] != sandbox or row['templateID'] != snapshot or row['state'].lower() != 'running'
                or not row.get('envdAccessToken') or row.get('lifecycle', {}).get('autoResume')):
            raise ValueError('unexpected sandbox identity, state, automatic resume or guest authorization')
        return row

    def record(self, snapshot):
        row = json.loads((self.store/'catalog/records'/f'{snapshot}.json').read_bytes())
        if row['id'] != snapshot or not row['committed'] or row.get('deleting'):
            raise ValueError('invalid committed snapshot')
        return row

    def require_absent(self, target):
        try:
            self.api('GET', target)
        except HTTPError as exc:
            if exc.code == 404:
                return
            raise
        raise ValueError('source sandbox still exists after release')

    def census(self):
        a = self.a
        return subprocess.check_output([
            a.service.parent/'cli-bundle/aenv', 'exec', a.sandbox, 'sh', '-ec', FREIGHT_CENSUS,
        ], timeout=15, env={**os.environ, 'XDG_CONFIG_HOME': str(a.service/'xdg')}).decode().splitlines()

    def consider(self, *, sentinel=None):
        a = self.a
        live_trace = getattr(a, 'freight_live_trace', None)
        policy = os.environ.get('FREIGHT_POLICY')  # five-arm set: 'resident' or 'no-deadline'; unset changes nothing
        optimistic = live_trace in OPTIMISTIC_MODES
        traced = live_trace == 'on' or optimistic
        start = now()
        sequence = FREIGHT_STEPS.index(a.step) + 1
        nominated = not live_trace and (sequence, a.step) == (2, 5)
        lookup_ns = now() - start
        action, current, reason = 'live', None, a.progress
        trace_status = 'off' if live_trace == 'off' else None
        trace = {}
        removed = None  # FREIGHT_REMOVE_CALL_DIR=1: the guest call directories deleted after this decision
        ok = False
        try:
            rows = [json.loads(line) for line in (a.output/'events.jsonl').read_text().splitlines()]
            replies = [r for r in rows if r['event'] == 'tool_reply']
            if (len(replies) != sequence or [r['sequence'] for r in replies] != list(range(1, sequence + 1))
                    or replies[-1]['step_id'] != a.step or any(r.get('native_error') or 'exit_code' not in r for r in replies)
                    or self.work.get('sandbox_id') != a.sandbox or self.work['allow_zero']):
                raise ValueError('Freight boundary is not bound to the actual reply and running VM')
            if live_trace:
                self.live_probe('first-reply')
                self.host_cut('first-reply')
            if policy == 'resident':
                # The observation work before any transition, then live: no pre-publish probe, no pause census.
                # A first reply that still runs keeps the reason of the control kit, in every mode, so reports can tell the two apart.
                reason = 'first_reply_running' if replies[-1]['exit_code'] < 0 else 'resident_policy'
                if live_trace in DIRECT_MODES and replies[-1]['exit_code'] >= 0:
                    from live_boundary import direct_boundary
                    dispatch, = [r for r in rows if r['event'] == 'tool_dispatch' and r['sequence'] == sequence]
                    trace = direct_boundary(self, bind, dispatch, replies[-1], carried=a.carried_trace)
                    trace_status = trace['status']
            elif a.progress == 'eligible' or (traced and a.progress == 'no_following_work'):
                if (a.proposed not in ('checkpoint', 'skip') or
                        a.proposed == 'skip' and (not nominated or a.freight_disposable_arm != 'release-pin-unsafe')) and a.progress == 'eligible':
                    raise ValueError('invalid Freight boundary action')
                current = self.census()
                expected = json.loads((a.output/'freight-roster.json').read_text())
                allowed = progress_allows_pause(current, expected)
                if replies[-1]['exit_code'] < 0:
                    reason = 'first_reply_running'
                elif allowed:
                    if traced:
                        from live_boundary import boundary, direct_boundary
                        dispatch, = [r for r in rows if r['event'] == 'tool_dispatch' and r['sequence'] == sequence]
                        if live_trace in DIRECT_MODES:
                            trace = direct_boundary(self, bind, dispatch, replies[-1], carried=a.carried_trace)
                        else:
                            trace = boundary(self, bind, dispatch, replies[-1], carried=a.carried_trace,
                                             optimistic=optimistic, sentinel=sentinel)
                        trace_status = trace['status']
                        if live_trace in DIRECT_MODES and os.environ.get('FREIGHT_REMOVE_CALL_DIR') == '1':
                            removed = self.remove_call_dirs(rows, sequence, trace)
                        current = self.census()
                        allowed = progress_allows_pause(current, expected)
                    if live_trace and allowed and a.progress == 'eligible':
                        self.live_probe('pre-publish')
                        if os.environ.get('FREIGHT_LIVE_PROBE'):
                            current = self.census()
                            allowed = progress_allows_pause(current, expected)
                    if live_trace and live_trace not in DIRECT_MODES and a.next_request_ns and now() >= a.next_request_ns and policy != 'no-deadline':
                        reason = 'next_request_already_due'
                    elif allowed and a.progress == 'eligible':
                        action = a.proposed
                        reason = 'retrospective_schedule' if action == 'skip' else 'stock_checkpoint'
                        if optimistic:
                            nominated = trace['candidate']
                            if not a.next_request_ns or a.step == FREIGHT_STEPS[-1]:
                                reason = 'final_oracle_stock'
                            elif a.snapshot == FREIGHT_SEED:
                                reason = 'no_own_publication'
                            elif nominated:
                                reason = 'optimistic_candidate'
                                if live_trace in EXECUTE_MODES:
                                    action = 'skip'
                    elif not allowed:
                        reason = 'workload_or_feed_progress'
                else:
                    reason = 'workload_or_feed_progress'
            elif a.proposed != 'live':
                raise ValueError('Freight progress refusal cannot release a guest')
            ok = True
            return dict(action=action)
        finally:
            self.event('freight_boundary', sequence=sequence, action=action if ok else 'stop',
                       reason=reason if ok else 'unverified_guard', proposed=a.proposed, roster=current,
                       nomination_block=a.nomination_block,
                        nominated=nominated, nomination_kind='optimistic_live' if optimistic else
                        'live_shadow' if live_trace else 'retrospective_trace_schedule',
                       lookup_ns=None if live_trace else lookup_ns,
                       lookup_scope=None if live_trace else 'python_step_membership_only',
                        trace_status=trace_status if trace_status or not traced else 'not_acquired',
                        **(dict(mode=live_trace, next_request_ns=a.next_request_ns, trace_nonce=trace.get('nonce'))
                           if optimistic else {}),
                        **(dict(call_dirs_removed=removed) if removed is not None else {}),
                       begin_ns=start, source_sandbox_id=a.sandbox, parent_snapshot_id=a.snapshot)

    def remove_call_dirs(self, rows, sequence, trace):
        """FREIGHT_REMOVE_CALL_DIR=1: after the decision, delete the guest call directories that are complete. The host copies stay.
        A directory stays as evidence when its export failed (freight_call_dir_remove_skipped). A removal that fails or raises
        is an event (freight_call_dir_remove_failed); the decision of the boundary does not change, and a later boundary tries again."""
        from live_boundary import DIRECT_CALL, guest_exec
        a = self.a

        def exported(call, nonce):
            """None: no export was attempted. False: the export was attempted and failed. True: the syscalls file reached the host.
            direct_boundary writes the decision file after the export step. No file: no boundary ran for the call (for example
            the tracer still ran at its boundary), so no export was attempted. A file without syscalls_export (the export step
            raised), or with an error in it: the export failed and the directory is the only copy of the trace."""
            path = a.output/f'freight-direct-{call}-{nonce}.json'
            if not path.exists():
                return None
            return 'bytes' in json.loads(path.read_bytes()).get('syscalls_export', {})

        # (a) The current call, only when its syscalls file reached the host. A failed export keeps the directory as evidence.
        current_dir = DIRECT_CALL.format(sequence=sequence, nonce=trace['nonce'])
        current = exported(sequence, trace['nonce'])
        targets = {sequence: current_dir} if current else {}
        if current is False:
            self.event('freight_call_dir_remove_skipped', sequence=sequence, call_dir=current_dir, reason='export_failed')
        # (b) An earlier bound call with a recorded normal completion: the first reply or the passive completion.
        # A call whose export failed keeps its directory as evidence. A call without an export attempt (no decision file,
        # because the tracer still ran at its boundary) is deleted here, as D4 says.
        life = [json.loads(line) for line in self.events.read_text().splitlines()]
        done = {r['call_dir'] for r in life if r['event'] == 'freight_call_dir_removed'}
        skipped = {r['call_dir'] for r in life if r['event'] == 'freight_call_dir_remove_skipped'}
        for r in life:
            if r['event'] != 'freight_trace_bound':
                continue
            earlier = FREIGHT_STEPS.index(r['step']) + 1
            if earlier >= sequence or not any(x['event'] in ('tool_reply', 'passive_process_completion')
                                              and x.get('sequence') == earlier and type(x.get('exit_code')) is int
                                              and x['exit_code'] >= 0 for x in rows):
                continue
            call_dir = DIRECT_CALL.format(sequence=earlier, nonce=r['nonce'])
            if exported(earlier, r['nonce']) is False:
                if call_dir not in skipped:
                    self.event('freight_call_dir_remove_skipped', sequence=earlier, call_dir=call_dir, reason='export_failed')
                continue
            targets.setdefault(earlier, call_dir)
        deleted = []
        for call, call_dir in sorted(targets.items()):
            if call_dir in done:
                continue
            try:
                status = guest_exec(self, 'rm', '-rf', call_dir).returncode
            except (subprocess.SubprocessError, OSError, ValueError) as error:
                # Arm 5 stops nowhere where arm 4 continues: the guest command failed, the replay does not.
                self.event('freight_call_dir_remove_failed', sequence=call, call_dir=call_dir, error=type(error).__name__)
                continue
            if status != 0:
                self.event('freight_call_dir_remove_failed', sequence=call, call_dir=call_dir, status=status)
                continue
            self.event('freight_call_dir_removed', sequence=call, call_dir=call_dir)
            deleted.append(call_dir)
        return deleted

    def live_probe(self, phase):
        if self.a.freight_live_trace and os.environ.get('FREIGHT_LIVE_PROBE'):
            if os.environ.get('POINT_BINDINGS'):
                from probe_adapter import measured
                measured(self, phase)
            else:
                from live_boundary import probe
                probe(self, bind, phase)

    def host_cut(self, phase, identity=None, snapshot=None):
        if getattr(self.a, 'freight_live_trace', None) and os.environ.get('POINT_BINDINGS'):
            from host_cut import edge
            edge(self, phase, identity, snapshot)

    def trace_before(self):
        if self.a.freight_live_trace in DIRECT_MODES:
            from live_boundary import direct_before
            return direct_before(self, bind)
        from live_boundary import before
        return before(self, bind)

    def trace_probe(self):
        self.live_probe('pre-tool')
        return {}

    def latest_freight_catalog(self, rows):
        """Check this arm's entire publication chain against the private catalog."""
        parent = FREIGHT_SEED
        owners = {parent: None}
        published = [r for r in rows if r['event'] == 'published']
        built = [r for r in rows if r['event'] == 'pack_built']
        for pub, pack in zip(published, built, strict=True):
            child, source = pack['snapshot_id'], pack['source_sandbox_id']
            if (child in owners or pack['parent_snapshot_id'] != parent or pub['parent_snapshot_id'] != parent
                    or pub['source_sandbox_id'] != source or pub['snapshot_id'] != child
                    or pub['phase'] != 'checkpoint' or pack['phase'] != 'checkpoint'
                    or pub['step'] != pack['step'] or pub['time_ns'] >= pack['time_ns']):
                raise ValueError('ambiguous Freight publication chain')
            owners[child], parent = source, child
        catalog = self.store/'catalog/records'
        if parent != self.a.snapshot or {p.stem for p in catalog.glob('*.json')} != owners.keys():
            raise ValueError("Freight catalog differs from this arm's latest publication chain")
        hashes = {}
        for snapshot, source in owners.items():
            record = self.record(snapshot)
            if source and (record['source']['Sandbox']['source_sandbox_id'] != source
                           or not record['committed'].get('memory_startup')):
                raise ValueError('Freight catalog child lacks its committed publication')
            hashes[snapshot] = hashlib.sha256((catalog/f'{snapshot}.json').read_bytes()).hexdigest()
        return hashes

    def optimistic_transition(self, proc, pid, ticks):
        """Check the never-reused boundary and recheck pause before native action."""
        from live_boundary import OPTIMISTIC_RULE, TOOL_RULE, LIMIT, bounded_file, unique

        a = self.a
        rows = [json.loads(line) for line in self.events.read_text().splitlines()]
        decision, = [r for r in rows if r['event'] == 'freight_boundary' and r['step'] == a.step]
        trace = json.loads(bounded_file(a.output/f'freight-trace-boundary-{a.step}.json', LIMIT),
                           object_pairs_hook=unique)
        if (decision['action'] != a.phase or decision['mode'] != a.freight_live_trace
                or not decision['trace_nonce'] or decision['trace_nonce'] != trace['nonce']
                or decision['sequence'] != trace['sequence']
                or trace['rule'] != (TOOL_RULE if a.freight_live_trace in DIRECT_MODES else OPTIMISTIC_RULE)
                or trace['observer_drained'] is not True or trace['residue_removed'] is not True
                or (decision['source_sandbox_id'], trace['sandbox_id'], self.work.get('sandbox_id')) != (a.sandbox,)*3
                or (decision['parent_snapshot_id'], trace['parent_snapshot_id']) != (a.snapshot,)*2
                or (trace['vmm_pid'], trace['vmm_ticks'], trace['generation']) != (pid, ticks, self.work['generation'])
                or self.work['allow_zero']
                or a.phase == 'skip' and (a.freight_live_trace not in EXECUTE_MODES or a.snapshot == FREIGHT_SEED
                    or decision['reason'] != 'optimistic_candidate' or trace['candidate'] is not True
                    or not decision['next_request_ns'] or a.step == FREIGHT_STEPS[-1])
                or any(r['step'] == a.step and r['event'] in (
                    'published', 'source_exit', 'freight_skip_begin', 'freight_transition_deferred',
                ) for r in rows)):
            raise ValueError('stale or ambiguous Freight transition binding')
        start = now()
        hashes = self.latest_freight_catalog(rows)
        if a.snapshot != FREIGHT_SEED:
            ready = next(r for r in reversed(rows) if r['event'] == 'restore_ready')
            if (ready['sandbox_id'], ready['snapshot_id'], ready['generation'], ready['socket'],
                    ready['pid'], ready['start_ticks']) != (
                        a.sandbox, a.snapshot, self.work['generation'], self.work['socket'], pid, ticks):
                raise ValueError('Freight source differs from the latest fresh restore')
        self.host_cut('pre-mutation', (pid, ticks))
        current = self.census()
        expected = json.loads((a.output/'freight-roster.json').read_text())
        deadline = decision['next_request_ns']
        self.detail(a.sandbox, a.snapshot)
        if process_status(proc)[1] != ticks:
            raise ValueError('Freight source process identity changed before transition')
        if not progress_allows_pause(current, expected) or a.freight_live_trace not in DIRECT_MODES and deadline and now() >= deadline:
            self.event('freight_transition_deferred', next_request_ns=deadline, roster=current, begin_ns=start)
            return None
        self.event('freight_transition_checked', begin_ns=start, next_request_ns=deadline, roster=current,
                   catalog_sha256=hashes, source_sandbox_id=a.sandbox, parent_snapshot_id=a.snapshot,
                   source_pid=pid, source_start_ticks=ticks, generation=self.work['generation'])
        return hashes

    def freight_skip_source(self):
        a = self.a
        if a.freight_disposable_arm != 'release-pin-unsafe' or a.step != 5:
            raise ValueError('skip is only available at Freight call 2 in the disposable release arm')
        rows = [json.loads(line) for line in self.events.read_text().splitlines()]
        order = (
            ('freight_boundary', 'consider', 4), ('published', 'checkpoint', 4),
            ('source_exit', 'checkpoint', 4), ('pack_built', 'checkpoint', 4),
            ('restore_created', 'restore', 5), ('restore_ready', 'restore', 5),
            ('freight_boundary', 'consider', 5),
        )
        names = {name for name, _, _ in order} | {'freight_skip_begin'}
        chain = [r for r in rows if r['event'] in names]
        if tuple((r['event'], r.get('phase'), r.get('step')) for r in chain) != order:
            raise ValueError('missing, repeated or unordered Freight publication and restore evidence')
        times = [r.get('time_ns') for r in chain]
        if any(type(t) is not int or t <= 0 for t in times) or any(x >= y for x, y in zip(times, times[1:])):
            raise ValueError('Freight publication and restore timestamps are not ordered')
        first, published, released, built, created, ready, boundary = chain
        publish_begin, restore_begin = published.get('begin_ns'), created.get('begin_ns')
        if (type(publish_begin) is not int or type(restore_begin) is not int
                or not times[0] <= publish_begin <= times[1] or not times[3] <= restore_begin <= times[4]):
            raise ValueError('Freight publication and restore operation intervals are not ordered')
        source = published.get('source_sandbox_id')
        pid, ticks = published.get('source_pid'), published.get('source_start_ticks')
        census = built.get('census', {})
        if (not source or source == a.sandbox
                or type(pid) is not int or pid <= 0 or type(ticks) is not int or ticks <= 0
                or first.get('action') != 'checkpoint' or first.get('sequence') != 1
                or any(r.get('source_sandbox_id') != source for r in (first, released, built, census))
                or any(r.get('source_pid') != pid or r.get('source_start_ticks') != ticks for r in (released, census))
                or any(r.get('parent_snapshot_id') != FREIGHT_SEED for r in (first, published, built))
                or a.snapshot == FREIGHT_SEED
                or any(r.get('snapshot_id') != a.snapshot for r in (published, released, built, created, ready))
                or built.get('source_generation') != 1 or census.get('source_generation') != 1
                or (ready.get('pid'), ready.get('start_ticks')) == (pid, ticks)
                or ready.get('generation') != 2 or self.work['generation'] != 2
                or not ready.get('socket') or ready['socket'] != self.work.get('socket')
                or any(r.get('sandbox_id') != a.sandbox for r in (created, ready, self.work))
                or self.work['allow_zero']
                or boundary.get('action') != 'skip' or boundary.get('sequence') != 2
                or boundary.get('source_sandbox_id') != a.sandbox or boundary.get('parent_snapshot_id') != a.snapshot):
            raise ValueError("skip requires the fresh call-2 VM restored from this arm's latest call-1 publication")
        catalog = self.store/'catalog/records'
        if {p.stem for p in catalog.glob('*.json')} != {FREIGHT_SEED, a.snapshot}:
            raise ValueError('unexpected publication in the Freight arm catalog')
        self.record(FREIGHT_SEED)
        if self.record(a.snapshot)['source']['Sandbox']['source_sandbox_id'] != source:
            raise ValueError('Freight publication catalog source does not match the released VM')
        return ready

    def skip(self):
        a = self.a
        optimistic = getattr(a, 'freight_live_trace', None) in EXECUTE_MODES
        ready = None if optimistic else self.freight_skip_source()
        target = '/sandboxes/' + a.sandbox
        self.detail(a.sandbox, a.snapshot)
        catalog = self.store/'catalog/records'
        record_path = catalog/f'{a.snapshot}.json'
        parent = record_path.read_bytes()
        self.record(a.snapshot)
        before = set(catalog.iterdir())
        proc, fd, pid, ticks = bind(Path(self.work['socket']))
        try:
            with os.fdopen(os.pidfd_open(pid), 'rb') as pidfd:
                if process_status(proc)[1] != ticks:
                    raise ValueError('source process changed before release')
                if ready and (ready['pid'], ready['start_ticks']) != (pid, ticks):
                    raise ValueError('source process differs from the restored workload binding')
                if optimistic:
                    hashes = self.optimistic_transition(proc, pid, ticks)
                    if hashes is None:
                        return dict(action='live')
                start = now()
                self.event('freight_skip_begin', source_sandbox_id=a.sandbox, parent_snapshot_id=a.snapshot,
                            source_pid=pid, source_start_ticks=ticks,
                            **(dict(catalog_sha256=hashes, generation=self.work['generation']) if optimistic else {}))
                self.api('DELETE', target)
                if not select.select([pidfd], [], [], 15)[0]:
                    raise ValueError('source VMM still alive after skip release')
                self.event('source_exit', snapshot_id=a.snapshot, source_sandbox_id=a.sandbox,
                           source_pid=pid, source_start_ticks=ticks)
        finally:
            os.close(fd)
        self.require_absent(target)
        if set(catalog.iterdir()) != before or record_path.read_bytes() != parent:
            raise ValueError('snapshot catalog changed during skip release')
        if optimistic:
            rows = [json.loads(line) for line in self.events.read_text().splitlines()]
            if self.latest_freight_catalog(rows) != hashes:
                raise ValueError('Freight catalog record bytes changed during skip release')
        self.work['allow_zero'] = True
        atomic(self.bindings, self.roles)
        self.event('freight_skip_complete', source_sandbox_id=a.sandbox, parent_snapshot_id=a.snapshot,
                    snapshot_id=a.snapshot, source_pid=pid, source_start_ticks=ticks, snapshot_bytes=0, begin_ns=start,
                    **(dict(catalog_sha256=hashes) if optimistic else {}))
        print(json.dumps({'suspended': True}), flush=True)
        if optimistic:
            self.host_cut('after-source-exit', (pid, ticks))
        return dict(snapshot=a.snapshot)

    def checkpoint(self):
        a = self.a
        self.detail(a.sandbox, a.snapshot)
        parent = self.record(a.snapshot)
        start_offset = self.log.stat().st_size
        before = set(os.listdir(self.store/'managed-layers'))
        source_socket = Path(self.work['socket'])
        if self.work.get('sandbox_id', a.sandbox) != a.sandbox:
            raise ValueError('binding is for another source sandbox')
        proc, fd, pid, ticks = bind(source_socket)
        try:
            pidfd = os.pidfd_open(pid)
            try:
                if process_status(proc)[1] != ticks:
                    raise ValueError('source process changed before checkpoint')
                if getattr(a, 'freight_live_trace', None) in OPTIMISTIC_MODES:
                    if self.optimistic_transition(proc, pid, ticks) is None:
                        return dict(action='live')
                self.roles['recording'] = dict(generation=self.work['generation'], socket=None, allow_zero=False)
                atomic(self.bindings, self.roles)
                census = collect(a, source_socket, self.work['generation'], pid, ticks)
                start = now()
                # The trial resume overlaps the publication API. Bind it while the API is outstanding.
                recorder = None
                with ThreadPoolExecutor(max_workers=1) as pool:
                    publish = pool.submit(self.api, 'POST', '/sandboxes/' + a.sandbox + '/snapshots', {})
                    while not recorder:
                        recorder = recorder_socket(list(rows_after(self.log, start_offset)), a.sandbox)
                        if recorder:
                            self.roles['recording']['socket'] = recorder
                            atomic(self.bindings, self.roles)
                        if publish.done():
                            break
                        wait([publish], timeout=.05)
                    snapshot = uid(publish.result()['snapshotID'])
                published = now()
                self.event('published', source_sandbox_id=a.sandbox, parent_snapshot_id=a.snapshot, snapshot_id=snapshot,
                           source_pid=pid, source_start_ticks=ticks, begin_ns=start)
                child = self.record(snapshot)
                if child['source']['Sandbox']['source_sandbox_id'] != a.sandbox:
                    raise ValueError('snapshot did not come from the bound sandbox')
                delta = differential(self.store, before, parent, child)
                paths_file = a.output/'checkpoint-cache-paths.json'
                paths = json.loads(paths_file.read_bytes()) if paths_file.exists() else []
                paths.append(str(self.store/'snapshots'/snapshot))
                paths.extend(str(self.store/'managed-layers'/(digest.replace(':', '_')+'.overlaybd.commit'))
                             for digest in delta['new_managed_layers'])
                atomic(paths_file, paths)
                self.host_cut('published', (pid, ticks), snapshot)
                target = '/sandboxes/' + a.sandbox
                self.api('DELETE', target)
                if not select.select([pidfd], [], [], 15)[0]:
                    raise ValueError('source VMM still alive after delete')
                if a.freight_disposable_arm:
                    self.require_absent(target)
            finally:
                os.close(pidfd)
        finally:
            os.close(fd)
        self.work['allow_zero'] = True
        atomic(self.bindings, self.roles)
        self.event('source_exit', snapshot_id=snapshot, source_sandbox_id=a.sandbox, source_pid=pid, source_start_ticks=ticks)
        print(json.dumps({'suspended': True}), flush=True)
        self.host_cut('after-source-exit', (pid, ticks), snapshot)
        deadline = time.monotonic() + 90
        while True:
            child = self.record(snapshot)
            desc = child['committed'].get('memory_startup')
            if desc:
                break
            if not recorder:
                recorder = recorder_socket(list(rows_after(self.log, start_offset)), a.sandbox)
                if recorder:
                    self.roles['recording']['socket'] = recorder
                    atomic(self.bindings, self.roles)
            if time.monotonic() >= deadline:
                raise TimeoutError('published snapshot has no committed startup descriptor')
            time.sleep(.05)
        logs = list(rows_after(self.log, start_offset))
        if not recorder:
            recorder = recorder_socket(logs, a.sandbox)
        self.roles['recording'].update(socket=recorder, allow_zero=bool(recorder))
        atomic(self.bindings, self.roles)
        built = [r for r in logs if r['fields'].get('message') == 'startup manifest built'
                 and r['fields'].get('snapshot_id') == snapshot]
        blob = (self.store/'snapshots'/snapshot/'memory-startup.pack').read_bytes()
        digest = hashlib.sha256(blob).hexdigest()
        if (len(built) != 1 or built[0]['fields']['manifest_bytes'] != len(blob) or len(blob) != desc['pack_size']
                or digest != desc['index_sha256'] or int.from_bytes(blob[16:24], 'little') != desc['mem_virtual_size']):
            raise ValueError('descriptor, native build log and manifest disagree')
        # Read the server's actual config, including any non-default prefetch budget.
        server = int((a.service/'server.pid').read_text())
        args = Path(f'/proc/{server}/cmdline').read_bytes().decode().split('\0')
        config = tomllib.loads(Path(args[args.index('--config') + 1]).read_text())
        prefs = config['snapshot']['memory_startup_pack']
        if not prefs['enabled'] or not prefs['consume_enabled']:
            raise ValueError('pack recording and local consumption must both be enabled')
        budget = prefs.get('max_pack_bytes', 1 << 30)
        artifact = f'pack-{snapshot}.bin'
        (a.output/artifact).write_bytes(blob)
        self.event('pack_built', source_sandbox_id=a.sandbox, parent_snapshot_id=a.snapshot,
                   snapshot_id=snapshot, manifest=artifact, descriptor=desc, budget_bytes=budget,
                   build_timestamp=built[0]['timestamp'], source_generation=self.work['generation'],
                   census=census, publish_begin_ns=start, publish_end_ns=published,
                   recorder_socket=recorder, **delta)
        return dict(snapshot=snapshot)

    def restore(self):
        a = self.a
        exits = []
        if a.freight_disposable_arm:
            self.record(a.snapshot)
            if self.work.get('sandbox_id') != a.sandbox or not self.work['allow_zero']:
                raise ValueError('restore requires the confirmed release of the current Freight VM')
            rows = [json.loads(line) for line in self.events.read_text().splitlines()]
            exits = [r for r in rows if r['event'] == 'source_exit']
            if getattr(a, 'freight_live_trace', None) and exits:
                self.host_cut('before-restore-post', (exits[-1]['source_pid'], exits[-1]['source_start_ticks']))
        if getattr(a, 'freight_live_trace', None) in OPTIMISTIC_MODES:
            release = exits[-1]
            hashes = self.latest_freight_catalog(rows)
            if (release['source_sandbox_id'], release['snapshot_id']) != (a.sandbox, a.snapshot):
                raise ValueError('Freight restore does not match the latest released publication')
            if release['phase'] == 'skip':
                complete, = [r for r in rows if r['event'] == 'freight_skip_complete' and r['step'] == release['step']]
                if (complete['catalog_sha256'] != hashes or complete['time_ns'] <= release['time_ns']
                        or any(complete[k] != release[k] for k in ('snapshot_id', 'source_sandbox_id',
                                                                  'source_pid', 'source_start_ticks'))):
                    raise ValueError('Freight restore lacks the confirmed no-publication release')
        offset = self.log.stat().st_size
        self.work.update(generation=self.work['generation'] + 1, socket=None, allow_zero=False, sandbox_id=None)
        atomic(self.bindings, self.roles)
        start = now()
        reply = self.api('POST', '/v2/sandboxes', {'templateID': a.snapshot, 'timeout': 3600, 'autoResume': {'enabled': False}})
        sandbox = uid(reply['sandboxID'])
        self.event('restore_created', snapshot_id=a.snapshot, sandbox_id=sandbox, begin_ns=start, log_start=offset)
        detail = self.detail(sandbox, a.snapshot)
        path = workload_socket(rows_after(self.log, offset), sandbox)
        _, fd, pid, ticks = bind(Path(path))
        os.close(fd)
        if a.freight_disposable_arm:
            prior_ids = {r['sandbox_id'] for r in rows if r['event'] == 'restore_ready'}
            if (not exits or exits[-1]['source_sandbox_id'] != a.sandbox or exits[-1]['snapshot_id'] != a.snapshot
                    or (exits[-1]['source_pid'], exits[-1]['source_start_ticks']) == (pid, ticks)
                    or sandbox in prior_ids or sandbox in {r['source_sandbox_id'] for r in exits}):
                raise ValueError('restore is not a fresh VM on the released Freight generation')
        self.work.update(socket=path, sandbox_id=sandbox)
        atomic(self.bindings, self.roles)
        self.event('restore_ready', snapshot_id=a.snapshot, sandbox_id=sandbox, pid=pid,
                   start_ticks=ticks, generation=self.work['generation'], socket=path)
        if getattr(a, 'freight_live_trace', None):
            from copy import copy
            probe_pilot = copy(self)
            probe_pilot.a = copy(a)
            probe_pilot.a.sandbox = sandbox
            probe_pilot.host_cut('restore-ready', (pid, ticks))
            probe_pilot.live_probe('restore-ready')
        return dict(snapshot=a.snapshot, sandbox=sandbox, token=detail['envdAccessToken'])

    def audit(self):
        if getattr(self.a, 'freight_live_trace', None) in OPTIMISTIC_MODES:
            from live_boundary import LIMIT, bounded_file, export, identity

            a = self.a
            expected = json.loads((a.output/'freight-roster.json').read_text())
            self.detail(a.sandbox, a.snapshot)
            if (self.work.get('sandbox_id') != a.sandbox or self.work['allow_zero']
                    or not progress_allows_pause(self.census(), expected)):
                raise ValueError('Freight final inspection lacks a bound and idle guest')
            final = FREIGHT_STEPS[-1]
            staged = a.output/f'freight-trace-before-{final}.json'
            # TODO: i2-lite has no outer observer to drain; the tracer exits with the tool reply.
            if (a.freight_live_trace not in DIRECT_MODES and staged.exists()
                    and not (a.output/f'freight-trace-boundary-{final}.json').exists()):
                prior = json.loads(bounded_file(staged, LIMIT))
                current = identity(self, bind)
                if any(prior[k] != v for k, v in current.items() if k != 'identity_duration_ns'):
                    raise ValueError('Freight final guest differs from its unresolved trace binding')
                row, _, elapsed = export(self, prior['nonce'])
                if (row.get('nonce') != prior['nonce'] or row.get('boot_id') != prior['boot_id']
                        or row.get('observer_drained') is not True or row.get('residue_removed') is not True):
                    raise ValueError('Freight final inspection lacks verified observer drain')
                self.event('freight_final_trace_drained', export_ns=elapsed, trace_status=row.get('status'))
            self.event('freight_oracle_ready', sandbox_id=a.sandbox, snapshot_id=a.snapshot,
                       generation=self.work['generation'])
        if not self.events.exists():
            self.event('audit_no_checkpoints', sandbox_id=self.a.sandbox)
            return {}
        events = [json.loads(line) for line in self.events.read_text().splitlines()]
        builds = {e['snapshot_id']: e for e in events if e['event'] == 'pack_built'}
        restores = [e for e in events if e['event'] == 'restore_created']
        for i, e in enumerate(restores):
            b = builds[e['snapshot_id']]
            if self.a.freight_disposable_arm:
                through = events[:events.index(e)]
                released = next(r for r in reversed(through) if r['event'] == 'source_exit')
                ready = [r for r in events if r['event'] == 'restore_ready' and r['sandbox_id'] == e['sandbox_id']]
                if (len(ready) != 1 or ready[0]['snapshot_id'] != e['snapshot_id']
                        or released['snapshot_id'] != e['snapshot_id'] or released['source_sandbox_id'] == e['sandbox_id']
                        or not b['time_ns'] < e['begin_ns'] <= ready[0]['time_ns']
                        or released['time_ns'] >= e['begin_ns']):
                    raise ValueError('Freight publication, source exit and fresh restore receipts do not join')
                self.event('freight_restore_audited', snapshot_id=e['snapshot_id'], sandbox_id=e['sandbox_id'],
                           restore_step=e['step'], restore_phase=e['phase'], publication_step=b['step'],
                           source_sandbox_id=released['source_sandbox_id'], source_exit_phase=released['phase'],
                           elapsed_ns=ready[0]['time_ns'] - e['begin_ns'])
            blob = (self.a.output/b['manifest']).read_bytes()
            obs = b['census']
            result = composition(self.a.output, blob, b['budget_bytes'], obs)
            if 'census_end_ns' in obs:
                # Native guest pause lies within the publication API call. The source runs during the census.
                result.update(census_end_to_publish_begin_ns=b['publish_begin_ns']-obs['census_end_ns'],
                              census_end_to_publish_end_ns=b['publish_end_ns']-obs['census_end_ns'])
            self.event('pack_composition', snapshot_id=e['snapshot_id'], source_step=b['step'], **result)
            planned = result['planned_payload_bytes']
            end = restores[i+1]['log_start'] if i+1 < len(restores) else None
            deadline = time.monotonic() + 30
            while True:
                logs = list(rows_after(self.log, e['log_start'], end))
                if end is not None or any(r['fields'].get('message') == 'memory device startup prefetch drained' for r in logs):
                    break
                if time.monotonic() > deadline:
                    raise TimeoutError('no stock prefetch completion for the last restore')
                time.sleep(.05)
            self.event('prefetch', snapshot_id=e['snapshot_id'], sandbox_id=e['sandbox_id'], restore_step=e['step'],
                       restore_phase=e['phase'], manifest_sha256=b['descriptor']['index_sha256'],
                       **prefetch(logs, e['sandbox_id'], planned))
        return {}

    def prefix_audit(self):
        a = self.a
        if a.freight_disposable_arm not in FREIGHT_ARMS or a.step != 6:
            raise ValueError('Freight prefix audit requires the disposable call-3 replacement')
        stock = a.freight_disposable_arm == 'stock'
        events = [json.loads(line) for line in (a.output/'events.jsonl').read_text().splitlines()]
        tool_events = ('tool_request', 'tool_dispatch', 'tool_reply')
        tools = [r for r in events if r['event'] in tool_events]
        expected = [(event, n, n+3) for n in (1, 2, 3) for event in tool_events]
        ends = [r for r in events if r['event'] in ('replay_prefix_end', 'session_end')]
        if ([(r['event'], r.get('sequence'), r.get('step_id')) for r in tools] != expected
                or len(ends) != 1 or ends[0]['event'] != 'replay_prefix_end'
                or (ends[0].get('sequence'), ends[0].get('step_id')) != (3, 6)
                or tools[-1]['monotonic_ns'] >= ends[0]['monotonic_ns']):
            raise ValueError('Freight prefix did not end after exactly three tools')
        for request, dispatch, reply in zip(tools[::3], tools[1::3], tools[2::3], strict=True):
            if (not request.get('source_call_id') or request['source_call_id'] != dispatch.get('source_call_id')
                    or request['source_call_id'] != reply.get('source_call_id') or reply.get('exit_code', -1) < 0
                    or reply.get('native_error')
                    or not request['monotonic_ns'] <= dispatch['monotonic_ns'] <= reply['monotonic_ns']):
                raise ValueError('Freight prefix is missing a bound terminal tool reply')
        rows = [json.loads(line) for line in self.events.read_text().splitlines()]
        order = (
            ('published', 'checkpoint', 4), ('source_exit', 'checkpoint', 4), ('pack_built', 'checkpoint', 4),
            ('restore_created', 'restore', 5), ('restore_ready', 'restore', 5),
        )
        if stock:
            order += (('published', 'checkpoint', 5), ('source_exit', 'checkpoint', 5), ('pack_built', 'checkpoint', 5))
        else:
            order += (('source_exit', 'skip', 5), ('freight_skip_complete', 'skip', 5))
        order += (('restore_created', 'restore', 6), ('restore_ready', 'restore', 6))
        names = {name for name, _, _ in order} | {'freight_skip_complete', 'freight_prefix_audited', 'freight_oracle_begin'}
        chain = [r for r in rows if r['event'] in names]
        if (tuple((r['event'], r.get('phase'), r.get('step')) for r in chain) != order
                or any(x['time_ns'] >= y['time_ns'] for x, y in zip(chain, chain[1:]))):
            raise ValueError('Freight prefix did not complete the native lineage for its arm')
        first, _, _, created, second, *tail = chain
        child = first['snapshot_id']
        operations = tail[:-2]
        replacement, third = tail[-2:]
        if (not child or child == FREIGHT_SEED or first['parent_snapshot_id'] != FREIGHT_SEED
                or any(r.get('snapshot_id') != child for r in chain[:5])
                or any(r.get('snapshot_id') != a.snapshot for r in tail)):
            raise ValueError('Freight prefix used a snapshot outside its publication lineage')
        if stock:
            published, exited, built = operations
            if (a.snapshot in (FREIGHT_SEED, child)
                    or any(r['parent_snapshot_id'] != child for r in (published, built))
                    or built['source_sandbox_id'] != second['sandbox_id']
                    or built['source_generation'] != 2):
                raise ValueError('stock prefix did not publish a distinct call-2 child')
            source_evidence = (published, exited, built['census'])
        else:
            exited, skipped = operations
            if (a.snapshot != child or skipped['parent_snapshot_id'] != child or skipped['snapshot_bytes'] != 0):
                raise ValueError('release-pin prefix did not retain the call-1 child without publishing')
            source_evidence = (exited, skipped)
        if (second['sandbox_id'] != created['sandbox_id'] or second['sandbox_id'] == a.sandbox
                or any(r['source_sandbox_id'] != second['sandbox_id'] or
                       (r['source_pid'], r['source_start_ticks']) != (second['pid'], second['start_ticks'])
                       for r in source_evidence)
                or (second['generation'], third['generation'], self.work['generation']) != (2, 3, 3)
                or (second['pid'], second['start_ticks']) == (third['pid'], third['start_ticks'])
                or any(r['sandbox_id'] != a.sandbox for r in (replacement, third, self.work))
                or third['socket'] != self.work['socket'] or self.work['allow_zero']
                or not tools[2]['monotonic_ns'] <= created['begin_ns'] <= second['time_ns'] <= tools[4]['monotonic_ns']
                or not tools[5]['monotonic_ns'] <= operations[0]['time_ns'] <= operations[-1]['time_ns'] <= replacement['begin_ns']
                or not tools[6]['monotonic_ns'] <= replacement['begin_ns'] <= third['time_ns'] <= tools[7]['monotonic_ns']):
            raise ValueError('Freight prefix did not restore its own child before call 3')
        catalog = self.store/'catalog/records'
        if {p.stem for p in catalog.glob('*.json')} != {FREIGHT_SEED, child, a.snapshot}:
            raise ValueError('Freight prefix catalog does not match its publication lineage')
        self.detail(a.sandbox, a.snapshot)
        self.audit()
        self.event('freight_prefix_audited', snapshot_id=a.snapshot, sandbox_id=a.sandbox,
                   arm=a.freight_disposable_arm, call1_snapshot_id=child,
                   call2_publication_id=a.snapshot if stock else None,
                   calls=3, full_session=False, artifact_oracle_run=False)
        return dict(action='prefix_audited', snapshot=a.snapshot, sandbox=a.sandbox)


if __name__ == '__main__':
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('phase', choices=('checkpoint', 'restore', 'inspection', 'audit', 'consider', 'skip', 'prefix-audit',
                                    'trace-before', 'trace-probe'))
    p.add_argument('service', type=Path)
    p.add_argument('output', type=Path)
    p.add_argument('url')
    p.add_argument('sandbox', type=uid)
    p.add_argument('snapshot', type=uid)
    p.add_argument('step', type=int)
    p.add_argument('--pack-census', action='store_true')
    p.add_argument('--kvm-slot-log', type=Path)
    p.add_argument('--freight-disposable-arm', choices=FREIGHT_ARMS)
    p.add_argument('--progress', choices=('eligible', 'tool_progress', 'no_following_work'))
    p.add_argument('--proposed', choices=('checkpoint', 'skip', 'live'))
    p.add_argument('--nomination-block', choices=('', 'carried_live_progress', 'no_call_one_publication'), default='')
    p.add_argument('--freight-live-trace', choices=('off', 'on', *OPTIMISTIC_MODES))
    p.add_argument('--trace-call-id')
    p.add_argument('--trace-tool')
    p.add_argument('--trace-argv-sha256')
    p.add_argument('--next-request-ns', type=int, default=0)
    p.add_argument('--carried-trace', action='store_true')
    a = p.parse_args()
    if a.freight_disposable_arm:
        if not ipaddress.ip_address(urlsplit(a.url).hostname).is_loopback or a.pack_census or a.kvm_slot_log:
            p.error('disposable Freight requires the private loopback service and host-only observations')
    if a.phase in ('consider', 'skip', 'prefix-audit') and not a.freight_disposable_arm:
        p.error('explicit disposable Freight arm required')
    if a.phase == 'consider' and (not a.progress or not a.proposed or a.step not in FREIGHT_STEPS):
        p.error('Freight boundary requires the frozen step and actual progress decision')
    if a.freight_live_trace and (a.freight_disposable_arm != 'stock' or a.phase == 'prefix-audit'
                                 or a.phase == 'skip' and a.freight_live_trace not in EXECUTE_MODES):
        p.error('live trace requires full disposable Freight; only optimistic-execute can skip')
    if a.phase in ('trace-before', 'trace-probe') and not a.freight_live_trace:
        p.error('live trace boundary phase requires an explicit comparison arm')
    if a.phase == 'trace-before' and (a.freight_live_trace == 'off' or a.step not in FREIGHT_STEPS
            or not re.fullmatch(r'call_[A-Za-z0-9]{1,128}', a.trace_call_id or '')
            or not re.fullmatch(r'[0-9a-f]{64}', a.trace_argv_sha256 or '')
            or a.freight_live_trace in DIRECT_MODES and not re.fullmatch(r'/[a-zA-Z0-9_./+-]+', a.trace_tool or '')):
        p.error('invalid current trace call binding')
    # Five-arm set: FREIGHT_POLICY selects the helper policy; FREIGHT_REMOVE_CALL_DIR is for the direct modes only.
    policy, remove = os.environ.get('FREIGHT_POLICY') or None, os.environ.get('FREIGHT_REMOVE_CALL_DIR') or None
    if policy not in (None, 'resident', 'no-deadline') or remove not in (None, '1'):
        p.error('invalid FREIGHT_POLICY or FREIGHT_REMOVE_CALL_DIR')
    if remove and (a.freight_live_trace not in DIRECT_MODES or policy == 'resident'):
        p.error('FREIGHT_REMOVE_CALL_DIR=1 requires a direct mode and no resident policy')
    if policy == 'resident' and a.phase not in ('trace-probe', 'trace-before', 'consider', 'audit'):
        p.error('the resident policy refuses a mutating phase')  # before Pilot(): no file, guest or provider access
    with provider_lock(a):
        pilot = Pilot(a)
        action = {'checkpoint': pilot.checkpoint, 'restore': pilot.restore, 'inspection': pilot.restore,
                  'audit': pilot.audit, 'consider': pilot.consider, 'skip': pilot.skip, 'prefix-audit': pilot.prefix_audit,
                  'trace-before': pilot.trace_before, 'trace-probe': pilot.trace_probe}
        meter = a.freight_disposable_arm and a.phase != 'consider'
        start = now()
        if meter:
            pilot.event('freight_operation_begin', source_sandbox_id=a.sandbox, snapshot_id=a.snapshot, begin_ns=start)
        ok = False
        try:
            result = action[a.phase]()
            ok = True
        finally:
            if meter:
                pilot.event('freight_operation_end', source_sandbox_id=a.sandbox, snapshot_id=a.snapshot,
                            begin_ns=start, ok=ok)
        print(json.dumps(result), flush=True)
