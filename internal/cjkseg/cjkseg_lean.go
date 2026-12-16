//go:build lean

// Package cjkseg (LEAN BUILD) is the no-dictionary fallback segmenter: the
// `-tags lean` build does NOT link github.com/go-ego/gse and does NOT embed its
// zh_s dictionary (~160 MB RSS on first call, ~32 MB of binary). Words() splits
// every CJK run into its characters and overlapping 2-char bigrams and every
// non-CJK run on whitespace — deterministic, same contract as the default
// build, identical on the index and query sides.
//
// The degradation is EXPLICIT (PROJECT.md Rule 15): Degraded() is always true,
// DictName() names the fallback, and the first Words() call announces it once
// on stderr. The default build (no tag) does not include this file.
package cjkseg

// leanDictName names what produced a token list in a lean build: there is no
// embedded dictionary at all.
const leanDictName = "lean-char-bigram"

// leanNotice says what is different about this build, once per process.
const leanNotice = "cjkseg: LEAN BUILD (-tags lean) — no embedded gse dictionary; segmenting by character/2-char bigram fallback instead"

// Words segments s with the dictionary-free fallback (see fallbackWords). The
// first call announces the lean degradation once on stderr (never silent).
func Words(s string) ([]string, error) {
	reportDegradedOnce.Do(func() { degradedNoticeOut(leanNotice) })
	return fallbackWords(s), nil
}

// DictName reports the embedded dictionary this binary was built with; a lean
// build has none, so it names the fallback explicitly.
func DictName() string { return leanDictName }

// Degraded reports whether Words runs in the deterministic fallback: always
// true in a lean build (there is no gse segmenter in the binary at all).
func Degraded() bool { return true }
