package main

// cli_session_tail.go — `gopi session tail <session-id>`: a READ-ONLY live
// follower for a session that is running right now.
//
// WHAT IT SHOWS, AND FROM WHICH ARTIFACT. A session has two recorded truths:
//
//   - `<id>.screen.stream` — the renderer's OWN bytes, written verbatim as the
//     screen was painted (internal/uiclient/sgrstream.go). When it has frames,
//     tailing it shows the screen the operator would be sitting in front of,
//     byte for byte. This is the STREAM leg.
//   - `session.jsonl` — the turns the session recorded (prompt, tool calls,
//     answer), printed through the SAME renderer `gopi session log` uses
//     (internal/gopilog.FormatChatIterations). This is the LOG leg, and it is
//     the ONLY thing a headless `--once` session has: its screen stream is a
//     header and nothing else (grid=0x0, frames=0 — measured on the PM and
//     video sessions, 2026-12-29).
//
// `--from auto` (the default) picks the STREAM leg when the stream has at
// least one frame and the LOG leg when it does not, and names the choice on
// stderr so the reader knows which truth they are looking at.
//
// IT IS READ-ONLY AND FOREGROUND. The stream is opened O_RDONLY, the session
// directory is never written, and there is no daemon: the follower polls in
// the calling process (200 ms by default) and exits when the operator leaves
// or the stream reaches its trailer. (PROJECT.md Rule 35: a one-shot the
// operator invokes, never a resident.)
//
// BYTES ARE NOT INTERPRETED AND NOT REWRITTEN. On the stream leg every frame's
// payload is written to stdout exactly as recorded — no canvas is built, no
// colour rewritten, no line re-wrapped — so the bytes a `--last N` window emits
// are the bytes `gopi screen replay` emits for the same frames (hashable, and
// pinned by a test).
//
// EVERY EXIT RESTORES THE TERMINAL. The closing sequence is
// screenReplayTerminalRestore — the ONE definition `gopi screen replay` already
// writes on every exit (DECSTBM reset, cursor show, CR, SGR reset) — written on
// the way out whatever brought us there: Ctrl-C, a pipe that closed, a write
// error, the stream's trailer. Nothing here spells those sequences a second
// time (Rule 13/14).

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nickhuang99/gopi/internal/gopilog"
	"github.com/nickhuang99/gopi/internal/lineedit"
	"github.com/nickhuang99/gopi/internal/replayplay"
	"github.com/nickhuang99/gopi/internal/sessionevent"
	"github.com/nickhuang99/gopi/internal/uiclient"
)

// The flag vocabulary of `gopi session tail` (Rule 1b: the parser, the usage
// page and the refusals reference these one spellings).
const (
	sessionTailFromFlag = "--from"
	sessionTailLastFlag = "--last"
	sessionTailPaceFlag = "--pace"
	sessionTailWaitFlag = "--wait"
)

// The `--from` values. `auto` is the default: the stream leg when the stream
// has frames, else the log leg.
const (
	sessionTailFromAuto   = "auto"
	sessionTailFromStream = "stream"
	sessionTailFromLog    = "log"
)

// The follower's own numbers (Rule 1: named, never bare literals).
const (
	// sessionTailDefaultLastFrames is how many frames a follower BACKFILLS by
	// default: enough to repaint the last couple of seconds of a live chat
	// (measured: ~360 B every 2 s on session 9f02e537, i.e. a few hundred
	// bytes per refresh) without replaying the whole 150 MB history.
	sessionTailDefaultLastFrames = 200
	// sessionTailDefaultPaceMS is the poll interval when --pace is omitted.
	sessionTailDefaultPaceMS = 200
	// sessionTailLogDefaultTurns is how many trailing turns the LOG leg
	// backfills when --last is not given on that leg.
	sessionTailLogDefaultTurns = 3
	// sessionTailLogScanBytes bounds how far back the log leg searches for
	// turn-opening rows on startup — a live session's log can be 1.5 GB
	// (measured 2026-12-29), and a follower cannot re-read all of it every
	// 200 ms.
	sessionTailLogScanBytes = 64 << 20
	// sessionTailHeaderMaxBytes bounds the session_start line read from the top
	// of the file (a header is a few hundred bytes; this is headroom).
	sessionTailHeaderMaxBytes = 1 << 20
	// sessionTailLogLineMaxBytes bounds one JSONL line read by the window walk:
	// a session line can be large (the reader's own ceiling is 1 GiB), and this
	// scan only needs to parse `user` rows — the ones with prompts — so a
	// generous but finite buffer is right while scanning (Rule 1).
	sessionTailLogLineMaxBytes = 64 << 20
)

// The verb's own sentence pieces, named so the parser, the refuse path and
// the tests cannot disagree.
const (
	sessionTailSynopsis = "gopi " + CliVerbSession + " " + sessionSubcmdTail + " <session-id>"
	// sessionTailErrorPrefix heads every refusal/diagnostic, the same shape
	// screenReplayErrorPrefix has for its verb.
	sessionTailErrorPrefix = "gopi " + CliVerbSession + " " + sessionSubcmdTail + ": "
	// sessionTailNotePrefix marks a notice (stderr), distinct from a refusal.
	sessionTailNotePrefix = "gopi " + CliVerbSession + " " + sessionSubcmdTail + ": "
	// sessionTailLegNoteFormat names the leg `--from auto` chose, on stderr.
	sessionTailLegNoteFormat = "%s%s leg: %s\n"
)

// sessionTailOptions is the parsed argv of one invocation.
type sessionTailOptions struct {
	id   string
	from string
	// last is the frame count (stream leg), turn count (log leg) or ROUND
	// count (raw leg) to backfill; hasLast reports whether --last was given at
	// all, because `--last 0` ("follow only what comes next") is a real
	// request distinct from "unset".
	last    int
	hasLast bool
	// all starts the raw leg at the file's FIRST record instead of the default
	// last-request start (resume semantics).
	all  bool
	pace time.Duration
	wait bool
	help bool
}

// runSessionTail is the sub-verb's entry point from the session family
// dispatcher (`gopi session tail …`).
func runSessionTail(args []string) int {
	opts, err := parseSessionTailArgs(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s%v\n%s", sessionTailErrorPrefix, err, sessionTailUsage)
		return chatExitFailed
	}
	if opts.help {
		fmt.Fprint(os.Stdout, sessionTailUsage)
		return chatExitOK
	}
	return sessionTailRun(opts, os.Stdout, os.Stderr)
}

// parseSessionTailArgs reads the sub-verb's flags. A flag this page does not
// know is REFUSED by name (Rule 15): a silently ignored flag would let a caller
// believe it had changed the output.
func parseSessionTailArgs(args []string) (sessionTailOptions, error) {
	opts := sessionTailOptions{
		from: sessionTailFromAuto,
		last: sessionTailDefaultLastFrames,
		pace: sessionTailDefaultPaceMS * time.Millisecond,
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == HelpFlag || a == HelpFlagLong:
			opts.help = true
			return opts, nil
		case a == sessionTailAllFlag:
			opts.all = true
		case a == sessionTailFromFlag:
			if i+1 >= len(args) {
				return opts, fmt.Errorf("%s needs one of %s|%s|%s|%s|%s|%s", sessionTailFromFlag,
					sessionTailFromAuto, sessionTailFromRaw, sessionTailFromReplay, sessionTailFromChat, sessionTailFromStream, sessionTailFromLog)
			}
			i++
			if err := sessionTailSetFrom(&opts, args[i]); err != nil {
				return opts, err
			}
		case strings.HasPrefix(a, sessionTailFromFlag+"="):
			if err := sessionTailSetFrom(&opts, strings.TrimPrefix(a, sessionTailFromFlag+"=")); err != nil {
				return opts, err
			}
		case a == sessionTailLastFlag:
			if i+1 >= len(args) {
				return opts, fmt.Errorf("%s needs a count (0 = follow only what is appended next)", sessionTailLastFlag)
			}
			i++
			n, err := sessionTailCount(sessionTailLastFlag, args[i])
			if err != nil {
				return opts, err
			}
			opts.last, opts.hasLast = n, true
		case strings.HasPrefix(a, sessionTailLastFlag+"="):
			n, err := sessionTailCount(sessionTailLastFlag, strings.TrimPrefix(a, sessionTailLastFlag+"="))
			if err != nil {
				return opts, err
			}
			opts.last, opts.hasLast = n, true
		case a == sessionTailPaceFlag:
			// A bare --pace takes the default, the same shape screen replay uses.
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				d, err := sessionTailPaceDuration(sessionTailPaceFlag, args[i])
				if err != nil {
					return opts, err
				}
				opts.pace = d
			} else {
				opts.pace = sessionTailDefaultPaceMS * time.Millisecond
			}
		case strings.HasPrefix(a, sessionTailPaceFlag+"="):
			d, err := sessionTailPaceDuration(sessionTailPaceFlag, strings.TrimPrefix(a, sessionTailPaceFlag+"="))
			if err != nil {
				return opts, err
			}
			opts.pace = d
		case a == sessionTailWaitFlag:
			opts.wait = true
		case strings.HasPrefix(a, "-"):
			return opts, fmt.Errorf("unknown flag %q (this page takes %s, %s, %s, %s, %s, %s and %s)",
				a, HelpFlag, sessionTailFromFlag, sessionTailAllFlag, sessionTailLastFlag, sessionTailPaceFlag, sessionTailWaitFlag, sessionTailFromFlag)
		default:
			if opts.id != "" {
				return opts, fmt.Errorf("one session id, got %q and %q", opts.id, a)
			}
			opts.id = a
		}
	}
	if opts.id == "" {
		return opts, fmt.Errorf("no session id was given (usage: %s)", sessionTailSynopsis)
	}
	return opts, nil
}

// sessionTailSetFrom validates one --from value.
func sessionTailSetFrom(opts *sessionTailOptions, v string) error {
	v = strings.TrimSpace(v)
	switch v {
	case sessionTailFromAuto, sessionTailFromRaw, sessionTailFromReplay, sessionTailFromChat, sessionTailFromStream, sessionTailFromLog:
		opts.from = v
		return nil
	}
	return fmt.Errorf("%s takes %s, %s, %s, %s, %s or %s, got %q", sessionTailFromFlag,
		sessionTailFromAuto, sessionTailFromRaw, sessionTailFromReplay, sessionTailFromChat, sessionTailFromStream, sessionTailFromLog, v)
}

// sessionTailCount reads a NON-NEGATIVE count. A negative one is refused
// rather than clamped (Rule 15).
func sessionTailCount(flag, raw string) (int, error) {
	v := strings.TrimSpace(raw)
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s wants a count, got %q", flag, raw)
	}
	if n < 0 {
		return 0, fmt.Errorf("%s wants a count of 0 or more, got %d", flag, n)
	}
	return n, nil
}

// sessionTailPaceDuration reads a poll interval in milliseconds.
func sessionTailPaceDuration(flag, raw string) (time.Duration, error) {
	v := strings.TrimSpace(raw)
	ms, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s wants a delay in milliseconds, got %q", flag, raw)
	}
	if ms < 0 {
		return 0, fmt.Errorf("%s wants a delay of 0 or more milliseconds, got %d", flag, ms)
	}
	return time.Duration(ms) * time.Millisecond, nil
}

// sessionTailTarget is what an id resolved to: the session directory and its
// log path and stream path (each empty when absent).
type sessionTailTarget struct {
	id     string
	dir    string
	log    string
	stream string
}

// sessionTailResolve resolves the operand through the SAME resolver the
// sibling verbs use (`gopi session log` / `gopi session replay`), so an id
// names one directory on every surface.
func sessionTailResolve(id string) (sessionTailTarget, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return sessionTailTarget{}, fmt.Errorf("no session id was given")
	}
	sessions, err := gopilog.ResolveSessionDir()
	if err != nil {
		return sessionTailTarget{}, err
	}
	logPath, err := findSessionLogPath(sessions, id)
	if err != nil {
		return sessionTailTarget{}, err
	}
	dir := filepath.Join(sessions, id)
	if filepath.IsAbs(id) {
		dir = id
		if st, serr := os.Stat(id); serr == nil && !st.IsDir() {
			dir = filepath.Dir(id)
		}
	}
	if logPath == "" {
		if st, serr := os.Stat(dir); serr != nil || !st.IsDir() {
			return sessionTailTarget{}, fmt.Errorf("no session %s under %s — list them with `gopi %s %s --mode chat`",
				id, sessions, CliVerbSession, sessionSubcmdList)
		}
		// The bare layout's own name: the same fallback sessionReplayMaterial
		// uses so the refusal names a real path rather than an empty one.
		logPath = filepath.Join(dir, "session.jsonl")
	}
	stream, _ := replayplay.ScreenStreamPath(dir)
	return sessionTailTarget{id: id, dir: dir, log: logPath, stream: stream}, nil
}

// sessionTailRun is the verb proper. Every exit path of the stream leg emits
// the terminal restore (the deferred call inside that leg), which is why this
// function only returns a status and writes its diagnostics to errw.
func sessionTailRun(opts sessionTailOptions, out, errw io.Writer) int {
	target, err := sessionTailResolve(opts.id)
	if err != nil {
		fmt.Fprintf(errw, "%s%v\n", sessionTailErrorPrefix, err)
		return chatExitFailed
	}
	leg := opts.from
	if leg == sessionTailFromAuto {
		leg = sessionTailPickLeg(target, errw)
	}
	switch leg {
	case sessionTailFromRaw:
		return sessionTailRawLeg(opts, target, out, errw)
	case sessionTailFromReplay:
		return sessionTailReplayLeg(opts, target, out, errw)
	case sessionTailFromChat:
		return sessionTailChatLeg(opts, target, out, errw)
	case sessionTailFromStream:
		return sessionTailStreamLeg(opts, target, out, errw)
	case sessionTailFromLog:
		return sessionTailLogLeg(opts, target, out, errw)
	}
	fmt.Fprintf(errw, "%sunknown leg %q\n", sessionTailErrorPrefix, leg)
	return chatExitFailed
}

// sessionTailPickLeg answers `--from auto`: the RAW leg when the session has a
// raw HTTP log (the replay's own renderer over a growing raw log), else the
// STREAM leg when the stream artifact holds at least one frame (a headed chat
// without a raw log), else the LOG leg (a headless --once session's
// header-only stream: grid=0x0, frames=0). The choice is named on stderr so
// the reader knows which truth is shown.
func sessionTailPickLeg(target sessionTailTarget, errw io.Writer) string {
	if _, ok := sessionTailPickLegRaw(target); ok {
		if target.stream != "" {
			if _, meta, frames, err := uiclient.SgrTailWindow(target.stream, 1); err == nil {
				if frames > 0 || (meta.Grid[0] > 0 && meta.Grid[1] > 0) {
					fmt.Fprintf(errw, sessionTailLegNoteFormat, sessionTailNotePrefix, sessionTailFromRaw,
						"the session has a raw log — following it through the replay renderer (a screen.stream also exists; pass --from stream for its bytes)")
					return sessionTailFromRaw
				}
			}
		}
		fmt.Fprintf(errw, sessionTailLegNoteFormat, sessionTailNotePrefix, sessionTailFromRaw,
			"the session has a raw log — following it through the replay renderer")
		return sessionTailFromRaw
	}
	if target.stream != "" {
		if _, meta, frames, err := uiclient.SgrTailWindow(target.stream, 1); err == nil {
			if frames > 0 || (meta.Grid[0] > 0 && meta.Grid[1] > 0) {
				fmt.Fprintf(errw, sessionTailLegNoteFormat, sessionTailNotePrefix, sessionTailFromStream,
					"the session's screen.stream has frames — showing the renderer's own bytes")
				return sessionTailFromStream
			}
		}
	}
	fmt.Fprintf(errw, sessionTailLegNoteFormat, sessionTailNotePrefix, sessionTailFromLog,
		"the session has no screen frames (headless run) — showing its turns from session.jsonl")
	return sessionTailFromLog
}

// sessionTailStreamLeg tails `<id>.screen.stream` incrementally.
//
// A non-tty stdout is REFUSED: the frames are raw SGR control bytes, and
// pouring them into a pipe or a file is never what a caller wants — a caller
// who wants the bytes has `gopi screen replay` (which says the same thing in
// its own words).
func sessionTailStreamLeg(opts sessionTailOptions, target sessionTailTarget, out, errw io.Writer) int {
	if target.stream == "" {
		fmt.Fprintf(errw, "%ssession %s recorded no screen stream under %s (a headless run has none); use `%s %s %s` to follow its turns instead\n",
			sessionTailErrorPrefix, target.id, target.dir, sessionTailSynopsis, sessionTailFromFlag, sessionTailFromLog)
		return chatExitFailed
	}
	if f, ok := out.(*os.File); ok && !lineedit.IsTerminal(f) {
		fmt.Fprintf(errw, "%sstdout is not a terminal — refusing to pour SGR control bytes into a pipe. For the recorded bytes use `gopi %s %s %s --from N`\n",
			sessionTailErrorPrefix, CliVerbScreen, screenSubcmdReplay, target.id)
		return chatExitFailed
	}
	// Resolve the starting offset. --last N>0 backfills the last N frames
	// (SgrTailWindow answers where the window begins); --last 0 follows only
	// what is appended from now on.
	from := int64(0)
	if opts.hasLast {
		off, _, _, err := uiclient.SgrTailWindow(target.stream, opts.last)
		if err != nil {
			fmt.Fprintf(errw, "%s%v\n", sessionTailErrorPrefix, err)
			return chatExitFailed
		}
		from = off
	} else {
		off, _, _, err := uiclient.SgrTailWindow(target.stream, sessionTailDefaultLastFrames)
		if err != nil {
			fmt.Fprintf(errw, "%s%v\n", sessionTailErrorPrefix, err)
			return chatExitFailed
		}
		from = off
	}
	r, err := uiclient.TailOpen(target.stream)
	if err != nil {
		fmt.Fprintf(errw, "%s%v\n", sessionTailErrorPrefix, err)
		return chatExitFailed
	}
	defer func() { _ = r.Close() }() //stylegate:ignore a read-only open; its close cannot change the status returned

	// The terminal restore is written on EVERY exit from here on.
	defer func() {
		if rerr := screenReplayEmitReset(out); rerr != nil {
			fmt.Fprintf(errw, "%scould not restore the terminal: %v — run `clear`\n", sessionTailErrorPrefix, rerr)
		}
	}()

	ch, err := r.Start(from)
	if err != nil {
		fmt.Fprintf(errw, "%s%v\n", sessionTailErrorPrefix, err)
		return chatExitFailed
	}
	if err := sessionTailEmitFrames(ch.Frames, out); err != nil {
		fmt.Fprintf(errw, "%swrite: %v\n", sessionTailErrorPrefix, err)
		return chatExitFailed
	}
	if ch.Reopened != nil {
		fmt.Fprintf(errw, "%s%s\n", sessionTailNotePrefix, sessionTailReopenSentence(ch.Reopened))
	}
	if ch.Trailer != nil && !opts.wait {
		fmt.Fprintf(errw, "%s%s\n", sessionTailNotePrefix, sessionTailStreamEnded)
		return chatExitOK
	}
	sig, stopSig := sessionTailSignalStop()
	defer stopSig()
	// Poll loop.
	for {
		select {
		case <-sig:
			return chatExitOK
		default:
		}
		time.Sleep(opts.pace)
		ch, err := r.Poll()
		if err != nil {
			fmt.Fprintf(errw, "%s%v\n", sessionTailErrorPrefix, err)
			return chatExitFailed
		}
		if ch.Reopened != nil {
			fmt.Fprintf(errw, "%s%s\n", sessionTailNotePrefix, sessionTailReopenSentence(ch.Reopened))
		}
		if len(ch.Frames) > 0 {
			if err := sessionTailEmitFrames(ch.Frames, out); err != nil {
				fmt.Fprintf(errw, "%swrite: %v\n", sessionTailErrorPrefix, err)
				return chatExitFailed
			}
		}
		if ch.Trailer != nil && !opts.wait {
			fmt.Fprintf(errw, "%s%s\n", sessionTailNotePrefix, sessionTailStreamEnded)
			return chatExitOK
		}
	}
}

// sessionTailStreamEnded is the line printed when a followed stream reached its
// trailer and --wait was not given.
const sessionTailStreamEnded = "the stream reached its trailer — the run has ended (pass --wait to keep watching for the next run)"

// sessionTailReopenSentence renders the reopen notice (stderr; stdout carries
// only recorded bytes).
func sessionTailReopenSentence(r *uiclient.TailReopened) string {
	return fmt.Sprintf("the session opened a new run (%s; started %s → %s) — following from the start again",
		r.Reason, sessionTailOrUndeclared(r.OldStarted), sessionTailOrUndeclared(r.NewStarted))
}

// sessionTailOrUndeclared names an absent header stamp rather than printing an
// empty field (Rule 15).
func sessionTailOrUndeclared(s string) string {
	if s == "" {
		return "(no header)"
	}
	return s
}

// sessionTailEmitFrames writes every frame's payload to out VERBATIM, in
// recorded order — nothing interpreted, nothing rewritten (Rule 14).
func sessionTailEmitFrames(frames [][]byte, out io.Writer) error {
	for _, f := range frames {
		if len(f) == 0 {
			continue
		}
		if _, err := out.Write(f); err != nil {
			return err
		}
	}
	return nil
}

// sessionTailSignalStop installs the SIGINT/SIGTERM watcher and returns the
// channel closed when the operator leaves, plus the cleanup that stops the
// watcher (called before the terminal is restored).
func sessionTailSignalStop() (<-chan struct{}, func()) {
	sigCh := make(chan os.Signal, 1)
	stop := make(chan struct{})
	quit := make(chan struct{})
	done := make(chan struct{})
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		defer close(done)
		select {
		case <-sigCh:
			close(stop)
		case <-quit:
		}
	}()
	var once sync.Once
	return stop, func() {
		once.Do(func() {
			signal.Stop(sigCh)
			close(quit)
			<-done
		})
	}
}

// ---------- the LOG leg ----------

// sessionTailLogLeg tails `session.jsonl` and prints each NEW turn through the
// same renderer `gopi session log` uses (FormatChatIterations), so a headless
// `--once` session — whose screen stream is a header and no frames — still has
// a live view of what it is doing.
//
// The log is 1.5 GB on the long-lived PM session (measured 2026-12-29), so the
// follower never re-reads it whole on each poll: it reads a bounded TAIL window
// once to find the last N turn-opening rows, keeps the session_start header for
// context, then polls the file's end for complete lines appended since. A turn
// boundary is a `user` row that opens a turn — the SAME predicate the log
// reader uses (sessionevent.IsTurnOpeningRow) — so the follower's turn
// boundaries agree with `gopi session log --turns`.
//
// A turn is shown as its iterations: the reader's iteration unit is one
// `request` row (one exchange), so a long turn appears incrementally, one
// iteration block at a time, exactly as `FormatChat` renders them.
func sessionTailLogLeg(opts sessionTailOptions, target sessionTailTarget, out, errw io.Writer) int {
	if target.log == "" {
		fmt.Fprintf(errw, "%ssession %s has no session.jsonl to follow\n", sessionTailErrorPrefix, target.id)
		return chatExitFailed
	}
	if _, err := os.Stat(target.log); err != nil {
		fmt.Fprintf(errw, "%scannot read %s: %v\n", sessionTailErrorPrefix, target.log, err)
		return chatExitFailed
	}
	backfill := sessionTailLogDefaultTurns
	if opts.hasLast {
		backfill = opts.last
	}
	state := &sessionTailLogState{path: target.log, out: out, errw: errw}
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

// sessionTailLogState is the LOG leg's cursor: the byte offset just past the
// last complete line it consumed, the header row that gives the session its
// identity, and the rows of the current turn(s) seen so far.
type sessionTailLogState struct {
	path string
	out  io.Writer
	errw io.Writer
	// off is the byte offset just past the last COMPLETE line consumed.
	off int64
	// header holds the session_start row (the session's identity), read once
	// from the top of the file.
	header []gopilog.RawEvent
	// events holds the rows from the first kept turn boundary onward.
	events []gopilog.RawEvent
	// printedIters is how many iterations of `events` were already rendered.
	printedIters int
}

// start positions the follower and prints the last `backfill` turns.
func (s *sessionTailLogState) start(backfill int) error {
	st, err := os.Stat(s.path)
	if err != nil {
		return fmt.Errorf("cannot measure %s: %w", s.path, err)
	}
	size := st.Size()
	s.header = sessionTailReadHeader(s.path)
	if backfill == 0 {
		// Follow only what comes next: start at the current end of the file.
		s.off = size
		return nil
	}
	// Find the turn-opening rows inside a bounded tail window and start at the
	// backfill-th from the end (or the first there is).
	winStart := int64(0)
	if size > sessionTailLogScanBytes {
		winStart = size - sessionTailLogScanBytes
	}
	fromOff, err := sessionTailTurnWindowStart(s.path, winStart, size, backfill)
	if err != nil {
		return err
	}
	s.off = fromOff
	return s.consumeTo(size)
}

// consumeTo reads the complete lines in [s.off, end), adds them to the event
// list, and prints any new iterations the reader derives.
func (s *sessionTailLogState) consumeTo(end int64) error {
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
	added := false
	for len(buf) > 0 {
		idx := bytes.IndexByte(buf, '\n')
		if idx < 0 {
			// An unterminated trailing line: the writer is mid-line. Leave the
			// offset before it so the next poll re-reads the whole line.
			break
		}
		line := buf[:idx]
		buf = buf[idx+1:]
		pos += int64(len(line)) + 1
		if len(line) == 0 {
			continue
		}
		var ev gopilog.RawEvent
		if jerr := json.Unmarshal(line, &ev); jerr != nil {
			// A complete line that does not parse: stop before it (the next
			// poll retries; the writer may still be settling a record).
			pos -= int64(len(line)) + 1
			break
		}
		s.events = append(s.events, ev)
		added = true
	}
	if !added {
		return nil
	}
	s.off = pos
	all := make([]gopilog.RawEvent, 0, len(s.header)+len(s.events))
	all = append(all, s.header...)
	all = append(all, s.events...)
	sess := gopilog.ParseEvents(all)
	if len(sess.Iterations) > s.printedIters {
		fmt.Fprint(s.out, gopilog.FormatChatIterations(sess, s.printedIters, len(sess.Iterations)))
		s.printedIters = len(sess.Iterations)
	}
	return nil
}

// poll reads any complete lines appended since the last poll.
func (s *sessionTailLogState) poll() error {
	st, err := os.Stat(s.path)
	if err != nil {
		return fmt.Errorf("cannot measure %s: %w", s.path, err)
	}
	if st.Size() < s.off {
		// The file shrank: the session reopened its log (truncate + rewrite).
		fmt.Fprintf(s.errw, "%s%s\n", sessionTailNotePrefix, "the session reopened its log (the file shrank) — following from the start again")
		s.off = 0
		s.events = s.events[:0]
		s.printedIters = 0
		s.header = sessionTailReadHeader(s.path)
	}
	return s.consumeTo(st.Size())
}

// sessionTailReadHeader reads the session_start row at the top of the file (one
// line — the session's id/model/started), so the rows read from a mid-file
// boundary still carry the session's identity.
func sessionTailReadHeader(path string) []gopilog.RawEvent {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close() //stylegate:ignore a read-only open
	br := bufio.NewReaderSize(f, sessionTailHeaderMaxBytes)
	for {
		line, rerr := br.ReadBytes('\n')
		if len(line) > sessionTailHeaderMaxBytes {
			return nil
		}
		if len(line) > 0 {
			var ev gopilog.RawEvent
			if json.Unmarshal(bytes.TrimRight(line, "\r\n"), &ev) == nil && ev.Type == "session_start" {
				return []gopilog.RawEvent{ev}
			}
		}
		if rerr != nil {
			return nil
		}
	}
}

// sessionTailUserRowMarker is the wire fragment every `user` row carries, used
// as a cheap pre-filter before decoding a line (Rule 1: named). It is the
// TYPE VALUE alone, not `"type":"user"`: a JSON encoder may put whitespace
// between the key and its value (python's json.dumps does), and a pre-filter
// that assumed compact spelling silently skipped every row of such a log
// (measured: turn-open rows missed, `--last` printed nothing).
var sessionTailUserRowMarker = []byte(`"user"`)

// sessionTailTurnWindowStart finds the offset of the backfill-th-from-last
// turn-opening user row inside [winStart, size). It answers `size` (follow new
// only) when there are none.
func sessionTailTurnWindowStart(path string, winStart, size int64, backfill int) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, fmt.Errorf("cannot open %s: %w", path, err)
	}
	defer f.Close() //stylegate:ignore a read-only open
	// When the window was cut mid-file, skip to the next whole line.
	if winStart > 0 {
		if _, serr := f.Seek(winStart, io.SeekStart); serr != nil {
			return 0, fmt.Errorf("cannot seek %s: %w", path, serr)
		}
		br := bufio.NewReaderSize(f, 4096)
		if _, rerr := br.ReadBytes('\n'); rerr == nil {
			cur, _ := f.Seek(0, io.SeekCurrent) //stylegate:ignore a seek error on a file just positioned; the offset arithmetic below is bounded by size
			winStart = cur - int64(br.Buffered())
		}
	}
	if _, serr := f.Seek(winStart, io.SeekStart); serr != nil {
		return 0, fmt.Errorf("cannot seek %s: %w", path, serr)
	}
	sc := bufio.NewReaderSize(f, sessionTailLogLineMaxBytes)
	offs := make([]int64, 0, backfill)
	pos := winStart
	for pos < size {
		line, rerr := sc.ReadBytes('\n')
		if len(line) == 0 && rerr != nil {
			break
		}
		lineOff := pos
		pos += int64(len(line))
		if rerr != nil && rerr != io.EOF {
			return 0, fmt.Errorf("cannot read %s: %w", path, rerr)
		}
		trimmed := bytes.TrimRight(line, "\r\n")
		if len(trimmed) == 0 || trimmed[0] != '{' {
			continue
		}
		// Cheap pre-filter before the JSON decode: a turn-opening row is a
		// `user` row, and most lines in a turn are NOT (assistant/tool_result
		// rows can be megabytes) — decoding only the candidates is what keeps
		// the window walk fast on a 1.5 GB log.
		if !bytes.Contains(trimmed, sessionTailUserRowMarker) {
			continue
		}
		if !sessionTailRowOpensTurn(trimmed) {
			continue
		}
		offs = append(offs, lineOff)
		if len(offs) > backfill {
			offs = offs[len(offs)-backfill:]
		}
	}
	if len(offs) == 0 {
		return size, nil
	}
	return offs[0], nil
}

// sessionTailRowOpensTurn reports whether a raw JSONL line is a turn-opening
// `user` row, by the SAME predicate the log reader uses
// (sessionevent.IsTurnOpeningRow + the human default TurnRowSource applies).
func sessionTailRowOpensTurn(line []byte) bool {
	var ev gopilog.RawEvent
	if json.Unmarshal(line, &ev) != nil || ev.Type != "user" {
		return false
	}
	text := sessionTailContentText(ev.Message.Content)
	if text == "" {
		return false
	}
	src := ev.Source
	if src == "" {
		src = "human"
	}
	return sessionevent.IsTurnOpeningRow(text, src)
}

// sessionTailContentText extracts a user row's text from its JSON content
// (a string, or the first text block of an array) — the same reading
// gopilog's own extractContent makes, kept here because that one is unexported.
func sessionTailContentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) == nil {
		for _, b := range blocks {
			if b.Text != "" {
				return b.Text
			}
		}
	}
	return ""
}

// sessionTailUsage is the sub-verb's own page (`gopi session tail -h`).
var sessionTailUsage = "gopi session tail — follow a RUNNING session live (read-only).\n" +
	"\n" +
	"Usage:\n" +
	"  " + sessionTailSynopsis + " [--from auto|raw|replay|chat|stream|log] [--all] [--last N] [--pace MS] [--wait]\n" +
	"      Follow the session's real output as it is written. The RAW leg follows the\n" +
	"      session's raw HTTP log and draws each round through the SAME renderer\n" +
	"      `gopi session replay` paints from (round header, PROMPT / THINKING /\n" +
	"      TEXT rows, ⚙ tool rows); it starts at the LAST request record by default\n" +
	"      (resume semantics — pass --all for the whole log, or --last N to start N\n" +
	"      rounds back). The CHAT leg follows session.jsonl and appends each NEW\n" +
	"      turn in the chat surface's own rendering language (turn header, ▸ / · /\n" +
	"      ⚙ / ▌ / ↳ gutters, the replay palette), append-only: one clear at open,\n" +
	"      new rows added below the old, so the transcript scrolls instead of\n" +
	"      being repainted.\n" +
	"      The REPLAY leg follows session.jsonl and re-runs each turn on the REAL\n" +
	"      chat surface — the same draw path `gopi chat --replay` uses (editor,\n" +
	"      reserved layout, answer band, the surface's own turn header and tool\n" +
	"      rows). It starts at the LAST turn (real session turn ordinal, not a\n" +
	"      window counter), appends new turns below the old, needs a terminal and\n" +
	"      refuses a pipe.\n" +
	"      The STREAM leg writes the renderer's own screen bytes\n" +
	"      (<id>.screen.stream) verbatim to stdout; the LOG leg prints each new turn\n" +
	"      (session.jsonl) through the same renderer `gopi session log` uses.\n" +
	"      --from auto picks raw when the session has a raw log, else stream when\n" +
	"      the stream has frames, else log (a headless --once session has none).\n" +
	"\n" +
	"Options:\n" +
	"  --from LEG    auto (default) | raw | replay | chat | stream | log\n" +
	"  --all         raw leg only: start at the file's FIRST record instead of the\n" +
	"                default last-request start\n" +
	"  --last N      backfill the last N frames (stream leg), turns (log and chat\n" +
	"                legs) or ROUNDS (raw leg, one R record = one round); 0 = follow\n" +
	"                only what is appended next\n" +
	"  --pace MS     poll interval in milliseconds (default " + strconv.Itoa(sessionTailDefaultPaceMS) + ")\n" +
	"  --wait        keep following after the stream reaches its trailer (wait for\n" +
	"                the next run); by default a trailer ends the follow\n" +
	"  -h            this page\n" +
	"\n" +
	"This verb is READ-ONLY and FOREGROUND: the artifact is opened O_RDONLY, the\n" +
	"session directory is never written, and the follower polls in this process\n" +
	"(no daemon). Every exit writes the terminal-restore sequence last, so the\n" +
	"shell gets its terminal back clean.\n"
