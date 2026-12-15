// Package x11residue decides whether an X11 display is holding a HARMFUL
// left-over window: an override-redirect InputOnly window, the size of the whole
// screen, carrying no properties at all.
//
// WHY SUCH A WINDOW IS A DEFECT AND NOT A CURIOSITY. An InputOnly window has no
// drawable content: it exists purely as an input target, so every click and every
// keystroke aimed at the screen lands on it. When the client that created it is
// gone (a crashed wine automation run, a killed app) and the window is
// override-redirect, the window manager neither decorates nor reaps it, and it
// stays mapped over the whole screen. The desktop then looks perfectly normal and
// receives nothing — the symptom is "the machine stopped responding to the mouse",
// with no process to blame and no window the user can see. Measured on :0 before
// this package existed: 0x4c00003, InputOnly, override-redirect, 0 properties,
// 1920x1080 on a 1920x1080 screen.
//
// WHY FOUR CRITERIA, EACH WITH A MEASURED COUNTER-EXAMPLE. Every one of them is
// load-bearing; a "simplification" that drops one produces a probe that either
// cries wolf or stays silent where it matters:
//
//	Class == InputOnly        a NORMAL full-screen window receives input normally;
//	                          the user can still click into it.
//	OverrideRedirect == yes   a MANAGED window is one the window manager knows
//	                          about and can act on (mutter's own helpers are
//	                          managed), so it is not this defect.
//	property count == 0       a window carrying ANY property was set up by a client
//	                          that is still talking. Measured counter-example:
//	                          gnome-shell's guard window 0x600010 is InputOnly,
//	                          override-redirect, and carries WM_NAME among four
//	                          properties — it would be a false positive on three
//	                          of four criteria.
//	size >= screen            a window smaller than the screen cannot swallow a
//	                          click aimed somewhere else. Measured counter-example:
//	                          0x400003 is InputOnly, override-redirect and carries
//	                          zero properties, and is 1x1 — harmless.
//
// The probe is ADVISORY. It never refuses an operation and never destroys
// anything: it reports, and the cleanup command it prints is one the human runs.
// Refusing would turn a diagnosable display defect into an unexplainable tool
// failure, and killing a window on the user's behalf is exactly the class of act
// PROJECT.md Rule 42 reserves for the operator.
//
// ZERO DEPENDENCIES (Rule 35): the enumeration rides the repository's own
// hand-written pure-Go X11 protocol client (internal/shot), so there is no
// xwininfo, no xprop, no CGO, and no new process.
package x11residue

import (
	"fmt"
	"sort"
	"strings"

	"github.com/nickhuang99/gopi/internal/shot"
)

// CleanupCommand is the ONE cleanup spelling this probe prints. `xkill -id <id>`
// asks the X server to destroy one named window; the id comes off the scan, so
// the command is copy-pasteable for the window it names and for no other.
func CleanupCommand(id string) string {
	return "xkill -id " + id
}

// Window is everything the predicate judges — the raw facts, with the screen size
// beside them so the size criterion is a comparison and not a magic number.
type Window struct {
	ID               string
	InputOnly        bool
	OverrideRedirect bool
	Properties       int
	W, H             int
	RootW, RootH     int
}

// Harmful is THE predicate, and the only place the four criteria are decided.
//
// It is a pure function of measured facts on purpose: no display, no connection,
// no time, so the red/green table in its test is a complete statement of what
// this probe will and will not report. A zero-size screen reads NOT harmful — an
// unmeasured screen is not evidence of a full-screen window, and guessing "harmful"
// there would fire the warning on every refusal-to-measure.
func Harmful(w Window) bool {
	if w.RootW <= 0 || w.RootH <= 0 {
		return false
	}
	return w.InputOnly &&
		w.OverrideRedirect &&
		w.Properties == 0 &&
		w.W >= w.RootW &&
		w.H >= w.RootH
}

// Residue is one HARMFUL window as the warning reports it.
type Residue struct {
	ID     string
	Size   string // "1920x1080" — the window's own measured size
	Root   string // "1920x1080" — the screen it covers, so the >= reads as a fact
	Width  int
	Height int
	// CleanupCommand is CleanupCommand(ID): printed, never executed.
	CleanupCommand string
}

// Report is one scan's outcome. The zero Report is neither clean nor skipped;
// Scan always fills one of the two.
type Report struct {
	// Display is the display actually reached ("" when the scan never ran).
	Display string
	// RootW/RootH are the screen size the criteria were judged against.
	RootW, RootH int
	// Total/Scanned are the root's child count and how many were judged; a
	// window that vanished mid-scan is accounted for by their difference rather
	// than dropped silently.
	Total   int
	Scanned int
	// Residues holds ONLY the harmful windows, in display order.
	Residues []Residue
	// Skipped is the reason no scan ran (no DISPLAY, a Wayland session, an
	// unreachable server). It is NON-EMPTY in exactly that case, because
	// "nothing harmful here" and "nothing was asked" must never read alike
	// (PROJECT.md Rule 15).
	Skipped string
}

// Clean reports whether a scan RAN and found nothing harmful. A skipped scan is
// not clean: it knows nothing.
func (r Report) Clean() bool { return r.Skipped == "" && len(r.Residues) == 0 }

// Warning is the text a caller prints, and the empty string when there is
// nothing to say — so `if w := rep.Warning(); w != "" { … }` is the whole
// contract at every call site.
func (r Report) Warning() string {
	if len(r.Residues) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "WARNING: %d left-over input-only window(s) cover the whole screen of %s (%dx%d).\n", len(r.Residues), r.Display, r.RootW, r.RootH)
	b.WriteString("  A window of this shape receives every click and keystroke, so the desktop looks normal and answers nothing.\n")
	for _, res := range r.Residues {
		fmt.Fprintf(&b, "  window %s  %s on a %s screen  InputOnly + override-redirect + 0 properties\n", res.ID, res.Size, res.Root)
		fmt.Fprintf(&b, "    clean up with: %s\n", res.CleanupCommand)
	}
	b.WriteString("  This is a warning, not a refusal: the request below still ran.\n")
	b.WriteString("  A wine automation run is the usual source — killing its process FAMILY (wineserver -k, never a name-matched pkill) is what prevents the next one.\n")
	return b.String()
}

// ScanFunc is the display boundary as a parameter: `Scan(display, scan)` drives
// the whole probe with no display at any call site, and production passes
// shot.ProbeInputOnlyWindows.
type ScanFunc func(display string) (shot.XInputOnlyScan, error)

// Scan probes one display and applies Harmful to every window it reports.
//
// It NEVER returns an error: this probe is advisory, so a display it cannot reach
// (Wayland, no DISPLAY, a refused connection) becomes Report.Skipped carrying the
// reason — a diagnostic that turns into a failure would make `gopi tool capture`
// fail on the machines the probe has nothing to say about.
func Scan(display string, scan ScanFunc) Report {
	if scan == nil {
		return Report{Skipped: "no display scanner configured"}
	}
	got, err := scan(display)
	if err != nil {
		return Report{Skipped: err.Error()}
	}
	rep := Report{
		Display:  got.Display,
		RootW:    got.RootW,
		RootH:    got.RootH,
		Total:    got.Total,
		Scanned:  got.Scanned,
		Residues: make([]Residue, 0, 1),
	}
	for _, w := range got.Windows {
		judged := Window{
			ID:               w.ID,
			InputOnly:        w.InputOnly,
			OverrideRedirect: w.OverrideRedirect,
			Properties:       w.Properties,
			W:                w.W,
			H:                w.H,
			RootW:            got.RootW,
			RootH:            got.RootH,
		}
		if !Harmful(judged) {
			continue
		}
		rep.Residues = append(rep.Residues, Residue{
			ID:             w.ID,
			Size:           fmt.Sprintf("%dx%d", w.W, w.H),
			Root:           fmt.Sprintf("%dx%d", got.RootW, got.RootH),
			Width:          w.W,
			Height:         w.H,
			CleanupCommand: CleanupCommand(w.ID),
		})
	}
	sort.SliceStable(rep.Residues, func(i, j int) bool { return rep.Residues[i].ID < rep.Residues[j].ID })
	return rep
}
