"""Synthetic off-mode policy check for Pilot.consider (freight_live_trace='off').

Usage: PYTHONPATH=<kit>/scripts/zb-trace/stock python3 -B X2-untraced-control-off-policy-check.py

(a) before next_request_ns: the proposed checkpoint, reason stock_checkpoint, no live_boundary.boundary call
(b) at and after next_request_ns: action live, reason next_request_already_due, no live_boundary.boundary call
Both: the first-reply and pre-publish probes and the first-reply host cut run.
"""
import json
import os
import sys
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

import checkpoint
import live_boundary
from checkpoint import FREIGHT_SEED, FREIGHT_STEPS, Pilot
from test_freight_release import IDLE_ROSTER


class OffPolicyTest(unittest.TestCase):
    def check(self, root, now_value, deadline, probes):
        a = SimpleNamespace(
            phase='checkpoint', service=root, output=root, url='http://127.0.0.1:1',
            sandbox='vm', snapshot='own-child', step=FREIGHT_STEPS[0], freight_live_trace='off',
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
            for event in ('tool_dispatch', 'tool_reply'):
                stream.write(json.dumps(dict(event=event, step_id=a.step, sequence=1, exit_code=0))+'\n')
        pilot = Pilot(a)
        env = {'FREIGHT_LIVE_PROBE': '/kit/callback.py' if probes else '', 'POINT_BINDINGS': '/prep/role-bindings' if probes else ''}
        with patch('checkpoint.now', return_value=now_value), patch(
            'live_boundary.boundary', side_effect=AssertionError('boundary must not run'),
        ) as boundary, patch(
            'live_boundary.direct_boundary', side_effect=AssertionError('direct_boundary must not run'),
        ), patch.object(pilot, 'census', return_value=IDLE_ROSTER), patch.object(
            pilot, 'live_probe', wraps=pilot.live_probe,
        ) as probe, patch.object(pilot, 'host_cut', wraps=pilot.host_cut) as cut, patch(
            'probe_adapter.measured',
        ) as measured, patch('host_cut.edge') as edge, patch.dict('os.environ', env):
            result = pilot.consider()
        self.assertEqual(result, {'action': 'checkpoint' if now_value < deadline else 'live'})
        receipt = json.loads(pilot.events.read_text().splitlines()[-1])
        self.assertEqual(receipt['event'], 'freight_boundary')
        self.assertEqual(receipt['action'], result['action'])
        self.assertEqual(receipt['reason'], 'stock_checkpoint' if now_value < deadline else 'next_request_already_due')
        self.assertEqual(receipt['trace_status'], 'off')
        self.assertNotIn('trace_nonce', receipt)
        boundary.assert_not_called()
        self.assertEqual([c.args[0] for c in probe.call_args_list], ['first-reply', 'pre-publish'])
        self.assertEqual([c.args[0] for c in cut.call_args_list], ['first-reply'])
        if probes:
            self.assertEqual([c.args[1] for c in measured.call_args_list], ['first-reply', 'pre-publish'])
            self.assertEqual([c.args[1] for c in edge.call_args_list], ['first-reply'])
        else:
            measured.assert_not_called()
            edge.assert_not_called()

    def test_off_policy(self):
        for label, now_value, deadline in (('before deadline', 100, 101), ('at deadline', 101, 101),
                                           ('after deadline', 102, 101)):
            for probes in (False, True):
                with self.subTest(case=label, probes=probes), tempfile.TemporaryDirectory() as directory:
                    self.check(Path(directory), now_value, deadline, probes)


if __name__ == '__main__':
    assert Path(checkpoint.__file__).resolve() == Path(os.environ['PYTHONPATH']).resolve()/'checkpoint.py', checkpoint.__file__
    assert Path(live_boundary.__file__).resolve().parent == Path(checkpoint.__file__).resolve().parent
    unittest.main()
