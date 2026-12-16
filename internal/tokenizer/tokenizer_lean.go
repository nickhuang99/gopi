//go:build lean

// Package tokenizer (LEAN BUILD, -tags lean) carries NO embedded tokenizer.json
// and no BPE vocabulary: every count is the chars/4 heuristic
// (runes/4 + 1 — the same rule internal/agent's own fallback uses), and the
// degradation is stated once per process on stderr (PROJECT.md Rule 15).
//
// What is gone: tokenizer.json (6,367,257 B) is NOT embedded, so the binary is
// ~6.4 MB smaller and the first Count costs no 35 MB parse. What is kept: the
// chat-template renderer (prompt.go is shared by both builds), the exported
// shape every caller compiles against, and the refusal contract of EncodeMasked.
//
// The default build (no tag) does not include this file.
package tokenizer

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"unicode/utf8"
)

// LeanBuild is true in this build; the default build's tokenizer.go declares it
// false. Surfaces that print which encoder answered (`gopi tool tokens`) read
// this instead of guessing from a string (Rule 13/14).
const LeanBuild = true

// ErrMaskLengthMismatch is EncodeMasked's named refusal, identical to the
// default build's sentinel so callers' errors.Is checks do not change.
var ErrMaskLengthMismatch = errors.New("tokenizer: EncodeMasked mask length does not match text")

// DataBytes is the embedded tokenizer.json's size: a lean build embeds none,
// so it is 0 (the default build pins the real 6,367,257 B).
const DataBytes = 0

// The chars/4 heuristic's two constants (Rule 1): the rule
// internal/agent.heuristicTextTokens uses — runes/charsPerToken + 1 for any
// non-empty text, 0 for empty.
const (
	leanCharsPerToken = 4
	leanOverhead      = 1
)

const (
	leanNotice    = "⚠️ tokenizer: LEAN BUILD (-tags lean) — no embedded tokenizer.json; token counts are chars/4 estimates (Chinese reads ~2.2x LOW, English ~1.4x HIGH)"
	leanVocabName = "lean-chars4-estimate"
)

var (
	leanNoticeOnce sync.Once
	// leanNoticeOut is the notice sink (a variable so a gated test observes it).
	leanNoticeOut = func(msg string) { fmt.Fprint(os.Stderr, msg, "\n") }
)

// announceLean prints the degradation notice once per process.
func announceLean() {
	leanNoticeOnce.Do(func() { leanNoticeOut(leanNotice) })
}

// estimateText is the lean count: runes/4 + 1, 0 for empty text.
func estimateText(text string) int {
	if text == "" {
		return 0
	}
	return utf8.RuneCountInString(text)/leanCharsPerToken + leanOverhead
}

// Tokenizer is the lean stand-in: it holds no vocabulary. The zero value is
// usable (all methods are value-independent), so Default returned it safely.
type Tokenizer struct{}

var defaultT = &Tokenizer{}

// Default returns the lean Tokenizer (there is no embedded data to parse) and
// announces the degradation once.
func Default() (*Tokenizer, error) {
	announceLean()
	return defaultT, nil
}

// Ready reports whether an embedded tokenizer has been parsed: a lean build has
// none, so it is always false.
func Ready() bool { return false }

// Count is the chars/4 estimate for text.
func (t *Tokenizer) Count(text string) int {
	announceLean()
	return estimateText(text)
}

// CountDefault is Count on the lean Tokenizer, with no parse error to surface.
func CountDefault(text string) (int, error) {
	announceLean()
	return estimateText(text), nil
}

// Encode returns synthetic ids whose LENGTH equals the estimate, so
// len(Encode(text)) == Count(text) as in the default build. The ids carry no
// vocabulary meaning (there is no vocabulary in a lean build).
func (t *Tokenizer) Encode(text string) []uint32 {
	n := estimateText(text)
	if n == 0 {
		return nil
	}
	return make([]uint32, n)
}

// EncodeMasked keeps the default build's refusal contract: a mask whose length
// is not len(text) is ErrMaskLengthMismatch, never a panic and never a count.
func (t *Tokenizer) EncodeMasked(text string, mask []bool) ([]uint32, error) {
	if text == "" {
		return nil, nil
	}
	if mask != nil && len(mask) != len(text) {
		return nil, fmt.Errorf("%w: text %d bytes, mask %d entries", ErrMaskLengthMismatch, len(text), len(mask))
	}
	return t.Encode(text), nil
}

// CountTemplate keeps the API: in a lean build both sides of the
// template/content distinction are the same chars/4 estimate.
func (t *Tokenizer) CountTemplate(text string) int { return t.Count(text) }

// CountText keeps the API: chars/4 estimate.
func (t *Tokenizer) CountText(text string) int { return t.Count(text) }

// PromptTokens counts a rendered chat request with the chars/4 estimate.
func (t *Tokenizer) PromptTokens(system string, messages []Message, toolSchemas []json.RawMessage) (int, error) {
	return t.PromptTokensWith(system, messages, toolSchemas, PromptOptions{})
}

// PromptTokensWith renders the request through the shared V4.1 template
// renderer and returns the chars/4 estimate of the rendered prompt.
func (t *Tokenizer) PromptTokensWith(system string, messages []Message, toolSchemas []json.RawMessage, opts PromptOptions) (int, error) {
	segs := RenderSegmentsWith(system, messages, toolSchemas, opts)
	var b strings.Builder
	for _, s := range segs {
		b.WriteString(s.Text)
	}
	return estimateText(b.String()), nil
}

// DatasetName names what answers a count in this build.
func DatasetName() string { return leanVocabName }
