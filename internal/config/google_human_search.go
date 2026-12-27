package config

import (
	"fmt"
	"os"
	"strings"
)

// google_human_search — the SWITCH of Google's "class-human" search leg (one
// knob, three channels, one resolution).
//
// WHY IT EXISTS (measured 2026-12-22, searchbox). Google blocks the automated
// browser (--remote-debugging-port / --enable-automation → reCAPTCHA /sorry)
// while a PLAIN headed Chrome on a private Xvfb display, driven by xdotool
// like a person, returns real results (3/3 in the controlled experiment). The
// leg ships as plugins/websearch/scripts/google_human_search.py and this knob
// is its switch: OFF keeps google_search.py's historical CDP+curl legs, ON
// hands google_search.py's main() to the human leg.
//
// CHANNELS, highest first — the same three the rest of internal/config uses:
//
//	rank 1  CLI flag `--google-human-search[=on|off]` (hoisted into the env
//	                                              before the subcommand chain,
//	                                              so `gopi web search` sees it)
//	rank 2  env  GOPI_GOOGLE_HUMAN_SEARCH=1|off
//	rank 3  settings.json "google_human_search": true
//	rank 4  the built-in default (GoogleHumanSearchDefault = ON)
//
// Rule 15 discipline: an unusable value is REPORTED on stderr and the next
// channel decides — never silently read as unset. The settings channel is a
// POINTER (the low_memory precedent): nil means the file did not mention the
// key and the default answers; non-nil means the file DECLARED a value.

// GoogleHumanSearchSettingsKey is the settings.json key of the knob.
const GoogleHumanSearchSettingsKey = "google_human_search"

// GoogleHumanSearchEnv is the env override — and the ONE representation the CLI
// flag is published as, so exactly one reader below sees all three channels
// (Rule 2).
const GoogleHumanSearchEnv = "GOPI_GOOGLE_HUMAN_SEARCH"

// GoogleHumanSearchFlagName is the CLI spelling (`--google-human-search`),
// bare (no dashes) for the reason every other knob's name is.
const GoogleHumanSearchFlagName = "google-human-search"

// GoogleHumanSearchDefault is the switch's value when no channel declares it:
// ON — operator ruling 2026-12-27: the historical CDP/curl google legs are
// blocked by Google's anti-bot wall on our egress IP (measured: `status=blocked`
// "google served the enablejs/sorry wall to curl"), and a google search that
// answers blocked is useless to every agent. The class-human leg is the working
// path (measured 2026-12-27: `status=ok`, results in ~15-29s), so it is the
// DEFAULT; a host that wants the old legs sets google_human_search=false
// (env/settings/flag still override; ON is the unset answer).
const GoogleHumanSearchDefault = true

// GoogleHumanSearchSourceDefault is reported when nobody declared a value.
const GoogleHumanSearchSourceDefault = "default"

// GoogleHumanSearchState is the RESOLVED switch plus the channel that decided.
type GoogleHumanSearchState struct {
	On     bool
	Source string
}

// GoogleHumanSearch resolves the switch through the ONE resolution below
// (Rule 2). google_search.py reads the env directly (it is a separate python3
// process), which is why the flag and the settings key publish into the SAME
// env representation.
func GoogleHumanSearch() GoogleHumanSearchState {
	return resolveGoogleHumanSearch()
}

// PublishGoogleHumanSearchFlag writes the flag's value into the knob's ONE env
// representation (Rule 2/13/14 — one spelling, one writer). The pre-verb hoist
// (BootstrapEnvFromArgs) and the agent-path flag application write the SAME
// variable.
//
// verbBound (prefetch_bound_env.go): the flag's value is OPTIONAL, so
// `gopi --google-human-search chat` arms the switch and leaves `chat` in argv
// instead of eating the verb.
func PublishGoogleHumanSearchFlag(value string) {
	os.Setenv(GoogleHumanSearchEnv, value)
}

// resolveGoogleHumanSearch is the ONE resolution (Rule 2): every channel, and
// WHICH one decided; a declaration it could not understand is reported on stderr
// and the next channel decides (Rule 15).
func resolveGoogleHumanSearch() GoogleHumanSearchState {
	if raw := strings.TrimSpace(envChannelValue(GoogleHumanSearchEnv)); raw != "" {
		if on, ok := ParseGoogleHumanSearch(raw); ok {
			return GoogleHumanSearchState{On: on, Source: GoogleHumanSearchEnv}
		}
		reportBoolKnobRefusal(GoogleHumanSearchEnv, raw, GoogleHumanSearchSettingsKey)
	}
	cfg, err := FromSettingsFile(ResolveSettingsPath())
	if err != nil {
		reportSettingsUnreadable(GoogleHumanSearchSettingsKey, err)
		return googleHumanSearchDefaultValue()
	}
	if cfg != nil && cfg.GoogleHumanSearch != nil {
		return GoogleHumanSearchState{On: *cfg.GoogleHumanSearch, Source: GoogleHumanSearchSettingsKey}
	}
	return googleHumanSearchDefaultValue()
}

// googleHumanSearchDefaultValue is the last channel: the built-in default.
func googleHumanSearchDefaultValue() GoogleHumanSearchState {
	return GoogleHumanSearchState{On: GoogleHumanSearchDefault, Source: GoogleHumanSearchSourceDefault}
}

// ParseGoogleHumanSearch parses the knob's value shape on every channel: one of
// the project's boolean spellings (boolvocab, via IsTrueValue/IsFalseValue). It
// is the ONE validator, so the CLI, the env var, the settings key and the
// built-in default cannot drift into four opinions of what ON means (Rule 2/14).
func ParseGoogleHumanSearch(raw string) (bool, bool) {
	switch {
	case IsTrueValue(raw):
		return true, true
	case IsFalseValue(raw):
		return false, true
	}
	return false, false
}

// GoogleHumanSearchRowSummary is the one-line summary the catalog renders for
// this knob (Rule 13), built from the constants above so the row, the refusal
// and CONFIG.md name the same numbers.
var GoogleHumanSearchRowSummary = "SWITCH for google web_search's CLASS-HUMAN leg " +
	"(plugins/websearch/scripts/google_human_search.py: headed Chrome on a private Xvfb display, " +
	"xdotool typing + clicks, rendered page text read via the clipboard, result URLs read from the address bar) " +
	"(default " + boolSpelling(GoogleHumanSearchDefault) + "); " +
	GoogleHumanSearchEnv + " or " + GoogleHumanSearchSettingsKey

// boolSpelling renders a boolean knob default as the vocabulary spells it.
func boolSpelling(on bool) string {
	if on {
		return EnvBoolOn
	}
	return "off"
}

// reportBoolKnobRefusal is the ONE refusal sentence a boolean knob prints for a
// value that is not a recognised boolean spelling (Rule 15).
func reportBoolKnobRefusal(channel, raw, settingsKey string) {
	fmt.Fprintf(os.Stderr, "config: %s=%q is not a recognised boolean (%s/off) — ignored; %s decides\n",
		channel, raw, EnvBoolOn, settingsKey)
}

// reportSettingsUnreadable is the ONE sentence a knob prints when the settings
// document cannot be read (Rule 15: the default is named, never silent).
func reportSettingsUnreadable(settingsKey string, err error) {
	fmt.Fprintf(os.Stderr, "config: settings unreadable (%v) — %s resolves to its built-in default\n",
		err, settingsKey)
}
