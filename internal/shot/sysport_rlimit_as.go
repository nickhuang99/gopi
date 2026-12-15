//go:build !windows && !openbsd

package shot

import (
	"syscall"
)

// sysport_rlimit_as.go — the address-space reading on every target whose
// <sys/resource.h> actually DECLARES an address-space resource.
//
// WHAT SELECTS THIS FILE, MEASURED on go1.24.0 with `GOOS=<target> go doc
// syscall.RLIMIT_AS` for every unix target this repo builds for:
//
//	present   linux android darwin ios freebsd netbsd dragonfly solaris illumos aix
//	ABSENT    openbsd  (its whole RLIMIT_* set is CORE/CPU/DATA/FSIZE/NOFILE/STACK)
//	absent, with the struct too   windows plan9 js wasip1
//
// THE TAG IS `!windows && !openbsd` AND NOT `!windows`, which is the whole fix:
// the old tag read as a platform family and behaved as a capability claim, so it
// also selected a target carrying no such constant and ONE PACKAGE failed to
// compile there (measured at sysport_posix.go:119, `undefined:
// syscall.RLIMIT_AS`). Each absence now has its own arm — sysport_windows.go
// (the non-POSIX half) and sysport_rlimit_noas.go (the openbsd refusal) — so this
// file may assume exactly the two things it uses.
//
// `unix` is deliberately NOT part of the tag: this package is an X11+pty capture
// package and already refuses by name on the non-unix targets through
// sysport_windows.go and the pdeathsig split; narrowing this one file to `unix`
// would re-open the `undefined:` break in the shared call site for plan9/js/
// wasip1, which is the shape pdeathsig_platforms_test.go exists to catch.
//
// NOTE the freebsd/dragonfly case is NOT a tag here and must never become one:
// those two DO have RLIMIT_AS, they only declare the field as int64, so their
// difference is handled by rlimitFieldValue (sysport_rlimit_field.go) INSIDE
// this body. Excluding them by tag would make a readable limit read as absent.

// addressSpaceSoftLimit reads THIS process's soft RLIMIT_AS. ok=false means the
// limit could not be read, which the caller treats as "not clamped" — the
// direction that lets chrome start rather than the one that refuses to.
func addressSpaceSoftLimit() (uint64, bool) {
	var lim syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_AS, &lim); err != nil {
		return 0, false
	}
	// Through the normaliser, so this is the same source line on the uint64
	// targets and on freebsd's / dragonfly's int64 ones.
	return rlimitFieldValue(lim.Cur), true
}
