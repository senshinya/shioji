package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

type configurationFormStyle uint8

const (
	configurationSettingsForm configurationFormStyle = iota
	configurationDeviceForm
	configurationSetupForm
	configurationProfileForm
)

var (
	configurationTextFieldStyle = s.Of(
		s.Width(s.Fill),
		s.Height(configurationControlHeight),
		s.Padding(4, configurationFieldInset),
		s.Radius(configurationFieldRadius),
		s.FontSize(configurationValueSize),
		s.FixedLineHeight(configurationTextLine),
		s.Background(s.Palette.Background),
	)
	configurationTextAreaStyle = s.Of(
		s.SelectionColor(colorEditorSelection),
		s.Width(s.Fill),
		s.FontSize(configurationValueSize),
		s.FixedLineHeight(configurationTextLine),
		s.Padding(4, configurationFieldInset),
		s.Radius(configurationFieldRadius),
		s.Background(s.Palette.Background),
		fieldFeedbackStyle,
	)
	configurationChoiceStyle = s.Of(
		s.Width(s.Fill),
		s.Height(configurationControlHeight),
		s.Padding(0, configurationFieldInset),
		s.Radius(configurationFieldRadius),
		s.Background(s.Palette.Background),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
	)
	configurationInlineErrorStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(8, 10),
		s.Radius(6),
		s.Background(s.Palette.Danger.Alpha(0.08)),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Danger.Alpha(0.22)),
		s.Gap(8),
		s.Align(s.Start),
	)
)

func configurationFormRow(label string, formStyle configurationFormStyle, build func(), top ...bool) n.Element {
	c := n.Current()
	alignTop := formStyle == configurationSetupForm || len(top) > 0 && top[0]
	rowAttrs := []s.Attr{
		s.Width(s.Fill),
		s.MinHeight(configurationRowHeight),
		s.Gap(configurationSectionGap),
		s.Align(s.Center),
	}
	if alignTop && formStyle == configurationProfileForm {
		rowAttrs = append(rowAttrs, s.PaddingTop(configurationFieldInset), s.Align(s.Start))
	} else if alignTop {
		rowAttrs = append(rowAttrs, s.Padding(6, 0), s.Align(s.Start))
	}
	if formStyle == configurationSettingsForm {
		rowAttrs = append(rowAttrs, s.BorderWidth(0, 0, .5, 0), s.BorderColor(s.Palette.Border))
	}
	row := n.Row().Key(label).Style(rowAttrs...)
	size := c.Size()
	row.Children(func() {
		labelAttrs := []s.Attr{
			s.FontSize(configurationLabelSize),
			s.FixedLineHeight(configurationTextLine),
			s.Grow(1),
			s.Y(func() float32 {
				return inlineCenterOffset(label, n.Font{Family: c.Theme().Font, Size: configurationLabelSize, Weight: 400})
			}),
		}
		if alignTop && formStyle != configurationProfileForm {
			labelAttrs = append(labelAttrs, s.Padding(4, 0))
		}
		if formStyle == configurationSetupForm && label != "" {
			labelAttrs = append(labelAttrs, s.MinWidth(104))
		}
		n.Text(label).Style(labelAttrs...)
		if formStyle == configurationSettingsForm {
			build()
			return
		}
		controlAttrs := []s.Attr{
			s.Width(func() s.Length { return s.Px(configurationControlWidthFor(formStyle, size.Get().Width)) }),
		}
		if formStyle == configurationProfileForm || formStyle == configurationSetupForm {
			controlAttrs = append(controlAttrs, s.MinWidth(0), s.Shrink(1))
		}
		n.Column().Style(controlAttrs...).Children(build)
	})
	return row
}

func configurationControlWidth(formStyle configurationFormStyle) float32 {
	c := n.Current()
	return configurationControlWidthFor(formStyle, c.Size().Get().Width)
}

func configurationControlWidthFor(formStyle configurationFormStyle, available float32) float32 {
	width := float32(320)
	if formStyle == configurationDeviceForm {
		width = min(320, (available-296)*.55)
		if available < 900 {
			width = min(320, (available-64)*.55)
		}
	}
	return max(0, width)
}

func configurationFormControlBlock(formStyle configurationFormStyle, build func()) n.Element {
	size := n.Current().Size()
	return n.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
		controlAttrs := []s.Attr{
			s.Width(func() s.Length { return s.Px(configurationControlWidthFor(formStyle, size.Get().Width)) }),
		}
		if formStyle == configurationProfileForm || formStyle == configurationSetupForm {
			controlAttrs = append(controlAttrs, s.MinWidth(0), s.Shrink(1))
		}
		n.Column().Style(controlAttrs...).Children(build)
	})
}

func configurationErrorIcon(label string, weight int) {
	font := n.Font{Family: n.Untrack(n.Current().Theme).Font, Size: 12, Weight: weight}
	inlineSymbol(attentionIcon, label, font, statusIconSize, s.Palette.Danger).Style(s.FixedLineHeight(18), s.AlignSelf(s.Start)).IgnoreInput(true)
}

func configurationInlineError(title, detail, hint string, trailing func()) n.Element {
	ct := n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)}
	return n.Row().Style(configurationInlineErrorStyle).Role(n.RoleStatus).Children(func() {
		message := title
		if message == "" {
			message = detail
		}
		hasDetail := title != "" && detail != "" && detail != title
		weight := 400
		if hasDetail {
			weight = 500
		}
		configurationErrorIcon(message, weight)
		n.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			if hasDetail {
				n.Text(title).Style(s.Width(s.Fill), s.FontSize(12), s.FontWeight(500), s.FixedLineHeight(18), s.TextColor(s.Palette.Danger)).ContentTransition(ct)
				n.Text(detail).Style(s.Width(s.Fill), s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.Danger)).Selectable().ContentTransition(ct)
			} else {
				n.Text(message).Style(s.Width(s.Fill), s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.Danger)).Selectable().ContentTransition(ct)
			}
			if hint != "" {
				n.Text(hint).Style(s.Width(s.Fill), s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
			}
		})
		if trailing != nil {
			trailing()
		}
	})
}

func configurationFieldError(message string) n.Element {
	return n.Row().Style(s.Width(s.Fill), s.Gap(5), s.Align(s.Start), s.Padding(5, 0, 0)).Role(n.RoleStatus).Children(func() {
		configurationErrorIcon(message, 400)
		n.Text(message).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.Danger)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
	})
}

func configurationTextField(value *n.Signal[string]) *n.TextInputElement {
	ed := textField(value)
	ed.Style(configurationTextFieldStyle)
	return ed
}

func configurationTextArea(value *n.Signal[string]) *n.TextAreaElement {
	ed := n.TextAreaBase(value).Lines(3, 6)
	ed.Style(configurationTextAreaStyle)
	return ed
}

func configurationChoiceField(label, value string, disabled bool) n.Element {
	c := n.Current()
	font := n.Font{Family: n.Untrack(c.Theme).Font, Size: configurationValueSize, Weight: 400}
	return control(configurationFieldRadius).Style(configurationChoiceStyle).Label(label).Disabled(disabled).Children(func() {
		n.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Baseline), s.Y(inlineCenterOffset(value, font))).Children(func() {
			n.Text(value).Style(s.SingleLine(true), s.FontSize(configurationValueSize), s.FixedLineHeight(configurationTextLine), s.Grow(1), s.MinWidth(0)).TooltipTruncated().ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
			inlineSymbol(chevron, value, font, 12, s.Palette.TextMuted)
		})
	})
}

func configurationInlinePicker(label string, value func() string, disabled func() bool) n.Element {
	return configurationChoiceFieldDyn(label, value, disabled).Style(s.Width(160), s.Background(colorCodeSurface), s.BorderWidth(0), s.BorderColor(s.Transparent))
}

func configurationChoiceFieldDyn(label string, value func() string, disabled func() bool) n.Element {
	c := n.Current()
	font := n.Font{Family: c.Theme().Font, Size: configurationValueSize, Weight: 400}
	btn := control(configurationFieldRadius).Style(configurationChoiceStyle).Label(label)
	if disabled != nil {
		btn.Disabled(disabled)
	}
	return btn.Children(func() {
		n.Row().Style(
			s.Width(s.Fill),
			s.Gap(8),
			s.Align(s.Baseline),
			s.Y(func() float32 { return inlineCenterOffset(value(), font) }),
		).Children(func() {
			n.Text(value).Style(s.SingleLine(true), s.FontSize(configurationValueSize), s.FixedLineHeight(configurationTextLine), s.Grow(1), s.MinWidth(0)).TooltipTruncated().ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
			inlineSymbol(chevron, n.Untrack(value), font, 12, s.Palette.TextMuted)
		})
	})
}

func configurationSectionTitle(label string) n.Element {
	return n.Text(label).Style(s.FontSize(configurationSectionSize), s.FontWeight(500), s.FixedLineHeight(configurationTitleLine))
}

func configurationAction(label string) n.Element {
	return ghost(label, 6).Style(s.Height(configurationControlHeight), s.Padding(0, configurationHoverInset), s.FontSize(configurationValueSize))
}

func configurationBackAction(destination, label string) n.Element {
	c := n.Current()
	t := n.Untrack(c.Theme)
	return control(5).Style(s.Height(configurationControlHeight), s.AlignSelf(s.Start), s.Padding(0, 4), s.MarginStart(-4)).Label(label).Children(func() {
		inlineIconText(deviceBackIcon, destination, n.Font{Family: t.Font, Size: configurationValueSize}, 12, 4, s.Palette.TextMuted)
	})
}

// Keep the reading edge with neighboring form rows; the feedback surface has
// its own inset on both sides. Stretch accounts for negative margins, whereas
// a fixed FillWidth plus margins would leave one edge short or overflowing.
func configurationRowControl(radius float32) n.Element {
	return control(radius).Style(s.AlignSelf(s.Stretch), s.Margin(0, -configurationHoverInset), s.Padding(0, configurationHoverInset))
}

// Native checkbox semantics with the same font-baseline object slot as inline
// icons. Empty captions can use the neighboring first-line title for its ink.
func configurationCheckbox(value *n.Signal[bool], label string, font n.Font, reference ...string) n.Element {
	ink := label
	if len(reference) > 0 {
		ink = reference[0]
	}
	e := n.CheckboxBase(value).FocusRing(false).Style(s.Height(configurationTextLine), s.Gap(8), s.Align(s.Baseline)).Label(label)
	anim := nonMotionAnimation(140 * time.Millisecond)
	fill := n.AnimateColorTo(func() s.Color {
		if value.Get() {
			return s.Palette.Accent
		}
		return s.Palette.Background
	}, anim)
	border := n.AnimateColorTo(func() s.Color {
		if value.Get() {
			return s.Palette.Accent
		}
		return colorCheckboxBorder
	}, anim)
	checkOp := n.AnimateTo(func() float32 {
		if value.Get() {
			return 1
		}
		return 0
	}, anim)
	m := inlineFontMetrics(ink, font)
	var box n.Element
	e.Children(func() {
		n.RichText(func() {
			box = n.Box().Style(
				s.Width(14),
				s.Height(14),
				s.BaselineShift(m.center-7),
			).Draw(func(p *n.Painter, r n.Rect) {
				op := checkOp.Peek()
				p.Fill(r, fill.Peek(), 3)
				if op < 1 {
					p.Border(r, border.Peek(), 1, 3)
				}
				if op > .01 {
					p.Icon(check, r, s.Palette.AccentText.Alpha(op))
				}
				if e.FocusVisible() {
					p.FocusRing(r, 3)
				}
			})
		}).Style(
			fontStyleAttr(font),
			s.FixedLineHeight(configurationTextLine),
			s.SingleLine(true),
			s.NoShrink(true),
		).Role(n.RoleNone)
		if label != "" {
			n.Text(label).Style(s.FontSize(font.Size), s.FixedLineHeight(configurationTextLine), s.TextColor(s.Palette.TextMuted))
		}
	})
	n.Effect(func() {
		fill.Get()
		border.Get()
		checkOp.Get()
		e.FocusVisible()
		box.Repaint()
	})
	return e
}
