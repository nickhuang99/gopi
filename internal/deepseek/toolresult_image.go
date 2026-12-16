package deepseek

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Tool-result content carrying INLINE IMAGE BLOCKS.
//
// The Claude Messages protocol lets a tool_result's `content` be either a
// plain string or an array of content blocks — and the array form accepts
// `{"type":"image","source":{...}}` beside text blocks. Measured live on the
// DeepSeek Anthropic-compatible endpoint (2026-12-16): an assistant tool_use
// followed by a user tool_result whose content is
// [{"type":"text","text":"..."},{"type":"image","source":{"type":"base64",
// "media_type":"image/png","data":"..."}}] answers HTTP 200 on both
// deepseek-flash and deepseek-v4-flash-vision-exp, and the model reads the
// pixels directly in the same tool round (no second vision_analyze request).
//
// This file is the ONE place that spells the block-array shape and its
// inverse, so BuildClaudeRequest (outbound) and resume.go's checkpoint
// reconstruction (inbound) cannot drift (Rule 14).

// ClaudeToolResultBlock is ONE part of a tool_result content array: a text
// part and/or an inline image part. It deliberately carries no "input" field
// (that belongs to tool_use blocks only).
type ClaudeToolResultBlock struct {
	Type   string             `json:"type"`
	Text   string             `json:"text,omitempty"`
	Source *ClaudeImageSource `json:"source,omitempty"`
}

// ToolResultContent builds the wire `content` field of a tool_result block.
// With no images it returns the plain STRING (the historical shape — byte
// identical on the wire for every tool that returns text only). With images it
// returns the BLOCK ARRAY: the text part first (omitted when empty, since an
// empty text block is noise), then one image block per image.
func ToolResultContent(text string, images []ClaudeImageSource) interface{} {
	if len(images) == 0 {
		return text
	}
	blocks := make([]ClaudeToolResultBlock, 0, len(images)+1)
	if strings.TrimSpace(text) != "" {
		blocks = append(blocks, ClaudeToolResultBlock{Type: BlockTypeText, Text: text})
	}
	for i := range images {
		src := images[i]
		blocks = append(blocks, ClaudeToolResultBlock{Type: BlockTypeImage, Source: &src})
	}
	return blocks
}

// ToolResultParts is the INVERSE of ToolResultContent: it reads a
// ClaudeContentBlock.Content value back into (text, images). It accepts every
// shape that can appear in a decoded checkpoint:
//   - nil                 → ("", nil)
//   - string              → (s, nil)
//   - []ClaudeToolResultBlock (the typed form BuildClaudeRequest emits)
//   - []ClaudeContentBlock    (a caller-constructed block array)
//   - []interface{} / json.RawMessage (what encoding/json produces on decode)
//
// Text parts are concatenated in order; image parts are returned as values
// (source nil entries skipped). An unrecognised shape falls back to
// fmt.Sprint so no content is silently dropped (Rule 15).
func ToolResultParts(content interface{}) (text string, images []ClaudeImageSource) {
	if content == nil {
		return "", nil
	}
	switch v := content.(type) {
	case string:
		return v, nil
	case []ClaudeToolResultBlock:
		return partsFromToolResultBlocks(v)
	case []*ClaudeToolResultBlock:
		vals := make([]ClaudeToolResultBlock, 0, len(v))
		for _, b := range v {
			if b != nil {
				vals = append(vals, *b)
			}
		}
		return partsFromToolResultBlocks(vals)
	case []ClaudeContentBlock:
		vals := make([]ClaudeToolResultBlock, 0, len(v))
		for _, b := range v {
			vals = append(vals, ClaudeToolResultBlock{Type: b.Type, Text: b.Text, Source: b.Source})
		}
		return partsFromToolResultBlocks(vals)
	case []interface{}:
		// Decoded JSON block array — round-trip through JSON to read it with
		// the same struct the wire uses.
		if raw, err := json.Marshal(v); err == nil {
			return toolResultPartsFromJSON(raw)
		}
	case json.RawMessage:
		return toolResultPartsFromJSON(v)
	}
	// Any other decoded shape (e.g. map[string]interface{} cannot be a
	// tool_result content, but be honest rather than blank).
	if raw, err := json.Marshal(content); err == nil {
		t, img := toolResultPartsFromJSON(raw)
		if t != "" || len(img) > 0 {
			return t, img
		}
	}
	return fmt.Sprint(content), nil
}

func toolResultPartsFromJSON(raw []byte) (string, []ClaudeImageSource) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return "", nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			return s, nil
		}
		return trimmed, nil
	}
	var blocks []ClaudeToolResultBlock
	if err := json.Unmarshal(raw, &blocks); err == nil {
		return partsFromToolResultBlocks(blocks)
	}
	return trimmed, nil
}

func partsFromToolResultBlocks(blocks []ClaudeToolResultBlock) (string, []ClaudeImageSource) {
	var sb strings.Builder
	var images []ClaudeImageSource
	for _, b := range blocks {
		switch b.Type {
		case BlockTypeImage:
			if b.Source != nil {
				images = append(images, *b.Source)
			}
		case BlockTypeText, "":
			sb.WriteString(b.Text)
		}
	}
	return sb.String(), images
}
