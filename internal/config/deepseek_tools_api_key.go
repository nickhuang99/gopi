package config

import (
	"fmt"
	"os"
	"strings"
)

// deepseek_tools_api_key — the credential of the DeepSeek OFFICIAL tools API
// (`/v1/tools/search`, `/v1/tools/fetch`), as a knob of its own (three
// channels, one resolution) — never shared with the LLM client's ladder.
//
// WHY IT EXISTS (the measured 401 on searchbox, 2026-12-22): the settings
// document's `api_key` is the credential of whatever LLM endpoint `base_url`
// names. On searchbox that endpoint is a relay (tokenhub.tencentmaas.com), so
// `api_key` is the relay's key — sending it to api.deepseek.com is rejected
// with 401. The LLM client's env ladder (ANTHROPIC_AUTH_TOKEN / DEEPSEEK_API_KEY)
// belongs to the same relay service and must NEVER be the tools API's fallback.
// This knob is the tools API's OWN channel; `internal/tools`'s
// resolveToolsAPIKey reads it (and only it, plus settings `api_key` when the
// endpoint is a DeepSeek official host).
//
// CHANNELS, highest first:
//
//	rank 1  CLI flag `--deepseek-tools-api-key KEY` (hoisted into the env
//	                                             before the subcommand chain)
//	rank 2  env  GOPI_DEEPSEEK_TOOLS_API_KEY=...
//	rank 3  settings.json "deepseek_tools_api_key": "..."
//	rank 4  no built-in value (empty means "not declared")
//
// The settings value is deliberately NOT republished into the process
// environment by ApplyEnv (the DoubaoAPIKeyNotPublishedClaim reasoning): the
// environment is inherited by every child gopi spawns, so a credential stays on
// the narrowest channel — the env rung is the operator's own export and the
// hoisted flag, and this resolver reads the settings key directly.

// DeepSeekToolsAPIKeySettingsKey is the settings.json key of the knob.
const DeepSeekToolsAPIKeySettingsKey = "deepseek_tools_api_key"

// DeepSeekToolsAPIKeyEnv is the env override — and the ONE representation the
// CLI flag is published as.
const DeepSeekToolsAPIKeyEnv = "GOPI_DEEPSEEK_TOOLS_API_KEY"

// DeepSeekToolsAPIKeyFlagName is the CLI spelling (`--deepseek-tools-api-key K`).
const DeepSeekToolsAPIKeyFlagName = "deepseek-tools-api-key"

// DeepSeekToolsAPIKeySource* are the SOURCE labels the resolution reports
// (Rule 1b/13: one spelling).
const (
	DeepSeekToolsAPIKeySourceEnv      = "env " + DeepSeekToolsAPIKeyEnv
	DeepSeekToolsAPIKeySourceSettings = DeepSeekToolsAPIKeySettingsKey
	DeepSeekToolsAPIKeySourceDefault  = "default"
)

// DeepSeekToolsAPIKeyRowSummary is the one-line summary the catalog renders
// (and CONFIG.md echoes) for this knob.
var DeepSeekToolsAPIKeyRowSummary = "The DeepSeek OFFICIAL tools API (`/v1/tools/search`, `/v1/tools/fetch`) " +
	"OWN credential — three channels: --" + DeepSeekToolsAPIKeyFlagName + " > " + DeepSeekToolsAPIKeyEnv +
	" > settings `" + DeepSeekToolsAPIKeySettingsKey + "`. " +
	"NEVER falls back to the LLM client's ladder (ANTHROPIC_AUTH_TOKEN / DEEPSEEK_API_KEY): those belong to " +
	"whatever service `base_url` names. When unset, settings `api_key` is used ONLY if `base_url` is empty or a " +
	"DeepSeek official host; a relay `base_url` makes it a named refusal. A placeholder is refused. " +
	"Not republished into the environment from settings"

// PublishDeepSeekToolsAPIKeyFlag writes the flag's value into the knob's ONE
// env representation (Rule 2/13/14). The pre-verb hoist (BootstrapEnvFromArgs)
// and the agent-path flag application write the SAME variable.
func PublishDeepSeekToolsAPIKeyFlag(value string) {
	os.Setenv(DeepSeekToolsAPIKeyEnv, value)
}

// resolveDeepSeekToolsAPIKey is the ONE resolution of this knob (Rule 2):
// env (flag-hoisted or exported) > settings key > default "". The value is a
// credential, so it is never printed; an empty string means "not declared".
func resolveDeepSeekToolsAPIKey() (string, string) {
	if raw := strings.TrimSpace(os.Getenv(DeepSeekToolsAPIKeyEnv)); raw != "" {
		return raw, DeepSeekToolsAPIKeySourceEnv
	}
	cfg, err := FromSettingsFile(ResolveSettingsPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %s unreadable (%v) — %s resolves to the built-in default\n",
			ResolveSettingsPath(), err, DeepSeekToolsAPIKeySettingsKey)
		return "", DeepSeekToolsAPIKeySourceDefault
	}
	if cfg != nil && strings.TrimSpace(cfg.DeepSeekToolsAPIKey) != "" {
		return strings.TrimSpace(cfg.DeepSeekToolsAPIKey), DeepSeekToolsAPIKeySourceSettings
	}
	return "", DeepSeekToolsAPIKeySourceDefault
}

// DeepSeekToolsAPIKey resolves the tools API credential knob through the ONE
// resolution above: the value ("" when nothing declared) and the channel that
// decided it. The tools layer's resolveToolsAPIKey is the ONE consumer; it
// validates the value (placeholder refusal) and applies the official-host
// fallback to settings `api_key`.
func DeepSeekToolsAPIKey() (string, string) {
	return resolveDeepSeekToolsAPIKey()
}
