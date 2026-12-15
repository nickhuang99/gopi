//go:build windows

package uiclient

import (
	"errors"
	"fmt"
	"os"
	"runtime"
)

// sgrstream_lock_windows.go — the WINDOWS half of the SGR stream's one-writer
// guard (sgrstream_lock_posix.go is the other), and it is a NAMED REFUSAL.
//
// WHAT WINDOWS WOULD NEED: there is no flock(2). The nearest mechanism is
// LockFileEx(h, LOCKFILE_EXCLUSIVE_LOCK|LOCKFILE_FAIL_IMMEDIATELY, …) on the
// file's HANDLE — a BYTE-RANGE lock, not an inode lock, with different release
// semantics — reachable through golang.org/x/sys/windows. It is deliberately NOT
// built here: this host has no Windows to pin a concurrency primitive against,
// and a half-verified lock that fails silently is exactly the class of defect the
// lock exists to prevent (Rule 41: inference must not serve as a criterion).
//
// WHY A REFUSAL IS THE SAFE DIRECTION, and not just the cheap one: OpenSgrStream
// treats a lock error as "refuse to truncate" — so on this target every open is
// refused with a sentence saying so. The failure lands on the side of NOT
// destroying an artifact. The opposite choice (proceed unlocked) would let a
// second writer truncate a recording in progress, which is the measured damage
// the lock's own comment describes.
//
// THE COST, stated so it is not discovered later: the SGR raw-append leg is
// unavailable on Windows. linux and darwin behaviour is untouched — this file
// compiles only for GOOS=windows.

// errStreamLockUnsupported is the ONE cause, named once so the caller can match
// it with errors.Is.
var errStreamLockUnsupported = errors.New("uiclient: no flock(2) binding on this target")

// lockStreamFile always refuses; the error states the platform and the missing
// mechanism.
func lockStreamFile(f *os.File) error {
	name := ""
	if f != nil {
		name = f.Name()
	}
	return fmt.Errorf("%w — %s cannot be held exclusively on %s/%s (it would need LockFileEx on the file HANDLE, and no such binding is built here)",
		errStreamLockUnsupported, name, runtime.GOOS, runtime.GOARCH)
}
