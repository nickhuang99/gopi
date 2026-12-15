//go:build windows

package shot

import "syscall"

// pdeathsig_windows.go — the third quarter of the split pdeathsig_linux.go and
// pdeathsig_darwin.go describe: what SysProcAttr a filmed child is started with
// on a target that has NO process group at all.
//
// WHY THE FUNCTION STILL EXISTS instead of the call sites being tagged out: a
// caller tagged out at compile time cannot report anything, and the display and
// terminal paths are where the absence has to be SAID (Rule 15). Returning the
// zero struct is honest — it sets no attribute, and claims none — and the
// refusal a caller sees comes from the layer that actually needs the kernel
// facility (openPtyPair, or the X11 connect, both of which fail by name on this
// target).
//
// WHAT THIS COSTS, named rather than hidden: `Setpgid` does not exist on
// syscall.SysProcAttr here (checked with `go doc syscall.SysProcAttr`, not from
// memory), so a filmed child is NOT isolated into its own group and the group
// signal Rule 42's teardown depends on has no addressee. There is no Windows
// equivalent that keeps the same identity (a job object is a different id than
// the pid this run records), so none is invented — see sysport_windows.go for
// the full list of what a real port would need.
func filmChildSysProcAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{} }
