//go:build unix && !linux && !darwin && !freebsd

package shot

import "syscall"

// pdeathsig_unix_other.go — "the REST OF UNIX": every unix target that is not
// linux, darwin or freebsd, i.e. netbsd, openbsd, dragonfly, solaris, illumos
// and aix (the same shape `internal/lineedit/pty_other.go` established with
// `//go:build unix && !linux`, and for the same reason: a per-platform tag file
// leaves the platforms nobody wrote a file for without a declaration, and the
// break then lands in the CALLER).
//
// WHY A FUNCTION AND NOT A TAGGED-OUT CALL SITE: displayalloc.go and
// terminalterm.go are the two callers, and they are shared by every platform. A
// caller tagged out at compile time cannot report anything, and those two are
// exactly where the absence has to be SAID (Rule 15). So the symbol is declared
// everywhere and the PARTIAL degradation is answered here, once.
//
// WHAT THIS PLATFORM DOES — measured per GOOS, not remembered:
//
//	$ GOOS=netbsd GOARCH=amd64 go doc syscall.SysProcAttr    # Setpgid  bool
//	$ GOOS=openbsd GOARCH=amd64 go doc syscall.SysProcAttr   # Setpgid  bool
//	$ GOOS=dragonfly GOARCH=amd64 go doc syscall.SysProcAttr # Setpgid  bool
//	$ GOOS=solaris GOARCH=amd64 go doc syscall.SysProcAttr   # Setpgid  bool
//	$ GOOS=illumos GOARCH=amd64 go doc syscall.SysProcAttr   # Setpgid  bool
//	$ GOOS=aix GOARCH=ppc64 go doc syscall.SysProcAttr       # Setpgid  bool
//
//	... and NOT ONE of them prints a `Pdeathsig` field. FreeBSD is the only
//	other BSD that has it (pdeathsig_freebsd.go).
//
// So the REAL half is kept: Setpgid is set, the child leads its own process
// group, and the teardown's `syscall.Kill(-pid, SIGTERM)` addresses a group this
// run created rather than a recycled number (Rule 42 — the group id is the one
// legitimate source of an address, and here it exists).
//
// WHAT IT CANNOT DO, and why that is acceptable rather than a silent gap:
//
//	These kernels offer no "signal this child when its parent dies" request at
//	all — the Go runtime exposes none, and none of these platforms has the
//	prctl/PDFORK-family hook Linux and FreeBSD do. Inventing one (a supervisor
//	process, a watchdog, a pidfile sweep) would be a persistent dependency
//	bought to cover a lifecycle defect (Rule 35), so none is invented.
//
// WHAT IT COSTS, named: a filmed display server or terminal emulator whose gopi
// parent is SIGKILLed is NOT reaped by the kernel here. It keeps running until it
// exits on its own or the operator kills it — a real leak, not cosmetic. Two
// things bound it and neither is a substitute: the child is in its own group, so
// every ORDINARY teardown (Close, the group signal) still reaches it exactly as
// on linux; and the shot's own run reports the platform it filmed on, so an
// orphan seen later can be traced to a host where this sentence applies. The gap
// is the SIGKILL path only.
func filmChildSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
}
