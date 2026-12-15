// archive_backlog_classify.go — the archived set as a CLASSIFICATION rather
// than a listing, and the re-dispatchable subset inside it.
//
// WHY THIS EXISTS. The reason-less backlog check (ArchiveReasonlessBacklog)
// answers ONE cell of a two-dimensional question: "reason-less AND owner row
// decided". It deliberately narrows to decided rows, and its own doc says why
// (a branch whose owner row says failed/cancelled is legible from the row). The
// measured consequence of that narrowing is the rest of the corpus: on the real
// repo 137 branches are archived, 133 carry no reason, and the overwhelming
// majority have NO owner row at all — they render `(none) (unknown)` and are
// reported by NOTHING. A branch in that group can hold a finished deliverable
// and no surface will ever say so.
//
// So this face classifies EVERY archived branch on three axes, and reports the
// intersection an operator can ACT on:
//
//	reason   x  owner row            x  landing
//	--------    ------------------     -------------------------------
//	recorded    decided (completed/    landed  (tip is in the integration ref,
//	            verified)              --      or its added paths are all present)
//	absent      open (any other        missing (tip is not, and the paths it
//	            status)                --      added are absent from the ref)
//	--          no row at all          unknown (the question could not be asked)
//
// The actionable set is `<absent or recorded> x decided x missing`: an owner row
// that says the work FINISHED, over a branch whose work is NOWHERE. That is the
// "important work buried without an audit trail" class stated as a list instead
// of a rumour, and each row carries the one command that re-arms it.
//
// COST DISCIPLINE (Rule 27). This face is explicit-invocation only
// (`gopi task archive --check`). It is NOT wired into `gopi merge --status`,
// which runs on every merger tick: one `merge-base` probe per archived branch is
// affordable on demand and is not affordable per tick.
package tools

import (
	"fmt"
	"sort"
	"strings"
)

// archiveRowNoOwnerLabel is what the classification prints when no ledger row
// names the branch. Spelled once here (Rule 1b/14); the merge-status face spells
// the same absence its own way for its own column layout, and both are honest
// about it being an ABSENCE rather than a status.
const archiveRowNoOwnerLabel = "(none)"

// archiveLiveNoReasonLabel is what the reason column says for a LIVE branch: it
// was never archived, so the archive-reason axis does not apply to it. One
// spelling (Rule 1b/13) — the report and any future face read this same text.
const archiveLiveNoReasonLabel = "not archived"

// The SOURCE of a classification row: which namespace it was enumerated from.
// Named constants (Rule 1b/13) because the report prints them and the coverage
// predicate counts them — one spelling, so a reader can subtract a column and
// get the same answer the totals were computed from.
const (
	// archiveSourceArchiveTag is a ref under refs/tags/archive/ — a branch that
	// was DECIDED and deleted; the tag is what keeps its tip alive.
	archiveSourceArchiveTag = "archive-tag"
	// archiveSourceBranch is a ref under refs/heads/ — a LIVE branch that has not
	// been decided at all. Before this source existed the report could not name
	// one (defect 01a262ef).
	archiveSourceBranch = "heads"
)

// ArchiveRowClass is one branch, classified on the three axes. It is the unit of
// the report and (in the actionable set) the unit of a re-dispatch.
//
// A row is EITHER an archived branch (Source archiveSourceArchiveTag, Tag set) OR
// a live branch (Source archiveSourceBranch, Tag empty). The two share the axis
// columns on purpose — the question "is its work on the integration ref?" is the
// same question for both — and differ in what the absence of an archive reason
// MEANS, which is why ReasonLess reads Source rather than the field alone.
type ArchiveRowClass struct {
	Branch string
	Tag    string
	// Source is which namespace this row came from (archiveSourceArchiveTag /
	// archiveSourceBranch).
	Source string
	// Reason is the recorded reason code, or "" when the record is absent. The
	// operator-facing text for "" is ArchiveReasonMissingLabel, exactly as the
	// merge-status face renders it (Rule 13: one spelling per fact).
	Reason string
	// OwnerTaskID / OwnerStatus are the owning ledger row, empty when none names
	// the branch.
	OwnerTaskID string
	OwnerStatus string
	// Land is the landing verdict (ArchiveLandLanded / Missing / Unknown).
	Land ArchiveLandVerdict
}

// Live reports whether this row is a branch still in refs/heads/ — undecided, so
// its absence from the archive namespace is the NORMAL state and not a defect.
func (c ArchiveRowClass) Live() bool { return c.Source == archiveSourceBranch }

// ReasonLess reports whether an ARCHIVED branch carries no recorded reason. A
// live branch is not reason-less: it was never archived, so no reason was owed.
// Counting it would inflate the one figure an operator watches (defect 01a262ef
// made this figure equal the tag count; a live row counted here would make it a
// different wrong number, which is not a fix).
func (c ArchiveRowClass) ReasonLess() bool {
	return !c.Live() && strings.TrimSpace(c.Reason) == ""
}

// SourceCell renders the source column at a fixed width so the three axis
// columns stay aligned across both namespaces.
func (c ArchiveRowClass) SourceCell() string { return fmt.Sprintf("%-11s", c.Source) }

// OwnerDecided reports whether the owning row says the work FINISHED. It reads
// the ONE predicate the refusal gate, the sweep line and the backlog check all
// read (archiveOwnerDecided — Rule 13), so "decided" cannot mean two things.
func (c ArchiveRowClass) OwnerDecided() bool { return archiveOwnerDecided(c.OwnerStatus) }

// OwnerOpen reports whether a ledger row names the branch and does NOT say the
// work finished — a row still being carried, or one the ledger decided against.
func (c ArchiveRowClass) OwnerOpen() bool {
	return strings.TrimSpace(c.OwnerTaskID) != "" && !c.OwnerDecided()
}

// OwnerAbsent reports whether NO ledger row names the branch.
func (c ArchiveRowClass) OwnerAbsent() bool { return strings.TrimSpace(c.OwnerTaskID) == "" }

// OwnerCell renders the owner column: the row and its status, or the explicit
// absence — never an empty field a reader would take for a parsing failure.
func (c ArchiveRowClass) OwnerCell() string {
	if c.OwnerAbsent() {
		return archiveRowNoOwnerLabel
	}
	return c.OwnerTaskID + " (" + c.OwnerStatus + ")"
}

// ReasonCell renders the reason column, naming the absence in the same words
// the merge-status face uses. A LIVE branch was never archived, so no reason is
// owed and the cell says so in its own words rather than borrowing the archive
// namespace's "no reason recorded" (which would read as a defect).
func (c ArchiveRowClass) ReasonCell() string {
	if c.Live() {
		return archiveLiveNoReasonLabel
	}
	if c.ReasonLess() {
		return ArchiveReasonMissingLabel
	}
	return c.Reason
}

// LandCell renders the landing column.
func (c ArchiveRowClass) LandCell() string {
	switch c.Land.Verdict {
	case ArchiveLandLanded:
		return ArchiveLandLandedLabel
	case ArchiveLandMissing:
		return ArchiveLandMissingLabel
	default:
		return ArchiveLandUnknownLabel
	}
}

// ArchiveBacklogClass is the classified branch population: every archived branch
// AND every live branch, in the namespace's stable order, plus the counts each
// face renders and the coverage verdict that says whether the population is
// actually complete.
type ArchiveBacklogClass struct {
	Repo string
	Rows []ArchiveRowClass
	// IntegrationRef is the ref the landing question was asked of, named so a
	// reader can tell which of this repo's two "is it on master?" answers
	// decided (integration_claim_target.go). Empty when it could not be resolved.
	IntegrationRef string
	// LandErr says the landing question could NOT be asked (the bulk added-path
	// read failed). It is kept so the report can say "land-unmeasured" out loud
	// rather than presenting an all-Unknown table as a measured one (Rule 15).
	LandErr string
	// HeadsErr says the refs/heads scan could NOT be taken. It is carried so the
	// report can say "the live branch population is unmeasured" out loud instead
	// of silently printing a census of the archive namespace alone — the exact
	// defect (01a262ef) this face was fixed for (Rule 15).
	HeadsErr string
	// HeadsRefs / HeadsExcluded: how many branch refs the scan read, and how many
	// of them the exclusion criterion set aside (named in HeadsExcluded below).
	// Kept as numbers as well as names because the coverage predicate counts them
	// and a reader must be able to re-derive the count.
	HeadsRefs   int
	HeadsParsed int
	// HeadsExcluded names the integration refs the criterion excluded, so nothing
	// is dropped silently.
	HeadsExcluded []string
	// Malformed lists the companion-namespace refs the reason scan had to SKIP
	// because they do not point at a blob (measured defect 01a143b4: one
	// commit-typed ref used to abort the whole scan). They are carried in the
	// report rather than folded into a per-row "no reason", because a record
	// that could not be READ is not a record that was never WRITTEN (Rule 15).
	Malformed []ArchiveReasonMalformed
}

// ReasonLessCount is how many archived branches carry no recorded reason — the
// figure the operator had to grep out of the raw listing, reported by the
// surface that knows it.
func (b ArchiveBacklogClass) ReasonLessCount() int {
	n := 0
	for _, r := range b.Rows {
		if r.ReasonLess() {
			n++
		}
	}
	return n
}

// BuriedUnlanded returns the RE-DISPATCHABLE set: branches whose owning row says
// the work FINISHED while the work itself is not on the integration branch.
//
// It admits BOTH reason states deliberately. A recorded reason can itself say
// "this was a mistake" (ArchiveReasonHandMistake) or "the intent landed
// elsewhere" (ArchiveReasonSuperseded) — neither of which is evidence that the
// WORK landed, so filtering on the reason would hide exactly the rows this face
// exists to surface. The landing verdict is the only axis that speaks to whether
// the deliverable is reachable, and it is the axis that decides here.
func (b ArchiveBacklogClass) BuriedUnlanded() []ArchiveRowClass {
	var out []ArchiveRowClass
	for _, r := range b.Rows {
		if r.OwnerDecided() && r.Land.Verdict == ArchiveLandMissing {
			out = append(out, r)
		}
	}
	return out
}

// ClassifyArchiveBacklog classifies every branch of repo that either namespace
// can name: the ARCHIVED branches (refs/tags/archive/, decided and deleted) and
// the LIVE ones (refs/heads/, undecided — the population this face was blind to
// until defect 01a262ef). It reads both namespaces through their existing
// readers, resolves the owning rows through the existing pick, resolves the
// integration ref through the ONE resolver, and asks the landing question of
// both populations with the bulk added-path instrument.
//
// A FAILURE ON THE LEDGER, REASON-RECORD OR ARCHIVE-NAMESPACE READ IS RETURNED,
// never folded into an empty or clean classification (Rule 15). The refs/heads
// read is carried instead of returned — ArchiveBacklogClass.HeadsErr — because
// the archive half is still a truthful report without it, and what must not
// happen is the reverse: a HEADLESS census that reads like a complete one. The
// coverage predicate refuses that, so the two together are the honest shape.
func ClassifyArchiveBacklog(repo string) (ArchiveBacklogClass, error) {
	entries, err := archiveNamespaceEntries(repo)
	if err != nil {
		return ArchiveBacklogClass{}, err
	}
	reasons, malformed, err := archiveReasonRecords(repo)
	if err != nil {
		return ArchiveBacklogClass{}, err
	}
	owners, err := archiveBranchOwners()
	if err != nil {
		return ArchiveBacklogClass{}, err
	}
	tips, err := ArchiveEntriesForRepo(repo)
	if err != nil {
		return ArchiveBacklogClass{}, err
	}
	tipOf := make(map[string]string, len(tips))
	for _, t := range tips {
		tipOf[t.Branch] = t.TipSHA
	}

	out := ArchiveBacklogClass{Repo: repo, IntegrationRef: IntegrationClaimTargetRef(repo), Malformed: malformed}
	heads, headsErr := archiveHeadEntries(repo)
	if headsErr != nil {
		out.HeadsErr = headsErr.Error()
	}
	out.HeadsRefs, out.HeadsParsed, out.HeadsExcluded = heads.lines, heads.parsed, heads.excluded

	landEntries := entriesOf(entries, tipOf)
	// The LIVE half joins the same landing question, and it must: "is this
	// branch's work already on the integration ref?" is the question that tells
	// an in-flight branch from a merged one that nobody deleted.
	landEntries = append(landEntries, heads.live...)
	// The bulk read is asked for the MISS-set alone, and its absence is read
	// carefully: no miss-set means every tip is already in the integration ref
	// (a MEASURED all-landed answer, not a failure), while a miss-set whose read
	// returned nothing IS a failure — and it must be reported, never rendered as
	// "nothing is missing" (Rule 15).
	var probe func(string) []string
	if tips := ArchiveTipsForLandCheck(repo, out.IntegrationRef, landEntries); len(tips) > 0 {
		if probe = ArchiveLandProbe(repo, out.IntegrationRef, tips); probe == nil {
			out.LandErr = archiveLandReadFailedText
		}
	}
	land := ArchiveLandFunc(repo, out.IntegrationRef, probe, landEntries)
	for _, e := range entries {
		o := owners[e.branch]
		out.Rows = append(out.Rows, ArchiveRowClass{
			Branch: e.branch, Tag: e.tag, Source: archiveSourceArchiveTag,
			Reason:      ArchiveTagReason(reasons[e.branch]),
			OwnerTaskID: o.taskID, OwnerStatus: o.status,
			Land: land[e.branch],
		})
	}
	for _, e := range heads.live {
		o := owners[e.Branch]
		out.Rows = append(out.Rows, ArchiveRowClass{
			Branch: e.Branch, Source: archiveSourceBranch,
			OwnerTaskID: o.taskID, OwnerStatus: o.status,
			Land: land[e.Branch],
		})
	}
	sort.Slice(out.Rows, func(i, j int) bool {
		if out.Rows[i].Source != out.Rows[j].Source {
			return out.Rows[i].Source < out.Rows[j].Source
		}
		return out.Rows[i].Branch < out.Rows[j].Branch
	})
	return out, nil
}

// LiveCount / ArchivedCount are the per-namespace populations. They exist as two
// numbers rather than one because the defect this face was fixed for was that
// the ONE figure it printed was exactly the tag count (Rule 5: a census whose
// population is one namespace must not be reported as if it were both).
func (b ArchiveBacklogClass) LiveCount() int { return len(b.rowsOf(archiveSourceBranch)) }

func (b ArchiveBacklogClass) ArchivedCount() int { return len(b.rowsOf(archiveSourceArchiveTag)) }

func (b ArchiveBacklogClass) rowsOf(source string) []ArchiveRowClass {
	var out []ArchiveRowClass
	for _, r := range b.Rows {
		if r.Source == source {
			out = append(out, r)
		}
	}
	return out
}

// ArchiveCoverage is the answer to "does this report really cover every branch?",
// with the reason when it does not. It is a STRUCT rather than a bool so the
// sentence the report prints is the same fact the exit code is computed from
// (Rule 13: one predicate, two readers).
type ArchiveCoverage struct {
	Complete bool
	// Missing names, in the operator's words, what the population is short of.
	Missing string
	// Finding says whether this shortfall is ITSELF a defect the exit code must
	// act on, as distinct from a shortfall that only suppresses the claim.
	//
	// THE TWO EFFECTS ARE SEPARATE ON PURPOSE, and this repository measured the
	// difference. "every branch accounted for" is a claim about what the scan
	// READ; a non-zero exit is a claim about what the operator must FIX. Folding
	// the second into the first is how a healthy repo is reported as broken:
	// `gopi task archive <branch> --reason <code>` decides the branch and then
	// REMOVES the head it decided (archive_ref_reclaim.go's delete arm), so
	// "refs/heads/ holds nothing but the integration ref" is this face's own
	// END STATE, not a residue. The pre-adaptation arm counted it as a finding,
	// which made `--check` exit 1 forever after a successful remediation —
	// measured: cmd/agent's TestArchiveCLICheckReproducesAndClearsTheBacklog,
	// `--check still red after remediation: exit status 1`.
	Finding bool
}

// coverage decides whether both namespaces were READ and produced a population.
//
// FIVE ways to be incomplete, and each exists because it is a way a scan looks
// clean while having measured nothing (Rule 15; the archive namespace's own
// vacuums are what this repository keeps re-learning):
//
//	① the refs/heads read FAILED — the live population is unmeasured, so the
//	  report cannot speak for it at all;
//	② the refs/heads read returned no LINE — an empty namespace is a measurement
//	  ("this repo has no branch refs") and a census over it claims nothing;
//	③ some line of that namespace could not be PARSED — the read saw refs it
//	  could not interpret, so its population is a lower bound, not a count;
//	④ the population is EMPTY — both reads answered and named nothing. A census
//	  of nothing is not a census;
//	⑤ the LIVE population is EMPTY while the archived one is not — the epic's
//	  "与目标集合交集为 0" arm. It STILL refuses the claim ("every branch
//	  accounted for" does not print over a population with no live branch; the
//	  honest sentence names the namespace that WAS measured), because a repo
//	  whose work branches live somewhere else (another checkout, a peer, the
//	  publish repo) reads exactly like this and a green sentence would say
//	  "nothing is in flight" about a repo the scan never reached. It is NOT a
//	  FINDING here, though, and that half was adapted rather than copied: this
//	  repository's archive channel removes the head it decided, so an empty live
//	  population is the healthy END STATE of a fully remediated repo. See
//	  ArchiveCoverage.Finding for the measurement that forced the split.
func (b ArchiveBacklogClass) coverage() ArchiveCoverage {
	if b.HeadsErr != "" {
		return ArchiveCoverage{Missing: "the refs/heads/ namespace could not be read: " + b.HeadsErr, Finding: true}
	}
	if b.HeadsRefs == 0 {
		return ArchiveCoverage{Missing: "the refs/heads/ namespace scan returned no ref at all", Finding: true}
	}
	if gap := b.HeadsRefs - b.HeadsParsed; gap > 0 {
		return ArchiveCoverage{
			Missing: fmt.Sprintf("the refs/heads/ scan read %d ref line(s) and could not parse %d of them", b.HeadsRefs, gap),
			Finding: true,
		}
	}
	if len(b.Rows) == 0 {
		// A census of NOTHING is a finding, not a clean answer: the scan read both
		// namespaces and named no branch at all, so "nothing is buried" is a claim
		// over an empty population. This arm keeps its exit code (defect).
		return ArchiveCoverage{Missing: "both namespaces were read and the branch population is empty", Finding: true}
	}
	// ARM ⑤, ADAPTED — and this is the one place the export's arm had to change
	// shape rather than be copied, so the WHY is written out in full.
	//
	// WHAT THE EXPORT ARM SAID: "the LIVE population is EMPTY while the archived
	// one is not" ⇒ INCOMPLETE COVERAGE, and INCOMPLETE COVERAGE counted as a
	// finding (non-zero exit). That reading is right about the CLAIM and wrong
	// about the EXIT CODE in this repository, and the difference is measured:
	//
	// `gopi task archive <branch> --reason <code>` decides the branch and then
	// REMOVES the head it decided (archive_ref_reclaim.go's delete arm), so
	// "refs/heads/ holds nothing but the integration refs" is this face's own
	// END STATE after a successful remediation — not a residue, and not a defect
	// to engineer. Counting it as a finding made `--check` exit 1 forever once
	// the backlog was cleared, which the shipped CLI contract test caught:
	// cmd/agent TestArchiveCLICheckReproducesAndClearsTheBacklog,
	// `--check still red after remediation: exit status 1`.
	//
	// SO THE TWO EFFECTS ARE SPLIT, and neither is dropped:
	//	• the CLAIM is still refused — "every branch accounted for" does not print
	//	  over a population with no live branch, and the honest variant names the
	//	  namespace that WAS measured. A reader who points that sentence at "which
	//	  branches are in flight" gets the true answer ("none are") instead of a
	//	  silent green.
	//	• the EXIT CODE stays 0 — a healthy, fully remediated repo is not an
	//	  operator action item. Finding=false is what says so.
	//
	// The arms that ARE defects keep Finding=true above: an unreadable
	// refs/heads/ is unmeasured (not empty), and an unparsable line is a lower
	// bound (not a count). Those are the shapes where silence would be a lie.
	if b.LiveCount() == 0 {
		return ArchiveCoverage{
			Missing: fmt.Sprintf(
				"refs/heads/ holds no branch besides the integration ref(s) (%d excluded), so this census accounts for the ARCHIVED namespace only",
				len(b.HeadsExcluded)),
			Finding: false,
		}
	}
	return ArchiveCoverage{Complete: true}
}

// Coverage exposes the same predicate to a caller that must report it without
// rendering (the CLI's exit code and any test asserting the sentence).
func (b ArchiveBacklogClass) Coverage() ArchiveCoverage { return b.coverage() }

// entriesOf projects the namespace entries into the land check's shape.
func entriesOf(entries []archiveNamespaceEntry, tipOf map[string]string) []ArchiveEntry {
	out := make([]ArchiveEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, ArchiveEntry{Tag: e.tag, Branch: e.branch, TipSHA: tipOf[e.branch], Subject: e.subject})
	}
	return out
}

// archiveLandReadFailedText is the ONE spelling of "the landing question could
// not be asked" (Rule 1b/14), rendered by the classification report.
const archiveLandReadFailedText = "the branch's added-path read could not be taken"

// ArchiveBacklogClassReport renders the classification for a terminal: the
// per-branch triple, then the counted sets an operator acts on. A check whose
// output does not name the branches is unreadable; a check whose output does not
// COUNT the classes cannot be watched over time (Rule 5).
//
// THE COVERAGE SENTENCE IS A CLAIM, AND IT IS GATED (epic 01a262ef constraint 8).
// "every branch accounted for" may be printed by ONE branch of this function —
// the one where coverage() says both namespaces were READ and produced a
// population. Every other path prints what is MISSING, in the same position, and
// counts as a finding so an incomplete census goes RED rather than green — with
// the one documented exception that is not a census failure at all but this
// command's own end state (ArchiveCoverage.Finding). The
// pre-fix code printed the claim unconditionally over a population that excluded
// every live branch; that is the defect, and a sentence nothing computes is the
// reason it survived.
//
// The second return is the number of findings the CLI exits non-zero on. The
// re-dispatchable set counts once per row, and an INCOMPLETE COVERAGE counts as
// one finding on its own WHEN coverage() says it is one: a report that cannot
// say what it counted is a finding independent of what it counted. The ONE
// exception is documented on ArchiveCoverage.Finding — a repo whose refs/heads/
// carries nothing but the trunk is this command's own END STATE, since archiving
// a branch removes the head it decided. It refuses the CLAIM and stays green.
func ArchiveBacklogClassReport(repo string) (string, int, error) {
	cls, err := ClassifyArchiveBacklog(repo)
	if err != nil {
		return "", 0, err
	}
	var b strings.Builder
	findings := len(cls.BuriedUnlanded())
	cov := cls.coverage()

	fmt.Fprintf(&b, "archive classification: %s\n", repo)
	if !cov.Complete {
		// The uncovered census is REPORTED, not truncated: a reader must see what
		// was measured even when the population is short, or the only two states
		// they can tell apart are "green" and "silence". Whether it also makes the
		// CLI red is the coverage struct's OWN field — the read shortfall and the
		// remediation shortfall are different answers (see ArchiveCoverage.Finding).
		fmt.Fprintf(&b, "  INCOMPLETE COVERAGE: %s\n", cov.Missing)
		if cov.Finding {
			findings++
		}
	}
	if len(cls.Rows) == 0 && cov.Complete {
		// Unreachable by construction (coverage() refuses an empty population),
		// kept as the readable answer for a caller that asks again after a fix.
		b.WriteString("  clean — no branch is tagged out of the merge queue\n")
		return b.String(), findings, nil
	}
	fmt.Fprintf(&b, "  ref for the landing question: %s\n", cls.IntegrationRef)
	if cls.LandErr != "" {
		fmt.Fprintf(&b, "  WARNING: %s — every landing verdict below is %s\n", cls.LandErr, ArchiveLandUnknownLabel)
	}
	fmt.Fprintf(&b, "  %d branch(es): %d archived (refs/tags/archive/), %d live (refs/heads/)\n",
		len(cls.Rows), cls.ArchivedCount(), cls.LiveCount())
	if len(cls.HeadsExcluded) > 0 {
		fmt.Fprintf(&b, "  excluded integration ref(s), not live work: %s\n", strings.Join(cls.HeadsExcluded, ", "))
	}
	fmt.Fprintf(&b, "  %d reason-less, %d decided-owner, %d not-landed, %d decided-and-not-landed\n",
		cls.ReasonLessCount(), cls.countDecided(), cls.countLand(ArchiveLandMissing),
		len(cls.BuriedUnlanded()))
	// THE ONE GATED SENTENCE. Its truth is coverage(), not the shape of the loop.
	if cov.Complete {
		b.WriteString("  (reason × owner × landing; every branch accounted for)\n")
	} else {
		fmt.Fprintf(&b, "  (reason × owner × landing; NOT every branch accounted for — %s)\n", cov.Missing)
	}
	for _, r := range cls.Rows {
		fmt.Fprintf(&b, "    %s %s — %s — %s — %s\n", r.SourceCell(), r.Branch, r.ReasonCell(), r.OwnerCell(), r.LandCell())
		// THE VERDICT'S OWN EVIDENCE sits under the verdict, not only in the
		// re-dispatch section below: a NOT LANDED carried by a branch nobody owns
		// (no row, so not "buried") would otherwise print the word and nothing
		// else. Both arms render here through ONE function (Rule 13).
		b.WriteString(renderArchiveLandEvidence(r.Land, archiveLandEvidenceIndent))
	}
	b.WriteString(cls.renderBuriedUnlanded())
	if n := cls.ReasonLessCount(); n > 0 {
		fmt.Fprintf(&b, "  %d reason-less archive(s): record a reason with\n"+
			"    gopi task archive <branch> --reason <code> [--override-completed]\n", n)
	}
	return b.String(), findings, nil
}

// renderBuriedUnlanded renders the RE-DISPATCHABLE set — the section an operator
// acts on, and the only one where the report gives a next command per row: the
// namespace's own documented un-archive (removing the tag re-arms the branch),
// which is the ONE revival path (task_merge.go's build-gate element 6 spells the
// same command).
func (b ArchiveBacklogClass) renderBuriedUnlanded() string {
	rows := b.BuriedUnlanded()
	if len(rows) == 0 {
		return "  none buried-and-unlanded: every decided owner row's work is on the integration ref\n"
	}
	var out strings.Builder
	fmt.Fprintf(&out, "  %d decided-but-NOT-LANDED deliverable(s) — the work finished, the branch is out of\n"+
		"  every merge path, and its work is on the integration ref NOWHERE:\n", len(rows))
	for _, r := range rows {
		fmt.Fprintf(&out, "    %s — task %s (%s) — %s\n", r.Branch, r.OwnerTaskID, r.OwnerStatus, r.ReasonCell())
		if len(r.Land.MissingPaths) > 0 {
			fmt.Fprintf(&out, "      absent from %s: %s\n", r.Land.Ref, strings.Join(r.Land.MissingPaths, ", "))
		}
		out.WriteString(renderArchiveLandEvidence(r.Land, archiveLandEvidenceIndent))
		// THE ROUTE DIFFERS BY NAMESPACE, and it is the route that makes the row
		// actionable. An ARCHIVED branch was decided and deleted: its one revival is
		// removing the tag. A LIVE branch was never archived, so there is no tag to
		// remove — the work is still in refs/heads/ and the route is to merge it
		// (or decide it), which is what a re-dispatch row asks somebody to do.
		if r.Live() {
			fmt.Fprintf(&out, "      re-dispatch: merge %s (the branch is still in refs/heads/, undecided)\n", r.Branch)
			continue
		}
		fmt.Fprintf(&out, "      re-dispatch: %s\n", fmt.Sprintf(buildGateReviveCmdFmt, r.Tag))
	}
	out.WriteString("  (re-dispatch = file a task against the buried work, or re-arm the branch by\n" +
		"   removing its archive tag — the TWO routes, neither of which edits the tag's commit)\n")
	return out.String()
}

func (b ArchiveBacklogClass) countDecided() int {
	n := 0
	for _, r := range b.Rows {
		if r.OwnerDecided() {
			n++
		}
	}
	return n
}

func (b ArchiveBacklogClass) countLand(v string) int {
	n := 0
	for _, r := range b.Rows {
		if r.Land.Verdict == v {
			n++
		}
	}
	return n
}
