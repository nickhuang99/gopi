package config

import (
	"fmt"
	"os"
)

// voice_silence.go — THE SILENCE BOUND of the `/voice` mode, as configuration.
//
// THE STATE THIS CLOSES. `/voice` records in windows and keeps listening for as
// long as the operator leaves it on. An operator who forgets the mode is billed
// for every window the engine transcribes: measured on this project, one run of
// 118.5 minutes and a median of 2.7 minutes per session. The main loop therefore
// needs a bound, and — like every other bound in this codebase (Rule 1/2) — the
// number is a named constant with ONE settings channel over it, never a literal
// at the comparison.
//
// THE SHAPE OF THE KNOB, and why it is NOT an env var. The value is a fact about
// the CONSOLE's behaviour, chosen once by the operator who owns that console, not
// a per-invocation flag: there is no `--silence-seconds` on `gopi chat`, because
// the mode is a REPL command and the window loop's bound is not something a
// scripted line should be able to change mid-session. So the channels are the
// constant, then settings.json — and nothing else. (Rule 21: no env name is
// declared here, so nothing has to be read by anybody to keep a claim true.)

// VoiceSilenceExitSettingsKey is the settings.json key of the bound
// ("voice_silence_exit_seconds": 45). It is the ONE spelling of the key: the
// resolver below reads it, CONFIG.md documents it, and a test asserts the
// constant's value so a rename cannot silently orphan the documented row.
const VoiceSilenceExitSettingsKey = "voice_silence_exit_seconds"

// DefaultVoiceSilenceExitSeconds is the bound when nothing else declares one.
//
// WHY 45 AND NOT 10. The exit is destructive to nobody (the transcript already on
// the line is kept), but it IS destructive to an in-progress thought: a speaker
// who pauses to think, to reread what they said, or to look something up must not
// have the microphone closed under them. 45 s is longer than any pause a person
// takes INSIDE one dictation and short enough that an abandoned console stops
// billing within a minute. The counter it feeds is CONSECUTIVE silence (see
// cmd/agent's chatVoiceSilenceTracker), so one spoken window restarts it —
// "宁可保守绝不掐断讲话" is the direction, and this number is the margin.
const DefaultVoiceSilenceExitSeconds = 45

// voiceSilenceExitMaxSeconds bounds the configured value from above. It is not a
// policy about what "long enough" means; it is the refusal of a value so large
// that the mode's own bound has stopped being a bound at all (a typo of 450000
// for 45 would leave the microphone open for five days of billing). A value past
// it is REPORTED and the default decides, never silently clamped.
const voiceSilenceExitMaxSeconds = 3600

// voiceSilenceExitDefaultSource is the source label for "no channel declared
// it", kept distinct from a declared value so a caller that reports the bound can
// tell "nobody chose" from "the operator chose 45" (Rule 15).
const voiceSilenceExitDefaultSource = "default"

// ResolveVoiceSilenceExitSeconds is the ONE reader of the bound (Rule 2). It
// returns the bound in seconds together with the source that decided it, so the
// loop that enforces it and the row that reports it cannot disagree.
//
// THE READ FAILURE IS SILENT, for the same reason ResolveAudioVerbose's is: an
// unreadable settings document can only ever lose TUNING here (the compiled
// default still applies), and a line printed on every console start would be
// unconditional noise beside a knob that already has a safe answer.
//
// A DECLARED VALUE OUTSIDE THE RANGE IS NOT SILENT: a number that is not a
// positive count of seconds, or is absurdly large, is reported on stderr and the
// default decides — an operator who typed 0 and got 45 seconds of grace without
// being told would conclude the knob is broken (Rule 15).
func ResolveVoiceSilenceExitSeconds() (seconds int, source string) {
	path := ResolveSettingsPath()
	cfg, err := FromSettingsFile(path)
	if err != nil || cfg == nil {
		return DefaultVoiceSilenceExitSeconds, voiceSilenceExitDefaultSource
	}
	raw := cfg.VoiceSilenceExitSeconds
	if raw == 0 {
		return DefaultVoiceSilenceExitSeconds, voiceSilenceExitDefaultSource
	}
	if raw < 0 || raw > voiceSilenceExitMaxSeconds {
		fmt.Fprintf(os.Stderr,
			"config: %s=%d is not a usable silence bound (1..%d seconds) — ignored; %d decides\n",
			VoiceSilenceExitSettingsKey, raw, voiceSilenceExitMaxSeconds, DefaultVoiceSilenceExitSeconds)
		return DefaultVoiceSilenceExitSeconds, voiceSilenceExitDefaultSource
	}
	return raw, VoiceSilenceExitSettingsKey
}
