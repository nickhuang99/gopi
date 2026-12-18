package config

// response_header_timeout.go — the HTTP transport's RESPONSE-HEADER TIMEOUT
// knob (one knob, three channels, one resolution).
//
// WHY IT EXISTS (epic 01a287fb): internal/deepseek's http.Transport carried
// `ResponseHeaderTimeout: defaultResponseHeaderTimeout` — a hardcoded 120 s
// literal with no env, flag or settings channel, against PROJECT.md's "every
// tunable is a knob". A local / slow-prefill upstream whose FIRST BYTE comes
// after 120 s made the client classify the request as a timeout and retry the
// WHOLE request (deepseek/retry.go, MaxRetries 3) — turning a merely slow turn
// into a turn that fails after three attempts.
//
// THE CHANNELS AND THEIR PRECEDENCE (Rule 2: ONE resolution):
//
//	--response-header-timeout SEC  (the top-level CLI flag — FlagOverrides
//	                                records it on Config.ResponseHeaderTimeoutSec
//	                                and ApplyEnv publishes it into
//	                                ResponseHeaderTimeoutEnv)
//	  > GOPI_RESPONSE_HEADER_TIMEOUT_SEC (an operator export)
//	  > settings.json "response_header_timeout_sec"
//	  > ResponseHeaderTimeoutDefaultSec (the named-constant default, 120)
//
// ZERO means NO LIMIT (0 = the transport's ResponseHeaderTimeout field is
// left at its zero value, which http.Transport reads as "no timeout") — stated
// in the refusal prose and the catalog row alike, and allowed on EVERY channel
// (a plain int field would read an unset 0 as "use the default", so the
// settings channel is a POINTER: nil = the file did not mention the key and
// the default answers, non-nil = the file DECLARED a value in either direction).
//
// Rule 15 discipline: a value that cannot be a non-negative number of seconds
// is REPORTED on stderr and the NEXT channel decides — it is never silently
// read as "unset", and never an error that kills the run (a bad knob is a
// configuration mistake, not a reason to refuse an analysis).

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

const (
	// ResponseHeaderTimeoutSettingsKey is the settings.json key of the knob
	// ("response_header_timeout_sec": 300).
	ResponseHeaderTimeoutSettingsKey = "response_header_timeout_sec"

	// ResponseHeaderTimeoutEnv is the env channel of the same knob — and the
	// ONE representation the flag and the settings key are published into
	// (ApplyEnv), so exactly one resolver below sees all three channels.
	ResponseHeaderTimeoutEnv = "GOPI_RESPONSE_HEADER_TIMEOUT_SEC"

	// ResponseHeaderTimeoutFlagName is the top-level CLI spelling
	// (`--response-header-timeout 300`).
	ResponseHeaderTimeoutFlagName = "response-header-timeout"

	// ResponseHeaderTimeoutDefaultSec is the built-in default: 120 seconds,
	// the value the transport carried before the knob existed. Generous on
	// purpose (prefill of a large prompt is slow and grows with size) and
	// UNCHANGED — a run that configures nothing gets byte-identical transport
	// behaviour to the hardcoded literal.
	ResponseHeaderTimeoutDefaultSec = 120
)

// ResponseHeaderTimeoutRowSummary is the catalog help line for the knob. Built
// from the constants above so the catalog, the refusal and CONFIG.md cannot
// drift apart (Rule 1b/14).
var ResponseHeaderTimeoutRowSummary = "Timeout in seconds for the HTTP transport's response-header " +
	"wait (the FIRST BYTE of a model response): a slow-prefill / local upstream whose first byte comes " +
	"later than this is aborted and the WHOLE request retried (deepseek retry 3×). Default " +
	strconv.Itoa(ResponseHeaderTimeoutDefaultSec) + "; 0 = no limit. Three channels: --" +
	ResponseHeaderTimeoutFlagName + " > " + ResponseHeaderTimeoutEnv + " > settings " +
	ResponseHeaderTimeoutSettingsKey

// responseHeaderTimeoutShapeClaim is the value shape the hoist refusal and the
// resolvers quote (Rule 13: one spelling).
const responseHeaderTimeoutShapeClaim = "a non-negative whole number of seconds"

// responseHeaderTimeoutCeiling refuses an absurd value EARLY, with its own
// reason: 24 h of waiting for a response header is not a timeout — a number
// past this cannot be what the operator meant (and an int that big in a
// seconds value would overflow the duration arithmetic the transport does).
const responseHeaderTimeoutCeiling = 86400

// parseResponseHeaderTimeout is the ONE parser for this knob's value across
// every channel (flag, env, settings). It returns the value (0 = no limit) and
// a non-nil error naming the shape when the token is unusable.
func parseResponseHeaderTimeout(raw string) (int, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return 0, fmt.Errorf("want %s", responseHeaderTimeoutShapeClaim)
	}
	for _, r := range v {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("want %s", responseHeaderTimeoutShapeClaim)
		}
	}
	n, err := strconv.Atoi(v)
	if err != nil || n > responseHeaderTimeoutCeiling {
		return 0, fmt.Errorf("want %s no larger than %d (24h)", responseHeaderTimeoutShapeClaim, responseHeaderTimeoutCeiling)
	}
	return n, nil
}

// ResolveResponseHeaderTimeout resolves the timeout in seconds and the channel
// that decided it: env (the flag is published into it) > settings > default.
// Rule 2: ONE resolver.
//
// A malformed env value is reported on stderr and the next channel decides; a
// malformed settings value is reported the same way and the default answers.
// A valid 0 is RETURNED as 0 (no limit) — it is a declaration, not "unset".
func ResolveResponseHeaderTimeout() (int, string) {
	if raw := strings.TrimSpace(os.Getenv(ResponseHeaderTimeoutEnv)); raw != "" {
		n, err := parseResponseHeaderTimeout(raw)
		if err == nil {
			return n, ResponseHeaderTimeoutEnv
		}
		fmt.Fprintf(os.Stderr, "config: %s=%q is not usable (%v) — ignored; the next channel decides\n",
			ResponseHeaderTimeoutEnv, raw, err)
	}
	path := ResolveSettingsPath()
	cfg, err := FromSettingsFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %s unreadable (%v) — %s resolves to its built-in default %d\n",
			path, err, ResponseHeaderTimeoutSettingsKey, ResponseHeaderTimeoutDefaultSec)
		return ResponseHeaderTimeoutDefaultSec, "default"
	}
	if cfg != nil && cfg.ResponseHeaderTimeoutSec != nil {
		n, perr := parseResponseHeaderTimeout(strconv.Itoa(*cfg.ResponseHeaderTimeoutSec))
		if perr == nil {
			return n, ResponseHeaderTimeoutSettingsKey
		}
		fmt.Fprintf(os.Stderr, "config: %s=%d is not usable (%v) — ignored; the built-in default %d answers\n",
			ResponseHeaderTimeoutSettingsKey, *cfg.ResponseHeaderTimeoutSec, perr, ResponseHeaderTimeoutDefaultSec)
	}
	return ResponseHeaderTimeoutDefaultSec, "default"
}

// ParseResponseHeaderTimeoutFlag parses the value given to
// `--response-header-timeout`: the SAME shape the env and settings channels
// use (Rule 2 — one parser, one refusal).
func ParseResponseHeaderTimeoutFlag(raw string) (int, error) {
	n, err := parseResponseHeaderTimeout(raw)
	if err != nil {
		return 0, fmt.Errorf("--%s %q is not usable: %w", ResponseHeaderTimeoutFlagName, raw, err)
	}
	return n, nil
}
