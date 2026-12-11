package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

const remoteFindDebounce = 150 * time.Millisecond

type historyFind struct {
	session, epoch, source, query, connection string
	loading, done                             bool
	after, revision                           int64
	matches                                   []domain.HistoryMatch
	skipped                                   map[string]bool
	occurrence                                int
	started                                   time.Time
	queryAt                                   time.Time
	debounceCancel                            func()
	cancel                                    context.CancelFunc
	error                                     string
	dirty                                     bool
}

func (v *View) orderInCollapsedHistoryGroup(h *domain.HistoryWindow, order int64) bool {
	if h == nil || order <= 0 {
		return false
	}
	sid := v.Model.SessionID
	for _, g := range h.Groups {
		if order >= g.First && order <= g.Last {
			return v.Model.ToolDisclosure("tool-group:" + sid + "/" + g.ID).Closed()
		}
	}
	return false
}

func (v *View) rebuildHistoryFindEntries(s *conversationFind, r *historyFind, d domain.SessionDetail, ordered []domain.Item, visibleTexts map[string]string, rawLoaded map[string]domain.Item) {
	seen := make(map[string]bool, len(r.matches)+len(ordered))
	entries := make([]findEntry, 0, len(r.matches))
	for _, match := range r.matches {
		if seen[match.ID] {
			continue
		}
		seen[match.ID] = true
		if item, loaded := rawLoaded[match.ID]; loaded {
			text, ok := visibleTexts[match.ID]
			if !ok {
				continue
			}
			count := strings.Count(strings.ToLower(text), s.needle)
			if count == 0 {
				continue
			}
			entries = append(entries, findEntry{id: match.ID, text: text, count: count, order: item.Order, loaded: true})
			continue
		}
		if r.skipped[match.ID] {
			continue
		}
		if match.Kind != "" && match.Kind != "user" && match.Kind != "assistant" {
			continue
		}
		if match.Kind == "" && v.orderInCollapsedHistoryGroup(d.History, match.Order) {
			continue
		}
		entries = append(entries, findEntry{id: match.ID, count: match.Count, order: match.Order, loaded: false})
	}
	for _, item := range ordered {
		if seen[item.ID] {
			continue
		}
		text, ok := visibleTexts[item.ID]
		if !ok {
			continue
		}
		count := strings.Count(strings.ToLower(text), s.needle)
		if count == 0 {
			continue
		}
		seen[item.ID] = true
		entries = append(entries, findEntry{id: item.ID, text: text, count: count, order: item.Order, loaded: true})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].order == 0 || entries[j].order == 0 {
			return false
		}
		return entries[i].order < entries[j].order
	})
	s.entries = entries
	s.total = 0
	for _, e := range entries {
		s.total += e.count
	}
}

func (v *View) syncHistoryFindSelection(s *conversationFind, r *historyFind, d domain.SessionDetail, allowRemoteJump bool) {
	if s.total == 0 {
		s.current, s.target = -1, findTarget{}
		if s.placement == findAwaitingHistory {
			s.placement = findNeedsGeometry
		}
		return
	}
	// Preserve the current target if it still exists in the updated entries.
	if s.target.id != "" {
		before := 0
		for _, e := range s.entries {
			if e.id == s.target.id {
				if e.loaded {
					occ := min(r.occurrence, e.count-1)
					if s.target.end > s.target.start && s.target.start <= len(e.text) {
						prefix := e.text[:min(max(s.target.start, 0), len(e.text))]
						occ = min(strings.Count(strings.ToLower(prefix), s.needle), e.count-1)
					}
					start, end := domain.FindLiteral(e.text, s.compiled, occ)
					if start >= 0 {
						s.current = before + occ
						r.occurrence = occ
						target := findTarget{id: e.id, start: start, end: end}
						if target != s.target {
							s.target = target
							s.rearm()
						}
						return
					}
				} else {
					s.current = before + min(r.occurrence, e.count-1)
					return
				}
			}
			before += e.count
		}
	}
	if !allowRemoteJump {
		hasLoaded := false
		for _, e := range s.entries {
			if e.loaded {
				hasLoaded = true
				break
			}
		}
		if !hasLoaded {
			s.current, s.target = -1, findTarget{}
			return
		}
	}
	idx := v.initialFindIndex(s.entries, d)
	if idx >= 0 {
		v.selectFindMatch(idx)
	}
}

func (v *View) refreshHistoryFind() bool {
	c := n.Current()
	s := v.findState()
	m := v.Model
	d := m.Details[m.SessionID]
	if s.mode != findLocal || d.History == nil || m.WorkerMinor < 37 || v.Controller == nil {
		if s.remote != nil {
			if s.remote.debounceCancel != nil {
				s.remote.debounceCancel()
			}
			if s.remote.cancel != nil {
				s.remote.cancel()
			}
		}
		s.remote = nil
		return false
	}
	query := strings.TrimSpace(s.query)
	changed := s.remote == nil || s.remote.session != m.SessionID || s.remote.epoch != m.ConnectionEpoch || s.remote.source != d.Session.ThreadID || s.remote.query != query
	if changed {
		if s.remote != nil {
			if s.remote.debounceCancel != nil {
				s.remote.debounceCancel()
			}
			if s.remote.cancel != nil {
				s.remote.cancel()
			}
		}
		s.remote = &historyFind{
			session:    m.SessionID,
			epoch:      m.ConnectionEpoch,
			source:     d.Session.ThreadID,
			query:      query,
			started:    v.frameTime,
			queryAt:    v.frameTime,
			connection: m.ConnectionID(),
			dirty:      true,
		}
		s.compiled = query
		s.needle = strings.ToLower(query)
		s.cache = nil
		if s.placement == findAwaitingHistory {
			s.placement = findNeedsGeometry
		}
	} else if s.remote.done && d.Session.Revision > s.remote.revision && v.frameTime.Sub(s.remote.started) > 500*time.Millisecond {
		prev := s.remote
		if prev.cancel != nil {
			prev.cancel()
		}
		s.remote = &historyFind{
			session:    m.SessionID,
			epoch:      m.ConnectionEpoch,
			source:     d.Session.ThreadID,
			query:      query,
			started:    v.frameTime,
			connection: m.ConnectionID(),
			occurrence: prev.occurrence,
			skipped:    prev.skipped,
		}
	}
	r := s.remote
	if query == "" || !utf8.ValidString(query) || len(query) > 256 {
		r.done = true
		s.total = 0
		s.current = -1
		s.entries = nil
		s.cache = nil
		s.target = findTarget{}
		return true
	}
	if !r.loading && !r.done && r.error == "" && m.Connected {
		if !r.queryAt.IsZero() {
			if remaining := remoteFindDebounce - v.frameTime.Sub(r.queryAt); remaining > 0 {
				if r.debounceCancel == nil {
					r.debounceCancel = c.After(remaining, func() {
						r.debounceCancel = nil
						if s.remote == r && !r.loading && !r.done && r.error == "" && v.Model.Connected {
							r.queryAt = time.Time{}
							v.readHistoryMatches(r)
							v.bump(v.signals().findRev)
						}
					})
				}
			} else {
				if r.debounceCancel != nil {
					r.debounceCancel()
					r.debounceCancel = nil
				}
				r.queryAt = time.Time{}
				v.readHistoryMatches(r)
			}
		} else {
			v.readHistoryMatches(r)
		}
	}
	ordered, visibleTexts := v.visibleLocalFindMap(d)
	rawLoaded := make(map[string]domain.Item, len(d.Items))
	for _, item := range d.Items {
		rawLoaded[item.ID] = item
	}
	localChanged := r.dirty
	cache := make(map[string]findEntry, len(visibleTexts))
	for _, item := range ordered {
		text, ok := visibleTexts[item.ID]
		if !ok {
			continue
		}
		entry, cached := s.cache[item.ID]
		if !cached || entry.text != text {
			entry = findEntry{id: item.ID, text: text, count: strings.Count(strings.ToLower(text), s.needle), order: item.Order, loaded: true}
			localChanged = true
		}
		cache[item.ID] = entry
	}
	if len(cache) != len(s.cache) {
		localChanged = true
	}
	s.cache = cache

	if s.placement == findAwaitingHistory {
		if rawItem, loaded := rawLoaded[s.target.id]; loaded {
			if text, ok := visibleTexts[s.target.id]; ok {
				occ := r.occurrence
				start, end := domain.FindLiteral(text, s.compiled, occ)
				if start < 0 && occ > 0 {
					occ = 0
					start, end = domain.FindLiteral(text, s.compiled, 0)
				}
				if start >= 0 {
					r.occurrence = occ
					s.target = findTarget{id: s.target.id, start: start, end: end}
					s.rearm()
					s.snapReveal = true
					localChanged = true
				} else if strings.Contains(rawItem.Text, "[Output too large for a history page;") {
					r.error = "匹配位于过长输出的预览范围之外"
					s.placement = findNeedsGeometry
				} else {
					if r.skipped == nil {
						r.skipped = map[string]bool{}
					}
					r.skipped[s.target.id] = true
					s.target = findTarget{}
					s.placement = findNeedsGeometry
					localChanged = true
				}
			} else {
				// Older worker returned an item inside a collapsed tool group or hidden output.
				if r.skipped == nil {
					r.skipped = map[string]bool{}
				}
				r.skipped[s.target.id] = true
				s.target = findTarget{}
				s.placement = findNeedsGeometry
				localChanged = true
			}
		}
	}

	if localChanged {
		r.dirty = false
		v.rebuildHistoryFindEntries(s, r, d, ordered, visibleTexts, rawLoaded)
		v.syncHistoryFindSelection(s, r, d, r.done)
	}
	return true
}

func (v *View) readHistoryMatches(r *historyFind) {
	s := v.findState()
	q := domain.HistorySearchQuery{HistoryQuery: domain.HistoryQuery{SessionID: r.session, ThreadID: r.source, After: r.after, Generation: v.Model.Snapshot.Generation}, Query: r.query}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.loading = true
	if !v.do(app.Job{Context: ctx, Method: "session.matches", Input: q, Apply: func(m *app.Model, b json.RawMessage, err error) {
		defer cancel()
		if s.remote != r || ctx.Err() != nil || strings.TrimSpace(s.query) != r.query || s.mode != findLocal || historyConnectionEpoch(m, r.connection) != r.epoch || m.Details[r.session].Session.ThreadID != r.source {
			return
		}
		r.loading = false
		r.cancel = nil
		var page domain.HistoryMatches
		if err == nil && (json.Unmarshal(b, &page) != nil || page.SessionID != r.session || page.ThreadID != r.source || page.Query != r.query) {
			err = fmt.Errorf("查找结果与会话不匹配")
		}
		if err != nil {
			r.error = err.Error()
			return
		}
		if r.after == 0 {
			r.revision = page.Revision
		}
		for _, match := range page.Matches {
			if match.Order <= r.after || match.Count < 1 {
				r.error = "查找结果没有推进"
				return
			}
			r.after = match.Order
			r.matches = append(r.matches, match)
		}
		r.done = !page.More
		if page.More && len(page.Matches) == 0 {
			r.error = "查找结果没有推进"
			return
		}
		r.dirty = true
	}}) {
		cancel()
		r.loading = false
		r.error = "设备忙，请重试查找"
	}
}
