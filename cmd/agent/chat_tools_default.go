package main

// chat_tools_default.go — the ONE-TIME notice that `gopi chat` now runs with
// the agent's toolset ON by default (the 2026-12-18 ruling: the opposite of
// Claude Code's default), so an operator who has never seen this build is TOLD
// what that default means and how to turn it off.
//
// WHY A MARKER FILE AND NOT settings.json. The warning is "once per profile",
// and the operator's own settings.json is a SYMLINK to a variant document
// (GOPI.md §4.6) — writing a key into it would rewrite the variant itself, the
// exact defect that rule exists to stop. So the record is a small marker file
// in the gopi profile directory, created with O_EXCL: the FIRST run wins the
// create and prints the notice, every later run sees EEXIST and prints nothing.
// No daemon, no settings mutation, no new dependency — one empty file the
// profile already owns (Rule 35 is served by the profile directory being the
// one place gopi already writes).
//
// The notice is a START-UP NOTICE, never an answer-band line: it rides the same
// held-notice channel the panel/fallback pair uses (chat_panel_notice.go), so on
// a terminal that draws the startup screen it lands in the box's notices
// section, and on a cooked/stderr run it is written through WriteNotice. A
// replay/film run prints nothing: a re-run of somebody else's recording must not
// add a fresh chrome line to the picture it is reproducing.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nickhuang99/gopi/internal/config"
)

const (
	// chatToolsNoticeMarkerName is the profile-scoped marker file whose
	// existence means the one-time tools-by-default notice was already printed.
	chatToolsNoticeMarkerName = "chat_tools_default_notice_seen"

	// chatToolsNoticeStream carries the historic stream spelling (the full
	// sentence with both OFF channels) and its panel SHORT copy, which is what
	// the startup box's narrow notices section can hold.
	chatToolsNoticeStream = chatPanelNoticePrefix + "chat: tools are ON by default — the model can read/write files and run commands in this directory (opposite of Claude Code's default). Turn tools off for this run with " + chatFlagNoTools + ", or permanently with " + config.ChatToolsEnv + "=0 or settings \"%s\": false. This notice prints once per profile.\n"
	chatToolsNoticePanel  = "tools ON by default — " + chatFlagNoTools + " (this run) or " + config.ChatToolsEnv + "=0 (always) turns them off"
)

// chatToolsNoticeMarkerPath is the marker's ONE path: under the gopi profile
// directory (config.GopiDir), beside the history file and the sessions tree.
// It returns "" when the profile directory cannot be resolved — the caller then
// declines to print rather than guessing a location.
func chatToolsNoticeMarkerPath() string {
	dir, err := config.GopiDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		return ""
	}
	return filepath.Join(dir, chatToolsNoticeMarkerName)
}

// chatToolsDefaultNotice returns the notice text for THIS run, or "" when it
// must not print:
//   - the run is a replay/film producer (a picture being reproduced gets no
//     fresh chrome line),
//   - tools are OFF (the notice is about the ON default),
//   - the operator stated the choice on this command line (--tools / --no-tools
//     — they already know),
//   - the marker already exists (this profile has seen the notice).
//
// On a first sight it creates the marker with O_EXCL so the first run wins and
// a concurrent second run sees EEXIST. A marker that cannot be created is
// reported on stderr and the notice still prints (the operator deserves the
// sentence; silence would be the worse failure).
func chatToolsDefaultNotice(sess *chatSession, replayOrFilm bool) string {
	if replayOrFilm || sess == nil || !sess.toolsEnabled || sess.toolsStated {
		return ""
	}
	path := chatToolsNoticeMarkerPath()
	if path == "" {
		return ""
	}
	// The profile directory already exists on any run that got this far (the
	// session tree lives under it), but the ensure is cheap and makes a fresh
	// profile's first notice land rather than fail on a missing parent.
	if derr := os.MkdirAll(filepath.Dir(path), 0o755); derr != nil {
		fmt.Fprintf(os.Stderr, "[gopi] chat: the tools-by-default notice marker's directory could not be created (%s: %v) — the notice prints again next time\n", filepath.Dir(path), derr)
		return fmt.Sprintf(chatToolsNoticeStream, config.ChatToolsSettingsKey)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return ""
		}
		fmt.Fprintf(os.Stderr, "[gopi] chat: the tools-by-default notice marker could not be written (%s: %v) — the notice prints again next time\n", path, err)
		return fmt.Sprintf(chatToolsNoticeStream, config.ChatToolsSettingsKey)
	}
	if cerr := f.Close(); cerr != nil {
		fmt.Fprintf(os.Stderr, "[gopi] chat: the tools-by-default notice marker could not be closed (%s: %v)\n", path, cerr)
	}
	return fmt.Sprintf(chatToolsNoticeStream, config.ChatToolsSettingsKey)
}

// chatToolsDefaultNoticePanel is the short copy that rides the startup screen's
// notices section (matched to chatToolsDefaultNotice's stream line).
func chatToolsDefaultNoticePanel() string { return chatToolsNoticePanel }
