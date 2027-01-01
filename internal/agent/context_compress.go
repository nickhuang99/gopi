package agent

// context_compress.go — THE ONE COMPRESSION GOPI HAS.
//
// TWO RULES, AND NOTHING ELSE:
//
//  1. By default the history is APPEND-ONLY. A round appends its messages and
//     nothing rewrites, folds, stubs or summarizes what is already there.
//  2. When the estimate crosses DefaultCompactTriggerRatio of the window, ONE
//     compression runs: the OLDEST RUN of messages is deleted from the head,
//     down to DefaultCompactTargetRatio of the window, and the [IMPORTANT] notes
//     this run recorded are put back at the head as one carrier message. The
//     newest DefaultCompactKeepRecent TURNS are never touched — a turn is the
//     run of messages opened by one external input (the person's line, a
//     `gopi notify` delivery, a briefing, a batch opener, a self-typed turn) and
//     it carries its assistant tool_calls and tool_results with it; harness
//     machinery written INSIDE a turn (a tick, a checkpoint, a [SELF-RECORD]
//     carrier, a job notice) opens no turn and spends no slot of the floor. A
//     token ceiling (compactKeepRecentTokensCap) bounds it, and the newest turn
//     is never cut whatever the ceiling says.
//
// There is no LLM in this path. No tool result is folded. No memory block is
// summarized. The notes are never compressed: they are re-rendered verbatim from
// the run's own note list (selfrecord.go), which is why deleting the messages
// that carried them loses nothing.
//
// WHY THE THREE-LAYER PIPELINE IS GONE (fold → compact → trim, plus the
// ONLY-WARN interlude that replaced it). Each layer needed its own trigger, its
// own parameter family (GOPI_COMPACT_TRIGGER/_TARGET/_KEEP_RECENT/
// _MAX_SUMMARY_TOKENS/_COOLDOWN/_REFERENCE_ONLY), its own failure cooldown and
// anti-thrash breaker, and its own log vocabulary — and the layers disagreed
// about what had happened: a fold could shrink the context without the
// compaction seeing it, a compaction reset the measurement a trim then judged the
// survivors by, and a summarizer failure left the run "compacting" while a trim
// did the actual work. One deletion of a PREFIX, followed by re-injecting the
// notes, has no such states: it either removed messages or it removed none, and
// the count it reports is the count it did.

import (
	"fmt"
	"strings"

	"github.com/nickhuang99/gopi/internal/deepseek"
	"github.com/nickhuang99/gopi/internal/sessionevent"
)

// DefaultCompactTargetRatio is the waterline ONE compression aims at: the
// fraction of the window the history is cut back to when the trigger trips.
//
// IT IS NOT A KNOB. The two names below are constants because the arithmetic is
// a property of the product, not of a run: an operator who wants a different
// reading sets GOPI_CONTEXT_WINDOW (the window), never a ratio.
const DefaultCompactTargetRatio = 0.35

// CompactionAnnouncement is the operator-visible record that a compression
// happened. It is exported and is ONE constant (rather than a format string
// typed at both sites) because the chat status row's legend quotes this line —
// TestStatusRowSymbolsHaveAReaderVisibleDefinition matches the legend against
// it, and a reworded announcement fails that test instead of leaving the help
// quoting a line no run emits.
const CompactionAnnouncement = "memory compaction: removed %d oldest message(s) — the notes this run recorded are carried at the head"

// Compression reasons. Named because the SAME function serves both callers and
// the log line must say which one asked — "the window filled" and "the request
// did not fit" are different facts even when the answer is identical.
const (
	// compressReasonThreshold is the round boundary's trigger (the window
	// crossed DefaultCompactTriggerRatio).
	compressReasonThreshold = "window threshold"

	// compressReasonSendCap is the send-time gate's demand: the request did not
	// fit RequestTokensCap, so the context must be smaller before it is retried.
	compressReasonSendCap = "send-time cap"
)

// Memory-block markers. No code writes these any more (the LLM summarizer that
// produced them is deleted), and they are kept, together with the predicate
// below, because they are a READER: a resumed session, a replayed transcript and
// the compaction log of an older run all still carry blocks opened by these
// strings, and a reader that cannot name what it is looking at reports it as a
// user message the operator typed.
const (
	memorySummaryMarker       = "[MEMORY COMPACTION — EARLIER WORK — REFERENCE ONLY]"
	memorySummaryLegacyMarker = "[MEMORY COMPACTION — EARLIER WORK]"
)

// isMemorySummaryMessage reports whether the message is a compaction memory block
// (either the reference-only or the legacy marker) — a block produced by the
// summarizer that an older gopi version ran.
// isSelfRecordCarrierMessage reports whether the message IS the re-injected
// self-record carrier (the message ensureSelfRecordPresent prepends) — the one
// message whose deletion a compression reclaims because the carrier is put back
// verbatim afterwards. It is narrower than isSelfRecordMessage on purpose: that
// predicate matches any message that merely CONTAINS recorded notes (a
// transcript turn quoting one), which is ordinary deletable history.
func isSelfRecordCarrierMessage(m deepseek.Message) bool {
	return m.Role == roleUserMessage && strings.HasPrefix(strings.TrimLeft(m.Content, " \t\r\n"), selfRecordMarker)
}

func isMemorySummaryMessage(m deepseek.Message) bool {
	return strings.HasPrefix(m.Content, memorySummaryMarker) ||
		strings.HasPrefix(m.Content, memorySummaryLegacyMarker)
}

// compactTriggerTokens is the size at which the ONE compression runs: the
// window times DefaultCompactTriggerRatio.
func (a *Agent) compactTriggerTokens() int {
	if a == nil || a.ContextWindow <= 0 {
		return 0
	}
	return int(float64(a.ContextWindow) * DefaultCompactTriggerRatio)
}

// compactTargetTokens is the waterline the compression cuts back to.
//
// IT IS A RATIO OF THE MOBILE PART, NOT OF THE WINDOW — and that distinction is
// the whole reason this function has a floor in it. The request always carries a
// FIXED cost that no compression can remove: the system prompt, the project
// context (it rides inside the system prompt on the wire) and the tool
// definitions. At this project's own sizes that is ~110K tokens, so on a 200K
// window a plain `0.35 × window` = 70K target is BELOW the floor and unreachable
// by any deletion. Compressing toward it removes every deletable message, misses
// the waterline anyway, and re-triggers on the very next round — the "we cut
// everything and the count did not move" loop. So the target is
// `floor + (window - floor) × ratio`: the same fraction of what is actually
// available. When the floor has already outgrown the window the honest answer is
// the floor itself, and compressContext reports that it cannot help instead of
// deleting messages that buy nothing.
//
// The floor is measured on the SAME basis as EstimatedTokens (the BPE count
// through the context's own cache). A floor on chars/4 against a target on BPE
// would be the mixed-basis defect this package has already been bitten by twice.
func (a *Agent) compactTargetTokens() int {
	if a == nil || a.ContextWindow <= 0 {
		return 0
	}
	floor := a.fixedFloorTokens()
	if floor >= a.ContextWindow {
		return floor // nothing is mobile: the caller reports it, deletes nothing
	}
	target := floor + int(float64(a.ContextWindow-floor)*DefaultCompactTargetRatio)
	if limit := a.compactTriggerTokens(); target >= limit && limit > floor {
		target = floor + (limit-floor)/2
	}
	return target
}

// fixedFloorTokens is the immovable part of the request: the system prompt, the
// project context and the tool definitions, on the heuristic basis this package
// compares across a mutation (the same basis as heuristicTokens — a floor
// measured against a target on a different basis is mixed arithmetic).
//
// It does NOT include the keep-recent messages: that is a POLICY limit on what a
// compression may remove, not a cost the request carries whether or not anyone
// compresses. Folding it in would turn the recent tail into a hidden switch
// deciding whether compressing is possible at all.
func (a *Agent) fixedFloorTokens() int {
	if a == nil || a.Ctx == nil {
		return 0
	}
	return a.Ctx.fixedFloorTokens()
}

// fixedFloorTokens is the Context-level reading, so a caller holding only the
// context (a test, a status row) asks the same question.
func (c *Context) fixedFloorTokens() int {
	if c == nil {
		return 0
	}
	return c.textTokens(c.SystemPrompt) + c.textTokens(c.ProjectContext) + c.ToolsTokens()
}

// compressContext is THE compression, and the only place the history is ever
// shortened. Both callers reach it:
//
//   - trimContext (the round boundary) with compressReasonThreshold: it decides
//     WHETHER the window is full, then calls here.
//   - shrinkForRequestCap (the send-time gate) with compressReasonSendCap: the
//     request was counted over RequestTokensCap, so the context is compressed
//     before the retry.
//
// It returns the number of messages removed (0 = nothing changed), which is what
// the send-time gate's retry loop needs and what the threshold log reports.
//
// THE ORDER IS LOAD-BEARING: delete, then re-inject the notes. The notes' own
// carrier may have been among the deleted messages, so the re-injection must run
// AFTER the deletion — a carrier placed before it would be deleted with the head.
//
// measured is the send-time gate's own reading of the request that is about to
// be retried — the EXACT prompt-token count, taken with the BPE vocabulary
// through the V4.1 template, with the tools array included (request_tokens_cap.go).
//
// IT IS PASSED IN, NOT RE-DERIVED, and that is the whole point of the parameter:
// the trigger path has no such reading (it judges EstimatedTokens, a different
// arithmetic) so it passes nil, while the send-cap path hands over the number it
// just measured and was just refused on. A notice that reported the estimate on
// the send-cap path printed a number 3.2x smaller than the one that stopped the
// send (measured: counted=9794 cap=9000 beside "3033 of 12000 tokens used"), so
// the operator read a conversation that fitted and a run that refused to send it.
func (a *Agent) compressContext(reason string, measured *RequestTokenCount) int {
	if a == nil || a.Ctx == nil || a.ContextWindow <= 0 {
		return 0
	}
	before := a.Ctx.EstimatedTokens()
	limit := a.compactTriggerTokens()
	if reason == compressReasonThreshold && before <= limit {
		return 0 // appending is the default; a window that fits is never touched
	}
	target := a.compactTargetTokens()
	// A SELF-RECORD CARRIER SITTING AT THE HEAD IS NOT A SAVING. The deletion
	// loop prices the messages it drops by subtraction (estimateAfterDroppingHead),
	// and ensureSelfRecordPresent puts the carrier back at the head afterwards.
	// Counting the carrier as removed budget is what made a send-time compression
	// "succeed" while the estimate did not move at all (measured: removed 1,
	// 394367 → 394367 tokens): the loop deleted the 114KB carrier, believed it had
	// reached the waterline, stopped, and the re-injection restored the exact
	// bytes — burning the gate's single retry (requestTokenCapRetries=1) on a pass
	// that removed nothing. Aim lower by the carrier's own cost so the pass keeps
	// deleting REAL messages until the post-re-injection estimate really lands
	// under the target; when nothing real is deletable the post-check below
	// reports the state instead of claiming a removal.
	if len(a.Ctx.Messages) > 0 && isSelfRecordCarrierMessage(a.Ctx.Messages[0]) {
		if carrierTokens := a.Ctx.messageTokens(a.Ctx.Messages[0]); carrierTokens > 0 {
			target -= carrierTokens
			if target < 1 {
				target = 1
			}
		}
	}
	removed, blocks := a.Ctx.dropOldestTo(target, DefaultCompactKeepRecent)
	if removed == 0 {
		// NOTHING TO REMOVE. Either the deletable part is already inside the recent
		// tail, or the request's FIXED cost (the system prompt: this project's own
		// rules are ~150 KB) alone fills the window — in both cases a compression
		// cannot help, and saying "compacted" here would be a lie that also inflates
		// the count. The operator is told instead, once, with the reason that applies
		// and with the number the refusal was actually decided on.
		a.recordCompressionBlocked(measured, a.blocker(limit))
		a.notifyUncompressible(before, limit, a.Ctx.deletableMessages(DefaultCompactKeepRecent), measured)
		return 0
	}
	carried := a.ensureSelfRecordPresent()
	after := a.Ctx.EstimatedTokens()
	if after >= before {
		// NET ZERO (OR WORSE) IS NOT A COMPRESSION. Deleting messages that the
		// re-injection restores (or that bought less than it cost) leaves the
		// request the size it was, and reporting `removed N` here let the send-time
		// gate treat the pass as progress, spend its ONE retry, re-count the same
		// bytes and fail the operator's turn with RequestTokensOverCapError
		// (measured: send-time cap: est 394367 → 394367 tokens, removed 1). Say so
		// instead: the notice carries the measured count and the levers, and the
		// gate stops on the next count rather than after a fake shrink.
		a.recordCompressionBlocked(measured, a.blocker(limit))
		a.notifyUncompressible(before, limit, a.Ctx.deletableMessages(DefaultCompactKeepRecent), measured)
		return 0
	}
	// A REAL compression resets the blocked state: the context moved, so the next
	// refusal is a fresh fact rather than the same one counted again.
	a.blockedCompressions = 0
	a.lastCompressionNoop = false
	a.lastBlocker = ""
	a.CompactCount++
	if a.Logger != nil {
		a.Logger.Print("🧠 " + fmt.Sprintf(CompactionAnnouncement+" (%s: est %d → %d tokens, %.0f%% → %.0f%% of the %d-token window, %d older memory block(s) among them, notes re-carried: %v)",
			removed, reason, before, after,
			float64(before)/float64(a.ContextWindow)*100, float64(after)/float64(a.ContextWindow)*100,
			a.ContextWindow, blocks, carried))
	}
	a.notifyCompaction(removed, before, after)
	return removed
}

// blockerReport says WHICH part of the request cannot be compressed, and how
// much of it there is. It is a measurement of the context at the moment a
// compression had nothing to delete — never a guess: fixed tokens are the same
// context.textTokens reading fixedFloorTokens uses, and tailTokens is the same
// recentTailStart judgment deletableMessages asks.
//
// WHY IT EXISTS (measured on run 01a2c555, 2026-12-30): the notice said "only 0
// messages are outside the protected tail" and left the reader to infer which
// part was immovable. The run had been over the threshold since its 57th round
// (prompt_tokens 513281 of a 400000-token window against a 300000-token limit),
// the protected tail kept growing until the request landed 728 tokens over the
// 400000 send ceiling at round 159, and the notice never named the two things
// that actually carried the weight — the fixed floor and the protected tail
// itself. Naming both is what turns "could not shorten" into a diagnosis.
type blockerReport struct {
	// fixed is the immovable request cost: system prompt + project context +
	// tool definitions (fixedFloorTokens' own reading).
	fixed int
	// tail is the token weight of the messages inside the protected recent
	// tail — the part of the history a compression is not allowed to remove.
	tail int
	// tailMsgs is how many messages that protected tail holds.
	tailMsgs int
	// totalMsgs is len(Context.Messages) at the report.
	totalMsgs int
	// trigger is the window-times-ratio limit the compression cuts against.
	trigger int
}

// blocker diagnoses WHY nothing could be compressed, on the same numbers the
// compression itself uses.
func (a *Agent) blocker(limit int) blockerReport {
	br := blockerReport{trigger: limit}
	if a == nil || a.Ctx == nil {
		return br
	}
	br.fixed = a.fixedFloorTokens()
	br.totalMsgs = len(a.Ctx.Messages)
	start := recentTailStart(a.Ctx, DefaultCompactKeepRecent, compactKeepRecentTokensCap)
	if start < 0 {
		start = 0
	}
	for _, m := range a.Ctx.Messages[start:] {
		br.tail += a.Ctx.messageTokens(m)
	}
	br.tailMsgs = len(a.Ctx.Messages) - start
	return br
}

// sentence renders the blocker as the one sentence an operator needs to read to
// know what to change. It names BOTH immovable parts with their sizes.
func (br blockerReport) sentence() string {
	return fmt.Sprintf("uncompressible part: fixed request cost (system prompt, project context, tool definitions) = %d tokens"+
		" and the protected recent tail (%d protected turn(s), %d message(s) of %d) = %d tokens"+
		" — together %d tokens against the %d-token compression limit",
		br.fixed, DefaultCompactKeepRecent, br.tailMsgs, br.totalMsgs, br.tail, br.fixed+br.tail, br.trigger)
}

// blockedCompressionsThreshold is how many CONSECUTIVE compressions may report
// "cannot shorten" before the send path treats the state as TERMINAL.
//
// ONE is the number, and here is why. A compression is asked for by the
// send-time gate only when the request is OVER THE CEILING (shrinkForRequestCap),
// and that gate has exactly ONE retry (requestTokenCapRetries=1). A pass that
// reported "cannot shorten" has already been proven — on the exact bytes the
// gate just counted — to have nothing left to delete; a second round re-counts
// the same request, is refused the same way, and the measured run
// (01a2c555-c38f-76ed-aa39-75ce53313bb8, 33m39s / 160 iterations) shows what
// the alternative costs: 84 consecutive "could not shorten" notices, each one a
// full round-trip to the model, before the request finally crossed the cap by
// 728 tokens and the run died.
//
// The threshold is a named constant rather than an inline 1 so the SAME rule is
// read by the loop (runEngine's fail-fast) and by the tests (Rule 1/14).
const blockedCompressionsThreshold = 1

// recordCompressionBlocked notes a compression that had nothing to delete.
//
// measured is the send-time gate's reading when the gate asked (nil on the
// window-trigger path). Only a SEND-CAP refusal counts toward blockedCompressions
// — the streak the send path reads. The no-op fact itself is latched for BOTH
// paths in lastCompressionNoop, because a threshold-path no-op while the request
// is ALREADY AT OR OVER THE WINDOW is the same terminal state (see
// contextUnshrinkable): in a task run the history is ONE turn, the recent-tail
// floor protects it whole, nothing can ever become deletable again, and every
// later round only adds tokens.
func (a *Agent) recordCompressionBlocked(measured *RequestTokenCount, br blockerReport) {
	if a == nil {
		return
	}
	a.lastBlocker = br.sentence()
	a.lastCompressionNoop = true
	if measured != nil && measured.Over {
		a.blockedCompressions++
	}
}

// contextUnshrinkable reports the TERMINAL state a task run must not loop on:
// the ONE compression had nothing to delete AND the context is already at or
// over the window it is compressed against.
//
// WHY "at or over the send ceiling" IS THE LINE AND NOT THE 0.75 TRIGGER
// (measured run 01a2c555-c38f-76ed-aa39-75ce53313bb8): the run crossed the
// 300000-token trigger at round 57 and kept working usefully for another 100
// rounds at estimates 301K…399K — each of those requests FIT the 400000 send
// ceiling and the model was doing real work. Killing at the trigger would have
// cut 100 useful rounds. What was actually hopeless is the state where the
// estimate has reached the CEILING THE SEND GATE USES (requestTokensCap: the
// env override, else max(RequestTokensCap, window)): the next request cannot be
// sent, compression cannot delete a single message, and every round only adds.
//
// IT COMPARES AGAINST requestTokensCap AND NOT ContextWindow on purpose: with a
// deliberately small --context-window (a test, a tight chat) the ceiling stays
// at RequestTokensCap, and a request that still FITS it must not be killed by a
// compression that merely had nothing to delete.
func (a *Agent) contextUnshrinkable() bool {
	if a == nil || a.Ctx == nil || a.ContextWindow <= 0 {
		return false
	}
	return a.lastCompressionNoop && a.Ctx.EstimatedTokens() >= a.requestTokensCap()
}

// sendCapBlocked reports whether a compression has proven this request cannot be
// made to fit: the send-time gate refused it, the compression had nothing to
// delete, and that has now happened blockedCompressionsThreshold times in a row.
//
// It is the predicate the loop's fail-fast asks (Rule 14: ONE answer, shared by
// the loop and the tests), and it is false for a request that merely crossed
// the window trigger while still fitting the ceiling.
func (a *Agent) sendCapBlocked() bool {
	return a != nil && a.blockedCompressions >= blockedCompressionsThreshold
}

// ContextWindowEnv names the window knob the operator-facing advice tells a
// reader to raise. It is a constant (Rule 1/13) because the notice RECOMMENDS it:
// a recommendation that spells the variable name inline is a second source of
// truth for the knob's spelling, and a renamed knob would leave the advice
// pointing at nothing.
const ContextWindowEnv = "GOPI_CONTEXT_WINDOW"

// uncompressedNoticeFormat is the statement for a compression that could NOT
// shorten the conversation while the request still fits the SEND ceiling: every
// message left is inside the recent tail, so this pass had nothing it may delete.
//
// THE NUMBER IT PRINTS IS LABELLED AN ESTIMATE, because on this path that is what
// it is — no send-time reading exists here (the trigger judges EstimatedTokens,
// see the notice's measured counterpart below). Presenting an estimate as a
// measurement is the defect this file was repaired for: the two lines an operator
// reads at one instant must never disagree about the same request.
//
// THE TAIL IS DESCRIBED THE WAY IT IS MEASURED — "protected turns" and the
// token ceiling — because a notice that said "outside the newest 8" would quote
// the OLD unit at the operator and describe a floor this build no longer has.
const uncompressedNoticeFormat = "⚠️ context compression could not shorten this conversation: the ESTIMATE is %d of the %d-token window (limit %d) — an estimate, because the window trigger carries no send-time reading — and only %d message(s) are outside the protected tail (%d protected turns, at most %d tokens), so there is nothing this pass may delete without breaking the round in flight. This request still fits the send ceiling, but the conversation will keep growing until this session ends: finish what you need here and START A NEW SESSION for the next task; this session's own record is on disk, so nothing already written is lost."

// unrecoverableNoticeFormat is the OTHER state, and it is a different statement
// rather than the same one with a number swapped: the send-time gate counted the
// request, found it over the ceiling, asked for a compression, and the compression
// had nothing to delete. Every later round is refused the same way, so "this will
// keep growing" understates it — nothing this session does can make the request
// sendable again, and the operator needs the levers, not a suggestion to finish up.
//
// IT CARRIES THE MEASURED COUNT. %d is RequestTokenCount.Counted — the exact BPE
// count of the request that was just refused, tools included — never
// EstimatedTokens: the two differ by 3.2x on a real session (measured
// counted=9794 cap=9000 beside an estimate of 3033), and a notice quoting the
// smaller number beside a refusal quoting the larger one reads as a bug in
// whichever line the reader trusts.
const unrecoverableNoticeFormat = "⚠️ context compression could not shorten this conversation, and the request is OVER THE SEND-TIME CEILING — counted=%d tokens against cap=%d. That count is the EXACT reading of the request that was just refused (system prompt, project context, tool definitions and every message, through the BPE vocabulary — not the chars-based estimate the window trigger uses), and only %d message(s) are outside the protected tail, so this pass had nothing it may delete. The state does not recover by itself: every later round re-counts the same request, is refused the same way, and START A NEW SESSION is the only step a compression can reach. The levers, cheapest first: (1) trim the project rules — the fixed cost is %d tokens and no compression may remove it; (2) raise the send-time ceiling for this run, %s (in force: %d); (3) raise the context window, %s (in force: %d), which is what the compression cuts against; (4) start a fresh session for the next task — this session's own record is on disk, so nothing already written is lost."

// fixedCostSentenceFormat names the FIXED cost when it alone has outgrown the
// window's compression limit: no conversation size can bring the request under
// it, so the advice names the inputs the operator can actually change.
const fixedCostSentenceFormat = " The request's FIXED cost alone — the system prompt, the project context and the tool definitions — is %d tokens, at or above the %d-token limit, so no conversation size can bring the request under it: trim the project rules, or raise %s."

// notifyUncompressible reports a compression that had no room to work, and it
// distinguishes the TWO states an operator must be able to tell apart with one
// glance:
//
//   - measured != nil && measured.Over — the send-time gate REFUSED this exact
//     request and nothing can be deleted, so the session is stuck: report the
//     measured count and the levers (unrecoverableNoticeFormat).
//   - otherwise — the window is merely full to the tail: report the estimate,
//     labelled as one, and the ordinary "finish up, start a new session" advice.
//
// A third fact rides either message: when the FIXED cost alone has outgrown the
// limit, no compression at any conversation size helps, and that sentence names
// it (fixedCostSentenceFormat).
func (a *Agent) notifyUncompressible(before, limit, deletable int, measured *RequestTokenCount) {
	text := ""
	if measured != nil && measured.Over {
		text = fmt.Sprintf(unrecoverableNoticeFormat,
			measured.Counted, measured.Cap, deletable,
			a.fixedFloorTokens(),
			RequestTokenCapEnv, measured.Cap,
			ContextWindowEnv, a.ContextWindow)
	} else {
		text = fmt.Sprintf(uncompressedNoticeFormat,
			before, a.ContextWindow, limit, deletable, DefaultCompactKeepRecent, compactKeepRecentTokensCap)
	}
	// THE FIXED-COST SENTENCE IS APPENDED ONLY WHERE IT IS NOT ALREADY SAID. The
	// unrecoverable text names the fixed cost as lever (1), so appending it again
	// printed the same paragraph twice in one notice (measured on a real chat run
	// before this guard: "The request's FIXED cost alone — … 39559 tokens …" twice).
	if floor := a.fixedFloorTokens(); floor >= limit && !(measured != nil && measured.Over) {
		text += fmt.Sprintf(fixedCostSentenceFormat, floor, limit, ContextWindowEnv)
	}
	// THE BLOCKER SENTENCE IS ALWAYS PRESENT: it names the two immovable parts
	// with their sizes (fixed floor and the protected tail) so the notice
	// answers "what cannot be compressed?" in numbers rather than in prose.
	text += " " + a.blocker(limit).sentence() + "."
	if a.OnUserNotice != nil {
		a.OnUserNotice(text + "\n")
		return
	}
	if a.Logger != nil {
		a.Logger.Print("ℹ️ no carrier installed for the operator notice; it is logged here instead: " + text)
	}
}

// compactionNoticeFormat is the statement addressed to the OPERATOR when a
// compression runs. It exists because a compression is the ONE moment the
// conversation changes shape behind the reader: the numbers, what was removed,
// and where the run's own notes went all have to be visible, or the operator
// meets a shorter transcript with no explanation.
const compactionNoticeFormat = "⚠️ context compression: removed the %d oldest message(s) (%d → %d tokens) because the conversation crossed %d of the %d-token window. Nothing you recorded is lost: this run's [IMPORTANT] notes are carried at the head, and the deleted messages are still on disk in this session's transcript."

// dropOldestTo deletes the OLDEST RUN of messages until the estimate is at or
// below targetTokens, and returns how many messages went and how many of them
// were compaction memory blocks left by an older gopi version.
//
// A DELIVERY IS NOW PROTECTED BY THE FLOOR ITSELF. The recent tail counts TURNS
// and a `gopi notify` delivery IS a turn opening (sessionevent.OpensTurnFromText),
// so the newest keepRecent turns carry every delivery that opened one of them,
// together with the assistant/tool_result rounds it produced. The old "carry the
// newest inbox notice forward" half is GONE: the floor is what keeps an
// unanswered operator input now, and an outside notice is what the ledger exists
// to shed (an outside notice older than the window is an answered old turn, not
// a live instruction). What was measured (session 55d2a500, 2026-12-25) is
// closed by the unit change itself, not by a special case.
//
// THE UNIT OF DELETION IS A TURN (or a single run): messages leave from the head
// as whole turns — from one turn opening to the next — and a head that is not an
// opening (an assistant message plus its tool results) leaves as that run. The
// surviving head is therefore ALWAYS a turn boundary (or a message run whose
// tool pair is intact), never a tool result whose tool_use was removed — the
// endpoint rejects that (HTTP 400 "tool_use ids were found without tool_result
// blocks immediately after"). verifyToolUsePairs is the proof of the same
// invariant at the send boundary; this function is what keeps the invariant
// true here.
//
// THE HISTORY IS NEVER EMPTIED. A compression trades old context for budget; it
// must never trade away the request itself. Two guards, both load-bearing and
// both measured (2026-09-30, dumps/20260930-194502-1.dump.json): the recent tail
// (recentTailStart below) is never removed, and a run that would consume the
// whole history is refused. An over-budget request is strictly better than a
// malformed one — an empty slice serializes as `"messages":null` and the
// endpoint answers HTTP 422.
//
// THE TAIL IS MEASURED IN TURNS, AND BOUNDED IN TOKENS. keepRecent turns are
// protected whole (recentTailStart), the newest turn is never cut, and the token
// ceiling only retreats by whole turns from the oldest end. The boundary is
// computed ONCE, before the loop: a predicate evaluated per iteration would make
// the loop quadratic on exactly the context that is already full, and it would
// also let the floor drift as the array shrinks.
//
// THE MEASUREMENT IS INVALIDATED when anything is removed: PromptTokens was
// taken over the OLD, larger range, so keeping it would score the survivors
// against a count that included the deleted messages, and the next round would
// re-trigger on the stale count.
// turnDropRun is how many messages of the HEAD leave together in one drop step:
// the whole head turn when the head OPENS one (from its opening to the next turn
// opening), else one assistant/tool-result run (1 + its paired tool results), so
// a tool_use never loses its results and a turn is never left headless.
func turnDropRun(msgs []deepseek.Message) int {
	if len(msgs) == 0 {
		return 0
	}
	if turnOpeningMessage(msgs[0]) {
		for j := 1; j < len(msgs); j++ {
			if turnOpeningMessage(msgs[j]) {
				return j
			}
		}
		return len(msgs)
	}
	return 1 + pairedToolResultRun(msgs, 0)
}

func (c *Context) dropOldestTo(targetTokens, keepRecent int) (removed, blocks int) {
	if c == nil || targetTokens <= 0 {
		return 0, 0
	}
	if keepRecent < 0 {
		keepRecent = 0
	}
	// The ONE boundary, shared with deletableMessages (and therefore with the
	// refusal the operator reads): "how many messages may this pass remove" and
	// "how many did the loop stop short of" are the same number by construction,
	// never two arithmetics that have to agree.
	//
	// PROTECTED IS A COUNT, NOT AN INDEX: the index moves with every drop, the
	// count does not. Keeping the index here let a multi-iteration pass walk past
	// its own floor and consume the array (the `dropOldestTo(1, 1)` arm of
	// TestCompressionLoopCostIsLinear is what caught it), and an emptied history
	// serializes as `"messages":null`, which the endpoint answers HTTP 422.
	protected := len(c.Messages) - recentTailStart(c, keepRecent, compactKeepRecentTokensCap)
	// THE LOOP IS LINEAR, and that is a measured requirement, not a style choice
	// (bpe_basis_test.go's TestCompressionLoopCostIsLinear): asking
	// EstimatedTokens() per iteration re-prices the whole history every time —
	// n hashes and n map lookups per drop, on a context that is large BY
	// DEFINITION, since this is the path that runs when the window is full. With
	// the per-message BPE costs cached, the exact new total is one subtraction.
	// est still counts the carried message (it is coming back at the head), so
	// the waterline arithmetic sees the same total the next request will.
	est := c.EstimatedTokens()
	for protected > 0 && len(c.Messages) > protected && est > targetTokens {
		drop := turnDropRun(c.Messages)
		if drop > len(c.Messages)-protected {
			break // never empty the history, never cut into the recent tail
		}
		est = c.estimateAfterDroppingHead(drop, est)
		blocks += countMemorySummaryHead(c.Messages[:drop])
		c.Messages = c.Messages[drop:]
		removed += drop
	}
	// SAFETY NET: a head that is a lone tool result whose owner is already gone
	// (a resumed transcript can hold one) is dropped rather than sent. Bounded by
	// the same floor as the loop above.
	for protected > 0 && len(c.Messages) > protected && c.Messages[0].Role == "tool" {
		c.Messages = c.Messages[1:]
		removed++
	}
	if removed > 0 {
		c.invalidatePromptMeasurement() // ONE writer: context.go's method, not a second spelling
	}
	return removed, blocks
}

// turnOpeningMessage reports whether a message OPENS A TURN in the CONVERSATION
// — the unit the recent-tail floor is counted on (DefaultCompactKeepRecent
// turns, not messages).
//
// THE JUDGEMENT IS NOT MADE HERE (Rule 14): it is sessionevent.OpensTurnFromText,
// the text-only face of the ONE turn-opening predicate. internal/agent adds only
// the two facts a deepseek.Message carries that the text cannot: (1) the ROLE —
// an assistant message and a tool result NEVER open a turn, whatever their text
// says (a tool result that quotes a notify notice is still a tool result); (2) a
// user message is one row, so the text test can be applied to it verbatim.
//
// WHY TURNS AND NOT MESSAGES (measured). The floor used to count "substantive
// messages": a turn's assistant tool_calls and its tool_results each spent a
// slot, so eight tool results could fill the whole floor while the operator's
// question that produced them sat one message further back and was deleted —
// the model then read a conversation whose last input was "tool output" and
// reported it had no instruction. Counting TURNS keeps the whole newest
// exchange: one notify delivery plus its 40 assistant/tool_result rounds is ONE
// protected turn, every message of it.
func turnOpeningMessage(m deepseek.Message) bool {
	if m.Role != roleUserMessage {
		return false
	}
	return sessionevent.OpensTurnFromText(m.Content)
}

// isHarnessInboxNotice reports whether a message is the harness's notice FOR an
// external delivery — the sentence `gopi notify --session <id> --message <text>`
// hands this session (`[system] An external process sent this session a
// message: …`, and the batch opener `<n> notices are pending: … — this turn
// was opened to report them`).
//
// IT IS HARNESS-WRITTEN AND IT IS STILL AN INPUT: the harness composed the
// sentence, what it carries is an external input. The predicate is not
// re-spelled here (Rule 14) — it is sessionevent.IsInboxNotice.
func isHarnessInboxNotice(m deepseek.Message) bool {
	return m.Role == roleUserMessage && sessionevent.IsInboxNotice(m.Content)
}

// recentTailStart answers the ONE question the compression and its refusal both
// need: at which index does the PROTECTED tail begin — i.e. how many of the
// oldest messages may a pass remove?
//
// THE FLOOR IS TURNS (keepRecent of them). A turn is the run of messages opened
// by ONE external input — a person's line, a `gopi notify` delivery, a briefing,
// the batch opener, a self-typed turn — plus every assistant tool_calls message
// and tool_result that answers it, until the next input. The judgement of WHAT
// opens a turn is sessionevent's (turnOpeningMessage). Machinery written inside
// a turn — a clock tick, a task-start checkpoint, a [SELF-RECORD] carrier, a
// job-completion notice — opens no turn, so it spends no slot of the floor: the
// floor extends back until keepRecent turns are inside the tail and then keeps
// the WHOLE oldest of those turns (every message from its opening to the newest).
//
// THE CEILING DOES NOT CUT A TURN. compactKeepRecentTokensCap is still a brake,
// but the newest turn is NEVER cut (the operator's rule: the latest turn is never
// deleted), and the ceiling trims the tail message-by-message only from its
// OLDEST end, stopping at the newest turn's own first message. A tail of eight
// turns whose oldest is huge gives back old turns until it fits; a tail whose
// only turn is huge keeps that turn whole and the ceiling loses to the invariant.
//
// THE RESULT IS ALWAYS <= len(msgs)-1 when the array is non-empty: a compression
// may never take the whole history (an empty slice serializes `"messages":null`,
// HTTP 422), so the newest message is inside the protected tail whatever the
// count says. capTokens <= 0 disables the ceiling (the turn count still
// applies); keepRecent <= 0 protects only the newest message, which is what the
// linearity arm asks for.
//
// COST: O(tail), one CACHED token lookup per message considered — never a BPE
// pass per iteration (messageTokens is content-keyed, and the tail is by
// definition the part that was just priced).
func recentTailStart(c *Context, keepRecent, capTokens int) int {
	if c == nil || len(c.Messages) == 0 {
		return 0
	}
	msgs := c.Messages
	last := len(msgs) - 1
	if keepRecent <= 0 {
		return last
	}
	// PHASE 1 — THE FLOOR, in turns. Every opening index, newest first.
	openings := make([]int, 0, keepRecent+1)
	for i := last; i >= 0 && len(openings) <= keepRecent; i-- {
		if turnOpeningMessage(msgs[i]) {
			openings = append(openings, i)
		}
	}
	// newestTurnStart is the hard floor the ceiling may never cross: the newest
	// turn (its opening, or the newest message itself when the whole history
	// opens no turn — then there is no turn to protect by text, so the newest
	// message alone is the floor).
	newestTurnStart := last
	if len(openings) > 0 {
		newestTurnStart = openings[0]
	}
	// tailStart is the oldest opening that still leaves keepRecent turns in the
	// tail; fewer than keepRecent turns in the whole history protects all of it
	// (tailStart = 0), which is also where openings has no entry to name.
	tailStart := 0
	switch {
	case len(openings) >= keepRecent:
		tailStart = openings[keepRecent-1]
	case len(openings) > 0:
		tailStart = 0
	}
	// PHASE 2 — THE CEILING, retreating by WHOLE TURNS from the oldest end: a
	// turn is dropped whole (never split), and the newest turn is never dropped
	// whatever the ceiling says. Each step costs one CACHED token lookup per
	// message, and the walk is linear.
	if capTokens > 0 {
		tokens := 0
		for i := tailStart; i <= last; i++ {
			tokens += c.messageTokens(msgs[i])
		}
		// nextOpening is the opening of the turn AFTER tailStart, or -1 when
		// there is no later opening to retreat to.
		nextOpening := func(from int) int {
			for i := from + 1; i <= last; i++ {
				if turnOpeningMessage(msgs[i]) {
					return i
				}
			}
			return -1
		}
		for tokens > capTokens && tailStart < newestTurnStart {
			next := nextOpening(tailStart)
			if next <= tailStart || next > newestTurnStart {
				break
			}
			for i := tailStart; i < next; i++ {
				tokens -= c.messageTokens(msgs[i])
			}
			tailStart = next
		}
	}
	return tailStart
}

// deletableMessages is how many messages a compression MAY remove: everything
// outside the recent tail. It is what a refusal has to report — "nothing left to
// delete" is a measurement, and without it the operator cannot tell "the window
// is tight" from "the project's own system prompt is the whole budget".
//
// IT ASKS recentTailStart, the same callee dropOldestTo uses (ONE judgement, not
// two) — including the token ceiling, so a refusal counts the tail the removal
// would actually have kept.
func (c *Context) deletableMessages(keepRecent int) int {
	if c == nil || keepRecent < 0 {
		return 0
	}
	return recentTailStart(c, keepRecent, compactKeepRecentTokensCap)
}

// countMemorySummaryHead counts compaction memory blocks inside a deleted run —
// only so the log can say how much of what went was a summarizer's output rather
// than the conversation itself.
func countMemorySummaryHead(msgs []deepseek.Message) int {
	n := 0
	for _, m := range msgs {
		if isMemorySummaryMessage(m) {
			n++
		}
	}
	return n
}

// notifyCompaction hands the compression statement to the carrier that can show
// it (Agent.OnUserNotice) and, when no carrier is installed, says so on the
// Logger rather than dropping it (Rule 15).
func (a *Agent) notifyCompaction(removed, before, after int) {
	text := fmt.Sprintf(compactionNoticeFormat, removed, before, after, a.compactTriggerTokens(), a.ContextWindow)
	if a.OnUserNotice != nil {
		a.OnUserNotice(text + "\n")
		return
	}
	if a.Logger != nil {
		a.Logger.Print("ℹ️ no carrier installed for the operator notice; it is logged here instead: " + text)
	}
}
