//go:build freebsd

package shot

import "syscall"

// filmChildSysProcAttr is the FreeBSD quarter of the split pdeathsig_linux.go
// describes — and it is the ONE BSD that keeps the full pair, because FreeBSD is
// the only other target whose syscall.SysProcAttr carries a Pdeathsig field.
//
// MEASURED, not remembered (the field is not in Go's docs page for the type):
//
//	$ GOOS=freebsd GOARCH=amd64 go doc syscall.SysProcAttr
//	...
//	Pdeathsig  Signal // Signal that the process will get when its parent dies (Linux and FreeBSD only)
//
// So this file degrades NOTHING: Setpgid is set for the same reason as the linux
// half (the child leads its own group, so the teardown's `kill(-pid)` addresses a
// group this run created — Rule 42), and Pdeathsig is set because the request
// exists and does what this package relies on: the kernel stops the filmed child
// when the gopi process that started it dies, with no handler and no supervisor.
//
// HONEST SCOPE: this run CROSS-COMPILED for freebsd; it did not execute a filmed
// child on FreeBSD, so what is measured here is that the file is well-formed and
// the field exists on this GOOS — not the kernel's delivery timing.
func filmChildSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
}
