package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Long-session context cap: how many conversation messages the single-session
// chat keeps between turns (sess.history, the seed each turn's Chat/ChatOps
// call is built from). DEFAULT 0 = unlimited — the pre-existing behaviour, so
// nothing changes for a run that does not opt in.
//
// WHY IT EXISTS (measured 2026-12-16): a 600+ turn chat on the 957 MiB host
// held 285 messages / ~350 KB of content in the last request alone, and
// sess.history is copied (`append([]deepseek.Message{}, ag.Ctx.Messages...)`)
// at every turn boundary. The window compaction (DefaultContextWindow = 400k
// tokens) only fires at 0.75 of that, so a session below the token trigger
// grows without bound in message count. The cap is the explicit ceiling: when
// the boundary is crossed, the oldest messages are dropped (in runs that keep
// tool_use/tool_result pairing intact) and the operator is told — soft
// degradation, never silent, and nothing already written to disk is lost.
const (
	// ChatHistoryMaxMessagesSettingsKey is the settings.json key.
	ChatHistoryMaxMessagesSettingsKey = "chat_history_max_messages"

	// ChatHistoryMaxMessagesEnv is the env override.
	ChatHistoryMaxMessagesEnv = "GOPI_CHAT_HISTORY_MAX_MESSAGES"

	// ChatHistoryMaxMessagesFlagName is the top-level CLI spelling.
	ChatHistoryMaxMessagesFlagName = "chat-history-max-messages"
)

// chatHistoryMaxMessagesDefault is the built-in default: 0 = unlimited.
const chatHistoryMaxMessagesDefault = 0

// ChatHistoryMaxMessages returns the effective cap and the channel that decided
// it (flag hoisted -> env -> settings -> default). Rule 2: ONE resolution.
func ChatHistoryMaxMessages() (int, string) {
	if raw := strings.TrimSpace(os.Getenv(ChatHistoryMaxMessagesEnv)); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			return n, ChatHistoryMaxMessagesEnv
		}
		fmt.Fprintf(os.Stderr, "config: %s=%q is not a non-negative integer — ignored\n",
			ChatHistoryMaxMessagesEnv, raw)
	}
	cfg, err := FromSettingsFile(ResolveSettingsPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %s unreadable (%v) — %s resolves to its built-in default (unlimited)\n",
			ResolveSettingsPath(), err, ChatHistoryMaxMessagesSettingsKey)
		return chatHistoryMaxMessagesDefault, "default"
	}
	if cfg != nil && cfg.ChatHistoryMaxMessages > 0 {
		return cfg.ChatHistoryMaxMessages, ChatHistoryMaxMessagesSettingsKey
	}
	return chatHistoryMaxMessagesDefault, "default"
}
