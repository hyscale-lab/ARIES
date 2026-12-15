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
// sandboxExecUID is the user the integration sandbox runs the agent's own
// commands as. The archive's entries carry it because that is the case the
// copy's ownership step is for: tar run by the superuser keeps each entry's
// owner, so entries with this UID would otherwise leave the agent owning the
// skills it is only meant to read.
const sandboxExecUID = 1000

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
		header := &tar.Header{Name: entry.name, Mode: entry.mode, Size: int64(len(entry.body)), Typeflag: tar.TypeReg, Uid: sandboxExecUID, Gid: sandboxExecUID}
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
// adds the permission steps around OpenClaw's own pinned scripts, that it
// settles ownership before it takes write permission away, since tar run by
// the superuser keeps each archive entry's own owner, and that the copy sits
// under the runtime root rather than under the workspace, which is the task's
// working directory.
func TestSkillsCopyScriptsRunOpenClawScriptsVerbatim(t *testing.T) {
	if skillsClearScript != skillsCopyPrelude+directoryClearScript {
		t.Fatal("the clear wrapper no longer runs OpenClaw's own script")
	}
	if skillsUploadScript != skillsCopyPrelude+"(\n"+directoryUploadScript+"\n)\nstatus=$?"+skillsReadOnlySuffix+"\nexit \"$status\"" {
		t.Fatal("the upload wrapper no longer runs OpenClaw's own script")
	}
	if skillsCopyPrelude != "chmod -R u+w -- \"$1\" 2>/dev/null || :\n" {
		t.Fatalf("wrapper prelude = %q", skillsCopyPrelude)
	}
	if skillsReadOnlySuffix != "\nchown -R 0:0 -- \"$1\" 2>/dev/null || :\nchmod -R a-w -- \"$1\" || exit $?" {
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
// An upload that fails partway must not leave the copy writable. The prelude
// has already restored write permission for OpenClaw's own script, and that
// script stops at the first error, so the hardening has to run on the failing
// path too; tar's own status is what the bridge reports, so the record shows
// the refresh failed.
func TestSkillsCopyStaysReadOnlyWhenTheUploadFails(t *testing.T) {
	base := t.TempDir()
	t.Cleanup(func() { _ = exec.Command("chmod", "-R", "u+w", base).Run() })
	workdir := filepath.Join(base, "task")
	if err := os.Mkdir(workdir, 0o755); err != nil {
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
	if output, code := run(true, archive); code != 0 {
		t.Fatalf("first upload: exit %d: %s", code, output)
	}
	// A stream tar refuses. The prelude has already made the whole copy
	// writable by then, which is what has to be undone; a tar that fails
	// after extracting part of an archive leaves the same copy behind.
	if _, code := run(true, []byte("this is not a tar archive\n")); code == 0 {
		t.Fatal("a stream that is not an archive was reported as a complete upload")
	}
	if err := filepath.WalkDir(filepath.Join(home, "sandbox-skills"), func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode().Perm()&0o222 != 0 {
			t.Fatalf("%s is writable after a failed upload: %v", path, info.Mode())
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// The next refresh still repairs the copy, since the prelude can make
	// what the bridge owns writable again.
	if output, code := run(false, nil); code != 0 {
		t.Fatalf("clear after the failure: exit %d: %s", code, output)
	}
	if output, code := run(true, archive); code != 0 {
		t.Fatalf("upload after the failure: exit %d: %s", code, output)
	}
	body, err := os.ReadFile(filepath.Join(home, "sandbox-skills", "skills", "probe", "SKILL.md"))
	if err != nil || !strings.Contains(string(body), phrase) {
		t.Fatalf("skill body after the repaired upload = %q, %v", body, err)
	}
}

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
