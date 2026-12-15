// Package canvas is a pure-CHARACTER drawing surface: a CELL-indexed grid of
// runes with explicit layers, a full primitive set, and a Render that emits
// plain text.
//
// WHY A CELL INDEX AND NOT A RUNE INDEX. A terminal is a grid of CELLS, not a
// grid of runes: one CJK glyph occupies two cells, so a buffer indexed by rune
// shifts the whole row by one cell per Chinese character after it — every box
// border drawn to the right of a label lands in the wrong column. The buffer
// here is therefore one entry per CELL, and the second cell of a wide glyph is
// recorded as a CONTINUATION (never as a rune of its own). Overwriting either
// half erases BOTH halves; a canvas that only erased the cell it was handed
// would leave a half-glyph behind, and the next Render would silently lose a
// cell.
//
// WHY THE WIDTH COMES FROM internal/lineedit. "How many cells does this rune
// spend" has exactly ONE answer in this repo (Rule 14): internal/lineedit's
// displayWidth/runeCells, whose East Asian AMBIGUOUS decision is
// internal/config's (runeCells consults config.IsAmbiguousWide). A canvas that
// re-derived widths from a table of its own would drift from the editor the day
// either changed, and the drift would show up as one misaligned column nobody
// could attribute. This package therefore imports that definition and adds
// none of its own.
//
// WHY LAYERS ARE EXPLICIT. Paint order is semantics: terrain, then routes, then
// labels, then units, then HUD. Without layers the only order is the order of
// calls, so a later arrow eats an earlier place name and there is no way to say
// "labels are above routes" — the composition of a document did not have a
// name. A layer draws only where it is DRAWN (an untouched cell is
// transparent), and Render composites them in the order they were created.
//
// THE BUFFER IS BOUNDED AND PATHOLOGICAL INPUT IS CLIPPED, NOT PUNICKED (Rule
// 19). Every primitive goes through Set, and Set refuses a cell outside the
// canvas — so an out-of-range coordinate is a cell that does not appear, never
// an index panic and never a silently wrapped write into the neighbouring row.
package canvas

import (
	"strings"
	"unicode/utf8"

	"github.com/nickhuang99/gopi/internal/lineedit"
)

const (
	// blankRune is what an undrawn cell renders as, and what a whole blank row
	// trims down to (nothing, because Render trims the right margin).
	blankRune rune = ' '
	// defaultLayerName is the layer New creates, so a caller that never names a
	// layer still has somewhere to draw and Render has something to composite.
	defaultLayerName = "base"
	// minDrawableSize is the smallest canvas that can hold one cell; a negative
	// or zero request is clamped to it rather than being an error, because a
	// zero-sized canvas is a legitimate "render nothing" (an empty DSL).
	minDrawableSize = 0
)

// Align is the horizontal placement of a TextAlign call inside a given width.
type Align int

const (
	// AlignLeft starts the text at the given x (the default).
	AlignLeft Align = iota
	// AlignCenter centres the text inside [x, x+width).
	AlignCenter
	// AlignRight ends the text at x+width-1.
	AlignRight
)

// Point is one vertex of a Polyline, in CELL coordinates.
type Point struct{ X, Y int }

// cell is one grid position of one layer. The zero value means "this layer drew
// nothing here", which is what makes a layer transparent to the ones below it.
type cell struct {
	// r is the rune drawn here. It is zero when the cell is undrawn, or when
	// this cell is a continuation of a wide glyph to its left.
	r rune
	// cont marks the SECOND cell of a wide glyph. A continuation carries no rune
	// of its own: Render emits nothing for it, because the glyph to its left
	// already spent both cells.
	cont bool
}

// runeCells is a rune's width in terminal CELLS, and it is not a second
// definition: it asks internal/lineedit — the repo's ONE measurement — through
// its exported face. A single rune carries no escape sequence and no combining
// context, so the string form is exactly that rune's width (a zero-width mark
// still answers 0, which is what the caller must skip).
func runeCells(r rune) int { return lineedit.DisplayWidth(string(r)) }

// displayWidth is a string's width in terminal CELLS, from the same single
// definition.
func displayWidth(s string) int { return lineedit.DisplayWidth(s) }

// Layer is one drawable plane of a canvas.
type Layer struct {
	name  string
	w, h  int
	cells []cell
	clipX int
	clipY int
	clipW int
	clipH int
}

// NewLayer creates a standalone layer of the given size. A canvas creates its
// own layers; this constructor exists so a caller can compose a layer offline
// (build a legend panel, then Overlay it).
func NewLayer(name string, w, h int) *Layer {
	if w < minDrawableSize {
		w = minDrawableSize
	}
	if h < minDrawableSize {
		h = minDrawableSize
	}
	l := &Layer{name: name, w: w, h: h, cells: make([]cell, w*h)}
	l.Unclip()
	return l
}

// Name is the layer's name (the word `layer` names in the DSL).
func (l *Layer) Name() string { return l.name }

// Width and Height are the layer's size in cells.
func (l *Layer) Width() int  { return l.w }
func (l *Layer) Height() int { return l.h }

// Clip restricts every subsequent draw on this layer to the rectangle, in the
// layer's own coordinates. A draw outside it is dropped exactly as one outside
// the canvas is: clipping is one predicate, not two (see drawable).
func (l *Layer) Clip(x, y, w, h int) {
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	l.clipX, l.clipY, l.clipW, l.clipH = x, y, w, h
}

// Unclip restores the default clip: the whole layer.
func (l *Layer) Unclip() {
	l.clipX, l.clipY, l.clipW, l.clipH = 0, 0, l.w, l.h
}

// ClipRect reports the current clip rectangle (x, y, width, height).
func (l *Layer) ClipRect() (int, int, int, int) {
	return l.clipX, l.clipY, l.clipW, l.clipH
}

// inCanvas reports whether the cell exists at all.
func (l *Layer) inCanvas(x, y int) bool { return x >= 0 && y >= 0 && x < l.w && y < l.h }

// drawable is the ONE predicate every write goes through: inside the canvas AND
// inside the layer's clip rectangle. Two separate checks would eventually
// disagree, and the disagreement would be a write that survived a Clip.
func (l *Layer) drawable(x, y int) bool {
	if !l.inCanvas(x, y) {
		return false
	}
	return x >= l.clipX && y >= l.clipY && x < l.clipX+l.clipW && y < l.clipY+l.clipH
}

func (l *Layer) idx(x, y int) int { return y*l.w + x }

// erase blanks one cell AND the other half of whatever wide glyph occupies it.
// This is the rule the rune-indexed prototype got wrong: erasing "the cell I am
// about to overwrite" leaves an orphaned half-glyph, and a renderer that then
// skips the continuation shifts the row left by one cell.
func (l *Layer) erase(x, y int) {
	if !l.inCanvas(x, y) {
		return
	}
	i := l.idx(x, y)
	c := l.cells[i]
	switch {
	case c.cont:
		// The head sits immediately left; clear it too.
		if x > 0 {
			l.cells[l.idx(x-1, y)] = cell{}
		}
	case c.r != 0 && runeCells(c.r) == 2:
		// The tail sits immediately right; clear it too.
		if x+1 < l.w {
			l.cells[l.idx(x+1, y)] = cell{}
		}
	}
	l.cells[i] = cell{}
}

// Set draws one rune with its top-left corner at (x, y). A rune outside the
// canvas or the clip rectangle is dropped; a WIDE rune whose two cells do not
// both fit is dropped entirely, because a half-drawn glyph is worse than an
// absent one (it desynchronises every column to its right).
func (l *Layer) Set(x, y int, r rune) {
	w := runeCells(r)
	if w == 0 {
		// A zero-width rune (a combining mark, a control, a newline) cannot own a
		// cell; drawing nothing is the only honest option.
		return
	}
	if !l.drawable(x, y) {
		return
	}
	if w == 2 && !l.drawable(x+1, y) {
		return
	}
	l.erase(x, y)
	if w == 2 {
		l.erase(x+1, y)
	}
	l.cells[l.idx(x, y)] = cell{r: r}
	if w == 2 {
		l.cells[l.idx(x+1, y)] = cell{cont: true}
	}
}

// Text draws a string starting at (x, y) and returns the x it stopped at (the
// first cell it did not spend).
func (l *Layer) Text(x, y int, s string) int {
	for _, r := range s {
		w := runeCells(r)
		if w == 0 {
			continue
		}
		l.Set(x, y, r)
		x += w
	}
	return x
}

// TextAlign draws s inside the rectangle [x, x+width) on row y, placed by a.
// It returns the x it stopped at.
func (l *Layer) TextAlign(x, y, width int, a Align, s string) int {
	switch a {
	case AlignCenter:
		x += (width - displayWidth(s)) / 2
	case AlignRight:
		x += width - displayWidth(s)
	case AlignLeft:
		// nothing to shift
	}
	return l.Text(x, y, s)
}

// HFill draws n copies of r along row y — the raw row filler a primitive needs
// (Fill is the 2-D one).
func (l *Layer) HFill(x, y, n int, r rune) {
	if n <= 0 {
		return
	}
	w := runeCells(r)
	if w == 0 {
		return
	}
	for i := 0; i < n; i += w {
		l.Set(x+i, y, r)
	}
}

// VFill draws n copies of r down column x.
func (l *Layer) VFill(x, y, n int, r rune) {
	if n <= 0 {
		return
	}
	w := runeCells(r)
	if w == 0 {
		return
	}
	for i := 0; i < n; i += w {
		l.Set(x, y+i, r)
	}
}

// Fill paints a w×h rectangle with r, stepping by the rune's own width so a
// wide glyph does not overwrite its own continuation.
func (l *Layer) Fill(x, y, w, h int, r rune) {
	if w <= 0 || h <= 0 {
		return
	}
	cw := runeCells(r)
	if cw == 0 {
		return
	}
	for yy := y; yy < y+h; yy++ {
		for xx := x; xx < x+w; xx += cw {
			l.Set(xx, yy, r)
		}
	}
}

// overlayCell copies one source cell onto l at (dx, dy). It goes through Set so
// the wide-glyph invariants hold on the destination too.
func (l *Layer) overlayCell(src *Layer, x, y, dx, dy int) {
	c := src.cells[src.idx(x, y)]
	if c.cont {
		// The head cell (to the left) installs both halves; a continuation on its
		// own must never be written as if it carried a rune.
		return
	}
	if c.r == 0 {
		return
	}
	l.Set(x+dx, y+dy, c.r)
}

// Overlay draws src onto l with its top-left corner at (dx, dy). Except for the
// wide-glyph bookkeeping it is a per-cell copy, so an undrawn source cell stays
// transparent.
func (l *Layer) Overlay(src *Layer, dx, dy int) {
	if src == nil {
		return
	}
	for y := 0; y < src.h; y++ {
		for x := 0; x < src.w; x++ {
			l.overlayCell(src, x, y, dx, dy)
		}
	}
}

// Canvas is a stack of layers plus the size they share.
type Canvas struct {
	// W and H are the canvas size in CELLS.
	W, H int
	// layers are composited bottom-first, in the order they were created.
	layers []*Layer
	// byName resolves a layer by name so `Layer` is idempotent.
	byName map[string]*Layer
	// active is where the Canvas-level drawing methods land.
	active *Layer
}

// New creates a canvas of w×h cells with one layer named defaultLayerName
// active. A non-positive size yields an empty canvas whose Render is "".
func New(w, h int) *Canvas {
	if w < minDrawableSize {
		w = minDrawableSize
	}
	if h < minDrawableSize {
		h = minDrawableSize
	}
	c := &Canvas{W: w, H: h, byName: map[string]*Layer{}}
	c.Layer(defaultLayerName)
	return c
}

// Layer returns the named layer, creating AND activating it if it does not
// exist yet. Reaching an existing layer therefore re-activates it without
// reordering the stack: the order of creation is the paint order, and a layer
// that is revisited does not jump to the top (that would make paint order depend
// on call order again — the thing layers exist to remove).
func (c *Canvas) Layer(name string) *Layer {
	if l, ok := c.byName[name]; ok {
		c.active = l
		return l
	}
	l := NewLayer(name, c.W, c.H)
	c.byName[name] = l
	c.layers = append(c.layers, l)
	c.active = l
	return l
}

// Active is the layer the Canvas-level drawing methods write to.
func (c *Canvas) Active() *Layer { return c.active }

// LayerNames lists the layers in paint order (bottom first).
func (c *Canvas) LayerNames() []string {
	out := make([]string, 0, len(c.layers))
	for _, l := range c.layers {
		out = append(out, l.name)
	}
	return out
}

// Canvas-level forwarding: the Canvas methods are the same implementation as
// the Layer ones, sent to the active layer. Nothing is drawn twice.

// Set draws one rune on the active layer.
func (c *Canvas) Set(x, y int, r rune) { c.active.Set(x, y, r) }

// Text draws a string on the active layer, returning the x it stopped at.
func (c *Canvas) Text(x, y int, s string) int { return c.active.Text(x, y, s) }

// TextAlign draws an aligned string on the active layer.
func (c *Canvas) TextAlign(x, y, width int, a Align, s string) int {
	return c.active.TextAlign(x, y, width, a, s)
}

// HFill / VFill / Fill forward to the active layer.
func (c *Canvas) HFill(x, y, n int, r rune)   { c.active.HFill(x, y, n, r) }
func (c *Canvas) VFill(x, y, n int, r rune)   { c.active.VFill(x, y, n, r) }
func (c *Canvas) Fill(x, y, w, h int, r rune) { c.active.Fill(x, y, w, h, r) }

// Clip / Unclip act on the active layer.
func (c *Canvas) Clip(x, y, w, h int) { c.active.Clip(x, y, w, h) }
func (c *Canvas) Unclip()             { c.active.Unclip() }

// composite resolves the layers into one cell grid, bottom-first. A drawn cell
// from a higher layer replaces what a lower one put there, INCLUDING the other
// half of a wide glyph (a narrow rune over a wide glyph's tail must not leave
// the head behind).
func (c *Canvas) composite() []cell {
	out := make([]cell, c.W*c.H)
	for _, l := range c.layers {
		for y := 0; y < c.H && y < l.h; y++ {
			for x := 0; x < c.W && x < l.w; x++ {
				i := y*c.W + x
				sc := l.cells[l.idx(x, y)]
				if sc.r == 0 && !sc.cont {
					continue // transparent: this layer drew nothing here
				}
				if sc.cont {
					// The head arrives on its own iteration; a continuation only
					// has to keep the cell marked so Render skips it.
					out[i] = sc
					continue
				}
				out[i] = sc
				if runeCells(sc.r) == 2 && x+1 < c.W {
					out[i+1] = cell{cont: true}
				}
			}
		}
	}
	// SANITISE the composite. A wide head whose tail was overwritten by a higher
	// layer, or a continuation whose head was overwritten, would make Render emit
	// a different number of cells than the row has. Both are repaired to a single
	// blank cell: the row keeps its exact width, and nothing is emitted that the
	// terminal would draw two cells wide from one cell's worth of data.
	for y := 0; y < c.H; y++ {
		for x := 0; x < c.W; x++ {
			i := y*c.W + x
			cl := out[i]
			if cl.cont {
				if x == 0 || out[i-1].r == 0 || out[i-1].cont || runeCells(out[i-1].r) != 2 {
					out[i] = cell{r: blankRune}
				}
				continue
			}
			if cl.r != 0 && runeCells(cl.r) == 2 && (x+1 >= c.W || !out[i+1].cont) {
				out[i] = cell{r: blankRune}
			}
		}
	}
	return out
}

// RenderLines composites the layers and returns one string per row, each with
// its right margin trimmed. Every line is at most W cells wide, and a line whose
// content is entirely blank is "" (never a run of spaces).
func (c *Canvas) RenderLines() []string {
	grid := c.composite()
	lines := make([]string, 0, c.H)
	var b strings.Builder
	for y := 0; y < c.H; y++ {
		b.Reset()
		for x := 0; x < c.W; x++ {
			cl := grid[y*c.W+x]
			if cl.cont {
				continue // the glyph to the left already spent this cell
			}
			if cl.r == 0 {
				b.WriteRune(blankRune)
				continue
			}
			b.WriteRune(cl.r)
		}
		lines = append(lines, strings.TrimRight(b.String(), string(blankRune)))
	}
	return lines
}

// Render is the canvas as text: every row with its trailing blanks removed,
// each terminated by "\n" (including the last), and never a "\r" — a CRLF would
// render as a stray column in a terminal and as a broken golden file in a diff.
func (c *Canvas) Render() string {
	lines := c.RenderLines()
	if len(lines) == 0 {
		return ""
	}
	var b strings.Builder
	for _, ln := range lines {
		b.WriteString(ln)
		b.WriteByte('\n')
	}
	return b.String()
}

// String makes Canvas printable.
func (c *Canvas) String() string { return c.Render() }

// Crop composites the layers and returns a NEW canvas holding the rectangle
// [x, x+w) × [y, y+h) — the region that can then be Overlaid elsewhere or
// rendered on its own. A rectangle that runs off the canvas is clamped, so a
// crop never panics and never invents cells.
func (c *Canvas) Crop(x, y, w, h int) *Canvas {
	if x < 0 {
		w += x
		x = 0
	}
	if y < 0 {
		h += y
		y = 0
	}
	if x+w > c.W {
		w = c.W - x
	}
	if y+h > c.H {
		h = c.H - y
	}
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	out := New(w, h)
	grid := c.composite()
	for yy := 0; yy < h; yy++ {
		for xx := 0; xx < w; xx++ {
			cl := grid[(y+yy)*c.W+(x+xx)]
			if cl.cont || cl.r == 0 {
				continue
			}
			out.active.Set(xx, yy, cl.r)
		}
	}
	return out
}

// runeCount is the number of runes in s, used by the DSL's diagnostics (never
// by a width decision — that is displayWidth's job).
func runeCount(s string) int { return utf8.RuneCountInString(s) }
