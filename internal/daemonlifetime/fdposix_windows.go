//go:build windows

package daemonlifetime

import (
	"fmt"
	"runtime"
	"syscall"
)

// fdposix_windows.go — the WINDOWS HALF of the two platform facts this package
// needs, and both are NAMED REFUSALS rather than invented equivalents (the shape
// internal/sigsource/install_other.go established).
//
// ① dupAboveFloor — the POSIX shape is F_DUPFD: "duplicate onto a number at or
// above N, with close-on-exec cleared", in ONE step, because the descriptor must
// be BOTH out of the ExtraFiles renumbering range AND inheritable. Windows has
// no such verb for a CRT descriptor (its equivalent is SetHandleInformation on a
// HANDLE, and the "renumber above N" part does not exist at all — handles are
// values, not indices into a table this process can steer). A silent alternative
// (dup2 to some number) would produce a binding whose fd number the child cannot
// rely on, i.e. the SILENT unarmed watchdog that the 2026-09-14 incident was
// about — the exact failure this package exists to remove.
//
// ② termSignal — SIGKILL has no Windows equivalent this package may substitute:
// TerminateProcess is a different mechanism (no signal disposition, no self-raise
// semantics), so selfTerminate's "die by signal, reported first" contract cannot
// be honoured by it.
//
// WHY THE DEGRADATION IS ACCEPTABLE AND IN WHICH DIRECTION: armSuite returns the
// error, so ArmThisProcess FAILS LOUDLY and no process is told it is armed when
// nothing was armed — the caller's next step is a refusal, not a false binding.
// selfTerminate falls back to os.Exit with its documented 137 exit code (its own
// code path already handles "the signal could not be delivered", naming why on
// stderr), so the daemon still ends and still says why.
//
// THE COST, stated so it is not discovered later: on Windows the suite-level
// daemon-lifetime binding cannot be armed, so a daemon started by a test binary
// there is NOT bound to that binary's lifetime (it can outlive it). Linux and
// darwin behaviour is untouched: this file compiles only for GOOS=windows.

// termSignal has no value here; selfTerminate's delivery reports the error below
// instead of substituting a different mechanism.
const termSignal = 0

// raiseSelf refuses: there is no Windows spelling that delivers a POSIX signal at
// self with default-disposition semantics (see ② in the file comment).
func raiseSelf(sig syscall.Signal) error {
	return fmt.Errorf(
		"daemonlifetime: no kill(2) self-raise for %s/%s — signal %d cannot be delivered here "+
			"(TerminateProcess is a different mechanism, not a signal)",
		runtime.GOOS, runtime.GOARCH, int(sig))
}

// dupAboveFloor refuses by name (see the file comment).
func dupAboveFloor(fd uintptr, floor int) (int, error) {
	return 0, fmt.Errorf(
		"daemonlifetime: no F_DUPFD-style duplicate for %s/%s — descriptor %d cannot be renumbered above %d "+
			"with close-on-exec cleared here, and a number the child cannot rely on is the SILENT unarmed "+
			"watchdog this package exists to remove",
		runtime.GOOS, runtime.GOARCH, fd, floor)
}
