package ui

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

type findEntry struct {
	id, text string
	count    int
	order    int64
	loaded   bool
}
type findTarget struct {
	id         string
	start, end int
}

type findMode uint8

const (
	findClosed findMode = iota
	findLocal
	findPassive
)

type findPlacement uint8

const (
	findNeedsGeometry findPlacement = iota
	findNeedsReveal
	findPositioned
	findAwaitingHistory
)

type conversationFind struct {
	remote          *historyFind
	mode            findMode
	placement       findPlacement
	focus           bool // One-shot focus effect, not the search lifecycle.
	query, compiled string
	needle          string
	cache           map[string]findEntry
	entries         []findEntry
	total, current  int
	lastDirection   int
	target          findTarget
	result          domain.SearchResult
	geometry        n.Rect
	pendingBox      n.Rect
	pendingVersion  uint64
	matchOffsetY    float32
	hasOffset       bool
	snapReveal      bool
	version         uint64
	settle, started time.Time
}

func (s *conversationFind) rearm() {
	s.placement, s.started, s.geometry = findNeedsReveal, time.Time{}, n.Rect{}
	s.pendingBox, s.pendingVersion, s.matchOffsetY, s.hasOffset = n.Rect{}, 0, 0, false
	s.version++
}

func (s *conversationFind) cancelPending() {
	if s.placement == findAwaitingHistory {
		s.placement = findNeedsGeometry
	}
}

func (v *View) findState() *conversationFind {
	if v.finds == nil {
		v.finds = map[string]*conversationFind{}
	}
	sid := v.Model.SessionID
	if v.finds[sid] == nil {
		v.finds[sid] = &conversationFind{current: -1}
	}
	return v.finds[sid]
}

func (v *View) openConversationFind() {
	if v.Model.SessionID == "" || v.devices || v.loadingBlocksComposer() {
		return
	}
	s := v.findState()
	s.mode, s.focus = findLocal, true
	if s.target.id != "" {
		s.rearm()
	}
}

func (v *View) closeConversationFindFor(sid string) {
	if sid == "" || v.finds == nil {
		return
	}
	s := v.finds[sid]
	if s == nil {
		return
	}
	if s.remote != nil && s.remote.cancel != nil {
		s.remote.cancel()
	}
	s.remote = nil
	s.mode = findClosed
	s.placement = findNeedsGeometry
	s.target = findTarget{}
	s.result = domain.SearchResult{}
	s.current = -1
	s.started = time.Time{}
	s.version++
}

func (v *View) closeConversationFind() {
	v.closeConversationFindFor(v.Model.SessionID)
	v.focusComposer = true
}

func (v *View) visibleLocalFindText(item domain.Item, inSpan bool, groupKey string) (string, bool) {
	if domain.HookNotice(item) || domain.HistorySpacer(item) {
		return "", false
	}
	sid := v.Model.SessionID
	switch item.Kind {
	case "user":
		if item.Text == "" {
			return "", false
		}
		return item.Text, true
	case "assistant":
		if item.PlanProposal != nil || domain.BrowserCompleteDirective(item.Text) {
			return "", false
		}
		text := item.Text
		if len(item.Questions) > 0 {
			text = assistantQuestionPreamble(item)
		}
		if text == "" {
			return "", false
		}
		return text, true
	case "tool", "activity", "reasoning":
		if inSpan && (v.Model.ToolDisclosure(groupKey).Closed() || v.Model.FoldToolHistory[sid]) {
			return "", false
		}
		if domain.ContextCompaction(item) || domain.ContinuationPresentation(item.Presentation) {
			return "", false
		}
		if domain.ReasoningSummary(item) {
			text := conversationui.ReasoningSummaryText(item)
			if text == "" {
				return "", false
			}
			if inSpan {
				return text, true
			}
			if v.activityCollapsed("activity:" + sid + "/" + item.ID) {
				return "", false
			}
			return text, true
		}
		if commandItem(item) {
			key := v.commandOutputKey(item.ID, "")
			collapsed, exists := v.Model.Collapsed[key]
			if !exists || collapsed {
				return "", false
			}
			display := conversationui.CommandOutputText(conversationui.ToolForDisplay(item))
			if display == "" {
				return "", false
			}
			return display, true
		}
		if v.activityCollapsed("activity:" + sid + "/" + item.ID) {
			return "", false
		}
		text, _, _ := conversationui.ToolResult(item)
		if text == "" {
			return "", false
		}
		return text, true
	default:
		return "", false
	}
}

func (v *View) visibleLocalFindMap(detail domain.SessionDetail) ([]domain.Item, map[string]string) {
	ordered := withOrderedGoalContinuationItems(detail.Items)
	spans := app.ToolSpans(ordered, detail.History, domain.HistorySpacer)
	spanGroup := make([]string, len(ordered))
	sid := v.Model.SessionID
	for start, span := range spans {
		key := "tool-group:" + sid + "/" + span.ID
		for j := start; j < span.End; j++ {
			spanGroup[j] = key
		}
	}
	texts := make(map[string]string, len(ordered))
	for i, item := range ordered {
		groupKey := spanGroup[i]
		if text, ok := v.visibleLocalFindText(item, groupKey != "", groupKey); ok {
			texts[item.ID] = text
		}
	}
	return ordered, texts
}

func (v *View) initialFindIndex(entries []findEntry, detail domain.SessionDetail) int {
	if len(entries) == 0 {
		return -1
	}
	// 1. Prefer the topmost match already visible in the reading viewport.
	bestVisible := -1
	bestVisibleY := float32(math.MaxFloat32)
	offset := 0
	for _, e := range entries {
		if e.loaded {
			if r, ok := v.historyRowBounds[e.id]; ok && r.H > 0 && r.Y+r.H > 48 {
				if bestVisible < 0 || r.Y < bestVisibleY {
					bestVisible = offset
					bestVisibleY = r.Y
				}
			}
		}
		offset += e.count
	}
	if bestVisible >= 0 {
		return bestVisible
	}
	// 2. Otherwise prefer a loaded match closest to the reader's position
	// so typing never jumps away to the start of a long session.
	itemPos := make(map[string]int, len(detail.Items))
	anchorPos := -1
	for i, item := range detail.Items {
		itemPos[item.ID] = i
		if r, ok := v.historyRowBounds[item.ID]; ok && r.H > 0 && r.Y+r.H > 48 {
			if anchorPos < 0 {
				anchorPos = i
			}
		}
	}
	if anchorPos < 0 {
		if state := v.lists[v.Model.SessionID]; state == nil || state.FollowingEnd() {
			anchorPos = len(detail.Items) - 1
		} else {
			anchorPos = 0
		}
	}
	bestLoaded := -1
	bestDist := math.MaxInt
	offset = 0
	for _, e := range entries {
		if e.loaded {
			if pos, ok := itemPos[e.id]; ok {
				dist := anchorPos - pos
				if dist < 0 {
					dist = -dist
				}
				if dist < bestDist || (dist == bestDist && pos <= anchorPos) {
					bestDist = dist
					bestLoaded = offset
				}
			}
		}
		offset += e.count
	}
	if bestLoaded >= 0 {
		return bestLoaded
	}
	// 3. No loaded matches exist: pick the remote match nearest to the loaded tail.
	if detail.History != nil && detail.History.Older && !detail.History.Newer {
		lastStart := 0
		offset = 0
		for _, e := range entries {
			lastStart = offset
			offset += e.count
		}
		return lastStart
	}
	return 0
}

func (v *View) refreshConversationFind(c *n.Context) {
	for sid, s := range v.finds {
		if _, ok := v.Model.Details[sid]; !ok {
			s.entries, s.cache = nil, nil
		}
	}
	s := v.findState()
	if s.mode == findPassive && !s.started.IsZero() && v.frameTime.Sub(s.started) >= 2580*time.Millisecond {
		s.mode = findClosed
	}
	if s.mode == findClosed {
		return
	}
	if v.refreshHistoryFind(c) {
		return
	}
	query := strings.TrimSpace(s.query)
	queryChanged := query != s.compiled
	changed := queryChanged
	prevTarget := s.target
	if changed {
		s.compiled, s.needle, s.cache, s.target = query, "", nil, findTarget{}
		if query != "" && utf8.ValidString(query) && len(query) <= 256 {
			s.needle = strings.ToLower(query)
		}
	}
	if s.needle == "" {
		s.entries, s.cache, s.total, s.current, s.target = nil, nil, 0, -1, findTarget{}
		return
	}
	detail := v.Model.Details[v.Model.SessionID]
	entries := make([]findEntry, 0)
	cache := map[string]findEntry{}
	var ordered []domain.Item
	var visibleTexts map[string]string
	if s.mode == findLocal {
		ordered, visibleTexts = v.visibleLocalFindMap(detail)
	} else {
		ordered = detail.Items
	}
	for _, item := range ordered {
		var text string
		if s.mode == findLocal {
			var ok bool
			text, ok = visibleTexts[item.ID]
			if !ok {
				continue
			}
		} else {
			if domain.HookNotice(item) || item.Text == "" || (item.Kind != "user" && item.Kind != "assistant" && item.Kind != "tool" && item.Kind != "activity" && item.Kind != "reasoning") {
				continue
			}
			text = item.Text
		}
		entry, ok := s.cache[item.ID]
		if !ok || entry.text != text {
			entry = findEntry{id: item.ID, text: text, count: strings.Count(strings.ToLower(text), s.needle), order: item.Order, loaded: true}
			changed = true
		}
		cache[item.ID] = entry
		if entry.count > 0 {
			entries = append(entries, entry)
		}
	}
	if len(cache) != len(s.cache) {
		changed = true
	}
	s.cache = cache
	if !changed && s.placement != findAwaitingHistory {
		return
	}
	s.entries, s.total = entries, 0
	for _, e := range entries {
		s.total += e.count
	}
	index := -1
	wanted := prevTarget
	if s.placement == findAwaitingHistory {
		wanted = findTarget{id: s.result.ItemID, start: s.result.MatchStart, end: s.result.MatchEnd}
	}
	before := 0
	for _, e := range entries {
		if e.id == wanted.id {
			prefix := e.text[:min(max(wanted.start, 0), len(e.text))]
			index = before + min(strings.Count(strings.ToLower(prefix), s.needle), e.count-1)
			if s.placement == findAwaitingHistory {
				s.cancelPending()
			}
			break
		}
		before += e.count
	}
	if s.placement == findAwaitingHistory {
		return
	} // A selected result may still be hydrating.
	if s.total == 0 {
		s.current, s.target = -1, findTarget{}
		return
	}
	if index < 0 && (queryChanged || prevTarget.id == "") {
		index = v.initialFindIndex(entries, detail)
	}
	if index >= 0 {
		v.selectFindMatch(index)
	} else {
		s.current, s.target = -1, findTarget{}
	}
}

func (v *View) selectFindMatch(index int) {
	s := v.findState()
	if s.total == 0 {
		return
	}
	index = (index + s.total) % s.total
	s.current = index
	for _, entry := range s.entries {
		if index >= entry.count {
			index -= entry.count
			continue
		}
		if s.remote != nil {
			s.remote.occurrence = index
			if !entry.loaded {
				s.target = findTarget{id: entry.id}
				s.result = domain.SearchResult{ItemID: entry.id}
				s.rearm()
				s.placement = findAwaitingHistory
				v.services.Invalidate()
				return
			}
		}
		start, end := domain.FindLiteral(entry.text, s.compiled, index)
		if start < 0 {
			return
		}
		target := findTarget{id: entry.id, start: start, end: end}
		if target != s.target {
			s.target = target
			s.rearm()
		}
		return
	}
}

func (v *View) stepConversationFind(direction int) {
	s := v.findState()
	s.lastDirection = direction
	s.cancelPending()
	old := s.target
	index := s.current + direction
	if s.current < 0 && direction < 0 {
		index = s.total - 1
	}
	v.selectFindMatch(index)
	if s.target.id != "" && s.target == old {
		s.rearm()
	}
}

func (v *View) captureFindRowBounds(rowKey string, r n.Rect) {
	s := v.findState()
	if s.mode == findClosed || s.target.id == "" || rowKey != s.target.id {
		return
	}
	if s.pendingVersion == s.version && s.pendingBox.H > 0 && r.H > 0 {
		s.matchOffsetY = s.pendingBox.Y - r.Y
		s.geometry = s.pendingBox
		s.hasOffset = true
		s.pendingBox = n.Rect{}
		v.services.Invalidate()
	}
}

func (v *View) positionFind(c *n.Context, state *n.ListState, rows []transcriptRow) {
	s := v.findState()
	if s.mode == findClosed || s.target.id == "" || s.placement == findAwaitingHistory {
		return
	}
	for i, row := range rows {
		if row.key != s.target.id {
			continue
		}
		if s.placement == findNeedsReveal {
			if s.snapReveal {
				state.KeepRowWithinContent(i+1, 112)
				s.snapReveal = false
			} else if _, visible := v.historyRowBounds[row.key]; !visible {
				state.ScrollToRowWithinContent(i+1, 112, motionAnimation(c, 240*time.Millisecond))
			}
			s.placement = findNeedsGeometry
		}
		if s.placement != findPositioned && s.hasOffset {
			y := float32(112) - s.matchOffsetY
			state.ScrollToRowWithinContent(i+1, y, motionAnimation(c, 240*time.Millisecond))
			s.placement, s.settle = findPositioned, c.Now().Add(260*time.Millisecond)
			c.AnimationFrame()
		}
		return
	}
}

func (v *View) revealFindTarget(rows []transcriptRow, reopening bool) []transcriptRow {
	s := v.findState()
	if s.mode != findPassive || s.target.id == "" || s.placement != findNeedsReveal && !reopening {
		return rows
	}
	items := withOrderedGoalContinuationItems(v.Model.Details[v.Model.SessionID].Items)
	target := -1
	for i, item := range items {
		if item.ID == s.target.id {
			target = i
			break
		}
	}
	if target < 0 {
		return rows
	}
	if commandItem(items[target]) {
		v.Model.Collapsed[v.commandOutputKey(s.target.id, "")] = false
	}
	if domain.ToolGroupMember(items[target]) || items[target].Kind == "activity" {
		v.Model.Collapsed["activity:"+v.Model.SessionID+"/"+s.target.id] = false
	}
	for _, row := range rows {
		if row.group == "" || row.end < target {
			continue
		}
		start := -1
		for i, item := range items {
			if item.ID == row.item.ID {
				start = i
				break
			}
		}
		if start >= 0 && start <= target {
			v.Model.SetToolDisclosure(row.group, app.ToolOpenedAfterProse)
			delete(v.toolMotions, row.group)
			return v.transcriptRows(items)
		}
	}
	return rows
}

func (v *View) findDecoration(item domain.Item, dark bool) *markdown.RangeDecoration {
	return v.findDecorationFor(item, item.Text, dark)
}

func (v *View) findDecorationFor(item domain.Item, displayed string, dark bool) *markdown.RangeDecoration {
	if qh := v.quoteHighlight; qh != nil && qh.SessionID == v.Model.SessionID && qh.ItemID == item.ID && qh.Start >= 0 && qh.End > qh.Start && qh.End <= len(displayed) {
		if v.frameTime.After(qh.Until) {
			v.quoteHighlight = nil
		} else {
			until := qh.Until
			reduce := v.reduceMotion
			return &markdown.RangeDecoration{Start: qh.Start, End: qh.End, Draw: func(p *n.Painter, box n.Rect) {
				rem := until.Sub(p.Now())
				if rem <= 0 {
					return
				}
				alpha := float32(1)
				if rem < 400*time.Millisecond && !reduce {
					alpha = max(0, float32(rem)/float32(400*time.Millisecond))
					p.AnimationFrame()
				} else {
					p.After(rem)
				}
				color := n.RGBA(255, 212, 56, .55*alpha)
				if dark {
					color = n.RGBA(255, 201, 38, .34*alpha)
				}
				p.Fill(n.Rect{X: box.X - 2, Y: box.Y - 1, W: box.W + 4, H: box.H + 2}, color, 3)
			}}
		}
	}
	s := v.findState()
	if s.mode == findClosed || s.target.id != item.ID || s.placement == findAwaitingHistory || s.mode != findLocal && !s.started.IsZero() && v.frameTime.Sub(s.started) >= 2580*time.Millisecond {
		return nil
	}
	start, end := s.target.start, s.target.end
	if start < 0 || end <= start || end > len(displayed) || (s.mode == findPassive && displayed != item.Text && s.compiled != "" && !strings.EqualFold(displayed[start:end], s.compiled)) {
		if s.compiled != "" {
			start, end = domain.FindLiteral(displayed, s.compiled, 0)
		}
		if start < 0 || end <= start || end > len(displayed) {
			return nil
		}
	}
	version := s.version
	return &markdown.RangeDecoration{Start: start, End: end, Draw: func(p *n.Painter, box n.Rect) {
		if s.version != version {
			return
		}
		if s.placement != findPositioned && !s.hasOffset && s.pendingBox.H == 0 && box.H > 0 {
			s.pendingBox = box
			s.pendingVersion = version
			if s.mode != findLocal {
				return
			}
		}
		if s.mode != findLocal {
			if s.placement != findPositioned {
				return
			}
			if p.Now().Before(s.settle) {
				p.After(s.settle.Sub(p.Now()))
				return
			}
			if s.started.IsZero() {
				s.started = p.Now()
			}
		}
		alpha := float32(1)
		if s.mode != findLocal {
			elapsed := p.Now().Sub(s.started)
			if elapsed < 2180*time.Millisecond {
				p.After(2180*time.Millisecond - elapsed)
			} else if v.reduceMotion {
				alpha = 0
			} else {
				alpha = max(0, 1-float32(elapsed-2180*time.Millisecond)/float32(400*time.Millisecond))
				if alpha > 0 {
					p.AnimationFrame()
				}
			}
		}
		color := n.RGBA(255, 212, 56, .66*alpha)
		if dark {
			color = n.RGBA(255, 201, 38, .38*alpha)
		}
		p.Fill(n.Rect{X: box.X - 2, Y: box.Y - 1, W: box.W + 4, H: box.H + 2}, color, 3)
	}}
}

func (v *View) decoratePlainFind(c *n.Context, el n.Element, item domain.Item, scroll *n.ScrollState, mapOffset ...func(int, bool) int) {
	v.decoratePlainFindText(c, el, item, item.Text, scroll, mapOffset...)
}

func (v *View) decoratePlainFindText(c *n.Context, el n.Element, item domain.Item, displayed string, scroll *n.ScrollState, mapOffset ...func(int, bool) int) {
	if decoration := v.findDecorationFor(item, displayed, c.Theme().Dark); decoration != nil {
		start, end := utf8.RuneCountInString(displayed[:decoration.Start]), utf8.RuneCountInString(displayed[:decoration.End])
		if len(mapOffset) > 0 {
			start, end = mapOffset[0](start, false), mapOffset[0](end, true)
		}
		handle := n.Local(el, "find-text-handle", func() n.Handle { return n.Handle{} })
		el.Bind(handle)
		s := v.findState()
		version := s.version
		scrollVersion := n.Local(el, "find-scroll-version", func() uint64 { return 0 })
		animation := motionAnimation(c, 240*time.Millisecond)
		el.Draw(func(p *n.Painter, _ n.Rect) {
			if s.version != version {
				return
			}
			boxes := c.Resolve(*handle).TextRangeRects(start, end)
			if scroll != nil && len(boxes) > 0 {
				if *scrollVersion != version {
					viewport := scroll.Bounds(c)
					if viewport.H <= 0 {
						return
					}
					*scrollVersion = version
					r := boxes[0]
					delta := float32(0)
					if r.Y < viewport.Y+4 {
						delta = r.Y - viewport.Y - 4
					} else if r.Y+r.H > viewport.Y+viewport.H-4 {
						delta = r.Y + r.H - viewport.Y - viewport.H + 4
					}
					if delta != 0 {
						scroll.ScrollTo(scroll.X, max(0, min(scroll.MaxY, scroll.Y+delta)), animation)
						v.services.Invalidate()
						return
					}
				}
				if scroll.Scrolling() {
					p.AnimationFrame()
					return
				}
			}
			for _, r := range boxes {
				decoration.Draw(p, r)
			}
		})
	}
}

func (v *View) conversationFindBar(c *n.Context, t *n.Theme, width float32) {
	s := v.findState()
	if s.mode != findLocal {
		return
	}
	if r := s.remote; r != nil && r.done && r.query != "" && len(r.query) <= 256 && v.Model.Details[v.Model.SessionID].Session.Revision > r.revision {
		if remaining := 500*time.Millisecond - c.Now().Sub(r.started); remaining > 0 {
			c.After(remaining)
		}
	}
	findTransition := n.ElementTransition{
		Duration:     160 * time.Millisecond,
		ExitDuration: 120 * time.Millisecond,
		Ease:         snappyEase,
		ExitEase:     n.EaseOut,
		Colors:       true,
		Enter:        &n.Motion{Y: -6, Opacity: 0},
		Exit:         &n.Motion{Y: -6, Opacity: 0},
	}
	if c.Preferences().ReduceMotion {
		findTransition = fadeMotion(c, 60*time.Millisecond)
	}
	targetRight := float32(24)
	if v.floatingInspectorRailVisible(width) {
		targetRight = floatingRailClearance
	}
	bar := n.Row(c.Key("conversation-find")).Absolute().Top(56).Height(36).Padding(4, 6).Gap(6).AlignItems(n.Center).Radius(8).Background(raised(t)).Border(1, t.Border).Shadow(0, 3, 10, 0, n.RGBA(0, 0, 0, .1)).Label("会话内查找").Transition(findTransition)
	rightInset := bar.AnimateTo("find-right", targetRight, motionAnimation(c, inspectorMorphDuration))
	bar.Right(rightInset).Width(min(352, max(200, width-rightInset-16)))
	bar.Children(func() {
		n.Icon(c, searchIcon).Size(14, 14).TextColor(t.TextMuted)
		field := n.TextInputBase(c.Key("query"), &s.query).Grow(1).MinWidth(0).Height(26).Padding(0).FontSize(13).Label("在会话中查找").Placeholder("查找…")
		if s.focus {
			field.Focus().SetTextSelection(0, utf8.RuneCountInString(s.query))
			s.focus = false
		}
		field.OnTextKey(func(key n.TextKey) bool {
			if key.Key == n.KeyEscape {
				v.closeConversationFind()
				return true
			}
			if key.Key == n.KeyEnter {
				d := 1
				if key.Mods&n.Shift != 0 {
					d = -1
				}
				v.stepConversationFind(d)
				return true
			}
			return false
		})
		if field.Changed() {
			s.cancelPending()
		}
		count := ""
		if s.query != "" {
			count = fmt.Sprintf("%d/%d", s.current+1, s.total)
		}
		if r := s.remote; r != nil && (r.loading || !r.done) {
			count += "…"
		}
		n.Text(c, count).FontSize(11).FontFeatures("tnum").FixedLineHeight(20).TextColor(t.TextMuted).Label("匹配位置：" + count).
			ContentTransition(n.ContentTransition{Numeric: true, Down: s.lastDirection < 0, Animation: animationPointer(c, 140*time.Millisecond)})
		if r := s.remote; r != nil && r.error != "" {
			if control(c).KeepFocus().Label("重试查找").Tooltip(r.error).Children(func() { n.Text(c, "重试").FontSize(11) }).Clicked() {
				r.error = ""
				v.readHistoryMatches(r)
			}
		}
		for _, direction := range []int{-1, 1} {
			label, angle := "上一个匹配", float32(180)
			if direction == 1 {
				label, angle = "下一个匹配", 0
			}
			button := controlFeedback(c, n.ButtonBase(c).Size(24, 24).Radius(5).Label(label).Tooltip(label).Disabled(s.total == 0), 5)
			color := textHoverColor(c, button, t.TextMuted)
			button.Children(func() { n.Icon(c, chevron).Size(14, 14).Rotate(angle).TextColor(color) })
			if button.Clicked() {
				v.stepConversationFind(direction)
			}
		}
		button := controlFeedback(c, n.ButtonBase(c).Size(24, 24).Radius(5).Label("关闭会话查找").Tooltip("关闭"), 5)
		color := textHoverColor(c, button, t.TextMuted)
		button.Children(func() { n.Icon(c, closeIcon).Size(14, 14).TextColor(color) })
		if button.Clicked() {
			v.closeConversationFind()
		}
	})
}
