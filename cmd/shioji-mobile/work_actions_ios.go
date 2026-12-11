package main

import (
	"math"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func (a *mobileApp) openWorkSource(page *mygo.Window, source domain.Session, work domain.WorkActivity) {
	current := a.sessionByID(source.ID)
	if current.ID == "" || current.ThreadID != source.ThreadID ||
		current.WorkspaceID != source.WorkspaceID || !a.pageCurrent(page) {
		return
	}
	detail := a.model.Details[source.ID]
	cached := !a.model.Connected || a.controller == nil
	if cached && mobileclient.WorkSourceAnchor(detail, work) == "" {
		return
	}
	jump := transcriptJump{session: source.ID, thread: source.ThreadID, item: work.SourceItemID,
		center: true, ready: cached, workSource: &work}
	if a.wide && a.chat == nil && a.pageCurrent(a.detail) {
		a.selectConversation(source.ID, jump)
		a.callUIKit("showPage", map[string]uintptr{"window": a.detail.NativeHandle()}, nil)
		return
	}
	a.openConversationFrom(page, source.ID, jump)
}

func (a *mobileApp) workDetailActions(c *ui.Context, page *mygo.Window, source domain.Session, work domain.WorkActivity, latest func(), output string) {
	if work.SourceItemID == "" && latest == nil && output == "" {
		return
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).MinHeight(mobileTapSize(c)).Gap(4).Children(func() {
		if work.SourceItemID != "" {
			available := a.model.Connected && a.controller != nil ||
				mobileclient.WorkSourceAnchor(a.model.Details[source.ID], work) != ""
			action(c.Key("source"), "定位来源", func() {
				a.openWorkSource(page, source, work)
			}).PaddingX(2).Disabled(!available)
		}
		ui.Spacer(c)
		if latest != nil {
			action(c.Key("latest"), "最新输出", latest).PaddingX(4).Label("跟随最新输出")
		}
		if output != "" {
			iconButton(c.Key("copy-output"), "复制后台输出", copySymbol, footerIconSize, func() {
				mygo.Clipboard.WriteText(output)
				c.AddToast(ui.Toast{ID: "work-output-copied", Title: "已复制后台输出", Timeout: 1500 * time.Millisecond})
			})
		}
	})
}

func workScrollMotion(c *ui.Context) ui.Animation {
	if c.Preferences().ReduceMotion {
		return ui.Animation{}
	}
	return ui.Animation{Duration: 320 * time.Millisecond, Ease: mobileComposerMotionEase}
}

func mobileWorkLatestButton(c *ui.Context, dock ui.Element, list *ui.ListState, caption string, started *time.Time, live bool, onClick func()) {
	p := palette(c)
	button := mobileButton(c, "跟随最新输出", onClick).KeepFocus().Value(caption).AlignItems(ui.Center).Justify(ui.Center).
		AttachTo(dock, ui.AnchorTop, ui.AnchorBottom).Margin(0, 0, 4, 0).ZIndex(2).
		Transition(mobileLiftFade(c, 160*time.Millisecond, 6))
	const padding, gap, border = 10, 5, 1
	font := mobileStatusFont(c, captionTextSize)
	textWidth, _ := ui.ShapeText(caption, font, 0).Size()
	width := 2*(padding+border) + textWidth + footerIconSize + gap
	if live {
		width += transcriptGlyphSlot + gap
	}
	target := max(float32(math.Ceil(float64(width))), mobileTapSize(c))
	shown := button.AnimateTo("latest-width", target, mobileTitleMotion)
	button.Width(shown)
	if list != nil {
		if pane := list.Bounds(c); pane.W > 0 {
			button.MaxWidth(max(mobileTapSize(c), pane.W-2*pageInset))
		}
	}
	button.Children(func() {
		ink := p.secondary
		lineHeight := mobileStatusLineHeight(font)
		chip := ui.Row(c.Key("chip")).FillWidth().Height(max(28, lineHeight+6)).PaddingX(padding).
			AlignItems(ui.Center).Justify(ui.Center).Radius(14).Background(p.floating).Border(border, p.floatingEdge).
			PassThrough().Transition(ui.ElementTransition{Colors: true, Duration: mobilePanelTransition.Duration, Ease: ui.EaseOut})
		chip.Children(func() {
			line := c.Key("content")
			row := ui.Row(line.Key(live)).MinWidth(0).Shrink(1).AlignItems(ui.Baseline).Gap(gap).PassThrough().Transition(mobileFeedbackFade(160 * time.Millisecond)).
				Transform(ui.Translation(0, -inkCenterOffset(caption, font)))
			var sweep *mobileToolSweep
			var phase time.Time
			if live {
				phase = *ui.Local(row, "latest-sweep-start", c.Now)
				if started != nil && !started.IsZero() {
					phase = *started
				}
				sweep = newMobileToolSweep(line, row, phase)
			}
			row.Children(func() {
				arrow := func() {
					transcriptGlyph(line.Key("arrow"), caption, font, footerIconSize, footerIconSize, func(p *ui.Painter, r ui.Rect) {
						paintCenteredSymbol(p, latestMobileSymbol, r, sweep.color(p, r, ink))
					})
				}
				if live {
					mobileToolStatusDotAt(line.Key("dot"), caption, font, sweep, phase)
				} else {
					arrow()
				}
				sweep.caption(line.Key("caption"), caption, ui.ContentTransition{Animation: &ui.Animation{Duration: 160 * time.Millisecond}})
				if live {
					arrow()
				}
			})
		})
	})
}
