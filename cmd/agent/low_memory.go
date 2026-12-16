package main

import (
	"fmt"
	"os"
	"runtime/debug"
	"strconv"
	"strings"

	"github.com/nickhuang99/gopi/internal/config"
)

// low-memory runtime posture (opt-in; see internal/config/low_memory.go).
//
// This file owns the two env knobs the switch implies and the oom_score_adj
// protection; the rest of the mode is applied where the resource is touched
// (cjkseg, tokenizer, sqlite cache_size, prefetch default).
//
// DEFAULTS, AND WHY THEY ARE CONSTANTS (Rule 1/2):
//   - MemLimitEnv (GOPI_MEM_LIMIT) overrides the soft memory limit; unset under
//     low-memory means lowMemoryDefaultMemLimitBytes.
//   - GOGC is set to lowMemoryGOGCPercent under low-memory unless the operator
//     exported GOGC explicitly (an exported GOGC is an operator declaration and
//     is respected).
//   - The oom_score_adj protection is OFF by default (a separate knob, see
//     internal/config/oom_guard.go).
const (
	// MemLimitEnv overrides the runtime soft memory limit (bytes, or a suffix
	// K/M/G as Go accepts). Read ONLY in low-memory mode.
	MemLimitEnv = "GOPI_MEM_LIMIT"

	// lowMemoryDefaultMemLimitBytes is the soft memory limit applied when
	// low-memory is on and GOPI_MEM_LIMIT is unset: 96 MiB — comfortably above
	// the measured post-optimisation baseline (~30 MB for memory search) and far
	// below the 300 MB+ the optional subsystems added.
	lowMemoryDefaultMemLimitBytes = 96 << 20

	// lowMemoryGOGCPercent is the GC target under low-memory: collect more
	// eagerly so the heap does not balloon to 2x the live set (Go's default 100).
	lowMemoryGOGCPercent = 50
)

// applyLowMemoryRuntime applies the low-memory runtime limits (memory limit and
// GOGC). It returns true if low-memory is on (whether or not any limit was
// newly applied). When low-memory is OFF it does NOTHING — no SetMemoryLimit,
// no SetGCPercent call — so default behaviour is byte-identical.
func applyLowMemoryRuntime() bool {
	if !config.LowMemory() {
		return false
	}
	limit := int64(lowMemoryDefaultMemLimitBytes)
	if raw := strings.TrimSpace(os.Getenv(MemLimitEnv)); raw != "" {
		if n, ok := parseMemLimitBytes(raw); ok {
			limit = n
		} else {
			fmt.Fprintf(os.Stderr, "config: %s=%q is not a recognised memory size (e.g. 96MiB, 128M, 67108864) — using %d\n",
				MemLimitEnv, raw, lowMemoryDefaultMemLimitBytes)
		}
	}
	debug.SetMemoryLimit(limit)
	if _, set := os.LookupEnv("GOGC"); !set {
		debug.SetGCPercent(lowMemoryGOGCPercent)
	}
	return true
}

// parseMemLimitBytes parses a memory size accepted as a byte count or with a
// binary suffix (K/KiB, M/MiB, G/GiB, case-insensitive, optional trailing B).
func parseMemLimitBytes(raw string) (int64, bool) {
	s := strings.TrimSpace(raw)
	lower := strings.ToLower(s)
	mult := int64(1)
	for _, suf := range []struct {
		name string
		m    int64
	}{
		{"gib", 1 << 30}, {"gb", 1 << 30}, {"g", 1 << 30},
		{"mib", 1 << 20}, {"mb", 1 << 20}, {"m", 1 << 20},
		{"kib", 1 << 10}, {"kb", 1 << 10}, {"k", 1 << 10},
		{"b", 1},
	} {
		if strings.HasSuffix(lower, suf.name) {
			lower = strings.TrimSuffix(lower, suf.name)
			mult = suf.m
			break
		}
	}
	n, err := strconv.ParseInt(lower, 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n * mult, true
}
