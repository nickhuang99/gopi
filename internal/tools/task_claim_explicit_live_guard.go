package tools

// A PENDING ROW IS NOT AUTOMATICALLY CLAIMABLE BY THE CLAIM DOOR EITHER.
//
// THE MEASURED DEFECT (epic 01a22e89): `TaskClaimExplicitForce` shape ① — the
// `pending → claimed` conditional write — matched on `task_id + status = pending`
// and NOTHING ELSE. A row whose run.lock was held by a live process, or whose
// `claimed_by` stamp named a process this host measures as running, therefore
// accepted a SECOND claimant: the write overwrote `claimed_by`, and the trail of
// the process actually executing the row was replaced by the new claimant's
// stamp. Measured on row 01a22e7a-9055: five overwrites while pid 160382 was
// executing it, leaving an ownership record whose pid was already dead and two
// processes pointed at one ground.
//
// THE FUNNEL ALREADY REFUSES THESE ROWS (epic 01a22e7f, taskLiveClaimDenial);
// the claim DOOR did not. That is why this is a separate epic and not a merge of
// the two: 01a22e7f filters a row BEFORE it is dispatched, this refuses it AT the
// moment the ownership is written — and only both together cover the case where
// the row is claimed directly (`gopi worker <explicit-id>`, `task --takeover`),
// which never passes through the funnel's filter.
//
// THE GUARD IS THE SAME VERDICT, NOT A SECOND OPINION (Rule 14). It calls
// taskLiveClaimDenial — the one function the funnel, the pending view's
// [queue-skip] marker and the worker's drained-queue census already share — so
// the sentence an operator reads in `gopi task list --status pending` and the
// sentence a refused claim returns are the SAME words about the SAME measurement.
// Nothing here re-implements the liveness ladder.
//
// WHY THE CHECK IS NOT ENOUGH BY ITSELF — the reason the CAS below carries a pin.
// Read-then-write is a race whatever it reads: two claimants can both observe
// "no live holder" and both proceed (TOCTOU). The pre-check therefore only
// produces the REFUSAL TEXT and the row image the write is pinned to; what makes
// the decision atomic is the WHERE clause, which re-states every fact the check
// judged (status + claimed_by + the recorded proc identity, taskRunHolderPinStatuses)
// so that the FIRST writer's commit is itself the second writer's refusal.

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// taskClaimLiveRefusalEvent is the task_events row a refused claim appends. It
// exists because the refusal ERROR alone reaches only the process that tried: an
// overwrite attempt on a running row is evidence about the ledger's history, and
// `task show` reads task_events to answer "what happened to this row". notify is
// NOT enough — a notify delivery is best-effort and can be unsubscribed on a
// host (GOPI.md 4.3), while the audit row is durable and greppable.
const taskClaimLiveRefusalEvent = "claim-refused-live-holder"

// taskClaimLiveOwnerNote names WHY a claim was refused before any write: the
// measurement, the process(es) involved and the one explicit bypass. Rendered
// from the shared guard's own sentence (taskLiveClaimDenial) so the two faces
// cannot drift (Rule 14); the bypass is named because a refusal with no way
// forward is how an operator ends up hand-editing the ledger.
func taskClaimLiveOwnerNote(taskID, claimant, denial string) string {
	return fmt.Sprintf("claim by %s refused: the row is already owned by a LIVE process —%s; nothing was written, so claimed_by still names that process. Bypass, if it is deliberate: pass --takeover (force), which still writes an audit row naming this refusal.",
		orNone(claimant), denial)
}

// taskClaimAuditWrite appends the refusal to task_events WITHOUT masking the
// liveness refusal that is the caller's real answer.
//
// taskEventWrite logs its own failure, which would make a lost audit row
// indistinguishable from "nothing to report" — so the failure is returned here
// and the caller states it on its own line (Rule 15). The row is not rolled back
// by a lost audit entry: this path writes nothing at all, so the audit is the
// only thing it was ever going to produce.
func taskClaimAuditWrite(ctx context.Context, db *sql.DB, taskID, event, detail string) error {
	if err := taskEventWriteErr(ctx, db, taskID, event, detail); err != nil {
		return err
	}
	return nil
}

// taskClaimExplicitLiveGuard is the pre-check shape ① performs before it writes.
// It answers three things and nothing more:
//
//	denial  — the LIVE ownership sentence ("" when the row may be claimed now);
//	prev    — the row image the CAS must be pinned to (nil when the row is gone);
//	auditErr— a failed audit append, reported separately so a lost trail entry
//	          never masquerades as a liveness verdict.
//
// It NEVER writes the ledger's ownership columns: the CAS does that, later, and
// only if the pin still holds.
func taskClaimExplicitLiveGuard(ctx context.Context, db *sql.DB, taskID, claimant string, force bool) (denial string, prev *Task, auditErr error) {
	prev, err := taskByID(ctx, db, taskID)
	if err != nil {
		return "", nil, nil // the caller's own read reports the ledger failure
	}
	if prev == nil {
		return "", nil, nil // the ghost arm belongs to the caller's existing refusal
	}
	if prev.Status != taskStatusPending {
		// Shape ② / ③ own every other status, and they already run the
		// singleton guard. Reporting here would make one refusal two voices.
		return "", prev, nil
	}
	denial = taskLiveClaimDenial(prev)
	if denial == "" {
		return "", prev, nil
	}
	if force {
		// The explicit bypass is grep-able (--takeover), and it still LEAVES A
		// TRACE: a forced takeover of a row a live process is executing is
		// exactly the event a later reader needs to find.
		auditErr = taskClaimAuditWrite(ctx, db, taskID, taskClaimLiveRefusalEvent,
			fmt.Sprintf("TAKEOVER: claim by %s overrode a LIVE owner and is about to re-stamp the row —%s", orNone(claimant), denial))
		return "", prev, auditErr
	}
	auditErr = taskClaimAuditWrite(ctx, db, taskID, taskClaimLiveRefusalEvent,
		taskClaimLiveOwnerNote(taskID, claimant, denial))
	return denial, prev, auditErr
}

// taskClaimPendingPin pins the shape ① CAS to the row image the live-owner
// pre-check JUDGED (epic 01a22e89). It is the existing three-factor pin
// (taskRunHolderPinStatuses) applied to the PENDING status set, so the claim CAS
// and the crash-recovery re-stamp arbitrate on the same facts — the row id, the
// admissible status, `claimed_by` and the recorded proc identity.
//
// THE ROW IMAGE IS PINNED, NOT RE-DERIVED. A claimant that judged "no live owner"
// must lose the write the moment ANY of those facts moves: that is what makes the
// decision atomic instead of a check followed by a hope (TOCTOU). Without the pin
// two claimants both read "free" and the second's UPDATE silently overwrote the
// first's `claimed_by` — the measured defect of this epic.
//
// A MISSING row image (the read failed, or the row is gone) is NOT pinned to a
// fabricated `”`/`0` pair: an unpinned CAS that matches a row which DOES exist
// would be the very overwrite this guard exists to refuse. The caller's own
// status/ghost refusal reports that shape.
func taskClaimPendingPin(taskID string, observed *Task) (string, []any) {
	if observed == nil {
		return "task_id = ? AND status = ?", []any{taskID, taskStatusPending}
	}
	return taskRunHolderPinStatuses(taskID, observed, []string{taskStatusPending})
}

// taskClaimAuditErr joins the audit failures a claim path accumulates so ONE
// error names all of them. A nil pair is nil; otherwise both causes are kept —
// the caller states them on its own line rather than picking one (Rule 15).
func taskClaimAuditErr(first, second error) error {
	switch {
	case first == nil:
		return second
	case second == nil:
		return first
	}
	// %w on BOTH arms, not %v: two audit failures must stay reachable through
	// errors.Is/errors.As (Rule 16), so a caller can still tell WHICH append
	// failed instead of reading one flattened sentence (go 1.24: multiple %w).
	return fmt.Errorf("%w; %w", first, second)
}

// taskClaimRefusalWithAudit attaches a failed audit append to a refusal without
// losing the refusal itself (Rule 15: both causes are named, neither is dropped).
func taskClaimRefusalWithAudit(refusal string, auditErr error) error {
	if auditErr == nil {
		return fmt.Errorf("%s", refusal)
	}
	// Rule 16: the AUDIT failure is the wrapped error (the refusal is a string,
	// so there is no chain in it to preserve) — `%v` here would drop
	// errors.Is/As for the one error this function exists to forward.
	return fmt.Errorf("%s (and the task_events audit row for this refusal could not be written: %w)", refusal, auditErr)
}

// taskClaimLiveRefusalText is the operator-facing sentence for a claim refused by
// the live-owner pre-check. It names the MEASUREMENT (the shared guard's words),
// the ledger's recorded owner, the fact that nothing was written, and the explicit
// bypass.
//
// THE RECORDED OWNER IS REPORTED EVEN WHEN THE VERDICT CAME FROM THE LOCK: the two
// facts answer different questions ("who does the ledger say" vs "who does the
// kernel say is running"), and a refusal that printed only the pid left an
// operator with no way to see whose stamp the refused claim would have replaced.
// Reporting the stamp does not re-decide anything (Rule 14) — the verdict is still
// taskLiveClaimDenial's alone.
func taskClaimLiveRefusalText(taskID, claimant, recorded, denial string) string {
	owner := ""
	if strings.TrimSpace(recorded) != "" {
		owner = fmt.Sprintf(" its recorded owner is %s,", strings.TrimSpace(recorded))
	}
	return fmt.Sprintf("task: claim: task %s is already owned by a LIVE process and was NOT claimed by %s —%s;%s and nothing was written, so the row still names its own owner (inspect it with `gopi task status %s`, or pass --takeover to take it deliberately)",
		taskID, orNone(claimant), strings.TrimRight(denial, " "), owner, taskID)
}
