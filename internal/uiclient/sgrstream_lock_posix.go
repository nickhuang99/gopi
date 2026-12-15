//go:build !windows

package uiclient

import (
	"os"
	"syscall"
)

// sgrstream_lock_posix.go — the POSIX half of the ONE kernel facility
// OpenSgrStream relies on to refuse a second live recorder: flock(2).
// sgrstream_lock_windows.go is the other half, and it is a NAMED REFUSAL (the
// shape internal/runlock/flock_windows.go and
// internal/sigsource/install_other.go already established).
//
// WHY IT IS A PRIMITIVE INSTEAD OF THE CALL SITE: `syscall.Flock` and its
// LOCK_EX/LOCK_NB flags do not exist on a target whose syscall package has no
// flock binding, so a call site naming them cannot compile at all there —
// `GOOS=windows go build ./...` reported exactly these three undefined names.
// Splitting the primitive keeps the caller (and its long argument about WHY the
// lock precedes the truncation) in one platform-independent file.
//
// The POSIX body is the code that was at the call site before the split:
// behaviour on linux and darwin is unchanged.

// lockStreamFile takes a non-blocking EXCLUSIVE flock on the open file. A
// would-block answer is returned as an ERROR like any other, because for this
// caller the two are the same decision: refuse to truncate, and say why.
func lockStreamFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}
