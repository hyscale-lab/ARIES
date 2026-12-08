import ast, re, subprocess, sys
text = open('/tmp/opencode/freight-direct.eMOTvO/F1-native-run-plan.md').read()
blocks = [(m.start(), m.group(1), m.group(2)) for m in re.finditer(r"```(\w+)\n(.*?)```", text, re.S)]
def lineno(pos): return text.count('\n', 0, pos) + 1
fails = 0; n = 0
for pos, lang, body in blocks:
    n += 1; where = f"block {n} ({lang}, plan line {lineno(pos)})"
    if lang == 'bash':
        r = subprocess.run(['bash', '-n'], input=body, text=True, capture_output=True)
        ph = re.findall(r"<[A-Z][A-Z0-9_ -]{1,40}>", body)
        if r.returncode == 0 and not ph: print("PASS", where)
        else: fails += 1; print("FAIL", where, r.stderr.strip(), "placeholders:", ph)
        # embedded python: -c '...' payloads and <<'PY' heredocs
        for m in re.finditer(r"python3(?: -B)? -c '\n(.*?)\n'", body, re.S):
            try: ast.parse(m.group(1), feature_version=(3, 9)); print("PASS", where, "embedded python -c (3.9)")
            except SyntaxError as e: fails += 1; print("FAIL", where, "embedded python", e)
        for m in re.finditer(r"<<'PY'\n(.*?)\nPY\n", body, re.S):
            try: ast.parse(m.group(1), feature_version=(3, 9)); print("PASS", where, "heredoc python (3.9)")
            except SyntaxError as e: fails += 1; print("FAIL", where, "heredoc python", e)
        for m in re.finditer(r"python3 -c '([^']*)'", body):
            try: ast.parse(m.group(1), feature_version=(3, 9)); print("PASS", where, "python one-liner (3.9)")
            except SyntaxError as e: fails += 1; print("FAIL", where, "python one-liner", e)
    elif lang == 'python':
        try: ast.parse(body, feature_version=(3, 9)); print("PASS", where, "(3.9)")
        except SyntaxError as e: fails += 1; print("FAIL", where, e)
    else:
        print("INFO", where)
print(f"blocks={n} fails={fails}")
sys.exit(fails > 0)
