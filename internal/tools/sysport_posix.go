//go:build !windows

package tools

import (
	"os"
	"syscall"
)

// sysport_posix.go — THE POSIX HALF of every kernel primitive this package reads
// for its child-process lifecycle: the group/session launch shape, the group and
// pid signals, the caller's own group id, the pipe inode that names an escaped
// descendant's channel, the flock that serialises the session inbox, and the
// exit-status read that tells "killed" from "exited".
//
// sysport_windows.go is the other half and it is a NAMED REFUSAL (the shape
// internal/sigsource/install_other.go, internal/runlock/flock_windows.go and
// internal/shot/sysport_windows.go already established).
//
// WHY THE SPLIT EXISTS: `GOOS=windows GOARCH=amd64 go build ./...` could not
// compile this package — 35 undefined names, all of them a POSIX system call read
// straight out of `syscall` at a call site (Setpgid, Setsid, Getpgid, Getpgrp,
// Kill, Flock, Fstat/Stat_t). One primitive per fact, one file per platform
// shape, and NO caller tagged out of the build: a caller that vanishes at compile
// time is a caller nobody can report on (Rule 15).
//
// BEHAVIOUR ON LINUX AND DARWIN IS UNCHANGED: each body below is the code that
// used to be at the call site, moved, with the call site now naming it.

// childSessionSysProcAttr is the launch shape of a child that becomes a SESSION
// leader (a job, or a resumed runner): it must be immune to the bash tool's
// group-kill on timeout, and its own group is what a later kill addresses.
//
// THE CONTRAST WITH childGroupSysProcAttr IS THE POINT OF THIS PAIR (row
// 01a2465d). That one is a child BOUND TO THIS PROCESS'S LIFE — it leads its own
// group so an ordinary teardown can address it, and (on the targets that have
// the field) it carries Pdeathsig so the kernel stops it when this process dies.
// This one is the legitimate OUTLIVE-THE-CALL channel: a job exists precisely to
// survive the bash call that started it, so it leads its own SESSION and carries
// no parent-death binding. The two must never be swapped, and the per-GOOS
// children of this file state the difference explicitly.
func childSessionSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}

// processGroupID reads the live process group of pid. It is the measurement that
// makes `killGroup` legal (Rule 42): the negative address is only sent after this
// answered that the child leads a group of its own.
func processGroupID(pid int) (int, error) { return syscall.Getpgid(pid) }

// callerProcessGroupID reads THIS process's own group, which is the thing a
// group signal must never reach by accident.
func callerProcessGroupID() int { return syscall.Getpgrp() }

// killPID sends sig to exactly one pid.
func killPID(pid int, sig syscall.Signal) error { return syscall.Kill(pid, sig) }

// killGroup sends sig to the process group pgid. Rule 42: legal only for a group
// the caller created and just re-measured as still its child's.
func killGroup(pgid int, sig syscall.Signal) error { return syscall.Kill(-pgid, sig) }

// probeProcess is kill(pid, 0): existence without delivery. Callers treat any
// error as "not provably alive", which is the direction that never calls a live
// process dead on a reading it did not take.
func probeProcess(pid int) error { return syscall.Kill(pid, 0) }

// fdInode reads the kernel's inode number for an open descriptor. 0 means "could
// not be read", which the caller treats as "no channel" — never as "no holders"
// (Rule 15a: an unmeasured value never reads as a value).
func fdInode(f interface{ Fd() uintptr }) uint64 {
	if f == nil {
		return 0
	}
	var st syscall.Stat_t
	if err := syscall.Fstat(int(f.Fd()), &st); err != nil {
		return 0
	}
	return st.Ino
}

// fileInodeOf reads a stat result's inode: the join key between the run-lock
// file and /proc/locks.
func fileInodeOf(st os.FileInfo) uint64 {
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		return uint64(sys.Ino)
	}
	return 0
}

// lockFileExclusive takes the BLOCKING exclusive flock the session inbox is
// serialised through.
func lockFileExclusive(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
}

// unlockFile releases that flock (the close afterwards releases it regardless;
// this is the tidy path).
func unlockFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}

// exitWasSignalled reports whether a child's exit error says it was KILLED rather
// than exiting with a code — the reading that distinguishes a JobKill from an
// ordinary failure.
func exitWasSignalled(err error) bool {
	exitErr, ok := err.(interface{ Sys() any })
	if !ok {
		return false
	}
	st, ok := exitErr.Sys().(syscall.WaitStatus)
	return ok && st.Signaled()
}
