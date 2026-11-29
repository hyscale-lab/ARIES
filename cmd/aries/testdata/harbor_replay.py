"""Write synthetic Harbor ATIF for the ARIES CLI integration test."""

from datetime import datetime, timedelta, timezone
import json
from pathlib import Path
import sys


SOURCE = "terminal-bench/terminal-bench-2-1"
JOB = "synthetic-harbor"
TASK = "terminal-bench/task"
AGENT = "synthetic-agent"
THREAD = "fixture-thread"
EPOCH = datetime(2026, 11, 5, tzinfo=timezone.utc)
TRIAL_OFFSET = timedelta(milliseconds=250)
STEP_OFFSET = timedelta(seconds=2)
FINAL_WAIT = timedelta(seconds=3)
WRITE_DELAY_SECONDS = 0.3
FILE = "/tmp/harbor-replay.txt"
READ_OFFSET = 2
READ_LIMIT = 1
TARGET_LINE = "target"


def write_json(path, value):
    path.write_text(json.dumps(value) + "\n", encoding="utf-8")


def step(at, *calls):
    requests, results = [], []
    for call_id, script, output in calls:
        requests.append(dict(tool_call_id=call_id, function_name="Bash", arguments={"command": script}))
        raw = dict(tool_use_id=call_id, is_error=False, content=output)
        result = dict(stdout=output, stderr="", interrupted=False)
        metadata = dict(raw_tool_result=raw, tool_use_result=result)
        results.append(dict(source_call_id=call_id, extra={
            "tool_result_is_error": False, "tool_result_metadata": metadata,
        }))
    return dict(timestamp=at.isoformat(), extra={"cwd": "/"}, tool_calls=requests,
                observation={"results": results[::-1]})


def add_read(window_step):
    call_id = "read"
    arguments = dict(file_path=FILE, offset=READ_OFFSET, limit=READ_LIMIT)
    display = "Rendered text"
    file = dict(filePath=FILE, startLine=READ_OFFSET, numLines=READ_LIMIT,
                totalLines=READ_OFFSET, content="recorded text")
    raw = dict(type="tool_result", tool_use_id=call_id, is_error=False, content=display)
    metadata = dict(raw_tool_result=raw, tool_use_result=dict(type="text", file=file))
    window_step["tool_calls"].append(dict(tool_call_id=call_id, function_name="Read", arguments=arguments,
                                          extra=dict(raw_arguments=dict(arguments))))
    window_step["observation"]["results"].insert(0, dict(source_call_id=call_id, content=display,
                                                        extra=dict(tool_result_is_error=False,
                                                                   tool_result_metadata=metadata)))


def trial(root, name, start, grade, *, empty=False):
    directory = root / name
    agent = directory / "agent"
    agent.mkdir(parents=True)
    config = dict(trial_name=name, job_id=JOB, agent={"name": AGENT},
                  task={"name": TASK, "source": SOURCE})
    steps = [] if empty else [
        step(start,
             ("write", f"sleep {WRITE_DELAY_SECONDS}; printf 'ready\\n{TARGET_LINE}\\n' > {FILE}", ""),
             ("verify", f"test \"$(head -n 1 {FILE})\" = ready", "")),
        step(start + STEP_OFFSET, ("last", "printf done", "done")),
    ]
    if steps:
        add_read(steps[0])
    write_json(agent / "trajectory.json", dict(schema_version="ATIF-v1.7", session_id=THREAD, steps=steps))
    write_json(directory / "config.json", config)
    write_json(directory / "result.json", dict(
        trial_name=name, task_name=TASK, source=SOURCE, task_id={"name": "task"},
        agent_info={"name": AGENT}, config=config,
        agent_execution={"started_at": start.isoformat(),
                         "finished_at": (start + STEP_OFFSET + FINAL_WAIT).isoformat()},
        verifier_result={"rewards": grade},
    ))


root = Path(sys.argv[1])
trial(root, "task__first", EPOCH, {"score": 0, "reward": 1})
trial(root, "task__later", EPOCH + TRIAL_OFFSET, {"reward": 0})
trial(root, "task__empty", EPOCH, {}, empty=True)
trial_count = len(list(root.iterdir()))
write_json(root / "result.json", dict(id=JOB, started_at=EPOCH.isoformat(),
           finished_at=(EPOCH + TRIAL_OFFSET + STEP_OFFSET + FINAL_WAIT).isoformat(),
           n_total_trials=trial_count, stats={"n_completed_trials": trial_count}))
