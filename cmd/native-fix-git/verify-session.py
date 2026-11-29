"""Run the worker's original fresh verifier before counting a fix-git session."""
import json
import hashlib
import pathlib
import re
import subprocess
import sys

LEDGER = "6bcd30cde19400910111b50bb3494c4ef4a186b1fe64c0f5f6d28b326caed26b"
BASE = "01a22455-0a94-7912-bf3b-bd186f549bf7"
WAIT = 7698367096
POST = "4c2cccd8bcf630486fb1725030590effa9899c10ec1a3d91ba1fe9721e477d26"
TREE = ["74b33dbbdfa43612f77c20c2325c93aa5f53b848",
        "bc8206621a9383c0114dd3ba2c6093e613f1c65ebee9550ed2fb91d8b98750fb  -"]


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
            and all(re.fullmatch("[0-9a-f]{64}", c.get("caller_sha256","")) and c["caller_sha256"] == c.get("actual_sha256")
                    and c["actual_grpc_code"]=="OK" for c in calls)
            and next(c for c in calls if c["source_sequence"]==13)["caller_sha256"]==POST,
            "caller and final audit differ")
    raw=(out/"boundary-ledger.json").read_bytes()
    require(hashlib.sha256(raw).hexdigest()==result["boundary_ledger_sha256"]==LEDGER,"unqualified ledger")
    ledger=json.loads(raw)
    groups = result["groups"]
    require(len(groups)==9 and result["ungrouped"]==ledger["ungrouped"]==[1,2],"incomplete boundary receipts")
    binding=json.loads((out/"bindings.json").read_bytes())
    require(result["base_snapshot"]==result["last_snapshot"]==BASE and result["dispatch_parent_by_sequence"]==[BASE]*17
            and not result["checkpoint"] and not (out/"lifecycle.jsonl").exists()
            and set(binding)=={"workload"} and binding["workload"]["generation"]==1
            and binding["workload"]["sandbox_id"]==sandbox and not binding["workload"]["allow_zero"]
            and (out/"initial-sandbox-id").read_text().strip()==sandbox==(out/"cleanup-sandbox-id").read_text().strip(),
            "unexpected branch or lifecycle transition")
    timing=result["timing"]
    require([t["Sequence"] for t in timing]==list(range(1,18))
            and all(0<result["start_unix_ns"]<=t["RequestUnixNS"]<=t["DispatchUnixNS"]<=t["FirstReplyUnixNS"]<=t["CompleteUnixNS"] for t in timing)
            and result["final_wait_ns"]==WAIT and result["caller_end_unix_ns"]-max(t["CompleteUnixNS"] for t in timing)>=WAIT,
            "incomplete timing or final wait")
    completed = {t["Sequence"]: t["CompleteUnixNS"] for t in timing}
    for i,(g,frozen) in enumerate(zip(groups,ledger["groups"]),1):
        d=g["decision"]
        require(all(g[k]==frozen[k] for k in ("group","source_sequences","tool_id_sha256","progress","outstanding_background_handles"))
                and g["group"]==d["Step"]==i and d["Action"]=="stay-live" and d["Parent"]==d["Latest"]==BASE
                and 0<=d["Pending"]<=17
                and max(completed[n] for n in frozen["source_sequences"]) <= g["decision_unix_ns"] <= result["caller_end_unix_ns"],
                "wrong group identity, members, generation or decision")
    # The verifier creates a fresh output directory and rejects existing results.
    subprocess.run(["/local/benchmark-observer/fresh-verifier.sh", service, out, exit_file], check=True)
    grade = out / "fresh-verifier"
    ctrf = json.loads((grade / "ctrf.json").read_bytes())["results"]
    summary=ctrf["summary"]
    tests=ctrf.get("tests",[])
    require((grade / "exit.code").read_text().strip() == "0" and
            (grade / "reward.txt").read_text().strip() == "1"
            and all(summary.get(k)==n for k,n in dict(tests=2,passed=2,failed=0,skipped=0,pending=0,other=0).items())
            and len(tests)==2 and {t["name"].split("::")[-1] for t in tests}=={"test_about_file","test_layout_file"}
            and all(t["status"]=="passed" for t in tests)
            and (grade/"tree-and-files.sha256").read_text().splitlines()==TREE
            and (out / "final-sandbox-id").read_text().strip() == sandbox,
            "native verifier did not confirm completion")
    with (out / "verified-session.json").open("x") as dest:
        json.dump(dict(arm=result["session_arm"], sandbox=sandbox, verified_sessions=1,
                       verified_groups=len(groups)), dest)


if __name__ == "__main__":
    verify(*(pathlib.Path(p) for p in sys.argv[1:]))
