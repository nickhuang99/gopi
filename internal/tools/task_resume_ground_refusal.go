package tools

// task_resume_ground_refusal.go — the STRUCTURED half of a resume ground
// refusal, so a caller can render "recorded path / model verdict / detail /
// repair" instead of parsing a sentence.
//
// WHY IT EXISTS (measured, `gopi session resume <task-id>` on a CLONE-channel
// row): the session face resolved the row's ground with the worktree-era
// reading (`TaskDeliverableWorktreeFor` + `os.Stat` + `os.Chdir`) and, when the
// directory was not there, printed ONE warning line and ran the whole session in
// the CALLER's cwd — from the main checkout that is a session whose commits
// land in the shared tree, with no owner, no branch and no rollback point
// (PROJECT.md Rule 37). The refusal text existed already (`gopi worker --resume`
// had it, through TaskResumeGroundForTask); what the session face lacked was a
// way to TELL the two kinds of answer apart and to render each field:
//
//	no-ground    the row records neither a worktree nor a branch: nothing was
//	             ever stamped, so there is no ground to be wrong about
//	ground-gone  the row RECORDS a ground (path and/or branch) and that ground
//	             is not usable now: swept, removed by hand, or never registered
//
// The two are different facts with different repairs, and rendering them the
// same way is the misattribution this file exists to prevent (Rule 15). The
// LIVENESS verdict itself is NOT decided here: it is `devworkspace.ResolveGroundState`'s
// (the ONE judge, Rules 13/14) and this type only carries its answer forward.

import (
	"errors"
	"fmt"

	"github.com/nickhuang99/gopi/internal/cliverbs"
	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/taskverbs"
)

// TaskResumeGroundRefusalKind names WHICH refusal a resume ground resolution
// produced. Two values, because the two have different repairs (Rule 1b: the
// renderers and the tests agree by sharing these spellings).
type TaskResumeGroundRefusalKind string

const (
	// TaskResumeGroundRefusalNoGround: the row exists and records NO ground.
	TaskResumeGroundRefusalNoGround TaskResumeGroundRefusalKind = "no-ground"
	// TaskResumeGroundRefusalGone: the row records a ground and the ground is
	// not usable (the one judge said so; its own Detail rides along).
	TaskResumeGroundRefusalGone TaskResumeGroundRefusalKind = "ground-gone"
	// TaskResumeGroundRefusalGoneResumable: the SAME unusable ground, except the
	// row's checkpoint is still on disk — so this refusal is a ROUTE, not a dead
	// end (epic: worker --resume must not dead-end on a reclaimed ground).
	//
	// WHY IT IS A THIRD KIND RATHER THAN A "gone" WITH AN EXTRA FIELD. The two
	// answers have DIFFERENT consequences and different repairs, and rendering
	// them alike is the misattribution this file exists to prevent (Rule 15):
	//
	//	ground-gone           nothing to continue from — the operator must decide
	//	                      (re-point the row's ground, or close the row out)
	//	ground-gone-resumable there IS work to continue; the row's OWN checkpoint
	//	                      continues it through the session face, with no
	//	                      ground involved and therefore nothing left to
	//	                      release (the exception `gopi session resume -h`
	//	                      names: "a row's raw log when no ground is involved")
	//
	// Measured need (this epic): the row's clone is reclaimed at close-out
	// (Rule 6a) while its checkpoint survives, `gopi task status` says
	// resumable=yes, and the resume face refused — pushing the operator onto
	// `gopi task update --status completed --force`, i.e. to declare that nobody
	// owes the work when in fact a checkpoint holds it.
	TaskResumeGroundRefusalGoneResumable TaskResumeGroundRefusalKind = "ground-gone-resumable"
)

// taskResumeGroundModelUnread is the model field's spelling when no directory
// was read at all (the branch axis records no path, so no model exists to
// report). It reuses the package's absence marker rather than minting a second
// one.
func taskResumeGroundModelUnread() string { return taskGroundKeyAbsent }

// TaskResumeGroundRefusal is the typed refusal of a resume-ground resolution.
//
// It EMBEDS its operator sentence (Error()) so every existing caller that only
// prints `err` is unchanged, and adds the fields a renderer needs to answer the
// operator's four questions without re-reading the ledger or git.
type TaskResumeGroundRefusal struct {
	// TaskID is the row the resolution was asked about.
	TaskID string
	// Kind is which of the three facts this refusal is (see the Kind values).
	Kind TaskResumeGroundRefusalKind
	// Path is the ground the ROW RECORDED ("" when the row recorded none).
	// It is the row's own value — not a resolved directory — because the
	// operator has to see what was written, including a stale spelling.
	Path string
	// Branch and Repo are the row's other two deliverable axes, rendered with
	// the package's absence marker rather than as blank fields.
	Branch string
	Repo   string
	// Model is the ONE judge's verdict on Path (devworkspace.GroundModel
	// spelling), or the absence marker when no directory was read.
	Model string
	// Detail is the judge's own evidence line — what was checked and found.
	Detail string
	// Checkpoint is the raw-log checkpoint the row still owns, when one is on
	// disk ("" for every kind except TaskResumeGroundRefusalGoneResumable). It is
	// carried as a FIELD rather than folded into Detail because a caller renders
	// it on its own line: "the work survives HERE" is the fact that turns the
	// refusal into a route.
	Checkpoint string
	// Repair is the command an operator can run to fix the state, if the state
	// is repairable; "" when the repair is a judgement (a row with no ground
	// has nothing to repair, only a decision to make).
	Repair string
	// Message is the operator sentence (Error()'s text).
	Message string
}

// Error makes the typed refusal usable anywhere an error is (`gopi worker
// --resume` prints it exactly as before this type existed).
func (r *TaskResumeGroundRefusal) Error() string {
	if r == nil {
		return ""
	}
	return r.Message
}

// TaskResumeGroundRefusalOf extracts the typed refusal from an error chain, so
// a caller renders the fields without a second resolution (and without matching
// on words). ok is false for every other error — an unreadable ledger, an
// unknown row — which are NOT ground refusals and must not be dressed as one
// (Rule 15).
func TaskResumeGroundRefusalOf(err error) (*TaskResumeGroundRefusal, bool) {
	var r *TaskResumeGroundRefusal
	if errors.As(err, &r) {
		return r, r != nil
	}
	return nil, false
}

// taskResumeGroundGoneRepair is the repair an operator can actually run for a
// ground that is gone WITH NOTHING TO CONTINUE: the ledger's view of what the row
// records (the path, the branch, the status), git's own list of what the repo
// registers, and the explicit escape hatch. Named (Rule 1b) because the refusal
// and its test agree on it.
const taskResumeGroundGoneRepairFmt = "gopi task show %s · git -C %s worktree list --porcelain · " +
	"to resume anyway in the CALLER's cwd (not recommended): %s=1 gopi session resume %s"

// taskResumeGroundGoneResumableRepairFmt is the repair for the shape that has
// WORK TO CONTINUE but no ground to run it in — the one this epic exists for.
//
// THE COMMAND IT NAMES MUST ACTUALLY RUN. The first draft of this line said
// `gopi session resume <id>`, and the intermediate suite caught the loop inside
// one round (TestResumeRefusesAGoneGroundThroughTheCLI): that face resolves the
// SAME recorded ground through the SAME judge and refuses for the SAME reason, so
// the operator would have been sent from one refusal to the other and back. The
// escape hatch is not decoration — it is the only way the session face runs
// without a ground, and therefore part of the address, not a footnote beside it.
//
// THREE facts, in the order the operator needs them:
//
//	① `gopi task show <id>`                        what the row records (the
//	                                                ledger's own account).
//	② GOPI_RESUME_ALLOW_MISSING_GROUND=1
//	   gopi session resume <id>                     the ONE command that runs
//	                                                here: the session face
//	                                                continues the checkpoint
//	                                                without a ground, and it
//	                                                creates nothing to release.
//	③ `gopi task update <id> --status completed`   how the row ends — through
//	                                                the ordinary status door,
//	                                                never the blind `--force`
//	                                                spelling the operator was
//	                                                driven to before this.
//
// Every verb spelling is taken from its owner (internal/cliverbs,
// internal/taskverbs) rather than typed here (Rules 1b/13/14): a rename on the
// dispatch side must not leave a dead command on an operator's screen.
const taskResumeGroundGoneResumableRepairFmt = "%s · %s=1 %s " +
	"(continues this row's checkpoint without a ground — the session face creates nothing, " +
	"so there is nothing left to release; the clone channel already reclaimed it) · " +
	"when the continued work is done (or you decide nobody owes it): %s"

// TaskResumeGroundGoneRefusal builds the `ground-gone` refusal for a row whose
// recorded ground the ONE judge called unusable.
func TaskResumeGroundGoneRefusal(taskID, path, branch, repo, model, detail string) *TaskResumeGroundRefusal {
	repoText := taskResumeGroundAxisText(repo)
	return &TaskResumeGroundRefusal{
		TaskID:  taskID,
		Kind:    TaskResumeGroundRefusalGone,
		Path:    path,
		Branch:  taskResumeGroundAxisText(branch),
		Repo:    repoText,
		Model:   model,
		Detail:  detail,
		Repair:  fmt.Sprintf(taskResumeGroundGoneRepairFmt, taskID, repoText, config.ResumeAllowMissingGroundEnv, taskID),
		Message: fmt.Sprintf(taskResumeGroundGoneMessageFmt, taskID, path, model, detail),
	}
}

// TaskResumeGroundNoGroundRefusal builds the `no-ground` refusal: the row
// carries no deliverable ground at all. Nothing is "gone" here, so the message
// does not claim a loss, and the repair is the operator's own decision (name a
// ground explicitly, or resume in the cwd they chose).
func TaskResumeGroundNoGroundRefusal(taskID, branch, repo string) *TaskResumeGroundRefusal {
	return &TaskResumeGroundRefusal{
		TaskID:  taskID,
		Kind:    TaskResumeGroundRefusalNoGround,
		Branch:  taskResumeGroundAxisText(branch),
		Repo:    taskResumeGroundAxisText(repo),
		Model:   taskResumeGroundModelUnread(),
		Detail:  "the row's deliverable records neither worktree nor branch",
		Message: fmt.Sprintf(taskResumeGroundNoGroundMessageFmt, taskID),
	}
}

// TaskResumeGroundGoneResumableRefusal builds the `ground-gone-resumable`
// refusal: the row's recorded ground is gone (a normal lifecycle event — Rule 6a
// reclaims a finished run's clone), and its CHECKPOINT is still on disk, so the
// work can be continued through the session face.
//
// IT IS STILL A REFUSAL — and deliberately so. This function is the answer of a
// WORKER-face resolution, and the worker face CANNOT do what this row needs: its
// whole contract is "take over the row's EXISTING ground and run the close-out
// chain that RELEASES it" (gopi worker --resume -h), and there is no ground to
// take over. What changes is only that the sentence is no longer a DEAD END: it
// names the face that CAN continue the row (the same one the ledger's own advice
// already names for this shape — TaskRowNextVerbResumeSession, so the refusal and
// `gopi task show` cannot recommend different verbs for one row), and it says
// what happens to the row afterwards.
//
// WHY IT MUST ANNOUNCE ITSELF (Rule 15). The alternative the operator was driven
// to before this existed — `gopi task update <id> --status completed --force` —
// records that nobody owes the work, on a row whose checkpoint holds it. A
// refusal that silently degraded instead would be the same lie in a quieter
// voice; so the sentence states, in order: WHAT the row records, WHAT the judge
// saw, WHY this face cannot run, WHERE the real door is, and WHAT the row looks
// like afterwards.
func TaskResumeGroundGoneResumableRefusal(taskID, path, branch, repo, model, detail, checkpoint string) *TaskResumeGroundRefusal {
	repoText := taskResumeGroundAxisText(repo)
	return &TaskResumeGroundRefusal{
		TaskID:     taskID,
		Kind:       TaskResumeGroundRefusalGoneResumable,
		Path:       path,
		Branch:     taskResumeGroundAxisText(branch),
		Repo:       repoText,
		Model:      model,
		Detail:     detail,
		Checkpoint: checkpoint,
		Repair: fmt.Sprintf(taskResumeGroundGoneResumableRepairFmt,
			cliverbs.Program+" "+cliverbs.Task+" "+taskverbs.Show+" "+taskID,
			config.ResumeAllowMissingGroundEnv,
			cliverbs.Program+" "+cliverbs.Session+" "+cliverbs.ResumeLeaf+" "+taskID,
			cliverbs.Program+" "+cliverbs.Task+" "+taskverbs.Update+" "+taskID+" "+
				cliverbs.TaskStatusFlag+" "+TaskStatusCompleted),
		Message: fmt.Sprintf(taskResumeGroundGoneResumableMessageFmt, taskID, path, model, detail, checkpoint),
	}
}

// The two operator sentences, kept byte-compatible with the wording the
// `gopi worker --resume` face already shipped (a refusal that changes its
// words for no reason sends a reader who greps for the old one nowhere).
const (
	taskResumeGroundNoGroundMessageFmt = "resume: row %s names no ground — its deliverable records neither " +
		"worktree nor branch, so there is nothing to resume where the work sits"
	taskResumeGroundGoneMessageFmt = "resume: row %s records worktree %s, which is NOT a live ground — " +
		"the ground is gone (model %s: %s); this mode never creates one"
	// taskResumeGroundGoneResumableMessageFmt is the SAME ground verdict with the
	// one fact that makes it actionable appended: the checkpoint that survives.
	// It is a separate sentence rather than a suffix so the reader who greps for
	// the dead-end wording finds only the shape that IS a dead end.
	taskResumeGroundGoneResumableMessageFmt = "resume: row %s records worktree %s, which is NOT a live ground — " +
		"the ground is gone (model %s: %s); BUT this row's checkpoint survives at %s, so the work is NOT lost — " +
		"this face cannot continue it (it takes over an existing ground and releases it, and there is none), " +
		"but a face that needs no ground CAN: the repair line names the exact command"
)
