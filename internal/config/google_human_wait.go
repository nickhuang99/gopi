package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// google_human_wait_sec — the per-step wait of the class-human Google leg
// (google_human_search.py): how long one xdotool step (address-bar search
// landing, a result click's navigation, the back navigation) settles before
// the next read (one knob, three channels, one resolution).
//
// WHY IT EXISTS (measured 2026-12-22 on searchbox): the leg's pacing is the
// difference between a real page and an empty read — the search page needs a
// couple of seconds to render its results, and a click needs a moment to
// navigate away from google.com. The measured defaults (3 s search landing,
// 2 s click navigation, 2 s back) are the script's built-in values; this knob
// replaces all three with ONE number so an operator on a slow host can stretch
// them, and a test can shrink them.
//
// CHANNELS, highest first:
//
//	rank 1  CLI flag `--google-human-wait-sec N` (hoisted into the env before
//	                                          the subcommand chain)
//	rank 2  env  GOPI_GOOGLE_HUMAN_WAIT_SEC=N
//	rank 3  settings.json "google_human_wait_sec": N
//	rank 4  the built-in default (GoogleHumanWaitSecDefault)
//
// Rule 15 discipline: a value that is not a whole number of seconds in
// [GoogleHumanWaitSecFloor, GoogleHumanWaitSecCeiling] is REPORTED on stderr
// and the NEXT channel decides — never silently read as unset.

// GoogleHumanWaitSecSettingsKey is the settings.json key of the knob.
const GoogleHumanWaitSecSettingsKey = "google_human_wait_sec"

// GoogleHumanWaitSecEnv is the env override — and the ONE representation the
// CLI flag is published as (Rule 2).
const GoogleHumanWaitSecEnv = "GOPI_GOOGLE_HUMAN_WAIT_SEC"

// GoogleHumanWaitSecFlagName is the CLI spelling (`--google-human-wait-sec 3`),
// bare for the reason every other knob's name is.
const GoogleHumanWaitSecFlagName = "google-human-wait-sec"

// GoogleHumanWaitSecDefault is the built-in per-step wait: 2 seconds — the
// measured default the script ships with (result landing ~2 s, click navigate
// ~1.2 s, back ~1 s, rounded up to a single settled step).
const GoogleHumanWaitSecDefault = 2

// GoogleHumanWaitSecFloor is the smallest wait any channel may install: 1
// second. The env-name-as-flag reachability gate probes each catalog row with
// the token "1", so the floor must accept it.
const GoogleHumanWaitSecFloor = 1

// GoogleHumanWaitSecCeiling is the largest wait any channel may install: 30
// seconds — past it one step is no longer a wait but a hang.
const GoogleHumanWaitSecCeiling = 30

// GoogleHumanWaitSecSourceDefault is reported when nobody declared a value.
const GoogleHumanWaitSecSourceDefault = "default"

// The refusal texts (Rule 13: one spelling per rule).
const (
	googleHumanWaitSecShapeClaim  = "a whole number of seconds"
	googleHumanWaitSecRefusalFmt  = "is not %s"
	googleHumanWaitSecRangeNote   = "accepted range is %d..%d seconds"
	googleHumanWaitSecConsequence = "the next channel decides"
	googleHumanWaitSecDefaultHint = "the built-in default decides"
)

// GoogleHumanWaitSecState is the RESOLVED per-step wait plus the channel that
// decided it.
type GoogleHumanWaitSecState struct {
	Seconds int
	Source  string
}

// GoogleHumanWaitSec resolves the per-step wait through the ONE resolution
// below (Rule 2).
func GoogleHumanWaitSec() GoogleHumanWaitSecState {
	return resolveGoogleHumanWaitSec()
}

// PublishGoogleHumanWaitSecFlag writes the flag's value into the knob's ONE env
// representation (Rule 2/13/14 — one spelling, one writer).
func PublishGoogleHumanWaitSecFlag(value string) {
	os.Setenv(GoogleHumanWaitSecEnv, value)
}

// resolveGoogleHumanWaitSec is the ONE resolution (Rule 2): every channel, and
// WHICH one decided; a declaration it could not understand is reported on stderr
// and the next channel decides (Rule 15).
func resolveGoogleHumanWaitSec() GoogleHumanWaitSecState {
	if raw := strings.TrimSpace(os.Getenv(GoogleHumanWaitSecEnv)); raw != "" {
		if n, ok := ParseGoogleHumanWaitSec(raw); ok {
			return GoogleHumanWaitSecState{Seconds: n, Source: GoogleHumanWaitSecEnv}
		}
		reportGoogleHumanWaitSecRefusal(GoogleHumanWaitSecEnv, raw, googleHumanWaitSecDefaultHint)
	}
	cfg, err := FromSettingsFile(ResolveSettingsPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %s unreadable (%v) — %s resolves to its built-in default\n",
			ResolveSettingsPath(), err, GoogleHumanWaitSecSettingsKey)
		return googleHumanWaitSecDefaultValue()
	}
	if cfg != nil && cfg.GoogleHumanWaitSec != nil {
		raw := strconv.Itoa(*cfg.GoogleHumanWaitSec)
		if n, ok := ParseGoogleHumanWaitSec(raw); ok {
			return GoogleHumanWaitSecState{Seconds: n, Source: GoogleHumanWaitSecSettingsKey}
		}
		reportGoogleHumanWaitSecRefusal(GoogleHumanWaitSecSettingsKey, raw, googleHumanWaitSecDefaultHint)
	}
	return googleHumanWaitSecDefaultValue()
}

// reportGoogleHumanWaitSecRefusal is the ONE refusal sentence every channel
// prints (Rule 15).
func reportGoogleHumanWaitSecRefusal(channel, raw, fallback string) {
	fmt.Fprintf(os.Stderr, "config: %s=%q %s — %s; %s\n",
		channel, raw,
		fmt.Sprintf(googleHumanWaitSecRefusalFmt, googleHumanWaitSecShapeClaim),
		fmt.Sprintf(googleHumanWaitSecRangeNote, GoogleHumanWaitSecFloor, GoogleHumanWaitSecCeiling),
		fallback)
}

// googleHumanWaitSecDefaultValue is the last channel: the built-in default.
func googleHumanWaitSecDefaultValue() GoogleHumanWaitSecState {
	return GoogleHumanWaitSecState{Seconds: GoogleHumanWaitSecDefault, Source: GoogleHumanWaitSecSourceDefault}
}

// ParseGoogleHumanWaitSec parses the knob's value shape on every channel: a
// whole number of seconds inside [GoogleHumanWaitSecFloor,
// GoogleHumanWaitSecCeiling]. It is the ONE validator (Rule 2/14).
func ParseGoogleHumanWaitSec(raw string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0, false
	}
	if n < GoogleHumanWaitSecFloor || n > GoogleHumanWaitSecCeiling {
		return 0, false
	}
	return n, true
}

// GoogleHumanWaitSecRowSummary is the one-line summary the catalog renders for
// this knob (Rule 13), built from the constants above so the row, the refusal
// and CONFIG.md name the same numbers.
var GoogleHumanWaitSecRowSummary = "PER-STEP wait in seconds of the CLASS-HUMAN Google leg " +
	"(the pause after typing the search URL, after a result click, and after Back — one number) " +
	"(default " + strconv.Itoa(GoogleHumanWaitSecDefault) + ", accepted " +
	strconv.Itoa(GoogleHumanWaitSecFloor) + ".." + strconv.Itoa(GoogleHumanWaitSecCeiling) + "); " +
	GoogleHumanWaitSecEnv + " or " + GoogleHumanWaitSecSettingsKey
