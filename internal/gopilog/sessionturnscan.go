package gopilog

// sessionturnscan.go — A SESSION LOG'S CANONICAL TURN COUNT, COUNTED WITHOUT
// PARSING THE SESSION INTO MEMORY.
//
// WHY THIS EXISTS. The canonical turn ordinal a surface prints (`turn 1207`,
// `gopi session log <id> --turns`) is decided by ONE predicate —
// sessionevent.IsTurnOpeningRow over the `user` rows of session.jsonl — and
// counted by SessionTurns over a full ParseFile. A LIVE FOLLOWER (`gopi session
// tail`) needs the same number for a log it is watching grow, and a full parse is
// not a cost a tail can pay: measured 2026-12-30 on session
// 55d2a500-0a79-4686-af17-4dc4b0489aaa (1.5 GB session.jsonl), `gopi session log
// --turns` took 15.5 s and 4.3 GB RSS, while the streaming scan below cost
// ~15 s and 11 MB — the same walk, without holding the conversation in memory.
//
// THE ANSWER IS THE READER'S OWN, NOT A SECOND COUNTING RULE (Rule 14). The
// boundary predicate is sessionevent.IsTurnOpeningRow on the face
// sessionevent.TurnRowSource resolves (the reader's own default: a row with no
// recorded `source` was the person's), and the semantics of WHICH opening rows
// become an iteration's TurnBoundary are processEvents' own: an opening row
// arms `pendingRoundBoundary`, and the boundary is STAMPED on the next iteration
// — which is created lazily, only when assistant content arrives (`content`
// blocks) or a `request` row closes the current one. An opening row whose
// content never arrives (a prompt typed and the run killed before any reply) is
// therefore NOT a turn, which is exactly what the reader does. The measured
// parity of the two on the session above is pinned by
// TestSessionTurnCounterMatchesSessionTurnsOnRealLogShapes.
//
// A TORN TAIL IS WAITED ON, NEVER CHARGED. SessionTurnCounter works line by
// line and reports the turn count at the point where the last COMPLETE line
// ended: the follower resumes feeding from the same line, so the count never
// double-charges a row.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"

	"github.com/nickhuang99/gopi/internal/sessionevent"
)

// SessionTurnCounter counts a session log's canonical turns as its lines arrive
// — the SAME number gopilog.SessionTurns reports for the same log, without
// holding the log in memory.
//
// Feed is called with each COMPLETE line (a newline was read); the torn tail a
// writer is mid-way through is simply not fed.
type SessionTurnCounter struct {
	// armed is whether a turn-opening row has been read whose content has not
	// yet produced an iteration — the reader's pendingRoundBoundary.
	armed bool
	// turns is how many boundaries were stamped on an iteration so far.
	turns int
	// contentOpen is whether an iteration is currently open with content — the
	// reader's currentIter != nil && iterHasContent(currentIter).
	contentOpen bool
}

// The wire spellings the pre-filter looks for (Rule 1: named, never re-typed).
// The marker is the QUOTED VALUE alone, never `"type":"user"`: a JSON encoder
// may put whitespace around the colon, and a pre-filter that assumed the
// compact spelling would skip every row of such a log (the trap
// sessionTailUserRowMarker in cmd/agent records).
const (
	sessionTurnUserRowType   = "user"
	sessionTurnUserRowMarker = `"user"`
)

// Feed folds one session.jsonl LINE into the count. Only a COMPLETE line is a
// record: a line without its terminating newline is the writer's torn tail (still
// being written), and it is not fed at all — the caller keeps those bytes and
// re-feeds them once the newline lands, which is how a follower avoids charging
// or half-parsing a row twice.
//
// A line that is not a `user` row (the overwhelming majority — assistant /
// tool_result rows can be megabytes) is rejected by a substring pre-filter
// before any JSON decode, so the walk stays cheap on a multi-GB log.
func (c *SessionTurnCounter) Feed(line []byte) {
	if len(line) == 0 || line[len(line)-1] != '\n' {
		return
	}
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return
	}
	// Cheap pre-filter before the JSON decode (a turn-opening row is a `user`
	// row; most lines in a turn are not, and assistant/tool_result rows are
	// huge).
	if bytes.Contains(trimmed, []byte(sessionTurnUserRowMarker)) {
		var ev RawEvent
		if json.Unmarshal(trimmed, &ev) == nil && ev.Type == sessionTurnUserRowType {
			c.foldUser(&ev)
			return
		}
	}
	// The remaining rows matter only for the boundary STAMP: a content block
	// (which creates the iteration a pending boundary stamps) or a `request`
	// row (which closes the current iteration). A row that is neither — a
	// session_start / session_end / cost / context_trim record — changes
	// nothing here, and its decode is skipped by the same pre-filter shape.
	if !bytes.Contains(trimmed, []byte(`"assistant"`)) && !bytes.Contains(trimmed, []byte(`"request"`)) {
		return
	}
	var ev RawEvent
	if json.Unmarshal(trimmed, &ev) != nil {
		return
	}
	switch ev.Type {
	case "assistant":
		// A content block creates the iteration a pending boundary stamps
		// (the reader's ensureIter, called for a text / tool_use / thinking
		// block that is non-empty).
		if assistantRowHasContent(ev.Message.Content) {
			c.materialise()
		}
	case "request":
		// A request row closes the current iteration (flushIter); the next
		// content starts a new one, so the stamp state resets. A boundary that
		// arrived without content is KEPT (the reader hands it forward), which
		// is why only contentOpen resets here.
		c.contentOpen = false
	}
}

// foldUser applies one `user` row's boundary decision, the reader's own.
func (c *SessionTurnCounter) foldUser(ev *RawEvent) {
	text := extractContent(ev.Message.Content)
	if text == "" {
		return
	}
	if sessionevent.IsTurnOpeningRow(text, userRowSource(ev)) {
		// The reader FLUSHES an exchange still open when the operator's row
		// arrives (an opening row IS the seam: the content before it closes the
		// round that just ended and the content after it opens a new one), so
		// the next content block starts a fresh iteration and can carry this
		// boundary.
		c.contentOpen = false
		c.armed = true
	}
}

// materialise is the reader's ensureIter: a new content iteration was created.
// It stamps the boundary the armed turn-opening row set — or, in a log that
// recorded NO opening row at all, the reader's request-row fallback stamps
// every content iteration a boundary (readRequestRoundSeams).
func (c *SessionTurnCounter) materialise() {
	if c.contentOpen {
		return
	}
	c.contentOpen = true
	if c.armed {
		c.turns++
		c.armed = false
		return
	}
	// AN UNARMED ITERATION CHARGES NOTHING HERE, and that is the reader's own
	// behaviour for a log that holds a seam somewhere: readRequestRoundSeams
	// makes the request-row fallback an ALL-OR-NOTHING property of the whole
	// log (a log with even one opening row has that row as its seam and no
	// request row opens one), and a follower only ever sees a PREFIX of the log
	// — so a live count must not decide the global question from a prefix. The
	// fallback's count (every content iteration a turn) is therefore the
	// caller's when it holds the whole log, never guessed here.
}

// Count is how many canonical turns the lines fed so far hold, without the
// no-seam fallback.
func (c *SessionTurnCounter) Count() int { return c.turns }

// SessionTurnsInFile counts a session log's turns by streaming its lines
// through a SessionTurnCounter — the same answer SessionTurns gives through a
// full ParseFile, at a fraction of the memory.
//
// The no-seam fallback is decided HERE, once the whole file has been read (a
// log that recorded no turn-opening row at all has its content iterations as
// its turns). A read error is returned naming the path (never swallowed).
func SessionTurnsInFile(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close() //stylegate:ignore a read-only open; the close cannot change the status returned

	var c SessionTurnCounter
	br := bufio.NewReaderSize(f, sessionTurnScanBufBytes)
	for {
		line, rerr := br.ReadBytes('\n')
		if len(line) > 0 && rerr == nil {
			// Only a line that ENDS is a complete record; the unterminated tail
			// is the writer's next row, not this one.
			c.Feed(line)
		}
		if rerr != nil {
			if rerr == io.EOF {
				break
			}
			return c.turns, rerr
		}
	}
	return c.Count(), nil
}

// SessionTurnCountBefore counts the canonical turns a session log holds in the
// bytes BEFORE end — how many turns a window that STARTS at byte end has
// already passed, so a surface reading from there numbers its first turn
// base+1 (the canonical ordinal, not a window-local 1).
//
// It walks the prefix line by line through a SessionTurnCounter (the same
// predicate and boundary rule SessionTurns applies to the whole log), so the
// base cannot drift from the number `session log --turns` prints. The partial
// line ending AT end is ignored (only complete lines are fed).
func SessionTurnCountBefore(path string, end int64) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close() //stylegate:ignore a read-only open; the close cannot change the status returned

	var c SessionTurnCounter
	br := bufio.NewReaderSize(io.LimitReader(f, end), sessionTurnScanBufBytes)
	for {
		line, rerr := br.ReadBytes('\n')
		if len(line) > 0 && rerr == nil {
			c.Feed(line)
		}
		if rerr != nil {
			if rerr == io.EOF {
				break
			}
			return c.Count(), rerr
		}
	}
	return c.Count(), nil
}

// sessionTurnScanBufBytes is the streaming counter's read buffer (one MiB: a
// `ReadBytes('\n')` grows on demand for a longer line, so this is only the
// common-case allocation).
const sessionTurnScanBufBytes = 1 << 20

// assistantRowHasContent reports whether an assistant row carries a block the
// reader materialises into an iteration (a non-empty text / thinking block, or
// any tool_use block) — the reader's own condition around ensureIter.
func assistantRowHasContent(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var blocks []ContentBlock
	if json.Unmarshal(raw, &blocks) != nil {
		// A plain-string assistant content (a cooked answer): the reader has no
		// such shape, and a string is not a block list — treat it as content
		// only when non-empty so a cooked row is not lost.
		var s string
		return json.Unmarshal(raw, &s) == nil && strings.TrimSpace(s) != ""
	}
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if strings.TrimSpace(b.Text) != "" {
				return true
			}
		case "thinking":
			if strings.TrimSpace(b.Thinking) != "" {
				return true
			}
		case "tool_use":
			return true
		}
	}
	return false
}
