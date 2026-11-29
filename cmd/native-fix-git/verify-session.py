"""Run the worker's original fresh verifier before counting a fix-git session."""
import json
import pathlib
import subprocess
import sys


def require(value, reason):
    if not value:
        raise ValueError(reason)


def verify(service, out, exit_file):
    result = json.loads((out / "result.json").read_bytes())
    sandbox = (out / "final-sandbox-id").read_text().strip()
    require(exit_file.read_text().strip() == "0" and sandbox, "no successful release")
    require(result["session_arm"] in ("stock", "e1") and result["eligible_for_native_verifier"]
            and not result["quarantined"] and result["caller_succeeded"] and result["bridge_revoked"]
            and result["source_dependency_post_confirmed"] and result["checkpoint_status"] == "disabled",
            "replay did not qualify")
    calls = result["responses"]["calls"]
    require(result["responses"]["status"] == "available" and len(calls) == 17
            and {c["source_sequence"] for c in calls} == set(range(1, 18))
            and all(c.get("caller_sha256") and c["caller_sha256"] == c.get("actual_sha256") for c in calls),
            "caller and final audit differ")
    groups = result["groups"]
    require(len(groups) == 9 and all(g["decision"]["Action"] == "stay-live" for g in groups),
            "incomplete boundary receipts")
    # The verifier creates a fresh output directory and rejects existing results.
    subprocess.run(["/local/benchmark-observer/fresh-verifier.sh", service, out, exit_file], check=True)
    grade = out / "fresh-verifier"
    summary = json.loads((grade / "ctrf.json").read_bytes())["results"]["summary"]
    require((grade / "exit.code").read_text().strip() == "0" and
            (grade / "reward.txt").read_text().strip() == "1" and summary["passed"] > 0
            and summary["failed"] == 0 and (out / "final-sandbox-id").read_text().strip() == sandbox,
            "native verifier did not confirm completion")
    with (out / "verified-session.json").open("x") as dest:
        json.dump(dict(arm=result["session_arm"], sandbox=sandbox, verified_sessions=1,
                       verified_groups=len(groups)), dest)


if __name__ == "__main__":
    verify(*(pathlib.Path(p) for p in sys.argv[1:]))
