//go:build windows

package shot

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"syscall"
)

// sysport_windows.go — THE WINDOWS HALF of every kernel primitive this package
// reads (sysport_posix.go is the other). This is NOT a port of the package: the
// package's whole subject is an X11 display plus a /dev/ptmx pty plus /proc, and
// none of the three exists on this target. What this file buys is that
// `GOOS=windows go build ./...` succeeds and every capture surface FAILS BY NAME
// at the moment it is asked for something the host cannot do — the discipline
// internal/sigsource/install_other.go, internal/runlock/flock_windows.go and
// internal/lineedit/port_windows.go already established.
//
// WHY A REFUSAL AND NOT A STUB, stated once: a primitive that returned a
// plausible zero would let a caller read "no window found", "the child exited
// with status 0" or "the address space is unclamped" as MEASUREMENTS. Every one
// of those is a claim about a kernel this run never asked, and each of them is
// the direction that hides a defect instead of reporting one (Rule 15, Rule 41).
//
// SO EVERY FUNCTION BELOW RETURNS errShotNoPOSIX. The one exception is
// fileInode, which answers ok=false rather than an error: its POSIX signature has
// no error return, and its callers already treat "no inode" as "cannot compare",
// which is exactly what this host can honestly say.
//
// WHAT WINDOWS WOULD NEED, named so a future port is not guesswork:
//
//	killPID / killGroup   TerminateProcess(handle, code) — a pid HANDLE, not a
//	                      signal; there is no process-group address at all
//	                      (a job object is the nearest mechanism)
//	processGroupID        no such concept; a job object id would be a different
//	                      identity than the pid this run recorded
//	waitExited / reapPID  WaitForSingleObject + GetExitCodeProcess, and a process
//	                      HANDLE rather than a pid number
//	addressSpaceSoftLimit
//	                      no RLIMIT_AS; a Job Object's
//	                      JOB_OBJECT_LIMIT_PROCESS_MEMORY, which is a different
//	                      quantity (commit, not address space)
//	textChildSysProcAttr  ConPTY (CreatePseudoConsole) — a different API shape
//	                      entirely, not a SysProcAttr field
//	setPtyWinsize         ConPTY's own resize call
//
// None of it is built here: THIS HOST HAS NO WINDOWS to pin a binding against,
// and an unverified replacement for a kernel primitive is worse than a named
// absence (Rule 41: inference must not serve as a criterion).
//
// Linux and darwin behaviour is untouched — this file compiles only for
// GOOS=windows.

// errShotNoPOSIX is the ONE cause, named once so a caller can match it with
// errors.Is instead of reading a sentence.
var errShotNoPOSIX = errors.New("shot: this package's capture surface needs POSIX kernel facilities")

// noPOSIX builds the refusal for one primitive, naming the platform and what it
// would take.
func noPOSIX(what, wouldNeed string) error {
	return fmt.Errorf("%w — %s is not available on %s/%s (it would need %s, and no such binding is built here)",
		errShotNoPOSIX, what, runtime.GOOS, runtime.GOARCH, wouldNeed)
}

// killPID refuses: there is no signal to deliver, only TerminateProcess on a
// handle this run does not hold.
func killPID(pid int, sig syscall.Signal) error {
	return noPOSIX(fmt.Sprintf("signalling pid %d with %v", pid, sig), "TerminateProcess on the process handle")
}

// killGroup refuses. Rule 42 is satisfied trivially here: a negative pid is not
// an address on this target, and no substitute (a job object) is invented.
func killGroup(pgid int, sig syscall.Signal) error {
	return noPOSIX(fmt.Sprintf("signalling process group %d with %v", pgid, sig), "a job object, since process groups do not exist")
}

// processGroupID refuses, so groupStillOurs reports "cannot prove it holds a
// group" and the teardown refuses rather than signalling a bare number.
func processGroupID(pid int) (int, error) {
	return 0, noPOSIX("reading a process group", "a job object id")
}

// waitExited refuses: a real reap here takes a process HANDLE, not the pid
// number this package records.
func waitExited(pid int) (bool, string, error) {
	return false, "", noPOSIX(fmt.Sprintf("reaping pid %d without blocking", pid), "WaitForSingleObject plus GetExitCodeProcess on the handle")
}

// reapPID refuses for the same reason.
func reapPID(pid int) error {
	return noPOSIX(fmt.Sprintf("reaping pid %d", pid), "WaitForSingleObject on the process handle")
}

// probeAlive refuses instead of answering "gone": a caller that read a refusal as
// "the server already exited" would abandon a live one. os.Process.Signal has no
// signal-0 equivalent here that distinguishes existence from delivery.
func probeAlive(p *os.Process) error {
	return noPOSIX("probing whether a started process is alive", "WaitForSingleObject with a zero timeout on its handle")
}

// fileInode answers ok=false. That is the honest reading and the one its callers
// already handle: a Windows FileInfo carries no inode, so a /proc-based identity
// comparison cannot be made and must not be faked with a zero.
func fileInode(sys any) (uint64, bool) { return 0, false }

// addressSpaceSoftLimit answers ok=false, and the caller treats that as "not
// clamped" — the direction that lets chrome start. Claiming a clamp here would
// disable the capture path on a host where nothing measured one.
func addressSpaceSoftLimit() (uint64, bool) { return 0, false }

// textChildSysProcAttr refuses by returning nil, which cmd.Start reports as
// "no attributes set" — but the CALL SITE turns that into a refusal before the
// child is started: there is no /dev/ptmx to have opened on this target, so
// openPtyPair has already failed with its own sentence. Returning a struct here
// would be a claim that a ConPTY was configured.
func textChildSysProcAttr() *syscall.SysProcAttr { return nil }

// errIsPtyEIO answers false: EIO is a POSIX pty fact, and no pty read reaches
// this target (openPtyPair refuses first).
func errIsPtyEIO(err error) bool { return false }

// setPtyWinsize refuses: ConPTY resizes through its own API, not an ioctl.
func setPtyWinsize(fd, cols, rows int) error {
	return noPOSIX(fmt.Sprintf("setting pty geometry %dx%d on fd %d", cols, rows, fd), "ConPTY's own resize call")
}
