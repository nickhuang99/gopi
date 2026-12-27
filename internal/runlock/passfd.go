package runlock

// THE EXECUTOR CHILD HOLDS THE RUN DIRECTORY'S FLOCK TOO (row 01a2990f, the
// measured double-run of 2026-12-21).
//
// THE DEFECT THIS CLOSES. The run-scope lock was taken by the WRAPPER (the
// process that claimed the row and spawned the executor) and nothing handed it
// to the executor. The kernel releases an flock the instant the last descriptor
// carrying it closes — so the wrapper exiting, or being killed, FREED the lock
// while the executor it had spawned was still writing the same session.jsonl
// and the same ground. Measured on task 01a298fa: the wrapper pid 670851 was
// gone, the original executor pid 672441 was still alive and taking tool calls,
// `gopi worker --resume` (pid 674193 → 674215) took the "free" lock and started
// a SECOND agent loop into the same run directory (two loops, one jsonl).
//
// THE FIX is one property, stated here once (Rule 14): "this run directory is
// being executed" is true as long as ANY process of the run's tree — wrapper OR
// executor OR anything the executor spawned that was handed the descriptor —
// holds it. The holder clears CLOEXEC on its descriptor (ClearCloseOnExec) and
// hands the number to the child through the child's environment (ChildEnv /
// PassFDEnv) — the same Rule-2 shape internal/daemonlifetime uses for its death
// pipe.
//
// WHY NOT A SECOND LOCK FILE OR A PID STAMP. The flock is already the verdict
// (see the package comment). Handing the SAME open file description down the
// tree keeps it the ONLY verdict: nothing to sweep, nothing to time out, and a
// run whose wrapper died stays held for exactly as long as its executor lives —
// the kernel returns the lock when the last copy of the descriptor closes.

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

const (
	// PassFDEnv names the environment variable that carries the run-scope lock's
	// descriptor number into a spawned child. Its presence in a process's own
	// environment is an instruction: adopt that descriptor and hold it for the
	// life of this process.
	//
	// ONE NAME, TWO READERS (Rule 2): the spawn seam writes it (Handle.ChildEnv),
	// the child reads it once (AdoptPassed, called from cmd/agent's main).
	PassFDEnv = "GOPI_RUNLOCK_FD"

	// adoptedMinFD is the lowest descriptor number a passed lock may name: 0-2
	// are stdio and os/exec's ExtraFiles renumbering starts at 3, so anything
	// lower is not a descriptor a spawn seam could have handed over.
	adoptedMinFD = 3
)

// adoptedFrames retains every wrapper this process adopted (the borrowedfd
// hazard: an unreachable os.File is finalized and its descriptor closed — which
// would be the lock). A package-level slice on purpose; the kernel reclaims
// each descriptor when the process exits.
var adoptedFrames []*os.File

// ClearCloseOnExec clears close-on-exec on the held descriptor so the NEXT exec
// this process performs inherits a copy of it. The spawn seam calls it right
// before handing ChildEnv's value to the child's environment.
//
// It is deliberately a separate step from Lock: a process that takes the lock
// and spawns nothing (a resume seam, a chat) keeps CLOEXEC on, so its
// descriptor never leaks into an unrelated child.
func (h *Handle) ClearCloseOnExec() error {
	if h == nil {
		return fmt.Errorf("runlock: nil handle has no descriptor to pass")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.released || h.f == nil {
		return fmt.Errorf("runlock: the handle is released — there is no descriptor to pass")
	}
	if err := clearCloseOnExec(int(h.f.Fd())); err != nil {
		return fmt.Errorf("runlock: clear close-on-exec on %q: %w", h.path, err)
	}
	return nil
}

// ChildEnv is the "NAME=FD" pair a spawn seam appends to the child's
// environment so the child inherits a copy of the run-scope lock. It clears
// close-on-exec first (ClearCloseOnExec) — the exec that carries the pair needs
// the descriptor to survive it.
//
// The caller appends the returned string to cmd.Env; the child's main() reads
// it through AdoptPassed and keeps the descriptor open for its own lifetime.
func (h *Handle) ChildEnv() (string, error) {
	if err := h.ClearCloseOnExec(); err != nil {
		return "", err
	}
	h.mu.Lock()
	released := h.released || h.f == nil
	fd := 0
	if !released {
		fd = int(h.f.Fd())
	}
	h.mu.Unlock()
	if released {
		return "", fmt.Errorf("runlock: the handle is released — there is no descriptor to pass")
	}
	return PassFDEnv + "=" + strconv.Itoa(fd), nil
}

// AdoptPassed reads this process's environment for a lock descriptor handed
// down by its parent and, when one is named, keeps it open for the life of the
// process. It returns the adopted descriptor number, or 0 when the variable is
// unset.
//
// It NEVER takes or changes the lock: the kernel's flock lives on the open file
// description, which this process's inherited copy shares. Keeping the
// descriptor open is the whole of the adoption — it is what keeps the lock held
// after the parent is gone, which is the defect this file closes.
//
// A malformed value, or a number that is not an open descriptor, is REPORTED
// and ignored (Rule 15: a passed descriptor that cannot be adopted is not
// silently a "no lock held").
func AdoptPassed() int {
	v := strings.TrimSpace(os.Getenv(PassFDEnv))
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < adoptedMinFD {
		fmt.Fprintf(os.Stderr, "gopi: %s=%q is not a descriptor number >= %d — the inherited run lock is NOT held\n",
			PassFDEnv, v, adoptedMinFD)
		return 0
	}
	f := os.NewFile(uintptr(n), "run.lock")
	if f == nil {
		fmt.Fprintf(os.Stderr, "gopi: %s=%d does not name a descriptor — the inherited run lock is NOT held\n", PassFDEnv, n)
		return 0
	}
	if _, serr := f.Stat(); serr != nil {
		fmt.Fprintf(os.Stderr, "gopi: %s=%d does not name an open descriptor (%v) — the inherited run lock is NOT held\n", PassFDEnv, n, serr)
		return 0
	}
	// THE VARIABLE IS CONSUMED: this process owns the descriptor now, and a
	// child of THIS process must not try to adopt a number it was never handed.
	// Unsetting it here is what keeps a grandchild's AdoptPassed a no-op instead
	// of a loud "not a descriptor" warning about a fd that was never passed to it.
	_ = os.Unsetenv(PassFDEnv) //stylegate:ignore consumption of the parent's hand-off; the descriptor is retained for this process's lifetime
	// FENCE IT OUT OF GRANDCHILDREN: the executor keeps the lock for as long as
	// IT lives; the tool shells and build commands it spawns must not keep the
	// lock alive after the executor is gone (a stray `go test` grandchild would
	// otherwise hold the run directory past its executor). The next hand-off, if
	// any, clears this again through ClearCloseOnExec.
	_ = setCloseOnExec(n) //stylegate:ignore CLOEXEC restore on an adopted lock; a failure leaves the descriptor inheritable, which only lengthens the hold
	// Retain the wrapper (the borrowedfd hazard: a dropped os.File is finalized
	// and its descriptor closed, which would be the lock). The descriptor is
	// borrowed — its number belongs to the parent's hand-off — so it is never
	// closed by this process; the kernel closes it at exit.
	adoptedFrames = append(adoptedFrames, f)
	return n
}

// RestoreCloseOnExec restores close-on-exec on fd after a spawn seam has
// finished starting the child it handed the lock to. The spawn is a point
// operation: only the exec being started should inherit the descriptor, not
// every later child this process spawns.
func RestoreCloseOnExec(fd int) error {
	if fd < adoptedMinFD {
		return nil
	}
	return setCloseOnExec(fd)
}

// AdoptedHoldCount reports how many descriptors this process adopted. It exists
// so a test can prove the adoption happened rather than infer it from a green.
func AdoptedHoldCount() int { return len(adoptedFrames) }

// RestoreCloseOnExec puts close-on-exec back on the held lock descriptor after
// the one exec that was meant to inherit it has been started.
func (h *Handle) RestoreCloseOnExec() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.released || h.f == nil {
		return
	}
	_ = setCloseOnExec(int(h.f.Fd())) //stylegate:ignore restoring CLOEXEC on the held lock; a failure only means later children inherit it
}
