package config

// repo_build_makefile.go — the gate on the SECOND build entry point.
//
// THE DEFECT THIS JUDGES (measured 2026-12-01, row 01a22fb2 on host this host):
// this repository has TWO build entry points, and only one of them is in the
// tree. `internal/standards/version_ldflags_gate_test.go` guards the Makefile's
// recipe — its own header says so ("it never runs `go build`… Here the subject
// is the RECIPE'S TEXT") — while the command the MERGER actually executes after
// every merge round is the settings.json `repos[<path>].build` value, resolved
// through ResolveRepoBuild and consumed by three lanes
// (internal/agent/clonedelivery.go, internal/tools/merge_build_gate.go,
// internal/tools/rebuild.go). That value lives OUTSIDE the git tree, so no Go
// test in this repository could see it, and nothing compared the two.
//
// The two artifacts measured, same tree 85698685d, clean:
//
//	declared bare command:  --version first line = v0.5.0                 strings | grep -c /home/user/ = 1171
//	`make build`            --version first line = v0.5.0-224-g85698685d   strings | grep -c /home/user/ = 0
//
// BOTH exited 0. The degradation is invisible to an exit code: `-trimpath` is
// absent (so the build host's absolute paths are embedded) and the `-X` version
// stamp is absent (so the artifact reports internal/version's compile-time
// default). The `revision:` line is NOT degraded in the bare artifact — the Go
// toolchain fills `vcs.revision` itself — which is why this gate judges the
// RECIPE and never the artifact: a reader who measures only `revision:` will
// conclude, wrongly, that nothing changed.
//
// WHAT THIS FILE DOES NOT DO: it never runs a build, and it never reads the
// developer's ~/.gopi/settings.json (the suite pins that path away — Rule
// 32/ambient-profile gate). The subject is the DECLARATION, judged against the
// repository directory it names, which is exactly the pair an operator writes by
// hand and no compiler checks.

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	// RepoBuildMakefileFileName is the file a declared build may DEFER to. One
	// per repo, at the repo root — the same name
	// internal/standards/version_ldflags_gate_test.go reads for this tree.
	RepoBuildMakefileFileName = "Makefile"
	// RepoBuildGoModFileName is the module marker. A repo WITHOUT it is not a Go
	// module build at all, so "call make instead" is not a repair for it and
	// this gate must say so rather than judge it (the data-project case: a
	// `echo` stub legitimately carries no build flags).
	RepoBuildGoModFileName = "go.mod"
	// repoBuildProgramGo / repoBuildSubcommandBuild are the two tokens that make
	// a command a Go build. Named (Rule 1b) because both the token scan and the
	// recipe scan below read them.
	repoBuildProgramGo       = "go"
	repoBuildSubcommandBuild = "build"
	// repoBuildProgramMake is the program a declaration DEFERS to, and
	// repoBuildMakeVarRefs are make's own spellings of itself (a Makefile
	// re-invoked from a recipe). Matching either is what "defers to the recipe"
	// means — the version_ldflags gate's subject becomes the authority again.
	repoBuildProgramMake   = "make"
	repoBuildMakeVarRef    = "$(MAKE)"
	repoBuildMakeVarRefAlt = "${MAKE}"
	// RepoBuildTrimpathFlag is the flag whose absence embeds the build host's
	// absolute paths. It is the ONE half of the recipe that is checkable from
	// text; the `-X` stamp's operands are already guarded by
	// internal/standards/version_ldflags_gate_test.go against the Makefile.
	RepoBuildTrimpathFlag = "-trimpath"
	// repoBuildAssignmentSep is the `=` that makes a leading token an
	// environment assignment (`CGO_ENABLED=0`) rather than the program.
	repoBuildAssignmentSep = "="
	// repoBuildRecipeTab is the byte that makes a makefile line a recipe line.
	repoBuildRecipeTab = '\t'
	// repoBuildTargetSep is the `:` ending a rule's target list.
	repoBuildTargetSep = ":"
	// repoBuildMinMakefileLines is the read floor (Rule 15): a Makefile this
	// reader failed to open, or read as a fragment, must be reported as
	// UNREADABLE rather than silently answering "no such target".
	repoBuildMinMakefileLines = 10
)

// RepoBuildVerdict classifies one (repo directory, declared build command) pair.
// The set is closed and named so a caller cannot invent a fourth answer, and so
// `gopi config show` can print it.
type RepoBuildVerdict string

const (
	// RepoBuildNothing: no command declared. A pure merge target (Rule 12):
	// swept, never rebuilt, no error anywhere.
	RepoBuildNothing RepoBuildVerdict = "declares-no-build"
	// RepoBuildNotGoModule: the declared repo has no go.mod, so it is not a Go
	// module build — a `make`/stub/script declaration is judged by nobody here
	// (the data-project case that must NOT be red).
	RepoBuildNotGoModule RepoBuildVerdict = "not-a-go-module"
	// RepoBuildUnreadable: the repo directory or its Makefile could not be read.
	// Reported, never guessed at (Rule 15) — "found nothing" and "never looked"
	// must not look alike.
	RepoBuildUnreadable RepoBuildVerdict = "unreadable"
	// RepoBuildViaMake: the command invokes the repo's own Makefile. This is the
	// shape the defect's repair takes: the recipe stays the ONE source of truth
	// for the flags, and no `-ldflags` string is copied into the settings file.
	RepoBuildViaMake RepoBuildVerdict = "defers-to-makefile"
	// RepoBuildMakeTargetMissing: the command invokes make with a target the
	// Makefile does not define. The build then fails at run time, which is worse
	// than a degraded artifact — it stops the merge round's rebuild.
	RepoBuildMakeTargetMissing RepoBuildVerdict = "make-target-missing"
	// RepoBuildMakefileMissing: the command invokes make in a repo with no
	// Makefile.
	RepoBuildMakefileMissing RepoBuildVerdict = "makefile-missing"
	// RepoBuildOwnTrimpath: a direct `go build` that DOES pass -trimpath itself.
	// Not the preferred shape (the flags are then declared twice), but it does
	// not degrade the artifact, so it is not this gate's defect.
	RepoBuildOwnTrimpath RepoBuildVerdict = "go-build-with-trimpath"
	// RepoBuildBypassesMakefile: THE DEFECT. The repo has a Makefile and is a Go
	// module, and the declared command runs `go build` directly without
	// -trimpath — so every merge round's rebuild produces a different artifact
	// from `make build`, at exit 0.
	RepoBuildBypassesMakefile RepoBuildVerdict = "go-build-bypasses-makefile"
	// RepoBuildOtherCommand: a declaration that is neither a make invocation nor
	// a Go build (a shell stub, a script). Nothing to compare it against.
	RepoBuildOtherCommand RepoBuildVerdict = "other-command"
)

// RepoBuildCheck is the verdict plus the two sentences a reader needs: what was
// judged, and what it means. Detail is never empty — a verdict with no reason is
// the silence Rule 15 forbids.
type RepoBuildCheck struct {
	Verdict RepoBuildVerdict
	// Key is the settings key this verdict is about, spelled exactly as the
	// operator writes it: `repos[<path>].build`. The defect's report must name
	// the KEY, not a Go symbol — the person who has to fix it edits JSON.
	Key string
	// Target is the make target the declaration names, when it defers to make.
	Target string
	// RecipeLacksTrimpath is the SECOND, weaker finding: the declaration defers
	// to the Makefile correctly, but that target's own recipe runs a `go build`
	// carrying no `-trimpath` literal. Reported, never failed — a recipe may
	// compose its flags through a make variable this text scan cannot expand,
	// and judging it would red a repo this gate has no business judging. It is
	// here because "call make" buys nothing if the recipe is bare too, and a
	// reader deciding the repair needs to know that.
	RecipeLacksTrimpath bool
	Detail              string
}

// Bypasses reports whether this verdict is the defect the gate exists for.
func (c RepoBuildCheck) Bypasses() bool {
	return c.Verdict == RepoBuildBypassesMakefile
}

// RepoBuildKey renders the settings key for one repo path — the ONE spelling,
// so a refusal, a report line and a test message cannot drift (Rule 14).
func RepoBuildKey(repoPath string) string {
	return ReposSettingsKey + "[" + repoPath + "].build"
}

// CheckRepoBuild judges one declaration against the repository it names. It is
// pure with respect to the settings file: the caller supplies both halves, which
// is what lets a test drive the real defect from a fixture and lets
// `gopi config show` report the operator's own table without either of them
// reading the other's data.
func CheckRepoBuild(repoPath, command string) RepoBuildCheck {
	key := RepoBuildKey(repoPath)
	declared := strings.TrimSpace(command)
	if declared == "" {
		return RepoBuildCheck{
			Verdict: RepoBuildNothing, Key: key,
			Detail: "no build command declared, so this repo is a PURE MERGE TARGET: the merger sweeps it and never rebuilds it. Nothing is degraded and nothing is claimed.",
		}
	}
	info, err := os.Stat(repoPath)
	if err != nil {
		return RepoBuildCheck{
			Verdict: RepoBuildUnreadable, Key: key,
			Detail: fmt.Sprintf("the declared repo path cannot be read (%v), so the declaration cannot be judged — this is reported rather than assumed green", err),
		}
	}
	if !info.IsDir() {
		return RepoBuildCheck{
			Verdict: RepoBuildUnreadable, Key: key,
			Detail: fmt.Sprintf("the declared repo path %s is not a directory, so the declaration cannot be judged", repoPath),
		}
	}
	hasGoMod := repoBuildFileExists(filepath.Join(repoPath, RepoBuildGoModFileName))
	hasMakefile := repoBuildFileExists(filepath.Join(repoPath, RepoBuildMakefileFileName))
	tokens := repoBuildTokens(declared)

	// 1. DEFERS TO THE MAKEFILE — the repair shape, judged on whether it would
	//    actually run (a target the Makefile does not define is a harder failure
	//    than the degraded artifact this gate is about).
	if program, rest := repoBuildProgramAndArgs(tokens); repoBuildIsMake(program) {
		if !hasMakefile {
			return RepoBuildCheck{
				Verdict: RepoBuildMakefileMissing, Key: key,
				Detail: fmt.Sprintf("the declaration invokes make, but %s carries no %s — the merge-round rebuild would fail outright", repoPath, RepoBuildMakefileFileName),
			}
		}
		target := repoBuildFirstTarget(rest)
		if target == "" {
			return RepoBuildCheck{
				Verdict: RepoBuildOtherCommand, Key: key,
				Detail: "the declaration invokes make with no target, so neither this gate nor the recipe names what gets built",
			}
		}
		body, lines, rerr := repoBuildMakefileRecipe(repoPath, target)
		if rerr != nil {
			return RepoBuildCheck{
				Verdict: RepoBuildUnreadable, Key: key, Target: target,
				Detail: fmt.Sprintf("the %s of %s could not be read as a makefile (%v), so the target it names cannot be confirmed", RepoBuildMakefileFileName, repoPath, rerr),
			}
		}
		if lines < repoBuildMinMakefileLines {
			return RepoBuildCheck{
				Verdict: RepoBuildUnreadable, Key: key, Target: target,
				Detail: fmt.Sprintf("%s/%s read as %d line(s), under the read floor of %d — a fragment is not a makefile, and a green on a fragment is the silence this verdict exists to break", repoPath, RepoBuildMakefileFileName, lines, repoBuildMinMakefileLines),
			}
		}
		if body == "" {
			return RepoBuildCheck{
				Verdict: RepoBuildMakeTargetMissing, Key: key, Target: target,
				Detail: fmt.Sprintf("%s defines no %q target, so the merge-round rebuild would fail at run time", RepoBuildMakefileFileName, target),
			}
		}
		lacks := repoBuildRecipeBuildsGoWithoutTrimpath(body)
		detail := fmt.Sprintf("the declaration defers to the repo's own %s target, so the flags stay in ONE place (no -ldflags string is copied into the settings file) and the artifact is the one `make %s` produces", RepoBuildMakefileFileName, target)
		if lacks {
			detail += fmt.Sprintf(". NOTE: that recipe's own go build carries no %s literal, so this repo's artifact embeds its build host's paths whatever the settings say — a recipe concern, not a settings one", RepoBuildTrimpathFlag)
		}
		return RepoBuildCheck{Verdict: RepoBuildViaMake, Key: key, Target: target, RecipeLacksTrimpath: lacks, Detail: detail}
	}

	// 2. A DIRECT GO BUILD.
	if repoBuildRunsGoBuild(tokens) {
		if repoBuildHasFlag(tokens, RepoBuildTrimpathFlag) {
			return RepoBuildCheck{
				Verdict: RepoBuildOwnTrimpath, Key: key,
				Detail: fmt.Sprintf("the declaration runs go build itself and passes %s, so the artifact carries no build-host paths. It is not the preferred shape — the flags are now spelled twice, and the `-X` stamp is still the Makefile's alone unless this command carries it too", RepoBuildTrimpathFlag),
			}
		}
		if hasMakefile && hasGoMod {
			return RepoBuildCheck{
				Verdict: RepoBuildBypassesMakefile, Key: key,
				Detail: fmt.Sprintf("the declaration runs go build directly in a Go module that HAS a %s, and passes no %s. Every merge round's rebuild therefore produces an artifact DIFFERENT from `make build`, at exit 0: the build host's absolute paths are embedded and the version stamp is absent (only the toolchain's own `revision:` survives, which is why measuring that line alone shows nothing wrong). Either invoke the Makefile's target or stop declaring a build here", RepoBuildMakefileFileName, RepoBuildTrimpathFlag),
			}
		}
		if !hasGoMod {
			return RepoBuildCheck{
				Verdict: RepoBuildNotGoModule, Key: key,
				Detail: fmt.Sprintf("%s carries no %s, so this is not a Go module build and no makefile recipe exists to defer to; nothing here is compared", repoPath, RepoBuildGoModFileName),
			}
		}
		return RepoBuildCheck{
			Verdict: RepoBuildOwnTrimpath, Key: key,
			Detail: fmt.Sprintf("the declaration runs go build directly in a Go module with no %s, so there is no recipe to bypass; it passes no %s, which only means the artifact keeps its build paths", RepoBuildMakefileFileName, RepoBuildTrimpathFlag),
		}
	}

	// 3. ANYTHING ELSE — a stub, a script, another toolchain.
	return RepoBuildCheck{
		Verdict: RepoBuildOtherCommand, Key: key,
		Detail: "the declaration is neither a make invocation nor a Go build, so there is no recipe for it to bypass and nothing here judges it",
	}
}

// repoBuildFileExists reports a regular-or-symlinked file's presence.
func repoBuildFileExists(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return !info.IsDir()
}

// repoBuildTokens splits a declared command on whitespace after dropping the
// leading environment assignments (`CGO_ENABLED=0`), which are not the program.
// Quoting is not interpreted: the judgment below reads TOKENS, and a declared
// build that hides its flags inside a shell string is `RepoBuildOtherCommand`,
// which is reported rather than failed.
func repoBuildTokens(command string) []string {
	out := strings.Fields(command)
	// Drop every LEADING KEY=value assignment (`CGO_ENABLED=0`, `GOFLAGS=-mod=vendor`):
	// they precede the program and are not it. Only a leading run is dropped —
	// an assignment later in the command belongs to the program's arguments.
	for len(out) > 0 {
		head := out[0]
		if strings.HasPrefix(head, repoBuildAssignmentSep) || !strings.Contains(head, repoBuildAssignmentSep) {
			break
		}
		out = out[1:]
	}
	return out
}

// repoBuildProgramAndArgs returns the program token and the arguments after it.
func repoBuildProgramAndArgs(tokens []string) (string, []string) {
	if len(tokens) == 0 {
		return "", nil
	}
	return tokens[0], tokens[1:]
}

// repoBuildIsMake reports whether a token names make — by program name or by the
// make variable a recipe uses to re-invoke itself.
func repoBuildIsMake(token string) bool {
	switch token {
	case repoBuildProgramMake, repoBuildMakeVarRef, repoBuildMakeVarRefAlt:
		return true
	}
	return filepath.Base(token) == repoBuildProgramMake
}

// repoBuildFirstTarget returns the first non-flag argument, which is the target
// make would build.
func repoBuildFirstTarget(args []string) string {
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			continue
		}
		return a
	}
	return ""
}

// repoBuildMakefileRecipe returns the recipe body of one target (its lines joined
// by newlines, still TAB-prefixed) plus the file's total line count. An empty
// body with a nil error means the target is NOT DEFINED — which is a different
// finding from "could not be read", and both are distinguished from "never
// looked" by the caller's read floor.
func repoBuildMakefileRecipe(repoPath, target string) (body string, lines int, err error) {
	raw, rerr := os.ReadFile(filepath.Join(repoPath, RepoBuildMakefileFileName))
	if rerr != nil {
		return "", 0, fmt.Errorf("config: reading %s: %w", filepath.Join(repoPath, RepoBuildMakefileFileName), rerr)
	}
	text := string(raw)
	lines = len(strings.Split(text, "\n"))
	var b strings.Builder
	inTarget := false
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, string(repoBuildRecipeTab)) {
			// A non-recipe line ends the previous target's body.
			inTarget = repoBuildLineDeclaresTarget(line, target)
			continue
		}
		if inTarget {
			b.WriteString(line)
			b.WriteString("\n")
		}
	}
	return b.String(), lines, nil
}

// repoBuildLineDeclaresTarget reports whether a column-0 makefile line declares
// the target (alone or in a target list, possibly with a dependency list).
func repoBuildLineDeclaresTarget(line, target string) bool {
	colon := strings.Index(line, repoBuildTargetSep)
	if colon <= 0 {
		return false
	}
	for _, name := range strings.Fields(line[:colon]) {
		if name == target {
			return true
		}
	}
	return false
}

// repoBuildRecipeBuildsGoWithoutTrimpath reports whether a recipe body runs a Go
// build that carries no -trimpath literal.
func repoBuildRecipeBuildsGoWithoutTrimpath(body string) bool {
	if body == "" {
		return false
	}
	if !repoBuildRunsGoBuild(strings.Fields(body)) {
		return false
	}
	return !strings.Contains(body, RepoBuildTrimpathFlag)
}

// repoBuildRunsGoBuild reports whether a token list contains the `go build` pair.
func repoBuildRunsGoBuild(tokens []string) bool {
	for i := 0; i+1 < len(tokens); i++ {
		if tokens[i] == repoBuildProgramGo && tokens[i+1] == repoBuildSubcommandBuild {
			return true
		}
	}
	return false
}

// repoBuildHasFlag reports whether any token IS the flag (or starts with it
// followed by `=`), so `-trimpath`, `-trimpath=true` and `-trimpath=false` are
// all recognized as the flag's presence.
func repoBuildHasFlag(tokens []string, flag string) bool {
	for _, t := range tokens {
		if t == flag || strings.HasPrefix(t, flag+repoBuildAssignmentSep) {
			return true
		}
	}
	return false
}

// RepoBuildFinding is one DECLARATION this process would execute and the verdict
// on it. Findings are returned in repo-path order so two runs of the same file
// print the same report.
type RepoBuildFinding struct {
	Repo  string
	Check RepoBuildCheck
}

// RepoBuildFindings judges EVERY entry of a settings file's `repos` table — the
// table the merger sweeps (Rule 12) — and returns one finding per entry that
// declares a build command. An entry declaring none is a pure merge target and is
// reported by `gopi config show` alone; it is not a finding here, because there is
// no command to judge.
//
// It reads the settings file the CALLER names, never the ambient profile: that is
// what lets a test drive the real defect from a fixture, and what keeps this
// function out of the developer's own `/home/user/.gopi/settings.json` (Rule 32).
//
// An unreadable settings file is an ERROR, not an empty result: "this table is
// clean" and "this table was never read" must not look alike (Rule 15).
func RepoBuildFindings(settingsPath string) ([]RepoBuildFinding, error) {
	cfg, err := FromSettingsFile(settingsPath)
	if err != nil {
		return nil, fmt.Errorf("config: %s: %w", ReposSettingsKey, err)
	}
	paths := make([]string, 0, len(cfg.Repos))
	for p := range cfg.Repos {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	out := make([]RepoBuildFinding, 0, len(paths))
	for _, p := range paths {
		if strings.TrimSpace(cfg.Repos[p].Build) == "" {
			continue
		}
		out = append(out, RepoBuildFinding{Repo: p, Check: CheckRepoBuild(p, cfg.Repos[p].Build)})
	}
	return out, nil
}

// RepoBuildBypassFindings narrows RepoBuildFindings to the defect this gate
// exists for. Kept as its own function so a caller can apply the gate without
// re-deriving the predicate.
func RepoBuildBypassFindings(settingsPath string) ([]RepoBuildFinding, error) {
	all, err := RepoBuildFindings(settingsPath)
	if err != nil {
		return nil, err
	}
	out := make([]RepoBuildFinding, 0, len(all))
	for _, f := range all {
		if f.Check.Bypasses() {
			out = append(out, f)
		}
	}
	return out, nil
}
