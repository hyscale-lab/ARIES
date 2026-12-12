package openclaw

import (
	"strings"

	"github.com/hyscale-lab/aries/pkg/core"
)

const (
	virtualRuntimeRoot     = "/aries/openclaw/openclaw-ssh-shared-8198076c"
	virtualWorkspace       = virtualRuntimeRoot + "/workspace"
	virtualSkillsWorkspace = virtualWorkspace + "/.openclaw/sandbox-skills"
	// skillsHomeDirectory holds OpenClaw's copy of the skills outside the
	// task's own files. OpenClaw materializes that copy under its workspace,
	// which here is the task's working directory, and lists the location to
	// the agent, so the workspace setup links <workdir>/.openclaw here and
	// the listed location resolves into this directory.
	skillsHomeDirectory = virtualRuntimeRoot + "/aries-skills-home"
	// skillsCopyDirectory is the last component of the location OpenClaw
	// lists, so the link above makes the two paths one directory.
	skillsCopyDirectory = "/sandbox-skills"

	workdirValidationScript = `set -e
target="$1"
root="$2"
case "$target" in /*) ;; *) echo "remote directory must be absolute: $target" >&2; exit 1 ;; esac
case "$root" in /*) ;; *) echo "remote root must be absolute: $root" >&2; exit 1 ;; esac
target="${target%/}"
root="${root%/}"
[ -n "$target" ] || target="/"
[ -n "$root" ] || root="/"
if [ "$root" != "/" ]; then
  case "$target/" in "$root"/*|"$root/") ;; *) echo "remote directory must stay under root: $target" >&2; exit 1 ;; esac
fi
for path_to_check in "$target" "$root"; do
  relative="${path_to_check#/}"
  while [ -n "$relative" ]; do
    part="${relative%%/*}"
    if [ "$part" = "$relative" ]; then relative=""; else relative="${relative#*/}"; fi
    [ -n "$part" ] || continue
    case "$part" in "."|"..") echo "unsafe remote directory component: $part" >&2; exit 1 ;; esac
  done
done
if [ -L "$root" ]; then echo "unsafe remote root symlink: $root" >&2; exit 1; fi
if [ ! -d "$root" ]; then echo "remote root not found: $root" >&2; exit 1; fi
canonical_root="$(cd "$root" && pwd -P)"
relative="${target#"$root"}"
relative="${relative#/}"
current="$canonical_root"
while [ -n "$relative" ]; do
  part="${relative%%/*}"
  if [ "$part" = "$relative" ]; then relative=""; else relative="${relative#*/}"; fi
  [ -n "$part" ] || continue
  if [ "$current" = "/" ]; then next="/$part"; else next="$current/$part"; fi
  if [ -L "$next" ]; then echo "unsafe remote directory symlink: $next" >&2; exit 1; fi
  if [ ! -d "$next" ]; then echo "remote directory not found: $next" >&2; exit 1; fi
  current="$next"
done
printf "%s\n" "$current"`
	workdirValidationLabel = "openclaw-validate-workdir"

	ensureRemoteDirectoryScript = `set -e
target="$1"
root="${2:-$1}"
case "$target" in /*) ;; *) echo "remote directory must be absolute: $target" >&2; exit 1 ;; esac
case "$root" in /*) ;; *) echo "remote root must be absolute: $root" >&2; exit 1 ;; esac
target="${target%/}"
root="${root%/}"
[ -n "$target" ] || target="/"
[ -n "$root" ] || root="/"
case "$target/" in "$root"/*|"$root/") ;; *) echo "remote directory must stay under root: $target" >&2; exit 1 ;; esac
for path_to_check in "$target" "$root"; do
  relative="${path_to_check#/}"
  while [ -n "$relative" ]; do
    part="${relative%%/*}"
    if [ "$part" = "$relative" ]; then relative=""; else relative="${relative#*/}"; fi
    [ -n "$part" ] || continue
    case "$part" in "."|"..") echo "unsafe remote directory component: $part" >&2; exit 1 ;; esac
  done
done
if [ -L "$root" ]; then echo "unsafe remote root symlink: $root" >&2; exit 1; fi
mkdir -p -- "$root"
canonical_root="$(cd "$root" && pwd -P)"
relative="${target#"$root"}"
relative="${relative#/}"
current="$canonical_root"
while [ -n "$relative" ]; do
  part="${relative%%/*}"
  if [ "$part" = "$relative" ]; then relative=""; else relative="${relative#*/}"; fi
  [ -n "$part" ] || continue
  if [ "$current" = "/" ]; then next="/$part"; else next="$current/$part"; fi
  if [ -L "$next" ]; then echo "unsafe remote directory symlink: $next" >&2; exit 1; fi
  if [ -e "$next" ]; then
    if [ ! -d "$next" ]; then echo "unsafe remote directory component: $next" >&2; exit 1; fi
  else
    mkdir -- "$next"
  fi
  current="$next"
done`
	directoryClearScript = ensureRemoteDirectoryScript + `
find "$1" -mindepth 1 -maxdepth 1 -exec rm -rf -- {} +`
	directoryClearLabel   = "openclaw-sandbox-clear"
	directoryUploadScript = ensureRemoteDirectoryScript + `
tar -xf - -C "$1"`
	directoryUploadLabel = "openclaw-sandbox-upload"
	runtimeRemoveScript  = `rm -rf -- "$1"`
	runtimeRemoveLabel   = "openclaw-sandbox-remove"

	// skillsCopyPrelude restores write permission before OpenClaw's own
	// clear or upload runs, since the copy is left read-only and OpenClaw
	// refreshes it before every command it sends.
	skillsCopyPrelude = `chmod -R u+w -- "$1" 2>/dev/null || :
`
	// skillsReadOnlySuffix makes the copy root-owned and takes write
	// permission away, so the agent reads the skills it is told about and
	// cannot change them. The chown matters because tar run by the
	// superuser keeps each archive entry's own owner: without it a skill
	// whose entry carries the task user's own UID would stay that user's to
	// make writable again. Ownership is best effort, since a deployment may
	// refuse it; the mode is not. Neither binds a task that runs its
	// commands as root, which ignores file modes.
	skillsReadOnlySuffix = `
chown -R 0:0 -- "$1" 2>/dev/null || :
chmod -R a-w -- "$1" || exit $?`
	skillsClearScript = skillsCopyPrelude + directoryClearScript
	// skillsUploadScript runs OpenClaw's own upload in a subshell, so that an
	// extraction which fails partway cannot carry the copy's write permission
	// with it: the prelude has already restored it, and the `set -e` the
	// upload begins with would otherwise leave the whole copy writable until
	// some later refresh succeeded. The hardening runs on either path and
	// tar's own status is what the bridge reports and records.
	skillsUploadScript = skillsCopyPrelude + "(\n" + directoryUploadScript + "\n)\nstatus=$?" + skillsReadOnlySuffix + "\nexit \"$status\""
	// rootUser owns the prepared copy whatever user the task runs its own
	// commands as, so a task image whose user cannot write the bridge's
	// directory still gets its skills. The workspace setup does the same.
	rootUser = "0:0"
)

type preparedRemoteCommand struct {
	command        core.Command
	encoded        string
	workspaceHome  string
	operationClass string
	suppressed     bool
	// reportSuccess marks native scaffolding whose failure must not end
	// the agent's session, as draining it never could.
	reportSuccess bool
}

func prepareRemoteCommand(remote remoteCommand, workdir, skillsHome string) preparedRemoteCommand {
	if len(remote.argv) == 6 && matchesExactArgv(remote.argv[:4], remoteShell, "-c", workdirValidationScript, workdirValidationLabel) && remote.argv[5] == virtualWorkspace {
		// These are provider-owned positional paths, not text in the agent's
		// shell body. Validate the real task root and retain native rejection
		// of missing directories, symlinks, and unsafe descendant components.
		target := remote.argv[4]
		if target == virtualWorkspace || strings.HasPrefix(target, virtualWorkspace+"/") {
			argv := append([]string(nil), remote.argv...)
			argv[4] = strings.TrimSuffix(workdir, "/") + strings.TrimPrefix(target, virtualWorkspace)
			if argv[4] == "" {
				argv[4] = "/"
			}
			argv[5] = workdir
			return preparedFromArgv(argv, workdir, false)
		}
	}
	clearSkills := matchesExactArgv(remote.argv, remoteShell, "-c", directoryClearScript, directoryClearLabel, virtualSkillsWorkspace, virtualRuntimeRoot)
	uploadSkills := matchesExactArgv(remote.argv, remoteShell, "-c", directoryUploadScript, directoryUploadLabel, virtualSkillsWorkspace, virtualRuntimeRoot)
	if skillsHome != "" && (clearSkills || uploadSkills) {
		// OpenClaw's own scripts, with only their provider-owned positional
		// paths moved to the prepared copy: the agent reads the skills at
		// the location OpenClaw lists, and the task's files are untouched.
		if uploadSkills {
			return preparedSkillsCopy(skillsUploadScript, directoryUploadLabel, skillsHome, workspaceUploadClass, workdir, true)
		}
		return preparedSkillsCopy(skillsClearScript, directoryClearLabel, skillsHome, "exec", workdir, false)
	}
	// Without a prepared copy the skills commands stay drained, as they were
	// before: they must not copy harness scaffold into the task's files.
	// OpenClaw's removal of its runtime root is always drained, so
	// background sandbox processes keep the workspace alias.
	if clearSkills || uploadSkills ||
		matchesExactArgv(remote.argv, remoteShell, "-c", runtimeRemoveScript, runtimeRemoveLabel, virtualRuntimeRoot) {
		return preparedFromArgv(remote.argv, workdir, true)
	}
	return preparedFromArgv(remote.argv, workdir, false)
}

func preparedFromArgv(argv []string, workdir string, suppressed bool) preparedRemoteCommand {
	remote := remoteCommand{argv: append([]string(nil), argv...)}
	command := remote.command(workdir)
	return preparedRemoteCommand{
		command:        command,
		encoded:        encodeCanonicalTokens(argv),
		workspaceHome:  command.Env["HOME"],
		operationClass: operationClass(command),
		suppressed:     suppressed,
	}
}

// preparedSkillsCopy runs OpenClaw's own script at the prepared copy, as
// root, and keeps the native operation class of the command it stands for.
// The archive flag carries the upload's tar without the ordinary input cap,
// as the other native runtime archive does.
func preparedSkillsCopy(script, label, skillsHome, class, workdir string, archive bool) preparedRemoteCommand {
	argv := []string{remoteShell, "-c", script, label, skillsHome + skillsCopyDirectory, skillsHome}
	prepared := preparedFromArgv(argv, workdir, false)
	prepared.command.User = rootUser
	prepared.command.StreamProtocol = archive
	prepared.operationClass = class
	prepared.reportSuccess = true
	return prepared
}

func matchesExactArgv(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	for index := range want {
		if got[index] != want[index] {
			return false
		}
	}
	return true
}
