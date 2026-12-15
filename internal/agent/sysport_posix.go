//go:build !windows

package agent

import "syscall"

// sysport_posix.go — THE POSIX HALF of the two kernel primitives internal/agent
// reads directly: stat(2)'s ctime/mtime for the crashdump sweep's change
// fingerprint, and access(2)'s W_OK bit for "can this process write here".
// sysport_windows.go is the other half and it is a NAMED REFUSAL (the shape
// internal/sigsource/install_other.go and internal/runlock/flock_windows.go
// established).
//
// WHY THE SPLIT EXISTS: `GOOS=windows GOARCH=amd64 go build ./...` reported
// `undefined: syscall.Stat_t`, `undefined: syscall.Stat` and
// `undefined: syscall.Access` from exactly two files, because both names are read
// straight out of `syscall` at the call site. The per-GOOS fileChangeTimes
// helpers already existed; what did not was the stat(2) call above them and the
// access(2) probe beside it.
//
// BEHAVIOUR ON LINUX AND DARWIN IS UNCHANGED: these two bodies are the code that
// used to be at the call sites, moved.

// treeCTimeOf stats path and returns its change time and modification time in
// nanoseconds since the epoch. It is a bare stat — microseconds, no ReadDir —
// which is what makes the fast path cheap enough to run on every start.
//
// Change time, not modification time: a directory's ctime is advanced by the
// creation/removal/rename of a name INSIDE IT (rename, link and unlink update
// the parent's ctime and mtime in place, never any other inode's), and a
// file's ctime is advanced by every write. The mtime is read and compared
// alongside, so an mtime-only change (a chmod, or a filesystem that does not
// render a distinct ctime) is not missed either.
//
// The SCOPE of this evidence is bounded and stays stated: it reports changes
// to the NAME SET of path. It cannot report a write to a file deeper inside
// the tree (measured on ext4/5.15: an append to <root>/<id>/session.jsonl
// leaves the root's ctime/mtime untouched). treeChangeProbe therefore stats
// the sessions root AND its parent, which together cover every event that can
// create a new session (a new session dir or flat JSONL under the root, or a
// peer directory that could hold one).
func treeCTimeOf(path string) (ctime, mtime int64, err error) {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return 0, 0, err
	}
	ctime, mtime = fileChangeTimes(&st)
	return ctime, mtime, nil
}

// accessWrite is the access(2) MAY_WRITE bit. The stdlib syscall package exposes
// Access() but names no W_OK constant, so the mode word is named here
// (Rule 1/13): it is a permission bit of the C library's ABI, not a tunable.
const accessWrite = 2

// pathWritable asks the kernel whether THIS process may write to path. It is the
// permission question the journal report's destination check needs, asked of the
// kernel rather than reconstructed from the mode bits (which say nothing about
// ownership, a group membership or an inherited ACL).
func pathWritable(path string) error { return syscall.Access(path, accessWrite) }
