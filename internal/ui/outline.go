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
	listSize := state.el.Size()
	calcGeometry := func(sz n.Size) (top, height, dockH float32, ok bool) {
		if sz.Width < 880 {
			return 0, 0, 0, false
		}
		// The toolbar and composer paint over history. Keep navigation inside
		// the exposed reading area too, including an expanded queue/question dock.
		top = float32(48)
		dockH = v.dockHeight
		if dockH == 0 {
			dockH = 108
		}
		available := max(float32(0), sz.Height-top-dockH-16)
		if available < 26 {
			return 0, 0, dockH, false
		}
		// Center in the window rather than the shorter area above the composer.
		// Long rails shrink symmetrically to stay clear of the fixed surfaces.
		center := sz.Height / 2
		bottom := top + available
		if center < top+13 || center > bottom-13 {
			center = (top + bottom) / 2
		}
		height = min(float32(len(entries)*10+16), min(640, min(sz.Height*.7, 2*min(center-top, bottom-center))))
		top = center - height/2
		return top, height, dockH, true
	}

	n.Show(func() bool {
		_ = v.signals().overlayRev.Get()
		_, _, _, ok := calcGeometry(listSize.Get())
		return ok
	}, func() {
		if v.outline == nil || v.outline.Session != v.Model.SessionID {
			v.outline = &conversationOutline{Session: v.Model.SessionID, Hover: -1, Current: -1, KeyboardIndex: -1}
		}
		outline := v.outline
		// Force the newly mounted outline list to sync to the current reader position.
		outline.Current = -1
		outline.Entry = ""
		outline.Height = 0

		sid := v.Model.SessionID
		scroll := state.ScrollState()
		currentMemo := n.NewMemo(func() int {
			_ = scroll.Y()
			_ = scroll.MaxY()
			_ = listSize.Get()
			_ = v.transcriptRev(sid).Get()
			first, _ := state.el.Visible()
			cur := 0
			var order int64
			for i := min(len(rows), first) - 1; i >= 0; i-- {
				if rows[i].item.Order > 0 {
					order = rows[i].item.Order
					break
				}
			}
			for i, e := range entries {
				if e.Row > 0 && e.Row <= first || order > 0 && e.Order <= order {
					cur = i
				}
			}
			// Short final rounds cannot reach the top when scrolling is clamped.
			// Only the conversation's end counts; a history page may have newer rows.
			window := v.Model.Details[sid].History
			if state.AtEnd() && (window == nil || !window.Newer) {
				cur = len(entries) - 1
			}
			return cur
		})

		hoveredSig := n.NewSignal(outline.Hover)
		trackHovered := n.NewSignal(false)
		previewReady := n.NewSignal(outline.Warm && outline.Hover >= 0 && !outline.Dismissed)
		dismissedSig := n.NewSignal(outline.Dismissed)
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
				if !trackHovered.Peek() {
					outline.Warm = false
					previewReady.Set(false)
				}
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
			Style(
				s.Position(s.Absolute),
				s.Left(16),
				s.Top(func() s.Length {
					_ = v.signals().overlayRev.Get()
					top, _, _, _ := calcGeometry(listSize.Get())
					return s.Px(top)
				}),
				s.Width(36),
				s.Height(func() s.Length {
					_ = v.signals().overlayRev.Get()
					_, h, _, _ := calcGeometry(listSize.Get())
					return s.Px(h)
				}),
			).
			Label("对话导航").
			OnHover(func(in bool) {
				trackHovered.Set(in)
				if !in && hoveredSig.Peek() >= 0 {
					setHover(-1, n.Rect{})
				}
			})

		keyboardFocusSig := n.NewSignal(-1)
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
			keyboardFocusSig.Set(next)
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
				if outline.FocusNext && outline.KeyboardIndex == i {
					outline.FocusNext = false
					button.Focus()
				}
				n.Watch(keyboardFocusSig.Get, func(idx, _ int) {
					if idx == i && outline.FocusNext {
						outline.FocusNext = false
						button.Focus()
					}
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
					cur := currentMemo.Get()
					if i == h {
						return s.Palette.Text
					}
					if i == cur && h < 0 {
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

		n.Effect(func() {
			_ = v.signals().overlayRev.Get()
			_, h, _, _ := calcGeometry(listSize.Get())
			cur := currentMemo.Get()
			hovered := trackHovered.Get()
			if cur < 0 || cur >= len(entries) {
				return
			}
			if !hovered && !track.FocusWithin() && (cur != outline.Current || entries[cur].ID != outline.Entry || len(entries) != outline.Count || h != outline.Height) {
				if outline.List != nil {
					outline.List.ScrollTo(cur, s.Center)
				}
				outline.Current, outline.Entry = cur, entries[cur].ID
				outline.Count, outline.Height = len(entries), h
			}
		})

		n.Show(func() bool {
			h := hoveredSig.Get()
			return h >= 0 && h < len(entries) && previewReady.Get() && !dismissedSig.Get() && !anyPopupOpen()
		}, func() {
			n.Overlay(func() {
				initH := hoveredSig.Peek()
				var initHVal float32
				if initH >= 0 && initH < len(entries) {
					entry := entries[initH]
					if outline.PreviewEntry != entry.ID {
						outline.PreviewEntry = entry.ID
						outline.PreviewHeight = outline.PreviewHeights[entry.ID]
					}
					initHVal = outline.PreviewHeight
				}
				previewHeightSig := n.NewSignal(initHVal)
				size := c.Size()
				bounds := state.el.Bounds()
				_, _, dockHeight, _ := calcGeometry(listSize.Peek())
				readingTop := bounds.Y + 48 + 8
				readingBottom := bounds.Y + bounds.H - dockHeight - 8

				targetYFn := func() float32 {
					anchor := anchorSig.Get()
					ph := previewHeightSig.Get()
					return max(readingTop, min(anchor.Y+anchor.H/2-ph/2, readingBottom-ph))
				}
				previewY := n.NewAnimated(n.Untrack(targetYFn), motionAnimation(120*time.Millisecond))
				n.Watch(hoveredSig.Get, func(h, _ int) {
					if h < 0 || h >= len(entries) {
						return
					}
					entry := entries[h]
					if outline.PreviewEntry != entry.ID {
						outline.PreviewEntry = entry.ID
						outline.PreviewHeight = outline.PreviewHeights[entry.ID]
						previewHeightSig.Set(outline.PreviewHeight)
					}
				})
				type previewPose struct {
					anchor n.Rect
					ph     float32
				}
				n.Watch(func() previewPose {
					return previewPose{anchor: anchorSig.Get(), ph: previewHeightSig.Get()}
				}, func(cur, prev previewPose) {
					target := max(readingTop, min(cur.anchor.Y+cur.anchor.H/2-cur.ph/2, readingBottom-cur.ph))
					if prev.ph == 0 && cur.ph > 0 {
						previewY.Jump(target)
						return
					}
					previewY.Animate(target, motionAnimation(120*time.Millisecond))
				})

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

				panelSize := panel.Size()
				n.Watch(panelSize.Get, func(sz, _ n.Size) {
					entryID := outline.PreviewEntry
					if entryID == "" {
						return
					}
					if sz.Height > 0 {
						if outline.PreviewHeights == nil {
							outline.PreviewHeights = map[string]float32{}
						}
						outline.PreviewHeights[entryID] = sz.Height
					}
					if math.Abs(float64(sz.Height-outline.PreviewHeight)) > .1 {
						outline.PreviewHeight = sz.Height
						previewHeightSig.Set(sz.Height)
					}
				})

				panel.Children(func() {
					n.DynamicOn(hoveredSig.Get, func(h int) {
						if h < 0 || h >= len(entries) {
							return
						}
						entry := entries[h]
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
	v.capturePost()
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
		if forking {
			if v.reduceMotion {
				v.splitRoot().returnToLatestVisible = false
				return false
			}
			elapsed := c.Now().Sub(v.historyExit.started)
			if elapsed >= historyForkFadeDuration {
				v.splitRoot().returnToLatestVisible = false
				return false
			}
			v.splitRoot().returnToLatestVisible = false
			return true
		}
		v.splitRoot().returnToLatestVisible = true
		return true
	}

	type latestSnap struct {
		active    bool
		label     string
		pulse     bool
		started   int64
		clockText string
		phase     time.Time
	}

	n.Show(shouldShow, func() {
		n.AttachTo(dock, n.Placement{Side: n.SideTop, Align: s.Center, Offset: 12}, func(panel n.Element) {
			forkingFn := func() bool {
				v.transcriptRev(v.Model.SessionID).Get()
				return v.historyExit != nil && !v.historyExit.in.Restart && v.historyExit.in.SessionID == v.Model.SessionID
			}
			forkOpacityFn := func() float32 {
				v.transcriptRev(v.Model.SessionID).Get()
				if v.historyExit != nil && !v.historyExit.in.Restart && v.historyExit.in.SessionID == v.Model.SessionID {
					elapsed := c.Now().Sub(v.historyExit.started)
					p := min(float32(elapsed)/float32(historyForkFadeDuration), 1)
					return 1 - n.EaseOut(max(p, 0))
				}
				return 1
			}

			clockTick := n.NewSignal(uint64(0))
			var clockCancel func()
			stopClock := func() {
				if clockCancel != nil {
					clockCancel()
					clockCancel = nil
				}
			}
			n.OnCleanup(stopClock)

			readSnap := n.NewMemo(func() latestSnap {
				v.transcriptRev(v.Model.SessionID).Get()
				sig.composerRev.Get()
				sig.headerRev.Get()
				clockTick.Get()
				turn, active := v.activeConversationTurn()
				var a runningActivity
				if active {
					a = v.runningActivity(turn)
				}
				if !active || !v.currentPresentationConnected() || a.waiting && a.sending == "" {
					return latestSnap{}
				}
				label, pulse := a.label, true
				if a.sending != "" {
					label, pulse = a.sending, false
				} else if a.compaction != "" {
					label = "正在压缩上下文"
				} else {
					p := v.progressFor(turn)
					p.ensureCaptionRev().Get()
					if v.runningGroup != "" && v.activityTurn == turn.ID {
						label = p.label
					}
					label = p.activityCaption(label)
				}
				phase := v.indicatorState.ResolvePhase(turn.ID, turn.StartedAt, c.Now())
				var startedNS int64
				var clockText string
				if pulse && a.started != nil && !a.started.IsZero() {
					startedNS = a.started.UnixNano()
					clockText = elapsedActivityLabel(*a.started, c.Now())
				}
				return latestSnap{
					active:    true,
					label:     label,
					pulse:     pulse,
					started:   startedNS,
					clockText: clockText,
					phase:     phase,
				}
			})

			n.Watch(func() [2]int64 {
				sn := readSnap.Get()
				return [2]int64{sn.started, int64(clockTick.Get())}
			}, func(pair, _ [2]int64) {
				stopClock()
				if pair[0] == 0 {
					return
				}
				started := time.Unix(0, pair[0])
				now := c.Now()
				elapsed := max(time.Duration(0), now.Sub(started))
				rem := time.Second - elapsed%time.Second
				if rem <= 0 {
					rem = time.Second
				}
				clockCancel = c.After(rem, func() {
					clockCancel = nil
					clockTick.Set(clockTick.Peek() + 1)
				})
			})

			th := n.Untrack(c.Theme)
			if t != nil {
				th = t
			}
			font12 := n.Font{Family: th.Font, Size: 12, Weight: 400}
			font11 := n.Font{Family: th.Font, Size: 11, Weight: 400}
			clockFont := n.Font{Family: th.Font, Size: 11, Weight: 400, Features: "tnum"}

			measureWidth := func(sn latestSnap) float32 {
				if !sn.active {
					return 20 + 14 + 5 + v.singleLineTextWidth("最新消息", font12)
				}
				w := float32(20) + 12 + v.singleLineTextWidth(sn.label, font11) + 6 + 14
				if sn.clockText != "" {
					w += 6 + v.singleLineTextWidth(sn.clockText, clockFont)
				}
				return w
			}

			initW := measureWidth(readSnap.Peek())
			widthAnim := n.NewAnimated(initW, motionAnimation(180*time.Millisecond))
			n.Watch(func() float32 { return measureWidth(readSnap.Get()) }, func(w, _ float32) {
				if n.Untrack(c.Preferences).ReduceMotion {
					widthAnim.Jump(w)
					return
				}
				widthAnim.Animate(w, motionAnimation(180*time.Millisecond))
			})

			panel.Style(liftFadeStyle(160*time.Millisecond, 160*time.Millisecond, 4, 4))
			if n.Untrack(forkingFn) {
				panel.Style(n.LiveOpacity(forkOpacityFn))
			}
			wrap := n.Column().Key("latest-wrap")
			wrap.Children(func() {
				button := control(14).Key("return-to-latest").KeepFocus().
					Style(
						s.Height(28),
						s.Width(func() s.Length { return s.Px(widthAnim.Get()) }),
						s.Padding(0, 10, 0, 10),
						s.Overflow(s.Clip),
						s.Radius(14),
						s.Background(colorRaised),
						s.BorderWidth(1),
						s.BorderColor(s.Palette.Border.Alpha(.65)),
						textHoverStyle(s.Palette.TextMuted),
					).
					Label("回到最新").
					Tooltip("回到最新消息").
					IgnoreInput(forkingFn)

				button.Children(func() {
					n.Show(func() bool { return !readSnap.Get().active }, func() {
						inlineIconText(latestIcon, "最新消息", font12, 14, 5, s.Palette.TextMuted).
							Style(s.NoShrink(true))
					})
					n.Show(func() bool { return readSnap.Get().active }, func() {
						line := n.Row().Key("latest-activity").
							Style(s.Height(20), s.NoShrink(true), s.Align(s.Baseline)).
							Label("最新运行状态")
						n.Effect(func() {
							sn := readSnap.Get()
							if sn.pulse {
								curTh := c.Theme()
								shimmerToolStatus(line, sn.phase, curTh.Text, 1)
							} else {
								line.Effect(nil)
							}
						})
						line.Children(func() {
							n.DynamicOn(func() bool { return readSnap.Get().pulse }, func(pulse bool) {
								sn := readSnap.Peek()
								dotColor := s.Palette.TextMuted
								if pulse {
									dotColor = s.Palette.Success
								}
								statusDot(sn.label, font11, dotColor, pulse, sn.phase).Style(s.Width(12))
							})
							n.Text(func() string { return readSnap.Get().label }).Key("label").
								Style(s.FontSize(11), s.FixedLineHeight(20), s.SingleLine(true), s.NoShrink(true)).
								ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
							n.DynamicOn(func() int64 { return readSnap.Get().started }, func(ns int64) {
								if ns == 0 {
									return
								}
								started := time.Unix(0, ns)
								runningElapsed(&started, s.Palette.TextMuted, true)
							})
							inlineSymbol(latestIcon, "最新", font11, 14, s.Palette.TextMuted).Style(s.Margin(0, 0, 0, 6))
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
			})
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
