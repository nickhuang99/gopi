package tools

// task_delivery_retry_branch.go — a row that records its REPO but no BRANCH is
// still deliverable when a ground exists on disk, and the delivery face must
// READ that branch back instead of answering `unreadable`.
//
// THE DEFECT, MEASURED (row 01a22d5e, host this host, 2026-12-01). Every run
// that ended abnormally was asked whether it still owed a delivery, and the
// answer was `unreadable` — not because the ledger could not be read, but
// because `deliverable.branch` was empty:
//
//	$ gopi task show 01a1b48a-6c64-7e64-a463-20b51568544c | grep '^deliverable\.'
//	deliverable.repo: /home/user/work/gopi
//	                                    ← no branch, no worktree
//	$ git -C /home/user/workspace/01a1b48a-6c64-7e64-a463-20b51568544c rev-parse --abbrev-ref HEAD
//	master
//	$ git -C /home/user/workspace/01a1b48a-6c64-7e64-a463-20b51568544c rev-list --count HEAD --not --remotes
//	0
//
// The work was THERE, on a ground whose own HEAD names the branch — and the
// delivery face refused to look at it because the ledger field was blank.
// Three rows of the same batch measured this shape (01a1b48a, 01a1b2c0,
// 01a1b288); rows whose clone never materialised (01a20a83, 01a1d741,
// 01a194e1: no directory at all) are a DIFFERENT fact and keep the unreadable
// answer, but with the probes named (Rule 15).
//
// WHY THE FIELD IS EMPTY, and why this file is the repair rather than a claim
// seam rewrite. The branch axis is stamped by `taskWorktreeStampClaimer`, which
// asks `taskGroundOwningDir` about the directory the child is ABOUT to start
// in; on a fresh claim that is the repo's MAIN checkout, whose HEAD is an
// EXEMPT branch (master/main) and therefore answers "" by design
// (taskRepoHeadBranch). The clone channel's own stamp
// (`TaskRunGroundForClone`) runs only AFTER `git clone` succeeded — so a run
// interrupted DURING the clone, killed by a signal, or (measured, this batch)
// ended by a child `gopi` crash keeps `{"repo":…}` for its whole life. That gap
// is the briefing's own sentence: the branch must be pinned at submit/claim
// time. Until every such seam pins it, the delivery face cannot be the one that
// gives up: it is the last reader standing.
//
// WHAT THIS FILE DOES NOT DO. It never GUESSES a branch: every candidate below
// is a directory that exists, whose own `git rev-parse --abbrev-ref HEAD`
// answers, and whose answer is not the detached sentinel. An unmeasured or
// ambiguous candidate is an abstention that NAMES itself, never a default.

import (
	"context"
	"fmt"
	"strings"

	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/devworkspace"
)

// deliveryRetryBranchSource is one place the resolver looked, and what it found
// there. The list of these is what an unreadable answer carries, so an operator
// sees every probe instead of a verdict with no evidence behind it.
type deliveryRetryBranchSource struct {
	// Dir is the directory probed ("" when the probe never resolved a path).
	Dir string
	// Branch is what that directory's HEAD named ("" when nothing was read).
	Branch string
	// Note says why this source did not answer, when it did not.
	Note string
}

// deliveryRetryResolvedGround is the resolver's answer: the branch and the
// directory it was read from, plus every probe that was made. `Branch` is ""
// exactly when nothing measurable named one.
type deliveryRetryResolvedGround struct {
	Branch  string
	Dir     string
	Sources []deliveryRetryBranchSource
}

// deliveryRetryBranchProbeNote is the sentence a source carries when its HEAD
// named a DETACHED head: a detached ground has a commit but no branch, and a
// delivery owes a REF (Rule 15 — the two are not the same fact).
const deliveryRetryBranchProbeNote = "its HEAD is DETACHED, so it names a commit and no branch"

// deliveryRetryBranchAbsentNote is the sentence for a directory that is not
// there: the row names no ground and the deterministic workspace never came
// into existence — the run produced nothing to deliver, which is a different
// fact from a ledger nobody could read.
const deliveryRetryBranchAbsentNote = "no such directory"

// deliveryRetryResolveGround reads the branch back from the grounds a row can
// have, in the order of how directly each one belongs to this row:
//
//	① the recorded deliverable.worktree — the directory the row itself names;
//	② the DETERMINISTIC clone workspace `<workspace_root>/<task-id>` — the path
//	   the clone channel derives from the row id (devworkspace.Dir), which is
//	   where a clone-channel row's work lives whether or not the stamp landed;
//	③ the row's own repo, read as a work tree — only when it is NOT an exempt
//	   branch (see below).
//
// THE REPO FALLBACK IS DELIBERATELY LAST AND CONDITIONAL. Reading the shared
// main checkout's HEAD would answer `master` for every row on this host, which
// is the measured "361 owners of branch master" ambiguity (devworkspace's
// GroundBranch comment): an address that resolves to no row. So the repo's own
// HEAD is accepted only when it names a NON-EXEMPT branch — i.e. when someone
// really checked this row's work out there (Rule 6a's in-place shape).
//
// It never returns an error: a resolver that refused would put the caller back
// where it started. What it cannot read, it REPORTS through Sources.
func deliveryRetryResolveGround(ctx context.Context, row deliveryRetryRow) deliveryRetryResolvedGround {
	var out deliveryRetryResolvedGround
	probe := func(dir string, noteWhenAbsent string) {
		dir = strings.TrimSpace(dir)
		src := deliveryRetryBranchSource{Dir: dir}
		if dir == "" {
			src.Note = noteWhenAbsent
			out.Sources = append(out.Sources, src)
			return
		}
		if liveDir(dir) == "" {
			src.Note = deliveryRetryBranchAbsentNote
			out.Sources = append(out.Sources, src)
			return
		}
		br := deliveryProofGitRead(ctx, dir, finishCleanupPreMergeRevParseVerb,
			taskGitAbbrevRefFlag, taskGitHeadToken)
		if br == "" || br == taskGitHeadToken {
			// "" is git failing to answer; "HEAD" is the detached sentinel that
			// --abbrev-ref prints. Neither names a branch.
			src.Note = deliveryRetryBranchProbeNote
			out.Sources = append(out.Sources, src)
			return
		}
		src.Branch = br
		out.Sources = append(out.Sources, src)
		if out.Branch == "" {
			out.Branch, out.Dir = br, dir
		}
	}

	// ① the row's own recorded ground.
	if wt := strings.TrimSpace(row.Worktree); wt != "" {
		probe(wt, "")
	}
	// ② the deterministic clone workspace — derived from the row id, never
	// guessed (devworkspace.Dir is the ONE spelling of that path).
	if root, _, err := config.WorkspaceRootConfigured(); err == nil && strings.TrimSpace(root) != "" {
		probe(devworkspace.Dir(root, row.TaskID), "the workspace root is declared but the row id is empty")
	} else if err != nil {
		out.Sources = append(out.Sources, deliveryRetryBranchSource{
			Note: "the clone workspace could not be resolved: " + err.Error(),
		})
	}
	// ③ the row's repo, only on a non-exempt branch (see the doc above).
	if repo := strings.TrimSpace(row.Repo); repo != "" {
		if liveDir(repo) == "" {
			out.Sources = append(out.Sources, deliveryRetryBranchSource{
				Dir: repo, Note: deliveryRetryBranchAbsentNote,
			})
		} else if br := taskRepoHeadBranch(repo); br != "" {
			out.Sources = append(out.Sources, deliveryRetryBranchSource{Dir: repo, Branch: br})
			if out.Branch == "" {
				out.Branch, out.Dir = br, repo
			}
		} else {
			out.Sources = append(out.Sources, deliveryRetryBranchSource{
				Dir:  repo,
				Note: "its HEAD is the integration branch (or unreadable), which is an address shared by every row and therefore names none",
			})
		}
	}
	return out
}

// deliveryRetryGroundProbes renders the resolver's evidence as ONE sentence a
// refusal can carry: every directory probed and what it answered. It is the
// Rule-15 half — an unreadable answer that named no probe would tell an
// operator that something was wrong and give them nothing to look at.
func deliveryRetryGroundProbes(src []deliveryRetryBranchSource) string {
	if len(src) == 0 {
		return "no ground was probed"
	}
	parts := make([]string, 0, len(src))
	for _, s := range src {
		if s.Branch != "" {
			parts = append(parts, fmt.Sprintf("%s names branch %s", s.Dir, s.Branch))
			continue
		}
		dir := s.Dir
		if dir == "" {
			dir = "no directory"
		}
		note := s.Note
		if note == "" {
			note = "it named no branch"
		}
		parts = append(parts, fmt.Sprintf("%s: %s", dir, note))
	}
	return strings.Join(parts, "; ")
}
