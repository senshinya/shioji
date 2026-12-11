package ui

import (
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

const (
	compactDialogRadius         = 12
	compactDialogBorder         = 1
	compactDialogWindowInset    = 16
	compactDialogTitleHeight    = 22
	compactDialogTitleGap       = 8
	compactDialogFooterGap      = 12
	compactDialogButtonGap      = 8
	compactDialogVerticalChrome = 2 * (configurationDialogInset + compactDialogBorder)
	dialogBackdropOpacity       = .16
)

var (
	dialogSurfaceStyle = s.Of(
		s.Radius(compactDialogRadius),
		s.Background(colorRaised),
		s.BorderWidth(compactDialogBorder),
		s.BorderColor(s.Palette.Border),
		s.Shadow(s.BoxShadow{X: 0, Y: 8, Blur: 28, Spread: 0, Color: s.RGBA(0, 0, 0, dialogBackdropOpacity)}),
	)
	dialogBackdropStyle = s.Of(
		s.Background(s.RGBA(0, 0, 0, dialogBackdropOpacity)),
		fadeStyle(180*time.Millisecond),
	)
)

func dialogSurface(panel n.Element, _ *n.Theme) n.Element {
	return panel.Style(dialogSurfaceStyle)
}

func compactDialog(t *n.Theme, open *n.Signal[bool], width float32, build func(n.Element)) {
	c := n.Current()
	trackPopupOpen(open)
	n.DialogBase(open, func(backdrop, panel n.Element) {
		size := c.Size()
		backdrop.Style(dialogBackdropStyle)
		dialogSurface(panel, t).Style(
			s.Width(func() s.Length { return s.Px(min(width, max(0, size.Get().Width-2*compactDialogWindowInset))) }),
			s.MaxHeight(func() s.Length { return s.Px(max(0, size.Get().Height-2*compactDialogWindowInset)) }),
			s.Padding(configurationDialogInset),
			s.Overflow(s.Clip),
			popupMotionStyle(),
		)
		build(panel)
	})
}

func compactDialogContent(title string, body, footer func()) n.Element {
	size := n.Current().Size()
	reserved := float32(2*compactDialogWindowInset + compactDialogVerticalChrome + compactDialogTitleHeight +
		compactDialogTitleGap + compactDialogFooterGap + configurationControlHeight)
	return n.Column().Style(s.Width(s.Fill), s.NoShrink(true)).Children(func() {
		n.Text(title).Style(
			s.Width(s.Fill),
			s.MinWidth(0),
			s.FontSize(configurationSectionSize),
			s.FontWeight(500),
			s.FixedLineHeight(compactDialogTitleHeight),
			s.Height(compactDialogTitleHeight),
			s.SingleLine(true),
			s.Ellipsis("…"),
			s.Margin(0, 0, compactDialogTitleGap, 0),
		).TooltipTruncated()
		n.ScrollView().Key("dialog-body").Style(
			s.Width(s.Fill),
			s.MaxHeight(func() s.Length { return s.Px(max(0, size.Get().Height-reserved)) }),
		).Children(body)
		n.Row().Key("dialog-footer").Style(
			s.Width(s.Fill),
			s.Height(configurationControlHeight),
			s.Align(s.Center),
			s.Gap(compactDialogButtonGap),
			s.Margin(compactDialogFooterGap, 0, 0, 0),
		).Children(footer)
	})
}

func compactDialogPrimary(label string) n.Element {
	return controlFeedback(
		n.PrimaryButton(label).Style(
			s.Height(configurationControlHeight),
			s.Padding(0, 12),
			s.Radius(6),
			s.FontSize(configurationValueSize),
		),
		6,
		true,
	)
}

func compactDialogLeadingAction(label string) n.Element {
	return configurationAction(label).Style(s.MarginStart(-configurationHoverInset))
}
