// internal/tools/task_resume_pointer.go — THE WRITE-SIDE HALF of
// task_row_resume_state.go: the sentence a FAILED row's `result:` line is
// allowed to print about how it can be recovered.
//
// THE DEFECT THIS FILE EXISTS FOR (measured on the operator's live ledger,
// 2026-12-01). Three writers append a recovery pointer to the task_events
// detail that `gopi task show` renders as its `result:` line:
//
//	internal/runend/runend.go:185          runend.RecoveryHint     (truncated run)
//	internal/agent/taskregister.go:132     autoTaskResumeHintFormat (FAILED row)
//	internal/agent/taskregister.go:151     autoTaskNotDeliveredFormat
//
// and every one of them decided the pointer from the STATUS ALONE — "is this
// row failed?" — never from "is there anything here to resume?". `failed` is a
// word somebody WROTE, not a measurement, so the sentence claimed a capability
// nothing had checked. Measured on the operator's ledger the same day: of the
// first 40 `failed` rows, 4 carry the pointer and ALL FOUR name a session
// directory that does not exist —
//
//	01a196bf-8cbb-7cd0-86e0-8248072af666
//	01a1964d-fa95-77fc-93db-0bd6f401de8e
//	01a1964b-bf4d-7686-9501-24440499221c
//	01a1963f-06d7-77c5-8779-856b4d491bbb
//
// and the recommended verb refuses exactly those rows, by name:
//
//	$ gopi session resume 01a196bf-8cbb-7cd0-86e0-8248072af666 >/tmp/rr1.txt 2>&1; echo $?
//	1
//	resume target "01a196bf-…" is task 01a196bf-…, and NO RUN OF IT EVER
//	STARTED — verdict never-started: its run directory
//	(/home/user/.gopi/sessions/01a196bf-…) is not on disk at all …
//
// So the advice and the verb it named measured different facts. This row
// (01a23248) is the third face of one recommendation defect — `task list`'s note
// (01a23108), `task show`'s advice (01a23136) and the clone/submit bucket
// (01a23223) were the first two — and it is the only face whose text is already
// IN the ledger, where changing the code does not change it.
//
// WHAT THIS FILE IS: the ONE place the question is answered, for all three
// writers, from the ONE classifier the resume refusal itself uses
// (TaskRowResumeState → taskRunResumeRawLog / taskRunDirHoldsRuns, Rules
// 13/14). Nothing here stats the filesystem a second time; nothing here decides
// a state (that is task_row_resume_state.go's job) or a verb (that is
// TaskRowNextVerb's). It resolves those two answers into the two things a
// caller can print: is a resume possible, and if not, WHY and WHERE NEXT.
//
// THE ASYMMETRY IS THE CONTRACT, and it is deliberate: when a resume IS
// possible the callers keep printing their EXISTING sentence byte for byte
// (99% of failed rows have a run directory; rewording them would churn an
// operator's eyes and every grep built on that line), and this file is only
// consulted for the branch that was never true. A fix that reworded the
// resumable branch would be the same defect wearing better manners — it would
// make an unchanged fact look changed.

package tools

import (
	"fmt"
	"strings"

	"github.com/nickhuang99/gopi/internal/cliverbs"
)

// The UNRECOVERABLE branch's vocabulary, spelled once (Rule 1b/13).
const (
	// taskResumePointerLeadIn opens the sentence. It states the fact in words
	// and carries NO COMMAND ADDRESS — not even the one being ruled out. The
	// measured reason is a grep, and it is the operator's own: the census that
	// found the four dead rows was `grep -rn 'recoverable: \`gopi session
	// resume'`. A sentence that names the verb inside its own negation stays
	// visible to that grep and to every reader scanning for "what do I run", so
	// the address appears on the RECOMMENDED branch only.
	//
	// "no session checkpoint to resume" and not "NOT recoverable", because the
	// two are different claims and only the first one is ours to make: what was
	// measured is the SESSION layer's checkpoint (TaskRowResumeState), while a
	// row may still be recoverable through the WORKER face, which takes over the
	// row's GROUND instead of replaying a checkpoint. When that ground is live,
	// TaskRowNextVerb says so and the address printed below is that face — so a
	// lead-in claiming "not recoverable" would contradict its own next step.
	taskResumePointerLeadIn = "no session checkpoint to resume: "

	// taskResumeGapNoRunDir is the reason for TaskRowResumeNeverStarted, in the
	// same words `gopi session resume`'s own never-started refusal uses ("NO
	// RUN OF IT EVER STARTED"). It names the ARROW OF ABSENCE precisely: the
	// run directory is missing, which is what a row that was registered and
	// never executed looks like (measured: 158 of 233 counted rows).
	taskResumeGapNoRunDir = "its run directory is not on disk at all — no run of this row ever started"

	// taskResumeGapNoCheckpoint is the reason for TaskRowResumeRanNoCheckpoint:
	// the row DID run, and the *.raw.log a resume replays is gone (pruned, or
	// the profile moved). It is a different remedy from the arm above and must
	// never be merged with it (measured: 71 of 233 counted rows).
	taskResumeGapNoCheckpoint = "its run directory holds no *.raw.log checkpoint — the row ran, and the context a resume would replay is gone"

	// taskResumePointerNextSep joins the reason to the way out. The way out is
	// TaskRowNextVerb's answer, rendered as a copy-pasteable command with THIS
	// row's id in it, so a reader never has to consult a second surface to learn
	// what to type.
	taskResumePointerVerdictOpen  = " (verdict "
	taskResumePointerVerdictClose = ")"
	taskResumePointerNextSep      = ". Next: `"
	taskResumePointerNextClose    = "`"

	// taskResumePointerUnknownState is what an unclassifiable row renders as the
	// verdict word — an absence stated, never a plausible-looking state (Rule
	// 15). TaskRowResumeState always answers one of its three states today; this
	// exists so a future fourth state cannot render as an empty parenthesis.
	taskResumePointerUnknownState = "unclassified"
)

// TaskResumePointer is the write side's whole answer about one row: can a
// resume continue it, and — when it cannot — why, and which door is left.
//
// It is a STRUCT rather than a pre-rendered string on purpose: the three
// writers embed the same facts in three different sentences (`FAILED — …`, a
// delivery sentence, an engine-truncation sentence), so the shared thing has to
// be the DECISION plus its clause, never one caller's line layout.
type TaskResumePointer struct {
	// TaskID is the row this answer is about.
	TaskID string
	// State is TaskRowResumeState's word (TaskRowResumeCheckpoint /
	// TaskRowResumeRanNoCheckpoint / TaskRowResumeNeverStarted).
	State string
	// Resumable is the one bit the callers branch on: true means a resume can
	// continue this row, so the caller prints its existing sentence unchanged.
	Resumable bool
	// Verb is TaskRowNextVerb's word for the non-resumable door (clone /
	// submit / resume-row / resume-session) — asked, never assumed, so the
	// advice and the verb's own gate cannot disagree (the 01a23223 defect).
	Verb string
	// Address is Verb rendered as a command a reader can paste, with this row's
	// id already substituted. "" when no verb could be resolved.
	Address string
	// Gap is the reason a resume is impossible, "" when it is possible.
	Gap string
}

// TaskResumePointerFor resolves one row. status is the status the caller is
// ABOUT to write (the three call sites all write `failed`), and it is an input
// only because TaskRowNextVerb asks the CLONE'S OWN STATUS GATE — the same
// predicate `gopi task clone` runs — rather than re-deriving "can this be
// cloned" here.
//
// A caller with no status to offer passes "" and gets the conservative answer
// (submit): an unmeasured status is not an admitted one (Rule 15).
func TaskResumePointerFor(taskID, status string) TaskResumePointer {
	p := TaskResumePointer{TaskID: taskIDNormalize(taskID)}
	if p.TaskID == "" {
		// No address, no measurement, no claim. The callers only ever pass a
		// row's own id, so this is a programming error surfaced as an absence
		// rather than a pointer to an empty command.
		return p
	}
	p.State = TaskRowResumeState(p.TaskID)
	p.Resumable = TaskRowResumeStateResumable(p.State)
	worktree, _ := TaskDeliverableWorktreeFor(p.TaskID)
	p.Verb = TaskRowNextVerb(p.State, TaskRowGroundLive(worktree), status)
	p.Address = taskResumePointerAddress(p.Verb, p.TaskID)
	if p.Resumable {
		return p
	}
	p.Gap = taskResumePointerGap(p.State)
	return p
}

// taskResumePointerGap names WHY this state cannot be resumed, in the state's
// own words. The switch is exhaustive over the classifier's vocabulary; a state
// this function does not know renders the absence of an answer instead of
// borrowing another state's reason (Rule 15).
func taskResumePointerGap(state string) string {
	switch state {
	case TaskRowResumeNeverStarted:
		return taskResumeGapNoRunDir
	case TaskRowResumeRanNoCheckpoint:
		return taskResumeGapNoCheckpoint
	}
	return ""
}

// taskResumePointerAddress renders the verb's command with this row's id in it.
// Every spelling comes from the vocabulary OWNERS (Rule 14): internal/cliverbs
// owns the worker/session faces and the placeholders, internal/taskverbs owns
// `task`'s leaves, and this package already builds the clone/submit addresses
// for the `task list` note (failedReissueCloneAddr / failedReissueSubmitAddr) —
// reused rather than re-typed, so a dispatch-side rename cannot leave a dead
// spelling on a line an operator pastes into a shell.
func taskResumePointerAddress(verb, taskID string) string {
	switch verb {
	case TaskRowNextVerbResumeRow:
		return cliverbs.Program + " " + cliverbs.Worker + " " + cliverbs.ResumeFlag + " " + taskID
	case TaskRowNextVerbResumeSession:
		return cliverbs.Program + " " + cliverbs.Session + " " + cliverbs.ResumeLeaf + " " + taskID
	case TaskRowNextVerbClone:
		return failedReissueCloneAddr + " " + taskID
	case TaskRowNextVerbSubmit:
		return failedReissueSubmitAddr + " " + failedReissueWorkOperand
	}
	return ""
}

// TaskResumePointerSentence is the UNRECOVERABLE clause, ready to embed — or ""
// when a resume IS possible, which is the signal for the caller to print its
// existing sentence unchanged.
//
// ONE function, three writers (Rule 14): internal/agent's two arms and
// cmd/agent's engine-truncation arm all call this, so the reason, the verdict
// word and the way out cannot drift between the sentences they lead into. The
// lead-in says which verb is ruled out rather than "this row is dead", because
// the row is not dead — it needs `task clone`, `task submit` or the worker face,
// and the address printed beside it is that verb ASKED from its own gate.
func TaskResumePointerSentence(taskID, status string) string {
	p := TaskResumePointerFor(taskID, status)
	if p.Resumable {
		return ""
	}
	verdict := p.State
	if verdict == "" {
		verdict = taskResumePointerUnknownState
	}
	sentence := taskResumePointerLeadIn + p.Gap + taskResumePointerVerdictOpen + verdict + taskResumePointerVerdictClose
	if p.Address != "" {
		sentence += taskResumePointerNextSep + p.Address + taskResumePointerNextClose
	}
	return sentence
}

// TaskResumePossible reports whether a resume can continue this row — the ONE
// bit a writer needs when it only wants to choose between its own two
// sentences and does not care why. It is the same call as
// TaskResumePointerFor(...).Resumable, exported under its own name so a caller
// cannot accidentally branch on a zero-value struct field.
func TaskResumePossible(taskID string) bool {
	return strings.TrimSpace(taskID) != "" && TaskRowResumeStateResumable(TaskRowResumeState(taskIDNormalize(taskID)))
}

// ── THE THIRD WRITER: the engine-truncation hint ───────────────────────────
//
// This text used to live in internal/runend as `Reason.RecoveryHint(taskID)`,
// and it was the second of the three writers above that decided the pointer
// from the status alone. It MOVED here rather than being reworded in place
// because internal/runend is a leaf (it imports "strings" and nothing else) and
// MUST stay one — it carries the truncation vocabulary that internal/tools
// imports — so the package that cannot reach TaskRowResumeState is the wrong
// package to decide "can this be resumed". Its one caller (the wrapper's
// writeback, cmd/agent/cli_tasks.go) already imports this package.
//
// NO ORPHAN IS LEFT BEHIND (Rule 43, checked before deleting): `git grep -n
// RecoveryHint` on the parent commit matched only the definition, this one call
// site (cmd/agent/cli_tasks.go:4580) and an unrelated
// `branchDeleteRecoveryHint` in this package; no test names it. The truncation
// VOCABULARY it was built from (Reason.Detail, TruncationMarker, TokenIn) stays
// where it was — only the advice moved.
const (
	// taskRunEndResumeHintFormat is the RESUMABLE branch, byte for byte the
	// sentence runend rendered before this move: a truncated run's row holds a
	// checkpoint, so a resume replays its context and that is worth telling an
	// operator who would otherwise start over.
	taskRunEndResumeHintFormat = " | engine-stopped before completion — recoverable: `gopi session resume %s` continues this run's context"

	// taskRunEndUnrecoverablePrefix is the SAME first clause ("the engine
	// stopped it") with the verdict flipped — the reader learns what happened
	// before learning what to do about it, and the two branches cannot be
	// mistaken for two different events.
	taskRunEndUnrecoverablePrefix = " | engine-stopped before completion — "
)

// RunEndRecoveryHint is what a truncated run's digest appends. For a row a
// resume can continue it returns the ORIGINAL sentence unchanged (byte for
// byte — the operator's greps and the ledger's existing rows keep reading the
// same words); for a row with no run directory or no checkpoint it returns the
// shared unrecoverable clause, which names the verb being ruled out, the reason
// and the door that is left.
//
// MEASURED WHY THIS BRANCH IS REACHABLE AT ALL (and not just belt-and-braces):
// a truncated run's row is the canonical resume candidate only if its *.raw.log
// survived. On this host raw logging can be OFF (`GOPI_RAW_LOG`, and the rows
// themselves say `raw_log: … (not found — raw log pruned or raw logging off)`),
// so a run that just spent hours and was cut by the wallclock cap can leave a
// row whose only evidence is the JSONL — no checkpoint, hence no resume.
// Telling that operator to run `gopi session resume` is the same dead pointer
// the four measured rows carry.
func RunEndRecoveryHint(taskID string) string {
	if p := TaskResumePointerFor(taskID, TaskStatusFailed); p.Resumable {
		return fmt.Sprintf(taskRunEndResumeHintFormat, taskID)
	}
	return taskRunEndUnrecoverablePrefix + TaskResumePointerSentence(taskID, TaskStatusFailed)
}
