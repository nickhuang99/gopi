// delivery_local_integration.go — the FOURTH shape: the destination IS an
// independent local project, so the commit is merged into ITS OWN integration
// branch instead of being parked on a ref nobody merges.
//
// THE DEFECT THIS ANSWERS (epic 01a228e3, measured 2026-11-30). Class ②
// (delivery_destination.go's DeliveryShapeLocal) is right for a project that HAS
// somebody who merges a task branch, and WRONG for an independent one. Measured on
// /home/user/work/suyu — `git init` locally, no remote, and its settings `repos`
// declaration names ITSELF ({`build`, `delivery`: "/home/user/work/suyu"}), so
// presence in that table is NOT what decides this shape:
//
//	$ git -C /home/user/work/suyu log --oneline -1 master          → 944d0fa (no FINDINGS)
//	$ git -C /home/user/work/suyu log --oneline -1 task/findings-01 → 6316cd5 (FINDINGS)
//
// The work was delivered — into a ref that nothing on this machine will ever
// merge — so the project's own trunk never moved and its operator reads a project
// that does not have the work. That is the same failure the `task/<id>` ref was
// measured to be in 2026-10-28 (peer1: 15 task/* branches, all merged, all still
// there), one level worse: for a SERVER the integration branch already carried the
// work; here NOTHING does.
//
// WHY A MERGE AND NOT A PUSH. Git refuses to receive a push of the branch it has
// checked out into a non-bare repository (`receive.denyCurrentBranch`, default
// `refuse`), and the two ways around that are both forbidden here:
//
//	① set `receive.denyCurrentBranch=updateInstead` in the destination — that is a
//	   WRITE TO A SHARED REPOSITORY'S CONFIG (constraint 1 of this epic), and it
//	   changes how every other actor's push behaves;
//	② push a new ref and leave the merge for later — that IS class ②, the defect.
//
// So the commit travels the one way a local repository accepts without either: the
// destination FETCHES the ground's HEAD (a read of the ground, a write of the
// destination's object store) and then `merge --ff-only` moves its OWN checked-out
// branch, in its OWN working tree, through the ordinary merge machinery. Measured
// on a fixture, 2026-11-30:
//
//	$ git -C <target> fetch -q --no-tags <ground> HEAD   → exit 0, FETCH_HEAD written
//	$ git -C <target> merge --ff-only FETCH_HEAD          → "Fast-forward", exit 0
//	$ git -C <target> status --porcelain                  → empty
//	$ git -C <target> for-each-ref --format='%(refname)'  → refs/heads/master ONLY
//	$ git -C <target> config --get receive.denyCurrentBranch → unset (exit 1)
//
// NO new ref is created, NO config key is written, and the destination's tree ends
// clean — that last reading is the evidence the delivery landed, and it is the same
// reading an operator takes.
//
// WHAT THIS SHAPE REQUIRES, AND WHY EACH CONDITION IS THERE. Every one of them is a
// MEASURED fact about the destination, never a name-matching guess (Rule 31):
//
//	· the destination is NOT bare                — a bare repo is class ①;
//	· its integration branch IS checked out      — otherwise nothing of the
//	                                               destination's would move, and a
//	                                               merge into a branch nobody has
//	                                               checked out is what class ② exists
//	                                               to leave alone;
//	· its work tree carries NO tracked change    — a merge that has to write a tree
//	                                               somebody is editing fails, and the
//	                                               failure is theirs, not the run's
//	                                               (constraint 4: this is the FALLBACK
//	                                               condition, refused by name below);
//	· it has NO remote at all                    — a project with a remote has a
//	                                               delivery path of its own; merging
//	                                               into its local trunk here would
//	                                               create a divergence from that
//	                                               remote that only a human can
//	                                               resolve;
//	· its settings declaration does NOT send the  — a project whose declared delivery
//	  delivery to another repository               target is another repository has a
//	                                               delivery path of its own, and merging
//	                                               into its local trunk behind that
//	                                               path's back is not this channel's
//	                                               decision. PRESENCE IN THE `repos`
//	                                               TABLE IS NOT THE QUESTION: measured
//	                                               2026-11-30, suyu — the independent
//	                                               project this shape exists for — is
//	                                               declared (`build` + `delivery` naming
//	                                               ITSELF), so a criterion keyed on
//	                                               presence would exclude the very
//	                                               repository the defect was measured on.
//
// EVERYTHING ELSE FALLS BACK TO CLASS ② (constraint 4), and the fallback is REFUSED
// BY NAME in `Why`: a reader of the row must be able to tell "this project has no
// trunk to merge into" from "its trunk was busy at that instant".
package devworkspace

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/nickhuang99/gopi/internal/config"
)

// The flags and refs this shape's two commands spell. Rule 1/13/14: they are
// written, compared and reported, so they live once.
const (
	// gitMergeFFOnlyFlag is `merge --ff-only`: the ONE merge spelling this shape
	// may use. A merge that is not a fast-forward would CREATE a commit on the
	// destination's trunk — a merge decision nobody reviewed — so git's refusal in
	// that case is the error, never a reason to drop the flag.
	gitMergeFFOnlyFlag = "--ff-only"
	// deliveryOrigHeadMessageFmt is the sentence the WHY of this shape carries as
	// its RECOVERY path: the destination trunk's pre-delivery tip, quoted, so
	// undoing a delivery is one named command and not an archaeology exercise
	// (constraint 7 — a delivery nobody can trace back is litter).
	// THE SENTENCE STATES THE CRITERION THAT WAS MEASURED, not a first guess about it.
	// It used to say "it is not declared in the settings `repos` table", and that was
	// FALSE for exactly the project this shape exists for: measured 2026-11-30,
	// /home/user/work/suyu IS declared ({`build`, `delivery` naming itself}), as is
	// sudoku. A reader of the row would have been told a fact the settings document
	// contradicts, which is worse than saying nothing (Rule 15). What decides it is
	// the declaration's SUBSTANCE: no `delivery` target pointing at another
	// repository.
	deliveryLocalIntegrationWhyFmt = "the delivery point %s is an INDEPENDENT local project: it has no " +
		"remote, its settings `%s` declaration sends no delivery to another repository, its %s is checked " +
		"out and its work tree carries no tracked change (%s), so nothing on this machine would ever merge " +
		"a %s branch there and the work is landed on ITS OWN %s instead — the destination fetches this " +
		"ground's HEAD and `%s %s` moves it (git refuses a PUSH of a checked-out branch, and setting " +
		"`%s=%s` in that repository is not this run's decision to make). No new ref is created and no " +
		"config is written; the delivery is undoable by name: `git -C %s reset --hard %s`. Work tree the " +
		"delivery point had before: %s"

	// deliveryLocalIntegrationFallbackFmt is the sentence class ② keeps when ONE
	// of the conditions fails — the reader learns WHICH one, so "the trunk was
	// dirty for a minute" is never mistaken for "this project has no trunk".
	deliveryLocalIntegrationFallbackFmt = " — and it is NOT landed on %s's own %s because %s"
)

// LocalIntegrationVerdict is the measurement behind DeliveryShapeLocalIntegration:
// WHY a destination does or does not qualify, in the terms a reader checks.
//
// The zero value is NOT eligible, which is the safe direction: an unmeasured
// destination falls back to class ② (a delivery that lands somewhere) rather than
// to a merge nobody established was safe.
type LocalIntegrationVerdict struct {
	// Eligible reports that EVERY condition of this shape's contract held.
	Eligible bool
	// Reason is the NAMED cause when !Eligible — one sentence, naming the measured
	// value and what the caller therefore does instead. Empty when Eligible.
	Reason string
	// HeadTip is the destination's integration-branch tip BEFORE the delivery, so
	// the landing can (a) require a fast-forward against exactly this commit and
	// (b) quote it as the recovery point. Empty when !Eligible.
	HeadTip string
	// PorcelainBefore is the destination's `git status --porcelain` before the
	// landing. It is compared, not emptied: a project may legitimately carry
	// UNTRACKED files, and a delivery that deleted or created one would be a
	// defect. Only TRACKED changes refuse the shape (constraint 4).
	PorcelainBefore string
}

// ResolveLocalIntegration asks whether `dest` qualifies for the
// local-integration shape, using the probe the delivery leg ALREADY took (Rule
// 13/14: one criterion, never a second measurement of the same fact).
//
// The settings question is asked through config, which owns that file; a settings
// document that cannot be READ is reported as an ERROR and answer "not declared"
// would be a guess (Rule 15).
func ResolveLocalIntegration(ctx context.Context, dest string, probe PushTargetAcceptance, base string) (LocalIntegrationVerdict, error) {
	dest = strings.TrimSpace(dest)
	if dest == "" {
		return LocalIntegrationVerdict{Reason: "the delivery point names no repository"}, nil
	}
	if !probe.Probed {
		return LocalIntegrationVerdict{Reason: "the delivery point could not be asked (" + probe.Note + ")"}, nil
	}
	if probe.IsBare {
		return LocalIntegrationVerdict{Reason: "the delivery point is a BARE repository (class ①: a push of the integration branch is accepted there)"}, nil
	}
	if probe.CheckedOutBranch != base {
		return LocalIntegrationVerdict{Reason: fmt.Sprintf(
			"its %s is not checked out there (measured %q), so a merge would move nothing of the destination's own",
			headRefName, probe.CheckedOutBranch)}, nil
	}
	if probe.DirtyTracked > 0 {
		return LocalIntegrationVerdict{Reason: fmt.Sprintf(
			"its work tree carries %d TRACKED change(s), starting with %q — a merge has to write that tree, "+
				"and its contents are the destination operator's, never this run's",
			probe.DirtyTracked, probe.DirtySample)}, nil
	}
	if !probe.RemotesProbed {
		return LocalIntegrationVerdict{Reason: "the delivery point's remotes could not be read"}, nil
	}
	if probe.RemoteCount > 0 {
		return LocalIntegrationVerdict{Reason: fmt.Sprintf(
			"it declares %d remote(s), so it has a delivery path of its own — merging into its local %s "+
				"here would diverge from them", probe.RemoteCount, base)}, nil
	}
	// THE DECLARATION'S SUBSTANCE, NOT ITS PRESENCE (measured 2026-11-30 on the
	// project this shape exists for): a `repos` row carrying a `build` and naming
	// ITSELF as the delivery point is still an independent project — /home/user/work/suyu
	// is declared exactly that way, and its master never received the work. What
	// decides it is a delivery target that resolves to a DIFFERENT repository.
	elsewhere, err := config.RepoDeliveryElsewhere(dest)
	if err != nil {
		return LocalIntegrationVerdict{}, err
	}
	if elsewhere != "" {
		return LocalIntegrationVerdict{Reason: fmt.Sprintf(
			"its settings `%s` row sends the delivery to %q, so it has a delivery path of its own",
			config.ReposSettingsKey, elsewhere)}, nil
	}
	// THE READINGS THE LANDING ITSELF RESTS ON, taken here so the verdict carries
	// them (the landing re-verifies the tree with git's own refusal as backstop).
	head, code := deliveryRefTip(ctx, dest, refsHeadsPrefix+base)
	if code != 0 || head == "" {
		return LocalIntegrationVerdict{Reason: fmt.Sprintf(
			"its %s could not be read (`%s --verify --quiet %s%s` exited %d)",
			base, gateTipVerb, refsHeadsPrefix, base, code)}, nil
	}
	porcelain, err := runCommand(ctx, dest, gitBinary, gitStatusVerb, porcelainFlag)
	if err != nil {
		return LocalIntegrationVerdict{Reason: fmt.Sprintf(
			"its work tree could not be read (`%s %s` failed: %v)", gitStatusVerb, porcelainFlag, err)}, nil
	}
	return LocalIntegrationVerdict{Eligible: true, HeadTip: head, PorcelainBefore: porcelain}, nil
}

// LandLocalIntegration delivers the ground's HEAD onto the destination's OWN
// integration branch: fetch the ground's commit into the destination, then move
// that branch with `merge --ff-only`.
//
// IT IS NOT A PUSH, on purpose, and the difference is the whole point: a push to a
// checked-out branch is refused by git, while a fetch + merge is the destination
// doing the ordinary thing with a commit that reached its object store. No ref is
// created (the only ref that moves is the one that was already there), and no
// config key is written.
//
// EVERY FAILURE IS GIT'S OWN, with this function's sentence around it — never a
// summary that hides which command said no (Rule 15). `why` is read by the caller
// as the attempt log line; `ok=false` with a nil error does not exist: a failure is
// an error.
func LandLocalIntegration(ctx context.Context, groundDir, dest, base string, verdict LocalIntegrationVerdict) (detail string, err error) {
	dest = strings.TrimSpace(dest)
	if !verdict.Eligible {
		return "", fmt.Errorf(CloneChannelPrefix+
			"the local-integration landing was asked to land in %s although the shape did not qualify (%s)",
			dest, verdict.Reason)
	}
	local, code := deliveryRefTip(ctx, groundDir, gitHeadRef)
	if code != 0 || local == "" {
		return "", fmt.Errorf(CloneChannelPrefix+
			"this ground's own `%s %s` answered %q (exit %d), so the commit to land is unknown",
			gateTipVerb, gitHeadRef, local, code)
	}
	// THE GROUND IS ADDRESSED AS A file:// URL, the same spelling deliveryPeerOperand
	// uses for a local peer: a path is a transport whose `upload-pack` hooks a
	// read-only leg must not run.
	operand := groundDir
	if abs, aerr := filepath.Abs(groundDir); aerr == nil {
		operand = deliveryFileURLScheme + abs
	}
	if _, ferr := runCommand(ctx, dest, gitBinary, deliveryFetchVerb, deliveryNoTagsFlag, deliveryQuietFlag,
		operand, gitHeadRef); ferr != nil {
		return "", fmt.Errorf(CloneChannelPrefix+
			"the delivery point %s could not fetch this ground's %s (%s %s): %w — nothing was landed",
			dest, gitHeadRef, deliveryFetchVerb, operand, ferr)
	}
	if _, merr := runCommand(ctx, dest, gitBinary, gitMergeVerb, gitMergeFFOnlyFlag, fetchHeadRef); merr != nil {
		// A NON-FAST-FORWARD IS INFORMATION, NOT A RETRY: the destination's branch
		// has commits this ground does not, so landing would mean creating a merge
		// commit on somebody's trunk. Class ② is the answer, refused by name.
		return "", fmt.Errorf(CloneChannelPrefix+
			"the delivery point %s refused `%s %s %s` (%v): its %s is not an ancestor of the %s this run produced, "+
			"so landing here would CREATE a merge commit on a trunk this run does not own. The work is delivered "+
			"as the run's own branch instead (class ②), and nothing at %s was moved",
			dest, gitMergeVerb, gitMergeFFOnlyFlag, fetchHeadRef, merr, base, local, dest)
	}
	// THE EVIDENCE, TAKEN FROM THE DESTINATION: its branch is the commit this run
	// produced, and its tree is exactly as clean (or as untracked) as before. A
	// merge that printed "Fast-forward" and moved nothing would otherwise read as a
	// landing — the same false green `push accepted` was in 2026-11-04.
	landed, lcode := deliveryRefTip(ctx, dest, refsHeadsPrefix+base)
	if lcode != 0 || landed != local {
		return "", fmt.Errorf(CloneChannelPrefix+
			"the merge reported success but the delivery point %s carries %s at %q, not the %s this run produced "+
			"(%s --verify --quiet exited %d)",
			dest, refsHeadsPrefix+base, landed, local, gateTipVerb, lcode)
	}
	after, perr := runCommand(ctx, dest, gitBinary, gitStatusVerb, porcelainFlag)
	if perr != nil {
		return "", fmt.Errorf(CloneChannelPrefix+
			"the delivery point %s landed %s but its work tree could not be read back (%v), so this run cannot "+
			"report the state it left there", dest, base, perr)
	}
	if strings.TrimSpace(after) != strings.TrimSpace(verdict.PorcelainBefore) {
		return "", fmt.Errorf(CloneChannelPrefix+
			"the delivery point %s landed %s but its work tree CHANGED beyond the merge (before %q, after %q) — "+
			"a delivery must not touch what it did not bring",
			dest, base, strings.TrimSpace(verdict.PorcelainBefore), strings.TrimSpace(after))
	}
	return fmt.Sprintf("landed %s on %s's own %s (fast-forward from %s; work tree unchanged, no new ref, no git config written)",
		local, dest, base, verdict.HeadTip), nil
}
