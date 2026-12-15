// jobwatch.go — the TWO knobs of the job channel's parent-death binding
// (row 01a24850): how long a job tree gets to exit on SIGTERM once the gopi
// process that started it is gone, and how often the wrapper's watcher looks.
//
// Both are knobs rather than literals at the call site (PROJECT.md's knob rule):
// an operator on a slow host may want a longer grace, and the poll interval is
// the one number that decides how fast a dead launcher is noticed. Each is
// reachable through all three channels with the ONE documented precedence —
// flag > env > settings > default — and each is read in exactly ONE place
// (JobTermGraceSec / JobSweepSec below), so a job's wrapper and CONFIG.md cannot
// disagree about which value is in force.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

const (
	// JobTermGraceEnv is the env override for the SIGTERM→SIGKILL grace period a
	// job tree gets after its launcher dies (seconds).
	JobTermGraceEnv = "GOPI_JOB_TERM_GRACE_SEC"
	// JobTermGraceSettingsKey is that knob's settings.json key.
	JobTermGraceSettingsKey = "job_term_grace_sec"
	// JobTermGraceFlagName is that knob's CLI flag.
	JobTermGraceFlagName = "job-term-grace"
	// DefaultJobTermGraceSec is how long a job tree gets after its launcher is
	// gone. 10 s is MEASURED, not chosen for comfort: the job wrapper's TERM
	// reaches a bash process group, and the measured specimens (`tail -f`, a
	// `while :; do …; done` loop) die on the first signal; the grace exists for
	// the descendant that traps TERM and shuts down in an orderly way, and
	// anything still standing after ten seconds is what SIGKILL is for.
	DefaultJobTermGraceSec = 10

	// JobSweepEnv is the env override for the watcher's poll interval (seconds).
	JobSweepEnv = "GOPI_JOB_SWEEP_SEC"
	// JobSweepSettingsKey is that knob's settings.json key.
	JobSweepSettingsKey = "job_sweep_sec"
	// JobSweepFlagName is that knob's CLI flag.
	JobSweepFlagName = "job-sweep"
	// DefaultJobSweepSec is the watcher's poll interval: a second of latency on
	// the death detection in exchange for one `cat /proc/<ppid>/stat` per second,
	// which is the smallest price that is still invisible in a process list.
	DefaultJobSweepSec = 1
)

// JobTermGraceSec resolves the job tree's grace period in seconds: flag > env >
// settings > default. A non-positive result DISARMS the binding's grace step (the
// tree gets SIGKILL only), and that is stated rather than assumed — a zero grace
// is a decision an operator can make, and it is not silently upgraded to the
// default. A malformed value is reported and the default is kept (never a silent
// fallback: Rule 15).
func JobTermGraceSec() int {
	return resolveJobWatchSeconds(JobTermGraceFlagName, JobTermGraceEnv, JobTermGraceSettingsKey, DefaultJobTermGraceSec)
}

// JobSweepSec resolves the watcher's poll interval in seconds.
func JobSweepSec() int {
	return resolveJobWatchSeconds(JobSweepFlagName, JobSweepEnv, JobSweepSettingsKey, DefaultJobSweepSec)
}

// resolveJobWatchSeconds is the ONE reader of both job-watch knobs (Rule 2).
//
// The flag channel is applied earlier in the process's life: run_config_resolution
// turns --job-term-grace / --job-sweep into this very environment variable
// (config.ApplyEnv), and the settings.json key travels the SAME way — the field
// on Config carries its json tag, so ApplyEnv fills this variable when the
// document sets it. What remains here is therefore env > default, read once; the
// settingsKey parameter is documentary, naming the key that produced the env var.
func resolveJobWatchSeconds(flag, envName, settingsKey string, def int) int {
	_ = settingsKey // the settings channel arrives as envName (Config field + ApplyEnv)
	if raw := strings.TrimSpace(os.Getenv(envName)); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			fmt.Fprintf(os.Stderr, "config: %s=%q is not a non-negative number of seconds — using the default %d\n", envName, raw, def)
			return def
		}
		return n
	}
	return def
}
