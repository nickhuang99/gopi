package main

// voice_vad_knobs_usage.go — the `gopi chat -h` sections for the two `/voice` VAD
// knobs (the recording window length and the batch extension budget), built from
// the knobs' own names and numbers (Rule 1b/13/14) instead of typing them again.
//
// WHY THEY ARE ON THIS PAGE. `/voice` on a batch engine (deepseek) records a
// window, hands it to the engine and cuts at the bound — the window length is the
// client-side VAD's only cut knob, and the extension budget decides whether a
// window may wait past its bound for a pause. An operator whose recording cuts
// inside speech needs to see both numbers and both channels without reading
// source.

import (
	"strconv"

	"github.com/nickhuang99/gopi/internal/config"
)

// voiceWindowSecondsUsage is the /voice window-length section.
var voiceWindowSecondsUsage = `--` + config.VoiceWindowSecondsFlagName + ` SEC
                   LENGTH of one /voice recording window
                   (default ` + strconv.Itoa(config.VoiceWindowSecondsDefault) + `, accepted ` +
	strconv.Itoa(config.VoiceWindowSecondsFloor) + `..` + strconv.Itoa(config.VoiceWindowSecondsCeiling) + `).
                   Channels, ordinary precedence: this flag >
                   ` + config.VoiceWindowSecondsEnv + ` >
                   settings "` + config.VoiceWindowSecondsSettingsKey + `" >
                   the default; an unusable value is reported and the next
                   channel decides.

`

// voiceBatchMaxExtensionsUsage is the batch-engine extension-budget section.
var voiceBatchMaxExtensionsUsage = `--` + config.VoiceBatchMaxExtensionsFlagName + ` N
                   EXTENSION BUDGET of a batch engine's /voice window: how
                   many more window bounds a window may wait for a pause
                   before it is cut at its bound and reported as a split
                   (default ` + strconv.Itoa(config.VoiceBatchMaxExtensionsDefault) + `, accepted ` +
	strconv.Itoa(config.VoiceBatchMaxExtensionsFloor) + `..` + strconv.Itoa(config.VoiceBatchMaxExtensionsCeiling) + `).
                   Channels, ordinary precedence: this flag >
                   ` + config.VoiceBatchMaxExtensionsEnv + ` >
                   settings "` + config.VoiceBatchMaxExtensionsSettingsKey + `" >
                   the default; an unusable value is reported and the next
                   channel decides.

`
