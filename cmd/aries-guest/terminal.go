package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/hyscale-lab/aries/internal/guestprocess"
	"golang.org/x/sys/unix"
)

// Each read can expose more queued data than TIOCINQ reports. Bound the
// drain even when a descendant keeps writing after the direct child exits.
func (w output) terminalTail(master *os.File) error {
	const (
		lineBuffer = 4096 // Linux N_TTY_BUF_SIZE.
		flipLimit  = 8192 // Linux pty_common_install sets the port limit.
	)
	// A flip buffer can use its flag space for data and exceed the limit
	// by one allocation. Allow a full page for the last allocation.
	remaining := lineBuffer + 2*(flipLimit+os.Getpagesize())
	buf := make([]byte, terminalChunk)
	for remaining > 0 {
		n, err := unix.Read(int(master.Fd()), buf[:min(len(buf), remaining)])
		switch {
		case errors.Is(err, unix.EINTR):
			continue
		case errors.Is(err, unix.EIO): // The last slave closed.
			return nil
		case errors.Is(err, unix.EAGAIN): // A descendant still holds the slave.
			return nil
		case err != nil || n == 0:
			return err
		}
		w.events.send(guestprocess.Event{PTY: buf[:n]})
		remaining -= n
	}
	return nil
}

func resize(master *os.File, size *guestprocess.Size) error {
	return unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: size.Rows, Col: size.Cols})
}

func terminal(master *os.File, size *guestprocess.Size) (*os.File, error) {
	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		return nil, err
	}
	number, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		return nil, err
	}
	if err := resize(master, size); err != nil {
		return nil, err
	}
	return os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|unix.O_NOCTTY, 0)
}
