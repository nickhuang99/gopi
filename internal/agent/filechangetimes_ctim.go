//go:build linux || openbsd || dragonfly || solaris || illumos || aix

package agent

import (
	"syscall"
	"time"
)

// filechangetimes_ctim.go — the change/modification-time reading for every target
// whose `syscall.Stat_t` spells those fields WITHOUT a `*spec` suffix.
//
// THE SPLIT IS BY FIELD NAME, MEASURED (go1.24.0, `GOOS=<t> GOARCH=<a> go doc
// syscall.Stat_t`), never from memory:
//
//	Ctim/Mtim        linux android openbsd dragonfly solaris illumos aix
//	Ctimespec/…spec  darwin ios freebsd netbsd
//
// filechangetimes_ctimespec.go is the other family. The two files are the same
// body over different field names, which is the ONE thing a build tag can
// express here.
//
// THIS FILE USED TO BE `filechangetimes_linux.go`, tagged `linux` alone. The tag
// named the platform the author measured, not the capability, so every other
// Ctim target lost the declaration and the break landed in the shared caller —
// the same defect shape, and the same fix, as filechangetimes_ctimespec.go:
// a platform that cannot provide a reading answers with a NAMED REFUSAL inside
// the function, never by not declaring it (Rule 15).
//
// WHY THE int64() CONVERSIONS ON BOTH FIELDS: syscall.Timespec is WIDTH-
// DEPENDENT, and the width follows the GOARCH rather than this host (measured
// with `GOOS=linux GOARCH=$a go doc syscall.Timespec`, not from memory):
//
//	linux/amd64, linux/arm64  Sec int64  Nsec int64
//	linux/386,   linux/arm    Sec int32  Nsec int32
//	openbsd/386               Sec int64  Nsec int32   ← only Nsec narrows
//	netbsd/386                Sec int64  Nsec int32   ← (same pattern, other file)
//
// Writing st.Ctim.Sec straight into an int64 expression therefore compiles on
// amd64 and fails on 386/arm -- "cannot use st.Ctim.Sec (variable of type int32)
// as int64 value" -- which is the one defect a native build can never show. Both
// halves are converted: the multiplication alone still leaves Nsec as int32
// against an int64 sum. On the 64-bit targets the conversion is a no-op and
// costs nothing; on the 32-bit ones it is the widening. The property is pinned by
// filechangetimes_arch_gate_test.go, which compiles THIS file for 386 and arm.
//
// WHY NANOSECONDS RATHER THAN time.Time: the caller compares two readings for
// change, so it needs one comparable integer; a duration since the epoch is
// that, and it keeps the syscall surface (one stat, no allocation) visible.
func fileChangeTimes(st *syscall.Stat_t) (ctime, mtime int64) {
	return int64(st.Ctim.Sec)*int64(time.Second) + int64(st.Ctim.Nsec),
		int64(st.Mtim.Sec)*int64(time.Second) + int64(st.Mtim.Nsec)
}
