package tools

// task_submit_cross_repo_warning.go — THE WARNING THAT NAMES A ROW WHOSE DELIVERY
// PROOF CAN NEVER SUCCEED.
//
// THE SHAPE (measured 2026-12-12, rows 01a22db6 and 01a266a1-31dc). A row declares
// `deliverable.repo` = some project (say `/home/user/work/h3mtxt-fork`) while the
// clone channel grounds every run on the HOST'S `dev_repo` (on this host
// `/home/user/work/gopi`). Those are two different commit graphs, and the delivery
// proof's whole measurement is "is the tip this run produced contained in the
// destination the row declares" — asked about a commit that belongs to the other
// repository. Every arm that could answer is therefore measuring a stranger:
//
//   - the ground's HEAD does not exist in the row's repository at all;
//   - after the close-out reclaims the ground, the removal record's
//     `ground_repo` names the CLONE SOURCE and the row names something else, so
//     the reader refuses the sha (`deliveryProofGroundDeclineOtherRepo`) — a TRUE
//     refusal, and the reason the pre-fix arm slid from a measured
//     `produced-nothing` to an abstention (the sibling file
//     task_delivery_proof_refusal_sticks.go closes that half).
//
// Either way the row can never be measured `delivered`, so it can only close on an
// operator waiver or on a bug. THAT IS A FACT THE SUBMITTER CAN ACT ON, and the
// submit seam is where they still have the command in front of them — the same
// place, and for the same reason, as the hermes host warning and the undeclared
// repo warning.
//
// IT IS A WARNING, NEVER A REFUSAL (Rule 15's positive half; Rule 35 — no new
// gate). A cross-repository row is legitimate and common: an export repository, a
// translation project whose source lives elsewhere, a row that genuinely only
// needs to produce files in another tree. What such a row needs is not a refusal
// but the KNOWLEDGE that its delivery claim will be judged against a repository
// its run will not commit in — and the two remedies (declare the repo the channel
// clones from, or declare `--kind artifacts` for a files-only deliverable).
//
// THE COMPARISON IS BETWEEN IDENTITIES, NOT PATHS (the same criterion
// deliveryProofGroundRemovalTip uses, and for the same measured reason): a row's
// `deliverable.repo` is a DIRECTORY, often a second clone of the very repository
// the host declares, so comparing paths would refuse a row whose two directories
// are one repository. `deliveryProofRepoIdentity` reduces each side to its
// origin; a directory that is not a repository falls back to its canonical path,
// which is the only identity it has.
//
// NO-OP CASES, each deliberate. No declared clone source (the worktree channel is
// in force: nothing is cloned, so there is no mismatch to report). A row that
// declares no repo. A declared `--kind artifacts` row: its deliverable is the
// files under its own session directory, so the repository question does not
// apply. An UNREADABLE identity on either side — "I could not tell" is not
// evidence of a mismatch, and a warning nobody can act on is noise.

import (
	"fmt"
	"strings"

	"github.com/nickhuang99/gopi/internal/config"
)

// TaskSubmitCrossRepoWarningFmt is the ONE spelling of the cross-repository
// finding (Rules 1/13 — one template, one renderer). Arity: the row's declared
// repo, the clone source, and the artifacts-status remedy.
const TaskSubmitCrossRepoWarningFmt = "warning: repo %q is NOT the repository the clone channel grounds runs on (%q) — " +
	"the delivery proof measures \"did this run's commit reach the destination the row declares\", and a commit made " +
	"in one repository can never be contained in the other, so this row can never be proven delivered: it will close " +
	"only on an operator waiver (%s) or not at all. Declare --repo with the repository whose commits are the " +
	"deliverable, or declare the files-only shape (%s) if the deliverable is files rather than a commit"

// taskSubmitCrossRepoWarningText renders the template. One helper owns the
// Sprintf so the wording has a single consumer (Rule 13).
func taskSubmitCrossRepoWarningText(repo, cloneSource, artifactsKind string) string {
	return fmt.Sprintf(TaskSubmitCrossRepoWarningFmt, repo, cloneSource, deliveryProofAllowEnv, artifactsKind)
}

// TaskSubmitCrossRepoWarning reports the warning for a submit whose
// `deliverable.repo` is `repo` and whose declared deliverable kind is `kind`, or
// "" when there is nothing to say.
func TaskSubmitCrossRepoWarning(repo, kind string) string {
	cloneSource, _, err := config.DevRepoConfigured()
	if err != nil || strings.TrimSpace(cloneSource) == "" {
		// No declared clone source (the worktree channel) is the ordinary case on
		// a single-node host, and an unreadable declaration is not evidence of a
		// mismatch (Rule 15).
		return ""
	}
	return taskSubmitCrossRepoWarningFor(repo, kind, cloneSource, deliveryProofRepoIdentity, deliveryProofCanonicalRepo)
}

// taskSubmitCrossRepoWarningFor is the pure half: the whole decision with BOTH
// identities as parameters, so the predicate is testable without a real
// repository and without a settings file.
//
// `originOf` resolves a directory to its origin ("" when it has none) and
// `canonOf` reduces an origin spelling — the same pair the ground-removal reader
// asks, passed in rather than reached for, so a test can prove each arm.
func taskSubmitCrossRepoWarningFor(repo, kind, cloneSource string, originOf func(string) string, canonOf func(string) string) string {
	repo, kind, cloneSource = strings.TrimSpace(repo), strings.TrimSpace(kind), strings.TrimSpace(cloneSource)
	if repo == "" || cloneSource == "" {
		return ""
	}
	if strings.TrimSpace(kind) == TaskDeliverableKindArtifacts {
		// A files-only deliverable is measured on the disk, never against a
		// repository — the mismatch cannot reach it.
		return ""
	}
	// EACH SIDE IS AN IDENTITY: its origin when it has one, else its canonical
	// path (a fixture, an export directory, a directory that was never cloned).
	side := func(dir string) string {
		if id := canonOf(originOf(dir)); id != "" {
			return id
		}
		return canonOf(dir)
	}
	want, got := side(repo), side(cloneSource)
	if want == "" || got == "" || want == got {
		// An unreadable side is not a mismatch (Rule 15), and equal identities
		// are two spellings of ONE repository — which is precisely the shape that
		// must stay silent.
		return ""
	}
	return taskSubmitCrossRepoWarningText(repo, cloneSource, TaskDeliverableKindArtifacts)
}
