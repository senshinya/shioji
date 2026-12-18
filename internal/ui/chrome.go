package ui

import (
	_ "embed"
	"strconv"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

// OpenAI brand asset: https://cdn.openai.com/brand/OpenAI-Logos-2025.zip
//
//go:embed assets/openai-monoblossom.svg
var openAIBlossomSVG []byte

var openAIBlossom = n.MustParseSVG(openAIBlossomSVG)

const searchIconPath = "M14 14l4 4M15 8.5a6.5 6.5 0 1 1-13 0 6.5 6.5 0 0 1 13 0"

var searchIcon = svg(searchIconPath)

// Eight equally spaced teeth keep the visible contour square in a 16px slot.
var settingsIcon = svg("M16.18 8.34 18.12 8.86 18.12 11.14 16.18 11.66 15.54 13.2 16.55 14.94 14.94 16.55 13.2 15.54 11.66 16.18 11.14 18.12 8.86 18.12 8.34 16.18 6.8 15.54 5.06 16.55 3.45 14.94 4.46 13.2 3.82 11.66 1.88 11.14 1.88 8.86 3.82 8.34 4.46 6.8 3.45 5.06 5.06 3.45 6.8 4.46 8.34 3.82 8.86 1.88 11.14 1.88 11.66 3.82 13.2 4.46 14.94 3.45 16.55 5.06 15.54 6.8ZM13 10a3 3 0 1 1-6 0 3 3 0 0 1 6 0")

// Frozen paths retain their original 24px coordinate system.
func designIcon(path string) *n.SVG {
	return n.MustParseSVG([]byte(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="` + path + `" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>`))
}

const shieldIconPath = "M12 2 3 6v6c0 6 9 10 9 10s9-4 9-10V6ZM8 12l3 3 5-6"

var shieldIcon = designIcon(shieldIconPath)
var disclosureDown = svg("M5 7.5l5 5 5-5")
var disclosureRight = svg("M7.5 5 12.5 10l-5 5")
var attentionIcon = svg("M10 3l8 14H2zM10 7v4M10 14v.2")
var sidebarIcon = svg("M2 3h16v14H2zM12 3v14")
var leftSidebarIcon = svg("M2 3h16v14H2zM7.5 3v14")
var navBackIcon = svg("M12.5 5 7.5 10l5 5")
var navForwardIcon = svg("M7.5 5 12.5 10l-5 5")
var composeSessionIcon = svg("M11 3.5H5a2 2 0 0 0-2 2v9.5a2 2 0 0 0 2 2h9.5a2 2 0 0 0 2-2V9M15.8 3.2a1.6 1.6 0 0 1 2.2 2.2L10.4 13l-3 .8.8-3 7.6-7.6Z")
var bellOffIcon = svg("M3 3l14 14M8 4.2A4.5 4.5 0 0 1 14.5 8.5v2.6l1.3 2M6.2 7.2A4.5 4.5 0 0 0 5.5 9v3.5L4 14.5h9.5M8.5 16.8a1.7 1.7 0 0 0 3 0")
var copyReplyIcon = svg("M7 3h9a1 1 0 0 1 1 1v10M4 6h9a1 1 0 0 1 1 1v10H3V7a1 1 0 0 1 1-1z")
var sessionStopMarker = svg("M5 10h10")
var closeIcon = svg("M5 5l10 10M15 5L5 15")
var branchIcon = svg("M6 6v8M6 13c0-4 8-2 8-7M6 2a2 2 0 1 0 .01 0M14 2a2 2 0 1 0 .01 0M6 14a2 2 0 1 0 .01 0")

var colorAttentionWarning = s.LightDark(s.Hex("#8f4c00"), s.Hex("#c4a30a"))

// An explicit cursor puts the whole surface in MyGo's pointer hit test.
// Children still take priority, and blank space doesn't become a button.
var overlayHitArea = s.Cursor(s.CursorDefault)

// WindowTrafficLightPosition is shared by the main and preference windows.
// Centered vertically with mainWindowTopInset(8) + toolbarActionSize(28)/2 = 22 DIP
// (12 DIP diameter circles occupy Y=16..28, X=16..68, with the red button centered at X=22).
func WindowTrafficLightPosition() *mygo.Point { return &mygo.Point{X: 16, Y: 16} }

const (
	mainToolbarHeight        = 48
	transcriptStartInset     = mainToolbarHeight + mainWindowTopInset
	mainWindowTopInset       = 8
	toolbarActionSize        = 28
	toolbarIconSize          = 16
	cornerIconSize           = 12
	mainToolbarBottomInset   = mainToolbarHeight - mainWindowTopInset - toolbarActionSize
	mainPageTopInset         = 24
	mainPageHeaderHeight     = mainPageTopInset + toolbarActionSize + mainToolbarBottomInset
	sidebarHeaderTopInset    = 6
	sidebarTitlebarHeight    = 28
	sidebarHeaderGap         = 4
	sidebarLeadingInset      = 8
	sidebarTrailingInset     = 8
	sidebarListTrailingInset = sidebarTrailingInset
	sidebarIconColumnWidth   = 20
	sidebarIconLabelGap      = 3
	sidebarHeadingInset      = 6
	sidebarMetadataInset     = 6
)

func navButton(icon *n.SVG, label string, color s.Color) n.Element {
	return navButtonWithColors(icon, label, color, color, nil)
}

func navButtonWithColors(icon *n.SVG, label string, textColor, iconColor s.Color, trailing func()) n.Element {
	c := n.Current()
	const size = 13
	return control(8).Style(s.Width(s.Fill), s.Height(28), s.PaddingEnd(sidebarMetadataInset), s.Justify(s.Start), s.Radius(8)).Label(label).Children(func() {
		n.Row().Style(s.Gap(sidebarIconLabelGap), s.Align(s.Baseline)).Children(func() {
			font := n.Font{Family: n.Untrack(c.Theme).Font, Size: size, Weight: 400}
			inlineSymbol(icon, label, font, 16, iconColor).Style(s.Width(sidebarIconColumnWidth), s.TextAlign(s.Center))
			n.Text(label).Style(s.FontSize(size), s.FixedLineHeight(20), s.SingleLine(true), s.TextColor(textColor))
		})
		if trailing != nil {
			n.Spacer().Style(s.Grow(1))
			trailing()
		}
	})
}

func (v *View) attentionControl(_ *n.Theme) {
	sig := v.signals()
	hovered := n.NewSignal(false)

	countFn := func() int {
		sig.sidebarRev.Get()
		sig.requestsRev.Get()
		_, count := v.attentionSummary()
		return count
	}

	anchor := n.Column().Key("attention-entry").Style(s.Width(s.Fill)).
		OnHover(func(in bool) { hovered.Set(in) })
	anchor.Children(func() {
		n.DynamicOn(countFn, func(count int) {
			available := count > 0
			textColor, iconColor := s.Palette.TextMuted, s.Palette.TextMuted
			var trailing func()
			description := "无待处理会话"
			if available {
				textColor, iconColor = s.Palette.Text, colorAttentionWarning
				value := strconv.Itoa(count)
				description = value + " 个会话待处理"
				trailing = func() {
					n.Text(value).Style(
						s.Font("Menlo"),
						s.FontSize(11),
						s.FixedLineHeight(20),
						s.MinWidth(24),
						s.NoShrink(true),
						s.TextAlign(s.End),
						s.TextColor(s.Palette.TextMuted),
					).Label("待处理会话数：" + value).Role(n.RoleNone)
				}
			}
			navButtonWithColors(attentionIcon, "待我处理", textColor, iconColor, trailing).
				Description(description).
				Disabled(!available).
				OnClick(func() {
					v.nextAttention()
					v.Sync()
				})
		})
	})

	n.Show(func() bool {
		return countFn() == 0 && hovered.Get() && !anyPopupOpen()
	}, func() {
		n.AttachTo(anchor, n.Placement{Side: n.SideRight, Align: s.Start, Offset: 8}, func(panel n.Element) {
			panel.Key("empty-attention-hint").Style(
				s.Padding(6, 10),
				s.Radius(6),
				s.Background(colorRaised),
				s.BorderWidth(1),
				s.BorderColor(s.Palette.Border),
				s.Shadow(s.BoxShadow{X: 0, Y: 2, Blur: 8, Spread: 0, Color: s.RGBA(0, 0, 0, .12)}),
				fadeStyle(100*time.Millisecond),
			).PassThrough(true).Role(n.RoleTooltip).Children(func() {
				n.Text("无待处理会话").Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.Text))
			})
		})
	})
}
