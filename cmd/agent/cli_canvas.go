package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/nickhuang99/gopi/internal/canvas"
	"github.com/nickhuang99/gopi/internal/lineedit"
)

// cli_canvas.go — the `gopi tool canvas` verb: draw a character canvas from a
// line-oriented script and print it.
//
// WHY THIS VERB EXISTS. A picture of a LAYOUT — a map, a flow, a boxed table, a
// legend beside a diagram — had no character-side surface in this binary at all.
// `text2img` renders TEXT to a PNG (right when the reader is a vision model,
// wrong when the reader is a terminal that holds no CJK font, and useless as
// something to `git diff`). Meanwhile the agent's own answers are text, so a
// layout it wants to show had to be hand-typed as escaped lines — which is
// exactly where a CJK label shifts every column to its right, because the
// hand-typing counts runes and the terminal counts cells.
//
// Every width decision therefore belongs to internal/lineedit (the repo's ONE
// measurement) and every draw goes through internal/canvas's Set, which owns the
// continuation-cell rule. This file contributes no geometry of its own: it reads
// a script, hands it to that package, prints the render.
//
// ZERO NEW LLM TOOLS (PROJECT.md Rule 3): this is a CLI verb on the existing
// binary surface, reached through bash, not a tool the model calls.
//
// THE ERROR CONTRACT IS THE INTERFACE (Rule 15). A script defect exits non-zero
// and prints `file:line: word: detail` on stderr. An agent driving this through
// bash reads the exit status; a blank canvas with exit 0 would be read as
// success and pasted into a report.

const (
	// canvasUsageHead is the interface plus the primitive list. The VOCABULARY
	// below it is rendered from canvas.Words at init (see canvasUsage), never
	// typed twice, so a word cannot be documented without being accepted, or
	// accepted without being documented.
	// canvasOutLinePrefix introduces the confirmation printed when the script's
	// `out` line wrote a file, so a caller in bash can grep it.
	canvasOutLinePrefix = "wrote "
	// canvasSizeFlag is the one flag: a default size for a script that declares
	// none of its own.
	canvasSizeFlag = "--size"
	// canvasSizeSep splits the WxH spelling.
	canvasSizeSep = "x"
	// canvasStdinOperand / canvasHelpFlag are the two operands that are not
	// paths.
	canvasStdinOperand = "-"
	canvasHelpFlag     = "--help"
	canvasHelpShort    = "-h"
	// canvasExitUsage / canvasExitError are the two failure statuses: a misuse
	// of the command (2) and a script that could not be drawn (1).
	canvasExitUsage = 2
	canvasExitError = 1
	// canvasJSONFlag asks for the machine-readable form instead of the render:
	// {"width":W,"height":H,"lines":[...]}. It exists because the render's own
	// frame — trailing-space trimming, the border columns — is a HUMAN reading
	// of the picture, while a consumer needs the exact cell grid including the
	// padding it is about to be laid into.
	canvasJSONFlag = "--json"
	// canvasWordCountFloor refuses a usage page that lost its vocabulary: the
	// example above is worth nothing if the words that reach each primitive are
	// not printed, and an empty list would read as "no words".
	canvasWordCountFloor = 10
)

// canvasUsageHead is the fixed half of the page: the synopsis, the two flags,
// and the one script-level note that is not a word (quoting). It is a VAR, not a
// const, because the default size it prints is derived from
// canvas.DefaultWidth/DefaultHeight — the page must not type a second copy of a
// number the package owns (Rule 13).
var canvasUsageHead = "usage: gopi tool canvas [--size WxH] [FILE|-]\n" +
	"  draws a character canvas from a line-oriented script (FILE, or stdin when\n" +
	"  FILE is `-` or omitted) and prints it. Every column is measured in CELLS\n" +
	"  (a CJK glyph spends two), so wide text keeps its borders aligned.\n" +
	"\n" +
	"  --size WxH   canvas size in cells when the script carries no `size` line\n" +
	"               (default " + strconv.Itoa(canvas.DefaultWidth) + "x" + strconv.Itoa(canvas.DefaultHeight) + ")\n" +
	"  --json       print {\"width\":W,\"height\":H,\"lines\":[\u2026]} instead of the\n" +
	"               render — the same cells, padded to W, for a consumer\n" +
	"  -h, --help   this page\n" +
	"\n" +
	"script: one word per line, `#` starts a COMMENT LINE (whole line only, so\n" +
	"`#` stays usable as a fill glyph); a label with spaces may be quoted.\n"

// canvasUsage is the page: the head above plus the vocabulary RENDERED from
// canvas.WordSpecs — the same table the parser accepts and the refusals quote.
// Rendering it is what makes "documented" and "accepted" one property instead of
// two lists kept in step by hand (Rules 1b/13/14).
var canvasUsage = renderCanvasUsage()

// renderCanvasUsage lays the vocabulary out in two columns: the word, its shape,
// then its description, with the shape column padded to the table's own widest
// entry (never to a hand-typed number that goes stale the day a word is added).
func renderCanvasUsage() string {
	// The column is measured in CELLS through internal/lineedit — the repo's ONE
	// width definition, and the very measurement a wide glyph in a shape or a
	// description will move. len() would count bytes and misalign every row whose
	// form contains a CJK example.
	width := 0
	for _, spec := range canvas.WordSpecs {
		if n := lineedit.DisplayWidth(canvasWordForm(spec)); n > width {
			width = n
		}
	}
	var b strings.Builder
	b.WriteString(canvasUsageHead)
	for _, spec := range canvas.WordSpecs {
		form := canvasWordForm(spec)
		b.WriteString("  ")
		b.WriteString(form)
		for pad := lineedit.DisplayWidth(form); pad < width; pad++ {
			b.WriteString(" ")
		}
		b.WriteString(canvasUsageDescGap)
		b.WriteString(spec.Desc)
		b.WriteString("\n")
	}
	b.WriteString("\nexample:\n  printf 'size 30 4\\nbox 0 0 30 4 华东\\ntext 2 1 徐州\\narrow 10 2 25 2\\n' | gopi tool canvas\n")
	return b.String()
}

// canvasUsageDescGap separates the padded shape column from the description.
const canvasUsageDescGap = "  "

// canvasWordForm is one vocabulary row's left column: the word and its shape.
func canvasWordForm(spec canvas.WordSpec) string {
	if spec.Shape == "" {
		return spec.Word
	}
	return spec.Word + " " + spec.Shape
}

// isCanvasSubcommand is the argv predicate; like every other subcommand it
// consumes the rest of argv and handles its own exit.
func isCanvasSubcommand(args []string) bool {
	if len(args) == 0 || args[0] != CliVerbCanvas {
		return false
	}
	os.Exit(runCanvasSubcommand(args[1:]))
	return true
}

// runCanvasSubcommand parses the operands, draws, prints.
func runCanvasSubcommand(args []string) int {
	opt := canvas.Options{}
	src := ""
	asJSON := false
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == canvasJSONFlag:
			asJSON = true
		case a == canvasHelpShort || a == canvasHelpFlag:
			fmt.Println(canvasUsage)
			return 0
		case a == canvasSizeFlag:
			if i+1 >= len(args) {
				fmt.Fprintf(os.Stderr, "gopi tool canvas: %s needs a WxH size\n\n%s\n", canvasSizeFlag, canvasUsage)
				return canvasExitUsage
			}
			w, h, err := parseCanvasSize(args[i+1])
			if err != nil {
				fmt.Fprintf(os.Stderr, "gopi tool canvas: %v\n", err)
				return canvasExitUsage
			}
			opt.Width, opt.Height = w, h
			i++
		case strings.HasPrefix(a, canvasSizeFlag+separatorEquals):
			w, h, err := parseCanvasSize(strings.TrimPrefix(a, canvasSizeFlag+separatorEquals))
			if err != nil {
				fmt.Fprintf(os.Stderr, "gopi tool canvas: %v\n", err)
				return canvasExitUsage
			}
			opt.Width, opt.Height = w, h
		case strings.HasPrefix(a, "-") && a != canvasStdinOperand:
			fmt.Fprintf(os.Stderr, "gopi tool canvas: unknown flag %q\n\n%s\n", a, canvasUsage)
			return canvasExitUsage
		default:
			if src != "" {
				fmt.Fprintf(os.Stderr, "gopi tool canvas: takes ONE script operand, got %q and %q\n", src, a)
				return canvasExitUsage
			}
			src = a
		}
	}

	in, name, closeIn, err := openCanvasScript(src)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gopi tool canvas: %v\n", err)
		return canvasExitError
	}
	defer closeIn()

	doc, err := canvas.Parse(in, name, opt)
	if err != nil {
		// The error already carries `source:line: word: detail`; printing it
		// verbatim is what makes the refusal actionable rather than a shrug.
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return canvasExitError
	}
	if asJSON {
		if err := writeCanvasJSON(os.Stdout, doc.Canvas); err != nil {
			fmt.Fprintf(os.Stderr, "gopi tool canvas: %v\n", err)
			return canvasExitError
		}
	} else {
		fmt.Print(doc.Canvas.Render())
	}
	if err := doc.WriteOut(); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return canvasExitError
	}
	if doc.Out != "" {
		fmt.Printf("%s%s\n", canvasOutLinePrefix, doc.Out)
	}
	return 0
}

// canvasJSONDoc is the machine-readable form of a canvas: the size in cells and
// one entry per row, each padded to W so a consumer that lays the array into a
// fixed grid does not have to re-measure anything itself. The rows come from
// RenderLines (the SAME composite the human render walks), and only the trailing
// trim is undone here — that trim is a reading convenience, and a JSON consumer
// that received pre-trimmed rows would have to guess the width again, which is
// the very measurement this package exists to own.
type canvasJSONDoc struct {
	Width  int      `json:"width"`
	Height int      `json:"height"`
	Lines  []string `json:"lines"`
}

func writeCanvasJSON(w io.Writer, c *canvas.Canvas) error {
	rows := c.RenderLines()
	lines := make([]string, len(rows))
	for i, row := range rows {
		lines[i] = padToCells(row, c.W)
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(canvasJSONDoc{Width: c.W, Height: c.H, Lines: lines})
}

// padToCells right-pads a row to exactly width CELLS. It pads by CELL count
// through internal/lineedit, never by byte or rune count: a row holding wide
// glyphs needs fewer pad runes than the cells it is short, and len()-based
// padding would leave the grid ragged.
func padToCells(row string, width int) string {
	gap := width - lineedit.DisplayWidth(row)
	if gap <= 0 {
		return row
	}
	return row + strings.Repeat(" ", gap)
}

// openCanvasScript resolves the script operand: "" or "-" reads stdin, anything
// else is a path. It returns the readable stream, the NAME to put in an error
// (so `file:line:` names the file the reader is looking at, or `stdin`), and the
// closer.
func openCanvasScript(src string) (in *os.File, name string, closeIn func(), err error) {
	if src == "" || src == canvasStdinOperand {
		return os.Stdin, canvasStdinName, func() {}, nil
	}
	f, openErr := os.Open(src)
	if openErr != nil {
		return nil, "", func() {}, fmt.Errorf("cannot read the script: %w", openErr)
	}
	// The close of a read-only script file is unreportable by contract: the
	// caller's own read surfaces a broken script, so a close error here has
	// no distinct outcome to report.
	return f, src, func() { _ = f.Close() }, nil //stylegate:ignore the caller is the one reading; its own read reports a broken script
}

// canvasStdinName is what a script read from stdin is called in a refusal.
const canvasStdinName = "stdin"

// separatorEquals is the `--flag=value` spelling's separator.
const separatorEquals = "="

// parseCanvasSize reads a WxH size. Both halves must be whole, non-negative
// numbers: a size is a COUNT of cells, and a half-readable one is refused with
// the spelling it got rather than silently defaulted (Rule 15).
func parseCanvasSize(spec string) (int, int, error) {
	w, h, found := strings.Cut(spec, canvasSizeSep)
	if !found {
		return 0, 0, fmt.Errorf("%s wants W%stH (for example 40x12), got %q", canvasSizeFlag, canvasSizeSep, spec)
	}
	wi, errW := strconv.Atoi(strings.TrimSpace(w))
	hi, errH := strconv.Atoi(strings.TrimSpace(h))
	if errW != nil || errH != nil {
		return 0, 0, fmt.Errorf("%s wants two whole numbers, got %q", canvasSizeFlag, spec)
	}
	if wi < 0 || hi < 0 {
		return 0, 0, fmt.Errorf("%s is a count of cells and cannot be negative, got %q", canvasSizeFlag, spec)
	}
	return wi, hi, nil
}
