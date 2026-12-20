package ui

import (
	"github.com/egoist/mygo/ui/richtext"
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

var historyReturnIcon = svg("M15 4v5a2 2 0 0 1-2 2H4M8 7l-4 4 4 4")

func (v *View) historyEditorVisible() bool {
	edit := v.Model.HistoryEdits[v.Model.SessionID]
	if motion := v.historyExit; motion != nil && motion.in.Restart && motion.in.SessionID == v.Model.SessionID && motion.in.ItemID == edit.ItemID {
		return false
	}
	for _, item := range v.Model.Details[v.Model.SessionID].Items {
		if edit.ItemID != "" && item.ID == edit.ItemID {
			return true
		}
	}
	return false
}

const (
	userMessagePaddingX = 16
	userMessagePaddingY = 12
	userMessageFontSize = 14
	userMessageLeading  = 24
)

type historyUserMessageState struct {
	wasEditing    bool
	until         time.Time
	flowing       bool
	naturalH      float32
	lastShownH    float32
	animTarget    float32
	animEnd       time.Time
	surfaceGen    uint64
	editorFocused bool
	fit           n.Point
}

type historyUserMessageStateKey struct {
	view *View
	id   string
}

type historyUserSurfaceMatch struct {
	view *View
	id   string
	gen  uint64
}

var historyUserMessageStates = map[historyUserMessageStateKey]*historyUserMessageState{}

func (v *View) historyUserMessageStateFor(id string) *historyUserMessageState {
	sk := historyUserMessageStateKey{view: v, id: id}
	if st := historyUserMessageStates[sk]; st != nil {
		return st
	}
	if len(historyUserMessageStates) > 128 {
		clear(historyUserMessageStates)
	}
	st := &historyUserMessageState{
		flowing: true,
	}
	historyUserMessageStates[sk] = st
	return st
}

func (v *View) historyUserMessage(t *n.Theme, item domain.Item) {
	c := n.Current()
	m := v.Model
	editing := m.HistoryEdits[m.SessionID].ItemID == item.ID
	preview := v.historyExit != nil && v.historyExit.in.Restart && v.historyExit.in.SessionID == m.SessionID && v.historyExit.in.ItemID == item.ID
	if preview {
		item.Text = v.historyExit.in.Text
		if refs := v.historyExit.in.References; refs != nil {
			item.Attachments, item.Skills, item.ReferencePositions = refs.Attachments, refs.Skills, refs.ReferencePositions
		}
		// Retain the original confirmed time until the replacement is accepted.
		item.Status = "dispatching"
		editing = false
	}
	frame := n.Column().Key("user-message:" + item.ID).Style(s.Width(s.Fill)).Label("用户消息")
	st := v.historyUserMessageStateFor(item.ID)
	now := c.Now()
	prevEditing := st.wasEditing
	if editing {
		st.wasEditing = true
	} else if st.wasEditing {
		st.wasEditing = false
		if !v.reduceMotion {
			st.until = now.Add(280 * time.Millisecond)
		}
	}
	// Keep the same Match generation across bubble <-> editor transitions,
	// and bump it on same-mode rebuilds (e.g. history.reset) so a rebuilt
	// bubble or editor never replays a spurious match animation against itself.
	if editing == prevEditing {
		st.surfaceGen++
	}
	morphing := !v.reduceMotion && ((editing && !prevEditing) || (!editing && now.Before(st.until)))
	if st.flowing && morphing {
		startH := st.naturalH
		if startH <= 0 {
			if lb := frame.LayoutBounds(); lb.H > 0 {
				startH = lb.H
			} else if rb, ok := v.historyRowBounds[item.ID]; ok && rb.H > 0 {
				startH = rb.H
			}
		}
		if startH > 0 {
			st.naturalH = startH
			st.lastShownH = startH
			st.animTarget = startH
			st.animEnd = time.Time{}
		}
	}
	animRunning := !v.reduceMotion && st.naturalH > 0 && !st.animEnd.IsZero() && now.Before(st.animEnd)
	pinHeight := morphing || animRunning
	naturalSig := n.NewSignal(st.naturalH)
	var heightAnim *n.Animated
	var pinned *n.Signal[bool]
	if !pinHeight {
		st.flowing = true
		st.animEnd = time.Time{}
	} else {
		st.flowing = false
		pinned = n.NewSignal(true)
		startH := st.lastShownH
		if startH <= 0 {
			startH = st.naturalH
		}
		heightAnim = n.NewAnimated(startH, n.Animation{Duration: 280 * time.Millisecond, Ease: composerDescentEase})
		if st.naturalH > 0 && math.Abs(float64(st.naturalH-startH)) > .5 {
			if v.reduceMotion || startH <= 0 {
				heightAnim.Jump(st.naturalH)
				st.lastShownH = st.naturalH
				st.animEnd = time.Time{}
			} else {
				rem := 280 * time.Millisecond
				if !st.animEnd.IsZero() && math.Abs(float64(st.animTarget-st.naturalH)) <= .5 {
					if r := st.animEnd.Sub(now); r > 0 && r < rem {
						rem = r
					}
				}
				heightAnim.Animate(st.naturalH, n.Animation{Duration: rem, Ease: composerDescentEase})
				st.animTarget = st.naturalH
				st.animEnd = now.Add(rem)
			}
		}
		n.Watch(heightAnim.Get, func(h, _ float32) {
			if h > 0 {
				st.lastShownH = h
			}
		})
		n.OnCleanup(func() {
			if h := heightAnim.Peek(); pinned.Peek() && h > 0 {
				st.lastShownH = h
			}
		})
		// Once the bubble has opened, the panel's native size transition
		// already lays out each intermediate height. Follow it in normal
		// flow instead of easing the same change again in the list row.
		if editing {
			n.Watch(func() bool { return !heightAnim.Settled() }, func(moving, wasMoving bool) {
				if wasMoving && !moving {
					pinned.Set(false)
				}
			})
		}
		frame.Style(
			s.Height(func() s.Length {
				if !pinned.Get() || naturalSig.Get() <= 0 {
					return s.Auto
				}
				return s.Px(heightAnim.Get())
			}),
			s.Dynamic(func() s.Attr {
				// Ordinary sends lift their bubble from the composer. Clip only the local
				// editor resize, otherwise that existing flight is cut off at this row.
				if editing || math.Abs(float64(heightAnim.Get()-naturalSig.Get())) > .5 {
					return s.Overflow(s.Clip)
				}
				return s.Of()
			}),
		)
	}
	frame.Children(func() {
		row := n.Column().Key("user-content").Style(s.Width(s.Fill), s.Align(s.End), s.Gap(4))
		if pinHeight {
			row.Style(s.Dynamic(func() s.Attr {
				if pinned.Get() && naturalSig.Get() > 0 {
					return s.Of(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0))
				}
				return s.Of()
			}))
		}
		row.DrawOver(func(_ *n.Painter, r n.Rect) {
			if r.H <= 0 {
				return
			}
			if pinned == nil || !pinned.Peek() {
				if editing {
					naturalSig.Set(r.H)
				}
				st.naturalH = r.H
				st.lastShownH = r.H
				st.animTarget = r.H
				st.animEnd = time.Time{}
				return
			}
			if math.Abs(float64(st.naturalH-r.H)) > .5 {
				hadPrev := st.naturalH > 0
				st.naturalH = r.H
				naturalSig.Set(r.H)
				if v.reduceMotion || !hadPrev {
					heightAnim.Jump(r.H)
					st.lastShownH = r.H
					st.animTarget = r.H
					st.animEnd = time.Time{}
				} else {
					heightAnim.Animate(r.H, n.Animation{Duration: 280 * time.Millisecond, Ease: composerDescentEase})
					st.animTarget = r.H
					st.animEnd = c.Now().Add(280 * time.Millisecond)
				}
			}
		})
		listRow := v.currentTranscriptRow
		// Preserve the message anchor unless an expanded editor would fall
		// behind the independent dock, including after a window resize.
		if editing {
			winSize := c.Size()
			n.Watch(func() n.Point {
				return n.Point{X: naturalSig.Get(), Y: winSize.Get().Height}
			}, func(cur, _ n.Point) {
				if cur.X <= 0 || cur == st.fit {
					return
				}
				st.fit = cur
				limit := max(float32(80), cur.Y-v.dockHeight-32-cur.X)
				if frame.LayoutBounds().Y > limit {
					if state := v.lists[m.SessionID]; state != nil {
						state.ScrollToRow(listRow.Index(), limit, motionAnimation(280*time.Millisecond))
					}
				}
			})
		}
		begin := func(cur domain.Item) {
			v.beginHistoryEdit(cur)
			if state := v.lists[m.SessionID]; state != nil {
				state.KeepRow(listRow.Index(), frame.LayoutBounds().Y)
			}
		}
		cancel := func() {
			v.collectBindings()
			m.CancelHistoryEdit()
			if state := v.lists[m.SessionID]; state != nil {
				state.KeepRow(listRow.Index(), frame.LayoutBounds().Y)
			}
			v.Sync()
		}
		row.Children(func() {
			if editing {
				v.historyEditor(t, item, cancel)
				return
			}
			_, _, goal := goalTagRange(item.Text)
			bubble := n.Column().Key("user-surface:"+item.ID).Style(s.MaxWidth(676), s.Padding(userMessagePaddingY, userMessagePaddingX), s.Gap(8), s.Background(colorUserBubble), s.Radius(14)).Label("用户消息气泡").Children(func() {
				v.sentQuoteCards(t, item)
				if item.Kind == "command" {
					v.commandTagBody(item, userMessageFontSize, userMessageLeading)
				} else if goal || len(item.Skills) > 0 || hasInlineFiles(item.Attachments) {
					v.messageReferenceBody(t, item, userMessageFontSize, userMessageLeading)
				} else if item.Text != "" {
					text := n.RichText(func() {}).Style(s.FontSize(userMessageFontSize), s.FixedLineHeight(userMessageLeading))
					text.Children(func() { v.userMessageLinks(item.Text) })
					v.decoratePlainFind(text, item, nil)
				}
				v.historyAttachments(t, item)
			})
			if item.Kind == "user" && item.Status == "failed" {
				bubble.Style(s.BorderWidth(1), s.BorderColor(s.Palette.Danger.Alpha(0.28)), n.LiveOpacity(float32(0.78)))
			}
			asyncFlying := !preview && v.asyncAnswers.Bubble(bubble, item, colorUserBubble, 14)
			surfaceMatch := historyUserSurfaceMatch{view: v, id: item.ID, gen: st.surfaceGen}
			if !asyncFlying && v.motionForInput(item.ID) == nil {
				if morphing {
					bubble.Style(n.Animate(&n.Transition{
						Animation: n.Animation{Duration: 280 * time.Millisecond, Ease: composerDescentEase},
						Position:  true,
						Size:      true,
						Colors:    true,
						Match:     surfaceMatch,
					}))
				} else {
					// Keep the shared user-surface transition record registered so
					// entering inline edit still morphs from this bubble, without
					// stacking a 280ms Position+Size ease on top of conversation-pane's
					// sidebar transition.
					bubble.Style(n.Animate(&n.Transition{
						Animation: n.Animation{Duration: time.Millisecond},
						Colors:    true,
						Match:     surfaceMatch,
					}))
				}
			}
			if item.Kind == "user" {
				editDisabled := preview || v.historyBusy[m.SessionID] || m.Details[m.SessionID].EditItemRestriction(item, m.RunReadiness().Capabilities) != ""
				bubble.ContextMenu(func(menu *n.Menu) {
					menu.Item("修改并重新开始").Disabled(editDisabled).OnClick(func() {
						begin(item)
					})
				})
			}
			if !asyncFlying {
				v.sentMessageBubble(bubble, item)
			}
			v.historyMessageActions(t, item, preview, begin)
		})
	})
}

func (v *View) historyMessageActions(t *n.Theme, item domain.Item, preview bool, begin func(domain.Item)) {
	c := n.Current()
	actions := n.Row().Key("user-actions:"+item.ID).Style(s.Gap(messageFooterGap), s.Height(24), s.Align(s.Center)).Unselectable().Label("用户消息操作")
	if !preview {
		if op := v.asyncAnswers.ActionsOpacity(c, item); op < 1 {
			alphaSig := n.NewSignal(op)
			sid := v.Model.SessionID
			loop := n.OnFrame(func(f n.Frame) bool {
				a := v.asyncAnswers.ActionsOpacity(c, item)
				alphaSig.Set(a)
				if a >= 1 {
					return false
				}
				return v.asyncAnswers.InFlight(item.ID, f.Now, n.Untrack(c.Preferences).ReduceMotion)
			})
			if !v.asyncAnswers.InFlight(item.ID, c.Now(), n.Untrack(c.Preferences).ReduceMotion) {
				loop.Stop()
			}
			n.Watch(v.transcriptRev(sid).Get, func(_, _ uint64) {
				a := v.asyncAnswers.ActionsOpacity(c, item)
				alphaSig.Set(a)
				if a < 1 && v.asyncAnswers.InFlight(item.ID, c.Now(), n.Untrack(c.Preferences).ReduceMotion) {
					loop.Start()
				}
			})
			actions.Style(
				s.Invisible(func() bool { return alphaSig.Get() == 0 }),
				n.LiveOpacity(alphaSig.Get),
			).IgnoreInput(func() bool { return alphaSig.Get() < 1 })
		}
	}
	if motion := v.motionForInput(item.ID); motion != nil && (motion.queued || motion.steer || motion.fromNotice) && motion.source.W > 0 && !n.Untrack(c.Preferences).ReduceMotion {
		// The action row stays in flow, but becomes visible only as the
		// lifted bubble approaches its final position.
		alphaSig := n.NewSignal(min(1, max(0, (motion.progress()-.84)/.16)))
		if alphaSig.Peek() < 1 {
			n.OnFrame(func(_ n.Frame) bool {
				a := min(1, max(0, (motion.progress()-.84)/.16))
				alphaSig.Set(a)
				return a < 1
			})
		}
		actions.Style(
			s.Invisible(func() bool { return alphaSig.Get() == 0 }),
			n.LiveOpacity(alphaSig.Get),
		)
	}
	actions.Children(func() {
		itemID := item.ID
		curItem := func() domain.Item {
			sid := v.signals().activeSessionID.Get()
			v.transcriptRev(sid).Get()
			cur := item
			for _, candidate := range v.Model.Details[sid].Items {
				if candidate.ID == itemID {
					cur = candidate
					break
				}
			}
			if preview && v.historyExit != nil && v.historyExit.in.ItemID == itemID {
				cur.Status = "dispatching"
			}
			return cur
		}
		n.Dynamic(func() {
			sid := v.signals().activeSessionID.Get()
			cur := curItem()
			font := n.Font{Family: t.Font, Size: 11, Weight: 400}
			status := v.presentedInputStatus(cur)
			if status != "" {
				slot := n.Row().Key("sending").Style(s.Height(24), s.Align(s.Center), fadeStyle(120*time.Millisecond))
				slot.Children(func() {
					ink := s.Palette.TextMuted
					if status == "未送达" {
						ink = s.Palette.Danger
					}
					n.Text(status).Style(s.FontSize(11), s.FixedLineHeight(20), s.TextColor(ink))
				})
			}
			if cur.Kind == "user" {
				reason := v.Model.Details[sid].EditItemRestriction(cur, v.Model.RunReadiness().Capabilities)
				tooltip := "修改并重新开始"
				if reason != "" {
					tooltip = reason
				}
				edit := n.ButtonBase().Key("edit").Style(s.Width(messageFooterActionWidth), s.Height(24), s.Justify(s.Start), textHoverStyle(s.Palette.TextMuted)).Label("修改并重新开始").Tooltip(tooltip).Disabled(preview || v.historyBusy[sid] || reason != "")
				edit.Children(func() {
					inlineSymbol(footerEditIcon, "消息", font, 14, s.Palette.TextMuted).Style(textHoverStyle(s.Palette.TextMuted))
				})
				edit.OnClick(func() {
					begin(cur)
				})
			}
			copied := n.NewSignal(false)
			var cancelCopy func()
			n.OnCleanup(func() {
				if cancelCopy != nil {
					cancelCopy()
				}
			})
			copyBtn := n.ButtonBase().Key("copy").Style(s.Width(messageFooterActionWidth), s.Height(24), s.Justify(s.Start)).Label("复制消息").Tooltip(func() string {
				if copied.Get() {
					return "已复制"
				}
				return "复制消息"
			})
			copyBtn.OnClick(func() {
				c.WriteClipboard(v.messageCopyText(cur))
				copied.Set(true)
				if cancelCopy != nil {
					cancelCopy()
				}
				cancelCopy = c.After(2*time.Second, func() {
					cancelCopy = nil
					copied.Set(false)
				})
			})
			copyBtn.Children(func() {
				n.DynamicOn(copied.Get, func(isCopied bool) {
					glyph, label := footerCopyIcon, "复制消息"
					if isCopied {
						glyph, label = footerCheckIcon, "已复制"
					}
					inlineSymbol(glyph, "消息", font, 14, s.Palette.TextMuted).Style(textHoverStyle(s.Palette.TextMuted), fadeStyle(120*time.Millisecond)).Label(label)
				})
			})
		})
		stampFor := func(cur domain.Item) (string, string) {
			stamp, exact := "—", "发送时间未知"
			if cur.SentAt != nil {
				local := cur.SentAt.Local()
				stamp, exact = local.Format("15:04"), local.Format("2006-01-02 15:04:05")
			}
			if preview {
				exact += " · 等待提交确认"
			}
			return stamp, exact
		}
		initialStamp, _ := stampFor(item)
		seedStamp := initialStamp
		if !n.Untrack(c.Preferences).ReduceMotion {
			// The accepted input has a new item ID. Seed its first painted frame
			// from the preview so the native digit transition can cross that boundary.
			if motion := v.historyExit; motion != nil && motion.in.Restart && motion.in.SessionID == v.Model.SessionID && itemID == "input:"+motion.in.OperationID && motion.item.SentAt != nil {
				seedStamp = motion.item.SentAt.Local().Format("15:04")
			}
		}
		shownStamp := n.NewSignal(seedStamp)
		var stampPainted bool
		if seedStamp != initialStamp {
			n.OnFrame(func(_ n.Frame) bool {
				if !stampPainted {
					return true
				}
				next, _ := stampFor(n.Untrack(curItem))
				shownStamp.Set(next)
				return false
			})
		}
		n.Watch(func() string {
			stamp, _ := stampFor(curItem())
			return stamp
		}, func(next, _ string) {
			// Inline answer actions stay invisible until the receipt arrives.
			// Apply the accepted time even if their clock hasn't painted yet.
			if stampPainted || item.ReplyTo != "" {
				shownStamp.Set(next)
			}
		})
		width := n.ShapeText("00:00", s.Of(s.Font(t.Font), s.FontSize(11), s.FontWeight(400), s.FontFeatures("tnum")), 0).Width
		clock := n.Row().Key("sent-at").Style(s.Width(width), s.Height(20), s.Gap(0), s.Justify(s.End), s.Overflow(s.Clip)).
			Label(func() string {
				stamp, _ := stampFor(curItem())
				return "发送时间：" + stamp
			}).
			Tooltip(func() string {
				_, exact := stampFor(curItem())
				return exact
			}).
			DrawOver(func(_ *n.Painter, _ n.Rect) {
				stampPainted = true
			})
		animation := motionAnimation(240 * time.Millisecond)
		clock.Children(func() {
			n.DynamicOn(func() int {
				return len([]rune(shownStamp.Get()))
			}, func(count int) {
				reduceMotion := n.Untrack(c.Preferences).ReduceMotion
				r0 := []rune(shownStamp.Peek())
				for i := 0; i < count; i++ {
					idx := i
					text := n.Text(func() string {
						r := []rune(shownStamp.Get())
						if idx < len(r) {
							return string(r[idx])
						}
						return ""
					}).Key(idx).Style(s.FontFeatures("tnum"), s.FontSize(11), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
					if idx < len(r0) && r0[idx] != ':' && !reduceMotion {
						text.ContentTransition(n.ContentTransition{Numeric: true, Animation: animation})
					}
				}
			})
		})
	})
}

var historyEditorBg = s.LightDark(s.Palette.Background, s.Palette.Surface)

func (v *View) historyEditor(t *n.Theme, item domain.Item, cancel func()) {
	m, sid := v.Model, v.Model.SessionID
	key := m.HistoryDraftKey()
	binding := v.composerDocument(key)
	edit := m.HistoryEdits[sid]
	exiting := v.historyExit != nil && v.historyExit.in.SessionID == sid
	locked := edit.OperationID != "" || exiting
	// Keep the bubble's content inset while its surface widens: the editor's
	// one-pixel border must not steal text width or move its first baseline.
	panel := n.Column().Key("user-surface:"+item.ID).Style(
		s.Width(s.Fill),
		s.MaxWidth(676),
		s.Padding(11, 15),
		s.Gap(10),
		s.Radius(14),
		s.Background(historyEditorBg),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		n.Animate(&n.Transition{
			Animation: n.Animation{Duration: 280 * time.Millisecond, Ease: composerDescentEase},
			Position:  true,
			Size:      true,
			Colors:    true,
			Match:     historyUserSurfaceMatch{view: v, id: item.ID, gen: v.historyUserMessageStateFor(item.ID).surfaceGen},
		}),
	).Label("历史消息编辑器")
	panel.Children(func() {
		if !locked {
			v.remoteAttachmentsPanel(t, key)
			v.draftAttachmentStripFor(t, key, 10)
		} else {
			preview := item
			preview.Skills = nil
			preview.Attachments = nil
			for _, a := range m.Attachments[key] {
				preview.Attachments = append(preview.Attachments, a.Attachment)
			}
			v.historyAttachments(t, preview)
		}
		options := richtext.EditorOptions{
			Label:           "编辑历史消息",
			Font:            t.Font,
			FontSize:        14,
			LineHeight:      24.0 / 14,
			ExactLineHeight: true,
			ReadOnly:        locked,
			PlainText:       true,
			NoMarkdown:      true,
			MaxLines:        12,
			Theme:           &richtext.Theme{Selection: s.LightDark(s.Hex("#e7e7e7"), s.Hex("#505050"))},
		}
		var input composerInput
		options.OnChange = func() {
			v.publishComposer(key, binding)
			if !locked {
				v.syncMention(input, binding.doc.Text().String())
			}
			v.bump(v.signals().composerRev, v.signals().mentionRev)
			v.Sync()
		}
		options.OnKey = func(keyCode n.Key, mods n.Modifiers) bool {
			v.publishComposer(key, binding)
			if locked {
				return false
			}
			if v.mentionKey(composerKey{Key: keyCode, Mods: mods, binding: binding}) {
				v.bump(v.signals().mentionRev)
				return true
			}
			if keyCode == n.KeyEscape {
				cancel()
				return true
			}
			if keyCode == n.KeyEnter && mods == n.Cmd {
				v.restartHistory()
				return true
			}
			return false
		}
		if !locked {
			options.OnPaste = func(text string) bool { return v.pasteAttachments(key, text) }
		}
		// Let the panel reveal new lines without shrinking the native editor.
		// Otherwise caret reveal scrolls the first line away until the panel catches up.
		n.Column().Style(s.Width(s.Fill), s.MinHeight(24), s.Overflow(s.Clip)).Children(func() {
			input = composerInput{
				Element: richtext.EditorBase(binding.doc, options).Key("text").Style(s.Width(s.Fill), s.MinHeight(24), s.MaxHeight(320), s.NoShrink(true)),
				binding: binding,
			}
		})
		st := v.historyUserMessageStateFor(item.ID)
		if v.historyFocus == item.ID {
			input.Focus()
			binding.doc.SetSelection(binding.doc.Text().Len(), binding.doc.Text().Len())
			v.historyFocus = ""
			st.editorFocused = true
		} else if st.editorFocused {
			input.Focus()
		}
		n.OnCleanup(func() {
			st.editorFocused = input.Focused()
		})
		v.publishComposer(key, binding)
		if !locked {
			v.diffCommentInputHover(t, input)
			v.syncMention(input, binding.doc.Text().String())
			v.mentionPopup(t, panel, input)
			hadMention := v.fileMention != nil && v.fileMention.key == key && v.fileMention.phase != mentionDismissed
			n.Watch(v.signals().mentionRev.Get, func(_, _ uint64) {
				active := v.fileMention != nil && v.fileMention.key == key && v.fileMention.phase != mentionDismissed
				if hadMention && !active && input.Valid() {
					// popover(panel, openSig, ...) restores focus to the non-editable panel
					// in openSig's Watch; return focus to the editor right after that flush.
					if ctx := n.TryCurrent(); ctx != nil {
						ctx.Post(func() {
							if input.Valid() {
								input.Focus()
							}
						})
					} else {
						input.Focus()
					}
				}
				hadMention = active
			})
		}

		n.Dynamic(func() {
			sig := v.signals()
			sig.composerRev.Get()
			sig.devicesRev.Get()
			v.transcriptRev(sid).Get()
			curEdit := m.HistoryEdits[sid]
			n.Row().Style(s.AlignSelf(s.Stretch), s.Margin(0, -4, 0, 0), s.Gap(messageFooterGap), s.Align(s.Center)).Children(func() {
				n.Spacer().Style(s.Grow(1))
				cancelText := "取消"
				if curEdit.OperationID != "" {
					cancelText = "关闭编辑"
				}
				ghost(cancelText).Style(s.Height(28), s.FontSize(12)).Label("取消历史编辑").Disabled(exiting || v.historyBusy[sid]).OnClick(func() {
					cancel()
				})
				label := "保存并重新开始"
				disabled := !v.historyReady(m.Details[sid].Session) || !m.HasDraftContent(key) || v.preparingAttachments(key)
				if curEdit.OperationID != "" {
					label = "核对重开结果"
					if v.historyForked[sid] {
						label = "完成重开"
					}
					disabled = !m.Connected
				}
				disabled = disabled || exiting || v.historyBusy[sid]
				_, referenceErr := m.HistoryReferences()
				if curEdit.OperationID == "" && referenceErr != nil {
					disabled = true
				}
				fill := s.Palette.Accent
				if disabled {
					fill = colorSubtle
				}
				tip := label
				if referenceErr != nil && curEdit.OperationID == "" {
					tip = referenceErr.Error()
				}
				confirmBtn := controlFeedback(n.ButtonBase(), 14, true).Style(
					s.Width(28),
					s.Height(28),
					s.Radius(14),
					s.Background(fill),
					s.TextColor(s.Palette.AccentText),
					n.Animate(&n.Transition{Animation: nonMotionAnimation(140 * time.Millisecond), Colors: true}),
				).Label(label).Tooltip(tip).Disabled(disabled)
				confirmBtn.Children(func() {
					n.Icon(historyReturnIcon).Style(s.Width(28.0*14/24), s.Height(28.0*14/24))
				})
				confirmBtn.OnClick(func() {
					v.collectBindings()
					v.restartHistory()
				})
			})
		})
	})
}

func (v *View) historyAttachments(t *n.Theme, item domain.Item) {
	regular := false
	for _, a := range item.Attachments {
		regular = regular || !a.InlineReference()
	}
	if !regular {
		return
	}
	n.Row().Style(s.Wrap(true), s.Gap(8)).Children(func() {
		for _, a := range item.Attachments {
			if a.InlineReference() {
				continue
			}
			att := a
			var thumb n.Element
			button := control().Key("att:"+att.ID).Style(s.Height(64), s.MaxWidth(220), s.Padding(6, 8), s.Radius(7), s.Background(colorCodeSurface)).Label("预览附件：" + att.Name)
			button.Children(func() {
				thumb = v.historyAttachmentContents(t, att, v.Model.WorkspaceID)
			})
			button.OnClick(func() {
				source := thumb.Bounds()
				origin := attachmentPreviewOrigin{Radius: 5}
				if !strings.HasPrefix(att.MIME, "image/") {
					source = button.Bounds()
					theme, workspace := *t, v.Model.WorkspaceID
					origin = attachmentPreviewOrigin{Surface: codeSurface(t), Radius: 7, Content: func() {
						n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(6, 8)).Children(func() { v.historyAttachmentContents(&theme, att, workspace) })
					}}
				}
				v.openAttachment(att, v.Model.WorkspaceID, source, origin)
			})
		}
	})
}

func (v *View) historyAttachmentContents(t *n.Theme, a domain.Attachment, workspace string) n.Element {
	var thumbnail n.Element
	n.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
		thumbnail = v.attachmentThumbnail(t, a, workspace, 48)
		n.Column().Style(s.Gap(3)).Children(func() {
			n.Text(a.Name).Style(s.FontSize(12), s.SingleLine(true), s.MaxWidth(140))
			n.Text(attachmentSize(a.Size)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		})
	})
	return thumbnail
}

func hasInlineFiles(files []domain.Attachment) bool {
	for _, file := range files {
		if file.InlineReference() && !isSelectionQuoteAttachment(file) {
			return true
		}
	}
	return false
}
