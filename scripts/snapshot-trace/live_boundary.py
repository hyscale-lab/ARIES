"""Host-side adapter for the live Freight checkpoint guard."""
import hashlib
import json
from collections import Counter
from contextlib import contextmanager
from contextvars import ContextVar
import os
from pathlib import Path
import secrets
import subprocess
import time

from classify import BOOT_ID, FILE_LIMIT, SHA256, SCOPE_GAPS, bounded_file, observe, parse_trace

ROOT = '/run/aries-freight-live'
LIMIT = 16 * 1024
FILES = ('observer.json', 'terminal.json', 'diagnostics', 'syscalls')
LIMITS = (4096, 4096, FILE_LIMIT, FILE_LIMIT)
FRAME_LIMIT = LIMIT + sum(LIMITS)
HOST_TIMEOUT_S = 2
DIAGNOSTIC_EXPORT_TIMEOUT_S = 7
DIAGNOSTIC_IDENTITY = '--diagnostic-identity'
DIAGNOSTIC_COLLECTION = '--diagnostic-collection'
RULE = 'freight-live-shadow-v1'
OPTIMISTIC_RULE = 'freight-optimistic-concrete-v1'
MAPPING_RULE = 'freight-optimistic-mapping-v1'
TOOL_RULE = 'freight-optimistic-tool-v2'
MAPPING_RULES = (MAPPING_RULE, TOOL_RULE)
# I2-lite prototype constants. The operator stages strace and verify.py under DIRECT_ROOT in the
# workload rootfs, owned by the workload UID, as in F1. The Go overlay must build the same argv.
DIRECT_ROOT = '/opt/aries-freight-direct'
DIRECT_TRACER = DIRECT_ROOT + '/strace'
DIRECT_VERIFIER = DIRECT_ROOT + '/verify.py'
DIRECT_CALL = DIRECT_ROOT + '/call-{sequence}-{nonce}'
DIRECT_CONTAINER = 'zb-workload'
DIRECT_PYTHON = '/usr/bin/python3'
DIRECT_PROFILE = 'freight-direct-v1'
DIRECT_MODES = ('direct-shadow', 'direct-execute')
DIRECT_TIMEOUT_S = 120
DIRECT_SCOPE_GAPS = [*SCOPE_GAPS, 'runtime-and-launcher-outside-lineage', 'existing-or-changed-mappings-unverified']
OBSERVATION_GAPS = {
    'trace-binding-mismatch', 'invalid-observer-receipt', 'kernel-attach-unverified',
    'unexpected-collector-profile', 'observer-not-armed', 'invalid-observer-clock',
    'observer-lease-expired', 'observer-failure', 'root-attach-mismatch', 'missing-initial-exec',
    'exec-before-observer-arm', 'root-exit-before-exec', 'missing-trace', 'trace-file-limit',
    'unreadable-or-oversize-trace', 'unverified-terminal-observer', 'ambiguous-pid-lifetime', 'partial-record',
    'unsupported-trace-record', 'unavailable-syscall-result', 'unpaired-syscall', 'unfinished-syscall',
}
TOOL_OBSERVATION_GAPS = OBSERVATION_GAPS | {
    'observer-diagnostics', 'ambiguous-descendant-lineage', 'unattributed-tracee',
    'missing-descendant-exit', 'descendant-observed-after-root-exit', 'unverified-tool-start',
}
_failure_state = ContextVar('freight_trace_failure', default=None)


@contextmanager
def failure_diagnostic():
    """Provide fixed fields to an opt-in caller only if its operation fails."""
    report = {}
    state = dict(failed_check='unknown', exporter_exit=None)
    token = _failure_state.set(state)
    try:
        yield report
    except Exception:
        report.update(state)
        raise
    finally:
        _failure_state.reset(token)


def _check(label):
    state = _failure_state.get()
    if state is not None:
        state['failed_check'] = label
    return state


def unique(pairs):
    result = {}
    for k, v in pairs:
        if k in result:
            raise ValueError('duplicate live trace field')
        result[k] = v
    return result


def decode(raw):
    header, separator, payload = raw.partition(b'\n')
    if not separator or len(header) >= LIMIT or len(raw) > FRAME_LIMIT:
        raise ValueError('invalid live trace envelope length')
    value = json.loads(header, object_pairs_hook=unique)
    if not isinstance(value, dict):
        raise ValueError('live trace envelope must be a record')
    sizes = value.get('sizes', [])
    if (not isinstance(sizes, list) or len(sizes) not in (0, len(FILES))
            or any(type(n) is not int or not -1 <= n <= maximum for n, maximum in zip(sizes, LIMITS))
            or sum(max(0, n) for n in sizes) != len(payload)):
        raise ValueError('invalid live trace evidence frame')
    files, start = {}, 0
    for name, length in zip(FILES, sizes):
        if length >= 0:
            files[name] = payload[start:start+length]
            start += length
    return value, files


def assess(binding, row, *, scoped=False, carried=False, optimistic=False, rule=OPTIMISTIC_RULE):
    result = dict(status='trace_unknown', effect_status='unknown', effects={}, gaps=[],
                  candidate=False, reuse_authorized=False)
    if any(row.get(key) != binding[key] for key in (
            'nonce', 'boot_id', 'sandbox_id', 'parent_snapshot_id', 'generation', 'vmm_pid', 'vmm_ticks',
    ) if key in binding):
        return result | dict(gaps=['current-trace-identity-mismatch'])
    status, effects, gaps = row.get('status'), row.get('effects'), row.get('gaps')
    if (status not in ('trace_received', 'trace_missing', 'trace_unknown')
            or not isinstance(effects, dict) or not isinstance(gaps, list)
            or not all(isinstance(k, str) and len(k) < 80 and k.replace('-', '').isalpha()
                       and type(v) is int and v > 0 for k, v in effects.items())
            or not all(isinstance(k, str) and len(k) < 80 and k.replace('-', '').isalpha() for k in gaps)):
        return result | dict(gaps=['invalid-current-trace-envelope'])
    if not scoped:
        gaps = [*gaps, 'independent-effect-scope-unverified']
    if carried:
        gaps = [*gaps, 'carried-live-effects']
    if optimistic:
        concrete = row.get('concrete_effects')
        possible_writes = row.get('possible_writes') if rule in MAPPING_RULES else {}
        observation_gaps = TOOL_OBSERVATION_GAPS if rule == TOOL_RULE else OBSERVATION_GAPS
        # The tool rule qualifies only when the direct verifier receipt cleared unverified-tool-start.
        # The outer collector always keeps that gap, so it still refuses.
        qualified = (rule in (OPTIMISTIC_RULE, MAPPING_RULE, TOOL_RULE)
                     and status != 'trace_missing' and row.get('observer_drained') is True
                     and row.get('residue_removed') is True and bool(row.get('terminal'))
                     and row.get('coverage', {}).get('exit_comparison') == 'match'
                     and isinstance(concrete, dict) and isinstance(possible_writes, dict)
                     and not observation_gaps.intersection(gaps))
        reason = ('unqualified_observation' if not qualified else 'concrete_effect' if concrete else
                   'possible_write' if possible_writes else
                  'carried_live_effects' if carried else 'no_concrete_effect_observed')
        return result | dict(status=status, effect_status='possible_effect' if effects else 'unknown',
                               effects=effects, gaps=gaps, concrete_effects=concrete or {},
                               **({'effect_scope': 'unverified-capture'} if rule == TOOL_RULE else {}),
                               **({'possible_writes': possible_writes or {}} if rule in MAPPING_RULES else {}),
                             candidate=reason == 'no_concrete_effect_observed', candidate_reason=reason)
    return result | dict(status=status, effect_status='possible_effect' if effects else 'unknown',
                         effects=effects, gaps=gaps,
                         candidate=status == 'trace_received' and not effects and not gaps)


def export(pilot, *args):
    a = pilot.a
    begin = time.monotonic_ns()
    cmd = [a.service.parent/'cli-bundle/aenv', 'exec', a.sandbox,
           f'{ROOT}/live-export', ROOT, *map(str, args)]
    env = {**os.environ, 'XDG_CONFIG_HOME': str(a.service/'xdg')}
    extended = args == (DIAGNOSTIC_IDENTITY,) or (len(args) == 2 and args[1] == DIAGNOSTIC_COLLECTION)
    # Native client stdout is a private pipe. Do not forward its stderr.
    diagnostic = _check('exporter-spawn')
    if diagnostic is not None:
        diagnostic['exporter_exit'] = None
    with subprocess.Popen(cmd, env=env, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL) as child:
        _check('exporter-read')
        import selectors
        with selectors.DefaultSelector() as ready:
            ready.register(child.stdout, selectors.EVENT_READ)
            raw = bytearray()
            deadline = time.monotonic() + (DIAGNOSTIC_EXPORT_TIMEOUT_S if extended else HOST_TIMEOUT_S)
            try:
                while (remaining := deadline-time.monotonic()) > 0 and ready.select(remaining):
                    chunk = os.read(child.stdout.fileno(), min(65536, FRAME_LIMIT+1-len(raw)))
                    if not chunk:
                        _check('exporter-eof-wait')
                        status = child.wait(timeout=max(0, deadline-time.monotonic()))
                        if diagnostic is not None and type(status) is int:
                            diagnostic['exporter_exit'] = status
                        if status != 0:
                            raise ValueError('outer live exporter failed')
                        if extended and time.monotonic() >= deadline:
                            raise ValueError('outer live exporter timeout: guest closure unknown')
                        _check('exporter-frame')
                        row, files = decode(bytes(raw))
                        return row, files, time.monotonic_ns()-begin
                    raw.extend(chunk)
                    if len(raw) > FRAME_LIMIT or (b'\n' not in raw[:LIMIT] and len(raw) >= LIMIT):
                        _check('exporter-frame')
                        raise ValueError('outer live exporter output exceeds the limit')
                raise ValueError('outer live exporter timeout: guest closure unknown')
            finally:
                if child.poll() is None:
                    child.kill()


def identity(pilot, bind, *, diagnostic_identity=False):
    a = pilot.a
    _check('provider-detail')
    pilot.detail(a.sandbox, a.snapshot)
    _check('snapshot-catalog')
    pilot.record(a.snapshot)
    _check('workload-binding')
    if pilot.work.get('sandbox_id') != a.sandbox or pilot.work['allow_zero']:
        raise ValueError('trace requires the running bound sandbox')
    _check('vmm-bind')
    _, fd, pid, ticks = bind(Path(pilot.work['socket']))
    os.close(fd)
    args = (DIAGNOSTIC_IDENTITY,) if diagnostic_identity else ()
    row, files, cost = export(pilot, *args)
    _check('pins-file')
    pins = json.loads(bounded_file(a.output/'freight-live-pins.json', 4096), object_pairs_hook=unique)
    _check('pins-boot')
    if (files or set(pins) != {'guest-trace', 'strace', 'live-export'}
            or not all(isinstance(v, str) and SHA256.fullmatch(v) for v in pins.values())
            or row.get('pins') != pins or not BOOT_ID.fullmatch(row.get('boot_id', ''))):
        raise ValueError('live observer binary or boot identity mismatch')
    _check('workload-binding')
    return dict(sandbox_id=a.sandbox, parent_snapshot_id=a.snapshot, boot_id=row['boot_id'],
                generation=pilot.work['generation'], vmm_pid=pid, vmm_ticks=ticks,
                identity_duration_ns=cost)


def write_receipt(path, row):
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
    with os.fdopen(fd, 'w') as out:
        json.dump(row, out)
        out.write('\n')


def probe(pilot, bind, phase):
    """Call the operator's synchronous observer. No result reaches the rule."""
    a = pilot.a
    observer = Path(os.environ['FREIGHT_LIVE_PROBE'])
    if not observer.is_absolute():
        raise ValueError('memory observer path must be absolute')
    pilot.detail(a.sandbox, a.snapshot)
    if pilot.work.get('sandbox_id') != a.sandbox or pilot.work['allow_zero']:
        raise ValueError('memory observer requires the known-live VM')
    from host_sample import process_status
    proc, fd, pid, ticks = bind(Path(pilot.work['socket']))
    nonce = secrets.token_hex(32)
    begin = time.monotonic_ns()
    ok = False
    try:
        # The operator callback retains its own samples. Exit 0 is only valid
        # after the native probe has returned and collector exit is verified.
        ack = a.output/f'freight-probe-{nonce}.ack'
        completed = subprocess.run([observer, phase, str(a.step), a.sandbox, a.snapshot,
                                    str(pilot.work['generation']), str(pid), str(ticks), nonce, ack],
                                    timeout=HOST_TIMEOUT_S, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        if (completed.returncode != 0 or bounded_file(ack, 128) != (nonce+'\n').encode()
                or process_status(proc)[1] != ticks):
            raise ValueError('memory observer completion or VM identity unverified')
        pilot.detail(a.sandbox, a.snapshot)
        ok = True
    except (OSError, subprocess.SubprocessError):
        raise ValueError('memory observer completion unknown') from None
    finally:
        os.close(fd)
        pilot.event('freight_known_live_probe', probe_phase=phase, nonce=nonce, begin_ns=begin,
                    sandbox_id=a.sandbox, snapshot_id=a.snapshot, generation=pilot.work['generation'],
                    vmm_pid=pid, vmm_ticks=ticks, completion_confirmed=ok)


def before(pilot, bind, *, diagnostic_identity=False, rule=OPTIMISTIC_RULE):
    a = pilot.a
    row = identity(pilot, bind, diagnostic_identity=diagnostic_identity)
    _check('unknown')
    row.update(nonce=secrets.token_hex(32), call_id=a.trace_call_id, argv_sha256=a.trace_argv_sha256,
               host_ns=time.monotonic_ns())
    if rule in MAPPING_RULES:
        row['rule'] = rule
    _check('trace-receipt-write')
    write_receipt(a.output/f'freight-trace-before-{a.step}.json', row)
    _check('trace-event-append')
    pilot.event('freight_trace_bound', **row)
    return dict(nonce=row['nonce'])


def classify_frame(row, files, exit_code, *, optimistic=False, sentinel=None, rule=OPTIMISTIC_RULE):
    def read_file(name, maximum):
        if name not in files:
            raise FileNotFoundError
        data = files[name]
        if len(data) > maximum:
            raise ValueError('oversize evidence')
        return data

    nonce = row['nonce']
    concrete = Counter() if optimistic else None
    possible_writes = Counter() if optimistic and rule in MAPPING_RULES else None
    gaps, effects, coverage = observe(None, None, nonce, exit_code, read_file=read_file,
                                      concrete=concrete, sentinel=sentinel, possible_writes=possible_writes,
                                      tool_only=optimistic and rule == TOOL_RULE)
    if row.get('evidence_limited') is True:
        gaps.add('trace-file-limit')
    if row['status'] == 'trace_missing' and not files:
        status = 'trace_missing'
    elif row['status'] == 'trace_exported':
        status = 'trace_unknown'
    else:
        raise ValueError('invalid drain report')
    try:
        terminal = json.loads(read_file('terminal.json', 4096), object_pairs_hook=unique)
        observer = json.loads(read_file('observer.json', 4096), object_pairs_hook=unique)
        if (terminal['binding'] != nonce or observer['binding'] != nonce or observer['boot_id'] != row['boot_id']
                or any(type(terminal.get(k)) is not int or terminal[k] <= 0
                       for k in ('supervisor_pid', 'supervisor_ticks'))
                or (rule == TOOL_RULE and any(type(terminal.get(k)) is not int
                                              for k in ('supervisor_exit', 'supervisor_signal')))
                or terminal['supervisor_exit'] != 0 or terminal['supervisor_signal'] != 0
                or type(observer.get('tracer_pid')) is not int
                or observer['tracer_pid'] <= 0
                or observer['tracer_pid'] != observer['verified_tracer_pid']
                or type(observer.get('tracer_ticks')) is not int or observer['tracer_ticks'] <= 0):
            raise ValueError('unverified terminal observer')
        row['terminal'] = {k: terminal[k] for k in ('supervisor_pid', 'supervisor_ticks')}
        row['terminal'].update({k: observer[k] for k in ('tracer_pid', 'tracer_ticks')})
    except (OSError, ValueError, KeyError, TypeError):
        gaps.add('unverified-terminal-observer')
    scope_gaps = SCOPE_GAPS
    if optimistic and rule == TOOL_RULE:
        scope_gaps = [*SCOPE_GAPS, 'runtime-and-launcher-outside-lineage',
                      'existing-or-changed-mappings-unverified']
    row.update(status='trace_received' if not gaps else status,
               effects=dict(effects), gaps=sorted(gaps.union(scope_gaps)), coverage=coverage)
    if optimistic:
        row['concrete_effects'] = dict(concrete)
    if possible_writes is not None:
        row['possible_writes'] = dict(possible_writes)


def boundary(pilot, bind, dispatch, reply, *, carried=False, optimistic=False, sentinel=None,
             diagnostic_exports=False, rule=OPTIMISTIC_RULE):
    a = pilot.a
    path = a.output/f'freight-trace-before-{a.step}.json'
    _check('trace-receipt-read')
    prior = json.loads(bounded_file(path, LIMIT), object_pairs_hook=unique)
    _check('trace-binding')
    if (not prior.get('call_id') or prior['call_id'] != dispatch.get('source_call_id')
            or prior['call_id'] != reply.get('source_call_id')
            or not prior['host_ns'] <= dispatch['monotonic_ns'] <= reply['monotonic_ns']
            or dispatch['sequence'] != reply['sequence'] or dispatch['step_id'] != a.step):
        raise ValueError('trace binding differs from current tool receipts')
    if optimistic and (not SHA256.fullmatch(prior['nonce']) or not SHA256.fullmatch(prior['argv_sha256'])
                       or reply['step_id'] != a.step):
        raise ValueError('trace binding lacks the current command identity')
    if (rule in MAPPING_RULES or 'rule' in prior) and (not optimistic or prior.get('rule') != rule):
        raise ValueError('trace binding differs from the current rule pin')
    # The activity lock covers the current and all earlier observer processes.
    diagnostic = _failure_state.get() if diagnostic_exports else None
    if diagnostic is not None:
        diagnostic['export_phase'] = 'nonce-collection'
    flags = (DIAGNOSTIC_COLLECTION,) if diagnostic_exports else ()
    row, files, cost = export(pilot, prior['nonce'], *flags)
    _check('trace-binding')
    if (row.get('nonce') != prior['nonce'] or row.get('boot_id') != prior['boot_id']
            or row.get('observer_drained') is not True or row.get('residue_removed') is not True):
        status = row.get('status')
        if status not in ('observer_active', 'observer_unverified'):
            status = 'identity_or_cleanup_unverified'
        _check('trace-event-append')
        pilot.event('freight_trace_refused', trace_status=status, sequence=reply['sequence'],
                     sandbox_id=a.sandbox, export_ns=cost)
        _check('trace-binding')
        raise ValueError('live observer did not establish current drain and cleanup')
    if diagnostic is not None:
        diagnostic.update(export_phase='post-capture-identity', exporter_exit=None)
    current = identity(pilot, bind, diagnostic_identity=diagnostic_exports)
    _check('trace-binding')
    if any(value != current[key] for key, value in prior.items() if key in current and key != 'identity_duration_ns'):
        raise ValueError('live VM changed during trace collection')
    if diagnostic is not None:
        diagnostic.pop('export_phase')
    # Accept these fields only from the host parser, not the export header.
    _check('unknown')
    row.pop('terminal', None)
    begin = time.monotonic_ns()
    classify_frame(row, files, reply['exit_code'], optimistic=optimistic, sentinel=sentinel, rule=rule)
    if optimistic and row['status'] != 'trace_missing' and 'terminal' not in row:
        raise ValueError('exported trace observer exit is unverified')
    row.update({k: current[k] for k in ('sandbox_id', 'parent_snapshot_id', 'generation', 'vmm_pid', 'vmm_ticks')})
    result = assess(prior, row, carried=carried, optimistic=optimistic, rule=rule)
    classification_ns = time.monotonic_ns()-begin
    result.update(rule=rule if optimistic else RULE, sequence=reply['sequence'], call_id=prior['call_id'],
                  argv_sha256=prior['argv_sha256'], nonce=prior['nonce'],
                  dispatch_ns=dispatch['monotonic_ns'], first_reply_ns=reply['monotonic_ns'],
                  observer_drained=True, residue_removed=True, export_ns=cost,
                  classification_ns=classification_ns, **current)
    coverage = row.get('coverage')
    if sentinel is not None:
        result['sentinel_mutation'] = coverage.get('sentinel_mutation') is True
    if isinstance(coverage, dict):
        result['coverage'] = {k: coverage[k] for k in (
            'trace_bytes', 'diagnostic_bytes', 'descendants', 'root_exec_to_exit_us', 'tracee_reports_after_root_exit',
        ) if type(coverage.get(k)) is int and coverage[k] >= 0}
        comparison = coverage.get('exit_comparison')
        if comparison in ('match', 'mismatch', 'unknown'):
            result['coverage']['exit_comparison'] = comparison
        if 'unavailable_syscall_result' in coverage:
            result['coverage']['unavailable_syscall_result'] = coverage['unavailable_syscall_result']
        counters = coverage.get('observer')
        if isinstance(counters, dict):
            result['coverage']['observer'] = {k: counters[k] for k in (
                'cpu_us', 'max_rss_kib', 'supervisor_cpu_us', 'supervisor_max_rss_kib', 'begin_ms', 'armed_ms', 'end_ms',
            ) if type(counters.get(k)) is int and counters[k] >= 0}
    terminal = row.get('terminal')
    terminal_fields = ('supervisor_pid', 'supervisor_ticks', 'tracer_pid', 'tracer_ticks')
    if isinstance(terminal, dict) and all(type(terminal.get(k)) is int and terminal[k] > 0 for k in terminal_fields):
        result['terminal'] = {k: terminal[k] for k in terminal_fields}
    for k in ('guest_elapsed_ns', 'carried_removed'):
        if type(row.get(k)) is int and row[k] >= 0:
            result[k] = row[k]
    _check('trace-receipt-write')
    write_receipt(a.output/f'freight-trace-boundary-{a.step}.json', result)
    _check('trace-event-append')
    pilot.event('freight_trace_decision', **result)
    return result


def guest_exec(pilot, *argv):
    """Run one command in the workload container through the stock CLI. Output is raw bytes."""
    # TODO: i2-lite reads the whole output before the bound check; strace caps each file at FILE_LIMIT.
    a = pilot.a
    cmd = [a.service.parent/'cli-bundle/aenv', 'exec', a.sandbox, 'runc', 'exec', DIRECT_CONTAINER, *map(str, argv)]
    done = subprocess.run(cmd, env={**os.environ, 'XDG_CONFIG_HOME': str(a.service/'xdg')},
                          stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=DIRECT_TIMEOUT_S)
    if len(done.stdout) > FILE_LIMIT or len(done.stderr) > LIMIT:
        raise ValueError('direct guest command output exceeds its limit')
    return done


def direct_identity(pilot, bind):
    """Bind the running VM and read its kernel boot ID. The outer observer is not used."""
    a = pilot.a
    pilot.detail(a.sandbox, a.snapshot)
    pilot.record(a.snapshot)
    if pilot.work.get('sandbox_id') != a.sandbox or pilot.work['allow_zero']:
        raise ValueError('direct trace requires the running bound sandbox')
    _, fd, pid, ticks = bind(Path(pilot.work['socket']))
    os.close(fd)
    boot = guest_exec(pilot, 'cat', '/proc/sys/kernel/random/boot_id')
    boot_id = boot.stdout.decode('ascii', 'replace').strip()
    if boot.returncode != 0 or not BOOT_ID.fullmatch(boot_id):
        raise ValueError('direct trace lacks the guest boot identity')
    return dict(sandbox_id=a.sandbox, parent_snapshot_id=a.snapshot, boot_id=boot_id,
                generation=pilot.work['generation'], vmm_pid=pid, vmm_ticks=ticks)


def direct_before(pilot, bind):
    """Bind a fresh nonce to this call before the direct tracer starts inside runc exec."""
    a = pilot.a
    row = direct_identity(pilot, bind) | dict(
        nonce=secrets.token_hex(32), call_id=a.trace_call_id, argv_sha256=a.trace_argv_sha256, tool=a.trace_tool,
        host_ns=time.monotonic_ns(), rule=TOOL_RULE, profile=DIRECT_PROFILE)
    write_receipt(a.output/f'freight-trace-before-{a.step}.json', row)
    pilot.event('freight_trace_bound', **row)
    return dict(nonce=row['nonce'], generation=row['generation'])


def direct_boundary(pilot, bind, dispatch, reply, *, carried=False):
    """Accept the tool start only through the in-guest verifier receipt, then apply the tool-only rule."""
    a = pilot.a
    prior = json.loads(bounded_file(a.output/f'freight-trace-before-{a.step}.json', LIMIT), object_pairs_hook=unique)
    if (prior.get('profile') != DIRECT_PROFILE or prior.get('rule') != TOOL_RULE
            or not SHA256.fullmatch(prior.get('nonce', '')) or not prior.get('call_id') or not prior.get('tool')
            or prior['call_id'] != dispatch.get('source_call_id') or prior['call_id'] != reply.get('source_call_id')
            or not prior['host_ns'] <= dispatch['monotonic_ns'] <= reply['monotonic_ns']
            or dispatch['sequence'] != reply['sequence'] or dispatch['step_id'] != a.step or reply['step_id'] != a.step):
        raise ValueError('direct trace binding differs from the current tool receipts')
    current = direct_identity(pilot, bind)
    if any(value != current[key] for key, value in prior.items() if key in current):
        raise ValueError('live VM changed during the direct trace')
    sequence, exit_code, nonce = reply['sequence'], reply.get('exit_code'), prior['nonce']
    call_dir = DIRECT_CALL.format(sequence=sequence, nonce=nonce)
    begin = time.monotonic_ns()
    concrete, possible, coverage = Counter(), Counter(), {}
    # The tracer is the root of runc exec. A normal reply proves that it exited, whatever the verifier says.
    # A verifier refusal makes the call unqualified evidence; it must not stop the stock transition.
    # TODO: i2-lite keeps the call directory in the guest as evidence; residue_removed names the tracer process only.
    # TODO: i2-lite reports a cancellation or timeout only through the replay's own tool error path.
    tracer_gone = type(exit_code) is int and exit_code >= 0
    row = dict(nonce=nonce, sequence=sequence, call_id=prior['call_id'], argv_sha256=prior['argv_sha256'],
               profile=DIRECT_PROFILE, rule=TOOL_RULE, call_dir=call_dir, exit_code=exit_code,
               status='trace_unknown', effects={}, gaps=['unverified-tool-start'], concrete_effects={},
               possible_writes={}, observer_drained=tracer_gone, residue_removed=tracer_gone, terminal=None,
               evidence_retained_in_guest=True, **current)
    if tracer_gone:
        try:
            # Export before the verifier runs. A refusal keeps the raw rows in the run directory, marked unqualified.
            exported = guest_exec(pilot, 'cat', call_dir + '/syscalls')
            if exported.returncode != 0 or len(exported.stdout) > FILE_LIMIT:
                row['syscalls_export'] = {'error': 'export failed or exceeds the limit'}
                raise ValueError('syscall export failed or exceeds its limit')
            (a.output/f'freight-direct-{sequence}-{nonce}.syscalls').write_bytes(exported.stdout)
            row['syscalls_export'] = {'bytes': len(exported.stdout), 'verifier_bound': False,
                                      'sha256': hashlib.sha256(exported.stdout).hexdigest()}
            verified = guest_exec(pilot, DIRECT_PYTHON, '-B', DIRECT_VERIFIER, call_dir, nonce, sequence,
                                  current['generation'], current['boot_id'], prior['tool'], exit_code)
            row.update(verifier_exit=verified.returncode, verifier_error=verified.stderr[:LIMIT].decode('ascii', 'replace'))
            if verified.returncode == 0:
                # The receipt must name this call directory, nonce and sequence; verify.py checks that in-guest.
                receipt = json.loads(verified.stdout[:LIMIT + 1], object_pairs_hook=unique)
                if (receipt.get('drained') is True and type(receipt.get('root')) is list
                        and receipt['files']['syscalls'] == {k: row['syscalls_export'][k] for k in ('bytes', 'sha256')}):
                    row['syscalls_export']['verifier_bound'] = True
                    gaps, effects, coverage = parse_trace(exported.stdout.decode('ascii', 'replace'), receipt['root'][0],
                                                          exit_code, concrete=concrete, possible_writes=possible,
                                                          tool_only=True, tool_start_verified=True)
                    row.update(status='trace_received', effects=dict(effects), gaps=sorted(gaps.union(DIRECT_SCOPE_GAPS)),
                               concrete_effects=dict(concrete), possible_writes=dict(possible),
                               terminal={'tracer': receipt['tracer'], 'root': receipt['root']},
                               coverage=coverage, verifier=receipt)
                else:
                    row['verifier_error'] = 'receipt is not drained or differs from the exported syscalls file'
        except (OSError, ValueError, KeyError, TypeError, IndexError, subprocess.SubprocessError) as error:
            # A failed, unreadable or late verifier or export leaves the call unqualified. The replay continues.
            row['verifier_error'] = f'{type(error).__name__}: verifier receipt or export unusable'
    result = assess(prior, row, carried=carried, optimistic=True, rule=TOOL_RULE)
    result.update(rule=TOOL_RULE, profile=DIRECT_PROFILE, sequence=sequence, call_id=prior['call_id'],
                  argv_sha256=prior['argv_sha256'], nonce=nonce, call_dir=call_dir, exit_code=exit_code,
                  dispatch_ns=dispatch['monotonic_ns'], first_reply_ns=reply['monotonic_ns'],
                  observer_drained=row['observer_drained'], residue_removed=row['residue_removed'],
                  classification_ns=time.monotonic_ns()-begin, coverage=coverage,
                  verifier_exit=row.get('verifier_exit'), **current)
    write_receipt(a.output/f'freight-trace-boundary-{a.step}.json', result)
    row['candidate'] = result['candidate']
    (a.output/f'freight-direct-{sequence}-{nonce}.json').write_bytes(json.dumps(row).encode()+b'\n')
    pilot.event('freight_trace_decision', **result)
    return result
