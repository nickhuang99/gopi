// internal/tools/task_row_resume_state.go — THE ONE ANSWER to "what CAN an
// operator do with this row next", asked by every surface that renders a next
// step for a task row.
//
// THE DEFECT THIS FILE EXISTS FOR (measured on the operator's live ledger,
// 2026-12-01, row 01a23108). Two renderers each named a next verb for a `failed`
// row and BOTH named `gopi session resume <id>` FIRST, unconditionally:
//
//	internal/tools/taskreissue.go (the `gopi task list` header):
//	    " — next: gopi session resume <id> (continue the same row) | …"
//	internal/tools/task_ground_advisory.go (`gopi task show`, "resume this row:"):
//	    "gopi session resume <id> (no live ground here, so nothing has to be
//	     released)"
//
// Measured against the ledger those lines describe — 233 `failed-needs-reissue`
// rows, each one's run directory inspected directly
// (/home/user/.gopi/sessions/<task-id>/):
//
//	checkpoint on disk (a resume can continue it)     4
//	ran, no checkpoint left                          71
//	no run log at all — never started               158
//
// and the exit status of the recommended verb read WITHOUT a pipe (PROJECT.md
// 4.10: `cmd | grep` reports grep's status):
//
//	$ gopi session resume 01a22f5a-… >/tmp/rs1.txt 2>&1; echo $?
//	1   (verdict never-started: "NO RUN OF IT EVER STARTED")
//	$ gopi session resume 01a182ba-… >/tmp/rs2.txt 2>&1; echo $?
//	1   (verdict ran-no-checkpoint)
//
// So the first recommendation was a no-op on 229 of 233 rows (98.3%).
//
// AND `gopi session resume -h` ITSELF NAMES ANOTHER VERB FOR THIS KIND OF
// TARGET — with a NARROW, REAL exception that this package must not overstate.
// Verbatim:
//
//	A TASK ROW is resumed with `gopi worker --resume <task-id>`, not with this
//	verb: that face takes over the row's existing ground and runs the
//	close-out chain that RELEASES its worktree; a resume here leaves it
//	registered for good.
//	Use this one for what has no row (`gopi chat`, a bare `gopi "<prompt>"`),
//	or for a row's raw LOG when no ground is involved.
//
// The last clause is an EXCEPTION, not a prohibition: for a row with a raw log
// and NO ground, the session verb is admissible — it holds nothing, so it leaks
// nothing. An earlier draft of this file read that sentence as a blanket ban on
// task rows and wrote it that way in a comment; the sentence does not say that,
// and the correction is recorded here rather than quietly deleted (Rule 41:
// inference is labelled, and a claim that turns out wrong is corrected where it
// was made).
//
// WHAT THAT GIVES, as a criterion — GROUND FIRST, CHECKPOINT SECOND, because
// each verb's own help keys on a different fact:
//
//  1. a LIVE ground   → `gopi worker --resume <task-id>`. Its help: "finish
//     THAT row's own ground (a CLONE when dev_repo is
//     declared) and PUBLISH it in the close-out". It requires
//     a GROUND — not a checkpoint — and it is the only face
//     that runs the close-out chain that RELEASES it.
//  2. no ground, but a checkpoint on disk
//     → `gopi session resume <task-id>`, which is precisely
//     the help's exception ("a row's raw log when no ground is
//     involved"): nothing is held, so nothing can be leaked.
//  3. neither, and the clone's OWN STATUS GATE admits the row
//     → `gopi task clone <task-id>`: a clean room that runs.
//     The gate is taskCloneStatusAdmits (task_clone.go) and it
//     keys on the STATUS, never on whether a run ever started —
//     measured: a never-started `failed` row is ADMITTED (5 of
//     5 sampled, `clone --dry-run` exit 0), a `pending` row is
//     refused by name.
//  4. neither, and the gate refuses the row
//     → `gopi task submit "<the work, re-briefed>"`: the only
//     remaining door, and the sentence says WHY (the status the
//     gate names), not a claim about run directories.
//
// So the state this file classifies is NOT the whole answer — it is the AVENUE
// half, the half that says whether a resume can continue the row AT ALL. The
// VERB is the other half, and it is decided two layers down by TaskRowNextVerb,
// from this state AND the ground — in ONE place, because when the two renderers
// each finished that second half themselves they finished it differently:
// `task list` bucketed by the checkpoint alone (never asking the ground) while
// `task show` asked the ground first, and on 54 of the operator's 233 counted
// rows they named opposite verbs for one row (2026-12-01, rows 01a23108 and
// 01a23136; the peer's independent 4x3 census reproduced the 52 + 2 split, the
// 19 rows correctly in `clone`, and the 2 correctly in the session face).
// "Two surfaces call the same classifier" was NOT enough: they called it with
// different premises, so the shared thing has to be the DECISION, not the
// input to it.
//
// WHAT THIS FILE IS, AND IS NOT. It is the CLASSIFIER, not a resume path:
// nothing here runs, resumes, releases or writes anything — it reads the row's
// run directory through the SAME resolvers `gopi session resume`'s own refusal
// uses (taskRunDir / taskRunResumeRawLog, Rules 13/14), so the rendered advice
// and the refusal it warns about can never measure different facts.
package tools

import (
	"os"
	"strings"

	"github.com/nickhuang99/gopi/internal/cliverbs"
	"github.com/nickhuang99/gopi/internal/devworkspace"
)

// The three states a row can be in with respect to "can a resume continue it".
// They are exported and spelled ONCE (Rule 1b/13/14): the renderers, the
// refusals and the tests all name these values, so a fourth state added later
// cannot be handled by one surface and missed by another.
const (
	// TaskRowResumeCheckpoint — a checkpoint file is on disk, so a resume can
	// continue this row (through whichever face its ground then selects).
	TaskRowResumeCheckpoint = "checkpoint-on-disk"
	// TaskRowResumeRanNoCheckpoint — the row RAN (its directory holds run logs)
	// but no checkpoint survives: there is nothing to continue, and the remedy
	// is a fresh attempt of the same work rather than a resume.
	TaskRowResumeRanNoCheckpoint = "ran-no-checkpoint"
	// TaskRowResumeNeverStarted — the row's run directory holds no run log at
	// all: no run of it ever began, so it is not interrupted, it is UNSTARTED.
	TaskRowResumeNeverStarted = "never-started"
)

// TaskRowResumeState classifies the row. The criterion is the CHECKPOINT, not
// the mere existence of the directory: measured on this host's ledger, 83 of
// the 233 counted rows HAVE a run directory while only 4 hold a checkpoint, so
// a directory test would call 79 unresumable rows resumable — the same class of
// error, one layer down.
//
// The checkpoint answer is taskRunResumeRawLog's, and the file is stat'd because
// that resolver deliberately returns a RECORDED path even when the file is gone
// (its own comment: fail fast instead of re-searching the tree). A resume cannot
// continue a path that is not there, so the presence test belongs here — it is
// the same stat cmd/agent's resolveResumeTarget performs before admitting a
// target, which is what keeps "what we recommend" and "what that verb accepts"
// the same predicate.
func TaskRowResumeState(taskID string) string {
	if TaskRowResumeCheckpointPath(taskID) != "" {
		return TaskRowResumeCheckpoint
	}
	if taskRunDirHoldsRuns(taskID) {
		return TaskRowResumeRanNoCheckpoint
	}
	return TaskRowResumeNeverStarted
}

// TaskRowResumeCheckpointPath answers "which FILE could a resume continue this
// row from?" — the checkpoint's own path, or "" when no checkpoint survives.
//
// It exists as a reader of its own because the STATE is not enough for a caller
// that must render WHERE the work survives (the resume-ground refusal does: a
// row whose ground is gone is a route only if the operator is told which file
// holds the work). One criterion, two answers — the state word and the address —
// from the SAME predicate, so a rendered path can never disagree with the
// `gopi task status` verdict that sent the reader looking (Rule 14).
func TaskRowResumeCheckpointPath(taskID string) string {
	raw := strings.TrimSpace(taskRunResumeRawLog(taskID))
	if raw == "" {
		return ""
	}
	// Stat'd on purpose: taskRunResumeRawLog deliberately returns a RECORDED path
	// even when the file is gone, and a resume cannot continue a path that is not
	// there (see the header of this file's state classifier).
	if fi, err := os.Stat(raw); err != nil || fi.IsDir() {
		return ""
	}
	return raw
}

// TaskRowResumeStateResumable reports whether a resume can continue this row AT
// ALL — i.e. whether a checkpoint survives. Whether that resume is the WORKER
// face or the SESSION face is a second question, decided by the ground: see this
// file's header. A caller that renders a verb must ask BOTH, or it will
// recommend a face that refuses the row it is printed on — which is the defect
// this file was written for.
func TaskRowResumeStateResumable(state string) bool {
	return state == TaskRowResumeCheckpoint
}

// TaskRowResumeStateRan reports whether the row RAN, whether or not a checkpoint
// survived. It separates the two states a resume cannot continue.
//
// IT DOES NOT DECIDE THE NEXT VERB, and the earlier version of this comment
// claimed it did — "a row that ran can be re-attempted from a clean room, while
// one that never started is refused by that verb" — which is the falsehood this
// row (01a23223) exists to remove. `taskCloneStatusAdmits` (task_clone.go) keys
// its refusals on the row's STATUS (pending/in_progress/claimed) and admits
// {completed, failed, verified} whatever the run directory holds; measured, a
// never-started `failed` row clone --dry-run exits 0. Whether a run ever began
// is a true and useful fact about the row's run directory (that is what this
// classifier reports) and it is NOT the clone's admission question.
//
// It is a DISJOINT predicate over the three states on purpose: a state that
// answered both "resumable" and "ran" would let a caller's switch fall through
// into advice for a row that is not in that state (caught by
// TestTaskRowResumeStateClassifiesTheThreeShapes).
func TaskRowResumeStateRan(state string) bool {
	return state == TaskRowResumeRanNoCheckpoint
}

// ── THE RESOLVER: (resume state, groundLive) → the ONE next verb ────────────
//
// WHY A SECOND LAYER (measured 2026-12-01, row 01a23136). The classifier above
// answers "can a resume continue this row AT ALL"; it does NOT answer "which
// verb should the operator be told". Each of the two renderers used to finish
// that second half ITSELF, in its own file, and they finished it DIFFERENTLY:
//
//	internal/tools/taskreissue.go       (the `gopi task list` note)
//	    bucketed by the checkpoint ALONE — it never asked whether a ground was
//	    live, so a row holding a ground was counted into the `worker --resume`
//	    bucket on the strength of a checkpoint it may not have had, and a row
//	    holding a checkpoint with no ground was counted into `worker --resume`
//	    too, a verb that cannot take it.
//	internal/tools/task_ground_advisory.go (`gopi task show`, "resume this row:")
//	    ground FIRST, checkpoint second — the correct order, and the order this
//	    resolver now owns for both faces.
//
// MEASURED on the operator's ledger the same day: of the 233 failed-needs-reissue
// rows, 2 held a checkpoint with NO live ground and 52 had run without a
// checkpoint while HOLDING a live ground — 54 rows (23.2%) for which the two
// faces named different verbs, and in the second group the note's answer
// (`task clone`, a clean room) leaves the row's ground standing while the row
// still needs it released. The row that made it visible is
// 01a16343-2b5d-7d11-8662-e6a03d85f4be: `task show` said `worker --resume`
// (its worktree is on disk), `task list` said `clone`.
//
// So the verdict is computed HERE, once, from the TWO facts — and the two
// renderers only render it (Rules 1b/13/14: one spelling of a decision, many
// readers).
const (
	// TaskRowNextVerbResumeRow — `gopi worker --resume <task-id>`: a LIVE
	// ground is what that face takes over, and it is the ONE face that runs the
	// close-out chain which RELEASES the worktree. It keys on the ground, not on
	// a checkpoint, so a ground-holding row goes here whether or not a
	// checkpoint survived.
	TaskRowNextVerbResumeRow = "resume-row"
	// TaskRowNextVerbResumeSession — `gopi session resume <task-id>`: no ground
	// to hand over, but a checkpoint is on disk. This is exactly the exception
	// `gopi session resume -h` names ("a row's raw log when no ground is
	// involved"): nothing is held, so nothing can be leaked.
	TaskRowNextVerbResumeSession = "resume-session"
	// TaskRowNextVerbClone — `gopi task clone <task-id>`: nothing here can be
	// resumed (no live ground, no checkpoint), and the clone's OWN STATUS GATE
	// admits this row, so a clean room that runs is the door.
	//
	// WHETHER THE ROW RAN IS NOT THE QUESTION (corrected 2026-12-01, row
	// 01a23223). This arm used to be reachable only from the ran-no-checkpoint
	// state, on the belief — written into the rendered advice — that "clone
	// refuses an unstarted row". MEASURED: it does not. `taskCloneStatusAdmits`
	// (task_clone.go) admits {completed, failed, verified} outright and keys its
	// refusals on the STATUS (pending/in_progress/claimed), never on whether a
	// run ever started; 5 of 5 sampled never-started `failed` rows were admitted
	// by `gopi task clone <id> --dry-run` (exit 0), and the reverse probe on a
	// pending row exits 1 with "is pending: it has not run yet". So this bucket
	// is decided by `taskCloneStatusAdmits` and by nothing else — the same
	// predicate the verb itself runs, which is what keeps the advice and the
	// refusal the same question (Rule 14).
	TaskRowNextVerbClone = "clone"
	// TaskRowNextVerbSubmit — `gopi task submit "<the work, re-briefed>"`:
	// nothing here can be resumed AND the clone's status gate REFUSES this row
	// (a pending/in_progress/claimed row — the statuses `taskCloneStatusAdmits`
	// names), so a fresh briefing is the only door. It is NOT the arm for a
	// never-started `failed` row: that one is admitted by the gate and belongs
	// in TaskRowNextVerbClone.
	TaskRowNextVerbSubmit = "submit"
)

// TaskRowNextVerb resolves the two facts — plus the row's OWN STATUS — to the
// ONE verb an operator should be told, in the order the verbs' own help
// requires: GROUND FIRST (it is what the row-holding face takes over and
// releases), CHECKPOINT SECOND, and for the remaining rows the CLONE'S OWN
// STATUS GATE, asked rather than assumed.
//
// WHY THE STATUS IS AN INPUT (measured 2026-12-01, row 01a23223). The third
// bucket used to be chosen by the state alone: a row that had never started was
// sent to `gopi task submit` with the reason, printed on BOTH surfaces, that
// "task clone refuses an unstarted row". That sentence is FALSE about the verb
// it names. `taskCloneStatusAdmits` (task_clone.go) admits completed/failed/
// verified unconditionally and refuses by STATUS — pending, in_progress,
// claimed — so a never-started `failed` row is admitted (measured: 5 of 5
// sampled rows, `gopi task clone <id> --dry-run` exit 0), while a pending row
// is refused by name ("it has not run yet"). "Never started" and "the clone
// refuses it" are two different predicates, and the 158 rows this note counted
// into `submit` were misinformed by conflating them.
//
// So the bucket is decided by ASKING the verb's gate — `taskCloneStatusAdmits`,
// the same function the CLI runs (Rule 14: one predicate, two readers) — and
// never by re-deriving "can this be cloned" here. A caller that passes no status
// gets the conservative answer (`submit`), because an unmeasured status is not
// an admitted one (Rule 15).
//
// A caller must pass ALL THREE facts. Passing a state without the ground is
// what the `task list` note did, and it is how one row came to be described by
// two mutually exclusive instructions (Rule 15: the wrong pick leaks a worktree
// and nothing says so).
func TaskRowNextVerb(state string, groundLive bool, status string) string {
	if groundLive {
		return TaskRowNextVerbResumeRow
	}
	switch state {
	case TaskRowResumeCheckpoint:
		return TaskRowNextVerbResumeSession
	}
	// THE CLONE BUCKET IS THE VERB'S OWN GATE, not a guess about "did it run".
	// `--confirm-cancelled` is deliberately NOT passed: a cancelled row is not
	// what these surfaces count, and admitting it here would recommend a verb
	// whose confirmation the operator has not given.
	if admits, _, _ := taskCloneStatusAdmits(status, false); admits {
		return TaskRowNextVerbClone
	}
	return TaskRowNextVerbSubmit
}

// TaskRowNextVerbAddress returns the copy-pasteable command for a verb — the
// SAME string both renderers print, so the two faces cannot render one verb's
// name beside another verb's spelling. An unknown verb returns "" (a caller
// that invented one renders nothing rather than a plausible-looking command).
func TaskRowNextVerbAddress(verb string) string {
	switch verb {
	case TaskRowNextVerbResumeRow:
		return cliverbs.ResumeTaskRowAddress
	case TaskRowNextVerbResumeSession:
		return cliverbs.ResumeSessionAddress
	case TaskRowNextVerbClone:
		return failedReissueCloneAddress
	case TaskRowNextVerbSubmit:
		return failedReissueSubmitAddress
	}
	return ""
}

// TaskRowGroundLive answers the FIRST of the resolver's two facts for a row that
// RECORDS a Ground/worktree: is that directory a live ground RIGHT NOW?
//
// IT ASKS THE ONE GROUND JUDGE, not `os.Stat`: devworkspace.ResolveGroundState
// is the same function `gopi worker --resume`'s own refusal calls, and it is the
// one that distinguishes a CLONE (alive while its own `.git` directory is
// intact) from a LINKED worktree (alive only while its repository still
// registers it). Measured 2026-10-19 (row 01a150b3): a path-existence test read
// a swept registration as "verified live" while the resume face read the same
// directory as gone — two judges, two verdicts, one directory.
//
// "" (the row records no ground at all) is NOT live, and it is not measured: a
// stat of the empty string would be an answer about nothing.
func TaskRowGroundLive(worktree string) bool {
	wt := strings.TrimSpace(worktree)
	if wt == "" {
		return false
	}
	return devworkspace.ResolveGroundState(wt).Alive
}
