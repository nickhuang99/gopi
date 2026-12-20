package config

import (
	"fmt"
	"os"
	"strings"
)

// chat_tts — whether `gopi chat` speaks the model's final reply aloud through
// the DeepSeek TTS endpoint by DEFAULT (one knob, env + settings channels; the
// chat verb's `--no-tts` flag and the in-session `/tts off` decide a single
// run). Only a DeepSeek model speaks: a non-DeepSeek model stays OFF and
// prints no refusal line.
//
// WHY IT EXISTS: `/tts` used to start OFF and had to be turned on each
// session. The operator's ruling flips the default for DeepSeek models: ON,
// with an explicit `--no-tts` escape hatch on the verb, `/tts off` in session,
// and a settings key / env var to turn it off for good. Turning a default ON
// means "absent" and "declared false" are two different answers, so the
// settings channel is a POINTER (Config.ChatTts, the ChatTools precedent):
// nil = nobody asked, the built-in default (ON) answers; non-nil = the file
// declared it, in BOTH directions.
//
// PRECEDENCE: `--no-tts` on the chat command line (per run, applied by
// cmd/agent) > GOPI_CHAT_TTS > settings.json "chat_tts" > built-in ON.
// Rule 2: this is the ONE resolution.

// ChatTtsSettingsKey is the settings.json key ("chat_tts": false).
const ChatTtsSettingsKey = "chat_tts"

// ChatTtsEnv is the env override of the same knob (GOPI_CHAT_TTS=0/off…).
const ChatTtsEnv = "GOPI_CHAT_TTS"

// chatTtsDefault is the switch's value when neither channel declares it:
// ON — a DeepSeek model speaks its final reply unless an operator says
// otherwise.
const chatTtsDefault = true

// ChatTtsDefaultClaim is the ONE wording of the default the help surfaces
// print (Rule 1b/13/14).
const ChatTtsDefaultClaim = "default ON"

// ChatTtsNotDeclared is the source label for "no channel mentions the knob",
// kept distinct from a declared OFF (Rule 15).
const ChatTtsNotDeclared = "not declared"

// chatTtsNotDeclared is the unexported alias used inside this file.
const chatTtsNotDeclared = ChatTtsNotDeclared

// ChatTtsEnabled reports whether `gopi chat` defaults to speaking replies (on
// a DeepSeek model), plus the channel that decided. Resolution: GOPI_CHAT_TTS
// > settings "chat_tts" > built-in ON. An unusable env value is reported and
// the settings channel decides (Rule 15).
func ChatTtsEnabled() (bool, string) { return resolveChatTts() }

func resolveChatTts() (enabled bool, source string) {
	if raw := strings.TrimSpace(os.Getenv(ChatTtsEnv)); raw != "" {
		if IsTrueValue(raw) {
			return true, ChatTtsEnv
		}
		if IsFalseValue(raw) {
			return false, ChatTtsEnv
		}
		fmt.Fprintf(os.Stderr, "config: %s=%q is not a recognised boolean (%s/off) — ignored; %s decides\n",
			ChatTtsEnv, raw, EnvBoolOn, ChatTtsSettingsKey)
	}
	cfg, err := FromSettingsFile(ResolveSettingsPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %s unreadable (%v) — %s resolves to its built-in %s\n",
			ResolveSettingsPath(), err, ChatTtsSettingsKey, ChatTtsDefaultClaim)
		return chatTtsDefault, chatTtsNotDeclared
	}
	if cfg != nil && cfg.ChatTts != nil {
		return *cfg.ChatTts, ChatTtsSettingsKey
	}
	return chatTtsDefault, chatTtsNotDeclared
}
