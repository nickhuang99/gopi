package uiclient

// sstream_tail.go — the INCREMENTAL reader of the screen stream: the same
// frame grammar ReadSgrFrames parses, walked in pieces instead of whole.
//
// WHY THIS EXISTS. A live chat's `<session-id>.screen.stream` is appended one
// length-prefixed frame at a time while the session runs (sgrstream.go), and
// it grows to millions of frames (measured 2026-12-29 on session 9f02e537:
// 153 MB, 4,253,503 frames). ReadSgrFrames loads the WHOLE stream into memory
// and returns only when the file ends — a follower that used it would have to
// re-read 153 MB on every poll. The tail reader instead holds a byte OFFSET,
// reads only what was appended since, and hands back whole frames as they
// complete. EOF means "the writer has not written yet", NEVER "the stream is
// over": the only end-of-stream is the trailer record, and the only
// discontinuity is a truncation (the file shrank below the offset, its
// header's `started=` stamp changed, or the path now names a different inode)
// which the caller resets on.
//
// THE GRAMMAR IS SHARED, NOT COPIED (Rule 14). Header decoding is readSgrHeader,
// trailer decoding is readSgrTrailer, record-line splitting is firstRecordLine
// and the length bound is sgrStreamLenPrefixMax — the very functions and
// constant the whole-file readers use, in this package, so `gopi session tail`
// and `gopi screen replay` cannot disagree on a boundary byte by construction.
//
// A FRAME IS ONLY EMITTED WHOLE. Bytes past the last complete frame sit in
// `pending` and are re-parsed on the next poll — that is what makes a 200ms
// poll safe against a writer whose frame is two syscalls (SgrStream.append
// writes the prefix, then the payload): a half-written frame is an incomplete
// record, never a corrupt one.
//
// THE READER IS O_RDONLY. A follower never writes the session directory and
// never touches the writer's lock.
//
// SNAPSHOT SEMANTICS:
//
//	Start(fromOffset) — position at a frame-record offset (0 = the top), read
//	                    the header, and return the frames between `fromOffset`
//	                    and the current end of the file.
//	Poll()            — return only what was appended after the last call.
//
// `SgrTailWindow` answers the other half a `--last N` follower needs without
// reading payloads: WALK the record lines, remember the start offset of the
// last N frames, and answer where the window begins.

import (
	"bufio"
	"fmt"
	"io"
	"os"
)

// TailReader reads screen-stream frames incrementally from a byte offset.
// It is NOT safe for concurrent use: one tail surface owns one reader.
type TailReader struct {
	f        *os.File
	fileInfo os.FileInfo
	offset   int64
	// started is the header's `started=` value, the identity of the run this
	// reader follows.
	started string
	// headerLine is the header's text (without LF), kept by Start so the byte
	// where frame records begin is known without re-reading the file.
	headerLine string
	// headerRead reports whether the header line was consumed.
	headerRead bool
	// trailerSeen reports whether the closing record was read.
	trailerSeen bool
	// pending holds unconsumed bytes (a partial record line, or the payload of
	// a frame whose bytes have not all arrived).
	pending []byte
	// need / have track a frame the writer has announced but not completed.
	need int
	have int
}

// TailChange is what one call produced.
type TailChange struct {
	// Frames are the complete frames read in this call, in stream order.
	Frames [][]byte
	// Trailer is the closing record, when the stream reached close-out.
	Trailer *SgrStreamMeta
	// Header is the decoded header, present on the call that read it.
	Header *SgrStreamMeta
	// Reopened is set when the stream was reopened (shrank, changed started,
	// or was replaced by a new file) and the reader reset to 0.
	Reopened *TailReopened
	// AtEnd is the byte offset the reader has consumed up to after this call.
	AtEnd int64
}

// TailReopened reports that the stream now belongs to a different run.
type TailReopened struct {
	Reason     string
	OldStarted string
	NewStarted string
}

// TailOpen opens a screen stream for incremental reading, O_RDONLY — a tailer
// never writes the session directory.
func TailOpen(path string) (*TailReader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("uiclient: cannot open the screen stream %s: %w", path, err)
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close() //stylegate:ignore the stat failed; the close cannot change the error reported below
		return nil, fmt.Errorf("uiclient: cannot measure the screen stream %s: %w", path, err)
	}
	return &TailReader{f: f, fileInfo: fi}, nil
}

// Path is the artifact this reader follows.
func (r *TailReader) Path() string {
	if r == nil || r.f == nil {
		return ""
	}
	return r.f.Name()
}

// Offset is the byte position this reader has consumed up to.
func (r *TailReader) Offset() int64 { return r.offset }

// Started is the header's start stamp (the run identity).
func (r *TailReader) Started() string { return r.started }

// HeaderRead reports whether the header has been consumed.
func (r *TailReader) HeaderRead() bool { return r.headerRead }

// TrailerSeen reports whether the closing record was read.
func (r *TailReader) TrailerSeen() bool { return r.trailerSeen }

// Close releases the descriptor.
func (r *TailReader) Close() error {
	if r == nil || r.f == nil {
		return nil
	}
	f := r.f
	r.f = nil
	return f.Close()
}

// Start positions the reader at byte offset from (0 = the top of the file,
// otherwise a frame RECORD's length-prefix offset as SgrTailWindow returns),
// reads the header, and returns the frames between `from` and the current end.
//
// A `from` past the end is clamped to the end: the caller asked to follow from
// there, and "there is nothing there yet" is a state of the world, not an
// error (the analogous refusal in screen replay --from past the end is about
// an INDEX into a finished recording, which is a different question).
func (r *TailReader) Start(from int64) (TailChange, error) {
	st, err := r.f.Stat()
	if err != nil {
		return TailChange{}, fmt.Errorf("uiclient: cannot measure the screen stream %s: %w", r.Path(), err)
	}
	r.fileInfo = st
	size := st.Size()
	if from < 0 {
		from = 0
	}
	if from > size {
		from = size
	}
	r.offset = 0
	r.pending = r.pending[:0]
	r.need, r.have = 0, 0
	r.headerRead = false
	r.trailerSeen = false
	r.started = ""
	// The header always sits at offset 0. Read its first line regardless of
	// `from`, so Started() is the run's identity even when the window starts
	// deep inside the file. A file whose header has no LF yet (mid-write of a
	// just-truncated stream) is not an error: poll again later.
	if size > 0 {
		line, ok, herr := r.firstLine()
		if herr != nil {
			return TailChange{}, herr
		}
		if ok {
			head, derr := readSgrHeader(line)
			if derr != nil {
				return TailChange{}, fmt.Errorf("uiclient: %w", derr)
			}
			r.started = head.Started
			r.headerLine = line
			r.headerRead = true
		}
	}
	if !r.headerRead {
		// The header line is not fully written yet: nothing to read from.
		return TailChange{}, nil
	}
	headerEnd := int64(len(r.headerLine)) + 1
	if from < headerEnd {
		from = headerEnd
	}
	r.offset = from
	ch, err := r.drain()
	if err != nil {
		return ch, err
	}
	if from == headerEnd && ch.Header == nil && r.headerRead {
		// The header was read directly from the file (not through consume),
		// so report it on this call.
		head := SgrStreamMeta{Started: r.started}
		ch.Header = &head
	}
	return ch, nil
}

// Poll advances from the last consumed offset and returns what was appended
// since. A truncation, a changed `started=` or a replaced inode is reported in
// Reopened (with the reader already reset and the new header read).
func (r *TailReader) Poll() (TailChange, error) {
	var ch TailChange
	if r.f == nil {
		return ch, fmt.Errorf("uiclient: the screen stream %s is closed", r.Path())
	}
	st, err := r.f.Stat()
	if err != nil {
		return ch, fmt.Errorf("uiclient: cannot measure the screen stream %s: %w", r.Path(), err)
	}
	size := st.Size()
	if size < r.offset {
		return r.reopen("file shrank below the read offset")
	}
	// A replaced file (unlinked and recreated at the same path) leaves our
	// descriptor on the dead inode: the size looks unchanged. os.SameFile is
	// the cheap detector for that swap.
	if cur, serr := os.Stat(r.Path()); serr == nil && r.fileInfo != nil && !os.SameFile(r.fileInfo, cur) {
		return r.reopenInode(cur)
	}
	if r.headerRead && size > r.offset {
		// A reopened file can keep its size and change only its header: detect
		// a `started=` change before consuming.
		if line, ok, herr := r.firstLine(); herr == nil && ok {
			if head, derr := readSgrHeader(line); derr == nil && r.started != "" && head.Started != r.started {
				return r.reopen("the header's started= changed — the session opened a new run")
			}
		}
	}
	return r.drain()
}

// drain reads from r.offset to the current size into pending and consumes it.
func (r *TailReader) drain() (TailChange, error) {
	var ch TailChange
	st, err := r.f.Stat()
	if err != nil {
		return ch, fmt.Errorf("uiclient: cannot measure the screen stream %s: %w", r.Path(), err)
	}
	size := st.Size()
	if size < r.offset {
		return r.reopen("file shrank below the read offset")
	}
	if size > r.offset {
		buf := make([]byte, size-r.offset)
		n, rerr := r.f.ReadAt(buf, r.offset)
		if rerr != nil && rerr != io.EOF {
			return ch, fmt.Errorf("uiclient: cannot read the screen stream %s at %d: %w", r.Path(), r.offset, rerr)
		}
		r.pending = append(r.pending, buf[:n]...)
	}
	out, err := r.consume(ch)
	if err != nil {
		return out, err
	}
	out.AtEnd = r.offset
	return out, nil
}

// consume walks r.pending and returns the complete frames it holds.
func (r *TailReader) consume(ch TailChange) (TailChange, error) {
	if !r.headerRead {
		line, ok := firstRecordLine(r.pending)
		if !ok {
			return ch, nil
		}
		head, herr := readSgrHeader(line)
		if herr != nil {
			return ch, fmt.Errorf("uiclient: %w", herr)
		}
		r.consumeBytes(len(line) + 1)
		r.started = head.Started
		r.headerRead = true
		ch.Header = &head
	}
	for len(r.pending) > 0 {
		if r.need > 0 {
			take := r.need - r.have
			if take > len(r.pending) {
				take = len(r.pending)
			}
			r.have += take
			r.consumeBytes(take)
			if r.have < r.need {
				return ch, nil // frame not complete yet: wait
			}
			frame := make([]byte, r.need)
			if rerr := r.readFrameAt(frame, r.offset-int64(r.need)); rerr != nil {
				return ch, rerr
			}
			ch.Frames = append(ch.Frames, frame)
			r.need, r.have = 0, 0
			continue
		}
		line, ok := firstRecordLine(r.pending)
		if !ok {
			if len(r.pending) > sgrRangeLineMax {
				return ch, fmt.Errorf("uiclient: a screen-stream record line exceeds %d bytes at offset %d", sgrRangeLineMax, r.offset-int64(len(r.pending)))
			}
			return ch, nil
		}
		if IsSgrStreamTrailerLine(line) {
			var meta SgrStreamMeta
			if terr := readSgrTrailer(line, &meta); terr != nil {
				return ch, fmt.Errorf("uiclient: %w", terr)
			}
			r.consumeBytes(len(line) + 1)
			r.trailerSeen = true
			ch.Trailer = &meta
			return ch, nil
		}
		n, perr := parseTailFrameLength(line)
		if perr != nil {
			return ch, perr
		}
		r.consumeBytes(len(line) + 1)
		if n == 0 {
			ch.Frames = append(ch.Frames, []byte{})
			continue
		}
		r.need, r.have = n, 0
	}
	return ch, nil
}

// reopen resets the reader to offset 0 after the stream was reopened.
func (r *TailReader) reopen(reason string) (TailChange, error) {
	old := r.started
	r.reset()
	ch, err := r.Poll()
	if err != nil {
		return ch, err
	}
	ch.Reopened = &TailReopened{Reason: reason, OldStarted: old, NewStarted: r.started}
	return ch, nil
}

// reopenInode is reopen for a stream replaced by a new file at the same path.
func (r *TailReader) reopenInode(cur os.FileInfo) (TailChange, error) {
	old := r.started
	nf, err := os.Open(r.Path())
	if err != nil {
		return TailChange{}, fmt.Errorf("uiclient: cannot reopen the screen stream %s: %w", r.Path(), err)
	}
	if r.f != nil {
		_ = r.f.Close() //stylegate:ignore the old descriptor is replaced by the freshly opened one; its close cannot change the result
	}
	r.f = nf
	r.fileInfo = cur
	r.reset()
	ch, err := r.Poll()
	if err != nil {
		return ch, err
	}
	ch.Reopened = &TailReopened{Reason: "the stream file was replaced by a new one (new inode)", OldStarted: old, NewStarted: r.started}
	return ch, nil
}

// Reset rewinds to offset 0 without reporting a reopen.
func (r *TailReader) Reset() { r.reset() }

func (r *TailReader) reset() {
	r.offset = 0
	r.started = ""
	r.headerRead = false
	r.trailerSeen = false
	r.pending = r.pending[:0]
	r.need, r.have = 0, 0
}

// consumeBytes drops n bytes from the front of pending and advances offset.
func (r *TailReader) consumeBytes(n int) {
	r.offset += int64(n)
	if n >= len(r.pending) {
		r.pending = r.pending[:0]
		return
	}
	r.pending = append(r.pending[:0], r.pending[n:]...)
}

// readFrameAt reads len(frame) payload bytes at off into frame.
func (r *TailReader) readFrameAt(frame []byte, off int64) error {
	n, err := r.f.ReadAt(frame, off)
	if err != nil && err != io.EOF {
		return fmt.Errorf("uiclient: cannot read a %d-byte frame at offset %d of %s: %w", len(frame), off, r.Path(), err)
	}
	if n != len(frame) {
		return fmt.Errorf("uiclient: frame at offset %d of %s is short: got %d of %d byte(s)", off, r.Path(), n, len(frame))
	}
	return nil
}

// firstLine reads the first LF-terminated line of the file from offset 0.
// ok is false when there is no complete line yet (the stream is empty or its
// header is mid-write).
func (r *TailReader) firstLine() (string, bool, error) {
	st, err := r.f.Stat()
	if err != nil {
		return "", false, fmt.Errorf("uiclient: cannot measure the screen stream %s: %w", r.Path(), err)
	}
	if st.Size() == 0 {
		return "", false, nil
	}
	want := st.Size()
	if want > 4096 {
		want = 4096
	}
	buf := make([]byte, want)
	n, rerr := r.f.ReadAt(buf, 0)
	if rerr != nil && rerr != io.EOF {
		return "", false, fmt.Errorf("uiclient: cannot read the screen stream %s: %w", r.Path(), rerr)
	}
	line, ok := firstRecordLine(buf[:n])
	return line, ok, nil
}

// firstRecordLine returns the first LF-terminated line of b WITHOUT its LF.
func firstRecordLine(b []byte) (string, bool) {
	for i := 0; i < len(b); i++ {
		if b[i] == '\n' {
			return string(b[:i]), true
		}
	}
	return "", false
}

// parseTailFrameLength parses a frame's decimal length prefix, using the SAME
// bound the whole-file reader uses (sgrStreamLenPrefixMax).
func parseTailFrameLength(line string) (int, error) {
	if line == "" {
		return 0, fmt.Errorf("uiclient: screen-stream frame prefix is empty")
	}
	n := 0
	for i := 0; i < len(line); i++ {
		c := line[i]
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("uiclient: screen-stream frame prefix %q is not a length in 0..%d", line, sgrStreamLenPrefixMax)
		}
		n = n*10 + int(c-'0')
		if n > sgrStreamLenPrefixMax {
			return 0, fmt.Errorf("uiclient: screen-stream frame prefix %q is not a length in 0..%d", line, sgrStreamLenPrefixMax)
		}
	}
	return n, nil
}

// SgrTailWindow answers where a `--last N` window BEGINS: the byte offset of
// the N-th-from-last frame's record (its length-prefix line), plus what the
// walk learned about the stream.
//
// THE WALK IS SEQUENTIAL AND BUFFERED, NOT A ReaderAt PER RECORD — measured on
// the live 153 MB stream of session 9f02e537 (4,253,503 frames): a ReaderAt per
// record would pay millions of syscalls and miss the 1-second budget a follower
// is opened for, while one buffered sequential pass reads the file once and
// skips each payload with io.CopyN. The GRAMMAR is the same one the whole-file
// readers use (readSgrHeader / readSgrTrailer / parseTailFrameLength /
// sgrStreamLenPrefixMax), so the bytes this window selects are the bytes
// `gopi screen replay` emits for the same frames.
//
// It reads NO payload into memory: the walk is record lines + a discard of each
// payload. lastN == 0 answers the offset just past the last COMPLETE frame (a
// half-written trailing frame is re-read, so the follower still sees it whole).
//
// An empty stream, or one whose header has no LF yet (mid-write), answers
// (0, zero meta, 0, nil): there is no window yet and the follower starts from
// the top as soon as bytes arrive.
func SgrTailWindow(path string, lastN int) (offset int64, meta SgrStreamMeta, frames int, err error) {
	f, oerr := os.Open(path)
	if oerr != nil {
		return 0, meta, 0, fmt.Errorf("uiclient: cannot open the screen stream %s: %w", path, oerr)
	}
	defer f.Close() //stylegate:ignore a read-only open; the close cannot change the walk result
	st, serr := f.Stat()
	if serr != nil {
		return 0, meta, 0, fmt.Errorf("uiclient: cannot measure the screen stream %s: %w", path, serr)
	}
	size := st.Size()
	if size == 0 {
		return 0, meta, 0, nil
	}
	r := bufio.NewReaderSize(f, sgrTailScanBufBytes)
	line, herr := tailScanLine(r)
	if herr != nil {
		return 0, meta, 0, herr
	}
	if line == "" {
		// No complete header line yet: a stream mid-write. Nothing to window.
		return 0, meta, 0, nil
	}
	meta, derr := readSgrHeader(line)
	if derr != nil {
		return 0, meta, 0, fmt.Errorf("uiclient: %w", derr)
	}
	headerEnd := int64(len(line)) + 1
	pos := headerEnd
	var ring []int64
	for pos < size {
		recStart := pos
		rec, rerr := tailScanLine(r)
		if rerr != nil {
			return 0, meta, 0, rerr
		}
		if rec == "" {
			// The trailing partial line is not a record: stop before it.
			break
		}
		pos += int64(len(rec)) + 1
		if IsSgrStreamTrailerLine(rec) {
			if terr := readSgrTrailer(rec, &meta); terr != nil {
				return 0, meta, 0, fmt.Errorf("uiclient: %w", terr)
			}
			pos = recStart
			break
		}
		n, perr := parseTailFrameLength(rec)
		if perr != nil {
			return 0, meta, 0, perr
		}
		if pos+int64(n) > size {
			// The frame is announced but not finished: everything before it is
			// intact, and this frame belongs to the window when the follower
			// starts there (a partially written frame still starts at an
			// offset a tail reader can wait on).
			pos = recStart
			if lastN > 0 {
				ring = pushTailOffset(ring, lastN, recStart)
			}
			break
		}
		if _, serr := io.CopyN(io.Discard, r, int64(n)); serr != nil {
			return 0, meta, 0, fmt.Errorf("uiclient: cannot skip a %d-byte frame payload at offset %d of %s: %w", n, pos, path, serr)
		}
		pos += int64(n)
		if lastN > 0 {
			ring = pushTailOffset(ring, lastN, recStart)
		}
	}
	if lastN <= 0 {
		return pos, meta, 0, nil
	}
	if len(ring) == 0 {
		return headerEnd, meta, 0, nil
	}
	return ring[0], meta, len(ring), nil
}

// pushTailOffset appends a frame start offset to a ring bounded at lastN.
func pushTailOffset(ring []int64, lastN int, off int64) []int64 {
	if len(ring) == lastN {
		copy(ring, ring[1:])
		ring[len(ring)-1] = off
		return ring
	}
	return append(ring, off)
}

// tailScanLine reads one LF-terminated line WITHOUT its LF. It returns "" when
// the reader is at EOF or the trailing line has no LF yet (no record there).
func tailScanLine(r *bufio.Reader) (string, error) {
	for {
		sl, err := r.ReadSlice('\n')
		if err == nil {
			return string(sl[:len(sl)-1]), nil
		}
		if err == bufio.ErrBufferFull {
			// A record line longer than the scan window is not this format's
			// shape (a decimal prefix, a header, a trailer are all < 1 KB).
			return "", fmt.Errorf("uiclient: a screen-stream record line exceeds the %d-byte scan buffer", sgrTailScanBufBytes)
		}
		if err == io.EOF {
			return "", nil
		}
		return "", fmt.Errorf("uiclient: cannot read the screen stream: %w", err)
	}
}

// sgrTailScanBufBytes is the buffered read window of the window walk: large
// enough that a 153 MB stream is a handful of thousand reads, small enough not
// to be a memory statement (Rule 1: named).
const sgrTailScanBufBytes = 256 * 1024
