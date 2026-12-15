// primitives.go — the drawing primitives: boxes, rules, lines, arrows, area
// shapes, grids and legends.
//
// EVERY ONE OF THEM IS BUILT FROM Set. That is the point of the file: a
// primitive is a SHAPE expressed in cells, and the wide-glyph bookkeeping, the
// clip rectangle and the canvas bounds all live in one place (Set), so a new
// primitive cannot get them wrong by drawing around it.

package canvas

const (
	// boxCornerTL / TR / BL / BR are the single-line box corners; the rules are
	// U+2500 and U+2502 (see boxH/boxV).
	boxCornerTL rune = '┌'
	boxCornerTR rune = '┐'
	boxCornerBL rune = '└'
	boxCornerBR rune = '┘'
	// boxH / boxV are the single-line horizontal and vertical strokes.
	boxH rune = '─'
	boxV rune = '│'
	// boxJoinLeft / boxJoinRight close a title back into the border: `┤` carries
	// the stroke to its LEFT (it OPENS a title) and `├` carries it to its RIGHT
	// (it CLOSES one). Named for the job, because swapping these two is invisible
	// in code and obvious in the render.
	boxJoinLeft  rune = '┤'
	boxJoinRight rune = '├'

	// doubleH / doubleV are the DOUBLE-line strokes (`vline`'s double form and
	// `hline --double`).
	doubleH rune = '═'
	doubleV rune = '║'

	// arrowHeadUp / Down / Left / Right are the arrow tips for a straight run.
	arrowHeadUp    rune = '^'
	arrowHeadDown  rune = 'v'
	arrowHeadLeft  rune = '<'
	arrowHeadRight rune = '>'
	// arrowHeadDiag is the tip for a diagonal run: a box-drawing arrow has no
	// diagonal tip glyph that every terminal renders, so a diagonal arrow ends in
	// the conventional asterisk.
	arrowHeadDiag rune = '*'
	// arrowShaftH / arrowShaftV / arrowShaftDiag / arrowShaftDiagAlt draw the run
	// itself: a horizontal arrow in `-`, a vertical one in `|`, a positive-slope
	// diagonal in `\` and a negative-slope one in `/`.
	arrowShaftH       rune = '-'
	arrowShaftV       rune = '|'
	arrowShaftDiag    rune = '\\'
	arrowShaftDiagAlt rune = '/'

	// lineShaftH / lineShaftV / lineShaftDiagPositive / lineShaftDiagNegative
	// are `line`'s Bresenham strokes.
	lineShaftH            rune = '─'
	lineShaftV            rune = '│'
	lineShaftDiagPositive rune = '\\'
	lineShaftDiagNegative rune = '/'

	// gridCross is where a Grid's vertical and horizontal strokes meet.
	gridCross rune = '┼'

	// legendBullet is the marker in front of a Legend entry.
	legendBullet rune = '▪'

	// barEmpty is what a Bar's unfilled remainder is drawn with, so the total
	// length stays visible and a proportional bar can be read against its scale.
	barEmpty rune = '░'
	// barFull is the fill rune a Bar uses when the caller passes a zero one.
	barFull rune = '█'

	// titlePad is the space on each side of a Box's title.
	titlePad = 1
)

// Box draws a single-line rectangle with its top-left corner at (x, y), w cells
// wide and h cells tall. An optional title is written into the top border,
// padded by titlePad and closed by boxJoinLeft/boxJoinRight so the border stays
// continuous. A degenerate box (w < 2 or h < 2) draws only the part that fits;
// nothing panics.
func (l *Layer) Box(x, y, w, h int, title string) {
	if w <= 0 || h <= 0 {
		return
	}
	right, bottom := x+w-1, y+h-1
	if w == 1 {
		l.VFill(x, y, h, boxV)
		return
	}
	if h == 1 {
		l.HFill(x, y, w, boxH)
		return
	}
	l.Set(x, y, boxCornerTL)
	l.HFill(x+1, y, w-2, boxH)
	l.Set(right, y, boxCornerTR)
	l.Set(x, bottom, boxCornerBL)
	l.HFill(x+1, bottom, w-2, boxH)
	l.Set(right, bottom, boxCornerBR)
	l.VFill(x, y+1, h-2, boxV)
	l.VFill(right, y+1, h-2, boxV)
	if title != "" {
		l.boxTitle(x, y, w, title)
	}
}

// boxTitle writes the title into row y between the corners, replacing the rule
// there. A title too wide for the interior is CLIPPED by Set (every rune past
// the right corner lands outside the clip of nothing — it simply stops being
// drawable once it reaches the border cell) — so the border is never erased by
// a long title, because the title is drawn first and the corners are ON TOP.
func (l *Layer) boxTitle(x, y, w int, title string) {
	inner := w - 2
	if inner <= 0 {
		return
	}
	txt := title
	for displayWidth(txt)+2*titlePad > inner && runeCount(txt) > 0 {
		r := []rune(txt)
		txt = string(r[:len(r)-1])
	}
	start := x + 1 + titlePad
	l.Set(start-titlePad, y, boxJoinLeft)
	end := l.Text(start, y, txt)
	l.Set(end+titlePad-1, y, boxJoinRight)
	// Re-assert the corners: the title may have been clipped onto them.
	l.Set(x, y, boxCornerTL)
	l.Set(x+w-1, y, boxCornerTR)
}

// HLine draws a horizontal rule of n cells at (x, y). With double, the stroke is
// the double-line one (see doubleH).
func (l *Layer) HLine(x, y, n int, double bool) {
	r := boxH
	if double {
		r = doubleH
	}
	l.HFill(x, y, n, r)
}

// VLine draws a vertical rule of n cells at (x, y). With double, the stroke is
// the double-line one (doubleV) — the "explicit double-line" form the DSL's
// `vline --double` names.
func (l *Layer) VLine(x, y, n int, double bool) {
	r := boxV
	if double {
		r = doubleV
	}
	l.VFill(x, y, n, r)
}

// Line draws a straight run between two cells with Bresenham's algorithm, so a
// diagonal is continuous (no gaps a reader would see as two separate strokes).
// The stroke rune is chosen from the run's own orientation.
func (l *Layer) Line(x0, y0, x1, y1 int) {
	l.bresenham(x0, y0, x1, y1, lineStroke)
}

// lineStroke picks the rune for one step of a Bresenham walk. The orientation is
// the run's dominant axis, which is what makes a shallow diagonal read as a
// horizontal stroke and a steep one as a vertical stroke.
func lineStroke(dx, dy int) rune {
	adx, ady := dx, dy
	if adx < 0 {
		adx = -adx
	}
	if ady < 0 {
		ady = -ady
	}
	switch {
	case ady == 0:
		return lineShaftH
	case adx == 0:
		return lineShaftV
	case adx == ady:
		if dx*dy > 0 {
			return lineShaftDiagPositive
		}
		return lineShaftDiagNegative
	case adx > ady:
		return lineShaftH
	default:
		return lineShaftV
	}
}

// bresenham walks the line, calling stroke for each cell with the step's own
// direction so the caller can choose a glyph per cell.
func (l *Layer) bresenham(x0, y0, x1, y1 int, stroke func(dx, dy int) rune) {
	dx := abs(x1 - x0)
	dy := -abs(y1 - y0)
	sx, sy := 1, 1
	if x0 > x1 {
		sx = -1
	}
	if y0 > y1 {
		sy = -1
	}
	// step is the direction of the CURRENT move, used only to choose a glyph; the
	// sign convention matches (x1-x0, y1-y0).
	runX, runY := x1-x0, y1-y0
	err := dx + dy
	for {
		l.Set(x0, y0, stroke(runX, runY))
		if x0 == x1 && y0 == y1 {
			return
		}
		e2 := 2 * err
		if e2 >= dy {
			err += dy
			x0 += sx
		}
		if e2 <= dx {
			err += dx
			y0 += sy
		}
	}
}

// Arrow draws a straight arrow from (x0, y0) to (x1, y1) with a head at the
// DESTINATION. The shaft's glyph is chosen from the run's overall direction and
// the TIP is written LAST at the exact end point the caller gave — so "the arrow
// ends where I said" is true by construction, and the cell before the tip keeps
// its shaft glyph instead of being consumed by the head.
func (l *Layer) Arrow(x0, y0, x1, y1 int) {
	if x0 == x1 && y0 == y1 {
		l.Set(x1, y1, arrowHeadDiag)
		return
	}
	shaft := arrowShaftFor(x1-x0, y1-y0)
	l.bresenham(x0, y0, x1, y1, func(_, _ int) rune { return shaft })
	l.Set(x1, y1, arrowTip(x1-x0, y1-y0))
}

// arrowShaftFor chooses the shaft glyph from the run's overall direction: a
// horizontal run is drawn in `-`, a vertical one in `|`, a positive-slope
// diagonal in `\` and a negative-slope one in `/`.
func arrowShaftFor(dx, dy int) rune {
	adx, ady := abs(dx), abs(dy)
	switch {
	case ady == 0:
		return arrowShaftH
	case adx == 0:
		return arrowShaftV
	case dx*dy > 0:
		return arrowShaftDiag
	default:
		return arrowShaftDiagAlt
	}
}

// arrowTip chooses the head glyph from the run's direction: an exact horizontal
// or vertical run gets a pointed box-drawing-free tip, anything else the
// conventional asterisk.
func arrowTip(dx, dy int) rune {
	switch {
	case dy == 0 && dx > 0:
		return arrowHeadRight
	case dy == 0 && dx < 0:
		return arrowHeadLeft
	case dx == 0 && dy > 0:
		return arrowHeadDown
	case dx == 0 && dy < 0:
		return arrowHeadUp
	default:
		return arrowHeadDiag
	}
}

// Polyline draws a connected sequence of straight runs through pts. Fewer than
// two points draws nothing (a single point is not a line).
func (l *Layer) Polyline(pts []Point) {
	for i := 1; i < len(pts); i++ {
		l.Line(pts[i-1].X, pts[i-1].Y, pts[i].X, pts[i].Y)
	}
}

// Bar draws a proportional bar in the rectangle [x, x+width) on row y: filled is
// the value, total the scale. The fill occupies round(width*filled/total) cells
// and the remainder is barEmpty, so the bar's total length is always `width` and
// two bars can be compared by eye. A non-positive total fills nothing (there is
// no proportion without a scale); filled is clamped into [0, total].
func (l *Layer) Bar(x, y, width, filled, total int, fill rune) {
	if width <= 0 {
		return
	}
	if fill == 0 {
		fill = barFull
	}
	frac := 0
	if total > 0 {
		if filled < 0 {
			filled = 0
		}
		if filled > total {
			filled = total
		}
		// Round to the nearest cell so a half-full bar does not always round down.
		frac = (width*filled + total/2) / total
	}
	if frac > width {
		frac = width
	}
	for i := 0; i < width; i++ {
		if i < frac {
			l.Set(x+i, y, fill)
			continue
		}
		l.Set(x+i, y, barEmpty)
	}
}

// Grid draws a w×h cell lattice with its top-left corner at (x, y), a stroke
// every stepX columns and stepY rows. A non-positive step is treated as "no
// lines in that direction". The lattice's outer edge is drawn too, so the grid
// is a closed frame rather than a set of floating rules.
func (l *Layer) Grid(x, y, w, h, stepX, stepY int, double bool) {
	if w <= 0 || h <= 0 {
		return
	}
	hStroke, vStroke := boxH, boxV
	if double {
		hStroke, vStroke = doubleH, doubleV
	}
	// Interior verticals.
	if stepX > 0 {
		for xx := x; xx < x+w; xx += stepX {
			l.VFill(xx, y, h, vStroke)
		}
	}
	// Interior horizontals.
	if stepY > 0 {
		for yy := y; yy < y+h; yy += stepY {
			l.HFill(x, yy, w, hStroke)
		}
	}
	// The crossings, last, so they are not overwritten by either stroke.
	if stepX > 0 && stepY > 0 {
		for yy := y; yy < y+h; yy += stepY {
			for xx := x; xx < x+w; xx += stepX {
				l.Set(xx, yy, gridCross)
			}
		}
	}
}

// Legend draws a list of "marker label" entries in a column starting at (x, y):
// the marker in the first displayWidth(marker) cells (padded to a common width),
// two spaces, then the label. It returns the row after the last entry.
func (l *Layer) Legend(x, y int, entries []LegendEntry) int {
	if len(entries) == 0 {
		return y
	}
	markW := 0
	for _, e := range entries {
		mark := e.Marker
		if mark == "" {
			mark = string(legendBullet)
		}
		if w := displayWidth(mark); w > markW {
			markW = w
		}
	}
	for i, e := range entries {
		mark := e.Marker
		if mark == "" {
			mark = string(legendBullet)
		}
		row := y + i
		end := l.Text(x, row, mark)
		for pad := displayWidth(mark); pad < markW; pad++ {
			end = l.Text(end, row, " ")
		}
		l.Text(end+legendGap, row, e.Label)
	}
	return y + len(entries)
}

// legendGap is the space between a legend's marker column and its label.
const legendGap = 2

// LegendEntry is one row of a Legend: a marker glyph and the text it explains.
type LegendEntry struct {
	Marker string
	Label  string
}

// abs is the integer absolute value.
func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// ---- Canvas-level forwarding of the primitives. One implementation, one
// paint target: every method below sends to the ACTIVE layer, so a caller can
// draw without naming a layer and a layer can be driven directly. Nothing is
// implemented twice.

// Box draws a titled rectangle on the active layer.
func (c *Canvas) Box(x, y, w, h int, title string) { c.active.Box(x, y, w, h, title) }

// HLine / VLine draw a rule on the active layer.
func (c *Canvas) HLine(x, y, n int, double bool) { c.active.HLine(x, y, n, double) }
func (c *Canvas) VLine(x, y, n int, double bool) { c.active.VLine(x, y, n, double) }

// Line draws a Bresenham run on the active layer.
func (c *Canvas) Line(x0, y0, x1, y1 int) { c.active.Line(x0, y0, x1, y1) }

// Arrow draws an arrow on the active layer.
func (c *Canvas) Arrow(x0, y0, x1, y1 int) { c.active.Arrow(x0, y0, x1, y1) }

// Polyline draws a connected run on the active layer.
func (c *Canvas) Polyline(pts []Point) { c.active.Polyline(pts) }

// Bar draws a proportional bar on the active layer.
func (c *Canvas) Bar(x, y, width, filled, total int, fill rune) {
	c.active.Bar(x, y, width, filled, total, fill)
}

// Grid draws a lattice on the active layer.
func (c *Canvas) Grid(x, y, w, h, stepX, stepY int, double bool) {
	c.active.Grid(x, y, w, h, stepX, stepY, double)
}

// Legend draws a legend column on the active layer, returning the row after it.
func (c *Canvas) Legend(x, y int, entries []LegendEntry) int {
	return c.active.Legend(x, y, entries)
}

// Overlay draws a standalone layer onto the active layer.
func (c *Canvas) Overlay(src *Layer, dx, dy int) { c.active.Overlay(src, dx, dy) }
