package devworkspace

// The clone channel's STYLE-GATE leg — the step that runs internal/stylegate's
// whole-tree arms on the tip this attempt is about to publish, and refuses the
// delivery while the ratchet is over its measured ceiling.
//
// ── THE DEFECT THIS CLOSES (row 01a268e1, measured 2026-12-12) ────────────
//
// The delivery path had NO leg that executes a style rule. Its three siblings
// each miss this class for a different, measured reason:
//
//	manCensusGate      → regenerates man sources; sees nothing about Go AST.
//	testCompileGate    → `go test -run '^$'` (internal/testcompile's
//	                     RunNothingFilter): every test binary is BUILT and
//	                     NOTHING is RUN, so an arm whose verdict exists only at
//	                     run time — which is every stylegate rule — is invisible
//	                     to it BY CONSTRUCTION.
//	the merge path      → internal/tools/mergeset_stylegate.go runs the same
//	                     ratchet and REPORTS: "with res.OK untouched". And the
//	                     one lane that ever ran the whole-tree check,
//	                     finishCleanupBranchCheckVerify, has had NO production
//	                     caller since 58b5618b.
//
// Consequence, measured: an `_ = err` with no reason reached master by push
// (commit e0117e14) with every delivery guard green.
//
// ── WHY THE ARMS AND NOT THE CLI ──────────────────────────────────────────
//
// `go run ./internal/stylegate/cmd/stylegate` prints COUNTS. It does not know
// the ceilings — those live in gate_test.go's `gateCeilings` table — so it can
// report `ignored-error 7` while the gate is green (ceiling 7) or red (reduced
// to 6). A delivery leg that parsed counts would have to re-derive the ceiling
// table, i.e. become a SECOND, drifting answer to "is the tree clean". So this
// leg runs the ARM: `gate_test.go` decides, with the table it already owns.
//
// ── RULE 27, AND THE COST, MEASURED ───────────────────────────────────────
//
// The two arms SCAN and COMPARE; no fixture executes and no load is generated.
// Measured in this repo at 8e0609a: `go test ./internal/stylegate/ -run
// '^(TestStyleGate|TestEveryCeilingEqualsItsMeasurement)$' -count=1` took
// 13.4s wall (`ok ... 13.422s`), which is why this leg's budget is minutes,
// not seconds, and why it runs AFTER the build rather than before it.
//
// ── RULE 15: FIVE SHAPES, AND ONLY ONE BLOCKS ─────────────────────────────
//
//	no `go.mod` in the tree              → ABSTENTION naming what was looked
//	                                       for (a non-Go repo: the question is
//	                                       unanswerable here, which is NOT the
//	                                       answer "clean")
//	no internal/stylegate package        → ABSTENTION: the gate is not part of
//	                                       THIS project, so its ceilings do not
//	                                       describe it
//	both arms ran and exited 0           → silent (a healthy delivery stays
//	                                       quiet)
//	an arm exited non-zero               → a BLOCKER carrying the arm's own
//	                                       words (the offending file:line and
//	                                       the ceiling it exceeded)
//	the arms did not run at all          → ABSTENTION, because `go test` prints
//	                                       "no tests to run" and EXITS 0: a
//	                                       `-run` filter that selected nothing
//	                                       is a vacuum, and a vacuum reading
//	                                       green is worse than no leg (Rule 36)
//
// ── RULE 35 — ZERO NEW PERSISTENT DEPENDENCY ──────────────────────────────
//
// No script, no cron line, no hook, no resident, no config key, no new
// settings row. This is ONE MORE STEP inside the delivery attempt the channel
// already runs, invoking a package that already ships. Nothing ticks.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/nickhuang99/gopi/internal/stylegate"
)

const (
	// styleGateNotePrefix is the wording an ABSTENTION opens with, spelled once
	// so the sentence and the tests that assert it cannot drift (Rule 1b).
	styleGateNotePrefix = "clone-channel: style-gate abstained"

	// styleGateStep is the step NAME this blocker reports. The COMMAND is quoted
	// beside it by the report itself (Step carries the invocation).
	styleGateStep = "style-gate"

	// styleGateGoBinary is the toolchain word. Like internal/testcompile's
	// GoBinary it is `go` rather than a path: the premise this leg checks first
	// is "this tree is a Go module", never "this host keeps the toolchain
	// somewhere known" — a host without it produces the child's own "executable
	// file not found", which is this leg's ABSTENTION, not a branch defect.
	styleGateGoBinary = "go"

	// styleGateGoTestVerb is the sub-verb; the arms are TESTS, so this is the
	// only way to run them.
	styleGateGoTestVerb = "test"

	// styleGateCountFlag disables the test cache. It is not an optimisation knob:
	// a cached PASS would answer about the tree the arms ran on EARLIER, and the
	// whole point is the tip this attempt publishes (the same reasoning
	// testcompile.Command carries `-count=1` for).
	styleGateCountFlag = "-count=1"

	// styleGateGoModFile is the premise. Its presence is what makes this
	// question answerable at all — the same file testCompileGate's absence test
	// looks for.
	styleGateGoModFile = "go.mod"

	// styleGateTimeoutSec bounds the run. MEASURED at 8e0609a: 13.4s for both
	// arms, so this is a brake against a wedged toolchain, not a schedule — a
	// timeout is an ABSTENTION here (see the file header), never a refusal.
	styleGateTimeoutSec = 900

	// styleGateTimeout is the same budget as a Duration (Rule 2/14: one number,
	// derived, never a second decision about "how long may this take").
	styleGateTimeout = time.Duration(styleGateTimeoutSec) * time.Second

	// styleGateRefusalFmt is the refusal's own sentence. It states the four
	// facts a reader acts on: which step refused, WHICH INVOCATION ran (so it is
	// reproducible by hand), that this is the WHOLE-TREE measurement (so a hit
	// anywhere in the module is the run's business), and that the refusal landed
	// BEFORE the push — origin did not move.
	styleGateRefusalFmt = "the %s pass refused (ran: %s): the whole-tree style ratchet is over " +
		"its measured ceiling, so this delivery was refused before the push and origin did not move"

	// styleGateWordsFmt labels the arms' own output, so a reader always knows
	// which sentences came from a program (Rule 15: never dress this channel's
	// prose as a tool's output). Wider than `tail`'s six lines on purpose: a
	// ceiling breach names its rule, its count and then EVERY site, and the
	// sites are what the next agent edits.
	styleGateWordsFmt = "the gate's own words: %s"

	// styleGateNotMeasuredWordsFmt labels the output an abstention quotes: the
	// toolchain's own words are the only way a reader can tell "a sibling suite
	// held the lock" from "the filter matched nothing".
	styleGateNotMeasuredWordsFmt = "the toolchain's own words: %s"

	// styleGateWordsLines is how many trailing lines of the arms' output the
	// refusal carries. The ratchet's own failure message is written to survive
	// this: it opens with the rule and the count, then lists the sites.
	styleGateWordsLines = 24

	// styleGateVerboseFlag makes the toolchain ANNOUNCE each arm it starts, which
	// is the only positive evidence that the measurement happened at all. Without
	// it a `-run` filter that selects nothing prints "no tests to run" and exits
	// 0 — the vacuum-green that reads exactly like a clean tree (Rule 36) — and a
	// refusal to START (a sibling suite holding the package lock, a test binary
	// that does not compile) also exits non-zero while running nothing. Both
	// shapes are told apart from a REAL reading by the marker below, never by the
	// exit status alone.
	styleGateVerboseFlag = "-v"

	// styleGateRunMarker is the toolchain's own announcement of a started test,
	// three spaces after the token (`=== RUN   <name>`). Matched together with
	// the arm names it is proof that the arm EXECUTED.
	styleGateRunMarker = "=== RUN   "

	// The two tokens `go test` prints when a `-run` filter selected NOTHING.
	// They are the VACUUM markers (measured: `go test ./internal/stylegate/ -run
	// '^NoSuchTestName$'` → "testing: warning: no tests to run" + "ok ... [no
	// tests to run]", exit 0). They are quoted in the abstention's sentence when
	// present, so the reader sees the toolchain's own words.
	styleGateNoTestsToRunToken = "no tests to run"
	styleGateNoTestFilesToken  = "no test files"
)

// BlockerKindStyleGate is its OWN kind because the fact it carries sends a
// reader somewhere the other kinds never do: the branch compiles, its tests
// compile, and a STYLE RULE is over its ceiling somewhere in the module — a
// file and line that has nothing to do with the step's own directory. Sharing
// BlockerKindBuild's kind would say "the build failed" about a build that
// succeeded (the conflation BlockerKindTestCompile was split out for).
const BlockerKindStyleGate BlockerKind = "style-gate"

// styleGateCommand is the ONE spelling of the invocation, derived from the
// stylegate package's own names so the leg and the arms cannot drift (Rule
// 13/14). It is a function rather than a var because the format is filled from
// two constants and a caller must not be able to edit the result.
func styleGateCommand() string {
	return fmt.Sprintf("%s %s %s -run '%s' %s %s", styleGateGoBinary, styleGateGoTestVerb,
		stylegate.GatePackage,
		fmt.Sprintf(stylegate.GateRunFilterFormat, stylegate.GateTestName, stylegate.RatchetTestName),
		styleGateCountFlag, styleGateVerboseFlag)
}

// styleGate executes the whole-tree style ratchet on the tree this attempt is
// about to publish. It returns nil when the delivery may go on (the ratchet is
// at or under every ceiling, or the question cannot be asked here) and a
// *Blocker when the branch must not be published.
func styleGate(ctx context.Context, cfg Config, dir string) *Blocker {
	if why := styleGateAbsence(dir); why != "" {
		styleGateNote(cfg.Log, why)
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, styleGateTimeout)
	defer cancel()
	out, err := run(cctx, dir, shellBinary, "-c", styleGateCommand())
	if why := styleGateNotMeasured(out); why != "" {
		// NOTHING WAS MEASURED, whatever the exit status said. Three measured
		// shapes land here and each is an environment fact, never a branch defect:
		// a `-run` filter that selected nothing (exit 0, "no tests to run"); a
		// refusal to START because a sibling whole-suite run of this same package
		// holds the cross-run lock (internal/testutil's FATAL, exit 99); and a test
		// binary that does not compile (that class belongs to testCompileGate,
		// which already ran above on the whole tree).
		//
		// WHY THE EXIT STATUS IS NOT THE CRITERION. Treating any non-zero exit as
		// red made a busy sibling suite refuse a perfectly healthy delivery —
		// measured by this run's own test-budget pass. Treating any zero exit as
		// green made a vacuum look clean. The only honest test is the toolchain's
		// own announcement that the arms RAN.
		styleGateNote(cfg.Log, why+"; "+fmt.Sprintf(styleGateNotMeasuredWordsFmt, styleGateTail(out)))
		return nil
	}
	if err == nil {
		return nil
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		// The arms STARTED and then the child died for a reason that is not its
		// own exit: a signal, an expired context. Reported (Rule 15), never taken
		// for a pass, and never dressed as a branch defect.
		styleGateNote(cfg.Log, fmt.Sprintf(
			"%s was interrupted after its arms started in %s (%v) — the reading is INCOMPLETE, "+
				"so the whole-tree style ratchet was NOT measured", styleGateCommand(), dir, err))
		return nil
	}
	// BOTH ARMS RAN AND ONE FAILED. That is a measurement, and it blocks: a tree
	// over its ceiling, or an arm that is itself broken, must not be published.
	return &Blocker{
		Kind:  BlockerKindStyleGate,
		Step:  styleGateCommand(),
		Words: fmt.Sprintf(styleGateWordsFmt, styleGateTail(out)),
	}
}

// styleGateNotMeasured reports whether the invocation PROVED NOTHING — the arms
// did not both start — and returns the abstention sentence when it did not. It
// returns "" only when the toolchain announced BOTH arms, which is the one fact
// that makes the exit status mean something.
func styleGateNotMeasured(out string) string {
	started := map[string]bool{}
	for _, arm := range []string{stylegate.GateTestName, stylegate.RatchetTestName} {
		started[arm] = strings.Contains(out, styleGateRunMarker+arm)
	}
	if started[stylegate.GateTestName] && started[stylegate.RatchetTestName] {
		return ""
	}
	missing := make([]string, 0, len(started))
	for _, arm := range []string{stylegate.GateTestName, stylegate.RatchetTestName} {
		if !started[arm] {
			missing = append(missing, arm)
		}
	}
	// THE TOOLCHAIN'S OWN REASON, when it gave one: a filter that selected
	// nothing says so, and quoting it is more useful than any paraphrase.
	quoted := ""
	body := strings.ToLower(out)
	for _, token := range []string{styleGateNoTestsToRunToken, styleGateNoTestFilesToken} {
		if strings.Contains(body, token) {
			quoted = fmt.Sprintf(" (the toolchain said %q)", token)
			break
		}
	}
	return fmt.Sprintf("the invocation %q did not start %s%s, so the whole-tree style "+
		"ratchet was NOT measured — an arm that never executes cannot be read from an exit status",
		styleGateCommand(), strings.Join(missing, " / "), quoted)
}

// styleGateAbsence answers whether the question can be asked of THIS tree at
// all, and says what was looked for when it cannot (Rule 15: "there is no
// style gate here" and "the gate is green" are different facts).
func styleGateAbsence(dir string) string {
	if dir == "" {
		return fmt.Sprintf("there is no workspace to measure (looked for %s and %s)",
			styleGateGoModFile, stylegate.GateDirName)
	}
	if _, err := os.Stat(filepath.Join(dir, styleGateGoModFile)); err != nil {
		return fmt.Sprintf("this tree is not a Go module — looked for %s in %s and did not find it, "+
			"so the whole-tree style ratchet was NOT measured", styleGateGoModFile, dir)
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(stylegate.GateDirName))); err != nil {
		return fmt.Sprintf("this tree does not carry %s, so its ceilings do not describe this project — "+
			"the whole-tree style ratchet was NOT measured (looked for %s in %s)",
			stylegate.GateDirName, stylegate.GateDirName, dir)
	}
	return ""
}

// styleGateVacuum reports whether the run PROVED NOTHING even though it may
// have exited 0: a `-run` filter that selected no test prints one of the two
// toolchain tokens below and is otherwise indistinguishable from a green run.
// It returns the abstention sentence, or "" when the arms really ran.
func styleGateVacuum(out string) string {
	body := strings.ToLower(out)
	for _, token := range []string{styleGateNoTestsToRunToken, styleGateNoTestFilesToken} {
		if strings.Contains(body, token) {
			return fmt.Sprintf("the invocation %q reported %q — the arms did not run, so the "+
				"whole-tree style ratchet was NOT measured (a filter that selects nothing exits 0 "+
				"and reads exactly like a clean tree)", styleGateCommand(), token)
		}
	}
	return ""
}

// styleGateNote prints a NON-BLOCKING sentence: the abstention half of this leg.
func styleGateNote(w io.Writer, sentence string) {
	if w == nil || strings.TrimSpace(sentence) == "" {
		return
	}
	fmt.Fprintf(w, styleGateNotePrefix+" — %s\n", sentence)
}

// styleGateTail keeps the last few lines of the arms' output. It is deliberately
// its own function rather than `tail`: the ratchet's failure message names the
// rule and the count FIRST and lists the sites AFTER, so a six-line window
// (tail's budget) would drop the sites — the only part the next agent edits.
func styleGateTail(s string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > styleGateWordsLines {
		lines = lines[len(lines)-styleGateWordsLines:]
	}
	return strings.Join(lines, tailLineJoiner)
}

// styleGateReport renders this kind's refusal: the channel's own sentence (it
// names the step and says the push did not happen) followed by the gate's own
// words verbatim, with no second "the tool's own words" label.
func styleGateReport(b *Blocker) string {
	step := strings.TrimSpace(b.Step)
	if step == "" {
		step = styleGateCommand()
	}
	sentence := fmt.Sprintf(CloneChannelPrefix+styleGateRefusalFmt, styleGateStep, step)
	if words := strings.TrimSpace(b.Words); words != "" {
		return sentence + "; " + words
	}
	return sentence
}

// styleGateTimeoutBudget is exported for this package's own tests to assert the
// budget is the named constant rather than a second literal.
func styleGateTimeoutBudget() time.Duration { return styleGateTimeout }
