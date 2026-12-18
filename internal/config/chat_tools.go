package config

import (
	"fmt"
	"os"
	"strings"
)

// chat_tools — whether `gopi chat` runs with the agent's toolset by DEFAULT
// (one knob, env + settings channels; the chat verb's own --tools/--no-tools
// flags decide a single invocation).
//
// WHY IT EXISTS: `gopi chat` used to default to plain conversational Q&A (no
// tools) and required `--tools` to opt in. The operator's ruling flips that
// default: tools are ON by default (opposite of Claude Code), with an explicit
// `--no-tools` escape hatch on the verb and a settings key to turn them off for
// good. Turning a default ON means "absent" and "declared false" are two
// different answers, so the settings channel is a POINTER (Config.ChatTools,
// the MemoryPrefetch precedent): nil = nobody asked, the built-in default (ON)
// answers; non-nil = the file declared it, in BOTH directions.
//
// PRECEDENCE: `--no-tools`/`--tools` on the chat command line (per run, applied
// by cmd/agent) > GOPI_CHAT_TOOLS > settings.json "chat_tools" > built-in ON.
// Rule 2: this is the ONE resolution.

// ChatToolsSettingsKey is the settings.json key ("chat_tools": false).
const ChatToolsSettingsKey = "chat_tools"

// ChatToolsEnv is the env override of the same knob (GOPI_CHAT_TOOLS=0/off…).
const ChatToolsEnv = "GOPI_CHAT_TOOLS"

// chatToolsDefault is the switch's value when neither channel declares it:
// ON — the chat runs tool-enabled unless an operator says otherwise.
const chatToolsDefault = true

// ChatToolsDefaultClaim is the ONE wording of the default the help surfaces
// print (Rule 1b/13/14).
const ChatToolsDefaultClaim = "default ON"

// ChatToolsNotDeclared is the source label for "no channel mentions the knob",
// kept distinct from a declared OFF (Rule 15).
const ChatToolsNotDeclared = "not declared"

// chatToolsNotDeclared is the unexported alias used inside this file.
const chatToolsNotDeclared = ChatToolsNotDeclared

// ChatToolsEnabled reports whether `gopi chat` defaults to tools ON, plus the
// channel that decided. Resolution: GOPI_CHAT_TOOLS > settings "chat_tools" >
// built-in ON. An unusable env value is reported and the settings channel
// decides (Rule 15).
func ChatToolsEnabled() (bool, string) { return resolveChatTools() }

func resolveChatTools() (enabled bool, source string) {
	if raw := strings.TrimSpace(os.Getenv(ChatToolsEnv)); raw != "" {
		if IsTrueValue(raw) {
			return true, ChatToolsEnv
		}
		if IsFalseValue(raw) {
			return false, ChatToolsEnv
		}
		fmt.Fprintf(os.Stderr, "config: %s=%q is not a recognised boolean (%s/off) — ignored; %s decides\n",
			ChatToolsEnv, raw, EnvBoolOn, ChatToolsSettingsKey)
	}
	cfg, err := FromSettingsFile(ResolveSettingsPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %s unreadable (%v) — %s resolves to its built-in %s\n",
			ResolveSettingsPath(), err, ChatToolsSettingsKey, ChatToolsDefaultClaim)
		return chatToolsDefault, chatToolsNotDeclared
	}
	if cfg != nil && cfg.ChatTools != nil {
		return *cfg.ChatTools, ChatToolsSettingsKey
	}
	return chatToolsDefault, chatToolsNotDeclared
}
