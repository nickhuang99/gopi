//go:build windows

package tools

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"syscall"
)

// sysport_windows.go — THE WINDOWS HALF of every kernel primitive this package
// reads for its child-process lifecycle (sysport_posix.go is the other). It is a
// NAMED REFUSAL, not a port: the shape internal/sigsource/install_other.go,
// internal/runlock/flock_windows.go and internal/shot/sysport_windows.go already
// established.
//
// WHY A REFUSAL AND NOT A STUB: a primitive that answered a plausible zero would
// let a caller read "the child exited with status 0", "no process holds that
// pipe" or "I hold the inbox lock" as MEASUREMENTS of a kernel this run never
// asked. Every one of those is the direction that hides a defect instead of
// reporting one (Rule 15, Rule 41).
//
// WHAT WINDOWS WOULD NEED, listed so a future port starts from facts: process
// groups and sessions do not exist (a JOB OBJECT is a different identity than the
// pid this package records, which is why none is substituted); signalling is
// TerminateProcess(handle, code), not a signal number; kill(pid,0) as a liveness
// probe has no equivalent that distinguishes existence from permission; the pipe
// inode is a FILE_ID_INFO via GetFileInformationByHandle, and /proc does not
// exist at all — so the ENTIRE bash-escape and zombie-reaping machinery above
// this layer has no input on that target.
//
// None of it is built here: THIS HOST HAS NO WINDOWS to pin a binding against,
// and an unverified replacement for a kernel primitive is worse than a named
// absence (Rule 41: inference must not serve as a criterion).
//
// Linux and darwin behaviour is untouched — this file compiles only for
// GOOS=windows.

// errToolsNoPOSIX is the ONE cause, named once so a caller can match it with
// errors.Is instead of reading a sentence.
var errToolsNoPOSIX = errors.New("tools: this package's child-process lifecycle needs POSIX kernel facilities")

// noPOSIX builds the refusal for one primitive, naming the platform and the
// mechanism it would take.
func noPOSIX(what, wouldNeed string) error {
	return fmt.Errorf("%w — %s is unavailable on %s/%s (it would need %s, and no such binding is built here)",
		errToolsNoPOSIX, what, runtime.GOOS, runtime.GOARCH, wouldNeed)
}

// childGroupSysProcAttr answers the ZERO struct: it sets no attribute and claims
// none. `Setpgid` does not exist on this target's SysProcAttr (checked with
// `go doc syscall.SysProcAttr`, not from memory), so the child is NOT isolated
// into its own group and the group signal the teardown addresses has no
// addressee — sysport_posix's killGroup refuses by name, which is where the
// caller learns it.
func childGroupSysProcAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{} }

// childSessionSysProcAttr answers the same zero struct, for the same reason:
// `Setsid` does not exist here, and a job object is a different id than the pid
// this package records.
func childSessionSysProcAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{} }

// processGroupID refuses, so every caller that measures before addressing a
// group reports "cannot prove ownership" and degrades to the per-pid path.
func processGroupID(pid int) (int, error) {
	return 0, noPOSIX(fmt.Sprintf("reading the process group of pid %d", pid), "a job object, since process groups do not exist")
}

// callerProcessGroupID answers -1, which is not a group id any caller can
// address (Rule 42's own sentinel: 0 and -1 are the broadcast addresses, and a
// negative answer can never equal a real pgid). The refusal itself comes from
// killGroup.
func callerProcessGroupID() int { return -1 }

// killPID refuses: there is no signal delivery here, only TerminateProcess on a
// handle this run does not hold.
func killPID(pid int, sig syscall.Signal) error {
	return noPOSIX(fmt.Sprintf("signalling pid %d with %v", pid, sig), "TerminateProcess on the process handle")
}

// killGroup refuses. Rule 42 is satisfied trivially: a negative pid is not an
// address on this target and no substitute is invented.
func killGroup(pgid int, sig syscall.Signal) error {
	return noPOSIX(fmt.Sprintf("signalling process group %d with %v", pgid, sig), "a job object, since process groups do not exist")
}

// probeProcess is kill(pid, 0): existence without delivery. Both callers accept a
// non-nil error as "not provably alive", so refusing is the safe direction — it
// never lets a dead holder look alive, and never claims a live one is dead
// without a measurement.
func probeProcess(pid int) error {
	return noPOSIX(fmt.Sprintf("probing whether pid %d exists", pid), "an OpenProcess handle, since kill(pid,0) has no equivalent")
}

// fdInode answers 0, which every caller already reads as "could not be read"
// (Rule 15a) — that is the honest answer: a Windows descriptor has no inode
// number, and a fabricated 0-as-value would be indistinguishable from the
// sentinel.
func fdInode(f interface{ Fd() uintptr }) uint64 { return 0 }

// fileInodeOf answers 0 for the same reason: /proc/locks does not exist here, so
// there is no join key to compute.
func fileInodeOf(st os.FileInfo) uint64 { return 0 }

// lockFileExclusive refuses. The direction matters and is the safe one: the
// session inbox serialises its appends through this lock, so a refused open
// means "leave the inbox alone", never "write it unserialised" — which is
// exactly the corruption the lock exists to prevent.
func lockFileExclusive(f *os.File) error {
	name := ""
	if f != nil {
		name = f.Name()
	}
	return noPOSIX(fmt.Sprintf("locking %s exclusively", name), "LockFileEx on the file HANDLE (a byte-range lock, with different release semantics)")
}

// unlockFile has nothing to release, for the same reason.
func unlockFile(f *os.File) error { return nil }

// exitWasSignalled answers false: there is no WaitStatus to read here, and "not
// killed by a signal" is the reading that lets the caller report the exit CODE
// rather than inventing a signal death it never observed.
func exitWasSignalled(err error) bool { return false }
