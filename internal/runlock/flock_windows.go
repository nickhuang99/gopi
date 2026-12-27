//go:build windows

package runlock

import (
	"errors"
	"fmt"
	"runtime"
)

// flock_windows.go — the WINDOWS HALF of this package's lock primitive, and it
// is a NAMED REFUSAL (the shape internal/sigsource/install_other.go established):
// Lock() on such a target fails with a sentence naming the missing mechanism,
// never with a fabricated success.
//
// WHAT WINDOWS WOULD NEED: there is no flock(2). The equivalent is
// LockFileEx(h, LOCKFILE_EXCLUSIVE_LOCK|LOCKFILE_FAIL_IMMEDIATELY, 0,
// 0xFFFFFFFF, 0xFFFFFFFF, &overlapped) on the file's HANDLE — a BYTE-RANGE lock
// rather than an inode lock — plus UnlockFileEx, reachable through
// golang.org/x/sys/windows (a module this tree already depends on). It is
// deliberately NOT built here: a byte-range locking implementation whose
// release semantics differ from flock's (a handle closed without UnlockFileEx
// still releases, but a range is not the whole inode) is exactly the kind of
// half-verified concurrency primitive that fails SILENTLY, and THIS HOST HAS NO
// WINDOWS to pin it against (Rule 41: inference must not serve as a criterion).
//
// WHY THE DEGRADATION IS ACCEPTABLE AND IN WHICH DIRECTION: the refusal is
// reported, and runlock's contract makes an error the caller's problem to state
// — no caller is told "you hold the lock" or "nobody holds it" when nothing was
// measured. A run that needs mutual exclusion on such a target therefore fails
// LOUDLY at the lock, which is the safe direction (two runs proceeding as though
// they held one is the outcome this package exists to prevent).
//
// THE COST, stated so it is not discovered later: on Windows every run
// directory's lock attempt fails, so no in-process mutual exclusion is provided
// by this package there. Linux and darwin behaviour is untouched: this file
// compiles only for GOOS=windows.

// errLockUnsupported is the ONE cause, named once so a caller can match it.
var errLockUnsupported = errors.New("runlock: no flock(2) binding on this target")

// lockTry always refuses; the returned error carries the platform and why.
func lockTry(n int) (err error, wouldBlock bool) {
	return fmt.Errorf("%w for %s/%s — this platform would need LockFileEx on the file HANDLE "+
		"(a byte-range lock, with different release semantics than flock on the inode), and no such binding is built here",
		errLockUnsupported, runtime.GOOS, runtime.GOARCH), false
}

// clearCloseOnExec refuses on this target: there is no flock descriptor to hand
// on (see the header of this file).
func clearCloseOnExec(n int) error {
	return fmt.Errorf("%w for descriptor %d — there is no flock descriptor to inherit on this target", errLockUnsupported, n)
}

// setCloseOnExec refuses for the same reason as clearCloseOnExec.
func setCloseOnExec(n int) error {
	return fmt.Errorf("%w for descriptor %d — there is no flock descriptor to inherit on this target", errLockUnsupported, n)
}
