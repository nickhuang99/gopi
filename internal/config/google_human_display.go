package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// google_human_display — the X11 display NUMBER the class-human Google leg
// (google_human_search.py) starts its private Xvfb on (one knob, three
// channels, one resolution).
//
// WHY IT EXISTS. The human leg drives a headed Chrome on a virtual display so
// the operator's own desktop (:0) is never touched. The display number defaults
// to 0 = AUTO (pick the first free number above the range other tools use, by
// probing /tmp/.X<n>-lock and /tmp/.X11-unix/X<n>); pinning a number makes runs
// reproducible on a host where several searches overlap. Display 0 is REFUSED
// by the script by name: it is the operator's display.
//
// CHANNELS, highest first:
//
//	rank 1  CLI flag `--google-human-display N` (hoisted into the env before
//	                                          the subcommand chain)
//	rank 2  env  GOPI_GOOGLE_HUMAN_DISPLAY=N
//	rank 3  settings.json "google_human_display": N
//	rank 4  the built-in default (0 = auto-allocate)
//
// Rule 15 discipline: a value that is not a whole number of seconds in
// [GoogleHumanDisplayFloor, GoogleHumanDisplayCeiling] (0 = auto) is REPORTED
// on stderr and the NEXT channel decides — never silently read as unset.

// GoogleHumanDisplaySettingsKey is the settings.json key of the knob.
const GoogleHumanDisplaySettingsKey = "google_human_display"

// GoogleHumanDisplayEnv is the env override — and the ONE representation the
// CLI flag is published as (Rule 2).
const GoogleHumanDisplayEnv = "GOPI_GOOGLE_HUMAN_DISPLAY"

// GoogleHumanDisplayFlagName is the CLI spelling (`--google-human-display 120`),
// bare for the reason every other knob's name is.
const GoogleHumanDisplayFlagName = "google-human-display"

// GoogleHumanDisplayDefault is the built-in value: 0 = AUTO — the script picks
// the first free private display. Named because the default IS the contract.
const GoogleHumanDisplayDefault = 0

// GoogleHumanDisplayFloor is the smallest accepted value: 0 = auto.
const GoogleHumanDisplayFloor = 0

// GoogleHumanDisplayCeiling is the largest accepted display number: 4096. Past
// it the number is not a display any X server allocates (the script's own scan
// stops at 250; a pinned value above the ceiling is a typo).
const GoogleHumanDisplayCeiling = 4096

// GoogleHumanDisplaySourceDefault is reported when nobody declared a value.
const GoogleHumanDisplaySourceDefault = "default"

// The refusal texts (Rule 13: one spelling per rule).
const (
	googleHumanDisplayShapeClaim  = "a whole display number (0 = auto)"
	googleHumanDisplayRefusalFmt  = "is not %s"
	googleHumanDisplayRangeNote   = "accepted range is %d..%d"
	googleHumanDisplayConsequence = "the next channel decides"
	googleHumanDisplayDefaultHint = "the built-in default decides"
)

// GoogleHumanDisplayState is the RESOLVED display number plus the channel that
// decided it.
type GoogleHumanDisplayState struct {
	Display int
	Source  string
}

// GoogleHumanDisplay resolves the display number through the ONE resolution
// below (Rule 2).
func GoogleHumanDisplay() GoogleHumanDisplayState {
	return resolveGoogleHumanDisplay()
}

// PublishGoogleHumanDisplayFlag writes the flag's value into the knob's ONE env
// representation (Rule 2/13/14 — one spelling, one writer).
func PublishGoogleHumanDisplayFlag(value string) {
	os.Setenv(GoogleHumanDisplayEnv, value)
}

// resolveGoogleHumanDisplay is the ONE resolution (Rule 2): every channel, and
// WHICH one decided; a declaration it could not understand is reported on stderr
// and the next channel decides (Rule 15).
func resolveGoogleHumanDisplay() GoogleHumanDisplayState {
	if raw := strings.TrimSpace(os.Getenv(GoogleHumanDisplayEnv)); raw != "" {
		if n, ok := ParseGoogleHumanDisplay(raw); ok {
			return GoogleHumanDisplayState{Display: n, Source: GoogleHumanDisplayEnv}
		}
		reportGoogleHumanDisplayRefusal(GoogleHumanDisplayEnv, raw, googleHumanDisplayDefaultHint)
	}
	cfg, err := FromSettingsFile(ResolveSettingsPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %s unreadable (%v) — %s resolves to its built-in default\n",
			ResolveSettingsPath(), err, GoogleHumanDisplaySettingsKey)
		return googleHumanDisplayDefaultValue()
	}
	if cfg != nil && cfg.GoogleHumanDisplay != nil {
		raw := strconv.Itoa(*cfg.GoogleHumanDisplay)
		if n, ok := ParseGoogleHumanDisplay(raw); ok {
			return GoogleHumanDisplayState{Display: n, Source: GoogleHumanDisplaySettingsKey}
		}
		reportGoogleHumanDisplayRefusal(GoogleHumanDisplaySettingsKey, raw, googleHumanDisplayDefaultHint)
	}
	return googleHumanDisplayDefaultValue()
}

// reportGoogleHumanDisplayRefusal is the ONE refusal sentence every channel
// prints (Rule 15).
func reportGoogleHumanDisplayRefusal(channel, raw, fallback string) {
	fmt.Fprintf(os.Stderr, "config: %s=%q %s — %s; %s\n",
		channel, raw,
		fmt.Sprintf(googleHumanDisplayRefusalFmt, googleHumanDisplayShapeClaim),
		fmt.Sprintf(googleHumanDisplayRangeNote, GoogleHumanDisplayFloor, GoogleHumanDisplayCeiling),
		fallback)
}

// googleHumanDisplayDefaultValue is the last channel: the built-in default.
func googleHumanDisplayDefaultValue() GoogleHumanDisplayState {
	return GoogleHumanDisplayState{Display: GoogleHumanDisplayDefault, Source: GoogleHumanDisplaySourceDefault}
}

// ParseGoogleHumanDisplay parses the knob's value shape on every channel: a
// whole number inside [GoogleHumanDisplayFloor, GoogleHumanDisplayCeiling]
// (0 = auto). It is the ONE validator (Rule 2/14).
func ParseGoogleHumanDisplay(raw string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0, false
	}
	if n < GoogleHumanDisplayFloor || n > GoogleHumanDisplayCeiling {
		return 0, false
	}
	return n, true
}

// GoogleHumanDisplayRowSummary is the one-line summary the catalog renders for
// this knob (Rule 13), built from the constants above so the row, the refusal
// and CONFIG.md name the same numbers.
var GoogleHumanDisplayRowSummary = "X11 display number the CLASS-HUMAN Google leg starts its private Xvfb on " +
	"(0 = auto-allocate the first free display; :0 — the operator's desktop — is refused by the script) " +
	"(default " + strconv.Itoa(GoogleHumanDisplayDefault) + ", accepted " +
	strconv.Itoa(GoogleHumanDisplayFloor) + ".." + strconv.Itoa(GoogleHumanDisplayCeiling) + "); " +
	GoogleHumanDisplayEnv + " or " + GoogleHumanDisplaySettingsKey
