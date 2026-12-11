package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

type conversationOutline struct {
	Warm, Dismissed bool
	FocusNext       bool
	KeyboardIndex   int
	PreviewEntry    string
	PreviewHeight   float32
	PreviewHeights  map[string]float32
	List            *n.ListElement[outlineEntry, string]
	Session         string
	Hover, Current  int
	Since           time.Time
	Anchor          n.Rect
	Entry           string
	Count           int
	Height          float32
}

type outlineEntry struct {
	ID, Prompt, Reply string
	Row               int
	Order             int64
}

var latestIcon = svg("M5 7.5l5 5 5-5")

func outlineEntries(rows []transcriptRow) []outlineEntry {
	entries := []outlineEntry{}
	for i, row := range rows {
		if row.item.Kind == "user" && row.item.Status != "failed" && row.group == "" {
			entries = append(entries, outlineEntry{ID: row.item.ID, Prompt: row.item.Text, Row: i + 1, Order: row.item.Order})
		} else if row.item.Kind == "assistant" && len(entries) > 0 && entries[len(entries)-1].Reply == "" {
			entries[len(entries)-1].Reply = row.item.Text
		}
	}
	return entries
}

func mergeHistoryOutline(base []outlineEntry, rows []transcriptRow, index domain.HistoryOutline) []outlineEntry {
	positions := make(map[string]int, len(rows))
	failed := make(map[string]bool)
	replies := make(map[string]string, len(base))
	for _, entry := range base {
		replies[entry.ID] = entry.Reply
	}
	for i, row := range rows {
		positions[row.item.ID] = i + 1
		if row.item.Kind == "user" && row.item.Status == "failed" {
			failed[row.item.ID] = true
		}
	}
	entries := make([]outlineEntry, 0, len(index.Prompts))
	for _, p := range index.Prompts {
		if failed[p.ID] {
			continue
		}
		entries = append(entries, outlineEntry{ID: p.ID, Prompt: p.Text, Reply: replies[p.ID], Row: positions[p.ID], Order: p.Order})
	}
	return entries
}

func (v *View) conversationOutline(_ *n.Theme, state *transcriptList, rows []transcriptRow, proj *transcriptProjection) {
	c := n.Current()
	if state == nil || state.el == nil {
		return
	}
	bounds := state.el.Bounds()
	if bounds.W < 880 {
		return
	}
	index, hasIndex := v.Model.HistoryOutlines[v.Model.SessionID]
	var entries []outlineEntry
	if proj != nil {
		entries = proj.outlineEntriesFor(index, hasIndex)
	} else {
		entries = outlineEntries(rows)
		if hasIndex {
			entries = mergeHistoryOutline(entries, rows, index)
		}
	}
	if len(entries) < 4 {
		return
	}
	if v.outline == nil || v.outline.Session != v.Model.SessionID {
		v.outline = &conversationOutline{Session: v.Model.SessionID, Hover: -1, Current: -1, KeyboardIndex: -1}
	}
	outline := v.outline

	first, _ := state.el.Visible()
	current := 0
	var order int64
	for i := min(len(rows), first) - 1; i >= 0; i-- {
		if rows[i].item.Order > 0 {
			order = rows[i].item.Order
			break
		}
	}
	for i, e := range entries {
		if e.Row > 0 && e.Row <= first || order > 0 && e.Order <= order {
			current = i
		}
	}
	// Short final rounds cannot reach the top when scrolling is clamped.
	// Only the conversation's end counts; a history page may have newer rows.
	window := v.Model.Details[v.Model.SessionID].History
	if state.AtEnd() && (window == nil || !window.Newer) {
		current = len(entries) - 1
	}

	// The toolbar and composer paint over history. Keep navigation inside
	// the exposed reading area too, including an expanded queue/question dock.
	top := float32(48)
	dockHeight := v.dockHeight
	if dockHeight == 0 {
		dockHeight = 108
	}
	available := max(float32(0), bounds.H-top-dockHeight-16)
	if available < 26 {
		return
	}
	// Center in the window rather than the shorter area above the composer.
	// Long rails shrink symmetrically to stay clear of the fixed surfaces.
	center := bounds.H / 2
	bottom := top + available
	if center < top+13 || center > bottom-13 {
		center = (top + bottom) / 2
	}
	height := min(float32(len(entries)*10+16), min(640, min(bounds.H*.7, 2*min(center-top, bottom-center))))
	top = center - height/2

	hoveredSig := n.NewSignal(outline.Hover)
	trackHovered := n.NewSignal(false)
	previewReady := n.NewSignal(outline.Warm && outline.Hover >= 0 && !outline.Dismissed)
	dismissedSig := n.NewSignal(outline.Dismissed)
	previewHeightSig := n.NewSignal(outline.PreviewHeight)
	anchorSig := n.NewSignal(outline.Anchor)

	var warmCancel func()
	stopWarm := func() {
		if warmCancel != nil {
			warmCancel()
			warmCancel = nil
		}
	}
	n.OnCleanup(stopWarm)

	setHover := func(idx int, anchor n.Rect) {
		outline.Hover = idx
		if idx >= 0 {
			outline.Anchor = anchor
			anchorSig.Set(anchor)
		}
		hoveredSig.Set(idx)
		outline.Since = c.Now()
		outline.Dismissed = false
		dismissedSig.Set(false)
		stopWarm()
		if idx < 0 {
			outline.Warm = false
			previewReady.Set(false)
			return
		}
		if outline.Warm {
			previewReady.Set(true)
			return
		}
		warmCancel = c.After(200*time.Millisecond, func() {
			warmCancel = nil
			if hoveredSig.Peek() == idx && !dismissedSig.Peek() && !anyPopupOpen() {
				outline.Warm = true
				previewReady.Set(true)
			}
		})
	}

	track := n.Column().Key("conversation-outline-rail").
		Style(s.Position(s.Absolute), s.Left(16), s.Top(top), s.Width(36), s.Height(height)).
		Label("对话导航").
		OnHover(func(in bool) {
			trackHovered.Set(in)
			if !in && hoveredSig.Peek() >= 0 {
				setHover(-1, n.Rect{})
			}
		})

	stepKeyboard := func(next int) {
		if next < 0 || next >= len(entries) || next == outline.KeyboardIndex {
			return
		}
		outline.KeyboardIndex = next
		outline.FocusNext = true
		outline.Dismissed = false
		dismissedSig.Set(false)
		if outline.List != nil {
			outline.List.ScrollTo(next, s.Center)
		}
	}
	track.OnShortcut(0, n.KeyDown, func() { stepKeyboard(min(len(entries)-1, outline.KeyboardIndex+1)) })
	track.OnShortcut(0, n.KeyUp, func() { stepKeyboard(max(0, outline.KeyboardIndex-1)) })
	track.OnShortcut(0, n.KeyHome, func() { stepKeyboard(0) })
	track.OnShortcut(0, n.KeyEnd, func() { stepKeyboard(len(entries) - 1) })

	track.Children(func() {
		outline.List = n.List(entries, func(e outlineEntry) string { return e.ID }, func(entry outlineEntry, lr n.ListRow) {
			i := lr.Index()
			var padTop, padBottom float32
			if i == 0 {
				padTop = 8
			}
			if i == len(entries)-1 {
				padBottom = 8
			}
			var button n.Element
			button = n.ButtonBase().Key(entry.ID).KeepFocus().
				Style(s.Width(36), s.Height(10+padTop+padBottom), s.Padding(padTop, 0, padBottom, 0), s.Justify(s.Start)).
				Label(fmt.Sprintf("跳转到消息 %d", i+1)).
				OnHover(func(in bool) {
					if in {
						b := button.Bounds()
						b.Y += padTop
						b.H = 10
						setHover(i, b)
					} else if hoveredSig.Peek() == i {
						setHover(-1, n.Rect{})
					}
				}).
				OnFocus(func(in bool) {
					if in {
						outline.KeyboardIndex = i
						if !trackHovered.Peek() {
							b := button.Bounds()
							b.Y += padTop
							b.H = 10
							setHover(i, b)
						}
					} else if hoveredSig.Peek() == i && !trackHovered.Peek() {
						setHover(-1, n.Rect{})
					}
				}).
				OnClick(func() {
					hadFocus := v.composerHadFocus
					if entry.Row > 0 {
						state.KeepRowWithinContent(entry.Row, 80)
					} else {
						v.requestHistory(domain.HistoryQuery{AroundID: entry.ID}, true)
					}
					v.focusComposer = hadFocus
					v.Sync()
				})

			widthAnim := n.AnimateTo(func() float32 {
				h := hoveredSig.Get()
				if h >= 0 {
					widths := [...]float32{26, 20, 14, 10}
					if distance := abs(i - h); distance < len(widths) {
						return widths[distance]
					}
				}
				return 6
			}, motionAnimation(160*time.Millisecond))

			colorAnim := n.AnimateColorTo(func() s.Color {
				h := hoveredSig.Get()
				if i == h {
					return s.Palette.Text
				}
				if i == current && h < 0 {
					return s.Palette.Text.Alpha(.6)
				}
				return s.Palette.TextMuted.Alpha(.4)
			}, nonMotionAnimation(140*time.Millisecond))

			button.Children(func() {
				n.Column().Style(
					s.Width(func() s.Length { return s.Px(widthAnim.Get()) }),
					s.Height(2),
					s.Background(colorAnim.Get),
				)
			})
		}).Style(s.Width(s.Fill), s.Height(s.Fill))
		outline.List.Key("conversation-outline").Scrollbars(false)
	})

	if !trackHovered.Peek() && !track.FocusWithin() && (current != outline.Current || entries[current].ID != outline.Entry || len(entries) != outline.Count || height != outline.Height) {
		if outline.List != nil {
			outline.List.ScrollTo(current, s.Center)
		}
		outline.Current, outline.Entry = current, entries[current].ID
		outline.Count, outline.Height = len(entries), height
	}

	n.Show(func() bool {
		h := hoveredSig.Get()
		return h >= 0 && h < len(entries) && previewReady.Get() && !dismissedSig.Get() && !anyPopupOpen()
	}, func() {
		n.Overlay(func() {
			n.DynamicOn(func() int { return hoveredSig.Get() }, func(h int) {
				if h < 0 || h >= len(entries) {
					return
				}
				entry := entries[h]
				if outline.PreviewEntry != entry.ID {
					outline.PreviewEntry = entry.ID
					outline.PreviewHeight = outline.PreviewHeights[entry.ID]
					previewHeightSig.Set(outline.PreviewHeight)
				}
				size := c.Size()
				readingTop := bounds.Y + 48 + 8
				readingBottom := bounds.Y + bounds.H - dockHeight - 8

				targetYFn := func() float32 {
					anchor := anchorSig.Get()
					ph := previewHeightSig.Get()
					return max(readingTop, min(anchor.Y+anchor.H/2-ph/2, readingBottom-ph))
				}
				previewY := n.AnimateTo(targetYFn, motionAnimation(120*time.Millisecond))

				panel := n.Column().Key("outline-preview-card").Label("对话导航预览").Role(n.RoleTooltip).
					Style(
						s.Position(s.Absolute),
						s.Left(func() s.Length {
							return s.Offset(min(anchorSig.Get().X+40, size.Get().Width-328))
						}),
						s.Top(func() s.Length { return s.Offset(previewY.Get()) }),
						s.Width(320),
						s.MaxHeight(max(0, readingBottom-readingTop)),
						s.Overflow(s.Clip),
						s.Padding(8),
						s.Gap(4),
						s.Radius(12),
						s.Background(colorRaised),
						s.BorderWidth(1),
						s.BorderColor(s.Palette.Border),
						s.Shadow(s.BoxShadow{X: 0, Y: 4, Blur: 8, Spread: 0, Color: s.RGBA(0, 0, 0, .12)}),
						s.Enter(s.Opacity(0)),
						s.Exit(s.Opacity(0)),
						n.Animate(&n.Transition{
							Animation:    n.Animation{Duration: 120 * time.Millisecond, Ease: n.EaseOut},
							ExitDuration: 100 * time.Millisecond,
							Opacity:      true,
						}),
					).
					PassThrough(true).
					OverlayShortcut(0, n.KeyEscape, func() {
						outline.Dismissed = true
						dismissedSig.Set(true)
					})

				entryID := entry.ID
				panel.DrawOver(func(_ *n.Painter, r n.Rect) {
					if r.H > 0 {
						if outline.PreviewHeights == nil {
							outline.PreviewHeights = map[string]float32{}
						}
						outline.PreviewHeights[entryID] = r.H
					}
					if outline.PreviewEntry == entryID && math.Abs(float64(r.H-outline.PreviewHeight)) > .1 {
						outline.PreviewHeight = r.H
						previewHeightSig.Set(r.H)
					}
				})

				panel.Children(func() {
					prompt := strings.TrimSpace(entry.Prompt)
					if prompt == "" {
						prompt = "图片与附件"
					}
					n.Text(prompt).Label("预览标题").Style(s.SingleLine(true), s.Ellipsis("…"), s.FontSize(13), s.FixedLineHeight(20), s.FontWeight(500))
					if entry.Reply != "" {
						n.Column().Style(s.Width(s.Fill), s.MaxHeight(60), s.Overflow(s.Clip)).Children(func() {
							n.Text(outlineReplyPreview(entry.Reply)).Style(s.Width(s.Fill), s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
						})
					}
				})
			})
		})
	})
}

func shortPreview(text string, maxRunes int) string {
	r := []rune(strings.Join(strings.Fields(text), " "))
	if len(r) > maxRunes {
		return string(r[:maxRunes]) + "…"
	}
	return string(r)
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func (v *View) returnToLatest(t *n.Theme, state *transcriptList, dock n.Element) {
	c := n.Current()
	sig := v.signals()

	scrollPoll := n.NewSignal(uint64(0))
	if scroll := state.ScrollState(); scroll != nil {
		// Re-check scroll position whenever transcript or scroll state changes.
		n.Watch(func() float32 { return scroll.Y() }, func(_, _ float32) {
			scrollPoll.Set(scrollPoll.Peek() + 1)
		})
		n.Watch(func() float32 { return scroll.MaxY() }, func(_, _ float32) {
			scrollPoll.Set(scrollPoll.Peek() + 1)
		})
	}

	shouldShow := func() bool {
		scrollPoll.Get()
		sig.activeSessionID.Get()
		sig.composerRev.Get()
		v.transcriptRev(v.Model.SessionID).Get()
		window := v.Model.Details[v.Model.SessionID].History
		newer := window != nil && window.Newer
		if !newer && (state.AtEnd() || state.FollowingEnd()) || v.Model.HistoryEdits[v.Model.SessionID].ItemID != "" {
			v.splitRoot().returnToLatestVisible = false
			return false
		}
		forking := v.historyExit != nil && !v.historyExit.in.Restart && v.historyExit.in.SessionID == v.Model.SessionID
		if forking && v.reduceMotion {
			v.splitRoot().returnToLatestVisible = false
			return false
		}
		v.splitRoot().returnToLatestVisible = !forking
		return true
	}

	n.Show(shouldShow, func() {
		n.AttachTo(dock, n.Placement{Side: n.SideTop, Align: s.Center, Offset: 12}, func(panel n.Element) {
			forkingFn := func() bool {
				v.transcriptRev(v.Model.SessionID).Get()
				return v.historyExit != nil && !v.historyExit.in.Restart && v.historyExit.in.SessionID == v.Model.SessionID
			}
			button := control(14).Key("return-to-latest").KeepFocus().
				Style(
					s.Height(28),
					s.Padding(0, 10, 0, 10),
					s.Overflow(s.Clip),
					s.Radius(14),
					s.Background(colorRaised),
					s.BorderWidth(1),
					s.BorderColor(s.Palette.Border.Alpha(.65)),
					textHoverStyle(s.Palette.TextMuted),
					liftFadeStyle(160*time.Millisecond, 160*time.Millisecond, 4, 4),
				).
				Label("回到最新").
				Tooltip("回到最新消息").
				IgnoreInput(forkingFn)

			button.Children(func() {
				n.Dynamic(func() {
					v.transcriptRev(v.Model.SessionID).Get()
					sig.composerRev.Get()
					th := c.Theme()
					if t != nil {
						th = t
					}
					font := n.Font{Family: th.Font, Size: 12, Weight: 400}
					turn, active := v.activeConversationTurn()
					var a runningActivity
					if active {
						a = v.runningActivity(turn)
					}
					if !active || !v.currentPresentationConnected() || a.waiting && a.sending == "" {
						inlineIconText(latestIcon, "最新消息", font, 14, 5, s.Palette.TextMuted).
							Style(s.NoShrink(true), fadeStyle(160*time.Millisecond))
						return
					}
					label, pulse, dotColor := a.label, true, s.Palette.Success
					if a.sending != "" {
						label, pulse, dotColor = a.sending, false, s.Palette.TextMuted
					} else if a.compaction != "" {
						label = "正在压缩上下文"
					} else {
						p := v.progressFor(turn)
						if v.runningGroup != "" && v.activityTurn == turn.ID {
							label = p.label
						}
						label = p.activityCaption(label)
					}
					font.Size = 11
					line := n.Row().Key("latest-activity").
						Style(s.Height(20), s.NoShrink(true), s.Align(s.Baseline), fadeStyle(160*time.Millisecond)).
						Label("最新运行状态")
					fallbackPhase := c.Now()
					phase := v.indicatorState.ResolvePhase(turn.ID, turn.StartedAt, fallbackPhase)
					if pulse {
						shimmerToolStatus(line, phase, th.Text, 1)
					}
					line.Children(func() {
						statusDot(label, font, dotColor, pulse, phase).Style(s.Width(12))
						n.Text(label).Key("label").
							Style(s.FontSize(11), s.FixedLineHeight(20), s.SingleLine(true), s.NoShrink(true)).
							ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
						if pulse {
							elapsed, _ := runningElapsed(a.started, s.Palette.TextMuted, true)
							if elapsed.Valid() {
								elapsed.Style(fadeStyle(160 * time.Millisecond))
							}
						}
						inlineSymbol(latestIcon, label, font, 14, s.Palette.TextMuted).Style(s.Margin(0, 0, 0, 6))
					})
				})
			})

			button.OnClick(func() {
				window := v.Model.Details[v.Model.SessionID].History
				if window != nil && window.Newer {
					v.requestHistory(domain.HistoryQuery{}, true)
				} else if c.Preferences().ReduceMotion {
					state.ScrollToEnd()
				} else {
					state.ScrollToEnd(n.Animation{Duration: 320 * time.Millisecond, Ease: composerDescentEase})
				}
				v.Sync()
			})
			_ = panel
		})
	})
}

func outlineReplyPreview(text string) string {
	lines := strings.SplitN(text, "\n", 96)
	var paragraph []string
	fenced := false
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			fenced = !fenced
			continue
		}
		if fenced {
			continue
		}
		if line == "" {
			if len(paragraph) > 0 {
				break
			}
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		paragraph = append(paragraph, line)
	}
	if len(paragraph) == 0 {
		return shortPreview(text, 120)
	}
	return shortPreview(strings.Join(paragraph, " "), 120)
}
