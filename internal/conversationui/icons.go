package conversationui

import (
	"fmt"
	"math"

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
	// TranscriptIconSpec anchors every transcript activity/tool icon on the
	// command prompt baseline (~9.9×7.9 DIP, optical diameter D = 8.8 DIP) while
	// capping vertical ink height at 9.0 DIP so portrait glyphs stay vertically
	// aligned with the 8-DIP heading dot and landscape command/thinking icons.
	TranscriptIconSpec = OpticalIconSpec{Slot: 16, TargetD: 8.8, MaxW: 10.6, MaxH: 9.0, Stroke: 1.05}

	// MobileTranscriptIconSpec keeps identical visible optical weight inside
	// mobile's 14×14 transcript icon slot.
	MobileTranscriptIconSpec = OpticalIconSpec{Slot: 14, TargetD: 8.8, MaxW: 10.6, MaxH: 9.0, Stroke: 1.05}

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
	// CommandIconPath is the optical baseline prompt glyph (>_).
	CommandIconPath = "M4 5l5 5-5 5M11 15h6"

	// GitCommandIconPath is the three-node branch glyph for git shell calls.
	GitCommandIconPath = "M6 7v6M6 12h2a6 5 0 0 0 6-5M8 5a2 2 0 1 1-4 0a2 2 0 1 1 4 0M16 5a2 2 0 1 1-4 0a2 2 0 1 1 4 0M8 15a2 2 0 1 1-4 0a2 2 0 1 1 4 0"

	// FileReadIconPath is a balanced folded document glyph that stays crisp
	// and vertically aligned after optical-area normalization.
	FileReadIconPath = "M3.5 3h9l4 4v10h-13zM12.5 3v4h4M7 10.5h6M7 13.5h4"

	// FileEditIconPath is a diagonal pencil glyph for file write/edit calls.
	FileEditIconPath = "M13.5 3.5l3 3L7 16H4v-3zM11.5 5.5l3 3"

	// SearchIconPath is a magnifying glass for code/file search calls.
	SearchIconPath = "M14 14l4 4M15 8.5a6.5 6.5 0 1 1-13 0 6.5 6.5 0 0 1 13 0"

	// WebIconPath reuses the workspace HTTP globe for web search and fetch.
	WebIconPath = "M18 10a8 8 0 1 1-16 0 8 8 0 0 1 16 0M2 10h16M10 2c4 5 4 11 0 16M10 2c-4 5-4 11 0 16"

	// MCPIconPath reuses the workspace tool service plug for MCP tool calls.
	MCPIconPath = "M7 4v4M13 4v4M4 8h12v2.5a6 6 0 0 1-12 0zM10 16.5V18"

	// ImageIconPath is a framed landscape glyph for image view/generation calls.
	ImageIconPath = "M3.5 3.5h13a1.5 1.5 0 0 1 1.5 1.5v10a1.5 1.5 0 0 1-1.5 1.5h-13A1.5 1.5 0 0 1 2 15V5A1.5 1.5 0 0 1 3.5 3.5zM7.6 7.5a0.8 0.8 0 1 1-1.6 0a0.8 0.8 0 1 1 1.6 0M2.5 14.5l4-3.5 3 2.5 2.5-2 5 3.5"

	// WaitIconPath is a clock face for sleep/wait/retry pauses.
	WaitIconPath = "M18 10a8 8 0 1 1-16 0 8 8 0 0 1 16 0M10 5.5v4.5l3 2"

	// AgentsIconPath represents sub-agent / delegated task trees.
	AgentsIconPath = "M3 4h6v5H3zM11 11h6v5h-6zM6 9v5h5"

	// ReviewIconPath is an eye glyph for review mode activities.
	ReviewIconPath = "M2 10c2.2-4 5.2-5.5 8-5.5s5.8 1.5 8 5.5c-2.2 4-5.2 5.5-8 5.5S4.2 14 2 10zM12.5 10a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0"

	// ToolWrenchIconPath is the neutral wrench fallback for generic tool results.
	ToolWrenchIconPath = "M14.7 6.3a4 4 0 0 1-5.4 5.4l-4.6 4.6a1.4 1.4 0 0 1-2-2l4.6-4.6a4 4 0 0 1 5.4-5.4l-2 2 2 2z"

	// SkillIconPath reuses Lucide book-open (ISC; third_party/lucide/LICENSE).
	SkillIconPath = "M12 7v14M3 18a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1h5a4 4 0 0 1 4 4 4 4 0 0 1 4-4h5a1 1 0 0 1 1 1v13a1 1 0 0 1-1 1h-6a3 3 0 0 0-3 3 3 3 0 0 0-3-3z"

	// TasksIconPath reuses the inspector checklist glyph for todo/task tools.
	TasksIconPath = "M3 4.5h1.5M8 4.5h9M3 10h1.5M8 10h9M3 15.5h1.5M8 15.5h9"

	// ContextIconPath is a stacked layers glyph for context/hook prompts.
	ContextIconPath = "M10 3L2.5 7 10 11 17.5 7zM2.5 11.5L10 15.5 17.5 11.5M2.5 15.5L10 19.5 17.5 15.5"

	// CompactIconPath reuses Lucide Minimize2 (ISC; third_party/lucide/LICENSE).
	CompactIconPath = "m14 10 7-7M20 10h-6V4m-11 17 7-7M4 14h6v6"

	// GoalIconPath is the target rings + arrow glyph for /goal markers.
	GoalIconPath = "M12.9 5.25a6.16 6.16 0 1 0 2.73 3.17M9.56 7.27a3.08 3.08 0 1 0 3.17 3.17M9.56 10.44 16.16 3.84m-3.52 0h3.52v3.52"

	// CheckIconPath is the completion checkmark glyph.
	CheckIconPath = "M4 10l4 4 8-9"

	// QuestionIconPath is the speech bubble glyph reserved for question cards.
	QuestionIconPath = "M17.5 13.3h-10l-5 4.2v-15h15z"

	// ShieldIconPath is the shield-check glyph for approvals and permissions.
	ShieldIconPath = "M12 2.5 3 6v5.5c0 5.5 9 9.5 9 9.5s9-4 9-9.5V6ZM8.5 11.5l2.5 2.5 4.8-5.2"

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

// opticalScale solves (bw*s + stroke)*(bh*s + stroke) = targetD^2 for positive s
// and clamps to MaxW and MaxH so narrow, square, and wide glyphs share the same
// perceived visual mass and stroke weight.
func opticalScale(bw, bh float64, spec OpticalIconSpec) float64 {
	targetD := float64(spec.TargetD)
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
	bounds := ui.MustParsePath(path).Bounds()
	s := opticalScale(float64(bounds.W), float64(bounds.H), spec)
	w := float64(bounds.W)*s + float64(spec.Stroke)
	h := float64(bounds.H)*s + float64(spec.Stroke)
	return float32(w), float32(h), float32(math.Sqrt(w * h)), spec.Stroke
}

// OpticalNormalize wraps path into a square viewBox SVG normalized by
// optical-area equivalence so every icon rendered in spec.Slot shares uniform
// visual area and constant stroke weight.
func OpticalNormalize(path string, spec OpticalIconSpec) *ui.SVG {
	bounds := ui.MustParsePath(path).Bounds()
	bw, bh := float64(bounds.W), float64(bounds.H)
	s := opticalScale(bw, bh, spec)
	side := float64(spec.Slot) / s
	vx := float64(bounds.X) + (bw-side)/2
	vy := float64(bounds.Y) + (bh-side)/2
	strokeWidth := float64(spec.Stroke) / s
	return ui.MustParseSVG([]byte(fmt.Sprintf(
		`<svg viewBox="%g %g %g %g" xmlns="http://www.w3.org/2000/svg"><path d="%s" fill="none" stroke="currentColor" stroke-width="%g" stroke-linecap="round" stroke-linejoin="round"/></svg>`,
		vx, vy, side, side, path, strokeWidth,
	)))
}
