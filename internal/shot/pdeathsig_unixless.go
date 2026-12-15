//go:build !unix && !windows

package shot

import "syscall"

// pdeathsig_unixless.go — the LAST quarter of the split pdeathsig_linux.go
// describes, for the targets that are neither unix nor windows: js/wasm,
// wasip1/wasm and plan9 (the rest of `go tool dist list` after linux, darwin,
// freebsd, the other unices, aix and windows are accounted for).
//
// WHY THE SAME NAME IS DECLARED HERE ANYWAY. `//go:build unix && !linux &&
// !darwin && !freebsd` (pdeathsig_unix_other.go) does not cover these, and a
// symbol that simply does not exist on a GOOS breaks in the CALLER — that is the
// defect this whole slice repairs, so it is not repaired by moving it to another
// GOOS. The declaration is the contract; the absence is reported by the layer
// that actually needs the kernel facility (openPtyPair, the X11 connect, /proc).
//
// MEASURED per GOOS, not remembered:
//
//	$ GOOS=js     GOARCH=wasm go doc syscall.SysProcAttr   # type SysProcAttr struct { }
//	$ GOOS=wasip1 GOARCH=wasm go doc syscall.SysProcAttr   # type SysProcAttr struct { }
//	$ GOOS=plan9  GOARCH=amd64 go doc syscall.SysProcAttr  # type SysProcAttr struct { Rfork int }
//
// So there is NOTHING to set: these targets have no process-group field (js,
// wasip1) or only a plan9 rfork flag word that means something else entirely. The
// zero struct is the honest answer — it sets no attribute and claims none — the
// same decision pdeathsig_windows.go records for the third case.
//
// WHAT THIS COSTS, named: no process-group isolation and no parent-death signal.
// On these targets that is not the interesting gap — the package cannot run at
// all, because its own dependencies do not build here (measured, both before and
// after this change):
//
//	$ GOOS=js GOARCH=wasm go build -gcflags=-e ./internal/shot/
//	internal/scratch/platform_posix.go:19:44: undefined: syscall.RLIMIT_AS
//	internal/scratch/platform_posix.go:37:22: undefined: syscall.Rlimit
//	$ GOOS=plan9 GOARCH=amd64 go build -gcflags=-e ./internal/shot/
//	internal/procstat/procstat_probe_unix.go:11:51: undefined: syscall.Kill
//	internal/scratch/platform_posix.go:19:44: undefined: syscall.RLIMIT_AS
//
// — i.e. these GOOSes are outside this repository's platform claim (they are
// absent from `internal/lineedit`'s port gate table for the same measured
// reason). This file exists so the SYMBOL never vanishes, not because a filmed
// capture is expected to work there.
func filmChildSysProcAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{} }
