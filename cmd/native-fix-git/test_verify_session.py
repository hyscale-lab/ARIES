"""Counter controls only. Native qualification uses the real frozen ledger and grader."""
import copy
import hashlib
import json
import pathlib
import runpy
import tempfile
import unittest
from unittest.mock import patch

module = runpy.run_path(str(pathlib.Path(__file__).with_name("verify-session.py")))
verify, base, wait = (module[k] for k in ("verify", "BASE", "WAIT"))


class SessionCounter(unittest.TestCase):
    def test_complete_session_and_refusals(self):
        members = [[3, 4], [5], [6], [7, 8, 9], [10, 11, 12, 13], [14], [15], [16], [17]]
        groups = [dict(group=i, source_sequences=seq, tool_id_sha256=hashlib.sha256(bytes([i])).hexdigest(),
                       progress="unknown", outstanding_background_handles="unproven")
                  for i, seq in enumerate(members, 1)]
        ledger = json.dumps(dict(groups=groups, ungrouped=[1, 2])).encode()
        pin = hashlib.sha256(ledger).hexdigest()
        for case in ("valid", "duplicate", "members", "wrong-latest", "sandbox", "transition",
                     "missing-wait", "wire", "skipped", "wrong-test", "wrong-tree",
                     "equal-completion", "early-completion"):
            with self.subTest(case=case), tempfile.TemporaryDirectory() as tmp:
                out = pathlib.Path(tmp)
                for f in ("initial-sandbox-id", "cleanup-sandbox-id", "final-sandbox-id"):
                    (out/f).write_text("guest")
                (out/"exit").write_text("0")
                (out/"bindings.json").write_text(json.dumps(dict(workload=dict(generation=1,sandbox_id="guest",allow_zero=False))))
                (out/"boundary-ledger.json").write_bytes(ledger)
                rows = copy.deepcopy(groups)
                for r in rows:
                    r.update(decision=dict(Step=r["group"], Parent=base, Latest=base, Action="stay-live", Pending=0),
                             decision_unix_ns=100)
                wire = [dict(source_sequence=n, caller_sha256=module["POST"], actual_sha256=module["POST"],
                             actual_grpc_code="OK") for n in range(1, 18)]
                result = dict(session_arm="stock", base_snapshot=base, last_snapshot=base, checkpoint=False,
                              eligible_for_native_verifier=True, quarantined=False, caller_succeeded=True,
                              bridge_revoked=True, source_dependency_post_confirmed=True, checkpoint_status="disabled",
                              responses=dict(status="available", calls=wire), boundary_ledger_sha256=pin,
                              groups=rows, ungrouped=[1, 2], dispatch_parent_by_sequence=[base]*17,
                              start_unix_ns=1, caller_end_unix_ns=wait+100, final_wait_ns=wait,
                              timing=[dict(Sequence=n, RequestUnixNS=n, DispatchUnixNS=n,
                                           FirstReplyUnixNS=n+1, CompleteUnixNS=n+2) for n in range(1, 18)])
                if case=="duplicate": rows[-1]=rows[0]
                if case=="members": rows[3]["source_sequences"]=[8, 9]
                if case=="wrong-latest": rows[2]["decision"]["Latest"]="S2"
                if case=="sandbox": (out/"initial-sandbox-id").write_text("other")
                if case=="transition": (out/"lifecycle.jsonl").write_text('{"event":"restore_created"}\n')
                if case=="missing-wait": result["caller_end_unix_ns"]=19
                if case=="wire": wire[0]["actual_sha256"]="b"*64
                if case in ("equal-completion", "early-completion"):
                    # RPC 10 finishes last in G5, despite its lower source sequence.
                    result["timing"][9]["CompleteUnixNS"] = 50
                    rows[4]["decision_unix_ns"] = 50 if case=="equal-completion" else 49
                (out/"result.json").write_text(json.dumps(result))

                def grade(*args, **kwargs):
                    d=out/"fresh-verifier"
                    d.mkdir()
                    (d/"exit.code").write_text("0")
                    (d/"reward.txt").write_text("1")
                    (d/"tree-and-files.sha256").write_text("\n".join(module["TREE"]) if case!="wrong-tree" else "bad")
                    tests=[dict(name=n, status="passed") for n in ("test_about_file", "test_layout_file")]
                    summary=dict(tests=2, passed=2, failed=0, skipped=0, other=0, pending=0)
                    if case=="wrong-test": tests[1]["name"]="another"
                    if case=="skipped":
                        tests[1]["status"]="skipped"
                        summary.update(passed=1, skipped=1)
                    (d/"ctrf.json").write_text(json.dumps(dict(results=dict(summary=summary, tests=tests))))

                with patch.dict(verify.__globals__, LEDGER=pin), patch("subprocess.run", side_effect=grade):
                    if case in ("valid", "equal-completion"):
                        verify(out, out, out/"exit")
                    else:
                        with self.assertRaises(ValueError):
                            verify(out, out, out/"exit")
                self.assertEqual((out/"verified-session.json").exists(), case in ("valid", "equal-completion"))
