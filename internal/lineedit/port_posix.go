//go:build unix

package lineedit

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// This file is the TERMINAL PORT — the ONE place lineedit names a POSIX syscall.
// Everything else in the package (raw.go, notify.go, probe.go, keyprotocol.go,
// winsize.go) is written against the symbols below, so a platform without them
// fails HERE, on a binding, instead of on forty undefined names scattered across
// the read loop (the shape internal/scratch/tmproot_statfs_other.go established).
//
// The POSIX half is ENTIRELY constructed out of `golang.org/x/sys/unix`: every
// type is an ALIAS and every constant is forwarded, so the linux and darwin
// builds bind byte-for-byte the same values they did before this split. That is
// deliberate — a port layer that re-declared a flag bit would be a second source
// of truth for "which bits are raw mode", and the bit-mask restore this package
// exists to replace got it wrong precisely because the set was implicit.
//
// The non-unix half is port_unixless.go, which answers "this host has no raw
// terminal" BY NAME. Everything here is a value or a syscall; there is no
// policy in this file.

// pollFd is the descriptor/event pair poll(2) reads and writes.
type pollFd = unix.PollFd

// Poll event bits, forwarded so no caller writes a literal (Rule 1a).
const (
	pollIn   = unix.POLLIN
	pollHup  = unix.POLLHUP
	pollNval = unix.POLLNVAL
)

// Raw-mode flag sets and control characters, forwarded from the one vocabulary
// this project already binds (see raw.go's comment block for what each means).
const (
	termInputFlags   = unix.IXON | unix.ICRNL | unix.BRKINT | unix.INPCK | unix.ISTRIP | unix.PARMRK | unix.IGNBRK
	termOutputFlags  = unix.OPOST
	termLocalFlags   = unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	termControlFlags = unix.CSIZE | unix.PARENB
	termControlValue = unix.CS8
	termCCIndexVMIN  = unix.VMIN
	termCCIndexVTIME = unix.VTIME
)

// poll waits for one of fds to become ready, or for timeoutMS to elapse.
func poll(fds []pollFd, timeoutMS int) (int, error) { return unix.Poll(fds, timeoutMS) }

// errIsEINTR reports whether err is poll(2)'s "a signal interrupted the wait".
// It is a PREDICATE rather than a comparison at the call site because the
// non-unix half has no EINTR to compare against at all: a caller that wrote
// `err == unix.EINTR` would not compile there.
func errIsEINTR(err error) bool { return errors.Is(err, unix.EINTR) }

// fdRead / fdWrite operate on a RAW descriptor number. Never take these as
// *os.File: (*os.File).Fd() forces the descriptor back into BLOCKING mode, which
// silently undoes the O_NONBLOCK the drain loop depends on (measured — see
// drainPipe).
func fdRead(fd int, p []byte) (int, error)  { return unix.Read(fd, p) }
func fdWrite(fd int, p []byte) (int, error) { return unix.Write(fd, p) }

// setNonblock puts fd into non-blocking mode.
func setNonblock(fd int) error { return unix.SetNonblock(fd, true) }

// getWinsize asks the terminal for its geometry through TIOCGWINSZ.
func getWinsize(fd int) (winSize, error) {
	ws, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
	if err != nil {
		return winSize{}, err
	}
	return winSize{Rows: ws.Row, Cols: ws.Col, X: ws.Xpixel, Y: ws.Ypixel}, nil
}

// winchSignal is the resize signal this platform delivers, or nil on a platform
// that has none. A nil answer is handled by startWinch as "no resize events",
// never as a fatal setup failure: a terminal that cannot report a resize still
// reads keystrokes.
func winchSignal() os.Signal { return syscall.SIGWINCH }

// reraiseSelf re-delivers sig to THIS process, so the default disposition ends
// it after the terminal has been restored (see lineeditFatalSignal).
//
// It signals its OWN pid and nothing else — never a group, never a pattern
// (Rule 42). The pid comes from the kernel, so no stored number can name a
// recycled process.
func reraiseSelf(sig os.Signal) error {
	s, ok := sig.(syscall.Signal)
	if !ok {
		return errNotASignal
	}
	return syscall.Kill(syscall.Getpid(), s)
}

// errNotASignal is the refusal reraiseSelf answers for an os.Signal that is not
// a syscall.Signal — a platform-shaped value this path cannot deliver.
var errNotASignal = errors.New("lineedit: not a syscall signal, so it cannot be re-raised")
