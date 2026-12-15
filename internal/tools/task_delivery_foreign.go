package tools

// task_delivery_foreign.go — THE THIRD QUESTION every "this run produced nothing"
// verdict must answer before it is written: did the run produce its commit
// SOMEWHERE ELSE?
//
// THE DEFECT THIS CLOSES (measured 2026-11-24, row 01a20aa1-eee3-716d-9a43-6423da3496a3).
// That run did its job — it produced the recorded replay animation the row asked
// for — but it committed it into the gh-pages-style EXPORT repository
// /home/user/work/github/gopi (its own reasoning: the dev_repo has no `examples/`
// directory at all, so a GIF delivered there would be invisible). The row's trail
// then carried TWO sentences, both produced by criteria that measure ONE
// repository each — the ground:
//
//	result:  clone channel: nothing to deliver — /home/user/workspace/01a20aa1-eee3-…
//	         carries no commit to deliver: `rev-list --count HEAD --not origin/master`
//	         answered 0 …
//	verdict: NOT judged: the tip f5175c78a742 existed BEFORE this run began, so the
//	         run produced NO commit of its own — there is no delivery to prove
//
// Both sentences are TRUE of the ground and FALSE of the run, and the measured
// fact that refutes them is one line:
//
//	$ git -C /home/user/work/github/gopi log --fixed-strings \
//	      --grep 'task: 01a20aa1-eee3-716d-9a43-6423da3496a3' --format='%H %ct %s'
//	061b18aafb641ac195ac6c214533b37afc1ed093 1795477336 docs(examples): session-collaboration 的动画换成真实录制回放
//
// (07:42:16 local, INSIDE the row's 06:58–07:49 execution window, pushed to that
// repository's origin — a delivery that happened and that no criterion looked
// for.) A reader of the ledger was told a false negative that looks exactly like
// a true zero, which is the expensive half: the two are indistinguishable, so the
// `nothing to deliver` string stops being evidence at all (Rule 15).
//
// WHAT THIS ARM IS, and the ONE thing it measures: the commit TRAILER
// (`task: <task-id>`, gitcommit.TaskTrailerLineFmt — Rule 14: one spelling of the
// trailer, referenced and never re-typed) in the repositories this HOST
// DECLARES. It does not guess a path and it does not scan the filesystem: the
// candidate set comes from the configuration (the row's own `deliverable.repo`,
// the settings `repos` table's keys, and each entry's declared `delivery`), and
// every repository it actually read is named in the sentence, so a reader can
// tell "searched and found nothing" from "never looked".
//
// THREE STATES, and the third one is not a failure (Rule 15):
//
//	none           every candidate was readable and none carries a commit with
//	               this row's trailer made during the run — the zero-production
//	               verdicts may stand, UNCHANGED (row 01a18244's counter-proof
//	               shape must keep reading `completed`).
//	found          ONE repository carries such a commit: the sentence names the
//	               repository, the commit and when it was made, and neither
//	               criterion may say "no commit of its own" any more.
//	undetermined   no candidate could be read (no repository is declared, git
//	               refused, the row's clock is unreadable): said OUT LOUD, with
//	               the reason and the candidate list — never silently folded into
//	               either of the other two.
//
// RULE 35: no new dependency. This reads repositories the configuration already
// names, with the same git reader the neighbouring arms use, and it writes
// nothing: no fetch, no push, no index, no commit.

import (
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"

	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/gitcommit"
)

// The three states of the probe. Named constants, because a caller that compares
// them by literal is how two spellings of one verdict appear (Rules 1/13).
const (
	foreignDeliveryNone         = "none"
	foreignDeliveryFound        = "found"
	foreignDeliveryUndetermined = "undetermined"
)

// foreignDeliveryStateLabel is the greppable token each state renders, so an
// operator scanning `task show` output finds the fact without parsing a
// sentence (the same discipline NoDeliverableMarker follows).
const (
	foreignDeliveryFoundToken        = "[delivered-elsewhere]"
	foreignDeliveryUndeterminedToken = "[foreign-delivery-undetermined]"
)

// The arm's sentences, ONE format string each (Rule 14): the trail record, the
// row's result summary and the proof note all render from these, so the three
// surfaces cannot tell an operator three different stories.
const (
	// foreignDeliveryFoundFmt: token, task id, commit, repository, when.
	foreignDeliveryFoundFmt = "%s this run produced its commit OUTSIDE the ground that was measured: %s in %s " +
		"carries the trailer `" + gitcommit.TaskTrailerKey + ": %s` and was made %s — so \"no commit of its own\" " +
		"is true of the measured directory and FALSE of the run"

	// foreignDeliveryUndeterminedFmt: token, task id, reason, candidates.
	foreignDeliveryUndeterminedFmt = "%s whether run %s produced a commit in another repository could not be " +
		"determined: %s (repositories this host declares: %s) — an unmeasured question is not an answer of " +
		"\"it produced nothing\""

	// foreignDeliverySearchedNone is the candidate list when the declaration
	// names no readable repository at all.
	foreignDeliverySearchedNone = "none declared"
)

// foreignDeliveryProbe is ONE reading of "did this run commit somewhere else?".
// Every field is a measurement (Rule 15) rather than a bare verdict: what was
// searched, what could not be read and why.
type foreignDeliveryProbe struct {
	// State is one of the three constants above.
	State string
	// Repo / Commit / CommitAt name the foreign delivery when State is found.
	Repo     string
	Commit   string
	CommitAt string
	// Searched lists the repositories that were actually read (a directory that
	// could not be read is in Skipped WITH its reason instead, so the two are
	// never conflated).
	Searched []string
	// Skipped records each candidate that could not be read, with the reason.
	Skipped []string
	// Why is the state's own basis sentence: the reason the question could not
	// be answered, or what the found commit's stamp was compared against.
	Why string
}

// Found reports whether a foreign delivery was measured.
func (p foreignDeliveryProbe) Found() bool { return p.State == foreignDeliveryFound }

// Undetermined reports whether the question could not be answered at all.
func (p foreignDeliveryProbe) Undetermined() bool { return p.State == foreignDeliveryUndetermined }

// Sentence renders the state's ONE user-facing sentence ("" for `none`: a run
// that really produced nothing keeps the wording it has today, verbatim).
func (p foreignDeliveryProbe) Sentence(taskID string) string {
	switch p.State {
	case foreignDeliveryFound:
		return fmt.Sprintf(foreignDeliveryFoundFmt,
			foreignDeliveryFoundToken, branchDeleteShortHash(p.Commit), p.Repo, taskID, p.CommitAt)
	case foreignDeliveryUndetermined:
		return fmt.Sprintf(foreignDeliveryUndeterminedFmt,
			foreignDeliveryUndeterminedToken, taskID, p.Why, strings.Join(p.candidates(), ", "))
	}
	return ""
}

// candidates is the list as the sentence spells it: what was searched, plus what
// was refused, plus "none declared" when neither exists.
func (p foreignDeliveryProbe) candidates() []string {
	out := append([]string{}, p.Searched...)
	out = append(out, p.Skipped...)
	if len(out) == 0 {
		return []string{foreignDeliverySearchedNone}
	}
	return out
}

// TaskForeignDeliveryProbe answers, for one row, whether a commit carrying its
// trailer exists in a repository OTHER than the ones given in exclude (the
// ground and the row's own declared repository — a commit there is the ordinary
// delivery the neighbouring arms already measure).
//
// It is exported so the evidence can be re-taken from a session, and it is the
// ONE implementation both close-out criteria call (Rules 13/14).
func TaskForeignDeliveryProbe(taskID string, exclude ...string) foreignDeliveryProbe {
	out := foreignDeliveryProbe{State: foreignDeliveryUndetermined}
	taskID = taskIDNormalize(taskID)
	if taskID == "" {
		out.Why = "no task id was named, so no trailer could be looked for"
		return out
	}
	start, clockSource, clockOK := deliveryProofRowStart(taskID)
	candidates, declared, declarationGaps := foreignDeliveryCandidates(taskID)
	out.Skipped = append(out.Skipped, declarationGaps...)
	skip := map[string]bool{}
	for _, p := range exclude {
		if key := taskWorktreePathKey(p); key != "" {
			skip[key] = true
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), reclaimGitTimeout)
	defer cancel()
	// AN UNREADABLE CLOCK DOES NOT CANCEL THE SEARCH — it only removes the
	// lower bound. A row whose execution stamp nobody wrote can still be asked
	// "is your trailer in another repository?", and the answer is honest as long
	// as the sentence says the stamp could NOT be window-checked (Rule 15: the
	// missing half is named, not silently dropped).
	var limit int64
	if clockOK {
		limit = int64(start) - deliveryProofClockSkewSeconds
	}
	for _, repo := range candidates {
		key := taskWorktreePathKey(repo)
		if key == "" || skip[key] {
			continue
		}
		skip[key] = true
		commit, stamp, why := foreignDeliveryFindTrailer(ctx, repo, taskID, limit)
		if why != "" {
			out.Skipped = append(out.Skipped, fmt.Sprintf("%s (%s)", repo, why))
			continue
		}
		out.Searched = append(out.Searched, repo)
		if commit == "" {
			continue
		}
		out.State = foreignDeliveryFound
		out.Repo, out.Commit = repo, commit
		if clockOK {
			out.CommitAt = fmt.Sprintf("%s — at or after the run's %s %s",
				deliveryProofClockStamp(stamp), clockSource, deliveryProofClockStamp(int64(start)))
		} else {
			out.CommitAt = fmt.Sprintf("%s — and the row carries NO readable execution clock, so this stamp "+
				"could not be window-checked against when the run ran", deliveryProofClockStamp(stamp))
		}
		return out
	}
	if len(out.Searched) == 0 {
		if len(out.Skipped) == 0 {
			// THE DECLARATION NAMES NOTHING BEYOND WHAT WAS ALREADY MEASURED.
			// That is an ANSWER, not a gap: every repository this host declares
			// for this row is the ground or the row's own repo, and those are
			// exactly the directories the neighbouring arms read — so "the run
			// produced no commit of its own" is a fact with nowhere left to hide.
			// The true-zero shape (row 01a18244's counter-proof) therefore keeps
			// its wording verbatim, which is the behaviour this repair must NOT
			// disturb.
			out.State = foreignDeliveryNone
			out.Why = "every repository this host declares for this row is one of the directories already " +
				"measured, so there is nowhere else a commit of this run's could be"
			return out
		}
		// Nothing was readable: the question was never asked (Rule 15). The
		// declaration list is the part an operator can act on, so it is named.
		out.Why = "no declared repository could be read" + foreignDeliveryDeclaredBasis(declared)
		return out
	}
	out.State = foreignDeliveryNone
	return out
}

// foreignDeliveryDeclaredBasis renders the declaration's own provenance, so an
// undetermined sentence says WHERE the candidate list came from.
func foreignDeliveryDeclaredBasis(declared []string) string {
	if len(declared) == 0 {
		return ": no repository is declared on this host (the row records no `deliverable.repo` and the settings " +
			"`repos` table is empty), so there is nowhere to look"
	}
	return ""
}

// foreignDeliveryCandidates reads the repositories this host DECLARES — the row's
// own `deliverable.repo`, the settings `repos` table's keys, and each entry's
// declared delivery target. Rule 12/Rule 14: the table is the ONE declaration of
// "the repositories on this host", so a host that wants a repository searched
// names it there — the arm never invents a path.
//
// An unreadable settings document is a SKIPPED note, never an empty table
// silently read as "declares nothing" (Rule 15); the row's own repo still enters,
// so the answer degrades instead of collapsing.
func foreignDeliveryCandidates(taskID string) (repos, declared, skipped []string) {
	seen := map[string]bool{}
	add := func(path string) {
		path = strings.TrimSpace(path)
		if path == "" {
			return
		}
		key := taskWorktreePathKey(path)
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		repos = append(repos, path)
	}
	// ① the row's OWN declaration — the repository the ledger says the work was
	// for (it is excluded from the ANSWER by the caller, but it is part of the
	// declaration list an undetermined sentence names).
	if repo := taskRowDeliverableRepo(taskID); repo != "" {
		add(repo)
		declared = append(declared, repo)
	}
	// ② the settings `repos` table: its KEYS are repo paths (Rule 12's contract)
	// and each entry may declare its own delivery target — both are repositories
	// this host named.
	table, err := config.DeliveryReposTable()
	if err != nil {
		// AN UNREADABLE SETTINGS DOCUMENT IS NOT AN EMPTY TABLE (Rule 15). The
		// arm degrades to the row's own declaration — the answer may then be
		// `undetermined`, which is the honest one — and the reason is carried so
		// the sentence can name it.
		skipped = append(skipped, fmt.Sprintf("the settings %s table could not be read (%v)",
			config.ReposSettingsKey, err))
	}
	if err == nil {
		paths := make([]string, 0, len(table))
		for path := range table {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		for _, path := range paths {
			add(path)
			declared = append(declared, path)
			if target := strings.TrimSpace(table[path].Delivery); target != "" {
				add(target)
				declared = append(declared, target)
			}
		}
	}
	return repos, declared, skipped
}

// The arm's git vocabulary, spelled once (Rule 1: no bare literal at a call
// site). `--fixed-strings` is LOAD-BEARING: a task id contains dashes, and an
// unanchored REGEX grep is not the trailer criterion this arm claims to measure.
const (
	foreignDeliveryGitLogVerb        = "log"
	foreignDeliveryGitFixedStrings   = "--fixed-strings"
	foreignDeliveryGitGrepPrefix     = "--grep="
	foreignDeliveryGitFormatPrefix   = "--format="
	foreignDeliveryGitLimitFlag      = "-n"
	foreignDeliveryGitLogArgsFmt     = "%H\t%ct"
	foreignDeliveryTrailerFieldCount = 2
	foreignDeliveryScanLimit         = 5
)

// foreignDeliveryFindTrailer looks in ONE repository for a commit whose body
// carries `task: <taskID>` and whose committer stamp is not older than the run.
//
// Three answers, and none of them is silent:
//
//	(commit, stamp, "")     found (commit != "") or genuinely absent (commit == "")
//	("", 0, why)            the repository could not be read — reported, never
//	                        counted as "no commit here"
//
// The committer stamp is compared because a trailer can also live on a commit
// from ANOTHER day (an adopted or cherry-picked body): a commit that predates
// the run by more than the skew is not this run's work, and counting it would
// turn this repair into a false POSITIVE factory.
func foreignDeliveryFindTrailer(ctx context.Context, repo, taskID string, limit int64) (commit string, stamp int64, why string) {
	trailer := fmt.Sprintf(gitcommit.TaskTrailerLineFmt, taskID)
	args := []string{foreignDeliveryGitLogVerb, "--all", foreignDeliveryGitFixedStrings,
		foreignDeliveryGitGrepPrefix + trailer,
		foreignDeliveryGitFormatPrefix + foreignDeliveryGitLogArgsFmt,
		foreignDeliveryGitLimitFlag, strconv.Itoa(foreignDeliveryScanLimit)}
	cmd := exec.CommandContext(ctx, gitBinaryName, args...)
	cmd.Dir = repo
	raw, err := cmd.Output()
	if err != nil {
		return "", 0, fmt.Sprintf("git could not read it: %v", err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != foreignDeliveryTrailerFieldCount || !deliveryProofIsHexSHA(fields[0]) {
			continue
		}
		var when int64
		if _, scanErr := fmt.Sscan(fields[1], &when); scanErr != nil || when <= 0 {
			continue
		}
		if when < limit {
			// A trailer on a commit older than this run: not this run's work.
			continue
		}
		return fields[0], when, ""
	}
	return "", 0, ""
}

// foreignDeliveryScanLimit bounds the read: a trailer search answers "does one
// exist", so a handful of matches is more than enough and the fold is bounded by
// a number rather than by the repository's size (the constant lives with the git
// vocabulary above, where the flag that consumes it is spelled).

// foreignDeliveryZeroClaim rewrites ONE "this run produced nothing" sentence
// into the sentence the probe supports, and it is the SINGLE seam both
// criteria go through (Rules 13/14: one implementation, so the delivery proof's
// note and the close-out's result can never answer differently).
//
// The three states map onto three sentences, and only the second one changes
// what a reader may conclude:
//
//	none           the zero sentence, VERBATIM — a run that really produced
//	               nothing keeps today's wording (row 01a18244's counter-proof
//	               shape, and every row that ever closed on it).
//	found          the zero sentence NO LONGER STANDS: the run's commit is named,
//	               with its repository and the moment it was made, so the ledger
//	               says where the work went instead of saying there was none.
//	undetermined   the zero sentence is NOT written either, because it was never
//	               measured: the reason and the candidate list are named instead
//	               (Rule 15 — an unmeasured question must not wear a verdict).
func foreignDeliveryZeroClaim(taskID, repo, ground, zeroSentence string) string {
	probe := TaskForeignDeliveryProbe(taskID, ground, repo)
	if sentence := probe.Sentence(taskID); sentence != "" {
		taskNotifyLog("foreign delivery: %s — %s", taskID, sentence)
		return zeroSentence + " | " + sentence
	}
	return zeroSentence
}

// TaskForeignDeliveryZeroClaim is the EXPORTED seam for a caller outside the
// tools package that is about to write a zero-production sentence (the clone
// channel's own `nothing to deliver` reason, which reaches the row's result
// column at delivery time — row 01a20aa1-eee3's measured text came from exactly
// there, not from the close-out summary).
//
// It resolves the row's own repository and ground from the LEDGER (so a caller
// cannot hand it the wrong pair) and delegates to foreignDeliveryZeroClaim — one
// implementation, so no surface can answer differently from another (Rule 14).
func TaskForeignDeliveryZeroClaim(taskID, zeroSentence string) string {
	repo, _, ground := taskRowDeliverable(taskID)
	return foreignDeliveryZeroClaim(taskID, repo, ground, zeroSentence)
}
