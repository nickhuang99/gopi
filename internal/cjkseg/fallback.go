package cjkseg

// fallback.go holds the dictionary-free fallback segmenter and the pieces the
// default (gse) file and the lean (build-tag) file SHARE: the token cap, the
// once-per-process degradation notice, and fallbackWords itself (Rule 14: one
// definition for every consumer, whichever build carries it).

import (
	"fmt"
	"os"
	"sync"
	"unicode"
)

const (
	// maxWords caps the token list one call may return. gse's DAG path is
	// linear in input length, but the token list is written into a single
	// SQLite column whose FTS5 index is rebuilt on every write: an
	// unbounded token list is an unbounded index write. The cap is the
	// declared-safe degradation (the input's head wins) — a text long
	// enough to reach it is a document, not a memory row (Rule 1a).
	maxWords = 4096
)

// reportDegradedOnce makes the degradation notice ONE line per process.
var reportDegradedOnce sync.Once

// degradedNoticeOut is the notice's sink (a variable so a test can observe it).
var degradedNoticeOut = func(msg string) { fmt.Fprintln(os.Stderr, msg) }

// fallbackWords is the LOW-MEMORY segmenter: no dictionary, no gse. Every CJK
// run contributes its individual characters AND its overlapping 2-char bigrams;
// every non-CJK run is split on whitespace. Deterministic, no tokens with
// whitespace, no empty token — the same contract as Words. It is the explicit
// degradation (never silent: Words announces it once, Degraded() reports it),
// and it is the SAME call on the index and the query side, so the two keep one
// granularity.
func fallbackWords(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(w string) {
		if w == "" || seen[w] {
			return
		}
		seen[w] = true
		out = append(out, w)
		if len(out) >= maxWords {
			return
		}
	}
	var cjkRun []rune
	var other []rune
	flushCJK := func() {
		for i := 0; i < len(cjkRun) && len(out) < maxWords; i++ {
			add(string(cjkRun[i]))
			if i+1 < len(cjkRun) {
				add(string(cjkRun[i : i+2]))
			}
		}
		cjkRun = cjkRun[:0]
	}
	flushOther := func() {
		if len(other) > 0 {
			add(string(other))
			other = other[:0]
		}
	}
	for _, r := range s {
		switch {
		case r >= 0x4E00 && r <= 0x9FFF:
			flushOther()
			cjkRun = append(cjkRun, r)
		case unicode.IsSpace(r) || unicode.IsPunct(r):
			flushCJK()
			flushOther()
		default:
			flushCJK()
			other = append(other, r)
		}
	}
	flushCJK()
	flushOther()
	return out
}
