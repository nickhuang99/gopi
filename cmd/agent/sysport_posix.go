//go:build !windows

package main

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// sysport_posix.go — THE POSIX HALF of every kernel primitive this command reads
// for its own process lifecycle: the launch shape of a child that leads its own
// group or session, the pid and group signals, the caller's own group id, the
// single-instance flock, the device:inode identity of an open file, and the
// terminal geometry.
//
// sysport_windows.go is the other half and it is a NAMED REFUSAL — the shape
// internal/sigsource/install_other.go, internal/runlock and internal/shot
// already established. NO caller is tagged out of the build: a caller that
// vanishes at compile time is a caller nobody can report on (Rule 15).
//
// WHY THE SPLIT EXISTS: `GOOS=windows GOARCH=amd64 go build ./...` could not
// compile cmd/agent — 35 undefined names across 9 files, every one of them a
// POSIX system call read straight out of `syscall` at a call site.
//
// BEHAVIOUR ON LINUX AND DARWIN IS UNCHANGED: each body is the code that used to
// be at the call site, moved, with the call site now naming it.

// childGroupSysProcAttr starts a child that LEADS its own process group, so a
// timeout can signal exactly that group instead of a bare pid number (Rule 42:
// the negative address is legal because this run created the group).
func childGroupSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
}

// daemonSetsidSysProcAttr starts the daemon as a SESSION leader. It is NOT the
// cgroup escape (the daemon still sits in its login session's scope) — it is what
// keeps the launcher's own teardown from reaching it.
func daemonSetsidSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}

// processGroupID reads the live process group of pid: the measurement that makes
// a group signal legal.
func processGroupID(pid int) (int, error) { return syscall.Getpgid(pid) }

// callerProcessGroupID reads THIS process's group — the one a group signal must
// never reach by accident.
func callerProcessGroupID() int { return syscall.Getpgrp() }

// probePID is kill(pid, 0): existence and permission, no delivery.
func probePID(pid int) error { return syscall.Kill(pid, 0) }

// killPID delivers sig to exactly one pid.
func killPID(pid int, sig syscall.Signal) error { return syscall.Kill(pid, sig) }

// killTarget delivers sig to addr, which the caller has already decided is either
// a bare pid or a NEGATIVE group address it created.
func killTarget(addr int, sig syscall.Signal) error { return syscall.Kill(addr, sig) }

// killGroupBool delivers sig to the group pgid and reports whether anything was
// addressed (false on ESRCH — the group is already gone, the state the caller
// wants).
func killGroupBool(pgid int, sig syscall.Signal) bool { return syscall.Kill(-pgid, sig) == nil }

// forceStopSignal is the operator's --force escalation: SIGUSR1, the "interrupt
// what you are doing" spelling this tree has used since the drain epic.
func forceStopSignal() syscall.Signal { return syscall.SIGUSR1 }

// workerStopSignalList is the set a worker installs a handler for: the three
// terminal-teardown signals an operator's shell sends, plus SIGUSR1 (the DRAIN
// signal this epic added).
func workerStopSignalList() []os.Signal {
	return []os.Signal{syscall.SIGHUP, syscall.SIGTERM, syscall.SIGINT, syscall.SIGUSR1}
}

// lockFileTry takes a non-blocking EXCLUSIVE flock on the open file.
func lockFileTry(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

// lockFileTryFD takes the same lock on a raw descriptor (the daemon's inherited
// lock fd).
func lockFileTryFD(fd uintptr) error { return syscall.Flock(int(fd), syscall.LOCK_EX|syscall.LOCK_NB) }

// closeOnExecFD fences an inherited descriptor out of the next exec.
func closeOnExecFD(fd uintptr) { syscall.CloseOnExec(int(fd)) }

// sameFileIdentity reports whether two stat results name the SAME file (device +
// inode). comparable=false means this platform's Sys() value carries no identity,
// and the caller must not invent a refusal from an absence of evidence.
func sameFileIdentity(a, b os.FileInfo) (same bool, comparable bool) {
	as, ok := a.Sys().(*syscall.Stat_t)
	if !ok {
		return false, false
	}
	bs, ok := b.Sys().(*syscall.Stat_t)
	if !ok {
		return false, false
	}
	return as.Dev == bs.Dev && as.Ino == bs.Ino, true
}

// lockDeviceField spells a file as the kernel's flock table spells it,
// "<maj>:<min>:<ino>". comparable=false means the file carries no device/inode
// pair here.
func lockDeviceField(fi os.FileInfo) (string, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return "", false
	}
	return serveLockDeviceField(st), true
}

// fileInodeOf reads a stat result's inode.
func fileInodeOf(fi os.FileInfo) (uint64, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Ino, true
}

// terminalWinsize reads the terminal's column/row geometry from fd.
func terminalWinsize(fd uintptr) (cols, rows int, err error) {
	ws, werr := unix.IoctlGetWinsize(int(fd), unix.TIOCGWINSZ)
	if werr != nil {
		return 0, 0, werr
	}
	return int(ws.Col), int(ws.Row), nil
}

// serveLockDeviceField spells a descriptor's file as the kernel's lock table
// spells it: "<maj>:<min>:<ino>". The major/minor pair is decoded from the
// st_dev the stat call returned (Linux kdev_t encoding) — the same numbers the
// table prints, so the comparison is a string equality on the kernel's own
// spelling rather than a re-derived one.
func serveLockDeviceField(st *syscall.Stat_t) string {
	dev := st.Dev
	major := (dev & serveLockDevMajorMask) >> serveLockDevMajorShift
	minor := (dev & serveLockDevMinorMask) | ((dev >> serveLockDevMinorShiftHi) & serveLockDevMinorMaskHi)
	return fmt.Sprintf(serveLockDeviceFieldFormat, major, minor, st.Ino)
}
