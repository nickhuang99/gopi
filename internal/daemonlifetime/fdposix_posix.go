//go:build !windows

package daemonlifetime

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// fdposix_posix.go — the POSIX half of the TWO platform facts armSuite and
// selfTerminate need, so a target whose syscall package lacks them gets a file of
// its own (fdposix_windows.go, a named degradation) instead of a hole that
// removes the functions from the build.
//
// Nothing here changes linux or darwin behaviour: these bodies are the calls the
// two call sites used to spell inline.

// dupAboveFloor returns a fresh descriptor for fd, numbered at or above floor,
// with close-on-exec CLEARED (F_DUPFD's semantics) — one step, which is what makes
// the inherited read end both unclobberable (above the ExtraFiles renumbering
// range) and inheritable.
func dupAboveFloor(fd uintptr, floor int) (int, error) {
	return unix.FcntlInt(fd, unix.F_DUPFD, floor)
}

// termSignal is SIGKILL: the signal a watchdog uses to end a daemon that outlived
// its holder, and the one selfTerminate re-raises at itself.
const termSignal = unix.SIGKILL

// raiseSelf delivers sig to THIS process. Only termSignal is ever passed here; it
// is not a liveness probe (signal 0 is never used on this path).
func raiseSelf(sig syscall.Signal) error { return syscall.Kill(os.Getpid(), sig) }
