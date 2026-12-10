#!/usr/bin/env bash
# Inspect the runner archive from the normal installer without contacting nodes.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
export RUNNER_ARCH=$(go env GOHOSTARCH)
export RUNNER_PACKAGE="$stage/runner.tar"
cat >"$stage/ssh" <<'STUB'
#!/usr/bin/env bash
case "$*" in
  *'uname -m') case "$RUNNER_ARCH" in amd64) echo x86_64;; arm64) echo aarch64;; *) exit 1;; esac ;;
  *'rm -rf bin profiles configs'*) cat >"$RUNNER_PACKAGE" ;;
  *'tar -xf -'*|*'cat > '*) cat >/dev/null ;;
  *' true'|*'cat ~/aries-kubeconfig') ;;
  *) exit 1 ;;
esac
STUB
chmod +x "$stage/ssh"
PATH="$stage:$PATH" bash "$here/create-cluster.sh" --skip-cluster fixture-master fixture-runner
tar -xf "$RUNNER_PACKAGE" -C "$stage" bin
for command in aries aries-ssh-client aries-codex-mcp; do
  test -x "$stage/bin/$command" || { echo "missing executable: bin/$command" >&2; exit 1; }
  go version -m "$stage/bin/$command" | grep -Fx "$(printf '\tpath\tgithub.com/hyscale-lab/aries/cmd/%s' "$command")" >/dev/null
done
