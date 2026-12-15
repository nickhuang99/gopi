// x11inputonly.go — the READ-ONLY enumeration behind the "leftover INPUT-ONLY
// full-screen window" probe (internal/x11residue holds the predicate; this file
// holds the wire).
//
// WHY IT LIVES IN internal/shot: the display client is here (dialX11, request,
// readReply, queryTreeChildren, windowGeometry), and this probe must ride THAT
// client rather than grow a second X11 implementation beside it (PROJECT.md
// Rule 14 — one definition, no mirror). It is the same relationship
// x11list.go has with the listing: no new engine, one more read-only request
// stream over the existing one.
//
// READ-ONLY, and it is a property of the requests, not a promise: QueryTree
// (15), GetWindowAttributes (3), GetGeometry (14), ListProperties (21). There is
// no opcode in this file that creates, maps, configures, moves, changes or
// destroys anything — the ONLY write a caller of this probe will ever see is the
// human's own `xkill -id 0x…`, printed, never executed here.
//
// ZERO DEPENDENCIES (Rule 35): no xwininfo, no xprop, no CGO. The four facts the
// predicate needs (class, override-redirect, property COUNT, size) come off the
// wire here and nowhere else.
package shot

import (
	"encoding/binary"
	"fmt"
)

const (
	// x11OpListProperties is X_ListProperties (21): "which atoms does this
	// window carry", answered as a COUNT plus the atoms. It is used for the
	// count alone — the question this probe asks is "was this window set up by a
	// client that is still talking", and a single property answers it.
	x11OpListProperties = 21

	// x11ListPropertiesRequestLen is sz_xListPropertiesReq / 4 = 2.
	x11ListPropertiesRequestLen = 2

	// x11GetWindowAttributesRequestLen is sz_xGetWindowAttributesReq / 4 = 2.
	// (The OPCODE, x11OpGetWindowAttributes = 3, is declared in x11rect.go beside
	// the GetGeometry trap it documents — one definition, no mirror.)
	x11GetWindowAttributesRequestLen = 2

	// x11WindowClassInputOnly is the `class` value of an InputOnly window
	// (X.h: InputOutput=1, InputOnly=2). A window of this class has no drawable
	// content: it exists only as an input target, which is why it can swallow
	// every click without any client noticing.
	x11WindowClassInputOnly = 2

	// The xGetWindowAttributesReply field offsets this probe reads (Xproto.h,
	// quoted here because a wrong offset is a well-formed reply with a plausible
	// wrong answer — the same trap x11rect.go's opcode comment records):
	//   0 type | 1 backingStore | 2 seq(2) | 4 length(4) | 8 visualID(4)
	//  12 class(2) | 14 bitGravity | 15 winGravity | 16..20 backingBitPlanes
	//  20..24 backingPixel | 24 saveUnder | 25 mapInstalled | 26 mapState
	//  27 override     ← the override-redirect bit
	x11AttrReplyLen     = 44
	x11AttrClassOffset  = 12
	x11AttrOverrideByte = 27
)

// XInputOnlyWindow is one top-level window as the probe measured it: identity
// plus the four criteria's inputs, and nothing else (a field nobody judges is a
// field nobody maintains).
type XInputOnlyWindow struct {
	// ID is the window id in the display's hex spelling (0x…), the spelling a
	// human pastes into `xkill -id`.
	ID string
	// InputOnly is `class == InputOnly`.
	InputOnly bool
	// OverrideRedirect is the attribute reply's `override` bit.
	OverrideRedirect bool
	// Properties is the property COUNT from ListProperties (not the list).
	Properties int
	// W/H are the window's size in pixels (GetGeometry: the window's own size,
	// which for a direct child of the root IS its screen size).
	W, H int
}

// XInputOnlyScan is one pass over a display's root children.
type XInputOnlyScan struct {
	// Display is the display actually reached (with the "@route" suffix when a
	// fallback answered).
	Display string
	// RootW/RootH is the root window's size, so "covers the whole screen" is a
	// comparison a reader can redo.
	RootW, RootH int
	// Total is how many children the root reported, Scanned how many were
	// examined (equal unless Truncated), and Windows the ones that could be
	// judged — a window that vanished mid-scan is reported by Scanned/Total
	// arithmetic rather than by a silent drop.
	Total     int
	Scanned   int
	Truncated bool
	Windows   []XInputOnlyWindow
}

// ProbeInputOnlyWindows is THE seam at the X11 boundary for this probe, the
// sibling of ListWindowsProvider: the function that talks to a display server,
// and therefore the one place a test replaces to drive the whole probe with no
// display, no X socket and no Xvfb.
//
// Production code NEVER assigns it; every assignment is a test's, and every test
// restores it.
var ProbeInputOnlyWindows = probeInputOnlyWindowsX11

// probeInputOnlyWindowsX11 is the real scan behind ProbeInputOnlyWindows.
//
// display == "" means $DISPLAY. ONE dial for the whole scan: the children set
// and every window's attributes come off the same connection, so the scan cannot
// judge a window set read at one moment against attributes read at another.
func probeInputOnlyWindowsX11(display string) (XInputOnlyScan, error) {
	var scan XInputOnlyScan
	name := captureDisplayName(display)
	if name == "" {
		return scan, x11ErrNoDisplay()
	}
	c, err := dialX11(name)
	if err != nil {
		return scan, err
	}
	defer c.close()
	scan.Display = c.connectedDisplay
	scan.RootW, scan.RootH = c.width, c.height

	children, err := c.queryTreeChildren(c.root)
	if err != nil {
		return scan, fmt.Errorf("enumerating the windows of %s: %w", scan.Display, err)
	}
	scan.Total = len(children)
	scan.Windows = make([]XInputOnlyWindow, 0, len(children))
	for _, w := range children {
		attrs, err := c.windowAttributes(w)
		if err != nil {
			if IsWindowVanishedError(err) {
				continue // the window went away between QueryTree and the read
			}
			return scan, fmt.Errorf("window %s: %w", windowIDString(w), err)
		}
		geom, err := c.windowGeometry(w)
		if err != nil {
			if IsWindowVanishedError(err) {
				continue
			}
			return scan, fmt.Errorf("window %s: %w", windowIDString(w), err)
		}
		props, err := c.listPropertyCount(w)
		if err != nil {
			if IsWindowVanishedError(err) {
				continue
			}
			return scan, fmt.Errorf("window %s: %w", windowIDString(w), err)
		}
		scan.Scanned++
		scan.Windows = append(scan.Windows, XInputOnlyWindow{
			ID:               windowIDString(w),
			InputOnly:        attrs.class == x11WindowClassInputOnly,
			OverrideRedirect: attrs.override,
			Properties:       props,
			W:                geom.W,
			H:                geom.H,
		})
	}
	return scan, nil
}

// x11WindowAttributes is the slice of a GetWindowAttributes reply this package
// uses. The reply is a 44-byte EXTRA-LARGE reply, which readReply already reads
// whole (its length field is a byte length, unlike QueryTree's child count).
type x11WindowAttributes struct {
	class    uint16
	override bool
}

// windowAttributes issues GetWindowAttributes (opcode 3) for one window.
//
// Opcode 3 is the one x11rect.go's comment warns about: it is NOT GetGeometry
// (14), and a GetGeometry-shaped decode of ITS reply reads nonsense. The reverse
// mistake is the one this function can make, so the decode below is by named
// offset with the header's field list quoted above it.
func (c *x11Client) windowAttributes(window uint32) (x11WindowAttributes, error) {
	req := make([]byte, x11GetWindowAttributesRequestLen*4)
	req[0] = x11OpGetWindowAttributes
	binary.NativeEndian.PutUint16(req[2:], x11GetWindowAttributesRequestLen)
	binary.NativeEndian.PutUint32(req[4:], window)
	if err := c.request(req); err != nil {
		return x11WindowAttributes{}, err
	}
	header, _, err := c.readReply("GetWindowAttributes")
	if err != nil {
		return x11WindowAttributes{}, err
	}
	return x11WindowAttributes{
		class:    binary.NativeEndian.Uint16(header[x11AttrClassOffset : x11AttrClassOffset+2]),
		override: header[x11AttrOverrideByte] != 0,
	}, nil
}

// listPropertyCount issues ListProperties (opcode 21) and returns the property
// COUNT. The atoms themselves are never read: the predicate asks whether the
// window carries ANY, and the answer "zero" is what makes a window an orphan.
func (c *x11Client) listPropertyCount(window uint32) (int, error) {
	req := make([]byte, x11ListPropertiesRequestLen*4)
	req[0] = x11OpListProperties
	binary.NativeEndian.PutUint16(req[2:], x11ListPropertiesRequestLen)
	binary.NativeEndian.PutUint32(req[4:], window)
	if err := c.request(req); err != nil {
		return 0, err
	}
	header, _, err := c.readReply("ListProperties")
	if err != nil {
		return 0, err
	}
	// xListPropertiesReply: type@0, nProperties@8 (CARD16), then padding. The
	// atom list itself follows in the payload; only the count is read.
	return int(binary.NativeEndian.Uint16(header[8:10])), nil
}
