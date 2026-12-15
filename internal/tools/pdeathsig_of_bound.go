//go:build linux || freebsd

package tools

import "syscall"

// pdeathsigOf reads the parent-death signal out of a launch shape on the two
// targets whose syscall.SysProcAttr carries the field. It is the per-GOOS reader
// that lets the TEST above be shared: the assertion ("the shape must agree with
// what this target says it can do") is one predicate, and only the field access
// is platform-shaped (Rule 14 — the difference lives in one named place, never in
// a tagged-out caller).
func pdeathsigOf(shape *syscall.SysProcAttr) syscall.Signal { return shape.Pdeathsig }
