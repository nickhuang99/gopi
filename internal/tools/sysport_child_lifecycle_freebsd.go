//go:build freebsd

package tools

import "syscall"

// sysport_child_lifecycle_freebsd.go — the FreeBSD quarter of the split
// sysport_child_lifecycle_linux.go describes, and it keeps the FULL pair:
// FreeBSD is the only other target whose syscall.SysProcAttr carries a
// Pdeathsig field.
//
// MEASURED, not remembered (the field is not on Go's docs page for the type):
//
//	$ GOOS=freebsd GOARCH=amd64 go doc syscall.SysProcAttr
//	...
//	Pdeathsig  Signal // Signal that the process will get when its parent dies
//
// Nothing is degraded here: the child leads its own group (Setpgid, so this
// run's ordinary teardown still addresses a group it created — Rule 42) and the
// kernel stops it when this process dies (Pdeathsig), which is the property the
// row exists for.
//
// HONEST SCOPE: this tree was CROSS-COMPILED for freebsd, and no child was
// executed there — so what is measured is that the file is well-formed and the
// field exists on this GOOS, not the kernel's delivery timing. The RUNTIME arm
// lives in bash_child_lifecycle_test.go, which is built for linux and freebsd
// and executes the property wherever it runs.
func childGroupSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}

// childGroupLifecycleBound — see the linux half.
func childGroupLifecycleBound() (bool, string) { return true, "" }
