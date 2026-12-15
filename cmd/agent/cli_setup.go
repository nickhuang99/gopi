package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/scratch"
	"github.com/nickhuang99/gopi/internal/tools"
)

// CliVerbSetup (defined in cli_verbs.go, the top-level verb SSOT) is the
// `gopi config setup` verb implemented here — bring a host to a run-ready state in
// ONE run: the profile data root, a settings.json, the sessions/ tree and
// the task ledger (memory.db, schema initialized), each reported with its
// path and whether this run created it. Idempotent — a second run creates
// nothing and still exits 0.
//
// PROVISIONING AND READINESS ARE TWO FACTS, REPORTED AS TWO LINES (2026-11-24).
// This verb used to end with one sentence — "N path(s) provisioned — the profile
// is run-ready" — whose second half was decided by counting paths. It was false
// on the very profile it had just created: `gopi chat --once` exited 1 with
// `ANTHROPIC_AUTH_TOKEN not set`. Path existence cannot answer "can this host
// call a model", so the report now prints what provisioning DID and, separately,
// the credential probe's verdict (config.ResolveCredentialReadiness — the same
// ladder the model client walks, so the two cannot disagree).
//
// WHY A VERB AND NOT A SCRIPT (the epic that produced this file): gopi's
// zero-dependency rule (PROJECT.md Rule 10.7) allows no runtime shell script, so
// a setup script would itself be the deployment defect it was meant to cure.
// Every path here is created by gopi, at run time, with no external binary.

// Provisioning modes. Private by default: the profile directory holds
// settings.json (which may carry an api_key) and memory.db (distilled lessons).
// MkdirAll/WriteFile never rewrite the mode of an existing path, so a live
// install's own modes are left alone.
const (
	setupProfileDirMode = 0o700
	setupRuntimeDirMode = 0o700
	// setupSettingsMode is config's own private-settings mode (Rule 14: the
	// value that a credential document must have is defined once, there).
	setupSettingsMode = config.SettingsPrivateMode
)

// setupSettingsTemplate is the settings document a fresh profile gets.
//
// WHY A TEMPLATE AND NOT `{}` (the defect this closes, 2026-11-24). `{}` was
// chosen because "writing an unusable stub would be worse than writing none" —
// and then the report claimed the profile was run-ready anyway, which `gopi chat
// --once` falsified on the same profile one command later (exit 1,
// `ANTHROPIC_AUTH_TOKEN not set`). A three-byte document that names no knob
// teaches nothing and cannot be edited into a working profile without reading
// the source, so the fresh profile now gets a document that NAMES the field that
// matters.
//
// THE TEACHING IS A KEY, NOT A COMMENT: JSON has no comments. `_comment` is a
// key this build deliberately does not model, and `gopi config show` renders it
// as a COMMENT rather than as an IGNORED key (config.IsSettingsCommentKey), so
// the seeded file documents itself without teaching the operator that gopi
// ignores its own document.
//
// `api_key` is seeded EMPTY on purpose: empty means "unset" everywhere in this
// codebase (Rule 15a), so the client's own ladder reports a missing key rather
// than trying a value. A DOCUMENTED EXAMPLE MUST NEVER BE A CREDENTIAL — seeding
// a placeholder such as PUT-YOUR-OWN-DEEPSEEK-KEY-HERE is what produced a real
// HTTP 401 `****HERE` from the API (measured the same day), and
// config.CredentialValueIsPlaceholder now refuses one before a socket opens.
const setupSettingsTemplate = `{
  "_comment": "gopi settings. Put your DeepSeek API key in api_key below, or export ANTHROPIC_AUTH_TOKEN in your shell (the env var wins over this file). Run ` + "`gopi config show`" + ` to see the configuration actually in force, and ` + "`gopi config setup`" + ` again to re-check whether this profile is run-ready.",
  "api_key": ""
}
`

// setupNextStepSettingsKeyHint is the field name a reader of the "not run-ready"
// verdict is told to fill, quoted so it reads as the JSON key it is.
const setupNextStepSettingsKeyHint = `"` + config.APIKeySettingsKey + `"`

// setupState names how each path was found, so the printed report distinguishes
// work done from work already done (a re-run must be visibly a no-op).
const (
	setupStateCreated     = "created"
	setupStatePresent     = "present"
	setupStateInitialized = "initialized"
)

const setupUsage = `gopi config setup — bring this host to a run-ready state in ONE run.

Usage:
  gopi config setup

Provisioning is idempotent and prints every path with its state, so a deployment
can be verified without reading source:

  created       this run made it
  initialized   it existed but its schema was (re)built — the ledger
  present       already there, nothing done

What it provisions (all under the gopi data root, $GOPI_HOME/.gopi when set):
  - the profile data root itself
  - settings.json (a TEMPLATE naming api_key and how to set it when absent — an
    existing file is never touched)
  - sessions/ — the per-task session tree
  - memory.db — the task ledger + knowledge base, schema initialized

It then reports whether the profile is RUN-READY, which is a separate question
from "was everything created": a profile with no usable API key is provisioned
but NOT run-ready, and the report says so, naming the missing field and the next
command. A key that is a documented placeholder (PUT-YOUR-OWN-...-KEY-HERE,
<your-api-key>) is refused rather than sent to the API.

Exit status:
  0   provisioning succeeded (this is NOT a readiness claim — read the report)
  1   a path could not be created — the reason is named on stderr
`

// isSetupSubcommand reports whether argv begins with the setup verb. Mirrors
// isConfigSubcommand's contract: once it returns true the verb has consumed the
// argv and the caller must not treat the remainder as a prompt.
func isSetupSubcommand(args []string) bool {
	if len(args) > 0 && args[0] == CliVerbSetup {
		runSetupSubcommand(args[1:])
		return true
	}
	return false
}

// runSetupSubcommand dispatches the verb. It returns nothing: main's dispatch
// chain expects the verb to handle its own exit.
func runSetupSubcommand(args []string) {
	if len(args) > 0 {
		switch args[0] {
		case "-h", "--help", HelpWord:
			fmt.Print(setupUsage)
			return
		default:
			fmt.Fprintf(os.Stderr, "gopi config setup: unexpected argument %q\n\n%s", args[0], setupUsage)
			os.Exit(1)
		}
	}
	report, err := runSetup()
	if err != nil {
		fmt.Fprintf(os.Stderr, "gopi config setup: %v\n", err)
		os.Exit(1)
	}
	fmt.Print(report)
}

// setupItem is one provisioned path: what it is, where it lives and how this
// run found it.
type setupItem struct {
	label string
	path  string
	state string
}

// runSetup provisions the profile and returns the human report. The returned
// error is the ONLY failure mode (a path that cannot be created); a
// fully-present profile is success, not a no-op to complain about.
func runSetup() (string, error) {
	dir, err := config.GopiDir()
	if err != nil {
		return "", fmt.Errorf("resolve the gopi data root: %w", err)
	}
	if dir == "" {
		return "", fmt.Errorf("resolve the gopi data root: no home directory and no %s", config.GopiDirEnv)
	}

	var items []setupItem
	dirCreated, err := ensureSetupDir(dir, setupProfileDirMode)
	if err != nil {
		return "", err
	}
	items = append(items, setupItem{"profile data root", dir, setupState(dirCreated)})

	// sessions/ is the runtime tree a task writes into. Its name comes from its
	// owner (config.SessionsDirName), so this file never re-spells it. The raw
	// log tree is deliberately NOT provisioned here: its location is
	// configurable (config.RawLogDir) and new sessions co-locate their raw log
	// with the session JSONL, so a hardcoded <profile>/raw would create a
	// directory the live configuration may never read — the ledger below plus
	// sessions/ are what a first run actually requires.
	{
		path := filepath.Join(dir, config.SessionsDirName)
		created, err := ensureSetupDir(path, setupRuntimeDirMode)
		if err != nil {
			return "", err
		}
		// The report label is the directory's own name (config.SessionsDirName),
		// never a second spelling of it (Rule 1b/13): the printed word and the
		// path stay one value.
		items = append(items, setupItem{config.SessionsDirName, path, setupState(created)})
	}

	// WHICH SETTINGS FILE IS PROVISIONED AND WHICH ONE DECIDES READINESS ARE
	// TWO DIFFERENT QUESTIONS (2026-11-24, caught by testing this verb on a host
	// that exports GOPI_SETTINGS). The profile OWNS one file and this verb heals
	// it; but the model client and `gopi config show` both read
	// config.ResolveSettingsPath() — the env override FIRST — so probing the
	// profile's file on such a host would answer "run-ready" from ANOTHER
	// profile's key. That is the defect this commit set out to remove, one level
	// down: a verdict about this profile reached from evidence that is not this
	// profile's.
	//
	// So the profile file is created (healing the PROFILE — the same rule the
	// ledger below follows: an overridden path is REPORTED, never created), and
	// the PROBE asks the document the client will actually read, naming it
	// whenever the two differ.
	settings := config.DefaultSettingsPath()
	settingsCreated, err := ensureSetupFile(settings, []byte(setupSettingsTemplate), setupSettingsMode)
	if err != nil {
		return "", err
	}
	items = append(items, setupItem{"settings", settings, setupState(settingsCreated)})

	// activeSettings is the document the CLIENT reads, so it decides the verdict.
	activeSettings := config.ResolveSettingsPath()
	if activeSettings == "" {
		activeSettings = settings
	}

	// The ledger is the one path with an override chain (GOPI_MEMORY_DB >
	// GOPI_HIPPO_DB > <profile>/memory.db), so it is NEVER guessed here: the
	// same config resolver the rest of gopi reads decides it (Rule 2 — one
	// reader of the override). An overridden path is reported, not created:
	// gopi heals the PROFILE ledger, and it does not materialize a file where
	// the operator pointed elsewhere.
	ledger := config.LedgerPath()
	if ledger == "" {
		return "", fmt.Errorf("resolve the task ledger path: no %s and no home directory", config.MemoryDBEnv)
	}
	ledgerState := setupStatePresent
	if ledger == filepath.Join(dir, config.MemoryDBFileName) && !fileExistsAt(ledger) {
		if err := tools.EnsureLedger(ledger); err != nil {
			return "", fmt.Errorf("initialize the task ledger %s: %w", ledger, err)
		}
		ledgerState = setupStateInitialized
	}
	items = append(items, setupItem{"task ledger", ledger, ledgerState})

	var created int
	var b []byte
	line := func(s string) { b = append(b, s...) }
	line(fmt.Sprintf("gopi profile: %s\n", dir))
	for _, it := range items {
		if it.state != setupStatePresent {
			created++
		}
		line(fmt.Sprintf("  %-18s %-12s %s\n", it.label, it.state, it.path))
	}

	// THE VERDICT IS TWO FACTS, AND THEY ARE INDEPENDENT (the defect this
	// replaces, 2026-11-24). Whether this run created paths says what
	// PROVISIONING did; whether a usable API key resolves says whether the
	// profile can CALL A MODEL. The old report collapsed them into one sentence
	// ("N path(s) provisioned — the profile is run-ready") and the claim was
	// falsified by the very next command: `gopi chat --once` exited 1 with
	// `ANTHROPIC_AUTH_TOKEN not set`. A path count is not evidence of readiness,
	// so the two are printed as two lines and readiness is asked of the ONE
	// credential probe (config.ResolveCredentialReadiness), which the model client
	// asks too — so the report cannot claim a client that will refuse to start.
	if created == 0 {
		line("nothing to do — every path is already present\n")
	} else {
		line(fmt.Sprintf("%d path(s) provisioned\n", created))
	}

	// The settings document that DECIDED the verdict is named whenever it is not
	// the profile's own file, so a reader is never left guessing which key the
	// sentence is about.
	status := config.ResolveCredentialReadiness(activeSettings)
	if status.Usable {
		line(config.CredentialReadySentence(status) + "\n")
		return string(b), nil
	}
	// NOT READY IS NOT A FAILURE OF PROVISIONING: every path was created, and the
	// command did its job. It exits 0 so a deployment script can provision a host
	// before the operator supplies a key — but it stops CLAIMING readiness, and it
	// names the missing field and the exact next command (Rule 15: a refusal names
	// its cause and the way out).
	// The next step names the file the CLIENT reads (activeSettings), not the
	// profile's file: on a host exporting GOPI_SETTINGS the two differ, and
	// editing the profile's file would change nothing the client sees. The
	// override is also named, because the honest repair may be to unset it.
	line(config.CredentialNotReadySentence(status, setupNextStepCommand(activeSettings, settings)) + "\n")
	return string(b), nil
}

// setupNextStepCommand is the exact command a reader of a "not run-ready"
// verdict should run. It names the FILE and the FIELD rather than restating the
// key's meaning, because the next action is an edit, not a decision — and it
// prints the resolved path (never a hardcoded ~/.gopi) so the command works for a
// sandboxed GopiHome.
//
// profileSettings is passed only so the sentence can SAY when the two differ: a
// reader told to edit a file while GOPI_SETTINGS points at another document would
// edit the wrong one and see no change (the 2026-11-24 defect, one level down).
//
// `gopi config show` is the verification step: it renders whether api_key is set
// WITHOUT printing the value, which is exactly what a reader needs to confirm the
// edit landed.
func setupNextStepCommand(activeSettings, profileSettings string) string {
	cmd := fmt.Sprintf(
		"edit %s and set %s to your DeepSeek API key (or export %s=... for this shell), then confirm with `gopi config show`",
		activeSettings, setupNextStepSettingsKeyHint, config.APIKeyEnv)
	if activeSettings != profileSettings {
		cmd += fmt.Sprintf(
			" — note that %s takes precedence over this profile's own %s, so either fill that document or unset %s to let the profile's file decide",
			config.SettingsPathEnv, profileSettings, config.SettingsPathEnv)
	}
	return cmd
}

// setupState maps "did this run create it" to the printed word.
func setupState(created bool) string {
	if created {
		return setupStateCreated
	}
	return setupStatePresent
}

// ensureSetupDir creates dir when absent and reports whether it did. An
// existing path that is not a directory is an error, never silently reused.
func ensureSetupDir(dir string, perm os.FileMode) (bool, error) {
	fi, err := os.Stat(dir)
	if err != nil && !os.IsNotExist(err) {
		return false, fmt.Errorf("stat %s: %w", dir, err)
	}
	if err == nil {
		if !fi.IsDir() {
			return false, fmt.Errorf("%s exists and is not a directory", dir)
		}
		return false, nil
	}
	if err := scratch.MkdirAllWithSuiteRunOwnerPerm(dir, perm); err != nil {
		return false, fmt.Errorf("create %s: %w", dir, err)
	}
	return true, nil
}

// ensureSetupFile writes content to path only when path is absent, and reports
// whether it did. An existing file is NEVER touched — a settings.json the
// operator wrote is the operator's.
func ensureSetupFile(path string, content []byte, perm os.FileMode) (bool, error) {
	_, statErr := os.Stat(path)
	if statErr == nil {
		return false, nil
	}
	if !os.IsNotExist(statErr) { // no-wrap: OsNotExist is the question, not an error to chain
		return false, fmt.Errorf("stat %s: %w", path, statErr)
	}
	// THE GUARDED WRITE. This is gopi's only settings-WRITING path, and it goes
	// through the loss guard (internal/config/settings_write_guard.go) so gopi
	// cannot become the writer that silently drops a key it does not model — the
	// measured defect this exists to close. Nothing is on disk on this branch,
	// so the guard has nothing to lose; if another process created the file
	// between the stat above and this write, the guard refuses rather than
	// clobbering it, and the refusal is reported (Rule 15).
	if err := config.WriteSettingsPreservingKeys(path, content, perm); err != nil {
		return false, fmt.Errorf("write %s: %w", path, err)
	}
	return true, nil
}

// fileExistsAt reports whether path names an existing file (or symlink). It is
// local to this file on purpose: the boolean is the question here, and a
// package-level export would invite a second spelling of it.
func fileExistsAt(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
