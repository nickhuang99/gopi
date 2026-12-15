// dsl.go — the line-oriented script language `gopi tool canvas` reads.
//
// WHY A SCRIPT RATHER THAN A FLAG PER PRIMITIVE. A drawing is a DOCUMENT: fifteen
// primitives, their coordinates and their text, in one order that means
// something (layers, and within a layer, paint order). Expressed as flags that
// document becomes one unreadable line nobody can diff; expressed as lines it is
// text an agent writes, a human reads, and `git diff` shows a change to. One
// word per line, one line per line of the script.
//
// THE ERROR CONTRACT (Rule 15). A script that cannot be drawn is reported with
// ITS LINE NUMBER and the word that failed, and the verb exits non-zero. The
// alternative — a blank canvas and exit 0 — is the worst outcome available here:
// the caller is an agent, it reads "success", and it goes on to place the blank
// picture in a report. Every failure below therefore says `line N: …`.
//
// THE WORDS (one per line; `#` starts a comment):
//
//	size <w> <h>                     canvas size in CELLS
//	layer <name>                     select (creating if new) a layer
//	box <x> <y> <w> <h> [title…]     rectangle, title in the top border
//	hline <x> <y> <n> [--double]     horizontal rule
//	vline <x> <y> <n> [--double]     vertical rule
//	text <x> <y> [--center N|--right N] [text…]
//	line <x0> <y0> <x1> <y1>         Bresenham line
//	arrow <x0> <y0> <x1> <y1>        line with a head at the destination
//	polyline <x0> <y0> <x1> <y1> …   connected runs
//	fill <x> <y> <w> <h> <rune>      solid rectangle
//	bar <x> <y> <w> <value> <total> [fill-rune]
//	grid <x> <y> <w> <h> <step-x> <step-y> [--double]
//	legend <x> <y> <mark>|<label> …
//	clip <x> <y> <w> <h>             restrict the ACTIVE layer
//	unclip                           restore the active layer's clip
//	out <path>                       also write the render to this file
package canvas

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// The DSL's word vocabulary. They are constants because each is a decision
// value: the parser switches on it, the usage page documents it, and a rename
// must reach both (Rule 1).
const (
	WordSize     = "size"
	WordLayer    = "layer"
	WordBox      = "box"
	WordHLine    = "hline"
	WordVLine    = "vline"
	WordText     = "text"
	WordLine     = "line"
	WordArrow    = "arrow"
	WordPolyline = "polyline"
	WordFill     = "fill"
	WordBar      = "bar"
	WordGrid     = "grid"
	WordLegend   = "legend"
	WordClip     = "clip"
	WordUnclip   = "unclip"
	WordOut      = "out"
)

// WordSpec is one row of the vocabulary: the word, the argument shape it takes,
// and the one-line description a reader meets on `gopi tool canvas -h`.
//
// IT IS ONE TABLE WITH THREE CONSUMERS, and that is why it exists: the CLI page
// renders its rows from it, the arity refusal quotes Shape from it, and Words
// (below) is projected from it. Three hand-typed lists would drift — a word could
// be accepted and undocumented, or documented with a shape the parser does not
// accept (Rules 1b/13/14).
type WordSpec struct {
	// Word is the line's first token.
	Word string
	// Shape is the argument layout, as a reader types it.
	Shape string
	// Desc is the one-line description.
	Desc string
}

// WordSpecs is the vocabulary, in the order a page renders it.
var WordSpecs = []WordSpec{
	{WordSize, "w h", "canvas size in cells"},
	{WordLayer, "name", "select (create if new) a layer — later layers paint over earlier ones"},
	{WordBox, "x y w h [title…]", "rectangle, title in the top border"},
	{WordHLine, "x y n [--double]", "horizontal rule"},
	{WordVLine, "x y n [--double]", "vertical rule"},
	{WordText, "x y [--center N|--right N] text…", "text, optionally aligned by CELL width"},
	{WordLine, "x0 y0 x1 y1", "Bresenham line"},
	{WordArrow, "x0 y0 x1 y1", "line, head at the destination"},
	{WordPolyline, "x0 y0 x1 y1 …", "connected runs"},
	{WordFill, "x y w h rune", "solid rectangle"},
	{WordBar, "x y w value total [fill-rune]", "proportional bar — the rest is left visible"},
	{WordGrid, "x y w h step-x step-y [--double]", "cell lattice, crossings drawn last"},
	{WordLegend, "x y <mark>|<label> …", "legend column, marker field padded"},
	{WordClip, "x y w h", "restrict the ACTIVE layer"},
	{WordUnclip, "", "restore the ACTIVE layer's clip"},
	{WordOut, "path", "also write the render to a file"},
}

// Words is the whole vocabulary, projected from WordSpecs so the two can never
// disagree. The order is the table's order.
var Words = func() []string {
	out := make([]string, 0, len(WordSpecs))
	for _, s := range WordSpecs {
		out = append(out, s.Word)
	}
	return out
}()

// The script's flags. `--double` is a stroke choice; `--center`/`--right` carry
// the alignment width, so they take a numeric argument.
const (
	FlagDouble = "--double"
	FlagCenter = "--center"
	FlagRight  = "--right"
	FlagLeft   = "--left"
)

// Script-level defaults. A canvas with no `size` line and no --size is still a
// legitimate empty drawing, so it gets these rather than an error.
const (
	DefaultWidth  = 60
	DefaultHeight = 16
	// commentMarker starts a comment line (or trails a line).
	commentMarker = "#"
	// quoteRune delimits an argument that contains spaces.
	quoteRune = '"'
	// legendSeparator splits a legend argument into marker and label.
	legendSeparator = "|"
	// minArgs* are the arity floors each word is checked against, so a short line
	// is an error naming the count rather than an index panic (Rule 19).
	argCountPair   = 2 // x y
	argCountSize   = 2 // w h
	argCountBox    = 4 // x y w h
	argCountRule   = 3 // x y n
	argCountRun    = 4 // x0 y0 x1 y1
	argCountFill   = 5 // x y w h rune
	argCountBar    = 5 // x y w value total
	argCountGrid   = 6 // x y w h stepx stepy
	argCountClip   = 4 // x y w h
	argCountLegend = 3 // x y entry…
)

// ParseError is one script defect: the line it is on, the word that was being
// read, and what was wrong with it. Line is 1-based; 0 means "not a line" (a
// file-level failure such as an unreadable `out` path).
type ParseError struct {
	Source string
	Line   int
	Word   string
	Detail string
}

// Error renders exactly the shape a caller greps for: `source:line: word: detail`.
func (e *ParseError) Error() string {
	where := e.Source
	if e.Line > 0 {
		where = fmt.Sprintf("%s:%d", e.Source, e.Line)
	}
	if e.Word == "" {
		return fmt.Sprintf("%s: %s", where, e.Detail)
	}
	return fmt.Sprintf("%s: %s: %s", where, e.Word, e.Detail)
}

// errorf builds a ParseError at a known line.
func errorf(src string, line int, word, format string, args ...any) *ParseError {
	return &ParseError{Source: src, Line: line, Word: word, Detail: fmt.Sprintf(format, args...)}
}

// Document is a parsed script: the canvas it built and the optional path its
// `out` line named.
type Document struct {
	// Canvas is the drawing. It is never nil, even for an empty script.
	Canvas *Canvas
	// Out is the file the script asked the render to be written to ("" = none).
	Out string
	// LayerOrder is the paint order, for diagnostics and tests.
	LayerOrder []string
}

// Options preset the canvas before the script runs.
type Options struct {
	// Width and Height are used when the script carries no `size` line. Zero
	// means the package defaults; a negative value means "0 cells".
	Width, Height int
}

// Parse reads a script and returns the document it describes.
func Parse(src io.Reader, source string, opt Options) (*Document, error) {
	if source == "" {
		source = "canvas"
	}
	w, h := opt.Width, opt.Height
	if w == 0 {
		w = DefaultWidth
	}
	if h == 0 {
		h = DefaultHeight
	}
	c := New(w, h)
	doc := &Document{Canvas: c}

	sc := bufio.NewScanner(src)
	// A script line can be long (a polyline, a long label); the default 64 KiB
	// token limit is enough, and raising it silently would hide a runaway input.
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		// A COMMENT IS A WHOLE LINE, not a trailing `#`: `#` is a legitimate fill
		// glyph (`fill 0 0 4 2 #`), and an inline comment marker would silently
		// strip it. Quote-awareness would not fix that (`#` stands alone as an
		// argument), so the ambiguity is removed instead of special-cased.
		if strings.HasPrefix(line, commentMarker) {
			continue
		}
		if line == "" {
			continue
		}
		if err := doc.apply(line, source, lineNo); err != nil {
			return nil, err
		}
	}
	if err := sc.Err(); err != nil {
		return nil, errorf(source, lineNo, "", "reading the script: %v", err)
	}
	// The ORDER comes from doc.Canvas, never from the local c: a `size` line
	// REPLACES the canvas, so the variable Parse opened with is not the one the
	// script drew on, and reading it reports the layers of a canvas that was
	// thrown away.
	doc.LayerOrder = doc.Canvas.LayerNames()
	return doc, nil
}

// apply executes one non-empty, comment-stripped line.
func (d *Document) apply(line, source string, lineNo int) error {
	toks, err := tokenize(line, source, lineNo)
	if err != nil {
		return err
	}
	if len(toks) == 0 {
		return nil
	}
	word, args := toks[0], toks[1:]
	var applyErr error
	switch word {
	case WordSize:
		applyErr = d.applySize(args, source, lineNo)
	case WordLayer:
		applyErr = d.applyLayer(args, source, lineNo)
	case WordBox:
		applyErr = d.applyBox(args, source, lineNo)
	case WordHLine:
		applyErr = d.applyRule(args, source, lineNo, false)
	case WordVLine:
		applyErr = d.applyRule(args, source, lineNo, true)
	case WordText:
		applyErr = d.applyText(args, source, lineNo)
	case WordLine:
		applyErr = d.applyLine(args, source, lineNo)
	case WordArrow:
		applyErr = d.applyArrow(args, source, lineNo)
	case WordPolyline:
		applyErr = d.applyPolyline(args, source, lineNo)
	case WordFill:
		applyErr = d.applyFill(args, source, lineNo)
	case WordBar:
		applyErr = d.applyBar(args, source, lineNo)
	case WordGrid:
		applyErr = d.applyGrid(args, source, lineNo)
	case WordLegend:
		applyErr = d.applyLegend(args, source, lineNo)
	case WordClip:
		applyErr = d.applyClip(args, source, lineNo)
	case WordUnclip:
		d.Canvas.Unclip()
	case WordOut:
		applyErr = d.applyOut(args, source, lineNo)
	default:
		return errorf(source, lineNo, word, "unknown word — the vocabulary is: %s", strings.Join(Words, ", "))
	}
	if applyErr != nil {
		return applyErr
	}
	return nil
}

// tokenize splits a line into words, honouring double quotes so a label may
// contain spaces. An unterminated quote is an error, not a silent rest-of-line.
func tokenize(line, source string, lineNo int) ([]string, error) {
	var (
		out  []string
		cur  strings.Builder
		open bool
		inQ  bool
	)
	flush := func() {
		if open {
			out = append(out, cur.String())
			cur.Reset()
			open = false
		}
	}
	for _, r := range line {
		switch {
		case r == quoteRune:
			inQ = !inQ
			open = true
		case (r == ' ' || r == '\t') && !inQ:
			flush()
		default:
			cur.WriteRune(r)
			open = true
		}
	}
	if inQ {
		return nil, errorf(source, lineNo, "", "unterminated %q — a quoted argument must close on the same line", string(quoteRune))
	}
	flush()
	return out, nil
}

// intAt parses the i'th argument as an integer, naming the word and the
// argument's position when it is not one.
func intAt(args []string, i int, word, source string, lineNo int) (int, error) {
	if i >= len(args) {
		return 0, errorf(source, lineNo, word, "needs argument %d, got %d", i+1, len(args))
	}
	n, err := strconv.Atoi(args[i])
	if err != nil {
		return 0, errorf(source, lineNo, word, "argument %d is %q, not a whole number of cells", i+1, args[i])
	}
	return n, nil
}

// intsAt parses n consecutive integer arguments starting at index from.
func intsAt(args []string, from, n int, word, source string, lineNo int) ([]int, error) {
	if len(args) < from+n {
		return nil, errorf(source, lineNo, word, "needs %d arguments (%s), got %d", from+n, wordShape(word), len(args))
	}
	out := make([]int, 0, n)
	for i := 0; i < n; i++ {
		v, err := intAt(args, from+i, word, source, lineNo)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// runeAt parses a one-glyph argument; an empty or multi-rune argument is
// refused rather than silently truncated to its first rune.
func runeAt(args []string, i int, word, source string, lineNo int) (rune, error) {
	if i >= len(args) {
		return 0, errorf(source, lineNo, word, "needs argument %d (a single glyph)", i+1)
	}
	rs := []rune(args[i])
	if len(rs) != 1 {
		return 0, errorf(source, lineNo, word, "argument %d is %q — it must be exactly one glyph", i+1, args[i])
	}
	return rs[0], nil
}

// hasFlag reports whether a flag argument is present anywhere in args.
func hasFlag(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}

// dropFlags removes every flag-shaped argument, so the positional reads are not
// shifted by a flag the caller wrote in the middle of a line.
func dropFlags(args []string) []string {
	out := make([]string, 0, len(args))
	for _, a := range args {
		if strings.HasPrefix(a, "--") && a != FlagDouble && a != FlagLeft {
			continue
		}
		if a == FlagDouble || a == FlagLeft {
			continue
		}
		out = append(out, a)
	}
	return out
}

// wordShape answers the argument layout for a word ("" when none is declared),
// read from WordSpecs — the same table the page renders, so an arity refusal and
// the documentation cannot describe different shapes.
func wordShape(word string) string {
	for _, spec := range WordSpecs {
		if spec.Word == word {
			return spec.Shape
		}
	}
	return ""
}

func (d *Document) applySize(args []string, source string, lineNo int) error {
	nums, err := intsAt(args, 0, argCountSize, WordSize, source, lineNo)
	if err != nil {
		return err
	}
	if nums[0] < 0 || nums[1] < 0 {
		return errorf(source, lineNo, WordSize, "a canvas cannot be %dx%d cells — a size is a count, never negative", nums[0], nums[1])
	}
	d.Canvas = New(nums[0], nums[1])
	return nil
}

func (d *Document) applyLayer(args []string, source string, lineNo int) error {
	name := strings.Join(args, " ")
	if name == "" {
		return errorf(source, lineNo, WordLayer, "needs a layer name")
	}
	d.Canvas.Layer(name)
	return nil
}

func (d *Document) applyBox(args []string, source string, lineNo int) error {
	nums, err := intsAt(args, 0, argCountBox, WordBox, source, lineNo)
	if err != nil {
		return err
	}
	title := strings.Join(args[argCountBox:], " ")
	d.Canvas.Box(nums[0], nums[1], nums[2], nums[3], title)
	return nil
}

func (d *Document) applyRule(args []string, source string, lineNo int, vertical bool) error {
	word := WordHLine
	if vertical {
		word = WordVLine
	}
	pos := dropFlags(args)
	nums, err := intsAt(pos, 0, argCountRule, word, source, lineNo)
	if err != nil {
		return err
	}
	double := hasFlag(args, FlagDouble)
	if vertical {
		d.Canvas.VLine(nums[0], nums[1], nums[2], double)
		return nil
	}
	d.Canvas.HLine(nums[0], nums[1], nums[2], double)
	return nil
}

func (d *Document) applyText(args []string, source string, lineNo int) error {
	x, err := intAt(args, 0, WordText, source, lineNo)
	if err != nil {
		return err
	}
	y, err := intAt(args, 1, WordText, source, lineNo)
	if err != nil {
		return err
	}
	align := AlignLeft
	width := 0
	rest := args[2:]
	for len(rest) > 0 {
		switch rest[0] {
		case FlagLeft:
			rest = rest[1:]
			continue
		case FlagCenter, FlagRight:
			if len(rest) < 2 {
				return errorf(source, lineNo, WordText, "%s needs the width it aligns inside", rest[0])
			}
			w, convErr := strconv.Atoi(rest[1])
			if convErr != nil {
				return errorf(source, lineNo, WordText, "%s takes a width, got %q", rest[0], rest[1])
			}
			width = w
			align = AlignCenter
			if rest[0] == FlagRight {
				align = AlignRight
			}
			rest = rest[2:]
			continue
		}
		break
	}
	txt := strings.Join(rest, " ")
	if align == AlignLeft {
		d.Canvas.Text(x, y, txt)
		return nil
	}
	d.Canvas.TextAlign(x, y, width, align, txt)
	return nil
}

func (d *Document) applyLine(args []string, source string, lineNo int) error {
	nums, err := intsAt(args, 0, argCountRun, WordLine, source, lineNo)
	if err != nil {
		return err
	}
	d.Canvas.Line(nums[0], nums[1], nums[2], nums[3])
	return nil
}

func (d *Document) applyArrow(args []string, source string, lineNo int) error {
	nums, err := intsAt(args, 0, argCountRun, WordArrow, source, lineNo)
	if err != nil {
		return err
	}
	d.Canvas.Arrow(nums[0], nums[1], nums[2], nums[3])
	return nil
}

func (d *Document) applyPolyline(args []string, source string, lineNo int) error {
	if len(args) < argCountRun {
		return errorf(source, lineNo, WordPolyline, "needs at least two points (x0 y0 x1 y1), got %d argument(s)", len(args))
	}
	if len(args)%argCountPair != 0 {
		return errorf(source, lineNo, WordPolyline, "takes coordinate PAIRS — %d arguments is not a whole number of points", len(args))
	}
	nums, err := intsAt(args, 0, len(args), WordPolyline, source, lineNo)
	if err != nil {
		return err
	}
	pts := make([]Point, 0, len(nums)/argCountPair)
	for i := 0; i+1 < len(nums); i += argCountPair {
		pts = append(pts, Point{X: nums[i], Y: nums[i+1]})
	}
	d.Canvas.Polyline(pts)
	return nil
}

func (d *Document) applyFill(args []string, source string, lineNo int) error {
	nums, err := intsAt(args, 0, argCountFill-1, WordFill, source, lineNo)
	if err != nil {
		return err
	}
	r, err := runeAt(args, argCountFill-1, WordFill, source, lineNo)
	if err != nil {
		return err
	}
	d.Canvas.Fill(nums[0], nums[1], nums[2], nums[3], r)
	return nil
}

func (d *Document) applyBar(args []string, source string, lineNo int) error {
	nums, err := intsAt(args, 0, argCountBar, WordBar, source, lineNo)
	if err != nil {
		return err
	}
	fill := rune(0)
	if len(args) > argCountBar {
		r, rErr := runeAt(args, argCountBar, WordBar, source, lineNo)
		if rErr != nil {
			return rErr
		}
		fill = r
	}
	d.Canvas.Bar(nums[0], nums[1], nums[2], nums[3], nums[4], fill)
	return nil
}

func (d *Document) applyGrid(args []string, source string, lineNo int) error {
	pos := dropFlags(args)
	nums, err := intsAt(pos, 0, argCountGrid, WordGrid, source, lineNo)
	if err != nil {
		return err
	}
	d.Canvas.Grid(nums[0], nums[1], nums[2], nums[3], nums[4], nums[5], hasFlag(args, FlagDouble))
	return nil
}

func (d *Document) applyLegend(args []string, source string, lineNo int) error {
	if len(args) < argCountLegend {
		return errorf(source, lineNo, WordLegend, "needs x, y and at least one <mark>|<label> entry")
	}
	x, err := intAt(args, 0, WordLegend, source, lineNo)
	if err != nil {
		return err
	}
	y, err := intAt(args, 1, WordLegend, source, lineNo)
	if err != nil {
		return err
	}
	entries := make([]LegendEntry, 0, len(args)-argCountLegend)
	for _, a := range args[argCountLegend-1:] {
		mark, label, found := strings.Cut(a, legendSeparator)
		if !found {
			return errorf(source, lineNo, WordLegend, "entry %q carries no %q — the shape is <mark>|<label>", a, legendSeparator)
		}
		entries = append(entries, LegendEntry{Marker: mark, Label: label})
	}
	d.Canvas.Legend(x, y, entries)
	return nil
}

func (d *Document) applyClip(args []string, source string, lineNo int) error {
	nums, err := intsAt(args, 0, argCountClip, WordClip, source, lineNo)
	if err != nil {
		return err
	}
	d.Canvas.Clip(nums[0], nums[1], nums[2], nums[3])
	return nil
}

func (d *Document) applyOut(args []string, source string, lineNo int) error {
	if len(args) == 0 {
		return errorf(source, lineNo, WordOut, "needs a path")
	}
	path := strings.Join(args, " ")
	if path == "" {
		return errorf(source, lineNo, WordOut, "the path is empty")
	}
	d.Out = path
	return nil
}

// WriteOut writes the render to the path an `out` line named, creating the file
// with the render's bytes. It is the ONE side effect a script may ask for, and
// it reports a failure with the path it could not write (never silently).
func (d *Document) WriteOut() error {
	if d.Out == "" {
		return nil
	}
	if err := os.WriteFile(d.Out, []byte(d.Canvas.Render()), outFileMode); err != nil {
		return &ParseError{Detail: fmt.Sprintf("cannot write out %q: %v", d.Out, err)}
	}
	return nil
}

// outFileMode is the permission a script-written render gets: an ordinary text
// file, no execute bit and nothing group- or world-writable.
const outFileMode = 0o644
