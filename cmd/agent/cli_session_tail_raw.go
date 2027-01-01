package main

// cli_session_tail_raw.go — THE RAW-LOG FOLLOW LEG of `gopi session tail`:
// the replay's OWN renderer, driven by a raw HTTP log that keeps growing.
//
// WHAT THIS REPLACES. `gopi session tail` used to follow a session two ways —
// a raw screen byte stream (headed chats only) or the session JSONL through
// `gopilog.FormatChatIterations` (a plain-text transcript). Neither was what
// the operator asked for (row 01a2c3d4): read the raw log as it grows and draw
// the new rounds the way `gopi session replay` draws them — the round header,
// the PROMPT / THINKING / TEXT rows and the ⚙ tool rows, on the replay's
// canvas.
//
// So this leg is a MODE of the replay, not a second renderer: it opens the
// session's raw log with `replayplay.NewRawStream` (rounds parsed out of the
// R / C / S / E records), drives `replayplay.Follower` (Render over the material
// the stream produces), and paints the SAME frames the Player paints.
//
// WHAT `--last N` MEANS HERE: the last N ROUNDS (one R record = one round); the
// DEFAULT (no --all, no --last) is the LAST request record only — resume
// semantics ("follow starts at the last turn/request"). `--last 0` starts at the
// file's end and paints only what is appended next; `--all` starts at the
// file's FIRST record.
//
// READ-ONLY: the raw log is opened O_RDONLY and the session directory is never
// written. The follower polls in this process (no daemon).
//
// ROTATION: the stream notices a new inode or a shrunken file (the writer's own
// `<id>.<n>.raw.log` rotation scheme) and starts over on the new segment while
// KEEPING the rounds already shown; the follower prints the notice on the
// status line.

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/nickhuang99/gopi/internal/checkpoint"
	"github.com/nickhuang99/gopi/internal/gopilog"
	"github.com/nickhuang99/gopi/internal/lineedit"
	"github.com/nickhuang99/gopi/internal/rawlogfmt"
	"github.com/nickhuang99/gopi/internal/replayplay"
	"github.com/nickhuang99/gopi/internal/sgr"
)

// The raw-leg flag vocabulary (Rule 1b: the parser, the usage page and the
// refusals reference these one spellings).
const (
	// sessionTailAllFlag is `--all`: follow the raw log from its FIRST record
	// instead of the default last-request start.
	sessionTailAllFlag = "--all"
	// sessionTailFromRaw is the `--from` word that demands the raw-log leg.
	sessionTailFromRaw = "raw"
)

// sessionTailRawResolve finds the raw log path for a session target. The raw
// log is resolved through the SAME resolver `gopi session raw` uses
// (gopilog.ResolveRawLogForSession): the recorded path in session_start, else
// the sibling raw log, else timestamp pairing — one answer, no second guess.
func sessionTailRawResolve(target sessionTailTarget) (string, error) {
	if target.log != "" {
		if p, err := gopilog.ResolveRawLogForSession(target.log); err == nil && p != "" {
			return p, nil
		}
	}
	// A session directory may hold a raw log the JSONL never recorded (a
	// session_start without the rawLogPath field, an older writer): the
	// co-located layout's own name, the same suffix the raw logger writes.
	base := target.id
	if base == "" {
		base = target.dir
	}
	for _, dir := range []string{target.dir, filepathDir(target.dir)} {
		if dir == "" {
			continue
		}
		cand := joinPath(dir, base+".raw.log")
		if _, err := os.Stat(cand); err == nil {
			return cand, nil
		}
	}
	return "", fmt.Errorf("session %s has no raw HTTP log to follow — a session that recorded none (raw logging off at run time) can be followed with %s %s|%s instead",
		target.id, sessionTailFromFlag, sessionTailFromStream, sessionTailFromLog)
}

// sessionTailStartOffset answers where the raw leg starts reading:
//   - --all: the file's first record (offset 0);
//   - --last N (>0): the byte offset of the Nth-from-last R record's header;
//   - --last 0: the current END of the file (paint only what is appended next);
//   - default: the LAST request record's offset (resume semantics).
//
// It returns (offset, note): the note is what stderr says about the starting
// point, so a reader always knows where the follow began.
func sessionTailStartOffset(path string, opts sessionTailOptions) (int64, string, error) {
	if opts.all {
		return 0, "starting at the file's first record (" + sessionTailAllFlag + ")", nil
	}
	if opts.hasLast {
		if opts.last == 0 {
			st, err := os.Stat(path)
			if err != nil {
				return 0, "", err
			}
			return st.Size(), "starting at the end of the file (--last 0 — follow only what is appended next)", nil
		}
		off, total, err := sessionTailRawRoundStart(path, opts.last)
		if err != nil {
			return 0, "", err
		}
		return off, fmt.Sprintf("starting at round %d from the end (%d round(s) in the raw log)", opts.last, total), nil
	}
	// DEFAULT: resume semantics — the LAST request record (the SAME last-request
	// scan `gopi chat --resume` seeds from: internal/checkpoint.LastRequest).
	entry, _, err := checkpoint.LastRequest(path)
	if err != nil {
		// A log with no request yet (a fresh segment, a header-only file): follow
		// from the end and paint what lands.
		st, serr := os.Stat(path)
		if serr != nil {
			return 0, "", err
		}
		return st.Size(), "no request record yet — waiting for the first round", nil
	}
	return entry.Offset, "starting at the last request record (resume semantics — pass " + sessionTailAllFlag + " for the whole log)", nil
}

// sessionTailRawRoundStart finds the byte offset of the Nth-from-last request
// record in a raw log, and the log's total round count.
//
// It walks the file with the framing's own reader (rawlogfmt.NewReader), so
// the framing is detected, never assumed, and the offset it answers is a
// record BOUNDARY the stream's decoder can start at. A file of any practical
// size is walked in one pass (the reader streams); the walk is bounded only by
// the file itself, which keeps the code honest and simple.
func sessionTailRawRoundStart(path string, lastN int) (offset int64, total int, err error) {
	r, rerr := rawlogfmt.NewReader(path)
	if rerr != nil {
		return 0, 0, rerr
	}
	defer r.Close() //stylegate:ignore a read-only open; the close cannot change the status returned
	offs := make([]int64, 0, lastN)
	for {
		rec, nerr := r.Next()
		if nerr != nil {
			if nerr == io.EOF {
				break
			}
			return 0, 0, fmt.Errorf("raw log %s: %w", path, nerr)
		}
		if rec.Tag == rawlogfmt.TagRequest || rec.Tag == rawlogfmt.TagProbeRequest {
			total++
			offs = append(offs, rec.Offset)
			if len(offs) > lastN {
				offs = offs[len(offs)-lastN:]
			}
		}
	}
	if len(offs) == 0 {
		// No request in the log: start at the end (paint only what lands).
		st, serr := os.Stat(path)
		if serr != nil {
			return 0, 0, serr
		}
		return st.Size(), 0, nil
	}
	return offs[0], total, nil
}

// sessionTailRawLeg follows the raw log with the replay's renderer.
//
// The stream is opened O_RDONLY, the follower paints Render frames to out, and
// keys are read from a tty when there is one (else the leg paints until
// stopped). Every exit restores the terminal (the deferred restore is taken
// only when a terminal was actually opened).
func sessionTailRawLeg(opts sessionTailOptions, target sessionTailTarget, out, errw io.Writer) int {
	rawPath, err := sessionTailRawResolve(target)
	if err != nil {
		fmt.Fprintf(errw, "%s%v\n", sessionTailErrorPrefix, err)
		return chatExitFailed
	}
	startOff, note, err := sessionTailStartOffset(rawPath, opts)
	if err != nil {
		fmt.Fprintf(errw, "%s%v\n", sessionTailErrorPrefix, err)
		return chatExitFailed
	}
	cols, rows := sessionTailCanvas(out)
	turnOf, turnTotal := sessionTailTurnJoin(target, rawPath)
	stream, err := replayplay.NewRawStream(replayplay.RawStreamOptions{
		Path:        rawPath,
		SessionID:   target.id,
		Cols:        cols,
		Rows:        rows,
		StartOffset: startOff,
		TurnOfRaw:   turnOf,
		TurnTotal:   turnTotal,
	})
	if err != nil {
		fmt.Fprintf(errw, "%s%v\n", sessionTailErrorPrefix, err)
		return chatExitFailed
	}
	truecolor := true
	isTTY := false
	if f, ok := out.(*os.File); ok {
		truecolor = lineedit.ColourWanted(false, f) == lineedit.ColourOn
		isTTY = lineedit.IsTerminal(f)
	}
	follower := replayplay.NewFollower(stream, cols, rows, truecolor)
	fmt.Fprintf(errw, "%sraw leg: %s — %s\n", sessionTailNotePrefix, rawPath, note)
	// APPEND-ONLY SCROLL MODE: each round is printed ONCE, as a block, and a
	// later round is appended BELOW what is already on the screen (the shared
	// Scroller base — scroll.go). The old full-screen Frame() repaint cleared
	// the display every tick (\x1b[2J + CUP+EL per row), so an earlier round's
	// text vanished the moment the next round landed. The ONE clear this leg
	// writes is the scroller's open clear; no alternate screen is entered, so
	// the blocks scroll into the terminal's own scrollback and stay readable.
	scroller := replayplay.NewScroller(out, cols, truecolor, isTTY)
	var scrollState replayplay.ScrollerState
	pace := replayplay.PaceOrDefault(opts.pace)
	var keyCh chan []byte
	var keyQuit chan struct{}
	if isTTY {
		in := os.Stdin
		if fi, herr := os.Stdin.Stat(); herr != nil || fi.Mode()&os.ModeCharDevice == 0 {
			in = out.(*os.File)
		}
		term, terr := lineedit.Open(in, out)
		if terr != nil {
			fmt.Fprintf(errw, "%s%v\n", sessionTailErrorPrefix, terr)
			return chatExitFailed
		}
		defer func() { _ = term.Close() }()                                //stylegate:ignore Close is idempotent and the restore is deliberately deferred so every exit path passes through one restore
		_, _ = io.WriteString(out, sgr.CursorHideSeq())                    //stylegate:ignore the cursor hide is best-effort; the deferred show is what the terminal needs
		defer func() { _, _ = io.WriteString(out, sgr.CursorShowSeq()) }() //stylegate:ignore the cursor show is best-effort; the deferred show is what the terminal needs
		keyCh, keyQuit = sessionTailKeyPump(term)
		defer close(keyQuit)
	}
	sig, stopSig := sessionTailSignalStop()
	defer stopSig()
	stop := make(chan struct{})
	go func() {
		select {
		case <-sig:
			close(stop)
		case <-keyQuit:
			// The leg is leaving (its deferred close(keyQuit) ran): nothing to
			// do — the loop has already returned.
		}
	}()
	tick := time.NewTicker(pace)
	defer tick.Stop()
	// paint appends whatever is NEW about the follower's rounds.
	paint := func() bool {
		if _, werr := follower.Append(scroller, &scrollState); werr != nil {
			fmt.Fprintf(errw, "%swrite: %v\n", sessionTailErrorPrefix, werr)
			return false
		}
		return true
	}
	if !paint() {
		return chatExitFailed
	}
	for {
		select {
		case <-stop:
			return chatExitOK
		case seq := <-nullableKeyCh(keyCh):
			if quit := follower.ApplyKey(replayplay.ParseKey(seq)); quit {
				return chatExitOK
			}
			// An append-only stream has nothing to repaint on a key: what is
			// printed stays printed. (Space/←/→ still move the follower's own
			// view state; the next round appended follows the live tail.)
		case <-tick.C:
			if _, changed := follower.Refresh(); !changed {
				continue
			}
			if !paint() {
				return chatExitFailed
			}
		}
	}
}

// nullableKeyCh adapts a possibly-nil key channel to a select arm that never
// fires when there is no terminal — the zero-channel idiom so the leg's loop is
// ONE loop whether or not keys exist.
func nullableKeyCh(ch chan []byte) <-chan []byte { return ch }

// sessionTailCanvas answers the canvas the follower renders for: the terminal's
// own size when out is a tty, else the package fallback (80x24).
func sessionTailCanvas(out io.Writer) (cols, rows int) {
	if f, ok := out.(*os.File); ok && lineedit.IsTerminal(f) {
		c, r := lineedit.TerminalCols(int(f.Fd())), lineedit.TerminalRows(int(f.Fd()))
		if c > 0 && r > 0 {
			return c, r
		}
	}
	return replayplay.FallbackCols, replayplay.FallbackRows
}

// sessionTailKeyPump reads key sequences from the terminal and hands them to
// the leg's select loop. It ends when the terminal returns a read error.
func sessionTailKeyPump(term *lineedit.Terminal) (chan []byte, chan struct{}) {
	ch := make(chan []byte, 16)
	quit := make(chan struct{})
	go func() {
		buf := make([]byte, 64)
		for {
			select {
			case <-quit:
				return
			default:
			}
			ev, err := term.ReadEvent(buf, 50)
			if err != nil {
				return
			}
			if ev.Kind != lineedit.EventInput || ev.Bytes == 0 {
				continue
			}
			seq := append([]byte(nil), buf[:ev.Bytes]...)
			select {
			case ch <- seq:
			case <-quit:
				return
			}
		}
	}()
	return ch, quit
}

// sessionTailPickLegRaw decides whether `--from auto` takes the raw leg: a
// session with a raw HTTP log can be followed through the replay renderer,
// which is what the operator asked for; a session with none falls back to the
// pre-existing stream/log legs.
//
// It answers "" when the raw leg must NOT be taken (no raw log resolved).
func sessionTailPickLegRaw(target sessionTailTarget) (string, bool) {
	if _, err := sessionTailRawResolve(target); err != nil {
		return "", false
	}
	return sessionTailFromRaw, true
}

// sessionTailTurnJoin resolves the canonical-turn join a raw leg's block
// headers are built from: which session TURN each raw round belongs to (and the
// session's turn total).
//
// THE JOIN IS gopilog's ONE (BuildRawTurnIndex: SessionRoundRawOrdinals pairing
// + BuildTurnRoundIndex), so a header names a number that agrees with `gopi
// session log <id> --turns` and `gopi session stats`. No session record beside
// the raw log (or one that does not parse) answers a nil join — the header then
// states the raw round's own ordinal rather than inventing a turn (Rule 15), and
// the note on stderr says so.
func sessionTailTurnJoin(target sessionTailTarget, rawPath string) (func(raw int) (int, bool), int) {
	if target.log == "" {
		return nil, 0
	}
	sess, err := gopilog.ParseFile(target.log)
	if err != nil {
		return nil, 0
	}
	rounds, err := gopilog.RoundSummaries(rawPath)
	if err != nil || len(rounds) == 0 {
		return nil, 0
	}
	ix := gopilog.BuildRawTurnIndex(sess, rounds)
	return ix.TurnOf, ix.Total()
}

// sessionTailRawStartsAtLastRoundNote names what --last means on the raw leg
// (rounded to the R record, not the JSONL turn), so the usage page and the
// notes cannot disagree.
const sessionTailRawStartsAtLastRoundNote = "on the raw leg --last N counts ROUNDS (one R record = one round; a turn is many rounds)"

// Small path helpers so this file needs no filepath import for two calls.
func filepathDir(p string) string {
	if i := strings.LastIndexByte(p, '/'); i > 0 {
		return p[:i]
	}
	return ""
}

func joinPath(a, b string) string {
	if a == "" {
		return b
	}
	if strings.HasSuffix(a, "/") {
		return a + b
	}
	return a + "/" + b
}
