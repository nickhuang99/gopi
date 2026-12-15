// resume_truncated_tail.go — the resume scanner's TOLERANT half, and the ONE
// place that states what a cut-short raw log means for a resume.
//
// THE DEFECT THIS CLOSES (measured 2026-12-05, row 01a24801). The scan that
// recovers a resume checkpoint walked the raw log with a reader that requires
// perfect framing, so a log whose LAST record was half-written — the ordinary
// residue of ENOSPC, power loss or SIGKILL — aborted the whole resume:
//
//	gopi chat: resume: read raw log: raw log: malformed record framing: record at
//	offset 1621725158 promised 131 payload bytes, 20 present (unexpected EOF)
//
// Every record BEFORE that offset was whole, and every request the run completed
// was in them. Refusing the file threw away a recoverable session; the honest
// answer is to recover from the last COMPLETE record and SAY that the tail was
// dropped.
//
// WHAT IS NOT TOLERATED, and why that line is where it is: only a truncation of
// the TAIL is accepted, and only when the complete prefix holds a checkpoint at
// all. Damage in the middle of the file, or a log that is one incomplete record
// from byte zero (nothing to recover), stays the hard error it was — "recover to
// round 0" would be a resume that silently discards the entire run.
package agent

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/rawlogfmt"
)

// scanRawLogCheckpointTolerant is scanRawLogCheckpoint with the tail-truncation
// case recovered instead of refused. It returns the same triple, plus the
// truncation it tolerated (nil when the log is whole, so a caller can keep a
// single code path and never has to ask twice).
//
// THREE OUTCOMES, and the third is the one that keeps honesty:
//
//	whole log, checkpoint found      → (body, size, nil, nil)
//	whole log, no request record     → (nil, size, nil, nil)   the dump fallback's case
//	truncated tail, checkpoint found → (body, size, truncation, nil)   RECOVERED + REPORTED
//	truncated tail, nothing whole    → error, naming the file and the byte counts
//
// The tail is REPAIRED (truncated to its complete prefix) only when the caller
// asks — resumeRepairTailEnv — because the write is a decision about a file the
// operator may still want byte-for-byte. See resumeRepairTailRequested.
func scanRawLogCheckpointTolerant(rawLogPath string) ([]byte, int64, *rawlogfmt.TailTruncation, error) {
	body, size, err := scanRawLogCheckpoint(rawLogPath)
	if err == nil {
		return body, size, nil, nil
	}
	// ONLY the framing error is a candidate for recovery. A missing file, a
	// permission failure, a trimmed log's refusal — each is its own answer and
	// must not be re-read as "truncated tail" (Rule 15: one cause per sentence).
	if !errors.Is(err, rawlogfmt.ErrMalformedRecord) {
		return nil, size, nil, err
	}
	trunc, terr := rawlogfmt.TruncatedTail(rawLogPath)
	if terr != nil {
		// The tail scan itself failed: report the ORIGINAL framing error and the
		// reason the recovery could not proceed, so neither is lost.
		return nil, size, nil, fmt.Errorf("%w (and the tail scan could not measure the cut: %w)", err, terr)
	}
	if trunc == nil {
		// The reader refused, but the file is whole by the tail measure: this is
		// damage the truncation rule does NOT cover. Keep the original refusal.
		return nil, size, nil, err
	}
	if trunc.Complete <= 0 {
		return nil, size, trunc, fmt.Errorf("resume: read raw log: %s: the log is one incomplete record from byte 0 (%d byte(s) on disk, %d promised) — there is no complete record to recover, so there is no checkpoint",
			rawLogPath, trunc.Size, trunc.Promised)
	}
	if resumeRepairTailRequested() {
		repaired, rerr := rawlogfmt.RepairTruncatedTail(rawLogPath)
		if rerr != nil {
			return nil, size, trunc, fmt.Errorf("resume: read raw log: %w", rerr)
		}
		trunc = repaired
	}
	body, size, err = rescanCompletePrefix(rawLogPath, trunc.Complete)
	if err != nil {
		return nil, size, trunc, err
	}
	if len(body) == 0 {
		return nil, size, trunc, fmt.Errorf("resume: %s: the %d byte(s) of complete records hold no → REQUEST checkpoint, and the %d-byte incomplete tail is not a checkpoint either — there is no context to continue from",
			rawLogPath, trunc.Complete, trunc.Dropped())
	}
	return body, size, trunc, nil
}

// rescanCompletePrefix runs the ordinary scan over exactly the complete-record
// prefix, so the recovery reuses the ONE scanner rather than a second copy of its
// rules (Rules 13/14) — and so a prefix that still will not decode reports the
// real framing error instead of a fabricated answer.
//
// It reads through a bounded view rather than a copy: a 1.5 GB log is the shape
// this path exists for, and duplicating it to re-read a prefix would double the
// disk cost of a resume on a disk that just ran out of room.
func rescanCompletePrefix(rawLogPath string, complete int64) ([]byte, int64, error) {
	f, err := os.Open(rawLogPath)
	if err != nil {
		return nil, 0, fmt.Errorf("resume: open raw log: %w", err)
	}
	defer f.Close()
	// A LimitReader, not a shorter file: the walk stops exactly where the complete
	// prefix ends, so no byte past the cut is ever handed to the decoder and the
	// recovery cannot silently depend on the tail still being there.
	format, ferr := rawlogfmt.Detect(rawLogPath)
	if ferr != nil {
		return nil, complete, fmt.Errorf("resume: read raw log: %w", ferr)
	}
	body, err := scanRawLogRecords(io.LimitReader(f, complete), format)
	if err != nil {
		return nil, complete, err
	}
	return body, complete, nil
}

// resumeRepairTailRequested reports whether the operator asked for the tolerated
// tail to be TRUNCATED rather than merely skipped. The default is off: the page's
// bytes are evidence, and the resume does not need them gone to work.
func resumeRepairTailRequested() bool {
	return config.EnvBool(resumeRepairTailEnv)
}

// resumeRepairTailEnv names the operator knob that turns the tolerated truncation
// into a repair. The tail is LEFT IN PLACE by default: dropping bytes from a
// session's only HTTP record is a destructive act on evidence, and the resume
// works without it.
const resumeRepairTailEnv = "GOPI_RESUME_REPAIR_TRUNCATED_TAIL"
