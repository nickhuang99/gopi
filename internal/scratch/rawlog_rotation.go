package scratch

import (
	"fmt"
	"strings"
)

// rawlog_rotation.go — the NAMING of a rotated raw-log segment.
//
// A raw log that reaches the configured size cap (config.RawLogMaxBytes, the
// `raw_log_max_bytes` knob) is ROTATED by the writer: the current segment is
// renamed aside and a fresh segment opens at the SAME path, so the session's
// recorded raw-log path, `gopi session raw <id>` and the checkpoint scan keep
// resolving the NEWEST segment.
//
// The rotated segment's name keeps the declared raw-log suffix
// (SessionRawLogFileSuffix) so the ONE namespace every sweeper and reader asks
// (`strings.HasSuffix(name, SessionRawLogFileSuffix)`) still sees it: the
// declared `session-raw` tree can age it out, `gopi session gc --trim-raw-log`
// can bound it, and nothing treats a rotated segment as unknown litter.
//
//	<path-without-suffix>.<index><SessionRawLogFileSuffix>
//	e.g. 4411022b-….raw.log  →  4411022b-….1.raw.log
//
// ONE writer of this name (the raw logger) and ONE definition of it here
// (Rules 13/14: the writer and any reader that counts segments resolve the same
// spelling, never a literal).

// RawLogRotatedIndexFormat is the infix that carries the segment number between
// the base name and the declared suffix. It lives beside
// RotatedRawLogPath because it is the same spelling.
const RawLogRotatedIndexFormat = "%s.%d%s"

// RotatedRawLogPath returns the rotated-segment path for a raw log at path:
// the base name (the declared suffix removed) + "." + index + the declared
// suffix. index is 1-based; 1 names the segment immediately preceding the
// current one.
func RotatedRawLogPath(path string, index int) string {
	// TWO declared suffixes name a raw log: the co-located session raw log
	// (SessionRawLogFileSuffix, ".raw.log") and the legacy flat one
	// (RawLogFileSuffix, ".log"). The longer suffix is tried first so
	// "<uuid>.raw.log" never degrades to "<uuid>.raw.1.log".
	if strings.HasSuffix(path, SessionRawLogFileSuffix) {
		base := strings.TrimSuffix(path, SessionRawLogFileSuffix)
		return fmt.Sprintf(RawLogRotatedIndexFormat, base, index, SessionRawLogFileSuffix)
	}
	if strings.HasSuffix(path, RawLogFileSuffix) {
		base := strings.TrimSuffix(path, RawLogFileSuffix)
		return fmt.Sprintf(RawLogRotatedIndexFormat, base, index, RawLogFileSuffix)
	}
	return fmt.Sprintf(RawLogRotatedIndexFormat, path, index, SessionRawLogFileSuffix)
}
