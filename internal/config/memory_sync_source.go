package config

// memory_sync_source.go — the SOURCE-TAG FILTER of a memory-asset sync
// (epic: memory sync --source knob).
//
// WHAT IT FILTERS. `gopi memory sync` exports this node's local knowledge rows
// (SyncExport — every non-node:* row by default: brew + hermes-import +
// empty-source early-dev rows). An explicit source tag narrows the export to
// rows carrying that one tag (e.g. `brew`), so an operator moving one layer of
// the knowledge base is not forced to ship the whole store.
//
// WHY IT IS A KNOB (PROJECT.md Rule 2's three channels, ONE reader):
//
//	rank 1  CLI flag `gopi memory sync --source TAG` (publishes into the env var
//	                                                — the --max-rows/--timeout shape)
//	rank 2  env  GOPI_MEMORY_SYNC_SOURCE=TAG
//	rank 3  settings.json "memory_sync_source": "TAG"
//	rank 4  the built-in default "" (NO source filter — the wide gate)
//
// Rule 15 discipline: a value that is empty on a channel that stated it, or a
// value carrying a comma, is an ERROR — the tag is ONE source token (a comma
// list would be read as a single literal tag that matches no row, which is the
// silent-empty shape this refusal exists to prevent). The empty default is not
// a "declared empty": absent channels fall through to it, a malformed one does
// not.

import (
	"fmt"
	"os"
	"strings"
)

// MemorySyncSourceSettingsKey is the settings.json key of the source filter.
const MemorySyncSourceSettingsKey = "memory_sync_source"

// MemorySyncSourceEnv is the environment channel of the same filter. Read in
// exactly ONE place — ResolveMemorySyncSource (Rule 2).
const MemorySyncSourceEnv = "GOPI_MEMORY_SYNC_SOURCE"

// MemorySyncSourceFlagName is the CLI spelling (`gopi memory sync --source TAG`),
// bare (no dashes) for the reason every other subcommand flag's name is.
const MemorySyncSourceFlagName = "source"

// MemorySyncSourceDefault is the built-in default: NO source filter — every
// local non-node row travels (the wide gate the asset channel has always had).
const MemorySyncSourceDefault = ""

// ParseMemorySyncSource is the ONE validator for the knob's value on every
// channel: a trimmed non-empty tag carrying no comma. It is the same predicate
// the env var, the settings key and the CLI flag call, so the three channels
// cannot drift into three opinions of what a usable source tag is (Rule 2/14).
func ParseMemorySyncSource(raw string) (string, error) {
	tag := strings.TrimSpace(raw)
	if tag == "" {
		return "", fmt.Errorf("must be a non-empty source tag")
	}
	if strings.Contains(tag, ",") {
		return "", fmt.Errorf("must be ONE source tag (got %q — a comma list would be matched as one literal tag and ship nothing)", tag)
	}
	return tag, nil
}

// ResolveMemorySyncSource answers the source-tag filter through the ONE
// resolution: env (which the CLI flag publishes into) > settings.json > the
// built-in default "". An unusable value on a channel that STATED one is an
// error, never a silent fall-through (Rule 15).
func ResolveMemorySyncSource() (string, error) {
	if raw := strings.TrimSpace(os.Getenv(MemorySyncSourceEnv)); raw != "" {
		tag, err := ParseMemorySyncSource(raw)
		if err != nil {
			return "", fmt.Errorf("config: %s=%q: %w", MemorySyncSourceEnv, raw, err)
		}
		return tag, nil
	}
	cfg, err := FromSettingsFile(ResolveSettingsPath())
	if err != nil {
		return "", fmt.Errorf("config: %s: %w", MemorySyncSourceSettingsKey, err)
	}
	if cfg != nil && strings.TrimSpace(cfg.MemorySyncSource) != "" {
		raw := strings.TrimSpace(cfg.MemorySyncSource)
		tag, err := ParseMemorySyncSource(raw)
		if err != nil {
			return "", fmt.Errorf("config: %s=%q: %w", MemorySyncSourceSettingsKey, raw, err)
		}
		return tag, nil
	}
	return MemorySyncSourceDefault, nil
}

// ParseMemorySyncSourceFlag parses the CLI flag's value with the SAME
// predicate the env channel uses, so `--source a,b` and
// `GOPI_MEMORY_SYNC_SOURCE=a,b` are ONE refusal, not two.
func ParseMemorySyncSourceFlag(raw string) (string, error) {
	tag, err := ParseMemorySyncSource(raw)
	if err != nil {
		return "", fmt.Errorf("--%s %q: %w", MemorySyncSourceFlagName, raw, err)
	}
	return tag, nil
}
