// keyrecipient.go — WHO RECEIVES a synthetic keystroke, resolved BEFORE one is
// injected.
//
// The defect this closes (measured 2026-11-24, task 01a20cbe): on a display with
// no window manager and nothing focused, GetInputFocus answers the PointerRoot
// sentinel (0x1) and the pointer sat on the root window's own background. XTEST
// still injected the key events, no window received them, and `gopi tool act
// type` printed `typed 5 character(s)` with exit 0 while two screen captures
// taken either side were byte-identical — a success claim for an action that
// changed nothing (Rule 15: no silent failure).
//
// So the recipient is RESOLVED, not assumed, and the rule mirrors the X server's
// own dispatch order:
//
//	focus is a real window      → it receives the keys      (route GetInputFocus)
//	focus is PointerRoot (0x1)  → the pointer decides, so the keys go to the
//	                              child of the root window the pointer is inside
//	                              (route QueryPointer)
//	focus is None (0x0)         → nothing receives them
//	PointerRoot + pointer over
//	the root's own background   → nothing receives them
//
// A caller that gets an error injects NOTHING and reports the focus evidence the
// refusal carries. A caller that gets a recipient proceeds exactly as before —
// this is a GATE, not a re-routing: on the ordinary path (a focused window) not a
// single extra request is emitted and the injected bytes are unchanged.
package shot

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// ErrNoKeyRecipient is the sentinel a caller tests with errors.Is when the
// server's focus names no window that could receive a key: the focus is None, or
// it is PointerRoot and the pointer is over the root window's own background.
// Every refusal this file emits for that reason carries it, so a caller can tell
// "nothing would receive the keys" (inject nothing, say so) apart from "the
// display could not be read at all".
var ErrNoKeyRecipient = errors.New("no window would receive the keys")

const (
	// x11FocusNone is GetInputFocus's None sentinel: the server has no focused
	// window at all, so no key event is delivered anywhere. (Its sibling
	// x11FocusPointerRoot — the focus FOLLOWS the pointer — lives in x11rect.go
	// beside the active-window walk that first needed it.)
	x11FocusNone = 0

	// x11FocusLabelNone / x11FocusLabelPointerRoot name the two sentinels in
	// text a human reads, so a refusal does not print a bare number that looks
	// like a window id.
	x11FocusLabelNone        = "None"
	x11FocusLabelPointerRoot = "PointerRoot"

	// x11QueryPointerReply* are the byte offsets this reader consumes in the
	// 32-byte QueryPointer reply header: same-screen flag, child of the root the
	// pointer is inside (0 = the root's own background), and the pointer's root
	// coordinates. The child is what "the window the pointer is inside" MEANS;
	// the coordinates are the evidence a refusal quotes.
	x11QPSameScreenOffset = 1
	x11QPChildOffset      = 12
	x11QPRootXOffset      = 16
	x11QPRootYOffset      = 18

	// x11FieldUint16Bytes is the width of the reply fields above: the offsets
	// name where a field STARTS, and this is how far it extends (Rule 1: a
	// width is a named constant, not a bare 2 in a slice expression).
	x11FieldUint16Bytes = 2
)

// KeyRecipient is the window that will actually receive XTEST-injected key
// events, plus the server readings the answer was derived from.
type KeyRecipient struct {
	// Focus is GetInputFocus's raw answer: a window id, or the None (0x0) /
	// PointerRoot (0x1) sentinel. Reported verbatim because it is the primary
	// evidence a refusal quotes.
	Focus uint32 `json:"focus"`
	// Window is the id that will receive the keys, 0 when nothing will. On the
	// PointerRoot route this is the child of the root window under the pointer.
	Window uint32 `json:"window"`
	// Route names which leg answered — x11RouteInputFocus or x11RoutePointer —
	// so a reading derived through the POINTER is never mistaken for the
	// authoritative focused-window answer (Rule 15).
	Route string `json:"route,omitempty"`
	// PointerX/PointerY are the pointer's root coordinates at the moment of the
	// resolution; PointerKnown is false when the pointer was never read, which
	// happens on the ordinary focused-window route (the pointer cannot change
	// who receives a key there, so reading it would be a pointless round-trip
	// and would perturb nothing but the request stream).
	PointerX     int  `json:"pointer_x"`
	PointerY     int  `json:"pointer_y"`
	PointerKnown bool `json:"pointer_known,omitempty"`
}

// KeyRecipient resolves which window receives a synthetic keystroke, applying the
// server's own dispatch rule (see this file's header). It returns an error
// wrapping ErrNoKeyRecipient — with the focus and pointer evidence in the
// message — when no window would receive one.
func (a *XActuator) KeyRecipient() (KeyRecipient, error) {
	if a == nil || a.c == nil {
		return KeyRecipient{}, fmt.Errorf("%w: the X11 connection is already closed, so the recipient cannot be read", ErrNoKeyRecipient)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.keyRecipientLocked()
}

// keyRecipientLocked is KeyRecipient with the actuator's mutex already held.
func (a *XActuator) keyRecipientLocked() (KeyRecipient, error) {
	focus, err := a.c.inputFocus()
	if err != nil {
		// NOT ErrNoKeyRecipient: an unreadable focus means this gate could not
		// run, which is a different finding from "nothing would receive the
		// keys" and gets its own sentence (Rule 15 — no two causes share one
		// message).
		return KeyRecipient{}, fmt.Errorf("could not read the input focus (GetInputFocus), so which window would receive the keys is unknown: %w", err)
	}
	rec := KeyRecipient{Focus: focus}

	switch focus {
	case x11FocusNone:
		// No focus at all: the keys are delivered to nobody, and the pointer's
		// position cannot change that (only PointerRoot makes the pointer
		// decisive). The pointer is still read for the EVIDENCE block — a
		// diagnostic, so a failure there must not replace the real finding.
		a.notePointerEvidenceLocked(&rec)
		return rec, fmt.Errorf("%w: the input focus is None (GetInputFocus=0x0) and with no focus NO window receives synthetic keys — nothing was typed. Focus a window first, or address this process's own window with --self; focus evidence: %s",
			ErrNoKeyRecipient, rec.Evidence())
	case x11FocusPointerRoot:
		x, y, child, sameScreen, err := a.c.queryPointerDetail()
		if err != nil {
			return rec, fmt.Errorf("could not read the pointer (QueryPointer) while the input focus follows it (PointerRoot 0x1), so which window would receive the keys is unknown: %w", err)
		}
		rec.PointerX, rec.PointerY, rec.PointerKnown = x, y, true
		if !sameScreen {
			return rec, fmt.Errorf("%w: the input focus follows the pointer (PointerRoot 0x1) but the pointer is not on this display's screen, so no window there receives the keys — nothing was typed; focus evidence: %s",
				ErrNoKeyRecipient, rec.Evidence())
		}
		if child == 0 {
			return rec, fmt.Errorf("%w: the input focus follows the pointer (PointerRoot 0x1) and the pointer sits at %d,%d on the root window's OWN background, where no window can receive the keys — nothing was typed. Point the pointer at a window (gopi tool act move X Y), focus one (gopi tool act click N), or address this process's own window with --self; focus evidence: %s",
				ErrNoKeyRecipient, x, y, rec.Evidence())
		}
		rec.Window = child
		rec.Route = x11RoutePointer
		return rec, nil
	default:
		rec.Window = focus
		rec.Route = x11RouteInputFocus
		return rec, nil
	}
}

// notePointerEvidenceLocked fills the pointer fields when the server answers
// QueryPointer. It is best-effort BY DESIGN and used only where the pointer
// cannot change the verdict: a diagnostic read that failed must never overwrite
// the finding it was gathered to explain.
func (a *XActuator) notePointerEvidenceLocked(rec *KeyRecipient) {
	x, y, err := a.c.queryPointer()
	if err != nil {
		return
	}
	rec.PointerX, rec.PointerY, rec.PointerKnown = x, y, true
}

// Evidence renders the recipient facts as one line, so a refusal (or a JSON
// field) can quote what the server actually answered instead of a summary.
func (r KeyRecipient) Evidence() string {
	target := "none"
	if r.Window != 0 {
		target = fmt.Sprintf(x11WindowIDFormat+" via %s", r.Window, r.Route)
	}
	pointer := "pointer=not read"
	if r.PointerKnown {
		pointer = fmt.Sprintf("pointer=%d,%d", r.PointerX, r.PointerY)
	}
	return fmt.Sprintf("focus=%s %s recipient=%s", KeyFocusLabel(r.Focus), pointer, target)
}

// KeyFocusLabel spells a raw GetInputFocus answer: a window id, or one of the two
// sentinels BY NAME (a bare 0x1 reads as an ordinary window id to everybody who
// has not memorised the protocol).
func KeyFocusLabel(focus uint32) string {
	switch focus {
	case x11FocusNone:
		return fmt.Sprintf(x11WindowIDFormat+" (%s)", focus, x11FocusLabelNone)
	case x11FocusPointerRoot:
		return fmt.Sprintf(x11WindowIDFormat+" (%s)", focus, x11FocusLabelPointerRoot)
	default:
		return fmt.Sprintf(x11WindowIDFormat, focus)
	}
}

// queryPointerDetail issues QueryPointer (opcode 38) and returns the pointer's
// root coordinates, the child of the ROOT window it lies in (0 when it is over
// the root window's own background) and the same-screen flag. It is the
// detail-carrying sibling of queryPointer (xactuate.go) and pointerWindow
// (x11rect.go): those two parse the same reply for one field each, while the
// recipient question is exactly "which child is under the pointer RIGHT NOW" and
// needs both readings from one reply — two round-trips could straddle a move.
func (c *x11Client) queryPointerDetail() (x, y int, child uint32, sameScreen bool, err error) {
	req := make([]byte, x11QueryPointerWords*4)
	req[0] = x11OpQueryPointer
	binary.NativeEndian.PutUint16(req[2:], x11QueryPointerWords)
	binary.NativeEndian.PutUint32(req[4:], c.root)
	if err := c.request(req); err != nil {
		return 0, 0, 0, false, err
	}
	header, _, err := c.readReply("QueryPointer")
	if err != nil {
		return 0, 0, 0, false, err
	}
	if len(header) < x11ReplyHeaderLen {
		return 0, 0, 0, false, fmt.Errorf("QueryPointer replied with %d bytes, want at least the %d-byte reply header", len(header), x11ReplyHeaderLen)
	}
	return int(binary.NativeEndian.Uint16(header[x11QPRootXOffset : x11QPRootXOffset+x11FieldUint16Bytes])),
		int(binary.NativeEndian.Uint16(header[x11QPRootYOffset : x11QPRootYOffset+x11FieldUint16Bytes])),
		binary.NativeEndian.Uint32(header[x11QPChildOffset : x11QPChildOffset+4]),
		header[x11QPSameScreenOffset] != 0,
		nil
}
