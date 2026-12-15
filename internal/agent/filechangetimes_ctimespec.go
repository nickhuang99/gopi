//go:build darwin || ios || freebsd || netbsd

package agent

import (
	"syscall"
	"time"
)

// filechangetimes_ctimespec.go — the change/modification-time reading for every
// target whose `syscall.Stat_t` spells those fields with a `*spec` suffix.
//
// THE SPLIT IS BY FIELD NAME, MEASURED (go1.24.0, `GOOS=<t> GOARCH=<a> go doc
// syscall.Stat_t`), never from memory:
//
//	Ctim/Ctim       linux android openbsd dragonfly solaris illumos aix
//	Ctimespec/…spec darwin ios freebsd netbsd
//
// This file is the second family; filechangetimes_linux.go is the first, and
// its doc carries the reason a bare `st.Ctim` produced "undefined: st.Ctim" on
// darwin. What USED to carry that fact was `filechangetimes_darwin.go`, tagged
// `darwin` alone — so every other Ctimespec target lost the declaration and the
// break landed in the shared caller (measured on freebsd/amd64, where
// internal/agent failed `sysport_posix.go:47:17: undefined: fileChangeTimes`).
// A platform that cannot provide the reading must answer with a NAMED REFUSAL
// inside the same function, never by not declaring it (Rule 15) — the shape
// pdeathsig_platforms_test.go already pins for this tree.
//
// WHY THE int64() CONVERSIONS ARE NOW LOAD-BEARING HERE, which the darwin-only
// file explicitly did not need: `syscall.Timespec` is width-dependent and the
// width follows the GOARCH, not the host. MEASURED on the two new targets:
//
//	freebsd/amd64   Sec int64  Nsec int64
//	freebsd/386     Sec int32  Nsec int32   ← both fields narrow
//	netbsd/386      Sec int64  Nsec int32   ← only Nsec narrows
//
// so `st.Ctimespec.Sec*int64(time.Second) + st.Ctimespec.Nsec` compiles on
// amd64, on darwin and on ios (all int64) and fails on freebsd/386 with
// `mismatched types int32 and int64` — the one defect a native build can never
// show. Both fields are converted, because the multiplication alone still leaves
// the addend as int32. On every 64-bit target the conversion is a no-op, and
// that is the trade this file makes deliberately: a conversion that is redundant
// on amd64 costs nothing, while an omission on 386 is a compile break at a
// platform nobody runs the suite on.

// fileChangeTimes returns a file's (ctime, mtime) in nanoseconds.
//
// WHY NANOSECONDS RATHER THAN time.Time: the caller compares two readings for
// change, so it needs one comparable integer; a duration since the epoch is
// that, and it keeps the syscall surface (one stat, no allocation) visible.
func fileChangeTimes(st *syscall.Stat_t) (ctime, mtime int64) {
	return int64(st.Ctimespec.Sec)*int64(time.Second) + int64(st.Ctimespec.Nsec),
		int64(st.Mtimespec.Sec)*int64(time.Second) + int64(st.Mtimespec.Nsec)
}
