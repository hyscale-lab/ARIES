// aries-guest serves one command over a Docker exec attachment.
package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/hyscale-lab/aries/internal/guestfs"
	"github.com/hyscale-lab/aries/internal/guestprocess"
	"golang.org/x/sys/unix"
)

func main() {
	const commandArgs = 2
	if len(os.Args) != commandArgs {
		os.Exit(1)
	}
	switch os.Args[1] {
	case "filesystem":
		if err := guestfs.Run(os.Stdin, os.Stdout); err != nil {
			os.Exit(1)
		}
		return
	case "process":
	default:
		os.Exit(1)
	}
	var launch guestprocess.Launch
	if err := json.NewDecoder(os.Stdin).Decode(&launch); err != nil {
		os.Exit(1)
	}
	out := &events{encoder: json.NewEncoder(os.Stdout)}
	if err := run(launch, out); err != nil {
		out.send(guestprocess.Event{Failure: true})
	}
}

type events struct {
	mu      sync.Mutex
	encoder *json.Encoder
}

func (out *events) send(event guestprocess.Event) {
	out.mu.Lock()
	defer out.mu.Unlock()
	if out.encoder != nil {
		if err := out.encoder.Encode(event); err != nil || event.Released {
			out.encoder = nil
		}
	}
}

type output struct {
	events *events
	stderr bool
	pty    bool
}

const terminalChunk = 16 << 10

func (w output) Write(p []byte) (int, error) {
	if w.pty {
		for offset := 0; offset < len(p); offset += terminalChunk {
			w.events.send(guestprocess.Event{PTY: p[offset:min(offset+terminalChunk, len(p))]})
		}
	} else if w.stderr {
		w.events.send(guestprocess.Event{Stderr: p})
	} else {
		w.events.send(guestprocess.Event{Stdout: p})
	}
	return len(p), nil
}

// The direct child has exited when the read deadline interrupts the copy.
// Only this reader consumes the remaining bytes, even if a descendant writes more.
func (w output) forward(r *os.File) error {
	_, err := io.Copy(w, r)
	// Linux returns EIO when the last terminal slave closes.
	if w.pty && errors.Is(err, unix.EIO) {
		return nil
	}
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		return err
	}
	if err := r.SetReadDeadline(time.Time{}); err != nil {
		return err
	}
	if w.pty {
		return w.terminalTail(r)
	}
	pending, err := unix.IoctlGetInt(int(r.Fd()), unix.TIOCINQ)
	if err != nil {
		return err
	}
	_, err = io.CopyN(w, r, int64(pending))
	return err
}

func run(launch guestprocess.Launch, out *events) error {
	for key, value := range launch.Env {
		if err := os.Setenv(key, value); err != nil {
			return err
		}
	}
	cmd := exec.Command(launch.Cmd, launch.Args...)
	cmd.Dir = launch.Dir
	if _, explicit := launch.Env["PWD"]; explicit {
		// With a nil environment, os/exec replaces PWD with cmd.Dir.
		cmd.Env = os.Environ()
	}
	pidfd := -1
	cmd.SysProcAttr = &syscall.SysProcAttr{PidFD: &pidfd}
	var stdin io.WriteCloser
	var outputs []*os.File
	var writeOut, writeErr *os.File
	var master *os.File
	if launch.PTY != nil {
		var err error
		master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		defer master.Close()
		writeOut, err = terminal(master, launch.PTY)
		if err != nil {
			return err
		}
		defer writeOut.Close()
		cmd.SysProcAttr.Setsid, cmd.SysProcAttr.Setctty = true, true
		cmd.Stdin, cmd.Stdout, cmd.Stderr = writeOut, writeOut, writeOut
		stdin, outputs = master, []*os.File{master}
	} else {
		var stdout, stderr *os.File
		var err error
		stdout, writeOut, err = os.Pipe()
		if err != nil {
			return err
		}
		defer stdout.Close()
		defer writeOut.Close()
		stderr, writeErr, err = os.Pipe()
		if err != nil {
			return err
		}
		defer stderr.Close()
		defer writeErr.Close()
		cmd.Stdout, cmd.Stderr = writeOut, writeErr
		outputs = []*os.File{stdout, stderr}
		if launch.Stdin {
			stdin, err = cmd.StdinPipe()
			if err != nil {
				return err
			}
		}
	}
	// Hold both pipe readers until the child has passed exec.
	if err := cmd.Start(); err != nil {
		return err
	}
	writeOut.Close()
	if writeErr != nil {
		writeErr.Close()
	}
	signal.Ignore(syscall.SIGPIPE)
	// Neither output nor a control acknowledgement can delay the child timer.
	var timer *time.Timer
	var timeout chan struct{}
	if launch.Timeout > 0 {
		timeout = make(chan struct{})
		timer = time.AfterFunc(launch.Timeout, func() {
			defer close(timeout)
			_ = cmd.Process.Kill()
		})
	}
	out.send(guestprocess.Event{PID: cmd.Process.Pid})
	var drains sync.WaitGroup
	defer drains.Wait()
	forwarded := make(chan error, len(outputs))
	for i, r := range outputs {
		drains.Go(func() {
			forwarded <- (output{events: out, stderr: i != 0, pty: master != nil}).forward(r)
			// A descendant may keep writing after the terminal event.
			_, _ = io.Copy(io.Discard, r)
		})
	}

	controls := make(chan guestprocess.Control)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		defer close(controls)
		decoder := json.NewDecoder(os.Stdin)
		for {
			var c guestprocess.Control
			if decoder.Decode(&c) != nil {
				return
			}
			select {
			case controls <- c:
			case <-stop:
				return
			}
		}
	}()
	var writes sync.WaitGroup
	release := func() error {
		if timer != nil && !timer.Stop() {
			<-timeout
		}
		_ = unix.Close(pidfd)
		var err error
		if master != nil {
			// Stop writes without hanging up the terminal. The parent still drains it.
			err = master.SetWriteDeadline(time.Now())
		} else if stdin != nil {
			err = stdin.Close()
			if errors.Is(err, os.ErrClosed) {
				err = nil
			}
		}
		writes.Wait()
		return err
	}
	done := make(chan error, 1)
	go func() {
		waitErr := cmd.Wait()
		for _, r := range outputs {
			_ = r.SetReadDeadline(time.Now())
		}
		for range outputs {
			if err := <-forwarded; err != nil {
				waitErr = err
			}
		}
		done <- waitErr
	}()
	for {
		select {
		case err := <-done:
			if releaseErr := release(); releaseErr != nil {
				return releaseErr
			}
			end := &guestprocess.Exit{Exited: cmd.ProcessState.Exited(), Code: cmd.ProcessState.ExitCode(), Status: cmd.ProcessState.String()}
			if err != nil {
				message := err.Error()
				end.Error = &message
			}
			out.send(guestprocess.Event{End: end})
			return nil
		case c, ok := <-controls:
			if ok {
				switch {
				case c.Resize != nil:
					err := resize(master, c.Resize)
					out.send(guestprocess.Event{Ack: &guestprocess.Ack{Failed: err != nil}})
				case c.Signal != 0:
					err := unix.PidfdSendSignal(pidfd, syscall.Signal(c.Signal), nil, 0)
					out.send(guestprocess.Event{Ack: &guestprocess.Ack{Failed: err != nil}})
				case c.Close:
					var err error
					if stdin != nil {
						err = stdin.Close()
						stdin = nil
					}
					out.send(guestprocess.Event{Ack: &guestprocess.Ack{Failed: err != nil && !errors.Is(err, os.ErrClosed)}})
				case stdin == nil:
					out.send(guestprocess.Event{Ack: &guestprocess.Ack{Input: true, Closed: true}})
				default:
					writer := stdin
					writes.Go(func() {
						_, err := writer.Write(c.Data)
						out.send(guestprocess.Event{Ack: &guestprocess.Ack{Input: true, Closed: errors.Is(err, syscall.EPIPE) || errors.Is(err, os.ErrClosed), Failed: err != nil}})
					})
				}
				continue
			}
			if err := release(); err != nil {
				return err
			}
			out.send(guestprocess.Event{Released: true})
			<-done
			return nil
		}
	}
}
