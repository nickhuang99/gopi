package replayplay

// scroll.go — THE APPEND-ONLY SCROLL BASE: render a round ONCE, as rows that
// stay where they were printed, instead of repainting a whole canvas.
//
// WHY IT EXISTS. Both `gopi session tail` legs that render a live session
// through the replay language used to call Follower.Frame(), which paints a
// WHOLE SCREEN (`groundSeq`'s \x1b[2J + one CUP+EL per row, internal/replayplay/
// render.go's Render). On a follower that is correct only until the second
// tick: every new round REPLACED the screen, so the previous round's text
// vanished and the operator saw the transcript being deleted and redrawn
// (measured 2026-12-30, row 01a2c4f5 — "gopi session tail … 画面里同一段 TEXT
// 出现两次、然后内容被删除重画").
//
// THE ANSWER IS ONE SHAPE, SHARED BY BOTH LEGS. A Scroller prints:
//
//	open:    one clear (CSI 2J, + home) — the ONLY one in the whole stream;
//	block:   a round header and its rows, each on its own line, emitted ONCE
//	         when that round first appears; Finish writes the closing rule;
//	grow:    rows a live round adds later (its answer streaming in) are
//	         appended below what it already showed — never a repaint.
//
// WHAT IT REUSES (Rule 14: one palette, not a copy). The rows a block is made
// of are the CALLER's laid-out FrameRows (roundRows for the raw leg, the chat
// leg's own turn rows from session.jsonl), and each row is coloured through
// the SAME palette mapping the full-screen renderer uses (roleHex — the
// replay's own colours for PROMPT / THINKING / TEXT / ⚙ / ↳). The block header
// is the chat surface's turn-header shape (lead rule, label, filling rule).
// This file adds NO second palette and NO second row lay-out; it only decides
// WHAT goes on a line and WHICH line a NEW round is appended at.
//
// ONE WRITER RULE. A newline is written as "\r\n" when the sink is a tty: the
// caller's raw mode has cleared OPOST (internal/lineedit/raw.go), so a bare
// "\n" moves down without returning the carriage and the appended rows would
// staircase to the right.

import (
	"io"
	"strconv"
	"strings"

	"github.com/nickhuang99/gopi/internal/lineedit"
	"github.com/nickhuang99/gopi/internal/sgr"
)

// The scroller's marks (Rule 1b: one spelling each; the tests and the header
// reference these, never a literal).
const (
	// scrollHeaderHalfMinCols is the width below which the block header drops
	// its rules and prints the bare label — the package's own threshold
	// (internal/replayplay's block header degrades the same way for a narrow
	// canvas).
	scrollHeaderHalfMinCols = 24
	// scrollHeaderMinCells is the width below which no rule is drawn at all.
	scrollHeaderMinCells = 8
	// scrollRuleMinCells is the fewest cells a closing rule run may occupy.
	scrollRuleMinCells = 4
	// scrollHeaderLeadCells is the lead-rule run of a degenerate header.
	scrollHeaderLeadCells = 2
	// scrollHeaderLead and scrollHeaderTail are the spaces between the label
	// and its rule (the chat surface's own turn header spacing).
	scrollHeaderLead = " "
	scrollHeaderTail = " "
	// scrollHeaderWord opens a block's header label.
	scrollHeaderWord = "turn "
)

// scrollOpenClear is the ONE clear a scroller writes, on its first block
// (CSI 2J + home; composed through internal/sgr, Rule 13/14).
var scrollOpenClear = sgr.EraseDisplaySeq() + sgr.CursorHomeSeq()

// ScrollerState is the per-stream position a Scroller keeps: which rounds were
// already emitted and how many of each round's rows are on the sink. It is a
// value the caller OWNS and hands back on each call, so a leg that rebuilds
// its view from a re-read log cannot double-print a round it already showed.
type ScrollerState struct {
	// opened reports the one clear has been written.
	opened bool
	// emitted is the highest 1-based round index already printed (0 = none).
	emitted int
	// rowCount is, per emitted round index (1-based), how many of that round's
	// rows have been written — the cursor a live round appends from.
	rowCount map[int]int
}

// Scroller renders round material as an APPEND-ONLY stream: header + rows per
// round, each round once, a growing last round appended below itself.
type Scroller struct {
	out       io.Writer
	newline   string
	cols      int
	pal       Palette
	truecolor bool
}

// NewScroller builds an append-only scroller writing to out for a canvas of
// cols columns. crlf must be true when the sink is a tty in raw mode (see the
// file header). cols <= 0 falls back to FallbackCols.
func NewScroller(out io.Writer, cols int, truecolor, crlf bool) *Scroller {
	if cols <= 0 {
		cols = FallbackCols
	}
	nl := "\n"
	if crlf {
		nl = "\r\n"
	}
	return &Scroller{
		out:       out,
		newline:   nl,
		cols:      cols,
		pal:       DefaultPalette(),
		truecolor: truecolor,
	}
}

// Open writes the one clear-screen and marks the stream opened. It is written
// at most ONCE per state, and only when at least one block follows — a
// follower that has nothing to show yet must not blank the operator's screen.
func (s *Scroller) Open(st *ScrollerState) error {
	if st.opened {
		return nil
	}
	st.opened = true
	if _, err := io.WriteString(s.out, scrollOpenClear); err != nil {
		return err
	}
	// The clear leaves the cursor at the home cell; the ground is painted the
	// replay's own so the cleared screen is not a different colour than the
	// transcript about to land on it (the full-screen renderer does the same
	// in groundSeq, without the erase).
	if _, err := io.WriteString(s.out, paintBackground(s.pal.Ground, s.truecolor)); err != nil {
		return err
	}
	return nil
}

// Round is one block to append: its 1-based index, its header label (the
// round's own Label), and its laid-out rows. It is the caller's material —
// Scroller never derives rows from a round itself (Rule 14: the material's
// lay-out is the caller's, the same rows Render would paint).
type ScrollRound struct {
	Index int
	Label string
	Rows  []FrameRow
}

// Append writes whatever is NEW about the rounds it is given, in order, and
// returns the byte count written (0 when nothing changed).
//
// A round with Index <= st.emitted is a round ALREADY started: only the rows
// beyond st.rowCount[Index] are written (a streaming answer's new rows). A
// round with Index > st.emitted gets its header (once) and all its rows. ONE
// trailing newline is never written twice: every row ends with s.newline, so
// an appended row simply lands under the last one.
func (s *Scroller) Append(st *ScrollerState, rounds []ScrollRound) (int, error) {
	if st.rowCount == nil {
		st.rowCount = map[int]int{}
	}
	total := 0
	for _, r := range rounds {
		if r.Index <= 0 || len(r.Rows) == 0 {
			continue
		}
		// A round becomes the newest one the moment it is appended; tracking the
		// HIGHEST emitted index is what lets a re-read material re-deliver rounds
		// 1..N without reprinting any of them.
		if r.Index > st.emitted {
			if err := s.Open(st); err != nil {
				return total, err
			}
			label := strings.TrimSpace(r.Label)
			if label == "" {
				label = scrollHeaderWord + strconv.Itoa(r.Index)
			}
			hdr := scrollBlockHeader(label, s.cols)
			if hdr != "" {
				n, err := s.writeLine(hdr)
				total += n
				if err != nil {
					return total, err
				}
			}
			st.emitted = r.Index
		}
		from := st.rowCount[r.Index]
		if from > len(r.Rows) {
			// The material shrank under us (a re-read from a rotated segment):
			// what was printed cannot be unprinted, so the cursor clamps to what
			// IS there rather than reprinting rows the sink already shows.
			from = len(r.Rows)
		}
		for i := from; i < len(r.Rows); i++ {
			n, err := s.writeRow(r.Rows[i])
			total += n
			if err != nil {
				return total, err
			}
		}
		st.rowCount[r.Index] = len(r.Rows)
	}
	return total, nil
}

// Finish closes the last block with a rule (the chat surface's EndTurn rule),
// so the next round's header is never flush against this one's last row. It is
// written only when something was printed and the rule is not already the last
// row written for st.emitted.
func (s *Scroller) Finish(st *ScrollerState) error {
	if !st.opened || st.emitted == 0 {
		return nil
	}
	_, err := s.writeLine(sgr.Seq(sgr.FgParams(sgr.DefaultFg)) + truncateCells(strings.Repeat(lineedit.TurnRuleGlyph, s.cols), s.cols) + sgr.Seq(sgr.ResetParams()))
	return err
}

// writeRow paints one FrameRow through the palette mapping the full-screen
// renderer uses (roleHex), then a newline. A row's recorded Runs (dump frames
// only) are not this path's business: every row here is a round's laid-out
// row, which has no recorded colour and is drawn by its Role.
func (s *Scroller) writeRow(row FrameRow) (int, error) {
	text := truncateCells(strings.TrimRight(row.Cells, " "), s.cols)
	seq := seqForHex(rowHex(row, FrameRound, s.pal), s.truecolor)
	return s.writeLine(seq + text + sgr.Seq(sgr.ResetParams()))
}

// writeLine writes one complete line — the line plus the newline — and reports
// the bytes written.
func (s *Scroller) writeLine(line string) (int, error) {
	n, err := io.WriteString(s.out, line+s.newline)
	return n, err
}

// scrollBlockHeader composes one block header line from a label — the SAME
// shape internal/lineedit's turn header draws for the chat surface: a lead
// rule, the label, a closing rule that fills the width, degrading to a bare
// label on a narrow canvas. It is composed here (not called from lineedit)
// because lineedit's own TurnHeader takes a TurnInfo ordinal and a prompt,
// while a scroll block's label is the replay material's round label.
func scrollBlockHeader(label string, cols int) string {
	if cols <= 0 {
		return ""
	}
	label = strings.TrimSpace(label)
	if cols < scrollHeaderMinCells {
		return truncateCells(label, cols)
	}
	if cols < scrollHeaderHalfMinCols {
		body := cols - lineedit.DisplayWidth(scrollHeaderLead)
		if body < scrollRuleMinCells {
			return truncateCells(label, cols)
		}
		lead := scrollHeaderLeadCells
		if room := body - lineedit.DisplayWidth(label); room < lead {
			lead = room
		}
		if lead < scrollHeaderLeadCells {
			return truncateCells(label, cols)
		}
		room := body - lead
		if room < 1 {
			return truncateCells(label, cols)
		}
		return strings.Repeat(lineedit.TurnRuleGlyph, lead) + scrollHeaderLead + truncateCells(label, room)
	}
	used := scrollRuleMinCells + lineedit.DisplayWidth(scrollHeaderLead) + lineedit.DisplayWidth(label) + lineedit.DisplayWidth(scrollHeaderTail)
	if used > cols {
		label = truncateCells(label, cols-scrollRuleMinCells-lineedit.DisplayWidth(scrollHeaderLead)-lineedit.DisplayWidth(scrollHeaderTail))
		if label == "" {
			return strings.Repeat(lineedit.TurnRuleGlyph, cols)
		}
		used = scrollRuleMinCells + lineedit.DisplayWidth(scrollHeaderLead) + lineedit.DisplayWidth(label) + lineedit.DisplayWidth(scrollHeaderTail)
	}
	tail := cols - used
	if tail < 1 {
		tail = 1
	}
	return strings.Repeat(lineedit.TurnRuleGlyph, scrollRuleMinCells) + scrollHeaderLead + label +
		scrollHeaderTail + strings.Repeat(lineedit.TurnRuleGlyph, tail)
}
