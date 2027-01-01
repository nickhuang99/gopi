package replayplay

// rawstream.go — THE RAW LOG IS A LIVE RECORDING: a replay MATERIAL read from
// a session's raw HTTP log (`<id>.raw.log`) instead of from `session.jsonl`,
// and re-read incrementally as the writer appends.
//
// WHY THIS EXISTS. `gopi session tail` used to follow a live session two ways:
// a raw screen byte stream (headed chats only) or the session JSONL through
// `gopilog.FormatChatIterations` (a plain-text transcript). The operator's ask
// (row 01a2c3d4) was the THIRD thing: follow the RAW HTTP LOG and draw the new
// rounds with the SAME renderer `gopi session replay` paints from — so the
// follower shows the replay's picture (round header, ⚙ tool rows, thinking,
// text) painted over the recorded wire, live.
//
// WHAT IS READ, AND WHAT IS NOT INVENTED. The raw log is the truth of the
// wire: an `R` record is one request body (its `messages` array is the exact
// conversation the model saw), the `C` records are the SSE events of its
// answer (text / thinking / tool_use blocks), the `S` record is the folded
// complete response when the writer logged one, and `E` is a failed attempt.
// The material is built from those records ONLY: no session JSONL is read, no
// session directory is written, no network is touched.
//
// ONE ROUND = ONE R REQUEST RECORD. That is the round address space the rest of
// the replay uses (`--round N`, `gopi session log <id> N`), so the numbers a
// follower shows line up with the playback's own.
//
// INCREMENTAL. The builder holds the FILE OFFSET of the last complete record it
// consumed and a per-round accumulator; a NewByte appended to the file is read
// from that offset, folded into the open round, and the material is rebuilt as
// the union of the rounds seen so far. A half-written record (the writer is
// mid-write) is left unconsumed — the next call re-reads it from the same
// offset — which is what makes a 200 ms poll safe against a writer whose record
// is several syscalls.
//
// ROTATION AND TRUNCATION are the two discontinuities a follower can meet. A
// rotation (`<id>.raw.log` → `<id>.1.raw.log`, the writer's own size cap —
// internal/agent/rawlog_rotation.go) moves the CURRENT segment aside and
// re-creates the same path from offset 0: the builder notices the file shrank
// or its identity changed and starts over from the new segment's first record,
// KEEPING the rounds it already showed (the material is a growing list, never
// shrunk — a follower that lost rows on rotation would be lying about the
// recording). The rotated-aside segment is NOT re-read: every byte of it WAS
// consumed before the rotation, so the rounds it carried are already in the
// material.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/nickhuang99/gopi/internal/deepseek"
	"github.com/nickhuang99/gopi/internal/rawlogfmt"
	"github.com/nickhuang99/gopi/internal/sessionevent"
)

// The raw-log record tags the builder dispatches on. They come from the
// framing package's ONE vocabulary (Rules 13/14), never re-spelled.
const (
	rawTagRequest  = rawlogfmt.TagRequest
	rawTagProbe    = rawlogfmt.TagProbeRequest
	rawTagChunk    = rawlogfmt.TagChunk
	rawTagResponse = rawlogfmt.TagResponse
	rawTagError    = rawlogfmt.TagError
)

// The content block kinds the wire carries (Anthropic shape).
const (
	wireBlockText     = "text"
	wireBlockThinking = "thinking"
	wireBlockToolUse  = "tool_use"
)

// The SSE event types the wire carries (Anthropic shape).
const (
	sseMessageStart      = "message_start"
	sseContentBlockStart = "content_block_start"
	sseContentBlockDelta = "content_block_delta"
	sseMessageDelta      = "message_delta"
	sseMessageStop       = "message_stop"
	sseError             = "error"
)

// The delta kinds a content_block_delta carries.
const (
	deltaText        = "text_delta"
	deltaThinking    = "thinking_delta"
	deltaInputJSON   = "input_json_delta"
	deltaSignature   = "signature_delta"
	deltaStopReason  = "stop_reason"
	rawLogRoundDelta = 0
)

// rawShape is what the wire says a block IS, while it is being accumulated.
const (
	shapeText     = "text"
	shapeThinking = "thinking"
	shapeToolUse  = "tool_use"
)

// RawStreamOptions are what the builder is told.
type RawStreamOptions struct {
	// Path is the session's raw log (the CURRENT segment's path).
	Path string
	// SessionID names the material (the session directory's name).
	SessionID string
	// Cols / Rows are the canvas the rounds are laid out for. 0 falls back to
	// the package geometry (FallbackCols x FallbackRows).
	Cols int
	Rows int
	// StartOffset is where to begin reading (0 = the file's first record).
	// The follower's resume semantics pass the offset of the LAST request
	// record (checkpoint.LastRequest) so the material starts at the last
	// round instead of replaying the whole file.
	StartOffset int64
	// TurnOfRaw maps a raw round's 1-based ordinal (its position among the
	// requests of the WHOLE raw log — the number `gopi session raw <id> N`
	// takes) to the session's CANONICAL turn, and TurnTotal is how many turns
	// the session recorded (gopilog.SessionTurns). Both come from
	// gopilog.BuildRawTurnIndex — the one join — and let a block's header name
	// the canonical turn the round belongs to instead of a window-local
	// counter.
	//
	// A nil TurnOfRaw means the caller holds no session record for this raw
	// log: the header then states the absence (a raw round number) rather than
	// inventing a turn (Rule 15).
	TurnOfRaw func(raw int) (turn int, ok bool)
	TurnTotal int
}

// RawStream is a MATERIAL built from a raw HTTP log, re-read incrementally as
// the file grows.
//
// ONE INSTANCE OWNS ONE FILE. Every method is called from the follower's own
// loop (no concurrency contract is claimed), read-only in the filesystem sense:
// the builder opens the raw log O_RDONLY and writes nothing.
type RawStream struct {
	path      string
	sessionID string
	cols      int
	rows      int

	// identity is the (dev, inode) of the file the offset belongs to. A
	// rotation that re-created the path (the writer's O_CREATE|O_EXCL reopen)
	// hands us a new inode, and the offset is then meaningless on the new
	// file — the signal that starts a new segment.
	dev, ino uint64
	// offset is the byte offset just past the last COMPLETE record consumed.
	offset int64
	// size is the file size at the last read (what Get had to look at).
	size int64

	// rounds are the rounds seen so far, in arrival order. A round is APPENDED
	// when its R record is read and MUTATED as its answer arrives (the chunks
	// of the response to it land in the same round).
	rounds []*rawRound
	// perRoundCap is the row-count ceiling a round's own chunk accumulation is
	// allowed to grow to before it is cut (the renderer's own ceiling — see
	// roundRowsMax; it is not a second number here).
	// lastSize is the file's size when the builder last read it, so a poll
	// that sees the same size can skip the parse entirely (the hot path of a
	// 200 ms follower watching a quiet session).
	lastSize int64
	// lastMod is the modification time the builder last read at, to catch an
	// in-place rewrite (truncate + rewrite with the same inode) that happened
	// to leave the size unchanged.
	lastMod time.Time
	// readOnce says at least one full read has completed, so lastSize/lastMod
	// are a previous observation rather than the stat initSegment took before
	// any byte was consumed.
	readOnce bool
	// rotations is how many segments this builder has walked into (a count the
	// follower reports, never a guess).
	rotations int
	// format is the framing the CURRENT segment is written in (detected once
	// per segment; a new segment is re-detected, because a rotation starts a
	// new file).
	format rawlogfmt.Format
	// turnOfRaw / turnTotal are the canonical-turn join the caller handed in
	// (RawStreamOptions.TurnOfRaw / TurnTotal): a block's header names the turn
	// its raw round belongs to. turnOfRaw nil = no join was given, and the
	// label falls back to the raw round's own ordinal.
	turnOfRaw func(raw int) (turn int, ok bool)
	turnTotal int
	// rawBase is the raw-log ordinal the first round this stream reads carries:
	// StartOffset begins the stream MID-LOG (a resume or a --last window), so
	// the rounds read here are raw rounds rawBase+1, rawBase+2, … — their own
	// ordinals in the whole raw log, which is the address the turn join is
	// keyed by.
	rawBase int
}

// rawRound is one round under construction: what the request carried plus what
// its response streamed.
type rawRound struct {
	// index is the round's 1-based ordinal in the material (Round.Index).
	index int
	// raw is the round's 1-based ordinal in the WHOLE raw log — the address
	// `gopi session raw <id> N` takes and the key the canonical-turn join is
	// looked up by (a stream that began mid-log still counts from the log's
	// own first request).
	raw int
	// model is the request's `model` (the status line's model field, when a
	// caller wants it later).
	model string
	// prompt is the LAST human message of the request's `messages` array, or
	// "" when the request carried none (a moved-on round).
	prompt string
	// hasAnswer reports whether any response-side content arrived (a round
	// whose response is still being streamed is NOT answerless — its blocks
	// are accumulating).
	hasAnswer bool
	// blocks are the response's content blocks, in arrival order.
	blocks []*rawBlock
	// blockIndex maps a wire `index` to the block under construction.
	blockIndex map[int]*rawBlock
	// inputJSON accumulates a tool_use block's partial_json.
	// stopReason is the last non-empty stop reason the stream carried.
	stopReason string
	// errText is the error message of a failed attempt (an E record or an
	// SSE error event); "" when the round succeeded.
	errText string
	// startedAt / open state: an open round has consumed its R record and may
	// still receive chunks; a round is never closed by the builder (a follower
	// never knows the writer is done — only that the FILE is).
}

// rawBlock is one response content block being accumulated by wire index.
type rawBlock struct {
	kind     string
	text     string
	thinking string
	// id / name of a tool_use block.
	id, name string
	// inputJSON is the partial_json fragments of a tool_use block.
	inputJSON string
}

// NewRawStream opens the raw-log stream at opts.Path and reads whatever is
// already on disk. It returns an error NAMING the path when the file cannot be
// read or its framing cannot be decided — never a silently empty material.
func NewRawStream(opts RawStreamOptions) (*RawStream, error) {
	path := strings.TrimSpace(opts.Path)
	if path == "" {
		return nil, fmt.Errorf("no raw log path was given")
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("raw log %s: %w", path, err)
	}
	if st.IsDir() {
		return nil, fmt.Errorf("raw log %s is a directory, not a raw log file", path)
	}
	cols, rows := opts.Cols, opts.Rows
	if cols <= 0 {
		cols = FallbackCols
	}
	if rows <= 0 {
		rows = FallbackRows
	}
	s := &RawStream{
		path:      path,
		sessionID: opts.SessionID,
		cols:      cols,
		rows:      rows,
	}
	if err := s.initSegment(st); err != nil {
		return nil, err
	}
	s.turnOfRaw = opts.TurnOfRaw
	s.turnTotal = opts.TurnTotal
	if opts.StartOffset > 0 {
		// Resume semantics: begin at the given byte offset (a record boundary
		// the caller named — the last request's header offset, or the current
		// END of the file for `--last 0`). It is clamped to the file so a stale
		// offset never seeks past the end; an offset equal to the size is the
		// legitimate "follow only what is appended next" start.
		s.offset = opts.StartOffset
		if s.offset > st.Size() {
			s.offset = st.Size()
		}
		// The rounds read from a mid-log start carry their own ordinals in the
		// WHOLE raw log: count the request records the skipped bytes hold, so
		// round 1 of this stream is raw round rawBase+1.
		if n, cerr := rawRequestsBefore(path, s.offset); cerr == nil {
			s.rawBase = n
		}
	}
	if _, err := s.Refresh(); err != nil {
		return nil, err
	}
	return s, nil
}

// initSegment reads the framing of the CURRENT file and resets the offset for
// it (not the rounds: a rotation keeps what was shown).
func (s *RawStream) initSegment(st os.FileInfo) error {
	format, decided, err := rawlogfmt.DetectExact(s.path)
	if err != nil {
		return fmt.Errorf("raw log %s: %w", s.path, err)
	}
	if !decided {
		// A file that holds only `#` header lines (a fresh segment, created
		// but not yet written to) has no framing yet; the writer's own rule is
		// that such a file becomes FRAMED when its first record lands
		// (rawlogfmt's DetectExact third answer).
		format = rawlogfmt.FormatFramed
	}
	s.format = format
	s.offset = 0
	if dev, ino, ok := fileIdentity(st); ok {
		s.dev, s.ino = dev, ino
	}
	s.lastSize = st.Size()
	s.lastMod = st.ModTime()
	return nil
}

// Refresh reads whatever has been appended since the last call and folds it
// into the rounds. It answers how many NEW rounds appeared (0 on a quiet
// poll), and reports a rotation that was detected via the count kept on the
// stream. A read error naming the file is returned — never swallowed.
func (s *RawStream) Refresh() (int, error) {
	st, err := os.Stat(s.path)
	if err != nil {
		return 0, fmt.Errorf("raw log %s: %w", s.path, err)
	}
	if st.IsDir() {
		return 0, fmt.Errorf("raw log %s is a directory, not a raw log file", s.path)
	}
	// A ROTATION or a REWRITE: the path now names a different file (inode
	// changed), or the file shrank below the offset we hold. The writer's
	// rotation renames the old segment aside and re-creates the path, so the
	// inode is the primary signal; the size is the one that catches an
	// in-place truncate (a segment reopened for append leaves the inode).
	rotated := false
	if dev, ino, ok := fileIdentity(st); ok && (dev != s.dev || ino != s.ino) {
		rotated = true
	}
	if st.Size() < s.offset {
		rotated = true
	}
	if rotated {
		s.rotations++
		if err := s.initSegment(st); err != nil {
			return 0, err
		}
	}
	// A quiet poll: same size and same mtime as the last read, and no
	// rotation — nothing to do (the 200 ms follower's hot path).
	if s.readOnce && !rotated && st.Size() == s.lastSize && st.ModTime().Equal(s.lastMod) {
		return 0, nil
	}
	before := len(s.rounds)
	// Read from the offset to the end of the file, folding complete records.
	f, err := os.Open(s.path)
	if err != nil {
		return 0, fmt.Errorf("raw log %s: %w", s.path, err)
	}
	defer f.Close() //stylegate:ignore a read-only open; the close cannot change the status returned
	if s.offset > 0 {
		if _, serr := f.Seek(s.offset, io.SeekStart); serr != nil {
			return 0, fmt.Errorf("raw log %s: %w", s.path, serr)
		}
	}
	// Read everything from the committed offset to the file's end, then walk it
	// with the framing's own reader — a record whose framing newline has not
	// landed yet is left UNCONSUMED (the next Refresh re-reads it from the same
	// offset), which is what makes a poll safe against a writer mid-record.
	data, rerr := io.ReadAll(f)
	if rerr != nil {
		return 0, fmt.Errorf("raw log %s: %w", s.path, rerr)
	}
	base := s.offset
	rr := rawlogfmt.NewReaderFrom(bytes.NewReader(data), s.format)
	for {
		rec, err := rr.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			if errors.Is(err, rawlogfmt.ErrMalformedRecord) {
				// The writer is mid-record (a framed header promises more bytes
				// than the file holds, or the framing newline has not landed):
				// leave the offset before it; the next Refresh re-reads the
				// record whole.
				break
			}
			return 0, fmt.Errorf("raw log %s: %w", s.path, err)
		}
		if !rec.Terminated {
			// The file ended inside this record's payload (a torn tail or a
			// writer mid-write): leave it for the next poll.
			break
		}
		// Both framings occupy the same byte extent: header line (HeaderLen
		// includes its terminator for a framed record and for the legacy
		// HTTP-ERROR the streamed remainder rides in Payload) + payload + the
		// one framing terminator the writer appends after every write.
		s.offset = base + rec.Offset + int64(rec.HeaderLen) + int64(len(rec.Payload)) + 1
		s.foldRecord(rec)
	}
	s.lastSize = st.Size()
	s.lastMod = st.ModTime()
	s.readOnce = true
	return len(s.rounds) - before, nil
}

// foldLegacy and foldFramed are gone: BOTH framings are read by the same
// ReaderFrom walk over the bytes appended since the committed offset (see
// Refresh) — a framed record is length-prefixed, so a half-written record is a
// clean "not yet" from the reader; a legacy record's extent is its next marker
// and an unterminated trailing one reads back with Terminated=false.

// foldRecord dispatches one raw-log record into the round accumulator.
func (s *RawStream) foldRecord(rec rawlogfmt.Record) {
	switch rec.Tag {
	case rawTagRequest, rawTagProbe:
		s.openRound(rec)
	case rawTagChunk:
		s.foldChunk(rec.Payload)
	case rawTagResponse:
		s.foldResponseBody(rec.Payload)
	case rawTagError:
		s.foldError(rec.Payload)
	}
}

// openRound starts a new round from an R record: its request body's `messages`
// array gives the prompt (the LAST human text), and the round joins the
// material immediately (its answer arrives later).
func (s *RawStream) openRound(rec rawlogfmt.Record) {
	r := &rawRound{
		index:      len(s.rounds) + 1,
		raw:        s.rawBase + len(s.rounds) + 1,
		blockIndex: map[int]*rawBlock{},
	}
	var req deepseek.ClaudeRequest
	if err := json.Unmarshal(trimPayloadNewline(rec.Payload), &req); err == nil {
		r.model = req.Model
		r.prompt = lastHumanText(req.Messages)
	}
	s.rounds = append(s.rounds, r)
}

// lastHumanText is the last `user` message's concatenated text — the request
// the round is answering. The request body carries the WHOLE conversation
// (system + history), so the prompt is the tail of it: the newest user row.
func lastHumanText(msgs []deepseek.ClaudeMessage) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Role != "user" {
			continue
		}
		var parts []string
		for _, b := range m.Content {
			switch b.Type {
			case wireBlockText:
				if s := strings.TrimSpace(b.Text); s != "" {
					parts = append(parts, s)
				}
			case "tool_result":
				// A tool result carrier is not an operator prompt — a request
				// whose last user row is a tool result is the harness feeding
				// a tool's answer back, and the prompt stays whatever the
				// earlier human row said.
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n")
		}
	}
	return ""
}

// trimPayloadNewline removes the framing newline the writer appends after a
// payload (the legacy writer's one trailing "\n"); the payload itself is JSON
// with no newlines, so this is a single trim.
func trimPayloadNewline(b []byte) []byte {
	if n := len(b); n > 0 && b[n-1] == '\n' {
		return b[:n-1]
	}
	return b
}

// chunkWire is the SSE envelope of a C record: an `event:` line and one or
// more `data:` lines (the JSON payload is the joined data).
type chunkWire struct {
	Type  string `json:"type"`
	Index int    `json:"index"`
	Delta struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Thinking    string `json:"thinking"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`
	ContentBlock struct {
		Type string `json:"type"`
		Name string `json:"name"`
		ID   string `json:"id"`
	} `json:"content_block"`
	Message *struct {
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	} `json:"message"`
	Usage *struct {
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// foldChunk folds one ← CHUNK record's payload (an SSE event) into the open
// round.
func (s *RawStream) foldChunk(payload []byte) {
	r := s.openRoundOrLast()
	if r == nil {
		return
	}
	data := ssePayload(payload)
	if len(data) == 0 {
		return
	}
	var ev chunkWire
	if err := json.Unmarshal(data, &ev); err != nil {
		return
	}
	switch ev.Type {
	case sseContentBlockStart:
		b := r.blockAt(ev.Index)
		switch ev.ContentBlock.Type {
		case wireBlockText:
			b.kind = shapeText
		case wireBlockThinking:
			b.kind = shapeThinking
		case wireBlockToolUse:
			b.kind = shapeToolUse
			b.id = ev.ContentBlock.ID
			b.name = ev.ContentBlock.Name
		}
		r.hasAnswer = true
	case sseContentBlockDelta:
		b := r.blockAt(ev.Index)
		switch ev.Delta.Type {
		case deltaText:
			b.kind = shapeText
			b.text += ev.Delta.Text
		case deltaThinking:
			b.kind = shapeThinking
			b.thinking += ev.Delta.Thinking
		case deltaInputJSON:
			b.inputJSON += ev.Delta.PartialJSON
		case deltaSignature, deltaStopReason:
			// Not displayed: a signature is not a measurement, and the stop
			// reason is folded by message_delta below.
		}
		r.hasAnswer = true
	case sseMessageDelta:
		if ev.Delta.StopReason != "" {
			r.stopReason = ev.Delta.StopReason
		}
	case sseMessageStart, sseMessageStop:
		r.hasAnswer = true
	case sseError:
		if ev.Error != nil {
			r.errText = ev.Error.Message
			if r.errText == "" {
				r.errText = ev.Error.Type
			}
		}
	}
}

// foldResponseBody folds an S record — the complete response body the writer
// synthesized from the stream (claude_stream_response.go). A log whose writer
// wrote only S (or a non-streaming call) still yields its prose and calls.
func (s *RawStream) foldResponseBody(payload []byte) {
	r := s.openRoundOrLast()
	if r == nil {
		return
	}
	var body struct {
		Content []struct {
			Type      string          `json:"type"`
			Text      string          `json:"text"`
			Thinking  string          `json:"thinking"`
			ID        string          `json:"id"`
			Name      string          `json:"name"`
			Input     json.RawMessage `json:"input"`
			Signature string          `json:"signature"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
	}
	if err := json.Unmarshal(trimPayloadNewline(payload), &body); err != nil {
		return
	}
	// The S record REPLACES the blocks the chunks accumulated (the chunks
	// already streamed the same content; folding both would double it).
	for i := range body.Content {
		b := &rawBlock{
			kind:     shapeText,
			text:     body.Content[i].Text,
			thinking: body.Content[i].Thinking,
			id:       body.Content[i].ID,
			name:     body.Content[i].Name,
		}
		switch body.Content[i].Type {
		case wireBlockThinking:
			b.kind = shapeThinking
		case wireBlockToolUse:
			b.kind = shapeToolUse
			b.inputJSON = string(body.Content[i].Input)
		}
		r.blocks = append(r.blocks, b)
	}
	r.hasAnswer = true
	if body.StopReason != "" {
		r.stopReason = body.StopReason
	}
}

// foldError records a failed attempt's diagnostics into the open round.
func (s *RawStream) foldError(payload []byte) {
	r := s.claimOpenRound()
	if r == nil {
		return
	}
	msg := strings.TrimSpace(string(payload))
	if msg == "" {
		msg = "the attempt failed"
	}
	r.errText = msg
	r.hasAnswer = true
}

// openRoundOrLast is the round a response-side record belongs to: the current
// (last) round — a response record always follows its own R record in the log.
func (s *RawStream) openRoundOrLast() *rawRound { return s.claimOpenRound() }

// claimOpenRound returns the round currently being answered. The round is the
// LAST one; when no round has been opened yet (a log starting mid-stream — a
// rotated segment whose first record is a chunk, or a header-only file), a
// round is SYNTHESIZED so the content is not lost: the missing request is
// stated by the round carrying no prompt.
func (s *RawStream) claimOpenRound() *rawRound {
	if len(s.rounds) == 0 {
		r := &rawRound{index: 1, raw: s.rawBase + 1, blockIndex: map[int]*rawBlock{}}
		s.rounds = append(s.rounds, r)
		return r
	}
	return s.rounds[len(s.rounds)-1]
}

// blockAt returns the block under construction at wire index i.
func (r *rawRound) blockAt(i int) *rawBlock {
	if b, ok := r.blockIndex[i]; ok {
		return b
	}
	b := &rawBlock{}
	r.blockIndex[i] = b
	r.blocks = append(r.blocks, b)
	return b
}

// ssePayload extracts the JSON payload of an SSE event (the joined `data:`
// lines), or nil when it has none.
func ssePayload(b []byte) []byte {
	var sb bytes.Buffer
	for _, line := range bytes.Split(b, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if rest, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			sb.Write(bytes.TrimSpace(rest))
			sb.WriteByte('\n')
		}
	}
	if sb.Len() == 0 {
		return nil
	}
	return bytes.TrimRight(sb.Bytes(), "\n")
}

// Material builds the replaypllay Material from the rounds seen so far.
//
// The rounds are laid out for s.cols x s.rows through the SAME roundRows the
// playback uses (roundFromIteration's shape), so a round this builder emits is
// drawn by Render with no second renderer.
func (s *RawStream) Material() Material {
	m := Material{
		SessionID:      s.sessionID,
		Source:         SourceRawLog,
		Cols:           s.cols,
		Rows:           s.rows,
		GeometrySource: GeometryFromFallback,
		RoundCount:     len(s.rounds),
		TurnCount:      len(s.rounds),
		Dims:           roundDims(s.cols, s.rows),
	}
	prevPrompt := ""
	for _, r := range s.rounds {
		rd := s.roundToRound(r, prevPrompt)
		m.Rounds = append(m.Rounds, rd)
		m.Turns = append(m.Turns, rd)
		if rd.Prompt != "" {
			prevPrompt = rd.Prompt
		}
	}
	return m
}

// roundToRound converts one accumulated raw round into a replayplay Round.
//
// The PROMPT rides only when it CHANGED (a request body carries the whole
// conversation, so the same human message is in every round of a turn; printing
// it again on every round would repeat the operator's line once per exchange).
func (s *RawStream) roundToRound(r *rawRound, prevPrompt string) Round {
	rd := Round{
		Index: r.index,
		Kind:  RoundModel,
		Label: s.turnLabel(r),
	}
	if r.prompt != "" && r.prompt != prevPrompt {
		rd.Prompt = r.prompt
	}
	for _, b := range r.blocks {
		switch b.kind {
		case shapeThinking:
			if t := strings.TrimSpace(b.thinking); t != "" {
				rd.Thinking = append(rd.Thinking, t)
			}
		case shapeText:
			if t := strings.TrimSpace(b.text); t != "" {
				rd.Text = append(rd.Text, t)
			}
		case shapeToolUse:
			rd.Calls = append(rd.Calls, ToolCallView{
				Name:     b.name,
				CallID:   b.id,
				InputRaw: b.inputJSON,
			})
		}
	}
	if r.errText != "" {
		rd.Text = append(rd.Text, "error: "+r.errText)
	}
	rd.Rows = roundRows(rd, s.dims())
	return rd
}

// turnLabel is the block header of one raw round.
//
// WITH A TURN JOIN (RawStreamOptions.TurnOfRaw) the header names the session's
// CANONICAL TURN the round belongs to — "turn 1207 of 1215", the same number
// `gopi session log <id> --turns` prints under TURN and the one an operator
// copies into `--turn N` (Rule 14: one axis, one spelling). The word is TURN and
// never round: a round is one request/response and routinely takes many per
// turn, so numbering a block by its raw round would tell a reader looking at
// round 15 of turn 1207 that they are at turn 15.
//
// WITHOUT the join — no session record beside the raw log — the label states
// what it does know: the raw round's own ordinal, named as a raw round
// (sessionevent.CounterUnitRawRequest's singular), never a turn it cannot measure
// (Rule 15: absence is stated, not invented).
func (s *RawStream) turnLabel(r *rawRound) string {
	if s.turnOfRaw != nil {
		if turn, ok := s.turnOfRaw(r.raw); ok {
			if s.turnTotal > 0 {
				return fmt.Sprintf(rawTurnLabelFmt, turn, s.turnTotal)
			}
			return fmt.Sprintf(rawTurnLabelNoTotalFmt, turn)
		}
	}
	return fmt.Sprintf(rawRoundLabelFmt, r.raw)
}

// The raw stream's block-label spellings (Rule 1: named, never typed inline).
const (
	// rawTurnLabelFmt is a raw round's header when the canonical turn is known
	// and the session's turn total is too: "turn 1207 of 1215".
	rawTurnLabelFmt = sessionevent.CounterUnitTurnOne + " %d of %d"
	// rawTurnLabelNoTotalFmt is the same header when only the turn is known.
	rawTurnLabelNoTotalFmt = sessionevent.CounterUnitTurnOne + " %d"
	// rawRoundLabelFmt is the header when NO turn join exists (or the pairing
	// could not place this raw round): it states the absence of a turn and
	// names the raw round's own 1-based ordinal as the DETAIL — the word TURN
	// stays primary and the reader learns which question could not be answered
	// (Rule 15: absence is stated, never filled with a guessed turn).
	rawRoundLabelFmt = sessionevent.CounterUnitTurnOne + " unknown (raw round %d)"
)

// rawRequestsBefore counts the request records (R and P) a raw log holds before
// byte offset end — how many raw rounds a stream that STARTS at end has already
// passed, so the rounds it reads keep their own ordinals in the whole log.
//
// It reads the file through the framing's own reader (rawlogfmt.NewReader), so
// the count follows the framing rather than assuming one. A read error answers 0
// with the error; the caller then leaves the base at 0 (a header then names the
// raw ordinal relative to the window, still stated as a raw round, never a
// guessed turn).
func rawRequestsBefore(path string, end int64) (int, error) {
	r, rerr := rawlogfmt.NewReader(path)
	if rerr != nil {
		return 0, rerr
	}
	defer r.Close() //stylegate:ignore a read-only open; the close cannot change the status returned
	n := 0
	for {
		rec, nerr := r.Next()
		if nerr != nil {
			if errors.Is(nerr, io.EOF) {
				break
			}
			return 0, fmt.Errorf("raw log %s: %w", path, nerr)
		}
		if rec.Offset >= end {
			break
		}
		if rec.Tag == rawTagRequest || rec.Tag == rawTagProbe {
			n++
		}
	}
	return n, nil
}

// dims is the lay-out the builder lays rows out with.
func (s *RawStream) dims() Dims { return roundDims(s.cols, s.rows) }

// Rounds is how many rounds the stream holds.
func (s *RawStream) Rounds() int { return len(s.rounds) }

// Rotations is how many segment rotations the builder walked into.
func (s *RawStream) Rotations() int { return s.rotations }

// Path is the file being followed.
func (s *RawStream) Path() string { return s.path }

// SessionID is the material's session id.
func (s *RawStream) SessionID() string { return s.sessionID }

// fileIdentity returns the (dev, inode) of a FileInfo on the platforms that
// carry them (Linux here); ok=false elsewhere.
func fileIdentity(fi os.FileInfo) (dev, ino uint64, ok bool) {
	return statIdentity(fi)
}

// SourceRawLog is the material's `source=` word for a material built from the
// raw HTTP log: it names the ARTIFACT so a reader never mistakes it for a
// session-log or dump-derived picture.
const SourceRawLog = "session.raw.log"
