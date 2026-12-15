//go:build !linux && !freebsd

package tools

import "syscall"

// pdeathsig_of_unbound.go — the other half of pdeathsig_of_bound.go: on every
// target whose syscall.SysProcAttr has no Pdeathsig field the reader answers the
// ZERO signal, which is "no parent-death binding" — not "an unmeasured value"
// (Rule 15a: here the zero IS the semantic value, and childGroupLifecycleBound is
// what a reader consults to learn that this target cannot bind one at all).
func pdeathsigOf(shape *syscall.SysProcAttr) syscall.Signal { return 0 }
