package tools

// allow_dangerous_wiring.go — the SETTINGS-DOCUMENT arm of the operator's
// all-or-nothing escape (`allow_dangerous`), resolved ONCE per process, and
// ANNOUNCED when it is the channel that opens it.
//
// WHERE THIS SITS IN THE CHAIN (Rule 2: one order, stated once). The escape's
// channels are ranked by `dangerousEscapeOpen` (bash.go), and this file answers
// the LAST arm of that ranking:
//
//  1. the package flag `escapeDangerous` — seeded by init() from the process
//     environment, i.e. the LAUNCH channel (the only one that must be known
//     before any guard can run);
//  2. the environment AS IT STANDS NOW — because the run path publishes both
//     higher channels into it (`config.ApplyEnv`: `--allow-dangerous` force-
//     writes it, a settings `true` fills it when the operator exported none);
//  3. THIS FILE: the settings DOCUMENT itself, for the faces that never run the
//     run-path resolution. `gopi worker` is dispatched — and returns — from the
//     main() chain BEFORE `resolveRunConfig`, so `config.ApplyEnv` never runs in
//     that process and arm 2 can only ever see what was inherited from the
//     caller's shell. A worker that was told `allow_dangerous: true` in the
//     document would otherwise be guarded exactly as if the key were absent.
//
// WHY THE RESOLUTION IS FROZEN. Arm 2 is a per-command `os.Getenv`, which is
// fine for a value the OPERATOR published before the process started; a document
// that is re-read on every guard evaluation is not the same thing — it lets
// anything running inside the process rewrite the file and flip the guard chain
// mid-run, the prompt-injection escalation path. So the document is read at most
// once (`escapeResolveOnce`), by the first guard that needs it, and the answer is
// the switch thereafter.
//
// WHY THE OPENING IS ANNOUNCED. `guardChainOn` is what decides whether any guard
// judges any command; a process that silently stops judging cannot be told apart
// from one that had nothing to say (Rule 15). The announcement names the channel,
// the faces it opened and the narrower instrument to reach for next time.

import (
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/nickhuang99/gopi/internal/config"
)

// escapeResolveOnce makes the DOCUMENT arm a once-per-process decision.
var escapeResolveOnce sync.Once

// allowDangerousDocumentOpen is that decision. It stays false when the document
// does not say true, when it cannot be read, or when nothing is configured —
// the conservative answer in every one of those cases.
var allowDangerousDocumentOpen bool

// allowDangerousNoticePrefix marks the ONE stderr line the document arm prints.
// It is a constant because both the announcement and its test grep for it
// (Rule 1/13: an operator-visible spelling has one definition).
const allowDangerousNoticePrefix = "[allow-dangerous] "

// allowDangerousNoticeFmt is that line's one spelling: the channel, what it
// opened, and the narrower instrument an operator should reach for next time.
const allowDangerousNoticeFmt = allowDangerousNoticePrefix + "the guard chain is OPEN for this process (from %s): " +
	"every bash-tool guard — dangerous-pattern, declared-root, shared-stash, shared-integration-ref, " +
	"publish-target, clone-ground branch-create, foreign-ground write — will NOT judge any command. " +
	"This is an OPERATOR decision; the narrower instrument is the `command_guard` allow list " +
	"(settings.json / GOPI_COMMAND_GUARD_ALLOW), which admits named clause prefixes and leaves every other guard judging.\n"

// allowDangerousResolved is the settings-document arm of the escape: true when
// the resolved settings document says `allow_dangerous: true`. It is called by
// `dangerousEscapeOpen` — never by a guard face directly, so the ranking above
// has exactly one implementation.
func allowDangerousResolved() bool {
	escapeResolveOnce.Do(func() {
		open, source := config.ResolveAllowDangerous()
		if !open {
			return
		}
		allowDangerousDocumentOpen = true
		source = strings.TrimSpace(source)
		if source == "" {
			source = config.AllowDangerousSettingsKey
		}
		fmt.Fprintf(os.Stderr, allowDangerousNoticeFmt, source)
	})
	return allowDangerousDocumentOpen
}
