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

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/app"
	"shioji/internal/domain"
)

var (
	inlineTagQuoteIcon   = svg("M4.5 7.5a2 2 0 0 1 2-2h2v4.5a3 3 0 0 1-3 3H5M11.5 7.5a2 2 0 0 1 2-2h2v4.5a3 3 0 0 1-3 3H12")
	inlineTagSessionIcon = svg("M4 5.5A1.5 1.5 0 0 1 5.5 4h9A1.5 1.5 0 0 1 16 5.5v6A1.5 1.5 0 0 1 14.5 13H8.5L5 16v-3H5.5A1.5 1.5 0 0 1 4 11.5v-6Z")
)

type quoteSelectionState struct {
	SessionID  string
	ItemID     string
	Source     string // "reply" or "plan"
	Text       string
	Anchor     n.Rect
	TopLine    n.Rect
	BottomLine n.Rect
	Scope      n.Element
	List       *transcriptList
	Pinned     bool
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

// observeQuoteSelection passively observes completed text selection on
// assistant replies and plan cards to offer a floating "引用 | 复制" action
// without intercepting native selection or Cmd+C copy behavior.
func (v *View) observeQuoteSelection(el n.Element, item domain.Item, source string) {
	if item.ID == "" {
		return
	}
	sessID := v.Model.SessionID
	dismiss := func() {
		if sel := v.quoteSelection; sel != nil && sel.Scope == el && !sel.Pinned {
			v.quoteSelection = nil
			v.bump(v.signals().overlayRev)
		}
	}
	// A title-bar drag hides the highlight without changing SelectedTexts.
	el.OnFocusLeave(dismiss)
	// Virtualization can recycle the row without sending a focus-leave event.
	n.OnCleanup(dismiss)
	n.Effect(func() {
		if !el.Valid() || v.Model.SessionID != sessID {
			return
		}
		parts := el.SelectedTexts()
		// Sample focus only when the selection changes. Restoring keyboard
		// focus to a remounted row must not reopen a dismissed toolbar.
		if el.Selecting() || len(parts) == 0 || !n.Untrack(el.FocusWithin) {
			dismiss()
			return
		}
		// Use the same ranges and Markdown separators as keyboard Copy.
		raw, err := markdown.CopyData(parts).Read(transfer.Text)
		selected := string(raw)
		if err != nil || strings.TrimSpace(selected) == "" {
			dismiss()
			return
		}
		bounds, topLine, bottomLine, ok := selectionGeometry(parts, n.Rect{})
		if !ok {
			dismiss()
			return
		}
		if cur := v.quoteSelection; cur != nil && cur.Scope == el &&
			cur.Text == selected && cur.Anchor == bounds && cur.TopLine == topLine && cur.BottomLine == bottomLine {
			return
		}
		v.quoteSelection = &quoteSelectionState{
			SessionID:  sessID,
			ItemID:     item.ID,
			Source:     source,
			Text:       selected,
			Anchor:     bounds,
			TopLine:    topLine,
			BottomLine: bottomLine,
			Scope:      el,
			List:       v.lists[sessID],
		}
		v.bump(v.signals().overlayRev)
	})
}

func unionRects(a, b n.Rect) n.Rect {
	if a.W <= 0 || a.H <= 0 {
		return b
	}
	if b.W <= 0 || b.H <= 0 {
		return a
	}
	minX := min(a.X, b.X)
	minY := min(a.Y, b.Y)
	maxX := max(a.X+a.W, b.X+b.W)
	maxY := max(a.Y+a.H, b.Y+b.H)
	return n.Rect{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}
}

// selectionGeometry computes the actual window-space DIP bounding boxes of the
// selected text runes, clipped to the reading area when supplied.
func selectionGeometry(parts []n.SelectedText, viewport n.Rect) (bounds, topLine, bottomLine n.Rect, ok bool) {
	var boxes []n.Rect
	for _, part := range parts {
		if strings.TrimSpace(part.Text) == "" || !part.Element.Valid() {
			continue
		}
		rects := part.Element.TextRangeRects(part.Start, part.End)
		b, lb := part.Element.Bounds(), part.Element.LayoutBounds()
		for _, r := range rects {
			r.X += b.X - lb.X
			r.Y += b.Y - lb.Y
			if !viewport.Empty() {
				r = r.Intersect(viewport)
			}
			if !r.Empty() {
				boxes = append(boxes, r)
			}
		}
	}
	if len(boxes) == 0 {
		return n.Rect{}, n.Rect{}, n.Rect{}, false
	}
	for _, r := range boxes {
		bounds = unionRects(bounds, r)
	}
	topCutoff := bounds.Y + 4
	bottomCutoff := bounds.Y + bounds.H - 4
	for _, r := range boxes {
		if r.Y <= topCutoff {
			topLine = unionRects(topLine, r)
		}
		if r.Y+r.H >= bottomCutoff {
			bottomLine = unionRects(bottomLine, r)
		}
	}
	if topLine.W <= 0 {
		topLine = bounds
	}
	if bottomLine.W <= 0 {
		bottomLine = bounds
	}
	return bounds, topLine, bottomLine, true
}

func placeSelectionQuoteBar(bounds, topLine, bottomLine, viewport n.Rect, winW, winH, barW, barH float32) (x, y float32, visible bool) {
	if bounds.Empty() {
		return 0, 0, false
	}
	if topLine.W <= 0 {
		topLine = bounds
	}
	if bottomLine.W <= 0 {
		bottomLine = bounds
	}
	minX, maxX := float32(12), max(float32(12), winW-12)
	minY, maxY := float32(56), max(float32(56), winH-12)
	const gap = float32(8)
	if !viewport.Empty() {
		if bounds.Intersect(viewport).Empty() {
			return 0, 0, false
		}
		minX, maxX = max(minX, viewport.X+gap), min(maxX, viewport.X+viewport.W-gap)
		minY, maxY = max(minY, viewport.Y+gap), min(maxY, viewport.Y+viewport.H-gap)
	}
	if maxX-minX < barW || maxY-minY < barH {
		return 0, 0, false
	}
	aboveY := topLine.Y - barH - gap
	belowY := bottomLine.Y + bottomLine.H + gap
	switch {
	case aboveY >= minY && topLine.Y <= maxY:
		x = topLine.X + topLine.W/2 - barW/2
		y = aboveY
	case belowY+barH <= maxY && bottomLine.Y+bottomLine.H >= minY:
		x = bottomLine.X + bottomLine.W/2 - barW/2
		y = belowY
	default:
		x = bounds.X + bounds.W/2 - barW/2
		y = minY
	}
	x = min(max(minX, x), max(minX, maxX-barW))
	y = min(max(minY, y), max(minY, maxY-barH))
	return x, y, true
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
		v.attachmentPreparing["quote:"+token]++
		v.Controller.AttachmentTask(func() app.Update {
			a, err := store.SaveInlineReference(domain.QuotedExcerptResource, label, sourcePath, raw)
			return func(m *app.Model) {
				v.attachmentPreparing["quote:"+token]--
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
	if list := v.lists[sessID]; list != nil && list.el != nil {
		rows := v.transcriptRows(detail.Items)
		for idx, row := range rows {
			if row.key == itemID {
				list.el.ScrollTo(idx+1, s.Center)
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
	v.bump(v.signals().findRev)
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

var quoteCardBg = s.LightDark(s.Palette.Surface, colorCodeSurface)

// draftQuoteTray renders quoted reply excerpts inside the composer above the
// text input. A single quote uses the full 2-line cite-chip card; 2+ quotes
// automatically switch to a compact single-line scrollable list with a header
// and clear-all action so the composer never crowds out the transcript.
func (v *View) draftQuoteTrayReactive(_ *n.Theme, key string) func() float32 {
	sig := v.signals()
	// A receipt, upload or keystroke must not remount unchanged cards.
	// Keep the last displayed quotes while the tray clips them on exit.
	visible := n.NewSignal(false)
	shown := n.NewSignalFunc([]app.DraftAttachment(nil), nil)
	n.WatchFunc(func() []app.DraftAttachment {
		sig.composerRev.Get()
		var quotes []app.DraftAttachment
		for _, d := range v.composerAttachments(key, v.composerDocuments[key]) {
			if isSelectionQuoteAttachment(d.Attachment) {
				quotes = append(quotes, d)
			}
		}
		return quotes
	}, func(quotes, _ []app.DraftAttachment) {
		if len(quotes) > 0 {
			shown.Set(quotes)
		}
		visible.Set(len(quotes) > 0)
	}, func(a, b []app.DraftAttachment) bool {
		return slices.EqualFunc(a, b, func(a, b app.DraftAttachment) bool {
			return a.Attachment.ID == b.Attachment.ID
		})
	})

	// Include the composer's gap in the same reveal as the card.
	const gap = 4
	frame := n.Column().Key("draft-quote-tray:"+key).Style(s.Width(s.Fill), s.Overflow(s.Clip), s.MarginBottom(-gap))
	height := animatedContentHeight(frame, visible.Get, 180*time.Millisecond, func() {
		n.DynamicOn(func() string {
			if quotes := shown.Get(); len(quotes) == 1 {
				return quotes[0].Attachment.ID
			}
			return ""
		}, func(singleID string) {
			if singleID != "" {
				q := shown.Peek()[0]
				itemID := strings.TrimPrefix(q.Attachment.SourcePath, "item:")
				excerpt := v.quoteExcerptText(q.Attachment, q.WorkspaceID)
				n.Column().Key("draft-quote-single").Style(s.Width(s.Fill), s.Padding(2, 9, 4+gap, 9)).Label("引用片段").Children(func() {
					card := n.Row().Key("cite-chip:"+q.Attachment.ID).Style(s.Width(s.Fill), s.Radius(8), s.Background(quoteCardBg), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Overflow(s.Clip), s.Align(s.Stretch))
					card.Children(func() {
						n.Box().Style(s.Width(2), s.NoShrink(true), s.Background(s.Palette.TextMuted))
						main := control(0).Style(s.Grow(1), s.MinWidth(0), s.Padding(7, 9)).Label("定位引用原文").Tooltip("点击定位到原文")
						main.Children(func() {
							n.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
								n.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
									n.Icon(inlineTagQuoteIcon).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
									n.Text("引用回复片段").Style(s.FontSize(11), s.FixedLineHeight(15), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
									n.Spacer().Style(s.Grow(1))
									n.Text("点击定位原文").Style(s.FontSize(11), s.FixedLineHeight(15), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
								})
								n.Text("“"+excerpt+"”").Style(s.Width(s.Fill), s.FontSize(12), s.FixedLineHeight(17), s.TextColor(s.Palette.Text), s.MaxLines(2))
							})
						})
						main.OnClick(func() {
							v.locateQuotedItem(itemID, q)
						})
						n.Column().Style(s.Padding(5, 6, 5, 0), s.Justify(s.Start)).Children(func() {
							iconButton(closeIcon, "移除引用").Style(s.Width(22), s.Height(22)).OnClick(func() {
								v.Model.Attachments[key] = slices.DeleteFunc(slices.Clone(v.Model.Attachments[key]), func(a app.DraftAttachment) bool {
									return a.Attachment.ID == q.Attachment.ID
								})
								v.Sync()
							})
						})
					})
				})
			} else {
				n.Column().Key("draft-quote-multi").Style(s.Width(s.Fill), s.Padding(2, 9, 4+gap, 9), s.Gap(5)).Label("引用片段列表").Children(func() {
					n.Row().Key("cite-tray-head").Style(s.Width(s.Fill), s.Padding(0, 2), s.Gap(6), s.Align(s.Center)).Children(func() {
						n.Icon(inlineTagQuoteIcon).Style(s.Width(11), s.Height(11), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
						n.Text(func() string { return fmt.Sprintf("已引用 %d 段回复", len(shown.Get())) }).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
						n.Spacer().Style(s.Grow(1))
						clearBtn := control(4).Style(s.Height(20), s.Padding(0, 5, 0, 5), s.Radius(4), s.Align(s.Center)).Label("清空全部引用")
						clearBtn.Children(func() {
							n.Text("清空").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
						})
						clearBtn.OnClick(func() {
							v.Model.Attachments[key] = slices.DeleteFunc(slices.Clone(v.Model.Attachments[key]), func(a app.DraftAttachment) bool {
								return isSelectionQuoteAttachment(a.Attachment)
							})
							v.Sync()
						})
					})
					n.ScrollView().Key("cite-tray-scroll").Style(s.Width(s.Fill), s.MaxHeight(104)).Children(func() {
						n.Column().Key("cite-tray-list").Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
							n.For(shown.Get, func(q app.DraftAttachment) string { return q.Attachment.ID }, func(q app.DraftAttachment) {
								itemID := strings.TrimPrefix(q.Attachment.SourcePath, "item:")
								excerpt := v.quoteExcerptText(q.Attachment, q.WorkspaceID)
								row := n.Row().Key("cite-row:"+q.Attachment.ID).Style(
									s.Width(s.Fill),
									s.Height(28),
									s.Radius(6),
									s.Background(quoteCardBg),
									s.BorderWidth(1),
									s.BorderColor(s.Palette.Border),
									s.Overflow(s.Clip),
									s.Align(s.Stretch),
									n.Animate(&n.Transition{Position: true, Animation: motionAnimation(180 * time.Millisecond)}),
								)
								row.Children(func() {
									n.Box().Style(s.Width(2), s.NoShrink(true), s.Background(s.Palette.TextMuted))
									main := control(0).Style(s.Grow(1), s.MinWidth(0), s.Padding(0, 8), s.Align(s.Center), s.Justify(s.Start)).Label("定位引用原文").Tooltip("点击定位到原文：" + excerpt)
									main.Children(func() {
										n.Text("“"+excerpt+"”").Style(s.Width(s.Fill), s.FontSize(12), s.FixedLineHeight(16), s.TextColor(s.Palette.Text), s.SingleLine(true), s.Ellipsis("…"))
									})
									main.OnClick(func() {
										v.locateQuotedItem(itemID, q)
									})
									n.Row().Style(s.Padding(0, 4, 0, 0), s.Align(s.Center)).Children(func() {
										iconButton(closeIcon, "移除引用").Style(s.Width(20), s.Height(20)).OnClick(func() {
											v.Model.Attachments[key] = slices.DeleteFunc(slices.Clone(v.Model.Attachments[key]), func(a app.DraftAttachment) bool {
												return a.Attachment.ID == q.Attachment.ID
											})
											v.Sync()
										})
									})
								})
							})
						})
					})
				})
			}
		})
	})
	return func() float32 {
		sig.composerRev.Get()
		if !frame.Valid() {
			return 0
		}
		return height.ShownHeight()
	}
}

// sentQuoteCards renders selection-quoted excerpts nested cleanly at the top
// of a sent user message bubble, with click-to-jump and folding when >2 quotes.
func (v *View) sentQuoteCards(_ *n.Theme, item domain.Item) {
	var quotes []domain.Attachment
	for _, a := range item.Attachments {
		if isSelectionQuoteAttachment(a) {
			quotes = append(quotes, a)
		}
	}
	if len(quotes) == 0 {
		return
	}
	expandedSig := n.NewSignal(v.expandedSentQuotes != nil && v.expandedSentQuotes[item.ID])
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
		att := a
		itemID := strings.TrimPrefix(att.SourcePath, "item:")
		excerpt := v.quoteExcerptText(att, wsID)
		box := control(7).Key("sent-q:"+att.ID).Style(s.Width(s.Fill), s.Radius(7), s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Overflow(s.Clip)).Label("跳转到引用原文").Tooltip("点击定位到原文")
		box.Children(func() {
			n.Row().Style(s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
				n.Box().Style(s.Width(2), s.NoShrink(true), s.Background(s.Palette.TextMuted))
				n.Column().Style(s.Grow(1), s.MinWidth(0), s.Padding(6, 9), s.Gap(2)).Children(func() {
					n.Row().Style(s.Width(s.Fill), s.Gap(5), s.Align(s.Center)).Children(func() {
						n.Icon(inlineTagQuoteIcon).Style(s.Width(11), s.Height(11), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
						n.Text("引用回复片段").Style(s.FontSize(11), s.FixedLineHeight(15), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
						n.Spacer().Style(s.Grow(1))
						n.Text("↗ 跳转").Style(s.FontSize(11), s.FixedLineHeight(15), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
					})
					n.Text("“"+excerpt+"”").Style(s.Width(s.Fill), s.FontSize(12), s.FixedLineHeight(17), s.TextColor(s.Palette.TextMuted), s.MaxLines(2))
				})
			})
		})
		box.OnClick(func() {
			v.locateQuotedItem(itemID, app.DraftAttachment{Attachment: att, WorkspaceID: wsID})
		})
	}
	n.Column().Key("sent-quotes:"+item.ID).Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		for _, a := range baseQuotes {
			renderQuoteCard(a)
		}
		if len(extraQuotes) > 0 {
			n.Show(expandedSig.Get, func() {
				n.Column().Key("sent-q-extra:"+item.ID).Style(s.Width(s.Fill), s.Gap(6), s.Overflow(s.Clip), disclosureStyle(180*time.Millisecond)).Children(func() {
					for _, a := range extraQuotes {
						renderQuoteCard(a)
					}
				})
			})
			labelFn := func() string {
				if expandedSig.Get() {
					return "收起额外引用"
				}
				return fmt.Sprintf("还有 %d 条引用（展开）", len(extraQuotes))
			}
			toggle := control(4).Style(s.Height(22), s.Padding(0, 4, 0, 4), s.AlignSelf(s.Start)).Label(labelFn)
			toggle.Children(func() {
				n.Row().Style(s.Gap(4), s.Align(s.Center)).Children(func() {
					n.Icon(latestIcon).Style(
						s.Width(12),
						s.Height(12),
						s.TextColor(s.Palette.TextMuted),
						s.Rotate(func() float32 {
							if expandedSig.Get() {
								return 180
							}
							return 0
						}),
						n.Animate(&n.Transition{Animation: motionAnimation(160 * time.Millisecond), Pose: true}),
					)
					n.Text(labelFn).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				})
			})
			toggle.OnClick(func() {
				next := !expandedSig.Peek()
				if v.expandedSentQuotes == nil {
					v.expandedSentQuotes = map[string]bool{}
				}
				v.expandedSentQuotes[item.ID] = next
				expandedSig.Set(next)
			})
		}
	})
}

// selectionQuoteOverlay renders the compact floating "引用 | 复制" toolbar near
// the active text selection inside an assistant reply or plan card.
func (v *View) selectionQuoteOverlay(_ *n.Theme) {
	c := n.Current()
	n.Overlay(func() {
		n.Dynamic(func() {
			_ = v.signals().overlayRev.Get()
			sel := v.quoteSelection
			if sel == nil {
				return
			}
			if sel.SessionID != v.Model.SessionID || strings.TrimSpace(sel.Text) == "" {
				v.quoteSelection = nil
				return
			}
			size := c.Size()
			barW, barH := float32(132), float32(30)
			type quoteBarPose struct {
				x, y    float32
				visible bool
			}
			posMemo := n.NewMemo(func() quoteBarPose {
				sz := size.Get()
				bounds, topLine, bottomLine := sel.Anchor, sel.TopLine, sel.BottomLine
				var viewport n.Rect
				if !sel.Pinned {
					if !sel.Scope.FocusWithin() || sel.List == nil || sel.List.el == nil || !sel.List.el.Valid() {
						return quoteBarPose{}
					}
					_ = sel.List.scroll.Y()
					_ = sel.List.el.Size().Get()
					// Both fixed surfaces paint over the scrolling transcript.
					viewport = sel.List.el.Bounds()
					viewport.Y += mainToolbarHeight
					viewport.H -= mainToolbarHeight + v.dockHeight + 8
					if viewport.Empty() {
						return quoteBarPose{}
					}
					var ok bool
					bounds, topLine, bottomLine, ok = selectionGeometry(sel.Scope.SelectedTexts(), viewport)
					if !ok {
						return quoteBarPose{}
					}
				}
				x, y, visible := placeSelectionQuoteBar(bounds, topLine, bottomLine, viewport, sz.Width, sz.Height, barW, barH)
				return quoteBarPose{x: x, y: y, visible: visible}
			})
			snap := *sel
			n.Show(func() bool { return posMemo.Get().visible }, func() {
				bar := n.Row().Key(fmt.Sprintf("quote-bar:%s", sel.ItemID)).
					Style(
						overlayHitArea,
						s.Position(s.Absolute),
						s.Left(func() s.Length { return s.Px(posMemo.Get().x) }),
						s.Top(func() s.Length { return s.Px(posMemo.Get().y) }),
						s.Height(barH),
						s.Padding(3),
						s.Gap(2),
						s.Radius(7),
						s.Background(colorRaised),
						s.BorderWidth(1),
						s.BorderColor(s.Palette.Border),
						s.Shadow(s.BoxShadow{X: 0, Y: 6, Blur: 18, Spread: 0, Color: s.RGBA(0, 0, 0, .16)}),
						s.Align(s.Center),
						liftFadeStyle(140*time.Millisecond, 110*time.Millisecond, 4, 4),
					).Label("选区操作")
				bar.OverlayShortcut(0, n.KeyEscape, func() {
					v.quoteSelection = nil
					v.bump(v.signals().overlayRev)
				})
				bar.Children(func() {
					quoteBtn := control(4).KeepFocus().
						Style(s.Height(24), s.Padding(0, 8, 0, 8), s.Radius(4), s.Gap(5), s.Align(s.Center), s.Justify(s.Center)).
						Label("引用选中内容到输入框").Tooltip("引用选中内容到输入框")
					quoteBtn.Children(func() {
						n.Icon(inlineTagQuoteIcon).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.Text))
						n.Text("引用").Style(s.FontSize(12), s.FontWeight(500), s.TextColor(s.Palette.Text), s.SingleLine(true))
					})
					quoteBtn.OnClick(func() {
						v.quoteExcerptToComposer(snap)
						v.Sync()
					})
					n.Box().Style(s.Width(1), s.Height(14), s.Margin(0, 2, 0, 2), s.Background(s.Palette.Border))
					copyBtn := control(4).KeepFocus().
						Style(s.Height(24), s.Padding(0, 8, 0, 8), s.Radius(4), s.Gap(5), s.Align(s.Center), s.Justify(s.Center)).
						Label("复制选中内容").Tooltip("复制选中内容")
					copyBtn.Children(func() {
						n.Icon(copyReplyIcon).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.Text))
						n.Text("复制").Style(s.FontSize(12), s.FontWeight(400), s.TextColor(s.Palette.Text), s.SingleLine(true))
					})
					copyBtn.OnClick(func() {
						c.WriteClipboard(snap.Text)
						v.quoteSelection = nil
						v.bump(v.signals().overlayRev)
					})
				})
			})
		})
	})
}
