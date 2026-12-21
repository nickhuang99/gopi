package main

// chat_tts_max_seconds_usage.go — the `gopi chat -h` section for the /tts
// playback-timeout CEILING, kept beside the geometry and turns sections rather
// than inline in the usage string, and BUILT from the knob's own names (the
// flag, the env var, the settings key, the numbers) instead of typing them
// again (Rule 1b/13/14).
//
// WHY IT IS ON THIS PAGE. `/tts` speaks the final reply on a DeepSeek model by
// default; the playback timeout is DERIVED from the audio's own length (1.2× +
// margin) and this knob clamps it. An operator whose audio is longer than the
// ceiling allows needs to see the number the ceiling holds, without reading
// source.

import (
	"strconv"

	"github.com/nickhuang99/gopi/internal/config"
)

// chatTtsMaxSecondsUsage is that section. It states the number, what the
// derived allowance is, and the three channels in their ordinary precedence.
var chatTtsMaxSecondsUsage = `--` + config.ChatTtsMaxSecondsFlagName + ` SEC
                   CEILING on one /tts reply's PLAYBACK timeout. The playback
                   timeout is derived from the audio's own length (1.2× + a
                   fixed margin) and clamped to this (default ` + strconv.Itoa(config.ChatTtsMaxSecondsDefault) + `,
                   accepted ` + strconv.Itoa(config.ChatTtsMaxSecondsFloor) + `..` + strconv.Itoa(config.ChatTtsMaxSecondsCeiling) + `). Synthesis keeps its own
                   60 s bound; this limits playback only. Channels, ordinary
                   precedence: this flag > ` + config.ChatTtsMaxSecondsEnv + ` >
                   settings "` + config.ChatTtsMaxSecondsSettingsKey + `" > the default; an unusable value
                   is reported and the next channel decides.

`
