package tools

// task_delivery_declare.go — the door that lets a row DECLARE its deliverable
// shape (and, for the artifact shape, its LOCATION) after it was submitted.
//
// WHY A SECOND DOOR IS NEEDED AT ALL. Round 01a242f6's ruling (2026-12-05) put
// the declaration on `task submit --kind artifacts`, and the reasoning was
// sound: the shape is a statement the SUBMITTER makes before the run starts,
// never something the proof infers afterwards. What that ruling could not
// foresee is the row that is ALREADY RUNNING when its deliverable turns out to
// live somewhere on disk — 100 .h3m maps under
// /home/user/diabloforum/maps/2026-12-12/ (row 01a266a1, 2026-12-12), an
// installed tree, a backup directory. Those rows were submitted before anyone
// knew the shape, `submit` is not re-openable, and the close-out could only
// answer `produced-nothing` (refused, needs an operator --force waiver) or
// `unverified` (a terminal state that can never become `verified`). The census
// that made this urgent: 471 of 4544 completed rows carry `[closeout-refused]`.
//
// WHAT THIS DOOR IS NOT. It is not an inference and it is not a loosening. The
// declaration stays an EXPLICIT STATEMENT written by a caller who names the
// shape and the directory; the proof still measures the ONE artifact criterion
// (non-empty, non-dot, directly in the directory, mtime inside the row's own
// execution window) and still answers `produced-nothing` — REFUSED — for a
// declared directory that is empty, absent or holds only pre-run files. The one
// thing a declaration buys is WHICH directory is measured, never WHETHER one is.
//
// WHY ONLY OPEN ROWS. The shape is a premise the close-out reads; writing it
// after the row has already been judged would be editing the answer sheet after
// it was marked. So `pending`/`claimed`/`in_progress` are accepted and every
// terminal status is refused BY NAME, with the remedy named beside it (Rule 15:
// a refusal that leaves the caller with no next step is half a refusal).
//
// NO NEW DEPENDENCY (Rule 35): one writer over the deliverable blob that
// already exists, one trail event in the table that already exists, no column,
// no process, no reclaimer, no config key. The directory is not created, not
// swept and not owned here — it is the caller's own directory on disk.

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/nickhuang99/gopi/internal/cliverbs"
)

// DeliverableShapeEventName is the event under which a shape declaration or a
// shape change is recorded on the row's append-only trail. One spelling,
// referenced by the writer and by the tests (Rules 1b/13).
//
// It is a member of contentRevisionEventNames (see tasks.go): the detail is
// the row's COMPARATIVE HISTORY — the old shape and the new one — and
// rendering that on `task show`'s `result:` line would bury the run digest that
// line exists for. The CURRENT value is the deliverable blob itself, so
// suppressing the render loses no fact.
const DeliverableShapeEventName = "deliverable_shape_declared"

// The two refusal shapes this door owns, each naming its own cause (Rule 15).
const (
	// TaskDeliverableShapeTerminalFmt — the row is already judged.
	TaskDeliverableShapeTerminalFmt = "task %s: refusing to declare a deliverable shape — the row is %q, " +
		"and its delivery is measured at close-out from the shape it carried WHILE it ran. Declaring now " +
		"would be editing the answer sheet after it was marked. The row can still be closed by its own " +
		"measurement (`%s %s update %s %s completed`), or an operator can waive a refusal with %s"
	// TaskDeliverableShapeUnknownKindFmt — a typo is refused by name.
	TaskDeliverableShapeUnknownKindFmt = "task %s: deliverable kind %q is not one this build can prove — the " +
		"only declarable value is %q (the files under a directory this row names, measured on the disk). " +
		"An empty kind is the ordinary git shape and is what omitting the flag already means"
	// TaskDeliverableShapeDirNeedsArtifactsFmt — a directory with no shape.
	TaskDeliverableShapeDirNeedsArtifactsFmt = "task %s: %s names a directory, and a directory is only " +
		"measurable under the %q shape — pass %s beside it, or drop the directory"
)

// taskDeliverableOpenStatuses is the set a shape declaration is admitted from:
// the statuses before any verdict, DERIVED from the ledger's own ladder rather
// than re-listed (Rule 13/14).
var taskDeliverableOpenStatuses = []string{
	taskStatusPending,
	taskStatusClaimed,
	taskStatusInProgress,
}

// taskDeliverableStatusOpen reports whether a row is still before its verdict.
func taskDeliverableStatusOpen(status string) bool {
	for _, s := range taskDeliverableOpenStatuses {
		if status == s {
			return true
		}
	}
	return false
}

// TaskDeclareDeliverableShape writes a row's declared deliverable shape (and,
// for the artifact shape, the directory its files live in) through the ONE
// deliverable blob writer, recording the change on the append-only trail.
//
// `kind` is the shape ("" is the ordinary git shape and is how a caller
// WITHDRAWS a declaration); `dir` is the artifact directory, meaningful only
// under TaskDeliverableKindArtifacts and "" for the default one under the row's
// own session tree.
//
// The CAS is on the raw blob — the family's one write shape — so a concurrent
// writer that moved the deliverable between the read and this write wins and
// this writer records nothing rather than clobbering an axis it never read.
func TaskDeclareDeliverableShape(taskID, kind, dir, reason string) (string, error) {
	taskID = taskIDNormalize(taskID)
	if taskID == "" {
		return "", fmt.Errorf("task: task_id must not be empty")
	}
	kind = strings.TrimSpace(kind)
	dir = strings.TrimSpace(dir)
	reason = strings.TrimSpace(reason)
	if kind != "" && kind != TaskDeliverableKindArtifacts {
		return "", fmt.Errorf(TaskDeliverableShapeUnknownKindFmt, taskID, kind, TaskDeliverableKindArtifacts)
	}
	if dir != "" && kind != TaskDeliverableKindArtifacts {
		return "", fmt.Errorf(TaskDeliverableShapeDirNeedsArtifactsFmt, taskID,
			cliverbs.TaskArtifactsDirFlag, TaskDeliverableKindArtifacts, cliverbs.TaskKindFlag)
	}
	if dir != "" {
		// AN ABSOLUTE PATH ONLY. The directory is measured later, by the
		// close-out, from whatever directory THAT process happens to stand in;
		// a relative spelling would therefore name a different place at every
		// reading. Refused rather than resolved here (Rule 15: the caller's
		// typo is not something this writer should guess around).
		if !filepath.IsAbs(dir) {
			return "", fmt.Errorf("task %s: %s must be an ABSOLUTE path — it is measured later, by the "+
				"close-out, from a different working directory: got %q", taskID,
				cliverbs.TaskArtifactsDirFlag, dir)
		}
		dir = filepath.Clean(dir)
	}
	ctx := context.Background()
	db, err := openTasksDB(ctx, memoryDBPath())
	if err != nil {
		return "", err
	}
	defer db.Close()
	t, err := taskByID(ctx, db, taskID)
	if err != nil {
		return "", err
	}
	if t == nil {
		return "", fmt.Errorf("task repair: no task with task_id=%q", taskID)
	}
	if !taskDeliverableStatusOpen(t.Status) {
		return "", fmt.Errorf(TaskDeliverableShapeTerminalFmt, taskID, t.Status,
			cliverbs.Program, cliverbs.Task, taskID, cliverbs.TaskStatusFlag, cliverbs.TaskUpdateForceFlag)
	}
	raw := strings.TrimSpace(t.Deliverable)
	parsed := taskDeliverableParse(raw)
	oldKind, oldDir := parsed.Kind, parsed.ArtifactsDir
	if oldKind == kind && oldDir == dir {
		// Idempotent: re-declaring what the row already says is not a change,
		// and no trail row is written for it (the TaskSetPayload precedent).
		return fmt.Sprintf("task %s: the declared shape is unchanged (%s=%q, %s=%q) — nothing was written",
			taskID, cliverbs.TaskKindFlag, oldKind, cliverbs.TaskArtifactsDirFlag, oldDir), nil
	}
	parsed.Kind, parsed.ArtifactsDir = kind, dir
	merged := taskDeliverableRebuild(parsed)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("task repair: shape: begin: %w", err)
	}
	// The rollback is the defer's whole job; after Commit it is a documented
	// no-op, and a teardown failure would replace the real cause.
	defer func() { _ = tx.Rollback() }() //stylegate:ignore the commit below owns the verdict; a rollback failure would mask the error being returned
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO task_events (task_id, event, detail, created_at) VALUES (?, ?, ?, ?)`,
		taskID, DeliverableShapeEventName,
		deliverableShapeDetail(oldKind, oldDir, kind, dir, taskDeliverableShapeReason(reason)), float64(time.Now().Unix())); err != nil {
		return "", fmt.Errorf("task repair: shape: audit trail: %w", err)
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE tasks SET deliverable = ?, updated_at = ? WHERE task_id = ? AND deliverable = ?`,
		merged, float64(time.Now().Unix()), taskID, raw)
	if err != nil {
		return "", fmt.Errorf("task repair: shape: %w", err)
	}
	if n, rerr := res.RowsAffected(); rerr != nil || n == 0 {
		// The CAS lost (or the row vanished): refuse rather than clobber, and
		// the trail entry rolls back with it (Rule 15 — never claim a
		// declaration that did not land).
		return "", fmt.Errorf("task %s: the row's deliverable changed concurrently — nothing was written "+
			"(the trail entry is rolled back with it); re-read the row and re-run", taskID)
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("task repair: shape: commit: %w", err)
	}
	// The confirmation names the directory that will ACTUALLY be measured, not
	// the spelling that was typed: for the default shape that value is resolved,
	// and a receipt that echoed the flag would hide the difference.
	measured := dir
	if kind == TaskDeliverableKindArtifacts && measured == "" {
		if def, derr := taskArtifactsDirForTask(taskID); derr == nil {
			measured = def
		}
	}
	return fmt.Sprintf("task %s deliverable shape: %s -> %s (%s -> %q) — the close-out will measure %s",
		taskID, deliverableShapeWord(oldKind), deliverableShapeWord(kind),
		cliverbs.TaskArtifactsDirFlag, measured, deliverableShapeMeasuredSentence(kind, measured)), nil
}

// deliverableShapeWord renders one shape for a human: the empty kind is named
// rather than shown as "" (Rule 15 — a blank in a receipt reads as a bug).
func deliverableShapeWord(kind string) string {
	if kind == "" {
		return "the git shape (a commit on the row's branch)"
	}
	return kind
}

// deliverableShapeMeasuredSentence is the half-sentence that tells the reader
// WHAT the close-out will now do differently — the whole value of the door.
func deliverableShapeMeasuredSentence(kind, dir string) string {
	if kind != TaskDeliverableKindArtifacts {
		return "the row's recorded repository and branch"
	}
	return fmt.Sprintf("the non-empty files directly in %s whose modification time falls inside this "+
		"row's own execution window (none of them ⇒ produced-nothing ⇒ the completed writeback is "+
		"REFUSED, %s waives it and the waiver is recorded)", dir, cliverbs.TaskUpdateForceFlag)
}

// deliverableShapeDetail renders the append-only trail entry for one
// declaration: old shape → new shape, the directory on both sides, and WHY the
// caller says the row's deliverable is there (the operator's --reason when one
// was given, a stated default when it was not — the same contract every other
// edit door in this family follows, so a lazy caller still leaves a meaning).
func deliverableShapeDetail(oldKind, oldDir, newKind, newDir, reason string) string {
	return fmt.Sprintf("reason: %s\ndeliverable shape %s (%s=%q) -> %s (%s=%q)",
		reason,
		deliverableShapeWord(oldKind), cliverbs.TaskArtifactsDirFlag, oldDir,
		deliverableShapeWord(newKind), cliverbs.TaskArtifactsDirFlag, newDir)
}

// taskDeliverableShapeReason is the trail's WHY: the caller's own sentence, or
// the default that names the door this row is walking and the census that
// opened it (Rule 15 — an unexplained edit of the axis the close-out judges by
// is exactly what the ledger's append-only rule exists to prevent).
func taskDeliverableShapeReason(reason string) string {
	if reason != "" {
		return reason
	}
	return fmt.Sprintf("no --%s given: the row declared its deliverable shape after submission "+
		"(the door added for rows whose deliverable is files on disk rather than a commit)", cliverbs.TaskReasonWord)
}
