package ui

import (
	_ "embed"
	"strconv"
	"time"

	"github.com/egoist/mygo"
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
var disclosureDown = designIcon("m6 9 6 6 6-6")
var disclosureRight = designIcon("m9 5 7 7-7 7")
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
var branchIcon = designIcon("M6 3v12a4 4 0 0 0 8 0V8M6 5a2 2 0 1 0 0 .01M14 5a2 2 0 1 0 0 .01M6 18a2 2 0 1 0 0 .01")

// WindowTrafficLightPosition is shared by the main and preference windows.
// Centered vertically with mainWindowTopInset(8) + toolbarActionSize(28)/2 = 22 DIP
// (12 DIP diameter circles occupy Y=16..28, X=16..68, with the red button centered at X=22).
func WindowTrafficLightPosition() *mygo.Point { return &mygo.Point{X: 16, Y: 16} }

const (
	mainToolbarHeight        = 48
	transcriptStartInset     = mainToolbarHeight + mainWindowTopInset
	mainWindowTopInset       = 8
	toolbarActionSize        = 28
	mainToolbarBottomInset   = mainToolbarHeight - mainWindowTopInset - toolbarActionSize
	mainPageTopInset         = 24
	mainPageHeaderHeight     = mainPageTopInset + toolbarActionSize + mainToolbarBottomInset
	sidebarHeaderTopInset    = 6
	sidebarTitlebarHeight    = 28
	sidebarHeaderGap         = 4
	sidebarLeadingInset      = 8
	sidebarTrailingInset     = 8
	sidebarListTrailingInset = 4 + sidebarTrailingInset
	sidebarIconColumnWidth   = 20
	sidebarIconLabelGap      = 3
	sidebarHeadingInset      = 6
	sidebarMetadataInset     = 6
)

func navButton(c *n.Context, icon *n.SVG, label string, color n.Color) n.Element {
	return navButtonWithColors(c, icon, label, color, color, nil)
}

func navButtonWithColors(c *n.Context, icon *n.SVG, label string, textColor, iconColor n.Color, trailing func()) n.Element {
	const size = 13
	return control(c, 8).FillWidth().Height(28).PaddingEnd(sidebarMetadataInset).Justify(n.Start).Radius(8).Label(label).Children(func() {
		n.Row(c).Gap(sidebarIconLabelGap).AlignItems(n.Baseline).Children(func() {
			font := n.Font{Family: c.Theme().Font, Size: size, Weight: 400}
			inlineSymbol(c, icon, label, font, 16, iconColor).Width(sidebarIconColumnWidth).TextAlign(n.Center)
			n.Text(c, label).FontSize(size).FixedLineHeight(20).SingleLine().TextColor(textColor)
		})
		if trailing != nil {
			n.Spacer(c).Grow(1)
			trailing()
		}
	})
}

func (v *View) attentionControl(c *n.Context, t *n.Theme) {
	_, count := v.attentionSummary()
	available := count > 0
	anchor := n.Column(c.Key("attention-entry")).FillWidth()
	anchor.Children(func() {
		textColor, iconColor := t.TextMuted, t.TextMuted
		var trailing func()
		description := "无待处理会话"
		if available {
			textColor, iconColor = t.Text, t.Warning
			if t.Dark {
				iconColor = n.Hex("#c4a30a")
			}
			value := strconv.Itoa(count)
			description = value + " 个会话待处理"
			trailing = func() {
				n.Text(c, value).Font("Menlo").FontSize(11).FixedLineHeight(20).MinWidth(24).Shrink(0).TextAlign(n.End).
					TextColor(t.TextMuted).Label("待处理会话数：" + value).Role(n.RoleNone)
			}
		}
		button := navButtonWithColors(c, attentionIcon, "待我处理", textColor, iconColor, trailing).
			Description(description).Disabled(!available)
		if button.Clicked() {
			v.nextAttention()
		}
	})
	if !available && anchor.Hovered() && !c.MenuOpen() {
		n.Overlay(c, func() {
			n.Column(c.Key("empty-attention-hint")).Absolute().AttachTo(anchor, n.AnchorEnd, n.AnchorStart).MarginStart(8).PassThrough().Role(n.RoleTooltip).Padding(6, 10).Radius(6).Background(raised(t)).Border(1, t.Border).Shadow(0, 2, 8, 0, n.RGBA(0, 0, 0, .12)).Transition(fadeMotion(c, 100*time.Millisecond)).Children(func() { n.Text(c, "无待处理会话").FontSize(12).FixedLineHeight(18).TextColor(t.Text) })
		})
	}
}
