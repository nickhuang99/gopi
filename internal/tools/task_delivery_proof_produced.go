package tools

// task_delivery_proof_produced.go — THE SECOND WAY TO ANSWER "DID THIS RUN
// PRODUCE THIS TIP?", for the case where the FIRST witness cannot be asked at
// all because the ground is gone.
//
// THE DEFECT THIS REPAIRS (filed as row 01a18253-f7c4-7cf7-8cb3-868647a25401,
// measured 2026-10-28 on the live ledger). `tipIsTheCutPoint`
// (task_delivery_proof_cutpoint.go) answers "did this run produce any commit of
// its own?" — and it can only answer it from the GROUND's object store, because
// it compares the tip against the branch reflog's OLDEST entry and both objects
// have to be readable in one place. When the ground is already reclaimed
// (`devworkspace.GroundModelMissing`) it returns false — correctly, because an
// unread cut point must never manufacture a "produced nothing" verdict — and the
// caller then falls through to the containment arms.
//
// That fall-through is sound for a run that produced something and WRONG for a
// run that produced nothing, because of a tautology: the cut-point commit is
// already on the integration branch (it was cut FROM it), so
//
//	git merge-base --is-ancestor <tip> origin/master   ⇒ 0
//
// is satisfied by the tip being an ancestor of ITSELF. The row is then judged
// `delivered` — and `delivered` is the signal that RELEASES the ground and lets
// the writeback land. A run of two minutes that never made a commit is
// indistinguishable, on every surface, from one that delivered.
//
// WHICH PIECE OF EVIDENCE ACTUALLY SURVIVES THE GROUND — measured, not assumed.
// Four candidates were taken to the live ledger before any code was written:
//
//	(a) the row's landed record (`clone-delivery-landed`, deliveryProofLandedTip)
//	    — USABLE, and already read. It NAMES the tip, so it is this arm's best
//	    source for WHICH commit to judge; it cannot answer whether the run
//	    PRODUCED that commit (a channel that pushed the inherited cut point
//	    records exactly the same sentence — measured on 01a17dc1 below).
//	(b) the removal-audit branch-delete record's `sha` — NOT USABLE HERE. The
//	    field is optional and no arm ever wrote one for these branches: 4043
//	    branch-delete records on this host's sink, 477 carrying a `sha`, none for
//	    the branches of the rows in question (measured 2026-10-27, quoted in
//	    deliveryProofTipOf's own header).
//	(c) the commit's author/committer timestamps — USABLE, and it is what this
//	    file measures. Both are recorded INSIDE the commit object, so they
//	    survive the ground's deletion and any clone that still holds the object.
//	(d) the commit's parent — USABLE but NOT SUFFICIENT alone: "the tip has a
//	    parent" is true of every inherited commit and of every commit a run
//	    makes after its first. It is what makes (c) meaningful (a commit is
//	    produced by SOMEONE at SOME time; the question is whether that time
//	    falls inside THIS row's execution), not a verdict by itself.
//
// So the verdict rests on (c) with (a) naming the subject, and the measurement
// is a DISPROOF: the tip was produced by this run only if it can have been
// produced during the run at all. Both stamps earlier than the row's execution
// start ⇒ the commit existed before this run began ⇒ it cannot be this run's
// work. Anything else (one stamp inside the window, no clock on the row, an
// unreadable commit) is NOT a disproof and the arm says nothing.
//
// MEASURED ON THE LIVE LEDGER (2026-10-28, `--db /home/user/.gopi/memory.db`,
// 275 rows carrying `delivery-proof-unverified`, 60 of them judged `delivered`):
// this witness DISPROVES exactly ONE row and leaves fifty-nine alone —
//
//	DISPROVED 01a17dc1-4fe2-7c63-9b1d-f1add338eda8 tip=6c752f685
//	          author=10-27T23:30:31 committer=10-27T23:38:28 start=10-27T23:39:11(claimed_at)
//	kept       … 59 rows …
//	SUMMARY   disproof=1 kept=59 nowitness=0
//
// and that one row IS the false positive: its ground was cut at 6c752f6, its
// recorded tip is 6c752f685 (the SAME commit), the run lasted 2m24s
// (`in_progress 23:39:11 → completed 23:41:43`), it walked away leaving two
// untracked `.bak` files in its session directory, and the channel's landed
// record nevertheless says "delivered … at 6c752f685" because the push of an
// unmoved HEAD succeeds trivially.
//
// THE OTHER DIRECTION IS THE CONSTANT DANGER, and it is why every reading here is
// a value with a stated absence (Rule 15) rather than a bare bool: a witness that
// answered "not produced" on a missing clock would turn every legacy row into
// `unknown`. The census confirms the size of that risk — the population the
// previous repair (d370a6e) recovered had grown from 42 rows to 60 by the time
// this arm was measured, and after it is in place 59 keep `delivered` and ONE
// (`01a17dc1`) moves to `unknown`. A row with no readable execution clock is NOT
// a disproof, and TestDeliveryProof_ProducedWitnessIsThreeValued pins that arm.

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// deliveryProofClockSkewSeconds is the slack granted to a clock comparison.
//
// It exists because the two sides come from DIFFERENT clocks: the row's start
// stamp is written by the gopi process on this host, while a commit's stamps are
// written by whichever git process made the commit — possibly on another host
// (the clone channel clones from a peer) whose clock is a little ahead or
// behind. Without slack, a run whose own first commit carries a stamp a few
// seconds "before" the claim would be called a disproof, which is a FALSE
// refusal produced by clock skew rather than by evidence.
//
// THE VALUE IS BRACKETED FROM BOTH SIDES BY THE LIVE LEDGER, and the bracket is
// narrow (measured 2026-10-28 against the 275-row census, 60 rows judged
// `delivered`). Per row the two gaps are (run start − author stamp) and (run
// start − committer stamp) in seconds; a POSITIVE gap means the stamp is earlier
// than the run began:
//
//	the ONE row this witness DISPROVES (01a17dc1)
//	    author gap +520s, committer gap  +43s
//	the FIFTY-NINE rows it must NOT touch
//	    largest author gap     +64728s   ← an adopted commit keeps its author date
//	    largest COMMITTER gap     −152s   ← every one committed AFTER it began
//
// So any value in (0, 43) separates the class, and this constant must stay BELOW
// 43 or the false positive slips through. It is 10 for a stated reason: enough
// to absorb a few seconds of genuine cross-host skew between the git that wrote
// the stamp and the gopi process that wrote the row's clock, without approaching
// the 43s the disproof row relies on. The headroom on each side is written down
// so a later reader can move this with evidence rather than by feel — 33s before
// the false positive is missed, 162s before a delivered row is wrongly disowned.
//
// The ASYMMETRY the numbers show is itself the reason BOTH stamps must be early:
// a preserved AUTHOR date is ordinary (adoption, cherry-pick, rebase) and 59 rows
// exhibit it; a preserved COMMITTER date is not, because the committer stamp is
// written by the process that just made the commit.
const deliveryProofClockSkewSeconds = 10

// deliveryProofProduced answers "could THIS RUN have produced THIS TIP?" from
// evidence that survives the ground's deletion, and returns the reading it used
// so a refusal can quote it.
//
// Three-valued, on purpose (Rule 15):
//
//	verdict == deliveryProofProducedYes  — a stamp falls inside the run's window,
//	                                       so the tip may be this run's work.
//	verdict == deliveryProofProducedNo   — BOTH stamps predate the run's start by
//	                                       more than the skew, so the commit
//	                                       existed before the run began.
//	verdict == deliveryProofProducedUnreadable — no clock on the row, or the
//	                                       commit's stamps could not be read. NOT
//	                                       a disproof; the caller must fall
//	                                       through exactly as it did before.
//
// `dir` is the directory whose object store holds `tip` — the ground when it is
// alive, else the row's recorded repo. An unreadable commit there is
// `unreadable`, never `no`.
//
// `dirs` is the ORDERED list of directories whose object stores may hold `tip`
// — the ground when it is alive, else the row's recorded repo AND every ref of
// it that carries the row's own address (see deliveryProofProducedDirs). It was
// a single directory until the incident below, and a single directory is wrong
// in a way that fails SILENTLY: the FIRST one that cannot resolve the sha ends
// the question, so a tip sitting on `refs/heads/task/<id>` of a repository whose
// `master` does not contain it answered `unreadable` while the commit was
// readable one ref away.
//
// THE GROUND-EXISTS CASE (row 01a21005, measured 2026-11-25). That row's
// deliverable was `repo=/home/user/work/sudoku`, `branch=master`, and its
// recorded tip was the repository's master tip — a commit that existed BEFORE
// the run began. The reading took `dir=deliveryProofTipDir(repo,"")=repo`,
// resolved the commit there, compared its stamps with the row's clock, and
// answered `no`; but the ROW carried no execution clock at all
// (`created_at`/`claimed_at`/`in_progress_at` all empty — the ledger row never
// reached this host's `tasks` table), so the arm answered `unreadable` and the
// write went through as `delivery-proof-unverified`. The run had produced its
// real commit on `refs/heads/task/<id>`, which this single-directory read never
// looked at.
func deliveryProofProduced(ctx context.Context, taskID string, dirs []string, tip string) (verdict, evidence string) {
	tip = strings.TrimSpace(tip)
	if tip == "" {
		return deliveryProofProducedUnreadable, "no tip was named, so there is no commit to ask about"
	}
	start, clockSource, ok := deliveryProofRowStart(taskID)
	if !ok {
		return deliveryProofProducedUnreadable, fmt.Sprintf(
			"row %s carries no readable execution clock (created_at / claimed_at / in_progress_at all empty), "+
				"so when the tip was made cannot be compared with when the run ran", taskID)
	}
	short := branchDeleteShortHash(tip)
	read := ""
	for _, dir := range dirs {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		if out := deliveryProofGitRead(ctx, dir, "log", "-1", "--format=%at %ct", tip); out != "" {
			read = out
			break
		}
	}
	if read == "" {
		if len(deliveryProofProducedNonEmpty(dirs)) == 0 {
			return deliveryProofProducedUnreadable, fmt.Sprintf(
				"no directory that can read %s was recorded, so its commit stamps were never read", short)
		}
		return deliveryProofProducedUnreadable, fmt.Sprintf(
			"%s is not readable in any directory this row can ask (%s), so its commit stamps were never read",
			short, strings.Join(deliveryProofProducedNonEmpty(dirs), ", "))
	}
	fields := strings.Fields(read)
	if len(fields) != 2 {
		return deliveryProofProducedUnreadable, fmt.Sprintf(
			"the commit stamps of %s read as %q, which is not the two-number shape this arm measures", short, read)
	}
	var author, committer int64
	if _, err := fmt.Sscan(fields[0], &author); err != nil || author <= 0 {
		return deliveryProofProducedUnreadable, fmt.Sprintf(
			"the author stamp of %s read as %q, which is not a POSIX time", short, fields[0])
	}
	if _, err := fmt.Sscan(fields[1], &committer); err != nil || committer <= 0 {
		return deliveryProofProducedUnreadable, fmt.Sprintf(
			"the committer stamp of %s read as %q, which is not a POSIX time", short, fields[1])
	}
	limit := int64(start) - deliveryProofClockSkewSeconds
	ev := fmt.Sprintf("%s: author %s, committer %s; the run's %s %s",
		short, deliveryProofClockStamp(author), deliveryProofClockStamp(committer),
		clockSource, deliveryProofClockStamp(int64(start)))
	if author < limit && committer < limit {
		return deliveryProofProducedNo, ev
	}
	return deliveryProofProducedYes, ev
}

// The three values of deliveryProofProduced. Named constants, not bare strings
// (Rule 1b), because a caller comparing them by literal is how two spellings of
// one verdict appear.
const (
	deliveryProofProducedYes        = "yes"
	deliveryProofProducedNo         = "no"
	deliveryProofProducedUnreadable = "unreadable"
)

// deliveryProofRowStart reads the moment THIS ROW — every attempt of it — began
// working on its ground. The bound it returns is the EARLIEST attempt, not the
// current one.
//
// WHY THE EARLIEST ATTEMPT AND NOT THE CURRENT STRETCH (measured 2026-12-01, row
// 01a22e7a-a62d-75ad-afaf-a277b4b3354c). That row ran, committed
// 3d8431307724 at 06:02:51, ended cleanly, and never wrote a terminal status; it
// was then `--resume`d. A resume is NOT a new row: it takes over the SAME ground,
// the same branch, the same session id — and the commit the FIRST attempt made is
// still sitting in that ground. The pre-fix bound was `in_progress_at`, which
// names only the CURRENT stretch (the resume's own start, 06:06:10), so the row's
// own commit was measured to be 3m19s "before the run began" and the close-out
// refused it with `MEASURED NOTHING TO DELIVER`. Every row of the shape
// "ran → never wrote a terminal status → resumed" is wedged that way, forever,
// while the queue reads `in_progress` as "somebody is still working".
//
// WHAT THE BOUND IS NOW, in order of how precisely each source names the start of
// the row's work on this ground:
//
//  1. the row's OWN append-only trail: the earliest `in_progress` transition it
//     ever recorded (task_events). Every attempt — the first run and each resume
//     — begins with one, and nothing rewrites the trail, so this is the only
//     stamp that survives a resume unchanged;
//  2. the current `in_progress_at` (the current stretch's start);
//  3. `claimed_at`;
//  4. `created_at`.
//
// The answer is the MINIMUM of (1) and whichever of (2)–(4) applies, because a
// resume overwrites (2) and (3) with its own "now" while leaving (1) intact —
// taking the minimum is what makes the bound cover all attempts instead of the
// last one.
//
// WHY THIS DOES NOT WEAKEN THE GUARD (the reverse arm the suite pins): the bound
// still belongs to THIS ROW ALONE. A commit made before the row first started —
// the ground's cut point, a commit of somebody else's run, the delivery point's
// history — is still outside it and is still refused. What changed is only that
// the span now includes the row's own earlier attempts.
//
// ALL FOUR SOURCES ARE GROUND-INDEPENDENT — they live in the ledger, not in a
// directory — which is the whole reason this witness can be asked at close-out
// after the ground has been reclaimed. The fallback order is not a convenience:
// on this host's legacy rows `in_progress_at` is NULL (the column arrived later)
// and `claimed_at` is the only stamp that marks when the run actually started
// work (measured on the census rows: `in_progress=(none)` for every one of them,
// `claimed=` populated).
//
// ok=false means the row carries NO clock at all — an honest absence, and the
// caller treats it as "not a disproof" rather than as "produced nothing".
func deliveryProofRowStart(taskID string) (start float64, source string, ok bool) {
	if strings.TrimSpace(taskID) == "" {
		return 0, "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), reclaimGitTimeout)
	defer cancel()
	db, err := openTasksDBReadOnly(ctx, memoryDBPath())
	if err != nil {
		taskNotifyLog("delivery proof: the clock of %s could not be read: %v", taskID, err)
		return 0, "", false
	}
	defer db.Close()
	row, err := taskByID(ctx, db, taskID)
	if err != nil || row == nil {
		taskNotifyLog("delivery proof: the clock of %s could not be read: %v", taskID, err)
		return 0, "", false
	}
	return rowExecutionStartBound(ctx, db, row, taskID)
}

// rowExecutionStartBound is THE bound ("when did this row begin working on its
// ground?") as ONE implementation, because two arms ask it — the produced-tip
// witness and the row-repository window — and two answers would mean two windows
// (Rule 14). It takes the ledger handle and the row the caller already read, so
// neither caller opens the database twice.
//
// The answer is the MINIMUM of the row's own trail's first `in_progress`
// transition and whichever column stamp applies. A resume OVERWRITES the columns
// with its own "now" while the trail keeps every attempt, so the minimum is what
// makes the bound cover all attempts instead of the last one — and it stays
// strictly inside THIS ROW (a commit made before this row ever started is still
// outside it).
func rowExecutionStartBound(ctx context.Context, db *sql.DB, row *Task, taskID string) (start float64, source string, ok bool) {
	// THE CURRENT STRETCH, by the ledger column whose meaning is most precise.
	cur, curSource, curOK := 0.0, "", false
	switch {
	case row.HasInProgressAt && row.InProgressAt > 0:
		cur, curSource, curOK = row.InProgressAt, rowRepoWindowClockInProg, true
	case row.HasClaim && row.ClaimedAt > 0:
		cur, curSource, curOK = row.ClaimedAt, rowRepoWindowClockClaimed, true
	case row.CreatedAt > 0:
		cur, curSource, curOK = row.CreatedAt, rowRepoWindowClockCreated, true
	}
	// AND THE EARLIER ATTEMPTS, from the row's own trail. A trail that cannot be
	// read is an ABSENCE (the legacy ledgers have no such table), never a zero —
	// the fallback below answers exactly as it did before this bound existed.
	first, firstOK := deliveryProofFirstAttemptStamp(ctx, db, taskID)
	if firstOK && (!curOK || first < cur) {
		return first, deliveryProofRowStartFirstAttemptSource, true
	}
	if curOK {
		return cur, curSource, true
	}
	return 0, "", false
}

// deliveryProofRowStartFirstAttemptSource names the source when the row's own
// trail supplied the bound. It is a constant (Rule 1b) because the refusal
// sentence quotes it verbatim and a reader recomputes the window from it.
const deliveryProofRowStartFirstAttemptSource = "the earliest in_progress transition on this row's own trail " +
	"(every attempt of a resumed row begins with one)"

// deliveryProofFirstAttemptStamp reads the earliest `in_progress` transition the
// row's append-only trail holds — i.e. when the FIRST attempt on this ground
// began. ok=false when the trail carries no such entry (a legacy ledger, a row
// that was never executed, or a table this database does not have).
//
// It is a MIN over the trail rather than a per-attempt structure on purpose: the
// ledger records each transition and never edits one, so the minimum IS "the
// first attempt" with no new column, no new event and no new table (Rule 35).
func deliveryProofFirstAttemptStamp(ctx context.Context, db *sql.DB, taskID string) (float64, bool) {
	var at sql.NullFloat64
	err := db.QueryRowContext(ctx,
		`SELECT MIN(created_at) FROM task_events WHERE task_id = ? AND event = ?`,
		taskID, taskStatusInProgress).Scan(&at)
	if err != nil {
		// A MISSING TRAIL IS NOT AN ERROR, and it must not be silent either: the
		// bound falls back to the columns above, which is the pre-fix behaviour.
		if !isMissingTableErr(err) {
			taskNotifyLog("delivery proof: the trail of %s could not be read (%v) — the window falls back to the "+
				"row's own stamps, so an earlier attempt will not be covered", taskID, err)
		}
		return 0, false
	}
	if !at.Valid || at.Float64 <= 0 {
		return 0, false
	}
	return at.Float64, true
}

// deliveryProofClockStamp renders one POSIX second for a refusal sentence. It is
// local time because every stamp it is compared against is written by a process
// on this host in this zone, and a reader checking the sentence by hand will be
// reading `git log --date=iso` output.
func deliveryProofClockStamp(sec int64) string {
	if sec <= 0 {
		return "(none)"
	}
	return time.Unix(sec, 0).Format(time.RFC3339)
}

// deliveryProofProducedNonEmpty drops the blank entries from the ordered
// directory list, so a sentence that names "the places asked" never prints an
// empty slot (Rule 15: an absence must be stated, not rendered as a gap).
func deliveryProofProducedNonEmpty(dirs []string) []string {
	out := make([]string, 0, len(dirs))
	for _, d := range dirs {
		if strings.TrimSpace(d) != "" {
			out = append(out, d)
		}
	}
	return out
}

// deliveryProofProducedDirs is the ORDERED list of directories the produced-
// nothing witness may read `tip`'s commit stamps in: the ground the run worked
// in first (its object store is the one the run committed into), then the
// recorded repo.
//
// WHY THE REPO IS ASKED AT ALL, and why one directory was not enough (measured
// 2026-11-25, row 01a21005): a run whose deliverable is a PURE LOCAL repository
// commits on `refs/heads/task/<id>` of that repository while its recorded
// branch (`master`) never moves. A single-directory read of `master` answers
// either "the tip is not readable here" (the commit is only on the task branch)
// or measures the WRONG commit — and both end in "cannot measure", which the
// close-out lets through. The repo is one object store, so the second entry
// nearly always answers where the first could not; the ORDER is what keeps the
// ground's own view authoritative when it exists.
func deliveryProofProducedDirs(repo, ground string) []string {
	var out []string
	seen := map[string]bool{}
	for _, dir := range []string{strings.TrimSpace(ground), strings.TrimSpace(repo)} {
		if dir == "" || seen[SamePath(dir)] {
			continue
		}
		seen[SamePath(dir)] = true
		out = append(out, dir)
	}
	return out
}
