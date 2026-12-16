package shot

// clickfocus.go — the POINTING half of "click means: the input goes HERE".
//
// THE DEFECT THIS FILE CLOSES, measured on a private Xvfb with no window
// manager (display :97, task 01a20d23, 2026-11-24). Two xterms: A at 20+20,
// B at 700+600. xdotool put the INPUT FOCUS on B; the pointer was then moved
// into A and a button was clicked there, and `gopi tool act type --text ZZ`
// ran. The result JSON said the click landed —
//
//	{"action":"click","pointer":"100,100","focus":"0x40000c",
//	 "detail":"clicked button 1 at the pointer"}
//
// — and the typing went to B, the terminal that held the focus. The oracle was
// the two terminals' own files: the CLICKED terminal's file was ABSENT and the
// FOCUSED one's held "ZZ". XTEST injects through the same routing a real device
// uses, so a faked key goes to whichever window holds the focus and to nothing
// else; "I clicked there" said nothing about "the keys go there".
//
// WHY POINTER-ROOT HID IT. On a bare Xvfb the focus is usually PointerRoot
// (0x1), a constant meaning "whoever the pointer is over" — so key routing
// follows the pointer for free and the defect is invisible. The moment ANY
// client sets the focus to a specific window (our own `--self` does exactly
// that; so does a real click-to-focus WM; so does any other program), the
// coincidence stops and the click stops implying anything about the keys.
//
// THE CHOICE (option A of the row, not B). `act click` now states the input
// address it implies: BEFORE pressing the button it sets the input focus to
// the window under the pointer (XSetInputFocus), then clicks, then reads the
// focus BACK from the server. The readback is the evidence — the request has no
// reply of its own, so a client that trusted the write would report a focus it
// never obtained.
//
// WHAT IS DELIBERATELY NOT DONE:
//   - The pointer is NOT moved: `act move` owns the pointer, and a click must
//     never silently re-aim it (Rule: one verb, one effect).
//   - A pointer over the ROOT window itself resolves to child 0 — there is no
//     window to focus, and XSetInputFocus(None) would DROP the focus and lose
//     the keys entirely. That case leaves the focus alone and says so.
//   - A failed focus request does NOT abort the click: the button event is what
//     the caller asked for, and the failure is reported in the result (Rule 15
//     — reported, never swallowed, never invented).

import (
	"fmt"
	"time"
)

// clickFocusMode* are the mode words the click result carries. They are named
// constants because the CLI, the tests and the devdoc all quote them, and
// because a reader must be able to tell a focus that was PINNED from one that
// was left alone or refused (a silent choice is the defect this file removes).
const (
	// clickFocusModePinned: the server's readback equals the window that was
	// focused — the explicit request took.
	clickFocusModePinned = "pinned to the window under the pointer (XSetInputFocus)"
	// clickFocusModeRefused: the request was answered but the readback is NOT
	// that window — the server ignored it, so the run is relying on where the
	// focus already was and says so.
	clickFocusModeRefused = "focus request not honoured — the readback names another window"
	// clickFocusModeNoWindow: the pointer is over the root window's own
	// background, so there is no child under it; setting the focus to None
	// would drop the keys, so the focus was left untouched.
	clickFocusModeNoWindow = "focus untouched: the pointer is over the root window (no child window under it)"
	// clickFocusModeUnresolved: QueryPointer could not name the window under
	// the pointer (e.g. the pointer is not on this display's screen).
	clickFocusModeUnresolved = "focus untouched: the window under the pointer could not be resolved"
	// clickFocusModeRequestFailed: the XSetInputFocus request itself failed;
	// the click still happens and the reason is carried in the mode word.
	clickFocusModeRequestFailed = "focus request failed"
)

// clickFocusModeDetailSeparator joins a mode word to the reason it carries, so
// the two are one field a reader can quote and a test can prefix-match.
const clickFocusModeDetailSeparator = ": "

// ClickFocus is the machine-readable focus evidence around one click: the
// server's own GetInputFocus answers before and after, the window the pointer
// resolved to, and which of the outcomes above happened. Both ids are the
// server's readback, never our intent.
type ClickFocus struct {
	// Before is the focus read just before the click (0 when the server would
	// not answer — reported as 0, never fabricated).
	Before uint32
	// After is the focus read after the focus request and after the button
	// events, i.e. the state the NEXT `act type` will actually meet.
	After uint32
	// Target is the window the pointer resolved to, 0 when there was none.
	Target uint32
	// Mode names the outcome (one of the clickFocusMode* constants, possibly
	// carrying a reason after clickFocusModeDetailSeparator).
	Mode string
}

// Pinned reports whether the run actually moved the input focus to the window
// under the pointer.
func (f ClickFocus) Pinned() bool {
	return f.Mode == clickFocusModePinned && f.After == f.Target && f.Target != 0
}

// ClickWithFocus presses and releases a mouse button at the current pointer
// position AFTER pointing the input focus at the window under that pointer.
//
// It is the verb's path (`gopi tool act click`); Click remains the raw
// two-event primitive, because the wire-layout tests are about the XTEST
// bytes and must not have a focus leg injected into their request stream.
func (a *XActuator) ClickWithFocus(button int) (ClickFocus, error) {
	return a.ClickWithFocusAt(button, ClickNoCoords, ClickNoCoords)
}

// ClickNoCoords is the sentinel coordinate pair meaning "no coordinate was
// given: click at the current pointer position" (both coordinates must be the
// sentinel; one alone is an error — a half-given position is a typo, not a
// request).
const ClickNoCoords = -1

// ClickWithFocusAt is ClickWithFocus with an optional target position in root
// coordinates. When x and y are ClickNoCoords the pointer is left alone
// (the historical behaviour, byte-identical). When both are given the pointer
// is WARPED to (x, y) first (a motion event out of the root window, checked
// against the root geometry), THEN the window under the new pointer position
// is resolved and focused, and THEN the button is pressed and released —
// so `gopi tool act click X Y` is `move X Y` + `click` in one verb, with the
// focus leg landing on the right window.
func (a *XActuator) ClickWithFocusAt(button, x, y int) (ClickFocus, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out ClickFocus
	if button < 1 || button > 5 {
		return out, fmt.Errorf("mouse button %d out of range 1..5", button)
	}
	hasX, hasY := x != ClickNoCoords, y != ClickNoCoords
	if hasX != hasY {
		return out, fmt.Errorf("click coordinates must be given as a pair; got x=%d y=%d", x, y)
	}
	if hasX {
		if x < 0 || y < 0 || x >= a.c.width || y >= a.c.height {
			return out, fmt.Errorf("click target (%d,%d) is outside the %dx%d root window", x, y, a.c.width, a.c.height)
		}
		if err := a.fakeInput(xEventMotionNotify, 0, x, y, true); err != nil {
			return out, err
		}
	}
	// The focus BEFORE is evidence even when everything after it succeeds: it
	// is the answer to "was this click actually correcting anything?".
	if before, err := a.c.inputFocus(); err == nil {
		out.Before = before
	}
	a.pointFocusAtPointerLocked(&out)

	if err := a.fakeInput(xEventButtonPress, byte(button), 0, 0, false); err != nil {
		return out, err
	}
	time.Sleep(xActKeyDelay)
	if err := a.fakeInput(xEventButtonRelease, byte(button), 0, 0, false); err != nil {
		return out, err
	}
	if err := a.c.sync(); err != nil {
		return out, err
	}
	// The FINAL readback is what the next verb will meet, so it is read after
	// the button events: a window manager (or the client itself) is entitled to
	// change the focus in response to the click, and the caller must see the
	// state that actually holds rather than the one we asked for.
	if after, err := a.c.inputFocus(); err == nil {
		out.After = after
	}
	return out, nil
}

// pointFocusAtPointerLocked resolves the window under the pointer and asks the
// server for the input focus there, recording the outcome in out. The lock is
// held by the caller (the click path), which is why the name says so.
//
// It never moves the pointer and never returns an error: every failure mode is
// recorded in out.Mode, because the click itself must still happen (the caller
// asked for a button event, and refusing it over a focus problem would be a
// different verb's decision).
func (a *XActuator) pointFocusAtPointerLocked(out *ClickFocus) {
	target, err := a.c.pointerWindow()
	if err != nil {
		out.Mode = clickFocusModeUnresolved + clickFocusModeDetailSeparator + err.Error()
		return
	}
	if target == 0 {
		out.Mode = clickFocusModeNoWindow
		return
	}
	out.Target = target
	after, err := a.c.setInputFocus(target)
	if err != nil {
		out.Mode = clickFocusModeRequestFailed + clickFocusModeDetailSeparator + err.Error()
		return
	}
	out.After = after
	if after == target {
		out.Mode = clickFocusModePinned
		return
	}
	out.Mode = clickFocusModeRefused
}

// focusSentinelName spells one GetInputFocus value for a human reader: the two
// protocol constants have names, every other value is a window id in the same
// `0x…` spelling the rest of the client uses (Rule 14: one spelling).
func focusSentinelName(window uint32) string {
	switch window {
	case x11FocusPointerRoot:
		return x11FocusPointerRootName
	case x11FocusNone:
		return x11FocusNoneName
	}
	return fmt.Sprintf(x11WindowIDFormat, window)
}

// The two sentinels GetInputFocus may report in place of a window id
// (X.h: PointerRoot = 1, None = 0), plus the names focusSentinelName uses.
const (
	x11FocusPointerRootName = "PointerRoot"
	x11FocusNoneName        = "None"
	// x11FocusNone itself is NOT declared here: the merged tree already names
	// X.h's None once, in keyrecipient.go (the key-recipient gate reads the same
	// sentinel), and a second declaration in this file is a compile error
	// ("redeclared in this block"). It is still the value focusSentinelName must
	// not print as "0x0" (which reads like a window id) and the value the click
	// path must never SET.
)

// FocusSentinelLabel spells one GetInputFocus value for a report: the two
// protocol sentinels carry their names, every other value is a window id in the
// same `0x…` spelling the rest of the client uses (Rule 14: one spelling). It is
// exported because the CLI renders the click's before/after evidence with it,
// so a reader sees "PointerRoot -> 0x40000c" rather than "0x1 -> 0x40000c".
func FocusSentinelLabel(window uint32) string { return focusSentinelName(window) }
