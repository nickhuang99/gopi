package tools

// capture_grid.go — the coordinate grid overlaid on a captured screenshot
// (`gopi tool capture --grid PX` and the screen_capture tool's `grid_px` arg).
//
// WHY A GRID: a vision model asked for direct pixel coordinates of a button is
// unreliable (measured median error 132px on 19 screens). Asking for a CELL +
// relative position inside that cell and converting locally is accurate (21.6px
// median), because the conversion does not depend on the model's hallucinated
// image dimensions. This file owns the drawing and the cell→px conversion so
// the CLI, the tool and the tests share ONE implementation.

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"strconv"

	"github.com/nickhuang99/gopi/internal/config"
	"github.com/nickhuang99/gopi/internal/scratch"
	"github.com/nickhuang99/gopi/internal/text2img"
)

// cropDumpPrefix is the capture-class family prefix a default-named crop PNG
// lands under (`crop-<unix>.dump.png` in the capture scratch class directory).
const cropDumpPrefix = "crop-"

const (
	// CaptureGridLineRGB is the grid line colour (cyan-blue).
	CaptureGridLineRGBRed   = 0
	CaptureGridLineRGBGreen = 200
	CaptureGridLineRGBBlue  = 255

	// CaptureGridLabelFontPx is the label font size in px (13 as measured best).
	CaptureGridLabelFontPx = 13
	// CaptureGridLabelPadX / PadY pad the black label background around text.
	CaptureGridLabelPadX = 2
	CaptureGridLabelPadY = 1
	// CaptureGridLineAlpha is the line opacity (255 = opaque). Lines are drawn
	// with a light blend so the screenshot underneath stays readable.
	CaptureGridLineAlpha = 180
)

// CaptureGridMeta is the JSON `grid` object of a capture made with --grid.
type CaptureGridMeta struct {
	Cell int `json:"cell"`
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

// DrawCaptureGrid overlays a 0-based coordinate grid on img: thin lines every
// cell px, column numbers along the top edge, row numbers along the left edge,
// black-backed yellow labels. Returns the number of pixels changed (0 = the
// image was too small for any cell and nothing was drawn, an error rather than
// a silent no-op).
func DrawCaptureGrid(img *image.RGBA, cell int) (CaptureGridMeta, int, error) {
	if cell < 1 {
		return CaptureGridMeta{}, 0, fmt.Errorf("grid cell %d px is not a positive size", cell)
	}
	b := img.Bounds()
	W, H := b.Dx(), b.Dy()
	if W <= 0 || H <= 0 {
		return CaptureGridMeta{}, 0, fmt.Errorf("grid: empty image %dx%d", W, H)
	}
	cols := (W + cell - 1) / cell
	rows := (H + cell - 1) / cell
	changed := 0
	line := color.RGBA{R: CaptureGridLineRGBRed, G: CaptureGridLineRGBGreen, B: CaptureGridLineRGBBlue, A: CaptureGridLineAlpha}

	put := func(x, y int) {
		if x < b.Min.X || x >= b.Max.X || y < b.Min.Y || y >= b.Max.Y {
			return
		}
		base := img.RGBAAt(x, y)
		if base.R == line.R && base.G == line.G && base.B == line.B {
			return
		}
		// Alpha-blend the line over the screenshot.
		a := int(line.A)
		img.SetRGBA(x, y, color.RGBA{
			R: uint8((int(base.R)*(255-a) + int(line.R)*a) / 255),
			G: uint8((int(base.G)*(255-a) + int(line.G)*a) / 255),
			B: uint8((int(base.B)*(255-a) + int(line.B)*a) / 255),
			A: 255,
		})
		changed++
	}
	// Vertical lines.
	for c := 0; c <= cols; c++ {
		x := c * cell
		if x >= W {
			x = W - 1
		}
		for y := 0; y < H; y++ {
			put(x, y)
		}
	}
	// Horizontal lines.
	for r := 0; r <= rows; r++ {
		y := r * cell
		if y >= H {
			y = H - 1
		}
		for x := 0; x < W; x++ {
			put(x, y)
		}
	}

	// Labels: black background + yellow text via the shared annotator.
	labelInk := text2img.Ink{R: 255, G: 255, B: 0}
	fillBlack := color.RGBA{R: 0, G: 0, B: 0, A: 255}
	fillBoxLocal := func(x0, y0, w, h int) {
		if x0 < 0 {
			x0 = 0
		}
		if y0 < 0 {
			y0 = 0
		}
		if x0+w > W {
			w = W - x0
		}
		if y0+h > H {
			h = H - y0
		}
		for y := y0; y < y0+h; y++ {
			for x := x0; x < x0+w; x++ {
				base := img.RGBAAt(x, y)
				if base != fillBlack {
					changed++
				}
				img.SetRGBA(x, y, fillBlack)
			}
		}
	}
	drawLabel := func(text string, x0, y0 int) {
		cw := len(text) * text2img.CellWidth(CaptureGridLabelFontPx)
		ch := text2img.FontScale(CaptureGridLabelFontPx)
		fillBoxLocal(x0-CaptureGridLabelPadX, y0-CaptureGridLabelPadY, cw+2*CaptureGridLabelPadX, ch+2*CaptureGridLabelPadY)
		baseline := float64(y0) + float64(CaptureGridLabelFontPx)
		inked := text2img.DrawText(img, text, float64(x0), baseline, CaptureGridLabelFontPx, "", labelInk)
		changed += inked
	}
	for c := 0; c < cols; c++ {
		drawLabel(strconv.Itoa(c), c*cell+2, CaptureGridLabelPadY+1)
	}
	for r := 0; r < rows; r++ {
		drawLabel(strconv.Itoa(r), CaptureGridLabelPadX+1, r*cell+CaptureGridLabelPadY+1)
	}
	// DrawText's internal chain writes directly; recount is not needed for the
	// refusal below — drawing lines/labels on a non-empty image always changed
	// something.
	if changed == 0 {
		return CaptureGridMeta{Cell: cell, Cols: cols, Rows: rows}, 0,
			fmt.Errorf("grid: %dpx cells over %dx%d changed 0 pixels — refusing", cell, W, H)
	}
	return CaptureGridMeta{Cell: cell, Cols: cols, Rows: rows}, changed, nil
}

// GridCellToPx converts a 0-based cell + in-cell relative position (0..1) into
// the original image's pixel coordinates. This is the ONE formula the grid
// prompt and tests share (C3 R9 REL 0.65,0.55 with 40px cells → (146, 382)).
func GridCellToPx(col, row int, fx, fy float64, cell int) (x, y float64) {
	return (float64(col) + fx) * float64(cell), (float64(row) + fy) * float64(cell)
}

// CaptureCrop represents the --crop X,Y,W,H rectangle of vision_analyze.
type CaptureCrop struct {
	X, Y, W, H int
}

// ParseVisionCrop parses the "X,Y,W,H" spelling of --crop.
func ParseVisionCrop(s string) (CaptureCrop, error) {
	var c CaptureCrop
	vals := splitCommaInts(s)
	if len(vals) != 4 {
		return c, fmt.Errorf("crop %q is not X,Y,W,H (want four non-negative integers, e.g. 100,200,160,160)", s)
	}
	for _, v := range vals {
		if v < 0 {
			return c, fmt.Errorf("crop %q has a negative component", s)
		}
	}
	if vals[2] < 1 || vals[3] < 1 {
		return c, fmt.Errorf("crop %q width/height must be >= 1", s)
	}
	c = CaptureCrop{X: vals[0], Y: vals[1], W: vals[2], H: vals[3]}
	return c, nil
}

func splitCommaInts(s string) []int {
	out := []int{}
	cur := 0
	digits := 0
	neg := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch == ',':
			if digits == 0 {
				return nil
			}
			if neg {
				cur = -cur
			}
			out = append(out, cur)
			cur, digits, neg = 0, 0, false
		case ch == '-':
			if digits != 0 || neg {
				return nil
			}
			neg = true
		case ch >= '0' && ch <= '9':
			cur = cur*10 + int(ch-'0')
			digits++
		default:
			return nil
		}
	}
	if digits == 0 {
		return nil
	}
	if neg {
		cur = -cur
	}
	out = append(out, cur)
	return out
}

// CropAndZoomTag is the JSON-serialisable description of the crop transform
// applied to a vision_analyze request: the region in original-image px, the
// zoom factor, and the cropped PNG path (in the scratch capture dir).
type CropTransformResult struct {
	CropX int `json:"crop_x"`
	CropY int `json:"crop_y"`
	CropW int `json:"crop_w"`
	CropH int `json:"crop_h"`
	Zoom  int `json:"zoom"`
	Path  string
}

// CropAndZoomImage decodes PNG at inPath, crops c (refused if outside the
// image), upscales by zoom (nearest neighbour — deterministic pixel mapping for
// coordinate work), encodes PNG and writes it to outPath (scratch dir when "").
func CropAndZoomImage(inPath string, c CaptureCrop, zoom int, outPath string) (CropTransformResult, error) {
	if zoom < 1 {
		return CropTransformResult{}, fmt.Errorf("zoom %d must be >= 1", zoom)
	}
	f, err := os.Open(inPath)
	if err != nil {
		return CropTransformResult{}, fmt.Errorf("crop: open %s: %w", inPath, err)
	}
	src, err := png.Decode(f)
	closeErr := f.Close()
	if err != nil {
		return CropTransformResult{}, fmt.Errorf("crop: decode %s: %w", inPath, err)
	}
	if closeErr != nil {
		return CropTransformResult{}, fmt.Errorf("crop: close %s: %w", inPath, closeErr)
	}
	W, H := src.Bounds().Dx(), src.Bounds().Dy()
	if c.W < 1 || c.H < 1 || c.X < 0 || c.Y < 0 || c.X+c.W > W || c.Y+c.H > H {
		return CropTransformResult{}, fmt.Errorf("crop %d,%d,%d,%d is outside the %dx%d image",
			c.X, c.Y, c.W, c.H, W, H)
	}
	dst := image.NewRGBA(image.Rect(0, 0, c.W*zoom, c.H*zoom))
	for y := 0; y < c.H*zoom; y++ {
		sy := c.Y + y/zoom
		for x := 0; x < c.W*zoom; x++ {
			sx := c.X + x/zoom
			dst.Set(x, y, src.At(sx, sy))
		}
	}
	if outPath == "" {
		outPath, err = scratch.CaptureDumpFile(cropDumpPrefix)
		if err != nil {
			return CropTransformResult{}, fmt.Errorf("crop: %w", err)
		}
	}
	out, err := os.Create(outPath)
	if err != nil {
		return CropTransformResult{}, fmt.Errorf("crop: create %s: %w", outPath, err)
	}
	if err := png.Encode(out, dst); err != nil {
		if cerr := out.Close(); cerr != nil {
			return CropTransformResult{}, fmt.Errorf("crop: encode %s: %w (close: %w)", outPath, err, cerr)
		}
		return CropTransformResult{}, fmt.Errorf("crop: encode %s: %w", outPath, err)
	}
	if err := out.Close(); err != nil {
		return CropTransformResult{}, fmt.Errorf("crop: close %s: %w", outPath, err)
	}
	return CropTransformResult{CropX: c.X, CropY: c.Y, CropW: c.W, CropH: c.H, Zoom: zoom, Path: outPath}, nil
}

// CropRelToOriginal converts a relative coordinate (0..1) inside the cropped
// region back to original-image pixels.
func (r CropTransformResult) CropRelToOriginal(fx, fy float64) (x, y float64) {
	return float64(r.CropX) + fx*float64(r.CropW), float64(r.CropY) + fy*float64(r.CropH)
}

// ResolveCaptureGridPxFromConfig is the tools-layer wrapper over the ONE knob
// resolver, so the tools package does not import config directly in tests.
func ResolveCaptureGridPxFromConfig() (int, error) {
	return config.ResolveCaptureGridPx()
}

// pngToRGBA decodes PNG bytes into an *image.RGBA (the canvas DrawCaptureGrid
// and CropAndZoomImage work on).
func pngToRGBA(pngBytes []byte) (*image.RGBA, error) {
	src, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil, fmt.Errorf("decode PNG: %w", err)
	}
	b := src.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil, fmt.Errorf("empty image %dx%d", b.Dx(), b.Dy())
	}
	img := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(img, img.Bounds(), src, b.Min, draw.Src)
	return img, nil
}

// rgbaToPNG encodes img as PNG bytes.
func rgbaToPNG(img *image.RGBA) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("encode PNG: %w", err)
	}
	return buf.Bytes(), nil
}
