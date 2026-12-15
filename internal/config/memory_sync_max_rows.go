package config

// memory_sync_max_rows.go — the PER-SESSION ROW CAP of a memory-asset sync
// (epic: a capped sync session that can be re-run).
//
// THE FAILURE THIS ANSWERS (measured 2026-12-09, sager → hp):
//
//	$ gopi memory sync --peer hp --push
//	gopi memory sync: memsync assets: ssh hp: the asset session did not finish
//	  within 15m0s (bound elapsed; ssh stderr: "serve-assets: batch 492/902
//	  rows 15744/28842 (existing 0 new 15744)…")
//
// The leg was HEALTHY and 55% done when the absolute bound (default 900s, the
// knob `GOPI_MEMORY_SYNC_TIMEOUT_SEC` / `--timeout`) killed it. Raising the
// bound only moves the wall: the corpus is bigger than one session, and an
// operator who wants convergence has to be able to ship a BOUNDED amount per
// invocation and run it again — which is exactly what the import side already
// supports (insert-only, unique-only, one COMMIT per batch, so every committed
// batch survives a kill and a re-run resumes on the remainder).
//
// WHAT IT BOUNDS, precisely: the rows the OUTBOUND patch of ONE invocation
// carries (the initiator's `SyncPatch.Rows`). It therefore bounds BOTH the
// upload and the peer's apply work for that session — the two things the ssh
// bound competes with. It does NOT bound the peer's REPLY (that side is sized
// by the identity digest, and a --push run does not apply it anyway).
//
// WHY THE SAME RULE AS EVERY OTHER KNOB (Rule 2 of PROJECT.md): a value an
// operator may want to change is not a hardcoded literal. Three channels, ONE
// reader, here:
//
//	--max-rows N   (CLI flag; publishes into the env var — the --timeout shape)
//	  > GOPI_MEMORY_SYNC_MAX_ROWS (env)
//	  > settings.json "memory_sync_max_rows"
//	  > MemorySyncMaxRowsDefault (the named-constant default)
//
// The DEFAULT is not "off": unbounded is the shape that produced the report
// above. It is a value sized to be finitely re-runnable — see the constant's
// own comment for the measurement it was sized from.

import (
	"fmt"
	"os"
	"strings"
)

// MemorySyncMaxRowsSettingsKey is the settings.json key of the per-session row
// cap. Named (Rule 1/13/14) because the resolver, the refusal text and
// CONFIG.md's row all spell it.
const MemorySyncMaxRowsSettingsKey = "memory_sync_max_rows"

// MemorySyncMaxRowsEnv is the environment channel of the same cap. Read in
// exactly ONE place — ResolveMemorySyncMaxRows (Rule 2).
const MemorySyncMaxRowsEnv = "GOPI_MEMORY_SYNC_MAX_ROWS"

// MemorySyncMaxRowsDefault is the built-in default cap: how many knowledge
// rows ONE `gopi memory sync` session may ship.
//
// Sized from the measured failure. The killed session pushed 15744 rows inside
// its 900s bound — ≈17.5 rows/s end to end (export + ssh + the peer's
// MemoryStore apply + a 200ms inter-batch pause) — so the default has to sit
// comfortably BELOW what a healthy bound already carries, or the cap would
// never bite and the operator would meet the same wall again. 4000 rows is
// ≈4 minutes of that measured rate: a session that finishes well inside the
// default bound, prints how much of the corpus remains, and is re-runnable.
//
// It is a DEFAULT, not a policy: `--max-rows` (or the env/settings channel)
// raises it for a warm link and lowers it for a hostile one.
const MemorySyncMaxRowsDefault = 4000

// ResolveMemorySyncMaxRows answers the per-session row cap: the settings.json
// key, overridden by the env var. The CLI flag is not read here — it publishes
// into MemorySyncMaxRowsEnv (one reader, the --timeout precedent).
//
// A value below 1 is an ERROR, never a silent "unbounded" or a silent 1
// (Rule 15): an operator who typed 0 meant something this knob cannot express,
// and guessing which is how a "capped" run silently ships the whole corpus.
func ResolveMemorySyncMaxRows() (int, error) {
	raw := strings.TrimSpace(os.Getenv(MemorySyncMaxRowsEnv))
	from := MemorySyncMaxRowsEnv
	if raw == "" {
		cfg, err := FromSettingsFile(ResolveSettingsPath())
		if err != nil {
			return 0, fmt.Errorf("config: %s: %w", MemorySyncMaxRowsSettingsKey, err)
		}
		if cfg.MemorySyncMaxRows != 0 {
			return checkMemorySyncMaxRows(cfg.MemorySyncMaxRows, MemorySyncMaxRowsSettingsKey)
		}
		return MemorySyncMaxRowsDefault, nil
	}
	n, err := parseMemorySyncMaxRowsInt(raw)
	if err != nil {
		return 0, fmt.Errorf("config: %s=%q is not a number of rows", from, raw)
	}
	return checkMemorySyncMaxRows(n, from)
}

// parseMemorySyncMaxRowsInt is the ONE integer parser for this knob, so the
// env channel and the CLI flag reject the same shapes (a trailing unit, a
// decimal, a sign).
func parseMemorySyncMaxRowsInt(raw string) (int, error) {
	n := 0
	if raw == "" {
		return 0, fmt.Errorf("empty")
	}
	for _, r := range raw {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("not an integer")
		}
		n = n*10 + int(r-'0')
		if n > MemorySyncMaxRowsCeiling {
			return 0, fmt.Errorf("above the ceiling")
		}
	}
	return n, nil
}

// MemorySyncMaxRowsCeiling refuses an absurd cap EARLY, with its own sentence.
// It is not a data limit — it is the point past which the number cannot be
// what the operator meant (a corpus of this node is measured in tens of
// thousands of rows), and an int that big in a per-session cap would only ever
// express "I did not mean to use this knob".
const MemorySyncMaxRowsCeiling = 1_000_000

// checkMemorySyncMaxRows is the ONE validity predicate for both channels.
func checkMemorySyncMaxRows(n int, from string) (int, error) {
	if n < 1 {
		return 0, fmt.Errorf("config: %s=%d must be at least 1 row (omit the knob for the default %d; there is no 'unbounded' spelling — an unbounded session is what the measured failure was)",
			from, n, MemorySyncMaxRowsDefault)
	}
	return n, nil
}

// ParseMemorySyncMaxRowsFlag parses the CLI flag's value with the SAME
// predicate the env channel uses, so `--max-rows 0` and
// `GOPI_MEMORY_SYNC_MAX_ROWS=0` are one refusal, not two.
func ParseMemorySyncMaxRowsFlag(raw string) (int, error) {
	n, err := parseMemorySyncMaxRowsInt(strings.TrimSpace(raw))
	if err != nil {
		return 0, fmt.Errorf("--max-rows %q is not a positive number of rows", raw)
	}
	return checkMemorySyncMaxRows(n, "--max-rows")
}
