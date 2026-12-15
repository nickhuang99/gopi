package gopilog

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Library surface for the `gopi session raw` verb: verbatim byte views over a raw
// HTTP log. `raw` prints BYTES — no banners, no decorations — so stdout stays
// pipeable (| jq / > file / | head). The only non-byte output is the --rounds
// index, which is a table by definition.

// RawLogLineSpan returns raw-log lines [first, last] (1-based, inclusive)
// verbatim — markers and payloads exactly as the raw HTTP logger wrote them,
// modulo the per-line newline stripped by the scanner and re-added here
// (Rule 1: one newline byte is a VALUE, so it is the named rawViewNewlineBytes
// everywhere the byte budget is counted).
// total is capped at maxRawViewBytes; the cap is spent INSIDE the scan (see
// readRawLogLineSpan), so a view never materialises more than the cap even when
// the span it names is the whole file. truncated=true says the cap stopped the
// scan (the caller may surface that on stderr, never on stdout — stdout stays
// pure bytes).
func RawLogLineSpan(path string, first, last int) (lines []string, truncated bool, err error) {
	if last < first {
		return nil, false, fmt.Errorf("empty line span %d..%d", first, last)
	}
	lines, truncated, err = readRawLogLineSpan(path, first, last, maxRawViewBytes)
	if err != nil {
		return nil, false, err
	}
	// SECOND NET. The scan above already stops at the budget, so this trim is
	// unreachable for any caller that came through this function — and that is
	// exactly why it stays: the cap is a promise about OUTPUT BYTES, and the
	// promise must not depend on a future edit routing a span through a reader
	// that forgot the budget (the pre-fix shape, where the trim was the ONLY
	// cap and therefore could not keep the promise it measured).
	if net, cut := capRawViewLines(lines, maxRawViewBytes); cut {
		return net, true, nil
	}
	return lines, truncated, nil
}

// capRawViewLines trims lines to at most max bytes of output (each line plus its
// re-added newline), cutting the last line on a rune boundary when part of it
// still fits. It reports whether anything was cut. It is the byte-cap ARITHMETIC
// in one place, and since the scan spends the budget itself it now serves only as
// RawLogLineSpan's second net.
func capRawViewLines(lines []string, max int) (kept []string, cut bool) {
	total := 0
	for i, l := range lines {
		need := len(l) + rawViewNewlineBytes
		if total+need > max {
			// This line does not fit whole. Emit what fits — a rune-safe
			// prefix of the line when part of it still fits, nothing when the
			// cap was reached exactly at its start — and report the cut.
			if budget := max - total; budget > 1 {
				head, _ := capRuneSafe(l, budget-1)
				return append(lines[:i:i], head), true
			}
			return lines[:i:i], true
		}
		total += need
	}
	return lines, false
}

// RawLogLineSpanTo returns raw-log lines [first, EOF] (1-based, inclusive) — the
// `--lines A-` shape, whose end is the file's last line rather than a number the caller
// had to learn first. Asking the line reader for "to the end" is deliberately NOT done
// by first scanning the log for its last round's LineEnd: that would walk a multi-GB
// file once more only to learn a number the reader is already walking to (measured:
// the whole-log scan a `--lines A-` view used to pay was ~1.4 s of pure I/O on the
// 4.78 GB reference log, for a span the reader then read again).
//
// The cap and the truncation report are RawLogLineSpan's own (maxRawViewBytes, rune
// safe), because it is the same view with an open end.
func RawLogLineSpanTo(path string, first int) (lines []string, truncated bool, err error) {
	if first < 1 {
		return nil, false, fmt.Errorf("invalid line span starting at %d", first)
	}
	return RawLogLineSpan(path, first, rawLineSpanOpenEnd)
}

// RawRoundRequest returns one round's request body verbatim (the exact bytes
// logged after the round's → REQUEST marker). ok is false when the round
// logged no request body.
func RawRoundRequest(r *HTTPRound) (body string, ok bool) {
	if len(r.RequestRaw) == 0 {
		return "", false
	}
	return string(r.RequestRaw), true
}

// RawRoundResponseSpan is the line span of one round's response side: the
// first ← CHUNK / ← RESPONSE / HTTP-ERROR through the round's last line. ok is
// false when the round logged no response markers (nothing verbatim to print).
func RawRoundResponseSpan(r *HTTPRound) (first, last int, ok bool) {
	if r.RespLineStart == 0 || r.RespLineStart > r.LineEnd {
		return 0, 0, false
	}
	return r.RespLineStart, r.LineEnd, true
}

// RawViewCapBytes is the exported form of the raw view cap (maxRawViewBytes):
// every verbatim raw view is capped at this many bytes, rune-safe.
const RawViewCapBytes = maxRawViewBytes

// FormatRawRoundIndex renders the --rounds index: each round's ordinal, its
// raw-log line span, its byte size and its kind (the map a user needs to turn
// a round number into file offsets).
func FormatRawRoundIndex(rounds []HTTPRound, rawLogName string) string {
	var sb strings.Builder
	sb.WriteString(headerSep + "\n")
	sb.WriteString("RAW ROUNDS (raw log: " + rawLogName + ")\n")
	sb.WriteString(headerSep + "\n")
	if len(rounds) == 0 {
		sb.WriteString("(no request rounds found in the raw HTTP log)\n")
		return sb.String()
	}
	sb.WriteString(fmt.Sprintf("%6s %10s %10s %10s  %s\n", "RND", "START", "END", "BYTES", "KIND"))
	for i := range rounds {
		r := &rounds[i]
		kind := roundKind(r)
		sb.WriteString(fmt.Sprintf("%6d %10d %10d %10s  %s\n",
			r.Number, r.LineStart, r.LineEnd, humanBytes(roundBytes(r)), kind))
	}
	return sb.String()
}

// roundKind describes what a round recorded: the annotation for a probe
// round, the response kind otherwise (stream / response / http-error / none).
func roundKind(r *HTTPRound) string {
	if r.Annotation != "" {
		return "probe · " + r.Annotation
	}
	switch r.Response.Kind {
	case "", "none":
		return "request, no response"
	case "stream":
		return fmt.Sprintf("request + stream (%d chunks)", r.Response.Chunks)
	case "response":
		return "request + response"
	case "http-error":
		return "request + HTTP-ERROR"
	}
	return r.Response.Kind
}

// roundBytes is a round's total payload size (request body + response side).
func roundBytes(r *HTTPRound) int {
	// RequestBodyBytes, not len(RequestRaw): the index is rendered from DIGEST rounds
	// (the whole point of roundscan.go — a 4.78 GiB log's index must not materialise
	// its bodies), and a digest round carries the SIZE without the bytes.
	n := r.RequestBodyBytes
	n += r.Response.Bytes
	return n
}

// capRuneSafe trims s to at most max bytes without splitting a UTF-8 rune at
// the cut. Returns the (possibly shortened) string and whether it was cut.
func capRuneSafe(s string, max int) (string, bool) {
	if max <= 0 || len(s) <= max {
		return s, false
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}
