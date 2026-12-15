//go:build windows

package procstat

import (
	"fmt"
	"runtime"
)

// THIS FILE IS THE WINDOWS HALF OF THE PROBE SPLIT, and it is a NAMED
// DEGRADATION rather than a deletion — the shape internal/sigsource/install_other.go
// established for this repository:
//
//	    a target that CANNOT answer says so, by name, and never returns a value a
//	    caller could mistake for a reading.
//
// WHAT WINDOWS WOULD NEED, and why the probe is absent rather than approximated:
// the unix probe is kill(pid, 0) — a POSIX existence/permission check that sends
// nothing. Windows has no kill(2); the syscall package there exposes
// TerminateProcess (a WRITE: it kills the process, which is not a probe) and
// OpenProcess (which would grant a handle and needs PROCESS_QUERY_LIMITED_INFORMATION
// plus a CloseHandle, i.e. a probe whose own failure modes include "access denied
// for a process that exists"). Neither can be assembled into the three-valued
// answer this package contracts on without a real Windows run to pin the errno
// mapping, and THIS HOST HAS NO WINDOWS: claiming a mapping here would be a guess
// dressed as a measurement (Rule 41's third requirement: inference must not serve
// as a criterion).
//
// THE DEGRADATION IS THE SAFE DIRECTION, and that is what makes it acceptable:
// VerdictUnknown is the value the package's own contract forbids from being read
// as a crash ("Unknown is never upgraded to crash: the caller must stay silent
// instead", procstat.go). So on Windows every liveness question answers "I cannot
// tell", a session is never classified as crashed from an absent answer, and the
// caller degrades to "still running / undetermined" — the conservative reading —
// instead of over-claiming a death it did not measure.
//
// THE COST, stated so it is not discovered later: on Windows a genuinely
// crashed session's row is NOT reaped by the crash classification (it stays
// undetermined), because nothing here can distinguish "the writer died" from "I
// am not allowed to look". Linux and darwin behaviour is untouched: this file is
// compiled only for GOOS=windows.

// alive always answers "cannot tell" on this target. See the file comment for
// what a real Windows probe would have to answer and why it is not fabricated
// here.
func alive(pid int) Verdict {
	return VerdictUnknown
}

// UnsupportedReason names the degradation for a caller that reports it (the
// same door sigsource.UnsupportedReason() provides): a report can say WHY a
// verdict is unknown on this host instead of printing a bare "unknown".
func UnsupportedReason() string {
	return fmt.Sprintf("procstat: no process-existence probe for %s/%s — kill(pid, 0) is a POSIX syscall "+
		"and this platform exposes no equivalent that answers existence without a permission handle; "+
		"every liveness question answers %q here, so no session is classified as crashed from it",
		runtime.GOOS, runtime.GOARCH, VerdictUnknown)
}
