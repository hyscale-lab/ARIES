package hermes

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// seamEdits returns acp_seam.py's (path, anchor, replacement) edits.
func seamEdits(t *testing.T, python string) [][3]string {
	t.Helper()
	out, err := exec.Command(python, "-I", "-c",
		"import json, runpy, sys; print(json.dumps(runpy.run_path(sys.argv[1])['EDITS']))", "acp_seam.py").Output()
	if err != nil {
		t.Fatalf("load acp_seam.py edits: %v", err)
	}
	var edits [][3]string
	if err := json.Unmarshal(out, &edits); err != nil {
		t.Fatal(err)
	}
	return edits
}

// seamFixture writes each file with every anchor it is patched at exactly once.
func seamFixture(t *testing.T, edits [][3]string, skip int) string {
	t.Helper()
	root := t.TempDir()
	files := map[string][]string{}
	for i, edit := range edits {
		if i != skip {
			files[edit[0]] = append(files[edit[0]], edit[1])
		} else if _, ok := files[edit[0]]; !ok {
			files[edit[0]] = nil
		}
	}
	for path, anchors := range files {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("# head\n"+strings.Join(anchors, "# filler\n")+"# tail\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func readTree(t *testing.T, root string, edits [][3]string) map[string]string {
	t.Helper()
	contents := map[string]string{}
	for _, edit := range edits {
		data, err := os.ReadFile(filepath.Join(root, edit[0]))
		if err != nil {
			t.Fatal(err)
		}
		contents[edit[0]] = string(data)
	}
	return contents
}

func TestACPSeamAppliesEveryEditOnceAndRefusesMissingAnchors(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not available")
	}
	edits := seamEdits(t, python)
	for _, want := range []string{
		`"max_iterations": _aries_max_iterations(config),`,
		`(["hermes-acp"] if getattr(state.agent, "enabled_toolsets", None) is None`,
		"mcp_capabilities=McpCapabilities(http=True, sse=True)",
	} {
		found := false
		for _, edit := range edits {
			found = found || strings.Contains(edit[2], want)
		}
		if !found {
			t.Fatalf("no seam edit writes %q", want)
		}
	}

	root := seamFixture(t, edits, -1)
	if out, err := exec.Command(python, "-I", "acp_seam.py", root).CombinedOutput(); err != nil {
		t.Fatalf("seam on a complete fixture: %v\n%s", err, out)
	}
	patched := readTree(t, root, edits)
	for _, edit := range edits {
		if !strings.Contains(patched[edit[0]], edit[2]) {
			t.Fatalf("%s lacks the replacement for anchor %q", edit[0], edit[1])
		}
	}
	if out, err := exec.Command(python, "-I", "acp_seam.py", root).CombinedOutput(); err != nil {
		t.Fatalf("second seam run: %v\n%s", err, out)
	}
	for path, text := range readTree(t, root, edits) {
		if text != patched[path] {
			t.Fatalf("second seam run changed %s", path)
		}
	}

	for skip := range edits {
		root := seamFixture(t, edits, skip)
		before := readTree(t, root, edits)
		if err := exec.Command(python, "-I", "acp_seam.py", root).Run(); err == nil {
			t.Fatalf("seam succeeded without the anchor %q", edits[skip][1])
		}
		for path, text := range readTree(t, root, edits) {
			if text != before[path] {
				t.Fatalf("seam wrote %s although the anchor %q is missing", path, edits[skip][1])
			}
		}
	}
}
