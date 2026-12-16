package tools

// vision_crop.go — `gopi tool vision_analyze --crop X,Y,W,H [--zoom N]`:
// crop a region of a screenshot, upscale it, ask the vision model about the
// cropped image, and map any relative coordinate (0..1) in the answer back to
// ORIGINAL-IMAGE pixels. The refinement half of the GUI coordinate loop
// (measured: grid+click verify 29px first hit → 2.2px after one crop refine).

import (
	"fmt"
	"regexp"
	"strings"
)

// visionCropRelPattern matches the relative-coordinate answer form: REL: fx, fy
// (or REL=fx fy), each in 0..1. The same shape the grid prompt asks for.
var visionCropRelPattern = regexp.MustCompile(`(?i)REL\s*[:=]\s*\(?\s*(0?\.\d+|1(?:\.0+)?|[01])\s*[, ]\s*(0?\.\d+|1(?:\.0+)?|[01])\s*\)?`)

// visionCropPromptNote is appended to the caller's prompt when a crop is in
// force so the model knows what the cropped image IS and how to answer with a
// relative coordinate the tool can convert.
const visionCropPromptNote = "\n\n（这是原图区域 x=%d y=%d w=%d h=%d 放大 %d 倍的局部图；" +
	"若要给出目标位置，请输出一行 REL: fx, fy，其中 fx/fy 是目标中心在该局部图内的相对比例（0.0-1.0）。）"

// VisionAnalyzeCrop crops the region c (in original-image pixels) out of
// imagePath, upscales it by zoom, sends the cropped image to the vision model
// with the (optional) prompt, and appends the converted original-image pixel
// coordinates for any relative coordinate (0..1) found in the model's answer.
func VisionAnalyzeCrop(imagePath, prompt string, c CaptureCrop, zoom int) (string, error) {
	tr, err := CropAndZoomImage(imagePath, c, zoom, "")
	if err != nil {
		return "", fmt.Errorf("vision_analyze: %w", err)
	}
	fullPrompt := prompt
	if strings.TrimSpace(fullPrompt) == "" {
		fullPrompt = visionDefaultPrompt
	}
	fullPrompt += fmt.Sprintf(visionCropPromptNote, c.X, c.Y, c.W, c.H, zoom)

	out, err := VisionAnalyze(tr.Path, fullPrompt)
	if err != nil {
		return "", err
	}
	return out + formatCropCoordinateConversion(out, tr), nil
}

// formatCropCoordinateConversion is the output appended after the model's own
// answer: the crop transform, and — when the answer carries a relative
// coordinate — the original-image pixel coordinates it maps to. When no
// relative coordinate is found the note SAYS SO (Rule 15: never silently
// pretend the conversion happened).
func formatCropCoordinateConversion(answer string, tr CropTransformResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\n[vision_crop] crop=(x=%d,y=%d,w=%d,h=%d) zoom=%d image=%s",
		tr.CropX, tr.CropY, tr.CropW, tr.CropH, tr.Zoom, tr.Path)
	m := visionCropRelPattern.FindStringSubmatch(answer)
	if m == nil {
		b.WriteString("\n[vision_crop] no REL: fx, fy relative coordinate found in the answer — nothing converted")
		return b.String()
	}
	var fx, fy float64
	if _, err := fmt.Sscanf(m[1], "%f", &fx); err != nil {
		return b.String() + fmt.Sprintf("\n[vision_crop] relative coordinate %q unparseable — nothing converted", m[1])
	}
	if _, err := fmt.Sscanf(m[2], "%f", &fy); err != nil {
		return b.String() + fmt.Sprintf("\n[vision_crop] relative coordinate %q unparseable — nothing converted", m[2])
	}
	ox, oy := tr.CropRelToOriginal(fx, fy)
	fmt.Fprintf(&b, "\n[vision_crop] rel=(%.3f,%.3f) original_px=(%.1f,%.1f)", fx, fy, ox, oy)
	return b.String()
}
