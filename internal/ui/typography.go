package ui

import (
	"sync"
	"time"
	"unicode"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/conversationui"
)

const messageFooterGap = 8
const messageFooterActionWidth = 16
const transcriptGlyphSlot = 16
const transcriptCaptionSize = 11

var (
	transcriptCheckIcon     = newTranscriptIcon(conversationui.CheckIconPath)
	transcriptQuestionIcon  = newTranscriptIcon(conversationui.QuestionIconPath)
	transcriptShieldIcon    = newTranscriptIcon(conversationui.ShieldIconPath)
	transcriptWarningIcon   = newTranscriptIcon(conversationui.WarningIconPath)
	transcriptSearchIcon    = newTranscriptIcon(conversationui.SearchIconPath)
	transcriptWebIcon       = newTranscriptIcon(conversationui.WebIconPath)
	transcriptMCPIcon       = newTranscriptIcon(conversationui.MCPIconPath)
	transcriptImageIcon     = newTranscriptIcon(conversationui.ImageIconPath)
	transcriptWaitIcon      = newTranscriptIcon(conversationui.WaitIconPath)
	transcriptGoalIcon      = newTranscriptIcon(conversationui.GoalIconPath)
	transcriptToolGroupIcon = newTranscriptIcon(conversationui.ToolGroupIconPath)
	transcriptCommandIcon   = newTranscriptIcon(conversationui.CommandIconPath)
	transcriptAgentIcon     = newTranscriptIcon(conversationui.AgentsIconPath)
	transcriptReviewIcon    = newTranscriptIcon(conversationui.ReviewIconPath)
	transcriptThinkingIcon  = newTranscriptIcon(conversationui.ThinkingIconPath)
	transcriptWrenchIcon    = newTranscriptIcon(conversationui.ToolWrenchIconPath)
	transcriptSkillIcon     = newTranscriptIcon(conversationui.SkillIconPath)
	transcriptTasksIcon     = newTranscriptIcon(conversationui.TasksIconPath)
	transcriptContextIcon   = newTranscriptIcon(conversationui.ContextIconPath)
	transcriptCompactIcon   = newTranscriptIcon(conversationui.CompactIconPath)
	transcriptFileReadIcon  = newTranscriptIcon(conversationui.FileReadIconPath)
	transcriptFileEditIcon  = newTranscriptIcon(conversationui.FileEditIconPath)
	transcriptChevron       = svg("M5 7.5l5 5 5-5")

	footerCopyIcon  = newFooterIcon(conversationui.CopyIconPath)
	footerCheckIcon = newFooterIcon(conversationui.CheckIconPath)
	footerEditIcon  = newFooterIcon(conversationui.EditIconPath)
	footerForkIcon  = newFooterIcon(conversationui.ForkIconPath)

	inlineTagFileIcon        = newInlineTagIcon(conversationui.FileReadIconPath)
	inlineTagSkillIcon       = newInlineTagIcon(conversationui.SkillIconPath)
	inlineTagDiffCommentIcon = newInlineTagIcon(conversationui.DiffCommentIconPath)
	inlineTagGoalIcon        = newInlineTagIcon(conversationui.GoalIconPath)
	inlineTagCompactIcon     = newInlineTagIcon(conversationui.CompactIconPath)
)

type iconReference struct {
	font n.Font
	text string
}

var iconReferenceCenters sync.Map

type iconFontMetrics struct {
	center, ascent, descent float32
}

// Latin uses the cap-height center; Chinese uses the visible ideographic body
// of the system's fallback font. Both retain the text's baseline and leading.
func inlineFontMetrics(label string, font n.Font) iconFontMetrics {
	reference := "H"
	for _, r := range label {
		if unicode.Is(unicode.Han, r) {
			reference = "国"
			break
		}
	}
	key := iconReference{font, reference}
	center, ok := iconReferenceCenters.Load(key)
	if !ok {
		ink := font.InkBounds(reference)
		line := n.ShapeText(reference, font, 0).Lines()[0]
		center, _ = iconReferenceCenters.LoadOrStore(key, iconFontMetrics{-(ink.Y + ink.H/2), line.Ascent, line.Descent})
	}
	return center.(iconFontMetrics)
}

// Center the visible reference glyph rather than the line's ascent/descent box.
// Leading stays symmetric, so the correction is independent of line height.
func inlineCenterOffset(label string, font n.Font) float32 {
	m := inlineFontMetrics(label, font)
	return m.center - (m.ascent-m.descent)/2
}

func inlineIconSpan(label string, font n.Font, size, gap float32) n.Span {
	above := size/2 + inlineFontMetrics(label, font).center
	return n.Span{Text: "\uFFFC", ObjectWidth: size + gap, ObjectHeight: above, ObjectDescent: size - above}
}

func inlineIconText(c *n.Context, icon *n.SVG, label string, font n.Font, size, gap float32, color n.Color) n.Element {
	return n.RichText(c,
		inlineIconSpan(label, font, size, gap),
		n.Span{Text: label},
	).Font(font.Family).FontSize(font.Size).FontWeight(font.Weight).FixedLineHeight(20).SingleLine().TextColor(color).Label(label).
		DrawObjects(func(p *n.Painter, _ int, r n.Rect) {
			r.W = size
			p.Icon(icon, r, color)
		})
}

// A separate icon with text-baseline metrics preserves stable layout columns.
func inlineSymbol(c *n.Context, icon *n.SVG, label string, font n.Font, size float32, color n.Color, rotation ...float32) n.Element {
	return inlineSymbolWithAnimation(c, icon, label, font, size, color, motionAnimation(c, 160*time.Millisecond), rotation...)
}

func inlineSymbolWithAnimation(c *n.Context, icon *n.SVG, label string, font n.Font, size float32, color n.Color, animation n.Animation, rotation ...float32) n.Element {
	m := inlineFontMetrics(label, font)
	e := n.RichText(c, n.Span{Text: "\uFFFC", ObjectWidth: size, ObjectHeight: m.ascent, ObjectDescent: m.descent}).
		Font(font.Family).FontSize(font.Size).FontWeight(font.Weight).FixedLineHeight(20).Role(n.RoleNone)
	angle := float32(0)
	if len(rotation) > 0 {
		angle = rotation[0]
		if animation.Duration > 0 {
			angle = e.AnimateTo("disclosure-angle", angle, animation)
		}
	}
	return e.DrawObjects(func(p *n.Painter, _ int, r n.Rect) {
		r.Y += m.ascent - (size/2 + m.center)
		r.H = size
		p.Transform(n.Rotation(angle), r.X+r.W/2, r.Y+r.H/2, func() { p.Icon(icon, r, color) })
	})
}

func transcriptMarkerSlot(c *n.Context) n.Element {
	return n.Row(c).Size(transcriptGlyphSlot, 20).Shrink(0).AlignItems(n.Baseline).Justify(n.Center)
}

func transcriptStatusDot(c *n.Context, label string, font n.Font, ink n.Color, pulse bool, phase ...time.Time) n.Element {
	return transcriptMarkerSlot(c).Children(func() {
		statusDot(c, label, font, ink, pulse, phase...)
	})
}

func transcriptSymbol(c *n.Context, icon *n.SVG, label string, font n.Font, ink n.Color) n.Element {
	metrics := inlineFontMetrics(label, font)
	return n.RichText(c, n.Span{Text: "\uFFFC", ObjectWidth: transcriptGlyphSlot, ObjectHeight: metrics.ascent, ObjectDescent: metrics.descent}).
		Font(font.Family).FontSize(font.Size).FontWeight(font.Weight).FixedLineHeight(20).Role(n.RoleNone).Shrink(0).
		DrawObjects(func(p *n.Painter, _ int, r n.Rect) {
			r.Y += metrics.ascent - transcriptGlyphSlot/2 - metrics.center
			r.W, r.H = transcriptGlyphSlot, transcriptGlyphSlot
			p.Icon(icon, r, ink)
		})
}

// Normalize each monochrome path by optical area and constant stroke weight so
// narrow, square, and wide glyphs carry uniform visual mass around the command
// prompt baseline.
func newTranscriptIcon(path string) *n.SVG {
	return conversationui.OpticalNormalize(path, conversationui.TranscriptIconSpec)
}

func newFooterIcon(path string) *n.SVG {
	return conversationui.OpticalNormalize(path, conversationui.FooterIconSpec)
}

func newInlineTagIcon(path string) *n.SVG {
	return conversationui.OpticalNormalize(path, conversationui.InlineTagIconSpec)
}
