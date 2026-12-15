//go:build unix

package scratch

import (
	"errors"
	"fmt"
	"syscall"
)

// platform_unix_stat.go — the two POSIX primitive readings every unix target
// this tree builds for can answer: the attachments-archive reopen probe and the
// ST(2) device id.
//
// WHY THESE ARE ONE FILE AND THE CLAMP IS TWO: the clamp differs per target
// because the RESOURCE CONSTANT and the FIELD TYPE differ (openbsd has no
// RLIMIT_AS; freebsd's Max is int64). These two do not differ at all across
// unix — `syscall.Open` with O_NOFOLLOW/O_CLOEXEC and `syscall.Stat_t` with a
// Dev field are there on every one of them (measured on go1.24.0: linux,
// android, darwin, ios, freebsd, netbsd, openbsd, dragonfly, solaris, illumos,
// aix all bind both) — while the three non-unix targets (windows, plan9, js,
// wasip1) have neither, and get the named refusal in platform_notunix.go.
//
// They live here rather than in a caller so that NO CALLER SPELLS syscall.Stat_t
// inline: that spelling cannot compile on a target with no Stat_t, and the error
// lands in the caller's package, which is exactly the shape this run exists to
// remove (the call site is internal/scratch/attachments_archive.go's device
// probe — one line, one place to move).

// reopenIsProvablyGone answers the one question the attachments-archive probe
// asks after removing its own probe file: is the path now provably ABSENT?
//
// syscall.Open with O_NOFOLLOW — a symlink swapped in while the probe was open
// must NOT be followed, and only ENOENT (created, written, removed, gone) is the
// collectable answer. Any other errno (EACCES, ELOOP, …) is unmeasured and
// therefore KEEP. This is exactly what the call site did inline before the split.
func reopenIsProvablyGone(probe string) bool {
	fd, oerr := syscall.Open(probe, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if oerr == nil {
		_ = syscall.Close(fd) //stylegate:ignore closing a descriptor we only opened to answer "is it still there"; the answer is already KEEP
		return false
	}
	return oerr == syscall.ENOENT
}

// statDeviceOf is the ST(2) device-id reading — `stat -c %d`'s number — for the
// unix targets whose syscall package binds stat(2).
//
// THE CONVERSION IS UNCHANGED FROM WHAT THE CALL SITES DID: `uint64(st.Dev)`.
// MEASURED per target on go1.24.0 — Dev is uint64 (linux, android, freebsd,
// netbsd, solaris, illumos, aix), uint32 (dragonfly), int32 (darwin, ios,
// openbsd) — each a widening (or a lossless same-width read) of a non-negative
// volume id, so no reading moves; this file only moves WHERE it is read.
func statDeviceOf(path string) (uint64, error) {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return 0, fmt.Errorf("stat(%s): %w", path, err)
	}
	return uint64(st.Dev), nil
}

// mountEndpointDisconnected reports whether err is the kernel's "transport
// endpoint is not connected" — the answer that authorises detaching a dead FUSE
// mount (mount_detach.go's probeMountPoint).
//
// It is a primitive rather than an inline comparison for the same reason as the
// two above: ENOTCONN is not declared on plan9 or windows (measured), so a
// caller that spells it inline cannot compile there, and the error would land in
// mount_detach.go — a file with nothing platform-specific in it.
func mountEndpointDisconnected(err error) bool { return errors.Is(err, syscall.ENOTCONN) }
