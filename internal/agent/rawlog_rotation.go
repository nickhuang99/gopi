package agent

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/scratch"
)

// rawlog_rotation.go — the SIZE CAP of a live raw log, and what reaching it
// does.
//
// WHY IT EXISTS. A session's `*.raw.log` is appended for the whole life of the
// run and was bounded by NOTHING in process: the only bound was the OFFLINE
// rewrite `gopi session gc --trim-raw-log`, which is a verb somebody has to run
// — it never fires while the file is growing. On a small disk the wire log of
// one runaway run is enough to fill the partition (the 25 GB searchbox volume
// that motivated this; measured on the operator's host the raw-log population
// ran to p50 48 MiB / p90 116 MiB / max 1516 MiB per file).
//
// WHAT IT DOES. When the live log reaches the configured cap
// (config.RawLogMaxBytes; 0 = unlimited) the writer ROTATES:
//
//	1 flush + fsync the current segment (every record in it is whole);
//	2 rename it aside to <name>.1.raw.log (one previous segment is kept; a
//	  segment already there is dropped — the cap bounds the SET, not only one
//	  file);
//	3 open a fresh segment at the SAME path and stamp it with a ROTATED header.
//
// WHY THE PATH STAYS THE SAME. The session's `session_start` event records the
// raw-log path ABSOLUTELY, and every reader (`gopi session raw <id>`, the
// checkpoint scan, the resume pairing) resolves through it or through the
// basename beside the record. A rotation that moved the CURRENT path would make
// an in-flight session's own log unresolvable; keeping the newest segment at
// the recorded path means every reader keeps reading the newest bytes, and the
// rotated segment keeps the declared `.raw.log` suffix so the declared
// `session-raw` tree and `gopi session gc --trim-raw-log` still see it
// (scratch.RotatedRawLogPath, one definition).
//
// WHAT IT DOES NOT DO. It never rotates an EMPTY segment (a file that holds no
// byte yet is not rotated ahead of the record that creates its first content
// only when the record itself is under the cap; a single record larger than the
// cap lands whole in its own segment and is never split or dropped — a raw log
// that lost a record would be worse than a big file), and it never touches an
// injected sink (the recovery tests' in-memory writer) — the rotation requires
// a real *os.File and the path it was opened at.

// rawLogRotatedHeaderPrefix opens the header of a FRESH segment a rotation
// created. It is a `#` line for the same reason the creation and resume
// headers are (rawlogfmt steps over `#` lines): it carries no record and can
// never be mistaken for one. The session field is present so the prior-run
// witness (rawLogHeaderLineNamesSession) still recognises the file as this
// session's.
const rawLogRotatedHeaderPrefix = "# gopi session raw HTTP log — rotated "

// rawLogRotatedKeptSegments is how many previous segments a rotation keeps.
// ONE: the current segment plus one previous is what a debugging reader asks
// for ("what did we send just before the cut"), and the cap bounds the whole
// set at roughly 2x the configured cap.
const rawLogRotatedKeptSegments = 1

// rawLogConfiguredCapBytes is the ONE read of the knob for the writer
// (config.RawLogMaxBytes, Rule 2). 0 = unlimited.
func rawLogConfiguredCapBytes() int64 {
	return config.RawLogMaxBytes().Bytes
}

// rotateIfNeededLocked rotates the logger's segment when adding recordBytes to
// it would pass the cap. Caller must hold rl.mu. It returns an error only when
// a rotation was attempted and could not complete; the caller reports it and
// keeps writing to what it has (the cap is a hygiene bound, never a reason to
// lose the record that is being written).
//
// The decision is taken BEFORE the record is buffered, so the record lands
// whole in the fresh segment.
func (rl *RawLogger) rotateIfNeededLocked(recordBytes int) error {
	if rl.rotateCap <= 0 || rl.file == nil || rl.path == "" {
		return nil
	}
	// The size the record would make: what is on disk + what is still in the
	// buffer + this record.
	if rl.written+int64(rl.buffered)+int64(recordBytes) <= rl.rotateCap {
		return nil
	}
	// An EMPTY segment holding only the header is not rotated ahead of its first
	// record: a segment is rotated only when it already carries a record, so a
	// cap smaller than one record cannot spin a rotation per record forever.
	if rl.written == 0 && rl.buffered == 0 {
		return nil
	}
	// FLUSH FIRST: the segment being renamed aside must hold whole records.
	if rl.buffered > 0 {
		if err := rl.buf.Flush(); err != nil {
			return fmt.Errorf("raw log: cannot flush %s before rotating it: %w", rl.path, err)
		}
		rl.written += int64(rl.buffered)
		rl.buffered = 0
	}
	if err := rl.file.Sync(); err != nil {
		return fmt.Errorf("raw log: cannot sync %s before rotating it: %w", rl.path, err)
	}

	// Rename aside: <name>.1.raw.log. A segment already there is older than the
	// one we are keeping — the cap bounds the SET, so it is dropped, together
	// with any segment past the kept count (rawLogRotatedKeptSegments).
	for i := rawLogRotatedKeptSegments; i >= 1; i-- {
		if rerr := os.Remove(scratch.RotatedRawLogPath(rl.path, i)); rerr != nil && !os.IsNotExist(rerr) {
			return fmt.Errorf("raw log: cannot drop the superseded rotated segment %s: %w", scratch.RotatedRawLogPath(rl.path, i), rerr)
		}
	}
	first := scratch.RotatedRawLogPath(rl.path, 1)
	if err := os.Rename(rl.path, first); err != nil {
		return fmt.Errorf("raw log: cannot rotate %s aside to %s: %w", rl.path, first, err)
	}
	f, err := os.OpenFile(rl.path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		// Put the segment back where it was: the session's recorded path must
		// keep resolving to SOMETHING (the log it wrote so far).
		if back := os.Rename(first, rl.path); back != nil {
			return fmt.Errorf("raw log: rotated %s aside to %s but cannot open the fresh segment: %w; moving it back also failed: %w", rl.path, first, err, back)
		}
		return fmt.Errorf("raw log: cannot open the fresh segment at %s after rotating the old one aside: %w", rl.path, err)
	}
	rotatedBytes := rl.written
	old := rl.file
	rl.file = f
	rl.sink = f
	rl.buf = bufio.NewWriterSize(f, rawLogSyncThreshold)
	rl.buffered = 0
	rl.written = 0
	writeRawLogRotatedHeader(f, rl.path, rl.runID)
	if fi, serr := f.Stat(); serr == nil {
		rl.written = fi.Size()
	}
	if cerr := old.Close(); cerr != nil {
		return fmt.Errorf("raw log: rotated %s beside %s but closing the old segment failed: %w", rl.path, first, cerr)
	}
	// Rule 15: a rotation is announced — the operator learns where the bytes went.
	fmt.Fprintf(os.Stderr, "[gopi] %s: rotated %s (%d bytes, cap %d) aside to %s; a fresh segment now holds %d bytes\n",
		rawLogLabel, rl.path, rotatedBytes, rl.rotateCap, first, rl.written)
	return nil
}

// writeRawLogRotatedHeader stamps a rotated segment — the same facts the
// creation header carries, no more: which session, which pid, which log, and
// that this segment began by rotation. Like the creation and resume headers it
// goes straight to the file so a run that dies before its first round still
// leaves the fact that the segment exists.
func writeRawLogRotatedHeader(f *os.File, path, runID string) {
	fields := []string{
		rawLogRotatedHeaderPrefix + time.Now().UTC().Format(time.RFC3339),
		fmt.Sprintf("pid=%d", os.Getpid()),
	}
	if runID != "" {
		fields = append(fields, rawLogSessionFieldKey+runID)
	}
	fields = append(fields, rawLogLogFieldKey+filepath.Base(path))
	_, _ = fmt.Fprintln(f, strings.Join(fields, " ")) //stylegate:ignore the raw log is a best-effort audit channel; a refused header line cannot be reported without re-entering the same writer
	_ = f.Sync()                                      //stylegate:ignore sync on the rotation path; nothing reads the result
}
