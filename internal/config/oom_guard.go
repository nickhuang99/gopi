package config

import (
	"fmt"
	"os"
	"strings"
)

// oom_guard — the chat-startup OOM-killer protection switch (three channels:
// --oom-guard / GOPI_OOM_GUARD / settings "oom_guard"). DEFAULT OFF.
//
// Assessed 2026-12-16 against the OOM-killer behaviour measured on the 957 MiB
// host: the kernel picks a victim by /proc/<pid>/oom_score (which derives from
// oom_score_adj and the process's RSS). A process may LOWER its oom_score_adj
// (become less likely to be killed) only with CAP_SYS_RESOURCE / root; any
// process may RAISE it (become more likely to be killed) — that asymmetry is
// why the conservative implementation in cmd/agent/oom_guard.go asks for a
// negative value only when privileged and otherwise writes a positive one, and
// never treats a refusal as an error (the guard is a preference, not a gate: it
// must never block startup). The switch is default OFF so default behaviour of
// `gopi chat` is byte-identical.
const (
	// OOMGuardSettingsKey is the settings.json key ("oom_guard": true).
	OOMGuardSettingsKey = "oom_guard"

	// OOMGuardEnv is the env override (GOPI_OOM_GUARD=1/0/on/off …).
	OOMGuardEnv = "GOPI_OOM_GUARD"

	// OOMGuardFlagName is the top-level CLI spelling (`--oom-guard`).
	OOMGuardFlagName = "oom-guard"
)

// oomGuardDefault is the switch's value when no channel declares it: OFF.
const oomGuardDefault = false

// OOMGuard reports whether the chat-startup oom_score_adj protection is ON
// (Rule 2: the ONE reader).
func OOMGuard() bool {
	on, _ := OOMGuardSource()
	return on
}

// OOMGuardSource names the channel that decided the switch.
func OOMGuardSource() (bool, string) { return resolveOOMGuard() }

func resolveOOMGuard() (on bool, source string) {
	if raw := strings.TrimSpace(os.Getenv(OOMGuardEnv)); raw != "" {
		if IsTrueValue(raw) {
			return true, OOMGuardEnv
		}
		if IsFalseValue(raw) {
			return false, OOMGuardEnv
		}
		fmt.Fprintf(os.Stderr, "config: %s=%q is not a recognised boolean (%s/off) — ignored; %s decides\n",
			OOMGuardEnv, raw, EnvBoolOn, OOMGuardSettingsKey)
	}
	cfg, err := FromSettingsFile(ResolveSettingsPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %s unreadable (%v) — %s resolves to its built-in default (off)\n",
			ResolveSettingsPath(), err, OOMGuardSettingsKey)
		return oomGuardDefault, "default"
	}
	if cfg != nil && cfg.OOMGuard != nil {
		return *cfg.OOMGuard, OOMGuardSettingsKey
	}
	return oomGuardDefault, "default"
}
