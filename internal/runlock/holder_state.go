package runlock

// THE LOCK FILE'S TWO FACTS, READ APART (bug epic 01a1ac0f, 2026-11-05).
//
// A run directory's `run.lock` carries TWO different things, and until this
// file existed nothing in the tree could tell them apart:
//
//	1. the STAMP — a few `key=value` lines the last holder wrote (pid,
//	   startticks, acquired_at, host). It is DIAGNOSIS: it exists so a refusal
//	   can name a process an operator can go and look at. It is written once per
//	   acquisition and NEVER removed, because the file itself is never deleted
//	   (rule 3 in the package comment). So a stamp SURVIVES its writer, and
//	   "the file names a pid" says nothing whatever about whether that pid is
//	   alive, let alone whether it is working.
//	2. the FLOCK — the kernel's own record of who is executing this directory.
//	 It cannot outlive its holder: the kernel drops it on exit, panic or
//	 `kill -9`, which is the whole reason the lock was built on it rather than
//	 on the ledger.
//
// The measured confusion this file ends (operator, 2026-11-05 22:12): a run
// directory's stamp named pid 2662735, a process that had exited seconds
// earlier; reading the stamp as "the run is in progress" made a dead holder
// look alive. The SAME request minutes later named a live pid. One path, two
// opposite readings, because the stamp was being read as the verdict.
//
// LiveHolderOf below answers the FLOCK question — held, by whom — and it never
// takes the lock to do so: taking it, even briefly, would refuse a real runner
// arriving in that instant, i.e. an inspection verb would perturb what it
// inspects. /proc/locks is the kernel's own ledger of every advisory lock in
// force, so reading it is a MEASUREMENT of the lock's state rather than an
// opinion about it.
//
// WHY IT IS HERE and not in internal/tools: the address of a run directory's
// lock has ONE definition (PathIn, LockFileName) and a second package spelling
// `filepath.Join(dir, "run.lock")` to go and check it would be a second
// definition of the thing it is checking (Rules 13/14). This is a LEAF
// package, so every caller that can name a run directory can ask.

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// The kernel's lock ledger, and the field layout of one line of it. A line is
//
//	id: FLOCK  ADVISORY  WRITE 12345 103:04:5653565 0 EOF
//
// — so the kind is field 1, the holder pid field 4 and the (major:minor:inode)
// identity of the locked file field 5. Named rather than indexed inline (Rule
// 1): the format is the kernel's and it is the only place these numbers are
// read.
const (
	procLocksName = "locks"

	locksFieldKind   = 1
	locksFieldPID    = 4
	locksFieldFileID = 5
	locksFieldCount  = 6

	// lockKindFlock is the /proc/locks spelling of the kind this package takes
	// (POSIX record locks are a different mechanism and never satisfy a caller
	// guarding a run directory).
	lockKindFlock = "FLOCK"

	// locksIDPartSep separates the three parts of a locked file's identity.
	locksIDPartSep = ":"
	// locksFileIDParts is how many parts that identity has.
	locksFileIDParts = 3
)

// Device-number decomposition, in the encoding /proc/locks PRINTS and glibc
// defines: the major is bits 8-19 and the minor is bits 0-7 plus bits 20-31.
// Named because a wrong split produces a key that silently matches nothing —
// which would read as "nobody holds the lock", the one wrong answer that
// matters (Rule 15).
const (
	devMajorShift     = 8
	devMajorMask      = 0xfff
	devMinorLowMask   = 0xff
	devMinorHighShift = 12
	devMinorHighMask  = 0xfff00
)

// The three states a run directory's lock can be in, as ONE vocabulary: the
// verb that renders this must never invent a fourth word, and "not measured"
// must never be spelled as "free" (Rule 15b).
const (
	// LockStateFree: the kernel holds no flock on this file. Any stamp inside
	// it is a previous holder's diagnosis.
	LockStateFree = "free"
	// LockStateHeld: a process is executing the directory right now.
	LockStateHeld = "held"
	// LockStateUnmeasured: the question could not be answered (an unreadable
	// /proc/locks, an unresolvable path). Never a synonym for free.
	LockStateUnmeasured = "unmeasured"
)

// The three words the SIDE EVIDENCE about the lock's creator pid can use. They
// are NOT lock states and must never be rendered in place of one: the lock is
// HELD whether or not the pid the kernel names still exists (bug epic
// 01a22eb8 — an inherited descriptor keeps the flock alive past its creator).
const (
	// LockCreatorPresent: /proc has a process with that pid. It is NOT proof
	// that this is the process holding the lock — a pid can be recycled, and a
	// fork's child holds the inherited description under its CREATOR's pid.
	LockCreatorPresent = "present"
	// LockCreatorGone: /proc has no process with that pid, while the kernel still
	// names it on the lock. So the pid is a historical name, not a live process:
	// the descriptor outlived the process that created it (an inherited fd, or a
	// pid the kernel has since recycled away).
	LockCreatorGone = "gone"
	// LockCreatorUnmeasured: the process table could not be consulted at all
	// (no /proc on this platform). Never a synonym for either of the above.
	LockCreatorUnmeasured = "unmeasured"
)

// LiveHolder is the answer LiveHolderOf gives: the lock's measured state, the
// pid holding it when it is held, and the sentence a reader needs in order to
// know WHICH fact they are looking at.
type LiveHolder struct {
	// Path is the lock file this reading is about.
	Path string
	// State is one of LockStateFree / LockStateHeld / LockStateUnmeasured.
	State string
	// Pid is the pid the KERNEL records as the lock's creator (0 unless State is
	// LockStateHeld). It is a pid, not a promise: see CreatorState.
	Pid int
	// Why is the evidence sentence — it names what was read, or what could not
	// be (Rule 15: a measurement states itself).
	Why string
	// CreatorState is the SIDE EVIDENCE about Pid — LockCreatorPresent /
	// LockCreatorGone / LockCreatorUnmeasured — and it is NEVER the verdict.
	//
	// WHY IT EXISTS (bug epic 01a22eb8, measured 2026-12-01): /proc/locks names
	// the pid that CREATED the open file description carrying the flock, and an
	// flock lives exactly as long as that description does. A `fork` inherits the
	// descriptor, so a child keeps the lock held after its creator exits — and
	// the kernel's row goes on naming the creator, now a pid with no process.
	// Measured reproduction (bash: `exec 9>>run.lock; flock 9; sleep 60 &` then
	// the shell exits): /proc/locks still printed the SHELL's pid, /proc/<that
	// pid> did not exist, and `flock -n` on the same file was REFUSED. A reader
	// who took that pid as "the process executing this row" went looking for a
	// process that was never there.
	//
	// So the pid's existence is reported as EVIDENCE beside the flock, never as
	// the criterion: rule 1 in the package comment still forbids any liveness
	// reading from deciding whether the directory is held.
	CreatorState string
	// CreatorWhy names what was read to produce CreatorState ("" when present or
	// gone, whose sentences are their own explanation).
	CreatorWhy string
}

// Held reports whether the kernel currently has the directory locked.
func (h LiveHolder) Held() bool { return h.State == LockStateHeld }

// CreatorNote is the ONE sentence about the pid the kernel names on the lock —
// written here, in the package that owns the vocabulary, so every face that
// renders a held lock (the `run_lock:` line of `task status`, the pending view's
// `[queue-skip]`, a refused claim) says the same thing about it (Rule 14).
//
// IT IS ABOUT THE PID, NOT ABOUT THE LOCK. Each of the three answers keeps that
// boundary explicit, because the whole defect (epic 01a22eb8) was a sentence
// that read a pid as if it were the executing process: `present` explicitly says
// existence is not identity, and `gone` says the lock is still held anyway.
func (h LiveHolder) CreatorNote() string {
	switch h.CreatorState {
	case LockCreatorGone:
		return fmt.Sprintf("the kernel's lock row names pid %d, which does NOT exist in the process table — the open descriptor outlived its creator "+
			"(a forked child inherits it) or the pid was recycled; the FLOCK is still held, so do not wait for that pid "+
			"and do not clear the lock by hand", h.Pid)
	case LockCreatorPresent:
		return fmt.Sprintf("the kernel's lock row names pid %d, which exists in the process table — an existing pid is not proof of identity "+
			"(it can be recycled, and a forked child holds an inherited descriptor under its creator's name), "+
			"so the FLOCK is the verdict, not the pid", h.Pid)
	default:
		note := fmt.Sprintf("whether pid %d exists was NOT measured", h.Pid)
		if h.CreatorWhy != "" {
			note += " (" + h.CreatorWhy + ")"
		}
		return note + "; the FLOCK is the verdict"
	}
}

// LiveHolderOf measures whether path's inode currently carries a kernel flock
// and which process holds it.
//
// It reads /proc/locks — the kernel's own list of advisory locks in force —
// rather than attempting the lock: a probe that TAKES the lock refuses a real
// runner for the duration of the probe, so an inspection would perturb what it
// inspects. A lock file that does not exist holds no lock (no inode exists to
// carry one), and that is stated as its own reason rather than as a silent
// "free".
//
// An unreadable /proc/locks, or a path whose device/inode cannot be read, is
// LockStateUnmeasured with the failure named — never a fabricated "free".
func LiveHolderOf(path string) LiveHolder {
	h := LiveHolder{Path: path}
	fi, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			h.State = LockStateFree
			h.Why = "no " + LockFileName + " exists at that path, so no process can hold it"
			return h
		}
		h.State = LockStateUnmeasured
		h.Why = fmt.Sprintf("the lock file could not be read (%v)", err)
		return h
	}
	// The device/inode reading is a PER-PLATFORM primitive (holder_stat_posix.go /
	// holder_stat_windows.go): a target with no stat(2) identity reports ok=false
	// and names why, rather than fabricating a key that would look up nothing.
	dev, ino, ok := fileDevIno(fi)
	if !ok {
		h.State = LockStateUnmeasured
		h.Why = "the lock file's device/inode is unavailable on this platform, so its flock cannot be looked up" + statIdentityUnsupportedReason()
		return h
	}
	key := lockFileIDKey(dev, ino)
	pid, found, lerr := locksHolding(filepath.Join(procRootPath, procLocksName), key)
	if lerr != nil {
		h.State = LockStateUnmeasured
		h.Why = fmt.Sprintf("the kernel's lock ledger could not be read (%v)", lerr)
		return h
	}
	if !found {
		h.State = LockStateFree
		h.Why = "the kernel holds no flock on it"
		return h
	}
	h.State = LockStateHeld
	h.Pid = pid
	// The Why sentence names the pid as WHAT THE KERNEL'S ROW SAYS, not as "the
	// process holding it" (epic 01a22eb8): the row names the pid that created the
	// open file description, and a forked child keeps that description — and so
	// the flock — alive after the creator is gone.
	h.Why = fmt.Sprintf("the kernel holds a FLOCK on this file, and its lock row names pid %d", pid)
	h.CreatorState, h.CreatorWhy = lockCreatorStateOf(pid)
	return h
}

// lockCreatorStateOf answers THE SIDE EVIDENCE about the pid /proc/locks names:
// does a process with that pid exist right now? It never decides anything about
// the lock (rule 1 in the package comment), and its answer is reported as its
// own word so a renderer cannot fold it into a lock state.
//
// WHY THE ANSWER CAN BE "gone" WHILE THE LOCK IS HELD (measured 2026-12-01,
// epic 01a22eb8): /proc/locks names the pid that CREATED the open file
// description the flock lives on, and `fork` inherits that description. A child
// therefore keeps the lock held after its creator exits, with the kernel's row
// still naming the dead creator. Reproduced with the shell alone —
//
//	bash -c 'exec 9>>run.lock; flock 9; sleep 60 &'   # the shell exits at once
//	grep <inode> /proc/locks   # FLOCK … <the SHELL's pid>
//	test -d /proc/<that pid>   # no
//	flock -n run.lock -c true  # REFUSED
//
// — so "the pid is gone" and "the directory is held" are BOTH true, and a
// sentence that reported the pid as its subject was reporting a historical name
// as if it were a running process.
func lockCreatorStateOf(pid int) (state, why string) {
	if pid <= 0 {
		return LockCreatorUnmeasured, "the kernel named no pid on the lock, so there is no process to look up"
	}
	// The process-table ROOT must be there before an absence means anything: on
	// a platform without /proc, "no /proc/<pid>" is indistinguishable from "no
	// process table", and reporting that as "gone" is the fabricated reading
	// Rule 15b forbids.
	if _, err := os.Stat(procRootPath); err != nil {
		return LockCreatorUnmeasured, fmt.Sprintf("the process table at %s could not be read (%v), so the pid's existence was NOT measured", procRootPath, err)
	}
	_, err := os.Stat(filepath.Join(procRootPath, strconv.Itoa(pid)))
	switch {
	case err == nil:
		return LockCreatorPresent, ""
	case os.IsNotExist(err):
		return LockCreatorGone, ""
	default:
		return LockCreatorUnmeasured, fmt.Sprintf("the process-table entry for pid %d could not be read (%v)", pid, err)
	}
}

// StampOf returns the stamp the last holder of path wrote, rendered for a
// human, or "" when the file is absent or carries no stamp.
//
// IT IS DIAGNOSIS, NOT A VERDICT, and the caller must label it as such (see
// LiveHolderOf's doc): the file is never deleted, so a stamp outlives the
// process that wrote it, and its pid may name anything at all by the time it is
// read — a recycled pid, a dead one, or a process doing entirely unrelated work.
// That is precisely why it is read through the SAME parser the refusal text uses
// (readHolder) and reported BESIDE the flock rather than instead of it.
func StampOf(path string) string {
	h, err := readHolder(path)
	if err != nil {
		// An unreadable stamp is not a stamp: the caller already renders the
		// lock's STATE from LiveHolderOf, which names the read failure there.
		return ""
	}
	return h.String()
}

// lockFileIDKey renders the (major:minor:inode) key /proc/locks prints for a
// locked file, from the device number and inode os.Stat reported.
//
// BOTH PARTS ARE PADDED TO AT LEAST TWO HEX DIGITS, and that is measured rather
// than assumed: the kernel prints the minor as `%02x` and the major likewise,
// so a tmpfs file reads `00:1b` (dev 27) while a block-device file reads
// `103:04`. Formatting the major with a bare `%x` yields `0:1b`, which matches
// no line — and a key that matches nothing is indistinguishable from "nobody
// holds this lock", i.e. exactly the fabricated `free` Rule 15b forbids. This
// was found by driving the reader against a real flock on /dev/shm.
func lockFileIDKey(dev uint64, ino uint64) string {
	major := (dev >> devMajorShift) & devMajorMask
	minor := (dev & devMinorLowMask) | ((dev >> devMinorHighShift) & devMinorHighMask)
	return fmt.Sprintf("%02x:%02x:%d", major, minor, ino)
}

// locksHolding scans one /proc/locks document for a FLOCK on the file
// identified by key. It is the pure half of LiveHolderOf, so a fixture can pin
// the parse without a live kernel lock.
func locksHolding(locksPath, key string) (pid int, found bool, err error) {
	raw, err := os.ReadFile(locksPath)
	if err != nil {
		return 0, false, err
	}
	return locksHoldingIn(string(raw), key)
}

// locksHoldingIn is locksHolding's parser: one FLOCK line per lock in force.
//
// A line that does not parse is SKIPPED, not fatal: the ledger carries every
// lock on the machine (POSIX record locks, other users' files, malformed
// rows on an unusual kernel) and none of them is this file's, so refusing the
// whole reading because one row is odd would turn "not mine" into "unmeasured".
// What MUST NOT be skipped silently is the whole file being unreadable — that
// is the os.ReadFile error above.
func locksHoldingIn(doc, key string) (int, bool, error) {
	for _, line := range strings.Split(doc, "\n") {
		fields := strings.Fields(line)
		if len(fields) < locksFieldCount {
			continue
		}
		if fields[locksFieldKind] != lockKindFlock {
			continue
		}
		if fields[locksFieldFileID] != key {
			continue
		}
		pid, perr := strconv.Atoi(fields[locksFieldPID])
		if perr != nil || pid <= 0 {
			continue
		}
		return pid, true, nil
	}
	return 0, false, nil
}
