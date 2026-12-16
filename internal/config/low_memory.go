package config

import (
	"fmt"
	"os"
	"strings"
)

// low_memory — the RUNTIME LOW-MEMORY MODE switch (one knob, three channels:
// --low-memory / GOPI_LOW_MEMORY / settings "low_memory").
//
// WHY THIS KNOB EXISTS (measured 2026-12-16 on a 957 MiB, no-swap host): a
// default `gopi chat --once --prompt "回复OK" --tools` sits at ~259 MB RSS and
// `gopi memory search 测试` at ~185 MB, almost all of it two lazily-loaded
// embedded tables — internal/cjkseg (go-ego/gse, +160 MB) and internal/tokenizer
// (+35 MB) — and the default-on typing-time memory prefetch is what reaches
// the first one on any Chinese turn. On a small host the kernel's OOM killer
// picks the biggest process; the switch below is the OPT-IN posture that keeps
// the process small. DEFAULT OFF: with the knob off the process behaves
// byte-for-byte as before (no GC change, no memory limit, no cache_size
// change, no segmenter skip).
//
// THE CHANNELS AND THEIR PRECEDENCE (Rule 2: ONE resolution):
//
//	--low-memory[=on|off]  (hoisted into GOPI_LOW_MEMORY by BootstrapEnvFromArgs,
//	                        so `gopi --low-memory chat …` and the subcommand
//	                        chain both see it)
//	  > GOPI_LOW_MEMORY (truthy/falsey vocabulary, an unusable value is reported
//	                     on stderr and the next channel decides — Rule 15)
//	  > settings.json "low_memory"
//	  > the built-in default: OFF
//
// The settings channel is a POINTER (the MemoryPrefetch precedent): nil means
// the file did not mention the key and the default answers; non-nil means the
// file DECLARED a value, in either direction.
const (
	// LowMemorySettingsKey is the settings.json key ("low_memory": true).
	LowMemorySettingsKey = "low_memory"

	// LowMemoryEnv is the env override (GOPI_LOW_MEMORY=1/0/on/off …), written
	// by the flag hoist so the flag and an export are ONE channel.
	LowMemoryEnv = "GOPI_LOW_MEMORY"

	// LowMemoryFlagName is the top-level CLI spelling (`--low-memory`). Like
	// --memory-prefetch it has no value of its own on the subcommand surface;
	// BootstrapEnvFromArgs hoists it into LowMemoryEnv.
	LowMemoryFlagName = "low-memory"
)

// lowMemoryDefault is the switch's value when no channel declares it: OFF.
// Named (Rule 1) because the default IS the contract — default behaviour must
// stay untouched.
const lowMemoryDefault = false

// LowMemory reports whether low-memory mode is ON (Rule 2: the ONE reader).
func LowMemory() bool {
	on, _ := LowMemorySource()
	return on
}

// LowMemorySource names the channel that decided the switch, for a surface
// that must report it (`gopi config show`, the chat startup line).
func LowMemorySource() (bool, string) { return resolveLowMemory() }

// lowMemoryEnvOverrideTurnedOff is the sentinel a flag hoist uses when the
// operator wrote `--low-memory=off`: it is a DECLARATION that outranks the
// operator's export, and it is a boolean spelling the resolver understands.
func resolveLowMemory() (on bool, source string) {
	if raw := strings.TrimSpace(os.Getenv(LowMemoryEnv)); raw != "" {
		if IsTrueValue(raw) {
			return true, LowMemoryEnv
		}
		if IsFalseValue(raw) {
			return false, LowMemoryEnv
		}
		fmt.Fprintf(os.Stderr, "config: %s=%q is not a recognised boolean (%s/off) — ignored; %s decides\n",
			LowMemoryEnv, raw, EnvBoolOn, LowMemorySettingsKey)
	}
	cfg, err := FromSettingsFile(ResolveSettingsPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %s unreadable (%v) — %s resolves to its built-in default (off)\n",
			ResolveSettingsPath(), err, LowMemorySettingsKey)
		return lowMemoryDefault, "default"
	}
	if cfg != nil && cfg.LowMemory != nil {
		return *cfg.LowMemory, LowMemorySettingsKey
	}
	return lowMemoryDefault, "default"
}
