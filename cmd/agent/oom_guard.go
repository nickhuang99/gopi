package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nickhuang99/gopi/internal/config"
)

// Chat-startup OOM-killer protection (opt-in; config.OOMGuard, default OFF).
//
// WHAT IT DOES, CONSERVATIVELY (assessed 2026-12-16 for a 957 MiB, no-swap host
// where the kernel's OOM killer picked `gopi chat` twice):
//
//   - The knob is config.OOMGuard() (GOPI_OOM_GUARD / settings "oom_guard" /
//     --oom-guard), DEFAULT OFF. Off means this file does NOTHING at all.
//   - When ON, `gopi chat` (and its --once face) adjusts its OWN
//     /proc/self/oom_score_adj: a negative (protect) value ONLY when the process
//     actually has the privilege to write it (root, or CAP_SYS_RESOURCE — the
//     kernel refuses otherwise); when it does not, it writes a POSITIVE value
//     (deprioritize itself relative to other processes — any process may raise
//     its own oom_score_adj). The bounded positive value never exceeds
//     oomGuardSelfDeprioritize.
//   - A kernel refusal (EPERM/EACCES, missing /proc, read-only) is SILENT and
//     never blocks startup: the guard is a preference, not a gate.
//
// The file path is a variable so a test can point it at a temp file and assert
// the clamping/privilege logic without touching the real /proc entry.
const (
	// oomGuardProcPath is the per-process oom_score_adj entry on Linux.
	oomGuardProcPath = "/proc/self/oom_score_adj"

	// oomGuardProtectValue is the negative value written when the process is
	// privileged (root): -500, a middle protection that does not make the
	// process immune (a -1000 would make the kernel skip it entirely, which
	// shifts the kill onto someone else's process — not what a conservative
	// guard should do).
	oomGuardProtectValue = -500

	// oomGuardSelfDeprioritize is the positive value written when the process
	// is NOT privileged: make THIS process slightly more killable than its
	// neighbours, which is the only direction an unprivileged process may move.
	oomGuardSelfDeprioritize = 200
)

// oomGuardWrite is the ONE writer (a variable so a test can substitute it).
var oomGuardWrite = func(path, value string) error {
	return os.WriteFile(path, []byte(value+"\n"), 0o644)
}

// oomGuardRead is the ONE reader (a variable so a test can substitute it).
var oomGuardRead = func(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// oomGuardApply is the conservative OOM protection. It is a no-op unless the
// knob is ON. It never returns an error that would block startup: every failure
// is silent (the guard is optional).
func oomGuardApply() {
	if !config.OOMGuard() {
		return
	}
	oomGuardApplyAt(oomGuardProcPath, os.Geteuid() == 0)
}

// oomGuardApplyAt is the testable core: given the proc path and whether the
// process is privileged, pick the value and attempt the write. A write failure
// is swallowed (conservative: never blocks startup).
func oomGuardApplyAt(path string, privileged bool) {
	cur, _ := oomGuardRead(path) //stylegate:ignore best-effort read of /proc: a failed read leaves cur empty and Atoi below turns it into curErr, so the guard falls through to the conservative write
	curVal, curErr := strconv.Atoi(strings.TrimSpace(cur))
	if curErr == nil {
		// Already protected by the operator (negative) — do not weaken it.
		if curVal < 0 && !privileged {
			return
		}
		if curVal <= oomGuardProtectValue {
			return
		}
	}
	want := oomGuardSelfDeprioritize
	if privileged {
		want = oomGuardProtectValue
	}
	// Never move the score UP (more killable) when a previous run already made
	// it lower (more protected) — a refusal here would be a reversal.
	if curErr == nil && want > 0 && curVal > want {
		want = curVal
	}
	if err := oomGuardWrite(path, strconv.Itoa(want)); err != nil {
		_ = err //stylegate:ignore silent by design: the guard is a preference, never a startup gate
	}
}

// oomGuardSummary reports the effective setting for the startup log line, or ""
// when the guard is off (so the default run stays byte-identical).
func oomGuardSummary() string {
	if !config.OOMGuard() {
		return ""
	}
	return fmt.Sprintf("oom-guard on (proc %s)", filepath.Clean(oomGuardProcPath))
}
