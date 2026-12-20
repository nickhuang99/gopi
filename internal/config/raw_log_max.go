package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/nickhuang99/gopi/internal/scratch"
)

// raw_log_max_bytes — the single-file SIZE CAP of a session's raw HTTP log
// (one knob, three channels, one resolution).
//
// WHY IT EXISTS. A session's `*.raw.log` is appended for the whole life of the
// run and was bounded by NOTHING in process: the measured population on the
// operator's host ran to p50 48 MiB / p90 116 MiB / max 1516 MiB per file, and
// on a small disk (the 25 GB searchbox volume) one runaway run fills the
// partition with its wire log. The only bound that existed was the OFFLINE
// rewrite (`gopi session gc --trim-raw-log`), which is a verb somebody has to
// run — it never fires while the file is growing.
//
// WHAT THIS KNOB DRIVES. When the live raw log reaches this many bytes the
// WRITER rotates it: the current segment is renamed aside (`<name>.raw.log.1`,
// one previous segment is kept, older ones are dropped and the rotation is
// announced on stderr) and a fresh segment is opened at the SAME path — so the
// session's recorded raw-log path, `gopi session raw <id>` and the checkpoint
// scan all keep reading the NEWEST segment, and the torn-tail recovery still
// sees a whole framed file.
//
// 0 means UNLIMITED (rotation disabled) — an operator's explicit decision, not
// a silent default. The built-in default is the cap the offline trim already
// uses (scratch.SessionsRawLogCapBytes, 64 MiB), referenced rather than
// re-typed (Rules 13/14).
//
// CHANNELS, highest first:
//
//	rank 1  CLI flag `--raw-log-max-bytes SIZE`  (hoisted into the env before
//	                                             the subcommand chain)
//	rank 2  env  GOPI_RAW_LOG_MAX_BYTES=SIZE
//	rank 3  settings.json "raw_log_max_bytes": SIZE
//	rank 4  the built-in default (RawLogMaxBytesDefault)
//
// SIZE is a byte count, or a number with a unit: 512, 128KiB, 64MiB, 1GiB
// (case-insensitive; KiB/MiB/GiB and KB/MB/GB and K/M/G are accepted, binary
// multiples).
//
// Rule 15 discipline: a value that cannot be parsed is REPORTED on stderr and
// the NEXT channel decides — never silently read as unset, because "the
// operator asked for a bound I did not understand" and "nobody asked" must not
// look alike.

// RawLogMaxBytesSettingsKey is the settings.json key of the knob.
const RawLogMaxBytesSettingsKey = "raw_log_max_bytes"

// RawLogMaxBytesEnv is the env override — and the ONE representation the CLI
// flag is published as (Rule 2).
const RawLogMaxBytesEnv = "GOPI_RAW_LOG_MAX_BYTES"

// RawLogMaxBytesFlagName is the CLI spelling (`--raw-log-max-bytes 64MiB`),
// bare for the reason every other knob's name is.
const RawLogMaxBytesFlagName = "raw-log-max-bytes"

// rawLogMaxBytesUnits are the accepted unit suffixes. Binary multiples, the
// same arithmetic the session-gc size flag uses.
var rawLogMaxBytesUnits = []struct {
	suffix string
	mult   int64
}{
	{"kib", 1 << 10}, {"mib", 1 << 20}, {"gib", 1 << 30},
	{"kb", 1 << 10}, {"mb", 1 << 20}, {"gb", 1 << 30},
	{"k", 1 << 10}, {"m", 1 << 20}, {"g", 1 << 30},
}

// RawLogMaxBytesSourceDefault is the source label when no channel declared a
// value.
const RawLogMaxBytesSourceDefault = "default"

// RawLogMaxBytesState is the RESOLVED cap plus the channel that decided it.
type RawLogMaxBytesState struct {
	Bytes  int64
	Source string
}

// RawLogMaxBytesDefault is the built-in cap: the offline trim's own default,
// referenced instead of mirrored (Rules 13/14).
func RawLogMaxBytesDefault() int64 { return scratch.SessionsRawLogCapBytes }

// RawLogMaxBytesRowSummary is the one-line summary the help pages render for
// this knob (Rule 13), rendered from the named default.
var RawLogMaxBytesRowSummary = "Single-file size cap of a session raw HTTP log: when the live log " +
	"reaches it the writer rotates to a fresh segment at the same path (one previous " +
	"segment kept). Default " + strconv.FormatInt(RawLogMaxBytesDefault()/(1<<20), 10) +
	"MiB; 0 = unlimited; accepts 512 / 128KiB / 64MiB / 1GiB"

// RawLogMaxBytes resolves the raw-log cap through the ONE resolution below
// (Rule 2): flag > env > settings > default.
func RawLogMaxBytes() RawLogMaxBytesState {
	return resolveRawLogMaxBytes()
}

// PublishRawLogMaxBytesFlag writes the flag's value into the knob's ONE env
// representation (Rule 2/13/14) — the hoist and the flag parser write the same
// variable and neither re-types its name.
func PublishRawLogMaxBytesFlag(value string) {
	os.Setenv(RawLogMaxBytesEnv, value)
}

// resolveRawLogMaxBytes is the ONE resolution (Rule 2): every channel, and
// WHICH one decided; a declaration it could not understand is reported on
// stderr and the next channel decides (Rule 15).
func resolveRawLogMaxBytes() RawLogMaxBytesState {
	if raw := strings.TrimSpace(os.Getenv(RawLogMaxBytesEnv)); raw != "" {
		if n, ok := ParseRawLogMaxBytes(raw); ok {
			return RawLogMaxBytesState{Bytes: n, Source: RawLogMaxBytesEnv}
		}
		reportRawLogMaxBytesRefusal(RawLogMaxBytesEnv, raw)
	}
	cfg, err := FromSettingsFile(ResolveSettingsPath())
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %s unreadable (%v) — %s resolves to the built-in default\n",
			ResolveSettingsPath(), err, RawLogMaxBytesSettingsKey)
		return rawLogMaxBytesDefaultValue()
	}
	if cfg == nil {
		return rawLogMaxBytesDefaultValue()
	}
	raw := strings.TrimSpace(cfg.RawLogMaxBytes)
	if raw == "" {
		return rawLogMaxBytesDefaultValue()
	}
	if n, ok := ParseRawLogMaxBytes(raw); ok {
		return RawLogMaxBytesState{Bytes: n, Source: RawLogMaxBytesSettingsKey}
	}
	reportRawLogMaxBytesRefusal(RawLogMaxBytesSettingsKey, raw)
	return rawLogMaxBytesDefaultValue()
}

// reportRawLogMaxBytesRefusal is the ONE refusal sentence every channel prints
// (Rule 15): it names the channel, the value, the shape — and says the next
// channel decides, because a refusal here is never fatal.
func reportRawLogMaxBytesRefusal(channel, raw string) {
	fmt.Fprintf(os.Stderr, "config: %s=%q is not a raw-log size (%s) — the next channel decides\n",
		channel, raw, rawLogMaxBytesShapeClaim)
}

// rawLogMaxBytesDefaultValue is the last channel: the built-in default.
func rawLogMaxBytesDefaultValue() RawLogMaxBytesState {
	return RawLogMaxBytesState{Bytes: RawLogMaxBytesDefault(), Source: RawLogMaxBytesSourceDefault}
}

// rawLogMaxBytesShapeClaim is the value shape the hoist refusal and the
// `--help-env` prose print for this knob.
const rawLogMaxBytesShapeClaim = "a byte count with an optional unit (512, 128KiB, 64MiB, 1GiB)"

// ParseRawLogMaxBytes parses the knob's value shape on every channel: a
// non-negative byte count, optionally with a unit suffix (KiB/MiB/GiB, KB/MB/GB,
// K/M/G; case-insensitive, binary multiples). It is the ONE validator, so the
// CLI, the env var, the settings key and the built-in default cannot drift into
// four opinions of what a cap is (Rule 2/14). 0 is valid and means UNLIMITED.
func ParseRawLogMaxBytes(raw string) (int64, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0, false
	}
	mult := int64(1)
	for _, u := range rawLogMaxBytesUnits {
		if strings.HasSuffix(s, u.suffix) {
			mult = u.mult
			s = strings.TrimSpace(strings.TrimSuffix(s, u.suffix))
			break
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0, false
	}
	// Reject a product that overflows int64: a wrapped negative cap would read
	// as "unlimited" or as a nonsense bound.
	if n > 0 && mult > 0 && n > (1<<63-1)/mult {
		return 0, false
	}
	return n * mult, true
}
