package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// chat_tts_max_seconds — the CEILING on one TTS PLAYBACK's timeout (one knob,
// three channels, one resolution).
//
// WHY IT EXISTS. `gopi chat` `/tts` speaks the turn's final reply through the
// DeepSeek TTS endpoint and then plays the synthesized WAV with the system
// player (aplay / paplay). The synthesis and the playback are TWO different
// waits — a synthesis is bounded by the endpoint, while a playback lasts as
// long as the audio does — and one 60 s bound over both killed every long reply
// (`tts player aplay: signal: killed`). The playback timeout is therefore
// DERIVED from the audio's own length (cmd/agent/chat_tts.go's
// chatTtsPlaybackTimeout) and this knob caps that derived allowance, so an
// operator can bound how long a single reply may occupy the speakers.
//
// CHANNELS, highest first — the same three the rest of internal/config uses:
//
//	rank 1  CLI flag `--chat-tts-max-seconds N` (hoisted into the env before the
//	                                            subcommand chain, so `gopi chat`
//	                                            sees it)
//	rank 2  env  GOPI_CHAT_TTS_MAX_SECONDS=N
//	rank 3  settings.json "chat_tts_max_seconds": N
//	rank 4  the built-in default (ChatTtsMaxSecondsDefault)
//
// Rule 15 discipline: a value that is not a positive whole number of seconds in
// [ChatTtsMaxSecondsFloor, ChatTtsMaxSecondsCeiling] is REPORTED on stderr and
// the NEXT channel decides — never silently read as unset.

// ChatTtsMaxSecondsSettingsKey is the settings.json key of the knob.
const ChatTtsMaxSecondsSettingsKey = "chat_tts_max_seconds"

// ChatTtsMaxSecondsEnv is the env override — and the ONE representation the CLI
// flag is published as, so exactly one reader below sees all three channels
// (Rule 2).
const ChatTtsMaxSecondsEnv = "GOPI_CHAT_TTS_MAX_SECONDS"

// ChatTtsMaxSecondsFlagName is the CLI spelling (`--chat-tts-max-seconds 600`),
// bare (no dashes), for the reason every other knob's name is.
const ChatTtsMaxSecondsFlagName = "chat-tts-max-seconds"

// ChatTtsMaxSecondsDefault is the built-in ceiling: 2400 seconds (40 minutes),
// enough for the longest audio the endpoint's text limit can produce (10000
// runes ≈ 32 min of audio at the measured 24000 Hz 16-bit mono rate, plus the
// derived playback margin) — and still far under the endpoint's 128 MB answer
// cap (~45 min of audio).
const ChatTtsMaxSecondsDefault = 2400

// ChatTtsMaxSecondsFloor is the smallest ceiling any channel may install: one
// second of playback.
const ChatTtsMaxSecondsFloor = 1

// ChatTtsMaxSecondsCeiling is the largest ceiling any channel may install (24
// hours) — beyond this a value is not a bound but an unbounded wait wearing a
// number.
const ChatTtsMaxSecondsCeiling = 86400

// ChatTtsMaxSecondsSourceDefault is reported when nobody declared a value.
const ChatTtsMaxSecondsSourceDefault = "default"

// The refusal texts (Rule 13: one spelling per rule).
const (
	chatTtsMaxSecondsShapeClaim  = "a whole number of seconds"
	chatTtsMaxSecondsRangeFmt    = "outside the accepted range %d..%d"
	chatTtsMaxSecondsRefusalFmt  = "is not %s"
	chatTtsMaxSecondsConsequence = "the next channel decides"
	chatTtsMaxSecondsDefaultHint = "the built-in default decides"
)

// ChatTtsMaxSecondsState is the RESOLVED ceiling plus the channel that decided.
type ChatTtsMaxSecondsState struct {
	Seconds int
	Source  string
}

// ChatTtsMaxSeconds resolves the playback-timeout ceiling through the ONE
// resolution below (Rule 2). cmd/agent's chatTtsPlaybackTimeout calls THIS, so
// the derived allowance and the operator's cap can never disagree.
func ChatTtsMaxSeconds() ChatTtsMaxSecondsState {
	return resolveChatTtsMaxSeconds()
}

// PublishChatTtsMaxSecondsFlag writes the flag's value into the knob's ONE env
// representation (Rule 2/13/14 — one spelling, one writer). The pre-verb hoist
// (BootstrapEnvFromArgs) and the chat verb's own argv walk write the SAME
// variable and neither re-types its name.
func PublishChatTtsMaxSecondsFlag(value string) {
	os.Setenv(ChatTtsMaxSecondsEnv, value)
}

// resolveChatTtsMaxSeconds is the ONE resolution (Rule 2): every channel, and
// WHICH one decided; a declaration it could not understand is reported on stderr
// and the next channel decides (Rule 15).
func resolveChatTtsMaxSeconds() ChatTtsMaxSecondsState {
	if raw := strings.TrimSpace(os.Getenv(ChatTtsMaxSecondsEnv)); raw != "" {
		if n, ok := ParseChatTtsMaxSeconds(raw); ok {
			return ChatTtsMaxSecondsState{Seconds: n, Source: ChatTtsMaxSecondsEnv}
		}
		reportChatTtsMaxSecondsRefusal(ChatTtsMaxSecondsEnv, raw, chatTtsMaxSecondsDefaultHint)
	}
	cfg, err := FromSettingsFile(ResolveSettingsPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %s unreadable (%v) — %s resolves to the built-in default\n",
			ResolveSettingsPath(), err, ChatTtsMaxSecondsSettingsKey)
		return chatTtsMaxSecondsDefaultValue()
	}
	if cfg == nil {
		return chatTtsMaxSecondsDefaultValue()
	}
	if cfg.ChatTtsMaxSeconds != nil {
		raw := strconv.Itoa(*cfg.ChatTtsMaxSeconds)
		if n, ok := ParseChatTtsMaxSeconds(raw); ok {
			return ChatTtsMaxSecondsState{Seconds: n, Source: ChatTtsMaxSecondsSettingsKey}
		}
		reportChatTtsMaxSecondsRefusal(ChatTtsMaxSecondsSettingsKey, raw, chatTtsMaxSecondsDefaultHint)
	}
	return chatTtsMaxSecondsDefaultValue()
}

// reportChatTtsMaxSecondsRefusal is the ONE refusal sentence every channel
// prints (Rule 15).
func reportChatTtsMaxSecondsRefusal(channel, raw, fallback string) {
	fmt.Fprintf(os.Stderr, "config: %s=%q %s — %s; %s\n",
		channel, raw,
		fmt.Sprintf(chatTtsMaxSecondsRefusalFmt, chatTtsMaxSecondsShapeClaim),
		chatTtsMaxSecondsConsequence, fallback)
}

// chatTtsMaxSecondsDefaultValue is the last channel: the built-in default.
func chatTtsMaxSecondsDefaultValue() ChatTtsMaxSecondsState {
	return ChatTtsMaxSecondsState{Seconds: ChatTtsMaxSecondsDefault, Source: ChatTtsMaxSecondsSourceDefault}
}

// ParseChatTtsMaxSeconds parses the knob's value shape on every channel: a whole
// number of seconds inside [ChatTtsMaxSecondsFloor, ChatTtsMaxSecondsCeiling].
// It is the ONE validator, so the CLI, the env var, the settings key and the
// built-in default cannot drift into four opinions of what the ceiling is
// (Rule 2/14).
func ParseChatTtsMaxSeconds(raw string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0, false
	}
	if n < ChatTtsMaxSecondsFloor || n > ChatTtsMaxSecondsCeiling {
		return 0, false
	}
	return n, true
}

// ChatTtsMaxSecondsRowSummary is the one-line summary the catalog renders for
// this knob (Rule 13), built from the constants above so the row, the refusal
// and CONFIG.md name the same numbers.
var ChatTtsMaxSecondsRowSummary = "CEILING in seconds on one /tts reply's PLAYBACK timeout " +
	"(the timeout is derived from the audio's own length, ~1.2x + margin, and clamped to this) " +
	"(default " + strconv.Itoa(ChatTtsMaxSecondsDefault) + ", accepted " +
	strconv.Itoa(ChatTtsMaxSecondsFloor) + ".." + strconv.Itoa(ChatTtsMaxSecondsCeiling) + "); " +
	ChatTtsMaxSecondsEnv + " or " + ChatTtsMaxSecondsSettingsKey
