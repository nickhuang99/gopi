package tools

// task_merge_local_delivery.go — CLASS ②'s MISSING HALF: the push of a
// `task/<id>` branch is not the delivery until somebody merges it.
//
// THE DEFECT THIS ANSWERS (epic 01a2291f, measured 2026-11-30 on HP's suyu).
// A purely local project (no remote, non-bare, its integration branch checked
// out, `receive.denyCurrentBranch` at git's default) cannot take a push of the
// integration branch, so the clone channel delivers the run's own branch
// instead (internal/devworkspace/delivery_destination.go's DeliveryShapeLocal —
// the right shape, and it is NOT reclassified here). What was missing is the
// other half: NOTHING on that machine merges the task branch afterwards. The
// measured result:
//
//	row 01a228f4 completed, elapsed 25m4s, report 6359 bytes — and
//	`git -C /home/user/work/suyu log --oneline -1 master` → 944d0fa (no work)
//	`git -C /home/user/work/suyu log --oneline -1 task/<id>` → the work
//
// That is a THIRD STATE and it is the one thing this epic forbids: the row says
// completed, the trunk did not move, and no channel said anything.
//
// WHAT THE FIX IS, AND WHAT IT IS NOT. It is NOT a second merge implementation:
// the landing goes through `TaskMerge` — the ONE engine, with its checkout,
// graveyard, ref-presence, archive-tag, CLI-contract, build, manifest and
// anchor gates, and its own `git merge` + `branch -d`. A hand-rolled
// `git merge` here would bypass the build gate (PROJECT.md Rule 12: a branch
// that does not compile must never land) and would be the second copy of a
// decision this repository already made once.
//
// The only thing this file adds around the engine is the MEASUREMENT the epic
// demands and the engine deliberately does not make: the integration branch's
// tip BEFORE and AFTER, compared, so "the row is completed" can never again be
// asserted by a leg whose trunk did not move. A landing that reports success
// without moving the tip is an ERROR here, not a pass — the same false-green
// `push accepted` was in 2026-11-04 (row 01a1a647).

import (
	"fmt"
	"strings"

	"github.com/nickhuang99/gopi/internal/devworkspace"
)

// LocalDeliveryLanding is what one class-② delivery's merge step MEASURED: the
// integration branch's tip on both sides of the landing, and the one outcome
// the merge engine reported for this branch.
//
// It is not a summary of intent — BeforeTip/AfterTip are read from the
// destination's own refs, so a caller can check `Landed` without trusting this
// package's prose.
type LocalDeliveryLanding struct {
	// Branch is the task branch this delivery pushed (`task/<id>`).
	Branch string
	// Integration is the destination's integration branch (`master`, or `main`
	// when that is what the repository carries).
	Integration string
	// DeliveredTip is the branch's tip as it stood when the merge was asked for.
	// It is captured BEFORE the engine runs because a clean landing PRUNES the
	// ref (`branch -d`), so afterwards the ref name no longer answers.
	DeliveredTip string
	// BeforeTip / AfterTip are the integration branch's tip on either side.
	BeforeTip string
	AfterTip  string
	// Action is the merge engine's own word for the branch (merged, deleted,
	// conflict, error, …) — never this file's paraphrase.
	Action string
	// Landed is THE criterion: the tip moved AND the delivered commit is now an
	// ancestor of it. Both halves are required — a tip that moved somewhere
	// unrelated is not this row's delivery.
	Landed bool
	// Detail is the engine's own per-branch sentence.
	Detail string
}

// LocalDeliveryLandingRemedyFmt is the NAMED remedy a refused landing carries
// (Rule 15: a refusal names what the reader does next, as a command that can be
// pasted as it stands). It is a const because the refusal text and the tests
// assert the same spelling (Rules 1/13).
const LocalDeliveryLandingRemedyFmt = "remedy: `git -C %s merge %s` — resolve what git reports, commit, then " +
	"`git -C %s branch -d %s` once the work is on %s"

// localDeliveryLandingNoMoveFmt is the THIRD STATE stated as the failure it is:
// the engine said the branch was decided and the integration branch did not
// move. It is its own sentence because no gate refused anything here — the
// measurement did.
const localDeliveryLandingNoMoveFmt = devworkspace.CloneChannelPrefix +
	"the merge engine reported %q for %s and the delivery point %s's %s DID NOT MOVE (%s before and after) " +
	"— a completed row whose trunk is unchanged is the third state this leg exists to forbid; " +
	"remedy: `git -C %s merge %s` then `git -C %s branch -d %s`"

// LandDeliveredTaskBranch merges the branch a class-② delivery pushed into the
// destination's own integration branch, through the ONE merge engine, and
// proves afterwards that the integration branch's tip actually advanced.
//
// It answers ONE question — "is this row's work on the destination's trunk
// now?" — and every way of answering "no" is a NAMED error carrying the remedy,
// because the caller turns that error into the row's failure reason. There is
// deliberately no boolean success-with-no-movement: that value IS the defect.
func LandDeliveredTaskBranch(repo, branch, integration string) (LocalDeliveryLanding, error) {
	repo = strings.TrimSpace(repo)
	branch = strings.TrimSpace(branch)
	if repo == "" {
		return LocalDeliveryLanding{}, fmt.Errorf(devworkspace.CloneChannelPrefix +
			"the local delivery cannot be landed: no delivery point repository was named")
	}
	if branch == "" {
		return LocalDeliveryLanding{}, fmt.Errorf(devworkspace.CloneChannelPrefix+
			"the local delivery in %s cannot be landed: the pushed branch was not named, so nothing "+
			"tells this leg which ref to merge", repo)
	}
	// THE TRUNK IS THE REPOSITORY'S OWN ANSWER, never a literal (Rule 13/14):
	// the same resolver TaskMerge's checkout guard uses, so the branch this leg
	// asks about and the branch the engine refuses to land off of cannot differ.
	if strings.TrimSpace(integration) == "" {
		integration = IntegrationBranchForRepo(repo)
	}
	integration = strings.TrimSpace(integration)

	verdict := LocalDeliveryLanding{Branch: branch, Integration: integration}
	before, err := taskMergeGit(repo, "rev-parse", refsHeadsPrefix+integration)
	if err != nil {
		return verdict, fmt.Errorf(devworkspace.CloneChannelPrefix+
			"the delivery point %s's %s could not be read before the landing (%w), so this run cannot "+
			"prove the trunk moved and will not claim the work landed", repo, integration, err)
	}
	verdict.BeforeTip = strings.TrimSpace(before)
	// THE DELIVERED COMMIT, READ WHILE THE REF STILL EXISTS: a clean landing
	// prunes the branch, and the post-landing ancestry question is asked about a
	// COMMIT, not about a name that no longer answers.
	delivered, err := taskMergeGit(repo, "rev-parse", refsHeadsPrefix+branch)
	if err != nil {
		return verdict, fmt.Errorf(devworkspace.CloneChannelPrefix+
			"the delivery point %s does not carry %s%s, so the branch this delivery reported pushing is not "+
			"there to merge (%w)", repo, refsHeadsPrefix, branch, err)
	}
	verdict.DeliveredTip = strings.TrimSpace(delivered)

	// THE ONE ENGINE, UNCHANGED. Submit=false on purpose: a delivery leg is not
	// the dispatcher, and a refused landing is reported to the ROW (its status
	// and its reason), not queued as a second row the operator never asked for.
	counts, err := TaskMerge(TaskMergeOptions{Repo: repo, MasterBranch: integration}, []string{branch}, false)
	if err != nil {
		return verdict, fmt.Errorf(devworkspace.CloneChannelPrefix+
			"the merge engine could not decide %s in %s (%w); %s",
			branch, repo, err, fmt.Sprintf(LocalDeliveryLandingRemedyFmt, repo, branch, repo, branch, integration))
	}
	outcome, ok := localDeliveryLandingOutcome(counts, branch)
	if !ok {
		return verdict, fmt.Errorf(devworkspace.CloneChannelPrefix+
			"the merge engine returned no outcome for %s in %s, so nothing confirms the work landed; %s",
			branch, repo, fmt.Sprintf(LocalDeliveryLandingRemedyFmt, repo, branch, repo, branch, integration))
	}
	verdict.Action = outcome.Action
	verdict.Detail = outcome.Detail

	after, aerr := taskMergeGit(repo, "rev-parse", refsHeadsPrefix+integration)
	verdict.AfterTip = strings.TrimSpace(after)
	if aerr != nil {
		return verdict, fmt.Errorf(devworkspace.CloneChannelPrefix+
			"the delivery point %s's %s could not be read after the landing (%w) although the engine reported %q; "+
			"%s", repo, integration, aerr, outcome.Action,
			fmt.Sprintf(LocalDeliveryLandingRemedyFmt, repo, branch, repo, branch, integration))
	}
	moved := verdict.BeforeTip != "" && verdict.AfterTip != "" && verdict.BeforeTip != verdict.AfterTip
	reaches := false
	if moved {
		// ANCESTRY, not object presence: `cat-file -e` is true for any commit the
		// store ever fetched, including one this trunk does not contain.
		if _, ancErr := taskMergeGit(repo, "merge-base", "--is-ancestor", verdict.DeliveredTip, verdict.AfterTip); ancErr == nil {
			reaches = true
		}
	}
	verdict.Landed = moved && reaches
	if verdict.Landed {
		return verdict, nil
	}
	// NOT LANDED. Two shapes, each named, both with the engine's own words
	// attached so a reader is not asked to trust this file's summary.
	remedy := fmt.Sprintf(LocalDeliveryLandingRemedyFmt, repo, branch, repo, branch, integration)
	if localDeliveryLandingSucceeded(outcome.Action) {
		return verdict, fmt.Errorf(localDeliveryLandingNoMoveFmt,
			outcome.Action, branch, repo, integration, verdict.BeforeTip, repo, branch, repo, branch)
	}
	return verdict, fmt.Errorf(devworkspace.CloneChannelPrefix+
		"the delivery point %s refused to land %s on its own %s: the merge engine reported %q (%s); %s",
		repo, branch, integration, outcome.Action, strings.TrimSpace(outcome.Detail), remedy)
}

// localDeliveryLandingOutcome picks THIS branch's row out of the engine's
// report. The engine preserves input order, but the lookup is by name: a caller
// that ever passes a wider candidate set must still get the answer about the
// branch it delivered.
func localDeliveryLandingOutcome(counts *TaskMergeCounts, branch string) (TaskMergeBranchOutcome, bool) {
	if counts == nil {
		return TaskMergeBranchOutcome{}, false
	}
	for _, o := range counts.Outcomes {
		if o.Branch == branch {
			return o, true
		}
	}
	return TaskMergeBranchOutcome{}, false
}

// localDeliveryLandingSucceeded reports whether the engine's action MEANS the
// branch is on the trunk — the actions after which a still tip that has not
// moved is this file's third-state error rather than a refusal.
func localDeliveryLandingSucceeded(action string) bool {
	switch action {
	case mergeActionMerged, mergeActionDeleted:
		return true
	}
	return false
}
