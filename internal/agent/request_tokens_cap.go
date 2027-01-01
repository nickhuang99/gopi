package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"

	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/deepseek"
	"github.com/nickhuang99/gopi/internal/thinkmode"
	"github.com/nickhuang99/gopi/internal/tokenizer"
)

// The SEND-TIME token ceiling: the last thing that happens to a request before
// it leaves the process is a count, and a request that does not fit is not
// sent.
//
// WHY THIS EXISTS AT ALL (the shape it closes, measured): every other size
// control in this package is a TRIGGER — trimContext fires on
// EstimatedTokens(), the fold fires on the same number, compaction fires on the
// same number. A trigger answers "should I shrink this?", never "may this go on
// the wire?" — so a single tool_result large enough to blow the window BETWEEN
// two rounds is assembled, sent, and charged for before anything notices, and the
// round is then thrown away. The gate below is the only place that asks the
// second question.
//
// THE TWO BASES HAVE CONVERGED, AND THE TWO QUESTIONS HAVE NOT. This gate asks
// the endpoint's own question through the official V4.1 template (request tokens,
// markers and all); the trigger asks "is the conversation too big to keep?".
// EstimatedTokens() was moved onto the embedded tokenizer in the same change that
// touched this file's neighbours, so a trigger no longer under-counts Chinese
// text — but it remains a different arithmetic from this one (a message-level
// count plus a recorded-measurement prefix), and a reader must not fold them
// together just because both say "tokenizer" now.

// RequestTokensCap is the DEFAULT ceiling on a request's prompt-side token count:
// a request counted above it is NOT sent.
//
// IT IS DERIVED FROM THE WINDOW, NOT RESTATED (the defect this closes). This
// constant used to be a second hardcoded 200000 beside DefaultContextWindow's
// own 200000, so the two agreed only by coincidence — and the coincidence was
// load-bearing: an operator who raised GOPI_CONTEXT_WINDOW to 400000 got a
// 400K compaction window and a 200K SEND ceiling, so a conversation that grew
// past 200K was refused by the gate no matter what the window said. That is the
// worst of both arrangements: the trigger stops compacting early (as asked) and
// the send path then refuses the very growth the window was raised to allow.
// Deriving the ceiling from the window keeps ONE number to configure.
//
// THE MARGIN IS ZERO ON PURPOSE. The ceiling's job is "do not send what the
// endpoint will refuse"; it is not a second, quieter compaction policy. A
// ceiling BELOW the window would re-introduce exactly the split above (the
// window says grow, the gate says stop), and a ceiling ABOVE it buys nothing —
// the compaction trigger at 0.75 × window fires well before either. So the
// default ceiling IS the window, and the operator who wants them apart sets
// GOPI_REQUEST_TOKEN_CAP explicitly (the send ceiling is the one knob that may
// be tighter than the window — a per-run choice, never the default).
const RequestTokensCap = DefaultContextWindow

// ErrRequestTokensOverCap is the sentinel a caller matches with errors.Is to
// tell "the prompt does not fit" apart from any other send failure.
var ErrRequestTokensOverCap = errors.New("request over the token cap")

// RequestTokenCapEnv overrides RequestTokensCap. It is read in exactly ONE
// place — requestTokensCap (below) — so the value that gates a send can never
// be decided by two different readers disagreeing (PROJECT.md Rule 2).
const RequestTokenCapEnv = "GOPI_REQUEST_TOKEN_CAP"

// requestTokensCap returns the ceiling in force. Three readings, in order:
//
//  1. RequestTokenCapEnv, when it names a positive integer — AN EXPLICIT VALUE
//     ALWAYS WINS, even when it is TIGHTER than the window. "Send less than you
//     let the history grow to" is a legitimate per-run choice, and it is the
//     escape hatch for a run that must prove the over-cap path.
//  2. Otherwise the LARGER of the compiled-in default and the window this run is
//     compacting against. This is what makes GOPI_CONTEXT_WINDOW /
//     --context-window a SINGLE knob: raising the window raises the ceiling with
//     it, so `--context-window 400000` no longer leaves the send gate parked at
//     200000 (the split this change closes — the trigger stopped compacting
//     early as asked, then the gate refused the very growth the raised window
//     allowed).
//  3. Otherwise the compiled-in default.
//
// WHY "LARGER OF", NOT "THE WINDOW ITSELF" — a measured regression, fixed here.
// Deriving the ceiling DOWNWARD from the window makes a small window inert in a
// way nothing asked for: a 1000-token window becomes a 1000-token ceiling, so
// the gate refuses every real prompt — including the ~45k-token system prompt
// alone — before the turn can reach the compaction trigger the small window was
// set to exercise. `TestWebWarningFrameCarriesContextPressure` is exactly that
// run (window 1000, one message, expecting "compression could not shorten" and
// an answer) and it went red: `counted=8801 cap=1000`. A ceiling whose job is
// "do not send what the endpoint will refuse" must never sit BELOW the
// compaction trigger of the window it is supposed to serve, and 0.75 × any
// window is always below that window. So the window can only RAISE the ceiling,
// never lower it; a run that genuinely wants a tighter one says so in the env.
func requestTokensCap(floor int) int {
	if n, err := strconv.Atoi(os.Getenv(RequestTokenCapEnv)); err == nil && n > 0 {
		return n
	}
	// An unreadable override is IGNORED (the default stands) rather than turning
	// the gate off — an unreadable ceiling must not silently mean "no ceiling"
	// (Rule 15).
	if floor > RequestTokensCap {
		return floor
	}
	return RequestTokensCap
}

// requestTokenExceeded reports the ONE decision this file makes: may a request
// whose prompt counts `counted` tokens be sent under `cap`? It is a named
// predicate rather than an inline comparison so the retry loop in chatOnce and
// the regression tests ask the same question (Rule 14).
func requestTokenExceeded(counted, cap int) bool { return counted > cap }

// RequestTokensOverCapError is the failure the gate reports. It names BOTH
// numbers — the count and the ceiling — because a refusal whose reader cannot
// tell "how far over" cannot act on it (Rule 15: never a silent or a vague
// failure), and it embeds ErrRequestTokensOverCap so a caller can classify it
// without matching prose.
//
// Blocker is the compression's own diagnosis of the part it could not shrink
// (blockerReport.sentence()). It is EMPTY when the caller has no diagnosis to
// give — the gate never manufactures one — and the error text then stays the
// two-number sentence it always was.
type RequestTokensOverCapError struct {
	Counted int
	Cap     int
	Blocker string
}

func (e *RequestTokensOverCapError) Error() string {
	base := fmt.Sprintf("request not sent: counted=%d cap=%d — the prompt is over the send-time token ceiling", e.Counted, e.Cap)
	if e.Blocker != "" {
		return base + "; " + e.Blocker
	}
	return base
}

// Unwrap makes errors.Is(err, ErrRequestTokensOverCap) answer for the typed
// error as well as for a bare sentinel.
func (e *RequestTokensOverCapError) Unwrap() error { return ErrRequestTokensOverCap }

// RequestTokenCount is the reading the gate takes and reports: the exact
// prompt-side token count of the request as it would go on the wire, the
// ceiling in force at the moment it was taken, and whether the two forbid the
// send.
type RequestTokenCount struct {
	Counted int
	Cap     int
	Over    bool
}

// countRequestTokens counts one built request the way the endpoint counts it:
// the system blocks, every message's content / tool_use input / tool_result
// payload, and the `tools` array, rendered through the official V4.1 chat
// template and encoded with the embedded BPE vocabulary
// (tokenizer.PromptTokensWith). The count is a MEASUREMENT, not an estimate.
//
// A counting FAILURE is an error, never a zero: a request that cannot be
// counted has not been shown to fit (Rule 15).
func countRequestTokens(req *deepseek.ClaudeRequest) (int, error) {
	if req == nil {
		return 0, fmt.Errorf("counting request tokens: nil request")
	}
	if config.LowMemory() {
		return estimateRequestTokensLowMemory(req), nil
	}
	tk, err := tokenizer.Default()
	if err != nil {
		return 0, fmt.Errorf("counting request tokens: %w", err)
	}
	schemas, err := requestToolSchemas(req.Tools)
	if err != nil {
		return 0, err
	}
	msgs, err := requestTokenizerMessages(req.Messages)
	if err != nil {
		return 0, err
	}
	n, err := tk.PromptTokensWith(requestSystemText(req.System), msgs, schemas, requestPromptOptions(req))
	if err != nil {
		return 0, fmt.Errorf("counting request tokens: %w", err)
	}
	return n, nil
}

// requestSystemText joins the request's system blocks the way the template
// renders them: one system message whose parts are separated by a blank line.
func requestSystemText(blocks []deepseek.ClaudeSystemBlock) string {
	if len(blocks) == 0 {
		return ""
	}
	out := ""
	for _, b := range blocks {
		if b.Type != "text" || b.Text == "" {
			continue
		}
		if out != "" {
			out += "\n\n"
		}
		out += b.Text
	}
	return out
}

// requestToolSchemas marshals each tool definition to the JSON the template
// renders. The definition is marshalled WITHOUT its cache marker: the marker
// is a cache-control hint this client attaches, not content the model reads,
// and counting it would price bytes the template never renders.
func requestToolSchemas(defs []deepseek.ClaudeToolDef) ([]json.RawMessage, error) {
	if len(defs) == 0 {
		return nil, nil
	}
	out := make([]json.RawMessage, 0, len(defs))
	for _, def := range defs {
		plain := def
		plain.CacheControl = nil
		b, err := json.Marshal(plain)
		if err != nil {
			return nil, fmt.Errorf("counting request tokens: tool %q: %w", def.Name, err)
		}
		out = append(out, b)
	}
	return out, nil
}

// requestTokenizerMessages maps the wire's message blocks onto the template's
// model: text stays text, an assistant's tool_use block becomes the template's
// call, a tool_result block keeps its payload, and a thinking block is the
// assistant's reasoning (the template renders it while thinking is on).
func requestTokenizerMessages(msgs []deepseek.ClaudeMessage) ([]tokenizer.Message, error) {
	out := make([]tokenizer.Message, 0, len(msgs))
	for _, m := range msgs {
		msg := tokenizer.Message{Role: m.Role}
		for _, bl := range m.Content {
			switch bl.Type {
			case "text":
				msg.Blocks = append(msg.Blocks, tokenizer.Block{Type: tokenizer.BlockText, Text: bl.Text})
			case "thinking":
				msg.Reasoning += bl.Thinking
			case "tool_use":
				args, err := json.Marshal(bl.Input)
				if err != nil {
					return nil, fmt.Errorf("counting request tokens: tool_use %q: %w", bl.Name, err)
				}
				msg.Blocks = append(msg.Blocks, tokenizer.Block{
					Type: tokenizer.BlockToolUse, Name: bl.Name, ID: bl.ID, Input: string(args),
				})
			case "tool_result":
				msg.Blocks = append(msg.Blocks, tokenizer.Block{
					Type: tokenizer.BlockToolResult, ID: bl.ToolUseID, Content: requestToolResultText(bl.Content),
				})
			}
		}
		out = append(out, msg)
	}
	return out, nil
}

// toolResultText flattens a tool_result payload, which is either a string or a
// list of content blocks; a list's text parts are joined with a blank line,
// which is what the template renders between them.
func requestToolResultText(v interface{}) string {
	switch c := v.(type) {
	case nil:
		return ""
	case string:
		return c
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(b, &blocks) != nil {
		return string(b)
	}
	out := ""
	for _, bl := range blocks {
		switch bl.Type {
		case "text", "":
			if out != "" {
				out += "\n\n"
			}
			out += bl.Text
		default:
			if out != "" {
				out += "\n\n"
			}
			out += "[Unsupported " + bl.Type + "]"
		}
	}
	return out
}

// requestPromptOptions derives the template's request-level switches. Thinking
// is ON unless the request explicitly disables it — the endpoint's own default
// (measured: a body with no `thinking` field is counted in thinking mode).
func requestPromptOptions(req *deepseek.ClaudeRequest) tokenizer.PromptOptions {
	opts := tokenizer.PromptOptions{Effort: tokenizer.DefaultEffort}
	if req.Thinking == nil || req.Thinking.Type != thinkmode.Disabled {
		opts.Thinking = true
	}
	if req.ReasoningEffort != "" {
		opts.Effort = tokenizer.EffortBudget(req.ReasoningEffort)
	}
	return opts
}

// checkRequestTokens is what the send path calls before every attempt: it
// counts the request, compares the count against the ceiling in force, and
// returns the reading. ON A READ IT IS PURE — it sends nothing.
func (a *Agent) checkRequestTokens(req *deepseek.ClaudeRequest) (RequestTokenCount, error) {
	cap := a.requestTokensCap()
	counted, err := countRequestTokens(req)
	if err != nil {
		return RequestTokenCount{Cap: cap}, err
	}
	return RequestTokenCount{Counted: counted, Cap: cap, Over: requestTokenExceeded(counted, cap)}, nil
}

// requestTokensCap is the Agent-level reading: the ceiling follows THIS run's
// window when the operator set no explicit override, so `--context-window X`
// and `GOPI_CONTEXT_WINDOW=X` move the send gate with the compaction trigger
// instead of leaving it parked at the compiled-in default.
func (a *Agent) requestTokensCap() int {
	if a == nil {
		return requestTokensCap(0)
	}
	return requestTokensCap(a.ContextWindow)
}

// requestBuilder builds the request one round would send. It is a function,
// not a value, because the gate may have to SHRINK the context and re-render:
// a request built before compaction describes a context that no longer exists.
type requestBuilder func() *deepseek.ClaudeRequest

// requestTokenCapRetries is how many times the gate re-renders and re-counts
// after shrinking the context before it refuses the send. ONE retry: the
// shrink path is the existing deterministic fold + compaction, and running it
// twice spends another summarizer round-trip to shrink what it already tried
// to shrink.
const requestTokenCapRetries = 1

// chatOnceGated is THE send path: every round of the task loop, the chat REPL
// and the chat-once turn goes through it, so a request that does not fit is
// refused wherever it was assembled from. It builds, counts, and — only when
// the count fits — sends.
//
// The retry chain, in order (and it is deliberately not longer):
//  1. count the request the caller's builder produces;
//  2. fits → send it (chatOnce: streaming, fallback, thinking budget);
//  3. over → shrink the context with the machinery that already exists
//     (fold old tool results, then LLM compaction, then the deterministic trim)
//     and re-render the request through the SAME builder;
//  4. still over → return *RequestTokensOverCapError naming counted and cap.
//
// NOTHING IS EVER SILENTLY DROPPED: every message count that leaves here either
// went on the wire or came back as a numbered error (Rule 15).
func (a *Agent) chatOnceGated(ctx context.Context, build requestBuilder, iter int) (*chatResult, error) {
	var last RequestTokenCount
	for attempt := 0; ; attempt++ {
		req := build()
		tc, err := a.checkRequestTokens(req)
		if err != nil {
			// A request that could not be COUNTED has not been shown to fit.
			// Refusing it is the only answer consistent with the gate's purpose
			// (and a counting failure is a real defect the operator must see).
			return nil, err
		}
		last = tc
		a.recordRequestTokens(tc)
		// A FITTING reading is NOT printed: the gate runs on every round of
		// every chat, and a line per round saying "this request fits" is noise
		// that buries the rounds where something actually happened. The reading
		// is not lost — recordRequestTokens above keeps it on the Context
		// (LastRequestTokenCount) and the status row renders it — and the
		// OVER path still prints its ⛔ line below and still returns a numbered
		// *RequestTokensOverCapError (Rule 15: no silent failure).
		if !tc.Over {
			// The crash dump's "last request" is the one that was actually
			// SENT — recorded here, where the send happens, so a request
			// re-rendered after a shrink is the one on record.
			a.lastClaudeRequest = req
			return a.chatOnce(ctx, req, iter)
		}
		// Remember the request the gate REFUSED, so a crash dump / digest
		// describes the bytes that were blocked rather than the ones a previous
		// round sent.
		a.lastClaudeRequest = req
		if attempt >= requestTokenCapRetries {
			break
		}
		if a.Logger != nil {
			a.Logger.Printf("⛔ request over the send-time cap (counted=%d cap=%d) — NOT sent; shrinking the context and retrying once", tc.Counted, tc.Cap)
		}
		if !a.shrinkForRequestCap(ctx, tc) {
			// The shrink path had nothing to work with: the context as it stands
			// is the smallest this run can send, and it still does not fit. The
			// last reading IS the number to report — recounting the identical
			// bytes would spend a full BPE pass to print the same integer.
			break
		}
	}
	// THE BLOCKER TRAVELS WITH THE REFUSAL. When the shrink path reported that a
	// compression had nothing to delete, its diagnosis (the fixed floor and the
	// protected tail, with their sizes) is the part the operator must read to
	// act — an error that only names counted/cap says "too big" and leaves the
	// reader to guess WHICH part is too big. Empty when the gate never asked a
	// compression (e.g. the retry budget was spent on a partial shrink), so the
	// two-number sentence is unchanged in that case.
	return nil, &RequestTokensOverCapError{Counted: last.Counted, Cap: last.Cap, Blocker: a.lastBlocker}
}

// shrinkForRequestCap is the ONE shrink step the send-time gate asks for: the
// request it just counted did not fit RequestTokensCap, so the context is
// compressed before the retry. It reports whether anything changed — the retry
// loop stops when it did not, because recounting the identical bytes would spend
// a full BPE pass to print the same integer.
//
// IT CALLS THE SAME FUNCTION THE ROUND BOUNDARY CALLS (context_compress.go's
// compressContext). Two reduction policies used to meet here — a fold, an
// LLM compaction and a fallback trim, each with its own threshold — so "the
// request did not fit" and "the window is full" could shrink the conversation in
// two different shapes and leave two different transcripts for the same number
// of tokens. There is one shape now: delete the oldest run, carry the notes back.
//
// WHAT IT DOES NOT DO: it does not change EstimatedTokens' arithmetic, and it
// does not pick its own threshold — the send-time gate has already decided that
// SOMETHING must shrink, and the waterline is the one the threshold path uses.
func (a *Agent) shrinkForRequestCap(ctx context.Context, measured RequestTokenCount) bool {
	if a == nil || a.Ctx == nil || a.ContextWindow <= 0 {
		return false
	}
	// THE READING TRAVELS WITH THE DEMAND. The gate has just counted this request
	// and found it over the ceiling; that number is the only one the operator's
	// notice may quote, because it is the number the REFUSAL is made on. Passing it
	// (rather than letting the compression re-derive one) is what keeps the gate's
	// "counted=N cap=M" line and the compression notice from printing two different
	// token counts for one request at one instant.
	return a.compressContext(compressReasonSendCap, &measured) > 0
}

// recordRequestTokens keeps the last reading the gate took, so a status row or
// a report can compare what the gate counted against what the row shows
// without re-counting (and without a second basis inventing its own number).
func (a *Agent) recordRequestTokens(tc RequestTokenCount) {
	if a == nil || a.Ctx == nil {
		return
	}
	a.Ctx.requestTokens = tc
	a.Ctx.requestTokensSet = true
}

// LastRequestTokenCount returns the gate's most recent reading and whether one
// was taken at all.
func (c *Context) LastRequestTokenCount() (RequestTokenCount, bool) {
	if c == nil || !c.requestTokensSet {
		return RequestTokenCount{}, false
	}
	return c.requestTokens, true
}

// estimateRequestTokensLowMemory is the LOW-MEMORY send-gate count: the same
// request the BPE would price, estimated through countTokens (chars/4, the
// announced tokenizer fallback) instead of loading the 35 MB embedded
// tokenizer. It is a DEGRADATION, opt-in with the low-memory switch, never the
// default path.
func estimateRequestTokensLowMemory(req *deepseek.ClaudeRequest) int {
	n := countTokens(requestSystemText(req.System))
	for _, m := range req.Messages {
		if m.Content != nil {
			n += countTokens(fmt.Sprint(m.Content))
		}
	}
	for _, t := range req.Tools {
		if b, err := json.Marshal(t); err == nil {
			n += countTokens(string(b))
		}
	}
	return n
}
