// delivery_destination.go — WHICH REF this delivery pushes, decided by
// MEASURING the destination instead of assuming every project has a server.
//
// THE DEFECT THIS ANSWERS (epic 01a20a61, measured 2026-11-24). The clone
// channel assumed the only shape a project can have is "there is an external git
// server that accepts `HEAD:refs/heads/<integration>`". Two structural facts
// made that assumption invisible:
//
//	① `dev_repo` is a HOST-LEVEL single value (this host: peer1:/home/user/work/gopi,
//	  which is gopi's own repository) — one value for every project;
//	② the `repos` table carried NO per-repo clone source, NO per-repo delivery
//	  target (RepoConfig's fields are build / build_timeout_sec / worktree_root /
//	  archive_bury_override).
//
// So a row for a purely local project — a repository with NO remote at all, which
// is a NORMAL shape and not a defect — cloned, pulled and built, and only then
// learned that git refuses to push a checked-out branch into a non-bare working
// tree:
//
//	! [remote rejected]  HEAD -> master (branch is currently checked out)
//
// A pure local repository CAN deliver; just not in that one shape. Measured on
// /home/user/work/sudoku (no remote, master checked out, default
// receive.denyCurrentBranch):
//
//	$ git clone /home/user/work/sudoku x
//	$ git push x HEAD:refs/heads/delivery-probe
//	 * [new branch]  HEAD -> delivery-probe          ← accepted: a NEW ref
//	$ git push x HEAD:refs/heads/master
//	 ! [remote rejected] (branch is currently checked out)   ← only this is refused
//
// SO THERE ARE THREE CLASSES OF PROJECT, and the code must name all three
// rather than assume the first:
//
//	① SERVER — the project has a git server (a bare repository, a host
//	  configured to receive, a real forge). The delivery pushes the INTEGRATION
//	  branch, and the merge happens wherever the server's readers merge it.
//	  This is unchanged behaviour, byte for byte.
//	② LOCAL — the project has no server at all: a non-bare working tree that is
//	  checked out on the integration branch and whose configuration refuses a
//	  push to it. This is a NORMAL shape, not a defect, and it MUST be
//	  supported: the delivery pushes the run's own TASK branch
//	  (`refs/heads/task/<id>`), a NEW ref that git accepts, and the MERGE stays
//	  on this machine. The work is delivered — as a branch in the project's own
//	  repository, which is exactly where the operator of a local project wants
//	  it.
//	③ NO GIT AT ALL — a working directory that is not a repository. That is the
//	  PRE-EXISTING worktree channel; nothing here touches it.
//
// MOST PROJECTS MAY HAVE NO GIT SERVER: that is the sentence this file exists to
// put in the code, because the channel's old assumption was the opposite and
// nothing ever measured it.
//
// WHAT THIS IS NOT, and the red line is absolute: it is never a FALLBACK to
// another repository. A destination that cannot take the delivery is an ERROR
// that names the destination — never a quiet redirect to `dev_repo` or to any
// other project's checkout. That redirect is the defect rows 01a20059 /
// 01a200a0 / 01a20a3e were filed and repaired for: it puts a worker's commits in
// ANOTHER project's clone, both ends report green, and the work is gone.
package devworkspace

import (
	"context"
	"fmt"
	"strings"

	"github.com/nickhuang99/gopi/internal/config"
)

// The three shapes, named. Rule 1/13/14: these strings are compared and stored,
// so they carry meaning and are spelled once.
const (
	// DeliveryShapeServer is class ①: a destination that accepts the integration
	// branch, so the delivery pushes it (the pre-existing behaviour).
	DeliveryShapeServer = "server-integration"
	// DeliveryShapeLocal is class ②: a destination that refuses the integration
	// branch but accepts a new ref, so the delivery pushes the run's own task
	// branch and the merge stays local.
	DeliveryShapeLocal = "local-task-branch"
	// DeliveryShapeLocalIntegration is the FOURTH shape: an INDEPENDENT local
	// project — no remote, non-bare, its integration branch checked out, its work
	// tree clean, and no settings `repos` row sending its delivery ELSEWHERE (it
	// may well be declared: /home/user/work/suyu names ITSELF, and keying on
	// presence would have excluded the very project this shape exists for).
	// Nothing on this machine merges a `task/<id>` branch there, so class ② would
	// park the work on a ref no merge path consumes FOREVER (measured on
	// /home/user/work/suyu: master=944d0fa without FINDINGS,
	// task/findings-01=6316cd5 with it). Git refuses a PUSH of a checked-out
	// branch, so this shape lands the commit the one way a local destination
	// accepts it: fetch the ground's HEAD into the target and `merge --ff-only` —
	// no new ref, no config change.
	DeliveryShapeLocalIntegration = "local-integration"
	// DeliveryShapeNoGround is class ③: no git repository at all — the
	// pre-existing worktree channel's territory, named here only so a reader
	// sees the missing third class and knows nothing in this file claims it.
	DeliveryShapeNoGround = "no-git-worktree"
)

// DeliveryDestination is the measured answer to "which ref does THIS delivery
// push, and why".
type DeliveryDestination struct {
	// Ref is the destination branch NAME (never a full ref: the refspec is
	// built as `HEAD:refs/heads/<Ref>`, one spelling, one place).
	Ref string
	// Shape is one of the three class constants above.
	Shape string
	// Why is the sentence a reader gets: which destination, what was measured,
	// and where the merge therefore happens. It is recorded in the run's log and
	// in the row's landed detail, so an operator reading either knows the shape
	// without re-probing.
	Why string
	// Probe is the measurement this decision rests on. Its zero value means the
	// question was never asked, which the Why text always says (Rule 15).
	Probe PushTargetAcceptance
}

// TaskBranchNameFor is the run's own delivery ref under the local shape: git's
// task-branch namespace plus the row's id. It is built here rather than mirrored
// from internal/tools (that package imports this one, so the value cannot be
// imported back): the `task/` prefix is declared in taskBranchRefPrefix below and
// its agreement with internal/tools.TaskGroundBranchPrefix is asserted by
// TestDeliveryTaskBranchSharesTheGroundNamespace (internal/tools). The ID is
// SANITISED differently on purpose: this ref lives on the DESTINATION, where only
// git's own ref-name rules apply, so the id is used verbatim after git-unsafe
// characters are removed.
func TaskBranchNameFor(taskID string) string {
	stem := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return r
		case r == '-', r == '_', r == '.':
			return r
		}
		return -1
	}, strings.TrimSpace(taskID))
	if stem == "" {
		return ""
	}
	return taskBranchRefPrefix + stem
}

// ResolveDeclaredDelivery reads the per-repo delivery target for `repo` and
// returns BOTH the value and the source label, with the empty case stated.
//
// WHY THIS EXISTS AS A FUNCTION AND NOT AS THREE CALLS (Rule 13/14). A delivery
// Config is built at THREE sites — the run-time spawn leg
// (cmd/agent/devworkspace_channel.go), the run-time delivery fallback
// (internal/agent/clonedelivery.go) and the repair/retry leg
// (internal/tools/task_delivery_retry.go) — and a knob read at three sites drifts
// at three sites. Measured on this very change: the first version read the key
// only at the SPAWN leg, so a declared destination silently fell back to the
// clone source on the two legs that actually push (they rebuild the Config from
// the settings themselves). That is the "命中≠实现" shape — the key existed, the
// spawn leg honoured it, and the legs that deliver ignored it.
//
// The returned `target` is "" when the repo declares none (the normal case, and
// the caller's Config.Delivery stays empty so deliveryPoint() uses the clone
// source). A settings document that cannot be read is an ERROR, never "",
// because "" is a MEANING here ("deliver into the source repository") and a read
// failure must not be mistakable for it (Rule 15).
func ResolveDeclaredDelivery(repo string) (target string, source string, err error) {
	return config.DeliveryTargetFor(repo)
}

// taskBranchRefPrefix is the namespace a LOCAL delivery pushes into. It is the
// same `task/` namespace the ground's own branch uses (PROJECT.md Rule 6a), so an
// operator looking for a row's work on a destination looks in the one place a
// row's work is ever kept.
const taskBranchRefPrefix = "task/"

// DeliveryWhyTransientRefusalFmt is the sentence a run records when its delivery
// point refused the push for a TEMPORARY reason (a dirty checked-out tree under
// `updateInstead`) and the channel therefore KEPT the integration branch as its
// destination. Rule 1: the wording is compared by no code, but it is stored on
// the row and read by an operator, so it is spelled once here rather than
// re-typed at the one call site. Arity: the delivery point, the integration
// branch, the probe's measured note.
const DeliveryWhyTransientRefusalFmt = "the delivery point %s refuses a push of the integration " +
	"branch %s RIGHT NOW, but not by its own configuration — it sets `%s`=%q, which is what a " +
	"destination with a git server sets so that a push to its checked-out branch writes the working " +
	"tree; only that tree's present contents are in the way (%s). A dirty tree is a MOMENT, not a " +
	"shape, so this run keeps the integration branch as its destination and attempts the push as " +
	"declared: git's own refusal — which names the tree and the path — is the error to report, never " +
	"a redirection of the work to a ref no merge path consumes"

// ResolveDeliveryDestination decides which ref this delivery pushes, by asking
// the destination (ProbePushTargetAcceptance — the four questions) and nothing
// else. The decision, in the one order the measurement permits:
//
//	① the destination could not be asked at all → the SERVER shape is assumed
//	  and the Why says the question was not answered, so the run attempts the
//	  ordinary push and reports git's own refusal rather than inventing a
//	  destination. An unasked question never silently changes the shape.
//	② the destination accepts the integration branch → SERVER shape, unchanged.
//	③ the destination refuses it and a task branch can be named → LOCAL shape.
//	④ it refuses it and no task branch can be named (an unnamed row) → the
//	  SERVER shape is kept so git's own refusal is the error: refusing here with
//	  a channel-invented sentence would hide the destination's real answer.
func ResolveDeliveryDestination(ctx context.Context, devRepo, base, taskID string) DeliveryDestination {
	if strings.TrimSpace(base) == "" {
		base = DefaultBranch
	}
	probe := ProbePushTargetAcceptance(ctx, devRepo, base)
	if !probe.Probed {
		return DeliveryDestination{
			Ref:   base,
			Shape: DeliveryShapeServer,
			Probe: probe,
			Why: fmt.Sprintf(
				"the delivery point %s could not be asked, so this run assumes it takes the "+
					"integration branch %s and will report git's own refusal if it does not (%s)",
				devRepo, base, probe.Note),
		}
	}
	if !probe.RejectsPush {
		return DeliveryDestination{
			Ref:   base,
			Shape: DeliveryShapeServer,
			Probe: probe,
			Why: fmt.Sprintf("the delivery point %s takes the integration branch %s (%s)",
				devRepo, base, probe.Note),
		}
	}
	// A TRANSIENT REFUSAL IS NOT A SHAPE, IT IS A MOMENT (epic 01a20d35, measured
	// 2026-11-24). The destination's own configuration takes this push — it sets
	// `updateInstead`, which is exactly the setting a project with a git server
	// uses so a push to its checked-out branch writes the working tree — and only
	// that tree's present contents are in the way. The very same refspec lands
	// once the tree is clean, so re-classifying the project as "class ②, no git
	// server" would turn a temporary fact into a permanent one: it redirected the
	// deliveries of two completed rows (01a20cbe, 01a20d23) to `task/<id>`, a ref
	// no merge path consumes, while the integration branch never moved.
	//
	// So the SERVER shape is KEPT and the push is attempted as declared. What the
	// run then reports is GIT'S OWN refusal — a refusal that names the tree and
	// the path — rather than a channel-invented redirection to somewhere the work
	// would be invisible.
	if probe.RejectsPushTransiently {
		return DeliveryDestination{
			Ref:   base,
			Shape: DeliveryShapeServer,
			Probe: probe,
			Why: fmt.Sprintf(DeliveryWhyTransientRefusalFmt, devRepo, base,
				denyCurrentBranchKey, probe.DenyCurrentBranch, probe.Note),
		}
	}
	taskBranch := TaskBranchNameFor(taskID)
	// THE INDEPENDENT LOCAL PROJECT IS LANDED ON ITS OWN TRUNK (the fourth shape,
	// epic 01a228e3). Class ② answers "this destination cannot take the integration
	// branch"; for a project NOBODY merges, that answer parks the work on a ref no
	// merge path consumes — measured on /home/user/work/suyu, whose master never
	// moved while task/findings-01 carried the work. So before falling back, ask
	// the conditions the local-integration landing requires
	// (delivery_local_integration.go) and, when they all hold, address the
	// DESTINATION's own integration branch: it is moved by a fetch + `merge
	// --ff-only` in ITS repository, never by a push of a checked-out branch.
	verdict, verr := ResolveLocalIntegration(ctx, devRepo, probe, base)
	switch {
	case verr != nil:
		// An unreadable settings document is not "not declared": fall back to class
		// ② and NAME the failure, so the next reader knows the question was asked
		// and could not be answered (Rule 15).
		if taskBranch == "" {
			return DeliveryDestination{
				Ref:   base,
				Shape: DeliveryShapeServer,
				Probe: probe,
				Why: fmt.Sprintf(
					"the delivery point %s REFUSES the integration branch %s, the local-integration "+
						"question could not be answered (%v), and this row names no task branch to deliver "+
						"into instead, so the push is attempted as declared and git's own refusal is the "+
						"error (%s)", devRepo, base, verr, probe.Note),
			}
		}
		return DeliveryDestination{
			Ref:   taskBranch,
			Shape: DeliveryShapeLocal,
			Probe: probe,
			Why: fmt.Sprintf(
				"the delivery point %s is a PURE LOCAL repository: its own configuration can never accept a "+
					"push of the integration branch %s (%s), so this delivery pushes the run's own branch "+
					"`%s%s` — a NEW ref, which git accepts — and the MERGE stays on this machine.%s",
				devRepo, base, probe.Note, refsHeadsPrefix, taskBranch,
				fmt.Sprintf(deliveryLocalIntegrationFallbackFmt, devRepo, base,
					fmt.Sprintf("the local-integration question could not be answered (%v)", verr))),
		}
	case verdict.Eligible:
		return DeliveryDestination{
			Ref:   base,
			Shape: DeliveryShapeLocalIntegration,
			Probe: probe,
			Why: fmt.Sprintf(deliveryLocalIntegrationWhyFmt, devRepo, config.ReposSettingsKey, base,
				probe.Note, taskBranch, base, gitMergeVerb, gitMergeFFOnlyFlag,
				denyCurrentBranchKey, GitDenyCurrentBranchUpdateInstead, devRepo,
				verdict.HeadTip, describePorcelain(verdict.PorcelainBefore)),
		}
	default:
		// THE FALLBACK NAMES ITS OWN CAUSE (constraint 4): "its trunk was dirty for a
		// minute" must never be read as "this project has no trunk".
		if taskBranch == "" {
			return DeliveryDestination{
				Ref:   base,
				Shape: DeliveryShapeServer,
				Probe: probe,
				Why: fmt.Sprintf(
					"the delivery point %s REFUSES the integration branch %s and this row names no task "+
						"branch to deliver into instead, so the push is attempted as declared and git's own "+
						"refusal is the error (%s)%s",
					devRepo, base, probe.Note,
					fmt.Sprintf(deliveryLocalIntegrationFallbackFmt, devRepo, base, verdict.Reason)),
			}
		}
		return DeliveryDestination{
			Ref:   taskBranch,
			Shape: DeliveryShapeLocal,
			Probe: probe,
			Why: fmt.Sprintf(
				"the delivery point %s is a PURE LOCAL repository: its own configuration can never accept a "+
					"push of the integration branch %s (%s), so this delivery pushes the run's own branch "+
					"`%s%s` — a NEW ref, which git accepts — and the MERGE stays on this machine.%s",
				devRepo, base, probe.Note, refsHeadsPrefix, taskBranch,
				fmt.Sprintf(deliveryLocalIntegrationFallbackFmt, devRepo, base, verdict.Reason)),
		}
	}
}

// describePorcelain renders the destination's pre-delivery `git status
// --porcelain` as one clause a reader can check. Empty output means the tree was
// clean, which is what the landing's own before/after comparison will hold it to.
func describePorcelain(porcelain string) string {
	if strings.TrimSpace(porcelain) == "" {
		return "clean"
	}
	return fmt.Sprintf("untracked/other entries only, quoted as %q", strings.TrimSpace(porcelain))
}
