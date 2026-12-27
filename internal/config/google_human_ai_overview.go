package config

import (
	"os"
	"strings"
)

// google_human_ai_overview — the AI Overview channel of Google's "class-human"
// websearch leg (google_human_search.py): ON (the default) requests the plain
// results page WITHOUT `udm=14`, so Google's AI Overview block is served and
// the script can parse it into the payload's separate `ai_overview` field;
// OFF restores the historical `udm=14` pure-web page (no AI Overview).
//
// WHY IT EXISTS (measured 2026-12-22, searchbox): the human leg hard-coded
// `udm=14`, which suppresses the AI Overview entirely (a 2743-byte pure-web
// page). Dropping it (the default here) returns the AI Overview block on the
// same headed Chrome path (probe-en: 5329 bytes with "AI Overview").
//
// CHANNELS, highest first:
//
//	rank 1  CLI flag `--google-human-ai-overview[=on|off]` (hoisted into the
//	                                              env before the subcommand chain,
//	                                              so `gopi web search` sees it)
//	rank 2  env  GOPI_GOOGLE_HUMAN_AI_OVERVIEW=1|off
//	rank 3  settings.json "google_human_ai_overview": true|false
//	rank 4  the built-in default (GoogleHumanAIOverviewDefault = true = ON)
//
// Rule 15 discipline: an unusable value is REPORTED on stderr and the next
// channel decides — never silently read as unset.

// GoogleHumanAIOverviewSettingsKey is the settings.json key of the knob.
const GoogleHumanAIOverviewSettingsKey = "google_human_ai_overview"

// GoogleHumanAIOverviewEnv is the env override — and the ONE representation the
// CLI flag is published as, so exactly one reader sees all three channels
// (Rule 2). google_human_search.py reads this same variable.
const GoogleHumanAIOverviewEnv = "GOPI_GOOGLE_HUMAN_AI_OVERVIEW"

// GoogleHumanAIOverviewFlagName is the CLI spelling (--google-human-ai-overview).
const GoogleHumanAIOverviewFlagName = "google-human-ai-overview"

// GoogleHumanAIOverviewDefault is ON: the page is requested WITHOUT udm=14 so
// the AI Overview is available to parse.
const GoogleHumanAIOverviewDefault = true

// GoogleHumanAIOverviewSourceDefault is reported when nobody declared a value.
const GoogleHumanAIOverviewSourceDefault = "default"

// GoogleHumanAIOverviewState is the RESOLVED switch plus the channel that decided.
type GoogleHumanAIOverviewState struct {
	On     bool
	Source string
}

// GoogleHumanAIOverview resolves the switch through the ONE resolution below
// (Rule 2).
func GoogleHumanAIOverview() GoogleHumanAIOverviewState {
	return resolveGoogleHumanAIOverview()
}

// PublishGoogleHumanAIOverviewFlag writes the flag's value into the knob's ONE
// env representation (Rule 2/13/14 — one spelling, one writer).
func PublishGoogleHumanAIOverviewFlag(value string) {
	os.Setenv(GoogleHumanAIOverviewEnv, value)
}

// resolveGoogleHumanAIOverview is the ONE resolution (Rule 2): every channel,
// and WHICH one decided; a declaration it could not understand is reported on
// stderr and the next channel decides (Rule 15).
func resolveGoogleHumanAIOverview() GoogleHumanAIOverviewState {
	if raw := strings.TrimSpace(envChannelValue(GoogleHumanAIOverviewEnv)); raw != "" {
		if on, ok := ParseGoogleHumanAIOverview(raw); ok {
			return GoogleHumanAIOverviewState{On: on, Source: GoogleHumanAIOverviewEnv}
		}
		reportBoolKnobRefusal(GoogleHumanAIOverviewEnv, raw, GoogleHumanAIOverviewSettingsKey)
	}
	cfg, err := FromSettingsFile(ResolveSettingsPath())
	if err != nil {
		reportSettingsUnreadable(GoogleHumanAIOverviewSettingsKey, err)
		return googleHumanAIOverviewDefaultValue()
	}
	if cfg != nil && cfg.GoogleHumanAIOverview != nil {
		return GoogleHumanAIOverviewState{On: *cfg.GoogleHumanAIOverview, Source: GoogleHumanAIOverviewSettingsKey}
	}
	return googleHumanAIOverviewDefaultValue()
}

// googleHumanAIOverviewDefaultValue is the last channel: the built-in default.
func googleHumanAIOverviewDefaultValue() GoogleHumanAIOverviewState {
	return GoogleHumanAIOverviewState{On: GoogleHumanAIOverviewDefault, Source: GoogleHumanAIOverviewSourceDefault}
}

// ParseGoogleHumanAIOverview parses the knob's value shape on every channel: one
// of the project's boolean spellings (boolvocab). The ONE validator (Rule 2/14).
func ParseGoogleHumanAIOverview(raw string) (bool, bool) {
	switch {
	case IsTrueValue(raw):
		return true, true
	case IsFalseValue(raw):
		return false, true
	}
	return false, false
}

// GoogleHumanAIOverviewRowSummary is the one-line summary the catalog renders
// for this knob (Rule 13), built from the constants above.
var GoogleHumanAIOverviewRowSummary = "AI Overview channel of the CLASS-HUMAN Google leg " +
	"(google_human_search.py): ON (default) requests the page WITHOUT udm=14 and parses the AI Overview " +
	"into the payload's separate ai_overview field (status present|absent); OFF restores the historical " +
	"udm=14 pure-web page. Default " + boolSpelling(GoogleHumanAIOverviewDefault) + "; " +
	GoogleHumanAIOverviewEnv + " or " + GoogleHumanAIOverviewSettingsKey
