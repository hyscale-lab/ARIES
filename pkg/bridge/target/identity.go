package target

import (
	"context"
	"io"
	"path"
	"strconv"
	"strings"

	"github.com/hyscale-lab/aries/pkg/core"
)

// GuestIdentity holds only the fields verified at grant registration.
type GuestIdentity struct {
	UID, Name, Home string
}

// GuestIdentity uses the same user and workdir as a default sandbox command.
// A missing guest tool or account must not prevent calls that need no identity.
func (b *Borrowed) GuestIdentity(ctx context.Context) GuestIdentity {
	const (
		decimal      = 10
		uidBits      = 32
		passwdFields = 7
		uidField     = 2
		homeField    = 5
	)
	uid, _, _ := strings.Cut(b.descriptor.ExecUser, ":")
	if uid == "" {
		uid = b.accountLine(ctx, "/usr/bin/id", "-u")
	} else if b.descriptor.ExecUser == "0:0" && b.Backend() == "kubernetes" {
		// Kubernetes runs this pair as the image user, which need not be root.
		if b.accountLine(ctx, "/usr/bin/id", "-u") != uid {
			return GuestIdentity{}
		}
	}
	n, err := strconv.ParseUint(uid, decimal, uidBits)
	if err != nil {
		return GuestIdentity{}
	}
	user := GuestIdentity{UID: strconv.FormatUint(n, decimal)}
	fields := strings.Split(b.accountLine(ctx, "/usr/bin/getent", "passwd", user.UID), ":")
	if len(fields) != passwdFields || fields[uidField] != user.UID || fields[0] == "" {
		return user
	}
	user.Name = fields[0]
	if path.IsAbs(fields[homeField]) {
		user.Home = fields[homeField]
	}
	return user
}

func (b *Borrowed) accountLine(ctx context.Context, program string, args ...string) string {
	const maxAccountBytes = 64 << 10
	var output strings.Builder
	command := core.Command{Path: program, Args: args, OutputLimitBytes: maxAccountBytes}
	err := b.WithAdmittedExec(ctx, command, func(ctx context.Context, run CommandExec) error {
		result, err := run(ctx, nil, &output, io.Discard)
		if result.ExitCode != 0 {
			output.Reset()
		}
		return err
	})
	line := strings.TrimSuffix(output.String(), "\n")
	if err != nil || strings.ContainsAny(line, "\x00\r\n") {
		return ""
	}
	return line
}

// ResolvePath uses guest paths, not the bridge host's home or the task workdir.
func (user GuestIdentity) ResolvePath(name string) (string, bool) {
	if strings.ContainsRune(name, 0) {
		return "", false
	}
	if path.IsAbs(name) {
		return name, true
	}
	if user.Home == "" {
		return "", false
	}
	switch {
	case name == "~":
		return user.Home, true
	case strings.HasPrefix(name, "~/"):
		name = name[len("~/"):]
	case strings.HasPrefix(name, "~"):
		return "", false
	}
	return path.Join(user.Home, name), true
}
