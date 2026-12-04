package conversationui

import (
	"fmt"
	"math"
	"strconv"

	"github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

// OpticalIconSpec defines the target visible footprint and stroke weight for a
// monochrome stroke icon rendered inside a square Slot×Slot DIP box.
type OpticalIconSpec struct {
	Slot    float32
	TargetD float32
	MaxW    float32
	MaxH    float32
	Stroke  float32
}

var (
	// TranscriptIconSpec calibrates every transcript activity/tool icon to a
	// 11.4 DIP optical diameter inside desktop's 16×16 slot (matching 11pt CJK
	// glyph height while capping both width and height symmetrically so neither
	// wide nor tall icons bulge out of the column).
	TranscriptIconSpec = OpticalIconSpec{Slot: 16, TargetD: 11.4, MaxW: 12.4, MaxH: 11.8, Stroke: 1.15}

	// MobileTranscriptIconSpec keeps identical visible optical weight inside
	// mobile's 14×14 transcript icon slot.
	MobileTranscriptIconSpec = OpticalIconSpec{Slot: 14, TargetD: 11.4, MaxW: 12.4, MaxH: 11.8, Stroke: 1.15}

	// FooterIconSpec aligns message footer controls (edit, copy, check, fork)
	// to the same 8.8 DIP optical diameter and 1.05 DIP stroke weight.
	FooterIconSpec = OpticalIconSpec{Slot: 14, TargetD: 8.8, MaxW: 10.6, MaxH: 10.0, Stroke: 1.05}

	// InlineTagIconSpec calibrates inline reference capsules and command
	// bubbles (file, skill, diff comment, goal, compact) to a unified 10.0 DIP
	// optical diameter inside a 14×14 slot.
	InlineTagIconSpec = OpticalIconSpec{Slot: 14, TargetD: 10.0, MaxW: 11.4, MaxH: 11.4, Stroke: 1.05}
)

// Canonical monochrome stroke-only SVG paths shared by desktop and mobile.
const (
	// ToolGroupIconPath is a balanced isometric cube emblem for tool-call group
	// headings ("N 次工具调用"), separating the container heading from shell commands.
	ToolGroupIconPath = "M10 2.6L3.3 6.3v7.4L10 17.4l6.7-3.7V6.3zM3.3 6.3L10 10l6.7-3.7M10 10v7.4"

	// CommandIconPath is the optical baseline square-framed terminal emblem (>_).
	CommandIconPath = "M5 2.5h10A2.5 2.5 0 0 1 17.5 5v10A2.5 2.5 0 0 1 15 17.5H5A2.5 2.5 0 0 1 2.5 15V5A2.5 2.5 0 0 1 5 2.5zM6 7.5l2.5 2.5L6 12.5M10.5 12.5h3.5"

	// GitCommandIconPath is the three-node branch glyph for git shell calls.
	GitCommandIconPath = "M6 7v6M6 12h2a6 5 0 0 0 6-5M8 5a2 2 0 1 1-4 0a2 2 0 1 1 4 0M16 5a2 2 0 1 1-4 0a2 2 0 1 1 4 0M8 15a2 2 0 1 1-4 0a2 2 0 1 1 4 0"

	// FileReadIconPath is a slender vertical folded document glyph that stays
	// crisp and balanced after optical-area normalization.
	FileReadIconPath = "M4.4 2.8h7.4l3.8 3.8v10.6H4.4zM11.8 2.8v3.8h3.8M7.2 10.6h5.6M7.2 13.6h3.8"

	// FileEditIconPath is a slender diagonal pencil glyph for file write/edit calls.
	FileEditIconPath = "M12.6 3.1L15.0 4.9L7.8 14.8L4.5 16.6L5.3 12.9ZM11.0 5.2L13.5 7.0"

	// SearchIconPath is a magnifying glass for code/file search calls.
	SearchIconPath = "M14 14l4 4M15 8.5a6.5 6.5 0 1 1-13 0 6.5 6.5 0 0 1 13 0"

	// WebIconPath reuses the workspace HTTP globe for web search and fetch.
	WebIconPath = "M18 10a8 8 0 1 1-16 0 8 8 0 0 1 16 0M2 10h16M10 2c4 5 4 11 0 16M10 2c-4 5-4 11 0 16"

	// MCPIconPath reuses the workspace tool service plug for MCP tool calls.
	MCPIconPath = "M7 4v4M13 4v4M4 8h12v2.5a6 6 0 0 1-12 0zM10 16.5V18"

	// ImageIconPath is a square-framed landscape glyph for image view/generation calls.
	ImageIconPath = "M4.5 2.5h11a2 2 0 0 1 2 2v11a2 2 0 0 1-2 2h-11a2 2 0 0 1-2-2v-11a2 2 0 0 1 2-2zM7.8 7.3a1 1 0 1 1-2 0a1 1 0 1 1 2 0M2.8 14.8l4.1-3.8 2.9 2.5 2.6-2.3 4.8 3.6"

	// WaitIconPath is a clock face for sleep/wait/retry pauses.
	WaitIconPath = "M18 10a8 8 0 1 1-16 0 8 8 0 0 1 16 0M10 5.5v4.5l3 2"

	// AgentsIconPath represents sub-agent / delegated task trees.
	AgentsIconPath = "M3 3h5.5v5.5H3zM11.5 11.5h5.5v5.5h-5.5zM5.75 8.5v5.75h5.75"

	// ReviewIconPath is an eye glyph for review mode activities.
	ReviewIconPath = "M2.8 10c2-4.1 4.7-5.8 7.2-5.8s5.2 1.7 7.2 5.8c-2 4.1-4.7 5.8-7.2 5.8S4.8 14.1 2.8 10zM12.4 10a2.4 2.4 0 1 1-4.8 0 2.4 2.4 0 0 1 4.8 0"

	// ToolWrenchIconPath is the neutral wrench fallback for generic tool results.
	ToolWrenchIconPath = "M14.7 6.3a4 4 0 0 1-5.4 5.4l-4.6 4.6a1.4 1.4 0 0 1-2-2l4.6-4.6a4 4 0 0 1 5.4-5.4l-2 2 2 2z"

	// SkillIconPath reuses Lucide book-open (ISC; third_party/lucide/LICENSE).
	SkillIconPath = "M12 7v14M3 18a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1h5a4 4 0 0 1 4 4 4 4 0 0 1 4-4h5a1 1 0 0 1 1 1v13a1 1 0 0 1-1 1h-6a3 3 0 0 0-3 3 3 3 0 0 0-3-3z"

	// TasksIconPath is a compact checklist glyph for todo/task tools.
	TasksIconPath = "M4.6 5h0.4M8 5h7.4M4.6 10h0.4M8 10h7.4M4.6 15h0.4M8 15h7.4"

	// ContextIconPath is a stacked layers glyph for context/hook prompts.
	ContextIconPath = "M10 3L2.5 7 10 11 17.5 7zM2.5 11.5L10 15.5 17.5 11.5M2.5 15.5L10 19.5 17.5 15.5"

	// CompactIconPath reuses Lucide Minimize2 (ISC; third_party/lucide/LICENSE).
	CompactIconPath = "m14 10 7-7M20 10h-6V4m-11 17 7-7M4 14h6v6"

	// GoalIconPath is the target rings + arrow glyph for /goal markers.
	GoalIconPath = "M12.9 5.25a6.16 6.16 0 1 0 2.73 3.17M9.56 7.27a3.08 3.08 0 1 0 3.17 3.17M9.56 10.44 16.16 3.84m-3.52 0h3.52v3.52"

	// CheckIconPath is the completion checkmark glyph.
	CheckIconPath = "M4.5 10.4l3.5 3.8 7.5-9.2"

	// QuestionIconPath is the speech bubble glyph reserved for question cards.
	QuestionIconPath = "M17.5 13.3h-10l-5 4.2v-15h15z"

	// ShieldIconPath is a slender shield-check glyph for approvals and permissions.
	ShieldIconPath = "M12 2.5 4.8 5.6v5.7c0 5.2 7.2 9.7 7.2 9.7s7.2-4.5 7.2-9.7V5.6ZM8.8 11.5l2.2 2.2 4.3-4.6"

	// WarningIconPath is an exclamation triangle for warnings and error notices.
	WarningIconPath = "M10 3l8 14H2zM10 7v4M10 14v.2"

	// CopyIconPath is the stacked sheets glyph for copy actions.
	CopyIconPath = "M7 3h9a1 1 0 0 1 1 1v10M4 6h9a1 1 0 0 1 1 1v10H3V7a1 1 0 0 1 1-1z"

	// EditIconPath is the edit pencil glyph for message footer editing.
	EditIconPath = "M13 3l4 4M4 13l-1 5 5-1L18 6l-4-4L4 13z"

	// ForkIconPath is the branch fork glyph for assistant footer branching.
	ForkIconPath = "M6 6v3a4 4 0 0 0 4 4v1M14 6v3a4 4 0 0 1-4 4M6 2a2 2 0 1 0 0 4a2 2 0 1 0 0-4M14 2a2 2 0 1 0 0 4a2 2 0 1 0 0-4M10 14a2 2 0 1 0 0 4a2 2 0 1 0 0-4"

	// DiffCommentIconPath is the rounded comment bubble for diff comment tags.
	DiffCommentIconPath = "M17.5 9.5c0 3.6-3.1 6.5-7 6.5H6l-3.5 1.5v-8C2.5 5.9 5.6 3 9.5 3h1c3.9 0 7 2.9 7 6.5Z"
)

// ActivityIconPath maps a canonical item presentation to its monochrome path.
// Unknown or generic tool results fall back to the wrench glyph instead of
// overloading the terminal prompt.
func ActivityIconPath(presentation string) string {
	switch presentation {
	case "command":
		return CommandIconPath
	case "file-read", "files":
		return FileReadIconPath
	case "file-edit":
		return FileEditIconPath
	case "search":
		return SearchIconPath
	case "web":
		return WebIconPath
	case "mcp":
		return MCPIconPath
	case "image":
		return ImageIconPath
	case "wait":
		return WaitIconPath
	case "agents":
		return AgentsIconPath
	case "review":
		return ReviewIconPath
	case "reasoning":
		return ThinkingIconPath
	case "skill":
		return SkillIconPath
	case "tasks":
		return TasksIconPath
	case "context":
		return ContextIconPath
	case "compaction":
		return CompactIconPath
	case domain.GoalContinuationPresentation:
		return GoalIconPath
	case domain.WorkContinuationPresentation:
		return AgentsIconPath
	case domain.AutomaticApprovalPresentation:
		return ShieldIconPath
	case "result":
		return ToolWrenchIconPath
	default:
		return ToolWrenchIconPath
	}
}

// opticalTargetFactor applies typographic overshoot compensation for icons whose
// flat horizontal bars fill all four corners of their bounding rectangle; without
// slight compensation they read both wider and taller than circular/rounded icons
// of identical bounding-box area.
func opticalTargetFactor(path string) float64 {
	if path == TasksIconPath {
		return 0.93
	}
	return 1
}

// opticalScale solves (bw*s + stroke)*(bh*s + stroke) = targetD^2 for positive s
// and clamps to MaxW and MaxH so narrow, square, and wide glyphs share the same
// perceived visual mass and stroke weight.
func opticalScale(bw, bh float64, spec OpticalIconSpec, factor float64) float64 {
	targetD := float64(spec.TargetD) * factor
	stroke := float64(spec.Stroke)
	maxW := float64(spec.MaxW)
	maxH := float64(spec.MaxH)

	var scale float64
	if bw > 0 && bh > 0 {
		a := bw * bh
		b := stroke * (bw + bh)
		c := stroke*stroke - targetD*targetD
		disc := b*b - 4*a*c
		if disc < 0 {
			disc = 0
		}
		scale = (-b + math.Sqrt(disc)) / (2 * a)
	} else if maxDim := max(bw, bh); maxDim > 0 {
		scale = (targetD - stroke) / maxDim
	} else {
		return 1
	}

	if bw > 0 && maxW > stroke {
		scale = min(scale, (maxW-stroke)/bw)
	}
	if bh > 0 && maxH > stroke {
		scale = min(scale, (maxH-stroke)/bh)
	}
	if scale <= 0 {
		return 1
	}
	return scale
}

// OpticalMetrics returns the rendered visible width, height, optical diameter
// D = sqrt(W*H), and stroke width in DIP when path is normalized by spec.
func OpticalMetrics(path string, spec OpticalIconSpec) (visW, visH, visD, stroke float32) {
	_, _, bw, bh := tightPathBounds(path)
	s := opticalScale(bw, bh, spec, opticalTargetFactor(path))
	w := bw*s + float64(spec.Stroke)
	h := bh*s + float64(spec.Stroke)
	return float32(w), float32(h), float32(math.Sqrt(w * h)), spec.Stroke
}

// OpticalNormalize wraps path into a square viewBox SVG normalized by
// optical-area equivalence so every icon rendered in spec.Slot shares uniform
// visual area and constant stroke weight.
func OpticalNormalize(path string, spec OpticalIconSpec) *ui.SVG {
	bx, by, bw, bh := tightPathBounds(path)
	s := opticalScale(bw, bh, spec, opticalTargetFactor(path))
	side := float64(spec.Slot) / s
	vx := bx + (bw-side)/2
	vy := by + (bh-side)/2
	strokeWidth := float64(spec.Stroke) / s
	return ui.MustParseSVG([]byte(fmt.Sprintf(
		`<svg viewBox="%g %g %g %g" xmlns="http://www.w3.org/2000/svg"><path d="%s" fill="none" stroke="currentColor" stroke-width="%g" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
		vx, vy, side, side, path, strokeWidth,
	)))
}

// tightPathBounds computes the geometric bounding box of an SVG path rather
// than its Bézier control-point hull so curved/arced glyphs (wrench, goal,
// brain, eye) are neither shrunk nor shifted relative to straight-line glyphs.
func tightPathBounds(d string) (x, y, w, h float64) {
	var minX, minY, maxX, maxY float64
	hasPt := false
	add := func(px, py float64) {
		if !hasPt {
			minX, maxX, minY, maxY, hasPt = px, px, py, py, true
			return
		}
		if px < minX {
			minX = px
		}
		if px > maxX {
			maxX = px
		}
		if py < minY {
			minY = py
		}
		if py > maxY {
			maxY = py
		}
	}
	sampleCubic := func(x0, y0, x1, y1, x2, y2, x3, y3 float64) {
		const steps = 64
		for k := 0; k <= steps; k++ {
			t := float64(k) / steps
			u := 1 - t
			px := u*u*u*x0 + 3*u*u*t*x1 + 3*u*t*t*x2 + t*t*t*x3
			py := u*u*u*y0 + 3*u*u*t*y1 + 3*u*t*t*y2 + t*t*t*y3
			add(px, py)
		}
	}
	sampleQuad := func(x0, y0, x1, y1, x2, y2 float64) {
		const steps = 64
		for k := 0; k <= steps; k++ {
			t := float64(k) / steps
			u := 1 - t
			px := u*u*x0 + 2*u*t*x1 + t*t*x2
			py := u*u*y0 + 2*u*t*y1 + t*t*y2
			add(px, py)
		}
	}
	sampleArc := func(x1, y1, rx, ry, phi float64, large, sweep bool, x2, y2 float64) {
		if rx == 0 || ry == 0 || (x1 == x2 && y1 == y2) {
			add(x2, y2)
			return
		}
		rx, ry = math.Abs(rx), math.Abs(ry)
		phiR := phi * math.Pi / 180
		cp, sp := math.Cos(phiR), math.Sin(phiR)
		dx2, dy2 := (x1-x2)/2, (y1-y2)/2
		x1p := cp*dx2 + sp*dy2
		y1p := -sp*dx2 + cp*dy2
		if lam := (x1p*x1p)/(rx*rx) + (y1p*y1p)/(ry*ry); lam > 1 {
			scale := math.Sqrt(lam)
			rx *= scale
			ry *= scale
		}
		rx2, ry2 := rx*rx, ry*ry
		num := max(0.0, rx2*ry2-rx2*y1p*y1p-ry2*x1p*x1p)
		den := rx2*y1p*y1p + ry2*x1p*x1p
		coef := 0.0
		if den > 0 {
			coef = math.Sqrt(num / den)
		}
		if large == sweep {
			coef = -coef
		}
		cxp := coef * (rx * y1p / ry)
		cyp := coef * (-ry * x1p / rx)
		ax := cp*cxp - sp*cyp + (x1+x2)/2
		ay := sp*cxp + cp*cyp + (y1+y2)/2
		vecAngle := func(ux, uy, vx, vy float64) float64 {
			mag := math.Hypot(ux, uy) * math.Hypot(vx, vy)
			if mag == 0 {
				return 0
			}
			cosA := max(-1.0, min(1.0, (ux*vx+uy*vy)/mag))
			a := math.Acos(cosA)
			if ux*vy-uy*vx < 0 {
				a = -a
			}
			return a
		}
		t1 := vecAngle(1, 0, (x1p-cxp)/rx, (y1p-cyp)/ry)
		dt := vecAngle((x1p-cxp)/rx, (y1p-cyp)/ry, (-x1p-cxp)/rx, (-y1p-cyp)/ry)
		if !sweep && dt > 0 {
			dt -= 2 * math.Pi
		}
		if sweep && dt < 0 {
			dt += 2 * math.Pi
		}
		const steps = 64
		for k := 0; k <= steps; k++ {
			t := t1 + dt*float64(k)/steps
			ct, st := math.Cos(t), math.Sin(t)
			px := cp*rx*ct - sp*ry*st + ax
			py := sp*rx*ct + cp*ry*st + ay
			add(px, py)
		}
	}

	i := 0
	skipSep := func() {
		for i < len(d) && (d[i] == ' ' || d[i] == '\t' || d[i] == '\n' || d[i] == '\r' || d[i] == ',') {
			i++
		}
	}
	readNum := func() (float64, bool) {
		skipSep()
		start := i
		if i < len(d) && (d[i] == '+' || d[i] == '-') {
			i++
		}
		hasDot := false
		for i < len(d) {
			c := d[i]
			if c >= '0' && c <= '9' {
				i++
			} else if c == '.' && !hasDot {
				hasDot = true
				i++
			} else {
				break
			}
		}
		if i < len(d) && (d[i] == 'e' || d[i] == 'E') {
			i++
			if i < len(d) && (d[i] == '+' || d[i] == '-') {
				i++
			}
			for i < len(d) && d[i] >= '0' && d[i] <= '9' {
				i++
			}
		}
		if i == start {
			return 0, false
		}
		v, err := strconv.ParseFloat(d[start:i], 64)
		return v, err == nil
	}
	readFlag := func() (bool, bool) {
		skipSep()
		if i >= len(d) || (d[i] != '0' && d[i] != '1') {
			return false, false
		}
		v := d[i] == '1'
		i++
		return v, true
	}
	isCmd := func(c byte) bool {
		return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
	}

	var cmd byte
	var cx, cy, sx, sy float64
	var lastC2X, lastC2Y, lastQX, lastQY float64
	var hasC2, hasQ bool
	for {
		skipSep()
		if i >= len(d) {
			break
		}
		if isCmd(d[i]) {
			cmd = d[i]
			i++
		}
		switch cmd {
		case 'M', 'm':
			px, ok1 := readNum()
			py, ok2 := readNum()
			if !ok1 || !ok2 {
				break
			}
			if cmd == 'm' {
				px += cx
				py += cy
			}
			cx, cy, sx, sy = px, py, px, py
			add(cx, cy)
			if cmd == 'M' {
				cmd = 'L'
			} else {
				cmd = 'l'
			}
			hasC2, hasQ = false, false
		case 'L', 'l':
			px, ok1 := readNum()
			py, ok2 := readNum()
			if !ok1 || !ok2 {
				break
			}
			if cmd == 'l' {
				px += cx
				py += cy
			}
			cx, cy = px, py
			add(cx, cy)
			hasC2, hasQ = false, false
		case 'H', 'h':
			px, ok := readNum()
			if !ok {
				break
			}
			if cmd == 'h' {
				px += cx
			}
			cx = px
			add(cx, cy)
			hasC2, hasQ = false, false
		case 'V', 'v':
			py, ok := readNum()
			if !ok {
				break
			}
			if cmd == 'v' {
				py += cy
			}
			cy = py
			add(cx, cy)
			hasC2, hasQ = false, false
		case 'C', 'c':
			x1, ok1 := readNum()
			y1, ok2 := readNum()
			x2, ok3 := readNum()
			y2, ok4 := readNum()
			px, ok5 := readNum()
			py, ok6 := readNum()
			if !(ok1 && ok2 && ok3 && ok4 && ok5 && ok6) {
				break
			}
			if cmd == 'c' {
				x1 += cx
				y1 += cy
				x2 += cx
				y2 += cy
				px += cx
				py += cy
			}
			sampleCubic(cx, cy, x1, y1, x2, y2, px, py)
			lastC2X, lastC2Y, hasC2, hasQ = x2, y2, true, false
			cx, cy = px, py
		case 'S', 's':
			x2, ok1 := readNum()
			y2, ok2 := readNum()
			px, ok3 := readNum()
			py, ok4 := readNum()
			if !(ok1 && ok2 && ok3 && ok4) {
				break
			}
			if cmd == 's' {
				x2 += cx
				y2 += cy
				px += cx
				py += cy
			}
			x1, y1 := cx, cy
			if hasC2 {
				x1, y1 = 2*cx-lastC2X, 2*cy-lastC2Y
			}
			sampleCubic(cx, cy, x1, y1, x2, y2, px, py)
			lastC2X, lastC2Y, hasC2, hasQ = x2, y2, true, false
			cx, cy = px, py
		case 'Q', 'q':
			x1, ok1 := readNum()
			y1, ok2 := readNum()
			px, ok3 := readNum()
			py, ok4 := readNum()
			if !(ok1 && ok2 && ok3 && ok4) {
				break
			}
			if cmd == 'q' {
				x1 += cx
				y1 += cy
				px += cx
				py += cy
			}
			sampleQuad(cx, cy, x1, y1, px, py)
			lastQX, lastQY, hasQ, hasC2 = x1, y1, true, false
			cx, cy = px, py
		case 'T', 't':
			px, ok1 := readNum()
			py, ok2 := readNum()
			if !ok1 || !ok2 {
				break
			}
			if cmd == 't' {
				px += cx
				py += cy
			}
			x1, y1 := cx, cy
			if hasQ {
				x1, y1 = 2*cx-lastQX, 2*cy-lastQY
			}
			sampleQuad(cx, cy, x1, y1, px, py)
			lastQX, lastQY, hasQ, hasC2 = x1, y1, true, false
			cx, cy = px, py
		case 'A', 'a':
			rx, ok1 := readNum()
			ry, ok2 := readNum()
			phi, ok3 := readNum()
			large, ok4 := readFlag()
			sweep, ok5 := readFlag()
			px, ok6 := readNum()
			py, ok7 := readNum()
			if !(ok1 && ok2 && ok3 && ok4 && ok5 && ok6 && ok7) {
				break
			}
			if cmd == 'a' {
				px += cx
				py += cy
			}
			sampleArc(cx, cy, rx, ry, phi, large, sweep, px, py)
			cx, cy = px, py
			hasC2, hasQ = false, false
		case 'Z', 'z':
			cx, cy = sx, sy
			hasC2, hasQ = false, false
		default:
			i++
		}
	}
	if !hasPt {
		b := ui.MustParsePath(d).Bounds()
		return float64(b.X), float64(b.Y), float64(b.W), float64(b.H)
	}
	return minX, minY, maxX - minX, maxY - minY
}
