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
	natural    *n.Signal[float32]
	heightAnim *n.Animated
	wasEditing bool
	until      time.Time
	flowing    bool
	fit        n.Point
}

type historyUserMessageStateKey struct {
	view *View
	id   string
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
		natural:    n.NewSignal(float32(0)),
		heightAnim: n.NewAnimated(0, n.Animation{Duration: 280 * time.Millisecond, Ease: composerDescentEase}),
		flowing:    true,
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
	if editing {
		st.wasEditing = true
	} else if st.wasEditing {
		st.wasEditing = false
		if !v.reduceMotion {
			st.until = c.Now().Add(280 * time.Millisecond)
		}
	}
	morphing := editing || (!v.reduceMotion && c.Now().Before(st.until))
	if st.flowing && morphing {
		if lb := frame.LayoutBounds(); lb.H > 0 {
			st.natural.Set(lb.H)
			st.heightAnim.Jump(lb.H)
		}
	}
	pinHeight := morphing || (st.natural.Peek() > 0 && !st.heightAnim.Settled())
	if !pinHeight {
		st.flowing = true
	} else {
		st.flowing = false
		if nat := st.natural.Peek(); nat > 0 {
			if v.reduceMotion {
				st.heightAnim.Jump(nat)
			} else {
				st.heightAnim.Animate(nat, n.Animation{Duration: 280 * time.Millisecond, Ease: composerDescentEase})
			}
		}
		frame.Style(
			s.Height(func() s.Length {
				if st.natural.Get() <= 0 {
					return s.Auto
				}
				return s.Px(st.heightAnim.Get())
			}),
			s.Dynamic(func() s.Attr {
				// Ordinary sends lift their bubble from the composer. Clip only the local
				// editor resize, otherwise that existing flight is cut off at this row.
				if editing || math.Abs(float64(st.heightAnim.Get()-st.natural.Get())) > .5 {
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
				if st.natural.Get() > 0 {
					return s.Of(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0))
				}
				return s.Of()
			}))
		}
		row.DrawOver(func(_ *n.Painter, r n.Rect) {
			if math.Abs(float64(st.natural.Peek()-r.H)) > .5 {
				st.natural.Set(r.H)
				if pinHeight {
					if v.reduceMotion {
						st.heightAnim.Jump(r.H)
					} else {
						st.heightAnim.Animate(r.H, n.Animation{Duration: 280 * time.Millisecond, Ease: composerDescentEase})
					}
				}
			}
		})
		rowIndex := v.currentTranscriptRow
		// Preserve the message anchor unless an expanded editor would fall
		// behind the independent dock, including after a window resize.
		if editing {
			winSize := c.Size()
			n.Watch(func() n.Point {
				return n.Point{X: st.natural.Get(), Y: winSize.Get().Height}
			}, func(cur, _ n.Point) {
				if cur.X <= 0 || cur == st.fit {
					return
				}
				st.fit = cur
				limit := max(float32(80), cur.Y-v.dockHeight-32-cur.X)
				if frame.LayoutBounds().Y > limit {
					if state := v.lists[m.SessionID]; state != nil {
						state.ScrollToRow(rowIndex, limit, motionAnimation(280*time.Millisecond))
					}
				}
			})
		}
		begin := func() {
			v.beginHistoryEdit(item)
			if state := v.lists[m.SessionID]; state != nil {
				state.KeepRow(rowIndex, frame.LayoutBounds().Y)
			}
		}
		cancel := func() {
			v.collectBindings()
			m.CancelHistoryEdit()
			if state := v.lists[m.SessionID]; state != nil {
				state.KeepRow(rowIndex, frame.LayoutBounds().Y)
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
					v.commandTagBody(item)
				} else if goal || len(item.Skills) > 0 || hasInlineFiles(item.Attachments) {
					v.messageReferenceBody(t, item)
				} else if item.Text != "" {
					text := n.RichText(func() {}).Style(s.FontSize(userMessageFontSize), s.FixedLineHeight(userMessageLeading)).Selectable()
					text.Children(func() { v.userMessageLinks(item.Text) })
					v.decoratePlainFind(text, item, nil)
				}
				v.historyAttachments(t, item)
			})
			if item.Kind == "user" && item.Status == "failed" {
				bubble.Style(s.BorderWidth(1), s.BorderColor(s.Palette.Danger.Alpha(0.28)), n.LiveOpacity(float32(0.78)))
			}
			if v.motionForInput(item.ID) == nil {
				if morphing {
					bubble.Style(n.Animate(&n.Transition{
						Animation: n.Animation{Duration: 280 * time.Millisecond, Ease: composerDescentEase},
						Position:  true,
						Size:      true,
						Colors:    true,
					}))
				} else {
					// Keep the shared user-surface transition record registered so
					// entering inline edit still morphs from this bubble, without
					// stacking a 280ms Position+Size ease on top of conversation-pane's
					// sidebar transition.
					bubble.Style(n.Animate(&n.Transition{
						Animation: n.Animation{Duration: -1},
						Colors:    true,
					}))
				}
			}
			if item.Kind == "user" {
				editDisabled := preview || v.historyBusy[m.SessionID] || m.Details[m.SessionID].EditItemRestriction(item, m.RunReadiness().Capabilities) != ""
				bubble.ContextMenu(func(menu *n.Menu) {
					menu.Item("修改并重新开始").Disabled(editDisabled).OnClick(func() {
						begin()
					})
				})
			}
			v.sentMessageBubble(t, bubble, item)
			v.historyMessageActions(t, item, preview, begin)
		})
	})
}

func (v *View) historyMessageActions(t *n.Theme, item domain.Item, preview bool, begin func()) {
	c := n.Current()
	actions := n.Row().Key("user-actions:"+item.ID).Style(s.Gap(messageFooterGap), s.Height(24), s.Align(s.Center)).Unselectable().Label("用户消息操作")
	if motion := v.motionForInput(item.ID); motion != nil && (motion.queued || motion.steer || motion.fromNotice) && motion.source.W > 0 && !c.Preferences().ReduceMotion {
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
		font := n.Font{Family: t.Font, Size: 11, Weight: 400}
		status := v.presentedInputStatus(item)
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
		if item.Kind == "user" {
			reason := v.Model.Details[v.Model.SessionID].EditItemRestriction(item, v.Model.RunReadiness().Capabilities)
			tooltip := "修改并重新开始"
			if reason != "" {
				tooltip = reason
			}
			edit := n.ButtonBase().Key("edit").Style(s.Width(messageFooterActionWidth), s.Height(24), s.Justify(s.Start), textHoverStyle(s.Palette.TextMuted)).Label("修改并重新开始").Tooltip(tooltip).Disabled(preview || v.historyBusy[v.Model.SessionID] || reason != "")
			edit.Children(func() {
				inlineSymbol(footerEditIcon, "消息", font, 14, s.Palette.TextMuted).Style(textHoverStyle(s.Palette.TextMuted))
			})
			edit.OnClick(func() {
				begin()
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
			c.WriteClipboard(v.messageCopyText(item))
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
		stamp, exact := "—", "发送时间未知"
		if item.SentAt != nil {
			local := item.SentAt.Local()
			stamp, exact = local.Format("15:04"), local.Format("2006-01-02 15:04:05")
		}
		if preview {
			exact += " · 等待提交确认"
		}
		width := n.ShapeText("00:00", s.Of(s.Font(t.Font), s.FontSize(11), s.FontWeight(400), s.FontFeatures("tnum")), 0).Width
		clock := n.Row().Key("sent-at").Style(s.Width(width), s.Height(20), s.Gap(0), s.Justify(s.End), s.Overflow(s.Clip)).Label("发送时间：" + stamp).Tooltip(exact)
		animation := motionAnimation(240 * time.Millisecond)
		clock.Children(func() {
			for i, digit := range stamp {
				text := n.Text(string(digit)).Key(i).Style(s.FontFeatures("tnum"), s.FontSize(11), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
				if digit != ':' && !c.Preferences().ReduceMotion {
					text.ContentTransition(n.ContentTransition{Numeric: true, Animation: animation})
				}
			}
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
			Theme:           &richtext.Theme{Selection: editorSelection(t)},
		}
		options.OnChange = func() {
			v.publishComposer(key, binding)
			v.Sync()
		}
		options.OnKey = func(keyCode n.Key, mods n.Modifiers) bool {
			v.publishComposer(key, binding)
			if locked {
				return false
			}
			if v.mentionKey(composerKey{Key: keyCode, Mods: mods, binding: binding}) {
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
		input := composerInput{
			Element: richtext.EditorBase(binding.doc, options).Key("text").Style(s.Width(s.Fill), s.MinHeight(24), s.MaxHeight(320)),
			binding: binding,
		}
		if v.historyFocus == item.ID {
			input.Focus()
			binding.doc.SetSelection(binding.doc.Text().Len(), binding.doc.Text().Len())
			v.historyFocus = ""
		}
		v.publishComposer(key, binding)
		if !locked {
			v.diffCommentInputHover(t, input)
			v.syncMention(input, binding.doc.Text().String())
			v.mentionPopup(t, panel, input)
		}

		n.Row().Style(s.AlignSelf(s.Stretch), s.Margin(0, -4, 0, 0), s.Gap(messageFooterGap), s.Align(s.Center)).Children(func() {
			n.Spacer().Style(s.Grow(1))
			cancelText := "取消"
			if edit.OperationID != "" {
				cancelText = "关闭编辑"
			}
			ghost(cancelText).Style(s.Height(28), s.FontSize(12)).Label("取消历史编辑").Disabled(exiting || v.historyBusy[sid]).OnClick(func() {
				cancel()
			})
			label := "保存并重新开始"
			disabled := !v.historyReady(m.Details[sid].Session) || !m.HasDraftContent(key) || v.preparingAttachments(key)
			if edit.OperationID != "" {
				label = "核对重开结果"
				if v.historyForked[sid] {
					label = "完成重开"
				}
				disabled = !m.Connected
			}
			disabled = disabled || exiting || v.historyBusy[sid]
			_, referenceErr := m.HistoryReferences()
			if edit.OperationID == "" && referenceErr != nil {
				disabled = true
			}
			fill := s.Palette.Accent
			if disabled {
				fill = colorSubtle
			}
			tip := label
			if referenceErr != nil && edit.OperationID == "" {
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
