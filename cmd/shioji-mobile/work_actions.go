//go:build ios || android

package main

import (
	"math"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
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

func (a *mobileApp) workDetailActions(page *mygo.Window, source domain.Session, work domain.WorkActivity, latest func(), output string) {
	c := ui.Current()
	if work.SourceItemID == "" && latest == nil && output == "" {
		return
	}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.MinHeight(mobileTapSize()), s.Gap(4)).Children(func() {
		if work.SourceItemID != "" {
			available := a.model.Connected && a.controller != nil ||
				mobileclient.WorkSourceAnchor(a.model.Details[source.ID], work) != ""
			action("定位来源", func() {
				a.openWorkSource(page, source, work)
			}).Style(s.Padding(0, 2, 0, 2)).Disabled(!available)
		}
		ui.Spacer()
		if latest != nil {
			action("最新输出", latest).Style(s.Padding(0, 4, 0, 4)).Label("跟随最新输出")
		}
		if output != "" {
			iconButton("复制后台输出", copySymbol, footerIconSize, func() {
				mygo.Clipboard.WriteText(output)
				c.AddToast(ui.Toast{ID: "work-output-copied", Title: "已复制后台输出", Timeout: 1500 * time.Millisecond})
			})
		}
	})
}

func workScrollMotion() ui.Animation {
	c := ui.Current()
	if c.Preferences().ReduceMotion {
		return ui.Animation{}
	}
	return ui.Animation{Duration: 320 * time.Millisecond, Ease: mobileComposerMotionEase}
}

func mobileWorkLatestButton(dock ui.Element, list *mobileTranscriptList, caption string, started *time.Time, live bool, onClick func()) {
	c := ui.Current()
	const padding, gap, border = 10, 5, 1
	font := mobileStatusFont(captionTextSize)
	textWidth := ui.ShapeText(caption, fontStyleAttr(font), 0).Width
	width := 2*(padding+border) + textWidth + footerIconSize + gap
	if live {
		width += transcriptGlyphSlot + gap
	}
	target := max(float32(math.Ceil(float64(width))), mobileTapSize())
	ui.AttachTo(dock, ui.Placement{Side: ui.SideTop, Align: s.Center, Offset: 4}, func(panel ui.Element) {
		panel.Style(s.ZIndex(2), mobileLiftFadeStyle(160*time.Millisecond, 6))
		button := mobileButton("跟随最新输出", onClick).KeepFocus().Value(caption).Style(
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Width(target),
			ui.Animate(&ui.Transition{Animation: mobileTitleMotion, Size: true}),
		)
		if pane := mobileTranscriptListBounds(list); pane.W > 0 {
			button.Style(s.MaxWidth(max(mobileTapSize(), pane.W-2*pageInset)))
		}
		button.Children(func() {
			ink := mobilePalette.secondary
			lineHeight := mobileStatusLineHeight(font)
			chip := ui.Row().Key("chip").Style(
				s.Width(s.Fill),
				s.Height(max(28, lineHeight+6)),
				s.Padding(0, padding, 0, padding),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Radius(14),
				s.Background(mobilePalette.floating),
				s.BorderWidth(border),
				s.BorderColor(mobilePalette.floatingEdge),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: mobilePanelDuration, Ease: ui.EaseOut}, Colors: true}),
			).PassThrough(true)
			chip.Children(func() {
				row := ui.Row().Key(live).Style(
					s.MinWidth(0),
					s.Shrink(1),
					s.Align(s.Baseline),
					s.Gap(gap),
					s.Y(-inkCenterOffset(caption, font)),
					mobileFeedbackFade(160*time.Millisecond),
				).PassThrough(true)
				var sweep *mobileToolSweep
				var phase time.Time
				if live {
					phase = c.Now()
					if started != nil && !started.IsZero() {
						phase = *started
					}
					sweep = newMobileToolSweep(row, phase)
				}
				row.Children(func() {
					arrow := func() {
						transcriptGlyph(caption, font, footerIconSize, footerIconSize, func(p *ui.Painter, r ui.Rect) {
							paintCenteredSymbol(p, latestMobileSymbol, r, sweep.color(p, r, ink))
						})
					}
					if live {
						mobileToolStatusDotAt(caption, font, sweep, phase)
					} else {
						arrow()
					}
					sweep.caption(caption, ui.ContentTransition{Animation: ui.Animation{Duration: 160 * time.Millisecond}})
					if live {
						arrow()
					}
				})
			})
		})
	})
}
