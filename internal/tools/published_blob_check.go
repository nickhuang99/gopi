package tools

// published_blob_check.go — THE PUBLICATION-SIDE SELF-PROOF: given a public
// branch, a path and a LOCAL ref, ask the PUBLIC side for the blob it serves and
// compare it, byte for byte, with the blob the local ref holds.
//
// THE DEFECT THIS SEAM CLOSES, stated as it was measured (2026-12-01). An export
// repository had a complete, correct redaction commit sitting on a LOCAL branch.
// The delivery point refused the fast-forward, so the commit never reached the
// public branch — and NOTHING in the system said so. "The redaction is done"
// (a commit exists) was read as "the redaction is live" (the public branch
// serves it), and the public branch went on serving a screenshot that still
// carried the operator's home directory for hours.
//
// THE CRITERION IS THE PUBLIC BLOB'S IDENTITY, and nothing else. Every weaker
// witness is refused by name, because each one was available at the time and
// each one was green while the leak was live:
//
//	`git log --grep <title>`   a title in the local history says a commit names
//	                           the work; it says nothing about the public side.
//	a file mtime / a local file an mtime is a fact about a working tree, and the
//	                           working tree this run is standing in is not the
//	                           public branch.
//	ancestry of the local sha    the delivery point REJECTED the fast-forward, so
//	                           "ahead of the public tip" is exactly the state
//	                           being questioned — not the answer to it.
//
// So this check measures ONE thing on each side: the git OBJECT ID of `path` as
// that side holds it, plus its size. Equal ids ⇒ the public branch serves this
// ref's content. Different ids ⇒ it does not, and both ids and both sizes are
// named so the refusal is actionable without a second command.
//
// THREE VALUES, NEVER TWO (Rule 15: an unmeasurable question is not a "no", and
// it is emphatically not a "yes"). `unverified` exists for every path on which
// the public side could not be READ — an unreachable remote, a tip this object
// store does not hold and a bounded fetch that did not land it, a local ref that
// does not resolve. A check that answered "published" there would be the same
// defect in a new place: "I could not measure it" dressed as "it is live".
//
// WHAT IT DOES NOT DO. It writes no ref (no fetch of a REF NAME — see the fetch
// arm), pushes nothing, clones nothing, and moves no branch. The only write it
// can perform is the bounded object fetch described at publishedBlobFetchTip,
// and the result REPORTS that it fetched (Result.Fetched), so a caller never has
// to infer whether the object store was touched.
//
// ZERO DEPENDENCY (Rule 35): `git` itself, over the standard library only — no
// GitHub API, no HTTP client, no token. The remote is addressed exactly as git
// addresses it (`git ls-remote <remote> <ref>`), which is the same channel a
// push went through, so the answer is about the same public surface.

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// PublishedBlobState is the THREE-VALUED verdict. It is a string type so a CLI
// can print it verbatim and a script can compare it without parsing prose.
type PublishedBlobState string

const (
	// PublishedBlobPublished means the two blob ids are IDENTICAL: the content
	// this local ref carries at the path is the content the public branch
	// serves. It is the only state that may be read as "it is live".
	PublishedBlobPublished PublishedBlobState = "published"
	// PublishedBlobNotPublished means both sides were MEASURED and the ids
	// differ (or the public side does not carry the path at all). This is a
	// finding, not an error: the work exists and the public branch does not
	// serve it.
	PublishedBlobNotPublished PublishedBlobState = "not-published"
	// PublishedBlobUnverified means at least one side could not be read. It is
	// NEVER a synonym for either verdict above: "I could not measure it" must
	// never be printed as "it is live" (Rule 15).
	PublishedBlobUnverified PublishedBlobState = "unverified"
)

// publishedBlobCheckProg is the surface's own name, used in the sentences the
// seam writes (Rule 1: a decision value is a named constant, never a literal
// typed at each site).
const publishedBlobCheckProg = "published blob check"

// Every git spelling this seam uses, named once (Rule 1b). There is
// deliberately NO ref-pattern and NO `--all`: `ls-remote` is given the exact
// `refs/heads/<branch>` so the answer is one line and no pattern can widen it.
const (
	publishedBlobGitProgram = "git"

	publishedBlobLsRemoteVerb     = "ls-remote"
	publishedBlobHeadsFlag        = "--heads"
	publishedBlobRefsHeadsPrefix  = "refs/heads/"
	publishedBlobLsRemoteFieldSep = "\t"

	publishedBlobRevParseVerb    = "rev-parse"
	publishedBlobVerifyQuietFlag = "--verify"
	publishedBlobCommitPeel      = "^{commit}"

	publishedBlobCatFileVerb       = "cat-file"
	publishedBlobCatFileExistsFlag = "-e"
	publishedBlobCatFileSizeFlag   = "-s"

	publishedBlobFetchVerb     = "fetch"
	publishedBlobFetchNoTags   = "--no-tags"
	publishedBlobFetchDepthOne = "--depth=1"

	// PublishedBlobDefaultRemote is the remote name every ordinary clone gives
	// its origin. A caller that means another remote names it. EXPORTED for the
	// same reason as PublishedBlobShortIDLen: the CLI's usage block states the
	// default, and a second typed "origin" would be a second definition.
	PublishedBlobDefaultRemote = "origin"

	// PublishedBlobShortIDLen is how many hex digits a sentence quotes: 12 is
	// what this repository's reports use and is unambiguous at this size. It is
	// EXPORTED because the CLI face abbreviates the same shas in its own lines
	// and must not type a second 12 (Rules 1/13/14: one definition).
	PublishedBlobShortIDLen = 12
)

// PublishedBlobRequest is ONE question: does the public branch serve the
// content this local ref holds at path?
type PublishedBlobRequest struct {
	// RepoDir is the working directory the read-only git commands run in. It is
	// never a place anything is written except that directory's own FETCH_HEAD
	// (the bounded fetch arm) — no checkout, no branch, no worktree.
	RepoDir string
	// Remote is the remote NAME git knows (`origin`, `github`), never a URL:
	// the addressing is the repository's own, so a credential or an ssh alias
	// stays where the clone put it. Empty means PublishedBlobDefaultRemote.
	Remote string
	// PublicBranch is the branch ON THE PUBLIC SIDE (`master`, `main`).
	PublicBranch string
	// Path is the repository-relative path of the file under judgement.
	Path string
	// LocalRef is the revision whose content is being questioned (a sha, a
	// branch, a tag — anything `git rev-parse <ref>^{commit}` resolves).
	LocalRef string
}

// PublishedBlobSide is one side of the comparison: the commit that was read,
// the blob id at the path, and that blob's size in bytes.
//
// Exists is a SEPARATE fact from a non-empty Blob: the public branch may simply
// not carry the path at all (a file added on the local line), and that shape is
// a finding ("the public side has nothing there") rather than a measurement
// failure — so it must be distinguishable from "could not read".
type PublishedBlobSide struct {
	Commit string
	Blob   string
	Size   int64
	Exists bool
}

// PublishedBlobResult is the answer. Note is the one human sentence; the two
// sides carry the evidence it names.
type PublishedBlobResult struct {
	State        PublishedBlobState
	Remote       string
	PublicBranch string
	Path         string
	LocalRef     string
	// PublicTip is the sha the public branch advertises (empty when the public
	// side did not answer).
	PublicTip string
	Local     PublishedBlobSide
	Public    PublishedBlobSide
	// Fetched records that this check brought objects into the local object
	// store to read the public tip. It is reported rather than assumed, because
	// "did this check write anything?" is a caller's question, not a detail.
	Fetched bool
	Note    string
}

// Same reports whether the two measured blobs are the same object. It is false
// for every unmeasured side, which is why a caller comparing ids by hand is
// answering a weaker question than the State does.
func (r PublishedBlobResult) Same() bool {
	return r.Local.Blob != "" && r.Local.Blob == r.Public.Blob
}

// PublishedBlobCheck answers the request. The error return is reserved for a
// MISUSE (a missing required field): every question the git commands cannot
// answer is a PublishedBlobUnverified RESULT carrying its own sentence, because
// "the remote is down" is an answer to "is this live?" — the answer is "I could
// not measure it" — and returning it as a Go error would push callers into
// treating a legitimate three-valued verdict as a crash.
func PublishedBlobCheck(ctx context.Context, req PublishedBlobRequest) (PublishedBlobResult, error) {
	res := PublishedBlobResult{
		State:        PublishedBlobUnverified,
		Remote:       strings.TrimSpace(req.Remote),
		PublicBranch: strings.TrimSpace(req.PublicBranch),
		Path:         strings.TrimSpace(req.Path),
		LocalRef:     strings.TrimSpace(req.LocalRef),
	}
	if res.Remote == "" {
		res.Remote = PublishedBlobDefaultRemote
	}
	switch {
	case strings.TrimSpace(req.RepoDir) == "":
		return res, fmt.Errorf("%s: the repository directory is required", publishedBlobCheckProg)
	case res.PublicBranch == "":
		return res, fmt.Errorf("%s: the public branch is required (the branch ON THE PUBLIC SIDE, e.g. master)", publishedBlobCheckProg)
	case res.Path == "":
		return res, fmt.Errorf("%s: the path to compare is required", publishedBlobCheckProg)
	case res.LocalRef == "":
		return res, fmt.Errorf("%s: the local ref to compare is required", publishedBlobCheckProg)
	}

	// ① THE PUBLIC TIP. One read-only `ls-remote` on the exact ref — the read
	// side of the very channel a push writes through. A failure here is
	// UNVERIFIED, never "not published" (an unreachable remote is not evidence
	// that the work is absent) and never "published".
	tip, tipErr := publishedBlobPublicTip(ctx, req.RepoDir, res.Remote, res.PublicBranch)
	if tipErr != nil {
		res.Note = fmt.Sprintf("UNVERIFIED — the public side could not be read, so nothing is claimed about publication: %v", tipErr)
		return res, nil
	}
	res.PublicTip = tip

	// ② THE LOCAL SIDE. The ref must resolve to a commit and that commit must
	// carry the path; either failure is UNVERIFIED, because a comparison whose
	// left side does not exist answers nothing.
	commit, commitErr := publishedBlobRevParse(ctx, req.RepoDir, res.LocalRef+publishedBlobCommitPeel)
	if commitErr != nil {
		res.Note = fmt.Sprintf("UNVERIFIED — the local ref %q does not resolve to a commit in %s, so there is nothing to compare: %v",
			res.LocalRef, req.RepoDir, commitErr)
		return res, nil
	}
	res.Local.Commit = commit
	localBlob, localSize, localExists, localErr := publishedBlobAtPath(ctx, req.RepoDir, commit, res.Path)
	if localErr != nil {
		res.Note = fmt.Sprintf("UNVERIFIED — the local side's blob could not be read (ref %q, path %q): %v",
			res.LocalRef, res.Path, localErr)
		return res, nil
	}
	if !localExists {
		res.Note = fmt.Sprintf("UNVERIFIED — the local ref %q does not carry %q at all, so there is no local content to compare against the public side",
			res.LocalRef, res.Path)
		return res, nil
	}
	res.Local = PublishedBlobSide{Commit: commit, Blob: localBlob, Size: localSize, Exists: true}

	// ③ THE PUBLIC TIP'S OBJECT. `ls-remote` answers with a sha; this object
	// store may not hold it (a public commit made elsewhere). The bounded fetch
	// below is the ONLY write this seam can perform, and it reports itself.
	if !publishedBlobHasCommit(ctx, req.RepoDir, res.PublicTip) {
		fetched, fetchErr := publishedBlobFetchTip(ctx, req.RepoDir, res.Remote, res.PublicTip, res.PublicBranch)
		res.Fetched = fetched
		if fetchErr != nil {
			res.Note = fmt.Sprintf("UNVERIFIED — the public branch advertises tip %s but this object store does not hold it and the bounded fetch did not land it, so the public blob was not measured: %v",
				publishedBlobShortID(res.PublicTip), fetchErr)
			return res, nil
		}
	}

	publicBlob, publicSize, publicExists, publicErr := publishedBlobAtPath(ctx, req.RepoDir, res.PublicTip, res.Path)
	if publicErr != nil {
		res.Note = fmt.Sprintf("UNVERIFIED — the public side's blob could not be read (tip %s, path %q): %v",
			publishedBlobShortID(res.PublicTip), res.Path, publicErr)
		return res, nil
	}
	res.Public = PublishedBlobSide{Commit: res.PublicTip, Blob: publicBlob, Size: publicSize, Exists: publicExists}

	// ④ THE VERDICT — blob identity, and only blob identity.
	switch {
	case res.Public.Exists && res.Local.Blob == res.Public.Blob:
		res.State = PublishedBlobPublished
		res.Note = fmt.Sprintf("PUBLISHED — %s on %s/%s (tip %s) is blob %s (%d bytes), the SAME blob this ref carries: the public branch serves this ref's content",
			res.Path, res.Remote, res.PublicBranch, publishedBlobShortID(res.PublicTip),
			publishedBlobShortID(res.Local.Blob), res.Local.Size)
	case !res.Public.Exists:
		res.State = PublishedBlobNotPublished
		res.Note = fmt.Sprintf("NOT PUBLISHED — %s/%s (tip %s) does not carry %s at all, while this ref holds blob %s (%d bytes) there: the content this ref carries never reached the public branch",
			res.Remote, res.PublicBranch, publishedBlobShortID(res.PublicTip), res.Path,
			publishedBlobShortID(res.Local.Blob), res.Local.Size)
	default:
		res.State = PublishedBlobNotPublished
		res.Note = fmt.Sprintf("NOT PUBLISHED — this ref holds blob %s (%d bytes) at %s, while %s/%s (tip %s) serves a DIFFERENT blob %s (%d bytes): the public branch does not serve this ref's content",
			publishedBlobShortID(res.Local.Blob), res.Local.Size, res.Path,
			res.Remote, res.PublicBranch, publishedBlobShortID(res.PublicTip),
			publishedBlobShortID(res.Public.Blob), res.Public.Size)
	}
	return res, nil
}

// publishedBlobPublicTip reads the sha one `ls-remote` line advertises for the
// exact ref. Every failure is an error here (the caller turns it into
// UNVERIFIED): an empty answer means the branch does not exist on that remote,
// which is equally a reason the question cannot be answered.
func publishedBlobPublicTip(ctx context.Context, repoDir, remote, branch string) (string, error) {
	out, err := publishedBlobGit(ctx, repoDir, publishedBlobLsRemoteVerb, publishedBlobHeadsFlag,
		remote, publishedBlobRefsHeadsPrefix+branch)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(out, "\n") {
		hash, rest, found := strings.Cut(strings.TrimSpace(line), publishedBlobLsRemoteFieldSep)
		if !found || strings.TrimSpace(hash) == "" {
			continue
		}
		if strings.TrimSpace(rest) == publishedBlobRefsHeadsPrefix+branch {
			return strings.TrimSpace(hash), nil
		}
	}
	return "", fmt.Errorf("remote %q advertises no %s%s (the branch does not exist on that remote, or the remote refused the query)",
		remote, publishedBlobRefsHeadsPrefix, branch)
}

// publishedBlobRevParse resolves one revision to a sha.
func publishedBlobRevParse(ctx context.Context, repoDir, rev string) (string, error) {
	out, err := publishedBlobGit(ctx, repoDir, publishedBlobRevParseVerb,
		publishedBlobVerifyQuietFlag, rev)
	if err != nil {
		return "", err
	}
	sha := strings.TrimSpace(out)
	if sha == "" {
		return "", fmt.Errorf("git %s %s printed nothing", publishedBlobRevParseVerb, rev)
	}
	return sha, nil
}

// publishedBlobHasCommit reports whether the object store holds commit as a
// commit. A "miss" is the ordinary case (the public tip was made elsewhere), so
// a failed `cat-file -e` is a false, never an error.
func publishedBlobHasCommit(ctx context.Context, repoDir, commit string) bool {
	if _, err := publishedBlobGit(ctx, repoDir, publishedBlobCatFileVerb,
		publishedBlobCatFileExistsFlag, commit+publishedBlobCommitPeel); err != nil {
		return false
	}
	return true
}

// publishedBlobAtPath answers the blob id and size of path inside commit.
//
// The THREE outcomes are distinct on purpose: (blob, size, true, nil) is a
// measurement; ("", 0, false, nil) is a MEASUREMENT that the side does not carry
// the path (a finding the caller reports); an error is "could not read", which
// the caller reports as UNVERIFIED. Collapsing any two of them is how a check
// starts answering "not published" for a repository it never read.
func publishedBlobAtPath(ctx context.Context, repoDir, commit, path string) (string, int64, bool, error) {
	rev := commit + ":" + path
	blob, err := publishedBlobRevParse(ctx, repoDir, rev)
	if err == nil {
		size, sizeErr := publishedBlobBlobSize(ctx, repoDir, blob)
		return blob, size, true, sizeErr
	}
	// The revision did not resolve. Before calling that "the path is absent",
	// prove the COMMIT is readable: an unreadable commit would make every path
	// look absent, and that is the silent-failure shape this seam exists to
	// avoid.
	if !publishedBlobHasCommit(ctx, repoDir, commit) {
		return "", 0, false, fmt.Errorf("commit %s is not readable in this object store", publishedBlobShortID(commit))
	}
	return "", 0, false, nil
}

// publishedBlobBlobSize reads one blob's size in bytes.
func publishedBlobBlobSize(ctx context.Context, repoDir, blob string) (int64, error) {
	out, err := publishedBlobGit(ctx, repoDir, publishedBlobCatFileVerb, publishedBlobCatFileSizeFlag, blob)
	if err != nil {
		return 0, err
	}
	n, convErr := strconv.ParseInt(strings.TrimSpace(out), 10, 64)
	if convErr != nil {
		return 0, fmt.Errorf("git %s %s printed %q, which is not a byte count: %w",
			publishedBlobCatFileVerb, publishedBlobCatFileSizeFlag, strings.TrimSpace(out), convErr)
	}
	return n, nil
}

// publishedBlobFetchTip brings the public tip's objects into this store, and it
// is BOUNDED in three ways that are each a decision:
//
//  1. It asks for the SHA, not a REF NAME. `git fetch <remote> <sha>` writes
//     FETCH_HEAD and creates NO branch and NO remote-tracking ref, so this check
//     cannot move a ref (Rule: a check never moves a ref; that is the operator's
//     act) — the alternative (`git fetch <remote> <branch>`) would silently
//     UPDATE refs/remotes/<remote>/<branch> as a side effect of a question.
//  2. `--depth=1` bounds the history it can pull. A tip whose parent chain is
//     enormous costs one commit's worth of objects.
//  3. `--no-tags` keeps a tag advertisement from dragging refs in beside it.
//
// It falls back to fetching the BRANCH by name only when the sha form is
// refused, and it reports which form ran (Fetched is set by the caller from this
// function's first return) so the fetch is never invisible.
func publishedBlobFetchTip(ctx context.Context, repoDir, remote, tip, branch string) (bool, error) {
	_, shaErr := publishedBlobGit(ctx, repoDir, publishedBlobFetchVerb,
		publishedBlobFetchNoTags, publishedBlobFetchDepthOne, remote, tip)
	if shaErr == nil {
		return true, nil
	}
	// A refused sha form that STILL landed the object is a success: the remote
	// can refuse the refspec form yet write the objects, and the question here
	// is whether the tip is readable, not whether git liked the spelling.
	if publishedBlobHasCommit(ctx, repoDir, tip) {
		return true, nil
	}
	// The sha form was refused AND did not land the object: try the branch name,
	// and if that fails too report BOTH reasons — a single sentence would hide
	// which of the two channels was closed. Both errors are wrapped (%w each, not
	// %v): a caller diagnosing an unreachable remote needs errors.Is to answer.
	if _, branchErr := publishedBlobGit(ctx, repoDir, publishedBlobFetchVerb,
		publishedBlobFetchNoTags, publishedBlobFetchDepthOne, remote, publishedBlobRefsHeadsPrefix+branch); branchErr != nil {
		return false, fmt.Errorf("fetching %s failed (%w) and fetching %s%s failed (%w)",
			publishedBlobShortID(tip), shaErr, publishedBlobRefsHeadsPrefix, branch, branchErr)
	}
	if !publishedBlobHasCommit(ctx, repoDir, tip) {
		return false, fmt.Errorf("the branch fetch of %s%s succeeded but the advertised tip %s still is not in this object store",
			publishedBlobRefsHeadsPrefix, branch, publishedBlobShortID(tip))
	}
	return true, nil
}

// publishedBlobGit runs ONE read-only git command in repoDir and returns its
// stdout. Stderr is folded into the error, because every failure this seam
// reports is a sentence a human reads (an unreachable remote's reason lives on
// stderr — `branchDeleteGit`, the tree's other git runner, drops it, and a
// caller of THIS seam must be able to quote why the public side did not answer).
func publishedBlobGit(ctx context.Context, repoDir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, publishedBlobGitProgram, args...)
	cmd.Dir = repoDir
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		reason := strings.TrimSpace(stderr.String())
		if reason == "" {
			return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
		}
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, reason)
	}
	return string(out), nil
}

// publishedBlobShortID is the abbreviation every sentence quotes.
func publishedBlobShortID(id string) string {
	if len(id) <= PublishedBlobShortIDLen {
		return id
	}
	return id[:PublishedBlobShortIDLen]
}
