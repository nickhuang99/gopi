//go:build windows

package runlock

import (
	"fmt"
	"runtime"
)

// holder_stat_windows.go — the WINDOWS HALF of the lock-file identity reading,
// and it reports "cannot read it" by name rather than fabricating a key.
//
// WHAT WINDOWS WOULD NEED: /proc/locks has no counterpart, so LiveHolderOf's
// whole question ("which process holds a kernel flock on this inode?") has no
// answer on this target — the identity pair itself is
// (dwVolumeSerialNumber, nFileIndexHigh/Low) from GetFileInformationByHandle on
// a HANDLE, not (st_dev, st_ino) from an os.FileInfo. Both halves are absent,
// and THIS HOST HAS NO WINDOWS to pin either against.
//
// WHY THE DEGRADATION IS ACCEPTABLE AND IN WHICH DIRECTION: LiveHolderOf turns
// ok=false into LockStateUnmeasured with the reason appended — never
// LockStateFree. That is the one answer this package exists never to give
// unobserved ("no process holds this lock" with nothing measured).
//
// THE COST: on Windows the lock-holder diagnosis cannot name a holder; a caller
// that needs it gets "unmeasured" plus the cause. Linux and darwin behaviour is
// untouched: this file compiles only for GOOS=windows.

// fileDevIno always reports that the identity is unreadable here.
func fileDevIno(fi interface{ Sys() any }) (dev, ino uint64, ok bool) {
	return 0, 0, false
}

// statIdentityUnsupportedReason names the absence for the refusal text.
func statIdentityUnsupportedReason() string {
	return fmt.Sprintf(" — this platform (%s/%s) has neither a stat(2) identity nor a /proc/locks ledger, "+
		"so kernel lock holders cannot be listed here", runtime.GOOS, runtime.GOARCH)
}
