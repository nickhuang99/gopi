//go:build windows

package procstat

import "errors"

// probeProcess on Windows: REFUSED BY NAME, not faked.
//
// The POSIX signal-0 trick has no Windows equivalent that answers the same
// question. OpenProcess answers about a HANDLE and its error codes are a
// different vocabulary (ERROR_INVALID_PARAMETER for a bad pid,
// ERROR_ACCESS_DENIED for a protected one), so mapping them onto ESRCH/EPERM
// would manufacture a verdict this platform never measured.
//
// Returning a refused error routes every probe through verdictForKillErr's
// default branch, i.e. VerdictUnknown — which is the truth here: this build
// cannot answer, and "unknown" is the verdict that forbids acting on the
// assumption that the process is gone. That is the safe side (callers must not
// reclaim a ground on an unproven death), and the package's /proc reader is
// confined to the unix build for the same reason.
func probeProcess(pid int) error {
	_ = pid
	return errors.New("procstat: no process-existence probe on this platform " +
		"(the POSIX kill(pid,0) trick has no equivalent here; the verdict is unknown by design)")
}

// No errno pair exists on this platform, so the verdict table below can never
// match. They are distinct sentinels that nothing produces: a probe error can
// never be mistaken for "gone" or "alive" by identity.
var (
	errPermission = errors.New("procstat: EPERM does not exist on this platform")
	errNoProcess  = errors.New("procstat: ESRCH does not exist on this platform")
)
