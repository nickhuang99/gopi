//go:build !windows && !linux && !freebsd

package tools

import "syscall"

// sysport_child_lifecycle_other.go — "the REST OF UNIX": every unix target that
// is not linux, darwin or freebsd (netbsd, openbsd, dragonfly, solaris, illumos,
// aix). The same shape internal/shot/pdeathsig_unix_other.go established: a
// per-platform file set leaves the platforms nobody wrote a file for without a
// DECLARATION, and the break then lands in the caller.
//
// WHAT THIS PLATFORM CAN DO — measured per GOOS, not remembered:
//
//	$ GOOS=darwin    GOARCH=arm64 go doc syscall.SysProcAttr   # Setpgid bool
//	$ GOOS=netbsd    GOARCH=amd64 go doc syscall.SysProcAttr   # Setpgid bool
//	$ GOOS=openbsd   GOARCH=amd64 go doc syscall.SysProcAttr   # Setpgid bool
//	$ GOOS=dragonfly GOARCH=amd64 go doc syscall.SysProcAttr   # Setpgid bool
//	$ GOOS=solaris   GOARCH=amd64 go doc syscall.SysProcAttr   # Setpgid bool
//	$ GOOS=illumos   GOARCH=amd64 go doc syscall.SysProcAttr   # Setpgid bool
//	$ GOOS=aix       GOARCH=ppc64 go doc syscall.SysProcAttr   # Setpgid bool
//
//	... and NOT ONE of them prints a `Pdeathsig` field. FreeBSD is the only other
//	target that has one (sysport_child_lifecycle_freebsd.go).
//
// So the REAL half is kept: Setpgid, which is what every ORDINARY teardown (a
// timeout, a cancel, a normal return) addresses, and it is a group this run
// created (Rule 42).
//
// WHAT IT CANNOT DO, named rather than hidden (Rule 15): these kernels expose no
// "signal this child when its parent dies" request, so a bash-tool child whose
// gopi parent is SIGKILLed is NOT reaped by the kernel here. It keeps running
// until it exits on its own or an operator kills it — a real leak, not a cosmetic
// gap, and exactly the leak the linux half closes. Inventing a substitute (a
// supervisor, a watchdog, a pidfile sweep) would be the persistent dependency
// Rule 35 forbids for precisely this kind of gap, so none is invented; what is
// provided instead is childGroupLifecycleBound below, so the degradation is a
// value a caller READS rather than a comment a reader must find.
func childGroupSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
}

// childGroupLifecycleBound reports the degradation above as DATA.
func childGroupLifecycleBound() (bool, string) {
	return false, "this target's syscall.SysProcAttr has no Pdeathsig field, so a bash-tool child outlives a SIGKILLed or crashed gopi (ordinary teardown still reaches it: the child leads its own process group)"
}
