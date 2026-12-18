// recover.go — the ONE place that tolerates a FRAMED raw log whose write was cut
// short, and the ONE place that repairs it.
//
// WHY THIS EXISTS. The framed framing is self-describing: a header promises a
// payload length and the record ends exactly there. That is what makes every
// reader exact — and what makes a HALF-WRITTEN record a hard abort: the reader
// hits a header promising 131 bytes with 20 left in the file and cannot know
// whether the log is damaged or the record is merely unfinished. Measured
// 2026-12-05 on the operator's own session (row 01a24801): a disk-full incident
// left exactly that tail, and `gopi chat --resume` refused the session forever —
// `raw log: malformed record framing: record at offset 1621725158 promised 131
// payload bytes, 20 present (unexpected EOF)`. A log damaged by an EXTERNAL cause
// (ENOSPC, power loss, SIGKILL) must not make a session unrecoverable: everything
// before the cut is whole, and the cut is at the very end.
//
// WHAT IS TOLERATED AND WHAT IS NOT. Only the TAIL: the walk here finds the last
// byte offset at which every record before it decodes completely, and the only
// defect it accepts is that the file ends INSIDE the record that starts there.
// Damage anywhere else — a header line that is not a header, a payload byte that
// is not the framing terminator — stays ErrMalformedRecord exactly as it was
// (Rules 15, and the existing TestFramedTruncatedRecordIsReported keeps its
// meaning: the ERROR is still an error, it is the CALLER that may now choose the
// complete prefix and say so).
package rawlogfmt

import (
	"bufio"

	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// The tail-truncation shapes. They are named constants (Rule 1) because the
// message they drive is a Rule 15 contract: one cause gets one sentence, and a
// caller or a test refers to the KIND rather than matching English.
const (
	// TailReasonPayloadMissing — the file ends before the header's promised
	// payload bytes are all on disk (the ordinary ENOSPC / SIGKILL cut).
	TailReasonPayloadMissing = "payload-missing"
	// TailReasonMissingTerminator — the promoted tail shape: the payload IS on
	// disk in full, but the closing framing newline never landed (or the next
	// O_APPEND write glued its record onto the payload, so the byte after the
	// payload is not a terminator). Both are the same cut: this record was never
	// closed, and truncating at its header is the complete prefix.
	TailReasonMissingTerminator = "missing-terminator"
)

// TailTruncation is the measured shape of a cut-short log: where the file stops
// being whole, and what the incomplete record promised versus what is on disk.
// It is a REPORT, never a silent adjustment — Rule 15: the caller that tolerates
// the tail must print this.
type TailTruncation struct {
	// Path is the file this describes.
	Path string
	// Format is the framing it is written in (always FormatFramed).
	Format Format
	// Size is the file's length when it was measured.
	Size int64
	// Complete is the length of the complete-record prefix: the byte offset at
	// which the incomplete record begins, i.e. everything before it decodes.
	Complete int64
	// Offset is the incomplete record's header offset (== Complete).
	Offset int64
	// Promised is the payload length that record's header declared.
	Promised int
	// Present is how many payload bytes the file actually held.
	Present int
	// Reason names which tail shape this is (TailReasonPayloadMissing or
	// TailReasonMissingTerminator), so Detail() can say the right thing.
	Reason string
	// Removed reports whether the tail was truncated away and After is the
	// resulting length. False means the file is untouched and the tail is still
	// there for a later writer to append onto.
	Removed bool
	// After is the file's length after the repair (== Complete when Removed).
	After int64
}

// Dropped is how many bytes the file held past its complete prefix.
func (t TailTruncation) Dropped() int64 { return t.Size - t.Complete }

// Detail renders the report for an operator-facing line: what the record
// promised, what the disk held, and what was done about it. Rule 15 — a tolerated
// truncation is REPORTED, never swallowed, so this sentence travels with every
// resume that survived one.
//
// The two tail shapes carry DIFFERENT sentences (Rule 15: one cause per
// sentence). The mid-payload cut keeps the wording the 2026-12-05 incident
// printed; the missing-terminator cut is the shape the 2026-12-17/18 incident
// produced, and says so in its own words — the payload is here, the newline is
// not.
func (t TailTruncation) Detail() string {
	outcome := fmt.Sprintf("dropped the %d-byte incomplete tail from the recovery and kept %d byte(s) of complete records; the tail is left in place on disk", t.Dropped(), t.Complete)
	if t.Removed {
		outcome = fmt.Sprintf("dropped the %d-byte incomplete tail and kept %d byte(s) of complete records", t.Dropped(), t.Complete)
	}
	if t.Reason == TailReasonMissingTerminator {
		return fmt.Sprintf("the record at offset %d has its complete %d-byte payload on disk but is missing its closing newline (the next byte is not %q, so the framing cannot continue from here — often a later append glued onto the torn record); %s",
			t.Offset, t.Promised, string(RecordTerminator), outcome)
	}
	return fmt.Sprintf("the record at offset %d promised %d payload byte(s) and the file holds %d (unexpected EOF); %s",
		t.Offset, t.Promised, t.Present, outcome)
}

// incompleteRecord is what the walk found at the cut: where the record starts and
// how much of its payload is present. Unexported — TailTruncation is the shape a
// caller sees.
type incompleteRecord struct {
	offset   int64
	promised int
	present  int
	reason   string
}

// TruncatedTail measures the file at path and reports the tail-truncation case,
// or nil when the file is whole.
//
// A LEGACY file answers nil: its framing has no length prelude, so a cut-short
// write still leaves a decodable prefix — the legacy reader reports the missing
// terminator in Record.Terminated and the records before it are whole. There is
// nothing to measure and nothing to repair.
func TruncatedTail(path string) (*TailTruncation, error) {
	format, err := Detect(path)
	if err != nil {
		return nil, err
	}
	if format != FormatFramed {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("raw log: tail scan: %s: %w", path, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("raw log: tail scan: %s: %w", path, err)
	}
	complete, tail, err := walkCompletePrefix(f)
	if err != nil {
		return nil, err
	}
	if tail == nil {
		return nil, nil
	}
	return &TailTruncation{
		Path:     path,
		Format:   format,
		Size:     info.Size(),
		Complete: complete,
		Offset:   tail.offset,
		Promised: tail.promised,
		Present:  tail.present,
		Reason:   tail.reason,
		After:    info.Size(),
	}, nil
}

// RepairTruncatedTail truncates the file at its complete-record prefix, so the
// bytes a later run APPENDS (the raw logger opens with O_APPEND — see
// internal/agent/rawlog.go) land on a record boundary instead of gluing
// themselves onto a half record and producing a second, silently corrupt one.
//
// It refuses the one case where "repair" would be destruction: a file that holds
// NO complete record at all would be emptied, which is not a repair but a
// deletion. That refusal names the file and the byte counts (Rule 15).
//
// The truncation is the caller's decision, never this function's: a caller that
// only wants to know asks TruncatedTail.
func RepairTruncatedTail(path string) (*TailTruncation, error) {
	t, err := TruncatedTail(path)
	if err != nil || t == nil {
		return t, err
	}
	if t.Complete <= 0 {
		return nil, fmt.Errorf("raw log: %s holds no complete record (%d byte(s), all of it one incomplete record at offset %d) — refusing to truncate the whole log", path, t.Size, t.Offset)
	}
	if err := os.Truncate(path, t.Complete); err != nil {
		return nil, fmt.Errorf("raw log: %s: cannot drop the incomplete %d-byte tail: %w", path, t.Dropped(), err)
	}
	t.Removed = true
	t.After = t.Complete
	return t, nil
}

// walkCompletePrefix reads a FRAMED file from its start and returns the byte
// offset at which it stops being whole, plus the record that was cut. A whole
// file answers (its size, nil, nil).
//
// It is a READ-ONLY mirror of the reader's own framing rules — one header line,
// exactly the promised payload, one terminator — so "complete prefix" means the
// same thing here as it does to Reader.
func walkCompletePrefix(r io.Reader) (int64, *incompleteRecord, error) {
	br := bufio.NewReaderSize(r, readerBufBytes)
	var off int64
	for {
		start := off
		line, lerr := br.ReadString(RecordTerminator)
		if lerr != nil && !errors.Is(lerr, io.EOF) {
			return 0, nil, fmt.Errorf("raw log: tail scan: %w", lerr)
		}
		if line == "" {
			return off, nil, nil
		}
		if !strings.HasSuffix(line, string(RecordTerminator)) {
			// The file ended INSIDE a line: a partial line is by definition not a
			// whole record opening (a framed header always ends with the
			// terminator).
			return start, &incompleteRecord{offset: start}, nil
		}
		off += int64(len(line))
		trimmed := strings.TrimRight(line, "\r\n")
		if trimmed == "" || trimmed[0] == '#' {
			// A comment/header line: a boundary in both framings, carrying no
			// payload, so it can never be the cut.
			continue
		}
		_, length, _, ok := ParseHeaderLineAnnotated([]byte(line))
		if !ok {
			// Not a header where one must be: this is damage in the middle of the
			// file, not a truncated tail. It stays the error it always was.
			return 0, nil, fmt.Errorf("%w: no header at offset %d (%q)", ErrMalformedRecord, start, trimString(trimmed))
		}
		payload := make([]byte, length)
		n, perr := io.ReadFull(br, payload)
		if perr != nil && !errors.Is(perr, io.EOF) && !errors.Is(perr, io.ErrUnexpectedEOF) {
			return 0, nil, fmt.Errorf("raw log: tail scan: reading %d payload bytes at offset %d: %w", length, off, perr)
		}
		off += int64(n)
		if n < length {
			return start, &incompleteRecord{offset: start, promised: length, present: n, reason: TailReasonPayloadMissing}, nil
		}
		b, berr := br.ReadByte()
		if berr != nil {
			if errors.Is(berr, io.EOF) {
				// The payload is whole but the framing newline that closes the record
				// never made it to disk: the record is still incomplete.
				return start, &incompleteRecord{offset: start, promised: length, present: n, reason: TailReasonMissingTerminator}, nil
			}
			return 0, nil, fmt.Errorf("raw log: tail scan: framing newline after offset %d: %w", start, berr)
		}
		if b != RecordTerminator {
			// THE TORN-THEN-APPENDED TAIL (2026-12-17/18 incident, session
			// 69057a67): the payload is whole, but the byte that should close
			// the record is not '\n' — the closing newline never landed, and
			// the next O_APPEND write glued its own record onto the payload.
			// The framing cannot continue from here, so this record's header
			// offset IS the complete prefix: a recoverable tail boundary, with
			// its own reason (Rule 15) so the caller can say what was cut.
			// Non-header garbage (a line that is not a header at all) stays
			// ErrMalformedRecord: genuine mid-file damage.
			return start, &incompleteRecord{offset: start, promised: length, present: n, reason: TailReasonMissingTerminator}, nil
		}
		off++
	}
}
