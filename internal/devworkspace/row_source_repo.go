package devworkspace

// row_source_repo.go — WHICH REPOSITORY DOES THIS ROW CLONE FROM (and therefore
// push to)?
//
// THE DEFECT (measured 2026-11-22, row 01a20059-fc11-75fe-aba6-49767b263f25).
// The channel opened a ground from `settings dev_repo` — this host declares
// `peer1:/home/user/work/gopi` — while that row's own `deliverable.repo` was
// `/home/user/work/sudoku`. Two repositories, nothing in common:
//
//	$ gopi task show 01a20059-…
//	deliverable.repo: /home/user/work/sudoku
//	deliverable.worktree: /home/user/workspace/01a20059-…
//	$ cd /home/user/workspace/01a20059-… && git remote -v && git log -1 --format='%s'
//	origin  peer1:/home/user/work/gopi (fetch)
//	origin  peer1:/home/user/work/gopi (push)
//	… fix(task): --result 是从属 flag，按名拒绝而不是静默丢弃
//
// So the ground carried the GOPI repository's code while the row was about a
// sudoku feature: the work the row asked for could not be written in the tree
// the row was given, and the delivery loop would have pushed that gopi clone's
// `master` onto the gopi server — a publish that has nothing to do with the
// row's deliverable.
//
// THE ANSWER, AND IT IS THE ORDER reposource ALREADY STATES (operator ruling
// 2026-10-23, internal/reposource): the row's own `deliverable.repo` comes
// FIRST — the row already says where it works — and the host's `dev_repo` is
// the FALLBACK, not an override. The channel's ground is that repository's
// clone, so "which repo does the row work in" and "which repo does this run
// clone from" are one question asked once (Rule 13/14: one resolver, and both
// the spawn leg and the delivery leg take the answer from HERE).
//
// THE THREE DECLINES AND THE ONE REFUSAL — and the difference between those words
// is the whole shape of this function (Rule 15: a refusal names its own cause, and
// "I could not use your declaration" is not the same finding as "your declaration
// cannot be honoured").
//
// A DECLINE says the row told this run nothing usable ABOUT WHERE, so the host's
// dev_repo decides instead. Three of them:
//
//   - it is empty — the row names no repository at all;
//   - it is a DIRECT CHILD of the workspace root — that is a run's own clone,
//     and the channel's clones are reclaimed when their push lands, so cloning
//     one is cloning a directory that may already be gone (the dead-path family,
//     epic 01a15629). A project NESTED deeper under the root (e.g.
//     <root>/<org>/<repo>) is NOT a channel clone — the channel only ever makes
//     <root>/<task-id> — and must keep its own repository. The provenance of a
//     real clone is a different question and it already has an owner
//     (`TraceToSource`, used by the build lookup);
//   - nothing usable is on it — missing, or not a git work tree
//     (`RepoPathReadable`, the same probe the build lookup uses).
//
// A REFUSAL says the row DID name where its work must land — a real git work tree
// — and that destination cannot receive the push this run ends with. There is no
// correct clone source then, and `Refuse` is set instead of an arm: substituting
// dev_repo would ground the run on a repository holding none of the code the row
// is about, which measured out as four rows closing `completed` with their product
// in the wrong checkout (01a20059-6103 / -b318 / -d6c4 / -fc11). The caller turns
// it into an error at claim time.
//
// WHAT IT COSTS NOW, stated because the previous version of this paragraph said
// the opposite: the resolver used to be a stat plus a string comparison, and it is
// no longer. When the row's repo passes the readability test it asks the ONE
// acceptance probe (`ProbePushTargetAcceptance`), which runs three or four bounded
// git queries against that repository — the same queries the clone channel
// already ran at dispatch time on the resolved source, so the run pays them once
// here instead of once later. A row whose repository is missing, inside the
// workspace root, or not a work tree pays nothing extra at all (every such arm
// returns before the probe), and an unanswerable probe REFUSES rather than passing
// (unknown is not a yes).

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/nickhuang99/gopi/internal/config"
)

const (
	// CloneSourceArmRowRepo / CloneSourceArmDevRepo are the two arms' NAMES, and
	// the narration prints them: a decision is never anonymous (Rule 15's
	// positive half).
	CloneSourceArmRowRepo = "the row's deliverable.repo"
	CloneSourceArmDevRepo = config.DevRepoSettingsKey

	// CloneSourceArmRemoteRowRepo is the NARRATION name for a remote rowRepo
	// (`peer1:/path`, `ssh://host/path`) that decides the clone source without a
	// local stat. It is still the ROW's repo deciding — a distinct name only so
	// a reader of the log can tell the remote arm from a local work tree (the
	// local arm ran the push-acceptance probe; the remote one is probed at
	// dispatch, and the two must not be confused).
	CloneSourceArmRemoteRowRepo = "the row's remote deliverable.repo"

	// CloneSourceDeclinedEmpty / …InsideRoot / …Unreadable are the reasons the
	// row's repo does not decide, spelled once so the narration and the test
	// cannot drift apart (Rule 1b).
	CloneSourceDeclinedEmpty      = "the row names no repository"
	CloneSourceDeclinedInsideRoot = "it is a DIRECT child of the workspace root — the channel's own reclaimable clone lives there"
	CloneSourceDeclinedUnreadable = "nothing usable is on it (%s)"

	// CloneSourceDeclinedSameRepo is the reason a row repo that is the HOST'S
	// DECLARED repository — the same directory, spelled as a local path — does not
	// decide. Arity: the settings key, the declared dev_repo.
	CloneSourceDeclinedSameRepo = "it is the SAME repository this host declares as %s=%q, spelled as a local " +
		"path — the declaration must decide the clone AND the delivery, or the push advances this machine's " +
		"checkout while the declared delivery point stays behind"

	// CloneSourceContractRefusedPush / …Unprobed are the TWO reasons a DECLARED
	// delivery contract is refused rather than quietly replaced. They are not
	// "declines": a decline means "the row told me nothing, so I fall back", and
	// that is the wrong verb here — the row DID tell this run where its work must
	// land.
	//
	// THE CRITERION IS NOT SPELLED HERE ANY MORE (epic 01a20aae, 2026-11-24).
	// This file used to ask `ProbePushTargetAcceptance` itself and turn
	// `RejectsPush` into a refusal — a SECOND criterion beside the delivery leg's
	// `ResolveDeliveryDestination`, and the two disagreed about the very
	// repository the run was about: the delivery leg measured class ②
	// ("push the run's own task branch") while this file measured "refuse", so
	// the row died at claim time with zero product (01a20aac-d201, whose own
	// `deliverable.repo` was /home/user/work/sudoku). The two sentences below are
	// therefore rendered FROM the delivery resolver's verdict, and the shapes they
	// still refuse are exactly the ones NO ref can be delivered through.
	//
	// Arity of the first: the delivery resolver's Why sentence.
	CloneSourceContractRefusedPush = "the delivery destination refuses even this run's own task branch (%s)"
	// Arity of the second: the delivery resolver's Why sentence.
	CloneSourceContractUnprobed = "the delivery destination could not be asked whether it would take any ref " +
		"(%s), and an unasked question is not a pass"

	// CloneSourceRefusalFmt is the ONE sentence a refused row carries. It names
	// the contract, the measured cause, the ONE destination that is still a
	// possible fallback (the host's dev_repo) and refuses to take it, plus both
	// repairs — because a refusal that does not say how to stop refusing is a
	// dead end, and a reader would "fix" it by re-running until it passed.
	// Arity: the row's repo, the cause, the settings key, the declared dev_repo,
	// the repair sentence.
	CloneSourceRefusalFmt = "the row's deliverable.repo %q is the delivery contract for this run and it " +
		"cannot be honoured — %s. This run will NOT clone %s=%q instead: a ground cloned from another " +
		"repository holds none of the code this row was asked to write, and the work would then be reported " +
		"delivered while sitting in the wrong checkout. Two ways to clear it: %s"

	// CloneSourceRefusedLineFmt is the line the refused run's own log carries. It
	// is NOT the error text (that is RefuseReason, which a caller returns): this
	// one is what a reader of the log sees beside the claim, and it says the same
	// cause in one line.
	// Arity: the row's repo, the cause.
	CloneSourceRefusedLineFmt = CloneSourceLinePrefix + "REFUSED — %q is this row's deliverable.repo and it " +
		"cannot be honoured: %s"

	// CloneSourceRepairAcceptFmt / CloneSourceRepairRedeclare are the two repairs,
	// spelled once each so the test can require BOTH (a message that offers one
	// way out sends half its readers to the wrong one). They now describe what is
	// left after the LOCAL shape stopped being a refusal: an UNASKABLE destination,
	// and a destination that refuses even a NEW ref.
	// Arity of the first: the settings key, the value, the value.
	CloneSourceRepairAcceptFmt = "make that repository able to receive the push — `%s = %s` in its own " +
		"configuration AND a working tree there with no tracked changes (an `%s` write is refused on a " +
		"dirty tree, measured 2026-11-24; an untracked file does not block it)"
	CloneSourceRepairRedeclare = "or point the row's deliverable.repo at a destination that accepts it " +
		"(a bare repository, or one with another branch checked out) and submit the row again"

	// CloneSourceLinePrefix opens every clone-source narration line, so a caller
	// (and a test) can recognise the line without copying the format's wording.
	CloneSourceLinePrefix = "clone source: "

	// CloneSourceRowWinsFmt reports the FIRST arm: the row's repository decided
	// the clone source, and the host's declaration does not apply.
	// Arity: the repo, the arm name, the workspace root, the settings key, the
	// declared dev_repo.
	CloneSourceRowWinsFmt = CloneSourceLinePrefix + "%q (from %s — it is a git work tree that is not a direct child " +
		"of the workspace root %q and can receive this run's push, so %s=%q does not decide this run)"

	// CloneSourceRowWinsLocalFmt reports THE LOCAL SHAPE as a WIN rather than a
	// refusal (epic 01a20aae, measured 2026-11-24). A pure local project — a
	// non-bare work tree with the integration branch checked out and
	// `receive.denyCurrentBranch` at git's default — refuses a push of the
	// INTEGRATION branch and accepts a push of a NEW ref. That is class ②, a
	// normal shape: the run clones from it (reading objects is never refused) and
	// the delivery pushes its own `task/<id>` branch into it, with the merge
	// staying on this machine. Refusing to clone here was the defect: the SAME
	// repository was judged "deliverable" by the delivery leg and "uncloneable" by
	// this one, at the same instant, and the row died at claim time with zero
	// product (row 01a20aac-d201).
	// Arity: the repo, the arm name, the shape, the delivery ref, the base branch.
	CloneSourceRowWinsLocalFmt = CloneSourceLinePrefix + "%q (from %s — it is a git work tree that is not a direct child of the " +
		"workspace root and refuses a push of %s but ACCEPTS this run's own new ref, so the delivery is measured as %s and " +
		"pushes %s%s; the merge stays on this machine)"

	// CloneSourceRemoteRowWinsFmt reports the REMOTE arm: the row named a
	// transport delivery point, cloned as-is, with dev_repo explicitly not
	// deciding. Arity: the repo, the arm name, the settings key, dev_repo.
	CloneSourceRemoteRowWinsFmt = CloneSourceLinePrefix + "%q (from %s — a remote delivery point, cloned as-is; " +
		"%s=%q does not decide this run)"

	// CloneSourceDevWinsFmt reports the FALLBACK, and says WHY the row's repo
	// did not decide — a fallback nobody can attribute is a silent switch.
	// Arity: the repo, the arm name, the row's repo, the decline reason.
	CloneSourceDevWinsFmt = CloneSourceLinePrefix + "%q (from %s — the row's deliverable.repo %q did not decide: %s)"
)

// CloneSource is what ONE run clones from and delivers to.
type CloneSource struct {
	// Repo is the value to hand to Config.DevRepo: the clone origin, and — for
	// the clone channel — the destination its push moves.
	Repo string
	// Arm is CloneSourceArmRowRepo or CloneSourceArmDevRepo.
	Arm string
	// Note is the ONE narration line, already rendered (empty when the row named
	// no repository at all: there is nothing to explain).
	Note string
	// Refuse is the THIRD verdict beside the two arms: the row declared a
	// delivery contract (a `deliverable.repo` that IS a git work tree) and that
	// contract cannot be honoured, so there is no correct repository to clone.
	//
	// It is NOT "fall back with a warning". A warning is read by nobody at the
	// moment it matters, and the four measured rows that paid for this
	// (01a20059-6103 / -b318 / -d6c4 / -fc11) each ended `completed` with their
	// product in the wrong checkout — the loud failure a refused push gives is
	// strictly better than a quiet one that loses the work.
	Refuse bool
	// RefuseReason is the rendered sentence a caller returns as its error, so the
	// cause is never re-derived at a call site (Rule 14). Repo stays the
	// MEASURED-but-unusable destination on this path, so a caller that logs it
	// before refusing names the real one rather than the fallback.
	RefuseReason string
	// Shape and DeliveryRef are the DELIVERY LEG'S verdict, passed through so a
	// caller prints one shape rather than measuring a second time
	// (ResolveDeliveryDestination's DeliveryShape* — Rule 13/14). They are filled
	// for the local row-repo arm and for both refusals; Shape is empty on the
	// dev_repo arm (that repository's shape is measured by the delivery leg when
	// the run reaches it, and guessing it here would be a second criterion).
	Shape       string
	DeliveryRef string
}

// ResolveCloneSource answers "which repository does THIS row clone from?".
//
// The order is reposource's: the row's deliverable.repo when it is a usable work
// tree of its own THAT CAN RECEIVE THIS RUN'S PUSH, else the host's dev_repo.
// `root` is the workspace root the channel materialises clones under — a path
// is "the channel's own clone" only when it is a DIRECT child (<root>/<task-id>),
// never any deeper; a nested project under the root stays "a repository the row
// works in".
//
// A REMOTE rowRepo (`peer1:/path`, `ssh://host/path`) is a first-class third
// verdict beside the two arms: it decides the clone source as-is, because a
// local RepoPathReadable would decline it for "not a work tree on THIS host" and
// fall back to dev_repo — cloning the wrong repository. Its push-acceptance is
// asked at dispatch by ProbePushTargetAcceptance, not by a stat here.
//
// THE QUESTION THIS FUNCTION WAS MISSING (measured 2026-11-24, run 01a20a33-…,
// filed as 01a20a3e): being readable is not the same as being able to RECEIVE what
// the run ends with. The row-repo arm used to win on `RepoPathReadable` alone, so
// a row whose `deliverable.repo` defaulted to the submitter's cwd — on this host
// `/home/user/work/gopi`, a non-bare tree with `master` checked out and
// `receive.denyCurrentBranch` unset — was cloned from there and pushed straight
// back into it:
//
//	! [remote rejected]  HEAD -> master (branch is currently checked out)
//
// Every step of the work was done (commit, build, tests, clean tree) and the row
// was recorded `failed`.
//
// AND THE FIRST ANSWER TO THAT WAS WRONG (epic 01a20aae, measured 2026-11-24). It
// made this function refuse whenever `ProbePushTargetAcceptance` said
// `RejectsPush` — a SECOND criterion beside the delivery leg's
// `ResolveDeliveryDestination`, and the two then disagreed about one repository at
// one instant: the delivery leg measured class ② ("this project has no git server,
// so push the run's own task branch — a NEW ref git accepts"), this function
// measured "refuse", and row 01a20aac-d201 died at claim time with ZERO product.
// Refusing to clone a pure local project was never necessary: reading a
// repository's objects is never refused, and its deliverability is a question the
// delivery leg already answers by name.
//
// SO THIS FUNCTION ASKS THE DELIVERY LEG'S QUESTION (Rule 13/14 — ONE criterion,
// never a fourth). `taskID` is REQUIRED for that: it is the row's own delivery ref
// under the local shape (`task/<id>`, TaskBranchNameFor). Three verdicts, and the
// third is the only one left after class ② became a WIN:
//
//   - `Shape == local-task-branch` → the row's repo DECIDES and nothing is
//     refused. The delivery pushes `refs/heads/task/<id>` into it and the merge
//     stays on this machine.
//   - the destination could not be asked (`!Probe.Probed`) → REFUSE (an unasked
//     question is not a pass).
//   - it refuses the integration branch STRUCTURALLY (`Probe.RejectsPushStructurally`
//     — the destination's own configuration can never take this push) and the
//     resolver could not name a task branch (an unnamed row) → REFUSE.
//
// WHAT DOES NOT REFUSE, and the distinction is the point (epic 01a20d35): a
// destination that refuses only TRANSIENTLY — `updateInstead` with a dirty
// checked-out tree (`Probe.RejectsPushTransiently`) — is a destination that takes
// this push as soon as its tree is clean. Reading that momentary fact as "this
// project has no git server" is what sent two completed rows' work to a `task/<id>`
// ref no merge path consumes, so it must not refuse here either: the resolver
// keeps the SERVER shape for it and the run attempts the integration branch.
//
// A refusal is still never a fallback: cloning the host's dev_repo grounds the run
// on a repository holding none of the code the row is about, and the measured cost
// of that is four rows closing `completed` with their product in the wrong
// checkout (01a20059-6103 / -b318 / -d6c4 / -fc11).
func ResolveCloneSource(rowRepo, root, devRepo, taskID string) CloneSource {
	rowRepo, root, devRepo = strings.TrimSpace(rowRepo), strings.TrimSpace(root), strings.TrimSpace(devRepo)
	declined := ""
	// THE SAME REPOSITORY, SPELLED AS A LOCAL PATH, MUST NOT TAKE THE DELIVERY
	// (measured 2026-11-30, row 01a2294b). A share of rows default their
	// `deliverable.repo` to the submitter's cwd, and on this host that cwd IS the
	// ground the channel opens clones from (`/home/user/work/gopi`). The row-repo
	// arm then won on `RepoPathReadable` — it was the same directory under another
	// spelling — and the delivery pushed into this machine's own checkout:
	//
	//	clone-channel: attempt 1/3: push accepted          ← refs/heads/master, HERE
	//	  while the declared `peer1:/home/user/work/gopi` stayed two commits behind,
	//	  and Rule 12's post-merge rebuild reads THAT master.
	//
	// The two declarations name one repository over two transports, and the host's
	// declaration is the one that describes where the work must LAND (that is what
	// declaring a dev_repo means). So the row's local spelling declines, and the
	// arms below decide on the declared value.
	//
	// WHAT THIS IS NOT: it is not "prefer dev_repo over the row". A row that names
	// ANOTHER local project keeps that project (class ②/④ — epic 01a20aae /
	// 01a228e3), and the comparison is a resolved-path identity, never a string
	// match: two distinct projects that merely share a path spelling on two hosts
	// are two projects.
	switch {
	case rowRepo == "":
		declined = CloneSourceDeclinedEmpty
	case root != "" && root != "." && filepath.Clean(root) != string(filepath.Separator) &&
		filepath.Dir(rowRepo) == filepath.Clean(root):
		declined = CloneSourceDeclinedInsideRoot
	case SameRepositoryPath(rowRepo, devRepo):
		declined = fmt.Sprintf(CloneSourceDeclinedSameRepo, config.DevRepoSettingsKey, devRepo)
	case IsRemoteRepoSpec(rowRepo):
		// A transport delivery point is a first-class clone source. `git clone`
		// understands `peer1:/path` and `ssh://host/path` directly; a local
		// RepoPathReadable/probe would decline them for "not a work tree on THIS
		// host" and fall back to dev_repo — cloning the wrong repository. The
		// destination's push-acceptance is asked separately at dispatch
		// (ProbePushTargetAcceptance), not by a submit-time stat here.
		return CloneSource{Repo: rowRepo, Arm: CloneSourceArmRemoteRowRepo, Note: fmt.Sprintf(
			CloneSourceRemoteRowWinsFmt, rowRepo, CloneSourceArmRemoteRowRepo, config.DevRepoSettingsKey, devRepo)}
	default:
		readable, why := RepoPathReadable(rowRepo)
		if readable {
			// THE CRITERION IS THE DELIVERY LEG'S, NOT A SECOND ONE (epic
			// 01a20aae, measured 2026-11-24). This file used to ask
			// `ProbePushTargetAcceptance` itself and turn `RejectsPush` into a
			// refusal. That was a SECOND criterion beside
			// `ResolveDeliveryDestination` — and the two disagreed about the very
			// repository a run was about: the delivery leg measured class ②
			// (a pure local project → push the run's own `task/<id>`, deliverable)
			// while this file measured "refuse", so row 01a20aac-d201 died at
			// claim time with zero product. Its own `deliverable.repo` was
			// /home/user/work/sudoku — the defect killed the row that was filed to
			// repair it.
			//
			// SO THE QUESTION THIS FUNCTION ASKS IS THE ONE THAT MATTERS, and it
			// is asked ONCE, by the ONE resolver (Rule 13/14): "which ref would
			// this run's delivery push into that repository, and can it be
			// delivered at all?" A NEW ref is a delivery (git accepts it into a
			// non-bare tree whose checked-out branch refuses the integration
			// branch); NO ref is a refusal.
			//
			// WHAT STILL REFUSES, and it is the residue after class ② became a
			// WIN rather than a refusal: a destination that could not be asked
			// (`!Probed` — unknown is never a yes, Rule 15), and a destination
			// that refuses even the run's own new task branch (`RejectsPush` with
			// no task branch to name — the taskID-less row). Cloning the host's
			// dev_repo instead of either is still forbidden, for the reason the
			// four rows 01a20059-6103 / -b318 / -d6c4 / -fc11 paid for.
			dest := ResolveDeliveryDestination(context.Background(), rowRepo, DefaultBranch, taskID)
			// BOTH DELIVERABLE SHAPES ARE WINS (epic 01a228e3): class ② pushes the
			// run's own new ref, and class ④ lands the commit on the independent
			// project's OWN integration branch. Reading only the first as "a win"
			// would refuse exactly the projects the fourth shape exists to serve.
			if dest.Shape == DeliveryShapeLocal || dest.Shape == DeliveryShapeLocalIntegration {
				return CloneSource{
					Repo:         rowRepo,
					Arm:          CloneSourceArmRowRepo,
					Shape:        dest.Shape,
					DeliveryRef:  dest.Ref,
					Refuse:       false,
					RefuseReason: "",
					Note: fmt.Sprintf(CloneSourceRowWinsLocalFmt, rowRepo, CloneSourceArmRowRepo,
						DefaultBranch, dest.Shape, refsHeadsPrefix, dest.Ref),
				}
			}
			if !dest.Probe.Probed {
				return CloneSource{
					Repo:         rowRepo,
					Arm:          CloneSourceArmRowRepo,
					Shape:        dest.Shape,
					DeliveryRef:  dest.Ref,
					Refuse:       true,
					RefuseReason: refuseContract(rowRepo, fmt.Sprintf(CloneSourceContractUnprobed, dest.Why), devRepo),
					Note:         fmt.Sprintf(CloneSourceRefusedLineFmt, rowRepo, dest.Why),
				}
			}
			if dest.Probe.RejectsPushStructurally {
				return CloneSource{
					Repo:         rowRepo,
					Arm:          CloneSourceArmRowRepo,
					Shape:        dest.Shape,
					DeliveryRef:  dest.Ref,
					Refuse:       true,
					RefuseReason: refuseContract(rowRepo, fmt.Sprintf(CloneSourceContractRefusedPush, dest.Why), devRepo),
					Note:         fmt.Sprintf(CloneSourceRefusedLineFmt, rowRepo, dest.Why),
				}
			}
			return CloneSource{Repo: rowRepo, Arm: CloneSourceArmRowRepo, Shape: dest.Shape,
				DeliveryRef: dest.Ref, Note: fmt.Sprintf(
					CloneSourceRowWinsFmt, rowRepo, CloneSourceArmRowRepo, root, config.DevRepoSettingsKey, devRepo)}
		}
		declined = fmt.Sprintf(CloneSourceDeclinedUnreadable, why)
	}
	note := ""
	if rowRepo != "" {
		reason := declined
		// A FALLBACK THAT NAMES THE SAME REPOSITORY IS NOT A FALLBACK, and saying
		// so is the difference between a reader who fixes a declaration and one
		// who re-reads the same sentence every run (Rule 15).
		if devRepo == rowRepo {
			reason += " — and the host's " + config.DevRepoSettingsKey + " names that SAME repository, " +
				"so there is no better destination until one of the two declarations changes"
		}
		note = fmt.Sprintf(CloneSourceDevWinsFmt, devRepo, CloneSourceArmDevRepo, rowRepo, reason)
	}
	return CloneSource{Repo: devRepo, Arm: CloneSourceArmDevRepo, Note: note}
}

// refuseContract renders the ONE refusal sentence a caller returns as its error.
// It exists so the sentence is built in exactly one place (Rule 14): the
// spawn leg, the delivery leg and the repair leg all surface the same cause, and a
// second spelling could not be told apart from a second problem.
func refuseContract(rowRepo, cause, devRepo string) string {
	repairs := fmt.Sprintf(CloneSourceRepairAcceptFmt,
		denyCurrentBranchKey, GitDenyCurrentBranchUpdateInstead, GitDenyCurrentBranchUpdateInstead) +
		"; " + CloneSourceRepairRedeclare
	return fmt.Sprintf(CloneSourceRefusalFmt, rowRepo, cause, config.DevRepoSettingsKey, devRepo, repairs)
}
