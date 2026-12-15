package tools

// dispatch_self_revision.go — THE SELF-REVISION NOTICE at the dispatch seam.
//
// THE MEASURED DEFECT (2026-10-27, the row this file was born in). A resident
// `gopi worker` started 2026-10-26 20:39:40 had dispatched a ground whose
// briefing carried BOTH sentences:
//
//	"it is a linked worktree of your task's repo"   ← the pre-shape-split wording
//	"This ground is a CLONE"                        ← the shape-split clause
//
// The two disagree, and the disagreement is not cosmetic: the shape sentence is
// a DELIVERY INSTRUCTION (a clone's commit is owed by the channel, a linked
// worktree's is already in the shared repo), so a stale one makes a run claim a
// delivery that never happened or push a ref nobody merges. The root cause is
// NOT the wording — that was fixed in the source. It is that the process
// RENDERING the wording was built from an older master than the tree it was
// standing in: `make build` REPLACES the file at bin/gopi (a new inode), an
// already-running process keeps executing the old one forever
// (`readlink /proc/<pid>/exe` → `…/bin/gopi (deleted)`), and NOTHING checked
// that the semantics it renders are the semantics of the binary it runs.
//
// WHAT THIS FILE IS, and what it deliberately is NOT:
//
//   - It is a NOTICE inside the existing dispatch path (runTaskRunOnce, right
//     where the ground/briefing is resolved). It REPORTS the distance between
//     the running binary and the checkout; it NEVER refuses a dispatch on that
//     basis. Rule 35's default is "an existing thing that already ticks" — no
//     periodic restart, no timer, no cron, no watchdog that re-execs a resident
//     worker: covering the drift up by restarting is exactly the pattern that
//     hid the bug rather than reporting it.
//   - It is NOT a second answer to "is this binary master's build". The
//     comparison is rebuild.go's own versionMatches, and the ref names are the
//     deployment-drift reader's own DeployDriftRefs. What is added here is
//     only a reader of THIS RUNNING PROCESS's stamped revision (buildidentity's
//     toolchain stamp, then the build recipe's own `-X` declaration) — rebuild.go
//     probes the artifact ON DISK, which is the wrong subject for a resident
//     process (the disk is always current; the process is what is stale).
//
// WARN-ONLY, DECIDED BY THE OPERATOR (2026-12-01 06:08 / 06:09 transcribed):
// revision drift is the NORMAL case — an unrelated commit moves the tip and
// the running binary is not magically logically incompatible. "The running
// binary must equal the checkout tip" is a strict-compatibility proxy that is
// neither necessary nor sufficient, and it must NOT be a dispatch gate. So
// mismatch AND unmeasurable both ADMIT the dispatch, with a named warning on
// the run's facts and stderr (running vs tip, plus "make build" when the tip
// is known). The original 2026-10-27 concern is NOT deleted: the same line
// still says this process renders briefing semantics from the master it was
// BUILT from, so a human reading the run sees why the warning exists and can
// restart/rebuild when the briefing shape actually changed. No new automatic
// "logical compatibility" predicate is introduced — the operator ruled that
// compatibility cannot be judged from a binary stamp at all.

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	gopiversion "github.com/nickhuang99/gopi/internal/version"
)

// DispatchSelfRevisionAlertPrefix is the ONE greppable spelling of the gate's
// self-revision line. An operator who sees a dispatch warning greps THIS, not
// prose:
//
//	grep -c '\[dispatch-self-revision\]' <the worker's log>
//
// Rule 1b/13/14: the producer below and any reader (a test, a runbook, a log
// search) read the same constant.
const DispatchSelfRevisionAlertPrefix = "[dispatch-self-revision]"

// The verdict values the notice answers. They are strings rather than an int
// enum because every one of them is RECORDED — in the warning line, in the
// run's facts — and a recorded value must be greppable by name.
const (
	// DispatchSelfRevisionMatch: the running binary is the repo's tip. Dispatch
	// proceeds exactly as before the gate existed, with a match note on the facts.
	DispatchSelfRevisionMatch = "match"
	// DispatchSelfRevisionMismatch: both revisions were measured and they
	// differ (or the running build is dirty, which versionMatches already
	// refuses — a dirty build represents no committed tip). The dispatch is
	// ADMITTED with a warning; revision drift is normal and does not imply the
	// binary is logically incompatible with the checkout.
	DispatchSelfRevisionMismatch = "mismatch"
	// DispatchSelfRevisionUnmeasurable: at least one side could not be read.
	// NOT a match — the notice names which side was missing — but also NOT a
	// refusal: "cannot measure" is never "incompatible" (Rule 15 does not
	// license a false accusation).
	DispatchSelfRevisionUnmeasurable = "unmeasurable"
)

// The warning format. One line, both revisions, the ref, the reason and the
// pid — the facts an operator needs to decide whether to run `make build` and
// restart a resident worker. %s: verdict, repo, running revision (or the stated
// absence), the ref it was measured against, the target revision (or the
// stated absence), the measurement error (or "-"), and the pid.
const DispatchSelfRevisionAlertFmt = DispatchSelfRevisionAlertPrefix +
	" WARNING dispatch proceeds: verdict=%s repo=%q ref=%q running=%q target=%q err=%q pid=%d — " +
	"this process renders briefing semantics from the master it was BUILT from, not the one on disk; " +
	"if briefing/ground semantics changed between them, run make build and restart the worker (no automatic restart is performed)"

// DispatchSelfRevisionIsCurrent is the self-revision NOTICE. It ALWAYS admits
// the dispatch: revision mismatch and unmeasurable are normal states, not
// evidence of logical incompatibility. The returned bool is kept for API shape
// (and is always true); the meaningful outputs are verdict and line, which the
// caller records on the run's facts and stderr.
//
// THE SUBJECT — decided before anything is measured, and it is the whole reason
// this notice can be honest: the semantics a briefing carries are GOPI'S OWN
// (the ground-shape sentence, the publish clause, Rule 6a's instruction). They
// are rendered by the gopi BINARY, so the master they can go stale against is
// the checkout THAT BINARY belongs to — never whatever project a row happens to
// name. So the subject is the DISPATCHER's own checkout, resolved from this
// process's image path (<repo>/bin/gopi — rebuild.go's declared artifact
// location), and it must additionally PROVE it is a checkout of the module this
// binary was built from (go.mod's module path against the build metadata's main
// module) before any version is compared:
//
//	① no <repo>/bin/gopi shape  → NOT APPLICABLE, stated. A test binary under a
//	   scratch root or a build from a tarball is not a deployed artifact of any
//	   checkout, so it has no build-time master to be stale against.
//	② the shape exists but the checkout is not this binary's module → NOT
//	   APPLICABLE, stated. Measuring a foreign tree would compare revisions of
//	   two different projects.
//	③ otherwise → MEASURE: the artifact's revision against the checkout's own
//	   integration tip, answering match / mismatch / unmeasurable. None of the
//	   three blocks the dispatch; each is recorded by name.
func DispatchSelfRevisionIsCurrent() (allow bool, verdict, line string) {
	verdict, line = dispatchSelfRevisionVerdict()
	return true, verdict, line
}

// dispatchSelfRevisionVerdict answers the verdict and the one line to record.
func dispatchSelfRevisionVerdict() (verdict, line string) {
	repo, ok, why := dispatcherCheckout()
	if !ok {
		return DispatchSelfRevisionNotApplicable, dispatchSelfRevisionNotApplicableLine(why)
	}
	ref, tip, tipErr := dispatchSelfRevisionTarget(repo)
	running, runErr := runningDispatchRevision()
	switch {
	case tipErr != nil || runErr != nil:
		// One measurement failed. The verdict is UNMEASURABLE — never "match" by
		// default — and the reason is the failing side's own sentence.
		reason := tipErr
		if reason == nil {
			reason = runErr
		}
		return DispatchSelfRevisionUnmeasurable,
			dispatchSelfRevisionAlert(DispatchSelfRevisionUnmeasurable, repo, ref, running, "", reason.Error())
	case versionMatches(running, tip):
		return DispatchSelfRevisionMatch, ""
	default:
		reason := "the running binary is not the tip the checkout resolves"
		return DispatchSelfRevisionMismatch,
			dispatchSelfRevisionAlert(DispatchSelfRevisionMismatch, repo, ref, running, tip, reason)
	}
}

// DispatchSelfRevisionNotApplicable is the verdict for a dispatch whose subject
// cannot be a build-time master of this binary (see the gate's doc). It is a
// MEASURED answer about the subject, recorded by name so a reader can tell it
// from a pass: the gate did not say "fresh", it said "not mine".
const DispatchSelfRevisionNotApplicable = "not-applicable"

// dispatchSelfRevisionNotApplicableLine is the one-line record of that verdict.
// Deliberately NOT the refusal prefix: it must not be greppable as an alert.
func dispatchSelfRevisionNotApplicableLine(reason string) string {
	return DispatchSelfRevisionNoticePrefix + " skip: " + reason
}

// DispatchSelfRevisionNoticePrefix marks the gate's NON-refusal line.
const DispatchSelfRevisionNoticePrefix = "[dispatch-self-revision-notice]"

// The two facts the image-path resolution reads. Named (Rule 1b/13) because the
// refusal text below quotes them.
const (
	// dispatchGoModName is the file whose module line names the checkout.
	dispatchGoModName = "go.mod"
	// dispatchGoModModulePrefix precedes the module path on that line.
	dispatchGoModModulePrefix = "module "
)

// dispatcherCheckout resolves the checkout THIS PROCESS's image belongs to, and
// proves the two of them are the same project.
//
// The proof is a measurement, not a path guess: go.mod's module path at that
// checkout must equal the main module path the Go toolchain embedded in THIS
// binary (runtime/debug's Main.Path). A directory that merely happens to have a
// bin/gopi in it is somebody else's tree, and comparing revisions across two
// projects is the kind of answer that reads right and is meaningless.
//
// false means NOT APPLICABLE, and why is the sentence to record — never a
// silent skip (Rule 15).
func dispatcherCheckout() (repo string, ok bool, why string) {
	exe, ok, why := dispatcherImagePath()
	if !ok {
		return "", false, why
	}
	binDir := filepath.Dir(exe)
	if filepath.Base(binDir) != rebuildBinDirName || filepath.Base(exe) != rebuildBinName {
		return "", false, "this process is not a deployed artifact of any checkout (its image " + exe +
			" is not <" + rebuildBinDirName + ">/" + rebuildBinName + "), so it has no build-time master to be stale against"
	}
	candidate := filepath.Dir(binDir)
	mainPath := mainModulePath()
	if mainPath == "" {
		return "", false, "this binary names no main module (its build metadata is unreadable), so the checkout " +
			candidate + " cannot be proven to be its own"
	}
	modPath, modErr := checkoutModulePath(candidate)
	switch {
	case modErr != nil:
		return "", false, "the checkout " + candidate + " does not declare a module (" + modErr.Error() +
			"), so it cannot be proven to be the one this binary was built from"
	case modPath != mainPath:
		return "", false, "the checkout " + candidate + " is module " + modPath + ", not " + mainPath +
			" — this binary was built from a DIFFERENT project, and its briefing semantics cannot be measured against that tree"
	}
	return candidate, true, ""
}

// dispatcherImagePath is the ONE resolution of "which file is this process
// running", and it follows SYMLINKS — deliberately, because the artifact a
// dispatcher belongs to may be reached through one (a bin/gopi symlinked to the
// build it was installed from). Resolving first is what makes "the artifact at
// this path" and "the image this process runs" the same subject instead of two
// claims that could disagree.
//
// false is NOT APPLICABLE, and why is the sentence to record.
func dispatcherImagePath() (path string, ok bool, why string) {
	exe, err := os.Executable()
	if err != nil || strings.TrimSpace(exe) == "" {
		return "", false, "this process cannot name its own image (" + osExecutableFailure(err) +
			"), so it has no build-time master to be stale against"
	}
	abs, err := filepath.Abs(exe)
	if err != nil {
		return "", false, "this process's image path does not resolve (" + err.Error() + "), so it has no build-time master to measure"
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", false, "this process's image path does not follow to a file (" + err.Error() + "), so it has no build-time master to measure"
	}
	return resolved, true, ""
}

// osExecutableFailure states why os.Executable answered nothing, so the skip
// line names its subject instead of losing the reason (Rule 15).
func osExecutableFailure(err error) string {
	if err == nil {
		return "it reported no path without an error"
	}
	return err.Error()
}

// checkoutModulePath reads the module path a checkout declares (<repo>/go.mod).
// The read is bounded and the absence is an ERROR: a checkout without a
// readable go.mod cannot answer the identity question, and "no answer" must not
// read as "same project".
func checkoutModulePath(repo string) (string, error) {
	body, err := os.ReadFile(filepath.Join(repo, dispatchGoModName))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(body), "\n") {
		if path, found := strings.CutPrefix(strings.TrimSpace(line), dispatchGoModModulePrefix); found {
			if p := strings.TrimSpace(path); p != "" {
				return p, nil
			}
			return "", &dispatchModuleUnreadableError{repo: repo, reason: "its module line names nothing"}
		}
	}
	return "", &dispatchModuleUnreadableError{repo: repo, reason: "it carries no module line"}
}

// dispatchModuleUnreadableError states BOTH the file and what was wrong with
// it, so the skip line names its subject (Rule 15).
type dispatchModuleUnreadableError struct{ repo, reason string }

func (e *dispatchModuleUnreadableError) Error() string {
	return filepath.Join(e.repo, dispatchGoModName) + ": " + e.reason
}

// mainModulePath is the module the Go toolchain says THIS binary was built from
// ("" when the artifact carries no build metadata at all).
func mainModulePath() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	return strings.TrimSpace(bi.Main.Path)
}

// dispatchSelfRevisionTarget is the ref the running binary must be the build
// of: the integration branch this checkout would build from, and — on a host
// whose grounds are cut from a peer mirror — that mirror's copy of it. They are
// read in DeployDriftRefs' order (the branch first, the mirror second), because
// that constant already carries the "what may a deployed artifact be measured
// against" decision, and a second list here would be a second answer (Rule 14).
//
// A ref the checkout does not resolve is SKIPPED, and a checkout where NO ref
// resolves is an ERROR — the gate has nothing to measure, and an empty
// measurement must never read as a pass (Rule 15).
func dispatchSelfRevisionTarget(repo string) (ref, tip string, err error) {
	var tried []string
	for _, candidate := range DeployDriftRefs {
		out, gerr := repoSweepGit(repo, dispatchSelfRevisionRevParseVerb, dispatchSelfRevisionVerifyFlag, dispatchSelfRevisionQuietFlag, candidate)
		if gerr != nil {
			tried = append(tried, candidate+": "+gerr.Error())
			continue
		}
		if sha := strings.TrimSpace(out); sha != "" {
			return candidate, sha, nil
		}
		tried = append(tried, candidate+": empty answer")
	}
	return "", "", &dispatchSelfRevisionTargetError{tried: tried}
}

// The target read's three git words. Named (Rule 1b) because the error text
// below quotes the verb, and because --verify/--quiet are not decoration: a bare
// `git rev-parse <ref>` ECHOES an unresolvable argument back on stdout and exits
// 0 (measured in this gate's own `noref` arm, where the tip came back as the
// literal "refs/heads/master"). Without them the reader cannot tell a ref's sha
// from a ref that does not exist, and an UNMEASURABLE checkout would be reported
// as a mismatch — a false accusation instead of an honest "there is nothing to
// measure here".
const (
	dispatchSelfRevisionRevParseVerb = "rev-parse"
	dispatchSelfRevisionVerifyFlag   = "--verify"
	dispatchSelfRevisionQuietFlag    = "--quiet"
)

// dispatchSelfRevisionTargetError states EVERY ref that was unreadable, so the
// refusal names what was tried instead of "could not resolve" (Rule 15).
type dispatchSelfRevisionTargetError struct{ tried []string }

func (e *dispatchSelfRevisionTargetError) Error() string {
	return "no ref of " + strings.Join(DeployDriftRefs, " | ") + " resolves in the checkout (" +
		strings.Join(e.tried, "; ") + ")"
}

// dispatchSelfRevisionAlert composes the one line. %q quotes each side, so an
// EMPTY measurement is visible as `running=""` rather than as a sentence that
// lost a word.
func dispatchSelfRevisionAlert(verdict, repo, ref, running, target, reason string) string {
	return fmt.Sprintf(DispatchSelfRevisionAlertFmt, verdict, repo, ref, running, target, reason, os.Getpid())
}

// runningDispatchRevision is the gate's reader of "what revision is this
// process". It prefers the ARTIFACT the dispatching process is executing over
// the in-process stamp, and the reason is a measured one rather than a taste:
//
//	this process is <repo>/bin/gopi — the very file `make build` replaces —
//
// in which case the file at that path was written by the last build, and the
// only question left is whether THIS PROCESS is running it. Probing it (through
// rebuild.go's own binaryVersion, never a second artifact reader) answers that:
// the answer is the revision of the process's own image when the image is
// current, and the revision of the NEWER build when the process is stale —
// which is exactly the discrimination the gate needs.
//
// When the running image is NOT the repo artifact (a symlinked install
// elsewhere, a test binary under a scratch root, a build from another
// checkout), the artifact is a different subject and is not consulted: the
// in-process stamp answers, and its absence is an ERROR (never a silent "").
//

// The reason is returned when the artifact probe DECLINED, so the verdict can
// state it (Rule 15) instead of silently falling back to the in-process stamp:
// "I could not measure the artifact I was started from, and here is why" and
// "the artifact says something different" are different findings with different
// remedies.
func runningDispatchRevision() (rev string, err error) {
	rev, ok, why := runningArtifactRevision()
	if ok {
		return rev, nil
	}
	if strings.TrimSpace(why) != "" {
		return RunningRevisionWithArtifactDecline(why)
	}
	return RunningRevision()
}

// RunningRevisionWithArtifactDecline is RunningRevision plus the named fact that
// the ARTIFACT probe was refused — the shape a caller uses when it has already
// learned the file at the artifact path is not the image this process runs.
//
// The stamp still answers (it is the only true measurement a replaced process
// has about itself), so this is not an error: it is an answer that CARRIES its
// limitation. The decline sentence is the artifact side's own words, so a reader
// sees both revisions and the reason the artifact could not speak for them.
func RunningRevisionWithArtifactDecline(decline string) (string, error) {
	rev, err := RunningRevision()
	if err != nil {
		// BOTH refusals are reported. Returning only one of them is the silent
		// failure Rule 15 forbids, and it is not hypothetical: a TEST binary
		// carries no vcs stamp, so RunningRevision's own error would otherwise
		// REPLACE the decline sentence and a reader would never learn the artifact
		// was replaced (measured in this row's own regression test).
		return "", fmt.Errorf("%w (the artifact probe ALSO declined: %s)", err, decline)
	}
	return rev, &dispatchSelfRevisionArtifactDeclinedError{decline: decline}
}

// dispatchSelfRevisionArtifactDeclinedError carries the artifact side's refusal
// sentence INTO the verdict's reason field, which is the only place the notice
// can say it: dispatchSelfRevisionVerdict renders runErr.Error() as `err=%q`,
// so this string is what an operator actually reads.
//
// It is an ERROR rather than a label on the returned revision because the
// verdict is chosen by the caller's switch, and the honest verdict for "the
// file at my artifact path is not the image I execute" is UNMEASURABLE — not a
// match, and not a mismatch either (a mismatch would compare the in-process
// stamp against the tip and, when they differ, print an accusation that the
// real cause is a replacement, not a stale build).
//
// The revision is still returned (RunningRevision's stamp), because a reader
// needs to see WHICH build is actually running to know what the notice is about;
// the subject it could NOT be measured against is the artifact at the path.
type dispatchSelfRevisionArtifactDeclinedError struct{ decline string }

func (e *dispatchSelfRevisionArtifactDeclinedError) Error() string {
	return e.decline
}

// runningArtifactRevision probes the artifact at the path this process was
// executed from, but ONLY when (a) that path IS the declared artifact location
// (<repo>/bin/gopi — rebuildBinDirName/rebuildBinName) and (b) that path still
// resolves to THE VERY FILE THIS PROCESS IS EXECUTING.
//
// (a) keeps two SUBJECTS apart; (b) keeps two MOMENTS apart, and (b) is the
// defect this function shipped without (measured 2026-12-01, row 01a22f65): a
// dispatcher started 06:00:21 reported `running=f1ccfa3ab`, a commit made
// 09:51:45. `make build` had replaced bin/gopi, so the path named a file the
// process was NOT running and the check read that file's revision as its own —
// reporting "current" for a process whose fixes it had never loaded.
//
// So identity is measured FIRST, through the ONE comparison every other reader
// of this question uses (SelfImageIdentity, image_inode.go): os.SameFile of
// /proc/self/exe against the path. A replaced image is NOT MEASURABLE here —
// the caller falls through to the in-process stamp, which is the only true
// answer this process has about itself — and `why` is returned, not dropped, so
// the notice can say that its artifact measurement was refused and why.
func runningArtifactRevision() (rev string, ok bool, why string) {
	exe, resolved, resolvedWhy := dispatcherImagePath()
	if !resolved {
		return "", false, resolvedWhy
	}
	binDir := filepath.Dir(exe)
	if filepath.Base(binDir) != rebuildBinDirName || filepath.Base(exe) != rebuildBinName {
		return "", false, "this process's image " + exe + " is not <" + rebuildBinDirName + ">/" + rebuildBinName +
			", so it is not a deployed artifact of any checkout to be measured against"
	}
	same, identityWhy := SelfImageIdentity(exe)
	if !same {
		// THE MEASURED ANSWER THIS FUNCTION EXISTS TO GIVE. The file at the
		// artifact path is not the image this process runs, so its revision is
		// somebody else's and MUST NOT be reported as this process's.
		return "", false, identityWhy
	}
	_, revision, dirty := binaryVersion(filepath.Dir(binDir))
	if why, refuse := artifactRevisionRefusal(exe, revision, dirty); refuse {
		return "", false, why
	}
	return revision, true, ""
}

// artifactRevisionRefusal is the ONE decision about whether an artifact probe's
// answer can name this process's build, split out from the probe so it can be
// driven with a REAL report (Rule 31) instead of only through a whole process
// image. It returns the sentence to record and whether to refuse.
//
// THE DIRTY WITNESS IS AN ANSWER, and reading its absence of a revision as
// silence was a lie this seam used to tell. binaryVersionAt drops the REVISION
// of a dirty report on purpose (a dirty build names the commit its tree STARTED
// from, not the tip it was built on, so it may not be compared against one) —
// but the artifact was never silent: it answered a full report whose
// `modified: true` line IS the measurement. Measured 2026-12-03 (row 01a2397d):
// scripts/test-budget.sh builds the tested binary from a tree it has just
// written into, so EVERY suite run answers dirty, and the old sentence said
// "answered with no revision" about an artifact that had answered everything —
// which any reader comparing revisions correctly reads as a refusal.
func artifactRevisionRefusal(exe, revision string, dirty bool) (why string, refuse bool) {
	if dirty {
		return dispatchSelfRevisionDirtyArtifactReason(exe), true
	}
	if strings.TrimSpace(revision) == "" {
		return "the artifact " + exe + " answered with no revision, so this process's build cannot be named from it", true
	}
	return "", false
}

// dispatchSelfRevisionDirtyArtifactReason is the sentence for the measurement
// that IS available when the artifact was built from a dirty tree: the build
// witness, named. It NEVER says the artifact answered nothing (the defect above)
// and it never claims a distance it cannot measure — a build made from
// uncommitted changes represents no committed tip, so "is it the tip?" has no
// answer and the verdict stays UNMEASURABLE, which is exactly what a reader
// needs to tell from "the artifact said nothing".
//
// The one constant per fact (Rule 1b/13/14): the two words copied from the
// report's own vocabulary are gopiversion's, so this sentence cannot describe a
// marker the producer does not write.
func dispatchSelfRevisionDirtyArtifactReason(exe string) string {
	return "the artifact " + exe + " answered a report that WITNESSES A DIRTY BUILD (" +
		gopiversion.MetadataModifiedKey + " " + gopiversion.MetadataModifiedTrue +
		"): the build was made from a tree with uncommitted changes, so the revision it names is the commit that " +
		"tree started from, never the tip it was built on — a dirty build is by definition not a checkout tip, so " +
		"there is no tip to measure it against"
}

// RunningRevision answers the revision THIS PROCESS was built from, preferring
// the attested toolchain stamp and falling back to the build recipe's `-X`
// declaration (gopiversion.Revision). An empty answer is returned as an ERROR,
// never as "" — the caller must not be able to read "unmeasured" as "fine".
func RunningRevision() (string, error) {
	if rev := toolchainStampedRevision(); rev != "" {
		return rev, nil
	}
	if rev := strings.TrimSpace(gopiversion.Revision); rev != "" {
		return rev, nil
	}
	return "", &dispatchSelfRevisionNoStampError{}
}

// toolchainStampedRevision reads vcs.revision out of the running artifact's own
// build metadata; "" means the toolchain stamped none (a build outside a
// repository, or one whose root it did not recognize — a linked worktree's
// `.git` is a FILE, which cmd/go does not accept as a VCS root).
func toolchainStampedRevision() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, s := range bi.Settings {
		if s.Key == gopiversion.BuildInfoKeyRevision {
			return strings.TrimSpace(s.Value)
		}
	}
	return ""
}

// dispatchSelfRevisionNoStampError names BOTH sources the reader consulted, so
// the refusal tells the operator which build produced an unattributable binary.
type dispatchSelfRevisionNoStampError struct{}

func (e *dispatchSelfRevisionNoStampError) Error() string {
	return "the running binary carries no revision: no " + gopiversion.BuildInfoKeyRevision +
		" stamp in its build metadata and no " + gopiversion.RevisionLdflagPath +
		" declaration — build it with the documented recipe (Makefile `build`)"
}
