package tools

// run_artifact.go — WHICH BINARY EXECUTED THIS ROW, recorded on the ledger row
// at the moment execution starts.
//
// THE DEFECT THIS ANSWERS (epic 01a20b01, measured 2026-11-24). A commit landing
// on master and the rebuild of bin/gopi are two events with a gap between them —
// measured at 8 seconds in one window and 123 seconds in another (`06b86ac33`
// entered master at 08:42:13; bin/gopi still attested `1c732e16c` until a
// `make build` at 08:44:33). A row claimed inside that gap is executed by the
// PRE-fix binary, so its verdict and its test conclusions are statements about
// code that is no longer master — and BOTH ends read green. Nothing lied; the
// ledger simply had no column for "which artifact ran this row", so the fact was
// not recorded anywhere a reader would look.
//
// WHAT IS FIXED HERE IS THE SILENCE, NOT THE WINDOW. The window cannot be closed
// by a record; it closes when somebody rebuilds, and the machinery that rebuilds
// after a landing already ticks (mergerPassCloseLoop → serveRebuildAfterMerge →
// RebuildAfterMerge). Adding a resident watcher on bin/gopi's mtime would be a
// new persistent dependency that COVERS the problem up (Rule 35) — the same shape
// as the retired cron autostarter. So this file writes a fact and prints it, and
// the operator decides.
//
// WHERE THE IDENTITY COMES FROM: the ARTIFACT ITSELF, never `git rev-parse HEAD`.
// Rule: a checkout's HEAD is a fact about the checkout, and the deployed binary
// is routinely built from another one (the measured 01a20a87 shape: a worker
// running /home/user/work/GoPi/bin/gopi executed a surface its own ground's
// source could not explain). The revision is read through
// sessionevent.ArtifactIdentityOf, which resolves stdlib debug/buildinfo first
// and the linker's declaration only where the toolchain stamped nothing — the ONE
// precedence rule `gopi version` already prints, so the ledger row and the
// version report cannot disagree (Rule 14).
//
// AND THE DISTANCE IS MEASURED WITH THE MACHINERY THAT ALREADY EXISTS
// (deploy_drift.go): versionMatches for "does the artifact follow the tip",
// deployDriftCommitsApart for the two distances, and DeployDriftRef.Verdict() /
// CountsAsStale() for the words. This file assembles those primitives; it does
// not re-derive the arithmetic (Rule 13: a second copy of a comparison is the
// defect the repo's gates exist to stop).
//
// NOTHING HERE EVER FAILS A RUN. Every measurement that cannot be taken is a
// STATED field on the record (Rule 15), the stamp is best-effort at the claim
// write, and no caller reads this record to gate anything. The rejection question
// — "may a stale artifact refuse the claim?" — is answered in the record itself
// (RunArtifactRecord.RefusalConsidered / RefusalVerdict) and NOT implemented,
// because a refusal armed on every landing would stop the whole queue after every
// commit until somebody rebuilt, which is a worse failure than the silence.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nickhuang99/gopi/internal/sessionevent"
	gopiversion "github.com/nickhuang99/gopi/internal/version"
)

// tasksRunArtifactColumnName is the ledger column carrying the run-artifact
// record (JSON). One name, referenced by the schema literal, the ALTER
// migration, the rebuild copy, the row projection and the one writer
// (Rule 1b/13: a column name is never typed inline twice).
//
// It is TEXT DEFAULT ” rather than a set of scalar columns because the record
// is a MEASUREMENT with a variable shape (an unmeasured record has a reason and
// no distances; a measured one has distances and no reason), and a NULL/” column
// is the honest "this row predates the column, or was never claimed by a build
// that measured" (Rule 15a: absent is not zero).
const tasksRunArtifactColumnName = "run_artifact"

// RunArtifactVerdict* are the words this record can say about the binary that ran
// a row. Four of them are deploy_drift.go's own vocabulary (reused verbatim, so a
// reader of `gopi version --drift` and a reader of `task show` cannot be told two
// different things about the same artifact); the fifth is this record's arm for
// "the measurement could not be taken at all".
const (
	// runArtifactVerdictUnmeasured — nothing was measured: no repo resolved, the
	// revision is not an object there, or the distances were unreadable. The
	// record then carries Reason, never a zero that would read as "follows".
	runArtifactVerdictUnmeasured = "unmeasured"

	// runArtifactVerdictFollows / Behind / Ahead / Diverged are
	// DeployDriftVerdictFollows / …Behind / …Ahead / …Diverged, re-exported
	// through this file's own names because the RECORD persists them as wire
	// format and a later reader must not depend on deploy_drift.go's print
	// vocabulary staying identical. They are assigned from those constants (see
	// runArtifactVerdictOf), never typed a second time.
	runArtifactVerdictFollows  = DeployDriftVerdictFollows
	runArtifactVerdictBehind   = DeployDriftVerdictBehind
	runArtifactVerdictAhead    = DeployDriftVerdictAhead
	runArtifactVerdictDiverged = DeployDriftVerdictDiverged
)

// The stated reasons a run-artifact measurement is absent. Named, because the
// operator's next action depends on WHICH one it was, and because a bare sentence
// at the site is the shape Rule 1 forbids.
const (
	// runArtifactNoRepoReason — the claim was made from a directory that is not
	// inside a git work tree, so there is no master tip to measure the artifact
	// against. The record still carries the artifact's OWN revision, which is
	// the half that does not need a repo.
	runArtifactNoRepoReason = "the claim was made from a directory that is not inside a git work tree, so there is no master tip to measure against"
	// runArtifactNoRevisionReason — the artifact attests no revision (an absent
	// stamp, or a build from a dirty tree, which drops the revision on purpose:
	// rebuild.go's binaryVersion states the same rule for the version report).
	runArtifactNoRevisionReason = "the running artifact attests no revision, so there is nothing to measure against the master tip"
	// runArtifactRevNotInRepoReason — the artifact's revision is not an object
	// in the repo that was measured, so the two are from different lines of
	// history and no distance between them exists.
	runArtifactRevNotInRepoReason = "the artifact's revision is not an object in the measured repo, so no distance to its master tip exists"
	// runArtifactTipUnreadableReason — the repo could not resolve
	// refs/heads/master (no master, a shallow/partial checkout, an unreadable
	// object store).
	runArtifactTipUnreadableReason = "the measured repo cannot resolve its master tip, so no distance was measured"
	// runArtifactDistanceUnreadableReason — both ends resolved but the commit
	// distance came back unreadable.
	runArtifactDistanceUnreadableReason = "the commit distance between the artifact and the master tip could not be read"
	// runArtifactGapUnreadableReason — the distance was measured but the PATH LIST
	// of the gap could not be read, so "does the gap touch production code" is
	// unknown. It is NOT recorded as false: an unread list must not read as "the
	// gap is harmless" (Rule 15).
	runArtifactGapUnreadableReason = "the commit distance was measured but the changed paths of the gap could not be read, so whether it touches production code is unknown"
	// runArtifactRepoSourceClaimDir names WHERE the measured repo came from, so a
	// reader is never left to guess which checkout the master tip belongs to.
	runArtifactRepoSourceClaimDir = "the directory this claim was made from"
)

// runArtifactGapPathPrefixes are the package roots whose changes make a stale
// artifact MATTER — the same two roots the test suite's own freshness guard
// compares (`productionSourcesChangedSince` reads `-- cmd internal`), because
// those are the directories that become the shipped binary. A stale artifact
// behind a docs-only or devdoc-only commit is stale and HARMLESS, and saying so
// is what stops the warning from becoming noise the operator learns to skip.
var runArtifactGapPathPrefixes = []string{"cmd", "internal"}

// runArtifactGapPathLimit bounds the path list PERSISTED in the record. The list
// exists so a reader can see the shape of the gap, not so the ledger can carry a
// 400-file commit — the count is recorded separately and stays exact.
const runArtifactGapPathLimit = 5

// RunArtifactRecord is the persisted measurement: which artifact executed this
// row, how far it was from the master tip when the row started, and whether that
// distance touches the code that becomes the binary.
//
// EVERY FIELD IS ABSENT-OR-STATED, never zeroed: a record with Verdict ==
// runArtifactVerdictUnmeasured carries Reason and no distances; a measured one
// carries both distances and no Reason (Rule 15/15a).
type RunArtifactRecord struct {
	// Exe is the executable this process IS (os.Executable) — the fact that makes
	// "which file ran this row" answerable after the process is gone.
	Exe string `json:"exe,omitempty"`
	// Revision is what the ARTIFACT ITSELF attested, and Source says which party
	// said so (sessionevent.ArtifactSource*). Never `git rev-parse HEAD`: that
	// answers about a checkout, and the binary is routinely built from another.
	Revision string `json:"revision,omitempty"`
	// Source is the provenance of Revision — the sessionevent discriminant,
	// carried verbatim so a reader can tell an ATTESTED stamp (the toolchain
	// inspected a checkout) from a DECLARED one (the linker's word).
	Source string `json:"source"`
	// Repo is the checkout whose master tip the artifact was measured against,
	// and RepoSource says how that checkout was chosen.
	Repo       string `json:"repo,omitempty"`
	RepoSource string `json:"repoSource,omitempty"`
	// Tip is the master tip measured at claim time (refs/heads/master of Repo).
	Tip string `json:"tip,omitempty"`
	// Verdict is one of the runArtifactVerdict* values.
	Verdict string `json:"verdict"`
	// Ahead / Behind are the commit distances between Revision and Tip. Behind >
	// 0 with Ahead == 0 is the ordinary "the artifact predates the tip" case.
	Ahead  int `json:"ahead"`
	Behind int `json:"behind"`
	// GapPaths is the first few paths the gap changed under the production roots,
	// and GapPathCount the exact number. Both are recorded only for the plain
	// BEHIND case (see runArtifactGapPaths for why the other arms cannot have a
	// simple prefix gap).
	GapPaths     []string `json:"gapPaths,omitempty"`
	GapPathCount int      `json:"gapPathCount,omitempty"`
	// TouchesProduction is the ONE criterion that decides whether this staleness
	// is worth the operator's attention: the gap changed a non-test .go file under
	// cmd/ or internal/. GapUnmeasured says the list could not be read at all —
	// and it is NOT folded into TouchesProduction, because "I could not look" and
	// "I looked and it was harmless" are different facts (Rule 15).
	TouchesProduction bool `json:"touchesProduction"`
	GapUnmeasured     bool `json:"gapUnmeasured,omitempty"`
	// Reason states why the measurement is absent; "" when it was taken.
	Reason string `json:"reason,omitempty"`
	// MeasuredAt is the wall-clock epoch second of the measurement.
	MeasuredAt float64 `json:"measuredAt"`
	// RefusalConsidered records that the rejection question was ASKED and
	// answered, so a later reader does not have to re-derive whether the silence
	// was an oversight. RefusalVerdict carries the answer.
	RefusalConsidered bool   `json:"refusalConsidered"`
	RefusalVerdict    string `json:"refusalVerdict,omitempty"`
}

// runArtifactRefusalVerdict is this record's answer to "should a stale gap REFUSE
// the claim?" — decided and NOT implemented, with its criterion stated.
//
// THE CRITERION. A refusal is only worth having if (a) it fires rarely enough
// that the queue keeps moving, and (b) the work it stops would actually be wrong.
// Measured against this system: the gap between a landing and the rebuild is the
// NORMAL state of a host that lands commits faster than it rebuilds (the same
// window was measured at 8 s and at 123 s within one day), so a refusal keyed on
// "behind" alone fires after EVERY landing — and the queue stops until a human
// rebuilds. That is Rule 35's own failure shape: an outer layer that stops work
// instead of telling you about it. Narrowing to TouchesProduction narrows the
// frequency but not the failure: the row that must run to FIX the stale binary is
// itself a row, and a refusal would stop exactly that one.
//
// So the answer is: measure it, record it, PRINT it loudly, and leave the
// decision with the operator — who has the one fact the mechanism lacks (whether
// the rebuild is coming). The record keeps the criterion so a future run that
// wants an opt-in refusal has the judgement, not just the absence.
const runArtifactRefusalVerdict = "not implemented: a refusal keyed on a stale gap fires after every landing (the gap is the normal state of a host that lands faster than it rebuilds, measured at 8s and 123s in one day) and would stop the queue — including the row that carries the rebuild — until a human intervened; the fact is measured, stored and printed instead, and an opt-in refusal would have to be scoped to TouchesProduction AND exempt the rebuild lane"

// runArtifactClaimRepo resolves the checkout the artifact is measured against:
// the directory the claim was made from, when it is inside a git work tree.
// ok=false means the claim was made somewhere that is not a work tree (a session
// directory, a scratch dir), and the record then STATES that (Rule 15).
//
// WHY NOT the row's deliverable.repo: reading it here would put a second ledger
// handle inside the claim's own write transaction, and the claim is on the
// critical path of every dispatch. The claim directory is the fact this process
// can read for free, and it is recorded with its own source so no reader has to
// guess which checkout the tip belongs to.
func runArtifactClaimRepo() (string, bool) {
	dir, err := os.Getwd()
	if err != nil || strings.TrimSpace(dir) == "" {
		return "", false
	}
	out, err := repoSweepGit(dir, "rev-parse", "--is-inside-work-tree")
	if err != nil || strings.TrimSpace(out) != "true" {
		return "", false
	}
	// The work tree's TOP level, not the subdirectory the caller stands in: a
	// claim made from cmd/agent must be measured against the same master tip as
	// one made from the repo root.
	top, err := repoSweepGit(dir, "rev-parse", "--show-toplevel")
	if err != nil || strings.TrimSpace(top) == "" {
		return "", false
	}
	return strings.TrimSpace(top), true
}

// RunArtifactEvidence measures this process's artifact against the master tip of
// the checkout the claim was made from. It NEVER returns an error and never
// writes anything: every arm that cannot be measured is a stated field, because
// the caller is a claim that must proceed either way.
func RunArtifactEvidence() RunArtifactRecord {
	// THE ARTIFACT'S OWN IDENTITY. os.Executable is the process reading this
	// file; a failure is a stated absence (empty path), never a guess.
	self, err := os.Executable()
	if err != nil {
		self = ""
	}
	return RunArtifactEvidenceAt(self)
}

// RunArtifactEvidenceAt is the SAME measurement with the artifact as a PARAMETER
// (deploy_drift.go's DeployDriftAt precedent): the operator's question is
// routinely about a file that is not the running process — the deployed
// /usr/local/bin/gopi beside a build that is not it, or an older build kept as
// evidence — and a second copy of the measurement would be the drift Rule 14
// forbids. RunArtifactEvidence is this function applied to the running binary.
func RunArtifactEvidenceAt(exePath string) RunArtifactRecord {
	rec := RunArtifactRecord{
		MeasuredAt:        float64(time.Now().Unix()),
		RefusalConsidered: true,
		RefusalVerdict:    runArtifactRefusalVerdict,
	}
	rec.Exe = strings.TrimSpace(exePath)
	rec.Revision, rec.Source = runArtifactIdentityOf(rec.Exe)
	if rec.Revision == "" {
		rec.Verdict = runArtifactVerdictUnmeasured
		rec.Reason = runArtifactNoRevisionReason
		return rec
	}
	repo, ok := runArtifactClaimRepo()
	if !ok {
		rec.Verdict = runArtifactVerdictUnmeasured
		rec.Reason = runArtifactNoRepoReason
		return rec
	}
	rec.Repo = repo
	rec.RepoSource = runArtifactRepoSourceClaimDir
	// THE MASTER TIP, through the SAME ref name deploy_drift.go measures first
	// (Refs[0] is refs/heads/<IntegrationBranchName>) — one spelling of "the
	// integration branch", never a second literal here.
	ref := "refs/heads/" + IntegrationBranchName
	tip, err := repoSweepGit(repo, "rev-parse", ref)
	if err != nil || strings.TrimSpace(tip) == "" {
		rec.Verdict = runArtifactVerdictUnmeasured
		rec.Reason = runArtifactTipUnreadableReason
		return rec
	}
	rec.Tip = strings.TrimSpace(tip)
	// The artifact's revision must be an OBJECT here before any distance means
	// anything: an unattested/foreign revision yields two zero distances, and a
	// zero that is printed as "follows" is exactly the false-clean deploy_drift.go
	// exists to remove.
	if _, err := repoSweepGit(repo, "cat-file", "-e", rec.Revision+"^{commit}"); err != nil {
		rec.Verdict = runArtifactVerdictUnmeasured
		rec.Reason = runArtifactRevNotInRepoReason
		return rec
	}
	ahead, behind, derr := deployDriftCommitsApart(repo, rec.Revision, ref)
	if derr != nil {
		rec.Verdict = runArtifactVerdictUnmeasured
		rec.Reason = runArtifactDistanceUnreadableReason
		return rec
	}
	rec.Ahead, rec.Behind = ahead, behind
	// The verdict comes from DeployDriftRef's own method over the fields just
	// measured — the print site and the deploy-drift report read ONE decision
	// (Rule 14), so `task show` and `gopi version --drift` cannot disagree about
	// the same artifact.
	measured := DeployDriftRef{Ref: ref, Tip: rec.Tip, Ahead: rec.Ahead, Behind: rec.Behind,
		Follows: versionMatches(rec.Revision, rec.Tip)}
	rec.Verdict = measured.Verdict()
	if measured.CountsAsStale() {
		rec.GapPaths, rec.GapPathCount, rec.TouchesProduction, rec.GapUnmeasured =
			runArtifactGapPaths(repo, rec.Revision, rec.Tip, rec.Ahead)
	}
	return rec
}

// runArtifactIdentityOf resolves the revision of the artifact at exePath, and
// the crucial property is that it ASKS THAT FILE — never this process.
//
// THE DEFECT THIS GUARDS (measured on this probe's first real run, 2026-11-24):
// the first draft called sessionevent.ArtifactIdentityOf for every path, but that
// function resolves out of runtime/debug.BuildInfo, which is THIS PROCESS's own
// build info — so pointing the seam at an older binary silently reported the
// CURRENT revision. The operator's question ("did this row run on the tip?") got
// the answer to a different question, which is the exact false-clean this epic
// exists to remove: "I measured it" while measuring something else.
//
// Two arms, and only two:
//
//   - the RUNNING executable — buildinfo is both correct and free (it IS this
//     binary), so the session's own resolver answers, with its precedence rule;
//   - ANY OTHER PATH — the file must be EXECUTED and asked (rebuild.go's
//     binaryVersionAt runs `<artifact> --version` and parses the shared report
//     format), because a path on disk says nothing about what is compiled into it.
//
// The comparison is on the RESOLVED path (os.Executable and a caller's argument
// can spell the same file two ways), and an unresolvable self is treated as "not
// self" — asking the file is always the safe arm, and it is the honest one.
func runArtifactIdentityOf(exePath string) (revision, source string) {
	exePath = strings.TrimSpace(exePath)
	if exePath == "" {
		return "", sessionevent.ArtifactSourceAbsent
	}
	if self, err := os.Executable(); err == nil && sameArtifactPath(self, exePath) {
		id := sessionevent.ArtifactIdentityOf(self, gopiversion.Revision)
		rev := strings.TrimSpace(id.Revision)
		if rev != "" {
			return rev, id.Source
		}
		return "", sessionevent.ArtifactSourceAbsent
	}
	// ANOTHER FILE: ask it. binaryVersionAt returns ("", "", false) for a path
	// that is not there or does not answer, which is the stated absence below,
	// never a fallback to this process's identity.
	display, rev, dirty := binaryVersionAt(filepath.Dir(exePath), exePath)
	if strings.TrimSpace(rev) == "" {
		// A dirty artifact drops its revision on purpose (rebuild.go states the
		// rule for the version report); the absence is recorded with the reason
		// the caller attaches, not invented here.
		_ = display
		return "", sessionevent.ArtifactSourceAbsent
	}
	_ = dirty
	// The provenance of a value parsed out of the artifact's OWN report is the
	// toolchain's stamp when the report carried one — the report is
	// `<name> <rev>` and the revision group existing at all means some party
	// stamped it. Marking it declared would understate what was verified.
	return rev, sessionevent.ArtifactSourceToolchainVCS
}

// sameArtifactPath compares two spellings of an artifact path by resolved
// identity: cleaned absolute forms first (cheap, no syscall), then EvalSymlinks
// so a symlinked deployment (/usr/local/bin/gopi → a build tree's bin/gopi) is
// recognized as the same file it points at.
func sameArtifactPath(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, erra := filepath.EvalSymlinks(a)
	rb, errb := filepath.EvalSymlinks(b)
	if erra != nil || errb != nil {
		return false
	}
	return ra == rb
}

// runArtifactGapPaths lists what the gap between the artifact and the tip
// changed under the PRODUCTION roots, and reports whether that list could be read
// at all.
//
// IT ANSWERS ONLY FOR THE PLAIN "BEHIND" CASE (Ahead == 0). With foreign commits
// on the artifact side the "gap" is not a prefix of anybody's history — a
// rev-list count still says a number, but "the commits master has that the
// artifact lacks" describes a divergent line rather than a missing fix, so a path
// list would invite exactly the wrong conclusion. Those arms return (nil, 0,
// false): the verdict already says AHEAD/DIVERGED, and no false "touches
// production" is manufactured.
func runArtifactGapPaths(repo, rev, tip string, ahead int) (paths []string, count int, touches, unmeasured bool) {
	if ahead != 0 {
		return nil, 0, false, false
	}
	rangeSpec := rev + baseClaimRangeSep + tip
	args := append([]string{"diff", "--name-only", rangeSpec, "--"}, runArtifactGapPathPrefixes...)
	out, err := repoSweepGit(repo, args...)
	if err != nil {
		return nil, 0, false, true
	}
	all := make([]string, 0, 8)
	for _, line := range strings.Split(out, "\n") {
		p := strings.TrimSpace(line)
		if p == "" || !runArtifactPathIsProduction(p) {
			continue
		}
		all = append(all, p)
	}
	count = len(all)
	touches = runArtifactGapTouches(count, false)
	if count > runArtifactGapPathLimit {
		all = all[:runArtifactGapPathLimit]
	}
	return all, count, touches, false
}

// runArtifactGapTouches is the ONE decision "does this gap matter", stated once
// because TWO writers feed the same field and a second site is how the two arms
// drift apart.
//
// THE DEFECT THAT PRODUCED THIS FUNCTION (measured 2026-11-24, this file's own
// probe): the gap listed three production paths and the record said
// TouchesProduction=false, so the warning line stayed silent — the record KNEW
// the gap was harmful and printed "harmless" beside it. The path list was
// populated and the flag, which the warning predicate actually reads, was never
// written. Two facts about one measurement, only one written: the epic's own
// failure shape, one layer in.
//
// An unread list is NOT harmless (Rule 15): the caller passes unmeasured=true and
// this returns false, letting GapUnmeasured carry the unknown — runArtifactWarns
// then warns on the unknown, and nothing here pretends it looked.
func runArtifactGapTouches(count int, unmeasured bool) bool {
	if unmeasured {
		return false
	}
	return count > 0
}

// runArtifactPathIsProduction reports whether a changed path is one whose content
// becomes the shipped binary: under one of the production roots and not a test
// file. `_test.go` is excluded for the reason the suite's freshness guard excludes
// it — a test-only change cannot alter the behaviour the row's verdict is about.
func runArtifactPathIsProduction(path string) bool {
	if strings.HasSuffix(path, "_test.go") {
		return false
	}
	for _, root := range runArtifactGapPathPrefixes {
		if strings.HasPrefix(path, root+"/") {
			return true
		}
	}
	return false
}

// taskRunArtifactStampJSON renders the record for the ledger write. A record that
// cannot be encoded would silently store "" (indistinguishable from "this row
// predates the column"), so a failure states itself in the stored value instead:
// the caller's UPDATE proceeds either way, and the row carries the absence WITH
// its reason (Rule 15).
func taskRunArtifactStampJSON(rec RunArtifactRecord) string {
	blob, err := json.Marshal(rec)
	if err != nil {
		fallback := RunArtifactRecord{Verdict: runArtifactVerdictUnmeasured,
			Reason: "the run-artifact record could not be encoded: " + err.Error()}
		blob, _ = json.Marshal(fallback) //stylegate:ignore the fallback record carries no structure that can fail to encode (five strings and a bool)
	}
	return string(blob)
}

// decodeRunArtifact reads a stored blob. ok=false means the row records nothing
// (legacy row, or never claimed by a build that measured); a blob that does not
// parse is reported as an unmeasured record WITH the reason, never silently
// dropped — "the ledger says something I cannot read" and "the ledger says
// nothing" are different facts about a row.
func decodeRunArtifact(blob string) (RunArtifactRecord, bool) {
	blob = strings.TrimSpace(blob)
	if blob == "" {
		return RunArtifactRecord{}, false
	}
	var rec RunArtifactRecord
	if err := json.Unmarshal([]byte(blob), &rec); err != nil {
		return RunArtifactRecord{Verdict: runArtifactVerdictUnmeasured,
			Reason: "the stored run-artifact record is unreadable: " + err.Error()}, true
	}
	return rec, true
}

// renderRunArtifactLines renders the record for `task show`. It prints NOTHING for
// a row that records none, so a pre-column row (and every row that never got
// claimed by a measuring build) keeps exactly the output it had — the absence of
// the line is not a lie, it is a row that predates the measurement.
//
// WHEN THE RECORD IS PRESENT IT IS ALWAYS PRINTED, including the unmeasured arms:
// that is the whole point — the operator must be able to tell "this row ran on
// the master tip" from "nobody looked".
func renderRunArtifactLines(blob string) string {
	rec, ok := decodeRunArtifact(blob)
	if !ok {
		return ""
	}
	var b strings.Builder
	line := func(label, val string) {
		b.WriteString("run_artifact_" + label + ": " + strings.TrimRight(val, "\n") + "\n")
	}
	rev := rec.Revision
	if rev == "" {
		rev = "(" + sessionevent.ArtifactSourceAbsent + ")"
	}
	source := rec.Source
	if source == "" {
		source = sessionevent.ArtifactSourceAbsent
	}
	line("revision", rev+"  ("+source+")")
	if rec.Exe != "" {
		line("exe", rec.Exe)
	}
	if rec.Tip != "" {
		line("master_tip", rec.Tip)
	}
	line("verdict", rec.Verdict+runArtifactVerdictDetail(rec))
	if rec.Reason != "" {
		line("reason", rec.Reason)
	}
	if rec.Verdict == runArtifactVerdictBehind || rec.Verdict == runArtifactVerdictDiverged {
		line("gap", runArtifactGapPhrase(rec))
	}
	line("measured_at", formatTaskTime(rec.MeasuredAt))
	return b.String()
}

// runArtifactVerdictDetail spells the distances beside the verdict word, so the
// line answers "how far" without a second lookup.
func runArtifactVerdictDetail(rec RunArtifactRecord) string {
	switch rec.Verdict {
	case runArtifactVerdictFollows, runArtifactVerdictUnmeasured:
		return ""
	case runArtifactVerdictBehind:
		return " (the artifact is " + itoaSmall(rec.Behind) + " commit(s) behind the tip it was measured against)"
	case runArtifactVerdictAhead:
		return " (the artifact carries " + itoaSmall(rec.Ahead) + " commit(s) the tip does not — not stale, from another line)"
	case runArtifactVerdictDiverged:
		return " (" + itoaSmall(rec.Ahead) + " ahead / " + itoaSmall(rec.Behind) + " behind — the artifact and the tip share a base and then part)"
	}
	return ""
}

// runArtifactGapPhrase states whether the gap touched production code — the ONE
// criterion that makes a stale artifact worth waking somebody for.
func runArtifactGapPhrase(rec RunArtifactRecord) string {
	switch {
	case rec.GapUnmeasured:
		return "UNKNOWN — " + runArtifactGapUnreadableReason
	case rec.GapPathCount == 0:
		return "does not touch cmd/ or internal/ production sources — stale, but the gap cannot change this row's behaviour"
	default:
		head := "TOUCHES cmd/ and internal/ production sources"
		if rec.GapPathCount > len(rec.GapPaths) {
			head += " (" + itoaSmall(rec.GapPathCount) + " path(s), first " + itoaSmall(len(rec.GapPaths)) + " listed"
		} else {
			head += " (" + itoaSmall(rec.GapPathCount) + " path(s)"
		}
		head += ": " + strings.Join(rec.GapPaths, ", ") + ")"
		return head
	}
}

// itoaSmall renders a small non-negative int without pulling strconv into this
// file's imports for one call site (the values here are commit counts and slice
// lengths, never large).
func itoaSmall(n int) string {
	if n == 0 {
		return "0"
	}
	if n < 0 {
		return "-" + itoaSmall(-n)
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

// RunArtifactWarningLine renders the ONE loud line a dispatch prints when the
// binary about to execute the row is behind a master tip that changed production
// code. It returns "" when there is nothing worth saying — a fresh artifact, an
// unmeasured one (that is `task show`'s business, not a warning), or a gap that
// cannot change behaviour.
//
// WHY IT IS A WARNING AND NOT A REFUSAL: see runArtifactRefusalVerdict. The line
// must be unmissable (it is prefixed so a log reader scanning for it finds it) and
// must name the three facts an operator acts on: which revision ran, which tip it
// was measured against, and that the gap touches the code that becomes the binary.
func RunArtifactWarningLine(rec RunArtifactRecord) string {
	if !runArtifactWarns(rec) {
		return ""
	}
	return "WARN run-artifact: this run executes " + runArtifactShort(rec.Revision) +
		" but the master tip was " + runArtifactShort(rec.Tip) + " when the row was claimed (" +
		itoaSmall(rec.Behind) + " commit(s) behind); the gap " + runArtifactGapPhrase(rec) +
		" — this row's verdict and its test results are statements about the OLDER code. Rebuild before trusting them."
}

// runArtifactWarns is the ONE predicate behind the warning, stated once so a test
// and the print site cannot disagree about when the line appears.
func runArtifactWarns(rec RunArtifactRecord) bool {
	if rec.Verdict != runArtifactVerdictBehind && rec.Verdict != runArtifactVerdictDiverged {
		return false
	}
	if rec.GapUnmeasured {
		// UNKNOWN is not a reason to stay quiet: the operator cannot tell a
		// harmless gap from a harmful one, and this warning exists precisely so
		// that question stops being invisible.
		return true
	}
	return rec.TouchesProduction
}

// runArtifactShortWidth is how much of a revision this record's WARNING line
// carries. It is a VALUE, not a second definition of the display width:
// version.ShortRevisionLenText is the ONE statement of that width, and the
// package's own test asserts these two agree — so this cannot drift into "the
// warning shows 8 chars while `gopi version` shows 12" (Rule 1: a named
// constant, never a bare literal at the slice site).
const runArtifactShortWidth = 12

// runArtifactShort renders a revision at the width gopi's displays carry, through
// the ONE named constant — a second width computed at a print site would let
// `task show` and `gopi version` print the same commit two different ways.
// runArtifactShort renders the short form used in the warning line.
func runArtifactShort(rev string) string {
	rev = strings.TrimSpace(rev)
	width := runArtifactShortWidth
	if len(rev) <= width {
		return rev
	}
	return rev[:width]
}

// taskStampRunArtifact measures this process's artifact and writes the record
// onto ONE row — the moment the row's execution begins.
//
// IT IS BEST-EFFORT AND ITS FAILURE IS STATED, never silent (Rule 15): the row is
// already claimed when this runs, so returning an error would abort a dispatch
// that is otherwise correct — and the fact that matters (a row whose record could
// not be written) is reported to the run's stderr, which is where the operator's
// log reader already looks. The returned record is still the MEASURED one, so a
// caller that prints a warning does not lose its answer to a ledger failure.
func TaskStampRunArtifact(taskID string) (RunArtifactRecord, error) {
	rec := RunArtifactEvidence()
	blob := taskRunArtifactStampJSON(rec)
	ctx := context.Background()
	db, err := openTasksDB(ctx, memoryDBPath())
	if err != nil {
		return rec, fmt.Errorf("task: stamp run artifact %s: %w", taskID, err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx,
		`UPDATE tasks SET `+tasksRunArtifactColumnName+` = ? WHERE task_id = ?`, blob, taskID); err != nil {
		return rec, fmt.Errorf("task: stamp run artifact %s: %w", taskID, err)
	}
	return rec, nil
}

// TaskRunArtifact reads the record a row carries. ok=false means the row records
// none (a legacy row, or one claimed by a build that did not measure); an
// unreadable ledger is an ERROR, because "the ledger could not be read" and "the
// row records nothing" are different facts and only one of them is about the row.
func TaskRunArtifact(taskID string) (RunArtifactRecord, bool, error) {
	taskID = taskIDNormalize(taskID)
	ctx := context.Background()
	db, err := openTasksDBReadOnly(ctx, memoryDBPath())
	if err != nil {
		return RunArtifactRecord{}, false, fmt.Errorf("task run artifact: open ledger: %w", err)
	}
	defer db.Close()
	t, err := taskByID(ctx, db, taskID)
	if err != nil {
		return RunArtifactRecord{}, false, fmt.Errorf("task run artifact: read row %s: %w", taskID, err)
	}
	if t == nil {
		return RunArtifactRecord{}, false, fmt.Errorf("task run artifact: no task with task_id=%q", taskID)
	}
	rec, ok := decodeRunArtifact(t.RunArtifact)
	return rec, ok, nil
}
