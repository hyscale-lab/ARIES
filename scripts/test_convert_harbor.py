import hashlib
import json
from pathlib import Path
import shutil
import stat
import subprocess
import sys
import tempfile
import unittest


CONVERTER = Path(__file__).with_name("convert_harbor.py")
TRIAL = "task__example"
THREAD = "thread"
RUN = "source-run"
ALTERNATE_AGENT = "synthetic-agent"
CODEX_AGENT = "codex"
FIRST_STEP_ID = 1
BEFORE_PHASE = "2026-11-05T11:59:57.207849Z"
LAST_PRELUDE = "2026-11-05T11:59:57.214849Z"
PHASE_START = "2026-11-05T12:00:00Z"
START = "2026-11-05T12:00:01.123456789Z"
LATER = "2026-11-05T12:00:03Z"
END = "2026-11-05T12:00:04Z"
AFTER_PHASE = "2026-11-05T12:00:05Z"
DIGEST = "sha256:" + hashlib.sha256(b"package").hexdigest()
PRIVATE_DIR = 0o700
PRIVATE_FILE = 0o600
WORKDIR = "/app"
SCRIPT = "  printf '%s\\n' 'héllo' \n"
OUTPUT = "  héllo\r\n\n"
BASH_RETURN_DESCRIPTION = "The command found no matches."
BASH_APPROVAL_HEADER = "This Bash command contains multiple operations. The following parts require approval:"
BASH_APPROVAL_OPERATION = "printf hello"
BASH_APPROVAL_COMMAND = f"{BASH_APPROVAL_OPERATION} && printf world"
BASH_APPROVAL_RECEIPT = f"{BASH_APPROVAL_HEADER}\n{BASH_APPROVAL_OPERATION}\nprintf world"
BASH_EXPLICIT_APPROVAL = "This requires explicit approval and cannot be auto-allowed by permission rules."
BASH_APPROVAL_EXPLANATION = f"This command would remove a critical system directory. {BASH_EXPLICIT_APPROVAL}"
BASH_APPROVAL_TARGET = "/example/dummy target"
BASH_RM_REFUSAL = f"Dangerous rm operation detected: '{BASH_APPROVAL_TARGET}'\n\n{BASH_APPROVAL_EXPLANATION}"
BASH_RMDIR_REFUSAL = f"Dangerous rmdir operation detected: '{BASH_APPROVAL_TARGET}'\n\n{BASH_APPROVAL_EXPLANATION}"
NONZERO = 7
BASH_TIMEOUT_MS = 600_000
READ_PATH = "/app/example.txt"
READ_OFFSET = 75
READ_LIMIT = 25
READ_FIRST_LINE = 1
READ_DEFAULT_OFFSET_LIMIT = 45
READ_TOTAL = 120
READ_EOF_LIMIT = (1 << 63) - 1
READ_TOKEN_CAP = 100
READ_TOKEN_COUNT = 250
READ_TOKEN_BODY = "first synthetic line\nsecond synthetic line"
READ_TOKEN_DELIVERED = len(READ_TOKEN_BODY.split("\n"))
EDIT_REFUSAL = (
    "<tool_use_error>File has not been read yet. Read it first before writing to it.</tool_use_error>"
    "\n\n[error] tool reported failure"
)
EDIT_INDENT_PREFIX = "private header\n\tmenu:\n"
EDIT_INDENT_TAIL = "private tail\n"
EDIT_INDENT_BEFORE = "\t\told café\tlabel  \n\tkeep\n"
EDIT_INDENT_AFTER = "\t\tnew café\tlabel  \n\n\tmore\n\tkeep\n"
STALE_EDIT = (
    "<tool_use_error>File has been modified since read, either by the user or by a linter. "
    "Read it again before attempting to write it.</tool_use_error>"
)
SLEEP_DURATION = 25
SLEEP_DISPLAY = "printf 'sample…'"
SLEEP_GUARD = (
    f"<tool_use_error>Blocked: sleep {SLEEP_DURATION} followed by: {SLEEP_DISPLAY}. "
    "To wait for a condition, use Monitor with an until-loop (e.g. `until <check>; do sleep 2; done`). "
    "To wait for a command you started, use run_in_background: true. "
    "Do not chain shorter sleeps to work around this block.</tool_use_error>"
)
SINGULAR_HEADER = "This Bash command contains multiple operations. The following part requires approval: "
SINGULAR_DISPLAY = "printf sample && printf '%s' \\\n  example.txt 2>&1"
SINGULAR_APPROVAL = SINGULAR_HEADER + SINGULAR_DISPLAY
NUL_COMMAND = "printf 'sample\0text'"
NUL_ERROR = "The argument 'args[1]' must be a string without null bytes. Received \"sample\nvalue\0\""
UNKNOWN_TOOL = "Tọol"
PLAN_INPUT = (
    'const p = await tools.update_plan({plan:[\n'
    '  {step:"Check \\"sample\\" text",status:"in_progress"},\n'
    '  {step:"Next",status:"pending"}\n'
    ']});\n'
    'text(p);'
)
EXPLAINED_PLAN_INPUT = PLAN_INPUT.replace('{plan:', '{explanation:"Check \\"sample\\" text",plan:')
EXPLAINED_QUOTED_ENTRIES = (
    EXPLAINED_PLAN_INPUT.replace("const p", "const plan").replace("text(p)", "text(plan)")
    .replace(",plan:", ',"plan":').replace("{step:", '{"step":').replace(",status:", ',"status":')
)
PLAN_RESULT = (
    r"[{'type': 'input_text', 'text': 'Script completed\nWall time 0.0 seconds\nOutput:\n'}, "
    r"{'type': 'input_text', 'text': '{}'}]"
)
ADD_CAPTURE_TAILS = {
    "same-line": ";\nconst r = await tools.apply_patch(patch); text(r);\n",
    "next-line": ";\nconst result = await tools.apply_patch(patch);\ntext(result);\n",
    "no-final-lf": ";\nconst r = await tools.apply_patch(patch);\ntext(r);",
}
UPDATE_WRAPPERS = {
    "bound": "const p = {};\ntext(await tools.apply_patch(p));\n",
    **{name: "const patch = {}" + tail for name, tail in ADD_CAPTURE_TAILS.items()},
    "inline": "text(await tools.apply_patch({}));\n",
}
WRAPPER_NO_WAIT = ' \tconst r = await tools.exec_command({cmd:"printf \'café<&\'",workdir:"/app",login:false});\r\ntext(r.output);\n'
WRAPPER_WAIT = (
    'const r = await tools.exec_command({"login":true,workdir:"/app/",cmd:"printf \\"hello\\\\n\\"",'
    'yield_time_ms:250,max_output_tokens:1000,});\ntext(r.output);\n'
    'if (r.session_id) text((await tools.write_stdin({session_id:r.session_id, chars:"",'
    ' "yield_time_ms":5000,max_output_tokens:1000})).output);\n'
)
WRAPPER_NO_WAIT_DEFAULT = WRAPPER_NO_WAIT.replace(",login:false", "")
WRAPPER_WAIT_DEFAULT = WRAPPER_WAIT.replace('"login":true,', "")
TERMINAL_YIELD_MS = 1_000
TERMINAL_MAX_TOKENS = 200
SINGLE_LLM_CALL = 1
TERMINAL_PRINT = "text(JSON.stringify(r));"
TERMINAL_SOURCE = (
    f'const r = await tools.exec_command({{cmd:{json.dumps(SCRIPT)},workdir:{json.dumps(WORKDIR)},'
    f'yield_time_ms:{TERMINAL_YIELD_MS},max_output_tokens:{TERMINAL_MAX_TOKENS}}});\n{TERMINAL_PRINT}\n'
)
TERMINAL_QUOTED_SOURCE = TERMINAL_SOURCE
for option in ("workdir", "yield_time_ms", "max_output_tokens"):
    TERMINAL_QUOTED_SOURCE = TERMINAL_QUOTED_SOURCE.replace(f",{option}:", f',"{option}":')
TERMINAL_TTY_FALSE_SOURCE = TERMINAL_QUOTED_SOURCE.replace("});\n", ',"tty":false});\n')
PARALLEL_START = "const results = await Promise.all([\n"
PARALLEL_END = "\n]);\nfor (const r of results) text(r.output);\n"
PARALLEL_PAIR = 2
PARALLEL_TRIO = 3
PARALLEL_QUARTET = 4
PARALLEL_QUINTET = 5
PARALLEL_REASON = "unsupported parallel shell dispatch"
FIXED_MAP_REASON = PARALLEL_REASON + ": fixed map has one display item per array position"
JOINED_MAP_REASON = PARALLEL_REASON + ": fixed map has one joined display; member results are unproved"
GENERIC_REASON = "unsupported tool request or outcome"
LOCAL_SHELL = TERMINAL_QUOTED_SOURCE.replace(TERMINAL_PRINT, "text(r.output);")
LOCAL_POLL = (
    'if (r.session_id) text((await tools.write_stdin({session_id:r.session_id,chars:"",'
    f'yield_time_ms:{TERMINAL_YIELD_MS},max_output_tokens:{TERMINAL_MAX_TOKENS}}})).output);\n'
)
RUNNING_OUTER_RECEIPT = "Script running with cell ID 8\nWall time 47.6 seconds\nOutput:\n"
RUNNING_OUTER_REASON = "outer wrapper is still running; foreground completion is unproved"
RUNNING_COMPOUND_REASON = (
    "foreground_chain_semantics_unproved: The outer cell is still running. The foreground chain is not proved."
)
RUNNING_FANOUT_REASON = (
    "foreground_chain_semantics_unproved: The literal parallel shell group has a running outer cell. "
    "The foreground chain is not proved."
)
INVALID_WRAPPER_RECEIPT = "invalid wrapper completion envelope"
FAILED_OUTER_HEADER = "Script failed\nWall time 0.1 seconds\nOutput:\n"
FAILED_OUTER_REASON = "receipt_does_not_establish_effect_or_nondispatch"
PLAN_LAYOUT_REASON = "plan_before_shell_receipt_layout_conflict"
MIXED_PATCH_REASON = "patch_effect_not_statically_bounded"
MIXED_SHELL_PLAN_REASON = "plan_or_mixed_plan_nonconsumption_not_reviewed"
MIXED_PLAN = (
    'const p = await tools.update_plan({explanation:"Check sample",plan:[\n'
    '  {step:"Read sample",status:"completed"},\n'
    '  {step:"Check sample",status:"in_progress"},\n'
    '  {step:"Finish sample",status:"pending"}\n'
    ']});'
)
MIXED_PATCH_DISPLAY = "text(await tools.apply_patch(patch));"
TERMINAL_DISPLAY = dict(chunk_id="abc123", wall_time_seconds=0.125, exit_code=0,
                        original_token_count=READ_TOKEN_COUNT, output="historical display")
FINAL_SHELL_AT = "2026-11-05T12:00:02.234567891+00:00"
FINAL_SHELL_TARGET = FINAL_SHELL_AT.replace("+00:00", "Z")
FINAL_SHELL_CALL = "final-shell"
FINAL_SHELL_STATEMENT = TERMINAL_SOURCE.removesuffix(f"{TERMINAL_PRINT}\n")
FINAL_PLAN_STATEMENT = (
    'const plan = await tools.update_plan({explanation:"Sample progress",plan:['
    '{step:"Write sample",status:"completed"},{step:"Read sample",status:"completed"},'
    '{step:"Check sample",status:"in_progress"},{step:"Finish sample",status:"pending"}]});\n'
)
FINAL_SHELL_PLAN_SOURCE = FINAL_SHELL_STATEMENT + FINAL_PLAN_STATEMENT + "text(JSON.stringify({r,plan},null,2));\n"
PAIR_SESSION = 4242
FOREGROUND_PAIR_AGENT_VERSION = "0.144.1"
PAIR_POLL_AT = "2026-11-05T12:00:02Z"
PAIR_PRODUCER, PAIR_OBSERVER = "pair-producer", "pair-observer"


def write_json(path, value):
    path.write_text(json.dumps(value) + "\n", encoding="utf-8")


def write_atif_trial(parent, steps, *, name=TRIAL, run=RUN, agent_name=ALTERNATE_AGENT, agent_version=None):
    trial = parent / name
    agent = trial / "agent"
    agent.mkdir(parents=True)
    config = {
        "trial_name": name, "job_id": run, "agent": {"name": agent_name},
        "task": {"name": "terminal-bench/task", "source": "terminal-bench/terminal-bench-2-1",
                 "ref": DIGEST},
    }
    write_json(trial / "config.json", config)
    agent_info = dict(name=agent_name)
    if agent_version is not None:
        agent_info["version"] = agent_version
    write_json(trial / "result.json", {
        "trial_name": name, "task_name": "terminal-bench/task", "source": config["task"]["source"],
        "task_id": {"org": "terminal-bench", "name": "task", "ref": None},
        "agent_info": agent_info, "config": config,
        "agent_execution": {"started_at": PHASE_START, "finished_at": END},
        "verifier_result": {"rewards": {"reward": 0}},
    })
    trajectory = {
        "schema_version": "ATIF-v1.7", "session_id": THREAD, "steps": steps,
    }
    if agent_version is not None:
        trajectory["agent"] = agent_info
    write_json(agent / "trajectory.json", trajectory)
    return trial


def atif_edit(call_id):
    return {"tool_call_id": call_id, "function_name": "Edit",
            "arguments": {"file_path": "/app/example.txt", "old_string": "old", "new_string": "new"}}


def atif_refusal(call_id):
    return {"source_call_id": call_id, "content": EDIT_REFUSAL, "extra": {"tool_result_is_error": True}}


def atif_edit_success(call_id, arguments, patch):
    path = arguments["file_path"]
    call = dict(tool_call_id=call_id, function_name="Edit", arguments=arguments,
                extra=dict(raw_arguments=dict(arguments), tool_use_name="Edit"))
    outcome = dict(filePath=path, oldString=arguments["old_string"], newString=arguments["new_string"],
                   replaceAll=arguments["replace_all"], originalFile=None, userModified=False, structuredPatch=patch)
    raw = dict(type="tool_result", tool_use_id=call_id, content=(
        f"The file {path} has been updated successfully. "
        "(file state is current in your context — no need to Read it back)"))
    metadata = dict(tool_use_result=outcome, raw_tool_result=raw)
    return call, dict(source_call_id=call_id, content="Rendered display",
                      extra=dict(tool_result_metadata=metadata))


def atif_edit_indent(call_id):
    line = READ_FIRST_LINE + EDIT_INDENT_PREFIX.count("\n")
    arguments = dict(file_path=READ_PATH, replace_all=False,
                     old_string="\tmenu:\n" + EDIT_INDENT_BEFORE,
                     new_string="\tmenu:\n" + EDIT_INDENT_AFTER)
    hunk = dict(oldStart=line, newStart=line, oldLines=EDIT_INDENT_BEFORE.count("\n"),
                newLines=EDIT_INDENT_AFTER.count("\n"),
                lines=["-  \told café\tlabel  ", "+  \tnew café\tlabel  ", "+", "+  more", "   keep"])
    call, result = atif_edit_success(call_id, arguments, [hunk])
    result["extra"]["tool_result_metadata"]["tool_use_result"]["originalFile"] = (
        EDIT_INDENT_PREFIX + EDIT_INDENT_BEFORE + EDIT_INDENT_TAIL)
    return call, result


def atif_bash(call_id):
    return {"tool_call_id": call_id, "function_name": "Bash", "arguments": {"command": SCRIPT}}


def atif_bash_result(call_id, *, error=False, output=None):
    if output is None:
        output = "Tool diagnostic" if error else OUTPUT
    diagnostic = f"Exit code {NONZERO}\n{output}" if error else output
    raw = {"tool_use_id": call_id, "is_error": error, "content": diagnostic}
    result = ("Error: " + diagnostic if error else
              {"stdout": output, "stderr": "", "interrupted": False})
    return {"source_call_id": call_id, "content": "Rendered display",
            "extra": {"tool_result_is_error": error, "tool_result_metadata": {
                "is_error": error, "raw_tool_result": raw, "tool_use_result": result,
            }}}


def atif_bash_spill(call_id, variant):
    path = "/app/spill $file"
    preview_limit = 2_000
    prefix = "synthetic\r\0\x1b prefix"
    full_cut = variant == "sandbox"
    preview = prefix.ljust(preview_limit, "x") if full_cut else prefix
    stdout = preview + (" remainder" if full_cut else "\nremainder") + " café"
    stderr = "\nsynthetic warning" if variant == "both-streams" else ""
    size, label = (4096, "4") if variant == "integer" else (4400, "4.3")
    call = atif_bash(call_id)
    if full_cut:
        call["arguments"]["dangerouslyDisableSandbox"] = True
    call["extra"] = {"raw_arguments": dict(call["arguments"]), "tool_use_name": "Bash"}
    rendered = {"noOutputExpected": False}
    if full_cut:
        rendered["dangerouslyDisableSandbox"] = True
    rendered.update(persistedOutputPath=path, persistedOutputSize=size)
    outcome = dict(stdout=stdout, stderr=stderr, interrupted=False, isImage=False, **rendered)
    raw = (f"<persisted-output>\nOutput too large ({label}KB). Full output saved to: {path}\n\n"
           f"Preview (first 2KB):\n{preview}\n...\n</persisted-output>{stderr}")
    display = f"{raw}\n\n[stdout]\n{stdout}"
    if stderr:
        display += f"\n[stderr]\n{stderr}"
    result = dict(source_call_id=call_id, content=f"{display}\n[metadata] {json.dumps(rendered)}", extra={
        "tool_result_is_error": False,
        "tool_result_metadata": {
            "raw_tool_result": dict(type="tool_result", tool_use_id=call_id, is_error=False, content=raw),
            "tool_use_result": outcome,
        },
    })
    return call, result, path, size


def atif_bash_refusal(call_id, content=BASH_APPROVAL_RECEIPT):
    result = atif_bash_result(call_id, error=True)
    metadata = result["extra"]["tool_result_metadata"]
    metadata["raw_tool_result"].update(type="tool_result", content=content)
    metadata["tool_use_result"] = "Error: " + content
    return result


def atif_linked_refusal(call_id, name, arguments, content):
    call = dict(tool_call_id=call_id, function_name=name, arguments=arguments,
                extra=dict(raw_arguments=dict(arguments), tool_use_name=name))
    raw = dict(type="tool_result", tool_use_id=call_id, is_error=True, content=content)
    result = dict(source_call_id=call_id, content=content + "\n\n[error] tool reported failure",
                  extra=dict(tool_result_is_error=True,
                             tool_result_metadata=dict(is_error=True, raw_tool_result=raw)))
    return call, result


def new_refusal_fixtures():
    return {
        "stale-edit": ("Edit", dict(atif_edit("stale-edit")["arguments"], replace_all=False), STALE_EDIT),
        "sleep-guard": ("Bash", dict(command=f"sleep {SLEEP_DURATION}\nprintf sample", description="Sample",
                                    timeout=BASH_TIMEOUT_MS, dangerouslyDisableSandbox=False), SLEEP_GUARD),
        "singular": ("Bash", dict(command=":\n" + SINGULAR_DISPLAY, description="Sample", timeout=BASH_TIMEOUT_MS),
                     SINGULAR_APPROVAL),
        "nul-rejection": ("Bash", dict(command=NUL_COMMAND, description="Sample"), NUL_ERROR),
        "lookup": (UNKNOWN_TOOL, dict(command=SCRIPT, description="Sample"),
                   f"<tool_use_error>Error: No such tool available: {UNKNOWN_TOOL}</tool_use_error>"),
    }


def atif_step(calls, results, **fields):
    return {"extra": {"cwd": WORKDIR}, "tool_calls": calls, "observation": {"results": results}, **fields}


def atif_add_step(call_id, patch, tail=";\ntext(await tools.apply_patch(patch));\n"):
    wrapper = f"const patch = {json.dumps(patch)}{tail}"
    call = dict(tool_call_id=call_id, function_name="exec", arguments={"input": wrapper})
    result = dict(source_call_id=call_id, content=PLAN_RESULT)
    step = atif_step([call], [result], timestamp=START)
    step["extra"]["tool_call_details"] = {call_id: dict(raw_arguments=wrapper, status="completed")}
    return step


def atif_add_capture_step(call_id, patch, tail):
    step = atif_add_step(call_id, patch, tail)
    first_step_id = one_llm_call = prompt_tokens = completion_tokens = 1
    unused_tokens = 0
    step.update(source="agent", step_id=first_step_id, llm_call_count=one_llm_call,
                model_name="synthetic-model", message="Add a sample note.",
                metrics=dict(cached_tokens=unused_tokens, prompt_tokens=prompt_tokens,
                             completion_tokens=completion_tokens,
                             extra=dict(reasoning_output_tokens=unused_tokens,
                                        total_tokens=prompt_tokens + completion_tokens)))
    del step["extra"]["cwd"]
    step["extra"].update(api_call_id="api-sample", codex_turn_id="turn-sample")
    return step


def atif_update_step(call_id, patch, final_lf="\n"):
    return atif_add_capture_step(call_id, patch, ";\ntext(await tools.apply_patch(patch));" + final_lf)


def atif_alternate_update_step(call_id, source):
    step = atif_add_capture_step(call_id, "", "")
    step["tool_calls"][0]["arguments"]["input"] = source
    step["extra"]["tool_call_details"][call_id]["raw_arguments"] = source
    return step


def atif_plan_step(call_id, script=PLAN_INPUT):
    call = dict(tool_call_id=call_id, function_name="exec", arguments={"input": script})
    result = dict(source_call_id=call_id, content=PLAN_RESULT)
    step = atif_step([call], [result], timestamp=START)
    if script != PLAN_INPUT:
        first_step = 1
        one_model_call = 1
        no_tokens = 0
        step["extra"] = dict(api_call_id="sample-api", codex_turn_id="sample-turn")
        step.update(
            step_id=first_step, source="agent", model_name="sample-model", llm_call_count=one_model_call,
            message='{"hooks": ["sample display only"]}',
            metrics=dict(cached_tokens=no_tokens, completion_tokens=no_tokens, prompt_tokens=no_tokens,
                         extra=dict(reasoning_output_tokens=no_tokens, total_tokens=no_tokens)),
        )
    step["extra"]["tool_call_details"] = {call_id: dict(raw_arguments=script, status="completed")}
    return step


def atif_wrapper_step(call_id, script, *chunks):
    header = "Script completed\nWall time 0.1 seconds\nOutput:\n"
    call = dict(tool_call_id=call_id, function_name="exec", arguments={"input": script})
    result = dict(source_call_id=call_id, content=repr([
        dict(type="input_text", text=text) for text in (header, *chunks)
    ]))
    step = atif_step([call], [result], timestamp=START)
    step["extra"]["tool_call_details"] = {call_id: dict(raw_arguments=script, status="completed")}
    return step


def atif_terminal_step(call_id, script, *chunks):
    step = atif_wrapper_step(call_id, script, *chunks)
    step.update(source="agent", step_id=FIRST_STEP_ID, model_name="synthetic-model",
                llm_call_count=SINGLE_LLM_CALL, message="",
                metrics=dict(cached_tokens=0, completion_tokens=READ_LIMIT, prompt_tokens=READ_OFFSET,
                             extra=dict(reasoning_output_tokens=0, total_tokens=READ_LIMIT + READ_OFFSET)))
    del step["extra"]["cwd"]
    step["extra"].update(api_call_id="synthetic-api", codex_turn_id="synthetic-turn")
    return step


def standalone_source(tool, argument, join="\n", end="\n"):
    return f"const r = await tools.{tool}({argument});{join}text(r);{end}"


def standalone_plan(steps):
    return "{plan:[" + steps + "]}"


def mixed_patch_declaration(*operations, relative=False):
    rows = ["*** Begin Patch"]
    for operation, path in operations:
        rows.append(f"*** {operation} File: {path if relative else WORKDIR + '/' + path}")
        if operation == "Update":
            rows.extend(("@@", "-old sample"))
        rows.append("+new sample")
    rows.append("*** End Patch")
    patch = "\n".join(rows)
    return f"const patch = {json.dumps(patch)};"


def atif_running_outer_step(call_id, script, content=RUNNING_OUTER_RECEIPT):
    step = atif_terminal_step(call_id, script)
    step["observation"]["results"][0]["content"] = content
    return step


def patch_then_shell_source(single=TERMINAL_QUOTED_SOURCE, *, final_lf=False):
    patch = f"*** Begin Patch\n*** Add File: {READ_PATH}\n+sample\n*** End Patch"
    shell = single.replace(TERMINAL_PRINT, "text(r.output);")
    return f"const patch = {json.dumps(patch)};\ntext(await tools.apply_patch(patch));\n" + (
        shell if final_lf else shell.removesuffix("\n"))


def parallel_shell_source(single=TERMINAL_SOURCE, *, count=PARALLEL_PAIR):
    member = single.removeprefix("const r = await ").removesuffix(f";\n{TERMINAL_PRINT}\n")
    other = member.replace(json.dumps(SCRIPT), json.dumps("printf sample"))
    members = [member] + [other] * (count - 1)
    return PARALLEL_START + ",\n".join(f"  {line}" for line in members) + PARALLEL_END


def fixed_map_sources():
    labels = ('"one"', '"two"', '"three"', '"four"', '"five"')
    cmd = json.dumps(SCRIPT)
    workdir = json.dumps(WORKDIR)
    limits = f"yield_time_ms:{TERMINAL_YIELD_MS},max_output_tokens:{TERMINAL_MAX_TOKENS}"
    options = f"workdir:{workdir},{limits}"
    first, second, third, fourth, fifth = labels
    three = first, second, third
    four = *three, fourth
    five = *four, fifth

    def tuples(names, *fields):
        return "\n  " + ",\n  ".join("[" + ", ".join((name, *fields)) + "]" for name in names) + "\n"

    def group(array, rows, callback, result, display):
        return (f"const {array}[{rows}];\n"
                f"const {result} = await Promise.all({array.split()[0].rstrip('=')}.map({callback}));\n"
                + display + "\n")

    yield "pass-through", group(
        "cmds = ", tuples(three, f"{{cmd:{cmd},{options}}}"),
        "async ([_, args]) => await tools.exec_command(args)", "rs",
        'for (let i=0;i<rs.length;i++) { text(`Sample ${i+1}: ${rs[i].output}`); }',
    ), three
    yield "returned-label", group(
        "cmds = ", tuples(three, cmd),
        f"async ([label,cmd]) => {{\n  const r = await tools.exec_command({{cmd,{options}}});\n"
        "  return `${label}: ${r.output}`;\n}", "results", "results.forEach(text);",
    ), three
    yield "returned-name", group(
        "cmds = ", tuples(four, cmd, workdir),
        f"async ([name,cmd,workdir]) => {{\n  const r = await tools.exec_command({{cmd,workdir,{limits}}});\n"
        "  return `${name}: ${r.output}`;\n}", "rs", "rs.forEach(text);",
    ), four
    yield "returned-pair", group(
        "cmds = ", tuples(four, cmd),
        f"async ([name, cmd]) => [name, await tools.exec_command({{cmd, workdir:{workdir}, "
        f"yield_time_ms:{TERMINAL_YIELD_MS}, max_output_tokens:{TERMINAL_MAX_TOKENS}}})]", "rs",
        "for (const [name, r] of rs) { text(`${name}: ${r.output}`); }",
    ), four
    yield "indexed-template", group(
        "files = ", ",".join(five),
        f"name => tools.exec_command({{\n  cmd: `printf %s '${{name}}'`,\n  workdir: {workdir},\n"
        f"  yield_time_ms: {TERMINAL_YIELD_MS},\n  max_output_tokens: {TERMINAL_MAX_TOKENS}\n}})", "rs",
        "rs.forEach((r,i) => { text(`${files[i]}: ${r.output}`); });",
    ), five
    yield "joined-template", group(
        "names=", ",".join(five),
        f"async (n) => {{\n  const r = await tools.exec_command({{cmd:`printf %s '${{n}}'`,{options}}});\n"
        "  return `${n}: ${r.output.trim()}`;\n}", "results", r'text(results.join("\n"));',
    ), ("one\nsample\njoined display",)


def atif_final_shell_plan_step(script=FINAL_SHELL_PLAN_SOURCE, *, display=None):
    if display is None:
        display = json.dumps(dict(r=TERMINAL_DISPLAY, plan={}), indent=2)
    return dict(atif_terminal_step(FINAL_SHELL_CALL, script, display), timestamp=FINAL_SHELL_AT)


def atif_plan_before_shell_step(call_id, layout, statement=FINAL_SHELL_STATEMENT):
    binding = "plan" if layout in {"after", "terminal"} else "p"
    plan = FINAL_PLAN_STATEMENT.replace('explanation:"Sample progress",', "").replace("const plan", f"const {binding}")
    display = f"text({binding});\n"
    if layout == "terminal":
        script = plan + statement + "text(JSON.stringify({plan,r},null,2));\n"
        chunks = (json.dumps(dict(plan={}, r=dict(TERMINAL_DISPLAY, exit_code=NONZERO)), indent=2),)
    else:
        script = plan + (display if layout == "before" else "") + statement + (
            display if layout == "after" else "") + "text(r.output);" + ("\n" if layout != "output" else "")
        chunks = (OUTPUT,) if layout == "output" else ("{}", OUTPUT)
    step = atif_terminal_step(call_id, script, *chunks)
    if layout != "terminal":
        del step["metrics"]["cached_tokens"]
    return step


PLAN_BEFORE_SHELL_MULTILINE = (
    'const p = await tools.update_plan({plan:[\n'
    '  {step:"Read sample",status:"completed"},\n'
    '  {step:"Check sample",status:"in_progress"},\n'
    '  {step:"Finish sample",status:"pending"}\n'
    ']});\n'
    'text(p);\n'
)
FANOUT_PLAN_TRIO = PLAN_BEFORE_SHELL_MULTILINE.removesuffix("text(p);\n")
FANOUT_PLAN_QUARTET = FANOUT_PLAN_TRIO.replace(
    '\n]});', ',\n  {step:"Note sample",status:"pending"}\n]});'
)
FANOUT_SHORT_LOOP = "\nfor (const x of r) text(x.output);\n"
FANOUT_TYPED_PRINT = f"\n{TERMINAL_PRINT}\n"


def residual_fanout_source(single, count, tail, *, group="r", plan=""):
    group_source = parallel_shell_source(single, count=count).removesuffix(PARALLEL_END)
    return plan + group_source.replace("const results =", f"const {group} =", 1) + "\n]);" + tail


def atif_plan_before_shell_eof_step(call_id, script=PLAN_BEFORE_SHELL_MULTILINE + LOCAL_SHELL.removesuffix("\n"),
                                   chunks=("{}", OUTPUT)):
    step = atif_terminal_step(call_id, script, *chunks)
    del step["metrics"]["cached_tokens"]
    return step


def atif_extra_plan_before_shell_step(call_id, layout, *, explanation=True, quoted_plan=False,
                                      quoted_shell=False, final_lf=True, cached=True):
    binding = "plan" if layout == "combined" else "p"
    entries = FINAL_PLAN_STATEMENT.split("[", 1)[1].split("]", 1)[0]
    if binding == "p":
        entries = "\n  " + entries.replace("},{", "},\n  {") + "\n"
    fields = 'explanation:"Check \\"sample\\" text",' if explanation else ""
    key = '"plan"' if quoted_plan else "plan"
    plan = f"const {binding} = await tools.update_plan({{{fields}{key}:[{entries}]}});"
    projected = TERMINAL_QUOTED_SOURCE if quoted_shell else TERMINAL_SOURCE
    shell = projected.removesuffix(f"{TERMINAL_PRINT}\n").removesuffix("\n")
    ack, output = f"text({binding});", "text(r.output);"
    layouts = {
        "output": ([plan, shell, output], (OUTPUT,)),
        "before": ([plan, ack, shell, output], ("{}", OUTPUT)),
        "after": ([plan, shell, ack, output], ("{}", OUTPUT)),
        "combined": ([plan, shell, "text(JSON.stringify({plan,r},null,2));"],
                     (json.dumps(dict(plan={}, r=TERMINAL_DISPLAY), indent=2),)),
        "direct": ([plan, shell, TERMINAL_PRINT],
                   (json.dumps(dict(TERMINAL_DISPLAY, exit_code=NONZERO), separators=(",", ":")),)),
    }
    parts, chunks = layouts[layout]
    step = atif_terminal_step(call_id, "\n".join(parts) + ("\n" if final_lf else ""), *chunks)
    if not cached:
        del step["metrics"]["cached_tokens"]
    if layout not in {"combined", "direct"}:
        projected = projected.replace(TERMINAL_PRINT, output)
    return step, projected


def atif_foreground_pair(session=PAIR_SESSION, *, chars="", observer_session=None, observer_suffix="",
                         producer_id=PAIR_PRODUCER, observer_id=PAIR_OBSERVER, producer_source=TERMINAL_SOURCE):
    live = dict(TERMINAL_DISPLAY, session_id=session)
    del live["exit_code"]
    producer = atif_terminal_step(producer_id, producer_source, json.dumps(live))
    reference = session if observer_session is None else observer_session
    poll = (f'const r = await tools.write_stdin({{session_id:{reference},chars:{json.dumps(chars)},'
            f'yield_time_ms:{TERMINAL_YIELD_MS},max_output_tokens:{TERMINAL_MAX_TOKENS}}});\n'
            f'{TERMINAL_PRINT}\n{observer_suffix}')
    observer = atif_terminal_step(observer_id, poll, json.dumps(TERMINAL_DISPLAY))
    observer.update(step_id=FIRST_STEP_ID + 1, timestamp=PAIR_POLL_AT)
    return producer, observer


IMAGE_PATH = "/fixture assets/éxample.png"
IMAGE_AGENT_VERSION = "0.144.1"
UPDATE_AGENT_VERSION = "0.144.1"
IMAGE_TOKEN_QUARTETS = 128
IMAGE_TOKEN = "AbCd" * IMAGE_TOKEN_QUARTETS + "NotAnImage=="


def image_source(path, detail="original", binding="r", comma=" ", join=" ", end="\n"):
    return (f'const {binding} = await tools.view_image({{path:"{path}",{comma}detail:"{detail}"}});'
            f'{join}image({binding}.image_url);{end}')


def atif_image_step(call_id, script, *, media="png", wall="12.3", token=IMAGE_TOKEN):
    step = atif_terminal_step(call_id, script)
    step.update(model_name="fixture/image-model", message="Display a sample image.")
    step["observation"]["results"][0]["content"] = repr([
        dict(type="input_text", text=f"Script completed\nWall time {wall} seconds\nOutput:\n"),
        dict(type="input_image", image_url=f"data:image/{media};base64,{token}", detail="high"),
    ])
    return step


def write_atif_image_trial(parent, steps, *, name=TRIAL):
    return write_atif_trial(parent, steps, name=name, agent_name=CODEX_AGENT, agent_version=IMAGE_AGENT_VERSION)


def atif_shell_image_step(call_id, *, quoted=True, binding="img", detail="original", join="\n", output=OUTPUT):
    shell = (TERMINAL_QUOTED_SOURCE if quoted else TERMINAL_SOURCE).removesuffix(f"{TERMINAL_PRINT}\n")
    if output is not None:
        shell = shell.removesuffix("\n") + join + "text(r.output);\n"
    script = shell + image_source("/fixtures/sample.png", detail, binding, comma="", join=join)
    step = atif_terminal_step(call_id, script, *((output,) if output is not None else ()))
    result = step["observation"]["results"][0]
    image = dict(type="input_image", image_url="opaque sample, not image bytes", detail="high")
    result["content"] = result["content"].removesuffix("]") + f", {image!r}]"
    return step


def codex_prelude():
    messages = (("system", BEFORE_PHASE), ("user", BEFORE_PHASE), ("user", LAST_PRELUDE))
    return [
        dict(step_id=index, source=role, timestamp=at, message=f"Synthetic {role} message")
        for index, (role, at) in enumerate(messages, start=FIRST_STEP_ID)
    ]


def atif_read(call_id):
    arguments = dict(file_path=READ_PATH, offset=READ_OFFSET, limit=READ_LIMIT)
    return dict(tool_call_id=call_id, function_name="Read", arguments=arguments,
                extra=dict(raw_arguments=dict(arguments)))


def atif_read_result(call_id, *, error_flags=True, first_line=READ_OFFSET, limit=READ_LIMIT):
    file = dict(filePath=READ_PATH, startLine=first_line, numLines=limit,
                totalLines=READ_TOTAL, content="\n".join(["synthetic text"] * limit))
    display = "Rendered display"
    raw = dict(type="tool_result", tool_use_id=call_id, content=display)
    metadata = dict(raw_tool_result=raw, tool_use_result=dict(type="text", file=file))
    extra = dict(tool_result_metadata=metadata)
    if error_flags:
        extra["tool_result_is_error"] = metadata["is_error"] = raw["is_error"] = False
    return dict(source_call_id=call_id, content=display, extra=extra)


def atif_read_gap(call_id, scenario):
    result = atif_read_result(call_id, first_line=READ_FIRST_LINE, limit=READ_TOTAL)
    metadata = result["extra"]["tool_result_metadata"]
    file = metadata["tool_use_result"]["file"]
    if scenario == "partial":
        file["totalLines"] += READ_FIRST_LINE
    elif scenario == "short content":
        file["content"] = "only one line"
    elif scenario == "truncated":
        metadata["raw_tool_result"]["truncated"] = True
    elif scenario == "no structured result":
        del metadata["tool_use_result"]
    elif scenario == "file_unchanged":
        metadata["tool_use_result"] = dict(type=scenario)
    else:
        payload = "synthetic opaque payload"
        metadata["tool_use_result"] = dict(type=scenario, file=dict(filePath=READ_PATH, base64=payload))
        metadata["raw_tool_result"]["content"] = (
            [dict(type="image", source=dict(type="base64", media_type="image/png", data=payload))]
            if scenario == "image" else "Synthetic PDF display"
        )
    return result


def atif_token_cap_read(call_id):
    arguments = dict(file_path=READ_PATH)
    call = dict(tool_call_id=call_id, function_name="Read", arguments=arguments,
                extra=dict(raw_arguments=dict(arguments), tool_use_name="Read"))
    outcome = dict(type="text", file=dict(filePath=READ_PATH, content=READ_TOKEN_BODY,
                                         numLines=READ_TOKEN_DELIVERED, startLine=READ_FIRST_LINE,
                                         totalLines=READ_TOTAL, truncatedByTokenCap=True))
    next_line = READ_TOKEN_DELIVERED + READ_FIRST_LINE
    notice = (f"<system-reminder>[Truncated: PARTIAL view — showing lines {READ_FIRST_LINE}-{READ_TOKEN_DELIVERED} "
              f"of {READ_TOTAL} total ({READ_TOKEN_COUNT} tokens, cap {READ_TOKEN_CAP}). "
              f"Call Read with offset={next_line} limit={READ_TOKEN_DELIVERED} for the next page, "
              "or Grep to find a specific section. Do NOT answer from this page alone "
              "if the answer may be further in the file.]</system-reminder>")
    rows = "\n".join(f"{line}\t{body}" for line, body in enumerate(READ_TOKEN_BODY.split("\n"), READ_FIRST_LINE))
    display = f"{notice}\n\n{rows}"
    raw = dict(type="tool_result", tool_use_id=call_id, content=display)
    metadata = dict(raw_tool_result=raw, tool_use_result=outcome)
    return call, dict(source_call_id=call_id, content=f"{display}\n\n[metadata] {json.dumps(outcome)}",
                      extra=dict(tool_result_metadata=metadata))


def write_atif_run_result(root, *trials):
    write_json(root / "result.json", {
        "id": RUN, "started_at": PHASE_START, "finished_at": END,
        "n_total_trials": len(trials), "stats": {"n_completed_trials": len(trials)},
    })


class ConvertATIFTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.parent = Path(directory.name)
        self.output = self.parent / "source"

    def invoke(self, mode, source, *options):
        return subprocess.run(
            [sys.executable, str(CONVERTER), mode, str(source), "--output-dir", str(self.output), *options],
            capture_output=True, text=True, check=False,
        )

    def assert_no_publication(self, converted, *reasons):
        self.assertNotEqual(converted.returncode, 0)
        for reason in reasons:
            self.assertIn(reason, converted.stderr)
        self.assertFalse(self.output.exists())
        self.assertEqual(list(self.parent.glob(".harbor-*")), [])

    def assert_rejects_standalone_step(self, step, name, *reasons):
        trial = write_atif_trial(self.parent, [step], name=name)
        for options in ((), ("--drop-response-check",)):
            with self.subTest(name=name, options=options):
                self.output = self.parent / f"source-{name}{'-unchecked' if options else ''}"
                self.assert_no_publication(self.invoke("--harbor-trial", trial, *options), *reasons)

    def test_codex_shell_image_diagnoses_only_proved_rejections(self):
        call_id = "shell-image"
        reason = "unsupported wrapper containing a shell and an image read"
        for label, layout in (
            ("no-display", dict(detail="high", output=None)),
            ("compact", dict(quoted=False, join=" ")),
            ("lines", {}),
            ("empty-display", dict(binding="im", output="")),
        ):
            with self.subTest(layout=label):
                root = self.parent / label
                step = atif_shell_image_step(call_id, **layout)
                trial = write_atif_image_trial(root, [step], name="z-blocked")
                valid = write_atif_image_trial(root, [atif_image_step("valid", image_source(IMAGE_PATH))],
                                               name="a-valid")
                write_atif_run_result(root, valid, trial)
                blocker = f"trial {trial.name!r}: call {call_id}: {reason}\n"
                for mode, source, options in (
                    ("--harbor-trial", trial, ()),
                    ("--harbor-trial", trial, ("--drop-response-check",)),
                    ("--harbor-run", root, ("--drop-response-check",)),
                ):
                    with self.subTest(mode=mode, options=options):
                        converted = self.invoke(mode, source, *options)
                        self.assert_no_publication(converted)
                        self.assertEqual(converted.stderr, f"{source.name!r}: {blocker}")

        for label, change in (
            ("binding", lambda s, r, d: s["tool_calls"][0]["arguments"].update(
                input=d["raw_arguments"].replace("image(img.", "image(im."))),
            ("missing-item", lambda s, r, d: r.update(
                content=atif_shell_image_step(call_id, output=None)["observation"]["results"][0]["content"])),
            ("text-decoy", lambda s, r, d: r.update(content=r["content"].replace(
                "{'type': 'input_image', 'image_url': 'opaque sample, not image bytes', 'detail': 'high'}",
                repr(dict(type="input_text", text="{'type': 'input_image', 'image_url': 'opaque'}"))))),
            ("running", lambda s, r, d: r.update(content=RUNNING_OUTER_RECEIPT)),
            ("failed", lambda s, r, d: r.update(content=r["content"].replace("completed", "failed"))),
            ("missing-cache", lambda s, r, d: s["metrics"].pop("cached_tokens")),
            ("blank-turn", lambda s, r, d: s["extra"].update(codex_turn_id=" ")),
            ("repeat", lambda s, r, d: d.update(raw_arguments=d["raw_arguments"].removesuffix("\n"))),
        ):
            with self.subTest(label=label):
                step = atif_shell_image_step(call_id)
                result = step["observation"]["results"][0]
                details = step["extra"]["tool_call_details"][call_id]
                change(step, result, details)
                if label == "binding":
                    details["raw_arguments"] = step["tool_calls"][0]["arguments"]["input"]
                trial = write_atif_image_trial(self.parent, [step], name=label)
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                self.assert_no_publication(converted, f"call {call_id}: unsupported wrapper wait")
                self.assertNotIn(reason, converted.stderr)

        for label, step in (
            ("cross-product", atif_shell_image_step(call_id, binding="im", quoted=False, join=" ", output="")),
            ("wrong-display-content", atif_shell_image_step(call_id, output="")),
            ("wrong-version", atif_shell_image_step(call_id)),
        ):
            with self.subTest(label=label):
                trial = write_atif_trial(self.parent, [step], name=label, agent_name=CODEX_AGENT,
                                         agent_version=None if label == "wrong-version" else IMAGE_AGENT_VERSION)
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                self.assert_no_publication(converted, f"call {call_id}: unsupported wrapper wait")
                self.assertNotIn(reason, converted.stderr)

        earlier = atif_terminal_step("first", 'text("sample");', "")
        trial = write_atif_image_trial(self.parent, [earlier, atif_shell_image_step(call_id)], name="earlier")
        converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
        self.assert_no_publication(converted)
        self.assertEqual(converted.stderr,
                         "'earlier': trial 'earlier': call first: unsupported tool request or outcome\n")

    def test_codex_shell_image_keeps_syntax_blocker_for_failed_or_running_receipts(self):
        call_id = "mixed-shell"
        failed = repr([dict(type="input_text", text=text) for text in (FAILED_OUTER_HEADER, "sample diagnostic")])
        for label, receipt, wrong_binding in (
            ("mixed-failed", failed, False),
            ("mixed-failed-binding", failed, True),
            ("mixed-running", RUNNING_OUTER_RECEIPT, False),
        ):
            step = atif_shell_image_step(call_id, detail="high", output=None)
            if wrong_binding:
                arguments = step["tool_calls"][0]["arguments"]
                arguments["input"] = arguments["input"].replace("image(img.", "image(im.")
                step["extra"]["tool_call_details"][call_id]["raw_arguments"] = arguments["input"]
            step["observation"]["results"][0]["content"] = receipt
            self.assert_receipt_rejects_both_modes(
                label, [step], f"call {call_id}: unsupported wrapper\n",
                absent=(FAILED_OUTER_REASON, PLAN_LAYOUT_REASON, "containing a shell and an image read"))

    def test_codex_shell_image_rejects_raw_surrogates_in_receipt(self):
        call_id = "shell-image"
        text = "sample shell text"
        image = "opaque sample, not image bytes"
        for label, value, suffix, reason in (
            ("raw-image", image, "\ud800", "unsupported wrapper wait"),
            ("raw-text", text, "\udfff", "unsupported wrapper wait"),
            ("escaped-text", text, r"\u200b", "unsupported wrapper containing a shell and an image read"),
        ):
            root = self.parent / label
            step = atif_shell_image_step(call_id, output=text)
            result = step["observation"]["results"][0]
            result["content"] = result["content"].replace(value, value + suffix)
            trial = write_atif_image_trial(root, [step], name="z-blocked")
            valid = write_atif_image_trial(root, [atif_image_step("valid", image_source(IMAGE_PATH))], name="a-valid")
            write_atif_run_result(root, valid, trial)
            for mode, source in (("--harbor-trial", trial), ("--harbor-run", root)):
                with self.subTest(label=label, mode=mode):
                    converted = self.invoke(mode, source, "--drop-response-check")
                    self.assert_no_publication(converted)
                    self.assertEqual(converted.stderr, f"{source.name!r}: trial {trial.name!r}: call {call_id}: {reason}\n")

    def standalone_cli_inputs(self, name, steps):
        root = self.parent / name
        trial = write_atif_trial(root, steps, agent_name=CODEX_AGENT, agent_version=IMAGE_AGENT_VERSION)
        write_atif_run_result(root, trial)
        return (("--harbor-trial", trial), ("--harbor-run", root))

    def test_codex_standalone_diagnostics_do_not_publish(self):
        first, second, third = '{q:"Sample café"}', r'{q:"Sample \"note\""}', '{q:"Sample index"}'
        web_layouts = (
            ("compact", first, " ", "\n"),
            ("compact-eof", first, " ", ""),
            ("compact-pair", f"{first},{second}", " ", "\n"),
            ("compact-mixed", first + "," + second.replace("q:", '"q":'), " ", "\n"),
            ("lines-one-inline", f"\n  {first}\n", " ", "\n"),
            ("lines-one", f"\n  {first}\n", "\n", "\n"),
            ("lines-pair", f"\n  {first},\n  {second}\n", " ", "\n"),
            ("lines-triple", f"\n  {first},\n  {second},\n  {third}\n", "\n", "\n"),
        )
        web_reason = ("unsupported standalone web__run contract: "
                      "The linked display does not establish a sandbox effect or show that omission is safe.")
        variants = [
            (label, standalone_source("web__run", f'{{search_query:[{entries}],response_length:"short"}}', join, end),
             "Synthetic 'return' with café.", web_reason, True)
            for label, entries, join, end in web_layouts
        ]
        variants.append(("open", standalone_source("web__run", '{open:[{ref_id:"sample"}],response_length:"short"}'),
                         "Synthetic open return.", web_reason, True))

        first, second, third, fourth, fifth = (
            '{step:"Write sample",status:"completed"}', '{step:"Read sample",status:"completed"}',
            '{step:"Check sample",status:"in_progress"}', '{step:"Finish sample",status:"pending"}',
            '{step:"Review sample",status:"pending"}',
        )
        plan_layouts = (
            ("plan-lines", f"\n  {first},\n  {second},\n  {third}\n", "\n", "\n"),
            ("plan-lines-long", f"\n  {first},\n  {second},\n  {third},\n  {fourth},\n  {fifth}\n", "\n", "\n"),
            ("plan-lines-eof", f"\n  {first},\n  {second},\n  {third},\n  {fourth}\n", "\n", ""),
            ("plan-compact", f"{first},{second},{third}", "\n", "\n"),
            ("plan-compact-inline", f"{first},{second},{third}", " ", "\n"),
        )
        variants.extend(
            (f"{label}-{cached}", standalone_source("update_plan", standalone_plan(entries), join, end),
             "{}", "unsupported standalone update_plan binding layout", cached)
            for label, entries, join, end in plan_layouts for cached in (True, False)
        )
        add = json.dumps(f"*** Begin Patch\n*** Add File: {READ_PATH}\n+Sample note\n*** End Patch")
        delete = json.dumps(f"*** Begin Patch\n*** Delete File: {READ_PATH}\n*** End Patch\n")
        delete_reason = ("unsupported inline Delete File capture: The acknowledgement does not establish "
                         "file removal effects or what changes could remain after failure.")
        variants.extend((
            ("add-inline", standalone_source("apply_patch", add, " "), "{}", "unsupported inline Add File capture", True),
            ("add-lines", standalone_source("apply_patch", add), "{}", "unsupported inline Add File capture", True),
            ("delete", standalone_source("apply_patch", delete, end=""), "{}", delete_reason, True),
        ))
        for name, script, display, reason, cached in variants:
            call_id = f"fixture-{name}"
            step = atif_terminal_step(call_id, script, display)
            if not cached:
                del step["metrics"]["cached_tokens"]
            for mode, source in self.standalone_cli_inputs(name, [step]):
                for options in ((), ("--drop-response-check",)):
                    with self.subTest(name=name, mode=mode, options=options):
                        self.assert_no_publication(self.invoke(mode, source, *options), f"call {call_id}: {reason}")

    def test_codex_standalone_diagnostics_keep_earlier_run_blocker(self):
        blocker = atif_terminal_step("first-blocker", 'text("unproved");', "")
        later_id = "later-web"
        web = standalone_source("web__run", '{open:[{ref_id:"sample"}],response_length:"short"}')
        later = atif_terminal_step(later_id, web, "Sample")
        later.update(timestamp=LATER, step_id=blocker["step_id"] + 1)
        _, (mode, source) = self.standalone_cli_inputs("earlier-blocker", [blocker, later])
        for options in ((), ("--drop-response-check",)):
            with self.subTest(options=options):
                converted = self.invoke(mode, source, *options)
                self.assert_no_publication(converted, "call first-blocker: unsupported tool request or outcome")
                self.assertNotIn(f"call {later_id}:", converted.stderr)
                self.assertNotIn("unsupported standalone web__run contract", converted.stderr)

    def test_codex_standalone_diagnostics_require_exact_layout_and_evidence(self):
        call_id = "fixture-unproved"
        generic = "unsupported tool request or outcome"
        query = '{search_query:[{q:"Sample"}],response_length:"short"}'
        web = standalone_source("web__run", query, " ")
        plan_entry = '{step:"Sample",status:"pending"}'
        plan = standalone_source("update_plan", standalone_plan(",".join((plan_entry, plan_entry, plan_entry))))
        add = f"*** Begin Patch\n*** Add File: {READ_PATH}\n+Sample\n*** End Patch"
        delete = f"*** Begin Patch\n*** Delete File: {READ_PATH}\n*** End Patch\n"
        request_limit = 1 << 20
        oversized_query = "é" * (request_limit // len("é".encode()))
        header_limit = 256
        scripts = (
            ("computed-query", web.replace('"Sample"', '"Sam" + "ple"'), "Sample"),
            ("computed-reference", standalone_source("web__run", '{open:[{ref_id:sample}],response_length:"short"}'),
             "Sample"),
            ("duplicate-key", web.replace('q:"Sample"', 'q:"Sample","q":"Other"'), "Sample"),
            ("unwitnessed-separator", standalone_source("web__run", query), "Sample"),
            ("tool-in-string", 'text("web__run");', "Sample"),
            ("multiple-tools", web.replace(f"tools.web__run({query})",
                                           f"Promise.all([tools.web__run({query}), tools.update_plan({{plan:[]}})])"),
             "Sample"),
            ("invalid-unicode", web.replace('"Sample"', r'"\ud800"'), "Sample"),
            ("oversized-source-bytes", web.replace("Sample", oversized_query), "Sample"),
            ("wrong-binding", web.replace("text(r)", "text(b)"), "Sample"),
            ("serialized-plan", plan.replace("text(r)", "text(JSON.stringify(r))"), "{}"),
            ("unknown-status", plan.replace('"pending"', '"ready"'), "{}"),
            ("computed-patch", standalone_source("apply_patch", "samplePatch"), "{}"),
            ("unframed-patch", standalone_source("apply_patch", json.dumps(add.removeprefix("*** Begin Patch\n"))), "{}"),
            ("relative-add", standalone_source("apply_patch", json.dumps(add.replace(READ_PATH, "sample.txt"))), "{}"),
            ("add-decoded-lf", standalone_source("apply_patch", json.dumps(add + "\n")), "{}"),
            ("add-source-eof", standalone_source("apply_patch", json.dumps(add), end=""), "{}"),
            ("delete-decoded-eof",
             standalone_source("apply_patch", json.dumps(delete.removesuffix("\n")), end=""), "{}"),
            ("delete-source-lf", standalone_source("apply_patch", json.dumps(delete)), "{}"),
            ("delete-nul", standalone_source("apply_patch", json.dumps(delete.replace(READ_PATH, READ_PATH + "\0")), end=""),
             "{}"),
            ("delete-cr", standalone_source("apply_patch", json.dumps(delete.replace(READ_PATH, READ_PATH + "\rmid")),
                                            end=""), "{}"),
            ("second-delete", standalone_source("apply_patch",
                                                json.dumps(delete.replace("*** End Patch", "*** Delete File: /sample\n"
                                                                        "*** End Patch")), end=""), "{}"),
        )
        cases = [(name, atif_terminal_step(call_id, script, display), f"call {call_id}: {generic}")
                 for name, script, display in scripts]
        for name, mutate, reason in (
            ("wrong-link", lambda s, q, r, d: r.update(source_call_id="other"), "call other: observation has no request"),
            ("extra-result", lambda s, q, r, d: s["observation"]["results"].append(r),
             f"call {call_id}: duplicate observation"),
            ("wrong-detail-link", lambda s, q, r, d: s["extra"]["tool_call_details"].update(other=d), None),
            ("wrong-repeat", lambda s, q, r, d: d.update(raw_arguments=web.removesuffix("\n")), None),
            ("wrong-status", lambda s, q, r, d: d.update(status="running"), None),
            ("open-step-metadata", lambda s, q, r, d: s.update(hook={}), None),
            ("missing-web-counter", lambda s, q, r, d: s["metrics"].pop("cached_tokens"), None),
            ("unknown-request", lambda s, q, r, d: q.update(extra={}), None),
            ("unknown-result", lambda s, q, r, d: r.update(extra={}), None),
            ("failed-header", lambda s, q, r, d: r.update(content=r["content"].replace("completed", "failed")), None),
            ("running-header", lambda s, q, r, d: r.update(content=RUNNING_OUTER_RECEIPT), None),
            ("oversized-header", lambda s, q, r, d: r.update(content=r["content"].replace("0.1", "9" * header_limit)),
             None),
            ("duplicate-receipt-key", lambda s, q, r, d: r.update(content=r["content"].replace(
                "'text': 'Sample'", "'text': 'Other', 'text': 'Sample'")), None),
        ):
            step = atif_terminal_step(call_id, web, "Sample")
            mutate(step, step["tool_calls"][0], step["observation"]["results"][0],
                   step["extra"]["tool_call_details"][call_id])
            cases.append((name, step, reason or f"call {call_id}: {generic}"))
        for name, script, displays in (
            ("empty-web", web, ("",)),
            ("invalid-web-display", web, ("\ud800",)),
            ("missing-display", web, ()),
            ("extra-display", web, ("Sample", "Extra")),
            ("wrong-plan-ack", plan, ("null",)),
            ("wrong-patch-ack", standalone_source("apply_patch", json.dumps(add)), ("{ }",)),
        ):
            cases.append((name, atif_terminal_step(call_id, script, *displays), f"call {call_id}: {generic}"))

        for name, step, reason in cases:
            for mode, source in self.standalone_cli_inputs(name, [step]):
                with self.subTest(name=name, mode=mode):
                    self.assert_no_publication(self.invoke(mode, source, "--drop-response-check"), reason)

    def test_codex_standalone_diagnostics_require_matching_version_and_keep_admission(self):
        add = f"*** Begin Patch\n*** Add File: {READ_PATH}\n+Sample\n*** End Patch"
        update = f"*** Begin Patch\n*** Update File: {READ_PATH}\n@@\n-Sample\n+Sample note\n*** End Patch"
        steps = [
            atif_plan_step("baseline-plan"),
            atif_plan_step("explained-plan", EXPLAINED_PLAN_INPUT.replace("const p", "const r").replace("text(p)", "text(r)")),
            atif_add_capture_step("bound-add", add, ADD_CAPTURE_TAILS["same-line"]),
            atif_alternate_update_step("inline-update", UPDATE_WRAPPERS["inline"].format(json.dumps(update))),
            atif_image_step("image", image_source(IMAGE_PATH)),
        ]
        for mode, source in self.standalone_cli_inputs("controls", steps):
            with self.subTest(mode=mode):
                self.output = self.parent / f"controls-{mode}"
                converted = self.invoke(mode, source, "--drop-response-check")
                self.assertEqual(converted.returncode, 0, converted.stderr)
                log = self.output / TRIAL / "bridge" / "tool-calls.jsonl"
                rows = [json.loads(row) for row in log.read_bytes().splitlines()]
                self.assertEqual([(row["tool_call_id"], row["operation_class"]) for row in rows],
                                 [("bound-add", "add"), ("inline-update", "update"), ("image", "read")])

        call_id = "fixture-unsupported-version"
        web = standalone_source("web__run", '{open:[{ref_id:"sample"}],response_length:"short"}')
        steps = [atif_terminal_step(call_id, web, "Sample")]
        for mode, source in self.standalone_cli_inputs("wrong-version", steps):
            trial = source if mode == "--harbor-trial" else source / TRIAL
            path = trial / "agent" / "trajectory.json"
            trajectory = json.loads(path.read_bytes())
            trajectory["agent"]["version"] = "unsupported"
            write_json(path, trajectory)
            self.output = self.parent / f"wrong-version-{mode}"
            self.assert_no_publication(self.invoke(mode, source, "--drop-response-check"),
                                       f"call {call_id}: unsupported tool request or outcome")

    def test_codex_mapped_image_receipt_explains_unproved_wrapper(self):
        expanded_count, compact_count, each_count = 8, 4, 11
        absolute_expanded = [f"/fixture/page-{index}.png" for index in range(expanded_count)]
        absolute_compact = absolute_expanded[:compact_count]
        relative_each = [f"page-{index}.png" for index in range(each_count)]
        relative_affixed = ["cover.png", "blue.png", "green.png", "red.png", "back.png"]
        for label, script, paths in (
            ("expanded", "const paths = [\n  " + ",\n  ".join(map(json.dumps, absolute_expanded)) + '\n];\n'
             'const rs = await Promise.all(paths.map(path => tools.view_image({path, detail:"high"})));\n'
             'for (let i=0;i<rs.length;i++) {\n  text(paths[i]);\n  image(rs[i].image_url);\n}',
             absolute_expanded),
            ("compact", "const paths=[\n  " + ",\n  ".join(map(json.dumps, absolute_compact)) + '\n];\n'
             'const rs=await Promise.all(paths.map(p=>tools.view_image({path:p,detail:"high"})));\n'
             'for(let i=0;i<rs.length;i++){text(paths[i]); image(rs[i].image_url);}\n',
             absolute_compact),
            ("each", "const names = [" + ",".join(map(json.dumps, relative_each)) + '];\n'
             'const rs = await Promise.all(names.map(name => tools.view_image({path:"/fixture/"+name,detail:"high"})));\n'
             'rs.forEach((r,i)=>{ text(names[i]); image(r.image_url); });\n', relative_each),
            ("affixed", "const files = [" + ",".join(map(json.dumps, relative_affixed)) + '];\n'
             'const rs = await Promise.all(files.map(path => tools.view_image({path:"/fixture/"+path,detail:"high"})));\n'
             'for (let i=0;i<rs.length;i++) { text("Fixture ("+files[i]+")"); image(rs[i].image_url); }\n',
             [f"Fixture ({path})" for path in relative_affixed]),
        ):
            call_id = "mapped-image"
            reason = "image_literal_wrapper_unproved"
            header = dict(type="input_text", text=FAILED_OUTER_HEADER.replace("failed", "completed"))
            image = dict(type="input_image", image_url="opaque fixture", detail="high")
            pair_width = len(("label", "image"))
            pairs = [item for path in paths for item in (dict(type="input_text", text=path), image)]
            first_pair = pairs[:pair_width]
            step = atif_running_outer_step(call_id, script, repr([header, *pairs]))
            self.assert_receipt_rejects_both_modes(label, [step], f"call {call_id}: {reason}:")
            step["extra"]["tool_call_details"][call_id]["raw_arguments"] += "\n"
            self.assert_receipt_rejects_both_modes(
                f"{label}-repeat", [step], f"call {call_id}: unsupported tool request or outcome", absent=(reason,),
            )

            for variant, source, items in (
                ("clipped", script, pairs[:-pair_width]),
                ("image-first", script, [*reversed(first_pair), *pairs[pair_width:]]),
                ("wrong-label", script, [dict(first_pair[0], text="wrong label"), image, *pairs[pair_width:]]),
                ("extra-pair", script, [*pairs, *first_pair]),
                ("image-in-text", script,
                 [first_pair[0], dict(type="input_text", text=repr(image)), *pairs[pair_width:]]),
                ("computed-array", script.replace("[", '["fixture" + ', 1), pairs),
                ("wrong-result-binding", script.replace("image(rs[", "image(other[").replace("image(r.", "image(other."),
                 pairs),
                ("wrong-map-binding", script.replace("{path,", "{other,").replace("path:p,", "path:other,")
                 .replace('"/fixture/"+name', '"/fixture/"+other').replace('"/fixture/"+path', '"/fixture/"+other'),
                 pairs),
                ("wrong-eof", script.removesuffix("\n") if script.endswith("\n") else script + "\n", pairs),
                ("extra-call", script + '\ntext("fixture");', pairs),
            ):
                step = atif_running_outer_step(call_id, source, repr([header, *items]))
                self.assert_receipt_rejects_both_modes(
                    f"{label}-{variant}", [step], f"call {call_id}: unsupported tool request or outcome",
                    absent=(reason,),
                )

    def test_codex_image_read_exports_only_live_read_requests(self):
        layouts = (
            ("r", " ", " ", "\n", ("original",)),
            ("r", " ", "\n", "\n", ("original",)),
            ("r", "", " ", "\n", ("original", "high")),
            ("r", "", "\n", "\n", ("original", "high")),
            ("r", "", "\n", "", ("original", "high")),
            ("img", "", "\n", "\n", ("original",)),
            ("a", "", "\n", "\n", ("original",)),
            ("b", "", "\n", "\n", ("original",)),
            ("im", "", "\n", "\n", ("original",)),
        )
        steps, expected = [], []
        for binding, comma, join, end, details in layouts:
            for detail in details:
                sequence = len(steps) + FIRST_STEP_ID
                call_id = f"fixture-image-{sequence}"
                path = f"{IMAGE_PATH}.{sequence}"
                at = START if not steps else LATER
                script = image_source(path, detail, binding, comma, join, end)
                step = atif_image_step(call_id, script, media="png" if detail == "original" else "jpeg")
                step.update(timestamp=at, step_id=sequence)
                if detail == "high":
                    del step["metrics"]["cached_tokens"]
                steps.append(step)
                expected.append(dict(operation_class="read", status="completed", path=path, max_bytes=0,
                                     run_id=RUN, task_id=TRIAL, sandbox_id=THREAD, sequence=sequence,
                                     tool_call_id=call_id, step_target_at=at, stdin_encoding="utf-8"))
        root = self.parent / "job"
        trial = write_atif_image_trial(root, codex_prelude() + steps)
        write_atif_run_result(root, trial)
        trajectory = trial / "agent" / "trajectory.json"
        original = trajectory.read_bytes()
        for mode, source in (("--harbor-trial", trial), ("--harbor-run", root)):
            with self.subTest(mode=mode):
                self.output = self.parent / mode.removeprefix("--")
                converted = self.invoke(mode, source, "--drop-response-check")
                self.assertEqual(converted.returncode, 0, converted.stderr)
                bridge = self.output / trial.name / "bridge"
                self.assertIs(json.loads((bridge / "runtime.json").read_bytes())["response_check"], False)
                self.assertEqual([json.loads(line) for line in (bridge / "tool-calls.jsonl").read_bytes().splitlines()],
                                 expected)
                for exported in self.output.rglob("*"):
                    if exported.is_file():
                        self.assertNotIn(IMAGE_TOKEN.encode(), exported.read_bytes())
                self.assertEqual(trajectory.read_bytes(), original)

    def test_codex_image_read_rejects_unproved_source_or_evidence(self):
        call_id = "fixture-image"
        script = image_source(IMAGE_PATH)
        bad_source = "unsupported tool request or outcome"
        for name, source, reason in (
            ("environment", script.replace(", detail:", ', environment_id:"other", detail:'), bad_source),
            ("computed-path", script.replace(f'"{IMAGE_PATH}"', '"fixture" + ".png"'), bad_source),
            ("escaped-path", image_source(r"/fixture\u002eimg"), bad_source),
            ("relative", image_source("fixture.png"), "invalid image read path"),
            ("root", image_source("/"), "invalid image read path"),
            ("not-normalized", image_source("/fixture/../sample.png"), "invalid image read path"),
            ("double-slash", image_source("//fixture.png"), "invalid image read path"),
            ("trailing-slash", image_source("/fixture.png/"), "invalid image read path"),
            ("second-effect", script + "image(r.image_url);\n", bad_source),
            ("different-consumer", script.replace("image(", "text("), bad_source),
            ("wrong-binding", script.replace("image(r.", "image(b."), bad_source),
            ("unwitnessed-detail-variant", image_source(IMAGE_PATH, "high"), "unsupported image read layout"),
            ("unwitnessed-spacing", image_source(IMAGE_PATH, end=""), "unsupported image read layout"),
        ):
            with self.subTest(name=name):
                self.output = self.parent / f"out-{name}"
                trial = write_atif_image_trial(self.parent, [atif_image_step(call_id, source)], name=name)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                           call_id, reason)

        content = atif_image_step(call_id, script)["observation"]["results"][0]["content"]
        envelope = "invalid image read completion envelope"
        for name, mutate, reason in (
            ("wrong-source", lambda s, q, r, d: s.update(source="user"), "image read step metadata"),
            ("hook", lambda s, q, r, d: s.update(hook={}), "image read step metadata"),
            ("count", lambda s, q, r, d: s.update(llm_call_count=True), "image read step metadata"),
            ("counter", lambda s, q, r, d: s["metrics"].update(cached_tokens=None), "image read step metadata"),
            ("message", lambda s, q, r, d: s.update(message="sample\0text"), "image read step metadata"),
            ("phase", lambda s, q, r, d: s.update(timestamp=BEFORE_PHASE), "timestamp is outside agent phase"),
            ("request-extra", lambda s, q, r, d: q.update(extra={}), "image read request or observation metadata"),
            ("observation-extra", lambda s, q, r, d: s["observation"].update(extra={}),
             "image read request or observation metadata"),
            ("result-extra", lambda s, q, r, d: r.update(extra={}), envelope),
            ("missing-result", lambda s, q, r, d: s["observation"]["results"].clear(), "missing observation"),
            ("extra-result", lambda s, q, r, d: s["observation"]["results"].append(r), "duplicate observation"),
            ("extra-request", lambda s, q, r, d: s["tool_calls"].append(dict(q, tool_call_id="sibling")),
             "image read request or observation metadata"),
            ("wrong-result-id", lambda s, q, r, d: r.update(source_call_id="other"), "observation has no request"),
            ("wrong-detail-id", lambda s, q, r, d: s["extra"]["tool_call_details"].update(other=d),
             "contradictory image read details"),
            ("blank-turn-id", lambda s, q, r, d: s["extra"].update(codex_turn_id=" "), "image read details"),
            ("wrong-repeated-input", lambda s, q, r, d: d.update(raw_arguments=script + "\n"), "image read details"),
            ("running-status", lambda s, q, r, d: d.update(status="running"), "image read details"),
            ("failed-status", lambda s, q, r, d: d.update(status="failed"), "image read details"),
        ):
            with self.subTest(name=name):
                self.output = self.parent / f"out-{name}"
                step = atif_image_step(call_id, script)
                mutate(step, step["tool_calls"][0], step["observation"]["results"][0],
                       step["extra"]["tool_call_details"][call_id])
                trial = write_atif_image_trial(self.parent, [step], name=name)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"), reason)

        for name, invalid in (
            ("running-envelope", content.replace("Script completed", "Script running")),
            ("failed-envelope", content.replace("Script completed", "Script failed")),
            ("wrong-wall-format", content.replace("12.3 seconds", "12.34 seconds")),
            ("text-receipt", PLAN_RESULT),
            ("wrong-reported-detail", content.replace("'high'", "'original'")),
            ("bad-media", content.replace("image/png", "image/webp")),
            ("empty-token", content.replace(IMAGE_TOKEN, "")),
            ("bad-alphabet", content.replace(IMAGE_TOKEN, "foo_")),
            ("bad-padding", content.replace(IMAGE_TOKEN, "A===")),
            ("bad-token-length", content.replace(IMAGE_TOKEN, "ABC")),
            ("effect-after-image", content[:-1] + ", {'type': 'input_text', 'text': 'extra'}]"),
        ):
            with self.subTest(name=name):
                self.output = self.parent / f"out-{name}"
                step = atif_image_step(call_id, script)
                step["observation"]["results"][0]["content"] = invalid
                trial = write_atif_image_trial(self.parent, [step], name=name)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"), envelope)

    def test_codex_image_read_keeps_checked_and_agent_boundaries(self):
        step = atif_image_step("fixture-image", image_source(IMAGE_PATH))
        codex = write_atif_image_trial(self.parent, [step], name="codex")
        claude = write_atif_trial(self.parent, [step], name="claude", agent_name="claude-code")
        self.assert_no_publication(self.invoke("--harbor-trial", codex), "image read response comparison evidence")
        self.assert_no_publication(self.invoke("--harbor-trial", claude, "--drop-response-check"),
                                   "unsupported tool request or outcome")

    def test_codex_image_read_requires_both_recorded_versions(self):
        step = atif_image_step("fixture-image", image_source(IMAGE_PATH))
        unsupported_version = "0.144.2"
        missing = object()
        for name, atif_version, harbor_version in (
            ("missing-atif", missing, IMAGE_AGENT_VERSION),
            ("missing-harbor", IMAGE_AGENT_VERSION, missing),
            ("null-atif", None, IMAGE_AGENT_VERSION),
            ("wrong-harbor-type", IMAGE_AGENT_VERSION, [IMAGE_AGENT_VERSION]),
            ("mismatched-versions", IMAGE_AGENT_VERSION, unsupported_version),
            ("unsupported-versions", unsupported_version, unsupported_version),
        ):
            root = self.parent / name
            trial = write_atif_image_trial(root, [step])
            write_atif_run_result(root, trial)
            for path, field, version in (
                (trial / "agent" / "trajectory.json", "agent", atif_version),
                (trial / "result.json", "agent_info", harbor_version),
            ):
                record = json.loads(path.read_bytes())
                if version is missing:
                    del record[field]["version"]
                else:
                    record[field]["version"] = version
                write_json(path, record)
            for mode, source in (("--harbor-trial", trial), ("--harbor-run", root)):
                with self.subTest(name=name, mode=mode):
                    self.output = self.parent / f"out-{name}-{mode}"
                    self.assert_no_publication(self.invoke(mode, source, "--drop-response-check"),
                                               "fixture-image", "unsupported image read agent version")

    def test_codex_image_read_path_limits(self):
        component_limit = 255
        byte_pair = "é"
        wide_component = byte_pair * (component_limit // len(byte_pair.encode()))
        for name, path, accepted in (
            ("component-limit", f"/fixture assets /{wide_component}a", True),
            ("too-wide", f"/fixture/{wide_component}{byte_pair}", False),
            ("del", "/fixture/\x7fimage.png", False),
            ("leading-space", f" {IMAGE_PATH}", False),
            ("trailing-space", f"{IMAGE_PATH}\u00a0", False),
        ):
            root = self.parent / name
            trial = write_atif_image_trial(root, [atif_image_step("fixture-image", image_source(path))])
            write_atif_run_result(root, trial)
            for mode, source in (("--harbor-trial", trial), ("--harbor-run", root)):
                with self.subTest(name=name, mode=mode):
                    self.output = self.parent / f"out-{name}-{mode}"
                    converted = self.invoke(mode, source, "--drop-response-check")
                    if accepted:
                        self.assertEqual(converted.returncode, 0, converted.stderr)
                        log = self.output / trial.name / "bridge" / "tool-calls.jsonl"
                        self.assertEqual(json.loads(log.read_bytes())["path"], path)
                    else:
                        self.assert_no_publication(converted, "invalid image read path")

    def test_codex_image_read_receipt_size(self):
        kib = 1 << 10
        mib = kib * kib
        near_four_mib = 4 * mib - kib
        receipt_limit = 64 * mib
        quartet = "AbCd"
        for name, body_bytes, accepted in (
            ("near-four-mib", near_four_mib, True),
            ("above-cap", receipt_limit, False),  # The receipt also contains the envelope.
        ):
            root = self.parent / name
            step = atif_image_step("fixture-image", image_source(IMAGE_PATH), token=quartet * (body_bytes // len(quartet)))
            trial = write_atif_image_trial(root, [step])
            del step
            write_atif_run_result(root, trial)
            for mode, source in (("--harbor-trial", trial), ("--harbor-run", root)):
                with self.subTest(name=name, mode=mode):
                    self.output = self.parent / f"out-{name}-{mode}"
                    converted = self.invoke(mode, source, "--drop-response-check")
                    if accepted:
                        self.assertEqual(converted.returncode, 0, converted.stderr)
                        for path in self.output.rglob("*"):
                            if path.is_file():
                                self.assertNotIn(quartet.encode(), path.read_bytes())
                    else:
                        self.assert_no_publication(converted, "invalid image read completion envelope")

    def test_codex_prelude_preserves_export_and_call_order(self):
        first, later = "first-exec", "later-exec"
        calls = [
            atif_terminal_step(first, WRAPPER_NO_WAIT, ""),
            dict(atif_terminal_step(later, WRAPPER_NO_WAIT, ""), timestamp=LATER, step_id=FIRST_STEP_ID + 1),
        ]
        exports = []
        for label, prefix in (("without-prelude", []), ("with-prelude", codex_prelude())):
            trial = write_atif_trial(self.parent / label, prefix + calls, agent_name=CODEX_AGENT)
            source = trial / "agent" / "trajectory.json"
            original = source.read_bytes()
            self.output = self.parent / f"source-{label}"
            converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
            self.assertEqual(converted.returncode, 0, converted.stderr)
            self.assertEqual(source.read_bytes(), original)
            exports.append({path.relative_to(self.output): path.read_bytes()
                            for path in self.output.rglob("*") if path.is_file()})
        self.assertEqual(*exports)
        log = exports[0][Path(TRIAL, "bridge", "tool-calls.jsonl")]
        records = [json.loads(line) for line in log.splitlines()]
        self.assertEqual([(record["tool_call_id"], record["step_target_at"]) for record in records],
                         [(first, START), (later, LATER)])

    def test_codex_prelude_keeps_phase_checks_and_atomic_publication(self):
        root = self.parent / "harbor-job"
        wrapper = atif_terminal_step("wrapper", WRAPPER_NO_WAIT, "")
        valid = write_atif_trial(root, [wrapper], name="a-valid", agent_name=CODEX_AGENT)
        system, user, _ = codex_prelude()
        plan = atif_plan_step("plan")
        for label, agent_name, steps in (
            ("early-call", CODEX_AGENT, [system, dict(wrapper, **user)]),
            ("early-omitted-call", CODEX_AGENT, [system, dict(plan, **user), wrapper]),
            ("early-observation", CODEX_AGENT, [system, dict(user, observation=plan["observation"]), wrapper]),
            ("early-operation", CODEX_AGENT, [system, dict(user, extra=plan["extra"]), wrapper]),
            ("early-later-step", CODEX_AGENT, [system, wrapper, user]),
            ("late-step", CODEX_AGENT, [system, wrapper, dict(user, timestamp=AFTER_PHASE)]),
            ("other-agent", ALTERNATE_AGENT, [system, wrapper]),
        ):
            with self.subTest(label=label):
                trial = write_atif_trial(root, steps, name=f"z-{label}", agent_name=agent_name)
                write_atif_run_result(root, valid, trial)
                converted = self.invoke("--harbor-run", root, "--drop-response-check")
                shutil.rmtree(trial)
                self.assert_no_publication(converted, trial.name, "step timestamp is outside agent phase")

    def test_codex_prelude_with_invalid_step_id_does_not_publish(self):
        system, user, _ = codex_prelude()
        wrapper = atif_wrapper_step("wrapper", WRAPPER_NO_WAIT, "")
        for label, step_id in (("object", {"id": FIRST_STEP_ID}), ("boolean", True)):
            with self.subTest(label=label):
                steps = [system, dict(user, step_id=step_id), wrapper]
                trial = write_atif_trial(self.parent, steps, name=label, agent_name=CODEX_AGENT)
                self.output = self.parent / f"source-{label}"
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                self.assert_no_publication(converted, label, "step timestamp is outside agent phase")

    def test_confirmed_refusals_produce_a_private_empty_log(self):
        edit_id = "call-edit"
        second_id = "call-edit-next"
        steps = [
            atif_step([atif_edit(edit_id), atif_edit(second_id)],
                      [atif_refusal(second_id), atif_refusal(edit_id)], timestamp=START),
        ]
        trial = write_atif_trial(self.parent, steps)
        converted = self.invoke("--harbor-trial", trial)
        self.assertEqual(converted.returncode, 0, converted.stderr)
        bridge = self.output / TRIAL / "bridge"
        runtime = json.loads((bridge / "runtime.json").read_bytes())
        log = (bridge / "tool-calls.jsonl").read_bytes()
        self.assertEqual(log, b"")
        self.assertEqual(runtime, {
            "schema_version": 2, "replay_ready": True, "origin_type": "harbor",
            "run_id": RUN, "occurrence_id": TRIAL, "task_id": "task",
            "benchmark_type": "terminalbench2", "SandboxID": THREAD,
            "agent_started_at": PHASE_START, "harness_completed_at": END,
            "response_check": True, "tool_calls_bytes": len(log),
            "tool_calls_sha256": hashlib.sha256(log).hexdigest(), "task_package_digest": DIGEST,
        })
        self.assertEqual(json.loads((self.output / "run-result.json").read_bytes()),
                         {"run_id": RUN, "tasks": [{"task_id": TRIAL,
                                                   "evaluation": {"reward": 0, "status": "succeeded"}}]})
        for directory in (self.output, bridge.parent, bridge):
            self.assertEqual(stat.S_IMODE(directory.stat().st_mode), PRIVATE_DIR)
        for file in (self.output / "run-result.json", bridge / "runtime.json", bridge / "tool-calls.jsonl"):
            self.assertEqual(stat.S_IMODE(file.stat().st_mode), PRIVATE_FILE)

    def test_cross_step_observations_are_rejected_in_both_directions(self):
        call_id = "call-edit"
        request = atif_step([atif_edit(call_id)], [])
        observation = atif_step([], [atif_refusal(call_id)])
        for name, steps in (("before", [observation, request]), ("after", [request, observation])):
            with self.subTest(name=name):
                self.output = self.parent / f"source-{name}"
                trial = write_atif_trial(self.parent, steps, name=f"{TRIAL}-{name}")
                self.assert_no_publication(self.invoke("--harbor-trial", trial),
                                           trial.name, call_id, "different step")

    def test_refusal_metadata_conflicts_fail_in_both_response_modes(self):
        call_id = "call-edit"
        call = atif_edit(call_id)
        result = atif_refusal(call_id)
        raw = {"tool_use_id": call_id, "is_error": True, "type": "tool_use",
               "content": EDIT_REFUSAL.partition("\n\n")[0]}
        for name, request, observation, reason in (
            ("request-name", dict(call, extra={"tool_use_name": "Bash"}), result, "tool_use_name contradicts"),
            ("result-name", call, dict(result, extra=dict(result["extra"], tool_use_name="Bash")),
             "tool_use_name contradicts"),
            ("arguments", dict(call, extra={"raw_arguments": dict(call["arguments"], old_string="else")}),
             result, "raw_arguments contradict"),
            ("result-type", call, dict(result, extra=dict(
                result["extra"], tool_result_metadata={"raw_tool_result": raw})), "raw_tool_result.type"),
        ):
            trial = write_atif_trial(self.parent, [atif_step([request], [observation])], name=f"{TRIAL}-{name}")
            for options in ((), ("--drop-response-check",)):
                with self.subTest(name=name, options=options):
                    self.output = self.parent / f"source-{name}{'-unchecked' if options else ''}"
                    self.assert_no_publication(self.invoke("--harbor-trial", trial, *options),
                                               trial.name, call_id, reason)

    def test_unchecked_run_still_requires_unambiguous_linked_outcomes(self):
        root = self.parent / "harbor-job"
        valid = write_atif_trial(root, [], name="a-valid")
        call_id = "call-edit"
        request = atif_edit(call_id)
        refusal = atif_refusal(call_id)
        wrong_id = "call-other"
        for name, calls, results, label, reason in (
            ("missing", [request], [], call_id, "missing observation"),
            ("duplicate-request", [request, request], [refusal], call_id, "duplicate tool request"),
            ("duplicate-result", [request], [refusal, refusal], call_id, "duplicate observation"),
            ("unmatched", [request], [atif_refusal(wrong_id)], wrong_id, "observation has no request"),
            ("generic", [request], [dict(refusal, content="Cannot edit")], call_id, "unsupported tool"),
            ("conflict", [request], [dict(refusal, extra={"tool_result_is_error": False})],
             call_id, "unsupported tool"),
            ("nested-conflict", [request], [dict(refusal, extra=dict(
                refusal["extra"], tool_result_metadata={"is_error": False},
            ))], call_id, "contradictory Edit refusal"),
            ("unknown", [dict(request, function_name="Other")], [refusal], call_id, "unsupported tool"),
        ):
            with self.subTest(name=name):
                trial = write_atif_trial(root, [{"tool_calls": calls, "observation": {"results": results}}],
                                         name=f"z-invalid-{name}")
                write_atif_run_result(root, valid, trial)
                converted = self.invoke("--harbor-run", root, "--drop-response-check")
                self.assert_no_publication(converted, trial.name, f"call {label}: {reason}")
                shutil.rmtree(trial)
        write_atif_run_result(root, valid)
        converted = self.invoke("--harbor-run", root, "--drop-response-check")
        self.assertEqual(converted.returncode, 0, converted.stderr)
        runtime = self.output / valid.name / "bridge" / "runtime.json"
        self.assertIs(json.loads(runtime.read_bytes())["response_check"], False)

    def test_bash_requires_comparison_fields_in_checked_mode(self):
        call_id = "call-bash"
        for error, field in ((False, "exit_code"), (True, "harbor_output")):
            with self.subTest(error=error):
                steps = [atif_step([atif_bash(call_id)], [atif_bash_result(call_id, error=error)])]
                trial = write_atif_trial(self.parent, steps, name=f"{TRIAL}-{field}")
                self.assert_no_publication(self.invoke("--harbor-trial", trial),
                                           trial.name, f"call {call_id}: missing {field} comparison evidence",
                                           "--drop-response-check")

    def test_bash_approval_refusal_without_retry_produces_no_calls(self):
        call_id = "bash-refused"
        call = dict(atif_bash(call_id), arguments=dict(command=BASH_APPROVAL_COMMAND))
        for name, content in (("list", BASH_APPROVAL_RECEIPT), ("rm", BASH_RM_REFUSAL),
                              ("rmdir", BASH_RMDIR_REFUSAL)):
            steps = [atif_step([call], [atif_bash_refusal(call_id, content)], timestamp=START)]
            trial = write_atif_trial(self.parent, steps, name=f"{TRIAL}-{name}")
            for checked, options in ((True, ()), (False, ("--drop-response-check",))):
                with self.subTest(name=name, checked=checked):
                    self.output = self.parent / f"source-{name}-{checked}"
                    converted = self.invoke("--harbor-trial", trial, *options)
                    self.assertEqual(converted.returncode, 0, converted.stderr)
                    bridge = self.output / trial.name / "bridge"
                    self.assertEqual((bridge / "tool-calls.jsonl").read_bytes(), b"")
                    self.assertIs(json.loads((bridge / "runtime.json").read_bytes())["response_check"], checked)

    def test_bash_approval_retry_uses_its_own_dispatch_evidence(self):
        call_id, retry_id = "bash-refused", "bash-retry"
        call = dict(atif_bash(call_id), arguments=dict(command=BASH_APPROVAL_COMMAND))
        retry = dict(atif_bash(retry_id), arguments=dict(command=BASH_APPROVAL_OPERATION))
        retry_output = "hello"
        steps = [
            atif_step([call], [atif_bash_refusal(call_id)], timestamp=START),
            atif_step([retry], [atif_bash_result(retry_id, output=retry_output)], timestamp=LATER),
        ]
        trial = write_atif_trial(self.parent, steps)
        self.assert_no_publication(self.invoke("--harbor-trial", trial), retry_id,
                                   "missing exit_code comparison evidence")
        converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
        self.assertEqual(converted.returncode, 0, converted.stderr)
        record = json.loads((self.output / trial.name / "bridge" / "tool-calls.jsonl").read_bytes())
        self.assertEqual(record["operation_class"], "exec")
        self.assertEqual(record["tool_call_id"], retry_id)
        self.assertEqual(record["argv"], ["/bin/bash", "-c", BASH_APPROVAL_OPERATION])
        self.assertEqual(record["harbor_output"], retry_output)
        self.assertEqual(record["step_target_at"], LATER)

    def test_bash_approval_refusal_requires_agreeing_raw_evidence(self):
        call_id = "bash-refused"
        call = dict(atif_bash(call_id), arguments=dict(command=BASH_APPROVAL_COMMAND))
        for name, content, metadata_fields, raw_fields in (
            ("wrong-raw-id", BASH_APPROVAL_RECEIPT, {}, {"tool_use_id": "different-call"}),
            ("not-an-error", BASH_APPROVAL_RECEIPT, {}, {"is_error": False}),
            ("nested-conflict", BASH_APPROVAL_RECEIPT, {"is_error": False}, {}),
            ("generic-raw-error", "Bash failed", {}, {}),
            ("empty-list", BASH_APPROVAL_HEADER + "\n \t", {}, {}),
            ("dispatched", BASH_APPROVAL_RECEIPT,
             {"tool_use_result": dict(stdout=OUTPUT, stderr="", interrupted=False)}, {}),
            ("explicit-unlinked", BASH_RM_REFUSAL, {}, {"tool_use_id": "different-call"}),
            ("explicit-flag-conflict", BASH_RMDIR_REFUSAL, {"is_error": False}, {}),
            ("explicit-dispatched", BASH_RM_REFUSAL,
             {"tool_use_result": dict(stdout=OUTPUT, stderr="", interrupted=False)}, {}),
            ("sentence-only", BASH_EXPLICIT_APPROVAL, {}, {}),
            ("wrong-heading", "Bash failed\n\n" + BASH_EXPLICIT_APPROVAL, {}, {}),
            ("short-receipt", f"Dangerous rm operation detected\n\n{BASH_EXPLICIT_APPROVAL}", {}, {}),
            ("missing-explanation", BASH_RM_REFUSAL.replace(BASH_APPROVAL_EXPLANATION, BASH_EXPLICIT_APPROVAL), {}, {}),
            ("empty-target", BASH_RM_REFUSAL.replace(BASH_APPROVAL_TARGET, ""), {}, {}),
            ("unquoted-target", BASH_RM_REFUSAL.replace(f"'{BASH_APPROVAL_TARGET}'", BASH_APPROVAL_TARGET), {}, {}),
            ("multiline-target", BASH_RM_REFUSAL.replace(BASH_APPROVAL_TARGET, "/example/\ndummy"), {}, {}),
            ("line-separator-target", BASH_RM_REFUSAL.replace(BASH_APPROVAL_TARGET, "/example/\u2028dummy"), {}, {}),
            ("nul-target", BASH_RM_REFUSAL.replace(BASH_APPROVAL_TARGET, "/example/\0dummy"), {}, {}),
            ("surrogate-target", BASH_RMDIR_REFUSAL.replace(BASH_APPROVAL_TARGET, "/example/\ud800dummy"), {}, {}),
            ("extra-prefix", "Additional text\n" + BASH_RM_REFUSAL, {}, {}),
            ("extra-text", BASH_RM_REFUSAL + "\nAdditional text", {}, {}),
        ):
            result = atif_bash_refusal(call_id, content)
            metadata = result["extra"]["tool_result_metadata"]
            metadata.update(metadata_fields)
            metadata["raw_tool_result"].update(raw_fields)
            result["content"] = BASH_RM_REFUSAL
            trial = write_atif_trial(self.parent, [atif_step([call], [result])], name=f"{TRIAL}-{name}")
            for checked, options in ((True, ()), (False, ("--drop-response-check",))):
                with self.subTest(name=name, checked=checked):
                    self.output = self.parent / f"source-{name}-{checked}"
                    self.assert_no_publication(self.invoke("--harbor-trial", trial, *options), trial.name, call_id)

    def test_bash_approval_text_in_process_output_is_not_a_refusal(self):
        call_id = "bash-dispatched"
        output = BASH_RM_REFUSAL
        trial = write_atif_trial(self.parent, [
            atif_step([atif_bash(call_id)], [atif_bash_result(call_id, output=output)]),
        ])
        self.assert_no_publication(self.invoke("--harbor-trial", trial), call_id, "missing exit_code comparison")
        converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
        self.assertEqual(converted.returncode, 0, converted.stderr)
        record = json.loads((self.output / trial.name / "bridge" / "tool-calls.jsonl").read_bytes())
        self.assertEqual((record["tool_call_id"], record["harbor_output"]), (call_id, output))

    def test_bash_nonzero_exit_with_explicit_approval_text_is_dispatched(self):
        call_id = "bash-dispatched"
        trial = write_atif_trial(self.parent, [
            atif_step([atif_bash(call_id)], [atif_bash_result(call_id, error=True, output=BASH_RM_REFUSAL)]),
        ])
        self.assert_no_publication(self.invoke("--harbor-trial", trial), call_id, "missing harbor_output comparison")
        converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
        self.assertEqual(converted.returncode, 0, converted.stderr)
        record = json.loads((self.output / trial.name / "bridge" / "tool-calls.jsonl").read_bytes())
        self.assertEqual(record["tool_call_id"], call_id)
        self.assertEqual(record["operation_class"], "exec")
        self.assertEqual(record["exit_code"], NONZERO)

    def test_new_linked_refusals_are_omitted_in_both_modes(self):
        for call_id, (name, arguments, content) in new_refusal_fixtures().items():
            call, result = atif_linked_refusal(call_id, name, arguments, content)
            trial = write_atif_trial(self.parent, [atif_step([call], [result])], name=f"{TRIAL}-{call_id}")
            for checked, options in ((True, ()), (False, ("--drop-response-check",))):
                with self.subTest(call=call_id, checked=checked):
                    self.output = self.parent / f"source-{call_id}-{checked}"
                    converted = self.invoke("--harbor-trial", trial, *options)
                    self.assertEqual(converted.returncode, 0, converted.stderr)
                    bridge = self.output / trial.name / "bridge"
                    self.assertEqual((bridge / "tool-calls.jsonl").read_bytes(), b"")
                    self.assertIs(json.loads((bridge / "runtime.json").read_bytes())["response_check"], checked)

    def test_new_refusal_evidence_must_agree(self):
        call_id = "singular"
        name, arguments, content = new_refusal_fixtures()[call_id]
        for label, part, key, fields in (
            ("wrong-name", "request", "tool_use_name", {"tool_use_name": "Other"}),
            ("no-name", "request", "tool_use_name", {}),
            ("wrong-arguments", "request", "raw_arguments", {"raw_arguments": dict(arguments, command=SCRIPT)}),
            ("no-arguments", "request", "raw_arguments", {}),
            ("wrong-outer", "result", "content", {"content": content}),
            ("no-outer", "result", "content", {}),
            ("outer-execution", "result", "executed", {"executed": True}),
            ("wrong-link", "raw", "tool_use_id", {"tool_use_id": "different-call"}),
            ("no-link", "raw", "tool_use_id", {}),
            ("wrong-type", "raw", "type", {"type": "other"}),
            ("no-type", "raw", "type", {}),
            ("outer-false", "extra", "tool_result_is_error", {"tool_result_is_error": False}),
            ("outer-missing", "extra", "tool_result_is_error", {}),
            ("metadata-false", "metadata", "is_error", {"is_error": False}),
            ("metadata-missing", "metadata", "is_error", {}),
            ("raw-false", "raw", "is_error", {"is_error": False}),
            ("raw-missing", "raw", "is_error", {}),
            ("structured-launch", "metadata", "tool_use_result",
             {"tool_use_result": {"backgroundTaskId": "fixture"}}),
        ):
            call, result = atif_linked_refusal(call_id, name, arguments, content)
            extra = result["extra"]
            metadata = extra["tool_result_metadata"]
            fields_at = dict(request=call["extra"], result=result, extra=extra, metadata=metadata,
                             raw=metadata["raw_tool_result"])[part]
            fields_at.pop(key, None)
            fields_at.update(fields)
            trial = write_atif_trial(self.parent, [atif_step([call], [result])], name=f"{TRIAL}-{label}")
            for options in ((), ("--drop-response-check",)):
                with self.subTest(label=label, options=options):
                    self.output = self.parent / f"source-{label}-{bool(options)}"
                    self.assert_no_publication(self.invoke("--harbor-trial", trial, *options), trial.name, call_id)

    def test_similar_receipts_do_not_omit_calls(self):
        fixtures = new_refusal_fixtures()
        for label, fixture, arguments, content in (
            ("stale-short", "stale-edit", {}, STALE_EDIT.removesuffix("</tool_use_error>")),
            ("sleep-zero", "sleep-guard", {}, SLEEP_GUARD.replace(f"sleep {SLEEP_DURATION}", "sleep 0")),
            ("sleep-multiline", "sleep-guard", {}, SLEEP_GUARD.replace(SLEEP_DISPLAY, "one\ntwo")),
            ("sleep-extra", "sleep-guard", {}, SLEEP_GUARD + "\nOther text"),
            ("sleep-background", "sleep-guard", {"run_in_background": False}, SLEEP_GUARD),
            ("singular-header", "singular", {}, SINGULAR_HEADER),
            ("singular-single-line", "singular", {}, SINGULAR_HEADER + SINGULAR_DISPLAY.splitlines()[0]),
            ("singular-unmatched", "singular", {}, SINGULAR_HEADER + "printf other\n  other.txt"),
            ("nul-request", "nul-rejection", {"command": SCRIPT}, NUL_ERROR),
            ("nul-receipt", "nul-rejection", {}, NUL_ERROR.replace("\0", r"\0")),
            ("nul-unquoted", "nul-rejection", {}, NUL_ERROR.removesuffix('"')),
            ("lookup-wrong-name", "lookup", {},
             "<tool_use_error>Error: No such tool available: Other</tool_use_error>"),
        ):
            name, base_arguments, _ = fixtures[fixture]
            call, result = atif_linked_refusal(label, name, base_arguments | arguments, content)
            trial = write_atif_trial(self.parent, [atif_step([call], [result])], name=f"{TRIAL}-{label}")
            for options in ((), ("--drop-response-check",)):
                with self.subTest(label=label, options=options):
                    self.assert_no_publication(self.invoke("--harbor-trial", trial, *options), trial.name, label)

    def test_new_refusal_does_not_omit_retry_or_approval_text_from_execution(self):
        call_id = "singular"
        name, arguments, content = new_refusal_fixtures()[call_id]
        refused, receipt = atif_linked_refusal(call_id, name, arguments, content)
        retry_id, nonzero_id = "retry", "nonzero"
        retry = dict(atif_bash(retry_id), arguments=arguments)
        steps = [
            atif_step([refused], [receipt], timestamp=START),
            atif_step([retry, atif_bash(nonzero_id)], [
                atif_bash_result(retry_id, output=content),
                atif_bash_result(nonzero_id, error=True, output=content),
            ], timestamp=LATER),
        ]
        trial = write_atif_trial(self.parent, steps)
        self.assert_no_publication(self.invoke("--harbor-trial", trial), retry_id, "missing exit_code comparison")
        converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
        self.assertEqual(converted.returncode, 0, converted.stderr)
        records = (self.output / trial.name / "bridge" / "tool-calls.jsonl").read_bytes().splitlines()
        retry_record, nonzero_record = map(json.loads, records)
        self.assertEqual((retry_record["tool_call_id"], retry_record["command"], retry_record["harbor_output"],
                          retry_record["step_target_at"]), (retry_id, arguments["command"], content, LATER))
        self.assertEqual((nonzero_record["tool_call_id"], nonzero_record["exit_code"]), (nonzero_id, NONZERO))

    def test_later_sleep_refusal_does_not_hide_a_background_launch(self):
        call_id = "sleep-guard"
        name, arguments, content = new_refusal_fixtures()[call_id]
        refused, receipt = atif_linked_refusal(call_id, name, arguments, content)
        launch_id = "launch"
        launch = atif_bash_result(launch_id)
        launch["extra"]["tool_result_metadata"]["tool_use_result"]["backgroundTaskId"] = "fixture"
        trial = write_atif_trial(self.parent, [
            atif_step([atif_bash(launch_id)], [launch], timestamp=START),
            atif_step([refused], [receipt], timestamp=LATER),
        ])
        for options in ((), ("--drop-response-check",)):
            with self.subTest(options=options):
                self.assert_no_publication(self.invoke("--harbor-trial", trial, *options), launch_id)

    def test_bash_return_interpretation_is_not_comparison_evidence(self):
        call_id = "call-bash"
        result = atif_bash_result(call_id)
        outcome = result["extra"]["tool_result_metadata"]["tool_use_result"]
        outcome["returnCodeInterpretation"] = BASH_RETURN_DESCRIPTION
        trial = write_atif_trial(self.parent, [atif_step([atif_bash(call_id)], [result])])

        with self.subTest(response_check=True):
            self.assert_no_publication(self.invoke("--harbor-trial", trial),
                                       trial.name, call_id, "missing exit_code comparison evidence")
        with self.subTest(response_check=False):
            converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
            self.assertEqual(converted.returncode, 0, converted.stderr)
            bridge = self.output / trial.name / "bridge"
            self.assertIs(json.loads((bridge / "runtime.json").read_bytes())["response_check"], False)
            record = json.loads((bridge / "tool-calls.jsonl").read_bytes())
            self.assertEqual(record["argv"], ["/bin/bash", "-c", SCRIPT])
            self.assertEqual(record["command"], SCRIPT)
            self.assertEqual(record["harbor_output"], OUTPUT)
            self.assertNotIn("exit_code", record)
            self.assertNotIn(BASH_RETURN_DESCRIPTION, json.dumps(record))

    def test_bash_rejects_invalid_return_interpretation_in_both_modes(self):
        call_id = "call-bash"
        result = atif_bash_result(call_id)
        outcome = result["extra"]["tool_result_metadata"]["tool_use_result"]
        for name, invalid in (("empty", ""), ("null", None), ("number", NONZERO),
                              ("boolean", True), ("object", {}), ("array", [])):
            outcome["returnCodeInterpretation"] = invalid
            trial = write_atif_trial(self.parent, [atif_step([atif_bash(call_id)], [result])],
                                     name=f"{TRIAL}-{name}")
            for options in ((), ("--drop-response-check",)):
                with self.subTest(name=name, options=options):
                    self.assert_no_publication(self.invoke("--harbor-trial", trial, *options),
                                               trial.name, call_id, "invalid Bash returnCodeInterpretation")

    def test_edit_checks_linked_structured_change(self):
        call_id = "call-edit"
        first_line = 1
        arguments = dict(file_path=READ_PATH, old_string="old", new_string="new", replace_all=False)
        before, after = "prefix\nold\n", "prefix\nnew\n"
        hunk = dict(oldStart=first_line, newStart=first_line,
                    oldLines=before.count("\n"), newLines=after.count("\n"),
                    lines=[" prefix", "-old", "+new"])
        call, observation = atif_edit_success(call_id, arguments, [hunk])
        metadata = observation["extra"]["tool_result_metadata"]
        outcome, raw = metadata["tool_use_result"], metadata["raw_tool_result"]
        for name, request, result, raw_result, options, reason in (
            ("checked", call, outcome, raw, (), None),
            ("missing-checked-result", call, None, raw, (), "Edit result"),
            ("missing-unchecked-result", call, None, raw, ("--drop-response-check",), "Edit result"),
            ("no-patch", call, dict(outcome, structuredPatch=[]), raw, (), "comparison evidence"),
            ("unchecked", call, dict(outcome, structuredPatch=[]), raw, ("--drop-response-check",), None),
            ("conflict", call, dict(outcome, newString="different"), raw, ("--drop-response-check",), "Edit result"),
            ("patch-conflict", call, dict(outcome, structuredPatch=[dict(hunk, lines=[" prefix", "-old", "+bad"])]),
             raw, ("--drop-response-check",), "Edit patch"),
            ("raw-link", call, outcome, dict(raw, tool_use_id="other"), (), "Edit raw_tool_result"),
            ("bad-path", dict(call, arguments=dict(arguments, file_path="/app/../example"),
                              extra={}), outcome, raw, (), "Edit file_path"),
            ("bad-text", dict(call, arguments=dict(arguments, new_string="new\0"), extra={}),
             outcome, raw, (), "Edit text"),
        ):
            with self.subTest(name=name):
                self.output = self.parent / f"source-{name}"
                metadata = dict(raw_tool_result=raw_result)
                if result is not None:
                    metadata["tool_use_result"] = result
                observation = dict(source_call_id=call_id, content="Rendered display",
                                   extra=dict(tool_result_metadata=metadata))
                trial = write_atif_trial(self.parent, [atif_step([request], [observation])], name=f"{TRIAL}-{name}")
                converted = self.invoke("--harbor-trial", trial, *options)
                if reason is not None:
                    self.assert_no_publication(converted, trial.name, call_id, reason)
                    continue
                self.assertEqual(converted.returncode, 0, converted.stderr)
                record = json.loads((self.output / trial.name / "bridge" / "tool-calls.jsonl").read_bytes())
                self.assertEqual(record["operation_class"], "edit")
                expected = dict(old_string="old", new_string="new", replace_all=False)
                if not options:
                    expected["hunks"] = [dict(old_start=first_line, new_start=first_line,
                                              before=before, after=after)]
                self.assertEqual(record["edit"], expected)
                self.assertEqual(record["path"], READ_PATH)
                self.assertNotIn("harbor_output", record)

    def test_empty_old_edit_requires_exact_linked_addition(self):
        call_id = "call-empty-edit"
        first_line = 1
        body = "first  \n\ncafé\n"
        args = dict(file_path=READ_PATH, old_string="", new_string=body, replace_all=False)
        hunk = dict(oldStart=first_line, newStart=first_line, oldLines=0,
                    newLines=body.count("\n"), lines=["+first  ", "+", "+café"])
        for name, arguments, patch, original in (
            ("verified", args, [hunk], ""),
            ("unlinked receipt", args, [hunk], ""),
            ("contradictory result", args, [hunk], ""),
            ("failure trailer", args, [hunk], ""),
            ("error flag", args, [hunk], ""),
            ("absent original", args, [hunk], ""),
            ("unknown original", args, [hunk], None),
            ("nonempty original", args, [hunk], "existing\n"),
            ("missing patch", args, [], ""),
            ("multiple hunks", args, [hunk, hunk], ""),
            ("body conflict", args, [dict(hunk, lines=["+first", "+", "+café"])], ""),
            ("later lines", args, [dict(hunk, oldStart=first_line + 1, newStart=first_line + 1)], ""),
            ("replace all", dict(args, replace_all=True), [hunk], ""),
            ("no final LF", dict(args, new_string=body.removesuffix("\n")),
             [dict(hunk, lines=[*hunk["lines"], r"\ No newline at end of file"])], ""),
        ):
            with self.subTest(name=name):
                call, observation = atif_edit_success(call_id, arguments, patch)
                extra = observation["extra"]
                metadata = extra["tool_result_metadata"]
                outcome = metadata["tool_use_result"]
                outcome["originalFile"] = original
                if name == "absent original":
                    del outcome["originalFile"]
                elif name == "unlinked receipt":
                    metadata["raw_tool_result"]["tool_use_id"] = "other"
                elif name == "contradictory result":
                    outcome["newString"] = "different\n"
                elif name == "failure trailer":
                    observation["content"] = metadata["raw_tool_result"]["content"] + "\n\n[error] tool reported failure"
                elif name == "error flag":
                    extra["tool_result_is_error"] = True
                case_id = name.replace(" ", "-")
                self.output = self.parent / f"source-{case_id}"
                trial = write_atif_trial(self.parent, [atif_step([call], [observation])], name=f"{TRIAL}-{case_id}")
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                if name == "verified":
                    self.assertEqual(converted.returncode, 0, converted.stderr)
                    record = json.loads((self.output / trial.name / "bridge" / "tool-calls.jsonl").read_bytes())
                    self.assertEqual(record["operation_class"], "edit")
                    self.assertEqual(record["path"], READ_PATH)
                    self.assertEqual(record["edit"], dict(old_string="", new_string=body, replace_all=False,
                                                          hunks=[dict(old_start=first_line, new_start=first_line,
                                                                      before="", after=body)]))
                    self.output = self.parent / "source-checked-edit"
                    self.assert_no_publication(self.invoke("--harbor-trial", trial), trial.name, call_id,
                                               "WriteFile comparison evidence")
                elif name == "failure trailer":
                    self.assert_no_publication(converted, trial.name, call_id, "contradictory empty-old Edit success")
                else:
                    self.assert_no_publication(converted, trial.name, call_id, "Edit")

    def test_edit_links_exact_replace_all_receipt(self):
        call_id = "call-edit"
        first_line = one_line = 1
        patch = [dict(oldStart=first_line, newStart=first_line, oldLines=one_line,
                      newLines=one_line, lines=["-old old", "+new new"])]
        receipt = (f"The file {READ_PATH} has been updated. All occurrences were successfully replaced. "
                   "(file state is current in your context — no need to Read it back)")
        for options in ((), ("--drop-response-check",)):
            for name, replace_all, reported_all, content, reason in (
                ("valid", True, True, receipt, None),
                ("single", False, False, receipt, "Edit raw_tool_result"),
                ("wrong-result", True, False, receipt, "Edit result"),
                ("extra-text", True, True, receipt + ".", "Edit raw_tool_result"),
            ):
                with self.subTest(name=name, options=options):
                    variant = f"{name}-{'unchecked' if options else 'checked'}"
                    self.output = self.parent / f"source-{variant}"
                    arguments = dict(file_path=READ_PATH, old_string="old", new_string="new",
                                     replace_all=replace_all)
                    call, observation = atif_edit_success(call_id, arguments, patch)
                    metadata = observation["extra"]["tool_result_metadata"]
                    metadata["raw_tool_result"]["content"] = content
                    metadata["tool_use_result"]["replaceAll"] = reported_all
                    trial = write_atif_trial(self.parent, [atif_step([call], [observation])],
                                             name=f"{TRIAL}-{variant}")
                    converted = self.invoke("--harbor-trial", trial, *options)
                    if reason:
                        self.assert_no_publication(converted, trial.name, call_id, reason)
                    else:
                        self.assertEqual(converted.returncode, 0, converted.stderr)
                        record = json.loads((self.output / trial.name / "bridge" / "tool-calls.jsonl").read_bytes())
                        self.assertIs(record["edit"]["replace_all"], True)

    def test_edit_proves_compact_and_joint_patches(self):
        call_id = "call-edit"
        first_line = one_line = 1
        second_line = first_line + one_line
        third_line = second_line + one_line

        def hunk(line, before, after):
            return dict(oldStart=line, newStart=line, oldLines=one_line, newLines=one_line,
                        lines=["-" + before, "+" + after])

        old, new = "old-A\nmiddle\nold-B\n", "new-A\nmiddle\nnew-B\n"
        joint = [hunk(first_line, "old-A", "new-A"), hunk(third_line, "old-B", "new-B")]
        with_context = [dict(joint[0], oldLines=second_line, newLines=second_line,
                             lines=[" prefix", *joint[0]["lines"]]),
                        hunk(third_line + one_line, "old-B", "new-B")]
        proof_prefix_lines = 1 << 12
        proof_prefix = "x\n" * proof_prefix_lines
        for name, before, after, patch, snapshot, reason in (
            ("compact", "start\nold\nend", "start\nnew\nend", [hunk(second_line, "old", "new")], None, None),
            ("repeated-context", "a\na\nend", "a\nb\nend", [hunk(second_line, "a", "b")], None, None),
            ("shifted", "a\na\nend", "a\nb\nend", [hunk(first_line, "a", "b")], None, "Edit patch"),
            ("joint", old, new, joint, None, None),
            ("joint-leading-context", old, new, with_context, "prefix\n" + old, None),
            ("joint-unique-snapshot-placement", old, new, with_context, "prefix\n" + old + old, None),
            ("joint-snapshot", old, new, joint, old + "private tail\n", None),
            ("joint-duplicate-snapshot-placement", old, new, joint, old + old, "Edit snapshot placement is ambiguous"),
            ("conflicting-snapshot", old, new, joint, old.replace("middle", "different"), "Edit snapshot"),
            ("conflicting-line", old, new, [hunk(second_line, "old-A", "new-A"), joint[-1]], None, "Edit patch"),
            ("conflicting-gap", old, new.replace("middle", "different"), joint, None, "Edit patch"),
            ("conflicting-change", old, new, [joint[0], hunk(third_line, "old-B", "bad")], None, "Edit patch"),
            ("matching-bound", proof_prefix + "old\n", proof_prefix + "new\n",
             [hunk(first_line + proof_prefix_lines, "old", "new")], None, "matching exceeds the bound"),
            ("ambiguous", "a\n", "a\na\n", [
                dict(oldStart=first_line, newStart=first_line, oldLines=second_line,
                     newLines=third_line, lines=[" a", "+a", " a"]),
            ], None, "Edit patch"),
        ):
            for options in ((), ("--drop-response-check",)):
                with self.subTest(name=name, options=options):
                    variant = f"{name}-{'unchecked' if options else 'checked'}"
                    self.output = self.parent / f"source-{variant}"
                    arguments = dict(file_path=READ_PATH, old_string=before, new_string=after, replace_all=False)
                    call, observation = atif_edit_success(call_id, arguments, patch)
                    observation["extra"]["tool_result_metadata"]["tool_use_result"]["originalFile"] = snapshot
                    trial = write_atif_trial(self.parent, [atif_step([call], [observation])], name=f"{TRIAL}-{variant}")
                    converted = self.invoke("--harbor-trial", trial, *options)
                    if reason:
                        self.assert_no_publication(converted, trial.name, call_id, reason)
                    else:
                        self.assertEqual(converted.returncode, 0, converted.stderr)
                        exported = (self.output / trial.name / "bridge" / "tool-calls.jsonl").read_bytes()
                        self.assertNotIn(b"private tail", exported)
                        edit = json.loads(exported)["edit"]
                        self.assertEqual(set(edit), {"old_string", "new_string", "replace_all", "hunks"})
                        self.assertEqual(edit["old_string"], before)
                        self.assertEqual(edit["new_string"], after)
                        self.assertEqual(len(edit["hunks"]), len(patch))

    def test_edit_rejects_hunks_after_eof(self):
        call_id = "call-edit"
        first_line = one_line = 1
        next_line = first_line + one_line
        marker = r"\ No newline at end of file"
        for side, old, new, rows, later in (
            ("old", "old", "new\n", ["-old", marker, "+new"], ["-old", "+new", "+"]),
            ("new", "old\n", "new", ["-old", "+new", marker], ["-old", "-tail", "+newtail"]),
        ):
            arguments = dict(file_path=READ_PATH, old_string=old, new_string=new, replace_all=True)
            hunks = [dict(oldStart=line, newStart=line, lines=lines,
                          oldLines=sum(row.startswith("-") for row in lines),
                          newLines=sum(row.startswith("+") for row in lines))
                     for line, lines in ((first_line, rows), (next_line, later))]
            call, result = atif_edit_success(call_id, arguments, hunks)
            trial = write_atif_trial(self.parent, [atif_step([call], [result])], name=f"{TRIAL}-{side}")
            for mode, options in (("checked", ()), ("unchecked", ("--drop-response-check",))):
                with self.subTest(side=side, mode=mode):
                    self.output = self.parent / f"source-{side}-{mode}"
                    self.assert_no_publication(self.invoke("--harbor-trial", trial, *options),
                                               trial.name, call_id, "Edit patch continues after EOF")

    def test_edit_recovers_exact_indentation_hunk(self):
        call_id = "indent-edit"
        call, result = atif_edit_indent(call_id)
        trial = write_atif_trial(self.parent, [atif_step([call], [result], timestamp=START)])
        line = READ_FIRST_LINE + EDIT_INDENT_PREFIX.count("\n")
        expected = dict(call["arguments"], hunks=[dict(
            old_start=line, new_start=line, before=EDIT_INDENT_BEFORE, after=EDIT_INDENT_AFTER)])
        del expected["file_path"]
        for mode, options in (("checked", ()), ("unchecked", ("--drop-response-check",))):
            with self.subTest(mode=mode):
                self.output = self.parent / f"source-{mode}"
                converted = self.invoke("--harbor-trial", trial, *options)
                self.assertEqual(converted.returncode, 0, converted.stderr)
                bridge = self.output / trial.name / "bridge"
                self.assertIs(json.loads((bridge / "runtime.json").read_bytes())["response_check"], not options)
                record = json.loads((bridge / "tool-calls.jsonl").read_bytes())
                self.assertEqual(record, dict(sequence=READ_FIRST_LINE, run_id=RUN, task_id=trial.name,
                                              sandbox_id=THREAD, tool_call_id=call_id, step_target_at=START,
                                              stdin_encoding="utf-8", operation_class="edit", status="completed",
                                              path=READ_PATH, edit=expected))
                for path in self.output.rglob("*.json*"):
                    for private in (b"originalFile", b"private header", b"private tail", b"Rendered display"):
                        self.assertNotIn(private, path.read_bytes(), path.name)

    def test_edit_rejects_unproved_indentation_hunks(self):
        cases = ("missing-snapshot", "null-snapshot", "wrong-snapshot", "duplicate-literal",
                 "old-byte", "new-byte", "trailing-space", "internal-tab", "all-leading-tabs", "only-old-rendered",
                 "equal-delta", "shifted-both", "shifted-new", "two-hunks", "replace-all",
                 "ambiguous-first", "ambiguous-second")
        one_line = 1
        for name in cases:
            call_id = f"indent-{name}"
            reason = "Edit"
            call, result = atif_edit_indent(call_id)
            outcome = result["extra"]["tool_result_metadata"]["tool_use_result"]
            hunk, = outcome["structuredPatch"]
            rows = hunk["lines"]
            if name == "missing-snapshot":
                del outcome["originalFile"]
            elif name == "null-snapshot":
                outcome["originalFile"] = None
            elif name == "wrong-snapshot":
                outcome["originalFile"] = outcome["originalFile"].replace("old café", "bad café")
            elif name == "duplicate-literal":
                outcome["originalFile"] += call["arguments"]["old_string"]
                reason = "one literal snapshot match"
            elif name == "old-byte":
                rows[0] = rows[0].replace("old", "bad")
            elif name == "new-byte":
                rows[1] = rows[1].replace("new", "bad")
            elif name == "trailing-space":
                rows[1] += " "
            elif name == "internal-tab":
                rows[1] = rows[1].replace("\tlabel", "  label")
            elif name == "all-leading-tabs":
                rows[0] = rows[0].replace("  \t", "    ")
            elif name == "only-old-rendered":
                hunk["lines"] = [rows[0], "+\t\tnew café\tlabel  ", "+", "+\tmore",
                                 "-  keep", "+\tkeep"]
            elif name == "equal-delta":
                new = call["arguments"]["new_string"].replace("\tmore", "more")
                call["arguments"]["new_string"] = call["extra"]["raw_arguments"]["new_string"] = new
                outcome["newString"] = new
                rows[rows.index("+  more")] = "+more"
            elif name in ("shifted-both", "shifted-new"):
                hunk["newStart"] += one_line
                if name == "shifted-both":
                    hunk["oldStart"] += one_line
            elif name == "two-hunks":
                next_line = hunk["oldStart"] + one_line
                extra_lines = rows[2:]
                outcome["structuredPatch"] = [
                    dict(hunk, oldLines=one_line, newLines=one_line, lines=rows[:2]),
                    dict(oldStart=next_line, newStart=next_line, oldLines=one_line,
                         newLines=len(extra_lines), lines=extra_lines),
                ]
            elif name == "replace-all":
                call["arguments"]["replace_all"] = call["extra"]["raw_arguments"]["replace_all"] = True
                outcome["replaceAll"] = True
            else:
                reason = "Edit snapshot placement is ambiguous"
                first_row, item, last_row = "\tstart\n", "\titem\n", "\tend\n"
                before = first_row + item + item + last_row
                after = first_row + item + item + item + last_row
                line = READ_FIRST_LINE + first_row.count("\n")
                if name == "ambiguous-second":
                    line += one_line
                arguments = dict(file_path=READ_PATH, old_string=before, new_string=after, replace_all=False)
                hunk = dict(oldStart=line, newStart=line, oldLines=one_line, newLines=one_line + one_line,
                            lines=["   item", "+  item"])
                call, result = atif_edit_success(call_id, arguments, [hunk])
                result["extra"]["tool_result_metadata"]["tool_use_result"]["originalFile"] = before + EDIT_INDENT_TAIL
            trial = write_atif_trial(self.parent, [atif_step([call], [result])], name=f"{TRIAL}-{name}")
            for mode, options in (("checked", ()), ("unchecked", ("--drop-response-check",))):
                with self.subTest(name=name, mode=mode):
                    self.output = self.parent / f"source-{name}-{mode}"
                    self.assert_no_publication(self.invoke("--harbor-trial", trial, *options), trial.name, call_id,
                                               reason)

    def test_edit_indentation_recovery_bounds_both_snapshots(self):
        call_id = "indent-bound"
        call, result = atif_edit_indent(call_id)
        outcome = result["extra"]["tool_result_metadata"]["tool_use_result"]
        snapshot = outcome["originalFile"]
        delta = len(outcome["newString"].encode()) - len(outcome["oldString"].encode())
        bound = 1 << 12
        beyond_bound = bound + 1
        cli = "import sys, convert_harbor as c; c.MAX_EDIT_BYTES = int(sys.argv.pop(1)); sys.exit(c.main())"
        for name, size, reason in (
            ("preimage", beyond_bound, "Edit snapshot exceeds the bound"),
            ("postimage", beyond_bound - delta, "Edit snapshot replacement exceeds the bound"),
        ):
            outcome["originalFile"] = snapshot + "x" * (size - len(snapshot.encode()))
            trial = write_atif_trial(self.parent, [atif_step([call], [result])], name=f"{TRIAL}-{name}")
            for mode, options in (("checked", ()), ("unchecked", ("--drop-response-check",))):
                with self.subTest(name=name, mode=mode):
                    self.output = self.parent / f"source-{name}-{mode}"
                    converted = subprocess.run(
                        [sys.executable, "-B", "-c", cli, str(bound), "--harbor-trial", str(trial),
                         "--output-dir", str(self.output), *options],
                        cwd=CONVERTER.parent, capture_output=True, text=True, check=False,
                    )
                    self.assert_no_publication(converted, trial.name, call_id, reason)

    def test_read_without_observation_keeps_only_unchecked_request(self):
        for label, arguments, window in (
            ("whole", dict(file_path=READ_PATH), dict(max_bytes=0)),
            ("bounded", dict(file_path=READ_PATH, offset=READ_OFFSET, limit=READ_LIMIT),
             dict(first_line=READ_OFFSET, max_lines=READ_LIMIT)),
        ):
            with self.subTest(shape=label):
                call = dict(tool_call_id=label, function_name="Read", arguments=arguments,
                            extra=dict(raw_arguments=arguments))
                trial = write_atif_trial(self.parent, [atif_step([call], [], timestamp=START)], name=label)
                self.output = self.parent / f"source-{label}"
                self.assert_no_publication(self.invoke("--harbor-trial", trial), label, "missing observation")
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                self.assertEqual(converted.returncode, 0, converted.stderr)
                bridge = self.output / trial.name / "bridge"
                self.assertIs(json.loads((bridge / "runtime.json").read_bytes())["response_check"], False)
                self.assertEqual(json.loads((bridge / "tool-calls.jsonl").read_bytes()),
                                 dict(sequence=1, run_id=RUN, task_id=trial.name, sandbox_id=THREAD,
                                      tool_call_id=label, step_target_at=START, stdin_encoding="utf-8",
                                      status="request_only", operation_class="read", path=READ_PATH, **window))

    def test_read_window_requires_unchecked_conversion_and_keeps_only_request(self):
        call_id = "read-window"
        for label, error_flags in (("explicit-false", True), ("absent", False)):
            with self.subTest(error_flags=label):
                self.output = self.parent / f"source-{label}"
                result = atif_read_result(call_id, error_flags=error_flags)
                trial = write_atif_trial(self.parent, [atif_step([atif_read(call_id)], [result])], name=label)
                self.assert_no_publication(self.invoke("--harbor-trial", trial),
                                           call_id, "response_sha256", "--drop-response-check")
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                self.assertEqual(converted.returncode, 0, converted.stderr)
                log = self.output / trial.name / "bridge" / "tool-calls.jsonl"
                record = json.loads(log.read_text())
                self.assertEqual((record["tool_call_id"], record["operation_class"], record["path"],
                                  record["first_line"], record["max_lines"], record.get("max_line_bytes", 0)),
                                 (call_id, "read", READ_PATH, READ_OFFSET, READ_LIMIT, 0))
                self.assertFalse({"response_sha256", "response_bytes", "total_lines", "harbor_output"} & record.keys())
                self.assertNotIn("synthetic text", log.read_text())
                self.assertNotIn("Rendered display", log.read_text())

    def test_read_window_defaults_omitted_offset_to_first_line(self):
        call_id = "read-default-offset"
        arguments = dict(file_path=READ_PATH, limit=READ_DEFAULT_OFFSET_LIMIT)
        call = dict(tool_call_id=call_id, function_name="Read", arguments=arguments,
                    extra=dict(raw_arguments=dict(arguments)))
        result = atif_read_result(call_id, first_line=READ_FIRST_LINE, limit=READ_DEFAULT_OFFSET_LIMIT)
        trial = write_atif_trial(self.parent, [atif_step([call], [result])])
        self.assert_no_publication(self.invoke("--harbor-trial", trial), call_id,
                                   "missing response_sha256", "--drop-response-check")
        converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
        self.assertEqual(converted.returncode, 0, converted.stderr)
        log = self.output / trial.name / "bridge" / "tool-calls.jsonl"
        record = json.loads(log.read_bytes())
        self.assertEqual((record["operation_class"], record["path"], record["first_line"], record["max_lines"]),
                         ("read", READ_PATH, READ_FIRST_LINE, READ_DEFAULT_OFFSET_LIMIT))

    def test_read_whole_file_requires_unchecked_conversion_and_keeps_only_request(self):
        call_id = "read-whole-file"
        arguments = dict(file_path=READ_PATH)
        call = dict(tool_call_id=call_id, function_name="Read", arguments=arguments,
                    extra=dict(raw_arguments=dict(arguments)))
        result = atif_read_result(call_id, first_line=READ_FIRST_LINE, limit=READ_TOTAL)
        trial = write_atif_trial(self.parent, [atif_step([call], [result])])
        self.assert_no_publication(self.invoke("--harbor-trial", trial), call_id,
                                   "missing response_sha256", "--drop-response-check")
        converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
        self.assertEqual(converted.returncode, 0, converted.stderr)
        log = self.output / trial.name / "bridge" / "tool-calls.jsonl"
        record = json.loads(log.read_bytes())
        self.assertEqual((record["operation_class"], record["path"], record["max_bytes"]),
                         ("read", READ_PATH, 0))
        self.assertFalse({"first_line", "max_lines", "max_line_bytes", "total_lines", "response_sha256",
                          "response_bytes", "harbor_output"} & record.keys())
        self.assertNotIn("synthetic text", log.read_text())
        self.assertNotIn("Rendered display", log.read_text())

    def test_read_token_cap_exports_only_unchecked_path_request(self):
        call_id = "read-token-cap"
        call, result = atif_token_cap_read(call_id)
        trial = write_atif_trial(self.parent, [atif_step([call], [result])])
        converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
        self.assertEqual(converted.returncode, 0, converted.stderr)
        log = self.output / trial.name / "bridge" / "tool-calls.jsonl"
        first_sequence = 1
        unlimited_bytes = 0
        self.assertEqual(json.loads(log.read_bytes()),
                         dict(sequence=first_sequence, run_id=RUN, task_id=trial.name, sandbox_id=THREAD,
                              tool_call_id=call_id, stdin_encoding="utf-8", status="request_only",
                              operation_class="read", path=READ_PATH, max_bytes=unlimited_bytes))
        self.output = self.parent / "checked"
        self.assert_no_publication(self.invoke("--harbor-trial", trial), call_id,
                                   "missing response_sha256", "--drop-response-check")

    def test_read_token_cap_rejects_mutated_evidence(self):
        call_id = "read-token-cap"
        marker = "truncatedByTokenCap"
        for label in ("missing marker", "displaced notice without marker", "displaced notice",
                      "unknown field", "false marker", "integer marker", "moved marker",
                      "missing raw", "raw ID", "raw type", "source ID", "error flag", "failure trailer",
                      "wrong path", "wrong start", "complete extent", "short body", "long body", "nul body",
                      "wrong notice range", "wrong next page", "token count below cap", "wrong numbered row",
                      "wrong raw body", "wrong rendered prefix", "wrong rendered metadata", "duplicate metadata key",
                      "offset only", "bounded", "repeated arguments"):
            with self.subTest(label=label):
                call, result = atif_token_cap_read(call_id)
                extra = result["extra"]
                metadata = extra["tool_result_metadata"]
                raw, outcome = metadata["raw_tool_result"], metadata["tool_use_result"]
                file = outcome["file"]
                if label in ("missing marker", "displaced notice without marker"):
                    del file[marker]
                elif label == "unknown field":
                    file["other"] = True
                elif label == "false marker":
                    file[marker] = False
                elif label == "integer marker":
                    file[marker] = int(True)
                elif label == "moved marker":
                    outcome[marker] = file.pop(marker)
                elif label == "missing raw":
                    del metadata["raw_tool_result"]
                elif label == "raw ID":
                    raw["tool_use_id"] = "other"
                elif label == "raw type":
                    raw["type"] = "text"
                elif label == "source ID":
                    result["source_call_id"] = "other"
                elif label == "error flag":
                    extra["tool_result_is_error"] = True
                elif label == "wrong path":
                    file["filePath"] = "/other"
                elif label == "wrong start":
                    file["startLine"] = READ_OFFSET
                elif label == "complete extent":
                    file["totalLines"] = READ_TOKEN_DELIVERED
                elif label == "short body":
                    file["content"] = "short"
                elif label == "long body":
                    file["content"] += "\nextra"
                elif label == "nul body":
                    file["content"] += "\0"
                elif label == "wrong notice range":
                    raw["content"] = raw["content"].replace(f"of {READ_TOTAL} total", f"of {READ_OFFSET} total")
                elif label == "wrong next page":
                    next_line = READ_TOKEN_DELIVERED + READ_FIRST_LINE
                    raw["content"] = raw["content"].replace(f"offset={next_line}", f"offset={READ_FIRST_LINE}")
                elif label == "token count below cap":
                    raw["content"] = raw["content"].replace(f"{READ_TOKEN_COUNT} tokens", f"{READ_TOKEN_CAP} tokens")
                elif label == "wrong numbered row":
                    raw["content"] = raw["content"].replace(f"\n{READ_FIRST_LINE}\t", f"\n{READ_OFFSET}\t")
                elif label == "wrong raw body":
                    raw["content"] = raw["content"].replace("first synthetic line", "changed")
                elif label == "offset only":
                    call["arguments"]["offset"] = call["extra"]["raw_arguments"]["offset"] = READ_FIRST_LINE
                elif label == "bounded":
                    call["arguments"]["limit"] = call["extra"]["raw_arguments"]["limit"] = READ_TOKEN_DELIVERED
                elif label == "repeated arguments":
                    call["extra"]["raw_arguments"]["file_path"] = "/other"
                serialized = json.dumps(outcome)
                if label == "wrong rendered metadata":
                    serialized = serialized.replace("true", "false")
                elif label == "duplicate metadata key":
                    serialized = serialized.replace(f'"{marker}": true', f'"{marker}": false, "{marker}": true')
                if label in ("displaced notice without marker", "displaced notice"):
                    raw["content"] = "\n" + raw["content"]
                rendered = f"{raw['content']}\n\n[metadata] {serialized}"
                if label == "wrong rendered prefix":
                    rendered = "changed\n" + rendered
                elif label == "failure trailer":
                    rendered += "\n\n[error] tool reported failure"
                result["content"] = rendered
                trial = write_atif_trial(self.parent, [atif_step([call], [result])], name=label.replace(" ", "-"))
                self.output = self.parent / f"source-{trial.name}"
                reason = "observation has no request" if label == "source ID" else f"call {call_id}:"
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"), reason)

    def test_unchecked_read_whole_file_keeps_request_for_incomplete_evidence(self):
        for scenario in ("partial", "short content", "truncated", "no structured result",
                         "image", "pdf", "pdf-text-block", "file_unchanged"):
            with self.subTest(scenario=scenario):
                call = dict(tool_call_id=scenario.replace(" ", "-"), function_name="Read",
                            arguments=dict(file_path=READ_PATH))
                call_id = call["tool_call_id"]
                result = atif_read_gap(call_id, "pdf" if scenario == "pdf-text-block" else scenario)
                if scenario == "pdf-text-block":
                    raw = result["extra"]["tool_result_metadata"]["raw_tool_result"]
                    raw["content"] = [dict(type="text", text=raw["content"])]
                trial = write_atif_trial(self.parent, [atif_step([call], [result])], name=call_id)
                self.output = self.parent / f"source-{call_id}"
                self.assert_no_publication(self.invoke("--harbor-trial", trial), call_id, "--drop-response-check")
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                self.assertEqual(converted.returncode, 0, converted.stderr)
                log = self.output / trial.name / "bridge" / "tool-calls.jsonl"
                self.assertEqual(json.loads(log.read_bytes()),
                                 dict(sequence=1, run_id=RUN, task_id=trial.name, sandbox_id=THREAD,
                                      tool_call_id=call_id, stdin_encoding="utf-8", status="request_only",
                                      operation_class="read", path=READ_PATH, max_bytes=0))

    def test_unchecked_offset_only_read_requires_linked_eof(self):
        count = READ_TOTAL - READ_OFFSET + READ_FIRST_LINE
        for scenario, reason in (
            ("eof", None), ("missing", "Read offset requires linked EOF"),
            ("partial", "Read offset requires linked EOF"), ("truncated", "Read offset requires linked EOF"),
            ("wrong start", "Read result range"), ("wrong step", "observation links to a different step"),
        ):
            with self.subTest(scenario=scenario):
                call_id = scenario.replace(" ", "-")
                call = dict(tool_call_id=call_id, function_name="Read",
                            arguments=dict(file_path=READ_PATH, offset=READ_OFFSET))
                result = atif_read_result(call_id, limit=count if scenario != "partial" else count - READ_FIRST_LINE)
                metadata = result["extra"]["tool_result_metadata"]
                if scenario == "truncated":
                    metadata["isTruncated"] = True
                if scenario == "wrong start":
                    metadata["tool_use_result"]["file"]["startLine"] -= READ_FIRST_LINE
                results = [] if scenario in ("missing", "wrong step") else [result]
                steps = [atif_step([call], results)]
                if scenario == "wrong step":
                    steps.append(atif_step([], [result]))
                trial = write_atif_trial(self.parent, steps, name=call_id)
                self.output = self.parent / f"source-{call_id}"
                if not reason:
                    self.assert_no_publication(self.invoke("--harbor-trial", trial), call_id, "--drop-response-check")
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                if reason:
                    self.assert_no_publication(converted, call_id, reason)
                    continue
                self.assertEqual(converted.returncode, 0, converted.stderr)
                log = self.output / trial.name / "bridge" / "tool-calls.jsonl"
                self.assertEqual(json.loads(log.read_bytes()),
                                 dict(sequence=1, run_id=RUN, task_id=trial.name, sandbox_id=THREAD,
                                      tool_call_id=call_id, stdin_encoding="utf-8", status="completed",
                                      operation_class="read", path=READ_PATH,
                                      first_line=READ_OFFSET, max_lines=READ_EOF_LIMIT))

    def test_linked_generic_read_error_never_publishes(self):
        call_id = "read-error"
        call = dict(tool_call_id=call_id, function_name="Read", arguments=dict(file_path=READ_PATH))
        display = "<tool_use_error>Cannot read file</tool_use_error>"
        raw = dict(type="tool_result", tool_use_id=call_id, is_error=True, content=display)
        metadata = dict(is_error=True, raw_tool_result=raw, tool_use_result="Error: Cannot read file")
        extra = dict(tool_result_is_error=True, tool_result_metadata=metadata)
        result = dict(source_call_id=call_id, content=display, extra=extra)
        for label, receipt in (
            ("flagged", result),
            ("display-only", dict(source_call_id=call_id, content=display)),
            ("trailer-only", dict(source_call_id=call_id, content="Cannot read file\n\n[error] tool reported failure")),
        ):
            trial = write_atif_trial(self.parent, [atif_step([call], [receipt])], name=label)
            for options in ((), ("--drop-response-check",)):
                with self.subTest(receipt=label, options=options):
                    self.assert_no_publication(self.invoke("--harbor-trial", trial, *options), call_id, "successful Read")

    def test_unchecked_read_media_rejects_conflicts(self):
        call_id = "read-media"
        call = dict(tool_call_id=call_id, function_name="Read", arguments=dict(file_path=READ_PATH))
        for label, kind, change, reason in (
            ("path", "pdf", lambda m: m["tool_use_result"]["file"].update(filePath="/other"), "Read result path"),
            ("link", "image", lambda m: m["raw_tool_result"].update(tool_use_id="other"), "raw_tool_result"),
            ("error", "pdf", lambda m: m["raw_tool_result"].update(is_error=True), "raw_tool_result"),
        ):
            with self.subTest(conflict=label):
                result = atif_read_gap(call_id, kind)
                change(result["extra"]["tool_result_metadata"])
                trial = write_atif_trial(self.parent, [atif_step([call], [result])], name=label)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"), call_id, reason)

    def test_read_media_rejects_inconsistent_raw_blocks_in_both_modes(self):
        call_id = "read-media"
        call = dict(tool_call_id=call_id, function_name="Read", arguments=dict(file_path=READ_PATH))
        for label, kind, block, reason in (
            ("pdf-in-image", "image", dict(type="pdf", data="opaque"), "Read raw_tool_result"),
            ("image-in-pdf", "pdf", dict(type="image", source={}), "Read raw_tool_result"),
            ("error-tag", "image", dict(type="text", text="<tool_use_error>Cannot read</tool_use_error>"),
             "successful Read"),
            ("error-trailer", "pdf", dict(type="text", text="Cannot read\n\n[error] tool reported failure"),
             "successful Read"),
        ):
            result = atif_read_gap(call_id, kind)
            result["extra"]["tool_result_metadata"]["raw_tool_result"]["content"] = [block]
            trial = write_atif_trial(self.parent, [atif_step([call], [result])], name=label)
            self.output = self.parent / f"source-{label}"
            for options in ((), ("--drop-response-check",)):
                with self.subTest(receipt=label, options=options):
                    self.assert_no_publication(self.invoke("--harbor-trial", trial, *options), call_id, reason)

    def test_unchecked_read_whole_file_rejects_conflicting_evidence(self):
        for scenario, change, reason in (
            ("wrong start", lambda r, m, f: f.update(startLine=READ_OFFSET), "Read result range"),
            ("too much content", lambda r, m, f: f.update(content=f["content"] + "\nextra"), "Read result line count"),
            ("wrong path", lambda r, m, f: f.update(filePath="/other"), "Read result path"),
            ("unlinked", lambda r, m, f: r.update(source_call_id="other"), "observation has no request"),
            ("unlinked raw", lambda r, m, f: m["raw_tool_result"].update(tool_use_id="other"), "raw_tool_result"),
            ("failed", lambda r, m, f: r["extra"].update(tool_result_is_error=True), "successful Read"),
            ("not text", lambda r, m, f: m["tool_use_result"].update(type="image"), "Read text result"),
        ):
            with self.subTest(scenario=scenario):
                call_id = "read-whole-file"
                call = dict(tool_call_id=call_id, function_name="Read", arguments=dict(file_path=READ_PATH))
                result = atif_read_result(call_id, first_line=READ_FIRST_LINE, limit=READ_TOTAL)
                metadata = result["extra"]["tool_result_metadata"]
                change(result, metadata, metadata["tool_use_result"]["file"])
                trial = write_atif_trial(self.parent, [atif_step([call], [result])], name=scenario)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"), reason)

    def test_unchecked_read_whole_file_rejects_non_boolean_is_truncated(self):
        call_id = "read-whole-file"
        call = dict(tool_call_id=call_id, function_name="Read", arguments=dict(file_path=READ_PATH))
        numeric_zero = 0
        for value in (None, numeric_zero, "false"):
            with self.subTest(value=value):
                result = atif_read_result(call_id, first_line=READ_FIRST_LINE, limit=READ_TOTAL)
                result["extra"]["tool_result_metadata"]["isTruncated"] = value
                trial = write_atif_trial(self.parent, [atif_step([call], [result])], name=f"truncated-{value}")
                self.output = self.parent / f"source-{value}"
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                self.assert_no_publication(converted, call_id, "truncated Read")

    def test_unchecked_read_window_rejects_present_non_false_flags(self):
        call_id = "read-window"
        numeric_zero = 0
        for value in (True, None, numeric_zero, "false"):
            result = atif_read_result(call_id, error_flags=False)
            extra = result["extra"]
            metadata = extra["tool_result_metadata"]
            for label, fields, key, reason in (
                ("extra", extra, "tool_result_is_error", "successful Read"),
                ("metadata", metadata, "is_error", "successful Read"),
                ("raw", metadata["raw_tool_result"], "is_error", "raw_tool_result"),
            ):
                with self.subTest(layer=label, value=value):
                    fields[key] = value
                    steps = [atif_step([atif_read(call_id)], [result])]
                    trial = write_atif_trial(self.parent, steps, name=f"{label}-{value}")
                    self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                               call_id, reason)
                    del fields[key]

    def test_unchecked_read_window_rejects_unproved_shapes(self):
        for scenario, change, reason in (
            ("partial path-only wrong start", lambda a, r, m, f: (a.pop("offset"), a.pop("limit")), "Read result range"),
            ("missing limit before EOF", lambda a, r, m, f: a.pop("limit"), "Read offset requires linked EOF"),
            ("relative path", lambda a, r, m, f: a.update(file_path="relative"), "Read file_path"),
            ("boolean limit", lambda a, r, m, f: a.update(limit=True), "Read window"),
            ("empty limit", lambda a, r, m, f: a.update(limit=0), "Read window"),
            ("null offset", lambda a, r, m, f: (a.update(offset=None), f.update(startLine=READ_FIRST_LINE)),
             "Read window"),
            ("zero offset", lambda a, r, m, f: a.update(offset=READ_FIRST_LINE - 1), "Read window"),
            ("boolean offset", lambda a, r, m, f: a.update(offset=True), "Read window"),
            ("float offset", lambda a, r, m, f: a.update(offset=float(READ_FIRST_LINE)), "Read window"),
            ("large offset", lambda a, r, m, f: a.update(offset=sys.maxsize + 1), "Read window"),
            ("unknown argument", lambda a, r, m, f: a.update(pages="1"), "Read requires"),
            ("unlinked observation", lambda a, r, m, f: r.update(source_call_id="other"),
             "observation has no request"),
            ("unlinked raw result", lambda a, r, m, f: m["raw_tool_result"].update(tool_use_id="other"),
             "raw_tool_result"),
            ("image", lambda a, r, m, f: m["tool_use_result"].update(type="image"), "Read text result"),
            ("invalid content", lambda a, r, m, f: f.update(content=[]), "Read text file"),
            ("wrong path", lambda a, r, m, f: f.update(filePath="/other"), "Read result path"),
            ("wrong start", lambda a, r, m, f: f.update(startLine=READ_OFFSET + 1), "Read result range"),
            ("short count conflicts with content", lambda a, r, m, f: f.update(numLines=READ_LIMIT - 1),
             "Read result line count"),
            ("wrong default start", lambda a, r, m, f: a.pop("offset"), "Read result range"),
            ("short default range",
             lambda a, r, m, f: (a.pop("offset"), f.update(startLine=READ_FIRST_LINE, numLines=READ_LIMIT - 1)),
             "Read result line count"),
            ("past EOF", lambda a, r, m, f: f.update(totalLines=READ_OFFSET - 1), "Read result range"),
        ):
            with self.subTest(scenario=scenario):
                call, result = atif_read("read-window"), atif_read_result("read-window", error_flags=False)
                metadata = result["extra"]["tool_result_metadata"]
                change(call["arguments"], result, metadata, metadata["tool_use_result"]["file"])
                call["extra"]["raw_arguments"] = dict(call["arguments"])
                trial = write_atif_trial(self.parent, [atif_step([call], [result])], name=scenario)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                           result["source_call_id"], reason)

        call, result = atif_read("inconsistent"), atif_read_result("inconsistent")
        call["extra"]["raw_arguments"]["limit"] += 1
        trial = write_atif_trial(self.parent, [atif_step([call], [result])])
        self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                   "inconsistent", "raw_arguments contradict")

        call_id = "raw-inserts-offset"
        call = atif_read(call_id)
        call["arguments"].pop("offset")
        call["extra"]["raw_arguments"]["offset"] = READ_FIRST_LINE
        result = atif_read_result(call_id, first_line=READ_FIRST_LINE)
        trial = write_atif_trial(self.parent, [atif_step([call], [result])], name=call_id)
        self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                   call_id, "raw_arguments contradict")

    def test_unchecked_final_bash_without_result_keeps_only_request(self):
        call_id = "bash-final"
        for name, reported_timeout in (("no-timeout", False), ("timeout", True)):
            with self.subTest(name=name):
                call = atif_bash(call_id)
                if reported_timeout:
                    call["arguments"]["timeout"] = BASH_TIMEOUT_MS
                call["extra"] = dict(raw_arguments=call["arguments"].copy(), tool_use_name="Bash")
                final_step = atif_step([call], [], timestamp=LATER)
                if not reported_timeout:
                    del final_step["observation"]
                trial = write_atif_trial(self.parent, [
                    atif_step([atif_bash("earlier")], [atif_bash_result("earlier")], timestamp=START),
                    final_step,
                    {"timestamp": END},
                ], name=name)
                if reported_timeout:
                    path = trial / "result.json"
                    result = json.loads(path.read_bytes())
                    result["exception_info"] = {"exception_type": "AgentTimeoutError"}
                    write_json(path, result)
                self.output = self.parent / f"source-{name}"
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                self.assertEqual(converted.returncode, 0, converted.stderr)
                bridge = self.output / trial.name / "bridge"
                log = (bridge / "tool-calls.jsonl").read_bytes()
                runtime = json.loads((bridge / "runtime.json").read_bytes())
                self.assertIs(runtime["response_check"], False)
                self.assertEqual(runtime["tool_calls_bytes"], len(log))
                self.assertEqual(runtime["tool_calls_sha256"], hashlib.sha256(log).hexdigest())
                earlier, final = (json.loads(line) for line in log.splitlines())
                self.assertEqual(earlier["tool_call_id"], "earlier")
                self.assertEqual(earlier["status"], "completed")
                self.assertEqual(final, dict(
                    sequence=earlier["sequence"] + 1, run_id=RUN, task_id=trial.name, sandbox_id=THREAD,
                    tool_call_id=call_id, step_target_at=LATER, stdin_encoding="utf-8", status="request_only",
                    operation_class="exec", path="/bin/bash", argv=["/bin/bash", "-c", SCRIPT], workdir=WORKDIR,
                    command=SCRIPT, command_hash=hashlib.sha256(SCRIPT.encode()).hexdigest(), stdin="", stdin_bytes=0,
                ))

    def test_unmatched_bash_must_be_unchecked_and_last_before_omission(self):
        call_id, later_id = "bash-unmatched", "later"
        call = atif_bash(call_id)
        missing = atif_step([call], [])
        for name, steps, options in (
            ("checked", [missing], ()),
            ("same-step", [atif_step([call, atif_bash(later_id)], [atif_bash_result(later_id)])],
             ("--drop-response-check",)),
            ("later-step", [missing, atif_step([atif_edit(later_id)], [atif_refusal(later_id)])],
             ("--drop-response-check",)),
            ("later-omitted-in-step", [atif_step([call, atif_edit(later_id)], [atif_refusal(later_id)])],
             ("--drop-response-check",)),
        ):
            with self.subTest(name=name):
                trial = write_atif_trial(self.parent, steps, name=name)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, *options),
                                           f"call {call_id}: missing observation")

    def test_unmatched_final_bash_still_requires_valid_request(self):
        call_id = "bash-invalid"
        call = atif_bash(call_id)
        arguments = call["arguments"]
        for name, step in (
            ("empty", atif_step([dict(call, arguments=dict(arguments, command=""))], [])),
            ("nul", atif_step([dict(call, arguments=dict(arguments, command=SCRIPT + "\0"))], [])),
            ("bad-timeout", atif_step([dict(call, arguments=dict(arguments, timeout=True))], [])),
            ("bad-workdir", atif_step([call], [], extra={"cwd": "relative"})),
            ("different-raw-arguments", atif_step([
                dict(call, extra={"raw_arguments": dict(arguments, description="Different")}),
            ], [])),
            ("background", atif_step([dict(call, arguments=dict(arguments, run_in_background=True))], [])),
            ("foreground-flag", atif_step([dict(call, arguments=dict(arguments, run_in_background=False))], [])),
        ):
            with self.subTest(name=name):
                trial = write_atif_trial(self.parent, [step], name=name)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"), call_id)

    def test_unchecked_bash_keeps_request_order_and_only_observed_response_fields(self):
        root = self.parent / "harbor-job"
        first, second, untimed, late = ("call-z", "call-a", "call-untimed", "call-late")
        edit = "call-edit"
        steps = [
            atif_step([atif_edit(edit), atif_bash(first), atif_bash(second)],
                      [atif_bash_result(second, error=True), atif_refusal(edit), atif_bash_result(first)],
                      timestamp=LATER),
            atif_step([atif_bash(untimed)], [atif_bash_result(untimed)]),
            atif_step([atif_bash(late)], [atif_bash_result(late)], timestamp=START),
        ]
        trial = write_atif_trial(root, steps)
        write_atif_run_result(root, trial)
        converted = self.invoke("--harbor-run", root, "--drop-response-check")
        self.assertEqual(converted.returncode, 0, converted.stderr)
        bridge = self.output / trial.name / "bridge"
        log = (bridge / "tool-calls.jsonl").read_bytes()
        runtime = json.loads((bridge / "runtime.json").read_bytes())
        self.assertIs(runtime["response_check"], False)
        self.assertEqual(runtime["tool_calls_bytes"], len(log))
        self.assertEqual(runtime["tool_calls_sha256"], hashlib.sha256(log).hexdigest())
        records = [json.loads(line) for line in log.splitlines()]
        self.assertEqual([record["tool_call_id"] for record in records], [first, second, untimed, late])
        self.assertEqual([record["sequence"] for record in records], list(range(1, len(records) + 1)))
        self.assertEqual([record.get("step_target_at") for record in records], [LATER, None, None, START])
        self.assertNotIn("step_target_at", records[1])
        self.assertNotIn("step_target_at", records[2])
        for record in records:
            self.assertNotIn("started_at", record)
            self.assertNotIn("timestamp", record)
            self.assertNotIn("source_rejection", record)
            self.assertEqual(record["operation_class"], "exec")
            self.assertEqual(record["argv"], ["/bin/bash", "-c", SCRIPT])
            self.assertEqual(record["workdir"], WORKDIR)
            self.assertEqual(record["command_hash"], hashlib.sha256(SCRIPT.encode()).hexdigest())
            if record["tool_call_id"] == second:
                self.assertEqual(record["exit_code"], NONZERO)
                self.assertIs(record["harbor_tool_error"], True)
                self.assertNotIn("harbor_output", record)
            else:
                self.assertNotIn("exit_code", record)
                self.assertIs(record["harbor_tool_error"], False)
                self.assertEqual(record["harbor_output"], OUTPUT)

    def test_linked_foreground_spill_exports_only_destination_and_size(self):
        for variant in ("baseline", "integer", "sandbox", "both-streams", "checked"):
            with self.subTest(variant=variant):
                call, result, path, size = atif_bash_spill(variant, variant)
                self.output = self.parent / f"source-{variant}"
                trial = write_atif_trial(self.parent, [atif_step([call], [result])], name=variant)
                options = () if variant == "checked" else ("--drop-response-check",)
                converted = self.invoke("--harbor-trial", trial, *options)
                if variant == "checked":
                    self.assert_no_publication(converted, variant, "Bash spill comparison evidence")
                    continue
                self.assertEqual(converted.returncode, 0, converted.stderr)
                record = json.loads((self.output / trial.name / "bridge" / "tool-calls.jsonl").read_bytes())
                self.assertEqual(record["operation_class"], "exec")
                self.assertEqual(record["argv"], ["/bin/bash", "-c", SCRIPT])
                self.assertEqual(record["stdout_spill"], {"path": path, "recorded_size": size})
                self.assertEqual(record["stdin"], "")
                for field in ("harbor_output", "harbor_tool_error", "exit_code"):
                    self.assertNotIn(field, record)

    def test_foreground_spill_rejects_disagreement(self):
        for name, container, field, value in (
            ("wrong-link", "raw", "tool_use_id", "unrelated"),
            ("bad-error", "extra", "tool_result_is_error", True),
            ("image", "outcome", "isImage", True),
            ("interrupted", "outcome", "interrupted", True),
            ("background", "outcome", "backgroundTaskId", "fixture"),
            ("unsafe-path", "outcome", "persistedOutputPath", "/app/../target"),
            ("wrong-size", "outcome", "persistedOutputSize", 0),
            ("wrong-stream", "outcome", "stderr", "\nother warning"),
            ("wrong-rendering", "result", "content", "different display"),
            ("rendered-size", "display", '"persistedOutputSize": 4400', '"persistedOutputSize": 4401'),
            ("wrong-preview", "envelope", "synthetic\r\0\x1b prefix", "different prefix"),
            ("wrong-display-size", "envelope", "(4.3KB)", "(4KB)"),
            ("wrong-envelope-path", "envelope", "/app/spill $file", "/app/other"),
            ("extra-raw-separator", "envelope", "</persisted-output>\n", "</persisted-output>\n\n"),
        ):
            with self.subTest(name=name):
                call, result, _, _ = atif_bash_spill(name, "both-streams")
                extra = result["extra"]
                metadata = extra["tool_result_metadata"]
                containers = {"result": result, "extra": extra, "raw": metadata["raw_tool_result"],
                              "outcome": metadata["tool_use_result"]}
                if container == "envelope":
                    raw = containers["raw"]
                    original = raw["content"]
                    raw["content"] = original.replace(field, value, 1)
                    result["content"] = result["content"].replace(original, raw["content"], 1)
                elif container == "display":
                    result["content"] = result["content"].replace(field, value, 1)
                else:
                    containers[container][field] = value
                self.output = self.parent / f"source-{name}"
                trial = write_atif_trial(self.parent, [atif_step([call], [result])], name=name)
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                self.assert_no_publication(converted, name, "Bash")

    def test_bash_two_streams_require_unchecked_mode_and_exact_raw_output(self):
        stdout, stderr = "  hello\r\n", "warning\n\n"
        output = "  hello\r\nwarning\n\n"
        for name, raw_content, options, reason in (
            ("matching", output, ("--drop-response-check",), None),
            ("checked", output, (), "ambiguous Bash output"),
            ("reverse", "warning\n\n  hello\r\n", ("--drop-response-check",), "Bash output contradicts"),
            ("extra-separator", "  hello\r\n\nwarning\n\n", ("--drop-response-check",), "Bash output contradicts"),
        ):
            with self.subTest(name=name):
                self.output = self.parent / f"source-{name}"
                result = atif_bash_result(name, output=raw_content)
                metadata = result["extra"]["tool_result_metadata"]
                metadata["tool_use_result"].update(stdout=stdout, stderr=stderr)
                trial = write_atif_trial(self.parent, [atif_step([atif_bash(name)], [result])], name=name)
                converted = self.invoke("--harbor-trial", trial, *options)
                if reason is not None:
                    self.assert_no_publication(converted, name, reason)
                    continue
                self.assertEqual(converted.returncode, 0, converted.stderr)
                bridge = self.output / trial.name / "bridge"
                self.assertIs(json.loads((bridge / "runtime.json").read_bytes())["response_check"], False)
                record = json.loads((bridge / "tool-calls.jsonl").read_bytes())
                self.assertEqual(record["harbor_output"], output)
                self.assertIs(record["harbor_tool_error"], False)
                self.assertNotIn("exit_code", record)

    def test_bash_no_output_hint_is_unchecked_metadata_only(self):
        empty_result = "(Bash completed with no output)"
        numeric_true, numeric_false = 1, 0
        for name, stdout, stderr, options, changes, reason in (
            ("empty", "", "", ("--drop-response-check",), {}, None),
            ("stdout", OUTPUT, "", ("--drop-response-check",), {}, None),
            ("stderr", "", OUTPUT, ("--drop-response-check",), {}, None),
            ("checked", "", "", (), {}, "invalid Bash output mode"),
            ("image", "", "", ("--drop-response-check",), {"isImage": True}, "invalid Bash output mode"),
            ("null", "", "", ("--drop-response-check",), {"noOutputExpected": None}, "invalid Bash output mode"),
            ("string", "", "", ("--drop-response-check",), {"noOutputExpected": "true"}, "invalid Bash output mode"),
            ("numeric-true", "", "", ("--drop-response-check",), {"noOutputExpected": numeric_true},
             "invalid Bash output mode"),
            ("numeric-false", "", "", ("--drop-response-check",), {"noOutputExpected": numeric_false},
             "invalid Bash output mode"),
            ("hint-only", "", "", ("--drop-response-check",), None, "uninterrupted exit"),
            ("conflicting-output", OUTPUT, "", ("--drop-response-check",), {"stdout": "different"},
             "Bash output contradicts"),
        ):
            with self.subTest(name=name):
                self.output = self.parent / f"source-{name}"
                output = stdout or stderr
                raw_content = output or empty_result
                result = atif_bash_result(name, output=raw_content)
                result["content"] = raw_content + '\n\n[metadata] {"noOutputExpected": true}'
                metadata = result["extra"]["tool_result_metadata"]
                metadata["raw_tool_result"]["type"] = "tool_result"
                outcome = {"noOutputExpected": True}
                if changes is not None:
                    outcome.update(stdout=stdout, stderr=stderr, interrupted=False, isImage=False)
                    outcome.update(changes)
                metadata["tool_use_result"] = outcome
                call = atif_bash(name)
                if not output:
                    call["arguments"]["command"] = ":"
                trial = write_atif_trial(self.parent, [atif_step([call], [result])], name=name)
                converted = self.invoke("--harbor-trial", trial, *options)
                if reason is not None:
                    self.assert_no_publication(converted, name, reason)
                    continue
                self.assertEqual(converted.returncode, 0, converted.stderr)
                bridge = self.output / trial.name / "bridge"
                self.assertIs(json.loads((bridge / "runtime.json").read_bytes())["response_check"], False)
                record = json.loads((bridge / "tool-calls.jsonl").read_bytes())
                self.assertEqual(record["tool_call_id"], name)
                self.assertEqual(record["harbor_output"], output)
                self.assertIs(record["harbor_tool_error"], False)
                self.assertNotIn("exit_code", record)
                self.assertNotIn("noOutputExpected", record)

    def test_bash_false_background_flag_requires_linked_foreground_execution(self):
        call_id = "bash-foreground"
        call = atif_bash(call_id)
        call["arguments"]["run_in_background"] = False
        result = atif_bash_result(call_id)
        zero = 0
        for name, arguments, receipt, reason in (
            ("unlinked", call["arguments"], dict(result, source_call_id="other"), "observation has no request"),
            ("refused", call["arguments"], atif_bash_refusal(call_id), "foreground"),
            ("true", dict(call["arguments"], run_in_background=True), result, "run_in_background"),
            ("null", dict(call["arguments"], run_in_background=None), result, "run_in_background"),
            ("zero", dict(call["arguments"], run_in_background=zero), result, "run_in_background"),
            ("foreground", call["arguments"], result, None),
        ):
            with self.subTest(name=name):
                request = dict(call, arguments=arguments, extra=dict(raw_arguments=arguments, tool_use_name="Bash"))
                trial = write_atif_trial(self.parent, [atif_step([request], [receipt])], name=name)
                self.output = self.parent / f"source-{name}"
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                if reason is not None:
                    self.assert_no_publication(converted, reason)
                    continue
                self.assertEqual(converted.returncode, 0, converted.stderr)
                record = json.loads((self.output / name / "bridge" / "tool-calls.jsonl").read_bytes())
                self.assertEqual(record["argv"], ["/bin/bash", "-c", SCRIPT])
                self.assertEqual(record["harbor_output"], OUTPUT)
                self.assertNotIn("run_in_background", record)
                self.assertNotIn("exit_code", record)

    def test_bash_background_launch_is_rejected_even_without_true_request_flag(self):
        background = "unsupported Bash run_in_background"
        generic = "unrecognized Bash result fields"
        override = "dangerouslyDisableSandbox"
        call_id = "bash-background"
        handle = "job-7f3c"
        path = f"/tmp/aries-fixture/{handle}.output"
        content = (f"Command running in background with ID: {handle}. Output is being written to: {path}."
                   " You will be notified when it completes. To check interim output, use Read on that file path.")
        rendered = (f'\n\n[metadata] {{"noOutputExpected": false, "backgroundTaskId": "{handle}",'
                    ' "assistantAutoBackgrounded": false')
        for name, arguments, section, change, reason in (
            ("absent", {}, "outcome", {}, background),
            ("false", {"run_in_background": False}, "outcome", {}, background),
            ("sandbox", {override: True, "description": "Print sample", "timeout": BASH_TIMEOUT_MS},
             "outcome", {override: True}, background),
            ("explicit-true", {"run_in_background": True}, "raw", {"content": "not a receipt"}, background),
            ("wrong-source-link", {}, "result", {"source_call_id": "unrelated"}, "observation has no request"),
            ("wrong-raw-link", {}, "raw", {"tool_use_id": "unrelated"}, "missing or unlinked Bash raw_tool_result"),
            ("wrong-handle", {}, "outcome", {"backgroundTaskId": "other"}, generic),
            ("wrong-receipt-handle", {}, "raw", {"content": content.replace(f"ID: {handle}.", "ID: other.")}, generic),
            ("wrong-stem", {}, "raw", {"content": content.replace(path, "/tmp/other.output")}, generic),
            ("incomplete", {}, "raw", {"content": content.partition(". You will")[0]}, generic),
            ("extra-receipt-text", {}, "raw", {"content": content + "\nmore text"}, generic),
            ("extra-path", {}, "raw", {"content": content.replace(path, "/tmp/other " + path)}, generic),
            ("raw-only", {}, "result", {"content": content}, generic),
            ("wrong-rendering", {}, "result", {"content": content + rendered.replace(handle, "other") + "}"}, generic),
            ("error", {}, "raw", {"is_error": True}, "invalid or contradictory Bash error flags"),
            ("auto", {}, "outcome", {"assistantAutoBackgrounded": True}, generic),
            ("image", {}, "outcome", {"isImage": True}, generic),
            ("no-output", {}, "outcome", {"noOutputExpected": True}, generic),
            ("unknown-outcome", {}, "outcome", {"unknown": False}, generic),
            ("unknown-metadata", {}, "metadata", {"unknown": False}, generic),
            ("unknown-raw", {}, "raw", {"unknown": False}, generic),
            ("unknown-result", {}, "result", {"unknown": False}, generic),
            ("unknown-extra", {}, "extra", {"unknown": False}, generic),
            ("sandbox-conflict", {override: False}, "outcome", {override: True}, generic),
            ("missing-sandbox-hint", {}, "outcome", {override: True}, generic),
            ("missing-sandbox-result", {override: True}, "outcome", {}, generic),
            ("early-blocker", {}, "request", {"raw_arguments": {}}, "tool raw_arguments contradict arguments"),
            ("earlier-call", {}, "outcome", {}, "invalid Bash timeout"),
        ):
            with self.subTest(name=name):
                call = atif_bash(call_id)
                call["arguments"].update(arguments)
                call["extra"] = dict(raw_arguments=dict(call["arguments"]), tool_use_name="Bash")
                result = atif_bash_result(call_id, output=content)
                extra = result["extra"]
                metadata = extra["tool_result_metadata"]
                del metadata["is_error"]
                raw, outcome = metadata["raw_tool_result"], metadata["tool_use_result"]
                raw["type"] = "tool_result"
                outcome.update(
                    stdout="", stderr="", isImage=False, noOutputExpected=False,
                    backgroundTaskId=handle, assistantAutoBackgrounded=False)
                suffix = rendered + (f', "{override}": true' if override in change else "") + "}"
                result["content"] = content + suffix
                sections = dict(request=call["extra"], result=result, extra=extra, metadata=metadata,
                                raw=raw, outcome=outcome)
                sections[section].update(change)
                if "content" in change and section == "raw":
                    result["content"] = raw["content"] + suffix
                steps = [atif_step([call], [result])]
                reported_id = result["source_call_id"]
                if name == "earlier-call":
                    reported_id = "earlier-bash"
                    earlier = atif_bash(reported_id)
                    earlier["arguments"]["timeout"] = False
                    steps.insert(0, atif_step([earlier], [atif_bash_result(reported_id)]))
                root = self.parent / name
                trial = write_atif_trial(root, steps, name="z-blocked", agent_name="claude-code")
                valid = write_atif_trial(root, [atif_step([], [])], name="a-valid", agent_name="claude-code")
                write_atif_run_result(root, valid, trial)
                for mode, source in (("--harbor-trial", trial), ("--harbor-run", root)):
                    for options in ((), ("--drop-response-check",)):
                        with self.subTest(mode=mode, options=options):
                            converted = self.invoke(mode, source, *options)
                            self.assert_no_publication(converted)
                            diagnostic = f"call {reported_id}: {reason}\n"
                            if name == "earlier-call":
                                self.assertEqual(converted.stderr, f"{source.name!r}: trial {trial.name!r}: {diagnostic}")
                            else:
                                self.assertIn(diagnostic, converted.stderr)

    def test_bash_git_metadata_does_not_change_exec_or_supply_exit_code(self):
        commit = {"kind": "committed", "sha": "abcdef0"}
        push = {"branch": "fixture/example"}
        for name, operation, reason in (
            ("commit", {"commit": commit}, None),
            ("push", {"push": push}, None),
            ("commit-and-push", {"commit": commit, "push": push}, None),
            ("null", None, "invalid Bash gitOperation"),
            ("empty", {}, "invalid Bash gitOperation"),
            ("extra-operation", {"commit": commit, "fetch": {}}, "invalid Bash gitOperation"),
            ("commit-kind", {"commit": dict(commit, kind="pending")}, "invalid Bash gitOperation"),
            ("commit-sha-type", {"commit": dict(commit, sha=None)}, "invalid Bash gitOperation"),
            ("commit-sha-case", {"commit": dict(commit, sha=commit["sha"].upper())}, "invalid Bash gitOperation"),
            ("commit-sha-width", {"commit": dict(commit, sha=commit["sha"] + "a")}, "invalid Bash gitOperation"),
            ("commit-extra-field", {"commit": dict(commit, branch=push["branch"])}, "invalid Bash gitOperation"),
            ("push-branch", {"push": {"branch": ""}}, "invalid Bash gitOperation"),
            ("push-extra-field", {"push": dict(push, remote="fixture")}, "invalid Bash gitOperation"),
            ("override-conflict", {"push": push}, "dangerouslyDisableSandbox contradicts"),
        ):
            with self.subTest(name=name):
                call, result = atif_bash(name), atif_bash_result(name)
                metadata = result["extra"]["tool_result_metadata"]
                del metadata["is_error"]
                metadata["raw_tool_result"]["type"] = "tool_result"
                outcome = metadata["tool_use_result"]
                outcome.update(isImage=False, noOutputExpected=False, gitOperation=operation)
                if operation and "push" in operation:
                    outcome["dangerouslyDisableSandbox"] = True
                    call["arguments"]["dangerouslyDisableSandbox"] = name != "override-conflict"
                trial = write_atif_trial(self.parent, [atif_step([call], [result])], name=name)
                self.output = self.parent / f"source-{name}"
                if reason is None:
                    self.assert_no_publication(self.invoke("--harbor-trial", trial),
                                               name, "missing exit_code comparison evidence")
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                if reason is not None:
                    self.assert_no_publication(converted, name, reason)
                    continue
                self.assertEqual(converted.returncode, 0, converted.stderr)
                record = json.loads((self.output / name / "bridge" / "tool-calls.jsonl").read_bytes())
                self.assertEqual(record["operation_class"], "exec")
                self.assertEqual(record["argv"], ["/bin/bash", "-c", SCRIPT])
                self.assertEqual(record["command"], SCRIPT)
                self.assertEqual(record["workdir"], WORKDIR)
                self.assertEqual(record["harbor_output"], OUTPUT)
                for field in ("gitOperation", "dangerouslyDisableSandbox", "exit_code"):
                    self.assertNotIn(field, record)

    def test_bash_stderr_only_allows_one_leading_lf_display_difference(self):
        warning = "éxample\twarning\nnext line"
        stderr = "\n" + warning
        for name, stdout, structured_stderr, raw_content, accepted in (
            ("one-lf", "", stderr, warning, True),
            ("override", "", stderr, warning, True),
            ("space", "", " " + warning, warning, False),
            ("tab", "", "\t" + warning, warning, False),
            ("crlf", "", "\r\n" + warning, warning, False),
            ("two-lf", "", "\n" + stderr, warning, False),
            ("trailing", "", stderr + "\n", warning, False),
            ("both-streams", OUTPUT, stderr, OUTPUT + warning, False),
            ("stdout-only", stderr, "", warning, False),
            ("other-difference", "", stderr, "other warning", False),
        ):
            with self.subTest(name=name):
                call = atif_bash(name)
                result = atif_bash_result(name, output=raw_content)
                metadata = result["extra"]["tool_result_metadata"]
                del metadata["is_error"]
                metadata["raw_tool_result"]["type"] = "tool_result"
                display_metadata = {"noOutputExpected": False}
                if name == "override":
                    display_metadata["dangerouslyDisableSandbox"] = True
                    call["arguments"]["dangerouslyDisableSandbox"] = True
                metadata["tool_use_result"].update(
                    stdout=stdout, stderr=structured_stderr, isImage=False, **display_metadata)
                result["content"] = (
                    f"{raw_content}\n\n[stderr]\n{structured_stderr}\n[metadata] {json.dumps(display_metadata)}")
                trial = write_atif_trial(self.parent, [atif_step([call], [result])], name=name)
                self.output = self.parent / f"source-{name}"
                if accepted:
                    self.assert_no_publication(self.invoke("--harbor-trial", trial),
                                               name, "missing exit_code comparison evidence")
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                if not accepted:
                    self.assert_no_publication(converted, name, "Bash output contradicts")
                    continue
                self.assertEqual(converted.returncode, 0, converted.stderr)
                record = json.loads((self.output / name / "bridge" / "tool-calls.jsonl").read_bytes())
                self.assertEqual(record["harbor_output"], stderr)
                self.assertNotIn("exit_code", record)

    def test_unchecked_bash_rejects_uncertain_requests_or_outcomes(self):
        call_id = "call-bash"
        result = atif_bash_result(call_id)
        extra = result["extra"]
        metadata = extra["tool_result_metadata"]
        raw = metadata["raw_tool_result"]
        outcome = metadata["tool_use_result"]
        outcome["returnCodeInterpretation"] = BASH_RETURN_DESCRIPTION
        for name, changes, reason in (
            ("incomplete-linked-result", {"observation": {"results": [{"source_call_id": call_id}]}},
             "missing or unlinked Bash raw_tool_result"),
            ("bad-workdir", {"extra": {"cwd": "/app/../tmp"}}, "step.extra.cwd"),
            ("bad-options", {"tool_calls": [dict(atif_bash(call_id), arguments={
                "command": SCRIPT, "timeout": True,
            })]}, "invalid Bash timeout"),
            *((name, {"observation": {"results": [dict(result, extra=dict(extra, tool_result_metadata=proof))]}},
               reason) for name, proof, reason in (
                ("wrong-raw-id", dict(metadata, raw_tool_result=dict(raw, tool_use_id="other")), "unlinked Bash"),
                ("wrong-raw-flag", dict(metadata, raw_tool_result=dict(raw, is_error=True)), "contradictory Bash"),
                ("wrong-middle-flag", dict(metadata, is_error=True), "contradictory Bash"),
                ("interrupted", dict(metadata, tool_use_result=dict(outcome, interrupted=True)), "uninterrupted exit"),
                ("background", dict(metadata, tool_use_result=dict(outcome, backgroundTaskId="fixture")),
                 "unrecognized Bash result"),
                ("missing-output", dict(metadata, tool_use_result=dict(outcome, stdout=None)),
                 "invalid or ambiguous Bash output"),
                 ("both-streams", dict(metadata, tool_use_result=dict(outcome, stderr=OUTPUT)), "Bash output contradicts"),
                ("conflicting-output", dict(metadata, raw_tool_result=dict(raw, content="different")),
                 "Bash output contradicts"),
            )),
        ):
            with self.subTest(name=name):
                self.output = self.parent / f"source-{name}"
                trial = write_atif_trial(self.parent, [atif_step([atif_bash(call_id)], [result], **changes)],
                                         name=f"{TRIAL}-{name}")
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                           trial.name, call_id, reason)

    def test_raw_bash_arguments_must_agree_without_changing_exec_options(self):
        call_id = "call-bash"
        arguments = dict(atif_bash(call_id)["arguments"], description="Example",
                         timeout=BASH_TIMEOUT_MS, dangerouslyDisableSandbox=False)
        for name, raw, accepted in (
            ("different-command", dict(arguments, command="printf different"), False),
            ("different-type", dict(arguments, timeout=float(BASH_TIMEOUT_MS)), False),
            ("missing-option", {"command": SCRIPT}, False),
            ("matched", dict(reversed(list(arguments.items()))), True),
        ):
            with self.subTest(name=name):
                self.output = self.parent / f"source-{name}"
                call = dict(atif_bash(call_id), arguments=arguments, extra={"raw_arguments": raw})
                trial = write_atif_trial(self.parent, [atif_step([call], [atif_bash_result(call_id)])],
                                         name=f"{TRIAL}-{name}")
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                if not accepted:
                    self.assert_no_publication(converted, trial.name, call_id, "raw_arguments contradict")
                    continue
                self.assertEqual(converted.returncode, 0, converted.stderr)
                record = json.loads((self.output / trial.name / "bridge" / "tool-calls.jsonl").read_bytes())
                self.assertEqual(record["argv"], ["/bin/bash", "-c", SCRIPT])
                for option in ("description", "timeout", "dangerouslyDisableSandbox"):
                    self.assertNotIn(option, record)

    def test_literal_update_exports_one_chunk_without_a_prior_add(self):
        path = "/app/sample note.txt"
        call_id = "call-update"
        patch = (f"*** Begin Patch\n*** Update File: {path}\n@@\n"
                 ' keep  \n-old café  \n+new "$HOME"  \n \n*** End Patch')
        for adjacent_add in (False, True):
            with self.subTest(adjacent_add=adjacent_add):
                name = "adjacent-add" if adjacent_add else "standalone"
                steps = [atif_update_step(call_id, patch, "" if adjacent_add else "\n")]
                if adjacent_add:
                    add = f"*** Begin Patch\n*** Add File: {path}\n+ keep\n+different\n*** End Patch"
                    steps.insert(0, atif_add_step("call-add", add))
                trial = write_atif_trial(self.parent, steps, name=name, agent_name=CODEX_AGENT,
                                         agent_version=UPDATE_AGENT_VERSION)
                self.output = self.parent / f"source-{name}"
                if not adjacent_add:
                    self.assert_no_publication(self.invoke("--harbor-trial", trial), trial.name, call_id,
                                               "missing Update File response comparison evidence")
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                self.assertEqual(converted.returncode, 0, converted.stderr)
                log = self.output / trial.name / "bridge" / "tool-calls.jsonl"
                records = [json.loads(line) for line in log.read_bytes().splitlines()]
                self.assertEqual([row["operation_class"] for row in records],
                                 ["add", "update"] if adjacent_add else ["update"])
                self.assertEqual(records[-1], {
                    "operation_class": "update", "status": "completed", "path": path,
                    "update": {"before": "keep  \nold café  \n\n", "after": 'keep  \nnew "$HOME"  \n\n'},
                    "sequence": len(steps), "run_id": RUN, "task_id": trial.name, "sandbox_id": THREAD,
                    "tool_call_id": call_id, "stdin_encoding": "utf-8", "step_target_at": START,
                })

    def test_literal_update_exports_two_ordered_chunks(self):
        root = self.parent / "job"
        path = "/app/sample note.txt"
        call_id = "call-two-chunks"
        patch = (f"*** Begin Patch\n*** Update File: {path}\n@@\n"
                 "-old café\n+new label\n+more\n@@\n keep  \n-old tail\n+new tail\n*** End Patch")
        trial = write_atif_trial(root, [atif_update_step(call_id, patch)], agent_name=CODEX_AGENT,
                                 agent_version=UPDATE_AGENT_VERSION)
        write_atif_run_result(root, trial)
        for mode, source in (("--harbor-trial", trial), ("--harbor-run", root)):
            with self.subTest(mode=mode):
                self.output = self.parent / mode.removeprefix("--")
                self.assert_no_publication(self.invoke(mode, source), call_id,
                                           "missing Update File response comparison evidence")
                converted = self.invoke(mode, source, "--drop-response-check")
                self.assertEqual(converted.returncode, 0, converted.stderr)
                log = self.output / trial.name / "bridge" / "tool-calls.jsonl"
                self.assertEqual([json.loads(line) for line in log.read_bytes().splitlines()], [{
                    "operation_class": "update", "status": "completed", "path": path,
                    "update": {"before": "old café\n", "after": "new label\nmore\n",
                               "second": {"before": "keep  \nold tail\n", "after": "keep  \nnew tail\n"}},
                    "sequence": FIRST_STEP_ID, "run_id": RUN, "task_id": trial.name, "sandbox_id": THREAD,
                    "tool_call_id": call_id, "stdin_encoding": "utf-8", "step_target_at": START,
                }])

    def test_alternate_add_wrapper_diagnoses_only_proved_rejection(self):
        call_id = "alternate-add"
        patch = "*** Begin Patch\n*** Add File: /fixtures/sample.txt\n+sample\n*** End Patch"
        wrapper = UPDATE_WRAPPERS["bound"]
        script = wrapper.format(json.dumps(patch))
        reason = "unsupported Add File wrapper layout"
        old_reason = "unsupported Update File patch"
        root = self.parent / "add-run"
        blocked = write_atif_image_trial(root, [atif_alternate_update_step(call_id, script)], name="z-blocked")
        valid = write_atif_image_trial(root, [atif_update_step("canonical-add", patch)], name="a-valid")
        write_atif_run_result(root, valid, blocked)
        for mode, source, options in (
            ("--harbor-trial", blocked, ()),
            ("--harbor-trial", blocked, ("--drop-response-check",)),
            ("--harbor-run", root, ("--drop-response-check",)),
        ):
            with self.subTest(mode=mode, options=options):
                converted = self.invoke(mode, source, *options)
                self.assert_no_publication(converted)
                self.assertEqual(converted.stderr, f"{source.name!r}: trial {blocked.name!r}: call {call_id}: {reason}\n")

        for label, source, content in (
            ("inline", UPDATE_WRAPPERS["inline"].format(json.dumps(patch)), PLAN_RESULT),
            ("patch-final-lf", wrapper.format(json.dumps(patch + "\n")), PLAN_RESULT),
            ("relative-path", wrapper.format(json.dumps(patch.replace("/fixtures/", ""))), PLAN_RESULT),
            ("malformed-receipt", script, PLAN_RESULT.replace("'{}'", "'sample'")),
            ("integer-wall", script, PLAN_RESULT.replace("0.0", "0")),
        ):
            with self.subTest(label=label):
                step = atif_alternate_update_step(call_id, source)
                step["observation"]["results"][0]["content"] = content
                trial = write_atif_image_trial(self.parent, [step], name=label)
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                self.assert_no_publication(converted, f"call {call_id}: {old_reason}")

    def test_alternate_update_wrappers_export_the_same_single_operation(self):
        path = "/app/sample note.txt"
        before, after = 'old "label" \\ café\n', 'new "label" \\\\ café\n'
        patch = f"*** Begin Patch\n*** Update File: {path}\n@@\n-{before}+{after}*** End Patch"
        literal = json.dumps(patch, ensure_ascii=False)
        steps = [atif_update_step("canonical", patch)]
        for name, wrapper in UPDATE_WRAPPERS.items():
            step = atif_alternate_update_step(name, wrapper.format(literal))
            step.update(timestamp=LATER, step_id=len(steps) + FIRST_STEP_ID)
            steps.append(step)
        trial = write_atif_trial(self.parent, steps, agent_name=CODEX_AGENT, agent_version=UPDATE_AGENT_VERSION)
        converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
        self.assertEqual(converted.returncode, 0, converted.stderr)
        log = self.output / trial.name / "bridge" / "tool-calls.jsonl"
        rows = [json.loads(line) for line in log.read_bytes().splitlines()]
        self.assertEqual(rows, [
            {
                "operation_class": "update", "status": "completed", "path": path,
                "update": {"before": before, "after": after},
                "sequence": sequence, "run_id": RUN, "task_id": trial.name, "sandbox_id": THREAD,
                "tool_call_id": call_id, "stdin_encoding": "utf-8",
                "step_target_at": START if call_id == "canonical" else LATER,
            }
            for sequence, call_id in enumerate(("canonical", *UPDATE_WRAPPERS), start=FIRST_STEP_ID)
        ])

    def test_alternate_update_wrappers_reject_unproved_effects(self):
        call_id = "call-update"
        header = "*** Begin Patch\n*** Update File: /app/file\n"
        chunk = "@@\n-old\n+new\n"
        end = "*** End Patch"
        patch = header + chunk + end
        literal = json.dumps(patch)
        bound = UPDATE_WRAPPERS["bound"].format(literal)
        captured = UPDATE_WRAPPERS["next-line"].format(literal)
        inline = UPDATE_WRAPPERS["inline"]
        for name, source, change in (
            ("wrong-bound-input", bound.replace("apply_patch(p)", "apply_patch(patch)"), None),
            ("wrong-result-binding", captured.replace("text(result)", "text(r)"), None),
            ("extra-call", bound + inline.format(literal), None),
            ("extra-display", captured + "text(result);\n", None),
            ("unverified-eof", inline.format(literal).removesuffix("\n"), None),
            ("computed-argument", inline.format(literal + ' + ""'), None),
            ("contradictory-receipt", inline.format(literal), lambda step: step["observation"]["results"][0].update(
                content=PLAN_RESULT.replace("completed", "failed"))),
            ("contradictory-source", bound, lambda step: step["extra"]["tool_call_details"][call_id].update(
                raw_arguments=bound.removesuffix("\n"))),
            ("missing-cache-count", captured, lambda step: step["metrics"].pop("cached_tokens")),
            ("checked", inline.format(literal), None),
            ("relative", inline.format(json.dumps(patch.replace("/app/file", "file"))), None),
            ("named-chunk", captured.replace("@@", "@@ context"), None),
            ("mixed-batch", inline.format(json.dumps(header + chunk + "*** Delete File: /app/other\n" + end)), None),
            ("delete", inline.format(json.dumps("*** Begin Patch\n*** Delete File: /app/file\n" + end)), None),
            *((f"add-{layout}", UPDATE_WRAPPERS[layout].format(json.dumps(
                "*** Begin Patch\n*** Add File: /app/file\n+sample\n" + end)), None)
              for layout in ("bound", "inline")),
        ):
            with self.subTest(name=name):
                step = atif_alternate_update_step(call_id, source)
                if change:
                    change(step)
                trial = write_atif_trial(self.parent, [step], name=name, agent_name=CODEX_AGENT,
                                         agent_version=UPDATE_AGENT_VERSION)
                options = () if name == "checked" else ("--drop-response-check",)
                reasons = ("missing Update File response comparison evidence",) if not options else ()
                self.assert_no_publication(self.invoke("--harbor-trial", trial, *options),
                                           trial.name, call_id, *reasons)

    def test_literal_update_rejects_unproved_source_effects(self):
        call_id = "call-update"
        header = "*** Begin Patch\n*** Update File: /app/file\n"
        chunk = "@@\n-old\n+new\n"
        end = "*** End Patch"
        for name, patch, change in (
            ("relative", header.replace("/app/file", "file") + chunk + end, None),
            ("move", header + "*** Move to: /app/other\n" + chunk + end, None),
            ("eof", header + chunk + "*** End of File\n" + end, None),
            ("named", header + chunk.replace("@@", "@@ context") + end, None),
            ("implicit", header + chunk.removeprefix("@@\n") + end, None),
            ("duplicate-preimage", header + chunk + chunk + end, None),
            ("third-chunk", header + chunk + "@@\n-tail\n+end\n@@\n-leaf\n+page\n" + end, None),
            ("named-second", header + chunk + "@@ tail\n-tail\n+end\n" + end, None),
            ("empty-second", header + chunk + "@@\n" + end, None),
            ("delete-second", header + chunk + "@@\n-tail\n" + end, None),
            ("insert-second", header + chunk + "@@\n+tail\n" + end, None),
            ("equal-second", header + chunk + "@@\n-tail\n+tail\n" + end, None),
            ("equal-first", header + "@@\n-tail\n+tail\n" + chunk + end, None),
            ("second-file", header + chunk + "*** Delete File: /app/other\n" + end, None),
            ("pure-insert", header + "@@\n+new\n" + end, None),
            ("crlf", header + chunk.replace("\n", "\r\n") + end, None),
            ("failed", header + chunk + end, lambda step: step["observation"]["results"][0].update(
                content=PLAN_RESULT.replace("completed", "failed"))),
            ("running", header + chunk + end, lambda step: step["extra"]["tool_call_details"][call_id].update(
                status="running")),
            ("contradiction", header + chunk + end, lambda step: step["extra"]["tool_call_details"][call_id].update(
                raw_arguments="different")),
            ("extra-effect", header + chunk + end, lambda step: step["tool_calls"][0]["arguments"].update(
                input=step["tool_calls"][0]["arguments"]["input"] + "text('other');")),
            ("same-step-call", header + chunk + end, lambda step: (
                step["tool_calls"].append(atif_bash("call-other")),
                step["observation"]["results"].append(atif_bash_result("call-other")))),
        ):
            with self.subTest(name=name):
                step = atif_update_step(call_id, patch)
                if change:
                    change(step)
                trial = write_atif_trial(self.parent, [step], name=name, agent_name=CODEX_AGENT,
                                         agent_version=UPDATE_AGENT_VERSION)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                           trial.name, call_id)

    def test_literal_update_requires_explicit_agent_and_exact_envelope(self):
        call_id = "call-update"
        patch = "*** Begin Patch\n*** Update File: /app/file\n@@\n-old\n+new\n*** End Patch"
        for name, change in (
            ("missing-agent", lambda doc, step: doc.pop("agent")),
            ("wrong-agent", lambda doc, step: doc["agent"].update(name="other")),
            ("missing-atif-version", lambda doc, step: doc["agent"].pop("version")),
            ("unsupported-atif-version", lambda doc, step: doc["agent"].update(version="unsupported")),
            ("missing-source", lambda doc, step: step.pop("source")),
            ("wrong-source", lambda doc, step: step.update(source="hook")),
            ("step-hook", lambda doc, step: step.update(hooks={"dispatch": "unexpected"})),
            ("step-extra-hook", lambda doc, step: step["extra"].update(hook="unexpected")),
            ("missing-cache-count", lambda doc, step: step["metrics"].pop("cached_tokens")),
            ("extra-counter", lambda doc, step: step["metrics"]["extra"].update(hook="unexpected")),
            ("request-hook", lambda doc, step: step["tool_calls"][0].update(extra={"hook": "unexpected"})),
            ("request-extra", lambda doc, step: step["tool_calls"][0].update(extra={"tool_use_name": "exec"})),
            ("observation-hook", lambda doc, step: step["observation"].update(hook="unexpected")),
            ("result-hook", lambda doc, step: step["observation"]["results"][0].update(extra={"hook": "unexpected"})),
            ("detail-hook", lambda doc, step: step["extra"]["tool_call_details"][call_id].update(hook="unexpected")),
            ("missing-correlation", lambda doc, step: step["extra"].pop("api_call_id")),
            ("empty-correlation", lambda doc, step: step["extra"].update(codex_turn_id="")),
        ):
            with self.subTest(name=name):
                step = atif_update_step(call_id, patch)
                trial = write_atif_trial(self.parent, [step], name=name, agent_name=CODEX_AGENT,
                                         agent_version=UPDATE_AGENT_VERSION)
                path = trial / "agent" / "trajectory.json"
                document = json.loads(path.read_bytes())
                change(document, document["steps"][0])
                write_json(path, document)
                self.output = self.parent / f"source-{name}"
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                           trial.name, call_id)

    def test_literal_update_requires_matching_harbor_version(self):
        call_id = "call-update"
        patch = "*** Begin Patch\n*** Update File: /app/file\n@@\n-old\n+new\n*** End Patch"
        for name, change in (
            ("missing-version", lambda info: info.pop("version")),
            ("wrong-version", lambda info: info.update(version="unsupported")),
        ):
            with self.subTest(name=name):
                trial = write_atif_trial(self.parent, [atif_update_step(call_id, patch)],
                                         name=name, agent_name=CODEX_AGENT, agent_version=UPDATE_AGENT_VERSION)
                path = trial / "result.json"
                result = json.loads(path.read_bytes())
                change(result["agent_info"])
                write_json(path, result)
                self.output = self.parent / f"source-{name}"
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                           trial.name, call_id)

    def test_successful_literal_add_requires_opt_out_and_keeps_exact_bytes(self):
        call_id = "call-add"
        patch = '*** Begin Patch\n*** Add File: /app/example.txt\n+  café "$HOME" \\  \n+\n++end\n*** End Patch'
        step = atif_add_step(call_id, patch)
        request, = step["tool_calls"]
        request["extra"] = {"raw_arguments": dict(request["arguments"])}
        trial = write_atif_trial(self.parent, [step])
        self.assert_no_publication(self.invoke("--harbor-trial", trial), trial.name, call_id,
                                   "missing Add File response comparison evidence")
        converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
        self.assertEqual(converted.returncode, 0, converted.stderr)
        bridge = self.output / trial.name / "bridge"
        record = json.loads((bridge / "tool-calls.jsonl").read_bytes())
        body = '  café "$HOME" \\  \n\n+end\n'
        self.assertEqual(record, {
            "operation_class": "add", "status": "completed", "path": "/app/example.txt",
            "stdin": body, "stdin_bytes": len(body.encode()), "sequence": 1, "run_id": RUN,
            "task_id": trial.name, "sandbox_id": THREAD, "tool_call_id": call_id,
            "stdin_encoding": "utf-8", "step_target_at": START,
        })
        self.assertIs(json.loads((bridge / "runtime.json").read_bytes())["response_check"], False)

    def test_capture_display_add_keeps_exact_path_and_bytes(self):
        path = "/app/sample note.txt"
        patch = f"*** Begin Patch\n*** Add File: {path}\n+  café  \n+\n++sample\n*** End Patch"
        body = "  café  \n\n+sample\n"
        for layout, tail in ADD_CAPTURE_TAILS.items():
            with self.subTest(layout=layout):
                call_id = f"call-add-{layout}"
                self.output = self.parent / f"source-{layout}"
                step = atif_add_capture_step(call_id, patch, tail)
                step["message"] = "" if layout == "next-line" else '{"hooks":["sample note"]}'
                trial = write_atif_trial(self.parent, [step], name=layout)
                self.assert_no_publication(self.invoke("--harbor-trial", trial), trial.name, call_id,
                                           "missing Add File response comparison evidence")
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                self.assertEqual(converted.returncode, 0, converted.stderr)
                bridge = self.output / trial.name / "bridge"
                record = json.loads((bridge / "tool-calls.jsonl").read_bytes())
                self.assertEqual(record, {
                    "operation_class": "add", "status": "completed", "path": path,
                    "stdin": body, "stdin_bytes": len(body.encode()), "sequence": 1, "run_id": RUN,
                    "task_id": trial.name, "sandbox_id": THREAD, "tool_call_id": call_id,
                    "stdin_encoding": "utf-8", "step_target_at": START,
                })
                self.assertIs(json.loads((bridge / "runtime.json").read_bytes())["response_check"], False)

    def test_capture_display_add_rejects_other_effects_or_malformed_input(self):
        call_id = "call-add"
        path = "/app/sample.txt"
        prefix = f"*** Begin Patch\n*** Add File: {path}\n"
        patch = prefix + "+sample\n*** End Patch"
        tail = ADD_CAPTURE_TAILS["same-line"]
        for name, source, ending, reason in (
            ("other-binding", patch, tail.replace("text(r)", "text(result)"), "Add File wrapper"),
            ("other-effect", patch, tail + "text('sample');\n", "Add File wrapper"),
            ("prefix-effect", patch, ";\ntext('sample')" + tail, "Add File wrapper"),
            ("unverified-lf", patch, ADD_CAPTURE_TAILS["no-final-lf"] + "\n", "Add File wrapper"),
            ("second-add", patch.replace("*** End Patch", "*** Add File: /app/other.txt\n+other\n*** End Patch"),
             tail, "Add File patch line"),
            ("missing-end", prefix + "+sample\n", tail, "Add File patch"),
            ("embedded-nul", prefix + "+sample\0\n*** End Patch", tail, "Add File patch text"),
            ("parent-component", patch.replace(path, "/app/../sample.txt"), tail, "Add File path"),
        ):
            with self.subTest(name=name):
                step = atif_add_capture_step(call_id, source, ending)
                trial = write_atif_trial(self.parent, [step], name=name)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                           trial.name, call_id, reason)

        step = atif_add_capture_step(call_id, patch, tail)
        source = step["tool_calls"][0]["arguments"]["input"]
        source = source.replace(tail, ' + ""' + tail)
        step["tool_calls"][0]["arguments"]["input"] = source
        step["extra"]["tool_call_details"][call_id]["raw_arguments"] = source
        trial = write_atif_trial(self.parent, [step], name="computed-patch")
        self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                   trial.name, call_id, "Add File wrapper")

    def test_capture_display_add_rejects_inexact_linked_evidence(self):
        call_id = "call-add"
        patch = "*** Begin Patch\n*** Add File: /app/sample.txt\n+sample\n*** End Patch"
        tail = ADD_CAPTURE_TAILS["same-line"]
        for name, change, reason in (
            ("missing-link", lambda o, r, d: o["results"].clear(), "missing observation"),
            ("wrong-link", lambda o, r, d: r.update(source_call_id="call-unknown"), "observation has no request"),
            ("duplicate-link", lambda o, r, d: o["results"].append(dict(r)), "duplicate observation"),
            ("extra-observation-field", lambda o, r, d: o.update(extra={}), "Add File capture step"),
            ("extra-result-field", lambda o, r, d: r.update(extra={}), "Add File completion"),
            ("wrong-output", lambda o, r, d: r.update(content=PLAN_RESULT.replace("'{}'", "'sample'")),
             "Add File completion"),
            ("extra-output", lambda o, r, d: r.update(content=PLAN_RESULT[:-1] + ", "
                                                      "{'type': 'input_text', 'text': '{}'}]"),
             "Add File completion"),
            ("missing-repeat", lambda o, r, d: d.pop("raw_arguments"), "Add File raw_arguments"),
            ("repeat-missing-lf", lambda o, r, d: d.update(raw_arguments=d["raw_arguments"].removesuffix("\n")),
             "Add File raw_arguments"),
            ("wrong-status", lambda o, r, d: d.update(status="failed"), "Add File status"),
            ("missing-status", lambda o, r, d: d.pop("status"), "Add File status"),
            ("extra-detail", lambda o, r, d: d.update(cwd=WORKDIR), "Add File capture tool_call_details"),
        ):
            with self.subTest(name=name):
                step = atif_add_capture_step(call_id, patch, tail)
                observation = step["observation"]
                change(observation, observation["results"][0], step["extra"]["tool_call_details"][call_id])
                trial = write_atif_trial(self.parent, [step], name=name)
                for options in ((), ("--drop-response-check",)):
                    with self.subTest(options=options):
                        self.assert_no_publication(self.invoke("--harbor-trial", trial, *options),
                                                   trial.name, reason)

        step = atif_add_capture_step(call_id, patch, tail)
        other = atif_add_step("call-other", patch.replace("sample.txt", "other.txt"))
        step["tool_calls"].extend(other["tool_calls"])
        step["observation"]["results"].extend(other["observation"]["results"])
        step["extra"]["tool_call_details"].update(other["extra"]["tool_call_details"])
        trial = write_atif_trial(self.parent, [step], name="second-step-effect")
        for options in ((), ("--drop-response-check",)):
            self.assert_no_publication(self.invoke("--harbor-trial", trial, *options),
                                       trial.name, call_id, "Add File capture step")

    def test_capture_display_add_requires_exact_standalone_agent_metadata(self):
        call_id = "call-add"
        patch = "*** Begin Patch\n*** Add File: /app/sample.txt\n+sample\n*** End Patch"
        negative_tokens = -1
        for name, change, reason in (
            ("request-extra", lambda s, q, e: q.update(extra={"hooks": ["sample"]}), "capture request"),
            ("request-field", lambda s, q, e: q.update(hooks=["sample"]), "capture request"),
            ("outer-step-hooks", lambda s, q, e: s.update(hooks=["sample"]), "capture step"),
            ("unknown-outer-field", lambda s, q, e: s.update(dispatch={}), "capture step"),
            ("missing-outer-field", lambda s, q, e: s.pop("metrics"), "capture step"),
            ("step-hooks", lambda s, q, e: e.update(hooks=["sample"]), "capture step metadata"),
            ("step-field", lambda s, q, e: e.update(cwd=WORKDIR), "capture step metadata"),
            ("wrong-source", lambda s, q, e: s.update(source="user"), "capture step"),
            ("missing-source", lambda s, q, e: s.pop("source"), "capture step"),
            ("null-timestamp", lambda s, q, e: s.update(timestamp=None), "capture step"),
            ("structured-message", lambda s, q, e: s.update(message={"hooks": ["sample"]}), "capture step fields"),
            ("noninteger-step-id", lambda s, q, e: s.update(step_id="sample"), "capture step fields"),
            ("boolean-llm-count", lambda s, q, e: s.update(llm_call_count=True), "capture step fields"),
            ("nontext-model", lambda s, q, e: s.update(model_name={}), "capture step fields"),
            ("outer-metrics-hooks", lambda s, q, e: s["metrics"].update(hooks=["sample"]), "capture metrics"),
            ("nested-metrics-hooks", lambda s, q, e: s["metrics"]["extra"].update(hooks=["sample"]),
             "capture metrics"),
            ("missing-counter", lambda s, q, e: s["metrics"].pop("prompt_tokens"), "capture metrics"),
            ("missing-extra-counter", lambda s, q, e: s["metrics"]["extra"].pop("total_tokens"), "capture metrics"),
            ("boolean-counter", lambda s, q, e: s["metrics"].update(cached_tokens=False), "capture metrics"),
            ("boolean-extra-counter", lambda s, q, e: s["metrics"]["extra"].update(total_tokens=True),
             "capture metrics"),
            ("negative-counter", lambda s, q, e: s["metrics"].update(prompt_tokens=negative_tokens),
             "capture metrics"),
            ("missing-api-id", lambda s, q, e: e.pop("api_call_id"), "capture step metadata"),
            ("missing-turn-id", lambda s, q, e: e.pop("codex_turn_id"), "capture step metadata"),
            ("empty-api-id", lambda s, q, e: e.update(api_call_id=""), "capture step metadata"),
            ("nontext-turn-id", lambda s, q, e: e.update(codex_turn_id={}), "capture step metadata"),
            ("missing-detail", lambda s, q, e: e.pop("tool_call_details"), "Add File raw_arguments"),
            ("other-detail-link", lambda s, q, e: e["tool_call_details"].update({"call-other": {}}),
             "capture tool_call_details"),
        ):
            step = atif_add_capture_step(call_id, patch, ADD_CAPTURE_TAILS["same-line"])
            change(step, step["tool_calls"][0], step["extra"])
            self.assert_rejects_standalone_step(step, name, name, call_id, reason)

    def test_add_relative_path_cannot_use_session_or_shell_workdir(self):
        call_id = "call-relative-add"
        patch = "*** Begin Patch\n*** Add File: sample.txt\n+sample\n*** End Patch"
        earlier = atif_wrapper_step("call-shell", WRAPPER_NO_WAIT_DEFAULT, "sample")
        for name, step in (
            ("relative-direct", atif_add_step(call_id, patch)),
            ("relative-capture", atif_add_capture_step(call_id, patch, ADD_CAPTURE_TAILS["same-line"])),
        ):
            with self.subTest(name=name):
                step["extra"].pop("cwd", None)
                step["timestamp"] = LATER
                trial = write_atif_trial(self.parent, [earlier, step], name=name)
                trajectory = trial / "agent" / "trajectory.json"
                document = json.loads(trajectory.read_bytes())
                document["agent"] = {"extra": {"cwd": WORKDIR}}
                write_json(trajectory, document)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                           trial.name, call_id, "Add File path")

    def test_literal_add_rejects_unsupported_or_conflicting_evidence(self):
        call_id = "call-add"
        prefix = "*** Begin Patch\n*** Add File: /app/example.txt\n"
        end = "*** End Patch"
        patch = prefix + "+example\n" + end
        for name, source, change, reason in (
            ("mixed", patch, lambda a, r, d: a.update(input=a["input"] + "text('extra');"),
             "unsupported tool request"),
            ("missing-metadata", patch, lambda a, r, d: d.clear(), "Add File raw_arguments"),
            ("input-conflict", patch, lambda a, r, d: d.update(raw_arguments="different"), "Add File raw_arguments"),
            ("failed-status", patch, lambda a, r, d: d.update(status="failed"), "Add File status"),
            ("failed-result", patch, lambda a, r, d: r.update(content=PLAN_RESULT.replace("completed", "failed")),
             "Add File completion"),
            ("extra-output", patch, lambda a, r, d: r.update(content=PLAN_RESULT.replace("'{}'", "'other'")),
             "Add File completion"),
            ("display-only", patch, lambda a, r, d: r.update(content="Script completed\nOutput:\n{}"),
             "Add File completion"),
            ("wrong-link", patch, lambda a, r, d: r.update(source_call_id="other"), "observation has no request"),
            ("second-section", prefix + "+text\n*** Delete File: /app/other\n" + end, None, "Add File patch"),
            ("bad-line", prefix + "not an add line\n" + end, None, "Add File patch"),
            ("relative", patch.replace("/app/example.txt", "example.txt"), None, "Add File path"),
            ("parent", patch.replace("/app/example.txt", "/app/../example.txt"), None, "Add File path"),
        ):
            with self.subTest(name=name):
                step = atif_add_step(call_id, source)
                result = step["observation"]["results"][0]
                if change:
                    change(step["tool_calls"][0]["arguments"], result, step["extra"]["tool_call_details"][call_id])
                trial = write_atif_trial(self.parent, [step], name=name)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                           trial.name, result["source_call_id"], reason)

    def test_plain_foreground_requires_dispatch_evidence_and_keeps_source_order(self):
        first_id, next_id = "plain-first", "plain-next"
        script = WRAPPER_NO_WAIT.replace('printf café', 'printf sample')
        first = atif_terminal_step(first_id, script, "")
        following = dict(atif_terminal_step(next_id, WRAPPER_NO_WAIT_DEFAULT, "sample"),
                         timestamp=LATER, step_id=FIRST_STEP_ID + 1)
        trial = write_atif_trial(self.parent, [first, following], agent_name=CODEX_AGENT)
        self.assert_no_publication(self.invoke("--harbor-trial", trial),
                                   first_id, "wrapper response comparison evidence")
        converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
        self.assertEqual(converted.returncode, 0, converted.stderr)
        log = self.output / trial.name / "bridge" / "tool-calls.jsonl"
        self.assertEqual([json.loads(line) for line in log.read_bytes().splitlines()], [
            dict(operation_class="foreground_wrapper", status="completed", tool_call_id=call_id,
                 sequence=sequence, run_id=RUN, task_id=trial.name, sandbox_id=THREAD,
                 step_target_at=at, wrapper=dict(script=source, login=False, workdir=WORKDIR))
            for sequence, (call_id, source, at) in enumerate(
                ((first_id, script, START), (next_id, WRAPPER_NO_WAIT_DEFAULT, LATER)), FIRST_STEP_ID)
        ])

    def test_plain_foreground_rejects_unproved_dispatch_atomically(self):
        call_id = "plain"
        for label, source, change, reason in (
            ("wrong-binding", WRAPPER_NO_WAIT.replace("text(r.output)", "text(other.output)"), None, "unsupported wrapper"),
            ("local-wait", WRAPPER_WAIT, None, "local wait"),
            ("hook", WRAPPER_NO_WAIT, lambda s, r: s["extra"].update(hooks=[]), "plain foreground details"),
            ("unknown-metrics", WRAPPER_NO_WAIT, lambda s, r: s["metrics"].update(hook=[]), "step metadata"),
            ("failed", WRAPPER_NO_WAIT, lambda s, r: r.update(content=r["content"].replace("completed", "failed")),
             "completion envelope"),
            ("running", WRAPPER_NO_WAIT, lambda s, r: r.update(content=r["content"].replace("completed", "running")),
             "completion envelope"),
            ("link", WRAPPER_NO_WAIT, lambda s, r: r.update(source_call_id="other"), "observation has no request"),
            ("status", WRAPPER_NO_WAIT,
             lambda s, r: s["extra"]["tool_call_details"][call_id].update(status="running"), "plain foreground details"),
        ):
            with self.subTest(label=label):
                step = atif_terminal_step(call_id, source, "")
                if change:
                    change(step, step["observation"]["results"][0])
                self.output = self.parent / f"export-{label}"
                trial = write_atif_trial(self.parent, [step], name=label, agent_name=CODEX_AGENT)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"), reason)

    def test_plain_foreground_keeps_raw_control_order_and_uses_distinct_namespaces(self):
        plain_id, opaque_id, outer_id, earlier_id = "plain", "dynamic-poll", "outer-wait", "earlier"
        plain = atif_terminal_step(plain_id, WRAPPER_NO_WAIT, str(PAIR_SESSION))
        opaque = atif_terminal_step(opaque_id, 'text(await tools.write_stdin({session_id:selected,chars:""}));', "")
        earlier = atif_terminal_step(earlier_id, 'text("unproved");', "")
        outer = atif_terminal_step(outer_id, "unused", "")
        outer["tool_calls"][0].update(function_name="wait", arguments=dict(cell_id=PAIR_SESSION))
        pair = atif_foreground_pair()
        for label, steps, blocker, witness in (
            ("opaque", [plain, opaque], plain_id, opaque_id),
            ("opaque without receipt", [plain, dict(opaque, observation=None)], plain_id, opaque_id),
            ("outer", [plain, outer], plain_id, outer_id),
            ("earlier", [earlier, plain, opaque], earlier_id, None),
            ("unrelated", [plain, *pair], None, None),
        ):
            with self.subTest(label=label):
                self.output = self.parent / f"export-{label}"
                trial = write_atif_trial(self.parent, steps, name=label, agent_name=CODEX_AGENT,
                                         agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                if witness:
                    self.assert_no_publication(converted, f"call {blocker}:", "UNPROVEN_WAIT", f"call {witness}")
                elif blocker:
                    self.assert_no_publication(converted, f"call {blocker}:", "unsupported tool request")
                    self.assertNotIn("UNPROVEN_WAIT", converted.stderr)
                else:
                    self.assertEqual(converted.returncode, 0, converted.stderr)
                    log = self.output / trial.name / "bridge" / "tool-calls.jsonl"
                    records = [json.loads(line) for line in log.read_bytes().splitlines()]
                    self.assertEqual([record["tool_call_id"] for record in records], [plain_id, PAIR_PRODUCER])
                    self.assertNotIn("covered_observer", records[0])
                    self.assertEqual(records[1]["covered_observer"]["tool_call_id"], PAIR_OBSERVER)

    def check_plain_control_cli(self, mode, label, steps):
        root = self.parent / f"{mode}-{label}"
        self.output = root.with_name(root.name + "-export")
        trial = write_atif_trial(root, steps, name="z-sample", agent_name=CODEX_AGENT)
        if mode == "--harbor-run":
            valid = write_atif_trial(root, [atif_terminal_step("independent", WRAPPER_NO_WAIT, "")],
                                     name="a-valid", agent_name=CODEX_AGENT)
            write_atif_run_result(root, valid, trial)
        return self.invoke(mode, root if mode == "--harbor-run" else trial, "--drop-response-check")

    def test_plain_foreground_rejects_unproved_pid_lifetime(self):
        def shell(call_id, command, **fields):
            script = ("const r = await tools.exec_command("
                      + json.dumps(dict(cmd=command, workdir=WORKDIR, yield_time_ms=TERMINAL_YIELD_MS))
                      + ");\ntext(r.output);\n")
            return dict(atif_terminal_step(call_id, script, ""), **fields)

        pidfile = "/app/pid"
        hold_seconds = 10
        producer = shell("producer", f"""printf '%s\\n' "$$" > {pidfile}; exec sleep {hold_seconds}""")
        second_writer = shell("second-writer", f"echo $$ > {pidfile}; sleep {hold_seconds}",
                              step_id=FIRST_STEP_ID + 1)
        replacement = shell("replacement", f"printf 'sample\\n' > {pidfile}", step_id=FIRST_STEP_ID + 1)
        ordinary = shell("ordinary", f"sleep {hold_seconds} & wait; printf 'sample'")
        unmatched = shell("unmatched", 'kill -0 "$(cat /app/other.pid)"', timestamp=LATER,
                          step_id=FIRST_STEP_ID + 1)
        earlier = atif_terminal_step("first-blocker", 'text({message:"unproved"});', "")
        probe = f'kill -0 "$(cat {pidfile})"'
        late_consumer = shell("consumer", probe, timestamp=LATER, step_id=second_writer["step_id"] + 1)

        for mode in ("--harbor-trial", "--harbor-run"):
            for label, operation in (("default", 'kill "$(cat /app/pid)"'), ("TERM", f'kill -TERM "$(cat {pidfile})"'),
                                     ("probe", probe)):
                with self.subTest(mode=mode, case=label):
                    consumer = shell("consumer", operation, timestamp=LATER, step_id=FIRST_STEP_ID + 1)
                    converted = self.check_plain_control_cli(mode, label, [producer, consumer])
                    self.assert_no_publication(converted, "call producer: UNPROVEN_WAIT", "call consumer")
                    self.assertNotIn("EXCLUDE_LIVE_INTERLEAVE", converted.stderr)
            with self.subTest(mode=mode, case="earlier"):
                converted = self.check_plain_control_cli(mode, "earlier", [producer, earlier, late_consumer])
                self.assert_no_publication(converted, "call first-blocker: unsupported tool request or outcome")
                self.assertNotIn("UNPROVEN_WAIT", converted.stderr)
            for label, intervening in (("recognizable writer", second_writer), ("possible replacement", replacement)):
                with self.subTest(mode=mode, case=label):
                    converted = self.check_plain_control_cli(mode, label, [producer, intervening, late_consumer])
                    self.assert_no_publication(converted, "call producer: UNPROVEN_WAIT", "call consumer")
                    self.assertNotIn("EXCLUDE_LIVE_INTERLEAVE", converted.stderr)
            with self.subTest(mode=mode, case="ordinary"):
                converted = self.check_plain_control_cli(mode, "ordinary", [ordinary, producer, unmatched])
                self.assertEqual(converted.returncode, 0, converted.stderr)

    def test_plain_foreground_attributes_only_plausible_raw_controls(self):
        plain = atif_terminal_step("producer", WRAPPER_NO_WAIT_DEFAULT, "")
        display = atif_terminal_step("unsupported-display", 'text({example:"await tools .write_stdin(...)"});', "")
        poll = atif_terminal_step("possible-poll", 'text(await tools[selectTool]({session_id:selected,chars:""}));', "")
        spaced = atif_terminal_step("spaced-poll", 'text(await tools .write_stdin({session_id:selected,chars:""}));', "")
        for mode in ("--harbor-trial", "--harbor-run"):
            for label, later, blocker, reason, witness in (
                ("display", [display], "unsupported-display", "unsupported tool request or outcome", None),
                ("display before poll", [display, poll], "unsupported-display", "unsupported tool request or outcome", None),
                ("poll", [poll], "producer", "UNPROVEN_WAIT", "possible-poll"),
                ("poll without receipt", [dict(poll, observation=None)], "producer", "UNPROVEN_WAIT", "possible-poll"),
                ("spaced member access", [spaced], "producer", "UNPROVEN_WAIT", "spaced-poll"),
            ):
                with self.subTest(mode=mode, case=label):
                    converted = self.check_plain_control_cli(mode, label, [plain, *later])
                    self.assert_no_publication(converted, f"call {blocker}: {reason}")
                    if witness:
                        self.assertIn(f"call {witness}", converted.stderr)
                        self.assertNotIn("EXCLUDE_LIVE_INTERLEAVE", converted.stderr)
                    else:
                        self.assertNotIn("UNPROVEN_WAIT", converted.stderr)
                        self.assertNotIn("call possible-poll", converted.stderr)

    def test_shell_wrappers_require_opt_out_and_preserve_the_script(self):
        cases = (
            ("no-wait-default", WRAPPER_NO_WAIT_DEFAULT, False, WORKDIR, ("output 'with' quotes",)),
            ("empty-wait-default", WRAPPER_WAIT_DEFAULT, False, WORKDIR + "/", ("", "line\n'\"\\\0")),
            ("no-wait", WRAPPER_NO_WAIT, False, WORKDIR, ("output 'with' quotes",)),
            ("empty-wait", WRAPPER_WAIT, True, WORKDIR + "/", ("", "line\n'\"\\\0")),
        )
        steps = [
            atif_wrapper_step(call_id, script, *chunks)
            for call_id, script, _, _, chunks in cases
        ]
        del steps[0]["extra"]["tool_call_details"]
        trial = write_atif_trial(self.parent, steps)
        converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
        self.assertEqual(converted.returncode, 0, converted.stderr)
        bridge = self.output / trial.name / "bridge"
        self.assertIs(json.loads((bridge / "runtime.json").read_bytes())["response_check"], False)
        records = [json.loads(line) for line in (bridge / "tool-calls.jsonl").read_bytes().splitlines()]
        self.assertEqual(records, [
            dict(operation_class="wrapper", status="completed", tool_call_id=call_id,
                 sequence=sequence, run_id=RUN, task_id=trial.name, sandbox_id=THREAD,
                 step_target_at=START, wrapper=dict(script=script, login=login, workdir=workdir))
            for sequence, (call_id, script, login, workdir, _) in enumerate(cases, 1)
        ])
        for record, (_, _, login, _, _) in zip(records, cases, strict=True):
            self.assertIs(record["wrapper"]["login"], login)
        self.output = self.parent / "checked"
        self.assert_no_publication(self.invoke("--harbor-trial", trial),
                                   "no-wait-default", "wrapper response comparison evidence",
                                   "--drop-response-check")

    def test_terminal_wrapper_preserves_source_and_discards_display(self):
        cases = (
            ("bare", TERMINAL_SOURCE, dict(TERMINAL_DISPLAY, wall_time_seconds=0)),
            ("quoted", TERMINAL_QUOTED_SOURCE.replace("});\n", "}); \t").removesuffix("\n"),
             dict(TERMINAL_DISPLAY, exit_code=NONZERO, output="historical\0display")),
            ("no-cached-tokens", TERMINAL_SOURCE, TERMINAL_DISPLAY),
            ("tty-omitted", TERMINAL_QUOTED_SOURCE, TERMINAL_DISPLAY),
            ("tty-false", TERMINAL_TTY_FALSE_SOURCE, TERMINAL_DISPLAY),
        )
        for call_id, script, display in cases:
            with self.subTest(call_id=call_id):
                step = atif_terminal_step(call_id, script, json.dumps(display))
                if call_id == "no-cached-tokens":
                    del step["metrics"]["cached_tokens"]
                trial = write_atif_trial(self.parent, [step], name=call_id, agent_name=CODEX_AGENT)
                trajectory = trial / "agent" / "trajectory.json"
                original = trajectory.read_bytes()
                self.output = self.parent / f"checked-{call_id}"
                self.assert_no_publication(self.invoke("--harbor-trial", trial), call_id,
                                           "wrapper response comparison evidence", "--drop-response-check")
                self.output = self.parent / f"unchecked-{call_id}"
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                self.assertEqual(converted.returncode, 0, converted.stderr)
                bridge = self.output / trial.name / "bridge"
                self.assertIs(json.loads((bridge / "runtime.json").read_bytes())["response_check"], False)
                self.assertEqual([json.loads(line) for line in (bridge / "tool-calls.jsonl").read_bytes().splitlines()], [
                    dict(operation_class="wrapper", status="completed", tool_call_id=call_id,
                         sequence=FIRST_STEP_ID, run_id=RUN, task_id=trial.name, sandbox_id=THREAD,
                         step_target_at=START, wrapper=dict(script=script, login=False, workdir=WORKDIR))
                ])
                self.assertEqual(trajectory.read_bytes(), original)

    def test_terminal_wrapper_rejects_unproved_tty_forms(self):
        terminal = json.dumps(TERMINAL_DISPLAY)
        live = dict(TERMINAL_DISPLAY, session_id=FIRST_STEP_ID)
        del live["exit_code"]
        for name, script, display, reason in (
            ("true", TERMINAL_TTY_FALSE_SOURCE.replace(":false", ":true"), terminal, "wrapper option"),
            ("nonboolean", TERMINAL_TTY_FALSE_SOURCE.replace(":false", ':"false"'), terminal, "wrapper option"),
            ("duplicate", TERMINAL_TTY_FALSE_SOURCE.replace(":false", ':false,"tty":false'), terminal, "wrapper option"),
            ("computed", TERMINAL_TTY_FALSE_SOURCE.replace(":false", ":!true"), terminal, "wrapper option"),
            ("bare", TERMINAL_TTY_FALSE_SOURCE.replace('"tty":', "tty:"), terminal, "wrapper option"),
            ("text-output", TERMINAL_TTY_FALSE_SOURCE.replace(TERMINAL_PRINT, "text(r.output);"),
             terminal, "wrapper option"),
            ("live", TERMINAL_TTY_FALSE_SOURCE, json.dumps(live), "invalid terminal wrapper result"),
            ("untyped", TERMINAL_TTY_FALSE_SOURCE, "plain output", "invalid terminal wrapper result"),
            ("changed-source", TERMINAL_TTY_FALSE_SOURCE, terminal, "terminal wrapper details"),
        ):
            with self.subTest(name=name):
                step = atif_terminal_step(name, script, display)
                if name == "changed-source":
                    step["extra"]["tool_call_details"][name]["raw_arguments"] = TERMINAL_QUOTED_SOURCE
                trial = write_atif_trial(self.parent, [step], name=name, agent_name=CODEX_AGENT)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                           f"call {name}", reason)

    def test_typed_live_pty_diagnostic_requires_exact_linked_evidence(self):
        tty = ',"tty":true'
        before_tokens = TERMINAL_QUOTED_SOURCE.replace(',"max_output_tokens"', tty + ',"max_output_tokens"')
        before_yield = TERMINAL_QUOTED_SOURCE.replace(',"yield_time_ms"', tty + ',"yield_time_ms"')
        last = TERMINAL_TTY_FALSE_SOURCE.replace(":false", ":true")
        bare = TERMINAL_SOURCE.replace(",yield_time_ms", ",tty:true,yield_time_ms")
        live = dict(TERMINAL_DISPLAY, session_id=PAIR_SESSION)
        del live["exit_code"]
        display = json.dumps(live)
        compact_live = json.dumps({key: live[key] for key in (
            "chunk_id", "wall_time_seconds", "session_id", "original_token_count", "output",
        )}, separators=(",", ":"))
        reason = "typed_live_shell_requires_foreground_chain_proof"
        generic = "unsupported wrapper option: tty"
        call_id = "live-shell"
        unsupported_version = "0.144.2"
        unsafe_integer = 1 << 53
        cases = (
            ("same-line", before_tokens.replace("});\n", "}); "), compact_live, reason),
            ("before-yield", before_yield, display, reason),
            ("last", last, json.dumps(dict(live, output="")), reason),
            ("bare", bare, display, reason),
            ("wrong-separator", before_tokens, display, generic),
            ("extra-space", bare.replace(",tty:", ", tty:"), display, generic),
            ("extra-source", last + "text(r);", display, generic),
            ("output-only", last.replace(TERMINAL_PRINT, "text(r.output);"), display, generic),
            ("unsafe-number", last.replace(str(TERMINAL_MAX_TOKENS), str(unsafe_integer)),
             display, "invalid wrapper numeric option"),
            ("workdir", last.replace(WORKDIR, WORKDIR + "/"), display, generic),
            ("terminal", last, json.dumps(TERMINAL_DISPLAY), generic),
            ("both-lifetimes", last, json.dumps(dict(live, exit_code=0)), generic),
            ("quoted-session", last, json.dumps(dict(live, session_id=str(PAIR_SESSION))), generic),
            ("duplicate-session", last, display[:-1] + f', "session_id": {PAIR_SESSION}' + "}", generic),
            ("untyped", last, f"session_id: {PAIR_SESSION}", generic),
            ("wrong-repeat", last, display, generic),
            ("wrong-status", last, display, generic),
            ("step-hook", last, display, generic),
            ("missing-cache", last, display, generic),
            ("missing-atif-version", last, display, generic),
            ("wrong-harbor-version", last, display, generic),
            ("outer-running", last, display, generic),
            ("extra-item", last, display, generic),
            ("wrong-link", last, display, "observation has no request"),
            ("earlier", last, display, "unsupported tool request or outcome"),
            ("tty-false", TERMINAL_TTY_FALSE_SOURCE, json.dumps(TERMINAL_DISPLAY), None),
        )
        for name, script, body, expected in cases:
            step = atif_terminal_step(call_id, script, body)
            details = step["extra"]["tool_call_details"][call_id]
            observation = step["observation"]["results"][0]
            blocker = call_id
            steps = [step]
            if name == "wrong-repeat":
                details["raw_arguments"] += "\n"
            elif name == "wrong-status":
                details["status"] = "failed"
            elif name == "step-hook":
                step["extra"]["hook"] = {}
            elif name == "missing-cache":
                del step["metrics"]["cached_tokens"]
            elif name == "outer-running":
                observation["content"] = RUNNING_OUTER_RECEIPT
            elif name == "extra-item":
                step = atif_terminal_step(call_id, script, body, "")
                steps = [step]
            elif name == "wrong-link":
                blocker = observation["source_call_id"] = "other-call"
            elif name == "earlier":
                blocker = "earlier-blocker"
                steps.insert(0, atif_wrapper_step(blocker, 'text("sample");', ""))

            job = self.parent / name
            trial = write_atif_trial(job, steps, agent_name=CODEX_AGENT, agent_version=FOREGROUND_PAIR_AGENT_VERSION)
            trajectory = trial / "agent" / "trajectory.json"
            if name == "missing-atif-version":
                document = json.loads(trajectory.read_bytes())
                del document["agent"]["version"]
                write_json(trajectory, document)
            elif name == "wrong-harbor-version":
                result = trial / "result.json"
                document = json.loads(result.read_bytes())
                document["agent_info"]["version"] = unsupported_version
                write_json(result, document)
            write_atif_run_result(job, trial)
            original = trajectory.read_bytes()
            for mode, source in (("--harbor-trial", trial), ("--harbor-run", job)):
                for options in ((), ("--drop-response-check",)):
                    with self.subTest(name=name, mode=mode, options=options):
                        self.output = self.parent / f"{name}{mode}{''.join(options)}"
                        converted = self.invoke(mode, source, *options)
                        if expected is None and options:
                            self.assertEqual(converted.returncode, 0, converted.stderr)
                            rows = self.output / trial.name / "bridge" / "tool-calls.jsonl"
                            self.assertEqual(json.loads(rows.read_bytes())["wrapper"]["script"], script)
                            continue
                        self.assert_no_publication(converted)
                        self.assertEqual(trajectory.read_bytes(), original)
                        if expected is None:
                            expected_reason = "missing wrapper response comparison evidence"
                        else:
                            expected_reason = expected
                        self.assertIn(f"call {blocker}: {expected_reason}", converted.stderr)
                        if expected != reason:
                            self.assertNotIn(reason, converted.stderr)
                        self.assertNotIn("live_inner_control_after_receipted_intervening_shell", converted.stderr)

    def test_final_shell_plan_projects_only_the_shell_in_trial_and_run(self):
        preceding = "recorded-hook"
        prior = atif_step([atif_bash(preceding)], [atif_bash_result(preceding)], timestamp=START)
        tail = dict(source="agent", timestamp=LATER, message="Sample finished.")
        job = self.parent / "job"
        trial = write_atif_trial(job, [prior, atif_final_shell_plan_step(), tail], agent_name=CODEX_AGENT)
        write_atif_run_result(job, trial)
        trajectory = trial / "agent" / "trajectory.json"
        original = trajectory.read_bytes()
        for mode, source in (("--harbor-trial", trial), ("--harbor-run", job)):
            with self.subTest(mode=mode):
                self.output = self.parent / f"source{mode}"
                converted = self.invoke(mode, source, "--drop-response-check")
                self.assertEqual(converted.returncode, 0, converted.stderr)
                bridge = self.output / trial.name / "bridge"
                runtime = json.loads((bridge / "runtime.json").read_bytes())
                self.assertIs(runtime["response_check"], False)
                self.assertEqual(runtime["harness_completed_at"], END)
                prior_call, final_call = map(json.loads, (bridge / "tool-calls.jsonl").read_bytes().splitlines())
                self.assertEqual((prior_call["tool_call_id"], prior_call["sequence"], prior_call["step_target_at"],
                                  prior_call["argv"]), (preceding, FIRST_STEP_ID, START, ["/bin/bash", "-c", SCRIPT]))
                self.assertEqual(final_call, dict(
                    operation_class="wrapper", status="completed", tool_call_id=FINAL_SHELL_CALL,
                    sequence=FIRST_STEP_ID + 1, run_id=RUN, task_id=trial.name, sandbox_id=THREAD,
                    step_target_at=FINAL_SHELL_TARGET, wrapper=dict(script=TERMINAL_SOURCE, login=False, workdir=WORKDIR),
                ))
                self.assertEqual(trajectory.read_bytes(), original)

    def test_final_shell_plan_requires_unchecked_final_request(self):
        follow_id = "later-verified-plan"
        later = atif_plan_step(follow_id)
        later["timestamp"] = LATER
        hook_tail = dict(source="agent", timestamp=LATER, message="Sample text.", extra=dict(hooks=["sample"]))
        for label, tail, options, reason in (
            ("checked", [], (), "wrapper response comparison evidence"),
            ("later-request", [later], ("--drop-response-check",), "must be final"),
            ("later-hook", [hook_tail], ("--drop-response-check",), "no later operations"),
        ):
            job = self.parent / label
            trial = write_atif_trial(job, [atif_final_shell_plan_step(), *tail], agent_name=CODEX_AGENT)
            write_atif_run_result(job, trial)
            for mode, path in (("--harbor-trial", trial), ("--harbor-run", job)):
                with self.subTest(label=label, mode=mode):
                    self.assert_no_publication(self.invoke(mode, path, *options), FINAL_SHELL_CALL, reason)

    def test_plan_before_shell_projects_one_call_at_outer_target(self):
        for layout in ("output", "before", "after", "terminal"):
            statement = (TERMINAL_QUOTED_SOURCE if layout in {"output", "after"} else TERMINAL_SOURCE
                         ).removesuffix(f"{TERMINAL_PRINT}\n")
            mixed = atif_plan_before_shell_step(layout, layout, statement)
            mixed.update(timestamp=FINAL_SHELL_AT, step_id=FIRST_STEP_ID + 1)
            prior_call, prior_result = atif_edit_indent("prior")
            prior = atif_step([prior_call], [prior_result], timestamp=START)
            following = dict(atif_terminal_step("next", TERMINAL_SOURCE, json.dumps(TERMINAL_DISPLAY)),
                             timestamp=LATER, step_id=mixed["step_id"] + 1)
            job = self.parent / layout
            trial = write_atif_trial(job, [prior, mixed, following], agent_name=CODEX_AGENT,
                                     agent_version=FOREGROUND_PAIR_AGENT_VERSION)
            write_atif_run_result(job, trial)
            trajectory = trial / "agent" / "trajectory.json"
            original = trajectory.read_bytes()
            terminal = layout == "terminal"
            for mode, path in (("--harbor-trial", trial), ("--harbor-run", job)):
                with self.subTest(layout=layout, mode=mode):
                    self.output = self.parent / f"{layout}-export{mode}"
                    self.assert_no_publication(self.invoke(mode, path), f"call {layout}:", "--drop-response-check")
                    converted = self.invoke(mode, path, "--drop-response-check")
                    self.assertEqual(converted.returncode, 0, converted.stderr)
                    bridge = self.output / trial.name / "bridge"
                    runtime = json.loads((bridge / "runtime.json").read_bytes())
                    self.assertEqual(runtime["harness_completed_at"], END)
                    self.assertIs(runtime["response_check"], False)
                    before, projected, after = map(json.loads, (bridge / "tool-calls.jsonl").read_bytes().splitlines())
                    self.assertEqual((before["tool_call_id"], before["step_target_at"]), ("prior", START))
                    self.assertEqual(projected, dict(
                        operation_class="wrapper" if terminal else "foreground_wrapper", status="completed",
                        tool_call_id=layout, sequence=mixed["step_id"], run_id=RUN, task_id=trial.name,
                        sandbox_id=THREAD, step_target_at=FINAL_SHELL_TARGET,
                        wrapper=dict(script=statement + (f"{TERMINAL_PRINT}\n" if terminal else "text(r.output);\n"),
                                     login=False, workdir=WORKDIR),
                    ))
                    self.assertEqual((after["tool_call_id"], after["step_target_at"]), ("next", LATER))
                    self.assertEqual(trajectory.read_bytes(), original)

    def test_plan_before_shell_rejects_unproved_evidence(self):
        for label, change, reason in (
            ("missing-ack", lambda s, c, r, d: r.update(content=r["content"].replace(
                "{'type': 'input_text', 'text': '{}'}, ", "")), "invalid plan before shell result"),
            ("failed-ack", lambda s, c, r, d: r.update(content=r["content"].replace("'{}'", "'plan failed'")),
             "invalid plan before shell result"),
            ("outer-failed", lambda s, c, r, d: r.update(content=r["content"].replace("completed", "failed")),
             "invalid wrapper completion envelope"),
            ("wrong-link", lambda s, c, r, d: r.update(source_call_id="unlinked"), "observation has no request"),
            ("duplicate-link", lambda s, c, r, d: s["observation"]["results"].append(dict(r)), "duplicate observation"),
            ("request-hook", lambda s, c, r, d: c.update(hook="sample"), "request or observation metadata"),
            ("step-hook", lambda s, c, r, d: s["extra"].update(hook="sample"), "plan before shell details"),
            ("repeated-input", lambda s, c, r, d: d.update(raw_arguments=TERMINAL_SOURCE), "plan before shell details"),
            ("repeated-status", lambda s, c, r, d: d.update(status="running"), "plan before shell details"),
            ("boolean-metric", lambda s, c, r, d: s["metrics"].update(completion_tokens=True), "step metadata"),
            ("extra-metric", lambda s, c, r, d: s["metrics"].update(unproved_tokens=0), "step metadata"),
            ("boolean-cache", lambda s, c, r, d: s["metrics"].update(cached_tokens=False), "step metadata"),
        ):
            with self.subTest(label=label):
                step = atif_plan_before_shell_step(label, "before")
                change(step, step["tool_calls"][0], step["observation"]["results"][0],
                       step["extra"]["tool_call_details"][label])
                trial = write_atif_trial(self.parent, [step], name=label, agent_name=CODEX_AGENT,
                                         agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"), reason)

    def test_plan_before_shell_projects_extra_witnessed_layouts(self):
        # Columns: layout, explanation, quoted plan, quoted shell, final LF, cached tokens.
        layouts = (
            ("output", False, False, False, True, False),
            ("output", False, False, True, True, False),
            ("output", True, False, False, True, True),
            ("output", True, False, True, True, True),
            ("output", True, False, True, False, True),
            ("output", True, True, False, True, True),
            ("output", True, True, True, True, True),
            ("before", True, False, False, True, True),
            ("before", True, False, True, True, True),
            ("before", True, False, True, False, True),
            ("after", False, False, True, True, True),
            ("after", True, False, True, True, True),
            ("combined", True, False, False, True, True),
            ("direct", True, False, False, True, True),
            ("direct", True, False, True, True, True),
        )
        steps, expected = [], []
        for layout, explanation, quoted_plan, quoted_shell, final_lf, cached in layouts:
            sequence = FIRST_STEP_ID + len(steps)
            call_id = f"{layout}-{sequence}"
            step, script = atif_extra_plan_before_shell_step(
                call_id, layout, explanation=explanation, quoted_plan=quoted_plan, quoted_shell=quoted_shell,
                final_lf=final_lf, cached=cached)
            target = START if not steps else LATER
            steps.append(dict(step, timestamp=target, step_id=sequence))
            expected.append(dict(
                operation_class="wrapper" if layout in {"combined", "direct"} else "foreground_wrapper",
                status="completed", tool_call_id=call_id, sequence=sequence, run_id=RUN, task_id=TRIAL,
                sandbox_id=THREAD, step_target_at=target, wrapper=dict(script=script, login=False, workdir=WORKDIR),
            ))
        job = self.parent / "job"
        trial = write_atif_trial(job, steps, agent_name=CODEX_AGENT, agent_version=FOREGROUND_PAIR_AGENT_VERSION)
        write_atif_run_result(job, trial)
        for mode, path in (("--harbor-trial", trial), ("--harbor-run", job)):
            with self.subTest(mode=mode):
                self.output = self.parent / f"extra-{mode}"
                self.assert_no_publication(self.invoke(mode, path), f"call output-{FIRST_STEP_ID}:",
                                           "--drop-response-check")
                converted = self.invoke(mode, path, "--drop-response-check")
                self.assertEqual(converted.returncode, 0, converted.stderr)
                bridge = self.output / TRIAL / "bridge"
                self.assertEqual(json.loads((bridge / "runtime.json").read_bytes())["harness_completed_at"], END)
                self.assertEqual([json.loads(line) for line in (bridge / "tool-calls.jsonl").read_bytes().splitlines()],
                                 expected)

    def test_plan_before_shell_eof_in_trial_and_run(self):
        call_id = "plan-shell"
        next_id = "next-shell"
        script = PLAN_BEFORE_SHELL_MULTILINE + LOCAL_SHELL.removesuffix("\n")
        shell, display = LOCAL_SHELL.splitlines(keepends=True)
        bare_shell = TERMINAL_SOURCE.removesuffix(f"{TERMINAL_PRINT}\n")
        compact = PLAN_BEFORE_SHELL_MULTILINE.replace("[\n  ", "[").replace(",\n  ", ",").replace("\n]", "]")
        four_entries = PLAN_BEFORE_SHELL_MULTILINE.replace(
            '\n]});', ',\n  {step:"Save sample",status:"pending"}\n]});')
        post_display = PLAN_BEFORE_SHELL_MULTILINE.removesuffix("text(p);\n") + shell + "text(p);\n"
        patch = f"*** Begin Patch\n*** Add File: {WORKDIR}/sample.txt\n+sample\n*** End Patch"
        mixed_patch = PLAN_BEFORE_SHELL_MULTILINE + f"const r = await tools.apply_patch({json.dumps(patch)});\ntext(r);"
        for label, source, chunks, reason in (
            ("eof", script, ("{}", OUTPUT), None),
            ("lf", script + "\n", ("{}", OUTPUT), None),
            ("later-blocker", script, ("{}", OUTPUT), "call later-patch: unsupported tool request or outcome"),
            ("missing-display", script, ("{}",), f"call {call_id}: invalid plan before shell result"),
            ("repeat", script, ("{}", OUTPUT), f"call {call_id}: missing or contradictory plan before shell details"),
            ("bare-shell", PLAN_BEFORE_SHELL_MULTILINE + bare_shell + display.removesuffix("\n"),
             ("{}", OUTPUT), f"call {call_id}: unsupported plan before shell layout"),
            ("compact", compact + LOCAL_SHELL.removesuffix("\n"),
             ("{}", OUTPUT), f"call {call_id}: unsupported plan before shell layout"),
            ("four-entries", four_entries + LOCAL_SHELL.removesuffix("\n"),
             ("{}", OUTPUT), f"call {call_id}: unsupported plan before shell layout"),
            ("after", post_display + display.removesuffix("\n"),
             ("{}", OUTPUT), f"call {call_id}: unsupported plan before shell layout"),
            ("trailing-space", script + " ", ("{}", OUTPUT), f"call {call_id}: unsupported tool request or outcome"),
        ):
            step = atif_plan_before_shell_eof_step(call_id, source, chunks)
            if label == "repeat":
                step["extra"]["tool_call_details"][call_id]["raw_arguments"] = source + "\n"
            following = dict(atif_terminal_step(next_id, LOCAL_SHELL, OUTPUT),
                             timestamp=LATER, step_id=FIRST_STEP_ID + 1)
            steps = [step, following]
            if label == "later-blocker":
                additional_shell_ids = ("sample-read", "sample-check", "sample-finish")
                for shell_id in additional_shell_ids:
                    steps.append(dict(atif_terminal_step(shell_id, LOCAL_SHELL, OUTPUT),
                                      timestamp=LATER, step_id=FIRST_STEP_ID + len(steps)))
                steps.append(dict(atif_terminal_step("later-patch", mixed_patch, "{}", "{}"),
                                  timestamp=LATER, step_id=FIRST_STEP_ID + len(steps)))
            job = self.parent / label
            trial = write_atif_trial(job, steps, agent_name=CODEX_AGENT, agent_version=FOREGROUND_PAIR_AGENT_VERSION)
            write_atif_run_result(job, trial)
            trajectory = trial / "agent" / "trajectory.json"
            original = trajectory.read_bytes()
            for mode, path in (("--harbor-trial", trial), ("--harbor-run", job)):
                with self.subTest(label=label, mode=mode):
                    self.output = self.parent / f"{label}-export{mode}"
                    if not reason:
                        self.assert_no_publication(self.invoke(mode, path), f"call {call_id}:", "--drop-response-check")
                    converted = self.invoke(mode, path, "--drop-response-check")
                    if reason:
                        self.assert_no_publication(converted, reason)
                    else:
                        self.assertEqual(converted.returncode, 0, converted.stderr)
                        bridge = self.output / TRIAL / "bridge"
                        runtime = json.loads((bridge / "runtime.json").read_bytes())
                        self.assertEqual(runtime["harness_completed_at"], END)
                        self.assertIs(runtime["response_check"], False)
                        self.assertEqual(
                            [json.loads(line) for line in (bridge / "tool-calls.jsonl").read_bytes().splitlines()],
                            [dict(operation_class="foreground_wrapper", status="completed", tool_call_id=tool_id,
                                  sequence=sequence, run_id=RUN, task_id=TRIAL, sandbox_id=THREAD,
                                  step_target_at=target, wrapper=dict(script=LOCAL_SHELL, login=False, workdir=WORKDIR))
                             for sequence, (tool_id, target) in enumerate(
                                 ((call_id, START), (next_id, LATER)), start=FIRST_STEP_ID)],
                        )
                    self.assertEqual(trajectory.read_bytes(), original)

    def test_plan_before_shell_eof_checks_evidence_before_activating_guards(self):
        bash_id, blocker_id, eof_id = "earlier-bash", "first-blocker", "plan-shell"
        bash = atif_bash(bash_id)
        bash["extra"] = {"synthetic_note": "sample"}
        earlier = atif_step([bash], [atif_bash_result(bash_id)], timestamp=START)
        blocker = atif_terminal_step(blocker_id, 'text("unproved");', "")
        invalid = (
            ("receipt", "invalid plan before shell result"),
            ("repeat", "missing or contradictory plan before shell details"),
            ("version", "unsupported plan before shell agent version"),
        )
        for mode in ("--harbor-trial", "--harbor-run"):
            for defect, reason in (*invalid, ("valid", None)):
                for with_blocker in ((False, True) if reason else (True,)):
                    with self.subTest(mode=mode, defect=defect, with_blocker=with_blocker):
                        root = self.parent / f"{mode}-{defect}-{with_blocker}"
                        self.output = root.with_name(root.name + "-export")
                        chunks = ("{}",) if defect == "receipt" else ("{}", OUTPUT)
                        eof = atif_plan_before_shell_eof_step(eof_id, chunks=chunks)
                        if defect == "repeat":
                            eof["extra"]["tool_call_details"][eof_id]["raw_arguments"] += "\n"
                        eof.update(timestamp=LATER, step_id=blocker["step_id"] + 1)
                        steps = [earlier, blocker, eof] if with_blocker else [eof]
                        trial = write_atif_trial(root, steps, agent_name=CODEX_AGENT,
                                                 agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                        if defect == "version":
                            trajectory = trial / "agent" / "trajectory.json"
                            document = json.loads(trajectory.read_bytes())
                            document["agent"]["version"] = "synthetic-other"
                            write_json(trajectory, document)
                        write_atif_run_result(root, trial)
                        converted = self.invoke(mode, trial if mode == "--harbor-trial" else root,
                                                "--drop-response-check")
                        if reason is None:
                            self.assert_no_publication(converted, f"call {bash_id}:", "unproved metadata")
                        elif with_blocker:
                            self.assert_no_publication(converted, f"call {blocker_id}: unsupported tool request")
                            self.assertNotIn(f"call {bash_id}:", converted.stderr)
                            self.assertNotIn(f"call {eof_id}:", converted.stderr)
                        else:
                            self.assert_no_publication(converted, f"call {eof_id}: {reason}")

    def test_plan_before_shell_rejects_unwitnessed_extra_layouts(self):
        for label, layout, options, change in (
            ("before-binding", "before", {"explanation": False, "cached": False},
             lambda script: script.replace("const p =", "const plan =").replace("text(p);", "text(plan);")),
            ("quoted-before", "before", {"quoted_plan": True}, str),
            ("unquoted-no-lf", "output", {"final_lf": False}, str),
            ("direct-no-explanation", "direct", {"explanation": False}, str),
            ("extra-separator", "direct", {}, lambda script: script.replace("});\nconst r", "});\n\nconst r")),
            ("computed-explanation", "output", {},
             lambda script: script.replace('explanation:"', 'explanation:p + "')),
        ):
            with self.subTest(label=label):
                self.output = self.parent / f"extra-{label}"
                step, _ = atif_extra_plan_before_shell_step(label, layout, **options)
                args = step["tool_calls"][0]["arguments"]
                args["input"] = change(args["input"])
                step["extra"]["tool_call_details"][label]["raw_arguments"] = args["input"]
                trial = write_atif_trial(self.parent, [step], name=label, agent_name=CODEX_AGENT,
                                         agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                           f"call {label}:")

        for label, shell, prefix, suffix, reason in (
            ("computed-args", FINAL_SHELL_STATEMENT.replace(f"cmd:{json.dumps(SCRIPT)}", "cmd:p.output"),
             "", "", "unsupported tool request"),
            ("conditional", FINAL_SHELL_STATEMENT.replace("const r", "if (p) const r"),
             "", "", "unsupported tool request"),
            ("parallel", FINAL_SHELL_STATEMENT, "await Promise.all([\n", "]);\n", "unsupported tool request"),
            ("extra-dispatch", FINAL_SHELL_STATEMENT, "", FINAL_SHELL_STATEMENT, "unsupported tool request"),
            ("unknown-version", FINAL_SHELL_STATEMENT, "", "", "unsupported plan before shell agent version"),
        ):
            with self.subTest(label=label):
                step = atif_plan_before_shell_step(label, "output", shell)
                args = step["tool_calls"][0]["arguments"]
                args["input"] = prefix + args["input"] + suffix
                step["extra"]["tool_call_details"][label]["raw_arguments"] = args["input"]
                version = "synthetic-unknown" if label == "unknown-version" else FOREGROUND_PAIR_AGENT_VERSION
                trial = write_atif_trial(self.parent, [step], name=label, agent_name=CODEX_AGENT, agent_version=version)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"), reason)

    def test_plan_before_shell_keeps_downstream_lifetime_checks(self):
        producer, observer = atif_foreground_pair()
        pidfile = f"{WORKDIR}/sample.pid"
        pid_writer = FINAL_SHELL_STATEMENT.replace(
            json.dumps(SCRIPT), json.dumps(f'echo "$$" > {pidfile}; exec sleep {SLEEP_DURATION}'))
        pid_reader = WRAPPER_NO_WAIT_DEFAULT.replace(
            '"printf \'café<&\'"', json.dumps(f'kill -0 "$(cat {pidfile})"'))
        for label, tail, reason in (
            ("inner", [atif_terminal_step("inner", 'text(await tools.write_stdin({session_id:selected,chars:""}));', "")],
             "unresolved inner session"),
            ("outer", [atif_terminal_step("outer", "unused", "")], "unresolved outer cell"),
            ("pid", [atif_terminal_step("pid", pid_reader, "")], "unresolved PID file use"),
            ("unrelated-pair", [producer, observer], None),
        ):
            with self.subTest(label=label):
                if label == "outer":
                    tail[0]["tool_calls"][0].update(function_name="wait", arguments=dict(cell_id=PAIR_SESSION))
                mixed = atif_plan_before_shell_step("mixed", "output",
                                                    pid_writer if label == "pid" else FINAL_SHELL_STATEMENT)
                trial = write_atif_trial(self.parent, [mixed, *tail],
                                         name=label, agent_name=CODEX_AGENT,
                                         agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                if reason:
                    self.assert_no_publication(converted, "call mixed: UNPROVEN_WAIT", f"call {label}", reason)
                else:
                    self.assertEqual(converted.returncode, 0, converted.stderr)

    def test_plan_before_shell_rejects_invalid_typed_result(self):
        for label, display in (
            ("live", dict(plan={}, r=dict(TERMINAL_DISPLAY, session_id=PAIR_SESSION))),
            ("no-exit", dict(plan={}, r={key: value for key, value in TERMINAL_DISPLAY.items() if key != "exit_code"})),
            ("bad-mapping", dict(r=TERMINAL_DISPLAY, plan={})),
            ("failed-plan", dict(plan={"error": "sample"}, r=TERMINAL_DISPLAY)),
            ("duplicate-key", json.dumps(dict(plan={}, r=TERMINAL_DISPLAY), indent=2).replace(
                '  "plan": {},', '  "plan": {},\n  "plan": {},')),
        ):
            with self.subTest(label=label):
                step = atif_plan_before_shell_step(label, "terminal")
                content = json.dumps(display, indent=2) if isinstance(display, dict) else display
                step["observation"] = atif_wrapper_step(
                    label, step["tool_calls"][0]["arguments"]["input"], content)["observation"]
                trial = write_atif_trial(self.parent, [step], name=label, agent_name=CODEX_AGENT,
                                         agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                           "invalid plan before shell result")

        compact = (",", ":")
        live = dict(TERMINAL_DISPLAY, session_id=PAIR_SESSION)
        del live["exit_code"]
        for label, content in (
            ("direct-live", json.dumps(live, separators=compact)),
            ("direct-spaced", json.dumps(TERMINAL_DISPLAY)),
            ("direct-combined", json.dumps(dict(plan={}, r=TERMINAL_DISPLAY), indent=2)),
            ("direct-wrong-order", json.dumps(dict(reversed(tuple(TERMINAL_DISPLAY.items()))), separators=compact)),
        ):
            with self.subTest(label=label):
                step, _ = atif_extra_plan_before_shell_step(label, "direct")
                step["observation"] = atif_wrapper_step(
                    label, step["tool_calls"][0]["arguments"]["input"], content)["observation"]
                trial = write_atif_trial(self.parent, [step], name=label, agent_name=CODEX_AGENT,
                                         agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                           "invalid plan before shell result")

    def test_plan_before_shell_checks_pid_across_admitted_routes(self):
        path = f"{WORKDIR}/sample.pid"
        writer = FINAL_SHELL_STATEMENT.replace(
            json.dumps(SCRIPT), json.dumps(f'echo "$$" > {path}; exec sleep {SLEEP_DURATION}'))
        def probe(statement):
            return statement.replace(json.dumps(SCRIPT), json.dumps(f'kill -0 "$(cat {path})"'))

        display = json.dumps(TERMINAL_DISPLAY)
        mixed = atif_plan_before_shell_step("mixed", "output", writer)
        terminal = dict(atif_terminal_step("terminal-pid", probe(TERMINAL_SOURCE), display), timestamp=LATER)
        shell_first = atif_final_shell_plan_step(probe(FINAL_SHELL_PLAN_SOURCE))
        pair = atif_foreground_pair(producer_source=probe(TERMINAL_SOURCE))
        bash_call = atif_bash("bash-pid")
        bash_call["arguments"]["command"] = f'kill -0 "$(cat {path})"'
        bash = atif_step([bash_call], [atif_bash_result("bash-pid")], timestamp=LATER)
        terminal_writer = atif_terminal_step("terminal-writer", writer + f"{TERMINAL_PRINT}\n", display)
        mixed_probe = dict(atif_plan_before_shell_step("mixed-probe", "output", probe(FINAL_SHELL_STATEMENT)),
                           timestamp=LATER)
        earlier = atif_terminal_step("first-blocker", 'text("unproved");', "")
        plain = atif_terminal_step("ordinary-plain", writer + "text(r.output);\n", "")
        for mode in ("--harbor-trial", "--harbor-run"):
            for label, steps, reasons in (
                ("terminal", [mixed, terminal], ("call mixed: UNPROVEN_WAIT", "call terminal-pid")),
                ("shell-first", [mixed, shell_first], ("call mixed: UNPROVEN_WAIT", f"call {FINAL_SHELL_CALL}")),
                ("pair", [mixed, *pair], ("call mixed: UNPROVEN_WAIT", f"call {PAIR_PRODUCER}")),
                ("bash", [mixed, bash], ("call mixed: UNPROVEN_WAIT", "call bash-pid")),
                ("terminal-writer", [terminal_writer, mixed_probe],
                 ("call terminal-writer: UNPROVEN_WAIT", "call mixed-probe")),
                ("earlier-blocker", [mixed, earlier, terminal], ("call first-blocker: unsupported tool request",)),
                ("existing-standalone", [plain, terminal], ()),
            ):
                with self.subTest(mode=mode, label=label):
                    root = self.parent / f"pid-{mode}-{label}"
                    self.output = root.with_name(root.name + "-export")
                    trial = write_atif_trial(root, steps, agent_name=CODEX_AGENT,
                                             agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                    write_atif_run_result(root, trial)
                    converted = self.invoke(mode, trial if mode == "--harbor-trial" else root,
                                            "--drop-response-check")
                    if reasons:
                        self.assert_no_publication(converted, *reasons)
                    else:
                        self.assertEqual(converted.returncode, 0, converted.stderr)

    def test_final_shell_plan_rejects_unproved_original_input_and_evidence(self):
        script = FINAL_SHELL_PLAN_SOURCE
        display = json.dumps(dict(r=TERMINAL_DISPLAY, plan={}), indent=2)
        sources = {
            "plan-first": FINAL_PLAN_STATEMENT + FINAL_SHELL_STATEMENT + script.splitlines(keepends=True)[-1],
            "wrong-binding": script.replace("const plan", "const p"),
            "wrong-mapping": script.replace("{r,plan}", "{r,plan:r}"),
            "extra-dispatch": script + FINAL_SHELL_STATEMENT,
            "computed-display": script.replace("{r,plan}", "{r,plan:await tools.update_plan({plan:[]})}"),
            "computed-plan": script.replace('"Sample progress"', '"Sample" + " progress"'),
        }
        displays = {
            "live": json.dumps(dict(r=dict(TERMINAL_DISPLAY, session_id=FIRST_STEP_ID), plan={}), indent=2),
            "invalid-chunk": json.dumps(dict(r=dict(TERMINAL_DISPLAY, chunk_id="not-hex"), plan={}), indent=2),
            "output-only": json.dumps(dict(r=OUTPUT, plan={}), indent=2),
            "nonzero-history": json.dumps(dict(r=dict(TERMINAL_DISPLAY, exit_code=NONZERO), plan={}), indent=2),
            "failed-plan": json.dumps(dict(r=TERMINAL_DISPLAY, plan={"error": "sample"}), indent=2),
            "duplicate-key": display.replace('  "plan": {}', '  "plan": {},\n  "plan": {}'),
            "swapped-members": json.dumps(dict(plan={}, r=TERMINAL_DISPLAY), indent=2),
            "boolean-exit": json.dumps(dict(r=dict(TERMINAL_DISPLAY, exit_code=False), plan={}), indent=2),
        }
        changes = (
            ("repeat", lambda s, c, r, d: d.update(raw_arguments=TERMINAL_SOURCE), "contradictory shell and plan details"),
            ("status", lambda s, c, r, d: d.update(status="running"), "contradictory shell and plan details"),
            ("running", lambda s, c, r, d: r.update(content=r["content"].replace("Script completed", "Script running")),
             "invalid wrapper completion envelope"),
            ("request-hook", lambda s, c, r, d: c.update(extra=dict(hooks=["sample"])),
             "unsupported shell and plan request or observation metadata"),
            ("result-hook", lambda s, c, r, d: r.update(extra=dict(hooks=["sample"])),
             "invalid wrapper completion envelope"),
            ("step-hook", lambda s, c, r, d: s.update(hooks=["sample"]), "invalid shell and plan step metadata"),
            ("missing-cached-tokens", lambda s, c, r, d: s["metrics"].pop("cached_tokens"),
             "invalid shell and plan step metadata"),
            ("phase", lambda s, c, r, d: s.update(timestamp=AFTER_PHASE), "outside agent phase"),
            ("wrong-link", lambda s, c, r, d: r.update(source_call_id="unknown"), "observation has no request"),
            ("duplicate-link", lambda s, c, r, d: s["observation"]["results"].append(dict(r)), "duplicate observation"),
        )
        cases = [
            *((label, atif_final_shell_plan_step(source), "unsupported") for label, source in sources.items()),
            ("extra-option", atif_final_shell_plan_step(script.replace("workdir:", "sample:false,workdir:")),
             "unknown or duplicate wrapper option"),
            ("tty-false", atif_final_shell_plan_step(script.replace("workdir:", "tty:false,workdir:")),
             "unsupported wrapper"),
            ("unsafe-integer", atif_final_shell_plan_step(
                script.replace(f"yield_time_ms:{TERMINAL_YIELD_MS}", f"yield_time_ms:{1 << 53}")
            ), "invalid wrapper numeric option"),
            *((label, atif_final_shell_plan_step(display=text), "invalid shell and plan result")
              for label, text in displays.items()),
        ]
        for label, change, reason in changes:
            step = atif_final_shell_plan_step()
            change(step, step["tool_calls"][0], step["observation"]["results"][0],
                   step["extra"]["tool_call_details"][FINAL_SHELL_CALL])
            cases.append((label, step, reason))
        sibling = atif_plan_step("sample-sibling")
        step = atif_final_shell_plan_step()
        step["tool_calls"].insert(0, sibling["tool_calls"][0])
        step["observation"]["results"].insert(0, sibling["observation"]["results"][0])
        cases.append(("same-step-sibling", step, "unsupported shell and plan request or observation metadata"))
        for label, step, reason in cases:
            with self.subTest(label=label):
                trial = write_atif_trial(self.parent, [step], name=label, agent_name=CODEX_AGENT)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"), reason)

    def test_terminal_wrapper_rejects_invalid_display(self):
        outside_safe_integer = 1 << 53
        terminal = json.dumps(TERMINAL_DISPLAY)
        invalid_fields = (
            dict(TERMINAL_DISPLAY, session_id=FIRST_STEP_ID),
            {key: value for key, value in TERMINAL_DISPLAY.items() if key != "exit_code"},
            dict(TERMINAL_DISPLAY, unexpected=True),
            dict(TERMINAL_DISPLAY, chunk_id="ABC123"),
            dict(TERMINAL_DISPLAY, chunk_id=NONZERO),
            dict(TERMINAL_DISPLAY, wall_time_seconds=-0.125),
            dict(TERMINAL_DISPLAY, wall_time_seconds=True),
            dict(TERMINAL_DISPLAY, wall_time_seconds="0.125"),
            dict(TERMINAL_DISPLAY, wall_time_seconds=float("nan")),
            dict(TERMINAL_DISPLAY, exit_code=None),
            dict(TERMINAL_DISPLAY, exit_code=True),
            dict(TERMINAL_DISPLAY, exit_code=float(NONZERO)),
            dict(TERMINAL_DISPLAY, exit_code=outside_safe_integer),
            dict(TERMINAL_DISPLAY, original_token_count=True),
            dict(TERMINAL_DISPLAY, original_token_count=-NONZERO),
            dict(TERMINAL_DISPLAY, original_token_count=outside_safe_integer),
            dict(TERMINAL_DISPLAY, output=[]),
            dict(TERMINAL_DISPLAY, output="\ud800"),
        )
        missing_exit = {key: value for key, value in TERMINAL_DISPLAY.items() if key != "exit_code"}
        invalid_json = (
            "plain output",
            json.dumps(dict(missing_exit, session_id=FIRST_STEP_ID)),
            terminal[:-1] + f', "exit_code": {NONZERO}}}',
            terminal.replace("0.125", "1e9999"),
            terminal.replace("historical display", "literal\0NUL"),
        )
        for index, display in enumerate((*invalid_json, *(json.dumps(fields) for fields in invalid_fields))):
            with self.subTest(display=display):
                trial = write_atif_trial(self.parent, [atif_terminal_step("terminal", TERMINAL_SOURCE, display)],
                                         name=f"invalid-display-{index}", agent_name=CODEX_AGENT)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                           "call terminal", "invalid terminal wrapper result")

    def test_running_outer_receipt_rejects_trial_and_run_without_publication(self):
        call_id = "running-outer"
        for route, script, content in (
            ("plain", LOCAL_SHELL, RUNNING_OUTER_RECEIPT.replace("ID 8", "ID 82")),
            ("local", LOCAL_SHELL + LOCAL_POLL, RUNNING_OUTER_RECEIPT),
        ):
            for mode in ("--harbor-trial", "--harbor-run"):
                with self.subTest(route=route, mode=mode):
                    root = self.parent / f"{route}-{mode}"
                    blocked = atif_running_outer_step(call_id, script, content)
                    outer = atif_running_outer_step("outer-wait", script, content)
                    outer["tool_calls"][0].update(function_name="wait", arguments={"cell_id": PAIR_SESSION})
                    trial = write_atif_trial(root, [blocked, outer], name="z-blocked", agent_name=CODEX_AGENT,
                                             agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                    valid = write_atif_trial(root, [atif_terminal_step("valid", LOCAL_SHELL, "")],
                                             name="a-valid", agent_name=CODEX_AGENT,
                                             agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                    write_atif_run_result(root, valid, trial)
                    source = trial if mode == "--harbor-trial" else root
                    options = ("--drop-response-check",)
                    self.assert_no_publication(self.invoke(mode, source, *options),
                                               f"call {call_id}: {RUNNING_OUTER_REASON}")
                    if mode == "--harbor-trial":
                        self.assert_no_publication(self.invoke(mode, source), f"call {call_id}: {RUNNING_OUTER_REASON}")

    def assert_receipt_rejects_both_modes(self, label, steps, reason, *, absent=(), change_source=None,
                                         change_harbor=None):
        root = self.parent / label
        valid = write_atif_trial(root, [atif_plan_step("valid-plan", PLAN_INPUT)], name="a-valid",
                                 agent_name=CODEX_AGENT, agent_version=FOREGROUND_PAIR_AGENT_VERSION)
        blocked = write_atif_trial(root, steps, name="z-blocked", agent_name=CODEX_AGENT,
                                   agent_version=FOREGROUND_PAIR_AGENT_VERSION)
        if change_source is not None:
            trajectory = blocked / "agent/trajectory.json"
            document = json.loads(trajectory.read_bytes())
            change_source(document["agent"])
            write_json(trajectory, document)
        if change_harbor is not None:
            result_path = blocked / "result.json"
            result = json.loads(result_path.read_bytes())
            change_harbor(result["agent_info"])
            write_json(result_path, result)
        write_atif_run_result(root, valid, blocked)
        for mode, source in (("--harbor-trial", blocked), ("--harbor-run", root)):
            for options in ((), ("--drop-response-check",)):
                with self.subTest(label=label, mode=mode, options=options):
                    converted = self.invoke(mode, source, *options)
                    self.assert_no_publication(converted, reason)
                    for rejected_reason in absent:
                        self.assertNotIn(rejected_reason, converted.stderr)

    def test_completed_mixed_plan_patch_diagnostic(self):
        call_id = "mixed-patch"
        ack = "{}"
        add = mixed_patch_declaration(("Add", "note"))
        updates = mixed_patch_declaration(("Update", "first"), ("Update", "second"))
        adds = mixed_patch_declaration(("Add", "first"), ("Add", "second"), ("Add", "third"), ("Add", "fourth"))
        display = "text(p);"
        for label, middle, eof, chunks in (
            ("display-before", (display, add), "", (ack, ack)),
            ("add", (add,), "\n", (ack,)),
            ("updates", (updates,), "\n", (ack,)),
            ("updates-eof", (updates,), "", (ack,)),
            ("display-after", (adds, display), "\n", (ack, ack)),
        ):
            script = "\n".join((MIXED_PLAN, *middle, MIXED_PATCH_DISPLAY)) + eof
            step = atif_terminal_step(call_id, script, *chunks)
            self.assert_receipt_rejects_both_modes(label, [step], f"call {call_id}: {MIXED_PATCH_REASON}")

    def test_completed_mixed_shell_patch_diagnostic(self):
        ack = "{}"
        add = mixed_patch_declaration(("Add", "note"))
        update_adds = mixed_patch_declaration(
            ("Update", "old"), ("Add", "first"), ("Add", "second"), ("Add", "third"),
        )
        relative = mixed_patch_declaration(("Add", "note"), relative=True)
        for label, script, chunks in (
            ("r-add", LOCAL_SHELL + add + "\n" + MIXED_PATCH_DISPLAY + "\n", ("", ack)),
            ("m-add", LOCAL_SHELL.replace("const r ", "const m ").replace("text(r.", "text(m.")
             + add + "\n" + MIXED_PATCH_DISPLAY + "\n", ("", ack)),
            ("prep-updates", LOCAL_SHELL.replace("const r ", "const prep ").replace("text(r.", "text(prep.")
             + update_adds + "\n" + MIXED_PATCH_DISPLAY + "\n", ("", ack)),
            ("relative-add", "\n".join((MIXED_PLAN, relative, MIXED_PATCH_DISPLAY, LOCAL_SHELL)), (ack, OUTPUT)),
        ):
            step = atif_terminal_step(label, script, *chunks)
            self.assert_receipt_rejects_both_modes(label, [step], f"call {label}: {MIXED_PATCH_REASON}")

    def test_completed_final_output_only_shell_plan_diagnostic(self):
        call_id = "mixed-plan"
        shell, display = LOCAL_SHELL.splitlines()
        deferred = "\n".join((shell, MIXED_PLAN, display + " text(p);"))
        missing_terminal = "The receipt does not contain a typed terminal shell result."
        old_detail = "The mixed shell and plan output-only layout is unsupported."
        for label, source in (
            ("shell-display-before-plan", LOCAL_SHELL + MIXED_PLAN + "\ntext(p);\n"),
            ("shell-display-after-plan", deferred),
            ("multi-digit-wall-time", deferred),
            ("renamed-shell-and-plan", "\n".join((shell.replace("const r =", "const sample ="),
                                                  MIXED_PLAN.replace("const p =", "const plan ="),
                                                  "text(sample.output); text(plan);"))),
        ):
            step = atif_terminal_step(call_id, source, OUTPUT, "{}")
            if label == "multi-digit-wall-time":
                receipt = step["observation"]["results"][0]
                receipt["content"] = receipt["content"].replace("Wall time 0.1 seconds", "Wall time 12.3 seconds", 1)
            detail, other = (old_detail, missing_terminal) if label == "shell-display-before-plan" else (
                missing_terminal, old_detail)
            self.assert_receipt_rejects_both_modes(
                label, [step], f"call {call_id}: {MIXED_SHELL_PLAN_REASON}: {detail}",
                absent=("wrapper wait", other),
            )

        cross_linked = atif_terminal_step(call_id, deferred, OUTPUT, "{}")
        cross_linked.update(timestamp=LATER, step_id=FIRST_STEP_ID + 1)
        earlier = atif_plan_step("earlier-plan", PLAN_INPUT)
        earlier["observation"]["results"].append(cross_linked["observation"]["results"].pop())
        self.assert_receipt_rejects_both_modes(
            "cross-step-link", [earlier, cross_linked], f"call {call_id}: observation links to a different step",
            absent=(MIXED_SHELL_PLAN_REASON,),
        )

    def test_compound_local_observer_diagnostic(self):
        call_id = "compound-observer"
        reason = "inner_control_or_result_flow_not_bounded"
        plan = FANOUT_PLAN_QUARTET.replace("{plan:", '{explanation:"Check sample",plan:')
        running_source = plan + FINAL_SHELL_STATEMENT + "text(r.output);\n" + LOCAL_POLL
        completed_source = plan + LOCAL_SHELL + LOCAL_POLL.rstrip("\n")
        for label, step in (
            ("running", atif_running_outer_step(call_id, running_source)),
            ("completed", atif_terminal_step(call_id, completed_source, OUTPUT, "")),
            ("renamed", atif_terminal_step(call_id, completed_source.replace("const p =", "const plan =")
                                           .replace("const r =", "const sample =").replace("r.", "sample."),
                                           OUTPUT, "")),
        ):
            self.assert_receipt_rejects_both_modes(label, [step], f"call {call_id}: {reason}")
        generic = f"call {call_id}: {GENERIC_REASON}"
        for label, step in (
            ("running-with-completed-list", atif_terminal_step(call_id, running_source, OUTPUT, "")),
            ("completed-with-running-text", atif_running_outer_step(call_id, completed_source)),
            ("quoted-running-header", atif_terminal_step(call_id, running_source, RUNNING_OUTER_RECEIPT)),
            ("missing-empty", atif_terminal_step(call_id, completed_source, OUTPUT)),
            ("swapped-displays", atif_terminal_step(call_id, completed_source, "", OUTPUT)),
            ("wrong-await", atif_terminal_step(call_id, completed_source.replace("})).output", "}).output)"),
                                               OUTPUT, "")),
            ("wrong-session", atif_terminal_step(call_id, completed_source.replace("session_id:r.", "session_id:p."),
                                                 OUTPUT, "")),
            ("extra-source", atif_running_outer_step(call_id, running_source + 'text("sample");\n')),
            ("unsafe-observer-limit", atif_terminal_step(
                call_id, completed_source.replace(f"chars:\"\",yield_time_ms:{TERMINAL_YIELD_MS}",
                                                  f"chars:\"\",yield_time_ms:{1 << 53}"), OUTPUT, "")),
        ):
            self.assert_receipt_rejects_both_modes(label, [step], generic, absent=(reason,))

    def test_completed_mixed_diagnostics_distinguish_raw_surrogates_from_escaped_text(self):
        call_id = "mixed"
        sample = "sample display"
        relative = mixed_patch_declaration(("Add", "note"), relative=True)
        for label, source, chunks, original, diagnostic in (
            ("relative-patch", "\n".join((MIXED_PLAN, relative, MIXED_PATCH_DISPLAY, LOCAL_SHELL)),
             ("{}", sample), "unsupported tool request or outcome", MIXED_PATCH_REASON),
            ("shell-plan", LOCAL_SHELL + MIXED_PLAN + "\ntext(p);\n",
             (sample, "{}"), "unsupported wrapper wait", MIXED_SHELL_PLAN_REASON),
        ):
            for variant, rendered, reason, absent in (
                ("raw-surrogate", "\ud800", original, (diagnostic,)),
                ("escaped-text", r"\u2603\n", diagnostic, (original,)),
            ):
                step = atif_terminal_step(call_id, source, *chunks)
                result = step["observation"]["results"][0]
                result["content"] = result["content"].replace(sample, rendered)
                self.assert_receipt_rejects_both_modes(
                    f"{label}-{variant}", [step], f"call {call_id}: {reason}", absent=absent,
                )

    def test_compound_parallel_plan_shell_diagnostic(self):
        call_id = "compound-parallel"
        reason = "plan_shell_parallel_dispatch_unproved"
        plan = FANOUT_PLAN_QUARTET.removeprefix("const p = await ").removesuffix(";\n")
        member = FINAL_SHELL_STATEMENT.removeprefix("const r = await ").removesuffix(";\n")
        source = (
            "const group = await Promise.all([\n"
            + "\n".join("  " + line for line in plan.splitlines()) + ",\n"
            f"  {member}\n]);\n"
            "for (const member of group) text(member.output ?? member);\n"
        )
        ack = "{}"
        for label, script, chunks, matches in (
            ("parallel", source, (ack, OUTPUT), True),
            ("await-member", source.replace("  tools.update_plan", "  await tools.update_plan"), (ack, OUTPUT), False),
            ("tool-name-as-data", source.replace(member, json.dumps(member)), (ack, OUTPUT), False),
            ("wrong-loop-binding", source.replace("?? member", "?? group"), (ack, OUTPUT), False),
            ("swapped-displays", source, (OUTPUT, ack), False),
            ("extra-display", source, (ack, OUTPUT, ""), False),
            ("empty-shell-display", source, (ack, ""), False),
        ):
            step = atif_terminal_step(call_id, script, *chunks)
            del step["metrics"]["cached_tokens"]
            self.assert_receipt_rejects_both_modes(
                label, [step], f"call {call_id}: {reason if matches else GENERIC_REASON}",
                absent=() if matches else (reason,),
            )

    def test_compound_plan_shell_projection_diagnostics(self):
        call_id = "compound-projection"
        live_reason = "plan_before_shell_typed_live_unresolved"
        member_reason = "plan_before_shell_result_flow_unproved"
        absent = (live_reason, member_reason)
        generic = f"call {call_id}: {GENERIC_REASON}"
        prefix = FANOUT_PLAN_QUARTET.replace("{plan:", '{explanation:"Check sample",plan:')
        prefix += LOCAL_SHELL.removesuffix("text(r.output);\n")
        typed = prefix + TERMINAL_PRINT
        projected = prefix + "text(p.output);\ntext(r.output);\n"
        live_fields = {("session_id" if key == "exit_code" else key): (
            PAIR_SESSION if key == "exit_code" else value) for key, value in TERMINAL_DISPLAY.items()}
        live = json.dumps(live_fields, separators=(",", ":"))
        undefined = "undefined"
        valid = atif_terminal_step(call_id, typed, live)
        earlier_id = "previous-request"
        earlier = atif_terminal_step(earlier_id, 'text("sample");', "")
        self.assert_receipt_rejects_both_modes(
            "earlier-blocker", [earlier, dict(valid, timestamp=LATER, step_id=FIRST_STEP_ID + 1)],
            f"call {earlier_id}: {GENERIC_REASON}", absent=absent,
        )
        for label, change, reason in (
            ("wrong-repeat", lambda step: step["extra"]["tool_call_details"][call_id].update(raw_arguments=typed + "\n"),
             generic),
            ("wrong-status", lambda step: step["extra"]["tool_call_details"][call_id].update(status="running"), generic),
            ("wrong-link", lambda step: step["observation"]["results"][0].update(source_call_id=earlier_id),
             f"call {earlier_id}: observation has no request"),
            ("duplicate-link", lambda step: step["observation"]["results"].extend(step["observation"]["results"][:]),
             f"call {call_id}: duplicate observation"),
            ("contradictory-arguments", lambda step: step["tool_calls"][0].update(
                extra={"raw_arguments": {"input": typed + "\n"}}), f"call {call_id}: tool raw_arguments contradict arguments"),
            ("phase", lambda step: step.update(timestamp=AFTER_PHASE), "step timestamp is outside agent phase"),
        ):
            step = atif_terminal_step(call_id, typed, live)
            change(step)
            self.assert_receipt_rejects_both_modes(label, [step], reason, absent=absent)
        for label, options in (
            ("atif-version", {"change_source": lambda agent: agent.update(version="synthetic-other")}),
            ("harbor-version", {"change_harbor": lambda agent: agent.update(version="synthetic-other")}),
        ):
            self.assert_receipt_rejects_both_modes(label, [valid], generic, absent=absent, **options)
        for label, source, chunks, reason in (
            ("typed-live", typed, (live,), live_reason),
            ("typed-terminal", typed, (json.dumps(TERMINAL_DISPLAY, separators=(",", ":")),), None),
            ("typed-live-newline", typed + "\n", (live,), None),
            ("typed-live-extra-item", typed, ("{}", live), None),
            ("typed-live-extra-field", typed, (live[:-1] + ',"sample":0}',), None),
            ("typed-live-duplicate-field", typed, (live[:-1] + ',"output":"sample"}',), None),
            ("typed-live-wrong-order", typed,
             (json.dumps(dict(reversed(tuple(live_fields.items()))), separators=(",", ":")),), None),
            ("typed-live-bad-session", typed,
             (json.dumps(dict(live_fields, session_id=False), separators=(",", ":")),), None),
            ("member", projected, (undefined, OUTPUT), member_reason),
            ("member-with-ack", projected, ("{}", OUTPUT), None),
            ("member-with-null", projected, ("null", OUTPUT), None),
            ("member-without-item", projected, (OUTPUT,), None),
            ("member-wrong-binding", projected.replace("text(p.output);", "text(r.output);"), (undefined, OUTPUT), None),
            ("member-as-argument", projected.replace(f"cmd:{json.dumps(SCRIPT)}", "cmd:p.output"),
             (undefined, OUTPUT), None),
        ):
            original = (f"call {call_id}: invalid plan before shell result" if label == "typed-live-newline" else generic)
            self.assert_receipt_rejects_both_modes(
                label, [atif_terminal_step(call_id, source, *chunks)],
                f"call {call_id}: {reason}" if reason else original, absent=() if reason else absent,
            )

        for label, step in (
            ("terminal", atif_final_shell_plan_step()),
            ("opaque-output", atif_terminal_step(call_id, prefix + "text(r.output);", live)),
            ("whole-plan", atif_terminal_step(call_id, projected.replace("p.output", "p"), "{}", OUTPUT)),
        ):
            root = self.parent / f"admitted-{label}"
            trial = write_atif_trial(root, [step], agent_name=CODEX_AGENT, agent_version=FOREGROUND_PAIR_AGENT_VERSION)
            write_atif_run_result(root, trial)
            for mode, source in (("--harbor-trial", trial), ("--harbor-run", root)):
                with self.subTest(label=label, mode=mode):
                    self.output = root.with_name(f"{root.name}-export-{mode}")
                    converted = self.invoke(mode, source, "--drop-response-check")
                    self.assertEqual(converted.returncode, 0, converted.stderr)

    def test_completed_mixed_diagnostics_keep_existing_rejections_without_evidence(self):
        call_id = "mixed"
        ack = "{}"
        add = mixed_patch_declaration(("Add", "note"))
        plan_patch = "\n".join((MIXED_PLAN, "text(p);", add, MIXED_PATCH_DISPLAY))
        shell_patch = LOCAL_SHELL + add + "\n" + MIXED_PATCH_DISPLAY + "\n"
        shell_plan = LOCAL_SHELL + MIXED_PLAN + "\ntext(p);\n"
        shell, shell_display = LOCAL_SHELL.splitlines()
        deferred_display = "\n".join((shell, MIXED_PLAN, shell_display + " text(p);"))
        generic = f"call {call_id}: unsupported tool request or outcome"
        wait = f"call {call_id}: unsupported wrapper wait"
        absent = (MIXED_PATCH_REASON, MIXED_SHELL_PLAN_REASON)
        for label, source, chunks, reason in (
            ("wrong-patch-binding", plan_patch.replace("apply_patch(patch)", "apply_patch(other)"), (ack, ack), generic),
            ("wrong-shell-binding", shell_patch.replace("text(r.output)", "text(m.output)"), ("", ack),
             f"call {call_id}: unsupported wrapper\n"),
            ("wrong-plan-binding", plan_patch.replace("text(p)", "text(r)"), (ack, ack), generic),
            ("trailing-source", plan_patch + "\n// sample", (ack, ack), generic),
            ("unobserved-eof", plan_patch + "\n", (ack, ack), generic),
            ("wrong-order", shell_patch, (ack, ""), wait),
            ("wrong-header-order", LOCAL_SHELL + mixed_patch_declaration(("Add", "a"), ("Update", "b"))
             + "\n" + MIXED_PATCH_DISPLAY + "\n", ("", ack), wait),
            ("relative-outside-scope", plan_patch.replace(f"{WORKDIR}/note", "note"), (ack, ack), generic),
            ("parent-path", plan_patch.replace(f"{WORKDIR}/note", f"{WORKDIR}/../note"), (ack, ack), generic),
            ("missing-shell-item", shell_patch, (ack,), wait),
            ("unexpected-shell-item", shell_patch, (OUTPUT, ack), wait),
            ("missing-plan-item", plan_patch, (ack,), generic),
            ("extra-item", plan_patch, (ack, ack, ack), generic),
            ("computed-patch", plan_patch.replace(add, 'const patch = "sample" + "note";'), (ack, ack), generic),
            ("shell-plan-missing-item", shell_plan, (OUTPUT,), wait),
            ("shell-plan-empty-item", shell_plan, ("", ack), wait),
            ("wrong-deferred-binding", deferred_display.replace("text(p);", "text(r);"), (OUTPUT, ack),
             f"call {call_id}: unsupported wrapper\n"),
            ("swapped-deferred-items", deferred_display, (ack, OUTPUT), f"call {call_id}: unsupported wrapper\n"),
        ):
            step = atif_terminal_step(call_id, source, *chunks)
            self.assert_receipt_rejects_both_modes(label, [step], reason, absent=absent)

        for label, content in (
            ("running-list", repr([dict(type="input_text", text=text) for text in (RUNNING_OUTER_RECEIPT, ack)])),
            ("failed-list", repr([dict(type="input_text", text=text) for text in (FAILED_OUTER_HEADER, OUTPUT)])),
        ):
            step = atif_running_outer_step(call_id, shell_patch, content)
            self.assert_receipt_rejects_both_modes(label, [step], wait, absent=absent)

        for label, change in (
            ("atif-version", {"change_source": lambda agent: agent.update(version="synthetic-other")}),
            ("harbor-version", {"change_harbor": lambda agent: agent.update(version="synthetic-other")}),
        ):
            step = atif_terminal_step(call_id, plan_patch, ack, ack)
            self.assert_receipt_rejects_both_modes(label, [step], generic, absent=absent, **change)

        repeated = atif_terminal_step(call_id, plan_patch, ack, ack)
        repeated["extra"]["tool_call_details"][call_id]["raw_arguments"] += "\n"
        self.assert_receipt_rejects_both_modes("repeat-eof", [repeated], generic, absent=absent)
        repeated = atif_terminal_step(call_id, plan_patch, ack, ack)
        repeated["extra"]["tool_call_details"][call_id]["status"] = "failed"
        self.assert_receipt_rejects_both_modes("repeat-status", [repeated], generic, absent=absent)
        later = dict(atif_terminal_step("later", 'text("sample");', ""), timestamp=LATER,
                     step_id=FIRST_STEP_ID + 1)
        final = atif_terminal_step(call_id, shell_plan, OUTPUT, ack)
        self.assert_receipt_rejects_both_modes("not-final", [final, later], wait, absent=absent)
        deferred = atif_terminal_step(call_id, deferred_display, OUTPUT, ack)
        omitted = dict(atif_plan_step("later-plan", PLAN_INPUT), timestamp=LATER, step_id=FIRST_STEP_ID + 1)
        self.assert_receipt_rejects_both_modes(
            "later-omitted-plan", [deferred, omitted], f"call {call_id}: unsupported wrapper\n", absent=absent,
        )

        step = atif_terminal_step(call_id, plan_patch, ack, ack)
        step["tool_calls"][0]["extra"] = {"raw_arguments": {"input": plan_patch + "\n"}}
        self.assert_receipt_rejects_both_modes(
            "request-contradiction", [step], f"call {call_id}: tool raw_arguments contradict arguments", absent=absent,
        )
        step = dict(atif_terminal_step(call_id, plan_patch, ack, ack), timestamp=AFTER_PHASE)
        self.assert_receipt_rejects_both_modes(
            "phase", [step], "step timestamp is outside agent phase", absent=absent,
        )
        earlier = atif_terminal_step("earlier", 'text("sample");', "")
        step = dict(atif_terminal_step(call_id, plan_patch, ack, ack), timestamp=LATER, step_id=FIRST_STEP_ID + 1)
        self.assert_receipt_rejects_both_modes(
            "earlier", [earlier, step], "call earlier: unsupported tool request or outcome", absent=absent,
        )

    def test_completed_mixed_patch_keeps_admitted_prefix_and_blocks_publication(self):
        prefix_id, patch_id, blocker_id = "plan-shell", "standalone-patch", "mixed-patch"
        literal = mixed_patch_declaration(("Add", "note"))
        prefix = atif_plan_before_shell_eof_step(prefix_id)
        standalone = dict(atif_alternate_update_step(patch_id, literal + "\n" + MIXED_PATCH_DISPLAY),
                          timestamp=LATER, step_id=FIRST_STEP_ID + 1)
        mixed = dict(atif_terminal_step(blocker_id, f"{MIXED_PLAN}\ntext(p);\n{literal}\n{MIXED_PATCH_DISPLAY}",
                                        "{}", "{}"), timestamp=LATER, step_id=FIRST_STEP_ID + 2)
        for label, steps in (("controls", [prefix, standalone]), ("later-blocker", [prefix, standalone, mixed])):
            root = self.parent / label
            trial = write_atif_trial(root, steps, agent_name=CODEX_AGENT, agent_version=FOREGROUND_PAIR_AGENT_VERSION)
            write_atif_run_result(root, trial)
            trajectory = trial / "agent/trajectory.json"
            original = trajectory.read_bytes()
            for mode, source in (("--harbor-trial", trial), ("--harbor-run", root)):
                with self.subTest(label=label, mode=mode):
                    self.output = self.parent / f"{label}{mode}"
                    self.assert_no_publication(self.invoke(mode, source), f"call {prefix_id}:", "--drop-response-check")
                    converted = self.invoke(mode, source, "--drop-response-check")
                    if label == "later-blocker":
                        self.assert_no_publication(converted, f"call {blocker_id}: {MIXED_PATCH_REASON}")
                    else:
                        self.assertEqual(converted.returncode, 0, converted.stderr)
                        calls = self.output / TRIAL / "bridge/tool-calls.jsonl"
                        rows = [json.loads(line) for line in calls.read_text().splitlines()]
                        self.assertEqual([(row["tool_call_id"], row["operation_class"], row["step_target_at"])
                                          for row in rows],
                                         [(prefix_id, "foreground_wrapper", START), (patch_id, "add", LATER)])
                    self.assertEqual(trajectory.read_bytes(), original)

    def test_running_patch_then_shell_requires_encoded_acknowledgement(self):
        call_id = "running-patch-shell"
        header = dict(type="input_text", text=RUNNING_OUTER_RECEIPT)
        ack = dict(type="input_text", text="{}")
        encoded = repr([header, ack])
        invalid = f"call {call_id}: unsupported tool request: invalid Add File wrapper"
        for label, script, content, reason in (
            ("quoted", patch_then_shell_source(), encoded, f"call {call_id}: {RUNNING_COMPOUND_REASON}"),
            ("bare", patch_then_shell_source(TERMINAL_SOURCE, final_lf=True), encoded,
             f"call {call_id}: {RUNNING_COMPOUND_REASON}"),
            ("plain", patch_then_shell_source(), RUNNING_OUTER_RECEIPT, invalid),
            ("array", patch_then_shell_source(), [header, ack], invalid),
            ("missing-item", patch_then_shell_source(), repr([header]), invalid),
            ("extra-item", patch_then_shell_source(), repr([header, ack, dict(ack, text="")]), invalid),
            ("empty-item", patch_then_shell_source(), repr([header, dict(ack, text="")]), invalid),
            ("wrong-type", patch_then_shell_source(), repr([header, dict(ack, type="output_text")]), invalid),
            ("failed-header", patch_then_shell_source(), encoded.replace("running", "failed"), invalid),
            ("quoted-header", patch_then_shell_source(),
             atif_terminal_step(call_id, patch_then_shell_source(), RUNNING_OUTER_RECEIPT, "{}")
             ["observation"]["results"][0]["content"], invalid),
            ("quoted-final-lf", patch_then_shell_source(final_lf=True), encoded, invalid),
            ("bare-no-final-lf", patch_then_shell_source(TERMINAL_SOURCE), encoded, invalid),
            ("computed-patch", patch_then_shell_source().replace("apply_patch(patch)", "apply_patch(patch.trim())"),
             encoded, invalid),
            ("multiple-files", patch_then_shell_source().replace("+sample", r"+sample\n*** Add File: /app/other"),
             encoded, invalid),
            ("patch-final-lf", patch_then_shell_source().replace('End Patch"', r'End Patch\n"'), encoded, invalid),
        ):
            self.assert_receipt_rejects_both_modes(
                label, [atif_running_outer_step(call_id, script, content)], reason,
                absent=(RUNNING_COMPOUND_REASON,) if reason == invalid else ())

    def test_completed_patch_then_shell_explains_unproved_file_effects(self):
        call_id = "completed-patch-shell"
        reason = ("patch_effect_and_partial_failure_unproved: "
                  "The linked receipt does not establish file effects or what changes could remain after failure.")
        for label, binding, body, output in (
            ("opaque", "patch", "unrecognized sample", "sample output"),
            ("renamed", "patchData", "another inert sample", FAILED_OUTER_HEADER + "{sample}"),
        ):
            patch = json.dumps(f"*** Begin Patch\n{body}\n*** End Patch")
            shell = LOCAL_SHELL.replace("const r =", "const shellResult =").replace("text(r.", "text(shellResult.")
            script = f"const {binding} = {patch};\ntext(await tools.apply_patch({binding}));\n{shell}"
            step = atif_terminal_step(call_id, script, "{}", output)
            self.assert_receipt_rejects_both_modes(
                label, [step], f"call {call_id}: {reason}", absent=("invalid Add File wrapper",))

    def test_completed_patch_then_shell_keeps_rejections_without_exact_evidence(self):
        call_id = "completed-patch-shell"
        absent = ("patch_effect_and_partial_failure_unproved",)
        fallback = f"call {call_id}: unsupported tool request: invalid Add File wrapper"
        patch = json.dumps("*** Begin Patch\ninert sample\n*** End Patch")
        script = f"const patch = {patch};\ntext(await tools.apply_patch(patch));\n{LOCAL_SHELL}"
        ack, output = "{}", "sample output"
        unsafe_number = str(1 << 53)
        for label, source in (
            ("computed-patch", script.replace(patch, f'{patch} + "sample"')),
            ("wrong-patch-binding", script.replace("apply_patch(patch)", "apply_patch(other)")),
            ("wrong-shell-binding", script.replace("text(r.output)", "text(other.output)")),
            ("duplicate-binding", script.replace("const r ", "const patch ").replace("text(r.", "text(patch.")),
            ("computed-command", script.replace(json.dumps(SCRIPT), "patch.output")),
            ("wrong-workdir", script.replace(json.dumps(WORKDIR), json.dumps(WORKDIR + "/"))),
            ("wrong-number", script.replace(str(TERMINAL_YIELD_MS), unsafe_number)),
            ("unquoted-shell-option", script.replace('"workdir":', "workdir:")),
            ("missing-final-lf", script.removesuffix("\n")),
            ("extra-statement", script + 'text("sample");\n'),
            ("wrong-begin", script.replace("Begin Patch", "Begin Sample")),
            ("patch-final-lf", script.replace('End Patch"', r'End Patch\n"')),
            ("patch-nul", script.replace("inert", r"\u0000inert")),
            ("patch-cr", script.replace("inert", r"\rinert")),
        ):
            self.assert_receipt_rejects_both_modes(
                label, [atif_terminal_step(call_id, source, ack, output)], fallback, absent=absent)

        for label, chunks in (
            ("reordered", (output, ack)),
            ("extra-item", (ack, output, "extra")),
            ("missing-item", (ack,)),
            ("empty-shell-output", (ack, "")),
        ):
            self.assert_receipt_rejects_both_modes(
                label, [atif_terminal_step(call_id, script, *chunks)], fallback, absent=absent)

        for label, change, reason in (
            ("failed-header", lambda s, r, d: r.update(content=r["content"].replace("completed", "failed")), fallback),
            ("running-header", lambda s, r, d: r.update(content=r["content"].replace("completed", "running")), fallback),
            ("receipt-tail", lambda s, r, d: r.update(content=r["content"] + "sample"), fallback),
            ("wrong-type", lambda s, r, d: r.update(content=r["content"].replace("input_text", "output_text")), fallback),
            ("result-extra", lambda s, r, d: r.update(extra={}), fallback),
            ("wrong-repeat", lambda s, r, d: d.update(raw_arguments=script.removesuffix("\n")), fallback),
            ("wrong-status", lambda s, r, d: d.update(status="running"), fallback),
            ("missing-metric", lambda s, r, d: s["metrics"].pop("cached_tokens"), fallback),
            ("extra-metric", lambda s, r, d: s["metrics"].update(sample=0), fallback),
            ("malformed-metrics-extra", lambda s, r, d: s["metrics"].update(extra=[]), fallback),
            ("wrong-link", lambda s, r, d: r.update(source_call_id="unlinked"),
             "call unlinked: observation has no request"),
            ("duplicate-link", lambda s, r, d: s["observation"]["results"].append(dict(r)),
             f"call {call_id}: duplicate observation"),
            ("request-contradiction", lambda s, r, d: s["tool_calls"][0].update(
                extra={"raw_arguments": {"input": ""}}), f"call {call_id}: tool raw_arguments contradict arguments"),
            ("phase", lambda s, r, d: s.update(timestamp=AFTER_PHASE), "step timestamp is outside agent phase"),
        ):
            step = atif_terminal_step(call_id, script, ack, output)
            change(step, step["observation"]["results"][0], step["extra"]["tool_call_details"][call_id])
            self.assert_receipt_rejects_both_modes(label, [step], reason, absent=absent)

        step = atif_terminal_step(call_id, script, ack, output)
        for label, options in (
            ("atif-version", {"change_source": lambda agent: agent.update(version="synthetic-other")}),
            ("harbor-version", {"change_harbor": lambda agent: agent.update(version="synthetic-other")}),
        ):
            self.assert_receipt_rejects_both_modes(label, [step], fallback, absent=absent, **options)
        earlier = atif_terminal_step("earlier-patch-blocker", 'text("sample");', "")
        later = dict(step, timestamp=LATER, step_id=earlier["step_id"] + 1)
        self.assert_receipt_rejects_both_modes(
            "earlier-blocker", [earlier, later], f"call earlier-patch-blocker: {GENERIC_REASON}", absent=absent)

    def test_running_parallel_shell_requires_plain_header_and_exact_layout(self):
        call_id = "running-parallel-shell"
        reason = f"call {call_id}: {RUNNING_COMPOUND_REASON}"
        for label, single, count in (
            ("bare-three", TERMINAL_SOURCE, PARALLEL_TRIO),
            ("bare-four", TERMINAL_SOURCE, PARALLEL_QUARTET),
            ("bare-five", TERMINAL_SOURCE, PARALLEL_QUINTET),
            ("quoted-four", TERMINAL_QUOTED_SOURCE, PARALLEL_QUARTET),
        ):
            producer = atif_running_outer_step(call_id, parallel_shell_source(single, count=count))
            self.assert_receipt_rejects_both_modes(label, [producer], reason)

        script = parallel_shell_source(count=PARALLEL_QUARTET)
        quoted = parallel_shell_source(TERMINAL_QUOTED_SOURCE, count=PARALLEL_QUARTET)
        plan = PLAN_BEFORE_SHELL_MULTILINE.removesuffix("text(p);\n")
        encoded = repr([dict(type="input_text", text=text) for text in (RUNNING_OUTER_RECEIPT, "{}")])
        for label, source, content in (
            ("encoded", script, encoded),
            ("payload", script, RUNNING_OUTER_RECEIPT + OUTPUT),
            ("two-digit-cell", script, RUNNING_OUTER_RECEIPT.replace("ID 8", "ID 82")),
            ("crlf", script, RUNNING_OUTER_RECEIPT.replace("\n", "\r\n")),
            ("terminated", script, RUNNING_OUTER_RECEIPT.replace("running", "terminated")),
            ("pair", parallel_shell_source(), RUNNING_OUTER_RECEIPT),
            ("quoted-five", parallel_shell_source(TERMINAL_QUOTED_SOURCE, count=PARALLEL_QUINTET),
             RUNNING_OUTER_RECEIPT),
            ("renamed", script.replace("const results =", "const x =").replace("of results", "of x"),
             RUNNING_OUTER_RECEIPT),
            ("two-spaces-before-loop", parallel_shell_source(TERMINAL_QUOTED_SOURCE, count=PARALLEL_TRIO)
              .replace("]);\nfor", "]);  for"), RUNNING_OUTER_RECEIPT),
            ("template-loop", quoted.replace("text(r.output);", "{ text(`${r.output}`); }"), RUNNING_OUTER_RECEIPT),
            ("multiline-two-displays", quoted.replace("text(r.output);", '{\n  text(r.output); text("sample");\n}'),
             RUNNING_OUTER_RECEIPT),
            ("plan-prefix", plan + parallel_shell_source(count=PARALLEL_QUINTET), RUNNING_OUTER_RECEIPT),
            ("map", 'const commands = ["printf sample"];\n'
             'const results = await Promise.all(commands.map(cmd => tools.exec_command({cmd})));\n'
             'for (const r of results) text(r.output);\n', RUNNING_OUTER_RECEIPT),
            ("plan-conditional", plan + LOCAL_SHELL + LOCAL_POLL.replace(
                "(await tools.write_stdin", "await tools.write_stdin").replace("})).output", "}).output"),
             RUNNING_OUTER_RECEIPT),
            ("computed-command", script.replace(json.dumps(SCRIPT), "settings.command"), RUNNING_OUTER_RECEIPT),
            ("non-normal-workdir", script.replace(json.dumps(WORKDIR), json.dumps(WORKDIR + "/")),
             RUNNING_OUTER_RECEIPT),
            ("unsafe-number", script.replace(str(TERMINAL_YIELD_MS), str((1 << 53))), RUNNING_OUTER_RECEIPT),
        ):
            self.assert_receipt_rejects_both_modes(
                label, [atif_running_outer_step(call_id, source, content)], f"call {call_id}: {GENERIC_REASON}",
                absent=(RUNNING_COMPOUND_REASON,))

        completed = atif_terminal_step(call_id, script, RUNNING_OUTER_RECEIPT)
        self.assert_receipt_rejects_both_modes(
            "completed-display", [completed], f"call {call_id}: {PARALLEL_REASON}",
            absent=(RUNNING_COMPOUND_REASON,))

    def test_running_residual_fanout_requires_exact_source_and_plain_header(self):
        call_id = "running-fanout"
        exact = f"call {call_id}: {RUNNING_FANOUT_REASON}"
        generic = f"call {call_id}: {GENERIC_REASON}"
        plain = RUNNING_OUTER_RECEIPT
        loop = PARALLEL_END.removeprefix("\n]);")
        plain_short = residual_fanout_source(TERMINAL_SOURCE, PARALLEL_QUARTET, FANOUT_SHORT_LOOP)
        space = residual_fanout_source(TERMINAL_QUOTED_SOURCE, PARALLEL_TRIO, " " + loop[1:], group="results")
        template = residual_fanout_source(
            TERMINAL_QUOTED_SOURCE, PARALLEL_QUARTET,
            '\nfor (const r of results) {\n  text(`Sample $ label\\n${r.output}`);\n}\n', group="results",
        )
        two = residual_fanout_source(
            TERMINAL_QUOTED_SOURCE, PARALLEL_QUARTET,
            '\nfor (const r of results) { text(r.output); text("\\nNote \\"sample\\"\\n"); }\n', group="results",
        )
        plan = FANOUT_PLAN_QUARTET.replace("const p ", "const plan ")
        prefixed = residual_fanout_source(TERMINAL_SOURCE, PARALLEL_QUINTET, loop, group="results", plan=plan)
        encoded = repr([dict(type="input_text", text=plain)])
        completed = atif_terminal_step(call_id, template, plain)["observation"]["results"][0]["content"]
        for label, script, content, reason in (
            ("short-binding", plain_short, plain, exact),
            ("space-before-loop", space, plain, exact),
            ("template", template, plain, exact),
            ("two-displays", two, plain, exact),
            ("plan-prefix", prefixed, plain, exact),
            ("wrong-group", plain_short.replace("of r)", "of results)"), plain, generic),
            ("wrong-item", plain_short.replace("text(x.output)", "text(r.output)"), plain, generic),
            ("wrong-field", template.replace("${r.output}", "${r.status}"), plain, generic),
            ("nested-call", template.replace("${r.output}", "${format(r.output)}"), plain, generic),
            ("tagged", template.replace("text(`", "text(String.raw`"), plain, generic),
            ("second-substitution", template.replace("${r.output}", "${r.output}${r.output}"), plain, generic),
            ("template-suffix", template.replace("${r.output}", "${r.output}extra"), plain, generic),
            ("extra-display", two.replace('); }', '); text("extra"); }'), plain, generic),
            ("extra-statement", template + 'text("extra");\n', plain, generic),
            ("quoted-tool-name", template.replace("tools.exec_command", '"tools.exec_command"'), plain, generic),
            ("encoded", template, encoded, generic),
            ("completed-receipt", template, completed, generic),
        ):
            step = atif_running_outer_step(call_id, script, content)
            if script in (plain_short, prefixed):
                del step["metrics"]["cached_tokens"]
            self.assert_receipt_rejects_both_modes(
                label, [step], reason, absent=(RUNNING_FANOUT_REASON,) if reason == generic else ())

        for defect, change in (
            ("wrong-repeat", lambda s: s["extra"]["tool_call_details"][call_id].update(raw_arguments=template + "\n")),
            ("contradictory-status", lambda s: s["extra"]["tool_call_details"][call_id].update(status="failed")),
            ("unknown-metadata", lambda s: s["extra"].update(note="sample")),
        ):
            step = atif_running_outer_step(call_id, template)
            change(step)
            self.assert_receipt_rejects_both_modes(defect, [step], generic, absent=(RUNNING_FANOUT_REASON,))

        earlier = atif_terminal_step("earlier-fanout-blocker", 'text("sample");', "")
        step = dict(atif_running_outer_step(call_id, template), timestamp=LATER, step_id=FIRST_STEP_ID + 1)
        self.assert_receipt_rejects_both_modes(
            "earlier-blocker", [earlier, step], f"call earlier-fanout-blocker: {GENERIC_REASON}",
            absent=(RUNNING_FANOUT_REASON,),
        )
        invalid = atif_running_outer_step(call_id, template, encoded)
        later = dict(atif_running_outer_step("later-fanout", template), timestamp=LATER, step_id=FIRST_STEP_ID + 1)
        self.assert_receipt_rejects_both_modes(
            "later-source-cannot-repair", [invalid, later], generic, absent=(RUNNING_FANOUT_REASON,),
        )

    def test_running_compound_keeps_integrity_and_request_order(self):
        call_id, earlier_id, wait_id = "producer", "earlier", "outer-wait"
        encoded = repr([dict(type="input_text", text=text) for text in (RUNNING_OUTER_RECEIPT, "{}")])
        for route, source, receipt, fallback in (
            ("patch", patch_then_shell_source(), encoded, "unsupported tool request: invalid Add File wrapper"),
            ("parallel", parallel_shell_source(count=PARALLEL_QUARTET), RUNNING_OUTER_RECEIPT, GENERIC_REASON),
        ):
            for label, change, reason in (
                ("repeat", lambda s, c, r, d: d.update(raw_arguments=source + "\n"), f"call {call_id}: {fallback}"),
                ("failed", lambda s, c, r, d: d.update(status="failed"), f"call {call_id}: {fallback}"),
                ("terminated", lambda s, c, r, d: d.update(status="terminated"), f"call {call_id}: {fallback}"),
                ("step-extra", lambda s, c, r, d: s["extra"].update(note="sample"), f"call {call_id}: {fallback}"),
                ("result-extra", lambda s, c, r, d: r.update(extra={"tool_result_is_error": True}),
                 f"call {call_id}: {fallback}"),
                ("link", lambda s, c, r, d: r.update(source_call_id="unlinked"),
                 "call unlinked: observation has no request"),
                ("duplicate", lambda s, c, r, d: s["observation"]["results"].append(dict(r)),
                 f"call {call_id}: duplicate observation"),
                ("request-contradiction", lambda s, c, r, d: c.update(extra={"raw_arguments": {"input": ""}}),
                 f"call {call_id}: tool raw_arguments contradict arguments"),
            ):
                step = atif_running_outer_step(call_id, source, receipt)
                change(step, step["tool_calls"][0], step["observation"]["results"][0],
                       step["extra"]["tool_call_details"][call_id])
                self.assert_receipt_rejects_both_modes(f"{route}-{label}", [step], reason,
                                                      absent=(RUNNING_COMPOUND_REASON,))

            step = atif_running_outer_step(call_id, source, receipt)
            self.assert_receipt_rejects_both_modes(
                f"{route}-atif-version", [step], f"call {call_id}: {fallback}",
                absent=(RUNNING_COMPOUND_REASON,), change_source=lambda agent: agent.update(version="synthetic-other"))
            self.assert_receipt_rejects_both_modes(
                f"{route}-harbor-version", [step], f"call {call_id}: {fallback}",
                absent=(RUNNING_COMPOUND_REASON,), change_harbor=lambda agent: agent.update(version="synthetic-other"))
            earlier = atif_terminal_step(earlier_id, 'text("sample");', "")
            later_step_number = FIRST_STEP_ID + 1
            self.assert_receipt_rejects_both_modes(
                f"{route}-earlier", [earlier, dict(step, timestamp=LATER, step_id=later_step_number)],
                f"call {earlier_id}: {GENERIC_REASON}", absent=(RUNNING_COMPOUND_REASON,))

            wait = dict(atif_terminal_step(wait_id, "", "{}"), timestamp=LATER, step_id=later_step_number)
            wait["tool_calls"][0].update(function_name="wait", arguments={"cell_id": PAIR_SESSION})
            self.assert_receipt_rejects_both_modes(
                f"{route}-later-wait", [step, wait], f"call {call_id}: {RUNNING_COMPOUND_REASON}",
                absent=(f"call {wait_id}:",))

    def test_failed_outer_receipt_explains_unproved_effects(self):
        call_id = "failed"
        for label, script in (
            ("misspelled-option", LOCAL_SHELL.replace("yield_time_ms", "yield_time_m")),
            ("incomplete-display", LOCAL_SHELL.removesuffix(");\n")),
            ("plan-output", atif_plan_before_shell_step(call_id, "output")["tool_calls"][0]["arguments"]["input"]),
        ):
            step = atif_terminal_step(call_id, script, "sample diagnostic")
            result = step["observation"]["results"][0]
            result["content"] = result["content"].replace("Script completed", "Script failed")
            self.assert_receipt_rejects_both_modes(label, [step], f"call {call_id}: {FAILED_OUTER_REASON}")

    def test_failed_outer_receipt_keeps_other_rejections(self):
        call_id = "failed"
        script = LOCAL_SHELL.replace("yield_time_ms", "yield_time_m")
        header = dict(type="input_text", text=FAILED_OUTER_HEADER)
        body = dict(type="input_text", text="sample diagnostic")
        failed = repr([header, body])
        for label, content in (
            ("plain", FAILED_OUTER_HEADER),
            ("missing-item", repr([header])),
            ("empty-item", repr([header, dict(type="input_text", text="")])),
            ("extra-item", repr([header, body, body])),
            ("wrong-item-type", repr([header, dict(type="output_text", text=body["text"])])),
            ("inexact-wall-time", failed.replace("0.1", "0.10")),
            ("completed-quote", repr([dict(header, text=FAILED_OUTER_HEADER.replace("failed", "completed")),
                                      dict(body, text=FAILED_OUTER_HEADER)])),
        ):
            step = atif_running_outer_step(call_id, script, content)
            self.assert_receipt_rejects_both_modes(
                label, [step], f"call {call_id}: unknown or duplicate wrapper option", absent=(FAILED_OUTER_REASON,))

        for label, reason, change in (
            ("repeat", f"call {call_id}: unknown or duplicate wrapper option",
             lambda s, c, r, d: d.update(raw_arguments=LOCAL_SHELL)),
            ("status", f"call {call_id}: unknown or duplicate wrapper option",
             lambda s, c, r, d: d.update(status="failed")),
            ("link", "call other: observation has no request",
             lambda s, c, r, d: r.update(source_call_id="other")),
            ("duplicate-result", f"call {call_id}: duplicate observation",
             lambda s, c, r, d: s["observation"]["results"].append(dict(r))),
            ("request-contradiction", f"call {call_id}: tool raw_arguments contradict arguments",
             lambda s, c, r, d: c.update(extra={"raw_arguments": {"input": LOCAL_SHELL}})),
        ):
            step = atif_running_outer_step(call_id, script, failed)
            change(step, step["tool_calls"][0], step["observation"]["results"][0],
                   step["extra"]["tool_call_details"][call_id])
            self.assert_receipt_rejects_both_modes(label, [step], reason, absent=(FAILED_OUTER_REASON,))

        step = atif_running_outer_step(call_id, script, failed)
        self.assert_receipt_rejects_both_modes(
            "version", [step], f"call {call_id}: unknown or duplicate wrapper option",
            absent=(FAILED_OUTER_REASON,), change_source=lambda agent: agent.update(version="synthetic-other"))
        earlier = atif_terminal_step("earlier", 'text("sample");', "")
        step.update(timestamp=LATER, step_id=FIRST_STEP_ID + 1)
        self.assert_receipt_rejects_both_modes(
            "earlier", [earlier, step], "call earlier: unsupported tool request or outcome",
            absent=(FAILED_OUTER_REASON,))

    def test_linked_failed_receipt_on_unresolved_exec(self):
        parallel_member = LOCAL_SHELL.splitlines()[0].removeprefix("const r = await ").removesuffix(";")
        parallel = (f"const parts = await Promise.all([{parallel_member}, {parallel_member}]);\n"
                    "const body = parts.map(part => part.output).join('');\n"
                    "const patch = await tools.apply_patch(body);\ntext(patch);\n")
        branch = (LOCAL_SHELL.splitlines()[0].replace("const r ", "const sample ") + "\n"
                  "if (sample.exit_code === 0) { await tools.apply_patch(sample.output); }\n")
        call_id = "linked-failed"
        header = dict(type="input_text", text=FAILED_OUTER_HEADER)
        body = dict(type="input_text", text="Sample diagnostic")
        for label, script, text in (
            ("syntax", "const = ;", "Sample's diagnostic"),
            ("parallel", parallel, body["text"]),
            ("branch", branch, "Another sample's diagnostic"),
        ):
            step = atif_running_outer_step(call_id, script, repr([header, dict(body, text=text)]))
            self.assert_receipt_rejects_both_modes(
                label, [step], f"call {call_id}: {FAILED_OUTER_REASON}: The receipt does not prove effects or nondispatch.",
            )

        script = "const = ;"
        generic = f"call {call_id}: unsupported tool request or outcome"
        failed = repr([header, body])
        for label, content in (
            ("plain-failed", FAILED_OUTER_HEADER),
            ("running-list", repr([dict(header, text=RUNNING_OUTER_RECEIPT), body])),
            ("missing-item", repr([header])),
            ("extra-item", repr([header, body, body])),
            ("empty-item", repr([header, dict(body, text="")])),
            ("wrong-item", repr([header, dict(body, type="output_text")])),
            ("decoy-header", repr([dict(header, text=FAILED_OUTER_HEADER.replace("failed", "completed")),
                                   dict(body, text=FAILED_OUTER_HEADER)])),
        ):
            step = atif_running_outer_step(call_id, script, content)
            self.assert_receipt_rejects_both_modes(label, [step], generic, absent=(FAILED_OUTER_REASON,))

        for label, reason, change in (
            ("unlinked", "observation has no request",
             lambda s, r, d: r.update(source_call_id="other")),
            ("duplicate-observation", "duplicate observation",
             lambda s, r, d: s["observation"]["results"].append(dict(r))),
            ("repeat", generic, lambda s, r, d: d.update(raw_arguments=script + "\n")),
            ("status", generic, lambda s, r, d: d.update(status="failed")),
            ("metrics", generic, lambda s, r, d: s["metrics"].pop("cached_tokens")),
            ("phase", "step timestamp is outside agent phase",
             lambda s, r, d: s.update(timestamp=AFTER_PHASE)),
        ):
            step = atif_running_outer_step(call_id, script, failed)
            change(step, step["observation"]["results"][0], step["extra"]["tool_call_details"][call_id])
            self.assert_receipt_rejects_both_modes(label, [step], reason, absent=(FAILED_OUTER_REASON,))

        earlier = atif_terminal_step("earlier", 'text("sample");', "")
        later = dict(atif_running_outer_step(call_id, script, failed),
                     timestamp=LATER, step_id=FIRST_STEP_ID + 1)
        self.assert_receipt_rejects_both_modes(
            "earlier", [earlier, later], "call earlier: unsupported tool request or outcome",
            absent=(FAILED_OUTER_REASON,),
        )
        singleton = atif_running_outer_step(call_id, image_source(IMAGE_PATH), failed)
        self.assert_receipt_rejects_both_modes(
            "singleton", [singleton], f"call {call_id}: invalid image read completion envelope",
            absent=(FAILED_OUTER_REASON,),
        )

    def test_failed_outer_receipt_keeps_duplicate_option_as_first_blocker(self):
        call_id = "duplicate-workdir"
        content = repr([dict(type="input_text", text=text) for text in (FAILED_OUTER_HEADER, "sample diagnostic")])
        later = atif_running_outer_step("later-failed", LOCAL_SHELL.replace("yield_time_ms", "yield_time_m"), content)
        later.update(timestamp=LATER, step_id=FIRST_STEP_ID + 1)
        for label, key in (("quoted", '"workdir"'), ("unquoted", "workdir")):
            script = LOCAL_SHELL.replace('"yield_time_ms":', f'{key}:"/sample", "yield_time_ms":')
            duplicate = atif_running_outer_step(call_id, script, content)
            self.assert_receipt_rejects_both_modes(
                f"duplicate-{label}", [duplicate, later], f"call {call_id}: unknown or duplicate wrapper option",
                absent=(FAILED_OUTER_REASON,))

    def test_running_plan_before_shell_conflicts_with_display_layout(self):
        call_id = "plan-shell"
        step, _ = atif_extra_plan_before_shell_step(call_id, "after", quoted_shell=True, cached=False)
        step["observation"]["results"][0]["content"] = RUNNING_OUTER_RECEIPT
        self.assert_receipt_rejects_both_modes("layout", [step], f"call {call_id}: {PLAN_LAYOUT_REASON}",
                                              absent=(RUNNING_OUTER_REASON, FAILED_OUTER_REASON))

    def test_running_plan_before_shell_eof_conflicts_with_display_layout(self):
        call_id = "plan-shell"
        step, _ = atif_extra_plan_before_shell_step(
            call_id, "after", explanation=False, quoted_shell=True, final_lf=False, cached=False)
        step["observation"]["results"][0]["content"] = RUNNING_OUTER_RECEIPT
        self.assert_receipt_rejects_both_modes("layout-eof", [step], f"call {call_id}: {PLAN_LAYOUT_REASON}",
                                              absent=(RUNNING_OUTER_REASON, FAILED_OUTER_REASON))

    def test_running_plan_before_shell_eof_keeps_other_rejections(self):
        call_id = "plan-shell"
        invalid = f"call {call_id}: {INVALID_WRAPPER_RECEIPT}"
        absent = (PLAN_LAYOUT_REASON, RUNNING_OUTER_REASON, FAILED_OUTER_REASON)
        for label, reason, receipt, change_input in (
            ("completed", f"call {call_id}: unsupported plan before shell layout", None, None),
            ("payload", invalid, RUNNING_OUTER_RECEIPT + OUTPUT, None),
            ("quoted", invalid, repr([dict(type="input_text", text=RUNNING_OUTER_RECEIPT)]), None),
            ("binding", invalid, RUNNING_OUTER_RECEIPT,
             lambda script: script.replace("const p =", "const plan =").replace("text(p);", "text(plan);")),
            ("three-entries", invalid, RUNNING_OUTER_RECEIPT,
             lambda script: script.replace('  {step:"Write sample",status:"completed"},\n', "")),
            ("workdir", invalid, RUNNING_OUTER_RECEIPT,
             lambda script: script.replace(json.dumps(WORKDIR), json.dumps(WORKDIR + "/"))),
            ("unquoted-options", invalid, RUNNING_OUTER_RECEIPT, None),
            ("repeat", f"call {call_id}: missing or contradictory plan before shell details",
             RUNNING_OUTER_RECEIPT, None),
            ("link", "call other: observation has no request", RUNNING_OUTER_RECEIPT, None),
            ("earlier", "call earlier: unsupported tool request or outcome", RUNNING_OUTER_RECEIPT, None),
        ):
            step, _ = atif_extra_plan_before_shell_step(
                call_id, "after", explanation=False, quoted_shell=label != "unquoted-options",
                final_lf=False, cached=False)
            result = step["observation"]["results"][0]
            detail = step["extra"]["tool_call_details"][call_id]
            if receipt is not None:
                result["content"] = receipt
            if change_input is not None:
                script = change_input(detail["raw_arguments"])
                detail["raw_arguments"] = step["tool_calls"][0]["arguments"]["input"] = script
            steps = [step]
            if label == "repeat":
                detail["raw_arguments"] += "\n"
            elif label == "link":
                result["source_call_id"] = "other"
            elif label == "earlier":
                step.update(timestamp=LATER, step_id=FIRST_STEP_ID + 1)
                steps.insert(0, atif_terminal_step("earlier", 'text("sample");', ""))
            self.assert_receipt_rejects_both_modes(label, steps, reason, absent=absent)

    def test_running_plan_before_shell_requires_verified_layout_and_receipt(self):
        call_id = "plan-shell"
        invalid = f"call {call_id}: {INVALID_WRAPPER_RECEIPT}"
        for label, layout, reason, change in (
            ("running-list", "after", invalid,
             lambda s, r, d: r.update(content=repr([dict(type="input_text", text=RUNNING_OUTER_RECEIPT)]))),
            ("running-payload", "after", invalid, lambda s, r, d: r.update(content=RUNNING_OUTER_RECEIPT + OUTPUT)),
            ("running-repeat", "after", f"call {call_id}: missing or contradictory plan before shell details",
             lambda s, r, d: d.update(raw_arguments=LOCAL_SHELL)),
            ("running-result-extra", "after", invalid, lambda s, r, d: r.update(note="sample")),
            ("running-source", "output", invalid, lambda s, r, d: None),
        ):
            step, _ = atif_extra_plan_before_shell_step(call_id, layout, quoted_shell=True)
            result = step["observation"]["results"][0]
            result["content"] = RUNNING_OUTER_RECEIPT
            change(step, result, step["extra"]["tool_call_details"][call_id])
            self.assert_receipt_rejects_both_modes(label, [step], reason, absent=(PLAN_LAYOUT_REASON,))

        step, _ = atif_extra_plan_before_shell_step(call_id, "after", quoted_shell=True)
        step["observation"]["results"][0]["content"] = RUNNING_OUTER_RECEIPT
        self.assert_receipt_rejects_both_modes(
            "running-version", [step], f"call {call_id}: unsupported plan before shell agent version",
            absent=(PLAN_LAYOUT_REASON,), change_source=lambda agent: agent.update(version="synthetic-other"))

    def test_plan_before_shell_completed_output_can_quote_status(self):
        call_id = "plan-shell"
        for mode in ("--harbor-trial", "--harbor-run"):
            with self.subTest(mode=mode):
                step, projected = atif_extra_plan_before_shell_step(call_id, "after", quoted_shell=True)
                completed = FAILED_OUTER_HEADER.replace("Script failed", "Script completed")
                step["observation"]["results"][0]["content"] = repr([
                    dict(type="input_text", text=text) for text in (completed, "{}", FAILED_OUTER_HEADER)
                ])
                root = self.parent / mode
                trial = write_atif_trial(root, [step], agent_name=CODEX_AGENT,
                                         agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                write_atif_run_result(root, trial)
                self.output = self.parent / f"export-{mode}"
                converted = self.invoke(mode, trial if mode == "--harbor-trial" else root, "--drop-response-check")
                self.assertEqual(converted.returncode, 0, converted.stderr)
                record = json.loads((self.output / trial.name / "bridge" / "tool-calls.jsonl").read_bytes())
                self.assertEqual((record["tool_call_id"], record["status"], record["wrapper"]["script"]),
                                 (call_id, "completed", projected))

    def test_parallel_shell_diagnostic_in_trial_and_run(self):
        call_id = "parallel-shell"
        for label, single in (("bare", TERMINAL_SOURCE), ("quoted", TERMINAL_QUOTED_SOURCE)):
            with self.subTest(layout=label):
                root = self.parent / label
                blocked = atif_terminal_step(call_id, parallel_shell_source(single), "", OUTPUT)
                trial = write_atif_trial(root, [blocked], name="z-blocked", agent_name=CODEX_AGENT,
                                         agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                valid = write_atif_trial(root, [atif_terminal_step("valid", PLAN_INPUT, "{}")],
                                         name="a-valid", agent_name=CODEX_AGENT,
                                         agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                write_atif_run_result(root, valid, trial)
                for mode, source in (("--harbor-trial", trial), ("--harbor-run", root)):
                    for options in ((), ("--drop-response-check",)):
                        with self.subTest(mode=mode, options=options):
                            result = self.invoke(mode, source, *options)
                            self.assert_no_publication(result, f"call {call_id}: {PARALLEL_REASON}")

    def assert_fixed_map_rejection(self, label, steps, call_id, reason):
        root = self.parent / label
        trial = write_atif_trial(root, steps, name="z-blocked", agent_name=CODEX_AGENT,
                                 agent_version=FOREGROUND_PAIR_AGENT_VERSION)
        valid = write_atif_trial(root, [atif_terminal_step("valid", PLAN_INPUT, "{}")],
                                 name="a-valid", agent_name=CODEX_AGENT,
                                 agent_version=FOREGROUND_PAIR_AGENT_VERSION)
        write_atif_run_result(root, valid, trial)
        blocker = f"trial {trial.name!r}: call {call_id}: {reason}\n"
        for mode, source in (("--harbor-trial", trial), ("--harbor-run", root)):
            for options in ((), ("--drop-response-check",)):
                with self.subTest(label=label, mode=mode, options=options):
                    converted = self.invoke(mode, source, *options)
                    self.assert_no_publication(converted)
                    self.assertEqual(converted.stderr, f"{source.name!r}: {blocker}")

    def test_fixed_map_diagnostic_in_trial_and_run(self):
        for label, script, displays in fixed_map_sources():
            reason = JOINED_MAP_REASON if label == "joined-template" else FIXED_MAP_REASON
            step = atif_terminal_step(label, script, *displays)
            self.assert_fixed_map_rejection(label, [step], label, reason)

    def test_fixed_map_indexed_compact_spelling_in_trial_and_run(self):
        forms = {name: (source, items) for name, source, items in fixed_map_sources()}
        spaced, displays = forms["indexed-template"]
        keys = ("cmd", "workdir", "yield_time_ms", "max_output_tokens")
        compact = spaced
        for key in keys:
            compact = compact.replace(f"{key}: ", f"{key}:")
        compact = compact.replace("(r,i) => {", "(r,i)=>{")
        label = "indexed-compact"
        self.assert_fixed_map_rejection(
            label, [atif_terminal_step(label, compact, *displays)], label, FIXED_MAP_REASON
        )

        for label, source, items in (
            *((f"mixed-{key}", compact.replace(f"{key}:", f"{key}: "), displays) for key in keys),
            ("compact-display-only", spaced.replace("(r,i) => {", "(r,i)=>{"), displays),
            ("compact-options-only", compact.replace("(r,i)=>{", "(r,i) => {"), displays),
            ("wrong-display-index", compact.replace("files[i]", "files[0]"), displays),
            ("short-source-array", compact.replace('"one",', ""), displays),
            ("long-source-array", compact.replace('"one",', '"zero","one",'), displays),
            ("short-indexed-receipt", compact, displays[1:]),
            ("long-indexed-receipt", compact, (*displays, OUTPUT)),
        ):
            step = atif_terminal_step(label, source, *items)
            self.assert_fixed_map_rejection(label, [step], label, GENERIC_REASON)

    def test_fixed_map_joined_bare_binding_in_trial_and_run(self):
        forms = {name: (source, items) for name, source, items in fixed_map_sources()}
        parenthesized, displays = forms["joined-template"]
        bare = parenthesized.replace("async (n) => {", "async n => {")
        label = "joined-bare"
        self.assert_fixed_map_rejection(
            label, [atif_terminal_step(label, bare, *displays)], label, JOINED_MAP_REASON
        )

        for label, source, items in (
            ("wrong-bare-binding", bare.replace("async n =>", "async name =>"), displays),
            ("wrong-joined-substitution", bare.replace("${n}", "${name}"), displays),
            ("empty-joined-receipt", bare, ()),
            ("extra-joined-item", bare, (*displays, OUTPUT)),
        ):
            step = atif_terminal_step(label, source, *items)
            self.assert_fixed_map_rejection(label, [step], label, GENERIC_REASON)

        label = "malformed-joined-receipt"
        step = atif_terminal_step(label, bare, *displays)
        receipt = step["observation"]["results"][0]
        receipt["content"] = receipt["content"].removesuffix("]")
        self.assert_fixed_map_rejection(label, [step], label, GENERIC_REASON)

        label = "mismatched-joined-repeat"
        step = atif_terminal_step(label, bare, *displays)
        step["extra"]["tool_call_details"][label]["raw_arguments"] = parenthesized
        self.assert_fixed_map_rejection(label, [step], label, GENERIC_REASON)

        label = "joined-after-earlier-blocker"
        first = atif_terminal_step("first-blocker", 'text("unproved");', OUTPUT)
        step = atif_terminal_step(label, bare, *displays)
        self.assert_fixed_map_rejection(label, [first, step], "first-blocker", GENERIC_REASON)

    def test_running_fixed_map_explains_unproved_member_dispatch(self):
        pair = f'["sample",{json.dumps(SCRIPT)}]'
        pairs = ",\n  ".join([pair] * PARALLEL_QUARTET)
        script = (
            f"const pairs = [\n  {pairs}\n];\n"
            "const results = await Promise.all(pairs.map(async ([label,cmd]) => {\n"
            f"  const r = await tools.exec_command({{cmd,workdir:{json.dumps(WORKDIR)},"
            f"yield_time_ms:{TERMINAL_YIELD_MS},max_output_tokens:{TERMINAL_MAX_TOKENS}}});\n"
            '  return `${label.toUpperCase()}: ${r.output || "empty"}`;\n'
            "}));\nresults.forEach(text);\n"
        )
        reason = (
            "shell_literal_form_unproved: The callback-bound command is not a direct literal request. "
            "The running receipt does not establish per-member dispatch or results."
        )
        for label, source, receipt, want in (
            ("running-map", script, RUNNING_OUTER_RECEIPT, reason),
            ("renamed-map", script.replace("pairs", "entries").replace("results", "outputs"),
             RUNNING_OUTER_RECEIPT, reason),
            ("two-wall-digits", script, RUNNING_OUTER_RECEIPT.replace("47.6", "07.6"), reason),
            ("one-wall-digit", script, RUNNING_OUTER_RECEIPT.replace("47.6", "7.6"), GENERIC_REASON),
            ("wrong-count", script.replace(f",\n  {pair}", "", 1), RUNNING_OUTER_RECEIPT, GENERIC_REASON),
            ("wrong-map", script.replace("pairs.map", "other.map"), RUNNING_OUTER_RECEIPT, GENERIC_REASON),
            ("wrong-command", script.replace("[label,cmd]", "[cmd,label]"), RUNNING_OUTER_RECEIPT, GENERIC_REASON),
            ("wrong-result", script.replace("results.forEach", "pairs.forEach"), RUNNING_OUTER_RECEIPT, GENERIC_REASON),
            ("wrong-template", script.replace("toUpperCase()", "toLowerCase()"), RUNNING_OUTER_RECEIPT, GENERIC_REASON),
            ("noncompact-pair", script.replace('["sample",', '["sample", ', 1),
             RUNNING_OUTER_RECEIPT, GENERIC_REASON),
            ("extra-output", script, RUNNING_OUTER_RECEIPT + "sample", GENERIC_REASON),
            ("completed-map", script, PLAN_RESULT, GENERIC_REASON),
        ):
            step = atif_terminal_step(label, source)
            step["observation"]["results"][0]["content"] = receipt
            self.assert_fixed_map_rejection(label, [step], label, want)

        label = "running-map-wrong-repeat"
        step = atif_terminal_step(label, script)
        step["observation"]["results"][0]["content"] = RUNNING_OUTER_RECEIPT
        step["extra"]["tool_call_details"][label]["raw_arguments"] += "\n"
        self.assert_fixed_map_rejection(label, [step], label, GENERIC_REASON)

    def test_state_filter_explains_unproved_effect_and_omission(self):
        pattern = "/amber|birch|cedar|elm|maple|spruce|willow|fern/i"
        script = (
            f'const selected = prior.filter(item => {pattern}.test(item.left+" "+item.right));\n'
            "text(selected);\n"
        )
        display = "opaque {note}: 'sample'"
        reason = "effect_or_omission_unproved: Receiver provenance, effects, and safe omission are unproved."
        for label, source, items, want in (
            ("state-filter", script, (display,), reason),
            ("renamed-filter", script.replace("item.", "entry.").replace("item =>", "entry =>"),
             ('opaque {"note": "sample"}',), reason),
            ("wrong-member", script.replace("item.right", "other.right"), (display,), GENERIC_REASON),
            ("wrong-display", script.replace("text(selected)", "text(prior)"), (display,), GENERIC_REASON),
            ("local-receiver", "const prior = [];\n" + script, (display,), GENERIC_REASON),
            ("self-receiver", script.replace("prior", "selected"), (display,), GENERIC_REASON),
            ("literal-receiver", script.replace("prior", "true"), (display,), GENERIC_REASON),
            ("missing-flag", script.replace("/i.test", "/.test"), (display,), GENERIC_REASON),
            ("extra-flag", script.replace("/i.test", "/ig.test"), (display,), GENERIC_REASON),
            ("moved-bar", script.replace("amber|birch", "ambe|rbirch"), (display,), GENERIC_REASON),
            ("escaped-bar", script.replace("|", r"\|", 1), (display,), GENERIC_REASON),
            ("empty-display", script, ("",), GENERIC_REASON),
            ("extra-display", script, (display, OUTPUT), GENERIC_REASON),
        ):
            step = atif_terminal_step(label, source, *items)
            self.assert_fixed_map_rejection(label, [step], label, want)

        label = "state-filter-wrong-link"
        step = atif_terminal_step(label, script, display)
        step["observation"]["results"][0]["source_call_id"] = "other"
        self.assert_fixed_map_rejection(label, [step], "other", "observation has no request")

    def test_guarded_patch_explains_unproved_generated_patch_and_effects(self):
        pattern = r"/^(sample\[[^\r\n]*\])(?:\r?\n)?$/"
        shell = TERMINAL_SOURCE.removesuffix(TERMINAL_PRINT + "\n")
        script = (
            shell + f"const match = r.output.match({pattern});\n"
            'if (!match) {\n  text("no sample");\n  exit();\n}\n'
            "const data = `before ${match[1]} after`;\n"
            "const reply = await tools.apply_patch(data);\n"
            'text(typeof reply === "string" ? reply : JSON.stringify(reply));\n'
        )
        unsupported = "unsupported wrapper"
        reason = ("patch_effect_not_statically_bounded: "
                  "The linked display does not establish patch contents or file effects.")
        ack = "{}"
        for label, source, items, want in (
            ("guarded-patch", script, (ack,), reason),
            ("guard-display", script.replace('"no sample"', json.dumps(ack)), (ack,), reason),
            ("renamed-capture", script.replace("const match", "const found").replace("!match", "!found")
             .replace("${match", "${found"), (ack,), reason),
            ("literal-operand", script.replace("apply_patch(data)", 'apply_patch("sample")'), (ack,), unsupported),
            ("wrong-capture-receiver", script.replace("r.output", "other.output"), (ack,), unsupported),
            ("wrong-capture", script.replace("${match[1]}", "${other[1]}"), (ack,), unsupported),
            ("wrong-guard", script.replace("!match", "!other"), (ack,), unsupported),
            ("wrong-operand", script.replace("apply_patch(data)", "apply_patch(other)"), (ack,), unsupported),
            ("wrong-display", script.replace("stringify(reply)", "stringify(data)"), (ack,), unsupported),
            ("extra-substitution", script.replace("${match[1]}", "${match[1]}${other}"), (ack,), unsupported),
            ("capture-flag", script.replace("$/);", "$/m);"), (ack,), unsupported),
            ("capture-class", script.replace(r"[^\r\n]", r"[^\n\r]"), (ack,), unsupported),
            ("capture-suffix", script.replace(r"\r?\n", r"\r\n?"), (ack,), unsupported),
            ("capture-escape", script.replace(r"\]", "]"), (ack,), unsupported),
            ("wrong-ack", script, ("{ }",), unsupported),
            ("no-ack", script, (), unsupported),
            ("extra-ack", script, (ack, ack), unsupported),
            ("earlier-option-error", script.replace(",workdir:", ",unknown:"),
             (ack,), "unknown or duplicate wrapper option"),
        ):
            self.assert_fixed_map_rejection(label, [atif_terminal_step(label, source, *items)], label, want)

        for label, field, value, want in (
            ("guarded-patch-failed", "header", "Script failed",
             f"{FAILED_OUTER_REASON}: The receipt does not prove effects or nondispatch. "
             "It does not identify which operation failed."),
            ("guarded-patch-bad-header", "header", "Script completed early", unsupported),
            ("guarded-patch-wrong-repeat", "repeat", script + "\n", unsupported),
        ):
            step = atif_terminal_step(label, script, ack)
            if field == "header":
                result = step["observation"]["results"][0]
                result["content"] = result["content"].replace("Script completed", value)
            else:
                step["extra"]["tool_call_details"][label]["raw_arguments"] = value
            self.assert_fixed_map_rejection(label, [step], label, want)

        label = "guarded-patch-after-blocker"
        first = atif_terminal_step("earlier", 'text("unproved");', OUTPUT)
        step = atif_terminal_step(label, script, ack)
        self.assert_fixed_map_rejection(label, [first, step], "earlier", GENERIC_REASON)

    def test_fixed_map_requires_complete_statements_and_exact_bindings(self):
        forms = {name: (source, items) for name, source, items in fixed_map_sources()}
        script, displays = forms["pass-through"]
        indexed, indexed_displays = forms["indexed-template"]
        joined, joined_display = forms["joined-template"]
        returned, returned_displays = forms["returned-name"]
        for label, source, items in (
            ("array-binding", script.replace("cmds.map", "other.map"), displays),
            ("result-binding", script.replace("rs.length", "other.length"), displays),
            ("callback-binding", script.replace("exec_command(args)", "exec_command(other)"), displays),
            ("wrong-label", returned.replace("${name}", "${other}"), returned_displays),
            ("wrong-workdir", returned.replace(",cmd,workdir])", ",cmd,other])"), returned_displays),
            ("wrong-output", indexed.replace("${r.output}", "${rs.output}"), indexed_displays),
            ("wrong-template-binding", indexed.replace("${name}", "${other}"), indexed_displays),
            ("extra-substitution", indexed.replace("${name}", "${name}${name}"), indexed_displays),
            ("extra-dispatch", returned.replace("return `", "tools.exec_command({});\n  return `"), returned_displays),
            ("extra-statement", script + 'text("sample");\n', displays),
            ("spread", script.replace("{cmd:", "{...args,cmd:"), displays),
            ("sparse-array", indexed.replace('"one",', ","), indexed_displays),
            ("computed-member", indexed.replace('"one",', "labels[0],"), indexed_displays),
            ("short-array", indexed.replace('"one",', ""), indexed_displays),
            ("long-array", indexed.replace('"one",', '"zero","one",'), indexed_displays),
            ("directory", script.replace(json.dumps(WORKDIR), '"/app/../app"'), displays),
            ("unsafe-integer", script.replace(str(TERMINAL_YIELD_MS), str(1 << 53)), displays),
            ("decoy", f"text({json.dumps(script)});\n", displays),
            ("invalid-separator", joined.replace(r'"\n"', r'"\ud800"'), joined_display),
        ):
            step = atif_terminal_step(label, source, *items)
            self.assert_fixed_map_rejection(label, [step], label, GENERIC_REASON)

    def test_fixed_map_requires_exact_linked_receipt_count(self):
        _, script, displays = next(fixed_map_sources())
        _, joined, joined_display = list(fixed_map_sources())[-1]
        first, *rest = displays
        for label, source, items, reason in (
            ("empty-item", script, ("", *rest), FIXED_MAP_REASON),
            ("short-list", script, tuple(rest), GENERIC_REASON),
            ("notice-like-short-list", script, ("Output truncated…",), GENERIC_REASON),
            ("notice-like-item", script, ("Output truncated…", *rest), FIXED_MAP_REASON),
            ("extra-item", script, (*displays, first), GENERIC_REASON),
            ("header-only", script, (), GENERIC_REASON),
            ("joined-extra-item", joined, (*joined_display, first), GENERIC_REASON),
        ):
            step = atif_terminal_step(label, source, *items)
            self.assert_fixed_map_rejection(label, [step], label, reason)

        for label, reason, change in (
            ("repeat", GENERIC_REASON, lambda s, r, d: d.update(raw_arguments=script + "\n")),
            ("detail-status", GENERIC_REASON, lambda s, r, d: d.update(status="running")),
            ("running", GENERIC_REASON, lambda s, r, d: r.update(content=RUNNING_OUTER_RECEIPT)),
            ("failed", GENERIC_REASON, lambda s, r, d: r.update(
                content=r["content"].replace("Script completed", "Script failed"))),
            ("extra-item-field", GENERIC_REASON, lambda s, r, d: r.update(
                content=r["content"].removesuffix("}]") + ", 'extra': True}]")),
            ("no-cache-counter", GENERIC_REASON, lambda s, r, d: s["metrics"].pop("cached_tokens")),
            ("duplicate", "duplicate observation", lambda s, r, d: s["observation"]["results"].append(r)),
            ("unlinked", "observation has no request", lambda s, r, d: r.update(source_call_id="other")),
        ):
            step = atif_terminal_step(label, script, *displays)
            change(step, step["observation"]["results"][0], step["extra"]["tool_call_details"][label])
            self.assert_fixed_map_rejection(label, [step], "other" if label == "unlinked" else label, reason)

    def test_short_fixed_map_receipts_in_trial_and_run(self):
        object_literal = TERMINAL_QUOTED_SOURCE.split("tools.exec_command(", 1)[1].split(");", 1)[0]
        objects = ",\n  ".join([object_literal] * PARALLEL_PAIR)
        f1 = (f"const cmds = [\n  {objects}\n];\n"
              "const results = await Promise.all(cmds.map(c => tools.exec_command(c)));\n"
              "for (const r of results) text(r.output);\n")
        pairs = ",\n  ".join(f"[{json.dumps(SCRIPT)}, {json.dumps(WORKDIR)}]"
                             for _ in range(PARALLEL_QUINTET))
        f5 = (f"const cmds = [\n  {pairs}\n];\n"
              "const rs = await Promise.all(cmds.map(([cmd, workdir]) => tools.exec_command({"
              f"cmd, workdir, yield_time_ms: {TERMINAL_YIELD_MS}, max_output_tokens: {TERMINAL_MAX_TOKENS}"
              "})));\nfor (let i = 0; i < rs.length; i++) {\n  text(`Sample ${cmds[i][0]}: ${rs[i].output}`);\n}")
        notice = "Output truncated…"
        for form, source, expected, missing in (
            ("pass-through", f1, PARALLEL_PAIR, "1 missing position"),
            ("command-pairs", f5, PARALLEL_QUINTET, "4 missing positions"),
        ):
            reason = (f"{PARALLEL_REASON}: mapped shell arguments, not one literal shell request; "
                      f"linked receipt has 1 display position for {expected} expected ({missing}). "
                      "Per-member results are unproved.")
            for layout, items, want in (
                ("short", (OUTPUT,), reason),
                ("nested-notice", (notice,), reason),
                ("full", (notice, *[""] * (expected - 1)), GENERIC_REASON),
                ("header-only", (), GENERIC_REASON),
            ):
                label = f"{form}-{layout}"
                step = atif_terminal_step(label, source, *items)
                if form == "command-pairs":
                    del step["metrics"]["cached_tokens"]
                self.assert_fixed_map_rejection(label, [step], label, want)

        label = "command-pairs-partial"
        step = atif_terminal_step(label, f5, OUTPUT, notice)
        del step["metrics"]["cached_tokens"]
        self.assert_fixed_map_rejection(label, [step], label, GENERIC_REASON)

        for original, changes in (
            (f1, (
                ("wrong-object-binding", f1.replace("exec_command(c)", "exec_command(other)")),
                ("wrong-object-key", f1.replace('"workdir":', "workdir:")),
                ("extra-map-statement", f1 + 'text("sample");\n'),
            )),
            (f5, (
                ("wrong-tuple-binding", f5.replace("({cmd, workdir,", "({cmd, other,")),
                ("wrong-array-index", f5.replace("cmds[i][0]", "cmds[0][0]")),
                ("wrong-result-index", f5.replace("rs[i].output", "rs[0].output")),
                ("template-suffix", f5.replace("${rs[i].output}`", "${rs[i].output}!`")),
                ("sparse-array", f5.replace(f"[{json.dumps(SCRIPT)}, {json.dumps(WORKDIR)}]", "", 1)),
            )),
        ):
            for label, source in changes:
                step = atif_terminal_step(label, source, notice)
                if original == f5:
                    del step["metrics"]["cached_tokens"]
                self.assert_fixed_map_rejection(label, [step], label, GENERIC_REASON)

        for label, want, change in (
            ("short-wrong-repeat", GENERIC_REASON, lambda r, d: d.update(raw_arguments=f1 + "\n")),
            ("short-wrong-status", GENERIC_REASON, lambda r, d: d.update(status="running")),
            ("short-failed", f"{FAILED_OUTER_REASON}: The receipt does not prove effects or nondispatch.",
             lambda r, d: r.update(content=r["content"].replace("Script completed", "Script failed"))),
            ("short-running", GENERIC_REASON, lambda r, d: r.update(content=RUNNING_OUTER_RECEIPT)),
            ("short-malformed", GENERIC_REASON, lambda r, d: r.update(
                content=r["content"].removesuffix("}]") + ", 'extra': True}]")),
        ):
            step = atif_terminal_step(label, f1, notice)
            change(step["observation"]["results"][0], step["extra"]["tool_call_details"][label])
            self.assert_fixed_map_rejection(label, [step], label, want)

        label = "short-wrong-step"
        step = atif_terminal_step(label, f1, notice)
        later = atif_step([], step.pop("observation")["results"], timestamp=START)
        self.assert_fixed_map_rejection(label, [step, later], label, "observation links to a different step")

        label = "short-after-earlier-blocker"
        first = atif_terminal_step("first-blocker", 'text("unproved");', OUTPUT)
        step = atif_terminal_step(label, f1, notice)
        self.assert_fixed_map_rejection(label, [first, step], "first-blocker", GENERIC_REASON)

    def test_parallel_shell_diagnostic_after_literal_plan(self):
        call_id = "parallel-after-plan"
        prefix = PLAN_BEFORE_SHELL_MULTILINE.removesuffix("text(p);\n")
        for label, plan, single in (("p", prefix, TERMINAL_SOURCE),
                                     ("plan", prefix.replace("const p ", "const plan "), TERMINAL_QUOTED_SOURCE)):
            with self.subTest(binding=label):
                root = self.parent / label
                grouped = atif_terminal_step(call_id, plan + parallel_shell_source(single), "", "")
                earlier = atif_bash("earlier-bash")
                earlier["extra"] = {"fixture_note": "Not foreground ownership evidence."}
                trial = write_atif_trial(
                    root, [atif_step([earlier], [atif_bash_result("earlier-bash")], timestamp=START), grouped],
                    agent_name=CODEX_AGENT, agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                write_atif_run_result(root, trial)
                for mode, source in (("--harbor-trial", trial), ("--harbor-run", root)):
                    converted = self.invoke(mode, source, "--drop-response-check")
                    self.assert_no_publication(converted, f"call {call_id}: {PARALLEL_REASON}")

    def test_parallel_shell_diagnostic_with_clipped_display_list(self):
        call_id = "clipped-list"
        root = self.parent / "run"
        blocked = atif_terminal_step(call_id, parallel_shell_source(), "Sample clipped text…")
        trial = write_atif_trial(root, [blocked], agent_name=CODEX_AGENT,
                                 agent_version=FOREGROUND_PAIR_AGENT_VERSION)
        write_atif_run_result(root, trial)
        for mode, source in (("--harbor-trial", trial), ("--harbor-run", root)):
            self.assert_no_publication(self.invoke(mode, source), f"call {call_id}: {PARALLEL_REASON}")

    def test_completed_residual_fanout_requires_the_linked_receipt_encoding(self):
        call_id = "completed-fanout"
        reason = f"call {call_id}: {MIXED_SHELL_PLAN_REASON}"
        fallback = f"call {call_id}: {GENERIC_REASON}"
        rows = [dict(TERMINAL_DISPLAY, exit_code=-FIRST_STEP_ID, output=text)
                for text in (OUTPUT, RUNNING_OUTER_RECEIPT, "sample third", "", "sample last")]
        compact = json.dumps(rows, separators=(",", ":"))
        loop = residual_fanout_source(TERMINAL_SOURCE, PARALLEL_TRIO, FANOUT_SHORT_LOOP,
                                      plan=FANOUT_PLAN_TRIO.replace("const p ", "const plan "))
        long_array = residual_fanout_source(TERMINAL_QUOTED_SOURCE, PARALLEL_QUINTET, FANOUT_TYPED_PRINT,
                                            plan=FANOUT_PLAN_QUARTET.replace("const p ", "const plan "))
        short_array = residual_fanout_source(TERMINAL_QUOTED_SOURCE, PARALLEL_PAIR, FANOUT_TYPED_PRINT,
                                             plan=FANOUT_PLAN_QUARTET)
        short_rows = rows[:PARALLEL_PAIR]
        short_compact = json.dumps(short_rows, separators=(",", ":"))
        live = dict(rows[-1])
        live["session_id"] = live.pop("exit_code")
        reordered = dict(output=OUTPUT)
        reordered.update(rows[-1])
        for label, source, chunks, expected in (
            ("loop", loop, (OUTPUT, "", "sample last"), reason),
            ("long-array", long_array, (compact,), reason),
            ("short-array", short_array, (short_compact,), reason),
            ("loop-with-array", loop, (compact,), fallback),
            ("array-with-positions", long_array, tuple(row["output"] for row in rows), fallback),
            ("missing-empty-object", long_array,
             (json.dumps([row for row in rows if row["output"]], separators=(",", ":")),), fallback),
            ("extra-object", short_array, (compact,), fallback),
            ("extra-text-position", short_array, (short_compact, ""), fallback),
            ("extra-member-field", short_array,
             (json.dumps([short_rows[0], dict(rows[-1], note="sample")], separators=(",", ":")),), fallback),
            ("wrong-field-order", short_array,
             (json.dumps([short_rows[0], reordered], separators=(",", ":")),), fallback),
            ("wrong-field-type", short_array,
             (json.dumps([short_rows[0], dict(rows[-1], exit_code=True)], separators=(",", ":")),), fallback),
            ("live-member", short_array, (json.dumps([short_rows[0], live], separators=(",", ":")),), fallback),
            ("duplicate-field", short_array, (short_compact.replace('"output":', '"output":"","output":'),), fallback),
            ("truncated-array", long_array, (compact[:-1],), fallback),
            ("trailing-content", short_array, (short_compact + "{}",), fallback),
            ("wrong-plan-binding", long_array.replace("const plan ", "const p "), (compact,), fallback),
            ("wrong-output-binding", short_array.replace("JSON.stringify(r)", "JSON.stringify(x)"),
             (short_compact,), fallback),
            ("additional-operation", loop + 'text("sample");\n', ("", OUTPUT, ""), fallback),
        ):
            step = atif_terminal_step(call_id, source, *chunks)
            del step["metrics"]["cached_tokens"]
            self.assert_receipt_rejects_both_modes(
                label, [step], expected, absent=(MIXED_SHELL_PLAN_REASON,) if expected == fallback else ())

    def test_completed_direct_group_template_displays(self):
        inline = '\nfor (const r of results) { text(r.output); text(`mark:${r.exit_code ?? "unknown"}`); }\n'
        wrapped = inline.replace("mark:", r"\nSample:").replace('}`', r'}End\n`')
        indexed = r" r.forEach((x,i)=>{ text(`tag\n${i+1} / ${x.output}`); });" + "\n"
        quartet = ("", "label", OUTPUT, "label") * PARALLEL_PAIR
        trio = (OUTPUT, "", OUTPUT)
        reason = ("shell_wrapper_dataflow_or_order_unproved: The parallel shell group has a template display. "
                  "The receipt does not prove member outcomes or order.")
        for label, count, group, tail, chunks, expected in (
            ("inline", PARALLEL_QUARTET, "results", inline, quartet, reason),
            ("wrapped", PARALLEL_QUARTET, "results", wrapped, quartet, reason),
            ("indexed", PARALLEL_TRIO, "r", indexed, trio, reason),
            ("tagged", PARALLEL_QUARTET, "results", inline.replace("text(`", "text(tag`"), quartet, GENERIC_REASON),
            ("fallback", PARALLEL_QUARTET, "results", inline.replace('"unknown"', "other()"), quartet, GENERIC_REASON),
            ("reassigned", PARALLEL_QUARTET, "results", "\nresults = [];" + inline, quartet, GENERIC_REASON),
            ("wrong-group", PARALLEL_TRIO, "rs", indexed, trio, GENERIC_REASON),
            ("wrong-item", PARALLEL_TRIO, "r", indexed.replace("x.output", "r.output"), trio, GENERIC_REASON),
            ("method", PARALLEL_TRIO, "r", indexed.replace("x.output", "x.output.trim()"), trio, GENERIC_REASON),
            ("arithmetic", PARALLEL_TRIO, "r", indexed.replace("x.output", "x.output+1"), trio, GENERIC_REASON),
            ("extra", PARALLEL_TRIO, "r", indexed + 'text("extra");\n', trio, GENERIC_REASON),
            ("short", PARALLEL_QUARTET, "results", inline, quartet[:-1], GENERIC_REASON),
            ("excess", PARALLEL_TRIO, "r", indexed, (*trio, ""), GENERIC_REASON),
        ):
            script = residual_fanout_source(TERMINAL_SOURCE, count, tail, group=group)
            step = atif_terminal_step(label, script, *chunks)
            self.assert_receipt_rejects_both_modes(
                label, [step], f"call {label}: {expected}", absent=(reason,) if expected != reason else ())

    def test_completed_direct_group_short_receipt(self):
        reason = ("Parallel shell wrapper; the linked receipt has fewer display positions than the source layout. "
                  "Member outcomes and order are unproved.")
        quoted = residual_fanout_source(
            TERMINAL_QUOTED_SOURCE, PARALLEL_QUARTET, PARALLEL_END.removeprefix("\n]);").rstrip(), group="results")
        bare = residual_fanout_source(
            TERMINAL_SOURCE, PARALLEL_QUARTET, '\nfor (const r of results) { text(r.output); text("sample"); }\n',
            group="results")
        full = ("", "sample") * PARALLEL_QUARTET
        for label, script, chunks, expected in (
            ("quoted", quoted, (OUTPUT,), reason),
            ("bare", bare, (OUTPUT,), reason),
            ("notice", bare, ("Sample output was truncated.\nSample text.",), reason),
            ("empty-position", quoted, ("",), reason),
            ("full", bare, full, PARALLEL_REASON),
            ("excess", bare, (*full, ""), GENERIC_REASON),
            ("malformed", bare, (OUTPUT,), GENERIC_REASON),
            ("running", bare, (OUTPUT,), GENERIC_REASON),
            ("failed", bare, (OUTPUT,), f"{FAILED_OUTER_REASON}: The receipt does not prove effects or nondispatch."),
            ("wrong-repeat", quoted, (OUTPUT,), GENERIC_REASON),
            ("unrelated", bare.replace("of results", "of r"), (OUTPUT,), GENERIC_REASON),
            ("different-count", bare.replace(",\n" + bare.splitlines()[2], "", 1), (OUTPUT,), GENERIC_REASON),
            ("earlier", bare, (OUTPUT,), GENERIC_REASON),
        ):
            step = atif_terminal_step(label, script, *chunks)
            receipt = step["observation"]["results"][0]
            if label == "running":
                receipt["content"] = RUNNING_OUTER_RECEIPT
            elif label == "failed":
                receipt["content"] = receipt["content"].replace("Script completed", "Script failed")
            elif label == "malformed":
                receipt["content"] = receipt["content"].removesuffix("]")
            elif label == "wrong-repeat":
                step["extra"]["tool_call_details"][label]["raw_arguments"] += "\n"
            steps = [step]
            call_id = label
            if label == "earlier":
                call_id = "first-blocker"
                steps.insert(0, atif_terminal_step(call_id, 'text("sample");', ""))
            self.assert_receipt_rejects_both_modes(
                label, steps, f"call {call_id}: {expected}", absent=(reason,) if expected != reason else ())

    def test_completed_direct_group_mixed_receipt(self):
        shell = parallel_shell_source().splitlines()[1].removesuffix(",")
        web = '  tools.web__run({search_query:[{q:"sample"}],response_length:"short"})'
        tail = "\n]);\ntext(JSON.stringify(results));\n"
        script = PARALLEL_START + ",\n".join((shell, web)) + tail
        typed = json.dumps(TERMINAL_DISPLAY, separators=(",", ":"))
        opaque = json.dumps('opaque {sample}\n"quoted"')
        display = f"[{typed},{opaque}]"
        reason = ("Mixed parallel shell/web group; the linked display does not establish a replay mapping "
                  "for the second tool or a serial operation order.")
        for label, request, chunks, expected in (
            ("mixed", script, (display,), reason),
            ("reversed-tools", PARALLEL_START + ",\n".join((web, shell)) + tail, (display,), GENERIC_REASON),
            ("reversed-results", script, (f"[{opaque},{typed}]",), GENERIC_REASON),
            ("quoted-web", PARALLEL_START + ",\n".join((shell, shell.replace(
                json.dumps(SCRIPT), json.dumps(web.strip())))) + tail, (display,), GENERIC_REASON),
            ("selector", script.replace('q:"sample"', 'q:"sample",selector:"extra"'), (display,), GENERIC_REASON),
            ("extra-member", script.replace(tail, ",\n" + shell + tail), (display,), GENERIC_REASON),
            ("fake-array", script, (json.dumps(display),), GENERIC_REASON),
            ("separate-displays", script, (typed, opaque), GENERIC_REASON),
            ("missing-field", script, (display.replace('"chunk_id":"abc123",', ""),), GENERIC_REASON),
            ("duplicate-field", script, (display.replace('"exit_code":', '"exit_code":0,"exit_code":'),),
             GENERIC_REASON),
            ("live-field", script, (display.replace('"exit_code"', '"session_id"'),), GENERIC_REASON),
            ("wrong-type", script, (display.replace('"exit_code":0', '"exit_code":"0"'),), GENERIC_REASON),
            ("wrong-version", script, (display,), GENERIC_REASON),
        ):
            step = atif_terminal_step(label, request, *chunks)
            del step["metrics"]["cached_tokens"]
            change = (lambda source: source.update(version="synthetic-other")) if label == "wrong-version" else None
            self.assert_receipt_rejects_both_modes(
                label, [step], f"call {label}: {expected}", absent=(reason,) if expected != reason else (),
                change_source=change)

    def test_completed_direct_group_computed_member(self):
        literal = parallel_shell_source().splitlines()[1].removesuffix(",")
        template = r"`printf ${git} ${git} ${git} ${git}\n`"
        computed = literal.replace(json.dumps(SCRIPT), template)
        prefix = 'const git = "sample";\n' + PARALLEL_START.replace("results", "[bundles, examples]")
        tail = '\n]);\ntext("first:"+bundles.output+" next:"+examples.output);\n'
        script = prefix + ",\n".join((computed, literal)) + tail
        reason = ("Parallel shell group with a computed command; the linked display does not establish command "
                  "bytes, member outcomes, or order.")
        for label, request, chunks, expected in (
            ("computed", script, (OUTPUT,), reason),
            ("opaque", script, ("",), reason),
            ("wrong-binding", script.replace("${git}", "${other}", 1), (OUTPUT,), GENERIC_REASON),
            ("nested-call", script.replace("${git}", "${String(git)}", 1), (OUTPUT,), GENERIC_REASON),
            ("tagged", script.replace("cmd:`", "cmd:tag`"), (OUTPUT,), GENERIC_REASON),
            ("extra-reference", script.replace("${git}", "${git}${git}", 1), (OUTPUT,), GENERIC_REASON),
            ("literal-member", script.replace(template, json.dumps(SCRIPT)), (OUTPUT,), GENERIC_REASON),
            ("spacing", script.replace("[bundles, examples]", "[bundles,examples]"), (OUTPUT,), GENERIC_REASON),
            ("wrong-order", script.replace('bundles.output+" next:"+examples.output',
                                           'examples.output+" next:"+bundles.output'), (OUTPUT,), GENERIC_REASON),
            ("extra-statement", script + 'text("extra");\n', (OUTPUT,), GENERIC_REASON),
            ("workdir", script.replace(json.dumps(WORKDIR), '"/app/../app"', 1), (OUTPUT,), GENERIC_REASON),
            ("extra-item", script, (OUTPUT, ""), GENERIC_REASON),
        ):
            step = atif_terminal_step(label, request, *chunks)
            self.assert_receipt_rejects_both_modes(
                label, [step], f"call {label}: {expected}", absent=(reason,) if expected != reason else ())

    def test_parallel_display_diagnostic_checks_bindings_and_boundaries(self):
        initializer = parallel_shell_source().removesuffix(PARALLEL_END) + "\n]);"
        for label, source, reason in (
            ("lf-eof", initializer + "\nfor (const r of results) text(r.output);", PARALLEL_REASON),
            ("space-lf", initializer.replace("const results", "const rs")
             + " for (const r of rs) text(r.output);\n", PARALLEL_REASON),
            ("short-binding", initializer.replace("const results", "const r")
             + "\nfor (const x of r) text(x.output);\n", PARALLEL_REASON),
            ("wrong-group", initializer + "\nfor (const r of rs) text(r.output);\n", GENERIC_REASON),
            ("wrong-item", initializer + "\nfor (const x of results) text(x.output);\n", GENERIC_REASON),
            ("wrong-read", initializer + "\nfor (const r of results) text(x.output);\n", GENERIC_REASON),
            ("space-eof", initializer + " for (const r of results) text(r.output);", GENERIC_REASON),
            ("extra-operation", initializer + '\nfor (const r of results) text(r.output);\ntext("extra");\n',
             GENERIC_REASON),
        ):
            step = atif_terminal_step(label, source, "", OUTPUT)
            self.assert_receipt_rejects_both_modes(
                label, [step], f"call {label}: {reason}",
                absent=(PARALLEL_REASON,) if reason == GENERIC_REASON else ())

    def test_parallel_display_diagnostic_checks_complete_display_shapes(self):
        initializer = parallel_shell_source().removesuffix(PARALLEL_END) + "\n]);\n"
        loop = "for (const r of results) "
        for label, start, tail, displays, reason in (
            ("for-each", initializer.replace("const results", "const rs"),
             "rs.forEach(r => text(r.output));\n", ("", OUTPUT), PARALLEL_REASON),
            ("block", initializer, loop + "{\n  text(r.output);\n}\n", ("", OUTPUT), PARALLEL_REASON),
            ("literal-suffix", initializer, loop + 'text(r.output + "sample");\n',
             ("sample", OUTPUT), PARALLEL_REASON),
            ("two-displays", initializer, loop + '{\n  text(r.output);\n  text("sample");\n}\n',
             ("", "sample", OUTPUT, "sample"), PARALLEL_REASON),
            ("projection", initializer, loop
             + "text(JSON.stringify({ exit_code: r.exit_code, output: r.output, "
             "wall_time_seconds: r.wall_time_seconds, session_id: r.session_id }));\n",
             ("{}", "{}"), PARALLEL_REASON),
            ("duplicate-key", initializer, loop + "text(JSON.stringify({output:r.output,output:r.exit_code}));\n",
             ("{}", "{}"), GENERIC_REASON),
            ("wrong-field", initializer, loop + "text(JSON.stringify({output:r.unproved}));\n",
             ("{}", "{}"), GENERIC_REASON),
            ("wrong-projection-item", initializer, loop + "text(JSON.stringify({output:x.output}));\n",
             ("{}", "{}"), GENERIC_REASON),
            ("computed-projection", initializer, loop + 'text(JSON.stringify({["output"]:r.output}));\n',
             ("{}", "{}"), GENERIC_REASON),
            ("nested-call", initializer, loop + "text(JSON.stringify({output:format(r.output)}));\n",
             ("{}", "{}"), GENERIC_REASON),
            ("indexed-for-each", initializer.replace("const results", "const rs"),
             "rs.forEach((r,i) => text(r.output));\n", ("", OUTPUT), GENERIC_REASON),
            ("template-tail", initializer, loop + "{ text(r.output); text(`${r.exit_code}`); }\n",
             ("", OUTPUT), GENERIC_REASON),
            ("additional-tool", initializer, loop + '{ text(r.output); tools.update_plan({}); }\n',
             ("", OUTPUT), GENERIC_REASON),
        ):
            step = atif_terminal_step(label, start + tail, *displays)
            self.assert_receipt_rejects_both_modes(
                label, [step], f"call {label}: {reason}",
                absent=(PARALLEL_REASON,) if reason == GENERIC_REASON else ())

    def test_parallel_display_diagnostic_checks_positional_key_spelling(self):
        bare = parallel_shell_source().splitlines()[1].removesuffix(",")
        partial = bare.replace(",workdir:", ',"workdir":').replace(",yield_time_ms:", ',"yield_time_ms":')
        tail = '\n]);\nfor (const r of results) text(r.output + "sample");\n'
        for label, members, reason in (
            ("mixed-keys-in-order", (bare, partial, partial), PARALLEL_REASON),
            ("mixed-keys-out-of-order", (partial, bare, partial), GENERIC_REASON),
            ("mixed-keys-extra-member", (bare, partial, partial, partial), GENERIC_REASON),
            ("mixed-tool", (bare, "  tools.web__run({})"), GENERIC_REASON),
            ("computed-member", (bare, bare.replace(json.dumps(SCRIPT), "input.cmd")), GENERIC_REASON),
            ("new-tail-after-plan", (bare, bare), GENERIC_REASON),
        ):
            prefix = PLAN_BEFORE_SHELL_MULTILINE.removesuffix("text(p);\n") if label == "new-tail-after-plan" else ""
            source = prefix + PARALLEL_START + ",\n".join(members) + tail
            step = atif_terminal_step(label, source, *("" for _ in members))
            self.assert_receipt_rejects_both_modes(
                label, [step], f"call {label}: {reason}",
                absent=(PARALLEL_REASON,) if reason == GENERIC_REASON else ())

    def test_parallel_display_diagnostic_checks_receipt_extent_and_link(self):
        tail = '\n]);\nfor (const r of results) { text(r.output); text("sample"); }\n'
        script = parallel_shell_source().removesuffix(PARALLEL_END) + tail
        displays = ("", "sample", OUTPUT, "sample")
        for label, chunks, reason, change in (
            ("complete", displays, PARALLEL_REASON, lambda r, d: None),
            ("missing-position", displays[:-1], GENERIC_REASON, lambda r, d: None),
            ("notice-in-display", ("Sample output was truncated.\nSample text.",), GENERIC_REASON,
             lambda r, d: None),
            ("too-many", (*displays, ""), GENERIC_REASON, lambda r, d: None),
            ("running", displays, GENERIC_REASON, lambda r, d: r.update(content=RUNNING_OUTER_RECEIPT)),
            ("failed", displays, GENERIC_REASON,
             lambda r, d: r.update(content=r["content"].replace("Script completed", "Script failed"))),
            ("malformed", displays, GENERIC_REASON, lambda r, d: r.update(content=r["content"] + "x")),
            ("receipt-extra", displays, GENERIC_REASON, lambda r, d: r.update(note="sample")),
            ("wrong-repeat", displays, GENERIC_REASON, lambda r, d: d.update(raw_arguments=script + "\n")),
            ("unlinked", displays, "observation has no request", lambda r, d: r.update(source_call_id="other")),
            ("earlier-error", displays, GENERIC_REASON, lambda r, d: None),
        ):
            blocked = atif_terminal_step(label, script, *chunks)
            change(blocked["observation"]["results"][0], blocked["extra"]["tool_call_details"][label])
            steps = [blocked]
            if label == "earlier-error":
                steps.insert(0, atif_terminal_step("first-blocker", 'text("sample");', ""))
            call_id = {"earlier-error": "first-blocker", "unlinked": "other"}.get(label, label)
            self.assert_receipt_rejects_both_modes(
                label, steps, f"call {call_id}: {reason}",
                absent=(PARALLEL_REASON,) if reason != PARALLEL_REASON else ())

    def test_parallel_shell_diagnostic_member_bound(self):
        max_members = 5
        member = parallel_shell_source().splitlines()[1].removesuffix(",")
        call_id = "parallel-member-bound"
        for count, reason in ((max_members, PARALLEL_REASON), (max_members + 1, GENERIC_REASON)):
            root = self.parent / f"members-{count}"
            script = PARALLEL_START + ",\n".join([member] * count) + PARALLEL_END
            blocked = atif_terminal_step(call_id, script, *([""] * count))
            trial = write_atif_trial(root, [blocked], agent_name=CODEX_AGENT,
                                     agent_version=FOREGROUND_PAIR_AGENT_VERSION)
            write_atif_run_result(root, trial)
            for mode, source in (("--harbor-trial", trial), ("--harbor-run", root)):
                with self.subTest(count=count, mode=mode):
                    self.assert_no_publication(self.invoke(mode, source), f"call {call_id}: {reason}")

    def test_parallel_shell_diagnostic_requires_exact_source(self):
        script = parallel_shell_source()
        quoted = parallel_shell_source(TERMINAL_QUOTED_SOURCE)
        bare_member = script.split("\n", 1)[1].partition(",\n")[0]
        quoted_member = quoted.split("\n", 1)[1].partition(",\n")[0]
        prefix = PLAN_BEFORE_SHELL_MULTILINE.removesuffix("text(p);\n")
        plan_call = prefix.removeprefix("const p = await ").strip().removesuffix(";")
        unsafe_integer = 1 << 53
        for label, source in (
            ("quoted", f"text({json.dumps(script)});\n"),
            ("comment", f"/*\n{script}*/\n"),
            ("opaque-command", f"tools.exec_command({{cmd:{json.dumps(script)}}});\n"),
            ("computed-command", script.replace(json.dumps(SCRIPT), "args.command")),
            ("spread", script.replace("{cmd:", "{...args,cmd:")),
            ("template", script.replace(json.dumps(SCRIPT), "`printf sample`")),
            ("number", script.replace(str(TERMINAL_YIELD_MS), str(unsafe_integer))),
            ("directory", script.replace(json.dumps(WORKDIR), '"/app/../app"')),
            ("login", parallel_shell_source(TERMINAL_SOURCE.replace("});\n", ",login:false});\n"))),
            ("mixed-keys", script.replace(bare_member, quoted_member)),
            ("wrong-result", script.replace("const results =", "const all =")),
            ("wrong-output", script.replace("text(r.output)", "text(results.output)")),
            ("extra-final-lf", script + "\n"),
            ("extra-statement", script + 'text("sample");\n'),
            ("plan-read", prefix + "text(p);\n" + script),
            ("plan-status", prefix.replace('"pending"', '"unknown"') + script),
            ("plan-in-array", script.replace(PARALLEL_START, PARALLEL_START + f"  {plan_call},\n")),
            ("fixed-map", 'const results = await Promise.all([{"cmd":"printf sample"}]'
                          '.map(x => tools.exec_command(x)));' + PARALLEL_END.split("]);")[1]),
        ):
            with self.subTest(label=label):
                step = atif_terminal_step(label, source, "", OUTPUT)
                trial = write_atif_trial(self.parent, [step], name=label, agent_name=CODEX_AGENT,
                                         agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                self.assert_no_publication(self.invoke("--harbor-trial", trial), f"call {label}: {GENERIC_REASON}")

    def test_parallel_shell_diagnostic_requires_exact_linked_completion(self):
        script = parallel_shell_source()
        for defect, reason in (
            ("running", GENERIC_REASON), ("failed", GENERIC_REASON),
            ("extra-item", GENERIC_REASON), ("broken-item", GENERIC_REASON), ("missing-item", GENERIC_REASON),
            ("repeat", GENERIC_REASON), ("status", GENERIC_REASON), ("detail-id", GENERIC_REASON),
            ("harbor-version", GENERIC_REASON), ("atif-version", GENERIC_REASON),
            ("missing", "missing observation"), ("link", "observation has no request"),
            ("earlier", GENERIC_REASON),
        ):
            with self.subTest(defect=defect):
                step = atif_terminal_step(defect, script, "", OUTPUT)
                receipt = step["observation"]["results"][0]
                evidence = step["extra"]["tool_call_details"][defect]
                if defect == "running":
                    receipt["content"] = RUNNING_OUTER_RECEIPT
                elif defect == "failed":
                    receipt["content"] = receipt["content"].replace("Script completed", "Script failed")
                elif defect == "extra-item":
                    step = atif_terminal_step(defect, script, "", OUTPUT, "")
                elif defect == "broken-item":
                    receipt["content"] = receipt["content"].removesuffix("}]")
                elif defect == "missing-item":
                    step = atif_terminal_step(defect, script)
                elif defect == "repeat":
                    evidence["raw_arguments"] += "\n"
                elif defect == "status":
                    evidence["status"] = "failed"
                elif defect == "detail-id":
                    step["extra"]["tool_call_details"] = {"other": evidence}
                elif defect == "missing":
                    del step["observation"]
                elif defect == "link":
                    receipt["source_call_id"] = "unlinked"
                steps = [step]
                if defect == "earlier":
                    steps.insert(0, atif_terminal_step("first-blocker", 'text("unproved");', ""))
                trial = write_atif_trial(self.parent, steps, name=defect, agent_name=CODEX_AGENT,
                                         agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                if defect in ("harbor-version", "atif-version"):
                    path = trial / ("result.json" if defect == "harbor-version" else "agent/trajectory.json")
                    doc = json.loads(path.read_bytes())
                    doc["agent_info" if defect == "harbor-version" else "agent"]["version"] = "synthetic-other"
                    write_json(path, doc)
                call_id = {"link": "unlinked", "earlier": "first-blocker"}.get(defect, defect)
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                self.assert_no_publication(converted, f"call {call_id}: {reason}")
                self.assertNotIn(PARALLEL_REASON, converted.stderr)


    def test_running_outer_receipt_rejects_decoys_and_accepts_completed_output(self):
        call_id = "shell"
        receipt = RUNNING_OUTER_RECEIPT
        items = [dict(type="input_text", text=receipt)]
        for label, content in (
            ("prefix", " " + receipt),
            ("case", receipt.replace("Script", "script")),
            ("space", receipt.replace("Wall time", "Wall  time")),
            ("crlf", receipt.replace("\n", "\r\n")),
            ("missing-lf", receipt.removesuffix("\n")),
            ("extra-lf", receipt + "\n"),
            ("payload", receipt + "output text"),
            ("empty-item", repr([*items, dict(type="input_text", text="")])),
            ("sign", receipt.replace("ID 8", "ID +8")),
            ("zero", receipt.replace("ID 8", "ID 0")),
            ("leading-zero", receipt.replace("ID 8", "ID 08")),
            ("wide-cell", receipt.replace("ID 8", "ID 802")),
            ("exponent", receipt.replace("47.6", "47e6")),
            ("low-wall", receipt.replace("47.6", "07.6")),
            ("extra-decimal", receipt.replace("47.6", "47.61")),
            ("unicode", receipt.replace("ID 8", "ID ８")),
            ("escaped-lf", receipt.replace("\n", r"\n")),
            ("quoted", json.dumps(receipt)),
            ("actual-list", items),
            ("actual-object", dict(content=receipt)),
            ("running-list-display", repr(items)),
            ("failed", receipt.replace("running with cell ID 8", "failed")),
        ):
            with self.subTest(label=label):
                step = atif_running_outer_step(call_id, LOCAL_SHELL, content)
                trial = write_atif_trial(self.parent, [step], name=label, agent_name=CODEX_AGENT)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                           f"call {call_id}: {INVALID_WRAPPER_RECEIPT}")

        for label, script in (("plain", LOCAL_SHELL), ("local", LOCAL_SHELL + LOCAL_POLL)):
            with self.subTest(label=label):
                trial = write_atif_trial(self.parent, [atif_terminal_step(call_id, script, receipt)],
                                         name=f"completed-{label}", agent_name=CODEX_AGENT,
                                         agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                self.output = self.parent / f"export-{label}"
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                self.assertEqual(converted.returncode, 0, converted.stderr)
                record = json.loads((self.output / trial.name / "bridge" / "tool-calls.jsonl").read_bytes())
                self.assertEqual((record["tool_call_id"], record["status"], record["wrapper"]["script"]),
                                 (call_id, "completed", LOCAL_SHELL))
                self.assertNotIn("harbor_output", record)

    def test_running_outer_receipt_keeps_existing_blockers(self):
        call_id = "shell"
        local_script = LOCAL_SHELL + LOCAL_POLL
        unsupported = "unsupported tool request or outcome"
        for label, script, reason, change in (
            ("request-fields", LOCAL_SHELL, INVALID_WRAPPER_RECEIPT, lambda s, c, r, d: c.update(note="sample")),
            ("arg-fields", LOCAL_SHELL, unsupported, lambda s, c, r, d: c["arguments"].update(other="sample")),
            ("observation-fields", LOCAL_SHELL, INVALID_WRAPPER_RECEIPT,
             lambda s, c, r, d: s["observation"].update(note="sample")),
            ("result-fields", LOCAL_SHELL, INVALID_WRAPPER_RECEIPT, lambda s, c, r, d: r.update(note="sample")),
            ("local-repeat", local_script, "missing or contradictory local observer details",
             lambda s, c, r, d: d.update(raw_arguments=LOCAL_SHELL)),
            ("plain-repeat", LOCAL_SHELL, INVALID_WRAPPER_RECEIPT,
             lambda s, c, r, d: d.update(raw_arguments=local_script)),
            ("plain-status", LOCAL_SHELL, INVALID_WRAPPER_RECEIPT, lambda s, c, r, d: d.update(status="failed")),
            ("plain-option", LOCAL_SHELL.replace('"workdir":', 'other:false,"workdir":'),
             "unknown or duplicate wrapper option", lambda s, c, r, d: None),
            ("local-limit", LOCAL_SHELL + LOCAL_POLL.replace(str(TERMINAL_YIELD_MS), str(1 << 53)),
             INVALID_WRAPPER_RECEIPT, lambda s, c, r, d: None),
            ("terminal", TERMINAL_SOURCE, INVALID_WRAPPER_RECEIPT, lambda s, c, r, d: None),
            ("outer-wait", LOCAL_SHELL, unsupported,
             lambda s, c, r, d: c.update(function_name="wait", arguments={"cell_id": PAIR_SESSION})),
        ):
            with self.subTest(label=label):
                step = atif_running_outer_step(call_id, script)
                change(step, step["tool_calls"][0], step["observation"]["results"][0],
                       step["extra"]["tool_call_details"][call_id])
                trial = write_atif_trial(self.parent, [step], name=label, agent_name=CODEX_AGENT,
                                         agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                           f"call {call_id}: {reason}")

        plan = atif_plan_before_shell_step("plan-shell", "output")
        plan["observation"]["results"][0]["content"] = RUNNING_OUTER_RECEIPT
        earlier = atif_terminal_step("earlier", 'text("sample");', "")
        wrong_link = atif_running_outer_step(call_id, LOCAL_SHELL)
        wrong_link["observation"]["results"][0]["source_call_id"] = "other"
        for label, steps, reason in (
            ("plan", [plan], f"call plan-shell: {INVALID_WRAPPER_RECEIPT}"),
            ("wrong-link", [wrong_link], "call other: observation has no request"),
            ("earlier-call", [earlier, atif_running_outer_step(call_id, local_script)],
             f"call earlier: {unsupported}"),
        ):
            with self.subTest(label=label):
                trial = write_atif_trial(self.parent, steps, name=label, agent_name=CODEX_AGENT,
                                         agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                self.assert_no_publication(converted, reason)
                self.assertNotIn(RUNNING_OUTER_REASON, converted.stderr)

    def test_running_outer_receipt_preserves_local_observer_version_error(self):
        call_id = "local-shell"
        for mode in ("--harbor-trial", "--harbor-run"):
            with self.subTest(mode=mode):
                root = self.parent / mode
                step = atif_running_outer_step(call_id, LOCAL_SHELL + LOCAL_POLL)
                trial = write_atif_trial(root, [step], agent_name=CODEX_AGENT,
                                         agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                trajectory = trial / "agent/trajectory.json"
                document = json.loads(trajectory.read_bytes())
                document["agent"]["version"] = "synthetic-other"
                write_json(trajectory, document)
                write_atif_run_result(root, trial)
                source = trial if mode == "--harbor-trial" else root
                converted = self.invoke(mode, source, "--drop-response-check")
                self.assert_no_publication(converted, f"call {call_id}: unsupported local observer agent version")
                self.assertNotIn(RUNNING_OUTER_REASON, converted.stderr)

    def test_local_observer_preserves_one_shell_and_schedule(self):
        call_id = "local-shell"
        for mode in ("--harbor-trial", "--harbor-run"):
            with self.subTest(mode=mode):
                root = self.parent / mode
                self.output = root.with_name(root.name + "-export")
                local = atif_terminal_step(call_id, LOCAL_SHELL + LOCAL_POLL, "")
                following = atif_terminal_step("next", TERMINAL_SOURCE, json.dumps(TERMINAL_DISPLAY))
                following.update(timestamp=LATER, step_id=FIRST_STEP_ID + 1)
                trial = write_atif_trial(root, [local, following], agent_name=CODEX_AGENT,
                                         agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                write_atif_run_result(root, trial)
                source = trial if mode == "--harbor-trial" else root
                self.assert_no_publication(self.invoke(mode, source), call_id, "--drop-response-check")
                converted = self.invoke(mode, source, "--drop-response-check")
                self.assertEqual(converted.returncode, 0, converted.stderr)
                bridge = self.output / trial.name / "bridge"
                first, second = map(json.loads, (bridge / "tool-calls.jsonl").read_bytes().splitlines())
                self.assertEqual(first, dict(operation_class="foreground_wrapper", status="completed",
                                             tool_call_id=call_id, sequence=FIRST_STEP_ID, run_id=RUN,
                                             task_id=trial.name, sandbox_id=THREAD, step_target_at=START,
                                             wrapper=dict(script=LOCAL_SHELL, login=False, workdir=WORKDIR)))
                self.assertEqual((second["tool_call_id"], second["step_target_at"]), ("next", LATER))
                self.assertEqual(json.loads((bridge / "runtime.json").read_bytes())["harness_completed_at"], END)

    def test_local_observer_rejects_inexact_source_and_evidence(self):
        call_id = "local-shell"
        script = LOCAL_SHELL + LOCAL_POLL
        for label, changed in (
            ("binding", script.replace("session_id:r.session_id", "session_id:other.session_id")),
            ("input", script.replace('chars:""', 'chars:"sample"')),
            ("termination", script.replace('chars:""', 'chars:"",terminate:true')),
            ("consumer", script.replace(")).output);", ")).session_id);")),
            ("later-operation", script + LOCAL_SHELL),
            ("layout", script.removesuffix("\n")),
            ("empty-command", script.replace(json.dumps(SCRIPT), '""')),
            ("workdir", script.replace(json.dumps(WORKDIR), json.dumps(WORKDIR + "/"))),
            ("unsafe-limit", LOCAL_SHELL + LOCAL_POLL.replace(str(TERMINAL_YIELD_MS), str(1 << 53))),
        ):
            with self.subTest(label=label):
                trial = write_atif_trial(self.parent, [atif_terminal_step(call_id, changed, OUTPUT)], name=label,
                                         agent_name=CODEX_AGENT, agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"), call_id)

        for label, change, reason in (
            ("two-items", lambda s, r, d: r.update(content=atif_terminal_step(call_id, script, OUTPUT, "")[
                "observation"]["results"][0]["content"]), "expected one display item"),
            ("running", lambda s, r, d: r.update(content=r["content"].replace("completed", "running")),
             "completion envelope"),
            ("failed", lambda s, r, d: r.update(content=r["content"].replace("completed", "failed")),
             "completion envelope"),
            ("hook", lambda s, r, d: s["extra"].update(hooks=[]), "local observer details"),
            ("repeat", lambda s, r, d: d.update(raw_arguments=LOCAL_SHELL), "local observer details"),
            ("cached", lambda s, r, d: s["metrics"].pop("cached_tokens"), "local observer step metadata"),
            ("link", lambda s, r, d: r.update(source_call_id="unknown"), "observation has no request"),
        ):
            with self.subTest(label=label):
                step = atif_terminal_step(call_id, script, OUTPUT)
                change(step, step["observation"]["results"][0], step["extra"]["tool_call_details"][call_id])
                trial = write_atif_trial(self.parent, [step], name=label, agent_name=CODEX_AGENT,
                                         agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"), reason)

        for label, field in (("atif", "agent"), ("harbor", "agent_info")):
            with self.subTest(label=label):
                trial = write_atif_trial(self.parent, [atif_terminal_step(call_id, script, OUTPUT)], name=label,
                                         agent_name=CODEX_AGENT, agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                path = trial / ("agent/trajectory.json" if label == "atif" else "result.json")
                document = json.loads(path.read_bytes())
                document[field]["version"] = "synthetic-other"
                write_json(path, document)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                           call_id, "local observer agent version")

    def test_local_observer_keeps_ownership_and_atomic_run_checks(self):
        local = atif_terminal_step("local", LOCAL_SHELL + LOCAL_POLL, OUTPUT)
        producer, poll = atif_foreground_pair()
        opaque = atif_terminal_step("opaque", 'text(await tools.write_stdin({session_id:selected,chars:""}));', "")
        outer = atif_terminal_step("outer", "unused", "")
        outer["tool_calls"][0].update(function_name="wait", arguments=dict(cell_id=PAIR_SESSION))
        other_running = atif_terminal_step("other-running", LOCAL_SHELL + LOCAL_POLL, "")
        result = other_running["observation"]["results"][0]
        result["content"] = result["content"].replace("Script completed", f"Script running with cell ID {PAIR_SESSION}")
        hooked = atif_terminal_step("hooked", LOCAL_SHELL, OUTPUT)
        hooked["extra"].update(hooks=[])
        pidfile = f"{WORKDIR}/sample.pid"
        writer = LOCAL_SHELL.replace(json.dumps(SCRIPT), json.dumps(f'echo "$$" > {pidfile}; sleep {SLEEP_DURATION}'))
        probe = TERMINAL_SOURCE.replace(json.dumps(SCRIPT), json.dumps(f'kill -0 "$(cat {pidfile})"'))
        local_writer = atif_terminal_step("writer", writer + LOCAL_POLL, "")
        later_probe = atif_terminal_step("probe", probe, json.dumps(TERMINAL_DISPLAY))
        for label, steps, reasons in (
            ("other-pair", [local, producer, poll], ()),
            ("other-local", [local, dict(atif_terminal_step("next", LOCAL_SHELL + LOCAL_POLL, ""),
                                         timestamp=LATER)], ()),
            ("earlier-closed", [producer, poll, dict(local, timestamp=LATER)], ()),
            ("earlier-open", [producer, local, poll], ("call pair-producer", "unresolved shell lifetime")),
            ("unbound-literal", [local, poll], ("call local: UNPROVEN_WAIT", "call pair-observer")),
            ("unbound-opaque", [local, opaque], ("call local: UNPROVEN_WAIT", "call opaque")),
            ("unbound-outer", [local, outer], ("call local: UNPROVEN_WAIT", "call outer")),
            ("other-outer", [local, other_running, outer], ("call other-running: invalid wrapper completion envelope",)),
            ("later-hook", [local, hooked], ("call hooked", "plain foreground details")),
            ("pid-file", [local_writer, later_probe], ("call writer: UNPROVEN_WAIT", "call probe")),
        ):
            with self.subTest(label=label):
                root = self.parent / label
                self.output = root.with_name(root.name + "-export")
                valid = write_atif_trial(root, [atif_terminal_step("valid", LOCAL_SHELL, "")], name="a-valid",
                                         agent_name=CODEX_AGENT, agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                trial = write_atif_trial(root, steps, name="z-local", agent_name=CODEX_AGENT,
                                         agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                write_atif_run_result(root, valid, trial)
                converted = self.invoke("--harbor-run", root, "--drop-response-check")
                if reasons:
                    self.assert_no_publication(converted, *reasons)
                else:
                    self.assertEqual(converted.returncode, 0, converted.stderr)

    def test_local_observer_invalid_evidence_preserves_first_blocker(self):
        bash_id, local_id = "earlier-bash", "local"
        bash = atif_bash(bash_id)
        bash["extra"] = {"synthetic_note": "sample"}
        earlier = atif_step([bash], [atif_bash_result(bash_id)], timestamp=START)
        blocker = atif_terminal_step("first-blocker", 'text("unproved");', "")
        for mode in ("--harbor-trial", "--harbor-run"):
            for invalid in ("version", "receipt", "repeat"):
                for with_blocker in (False, True):
                    with self.subTest(mode=mode, invalid=invalid, with_blocker=with_blocker):
                        root = self.parent / f"{mode}-{invalid}-{with_blocker}"
                        self.output = root.with_name(root.name + "-export")
                        local = atif_terminal_step(local_id, LOCAL_SHELL + LOCAL_POLL, OUTPUT)
                        version = FOREGROUND_PAIR_AGENT_VERSION
                        if invalid == "version":
                            version = "synthetic-other"
                            reason = "unsupported local observer agent version"
                        elif invalid == "receipt":
                            result = local["observation"]["results"][0]
                            result["content"] = result["content"].replace("Script completed", "Script failed")
                            reason = "invalid wrapper completion envelope"
                        else:
                            local["extra"]["tool_call_details"][local_id]["raw_arguments"] = LOCAL_SHELL
                            reason = "missing or contradictory local observer details"
                        local.update(timestamp=LATER, step_id=FIRST_STEP_ID + 1)
                        steps = [earlier, blocker, local] if with_blocker else [local]
                        trial = write_atif_trial(root, steps, agent_name=CODEX_AGENT, agent_version=version)
                        write_atif_run_result(root, trial)
                        converted = self.invoke(mode, trial if mode == "--harbor-trial" else root,
                                                "--drop-response-check")
                        if with_blocker:
                            self.assert_no_publication(converted, "call first-blocker: unsupported tool request")
                            self.assertNotIn(f"call {bash_id}:", converted.stderr)
                        else:
                            self.assert_no_publication(converted, f"call {local_id}: {reason}")

    def test_local_observer_checks_reverse_pid_relation_in_source_order(self):
        path = f"{WORKDIR}/sample.pid"
        writer = TERMINAL_SOURCE.replace(
            json.dumps(SCRIPT), json.dumps(f'echo "$$" > {path}; exec sleep {SLEEP_DURATION}'))
        probe = LOCAL_SHELL.replace(json.dumps(SCRIPT), json.dumps(f'kill -0 "$(cat {path})"'))
        terminal = atif_terminal_step("terminal-writer", writer, json.dumps(TERMINAL_DISPLAY))
        local = dict(atif_terminal_step("local-probe", probe + LOCAL_POLL, ""),
                     timestamp=LATER, step_id=FIRST_STEP_ID + 1)
        blocker = atif_terminal_step("first-blocker", 'text("unproved");', "")
        for mode in ("--harbor-trial", "--harbor-run"):
            for with_blocker in (False, True):
                with self.subTest(mode=mode, with_blocker=with_blocker):
                    root = self.parent / f"{mode}-{with_blocker}"
                    self.output = root.with_name(root.name + "-export")
                    steps = [terminal, blocker, local] if with_blocker else [terminal, local]
                    trial = write_atif_trial(root, steps, agent_name=CODEX_AGENT,
                                             agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                    write_atif_run_result(root, trial)
                    converted = self.invoke(mode, trial if mode == "--harbor-trial" else root,
                                            "--drop-response-check")
                    if with_blocker:
                        self.assert_no_publication(converted, "call first-blocker: unsupported tool request")
                        self.assertNotIn("UNPROVEN_WAIT", converted.stderr)
                    else:
                        self.assert_no_publication(converted, "call terminal-writer: UNPROVEN_WAIT",
                                                   "unresolved PID file use at call local-probe")

    def test_foreground_pair_binds_both_calls_without_a_poll_row(self):
        producer, observer = atif_foreground_pair()
        later = atif_terminal_step("next", TERMINAL_SOURCE.replace(SCRIPT, f"printf '{PAIR_SESSION}'"),
                                   json.dumps(TERMINAL_DISPLAY))
        later.update(timestamp=LATER, step_id=observer["step_id"] + 1)
        trial = write_atif_trial(self.parent, [producer, observer, later], agent_name=CODEX_AGENT,
                                 agent_version=FOREGROUND_PAIR_AGENT_VERSION)
        self.assert_no_publication(self.invoke("--harbor-trial", trial), PAIR_PRODUCER, "--drop-response-check")
        converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
        self.assertEqual(converted.returncode, 0, converted.stderr)
        bridge = self.output / trial.name / "bridge"
        pair, following = map(json.loads, (bridge / "tool-calls.jsonl").read_bytes().splitlines())
        self.assertEqual(pair["operation_class"], "foreground_wrapper")
        self.assertEqual(pair["tool_call_id"], PAIR_PRODUCER)
        self.assertEqual(pair["step_target_at"], START)
        self.assertEqual(pair["wrapper"], dict(script=TERMINAL_SOURCE, login=False, workdir=WORKDIR))
        self.assertEqual(pair["covered_observer"], dict(tool_call_id=PAIR_OBSERVER, step_target_at=PAIR_POLL_AT))
        self.assertNotIn("exit_code", pair)
        self.assertEqual(following["tool_call_id"], "next")
        self.assertEqual(following["step_target_at"], LATER)
        self.assertEqual(json.loads((bridge / "runtime.json").read_bytes())["harness_completed_at"], END)

    def test_foreground_pair_does_not_admit_standalone_tty_form(self):
        producer, observer = atif_foreground_pair(producer_source=TERMINAL_TTY_FALSE_SOURCE)
        trial = write_atif_trial(self.parent, [producer, observer], agent_name=CODEX_AGENT,
                                 agent_version=FOREGROUND_PAIR_AGENT_VERSION)
        self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                   f"call {PAIR_PRODUCER}:", "invalid terminal wrapper result")

    def test_foreground_pair_preserves_later_integrated_routes(self):
        producer, observer = atif_foreground_pair()
        plan = atif_plan_step("plan", EXPLAINED_PLAN_INPUT)
        image = atif_image_step("image", image_source(IMAGE_PATH))
        shell = atif_terminal_step("tty-shell", TERMINAL_TTY_FALSE_SOURCE, json.dumps(TERMINAL_DISPLAY))
        patch = "*** Begin Patch\n*** Update File: /app/sample\n@@\n-old\n+new\n*** End Patch"
        updates = [atif_alternate_update_step(name, wrapper.format(json.dumps(patch)))
                   for name, wrapper in UPDATE_WRAPPERS.items()]
        final = atif_final_shell_plan_step()
        tail = [plan, image, shell, *updates, final]
        for step_id, step in enumerate(tail, start=observer["step_id"] + 1):
            step.update(timestamp=LATER, step_id=step_id)
        trial = write_atif_trial(self.parent, [producer, observer, *tail], agent_name=CODEX_AGENT,
                                 agent_version=FOREGROUND_PAIR_AGENT_VERSION)
        converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
        self.assertEqual(converted.returncode, 0, converted.stderr)
        log = self.output / trial.name / "bridge" / "tool-calls.jsonl"
        rows = [json.loads(line) for line in log.read_bytes().splitlines()]
        self.assertEqual([(row["tool_call_id"], row["operation_class"], row["step_target_at"]) for row in rows], [
            (PAIR_PRODUCER, "foreground_wrapper", START),
            ("image", "read", LATER),
            ("tty-shell", "wrapper", LATER),
            *((name, "update", LATER) for name in UPDATE_WRAPPERS),
            (FINAL_SHELL_CALL, "wrapper", LATER),
        ])
        self.assertEqual(rows[0]["covered_observer"], dict(tool_call_id=PAIR_OBSERVER, step_target_at=PAIR_POLL_AT))

    def test_foreground_pair_rejects_unproved_observer_atomically(self):
        cases = (
            ("wrong-id", dict(observer_session=PAIR_SESSION + 1), None, PAIR_OBSERVER, "different shell session"),
            ("consumer", dict(observer_suffix='await tools.exec_command({cmd:r.output});'), None,
             PAIR_OBSERVER, "unsupported foreground observer"),
            ("extra-detail", {}, lambda p, o: o["extra"]["tool_call_details"][PAIR_OBSERVER].update(pty=True),
             PAIR_OBSERVER, "contradictory foreground observer details"),
            ("absent-exit", {}, lambda p, o: o.update(observation={"results": []}),
             PAIR_PRODUCER, f"missing result at call {PAIR_OBSERVER}"),
            ("reversed-targets", {}, lambda p, o: p.update(timestamp=LATER),
             PAIR_OBSERVER, "out of source order"),
            ("background-input", dict(chars="input"), None, PAIR_PRODUCER,
             f"background input dependency at call {PAIR_OBSERVER}"),
        )
        for name, options, mutate, blocker, reason in cases:
            with self.subTest(name=name):
                producer, observer = atif_foreground_pair(**options)
                if mutate:
                    mutate(producer, observer)
                trial = write_atif_trial(self.parent, [producer, observer], name=name, agent_name=CODEX_AGENT,
                                         agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                           f"call {blocker}:", reason)

    def test_foreground_pair_reserves_session_lineage(self):
        producer, observer = atif_foreground_pair()
        reused_producer, reused_observer = atif_foreground_pair(producer_id="reused-start", observer_id="reused-poll")
        reused_producer.update(timestamp=LATER, step_id=observer["step_id"] + 1)
        reused_observer.update(timestamp=LATER, step_id=reused_producer["step_id"] + 1)
        for name, tail, reason in (
            ("reused", [reused_producer, reused_observer], "ambiguous shell session producers"),
            ("later-poll", [reused_observer], "unresolved shell session use at call reused-poll"),
        ):
            with self.subTest(name=name):
                trial = write_atif_trial(self.parent, [producer, observer, *tail], name=name, agent_name=CODEX_AGENT,
                                         agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                           f"call {PAIR_PRODUCER}:", reason)

    def test_foreground_pair_reports_first_blocker_and_later_witness(self):
        producer, observer = atif_foreground_pair(chars="input")
        interposed = atif_wrapper_step("interposed", PLAN_INPUT, "{}")
        earlier = atif_wrapper_step("first-blocker", 'text("unproved");', "")
        outer_wait = atif_wrapper_step("outer-wait", WRAPPER_NO_WAIT, "")
        outer_wait["tool_calls"][0].update(function_name="wait", arguments=dict(cell_id=PAIR_SESSION))
        for name, steps, blocker, reason in (
            ("interposed", [producer, interposed, observer], PAIR_PRODUCER,
             f"background input dependency at call {PAIR_OBSERVER}"),
            ("earlier", [earlier, producer, interposed, observer], "first-blocker", "unsupported tool request"),
            ("outer-wait", [producer, outer_wait], PAIR_PRODUCER, "no adjacent empty terminal observer"),
        ):
            with self.subTest(name=name):
                trial = write_atif_trial(self.parent, steps, name=name, agent_name=CODEX_AGENT,
                                         agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                self.assert_no_publication(converted, f"call {blocker}:", reason)
                if blocker == "first-blocker":
                    self.assertNotIn(f"call {PAIR_PRODUCER}", converted.stderr)

    def test_foreground_pair_rejects_unproved_later_hooks_in_source_order(self):
        producer, observer = atif_foreground_pair()
        message = dict(source="agent", step_id=observer["step_id"] + 1, message="Done.", timestamp=LATER)
        plan = atif_plan_step("later-plan")
        plan["timestamp"] = LATER
        retained = atif_terminal_step("later-shell", WRAPPER_NO_WAIT_DEFAULT, "")
        retained.update(timestamp=LATER, step_id=observer["step_id"] + 1)
        earlier = atif_wrapper_step("first-blocker", 'text("unproved");', "")
        earlier["timestamp"] = LATER
        _, later_poll = atif_foreground_pair(observer_id="later-poll")
        hook = {"hooks": [{"command": ":"}]}
        for label, steps, blocker, reason in (
            ("call-free", [dict(message, extra=hook)], f"step {message['step_id']}", "unproved metadata"),
            ("omitted", [dict(plan, extra=dict(plan["extra"], **hook))], "call later-plan", "unproved metadata"),
            ("omitted-request", [dict(plan, tool_calls=[dict(plan["tool_calls"][0], extra=hook)])],
             "call later-plan", "unproved metadata"),
            ("retained", [dict(retained, extra=dict(retained["extra"], **hook))], "call later-shell", "unproved metadata"),
            ("earlier", [earlier, dict(message, extra=hook)], "call first-blocker", "unsupported tool request"),
            ("earlier-than-poll-lookahead", [earlier, dict(later_poll, extra=dict(later_poll["extra"], **hook))],
             "call first-blocker", "unsupported tool request"),
        ):
            with self.subTest(label=label):
                self.output = self.parent / f"export-{label}"
                trial = write_atif_trial(self.parent, [producer, observer, *steps], name=label,
                                         agent_name=CODEX_AGENT, agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                self.assert_no_publication(converted, blocker, reason)
                if blocker == "call first-blocker":
                    self.assertNotIn("unproved metadata", converted.stderr)
        for label, steps in (
            ("proved-tail", [producer, observer, message, plan, retained]),
            ("legacy", [dict(plan, extra=dict(plan["extra"], **hook)), dict(message, extra=hook)]),
        ):
            with self.subTest(label=label):
                self.output = self.parent / f"export-{label}"
                trial = write_atif_trial(self.parent, steps, name=label, agent_name=CODEX_AGENT,
                                         agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                self.assertEqual(converted.returncode, 0, converted.stderr)

    def test_foreground_pair_checks_later_details_in_request_order(self):
        producer, observer = atif_foreground_pair()
        first_id, second_id = "first-request", "second-request"
        for label, script, detail_layout, reason in (
            ("blocked-first", 'text("unproved");', "linked",
             f"call {first_id}: unsupported tool request or outcome"),
            ("hooked-second", WRAPPER_NO_WAIT_DEFAULT, "linked",
             f"call {second_id}: unproved metadata after foreground observer"),
            ("shared", WRAPPER_NO_WAIT_DEFAULT, "shared",
             f"call {first_id}: unproved metadata after foreground observer"),
            ("unlinked", WRAPPER_NO_WAIT_DEFAULT, "unlinked",
             f"call {first_id}: unproved metadata after foreground observer"),
        ):
            with self.subTest(label=label):
                if script == WRAPPER_NO_WAIT_DEFAULT:
                    first = atif_plan_step(first_id)
                else:
                    first = atif_wrapper_step(first_id, script, "")
                second = atif_plan_step(second_id)
                first["timestamp"] = LATER
                first["tool_calls"].extend(second["tool_calls"])
                first["observation"]["results"] = second["observation"]["results"] + first["observation"]["results"]
                details = first["extra"]["tool_call_details"]
                details.update(second["extra"]["tool_call_details"])
                if detail_layout == "shared":
                    first["extra"]["tool_call_details"] = details[first_id]
                elif detail_layout == "unlinked":
                    details["unlinked-request"] = details.pop(second_id)
                else:
                    details[second_id]["hooks"] = [{"command": ":"}]
                self.output = self.parent / f"export-{label}"
                trial = write_atif_trial(self.parent, [producer, observer, first], name=label,
                                         agent_name=CODEX_AGENT, agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"), reason)

    def test_foreground_pair_checks_chronology_of_retained_targets(self):
        producer, observer = atif_foreground_pair()
        untimed = atif_step([atif_bash("untimed")], [atif_bash_result("untimed")])
        earlier = atif_wrapper_step("first-blocker", 'text("unproved");', "")
        earlier["timestamp"] = LATER
        for name, target, preceding, blocker, reason in (
            ("reversed", START, [], "call next", "precedes the covered observer"),
            ("reversed-after-untimed", START, [untimed], "call next", "precedes the covered observer"),
            ("earlier", START, [earlier], "call first-blocker", "unsupported tool request"),
            ("equal", PAIR_POLL_AT, [], None, None),
            ("later", LATER, [], None, None),
        ):
            with self.subTest(name=name):
                following = atif_terminal_step("next", TERMINAL_SOURCE, json.dumps(TERMINAL_DISPLAY))
                following.update(timestamp=target, step_id=observer["step_id"] + 1)
                self.output = self.parent / f"export-{name}"
                trial = write_atif_trial(self.parent, [producer, observer, *preceding, following], name=name,
                                         agent_name=CODEX_AGENT, agent_version=FOREGROUND_PAIR_AGENT_VERSION)
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                if blocker is not None:
                    self.assert_no_publication(converted, blocker, reason)
                    if preceding == [earlier]:
                        self.assertNotIn("precedes the covered observer", converted.stderr)
                else:
                    self.assertEqual(converted.returncode, 0, converted.stderr)
                    bridge = self.output / trial.name / "bridge"
                    pair, next_record = map(json.loads, (bridge / "tool-calls.jsonl").read_bytes().splitlines())
                    self.assertEqual(pair["covered_observer"]["step_target_at"], PAIR_POLL_AT)
                    self.assertEqual(next_record["step_target_at"], target)

    def test_foreground_pair_requires_matching_pinned_source_versions(self):
        producer, observer = atif_foreground_pair()
        unsupported_version = "0.144.2"
        terminal = atif_terminal_step("ordinary", TERMINAL_SOURCE, json.dumps(TERMINAL_DISPLAY))
        earlier = atif_wrapper_step("first-blocker", 'text("unproved");', "")
        for name, atif_version, harbor_version, steps, blocker, reason in (
            ("missing-atif", None, FOREGROUND_PAIR_AGENT_VERSION, [producer, observer], PAIR_PRODUCER, "agent version"),
            ("missing-harbor", FOREGROUND_PAIR_AGENT_VERSION, None, [producer, observer], PAIR_PRODUCER, "agent version"),
            ("mismatch", unsupported_version, FOREGROUND_PAIR_AGENT_VERSION, [producer, observer], PAIR_PRODUCER,
             "agent version"),
            ("unapproved", unsupported_version, unsupported_version, [producer, observer], PAIR_PRODUCER, "agent version"),
            ("earlier", unsupported_version, unsupported_version, [earlier, producer, observer], "first-blocker",
             "unsupported tool request"),
            ("matched", FOREGROUND_PAIR_AGENT_VERSION, FOREGROUND_PAIR_AGENT_VERSION, [producer, observer], None, None),
            ("legacy", None, None, [terminal], None, None),
        ):
            with self.subTest(name=name):
                self.output = self.parent / f"export-{name}"
                trial = write_atif_trial(self.parent, steps, name=name,
                                         agent_name=CODEX_AGENT, agent_version=harbor_version)
                path = trial / "agent" / "trajectory.json"
                trajectory = json.loads(path.read_bytes())
                if atif_version is None:
                    trajectory.pop("agent", None)
                else:
                    trajectory["agent"] = dict(name=CODEX_AGENT, version=atif_version)
                write_json(path, trajectory)
                converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
                if blocker is None:
                    self.assertEqual(converted.returncode, 0, converted.stderr)
                else:
                    self.assert_no_publication(converted, f"call {blocker}:", reason)
                    if blocker == "first-blocker":
                        self.assertNotIn("agent version", converted.stderr)

    def test_terminal_wrapper_rejects_evidence_before_comparison(self):
        terminal = json.dumps(TERMINAL_DISPLAY)
        negative_underflow = terminal.replace("0.125", "-1e-999")
        bad_step = "invalid terminal wrapper step metadata"
        bad_details = "terminal wrapper details"
        for name, display, mutate, reason in (
            ("step-hook", terminal, lambda s: s.update(hook={"command": ":"}), bad_step),
            ("structured-message", terminal, lambda s: s.update(message=[{"type": "tool_use"}]), bad_step),
            ("metrics-hook", terminal, lambda s: s["metrics"]["extra"].update(hook={"command": ":"}), bad_step),
            ("missing-prompt-count", terminal, lambda s: s["metrics"].pop("prompt_tokens"), bad_step),
            ("null-cached-count", terminal, lambda s: s["metrics"].update(cached_tokens=None), bad_step),
            ("bool-count", terminal, lambda s: s["metrics"].update(completion_tokens=True), bad_step),
            ("invalid-extra-count", terminal,
             lambda s: s["metrics"]["extra"].update(total_tokens=-READ_TOKEN_COUNT), bad_step),
            ("missing-source", terminal, lambda s: s.pop("source"), bad_step),
            ("wrong-source", terminal, lambda s: s.update(source="user"), bad_step),
            ("null-timestamp", terminal, lambda s: s.update(timestamp=None), bad_step),
            ("step-id-bool", terminal, lambda s: s.update(step_id=True), bad_step),
            ("llm-count-bool", terminal, lambda s: s.update(llm_call_count=True), bad_step),
            ("model-name-blank", terminal, lambda s: s.update(model_name=" "), bad_step),
            ("missing-api", terminal, lambda s: s["extra"].pop("api_call_id"), bad_details),
            ("missing-turn", terminal, lambda s: s["extra"].pop("codex_turn_id"), bad_details),
            ("empty-api", terminal, lambda s: s["extra"].update(api_call_id=""), bad_details),
            ("blank-turn", terminal, lambda s: s["extra"].update(codex_turn_id=" \t"), bad_details),
            ("non-string-api", terminal, lambda s: s["extra"].update(api_call_id=FIRST_STEP_ID), bad_details),
            ("non-string-turn", terminal, lambda s: s["extra"].update(codex_turn_id=True), bad_details),
            ("negative-underflow", negative_underflow, None, "invalid terminal wrapper result"),
        ):
            step = atif_terminal_step(name, TERMINAL_SOURCE, display)
            if mutate:
                mutate(step)
            trial = write_atif_trial(self.parent, [step], name=name, agent_name=CODEX_AGENT)
            for options in ((), ("--drop-response-check",)):
                with self.subTest(name=name, options=options):
                    self.output = self.parent / (f"unchecked-{name}" if options else f"checked-{name}")
                    converted = self.invoke("--harbor-trial", trial, *options)
                    self.assert_no_publication(converted, f"call {name}", reason)
                    self.assertNotIn("wrapper response comparison evidence", converted.stderr)

    def test_terminal_wrapper_rejects_unproved_source(self):
        terminal = json.dumps(TERMINAL_DISPLAY)
        for name, script in (
            ("wait", TERMINAL_SOURCE + "if " + WRAPPER_WAIT.partition("\nif ")[2]),
            ("second-operation", TERMINAL_SOURCE + 'await tools.exec_command({cmd:":"});'),
            ("projection", TERMINAL_SOURCE.replace("stringify(r)", "stringify(r.output)")),
            ("computed", TERMINAL_SOURCE.replace('cmd:"', 'cmd:"" + "')),
            ("escaped-key", TERMINAL_SOURCE.replace("workdir:", r'"w\u006frkdir":')),
            ("unknown-key", TERMINAL_SOURCE.replace("yield_time_ms:", "timeout_ms:")),
            ("duplicate-key", TERMINAL_SOURCE.replace("workdir:", f'workdir:"{WORKDIR}",workdir:')),
            ("extra-key", TERMINAL_SOURCE.replace("max_output_tokens:", "login:false,max_output_tokens:")),
            ("bad-separator", TERMINAL_SOURCE.replace("});\n", "});\r\n")),
            ("relative-workdir", TERMINAL_SOURCE.replace(WORKDIR, "app")),
            ("parent-workdir", TERMINAL_SOURCE.replace(WORKDIR, WORKDIR + "/../tmp")),
            ("slash-workdir", TERMINAL_SOURCE.replace(WORKDIR, WORKDIR + "/")),
            ("nul-command", TERMINAL_SOURCE.replace('cmd:"', r'cmd:"\u0000')),
            ("literal-nul", TERMINAL_SOURCE.replace('cmd:"', 'cmd:"\0')),
        ):
            with self.subTest(name=name):
                trial = write_atif_trial(self.parent, [atif_terminal_step(name, script, terminal)],
                                         name=name, agent_name=CODEX_AGENT)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                           f"call {name}")

    def test_terminal_wrapper_rejects_conflicting_evidence_atomically(self):
        terminal = json.dumps(TERMINAL_DISPLAY)
        root = self.parent / "harbor-job"
        valid = write_atif_trial(root, [atif_terminal_step("valid", TERMINAL_SOURCE, terminal)],
                                 name="a-valid", agent_name=CODEX_AGENT)
        call_id = "terminal"
        for name, mutate, reason in (
            ("raw", lambda s, c, d, r: d.update(raw_arguments=WRAPPER_NO_WAIT), "terminal wrapper details"),
            ("status", lambda s, c, d, r: d.update(status="failed"), "terminal wrapper details"),
            ("details-extra", lambda s, c, d, r: d.update(session_id=None), "terminal wrapper details"),
            ("missing-raw", lambda s, c, d, r: d.pop("raw_arguments"), "terminal wrapper details"),
            ("missing-status", lambda s, c, d, r: d.pop("status"), "terminal wrapper details"),
            ("missing-details", lambda s, c, d, r: s["extra"].pop("tool_call_details"), "terminal wrapper details"),
            ("no-observation", lambda s, c, d, r: s.pop("observation"), "missing observation"),
            ("wrong-link", lambda s, c, d, r: r.update(source_call_id="other"), "observation has no request"),
            ("duplicate-link", lambda s, c, d, r: s["observation"]["results"].append(r), "duplicate observation"),
            ("failed", lambda s, c, d, r: r.update(content=r["content"].replace("Script completed", "Script failed")),
             "wrapper completion envelope"),
            ("running", lambda s, c, d, r: r.update(content=r["content"].replace("Script completed", "Script running")),
             "wrapper completion envelope"),
            ("extra-item", lambda s, c, d, r: r.update(content=r["content"][:-1] + ", {'type': 'input_text', 'text': ''}]"),
             "wrapper completion envelope"),
            ("wrong-item", lambda s, c, d, r: r.update(content=r["content"].replace("'input_text'", "'other'")),
             "wrapper completion envelope"),
            ("extra-result-field", lambda s, c, d, r: r.update(extra={"tool_result_is_error": True}),
             "wrapper completion envelope"),
            ("extra-request-field", lambda s, c, d, r: c.update(extra={"raw_arguments": c["arguments"]}),
             "terminal wrapper request or observation metadata"),
            ("extra-observation-field", lambda s, c, d, r: s["observation"].update(status="failed"),
             "terminal wrapper request or observation metadata"),
            ("second-call", lambda s, c, d, r: s["tool_calls"].append(atif_read("other")),
             "terminal wrapper request or observation metadata"),
        ):
            with self.subTest(name=name):
                step = atif_terminal_step(call_id, TERMINAL_SOURCE, terminal)
                mutate(step, step["tool_calls"][0], step["extra"]["tool_call_details"][call_id],
                       step["observation"]["results"][0])
                trial = write_atif_trial(root, [step], name=f"z-{name}", agent_name=CODEX_AGENT)
                write_atif_run_result(root, valid, trial)
                converted = self.invoke("--harbor-run", root, "--drop-response-check")
                shutil.rmtree(trial)
                self.assert_no_publication(converted, trial.name, reason)

    def test_shell_wrappers_reject_unsupported_literals(self):
        cases = (
            ("string-login", WRAPPER_NO_WAIT.replace("login:false", 'login:"false"'), "explicit wrapper login"),
            ("numeric-login", WRAPPER_WAIT.replace('"login":true', '"login":0'), "explicit wrapper login"),
            ("null-login", WRAPPER_NO_WAIT.replace("login:false", "login:null"), "wrapper options"),
            ("duplicate-login", WRAPPER_NO_WAIT.replace("login:false", 'login:false,"l\\u006fgin":true'),
             "duplicate wrapper option"),
            ("missing-workdir", WRAPPER_NO_WAIT_DEFAULT.replace(',workdir:"/app"', ""), "wrapper workdir"),
            ("relative", WRAPPER_NO_WAIT.replace('"/app"', '"app"'), "wrapper workdir"),
            ("parent", WRAPPER_NO_WAIT.replace('"/app"', '"/app/../tmp"'), "wrapper workdir"),
            ("repeated-slash", WRAPPER_NO_WAIT.replace('"/app"', '"//app"'), "wrapper workdir"),
            ("bad-escape", WRAPPER_NO_WAIT.replace("café", r"\x61"), "wrapper options"),
            ("nul-command", WRAPPER_NO_WAIT.replace("café", r"\u0000"), "wrapper command"),
            ("lone-surrogate", WRAPPER_NO_WAIT.replace("café", r"\ud800"), "wrapper command"),
            ("computed-command", WRAPPER_NO_WAIT.replace('cmd:"', 'cmd:"" + "'), "unsupported wrapper"),
            ("unknown-option", WRAPPER_WAIT.replace("yield_time_ms:250", "timeout_ms:250"), "wrapper option"),
            ("unsafe-integer", WRAPPER_WAIT.replace("250", str(2**53)), "wrapper numeric option"),
            ("boolean-limit", WRAPPER_WAIT.replace("yield_time_ms:250", "yield_time_ms:true"), "wrapper numeric option"),
            ("numeric-exponent", WRAPPER_WAIT.replace("yield_time_ms:250", "yield_time_ms:2e2"), "unsupported wrapper"),
            ("positive-wait-input", WRAPPER_WAIT.replace('chars:""', 'chars:"hello"'), "unsupported wrapper wait"),
            ("other-session", WRAPPER_WAIT.replace("session_id:r.session_id", "session_id:other"), "unsupported wrapper wait"),
            ("unsafe-wait-limit", WRAPPER_WAIT.replace('"yield_time_ms":5000', f'"yield_time_ms":{2**53}'),
             "wrapper numeric option"),
            ("mixed-tools", WRAPPER_NO_WAIT_DEFAULT + "\nawait tools.update_plan({plan:[]});", "unsupported wrapper wait"),
        )
        for label, script, reason in cases:
            with self.subTest(label=label):
                trial = write_atif_trial(self.parent, [atif_wrapper_step(label, script, "")], name=label)
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"), label, reason)

    def test_shell_wrapper_rejects_conflicting_evidence_atomically(self):
        root = self.parent / "harbor-job"
        valid = write_atif_trial(root, [atif_wrapper_step("valid", WRAPPER_NO_WAIT, "")], name="a-valid")
        call_id = "wrapper"
        for label, change, reason in (
            ("raw-login", lambda s, d, r: d.update(raw_arguments=WRAPPER_NO_WAIT), "raw_arguments contradict"),
            ("status", lambda s, d, r: d.update(status="failed"), "status contradicts"),
            ("failed-envelope", lambda s, d, r: r.update(content=r["content"].replace("completed", "failed")),
             "wrapper completion envelope"),
            ("wrong-link", lambda s, d, r: r.update(source_call_id="elsewhere"), "observation has no request"),
            ("missing", lambda s, d, r: s["observation"]["results"].clear(), "missing observation"),
            ("extra-chunk", lambda s, d, r: r.update(content=r["content"][:-1] + ", {'type': 'input_text', 'text': ''}]"),
             "wrapper completion envelope"),
            ("unstructured", lambda s, d, r: r.update(content="Script completed\nWall time 0.1 seconds\nOutput:\n"),
             "wrapper completion envelope"),
            ("result-conflict", lambda s, d, r: r.update(extra={"tool_result_is_error": True}),
             "wrapper completion envelope"),
        ):
            with self.subTest(label=label):
                step = atif_wrapper_step(call_id, WRAPPER_NO_WAIT_DEFAULT, "")
                change(step, step["extra"]["tool_call_details"][call_id], step["observation"]["results"][0])
                trial = write_atif_trial(root, [step], name="z-" + label)
                write_atif_run_result(root, valid, trial)
                converted = self.invoke("--harbor-run", root, "--drop-response-check")
                shutil.rmtree(trial)
                self.assert_no_publication(converted, trial.name, reason)

    def test_shell_wrapper_bounds_source_and_encoded_input(self):
        request_limit = 1 << 20
        for label, padding, receipt in (
            ("raw", " " * request_limit, ""),
            ("go-json", "<" * (request_limit // len(r"\u003c")), ""),
            ("receipt", "", "\0" * (request_limit + len(WRAPPER_NO_WAIT))),
        ):
            with self.subTest(label=label):
                script = WRAPPER_NO_WAIT.replace("café", "café" + padding)
                trial = write_atif_trial(self.parent, [atif_wrapper_step(label, script, receipt)], name=label)
                reason = "completion envelope" if label == "receipt" else "request exceeds the encoded bound"
                self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"), label, reason)

    def test_shell_wrapper_bounds_header_separately_from_output(self):
        oversized_wall_time_digits = 1_024
        output_limit = 1 << 20
        call_id = "wrapper"
        step = atif_wrapper_step(call_id, WRAPPER_NO_WAIT, "")
        result = step["observation"]["results"][0]
        result["content"] = result["content"].replace("Wall time 0.1", "Wall time " + "9" * oversized_wall_time_digits)
        trial = write_atif_trial(self.parent, [step], name="oversized-header")
        self.assert_no_publication(self.invoke("--harbor-trial", trial, "--drop-response-check"),
                                   call_id, "wrapper completion envelope")

        step = atif_wrapper_step(call_id, WRAPPER_NO_WAIT, "x" * output_limit)
        trial = write_atif_trial(self.parent, [step], name="full-output")
        converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
        self.assertEqual(converted.returncode, 0, converted.stderr)

    def test_verified_plan_only_trial_has_a_checked_empty_log(self):
        direct = EXPLAINED_PLAN_INPUT.replace("const p = await", "text(await").replace(");\ntext(p);", "));")
        explained_r = EXPLAINED_PLAN_INPUT.replace("const p", "const r").replace("text(p)", "text(r)")
        explained_plan = EXPLAINED_PLAN_INPUT.replace("const p", "const plan").replace("text(p)", "text(plan)")
        for label, script in (
            ("plain", PLAN_INPUT),
            ("explained", EXPLAINED_PLAN_INPUT),
            ("explained-r", explained_r),
            ("explained-plan", explained_plan),
            ("explained-direct", direct),
            ("quoted-p", EXPLAINED_PLAN_INPUT.replace(",plan:", ',"plan":')),
            ("quoted-r", explained_r.replace(",plan:", ',"plan":')),
            ("quoted-plan", explained_plan.replace(",plan:", ',"plan":')),
            ("quoted-direct", direct.replace(",plan:", ',"plan":')),
            ("quoted-entries", EXPLAINED_QUOTED_ENTRIES),
        ):
            with self.subTest(label=label):
                self.output = self.parent / f"output-{label}"
                step = atif_plan_step("call-plan", script)
                if label == "plain":
                    del step["extra"]["tool_call_details"]
                trial = write_atif_trial(self.parent, [step], name=label)
                converted = self.invoke("--harbor-trial", trial)
                self.assertEqual(converted.returncode, 0, converted.stderr)
                bridge = self.output / trial.name / "bridge"
                log = (bridge / "tool-calls.jsonl").read_bytes()
                runtime = json.loads((bridge / "runtime.json").read_bytes())
                self.assertEqual(log, b"")
                self.assertIs(runtime["response_check"], True)
                self.assertEqual(runtime["tool_calls_bytes"], len(log))
                self.assertEqual(runtime["tool_calls_sha256"], hashlib.sha256(log).hexdigest())

    def test_plan_omission_keeps_recorded_calls_in_step_order(self):
        step = atif_plan_step("call-plan")
        del step["extra"]["tool_call_details"]
        calls = step["tool_calls"]
        results = step["observation"]["results"]
        hook_id, read_id = "call-z-hook", "call-a-read"
        calls.extend([atif_bash(hook_id), atif_read(read_id)])
        results[:0] = [atif_read_result(read_id), atif_bash_result(hook_id)]
        trial = write_atif_trial(self.parent, [step])
        self.assert_no_publication(self.invoke("--harbor-trial", trial),
                                   hook_id, "missing exit_code comparison evidence")
        converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
        self.assertEqual(converted.returncode, 0, converted.stderr)
        path = self.output / trial.name / "bridge" / "tool-calls.jsonl"
        records = [json.loads(line) for line in path.read_bytes().splitlines()]
        self.assertEqual([record["tool_call_id"] for record in records], [hook_id, read_id])
        self.assertEqual([record["sequence"] for record in records], list(range(1, len(calls))))
        self.assertEqual([record.get("step_target_at") for record in records], [START, None])
        self.assertEqual(records[0]["argv"], ["/bin/bash", "-c", SCRIPT])

    def test_explained_plan_omission_keeps_recorded_calls_in_a_separate_step(self):
        plan = atif_plan_step("call-plan", EXPLAINED_PLAN_INPUT)
        hook_id, read_id = "call-z-hook", "call-a-read"
        step = atif_step([atif_bash(hook_id), atif_read(read_id)],
                         [atif_read_result(read_id), atif_bash_result(hook_id)], timestamp=LATER)
        trial = write_atif_trial(self.parent, [plan, step])
        self.assert_no_publication(self.invoke("--harbor-trial", trial),
                                   hook_id, "missing exit_code comparison evidence")
        converted = self.invoke("--harbor-trial", trial, "--drop-response-check")
        self.assertEqual(converted.returncode, 0, converted.stderr)
        path = self.output / trial.name / "bridge" / "tool-calls.jsonl"
        records = [json.loads(line) for line in path.read_bytes().splitlines()]
        self.assertEqual([record["tool_call_id"] for record in records], [hook_id, read_id])
        self.assertEqual([record["sequence"] for record in records], list(range(1, len(step["tool_calls"]) + 1)))
        self.assertEqual([record.get("step_target_at") for record in records], [LATER, None])
        self.assertEqual(records[0]["argv"], ["/bin/bash", "-c", SCRIPT])

    def test_plan_omission_rejects_oversized_completion_in_both_modes(self):
        plan_id = "call-plan"
        long_wall_time_digits = 256
        step = atif_plan_step(plan_id)
        step["observation"]["results"][0]["content"] = PLAN_RESULT.replace("0.0", "9" * long_wall_time_digits)
        trial = write_atif_trial(self.parent, [step])
        for options in ((), ("--drop-response-check",)):
            with self.subTest(options=options):
                self.output = self.parent / ("unchecked" if options else "checked")
                self.assert_no_publication(self.invoke("--harbor-trial", trial, *options),
                                           plan_id, "invalid plan completion envelope")

    def test_plan_omission_rejects_unproved_or_mixed_calls(self):
        plan_id = "call-plan"
        for label, change, reason in (
            ("raw-conflict", lambda a, r, d: d.update(raw_arguments="text(p);"), "raw_arguments contradict"),
            ("raw-type", lambda a, r, d: d.update(raw_arguments=dict(a)), "raw_arguments contradict"),
            ("status-conflict", lambda a, r, d: d.update(status="failed"), "status contradicts"),
            ("failed-wrapper", lambda a, r, d: r.update(content=PLAN_RESULT.replace("completed", "failed")),
             "plan completion envelope"),
            ("other-output", lambda a, r, d: r.update(content=PLAN_RESULT.replace("'{}'", "'null'")),
             "plan completion envelope"),
            ("display-only", lambda a, r, d: r.update(content="Script completed\nWall time 0.0 seconds\nOutput:\n{}"),
             "plan completion envelope"),
            ("extra-output", lambda a, r, d: r.update(content=PLAN_RESULT + " []"), "plan completion envelope"),
            ("result-extra", lambda a, r, d: r.update(extra={"tool_result_is_error": True}),
             "plan completion envelope"),
            ("wrong-link", lambda a, r, d: r.update(source_call_id="other"), "observation has no request"),
            ("argument-field", lambda a, r, d: a.update(other=True), "unsupported tool request"),
            ("computed-step", lambda a, r, d: a.update(input=PLAN_INPUT.replace('"Next"', '"Ne" + "xt"')),
             "unsupported tool request"),
            ("mixed-wrapper", lambda a, r, d: a.update(input=PLAN_INPUT + "\nawait tools.exec_command({cmd:\":\"});"),
             "unsupported tool request"),
        ):
            step = atif_plan_step(plan_id)
            arguments = step["tool_calls"][0]["arguments"]
            result = step["observation"]["results"][0]
            details = step["extra"]["tool_call_details"][plan_id]
            change(arguments, result, details)
            if arguments["input"] != PLAN_INPUT:
                details["raw_arguments"] = arguments["input"]
            trial = write_atif_trial(self.parent, [step], name=label)
            for options in ((), ("--drop-response-check",)):
                with self.subTest(label=label, options=options):
                    self.output = self.parent / f"source-{label}{'-unchecked' if options else ''}"
                    self.assert_no_publication(self.invoke("--harbor-trial", trial, *options),
                                               result["source_call_id"], reason)

    def test_explained_plan_omission_rejects_unproved_input_and_evidence(self):
        plan_id = "call-plan"
        unsupported = "unsupported tool request"
        changes = (
            ("computed-explanation", 'explanation:"Check \\"sample\\" text"', 'explanation:"Check" + " sample"'),
            ("computed-key", "explanation:", '["explanation"]:'),
            ("unexpected-binding", "const p", "const result"),
            ("wrong-binding", "text(p)", "text(r)"),
            ("serialization", "text(p)", "text(JSON.stringify(p))"),
            ("extra-call", "text(p);", "text(p); text(p);"),
            ("mixed-wrapper", "text(p);", 'text(p); await tools.exec_command({cmd:":"});'),
            ("hook-property", ",plan:", ',hook:"sample",plan:'),
            ("unknown-status", '"pending"', '"Pending"'),
        )
        for label, script in (
            *((label, EXPLAINED_PLAN_INPUT.replace(old, new)) for label, old, new in changes),
            ("quoted-entries-p", EXPLAINED_QUOTED_ENTRIES.replace("const plan", "const p").replace("text(plan)", "text(p)")),
            ("quoted-entries-bare-plan", EXPLAINED_QUOTED_ENTRIES.replace(',"plan":', ",plan:")),
            ("mixed-entry-layout", EXPLAINED_QUOTED_ENTRIES.replace('{"step":"Next","status":', '{step:"Next",status:')),
            ("mixed-entry-keys", EXPLAINED_QUOTED_ENTRIES.replace(',"status":', ",status:")),
        ):
            trial = write_atif_trial(self.parent, [atif_plan_step(plan_id, script)], name=label)
            for options in ((), ("--drop-response-check",)):
                with self.subTest(label=label, options=options):
                    self.assert_no_publication(self.invoke("--harbor-trial", trial, *options), plan_id, unsupported)

        for label, change, reason in (
            ("missing-result", lambda c, r, d: r.clear(), "missing observation"),
            ("bad-link", lambda c, r, d: r[0].update(source_call_id="other"), "observation has no request"),
            ("failed-result", lambda c, r, d: r[0].update(content=PLAN_RESULT.replace("completed", "failed")),
             "plan completion envelope"),
            ("altered-result", lambda c, r, d: r[0].update(content=PLAN_RESULT.replace("'{}'", "'null'")),
             "plan completion envelope"),
            ("missing-raw", lambda c, r, d: d.pop("raw_arguments"), "missing plan repeated evidence"),
            ("missing-status", lambda c, r, d: d.pop("status"), "missing plan repeated evidence"),
            ("bad-raw", lambda c, r, d: d.update(raw_arguments=PLAN_INPUT), "raw_arguments contradict"),
            ("bad-status", lambda c, r, d: d.update(status="failed"), "status contradicts"),
            ("request-hook", lambda c, r, d: c.update(extra={"hooks": ["sample"]}), "unsupported plan request fields"),
            ("detail-hook", lambda c, r, d: d.update(hooks=["sample"]), "unsupported plan detail fields"),
        ):
            step = atif_plan_step(plan_id, EXPLAINED_PLAN_INPUT)
            change(step["tool_calls"][0], step["observation"]["results"], step["extra"]["tool_call_details"][plan_id])
            trial = write_atif_trial(self.parent, [step], name=label)
            for options in ((), ("--drop-response-check",)):
                with self.subTest(label=label, options=options):
                    self.output = self.parent / f"output-{label}{'-unchecked' if options else ''}"
                    self.assert_no_publication(self.invoke("--harbor-trial", trial, *options), reason)

    def test_explained_plan_omission_requires_supported_step_metadata(self):
        plan_id = "call-plan"
        for label, change, reason in (
            ("step-hook", lambda extra: extra.update(hooks=["sample"]), "unsupported plan step extra fields"),
            ("missing-api-id", lambda extra: extra.pop("api_call_id"), "unsupported plan step extra fields"),
            ("invalid-api-id", lambda extra: extra.update(api_call_id=["sample"]), "invalid plan api_call_id"),
            ("empty-turn-id", lambda extra: extra.update(codex_turn_id=""), "invalid plan codex_turn_id"),
            ("foreign-details", lambda extra: extra["tool_call_details"].update(other={"hooks": ["sample"]}),
             "unsupported plan tool_call_details fields"),
        ):
            step = atif_plan_step(plan_id, EXPLAINED_PLAN_INPUT)
            change(step["extra"])
            trial = write_atif_trial(self.parent, [step], name=label)
            for options in ((), ("--drop-response-check",)):
                with self.subTest(label=label, options=options):
                    self.output = self.parent / f"output-{label}{'-unchecked' if options else ''}"
                    self.assert_no_publication(self.invoke("--harbor-trial", trial, *options), plan_id, reason)

    def test_explained_plan_omission_rejects_same_step_sibling(self):
        plan_id = "call-plan"
        step = atif_plan_step(plan_id, EXPLAINED_PLAN_INPUT)
        sibling = atif_plan_step("call-legacy")
        step["tool_calls"].extend(sibling["tool_calls"])
        step["observation"]["results"].extend(sibling["observation"]["results"])
        trial = write_atif_trial(self.parent, [step])
        for options in ((), ("--drop-response-check",)):
            with self.subTest(options=options):
                self.output = self.parent / ("unchecked" if options else "checked")
                self.assert_no_publication(self.invoke("--harbor-trial", trial, *options),
                                           plan_id, "explained plan is not the only call in its step")

    def test_explained_plan_omission_requires_exact_request_and_observation(self):
        plan_id = "call-plan"
        for label, change, reason in (
            ("observation-hook", lambda step: step["observation"].update(hooks=["sample"]),
             "unsupported plan observation fields"),
            ("request-extra", lambda step: step["tool_calls"][0].update(extra={"tool_use_name": "exec"}),
             "unsupported plan request fields"),
        ):
            step = atif_plan_step(plan_id, EXPLAINED_PLAN_INPUT)
            change(step)
            self.assert_rejects_standalone_step(step, label, plan_id, reason)

    def test_explained_plan_omission_rejects_unknown_step_and_descriptive_shapes(self):
        plan_id = "call-plan"
        for label, change, reason in (
            ("top-level-hook", lambda step: step.update(hooks=["sample"]), "unsupported plan step fields"),
            ("structured-message", lambda step: step.update(message={"hooks": ["sample"]}), "invalid plan message"),
            ("metric-hook", lambda step: step["metrics"]["extra"].update(hooks=["sample"]), "invalid plan metrics"),
            ("invalid-metric-count", lambda step: step["metrics"].update(prompt_tokens=True), "invalid plan metrics"),
            ("missing-timestamp", lambda step: step.pop("timestamp"), "unsupported plan step fields"),
            ("missing-source", lambda step: step.pop("source"), "unsupported plan step fields"),
            ("wrong-source", lambda step: step.update(source="user"), "invalid plan source"),
        ):
            step = atif_plan_step(plan_id, EXPLAINED_PLAN_INPUT)
            change(step)
            self.assert_rejects_standalone_step(step, label, plan_id, reason)

    def test_run_rejects_phase_end_outside_shared_duration(self):
        root = self.parent / "harbor-job"
        call_id = "call-bash"
        timed = atif_step([atif_bash(call_id)], [atif_bash_result(call_id)], timestamp=START)
        untimed = atif_step([atif_bash(call_id)], [atif_bash_result(call_id)])
        first = write_atif_trial(root, [timed], name="a-first")
        last = write_atif_trial(root, [untimed], name="z-last")
        path = last / "result.json"
        result = json.loads(path.read_bytes())
        result["agent_execution"] = {"started_at": "2400-11-05T12:00:00Z",
                                     "finished_at": "2400-11-05T12:00:04Z"}
        write_json(path, result)
        write_atif_run_result(root, first, last)
        self.assert_no_publication(self.invoke("--harbor-run", root, "--drop-response-check"),
                                   last.name, "global phase end exceeds Go duration limit")

    def test_staged_plan_bound_matches_go_v2_json(self):
        root = self.parent / "harbor-job"
        call_id, run = "c", "r"
        escaped = "<>&é\u2028\u2029"
        read_path = f"/app/{escaped}"
        read_id = "read"
        padded_target = "2026-11-05T12:00:02.120000000Z"
        padded_end = "2026-11-05T12:00:04.000000000Z"
        for name, command, output, target in (
            ("a", ":", "", START), ("b", f"printf '{escaped}'", escaped, padded_target),
        ):
            call = dict(atif_bash(call_id), arguments={"command": command})
            steps = [atif_step([call], [atif_bash_result(call_id, output=output)], timestamp=target)]
            if name == "b":
                read, result = atif_read(read_id), atif_read_result(read_id)
                read["arguments"]["file_path"] = read_path
                read["extra"]["raw_arguments"]["file_path"] = read_path
                result["extra"]["tool_result_metadata"]["tool_use_result"]["file"]["filePath"] = read_path
                steps[0]["tool_calls"].append(read)
                steps[0]["observation"]["results"].append(result)
            trial = write_atif_trial(root, steps, name=name, run=run)
            config_path = trial / "config.json"
            config = json.loads(config_path.read_bytes())
            del config["task"]["ref"]
            write_json(config_path, config)
            result_path = trial / "result.json"
            result = json.loads(result_path.read_bytes())
            result.update(config=config, agent_execution={"finished_at": padded_end})
            del result["verifier_result"]
            write_json(result_path, result)
        write_atif_run_result(root, root / "a", root / "b")
        index = root / "result.json"
        write_json(index, dict(json.loads(index.read_bytes()), id=run))

        # Go JSON for the Bash-only plan used 562 bytes with shared timing.
        # Go encodes the second call in 155 bytes, plus the separating comma.
        go_plan_bytes = 718
        for limit in (go_plan_bytes - 1, go_plan_bytes):
            with self.subTest(limit=limit):
                self.output = self.parent / f"source-{limit}"
                converted = subprocess.run(
                    [sys.executable, "-B", "-c",
                     "import sys, convert_harbor as c; c.MAX_PLAN_BYTES = int(sys.argv.pop(1)); sys.exit(c.main())",
                     str(limit), "--harbor-run", str(root), "--output-dir", str(self.output),
                     "--drop-response-check"],
                    cwd=CONVERTER.parent, capture_output=True, text=True, check=False,
                )
                if limit < go_plan_bytes:
                    self.assert_no_publication(converted, "global plan exceeds ARIES size limit")
                    continue
                self.assertEqual(converted.returncode, 0, converted.stderr)
                bridge = self.output / "b" / "bridge"
                runtime = json.loads((bridge / "runtime.json").read_bytes())
                bash, read = map(json.loads, (bridge / "tool-calls.jsonl").read_bytes().splitlines())
                self.assertNotIn("agent_started_at", runtime)
                self.assertEqual(runtime["harness_completed_at"], padded_end)
                self.assertEqual(bash["step_target_at"], padded_target)
                self.assertEqual(read["path"], read_path)
                self.assertNotIn("step_target_at", read)

    def test_run_checks_common_metadata(self):
        root = self.parent / "harbor-job"
        trial = write_atif_trial(root, [])
        write_atif_run_result(root, trial)
        result_path = root / "result.json"
        result = json.loads(result_path.read_bytes())
        for changes, reason in (
            ({"n_total_trials": 0}, "trial directory count"),
            ({"stats": {"n_pending_trials": 1, "n_completed_trials": 1}}, "unfinished trial count"),
            ({"finished_at": "pending"}, "invalid finished_at"),
            ({"started_at": END, "finished_at": PHASE_START}, "finished_at is before started_at"),
            ({"id": "different-run"}, "trial job ID differs"),
        ):
            with self.subTest(changes=changes):
                write_json(result_path, dict(result, **changes))
                self.assert_no_publication(self.invoke("--harbor-run", root), reason)
        write_json(result_path, result)
        converted = self.invoke("--harbor-run", root)
        self.assertEqual(converted.returncode, 0, converted.stderr)

    def test_trial_checks_common_metadata(self):
        trial = write_atif_trial(self.parent, [])
        result_path = trial / "result.json"
        result = json.loads(result_path.read_bytes())
        for changes, reason in (
            ({"agent_info": {"name": "different-agent"}}, "trial identity differs"),
            ({"verifier_result": {"rewards": {"score": False}}}, "invalid verifier score"),
            ({"task_id": dict(result["task_id"], ref="sha256:" + hashlib.sha256(b"other").hexdigest())},
             "task package digest differs"),
        ):
            with self.subTest(changes=changes):
                write_json(result_path, dict(result, **changes))
                self.assert_no_publication(self.invoke("--harbor-trial", trial), reason)
        write_json(result_path, result)
        (trial / "agent" / "trajectory.json").unlink()
        self.assert_no_publication(self.invoke("--harbor-trial", trial), TRIAL, "trajectory.json: absent")

    def test_lock_only_digest_and_legacy_job_counts(self):
        root = self.parent / "harbor-job"
        trial = write_atif_trial(root, [])
        config_path = trial / "config.json"
        config = json.loads(config_path.read_bytes())
        del config["task"]["ref"]
        write_json(config_path, config)
        result_path = trial / "result.json"
        result = json.loads(result_path.read_bytes())
        write_json(result_path, dict(result, config=config))
        write_json(trial / "lock.json", {"task": dict(config["task"], digest=DIGEST, type="package")})
        write_atif_run_result(root, trial)
        index = root / "result.json"
        run = json.loads(index.read_bytes())
        total = run["n_total_trials"]
        write_json(index, dict(run, stats={"n_trials": total, "n_errors": total}))
        converted = self.invoke("--harbor-run", root)
        self.assertEqual(converted.returncode, 0, converted.stderr)
        runtime = json.loads((self.output / trial.name / "bridge" / "runtime.json").read_bytes())
        self.assertEqual(runtime["task_package_digest"], DIGEST)

    def test_invalid_numeric_grade_is_not_absent_or_zero(self):
        trial = write_atif_trial(self.parent, [])
        path = trial / "result.json"
        result = json.loads(path.read_bytes())
        result["verifier_result"]["rewards"]["reward"] = "numeric fixture"
        for token, reason in (("1e1000", "invalid verifier reward"), ("1e-1000", "verifier reward is too small")):
            with self.subTest(token=token):
                path.write_text(json.dumps(result).replace('"numeric fixture"', token), encoding="utf-8")
                self.assert_no_publication(self.invoke("--harbor-trial", trial), reason)

    def test_bridge_occurrence_would_hide_the_run_root(self):
        trial = write_atif_trial(self.parent, [], name="bridge")
        self.assert_no_publication(self.invoke("--harbor-trial", trial), "reserved trial directory name")

    def test_existing_destination_is_untouched(self):
        trial = write_atif_trial(self.parent, [])
        self.output.mkdir()
        marker = self.output / "existing"
        marker.write_bytes(b"unchanged")
        converted = self.invoke("--harbor-trial", trial)
        self.assertNotEqual(converted.returncode, 0)
        self.assertIn("output directory already exists", converted.stderr)
        self.assertEqual(list(self.output.iterdir()), [marker])
        self.assertEqual(marker.read_bytes(), b"unchanged")

    def test_output_must_not_become_an_input_trial(self):
        root = self.parent / "harbor-job"
        trial = write_atif_trial(root, [])
        write_atif_run_result(root, trial)
        alias = self.parent / "alias"
        alias.symlink_to(root, target_is_directory=True)
        for source_flag, source in (("--harbor-run", root), ("--harbor-trial", trial)):
            for parent in (root, alias):
                with self.subTest(source_flag=source_flag, parent=parent):
                    self.output = parent / "converted"
                    self.assert_no_publication(self.invoke(source_flag, source),
                                               "output directory would become a Harbor trial")
                    self.assertEqual(sorted(root.iterdir()), sorted([trial, root / "result.json"]))


if __name__ == "__main__":
    unittest.main()
