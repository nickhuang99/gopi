package agent

import (
	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/deepseek"
)

// CapChatHistory enforces the configurable long-session context cap (the
// maximum number of messages kept between chat turns). With the default 0
// (unlimited) it returns the input unchanged and dropped=0.
//
// When the history exceeds the cap it removes the OLDEST messages down to the
// cap, in RUNS that keep the tool_use/tool_result pairing invariant intact
// (dropOldestTo's rule: an assistant tool_use and its tool results leave
// together, and a surviving head is never a lone tool result). The returned
// slice shares the surviving suffix with the input; the caller replaces its
// history. The number of dropped messages is returned so the caller can report
// the soft degradation (never silent — Rule 15).
func CapChatHistory(history []deepseek.Message) ([]deepseek.Message, int) {
	limit, _ := config.ChatHistoryMaxMessages()
	if limit <= 0 || len(history) <= limit {
		return history, 0
	}
	// Drop from the head in tool-pair-consistent runs until within the cap,
	// keeping at least the newest substantive message.
	start := 0
	for len(history)-start > limit {
		drop := 1 + pairedToolResultRun(history[start:], 0)
		if drop <= 1 && history[start].Role == "assistant" && len(history[start].ToolCalls) > 0 {
			// make sure the tool results that follow go with it
			drop = 1 + pairedToolResultRun(history[start:], 0)
		}
		if start+drop >= len(history) {
			break
		}
		if len(history)-start-drop < 1 {
			break
		}
		start += drop
	}
	// Outer safety: never leave a leading tool result whose owner is gone.
	for start < len(history)-1 && history[start].Role == "tool" {
		start++
	}
	if start == 0 {
		return history, 0
	}
	return history[start:], start
}
