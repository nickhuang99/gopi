package agent

// tool_protocol_leak.go — the DETECTOR for row 01a257b0's failure mode: the
// model writes a tool call as CONTENT, nothing executes, and the turn ends as
// if the operator had been answered.
//
// THE MEASURED SHAPE (session 9f02e537, 2026-12-08, this machine). Assistant rows
// in session.jsonl carry NO tool_use block at all, and their text is a call
// block:
//
//	<｜｜DSML｜｜ calls>
//	<｜｜DSML｜｜ invoke name="bash">
//	<｜｜DSML｜｜ parameter name="command" string="true">cd /tmp && python3 diffruns.py</｜｜DSML｜｜ parameter>
//	</｜｜DSML｜｜ invoke>
//	</｜｜DSML｜｜ calls>
//
// The operator's screen drew exactly that, the command never ran, and the reply
// looked like the agent had simply gone quiet. Re-derive it (do not take a
// number on trust — the command IS the evidence):
//
//	cd /home/user/.gopi/sessions/9f02e537-86d0-4a04-ada9-9d38e5cc0d8e
//	grep -c '｜｜DSML' session.jsonl                    # 18
//	grep -c 'invoke name=' session.jsonl                   # 13
//	grep -rn '｜｜DSML' --include=*.go /home/user/work/gopi | wc -l   # 0 — the harness never spells it this way
//
// FOUR bars where the harness's own template has TWO (internal/tokenizer owns
// `dsml` = `｜DSML｜` and renders it in prompt.go's callsOpen / invokeOpen /
// paramOpen), and the four-bar spelling occurs in NO Go source of this repo. So
// the model DOUBLED the delimiter while diverging from the protocol — which is
// why the pattern below carries an optional RUN of bars on both sides: which
// spelling the model invents next is not something a detector may depend on.
//
// WHY A DETECTOR AND NOT A REPAIR. The harness cannot turn this text back into a
// call: on the wire it is prose, its arguments were never validated, and
// re-parsing model-authored syntax would be a second, unreviewed tool-call
// channel — the exact thing Rule 3 exists to prevent. What the harness CAN do,
// and what row 01a257b0 asks for, is refuse to call it an answer:
//   - the reply is NOT accepted as this turn's answer (and is not the round
//     recorded as the assistant's answer);
//   - the model is told ONCE, through the existing harness-message channel, that
//     its last message did not call a tool — it wrote a call block as text;
//   - a second leak ends the turn with a NAMED error (Rule 15: the operator sees
//     "the model emitted tool-protocol text", never "the agent went quiet").
//
// WHAT IS *NOT* A LEAK, and the criterion that separates them. A console may
// legitimately SHOW this markup — explaining the wire, quoting a raw log,
// printing the template. The measured leaks are RAW prose; a quoted sample is
// FENCED (```), which is how a model writes a literal block. So the scan runs
// outside fenced regions only, and a fenced sample is not a leak. That keeps the
// detector from firing on the answer to "what does a tool call look like?", which
// would train the operator to ignore the very error this file adds.
//
// NOT THE SELF-RECORD GATE. `auto-memory: response not captured
// (no-structure|too-short)` (selfnotecapture.go) rides the same frames and has
// nothing to do with this: it judges whether a round carried a usable [IMPORTANT]
// note. Reading the two as one mechanism is a mistake the filing session itself
// made and corrected in place; this file touches neither arm.

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/nickhuang99/gopi/internal/deepseek"
	"github.com/nickhuang99/gopi/internal/tokenizer"
)

const (
	// toolProtocolCallsSuffix ends a call-block OPENER after the namespace
	// (`<｜DSML｜ calls>`), with the space the template renders.
	toolProtocolCallsSuffix = `\s*calls>`

	// toolProtocolToolNames are the tool identifiers a leaked call block can
	// name — the full toolset this harness advertises (Rule 3's seventeen plus
	// the screen verb). The MEASURED corpus emits `invoke name="bash"`; the list
	// exists because the same divergence can name any advertised tool, and a
	// detector that only knew one would miss the rest.
	toolProtocolToolNames = "read|write|edit|bash|code_search|keyword_search|web_search|web_fetch|git_blame|job|task|task_submit|memory|context_trim|vision_analyze|text2img|screen_capture|chat_surface"

	// toolProtocolLeakCorrectionMarker opens the one-shot corrective message, so
	// it is tellable apart from every other harness line in the transcript.
	toolProtocolLeakCorrectionMarker = "TOOL-PROTOCOL LEAK"

	// toolProtocolFence is the markdown fence. Content INSIDE a fence is a
	// literal sample, not a call attempt (see the header's criterion).
	toolProtocolFence = "```"

	// dsmlBarChars is the bar class the model varies: the full-width bar the
	// template uses and its half-width twin.
	dsmlBarChars = "｜|"
)

// dsmlWord is the namespace's WORD, derived from the marker internal/tokenizer
// owns (Rule 14: one definition, in the package every consumer can import,
// never re-typed here). Deriving it — rather than typing "DSML" a second time —
// is what keeps this file honest if the namespace ever changes.
var dsmlWord = strings.Trim(tokenizer.DSMLMarker, dsmlBarChars)

// toolProtocolCallOpener matches a call-block opener at ANY bar width:
//
//	<｜DSML｜ calls>        the harness's own spelling (two bars)
//	<｜｜DSML｜｜ calls>    the measured divergence (four bars)
//	<||DSML|| calls>      the same divergence typed half-width
//
// One pattern, because a detector keyed on the correct spelling is blind to
// exactly the malformed case it exists for.
var toolProtocolCallOpener = regexp.MustCompile(
	`[` + regexp.QuoteMeta(dsmlBarChars) + `]*` + regexp.QuoteMeta(dsmlWord) +
		`[` + regexp.QuoteMeta(dsmlBarChars) + `]*` + toolProtocolCallsSuffix)

// toolProtocolInvoke names a tool: `invoke name="bash"`, `invoke name='read'`,
// `invoke name=task`. It is the SECOND half of the signature — the half that
// separates a call the model meant to make from prose that quotes the syntax.
// The measured corpus writes the quoted form; the bare form is accepted too,
// because a model that has already left the protocol is not bound by its
// quoting conventions either.
var toolProtocolInvoke = regexp.MustCompile(`invoke name=["']?(` + toolProtocolToolNames + `)\b`)

// toolProtocolLeak reports whether a round's CONTENT is a tool call the model
// wrote as text instead of emitting through the structured channel, and returns
// the marker it found (for the refusal text).
//
// BOTH HALVES ARE REQUIRED: an opener (`<…DSML… calls>`) AND an invoke naming a
// TOOL. One half alone is prose — a console explaining the wire quotes the
// elements without naming a tool, and an answer that merely says "the namespace
// opens a calls element" opens one without invoking anything. Requiring the pair
// is what keeps this detector from firing on the legitimate answer to "what does
// a tool call look like?", which would teach the operator to ignore the error.
//
// THE ROUND MUST HAVE NO TOOL CALLS — checked first. A round that emitted a real
// tool_use may also carry protocol-looking text (a console printing a diff or a
// doc); the failure this detector exists for is precisely "zero tool_use blocks
// and the call is in the text".
func toolProtocolLeak(content string, toolCalls []deepseek.ToolCall) (string, bool) {
	if len(toolCalls) > 0 {
		return "", false
	}
	scanned := unfencedText(content)
	if !toolProtocolInvoke.MatchString(scanned) {
		return "", false
	}
	// The match IS the model's own spelling — the regexp's bracket and bar-run
	// groups consume exactly the characters it wrote — so the refusal quotes back
	// what an operator can recognize in their own scrollback, never a normalized
	// form. Measured: the four-bar leak matches as `｜｜DSML｜｜ calls>`.
	if m := toolProtocolCallOpener.FindString(scanned); m != "" {
		return m, true
	}
	return "", false
}

// unfencedText returns the content with every fenced region replaced by a space,
// so a marker inside a ``` sample cannot be mistaken for a call attempt. An
// UNCLOSED fence is treated as open to the end of the content: a model that
// started a sample there is not calling a tool, and erring this way costs a
// missed detection on a shape nobody measured (a call block written inside a
// broken fence) rather than a false refusal on a legitimate answer.
func unfencedText(content string) string {
	var b strings.Builder
	rest := content
	fenced := false
	for {
		i := strings.Index(rest, toolProtocolFence)
		if i < 0 {
			if !fenced {
				b.WriteString(rest)
			}
			return b.String()
		}
		if !fenced {
			b.WriteString(rest[:i])
		}
		b.WriteString(" ")
		fenced = !fenced
		rest = rest[i+len(toolProtocolFence):]
	}
}

// toolProtocolLeakCorrection is the ONE-SHOT corrective message injected when a
// round leaked a call block as content. It rides the EXISTING harness-message
// channel (a user message in Ctx.Messages, logged 1:1 to the session JSONL the
// way chatOpsEndTurnContinuation is) — never a new promptSection, never a new
// tool (Rule 3).
//
// It states what the harness OBSERVED (no tool ran) and what to do instead (emit
// the call through the structured channel), and it is bounded by construction:
// noteToolProtocolLeak latches it to ONCE per turn.
const toolProtocolLeakCorrection = harnessMessagePrefix + toolProtocolLeakCorrectionMarker +
	": your last message did NOT call a tool. It wrote a tool-call block as ordinary text, so nothing was executed " +
	"and the operator saw raw protocol markup instead of work happening. " +
	"If the work still needs doing, call the tool now through the STRUCTURED tool_use channel — do not write calls, " +
	"invoke elements or parameters into the message text. " +
	"If the work is finished, answer in prose with NO call markup."

// noteToolProtocolLeak latches the one-shot correction and reports whether this
// call is the one that may send it. The latch is per TURN (reset beside the
// other per-turn latches) because a persistent chat spans many turns on ONE
// Agent: a turn that already spent its shot must not be able to spend the next
// turn's.
func (a *Agent) noteToolProtocolLeak() bool {
	if a.toolProtocolLeakRetried {
		return false
	}
	a.toolProtocolLeakRetried = true
	return true
}

// resetToolProtocolLeakLatch arms the one-shot for the turn that is starting.
func (a *Agent) resetToolProtocolLeakLatch() { a.toolProtocolLeakRetried = false }

// toolProtocolLeakError is the NAMED failure of a turn that leaked a call block
// as content and did not recover after the one-shot correction. The wording
// carries the three facts an operator needs: what the model did, that nothing was
// executed, and that the session is still usable.
func toolProtocolLeakError(marker string) error {
	return fmt.Errorf("chat turn ended: TOOL-PROTOCOL LEAK — the model emitted call markup (%q) as MESSAGE TEXT with zero tool_use blocks, so nothing was executed; "+
		"it was re-asked once with a corrective message and leaked again. The markup may already have been DRAWN on the terminal — text streams as it arrives, so streaming cannot be retracted — "+
		"but it is not this turn's answer and the turn fails instead of ending as if answered. "+
		"This is a MODEL-side divergence from the tool protocol (the harness template spells the namespace `%s`, one bar each side), not a render defect: "+
		"the session is still open — send the request again, /clear to reset, or /quit to exit",
		strings.TrimSpace(marker), tokenizer.DSMLMarker)
}

// toolProtocolLeakNoToolsError is the same failure on the NO-TOOLS path
// (`gopi chat` without the tools flag), where there is no structured channel to
// route the call to. A retry could not help there — the corrective message would
// tell the model to call a tool the request does not advertise — so the turn is
// refused at once and the remedy is named.
func toolProtocolLeakNoToolsError(marker string) error {
	return fmt.Errorf("chat turn ended: TOOL-PROTOCOL LEAK — the model emitted call markup (%q) as MESSAGE TEXT, and this run advertises NO tools "+
		"(the plain chat path), so the call could not have executed anywhere. The markup may already have been DRAWN on the terminal — text streams as it arrives, so streaming cannot be retracted — "+
		"but it is not this turn's answer, and the turn FAILS here instead of ending as if answered; "+
		"start the console with the tools flag to give tool traffic a structured channel, then ask again",
		strings.TrimSpace(marker))
}
