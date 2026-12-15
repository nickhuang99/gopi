package tools

// clone_ground_merge_guard.go — the MERGE face of the clone-ground guard.
//
// ── THE DEFECT THIS CLOSES (row 01a22e7a-9055, 2026-12-01) ──────────────────
//
// The guard's fail-closed arm refuses every git subcommand it has never
// classified when the invocation acts on a declared shared checkout. `merge`
// was never classified, so
//
//	git -C <shared checkout> merge --ff-only FETCH_HEAD
//
// — the LANDING STEP of a delivery whose destination is that checkout
// (`internal/devworkspace/delivery_local_integration.go`'s
// `LandLocalIntegration`) — was refused as "this guard does NOT recognise that
// subcommand". The delivery the guard protects could not take its last step in
// the very tree it exists to land in.
//
// ── WHY `--ff-only <ref>` IS THE ONE FORM ALLOWED ──────────────────────────
//
// The property the guard protects is "a run must not DECIDE which refs exist in
// the shared checkout". A fast-forward-only merge violates that in no way:
//
//   - it CREATES no ref: the only ref that moves is the one checked out, and it
//     moves FORWARD onto a commit that already descends from it;
//   - it can produce NO merge commit (that is what `--ff-only` means): a
//     divergence is an error with the trunk untouched, never a new commit;
//   - it cannot conflict, cannot stop mid-merge, and cannot leave a MERGE_HEAD
//     behind — there is no merge in progress to abort or continue.
//
// So the criterion is NOT "the verb is merge"; it is "does this invocation name
// exactly ONE ref and spell `--ff-only`, carrying no flag that could turn it
// into a commit-writing or index-writing merge?" — the same shape the
// path-scoped arm uses for Rule 44 (`cloneGroundInvocationNamesItsPaths`): a
// PROPERTY, never a verb exemption. `merge` stays OFF both vocabulary lists, so
// every form that fails the property falls through to the same fail-closed
// answer as before — now with a sentence that says why.
//
// ── THE REFUSED HALF (each a bypass if it were allowed) ────────────────────
//
//	git merge <ref>                 without --ff-only a DIVERGENCE writes a
//	                                MERGE COMMIT into the shared trunk
//	git merge --no-ff <ref>         a merge commit by construction
//	git merge --squash <ref>        leaves a squashed change STAGED in the index
//	                                for another actor to commit — Rule 44's
//	                                exact incident
//	git merge --abort|--continue    a merge IN PROGRESS being resolved here
//	git merge --no-commit|-m|-F|-e|-s|-X|-S
//	                                commit-level control over what lands
//
// The allowed flag set is a CLOSED WHITELIST of reporting flags, so a git
// release that adds a merge flag is refused rather than assumed harmless
// (Rule 15) — the same direction the fail-closed arm takes.

import (
	"fmt"
	"strings"
)

// The merge face's vocabulary, named once (Rules 1/13/14). The verb and the
// `--ff-only` spelling are TAKEN from the constants this package already owns
// rather than re-typed: they are the same two words the landing legs in
// `task_sync_git.go` and `repo_sweep.go` use, so this guard and the delivery
// path cannot drift apart on what "the landing" is spelled like.
const (
	cloneGroundMergeVerb       = gitSyncMergeVerb
	cloneGroundMergeFFOnlyFlag = gitSyncMergeFFOnlyFlag
	// cloneGroundMergeFlagAssign is git's `--flag=value` separator: the flag's
	// NAME is the part before it, which is what the whitelist judges.
	cloneGroundMergeFlagAssign = "="
	// cloneGroundMergeFlagPrefix is the character that starts a flag. Named
	// because the walk below compares it on every operand (Rule 1).
	cloneGroundMergeFlagPrefix = "-"
	// cloneGroundMergeDashes terminates options: `git merge -- <ref>` names its
	// ref after it, and passing through changes no answer.
	cloneGroundMergeDashes = "--"
)

// The reporting flags `git merge` accepts beside `--ff-only`. Each changes only
// what git PRINTS — none can create a commit, stage anything, or resolve a merge
// in progress (Rule 1: constants, never a literal at the comparison site).
const (
	cloneGroundMergeQuietShortFlag   = "-q"
	cloneGroundMergeQuietLongFlag    = "--quiet"
	cloneGroundMergeVerboseShortFlag = "-v"
	cloneGroundMergeVerboseLongFlag  = "--verbose"
	cloneGroundMergeNoStatShortFlag  = "-n"
	cloneGroundMergeNoStatLongFlag   = "--no-stat"
	cloneGroundMergeStatFlag         = "--stat"
	cloneGroundMergeLogFlag          = "--log"
	cloneGroundMergeNoLogFlag        = "--no-log"
	cloneGroundMergeProgressFlag     = "--progress"
	cloneGroundMergeNoProgressFlag   = "--no-progress"
)

// cloneGroundMergeReportFlags is the CLOSED set of flags allowed beside
// `--ff-only`; membership means "cannot change the verdict".
var cloneGroundMergeReportFlags = map[string]bool{
	cloneGroundMergeFFOnlyFlag:       true,
	cloneGroundMergeQuietShortFlag:   true,
	cloneGroundMergeQuietLongFlag:    true,
	cloneGroundMergeVerboseShortFlag: true,
	cloneGroundMergeVerboseLongFlag:  true,
	cloneGroundMergeNoStatShortFlag:  true,
	cloneGroundMergeNoStatLongFlag:   true,
	cloneGroundMergeStatFlag:         true,
	cloneGroundMergeLogFlag:          true,
	cloneGroundMergeNoLogFlag:        true,
	cloneGroundMergeProgressFlag:     true,
	cloneGroundMergeNoProgressFlag:   true,
}

// cloneGroundMergeVerdict is the ONE predicate behind the merge face: may this
// `git merge` invocation run in a declared shared checkout?
//
// handled=false means "this arm has no opinion" (another verb), so the caller
// applies the fail-closed arm exactly as before — which is what keeps this
// change from widening anything it was not written for.
func cloneGroundMergeVerdict(verb string, rest []string, dir, ground string) (reason string, handled bool) {
	if verb != cloneGroundMergeVerb {
		return "", false
	}
	shared, judged := cloneGroundSharedCheckoutVerdict(dir, ground)
	if !judged {
		// Not a declared shared checkout: nothing for this arm to protect, and
		// answering "handled" keeps sentence selection in ONE place.
		return "", true
	}
	if why := cloneGroundMergeShapeWhy(rest); why != "" {
		return cloneGroundMergeRefusal(dir, shared, ground, why), true
	}
	return "", true // the delivery's landing shape
}

// cloneGroundMergeShapeWhy answers the predicate for one argument list: "" when
// the invocation names exactly one ref AND spells `--ff-only` AND carries only
// whitelisted flags; otherwise the phrase naming the FIRST thing that disqualified
// it. One phrase, not the whole table, so the sentence says which shape it
// refused instead of reciting the table at every reader (Rule 15).
func cloneGroundMergeShapeWhy(rest []string) string {
	var named []string
	ffOnly := false
	afterDashes := false
	for _, w := range rest {
		if !afterDashes && w == cloneGroundMergeDashes {
			afterDashes = true
			continue
		}
		if !afterDashes && strings.HasPrefix(w, cloneGroundMergeFlagPrefix) && w != cloneGroundMergeFlagAtOnly {
			name := w
			if at := strings.Index(w, cloneGroundMergeFlagAssign); at >= 0 {
				name = w[:at]
			}
			if !cloneGroundMergeReportFlags[name] {
				return "it spells `" + name + "`, which is not one of the reporting flags this guard allows beside `--ff-only`"
			}
			if name == cloneGroundMergeFFOnlyFlag {
				ffOnly = true
			}
			continue
		}
		named = append(named, w)
	}
	switch {
	case len(named) == 0:
		return "it names NO ref, and a landing is `merge --ff-only <ref>` with exactly one ref named"
	case len(named) > 1:
		return "it names " + fmt.Sprint(len(named)) + " refs (" + strings.Join(named, " ") +
			"), and a landing names exactly one"
	case !ffOnly:
		return "it does NOT spell `--ff-only`, so a divergence would write a MERGE COMMIT into this trunk"
	}
	return ""
}

// cloneGroundMergeFlagAtOnly is a bare `-`: git reads it as a path/ref operand,
// not as a flag, so it must not enter the whitelist walk (Rule 1: the literal
// exists once, here).
const cloneGroundMergeFlagAtOnly = "-"

// cloneGroundMergeRefusal is this face's ONE sentence: the directory, the
// declared root, the ground, the shape that was refused, and why the allowed
// shape is safe.
func cloneGroundMergeRefusal(dir, shared, ground, why string) string {
	ground = strings.TrimSpace(ground)
	if ground == "" {
		return fmt.Sprintf(cloneGroundNoGroundMergeRefusalFmt, dir, shared, why)
	}
	return fmt.Sprintf(cloneGroundMergeRefusalFmt, dir, shared, ground, why, ground)
}

// cloneGroundMergeRefusalFmt is the sentence's spelling for a run WITH a ground.
const cloneGroundMergeRefusalFmt = "cannot run `git merge` in %s: that directory is the declared shared checkout %s " +
	"of this host (a settings `repos` entry the merger sweeps and rebuilds), while this run's own ground is %s " +
	"(announced to this run by the runner), and this invocation is not the ONE merge shape a run may perform here: " +
	"%s. A declared shared checkout accepts `git merge --ff-only <one ref>` and nothing else, because that form " +
	"CREATES no ref (the only ref that moves is the one checked out, and it moves forward onto a commit that already " +
	"descends from it), can produce no merge commit, cannot conflict, and cannot leave a MERGE_HEAD behind. Every other " +
	"form was refused by name: `merge <ref>` without `--ff-only`, `--no-ff`, `--squash` (it leaves the squashed change " +
	"STAGED for another actor to commit — the incident PROJECT.md Rule 44 was written for), `--abort`/`--continue` (a " +
	"merge in progress resolved in someone else's trunk), and the commit-level flags (`--no-commit`, `-m`, `-F`, `-e`, " +
	"`-s`, `-X`, `-S`). Nothing was run. Land with `git merge --ff-only <ref>`, or run the merge INSIDE your ground " +
	"(the tool already runs in %s); if another merge form is genuinely intended, " + cloneGroundHatchSentence

// cloneGroundNoGroundMergeRefusalFmt is the same sentence for a process that
// owns NO ground: it names the declaration and never a tree it does not have.
const cloneGroundNoGroundMergeRefusalFmt = "cannot run `git merge` in %s: that directory is the declared shared checkout %s " +
	"of this host (a settings `repos` entry the merger sweeps and rebuilds), and this invocation is not the ONE merge " +
	"shape a run may perform here: %s. A declared shared checkout accepts `git merge --ff-only <one ref>` and nothing " +
	"else — it creates no ref, makes no merge commit, cannot conflict and cannot leave a MERGE_HEAD behind — while " +
	"`merge <ref>` without `--ff-only`, `--no-ff`, `--squash`, `--abort`/`--continue` and the commit-level flags are " +
	"refused by name. Nothing was run. Land with `git merge --ff-only <ref>`, or run the merge in a repository that is " +
	"NOT declared here (a clone, or your task's own ground); if another merge form is genuinely intended, " +
	cloneGroundHatchSentence
