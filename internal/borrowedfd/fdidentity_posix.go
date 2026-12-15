//go:build !windows

package borrowedfd

import "syscall"

// fdidentity_posix.go — the POSIX half of release.go's "is this NUMBER still the
// one I claimed?" instrument. Both functions below are byte-for-byte the calls
// release.go used to spell inline; splitting them out is what lets the package
// compile on a target whose syscall package has neither stat(2) nor an
// int-addressed close (see fdidentity_windows.go, which names that absence).

// fdFacts returns the kernel's dev/ino reading for descriptor n — the pair that
// makes "a DIFFERENT object took this number" observable.
//
// Only dev/ino are returned, not the struct: the rest of syscall.Stat_t differs
// in shape across targets (Dev is uint64 on linux, int32 on darwin), and this
// primitive is the ONE place that width is decided, so no caller has to know.
func fdFacts(n int) (dev, ino uint64, err error) {
	var st syscall.Stat_t
	if err := syscall.Fstat(n, &st); err != nil {
		return 0, 0, err
	}
	return uint64(st.Dev), uint64(st.Ino), nil
}

// closeFD releases descriptor n through the POSIX close(2) binding.
//
// It stays a primitive rather than an os.File wrapper on purpose: Release() runs
// AFTER Check() proved the number is still the claimed one, and routing that
// through os.NewFile would hand the number to a finalizer that could close it a
// second time — the very recycle window this package exists to close.
func closeFD(n int) error { return syscall.Close(n) }
