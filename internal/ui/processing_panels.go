package ui

import (
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

const (
	processingPanelBorder                  = 1
	processingPanelInset                   = 16
	processingPanelExpandedInset           = 16
	processingPanelHeadingLine             = 20
	processingPanelHeadingRow              = 28
	processingPanelExpandedDisclosureInset = 12
	processingPanelFoldedDisclosureInset   = 4
	// The native 13/20 heading has 5 DIP above its visible glyphs.
	// Allow for that space when matching the bottom action's visible edge.
	processingPanelHeadingInset = processingPanelExpandedInset - 5
	// Shift the expanded disclosure content within its existing height so
	// the title ink and the bottom button have the same clearance.
	processingPanelDisclosureShift = 4.5
	processingPanelDisclosureInset = 2
	processingPanelActionHeight    = 28
	processingPanelIconSize        = 14
	processingPanelIconGap         = 8
	processingPanelTextInset       = processingPanelIconSize + processingPanelIconGap
)

var colorProcessingPanel = s.LightDark(s.Hex("#f6f6f6"), s.Hex("#1d1d1d"))

func processingPanelSurface(e n.Element, _ *n.Theme) n.Element {
	return e.Style(overlayHitArea, s.Radius(10), s.Background(colorProcessingPanel), s.BorderWidth(processingPanelBorder), s.BorderColor(s.Palette.Border))
}

func processingPanelDisclosure() n.Element {
	return control(4).Style(s.Height(24), s.NoShrink(true), s.Padding(0, processingPanelDisclosureInset, 0, processingPanelDisclosureInset), s.MarginStart(-processingPanelDisclosureInset), s.Justify(s.Start))
}

func processingPanelColor(t *n.Theme) s.Color {
	if t != nil && t.Dark {
		return s.Hex("#1d1d1d")
	}
	return s.Hex("#f6f6f6")
}
func processingPanelDivider(_ *n.Theme) {
	n.Column().Style(s.Width(s.Fill), s.Height(1), s.Background(s.Palette.Border))
}
