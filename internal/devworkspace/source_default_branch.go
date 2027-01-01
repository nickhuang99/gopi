package devworkspace

// source_default_branch.go — WHICH BRANCH IS THE CLONE'S INTEGRATION BASE.
//
// THE DEFECT THIS CLOSES (measured 2026-12-30, row 01a2c4a0): the clone
// channel's spawn and delivery Config both hardcoded BaseBranch to
// DefaultBranch ("master"), so a source repository whose default branch is
// `main` (e.g. /home/user/work/vc) failed its very first delivery with
//
//	clone channel: delivery did not land — the integration base master cannot
//	be resolved in <ground> (neither refs/remotes/origin/master nor "master")
//
// and the committed work stayed in the ground. The base branch is a fact about
// the SOURCE repository — the branch IT calls its default — not a constant the
// channel may assume. SourceDefaultBranch reads it from the source, in three
// ordered readings, and falls back to DefaultBranch only when none answers:
//
//	① `git symbolic-ref --quiet --short HEAD` in the source — the branch a
//	   non-bare checkout stands on, and the branch `git clone` will check out;
//	   a bare repository answers with the branch its HEAD names too.
//	② `git ls-remote --symref <repo> HEAD` — the symbolic target the source
//	   advertises when the local reading cannot answer (a detached HEAD, a
//	   repository only reachable over a transport).
//	③ DefaultBranch — the historical constant, used when neither reading
//	   resolved a branch name.
//
// One resolver (Rules 13/14): the spawn leg and the delivery leg both call it,
// so the ground's checkout, its rebase point and the delivery's push
// destination cannot disagree about one repository.

import (
	"context"
	"strings"
)

const (
	// lsRemoteSymrefFlag asks `git ls-remote` for the symbolic target HEAD
	// points at (its first output lines are `ref: refs/heads/<name>\tHEAD`).
	lsRemoteSymrefFlag = "--symref"
	// lsRemoteSymrefPrefix is the line prefix git prints for a symbolic ref.
	lsRemoteSymrefPrefix = "ref: "
	// sourceDefaultBranchFieldSep separates the ref name from the operand in
	// `git ls-remote --symref` output (the line git prints).
	sourceDefaultBranchFieldSep = "\t"
)

// SourceDefaultBranch answers the branch the repository at repo names as its
// default (see the file comment for the three ordered readings and the
// fallback). It is read-only: it never checks out, creates or moves a ref.
func SourceDefaultBranch(ctx context.Context, repo string) string {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return DefaultBranch
	}
	probeDir, repoDir := probeLocation(repo)
	if name, ok := probeGitString(ctx, probeDir, repoDir,
		gitSymbolicRefVerb, revParseQuietFlag, headShortFlag, headRefName); ok {
		if b := strings.TrimSpace(name); b != "" {
			return b
		}
	}
	if b, ok := sourceDefaultBranchLSRemote(ctx, repo); ok {
		return b
	}
	return DefaultBranch
}

// sourceDefaultBranchLSRemote reads the symbolic HEAD target the source
// advertises (`git ls-remote --symref <repo> HEAD`). ok=false means the
// advertised answer carried no HEAD symref line — git could not look, the
// source is unreachable, or its HEAD is detached — never a guess.
func sourceDefaultBranchLSRemote(ctx context.Context, repo string) (string, bool) {
	out, err := runCommand(ctx, "", gitBinary, gitListRemoteVerb, lsRemoteSymrefFlag, repo, headRefName)
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, lsRemoteSymrefPrefix) {
			continue
		}
		fields := strings.Split(strings.TrimPrefix(line, lsRemoteSymrefPrefix), sourceDefaultBranchFieldSep)
		if len(fields) < 2 {
			continue
		}
		ref := strings.TrimSpace(fields[0])
		operand := strings.TrimSpace(fields[1])
		if operand != headRefName || !strings.HasPrefix(ref, refsHeadsPrefix) {
			continue
		}
		return strings.TrimPrefix(ref, refsHeadsPrefix), true
	}
	return "", false
}
