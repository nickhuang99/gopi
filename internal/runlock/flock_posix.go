//go:build !windows

package runlock

import (
	"errors"
	"syscall"
)

// flock_posix.go — the POSIX half of the ONE thing this package relies on to
// decide "is this run directory already held?": flock(2). Split by GOOS so a
// target whose syscall package has no flock binding gets a file of its own
// (flock_windows.go, a named refusal) instead of a tagged-out hole that would
// make Lock() unreachable at compile time.

// lockTry takes a non-blocking EXCLUSIVE flock on n. wouldBlock=true means the
// kernel refused because another process holds it — THE verdict, distinguished
// from a genuine I/O error so the caller can tell "held" from "the filesystem
// does not support locking".
func lockTry(n int) (err error, wouldBlock bool) {
	err = syscall.Flock(n, syscall.LOCK_EX|syscall.LOCK_NB)
	return err, errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN)
}

// clearCloseOnExec clears FD_CLOEXEC on n so the next exec inherits a copy of
// the descriptor (the run-scope lock handed to the executor child; see
// passfd.go).
func clearCloseOnExec(n int) error {
	_, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(n), uintptr(syscall.F_SETFD), 0)
	if errno != 0 {
		return errno
	}
	return nil
}

// setCloseOnExec restores FD_CLOEXEC on n (the inverse of clearCloseOnExec).
func setCloseOnExec(n int) error {
	_, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(n), uintptr(syscall.F_SETFD), uintptr(syscall.FD_CLOEXEC))
	if errno != 0 {
		return errno
	}
	return nil
}
