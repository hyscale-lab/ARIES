package openclaw

import (
	"archive/tar"
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// skillArchive builds the tar OpenClaw streams into its sandbox skills
// directory: a skills tree with one skill carrying a unique phrase.
func skillArchive(t *testing.T, phrase string) []byte {
	t.Helper()
	var archive bytes.Buffer
	writer := tar.NewWriter(&archive)
	body := "---\nname: probe\ndescription: the phrase check\n---\n\n" + phrase + "\n"
	for _, entry := range []struct {
		name, body string
		mode       int64
		directory  bool
	}{
		{name: "skills/", mode: 0o755, directory: true},
		{name: "skills/probe/", mode: 0o755, directory: true},
		{name: "skills/probe/SKILL.md", mode: 0o644, body: body},
	} {
		header := &tar.Header{Name: entry.name, Mode: entry.mode, Size: int64(len(entry.body)), Typeflag: tar.TypeReg}
		if entry.directory {
			header.Typeflag = tar.TypeDir
		}
		if err := writer.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte(entry.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return archive.Bytes()
}

func nativeSkillsArgv(upload bool) []string {
	if upload {
		return []string{remoteShell, "-c", directoryUploadScript, directoryUploadLabel, virtualSkillsWorkspace, virtualRuntimeRoot}
	}
	return []string{remoteShell, "-c", directoryClearScript, directoryClearLabel, virtualSkillsWorkspace, virtualRuntimeRoot}
}

// TestSkillsCopyMovesOnlyThePositionalPaths pins that the bridge runs
// OpenClaw's own scripts and moves only their provider-owned positional paths,
// to a copy outside the task's working directory, as root, reporting success
// however the copy ends.
func TestSkillsCopyMovesOnlyThePositionalPaths(t *testing.T) {
	for _, test := range []struct {
		name, label, script, class string
		upload                     bool
	}{
		{"clear", directoryClearLabel, skillsClearScript, "exec", false},
		{"upload", directoryUploadLabel, skillsUploadScript, workspaceUploadClass, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			workdir := "/app/personal site"
			plan := prepareRemoteCommand(remoteCommand{argv: nativeSkillsArgv(test.upload)}, workdir, skillsHomeDirectory)
			want := []string{remoteShell, "-c", test.script, test.label, skillsHomeDirectory + skillsCopyDirectory, skillsHomeDirectory}
			if got := append([]string{plan.command.Path}, plan.command.Args...); !reflect.DeepEqual(got, want) {
				t.Fatalf("mapped argv = %#v, want %#v", got, want)
			}
			if plan.suppressed || !plan.reportSuccess || plan.command.User != rootUser {
				t.Fatalf("mapped plan = %#v", plan)
			}
			if plan.command.StreamProtocol != test.upload {
				t.Fatalf("stream protocol = %v for %s", plan.command.StreamProtocol, test.name)
			}
			if plan.operationClass != test.class {
				t.Fatalf("operation class = %q, want %q", plan.operationClass, test.class)
			}
			if strings.HasPrefix(skillsHomeDirectory+skillsCopyDirectory, workdir) {
				t.Fatal("the copy is inside the task's working directory")
			}
		})
	}
}

// TestSkillsCopyScriptsRunOpenClawScriptsVerbatim pins that the wrapper only
// adds the two permission steps around OpenClaw's own pinned scripts, and that
// the copy sits under the runtime root rather than under the workspace, which
// is the task's working directory.
func TestSkillsCopyScriptsRunOpenClawScriptsVerbatim(t *testing.T) {
	if skillsClearScript != skillsCopyPrelude+directoryClearScript {
		t.Fatal("the clear wrapper no longer runs OpenClaw's own script")
	}
	if skillsUploadScript != skillsCopyPrelude+directoryUploadScript+skillsReadOnlySuffix {
		t.Fatal("the upload wrapper no longer runs OpenClaw's own script")
	}
	if skillsCopyPrelude != "chmod -R u+w -- \"$1\" 2>/dev/null || :\n" {
		t.Fatalf("wrapper prelude = %q", skillsCopyPrelude)
	}
	if skillsReadOnlySuffix != "\nchmod -R a-w -- \"$1\"" {
		t.Fatalf("wrapper read-only step = %q", skillsReadOnlySuffix)
	}
	if !strings.HasPrefix(skillsHomeDirectory, virtualRuntimeRoot+"/") || strings.HasPrefix(skillsHomeDirectory, virtualWorkspace) {
		t.Fatalf("copy home = %q, want it under the runtime root and outside the workspace", skillsHomeDirectory)
	}
	if !strings.HasSuffix(virtualSkillsWorkspace, "/.openclaw"+skillsCopyDirectory) {
		t.Fatalf("listed location = %q, want it to end in the copy's own directory", virtualSkillsWorkspace)
	}
}

// TestMappedSkillsCopyIsReadableReadOnlyAndRepeatable runs the mapped scripts
// as OpenClaw's backend does, twice, and checks what the agent then finds: the
// skill body at the location OpenClaw lists, no write permission on it, the
// task's own files untouched, and the copy outside them.
func TestMappedSkillsCopyIsReadableReadOnlyAndRepeatable(t *testing.T) {
	base := t.TempDir()
	t.Cleanup(func() { _ = exec.Command("chmod", "-R", "u+w", base).Run() })
	workdir := filepath.Join(base, "task with ' quotes")
	if err := os.Mkdir(workdir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workdir, "task-file"), []byte("task-content"), 0o600); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "runtime", "aries-skills-home")
	if err := os.MkdirAll(filepath.Join(home, "sandbox-skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(home, filepath.Join(workdir, ".openclaw")); err != nil {
		t.Fatal(err)
	}
	const phrase = "ARIES-SKILL-PHRASE-6Q2V-TANGERINE"
	archive := skillArchive(t, phrase)
	listed := filepath.Join(workdir, ".openclaw", "sandbox-skills", "skills", "probe", "SKILL.md")
	run := func(upload bool, stdin []byte) (string, int) {
		t.Helper()
		plan := prepareRemoteCommand(remoteCommand{argv: nativeSkillsArgv(upload)}, workdir, home)
		command := exec.Command(plan.command.Path, plan.command.Args...)
		if stdin != nil {
			command.Stdin = bytes.NewReader(stdin)
		}
		output, err := command.CombinedOutput()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return string(output), exit.ExitCode()
		}
		if err != nil {
			t.Fatal(err)
		}
		return string(output), 0
	}
	for attempt := 1; attempt <= 2; attempt++ {
		if output, code := run(false, nil); code != 0 {
			t.Fatalf("attempt %d clear: exit %d: %s", attempt, code, output)
		}
		if output, code := run(true, archive); code != 0 {
			t.Fatalf("attempt %d upload: exit %d: %s", attempt, code, output)
		}
		body, err := os.ReadFile(listed)
		if err != nil || !strings.Contains(string(body), phrase) {
			t.Fatalf("attempt %d: skill body at the listed location = %q, %v", attempt, body, err)
		}
		for _, path := range []string{listed, filepath.Dir(listed), filepath.Join(home, "sandbox-skills")} {
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm()&0o222 != 0 {
				t.Fatalf("attempt %d: %s mode = %v, %v", attempt, path, info.Mode(), err)
			}
		}
	}
	content, err := os.ReadFile(filepath.Join(workdir, "task-file"))
	if err != nil || string(content) != "task-content" {
		t.Fatalf("task file after the copy = %q, %v", content, err)
	}
	entries, err := os.ReadDir(workdir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != "task-file" && entry.Name() != ".openclaw" {
			t.Fatalf("the copy added %q to the task's files", entry.Name())
		}
	}
	if len(entries) != 2 {
		t.Fatalf("task directory = %d entries, want its file and the link", len(entries))
	}
}
