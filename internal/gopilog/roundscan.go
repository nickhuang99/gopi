package gopilog

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/nickhuang99/gopi/internal/rawlogfmt"
)

// roundScan.go — the ONE sequential scan over a raw HTTP log, and the three
// questions a caller may ask it.
//
// WHY THIS FILE EXISTS (measured, 2026-11-21). The round parser used to keep every
// round's request body, parsed payload and reassembled stream in the slice it
// returned, so a session surface's peak memory was a multiple of the FILE, not of
// the round it was asked about: on a real 4.78 GiB raw log round 8565 — one round,
// one body — died with `runtime: out of memory` at ~11.47 GB RSS. Every caller of
// `gopi session log/raw/stats` pays that, and none of them needs more than one
// round's bytes at a time:
//
//	                         what a round's DIGEST must carry      what only the
//	                         so the round table / pairing / stats  PAYLOAD can answer
//	                         / stats agree on a round's identity
//	LineStart/LineEnd        yes (span column)                     –
//	RespLineStart            yes (response re-read needs it)       –
//	Response.Bytes/Chunks    yes (bytes column)                    –
//	Response.Kind            yes (kind column)                     –
//	Response.OutputTokens    yes (the session↔raw pairing!)        –
//	Marker/Annotation/Stream yes (probe rows, tool list)           –
//	RequestRaw/Request       –                                      yes
//	Response.{TextChars, ThinkingChars, StopReason, InputTokens,
//	          CacheRead, CacheWrite, ToolUses}                     yes
//	Response.ErrorBody       –                                      yes
//
// So the scan keeps the LEFT column for every round and materialises the RIGHT
// column only for the round(s) the caller named. The bound is then the round, not
// the file (Rule 15: a bounded path states its own bound — see the memory-limit
// comment on scanRawRounds).
//
// TWO DETAIL LEVELS, ONE PARSE. A digest round and a full round come out of the SAME
// switch over the SAME lines; the only difference is which arms write the fields the
// digest does not carry. That is deliberate: a second parser would drift, and the
// drift would show up as a stats number nobody can reproduce.

// RoundDetail is how much of a round a scan materialises.
//
// The levels are CUMULATIVE and named for what the caller will DO with the result, so
// a caller states its need instead of guessing at a flag: a round-table caller needs
// the SHAPE, a verbatim-bytes caller needs the PAYLOAD.
type RoundDetail int

const (
	// RoundDetailDigest keeps everything a round's identity needs (span, response
	// kind, chunk count, payload byte count, usage tokens, marker, annotation) and
	// DROPS the payloads: no request bytes, no parsed request, no reassembled stream,
	// no parsed SSE events. Its per-round memory is a few hundred bytes plus the
	// tool-name list, whatever the round's body size.
	RoundDetailDigest RoundDetail = iota
	// RoundDetailShape additionally parses the stream, so the response side's
	// characters / stop reason / cache numbers / tool names are exact. It is what a
	// `--bytes` / `--tools` table needs, and it keeps no request body.
	RoundDetailShape
	// RoundDetailPayload additionally keeps the request body verbatim (RequestRaw and
	// the parsed Request), which is what a verbatim or `--request --json` view prints.
	//
	// The HTTP-ERROR body (Response.ErrorBody) is materialised at EVERY level: it is
	// the diagnostics of a failed round, the round is an error rather than a payload,
	// and the size that motivated this file is the request side. A caller that needs
	// it gone must not read a raw log at all.
	RoundDetailPayload
)

// String names a level for a message (a level a user reads must never print as a
// bare integer).
func (d RoundDetail) String() string {
	switch d {
	case RoundDetailDigest:
		return "digest"
	case RoundDetailShape:
		return "shape"
	case RoundDetailPayload:
		return "payload"
	}
	return "unknown(" + fmt.Sprint(int(d)) + ")"
}

// parseHTTPRounds scans rawLog and returns the rounds at the given detail level.
// A NEGATIVE want means every round; otherwise only the rounds whose 1-based ordinal
// satisfies want are materialised at `detail`, and every other round is materialised
// at RoundDetailDigest.
//
// The returned slice ALWAYS has one entry per round, in file order, with Number and
// the span filled in: a caller may index it by round number, and only the named
// rounds carry what `detail` promises. A round that was NOT named carries a digest —
// reading its RequestRaw is not "missing data", it is the documented contract of the
// level chosen for it.
func parseHTTPRounds(path string, want func(round int) bool, detail RoundDetail) ([]HTTPRound, error) {
	f, format, err := openRawLogForParse(path)
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck // a read-only Close on a fully consumed file; the scan's own error is the one that matters
	return scanRawRounds(path, f, format, want, detail)
}

// scanRawRounds is the walk itself, over an already-open log. `path` names the file
// in diagnostics only.
//
// MEMORY LIMIT, STATED SO IT CAN BE CHECKED (Rule 15): the only per-round state kept
// across the whole file is the HTTPRound value itself plus its tool-name list and its
// HTTP-ERROR body. A streamed round drains its chunk accumulator at every blank
// separator, so the transient buffer is ONE chunk record (the largest seen in the real
// corpus is a few KiB; the reader's own ceiling is rawScannerMaxBufSize). Peak memory
// is therefore O(rounds + largest record + the detail of the round(s) the caller
// named) — it grows with the number of REQUEST records, never with the file's bytes,
// and never with the size of a body the caller did not ask for.
func scanRawRounds(path string, f interface{ Read([]byte) (int, error) }, format rawlogfmt.Format, want func(round int) bool, detail RoundDetail) ([]HTTPRound, error) {
	sc := rawlogfmt.NewLineScannerFrom(f, format)
	var (
		rounds   []HTTPRound
		cur      *HTTPRound
		lineNo   int
		scErr    error
		pending  string // marker seen; payload accumulation state
		chunkBuf strings.Builder
		errBuf   []string
		// curDetail is how much of the round being read is materialised. It is
		// decided ONCE, when the request marker opens the round, from the SAME
		// predicate the caller will later use to find that round — so "which round
		// is the one I asked for" has one answer, and a caller cannot resolve a round
		// to an index while the scan materialised a different one.
		curDetail RoundDetail
	)
	// wantedRound is the shared predicate: nil want means "every round".
	wantedRound := func(n int) bool { return want == nil || want(n) }

	// flushHTTPError writes an accumulated HTTP-ERROR body into the current round. The
	// error body ends at the next marker line, so every marker dispatch flushes before
	// acting. It is kept at EVERY detail level (see RoundDetailPayload's comment).
	flushHTTPError := func() {
		if cur == nil || len(errBuf) == 0 {
			return
		}
		cur.Response.Kind = "http-error"
		cur.Response.ErrorBody = []byte(strings.Join(errBuf, "\n"))
		cur.Response.Bytes += len(cur.Response.ErrorBody)
		errBuf = nil
	}
	// flushChunk digests an accumulated chunk buffer. Two wire shapes exist:
	// Anthropic-style multi-line SSE events (event:/data: lines terminated by a blank
	// line) and older single-line JSON chunks with NO blank separator (the next
	// raw-log line is the next marker). digestChunk is invoked on the blank separator
	// AND when a marker line arrives mid-chunk, so both shapes are handled.
	//
	// The digest has TWO halves and this is where the level decides: the BYTES are
	// counted at every level (a digest round must still report the response size), the
	// SSE EVENTS are only decoded when the caller asked for the response's content.
	flushChunk := func() {
		if chunkBuf.Len() > 0 {
			digestChunkAt(&cur.Response, chunkBuf.String(), curDetail)
			chunkBuf.Reset()
		}
	}
	// recordRespStart stamps the first response-side marker line of the open round.
	// It fires once per round at the first response marker, pinning where the response
	// verbatim begins so a later view can re-read lines RespLineStart..LineEnd from the
	// raw file. A round with no response marker keeps RespLineStart=0.
	recordRespStart := func() {
		if cur != nil && cur.RespLineStart == 0 {
			cur.RespLineStart = lineNo
		}
	}
	// flushRound closes the round being read. Its ordinal was already assigned when
	// it opened (Number), so the slice and the predicate agree about which round is
	// which even when a later marker is what closes it.
	flushRound := func(lastLine int) {
		if cur == nil {
			return
		}
		flushHTTPError()
		flushChunk()
		cur.LineEnd = lastLine
		rounds = append(rounds, *cur)
		cur = nil
	}

	for sc.Scan() {
		lineNo++
		line := strings.TrimRight(sc.Text(), "\r")
		trimmed := strings.TrimSpace(line)
		// A record's OWN header — the length-prefixed one in a framed log, the
		// direction marker in a legacy one. The direction comes from the record's TAG,
		// so the same switch below serves both framings without asking which one it is
		// reading.
		headerTag := ""
		if sc.IsRecordHeader() {
			headerTag = sc.Record().Tag
		}

		switch {
		case isRequestTag(headerTag):
			// A new round begins. Finalise the previous one (its last line is the line
			// before this marker), then open the new.
			flushRound(lineNo - 1)
			number := len(rounds) + 1
			curDetail = RoundDetailDigest
			if wantedRound(number) {
				curDetail = detail
			}
			cur = &HTTPRound{
				Number:     number,
				Marker:     roundMarkerText(line),
				Annotation: roundAnnotation(sc.Record(), format, line),
				LineStart:  lineNo,
				Response:   RoundResponse{},
			}
			// THE REQUEST BODY IS THE RECORD'S PAYLOAD, not the next line.
			//
			// The legacy logger wrote a request body as one line, so a LINE-oriented
			// reader got away with "the body is the following line". The framed framing
			// makes that assumption false in general: a payload is a BYTE SPAN and may
			// carry newlines (MEASURED: a 146-byte request payload whose own bytes quote
			// the marker vocabulary was cut down to its first 7 bytes — `prefix` — so
			// `session raw 1 request` returned a truncated body while the record
			// announced 146). The record's own payload is what the writer logged, in
			// either framing, so reading it here is both correct and
			// format-independent (Rules 13/14).
			//
			// A round the caller did NOT name keeps no bytes: this is the whole point
			// of the file. Its body size is still summed into RequestBodyBytes, which is
			// all a digest round has ever needed from it.
			pending = ""
			chunkBuf.Reset()
			payload := sc.Record().Payload
			cur.RequestBodyBytes = len(payload)
			// The message COUNT is the one thing a body is opened for at every level:
			// it is a number, not a copy of the bytes, and the `stats --bytes` table
			// prints it per round. Its decode result is dead the moment the count is
			// taken, so the parse is dropped here rather than kept on the round.
			if len(payload) > 0 {
				var probe struct {
					Model    string            `json:"model"`
					Messages []json.RawMessage `json:"messages"`
				}
				if err := json.Unmarshal(payload, &probe); err == nil {
					cur.MessageCount = len(probe.Messages)
					cur.RequestModel = probe.Model
				}
			}
			if curDetail >= RoundDetailPayload && len(payload) > 0 {
				cur.RequestRaw = append([]byte(nil), payload...)
				cur.Request = &RequestPayload{}
				// The body's JSON is validated at the level that materialises it: a
				// digest round keeps no body and has nothing to decode, and inventing
				// an error for it would report a defect of the file the caller never
				// asked about. The failure text is this package's own — a caller that
				// sees it must be able to grep the code that produced it.
				if err := json.Unmarshal(cur.RequestRaw, cur.Request); err != nil {
					cur.Err = fmt.Errorf("round %d: unparseable request body: %w", cur.Number, err)
				} else {
					cur.Stream = detectStream(cur.RequestRaw, cur.Annotation)
				}
			}

		case headerTag == rawlogfmt.TagChunk:
			flushHTTPError()
			flushChunk()
			recordRespStart()
			pending = "chunk"
			chunkBuf.Reset()

		case headerTag == rawlogfmt.TagResponse && isDerivedStreamResponse(sc.Record().Annotation):
			// A SYNTHESIZED complete-response record (rawlogfmt.StreamResponseAnnotation)
			// closes a STREAMED round. It is derived from the chunks that precede it, so
			// it must not become the round's response: doing that would overwrite Kind
			// "stream" with "response" (losing the chunk count a reader uses to see the
			// round was streamed) and charge its bytes a SECOND time on top of the
			// chunks that already carried them. The round's response side stays exactly
			// what the wire produced; this record is a convenience for the
			// pairing/usage reader, and the round model's job is the wire.
			//
			// MEASURED: without this arm a one-request streamed round reported
			// kind="response" chunks=1 bytes=195 where the streamed log alone reports
			// kind="stream" chunks=1.
			flushHTTPError()
			flushChunk()
			recordRespStart()
			pending = "response"
			chunkBuf.Reset()

		case headerTag == rawlogfmt.TagResponse:
			flushHTTPError()
			flushChunk()
			recordRespStart()
			// THE RESPONSE BODY IS THE RECORD'S PAYLOAD, and it is counted HERE, ONCE.
			//
			// A payload is a BYTE SPAN: in a framed record it may carry several lines,
			// and in a legacy one it is the single body line with the framing's own
			// terminator trimmed off. `len(payload)+1` therefore states the same thing
			// for both — the body's bytes plus the one line terminator this counter has
			// always charged — and it is the ONLY arm allowed to charge them.
			//
			// The line accumulator below must not charge them a second time. MEASURED
			// (real 1.79 GB legacy session log, 2026-11-02): charging both made round
			// 102 report 9.7 KB where the baseline binary reports 6.4 KB, the excess
			// being exactly (len(payload)+1). And charging ONLY the line arm is wrong
			// the other way — it stops at the first line, so a three-line body reported
			// 9 bytes of its 29 (TestResponseBytesCountAMultiLineBodyOnce).
			if payload := sc.Record().Payload; len(payload) > 0 {
				cur.Response.Kind = "response"
				cur.Response.Bytes += len(payload) + 1
			}
			// The body's lines still arrive below; they are IGNORED there by design —
			// their bytes are already counted, and a blank line inside the body must not
			// end the record.
			pending = "response"
			chunkBuf.Reset()

		case headerTag == rawlogfmt.TagError:
			// The diagnostics record, in EITHER framing. The record's tag says so, so no
			// marker text is compared; the only format difference is where the
			// diagnostics' first bytes sit. In the LEGACY file the writer glued them onto
			// the marker line itself (internal/deepseek/minimal_core.go non200RawLog
			// passes TagError with a payload whose own first bytes follow the marker word
			// on the same line), so that remainder is recovered here; in the FRAMED file
			// those bytes are simply the payload's first line and arrive through the
			// accumulation arm below.
			flushHTTPError()
			flushChunk()
			recordRespStart()
			pending = "http-error"
			if format == rawlogfmt.FormatLegacy {
				if rest := rawlogfmt.HTTPErrorRemainder(line); rest != "" {
					errBuf = append(errBuf, rest)
				}
			}

		case pending == "chunk" && cur != nil:
			// Accumulate the SSE event lines until the blank separator (or the next
			// marker, dispatched above).
			if trimmed == "" {
				flushChunk()
				pending = ""
			} else {
				chunkBuf.WriteString(line)
				chunkBuf.WriteByte('\n')
			}

		case pending == "response" && cur != nil:
			// The body's bytes were counted ONCE by the record arm above (the payload IS
			// the body); this arm exists only to consume the lines it rendered as, so a
			// blank line inside a multi-line body is data rather than an end-of-record.
			// Charging len(line)+1 here as well reported every response body at about
			// double its size — see the record arm's measurement.
			if trimmed == "" {
				continue
			}
			pending = ""

		case pending == "http-error" && cur != nil:
			// Accumulate body lines until the next marker line. Blank lines inside an
			// error body are data, not terminators.
			errBuf = append(errBuf, line)
		}
	}
	if err := sc.Err(); err != nil {
		// A raw log is a different file format from a session JSONL, but the same rule
		// applies: never surface the reader's anonymous reason. The shared JSONL
		// reader's over-ceiling error already names the file, the line, its byte offset
		// and the ceiling (jsonlline.go).
		scErr = fmt.Errorf("raw log %s: %w", path, err)
	}
	// EOF closes the open round at the file's last line. This arm is NOT flushRound,
	// and the difference is deliberate: at a MARKER boundary an HTTP-ERROR body's bytes
	// have always been charged into Response.Bytes (flushHTTPError), while the body that
	// ends the FILE was never charged — a long-standing asymmetry this scan reproduces
	// byte for byte rather than "fixing", because every `stats`/`--rounds` number a user
	// has recorded came out of it (a silent change here is the shape Rule 15 forbids:
	// the numbers would move with no message saying why).
	if pending == "chunk" && cur != nil && chunkBuf.Len() > 0 {
		// Chunks that ran to EOF with no blank separator: digest the trailing partial
		// event best-effort (same policy as the SSE reader itself).
		flushChunk()
	}
	if pending == "http-error" && cur != nil && len(errBuf) > 0 {
		cur.Response.Kind = "http-error"
		cur.Response.ErrorBody = []byte(strings.Join(errBuf, "\n"))
		errBuf = nil
	}
	if cur != nil {
		cur.LineEnd = lineNo
		rounds = append(rounds, *cur)
		cur = nil
	}
	if scErr != nil {
		return rounds, scErr
	}
	return rounds, nil
}

// digestChunkAt folds one SSE event into the round's response digest.
//
// The BYTE accounting is unconditional (every level can report the response's size);
// the EVENT decoding — which is what produces the characters, stop reason, cache
// numbers and tool names — happens only at RoundDetailShape and above. That split is
// the reason a digest scan of a streaming session costs memory proportional to the
// number of rounds rather than to the size of the stream it read: the 6.1M chunk
// records of the reference log are counted and dropped, never decoded.
func digestChunkAt(r *RoundResponse, line string, detail RoundDetail) {
	r.Chunks++
	r.Bytes += len(line) + 1
	// The KIND is a fact about the round's SHAPE (chunks arrived), not about their
	// content, so it is recorded at every level — a digest round that reported kind "" on
	// a streamed exchange would print "request, no response" in the `--rounds` index,
	// which is a wrong answer, not a cheaper one.
	if r.Kind == "" || r.Kind == "none" {
		r.Kind = "stream"
	}
	if detail >= RoundDetailShape {
		// The full decode REPLACES the minimal one below, so the two never disagree and
		// the cheap path is not run at all when the expensive one will be.
		digestChunkBody(r, line)
		return
	}
	r.OutputTokens = maxInt(r.OutputTokens, usageOutputTokens(line))
}

// usageOutputTokens reads ONE event's `usage.output_tokens`, which both wire shapes
// spell the same way (Anthropic's message_delta carries it top-level; Deepseek's final
// chunk carries it top-level too), and 0 when the event has none.
//
// It exists so the round's OUTPUT TOKEN COUNT — the number the session↔raw round
// pairing is built on (sessionround.go pairRawRounds) — survives a DIGEST scan, which
// is the whole reason `gopi session stats` can pair a multi-GB log at all. Everything
// else the events say stays undecoded at that level.
func usageOutputTokens(line string) int {
	payload := sseDataPayload(line)
	if len(payload) == 0 {
		payload = []byte(line)
	}
	var probe struct {
		Usage struct {
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(payload, &probe) != nil {
		return 0
	}
	return probe.Usage.OutputTokens
}

// CountHTTPRounds reports how many request rounds a raw HTTP log holds, at digest
// detail: the whole file is walked once and no body is kept, so the cost is the scan
// and the per-round summary, never the file's bytes.
func CountHTTPRounds(path string) (int, error) {
	rounds, err := parseHTTPRounds(path, nil, RoundDetailDigest)
	if err != nil {
		return 0, err
	}
	return len(rounds), nil
}

// ParseHTTPRounds scans a raw HTTP log and returns every round (request marker →
// next request marker), at FULL detail: every round's request body is kept raw and
// parsed, exactly as this function has always promised.
//
// It is the all-rounds wrapper over the one scan (RoundDetailPayload + no filter), so
// a caller that really does need every body keeps working — and a caller that needs
// ONE round must not use it: at payload detail the peak memory is a multiple of the
// FILE (measured: 11.47 GB RSS on a 4.78 GiB log, killed). Use ParseHTTPRoundAt /
// ParseFirstHTTPRound, or the digest/summary doors below.
//
// Round numbering counts ALL request markers in file order, so guard/fail-fast ladder
// probes (annotated markers) are visible as their own rounds — exactly the extra sends
// the JSONL hides.
//
// Payload framing per marker:
//   - → REQUEST / ← RESPONSE: the JSON body is the single following non-blank line
//     (json.Marshal output — never pretty-printed). A trailing blank line (LogFunc
//     appends "\n" after data) is tolerated.
//   - ← CHUNK: the SSE event is MULTI-LINE — "event: …" / "data: …" lines terminated
//     by a blank line (the raw logger preserves the SSE framing, so data: payloads may
//     themselves span several lines). Lines accumulate until the blank separator, then
//     the whole event is digested.
//   - HTTP-ERROR: diagnostic header + body lines until the next marker.
func ParseHTTPRounds(path string) ([]HTTPRound, error) {
	return parseHTTPRounds(path, nil, RoundDetailPayload)
}

// RoundSummaries scans a raw HTTP log and returns ONE DIGEST per round (every round,
// in file order, with its span, response kind/count and usage tokens) while keeping no
// payload. It is the door for surfaces that render a round's identity — the `--rounds`
// tables, the session↔raw pairing, `stats` — and it is what makes their peak memory
// depend on the number of rounds, not on the file.
//
// A caller that pairs digests with a session should read the pair-time fields
// (Response.OutputTokens, Response.Bytes, Response.Chunks) from the digest itself, not
// from a payload they do not have.
func RoundSummaries(path string) ([]HTTPRound, error) {
	return parseHTTPRounds(path, nil, RoundDetailDigest)
}

// ShapedRoundSummaries is RoundSummaries at RoundDetailShape: still no request
// body, but the response side's decoded content (characters, stop reason, cache
// numbers, tool names) is exact. It is the door for a table that prints RESPONSE
// content — `gopi session stats --bytes/--tools` — whose numbers a digest scan can
// only partially fill.
//
// PEAK MEMORY is still the round count, not the file: each chunk is decoded and
// dropped, and only the round's accumulated totals survive.
func ShapedRoundSummaries(path string) ([]HTTPRound, error) {
	return parseHTTPRounds(path, nil, RoundDetailShape)
}

// ParseHTTPRoundAt reads ONE round at FULL payload detail and returns it with the
// total number of rounds in the log. ok is false when `round` names no round — the
// selector semantics are HTTPRoundSelector's own (`all|last|N`, negative counting from
// the end), resolved by HTTPDetailIndex, so this door and every round-naming surface
// agree about what "round 3" means.
//
// PEAK MEMORY: the scan keeps a digest per round plus the payload of the ONE named
// round, so the reading is O(rounds + that round's body) — the reason this door exists.
func ParseHTTPRoundAt(path string, sel HTTPRoundSelector) (HTTPRound, int, bool, error) {
	if sel.Round > 0 {
		// ONE pass. A positive ordinal needs no total to be RESOLVED — "round 8565" is
		// round 8565 whether the file holds 9000 rounds or 90 — so the scan materialises
		// that round as it goes and the count falls out of the same walk. This is the
		// measured common case (`session raw <id> <n>`, the acceptance path) and it is
		// the difference between one 1.4 s walk of the reference log and two.
		wanted := sel.Round
		rounds, err := parseHTTPRounds(path, func(n int) bool { return n == wanted }, RoundDetailPayload)
		if err != nil {
			return HTTPRound{}, 0, false, err
		}
		if wanted > len(rounds) {
			return HTTPRound{}, len(rounds), false, nil
		}
		return rounds[wanted-1], len(rounds), true, nil
	}
	// A selector that counts from the END ("last", -2) cannot be resolved without the
	// total, so this shape pays the count pass. It is stated rather than hidden: the
	// cost is one extra walk, never the file's bodies.
	total, err := CountHTTPRounds(path)
	if err != nil {
		return HTTPRound{}, 0, false, err
	}
	idx, ok := HTTPRoundIndexResolved(total, sel.Round)
	if !ok {
		return HTTPRound{}, total, false, nil
	}
	round, found, err := ParseHTTPRoundOrdinal(path, idx+1)
	if err != nil || !found {
		return HTTPRound{}, total, false, err
	}
	return round, total, true, nil
}

// ParseHTTPRoundOrdinal reads ONE round at FULL payload detail, addressed by its
// 1-based ordinal (the order the request markers appear in the file). ok is false when
// the log holds no such round.
//
// It exists beside ParseHTTPRoundAt because the two answer different questions: a
// SELECTOR (`last`, -2) cannot be resolved without the total, while an ordinal is
// already known — so a caller that has one (the session↔raw pairing produces ordinals)
// pays a single payload pass and no separate count.
func ParseHTTPRoundOrdinal(path string, ordinal int) (round HTTPRound, ok bool, err error) {
	if ordinal < 1 {
		return HTTPRound{}, false, nil
	}
	rounds, err := parseHTTPRounds(path, func(n int) bool { return n == ordinal }, RoundDetailPayload)
	if err != nil {
		return HTTPRound{}, false, err
	}
	if ordinal > len(rounds) {
		return HTTPRound{}, false, nil
	}
	return rounds[ordinal-1], true, nil
}

// ParseFirstHTTPRound reads the log's FIRST round at full payload detail. It is the
// door for "the request this session opened with" (the system prompt / user prompt
// views): those views read round 1 and nothing else, so they must not pay for the rest
// of the file.
func ParseFirstHTTPRound(path string) (HTTPRound, error) {
	rounds, err := parseHTTPRounds(path, func(n int) bool { return n == 1 }, RoundDetailPayload)
	if err != nil {
		return HTTPRound{}, err
	}
	if len(rounds) == 0 {
		return HTTPRound{}, errors.New("no request rounds found in raw log " + path)
	}
	return rounds[0], nil
}
