"""Convert supported Harbor trial or run evidence into a private ARIES replay source."""

import argparse
from ast import literal_eval
from base64 import b64encode
from contextlib import suppress
import ctypes
from datetime import datetime
from decimal import Decimal, InvalidOperation
import hashlib
import json
import math
import os
from pathlib import Path
import posixpath
import re
import sys
import tempfile


BASH = "/bin/bash"
TERMINAL_BENCH = "terminal-bench/terminal-bench-2-1"
SOURCE_SCHEMA = 2
PRIVATE_DIR = 0o700
PRIVATE_FILE = 0o600
MAX_EXIT_CODE = 255
DEFAULT_READ_OFFSET = 1
READ_TOKEN_CAP_FIELD = "truncatedByTokenCap"
READ_TOKEN_NOTICE_PREFIX = "<system-reminder>[Truncated: PARTIAL view"
READ_TOKEN_NOTICE = re.compile(
    re.escape(READ_TOKEN_NOTICE_PREFIX) +
    r" — showing lines ([1-9][0-9]*)-([1-9][0-9]*) of ([1-9][0-9]*) total "
    r"\(([1-9][0-9]*) tokens, cap ([1-9][0-9]*)\)\. "
    r"Call Read with offset=([1-9][0-9]*) limit=([1-9][0-9]*) for the next page, "
    r"or Grep to find a specific section\. Do NOT answer from this page alone "
    r"if the answer may be further in the file\.\]</system-reminder>"
)
# Match the ARIES source loader's file and call record bounds.
MAX_METADATA_BYTES = 64 << 20
MAX_RECORD_BYTES = MAX_METADATA_BYTES * 2
MAX_LOG_BYTES = 256 << 20
MAX_PLAN_BYTES = 512 << 20
# Match the bridge's Exec stdin bound.
MAX_EXEC_INPUT_BYTES = 16 << 20
MAX_EDIT_BYTES = MAX_EXEC_INPUT_BYTES
EDIT_FIELD_OVERHEAD = 64
EDIT_PROOF_PASSES = 4
EDIT_LEADING_TAB = re.compile(rb"(?m)^\t")
# Linux PATH_MAX includes the terminating NUL.
LINUX_PATH_MAX = 4096
LINUX_NAME_MAX = 255
REPLAY_ORIGIN_BYTES = len(',"replay_at":"2006-01-02T15:04:05.999999999Z"')
MAX_INT64 = (1 << 63) - 1
MAX_DURATION_NS = MAX_INT64
MIN_DURATION_NS = -MAX_DURATION_NS - 1
NANOSECONDS_PER_SECOND = 10**9
SECONDS_PER_DAY = 24 * 60 * 60
GO_JSON_ESCAPES = {character: len(f"\\u{ord(character):04x}") - len(character.encode())
                   for character in "<>&\u2028\u2029"}
CALL_ID = re.compile(r"[A-Za-z0-9._:-]{1,128}")  # ARIES tool call ID contract.
BASH_GIT_SHORT_SHA = re.compile(r"[0-9a-f]{7}")
BASH_SPILL_PREVIEW_LIMIT = 2_000
BYTES_PER_KIB = 1 << 10
# Match the fixed capture header and hexadecimal stage name in the Go caller.
BASH_SPILL_INPUT_OVERHEAD = len("capture\0\0.aries-stdout-0123456789abcdef0123456789abcdef\0\0")
UTC = re.compile(r"(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.([0-9]{1,9}))?(?:Z|\+00:00)")
JOB_TIME = re.compile(r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}"
                      r"(?:\.[0-9]{1,6})?(?:Z|[+-][0-9]{2}:[0-5][0-9])?")
NANOSECOND_DIGITS = 9
EDIT_UNREAD_REASON = "File has not been read yet. Read it first before writing to it."
EDIT_UNREAD_DISPLAY = f"<tool_use_error>{EDIT_UNREAD_REASON}</tool_use_error>"
ATIF_TOOL_FAILURE_TRAILER = "\n\n[error] tool reported failure"
EDIT_UNREAD_REFUSAL = EDIT_UNREAD_DISPLAY + ATIF_TOOL_FAILURE_TRAILER
EDIT_STALE_DISPLAY = (
    "<tool_use_error>File has been modified since read, either by the user or by a linter. "
    "Read it again before attempting to write it.</tool_use_error>"
)
BASH_SLEEP_GUARD = re.compile(
    r"<tool_use_error>Blocked: sleep 0*[1-9][0-9]* followed by: ([^\n]+)"
    + re.escape(
        ". To wait for a condition, use Monitor with an until-loop (e.g. `until <check>; do sleep 2; done`). "
        "To wait for a command you started, use run_in_background: true. "
        "Do not chain shorter sleeps to work around this block.</tool_use_error>"
    )
)
BASH_SINGULAR_APPROVAL = "This Bash command contains multiple operations. The following part requires approval: "
BASH_NUL_REFUSAL_PREFIX = "The argument 'args[1]' must be a string without null bytes. Received \""
UNSAFE_REFUSAL_DISPLAY = re.compile(r"[\x00-\x08\x0b-\x1f\x7f-\x9f\u2028\u2029\ud800-\udfff]")
BASH_APPROVAL_HEADER = "This Bash command contains multiple operations. The following parts require approval:"
BASH_EXPLICIT_APPROVAL = (
    "This command would remove a critical system directory. "
    "This requires explicit approval and cannot be auto-allowed by permission rules."
)
BASH_EXPLICIT_APPROVAL_RECEIPTS = re.compile(
    r"Dangerous (?:rm|rmdir) operation detected: '[^'\r\n\v\f\x1c-\x1e\x85\u2028\u2029]+'\n\n"
    + re.escape(BASH_EXPLICIT_APPROVAL)
)
PLAN_STRING = r'"(?:[^"\\\x00-\x1f\u2028\u2029]|\\(?:["\\/bfnrt]|u[0-9a-fA-F]{4}))*"'
PLAN_STATUS = r'"(?:pending|in_progress|completed)"'
PLAN_STEP = rf"\{{\s*step\s*:\s*{PLAN_STRING}\s*,\s*status\s*:\s*{PLAN_STATUS}\s*\}}"
QUOTED_PLAN_STEP = rf'\{{\s*"step"\s*:\s*{PLAN_STRING}\s*,\s*"status"\s*:\s*{PLAN_STATUS}\s*\}}'
PLAN_ARRAY = rf"\[\s*{PLAN_STEP}(?:\s*,\s*{PLAN_STEP})*\s*\]"
PLAN_UPDATE = r"await\s+tools\.update_plan\(\s*\{\s*"
PLAN_EXPLANATION = rf"explanation\s*:\s*{PLAN_STRING}\s*,\s*"
PLAN_INPUT = re.compile(
    rf"\s*const\s+p\s*=\s*{PLAN_UPDATE}plan\s*:\s*{PLAN_ARRAY}\s*\}}\s*\);\s*text\(p\);\s*",
    re.ASCII,
)
EXPLAINED_PLAN_INPUT = re.compile(
    rf'\s*(?:const\s+(?P<binding>p|r|plan)\s*=\s*|text\(\s*){PLAN_UPDATE}'
    rf'{PLAN_EXPLANATION}(?:plan|"plan")\s*:\s*{PLAN_ARRAY}\s*\}}\s*\)'
    r"(?(binding);\s*text\((?P=binding)\);|\s*\);)\s*",
    re.ASCII,
)
EXPLAINED_QUOTED_PLAN_INPUT = re.compile(
    rf'\s*const\s+plan\s*=\s*{PLAN_UPDATE}{PLAN_EXPLANATION}"plan"\s*:\s*'
    rf"\[\s*{QUOTED_PLAN_STEP}(?:\s*,\s*{QUOTED_PLAN_STEP})*\s*\]\s*\}}\s*\);\s*text\(plan\);\s*",
    re.ASCII,
)
STANDALONE_STEP_FIELDS = {"extra", "observation", "source", "timestamp", "tool_calls"}
STANDALONE_DESCRIPTIVE_FIELDS = {"llm_call_count", "message", "metrics", "model_name", "step_id"}
STANDALONE_REQUEST_FIELDS = {"tool_call_id", "function_name", "arguments"}
ADD_INPUT_PREFIX = "const patch = "
ADD_INPUT_SUFFIX = ";\ntext(await tools.apply_patch(patch));"
ADD_HEADER = "*** Add File: "
DELETE_HEADER = "*** Delete File: "
UPDATE_HEADER = "*** Update File: "
UPDATE_AGENT_VERSION = "0.144.1"
BOUND_PATCH_PREFIX = "const p = "
UPDATE_ONLY_WRAPPERS = {
    BOUND_PATCH_PREFIX: ";\ntext(await tools.apply_patch(p));\n",
    "text(await tools.apply_patch(": "));\n",
}
ADD_CAPTURE_SUFFIXES = (
    ";\nconst r = await tools.apply_patch(patch); text(r);\n",
    ";\nconst result = await tools.apply_patch(patch);\ntext(result);\n",
    ";\nconst r = await tools.apply_patch(patch);\ntext(r);",
)
# The fixed text fits in half this limit, leaving room for the decimal wall time.
MAX_COMPLETION_RECEIPT_CHARS = 256
COMPLETION_HEADER = r"Script completed\\nWall time [0-9]+(?:\.[0-9]+)? seconds\\nOutput:\\n"
COMPLETION_RESULT = re.compile(
    rf"\[\{{'type': 'input_text', 'text': '{COMPLETION_HEADER}'\}}, "
    r"\{'type': 'input_text', 'text': '\{\}'\}\]"
)
# Match the Go wrapper client request and the pinned runner's literal grammar.
MAX_WRAPPER_REQUEST_BYTES = 1 << 20
WRAPPER_NODE_VERSION = "v24.22.3"
FOREGROUND_PAIR_AGENT_VERSION = "0.144.1"
TYPED_LIVE_PTY_AGENT_VERSION = "0.144.1"
PLAN_BEFORE_SHELL_AGENT_VERSION = "0.144.1"
LOCAL_OBSERVER_AGENT_VERSION = "0.144.1"
PARALLEL_SHELL_AGENT_VERSION = "0.144.1"
RUNNING_COMPOUND_AGENT_VERSION = "0.144.1"
MAX_WRAPPER_TIMEOUT_MS = (1 << 31) - 1
MAX_JS_SAFE_INTEGER = (1 << 53) - 1
JS_SPACE = r"[\t\n\v\f\r \u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000\ufeff]"
JSON_STRING = r'"(?:[^"\\\x00-\x1f]|\\(?:["\\/bfnrt]|u[0-9a-fA-F]{4}))*"'
UNSIGNED = r"(?:0|[1-9][0-9]*)"
WRAPPER_START = re.compile(rf"{JS_SPACE}*const r = await tools\.exec_command\(\{{")
WRAPPER_END = re.compile(
    rf"{JS_SPACE}*\}}\);(?:{JS_SPACE}*text\(r\.output\);{JS_SPACE}*"
    r"|(?:\n|[ \t]+)(text\(JSON\.stringify\(r\)\);)\n?)"
)
WRAPPER_OPTION = re.compile(rf"{JS_SPACE}*({JSON_STRING}|[a-z_]+){JS_SPACE}*:"
                            rf"{JS_SPACE}*({JSON_STRING}|{UNSIGNED}|true|false){JS_SPACE}*")
WRAPPER_WAIT = re.compile(
    rf'if \(r\.session_id\){JS_SPACE}*text\(\(await tools\.write_stdin\(\{{session_id:r\.session_id,'
    rf'{JS_SPACE}*chars:""(?:,{JS_SPACE}*(?:yield_time_ms|"yield_time_ms"):({UNSIGNED}))?'
    rf'(?:,{JS_SPACE}*(?:max_output_tokens|"max_output_tokens"):({UNSIGNED}))?\}}\)\)\.output\);{JS_SPACE}*'
)
PAIR_POLL_START = re.compile(rf"{JS_SPACE}*const r = await tools\.write_stdin\(\{{")
PAIR_POLL_REFERENCE = rf'{JS_SPACE}*(?:session_id|"session_id"){JS_SPACE}*:{JS_SPACE}*({UNSIGNED}){JS_SPACE}*,'
PAIR_POLL = re.compile(
    rf'{PAIR_POLL_REFERENCE}{JS_SPACE}*(?:chars|"chars"){JS_SPACE}*:{JS_SPACE}*({JSON_STRING}){JS_SPACE}*,'
    rf'{JS_SPACE}*(?:yield_time_ms|"yield_time_ms"){JS_SPACE}*:{JS_SPACE}*({UNSIGNED}){JS_SPACE}*,'
    rf'{JS_SPACE}*(?:max_output_tokens|"max_output_tokens"){JS_SPACE}*:{JS_SPACE}*({UNSIGNED})'
)
PAIR_REFERENCE = re.compile(PAIR_POLL_REFERENCE)
JS_IDENTIFIER = r"[a-zA-Z_$][a-zA-Z0-9_$]*"
COMPOUND_BINDING = (
    r"(?!(?:await|break|case|catch|class|const|continue|debugger|default|delete|do|else|enum|export|extends|"
    r"false|finally|for|function|if|implements|import|in|instanceof|interface|let|new|null|package|private|"
    r"protected|public|return|static|super|switch|this|throw|true|try|typeof|var|void|while|with|yield|"
    r"arguments|eval|JSON|Promise|text|tools)(?![a-zA-Z0-9_$]))" + JS_IDENTIFIER
)
POSSIBLE_INNER_CONTROL = re.compile(
    rf'^{JS_SPACE}*(?:const {JS_IDENTIFIER} = |text\({JS_SPACE}*(?:\({JS_SPACE}*)?)?await{JS_SPACE}+tools{JS_SPACE}*'
    rf'''(?:\.{JS_SPACE}*write_stdin|\[{JS_SPACE}*(?:{JS_IDENTIFIER}|"write_stdin"|'write_stdin'){JS_SPACE}*\])'''
    rf'{JS_SPACE}*\('
)
PID_FILE = r'(?P<path>/?[a-zA-Z0-9_.][a-zA-Z0-9_.-]*(?:/[a-zA-Z0-9_.-]+)*)'
PID_WRITER = re.compile(
    rf"""(?:echo|printf '%s\\n') (?:"\$\$"|\$\$) *> *{PID_FILE}(?:; *|\n)(?:exec )?sleep {UNSIGNED}""")
PID_CONTROL = re.compile(rf'''kill (?:-(?:0|TERM) )?(?:-- )?"\$\((?:cat|cat --) {PID_FILE}\)"''')
WRAPPER_LIMITS = {"yield_time_ms", "max_output_tokens"}
WRAPPER_OPTIONS = WRAPPER_LIMITS | {"cmd", "workdir", "login", "tty"}
TERMINAL_WRAPPER_KEYS = {
    ("cmd", "workdir", "yield_time_ms", "max_output_tokens"),
    ("cmd", '"workdir"', '"yield_time_ms"', '"max_output_tokens"'),
    ("cmd", '"workdir"', '"yield_time_ms"', '"max_output_tokens"', '"tty"'),
}
WRAPPER_CHUNK_ID = re.compile(r"[0-9a-f]{6}")
TERMINAL_LLM_CALL_COUNT = 1
FINAL_PLAN_ENTRY_COUNT = 4
FINAL_PLAN_STRING = r'"[\x20-\x21\x23-\x5b\x5d-\x7e]*"'
FINAL_PLAN_ENTRY = rf"\{{step:{FINAL_PLAN_STRING},status:{PLAN_STATUS}\}}"
FINAL_SHELL_PLAN_INPUT = re.compile(
    rf"(const r = await tools\.exec_command\(\{{cmd:({JSON_STRING}),workdir:({FINAL_PLAN_STRING}),"
    rf"yield_time_ms:({UNSIGNED}),max_output_tokens:({UNSIGNED})\}}\);\n)"
    rf"const plan = await tools\.update_plan\(\{{explanation:{FINAL_PLAN_STRING},plan:"
    rf"\[{FINAL_PLAN_ENTRY}(?:,{FINAL_PLAN_ENTRY}){{{FINAL_PLAN_ENTRY_COUNT - 1}}}\]\}}\);\n"
    r"text\(JSON\.stringify\(\{r,plan\},null,2\)\);\n"
)
TERMINAL_PRINT = "text(JSON.stringify(r));\n"
PLAIN_PRINT = "text(r.output);\n"
TYPED_LIVE_PTY_INPUTS = tuple(
    re.compile(rf"const r = await tools\.exec_command\(\{{cmd:({JSON_STRING}),"
               + fields + r"\}\);" + separator + re.escape(TERMINAL_PRINT))
    for fields, separator in (
        (rf'"workdir":({JSON_STRING}),"yield_time_ms":({UNSIGNED}),"tty":true,"max_output_tokens":({UNSIGNED})', " "),
        (rf'"workdir":({JSON_STRING}),"tty":true,"yield_time_ms":({UNSIGNED}),"max_output_tokens":({UNSIGNED})', "\n"),
        (rf'"workdir":({JSON_STRING}),"yield_time_ms":({UNSIGNED}),"max_output_tokens":({UNSIGNED}),"tty":true', "\n"),
        (rf'workdir:({JSON_STRING}),tty:true,yield_time_ms:({UNSIGNED}),max_output_tokens:({UNSIGNED})', "\n"),
    )
)
LOCAL_OBSERVER_INPUT = re.compile(
    rf'(?P<shell>const r = await tools\.exec_command\(\{{cmd:{JSON_STRING},"workdir":{JSON_STRING},'
    rf'"yield_time_ms":{UNSIGNED},"max_output_tokens":{UNSIGNED}\}}\);\n{re.escape(PLAIN_PRINT)})'
    r'if \(r\.session_id\) text\(\(await tools\.write_stdin\(\{session_id:r\.session_id,chars:"",'
    rf'yield_time_ms:(?P<yield_time>{UNSIGNED}),max_output_tokens:(?P<tokens>{UNSIGNED})\}}\)\)\.output\);\n'
)
PLAN_BEFORE_SHELL_STEP = (
    rf"\{{{JS_SPACE}*step{JS_SPACE}*:{JS_SPACE}*{PLAN_STRING}{JS_SPACE}*,"
    rf"{JS_SPACE}*status{JS_SPACE}*:{JS_SPACE}*{PLAN_STATUS}{JS_SPACE}*\}}"
)
PLAN_BEFORE_SHELL_MIN_STEPS = 3
PLAN_BEFORE_SHELL_MAX_STEPS = 5
PLAN_BEFORE_SHELL_TYPED_STEPS = 4
PLAN_BEFORE_SHELL_RUNNING_EOF_STEPS = 4
PLAN_BEFORE_SHELL_TAIL = rf"(?:{JS_SPACE}*,{JS_SPACE}*{PLAN_BEFORE_SHELL_STEP})"
PLAN_BEFORE_SHELL_INPUT = re.compile(
    rf"const (?P<binding>p|plan) = await tools\.update_plan\(\{{"
    rf"(?P<explanation>explanation:{PLAN_STRING},)?(?P<plan_key>plan|\"plan\"):\[(?P<entries>"
    rf"{JS_SPACE}*{PLAN_BEFORE_SHELL_STEP}"
    rf"{PLAN_BEFORE_SHELL_TAIL}{{{PLAN_BEFORE_SHELL_MIN_STEPS - 1},{PLAN_BEFORE_SHELL_MAX_STEPS - 1}}}"
    rf"{JS_SPACE}*)\]\}}\);\n"
    r"(?P<before>text\((?P=binding)\);\n)?"
    rf"(?P<shell>const r = await tools\.exec_command\(\{{cmd:{JSON_STRING},(?P<quote>\"?)"
    rf"workdir(?P=quote):{JSON_STRING},(?P=quote)yield_time_ms(?P=quote):{UNSIGNED},"
    rf"(?P=quote)max_output_tokens(?P=quote):{UNSIGNED}\}}\);\n)"
    r"(?:(?P<after>text\((?P=binding)\);\n)?text\(r\.output\);(?P<end>\n?)"
    r"|(?P<combined>text\(JSON\.stringify\(\{plan,r\},null,2\)\);\n)"
    r"|(?P<direct>text\(JSON\.stringify\(r\)\);\n))"
)
PLAN_BEFORE_SHELL_COMPACT_STEP = rf"\{{step:{PLAN_STRING},status:{PLAN_STATUS}\}}"
PLAN_BEFORE_SHELL_TERMINAL_PLAN = re.compile(
    rf"{PLAN_BEFORE_SHELL_COMPACT_STEP}(?:,{PLAN_BEFORE_SHELL_COMPACT_STEP}){{{PLAN_BEFORE_SHELL_TYPED_STEPS - 1}}}"
)
PLAN_BEFORE_SHELL_MULTILINE_PLAN = re.compile(
    rf"\n  {PLAN_BEFORE_SHELL_COMPACT_STEP}(?:,\n  {PLAN_BEFORE_SHELL_COMPACT_STEP})*\n"
)
PARALLEL_SHELL_START = re.compile(r"const (results|rs|r) = await Promise\.all\(\[\n")
PARALLEL_SHELL_COMPUTED_START = re.compile(
    rf"const git = {PLAN_STRING};\nconst (\[bundles, examples\]) = await Promise\.all\(\[\n"
)
PARALLEL_SHELL_END = "\n]);"
PARALLEL_SHELL_DIRECT = "\nfor (const r of results) text(r.output);\n"
PARALLEL_SHELL_DIRECT_EOF = PARALLEL_SHELL_DIRECT.removesuffix("\n")
PARALLEL_SHELL_SHORT_LOOP = "\nfor (const x of r) text(x.output);\n"
PARALLEL_SHELL_SPACE_LOOP = " " + PARALLEL_SHELL_DIRECT[1:]
PARALLEL_SHELL_TEXT_LITERAL = rf"text\({JSON_STRING}\);"
PARALLEL_SHELL_TWO_DISPLAYS = re.compile(
    rf"\nfor \(const r of results\) \{{ text\(r\.output\); {PARALLEL_SHELL_TEXT_LITERAL} \}}\n"
)
PARALLEL_SHELL_TEMPLATE_CHAR = (
    r"""(?:[^`\\$\x00-\x1f\u2028\u2029]|\$(?!\{)|\\(?:[`$"\\/bfnrt]|u[0-9a-fA-F]{4}))"""
)
PARALLEL_SHELL_TEMPLATE_PREFIX = PARALLEL_SHELL_TEMPLATE_CHAR + "*"
PARALLEL_SHELL_TEMPLATE = re.compile(
    rf"\nfor \(const r of results\) \{{\n  text\(`{PARALLEL_SHELL_TEMPLATE_PREFIX}\$\{{r\.output\}}`\);\n\}}\n"
)
PARALLEL_SHELL_EXIT_DISPLAY = re.compile(
    rf"\nfor \(const r of results\) \{{ text\(r\.output\); text\(`{PARALLEL_SHELL_TEMPLATE_CHAR}+"
    rf"\$\{{r\.exit_code \?\? {PLAN_STRING}\}}{PARALLEL_SHELL_TEMPLATE_PREFIX}`\); \}}\n"
)
PARALLEL_SHELL_INDEX_DISPLAY = re.compile(
    rf" r\.forEach\(\(x,i\)=>\{{ text\(`{PARALLEL_SHELL_TEMPLATE_CHAR}+\$\{{i\+1\}}"
    rf"{PARALLEL_SHELL_TEMPLATE_CHAR}+\$\{{x\.output\}}`\); \}}\);\n"
)
PARALLEL_SHELL_TEMPLATE_REASON = (
    "shell_wrapper_dataflow_or_order_unproved: The parallel shell group has a template display. "
    "The receipt does not prove member outcomes or order."
)
PARALLEL_SHELL_SHORT_REASON = (
    "Parallel shell wrapper; the linked receipt has fewer display positions than the source layout. "
    "Member outcomes and order are unproved."
)
PARALLEL_SHELL_SEPARATOR = ",\n"
PARALLEL_SHELL_MIN_MEMBERS = 2
PARALLEL_SHELL_TRIO = 3
PARALLEL_SHELL_MAX_MEMBERS = 5
PARALLEL_SHELL_DISPLAY_MAX_MEMBERS = 4
PARALLEL_SHELL_COMPUTED_REFERENCES = 4
RUNNING_PARALLEL_QUOTED_MEMBERS = 4
RUNNING_PARALLEL_BARE_MIN_MEMBERS = 3
PARALLEL_SHELL_PLAN = re.compile(
    rf"const (p|plan) = await tools\.update_plan\(\{{plan:\[\n  {PLAN_BEFORE_SHELL_COMPACT_STEP}"
    rf"(?:,\n  {PLAN_BEFORE_SHELL_COMPACT_STEP})"
    rf"{{{PLAN_BEFORE_SHELL_MIN_STEPS - 1},{PLAN_BEFORE_SHELL_MAX_STEPS - 1}}}\n\]\}}\);\n"
)
SHELL_MEMBER_OPTIONS = (
    rf'(?P<quote>"?)workdir(?P=quote):'
    rf'(?P<directory>{JSON_STRING}),(?P=quote)yield_time_ms(?P=quote):(?P<yield_time>{UNSIGNED}),'
)
LITERAL_SHELL_MEMBER = rf'tools\.exec_command\(\{{cmd:(?P<command>{JSON_STRING}),{SHELL_MEMBER_OPTIONS}'
PARALLEL_SHELL_MEMBER = re.compile(
    rf'  {LITERAL_SHELL_MEMBER}(?P<max_quote>"?)max_output_tokens(?P=max_quote):(?P<tokens>{UNSIGNED})\}}\)'
)
PARALLEL_SHELL_COMPUTED_MEMBER = re.compile(
    rf"  tools\.exec_command\(\{{cmd:`(?:{PARALLEL_SHELL_TEMPLATE_PREFIX}\$\{{git\}})"
    rf"{{{PARALLEL_SHELL_COMPUTED_REFERENCES}}}{PARALLEL_SHELL_TEMPLATE_PREFIX}`,"
    rf"{SHELL_MEMBER_OPTIONS}max_output_tokens:(?P<tokens>{UNSIGNED})\}}\)"
)
PARALLEL_SHELL_COMPUTED_TAIL = re.compile(
    rf"\ntext\({PLAN_STRING}\+bundles\.output\+{PLAN_STRING}\+examples\.output\);\n"
)
PARALLEL_SHELL_COMPUTED_REASON = (
    "Parallel shell group with a computed command; the linked display does not establish command bytes, "
    "member outcomes, or order."
)
PATCH_THEN_SHELL_INPUT = re.compile(
    rf"{re.escape(ADD_INPUT_PREFIX)}(?P<patch>{JSON_STRING}){re.escape(ADD_INPUT_SUFFIX)}\n"
    rf"const r = await {LITERAL_SHELL_MEMBER}(?P=quote)max_output_tokens(?P=quote):(?P<tokens>{UNSIGNED})\}}\);"
    rf"\n{re.escape(PLAIN_PRINT.rstrip())}(?P<end>\n?)"
)
PARALLEL_SHELL_MIXED_KEYS = (("", ""), ('"', ""), ('"', ""))
PARALLEL_SHELL_DISPLAY_WS = r"[ \t\n]*"
PARALLEL_SHELL_FOREACH = re.compile(r"rs\.forEach\((?:r|\(r\))[ \t]*=>[ \t]*(.+)\);", re.DOTALL)
PARALLEL_SHELL_PROJECTION = re.compile(r"text\(JSON\.stringify\(\{([^{}]+)\}\)\)")
PARALLEL_SHELL_FIELDS = ("output", "exit_code", "wall_time_seconds", "session_id")
FIXED_MAP_TRIPLE = 3
FIXED_MAP_QUAD = 4
FIXED_MAP_STRING = rf"(?P<label>{JSON_STRING})"
FIXED_MAP_COMMAND = rf"(?P<cmd>{JSON_STRING})"
FIXED_MAP_WORKDIR = rf"(?P<workdir>{JSON_STRING})"
FIXED_MAP_YIELD = rf"yield_time_ms:(?P<yield_time>{UNSIGNED})"
FIXED_MAP_TOKENS = rf"max_output_tokens:(?P<tokens>{UNSIGNED})"
FIXED_MAP_LIMITS = rf"{FIXED_MAP_YIELD},{FIXED_MAP_TOKENS}"
FIXED_MAP_DIRECTORY = rf"workdir:{FIXED_MAP_WORKDIR}"
FIXED_MAP_OPTIONS = rf"{FIXED_MAP_DIRECTORY},{FIXED_MAP_LIMITS}"
FIXED_MAP_SPACE = r"[ \t\n]*"
FIXED_MAP_TEMPLATE_TEXT = r"""(?:[^`\\$]|\$(?!\{)|\\(?:["'\\/bfnrtv`$]|x[0-9a-fA-F]{2}|u[0-9a-fA-F]{4}))*"""


def fixed_map_template(*bindings, suffix=FIXED_MAP_TEMPLATE_TEXT):
    substitution = [re.escape("${" + binding + "}") for binding in bindings]
    return "`" + FIXED_MAP_TEMPLATE_TEXT.join(("", *substitution)) + suffix + "`"


def fixed_map_tail(array, result, callback, display, *, end="\n"):
    return re.compile(rf";\nconst {result} = await Promise\.all\({array}\.map\({callback}\)\);\n{display}{end}")


def fixed_map_return(parameters, options, label, output):
    space = FIXED_MAP_SPACE
    return (rf"async {parameters} => \{{{space}const r = await tools\.exec_command\("
            rf"\{{{options}\}}\);{space}return {fixed_map_template(label, output)};{space}\}}")


RUNNING_FIXED_MAP_PREFIX = rf"const (?P<array>{COMPOUND_BINDING}) = \[\n  "
RUNNING_FIXED_MAP_TAIL = fixed_map_tail(
    rf"(?P<map_array>{JS_IDENTIFIER})", rf"(?P<map_results>{COMPOUND_BINDING})",
    rf"async \(\[(?P<map_label>{COMPOUND_BINDING}),cmd\]\) => \{{\n"
    rf"  const (?P<map_shell>{COMPOUND_BINDING}) = await tools\.exec_command\(\{{cmd,{FIXED_MAP_OPTIONS}\}}\);\n"
    rf"  return `\$\{{(?P=map_label)\.toUpperCase\(\)\}}{PARALLEL_SHELL_TEMPLATE_PREFIX}"
    rf"\$\{{(?P=map_shell)\.output \|\| (?P<fallback>{JSON_STRING})\}}`;\n\}}",
    r"(?P=map_results)\.forEach\(text\);",
)

# Each form fixes the array size and all bindings. Only template text is opaque.
FIXED_MAP_FORMS = tuple((re.compile(prefix if receipt == "running" else re.escape(prefix)),
                         re.compile(row), count, tail, receipt, allow_missing_cached_tokens)
                        for prefix, row, count, tail, receipt, allow_missing_cached_tokens in (
    ("const cmds = [\n  ", rf"\[{FIXED_MAP_STRING}, \{{cmd:{FIXED_MAP_COMMAND},{FIXED_MAP_OPTIONS}\}}\]",
     FIXED_MAP_TRIPLE, fixed_map_tail(
         "cmds", "rs", r"async \(\[_, args\]\) => await tools\.exec_command\(args\)",
         rf"for \(let i=0;i<rs\.length;i\+\+\) \{{{FIXED_MAP_SPACE}"
         rf"text\({fixed_map_template('i+1', 'rs[i].output')}\);{FIXED_MAP_SPACE}\}}"),
      "per-row", False),
    ("const cmds = [\n  ", rf"\[{FIXED_MAP_STRING}, {FIXED_MAP_COMMAND}\]",
     FIXED_MAP_TRIPLE, fixed_map_tail(
         "cmds", "results", fixed_map_return(r"\(\[label,cmd\]\)", f"cmd,{FIXED_MAP_OPTIONS}", "label", "r.output"),
         r"results\.forEach\(text\);"),
      "per-row", False),
    ("const cmds = [\n  ", rf"\[{FIXED_MAP_STRING}, {FIXED_MAP_COMMAND}, {FIXED_MAP_WORKDIR}\]",
     FIXED_MAP_QUAD, fixed_map_tail(
         "cmds", "rs", fixed_map_return(r"\(\[name,cmd,workdir\]\)", f"cmd,workdir,{FIXED_MAP_LIMITS}", "name", "r.output"),
         r"rs\.forEach\(text\);"),
      "per-row", False),
    ("const cmds = [\n  ", rf"\[{FIXED_MAP_STRING}, {FIXED_MAP_COMMAND}\]",
     FIXED_MAP_QUAD, fixed_map_tail(
         "cmds", "rs", rf"async \(\[name, cmd\]\) => \[name, await tools\.exec_command\("
         rf"\{{cmd, {FIXED_MAP_DIRECTORY}, {FIXED_MAP_YIELD}, {FIXED_MAP_TOKENS}\}}\)\]",
         rf"for \(const \[name, r\] of rs\) \{{{FIXED_MAP_SPACE}"
         rf"text\({fixed_map_template('name', 'r.output')}\);{FIXED_MAP_SPACE}\}}"),
      "per-row", False),
     ("const cmds = [\n  ",
      rf'\{{cmd:{FIXED_MAP_COMMAND},"workdir":{FIXED_MAP_WORKDIR},'
      rf'"yield_time_ms":(?P<yield_time>{UNSIGNED}),"max_output_tokens":(?P<tokens>{UNSIGNED})\}}',
      PARALLEL_SHELL_MIN_MEMBERS, fixed_map_tail(
          "cmds", "results", r"c => tools\.exec_command\(c\)",
          r"for \(const r of results\) text\(r\.output\);"),
      "short", False),
     ("const cmds = [\n  ", rf"\[{FIXED_MAP_COMMAND}, {FIXED_MAP_WORKDIR}\]",
      PARALLEL_SHELL_MAX_MEMBERS, fixed_map_tail(
          "cmds", "rs", r"\(\[cmd, workdir\]\) => tools\.exec_command\("
          rf"\{{cmd, workdir, yield_time_ms: (?P<yield_time>{UNSIGNED}), max_output_tokens: (?P<tokens>{UNSIGNED})\}}\)",
          r"for \(let i = 0; i < rs\.length; i\+\+\) \{\n  "
          rf"text\({fixed_map_template('cmds[i][0]', 'rs[i].output', suffix='')}\);\n\}}", end=""),
      "short", True),
    *(("const files = [", FIXED_MAP_STRING, PARALLEL_SHELL_MAX_MEMBERS, fixed_map_tail(
        "files", "rs", rf"name => tools\.exec_command\(\{{\n[ \t]+cmd:{space}{fixed_map_template('name')},"
        rf"\n[ \t]+workdir:{space}{FIXED_MAP_WORKDIR},\n[ \t]+yield_time_ms:{space}(?P<yield_time>{UNSIGNED}),"
        rf"\n[ \t]+max_output_tokens:{space}(?P<tokens>{UNSIGNED})\n\}}\)",
        rf"rs\.forEach\(\(r,i\){space}=>{space}\{{{FIXED_MAP_SPACE}"
        rf"text\({fixed_map_template('files[i]', 'r.output')}\);{FIXED_MAP_SPACE}\}}\);"),
       "per-row", False) for space in (" ", "")),
    ("const names=[", FIXED_MAP_STRING, PARALLEL_SHELL_MAX_MEMBERS, fixed_map_tail(
        "names", "results", fixed_map_return(r"(?:\(n\)|n)", f"cmd:{fixed_map_template('n')},{FIXED_MAP_OPTIONS}",
                                            "n", "r.output.trim()"),
        rf"text\(results\.join\((?P<separator>{JSON_STRING})\)\);"),
      "joined", False),
    (RUNNING_FIXED_MAP_PREFIX, rf"\[{FIXED_MAP_STRING},{FIXED_MAP_COMMAND}\]",
     FIXED_MAP_QUAD, RUNNING_FIXED_MAP_TAIL, "running", False),
))
STANDALONE_DIAGNOSTIC_AGENT_VERSION = "0.144.1"
STANDALONE_CAPTURE = re.compile(
    r"const r = await tools\.(web__run|update_plan|apply_patch)\(([\s\S]*)\);([ \n])text\(r\);(\n?)"
)
STANDALONE_LITERAL = re.compile(PLAN_STRING)
STANDALONE_WEB_QUERY = rf"\{{q:{PLAN_STRING}\}}"
PARALLEL_SHELL_WEB_MEMBER = re.compile(
    rf"  tools\.web__run\(\{{search_query:\[{STANDALONE_WEB_QUERY}\],response_length:{PLAN_STRING}\}}\)"
)
PARALLEL_SHELL_WEB_TAIL = "\ntext(JSON.stringify(results));\n"
PARALLEL_SHELL_WEB_REASON = (
    "Mixed parallel shell/web group; the linked display does not establish a replay mapping "
    "for the second tool or a serial operation order."
)
STANDALONE_WEB_QUOTED_QUERY = rf'\{{"q":{PLAN_STRING}\}}'
STANDALONE_WEB_SEARCH = re.compile(
    rf"\{{search_query:\[(?P<entries>[\s\S]*)\],response_length:{PLAN_STRING}\}}"
)
STANDALONE_WEB_COMPACT = re.compile(
    rf"{STANDALONE_WEB_QUERY}(?P<pair>,(?:{STANDALONE_WEB_QUERY}|{STANDALONE_WEB_QUOTED_QUERY}))?"
)
STANDALONE_WEB_LINES = re.compile(rf"\n  {STANDALONE_WEB_QUERY}(?:,\n  {STANDALONE_WEB_QUERY})*\n")
STANDALONE_WEB_OPEN = re.compile(
    rf"\{{open:\[\{{ref_id:{PLAN_STRING}\}}\],response_length:{PLAN_STRING}\}}"
)
STANDALONE_PLAN_COMPACT = re.compile(
    rf"{PLAN_BEFORE_SHELL_COMPACT_STEP}(?:,{PLAN_BEFORE_SHELL_COMPACT_STEP}){{{PLAN_BEFORE_SHELL_MIN_STEPS - 1}}}"
)
WEB_INLINE_QUERY_COUNTS = {1, 2}
WEB_NEXT_LINE_QUERY_COUNTS = {1, 3}
MIXED_PLAN_ENTRY_COUNT = 3
MIXED_PLAN_START = (
    rf"tools\.update_plan\(\{{explanation:{PLAN_STRING},plan:\[\n  {PLAN_BEFORE_SHELL_COMPACT_STEP}"
)
MIXED_PLAN_CALL = (
    rf"{MIXED_PLAN_START}"
    rf"(?:,\n  {PLAN_BEFORE_SHELL_COMPACT_STEP}){{{MIXED_PLAN_ENTRY_COUNT - 1}}}\n\]\}}\)"
)
MIXED_PLAN_STATEMENT = rf"const p = await {MIXED_PLAN_CALL};\n"
MIXED_PATCH_DECLARATION = rf"{re.escape(ADD_INPUT_PREFIX)}(?P<patch>{PLAN_STRING});\n"
MIXED_PATCH_DISPLAY = re.escape(ADD_INPUT_SUFFIX.removeprefix(";\n"))
MIXED_PLAN_PATCH_INPUT = re.compile(
    rf"{MIXED_PLAN_STATEMENT}(?P<before>text\(p\);\n)?{MIXED_PATCH_DECLARATION}"
    rf"(?P<after>text\(p\);\n)?{MIXED_PATCH_DISPLAY}(?P<end>\n?)"
)
MIXED_SHELL_STATEMENT = (
    rf'const (?P<shell_binding>r|m|prep) = await tools\.exec_command\(\{{cmd:(?P<cmd>{JSON_STRING}),'
    rf'"workdir":(?P<workdir>{JSON_STRING}),"yield_time_ms":(?P<yield_time>{UNSIGNED}),'
    rf'"max_output_tokens":(?P<tokens>{UNSIGNED})\}}\);\ntext\((?P=shell_binding)\.output\);\n'
)
MIXED_SHELL_PATCH_INPUT = re.compile(rf"{MIXED_SHELL_STATEMENT}{MIXED_PATCH_DECLARATION}{MIXED_PATCH_DISPLAY}\n")
MIXED_RELATIVE_PATCH_INPUT = re.compile(
    rf"{MIXED_PLAN_STATEMENT}{MIXED_PATCH_DECLARATION}{MIXED_PATCH_DISPLAY}\n{MIXED_SHELL_STATEMENT}"
)
MIXED_SHELL_PLAN_INPUT = re.compile(rf"{MIXED_SHELL_STATEMENT}{MIXED_PLAN_STATEMENT}text\(p\);\n")
MIXED_PATCH_REJECTION = ("patch_effect_not_statically_bounded: "
                         "The mixed request has no supported bounded patch mapping.")
MIXED_SHELL_PLAN_REASON = ("plan_or_mixed_plan_nonconsumption_not_reviewed: "
                           "The mixed shell and plan output-only layout is unsupported.")

COMPOUND_PLAN_PREFIX = (
    rf"(?P<plan>const (?P<plan_binding>{COMPOUND_BINDING}) = await {MIXED_PLAN_START}"
    rf"(?:,\n  {PLAN_BEFORE_SHELL_COMPACT_STEP}){{{PLAN_BEFORE_SHELL_TYPED_STEPS - 1}}}\n\]\}}\);\n)"
)
COMPOUND_SHELL_MEMBER = rf"{LITERAL_SHELL_MEMBER}(?P=quote)max_output_tokens(?P=quote):(?P<tokens>{UNSIGNED})\}}\)"
COMPOUND_SHELL_AWAIT = rf"const (?P<shell_binding>{COMPOUND_BINDING}) = await {COMPOUND_SHELL_MEMBER};\n"
COMPOUND_SHELL_OUTPUT = r"text\((?P=shell_binding)\.output\);"
COMPLETED_PATCH_SHELL_INPUT = re.compile(
    rf"const (?P<patch_binding>{COMPOUND_BINDING}) = (?P<patch>{JSON_STRING});\n"
    rf"text\(await tools\.apply_patch\((?P=patch_binding)\)\);\n"
    rf"{COMPOUND_SHELL_AWAIT}{COMPOUND_SHELL_OUTPUT}\n"
)
DEFERRED_SHELL_PLAN_INPUT = re.compile(
    rf"{COMPOUND_SHELL_AWAIT}(?P<plan>const (?P<plan_binding>{COMPOUND_BINDING}) = await {MIXED_PLAN_CALL};\n)"
    rf"{COMPOUND_SHELL_OUTPUT} text\((?P=plan_binding)\);"
)
COMPOUND_OBSERVER_INPUT = re.compile(
    rf"{COMPOUND_PLAN_PREFIX}{COMPOUND_SHELL_AWAIT}{COMPOUND_SHELL_OUTPUT}\n"
    rf'if \((?P=shell_binding)\.session_id\) text\(\(await tools\.write_stdin\('
    rf'\{{session_id:(?P=shell_binding)\.session_id,chars:"",yield_time_ms:(?P<observer_yield>{UNSIGNED}),'
    rf'max_output_tokens:(?P<observer_tokens>{UNSIGNED})\}}\)\)\.output\);(?P<end>\n?)'
)
COMPOUND_OBSERVER_REASON = ("inner_control_or_result_flow_not_bounded: "
                            "The receipt does not establish the local observer result or inner shell exit.")
COMPOUND_PARALLEL_INPUT = re.compile(
    rf"const (?P<group>{COMPOUND_BINDING}) = await Promise\.all\(\[\n"
    rf"(?P<plan>  tools\.update_plan\(\{{plan:\[\n    {PLAN_BEFORE_SHELL_COMPACT_STEP}"
    rf"(?:,\n    {PLAN_BEFORE_SHELL_COMPACT_STEP}){{{PLAN_BEFORE_SHELL_TYPED_STEPS - 1}}}\n  \]\}}\)),\n"
    rf"  {COMPOUND_SHELL_MEMBER}\n\]\);\n"
    rf"for \(const (?P<member>{COMPOUND_BINDING}) of (?P=group)\) text\((?P=member)\.output \?\? (?P=member)\);\n"
)
COMPOUND_PROJECTION_INPUT = re.compile(
    rf"{COMPOUND_PLAN_PREFIX}{COMPOUND_SHELL_AWAIT}"
    rf"(?:(?P<typed>text\(JSON\.stringify\((?P=shell_binding)\)\);)"
    rf"|text\((?P=plan_binding)\.output\);\n{COMPOUND_SHELL_OUTPUT}\n)"
)

# Match the framing of the source regex literal as text.
STATE_FILTER_LITERAL = (
    r"/[A-Za-z]{5}\|[A-Za-z]{5}\|[A-Za-z]{5}\|[A-Za-z]{3}\|"
    r"[A-Za-z]{5}\|[A-Za-z]{6}\|[A-Za-z]{6}\|[A-Za-z]{4}/i"
)
STATE_FILTER_INPUT = re.compile(
    rf"const (?P<selected>{COMPOUND_BINDING}) = (?P<receiver>{COMPOUND_BINDING})\.filter\("
    rf"(?P<item>{COMPOUND_BINDING}) => {STATE_FILTER_LITERAL}\.test\("
    rf"(?P=item)\.{JS_IDENTIFIER}\+(?P<join>{JSON_STRING})\+(?P=item)\.{JS_IDENTIFIER}\)\);\n"
    r"text\((?P=selected)\);\n"
)
GUARDED_PATCH_LITERAL = r"/\^\([A-Za-z]{6}" + re.escape(r"\[[^\r\n]*\])(?:\r?\n)?$/")
GUARDED_PATCH_INPUT = re.compile(
    rf"const r = await {COMPOUND_SHELL_MEMBER};\n"
    rf"const (?P<capture>{COMPOUND_BINDING}) = r\.output\.match\({GUARDED_PATCH_LITERAL}\);\n"
    rf"if \(!(?P=capture)\) \{{\n  text\((?P<guard_text>{JSON_STRING})\);\n  exit\(\);\n\}}\n"
    rf"const (?P<data>{COMPOUND_BINDING}) = `{FIXED_MAP_TEMPLATE_TEXT}"
    rf"\$\{{(?P=capture)\[1\]\}}{FIXED_MAP_TEMPLATE_TEXT}`;\n"
    rf"const (?P<reply>{COMPOUND_BINDING}) = await tools\.apply_patch\((?P=data)\);\n"
    r'text\(typeof (?P=reply) === "string" \? (?P=reply) : JSON\.stringify\((?P=reply)\)\);\n'
)

# ATIF renders text items as Python literals. Decode only the structured display.
REPR_ESCAPE = r"""\\(?:[\\'"nrt]|x[0-9a-f]{2}|u[0-9a-f]{4}|U00(?:0[1-9a-f]|10)[0-9a-f]{4})"""
REPR_PLAIN = r"[^{}\\\x00-\x1f\x7f]*"
REPR_TEXT = "(?:" + "|".join(
    rf"{quote}{plain}(?:{REPR_ESCAPE}{plain})*{quote}"
    for quote in ("'", '"') for plain in (REPR_PLAIN.format(quote),)
) + ")"
TEXT_ITEM = r"\{'type': 'input_text', 'text': "
WRAPPER_HEADER = re.compile(rf"\[{TEXT_ITEM}'{COMPLETION_HEADER}'\}}, ")
COMPLETED_COMPOUND_HEADER = re.compile(
    rf"\[{TEXT_ITEM}'Script completed\\nWall time [0-9]\.[0-9] seconds\\nOutput:\\n'\}}, "
)
FAILED_WRAPPER_HEADER = re.compile(
    rf"\[{TEXT_ITEM}'Script failed\\nWall time [0-9]\.[0-9] seconds\\nOutput:\\n'\}}, "
)
FAILED_WRAPPER_REJECTION = ("receipt_does_not_establish_effect_or_nondispatch: "
                            "The receipt does not prove effects or nondispatch.")
RUNNING_WRAPPER_HEADER = r"Script running with cell ID {cell}\nWall time [1-9][0-9]\.[0-9] seconds\nOutput:\n"
RUNNING_WRAPPER_RECEIPT = re.compile(RUNNING_WRAPPER_HEADER.format(cell="[1-9][0-9]?"))
RUNNING_COMPOUND_HEADER = RUNNING_WRAPPER_HEADER.format(cell="[1-9]")
RUNNING_PARALLEL_RECEIPT = re.compile(RUNNING_COMPOUND_HEADER)
RUNNING_FIXED_MAP_RECEIPT = re.compile(
    r"Script running with cell ID [1-9]\nWall time [0-9]{2}\.[0-9] seconds\nOutput:\n"
)
RUNNING_PATCH_SHELL_HEADER = RUNNING_COMPOUND_HEADER.replace(r"\n", r"\\n")
RUNNING_PATCH_SHELL_RECEIPT = re.compile(
    rf"\[{TEXT_ITEM}'{RUNNING_PATCH_SHELL_HEADER}'\}}, {TEXT_ITEM}'\{{\}}'\}}\]"
)
RUNNING_COMPOUND_REASON = (
    "foreground_chain_semantics_unproved: The outer cell is still running. The foreground chain is not proved."
)
RUNNING_FANOUT_REASON = (
    "foreground_chain_semantics_unproved: The literal parallel shell group has a running outer cell. "
    "The foreground chain is not proved."
)
WRAPPER_RESULT = re.compile(
    rf"{TEXT_ITEM}({REPR_TEXT})\}}(, {TEXT_ITEM}(?P<second>{REPR_TEXT})\}})?\]"
)
OPAQUE_SINGLE_QUOTED_PLAIN = r"[^'\\\x00-\x1f\x7f]*"
STATE_FILTER_RESULT = re.compile(
    rf"""{TEXT_ITEM}(?P<quote>['"])(?:(?!(?P=quote))[^\\\x00-\x1f\x7f]|{REPR_ESCAPE})+(?P=quote)\}}\]"""
)
GUARDED_PATCH_RESULT = re.compile(rf"{TEXT_ITEM}'\{{\}}'\}}\]")
COMPLETED_PATCH_SHELL_RESULT = re.compile(
    rf"{TEXT_ITEM}'\{{\}}'\}}, "
    rf"{TEXT_ITEM}'(?!'){OPAQUE_SINGLE_QUOTED_PLAIN}(?:{REPR_ESCAPE}{OPAQUE_SINGLE_QUOTED_PLAIN})*'\}}\]"
)
PARALLEL_SHELL_RECEIPT_ITEM = re.compile(rf"{TEXT_ITEM}(?P<text>{REPR_TEXT})\}}(?P<end>, |\])")
INVALID_WRAPPER_RECEIPT = "invalid wrapper completion envelope"
INVALID_WRAPPER_OPTION = "unknown or duplicate wrapper option"
FINAL_SHELL_PLAN_HEADER = re.compile(
    rf"\[{TEXT_ITEM}'Script completed\\nWall time [0-9]+\.[0-9] seconds\\nOutput:\\n'\}}, "
)
FINAL_SHELL_PLAN_DISPLAY = re.compile(
    r'\{\n  "r": \{\n'
    rf'    "chunk_id": {JSON_STRING},\n'
    rf'    "wall_time_seconds": {UNSIGNED}\.[0-9]+,\n'
    r'    "exit_code": 0,\n'
    rf'    "original_token_count": {UNSIGNED},\n'
    rf'    "output": {JSON_STRING}\n'
    r'  \},\n  "plan": \{\}\n\}'
)
TERMINAL_WALL_NUMBER = rf"{UNSIGNED}(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?"
PLAN_BEFORE_SHELL_DISPLAY = re.compile(
    r'\{\n  "plan": \{\},\n  "r": \{\n'
    rf'    "chunk_id": {JSON_STRING},\n'
    rf'    "wall_time_seconds": {TERMINAL_WALL_NUMBER},\n'
    rf'    "exit_code": -?{UNSIGNED},\n'
    rf'    "original_token_count": {UNSIGNED},\n'
    rf'    "output": {JSON_STRING}\n'
    r'  \}\n\}'
)
PLAN_BEFORE_SHELL_DIRECT_DISPLAY = re.compile(
    rf'\{{"chunk_id":{JSON_STRING},"wall_time_seconds":{TERMINAL_WALL_NUMBER},'
    rf'"exit_code":-?{UNSIGNED},"original_token_count":{UNSIGNED},"output":{JSON_STRING}\}}'
)
COMPOUND_LIVE_DISPLAY = re.compile(
    rf'\{{"chunk_id":{JSON_STRING},"wall_time_seconds":{TERMINAL_WALL_NUMBER},'
    rf'"session_id":{UNSIGNED},"original_token_count":{UNSIGNED},"output":{JSON_STRING}\}}'
)
PARALLEL_SHELL_ARRAY_DISPLAY = re.compile(
    rf"\[(?:{PLAN_BEFORE_SHELL_DIRECT_DISPLAY.pattern},){{1,{PARALLEL_SHELL_MAX_MEMBERS - 1}}}"
    rf"{PLAN_BEFORE_SHELL_DIRECT_DISPLAY.pattern}\]"
)
PARALLEL_SHELL_WEB_DISPLAY = re.compile(rf"\[({PLAN_BEFORE_SHELL_DIRECT_DISPLAY.pattern}),{JSON_STRING}\]")
# Allow up to four rendered characters per captured byte plus the envelope.
MAX_WRAPPER_RECEIPT_CHARS = MAX_WRAPPER_REQUEST_BYTES * len(r"\x00") + MAX_COMPLETION_RECEIPT_CHARS

IMAGE_AGENT_VERSION = "0.144.1"
IMAGE_DISPLAY = r'(?P<join>[ \n])image\((?P=binding)\.image_url\);'
IMAGE_INPUT = re.compile(
    r'const (?P<binding>r|img|a|b|im) = await tools\.view_image\(\{path:"(?P<path>[^"\\\x00-\x1f\u2028\u2029]+)",'
    r'(?P<comma> ?)detail:"(?P<detail>original|high)"\}\);' + IMAGE_DISPLAY + r'(?P<end>\n?)'
)
IMAGE_LAYOUTS = {
    ("r", " ", " ", "\n"),
    ("r", " ", "\n", "\n"),
    ("r", "", " ", "\n"),
    ("r", "", "\n", "\n"),
    ("r", "", "\n", ""),
    *((binding, "", "\n", "\n") for binding in ("img", "a", "b", "im")),
}
IMAGE_HEADER = re.compile(rf"\[{TEXT_ITEM}'Script completed\\nWall time [0-9]+\.[0-9] seconds\\nOutput:\\n'\}}, ")
IMAGE_RESULT = re.compile(
    r"\{'type': 'input_image', 'image_url': 'data:image/(?:png|jpeg);base64,"
    r"(?P<body>[A-Za-z0-9+/]+={0,2})', 'detail': 'high'\}\]"
)
BASE64_GROUP_CHARS = len("AAAA")
SHELL_IMAGE_PREFIX = (
    rf'(?P<shell>const r = await tools\.exec_command\(\{{cmd:{JSON_STRING},(?P<quote>"?)'
    rf'workdir(?P=quote):{JSON_STRING},(?P=quote)yield_time_ms(?P=quote):{UNSIGNED},'
    rf'(?P=quote)max_output_tokens(?P=quote):{UNSIGNED}\}}\);)'
    r'(?:(?P<separator>[ \n])text\(r\.output\);)?\n'
    r'const (?P<binding>img|im) = await tools\.view_image\('
)
SHELL_IMAGE_START = re.compile(SHELL_IMAGE_PREFIX)
SHELL_IMAGE_INPUT = re.compile(
    SHELL_IMAGE_PREFIX + rf'\{{path:(?P<path>{PLAN_STRING}),'
    r'detail:"(?P<detail>original|high)"\}\);' + IMAGE_DISPLAY + r'\n'
)
# The value is the required shell display: absent, nonempty, or empty.
SHELL_IMAGE_LAYOUTS = {
    ('"', None, "img", "high", "\n"): None,
    ("", " ", "img", "original", " "): True,
    ('"', "\n", "img", "original", "\n"): True,
    ('"', "\n", "im", "original", "\n"): False,
}
SHELL_IMAGE_RESULT = re.compile(
    rf"(?:{TEXT_ITEM}(?P<text>{REPR_TEXT})\}}, )?"
    rf"\{{'type': 'input_image', 'image_url': {REPR_TEXT}, 'detail': 'high'\}}\]"
)
MAPPED_IMAGE_EXPANDED_PATHS = 8
MAPPED_IMAGE_COMPACT_PATHS = 4
MAPPED_IMAGE_EACH_NAMES = 11
MAPPED_IMAGE_AFFIXED_FILES = 5
MAPPED_IMAGE_INPUTS = tuple(re.compile(re.escape(prefix) + array + suffix) for prefix, array, suffix in (
    ("const paths = ", rf"(\[\n  {PLAN_STRING}(?:,\n  {PLAN_STRING}){{{MAPPED_IMAGE_EXPANDED_PATHS - 1}}}\n\])",
     re.escape(';\nconst rs = await Promise.all(paths.map(path => tools.view_image({path, detail:"high"})));\n'
               'for (let i=0;i<rs.length;i++) {\n  text(paths[i]);\n  image(rs[i].image_url);\n}')),
    ("const paths=", rf"(\[\n  {PLAN_STRING}(?:,\n  {PLAN_STRING}){{{MAPPED_IMAGE_COMPACT_PATHS - 1}}}\n\])",
     re.escape(';\nconst rs=await Promise.all(paths.map(p=>tools.view_image({path:p,detail:"high"})));\n'
               'for(let i=0;i<rs.length;i++){text(paths[i]); image(rs[i].image_url);}\n')),
    ("const names = ", rf"(\[{PLAN_STRING}(?:,{PLAN_STRING}){{{MAPPED_IMAGE_EACH_NAMES - 1}}}\])",
     re.escape(';\nconst rs = await Promise.all(names.map(name => tools.view_image({path:')
     + rf"(?P<base>{PLAN_STRING})"
     + re.escape('+name,detail:"high"})));\nrs.forEach((r,i)=>{ text(names[i]); image(r.image_url); });\n')),
    ("const files = ", rf"(\[{PLAN_STRING}(?:,{PLAN_STRING}){{{MAPPED_IMAGE_AFFIXED_FILES - 1}}}\])",
     re.escape(';\nconst rs = await Promise.all(files.map(path => tools.view_image({path:')
     + rf"(?P<base>{PLAN_STRING})"
     + re.escape('+path,detail:"high"})));\nfor (let i=0;i<rs.length;i++) { text(')
     + rf"(?P<prefix>{PLAN_STRING})\+files\[i\]\+(?P<suffix>{PLAN_STRING})"
     + re.escape('); image(rs[i].image_url); }\n')),
))
MAPPED_IMAGE_HEADER = re.compile(
    rf"\[{TEXT_ITEM}'Script completed\\nWall time [0-9]\.[0-9] seconds\\nOutput:\\n'\}}, "
)
MAPPED_IMAGE_PAIR = re.compile(
    rf"{TEXT_ITEM}(?P<label>{REPR_TEXT})\}}, "
    rf"\{{'type': 'input_image', 'image_url': (?P<image>{REPR_TEXT}), 'detail': 'high'\}}(?P<end>, |\])"
)


class Unsupported(ValueError):
    pass


class UnknownWrapperOption(Unsupported):
    pass


def require(condition, reason):
    if not condition:
        raise Unsupported(reason)


def unique_fields(pairs):
    fields = dict(pairs)
    require(len(fields) == len(pairs), "duplicate JSON field")
    return fields


DECODER = json.JSONDecoder(object_pairs_hook=unique_fields)
TERMINAL_RESULT_DECODER = json.JSONDecoder(object_pairs_hook=unique_fields, parse_float=Decimal)
MAX_TERMINAL_WALL_TIME = Decimal.from_float(sys.float_info.max)


def json_object(line, decoder=DECODER):
    value = decoder.decode(line)
    require(isinstance(value, dict), "expected a JSON object")
    return value


def load_json(path, decoder=DECODER):
    try:
        return json_object(path.read_text(encoding="utf-8"), decoder)
    except (ValueError, OSError, InvalidOperation):
        raise Unsupported(f"{path.name}: absent, unreadable or invalid JSON") from None


def timestamp(value):
    parts = UTC.fullmatch(value) if isinstance(value, str) else None
    require(parts, "missing or invalid UTC timestamp")
    second, fraction = parts.groups()
    try:
        time = datetime.fromisoformat(second)
    except ValueError:
        raise Unsupported("invalid UTC timestamp") from None
    delta = time - datetime.min
    nanos = (delta.days * SECONDS_PER_DAY + delta.seconds) * NANOSECONDS_PER_SECOND
    nanos += int((fraction or "").ljust(NANOSECOND_DIGITS, "0"))
    return second + ("." + fraction if fraction else "") + "Z", nanos


def job_time(result, field):
    value = result.get(field)
    message = f"run result has missing or invalid {field}"
    require(isinstance(value, str) and JOB_TIME.fullmatch(value), message)
    if value.endswith("Z"):
        value = value.removesuffix("Z") + "+00:00"
    try:
        return datetime.fromisoformat(value)
    except ValueError:
        raise Unsupported(message) from None


def check_job_counts(result, directory_count):
    total = result.get("n_total_trials")
    require(type(total) is int and total == directory_count, "trial directory count differs from run result")
    stats = result.get("stats")
    require(isinstance(stats, dict), "run result has no trial counts")
    # Harbor counts every terminal result as completed. Errors are a subset.
    completed = [stats[key] for key in ("n_completed_trials", "n_trials") if key in stats]
    require(completed and all(type(count) is int and count == total for count in completed),
            "completed trial count differs from run total")
    for key in ("n_pending_trials", "n_running_trials"):
        count = stats.get(key, 0)
        require(type(count) is int and count == 0, f"unfinished trial count in {key}")
    for key in ("n_errored_trials", "n_errors", "n_cancelled_trials"):
        count = stats.get(key, 0)
        require(type(count) is int and 0 <= count <= total, f"invalid trial count in {key}")
    require(not {"n_errored_trials", "n_errors"} <= stats.keys() or stats["n_errored_trials"] == stats["n_errors"],
            "errored trial counts differ")


def digest(data):
    return hashlib.sha256(data).hexdigest()


ENCODER = json.JSONEncoder(ensure_ascii=False, allow_nan=False, separators=(",", ":"))


def encoded(data):
    return (ENCODER.encode(data) + "\n").encode("utf-8")


def recorded_grades(result):
    verifier = result.get("verifier_result")
    if verifier is None:
        return {}
    require(isinstance(verifier, dict), "invalid verifier result")
    rewards = verifier.get("rewards")
    if rewards is None:
        return {}
    require(isinstance(rewards, dict), "invalid verifier rewards")
    grades = {}
    for field in ("score", "reward"):
        if field in rewards:
            value = rewards[field]
            require(type(value) in {int, Decimal}, f"invalid verifier {field}")
            try:
                rounded = float(value)
            except OverflowError:
                raise Unsupported(f"invalid verifier {field}") from None
            require(math.isfinite(rounded), f"invalid verifier {field}")
            require(value == 0 or rounded != 0, f"verifier {field} is too small")
            grades[field] = rounded
    return grades


def go_json_size(value):
    # Go's json.Marshal escapes these five code points even inside strings.
    return sum(len(chunk.encode()) + sum(chunk.count(character) * extra for character, extra in GO_JSON_ESCAPES.items())
               for chunk in ENCODER.iterencode(value))


def canonical_plan_time(value):
    second, dot, fraction = value[:-1].partition(".")
    fraction = fraction.rstrip("0")
    return second + (dot + fraction if fraction else "") + "Z"


def staged_call_size(record, sequence, call_id, target):
    call = dict(sequence=sequence, tool_call_id=call_id, start_offset=0)
    if record["operation_class"] == "read":
        call.update(operation="ReadFile", path=record["path"])
        if "first_line" in record:
            call.update(operation="ReadLines", first_line=record["first_line"], max_lines=record["max_lines"])
    elif record["operation_class"] == "edit":
        edit = record["edit"]
        if edit["old_string"]:
            call.update(operation="Edit", path=record["path"], edit=edit)
        else:
            call.update(operation="WriteFile", path=record["path"],
                        body=b64encode(edit["new_string"].encode()).decode("ascii"))
    elif record["operation_class"] == "add":
        call.update(operation="AddFile", path=record["path"])
        if record["stdin"]:
            call["body"] = b64encode(record["stdin"].encode()).decode("ascii")
    elif record["operation_class"] == "update":
        call.update(operation="UpdateFile", path=record["path"], update=record["update"])
    elif record["operation_class"] in {"wrapper", "foreground_wrapper"}:
        call.update(operation="Wrapper", wrapper=record["wrapper"])
        if record["operation_class"] == "foreground_wrapper":
            call["foreground"] = True
        if "covered_observer" in record:
            observer = record["covered_observer"]
            call["covered_observer"] = dict(observer, step_target_at=canonical_plan_time(observer["step_target_at"]))
    else:
        call.update(operation="Exec", workdir=record["workdir"], script=record["command"])
        if "stdout_spill" in record:
            call["stdout_spill"] = record["stdout_spill"]
    if target is not None:
        call["step_target_at"] = canonical_plan_time(target[0])
    for field in ("harbor_output", "harbor_tool_error", "exit_code"):
        if field in record:
            call[field] = record[field]
    return go_json_size(call)


def staged_plan_size(run, occurrence, package, grades, schedule, count, call_bytes):
    evaluation = dict(status="succeeded" if grades else "unavailable", duration=0)
    # Python and Go use different shortest float spellings. Reserve the maximum
    # finite float64 spelling per recorded grade instead of encoding it twice.
    max_grade_bytes = len("-0.0000010000000000000002")
    evaluation.update(dict.fromkeys(grades, 0))
    # A checked export can also be replayed with comparisons disabled.
    plan = dict(calls=[] if count else None, final_wait=0, source_run_id=run,
                source_task_id=occurrence, origin_type="harbor", skip_response_check=True,
                atif=schedule, evaluation=evaluation)
    if package is not None:
        plan["task_package_digest"] = package
    return go_json_size(plan) + len(grades) * (max_grade_bytes - len("0")) + call_bytes + max(0, count - 1)


def encoded_origin_size(anchor):
    if anchor is None:
        return 0
    return len(',"source_at":""') + len(canonical_plan_time(anchor[0]))


def atif_calls(path, started, completed, response_check, agent_info):
    document = load_json(path)
    thread, steps = document.get("session_id"), document.get("steps")
    require(document.get("schema_version") == "ATIF-v1.7" and isinstance(thread, str) and thread.strip()
            and isinstance(steps, list), "trajectory.json: invalid format or session ID")
    groups, requests, results = [], {}, {}
    agent_name = agent_info["name"]
    atif_agent = document.get("agent")
    atif_version = atif_agent.get("version") if isinstance(atif_agent, dict) else None
    atif_agent_matches = atif_agent is None or isinstance(atif_agent, dict) and atif_agent.get("name") == agent_name
    harbor_version = agent_info.get("version")
    image_version_matches = atif_version == IMAGE_AGENT_VERSION == harbor_version
    standalone_source_matches = (
        agent_name == "codex" and atif_version == STANDALONE_DIAGNOSTIC_AGENT_VERSION == harbor_version
        and atif_agent.get("name") == agent_name)
    update_source_matches = (agent_name == "codex" and atif_version == UPDATE_AGENT_VERSION == harbor_version
                             and atif_agent.get("name") == "codex")
    plan_before_shell_source_matches = (
        agent_name == "codex" and atif_version == PLAN_BEFORE_SHELL_AGENT_VERSION == harbor_version
        and atif_agent.get("name") == agent_name)
    local_observer_source_matches = (
        agent_name == "codex" and atif_version == LOCAL_OBSERVER_AGENT_VERSION == harbor_version
        and atif_agent.get("name") == agent_name)
    parallel_shell_source_matches = (
        agent_name == "codex" and atif_version == PARALLEL_SHELL_AGENT_VERSION == harbor_version
        and atif_agent_matches)
    typed_live_pty_source_matches = (
        agent_name == "codex" and atif_version == TYPED_LIVE_PTY_AGENT_VERSION == harbor_version
        and atif_agent.get("name") == agent_name)
    running_compound_source_matches = (
        agent_name == "codex" and atif_version == RUNNING_COMPOUND_AGENT_VERSION == harbor_version
        and atif_agent_matches)
    prelude = agent_name == "codex"
    for index, step in enumerate(steps):
        require(isinstance(step, dict), "trajectory.json: invalid step")
        target = None if step.get("timestamp") is None else timestamp(step["timestamp"])
        # Keep unknown or operational fields subject to the normal phase checks.
        prelude = (
            prelude and step.get("source") in ("system", "user") and isinstance(step.get("message"), str)
            and step.keys() <= {"step_id", "source", "message", "timestamp", "tool_calls", "observation", "extra"}
            and ("step_id" not in step or type(step["step_id"]) is int)
            and step.get("tool_calls", []) == [] and step.get("observation") is None
            and step.get("extra", {}) == {}
        )
        if prelude:
            continue
        require(target is None or (target[1] <= completed[1] and (started is None or started[1] <= target[1])),
                "trajectory.json: step timestamp is outside agent phase")
        calls = step.get("tool_calls", [])
        require(isinstance(calls, list), "trajectory.json: invalid tool_calls")
        for call in calls:
            call_id = call.get("tool_call_id") if isinstance(call, dict) else None
            require(isinstance(call_id, str) and CALL_ID.fullmatch(call_id), "trajectory.json: invalid call ID")
            require(call_id not in requests, f"call {call_id}: duplicate tool request")
            requests[call_id] = index
        groups.append((target, calls, step))
        observation = step.get("observation")
        if observation is None:
            continue
        require(isinstance(observation, dict) and isinstance(observation.get("results"), list),
                "trajectory.json: invalid observation results")
        for result in observation["results"]:
            call_id = result.get("source_call_id") if isinstance(result, dict) else None
            require(isinstance(call_id, str) and CALL_ID.fullmatch(call_id), "trajectory.json: invalid source_call_id")
            require(call_id not in results, f"call {call_id}: duplicate observation")
            results[call_id] = (index, result)
    for call_id, (index, _) in results.items():
        require(call_id in requests, f"call {call_id}: observation has no request")
        require(requests[call_id] == index, f"call {call_id}: observation links to a different step")

    # Use request order before any call is omitted.
    final_request = next(reversed(requests), None)
    final_shell_request = final_request if final_request is not None and agent_name == "codex" and all(
        operation_free_step(step) for step in steps[requests[final_request] + 1:]
    ) else None
    live, producers, polls, plain_requests, mixed_requests, local_requests = (
        codex_shell_refs(groups, results, local_observer_source_matches, plan_before_shell_source_matches,
                         response_check)
        if agent_name == "codex" else ({}, {}, {}, set(), set(), {}))
    covered = None
    observer_at = None
    plain = None
    pid_writers = {}
    unresolved_polls = {}
    records = []
    for index, (target, calls, step) in enumerate(groups):
        first_id = calls[0]["tool_call_id"] if calls else None
        after_foreground = covered is not None and first_id != covered
        is_covered = covered is not None and first_id == covered
        checked_step = after_foreground or (
            not is_covered and first_id not in plain_requests and not response_check and bool(plain_requests))
        metadata_error = ("unproved metadata after foreground observer" if after_foreground else
                          "unproved metadata in a plain foreground occurrence")
        details = check_foreground_tail_step(
            step, calls, index + len(steps) - len(groups) + 1, metadata_error) if checked_step else {}
        for call in calls:
            call_id = call["tool_call_id"]
            if call_id == covered:
                continue
            if call_id in details:
                evidence = details[call_id]
                require(isinstance(evidence, dict) and evidence.keys() <= {"raw_arguments", "status"}
                        and isinstance(evidence.get("raw_arguments", ""), str)
                        and evidence.get("status", "completed") == "completed",
                        f"call {call_id}: {metadata_error}")
            if call_id in unresolved_polls:
                raise Unsupported(f"call {unresolved_polls[call_id]}: unresolved shell session use at call {call_id}")
            if call_id in live:
                check_following_target(call_id, target, observer_at)
                record, later_poll = foreground_pair(groups, index, call_id, results, live[call_id], producers, polls)
                require(atif_version == FOREGROUND_PAIR_AGENT_VERSION == harbor_version,
                        f"call {call_id}: foreground pair requires matching ATIF and Harbor agent version "
                        f"{FOREGROUND_PAIR_AGENT_VERSION}")
                require(not response_check, f"call {call_id}: missing wrapper response comparison evidence; "
                        "use --drop-response-check")
                if later_poll is not None:
                    unresolved_polls[later_poll] = call_id
                covered = record["covered_observer"]["tool_call_id"]
                observer_at = groups[index + 1][0][1]
                if mixed_requests:
                    check_pid_reference(pid_writers, call_id, record, False)
                records.append((record, call_id, target))
                continue
            name = call.get("function_name")
            if plain is not None and name == "wait":
                raise Unsupported(f"call {plain}: UNPROVEN_WAIT; unresolved outer cell use at call {call_id}")
            if plain is not None and name == "exec":
                arguments = call.get("arguments")
                script = arguments.get("input") if isinstance(arguments, dict) else None
                if isinstance(script, str) and POSSIBLE_INNER_CONTROL.match(script):
                    raise Unsupported(f"call {plain}: UNPROVEN_WAIT; unresolved inner session use at call {call_id}")
            require(call_id in results or (not response_check and (
                name == "Read" or (name == "Bash" and call_id == final_request))),
                    f"call {call_id}: missing observation")
            _, result = results.get(call_id, (None, None))
            try:
                if call_id in local_requests:
                    record = local_requests[call_id]
                    if isinstance(record, str):
                        raise Unsupported(record)
                else:
                    record = atif_record(call, result, step, response_check, agent_name, image_version_matches,
                                         call_id == final_shell_request, update_source_matches, checked_step,
                                         plan_before_shell_source_matches, atif_agent_matches,
                                         parallel_shell_source_matches, standalone_source_matches,
                                         typed_live_pty_source_matches, running_compound_source_matches)
            except Unsupported as error:
                raise Unsupported(f"call {call_id}: {error}") from None
            if record is not None:
                check_following_target(call_id, target, observer_at)
                if record["operation_class"] == "foreground_wrapper" and plain is None:
                    require(atif_agent_matches,
                            f"call {call_id}: ATIF agent identity differs from Harbor")
                    plain = call_id
                if agent_name == "codex" and (mixed_requests or record["operation_class"] == "foreground_wrapper"):
                    check_pid_reference(pid_writers, call_id, record, call_id in mixed_requests)
                records.append((record, call_id, target))
                target = None
    return thread, records


def operation_free_step(step):
    if not (step.keys() <= STANDALONE_STEP_FIELDS | STANDALONE_DESCRIPTIVE_FIELDS
            and step.get("tool_calls", []) == [] and step.get("observation") is None):
        return False
    extra = step.get("extra", {})
    turn_ids = {"api_call_id", "codex_turn_id"}
    return (isinstance(extra, dict) and extra.keys() <= turn_ids | {"tool_call_details"}
            and extra.get("tool_call_details", {}) == {}
            and all(isinstance(extra[key], str) and extra[key].strip() for key in turn_ids & extra.keys())
            and step.get("source") in ("agent", "system", "user")
            and all(isinstance(step.get(key, ""), str) for key in ("message", "model_name"))
            and all(type(step.get(key, 0)) is int and step.get(key, 0) >= 0
                    for key in ("step_id", "llm_call_count"))
            and ("metrics" not in step or valid_standalone_metrics(step["metrics"], allow_missing_cached_tokens=True)))


def check_following_target(call_id, target, observer_at):
    require(observer_at is None or target is None or target[1] >= observer_at,
            f"call {call_id}: target precedes the covered observer")


def verified_refusal(call, result, request_extra, extra, metadata, raw):
    if not (result.keys() == {"source_call_id", "content", "extra"}
            and extra.keys() == {"tool_result_is_error", "tool_result_metadata"}
            and metadata.keys() == {"is_error", "raw_tool_result"}
            and extra["tool_result_is_error"] is True and metadata["is_error"] is True
            and isinstance(raw, dict) and raw.keys() == {"type", "tool_use_id", "is_error", "content"}
            and raw["type"] == "tool_result" and raw["tool_use_id"] == call["tool_call_id"]
            and raw["is_error"] is True and isinstance(raw["content"], str)
            and result.get("content") == raw["content"] + ATIF_TOOL_FAILURE_TRAILER
            and {"raw_arguments", "tool_use_name"} <= request_extra.keys()):
        return False
    name, arguments, content = call.get("function_name"), call["arguments"], raw["content"]
    if name == "Edit":
        return (content == EDIT_STALE_DISPLAY
                and arguments.keys() == {"file_path", "old_string", "new_string", "replace_all"}
                and all(isinstance(arguments[key], str) for key in ("file_path", "old_string", "new_string"))
                and type(arguments["replace_all"]) is bool)
    if name == "Bash":
        return verified_bash_refusal(arguments, content)
    return (isinstance(name, str) and name.isidentifier() and name not in {"Read", "exec"}
            and content == f"<tool_use_error>Error: No such tool available: {name}</tool_use_error>")


def verified_bash_refusal(arguments, content):
    command = arguments.get("command")
    if not (isinstance(command, str) and command and isinstance(arguments.get("description"), str)
            and "run_in_background" not in arguments):
        return False
    if content.startswith(BASH_NUL_REFUSAL_PREFIX):
        # Check the reflected value without using it as a command.
        return (arguments.keys() == {"command", "description"} and "\0" in command
                and content.endswith('"') and "\0" in content[len(BASH_NUL_REFUSAL_PREFIX):-1])
    sleep_guard = BASH_SLEEP_GUARD.fullmatch(content)
    if sleep_guard:
        display = sleep_guard[1]
        if not (display.strip() == display and not UNSAFE_REFUSAL_DISPLAY.search(display)
                and len(display.encode()) <= MAX_EXEC_INPUT_BYTES):
            return False
    else:
        display = content.removeprefix(BASH_SINGULAR_APPROVAL)
        if (display == content or "\n" not in display or display.strip() != display
                or UNSAFE_REFUSAL_DISPLAY.search(display) or display not in command):
            return False
    raw_bash_argv(arguments)
    return True


def atif_record(call, result, step, response_check, agent_name, image_version_matches,
                final_shell_request, update_source_matches, after_foreground, plan_before_shell_source_matches,
                atif_agent_matches, parallel_shell_source_matches, standalone_source_matches,
                typed_live_pty_source_matches, running_compound_source_matches):
    name, arguments = call.get("function_name"), call.get("arguments")
    context = step.get("extra", {})
    require(isinstance(arguments, dict), "invalid tool arguments")
    request_extra = call.get("extra", {})
    require(isinstance(request_extra, dict), "invalid tool request extra")
    if "raw_arguments" in request_extra:
        require(same_json(arguments, request_extra["raw_arguments"]), "tool raw_arguments contradict arguments")
    extra = result.get("extra", {}) if result is not None else {}
    require(isinstance(extra, dict), "invalid observation extra")
    for evidence in (request_extra, extra):
        require(evidence.get("tool_use_name", name) == name, "tool_use_name contradicts function_name")
    metadata = extra.get("tool_result_metadata", {})
    require(isinstance(metadata, dict), "invalid tool_result_metadata")
    raw = metadata.get("raw_tool_result")
    if isinstance(raw, dict):
        require(raw.get("type", "tool_result") == "tool_result", "invalid raw_tool_result.type")
    if after_foreground:
        extra_fields = set() if name == "exec" else {"extra"}
        require(call.keys() <= STANDALONE_REQUEST_FIELDS | extra_fields
                and request_extra.keys() <= {"raw_arguments", "tool_use_name"}
                and (result is None or result.keys() <= {"source_call_id", "content", *extra_fields})
                and extra.keys() <= {"tool_result_is_error", "tool_result_metadata", "tool_use_name"}
                and metadata.keys() <= {"is_error", "raw_tool_result", "tool_use_result"}
                and (raw is None or isinstance(raw, dict) and raw.keys() <= {"type", "tool_use_id", "is_error", "content"}),
                "unproved metadata on tool request or result")
    if result is not None and verified_refusal(call, result, request_extra, extra, metadata, raw):
        return None
    if (name == "Edit" and result.get("content") == EDIT_UNREAD_REFUSAL
            and extra.get("tool_result_is_error") is True):
        reason = "contradictory Edit refusal metadata"
        require(metadata.get("is_error", True) is True, reason)
        if "raw_tool_result" in metadata:
            require(isinstance(raw, dict) and raw.get("is_error") is True
                    and raw.get("tool_use_id") == call["tool_call_id"]
                    and raw.get("content") == EDIT_UNREAD_DISPLAY, reason)
        if "tool_use_result" in metadata:
            require(metadata["tool_use_result"] == "Error: " + EDIT_UNREAD_REASON, reason)
        return None
    if name == "exec" and arguments.keys() == {"input"} and isinstance(script := arguments["input"], str):
        explained = bool(EXPLAINED_PLAN_INPUT.fullmatch(script) or EXPLAINED_QUOTED_PLAN_INPUT.fullmatch(script))
        if explained or PLAN_INPUT.fullmatch(script):
            if explained:
                check_explained_plan_step(step)
                require(len(step["tool_calls"]) == 1, "explained plan is not the only call in its step")
                require(step["observation"].keys() == {"results"}, "unsupported plan observation fields")
                require(call.keys() == STANDALONE_REQUEST_FIELDS, "unsupported plan request fields")
            check_plan_result(call["tool_call_id"], script, result, context, explained)
            return None
        prefix = ADD_INPUT_PREFIX if script.startswith(ADD_INPUT_PREFIX) else next(
            (p for p in UPDATE_ONLY_WRAPPERS if script.startswith(p + '"')), None)
        if (prefix == ADD_INPUT_PREFIX and running_compound_source_matches
                and proved_running_patch_shell(call, script, result, step)):
            raise Unsupported(RUNNING_COMPOUND_REASON)
        if (running_compound_source_matches and script.startswith("const ")
                and proved_completed_patch_shell(call, script, result, step)):
            raise Unsupported("patch_effect_and_partial_failure_unproved: "
                              "The linked receipt does not establish file effects or what changes could remain "
                              "after failure.")
        if prefix:
            return literal_patch_record(call, script, prefix, result, step, response_check, update_source_matches)
        start = WRAPPER_START.match(script)
        if start and agent_name == "codex" and len(script) <= MAX_WRAPPER_REQUEST_BYTES and (
                mixed := FINAL_SHELL_PLAN_INPUT.fullmatch(script)):
            require(final_shell_request, "shell and plan request must be final with no later operations")
            return final_shell_plan_record(call, script, mixed, result, step, response_check)
        source = plan_before_shell_source(script) if agent_name == "codex" and not start else None
        if start or source:
            try:
                if start:
                    return wrapper_record(call, script, start.end(), result, step, response_check,
                                          agent_name == "codex", atif_agent_matches)
                require(plan_before_shell_source_matches, "unsupported plan before shell agent version")
                return plan_before_shell_record(call, script, source, result, step, response_check)
            except Unsupported as error:
                reason = str(error)
                if (start and agent_name == "codex" and reason in {"unsupported wrapper", "unsupported wrapper wait"}
                        and SHELL_IMAGE_START.match(script)):
                    if (image_version_matches and atif_agent_matches
                            and proved_shell_image(call, script, start.end(), result, step)):
                        raise Unsupported("unsupported wrapper containing a shell and an image read") from None
                    raise
                if plan_before_shell_source_matches:
                    if (isinstance(error, UnknownWrapperOption) or reason in {
                        INVALID_WRAPPER_RECEIPT,
                        "unsupported wrapper options", "unsupported wrapper",
                    }) and failed_wrapper_receipt(call, script, source, result, step):
                        raise Unsupported("receipt_does_not_establish_effect_or_nondispatch: "
                                          "The receipt does not prove effects or nondispatch. "
                                          "It does not identify which operation failed.") from None
                    if reason == INVALID_WRAPPER_RECEIPT and source and source["binding"] == "p" and source["after"]:
                        if running_plan_receipt(source, result):
                            raise Unsupported("plan_before_shell_receipt_layout_conflict: "
                                              "The running receipt does not confirm completion or show "
                                              "the required plan acknowledgement and shell output.") from None
                    if start and reason == "unsupported wrapper wait":
                        if completed_mixed_shell_patch(call, script, result, step):
                            raise Unsupported(MIXED_PATCH_REJECTION) from None
                        if final_shell_request and completed_mixed_shell_plan(call, script, result, step):
                            raise Unsupported(MIXED_SHELL_PLAN_REASON) from None
                    if (start and reason == "unsupported wrapper"
                            and (diagnostic := compound_plan_diagnostic(call, script, result, step, final_shell_request))):
                        raise Unsupported(diagnostic) from None
                if (reason == "unsupported wrapper option: tty" and typed_live_pty_source_matches
                        and proved_typed_live_pty(call, script, result, step)):
                    raise Unsupported("typed_live_shell_requires_foreground_chain_proof: "
                                      "The outer wrapper completed, but the inner shell result reports a live session. "
                                      "The foreground chain is unproved.") from None
                if (start and reason == "unsupported wrapper" and standalone_source_matches
                        and proved_guarded_patch(call, script, result, step)):
                    raise Unsupported("patch_effect_not_statically_bounded: "
                                      "The linked display does not establish patch contents or file effects.") from None
                raise
        if agent_name == "codex" and len(script) <= MAX_WRAPPER_REQUEST_BYTES and (image := IMAGE_INPUT.fullmatch(script)):
            require(image_version_matches, "unsupported image read agent version")
            return image_record(call, script, image, result, step, response_check)
        if (running_compound_source_matches and running_wrapper_receipt(result, RUNNING_PARALLEL_RECEIPT)
                and (reason := proved_parallel_shell(call, script, result, step, running=True))):
            raise Unsupported(reason)
        if parallel_shell_source_matches and (reason := proved_parallel_shell(call, script, result, step)):
            raise Unsupported(reason)
        if plan_before_shell_source_matches and (
                completed_mixed_plan_patch(call, script, result, step)
                or completed_mixed_shell_patch(call, script, result, step)):
            raise Unsupported(MIXED_PATCH_REJECTION)
        if standalone_source_matches and bounded_mixed_source(script) and (source := STANDALONE_CAPTURE.fullmatch(script)):
            if reason := standalone_diagnostic(call, script, source, result, step):
                raise Unsupported(reason)
        elif image_version_matches and atif_agent_matches and agent_name == "codex" and proved_mapped_image(
                call, script, result, step):
            raise Unsupported("image_literal_wrapper_unproved: "
                              "The source describes a mapped image wrapper, not one direct literal read. "
                              "The receipt confirms the display layout only.")
        elif parallel_shell_source_matches and (reason := fixed_map_diagnostic(call, script, result, step)):
            raise Unsupported(reason)
        elif plan_before_shell_source_matches and failed_wrapper_receipt(
                call, script, None, result, step, unresolved=True):
            raise Unsupported(FAILED_WRAPPER_REJECTION)
        if plan_before_shell_source_matches and (
                reason := compound_plan_diagnostic(call, script, result, step, final_shell_request)):
            raise Unsupported(reason)
        if standalone_source_matches and proved_state_filter(call, script, result, step):
            raise Unsupported("effect_or_omission_unproved: Receiver provenance, effects, and safe omission are unproved.")
    if name == "Bash":
        return bash_record(call, result, extra, metadata, context, response_check)
    if name == "Read":
        return read_record(call, result, extra, metadata, response_check)
    if name == "Edit" and "raw_tool_result" in metadata:
        return edit_record(call, extra, metadata, response_check, result.get("content"))
    raise Unsupported("unsupported tool request or outcome")


def completed_code_mode(result):
    content = result.get("content")
    return (result.keys() == {"source_call_id", "content"}
            and isinstance(content, str) and len(content) <= MAX_COMPLETION_RECEIPT_CHARS
            and COMPLETION_RESULT.fullmatch(content))


def check_explained_plan_step(step):
    require(STANDALONE_STEP_FIELDS <= step.keys() <= STANDALONE_STEP_FIELDS | STANDALONE_DESCRIPTIVE_FIELDS,
            "unsupported plan step fields")
    require(isinstance(step["timestamp"], str), "invalid plan timestamp")
    require(step["source"] == "agent", "invalid plan source")
    if "step_id" in step:
        require(type(step["step_id"]) is int and step["step_id"] > 0, "invalid plan step_id")
    if "llm_call_count" in step:
        require(type(step["llm_call_count"]) is int and step["llm_call_count"] >= 0, "invalid plan llm_call_count")
    if "model_name" in step:
        require(isinstance(step["model_name"], str) and step["model_name"], "invalid plan model_name")
    if "message" in step:
        require(isinstance(step["message"], str), "invalid plan message")
    if "metrics" in step:
        require(valid_standalone_metrics(step["metrics"]), "invalid plan metrics")


def valid_standalone_metrics(metrics, *, allow_missing_cached_tokens=False):
    if not isinstance(metrics, dict):
        return False
    counters = {"cached_tokens", "completion_tokens", "prompt_tokens"}
    if allow_missing_cached_tokens and "cached_tokens" not in metrics:
        counters.remove("cached_tokens")
    extra_counters = {"reasoning_output_tokens", "total_tokens"}
    extra_metrics = metrics.get("extra")
    return (isinstance(extra_metrics, dict) and metrics.keys() == counters | {"extra"}
            and extra_metrics.keys() == extra_counters
            and all(type(group[key]) is int and group[key] >= 0
                    for group, keys in ((metrics, counters), (extra_metrics, extra_counters)) for key in keys))


def check_foreground_tail_step(step, calls, position, metadata_error):
    step_id = step.get("step_id")
    location = f"call {calls[0]['tool_call_id']}" if calls else (
        f"step {step_id}" if type(step_id) is int else f"trajectory position {position}")
    invalid = f"{location}: {metadata_error}"
    observation, extra = step.get("observation"), step.get("extra", {})
    require(step.keys() <= STANDALONE_STEP_FIELDS | STANDALONE_DESCRIPTIVE_FIELDS
            and (observation is None or observation.keys() == {"results"})
            and isinstance(extra, dict) and extra.keys() <= {"cwd", "api_call_id", "codex_turn_id", "tool_call_details"},
            invalid)
    require(all(isinstance(group[key], str) for group, keys in (
        (step, {"message", "model_name", "source"}), (extra, {"cwd", "api_call_id", "codex_turn_id"})
    ) for key in group.keys() & keys)
            and ("llm_call_count" not in step or type(step["llm_call_count"]) is int)
            and ("step_id" not in step or type(step_id) is int)
            and ("metrics" not in step or valid_standalone_metrics(step["metrics"], allow_missing_cached_tokens=True)),
            invalid)
    details = extra.get("tool_call_details", {})
    require(isinstance(details, dict) and details.keys() <= {call["tool_call_id"] for call in calls}, invalid)
    return details


def check_plan_result(call_id, script, result, context, require_details):
    require(completed_code_mode(result), "invalid plan completion envelope")
    check_code_mode_details(call_id, script, context, "plan", require_details=require_details)


def check_code_mode_details(call_id, script, context, operation, *, require_details=False):
    require(isinstance(context, dict), f"invalid {operation} step extra")
    details = context.get("tool_call_details", {})
    require(isinstance(details, dict) and isinstance(details.get(call_id, {}), dict),
             f"invalid {operation} tool_call_details")
    evidence = details.get(call_id, {})
    if require_details:
        require(context.keys() == {"api_call_id", "codex_turn_id", "tool_call_details"},
                f"unsupported {operation} step extra fields")
        for field in ("api_call_id", "codex_turn_id"):
            require(isinstance(context[field], str) and context[field], f"invalid {operation} {field}")
        require(details.keys() == {call_id}, f"unsupported {operation} tool_call_details fields")
        fields = {"raw_arguments", "status"}
        require(evidence.keys() >= fields, f"missing {operation} repeated evidence")
        require(evidence.keys() <= fields, f"unsupported {operation} detail fields")
    require(evidence.get("raw_arguments", script) == script, f"{operation} raw_arguments contradict input")
    require(evidence.get("status", "completed") == "completed", f"{operation} status contradicts completion")


def wrapper_number(token):
    require(len(token) <= len(str(MAX_JS_SAFE_INTEGER)) and int(token) <= MAX_JS_SAFE_INTEGER,
            "invalid wrapper numeric option")


def check_terminal_wrapper_step(step, invalid, *, exact_llm_count, allow_missing_cached_tokens):
    require(step.keys() == STANDALONE_STEP_FIELDS | STANDALONE_DESCRIPTIVE_FIELDS, invalid)
    require(step["source"] == "agent" and isinstance(step["timestamp"], str)
            and type(step["step_id"]) is int and step["step_id"] > 0
            and type(step["llm_call_count"]) is int
            and (step["llm_call_count"] == TERMINAL_LLM_CALL_COUNT if exact_llm_count else step["llm_call_count"] >= 0)
            and isinstance(step["model_name"], str) and step["model_name"].strip()
            and isinstance(step["message"], str), invalid)

    require(valid_standalone_metrics(step["metrics"], allow_missing_cached_tokens=allow_missing_cached_tokens),
            invalid)


def check_terminal_wrapper_evidence(call, script, step, operation, *, exact_llm_count=True,
                                    allow_missing_cached_tokens=True):
    check_terminal_wrapper_step(step, f"invalid {operation} step metadata", exact_llm_count=exact_llm_count,
                                allow_missing_cached_tokens=allow_missing_cached_tokens)
    call_id = call["tool_call_id"]
    context = step.get("extra")
    require(call.keys() == STANDALONE_REQUEST_FIELDS
            and len(step["tool_calls"]) == 1 and step["observation"].keys() == {"results"},
            f"unsupported {operation} request or observation metadata")
    require(isinstance(context, dict) and context.keys() == {"api_call_id", "codex_turn_id", "tool_call_details"}
            and all(isinstance(context[key], str) and context[key].strip()
                    for key in ("api_call_id", "codex_turn_id"))
            and context.get("tool_call_details") == {call_id: dict(raw_arguments=script, status="completed")},
            f"missing or contradictory {operation} details")


def structured_wrapper_result(display, lifetime_field):
    invalid = "invalid terminal wrapper result"
    return check_terminal_result(decode_wrapper_display(display, invalid), invalid, lifetime_field)


def decode_wrapper_display(display, invalid, *, layout=None):
    try:
        text = literal_eval(display)
        require(layout is None or layout.fullmatch(text), invalid)
        return json_object(text, TERMINAL_RESULT_DECODER)
    except (ValueError, SyntaxError, RecursionError, InvalidOperation):
        raise Unsupported(invalid) from None


def check_terminal_result(result, invalid, lifetime_field="exit_code"):
    require(result.keys() == {"chunk_id", "wall_time_seconds", lifetime_field, "original_token_count", "output"},
            invalid)
    chunk, wall, lifetime, count, output = (
        result[key] for key in ("chunk_id", "wall_time_seconds", lifetime_field, "original_token_count", "output")
    )
    require(isinstance(chunk, str) and WRAPPER_CHUNK_ID.fullmatch(chunk)
            and (type(wall) is int or type(wall) is Decimal and wall.is_finite())
            and 0 <= wall <= MAX_TERMINAL_WALL_TIME
            and type(lifetime) is int and abs(lifetime) <= MAX_JS_SAFE_INTEGER
            and (lifetime_field != "session_id" or lifetime > 0)
            and type(count) is int and 0 <= count <= MAX_JS_SAFE_INTEGER
            and isinstance(output, str) and not re.search(r"[\ud800-\udfff]", output), invalid)
    return lifetime


def check_terminal_wrapper(call, script, step, display):
    check_terminal_wrapper_evidence(call, script, step, "terminal wrapper")
    structured_wrapper_result(display, "exit_code")


def final_shell_plan_record(call, script, source, result, step, response_check):
    statement, command, directory, yield_time, max_tokens = source.groups()
    require(edit_text(script), "invalid wrapper source text")
    require(len(script.encode()) <= MAX_WRAPPER_REQUEST_BYTES, "wrapper request exceeds the encoded bound")
    wrapper_number(yield_time)
    wrapper_number(max_tokens)
    workdir = json.loads(directory)
    cmd = json.loads(command)
    require(cmd, "missing or invalid wrapper command")
    check_wrapper_paths(cmd, workdir)
    require(not workdir.endswith("/"), "invalid terminal wrapper workdir")
    check_terminal_wrapper_evidence(call, script, step, "shell and plan", exact_llm_count=False,
                                    allow_missing_cached_tokens=False)
    receipt = wrapper_receipt(result, FINAL_SHELL_PLAN_HEADER)
    invalid = "invalid shell and plan result"
    require(receipt[2] is None and receipt[1].startswith("'"), invalid)
    combined = decode_wrapper_display(receipt[1], invalid, layout=FINAL_SHELL_PLAN_DISPLAY)
    check_terminal_result(combined["r"], invalid)
    require(not response_check, "missing wrapper response comparison evidence; use --drop-response-check")
    return wrapper_request(statement + TERMINAL_PRINT, False, workdir)


def plan_before_shell_source(script):
    if len(script) <= MAX_WRAPPER_REQUEST_BYTES:
        return PLAN_BEFORE_SHELL_INPUT.fullmatch(script)
    return None


def plan_before_shell_request(source, *, running_receipt=False):
    invalid = "unsupported plan before shell layout"
    combined, direct, explanation = source.group("combined", "direct", "explanation")
    binding, plan_key, quoted_shell = source.group("binding", "plan_key", "quote")
    before, after, end = source.group("before", "after", "end")
    require(not before or binding == "p" and not after, invalid)
    if combined:
        require(binding == "plan" and not before and plan_key == "plan" and not quoted_shell
                and PLAN_BEFORE_SHELL_TERMINAL_PLAN.fullmatch(source["entries"]), invalid)
    elif explanation:
        require(binding == "p" and PLAN_BEFORE_SHELL_MULTILINE_PLAN.fullmatch(source["entries"]), invalid)
        if direct:
            require(not before and plan_key == "plan", invalid)
        elif before or after:
            require(plan_key == "plan" and (end or quoted_shell) and (not after or quoted_shell and end), invalid)
        else:
            require(bool(end) or quoted_shell and plan_key == "plan", invalid)
    else:
        require(not direct and plan_key == "plan", invalid)
        if (before or after) and not end:
            entries = source["entries"]
            count = entries.count("\n  ")
            require(quoted_shell and PLAN_BEFORE_SHELL_MULTILINE_PLAN.fullmatch(entries)
                    and (before and count == PLAN_BEFORE_SHELL_MIN_STEPS
                         or running_receipt and after and binding == "p"
                         and count == PLAN_BEFORE_SHELL_RUNNING_EOF_STEPS), invalid)
    typed = combined or direct
    projected = source["shell"] + (TERMINAL_PRINT if typed else PLAIN_PRINT)
    wrapper, _, _, command = parse_wrapper_request(projected, WRAPPER_START.match(projected).end())
    require(command and wrapper["workdir"] == posixpath.normpath(wrapper["workdir"]),
            "invalid plan before shell command or workdir")
    return wrapper


def plan_before_shell_record(call, script, source, result, step, response_check):
    typed = source["combined"] or source["direct"]
    require(edit_text(script), "invalid wrapper source text")
    require(len(script.encode()) <= MAX_WRAPPER_REQUEST_BYTES, "wrapper request exceeds the encoded bound")
    check_terminal_wrapper_evidence(call, script, step, "plan before shell", allow_missing_cached_tokens=not typed)
    receipt = wrapper_receipt(result)
    invalid = "invalid plan before shell result"
    if source["combined"]:
        require(receipt[2] is None, invalid)
        combined = decode_wrapper_display(receipt[1], invalid, layout=PLAN_BEFORE_SHELL_DISPLAY)
        check_terminal_result(combined["r"], invalid)
    elif source["direct"]:
        require(receipt[2] is None, invalid)
        shell = decode_wrapper_display(receipt[1], invalid, layout=PLAN_BEFORE_SHELL_DIRECT_DISPLAY)
        check_terminal_result(shell, invalid)
    elif source["before"] or source["after"]:
        require(receipt[1] == "'{}'" and receipt[2] is not None, invalid)
    else:
        require(receipt[2] is None, invalid)
    wrapper = plan_before_shell_request(source)
    check_wrapper_size(wrapper, foreground=not typed)
    require(not response_check, "missing wrapper response comparison evidence; use --drop-response-check")
    return dict(operation_class="wrapper" if typed else "foreground_wrapper", status="completed", wrapper=wrapper)


def local_observer_record(call, source, result, step, response_check):
    script = source[0]
    require(edit_text(script), "invalid wrapper source text")
    require(len(script.encode()) <= MAX_WRAPPER_REQUEST_BYTES, "wrapper request exceeds the encoded bound")
    check_terminal_wrapper_evidence(call, script, step, "local observer", allow_missing_cached_tokens=False)
    receipt = wrapper_receipt(result, check_running=lambda: local_observer_request(source))
    require(receipt[2] is None, "invalid local observer result: expected one display item")
    wrapper = local_observer_request(source)
    require(not response_check, "missing wrapper response comparison evidence; use --drop-response-check")
    return dict(operation_class="foreground_wrapper", status="completed", wrapper=wrapper)


def local_observer_request(source):
    for token in source.group("yield_time", "tokens"):
        wrapper_number(token)
    projected = source["shell"]
    wrapper, _, _, command = parse_wrapper_request(projected, WRAPPER_START.match(projected).end(), foreground=True)
    require(command and wrapper["workdir"] == posixpath.normpath(wrapper["workdir"]),
            "invalid local observer command or workdir")
    check_wrapper_size(wrapper, foreground=True)
    return wrapper


def image_record(call, script, source, result, step, response_check):
    layout = source.group("binding", "comma", "join", "end")
    require(layout in IMAGE_LAYOUTS and (source["detail"] == "original" or source["binding"] == "r" and not source["comma"]),
            "unsupported image read layout")
    path = source["path"]
    check_image_path(path)
    check_terminal_wrapper_evidence(call, script, step, "image read")
    require(edit_text(step["message"]), "invalid image read step metadata")
    invalid = "invalid image read completion envelope"
    content = result.get("content")
    require(result.keys() == {"source_call_id", "content"} and isinstance(content, str)
            and len(content) <= MAX_METADATA_BYTES, invalid)
    header = IMAGE_HEADER.match(content, 0, MAX_COMPLETION_RECEIPT_CHARS)
    require(header, invalid)
    image = IMAGE_RESULT.fullmatch(content, header.end())
    require(image and (image.end("body") - image.start("body")) % BASE64_GROUP_CHARS == 0, invalid)
    require(not response_check, "missing image read response comparison evidence; use --drop-response-check")
    return dict(operation_class="read", status="completed", path=path, max_bytes=0)


def check_image_path(path):
    invalid = "invalid image read path"
    require(edit_text(path) and path.startswith("/") and path == path.strip() and "\x7f" not in path, invalid)
    encoded_path = path.encode()
    require(len(encoded_path) < LINUX_PATH_MAX and all(
        part not in (b"", b".", b"..") and len(part) <= LINUX_NAME_MAX
        for part in encoded_path[1:].split(b"/")), invalid)


def proved_mapped_image(call, script, result, step):
    if not script.startswith(("const paths", "const names = ", "const files = ")) or not bounded_mixed_source(script):
        return False
    source = next((match for pattern in MAPPED_IMAGE_INPUTS if (match := pattern.fullmatch(script))), None)
    if source is None:
        return False
    with suppress(Unsupported, ValueError, SyntaxError):
        invalid = "unproved mapped image capture"
        labels = json.loads(source[1])
        if "base" in source.re.groupindex:
            base = json.loads(source["base"])
            require(base.startswith("/") and base.endswith("/"), invalid)
            for name in labels:
                require("/" not in name, invalid)
                check_image_path(base + name)
            if "prefix" in source.re.groupindex:
                prefix, suffix = (json.loads(source[key]) for key in ("prefix", "suffix"))
                require(prefix and suffix and edit_text(prefix) and edit_text(suffix), invalid)
                labels = [prefix + name + suffix for name in labels]
        else:
            for path in labels:
                check_image_path(path)
        check_terminal_wrapper_evidence(call, script, step, "mapped image", allow_missing_cached_tokens=False)
        content = result.get("content")
        require(result.keys() == {"source_call_id", "content"} and isinstance(content, str)
                and len(content) <= MAX_METADATA_BYTES and edit_text(content) and edit_text(step["message"]), invalid)
        header = MAPPED_IMAGE_HEADER.match(content, 0, MAX_COMPLETION_RECEIPT_CHARS)
        require(header, invalid)
        offset = header.end()
        for index, label in enumerate(labels, start=1):
            pair = MAPPED_IMAGE_PAIR.match(content, offset)
            require(pair and literal_eval(pair["label"]) == label
                    and pair.end("image") - pair.start("image") > len("''")
                    and pair["end"] == ("]" if index == len(labels) else ", "), invalid)
            offset = pair.end()
        return offset == len(content)
    return False


def proved_shell_image(call, script, offset, result, step):
    if not (source := SHELL_IMAGE_INPUT.fullmatch(script)):
        return False
    layout = source.group("quote", "separator", "binding", "detail", "join")
    if layout not in SHELL_IMAGE_LAYOUTS:
        return False
    with suppress(Unsupported):
        # Validate shell options separately. Never export the projected shell.
        shell = source["shell"] + "\n" + PLAIN_PRINT
        wrapper, _, _, _ = parse_wrapper_request(shell, offset)
        require(wrapper["workdir"] == posixpath.normpath(wrapper["workdir"]), "invalid plain foreground workdir")
        check_wrapper_size(dict(wrapper, script=script), foreground=True)
        check_image_path(json.loads(source["path"]))
        check_terminal_wrapper_evidence(call, script, step, "shell and image", allow_missing_cached_tokens=False)
        invalid = "invalid shell and image completion envelope"
        content = result.get("content")
        require(result.keys() == {"source_call_id", "content"} and isinstance(content, str)
                and len(content) <= MAX_METADATA_BYTES and edit_text(content) and edit_text(step["message"]), invalid)
        header = FINAL_SHELL_PLAN_HEADER.match(content, 0, MAX_COMPLETION_RECEIPT_CHARS)
        require(header, invalid)
        receipt = SHELL_IMAGE_RESULT.fullmatch(content, header.end())
        require(receipt, invalid)
        start, end = receipt.span("text")
        return (None if start < 0 else end - start > len("''")) is SHELL_IMAGE_LAYOUTS[layout]
    return False


def parse_wrapper_request(script, offset, *, foreground=False):
    exceeds_input = "wrapper request exceeds the encoded bound"
    require(len(script) <= MAX_WRAPPER_REQUEST_BYTES, exceeds_input)
    require(edit_text(script), "invalid wrapper source text")
    require(len(script.encode()) <= MAX_WRAPPER_REQUEST_BYTES, exceeds_input)
    options = {}
    keys = []
    while not (end := WRAPPER_END.match(script, offset)):
        option = WRAPPER_OPTION.match(script, offset)
        require(option, "unsupported wrapper options")
        key, token = option.groups()
        keys.append(key)
        key = json.loads(key) if key.startswith('"') else key
        require(key not in options, INVALID_WRAPPER_OPTION)
        if key not in WRAPPER_OPTIONS:
            raise UnknownWrapperOption(INVALID_WRAPPER_OPTION)
        if key in WRAPPER_LIMITS:
            require(token.isascii() and token.isdigit(), "invalid wrapper numeric option")
            wrapper_number(token)
        elif key == "login":
            require(token in {"true", "false"}, "invalid explicit wrapper login")
        elif key == "tty":
            require(not foreground and token == "false", "unsupported wrapper option: tty")
        else:
            require(token.startswith('"'), f"invalid wrapper {'command' if key == 'cmd' else key}")
        options[key] = json.loads(token)
        offset = option.end()
        if script[offset:offset + 1] != ",":
            end = WRAPPER_END.match(script, offset)
            break
        offset += 1
    require(end, "unsupported wrapper")
    terminal = end[1] is not None
    require(terminal or "tty" not in options, "unsupported wrapper option: tty")
    wait = None
    if end.end() < len(script):
        require(not terminal, "unsupported terminal wrapper suffix")
        wait = WRAPPER_WAIT.fullmatch(script, end.end())
        require(wait, "unsupported wrapper wait")
        for token in filter(None, wait.groups()):
            wrapper_number(token)
    login, workdir = options.get("login", False), options.get("workdir")
    check_wrapper_paths(options.get("cmd"), workdir)
    if terminal:
        require(tuple(keys) in TERMINAL_WRAPPER_KEYS, "unsupported terminal wrapper options")
        require(not workdir.endswith("/"), "invalid terminal wrapper workdir")
    return dict(script=script, login=login, workdir=workdir), terminal, wait, options.get("cmd")


def check_wrapper_size(wrapper, foreground=False):
    request = dict(wrapper, node_version=WRAPPER_NODE_VERSION, timeout_ms=MAX_WRAPPER_TIMEOUT_MS,
                   max_output_bytes=MAX_WRAPPER_REQUEST_BYTES)
    if foreground:
        request["foreground"] = True
    require(go_json_size(request) <= MAX_WRAPPER_REQUEST_BYTES, "wrapper request exceeds the encoded bound")


def wrapper_record(call, script, offset, result, step, response_check, codex, atif_agent_matches):
    wrapper, terminal, wait, _ = parse_wrapper_request(script, offset)
    foreground = codex and not terminal
    if foreground:
        require(not wait, "unsupported local wait in a plain foreground wrapper")
        require(wrapper["workdir"] == posixpath.normpath(wrapper["workdir"]), "invalid plain foreground workdir")
    check_wrapper_size(wrapper, foreground)

    def check_plain_evidence():
        check_terminal_wrapper_evidence(call, script, step, "plain foreground", exact_llm_count=False)

    receipt = wrapper_receipt(result, check_running=check_plain_evidence if foreground and atif_agent_matches else None)
    require(receipt[2] is None or wait, "invalid wrapper completion envelope")
    if terminal:
        check_terminal_wrapper(call, script, step, receipt[1])
    elif foreground:
        check_plain_evidence()
    else:
        check_code_mode_details(call["tool_call_id"], script, step.get("extra", {}), "wrapper")
    require(not response_check, "missing wrapper response comparison evidence; use --drop-response-check")
    return dict(operation_class="foreground_wrapper" if foreground else "wrapper", status="completed", wrapper=wrapper)


def check_wrapper_paths(command, workdir):
    require(edit_text(command), "missing or invalid wrapper command")
    check_wrapper_workdir(workdir)


def check_wrapper_workdir(workdir):
    require(edit_text(workdir) and workdir.startswith("/") and len(workdir.encode()) < LINUX_PATH_MAX,
            "missing or invalid wrapper workdir")
    clean = posixpath.normpath("/" + workdir.lstrip("/"))
    require(workdir == clean or clean != "/" and workdir == clean + "/", "invalid wrapper workdir")


def check_literal_shell_member(member, invalid):
    check_shell_member_options(member, invalid)
    cmd = json.loads(member["command"])
    require(cmd and edit_text(cmd), invalid)


def check_shell_member_options(member, invalid):
    for token in member.group("yield_time", "tokens"):
        wrapper_number(token)
    workdir = json.loads(member["directory"])
    check_wrapper_workdir(workdir)
    require(workdir == posixpath.normpath(workdir), invalid)


def proved_running_patch_shell(call, script, result, step):
    if not (running_wrapper_receipt(result, RUNNING_PATCH_SHELL_RECEIPT)
            and len(script) <= MAX_WRAPPER_REQUEST_BYTES and edit_text(script)
            and len(script.encode()) <= MAX_WRAPPER_REQUEST_BYTES
            and (source := PATCH_THEN_SHELL_INPUT.fullmatch(script))
            and bool(source["quote"]) != bool(source["end"])):
        return False
    invalid = "invalid running patch and shell evidence"
    with suppress(Unsupported):
        literal = source["patch"]
        require(not re.search(r"[\u2028\u2029]", literal), invalid)
        patch = json.loads(literal)
        require(not patch.endswith("\n"), invalid)
        _, body, _ = check_add_patch(patch)
        require(body, invalid)
        check_literal_shell_member(source, invalid)
        check_terminal_wrapper_evidence(call, script, step, "running patch and shell", exact_llm_count=False)
        return True
    return False


def proved_completed_patch_shell(call, script, result, step):
    if not bounded_mixed_source(script) or not (source := COMPLETED_PATCH_SHELL_INPUT.fullmatch(script)):
        return False
    if not source["quote"] or source["patch_binding"] == source["shell_binding"]:
        return False
    invalid = "invalid completed patch and shell evidence"
    with suppress(Unsupported):
        check_terminal_wrapper_evidence(call, script, step, "completed patch and shell", allow_missing_cached_tokens=False)
        check_literal_shell_member(source, invalid)
        patch = literal_patch_text(source["patch"], invalid)
        # Check only the envelope edges. The interior does not identify a proved operation.
        require(patch.startswith("*** Begin Patch\n") and patch.endswith("\n*** End Patch")
                and "\r" not in patch and "\0" not in patch, invalid)
        wrapper_receipt(result, COMPLETED_COMPOUND_HEADER, result_pattern=COMPLETED_PATCH_SHELL_RESULT)
        return edit_text(step["message"]) and edit_text(result["content"])
    return False


def proved_parallel_shell(call, script, result, step, *, running=False):
    if (len(script) > MAX_WRAPPER_REQUEST_BYTES or not edit_text(script)
            or len(script.encode()) > MAX_WRAPPER_REQUEST_BYTES):
        return None
    plan = PARALLEL_SHELL_PLAN.match(script)
    start = PARALLEL_SHELL_START.match(script, plan.end() if plan else 0)
    computed = None if start or running or plan else PARALLEL_SHELL_COMPUTED_START.match(script)
    start = start or computed
    if not start:
        return None
    group = start[1]
    array, end, display = script[start.end():].partition(PARALLEL_SHELL_END)
    direct = group == "results" and display == PARALLEL_SHELL_DIRECT
    plan_fanout = plan and group == "r" and display in {PARALLEL_SHELL_SHORT_LOOP, "\n" + TERMINAL_PRINT}
    if not end or (not running and plan and not (direct or plan_fanout)):
        return None
    items_per_member = parallel_shell_display(group, display) if not (running or plan_fanout) else 0
    template = not (running or plan) and (
        group == "results" and PARALLEL_SHELL_EXIT_DISPLAY.fullmatch(display)
        or group == "r" and PARALLEL_SHELL_INDEX_DISPLAY.fullmatch(display))
    shell_web = not (running or plan) and group == "results" and display == PARALLEL_SHELL_WEB_TAIL
    if computed and not PARALLEL_SHELL_COMPUTED_TAIL.fullmatch(display):
        return None
    if not (items_per_member or template or shell_web or computed or running or plan_fanout):
        return None
    max_members = (PARALLEL_SHELL_MAX_MEMBERS if direct or running or plan_fanout
                   else PARALLEL_SHELL_DISPLAY_MAX_MEMBERS)
    members = array.split(PARALLEL_SHELL_SEPARATOR, max_members)
    if not PARALLEL_SHELL_MIN_MEMBERS <= len(members) <= max_members:
        return None
    invalid = "invalid parallel shell evidence"
    with suppress(Unsupported):
        if shell_web or computed:
            require(len(members) == PARALLEL_SHELL_MIN_MEMBERS, invalid)
            shell = PARALLEL_SHELL_MEMBER.fullmatch(members[1 if computed else 0])
            require(shell and not (shell["quote"] or shell["max_quote"]), invalid)
            check_literal_shell_member(shell, invalid)
            if computed:
                member = PARALLEL_SHELL_COMPUTED_MEMBER.fullmatch(members[0])
                require(member and not member["quote"], invalid)
                check_shell_member_options(member, invalid)
            else:
                require(PARALLEL_SHELL_WEB_MEMBER.fullmatch(members[1]), invalid)
            check_terminal_wrapper_evidence(call, script, step, "parallel shell", exact_llm_count=False,
                                            allow_missing_cached_tokens=shell_web)
            receipt = parallel_shell_receipt(result, 1, strict=True)
            require(receipt, invalid)
            if computed:
                return PARALLEL_SHELL_COMPUTED_REASON
            check_parallel_shell_web_display(receipt[0]["text"], invalid)
            return PARALLEL_SHELL_WEB_REASON
        spellings = []
        for line in members:
            member = PARALLEL_SHELL_MEMBER.fullmatch(line)
            require(member, invalid)
            spellings.append(member.group("quote", "max_quote"))
            check_literal_shell_member(member, invalid)
        homogeneous = len(set(spellings)) == 1 and spellings[0][0] == spellings[0][1]
        require(homogeneous or not plan and tuple(spellings) == PARALLEL_SHELL_MIXED_KEYS, invalid)
        check_terminal_wrapper_evidence(call, script, step, "parallel shell", exact_llm_count=False,
                                        allow_missing_cached_tokens=not template)
        plan_layout = (plan[1], plan[0].count(PARALLEL_SHELL_SEPARATOR) + 1) if plan else None
        quote = spellings[0][0]
        if running:
            require(homogeneous, invalid)
            return running_parallel_shell_reason(plan_layout, group, display, len(members), quote)
        if plan_fanout:
            layout = plan_layout, len(members), quote
            if display == PARALLEL_SHELL_SHORT_LOOP:
                require(layout == (("plan", PLAN_BEFORE_SHELL_MIN_STEPS), PARALLEL_SHELL_TRIO, ""), invalid)
                receipt = parallel_shell_receipt(result, len(members))
                require(receipt and len(receipt) == len(members), invalid)
            else:
                require(layout in {
                    (("plan", PLAN_BEFORE_SHELL_TYPED_STEPS), PARALLEL_SHELL_MAX_MEMBERS, '"'),
                    (("p", PLAN_BEFORE_SHELL_TYPED_STEPS), PARALLEL_SHELL_MIN_MEMBERS, '"'),
                }, invalid)
                check_parallel_shell_array_receipt(result, len(members), invalid)
            return ("plan_or_mixed_plan_nonconsumption_not_reviewed: "
                    "The literal plan before a parallel shell group has no plan display. "
                    "This source layout is unsupported.")
        if template:
            count, displays = ((PARALLEL_SHELL_DISPLAY_MAX_MEMBERS, 2) if group == "results"
                               else (PARALLEL_SHELL_TRIO, 1))
            require(homogeneous and not quote and len(members) == count, invalid)
            receipt = parallel_shell_receipt(result, count * displays, strict=True)
            if receipt and len(receipt) == count * displays:
                return PARALLEL_SHELL_TEMPLATE_REASON
            return None
        expected_items = len(members) * items_per_member
        receipt = parallel_shell_receipt(result, expected_items)
        if (receipt and len(receipt) == 1 and not plan and group == "results" and homogeneous
                and len(members) == PARALLEL_SHELL_DISPLAY_MAX_MEMBERS and "cached_tokens" in step["metrics"]
                and (display == PARALLEL_SHELL_DIRECT_EOF if quote
                     else PARALLEL_SHELL_TWO_DISPLAYS.fullmatch(display))
                and parallel_shell_receipt(result, 1, strict=True)):
            return PARALLEL_SHELL_SHORT_REASON
        # Keep the original rejection for the legacy direct display, even with fewer items.
        if receipt and (len(receipt) == expected_items or direct and homogeneous):
            return "unsupported parallel shell dispatch"
    return None


def running_parallel_shell_reason(plan, group, display, count, quote):
    direct = group == "results" and display == PARALLEL_SHELL_DIRECT
    if plan:
        if (direct and not quote and count == PARALLEL_SHELL_MAX_MEMBERS
                and plan == ("plan", PLAN_BEFORE_SHELL_TYPED_STEPS)):
            return RUNNING_FANOUT_REASON
    elif direct:
        if (quote and count == RUNNING_PARALLEL_QUOTED_MEMBERS
                or not quote and count >= RUNNING_PARALLEL_BARE_MIN_MEMBERS):
            return RUNNING_COMPOUND_REASON
    elif group == "r" and not quote and count == RUNNING_PARALLEL_QUOTED_MEMBERS:
        if display == PARALLEL_SHELL_SHORT_LOOP:
            return RUNNING_FANOUT_REASON
    elif group == "results" and quote:
        if count == PARALLEL_SHELL_TRIO and display == PARALLEL_SHELL_SPACE_LOOP:
            return RUNNING_FANOUT_REASON
        if count == RUNNING_PARALLEL_QUOTED_MEMBERS and (
                PARALLEL_SHELL_TEMPLATE.fullmatch(display) or PARALLEL_SHELL_TWO_DISPLAYS.fullmatch(display)):
            return RUNNING_FANOUT_REASON
    return None


def parallel_shell_display(group, display):
    if display.startswith("\n"):
        display = display[1:].removesuffix("\n")
    elif display.startswith(" ") and display.endswith("\n"):
        display = display[1:-1]
    else:
        return 0
    item = "x" if group == "r" else "r"
    loop = f"for (const {item} of {group}) "
    output_call = f"text({item}.output)"
    if display.startswith(loop):
        body = display[len(loop):]
        if body.startswith("{") and body.endswith("}"):
            body = body[1:-1].strip(" \t\n")
            ws = PARALLEL_SHELL_DISPLAY_WS
            if re.fullmatch(rf"{re.escape(output_call)};{ws}{PARALLEL_SHELL_TEXT_LITERAL}", body):
                return 2
        if not body.endswith(";"):
            return 0
        operand = body[:-1]
    elif group == "rs" and (each := PARALLEL_SHELL_FOREACH.fullmatch(display)):
        operand = each[1]
    else:
        return 0
    if operand == output_call or re.fullmatch(rf"text\({item}\.output[ \t]*\+[ \t]*{JSON_STRING}\)", operand):
        return 1
    if projection := PARALLEL_SHELL_PROJECTION.fullmatch(operand):
        fields = PARALLEL_SHELL_FIELDS
        pairs = projection[1].split(",", len(fields))
        ws = PARALLEL_SHELL_DISPLAY_WS
        field = "|".join(fields)
        keys = set()
        for pair in pairs:
            match = re.fullmatch(rf"{ws}({field}){ws}:{ws}{item}\.(?:{field}){ws}", pair)
            if not match or match[1] in keys:
                return 0
            keys.add(match[1])
        return 1
    return 0


def parallel_shell_receipt(result, max_items, *, strict=False):
    content = result.get("content")
    pattern = FINAL_SHELL_PLAN_HEADER if strict else WRAPPER_HEADER
    if (result.keys() != {"source_call_id", "content"} or not isinstance(content, str)
            or len(content) > MAX_WRAPPER_RECEIPT_CHARS or not edit_text(content)
            or strict and len(content.encode()) > MAX_WRAPPER_RECEIPT_CHARS
            or not (header := pattern.match(content, 0, MAX_COMPLETION_RECEIPT_CHARS))):
        return None
    offset = header.end()
    items = []
    for _ in range(max_items):
        item = PARALLEL_SHELL_RECEIPT_ITEM.match(content, offset)
        if not item:
            return None
        items.append(item)
        offset = item.end()
        if item["end"] == "]":
            return items if offset == len(content) else None
    return None


def check_parallel_shell_array_receipt(result, expected_members, invalid):
    receipt = wrapper_receipt(result)
    require(receipt[2] is None and edit_text(result["content"]), invalid)
    try:
        display = literal_eval(receipt[1])
        require(PARALLEL_SHELL_ARRAY_DISPLAY.fullmatch(display), invalid)
        members = TERMINAL_RESULT_DECODER.decode(display)
        require(len(members) == expected_members, invalid)
        for member in members:
            check_terminal_result(member, invalid)
    except (ValueError, SyntaxError, RecursionError, InvalidOperation):
        raise Unsupported(invalid) from None


def check_parallel_shell_web_display(text, invalid):
    try:
        display = PARALLEL_SHELL_WEB_DISPLAY.fullmatch(literal_eval(text))
        require(display, invalid)
        check_terminal_result(json_object(display[1], TERMINAL_RESULT_DECODER), invalid)
    except (ValueError, SyntaxError, RecursionError, InvalidOperation):
        raise Unsupported(invalid) from None


def check_fixed_map_literals(source, invalid):
    for key, token in source.groupdict().items():
        if key.startswith("map_"):
            continue
        if key in {"yield_time", "tokens"}:
            wrapper_number(token)
            continue
        value = json.loads(token)
        require(edit_text(value), invalid)
        if key == "cmd":
            require(value, invalid)
        if key == "workdir":
            check_wrapper_workdir(value)
            require(value == posixpath.normpath(value), invalid)


def fixed_map_diagnostic(call, script, result, step):
    if not script.startswith("const ") or not bounded_mixed_source(script):
        return None
    invalid = "invalid fixed map evidence"
    for prefix, row, count, tail, receipt, allow_missing_cached_tokens in FIXED_MAP_FORMS:
        if not (head := prefix.match(script)):
            continue
        lines = head[0].endswith("\n  ")
        separator = ",\n  " if lines else ","
        closing = "\n]" if lines else "]"
        offset = head.end()
        members = []
        for index in range(count):
            end = closing if index == count - 1 else separator
            member = row.match(script, offset)
            if not member or not script.startswith(end, member.end()):
                break
            members.append(member)
            offset = member.end() + len(end)
        else:
            if not (statements := tail.fullmatch(script, offset)):
                continue
            with suppress(Unsupported):
                for source in (*members, statements):
                    check_fixed_map_literals(source, invalid)
                check_terminal_wrapper_evidence(call, script, step, "fixed map", exact_llm_count=receipt == "running",
                                                allow_missing_cached_tokens=allow_missing_cached_tokens)
                if receipt == "running":
                    array, group, label, shell = statements.group("map_array", "map_results", "map_label", "map_shell")
                    require(array == head["array"] and group != array and label != "cmd"
                            and shell not in {label, "cmd"}, invalid)
                    if running_wrapper_receipt(result, RUNNING_FIXED_MAP_RECEIPT):
                        return ("shell_literal_form_unproved: The callback-bound command is not a direct literal "
                                "request. The running receipt does not establish per-member dispatch or results.")
                    continue
                receipt_items = count if receipt == "per-row" else 1
                items = parallel_shell_receipt(result, receipt_items)
                if not items or len(items) != receipt_items:
                    continue
                if receipt == "short":
                    missing = count - receipt_items
                    position = "position" if missing == 1 else "positions"
                    return ("unsupported parallel shell dispatch: mapped shell arguments, not one literal shell request; "
                            f"linked receipt has {receipt_items} display position for {count} expected "
                            f"({missing} missing {position}). "
                            "Per-member results are unproved.")
                reason = ("one joined display; member results are unproved" if receipt == "joined"
                          else "one display item per array position")
                return f"unsupported parallel shell dispatch: fixed map has {reason}"
    return None


def wrapper_request(script, login, workdir):
    wrapper = dict(script=script, login=login, workdir=workdir)
    check_wrapper_size(wrapper)
    return dict(operation_class="wrapper", status="completed", wrapper=wrapper)


def running_wrapper_receipt(result, pattern=RUNNING_WRAPPER_RECEIPT):
    content = result.get("content")
    return (result.keys() == {"source_call_id", "content"} and isinstance(content, str)
            and len(content) <= MAX_COMPLETION_RECEIPT_CHARS and pattern.fullmatch(content))


def wrapper_receipt(result, header_pattern=WRAPPER_HEADER, *, result_pattern=WRAPPER_RESULT, check_running=None):
    content = result.get("content") if result is not None else None
    invalid_receipt = INVALID_WRAPPER_RECEIPT
    require(isinstance(content, str) and result.keys() == {"source_call_id", "content"}
            and len(content) <= MAX_WRAPPER_RECEIPT_CHARS, invalid_receipt)
    if check_running is not None and running_wrapper_receipt(result):
        # Unproved running evidence keeps the original rejection.
        try:
            check_running()
        except Unsupported:
            raise Unsupported(invalid_receipt) from None
        else:
            raise Unsupported("outer wrapper is still running; foreground completion is unproved")
    header = header_pattern.match(content, 0, MAX_COMPLETION_RECEIPT_CHARS)
    require(header, invalid_receipt)
    receipt = result_pattern.fullmatch(content, header.end())
    require(receipt, invalid_receipt)
    return receipt


def standalone_web_layout(argument, join, end):
    search = STANDALONE_WEB_SEARCH.fullmatch(argument)
    if not search:
        return join == end == "\n" and STANDALONE_WEB_OPEN.fullmatch(argument)
    entries = search["entries"]
    if join == " " and (compact := STANDALONE_WEB_COMPACT.fullmatch(entries)):
        return end or not compact["pair"]
    counts = WEB_INLINE_QUERY_COUNTS if join == " " else WEB_NEXT_LINE_QUERY_COUNTS
    return end and entries.count("\n  ") in counts and STANDALONE_WEB_LINES.fullmatch(entries)


def standalone_plan_layout(argument, join, end):
    if not (argument.startswith("{plan:[") and argument.endswith("]}")):
        return False
    entries = argument[len("{plan:["):-len("]}")]
    if PLAN_BEFORE_SHELL_MULTILINE_PLAN.fullmatch(entries):
        counts = {PLAN_BEFORE_SHELL_MIN_STEPS, PLAN_BEFORE_SHELL_MAX_STEPS} if end else {PLAN_BEFORE_SHELL_TYPED_STEPS}
        return join == "\n" and entries.count("\n  ") in counts
    return end and STANDALONE_PLAN_COMPACT.fullmatch(entries)


def standalone_patch_diagnostic(argument, join, end, invalid):
    patch = literal_patch_text(argument, invalid)
    if end and not patch.endswith("\n"):
        _, body, _ = check_add_patch(patch)
        require(body, invalid)
        return "unsupported inline Add File capture"
    require(join == "\n" and not end and patch.endswith("\n"), invalid)
    path, body = patch_lines(patch, DELETE_HEADER, "Delete File")
    require(not body, invalid)
    patch_path_size(path, "Delete File")
    return ("unsupported inline Delete File capture: The acknowledgement does not establish "
            "file removal effects or what changes could remain after failure.")


def standalone_diagnostic(call, script, source, result, step):
    invalid = "unproved standalone capture"
    with suppress(Unsupported, ValueError, SyntaxError, RecursionError):
        tool, argument, join, end = source.groups()
        check_terminal_wrapper_evidence(call, script, step, "standalone capture", exact_llm_count=False,
                                        allow_missing_cached_tokens=tool == "update_plan")
        if tool == "web__run":
            require(standalone_web_layout(argument, join, end), invalid)
            content = result.get("content")
            require(edit_text(content) and len(content) <= MAX_WRAPPER_RECEIPT_CHARS
                    and len(content.encode()) <= MAX_WRAPPER_RECEIPT_CHARS, invalid)
            receipt = wrapper_receipt(result)
            require(receipt[2] is None and literal_eval(receipt[1]).encode(), invalid)
            reason = ("unsupported standalone web__run contract: "
                      "The linked display does not establish a sandbox effect or show that omission is safe.")
        else:
            require(completed_code_mode(result), invalid)
            if tool == "apply_patch":
                return standalone_patch_diagnostic(argument, join, end, invalid)
            require(standalone_plan_layout(argument, join, end), invalid)
            reason = "unsupported standalone update_plan binding layout"
        for literal in STANDALONE_LITERAL.finditer(argument):
            json.loads(literal[0]).encode()
        return reason
    return None


def mixed_patch_headers(literal):
    # Check the literal layout without interpreting any chunk or resolving a path.
    patch = json.loads(literal)
    invalid = "invalid mixed patch framing"
    require(edit_text(patch) and "\r" not in patch, invalid)
    begin, *lines, end = patch.split("\n")
    require(begin == "*** Begin Patch" and end == "*** End Patch", invalid)
    headers = []
    for line in lines:
        if prefix := next((prefix for prefix in (ADD_HEADER, UPDATE_HEADER) if line.startswith(prefix)), None):
            path = line[len(prefix):]
            relative = not path.startswith("/")
            patch_path_size(path, "mixed patch", relative=relative)
            headers.append((prefix, relative))
        else:
            require(headers and (line.startswith("+") or headers[-1][0] == UPDATE_HEADER
                                 and (line.startswith((" ", "-", "@@ ")) or line in {"@@", "*** End of File"})),
                    invalid)
    return tuple(headers)


def bounded_mixed_source(script):
    return (len(script) <= MAX_WRAPPER_REQUEST_BYTES and edit_text(script)
            and len(script.encode()) <= MAX_WRAPPER_REQUEST_BYTES)


def proved_state_filter(call, script, result, step):
    if not bounded_mixed_source(script) or not (source := STATE_FILTER_INPUT.fullmatch(script)):
        return False
    with suppress(Unsupported):
        invalid = "unproved filter source or receipt"
        require(source["receiver"] != source["selected"] and edit_text(json.loads(source["join"])), invalid)
        check_terminal_wrapper_evidence(call, script, step, "state filter", allow_missing_cached_tokens=False)
        content = result.get("content")
        require(isinstance(content, str) and len(content) <= MAX_WRAPPER_RECEIPT_CHARS
                and edit_text(content) and len(content.encode()) <= MAX_WRAPPER_RECEIPT_CHARS, invalid)
        return bool(wrapper_receipt(result, COMPLETED_COMPOUND_HEADER, result_pattern=STATE_FILTER_RESULT))
    return False


def proved_guarded_patch(call, script, result, step):
    if not bounded_mixed_source(script) or not (source := GUARDED_PATCH_INPUT.fullmatch(script)):
        return False
    with suppress(Unsupported):
        invalid = "unproved guarded patch source or receipt"
        bindings = ("r", *source.group("capture", "data", "reply"))
        require(not source["quote"] and len(set(bindings)) == len(bindings) and "exit" not in bindings
                and edit_text(json.loads(source["guard_text"])), invalid)
        check_literal_shell_member(source, invalid)
        check_terminal_wrapper_evidence(call, script, step, "guarded patch", allow_missing_cached_tokens=False)
        return bool(wrapper_receipt(result, COMPLETED_COMPOUND_HEADER, result_pattern=GUARDED_PATCH_RESULT))
    return False


def completed_mixed_plan_patch(call, script, result, step):
    if not script.startswith("const p = ") or not bounded_mixed_source(script):
        return False
    if not (source := MIXED_PLAN_PATCH_INPUT.fullmatch(script)):
        return False
    add = (ADD_HEADER, False)
    update = (UPDATE_HEADER, False)
    with suppress(Unsupported, ValueError):
        layout = (bool(source["before"]), bool(source["after"]), source["end"])
        headers = mixed_patch_headers(source["patch"])
        if layout == (True, False, ""):
            require(headers == (add,), "unsupported mixed patch headers")
        elif layout == (False, True, "\n"):
            require(headers == (add, add, add, add), "unsupported mixed patch headers")
        else:
            require(layout in {(False, False, ""), (False, False, "\n")}
                    and (headers == (update, update) or source["end"] and headers == (add,)),
                    "unsupported mixed patch layout")
        check_terminal_wrapper_evidence(call, script, step, "mixed patch", exact_llm_count=False)
        receipt = wrapper_receipt(result)
        return receipt[1] == "'{}'" and receipt["second"] == ("'{}'" if layout[0] or layout[1] else None)
    return False


def check_mixed_shell(source):
    wrapper_number(source["yield_time"])
    wrapper_number(source["tokens"])
    command, workdir = (json.loads(source[key]) for key in ("cmd", "workdir"))
    check_wrapper_paths(command, workdir)
    require(command and workdir == posixpath.normpath(workdir), "invalid mixed shell command or workdir")


def completed_mixed_shell_patch(call, script, result, step):
    if not script.startswith(("const r = ", "const m = ", "const prep = ", "const p = ")):
        return False
    if not bounded_mixed_source(script):
        return False
    shell_first = MIXED_SHELL_PATCH_INPUT.fullmatch(script)
    if not (source := shell_first or MIXED_RELATIVE_PATCH_INPUT.fullmatch(script)):
        return False
    with suppress(Unsupported, ValueError):
        check_mixed_shell(source)
        headers = mixed_patch_headers(source["patch"])
        check_terminal_wrapper_evidence(call, script, step, "mixed patch", exact_llm_count=False)
        first, second = wrapper_receipt(result).group(1, "second")
        if shell_first:
            add = (ADD_HEADER, False)
            update = (UPDATE_HEADER, False)
            expected = (update, add, add, add) if source["shell_binding"] == "prep" else (add,)
            return headers == expected and first == "''" and second == "'{}'"
        return (source["shell_binding"] == "r" and headers == ((ADD_HEADER, True),)
                and first == "'{}'" and edit_text(second) and second not in {"''", '""'})
    return False


def completed_mixed_shell_plan(call, script, result, step):
    if not bounded_mixed_source(script):
        return False
    if not (source := MIXED_SHELL_PLAN_INPUT.fullmatch(script)) or source["shell_binding"] != "r":
        return False
    with suppress(Unsupported, ValueError):
        check_mixed_shell(source)
        check_terminal_wrapper_evidence(call, script, step, "mixed shell and plan", exact_llm_count=False)
        first, second = wrapper_receipt(result).group(1, "second")
        return edit_text(first) and first not in {"''", '""'} and second == "'{}'"
    return False


def compound_plan_diagnostic(call, script, result, step, final_shell_request):
    if not bounded_mixed_source(script):
        return None
    deferred = final_shell_request and DEFERRED_SHELL_PLAN_INPUT.fullmatch(script)
    parallel = not deferred and COMPOUND_PARALLEL_INPUT.fullmatch(script)
    projection = not (deferred or parallel) and COMPOUND_PROJECTION_INPUT.fullmatch(script)
    observer = not (deferred or parallel or projection) and COMPOUND_OBSERVER_INPUT.fullmatch(script)
    source = deferred or parallel or projection or observer
    if not source:
        return None
    invalid = "unproved compound plan source or receipt"
    with suppress(Unsupported, ValueError):
        check_terminal_wrapper_evidence(call, script, step, "compound plan",
                                        allow_missing_cached_tokens=bool(parallel))
        check_literal_shell_member(source, invalid)
        for literal in STANDALONE_LITERAL.finditer(source["plan"]):
            json.loads(literal[0]).encode()
        if not parallel:
            require(source["plan_binding"] != source["shell_binding"], invalid)
        if observer:
            for token in source.group("observer_yield", "observer_tokens"):
                wrapper_number(token)
            if not source["quote"]:
                require(source["end"] and running_wrapper_receipt(result, RUNNING_PARALLEL_RECEIPT), invalid)
                return COMPOUND_OBSERVER_REASON
        require(edit_text(result.get("content")), invalid)
        header = WRAPPER_HEADER if deferred else COMPLETED_COMPOUND_HEADER
        first, second = wrapper_receipt(result, header).group(1, "second")
        if deferred:
            require(source["quote"] and first not in {"''", '""'} and second == "'{}'", invalid)
            return ("plan_or_mixed_plan_nonconsumption_not_reviewed: "
                    "The receipt does not contain a typed terminal shell result.")
        if parallel:
            require(not source["quote"] and source["group"] != source["member"]
                    and "cached_tokens" not in step["metrics"], invalid)
            require(first == "'{}'" and second is not None and second not in {"''", '""'}, invalid)
            return ("plan_shell_parallel_dispatch_unproved: "
                    "The receipt does not establish serial plan-before-shell dispatch.")
        if projection:
            require(source["quote"], invalid)
            if source["typed"]:
                require(second is None, invalid)
                shell = decode_wrapper_display(first, invalid, layout=COMPOUND_LIVE_DISPLAY)
                check_terminal_result(shell, invalid, "session_id")
                return ("plan_before_shell_typed_live_unresolved: "
                        "The outer receipt reports completion. The shell result reports a live session, not an exit.")
            require(first == "'undefined'" and second is not None and second not in {"''", '""'}, invalid)
            return ("plan_before_shell_result_flow_unproved: "
                    "The plan display reads a result member, not a plan acknowledgement.")
        require(not source["end"] and first not in {"''", '""'} and second in {"''", '""'}, invalid)
        return COMPOUND_OBSERVER_REASON
    return None


def failed_wrapper_receipt(call, script, source, result, step, *, unresolved=False):
    with suppress(Unsupported):
        receipt = wrapper_receipt(result, FAILED_WRAPPER_HEADER)
        if receipt[2] is not None or receipt[1] in {"''", '""'}:
            return False
        if not edit_text(result["content"]) or not bounded_mixed_source(script):
            return False
        check_terminal_wrapper_evidence(call, script, step, "failed wrapper",
                                        exact_llm_count=unresolved or source is not None,
                                        allow_missing_cached_tokens=not unresolved)
        if source:
            if any(source.group("before", "after", "combined", "direct")):
                return False
            check_wrapper_size(plan_before_shell_request(source), foreground=True)
        return True
    return False


def proved_typed_live_pty(call, script, result, step):
    if len(script) > MAX_WRAPPER_REQUEST_BYTES or not edit_text(script):
        return False
    source = next((match for pattern in TYPED_LIVE_PTY_INPUTS if (match := pattern.fullmatch(script))), None)
    if source is None:
        return False
    command, directory, yield_time, max_tokens = source.groups()
    with suppress(Unsupported):
        wrapper_number(yield_time)
        wrapper_number(max_tokens)
        cmd, workdir = json.loads(command), json.loads(directory)
        check_wrapper_paths(cmd, workdir)
        require(not workdir.endswith("/"), "invalid terminal wrapper workdir")
        check_wrapper_size(dict(script=script, login=False, workdir=workdir))
        check_terminal_wrapper_evidence(call, script, step, "typed live PTY", allow_missing_cached_tokens=False)
        receipt = wrapper_receipt(result)
        require(receipt[2] is None, INVALID_WRAPPER_RECEIPT)
        structured_wrapper_result(receipt[1], "session_id")
        return True
    return False


def running_plan_receipt(source, result):
    if not running_wrapper_receipt(result):
        return False
    # The plan route checks the source bound and repeated evidence before it checks the receipt.
    with suppress(Unsupported):
        check_wrapper_size(plan_before_shell_request(source, running_receipt=True), foreground=True)
        return True
    return False


def codex_shell_refs(groups, results, local_observer_source_matches, plan_before_shell_source_matches, response_check):
    # A number in shell text or a cell ID is not a native shell reference.
    live, producers, polls = {}, {}, {}
    plain, mixed = set(), set()
    local = {}
    for index, (_, calls, step) in enumerate(groups):
        for call in calls:
            args = call.get("arguments")
            script = args.get("input") if isinstance(args, dict) else None
            if call.get("function_name") != "exec" or not isinstance(script, str):
                continue
            call_id = call["tool_call_id"]
            if start := PAIR_POLL_START.match(script):
                reference = PAIR_REFERENCE.match(script, start.end())
                if reference:
                    with suppress(Unsupported):
                        wrapper_number(reference[1])
                        polls.setdefault(int(reference[1]), []).append((index, call_id))
            if args.keys() != {"input"}:
                continue
            if len(script) <= MAX_WRAPPER_REQUEST_BYTES and (source := LOCAL_OBSERVER_INPUT.fullmatch(script)):
                # Only a proved projection activates the guards. Report rejection in request order.
                try:
                    require(call_id in results, "missing observation")
                    require(local_observer_source_matches, "unsupported local observer agent version")
                    local[call_id] = local_observer_record(call, source, results[call_id][1], step, response_check)
                except Unsupported as error:
                    local[call_id] = str(error)
                else:
                    plain.add(call_id)
                    mixed.add(call_id)
                continue
            if source := plan_before_shell_source(script):
                with suppress(Unsupported):
                    if source["before"] and not source["explanation"] and source["end"] == "":
                        # Verify the EOF projection here but report rejection in request order.
                        if not plan_before_shell_source_matches or call_id not in results:
                            continue
                        plan_before_shell_record(call, script, source, results[call_id][1], step, response_check)
                    else:
                        plan_before_shell_request(source)
                    plain.add(call_id)
                    mixed.add(call_id)
                continue
            if start := WRAPPER_START.match(script):
                with suppress(Unsupported):
                    wrapper, terminal, wait, _ = parse_wrapper_request(script, start.end(), foreground=True)
                    if not terminal and not wait:
                        plain.add(call_id)
                        continue
                    if not terminal:
                        continue
                    receipt = wrapper_receipt(results.get(call_id, (None, None))[1])
                    require(receipt[2] is None, "invalid wrapper completion envelope")
                    session = structured_wrapper_result(receipt[1], "session_id")
                    check_terminal_wrapper_evidence(call, script, step, "foreground producer")
                    live[call_id] = session, wrapper
                    producers.setdefault(session, []).append(call_id)
    return live, producers, polls, plain, mixed, local


def check_pid_reference(pid_writers, call_id, record, mixed):
    operation = record["operation_class"]
    plain = operation == "foreground_wrapper" and "covered_observer" not in record
    if wrapper := record.get("wrapper"):
        script = wrapper["script"]
        _, _, _, command = parse_wrapper_request(script, WRAPPER_START.match(script).end())
        workdir = wrapper["workdir"]
    elif operation == "exec":
        command, workdir = record["command"], record["workdir"]
    else:
        return
    writer = PID_WRITER.fullmatch(command)
    if witness := writer or PID_CONTROL.fullmatch(command):
        path = posixpath.join(workdir, witness["path"])
        if path == posixpath.normpath(path):
            if writer:
                pid_writers.setdefault(path, {}).setdefault((plain, mixed), call_id)
            else:
                # A matching path does not bind the process or prove the outcome.
                for (writer_plain, writer_mixed), writer_id in pid_writers.get(path, {}).items():
                    if mixed or writer_mixed or plain and writer_plain:
                        raise Unsupported(f"call {writer_id}: UNPROVEN_WAIT; unresolved PID file use at call {call_id}")


def foreground_pair(groups, index, call_id, results, live, producers, polls):
    target, _, step = groups[index]
    label = f"call {call_id}"
    session, wrapper = live
    try:
        check_wrapper_size(wrapper, foreground=True)
    except Unsupported as error:
        raise Unsupported(f"{label}: {error}") from None

    references = polls.get(session, ())
    later = next(((position, member) for position, member in references if position > index), None)
    if index + 1 < len(groups):
        observed_at, calls, observer = groups[index + 1]
        if len(calls) == 1 and calls[0].get("function_name") == "exec":
            request = calls[0]
            args = request.get("arguments")
            poll = args.get("input") if isinstance(args, dict) else None
            if isinstance(poll, str) and (start := PAIR_POLL_START.match(poll)):
                observer_id = request["tool_call_id"]
                result = results.get(observer_id, (None, None))[1]
                chars, outcome = check_pair_observer(request, poll, start.end(), observer, result, session)
                require(outcome is not None, f"{label}: unresolved shell lifetime; missing result at call {observer_id}")
                require(step["step_id"] < observer["step_id"] and observed_at[1] >= target[1],
                        f"call {observer_id}: foreground observer is out of source order")
                require(producers[session] == [call_id], f"{label}: ambiguous shell session producers")
                require(not chars, f"{label}: background input dependency at call {observer_id}")
                require(outcome == "exit",
                        f"{label}: unresolved shell lifetime; call {observer_id} still reports a live shell")
                # A later reference blocks at its own position, after any earlier failures.
                other = next((member for position, member in references if position > index + 1), None)
                record = dict(operation_class="foreground_wrapper", status="completed", wrapper=wrapper,
                              covered_observer=dict(tool_call_id=observer_id, step_target_at=observed_at[0]))
                return record, other
    witness = ""
    if later:
        position, observer_id = later
        observed_at, calls, observer = groups[position]
        witness = f"; later witness call {observer_id}"
        if len(calls) == 1 and producers[session] == [call_id]:
            poll = calls[0]["arguments"]["input"]
            result = results.get(observer_id, (None, None))[1]
            proved_input = False
            with suppress(Unsupported):
                chars, outcome = check_pair_observer(
                    calls[0], poll, PAIR_POLL_START.match(poll).end(), observer, result, session)
                proved_input = (outcome is not None and bool(chars) and step["step_id"] < observer["step_id"]
                                and observed_at[1] >= target[1])
            require(not proved_input, f"{label}: background input dependency at call {observer_id}")
    raise Unsupported(f"{label}: invalid terminal wrapper result for a standalone call; "
                      f"unresolved shell lifetime; no adjacent empty terminal observer{witness}")


def check_pair_observer(call, script, offset, step, result, session):
    try:
        require(call["arguments"].keys() == {"input"} and len(script) <= MAX_WRAPPER_REQUEST_BYTES
                and edit_text(script) and len(script.encode()) <= MAX_WRAPPER_REQUEST_BYTES,
                "invalid foreground observer source")
        args = PAIR_POLL.match(script, offset)
        end = WRAPPER_END.fullmatch(script, args.end()) if args else None
        require(end and end[1], "unsupported foreground observer")
        for token in (args[1], args[3], args[4]):
            wrapper_number(token)
        require(int(args[1]) == session, "foreground observer references a different shell session")
        chars = json.loads(args[2])
        if result is None:
            return chars, None
        check_terminal_wrapper_evidence(call, script, step, "foreground observer")
        receipt = wrapper_receipt(result)
        require(receipt[2] is None, "invalid wrapper completion envelope")
        display = receipt[1]
        try:
            structured_wrapper_result(display, "exit_code")
        except Unsupported:
            with suppress(Unsupported):
                if structured_wrapper_result(display, "session_id") == session:
                    return chars, "live"
            raise
        return chars, "exit"
    except Unsupported as error:
        raise Unsupported(f"call {call['tool_call_id']}: {error}") from None


def literal_patch_record(call, script, prefix, result, step, response_check, update_source_matches):
    update_only = prefix in UPDATE_ONLY_WRAPPERS
    capture = None
    if update_only:
        wrapper, suffix = script, UPDATE_ONLY_WRAPPERS[prefix]
        invalid = "unsupported Update File wrapper"
    else:
        capture = next((suffix for suffix in ADD_CAPTURE_SUFFIXES if script.endswith(suffix)), None)
        wrapper = script if capture else script.removesuffix("\n")
        suffix = capture or ADD_INPUT_SUFFIX
        invalid = "unsupported tool request: invalid Add File wrapper"
    require(wrapper.endswith(suffix), invalid)
    literal = wrapper[len(prefix):-len(suffix)]
    patch = literal_patch_text(literal, invalid)
    if patch.startswith("*** Begin Patch\n" + UPDATE_HEADER):
        require(update_source_matches, "unsupported Update File agent name or version")
        return update_record(call, script, patch, result, step, response_check)
    if (prefix == BOUND_PATCH_PREFIX and update_source_matches
            and proved_alternate_add(call, script, patch, result, step)):
        raise Unsupported("unsupported Add File wrapper layout")
    require(not update_only, "unsupported Update File patch")
    return add_record(call["tool_call_id"], script, patch, result, step, response_check, capture)


def proved_alternate_add(call, script, patch, result, step):
    with suppress(Unsupported):
        require(len(script) <= MAX_WRAPPER_REQUEST_BYTES and edit_text(script)
                and len(script.encode()) <= MAX_WRAPPER_REQUEST_BYTES and not patch.endswith("\n"),
                "invalid alternate Add File source")
        check_terminal_wrapper_evidence(call, script, step, "alternate Add File", allow_missing_cached_tokens=False)
        require(edit_text(step["message"]) and completed_code_mode(result)
                and FINAL_SHELL_PLAN_HEADER.match(result["content"]), "invalid alternate Add File evidence")
        _, body, _ = check_add_patch(patch)
        return bool(body)
    return False


def literal_patch_text(literal, invalid):
    require(literal.startswith('"') and literal.endswith('"') and not re.search(r"[\u2028\u2029]", literal), invalid)
    try:
        return json.loads(literal)
    except json.JSONDecodeError:
        raise Unsupported(invalid) from None


def patch_path_size(path, operation, *, relative=False):
    path_size = len(path.encode())
    require(path_size < LINUX_PATH_MAX and path.startswith("/") != relative and path == path.strip() and all(
        part not in ("", ".", "..") for part in (path if relative else path[1:]).split("/")),
        f"invalid {operation} path")
    return path_size


def add_record(call_id, script, patch, result, step, response_check, capture):
    require(completed_code_mode(result), "invalid Add File completion envelope")
    context = step.get("extra", {})
    details = context.get("tool_call_details") if isinstance(context, dict) else None
    evidence = details.get(call_id) if isinstance(details, dict) else None
    require(isinstance(evidence, dict) and evidence.get("raw_arguments") == script,
            "missing or contradictory Add File raw_arguments")
    require(evidence.get("status") == "completed", "missing or contradictory Add File status")
    if capture:
        require(step.keys() == STANDALONE_STEP_FIELDS | STANDALONE_DESCRIPTIVE_FIELDS
                and step["source"] == "agent" and len(step["tool_calls"]) == 1
                and step["timestamp"] is not None and step["observation"].keys() == {"results"},
                "invalid Add File capture step")
        require(type(step["step_id"]) is int and type(step["llm_call_count"]) is int
                and isinstance(step["model_name"], str) and isinstance(step["message"], str),
                "invalid Add File capture step fields")
        require(valid_standalone_metrics(step["metrics"]), "invalid Add File capture metrics")
        require(step["tool_calls"][0].keys() == STANDALONE_REQUEST_FIELDS,
                "invalid Add File capture request")
        ids = ("api_call_id", "codex_turn_id")
        require(context.keys() == {*ids, "tool_call_details"}
                and all(isinstance(context[key], str) and context[key].strip() for key in ids),
                "invalid Add File capture step metadata")
        require(details.keys() == {call_id} and evidence.keys() == {"raw_arguments", "status"},
                "invalid Add File capture tool_call_details")
    path, body, size = check_add_patch(patch)
    require(not response_check, "missing Add File response comparison evidence; use --drop-response-check")
    return dict(operation_class="add", status="completed", path=path, stdin=body, stdin_bytes=size)


def patch_lines(patch, prefix, operation):
    require(edit_text(patch) and "\r" not in patch, f"invalid {operation} patch text")
    invalid = f"invalid {operation} patch"
    try:
        begin, header, *added, end = patch.removesuffix("\n").split("\n")
    except ValueError:
        raise Unsupported(invalid) from None
    require(begin == "*** Begin Patch" and header.startswith(prefix) and end == "*** End Patch", invalid)
    return header[len(prefix):], added


def check_add_patch(patch):
    path, added = patch_lines(patch, ADD_HEADER, "Add File")
    path_size = patch_path_size(path, "Add File")
    require(all(line.startswith("+") for line in added), "invalid Add File patch line")
    body = "".join(line[1:] + "\n" for line in added)
    size = len(body.encode())
    require(path_size + size + len(b"\0\0") <= MAX_EXEC_INPUT_BYTES, "Add File input exceeds the bound")
    return path, body, size


def update_record(call, script, patch, result, step, response_check):
    check_terminal_wrapper_evidence(call, script, step, "Update File", allow_missing_cached_tokens=False)
    require(completed_code_mode(result), "invalid Update File completion envelope")
    require(edit_text(patch) and "\r" not in patch, "invalid Update File patch text")
    invalid = "invalid Update File patch"
    try:
        _, header, marker, *lines, end = patch.removesuffix("\n").split("\n")
    except ValueError:
        raise Unsupported(invalid) from None
    require(marker == "@@" and end == "*** End Patch", invalid)
    path = header[len(UPDATE_HEADER):]
    size = patch_path_size(path, "Update File") + len(b"\0")
    chunks = []
    sections = (lines,)
    if "@@" in lines:
        split = lines.index("@@")
        sections = (lines[:split], lines[split + 1:])
    for section in sections:
        require(all(line and line[0] in " +-" for line in section)
                and any(line[0] in "+-" for line in section), invalid)
        before = "".join(line[1:] + "\n" for line in section if line[0] != "+")
        after = "".join(line[1:] + "\n" for line in section if line[0] != "-")
        require(before and (len(sections) == 1 or (after and before != after)), invalid)
        size += len(before.encode()) + len(after.encode()) + len(b"\0\0")
        chunks.append(dict(before=before, after=after))
    update, *second = chunks
    if second:
        require(update["before"] != second[0]["before"], invalid)
        update["second"] = second[0]
    require(size <= MAX_EXEC_INPUT_BYTES, "Update File input exceeds the bound")
    require(not response_check, "missing Update File response comparison evidence; use --drop-response-check")
    return dict(operation_class="update", status="completed", path=path, update=update)


def check_workdir(workdir):
    require(isinstance(workdir, str) and (workdir == "/" or (
        re.fullmatch(r"(?:/[a-zA-Z0-9._-]+)+", workdir)
        and not {".", ".."}.intersection(workdir.split("/"))
    )), "missing or invalid step.extra.cwd")


def raw_bash_argv(inputs):
    command = inputs.get("command")
    require(isinstance(command, str) and command and "\0" not in command,
            "missing or invalid arguments.command shell script")
    require(inputs.keys() <= {"command", "description", "timeout", "dangerouslyDisableSandbox"},
            "unrecognized Bash invocation fields")
    if "description" in inputs:
        require(isinstance(inputs["description"], str), "invalid Bash description")
    if "timeout" in inputs:
        timeout = inputs["timeout"]
        require(type(timeout) is int and timeout > 0, "invalid Bash timeout")
    if "dangerouslyDisableSandbox" in inputs:
        require(type(inputs["dangerouslyDisableSandbox"]) is bool, "invalid Bash dangerouslyDisableSandbox")
    return [BASH, "-c", command]


def same_json(left, right):
    if type(left) is type(right) is dict:
        return left.keys() == right.keys() and all(same_json(value, right[key]) for key, value in left.items())
    if type(left) is type(right) is list:
        return len(left) == len(right) and all(same_json(a, b) for a, b in zip(left, right))
    return type(left) is type(right) and left == right


def check_bash_git_operation(operation):
    invalid = "invalid Bash gitOperation"
    require(isinstance(operation, dict) and operation and operation.keys() <= {"commit", "push"}, invalid)
    if "commit" in operation:
        commit = operation["commit"]
        require(isinstance(commit, dict) and commit.keys() == {"kind", "sha"}
                and commit["kind"] == "committed" and isinstance(commit["sha"], str)
                and BASH_GIT_SHORT_SHA.fullmatch(commit["sha"]), invalid)
    if "push" in operation:
        push = operation["push"]
        require(isinstance(push, dict) and push.keys() == {"branch"}
                and isinstance(push["branch"], str) and push["branch"], invalid)


def bash_spill(call, result, extra, metadata, raw, outcome, response_check):
    invalid = "invalid or contradictory Bash stdout spill receipt"
    request_extra = call.get("extra", {})
    require(request_extra.get("tool_use_name") == "Bash" and "raw_arguments" in request_extra
            and result.keys() == {"source_call_id", "content", "extra"}
            and result["source_call_id"] == call["tool_call_id"]
            and extra.keys() == {"tool_result_is_error", "tool_result_metadata"}
            and metadata.keys() == {"raw_tool_result", "tool_use_result"}
            and raw.keys() == {"type", "tool_use_id", "is_error", "content"}
            and raw["type"] == "tool_result" and raw["is_error"] is False
            and extra["tool_result_is_error"] is False, invalid)
    rendered = {"noOutputExpected": False}
    override = call["arguments"].get("dangerouslyDisableSandbox", False)
    if override:
        rendered["dangerouslyDisableSandbox"] = True
    fields = {"stdout", "stderr", "interrupted", "isImage", "persistedOutputPath", "persistedOutputSize"}
    require(outcome.keys() == fields | rendered.keys()
            and all(outcome[key] is value for key, value in rendered.items())
            and outcome["interrupted"] is False and outcome["isImage"] is False, invalid)
    stdout, stderr = outcome["stdout"], outcome["stderr"]
    path, size = outcome["persistedOutputPath"], outcome["persistedOutputSize"]
    require(edit_text(path) and len(path.encode()) < LINUX_PATH_MAX
            and path.startswith("/") and path != "/" and path == path.strip() and not re.search(r"[\r\n]", path)
            and all(part not in {"", ".", ".."} for part in path[1:].split("/")), "invalid Bash stdout spill path")
    require(type(size) is int and 0 < size <= MAX_INT64, invalid)
    require(isinstance(stdout, str) and isinstance(stderr, str)
            and not re.search(r"[\ud800-\udfff]", stdout) and not re.search(r"[\ud800-\udfff]", stderr)
            and 0 < len(stdout.encode()) < size
            and (not stderr or (stderr.startswith("\n") and not stderr.startswith("\n\n") and not stderr.endswith("\n"))),
            invalid)
    label = format(Decimal(size) / BYTES_PER_KIB, ".1f").removesuffix(".0")
    header = (f"<persisted-output>\nOutput too large ({label}KB). Full output saved to: {path}\n\n"
              "Preview (first 2KB):\n")
    footer = "\n...\n</persisted-output>" + stderr
    content = raw["content"]
    require(content.startswith(header) and content.endswith(footer), invalid)
    preview = content[len(header):-len(footer)]
    cut = len(preview)
    require(0 < cut <= BASH_SPILL_PREVIEW_LIMIT and preview.isascii() and stdout.startswith(preview)
            and (cut == stdout.rfind("\n", 0, BASH_SPILL_PREVIEW_LIMIT)
                 or (cut == BASH_SPILL_PREVIEW_LIMIT and stdout[cut:cut + 1] not in {"", "\n"})), invalid)
    rendered.update(persistedOutputPath=path, persistedOutputSize=size)
    display = f"{content}\n\n[stdout]\n{stdout}"
    if stderr:
        display += f"\n[stderr]\n{stderr}"
    require(result["content"] == f"{display}\n[metadata] {json.dumps(rendered)}", invalid)
    require(not response_check, "missing Bash spill comparison evidence; use --drop-response-check")
    require(len(path.encode()) + len(call["arguments"]["command"].encode()) + BASH_SPILL_INPUT_OVERHEAD
            <= MAX_EXEC_INPUT_BYTES, "Bash stdout spill input exceeds the bound")
    return dict(path=path, recorded_size=size)


def proved_bash_background(call, result, extra, metadata, raw, outcome):
    call_id = call["tool_call_id"]
    if not (result.keys() == {"source_call_id", "content", "extra"}
            and result["source_call_id"] == raw.get("tool_use_id") == call_id
            and extra.keys() == {"tool_result_is_error", "tool_result_metadata"}
            and metadata.keys() == {"raw_tool_result", "tool_use_result"}
            and raw.keys() == {"type", "tool_use_id", "is_error", "content"}
            and raw["type"] == "tool_result"
            and extra["tool_result_is_error"] is raw["is_error"] is False):
        return False
    fields = {"stdout", "stderr", "interrupted", "isImage", "noOutputExpected",
              "backgroundTaskId", "assistantAutoBackgrounded"}
    hint = "dangerouslyDisableSandbox"
    rendered = {"noOutputExpected": False, "backgroundTaskId": outcome.get("backgroundTaskId"),
                "assistantAutoBackgrounded": False}
    if hint in call["arguments"]:
        if not (call["arguments"][hint] is outcome.get(hint) is True and outcome.keys() == fields | {hint}):
            return False
        rendered[hint] = True
    elif outcome.keys() != fields:
        return False
    if not (all(outcome[key] is False for key in ("interrupted", "isImage", "noOutputExpected",
                                                 "assistantAutoBackgrounded"))
            and all(isinstance(outcome[key], str) for key in ("stdout", "stderr"))):
        return False
    receipt = re.fullmatch(
        r"Command running in background with ID: (?P<handle>[^/\s\0]+)\. Output is being written to: "
        r"/(?:[^/\s\0]+/)*(?P<stem>[^/\s\0]+)\.output\. You will be notified when it completes\. "
        r"To check interim output, use Read on that file path\.", raw["content"])
    return (bool(receipt) and receipt["handle"] == receipt["stem"] == outcome["backgroundTaskId"]
            and result["content"] == f'{raw["content"]}\n\n[metadata] {json.dumps(rendered)}')


def bash_record(call, result, extra, metadata, context, response_check):
    request_only = result is None
    arguments = call["arguments"].copy()
    explicit_foreground = "run_in_background" in arguments
    require(arguments.pop("run_in_background", False) is False, "unsupported Bash run_in_background")
    argv = raw_bash_argv(arguments)
    workdir = context.get("cwd") if isinstance(context, dict) else None
    check_workdir(workdir)
    command = arguments["command"]
    record = dict(operation_class="exec", status="request_only" if request_only else "completed", path=BASH,
                  argv=argv, command=command, workdir=workdir, command_hash=digest(command.encode()),
                  stdin="", stdin_bytes=0)
    if request_only:
        require(not explicit_foreground, "Bash run_in_background requires foreground execution evidence")
        return record
    raw = metadata.get("raw_tool_result")
    require(isinstance(raw, dict) and raw.get("tool_use_id") == call["tool_call_id"],
            "missing or unlinked Bash raw_tool_result")
    error = extra.get("tool_result_is_error")
    require(type(error) is bool and raw.get("is_error") is error
            and metadata.get("is_error", error) is error, "invalid or contradictory Bash error flags")
    content = raw.get("content")
    require(isinstance(content, str), "missing or invalid Bash raw_tool_result.content")
    outcome = metadata.get("tool_use_result")
    if isinstance(outcome, dict) and {"persistedOutputPath", "persistedOutputSize"} & outcome.keys():
        record["stdout_spill"] = bash_spill(call, result, extra, metadata, raw, outcome, response_check)
        return record
    record["harbor_tool_error"] = error
    if error:
        has_approval_list = content.startswith(BASH_APPROVAL_HEADER)
        if has_approval_list or (BASH_EXPLICIT_APPROVAL_RECEIPTS.fullmatch(content) and edit_text(content)):
            if has_approval_list:
                operations = content.removeprefix(BASH_APPROVAL_HEADER)
                require(operations and operations[0].isspace() and operations.strip() and edit_text(operations),
                        "invalid Bash approval refusal operation list")
            require("tool_use_result" not in metadata or outcome == "Error: " + content,
                    "contradictory Bash approval refusal metadata")
            require(not explicit_foreground, "Bash run_in_background requires foreground execution evidence")
            return None
        exit_code = re.fullmatch(r"Exit code ([0-9]{1,3})", content.partition("\n")[0])
        require(exit_code and 0 < int(exit_code[1]) <= MAX_EXIT_CODE,
                "Bash result does not establish a dispatched exit")
        require("tool_use_result" not in metadata or outcome == "Error: " + content,
                "Bash exit contradicts tool_use_result")
        record["exit_code"] = int(exit_code[1])
        missing = "harbor_output"
    else:
        require(isinstance(outcome, dict) and outcome.get("interrupted") is False,
                 "Bash result does not establish an uninterrupted exit")
        if not outcome.keys() <= {"stdout", "stderr", "interrupted", "isImage", "noOutputExpected",
                                  "dangerouslyDisableSandbox", "returnCodeInterpretation", "gitOperation"}:
            if proved_bash_background(call, result, extra, metadata, raw, outcome):
                raise Unsupported("unsupported Bash run_in_background")
            raise Unsupported("unrecognized Bash result fields")
        if "gitOperation" in outcome:
            check_bash_git_operation(outcome["gitOperation"])
        if "returnCodeInterpretation" in outcome:
            interpretation = outcome["returnCodeInterpretation"]
            require(isinstance(interpretation, str) and interpretation, "invalid Bash returnCodeInterpretation")
        stdout, stderr = outcome.get("stdout"), outcome.get("stderr")
        require(isinstance(stdout, str) and isinstance(stderr, str) and not (response_check and stdout and stderr),
                "invalid or ambiguous Bash output streams")
        no_output_expected = outcome.get("noOutputExpected", False)
        require(outcome.get("isImage", False) is False
                and (no_output_expected is False or (not response_check and no_output_expected is True)),
                "invalid Bash output mode")
        if "dangerouslyDisableSandbox" in outcome:
            override = outcome["dangerouslyDisableSandbox"]
            require(type(override) is bool and arguments.get("dangerouslyDisableSandbox", override) is override,
                    "Bash result dangerouslyDisableSandbox contradicts request")
        output = stdout + stderr
        stderr_display = not stdout and content and not content[0].isspace() and stderr == "\n" + content
        require(content == output or stderr_display or (not output and content == "(Bash completed with no output)"),
                 "Bash output contradicts raw_tool_result.content")
        record["harbor_output"] = output
        missing = "exit_code"
    require(not response_check, f"missing {missing} comparison evidence; use --drop-response-check")
    return record


def read_record(call, result, extra, metadata, response_check):
    arguments = call["arguments"]
    whole = arguments.keys() == {"file_path"}
    eof = arguments.keys() == {"file_path", "offset"}
    require(whole or eof or arguments.keys() in ({"file_path", "limit"}, {"file_path", "offset", "limit"}),
            "Read requires file_path with optional offset and limit")
    # The live line window accepts MAX_INT64 without adding it to the offset.
    path, limit = arguments["file_path"], arguments.get("limit", MAX_INT64)
    offset = arguments.get("offset", DEFAULT_READ_OFFSET)
    require(isinstance(path, str) and path.startswith("/") and "\0" not in path, "invalid Read file_path")
    require(whole or all(type(value) is int and 0 < value <= MAX_INT64 for value in (offset, limit)),
            "invalid Read window")
    complete = result is not None and complete_read_result(call, result, extra, metadata, path, offset, limit, whole)
    require(not eof or complete, "Read offset requires linked EOF evidence")
    require(not response_check, "missing response_sha256 byte-exact Read comparison evidence; use --drop-response-check")
    record = dict(operation_class="read", status="completed" if complete else "request_only", path=path)
    if whole:
        record["max_bytes"] = 0  # ReadFile uses zero for no byte limit.
    else:
        record.update(first_line=offset, max_lines=limit)
    return record


def check_read_display(content):
    require(not isinstance(content, str) or not (
        content.startswith("<tool_use_error>") or content.endswith(ATIF_TOOL_FAILURE_TRAILER)
    ), "expected a successful Read receipt, got a tool error")


def check_token_capped_read(raw, rendered, outcome, first, count, total):
    invalid = "invalid or contradictory token-cap Read display"
    display = raw.get("content")
    require(raw.get("type") == "tool_result" and isinstance(display, str)
            and isinstance(rendered, str), invalid)
    notice, _, rows = display.partition("\n\n")
    match = READ_TOKEN_NOTICE.fullmatch(notice)
    require(match, invalid)
    shown_first, last, shown_total, tokens, cap, next_line, limit = match.groups()
    require((shown_first, last, shown_total, next_line, limit) ==
            tuple(map(str, (first, first + count - 1, total, first + count, count)))
            and (len(tokens), tokens) > (len(cap), cap), invalid)
    body = outcome["file"]["content"]
    require(rows == "\n".join(f"{line}\t{text}" for line, text in enumerate(body.split("\n"), first)), invalid)
    prefix = display + "\n\n[metadata] "
    require(rendered.startswith(prefix), invalid)
    repeated = rendered[len(prefix):]
    require("\n" not in repeated and "\r" not in repeated, invalid)
    try:
        repeated = json_object(repeated)
    except ValueError:
        raise Unsupported(invalid) from None
    require(same_json(outcome, repeated), invalid)


def complete_read_result(call, result, extra, metadata, path, offset, limit, whole):
    require(extra.get("tool_result_is_error", False) is False and metadata.get("is_error", False) is False,
            "invalid or contradictory successful Read result flags")
    outcome = metadata.get("tool_use_result", {})
    require(isinstance(outcome, dict), "invalid Read structured result")
    kind = outcome.get("type")
    media = whole and kind in ("image", "pdf")
    raw = metadata.get("raw_tool_result", {})
    if "raw_tool_result" in metadata:
        require(isinstance(raw, dict) and raw.get("tool_use_id") == call["tool_call_id"]
                and raw.get("is_error", False) is False
                and (isinstance(raw.get("content"), str)
                     or (media and isinstance(raw.get("content"), list))),
                "invalid or unlinked Read raw_tool_result")
    rendered = result.get("content")
    check_read_display(rendered)
    content = raw.get("content")
    check_read_display(content)
    if isinstance(content, list):
        require(content, "empty Read raw_tool_result blocks")
        for block in content:
            require(isinstance(block, dict), "invalid Read raw_tool_result block")
            if block.get("type") == "text":
                text = block.get("text")
                check_read_display(text)
                require(kind == "pdf" and isinstance(text, str), "Read raw_tool_result block differs from receipt")
            else:
                require(block.get("type") == kind, "Read raw_tool_result block differs from receipt")
    flags = [evidence[key] for evidence in (result, extra, metadata, raw)
             for key in ("truncated", "is_truncated", "isTruncated") if key in evidence]
    require(all(type(flag) is bool for flag in flags), "invalid truncated Read flag")
    file = outcome.get("file", {})
    # Detect displaced notices, but validate the original displays.
    token_cap = (isinstance(file, dict) and READ_TOKEN_CAP_FIELD in file) or any(
        isinstance(display, str) and display.lstrip("\n").startswith(READ_TOKEN_NOTICE_PREFIX)
        for display in (content, rendered)
    )
    if token_cap:
        require(kind == "text" and isinstance(file, dict) and file.get(READ_TOKEN_CAP_FIELD) is True
                and all(flags), "invalid token-cap Read marker")
        require(whole, "token-cap Read requires a path-only request")
    if "tool_use_result" not in metadata:
        return False
    if media or kind == "file_unchanged":
        require(isinstance(file, dict) and not (file.keys() & {"startLine", "numLines", "totalLines"}),
                "invalid Read text result fields on a non-text receipt")
        require(all(evidence.get("filePath", path) == path for evidence in (outcome, file)),
                "Read result path differs from request")
        return False
    require(kind == "text" and outcome.keys() == {"type", "file"}, "unsupported Read text result")
    fields = {"filePath", "content", "startLine", "numLines", "totalLines"}
    if token_cap:
        fields.add(READ_TOKEN_CAP_FIELD)
    require(isinstance(file, dict) and file.keys() == fields
            and edit_text(file["content"]), "invalid Read text file evidence")
    require(file["filePath"] == path, "Read result path differs from request")
    first, count, total = (file[key] for key in ("startLine", "numLines", "totalLines"))
    require(all(type(value) is int and 0 < value <= MAX_INT64 for value in (first, count, total))
            and first == offset and count <= min(limit, total - offset + 1),
            "Read result range differs from request")
    content = file["content"]
    lines = content.count("\n") + DEFAULT_READ_OFFSET
    minimum = lines - content.endswith("\n")
    require(minimum <= count, "Read result line count differs from content")
    if token_cap:
        require(count == minimum == lines and count < total, "invalid token-cap Read extent")
        check_token_capped_read(raw, rendered, outcome, first, count, total)
        return False
    return count == min(limit, total - offset + 1) and count <= lines and not any(flags)


def edit_text(value):
    return isinstance(value, str) and not re.search(r"[\0\ud800-\udfff]", value)


def edit_hunk(hunk, last):
    invalid = "invalid Edit patch hunk"
    require(isinstance(hunk, dict) and hunk.keys() == {"oldStart", "newStart", "oldLines", "newLines", "lines"},
            invalid)
    require(all(type(hunk[key]) is int and 0 <= hunk[key] <= MAX_EDIT_BYTES + 1
                for key in ("oldStart", "newStart", "oldLines", "newLines")), invalid)
    require(isinstance(hunk["lines"], list), invalid)
    before, after, terminated, previous = [], [], set(), ""
    for row in hunk["lines"]:
        require(edit_text(row) and row and "\n" not in row, invalid)
        if row == r"\ No newline at end of file":
            require(previous, invalid)
            for side, parts in (("-", before), ("+", after)):
                if previous in (side, " "):
                    parts[-1] = parts[-1].removesuffix("\n")
                    terminated.add(side)
            previous = ""
            continue
        previous = row[0]
        require(previous in (" ", "-", "+"), invalid)
        for side, parts in (("-", before), ("+", after)):
            if previous in (side, " "):
                require(side not in terminated, invalid)
                parts.append(row[1:] + "\n")
    require(len(before) == hunk["oldLines"] and len(after) == hunk["newLines"], invalid)
    require(hunk["oldStart"] > 0 and hunk["newStart"] > 0, invalid)
    require(not terminated or last, "Edit patch continues after EOF")
    return dict(old_start=hunk["oldStart"], new_start=hunk["newStart"],
                before="".join(before), after="".join(after))


def edit_common_prefix(before, after):
    return next((i for i, (a, b) in enumerate(zip(before, after)) if a != b), min(len(before), len(after)))


def single_edit_matches(before, after, old, new):
    if len(after) != len(before) - len(old) + len(new):
        return None
    # Only consider offsets that leave the shared prefix and suffix unchanged.
    prefix = edit_common_prefix(before, after)
    suffix = next((i for i, (a, b) in enumerate(zip(reversed(before), reversed(after))) if a != b),
                  min(len(before), len(after)))
    first = max(0, len(before) - suffix - len(old))
    end = prefix + len(old)
    match = before.find(old, first, end)
    found = None
    while match >= 0:
        if after.startswith(new, match):
            if found is not None:
                return None
            found = match
        match = before.find(old, match + 1, end)
    return found


def edit_line_count(text):
    return text.count("\n") + bool(text and not text.endswith("\n"))


def edit_witness(hunks, old, new, offset):
    line, before, after = hunks[0]
    prefix = old[:max(0, -offset)]
    if prefix and (not prefix.endswith(b"\n") or prefix.count(b"\n") >= line):
        return False
    old_parts, new_parts = [prefix], [prefix]
    old_at = max(0, -offset)
    start = max(0, offset)
    # Only request bytes can supply lines omitted between hunks.
    for next_line, next_before, next_after in hunks[1:]:
        old_parts.append(before)
        new_parts.append(after)
        old_at += len(before)
        gap_start = gap_end = old_at - start
        before_lines = before.count(b"\n") + bool(before and not before.endswith(b"\n"))
        for _ in range(next_line - line - before_lines):
            newline = old.find(b"\n", gap_end)
            if newline < 0:
                return False
            gap_end = newline + 1
        gap = old[gap_start:gap_end]
        old_parts.append(gap)
        new_parts.append(gap)
        old_at += len(gap)
        line, before, after = next_line, next_before, next_after
    old_parts.append(before)
    new_parts.append(after)
    suffix = old[old_at + len(before) - start:]
    if suffix and any(part and not part.endswith(b"\n") for part in (before, after)):
        return False
    old_parts.append(suffix)
    new_parts.append(suffix)
    preimage = b"".join(old_parts)
    return (preimage.startswith(old, start)
            and preimage[:start] + new + preimage[start + len(old):] == b"".join(new_parts))


def edit_patch_offset(hunks, old, new, size):
    line, before, after = hunks[0]
    if len(hunks) == 1:
        offset = single_edit_matches(before, after, old, new)
        if offset is not None:
            return offset
    invalid = "Edit patch contradicts replacement or has ambiguous placement"
    require(sum(len(after) - len(before) for _, before, after in hunks) == len(new) - len(old), invalid)
    first = -edit_common_prefix(old, new) if line > 1 else 0
    last = edit_common_prefix(before, after)
    work = MAX_EDIT_BYTES * EDIT_PROOF_PASSES
    found = None
    # ponytail: Charge each candidate for one input pass. Index alignments if this bound rejects useful patches.
    for offset in range(first, last + 1):
        if offset < 0 and old[-offset - 1] != ord("\n"):
            continue
        work -= size
        require(work >= 0, "Edit patch matching exceeds the bound")
        if edit_witness(hunks, old, new, offset):
            require(found is None, invalid)
            found = offset
    require(found is not None, invalid)
    return found


def edit_snapshot_postimage(snapshot, hunks, at):
    if not 0 <= at <= len(snapshot) or (at and snapshot[at - 1] != ord("\n")):
        return None
    line, cursor = hunks[0][0], 0
    patched = []
    for next_line, before, after in hunks:
        for _ in range(line, next_line):
            newline = snapshot.find(b"\n", at)
            if newline < 0:
                return None
            at = newline + 1
        end = at + len(before)
        if not snapshot.startswith(before, at) or (end != len(snapshot) and any(
                part and not part.endswith(b"\n") for part in (before, after))):
            return None
        patched.extend((snapshot[cursor:at], after))
        cursor = at = end
        line = next_line + before.count(b"\n") + bool(before and not before.endswith(b"\n"))
    return b"".join(patched + [snapshot[cursor:]])


def check_edit_snapshot(snapshot, hunks, old, new, replace_all, offset, size):
    invalid = "Edit snapshot contradicts request or patch"
    require(edit_text(snapshot), "invalid Edit snapshot")
    snapshot = snapshot.encode()
    require(len(snapshot) <= MAX_EDIT_BYTES, "Edit snapshot exceeds the bound")
    if replace_all:
        count = snapshot.count(old)
        require(count > 0, invalid)
        require(len(snapshot) + count * (len(new) - len(old)) <= MAX_EDIT_BYTES,
                "Edit snapshot replacement exceeds the bound")
        if hunks:
            at = 0
            for _ in range(1, hunks[0][0]):
                newline = snapshot.find(b"\n", at)
                require(newline >= 0, invalid)
                at = newline + 1
            require(edit_snapshot_postimage(snapshot, hunks, at) == snapshot.replace(old, new), invalid)
        return
    require(len(snapshot) + len(new) - len(old) <= MAX_EDIT_BYTES,
            "Edit snapshot replacement exceeds the bound")
    start = snapshot.find(old)
    if not hunks:
        require(start >= 0 and snapshot.find(old, start + 1) < 0, invalid)
        return
    work = MAX_EDIT_BYTES * EDIT_PROOF_PASSES
    placement = None
    # Check the relative hunk layout at each match before checking absolute lines.
    while start >= 0:
        work -= size + len(snapshot)
        require(work >= 0, "Edit snapshot matching exceeds the bound")
        at = start - offset
        patched = edit_snapshot_postimage(snapshot, hunks, at)
        if patched is not None and patched == snapshot[:start] + new + snapshot[start + len(old):]:
            require(placement is None, "Edit snapshot placement is ambiguous")
            placement = at
        start = snapshot.find(old, start + 1)
    require(placement is not None and snapshot.count(b"\n", 0, placement) + 1 == hunks[0][0], invalid)


def recover_edit_hunk(snapshot, hunk, old, new):
    invalid = "Edit patch contradicts replacement or has ambiguous placement"
    require(edit_text(snapshot), "invalid Edit snapshot")
    snapshot = snapshot.encode()
    delta = len(new) - len(old)
    require(len(snapshot) <= MAX_EDIT_BYTES, "Edit snapshot exceeds the bound")
    require(len(snapshot) + delta <= MAX_EDIT_BYTES, "Edit snapshot replacement exceeds the bound")
    start = snapshot.find(old)
    require(start >= 0 and snapshot.find(old, start + 1) < 0,
            "Edit indentation recovery requires one literal snapshot match")
    postimage = snapshot[:start] + new + snapshot[start + len(old):]
    prefix = edit_common_prefix(snapshot, postimage)
    suffix = edit_common_prefix(snapshot[::-1], postimage[::-1])
    line = 1
    at = end = 0
    for _ in range(edit_line_count(hunk["before"])):
        require(end < len(snapshot), invalid)
        end = snapshot.find(b"\n", end) + 1 or len(snapshot)
    before, after = hunk["before"].encode(), hunk["after"].encode()
    work = MAX_EDIT_BYTES * EDIT_PROOF_PASSES
    recovered = None
    # Check line windows with exact bytes outside the hunk before using the recorded line.
    while at <= prefix:
        after_end = end + delta
        if (end >= len(snapshot) - suffix and after_end >= at
                and (after_end in (at, len(postimage)) or postimage[after_end - 1:after_end] == b"\n")
                and end - at <= len(before) and after_end - at <= len(after)):
            work -= EDIT_FIELD_OVERHEAD + len(before) + len(after)
            require(work >= 0, "Edit patch matching exceeds the bound")
            exact_before, exact_after = snapshot[at:end], postimage[at:after_end]
            if EDIT_LEADING_TAB.sub(b"  ", exact_before) == before and EDIT_LEADING_TAB.sub(b"  ", exact_after) == after:
                require(recovered is None, "Edit snapshot placement is ambiguous")
                recovered = dict(old_start=line, new_start=line, before=exact_before.decode(),
                                 after=exact_after.decode())
        if end == len(snapshot):
            break
        newline = snapshot.find(b"\n", at)
        if newline < 0:
            break
        at = newline + 1
        end = snapshot.find(b"\n", end) + 1 or len(snapshot)
        line += 1
    require(recovered is not None and recovered["old_start"] == hunk["old_start"] == hunk["new_start"], invalid)
    return recovered


def edit_record(call, extra, metadata, response_check, outer_content):
    arguments = call["arguments"]
    require(arguments.keys() == {"file_path", "old_string", "new_string", "replace_all"},
            "invalid Edit arguments")
    path, old, new, replace_all = (arguments[key] for key in ("file_path", "old_string", "new_string", "replace_all"))
    require(edit_text(path) and path.startswith("/") and all(
        part not in ("", ".", "..") for part in path[1:].split("/")), "invalid Edit file_path")
    require(edit_text(old) and edit_text(new) and type(replace_all) is bool,
            "invalid Edit text or replacement mode")
    raw = metadata["raw_tool_result"]
    suffix = " (file state is current in your context — no need to Read it back)"
    success = {f"The file {path} has been updated successfully.{suffix}"}
    if replace_all:
        success.add(f"The file {path} has been updated. All occurrences were successfully replaced.{suffix}")
    require(isinstance(raw, dict) and raw.get("type") == "tool_result"
            and raw.get("tool_use_id") == call["tool_call_id"]
            and isinstance(raw.get("content"), str) and raw["content"] in success,
            "invalid or unlinked Edit raw_tool_result")
    require(all(fields.get(key, False) is False for fields, key in (
        (extra, "tool_result_is_error"), (metadata, "is_error"), (raw, "is_error")
    )), "invalid or contradictory Edit success flags")
    edit = dict(old_string=old, new_string=new, replace_all=replace_all)
    size = EDIT_FIELD_OVERHEAD + len(path.encode()) + len(old.encode()) + len(new.encode())
    hunks = []
    outcome = metadata.get("tool_use_result")
    repeated = dict(filePath=path, oldString=old, newString=new, replaceAll=replace_all, userModified=False)
    require(isinstance(outcome, dict) and "originalFile" in outcome
            and outcome.keys() <= repeated.keys() | {"structuredPatch", "originalFile"}
            and all(key in outcome and same_json(value, outcome[key]) for key, value in repeated.items()),
            "Edit result is missing, contradicts request, or has unsupported fields")
    patch = outcome.get("structuredPatch", [])
    require(isinstance(patch, list), "invalid Edit patch")
    single_hunk = 1
    first_line = 1
    if not old:
        require(not replace_all and outcome["originalFile"] == "" and len(patch) == single_hunk,
                "invalid empty-old Edit evidence")
    old_end = new_end = first_line
    for index, value in enumerate(patch):
        hunk = edit_hunk(value, last=index == len(patch) - 1)
        before, after = hunk["before"], hunk["after"]
        size += EDIT_FIELD_OVERHEAD + len(before.encode()) + len(after.encode())
        require(size <= MAX_EDIT_BYTES, "Edit input exceeds the bound")
        gap = hunk["old_start"] - old_end
        require(gap >= 0 and hunk["new_start"] - new_end == gap, "invalid Edit patch positions")
        old_end = hunk["old_start"] + edit_line_count(before)
        new_end = hunk["new_start"] + edit_line_count(after)
        require(before != after, "Edit patch contradicts replacement")
        if replace_all:
            count = before.count(old)
            require(count > 0 and len(after) == len(before) + count * (len(new) - len(old))
                    and before.replace(old, new) == after, "Edit patch contradicts replacement")
        hunks.append(hunk)
    require(size <= MAX_EDIT_BYTES, "Edit input exceeds the bound")
    if not old:
        hunk = hunks[0]
        require(hunk["old_start"] == hunk["new_start"] == first_line and hunk["before"] == ""
                and new.endswith("\n") and hunk["after"] == new
                and all(row.startswith("+") for row in patch[0]["lines"]),
                "invalid empty-old Edit addition hunk")
        require(not (isinstance(outer_content, str) and outer_content.endswith(ATIF_TOOL_FAILURE_TRAILER)),
                "contradictory empty-old Edit success")
        require(not response_check, "missing WriteFile comparison evidence; use --drop-response-check")
        edit["hunks"] = hunks
        return dict(operation_class="edit", status="completed", path=path, edit=edit)
    require(hunks or not response_check, "missing Edit patch comparison evidence; use --drop-response-check")
    byte_hunks = [(h["old_start"], h["before"].encode(), h["after"].encode()) for h in hunks]
    old_bytes, new_bytes = old.encode(), new.encode()
    snapshot = outcome["originalFile"]
    if len(hunks) == single_hunk and not replace_all and snapshot is not None:
        _, before, after = byte_hunks[0]
        if len(after) - len(before) != len(new_bytes) - len(old_bytes):
            hunks[0] = recover_edit_hunk(snapshot, hunks[0], old_bytes, new_bytes)
            exact_before, exact_after = hunks[0]["before"].encode(), hunks[0]["after"].encode()
            size += len(exact_before) + len(exact_after) - len(before) - len(after)
            byte_hunks[0] = (hunks[0]["old_start"], exact_before, exact_after)
    offset = edit_patch_offset(byte_hunks, old_bytes, new_bytes, size) if hunks and not replace_all else 0
    if snapshot is not None:
        check_edit_snapshot(snapshot, byte_hunks, old_bytes, new_bytes, replace_all, offset, size)
    if hunks:
        edit["hunks"] = hunks
    return dict(operation_class="edit", status="completed", path=path, edit=edit)


def convert(trial, response_check):
    occurrence = trial.name
    # Go uses a bridge child to distinguish an occurrence from a run root.
    require(occurrence != "bridge", "reserved trial directory name")
    require(occurrence not in {"", ".", "..", "run-result.json"} and "\\" not in occurrence,
            "invalid trial directory name")
    config = load_json(trial / "config.json")
    agent_name = config["agent"]["name"]
    require(isinstance(agent_name, str) and agent_name.strip(), "config.json: invalid agent.name")
    result = load_json(trial / "result.json", json.JSONDecoder(
        object_pairs_hook=unique_fields, parse_float=Decimal))
    task = result["task_id"]["name"]
    run = config["job_id"]
    package = config["task"].get("ref")
    require(config["trial_name"] == result["trial_name"] == occurrence
            and isinstance(run, str) and run and result["config"]["job_id"] == run
            and result["agent_info"]["name"] == agent_name
            and isinstance(task, str) and task and "/" not in task
            and config["task"]["name"] == result["task_name"] == f"terminal-bench/{task}",
            "trial identity differs between config and result")
    require(config["task"]["source"] == result["source"] == TERMINAL_BENCH, "unsupported benchmark source")
    lock = trial / "lock.json"
    if os.path.lexists(lock):
        task_lock = load_json(lock)["task"]
        require(task_lock.get("name") == config["task"]["name"] and task_lock.get("source") == TERMINAL_BENCH
                and task_lock.get("type") == "package", "lock.json: unsupported task package or identity mismatch")
        locked = task_lock.get("digest")
        require(package is None or locked == package, "lock.json: task package digest differs from config")
        package = locked
    for reference in (package, result["task_id"].get("ref")):
        if reference is not None:
            require(isinstance(reference, str) and re.fullmatch(r"sha256:[0-9a-f]{64}", reference),
                    "unsupported task package reference")
            require(package is None or reference == package, "task package digest differs between sources")
            package = reference
    completed = timestamp(result["agent_execution"]["finished_at"])
    started_at = result["agent_execution"].get("started_at")
    started = timestamp(started_at) if started_at is not None else None
    require(started is None or started[1] <= completed[1], "agent phase end is before phase start")
    thread, calls = atif_calls(trial / "agent" / "trajectory.json", started, completed, response_check, result["agent_info"])
    anchor = (calls[0][2] or started) if calls else None
    records = []
    targets = []
    call_bytes = 0
    for sequence, (record, call_id, target) in enumerate(calls, 1):
        try:
            if target is not None and anchor is not None:
                require(MIN_DURATION_NS <= target[1] - anchor[1] <= MAX_DURATION_NS,
                        "start offset exceeds Go duration limit")
            bound = dict(record, sequence=sequence, run_id=run, task_id=occurrence,
                         sandbox_id=thread, tool_call_id=call_id)
            if record["operation_class"] not in {"wrapper", "foreground_wrapper"}:
                bound["stdin_encoding"] = "utf-8"
            if target is not None:
                bound["step_target_at"] = target[0]
            line = encoded(bound)
            require(len(line) <= MAX_RECORD_BYTES + len(b"\n"), "call record exceeds ARIES size limit")
            call_bytes += staged_call_size(record, sequence, call_id, target)
            records.append(line)
            if target is not None:
                targets.append((target[1], call_id))
        except (ValueError, KeyError, TypeError, AttributeError) as error:
            reason = str(error) if isinstance(error, Unsupported) else "incomplete or invalid call fields"
            raise Unsupported(f"call {call_id}: {reason}") from None
    require(anchor is None or completed[1] - anchor[1] <= MAX_DURATION_NS,
            "final wait exceeds Go duration limit")
    grades = recorded_grades(result)
    schedule = {"phase_end": canonical_plan_time(completed[0])}
    if started is not None:
        schedule["phase_start"] = canonical_plan_time(started[0])
    if anchor is not None:
        schedule["source_at"] = canonical_plan_time(anchor[0])
    plan_bytes = staged_plan_size(run, occurrence, package, grades, schedule, len(records), call_bytes)
    require(plan_bytes <= MAX_PLAN_BYTES, "staged plan exceeds ARIES size limit")
    require(sum(map(len, records)) <= MAX_LOG_BYTES, "call log exceeds ARIES size limit")
    log = b"".join(records)
    entry = {"task_id": occurrence}
    if grades:
        entry["evaluation"] = dict(grades, status="succeeded")
    runtime = dict(schema_version=SOURCE_SCHEMA, replay_ready=True, origin_type="harbor", run_id=run,
                   occurrence_id=occurrence, task_id=task, benchmark_type="terminalbench2", SandboxID=thread,
                   harness_completed_at=completed[0], response_check=response_check,
                   tool_calls_bytes=len(log), tool_calls_sha256=digest(log))
    if started is not None:
        runtime["agent_started_at"] = started[0]
    if package is not None:
        runtime["task_package_digest"] = package
    metadata = encoded(runtime)
    require(len(metadata) <= MAX_METADATA_BYTES, "metadata exceeds ARIES size limit")
    return run, entry, metadata, log, anchor, completed[1] if calls else None, plan_bytes, targets


def write_private(path, data):
    with os.fdopen(os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, PRIVATE_FILE), "wb") as file:
        os.fchmod(file.fileno(), PRIVATE_FILE)
        file.write(data)


def publish(output, trials, response_check, run=None):
    with tempfile.TemporaryDirectory(prefix=".harbor-", dir=output.parent) as temporary:
        stage = Path(temporary)
        stage.chmod(PRIVATE_DIR)
        entries = []
        for trial in trials:
            try:
                trial_run, entry, runtime, calls, anchor, completed, plan_bytes, targets = convert(trial, response_check)
                if run is None:
                    run = trial_run
                require(trial_run == run, "trial job ID differs from run result")
            except (ValueError, KeyError, TypeError, AttributeError) as error:
                reason = str(error) if isinstance(error, Unsupported) else "incomplete or invalid Harbor fields"
                raise Unsupported(f"trial {trial.name!r}: {reason}") from None
            bridge = stage / trial.name / "bridge"
            for directory in (bridge.parent, bridge):
                directory.mkdir(mode=PRIVATE_DIR)
                directory.chmod(PRIVATE_DIR)
            write_private(bridge / "runtime.json", runtime)
            write_private(bridge / "tool-calls.jsonl", calls)
            del calls
            entries.append((anchor, entry, completed, plan_bytes, targets))
        entries.sort(key=lambda item: (item[0] is None, item[0][1] if item[0] else None, item[1]["task_id"]))
        origin = entries[0][0]
        for anchor, entry, completed, plan_bytes, targets in entries:
            if completed is None:
                continue
            trial_label = f"trial {entry['task_id']!r}"
            # Match Go preflight before the caller has a replay clock.
            if len(entries) > 1:
                plan_bytes += REPLAY_ORIGIN_BYTES
            if origin is not None:
                plan_bytes += encoded_origin_size(origin) - encoded_origin_size(anchor)
                require(MIN_DURATION_NS <= completed - origin[1] <= MAX_DURATION_NS,
                        f"{trial_label}: global phase end exceeds Go duration limit")
                for target, call_id in targets:
                    shared = target - origin[1]
                    label = f"{trial_label}, call {call_id}"
                    require(MIN_DURATION_NS <= shared <= MAX_DURATION_NS,
                            f"{label}: global call offset exceeds Go duration limit")
            require(plan_bytes <= MAX_PLAN_BYTES, f"{trial_label}: global plan exceeds ARIES size limit")
        index = encoded(dict(run_id=run, tasks=[item[1] for item in entries]))
        require(len(index) <= MAX_METADATA_BYTES, "run index exceeds ARIES size limit")
        write_private(stage / "run-result.json", index)
        # Linux renameat2 publishes atomically without replacing even an empty directory.
        rename = getattr(ctypes.CDLL(None, use_errno=True), "renameat2", None)
        require(rename is not None, "atomic publication requires Linux renameat2")
        at_fdcwd, rename_noreplace = -100, 1
        if rename(at_fdcwd, os.fsencode(stage), at_fdcwd, os.fsencode(output.absolute()), rename_noreplace):
            error = ctypes.get_errno()
            raise OSError(error, os.strerror(error))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sources = parser.add_mutually_exclusive_group(required=True)
    sources.add_argument("--harbor-trial", type=Path)
    sources.add_argument("--harbor-run", type=Path)
    parser.add_argument("--output-dir", required=True, type=Path)
    parser.add_argument("--drop-response-check", action="store_true",
                        help="allow missing historical response comparison fields")
    args = parser.parse_args()
    output = args.output_dir
    response_check = not args.drop_response_check
    try:
        require(not os.path.lexists(output), "output directory already exists")
        output_parent = output.parent.resolve(strict=True)
        output = output_parent / output.name
        if args.harbor_trial is not None:
            trial = args.harbor_trial.absolute()
            if output_parent in {trial.parent.resolve(), trial.resolve().parent}:
                parent_result = {}
                with suppress(Unsupported):
                    parent_result = load_json(output_parent / "result.json")
                require("n_total_trials" not in parent_result, "output directory would become a Harbor trial")
            publish(output, [trial], response_check)
        else:
            root = args.harbor_run.resolve(strict=True)
            require(output_parent != root, "output directory would become a Harbor trial")
            result = load_json(root / "result.json")
            run = result.get("id")
            require(isinstance(run, str) and run, "invalid run result ID")
            started, finished = (job_time(result, field) for field in ("started_at", "finished_at"))
            require((started.tzinfo is None) == (finished.tzinfo is None), "run timestamps mix local time and offsets")
            require(finished >= started, "run finished_at is before started_at")
            trials = sorted(path for path in root.iterdir() if path.is_dir())
            require(trials, "run has no trial directories")
            check_job_counts(result, len(trials))
            publish(output, trials, response_check, run)
    except (Unsupported, OSError) as error:
        reason = str(error) if isinstance(error, Unsupported) else error.strerror
        source = args.harbor_run if args.harbor_run is not None else args.harbor_trial
        print(f"{source.name!r}: {reason}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
