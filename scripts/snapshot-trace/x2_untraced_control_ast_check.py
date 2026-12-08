"""Mechanical AST check of the X2 untraced-control pilot.py against the frozen X2 pilot.py.

Usage: python3 -B X2-untraced-control-ast-check.py X2_PILOT NEW_PILOT
"""
import ast
import hashlib
import json
import sys
import tempfile
from pathlib import Path

x2_path, new_path = sys.argv[1:3]
x2_src = Path(x2_path).read_text()
new_src = Path(new_path).read_text()
x2_lines, new_lines = x2_src.splitlines(), new_src.splitlines()
assert len(x2_lines) == 101, len(x2_lines)
assert len(new_lines) == 105, len(new_lines)
compile(new_src, new_path, 'exec')

# 1. The If node with test MODE == 'off'.
new_tree = ast.parse(new_src)
wanted = ast.dump(ast.parse("MODE == 'off'", mode='eval').body)
found = [n for n in ast.walk(new_tree) if isinstance(n, ast.If) and ast.dump(n.test) == wanted]
assert len(found) == 1, len(found)
node = found[0]
assert len(node.body) == 1, [type(s).__name__ for s in node.body]
stmt = node.body[0]
assert isinstance(stmt, ast.Expr) and isinstance(stmt.value, ast.Call), ast.dump(stmt)[:80]
assert stmt.value.func.attr == 'write_text', ast.dump(stmt.value.func)
assert "'freight-live-pins.json'" in ast.get_source_segment(new_src, stmt)
assert new_lines[stmt.lineno - 2].strip().startswith('# run-pilot.py copies this document'), new_lines[stmt.lineno - 2]
assert stmt.lineno == node.lineno + 2, (node.lineno, stmt.lineno)

# The body statement writes the document the ticket specifies.
consts = {t.id: ast.literal_eval(v.value) for v in ast.parse(new_src).body if isinstance(v, ast.Assign)
          for t in v.targets if isinstance(t, ast.Name) and t.id in ('POINTS', 'TRACER', 'VERIFIER')}
with tempfile.TemporaryDirectory() as directory:
    exec(compile(ast.Module([stmt], []), new_path, 'exec'), {'prep': Path(directory), 'json': json, **consts})
    written = (Path(directory)/'freight-live-pins.json').read_bytes()
expected = json.dumps({'live-export': consts['POINTS']['live-export'], 'strace': consts['TRACER']}).encode()
assert written == expected, written
assert json.loads(written) == {'live-export': '6ed5815c711c58af745a4bd02d9937af6e6c0636061cd40a2f3bab0ca304510e',
                               'strace': 'd8debd7edd4ddbb4d1e7719f261c31865b1df31d9800872721cc845b759faccf'}
assert len(written) <= 4096

# 2. Each statement of orelse has the same source segment as X2 lines 59-66, in order.
x2_tree = ast.parse(x2_src)
tries = [n for n in x2_tree.body if isinstance(n, ast.Try)]  # the module-level try at line 43
assert len(tries) == 1
x2_stmts = [s for s in tries[0].body if 59 <= s.lineno <= 66]
assert [s.lineno for s in x2_stmts] == [59, 60, 64, 66, 66, 66], [s.lineno for s in x2_stmts]
assert x2_stmts[-1].end_lineno == 66
x2_segs = [ast.get_source_segment(x2_src, s) for s in x2_stmts]
new_segs = [ast.get_source_segment(new_src, s) for s in node.orelse]
assert len(new_segs) == len(x2_segs) == 6, (len(new_segs), len(x2_segs))
# ast.dump: identical statement structure and constants, positions excluded.
assert [ast.dump(s) for s in node.orelse] == [ast.dump(s) for s in x2_stmts]
# Source text: get_source_segment starts at the first token, so the first line of a segment has no
# indentation, and each continuation line keeps its own indentation. A statement that moves one level
# deeper therefore has the segment of X2 with 4 spaces added after every newline.
moved = [seg.replace('\n', '\n    ') for seg in x2_segs]
assert new_segs == moved, [(a[:60], b[:60]) for a, b in zip(moved, new_segs) if a != b]
raw_equal = [i for i in range(6) if x2_segs[i] == new_segs[i]]
assert raw_equal == [0, 3, 4, 5], raw_equal  # the 4 single-line statements; 1 and 2 span several lines
assert [s.lineno for s in node.orelse] == [63, 64, 68, 70, 70, 70], [s.lineno for s in node.orelse]
assert new_lines[66] == '        # C1b pattern: owner equal to the workload UID, so the tracer can create call directories.'

# 3. Lines 1-58 differ from X2 only at 6 and 14; X2 lines 67-101 equal new lines 71-105 (shift of 4).
assert [i + 1 for i in range(58) if x2_lines[i] != new_lines[i]] == [6, 14]
assert new_lines[5] == 'Usage: pilot.py KIT SCOPE RUN [off|direct-shadow|direct-execute]'
assert new_lines[13] == "MODE = sys.argv[4] if len(sys.argv) > 4 else 'direct-shadow'; assert MODE in ('off', 'direct-shadow', 'direct-execute')"
assert x2_lines[66:101] == new_lines[70:105]
assert new_lines[58] == "    if MODE == 'off':" and new_lines[61] == '    else:'

# 4. The If replaces X2 59-66 in place: same parent, same neighbours, same remaining statements.
new_tries = [n for n in new_tree.body if isinstance(n, ast.Try)]
assert len(new_tries) == 1
body, x2_body = new_tries[0].body, tries[0].body
index, x2_index = body.index(node), x2_body.index(x2_stmts[0])
assert len(body) == len(x2_body) - 5, (len(body), len(x2_body))  # the 6 moved statements become one If
assert [ast.dump(s) for s in body[:index]] == [ast.dump(s) for s in x2_body[:x2_index]]
assert [ast.dump(s) for s in body[index + 1:]] == [ast.dump(s) for s in x2_body[x2_index + 6:]]
# Module level differs only in the docstring (line 6) and the MODE assignment (line 14).
x2_top, new_top = x2_tree.body, new_tree.body
assert len(x2_top) == len(new_top)
diff_idx = [i for i in range(len(x2_top)) if ast.dump(x2_top[i]) != ast.dump(new_top[i])]
assert_idx = next(i for i, s in enumerate(new_top) if isinstance(s, ast.Assert) and s.lineno == 14)
try_idx = next(i for i, s in enumerate(new_top) if isinstance(s, ast.Try))  # holds the new If
# The MODE assignment itself (line 14, default direct-shadow) is unchanged, so it is not in diff_idx.
assert diff_idx == [0, assert_idx, try_idx], diff_idx

print('PASS AST check')
print('new pilot.py sha256', hashlib.sha256(new_src.encode()).hexdigest())
print('pins document bytes', len(written), written.decode())
