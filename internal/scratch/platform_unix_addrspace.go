//go:build unix && !openbsd

package scratch

import (
	"syscall"
)

// platform_unix_addrspace.go — the full POSIX child-resource clamp: every unix
// target whose <sys/resource.h> actually declares RLIMIT_AS.
//
// WHAT SELECTS THIS FILE, MEASURED on go1.24.0 with `GOOS=<target> go doc
// syscall.RLIMIT_AS` for every unix target this tree builds for:
//
//	present   linux android darwin ios freebsd netbsd dragonfly solaris illumos aix
//	ABSENT    openbsd  (its whole RLIMIT_* set is CORE/CPU/DATA/FSIZE/NOFILE/STACK)
//
// THE TAG USED TO BE `!windows`, which reads as a platform list and behaves as
// one — it also selected plan9, js and wasip1 (no rlimit at all; Go's own `unix`
// tag excludes all three), and freebsd/dragonfly, whose `Rlimit.Max` is int64 (a
// compile error against a uint64 constant). Both of those are now their own
// files, so this one may assume exactly what it uses.

// rlimitAddressSpaceResource is RLIMIT_AS, the address-space resource. Taken
// from the standard library rather than mirrored (Rule 1/13) — and it really
// does differ per target (measured: 0x9 linux, 0x5 darwin/ios, 0xa freebsd/
// netbsd/dragonfly, 0x6 solaris/illumos/aix), so a mirrored integer would be
// wrong on most of them.
const rlimitAddressSpaceResource = syscall.RLIMIT_AS

// rlimitClampSupported reports whether this target can read and lower a process
// resource limit at all. It can.
func rlimitClampSupported() bool { return true }

// rlimitUnsupportedReason is empty on a target that CAN enforce the clamp: the
// caller renders "not enforced" text only when it is non-empty.
func rlimitUnsupportedReason() string { return "" }

// rlimitAddressSpaceUnsupportedReason is empty here: the address-space knob is
// available on this target.
func rlimitAddressSpaceUnsupportedReason() string { return "" }

// clampAddressSpace is the address-space knob's ONE call site (limits.go), so
// the resource constant lives only in the files whose target has such a knob.
func clampAddressSpace(want uint64) (uint64, bool) {
	return clampToParent(rlimitAddressSpaceResource, want)
}

// clampToParent returns the value the child may actually be given: the policy
// value, or the inherited HARD limit when that is lower. apply=false means "do
// not touch this knob" — either the knob is off (want == 0) or the inherited
// ceiling is already at or below the policy (nothing left to tighten).
//
// The comparison goes through rlimitValue (platform_rlimit.go), so this body is
// literally the same source line on the uint64 targets AND on freebsd's and
// dragonfly's int64 ones, instead of two copies kept in step by hand.
func clampToParent(resource int, want uint64) (uint64, bool) {
	if want == 0 {
		return 0, false
	}
	var current syscall.Rlimit
	if err := syscall.Getrlimit(resource, &current); err == nil {
		if max := rlimitValue(current.Max); max != rlimitInfinity && max <= want {
			return 0, false // already at least as strict: never RAISE a limit
		}
	}
	return want, true
}
