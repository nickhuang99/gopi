//go:build !windows

package shot

import (
	"errors"
	"os"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

// sysport_posix.go — THE POSIX HALF of every kernel primitive this package
// reads, named once here instead of appearing as a bare `syscall.X` at each call
// site. sysport_windows.go is the other half, and it is a NAMED REFUSAL (the
// shape internal/sigsource/install_other.go and internal/runlock/flock_windows.go
// already established).
//
// WHY THE SPLIT EXISTS: `GOOS=windows GOARCH=amd64 go build ./...` could not
// compile this package. Every failure was a POSIX-only name read straight out of
// `syscall` at a call site — kill(2), wait4(2), getpgid(2), RLIMIT_AS,
// SysProcAttr{Setsid,Setctty}, syscall.Stat_t, TIOCSWINSZ — so the fix is one
// primitive per fact, with one file per platform shape, never a
// `//go:build !windows` around the CALLER (a caller that vanishes at compile
// time is a caller nobody can report on, Rule 15).
//
// NONE OF THESE IS TAGGED OUT: every function below has a Windows counterpart
// returning the absence by name, so the package still builds there and still
// says what it cannot do.
//
// WHAT THIS PACKAGE IS ON WINDOWS, stated once so the split is not read as
// "Windows support": this is an X11 + pty capture package. There is no X server,
// no /dev/ptmx and no /proc to read on that target, so the capture surfaces
// refuse by name and the PURE parts (grid rendering, spec parsing, the X11
// protocol encoder's own tests) are what remain testable. That is the honest
// boundary; the alternative — a stub returning a fabricated value — would let a
// caller read "no window found" as a measurement.

// killPID sends sig to exactly one pid. The caller is responsible for having
// established that the pid is still the incarnation it means (displayKillIncarnation
// and FilmTerminal.groupStillOurs both do); this primitive only delivers.
func killPID(pid int, sig syscall.Signal) error { return syscall.Kill(pid, sig) }

// killGroup sends sig to the process GROUP whose id is pgid. Rule 42: a
// negative address is legal only for a group the caller created and still holds,
// which is why the two call sites measure the incarnation and the leadership
// before they get here.
func killGroup(pgid int, sig syscall.Signal) error { return syscall.Kill(-pgid, sig) }

// processGroupID reads the live process group of pid. It is the SECOND reading
// groupStillOurs takes at the moment of the signal: Setpgid at the spawn makes
// pgid == pid, and if that no longer holds the negative address would reach a
// group this run never created.
func processGroupID(pid int) (int, error) { return syscall.Getpgid(pid) }

// waitExited is the non-blocking reap (wait4 with WNOHANG). exited=false with a
// nil error means "still running"; a non-nil error means the exit cannot be
// reported (EINTR, or a status already reaped elsewhere — the caller decides
// which of those it can describe).
//
// WHY A REAL REAP AND NOT A SIGNAL PROBE: a probe answers nil for a ZOMBIE, so a
// terminal that died a second after it started would keep the caller waiting out
// the whole bound and then be described as "did not map a window" — a timeout
// story for a process that had already given its status. MEASURED 2026-10-03.
func waitExited(pid int) (exited bool, status string, err error) {
	var ws syscall.WaitStatus
	rpid, werr := syscall.Wait4(pid, &ws, syscall.WNOHANG, nil)
	if werr != nil {
		return false, "", werr
	}
	if rpid == 0 {
		return false, "", nil
	}
	switch {
	case ws.Signaled():
		return true, "was killed by " + ws.Signal().String(), nil
	case ws.Exited():
		return true, "exited with status " + strconv.Itoa(ws.ExitStatus()), nil
	default:
		return true, "stopped", nil
	}
}

// reapPID blocks until pid is reaped, so a run leaves no zombie. ECHILD is not
// an error: it means the status was already collected.
func reapPID(pid int) error {
	if _, err := syscall.Wait4(pid, nil, 0, nil); err != nil && err != syscall.ECHILD {
		return err
	}
	return nil
}

// probeAlive reports whether a process this run started is still there, via
// signal 0 (the null signal: permission and existence, no delivery).
func probeAlive(p *os.Process) error {
	if p == nil {
		return os.ErrProcessDone
	}
	return p.Signal(syscall.Signal(0))
}

// fileInode extracts the inode from the platform-specific Stat_t that
// os.FileInfo.Sys returns. ok=false means this platform's Sys() value carries no
// inode, and the caller reports that rather than comparing against a zero.
func fileInode(sys any) (uint64, bool) {
	st, ok := sys.(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Ino, true
}

// addressSpaceSoftLimit is DELIBERATELY NOT DECLARED IN THIS FILE, and the
// reason is the defect this file's `!windows` tag used to hide.
//
// `!windows` names a platform FAMILY; `RLIMIT_AS` names a CAPABILITY, and the
// two do not agree inside that family. MEASURED on go1.24.0 (`go build` of this
// package, GOARCH=amd64, before the split):
//
//	freebsd     RED   cannot use lim.Cur (variable of type int64) as uint64 value
//	dragonfly   RED   (same: both declare `Rlimit.Cur` as int64)
//	openbsd     RED   undefined: syscall.RLIMIT_AS
//	               (its whole RLIMIT_* set is CORE/CPU/DATA/FSIZE/NOFILE/STACK)
//	linux netbsd windows   GREEN
//
// A build tag can express neither a FIELD TYPE nor a MISSING CONSTANT, so the
// reading is split along the capabilities instead — the same criteria, and the
// same shape, internal/scratch/platform_rlimit.go + platform_unix_addrspace.go +
// platform_unix_noas.go already settled in this tree:
//
//	sysport_rlimit_field.go   NO BUILD TAG — the field-width normaliser
//	sysport_rlimit_as.go      `!windows && !openbsd` — the reading itself
//	sysport_rlimit_noas.go    `!windows && openbsd`  — the NAMED REFUSAL
//
// THE CALLER NEVER LEARNS WHICH ARM IT GOT: every arm declares the same
// `addressSpaceSoftLimit() (uint64, bool)`, so launch.go's addressSpaceClamped
// compiles and reads identically everywhere. Tagging openbsd OUT instead would
// make the capability vanish while a green build said nothing was wrong (Rule
// 15) — the failure mode this whole split exists to avoid.

// textChildSysProcAttr is the launch shape of the pty child the text surface
// films: it owns the pty as its controlling terminal, so the TUI's raw-mode path
// runs exactly as it does for a user.
func textChildSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true, Setctty: true}
}

// errIsPtyEIO reports whether a pty read error is the ordinary end of a session
// (EIO once the last slave handle is gone) rather than a real failure.
func errIsPtyEIO(err error) bool {
	return errors.Is(err, os.ErrClosed) || errors.Is(err, syscall.EIO)
}

// setPtyWinsize installs the capture geometry on the pty, which is also how the
// child learns its terminal size (the kernel reports it on TIOCGWINSZ).
func setPtyWinsize(fd, cols, rows int) error {
	return unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)})
}
