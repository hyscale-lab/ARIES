//go:build integration

package grpc

import (
	"context"
	"testing"

	fs "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/filesystem"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/core"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestDockerFilesystem(t *testing.T) {
	backend, d := processSandbox(t)
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	exec := func(user, path string, args ...string) {
		t.Helper()
		if result, err := backend.Exec(ctx, d.RuntimeID, core.Command{Path: path, Args: args, User: user}); err != nil || result.ExitCode != 0 {
			t.Fatal(result, err)
		}
	}
	start := func(user string) (*Manager, *target.Borrowed, fs.FilesystemClient) {
		t.Helper()
		descriptor := d
		descriptor.ExecUser = user
		g, err := target.New(ctx, descriptor, guestDocker{backend})
		if err != nil {
			t.Fatal(err)
		}
		m := newTestManager(t, Options{})
		ep, err := m.StartTarget(ctx, g)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { stop(t, m) })
		return m, g, fs.NewFilesystemClient(dialConnection(t, ep))
	}
	const marker = "identity-marker"
	exec("0:0", "/bin/mkdir", "-p", "/var/www")
	exec("0:0", "/usr/bin/touch", "/var/www/"+marker)
	m, g, client := start(d.ExecUser)
	req := &fs.StatRequest{Path: marker}
	if e, err := client.Stat(selectUser(ctx, "www-data"), req); err != nil || e.Entry.Path != "/var/www/"+marker {
		t.Fatal(e, err)
	}
	if _, err := client.Stat(selectUser(ctx, "daemon"), req); status.Code(err) != codes.PermissionDenied {
		t.Fatal(err)
	}
	other, _, peer := start("1:1")
	if _, err := peer.Stat(selectUser(ctx, "daemon"), req); status.Code(err) != codes.NotFound {
		t.Fatal(err)
	}
	stop(t, other)
	const root = "/dev/shm/live"
	const nested = root + "/nested"
	dir, err := client.MakeDir(ctx, &fs.MakeDirRequest{Path: nested})
	if err != nil || dir.Entry.Owner != "www-data" || dir.Entry.Group != "www-data" {
		t.Fatal(dir, err)
	}
	stream, err := client.WatchDir(ctx, &fs.WatchDirRequest{Path: root, Recursive: true, IncludeEntry: true})
	if err != nil {
		t.Fatal(err)
	}
	if e, err := stream.Recv(); err != nil || e.GetStart() == nil {
		t.Fatal(e, err)
	}
	id, err := client.CreateWatcher(ctx, &fs.CreateWatcherRequest{Path: root, Recursive: true, IncludeEntry: true})
	if err != nil {
		t.Fatal(err)
	}
	const file = nested + "/item"
	exec(d.ExecUser, "/usr/bin/touch", file)
	if e, err := stream.Recv(); err != nil || e.GetFilesystem().GetType() != fs.EventType_EVENT_TYPE_CREATE || e.GetFilesystem().GetEntry().GetPath() != file {
		t.Fatal(e, err)
	}
	waitPoll(t, ctx, client, &fs.GetWatcherEventsRequest{WatcherId: id.WatcherId}, "nested/item")
	path, err := g.PrepareGuest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const countHelpers = `count=0
for f in /proc/[0-9]*/exe; do
  if [ "$(readlink "$f")" = "$1" ]; then count=$((count+1)); fi
done
test "$count" = "$2"`
	const streamOnly, bothWatchers = "1", "2"
	exec(d.ExecUser, "/bin/sh", "-c", countHelpers, "before", path, bothWatchers)
	remove := &fs.RemoveWatcherRequest{WatcherId: id.WatcherId}
	if _, err := client.RemoveWatcher(ctx, remove); err != nil {
		t.Fatal(err)
	}
	exec(d.ExecUser, "/bin/sh", "-c", countHelpers, "after", path, streamOnly)
	if _, err := client.GetWatcherEvents(ctx, &fs.GetWatcherEventsRequest{WatcherId: id.WatcherId}); status.Code(err) != codes.NotFound {
		t.Fatal(err)
	}
	if _, err := client.RemoveWatcher(ctx, remove); status.Code(err) != codes.NotFound {
		t.Fatal(err)
	}
	replacement, err := client.CreateWatcher(ctx, &fs.CreateWatcherRequest{Path: root, Recursive: true, IncludeEntry: true})
	if err != nil || replacement.WatcherId == id.WatcherId {
		t.Fatal(replacement, err)
	}
	const depth = 2
	if list, err := client.ListDir(ctx, &fs.ListDirRequest{Path: root, Depth: depth}); err != nil || len(list.Entries) != depth {
		t.Fatal(list, err)
	}
	const moved = root + "/new/item"
	if e, err := client.Move(ctx, &fs.MoveRequest{Source: file, Destination: moved}); err != nil || e.Entry.Path != moved {
		t.Fatal(e, err)
	}
	if _, err := client.Remove(ctx, &fs.RemoveRequest{Path: moved}); err != nil {
		t.Fatal(err)
	}
	exec(d.ExecUser, "/bin/sh", "-c", countHelpers, "release", path, bothWatchers)
	g.Revoke()
	if err := m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := stream.Recv(); err != nil {
			break
		}
	}
	const verify = `test ! -e "$1" || exit 1
for f in /proc/[0-9]*/exe; do
  case "$(readlink "$f")" in "$1"|"$1 (deleted)") exit 1;; esac
done`
	exec(d.ExecUser, "/bin/sh", "-c", verify, "eval", path)
}
