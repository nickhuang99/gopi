package config

// capture_grid.go — the coordinate-grid knob of `gopi tool capture --grid PX`
// and `gopi tool vision_analyze --crop X,Y,W,H --zoom N`.
//
// Both knobs are ordinary three-channel knobs (Rule 2/13/14): the CLI flag on
// the subcommand publishes its value into the ONE env representation, the env
// wins over settings.json, and the named constant is the built-in default.
// Neither knob changes the default behaviour: with nothing declared the grid is
// OFF (0) and the vision zoom is DefaultVisionCropZoom (only used when --crop
// is asked for).

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Capture grid (gopi tool capture --grid PX).
const (
	// CaptureGridPxEnv is the env channel of the grid cell size in px.
	CaptureGridPxEnv = "GOPI_CAPTURE_GRID"
	// CaptureGridPxSettingsKey is the settings.json key of the same knob.
	CaptureGridPxSettingsKey = "capture_grid_px"
	// CaptureGridFlagName is the subcommand flag spelling (`gopi tool capture --grid`).
	CaptureGridFlagName = "grid"
	// DefaultCaptureGridPx is the cell size used when --grid is given bare.
	DefaultCaptureGridPx = 40
	// CaptureGridPxCeiling refuses an absurd cell size early.
	CaptureGridPxCeiling = 4096
)

// Vision crop zoom (gopi tool vision_analyze --crop ... --zoom N).
const (
	// VisionCropZoomEnv is the env channel of the crop upscale factor.
	VisionCropZoomEnv = "GOPI_VISION_CROP_ZOOM"
	// VisionCropZoomSettingsKey is the settings.json key of the same knob.
	VisionCropZoomSettingsKey = "vision_crop_zoom"
	// VisionCropZoomFlagName is the subcommand flag spelling.
	VisionCropZoomFlagName = "zoom"
	// DefaultVisionCropZoom is the upscale factor used when --zoom (and both
	// other channels) declare nothing.
	DefaultVisionCropZoom = 3
	// VisionCropZoomCeiling refuses an absurd zoom early.
	VisionCropZoomCeiling = 64
)

// CaptureGridPxRowSummary is the catalog help line for the capture grid knob.
var CaptureGridPxRowSummary = "Coordinate grid overlaid by `gopi tool capture --grid [PX]` " +
	"(thin lines every PX px, 0-based column numbers on top, row numbers on the left, " +
	"black-backed yellow 13px labels, grid metadata in the capture JSON; `--grid` bare = " +
	strconv.Itoa(DefaultCaptureGridPx) + "px, unset = no grid). Three channels: --grid > " +
	CaptureGridPxEnv + " > settings " + CaptureGridPxSettingsKey

// VisionCropZoomRowSummary is the catalog help line for the vision crop zoom knob.
var VisionCropZoomRowSummary = "Upscale factor used by `gopi tool vision_analyze --crop X,Y,W,H --zoom N` " +
	"before the cropped region is sent to the vision model (default " +
	strconv.Itoa(DefaultVisionCropZoom) + "; relative coords (0..1) in the answer are mapped back to " +
	"original-image px). Three channels: --zoom > " + VisionCropZoomEnv + " > settings " + VisionCropZoomSettingsKey

// parsePositiveKnobInt parses a positive integer knob value with an upper ceiling.
func parsePositiveKnobInt(raw string, ceiling int) (int, bool) {
	if raw == "" {
		return 0, false
	}
	for _, r := range raw {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > ceiling {
		return 0, false
	}
	return n, true
}

// ResolveCaptureGridPx answers the grid cell size in px: env > settings > 0
// (off). A malformed or out-of-range value is an ERROR, never a silent off
// (Rule 15). 0 / "off" declares "no grid" explicitly.
func ResolveCaptureGridPx() (int, error) {
	if raw := strings.ToLower(strings.TrimSpace(os.Getenv(CaptureGridPxEnv))); raw != "" {
		if raw == "0" || raw == "off" {
			return 0, nil
		}
		if n, ok := parsePositiveKnobInt(raw, CaptureGridPxCeiling); ok {
			return n, nil
		}
		return 0, fmt.Errorf("config: %s=%q is not a grid cell size (want an integer 1..%d, or 0/off)",
			CaptureGridPxEnv, raw, CaptureGridPxCeiling)
	}
	if cfg, err := FromSettingsFile(ResolveSettingsPath()); err == nil && cfg != nil && cfg.CaptureGridPx != 0 {
		if n, ok := parsePositiveKnobInt(strconv.Itoa(cfg.CaptureGridPx), CaptureGridPxCeiling); ok {
			return n, nil
		}
		return 0, fmt.Errorf("config: %s=%d is not a grid cell size (want 1..%d)",
			CaptureGridPxSettingsKey, cfg.CaptureGridPx, CaptureGridPxCeiling)
	}
	return 0, nil
}

// ParseCaptureGridFlag parses the value given to `--grid` (bare flag means
// DefaultCaptureGridPx, 0/off means no grid).
func ParseCaptureGridFlag(raw string) (int, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return DefaultCaptureGridPx, nil
	}
	if v == "0" || v == "off" {
		return 0, nil
	}
	if n, ok := parsePositiveKnobInt(v, CaptureGridPxCeiling); ok {
		return n, nil
	}
	return 0, fmt.Errorf("--%s %q is not a grid cell size (want an integer 1..%d, or 0/off)",
		CaptureGridFlagName, raw, CaptureGridPxCeiling)
}

// ResolveVisionCropZoom answers the crop upscale factor: env > settings >
// DefaultVisionCropZoom. A malformed or out-of-range value is an ERROR (Rule 15).
func ResolveVisionCropZoom() (int, error) {
	if raw := strings.TrimSpace(os.Getenv(VisionCropZoomEnv)); raw != "" {
		if n, ok := parsePositiveKnobInt(raw, VisionCropZoomCeiling); ok {
			return n, nil
		}
		return 0, fmt.Errorf("config: %s=%q is not a zoom factor (want an integer 1..%d)",
			VisionCropZoomEnv, raw, VisionCropZoomCeiling)
	}
	if cfg, err := FromSettingsFile(ResolveSettingsPath()); err == nil && cfg != nil && cfg.VisionCropZoom != 0 {
		if n, ok := parsePositiveKnobInt(strconv.Itoa(cfg.VisionCropZoom), VisionCropZoomCeiling); ok {
			return n, nil
		}
		return 0, fmt.Errorf("config: %s=%d is not a zoom factor (want 1..%d)",
			VisionCropZoomSettingsKey, cfg.VisionCropZoom, VisionCropZoomCeiling)
	}
	return DefaultVisionCropZoom, nil
}

// ParseVisionCropZoomFlag parses the value given to `--zoom`.
func ParseVisionCropZoomFlag(raw string) (int, error) {
	v := strings.TrimSpace(raw)
	if n, ok := parsePositiveKnobInt(v, VisionCropZoomCeiling); ok {
		return n, nil
	}
	return 0, fmt.Errorf("--%s %q is not a zoom factor (want an integer 1..%d)",
		VisionCropZoomFlagName, raw, VisionCropZoomCeiling)
}
