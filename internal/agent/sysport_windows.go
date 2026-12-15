//go:build windows

package agent

import (
	"fmt"
	"runtime"
)

// sysport_windows.go — THE WINDOWS HALF of the two kernel primitives
// internal/agent reads directly (sysport_posix.go is the other). Both are NAMED
// REFUSALS: this file exists so the package builds on that target and the two
// callers SAY what they cannot do there, instead of a caller vanishing at compile
// time where nobody can report on it (Rule 15).
//
// WHAT WINDOWS WOULD NEED: a change fingerprint with the same property as
// stat(2)'s ctime needs GetFileInformationByHandle's ChangeTime (available from
// Windows 10 1607 through golang.org/x/sys/windows) — a DIFFERENT field of a
// different structure, which is why it is not wired here. The writability probe
// needs an ACL evaluation (AccessCheck) rather than a mode word.
//
// Neither is built: THIS HOST HAS NO WINDOWS to pin a binding against, and the
// direction each refusal lands in is the safe one — the crashdump sweep reads an
// unmeasured fingerprint as "cannot tell" and rebuilds its index rather than
// skipping work, and the report destination reports the absence instead of
// claiming a writable parent it never checked (Rule 41: inference must not serve
// as a criterion).
//
// Linux and darwin behaviour is untouched — this file compiles only for
// GOOS=windows.

// errAgentNoPOSIX is the ONE cause, named once so a caller can match it.
var errAgentNoPOSIX = fmt.Errorf("agent: this primitive needs POSIX kernel facilities on %s/%s", runtime.GOOS, runtime.GOARCH)

// treeCTimeOf refuses rather than returning a zero fingerprint: a (0,0) pair
// would compare EQUAL to the stored marker forever, which would make the sweep
// conclude "nothing changed" on a reading it never took.
func treeCTimeOf(path string) (ctime, mtime int64, err error) {
	return 0, 0, fmt.Errorf("%w — stat(2)'s ctime/mtime for %s would need GetFileInformationByHandle's ChangeTime, and no such binding is built here", errAgentNoPOSIX, path)
}

// pathWritable refuses rather than answering "writable": the caller reports the
// absence, so a destination that could not be checked is never announced as one
// that can.
func pathWritable(path string) error {
	return fmt.Errorf("%w — access(2) W_OK for %s would need an ACL evaluation (AccessCheck), and no such binding is built here", errAgentNoPOSIX, path)
}
