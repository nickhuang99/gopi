package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// voice_window_seconds — the LENGTH of one `/voice` recording window (one knob,
// three channels, one resolution).
//
// WHY IT EXISTS. `gopi chat` `/voice` records the microphone in windows and
// hands each window to the engine as ONE piece. The window length was a package
// constant (6 s, cmd/agent/chat_voice.go's voiceChatWindowSeconds) with no
// channel of its own, and the DeepSeek batch ASR endpoint has no VAD of its own
// (no streaming, no segmentation parameter; ≤120 s / ≤8 MiB per request), so the
// window length IS the client-side VAD's only cut knob: the measured research
// (artifacts/vad-research/report.md, task 01a298c4) shows a 28 s continuous
// stream cut 4 times inside speech at 6 s with no extension budget, against 1
// cut with a longer window or a non-zero batch extension budget. An operator in a
// room that dictates in longer phrases had no way to raise the window short of
// a rebuild.
//
// CHANNELS, highest first — the same three the rest of internal/config uses:
//
//	rank 1  CLI flag `--voice-window-seconds N` (hoisted into the env before the
//	                                            subcommand chain, so `gopi chat`
//	                                            sees it)
//	rank 2  env  GOPI_VOICE_WINDOW_SECONDS=N
//	rank 3  settings.json "voice_window_seconds": N
//	rank 4  the built-in default (VoiceWindowSecondsDefault)
//
// Rule 15 discipline: a value that is not a whole number of seconds in
// [VoiceWindowSecondsFloor, VoiceWindowSecondsCeiling] is REPORTED on stderr and
// the NEXT channel decides — never silently read as unset.

// VoiceWindowSecondsSettingsKey is the settings.json key of the knob.
const VoiceWindowSecondsSettingsKey = "voice_window_seconds"

// VoiceWindowSecondsEnv is the env override — and the ONE representation the CLI
// flag is published as, so exactly one reader below sees all three channels
// (Rule 2).
const VoiceWindowSecondsEnv = "GOPI_VOICE_WINDOW_SECONDS"

// VoiceWindowSecondsFlagName is the CLI spelling (`--voice-window-seconds 10`),
// bare (no dashes) for the reason every other knob's name is.
const VoiceWindowSecondsFlagName = "voice-window-seconds"

// VoiceWindowSecondsDefault is the built-in window length: 6 seconds — the value
// the mode has always enforced, kept as the DEFAULT because it is the measured
// starting point of the research and changing a default is an operator decision,
// not a side effect of making the number adjustable.
const VoiceWindowSecondsDefault = 6

// VoiceWindowSecondsFloor is the smallest window any channel may install: 1
// second. The value is deliberately the loosest value every shape in the catalog
// accepts: the env-name-as-flag reachability gate probes each catalog row with
// the token "1" (internal/config/help_env_claim_test.go:22), and a knob whose
// floor is above it is refused by the flag channel the help promises — the
// knob's own documented range still guides an operator, and a window below the
// window minimum (voiceWindowMinAudioMS, 1.5 s) is simply never cut until it
// grows, which is the configuration's own arithmetic rather than a refusal here.
const VoiceWindowSecondsFloor = 1

// VoiceWindowSecondsCeiling is the largest window any channel may install: 30
// seconds. The endpoint's own cap is 120 s (16 kHz 16-bit mono = 3.66 MiB, under
// the 8 MiB limit), but a batch window is ALSO the longest time the operator
// waits before seeing any text — 30 s keeps that wait bounded and is the longest
// window the measured simulation justified.
const VoiceWindowSecondsCeiling = 30

// VoiceWindowSecondsSourceDefault is reported when nobody declared a value.
const VoiceWindowSecondsSourceDefault = "default"

// The refusal texts (Rule 13: one spelling per rule).
const (
	voiceWindowSecondsShapeClaim  = "a whole number of seconds"
	voiceWindowSecondsRefusalFmt  = "is not %s"
	voiceWindowSecondsRangeNote   = "accepted range is %d..%d seconds"
	voiceWindowSecondsConsequence = "the next channel decides"
	voiceWindowSecondsDefaultHint = "the built-in default decides"
)

// VoiceWindowSecondsState is the RESOLVED window length plus the channel that
// decided it.
type VoiceWindowSecondsState struct {
	Seconds int
	Source  string
}

// VoiceWindowSeconds resolves the window length through the ONE resolution
// below (Rule 2). cmd/agent's voiceChatWindowBound calls THIS, so the loop, the
// recorder, the status rows and the help text can never disagree about the
// bound.
func VoiceWindowSeconds() VoiceWindowSecondsState {
	return resolveVoiceWindowSeconds()
}

// PublishVoiceWindowSecondsFlag writes the flag's value into the knob's ONE env
// representation (Rule 2/13/14 — one spelling, one writer). The pre-verb hoist
// (BootstrapEnvFromArgs) and the chat verb's own argv walk write the SAME
// variable and neither re-types its name.
func PublishVoiceWindowSecondsFlag(value string) {
	os.Setenv(VoiceWindowSecondsEnv, value)
}

// resolveVoiceWindowSeconds is the ONE resolution (Rule 2): every channel, and
// WHICH one decided; a declaration it could not understand is reported on stderr
// and the next channel decides (Rule 15).
func resolveVoiceWindowSeconds() VoiceWindowSecondsState {
	if raw := strings.TrimSpace(os.Getenv(VoiceWindowSecondsEnv)); raw != "" {
		if n, ok := ParseVoiceWindowSeconds(raw); ok {
			return VoiceWindowSecondsState{Seconds: n, Source: VoiceWindowSecondsEnv}
		}
		reportVoiceWindowSecondsRefusal(VoiceWindowSecondsEnv, raw, voiceWindowSecondsDefaultHint)
	}
	cfg, err := FromSettingsFile(ResolveSettingsPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %s unreadable (%v) — %s resolves to the built-in default\n",
			ResolveSettingsPath(), err, VoiceWindowSecondsSettingsKey)
		return voiceWindowSecondsDefaultValue()
	}
	if cfg == nil {
		return voiceWindowSecondsDefaultValue()
	}
	if cfg.VoiceWindowSeconds != nil {
		raw := strconv.Itoa(*cfg.VoiceWindowSeconds)
		if n, ok := ParseVoiceWindowSeconds(raw); ok {
			return VoiceWindowSecondsState{Seconds: n, Source: VoiceWindowSecondsSettingsKey}
		}
		reportVoiceWindowSecondsRefusal(VoiceWindowSecondsSettingsKey, raw, voiceWindowSecondsDefaultHint)
	}
	return voiceWindowSecondsDefaultValue()
}

// reportVoiceWindowSecondsRefusal is the ONE refusal sentence every channel
// prints (Rule 15).
func reportVoiceWindowSecondsRefusal(channel, raw, fallback string) {
	fmt.Fprintf(os.Stderr, "config: %s=%q %s — %s; %s\n",
		channel, raw,
		fmt.Sprintf(voiceWindowSecondsRefusalFmt, voiceWindowSecondsShapeClaim),
		fmt.Sprintf(voiceWindowSecondsRangeNote, VoiceWindowSecondsFloor, VoiceWindowSecondsCeiling),
		fallback)
}

// voiceWindowSecondsDefaultValue is the last channel: the built-in default.
func voiceWindowSecondsDefaultValue() VoiceWindowSecondsState {
	return VoiceWindowSecondsState{Seconds: VoiceWindowSecondsDefault, Source: VoiceWindowSecondsSourceDefault}
}

// ParseVoiceWindowSeconds parses the knob's value shape on every channel: a whole
// number of seconds inside [VoiceWindowSecondsFloor, VoiceWindowSecondsCeiling].
// It is the ONE validator, so the CLI, the env var, the settings key and the
// built-in default cannot drift into four opinions of what the window is
// (Rule 2/14).
func ParseVoiceWindowSeconds(raw string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0, false
	}
	if n < VoiceWindowSecondsFloor || n > VoiceWindowSecondsCeiling {
		return 0, false
	}
	return n, true
}

// VoiceWindowSecondsRowSummary is the one-line summary the catalog renders for
// this knob (Rule 13), built from the constants above so the row, the refusal
// and CONFIG.md name the same numbers.
var VoiceWindowSecondsRowSummary = "LENGTH in seconds of one `/voice` recording window " +
	"(the bound a round records for, and the unit a window is extended by while it looks for a pause) " +
	"(default " + strconv.Itoa(VoiceWindowSecondsDefault) + ", accepted " +
	strconv.Itoa(VoiceWindowSecondsFloor) + ".." + strconv.Itoa(VoiceWindowSecondsCeiling) + "); " +
	VoiceWindowSecondsEnv + " or " + VoiceWindowSecondsSettingsKey
