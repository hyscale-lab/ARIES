//go:build integration

package docker

import (
	"bytes"
	"context"

	"strings"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
)

func TestTerminalStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	manager, id := fileContainer(t, ctx, fixtureImage)
	var out, stderr bytes.Buffer
	result, err := manager.ExecStream(ctx, id, core.Command{PTY: true, Path: "sh", Args: []string{"-c", `test -t 0 && test -t 1 && test -t 2 || exit 1; read value; echo "got:$value" >&2`}}, strings.NewReader("input\n"), &out, &stderr)
	if err != nil || result.ExitCode != 0 || !strings.Contains(out.String(), "got:input") || stderr.Len() != 0 {
		t.Fatal(result, out.String(), stderr.String(), err)
	}
}
