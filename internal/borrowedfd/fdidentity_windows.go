//go:build windows

package borrowedfd

import (
	"fmt"
	"runtime"
)

// fdidentity_windows.go — the WINDOWS HALF of release.go's identity instrument,
// and both functions here are NAMED REFUSALS rather than approximations. The
// shape is internal/sigsource/install_other.go's: a target that cannot answer
// says so, by name, and never returns a value a caller could mistake for a
// reading.
//
// WHAT WINDOWS WOULD NEED, and why neither is approximated:
//
//	fdFacts — the POSIX reading is fstat(2) on a NUMBER (dev + ino). Windows
//	    addresses an object by HANDLE, not by number, and its identity pair is
//	    (dwVolumeSerialNumber, nFileIndexHigh/Low) from
//	    GetFileInformationByHandle — reachable only from a handle, so a probe that
//	    starts from an int would first have to invent the handle. The tree has no
//	    binding for that, and THIS HOST HAS NO WINDOWS to pin its failure modes
//	    against (an invalid handle, a handle without FILE_READ_ATTRIBUTES, a
//	    directory). Writing one now would be an unverified implementation
//	    wearing a measurement's clothes (Rule 41: inference must not serve as a
//	    criterion).
//
//	closeFD — Windows' syscall.Close takes a Handle, and an int is NOT a handle.
//	    The conversion that would compile (`syscall.Handle(n)`) is precisely the
//	    guess this package exists to forbid: on Windows the CRT descriptor table
//	    and the kernel's handle table are different spaces, so casting a CRT
//	    descriptor to a Handle closes an unrelated object — the class of defect
//	    Release() was written to stop, reintroduced inside the guard itself.
//
// WHY THE DEGRADATION IS ACCEPTABLE AND IN WHICH DIRECTION: every caller of this
// instrument on Windows gets an ERROR, and release.go's contract turns an error
// into a REFUSAL to close (`Identity.Check()` reports the failure and
// `Release()` returns it without closing). So the degraded behaviour is "refuse
// to release" — the safe direction that leaves a descriptor open rather than
// closing a stranger's — and it is never silent.
//
// It is ALSO mostly unreachable in practice on this target, which is why the
// refusal costs nothing: IdentityOf reads /proc/self/fd, and windows has no
// procfs, so the readlink fails first with its own named cause. This file exists
// so that the FALLBACK is honest rather than an invented identity.
//
// THE COST, stated so it is not discovered later: on Windows no descriptor can be
// identified or released through this instrument, so the recycle-window guard is
// inert there (a caller that must close a borrowed number on Windows has no
// guard from this package). Linux and darwin behaviour is untouched: this file
// compiles only for GOOS=windows.

// fdFacts cannot read a descriptor identity on this target. See the file comment.
func fdFacts(n int) (dev, ino uint64, err error) {
	return 0, 0, fmt.Errorf(
		"borrowedfd: no descriptor-identity probe for %s/%s — descriptor %d would need "+
			"GetFileInformationByHandle on a HANDLE (volume serial + file index), and an int is not a handle here",
		runtime.GOOS, runtime.GOARCH, n)
}

// closeFD cannot release a descriptor by NUMBER on this target. See the file
// comment: every spelling that compiles is a cast between two different tables.
func closeFD(n int) error {
	return fmt.Errorf(
		"borrowedfd: no int-addressed close for %s/%s — syscall.Close takes a Handle, and descriptor %d "+
			"belongs to a different table; closing it as one would release an unrelated object",
		runtime.GOOS, runtime.GOARCH, n)
}
