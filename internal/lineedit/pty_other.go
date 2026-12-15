//go:build unix && !linux

package lineedit

import (
	"fmt"
	"runtime"
)

// PtyNumber / PtyUnlock have NO working implementation on this unix platform.
//
// WHY THE TAG IS `unix && !linux` AND NOT A LIST OF NAMES. This file used to be
// pty_darwin.go, tagged `darwin`, and pty_linux.go is tagged `linux` — so the two
// files together covered exactly two platforms while internal/shot's text capture
// called the pair unconditionally. Every other unix target lost the symbols at
// COMPILE time, and the error named the CALLER, not the port:
//
//	$ GOOS=netbsd GOARCH=amd64 go build ./internal/shot/
//	internal/shot/textcapture.go:631:21: undefined: lineedit.PtyNumber
//
// measured on freebsd, netbsd, openbsd and dragonfly (the arm that catches it is
// TestEveryPlatformKeepsTheSameExportedSurface). A NAMED DEGRADATION means the
// name EXISTS everywhere and refuses at run time; a build tag that drops the
// declaration is the opposite of that, and it is invisible to a GOOS=windows build.
//
// Linux resolves a pty master's slave through two ioctls — TIOCGPTN (which
// REPORTS the number) and TIOCSPTLCK (which CLEARS the lock) — and pty_linux.go is
// built on exactly those. The other unix platforms are different mechanisms:
//
//   - darwin: the slave name comes from TIOCPTYGNAME and the lock is cleared by
//     grantpt(3)+unlockpt(3), both libc calls. gopi is built with CGO_ENABLED=0 on
//     every target (PROJECT.md Rule 12's declared build), so neither is reachable.
//   - freebsd has TIOCGPTN (golang.org/x/sys/unix zerrors_freebsd_amd64.go) but no
//     TIOCSPTLCK; the lock is cleared by unlockpt(3), a libc call, for the same
//     reason unavailable. Its slave also lives under /dev/pts/N, which the caller
//     (internal/shot's ptySlaveDir) already assumes.
//   - netbsd / openbsd / dragonfly / solaris / illumos: x/sys/unix exports neither
//     request for these targets, so there is not even a constant to bind.
//
// So these are NAMED REFUSALS rather than silent no-ops — the discipline
// internal/sigsource/install_other.go already established. A caller that asked for
// a pty learns WHY it cannot have one; it does not get a zero-valued descriptor
// that fails later in a confusing place.
//
// WHAT DEPENDS ON THIS: internal/shot's text capture opens /dev/ptmx to film a
// terminal on the text surface. On these platforms that surface reports "pty
// unavailable on this host" and the rest of `gopi tool shot` (window, screen, rect
// capture — pure X11 protocol) is unaffected.
//
// THE COST, stated rather than hidden: a pty COULD be driven on freebsd/darwin by
// calling grantpt/unlockpt through cgo or by reading TIOCPTYGNAME, and this
// package does not do it. That is a capability gap on those targets, not a
// correctness gap — nothing claims a pty it does not have.

// ptyRefusalPlatform names the target in the refusal, so an operator reading the
// error learns which host answered it (runtime.GOOS, never a compiled-in name:
// one file serves every platform in its constraint).
func ptyRefusalPlatform() string { return runtime.GOOS }

// PtyNumber reports that a pty master's slave number cannot be resolved here.
func PtyNumber(fd int) (int, error) {
	return 0, fmt.Errorf("lineedit: resolving a pty slave number needs TIOCGPTN (linux) — on %s the slave name comes from TIOCPTYGNAME or a libc grantpt/unlockpt path this CGO_ENABLED=0 binary cannot call (fd %d)", ptyRefusalPlatform(), fd)
}

// PtyUnlock reports that the pty lock cannot be cleared here.
func PtyUnlock(fd int) error {
	return fmt.Errorf("lineedit: clearing a pty lock needs TIOCSPTLCK (linux) — on %s the lock is cleared by unlockpt(3), a libc call this CGO_ENABLED=0 binary cannot make (fd %d)", ptyRefusalPlatform(), fd)
}
