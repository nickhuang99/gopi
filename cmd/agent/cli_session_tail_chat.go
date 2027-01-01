package main

// cli_session_tail_chat.go — THE CHAT LEG of `gopi session tail`: follow a
// RUNNING session's `session.jsonl` and draw each NEW turn in the chat
// surface's OWN rendering language, APPEND-ONLY (a scrolling transcript).
//
// WHY THIS LEG EXISTS (epic 01a2c4f6, following row 01a2c3d4). `gopi session
// tail` already had two views: the raw HTTP log through the replay canvas (raw
// leg) and a plain transcript from session.jsonl (log leg). The operator's
// complaint was that a live follow must look like the CHAT surface — its turn
// header, its layer gutters (▸ request, · reasoning, ▌ answer, ⚙ call, ↳
// result), its palette — and must SCROLL: new content is appended below the old,
// the old text stays on screen/scrollback (measured 2026-12-30: the raw leg
// repainted the whole screen every round, so the previous round's text vanished).
//
// WHAT IT SHARES (Rule 14 — one renderer, not a copy). The append-only stream
// comes from internal/replayplay's Scroller (scroll.go): one clear at open, a
// block header per round, rows appended one line at a time. The row cells are
// the SAME laid-out FrameRows the replay paints, built from the session events
// with the replay's own round labels (PROMPT: / THINKING: / TEXT: / ⚙ / ↳).
// The leg adds NO second renderer: it reads what the session recorded and hands
// rows to the Scroller exactly the way the raw leg does.
//
// WHAT IT READS. `session.jsonl` is the session's event timeline: a `user` row
// opens a TURN (the same predicate the log reader uses, sessionevent.
// IsTurnOpeningRow), then the assistant's `thinking` / `tool_use` blocks, the
// `tool_result` rows that answer them, and the assistant `text` blocks make up
// that turn's rows. A turn is printed when it has any body to show, and rows
// that arrive later for the LAST turn are appended (a streaming answer grows
// downward, never repainted).
//
// WHAT `--last N` MEANS HERE: the last N TURNS to backfill (the default is the
// SAME resume-ish window the log leg uses — the trailing turns). `--last 0`
// follows only what is appended from now on. The follow itself is read-only
// (O_RDONLY, the session directory is never written) and foreground (a poll loop
// in this process; Ctrl+C leaves it and the terminal is restored).

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/nickhuang99/gopi/internal/gopilog"
	"github.com/nickhuang99/gopi/internal/lineedit"
	"github.com/nickhuang99/gopi/internal/replayplay"
	"github.com/nickhuang99/gopi/internal/sessionevent"
)

// The chat leg's words (Rule 1b: the parser, the usage page and the notes
// reference these one spellings).
const (
	sessionTailFromChat = "chat"
	// sessionTailChatNoteFormat names the source the leg follows, on stderr.
	sessionTailChatNoteFormat = "%schat leg: %s — %s\n"
	// sessionTailChatDefaultTurns is how many trailing turns the chat leg
	// backfills when --last is not given (same resume-ish window as the log
	// leg: the newest turns the operator is waiting on).
	sessionTailChatDefaultTurns = 2
	// sessionTailChatTurnLabelFmt is the chat leg's block header: the session's
	// canonical turn number under the word TURN (sessionevent.CounterUnitTurnOne),
	// NEVER a window-local counter (Rule 1: the spelling is a constant).
	sessionTailChatTurnLabelFmt = sessionevent.CounterUnitTurnOne + " %d"
)

// chatLegRow is the subset of a session.jsonl row the chat leg consumes. The
// message content is decoded lazily per row type (a user prompt is a string, an
// assistant row is a block list).
type chatLegRow struct {
	Type      string          `json:"type"`
	Timestamp time.Time       `json:"timestamp"`
	Source    string          `json:"source,omitempty"`
	Message   chatLegMessage  `json:"message"`
	Raw       json.RawMessage `json:"-"`
}

// chatLegMessage mirrors gopilog.RawEvent.Message (role + raw content).
type chatLegMessage struct {
	Role    string          `json:"role,omitempty"`
	Content json.RawMessage `json:"content"`
}

// chatLegBlock is one assistant content block (thinking / text / tool_use).
type chatLegBlock struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	Thinking string          `json:"thinking,omitempty"`
	ID       string          `json:"id,omitempty"`
	Name     string          `json:"name,omitempty"`
	Input    json.RawMessage `json:"input,omitempty"`
}

// chatLegTurn accumulates one TURN's rows as its events arrive.
type chatLegTurn struct {
	index int
	label string
	rows  []replayplay.FrameRow
	// prompt is the turn-opening user text (its own row carries the gutter).
	opened bool
}

// chatLegState is the chat leg's cursor: the byte offset just past the last
// complete line consumed, the turn-opening rows seen so far, and what was
// already printed.
type chatLegState struct {
	path    string
	sc      *replayplay.Scroller
	scState replayplay.ScrollerState
	cols    int
	// off is the byte offset just past the last COMPLETE line consumed.
	off int64
	// turns holds the turns of this follow, in order (1 = the first backfilled).
	turns []*chatLegTurn
	// openTurn is the turn a `user` row most recently opened (the LAST one);
	// its rows keep growing until the next `user` row.
	openTurn *chatLegTurn
	// emitted is how many bytes of rows each turn already wrote (the Scroller's
	// own rowCount tracks the row axis; this is redundant but explicit).
	errw io.Writer
	// turnBase is how many canonical TURNS the session log held in the bytes
	// BEFORE this follow started (0 when it starts at the log's beginning). It
	// is what makes a block's header name the session's own turn number rather
	// than a window-local 1: a --last 5 window over a session at turn 1215 opens
	// on "turn 1211", not "turn 1" (gopilog.SessionTurnCountBefore — the same
	// predicate SessionTurns applies to the whole log).
	turnBase int
}

// sessionTailChatLeg follows `session.jsonl` and appends each turn's rows
// through replayplay's Scroller.
func sessionTailChatLeg(opts sessionTailOptions, target sessionTailTarget, out, errw io.Writer) int {
	if target.log == "" {
		fmt.Fprintf(errw, "%ssession %s has no session.jsonl to follow\n", sessionTailErrorPrefix, target.id)
		return chatExitFailed
	}
	if _, err := os.Stat(target.log); err != nil {
		fmt.Fprintf(errw, "%scannot read %s: %v\n", sessionTailErrorPrefix, target.log, err)
		return chatExitFailed
	}
	fmt.Fprintf(errw, sessionTailChatNoteFormat, sessionTailNotePrefix, target.log,
		"following session.jsonl, appending each turn in the chat surface's rendering language (read-only)")
	cols, _ := sessionTailCanvas(out)
	truecolor := true
	if f, ok := out.(*os.File); ok {
		truecolor = lineedit.ColourWanted(false, f) == lineedit.ColourOn
	}
	state := &chatLegState{
		path: target.log,
		sc:   replayplay.NewScroller(out, cols, truecolor, false),
		cols: cols,
		errw: errw,
	}
	backfill := sessionTailChatDefaultTurns
	if opts.hasLast {
		backfill = opts.last
	}
	if err := state.start(backfill); err != nil {
		fmt.Fprintf(errw, "%s%v\n", sessionTailErrorPrefix, err)
		return chatExitFailed
	}
	sig, stopSig := sessionTailSignalStop()
	defer stopSig()
	for {
		select {
		case <-sig:
			return chatExitOK
		default:
		}
		time.Sleep(opts.pace)
		if err := state.poll(); err != nil {
			fmt.Fprintf(errw, "%s%v\n", sessionTailErrorPrefix, err)
			return chatExitFailed
		}
	}
}

// start positions the follower and prints the backfilled turns.
func (s *chatLegState) start(backfill int) error {
	st, err := os.Stat(s.path)
	if err != nil {
		return fmt.Errorf("cannot measure %s: %w", s.path, err)
	}
	size := st.Size()
	if backfill == 0 {
		// Follow only what comes next: start at the current end of the file —
		// and number what comes next from the session's own turn count so far
		// (a turn appended to a 1215-turn session is turn 1216).
		if base, berr := gopilog.SessionTurnCountBefore(s.path, size); berr == nil {
			s.turnBase = base
		}
		s.off = size
		return nil
	}
	// Find the backfill-th-from-last turn-opening row inside a bounded tail
	// window, so a long log is not re-read whole.
	winStart := int64(0)
	if size > sessionTailLogScanBytes {
		winStart = size - sessionTailLogScanBytes
	}
	fromOff, err := sessionTailTurnWindowStart(s.path, winStart, size, backfill)
	if err != nil {
		return err
	}
	if base, berr := gopilog.SessionTurnCountBefore(s.path, fromOff); berr == nil {
		s.turnBase = base
	}
	s.off = fromOff
	return s.consumeTo(size)
}

// consumeTo reads the complete lines in [s.off, end), folds them into the
// turns, and appends any new rows through the Scroller.
func (s *chatLegState) consumeTo(end int64) error {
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
	changed := false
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
		if s.foldLine(line) {
			changed = true
		}
	}
	s.off = pos
	if !changed {
		return nil
	}
	return s.emit()
}

// foldLine folds one complete JSONL line into the current turn. It reports
// whether it added any content row.
func (s *chatLegState) foldLine(line []byte) bool {
	var row chatLegRow
	if json.Unmarshal(line, &row) != nil {
		return false
	}
	switch row.Type {
	case "user":
		text := sessionTailContentText(row.Message.Content)
		if text == "" {
			return false
		}
		src := row.Source
		if src == "" {
			src = "human"
		}
		if sessionevent.IsTurnOpeningRow(text, src) {
			s.openTurn = &chatLegTurn{
				index: len(s.turns) + 1,
				label: s.turnLabel(),
				rows:  s.chatPromptRows(text),
			}
			s.turns = append(s.turns, s.openTurn)
			return true
		}
		// A harness-injected user row inside a turn: keep it as a HARNESS row.
		if t := s.currentTurn(); t != nil {
			t.rows = append(t.rows, s.chatHarnessRows(text)...)
			return true
		}
		return false
	case "assistant":
		t := s.currentTurn()
		if t == nil {
			// A session that opened mid-assistant (a backfilled window with no
			// user row): synthesize a turn so the content is not lost.
			t = s.synthTurn()
		}
		before := len(t.rows)
		s.foldAssistantRows(t, row.Message.Content)
		return len(t.rows) > before
	case "tool_result":
		t := s.currentTurn()
		if t == nil {
			return false
		}
		before := len(t.rows)
		s.foldToolResultRows(t, row.Message.Content)
		return len(t.rows) > before
	}
	return false
}

// currentTurn is the turn a body row belongs to: the last one opened, else the
// last turn of the follow.
func (s *chatLegState) currentTurn() *chatLegTurn {
	if s.openTurn != nil {
		return s.openTurn
	}
	if len(s.turns) > 0 {
		return s.turns[len(s.turns)-1]
	}
	return nil
}

// synthTurn creates a turn for a body row that arrived without a user row.
func (s *chatLegState) synthTurn() *chatLegTurn {
	t := &chatLegTurn{
		index: len(s.turns) + 1,
		label: s.turnLabel(),
	}
	s.turns = append(s.turns, t)
	s.openTurn = t
	return t
}

// turnLabel is the block header of the turn about to be opened: the session's
// CANONICAL turn number — turnBase (the turns the log held before this window)
// plus the turns opened in it — under the word TURN.
//
// THE NUMBER IS THE ONE `gopi session log <id> --turns` PRINTS AND `--turn N`
// SELECTS (Rule 14: one axis, one spelling). The old label was
// len(s.turns)+1 — a window-local 1-based counter that told a reader following
// the tail of a 1215-turn session that the turn starting now was "turn 1".
func (s *chatLegState) turnLabel() string {
	return fmt.Sprintf(sessionTailChatTurnLabelFmt, s.turnBase+len(s.turns)+1)
}

// foldAssistantRows turns one assistant row's content blocks into rows: a
// `thinking` block becomes THINKING rows, a `tool_use` block becomes a ⚙ CALL
// row (its input spelled the way the replay's tool-call line is), and a `text`
// block becomes TEXT rows.
func (s *chatLegState) foldAssistantRows(t *chatLegTurn, content json.RawMessage) {
	if len(content) == 0 {
		return
	}
	var blocks []chatLegBlock
	if json.Unmarshal(content, &blocks) != nil {
		// A plain-string assistant content (a cooked answer): one TEXT block.
		var str string
		if json.Unmarshal(content, &str) == nil && strings.TrimSpace(str) != "" {
			t.rows = append(t.rows, s.chatTextRows(str, "text")...)
		}
		return
	}
	for _, b := range blocks {
		switch b.Type {
		case "thinking":
			if strings.TrimSpace(b.Thinking) != "" {
				t.rows = append(t.rows, s.chatTextRows(b.Thinking, "thinking")...)
			}
		case "text":
			if strings.TrimSpace(b.Text) != "" {
				t.rows = append(t.rows, s.chatTextRows(b.Text, "text")...)
			}
		case "tool_use":
			t.rows = append(t.rows, s.chatToolRows(b)...)
		}
	}
}

// foldToolResultRows turns one tool_result row into ↳ rows under the turn.
func (s *chatLegState) foldToolResultRows(t *chatLegTurn, content json.RawMessage) {
	if len(content) == 0 {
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
		t.rows = append(t.rows, s.chatTextRows(text, "tool_result")...)
	}
}

// chatPromptRows builds the turn-opening request rows: the `▸ ` gutter (the
// chat surface's LayerRequest marker) on a PROMPT role, wrapped to the canvas.
func (s *chatLegState) chatPromptRows(text string) []replayplay.FrameRow {
	return s.chatGutterRows(lineedit.RequestGutter, text, replayplay.RolePrompt)
}

// chatHarnessRows builds the harness-injected user rows under a dim HARNESS role.
func (s *chatLegState) chatHarnessRows(text string) []replayplay.FrameRow {
	return s.chatGutterRows(lineedit.ToolGutter, text, replayplay.RoleHarness)
}

// chatTextRows lays one text block out under a layer gutter: `· ` for thinking,
// `▌ ` for the answer text, `↳ ` for a tool result (the chat surface's own
// layer markers).
func (s *chatLegState) chatTextRows(text, kind string) []replayplay.FrameRow {
	switch kind {
	case "thinking":
		return s.chatGutterRows(lineedit.ThinkingGutter, text, replayplay.RoleThinking)
	case "tool_result":
		return s.chatGutterRows(lineedit.NoteContinuation, text, replayplay.RoleToolResult)
	default:
		return s.chatGutterRows(lineedit.TurnMarker, text, replayplay.RoleText)
	}
}

// chatToolRows builds the ⚙ call row for one tool_use block: the tool name and a
// one-line spelling of its input (the replay's ⚙ label, the chat surface's
// ToolGutter).
func (s *chatLegState) chatToolRows(b chatLegBlock) []replayplay.FrameRow {
	summary := chatLegToolSummary(b)
	text := lineedit.ToolGlyph + " " + b.Name
	if summary != "" {
		text += " " + summary
	}
	return s.chatGutterRows("", text, replayplay.RoleToolCall)
}

// chatGutterRows wraps text to the canvas with the given gutter on the FIRST row
// and a blank gutter of the same width on continuations (so a wrapped block
// keeps one left edge). When gutter is empty the text already carries its own
// mark (a tool row's ⚙).
func (s *chatLegState) chatGutterRows(gutter, text string, role replayplay.RowRole) []replayplay.FrameRow {
	if s.cols <= 0 {
		return nil
	}
	pad := strings.Repeat(" ", lineedit.DisplayWidth(gutter))
	var rows []replayplay.FrameRow
	for _, para := range strings.Split(text, "\n") {
		first := true
		for _, line := range lineedit.WrapToCols(para, s.cols-lineedit.DisplayWidth(gutter)) {
			g := gutter
			if !first {
				g = pad
			}
			first = false
			rows = append(rows, replayplay.FrameRow{Cells: g + line, Role: role})
		}
		if para == "" {
			rows = append(rows, replayplay.FrameRow{Cells: gutter, Role: role})
		}
	}
	return rows
}

// emit hands the turns built so far to the Scroller, which appends only what is
// new (a new turn's header + rows, or the rows a streaming turn added).
func (s *chatLegState) emit() error {
	rounds := make([]replayplay.ScrollRound, 0, len(s.turns))
	for _, t := range s.turns {
		rounds = append(rounds, replayplay.ScrollRound{Index: t.index, Label: t.label, Rows: t.rows})
	}
	_, err := s.sc.Append(&s.scState, rounds)
	return err
}

// poll reads any complete lines appended since the last poll.
func (s *chatLegState) poll() error {
	st, err := os.Stat(s.path)
	if err != nil {
		return fmt.Errorf("cannot measure %s: %w", s.path, err)
	}
	if st.Size() < s.off {
		// The file shrank: the session reopened its log (truncate + rewrite).
		// What was printed stays; the cursor restarts so new rows follow.
		fmt.Fprintf(s.errw, "%s%s\n", sessionTailNotePrefix, "the session reopened its log (the file shrank) — following from the start again")
		s.off = 0
		s.turns = s.turns[:0]
		s.openTurn = nil
	}
	return s.consumeTo(st.Size())
}

// chatLegToolSummary is a compact one-line spelling of a tool_use block's
// input: the first present field among command/path/query/topic, else the raw
// input trimmed — the same shape the replay's tool-call line shows, kept short
// so one call reads on one row.
func chatLegToolSummary(b chatLegBlock) string {
	if len(b.Input) == 0 {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(b.Input, &m) != nil {
		return ""
	}
	for _, k := range []string{"command", "path", "query", "topic", "pattern", "url"} {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return chatLegFirstLine(v)
		}
	}
	return ""
}

// chatLegFirstLine returns s's first line, trimmed to a one-row digest so a
// multi-line input does not blow the row budget.
func chatLegFirstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	r := []rune(strings.TrimSpace(s))
	const maxRunes = 80
	if len(r) > maxRunes {
		return string(r[:maxRunes]) + "…"
	}
	return string(r)
}

// sessionTailChatResolve refuses early when a target has no session.jsonl (the
// chat leg's only source): the same shape the log leg's own guard has.
func sessionTailChatResolve(target sessionTailTarget) error {
	if target.log == "" {
		return fmt.Errorf("session %s has no session.jsonl to follow", target.id)
	}
	return nil
}

// sessionTailPickLegChat decides whether the chat leg can be taken in a `--from
// auto` decision: a session whose log exists can always be followed by the chat
// leg. (Today `auto` picks raw/stream/log; the chat leg is an explicit
// `--from chat` choice, so this helper is only its resolvability check.)
func sessionTailPickLegChat(target sessionTailTarget) (string, bool) {
	if target.log == "" {
		return "", false
	}
	if _, err := os.Stat(target.log); err != nil {
		return "", false
	}
	return sessionTailFromChat, true
}

// chatLegReadHeader is unused by the turn builder (the user row carries the
// prompt) but kept for a caller that wants the session's identity line; it is
// deliberately tiny so the chat leg has no header parser of its own.
func chatLegReadHeader(path string) (map[string]any, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close() //stylegate:ignore a read-only open
	br := bufio.NewReaderSize(f, sessionTailHeaderMaxBytes)
	line, err := br.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return nil, err
	}
	var m map[string]any
	if json.Unmarshal(bytes.TrimRight(line, "\r\n"), &m) != nil {
		return nil, fmt.Errorf("session_start is not JSON")
	}
	return m, nil
}
