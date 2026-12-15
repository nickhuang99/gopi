package agent

import (
	"bufio"
	"fmt"
	"io"
	"time"
)

// writeAlertStreak is how many CONSECUTIVE failed writes a buffered record
// writer must accumulate before it escalates from "the error travels back to
// the caller" to "a line the operator sees on stderr".
//
// WHY A SECOND CHANNEL IS NEEDED AT ALL: every caller of the raw log's write
// path is a best-effort callback with no error return, and the session log's
// round-boundary Sync is called with its return value discarded. So an error
// that only travels back can be — and measurably was — invisible while the
// record sat frozen for hours (bug 01a24761: one transient ENOSPC at 20:47,
// session.jsonl and raw.log unchanged for the next five hours, the console
// normal the whole time).
//
// WHY NOT 1: a single failed write is a routed error with a moment on it, and
// shouting on every transient EINTR would train the reader to ignore the line.
// The threshold is the point at which "a write failed" has become "this record
// is not being written", which is the fact no caller can recover from.
const writeAlertStreak = 3

// writeFailureTracker records the SHAPE of a buffered writer's failure streak:
// when the current run of failures began, how many attempts it has taken, and
// whether the streak has already been escalated (so the alert fires once per
// streak rather than once per write).
//
// It exists because the pre-fix error text could not tell two different
// situations apart: a failure HAPPENING NOW, and a REPLAY of an older one.
// bufio.Writer is sticky — once it records an error, every later Write and
// Flush returns that same error, so for five hours every round reported "no
// space left on device" about a moment two hours gone, and a diagnostician
// reading it would (and did) go looking for a full disk that was not full.
// The recovered() half is what lets the same tracker say "it is fine again,
// and here is the window that is missing".
type writeFailureTracker struct {
	first  time.Time
	streak int
	warned bool
}

// failed records one more consecutive failure and reports the streak's first
// moment, its length, and whether THIS failure is the one that must escalate.
func (t *writeFailureTracker) failed(now time.Time) (first time.Time, streak int, alert bool) {
	if t.streak == 0 {
		t.first = now
	}
	t.streak++
	if t.streak < writeAlertStreak {
		return t.first, t.streak, false
	}
	if t.warned {
		return t.first, t.streak, false
	}
	t.warned = true
	return t.first, t.streak, true
}

// pending reports whether a failure streak is currently open — i.e. the last
// thing this channel knows about itself is "a write failed", and nothing since
// has PROVEN otherwise.
//
// It exists because "the buffer accepted my bytes" is not proof (measured
// 2026-12-06): bufio accepts bytes it has not written, so a channel that is
// permanently full keeps looking healthy from the caller's side while every
// flush fails. The caller asks THIS to decide whether a success needs the
// stronger evidence of a flush before the streak may be closed.
func (t *writeFailureTracker) pending() bool { return t.streak > 0 }

// recovered clears the streak and answers whether one had ESCALATED — the
// caller prints the recovery line (with the window it covers) when ok is true.
//
// A SINGLE failed write is deliberately quiet here: it already travels back to
// its caller with a moment on it, and printing a recovery line beside one
// transient EINTR would teach the reader to ignore the pair that matters. Only
// a streak that actually reached writeAlertStreak — the point at which the
// record was not being written at all — earns the announcement, because only
// then is a window genuinely missing from the record.
func (t *writeFailureTracker) recovered() (first time.Time, streak int, ok bool) {
	warned := t.warned
	first, streak = t.first, t.streak
	t.first = time.Time{}
	t.streak = 0
	t.warned = false
	if streak == 0 || !warned {
		return time.Time{}, 0, false
	}
	return first, streak, true
}

// rebuildRecordBuffer is the ONE implementation of "a buffered record writer
// failed; make it able to try again", shared by every bufio-backed record
// channel in this package (the session log and all three raw-log constructors
// build the same type, so this is one call per channel, not one per
// constructor).
//
// buf.Reset(w) is the whole fix: it discards the buffered bytes AND the sticky
// error bufio recorded, so the next Write reaches w again. Its cost is bounded
// to the bytes that were in flight — the record being written — which is the
// trade this exists to make: one failure costs one line, never the channel.
// (Without it, bufio returns the SAME error from every later Write and Flush
// without attempting I/O, which is how two channels froze for seven hours.)
func rebuildRecordBuffer(buf *bufio.Writer, w io.Writer) {
	buf.Reset(w)
}

// failedWrite is the ONE spelling of a record-writer failure, shared by the
// session log and the raw log so the two channels cannot describe the same
// event differently.
//
// The text names BOTH halves on purpose. "now" is when this attempt failed;
// "first" is when the streak began. A single failure says so explicitly,
// because the reader of the old text had no way to know whether the disk was
// full at the moment they read the line or hours earlier — and that ambiguity
// is what sent the investigation to `df` instead of to this function.
func failedWrite(label, path string, now, first time.Time, streak int, cause error) error {
	if streak <= 1 {
		return fmt.Errorf("%s: the write to %s failed at %s — THIS is the attempt that failed (a fresh error, not a replay of an older one); the buffer was discarded and rebuilt, so only the line being written was lost: %w",
			label, path, now.Format(time.RFC3339), cause)
	}
	return fmt.Errorf("%s: the write to %s failed AGAIN at %s — %d consecutive failures, the first was at %s; the buffer is rebuilt after every one, so the record has a gap covering that window: %w",
		label, path, now.Format(time.RFC3339), streak, first.Format(time.RFC3339), cause)
}

// writeRecoveredAlert is the line printed when a failure streak ends: the
// record is being written again, and the operator is told which window is
// missing from it, because a silent recovery would leave "the log jumps from
// 20:47 to 01:40" looking like a session that did nothing for five hours.
func writeRecoveredAlert(label, path string, first time.Time, streak int) string {
	return fmt.Sprintf("[gopi] %s: writes to %s RECOVERED after %d failed attempt(s) starting %s — everything produced in that window is MISSING from the record",
		label, path, streak, first.Format(time.RFC3339))
}
