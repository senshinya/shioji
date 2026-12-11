package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

var (
	inlineTagQuoteIcon   = svg("M4.5 7.5a2 2 0 0 1 2-2h2v4.5a3 3 0 0 1-3 3H5M11.5 7.5a2 2 0 0 1 2-2h2v4.5a3 3 0 0 1-3 3H12")
	inlineTagSessionIcon = svg("M4 5.5A1.5 1.5 0 0 1 5.5 4h9A1.5 1.5 0 0 1 16 5.5v6A1.5 1.5 0 0 1 14.5 13H8.5L5 16v-3H5.5A1.5 1.5 0 0 1 4 11.5v-6Z")
)

type quoteSelectionState struct {
	SessionID string
	ItemID    string
	Source    string // "reply" or "plan"
	Text      string
	Anchor    n.Rect
	Pinned    bool
}

type quoteHighlightState struct {
	SessionID string
	ItemID    string
	Start     int
	End       int
	Until     time.Time
}

func isSelectionQuoteAttachment(a domain.Attachment) bool {
	return a.Kind == domain.QuotedExcerptResource && strings.HasPrefix(a.SourcePath, "item:")
}

func (v *View) rememberQuoteExcerpt(attachmentID, text string) {
	text = strings.TrimSpace(text)
	if attachmentID == "" || text == "" {
		return
	}
	if v.quoteExcerpts == nil {
		v.quoteExcerpts = map[string]string{}
	}
	v.quoteExcerpts[attachmentID] = text
}

func (v *View) quoteExcerptText(a domain.Attachment, workspaceID string) string {
	if v.quoteExcerpts != nil {
		if cached := strings.TrimSpace(v.quoteExcerpts[a.ID]); cached != "" {
			return cached
		}
	}
	if v.StatePath != "" && a.ID != "" {
		if p, err := v.staging().Path(workspaceID, a); err == nil {
			if raw, rErr := readSmallQuoteFile(p); rErr == nil {
				if trimmed := strings.TrimSpace(string(raw)); trimmed != "" {
					v.rememberQuoteExcerpt(a.ID, trimmed)
					return trimmed
				}
			}
		}
	}
	name := strings.TrimSpace(strings.TrimPrefix(a.Name, "引用："))
	if name == "" {
		return "引用片段"
	}
	return name
}

// observeQuoteSelection passively observes pointer release on assistant
// replies and plan cards to offer a floating "引用 | 复制" action without
// intercepting native selection or Cmd+C copy behavior.
func (v *View) observeQuoteSelection(el n.Element, item domain.Item, source string) {
	if item.ID == "" {
		return
	}
	sessID := v.Model.SessionID
	if v.quoteSelection != nil && v.quoteSelection.ItemID == item.ID && v.quoteSelection.SessionID == sessID {
		selected := joinSelectedTexts(el.SelectedTexts())
		if utf8.RuneCountInString(selected) >= 2 {
			v.quoteSelection.Text = selected
		} else if !v.quoteSelection.Pinned {
			v.quoteSelection = nil
		}
	} else if selected := joinSelectedTexts(el.SelectedTexts()); utf8.RuneCountInString(selected) >= 2 {
		if v.quoteSelection == nil || v.quoteSelection.ItemID != item.ID {
			r := el.Bounds()
			anchor := n.Rect{X: r.X + r.W/2, Y: r.Y + 4, W: 1, H: 1}
			v.quoteSelection = &quoteSelectionState{
				SessionID: sessID,
				ItemID:    item.ID,
				Source:    source,
				Text:      selected,
				Anchor:    anchor,
			}
		}
	}
	el.ObserveInput(func(ev n.InputEvent) {
		if ev.Kind != n.InputPointerUp {
			return
		}
		v.quoteSelection = &quoteSelectionState{
			SessionID: sessID,
			ItemID:    item.ID,
			Source:    source,
			Anchor:    n.Rect{X: ev.X, Y: ev.Y, W: 1, H: 1},
		}
	})
}

func joinSelectedTexts(parts []n.SelectedText) string {
	var b strings.Builder
	for _, part := range parts {
		text := strings.TrimSpace(part.Text)
		if text == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(text)
	}
	return strings.TrimSpace(b.String())
}

func compactQuoteLabel(text string) string {
	oneLine := strings.Join(strings.Fields(text), " ")
	runes := []rune(oneLine)
	if len(runes) > 28 {
		oneLine = string(runes[:28]) + "…"
	}
	if oneLine == "" {
		return "引用片段"
	}
	r := strings.NewReplacer("/", " ", "\\", " ", "\r", " ", "\n", " ", "\x00", "")
	clean := strings.TrimSpace(r.Replace(oneLine))
	if clean == "" {
		return "引用片段"
	}
	return "引用：" + clean
}

// quoteExcerptToComposer stages the selected assistant/plan excerpt as an
// immutable QuotedExcerptResource card in the active composer quote tray.
func (v *View) quoteExcerptToComposer(sel quoteSelectionState) {
	text := strings.TrimSpace(sel.Text)
	if text == "" {
		return
	}
	v.quoteSelection = nil
	key := v.Model.DraftKey()
	label := compactQuoteLabel(text)
	sourcePath := "item:" + sel.ItemID
	raw := []byte(text)

	if v.Controller != nil && v.StatePath != "" {
		store := v.staging()
		token := v.attachmentPreparationKey(key)
		wsID := v.Model.WorkspaceID
		devID := v.referenceDeviceID()
		if v.attachmentPreparing == nil {
			v.attachmentPreparing = map[string]int{}
		}
		v.attachmentPreparing[token]++
		v.Controller.AttachmentTask(func() app.Update {
			a, err := store.SaveInlineReference(domain.QuotedExcerptResource, label, sourcePath, raw)
			return func(m *app.Model) {
				v.attachmentPreparing[token]--
				if v.attachmentPreparationKey(key) != token {
					return
				}
				if err != nil {
					m.Error = err.Error()
					return
				}
				v.rememberQuoteExcerpt(a.ID, text)
				v.appendAttachments(key, []app.DraftAttachment{{
					Attachment:  a,
					WorkspaceID: wsID,
					DeviceID:    devID,
				}})
				v.focusComposer = true
			}
		})
		return
	}
	// Headless / test fallback when no staging store is attached.
	sum := sha256.Sum256(raw)
	a := domain.Attachment{
		ID:         domain.NewID(),
		Kind:       domain.QuotedExcerptResource,
		Name:       label,
		MIME:       "text/plain",
		Size:       int64(len(raw)),
		SHA256:     hex.EncodeToString(sum[:]),
		SourcePath: sourcePath,
	}
	v.rememberQuoteExcerpt(a.ID, text)
	v.appendAttachments(key, []app.DraftAttachment{{
		Attachment:  a,
		WorkspaceID: v.Model.WorkspaceID,
		DeviceID:    v.referenceDeviceID(),
		Ready:       true,
	}})
	v.focusComposer = true
}

// locateQuotedItem scrolls the conversation back to the quoted item and
// triggers a brief highlight pulse on the quoted range (or full reply head).
func (v *View) locateQuotedItem(itemID string, ref app.DraftAttachment) {
	if itemID == "" {
		return
	}
	sessID := v.Model.SessionID
	detail := v.Model.Details[sessID]
	var target *domain.Item
	for i := range detail.Items {
		if detail.Items[i].ID == itemID {
			target = &detail.Items[i]
			break
		}
	}
	if target == nil {
		v.reportFeedback(app.Feedback{
			ID:        "quote-missing",
			Title:     "未找到引用来源消息",
			Body:      "原消息可能已被历史修改替换或位于未加载的更早历史中",
			Kind:      app.FeedbackInformation,
			Ephemeral: true,
		})
		return
	}
	start, end := 0, min(len(target.Text), 120)
	if excerpt := v.quoteExcerptText(ref.Attachment, ref.WorkspaceID); excerpt != "" {
		if idx := strings.Index(target.Text, excerpt); idx >= 0 {
			start, end = idx, idx+len(excerpt)
		}
	}
	if list := v.lists[sessID]; list != nil {
		rows := v.transcriptRows(detail.Items)
		for idx, row := range rows {
			if row.key == itemID {
				list.ScrollTo(idx+1, n.Center)
				break
			}
		}
	}
	v.quoteHighlight = &quoteHighlightState{
		SessionID: sessID,
		ItemID:    itemID,
		Start:     start,
		End:       end,
		Until:     v.frameTime.Add(2200 * time.Millisecond),
	}
}

func readSmallQuoteFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 64<<10))
}

// syncInlineAttachmentUploads ensures staged QuotedExcerptResource cards/pills
// (which are not rendered in the regular non-inline attachment strip) are
// uploaded to the owning worker automatically.
func (v *View) syncInlineAttachmentUploads() {
	m := v.Model
	if v.Controller == nil || v.StatePath == "" || !m.Connected || m.WorkerMinor < 6 || m.WorkspaceID == "" {
		return
	}
	target, err := m.AttachmentTarget(v.ControllerDirectory(), m.WorkspaceID)
	if err != nil {
		return
	}
	key := m.DraftKey()
	for i, a := range m.Attachments[key] {
		if a.Attachment.Kind != domain.QuotedExcerptResource {
			continue
		}
		ready := a.Ready && a.WorkspaceID == m.WorkspaceID && a.DeviceID == target.DeviceID
		if !ready && a.Error == "" {
			v.uploadDraft(key, i)
		}
	}
}

// draftQuoteTray renders quoted reply excerpts inside the composer above the
// text input. A single quote uses the full 2-line cite-chip card; 2+ quotes
// automatically switch to a compact single-line scrollable list with a header
// and clear-all action so the composer never crowds out the transcript.
func (v *View) draftQuoteTray(c *n.Context, t *n.Theme, key string) float32 {
	drafts := v.composerAttachments(key, v.composerDocuments[key])
	var quotes []app.DraftAttachment
	for _, d := range drafts {
		if isSelectionQuoteAttachment(d.Attachment) {
			quotes = append(quotes, d)
		}
	}
	frame := n.Column(c.Key("draft-quote-tray:" + key)).FillWidth().Clip()
	retained := n.Local(frame, "retained-quotes", func() []app.DraftAttachment { return nil })
	visible := len(quotes) > 0
	if visible {
		*retained = append((*retained)[:0], quotes...)
	}
	display := *retained
	if len(display) == 0 {
		frame.Height(0).Hidden(true)
		return 0
	}
	cardBg := t.Surface
	if t.Dark {
		cardBg = codeSurface(t)
	}
	removeID := ""
	clearAll := false
	gap := frame.AnimateTo("quote-gap", map[bool]float32{true: 4, false: 0}[visible], motionAnimation(c, 180*time.Millisecond))
	frame.Margin(0, 0, gap-4, 0)
	animatedContentHeight(c, frame, visible, 180*time.Millisecond, func() float32 {
		if len(display) == 1 {
			q := display[0]
			itemID := strings.TrimPrefix(q.Attachment.SourcePath, "item:")
			excerpt := v.quoteExcerptText(q.Attachment, q.WorkspaceID)
			n.Column(c.Key("draft-quote-single")).FillWidth().Padding(2, 9, 4, 9).Label("引用片段").Children(func() {
				card := n.Row(c.Key("cite-chip:"+q.Attachment.ID)).FillWidth().Radius(8).Background(cardBg).Border(1, t.Border).Clip().AlignItems(n.Stretch)
				card.Children(func() {
					n.Box(c).Width(2).Shrink(0).Background(t.TextMuted)
					main := control(c.Key("cite-jump:"+q.Attachment.ID), 0).Grow(1).MinWidth(0).Padding(7, 9).Label("定位引用原文").Tooltip("点击定位到原文")
					main.Children(func() {
						n.Column(c).FillWidth().Gap(3).Children(func() {
							n.Row(c).FillWidth().Gap(6).AlignItems(n.Center).Children(func() {
								n.Icon(c, inlineTagQuoteIcon).Size(12, 12).TextColor(t.TextMuted).Shrink(0)
								n.Text(c, "引用回复片段").FontSize(11).FixedLineHeight(15).TextColor(t.TextMuted).SingleLine()
								n.Spacer(c).Grow(1)
								n.Text(c, "点击定位原文").FontSize(11).FixedLineHeight(15).TextColor(t.TextMuted).SingleLine()
							})
							n.Text(c, "“"+excerpt+"”").FillWidth().FontSize(12).FixedLineHeight(17).TextColor(t.Text).MaxLines(2)
						})
					})
					if main.Clicked() {
						v.locateQuotedItem(itemID, q)
					}
					n.Column(c).Padding(5, 6, 5, 0).Justify(n.Start).Children(func() {
						if iconButton(c.Key("cite-rm:"+q.Attachment.ID), closeIcon, "移除引用").Size(22, 22).Clicked() {
							removeID = q.Attachment.ID
						}
					})
				})
			})
		} else {
			n.Column(c.Key("draft-quote-multi")).FillWidth().Padding(2, 9, 4, 9).Gap(5).Label("引用片段列表").Children(func() {
				n.Row(c.Key("cite-tray-head")).FillWidth().Padding(0, 2).Gap(6).AlignItems(n.Center).Children(func() {
					n.Icon(c, inlineTagQuoteIcon).Size(11, 11).TextColor(t.TextMuted).Shrink(0)
					n.Text(c, fmt.Sprintf("已引用 %d 段回复", len(display))).FontSize(11).FontWeight(500).TextColor(t.TextMuted).SingleLine()
					n.Spacer(c).Grow(1)
					clearBtn := control(c.Key("cite-clear-all"), 4).Height(20).PaddingX(5).Radius(4).AlignItems(n.Center).Label("清空全部引用")
					clearBtn.Children(func() {
						n.Text(c, "清空").FontSize(11).TextColor(t.TextMuted).SingleLine()
					})
					if clearBtn.Clicked() {
						clearAll = true
					}
				})
				n.Scroll(c.Key("cite-tray-scroll")).FillWidth().MaxHeight(104).Children(func() {
					n.Column(c.Key("cite-tray-list")).FillWidth().Gap(4).Children(func() {
						for _, q := range display {
							q := q
							itemID := strings.TrimPrefix(q.Attachment.SourcePath, "item:")
							excerpt := v.quoteExcerptText(q.Attachment, q.WorkspaceID)
							row := n.Row(c.Key("cite-row:"+q.Attachment.ID)).FillWidth().Height(28).Radius(6).Background(cardBg).Border(1, t.Border).Clip().
								AlignItems(n.Stretch).Transition(disclosureMotion(c, 160*time.Millisecond))
							row.Children(func() {
								n.Box(c).Width(2).Shrink(0).Background(t.TextMuted)
								main := control(c.Key("cite-jump:"+q.Attachment.ID), 0).Grow(1).MinWidth(0).Padding(0, 8).AlignItems(n.Center).Justify(n.Start).Label("定位引用原文").Tooltip("点击定位到原文：" + excerpt)
								main.Children(func() {
									n.Text(c, "“"+excerpt+"”").FillWidth().FontSize(12).FixedLineHeight(16).TextColor(t.Text).SingleLine().Ellipsis("…")
								})
								if main.Clicked() {
									v.locateQuotedItem(itemID, q)
								}
								n.Row(c).Padding(0, 4, 0, 0).AlignItems(n.Center).Children(func() {
									if iconButton(c.Key("cite-rm:"+q.Attachment.ID), closeIcon, "移除引用").Size(20, 20).Clicked() {
										removeID = q.Attachment.ID
									}
								})
							})
						}
					})
				})
			})
		}
		return 0
	})

	if clearAll {
		v.Model.Attachments[key] = slices.DeleteFunc(slices.Clone(v.Model.Attachments[key]), func(a app.DraftAttachment) bool {
			return isSelectionQuoteAttachment(a.Attachment)
		})
	} else if removeID != "" {
		v.Model.Attachments[key] = slices.DeleteFunc(slices.Clone(v.Model.Attachments[key]), func(a app.DraftAttachment) bool {
			return a.Attachment.ID == removeID
		})
	}
	if !visible && frame.LayoutBounds().H == 0 {
		*retained = nil
	}
	return max(0, frame.LayoutBounds().H+gap-4)
}

// sentQuoteCards renders selection-quoted excerpts nested cleanly at the top
// of a sent user message bubble, with click-to-jump and folding when >2 quotes.
func (v *View) sentQuoteCards(c *n.Context, t *n.Theme, item domain.Item) {
	var quotes []domain.Attachment
	for _, a := range item.Attachments {
		if isSelectionQuoteAttachment(a) {
			quotes = append(quotes, a)
		}
	}
	if len(quotes) == 0 {
		return
	}
	expanded := v.expandedSentQuotes != nil && v.expandedSentQuotes[item.ID]
	baseQuotes := quotes
	var extraQuotes []domain.Attachment
	if len(quotes) > 2 {
		baseQuotes = quotes[:2]
		extraQuotes = quotes[2:]
	}
	wsID := v.Model.WorkspaceID
	if detail, ok := v.Model.Details[v.Model.SessionID]; ok && detail.Session.WorkspaceID != "" {
		wsID = detail.Session.WorkspaceID
	}
	renderQuoteCard := func(a domain.Attachment) {
		itemID := strings.TrimPrefix(a.SourcePath, "item:")
		excerpt := v.quoteExcerptText(a, wsID)
		box := control(c.Key("sent-q:"+a.ID), 7).FillWidth().Radius(7).Background(t.Background).Border(1, t.Border).Clip().Label("跳转到引用原文").Tooltip("点击定位到原文")
		box.Children(func() {
			n.Row(c).FillWidth().AlignItems(n.Stretch).Children(func() {
				n.Box(c).Width(2).Shrink(0).Background(t.TextMuted)
				n.Column(c).Grow(1).MinWidth(0).Padding(6, 9).Gap(2).Children(func() {
					n.Row(c).FillWidth().Gap(5).AlignItems(n.Center).Children(func() {
						n.Icon(c, inlineTagQuoteIcon).Size(11, 11).TextColor(t.TextMuted).Shrink(0)
						n.Text(c, "引用回复片段").FontSize(11).FixedLineHeight(15).TextColor(t.TextMuted).SingleLine()
						n.Spacer(c).Grow(1)
						n.Text(c, "↗ 跳转").FontSize(11).FixedLineHeight(15).TextColor(t.TextMuted).SingleLine()
					})
					n.Text(c, "“"+excerpt+"”").FillWidth().FontSize(12).FixedLineHeight(17).TextColor(t.TextMuted).MaxLines(2)
				})
			})
		})
		if box.Clicked() {
			v.locateQuotedItem(itemID, app.DraftAttachment{Attachment: a, WorkspaceID: wsID})
		}
	}
	n.Column(c.Key("sent-quotes:"+item.ID)).FillWidth().Gap(6).Children(func() {
		for _, a := range baseQuotes {
			renderQuoteCard(a)
		}
		if len(extraQuotes) > 0 && expanded {
			n.Column(c.Key("sent-q-extra:"+item.ID)).FillWidth().Gap(6).Clip().
				Transition(disclosureMotion(c, 180*time.Millisecond)).Children(func() {
				for _, a := range extraQuotes {
					renderQuoteCard(a)
				}
			})
		}
		if len(extraQuotes) > 0 {
			label := fmt.Sprintf("还有 %d 条引用（展开）", len(extraQuotes))
			targetAngle := float32(0)
			if expanded {
				label = "收起额外引用"
				targetAngle = 180
			}
			toggle := control(c.Key("sent-q-more:"+item.ID), 4).Height(22).PaddingX(4).AlignSelf(n.Start).Label(label)
			angle := toggle.AnimateTo("sent-q-chev", targetAngle, motionAnimation(c, 160*time.Millisecond))
			toggle.Children(func() {
				n.Row(c).Gap(4).AlignItems(n.Center).Children(func() {
					n.Icon(c, latestIcon).Size(12, 12).Transform(n.Rotation(angle)).TextColor(t.TextMuted)
					n.Text(c, label).FontSize(11.5).TextColor(t.TextMuted).SingleLine()
				})
			})
			if toggle.Clicked() {
				if v.expandedSentQuotes == nil {
					v.expandedSentQuotes = map[string]bool{}
				}
				v.expandedSentQuotes[item.ID] = !expanded
			}
		}
	})
}

// selectionQuoteOverlay renders the compact floating "引用 | 复制" toolbar near
// the active text selection inside an assistant reply or plan card.
func (v *View) selectionQuoteOverlay(c *n.Context, t *n.Theme) {
	n.Overlay(c.Key("selection-quote-overlay"), func() {
		sel := v.quoteSelection
		if sel == nil {
			return
		}
		if sel.SessionID != v.Model.SessionID || strings.TrimSpace(sel.Text) == "" {
			v.quoteSelection = nil
			return
		}
		w, h := c.Size()
		barW, barH := float32(126), float32(30)
		x := min(max(12, sel.Anchor.X-barW/2), max(12, w-barW-12))
		y := sel.Anchor.Y - barH - 8
		if y < 56 {
			y = min(h-barH-12, sel.Anchor.Y+14)
		}
		bar := n.Row(c.Key(fmt.Sprintf("quote-bar:%s", sel.ItemID))).
			Absolute().Left(x).Top(y).Height(barH).Padding(3).Gap(2).
			Radius(7).Background(raised(t)).Border(1, t.Border).
			Shadow(0, 6, 18, 0, n.RGBA(0, 0, 0, .16)).
			AlignItems(n.Center).Label("选区操作").
			Transition(liftFadeMotion(c, 140*time.Millisecond, 110*time.Millisecond, 4, 4))
		if bar.OverlayShortcut(0, n.KeyEscape) {
			v.quoteSelection = nil
			return
		}
		bar.Children(func() {
			quoteBtn := control(c.Key("quote-act:"+sel.ItemID), 4).
				Height(24).PaddingX(8).Radius(4).Gap(5).
				AlignItems(n.Center).Justify(n.Center).
				Label("引用选中内容到输入框").Tooltip("引用选中内容到输入框")
			quoteBtn.Children(func() {
				n.Icon(c, inlineTagQuoteIcon).Size(13, 13).TextColor(t.Text)
				n.Text(c, "引用").FontSize(12).FontWeight(500).TextColor(t.Text).SingleLine()
			})
			if quoteBtn.Clicked() {
				v.quoteExcerptToComposer(*sel)
			}
			n.Box(c).Size(1, 14).MarginX(2).Background(t.Border)
			copyBtn := control(c.Key("copy-act:"+sel.ItemID), 4).
				Height(24).PaddingX(8).Radius(4).Gap(5).
				AlignItems(n.Center).Justify(n.Center).
				Label("复制选中内容").Tooltip("复制选中内容")
			copyBtn.Children(func() {
				n.Icon(c, copyReplyIcon).Size(13, 13).TextColor(t.Text)
				n.Text(c, "复制").FontSize(12).FontWeight(400).TextColor(t.Text).SingleLine()
			})
			if copyBtn.Clicked() {
				c.WriteClipboard(sel.Text)
				v.quoteSelection = nil
			}
		})
	})
}
