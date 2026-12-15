package gitver

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

const (
	// ProbeTimeout bounds the capability probe. It is a plain `git merge-tree`
	// against a local object store, so a wedged host is the only way it can
	// take long — and a wedged host's answer is "could not tell", which is a
	// supportable outcome, not a hang in the caller's suite.
	ProbeTimeout = 30 * time.Second

	// probeRev is the revision the probe merges into itself. It is HEAD rather
	// than a computed sha because the probe's subject is the FLAG PARSER, not
	// the merge: a host that does not know `--write-tree` refuses it before
	// looking at either revision (measured: git 2.34.1 answers `fatal: unknown
	// rev --write-tree` even when both operands are valid).
	probeRev = "HEAD"
)

// WriteTreeSupported ASKS THIS HOST'S GIT, by running it, whether the
// `merge-tree --write-tree` contract exists — and returns (supported, detail),
// where detail is git's own words on a refusal and empty when it worked.
//
// WHY IT EXECUTES INSTEAD OF PARSING `git --version`: a version string is a
// NAME, and the capability is the identity. The flag landed in 2.38, but
// distributions backport, vendors patch, and `git` is very often a wrapper
// script — so a numeric comparison both passes hosts that cannot answer and
// fails hosts that can. The probe asks the only authority there is.
//
// A probe that cannot run at all (no git, no such directory) reports
// supported=false with the reason, and the caller must treat that as "could
// not measure" — the same verdict shape as an old toolchain, never as "the
// merge is clean" (Rule 15).
func WriteTreeSupported(ctx context.Context, repoDir string) (supported bool, detail string) {
	cctx, cancel := context.WithTimeout(ctx, ProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, "git", "-C", repoDir, MergeTreeVerb, WriteTreeFlag, probeRev, probeRev)
	out, err := cmd.CombinedOutput()
	words := strings.TrimSpace(string(out))
	if err == nil {
		return true, ""
	}
	if words == "" {
		words = err.Error()
	}
	return false, words
}

// UnsupportedByVersion reports whether a probe's detail is the old-toolchain
// refusal rather than some other failure (a wedged repo, a missing object).
// It is the same classifier the production lanes use, applied to the probe's
// own output, so "this host is too old" has ONE spelling everywhere.
func UnsupportedByVersion(detail string) bool {
	return strings.Contains(detail, UnknownOptionText) ||
		strings.Contains(detail, UnknownRevText)
}
