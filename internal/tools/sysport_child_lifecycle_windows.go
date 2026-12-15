//go:build windows

package tools

// sysport_child_lifecycle_windows.go — the WINDOWS quarter of the split
// sysport_child_lifecycle_linux.go describes. childGroupSysProcAttr itself lives
// in sysport_windows.go, where the whole POSIX surface is a NAMED REFUSAL; this
// file adds the one thing that file cannot answer, because it is a fact about a
// capability rather than a missing syscall.
//
// WHAT WINDOWS WOULD NEED, so a future port starts from facts: the nearest
// relative of Pdeathsig is a JOB OBJECT with JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
// which is a different identity from the pid this package records — assigning the
// child to it is a handle this run must open, and this host has no Windows to pin
// a binding against (Rule 41: inference must not serve as a criterion). None is
// substituted.
//
// THE DEGRADATION, named: a bash-tool child is not bound to this process's death
// on Windows, and there is no process group to fall back on either (that target's
// sysport_windows.go refuses every group primitive by name) — so a killed gopi
// leaves the child running until it exits. It is a leak, not a corruption, and
// the tool's own timeout/cancel paths still return; only the SIGKILL path is
// uncovered here.
func childGroupLifecycleBound() (bool, string) {
	return false, "windows has no Pdeathsig and no process groups; the nearest equivalent is a job object with JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE, which this tree does not bind (no Windows host to verify it against)"
}
