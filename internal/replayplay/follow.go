package replayplay

// follow.go — THE FOLLOW MODE OF THE REPLAY PLAYER: the same Render/Material
// machinery, driven by a LIVE source instead of a finished file.
//
// The operator's ask (row 01a2c3d4): read the raw log as it grows and draw the
// new rounds with the replay's own renderer — a follow is a MODE of the
// playback, not a second renderer.
//
// WHAT A FOLLOWER DOES. It holds a RawStream (rawstream.go) and paints the
// MATERIAL that stream produces through the SAME Render the Player uses. The
// differences from the Player are exactly the facts of a live source:
//
//   - THE MATERIAL GROWS. After each paint the follower calls stream.Refresh();
//     when the round count or the painted round's content changed it re-paints.
//     The view stays on the round the follower is at (the LAST one while
//     pinned — resume semantics) unless the operator moves with the keys the
//     Player already owns.
//   - THERE IS NO "END OF RECORDING". The Player pauses at the last round; the
//     follower says it is following and paints the next round as it lands.
//   - TERMINAL OWNERSHIP IS THE CALLER'S. Follower.Paint writes Render bytes to
//     an io.Writer and reads no keys: a tty caller (`gopi session tail`) owns
//     the terminal and drives ApplyKey; a test/writer caller gets the frames.
//
// THE KEYS ARE THE PLAYER'S OWN (KeyPause, KeyStepForward, KeyStepBack,
// KeyQuit, KeyHome, KeyEnd) — Follower.ApplyKey takes the decoded Key and
// answers whether to quit, so the bindings cannot drift between the two.

import (
	"fmt"
	"strings"
	"time"
)

// FollowDefaultPace is the default poll interval of a follow.
const FollowDefaultPace = 200 * time.Millisecond

// Follower drives the replay renderer over a LIVE raw-log stream. It is NOT
// safe for concurrent use: one follower owns one stream and one view.
type Follower struct {
	stream    *RawStream
	cols      int
	rows      int
	pal       Palette
	truecolor bool

	// index is the 1-based TURN/ROUND currently painted (1 = first). It starts
	// at the LAST round (resume semantics: the follower shows the newest thing
	// on the wire, not the whole file from its first round), and a new round
	// arriving while pinned advances it with the end.
	index int
	// pinned is true while the view follows the live tail (it was at the end
	// and the operator has not stepped away). A step back clears it, so a
	// round arriving later does not yank a view the operator moved.
	pinned bool
	// paused is the Player's pause state.
	paused bool
	// notice is the status-line message (the label is the default).
	notice string
	// ackRotations is the stream rotation count the follower last told about.
	ackRotations int
	// lastFingerprint is the painted frame's content signature: a quiet poll
	// (same round content) repaints nothing, so the screen does not flicker.
	lastFingerprint string
	// haveFingerprint says lastFingerprint was recorded by an earlier Refresh
	// (so a fresh follower's first Refresh reports changed=true: there is a
	// frame to paint).
	haveFingerprint bool
}

// NewFollower builds a follower over stream, with the palette and geometry the
// renderer will use. index starts at the stream's LAST round (or 1 when it
// holds none).
func NewFollower(stream *RawStream, cols, rows int, truecolor bool) *Follower {
	if cols <= 0 {
		cols = FallbackCols
	}
	if rows <= 0 {
		rows = FallbackRows
	}
	f := &Follower{
		stream:    stream,
		cols:      cols,
		rows:      rows,
		pal:       DefaultPalette(),
		truecolor: truecolor,
	}
	f.pinEnd()
	return f
}

// Rounds is the material's round count (the live count).
func (f *Follower) Rounds() int { return f.stream.Rounds() }

// Index is the 1-based round currently shown.
func (f *Follower) Index() int { return f.index }

// pinEnd points the view at the last round (or 1 when empty).
func (f *Follower) pinEnd() {
	f.index = f.stream.Rounds()
	if f.index < 1 {
		f.index = 1
	}
	f.pinned = true
}

// Refresh reads what was appended to the raw log and updates the view:
//   - a rotation into a new segment is noted on the status line and the rounds
//     already shown are kept (the stream appends them);
//   - a pinned view advances to a newly arrived last round (a PAUSED follower
//     stays put; resuming pins it back to the tail);
//   - it answers the material and whether the frame should be repainted (the
//     round count or the painted round's content changed, or a notice changed).
func (f *Follower) Refresh() (Material, bool) {
	// A Refresh error (the file vanished mid-poll) is returned as an empty
	// material with changed=false and kept as the notice — the caller prints
	// it and keeps polling (a transient rotation gap is not a fatal error).
	beforeRot := f.ackRotations
	if _, err := f.stream.Refresh(); err != nil {
		f.notice = "raw log: " + err.Error()
		m, _ := f.PaintState()
		return m, true
	}
	if r := f.stream.Rotations(); r > beforeRot {
		f.ackRotations = r
		f.notice = fmt.Sprintf("the raw log rotated — following the new segment (%d round(s) shown so far)", f.stream.Rounds())
	}
	n := f.stream.Rounds()
	if f.pinned && !f.paused && n > 0 {
		f.index = n
	}
	mat := f.MaterialView()
	fp := materialFingerprint(mat, f.index)
	changed := !f.haveFingerprint || fp != f.lastFingerprint
	f.lastFingerprint = fp
	f.haveFingerprint = true
	return mat, changed
}

// MaterialView builds the material as of now (without refreshing the stream).
func (f *Follower) MaterialView() Material { return f.stream.Material() }

// PaintState is MaterialView plus whether the painter would repaint — the
// spelling a caller that only wants the frame needs.
func (f *Follower) PaintState() (Material, bool) {
	mat := f.MaterialView()
	fp := materialFingerprint(mat, f.index)
	changed := !f.haveFingerprint || fp != f.lastFingerprint
	f.lastFingerprint = fp
	f.haveFingerprint = true
	return mat, changed
}

// Frame is the frame bytes for the current view (one full repaint).
//
// The notice rule: while the status line has no explicit notice, the painted
// round's own label is shown (the Player's rule); an empty material says it is
// waiting for the first round.
func (f *Follower) Frame() string {
	mat := f.MaterialView()
	if f.index < 1 {
		f.index = 1
	}
	f.lastFingerprint = materialFingerprint(mat, f.index)
	f.haveFingerprint = true
	turn, ok := mat.TurnAt(f.index)
	notice := f.notice
	if notice == "" {
		switch {
		case f.paused:
			notice = followPausedNotice
		case ok && turn.Label != "":
			notice = turn.Label
		case f.stream.Rounds() == 0:
			notice = followWaitingNotice
		}
	}
	return Render(RenderOptions{
		RoundIndex: f.index,
		RoundTotal: mat.PlayableUnits(),
		Round:      turn,
		Cols:       f.cols,
		Rows:       f.rows,
		Paused:     f.paused,
		Speed:      1,
		Source:     mat.Source,
		SessionID:  mat.SessionID,
		Notice:     notice,
		Palette:    f.pal,
		Truecolor:  f.truecolor,
	})
}

// ApplyKey applies one decoded key through the Player's own states and answers
// whether the follow should QUIT. It repaints nothing — the caller calls Frame
// after it (a key that changed nothing returns false and the caller decides).
func (f *Follower) ApplyKey(k Key) (quit bool) {
	switch k {
	case KeyQuit:
		return true
	case KeyPause:
		f.paused = !f.paused
		f.notice = ""
		if !f.paused {
			// Resuming returns to the live tail (a paused view may have been
			// left behind by rounds that arrived while paused).
			f.pinEnd()
			f.lastFingerprint = ""
			f.haveFingerprint = false
		}
	case KeyStepForward:
		f.step(+1)
	case KeyStepBack:
		f.step(-1)
	case KeyHome:
		if f.stream.Rounds() > 0 {
			f.index = 1
			f.pinned = false
			f.notice = ""
		}
	case KeyEnd, KeyJumpEnd:
		f.pinEnd()
		f.notice = ""
	case KeyHelp:
		f.notice = followKeyHint
	case KeyNone, KeyFaster, KeySlower, KeyScrollUp, KeyScrollDown, KeyPageUp, KeyPageDown:
		// The follower has no paging/speed (a live tail is already at 1x and
		// the last round is what it shows); an unbound key changes nothing.
	}
	return false
}

// step moves the view one round back/forward at the operator's request.
func (f *Follower) step(dir int) {
	n := f.stream.Rounds()
	if n <= 0 {
		return
	}
	next := f.index + dir
	switch {
	case next < 1:
		f.notice = followFirstNotice
		f.pinned = false
		return
	case next > n:
		f.notice = followLastNotice
		f.pinned = true
		return
	}
	f.index = next
	f.pinned = next == n
	f.notice = ""
}

// The follower's status-line notices (Rule 1b: one spelling each).
const (
	followWaitingNotice = "(waiting for the first round)"
	followPausedNotice  = "(paused — space to resume)"
	followFirstNotice   = "(first round)"
	followLastNotice    = "(last round — following the live tail)"
	followKeyHint       = "following — q quits, space pauses, ←/→ steps a round, Home returns to the live tail"
)

// PaceOrDefault returns d when positive, else FollowDefaultPace.
func PaceOrDefault(d time.Duration) time.Duration {
	if d <= 0 {
		return FollowDefaultPace
	}
	return d
}

// ScrollRounds is the APPEND-ONLY view of the follower's material: one
// ScrollRound per round the stream holds, in order, each carrying the round's
// own label and its laid-out rows (the SAME rows Render paints — the scroller
// only decides where each already-laid line goes). A leg hands it to a
// Scroller, which prints each block once and appends only rows that are new —
// so an earlier round's text stays on the screen instead of being repainted
// over (scroll.go).
func (f *Follower) ScrollRounds() []ScrollRound {
	mat := f.MaterialView()
	out := make([]ScrollRound, 0, len(mat.Turns))
	for i := range mat.Turns {
		t := mat.Turns[i]
		out = append(out, ScrollRound{Index: i + 1, Label: t.Label, Rows: t.Rows})
	}
	return out
}

// Append writes whatever is NEW about the follower's rounds to the scroll sink
// sc (through st, the caller's own cursor) and returns the byte count.
func (f *Follower) Append(sc *Scroller, st *ScrollerState) (int, error) {
	return sc.Append(st, f.ScrollRounds())
}

// materialFingerprint is a cheap content signature for the ONE round being
// painted plus the round count: two materials with the same fingerprint paint
// the same frame. It exists so a quiet poll does not repaint (flicker).
func materialFingerprint(m Material, index int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d|%d|", len(m.Turns), index)
	if index >= 1 && index <= len(m.Turns) {
		t := m.Turns[index-1]
		b.WriteString(t.Label)
		b.WriteByte('|')
		b.WriteString(t.Prompt)
		for _, x := range t.Text {
			b.WriteString(x)
			b.WriteByte('\n')
		}
		for _, x := range t.Thinking {
			b.WriteString(x)
			b.WriteByte('\n')
		}
		for _, c := range t.Calls {
			b.WriteString(c.Name)
			b.WriteString(c.InputRaw)
			b.WriteString(c.Result)
		}
		fmt.Fprintf(&b, "|%d", len(t.Rows))
	}
	return b.String()
}
