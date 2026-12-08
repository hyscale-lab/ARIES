import json
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

from checkpoint import FREIGHT_SEED, FREIGHT_STEPS, Pilot
from live_boundary import OPTIMISTIC_RULE, TOOL_RULE
from test_freight_release import IDLE_ROSTER


class DeadlinePolicyTest(unittest.TestCase):
    def test_deadline_policy(self):
        x2_cases = [
            ('elapsed at Consider', 100, 101, 101, True, False, False),
            ('elapsed at transition', 100, 99, 101, True, False, False),
            ('noncandidate', 100, 101, 101, False, False, False),
            ('progress at Consider', 100, 101, 101, True, True, False),
            ('progress at transition', 100, 99, 101, True, False, True),
            ('no next request', 0, 101, 101, True, False, False),
            ('final checkpoint', 100, 101, 101, True, False, False),
        ]
        for mode, action, cases in (
            ('direct-shadow', 'checkpoint', x2_cases),
            ('direct-execute', 'skip', x2_cases),
            ('optimistic-shadow', 'checkpoint', x2_cases[:2]),
            ('optimistic-execute', 'skip', x2_cases[:2]),
            ('on', 'checkpoint', x2_cases[:1]),
            ('off', 'checkpoint', x2_cases[:1]),
        ):
            for label, deadline, initial, final, candidate, early_busy, late_busy in cases:
                with self.subTest(mode=mode, case=label), tempfile.TemporaryDirectory() as directory:
                    self.check_case(Path(directory), mode, action, label, deadline, initial,
                                    final, candidate, early_busy, late_busy)

    def check_case(self, root, mode, action, label, deadline, initial, final, candidate, early_busy, late_busy):
        direct = mode.startswith('direct-')
        rechecks = direct or mode.startswith('optimistic-')
        steps = FREIGHT_STEPS if label == 'final checkpoint' else FREIGHT_STEPS[:2]
        a = SimpleNamespace(
            phase='checkpoint', service=root, output=root, url='http://127.0.0.1:1',
            sandbox='vm', snapshot='own-child', step=FREIGHT_STEPS[0], freight_live_trace=mode,
            proposed='checkpoint', progress='eligible', nomination_block='', carried_trace=False,
            next_request_ns=deadline,
        )
        credentials = root/'xdg/aenv/credentials'
        credentials.parent.mkdir(parents=True)
        credentials.write_text(f'url = "{a.url}"\n')
        (root/'bindings.json').write_text(json.dumps({'workload': dict(
            sandbox_id=a.sandbox, generation=2, socket='/vm.socket', allow_zero=False,
        )}))
        (root/'freight-roster.json').write_text(json.dumps(IDLE_ROSTER))
        with (root/'events.jsonl').open('w') as stream:
            for sequence, step in enumerate(steps, 1):
                for event in ('tool_dispatch', 'tool_reply'):
                    stream.write(json.dumps(dict(event=event, step_id=step, sequence=sequence, exit_code=0))+'\n')
        pilot = Pilot(a)
        records = pilot.store/'catalog/records'
        records.mkdir(parents=True)
        for snapshot in (FREIGHT_SEED, a.snapshot):
            (records/f'{snapshot}.json').write_text(json.dumps(dict(
                id=snapshot, committed={'memory_startup': True},
                source={'Sandbox': {'source_sandbox_id': 'seed-vm'}},
            )))
        for tick, event in enumerate(('published', 'pack_built'), 1):
            with patch('checkpoint.now', return_value=tick):
                pilot.event(event, snapshot_id=a.snapshot, parent_snapshot_id=FREIGHT_SEED, source_sandbox_id='seed-vm')
        a.step, a.phase = steps[-1], 'restore'
        pilot.event('restore_ready', sandbox_id=a.sandbox, snapshot_id=a.snapshot, generation=2,
                    socket='/vm.socket', pid=88, start_ticks=25)
        trace = dict(status='trace_complete', candidate=candidate, rule=TOOL_RULE if direct else OPTIMISTIC_RULE,
                     nonce='a'*64, sequence=len(steps), observer_drained=True, residue_removed=True,
                     sandbox_id=a.sandbox, parent_snapshot_id=a.snapshot, vmm_pid=88, vmm_ticks=25, generation=2)
        (root/f'freight-trace-boundary-{a.step}.json').write_text(json.dumps(trace))
        busy = [*IDLE_ROSTER[:2], 'inflight 1']

        a.phase = 'consider'
        with patch('checkpoint.now', return_value=initial), patch(
            'live_boundary.direct_boundary' if direct else 'live_boundary.boundary', return_value=trace,
        ), patch.object(pilot, 'census', side_effect=[IDLE_ROSTER, busy if early_busy else IDLE_ROSTER]), patch.dict(
            'os.environ', {'FREIGHT_LIVE_PROBE': '', 'POINT_BINDINGS': ''},
        ):
            result = pilot.consider()
        expected = 'checkpoint' if not candidate or not deadline or a.step == FREIGHT_STEPS[-1] else action
        if early_busy or (not direct and deadline and initial >= deadline):
            expected = 'live'
        self.assertEqual(result, {'action': expected}, 'Consider action')
        receipt = json.loads(pilot.events.read_text().splitlines()[-1])
        if rechecks:
            self.assertEqual(receipt['next_request_ns'], deadline)
        if early_busy:
            self.assertEqual(receipt['reason'], 'workload_or_feed_progress')
        if not rechecks or expected == 'live':
            return

        a.phase = expected
        with patch('checkpoint.now', return_value=final), patch.object(
            pilot, 'census', return_value=busy if late_busy else IDLE_ROSTER,
        ), patch.object(pilot, 'detail'), patch.object(pilot, 'host_cut'), patch(
            'checkpoint.process_status', return_value=('S', 25, 1),
        ):
            checked = pilot.optimistic_transition(Path('/unused'), 88, 25)
        accepted = not late_busy and (direct or not deadline or final < deadline)
        self.assertEqual(checked is not None, accepted, 'transition authorization')
        receipt = json.loads(pilot.events.read_text().splitlines()[-1])
        self.assertEqual(receipt['event'], 'freight_transition_checked' if accepted else 'freight_transition_deferred')
        self.assertEqual(receipt['next_request_ns'], deadline)


if __name__ == '__main__':
    unittest.main()
