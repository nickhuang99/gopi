//go:build unix && openbsd

package scratch

import (
	"runtime"
	"syscall"
)

// platform_unix_noas.go — the clamp on the ONE unix target whose <sys/resource.h>
// carries neither knob this package lowers: openbsd.
//
// MEASURED, not inferred (go1.24.0):
//
//	$ grep -E 'RLIMIT_[A-Z]+ +=' $GOROOT/src/syscall/zerrors_openbsd_amd64.go
//	RLIMIT_CORE 0x4  RLIMIT_CPU 0x0  RLIMIT_DATA 0x2
//	RLIMIT_FSIZE 0x1 RLIMIT_NOFILE 0x8 RLIMIT_STACK 0x3
//
// Two facts follow, and this file states both instead of rounding them to one
// boolean:
//
//   - There is NO RLIMIT_AS. openbsd bounds a process's memory through
//     RLIMIT_DATA / RLIMIT_STACK and its own login classes; there is no
//     unlimited-address-space resource to lower, which is why the standard
//     library does not export one either.
//   - There is NO RLIMIT_NPROC. openbsd does not charge a per-UID process limit
//     the way linux does.
//
// So NOTHING this package lowers is available here: rlimitClampSupported() is
// false and the reason names both missing resources. The alternative spelling —
// claim support and emit `ulimit -v`/`ulimit -u` anyway — would print a shell
// refusal into /dev/null on every command (the clamp is carried by a `bash -c`
// preamble built for linux/darwin) and an operator would read a bound that does
// not exist. That is the silent non-enforcement Rule 15 forbids, so it is not
// done here.
//
// THE COMPILE FACTS ARE STILL DIFFERENT FROM THE NON-UNIX TARGETS, which is why
// this is its own file rather than one more arm of platform_notunix.go:
// `syscall.Rlimit` and `syscall.Getrlimit` DO exist on openbsd (and its Max is
// uint64), so the code below can be a real reading-taking shape; it simply has
// no resource to pass. A future openbsd clamp (RLIMIT_DATA for the memory knob)
// belongs here, with the measurement that pins it.

// rlimitAddressSpaceResource has no value on openbsd. It is 0 so the package
// still declares the name every target carries; it is never passed to a syscall
// because clampAddressSpace answers "do not touch this knob" without reading it.
const rlimitAddressSpaceResource = 0

// rlimitClampSupported reports that neither knob this package lowers exists on
// openbsd.
func rlimitClampSupported() bool { return false }

// rlimitUnsupportedReason names both missing resources for the operator-facing
// report (limits.go's LimitReport renders it after "NOT ENFORCED").
func rlimitUnsupportedReason() string {
	return "this platform has no rlimit to lower either knob: " + runtime.GOOS + "/" + runtime.GOARCH +
		" declares no RLIMIT_AS and no RLIMIT_NPROC (its RLIMIT_* set is CORE/CPU/DATA/FSIZE/NOFILE/STACK), " +
		"so the address-space and process-count clamps are both DECLARED BUT NOT ENFORCED here"
}

// rlimitAddressSpaceUnsupportedReason is empty: rlimitUnsupportedReason already
// names the missing address-space resource, and a second sentence would repeat
// it in the same report line.
func rlimitAddressSpaceUnsupportedReason() string { return "" }

// clampAddressSpace is the named no-op for a resource this platform does not
// have: apply=false means "do not touch this knob" — the honest answer, rather
// than a value nothing measured.
func clampAddressSpace(want uint64) (uint64, bool) { return 0, false }

// clampToParent is the same reading shape every other unix target uses (so a
// future openbsd knob reaches it unchanged), against a resource number the
// caller supplies. It is unreachable from limits.go on this target because
// rlimitClampSupported() is false.
func clampToParent(resource int, want uint64) (uint64, bool) {
	if want == 0 {
		return 0, false
	}
	var current syscall.Rlimit
	if err := syscall.Getrlimit(resource, &current); err == nil {
		if max := rlimitValue(current.Max); max != rlimitInfinity && max <= want {
			return 0, false
		}
	}
	return want, true
}
