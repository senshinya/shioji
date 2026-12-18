package ui

import (
	"sync"
	"time"
	"unicode"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/conversationui"
)

const messageFooterGap = 8
const messageFooterActionWidth = 16
const transcriptGlyphSlot = conversationui.ActivityGlyphSlot
const transcriptCaptionSize = conversationui.ActivityTextSize

// Small status captions use a lighter mark than toolbar actions or activity icons.
const statusIconSize = 12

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

func fontStyleAttr(font n.Font) s.Attr {
	var attrs [5]s.Attr
	count := 0
	if font.Family != "" {
		attrs[count] = s.Font(font.Family)
		count++
	}
	if font.Size > 0 {
		attrs[count] = s.FontSize(font.Size)
		count++
	}
	if font.Weight > 0 {
		attrs[count] = s.FontWeight(font.Weight)
		count++
	}
	if font.Italic {
		attrs[count] = s.Italic(true)
		count++
	}
	if font.Features != "" {
		attrs[count] = s.FontFeatures(font.Features)
		count++
	}
	return s.Of(attrs[:count]...)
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
		layout := n.ShapeText(reference, fontStyleAttr(font), 0)
		var asc, desc float32
		if len(layout.Lines) > 0 {
			asc, desc = layout.Lines[0].Ascent, layout.Lines[0].Descent
		}
		center, _ = iconReferenceCenters.LoadOrStore(key, iconFontMetrics{-(ink.Y + ink.H/2), asc, desc})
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

func inlineIconText(icon *n.SVG, label string, font n.Font, size, gap float32, color s.Color) n.Element {
	m := inlineFontMetrics(label, font)
	return n.RichText(func() {
		n.Box().Style(
			s.Width(size),
			s.Height(size),
			s.MarginEnd(gap),
			s.BaselineShift(m.center-size/2),
		).Draw(func(p *n.Painter, r n.Rect) {
			p.Icon(icon, r, color)
		})
		n.Text(label)
	}).Style(
		fontStyleAttr(font),
		s.FixedLineHeight(20),
		s.SingleLine(true),
		s.TextColor(color),
	).Label(label)
}

// inlineIconTextDyn renders an optically aligned icon + reactive label.
func inlineIconTextDyn(icon *n.SVG, label func() string, font n.Font, size, gap float32, color s.Color) n.Element {
	return n.RichText(func() {
		n.Box().Style(
			s.Width(size),
			s.Height(size),
			s.MarginEnd(gap),
			s.BaselineShift(func() float32 {
				return inlineFontMetrics(label(), font).center - size/2
			}),
		).Draw(func(p *n.Painter, r n.Rect) {
			p.Icon(icon, r, color)
		})
		n.Text(label)
	}).Style(
		fontStyleAttr(font),
		s.FixedLineHeight(20),
		s.SingleLine(true),
		s.TextColor(color),
	).Label(label)
}

// inlineIconTextColor renders an optically aligned icon + label whose ink follows colorFn.
func inlineIconTextColor(icon *n.SVG, label string, font n.Font, size, gap float32, colorFn func() s.Color) n.Element {
	m := inlineFontMetrics(label, font)
	var box n.Element
	el := n.RichText(func() {
		box = n.Box().Style(
			s.Width(size),
			s.Height(size),
			s.MarginEnd(gap),
			s.BaselineShift(m.center-size/2),
		).Draw(func(p *n.Painter, r n.Rect) {
			p.Icon(icon, r, n.Untrack(colorFn))
		})
		n.Text(label)
	}).Style(
		fontStyleAttr(font),
		s.FixedLineHeight(20),
		s.SingleLine(true),
		s.TextColor(colorFn),
	).Label(label)
	n.Effect(func() {
		colorFn()
		box.Repaint()
	})
	return el
}

// A separate icon with text-baseline metrics preserves stable layout columns.
func inlineSymbol(icon *n.SVG, label string, font n.Font, size float32, color s.Color, rotation ...float32) n.Element {
	angle := float32(0)
	if len(rotation) > 0 {
		angle = rotation[0]
	}
	return inlineSymbolStatic(icon, label, font, size, color, angle)
}

func inlineSymbolWithAnimation(icon *n.SVG, label string, font n.Font, size float32, color s.Color, _ n.Animation, rotation ...float32) n.Element {
	angle := float32(0)
	if len(rotation) > 0 {
		angle = rotation[0]
	}
	return inlineSymbolStatic(icon, label, font, size, color, angle)
}

// Rasterize the final right-facing paths directly. Rotating the small glyph
// after rasterization can shift its ink at fractional baseline positions.
func drawInlineSymbol(p *n.Painter, icon *n.SVG, r n.Rect, color s.Color, angle float32) {
	if angle == -90 {
		switch icon {
		case disclosureDown:
			icon, angle = disclosureRight, 0
		case chevron:
			icon, angle = foldedChevron, 0
		}
	}
	if angle == 0 {
		p.Icon(icon, r, color)
		return
	}
	p.Transform(n.Rotation(angle).Around(r.X+r.W/2, r.Y+r.H/2), func() { p.Icon(icon, r, color) })
}

func inlineSymbolStatic(icon *n.SVG, label string, font n.Font, size float32, color s.Color, angle float32) n.Element {
	m := inlineFontMetrics(label, font)
	return n.RichText(func() {
		n.Box().Style(
			s.Width(size),
			s.Height(m.ascent+m.descent),
			s.BaselineShift(-m.descent),
		).Draw(func(p *n.Painter, r n.Rect) {
			r.Y += m.ascent - (size/2 + m.center)
			r.H = size
			drawInlineSymbol(p, icon, r, color, angle)
		})
	}).Style(
		fontStyleAttr(font),
		s.FixedLineHeight(20),
		s.SingleLine(true),
		s.NoShrink(true),
	).Role(n.RoleNone)
}

// inlineSymbolRotated renders a baseline-aligned symbol whose rotation follows angleFn
// smoothly using n.AnimateTo + n.Effect -> box.Repaint().
func inlineSymbolRotated(icon *n.SVG, label string, font n.Font, size float32, color s.Color, animation n.Animation, angleFn func() float32) n.Element {
	m := inlineFontMetrics(label, font)
	var anim *n.Animated
	if angleFn != nil && animation.Duration > 0 {
		anim = n.AnimateTo(angleFn, animation)
	}
	var box n.Element
	el := n.RichText(func() {
		box = n.Box().Style(
			s.Width(size),
			s.Height(m.ascent+m.descent),
			s.BaselineShift(-m.descent),
		).Draw(func(p *n.Painter, r n.Rect) {
			r.Y += m.ascent - (size/2 + m.center)
			r.H = size
			angle := float32(0)
			if anim != nil {
				angle = anim.Peek()
			} else if angleFn != nil {
				angle = n.Untrack(angleFn)
			}
			drawInlineSymbol(p, icon, r, color, angle)
		})
	}).Style(
		fontStyleAttr(font),
		s.FixedLineHeight(20),
		s.SingleLine(true),
		s.NoShrink(true),
	).Role(n.RoleNone)
	if anim != nil {
		n.Effect(func() {
			anim.Get()
			box.Repaint()
		})
	} else if angleFn != nil {
		n.Effect(func() {
			angleFn()
			box.Repaint()
		})
	}
	return el
}

// Keep task labels in the same column when a dot changes to a status symbol.
func taskStatusSymbol(icon *n.SVG, label string, font n.Font, ink s.Color) n.Element {
	return inlineSymbol(icon, label, font, statusIconSize, ink).Style(s.Width(transcriptGlyphSlot), s.TextAlign(s.Center))
}

func transcriptMarkerSlot() n.Element {
	return n.Row().Style(s.Width(transcriptGlyphSlot), s.Height(conversationui.ActivityLineHeight), s.NoShrink(true), s.Align(s.Baseline), s.Justify(s.Center))
}

func transcriptStatusDot(label string, font n.Font, ink s.Color, pulse bool, phase ...time.Time) n.Element {
	return transcriptMarkerSlot().Children(func() {
		statusDot(label, font, ink, pulse, phase...)
	})
}

func transcriptSymbol(icon *n.SVG, label string, font n.Font, ink s.Color) n.Element {
	metrics := inlineFontMetrics(label, font)
	return n.RichText(func() {
		n.Box().Style(
			s.Width(transcriptGlyphSlot),
			s.Height(metrics.ascent+metrics.descent),
			s.BaselineShift(-metrics.descent),
		).Draw(func(p *n.Painter, r n.Rect) {
			r.Y += metrics.ascent - transcriptGlyphSlot/2 - metrics.center
			r.W, r.H = transcriptGlyphSlot, transcriptGlyphSlot
			p.Icon(icon, r, ink)
		})
	}).Style(
		fontStyleAttr(font),
		s.FixedLineHeight(conversationui.ActivityLineHeight),
		s.SingleLine(true),
		s.NoShrink(true),
	).Role(n.RoleNone)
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
