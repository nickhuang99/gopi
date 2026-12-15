//go:build !windows

package procstat

import "syscall"

// probeProcess is the kernel's existence check: kill(pid, 0) performs the
// permission and existence tests without delivering a signal. The error is the
// MEASUREMENT — verdictForKillErr reads it, which is why this returns the error
// rather than a bool.
func probeProcess(pid int) error { return syscall.Kill(pid, 0) }

// The two errno values the verdict table is built on. They are named here, next
// to the syscall that produces them, so the package's one OS-specific file pair
// is also the one place a platform can answer "I have no such errno".
var (
	errPermission = syscall.EPERM
	errNoProcess  = syscall.ESRCH
)
