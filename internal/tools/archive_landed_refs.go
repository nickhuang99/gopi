package tools

// archive_landed_refs.go — the SECOND reclaim arm: a branch that never got a
// DECISION, whose work is nevertheless already on the integration branch.
//
// THE MEASURED DEFECT THIS ANSWERS. The existing reclaim arm
// (archive_ref_reclaim.go) acts only where an archive tag ALREADY exists —
// that is its guard ①, and this file does not touch it. So every branch whose
// decision was never taken is out of that arm's reach by construction, and the
// other three paths SKIP it too (repoSweepArchiveExempt, finishCleanupBranchExempt,
// the sweep's protected set). The measured residue on this host (2026-12-11,
// main checkout 3cd05ec9): six `task/<id>` branches left behind by rows that
// finished days or weeks earlier, the oldest 14 days old, with `git reflog show
// master | grep -c <tip>` = 0 for each — i.e. NEVER merged. Their work reached
// master by a DIFFERENT path (a cherry-pick, a manual redo), which is exactly
// why no merge lane will ever take them: they are finished work wearing the
// address of unfinished work, and `git branch` renders them identically.
//
// WHAT THIS ARM DECIDES, AND ON WHAT EVIDENCE. Three FACTS clear a branch to be
// judged at all (the same facts the sibling arm asks, spelled from the same
// helpers — Rule 13), and only then is the WORK question put:
//
//	① NO ARCHIVE TAG. A tagged branch is a DECISION already taken; it belongs to
//	   `gopi task archive --reclaim`, and this arm refuses to speak for it. This
//	   is the sibling arm's guard ① kept intact, not relaxed: the new arm BUILDS
//	   its own criterion instead of widening that one.
//	② NO REGISTERED WORKTREE HOLDS IT (Rule 29 — a live checkout is never
//	   touched).
//	③ NO NON-TERMINAL LEDGER ROW TRACKS IT (a row still building on the branch
//	   owns it). A row that is completed/verified/failed/cancelled/superseded is
//	   TERMINAL: its attempt is over, which is the state every branch in the
//	   measured residual set is in.
//
// Then the one question this file exists for: does the WORK already live on the
// integration branch? It is asked through the package's ONE delivery seam,
// DeliveryContentLanded — ancestry, then `git cherry` patch-id equivalence (the
// cherry-pick path the measured residue actually took), then the line-content
// leg. Re-implementing any of those legs here would be a second answer to a
// question that already has one (Rule 35), and a second answer is how the four
// close-out arms drifted apart in the first place (that seam's own header).
//
// LANDED  ⇒ the fact becomes a DECISION through the ONE archive writer
//           (ArchiveTagReasoned, reason `merged-elsewhere`), and then the head
//           is removed through the ONE deletion arm (archiveReclaimDelete:
//           removal-audit line, then `git update-ref -d`, re-verified against
//           the tip the decision was taken at). Rule 9's single-writer rule is
//           satisfied by USING those two, not by re-spelling `git branch -d`.
// NOT LANDED ⇒ the branch is KEPT and the row says what merging it would cost:
//           `git merge-tree --write-tree master <branch>` writes the merge
//           result into the object store WITHOUT touching any working tree, and
//           the diff between that tree and master's own is the file count a
//           merge would rewrite. The measured case (task/01a219b3-…): 261 files
//           differ and 8 of them conflict — burying that branch under a
//           "landed elsewhere" tag would be the silent rewrite this arm exists
//           to refuse (2026-12-11: it is the OLD `examples/` snapshot coming
//           back over `master`).
// UNMEASURED ⇒ KEPT, with the reason saying the question could not be answered
//           (an unreadable repo, a git too old for `--write-tree`). Three-valued,
//           and Unknown is never collapsed into either verdict — the direction
//           of error is the whole safety argument: every unmeasured input keeps
//           the ref.
//
// WHY THIS IS NOT A GENERAL BRANCH REAPER, and the fence is structural rather
// than procedural: it only ever looks at refs/heads/task/* (the ground
// namespace, TaskGroundBranchPrefix), it never mints or rewrites a tag other
// than through the one writer, it never touches master/main, and its only write
// is the delete its own facts cleared. A `feat/*` branch is somebody's in-flight
// work by definition, so the namespace it cannot reach is the namespace it
// cannot wreck.

import (
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"time"
)

// The verdicts an archive-landed row can carry. Named constants because they
// are COMPARED (by the arm, and by a caller rendering the tally) — Rule 1b.
const (
	// ArchiveLandedVerdictArchived — the work is on the integration branch; the
	// decision was recorded and the head ref removed.
	ArchiveLandedVerdictArchived = "archived"
	// ArchiveLandedVerdictKept — a fact kept the branch, or the merge would
	// rewrite the integration branch. The Reason names which.
	ArchiveLandedVerdictKept = "kept"
	// ArchiveLandedVerdictSkipped — the branch is outside this arm's remit (it
	// already carries a decision, a worktree holds it, a live row tracks it).
	ArchiveLandedVerdictSkipped = "skipped"
)

// The kinds of refusal/keep an archive-landed row can carry, so a caller reacts
// to the FACT rather than to a sentence (and a future test can assert on the
// fact instead of on prose).
const (
	// ArchiveLandedKindAlreadyDecided — an archive tag names the branch, so its
	// reclaim belongs to `--reclaim` (guard ①, intact).
	ArchiveLandedKindAlreadyDecided = "already-decided"
	// ArchiveLandedKindWorktree — a registered worktree holds the branch.
	ArchiveLandedKindWorktree = "held-by-worktree"
	// ArchiveLandedKindLiveRow — a non-terminal ledger row tracks the branch.
	ArchiveLandedKindLiveRow = "live-task-row"
	// ArchiveLandedKindWouldRewrite — the work is NOT on the integration
	// branch, and merging would rewrite it. This is the DANGEROUS class the
	// epic named: it is judged, never silently archived.
	ArchiveLandedKindWouldRewrite = "would-rewrite-master"
	// ArchiveLandedKindUnmeasured — the landed question could not be answered,
	// so the ref is kept (an unmeasured premise is never evidence).
	ArchiveLandedKindUnmeasured = "unmeasured"
	// ArchiveLandedKindWriteFailed — the decision or the removal failed; the
	// sentence carries git's/the writer's own words.
	ArchiveLandedKindWriteFailed = "write-failed"
)

// The arm's git vocabulary and bounds, each spelled once (Rules 1/13).
const (
	// archiveLandedMergeTreeVerb / archiveLandedWriteTreeFlag make git perform a
	// REAL three-way merge and print the resulting tree — no working tree is
	// touched, which is what lets the judgement run inside a caller's checkout.
	archiveLandedMergeTreeVerb = "merge-tree"
	archiveLandedWriteTreeFlag = "--write-tree"
	// archiveLandedDiffVerb / archiveLandedNameOnlyFlag list the paths two trees
	// disagree about; the COUNT of them is the "N files" a merge would rewrite.
	archiveLandedDiffVerb     = "diff"
	archiveLandedNameOnlyFlag = "--name-only"
	// archiveLandedPeelSuffix turns a commit name into its tree.
	archiveLandedPeelSuffix = "^{tree}"
	// archiveLandedGitTimeout bounds each plumbing call this arm makes.
	archiveLandedGitTimeout = 30 * time.Second
	// archiveLandedBranchesMax caps one scan's ref list so a pathological repo
	// cannot turn the report into a file listing.
	archiveLandedBranchesMax = 200
	// archiveLandedConflictFieldSep is the tab between a merge-tree stage
	// record's oid/mode/stage and its PATH — the one structural field this arm
	// parses, never a message's prose.
	archiveLandedConflictFieldSep = "\t"
	// archiveLandedConflictFieldCount is how many parts such a record splits
	// into once the tab is honoured.
	archiveLandedConflictFieldCount = 2
)

// archiveLandedReasonDetailFmt is the WHY recorded on the archive tag when the
// landed fact becomes a decision. It carries the tip and the seam's own
// sentence, so a reviewer of the record sees the evidence rather than the label.
const archiveLandedReasonDetailFmt = "work already on %s by another path — %s; tip %s; judged by gopi task archive --reclaim-landed"

// ArchiveLandedRow is ONE branch's outcome: what was measured, what was
// decided, and (for a keep) what a merge would cost.
type ArchiveLandedRow struct {
	Branch  string `json:"branch"`
	Verdict string `json:"verdict"`
	Kind    string `json:"kind,omitempty"`
	// Reason is the operator-facing sentence. It always names WHICH fact
	// decided the row — never a wordless skip (Rule 15).
	Reason string `json:"reason,omitempty"`
	// Tip is the commit the branch named when it was judged, carried so a
	// reviewer can re-check the same reading without a second scan.
	Tip string `json:"tip,omitempty"`
	Tag string `json:"tag,omitempty"`
	// ChangedFiles is how many paths the merge result differs from the
	// integration tree by (−1 = the probe could not run). Conflicts is how many
	// of them carry conflict stages.
	ChangedFiles int `json:"changed_files"`
	Conflicts    int `json:"conflicts"`
}

// ArchiveLandedResult is the arm's whole report. Err is a SCAN failure, which
// stops the arm before any write: a partial view of the ref space is not a
// decision basis (Rule 15).
type ArchiveLandedResult struct {
	Repo     string             `json:"repo"`
	Rows     []ArchiveLandedRow `json:"rows"`
	Archived int                `json:"archived"`
	Kept     int                `json:"kept"`
	Skipped  int                `json:"skipped"`
	Err      string             `json:"err,omitempty"`
}

// archiveLandedJudge answers the ONE question this arm exists for: is the WORK
// of `branch` already on the integration branch? It is a seam (not a
// re-implementation) so the production answer stays the package's delivery
// seam while a caller can drive the arm's decision table without a repo.
//
// judged=false means the question could not be put — never "not landed".
type archiveLandedJudge func(repo, branch string) (landed bool, why string, judged bool)

// archiveLandedJudgeDefault is the PRODUCTION answer: the package's ONE delivery
// seam, asked with the caller's repo on both sides (a clone carries the refs and
// the objects it is being asked about).
func archiveLandedJudgeDefault(repo, branch string) (bool, string, bool) {
	ctx := context.Background()
	landed, why, judged := DeliveryContentLanded(ctx, repo, repo, IntegrationBranchName, branch)
	if judged {
		return landed, why, true
	}
	// The seam could not settle it. ASK ITS TWO ANSWERING LEGS ANYWAY, and report
	// what THEY said in the keep sentence: "unknown" and "ancestry and patch-id
	// both said no, the content leg ran out of history" are different facts about
	// the branch, and the operator reading a KEEP is entitled to the difference
	// (Rule 15).
	//
	// THE VERDICT IS NOT UPGRADED BY THIS READING, deliberately: legs ① and ②
	// answering NO is exactly the shape a REBASE produces (that is why leg ③
	// exists — its own header calls patch-ids unreliable for a rewritten patch),
	// so treating their NO as a measured "not landed" would overstate the
	// evidence in the one direction that matters. `judged` stays false, the ref
	// is kept either way, and the sentence carries the nuance instead of a
	// conclusion the measurement does not support.
	legLanded, _, answered := deliveryContentAncestryOrPatch(ctx, repo, IntegrationBranchName, branch)
	if answered && !legLanded {
		return false, "ancestry and patch-id both answer NOT landed, and the line-content leg could not settle it " +
			"(that is also the shape a rebased-away patch produces, so it is not proof the work is missing)", false
	}
	return false, why, false
}

// ArchiveLandedResidueRefs is the `gopi task archive --reclaim-landed` arm: judge
// every undecided `task/*` branch, archive-and-reclaim the ones whose work is
// already on the integration branch, and KEEP (with the cost of a merge spelled
// out) every one whose work is not.
func ArchiveLandedResidueRefs(repo string) ArchiveLandedResult {
	return archiveLandedResidueRefsWith(repo, archiveReclaimOwnerLookupDefault(), archiveLandedJudgeDefault)
}

// archiveLandedResidueRefsWith is the arm with both seams supplied: the ledger
// lookup (WHO tracks the branch) and the judge (IS the work upstream). The
// production entry point passes the defaults, so the shipped behaviour is one
// call away from any test that drives this table.
func archiveLandedResidueRefsWith(repo string, lookup archiveReclaimOwnerLookup, judge archiveLandedJudge) ArchiveLandedResult {
	res := ArchiveLandedResult{Repo: repo}
	if lookup == nil {
		// A nil seam is a programming error, not a state: reporting it beats
		// silently becoming "nothing tracks anything" (Rule 15).
		res.Err = "archive landed: no ledger owner lookup supplied"
		return res
	}
	if judge == nil {
		res.Err = "archive landed: no landed judge supplied"
		return res
	}
	branches, err := archiveLandedBranchRefs(repo)
	if err != nil {
		res.Err = err.Error()
		return res
	}
	held, _, err := mergedCleanupWorktrees(repo)
	if err != nil {
		// An unreadable worktree registry is NOT "no worktree holds it": that
		// reading would remove a live tree's ground, so the arm stops (Rule 15 +
		// Rule 29).
		res.Err = fmt.Sprintf("worktree registry unreadable (refusing to reclaim): %v", err)
		return res
	}
	for _, branch := range branches {
		row := archiveLandedRow(repo, branch, held, lookup, judge)
		switch row.Verdict {
		case ArchiveLandedVerdictArchived:
			res.Archived++
		case ArchiveLandedVerdictKept:
			res.Kept++
		default:
			res.Skipped++
		}
		res.Rows = append(res.Rows, row)
	}
	sort.Slice(res.Rows, func(i, j int) bool { return res.Rows[i].Branch < res.Rows[j].Branch })
	return res
}

// archiveLandedRow decides ONE branch. The facts are asked in the order the
// header states them, and the FIRST fact that fires ends the row — so a branch
// whose decision already exists is never even asked the work question.
func archiveLandedRow(repo, branch string, held map[string]string, lookup archiveReclaimOwnerLookup, judge archiveLandedJudge) ArchiveLandedRow {
	row := ArchiveLandedRow{Branch: branch, ChangedFiles: -1}
	tipOut, err := repoSweepGit(repo, "rev-parse", "--verify", "--quiet", refsHeadsPrefix+branch)
	if err != nil {
		row.Verdict, row.Kind = ArchiveLandedVerdictSkipped, ArchiveLandedKindUnmeasured
		row.Reason = "branch ref unreadable: " + err.Error()
		return row
	}
	row.Tip = strings.TrimSpace(tipOut)
	// FACT ① — a decision already exists. The sibling arm (`--reclaim`) owns it,
	// and this arm must not speak for it: that is guard ① kept, not relaxed.
	if repoSweepArchiveExempt(repo, branch) {
		row.Verdict, row.Kind = ArchiveLandedVerdictSkipped, ArchiveLandedKindAlreadyDecided
		row.Tag = archiveBranchPrefix + branch
		row.Reason = "an archive tag already records this branch's decision — the decided-ref reclaim sweep " +
			"carries it through, and this arm does not judge it again"
		return row
	}
	// FACT ② — a live checkout (Rule 29).
	if held[branch] != "" {
		row.Verdict, row.Kind = ArchiveLandedVerdictSkipped, ArchiveLandedKindWorktree
		row.Reason = fmt.Sprintf("branch is checked out at %s — a live checkout is never touched (GOPI.md Rule 29)", held[branch])
		return row
	}
	// FACT ③ — a row that is still building on it.
	rows, lerr := lookup(branch)
	if lerr != nil {
		// An unreadable ledger is NOT an empty ledger (Rule 15).
		row.Verdict, row.Kind = ArchiveLandedVerdictSkipped, ArchiveLandedKindUnmeasured
		row.Reason = "ledger owner lookup failed, so the branch was kept: " + lerr.Error()
		return row
	}
	if live, ok := archiveReclaimLiveRow(rows); ok {
		_, reason := archiveReclaimLiveRowStatement(branch, live)
		row.Verdict, row.Kind = ArchiveLandedVerdictSkipped, ArchiveLandedKindLiveRow
		row.Reason = reason
		return row
	}
	// FACT ③ IS ASKED TWICE, and the second asking is the one this arm adds:
	// the owner-axis scan answers from the ledger's DELIVERABLE columns, so a
	// row that names no branch delivers NO axis — its ground exists on disk and
	// the scan is silent about it (measured 2026-12-11 on the probe: branch
	// `task/01a26335-…` created while that row is `pending`, and the axes'
	// answer was "nothing tracks it"). For a `task/<id>` branch the id IS in the
	// name, so the second question is exact and cheap: does the ledger hold a row
	// with that id, and is it non-terminal? A live one keeps the ref with the row
	// named. An ABSENT id is not a refusal — the residue this arm exists for is
	// precisely the branch whose row is gone (or never carried the branch).
	if status, serr := archiveLandedRowStatus(branch); serr == nil && archiveReclaimRowLiveness(status) {
		row.Verdict, row.Kind = ArchiveLandedVerdictSkipped, ArchiveLandedKindLiveRow
		row.Reason = fmt.Sprintf("branch %s names task %s, whose row is %q — a non-terminal row may still be building "+
			"on it, so the ground is kept (finish or cancel the row to release it)", branch,
			strings.TrimPrefix(branch, TaskGroundBranchPrefix), status)
		return row
	}
	// THE WORK QUESTION. Unknown keeps the ref — and an unknown answer still
	// gets the merge-cost probe, because the operator's next question about a
	// branch the seam could not settle is "is it dangerous to merge?", and that
	// question IS answerable without touching a working tree. The two facts are
	// stated separately on purpose: the merge cost is not evidence the work is
	// missing (a branch cut two weeks ago differs from master a lot even when
	// every one of its patches is upstream — that is the measured case the seam
	// exists for), so it informs the keep without becoming the verdict.
	landed, why, judged := judge(repo, branch)
	if !landed {
		// NOT landed — either measured so, or unmeasurable. EITHER WAY the
		// branch is kept, and the second question ("is merging it DANGEROUS?")
		// is asked with a probe that touches no working tree. When that probe
		// measures a rewrite, the row says so: that is the judgement the epic
		// asked for on this class, and it is a MEASUREMENT, not an inference
		// from the seam's silence.
		changed, conflicts, probeWhy := archiveLandedMergeCost(repo, branch)
		row.Verdict, row.Kind = ArchiveLandedVerdictKept, ArchiveLandedKindUnmeasured
		row.ChangedFiles, row.Conflicts = changed, conflicts
		if changed >= 0 {
			row.Kind = ArchiveLandedKindWouldRewrite
		}
		row.Reason = archiveLandedKeepSentenceWhy(judged, why, changed, conflicts, probeWhy)
		return row
	}
	// LANDED — record the decision through the ONE writer, then remove the head
	// through the ONE deletion arm. Both are used, never re-spelled (Rule 9).
	tag, terr := ArchiveTagReasoned(repo, branch, ArchiveReasonMergedElsewhere,
		fmt.Sprintf(archiveLandedReasonDetailFmt, IntegrationBranchName, why, row.Tip))
	row.Tag = tag
	if terr != nil {
		row.Verdict, row.Kind = ArchiveLandedVerdictKept, ArchiveLandedKindWriteFailed
		row.Reason = "the archive decision could not be recorded, so the ref was KEPT: " + terr.Error()
		return row
	}
	if derr := archiveReclaimDelete(repo, branch, row.Tip); derr != nil {
		row.Verdict, row.Kind = ArchiveLandedVerdictKept, ArchiveLandedKindWriteFailed
		row.Reason = "the decision was recorded but the head ref was KEPT: " + derr.Error()
		return row
	}
	row.Verdict, row.Kind = ArchiveLandedVerdictArchived, ""
	row.Reason = why
	return row
}

// archiveLandedRowStatus reads the ledger status of the row named by a
// `task/<id>` branch — the SECOND asking of fact ③ (see the call site).
//
// An ABSENT row is reported AS AN ERROR so the caller can tell it from a live
// one; the absence itself is the ordinary state of the residue this arm
// reclaims (the row was archived, or never carried the branch at all), and it is
// expressed by the error rather than by inventing a status (Rule 15).
func archiveLandedRowStatus(branch string) (string, error) {
	if !archiveReclaimIsTaskGround(branch) {
		return "", fmt.Errorf("not a task ground")
	}
	id := taskIDNormalize(strings.TrimPrefix(branch, TaskGroundBranchPrefix))
	if id == "" {
		return "", fmt.Errorf("branch names no task id")
	}
	status, err := TaskStatusOf(id)
	if err != nil {
		return "", fmt.Errorf("row %s: %w", id, err)
	}
	return status, nil
}

// archiveLandedKeepSentence renders the KEEP sentence for a branch the seam did
// not clear: the merge cost when the probe answered, and — separately — WHETHER
// the landed question was answered at all. The two facts are kept apart on
// purpose (Rule 15): a measured merge cost is not evidence the work is missing
// (a branch cut two weeks ago differs from master a great deal even when every
// patch of it is upstream), so the sentence says which reading it is reporting
// rather than letting one stand in for the other.
//
// A probe that could not run is NEVER rendered as "0 files" — `changed < 0`
// prints that the cost was unmeasured, and with the seam also unanswered the row
// says both (Rule 15: a question this arm could not ask is not an answer).
func archiveLandedKeepSentence(judged bool, changed, conflicts int, probeWhy string) string {
	return archiveLandedKeepSentenceWhy(judged, "", changed, conflicts, probeWhy)
}

// archiveLandedKeepSentenceWhy is the same renderer with the seam's own words
// folded in: when the landed question went unanswered the row still says WHAT was
// measured (which legs answered, and how), rather than the bare "unknown" a
// reader cannot act on.
func archiveLandedKeepSentenceWhy(judged bool, why string, changed, conflicts int, probeWhy string) string {
	var b strings.Builder
	if judged {
		b.WriteString("work is NOT on " + IntegrationBranchName)
	} else if why != "" {
		b.WriteString("the landed question could not be settled, so the branch is KEPT (an unmeasured premise is never " +
			"evidence) — " + why)
	} else {
		b.WriteString("the landed question could not be answered, so the branch is KEPT (an unmeasured premise is never evidence)")
	}
	if changed < 0 {
		fmt.Fprintf(&b, "; the merge cost could not be measured either (%s) — the ref is kept and nothing was recorded", probeWhy)
		return b.String()
	}
	if conflicts > 0 {
		fmt.Fprintf(&b, "; merging it would rewrite %s: %d file(s) differ, %d of them conflict",
			IntegrationBranchName, changed, conflicts)
		return b.String()
	}
	fmt.Fprintf(&b, "; merging it would rewrite %s: %d file(s) differ", IntegrationBranchName, changed)
	return b.String()
}

// archiveLandedBranchRefs lists the undecided-shape candidates: every local head
// in the task-ground namespace. The archive-tag fact is asked LATER (per branch,
// by repoSweepArchiveExempt) so the row can NAME it — a pre-filter here would
// drop those branches out of the report, which is the blindness this arm is
// written to avoid on the other side of the ledger.
func archiveLandedBranchRefs(repo string) ([]string, error) {
	out, err := repoSweepGit(repo, "for-each-ref", "--format=%(refname:short)", refsHeadsPrefix+TaskGroundBranchPrefix)
	if err != nil {
		return nil, fmt.Errorf("task branch list: %w", err)
	}
	var branches []string
	for _, name := range strings.Fields(out) {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if len(branches) >= archiveLandedBranchesMax {
			break
		}
		branches = append(branches, name)
	}
	return branches, nil
}

// archiveLandedMergeCost asks git what merging `branch` into the integration
// branch would produce, WITHOUT touching any working tree, and returns how many
// paths the result differs from master by plus how many of them conflict.
//
// The tree line is read from STDOUT (merge-tree's own contract: the first line
// is the written tree, present even when the merge conflicts), and the paths are
// the structural stage records that follow it. An invocation that could not run
// at all is reported as changed = −1 with git's words, never as "0 files" — a
// question this arm could not ask is not an answer (Rule 15).
func archiveLandedMergeCost(repo, branch string) (changed, conflicts int, why string) {
	ctx, cancel := context.WithTimeout(context.Background(), archiveLandedGitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", repo, archiveLandedMergeTreeVerb,
		archiveLandedWriteTreeFlag, IntegrationBranchName, branch)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	words := strings.TrimSpace(strings.Join([]string{
		strings.TrimSpace(stdout.String()), strings.TrimSpace(stderr.String()),
	}, "\n"))
	tree := archiveLandedFirstLine(stdout.String())
	if tree == "" {
		if words == "" && runErr != nil {
			words = runErr.Error()
		}
		return -1, 0, fmt.Sprintf("%s %s %s: %s", archiveLandedMergeTreeVerb,
			IntegrationBranchName, branch, words)
	}
	conflicts = archiveLandedConflictPaths(words)
	masterTree, terr := repoSweepGit(repo, "rev-parse", IntegrationBranchName+archiveLandedPeelSuffix)
	if terr != nil {
		return -1, conflicts, "resolve " + IntegrationBranchName + "'s tree: " + terr.Error()
	}
	out, derr := repoSweepGit(repo, archiveLandedDiffVerb, archiveLandedNameOnlyFlag,
		strings.TrimSpace(masterTree), tree)
	if derr != nil {
		return -1, conflicts, "diff the merge result: " + derr.Error()
	}
	return archiveLandedCountPaths(out), conflicts, ""
}

// archiveLandedFirstLine is merge-tree's tree-id contract: its first non-empty
// stdout line.
func archiveLandedFirstLine(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if s := strings.TrimSpace(line); s != "" {
			return s
		}
	}
	return ""
}

// archiveLandedConflictPaths counts the DISTINCT paths carrying conflict stages
// in merge-tree's output. The recogniser is the record's SHAPE (a tab, then the
// path), never a message's prose — the same discipline merge_union_gate.go's
// conflict reader keeps, and for the same reason: a failure message that merely
// mentions a conflict must not contribute a path.
func archiveLandedConflictPaths(out string) int {
	seen := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		parts := strings.SplitN(line, archiveLandedConflictFieldSep, archiveLandedConflictFieldCount)
		if len(parts) < archiveLandedConflictFieldCount {
			continue
		}
		path := strings.TrimSpace(parts[1])
		if path == "" {
			continue
		}
		seen[path] = true
	}
	return len(seen)
}

// archiveLandedCountPaths counts the non-empty lines of a `git diff --name-only`.
func archiveLandedCountPaths(out string) int {
	n := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) != "" {
			n++
		}
	}
	return n
}

// ArchiveLandedRowLine renders ONE row as the operator-facing line — the ONE
// renderer, so the report and any future caller cannot disagree about what a row
// says (Rule 13).
func ArchiveLandedRowLine(r ArchiveLandedRow) string {
	line := fmt.Sprintf("%-9s %s", r.Verdict, r.Branch)
	if r.Reason != "" {
		line += "  " + r.Reason
	}
	return line
}

// ArchiveLandedReport renders the arm's result: one line per branch, then the
// tally. A scan failure is rendered as the failure it is, never as a clean zero
// (Rule 15).
func ArchiveLandedReport(res ArchiveLandedResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "archive landed-ref reclaim: %s\n", res.Repo)
	if res.Err != "" {
		fmt.Fprintf(&b, "  SCAN FAILED: %s\n", res.Err)
		return b.String()
	}
	if len(res.Rows) == 0 {
		b.WriteString("  clean — no undecided " + TaskGroundBranchPrefix + "* branch is left in this repo\n")
		return b.String()
	}
	for _, r := range res.Rows {
		fmt.Fprintf(&b, "  %s\n", ArchiveLandedRowLine(r))
	}
	fmt.Fprintf(&b, "  archived=%d kept=%d skipped=%d\n", res.Archived, res.Kept, res.Skipped)
	return b.String()
}
