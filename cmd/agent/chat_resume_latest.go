package main

// chat_resume_latest.go — the BARE `gopi chat --resume`: with no target on the
// command line, this run resumes the MOST RECENT chat session and SAYS which one
// it picked, before it enters it.
//
// WHY IT EXISTS (operator's own words: an operator on a phone cannot look an id
// up). Before this file, `gopi chat --resume` with no operand was a usage error
// ("--resume needs a target"), so resuming a crashed conversation required
// `gopi session log --sessions`, reading an id off the listing and typing it
// back — three steps and a copy-paste on a surface that has no clipboard worth
// the name. The id is not information the operator has; it is information the
// sessions tree already holds.
//
// WHAT "MOST RECENT" MEANS, and each clause is a decision rather than a default:
//
//   - CONTENT TIME, not directory time: the ordering key is the session
//     RECORD's own mtime (`<dir>/session.jsonl`), which moves when the
//     conversation grows. A directory's mtime moves for reasons that have
//     nothing to do with the conversation (a side file appearing, an inbox
//     directory being created, an attachment landing) and can be OLDER than its
//     own content after a re-home or a restore, so it is never the key.
//   - CHAT SESSIONS only: a record whose own file is `sessionlayout.RecordName`
//     — the layout `gopi chat` writes (`<sessions>/<id>/session.jsonl`). A task
//     row's run record is a different shape (`<sessions>/<task-id>/<uuid>.jsonl`)
//     and continuing a WORKER's conversation is not what a console resume means;
//     the epic's own words are "the most recent chat session".
//   - NOT HELD BY A LIVE PROCESS: a session whose run directory carries a kernel
//     flock is being executed right now, and a second writer on one record is the
//     measured defect `run_lock_resume_seam.go` closed (twelve processes appending
//     to one session.jsonl). The probe is `runlock.LiveHolderOf`, which READS
//     /proc/locks and never takes the lock (a probe that took it would refuse a
//     real runner for the duration of the probe). When the NEWEST session is the
//     held one, the bare switch REFUSES with a non-zero exit and names the id,
//     its directory and "already running" — it never silently falls back to an
//     older session (the operator asked to continue the most recent one, and an
//     older conversation is a different conversation). An OLDER held candidate
//     reached after an uncheckpointed newest is still skipped as before.
//   - RESUMABLE AT ALL: a session with no resolvable checkpoint cannot be
//     continued, so it is not a candidate. The resolution is the reader's own
//     (`gopilog.ResolveRawLogForSession`) — recorded path, sibling, then the
//     timestamp pairing — never a second opinion about what a checkpoint is.
//
// WHAT IT NEVER DOES: fall back to a fresh session. Every refusal in this file
// names its own cause and the path it looked at, and the run exits non-zero
// (Rule 15). A bare `--resume` that quietly started an empty chat would be a
// resume that lost the conversation while reporting success — the exact shape
// this verb has spent several rows eliminating.
//
// IT ADDS NO CHANNEL (Rule 35): no config key, no lock file, no cache, no state.
// The sessions tree is the state, `sessionlayout` is its classifier and
// `internal/runlock` is its liveness reading — this file only asks them in one
// order.

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/gopilog"
	"github.com/nickhuang99/gopi/internal/runlock"
	"github.com/nickhuang99/gopi/internal/sessionlayout"
)

// The sentences a bare `--resume` prints. They are constants for the reason
// Rule 1b gives: the announcement is asserted by a test and quoted in the usage
// page, and a reworded literal at one of those three places would leave a check
// that can never match again.
const (
	// chatResumeLatestNoticeFormat announces WHICH session the bare switch
	// chose — the id, the directory it lives in and the turned-time — before
	// the run enters it. The directory is named because an id alone cannot be
	// stat'd, and the time is named because "the latest" is a claim the
	// operator must be able to check against their own memory of the session.
	chatResumeLatestNoticeFormat = "[gopi] chat: %s with no target — resuming the most recent chat session: id %s, directory %s, last turn %s\n"

	// chatResumeLatestRootFormat is the refusal for a sessions root that cannot
	// be resolved OR cannot be read: "which sessions exist" was NOT measured,
	// which is a different fact from "there are none" (Rule 15).
	//
	// The cause is `%w`, not `%v` (Rule 16): both callers below are wrapping a
	// REAL error from the layer beneath — an unreadable root is an
	// `*fs.PathError` whose `errors.Is(err, fs.ErrNotExist)` a caller may need
	// to distinguish, and a `%v` rendering throws that chain away while
	// printing the identical text. The sentence is unchanged, so the operator
	// reads exactly what they read before; only the wrapping is now visible to
	// `errors.Is`/`errors.As`.
	chatResumeLatestRootFormat = "gopi chat %s: cannot read the sessions root %s: %w"

	// chatResumeLatestNoneFormat is the refusal for a root that was read and
	// holds no chat session at all — the first run on a fresh profile.
	chatResumeLatestNoneFormat = "gopi chat %s: no chat session to resume — %s holds no chat session record (%s under a session directory; %d entries scanned, %d chat session(s)). Start one with %s."

	// chatResumeLatestAllFormat is the refusal for a root that DOES hold chat
	// sessions and none of them can be continued. It carries the per-candidate
	// reasons, because "all of them are held" and "none of them has a
	// checkpoint" are two different problems with two different next steps.
	chatResumeLatestAllFormat = "gopi chat %s: none of the %d chat session(s) under %s can be resumed — %s. Name one explicitly to override the choice, or see 'gopi session log --sessions'."

	// The two per-candidate reasons chatResumeLatestAllFormat joins.
	chatResumeLatestHeldClause           = "%d held by a live process (run lock)"
	chatResumeLatestUncheckpointedClause = "%d with no resolvable checkpoint"

	// chatResumeLatestHeldNewestFormat is the refusal for the case this file
	// exists to end: the NEWEST chat session by record mtime is held by a live
	// process. It names the session id, its directory, the pid the kernel's
	// lock row names, and says "already running" — never silently picking an
	// older session, which is a different conversation the operator did not ask
	// to continue.
	chatResumeLatestHeldNewestFormat = "gopi chat %s: the most recent chat session %s is already running (run lock held by pid %d, directory %s) — refusing to resume an older session instead; stop that process, or name another session explicitly (see 'gopi session log --sessions')."

	// chatResumeLatestEntryUnit names what the scan counted, so the "nothing was
	// found" sentence cannot be read as "nothing was looked at".
	chatResumeLatestRecordName = sessionlayout.RecordName
)

// chatResumePick is the session a bare `--resume` chose, with the three facts the
// announcement prints. It is a struct rather than three return values so the
// caller cannot print the id of one session beside the directory of another.
type chatResumePick struct {
	// ID is the session's own id (the record's session_start id, else the
	// layout's name for it) — the value the explicit spelling would take.
	ID string
	// Dir is the session's directory — what an operator stats, and what the
	// run-scope lock is taken on.
	Dir string
	// Record is the session record FILE the ordering key was read from.
	Record string
	// LastTurn is that record's mtime: the last time the conversation grew.
	LastTurn time.Time
}

// chatResumeLatestSession resolves the session a bare `--resume` continues.
//
// The scan is `sessionlayout.Records` — the repository's ONE layout-keyed
// classifier (Rule 14) — so this file cannot disagree with `gopi session log`
// about which files are session records, and a session directory's side files
// are never counted as second sessions.
func chatResumeLatestSession() (chatResumePick, error) {
	root, err := config.SessionsRoot()
	if err != nil {
		return chatResumePick{}, fmt.Errorf(chatResumeLatestRootFormat, chatFlagResume, "(unresolvable)", err)
	}
	records, err := sessionlayout.Records(root)
	if err != nil {
		return chatResumePick{}, fmt.Errorf(chatResumeLatestRootFormat, chatFlagResume, root, err)
	}
	// The candidates are the CHAT sessions, newest content first. The sort is
	// on the record's mtime with the id as the tie-break, so two sessions
	// written in the same second resolve deterministically instead of by
	// directory order.
	type candidate struct {
		rec   sessionlayout.Record
		mtime time.Time
	}
	var cands []candidate
	entries := 0
	for _, rec := range records {
		entries++
		if filepath.Base(rec.Path) != chatResumeLatestRecordName {
			continue // a task-run record: a worker's conversation, not a chat
		}
		fi, serr := os.Stat(rec.Path)
		if serr != nil || fi.IsDir() {
			// A record that vanished or is not a file between the layout scan
			// and this stat cannot be ordered by its content time. It is not a
			// candidate; the refusal below reports how many candidates there
			// were, so a tree of unreadable records reads as "none resumable"
			// rather than as "no sessions".
			continue
		}
		cands = append(cands, candidate{rec: rec, mtime: fi.ModTime()})
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if !cands[i].mtime.Equal(cands[j].mtime) {
			return cands[i].mtime.After(cands[j].mtime)
		}
		return cands[i].rec.Path < cands[j].rec.Path
	})
	if len(cands) == 0 {
		return chatResumePick{}, fmt.Errorf(chatResumeLatestNoneFormat,
			chatFlagResume, root, chatResumeLatestRecordName, entries, len(cands), "gopi chat")
	}
	held, uncheckpointed := 0, 0
	for i, c := range cands {
		// LIVE HOLDER FIRST: the cheapest exclusion and the one whose reason is
		// least ambiguous. `Held()` is a MEASUREMENT from /proc/locks; an
		// UNMEASURABLE lock is deliberately NOT treated as held — the resume
		// takes the same flock a moment later (resumeTakeRunLock) and refuses
		// with the holder's pid and start ticks if it really is taken. Skipping
		// on an unmeasured lock would refuse a session over a probe failure.
		if h := runlock.LiveHolderOf(runlock.PathIn(c.rec.Dir)); h.Held() {
			// THE NEWEST SESSION IS HELD: REFUSE, do not fall back. The bare
			// switch promised "the most recent chat session"; an older
			// conversation is a DIFFERENT conversation, and resuming it
			// silently would be the wrong one picked without the operator
			// knowing. The refusal names the id, the directory and the
			// kernel's lock-row pid so the operator can find the holder.
			if i == 0 {
				return chatResumePick{}, fmt.Errorf(chatResumeLatestHeldNewestFormat,
					chatFlagResume, gopilog.FileToID(c.rec.Path), h.Pid, c.rec.Dir)
			}
			held++
			continue
		}
		if _, cerr := gopilog.ResolveRawLogForSession(c.rec.Path); cerr != nil {
			uncheckpointed++
			continue
		}
		return chatResumePick{
			ID:       gopilog.FileToID(c.rec.Path),
			Dir:      c.rec.Dir,
			Record:   c.rec.Path,
			LastTurn: c.mtime,
		}, nil
	}
	reasons := make([]string, 0, 2)
	if held > 0 {
		reasons = append(reasons, fmt.Sprintf(chatResumeLatestHeldClause, held))
	}
	if uncheckpointed > 0 {
		reasons = append(reasons, fmt.Sprintf(chatResumeLatestUncheckpointedClause, uncheckpointed))
	}
	if len(reasons) == 0 {
		// Every candidate was dropped by the stat above (vanished records): the
		// absence is real, and it must not render as an empty reason list.
		reasons = append(reasons, "every candidate record vanished before it could be read")
	}
	return chatResumePick{}, fmt.Errorf(chatResumeLatestAllFormat,
		chatFlagResume, len(cands), root, strings.Join(reasons, "; "))
}

// chatResumeStatedTargetLabel renders one `--resume` statement for a message
// about the command line. An empty target is NOT rendered as `""` — that reads
// as a typo the caller made, while it is the bare spelling's own meaning, so it
// is spelled out (Rule 15: the sentence has to name the cause it measured).
func chatResumeStatedTargetLabel(target string) string {
	if target == "" {
		return chatFlagResume + " " + chatResumeLatestBareLabel
	}
	return target
}

// chatResumeLatestBareLabel is how the bare spelling is named inside a sentence.
const chatResumeLatestBareLabel = "(the most recent chat session)"

// chatResumeLatestAnnounce prints the pick, before the run enters it, and
// returns nothing: the announcement is the operator's receipt (Rule 15 — a run
// that resumes "the latest" without saying WHICH has no way to be contradicted).
func chatResumeLatestAnnounce(p chatResumePick) {
	fmt.Fprintf(os.Stderr, chatResumeLatestNoticeFormat,
		chatFlagResume, p.ID, p.Dir, p.LastTurn.UTC().Format(time.RFC3339))
}
