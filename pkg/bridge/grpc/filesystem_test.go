package grpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/internal/guestfs"
	fs "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/filesystem"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/core"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// Report only installed watches. The guest must close its descriptor and return successfully.
func watchExit(exits chan<- error) func(io.Reader, io.Writer) error {
	return func(in io.Reader, out io.Writer) error {
		var wire bytes.Buffer
		err := guestfs.Run(in, io.MultiWriter(out, &wire))
		if err != nil {
			exits <- err
			return err
		}
		decoder := json.NewDecoder(&wire)
		var first guestfs.Reply
		if err := decoder.Decode(&first); err != nil {
			return err
		}
		if !first.Ready {
			return nil
		}
		for {
			var reply guestfs.Reply
			if err := decoder.Decode(&reply); err != nil {
				exits <- err
				return err
			}
			if reply.Disposed {
				exits <- status.Error(reply.Code, reply.Message)
				return nil
			}
		}
	}
}

func waitWatchExit(t *testing.T, ctx context.Context, exits <-chan error) {
	t.Helper()
	select {
	case err := <-exits:
		if err != nil {
			t.Fatal("watch helper:", err)
		}
	case <-ctx.Done():
		t.Fatal("watch helper did not exit:", ctx.Err())
	}
}

func TestFilesystemWatchCancelDuringAttachment(t *testing.T) {
	for _, operation := range []string{"WatchDir", "CreateWatcher"} {
		t.Run(operation, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
			defer cancel()
			entered, attach := make(chan struct{}), make(chan struct{})
			exits := make(chan error, 1)
			m, g, client := fileBridge(t, &filesystemBackend{home: t.TempDir(), run: func(in io.Reader, out io.Writer) error {
				close(entered)
				select {
				case <-attach:
					return watchExit(exits)(in, out)
				case <-ctx.Done():
					return ctx.Err()
				}
			}})
			defer stop(t, m)
			result := make(chan error, 1)
			go func() {
				if operation == "WatchDir" {
					stream, err := client.WatchDir(ctx, &fs.WatchDirRequest{Path: "~"})
					if err == nil {
						_, err = stream.Recv()
					}
					result <- err
				} else {
					_, err := client.CreateWatcher(ctx, &fs.CreateWatcherRequest{Path: "~"})
					result <- err
				}
			}()
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			// Wait for server cancellation before the attachment reads any input.
			g.Revoke()
			err := <-result
			close(attach)
			if status.Code(err) != codes.Canceled {
				t.Fatal(err)
			}
			waitWatchExit(t, ctx, exits)
		})
	}
}

func TestFilesystemWatch(t *testing.T) {
	home := t.TempDir()
	const installedWatches = 3
	exits := make(chan error, installedWatches)
	m, g, client := fileBridge(t, &filesystemBackend{home: home, run: watchExit(exits)})
	defer stop(t, m)
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	const mode = 0o600
	if err := os.WriteFile(home+"/file", nil, mode); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]codes.Code{"missing": codes.NotFound, "file": codes.InvalidArgument, "~other": codes.InvalidArgument} {
		if _, err := client.CreateWatcher(ctx, &fs.CreateWatcherRequest{Path: path}); status.Code(err) != want {
			t.Fatal(err)
		}
		s, err := client.WatchDir(ctx, &fs.WatchDirRequest{Path: path})
		if err == nil {
			_, err = s.Recv()
		}
		if status.Code(err) != want {
			t.Fatal(err)
		}
	}
	streamCtx, detach := context.WithCancel(metadata.AppendToOutgoingContext(ctx, "keepalive-ping-interval", "1"))
	defer detach()
	stream, err := client.WatchDir(streamCtx, &fs.WatchDirRequest{Path: "~", Recursive: true, IncludeEntry: true})
	if err != nil {
		t.Fatal(err)
	}
	if e, err := stream.Recv(); err != nil || e.GetStart() == nil {
		t.Fatal(e, err)
	}
	if e, err := stream.Recv(); err != nil || e.GetKeepalive() == nil {
		t.Fatal(e, err)
	}
	pollCtx, finish := context.WithCancel(ctx)
	id, err := client.CreateWatcher(pollCtx, &fs.CreateWatcherRequest{Path: "~", Recursive: true, IncludeEntry: true})
	finish()
	if err != nil || id.WatcherId == "" {
		t.Fatal(id, err)
	}
	get := &fs.GetWatcherEventsRequest{WatcherId: id.WatcherId}
	remove := &fs.RemoveWatcherRequest{WatcherId: id.WatcherId}
	invalid := func(peer fs.FilesystemClient) {
		t.Helper()
		if _, err := peer.GetWatcherEvents(ctx, get); status.Code(err) != codes.NotFound {
			t.Fatal(err)
		}
		if _, err := peer.RemoveWatcher(ctx, remove); status.Code(err) != codes.NotFound {
			t.Fatal(err)
		}
	}
	peerManager, _, peer := fileBridge(t, &filesystemBackend{home: home, run: guestfs.Run})
	defer stop(t, peerManager)
	invalid(peer)
	if e, err := client.GetWatcherEvents(ctx, get); err != nil || len(e.Events) != 0 {
		t.Fatal(e, err)
	}
	const dirMode = 0o700
	if err := os.Mkdir(home+"/sub", dirMode); err != nil {
		t.Fatal(err)
	}
	if e, err := stream.Recv(); err != nil || e.GetFilesystem().GetEntry().GetPath() != home+"/sub" {
		t.Fatal(e, err)
	}
	waitPoll(t, ctx, client, get, "sub")
	detach()
	if _, err := stream.Recv(); status.Code(err) != codes.Canceled {
		t.Fatal(err)
	}
	waitWatchExit(t, ctx, exits)
	if err := os.WriteFile(home+"/sub/item", nil, mode); err != nil {
		t.Fatal(err)
	}
	waitPoll(t, ctx, client, get, "sub/item")
	if e, err := client.GetWatcherEvents(ctx, get); err != nil || len(e.Events) != 0 {
		t.Fatal(e, err)
	}
	if _, err := client.RemoveWatcher(ctx, remove); err != nil {
		t.Fatal(err)
	}
	waitWatchExit(t, ctx, exits)
	invalid(client)
	if _, err := client.CreateWatcher(ctx, &fs.CreateWatcherRequest{Path: "~"}); err != nil {
		t.Fatal(err)
	}
	g.Revoke()
	if _, err := client.GetWatcherEvents(ctx, get); status.Code(err) != codes.Unavailable {
		t.Fatal(err)
	}
}

func waitPoll(t *testing.T, ctx context.Context, client fs.FilesystemClient, get *fs.GetWatcherEventsRequest, name string) {
	t.Helper()
	const pollInterval = 10 * time.Millisecond
	for {
		reply, err := client.GetWatcherEvents(ctx, get)
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range reply.Events {
			if event.Name == name && event.Type == fs.EventType_EVENT_TYPE_CREATE && event.Entry != nil {
				return
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(pollInterval):
		}
	}
}

func TestFilesystemWatchReleaseDuringOutput(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	drained := make(chan struct{})
	b := &filesystemBackend{home: t.TempDir(), run: func(in io.Reader, out io.Writer) error {
		var req guestfs.Request
		if err := json.NewDecoder(in).Decode(&req); err != nil {
			return err
		}
		encode := json.NewEncoder(out).Encode
		if err := encode(guestfs.Reply{Ready: true}); err != nil {
			return err
		}
		const chunk = 32 << 10
		event := guestfs.Reply{Event: &fs.FilesystemEvent{Name: strings.Repeat("x", chunk)}}
		for range defaultOutputLimit / chunk {
			if err := encode(event); err != nil {
				return err
			}
		}
		close(drained)
		if _, err := io.Copy(io.Discard, in); err != nil {
			return err
		}
		return encode(guestfs.Reply{Disposed: true})
	}}
	m, _, client := fileBridge(t, b)
	stream, err := client.WatchDir(ctx, &fs.WatchDirRequest{Path: "~"})
	if err != nil {
		t.Fatal(err)
	}
	if e, err := stream.Recv(); err != nil || e.GetStart() == nil {
		t.Fatal(e, err)
	}
	select {
	case <-drained:
		t.Fatal("unread stream did not apply backpressure")
	case <-time.After(time.Second):
	}
	if err := m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-drained:
	default:
		t.Fatal("release did not drain pending output")
	}
}

func TestFilesystemWatchTerminal(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	fail, disposed, exit := make(chan struct{}), make(chan struct{}), make(chan struct{})
	b := &filesystemBackend{home: t.TempDir(), run: func(in io.Reader, out io.Writer) error {
		var req guestfs.Request
		if err := json.NewDecoder(in).Decode(&req); err != nil {
			return err
		}
		encode := json.NewEncoder(out).Encode
		if err := encode(guestfs.Reply{Ready: true}); err != nil {
			return err
		}
		select {
		case <-fail:
		case <-ctx.Done():
			return ctx.Err()
		}
		if err := encode(guestfs.Reply{Event: &fs.FilesystemEvent{Name: "queued"}}); err != nil {
			return err
		}
		if err := encode(guestfs.Reply{Disposed: true, Code: codes.Internal, Message: "inotify queue overflow"}); err != nil {
			return err
		}
		if _, err := io.Copy(io.Discard, in); err != nil {
			return err
		}
		close(disposed)
		select {
		case <-exit:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	m, _, client := fileBridge(t, b)
	id, err := client.CreateWatcher(ctx, &fs.CreateWatcherRequest{Path: "~"})
	if err != nil {
		t.Fatal(err)
	}
	close(fail)
	select {
	case <-disposed:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if reply, err := client.GetWatcherEvents(ctx, &fs.GetWatcherEventsRequest{WatcherId: id.WatcherId}); status.Code(err) != codes.Internal {
		t.Errorf("queued event hid terminal error: %v %v", reply, err)
	}
	expired, finish := context.WithDeadline(ctx, time.Now())
	defer finish()
	if err := m.Stop(expired); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("stop before guest exit: %v", err)
	}
	close(exit)
	if err := m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestFilesystemWatchUnexpectedStop(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	release := make(chan struct{})
	b := &filesystemBackend{home: t.TempDir(), run: func(in io.Reader, out io.Writer) error {
		var req guestfs.Request
		if err := json.NewDecoder(in).Decode(&req); err != nil {
			return err
		}
		encode := json.NewEncoder(out).Encode
		if err := encode(guestfs.Reply{Ready: true}); err != nil {
			return err
		}
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		return encode(guestfs.Reply{Disposed: true})
	}}
	m, _, client := fileBridge(t, b)
	defer stop(t, m)
	stream, err := client.WatchDir(ctx, &fs.WatchDirRequest{Path: "~"})
	if err != nil {
		t.Fatal(err)
	}
	if e, err := stream.Recv(); err != nil || e.GetStart() == nil {
		t.Fatal(e, err)
	}
	close(release)
	if _, err := stream.Recv(); status.Code(err) != codes.Internal {
		t.Fatal(err)
	}
}

func TestFilesystemWatchLoss(t *testing.T) {
	for _, loss := range []string{"missing disposal", "failed exit", "transport EOF", "before readiness"} {
		t.Run(loss, func(t *testing.T) {
			b := &filesystemBackend{home: t.TempDir(), run: func(in io.Reader, out io.Writer) error {
				var req guestfs.Request
				if err := json.NewDecoder(in).Decode(&req); err != nil {
					return err
				}
				if loss == "before readiness" {
					return io.ErrUnexpectedEOF
				}
				encoder := json.NewEncoder(out)
				if err := encoder.Encode(guestfs.Reply{Ready: true}); err != nil {
					return err
				}
				if _, err := io.Copy(io.Discard, in); err != nil {
					return err
				}
				if loss == "failed exit" || loss == "transport EOF" {
					if err := encoder.Encode(guestfs.Reply{Disposed: true}); err != nil {
						return err
					}
					if loss == "transport EOF" {
						return io.EOF
					}
					return io.ErrUnexpectedEOF
				}
				return nil
			}}
			m, _, client := fileBridge(t, b)
			ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
			defer cancel()
			id, err := client.CreateWatcher(ctx, &fs.CreateWatcherRequest{Path: "~"})
			if loss != "before readiness" {
				if err != nil {
					t.Fatal(err)
				}
				_, err = client.RemoveWatcher(ctx, &fs.RemoveWatcherRequest{WatcherId: id.WatcherId})
			}
			if status.Code(err) != codes.Unavailable {
				t.Fatal(err)
			}
			if err := m.Stop(ctx); err == nil || errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("unconfirmed release: %v", err)
			}
		})
	}
}

type filesystemBackend struct {
	admissionBackend
	home string
	run  func(io.Reader, io.Writer) error
}

func (*filesystemBackend) PrepareGuest(context.Context, string) (string, error) { return "/guest", nil }
func (*filesystemBackend) RemoveGuest(context.Context, string, string) error    { return nil }
func (b *filesystemBackend) ExecStream(_ context.Context, id string, c core.Command, in io.Reader, out, _ io.Writer) (core.CommandResult, error) {
	if id != "one" || c.User != "33:33" || c.Dir != "/work" {
		return core.CommandResult{}, errors.ErrUnsupported
	}
	if c.Path == "/usr/bin/getent" {
		_, err := io.WriteString(out, "guest:x:33:33::"+b.home+":/bin/sh\n")
		return core.CommandResult{}, err
	}
	if c.Path != "/guest" || !slices.Equal(c.Args, []string{"filesystem"}) || !c.StreamProtocol {
		return core.CommandResult{}, errors.ErrUnsupported
	}
	return core.CommandResult{}, b.run(in, out)
}

func fileBridge(t *testing.T, b *filesystemBackend) (*Manager, *target.Borrowed, fs.FilesystemClient) {
	m, g, ep := fileEndpoint(t, b)
	return m, g, fs.NewFilesystemClient(dialConnection(t, ep))
}

func fileEndpoint(t *testing.T, b *filesystemBackend) (*Manager, *target.Borrowed, core.ToolEndpoint) {
	t.Helper()
	g, err := target.New(t.Context(), core.BridgeTarget{RunID: "run", TaskID: "task", SandboxID: "one", RuntimeID: "one", Backend: "docker", Workdir: "/work", ExecUser: "33:33"}, b)
	if err != nil {
		t.Fatal(err)
	}
	m := newTestManager(t, Options{})
	ep, err := m.StartTarget(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	return m, g, ep
}

func TestFilesystemStatRecordsPath(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(home+"/data", []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, _, ep := fileEndpoint(t, &filesystemBackend{home: home, run: guestfs.Run})
	defer stop(t, m)
	client := fs.NewFilesystemClient(dialConnection(t, ep))
	if _, err := client.Stat(selectUser(t.Context(), "guest"), &fs.StatRequest{Path: "data"}); err != nil {
		t.Fatal(err)
	}
	stop(t, m)
	files := fileRecords(t, readToolCalls(t, ep.LogPaths[0]), "Stat")
	if len(files) != 1 || files[0]["path"] != home+"/data" {
		t.Fatal(files)
	}
	if _, ok := files[0]["sha256"]; ok {
		t.Fatal("a Stat record holds a digest", files[0])
	}
}

func TestFilesystemEntries(t *testing.T) {
	home := t.TempDir()
	m, _, client := fileBridge(t, &filesystemBackend{home: home, run: guestfs.Run})
	defer stop(t, m)
	ctx := selectUser(t.Context(), "guest")
	dir, err := client.MakeDir(ctx, &fs.MakeDirRequest{Path: "~/tree/deep"})
	if err != nil || dir.Entry.Path != home+"/tree/deep" {
		t.Fatal(dir, err)
	}
	if err := os.Symlink("tree/deep", home+"/alias"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.MakeDir(ctx, &fs.MakeDirRequest{Path: "alias/../child"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(home + "/tree/child"); err != nil {
		t.Fatal(err)
	}
	const fixtureMode = 0o600
	if err := os.WriteFile(home+"/tree/deep/reg", []byte("abc"), fixtureMode); err != nil {
		t.Fatal(err)
	}
	req := &fs.StatRequest{Path: "tree/deep/reg"}
	entry, err := client.Stat(ctx, req)
	if err != nil || entry.Entry.Path != home+"/"+req.Path {
		t.Fatal(entry, err)
	}
	if _, err := client.Stat(selectUser(t.Context(), "root"), req); status.Code(err) != codes.PermissionDenied {
		t.Fatal(err)
	}
	other, _, peer := fileBridge(t, &filesystemBackend{home: t.TempDir(), run: guestfs.Run})
	defer stop(t, other)
	if _, err := peer.Stat(ctx, req); status.Code(err) != codes.NotFound {
		t.Fatal(err)
	}
	const depth = 2
	list, err := client.ListDir(ctx, &fs.ListDirRequest{Path: "tree", Depth: depth})
	if err != nil || len(list.Entries) != depth || list.Entries[1].Name != "reg" {
		t.Fatal(list, err)
	}
	move := &fs.MoveRequest{Source: req.Path, Destination: "~other/new"}
	if _, err := client.Move(ctx, move); status.Code(err) != codes.InvalidArgument {
		t.Fatal(err)
	}
	move.Destination = "tree/parent/new"
	moved, err := client.Move(ctx, move)
	if err != nil || moved.Entry.Path != home+"/"+move.Destination {
		t.Fatal(moved, err)
	}
	if _, err := client.Remove(ctx, &fs.RemoveRequest{Path: "tree"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(home + "/tree"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}
