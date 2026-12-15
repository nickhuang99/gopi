//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"syscall"
)

// sysport_windows.go — THE WINDOWS HALF of every kernel primitive this command
// reads for its own process lifecycle (sysport_posix.go is the other). It is a
// NAMED REFUSAL, not a port — the shape internal/sigsource/install_other.go,
// internal/runlock and internal/shot already established.
//
// WHAT THIS TARGET HONESTLY IS, said once so the split is not read as support: a
// gopi worker's whole lifecycle is process groups, POSIX signals, flock and
// /proc, and none of the four exists here. So the surfaces that need them REFUSE
// BY NAME at the moment they are asked, and the ones that can answer a weaker but
// true thing do exactly that. No caller is tagged out of the build: a caller that
// disappears at compile time is a caller nobody can report on (Rule 15).
//
// WHY A REFUSAL AND NOT A STUB: a primitive answering a plausible zero would let
// a caller read "the child exited 0", "I hold the single-instance lock" or "the
// terminal is 0x0" as MEASUREMENTS of a kernel this run never asked — and the
// lock one is the worst of them, because two mergers proceeding as though they
// held one lock is the exact defect the lock exists to prevent (Rule 41:
// inference must not serve as a criterion).
//
// WHAT WINDOWS WOULD NEED, listed so a future port starts from facts: process
// groups and sessions do not exist (a JOB OBJECT is a different id than the pid
// this binary records); signalling is TerminateProcess on a handle; the drain
// signal would have to be an event or a console CTRL event, not SIGUSR1; the
// single-instance lock is LockFileEx on the file HANDLE (a byte-range lock with
// different release semantics than flock); file identity is
// GetFileInformationByHandle's FileId; and there is no /proc.
//
// Linux and darwin behaviour is untouched — this file compiles only for
// GOOS=windows.

// errMainNoPOSIX is the ONE cause, named once so a caller can match it with
// errors.Is.
var errMainNoPOSIX = errors.New("gopi: this surface needs POSIX kernel facilities")

// noPOSIX builds the refusal for one primitive.
func noPOSIX(what, wouldNeed string) error {
	return fmt.Errorf("%w — %s is unavailable on %s/%s (it would need %s, and no such binding is built here)",
		errMainNoPOSIX, what, runtime.GOOS, runtime.GOARCH, wouldNeed)
}

// childGroupSysProcAttr answers the ZERO struct: `Setpgid` does not exist on this
// target's SysProcAttr (checked with `go doc syscall.SysProcAttr`, not from
// memory), so the child is not isolated into a group of its own and a group
// signal has no addressee. killPID/killGroup refuse by name, which is where the
// caller learns it — never a silent no-op.
func childGroupSysProcAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{} }

// daemonSetsidSysProcAttr answers the same zero struct, for the same reason:
// `Setsid` does not exist here and a job object is a different id.
func daemonSetsidSysProcAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{} }

// processGroupID refuses, so every caller that measures before addressing a group
// reports "cannot prove ownership" and falls back to the per-pid path.
func processGroupID(pid int) (int, error) {
	return 0, noPOSIX(fmt.Sprintf("reading the process group of pid %d", pid), "a job object, since process groups do not exist")
}

// callerProcessGroupID answers -1 — an id no real group can have, so a group
// signal can never be mistaken for "the caller's own group". The refusal itself
// comes from killTimer/killPID.
func callerProcessGroupID() int { return -1 }

// probePID refuses instead of answering "gone": a caller reading a refusal as
// absence would abandon a live process, which is the unsafe direction.
func probePID(pid int) error {
	return noPOSIX(fmt.Sprintf("probing whether pid %d exists", pid), "an OpenProcess handle")
}

// killPID refuses: delivery here is TerminateProcess on a handle this run does
// not hold.
func killPID(pid int, sig syscall.Signal) error {
	return noPOSIX(fmt.Sprintf("signalling pid %d with %v", pid, sig), "TerminateProcess on the process handle")
}

// killTarget refuses for the same reason, and a NEGATIVE address is not even a
// concept on this target (Rule 42 is satisfied trivially).
func killTarget(addr int, sig syscall.Signal) error {
	return noPOSIX(fmt.Sprintf("signalling address %d with %v", addr, sig), "TerminateProcess on the process handle")
}

// killGroupBool answers false: nothing was addressed, and that is the truth.
func killGroupBool(pgid int, sig syscall.Signal) bool { return false }

// forceStopSignal answers -1: there is no SIGUSR1 here, and a value the runtime
// can never deliver keeps workerForceSignalRequested from matching a received
// signal. The escalation arm is therefore unreachable by construction, and the
// graceful path (the request file plus SIGTERM, which the caller also sends) is
// what remains — announced at the call site, never silently skipped.
func forceStopSignal() syscall.Signal { return syscall.Signal(-1) }

// workerStopSignalList answers the three signals a console teardown can actually
// deliver here (there is no SIGUSR1), so the drain handler is installed for
// exactly what can arrive.
func workerStopSignalList() []os.Signal {
	return []os.Signal{syscall.SIGHUP, syscall.SIGTERM, syscall.SIGINT}
}

// lockFileTry REFUSES. This is the one refusal with teeth, and it is deliberate:
// the single-instance lock serialises mergers, so failing the lock keeps a second
// instance from starting (gopi refuses to run alongside a live one) rather than
// letting two run unserialised.
func lockFileTry(f *os.File) error {
	name := ""
	if f != nil {
		name = f.Name()
	}
	return noPOSIX(fmt.Sprintf("locking %s exclusively", name), "LockFileEx on the file HANDLE")
}

// lockFileTryFD refuses for the same reason (the daemon's inherited lock fd).
func lockFileTryFD(fd uintptr) error {
	return noPOSIX(fmt.Sprintf("locking inherited fd %d exclusively", fd), "LockFileEx on the file HANDLE")
}

// closeOnExecFD is a no-op here: descriptors are not inherited across a process
// creation the way POSIX fds are (the child gets an explicit handle list), so
// there is nothing to fence out. The lock refusal above is what a caller meets
// first in any case.
func closeOnExecFD(fd uintptr) {}

// sameFileIdentity answers comparable=false — the honest reading. A Windows
// FileInfo carries no (dev, ino) pair, so a replacement check cannot be made; both
// callers already treat "cannot compare" as "do not invent a refusal", which is
// exactly right, and neither may read it as "same file".
func sameFileIdentity(a, b os.FileInfo) (same bool, comparable bool) { return false, false }

// lockDeviceField answers comparable=false: there is no /proc/locks table here to
// spell a field for.
func lockDeviceField(fi os.FileInfo) (string, bool) { return "", false }

// fileInodeOf answers false for the same reason: no /proc, no inode, no join key.
func fileInodeOf(fi os.FileInfo) (uint64, bool) { return 0, false }

// terminalWinsize refuses, so the caller keeps the MODEL's default layout instead
// of wrapping the banner at a fabricated 0 columns.
func terminalWinsize(fd uintptr) (cols, rows int, err error) {
	return 0, 0, noPOSIX(fmt.Sprintf("reading the terminal geometry of fd %d", fd), "GetConsoleScreenBufferInfo, whose geometry is a buffer rather than a window")
}
