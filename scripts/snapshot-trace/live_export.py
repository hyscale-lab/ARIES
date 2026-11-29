"""Bounded outer-guest evidence. Raw trace files never leave the guest."""
import argparse
import errno
import fcntl
import hashlib
import json
import os
from pathlib import Path
import signal
import stat
import time

from classify import BOOT_ID, DIRECTORY_FLAGS, SHA256, SCOPE_GAPS, bounded_file, observe

LIMIT = 16 * 1024
BUDGET_S = 1


def identity(root):
    boot = Path('/proc/sys/kernel/random/boot_id').read_text().strip()
    if not BOOT_ID.fullmatch(boot):
        raise ValueError('invalid boot identity')
    return dict(boot_id=boot, pins={n: hashlib.sha256(bounded_file(root/n, 16*1024*1024)).hexdigest()
                                  for n in ('guest-trace', 'strace', 'classify.py', 'live_export.py')})


def inspect(root, nonce, exit_code, cleanup=False):
    if not SHA256.fullmatch(nonce):
        raise ValueError('invalid trace nonce')
    boot = Path('/proc/sys/kernel/random/boot_id').read_text().strip()
    receipt = dict(nonce=nonce, boot_id=boot, status='trace_unknown', observer_drained=False,
                   effects={}, gaps=[], coverage={}, residue_removed=False)
    fd = os.open(root, DIRECTORY_FLAGS)
    lock = calls = call = None
    try:
        lock = os.open('activity', os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=fd)
        if not stat.S_ISREG(os.fstat(lock).st_mode):
            raise ValueError('invalid observer activity file')
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            return receipt | dict(status='observer_active')
        # Check independently of the inherited lock for a tracer that closed it.
        executables = set()
        for name in ('guest-trace', 'strace'):
            try:
                item = os.stat(name, dir_fd=fd, follow_symlinks=False)
                executables.add((item.st_dev, item.st_ino))
            except FileNotFoundError:
                if cleanup:
                    raise
        for p in Path('/proc').iterdir():
            if not p.name.isdecimal():
                continue
            try:
                item = (p/'exe').stat()
            except FileNotFoundError:
                continue
            except PermissionError:
                # No general process visibility assumption enters a positive nomination.
                continue
            if (item.st_dev, item.st_ino) in executables:
                return receipt | dict(status='observer_active')
        receipt['observer_drained'] = True
        calls = os.open('calls', DIRECTORY_FLAGS, dir_fd=fd)
        try:
            call = os.open(nonce, DIRECTORY_FLAGS, dir_fd=calls)
        except FileNotFoundError:
            pass
        gaps, effects, coverage = observe(calls, nonce, nonce, exit_code)
        try:
            if call is None:
                raise ValueError('missing call trace')
            terminal = json.loads(bounded_file('terminal.json', 4096, call))
            observer = json.loads(bounded_file('observer.json', 4096, call))
            if (terminal['binding'] != nonce or observer['binding'] != nonce or observer['boot_id'] != boot
                    or any(type(terminal.get(k)) is not int or terminal[k] <= 0
                           for k in ('supervisor_pid', 'supervisor_ticks'))
                    or terminal['supervisor_exit'] != 0 or terminal['supervisor_signal'] != 0
                    or type(observer.get('tracer_pid')) is not int
                    or observer['tracer_pid'] != observer['verified_tracer_pid']
                    or type(observer.get('tracer_ticks')) is not int or observer['tracer_ticks'] <= 0):
                raise ValueError('unverified terminal observer')
            receipt['terminal'] = {k: terminal[k] for k in ('supervisor_pid', 'supervisor_ticks')}
            receipt['terminal'].update({k: observer[k] for k in ('tracer_pid', 'tracer_ticks')})
        except (OSError, ValueError, KeyError, TypeError):
            gaps.add('unverified-terminal-observer')
        receipt.update(status='trace_missing' if call is None else 'trace_received' if not gaps else 'trace_unknown',
                       effects=dict(effects), gaps=sorted(gaps.union(SCOPE_GAPS)), coverage=coverage)
        if cleanup:
            # The lock covers carried observers too. Do not leave their old
            # capture in a newly published checkpoint.
            nonces = os.listdir(calls)
            if len(nonces) > 15 or any(not SHA256.fullmatch(n) for n in nonces):
                raise ValueError('unexpected trace cleanup scope')
            for old in nonces:
                old_call = os.open(old, DIRECTORY_FLAGS, dir_fd=calls)
                try:
                    for name in ('diagnostics', 'syscalls', 'observer.pending', 'observer.json',
                                 'terminal.pending', 'terminal.json'):
                        try:
                            os.unlink(name, dir_fd=old_call)
                        except FileNotFoundError:
                            pass
                finally:
                    os.close(old_call)
                os.rmdir(old, dir_fd=calls)
            receipt['residue_removed'] = True
            receipt['carried_removed'] = len(nonces)-int(call is not None)
        return receipt
    except OSError as exc:
        if exc.errno not in (errno.ENOENT, errno.ELOOP, errno.ENOTDIR):
            raise
        return receipt | dict(status='observer_unverified')
    finally:
        for descriptor in (call, calls, lock, fd):
            if descriptor is not None:
                os.close(descriptor)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('root', type=Path)
    parser.add_argument('nonce', nargs='?')
    parser.add_argument('exit_code', nargs='?', type=int)
    args = parser.parse_args()
    begin = time.monotonic_ns()
    signal.setitimer(signal.ITIMER_REAL, BUDGET_S)
    receipt = (identity(args.root) if args.nonce is None
               else inspect(args.root, args.nonce, args.exit_code, cleanup=True))
    receipt['guest_elapsed_ns'] = time.monotonic_ns()-begin
    payload = json.dumps(receipt, separators=(',', ':'))
    if len(payload) >= LIMIT:
        raise ValueError('live export size limit')
    print(payload, flush=True)


if __name__ == '__main__':
    main()
