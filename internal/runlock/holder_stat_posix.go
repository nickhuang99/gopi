//go:build !windows

package runlock

import "syscall"

// holder_stat_posix.go — the POSIX half of the lock-file identity reading used
// by LiveHolderOf to look the file up in /proc/locks.
//
// Split by GOOS for ONE reason: windows has no syscall.Stat_t, so a caller that
// spells the assertion itself cannot compile there (holder_stat_windows.go names
// that absence). The conversion is unchanged from the pre-split code —
// statDeviceID(st) picks the platform's width (linux uint64, darwin int32/uint32
// widened), and st.Ino is the inode.

// fileDevIno returns the (device, inode) pair that identifies a lock file, and
// ok=false when this platform cannot read it.
func fileDevIno(fi interface{ Sys() any }) (dev, ino uint64, ok bool) {
	st, isStat := fi.Sys().(*syscall.Stat_t)
	if !isStat {
		return 0, 0, false
	}
	return statDeviceID(st), st.Ino, true
}

// statIdentityUnsupportedReason is empty on a target that CAN read the identity:
// a caller appends it to a refusal only when it says something.
func statIdentityUnsupportedReason() string { return "" }
