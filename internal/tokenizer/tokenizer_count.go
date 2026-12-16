//go:build !lean

package tokenizer

import (
	"encoding/json"
	"fmt"
	"strings"
)

// CountTemplate returns the token count of a template literal, encoded with
// added-token matching.
func (t *Tokenizer) CountTemplate(text string) int { return len(t.Encode(text)) }

// CountText returns the token count of text encoded WITHOUT added-token
// matching — what the endpoint charges for interpolated request content.
func (t *Tokenizer) CountText(text string) int {
	if text == "" {
		return 0
	}
	var ids []uint32
	var pieces []string
	pieces = t.pre.splitPre(text, pieces)
	return len(t.encodePieces(ids, pieces))
}

// PromptTokens returns the token count of a rendered chat request in chat mode.
// Callers counting a real request must use PromptTokensWith and pass the
// request's own options.
func (t *Tokenizer) PromptTokens(system string, messages []Message, toolSchemas []json.RawMessage) (int, error) {
	return t.PromptTokensWith(system, messages, toolSchemas, PromptOptions{})
}

// PromptTokensWith returns the token count of a rendered chat request.
//
// The prompt is assembled back into ONE string and encoded in one pass, with
// added-token matching allowed only at template positions. Counting segment by
// segment loses the pre-tokenizer/BPE merges that cross a content/template
// boundary; measured against the endpoint, that split model overshoots a long
// parameter value by a token per boundary.
func (t *Tokenizer) PromptTokensWith(system string, messages []Message, toolSchemas []json.RawMessage, opts PromptOptions) (int, error) {
	segs := RenderSegmentsWith(system, messages, toolSchemas, opts)
	var b strings.Builder
	var mask []bool
	for _, s := range segs {
		b.WriteString(s.Text)
		for i := 0; i < len(s.Text); i++ {
			mask = append(mask, s.Template)
		}
	}
	ids, err := t.EncodeMasked(b.String(), mask)
	if err != nil {
		// The mask is built from the segments one byte at a time, so its length
		// always equals the rendered string's; the error is propagated rather
		// than asserted away so a future segment source that breaks that
		// invariant surfaces as a count a caller must handle, never as a panic
		// (PROJECT.md Rule 19) and never as a silent zero (Rule 15).
		return 0, fmt.Errorf("tokenizer: counting the rendered prompt: %w", err)
	}
	return len(ids), nil
}
