package config

// credential_readiness.go — IS A CREDENTIAL ACTUALLY USABLE, and the ONE answer
// two very different callers need.
//
// WHY THIS FILE EXISTS (the defect it closes, 2026-11-24). `gopi config setup`
// created a settings.json holding `{}` and then printed "the profile is
// run-ready". `run-ready` was decided by counting PATHS (`created`), and a
// missing key is not a path: the very next command — `gopi chat --once` — exited
// 1 with `ANTHROPIC_AUTH_TOKEN not set`. The claim was falsifiable and the same
// profile falsified it. Path existence answers "is the file there"; readiness
// answers "will the model client start", and those are different questions.
//
// The second half of the same defect: with a settings.json copied from an
// example, `api_key` held the PLACEHOLDER `PUT-YOUR-OWN-DEEPSEEK-KEY-HERE`, and
// the client sent it to the API — a real HTTP 401 whose tail is `****HERE`, i.e.
// the server received the placeholder. A placeholder is not a credential, and a
// program that has a documented example must be able to tell its own example
// from a secret.
//
// THE LADDER IS STATED ONCE HERE and the client asks it (deepseek's
// ResolveClaudeAPIKey runs every rung through CredentialValueIsPlaceholder, and
// its env names come from the constants below), so a readiness verdict and the
// client's own decision cannot disagree — a report that says "run-ready" about a
// key the client will refuse is exactly the lie this file exists to make
// impossible.

import (
	"fmt"
	"os"
	"strings"
)

// The credential's environment names, named once (Rule 1b/13). The settings
// catalog's rows for these two vars reference them, and so do the client's
// resolution ladder and the readiness probe below.
const (
	// APIKeyEnv is the primary credential variable (Claude-compatible spelling).
	APIKeyEnv = "ANTHROPIC_AUTH_TOKEN"
	// APIKeyFallbackEnv is the fallback: the same DeepSeek key under its own
	// vendor's name.
	APIKeyFallbackEnv = "DEEPSEEK_API_KEY"
)

// CredentialPlaceholderMarkers are the shapes a DOCUMENTED EXAMPLE takes. A value
// containing one of them is a placeholder, never a credential.
//
// The list is deliberately small and adjudicated rather than a heuristic: a real
// DeepSeek key carries none of these substrings, and a false positive here would
// refuse to start on a working configuration — a much worse failure than the one
// this closes. Matching is case-insensitive because an operator editing by hand
// is not consistent about it.
var CredentialPlaceholderMarkers = []string{
	"PUT-YOUR-OWN",  // the shape this repo's docs and example used: PUT-YOUR-OWN-DEEPSEEK-KEY-HERE
	"YOUR-API-KEY",  // the most common shape in third-party guides
	"YOUR-KEY-HERE", // the same, spelled for a key rather than an api key
	"REPLACE-ME",    // both spellings: an operator writing a TODO may use either
	"REPLACE_ME",
	"CHANGEME",
	"CHANGE-ME",
	"INSERT-YOUR",
	"PASTE-YOUR",
}

// CredentialPlaceholderAngleBrackets is the OTHER documented-example shape: a
// value wrapped in angle brackets (`<your-api-key>`, `<doubao-api-key>`). Rule 39
// already forbids a documented example being a credential; this is the runtime
// half of the same rule.
const (
	credentialPlaceholderOpenBracket  = "<"
	credentialPlaceholderCloseBracket = ">"
)

// CredentialValueIsPlaceholder reports whether a credential value is a
// documented EXAMPLE rather than a secret, and which marker gave it away (the
// reason, so the refusal can name it — Rule 15).
//
// An EMPTY value is not a placeholder: it means "unset" (Rule 15a), and the
// caller's own ladder reports that as a missing key with its own sentence. The
// two facts stay distinct because their remedies differ — one is "run the
// command that sets a key", the other is "replace the example you copied".
func CredentialValueIsPlaceholder(value string) (bool, string) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return false, ""
	}
	upper := strings.ToUpper(trimmed)
	// THE BRACKET SHAPE IS CHECKED FIRST so the marker reported is the whole
	// example (`<your-api-key>`) rather than the `YOUR-API-KEY` substring inside
	// it — the refusal quotes this marker back to the operator, and quoting the
	// inner fragment of a value the reader is looking at reads like a different
	// problem.
	if strings.HasPrefix(trimmed, credentialPlaceholderOpenBracket) &&
		strings.HasSuffix(trimmed, credentialPlaceholderCloseBracket) {
		return true, trimmed
	}
	for _, marker := range CredentialPlaceholderMarkers {
		if strings.Contains(upper, marker) {
			return true, marker
		}
	}
	return false, ""
}

// CredentialStatus is the readiness probe's answer: whether a USABLE credential
// is resolvable, where it came from, and — when it is not usable — the sentence a
// report prints instead of "run-ready".
//
// Source names the channel that decided it (an env var name, or the settings
// path), so a reader can act on the verdict without a second question.
type CredentialStatus struct {
	// Usable is true only when a NON-PLACEHOLDER value is resolvable.
	Usable bool
	// Source is the env variable name or the settings path the value came from
	// (empty when nothing was found).
	Source string
	// Placeholder is true when a value WAS found but is a documented example.
	Placeholder bool
	// Problem states what is missing or wrong, with the exact value's origin.
	// Empty exactly when Usable is true.
	Problem string
}

// ResolveCredentialReadiness answers the question `gopi config setup` must ask
// before it says "run-ready": would the model client start?
//
// The rungs are the client's own (deepseek's ResolveClaudeAPIKey), in the same
// order: ANTHROPIC_AUTH_TOKEN > DEEPSEEK_API_KEY > the settings document's
// api_key. A placeholder found on an EARLIER rung does not silently fall through
// to a later one — it is reported, because that is the value the client would
// have used and the operator needs to know which file to fix.
//
// settingsPath may be empty (no settings document to consult): the probe then
// reports on the environment alone.
func ResolveCredentialReadiness(settingsPath string) CredentialStatus {
	envRungs := []string{APIKeyEnv, APIKeyFallbackEnv}
	var unset []string
	for _, name := range envRungs {
		value := strings.TrimSpace(os.Getenv(name))
		if value == "" {
			unset = append(unset, name)
			continue
		}
		if placeholder, marker := CredentialValueIsPlaceholder(value); placeholder {
			return CredentialStatus{
				Source:      name,
				Placeholder: true,
				Problem: fmt.Sprintf(
					"%s is set to a PLACEHOLDER (%s), not a credential — gopi refuses it rather than sending it to the API",
					name, marker),
			}
		}
		return CredentialStatus{Usable: true, Source: name}
	}

	document := settingsPath
	if document == "" {
		document = DefaultSettingsPath()
	}
	if document == "" {
		return CredentialStatus{Problem: fmt.Sprintf(
			"%s and %s are unset and there is no settings document to consult",
			APIKeyEnv, APIKeyFallbackEnv)}
	}

	cfg, err := FromSettingsFile(document)
	if err != nil {
		return CredentialStatus{Source: document, Problem: fmt.Sprintf(
			"%s and %s are unset and %s cannot be read: %v",
			APIKeyEnv, APIKeyFallbackEnv, document, err)}
	}
	if key := strings.TrimSpace(cfg.APIKey); key != "" {
		if placeholder, marker := CredentialValueIsPlaceholder(key); placeholder {
			return CredentialStatus{
				Source:      document,
				Placeholder: true,
				Problem: fmt.Sprintf(
					"%s in %s is a PLACEHOLDER (%s), not a credential — gopi refuses it rather than sending it to the API",
					APIKeySettingsKey, document, marker),
			}
		}
		return CredentialStatus{Usable: true, Source: document}
	}

	return CredentialStatus{Problem: fmt.Sprintf(
		"%s is unset, %s is unset, and %s carries no %s value",
		APIKeyEnv, APIKeyFallbackEnv, document, APIKeySettingsKey)}
}

// CredentialReadySentence is the claim a provisioning report may make when — and
// only when — the probe found a usable credential. It names the CHANNEL, because
// "run-ready" with no source leaves the operator unable to tell which of three
// places is carrying the key.
//
// It is the WHOLE sentence (including the claim) rather than a tail: the caller
// prints it verbatim, so the claim and its evidence cannot be assembled from two
// fragments that drift (the first version concatenated `the profile is run-ready
// — ` with a sentence that said it again, measured 2026-11-24).
func CredentialReadySentence(status CredentialStatus) string {
	return fmt.Sprintf("the profile is run-ready (API key from %s)", status.Source)
}

// CredentialNotReadySentence states the verdict honestly and names the NEXT
// action, so a refusal is never a dead end (Rule 15).
//
// nextCommand is passed in rather than spelled here: the caller owns the CLI's
// own verb names, and this file must not learn them (a second spelling of a verb
// is a Rule 1b defect, and cmd/agent already owns the constants).
func CredentialNotReadySentence(status CredentialStatus, nextCommand string) string {
	return fmt.Sprintf("provisioned, but NOT run-ready — %s\nnext: %s", status.Problem, nextCommand)
}

// SettingsCommentKeyPrefix is the prefix that marks a settings key as a
// HUMAN NOTE rather than a knob. JSON has no comment syntax, so a document that
// explains itself (the template `gopi config setup` seeds, or a hand-written
// profile) has to carry its teaching as a key — and a reporter that renders such
// a key as "(unrecognized key — … so it is IGNORED)" is telling the operator that
// gopi's OWN document is a typo.
//
// The prefix is deliberately one spelling, and one carried in a constant: the
// seed that writes it (cmd/agent's setup template), the reporter that skips it
// (`gopi config show`) and the tests all reference this value (Rule 1b/13).
//
// It is NOT a licence to hide an unmodelled key: only a key that OPENS with the
// prefix is a comment, so a real typo (`apy_key`) is still reported as IGNORED.
const SettingsCommentKeyPrefix = "_comment"

// IsSettingsCommentKey reports whether a settings key is a documented example's
// own annotation rather than a configuration knob. Callers ask this before they
// either report the key as unmodelled or count it as a configuration row.
func IsSettingsCommentKey(key string) bool {
	return key == SettingsCommentKeyPrefix
}
