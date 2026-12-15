package tools

// task_row_repo_window_commits.go — THE MEASUREMENT the "produced nothing" scope
// clause used to only TALK about.
//
// THE GAP THIS CLOSES (epic 2026-11-24, following row 01a20aa1-eee3). The scope
// clause composed by task_produced_nothing_scope.go narrowed the CONCLUSION
// correctly and then said, of the row's own declared repository:
//
//	the row's own deliverable.repo is <path>, a DIFFERENT repository that
//	nothing here measured
//
// That sentence is honest and it is also the whole defect: the repository the
// ROW ITSELF named was never measured, so the reader was told "look elsewhere"
// by a measurement that had never looked. This file looks — at exactly ONE
// directory (the one the row declares), with exactly ONE `git log`, judged
// against exactly ONE fact the ledger already keeps (the row's own execution
// window).
//
// WHAT IT IS NOT, and every clause here is a constraint the epic attached:
//
//	· it does NOT walk the host's checkouts. One row names one repository, and
//	  that is the only directory read (no workspace scan, no sibling search);
//	· it does NOT change a verdict. `deliveryProofOutcome.State` and
//	  `deliverableTipOutcome.Verdict` are computed exactly as before — the value
//	  this file produces feeds a SENTENCE, never a decision;
//	· it does NOT re-do the narrowing of 08b43a693/1c732e1: the conclusion
//	  ("not a commit of this run") and its scope clause stand untouched, and the
//	  measurement is inserted INTO that clause rather than stated beside it;
//	· it adds no persistent dependency (Rule 35): one `git log` through the
//	  existing runner, one existing read-only ledger opener;
//	· what it cannot measure it SAYS it cannot measure (Rule 15) — an
//	  unreadable directory, an unreadable ledger, a row with no clock and a git
//	  that refused are four distinct sentences, never a silent zero.
//
// THE CRITERION IS TWO STAGES, and the SECOND one is what decides attribution
// (epic 2026-11-24, following row 01a20ad5's own measurement).
//
// STAGE 1 — the window NARROWS THE SEARCH. A commit is a CANDIDATE only when
// EITHER of its stamps falls inside [start, end] (slack on both edges, see
// rowRepoStampInWindow). It is deliberately the same comparison
// task_delivery_proof_produced.go already uses for a commit's own age
// (author/committer stamps vs the row's clock), so two arms cannot disagree
// about when "this run" began: a cherry-picked or rebased commit keeps its
// AUTHOR date while its COMMITTER date is the moment it was rewritten, and the
// census behind deliveryProofClockSkewSeconds measured 59 of 60 delivered rows
// exhibiting exactly that asymmetry. A window alone, however, answers only "was
// this commit made while the row ran?" — on a busy host the answer is YES for
// other rows' work, and the pre-fix sentence then read that as "this run DID
// commit in that repository" (measured: row 01a20ad5's own sentence named
// 1c732e16c / 909586d48 / e07b0f625, whose `task:` trailers name
// 01a20ad0 / 01a20ae6 / 01a20aca — three OTHER rows).
//
// STAGE 2 — THE TRAILER DECIDES THE ATTRIBUTION. Every commit gopi's own commit
// path writes carries the ledger reference `task: <task-id>` in its body
// (gitcommit.TaskTrailerLineFmt — Rule 14: one spelling of the trailer,
// referenced and never re-typed). That line is written BY THE ROW THAT MADE THE
// COMMIT, so it is evidence of attribution rather than of timing, and it is the
// only stage whose answer is a finding:
//
//	· trailer == this row's id  → Count (this is a commit OF this row), named in
//	  Shas;
//	· a DIFFERENT task's trailer → NOT counted, and counted in Foreign with its
//	  ids in ForeignShas, so the sentence can say whose work it saw instead of
//	  silently dropping it;
//	· NO trailer at all         → NOT counted as this row's, and counted in
//	  Unattributed: a hand-made or another tool's commit. The window still
//	  narrowed it, so the honest sentence is "N commit(s) fell in the window but
//	  their attribution was never verified" — never "this run did commit here".
//
// THE AUTHOR FIELD IS NOT A CRITERION, and that is measured rather than
// stylistic: every run commits as the same identity (`gopi <gopi@gopi>`), so an
// author comparison answers "yes" or "no" for the whole repository and carries
// no information about which row the commit belongs to.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nickhuang99/gopi/internal/gitcommit"
)

const (
	// rowRepoWindowLogCap bounds the walk. A run's own commits are always the
	// NEWEST ones, so a bounded history read is the smallest sample that can
	// answer the question — and an unbounded `git log --all` over a large
	// repository is a read nobody asked this sentence to pay for (Rule 27's
	// spirit: never manufacture work for a number).
	rowRepoWindowLogCap = 500

	// rowRepoWindowLogFormat is the ONE format this file parses: the commit's
	// full id, its two POSIX stamps and its BODY, the fields of one record
	// separated by a space and the records by git's own `%x1e` escape for ASCII
	// record separator — a control byte, so no commit body can ever split a
	// record. The body is read because the ATTRIBUTION trailer lives in it; the
	// window alone never decided whose commit a commit was (see this file's
	// header). SplitN (not Fields) is what keeps a body containing spaces whole.
	rowRepoWindowLogFormat = "%H" + rowRepoWindowFieldSep + "%at" + rowRepoWindowFieldSep +
		"%ct" + rowRepoWindowFieldSep + "%B" + rowRepoWindowRecordSepEscape

	// rowRepoWindowRecordSepEscape is what goes INTO the format (git's `%xNN`
	// spelling) and rowRepoWindowRecordSep is the BYTE it renders to — the two are
	// different strings and the parser needs the second one. Splitting the output
	// on the escape's four literal characters would match nothing at all and turn
	// every reading into a silent zero, so they are two named constants rather
	// than one used both ways.
	rowRepoWindowRecordSepEscape = "%x1e"
	rowRepoWindowRecordSep       = "\x1e"

	// rowRepoWindowShaLen is how many characters of a commit id the sentence
	// names — the same abbreviation the neighbouring arms use, so a reader can
	// copy one sha from two sentences and land on one commit (Rule 1).
	rowRepoWindowShaLen = branchDeleteShortHashLen

	// rowRepoWindowShasShown caps how many ids a sentence lists; the count is
	// always the measured count, and a truncated list says "+N more" so the two
	// numbers can never be read as disagreeing.
	rowRepoWindowShasShown = 3

	// rowRepoWindowFieldSep separates the two stamps from the id and the body,
	// and rowRepoWindowFieldsPerRecord is how many fields one RECORD carries (id,
	// author stamp, committer stamp, body). A record whose field count disagrees
	// is skipped rather than guessed at — the parser states its own shape.
	rowRepoWindowFieldSep        = " "
	rowRepoWindowFieldsPerRecord = 4

	// The git spelling of the ONE read (Rule 1b/13).
	rowRepoWindowLogVerb     = "log"
	rowRepoWindowAllFlag     = "--all"
	rowRepoWindowMaxCountFmt = "-n%d"
	rowRepoWindowFormatFlag  = "--format="
	rowRepoWindowMoreFmt     = "+%d more"

	// rowRepoWindowTrailerDelim is the ONE delimiter a `task:` trailer line uses
	// after gitcommit.TaskTrailerKey; matching it with the key is what makes the
	// recognizer a LINE match rather than a substring anywhere in the body.
	rowRepoWindowTrailerDelim = ":"

	rowRepoWindowClockInProg  = "in_progress_at"
	rowRepoWindowClockClaimed = "claimed_at"
	rowRepoWindowClockCreated = "created_at"
	rowRepoWindowClockEnded   = "ended_at"
	rowRepoWindowClockNow     = "now (the row has not ended)"
	// rowRepoWindowClockEndedStale says the row's ended_at belongs to an EARLIER
	// attempt and was therefore not used as the upper bound (see
	// rowRepoExecutionWindow). It is a distinct clock NAME rather than a silent
	// substitution, because a reader recomputing the window has to know which
	// stamp the second number is.
	rowRepoWindowClockEndedStale  = "now (the row's ended_at belongs to an earlier attempt, so it is not this window's end)"
	rowRepoWindowNotMeasuredNo    = "the row declares no repository, so there is nothing to measure"
	rowRepoWindowNotMeasuredNoRow = "no task id was named, so no commit could be attributed to it"

	// rowRepoWindowTrailerFmt renders the ledger reference ONE way, from
	// gitcommit's own key constant, so this arm and every commit-writing arm
	// spell the trailer identically (Rule 14). Its `%s` is the task id.
	rowRepoWindowTrailerFmt = gitcommit.TaskTrailerKey + rowRepoWindowTrailerDelim + " %s"
)

// rowRepoWindowMeasurement is ONE reading of the row's declared repository, with
// the window it was judged against and — when it could not be taken — WHY
// (Rule 15: an unmeasured read is a sentence, never a zero).
type rowRepoWindowMeasurement struct {
	// Repo is the directory as the row recorded it (never re-spelled: the
	// clause names what the ledger says).
	Repo string
	// StartedAt / EndedAt are the window's bounds, in POSIX seconds, and
	// StartClock / EndClock name WHICH ledger field produced each — so a reader
	// can re-take the same reading with the same command.
	StartedAt  float64
	EndedAt    float64
	StartClock string
	EndClock   string
	// Count is how many commits the window caught AND whose `task:` trailer
	// names THIS row — the only number that is a finding about attribution;
	// Shas are their abbreviated ids (capped at rowRepoWindowShasShown).
	Count int
	Shas  []string
	// Unattributed is how many commits the window caught whose body carries NO
	// `task:` trailer at all: a commit made by hand or by another tool, which the
	// window can only narrowed to — never attribute (Rule 15: the sentence says
	// "attribution was never verified", it does not claim the commit).
	Unattributed int
	// UnattributedShas are their abbreviated ids, capped the same way.
	UnattributedShas []string
	// Foreign is how many commits the window caught whose trailer names a
	// DIFFERENT row: those are measured facts about somebody else's work, and the
	// count exists so the sentence can say what it saw instead of silently
	// dropping it.
	Foreign     int
	ForeignShas []string
	// Walked is how many commits the bounded history read actually examined, so
	// "0 in the window" can be told apart from "nothing was walked".
	Walked int
	// Measured is true only when the git read ran and its output was parsed.
	Measured bool
	// Reason is the stated absence when Measured is false ("" otherwise).
	Reason string
}

// rowRepoWindowCommits measures the repository the row DECLARES for commits that
// BOTH fell inside the row's own execution window AND carry this row's `task:`
// trailer. The window narrows; the trailer decides (see this file's header for
// the measured reason a window alone was a false-positive factory).
//
// It never returns an error: every failure mode is folded into the measurement's
// Reason, because its only consumer composes a sentence and a sentence must not
// be able to fail a run (Rule 15's loud-but-harmless half).
func rowRepoWindowCommits(ctx context.Context, taskID, rowRepo string) rowRepoWindowMeasurement {
	m := rowRepoWindowMeasurement{Repo: strings.TrimSpace(rowRepo)}
	if m.Repo == "" {
		m.Reason = rowRepoWindowNotMeasuredNo
		return m
	}
	if strings.TrimSpace(taskID) == "" {
		// Without a row id there is no trailer to look for, so no commit could be
		// attributed: the reading is an ABSENCE, never a count of the window.
		m.Reason = rowRepoWindowNotMeasuredNoRow
		return m
	}
	start, startClock, end, endClock, ok := rowRepoExecutionWindow(taskID)
	if !ok {
		m.Reason = fmt.Sprintf(
			"the row's execution window could not be read from the ledger (in_progress_at / claimed_at / created_at " +
				"all empty), so no commit of it could be dated to this run")
		return m
	}
	m.StartedAt, m.EndedAt, m.StartClock, m.EndClock = start, float64(end), startClock, endClock
	if liveDir(m.Repo) == "" {
		m.Reason = fmt.Sprintf("%s is not a live directory, so its history was never read", m.Repo)
		return m
	}
	if _, err := taskGitRepoIdentityKey(m.Repo); err != nil {
		m.Reason = fmt.Sprintf("%s is not a readable git work tree (%v), so its history was never read", m.Repo, err)
		return m
	}
	out, err := branchDeleteGit(ctx, m.Repo, rowRepoWindowLogVerb, rowRepoWindowAllFlag,
		fmt.Sprintf(rowRepoWindowMaxCountFmt, rowRepoWindowLogCap),
		rowRepoWindowFormatFlag+rowRepoWindowLogFormat)
	if err != nil {
		m.Reason = fmt.Sprintf("`git %s` refused in %s (%v), so its history was never read",
			rowRepoWindowLogVerb, m.Repo, err)
		return m
	}
	m.Measured = true
	for _, record := range strings.Split(out, rowRepoWindowRecordSep) {
		// git separates one `--format` record from the next with a newline AFTER
		// the record separator, so every record but the first arrives with a
		// leading "\n"; trimming it is what keeps field 0 an id instead of
		// "\n<id>" (a silently truncated sha is exactly the shape that made this
		// parser skip records). The format ends the last record with the separator,
		// so that tail trims to "" and is not a commit.
		record = strings.TrimSpace(record)
		if record == "" {
			continue
		}
		fields := strings.SplitN(record, rowRepoWindowFieldSep, rowRepoWindowFieldsPerRecord)
		if len(fields) != rowRepoWindowFieldsPerRecord {
			continue // a shape this parser does not know
		}
		m.Walked++
		var author, committer float64
		if _, e := fmt.Sscan(fields[1], &author); e != nil {
			continue
		}
		if _, e := fmt.Sscan(fields[2], &committer); e != nil {
			continue
		}
		// STAGE 1 — the window narrows the search.
		if !rowRepoStampInWindow(author, start, end) && !rowRepoStampInWindow(committer, start, end) {
			continue
		}
		// STAGE 2 — the trailer decides the attribution.
		switch rowRepoTrailerOwner(fields[3], taskID) {
		case rowRepoTrailerThisRow:
			m.Count++
			if len(m.Shas) < rowRepoWindowShasShown {
				m.Shas = append(m.Shas, rowRepoShortSha(fields[0]))
			}
		case rowRepoTrailerNone:
			m.Unattributed++
			if len(m.UnattributedShas) < rowRepoWindowShasShown {
				m.UnattributedShas = append(m.UnattributedShas, rowRepoShortSha(fields[0]))
			}
		default:
			m.Foreign++
			if len(m.ForeignShas) < rowRepoWindowShasShown {
				m.ForeignShas = append(m.ForeignShas, rowRepoShortSha(fields[0]))
			}
		}
	}
	return m
}

// rowRepoTrailerVerdict is the THREE answers `task:` attribution can give, and
// they are three because a commit with no trailer is a different fact from a
// commit belonging to another row (Rule 15: never let two facts share one word).
type rowRepoTrailerVerdict int

const (
	// rowRepoTrailerThisRow — the body carries `task: <this row>`.
	rowRepoTrailerThisRow rowRepoTrailerVerdict = iota
	// rowRepoTrailerNone — the body carries no `task:` trailer at all.
	rowRepoTrailerNone
	// rowRepoTrailerOther — the body carries a `task:` trailer naming another row.
	rowRepoTrailerOther
)

// rowRepoTrailerOwner reads the `task:` trailer out of ONE commit body and says
// whose commit it is.
//
// The trailer is matched as a WHOLE BODY LINE (`task: <id>` at the start of a
// line), never as a substring: a body that mentions `task: <some id>` inside a
// paragraph is prose about a commit, and the ledger reference gopi's commit path
// writes is a line of its own (gitcommit.TaskTrailerLineFmt). Matching a
// substring would let a commit that merely TALKS about another row's id be
// attributed to it.
func rowRepoTrailerOwner(body, taskID string) rowRepoTrailerVerdict {
	mine := fmt.Sprintf(rowRepoWindowTrailerFmt, strings.TrimSpace(taskID))
	verdict := rowRepoTrailerNone
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == mine {
			return rowRepoTrailerThisRow
		}
		if strings.HasPrefix(line, gitcommit.TaskTrailerKey+rowRepoWindowTrailerDelim) {
			verdict = rowRepoTrailerOther
		}
	}
	return verdict
}

// rowRepoStampInWindow answers whether ONE stamp falls inside [start, end].
//
// The slack is the delivery proof's own (deliveryProofClockSkewSeconds), applied
// on BOTH edges: the commit's stamp is written by whichever git process made the
// commit — possibly on the peer the ground was cloned from — while the row's
// clock is written here, so an exact comparison would call a genuine commit of
// this run "outside" over a few seconds of cross-host skew. One constant, so the
// two arms that ask "is this when the run ran?" cannot drift apart (Rule 14).
func rowRepoStampInWindow(stamp float64, start, end float64) bool {
	if stamp <= 0 || start <= 0 {
		return false
	}
	slack := float64(deliveryProofClockSkewSeconds)
	return stamp >= start-slack && stamp <= end+slack
}

// rowRepoShortSha abbreviates one commit id for the sentence (Rule 1: the length
// is a named constant; a shorter id is returned unchanged so a caller never
// slices past its input).
func rowRepoShortSha(sha string) string {
	sha = strings.TrimSpace(sha)
	if len(sha) <= rowRepoWindowShaLen {
		return sha
	}
	return sha[:rowRepoWindowShaLen]
}

// rowRepoExecutionWindow reads the row's execution window from the ledger: the
// start from the SAME bound the produced-tip witness uses — the EARLIEST attempt
// on this row's own trail, then in_progress_at, claimed_at, created_at
// (deliveryProofRowStart is the ONE implementation, Rule 14) — and the end from
// its ended_at when that stamp still belongs to the open stretch, else NOW.
//
// THE START IS SHARED ON PURPOSE. Two arms asking "when did this run work?" must
// not disagree: a window that named only the CURRENT stretch measured a resumed
// row's own earlier commit as "before the run began" (row 01a22e7a, 2026-12-01),
// and a second arm computing its own start would keep that defect alive in the
// sentence while the verdict was repaired.
//
// Why NOW is a legitimate upper bound: a produced-nothing sentence is composed at
// the row's own close-out, so "this run ran until a moment ago" is the fact; a
// commit whose stamps land after that moment belongs to a later run and must not
// be attributed to this one, which is exactly what bounded it.
//
// AND A STALE `ended_at` IS NOT AN UPPER BOUND (measured 2026-12-01, same row).
// `TaskStampHolder` — the `failed → in_progress` resume fast path — used to move
// the row back to in_progress WITHOUT clearing the ended_at the failed attempt
// wrote, so the window came back as [06:06:10, 06:04:52]: an EMPTY SET, and every
// commit fell outside it by construction. The end is therefore decided by the
// ROW'S STATUS: a terminal row's `ended_at` bounds its window, and a row that is
// still running is bounded by NOW — the stamp on a running row belongs to an
// earlier attempt, and using it truncates the window at that attempt's death so
// everything the RESUME produced falls outside it. The dismissal is reported as
// its own clock name (never a silent substitution), the write side clears the
// column too (TaskStampHolder) — both halves, because a reader that trusts a
// broken column and a writer that leaves it broken fail the same rows.
//
// ok=false means the ledger carried NO start stamp at all — an honest absence
// the caller reports instead of comparing against zero.
func rowRepoExecutionWindow(taskID string) (start float64, startClock string, end float64, endClock string, ok bool) {
	if strings.TrimSpace(taskID) == "" {
		return 0, "", 0, "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), reclaimGitTimeout)
	defer cancel()
	db, err := openTasksDBReadOnly(ctx, memoryDBPath())
	if err != nil {
		taskNotifyLog("row-repo window %s: the ledger could not be read: %v", taskID, err)
		return 0, "", 0, "", false
	}
	defer db.Close()
	row, err := taskByID(ctx, db, taskID)
	if err != nil || row == nil {
		taskNotifyLog("row-repo window %s: the row could not be read: %v", taskID, err)
		return 0, "", 0, "", false
	}
	start, startClock, ok = rowExecutionStartBound(ctx, db, row, taskID)
	if !ok {
		return 0, "", 0, "", false
	}
	// THE STALE SHAPE IS "ended_at PREDATES THE START" — nothing more (measured
	// 2026-12-01 on row 01a22e7a, whose live values make it visible: trail
	// 06:02:20, in_progress_at 06:06:10, ended_at 06:04:52). The pre-fix window
	// was [in_progress_at, ended_at] = [06:06:10, 06:04:52]: an EMPTY SET. With
	// the bound now taken from the earliest attempt, the same stamp lands INSIDE
	// the window, so the ordinary reading — ended_at is the upper bound — is used
	// and this row's own commit (06:02:51) falls in it.
	//
	// The criterion deliberately stays this narrow rather than "a non-terminal row
	// has no end": `ended_at` is what the ledger writes when a run ends, including
	// a run whose writeback never landed, and widening the dismissal to every
	// non-terminal row would let a LATER run's commits be attributed to this one
	// (the reverse arm `TestRowRepoExecutionWindow_TerminalRowIsBoundedByItsEndedAt`
	// and the pinned-window arm both hold that direction). What is refused here is
	// only the stamp that CANNOT be this window's end, and it is refused BY NAME.
	if row.HasEnded && row.EndedAt > 0 && row.EndedAt >= start {
		return start, startClock, row.EndedAt, rowRepoWindowClockEnded, true
	}
	if row.HasEnded && row.EndedAt > 0 {
		return start, startClock, float64(time.Now().Unix()), rowRepoWindowClockEndedStale, true
	}
	return start, startClock, float64(time.Now().Unix()), rowRepoWindowClockNow, true
}
