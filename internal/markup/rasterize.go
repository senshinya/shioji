package markup

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math"
	"strconv"
	"strings"
)

// RenderPNG composites the non-destructive Document onto a fresh copy of
// baseImageBytes and encodes the result as PNG. baseImageBytes is never mutated.
func RenderPNG(baseImageBytes []byte, doc Document) ([]byte, error) {
	src, _, err := image.Decode(bytes.NewReader(baseImageBytes))
	if err != nil {
		return nil, fmt.Errorf("decode base image: %w", err)
	}
	out := RenderToImage(src, doc)
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, fmt.Errorf("encode png: %w", err)
	}
	return buf.Bytes(), nil
}

// RenderToImage draws doc onto a fresh *image.NRGBA copy of src.
func RenderToImage(src image.Image, doc Document) *image.NRGBA {
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	w, h := float64(b.Dx()), float64(b.Dy())
	if w <= 0 || h <= 0 {
		return dst
	}
	minDim := math.Min(w, h)
	for _, a := range doc.Annotations {
		col := parseHexColor(a.Color)
		stroke := a.StrokeWidth * minDim
		if stroke < 2 {
			stroke = math.Max(2, minDim*0.006)
		}
		switch a.Tool {
		case ToolBrush:
			if len(a.Points) == 1 {
				drawDisc(dst, a.Points[0].X*w, a.Points[0].Y*h, stroke/2, col)
			}
			for i := 1; i < len(a.Points); i++ {
				drawThickSegment(dst,
					a.Points[i-1].X*w, a.Points[i-1].Y*h,
					a.Points[i].X*w, a.Points[i].Y*h,
					stroke/2, col)
			}
		case ToolRect:
			if len(a.Points) >= 2 {
				x0, y0 := a.Points[0].X*w, a.Points[0].Y*h
				x1, y1 := a.Points[1].X*w, a.Points[1].Y*h
				r := stroke / 2
				drawThickSegment(dst, x0, y0, x1, y0, r, col)
				drawThickSegment(dst, x1, y0, x1, y1, r, col)
				drawThickSegment(dst, x1, y1, x0, y1, r, col)
				drawThickSegment(dst, x0, y1, x0, y0, r, col)
			}
		case ToolArrow:
			if len(a.Points) >= 2 {
				x0, y0 := a.Points[0].X*w, a.Points[0].Y*h
				x1, y1 := a.Points[1].X*w, a.Points[1].Y*h
				drawArrow(dst, x0, y0, x1, y1, stroke, col)
			}
		case ToolStep:
			if len(a.Points) >= 1 {
				cx, cy := a.Points[0].X*w, a.Points[0].Y*h
				radius := math.Max(13, minDim*0.028)
				num := a.StepNumber
				if num <= 0 {
					num = 1
				}
				drawStepBadge(dst, cx, cy, radius, num, col)
			}
		case ToolText:
			if len(a.Points) >= 1 && strings.TrimSpace(a.Text) != "" {
				px, py := a.Points[0].X*w, a.Points[0].Y*h
				scale := max(2, int(math.Round(minDim*0.004)))
				drawTextCallout(dst, px, py, strings.TrimSpace(a.Text), scale, col)
			}
		}
	}
	return dst
}

func parseHexColor(hex string) color.NRGBA {
	s := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(s) != 6 {
		return color.NRGBA{R: 229, G: 72, B: 77, A: 255}
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return color.NRGBA{R: 229, G: 72, B: 77, A: 255}
	}
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}
}

func blendPixel(img *image.NRGBA, x, y int, src color.NRGBA, coverage float64) {
	if coverage <= 0 || !image.Pt(x, y).In(img.Bounds()) {
		return
	}
	if coverage > 1 {
		coverage = 1
	}
	sa := (float64(src.A) / 255.0) * coverage
	if sa <= 0 {
		return
	}
	i := img.PixOffset(x, y)
	dr := float64(img.Pix[i])
	dg := float64(img.Pix[i+1])
	db := float64(img.Pix[i+2])
	da := float64(img.Pix[i+3]) / 255.0

	outA := sa + da*(1-sa)
	if outA <= 0 {
		return
	}
	img.Pix[i] = uint8(math.Round((float64(src.R)*sa + dr*da*(1-sa)) / outA))
	img.Pix[i+1] = uint8(math.Round((float64(src.G)*sa + dg*da*(1-sa)) / outA))
	img.Pix[i+2] = uint8(math.Round((float64(src.B)*sa + db*da*(1-sa)) / outA))
	img.Pix[i+3] = uint8(math.Round(outA * 255))
}

func drawDisc(img *image.NRGBA, cx, cy, r float64, col color.NRGBA) {
	minX := int(math.Floor(cx - r - 1))
	maxX := int(math.Ceil(cx + r + 1))
	minY := int(math.Floor(cy - r - 1))
	maxY := int(math.Ceil(cy + r + 1))
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			if d <= r+0.75 {
				cov := 1.0
				if d > r-0.75 {
					cov = (r + 0.75 - d) / 1.5
				}
				blendPixel(img, x, y, col, cov)
			}
		}
	}
}

func drawThickSegment(img *image.NRGBA, x0, y0, x1, y1, radius float64, col color.NRGBA) {
	dx, dy := x1-x0, y1-y0
	lenSq := dx*dx + dy*dy
	if lenSq < 1e-6 {
		drawDisc(img, x0, y0, radius, col)
		return
	}
	pad := radius + 1.5
	minX := int(math.Floor(math.Min(x0, x1) - pad))
	maxX := int(math.Ceil(math.Max(x0, x1) + pad))
	minY := int(math.Floor(math.Min(y0, y1) - pad))
	maxY := int(math.Ceil(math.Max(y0, y1) + pad))
	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			t := ((px-x0)*dx + (py-y0)*dy) / lenSq
			if t < 0 {
				t = 0
			} else if t > 1 {
				t = 1
			}
			cx, cy := x0+t*dx, y0+t*dy
			d := math.Hypot(px-cx, py-cy)
			if d <= radius+0.75 {
				cov := 1.0
				if d > radius-0.75 {
					cov = (radius + 0.75 - d) / 1.5
				}
				blendPixel(img, x, y, col, cov)
			}
		}
	}
}

func drawArrow(img *image.NRGBA, x0, y0, x1, y1, stroke float64, col color.NRGBA) {
	dx, dy := x1-x0, y1-y0
	dist := math.Hypot(dx, dy)
	if dist < 2 {
		drawDisc(img, x0, y0, stroke/2, col)
		return
	}
	ux, uy := dx/dist, dy/dist
	headLen := math.Min(dist*0.45, math.Max(14, stroke*3.4))
	headHalfW := headLen * 0.52
	bx, by := x1-ux*headLen, y1-uy*headLen
	drawThickSegment(img, x0, y0, bx, by, stroke/2, col)

	lx, ly := bx-uy*headHalfW, by+ux*headHalfW
	rx, ry := bx+uy*headHalfW, by-ux*headHalfW
	fillTriangle(img, x1, y1, lx, ly, rx, ry, col)
}

func fillTriangle(img *image.NRGBA, x0, y0, x1, y1, x2, y2 float64, col color.NRGBA) {
	minX := int(math.Floor(math.Min(x0, math.Min(x1, x2))))
	maxX := int(math.Ceil(math.Max(x0, math.Max(x1, x2))))
	minY := int(math.Floor(math.Min(y0, math.Min(y1, y2))))
	maxY := int(math.Ceil(math.Max(y0, math.Max(y1, y2))))
	edge := func(ax, ay, bx, by, cx, cy float64) float64 {
		return (cx-ax)*(by-ay) - (cy-ay)*(bx-ax)
	}
	area := edge(x0, y0, x1, y1, x2, y2)
	if math.Abs(area) < 1e-6 {
		return
	}
	sign := 1.0
	if area < 0 {
		sign = -1.0
	}
	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			if edge(x0, y0, x1, y1, px, py)*sign >= 0 &&
				edge(x1, y1, x2, y2, px, py)*sign >= 0 &&
				edge(x2, y2, x0, y0, px, py)*sign >= 0 {
				blendPixel(img, x, y, col, 1.0)
			}
		}
	}
}

func drawStepBadge(img *image.NRGBA, cx, cy, radius float64, num int, col color.NRGBA) {
	white := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	drawDisc(img, cx, cy, radius+2, white)
	drawDisc(img, cx, cy, radius, col)
	label := strconv.Itoa(num)
	scale := max(2, int(math.Round(radius/6.5)))
	glyphW := 5 * scale
	spacing := scale
	totalW := len(label)*glyphW + (len(label)-1)*spacing
	totalH := 7 * scale
	startX := int(math.Round(cx)) - totalW/2
	startY := int(math.Round(cy)) - totalH/2
	fg := contrastTextColor(col)
	drawBitmapString(img, startX, startY, label, scale, fg)
}

func drawTextCallout(img *image.NRGBA, x, y float64, text string, scale int, accent color.NRGBA) {
	runes := []rune(text)
	if len(runes) > 48 {
		runes = append(runes[:47], '.')
	}
	glyphW := 5 * scale
	spacing := scale
	padX := scale * 3
	padY := scale * 2
	totalW := len(runes)*glyphW + max(0, len(runes)-1)*spacing + padX*2
	totalH := 7*scale + padY*2
	rx := int(math.Round(x))
	ry := int(math.Round(y))
	bg := color.NRGBA{R: 20, G: 20, B: 24, A: 225}
	for py := ry; py < ry+totalH; py++ {
		for px := rx; px < rx+totalW; px++ {
			if py == ry || py == ry+totalH-1 || px == rx || px == rx+totalW-1 {
				blendPixel(img, px, py, accent, 1.0)
			} else {
				blendPixel(img, px, py, bg, 1.0)
			}
		}
	}
	fg := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	drawBitmapString(img, rx+padX, ry+padY, string(runes), scale, fg)
}

func contrastTextColor(bg color.NRGBA) color.NRGBA {
	luma := 0.299*float64(bg.R) + 0.587*float64(bg.G) + 0.114*float64(bg.B)
	if luma > 180 {
		return color.NRGBA{R: 17, G: 17, B: 19, A: 255}
	}
	return color.NRGBA{R: 255, G: 255, B: 255, A: 255}
}

func drawBitmapString(img *image.NRGBA, startX, startY int, s string, scale int, col color.NRGBA) {
	cx := startX
	for _, r := range strings.ToUpper(s) {
		rows, ok := font5x7[r]
		if !ok {
			if r == ' ' {
				cx += 6 * scale
				continue
			}
			rows = font5x7['?']
		}
		for rowIdx, bits := range rows {
			for colIdx := 0; colIdx < 5; colIdx++ {
				if (bits>>(4-colIdx))&1 == 0 {
					continue
				}
				for dy := 0; dy < scale; dy++ {
					for dx := 0; dx < scale; dx++ {
						blendPixel(img, cx+colIdx*scale+dx, startY+rowIdx*scale+dy, col, 1.0)
					}
				}
			}
		}
		cx += 6 * scale
	}
}

// Compact embedded 5x7 bitmap font for pure-Go rasterized labels and step numbers.
var font5x7 = map[rune][7]uint8{
	'0': {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1': {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2': {0x0E, 0x11, 0x01, 0x02, 0x04, 0x08, 0x1F},
	'3': {0x1E, 0x01, 0x01, 0x0E, 0x01, 0x01, 0x1E},
	'4': {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5': {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6': {0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E},
	'7': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9': {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C},
	'A': {0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'B': {0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E},
	'C': {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E},
	'D': {0x1C, 0x12, 0x11, 0x11, 0x11, 0x12, 0x1C},
	'E': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F},
	'F': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10},
	'G': {0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0F},
	'H': {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'I': {0x0E, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'J': {0x07, 0x02, 0x02, 0x02, 0x02, 0x12, 0x0C},
	'K': {0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11},
	'L': {0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1F},
	'M': {0x11, 0x1B, 0x15, 0x15, 0x11, 0x11, 0x11},
	'N': {0x11, 0x19, 0x15, 0x13, 0x11, 0x11, 0x11},
	'O': {0x0E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'P': {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10},
	'Q': {0x0E, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0D},
	'R': {0x1E, 0x11, 0x11, 0x1E, 0x14, 0x12, 0x11},
	'S': {0x0F, 0x10, 0x10, 0x0E, 0x01, 0x01, 0x1E},
	'T': {0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'U': {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'V': {0x11, 0x11, 0x11, 0x11, 0x11, 0x0A, 0x04},
	'W': {0x11, 0x11, 0x11, 0x15, 0x15, 0x1B, 0x11},
	'X': {0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11},
	'Y': {0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04},
	'Z': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1F},
	'-': {0x00, 0x00, 0x00, 0x1F, 0x00, 0x00, 0x00},
	'.': {0x00, 0x00, 0x00, 0x00, 0x00, 0x0C, 0x0C},
	':': {0x00, 0x0C, 0x0C, 0x00, 0x0C, 0x0C, 0x00},
	'!': {0x04, 0x04, 0x04, 0x04, 0x04, 0x00, 0x04},
	'?': {0x0E, 0x11, 0x01, 0x02, 0x04, 0x00, 0x04},
	'/': {0x01, 0x01, 0x02, 0x04, 0x08, 0x10, 0x10},
	'_': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x1F},
}
