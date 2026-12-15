package tools

// task_delivery_proof.go — THE DELIVERY-PROOF CRITERION AT CLOSE-OUT: a
// success terminal status is a CLAIM THE WRITE PATH MUST PROVE.
//
// INCIDENT (row 01a163df-a105-71b8-a297-680c5d35d093, measured 2026-10-22).
// The row reads `status: completed`, its deliverable is
//
//	{"branch":"master","repo":"/home/user/work/gopi",
//	 "worktree":"/home/user/workspace/01a163df-a105-71b8-a297-680c5d35d093"}
//
// and the ground it names is a CLONE-channel workspace whose three commits
// never reached the delivery point:
//
//	$ git -C <ground> log --oneline -1        → f26ab6f
//	$ git -C <ground> rev-parse origin/master → 882c645
//	$ git -C <ground> rev-list --left-right --count origin/master...HEAD
//	  0	3
//
// The writeback was performed by a surviving CHILD process (its wrapper pid
// was already gone) at the row's exact `ended_at`. Every surface that renders
// a terminal row rendered this one exactly like a delivered one: the status
// word asserted work that exists nowhere but in a directory nobody will merge.
//
// WHY THE EXISTING ARMS DO NOT COVER IT.
//
//   - `reclaimRunTrackedDirtRefusal` / `reclaimRunResidueRefusal` measure the
//     run's WORKTREE for uncommitted dirt. Here the work WAS committed — to
//     the ground. Committed and undelivered is exactly the state they pass.
//   - `deliverableTipRefusal` asks whether a tip is reachable from SOME ref.
//     The ground's own `refs/heads/master` holds f26ab6f, so the answer is
//     yes, and it is a true answer to a different question.
//
// THE CRITERION. For a row that CLAIMS a delivery (`completed`/`verified`) and
// records a deliverable branch, ask: is the TIP THE RUN PRODUCED contained in
// the DESTINATION THE ROW DECLARED?
//
//	tip         the ground's HEAD (the commit the run actually made), falling
//	            back to the tip the removal-audit sink recorded when the
//	            ground is already gone.
//	destination origin/<branch> — the clone channel's delivery point, read
//	            from the ground's own tracking ref (a clone channel refreshes
//	            it on every round's `pull --rebase`, and a successful `push`
//	            updates it in place), falling back to the recorded repo's
//	            origin/<branch>. The row's `repo` alone is deliberately not the
//	            primary: a client host's refs/heads/master is a MANUAL ref that
//	            goes stale by design (devdoc/integration-claim-ref-staleness.md,
//	            memory #9146), so a judgement anchored on it would refuse
//	            legitimate closes.
//
// THREE-VALUED, and Unknown is NEVER collapsed (memory #3342/#3339): a row
// whose ground, tip or destination cannot be read is RECORDED, never refused.
// A guard that refuses what it cannot see wedges the ledger.
//
// TWO ARMS PER (tip, destination) PAIR, because this repo LANDS WORK BY
// CHERRY-PICK/REBASE ("adoption: merge <branch>"): ancestry
// (`merge-base --is-ancestor`) and PATCH EQUIVALENCE (`git cherry`, no line
// marked `+`). Refusing on independence alone would refuse exactly the closes
// the merger performed correctly.
//
// AND A THIRD ARM, FOR THE REWRITE THE SECOND CANNOT SEE (measured 2026-10-27,
// row 01a17a67-f272-7cdf-adc1-2485d7a73a33). The clone channel delivers with
// `pull --rebase` then `push`, so a run's commits are REPLAYED onto a
// destination that has MOVED. Two different things then happen to them:
//
//	(a) A PURE REBASE keeps every patch identical — git recomputes a hunk into
//	    the same lines and `git patch-id --stable` answers the same id, which
//	    `git cherry` ALSO reports as present. Measured on the row's own pair:
//	      $ git -C <ground> show 50b57f8 | git patch-id --stable
//	      f9fbd4d125307209c7ed86ff924cba530eb8090f 50b57f896edd...
//	      $ git -C <master> show 5e3ce2e18 | git patch-id --stable
//	      f9fbd4d125307209c7ed86ff924cba530eb8090f 5e3ce2e18df16...   <- identical
//	      $ git -C <ground> cherry ecce621cd HEAD
//	      - 50b57f896ecdd560ed4ed882157dfce8bf25d6bf          <- PRESENT
//	    The `git cherry` arm already answers this one, and it is the arm that
//	    keeps the criterion independent of commit identity.
//
//	(b) A REBASE THAT RE-DERIVED THE CONTENT changes the patch itself — a
//	    regenerated table measured against a moved base is the shape — and then
//	    NO patch comparison can ever match. Measured on the row's second commit:
//	      $ git -C <ground> show 34f8039 | git patch-id --stable
//	      cb843035253d6a3f453a6d12a5a1f72c76d7c7d2 34f803948994...
//	      $ git -C <master> show ecce621cd | git patch-id --stable
//	      4f1ab5bf8c7ccb089452d1922b8aa56c5994f586 ecce621cdfa1...   <- DIFFERENT
//	      $ git -C <ground> cherry ecce621cd HEAD
//	      + 34f80394899406c2e3e00bf35f055b35cd48c092          <- ABSENT
//
// For (b) the honest witness is not the content but the DELIVERY: the channel
// pushed, and it recorded that it did. So this arm accepts ONE further piece of
// evidence, and only in this precise shape:
//
//	the row carries the channel's own landed record for THIS branch, naming the
//	very tip this run produced (TaskDeliveryRecordLanded).
//
// It cannot rescue an undelivered row — a run whose push never landed has no
// such record, and the arm reads `false` — and it deliberately does not accept a
// record naming some OTHER tip, because "this row was delivered once" is not
// "THIS commit was delivered".
//
// AND NO SEPARATE PATCH-ID ARM WAS ADDED, because one already runs: `git cherry`
// IS a patch-id comparison (it computes `git patch-id --stable` for both sides
// and matches ids). Measured before writing one, on a pair with NO common
// ancestor at all — the case a commit-based comparison could not answer:
//
//	$ git -C <ground> cherry refs/remotes/origin/master <tip>
//	- 7c8e0f0a79d3eec9c3bdbb0e65573ead843b16b5     ← classified, ancestors or not
//
// A second arm computing the same ids would be a re-implementation of the arm
// above (Rule 35's "prefer what already runs"), and it would have bought nothing
// for the row at hand: its second commit's patch id CHANGED across the rebase
// (cb84303… → 4f1ab5b…), so no id comparison could ever have matched it.
//
// WHAT IT DOES NOT DO: it deletes nothing, restores nothing, pushes nothing
// and moves no ref. It is a READ at the one write choke point.

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/nickhuang99/gopi/internal/cliverbs"
	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/devworkspace"
	"github.com/nickhuang99/gopi/internal/removalaudit"
)

// The criterion's names (Rule 1b/13: one spelling each, referenced everywhere).
const (
	// deliveryProofOwedEvent is the attributed trail record for a REFUSED
	// delivery claim: the row is still open and its trail says why.
	deliveryProofOwedEvent = "delivery-proof-owed"
	// DeliveryProofUnverifiedEvent is the trail record for a write this arm
	// could not judge. It is the loud half of Rule 15: the row closed
	// unproven, and that fact is on its trail rather than in nobody's memory.
	DeliveryProofUnverifiedEvent = "delivery-proof-unverified"
	// DeliveryProducedNothingEvent is the trail record for a REFUSED close whose
	// cause is the fourth value: the arm MEASURED that this run produced no
	// commit, so there is nothing to deliver and the success terminal is
	// refused. It is its own name on purpose — `delivery-proof-unverified`
	// means "no proof was produced" (a waiver, an abstention) and a reader must
	// be able to tell a measured zero from an unproven claim without parsing a
	// sentence (Rule 15). It is a member of verdictTrailEventNames, so
	// `task show` renders it.
	DeliveryProducedNothingEvent = "delivery-proof-produced-nothing"
	// deliveryProofAllowEnv is the operator's escape, in the same shape as
	// GOPI_TASK_DIRTY_CLOSEOUT_ALLOW: the refusal becomes a loud RECORD, so
	// "proven" and "let through by decision" stay distinguishable on the row.
	// It is an ALIAS of config.TaskDeliveryProofAllowEnv (Rule 14: the catalog
	// row says `gopi --help-env` lists this escape, and a help row that names a
	// name this reader does not read would be a documented knob nothing
	// consumes — the literal is declared once, in internal/config, and every
	// consumer references it).
	deliveryProofAllowEnv = config.TaskDeliveryProofAllowEnv
	// deliveryProofOriginRemote is the delivery point's remote name. The
	// clone channel's push and pull both address it, so its tracking refs are
	// the only destination the channel itself maintains.
	deliveryProofOriginRemote = "origin"
	// deliveryProofCherryAbsentMark / ...PresentMark are the two line prefixes
	// `git cherry` emits: `+` = the patch is ABSENT upstream, `-` = present.
	deliveryProofCherryAbsentMark  = "+"
	deliveryProofCherryPresentMark = "-"
	// deliveryProofMarker is the phrase a refusal carries, so an operator (or
	// a test) matches it without knowing the words around it.
	deliveryProofMarker = "its deliverable is not at the destination it declared"
	// deliveryProofFullSHALen is the length of a full object name — the shape
	// `git ls-remote`'s first column must have before this arm measures
	// against it (a short or decorated answer is not an object name).
	deliveryProofFullSHALen = 40
	// DeliveryLandedRecordPrefix / …From / …At / …Detail introduce ONE landed
	// record's detail: "<prefix><branch><from><ground><at><tip><detail><rest>".
	// They are the record's GRAMMAR, exported in the same block as the event
	// name so the writer (the clone channel's delivery leg) and the reader
	// (this arm) can never drift (Rules 1b/14).
	DeliveryLandedRecordPrefix = devworkspace.CloneChannelPrefix + "delivered "
	DeliveryLandedRecordFrom   = " from "
	DeliveryLandedRecordAt     = " at "
	DeliveryLandedRecordDetail = " — "
	// deliveryProofRefreshTimeout bounds the ONE refresh fetch this arm runs
	// before judging (deliveryProofRefreshDestination). It is the same budget the
	// close-out chain already gives its git reads (reclaimGitTimeout), referenced
	// rather than re-typed (Rule 1/2): a second number for "how long may git take
	// here" is a knob nobody would keep in step.
	deliveryProofRefreshTimeout = reclaimGitTimeout
	// deliveryProofRefreshRefspec is the standard tracking-ref refresh: every
	// branch of the delivery point into refs/remotes/<remote>/*. A narrower
	// refspec (the row's own branch) is REFUSED BY GIT when that branch does not
	// exist upstream — and for a clone-channel row it usually does not (the
	// channel pushes the INTEGRATION branch while the row records `task/<id>`),
	// so a narrow refspec would fail loudest exactly on the rows that need the
	// refresh. A wildcard asks for nothing that is not already a tracking ref's
	// business.
	deliveryProofRefreshRefspec = "+refs/heads/*:" + refsRemotesPrefix + deliveryProofOriginRemote + "/*"
	// deliveryProofLandedRecordScanLimit bounds how many of the row's landed
	// records this reader looks at: a row that was delivered more than this many
	// times is not a question this arm answers, and the newest records are the
	// ones that matter (the query orders by id DESC).
	deliveryProofLandedRecordScanLimit = 32
	// deliveryProofSchemelessUserBound is how far into a remote URL this arm
	// looks for a `user@` prefix before deciding the string is a local PATH. A
	// path may legitimately contain `@` (a home directory named after an
	// address), and rewriting such a path would make two different repositories
	// compare equal — the one direction of error this canonicaliser must not
	// make. The bound is the same order as a host name, which is the only thing
	// that can precede `@` in a spelling this arm recognises.
	deliveryProofSchemelessUserBound = 64
	// deliveryProofGroundDeclineNoTaskID / …NoSha / …NoRepo / …OtherRepo
	// are the FOUR reasons the ground-removal witness refuses a record that
	// names a tip. They are constants because the reader composes them into the
	// note the operator reads (Rule 14), and a test asserts on WHICH refusal
	// fired rather than on prose someone later rewords.
	//
	// NoSha is its own reason and not folded into NoTaskID: "this row's ground
	// left NO record" and "it left a record that carries no tip" are different
	// facts with different remedies (a re-run versus a look at why the recorder
	// fired without a tip), and answering the first for the second sends a reader
	// looking for a record that is already there.
	deliveryProofGroundDeclineNoTaskID  = "no removal-audit record names this row's ground"
	deliveryProofGroundDeclineNoSha     = "its removal-audit record carries no tip at all"
	deliveryProofGroundDeclineNoRepo    = "its removal-audit record names no repository for the tip"
	deliveryProofGroundDeclineOtherRepo = "the tip it records belongs to a DIFFERENT repository"
	// deliveryProofLandingMergedIntoToken / …EngineActionToken are the two
	// substrings the CLASS ② LANDING LEG appends to its landed record
	// (cmd/agent/devworkspace_channel.go's landPushedTaskBranch, via
	// deliveryProofLocalLandingMergedIntoFmt / …EngineActionFmt): the
	// destination it merged into, its tip BEFORE, and the merge engine's own
	// action word. A record carrying the arm row and a non-empty before-tip is
	// the channel stating that the merge HAPPENED in a NAMED repository — which
	// is the fact that justifies asking that repository's own integration ref
	// (deliveryProofLocalLandingDestination). Rule 1b: the tokens are read by
	// this arm and written by that leg, so they are spelled once, here.
	deliveryProofLandingMergedIntoToken   = " — AND MERGED into "
	deliveryProofLandingEngineActionToken = ", engine action \""
	// deliveryProofLocalLandingBaseFieldSep separates the integration branch name
	// from the destination path inside that record's landing clause.
	deliveryProofLocalLandingBaseFieldSep = " ("
	// deliveryProofLocalLandingPathFieldSep separates the destination path from
	// the `<before> → <after>` pair inside the same clause.
	deliveryProofLocalLandingPathFieldSep = ": "
	// deliveryProofLocalLandingRefFieldSep separates the before-tip from the
	// after-tip inside the same pair (the channel's own arrow spelling).
	deliveryProofLocalLandingRefFieldSep = " → "
)

// THE THREE VALUES (row 01a183fa, measured 2026-10-29). They are the criterion's
// whole vocabulary, and each names a DIFFERENT epistemic state:
//
//	deliveryProofConfirmed   the work IS at a destination this arm measured.
//	deliveryProofAbsent      the work is PROVABLY not at a destination this arm
//	                         MEASURED — every arm ran and every one answered no,
//	                         on evidence that was actually read.
//	deliveryProofUnverified  the question could not be answered (Rule 15: a
//	                         reader that could not look says so).
//
// THE DEFECT THIS VOCABULARY REPAIRS, in the row's own words. The arm used to
// answer `undelivered` after a content arm that never RAN ("The content
// comparison could not be completed against … (its objects are not readable
// here), so this verdict rests on the ancestry and patch arms alone"), in a
// sentence whose own parenthetical named the destination as the SAME SHA as the
// tip being judged — and wrote the deterministic sentence "its deliverable is not
// at the destination it declared". An UNMEASURED question was reported as a
// measured NO, so a row whose work had landed was refused, left `in_progress`,
// its ground unreleased and its worker reported failed.
//
// The old names are kept as ALIASES, not as a second vocabulary: the two states
// they distinguished by NAME are now distinguished by the arm's own `Measured`
// set (deliveryProofOutcome), which is the fact the sentence must be built from.
const (
	deliveryProofConfirmed  = "confirmed"
	deliveryProofAbsent     = "absent"
	deliveryProofUnverified = "unverified"
	// deliveryProofDelivered / deliveryProofUndelivered are the pre-rename
	// spellings, still referenced by tests and by readers outside this file.
	deliveryProofDelivered   = deliveryProofConfirmed
	deliveryProofUndelivered = deliveryProofAbsent
	// deliveryProofUnknown is every non-answer: the arm's default, and what a
	// row whose destination could not be read at all is left with.
	deliveryProofUnknown = deliveryProofUnverified
	// deliveryProofProducedNothing is the FOURTH value, and it exists because
	// the first three cannot carry this fact without lying about one of them
	// (epic 2026-11-25, row 01a21005-bc8d-7af6-8b55-03a143072645).
	//
	// IT IS PRODUCED BY A MEASUREMENT, NEVER BY AN ABSTENTION. The only writers
	// are the two arms that MEASURE the zero — the cut-point gate (the ground's
	// HEAD is the very commit its own reflog names as the cut) and the stamps
	// witness (the tip's author AND committer stamps both predate the row's
	// execution clock). Both are already in TaskDeliveryProof and both used to
	// answer `unverified`, which is the value that LETS THE WRITE THROUGH
	// (that pass-through is a deliberate earlier repair: refusing an
	// unmeasurable claim wedged row 01a183fa). Folding "measured zero" into it
	// made a measured conclusion behave like an abstention, so a run that
	// produced no commit at all still closed `completed`.
	//
	// THE DISTINCTION IS THE WHOLE POINT AND IT IS ONE-DIRECTIONAL:
	// `unverified` stays a pass-through (a question that could not be answered
	// is never a refusal); `produced-nothing` refuses the success terminal and
	// names itself on the row's trail. A non-answer that was folded into this
	// value would re-open 01a183fa, so an unreadable clock, an unreadable cut
	// point or an unmeasurable tip must fall through — never land here.
	deliveryProofProducedNothing = "produced-nothing"
)

// deliveryProofOutcome is ONE row's reading, carrying every measurement behind
// the verdict so a reviewer can re-check it without re-running the arm.
type deliveryProofOutcome struct {
	State string
	// TaskID / Repo / Branch / Ground are the row's declared facts.
	TaskID string
	Repo   string
	Branch string
	Ground string
	// Tip is the commit the RUN produced (ground HEAD, else the audit sink's
	// recorded tip) — "" means nobody kept it, which the note says out loud.
	Tip string
	// Destination is the ref (in DestinationAt) the claim was measured
	// against, and Destinations lists every one that resolved.
	Destination    string
	DestinationAt  string
	Destinations   []string
	DestinationsAt []string
	Note           string
	// Measured holds the destinations (their `subject()` spelling) whose
	// containment question was ACTUALLY answered — every arm that ran returned a
	// verdict, no arm was skipped for an unreadable object or a cut-off walk.
	//
	// IT IS THE HALF THAT SEPARATES `absent` FROM `unverified`, and it exists
	// because no arm's own return value carries that distinction across the
	// three-leg seam: `deliveryContentAncestryOrPatch` answers `answered=false`
	// when neither ancestry nor `git cherry` could run, and the content leg
	// answers `judged=false` for an unreadable object — both are non-answers,
	// and the caller is the only place that sees them together with the others.
	Measured []string
	// Refresh records what the ONE pre-judgement fetch did: "refreshed <dir>" or
	// the reason it could not run. Rule 15: a stale view that could not be
	// refreshed is SAID, never silently judged as if it were current.
	Refresh string
	// Artifacts lists the deliverable FILE NAMES a declared-artifacts row was
	// measured to have produced, and ArtifactsDir is the directory they were
	// counted in. Both are empty for every other shape (a git row's deliverable
	// is a commit, named by Tip/Destination) — and non-empty here is what lets a
	// reviewer look at exactly what was measured instead of trusting the count
	// (internal/tools/task_delivery_artifacts.go).
	Artifacts    []string
	ArtifactsDir string
}

// deliveryProofSaw is the per-destination reading the judge loop records: every
// non-answer the arms produced, and whether any containment question was
// answered at all. It is the ONE place the three arms' answers are collected,
// so the verdict is derived from facts rather than inferred from a loop shape.
type deliveryProofSaw struct {
	// Containment recorded at least one answered question (ancestry, patch or
	// content said yes or no).
	Measured bool
	// ContentRan records at least one content comparison that answered — the
	// arm whose silence the old sentence mis-stated.
	ContentRan bool
	// Gaps names each arm that could NOT run, in the arm's own words.
	Gaps []string
	// TipReadable records that SOME directory could resolve the tip's own
	// commit. When nothing can, no patch or content comparison is possible at
	// all — which is a fact about reach, and the reason the verdict below has a
	// second way to be a MEASURED absence (the destination's own history simply
	// does not carry the object).
	TipReadable bool
	// LivePoint records that at least one destination was resolved from the
	// DELIVERY POINT ITSELF (`git ls-remote`, so its sha is what the point holds
	// NOW) and that sha was readable where the measurement ran. Only that shape
	// lets an unreadable tip be a MEASURED absence: a cached ref that does not
	// carry the tip speaks for some directory's last fetch, never for the point
	// (a stale cache and a real gap are indistinguishable, and the incident is
	// exactly a refusal built on the stale one).
	LivePoint bool
}

// deliveryProofRef is one resolved destination: the ref to measure, the
// directory the measurement runs in, and — for the LIVE witness — the sha the
// delivery point reported and the point's own URL. A clone ground's tracking
// ref and the recorded repo's are different worlds, and the note must say WHICH
// was consulted; a delivery point is a third world, and saying "origin/master in
// /home/user/workspace/<task>" would name a cache while claiming the point.
type deliveryProofRef struct {
	Ref string
	At  string
	// Point is the sha the DELIVERY POINT answered for Ref ("" for a ref read
	// out of a local cache — there the ref name IS the whole measurement).
	Point string
	// URL is the delivery point as the ground names it ("" for a local cache).
	URL string
	// Pinned says At is the destination's OWN directory and the pre-judgement
	// refresh must not move the measurement elsewhere. It exists for the one
	// destination whose witness is a LOCAL repository's own ref (class ②'s
	// landing, deliveryProofLocalLandingDestination): a ref NAME read in another
	// directory is a different ref, and measuring `refs/heads/<integration>`
	// inside the run's ground answered "the tip is an ancestor of itself" —
	// the same trap the local-shape arm below documents. A destination that
	// carries a frozen `Point` does not need this; this one is named because the
	// containment arm reads the ref's OWN resolved sha and re-reads it here.
	Pinned bool
}

// measureRef is what the containment measurement actually uses: a live
// destination is measured against the sha its point reported, a cached one
// against the ref name in the directory that holds the cache.
func (r deliveryProofRef) measureRef() string {
	if r.Point != "" {
		return r.Point
	}
	return r.Ref
}

// deliveryProofSubject names the destination for the operator: the point and
// the sha when git was asked, the ref and its directory when a cache was read.
func (r deliveryProofRef) subject() string {
	if r.Point != "" {
		return r.Ref + " (" + r.URL + " = " + branchDeleteShortHash(r.Point) + ")"
	}
	return r.Ref + " (" + r.At + ")"
}

// deliveryProofIsCloneGround reports whether dir is a CLONE channel ground —
// a clone's `GroundGitEntryName` entry is a DIRECTORY, a linked worktree's is a
// FILE. The discriminator is ONE definition (`devworkspace.GroundModelOf`,
// Rules 13/14): the publish-target guard, the branch-delete guard and this arm
// all ask it rather than re-statting the entry, because a second spelling of
// "which shape is this?" is exactly how a sentence about one shape got applied
// to the other (measured 2026-10-27: a clone ground whose own briefing called it
// a linked worktree).
func deliveryProofIsCloneGround(dir string) bool {
	return devworkspace.GroundModelOf(dir) == devworkspace.GroundModelClone
}

// deliveryProofRepoIdentity answers WHICH repository `dir` is, in the one form
// that survives a copy and a delete: the URL/path of its `origin` remote, with
// ssh and file spellings reduced to a comparable shape. "" means the identity
// could not be resolved (no directory, no git, no origin) — an honest unknown.
//
// WHY AN IDENTITY AND NOT A PATH COMPARISON (measured 2026-11-30, row 01a22db6).
// A ground is a CLONE, so the directory's own path names the clone and never
// the repository: `/home/user/workspace/<id>` and `/home/user/work/github/gopi`
// are the same repository only in the second case, and a row can be cloned from
// a THIRD place (`peer1:/home/user/work/gopi`) while its delivery is judged in a
// fourth (`/home/user/work/github/gopi`). Those last two are DIFFERENT
// repositories that a path comparison would call different and a delivery would
// call the same — and the two rows this epic was filed for are exactly that
// shape, so the comparison has to be on what the repository IS (its remote),
// never on where a directory happens to sit.
func deliveryProofRepoIdentity(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), reclaimGitTimeout)
	defer cancel()
	url := deliveryProofGitRead(ctx, dir, "config", "--get", "remote."+deliveryProofOriginRemote+".url")
	return deliveryProofCanonicalRepo(url)
}

// deliveryProofCanonicalRepo reduces a remote URL to the string two spellings of
// the SAME repository agree on: no transport (`https://`, `ssh://`, `git@`), no
// `.git` suffix, no trailing slash, no `user@` prefix. Case is preserved
// because a path is case-sensitive on this host; the leading `//` an
// `<host>:/path` spelling can leave behind is trimmed.
//
// It is deliberately verbatim-otherwise: a canonicaliser that resolved
// symlinks or hit the network would turn a READ of the audit sink into work, and
// the two spellings this host actually produces (`peer1:/home/user/work/gopi`
// and `/home/user/work/gopi`) already agree after the reductions above.
func deliveryProofCanonicalRepo(url string) string {
	s := strings.TrimSpace(url)
	if s == "" {
		return ""
	}
	for _, prefix := range []string{"ssh://", "git+ssh://", "https://", "http://", "git://"} {
		s = strings.TrimPrefix(s, prefix)
	}
	// `git@host:path` and `host:path` reduce to the path; a scheme-less URL with
	// a slash before its first colon (`/a/b:c`) is a path, not a remote.
	if at := strings.Index(s, "@"); at >= 0 && at < deliveryProofSchemelessUserBound {
		s = s[at+1:]
	}
	if colon := strings.Index(s, ":"); colon >= 0 && !strings.Contains(s[:colon], "/") {
		s = strings.TrimPrefix(s[colon+1:], "//")
	}
	s = strings.TrimSuffix(s, "/")
	s = strings.TrimSuffix(s, ".git")
	return strings.TrimSpace(s)
}

// deliveryProofGitRead runs one read-only git command in dir ("" + no error
// when the command fails: every caller treats "cannot read" as a value, never
// as a reason to panic or to guess).
func deliveryProofGitRead(ctx context.Context, dir string, args ...string) string {
	out, err := branchDeleteGit(ctx, dir, args...)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// deliveryProofTipOf returns the tip the RUN produced, from THREE witnesses in
// the order of how directly each one knows it:
//
//  1. the ground's HEAD, when the ground is still on disk (a clone ground and a
//     linked worktree both answer `rev-parse HEAD`);
//  2. the tip the removal-audit sink recorded for the branch when its ref was
//     deleted;
//  3. THE ROW'S OWN LANDED RECORD — the clone channel's statement, written by
//     TaskDeliveryRecordLanded, that it pushed THIS branch at THIS tip.
//
// WHY (3) HAD TO BE ADDED, AND WHY IT IS NOT THE THIRD ARM WEARING A HAT
// (measured 2026-10-27/28, four rows: 01a17de7 / 01a17e58 / 01a17e03-ef4a /
// 01a17e03-cb63). All four read `delivery-proof-unverified` with this very
// sentence — "the tip this run produced cannot be named: its ground is gone and
// no removal-audit record kept its sha" — while their commits were ancestors of
// origin/master (6afc5ae5, 8f12b871, 7c8079dc, 5f4c675f). Measured on this host:
//
//	$ ls -d /home/user/workspace/01a17de7-fe23-72c1-b4ad-70141607c6ea
//	ls: cannot access '...': No such file or directory        ← witness (1) gone
//	$ grep '"kind":"branch-delete".*"branch":"task/01a17de7fe2372c1b4ad70141607c6ea"' \
//	      ~/.gopi/logs/removal-audit.log | wc -l
//	0                                                          ← witness (2) silent
//	（4043 branch-delete records on that sink, 477 of them carrying a `sha` —
//	 the field is optional, and no arm ever wrote one for these branches.）
//
// So the arm answered "cannot be named" for a commit that was ON THE
// INTEGRATION BRANCH, and the only artefact that knew the sha — the row's own
// landed record, whose text names it verbatim — was read EXCLUSIVELY from
// inside the tip-known branch of this function's caller. That is the defect:
// the ability to JUDGE BY SHA was made conditional on the DIRECTORY still
// existing, and the third arm was unreachable in exactly the case it was built
// for.
//
// `fromLandedRecord` is returned so the caller can keep the two questions
// apart. A tip NAMED by that record may not then be judged PRESENT by the same
// record: "the channel said it pushed X" is a statement about what was sent, not
// about what the destination holds, and letting one fact answer both would make
// this arm unconditionally green — the failure mode this repair must not
// introduce.
func deliveryProofTipOf(ctx context.Context, taskID, repo, ground, branch string) (tip, source string, fromLandedRecord bool, groundDecline string) {
	if strings.TrimSpace(ground) != "" {
		if t := deliveryProofGitRead(ctx, ground, "rev-parse", "HEAD"); t != "" {
			return t, "the ground's HEAD", false, ""
		}
	}
	if path, _ := removalaudit.SinkPath(); path != "" {
		if recs, err := removalaudit.BranchDeleteRecords(path); err == nil {
			for _, rec := range recs[branch] {
				if t := strings.TrimSpace(rec.Sha); t != "" {
					return t, "the removal-audit record of its deletion", false, ""
				}
			}
		}
	}
	// 2b. THE GROUND-DELETION RECORD — the same sink, the OTHER kind (measured
	// 2026-10-29). A CLONE ground is reclaimed, not branch-deleted: the close-out
	// destroys a whole repository with `os.RemoveAll`, and until
	// `WorktreeRemoveAt` landed that record carried no sha at all (17704
	// worktree-removal records on this host's sink, ZERO with one). So witness 2
	// answered nothing for exactly the rows this arm exists for, and a commit
	// sitting on the integration branch was judged `delivery-proof-unverified`
	// because its DIRECTORY was gone.
	//
	// THE RECORD IS ASKED BY ROW, AND ONLY USED WHEN THE TWO REPOSITORIES AGREE
	// (measured 2026-11-30 — the epic's own evidence, and both halves of it):
	// asking by BRANCH handed row 01a22db6 a stranger's tip (556 of 556 sha-
	// carrying records stand on `master`), and asking by row alone still handed
	// it a sha from a DIFFERENT commit graph (its ground was the dev repo's, its
	// delivery is judged in the export repo, and that sha was an ancestor there —
	// a false `delivered`). `deliveryProofGroundRemovalTip` carries the whole
	// argument; what this call site adds is that its REFUSAL is not silent: the
	// reason is kept for the note, so a row that falls through to the landed arm
	// can say why the removal record could not name its tip.
	tip, decline := deliveryProofGroundRemovalTip(taskID, repo)
	if tip != "" {
		return tip, "the removal-audit record of its ground's deletion", false, ""
	}
	if decline != "" {
		groundDecline = decline
	}
	if t := deliveryProofLandedTip(taskID, branch); t != "" {
		return t, "the clone channel's own landed record of its push", true, groundDecline
	}
	return "", "", false, groundDecline
}

// deliveryProofGroundRemovalTip reads the tip out of the GROUND-DELETION record
// for THIS ROW — and answers "" when the sink holds none that may be used as
// evidence about this row's repository.
//
// WHY IT IS A SECOND READER AND NOT A WIDER FIRST ONE (Rule 14 applied to
// MEANING, not to code). `kind=branch-delete` and `kind=worktree-removal` are
// two different destructions decided on different evidence; a reader that
// lumped them together would answer a branch question with a directory's
// record. The two are read by ONE walker each and asked SEPARATELY here, in the
// order of how directly each knows the tip: a deleted ref's recorded sha is a
// statement about that ref, a deleted ground's recorded sha is a statement about
// the directory's HEAD.
//
// THE TWO DEFECTS THIS READER HAD, AND WHY EACH FIX NEEDS THE OTHER (measured
// 2026-11-30 on this host's sink, the epic's own evidence):
//
//  1. IT ASKED BY BRANCH. Every clone ground stands on `master` — of the 556
//     `kind=worktree-removal` records carrying a sha, 556 name `branch: master`
//     — so "the newest record for master" answered with whichever row's ground
//     was reclaimed most recently. Row 01a22db6 was handed 01a22dce's a02ba711,
//     a commit from a different row entirely. The row id is the unique address,
//     it is already on every record, and it is what this reader now asks by
//     (removalaudit.WorktreeRemovalRecordsByTask). A record with NO task_id is
//     SKIPPED, never used as a branch-level fallback: the fallback would
//     reinstate exactly the mixing being removed, and the caller could no longer
//     tell which reader had answered.
//
//  2. IT ASSUMED THE SHA AND THE JUDGEMENT LIVE IN ONE REPOSITORY. The recorded
//     tip is the removed DIRECTORY's HEAD; the judgement runs in the row's
//     `deliverable.repo`. For a cross-repository row (Rule 40: deliverables in an
//     export repository) those are different commit graphs, so the sha is not
//     evidence about anything the judgement can see. Filtering defect 1 does not
//     touch this: 01a22db6's OWN record carries 6fb44508, the HEAD of its ground,
//     and 6fb44508 is an ancestor of the export repository's master — a commit
//     that has nothing to do with the delivery — so a row that delivered nothing
//     would be judged `delivered` on a stranger's ancestor. FALSE GREEN, which is
//     worse than the false "cannot be named" defect 1 produced. The record now
//     carries the identity of the repository the sha belongs to (`ground_repo`,
//     captured before the directory goes: RecordGroundRemovalTip →
//     deliveryProofRepoIdentity), and this reader requires it to BE the row's
//     repo before using the sha.
//
// Both refusals are ANSWERED, not silent (Rule 15): the note the caller shows
// names which one fired, because "this row has no tip" and "this row's tip is in
// another repository" are different facts with different remedies, and the second
// one falls through to the landed-record arm by design.
//
// NEWEST RECORD WINS, because a row can have its ground removed more than once
// (a retry on a re-cut ground) and the run ended on the LAST one. A record with
// no sha is skipped rather than answering "" for the row: its own absence is the
// pre-fix shape and says nothing about a later record.
//
// THE SIGNATURE IS PART OF THE FIX: there is no `branch` parameter, because the
// branch is not what addresses a row's ground and offering it as an argument is
// how the defect below got written in the first place. A caller that wants the
// branch back has to argue with this comment, not just pass one more string.
func deliveryProofGroundRemovalTip(taskID, repo string) (tip, decline string) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		// A row with no id cannot be addressed by the ledger key this reader asks
		// by. Said rather than silently skipped, so an empty-id caller learns why
		// it got no witness.
		return "", deliveryProofGroundDeclineNoTaskID
	}
	path, _ := removalaudit.SinkPath()
	if path == "" {
		return "", deliveryProofGroundDeclineNoTaskID
	}
	recs, err := removalaudit.WorktreeRemovalRecordsByTask(path)
	if err != nil {
		// Rule 15: an unreadable sink is REPORTED, never read as "no record".
		taskNotifyLog("delivery proof: the removal-audit sink %s could not be read for the ground's tip: %v", path, err)
		return "", deliveryProofGroundDeclineNoTaskID
	}
	mine := recs[taskID]
	if len(mine) == 0 {
		return "", deliveryProofGroundDeclineNoTaskID
	}
	// BOTH SIDES ARE IDENTITIES, resolved the same way — the row's repository by
	// ITS origin, the record's provenance by whatever the caller captured. That
	// symmetry is the point: a row's `repo` is a DIRECTORY (often a second clone
	// of the same delivery point, which is what the close-out's own fixtures have
	// and what an operator's checkout is), so comparing its PATH against the
	// ground's origin compares a location with an identity and refuses a row whose
	// two directories are the same repository. Measured on this tree: the
	// close-out fixture's ground and recorded repo are two clones of one bare
	// repository, and a path-vs-identity comparison refused the very tip the
	// record was written to carry.
	//
	// A repo that is not a repository at all (a directory that was never cloned)
	// has no origin; it falls back to its canonical path, which is the only
	// identity it has — and a record whose provenance is spelled the same way
	// still matches it, so a fixture or an export directory keeps working.
	want := deliveryProofRepoIdentity(repo)
	if want == "" {
		want = deliveryProofCanonicalRepo(repo)
	}
	// THE NEWEST USABLE-SHAPED RECORD DECIDES THE REFUSAL, and it decides it by
	// its OWN defect: a record with no provenance and a record naming another
	// repository are different findings with different remedies, and answering
	// the second for the first would send a reader looking for a repository that
	// was never written. The loop therefore CLASSIFIES the newest record carrying
	// a sha and stops, rather than accumulates a single "saw something odd" flag.
	for i := len(mine) - 1; i >= 0; i-- {
		t := strings.TrimSpace(mine[i].Sha)
		if !deliveryProofIsHexSHA(t) {
			continue
		}
		got := deliveryProofCanonicalRepo(mine[i].GroundRepo)
		if got == "" {
			// NO PROVENANCE IS NOT A PASS. A record written before the field
			// existed, or one whose caller could not resolve the ground's origin,
			// says which commit the directory stood at — not which repository that
			// commit lives in. Using it would be the assumed-identity defect the
			// field exists to remove.
			return "", deliveryProofGroundDeclineNoRepo
		}
		if want == "" || got != want {
			// EITHER the record's repository is not this row's, or the row names
			// none to compare with — both mean the sha cannot be evidence about
			// THIS delivery. The second is composed as the same finding because
			// the remedy is the same: a row with no repository has nothing the tip
			// can be measured in.
			return "", deliveryProofGroundDeclineOtherRepo
		}
		return t, ""
	}
	// Records exist for this row but NONE carries a sha (the pre-2026-10-29
	// shape: the record said a directory was removed and nothing about what it
	// stood at). Its own reason — see NoSha above.
	return "", deliveryProofGroundDeclineNoSha
}

// deliveryProofNoTipWhy composes the reason a row produced no nameable tip, and
// it NAMES WHAT WAS RULED OUT (Rule 15). The three cases are different facts
// with different remedies, and the pre-fix note said one of them — "no
// removal-audit record kept its sha" — for all three:
//
//	no record at all        the row's ground left no record (or the sink is gone)
//	a record, no provenance it cannot be compared with the row's repository
//	a record, other repo    its sha belongs to a DIFFERENT commit graph, so it is
//	                        not evidence about this delivery at all (Rule 40 shape)
//
// The third is the one that must never be answered with the sha anyway: a
// commit that IS an ancestor in the row's repository would turn "delivered
// nothing" into a green. So the sentence says the tip exists but is unusable,
// rather than that no tip exists.
func deliveryProofNoTipWhy(groundDecline string) string {
	const base = "the tip this run produced cannot be named: its ground is gone, "
	switch groundDecline {
	case deliveryProofGroundDeclineNoSha:
		return base + "its removal-audit record carries no tip at all (it recorded the removal and not what the " +
			"directory stood at), and the clone channel left no landed record on the row naming the commit it pushed"
	case deliveryProofGroundDeclineOtherRepo:
		return base + "its removal-audit record names a commit that belongs to a DIFFERENT repository " +
			"than the one this row's delivery is judged in (so the sha is not evidence about this delivery), " +
			"and the clone channel left no landed record on the row naming the commit it pushed"
	case deliveryProofGroundDeclineNoRepo:
		return base + "its removal-audit record carries a commit but names no repository it belongs to " +
			"(so it cannot be compared with the repository this delivery is judged in), " +
			"and the clone channel left no landed record on the row naming the commit it pushed"
	}
	return base + "no removal-audit record kept its sha, " +
		"and the clone channel left no landed record on the row naming the commit it pushed"
}

// deliveryProofLandedTip returns the commit the CLONE CHANNEL recorded pushing
// for this row, read out of the row's own trail (the record
// TaskDeliveryRecordLanded writes through the one grammar
// DeliveryLandedRecordPrefix/…From/…At/…Detail).
//
// The OLDEST ambiguity is settled the same way deliveryProofLandedRecorded
// settles it: the branch a record may name and still be evidence about THIS row
// is one of the row's OWN addresses (deliveryProofRowAddresses), and a record
// the reader cannot parse is not evidence. The order is newest-first because a
// retried delivery re-pushes after `pull --rebase` (the rebase rewrites the
// row's own commits), so more than one record can exist for a row and the LAST
// push is the one the row ended on.
//
// "" means no readable record exists — the honest empty answer, never a guess.
func deliveryProofLandedTip(taskID, branch string) string {
	if strings.TrimSpace(taskID) == "" || strings.TrimSpace(branch) == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), reclaimGitTimeout)
	defer cancel()
	db, err := openTasksDBReadOnly(ctx, memoryDBPath())
	if err != nil {
		taskNotifyLog("delivery proof: the landed records of %s could not be read: %v", taskID, err)
		return ""
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx,
		`SELECT detail FROM task_events WHERE task_id = ? AND event = ? ORDER BY id DESC LIMIT ?`,
		taskID, DeliveryLandedEventName, deliveryProofLandedRecordScanLimit)
	if err != nil {
		taskNotifyLog("delivery proof: the landed records of %s could not be queried: %v", taskID, err)
		return ""
	}
	defer rows.Close()
	want := deliveryProofRowAddresses(taskID, branch)
	for rows.Next() {
		var detail string
		if err := rows.Scan(&detail); err != nil {
			taskNotifyLog("delivery proof: a landed record of %s could not be scanned: %v", taskID, err)
			return ""
		}
		gotBranch, gotTip, ok := deliveryProofParseLandedRecord(detail)
		if !ok || !want[gotBranch] {
			continue
		}
		return gotTip
	}
	if err := rows.Err(); err != nil {
		taskNotifyLog("delivery proof: the landed records of %s ended badly: %v", taskID, err)
	}
	return ""
}

// deliveryProofIntegrationDestination is the destination a GROUND-GONE row is
// measured against, and it exists for ONE measured shape.
//
// The clone channel publishes `HEAD:refs/heads/<integration>` (publishGround),
// while the row's `deliverable.branch` is the run's own ADDRESS (`task/<id>`).
// So for every row delivered by the post-2026-10-28 channel the declared branch
// resolves NOWHERE on the delivery point — measured on the four rows this
// arm's repair was filed for:
//
//	$ git rev-parse --verify --quiet refs/remotes/origin/task/01a17de7fe2372c1b4ad70141607c6ea
//	(no output)                      ← and the same for the other three
//	$ git merge-base --is-ancestor 6afc5ae542de33c81f30458e3fd9733f6ae0085d origin/master
//	$ echo $?
//	0                                ← the commit IS on the integration branch
//
// Asking only for origin/<declared-branch> therefore answers "there is no
// declared destination" for work that is sitting on the integration branch,
// which is the same category of wrong answer as "cannot be named".
//
// The delivery point is asked FIRST and ITS answer is what is measured against
// (the discipline deliveryProofLiveDestination already applies: a local cache is
// a fact about some directory's last fetch). The cached ref in the recorded repo
// is the fallback, so an offline close-out behaves as before.
//
// It is never a licence to go green: the returned value is only a DESTINATION.
// The tip must still be contained in it by ancestry or patch equivalence, so a
// run whose commits never reached the integration branch is still refused.
func deliveryProofIntegrationDestination(ctx context.Context, repo, branch string) (deliveryProofRef, bool) {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return deliveryProofRef{}, false
	}
	ref := refsRemotesPrefix + deliveryProofOriginRemote + "/" + IntegrationBranchName
	lsRef := refsHeadsPrefix + IntegrationBranchName
	if url := deliveryProofGitRead(ctx, repo, "remote", "get-url", deliveryProofOriginRemote); url != "" {
		if out := deliveryProofGitRead(ctx, repo, branchDeleteLsRemoteVerb, deliveryProofOriginRemote, lsRef); out != "" {
			for _, line := range strings.Split(out, "\n") {
				fields := strings.Fields(line)
				if len(fields) == 2 && fields[1] == lsRef && deliveryProofIsHexSHA(fields[0]) {
					return deliveryProofRef{Ref: ref, At: repo, Point: fields[0], URL: url}, true
				}
			}
		}
	}
	if _, err := branchDeleteGit(ctx, repo, "rev-parse", "--verify", "--quiet", ref); err != nil {
		// NO REMOTE AT ALL — the PURE LOCAL delivery shape (measured 2026-11-25,
		// row 01a21005; class ② in the channel's own words: "project with no git
		// server … this delivery pushes the run's own branch refs/heads/task/<id>
		// — a NEW ref, which git accepts — and the MERGE stays on this machine").
		//
		// THE DELIVERY POINT FOR THAT SHAPE IS THE ROW'S OWN BRANCH IN THE REPO,
		// and it is NOT the integration branch. Using the integration branch here
		// would be wrong twice over: the channel deliberately does not merge
		// (the merge stays local and may never happen), so every class ② delivery
		// would read "not contained" and be REFUSED — a guard that refuses the
		// very shape it exists to permit. The branch ref is what the push wrote,
		// which is the thing this arm measures.
		//
		// A ref that is not there answers nothing (the caller renders Unknown),
		// so a row whose branch was reclaimed behaves exactly as it did before.
		//
		// AND ITS SHA IS FROZEN HERE, IN THE DESTINATION'S OWN DIRECTORY: the
		// containment arms run in whichever directory holds the tip's objects
		// (the ground), which holds a `refs/heads/<branch>` of ITS OWN — for a
		// delivered row, one sitting exactly on the tip. Measuring the NAME there
		// answered "the tip is an ancestor of itself" (measured on this suite's
		// fixture: `421c313d… is an ancestor of refs/heads/master` for work that
		// lived nowhere but the ground).
		local := refsHeadsPrefix + branch
		sha := deliveryProofGitRead(ctx, repo, finishCleanupPreMergeRevParseVerb,
			finishCleanupPreMergeVerifyFlag, deliveryProofQuietFlag, local)
		if !deliveryProofIsHexSHA(sha) {
			return deliveryProofRef{}, false
		}
		return deliveryProofRef{Ref: local, At: repo, Point: sha, URL: repo}, true
	}
	return deliveryProofRef{Ref: ref, At: repo}, true
}

// deliveryProofCommitReadable answers whether dir's object store can resolve
// commit — the precondition for measuring containment THERE. A destination
// whose sha this directory cannot read is an absence of evidence, and this arm
// says so rather than reporting that absence as a verdict.
func deliveryProofCommitReadable(ctx context.Context, dir, commit string) bool {
	if strings.TrimSpace(dir) == "" || strings.TrimSpace(commit) == "" {
		return false
	}
	_, err := branchDeleteGit(ctx, dir, "cat-file", "-e", commit+gitPeerCommitSuffix)
	return err == nil
}

// deliveryProofDestinations resolves every destination ref this arm may
// measure, in the order it trusts them.
//
// THE FIRST WITNESS IS THE DELIVERY POINT ITSELF, and for a CLONE ground it has
// to be — the two refs this arm used to read are both LOCAL CACHES of it:
//
//	refs/remotes/origin/<branch> IN THE GROUND moves only when THIS ground
//	  pushes or fetches. A ground abandoned at its cut point keeps the cut
//	  point forever, and the delivery loop's own fetch runs on the next attempt
//	  of a loop that a refused close-out never reaches — so the "witness" is
//	  frozen exactly when the arm needs it.
//	refs/remotes/origin/<branch> IN THE RECORDED REPO is a different process's
//	  cache, refreshed by whoever last ran git there — no relationship at all to
//	  what the delivery point holds now.
//
// So neither is a fact about the destination; both are facts about some
// directory's last fetch. Measured (2026-10-26, fixture in
// task_delivery_proof_live_witness_test.go): a deliverable sitting at the
// delivery point, delivered by a path this ground never followed — a merger's
// adoption, or another node's push — is reported `undelivered` by both caches,
// and the row is left OPEN at close-out with the reclaim skipped. That is not a
// conservative answer, it is a wrong one: the work IS at its destination.
//
// `git ls-remote` asks the point. It writes nothing (no fetch, no ref update),
// which keeps this arm's promise that it never moves anything; an unreachable
// point answers nothing and the caches below still decide, so an offline
// close-out behaves exactly as before.
//
// A ref that does not resolve is not a destination — an absent ref is an
// absence of evidence, and the caller renders that as Unknown.
func deliveryProofDestinations(ctx context.Context, repo, ground, branch string) []deliveryProofRef {
	if strings.TrimSpace(branch) == "" {
		return nil
	}
	ref := refsRemotesPrefix + deliveryProofOriginRemote + "/" + branch
	var out []deliveryProofRef
	if deliveryProofIsCloneGround(ground) {
		if live, ok := deliveryProofLiveDestination(ctx, ground, branch); ok {
			out = append(out, live)
		}
	}
	seen := map[string]bool{}
	for _, at := range []string{ground, repo} {
		at = strings.TrimSpace(at)
		if at == "" || seen[at] {
			continue
		}
		seen[at] = true
		if _, err := branchDeleteGit(ctx, at, "rev-parse", "--verify", "--quiet", ref); err != nil {
			continue
		}
		out = append(out, deliveryProofRef{Ref: ref, At: at})
	}
	return out
}

// deliveryProofLiveDestination asks the DELIVERY POINT what its branch holds,
// through the ground's own `origin` URL (`git ls-remote` — a read of the remote
// ref namespace, no fetch and no local ref written).
//
// The returned deliveryProofRef keeps TWO facts apart that the ref-shaped
// destinations conflate: `At` is the GROUND, because that is the directory the
// containment measurement runs in and the only place the delivered commit's
// objects can be answered from; `Point` is the sha the delivery point reported,
// which is what the measurement is against. `URL` is the point as the note must
// name it — a reader has to be able to tell "the destination said so" from "a
// local cache said so", and that is the whole defect.
//
// ok=false means the point could NOT be asked (no origin, unreachable, branch
// absent there) — an absence of evidence, never a verdict.
func deliveryProofLiveDestination(ctx context.Context, ground, branch string) (deliveryProofRef, bool) {
	if strings.TrimSpace(ground) == "" || strings.TrimSpace(branch) == "" {
		return deliveryProofRef{}, false
	}
	url := deliveryProofGitRead(ctx, ground, "remote", "get-url", deliveryProofOriginRemote)
	if url == "" {
		return deliveryProofRef{}, false
	}
	lsRef := refsHeadsPrefix + branch
	out := deliveryProofGitRead(ctx, ground, branchDeleteLsRemoteVerb, deliveryProofOriginRemote, lsRef)
	if out == "" {
		return deliveryProofRef{}, false
	}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || fields[1] != lsRef || !deliveryProofIsHexSHA(fields[0]) {
			continue
		}
		// THE OBJECTS HAVE TO BE HERE to measure against that sha, and this arm
		// does not fetch (a fetch would move the very cache whose staleness is
		// the defect). A ground that does not carry the point's tip answers
		// nothing and leaves the caches to decide.
		if _, err := branchDeleteGit(ctx, ground, "cat-file", "-e", fields[0]); err != nil {
			return deliveryProofRef{}, false
		}
		return deliveryProofRef{Ref: lsRef, At: ground, Point: fields[0], URL: url}, true
	}
	return deliveryProofRef{}, false
}

// deliveryProofIsHexSHA reports whether s has the shape of a full object name
// (ls-remote's first column). A short or decorated answer is not a sha this arm
// may measure against.
func deliveryProofIsHexSHA(s string) bool {
	if len(s) != deliveryProofFullSHALen {
		return false
	}
	for _, r := range s {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return false
		}
	}
	return true
}

// deliveryProofTipContained reports whether tip's work is at ref, using BOTH
// arms: ancestry, and — because this repo lands work by cherry-pick/rebase, so
// the commits differ while the patches are identical — patch equivalence
// (`git cherry <ref> <tip>` listing no `+` line).
//
// IT IS THE SEAM'S FIRST TWO LEGS, not a second implementation of them
// (delivery_content_landed.go, deliveryContentAncestryOrPatch): the criterion
// lives in ONE place because four faces of this machinery each built their own
// weaker version and each was wrong in its own way. The seam is the caller's
// route; this function survives as the (test-pinned) two-armed spelling the
// close-out chain's own notes quote.
func deliveryProofTipContained(ctx context.Context, at, ref, tip string) (bool, string) {
	landed, why, _ := deliveryContentAncestryOrPatch(ctx, at, ref, tip)
	return landed, why
}

// CloneDeliveryTip reads the commit a clone ground's HEAD names — the tip the
// channel just pushed. "" means git could not answer, and the caller must SAY so
// rather than record a delivery it cannot name.
func CloneDeliveryTip(dir string) string {
	if strings.TrimSpace(dir) == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), reclaimGitTimeout)
	defer cancel()
	return deliveryProofGitRead(ctx, dir, "rev-parse", "HEAD")
}

// TaskDeliveryRecordLanded is the CLONE CHANNEL's write side of the third arm:
// it records, on the row, that a push of `branch` landed carrying `tip`.
//
// WHY THE TIP IS IN THE RECORD. "This row was delivered once" is not "the commit
// I am judging was delivered". A run that pushes, then commits more (the same
// ledger row, the same branch), has delivered its first commits and NOT its
// last; a record that named only the branch would let the second state pass as
// the first. The tip makes the record a statement about ONE commit.
//
// The grammar is fixed by the exported constants beside it
// (DeliveryLandedRecordPrefix/…From/…At/…Detail) so this writer and the reader
// in deliveryProofLandedRecorded cannot drift.
func TaskDeliveryRecordLanded(taskID, branch, ground, tip, detail string) {
	taskID = taskIDNormalize(taskID)
	if taskID == "" || strings.TrimSpace(branch) == "" || strings.TrimSpace(tip) == "" {
		taskNotifyLog("clone-delivery-landed record skipped: task=%q branch=%q tip=%q", taskID, branch, tip)
		return
	}
	if strings.TrimSpace(detail) == "" {
		detail = "pushed to origin"
	}
	AppendTaskTrailEvent(taskID, DeliveryLandedEventName, fmt.Sprintf("%s%s%s%s%s%s%s%s",
		DeliveryLandedRecordPrefix, branch, DeliveryLandedRecordFrom, ground,
		DeliveryLandedRecordAt, tip, DeliveryLandedRecordDetail, detail))
}

// deliveryProofLandedRecorded answers whether the row carries the channel's OWN
// record of a delivery of THIS tip on THIS branch, and returns that record's
// detail as the evidence sentence.
//
// It is the third arm's read half and it is deliberately narrow: the event must
// be the channel's landed event, the branch must be one of THIS ROW'S OWN
// ADDRESSES (see deliveryProofRowAddresses), and the tip must be the very commit
// being judged. A record naming another tip answers false — it is evidence about
// a DIFFERENT commit.
func deliveryProofLandedRecorded(taskID, branch, tip string) (bool, string) {
	if strings.TrimSpace(taskID) == "" || strings.TrimSpace(branch) == "" || strings.TrimSpace(tip) == "" {
		return false, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), reclaimGitTimeout)
	defer cancel()
	db, err := openTasksDBReadOnly(ctx, memoryDBPath())
	if err != nil {
		taskNotifyLog("delivery proof: the landed record of %s could not be read: %v", taskID, err)
		return false, ""
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx,
		`SELECT detail FROM task_events WHERE task_id = ? AND event = ? ORDER BY id DESC LIMIT ?`,
		taskID, DeliveryLandedEventName, deliveryProofLandedRecordScanLimit)
	if err != nil {
		taskNotifyLog("delivery proof: the landed records of %s could not be queried: %v", taskID, err)
		return false, ""
	}
	defer rows.Close()
	wantTip := strings.ToLower(strings.TrimSpace(tip))
	want := deliveryProofRowAddresses(taskID, branch)
	for rows.Next() {
		var detail string
		if err := rows.Scan(&detail); err != nil {
			taskNotifyLog("delivery proof: a landed record of %s could not be scanned: %v", taskID, err)
			return false, ""
		}
		gotBranch, gotTip, ok := deliveryProofParseLandedRecord(detail)
		if !ok {
			continue
		}
		if want[gotBranch] && strings.ToLower(gotTip) == wantTip {
			return true, detail
		}
	}
	if err := rows.Err(); err != nil {
		taskNotifyLog("delivery proof: the landed records of %s ended badly: %v", taskID, err)
	}
	return false, ""
}

// deliveryProofRowAddresses is the SET of names that count as THIS row's own
// address in a landed record — the branches a record may name and still be
// evidence about this row.
//
// WHY A SET AND NOT ONE NAME (measured 2026-10-27, this very row). The writer
// and the reader each name the address, but they derive it at DIFFERENT times,
// so they disagree across the 90f6a96 wiring boundary:
//
//   - the WRITER records what the clone workspace STOOD ON when it pushed —
//     after the wiring that is `task/<id>` (GroundBranch), before it was the
//     integration branch (a clone checked out the source's branch);
//   - the READER is handed `deliverable.branch` — what the CLAIM stamped, which
//     for a row claimed BEFORE the wiring is `master` and stays `master` (the
//     stamp is written once; nothing rewrites it).
//
// So a row claimed on the old shape is delivered by a post-fix channel that
// records `task/<id>`, and a reader that compared only `deliverable.branch`
// would answer "no record of this branch" for exactly the rows this arm exists
// to rescue — the arm unreachable, silently, in the OPPOSITE direction from the
// `landedRecordBranchOf` defect (`cmd/agent/devworkspace_channel.go`).
//
// Both names are the ROW'S OWN in a sense that cannot be forged: `branch` comes
// from the row, and `TaskGroundBranchName(taskID)` is DERIVED from the task id,
// so no other row can ever answer to it. Everything else still fails: a record
// naming `some/other/branch` is evidence about a branch this row never claimed.
func deliveryProofRowAddresses(taskID, branch string) map[string]bool {
	want := make(map[string]bool, 2)
	if b := strings.TrimSpace(branch); b != "" {
		want[b] = true
	}
	if own := TaskGroundBranchName(taskID); own != "" {
		want[own] = true
	}
	return want
}

// deliveryProofParseLandedRecord pulls (branch, tip) out of ONE landed record.
// ok=false for any detail that is not in the documented grammar — a record this
// reader cannot parse is not evidence, and it says nothing rather than guessing.
func deliveryProofParseLandedRecord(detail string) (branch, tip string, ok bool) {
	rest, found := strings.CutPrefix(detail, DeliveryLandedRecordPrefix)
	if !found {
		return "", "", false
	}
	branch, rest, found = strings.Cut(rest, DeliveryLandedRecordFrom)
	if !found {
		return "", "", false
	}
	_, rest, found = strings.Cut(rest, DeliveryLandedRecordAt)
	if !found {
		return "", "", false
	}
	tip, _, _ = strings.Cut(rest, DeliveryLandedRecordDetail)
	tip = strings.TrimSpace(tip)
	if strings.TrimSpace(branch) == "" || !deliveryProofIsHexSHA(tip) {
		return "", "", false
	}
	return strings.TrimSpace(branch), tip, true
}

// deliveryProofLocalLandingClaim reads the CLASS ② LANDING claim out of the
// rows' landed records: the tip the channel MERGED into the destination's own
// integration branch, and the path of the repository it merged INTO.
//
// WHY THIS EXISTS, AND WHY IT IS NOT A RELAXATION (measured 2026-12-12, five
// rows: 01a26275 / 01a262ee / 01a262ef / 01a26335 / 01a2634a). Each row's
// channel delivered under class ② — `pushed task/<id> to origin … the MERGE
// stays on this machine` — and then the landing leg merged it into the
// destination's OWN `refs/heads/master`, saying so in the record's tail:
//
//	… the MERGE stays on this machine — AND MERGED into master
//	(/home/user/work/github/gopi: 3cd05ec9… → 79fee265…, engine action "merged")
//
// The delivery proof measured ONLY the destination's GITHUB upstream
// (`refs/remotes/origin/master`), which is a genuinely different line — it had
// diverged 126/17 from the local integration branch — so every one of those five
// rows read `absent` and was refused its `completed` writeback, forever
// `in_progress`. The work WAS at its destination; the arm was looking at a
// different ref.
//
// What this returns is a CLAIM, never a verdict: the tip still has to be
// contained in the ref it names (deliveryProofLocalLandingDestination), so a
// record whose merge did not happen, or happened on another commit graph,
// still answers "not delivered". ok=false means no record carries a landing
// for one of THIS row's own addresses, WITH a before-tip — an unparseable or
// tip-less record is silence, never evidence (deliveryProofParseLandedRecord).
func deliveryProofLocalLandingClaim(taskID, branch string) (after, base, integration string, ok bool) {
	if strings.TrimSpace(taskID) == "" || strings.TrimSpace(branch) == "" {
		return "", "", "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), reclaimGitTimeout)
	defer cancel()
	db, err := openTasksDBReadOnly(ctx, memoryDBPath())
	if err != nil {
		taskNotifyLog("delivery proof: the landed records of %s could not be read: %v", taskID, err)
		return "", "", "", false
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx,
		`SELECT detail FROM task_events WHERE task_id = ? AND event = ? ORDER BY id DESC LIMIT ?`,
		taskID, DeliveryLandedEventName, deliveryProofLandedRecordScanLimit)
	if err != nil {
		taskNotifyLog("delivery proof: the landed records of %s could not be queried: %v", taskID, err)
		return "", "", "", false
	}
	defer rows.Close()
	want := deliveryProofRowAddresses(taskID, branch)
	for rows.Next() {
		var detail string
		if err := rows.Scan(&detail); err != nil {
			taskNotifyLog("delivery proof: a landed record of %s could not be scanned: %v", taskID, err)
			return "", "", "", false
		}
		gotBranch, _, parsed := deliveryProofParseLandedRecord(detail)
		if !parsed || !want[gotBranch] {
			continue
		}
		if a, b, i, landed := deliveryProofParseLocalLanding(detail); landed {
			return a, b, i, true
		}
	}
	if err := rows.Err(); err != nil {
		taskNotifyLog("delivery proof: the landed records of %s ended badly: %v", taskID, err)
	}
	return "", "", "", false
}

// deliveryProofParseLocalLanding pulls the landing clause out of ONE landed
// record's detail: the sha the merge produced (`<after>`), the repository it was
// merged into, and the integration branch name it named.
//
// The clause is written by the class ② landing leg
// (cmd/agent/devworkspace_channel.go's landPushedTaskBranch) through the format
// constants above, i.e. verbatim:
//
//	… — AND MERGED into master (/home/user/work/github/gopi: 3cd05ec9… → 79fee265…, engine action "merged")
//
// ok=false when the record carries no landing clause, or a clause this reader
// cannot read back — both are "no claim", and neither is guessed at. The
// `<before> != <after>` requirement is the proof that a MERGE happened: a clause
// whose two tips are equal is not evidence that anything moved.
func deliveryProofParseLocalLanding(detail string) (after, base, integration string, ok bool) {
	_, clause, found := strings.Cut(detail, deliveryProofLandingMergedIntoToken)
	if !found {
		return "", "", "", false
	}
	integration, pair, found := strings.Cut(clause, deliveryProofLocalLandingBaseFieldSep)
	if !found {
		return "", "", "", false
	}
	base, pair, found = strings.Cut(pair, deliveryProofLocalLandingPathFieldSep)
	if !found {
		return "", "", "", false
	}
	pair, _, found = strings.Cut(pair, deliveryProofLandingEngineActionToken)
	if !found {
		return "", "", "", false
	}
	before, after, found := strings.Cut(pair, deliveryProofLocalLandingRefFieldSep)
	if !found {
		return "", "", "", false
	}
	before, after = strings.TrimSpace(before), strings.TrimSpace(after)
	base, integration = strings.TrimSpace(base), strings.TrimSpace(integration)
	if !deliveryProofIsHexSHA(before) || !deliveryProofIsHexSHA(after) || before == after {
		return "", "", "", false
	}
	if base == "" || integration == "" {
		return "", "", "", false
	}
	return after, base, integration, true
}

// deliveryProofLocalLandingDestination asks the repository the row's OWN landed
// record says its work was MERGED INTO, at that repository's own integration
// branch — the destination class ②'s landing leg actually writes.
//
// THE CLAIM IS THE ROW'S, AND THAT IS WHAT KEEPS THIS FROM WIDENING ANYTHING. A
// server-shaped delivery carries no landing clause, so no destination is minted
// for it and the `origin` arm keeps deciding alone. This arm only exists where
// the channel itself stated, on the row's trail, that it merged this row's
// branch into a NAMED repository (deliveryProofLocalLandingClaim).
//
// AND THE VERDICT IS STILL A MEASUREMENT, not the claim: it reads the named
// ref's OWN sha (`rev-parse --verify --quiet`, the same criterion the rest of
// this file uses) and hands it back as a destination, so the containment arms
// have to find the run's tip inside it — ancestry, patch equivalence or line
// content. A record whose merge did not survive (the trunk was reset, or the
// branch was never merged) therefore still answers "not delivered".
//
// It reads and never moves a ref, never fetches, and never deletes. An
// unreadable directory, an unresolvable ref or a non-hex answer is an absence of
// evidence, and the caller turns it into a RECORDED gap, never a verdict.
func deliveryProofLocalLandingDestination(ctx context.Context, taskID, branch string) (deliveryProofRef, bool, string) {
	_, base, integration, ok := deliveryProofLocalLandingClaim(taskID, branch)
	if !ok {
		return deliveryProofRef{}, false, ""
	}
	ref := refsHeadsPrefix + integration
	sha := deliveryProofGitRead(ctx, base, finishCleanupPreMergeRevParseVerb,
		finishCleanupPreMergeVerifyFlag, deliveryProofQuietFlag, ref)
	if !deliveryProofIsHexSHA(sha) {
		return deliveryProofRef{}, false, fmt.Sprintf(
			"the row's own landed record says the channel MERGED its work into %s in %s, but that ref does not "+
				"resolve there (`%s --verify --quiet %s` answered nothing)", integration, base,
			finishCleanupPreMergeRevParseVerb, ref)
	}
	return deliveryProofRef{Ref: ref, At: base, Point: sha, URL: base, Pinned: true}, true, ""
}

// TaskDeliveryProof reads one row and judges whether its deliverable actually
// landed at the destination it declared. Exported so the evidence can be
// re-taken from a test or a session; the close-out seam is its only policy
// caller.
func TaskDeliveryProof(taskID string) (deliveryProofOutcome, error) {
	out := deliveryProofOutcome{TaskID: taskID, State: deliveryProofUnknown}
	taskID = taskIDNormalize(taskID)
	if taskID == "" {
		return out, fmt.Errorf("delivery proof: task_id must not be empty")
	}
	// THE SECOND DELIVERY SHAPE, ASKED FIRST (operator ruling 2026-12-05, row
	// 01a242f6): a row that DECLARED its deliverable to be the FILES under its
	// session directory's artifacts tree is measured on the disk and never
	// against a repository. It is asked BEFORE the branch check because such a
	// row legitimately records no branch at all — and the pre-fix order answered
	// it "records no deliverable branch — no delivery claim to prove", i.e. a
	// row with 2401 real files on disk and no commit anywhere.
	//
	// handled=false is every other row, and those fall through to the git arm
	// below with its zero-commit guard (row 01a21086) completely intact: this
	// arm fires only on a declaration the submitter made, never on an inference.
	if withArtifacts, handled := deliveryProofArtifacts(out, taskID); handled {
		return withArtifacts, nil
	}
	repo, branch, ground := taskRowDeliverable(taskID)
	out.Repo, out.Branch, out.Ground = repo, branch, ground
	if strings.TrimSpace(branch) == "" {
		// Nothing named, nothing claimed: a row that declares no branch makes
		// no delivery claim this arm can measure (the control case).
		out.Note = fmt.Sprintf("row %s records no deliverable branch — no delivery claim to prove", taskID)
		return out, nil
	}
	if strings.TrimSpace(repo) == "" && strings.TrimSpace(ground) == "" {
		out.Note = deliveryProofUnknownNote(out, "the row records neither a repository nor a ground to ask")
		return out, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), reclaimGitTimeout)
	defer cancel()

	tip, tipSource, tipFromLandedRecord, groundDecline := deliveryProofTipOf(ctx, taskID, repo, ground, branch)
	out.Tip = tip
	if tip == "" {
		out.Note = deliveryProofUnknownNote(out, deliveryProofNoTipWhy(groundDecline))
		return out, nil
	}
	// THE ONE REFRESH, BEFORE ANY JUDGEMENT (row 01a183fa). The whole arm reads
	// refs that are LOCAL CACHES of the delivery point, and a cache that has not
	// been refreshed answers a question about some directory's last fetch rather
	// than about the destination. Measured on the incident row: the delivery point
	// reported `origin/master = eaaf6b43` — the very tip — while the ground's
	// object store could not read it, so every containment arm silently could not
	// be asked and the arm answered "it did not land".
	//
	// A fetch is the one thing that turns that shape into a measurable one: it
	// brings the destination's objects into the directory the measurement runs in.
	// It moves TRACKING refs only (`+refs/heads/*:refs/remotes/origin/*`), never a
	// branch, never the delivery point — this arm's promise that it deletes,
	// restores and pushes nothing is unchanged, and a fetch cannot deliver work
	// that was not delivered (it copies the destination's OWN state here, so it
	// can only ever make the measurement aim better, never manufacture a "yes":
	// the tip still has to be reachable from what the destination holds).
	//
	// It runs ONCE, bounded, and a failure DEGRADES to `unverified` with its
	// reason recorded — never to a verdict (Rule 15).
	var refreshDir string
	var refreshed bool
	out.Refresh, refreshDir, refreshed = deliveryProofRefreshDestination(ctx, ground, repo)
	dests := deliveryProofDestinations(ctx, repo, ground, branch)
	// THE GROUND-GONE WITNESS (measured 2026-10-27/28, four rows). When the
	// ground directory is gone, the row's declared branch is the run's ADDRESS
	// (`task/<id>`) and the channel pushed the INTEGRATION branch —
	// publishGround's ONE refspec — so origin/<declared> resolves nowhere and
	// the arm would answer "no declared destination to measure against" for a
	// commit sitting on master. The integration branch is asked as a further
	// destination, LAST in the order, and only when the ground itself cannot be
	// asked: a live ground's own tracking ref stays the first witness.
	//
	// AND IT IS ASKED WHETHER OR NOT THE GROUND SURVIVES (measured 2026-10-31,
	// rows 01a18799 / 01a18ea5). Gating this destination on the ground's
	// DELETION made the arm structurally blind for a DISPATCHED row: such a row
	// records `task/<id>` as its declared branch, the channel publishes
	// `HEAD:refs/heads/master`, and the run's ground is still standing when the
	// end hook measures — so `refs/remotes/origin/task/<id>` resolves nowhere,
	// the destination list came back EMPTY, and the arm answered
	// `delivery-proof-unverified` ("no declared destination to measure
	// against") for BOTH rows, which deliveryProofRefusal then LET THROUGH.
	// The row's own trail is the proof (verbatim, task_events of
	// 01a18ea5-8925-7c3e-b99e-130eae4c0f91):
	//
	//	delivery-proof-unverified | delivery proof for 01a18ea5-… (branch
	//	  task/01a18ea589257c3eb99e130eae4c0f91) NOT judged: no
	//	  refs/remotes/origin/task/01a18ea589257c3eb99e130eae4c0f91 resolves in
	//	  the ground or the recorded repo, so there is no declared destination
	//	  to measure against
	//	completed                 | — elapsed=3209.4s iter=172 tokens=19214676
	//
	// A destination that only exists in the reclaim case is a destination the
	// ordinary run never reaches, which is the opposite of what a guard needs.
	// The cost of asking always is BOUNDED and LOCAL: deliveryProofIntegration-
	// Destination reads `git ls-remote origin refs/heads/master` (a read of the
	// ref namespace, no fetch) with the fallback of a local rev-parse, in the
	// row's recorded repo — the same repo the refresh arm above already asks
	// over the network. It moves no ref, and it can only ever ADD a destination
	// a containment arm may answer against; a run whose work did not land still
	// answers no (the two regression arms in
	// task_delivery_proof_ground_gone_test.go hold both directions).
	if integ, ok := deliveryProofIntegrationDestination(ctx, repo, branch); ok {
		dests = append(dests, integ)
	}
	// THE CLASS ② LANDING DESTINATION (measured 2026-12-12, five rows:
	// 01a26275 / 01a262ee / 01a262ef / 01a26335 / 01a2634a). A delivery whose
	// destination cannot take a push of its integration branch is landed by the
	// channel's own leg into the DESTINATION'S `refs/heads/<integration>`
	// (landPushedTaskBranch → tools.TaskMerge), and that leg says so on the
	// row's trail. The `origin` destination above is a DIFFERENT line — on these
	// five rows the destination's github upstream had diverged 126/17 from its
	// local integration branch — so measuring only `origin` refused work that
	// was already on the trunk it declared, and left five rows `in_progress`
	// forever.
	//
	// IT IS A SEPARATE DESTINATION, NOT A WIDER `origin` ARM: the ref name, the
	// directory and the criterion are the destination's own, and the `origin`
	// arm is untouched — a row delivered under the SERVER shape carries no
	// landing clause, gets no destination here, and is decided by `origin`
	// exactly as before. What is asked is the same question the rest of this
	// file asks (is the tip contained in what this ref HOLDS), never a looser
	// one.
	//
	// A CLAIM WHOSE REF DOES NOT RESOLVE IS SAID OUT LOUD (Rule 15): the gap
	// travels into the verdict the reader sees rather than disappearing into a
	// silently absent destination.
	var landingGap string
	if local, ok, why := deliveryProofLocalLandingDestination(ctx, taskID, branch); ok {
		dests = append(dests, local)
	} else if why != "" {
		landingGap = why
	}
	// THE PRODUCED-NOTHING GATE, asked BEFORE any containment arm. A ground
	// whose HEAD is the very commit its cut-time snapshot names produced no
	// commit of its own, and every arm below would then answer "contained" for
	// a trivial reason — the tip is an ancestor of ITSELF. Measured (this
	// suite's TestDeliveryProof_AGroundOnItsCutPointProducedNothing; its red
	// proof disables this very condition and watches the same row come back
	// `delivered`, with the note "7b868a540c06 is an ancestor of 7b868a540c06".
	// An empty subject set is not "everything landed", and `delivered` is the
	// signal that RELEASES the ground).
	//
	// The CUT POINT comes from the branch's own reflog (tipIsTheCutPoint), never
	// from `refs/remotes/origin/master`: the channel's delivery push ADVANCES
	// that ref to the pushed tip, so reading it answered "produced nothing" for
	// runs that had just delivered (row 01a1810a; the measurement is on the
	// function).
	// THE CONCLUSION IS NARROWED TO WHAT WAS MEASURED (epic 2026-11-24, row
	// 01a20aa1-eee3): the tip being the cut point says THIS tip is not a commit
	// of this run — it does NOT say the run produced nothing anywhere, and the
	// pre-fix wording ("the run produced NO commit of its own") was read as
	// exactly that by every reader while the work sat in another repository
	// (`/home/user/work/github/gopi` @ 061b18aa). The scope clause is composed
	// beside it (producedNothingScope, task_produced_nothing_scope.go) so the
	// two can never travel apart.
	//
	// AND THE ZERO CLAIM IS WITNESSED A SECOND WAY (same epic, measured
	// 2026-11-24): task_delivery_foreign.go asks whether a commit anywhere on
	// this host carries the run's own `task:` trailer — the measurement that
	// catches a commit made under another address. foreignDeliveryZeroClaim
	// appends that answer when there is one and leaves the sentence VERBATIM
	// when the zero is real.
	// REBASE NOTE (delivery round 2/3, 2026-11-24): master (1c732e16c,
	// 06b86ac33) narrowed this sentence and added the scope clause; this branch
	// adds the foreign-delivery wrapper. Orthogonal — both halves are kept.
	if tipIsTheCutPoint(ctx, ground, branch, tip) {
		out.State = deliveryProofProducedNothing
		out.Note = deliveryProofZeroNote(out, foreignDeliveryZeroClaim(taskID, repo, ground, fmt.Sprintf(
			"the tip %s is the very commit this run's ground was cut from, so %s — there is no delivery to prove%s",
			branchDeleteShortHash(tip), producedNothingNotThisRunToken,
			producedNothingScopeForTask(ctx, taskID, ground, producedNothingGroundLabel, repo))))
		return out, nil
	}
	// AND THE SAME QUESTION FROM EVIDENCE THAT SURVIVES THE GROUND'S DELETION.
	// The gate above can only be asked while the ground is readable, so a
	// reclaimed ground never gets the question at all — and every containment
	// arm below then answers "contained" for the cut-point commit, which is an
	// ancestor of the integration branch by construction. The commit's OWN
	// author/committer stamps, compared with the row's OWN execution clock, are
	// the witness that needs no directory (task_delivery_proof_produced.go
	// carries the four candidates measured, and why this one survived).
	//
	// It can only DISPROVE: a tip whose stamps both predate the run by more than
	// the skew was made before this run began, whoever made it. Everything else —
	// one stamp inside the window, no clock on the row, an unreadable commit —
	// falls through exactly as before, which is what keeps the rows the previous
	// repair recovered (d370a6e) from being pushed back to `unknown`.
	//
	// ITS CONCLUSION IS NARROWED FOR THE SAME REASON as the cut-point gate's:
	// the stamps say THIS tip was made before this run began — never that the
	// run made no commit anywhere (epic 2026-11-24, row 01a20aa1-eee3).
	producedDir := deliveryProofTipDir(repo, ground)
	if verdict, evidence := deliveryProofProduced(ctx, taskID, deliveryProofProducedDirs(repo, ground), tip); verdict == deliveryProofProducedNo {
		out.State = deliveryProofProducedNothing
		// REBASE NOTE: master narrowed this sentence and added the scope clause;
		// this branch appends the foreign-delivery witness. Both kept (see above).
		out.Note = deliveryProofZeroNote(out, foreignDeliveryZeroClaim(taskID, repo, ground, fmt.Sprintf(
			"the tip %s existed BEFORE this run began, so it is %s — there is no delivery to prove (%s)%s",
			branchDeleteShortHash(tip), producedNothingNotThisRunToken, evidence,
			producedNothingScopeForTask(ctx, taskID, producedDir, producedNothingDirLabel(producedDir, repo), repo))))
		return out, nil
	}
	for _, d := range dests {
		out.Destinations = append(out.Destinations, d.Ref)
		out.DestinationsAt = append(out.DestinationsAt, d.At)
	}
	if len(dests) == 0 {
		out.Note = deliveryProofUnknownNote(out, fmt.Sprintf(
			"no %s%s/%s resolves in the ground or the recorded repo, so there is no declared destination to measure against",
			refsRemotesPrefix, deliveryProofOriginRemote, branch))
		return out, nil
	}
	var tried []string
	var contentWhy []string
	// SAW is the record of what was MEASURED, and it is the fact the verdict is
	// built from — an arm that could not run leaves a GAP here, never a "no".
	var saw deliveryProofSaw
	if landingGap != "" {
		saw.Gaps = append(saw.Gaps, landingGap)
	}
	// MEASURED WHERE THE OBJECTS ARE. A successful refresh put the destination's
	// objects in `refreshDir`; measuring there instead of in the cached directory
	// is what turns "its objects are not readable here" into an answer. The
	// destination's REF is unchanged — only the directory the comparison runs in —
	// so this cannot widen the criterion: the tip still has to be reachable from
	// what the destination holds.
	if deliveryProofTipReadableAnywhere(ctx, []string{ground, repo, refreshDir}, tip) {
		saw.TipReadable = true
	}
	for _, d := range dests {
		at := d.At
		if refreshed && !d.Pinned {
			at = refreshDir
		}
		if d.Point != "" && deliveryProofCommitReadable(ctx, at, d.Point) {
			saw.LivePoint = true
		}
		ok, why, answered := deliveryContentAncestryOrPatch(ctx, at, d.measureRef(), tip)
		if answered {
			saw.Measured = true
			out.Measured = append(out.Measured, d.subject())
		} else {
			saw.Gaps = append(saw.Gaps, fmt.Sprintf(
				"the ancestry and patch arms could not be asked against %s (its objects are not readable from %s, or git could not answer)",
				d.subject(), at))
		}
		if ok {
			out.State = deliveryProofDelivered
			out.Destination, out.DestinationAt = d.Ref, d.At
			out.Note = fmt.Sprintf("row %s: %s (%s) is delivered — %s in %s",
				taskID, branch, tipSource, why, d.subject())
			return out, nil
		}
		// THE THIRD ARM, per destination: patch equivalence answers "the same
		// patch arrived", and a rebase that re-derived the content changes the
		// patch itself (see task_delivery_proof_content.go). This arm asks the
		// only question that survives that: are the LINES this run added there?
		// It runs in the ground (which holds the run's commits) against the
		// destination tree read from whichever directory carries it — never a
		// fetch, never a push.
		for _, pair := range deliveryProofContentPairs(ground, repo, refreshDir, refreshed) {
			landed, why, judged := deliveryProofContentLanded(ctx, pair[0], pair[1], d.measureRef(), d.Ref, tip)
			if !judged {
				continue
			}
			saw.ContentRan = true
			saw.Measured = true
			if landed {
				out.State = deliveryProofDelivered
				out.Destination, out.DestinationAt = d.Ref, d.At
				out.Note = fmt.Sprintf("row %s: %s (%s) is delivered — %s in %s",
					taskID, branch, tipSource, why, d.subject())
				return out, nil
			}
			contentWhy = append(contentWhy, why)
		}
		tried = append(tried, d.subject())
	}
	// THE CONTENT ARM'S SILENCE IS SAID ONCE, AND IT IS NOT A VERDICT. The gap
	// is recorded whether or not the verdict ends up `absent`: a sentence about
	// "the content" must never be written by a run that did not measure it (the
	// defect this repair exists for).
	if !saw.ContentRan {
		saw.Gaps = append(saw.Gaps, fmt.Sprintf(
			"the content comparison never ran against %s (the directory that holds the destination's objects could not "+
				"be read against this run's commits, or the walk was out of bounds)", strings.Join(tried, ", ")))
	}
	// THE THIRD ARM, LAST: the clone channel's OWN record that a push of this
	// branch landed carrying THIS tip. It answers the one case no content
	// comparison can (a rebase that re-derived the content — see the file
	// header), and it is deliberately narrow: the record must name one of the
	// row's OWN branches AND the very commit being judged. A record naming
	// another tip is evidence about a different commit and answers nothing here.
	//
	// AND IT IS NOT AVAILABLE WHEN IT IS THE TIP'S ONLY WITNESS. The same record
	// that NAMED this commit cannot then testify that the commit ARRIVED:
	// "the channel said it pushed X" is a statement about what was sent, and a
	// destination that does not hold X answers nothing about it. Letting one fact
	// answer both questions would make this arm unconditionally green for every
	// row whose ground is gone — precisely the failure mode this repair must not
	// introduce (the second regression arm exists to catch it).
	if !tipFromLandedRecord {
		if ok, record := deliveryProofLandedRecorded(taskID, branch, tip); ok {
			out.State = deliveryProofDelivered
			out.Note = fmt.Sprintf("row %s: %s (%s) is delivered — the clone channel recorded the landed push of this very commit: %s",
				taskID, branch, branchDeleteShortHash(tip), record)
			return out, nil
		}
	}
	// THE VERDICT, from what was MEASURED. `absent` is a claim of a completed
	// measurement — every containment question that could be asked was asked and
	// every one answered no — and `unverified` is the honest non-answer, which
	// KEEPS THE ROW OPEN WITHOUT REFUSING IT (deliveryProofRefusal records it and
	// lets the write through: refusing what cannot be seen is how the ledger was
	// wedged in the first place).
	//
	// The old code collapsed the two into `undelivered`. Measured on row
	// 01a183fa: the destination's own sha equalled the tip, the objects were NOT
	// readable, the content arm never ran — and the row was refused with a
	// deterministic "it did not land".
	if !saw.Measured {
		// THE SECOND WAY TO A MEASURED ABSENCE — a MEASUREMENT, not an inference,
		// and narrow on purpose. When the delivery POINT ITSELF named its sha (so
		// that sha is what the point holds NOW), that sha is readable here (so the
		// object store in front of us really contains the point's history), and the
		// tip is readable NOWHERE — then the point's history does not contain the
		// run's commit: a push deposits a commit's objects, so a commit the point
		// has never held was never delivered.
		//
		// EVERY clause is load bearing. Without LivePoint the shape is
		// indistinguishable from the incident: a stale CACHED ref that lacks the
		// tip says nothing about the point, and the tip being unreadable may mean
		// only that this host never fetched it. The reverse shape — the object
		// exists but no arm could compare — is not this case either, and stays
		// `unverified` below.
		if !saw.TipReadable && saw.LivePoint {
			out.State = deliveryProofAbsent
			out.Note = deliveryProofObjectAbsentNote(out, tip, tipSource, strings.Join(tried, ", "))
			return out, nil
		}
		out.State = deliveryProofUnverified
		out.Note = deliveryProofUnverifiedNote(out, tip, tipSource, strings.Join(tried, ", "), saw.Gaps,
			"NO containment arm could be asked at all")
		return out, nil
	}
	out.State = deliveryProofAbsent
	out.Note = deliveryProofAbsentNote(out, tip, tipSource, strings.Join(tried, ", "), contentWhy, saw)
	return out, nil
}

// deliveryProofUnverifiedNote is the sentence for a question that was never
// answered: it names the tip, the destinations that WERE read, and every arm
// that could not run. It contains no claim about the destination's contents —
// that is the whole point (row 01a183fa).
func deliveryProofUnverifiedNote(out deliveryProofOutcome, tip, tipSource, tried string, gaps []string, why string) string {
	gap := ""
	if len(gaps) > 0 {
		gap = " What could not be measured: " + strings.Join(deliveryProofDedup(gaps), "; ") + "."
	}
	return fmt.Sprintf(
		"run %s claims `%s` (branch %s, repo %s, ground %s): the delivery of the tip %s (%s) against %s is UNVERIFIED, "+
			"NOT disproved — %s.%s This is a statement about this arm's reach, not about the destination's contents: "+
			"the work may be there and unmeasurable from here. Refresh: %s. The write is NOT refused and the question is "+
			"recorded on the row's trail as %s (01a183fa).",
		out.TaskID, taskStatusCompleted, out.Branch, out.Repo, out.Ground,
		branchDeleteShortHash(tip), tipSource, tried, why, gap, out.Refresh, DeliveryProofUnverifiedEvent)
}

// deliveryProofAbsentNote is the sentence for a MEASURED absence: WHO claims
// delivery, WHICH commit the run made and where it came from, WHICH destination
// refs were read (and in which directories), WHAT the content comparison found —
// the closest destination commit and the per-file difference classes, so a reader
// can tell "the work is missing" from "only the measured base changed" (rows
// 01a17a67 / 01a17a5f were refused as the latter and closed as `dead`) — and what
// the two legal exits are.
//
// EVERY CLAUSE MUST HOLD. The subject list of the "in NEITHER … NOR …" clause is
// built from the arms that ACTUALLY RAN (`saw`), never from a fixed phrase: the
// pre-repair sentence said "NOR the content" while its own next sentence admitted
// the content comparison had not completed, and that single overreach refused a
// delivered row (01a183fa). A run that asked two of the three questions says so,
// and says which leg it could not take.
func deliveryProofAbsentNote(out deliveryProofOutcome, tip, tipSource, tried string, contentWhy []string,
	saw deliveryProofSaw) string {
	asked := []string{"the ancestry", "the patches"}
	if saw.ContentRan {
		asked = append(asked, "the content")
	}
	var content string
	if len(contentWhy) > 0 {
		content = " The content comparison (blank lines, comment-only lines and `" + deliveryProofMetadataMarker +
			"` metadata normalised away) found the run's added lines missing: " + strings.Join(deliveryProofDedup(contentWhy), " / ") + "."
	}
	return fmt.Sprintf(
		"run %s claims `%s` (branch %s, repo %s, ground %s) but %s: the tip %s (%s) is in %s of %s, "+
			"so the work exists only in the run's own ground.%s Deliver it (the channel's push must land it at the delivery point) "+
			"and write back again, or leave the row OPEN — a success terminal on an undelivered row is indistinguishable from a "+
			"delivered one on every surface that renders it (01a163df). Nothing was deleted, moved, restored or pushed by this arm",
		out.TaskID, taskStatusCompleted, out.Branch, out.Repo, out.Ground, deliveryProofMarker,
		branchDeleteShortHash(tip), tipSource, neitherNor(asked), tried, content)
}

// deliveryProofDedup drops repeated sentences, preserving order: the same
// commit is measured once per destination, and a refusal that repeats itself
// reads as noise rather than as evidence.
func deliveryProofDedup(lines []string) []string {
	seen := make(map[string]bool, len(lines))
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if seen[line] {
			continue
		}
		seen[line] = true
		out = append(out, line)
	}
	return out
}

// deliveryProofZeroNote is the MEASURED-ZERO sentence: it is the sibling of
// deliveryProofUnknownNote and its wording differs in the one place that
// matters — this question WAS answered, and the answer is that the run produced
// no commit. A reader who sees "NOT judged … the question was never answered"
// over a measurement the arms actually took is being told the wrong epistemic
// state, which is the whole defect the fourth value exists to remove.
func deliveryProofZeroNote(out deliveryProofOutcome, why string) string {
	return fmt.Sprintf("delivery proof for %s (branch %s) MEASURED NOTHING TO DELIVER: %s — the zero was measured, "+
		"not assumed, so the success terminal is REFUSED while the row's own work exists nowhere "+
		"(the operator's --force waiver releases it and is recorded)", out.TaskID, out.Branch, why)
}

// deliveryProofUnknownNote is the honest non-answer: it NAMES what could not be
// read, so it is never mistaken for a verdict.
func deliveryProofUnknownNote(out deliveryProofOutcome, why string) string {
	return fmt.Sprintf("delivery proof for %s (branch %s) NOT judged: %s — the question was never answered, "+
		"which is not the same as an answer of \"it did not land\"", out.TaskID, out.Branch, why)
}

// deliveryProofAllowance is the ONE reading of the operator's escape: WHICH
// source asked for it and whether it is in force at all. It exists so the flag
// and the environment variable cannot diverge (the epic's hard constraint: no
// "flag works, env does not" fork) — the two inputs are resolved by exactly one
// function, and the caller branches on its verdict, never on either input.
type deliveryProofAllowance struct {
	// InForce is true when EITHER source asked for the release.
	InForce bool
	// ByFlag / ByEnv say WHERE the release came from, so the printed notice and
	// the trail record name the actual decision rather than a guess.
	ByFlag bool
	ByEnv  bool
}

// deliveryProofAllowanceFor is THE judgement point (Rule 14: one decision, one
// place). `flag` is `gopi task update --force`; the environment variable is the
// older face of the same escape. Both feed ONE boolean; neither can take effect
// on a path the other does not.
func deliveryProofAllowanceFor(flag bool) deliveryProofAllowance {
	env := config.EnvBool(deliveryProofAllowEnv)
	return deliveryProofAllowance{InForce: flag || env, ByFlag: flag, ByEnv: env}
}

// source names where the allowance came from, for the trail record and the
// printed notice — never guessed, and never reporting a source that did not
// ask (a `--force` run with the env ALSO set says both, because both are true).
func (a deliveryProofAllowance) source() string {
	switch {
	case a.ByFlag && a.ByEnv:
		return cliverbs.TaskUpdateForceFlag + " and " + deliveryProofAllowEnv
	case a.ByFlag:
		return cliverbs.TaskUpdateForceFlag
	case a.ByEnv:
		return deliveryProofAllowEnv
	}
	return ""
}

// deliveryProofAllowedNote is the SENTENCE a released write leaves behind: it
// keeps the arm's own measurement AND states that the write went through
// unproven, by whose decision, and where that decision is recorded. Rule 15's
// loud half — a waived refusal is never silent, and it can never be mistaken for
// a proof.
func deliveryProofAllowedNote(note string, a deliveryProofAllowance) string {
	return fmt.Sprintf("delivery proof WAIVED by %s: this write proceeds WITHOUT the proof that the deliverable reached "+
		"its declared destination, and the waiver is recorded on this row's trail as %s. %s",
		a.source(), DeliveryProofUnverifiedEvent, note)
}

// deliveryProofRefusal is the close-out seam's face: it refuses the success
// terminal when the deliverable is provably NOT at its declared destination,
// records the verdict on the row's trail either way (Rule 15 — the still-open
// row explains itself, and a permitted or unjudgeable write is never silent),
// and returns the note for the caller's error.
//
// `force` is `gopi task update --force`, the CLI face of the operator's escape;
// it is passed to deliveryProofAllowanceFor, the ONE place that decides, so the
// flag and GOPI_TASK_DELIVERY_PROOF_ALLOW behave identically by construction.
func deliveryProofRefusal(taskID string, force bool) (string, bool) {
	out, err := TaskDeliveryProof(taskID)
	if err != nil {
		taskNotifyLog("delivery proof for %s: %v", taskID, err)
		return "", false
	}
	switch out.State {
	case deliveryProofAbsent:
		if allow := deliveryProofAllowanceFor(force); allow.InForce {
			// The operator's decision: the write proceeds, and the row carries
			// the fact that it was allowed WITHOUT proof. The record name is
			// `delivery-proof-unverified` — the SAME name an unjudgeable write
			// carries, chosen deliberately: on this trail that name means "no
			// proof was produced for this row", and its presence is what
			// distinguishes a waived close from a PROVEN one (which writes
			// nothing at all). The detail says which face was used.
			deliveryProofEvent(taskID, DeliveryProofUnverifiedEvent, deliveryProofAllowedNote(out.Note, allow))
			taskNotifyLog("delivery proof: WAIVED %s — %s", taskID, allow.source())
			fmt.Fprintf(os.Stderr, "[task] delivery proof: WAIVED %s by %s — the write proceeds unverified; "+
				"recorded on the row's trail as %s\n",
				taskID, allow.source(), DeliveryProofUnverifiedEvent)
			return "", false
		}
		deliveryProofEvent(taskID, deliveryProofOwedEvent, out.Note)
		// THE ROW GOES ON THE DELIVERY QUEUE, not just on stderr. The trail
		// record above is this arm's own name, which NOTHING scans for; the
		// retry path scans for `delivery-blocked` and this writes exactly that
		// name (task_delivery_owed_refusal.go), so the refused row is claimable
		// by `gopi task retry-delivery` the moment the write is refused rather
		// than only in the refusal's own output.
		taskDeliveryRefusedQueue(taskID, out.Note)
		taskNotifyLog("delivery proof: REFUSED %s — %s", taskID, out.Note)
		fmt.Fprintln(os.Stderr, "[task] "+out.Note)
		return out.Note, true
	case deliveryProofProducedNothing:
		// A MEASURED ZERO IS NOT AN ABSTENTION, and it is the one non-delivery
		// this arm refuses on evidence it READ rather than on evidence it could
		// not find. The two arms that set this state measured that the tip is
		// the commit the ground was cut at, or that both of its stamps predate
		// the row's execution clock — either way this run produced no commit,
		// so there is nothing that could have reached the destination and the
		// success terminal would be a statement about work that was never made.
		//
		// THE OPERATOR'S ESCAPE APPLIES HERE TOO (one decision point): a row
		// that produced nothing can legitimately be closed — a decomposition, a
		// verdict, a report — and refusing it forever would wedge the ledger
		// just as surely as refusing an unmeasurable claim did. So --force /
		// GOPI_TASK_DELIVERY_PROOF_ALLOW releases it under the SAME recorded
		// waiver, and the row keeps the measurement in the record's detail.
		if allow := deliveryProofAllowanceFor(force); allow.InForce {
			deliveryProofEvent(taskID, DeliveryProofUnverifiedEvent, deliveryProofAllowedNote(out.Note, allow))
			taskNotifyLog("delivery proof: WAIVED (produced nothing) %s — %s", taskID, allow.source())
			fmt.Fprintf(os.Stderr, "[task] delivery proof: WAIVED %s by %s — the write proceeds although this run "+
				"produced no commit; recorded on the row's trail as %s\n",
				taskID, allow.source(), DeliveryProofUnverifiedEvent)
			return "", false
		}
		deliveryProofEvent(taskID, DeliveryProducedNothingEvent, out.Note)
		// The row goes on the SAME delivery queue a provable absence does: the
		// retry path scans for one event name (task_delivery_owed_refusal.go),
		// and a row that owes a commit belongs there whether the reason is "the
		// work is elsewhere" or "the work was never made here".
		taskDeliveryRefusedQueue(taskID, out.Note)
		taskNotifyLog("delivery proof: REFUSED (produced nothing) %s — %s", taskID, out.Note)
		fmt.Fprintln(os.Stderr, "[task] "+out.Note)
		return out.Note, true
	case deliveryProofUnverified:
		// THE ROW STAYS OPEN ONLY IF SOMETHING ELSE SAYS SO; this arm does not
		// judge it dead. It writes the loud record and returns "allowed" — an
		// unanswerable question is never a refusal (that refusal is exactly what
		// wedged row 01a183fa while its work sat on the integration branch).
		//
		// AND AN UNANSWERABLE QUESTION DOES NOT UNDO AN ANSWER. The pass-through
		// above is about a question that was NEVER answered; it used to also cover
		// a question that WAS answered at 04:07:21 and became unanswerable at
		// 04:10:05 because this very close-out deleted the ground (row
		// 01a266a1-31dc-74fe-9d66-f0147ec61f15: `produced-nothing` REFUSED, the
		// ground was reclaimed, `unverified` let it through, `completed`). The two
		// situations share a value and nothing else, so the inherited-refusal
		// reader decides between them BEFORE the pass-through:
		//
		//   a refusal is on THIS ATTEMPT's trail → it STANDS, the row stays open,
		//     and the record is its own name (`delivery-proof-refusal-sticks`), so
		//     "the operator waived this" and "the criterion slid away" stay
		//     distinguishable without parsing a sentence;
		//   no such refusal → the pass-through, unchanged, for 01a183fa's class.
		if note := deliveryProofRefusalSticks(taskID, out.Note); note != "" {
			if allow := deliveryProofAllowanceFor(force); allow.InForce {
				deliveryProofEvent(taskID, DeliveryProofUnverifiedEvent, deliveryProofAllowedNote(note, allow))
				taskNotifyLog("delivery proof: WAIVED (inherited refusal) %s — %s", taskID, allow.source())
				fmt.Fprintf(os.Stderr, "[task] delivery proof: WAIVED %s by %s — the write proceeds although an "+
					"earlier refusal on this attempt still stands; recorded on the row's trail as %s\n",
					taskID, allow.source(), DeliveryProofUnverifiedEvent)
				return "", false
			}
			deliveryProofEvent(taskID, DeliveryProofRefusalSticksEvent, note)
			taskDeliveryRefusedQueue(taskID, note)
			taskNotifyLog("delivery proof: REFUSED (inherited refusal) %s — %s", taskID, note)
			fmt.Fprintln(os.Stderr, "[task] "+note)
			return note, true
		}
		deliveryProofEvent(taskID, DeliveryProofUnverifiedEvent, out.Note)
		taskNotifyLog("%s", out.Note)
		fmt.Fprintln(os.Stderr, "[task] "+out.Note)
	}
	return "", false
}

// deliveryProofEvent writes one attributed trail entry, bounded by the same
// per-row cap the residue and tip arms use (Rule 13: one spelling of the cap),
// so a re-landed writeback cannot drip a second identical record.
func deliveryProofEvent(taskID, event, detail string) {
	if strings.TrimSpace(detail) == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), reclaimGitTimeout)
	defer cancel()
	db, err := openTasksDB(ctx, memoryDBPath())
	if err != nil {
		taskNotifyLog("delivery proof event %s: %v", taskID, err)
		return
	}
	defer db.Close()
	if taskEventCountForDetailOn(ctx, db, taskID, event, detail) >= reclaimRunResidueRefusalLimit {
		return
	}
	taskEventWrite(ctx, db, taskID, event, detail)
}

// neitherNor renders the subject list of the absence sentence — "NEITHER a NOR b
// NOR c" — from the arms that ACTUALLY RAN. The list is DATA (measured, in
// deliveryProofSaw) and a hard-coded phrase is exactly what the repair removed:
// the pre-repair sentence claimed a content comparison it had just admitted it
// could not complete (Rule 1: a sentence assembled in two places drifts).
func neitherNor(items []string) string {
	if len(items) == 0 {
		return "NONE"
	}
	if len(items) == 1 {
		return "NEITHER " + items[0] + " NOR anything else this arm can compare"
	}
	// "NEITHER a NOR b NOR c": the first word carries the pairing and every
	// following subject repeats NOR, so no subject is introduced twice.
	return "NEITHER " + strings.Join(items, " NOR ")
}

// deliveryProofQuietFlag silences a `rev-parse --verify` probe whose refusal is
// a NORMAL answer here (the ref simply is not there), so the caller reads "" and
// renders an absence of evidence rather than a git error on stderr.
const deliveryProofQuietFlag = "--quiet"

// deliveryProofRefreshOff is the RED PROOF's switch for the pre-judgement
// refresh, in the shape the other arms use (deliveryProofContentArmOff,
// deliveryContentPatchIDOff): a package variable, never a parameter, so a
// production caller cannot choose a staler view, while a test can remove the
// refresh and watch the same fixture's verdict change.
var deliveryProofRefreshOff bool

// deliveryProofRefreshDestination runs the ONE bounded fetch this arm performs
// before judging, in the directory whose view the judgement depends on: the
// GROUND first (it holds the run's commits, and a refreshed ground makes the
// destination's objects readable where the containment arms run), then the
// recorded repo (the witness that survives the ground's reclamation).
//
// It answers a sentence, never a verdict: "refreshed <dir>" when a fetch ran, or
// the reason it could not. The caller records it on the outcome so an operator
// reading a refusal knows whether the view was current (Rule 15 — a stale view
// that could not be refreshed must not be silently judged as if it were).
//
// It is deliberately NOT a retry mechanism (Rule 35): nothing loops, nothing
// re-arms, and the fetch is part of the measurement's own precondition — "look
// at the destination as it is now" — not a way to make a failing check pass. A
// fetch that changes nothing leaves the verdict exactly where it was.
func deliveryProofRefreshDestination(ctx context.Context, ground, repo string) (note, dir string, fetched bool) {
	if deliveryProofRefreshOff {
		return "the refresh is DISABLED (test switch deliveryProofRefreshOff): the judgement reads the cached view as it is",
			"", false
	}
	var reasons []string
	for _, candidate := range []string{strings.TrimSpace(ground), strings.TrimSpace(repo)} {
		if candidate == "" {
			continue
		}
		if _, err := os.Stat(candidate); err != nil {
			reasons = append(reasons, fmt.Sprintf("%s is not on disk", candidate))
			continue
		}
		if deliveryProofGitRead(ctx, candidate, "remote", "get-url", deliveryProofOriginRemote) == "" {
			reasons = append(reasons, fmt.Sprintf("%s has no %s remote to refresh from", candidate, deliveryProofOriginRemote))
			continue
		}
		fctx, cancel := context.WithTimeout(ctx, deliveryProofRefreshTimeout)
		_, err := branchDeleteGit(fctx, candidate, "fetch", "--quiet", "--prune", deliveryProofOriginRemote, deliveryProofRefreshRefspec)
		cancel()
		if err != nil {
			// A failed refresh is REPORTED and the arm carries on with the view it
			// has; whatever it concludes from that view is judged on its own merits
			// (and an unmeasurable question lands on `unverified`, not on a refusal).
			reasons = append(reasons, fmt.Sprintf("the refresh of %s failed: %v", candidate, err))
			continue
		}
		return fmt.Sprintf("refreshed %s from %s before judging", candidate, deliveryProofOriginRemote), candidate, true
	}
	if len(reasons) == 0 {
		return "no directory to refresh: the row records neither a ground nor a repo", "", false
	}
	return "the destination view could NOT be refreshed — " + strings.Join(reasons, "; "), "", false
}

// deliveryProofContentPairs names the (srcDir, destDir) pairs the content arm
// may run in, with the REFRESHED directory first in BOTH roles when the
// pre-judgement fetch succeeded: that directory is the only one whose view of
// the destination is current, and whose object store therefore holds both the
// run's commits and the destination's tip. The rest is
// deliveryProofContentDirs' own rule (ground first, then the recorded repo,
// duplicates dropped) — this function adds ONE directory to that list and
// delegates, rather than re-implementing the pairing.
func deliveryProofContentPairs(ground, repo, refreshDir string, refreshed bool) [][2]string {
	if !refreshed || strings.TrimSpace(refreshDir) == "" {
		return deliveryProofContentDirs(ground, repo)
	}
	return deliveryProofContentDirs(refreshDir, "")
}

// deliveryProofTipReadableAnywhere reports whether ANY of these directories can
// resolve the tip's commit — the precondition for every patch and content
// comparison (they all read the run's own object).
func deliveryProofTipReadableAnywhere(ctx context.Context, dirs []string, tip string) bool {
	for _, dir := range dirs {
		if deliveryProofCommitReadable(ctx, dir, tip) {
			return true
		}
	}
	return false
}

// deliveryProofObjectAbsentNote is the sentence for the absence measured by
// LOOKING: the destination's history is readable here and does not carry this
// commit, and the commit itself is readable nowhere.
func deliveryProofObjectAbsentNote(out deliveryProofOutcome, tip, tipSource, tried string) string {
	return fmt.Sprintf(
		"run %s claims `%s` (branch %s, repo %s, ground %s) but %s: the tip %s (%s) is in NEITHER the ancestry "+
			"NOR the patches NOR the content of %s — the destination's own history is readable here and does not carry "+
			"that commit object at all, and the commit is readable nowhere else on this host, so no patch or content "+
			"comparison could have matched it either. A push deposits a commit's objects at its destination; a commit "+
			"the delivery point has never held was never delivered. Refresh: %s. Deliver it (the channel's push must "+
			"land it at the delivery point) and write back again, or leave the row OPEN (01a163df). Nothing was "+
			"deleted, moved, restored or pushed by this arm",
		out.TaskID, taskStatusCompleted, out.Branch, out.Repo, out.Ground, deliveryProofMarker,
		branchDeleteShortHash(tip), tipSource, tried, out.Refresh)
}

// TaskLandedDeliveryTip answers the tip THIS ROW's own clone-channel delivery
// recorded pushing, or "" when no such record exists — the reader the channel's
// empty gate needs to tell "this ground produced nothing" from "this ground's
// work is already on the integration branch" (row 01a182df).
//
// It is a thin EXPORT over the one parser (Rule 14: one implementation, so the
// writer TaskDeliveryRecordLanded and this reader cannot drift): the record is
// durable in the row's trail, which matters because the two facts usually meet
// in DIFFERENT processes — the round that pushed and the round that re-opened
// the ground and asked again.
func TaskLandedDeliveryTip(taskID, branch string) string {
	if strings.TrimSpace(branch) == "" {
		// The caller that has not resolved an address yet still has ONE the
		// reader accepts: the row's own `task/<id>` (deliveryProofRowAddresses
		// admits every name the row can legitimately be delivered under).
		branch = TaskGroundBranchName(taskID)
	}
	return deliveryProofLandedTip(taskID, branch)
}
