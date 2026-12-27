package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// voice_batch_max_extensions — the EXTENSION BUDGET of a BATCH engine's `/voice`
// window (one knob, three channels, one resolution).
//
// WHY IT EXISTS. A window that reaches its bound without a qualifying pause is
// EXTENDED by one more bound while it looks for a boundary that does not split a
// word. The streaming channels (interim text) keep the long budget
// (voiceWindowMaxExtensions, 8); a BATCH engine — deepseek, recording, local, an
// engine that produces no interim text — had a package constant of 0, so
// continuous speech was cut AT the bound and reported as a split every window
// (measured: 4 cuts inside speech over a 28 s stream). The research measured
// that ONE extra bound cuts that to 1, at the price of the first text arriving
// up to (1+budget)×bound seconds in. The default stays 0 — the conservative
// starting point the operator already has — and this knob is the channel to
// change it per run, per host or per project.
//
// CHANNELS, highest first:
//
//	rank 1  CLI flag `--voice-batch-max-extensions N` (hoisted into the env
//	                                                  before the subcommand chain)
//	rank 2  env  GOPI_VOICE_BATCH_MAX_EXTENSIONS=N
//	rank 3  settings.json "voice_batch_max_extensions": N
//	rank 4  the built-in default (VoiceBatchMaxExtensionsDefault)
//
// Rule 15 discipline: a value that is not a whole number in
// [VoiceBatchMaxExtensionsFloor, VoiceBatchMaxExtensionsCeiling] is REPORTED on
// stderr and the NEXT channel decides — never silently read as unset.

// VoiceBatchMaxExtensionsSettingsKey is the settings.json key of the knob.
const VoiceBatchMaxExtensionsSettingsKey = "voice_batch_max_extensions"

// VoiceBatchMaxExtensionsEnv is the env override — and the ONE representation the
// CLI flag is published as (Rule 2).
const VoiceBatchMaxExtensionsEnv = "GOPI_VOICE_BATCH_MAX_EXTENSIONS"

// VoiceBatchMaxExtensionsFlagName is the CLI spelling
// (`--voice-batch-max-extensions 1`), bare for the reason every other knob's
// name is.
const VoiceBatchMaxExtensionsFlagName = "voice-batch-max-extensions"

// VoiceBatchMaxExtensionsDefault is the built-in batch budget: 0 — the window is
// cut at its bound and transcribed, so a batch engine never sits on audio it has
// not sent. The measured cost of 0 is the split inside speech; the conservative
// direction is the latency bound, so 0 stays the default.
const VoiceBatchMaxExtensionsDefault = 0

// VoiceBatchMaxExtensionsFloor is the smallest budget any channel may install: 0
// (cut at the bound — today's behaviour). ">= floor" is the whole rule; a
// negative value is not a budget.
const VoiceBatchMaxExtensionsFloor = 0

// VoiceBatchMaxExtensionsCeiling is the largest budget any channel may install:
// 10. Past it a window holds (1+10)×bound = 66 s on a 6 s bound, and the wait
// before the first text is no longer a bound the operator can sit through.
const VoiceBatchMaxExtensionsCeiling = 10

// VoiceBatchMaxExtensionsSourceDefault is reported when nobody declared a value.
const VoiceBatchMaxExtensionsSourceDefault = "default"

// The refusal texts (Rule 13: one spelling per rule).
const (
	voiceBatchMaxExtensionsShapeClaim  = "a whole number of extensions"
	voiceBatchMaxExtensionsRefusalFmt  = "is not %s"
	voiceBatchMaxExtensionsRangeNote   = "accepted range is %d..%d"
	voiceBatchMaxExtensionsConsequence = "the next channel decides"
	voiceBatchMaxExtensionsDefaultHint = "the built-in default decides"
)

// VoiceBatchMaxExtensionsState is the RESOLVED budget plus the channel that
// decided it.
type VoiceBatchMaxExtensionsState struct {
	Extensions int
	Source     string
}

// VoiceBatchMaxExtensions resolves the batch extension budget through the ONE
// resolution below (Rule 2). cmd/agent's voiceWindowMaxExtensionsForEngine calls
// THIS, so the recorder, the schedule and the warning table can never disagree.
func VoiceBatchMaxExtensions() VoiceBatchMaxExtensionsState {
	return resolveVoiceBatchMaxExtensions()
}

// PublishVoiceBatchMaxExtensionsFlag writes the flag's value into the knob's ONE
// env representation (Rule 2/13/14).
func PublishVoiceBatchMaxExtensionsFlag(value string) {
	os.Setenv(VoiceBatchMaxExtensionsEnv, value)
}

// resolveVoiceBatchMaxExtensions is the ONE resolution (Rule 2).
func resolveVoiceBatchMaxExtensions() VoiceBatchMaxExtensionsState {
	if raw := strings.TrimSpace(os.Getenv(VoiceBatchMaxExtensionsEnv)); raw != "" {
		if n, ok := ParseVoiceBatchMaxExtensions(raw); ok {
			return VoiceBatchMaxExtensionsState{Extensions: n, Source: VoiceBatchMaxExtensionsEnv}
		}
		reportVoiceBatchMaxExtensionsRefusal(VoiceBatchMaxExtensionsEnv, raw, voiceBatchMaxExtensionsDefaultHint)
	}
	cfg, err := FromSettingsFile(ResolveSettingsPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %s unreadable (%v) — %s resolves to the built-in default\n",
			ResolveSettingsPath(), err, VoiceBatchMaxExtensionsSettingsKey)
		return voiceBatchMaxExtensionsDefaultValue()
	}
	if cfg == nil {
		return voiceBatchMaxExtensionsDefaultValue()
	}
	if cfg.VoiceBatchMaxExtensions != nil {
		raw := strconv.Itoa(*cfg.VoiceBatchMaxExtensions)
		if n, ok := ParseVoiceBatchMaxExtensions(raw); ok {
			return VoiceBatchMaxExtensionsState{Extensions: n, Source: VoiceBatchMaxExtensionsSettingsKey}
		}
		reportVoiceBatchMaxExtensionsRefusal(VoiceBatchMaxExtensionsSettingsKey, raw, voiceBatchMaxExtensionsDefaultHint)
	}
	return voiceBatchMaxExtensionsDefaultValue()
}

// reportVoiceBatchMaxExtensionsRefusal is the ONE refusal sentence every channel
// prints (Rule 15).
func reportVoiceBatchMaxExtensionsRefusal(channel, raw, fallback string) {
	fmt.Fprintf(os.Stderr, "config: %s=%q %s — %s; %s\n",
		channel, raw,
		fmt.Sprintf(voiceBatchMaxExtensionsRefusalFmt, voiceBatchMaxExtensionsShapeClaim),
		fmt.Sprintf(voiceBatchMaxExtensionsRangeNote, VoiceBatchMaxExtensionsFloor, VoiceBatchMaxExtensionsCeiling),
		fallback)
}

// voiceBatchMaxExtensionsDefaultValue is the last channel: the built-in default.
func voiceBatchMaxExtensionsDefaultValue() VoiceBatchMaxExtensionsState {
	return VoiceBatchMaxExtensionsState{
		Extensions: VoiceBatchMaxExtensionsDefault,
		Source:     VoiceBatchMaxExtensionsSourceDefault,
	}
}

// ParseVoiceBatchMaxExtensions parses the knob's value shape on every channel: a
// whole number inside [VoiceBatchMaxExtensionsFloor,
// VoiceBatchMaxExtensionsCeiling]. It is the ONE validator (Rule 2/14).
func ParseVoiceBatchMaxExtensions(raw string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0, false
	}
	if n < VoiceBatchMaxExtensionsFloor || n > VoiceBatchMaxExtensionsCeiling {
		return 0, false
	}
	return n, true
}

// VoiceBatchMaxExtensionsRowSummary is the one-line summary the catalog renders
// for this knob (Rule 13), built from the constants above.
var VoiceBatchMaxExtensionsRowSummary = "EXTENSION BUDGET of a batch engine's `/voice` window: how many " +
	"more window bounds a window may wait for a qualifying pause before it is cut at its bound and reported as a " +
	"split (default " + strconv.Itoa(VoiceBatchMaxExtensionsDefault) + ", accepted " +
	strconv.Itoa(VoiceBatchMaxExtensionsFloor) + ".." + strconv.Itoa(VoiceBatchMaxExtensionsCeiling) + "); " +
	VoiceBatchMaxExtensionsEnv + " or " + VoiceBatchMaxExtensionsSettingsKey
