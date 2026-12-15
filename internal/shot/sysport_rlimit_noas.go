//go:build !windows && openbsd

package shot

import (
	"fmt"
	"runtime"
)

// sysport_rlimit_noas.go — the NAMED REFUSAL for the one unix target whose
// <sys/resource.h> carries no address-space resource: openbsd.
//
// MEASURED, not inferred (go1.24.0):
//
//	$ GOOS=openbsd GOARCH=amd64 go doc syscall.RLIMIT_AS
//	doc: no symbol RLIMIT_AS in package syscall
//	$ grep -E 'RLIMIT_[A-Z]+ +=' $GOROOT/src/syscall/zerrors_openbsd_amd64.go
//	RLIMIT_CORE 0x4  RLIMIT_CPU 0x0  RLIMIT_DATA 0x2
//	RLIMIT_FSIZE 0x1 RLIMIT_NOFILE 0x8 RLIMIT_STACK 0x3
//
// So the reading cannot be performed AT ALL here — and the three ways to spell
// that answer are not equivalent:
//
//  1. tag openbsd out and let the call site lose the function → the package
//     does not compile and the break lands in launch.go, which no platform tags
//     (the exact shape pdeathsig_platforms_test.go records for its own pair).
//  2. substitute RLIMIT_DATA (or RLIMIT_RSS) — it COMPILES and it LIES: DATA is
//     the data segment, not the address space, so a host with a 1 GiB DATA bound
//     would be reported as a 1 GiB ADDRESS-SPACE bound and chrome's 64 GiB
//     reservation would be read as "will not fit" on a host with no such limit.
//     That is the silent behaviour change Rule 15 forbids.
//  3. answer (0, false) from a file that SAYS WHY — what this file does.
//
// WHY (0, false) IS THE HONEST ANSWER AND NOT A STUB. `ok=false` already has one
// meaning everywhere addressSpaceClamped is asked (launch.go:431): "this run
// could not read a bound", which it treats as not-clamped so chrome starts. That
// is not a fabricated value — it is the same answer a failed Getrlimit gives,
// and it is TRUE here: openbsd imposes no address-space rlimit, so "not clamped
// by RLIMIT_AS" is a correct statement about this kernel, not an unknown.
//
// internal/scratch/platform_unix_noas.go reached the same conclusion for the
// clamp side of the same fact, with the same criteria; this file is the reading
// side of it. The two are separate packages (scratch's identifiers are
// unexported and speak the clamp's policy unit), so the shared thing here is the
// MEASUREMENT, not a second platform list.

// errShotNoAddressSpaceResource names this platform's one missing knob, so a
// caller that wants to report "why is nothing clamped here" can match it with
// errors.Is instead of re-deriving the platform set.
var errShotNoAddressSpaceResource = fmt.Errorf(
	"shot: %s/%s declares no RLIMIT_AS (its RLIMIT_* set is CORE/CPU/DATA/FSIZE/NOFILE/STACK), "+
		"so this process's address-space soft limit cannot be read here",
	runtime.GOOS, runtime.GOARCH)

// addressSpaceSoftLimit answers ok=false, and NAMES the reason in the doc rather
// than returning a substituted quantity: there is no address-space resource on
// this target to read, so no measurement exists. The zero is never compared —
// addressSpaceClamped returns before it looks at the value when ok is false.
func addressSpaceSoftLimit() (uint64, bool) {
	return 0, false
}
