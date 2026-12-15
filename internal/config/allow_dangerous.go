package config

// allow_dangerous.go — the operator's ALL-OR-NOTHING escape from the bash tool's
// guard chain, resolved in ONE place (Rule 2) with the channel that decided
// recorded on the answer (so a guard's announcement can name the line to change).
//
// THE DEFECT THIS FILE CLOSES (measured on this tree, 2026-12-09, through the
// real entry point `tools.BashInDir`). The knob existed on all three channels —
// `allow_dangerous` in settings.json, `GOPI_ALLOW_DANGEROUS` in the environment,
// `--allow-dangerous` on the command line — and config already DECODED all
// three (`Config.AllowDangerous`, `internal/config/env.go`'s ApplyEnv) … and no
// guard ever read the decoded value. The chain consulted
// `internal/tools.bash.go`'s `escapeDangerous`, which `init()` froze from the
// PROCESS ENVIRONMENT before `main()` ran. So:
//
//   - launching gopi from a shell that already exported GOPI_ALLOW_DANGEROUS=1
//     worked (the launch channel reached init in time);
//   - settings.json's `allow_dangerous: true` did NOT — ApplyEnv publishes the
//     variable AFTER init, into a variable nobody re-reads;
//   - `--allow-dangerous` did NOT, for the same reason.
//
// The refusal sentences of the whole guard family pointed an operator at exactly
// those two dead channels ("settings.json's `allow_dangerous` key, or launching
// gopi from an environment that already exports …"), which is the worst shape a
// hatch can have: it teaches the reader the door exists and then fails silently
// at the one moment they need it (Rule 15 — silence is the defect).
//
// So the resolution is a READER the guards can call, and it ranks the channels
// the way CONFIG.md already ranks every knob (flag > env > settings > default),
// with one deliberate exception: the FLAG has no separate arm here because
// `ApplyEnv` publishes it INTO the environment variable, and a flag always wins
// there (`ApplyEnv(overrides, true)` force-writes). One reader, one order.
//
// WHAT IT IS NOT. It does not weaken a guard, and it does not replace the
// narrower `command_guard` allow list: this knob opens EVERY guard at once
// (deliberately — that is what the operator asked for), while `command_guard`
// admits exactly the clauses named. Both are read from here.
//
// FREEZING IS THE CALLER'S JOB, and the caller does it: `internal/tools` resolves
// this ONCE per process (see allow_dangerous_wiring.go), because a switch read
// on every command would let anything running inside the process turn it on —
// the prompt-injection escalation path a Python precedent in this project's own
// analysis already named. This file only answers the question; the freeze and
// the announcement live on the consumer side.

import (
	"fmt"
	"os"
	"strings"
)

const (
	// AllowDangerousEnv is the environment channel of the escape. It is the ONE
	// spelling every layer quotes (the settings-file catalog, ApplyEnv, this
	// reader, and the guards' refusal sentences) — Rule 13/14.
	AllowDangerousEnv = "GOPI_ALLOW_DANGEROUS"
	// AllowDangerousSettingsKey is the settings.json key of the same knob.
	AllowDangerousSettingsKey = "allow_dangerous"
	// AllowDangerousFlagName is its CLI flag, without the leading dashes (the
	// spelling `config.FlagOverrides` parses and the settings catalog carries).
	AllowDangerousFlagName = "allow-dangerous"
)

// ResolveAllowDangerous answers "is the operator's escape open?" plus the
// CHANNEL that decided, which is "" when the escape is closed.
//
// ORDER (highest first), and why each arm is where it is:
//
//  1. the environment — because `ApplyEnv` publishes BOTH higher channels into
//     it (`--allow-dangerous` force-writes it; a settings `true` fills it when
//     the operator has not exported one), and an operator's own export is the
//     launch channel the guards honoured before this file existed. A value that
//     is present but falsey ("off", "0", "false" — `ApplyEnv` writes "off" for an
//     explicit `--allow-dangerous=false`) therefore CLOSES the escape, which is
//     what that flag says;
//  2. the settings document itself — for the faces that never ran the run-path
//     resolution (`gopi worker` exits from the dispatch chain before
//     `resolveRunConfig`), so the file's own key is honoured where no
//     publication happened. This is the same reader the `command_guard` block
//     uses (`FromSettingsFile` + `ResolveSettingsPath`), so one broken document
//     is answered identically by both.
//
// A FALSEY OR ABSENT ANSWER IS THE SAFE ONE: nothing here can open a guard by
// accident, and an unreadable settings document reports once and leaves the
// chain exactly as it is (the conservative arm, Rule 15 — announced, never
// silent).
func ResolveAllowDangerous() (open bool, source string) {
	if v := strings.TrimSpace(os.Getenv(AllowDangerousEnv)); v != "" {
		// A value that is PRESENT but falsey CLOSES the escape: that is what an
		// explicit `--allow-dangerous=false` publishes (ApplyEnv writes the
		// canonical "off"), and a non-empty check would read it as ENABLED — the
		// regression this package has already paid for twice (see EnvBool).
		if !EnvBool(AllowDangerousEnv) {
			return false, ""
		}
		return true, AllowDangerousEnv
	}
	path := ResolveSettingsPath()
	cfg, err := FromSettingsFile(path)
	if err != nil {
		commandGuardReport(fmt.Sprintf("config: %s unreadable (%v) — %s stays CLOSED (the guard chain is "+
			"unchanged)\n", path, err, AllowDangerousSettingsKey))
		return false, ""
	}
	if cfg != nil && cfg.AllowDangerous {
		return true, AllowDangerousSettingsKey
	}
	return false, ""
}
