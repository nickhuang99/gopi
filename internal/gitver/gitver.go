// Package gitver is the ONE place that recognises the shape "THIS git is older
// than the `merge-tree --write-tree` contract" — and the ONE place that spells
// the two flag/verb words that contract is made of.
//
// ── WHY A LEAF PACKAGE (Rule 14) ───────────────────────────────────────────
//
// Two lanes need the same verdict about a host toolchain:
//
//	internal/tools (merge_union_gate.go)      the merge-time union COMPILE gate
//	internal/tools (task_delivery_loop.go)    the clone channel's trial merge
//
// Before this package, the union gate held the verdict privately and the
// delivery loop had no verdict at all: it read `merge-tree --write-tree`'s
// non-zero exit as "the merge CONFLICTS", so on a host whose git answers
// `fatal: unknown rev --write-tree` (measured: peer1 and hp, both git 2.34.1)
// the loop reported a content conflict nobody could resolve and the two
// delivery-loop tests failed identically on every run. Copying the two
// literals into the second lane would have re-created the drift this package
// removes, so the words AND the classifier live here and both lanes import
// them.
//
// It is a leaf: no imports beyond the standard library, no project types, so
// any package may depend on it without a cycle.
//
// ── THE TWO REFUSALS ARE DIFFERENT WORDS FROM DIFFERENT GIT GENERATIONS ────
//
// The `--write-tree` flag landed in git 2.38. Both spellings below are
// MEASURED, not guessed:
//
//	git 2.34.1  answers `fatal: unknown rev --write-tree`   (the older parser
//	            routes the flag to revision resolution, so it complains about a
//	            REV — measured on peer1 2026-10-13, re-measured on nikc-sager's
//	            shim 2026-12-02)
//	newer       parsers refuse the same flag as `unknown option`
//
// Both must be recognised: a host is not "new enough" because it phrased its
// refusal as an option error rather than a revision error.
//
// ── WHY THE CLASSIFIER TAKES THE OUTPUT AND NOT THE ERROR ──────────────────
//
// The identification is git's own SENTENCE, so it is read off the combined
// output rather than off an exit status: exit 1 means a REAL conflict
// (merge-tree documents that), and every other status is an invocation
// failure — but the interesting question ("is this failure because the flag
// does not exist here?") is answered by the words, and only by the words.
// A caller that already knows its call failed passes err so that a nil error
// (a call that SUCCEEDED) can never be classified as an old toolchain.
package gitver

import "strings"

const (
	// MergeTreeVerb is git's own spelling of the verb whose flag is younger
	// than the oldest git a peer may run (Rule 1b: a dispatched-on CLI verb is
	// a constant, never typed inline at the call site).
	MergeTreeVerb = "merge-tree"

	// WriteTreeFlag is the flag that makes `merge-tree` perform a REAL
	// three-way merge and print the resulting tree id, instead of the legacy
	// trivial-merge report. It is the flag git 2.38 introduced — the reason
	// this package exists at all.
	WriteTreeFlag = "--write-tree"

	// UnknownOptionText is how a newer git's option table refuses the flag.
	UnknownOptionText = "unknown option"

	// UnknownRevText is how git 2.34.1 refuses it: `fatal: unknown rev
	// --write-tree` — the older parser treats the flag as a REVISION.
	UnknownRevText = "unknown rev"
)

// TooOldForWriteTree reports whether a FAILED `merge-tree --write-tree`
// invocation failed because this host's git does not know the flag — i.e. the
// question the caller wanted to ask could not be asked at all.
//
// It is a three-state discriminator's third arm, and the reason it takes err is
// exactly that: err == nil is a SUCCESSFUL call (clean merge, or a real
// conflict reported by the process's own status), and a successful call is
// never an old toolchain — however its output happens to read.
//
// A caller must NOT treat this answer as "the merge is clean". It means the
// merge was never measured; the honest classification says so (Rule 15 — an
// unmeasured premise is never evidence).
func TooOldForWriteTree(err error, output string) bool {
	if err == nil {
		return false
	}
	return strings.Contains(output, UnknownOptionText) ||
		strings.Contains(output, UnknownRevText)
}

// TooOldReasonFmt is the ONE sentence both lanes owe a reader when the verdict
// above fires: WHAT could not be done, WHY, and — the half a reader acts on —
// that nothing was learned about the merge itself. Args: the merge's two
// sides, in the order the caller asked about them.
const TooOldReasonFmt = "this host's git does not implement `" +
	MergeTreeVerb + " " + WriteTreeFlag + "` (older than git 2.38), " +
	"so merging %s into %s was NOT measured: whether it is clean is unknown here"
