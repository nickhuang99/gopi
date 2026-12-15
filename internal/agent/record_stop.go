// record_stop.go — the ONE channel by which a failed RECORD write stops the run.
//
// WHY THIS EXISTS. The session record (session.jsonl) and the raw HTTP log are
// the only durable evidence a run produces. Every reasoning step that happens
// after the record stops accepting writes is unverifiable: the model goes on
// burning tokens, the console looks normal, and nothing that was concluded can be
// read back afterwards. The operator's ruling (2026-12-06) is damage control:
// **a run whose record cannot be written STOPS** rather than continuing blind.
//
// THE MEASURED FAILURE THIS REPLACES. Both buffered channels used to answer a
// failed write by rebuilding the buffer and continuing (bug 01a24761's fix for
// the SEVEN-HOUR freeze). That cured "one transient failure kills the channel
// for good", and it left the opposite half unstated: a PERSISTENT failure — a
// full disk, a read-only mount, a descriptor that will never accept another
// byte — now costs nothing visible. The record has a hole, the model keeps
// reasoning over it, and the run's whole output is unrecoverable
// (devdoc/rawlog-record-framing.md and devdoc/truncated-run-is-not-completed.md
// carry the measured incidents).
//
// WHY A LATCH AND NOT AN ERROR RETURN. The raw log's write path is
// `deepseek.Client.RawLog`, a callback with NO error return (rawlog.go's
// LogFunc says so in its own words: "the callback cannot return an error"). A
// caller that cannot be handed an error cannot be given a decision either — so
// the decision is made inside the channel (trip the latch) and OBSERVED at the
// one place that owns the loop (the round boundary), which is also the only
// place where stopping costs no further tokens: the next request has not been
// built yet.
//
// WHERE IT IS OBSERVED. `Agent.recordFailure` is asked at every round boundary
// of both loops (loop.go's runEngine, chat_ops.go's ChatOps) and once at the end
// of the no-tools turn (loop.go's Chat). A tripped latch ends the run with an
// engine-forced reason (runend.RecordUnwritable, which is Truncated: the row
// must never close `completed`), so the ledger says the same thing the screen
// does.
package agent

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// errRecordUnwritable is the sentinel a stopped run carries, so a carrier can
// recognise the class without matching text (Rule 14: one spelling, one reader).
var errRecordUnwritable = errors.New("the session record stopped accepting writes")

// IsRecordUnwritable reports whether err is the damage-control stop: a record
// channel (session.jsonl or the raw log) failed to write and the run ended
// because its evidence was gone.
//
// A CARRIER MUST NOT TREAT THIS AS AN ORDINARY FAILED TURN. The chat REPL
// deliberately continues after a failed turn (bug 01a0d513 — one unlucky API
// call must not kill a session), and that is right for a provider error and
// wrong for this one: the evidence channel is gone for the rest of the process's
// life, so every further turn is unrecorded work. The carrier asks THIS
// predicate and leaves.
func IsRecordUnwritable(err error) bool {
	return errors.Is(err, errRecordUnwritable)
}

// recordStop is the latch a record channel trips when its own write failure
// became "this record is not being written". It holds the FIRST failure only
// (`trip` is idempotent): the later ones are consequences, and a reader needs
// the moment the record was lost, not the last time someone noticed.
//
// The zero value is armed-and-quiet, which is what every logger literal in this
// package gets without a constructor change.
type recordStop struct {
	mu  sync.Mutex
	err error
}

// tripped reports the latched failure, or nil while the channel is healthy.
func (s *recordStop) tripped() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// trip latches a record-channel failure and returns the operator-facing error.
// It is called ONCE per channel per process in practice (the first time the
// channel's failure streak reaches writeAlertStreak); a second call keeps the
// first error, because that is the one that dates the loss.
func (s *recordStop) trip(label, path string, now time.Time, cause error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.err = fmt.Errorf("%s: %s stopped accepting writes at %s (%v) — the run STOPS here instead of reasoning without a record. Every record already FLUSHED to disk is complete; the one being written when the disk filled may be cut short, and the resume path drops exactly that tail: `GOPI_RESUME_REPAIR_TRUNCATED_TAIL=1 gopi chat --resume <session>` continues from the last complete request: %w",
		label, path, now.Format(time.RFC3339), cause, errRecordUnwritable)
	return s.err
}

// recordStopSentence is the stderr line printed the moment a run stops for a
// broken record. It names the channel, the path, and what the operator can do —
// Rule 15: a degraded run says so in the one place a person reads.
//
// IT DOES NOT PROMISE A WHOLE TAIL, because that is not true and was measured
// false (2026-12-06): an RLIMIT_FSIZE ceiling cut record #1 at 167 bytes, so the
// file ended mid-record and the naive claim "what is on disk ends at a complete
// record" would have been a sentence contradicted by the same run that printed
// it. What IS true is the pair below: everything already flushed is whole, and
// the resume path knows how to drop the one record the ceiling cut.
func recordStopSentence(label, path string) string {
	return fmt.Sprintf("[gopi] %s: STOPPING this run — the record at %s is not accepting writes, so anything produced from here on could not be read back. The records already flushed are complete; recover the session with `GOPI_RESUME_REPAIR_TRUNCATED_TAIL=1 gopi chat --resume <session>`, which drops only the half-written tail.",
		label, path)
}

// recordFailure reports the latch state of BOTH record channels — the ONE
// question every round boundary asks ("is the evidence still being written?"),
// so the two channels cannot be consulted differently in two loops.
//
// It is nil-safe on both sides: a run with raw logging off (GOPI_RAW_LOG=OFF),
// or a test agent with no loggers at all, has nothing to latch and answers nil.
func (a *Agent) recordFailure() error {
	if a == nil {
		return nil
	}
	if a.SessionLog != nil {
		if err := a.SessionLog.stop.tripped(); err != nil {
			return err
		}
	}
	if a.RawLog != nil {
		if err := a.RawLog.stop.tripped(); err != nil {
			return err
		}
	}
	return nil
}
