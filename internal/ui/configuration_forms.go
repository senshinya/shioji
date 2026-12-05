package ui

import (
	n "github.com/egoist/mygo/ui"
	"time"
)

type configurationFormStyle uint8

const (
	configurationSettingsForm configurationFormStyle = iota
	configurationDeviceForm
	configurationSetupForm
	configurationProfileForm
)

func configurationFormRow(c *n.Context, label string, style configurationFormStyle, build func(), top ...bool) n.Element {
	row := n.Row(c.Key(label)).FillWidth().MinHeight(configurationRowHeight).Gap(configurationSectionGap).AlignItems(n.Center)
	alignTop := style == configurationSetupForm || len(top) > 0 && top[0]
	if alignTop {
		row.PaddingY(6).AlignItems(n.Start)
	}
	if style == configurationSettingsForm {
		row.BorderWidth(0, 0, .5, 0).BorderColor(c.Theme().Border)
	}
	row.Children(func() {
		labelView := n.Text(c, label).FontSize(configurationLabelSize).FixedLineHeight(configurationTextLine).Grow(1).Transform(n.Translation(0, inlineCenterOffset(label, n.Font{Family: c.Theme().Font, Size: configurationLabelSize, Weight: 400})))
		if alignTop {
			labelView.PaddingY(4)
		}
		if style == configurationSetupForm && label != "" {
			labelView.MinWidth(104)
		}
		if style == configurationSettingsForm {
			build()
			return
		}
		width := configurationControlWidth(c, style)
		control := n.Column(c).Width(width)
		if style == configurationProfileForm || style == configurationSetupForm {
			control.MinWidth(0).Shrink(1)
		}
		control.Children(build)
	})
	return row
}

func configurationControlWidth(c *n.Context, style configurationFormStyle) float32 {
	width := float32(320)
	if style == configurationDeviceForm {
		available, _ := c.Size()
		width = min(320, (available-296)*.55)
		if available < 900 {
			width = min(320, (available-64)*.55)
		}
	}
	return width
}

func configurationFormControlBlock(c *n.Context, style configurationFormStyle, build func()) n.Element {
	width := configurationControlWidth(c, style)
	return n.Row(c).FillWidth().Justify(n.End).Children(func() {
		control := n.Column(c).Width(width)
		if style == configurationProfileForm || style == configurationSetupForm {
			control.MinWidth(0).Shrink(1)
		}
		control.Children(build)
	})
}

func configurationInlineError(c *n.Context, title, detail, hint string, trailing func()) n.Element {
	t := c.Theme()
	return n.Row(c).FillWidth().Padding(8, 10).Radius(6).Background(t.Danger.Alpha(0.08)).Border(1, t.Danger.Alpha(0.22)).Gap(8).AlignItems(n.Start).Role(n.RoleStatus).Children(func() {
		n.Icon(c, attention).Size(14, 14).Margin(2, 0, 0, 0).TextColor(t.Danger).Shrink(0).IgnoreInput(true).Role(n.RoleNone)
		n.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			if title != "" && detail != "" && detail != title {
				n.Text(c, title).FillWidth().FontSize(12).FontWeight(500).FixedLineHeight(18).TextColor(t.Danger).ContentTransition(n.ContentTransition{Animation: animationPointer(c, 160*time.Millisecond)})
				n.Text(c, detail).FillWidth().FontSize(12).FixedLineHeight(18).TextColor(t.Danger).Selectable().ContentTransition(n.ContentTransition{Animation: animationPointer(c, 160*time.Millisecond)})
			} else {
				message := title
				if message == "" {
					message = detail
				}
				n.Text(c, message).FillWidth().FontSize(12).FixedLineHeight(18).TextColor(t.Danger).Selectable().ContentTransition(n.ContentTransition{Animation: animationPointer(c, 160*time.Millisecond)})
			}
			if hint != "" {
				n.Text(c, hint).FillWidth().FontSize(12).FixedLineHeight(18).TextColor(t.TextMuted)
			}
		})
		if trailing != nil {
			trailing()
		}
	})
}

func configurationFieldError(c *n.Context, message string) n.Element {
	t := c.Theme()
	return n.Row(c).FillWidth().Padding(5, 0, 0).Gap(5).AlignItems(n.Start).Role(n.RoleStatus).Children(func() {
		n.Icon(c, attention).Size(12, 12).Margin(3, 0, 0, 0).TextColor(t.Danger).Shrink(0).IgnoreInput(true).Role(n.RoleNone)
		n.Text(c, message).Grow(1).MinWidth(0).FontSize(12).FixedLineHeight(18).TextColor(t.Danger).ContentTransition(n.ContentTransition{Animation: animationPointer(c, 160*time.Millisecond)})
	})
}

func configurationTextField(c *n.Context, value *string) n.Element {
	return textField(c, value).FillWidth().Height(configurationControlHeight).Padding(4, configurationFieldInset).
		Radius(configurationFieldRadius).FontSize(configurationValueSize).FixedLineHeight(configurationTextLine).Background(c.Theme().Background)
}
func configurationTextArea(c *n.Context, value *string) n.Element {
	return fieldFeedback(c, n.TextAreaBase(c, value).SelectionColor(editorSelection(c.Theme())).FillWidth().Lines(3, 6).
		FontSize(configurationValueSize).FixedLineHeight(configurationTextLine).Padding(4, configurationFieldInset).
		Radius(configurationFieldRadius).Background(c.Theme().Background).Border(1, c.Theme().Border))
}
func configurationChoiceField(c *n.Context, label, value string, disabled bool) n.Element {
	font := n.Font{Family: c.Theme().Font, Size: configurationValueSize, Weight: 400}
	return control(c, configurationFieldRadius).FillWidth().Height(configurationControlHeight).PaddingX(configurationFieldInset).
		Radius(configurationFieldRadius).Background(c.Theme().Background).Border(1, c.Theme().Border).Label(label).Disabled(disabled).Children(func() {
		n.Row(c).FillWidth().Gap(8).AlignItems(n.Baseline).Transform(n.Translation(0, inlineCenterOffset(value, font))).Children(func() {
			n.Text(c, value).SingleLine().FontSize(configurationValueSize).FixedLineHeight(configurationTextLine).Grow(1).MinWidth(0).TooltipWhenTruncated(value).ContentTransition(n.ContentTransition{Animation: animationPointer(c, 160*time.Millisecond)})
			inlineSymbol(c, chevron, value, font, 12, c.Theme().TextMuted)
		})
	})
}
func configurationSectionTitle(c *n.Context, label string) n.Element {
	return n.Text(c, label).FontSize(configurationSectionSize).FontWeight(500).FixedLineHeight(configurationTitleLine)
}
func configurationAction(c *n.Context, label string) n.Element {
	return ghost(c, label, 6).Height(configurationControlHeight).PaddingX(configurationHoverInset).FontSize(configurationValueSize)
}

func configurationBackAction(c *n.Context, destination, label string) n.Element {
	t := c.Theme()
	return control(c, 5).Height(configurationControlHeight).AlignSelf(n.Start).PaddingX(4).MarginStart(-4).Label(label).Children(func() {
		inlineIconText(c, deviceBackIcon, destination, n.Font{Family: t.Font, Size: configurationValueSize}, 12, 4, t.TextMuted)
	})
}

// Keep the reading edge with neighboring form rows; the feedback surface has
// its own inset on both sides. Stretch accounts for negative margins, whereas
// a fixed FillWidth plus margins would leave one edge short or overflowing.
func configurationRowControl(c *n.Context, radius float32) n.Element {
	return control(c, radius).AlignSelf(n.Stretch).MarginX(-configurationHoverInset).PaddingX(configurationHoverInset)
}

// Native checkbox semantics with the same font-baseline object slot as inline
// icons. Empty captions can use the neighboring first-line title for its ink.
func configurationCheckbox(c *n.Context, value *bool, label string, font n.Font, reference ...string) n.Element {
	ink := label
	if len(reference) > 0 {
		ink = reference[0]
	}
	t := c.Theme()
	e := n.CheckboxBase(c, value).Height(configurationTextLine).Gap(8).AlignItems(n.Baseline).Label(label)
	on := *value
	focused := e.FocusVisible()
	anim := nonMotionAnimation(c, 140*time.Millisecond)
	targetFill, targetBorder, targetCheck := t.Background, t.Border.Mix(t.Text, .25), float32(0)
	if on {
		targetFill, targetBorder, targetCheck = t.Accent, t.Accent, 1
	}
	fill := e.AnimateColor("cb-fill", targetFill, anim)
	border := e.AnimateColor("cb-border", targetBorder, anim)
	checkOp := e.AnimateTo("cb-check", targetCheck, anim)
	e.Children(func() {
		n.RichText(c, inlineIconSpan(ink, font, 14, 0)).Font(font.Family).FontSize(font.Size).FontWeight(font.Weight).FixedLineHeight(configurationTextLine).DrawObjects(func(p *n.Painter, _ int, r n.Rect) {
			p.Fill(r, fill, 3)
			if checkOp < 1 {
				p.Stroke(r, border, 3, 1)
			}
			if checkOp > .01 {
				p.Icon(check, r, t.AccentText.Alpha(checkOp))
			}
			if focused {
				p.FocusRing(r, [4]float32{3, 3, 3, 3})
			}
		})
		if label != "" {
			n.Text(c, label).FontSize(font.Size).FixedLineHeight(configurationTextLine).TextColor(t.TextMuted)
		}
	})
	return e
}
