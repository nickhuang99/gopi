//go:build linux

package tools

import "syscall"

// sysport_child_lifecycle_linux.go — THE KERNEL HALF of "a child this run
// started must not outlive this run".
//
// THE DEFECT THIS CLOSES (row 01a2465d). childGroupSysProcAttr used to set
// Setpgid and nothing else, so the isolation was ORDINARY-TEARDOWN-only: a
// timeout, a cancel or a normal return reached the group, but the two paths
// where no Go code runs at all — SIGKILL, and the crash of the process itself —
// left the child standing. Measured on this host: a `bash -c 'while :; do …;
// done'` spawned by the tool's own shell arm was still spinning 35 days later,
// in a cwd the ground sweep had already DELETED, about 9% of one core, because
// nothing in the system ever asks a process whether its parent still exists.
//
// Pdeathsig is the kernel's answer and the only one that survives SIGKILL: the
// child is signalled when its parent dies, with no handler, no supervisor and no
// resident reaper (Rule 35 forbids inventing one for this gap). SIGKILL, not
// SIGTERM, because the measured specimen is a shell LOOP that traps nothing —
// and a child that traps signals must not be able to outlive the run that owns
// it either.
//
// WHY A FUNCTION AND NOT A FIELD AT THE CALL SITE: `Pdeathsig` is a Linux and
// FreeBSD only field of syscall.SysProcAttr (`go doc syscall.SysProcAttr` per
// GOOS; internal/shot/pdeathsig_*.go established the shape). A struct literal
// naming it does not compile on darwin at all — the platform difference has to
// live in a per-GOOS file, so each target states what it can and cannot bind.
//
// SCOPE, stated honestly: Pdeathsig binds the DIRECT child — the shell this tool
// starts. That is exactly the measured shape (`bash -c` runs the loop IN that
// process), and it is NOT a grandchild reaper: a `sleep 30` the shell forked is
// reparented to init when the shell dies. Killing a whole descendant tree on
// parent death would need a cgroup or a subreaper, which is a persistent
// mechanism this rule-family forbids buying for the case that has never been
// measured.
func childGroupSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}

// childGroupLifecycleBound reports whether the launch shape above carries a
// KERNEL-LEVEL parent-death binding, and names the degradation when it does not.
// It exists so the answer is a MEASUREMENT a caller or a test can read, rather
// than a comment a reader has to trust (Rule 15).
func childGroupLifecycleBound() (bool, string) { return true, "" }
