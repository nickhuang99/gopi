package tools

// A PENDING LEDGER ROW IS NOT NECESSARILY DELIVERABLE WORK (epic 01a22e7f).
//
// The claim funnel (TaskNextFiltered) and the pending view (`task list
// --status pending`) both treated "status = pending" as "somebody may take
// this", which is true only for a row NOBODY IS EXECUTING. Two measured facts
// break that equivalence, and both are checked here:
//
//	1. THE RUN LOCK. A row's execution owns a kernel flock on
//	   <run-dir>/run.lock (internal/runlock; taken by the run funnel, and by the
//	   worker round before the workdir move). The kernel releases it when its
//	   holder ends, so a HELD lock is a live statement that this row is being
//	   executed right now — whatever the status column says.
//	2. THE CLAIM STAMP. `claimed_by` names an owner. A row left pending whose
//	   stamp names a LIVE process on this host is a row the ledger already handed
//	   out (the revert-to-pending writers keep the stamp on purpose — it is their
//	   audit trail: rollbackLocalClaimTagged).
//
// THE DEFECT THIS CLOSES (measured 2026-12-01 06:02–06:17 on row 01a22e7a): a
// resident worker's row read `status: pending` while `run_lock: held — held by
// pid 160382` and its transcript kept growing, so it was offered to a SECOND
// worker, which was dispatched into the same ground, collided with the lock and
// died — five times, silently, each attempt costing a full run. The pending
// view is where an operator and a dispatcher both read the queue, so the
// exclusion has to be VISIBLE THERE, carrying its own cause (Rule 15), not only
// enforced in the funnel.
//
// WHY THIS IS A SEPARATE FILE, and not a line in taskRowClaimable: that
// predicate is a PURE function of row fields, and its callers (the pending
// renderer, the group/parent gate tests, the transfer eligibility check) rely
// on that purity — folding a host measurement into it would make every one of
// them depend on the caller's own profile directory. taskLiveRowClaimable below
// is the composition: the pure predicate, THEN this measurement, asked in ONE
// place so the funnel and both marker faces can never drift (Rule 14).

import (
	"fmt"
	"os"
	"strings"

	"github.com/nickhuang99/gopi/internal/runlock"
)

// TaskLiveClaimRunLockProbeEnv names the LOCK READER the claimability predicate
// consults — the seam a test points away from the ambient profile.
//
// WHY A SEAM EXISTS AT ALL: a row's run directory is resolved from GOPI_HOME
// (taskRunDir → config.GopiDir), so a test that seeds rows in a temp ledger but
// leaves the profile at the operator's home would read the OPERATOR'S live run
// locks — an assertion "this row is claimable" would then depend on whether the
// operator happens to be running that task id at that moment, and an unrelated
// `gopi worker` would turn a suite red for a reason the suite never planted.
//
// The value names a MODE, not a directory (the directory is already
// configuration): `profile` = measure the row's own run directory (the default,
// production behaviour); `none` = every row reads as unlocked, for a test whose
// subject is deliberately another arm of the ladder.
const TaskLiveClaimRunLockProbeEnv = "GOPI_CLAIM_RUNLOCK_PROBE"

const (
	// taskLiveClaimProbeProfile measures the row's own run directory (default).
	taskLiveClaimProbeProfile = "profile"
	// taskLiveClaimProbeNone answers "no lock anywhere" — the explicit opt-out,
	// never a production value.
	taskLiveClaimProbeNone = "none"
)

// taskLiveClaimRunLock reports the flock on a row's run directory. It is a
// package var ONLY so the suite can install a double; production reads through
// runlock, which is the same reader `task status` uses for its `run_lock:` line
// — so the two faces can never describe the lock differently.
var taskLiveClaimRunLock = func(taskID string) runlock.LiveHolder {
	switch strings.TrimSpace(os.Getenv(TaskLiveClaimRunLockProbeEnv)) {
	case taskLiveClaimProbeNone:
		return runlock.LiveHolder{State: runlock.LockStateFree,
			Why: "the lock reader is switched off for this process (" + TaskLiveClaimRunLockProbeEnv + "=" + taskLiveClaimProbeNone + ")"}
	case "", taskLiveClaimProbeProfile:
		// The production path: measure the row's own run directory below.
	default:
		// An UNKNOWN mode is not "free": a typo must not silently disable the
		// guard, and it must not park the queue either. Report it as unmeasured
		// (which does not park) and name the miss (Rule 15).
		return runlock.LiveHolder{State: runlock.LockStateUnmeasured,
			Why: "unknown " + TaskLiveClaimRunLockProbeEnv + " mode (the lock was NOT measured)"}
	}
	dir := taskRunDir(taskID)
	if strings.TrimSpace(dir) == "" {
		// No resolvable run directory ⇒ no run.lock can exist for this row, so
		// no process can hold one. Stated, never inferred (Rule 15).
		return runlock.LiveHolder{State: runlock.LockStateFree,
			Why: "the row resolves no run directory, so no run.lock exists to hold"}
	}
	return runlock.LiveHolderOf(runlock.PathIn(dir))
}

// The two `[queue-skip]` sentences, each naming its OWN cause. A bare marker
// would make a starving row and a running row look identical to a reader (Rule
// 15: an unnamed refusal is the silent failure this package refuses).
const (
	// taskLiveClaimRunLockReasonFmt is the flock arm. %s is runlock's own
	// sentence about the pid its lock row names — ONE fact, stated by the package
	// that measured it (bug epic 01a22eb8; Rule 14: no second wording).
	//
	// IT USED TO SAY "pid %d holds the kernel flock …, so a run is executing it
	// right now", which made the pid the SUBJECT of the claim. That pid can be
	// gone while the lock is still held: `fork` inherits the open descriptor the
	// flock lives on, and /proc/locks keeps naming its CREATOR (measured
	// reproduction in runlock.lockCreatorStateOf). The verdict is right — the
	// directory IS held — but an operator reading that sentence went looking for
	// a process that had not existed for minutes. So the sentence now asserts
	// only what is measured (a held flock ⇒ somebody holds the ground) and then
	// reports the pid as EVIDENCE, with its existence stated separately.
	taskLiveClaimRunLockReasonFmt = " live run lock — the kernel holds a FLOCK on this row's run directory, so some process holds that ground right now and a second dispatch would send another worker into it; %s"
	// taskLiveClaimHolderReasonFmt is the stamp arm: the row says pending, its
	// claim stamp names a process this host measures as ALIVE.
	taskLiveClaimHolderReasonFmt = " claimed by a LIVE process (%s) — the row still reads pending while a run already owns it: the status column and the claim stamp disagree, so no dispatcher may deliver it until that process ends"
)

// taskLiveRowClaimable is THE claimability verdict every face must use: the
// pure row-field predicate, then the liveness measurement, ANDed. A nil row or a
// pure refusal short-circuits before any host measurement is taken, so the
// ordinary "row is claimable" path costs no extra stat.
func taskLiveRowClaimable(t *Task, parentStatus map[string]string, skipSet map[string]bool) bool {
	if t == nil {
		return false
	}
	if !taskRowClaimable(t.TaskID, t.Tags, t.Payload, taskParentIDsOf(t.ParentTaskID, t.ParentTaskIDs), parentStatus, skipSet) {
		return false
	}
	return taskLiveClaimDenial(t) == ""
}

// taskLiveClaimDenial answers WHY a pending row is ALREADY being executed, or ""
// when it is genuinely deliverable.
//
// IT PARKS ONLY ON A MEASUREMENT, and both abstentions are deliberate:
//
//   - an UNMEASURED lock (no /proc/locks, a platform without stat identity) does
//     not park the row — the alternative is a queue that silently starves
//     whenever the probe cannot answer, which is worse than the defect this
//     guard closes. It is not silent: `task status` renders runlock's own Why.
//   - a stamp arm that cannot establish liveness (`not measured`) does not park
//     either, for the same reason, and one more: a RECYCLED pid would otherwise
//     park a row for as long as that unrelated process lives.
//
// A LOCK HELD BY THIS VERY PROCESS does not park: the worker round takes the
// lock BEFORE it enters the run directory, so a funnel that reads its own lock
// as a stranger's would refuse the run it is about to make.
func taskLiveClaimDenial(t *Task) string {
	if t == nil {
		return ""
	}
	if live := taskLiveClaimRunLock(t.TaskID); live.State == runlock.LockStateHeld && live.Pid != os.Getpid() {
		return liveClaimRunLockSentence(live)
	}
	return taskLiveClaimHolderDenial(t)
}

// taskLiveClaimHolderDenial is the stamp arm. It takes the ROW, not the bare
// column, because the verdict must use the three-factor ladder the run guard and
// `task status` use (taskRowProcessLiveness): a stamp with no recorded process
// identity is NOT MEASURED there, and a caller that dropped the identity would
// silently turn every such row into a false "dead".
//
// "Alive" therefore means exactly what it means everywhere else in this package:
// a dead pid, a recycled pid and a stamp minted on another host each answer
// their own word, and only a MEASURED RUNNING process parks a row.
func taskLiveClaimHolderDenial(t *Task) string {
	claimedBy := strings.TrimSpace(t.ClaimedBy)
	if claimedBy == "" {
		return ""
	}
	if taskRowProcessLiveness(t).State != TaskProcessStateRunning {
		return ""
	}
	return fmt.Sprintf(taskLiveClaimHolderReasonFmt, claimedBy)
}

// liveClaimRunLockSentence renders the flock arm's sentence from ONE reading, so
// the verdict and the marker cannot describe the same lock differently (Rule 14)
// and no caller can render the pid without the evidence that qualifies it.
func liveClaimRunLockSentence(live runlock.LiveHolder) string {
	return fmt.Sprintf(taskLiveClaimRunLockReasonFmt, live.CreatorNote())
}

// liveClaimRunLockReason is the sentence the pending view renders for a row
// parked by a held lock ("" when the lock is not held). Kept beside the verdict
// so the marker's words and the refusal's words are one source (Rule 14).
func liveClaimRunLockReason(taskID string) string {
	live := taskLiveClaimRunLock(taskID)
	if live.State != runlock.LockStateHeld || live.Pid == os.Getpid() {
		return ""
	}
	return liveClaimRunLockSentence(live)
}
