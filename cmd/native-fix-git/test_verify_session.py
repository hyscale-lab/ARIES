import json
import pathlib
import runpy
import tempfile
import unittest
from unittest.mock import patch

verify = runpy.run_path(str(pathlib.Path(__file__).with_name("verify-session.py")))["verify"]


class VerifiedSession(unittest.TestCase):
    def test_no_count_without_audit_and_grade(self):
        with tempfile.TemporaryDirectory() as tmp:
            out = pathlib.Path(tmp)
            receipt = out / "verified-session.json"
            exit_file = out / "exit"
            exit_file.write_text("0")
            (out / "final-sandbox-id").write_text("guest")
            rows = [dict(source_sequence=n, caller_sha256="a"*64, actual_sha256="a"*64) for n in range(1, 18)]
            result = dict(session_arm="e1", eligible_for_native_verifier=True, quarantined=False,
                          caller_succeeded=True, bridge_revoked=True, source_dependency_post_confirmed=True,
                          checkpoint_status="disabled", responses=dict(status="available", calls=rows),
                          groups=[dict(decision=dict(Action="stay-live")) for _ in range(9)])
            rows[-1]["actual_sha256"] = "b"*64
            (out / "result.json").write_text(json.dumps(result))
            with patch("subprocess.run") as invoke, self.assertRaisesRegex(ValueError, "audit"):
                verify(out, out, exit_file)
            invoke.assert_not_called()
            self.assertFalse(receipt.exists())
            rows[-1]["actual_sha256"] = "a"*64
            (out / "result.json").write_text(json.dumps(result))
            with patch("subprocess.run"), self.assertRaises(FileNotFoundError):
                verify(out, out, exit_file)
            self.assertFalse(receipt.exists())
            grade = out / "fresh-verifier"
            grade.mkdir()
            (grade / "exit.code").write_text("1")
            (grade / "reward.txt").write_text("1")
            (grade / "ctrf.json").write_text('{"results":{"summary":{"passed":1,"failed":0}}}')
            with patch("subprocess.run"), self.assertRaisesRegex(ValueError, "verifier"):
                verify(out, out, exit_file)
            self.assertFalse(receipt.exists())
