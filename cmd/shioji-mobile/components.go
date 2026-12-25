//go:build ios || android

package main

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/conversationui"
	"shioji/internal/mobileclient"
)

var (
	mobileButtonPressStyle = s.Of(
		s.Pressed(s.Opacity(0.68)),
		ui.Animate(&ui.Transition{
			Animation: mobileNonMotion(90 * time.Millisecond),
			Opacity:   true,
		}),
	)

	mobileRowPressStyle = s.Of(
		s.Radius(8),
		s.Pressed(s.Background(mobilePalette.selected)),
		ui.Animate(&ui.Transition{
			Animation: mobileNonMotion(110 * time.Millisecond),
			Colors:    true,
		}),
	)

	mobileFieldFocusBorder = s.Focused(
		s.BorderWidth(1),
		s.BorderColor(mobilePalette.secondary),
	)

	mobileSearchFocusBorder = s.FocusWithin(
		s.BorderWidth(1),
		s.BorderColor(mobilePalette.secondary),
	)
)

func mobileContent(maxWidth float32) ui.Element {
	return ui.Column().Style(s.Width(s.Percent(100)), s.MaxWidth(maxWidth), s.AlignSelf(s.Center))
}

func mobilePageContent(bottom float32) ui.Element {
	return mobileContent(contentMaxWidth).Style(s.Padding(pageTopInset, pageInset, bottom))
}

func mobilePanel() ui.Element {
	return ui.Column().Style(s.Radius(panelRadius), s.Background(mobilePalette.inset))
}

func mobileInlinePanel() ui.Element {
	return mobilePanel().Style(s.Overflow(s.Clip), mobilePanelStyle)
}

// mobileDisclosureBody animates the space reserved by an inline disclosure panel
// so the conversation and composer follow the same geometry as clipped content.
func mobileDisclosureBody(expanded func() bool, content func(), list ...*mobileTranscriptList) *conversationui.ContentHeight {
	if expanded == nil {
		expanded = func() bool { return false }
	}
	frame := ui.Column().Style(s.Width(s.Fill), s.Overflow(s.Clip), s.NoShrink(true))
	opacity := ui.AnimateTo(func() float32 {
		if expanded() {
			return 1
		}
		return 0
	}, mobileNonMotion(mobilePanelDuration))
	initiallyVisible := ui.Untrack(expanded)
	h := conversationui.AnimatedContentHeight(frame, expanded, initiallyVisible, mobilePanelDuration, func() {
		ui.Column().Key("disclosure-opacity").Style(
			s.Width(s.Fill),
			s.NoShrink(true),
			ui.LiveOpacity(opacity),
		).Children(func() {
			ui.Column().Key("disclosure-content").Style(s.Width(s.Fill), s.NoShrink(true)).Children(content)
		})
	})
	if len(list) > 0 && list[0] != nil {
		targetList := list[0]
		h.OnDelta(func(delta float32) {
			if delta != 0 {
				targetList.ClearFollowAnimation()
			}
		})
	}
	return h
}

const mobileUserBubbleInsetX, mobileUserBubbleInsetY = 14, 10

func mobileUserBubble() ui.Element {
	return ui.Column().Style(
		s.AlignSelf(s.End),
		s.MaxWidth(s.Percent(89)),
		s.Padding(mobileUserBubbleInsetY, mobileUserBubbleInsetX),
		s.Gap(6),
		s.Radius(18),
		s.Background(mobilePalette.inset),
	)
}

func mobileHeaderSize() float32 {
	c := ui.TryCurrent()
	if c == nil {
		return tapSize
	}
	return tapSize / c.Zoom()
}

type mobileKeyboardMotion struct {
	Bottom, Peak     float32
	Moving, Morphing bool
}

func mobileHeaderButton(title string, symbol *ui.SVG, activate func()) ui.Element {
	button := iconButton(title, symbol, toolbarIconSize, activate).Style(
		s.MinWidth(mobileHeaderSize),
		s.MinHeight(mobileHeaderSize),
		s.Width(mobileHeaderSize),
		s.Height(mobileHeaderSize),
	)
	return floatingSurface(button, pillRadius).Style(s.Radius(func() float32 { return mobileHeaderSize() / 2 }))
}

func mobileHeaderPicker(title, accessibleName string, symbol *ui.SVG) ui.Element {
	button := iconAction(title, accessibleName, symbol, inlineIconSize, pickerSymbol, pickerIconSize, 15, 650, nil).Style(
		s.MinHeight(mobileHeaderSize),
		s.Height(mobileHeaderSize),
		s.Shrink(1),
	)
	return floatingSurface(button, pillRadius).Style(s.Radius(func() float32 { return mobileHeaderSize() / 2 }))
}

// mobileComposerSurface returns the floating composer container and a reactive
// geometry memo driven by a retained *ui.Animated progress value.
func mobileComposerSurface(
	key string,
	home bool,
	expanded func() bool,
	send *mobileSendScroll,
	keyboardProgress func() (float32, bool),
	editingQueue func() bool,
) (ui.Element, *ui.Memo[mobileclient.ComposerMetrics]) {
	if expanded == nil {
		expanded = func() bool { return false }
	}
	surface := mobileComposerFrame(home).Key("composer:" + key)

	initialTarget := float32(0)
	if ui.Untrack(expanded) {
		initialTarget = 1
	}
	initial := initialTarget
	if send != nil && send.operation != "" && !send.queued && !send.keyboardComposer && (!send.started || send.progress < 1) {
		initial = send.from + (initialTarget-send.from)*send.progress
	} else if keyboardProgress != nil {
		type kbSample struct {
			v  float32
			ok bool
		}
		sample := ui.Untrack(func() kbSample {
			v, ok := keyboardProgress()
			return kbSample{v: v, ok: ok}
		})
		if sample.ok {
			initial = sample.v
		}
	}

	defaultAnim := ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut}
	progress := ui.NewAnimated(initial, defaultAnim)
	var sendFrames *ui.Signal[struct{}]
	if send != nil {
		send.ensureTick()
		sendFrames = send.frames
	}

	ui.Effect(func() {
		if sendFrames != nil {
			sendFrames.Get()
		}
		target := float32(0)
		if expanded() {
			target = 1
		}
		if send != nil && send.operation != "" && !send.queued && !send.keyboardComposer && (!send.started || send.progress < 1) {
			// Without a keyboard transition, flight also releases the input space.
			progress.Jump(send.from + (target-send.from)*send.progress)
			return
		}
		if keyboardProgress != nil {
			if kp, ok := keyboardProgress(); ok {
				progress.Jump(kp)
				return
			}
		}
		anim := defaultAnim
		if editingQueue != nil && editingQueue() {
			anim = ui.Animation{Duration: mobileQueueArrivalDuration, Ease: mobileComposerMotionEase}
		}
		progress.Animate(target, anim)
	})

	geometry := ui.NewMemo(func() mobileclient.ComposerMetrics {
		p := progress.Get()
		if send != nil {
			send.composerProgress = p
		}
		return mobileclient.ComposerGeometry(p, home, composerLineHeight(), mobileTapSize())
	})
	surface.Style(s.Height(func() float32 { return geometry.Get().Height }))
	return surface, geometry
}

func composerLineHeight() float32 {
	c := ui.TryCurrent()
	scale := float32(1)
	if c != nil {
		scale = c.Preferences().TextScale
	}
	return 1.24 * bodyTextSize * scale
}

func mobileComposerFrame(home bool) ui.Element {
	radius := float32(27)
	if home {
		radius = 24
	}
	return floatingSurface(ui.Column().Style(s.NoShrink(true)), radius)
}

// mobilePullToRefresh wires MyGo 1.0 PullToRefresh with a minimum 450ms visual
// hold so brief refreshes stay smooth and clean up pending timers on unmount.
func mobilePullToRefresh(scroll ui.Element, loading func() bool, onRefresh func()) {
	if onRefresh == nil {
		return
	}
	c := ui.Current()
	refreshing := ui.NewSignal(false)
	var until time.Time
	var cancel func()
	stopTimer := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.OnCleanup(stopTimer)

	scheduleEndCheck := func() {
		stopTimer()
		now := c.Now()
		if now.Before(until) {
			cancel = c.After(until.Sub(now), func() {
				cancel = nil
				if loading == nil || !ui.Untrack(loading) {
					refreshing.Set(false)
				}
			})
			return
		}
		if loading == nil || !ui.Untrack(loading) {
			refreshing.Set(false)
		}
	}

	scroll.PullToRefresh(refreshing, func() {
		until = c.Now().Add(450 * time.Millisecond)
		refreshing.Set(true)
		onRefresh()
		scheduleEndCheck()
	})

	if loading != nil {
		ui.Effect(func() {
			isLoading := loading()
			if !refreshing.Get() || isLoading {
				return
			}
			scheduleEndCheck()
		})
	}
}

func mobilePageBody(content func()) ui.Element {
	return ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(mobilePalette.canvas)).Children(func() {
		mobilePageContent(34).Children(content)
	})
}

func mobilePageWithFooter(content, footer func()) ui.Element {
	var scroll ui.Element
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(mobilePalette.canvas)).Children(func() {
		scroll = ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
			mobilePageContent(pageInset).Children(content)
		})
		mobilePageFooter(footer)
	})
	return scroll
}

func mobilePageFooter(content func()) {
	if content == nil {
		return
	}
	mobileContent(contentMaxWidth).Style(
		s.Padding(10, pageInset),
		s.NoShrink(true),
		s.BorderColor(mobilePalette.line),
		s.BorderWidth(1, 0, 0, 0),
	).Children(content)
}

func mobileMetadataField(title, value, copyLabel string) {
	if value == "" {
		return
	}
	ui.Row().Style(s.Gap(8), s.Align(s.Start), s.MinHeight(mobileTapSize)).Children(func() {
		label(title, 12, mobilePalette.secondary).Style(s.NoShrink(true), s.Width(76), s.Padding(12, 0, 12, 0))
		text := label(value, 13, mobilePalette.ink).Style(s.Grow(1), s.MinWidth(0), s.Padding(12, 0, 12, 0)).Selectable()
		if copyLabel != "" {
			text.Style(s.Font("monospace"), s.FontSize(mobileScaledSize(12)))
			mobileCopyButton(copyLabel, value)
		}
	})
}

func copyTextWithFeedback(id, value, toastTitle string) {
	c := ui.Current()
	if value == "" {
		return
	}
	mygo.Clipboard.WriteText(value)
	mygo.Haptics.Light()
	if toastTitle == "" {
		toastTitle = "已复制"
	}
	if id == "" {
		id = "copied-feedback"
	}
	c.AddToast(ui.Toast{ID: id, Title: toastTitle, Timeout: 1600 * time.Millisecond})
}

func mobileCopyButton(title, value string) {
	c := ui.Current()
	copied := ui.NewSignal(false)
	var cancel func()
	stopTimer := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.OnCleanup(stopTimer)

	copyAction := func() {
		c.WriteClipboardThen(value, func(err error) {
			if err != nil {
				return
			}
			copied.Set(true)
			stopTimer()
			cancel = c.After(2*time.Second, func() {
				cancel = nil
				copied.Set(false)
			})
		})
	}

	ui.Box().Style(s.MinWidth(mobileTapSize), s.MinHeight(mobileTapSize), s.NoShrink(true)).Children(func() {
		ui.DynamicOn(copied.Get, func(showCopied bool) {
			if showCopied {
				mobileButton(title, copyAction).Style(
					s.MinWidth(mobileTapSize),
					s.MinHeight(mobileTapSize),
					s.Padding(0, 6, 0, 6),
					s.Align(s.Center),
					s.Justify(s.Center),
				).Value("已复制").Children(func() {
					oneLine("已复制", captionTextSize, mobilePalette.secondary).PassThrough(true)
				})
				return
			}
			iconButton(title, copySymbol, 16, copyAction)
		})
	})
}

func mobileCard(glyph *ui.SVG, title, description string) {
	ui.Column().Style(s.Padding(12), s.Gap(7), s.Radius(cardRadius), s.Background(mobilePalette.inset)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Icon(glyph).Style(s.Width(inlineIconSize), s.Height(inlineIconSize), s.TextColor(mobilePalette.secondary))
			label(title, bodyTextSize, mobilePalette.ink).Style(s.FontWeight(620))
		})
		if description != "" {
			label(description, 13, mobilePalette.secondary)
		}
	})
}

func remoteStatus(glyph *ui.SVG, title, description string) {
	c := ui.TryCurrent()
	scale := float32(1)
	if c != nil {
		scale = c.Preferences().TextScale
	}
	ui.Column().Style(s.Padding(7, 0, 8), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			alignedSymbol(glyph, title, ui.Font{Size: controlTextSize * scale}, 16, mobilePalette.secondary)
			label(title, controlTextSize, mobilePalette.ink).Style(s.FontWeight(550))
		})
		if description != "" {
			label(description, controlTextSize, mobilePalette.ink).Style(s.Padding(0, 0, 0, 24))
		}
	})
}

func remoteChoiceRow(title, subtitle string, selected func() bool, choose func()) ui.Element {
	if selected == nil {
		selected = func() bool { return false }
	}
	return mobileButton(title, choose).Style(s.MinHeight(55), s.Padding(8, 3), s.Gap(12), s.Align(s.Center)).
		AccessSelected(selected).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).PassThrough(true).Children(func() {
			label(title, controlTextSize, mobilePalette.ink).Style(s.FontWeight(560)).PassThrough(true)
			label(subtitle, captionTextSize, mobilePalette.secondary).PassThrough(true)
		})
		ui.Box().Style(
			s.Width(21), s.Height(21), s.NoShrink(true), s.Radius(10.5),
			s.Align(s.Center), s.Justify(s.Center),
			s.Dynamic(func() s.Attr {
				if selected() {
					return s.Background(mobilePalette.ink)
				}
				return s.Of(s.BorderWidth(1), s.BorderColor(mobilePalette.line))
			}),
		).PassThrough(true).Children(func() {
			ui.Show(selected, func() {
				ui.Icon(checkSymbol).Style(s.Width(13), s.Height(13), s.TextColor(mobilePalette.canvas)).PassThrough(true)
			})
		})
	})
}

func mobileMeter(value func() float64) {
	if value == nil {
		value = func() float64 { return 0 }
	}
	ui.Box().Style(
		s.Height(6), s.Radius(3), s.Background(mobilePalette.inset),
		s.Overflow(s.Clip), s.Margin(4, 0, 8),
	).Children(func() {
		ui.Box().Style(
			s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0),
			s.Width(func() s.Length { return s.Percent(float32(min(100, max(0, value())))) }),
			s.Radius(3), s.Background(mobilePalette.secondary),
		)
	})
}

type mobileSegment struct {
	title    string
	disabled bool
}

func mobileSegments(segments []mobileSegment, selection func() string, change func(string)) {
	if len(segments) == 0 {
		return
	}
	if selection == nil {
		selection = func() string { return segments[0].title }
	}
	c := ui.Current()
	segSpring := ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond}}
	inkAnim := ui.Animate(&ui.Transition{Animation: mobileNonMotion(140 * time.Millisecond), Colors: true})

	if len(segments) >= 5 {
		type segLayout struct {
			widths        []float32
			x             float32
			selectedWidth float32
		}
		layoutMemo := ui.NewMemoFunc(func() segLayout {
			sel := selection()
			textScale := c.Preferences().TextScale
			tap := mobileTapSize()
			fontAttr := s.FontSize(controlTextSize * textScale)
			widths := make([]float32, len(segments))
			var x, selW float32
			for i, seg := range segments {
				w := ui.ShapeText(seg.title, fontAttr, 0).Width
				widths[i] = max(tap, w+24)
				if seg.title == sel {
					selW = widths[i]
				} else if selW == 0 {
					x += widths[i] + 4
				}
			}
			return segLayout{widths: widths, x: x, selectedWidth: selW}
		}, func(a, b segLayout) bool {
			return a.x == b.x && a.selectedWidth == b.selectedWidth && slices.Equal(a.widths, b.widths)
		})

		xAnim := ui.AnimateTo(func() float32 { return layoutMemo.Get().x }, segSpring)
		wAnim := ui.AnimateTo(func() float32 { return layoutMemo.Get().selectedWidth }, segSpring)

		scroll := ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Fill))
		tabEls := make([]ui.Element, len(segments))

		scroll.Children(func() {
			ui.Row().Style(s.Gap(4)).Children(func() {
				ui.Box().Key("track").Style(
					s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(4), s.Bottom(4),
					s.Radius(16), s.Background(mobilePalette.inset), s.ZIndex(-2),
				).PassThrough(true)
				ui.Box().Key("indicator").Style(
					s.Position(s.Absolute), s.Top(7), s.Bottom(7),
					s.Radius(14), s.Background(mobilePalette.canvas), s.ZIndex(-1),
					s.Left(xAnim.Get),
					s.Width(wAnim.Get),
				).PassThrough(true)
				for i, segment := range segments {
					idx := i
					title := segment.title
					isSelected := func() bool { return selection() == title }
					tab := ui.ButtonBase().Key(title).Style(
						s.MinHeight(mobileTapSize),
						s.Width(func() float32 { return layoutMemo.Get().widths[idx] }),
						s.Padding(0, 8, 0, 8), s.Radius(16), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
					).Role(ui.RoleTab).Label(title).AccessSelected(isSelected).Disabled(segment.disabled).OnClick(func() {
						if title != ui.Untrack(selection) {
							mygo.Haptics.Selection()
						}
						if change != nil {
							change(title)
						}
					})
					applyButtonPress(tab)
					tab.Children(func() {
						oneLine(title, controlTextSize, mobilePalette.secondary).Style(
							s.TextColor(func() s.Color {
								if isSelected() {
									return mobilePalette.ink
								}
								return mobilePalette.secondary
							}),
							s.FontWeight(func() s.Weight {
								if isSelected() {
									return 620
								}
								return 400
							}),
							inkAnim,
						).PassThrough(true)
					})
					tabEls[idx] = tab
				}
			})
		})

		ui.Effect(func() {
			sel := selection()
			_ = c.Size().Get()
			_ = scroll.Size().Get()
			_ = c.SafeArea().Get()
			_ = c.Preferences().TextScale
			idx := mobileSegmentIndex(segments, sel)
			if idx >= 0 && idx < len(tabEls) && tabEls[idx].Valid() {
				tabEls[idx].ScrollIntoView(ui.ScrollIntoViewOptions{})
			}
		})
		return
	}

	widthPct := 100 / float32(len(segments))
	leftPct := ui.AnimateTo(func() float32 {
		return float32(mobileSegmentIndex(segments, selection())) * widthPct
	}, segSpring)

	ui.Column().Children(func() {
		ui.Box().Key("track").Style(
			s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(4), s.Bottom(4),
			s.Radius(18), s.Background(mobilePalette.inset), s.ZIndex(-1),
		).PassThrough(true)
		ui.Row().Style(s.Margin(0, 3)).Children(func() {
			ui.Box().Key("indicator").Style(
				s.Position(s.Absolute), s.Top(7), s.Bottom(7),
				s.Width(s.Percent(widthPct)),
				s.Left(func() s.Length { return s.Percent(leftPct.Get()) }),
				s.Radius(15), s.Background(mobilePalette.canvas), s.ZIndex(-1),
			).PassThrough(true)
			for _, segment := range segments {
				title := segment.title
				isSelected := func() bool { return selection() == title }
				tab := ui.ButtonBase().Key(title).Style(
					s.Grow(1), s.Basis(0), s.MinWidth(0), s.MinHeight(mobileTapSize),
					s.Padding(0, 2, 0, 2), s.Radius(21), s.Align(s.Center), s.Justify(s.Center),
				).Role(ui.RoleTab).Label(title).AccessSelected(isSelected).Disabled(segment.disabled).OnClick(func() {
					if title != ui.Untrack(selection) {
						mygo.Haptics.Selection()
					}
					if change != nil {
						change(title)
					}
				})
				applyButtonPress(tab)
				tab.Children(func() {
					oneLine(title, 13, mobilePalette.secondary).Style(
						s.TextColor(func() s.Color {
							if isSelected() {
								return mobilePalette.ink
							}
							return mobilePalette.secondary
						}),
						s.FontWeight(func() s.Weight {
							if isSelected() {
								return 620
							}
							return 400
						}),
						inkAnim,
					).PassThrough(true)
				})
			}
		})
	})
}

func mobileSegmentIndex(segments []mobileSegment, selection string) int {
	for i, segment := range segments {
		if segment.title == selection {
			return i
		}
	}
	return 0
}

type mobileTabSelection struct {
	tab   string
	index int
}

// mobileSettingsPanel slides tab content horizontally by item order over 260ms
// EaseOut (or fades over 100ms under ReduceMotion) without resetting drafts.
func mobileSettingsPanel(selected func() (tab string, index int), content func(tab string)) ui.Element {
	c := ui.Current()
	readSel := func() mobileTabSelection {
		t, idx := selected()
		return mobileTabSelection{tab: t, index: idx}
	}
	initial := ui.Untrack(readSel)
	shown := ui.NewSignal(initial)

	frame := ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0), s.Overflow(s.Clip))

	var activePage ui.Element
	enterDir := float32(100)
	switched := false

	ui.Watch(readSel, func(next, prev mobileTabSelection) {
		if next.tab == prev.tab {
			return
		}
		dir := float32(100)
		if next.index < prev.index {
			dir = -100
		}
		enterDir = dir
		switched = true
		if activePage.Valid() {
			if ui.Untrack(c.Preferences).ReduceMotion {
				activePage.Style(s.Exit(s.Opacity(0)))
			} else {
				activePage.Style(s.Exit(s.Pose(s.Transform{XPercent: -dir})))
			}
		}
		shown.Set(next)
	})

	frame.Children(func() {
		ui.DynamicOn(func() string { return shown.Get().tab }, func(tab string) {
			var attrs []s.Attr
			attrs = append(attrs, s.Width(s.Fill), s.Height(s.Fill))
			if ui.Untrack(c.Preferences).ReduceMotion {
				attrs = append(attrs,
					s.Exit(s.Opacity(0)),
					ui.Animate(&ui.Transition{Animation: mobileNonMotion(100 * time.Millisecond), Opacity: true}),
				)
				if switched {
					attrs = append(attrs, s.Enter(s.Opacity(0)))
				}
			} else {
				attrs = append(attrs,
					s.Exit(s.Pose(s.Transform{XPercent: -enterDir})),
					ui.Animate(&ui.Transition{
						Animation: ui.Animation{Duration: mobileTabDuration, Ease: ui.EaseOut},
						Pose:      true,
					}),
				)
				if switched {
					attrs = append(attrs, s.Enter(s.Pose(s.Transform{XPercent: enterDir})))
				}
			}
			page := ui.Column().Key(tab).Style(attrs...)
			activePage = page
			page.Children(func() {
				if content != nil {
					content(tab)
				}
			})
		})
	})
	return frame
}

// mobileInlineSlidePanel slides ScrollView-hosted segmented content horizontally
// by item order over 260ms EaseOut without imposing Basis(0) height collapse.
func mobileInlineSlidePanel(selected func() (tab string, index int), content func(tab string)) ui.Element {
	c := ui.Current()
	readSel := func() mobileTabSelection {
		t, idx := selected()
		return mobileTabSelection{tab: t, index: idx}
	}
	initial := ui.Untrack(readSel)
	shown := ui.NewSignal(initial)

	frame := ui.Column().Style(s.Width(s.Fill), s.Overflow(s.Clip))

	var activePage ui.Element
	enterDir := float32(100)
	switched := false

	ui.Watch(readSel, func(next, prev mobileTabSelection) {
		if next.tab == prev.tab {
			return
		}
		dir := float32(100)
		if next.index < prev.index {
			dir = -100
		}
		enterDir = dir
		switched = true
		if activePage.Valid() {
			if ui.Untrack(c.Preferences).ReduceMotion {
				activePage.Style(s.Exit(s.Opacity(0)))
			} else {
				activePage.Style(s.Exit(s.Pose(s.Transform{XPercent: -dir})))
			}
		}
		shown.Set(next)
	})

	frame.Children(func() {
		ui.DynamicOn(func() string { return shown.Get().tab }, func(tab string) {
			var attrs []s.Attr
			attrs = append(attrs, s.Width(s.Fill))
			if ui.Untrack(c.Preferences).ReduceMotion {
				attrs = append(attrs,
					s.Exit(s.Opacity(0)),
					ui.Animate(&ui.Transition{Animation: mobileNonMotion(100 * time.Millisecond), Opacity: true}),
				)
				if switched {
					attrs = append(attrs, s.Enter(s.Opacity(0)))
				}
			} else {
				attrs = append(attrs,
					s.Exit(s.Pose(s.Transform{XPercent: -enterDir})),
					ui.Animate(&ui.Transition{
						Animation: ui.Animation{Duration: mobileTabDuration, Ease: ui.EaseOut},
						Pose:      true,
					}),
				)
				if switched {
					attrs = append(attrs, s.Enter(s.Pose(s.Transform{XPercent: enterDir})))
				}
			}
			page := ui.Column().Key(tab).Style(attrs...)
			activePage = page
			page.Children(func() {
				if content != nil {
					content(tab)
				}
			})
		})
	})
	return frame
}

func mobileSection(title string) {
	ui.Row().Style(s.MinHeight(34), s.Align(s.Center)).Children(func() {
		label(title, 13, mobilePalette.secondary).Style(s.FontWeight(600))
	})
}

func mobileGroupHeading(title string) {
	ui.Spacer().Style(s.Height(17), s.NoShrink(true))
	mobileSection(title)
}

func mobilePageContext(parts ...string) {
	var values []string
	for _, part := range parts {
		if value := strings.TrimSpace(part); value != "" {
			values = append(values, value)
		}
	}
	if len(values) > 0 {
		label(strings.Join(values, " · "), captionTextSize, mobilePalette.secondary).
			Style(s.MaxLines(2), s.Ellipsis("…"), s.Padding(5, 0, 6))
	}
}

func mobileSearchField(row ui.Element, query *ui.Signal[string], title, hint string, trailing func()) *ui.TextInputElement {
	var input *ui.TextInputElement
	row.Style(
		s.MinHeight(mobileTapSize),
		s.Gap(7),
		s.Padding(0, 10),
		s.Radius(cardRadius),
		s.Background(mobilePalette.inset),
		s.Align(s.Center),
		mobileSearchFocusBorder,
	).Children(func() {
		ui.Icon(searchSymbol).Style(s.Width(16), s.Height(16), s.TextColor(mobilePalette.secondary), s.NoShrink(true)).PassThrough(true)
		input = ui.TextInputBase(query).Placeholder(hint)
		input.Style(
			s.Grow(1), s.MinWidth(0), s.MinHeight(mobileTapSize), s.Padding(0, 0, 0, 0),
			s.FontSize(mobileScaledSize(controlTextSize)),
			s.TextColor(mobilePalette.ink),
			s.PlaceholderColor(mobilePalette.secondary),
		).Label(title)
		if trailing != nil {
			trailing()
		} else if query != nil {
			ui.Show(func() bool { return query.Get() != "" }, func() {
				iconButton("清除搜索", closeSymbol, 14, func() { query.Set("") }).KeepFocus()
			})
		}
	})
	return input
}

func primaryAction(title string, onClick func()) ui.Element {
	return filledAction(title, mobilePalette.ink, mobilePalette.canvas, onClick).Style(s.Radius(pillRadius))
}

func filledAction(title string, fill, ink s.Color, onClick func()) ui.Element {
	return mobileButton(title, onClick).Style(s.Padding(4, 12), s.Align(s.Center), s.Justify(s.Center), s.Background(fill)).Children(func() {
		label(title, 13, ink).Style(s.FontWeight(620), s.TextAlign(s.Center)).PassThrough(true)
	})
}

func secondaryAction(title string, onClick func()) ui.Element {
	return action(title, onClick).Style(s.Radius(pillRadius), s.Background(mobilePalette.inset))
}

func mobileRow(title, subtitle, value string, icon *ui.SVG, open func()) ui.Element {
	return mobileDetailRow(title, subtitle, title, icon, open, func() {
		if value != "" {
			oneLine(value, 13, mobilePalette.secondary).Style(s.MaxWidth(s.Percent(42))).PassThrough(true)
		}
	})
}

func applyButtonPress(el ui.Element) ui.Element {
	return el.Style(mobileButtonPressStyle)
}

func applyRowPress(el ui.Element) ui.Element {
	return el.Style(mobileRowPressStyle)
}

func mobileDetailRow(title, subtitle, accessibilityName string, icon *ui.SVG, open, tail func()) ui.Element {
	var row ui.Element
	if open == nil {
		row = ui.Row()
	} else {
		row = ui.ButtonBase().Role(ui.RoleButton).Label(accessibilityName).OnClick(func() {
			mygo.Haptics.Selection()
			open()
		})
		applyRowPress(row)
	}
	return mobileRowContent(row.Style(s.MinHeight(func() float32 { return max(contentRowHeight, mobileTapSize()) })), title, subtitle, icon, open != nil, tail)
}

func mobileRowContent(row ui.Element, title, subtitle string, icon *ui.SVG, disclosure bool, tail func(), pictures ...ui.ImageSource) ui.Element {
	return row.Style(s.Align(s.Center), s.Padding(8, 0), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(6)).PassThrough(true).Children(func() {
			if icon != nil || len(pictures) != 0 {
				font := mobileStatusFont(bodyTextSize)
				layout := ui.ShapeText(title, fontStyleAttr(font), 0)
				height := font.Size
				if len(layout.Lines) > 0 {
					height = layout.Lines[0].Ascent + layout.Lines[0].Descent
				}
				ui.Column().Style(s.Width(24), s.Height(height), s.NoShrink(true), s.Align(s.Start), s.Justify(s.Center)).PassThrough(true).
					Children(func() {
						if len(pictures) != 0 {
							pic := pictures[0]
							ui.Image(func() ui.ImageSource { return pic }).Fit(ui.Contain).Style(s.Width(inlineIconSize), s.Height(inlineIconSize)).PassThrough(true)
						} else {
							alignedSymbol(icon, title, font, inlineIconSize, mobilePalette.secondary)
						}
					})
			}
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).PassThrough(true).Children(func() {
				label(title, bodyTextSize, mobilePalette.ink).PassThrough(true)
				if subtitle != "" {
					label(subtitle, captionTextSize, mobilePalette.secondary).Style(s.MaxLines(2), s.Ellipsis("…")).PassThrough(true)
				}
			})
		})
		if tail != nil {
			tail()
		}
		if disclosure {
			ui.Icon(rightSymbol).Style(s.Width(13), s.Height(13), s.TextColor(mobilePalette.secondary)).PassThrough(true)
		}
	})
}

func mobileMessage(message string) {
	label(message, controlTextSize, mobilePalette.secondary).Style(s.Padding(10, 0))
}

func mobileButton(title string, onClick func()) ui.Element {
	click := onClick
	if onClick != nil {
		click = func() {
			mygo.Haptics.Light()
			onClick()
		}
	}
	btn := ui.ButtonBase().Style(s.MinHeight(mobileTapSize), s.MinWidth(mobileTapSize)).Role(ui.RoleButton).Label(title).OnClick(click)
	return applyButtonPress(btn)
}

func transcriptDisclosure(button ui.Element) ui.Element {
	return button.Style(s.Width(s.Fill), s.Justify(s.Start)).KeepFocus()
}

func action(title string, onClick func()) ui.Element {
	return mobileButton(title, onClick).Style(s.Padding(0, 12, 0, 12), s.Align(s.Center), s.Justify(s.Center)).
		Children(func() { oneLine(title, controlTextSize, mobilePalette.ink).PassThrough(true) })
}

func mobileTextField(value *ui.Signal[string], title, placeholder string) *ui.TextInputElement {
	input := ui.TextInputBase(value).Placeholder(placeholder)
	input.Style(
		s.Width(s.Fill),
		s.MinWidth(0),
		s.MinHeight(mobileTapSize),
		s.Padding(0, 10, 0, 10),
		s.Radius(8),
		s.Background(mobilePalette.inset),
		s.TextColor(mobilePalette.ink),
		s.PlaceholderColor(mobilePalette.secondary),
		s.FontSize(mobileScaledSize(bodyTextSize)),
		mobileFieldFocusBorder,
	).Label(title)
	return input
}

func mobileTextArea(value *ui.Signal[string], title string) *ui.TextAreaElement {
	area := ui.TextAreaBase(value)
	area.Style(
		s.Padding(8),
		s.Radius(cardRadius),
		s.Background(mobilePalette.inset),
		s.TextColor(mobilePalette.ink),
		s.PlaceholderColor(mobilePalette.secondary),
		s.FontSize(mobileScaledSize(bodyTextSize)),
		mobileFieldFocusBorder,
	).Label(title)
	return area
}

func menuChoice(m *ui.Menu, text string, selected bool, change func()) {
	m.Item(text).Checked(selected).OnClick(func() {
		change()
	})
}

func formField(title, placeholder string, value *ui.Signal[string]) ui.Element {
	return formRow(title, func() {
		formInput(title, placeholder, value)
	})
}

func formInput(title, placeholder string, value *ui.Signal[string]) *ui.TextInputElement {
	input := formInputBase(title, placeholder, value)
	input.Style(
		s.Width(s.Percent(58)),
		s.MaxWidth(245),
		s.TextAlign(s.End),
	)
	return input
}

func formInputBase(title, placeholder string, value *ui.Signal[string]) *ui.TextInputElement {
	input := ui.TextInputBase(value).Placeholder(placeholder)
	input.Style(
		s.MinWidth(0),
		s.MinHeight(mobileTapSize),
		s.Padding(0, 10, 0, 10),
		s.Radius(8),
		s.Background(mobilePalette.inset),
		s.TextColor(mobilePalette.ink),
		s.PlaceholderColor(mobilePalette.secondary),
		s.FontSize(mobileScaledSize(bodyTextSize)),
		mobileFieldFocusBorder,
	).Label(title)
	return input
}

func formRow(title string, control func()) ui.Element {
	return rowDivider(plainFormRow(title, control), mobilePalette.line)
}

func plainFormRow(title string, control func()) ui.Element {
	return ui.Row().Style(s.MinHeight(formRowHeight), s.Padding(6, 0), s.Align(s.Center), s.Gap(10)).Children(func() {
		label(title, bodyTextSize, mobilePalette.ink).Style(s.Grow(1), s.MinWidth(0))
		control()
	})
}

func rowDivider(row ui.Element, color s.Color) ui.Element {
	return row.Style(s.BorderWidth(0, 0, 1, 0), s.BorderColor(color))
}

func formChoice(title, value string, items func(*ui.Menu)) ui.Element {
	return formRow(title, func() {
		formChoiceControl(title, value, items)
	})
}

func formChoiceControl(title, value string, items func(*ui.Menu)) {
	iconAction(value, title, nil, 0, pickerSymbol, pickerIconSize, bodyTextSize, 400, nil).
		Style(s.Padding(0, 0, 0, 0), s.MaxWidth(s.Percent(62))).
		Value(value).
		Menu(items)
}

func mobileChoiceRow(title, subtitle string, selected func() bool, choose func()) {
	mobileChoiceRowKind(title, subtitle, selected, false, choose)
}

func mobileMultiChoiceRow(title, subtitle string, selected func() bool, choose func()) ui.Element {
	return mobileChoiceRowKind(title, subtitle, selected, true, choose)
}

var mobileChoiceColorAnim = ui.Animate(&ui.Transition{
	Animation: mobileNonMotion(130 * time.Millisecond),
	Colors:    true,
})

func mobileChoiceRowKind(title, subtitle string, selected func() bool, multi bool, choose func()) ui.Element {
	if selected == nil {
		selected = func() bool { return false }
	}
	radius := float32(9)
	if multi {
		radius = 5
	}
	colorAnim := mobileNonMotion(130 * time.Millisecond)
	onChoose := choose
	if choose != nil {
		onChoose = func() {
			mygo.Haptics.Selection()
			choose()
		}
	}
	btn := ui.ButtonBase().Style(
		s.MinHeight(mobileTapSize), s.MinWidth(mobileTapSize),
		s.Padding(6, 10), s.Gap(10), s.Radius(9), s.Align(s.Center),
		s.Background(func() s.Color {
			if selected() {
				return mobilePalette.selected
			}
			return mobilePalette.canvas
		}),
		mobileChoiceColorAnim,
	).Role(ui.RoleButton).Label(title).OnClick(onChoose).AccessSelected(selected)
	applyButtonPress(btn)

	checkOp := ui.AnimateTo(func() float32 {
		if selected() {
			return 1
		}
		return 0
	}, colorAnim)
	checkScale := ui.AnimateTo(func() float32 {
		if selected() {
			return 1
		}
		return 0.72
	}, ui.Animation{Duration: 130 * time.Millisecond, Ease: ui.EaseOut})

	btn.Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).PassThrough(true).Children(func() {
			label(title, controlTextSize, mobilePalette.ink).Style(s.FontWeight(570)).PassThrough(true)
			if subtitle != "" {
				label(subtitle, captionTextSize, mobilePalette.secondary).PassThrough(true)
			}
		})
		mark := ui.Box().Key("choice-mark").Style(
			s.Width(18), s.Height(18), s.NoShrink(true),
			s.Align(s.Center), s.Justify(s.Center), s.Radius(radius),
			s.BorderWidth(1),
			s.Background(func() s.Color {
				if multi && selected() {
					return mobilePalette.ink
				}
				return s.Transparent
			}),
			s.BorderColor(func() s.Color {
				if multi && selected() {
					return mobilePalette.ink
				}
				return mobilePalette.secondary
			}),
			mobileChoiceColorAnim,
		).PassThrough(true)
		checkInk := mobilePalette.ink
		if multi {
			checkInk = mobilePalette.canvas
		}
		mark.Children(func() {
			ui.Show(func() bool { return checkOp.Get() > .01 }, func() {
				ui.Icon(checkSymbol).Style(
					s.Width(12), s.Height(12), s.TextColor(checkInk),
					ui.LiveOpacity(checkOp),
					ui.LivePose(ui.AnimatedPose{Scale: checkScale}),
				).PassThrough(true)
			})
		})
	})
	return btn
}

func mobileCheckbox(title string, checked *ui.Signal[bool], changed func()) ui.Element {
	if checked == nil {
		checked = ui.NewSignal(false)
	}
	onChange := func() {
		mygo.Haptics.Selection()
		if changed != nil {
			changed()
		}
	}
	colorAnim := mobileNonMotion(130 * time.Millisecond)
	checkOp := ui.AnimateTo(func() float32 {
		if checked.Get() {
			return 1
		}
		return 0
	}, colorAnim)
	checkScale := ui.AnimateTo(func() float32 {
		if checked.Get() {
			return 1
		}
		return 0.72
	}, ui.Animation{Duration: 130 * time.Millisecond, Ease: ui.EaseOut})

	box := ui.CheckboxBase(checked).Style(
		s.MinHeight(mobileTapSize), s.MinWidth(mobileTapSize),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	).Label(title).OnChange(onChange)
	applyButtonPress(box)
	return box.Children(func() {
		ui.Box().Style(
			s.Width(18), s.Height(18), s.NoShrink(true), s.Radius(5),
			s.Align(s.Center), s.Justify(s.Center),
			s.BorderWidth(1),
			s.Background(func() s.Color {
				if checked.Get() {
					return mobilePalette.ink
				}
				return s.Transparent
			}),
			s.BorderColor(func() s.Color {
				if checked.Get() {
					return mobilePalette.ink
				}
				return mobilePalette.secondary
			}),
			mobileChoiceColorAnim,
		).PassThrough(true).Children(func() {
			ui.Show(func() bool { return checkOp.Get() > .01 }, func() {
				ui.Icon(checkSymbol).Style(
					s.Width(12), s.Height(12), s.TextColor(mobilePalette.canvas),
					ui.LiveOpacity(checkOp),
					ui.LivePose(ui.AnimatedPose{Scale: checkScale}),
				).PassThrough(true)
			})
		})
	})
}

func mobileToggle(title string, value *ui.Signal[bool], changed func()) ui.Element {
	return formRow(title, func() {
		mobileSwitch(title, value, changed)
	})
}

var mobileSwitchColorAnim = ui.Animate(&ui.Transition{
	Animation: mobileNonMotion(160 * time.Millisecond),
	Colors:    true,
})

func mobileSwitch(title string, value *ui.Signal[bool], changed func()) ui.Element {
	if value == nil {
		value = ui.NewSignal(false)
	}
	onChange := func() {
		mygo.Haptics.Light()
		if changed != nil {
			changed()
		}
	}
	knobX := ui.AnimateTo(func() float32 {
		if value.Get() {
			return 18
		}
		return 0
	}, ui.Animation{Spring: ui.SpringOptions{Duration: 280 * time.Millisecond}})

	return ui.SwitchBase(value).Style(
		s.Width(mobileTapSize), s.Height(mobileTapSize), s.NoShrink(true),
		s.Align(s.Center), s.Justify(s.End),
	).Label(title).OnChange(onChange).Children(func() {
		ui.Column().Style(
			s.Width(43), s.Height(25), s.Radius(13),
			s.BorderWidth(1), s.BorderColor(mobilePalette.line),
			s.Background(func() s.Color {
				if value.Get() {
					return mobilePalette.ink
				}
				return mobilePalette.inset
			}),
			mobileSwitchColorAnim,
		).PassThrough(true).Children(func() {
			ui.Box().Style(
				s.Width(17), s.Height(17), s.Radius(8.5),
				s.Position(s.Absolute), s.Top(3), s.Left(3),
				s.Background(func() s.Color {
					if value.Get() {
						return mobilePalette.canvas
					}
					return mobilePalette.secondary
				}),
				mobileSwitchColorAnim,
				ui.LivePose(ui.AnimatedPose{X: knobX}),
			).PassThrough(true)
		})
	})
}
