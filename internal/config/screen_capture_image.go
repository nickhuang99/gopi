package config

import (
	"fmt"
	"os"
	"strings"
)

// screen_capture_image — does the `screen_capture` tool's tool_result carry the
// captured PIXELS as an inline image block (so the main multimodal model reads
// the screen in the same tool round) or only the JSON metadata/path?
//
// DEFAULT ON: the whole point of the knob is the one-round capture→look flow;
// OFF restores the pre-image wire byte-for-byte (text-only tool_result, the
// model falls back to vision_analyze on the reported path).
//
// Three channels, ordinary precedence (Rule 2):
//
//	--screen-capture-image / --screen-capture-image=off  >  GOPI_SCREEN_CAPTURE_IMAGE  >  settings "screen_capture_image"  >  built-in default (ON)
const (
	ScreenCaptureImageEnv         = "GOPI_SCREEN_CAPTURE_IMAGE"
	ScreenCaptureImageSettingsKey = "screen_capture_image"
	ScreenCaptureImageFlagName    = "screen-capture-image"
)

// ScreenCaptureImageDefaultClaim is the ONE wording of the default the help
// surfaces print (Rules 1b/13/14).
const ScreenCaptureImageDefaultClaim = "default ON"

// screenCaptureImageDefault is the switch's value when NO channel declares it.
const screenCaptureImageDefault = true

// screenCaptureImageNotDeclared is the source label for "nobody asked".
const screenCaptureImageNotDeclared = "not declared"

// ScreenCaptureImageEnabled reports whether screen_capture results carry the
// image block. Resolution: env > settings > default ON; an unusable env value
// is reported on stderr and the next channel decides (Rule 15).
func ScreenCaptureImageEnabled() bool {
	on, _ := ResolveScreenCaptureImage()
	return on
}

// ResolveScreenCaptureImage is the ONE resolution (Rule 2): value + channel.
func ResolveScreenCaptureImage() (enabled bool, source string) {
	if raw := strings.TrimSpace(os.Getenv(ScreenCaptureImageEnv)); raw != "" {
		if IsTrueValue(raw) {
			return true, ScreenCaptureImageEnv
		}
		if IsFalseValue(raw) {
			return false, ScreenCaptureImageEnv
		}
		fmt.Fprintf(os.Stderr, "config: %s=%q is not a recognised boolean (%s/off) — ignored; %s decides\n",
			ScreenCaptureImageEnv, raw, EnvBoolOn, ScreenCaptureImageSettingsKey)
	}
	cfg, err := FromSettingsFile(ResolveSettingsPath())
	if err != nil {
		return screenCaptureImageDefault, screenCaptureImageNotDeclared
	}
	if cfg != nil && cfg.ScreenCaptureImage != nil {
		return *cfg.ScreenCaptureImage, ScreenCaptureImageSettingsKey
	}
	return screenCaptureImageDefault, screenCaptureImageNotDeclared
}

// ScreenCaptureImageRowSummary is the one-line summary the top-level help page
// renders for this knob (Rule 13). Kept short: it prints as 3 wrapped lines in
// the ~7 lines this page has left under its own cap (a prior raise went 160 →
// 176 → 177 → 179 for the same reason; see usage_test.go).
const ScreenCaptureImageRowSummary = "screen_capture tool_result carries the PNG inline (" +
	ScreenCaptureImageDefaultClaim + "); `--" + ScreenCaptureImageFlagName + "=off` disables"
