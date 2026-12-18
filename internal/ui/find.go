package ui

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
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
	querySig        *n.Signal[string]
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
	locateBox       func() (n.Rect, bool)
	locateVersion   uint64
	matchOffsetY    float32
	hasOffset       bool
	snapReveal      bool
	version         uint64
	settle, started time.Time
	refreshCancel   func()
}

func (s *conversationFind) ensureQuerySig() *n.Signal[string] {
	if s.querySig == nil {
		s.querySig = n.NewSignal(s.query)
	}
	return s.querySig
}

func (s *conversationFind) rearm() {
	s.placement, s.started, s.geometry = findNeedsReveal, time.Time{}, n.Rect{}
	s.pendingBox, s.pendingVersion, s.locateBox, s.locateVersion = n.Rect{}, 0, nil, 0
	s.matchOffsetY, s.hasOffset, s.snapReveal = 0, false, false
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
	v.bump(v.signals().findRev)
}

func (v *View) closeConversationFindFor(sid string) {
	if sid == "" || v.finds == nil {
		return
	}
	s := v.finds[sid]
	if s == nil {
		return
	}
	if s.refreshCancel != nil {
		s.refreshCancel()
		s.refreshCancel = nil
	}
	if s.remote != nil {
		if s.remote.debounceCancel != nil {
			s.remote.debounceCancel()
		}
		if s.remote.cancel != nil {
			s.remote.cancel()
		}
	}
	s.remote = nil
	s.mode = findClosed
	s.placement = findNeedsGeometry
	s.target = findTarget{}
	s.result = domain.SearchResult{}
	s.current = -1
	s.started = time.Time{}
	s.version++
	v.bump(v.signals().findRev)
}

func (v *View) closeConversationFind() {
	v.focusComposer = true
	v.closeConversationFindFor(v.Model.SessionID)
}

func (v *View) visibleLocalFindText(item domain.Item) (string, bool) {
	if domain.HookNotice(item) || domain.HistorySpacer(item) {
		return "", false
	}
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
	default:
		return "", false
	}
}

func (v *View) visibleLocalFindMap(detail domain.SessionDetail) ([]domain.Item, map[string]string) {
	ordered := withOrderedGoalContinuationItems(detail.Items)
	texts := make(map[string]string, len(ordered))
	for _, item := range ordered {
		if text, ok := v.visibleLocalFindText(item); ok {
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

func (v *View) refreshConversationFind() {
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
	if v.refreshHistoryFind() {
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
	ordered, visibleTexts := v.visibleLocalFindMap(detail)
	for _, item := range ordered {
		text, ok := visibleTexts[item.ID]
		if !ok {
			continue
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
		for _, item := range detail.Items {
			if item.ID == s.result.ItemID {
				// Target arrived from an older worker but is outside the prose search scope.
				s.mode = findClosed
				s.placement = findNeedsGeometry
				s.result = domain.SearchResult{}
				s.target = findTarget{}
				return
			}
		}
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
				v.bump(v.signals().findRev)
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
		v.bump(v.signals().findRev)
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
	v.bump(v.signals().findRev)
}

func (v *View) captureFindRowBounds(rowKey string, r n.Rect) {
	s := v.findState()
	if s.mode == findClosed || s.target.id == "" || rowKey != s.target.id {
		return
	}
	if s.placement != findPositioned && !s.hasOffset && s.pendingBox.H == 0 && s.locateVersion == s.version && s.locateBox != nil {
		if box, ok := s.locateBox(); ok && box.H > 0 {
			s.pendingBox = box
			s.pendingVersion = s.version
		}
	}
	if s.pendingVersion == s.version && s.pendingBox.H > 0 && r.H > 0 {
		s.matchOffsetY = s.pendingBox.Y - r.Y
		s.geometry = s.pendingBox
		s.hasOffset = true
		s.pendingBox = n.Rect{}
		v.bump(v.signals().findRev)
	}
}

func (v *View) positionFind(state *transcriptList, rows []transcriptRow) {
	c := n.Current()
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
			} else if _, visible := v.historyRowBounds[row.key]; !visible {
				state.ScrollToRowWithinContent(i+1, 112, motionAnimation(240*time.Millisecond))
			}
			s.placement = findNeedsGeometry
		}
		if s.placement != findPositioned && s.hasOffset {
			y := float32(112) - s.matchOffsetY
			if s.snapReveal {
				state.KeepRowWithinContent(i+1, y)
				s.snapReveal = false
				s.placement, s.settle = findPositioned, c.Now()
			} else {
				state.ScrollToRowWithinContent(i+1, y, motionAnimation(240*time.Millisecond))
				s.placement, s.settle = findPositioned, c.Now().Add(260*time.Millisecond)
			}
			v.bump(v.signals().findRev)
		}
		return
	}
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
					p.RepaintAfter(rem)
				}
				color := style.RGBA(255, 212, 56, .55*alpha)
				if dark {
					color = style.RGBA(255, 201, 38, .34*alpha)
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
	return &markdown.RangeDecoration{Start: start, End: end, Locate: func(box n.Rect) {
		if s.version != version {
			return
		}
		if s.placement != findPositioned && !s.hasOffset && s.pendingBox.H == 0 && box.H > 0 {
			s.pendingBox = box
			s.pendingVersion = version
		}
	}, Draw: func(p *n.Painter, box n.Rect) {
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
				p.RepaintAfter(s.settle.Sub(p.Now()))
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
				p.RepaintAfter(2180*time.Millisecond - elapsed)
			} else if v.reduceMotion {
				alpha = 0
			} else {
				alpha = max(0, 1-float32(elapsed-2180*time.Millisecond)/float32(400*time.Millisecond))
				if alpha > 0 {
					p.AnimationFrame()
				}
			}
		}
		color := style.RGBA(255, 212, 56, .66*alpha)
		if dark {
			color = style.RGBA(255, 201, 38, .38*alpha)
		}
		p.Fill(n.Rect{X: box.X - 2, Y: box.Y - 1, W: box.W + 4, H: box.H + 2}, color, 3)
	}}
}

func (v *View) decoratePlainFind(el n.Element, item domain.Item, scroll *n.ScrollState, mapOffset ...func(int, bool) int) {
	v.decoratePlainFindText(el, item, item.Text, scroll, mapOffset...)
}

func (v *View) decoratePlainFindText(el n.Element, item domain.Item, displayed string, scroll *n.ScrollState, mapOffset ...func(int, bool) int) {
	c := n.Current()
	var scrollVersion uint64
	el.Draw(func(p *n.Painter, bounds n.Rect) {
		decoration := v.findDecorationFor(item, displayed, c.Theme().Dark)
		if decoration == nil {
			return
		}
		start, end := utf8.RuneCountInString(displayed[:decoration.Start]), utf8.RuneCountInString(displayed[:decoration.End])
		if len(mapOffset) > 0 {
			start, end = mapOffset[0](start, false), mapOffset[0](end, true)
		}
		s := v.findState()
		version := s.version
		if s.mode != findClosed && s.target.id == item.ID {
			s.locateVersion = version
			s.locateBox = func() (n.Rect, bool) {
				if !el.Valid() {
					return n.Rect{}, false
				}
				if boxes := el.TextRangeRects(start, end); len(boxes) > 0 {
					return boxes[0], true
				}
				return n.Rect{}, false
			}
		}
		boxes := el.TextRangeRects(start, end)
		if scroll != nil && len(boxes) > 0 {
			if scrollVersion != version {
				viewportH := max(float32(0), bounds.H-scroll.MaxY())
				viewportY := bounds.Y + scroll.Y()
				if viewportH > 0 {
					scrollVersion = version
					r := boxes[0]
					delta := float32(0)
					if r.Y < viewportY+4 {
						delta = r.Y - viewportY - 4
					} else if r.Y+r.H > viewportY+viewportH-4 {
						delta = r.Y + r.H - viewportY - viewportH + 4
					}
					if delta != 0 {
						scroll.ScrollTo(scroll.X(), max(0, min(scroll.MaxY(), scroll.Y()+delta)), motionAnimation(240*time.Millisecond))
						p.RepaintNext()
						return
					}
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
	n.Watch(v.signals().findRev.Get, func(_, _ uint64) {
		if el.Valid() {
			el.Repaint()
		}
	})
}

func (v *View) conversationFindBar(t *n.Theme, widthFn func() float32) {
	c := n.Current()
	s := v.findState()
	if s.mode != findLocal {
		return
	}
	sig := v.signals()
	scheduleRemoteRefresh := func() {
		if r := s.remote; r != nil && r.done && r.query != "" && len(r.query) <= 256 && v.Model.Details[v.Model.SessionID].Session.Revision > r.revision {
			if remaining := 500*time.Millisecond - c.Now().Sub(r.started); remaining > 0 && s.refreshCancel == nil {
				s.refreshCancel = c.After(remaining, func() {
					s.refreshCancel = nil
					v.bump(v.signals().findRev)
				})
			}
		}
	}
	scheduleRemoteRefresh()
	n.Watch(sig.findRev.Get, func(_, _ uint64) {
		scheduleRemoteRefresh()
	})
	findMotion := style.Of(
		style.Enter(style.Opacity(0), style.Y(-6)),
		style.Exit(style.Opacity(0), style.Y(-6)),
		n.Animate(&n.Transition{
			Animation:    n.Animation{Duration: 160 * time.Millisecond, Ease: snappyEase},
			ExitDuration: 120 * time.Millisecond,
			ExitEase:     n.EaseOut,
			Colors:       true,
			Opacity:      true,
			Pose:         true,
		}),
	)
	if n.Untrack(c.Preferences).ReduceMotion {
		findMotion = fadeStyle(60 * time.Millisecond)
	}
	targetRightFn := func() float32 {
		sig.inspectorRev.Get()
		if v.floatingInspectorRailVisible(widthFn()) {
			return floatingRailClearance
		}
		return 24
	}
	bar := n.Row().Key("conversation-find").Style(
		overlayHitArea,
		style.Position(style.Absolute),
		style.Top(56),
		style.Right(func() style.Length { return style.Px(targetRightFn()) }),
		style.Width(func() style.Length {
			w := widthFn()
			tr := targetRightFn()
			return style.Px(min(352, max(200, w-tr-16)))
		}),
		style.Height(36),
		style.Padding(4, 6),
		style.Gap(6),
		style.Align(style.Center),
		style.Radius(8),
		style.Background(colorRaised),
		style.BorderWidth(1),
		style.BorderColor(style.Palette.Border),
		style.Shadow(style.BoxShadow{X: 0, Y: 3, Blur: 10, Spread: 0, Color: style.RGBA(0, 0, 0, .1)}),
		findMotion,
	).Label("会话内查找")
	bar.Children(func() {
		n.Icon(searchIcon).Style(style.Width(14), style.Height(14), style.TextColor(style.Palette.TextMuted))
		querySig := s.ensureQuerySig()
		field := n.TextInputBase(querySig).Placeholder("查找…")
		field.Key("query").Style(style.Grow(1), style.MinWidth(0), style.Height(26), style.Padding(0), style.FontSize(13)).Label("在会话中查找")
		if s.focus {
			field.AutoFocus()
			field.Focus()
			field.SetTextSelection(0, utf8.RuneCountInString(s.query))
			s.focus = false
		}
		n.Watch(sig.findRev.Get, func(_, _ uint64) {
			if s.focus && field.Valid() {
				field.Focus()
				field.SetTextSelection(0, utf8.RuneCountInString(s.query))
				s.focus = false
			}
		})
		field.OnChange(func() {
			s.query = querySig.Peek()
			s.cancelPending()
			v.refreshConversationFind()
			v.bump(v.signals().findRev)
		})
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
		countText := func() string {
			sig.findRev.Get()
			count := ""
			if s.query != "" {
				count = fmt.Sprintf("%d/%d", s.current+1, s.total)
			}
			if r := s.remote; r != nil && (r.loading || !r.done) {
				count += "…"
			}
			return count
		}
		n.Text(countText).Style(style.FontSize(11), style.FontFeatures("tnum"), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).Label(func() string {
			return "匹配位置：" + countText()
		}).ContentTransition(n.ContentTransition{Numeric: true, Animation: motionAnimation(140 * time.Millisecond)})
		n.Dynamic(func() {
			sig.findRev.Get()
			if r := s.remote; r != nil && r.error != "" {
				control().KeepFocus().Label("重试查找").Tooltip(r.error).Children(func() { n.Text("重试").Style(style.FontSize(11)) }).OnClick(func() {
					r.error = ""
					v.readHistoryMatches(r)
					v.bump(v.signals().findRev)
				})
			}
		})
		for _, direction := range []int{-1, 1} {
			dir := direction
			label, angle := "上一个匹配", float32(180)
			if dir == 1 {
				label, angle = "下一个匹配", 0
			}
			button := controlFeedback(n.ButtonBase().Style(style.Width(toolbarActionSize), style.Height(toolbarActionSize), style.Radius(5)).Label(label).Tooltip(label).Disabled(func() bool {
				sig.findRev.Get()
				return s.total == 0
			}), 5)
			button.Children(func() {
				n.Icon(chevron).Style(style.Width(toolbarIconSize), style.Height(toolbarIconSize), textHoverStyle(style.Palette.TextMuted), style.Rotate(angle))
			})
			button.OnClick(func() {
				v.stepConversationFind(dir)
			})
		}
		button := controlFeedback(n.ButtonBase().Style(style.Width(toolbarActionSize), style.Height(toolbarActionSize), style.Radius(5)).Label("关闭会话查找").Tooltip("关闭"), 5)
		button.Children(func() {
			n.Icon(closeIcon).Style(style.Width(toolbarIconSize), style.Height(toolbarIconSize), textHoverStyle(style.Palette.TextMuted))
		})
		button.OnClick(func() {
			v.closeConversationFind()
		})
	})
}
