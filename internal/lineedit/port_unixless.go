//go:build !unix

package lineedit

import (
	"errors"
	"fmt"
	"os"
)

// This file is the NON-UNIX half of the terminal port (port_posix.go is the
// other). It exists so `GOOS=windows go build ./...` fails on a NAMED REFUSAL
// rather than on forty undefined syscall names, and — more importantly — so the
// honesty requirement is met: a host that cannot put a terminal into raw mode
// must be able to SAY so, not silently report a live, echoing, cooked terminal
// as if the editor had taken it over (Rule 15).
//
// WHY THIS FILE IS NOT CALLED port_windows.go. It carries `//go:build !unix`,
// and a `_windows` NAME SUFFIX is a SECOND, IMPLICIT constraint: Go adds
// "GOOS == windows" on top of the tag, so the file served exactly one platform
// while claiming every non-unix one. plan9, js/wasm and wasip1/wasm selected
// termios_ioctl_other.go (also tagged !unix, with no misleading suffix) and NOT
// this file, so `poll`, `fdRead`, `setNonblock`, `getWinsize`, `winchSignal`,
// `reraiseSelf`, `pollFd` and `PtyNumber` were undefined there. Those targets
// cannot build this package at all today for an unrelated dependency reason
// (internal/scratch's platform_posix.go is tagged for the unix syscalls it
// calls), so the gap was INVISIBLE; the moment that dependency is fixed the
// names would vanish instead of refusing. `unix && !linux` in pty_other.go and
// the `!unix` tag here are the two honest spellings, and
// TestEveryPlatformKeepsTheSameExportedSurface measures the surface rather than
// trusting either tag.
//
// WHAT THIS HOST CANNOT DO, stated once here instead of in five call sites:
//
//   - no termios, so no raw mode, no VMIN/VTIME, no attribute snapshot;
//   - no poll(2);
//   - no TIOCGWINSZ;
//   - no SIGWINCH.
//
// Every function below therefore answers "unsupported, by name" or returns the
// zero of its type with that answer implied. NONE of them invents a working
// value: a fabricated poll set would report "no input ever", a fabricated
// geometry would wrap text at a width nobody measured, and a fabricated raw mode
// would echo the operator's keystrokes from under the editor.
//
// The consequence for a caller is stated where it is decided, not here:
// Open() fails with ErrNotTerminal (raw.go:298), so the interactive path reports
// the absence instead of degrading into a half-working editor. That is why this
// file may answer zeros — the refusal happens at the ONE entry point, not in
// each primitive.

// pollFd mirrors the descriptor/event pair so the call sites in raw.go,
// probe.go and keyprotocol.go compile unchanged.
type pollFd struct {
	Fd      int32
	Events  int16
	Revents int16
}

// Poll event bits. Deliberately the SAME numeric values as the POSIX ones, so a
// caller comparing Revents&pollIn means the same thing on both sides — and so
// the zero Revents below reads as "nothing ready" rather than as "ready".
const (
	pollIn   int16 = 0x001
	pollHup  int16 = 0x010
	pollNval int16 = 0x020
)

// Raw-mode flag sets. They are ZERO here on purpose: there is no termios to
// configure, and a non-zero mask would be a claim that these bits mean something
// on this host. rawState therefore computes a zero state, which is never written
// because readTermios has already refused.
const (
	termInputFlags   = 0
	termOutputFlags  = 0
	termLocalFlags   = 0
	termControlFlags = 0
	termControlValue = 0
	termCCIndexVMIN  = 0
	termCCIndexVTIME = 0
)

// errNoPoll is the refusal shared by every primitive this host cannot provide.
// One value, so a caller can tell "this platform has no terminal port" from a
// real I/O failure with errors.Is.
var errNoPoll = errors.New("lineedit: this platform has no poll(2)/termios terminal binding")

// poll reports the absence instead of pretending nothing is ready: a zero
// answer would make ReadEvent spin as if the operator had typed nothing, for
// ever.
func poll(fds []pollFd, timeoutMS int) (int, error) { return 0, errNoPoll }

// errIsEINTR is false: there is no EINTR to be interrupted by here.
func errIsEINTR(err error) bool { return false }

// setNonblock refuses — no descriptor flag to set on this host.
func setNonblock(fd int) error { return errNoPoll }

// getWinsize answers the error, never a fabricated 0x0 geometry: a zero width
// would make the renderer wrap every line at column 0.
func getWinsize(fd int) (winSize, error) { return winSize{}, errNoPoll }

// winchSignal is nil: this platform delivers no resize signal. startWinch reads
// that as "no resize events" and continues, which is honest — the terminal
// simply cannot tell us.
func winchSignal() os.Signal { return nil }

// reraiseSelf refuses. Re-delivering a signal is a POSIX mechanism; inventing an
// equivalent here would be a second, unreviewed signal path on a platform whose
// semantics nobody has measured. lineeditFatalSignal reports the refusal.
func reraiseSelf(sig os.Signal) error { return errNoPoll }

// errNotASignal is kept for symmetry with the POSIX half, where reraiseSelf
// uses it. It is unreferenced here and deliberately so: the refusal above is
// the answer for every signal on this platform.
var errNotASignal = errors.New("lineedit: not a syscall signal, so it cannot be re-raised")

// fdRead / fdWrite refuse for the same reason setNonblock does: there is no
// descriptor vocabulary here that means what the POSIX call sites mean. The
// wake pipe (notify.go) and the resize self-pipe both depend on a NON-BLOCKING
// raw descriptor, and a read that cannot report EAGAIN would park for ever —
// the measured freeze drainPipe's whole argument exists to prevent.
func fdRead(fd int, p []byte) (int, error)  { return 0, errNoPoll }
func fdWrite(fd int, p []byte) (int, error) { return 0, errNoPoll }

// PtyNumber / PtyUnlock mirror the pair pty_linux.go implements — the pty
// master's slave name (TIOCGPTN) and its unlock flag (TIOCSPTLCK). Neither
// exists as an ioctl on this target: there is no /dev/ptmx at all, and the
// pseudo terminal here is ConPTY, whose slave is a pair of anonymous pipes handed
// back by CreatePseudoConsole rather than a device path to resolve.
//
// WHY THIS PAIR IS DECLARED IN TWO FILES. The other non-linux half is
// pty_other.go (`unix && !linux`), which refuses for the platforms that DO have a
// pty mechanism this binary cannot reach (grantpt/unlockpt, TIOCPTYGNAME) and
// names THAT reason instead. The two tags are disjoint, so only one is ever
// compiled, and each states the absence in its own platform's vocabulary. What
// the gate requires (TestEveryPlatformKeepsTheSameExportedSurface) is that the
// NAME exists everywhere — which is what a caller in another package needs — not
// that the sentence is identical.
//
// The refusal is what a caller needs: internal/shot's text capture opens
// /dev/ptmx first, and that open already fails by name on this target, so this
// pair states the same absence in the vocabulary it was asked in.
func PtyNumber(fd int) (int, error) {
	return 0, fmt.Errorf("lineedit: resolving a pty slave number needs TIOCGPTN (linux) — this platform has no /dev/ptmx, and ConPTY's slave is a pipe pair from CreatePseudoConsole rather than a named device (fd %d)", fd)
}

// PtyUnlock refuses for the same reason: there is no lock flag to clear.
func PtyUnlock(fd int) error {
	return fmt.Errorf("lineedit: clearing a pty lock needs TIOCSPTLCK (linux) — ConPTY has no such flag (fd %d)", fd)
}
