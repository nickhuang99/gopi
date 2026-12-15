// cli_x11residue.go — the ADVISORY hook shared by `gopi tool act` and
// `gopi tool capture`: before either touches the display, look for a left-over
// input-only full-screen window and say so on stderr.
//
// WHY ADVISORY, AND WHY BEFORE. The defect this warns about
// (internal/x11residue has the predicate) makes the desktop look normal while
// answering nothing: every click lands on a window whose client is gone. An
// actuation or a capture run against such a display produces a plausible,
// useless result. Saying it BEFORE the operation is what lets a reader discount
// the pixels they are about to receive; saying it afterwards explains a result
// somebody has already acted on.
//
// It is a WARNING and never a refusal (the epic's own constraint, and Rule 42's
// reason): the residue is the operator's display state, not this run's mistake,
// and the cleanup it prints (`xkill -id 0x…`) is a destructive act the run has no
// business taking on the user's behalf.
//
// NO KNOB, DELIBERATELY. An off switch would be a new config key — Rule 35's
// gated class — buying silence nobody asked for, while the probe itself is
// genuinely cheap: ONE read-only connection, three read requests per top-level
// window, no subprocess, no write. A display that cannot be reached (a Wayland
// session, no $DISPLAY) is SKIPPED SILENTLY, which is not a knob but the absence
// of a question.
package main

import (
	"fmt"
	"os"

	"github.com/nickhuang99/gopi/internal/shot"
	"github.com/nickhuang99/gopi/internal/x11residue"
)

// x11ResidueScan is the display boundary, as a variable so this file's tests can
// drive the hook with no display at all. Production never assigns it (the value
// here IS the real scan, wired once — Rule 14's one definition), and every test
// assignment restores it.
var x11ResidueScan x11residue.ScanFunc = shot.ProbeInputOnlyWindows

// warnX11ResidueBeforeDisplayUse probes `display` and, when a harmful left-over
// window covers it, prints ONE actionable warning on stderr.
//
// It prints NOTHING in every other case — no residue, no display, a display it
// cannot read — because a warning that fires when there is nothing to warn about
// is noise the reader learns to skip, and skipped warnings are the same as none.
// The `Skipped` reason is therefore dropped here on purpose: it is a fact about
// the probe, not about the operator's display, and the operations below are about
// to fail loudly on their own if the display really is unusable (Rule 15's
// spirit: the error that matters is already coming from the operation itself).
func warnX11ResidueBeforeDisplayUse(display string) {
	if x11ResidueScan == nil {
		return
	}
	rep := x11residue.Scan(display, x11ResidueScan)
	if warn := rep.Warning(); warn != "" {
		fmt.Fprint(os.Stderr, warn)
	}
}
