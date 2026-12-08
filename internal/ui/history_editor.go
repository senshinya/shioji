package ui

import (
	"github.com/egoist/mygo/ui/richtext"
	"math"
	"strings"
	"time"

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

func (v *View) historyUserMessage(c *n.Context, t *n.Theme, item domain.Item) {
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
	frame := n.Column(c.Key("user-message:" + item.ID)).FillWidth().Label("用户消息")
	natural := n.Local(frame, "height", func() float32 { return 0 })
	type historyEditMorph struct {
		wasEditing bool
		until      time.Time
		flowing    bool
	}
	editMorph := n.Local(frame, "edit-morph", func() historyEditMorph { return historyEditMorph{} })
	if editing {
		editMorph.wasEditing = true
	} else if editMorph.wasEditing {
		editMorph.wasEditing = false
		if !v.reduceMotion {
			editMorph.until = c.Now().Add(280 * time.Millisecond)
		}
	}
	morphing := editing || (!v.reduceMotion && c.Now().Before(editMorph.until))
	if editMorph.flowing && morphing {
		if lb := frame.LayoutBounds(); lb.H > 0 {
			*natural = lb.H
			frame.Jump("height", lb.H)
		}
	}
	shown := *natural
	pinHeight := morphing || (shown > 0 && !frame.Settled("height"))
	if !pinHeight {
		editMorph.flowing = true
	} else {
		editMorph.flowing = false
		if shown > 0 {
			if v.reduceMotion {
				frame.Jump("height", shown)
			} else {
				shown = frame.AnimateTo("height", shown, n.Animation{Duration: 280 * time.Millisecond, Ease: composerDescentEase})
			}
			frame.Height(shown)
		}
		// Ordinary sends lift their bubble from the composer. Clip only the local
		// editor resize, otherwise that existing flight is cut off at this row.
		if editing || math.Abs(float64(shown-*natural)) > .5 {
			frame.Clip()
		}
	}
	frame.Children(func() {
		row := n.Column(c.Key("user-content")).FillWidth().AlignItems(n.End).Gap(4)
		if pinHeight && *natural > 0 {
			row.Absolute().Left(0).Right(0).Top(0)
		}
		invalidate := c.Services().Invalidate
		row.DrawOver(func(_ *n.Painter, r n.Rect) {
			if math.Abs(float64(*natural-r.H)) > .5 {
				*natural = r.H
				if pinHeight {
					invalidate()
				}
			}
		})
		rowIndex := v.currentTranscriptRow
		// Preserve the message anchor unless an expanded editor would fall
		// behind the independent dock, including after a window resize.
		if editing && *natural > 0 {
			_, height := c.Size()
			fit := n.Local(frame, "fit", func() n.Point { return n.Point{} })
			if fit.X != *natural || fit.Y != height {
				*fit = n.Point{X: *natural, Y: height}
				limit := max(float32(80), height-v.dockHeight-32-*natural)
				if frame.LayoutBounds().Y > limit {
					if state := v.lists[m.SessionID]; state != nil {
						state.ScrollToRow(rowIndex, limit, motionAnimation(c, 280*time.Millisecond))
					}
				}
			}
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
		}
		row.Children(func() {
			if editing {
				v.historyEditor(c, t, item, cancel)
				return
			}
			_, _, goal := goalTagRange(item.Text)
			bubble := n.Column(c.Key("user-surface:"+item.ID)).MaxWidth(676).Padding(userMessagePaddingY, userMessagePaddingX).Gap(8).Background(userBubble(t)).Radius(14).Label("用户消息气泡").Children(func() {
				v.sentQuoteCards(c, t, item)
				if item.Kind == "command" {
					v.commandTagBody(c, item)
				} else if goal || len(item.Skills) > 0 || hasInlineFiles(item.Attachments) {
					v.messageReferenceBody(c, t, item)
				} else if item.Text != "" {
					text := n.RichText(c).FontSize(userMessageFontSize).FixedLineHeight(userMessageLeading).Selectable()
					text.Children(func() { v.userMessageLinks(c, item.Text) })
					v.decoratePlainFind(c, text, item, nil)
				}
				v.historyAttachments(c, t, item)
			})
			if item.Kind == "user" && item.Status == "failed" {
				bubble.Border(1, t.Danger.Alpha(0.28)).Opacity(0.78)
			}
			if v.motionForInput(item.ID) == nil {
				if morphing {
					bubble.Transition(n.ElementTransition{Position: true, Size: true, Colors: true, Duration: 280 * time.Millisecond, Ease: composerDescentEase})
				} else {
					// Keep the shared user-surface transition record registered so
					// entering inline edit still morphs from this bubble, without
					// stacking a 280ms Position+Size ease on top of conversation-pane's
					// sidebar transition.
					bubble.Transition(n.ElementTransition{Colors: true, Duration: -1})
				}
			}
			if item.Kind == "user" {
				editDisabled := preview || v.historyBusy[m.SessionID] || m.Details[m.SessionID].EditItemRestriction(item, m.RunReadiness().Capabilities) != ""
				bubble.ContextMenu(func(menu *n.Menu) {
					if menu.Item("修改并重新开始").Disabled(editDisabled).Chosen() {
						begin()
					}
				})
			}
			v.sentMessageBubble(c, t, bubble, item)
			v.historyMessageActions(c, t, item, preview, begin)
		})
	})
}

func (v *View) historyMessageActions(c *n.Context, t *n.Theme, item domain.Item, preview bool, begin func()) {
	actions := n.Row(c.Key("user-actions:" + item.ID)).Gap(messageFooterGap).Height(24).AlignItems(n.Center).Unselectable().Label("用户消息操作")
	if motion := v.motionForInput(item.ID); motion != nil && (motion.queued || motion.steer || motion.fromNotice) && motion.source.W > 0 && !c.Preferences().ReduceMotion {
		// The action row stays in flow, but becomes visible only as the
		// lifted bubble approaches its final position.
		alpha := min(1, max(0, (motion.progress(c)-.84)/.16))
		if alpha == 0 {
			actions.Invisible()
		} else {
			actions.Opacity(alpha)
		}
	}
	actions.Children(func() {
		font := n.Font{Family: t.Font, Size: 11, Weight: 400}
		status := v.presentedInputStatus(item)
		slot := n.Row(c.Key("sending")).Height(24).AlignItems(n.Center)
		retained := n.Local(slot, "caption", func() string { return status })
		target := float32(0)
		if status != "" {
			*retained, target = status, 1
		}
		alpha := slot.AnimateTo("presence", target, motionAnimation(c, 120*time.Millisecond))
		if alpha == 0 {
			slot.Hidden(true)
		} else {
			// Keep its width until the fade ends so the native exit cannot
			// paint the old caption over the adjacent edit and copy controls.
			slot.Opacity(alpha).Children(func() {
				ink := t.TextMuted
				if *retained == "未送达" {
					ink = t.Danger
				}
				n.Text(c, *retained).FontSize(11).FixedLineHeight(20).TextColor(ink)
			})
		}
		if item.Kind == "user" {
			reason := v.Model.Details[v.Model.SessionID].EditItemRestriction(item, v.Model.RunReadiness().Capabilities)
			tooltip := "修改并重新开始"
			if reason != "" {
				tooltip = reason
			}
			edit := n.ButtonBase(c.Key("edit")).Size(messageFooterActionWidth, 24).Justify(n.Start).Label("修改并重新开始").Tooltip(tooltip).Disabled(preview || v.historyBusy[v.Model.SessionID] || reason != "")
			color := textHoverColor(c, edit, t.TextMuted)
			edit.Children(func() { inlineSymbol(c, footerEditIcon, "消息", font, 14, color) })
			if edit.Clicked() {
				begin()
			}
		}
		copy := n.ButtonBase(c.Key("copy")).Size(messageFooterActionWidth, 24).Justify(n.Start).Label("复制消息").Tooltip("复制消息")
		until := n.Local(copy, "copied-until", func() time.Time { return time.Time{} })
		if copy.Clicked() {
			c.WriteClipboard(v.messageCopyText(item))
			*until = c.Now().Add(2 * time.Second)
		}
		glyph, label := footerCopyIcon, "复制消息"
		if c.Now().Before(*until) {
			glyph, label = footerCheckIcon, "已复制"
			c.After(until.Sub(c.Now()))
		}
		color := textHoverColor(c, copy, t.TextMuted)
		copy.Tooltip(label).Children(func() {
			inlineSymbol(c.Key(label), glyph, "消息", font, 14, color).Label(label).Transition(fadeMotion(c, 120*time.Millisecond))
		})
		stamp, exact := "—", "发送时间未知"
		if item.SentAt != nil {
			local := item.SentAt.Local()
			stamp, exact = local.Format("15:04"), local.Format("2006-01-02 15:04:05")
		}
		if preview {
			exact += " · 等待提交确认"
		}
		width, _ := c.MeasureText(0, n.Span{Text: "00:00", Font: t.Font, Size: 11, Weight: 400, Features: "tnum"})
		clock := n.Row(c.Key("sent-at")).Width(width).Height(20).Gap(0).Justify(n.End).Clip().Label("发送时间：" + stamp).Tooltip(exact)
		shown := n.Local(clock, "value", func() string {
			// The accepted input has a new item ID. Seed its first painted frame
			// from the preview so the native digit transition can cross that boundary.
			if motion := v.historyExit; motion != nil && motion.in.Restart && motion.in.SessionID == v.Model.SessionID && item.ID == "input:"+motion.in.OperationID && motion.item.SentAt != nil {
				return motion.item.SentAt.Local().Format("15:04")
			}
			return stamp
		})
		value := *shown
		if c.Preferences().ReduceMotion {
			value = stamp
		}
		if *shown != stamp {
			*shown = stamp
			c.AnimationFrame()
		}
		animation := motionAnimation(c, 240*time.Millisecond)
		clock.Children(func() {
			for i, digit := range value {
				text := n.Text(c.Key(i), string(digit)).FontFeatures("tnum").FontSize(11).FixedLineHeight(20).TextColor(t.TextMuted)
				if digit != ':' && !c.Preferences().ReduceMotion {
					text.ContentTransition(n.ContentTransition{Numeric: true, Animation: &animation})
				}
			}
		})
	})
}

func (v *View) historyEditor(c *n.Context, t *n.Theme, item domain.Item, cancel func()) {
	m, sid := v.Model, v.Model.SessionID
	key := m.HistoryDraftKey()
	binding := v.composerDocument(c, key)
	edit := m.HistoryEdits[sid]
	exiting := v.historyExit != nil && v.historyExit.in.SessionID == sid
	locked := edit.OperationID != "" || exiting
	bg := t.Background
	if t.Dark {
		bg = t.Surface
	}
	// Keep the bubble's content inset while its surface widens: the editor's
	// one-pixel border must not steal text width or move its first baseline.
	panel := n.Column(c.Key("user-surface:"+item.ID)).FillWidth().MaxWidth(676).Padding(11, 15).Gap(10).Radius(14).Background(bg).Border(1, t.Border).Label("历史消息编辑器").Transition(n.ElementTransition{Position: true, Size: true, Colors: true, Duration: 280 * time.Millisecond, Ease: composerDescentEase})
	panel.Children(func() {
		if !locked {
			v.remoteAttachmentsPanel(c, t, key)
			v.draftAttachmentStripFor(c, t, key, 10)
		} else {
			preview := item
			preview.Skills = nil
			preview.Attachments = nil
			for _, a := range m.Attachments[key] {
				preview.Attachments = append(preview.Attachments, a.Attachment)
			}
			v.historyAttachments(c, t, preview)
		}
		options := richtext.EditorOptions{Label: "编辑历史消息", Font: n.Font{Family: t.Font, Size: 14, Weight: 400}, ReadOnly: locked, PlainText: true, NoMarkdown: true, MaxLines: 12, LineHeight: 24, Theme: &richtext.Theme{Selection: editorSelection(t)}}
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
		input := composerInput{Element: richtext.EditorBase(c.Key("text"), binding.doc, options).FillWidth().MinHeight(24).MaxHeight(320), binding: binding}
		if v.historyFocus == item.ID {
			input.Focus()
			binding.doc.SetSelection(binding.doc.Text().Len(), binding.doc.Text().Len())
			v.historyFocus = ""
		}
		input.Changed()
		v.publishComposer(key, binding)
		if !locked {
			v.diffCommentInputHover(c, t, input)
			v.syncMention(c, input, binding.doc.Text().String())
			v.mentionPopup(c, t, panel, input)
		}

		n.Row(c).AlignSelf(n.Stretch).Margin(0, -4, 0, 0).Gap(messageFooterGap).AlignItems(n.Center).Children(func() {
			n.Spacer(c).Grow(1)
			cancelText := "取消"
			if edit.OperationID != "" {
				cancelText = "关闭编辑"
			}
			if ghost(c, cancelText).Height(28).FontSize(12).Label("取消历史编辑").Disabled(exiting || v.historyBusy[sid]).Clicked() {
				cancel()
			}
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
			fill := t.Accent
			if disabled {
				fill = subtle(t)
			}
			tip := label
			if referenceErr != nil && edit.OperationID == "" {
				tip = referenceErr.Error()
			}
			confirmBtn := controlFeedback(c, n.ButtonBase(c), 14, true).Size(28, 28).Radius(14).TextColor(t.AccentText).Label(label).Tooltip(tip).Disabled(disabled)
			confirmBtn.Background(confirmBtn.AnimateColor("history-confirm-fill", fill, nonMotionAnimation(c, 140*time.Millisecond))).Children(func() {
				n.Icon(c, historyReturnIcon).Size(28.0*14/24, 28.0*14/24)
			})
			if confirmBtn.Clicked() {
				v.collectBindings()
				v.restartHistory()
			}
		})
	})
}

func (v *View) historyAttachments(c *n.Context, t *n.Theme, item domain.Item) {
	regular := false
	for _, a := range item.Attachments {
		regular = regular || !a.InlineReference()
	}
	if !regular {
		return
	}
	n.Row(c).Wrap().Gap(8).Children(func() {
		for _, a := range item.Attachments {
			if a.InlineReference() {
				continue
			}
			var source n.Rect
			button := control(c.Key(a.ID)).Height(64).MaxWidth(220).Padding(6, 8).Radius(7).Background(codeSurface(t)).Label("预览附件：" + a.Name).Children(func() {
				source = v.historyAttachmentContents(c, t, a, v.Model.WorkspaceID).Bounds()
			})
			if button.Clicked() {
				origin := attachmentPreviewOrigin{Radius: 5}
				if !strings.HasPrefix(a.MIME, "image/") {
					source = button.Bounds()
					theme, workspace := *t, v.Model.WorkspaceID
					origin = attachmentPreviewOrigin{Surface: codeSurface(t), Radius: 7, Content: func(c *n.Context) {
						n.Column(c).Fill().Padding(6, 8).Children(func() { v.historyAttachmentContents(c, &theme, a, workspace) })
					}}
				}
				v.openAttachment(a, v.Model.WorkspaceID, source, origin)
			}
		}
	})
}

func (v *View) historyAttachmentContents(c *n.Context, t *n.Theme, a domain.Attachment, workspace string) n.Element {
	var thumbnail n.Element
	n.Row(c).Gap(8).AlignItems(n.Center).Children(func() {
		thumbnail = v.attachmentThumbnail(c, t, a, workspace, 48)
		n.Column(c).Gap(3).Children(func() {
			n.Text(c, a.Name).FontSize(12).SingleLine().MaxWidth(140)
			n.Text(c, attachmentSize(a.Size)).FontSize(11).TextColor(t.TextMuted)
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
