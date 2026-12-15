package tools

// task_produced_nothing_scope.go — the SCOPE every "produced nothing" sentence
// in this package carries, and the narrowed conclusion it is allowed to state.
//
// THE DEFECT IT CLOSES (epic measured 2026-11-24, row 01a20aa1-eee3-716d).
// That row's deliverable was REAL and complete — a recorded `replay.gif`
// (403547 bytes), its `frames/`, and a rewritten README — committed as
// `061b18aa` in a DIFFERENT repository (/home/user/work/github/gopi), not in the
// gopi clone channel's ground. The close-out chain measured, correctly,
//
//	git -C <ground> rev-list --count HEAD --not origin/master  →  0
//
// and then wrote a sentence whose SUBJECT was the RUN, not the ground:
//
//	result:  clone channel: nothing to deliver — <ground> carries no commit …
//	verdict: … the run produced NO commit of its own
//
// Both clauses are true of the measurement and false as a conclusion about the
// row: a reader — the next resume, the PA, the operator — takes "the run
// produced NO commit" as "the row did nothing", while the work sat one repository
// over. The measurement answers ONE question ("is THIS tip a commit of this
// run?") and the sentence answered a wider one about the run's whole yield.
//
// WHAT THIS FILE DOES, and what it deliberately does not.
//
// It does NOT widen the measurement: no other repository's refs are read here, no
// count is taken elsewhere, and nothing in either arm's DECISION changes. A leg
// that owns no ground in some other checkout cannot judge whether that checkout
// needs a push — that would be a second, unauthoritative verdict about history it
// cannot see (the same reasoning as devworkspace's deliveryEmptyScope, which this
// clause is the `tools`-side twin of).
//
// It narrows the CLAIM: the conclusion now says what it measured (this tip, in
// this directory) and says OUT LOUD that a commit made anywhere else is invisible
// to it. The old spelling asserted a fact about the run; the new one asserts a
// fact about the measurement, which is the only thing the caller observed.
//
// Rule 15 is the whole point: an unmeasured claim inside a refusal is worse than
// a shorter refusal, and "the run produced nothing" is exactly such a claim.

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const (
	// producedNothingNotThisRunToken is the ONE spelling of the NARROWED
	// conclusion, on every face that states it (Rule 1b/13/14). It replaces the
	// pre-fix "produced NO commit of its own", whose subject was the RUN.
	//
	// It is a statement about the TIP/BRANCH that was read, and it is true
	// whenever the tip is the commit the ground was cut at, or was authored and
	// committed before the row's own execution clock — which is all either arm
	// measures.
	producedNothingNotThisRunToken = "not a commit of this run"

	// producedNothingScopeFmt is the SCOPE clause every sentence carrying the
	// token above also carries, so the two travel together and no call site can
	// state the conclusion without stating what it measured.
	//
	// `%s` order: the measured directory (with its label), the origin clause
	// (producedNothingOriginFmt or producedNothingNoOriginText), and the
	// row-repository clause (producedNothingRowRepoFmt or "").
	producedNothingScopeFmt = " (scope: this measures %s against its own history only — %s. " +
		"A commit this run made in ANY other repository, clone or branch tip is invisible to this measurement, " +
		"so this is NOT a statement that the run produced nothing anywhere: read the run's own report and its " +
		"session directory before concluding that the row did no work%s)"

	// producedNothingOriginFmt names the address the measurement was taken
	// against, read in that same directory (git's own `remote get-url origin`).
	producedNothingOriginFmt = "its origin is %s"

	// producedNothingNoOriginText is what is printed when that read answers
	// nothing: the absence is SAID, never papered over with a guess (Rule 15).
	producedNothingNoOriginText = "it declares no origin remote, so the count was taken against a local ref alone"

	// producedNothingNoDirText is the scope when the caller could not name the
	// directory it measured in. It is a LOUD abstention, not an empty clause:
	// a sentence with no scope is the defect this file exists to remove.
	producedNothingNoDirText = "no directory could be named"

	// producedNothingRowRepoFmt names the row's OWN declaration when it is a
	// different repository from the one measured — the exact shape of the epic
	// (the row named the export repository while the channel measured a gopi
	// clone). It is READ off the row, never inferred, and it is printed only
	// when the two identities actually differ.
	//
	// ITS TAIL IS NOW A MEASUREMENT, NOT AN ABSTENTION (epic 2026-11-24,
	// second half). The pre-fix clause ended at "a DIFFERENT repository that
	// nothing here measured" — honest, and the whole defect: the repository the
	// ROW ITSELF named was never read, so a reader was told to look elsewhere by
	// a sentence that had never looked. `%s` is now composed by
	// producedNothingRowRepoMeasurement from ONE `git log` in that directory,
	// judged against this row's own execution window
	// (task_row_repo_window_commits.go). The CONCLUSION above the clause is
	// untouched: the measurement feeds the sentence, never a verdict.
	producedNothingRowRepoFmt = "; the row's own deliverable.repo is %s, a DIFFERENT repository — %s"

	// The four shapes producedNothingRowRepoMeasurement can answer with. They are
	// separate sentences because they are four different facts, and Rule 15's
	// whole subject is not letting them share one (an unread directory is not
	// "no commit there", and a commit inside the window is not "a commit of this
	// row" — that last distinction is this epic's whole subject).
	//
	// `%s` order: count, window start, window end, start clock, end clock, the
	// commit ids whose `task:` trailer names THIS row, the slack clause.
	producedNothingRowRepoFoundFmt = "MEASURED now against this run's own execution window: %d commit(s) there carry " +
		"a `task:` trailer naming THIS row and a stamp inside %s..%s (%s → %s) — attributable to this row%s — " +
		"so this run DID commit in " +
		"that repository (attribution read from the commit body, not from its clock; %s): the ground's own count " +
		"cannot show it, and this sentence must not be read as the row having produced nothing"
	// The shape that COULD NOT be attributed, and it is the one this epic added:
	// commits fell inside the window but not one of them carries this row's
	// trailer, so the honest answer is "attribution was never verified" — never
	// "this run committed here" (the false positive) and never "no commit here"
	// (which the window did not show either).
	//
	// `%s` order: candidates inside the window, window start, window end, start
	// clock, end clock, the no-trailer count and its ids, the other-row count and
	// its ids, the slack clause.
	producedNothingRowRepoUnverifiedFmt = "MEASURED now against this run's own execution window: %d commit(s) " +
		"carry a stamp inside %s..%s (%s → %s) — and NOT ONE of them carries a `task:` trailer naming this row, " +
		"so their attribution was never verified: %d with no `task:` trailer at all%s, and %d naming a " +
		"DIFFERENT row%s. They are NOT counted as this run's work (%s)"
	// The clause listing the ids of one class; a class with nothing to list
	// answers "" so the sentence never prints an empty "()" — an empty
	// parenthesis reads as a list measured empty, which is a different claim.
	producedNothingRowRepoIdListFmt = " (%s)"

	// producedNothingRowRepoSlackFmt states the tolerance BOTH edges carry. It is
	// printed with every window, because a reader who does not know the window is
	// slackened will read a commit a few seconds outside it as excluded, and a
	// reader who is not told the slack exists cannot re-take the reading.
	producedNothingRowRepoSlackFmt = "a stamp up to %ds on EITHER side of that window still counts as inside it"

	// `%s` order: commits walked, window start, window end, slack clause.
	producedNothingRowRepoEmptyFmt = "MEASURED now against the same window: its history was read (%d commit(s) " +
		"walked) and NOT ONE carries a stamp inside %s..%s (%s), so no commit of this run was found there either"
	// `%s` order: the stated reason it could not be read.
	producedNothingRowRepoUnreadFmt = "a DIFFERENT repository that nothing here measured, and it could not be " +
		"read either: %s (this is an ABSENCE of measurement, never a finding that the row did no work there)"
	// The unmeasured shape when the caller was handed no task id at all — the
	// pre-fix wording, byte for byte, because nothing new was measured and the
	// old sentence is still exactly true.
	producedNothingRowRepoUnmeasuredText = "a DIFFERENT repository that nothing here measured"

	// The TWO labels the callers pass, so the clause names WHAT the directory
	// is rather than only which path it is (Rule 1b: the labels are values, not
	// prose typed at each site).
	producedNothingGroundLabel = "this run's ground"
	producedNothingRepoLabel   = "the row's recorded repository"
)

// producedNothingScope composes the scope clause for one measurement, naming the
// directory it was taken in, the address that directory reads its history
// against, and — when it differs — the repository the ROW declared. All three
// are MEASURED here, none assumed.
//
// An empty measured directory still yields a clause: it says nothing could be
// named. Silence is the one outcome this function cannot produce.
func producedNothingScope(ctx context.Context, measured, label, rowRepo string) string {
	return producedNothingScopeForTask(ctx, "", measured, label, rowRepo)
}

// producedNothingScopeForTask is the SAME clause for a caller that knows which
// ROW it is speaking about, and it is the only spelling that can measure
// anything: the row id is what turns the scope's row-repository clause from an
// abstention ("a DIFFERENT repository that nothing here measured") into a
// READING (producedNothingRowRepoMeasurement — one `git log` in that directory,
// judged against the row's own execution window).
//
// THE THREE ARMS CALL THIS ONE (Rule 14: one criterion, one spelling):
//
//	· TaskDeliveryProof's cut-point gate            (task_delivery_proof.go)
//	· TaskDeliveryProof's stamps gate               (task_delivery_proof.go)
//	· deliverableTipProducedNothingNote             (task_deliverable_tip.go)
//
// A caller that passes no task id gets the pre-fix abstention byte for byte:
// nothing was measured, so nothing new is said.
func producedNothingScopeForTask(ctx context.Context, taskID, measured, label, rowRepo string) string {
	measured = strings.TrimSpace(measured)
	if measured == "" {
		return fmt.Sprintf(producedNothingScopeFmt, producedNothingNoDirText,
			"no measurement was possible, so no conclusion about the run can be drawn", "")
	}
	naming := measured
	if l := strings.TrimSpace(label); l != "" {
		naming = fmt.Sprintf("%s (%s)", measured, l)
	}
	return fmt.Sprintf(producedNothingScopeFmt, naming,
		producedNothingOriginClause(ctx, measured),
		producedNothingRowRepoClauseForTask(ctx, taskID, measured, rowRepo))
}

// producedNothingOriginClause reads the address in the measured directory itself
// — the very address a count there would be taken against, so the clause and the
// measurement cannot name two different peers (the same rule
// devworkspace's deliveryEmptyScope follows with deliveryOriginURL).
func producedNothingOriginClause(ctx context.Context, dir string) string {
	url := strings.TrimSpace(deliveryProofGitRead(ctx, dir, "remote", "get-url", deliveryProofOriginRemote))
	if url == "" {
		return producedNothingNoOriginText
	}
	return fmt.Sprintf(producedNothingOriginFmt, url)
}

// producedNothingRowRepoClause names the row's own declaration when it is a
// different directory from the measured one, and answers "" otherwise — the
// abstention is deliberate: on the ordinary shape (the row names the ground, or
// names the repository it was cloned from) the two agree and a clause would tell
// a reader about a difference that does not exist.
//
// The comparison is the path identity this package already owns
// (adoptRebindIdentity: absolute + symlink-resolved), so two spellings of one
// directory never read as a disagreement — the same rule
// devworkspace's deliveryEmptyScope applies with deliveryDirIdentity.
func producedNothingRowRepoClause(measured, rowRepo string) string {
	return producedNothingRowRepoClauseForTask(context.Background(), "", measured, rowRepo)
}

// producedNothingRowRepoClauseForTask is the clause above, plus the MEASUREMENT
// when the caller can name the row.
//
// The comparison is unchanged (one repository means no clause). What follows it
// is now a reading rather than an abstention: the row's declared repository is
// opened and its history is walked ONCE, and every commit whose author or
// committer stamp falls inside this row's execution window is counted. That is
// the fact the pre-fix clause had to leave out.
//
// An empty task id keeps the pre-fix sentence byte for byte: a caller that
// cannot name the row has nothing to compare a commit's stamp against, so
// printing "nothing was found" would be a finding it never took.
func producedNothingRowRepoClauseForTask(ctx context.Context, taskID, measured, rowRepo string) string {
	rowRepo = strings.TrimSpace(rowRepo)
	if rowRepo == "" {
		return ""
	}
	if adoptRebindIdentity(measured) == adoptRebindIdentity(rowRepo) {
		return ""
	}
	if strings.TrimSpace(taskID) == "" {
		return fmt.Sprintf(producedNothingRowRepoFmt, rowRepo, producedNothingRowRepoUnmeasuredText)
	}
	return fmt.Sprintf(producedNothingRowRepoFmt, rowRepo,
		producedNothingRowRepoMeasurement(ctx, taskID, rowRepo))
}

// producedNothingRowRepoMeasurement turns ONE reading of the row's declared
// repository into the clause's tail — and every shape it can answer with is a
// different sentence (Rule 15: an unread directory, an empty window, a commit
// attributable to THIS row and a commit the window caught but could NOT be
// attributed are four facts, and a reader acts differently on each).
//
// THE FALSE POSITIVE THIS REPLACES (measured on row 01a20ad5): the pre-fix
// function counted every commit whose stamps fell inside the window and then
// said "this run DID commit in that repository". On this host that sentence
// named 1c732e16c / 909586d48 / e07b0f625 — three commits whose own bodies carry
// `task: 01a20ad0…`, `task: 01a20ae6…` and `task: 01a20aca…`, three OTHER rows.
// A window answers "was a commit made while the row ran?"; only the trailer
// answers "was this commit OF this row?", and a sentence that closes a work item
// must carry the second answer or none at all.
func producedNothingRowRepoMeasurement(ctx context.Context, taskID, rowRepo string) string {
	m := rowRepoWindowCommits(ctx, taskID, rowRepo)
	if !m.Measured {
		return fmt.Sprintf(producedNothingRowRepoUnreadFmt, m.Reason)
	}
	slack := fmt.Sprintf(producedNothingRowRepoSlackFmt, deliveryProofClockSkewSeconds)
	if m.Count > 0 {
		return fmt.Sprintf(producedNothingRowRepoFoundFmt, m.Count,
			producedNothingWindowStamp(m.StartedAt), producedNothingWindowStamp(m.EndedAt),
			m.StartClock, m.EndClock, producedNothingRowRepoIds(m.Shas, m.Count), slack)
	}
	if m.Unattributed+m.Foreign > 0 {
		return fmt.Sprintf(producedNothingRowRepoUnverifiedFmt, m.Unattributed+m.Foreign,
			producedNothingWindowStamp(m.StartedAt), producedNothingWindowStamp(m.EndedAt),
			m.StartClock, m.EndClock,
			m.Unattributed, producedNothingRowRepoIds(m.UnattributedShas, m.Unattributed),
			m.Foreign, producedNothingRowRepoIds(m.ForeignShas, m.Foreign),
			slack)
	}
	return fmt.Sprintf(producedNothingRowRepoEmptyFmt, m.Walked,
		producedNothingWindowStamp(m.StartedAt), producedNothingWindowStamp(m.EndedAt), slack)
}

// producedNothingRowRepoIds renders one class of commit ids for a sentence: the
// abbreviated ids it was given, plus "+N more" when the class holds more than the
// list could carry. The count and the list therefore come from the same reading
// and can never be read as disagreeing (Rule 1's rowRepoWindowShasShown cap).
//
// A class with no ids at all says so in words rather than printing "()" — an
// empty parenthesis reads as a list that was measured empty, which is a different
// claim from "nothing was listed".
func producedNothingRowRepoIds(shas []string, count int) string {
	if count <= 0 || len(shas) == 0 {
		return ""
	}
	list := strings.Join(shas, ", ")
	if count > len(shas) {
		list += fmt.Sprintf(", "+rowRepoWindowMoreFmt, count-len(shas))
	}
	return fmt.Sprintf(producedNothingRowRepoIdListFmt, list)
}

// producedNothingWindowStamp renders one POSIX second of the window. It exists so
// the window is printed the way the neighbouring arms print a clock
// (deliveryProofClockStamp's layout), one call away from the reading that used it.
func producedNothingWindowStamp(sec float64) string {
	if sec <= 0 {
		return "(none)"
	}
	return time.Unix(int64(sec), 0).Format(time.RFC3339)
}

// producedNothingDirLabel names WHICH directory the measurement was taken in, for
// a caller that chose between the ground and the recorded repository
// (deliveryProofTipDir prefers the ground). The answer is a comparison of the two
// identities, never a re-decision: the label describes the directory the caller
// already passed, so it can never disagree with the measurement.
func producedNothingDirLabel(measured, repo string) string {
	if strings.TrimSpace(measured) == "" {
		return ""
	}
	if strings.TrimSpace(repo) != "" && adoptRebindIdentity(measured) == adoptRebindIdentity(repo) {
		return producedNothingRepoLabel
	}
	return producedNothingGroundLabel
}
