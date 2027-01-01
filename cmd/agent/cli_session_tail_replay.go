package main

// cli_session_tail_replay.go — THE REPLAY LEG of `gopi session tail`:
// `gopi session tail <id> --from replay` follows a RUNNING session by
// re-running its recorded turns on the REAL chat surface — the same draw path
// `gopi chat --replay` uses (cmd/agent/chat_replay.go).
//
// WHY THIS LEG EXISTS (epic 01a2c555; operator ruling 2026-12-30: "按照 gopi
// chat replay 这个方向去做…原样还原真实的 TUI 界面，就只是显示而已，跟实际运行
// 一模一样"). The `--from chat` leg (cli_session_tail_chat.go) composes its own
// rows from session.jsonl — a second row builder that drifts from the surface.
// This leg composes NOTHING: it builds the SAME `*chatInput` a chat run has
// (newChatInputWithPalette over the caller's terminal: the line editor, the
// reserved layout, the answer band, the palette), and drives it through the
// SAME `newChatTurnRenderer` the REPL's turn loop uses (chat_stream.go):
// BeginTurn → the turn's thinking / tool notes / answer deltas → Finish →
// EndTurn. What lands on the screen is what the chat surface draws, because it
// IS the chat surface drawing.
//
// WHAT REPLACES THE REPLAY DRIVER'S THREE SEAMS. `gopi chat --replay` takes
// the model, the tools and the operator out of the loop (see chat_replay.go's
// header). This leg takes the DRIVER out: nothing is typed into the editor and
// no stub answers — the session.jsonl rows are FED to the renderer directly,
// and the editor's read loop drains the queues (answer ops + notes) behind it.
//
// THE THREE CONSTRAINTS, each enforced here rather than promised:
//
//  1. READ-ONLY. session.jsonl is opened O_RDONLY; the session directory is
//     never written. The layout owns the screen it is drawn on (the caller's
//     terminal), not the session.
//  2. FOREGROUND, NO DAEMON (Rule 35). The follower polls in this process at
//     --pace; Ctrl-C (0x03 in raw mode, a SIGINT otherwise) ends the loop and
//     every exit leaves through the ONE restore: the layout is taken down
//     (input.CloseOut: scroll-region reset, cursor home, ED) and the terminal
//     is closed (term.Close restores the termios snapshot).
//  3. NON-TTY IS REFUSED, WITH THE BYTES EXPLICIT. A pipe cannot host the
//     layout (the editor's own modality check refuses it), and the reserved
//     layout's cursor/addressing sequences are meaningless in a pipe — so a
//     non-tty stdout is refused with a pointer to `--from chat` (the
//     append-only scroll leg), never a silent dump of SGR bytes.
//
// THE STARTING POINT IS THE LAST TURN (operator ruling: "是最后一个开始了").
// The follower scans the tail of the log for turn-opening user rows
// (sessionTailTurnWindowStart — the same predicate the log and chat legs
// use) and begins at the LAST one; the turns BEFORE it are not painted. The
// block number is the session's REAL turn ordinal: the window walk's last row
// index is resolved against the WHOLE log's turn count (chatTurnOrdinalAt,
// the same producer `session log --turns` numbers by), never a window-local
// counter (bug 01a2c54d's criterion).
//
// THE TWO ARTIFACTS IT NEVER TOUCHES: `gopi session replay`, `gopi chat
// --replay`, `gopi session tail --from raw|chat|stream|log` are unchanged.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/nickhuang99/gopi/internal/agent"
	"github.com/nickhuang99/gopi/internal/deepseek"
	"github.com/nickhuang99/gopi/internal/lineedit"
	"github.com/nickhuang99/gopi/internal/sessionevent"
)

// The replay leg's own words (Rule 1b: the parser, the usage page and the
// tests reference these one spellings).
const (
	sessionTailFromReplay = "replay"
	// sessionTailReplayNoteFormat names the source this leg follows, on stderr.
	sessionTailReplayNoteFormat = "%sreplay leg: %s — %s\n"
	// sessionTailReplayMinCols / Rows is the smallest terminal that can host
	// the chat surface's reserved layout — asked of lineedit, never guessed.
	sessionTailReplayMinRows = 8
)

// sessionTailReplayLeg follows session.jsonl and drives the REAL chat surface
// (editor + reserved layout + answer band) with each new turn's recorded rows.
func sessionTailReplayLeg(opts sessionTailOptions, target sessionTailTarget, out, errw io.Writer) int {
	logPath := target.log
	if logPath == "" {
		fmt.Fprintf(errw, "%ssession %s has no session.jsonl to follow\n", sessionTailErrorPrefix, target.id)
		return chatExitFailed
	}
	st, serr := os.Stat(logPath)
	if serr != nil {
		fmt.Fprintf(errw, "%scannot read %s: %v\n", sessionTailErrorPrefix, logPath, serr)
		return chatExitFailed
	}
	// THE TERMINAL IS REQUIRED. The layout is drawn on the caller's terminal;
	// a pipe gets a refusal that names the alternative, never bytes it cannot
	// interpret (the stream leg states the same rule for its own SGR frames).
	outFile, outIsFile := out.(*os.File)
	if !outIsFile || !lineedit.IsTerminal(outFile) {
		fmt.Fprintf(errw, "%sstdout is not a terminal — the replay leg draws the chat surface's reserved layout on a real terminal. For a pipe use `%s %s %s` (the append-only scroll leg)\n",
			sessionTailErrorPrefix, sessionTailSynopsis, sessionTailFromFlag, sessionTailFromChat)
		return chatExitFailed
	}

	// THE SESSION'S REAL TURN ORDINAL for the first painted turn: the log's
	// own total (the same producer `session log --turns` numbers by), and the
	// LAST turn-opening row in the bounded tail window is that last ordinal.
	size := st.Size()
	winStart := int64(0)
	if size > sessionTailLogScanBytes {
		winStart = size - sessionTailLogScanBytes
	}
	startOff, turnOrdinal, err := sessionTailReplayLastTurnWindow(logPath, winStart, size)
	if err != nil {
		fmt.Fprintf(errw, "%s%v\n", sessionTailErrorPrefix, err)
		return chatExitFailed
	}
	if opts.hasLast && opts.last > 1 {
		// --last N (N>1) is the explicit request to backfill N turns: the
		// window starts that many openings back and the ordinal moves back
		// accordingly. The default (and the operator's rule) is the LAST turn.
		off, ord, lerr := sessionTailReplayTurnWindow(logPath, winStart, size, opts.last)
		if lerr != nil {
			fmt.Fprintf(errw, "%s%v\n", sessionTailErrorPrefix, lerr)
			return chatExitFailed
		}
		startOff, turnOrdinal = off, ord
	}
	// nextOrd is the ordinal of the LAST turn already accounted for: the next
	// turn-opening row paints as nextOrd+1 (beginTurn's increment). With a
	// backfilled window whose first painted turn IS turnOrdinal, that is
	// turnOrdinal-1.
	nextOrd := turnOrdinal - 1
	if nextOrd < 0 {
		nextOrd = 0
	}
	if opts.hasLast && opts.last == 0 {
		// Follow only what is appended next, numbered from the log's own count.
		startOff = size
		n, cerr := chatTurnOrdinalAt(logPath)
		if cerr != nil {
			fmt.Fprintf(errw, "%s%v\n", sessionTailErrorPrefix, cerr)
			return chatExitFailed
		}
		nextOrd = n
	}

	// THE REAL CHAT SURFACE, built the way `gopi chat` builds it (the SAME
	// constructor: newChatInputWithPalette — editor, reserved layout, palette,
	// capability probe, signal capture). No dumper, no history, no replay mode:
	// this run is READ-ONLY of another session, and writes no session of its own.
	declared := lineedit.CapabilityForEnv(false, outFile)
	input, closeInput := newChatInputWithPalette(outFile, out, chatPrompt, false, nil, nil, declared)
	defer closeInput()
	if input == nil || !input.bandActive() {
		fmt.Fprintf(errw, "%sa terminal that cannot host the chat layout: %s\n", sessionTailErrorPrefix, chatInputNoLayoutReason(input))
		return chatExitFailed
	}
	// SIGINT/SIGTERM END THE FOLLOW — never a crash, never a raw terminal left
	// behind. The handler claims the signal so CaptureSignals' fatal path does
	// not re-raise; the loop below observes the flag and leaves through the
	// ONE restore (CloseOut + term.Close via the deferred closeInput).
	stop := make(chan struct{}, 1)
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	// THE EDITOR'S READ LOOP, running exactly as the REPL runs it: the band is
	// drawn by the read loop (answer ops and notes arrive through it), so the
	// loop must be running. It reads the terminal's keys; Ctrl-C arrives as the
	// 0x03 byte in raw mode and is answered here as the follower's stop, and
	// the loop's return then ENDS the follow (see the loop below) — so a human
	// pressing Ctrl-C leaves the terminal restored, with no signal machinery
	// involved.
	loopDone := make(chan struct{})
	go func() {
		defer close(loopDone)
		for {
			_, ok, kind, rerr := input.ReadLine()
			if rerr != nil {
				// A read error is not an end-of-input kind: the input layer
				// itself failed (the editor could not run), so the follow
				// stops through the SAME one channel rather than continuing to
				// poll a dead reader — the loop below leaves via the ONE
				// restore and reports the following as ended, never as a
				// crash (Rule 15: the error is observed, not discarded).
				select {
				case stop <- struct{}{}:
				default:
				}
				return
			}
			if !ok {
				if kind == chatEndKindInterrupt || kind == lineedit.EOFKindKey || kind == lineedit.EOFKindSource {
					select {
					case stop <- struct{}{}:
					default:
					}
				}
				return
			}
		}
	}()
	go func() {
		select {
		case <-sigCh:
			select {
			case stop <- struct{}{}:
			default:
			}
		case <-loopDone:
		}
	}()
	if input.term != nil {
		input.term.SetStopSignal(func() bool { return true })
	}
	fmt.Fprintf(errw, sessionTailReplayNoteFormat, sessionTailNotePrefix, logPath,
		"following session.jsonl on the chat surface's own renderer (read-only; Ctrl-C to stop)")

	state := &sessionTailReplayState{
		path:    logPath,
		out:     out,
		errw:    errw,
		input:   input,
		off:     startOff,
		nextOrd: nextOrd,
	}
	if err := state.consumeTo(size); err != nil {
		fmt.Fprintf(errw, "%s%v\n", sessionTailErrorPrefix, err)
		return chatExitFailed
	}
	for {
		select {
		case <-stop:
			return chatExitOK
		case <-loopDone:
			return chatExitOK
		case <-time.After(opts.pace):
		}
		if err := state.poll(); err != nil {
			fmt.Fprintf(errw, "%s%v\n", sessionTailErrorPrefix, err)
			return chatExitFailed
		}
	}
}

// sessionTailReplayLastTurnWindow finds the offset and REAL ordinal of the LAST
// turn-opening row in [winStart, size). It is the single-turn form of
// sessionTailReplayTurnWindow: no --last means the last turn only (the
// operator's rule), and the ordinal is the log's own total turn count (the
// `session log --turns` axis).
func sessionTailReplayLastTurnWindow(path string, winStart, size int64) (int64, int, error) {
	total, err := chatTurnOrdinalAt(path)
	if err != nil {
		return 0, 0, err
	}
	if total <= 0 {
		// No turn opens in the log yet: follow from the end and number the
		// first new row turn 1.
		return size, 0, nil
	}
	off, err := sessionTailTurnWindowStart(path, winStart, size, 1)
	if err != nil {
		return 0, 0, err
	}
	return off, total, nil
}

// sessionTailReplayTurnWindow is the --last N form: the window starting N
// turn-opening rows back and the FIRST row's real ordinal (total - N + 1).
func sessionTailReplayTurnWindow(path string, winStart, size int64, n int) (int64, int, error) {
	total, err := chatTurnOrdinalAt(path)
	if err != nil {
		return 0, 0, err
	}
	off, err := sessionTailTurnWindowStart(path, winStart, size, n)
	if err != nil {
		return 0, 0, err
	}
	ord := total - n + 1
	if ord < 1 {
		ord = 1
	}
	return off, ord, nil
}

// --- the follower state: rows off session.jsonl, straight into the renderer ---

// sessionTailReplayState is the replay leg's cursor and its open turn.
type sessionTailReplayState struct {
	path  string
	out   io.Writer
	errw  io.Writer
	input *chatInput
	// off is the byte offset just past the last COMPLETE line consumed.
	off int64
	// nextOrd is the ordinal the NEXT turn-opening row will carry.
	nextOrd int
	// open is the turn currently being painted, nil between turns.
	open *sessionTailReplayTurn
	// renderer is the REPL's own per-turn answer sink over the real band.
	renderer *chatTurnRenderer
	// firstDelta tracks whether the answer body of the open turn has begun.
}

// sessionTailReplayTurn is what the follower knows about the turn in flight.
type sessionTailReplayTurn struct {
	ordinal int
	opened  bool
}

// poll reads whatever was appended since the last poll.
func (s *sessionTailReplayState) poll() error {
	st, err := os.Stat(s.path)
	if err != nil {
		return fmt.Errorf("cannot measure %s: %w", s.path, err)
	}
	if st.Size() < s.off {
		// The file shrank (a session reopened its log): keep what is printed
		// and follow the new writes from the start; the ordinal restarts from
		// the log's own count.
		fmt.Fprintf(s.errw, "%s%s\n", sessionTailNotePrefix, "the session reopened its log (the file shrank) — following from the start again")
		s.off = 0
	}
	return s.consumeTo(st.Size())
}

// consumeTo reads the complete lines in [s.off, end) and feeds each to the
// renderer.
func (s *sessionTailReplayState) consumeTo(end int64) error {
	if end <= s.off {
		return nil
	}
	f, err := os.Open(s.path)
	if err != nil {
		return fmt.Errorf("cannot open %s: %w", s.path, err)
	}
	defer f.Close() //stylegate:ignore a read-only open
	if _, serr := f.Seek(s.off, io.SeekStart); serr != nil {
		return fmt.Errorf("cannot seek %s: %w", s.path, serr)
	}
	buf := make([]byte, end-s.off)
	n, rerr := io.ReadFull(f, buf)
	if rerr != nil && rerr != io.ErrUnexpectedEOF && rerr != io.EOF {
		return fmt.Errorf("cannot read %s: %w", s.path, rerr)
	}
	buf = buf[:n]
	pos := s.off
	for len(buf) > 0 {
		idx := bytes.IndexByte(buf, '\n')
		if idx < 0 {
			// An unterminated trailing line: the writer is mid-line.
			break
		}
		line := buf[:idx]
		buf = buf[idx+1:]
		pos += int64(len(line)) + 1
		if len(line) == 0 {
			continue
		}
		if ferr := s.foldLine(line); ferr != nil {
			return ferr
		}
	}
	s.off = pos
	return nil
}

// foldLine feeds ONE complete session.jsonl line into the chat surface.
func (s *sessionTailReplayState) foldLine(line []byte) error {
	var row chatLegRow
	if json.Unmarshal(line, &row) != nil {
		return nil
	}
	switch row.Type {
	case "user":
		text := sessionTailContentText(row.Message.Content)
		if text == "" {
			return nil
		}
		src := row.Source
		if src == "" {
			src = "human"
		}
		if sessionevent.IsTurnOpeningRow(text, src) {
			s.beginTurn(text)
			return nil
		}
		// A harness-injected user row inside a turn: no new turn, and the chat
		// surface does not draw these as a band row either (they are agent
		// prompts, not the operator's words).
		return nil
	case "assistant":
		s.foldAssistant(row.Message.Content)
		s.flushTurn()
		return nil
	case "tool_result":
		s.foldToolResult(row.Message.Content)
		s.flushTurn()
		return nil
	}
	return nil
}

// beginTurn opens ONE turn on the real renderer, numbered with the session's
// own ordinal.
func (s *sessionTailReplayState) beginTurn(prompt string) {
	// A turn that was still open when the next user row lands is closed first
	// (the surface's own EndTurn rule), exactly as a real turn boundary does.
	if s.open != nil {
		s.endTurn()
	}
	s.nextOrd++
	s.open = &sessionTailReplayTurn{ordinal: s.nextOrd}
	s.renderer = newChatTurnRenderer(s.input)
	s.renderer.BeginTurn(s.nextOrd, sessionTailReplayPromptLabel(prompt))
	s.open.opened = true
	s.input.PublishStatus()
}

// flushTurn commits whatever the renderer has in flight (Finish) so each
// recorded row's tail is on the band immediately — the same call the REPL makes
// at a turn's own tail (cli_chat.go's `renderer.Finish() // never drop the tail
// of the answer`). Without it a row that arrived with no trailing newline
// would sit on the live row until the next turn's header scrolled it.
func (s *sessionTailReplayState) flushTurn() {
	if s.open == nil || s.renderer == nil {
		return
	}
	s.renderer.Finish()
	s.input.PublishStatus()
}

// endTurn closes the open turn with the surface's own EndTurn rule.
func (s *sessionTailReplayState) endTurn() {
	if s.open == nil || s.renderer == nil {
		s.open = nil
		return
	}
	s.renderer.Finish()
	s.renderer.EndTurn()
	s.open = nil
	s.renderer = nil
	s.input.PublishStatus()
}

// foldAssistant feeds an assistant row's content blocks to the open turn's
// renderer: thinking → Thinking, tool_use → the surface's tool row (the same
// termToolRow the REPL's OnToolEvents callback draws), text → Write deltas.
func (s *sessionTailReplayState) foldAssistant(content json.RawMessage) {
	if s.open == nil || s.renderer == nil || len(content) == 0 {
		return
	}
	var blocks []chatLegBlock
	if json.Unmarshal(content, &blocks) != nil {
		var str string
		if json.Unmarshal(content, &str) == nil && strings.TrimSpace(str) != "" {
			s.renderer.Write(str)
		}
		return
	}
	// A HELD TEXT BLOCK: the chat surface streams an assistant message's TEXT
	// only AFTER the message's tool calls have returned their results (the agent
	// loop announces a tool_use, runs the tool, feeds it back, and only then
	// streams the final answer text). A recorded row carries blocks in a
	// different order — `thinking` + `tool_use` share a row, and the `text`
	// lands in a LATER assistant row after the tool_result — but a row that
	// itself carries text ALONGSIDE a tool call would otherwise paint the answer
	// above the call. Text is therefore held until the message's blocks are done
	// and written last, which is the surface's own order.
	var held []string
	for _, b := range blocks {
		switch b.Type {
		case "thinking":
			if strings.TrimSpace(b.Thinking) != "" {
				s.renderer.Thinking(b.Thinking)
				s.renderer.Write("\n")
			}
		case "text":
			if b.Text != "" {
				held = append(held, b.Text)
			}
		case "tool_use":
			s.drawToolUse(b)
		}
	}
	for _, text := range held {
		s.renderer.Write(text)
	}
}

// drawToolUse draws one tool_use block as the chat surface's durable tool row:
// the SAME termToolRow + NoteRuns path the REPL's OnToolEvents callback uses
// (cli_chat.go "Tool activity goes to the status line … AND into the answer
// band as a durable row"), over a ToolEvent built from the recorded block.
func (s *sessionTailReplayState) drawToolUse(b chatLegBlock) {
	if s.open == nil || s.renderer == nil {
		return
	}
	args := map[string]interface{}{}
	if len(b.Input) > 0 {
		if err := json.Unmarshal(b.Input, &args); err != nil {
			args = map[string]interface{}{}
		}
	}
	tc := deepseek.ToolCall{ID: b.ID, Name: b.Name, Arguments: args}
	ev := agent.ToolCallEvent(tc)
	// THE PRODUCTION SEAM: the REPL's OnToolEvents callback draws this row with
	// input.WriteToolRowRuns (lineedit_wire.go), which queues the row on the
	// SAME band and WAITS for the read loop to commit it — so the row lands in
	// the order the recorded events arrived, and a later answer block cannot
	// overtake a queued note.
	runs := termToolRuns(termToolRow(ev, s.input.tool), nil)
	_ = s.input.WriteToolRowRuns(runs)
}

// foldToolResult draws the recorded tool result digest row — the `↳` half of
// the surface's tool-row family — through the same renderer.ToolRow seam.
func (s *sessionTailReplayState) foldToolResult(content json.RawMessage) {
	if s.open == nil || s.renderer == nil || len(content) == 0 {
		return
	}
	var blocks []struct {
		Type    string          `json:"type"`
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		return
	}
	for _, b := range blocks {
		if b.Type != "tool_result" {
			continue
		}
		text := ""
		var str string
		if json.Unmarshal(b.Content, &str) == nil {
			text = str
		} else {
			var inner []struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(b.Content, &inner) == nil {
				for _, x := range inner {
					text += x.Text
				}
			}
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		// The result row is a `↳ result …` digest (termToolRow's result arm),
		// which the surface draws with the dim echo style. The recorded result
		// carries no tool name on this row (the tool_result block names only
		// its tool_use_id), so the row is composed through the SAME termToolRow
		// with an empty name — the glyph and the text still tell the reader
		// this is what a tool answered.
		ev := agent.ToolEvent{Kind: agent.ToolEventKindResult, Summary: agent.ToolResultDigest(text, termToolResultMaxRunes)}
		runs := termToolRuns(termToolRow(ev, s.input.tool), nil)
		_ = s.input.WriteToolRowRuns(runs)
	}
}

// sessionTailReplayPromptLabel is the prompt label a turn header carries: the
// first line of the operator's recorded text, bounded so a briefing-sized turn
// does not print its whole body in the header.
func sessionTailReplayPromptLabel(text string) string {
	t := strings.TrimSpace(text)
	if i := strings.IndexByte(t, '\n'); i >= 0 {
		t = strings.TrimSpace(t[:i])
	}
	r := []rune(t)
	const maxRunes = 80
	if len(r) > maxRunes {
		return string(r[:maxRunes]) + "…"
	}
	return t
}
