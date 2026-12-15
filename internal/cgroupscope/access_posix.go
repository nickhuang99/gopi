//go:build !windows

package cgroupscope

import "syscall"

// access_posix.go — the POSIX half of Writable(), which is the ONE permission
// probe this package makes against the cgroup hierarchy.
//
// It exists so the syscall spelling is platform-split (access_windows.go names
// the absence). The call is byte-for-byte what Writable() used to make inline:
// access(2) with MAY_WRITE, which — unlike an O_WRONLY open — answers for a
// DIRECTORY, and a cgroup is a directory (see Writable's own comment for the
// measured defect that spelling produced).

// accessProbe reports whether this process may write to path, as the kernel
// decides it.
func accessProbe(path string) error {
	return syscall.Access(path, accessWrite)
}
