package agent

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/deepseek"
	"github.com/nickhuang99/gopi/internal/toolnames"
	"github.com/nickhuang99/gopi/internal/tools"
)

// screen_capture tool_result IMAGE attachment (the capture→look one-round flow).
//
// After the screen_capture engine returns its JSON ground truth (path, geometry,
// sha256_16, …), the captured PNG is loaded through tools.LoadImage (the SAME
// 32 MiB cap + format table vision_analyze uses — Rule 14) and attached to the
// tool_result as an inline image block. The multimodal main model then reads the
// pixels in the same tool round instead of issuing a second vision_analyze
// request. Switch: config.ScreenCaptureImageEnabled (default ON; OFF restores
// the text-only tool_result byte-for-byte).

// screenCaptureResultPath extracts the "path" field from the screen_capture
// engine's JSON result. An error-shaped result (non-JSON, the "screen_capture
// error:" prefix) yields "" — nothing to attach.
func screenCaptureResultPath(result string) string {
	var meta struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(result)), &meta); err != nil {
		return ""
	}
	return strings.TrimSpace(meta.Path)
}

// toolResultImagesFor decides whether THIS tool call's result carries inline
// image blocks and loads them. It returns the images plus an OPTIONAL note
// (empty on success) that names a failed load — never a silent drop (Rule 15):
// the note is appended to the tool result text the model sees.
func toolResultImagesFor(tc deepseek.ToolCall, result string) (images []deepseek.ClaudeImageSource, note string) {
	if tc.Name != toolnames.ToolScreenCapture {
		return nil, ""
	}
	if !config.ScreenCaptureImageEnabled() {
		return nil, ""
	}
	path := screenCaptureResultPath(result)
	if path == "" {
		return nil, ""
	}
	img, err := tools.LoadImage(path)
	if err != nil {
		return nil, fmt.Sprintf("\n[screen_capture image not attached: %v]", err)
	}
	return []deepseek.ClaudeImageSource{{
		Type:      "base64",
		MediaType: img.MediaType,
		Data:      img.Base64,
	}}, ""
}
