package ui

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"sort"
	"time"
)

type conversationHistory struct {
	direction                          float32
	directionAt                        time.Time
	session, epoch, source, connection string
	read                               *app.HistoryRead
	cancel                             context.CancelFunc
	error                              string
	readNewer                          bool
	indexBusy, indexDone               bool
	indexBefore                        int64
	indexCancel                        context.CancelFunc
	indexError                         string
	summaryCancel                      context.CancelFunc
	summaryTimerCancel                 func()
	summaryIDs                         []string
	summaryBusy                        bool
	summaryAt                          time.Time
	scrollEndPending                   bool
}

var historyFeedbackKeys = map[*View]string{}

func (v *View) historyFeedbackStatusKey(sid string) string {
	m := v.Model
	if m == nil {
		return ""
	}
	var exitPhase uint8
	exitActive := false
	if v.historyExit != nil && v.historyExit.in.SessionID == sid {
		exitActive = true
		exitPhase = uint8(v.historyExit.phase)
	}
	act := m.HistoryActions[sid]
	edit := m.HistoryEdits[sid]
	return sid + "|" +
		boolFlag(exitActive) + string(rune('0'+exitPhase)) + "|" +
		boolFlag(v.historyInFlight[sid]) + boolFlag(v.historyBusy[sid]) + boolFlag(v.historyForked[sid]) + boolFlag(v.historyEditorVisible()) + "|" +
		act.OperationID + "|" + edit.ItemID + "|" + edit.OperationID
}

func boolFlag(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func (v *View) cancelPagedHistory() {
	if p := v.historyPage; p != nil {
		if s := v.finds[p.session]; s != nil && s.remote != nil {
			if s.remote.debounceCancel != nil {
				s.remote.debounceCancel()
			}
			if s.remote.cancel != nil {
				s.remote.cancel()
			}
			s.remote = nil
		}
		if p.cancel != nil {
			p.cancel()
		}
		if p.indexCancel != nil {
			p.indexCancel()
		}
		if p.summaryCancel != nil {
			p.summaryCancel()
		}
		if p.summaryTimerCancel != nil {
			p.summaryTimerCancel()
		}
		if v.Model.HistoryReads[p.session] == p.read {
			delete(v.Model.HistoryReads, p.session)
		}
	}
	v.historyPage = nil
	v.historyTarget = ""
}

func historySessionSource(m *app.Model, id string, d domain.SessionDetail) string {
	if d.Session.ThreadID != "" {
		return d.Session.ThreadID
	}
	for _, s := range m.Snapshot.Sessions {
		if s.ID == id {
			return s.ThreadID
		}
	}
	return ""
}

func (v *View) syncPagedHistory() {
	c := n.TryCurrent()
	if c == nil {
		c = v.uiContext()
	}
	if c == nil {
		return
	}
	m := v.Model
	v.syncHistoryExit()
	if len(historyFeedbackKeys) > 128 {
		clear(historyFeedbackKeys)
	}
	statusKey := v.historyFeedbackStatusKey(m.SessionID)
	if prev, ok := historyFeedbackKeys[v]; !ok || prev != statusKey {
		historyFeedbackKeys[v] = statusKey
		if ok {
			c.After(0, func() { v.bumpFeedback() })
		}
	}
	d := m.Details[m.SessionID]
	source := historySessionSource(m, m.SessionID, d)
	epoch := historyConnectionEpoch(m, m.ConnectionID())
	if p := v.historyPage; p != nil && (p.session != m.SessionID || p.epoch != epoch || p.source != source || v.devices) {
		v.cancelPagedHistory()
	}
	if d.History == nil || !m.Connected || m.WorkerMinor < 37 || v.Controller == nil {
		return
	}
	if v.parent == nil && (v.selected != m.SessionID || v.selectedDevice != m.ConnectionID()) {
		return
	}
	if v.historyPage == nil {
		v.historyPage = &conversationHistory{session: m.SessionID, epoch: epoch, source: source, connection: m.ConnectionID()}
	}
	p := v.historyPage
	if p.scrollEndPending {
		p.scrollEndPending = false
		sid := p.session
		c.After(0, func() {
			if v.historyPage == p && v.Model.SessionID == sid {
				if state := v.lists[sid]; state != nil && state.el != nil {
					state.ScrollToEnd()
				}
			}
		})
	}
	if n.TryCurrent() != nil {
		c.OnScroll(func(ev n.ScrollEvent) bool {
			if v.historyPage != p || ev.DY == 0 {
				return false
			}
			if state := v.lists[p.session]; state != nil && state.el != nil {
				if b := state.el.Bounds(); b.W > 0 && b.H > 0 && !b.Contains(n.Point{X: ev.X, Y: ev.Y}) {
					return false
				}
			}
			return v.historyInput(ev)
		})
	}
	if m.HistoryOpenings[m.SessionID] {
		// Entry already positioned cached history before its first layout.
		// The list follows newly hydrated rows unless the reader has scrolled;
		// repeating the request here would override that interruption.
		delete(m.HistoryOpenings, m.SessionID)
		if p.cancel != nil {
			p.cancel()
			p.cancel = nil
		}
		p.read = nil
		p.error = ""
	}
	if r := m.HistoryReads[m.SessionID]; r != nil && r != p.read {
		if p.cancel != nil {
			p.cancel()
			p.cancel = nil
		}
		p.read = nil
		if r.Pending {
			p.error = ""
			return
		}
		if r.Error != "" {
			p.error = r.Error
			delete(m.HistoryReads, m.SessionID)
		}
	}
	if d.History.Invalidated && p.read == nil && p.error == "" && v.historyExit == nil {
		if p.indexCancel != nil {
			p.indexCancel()
		}
		p.indexBusy, p.indexDone, p.indexBefore, p.indexError = false, false, 0, ""
		v.requestHistory(domain.HistoryQuery{}, true)
		return
	}
	if !p.summaryBusy && p.read == nil && p.error == "" && !d.History.Invalidated && (len(p.summaryIDs) > 0 || d.History.SummaryDirty > 0) {
		remaining := 500*time.Millisecond - v.frameTime.Sub(p.summaryAt)
		if remaining > 0 {
			if p.summaryTimerCancel == nil {
				p.summaryTimerCancel = c.After(remaining, func() {
					p.summaryTimerCancel = nil
					if v.historyPage == p && !p.summaryBusy && p.read == nil && p.error == "" {
						v.readHistorySummary()
					}
				})
			}
		} else {
			if p.summaryTimerCancel != nil {
				p.summaryTimerCancel()
				p.summaryTimerCancel = nil
			}
			v.readHistorySummary()
		}
	}
	if !d.History.Invalidated && (d.History.Older || d.History.Newer || p.indexBefore > 0) && !p.indexBusy && !p.indexDone && p.indexError == "" {
		v.readHistoryOutline()
	}
	if f := v.findState(); f.placement == findAwaitingHistory && f.result.ItemID != "" && p.read == nil && p.error == "" {
		found := false
		for _, item := range d.Items {
			found = found || item.ID == f.result.ItemID
		}
		if !found {
			v.requestHistory(domain.HistoryQuery{AroundID: f.result.ItemID}, true)
		}
	}
}

func (v *View) requestHistory(q domain.HistoryQuery, replace bool) {
	p := v.historyPage
	if p == nil || p.read != nil || !v.Model.Connected {
		return
	}
	if p.summaryCancel != nil {
		p.summaryCancel()
		p.summaryCancel = nil
	}
	p.summaryBusy = false
	p.summaryIDs = nil
	q.SessionID, q.ThreadID, q.Rounds = p.session, p.source, v.Model.Preferences.Normalized().HistoryPageRounds
	q.Limit = 0
	q.Generation = v.Model.Snapshot.Generation
	// Refreshing the current page must preserve a manual reading position.
	window := v.Model.Details[p.session].History
	returnToLatest := replace && q.AroundID == "" && window != nil && window.Newer && !window.Invalidated
	findQuery, fromFind := v.findState().query, q.AroundID != "" && v.findState().placement == findAwaitingHistory
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	p.error = ""
	p.readNewer = q.After > 0
	p.direction = 0
	r := v.Model.BeginHistoryRead(p.session)
	r.ReturningToLatest = returnToLatest
	p.read = r
	finish := func() {
		cancel()
		if p.read == r {
			p.read = nil
			p.cancel = nil
			p.direction = 0
		}
		if v.Model.HistoryReads[p.session] == r {
			delete(v.Model.HistoryReads, p.session)
		}
	}
	if !v.do(app.Job{Context: ctx, Method: "session.history", Input: q, Apply: func(m *app.Model, b json.RawMessage, err error) {
		if v.historyPage != p || historyConnectionEpoch(m, p.connection) != p.epoch || historySessionSource(m, p.session, m.Details[p.session]) != p.source || ctx.Err() != nil || m.HistoryReads[p.session] != r {
			finish()
			return
		}
		if fromFind && (v.findState().query != findQuery || v.findState().mode == findClosed) {
			finish()
			return
		}
		defer finish()
		if err != nil {
			p.error = err.Error()
			return
		}
		var d domain.SessionDetail
		if json.Unmarshal(b, &d) != nil || d.Session.ID != p.session || d.History == nil {
			p.error = "历史内容与会话不匹配"
			return
		}
		if err = m.MergeHistoryPage(d, r, replace, q); err != nil {
			p.error = err.Error()
			return
		}
		v.historyBaseline = true
		if replace {
			v.toolArrivals = nil
			v.replyStreams = nil
			pendingForkGlide := v.historyExit != nil && !v.historyExit.in.Restart && v.historyExit.targetSession == p.session
			if q.AroundID != "" {
				if !fromFind {
					v.historyTarget = q.AroundID
				}
			} else if state := v.lists[p.session]; state != nil && !pendingForkGlide && (state.FollowingEnd() || returnToLatest) {
				state.ScrollToEnd()
				p.scrollEndPending = true
			}
		} else if q.After > 0 {
			if state := v.lists[p.session]; state != nil && state.el != nil {
				state.el.HoldPlace()
			}
		}
	}}) {
		finish()
		p.error = "设备忙，请重试加载历史"
	}
}

func (v *View) readHistoryOutline() {
	p := v.historyPage
	if p == nil {
		return
	}
	if _, ok := v.Model.HistoryOutlines[p.session]; !ok {
		v.Model.HistoryOutlines[p.session] = domain.HistoryOutline{SessionID: p.session, ThreadID: p.source}
	}
	q := domain.HistoryQuery{SessionID: p.session, ThreadID: p.source, Before: p.indexBefore, Limit: 1000, Generation: v.Model.Snapshot.Generation}
	ctx, cancel := context.WithCancel(context.Background())
	p.indexCancel = cancel
	p.indexBusy = true
	if !v.do(app.Job{Context: ctx, Method: "session.outline", Input: q, Apply: func(m *app.Model, b json.RawMessage, err error) {
		defer cancel()
		if v.historyPage != p || historyConnectionEpoch(m, p.connection) != p.epoch || ctx.Err() != nil || historySessionSource(m, p.session, m.Details[p.session]) != p.source {
			return
		}
		p.indexBusy = false
		p.indexCancel = nil
		var page domain.HistoryOutline
		if err == nil && (json.Unmarshal(b, &page) != nil || page.SessionID != p.session || page.ThreadID != p.source) {
			err = errors.New("提问目录与会话不匹配")
		}
		if err != nil {
			p.indexError = err.Error()
			return
		}
		index := m.HistoryOutlines[p.session]
		if index.ThreadID != p.source {
			index = domain.HistoryOutline{SessionID: p.session, ThreadID: p.source}
		}
		entries := map[string]domain.HistoryPrompt{}
		for _, list := range [][]domain.HistoryPrompt{page.Prompts, index.Prompts} {
			for _, entry := range list {
				entries[entry.ID] = entry
			}
		}
		index.Prompts = nil
		for _, entry := range entries {
			index.Prompts = append(index.Prompts, entry)
		}
		sort.Slice(index.Prompts, func(i, j int) bool { return index.Prompts[i].Order < index.Prompts[j].Order })
		index.Older, index.Sequence = page.Older, page.Sequence
		m.HistoryOutlines[p.session] = index
		if page.Older {
			if len(page.Prompts) == 0 {
				p.indexError = "提问目录没有推进"
				return
			}
			next := page.Prompts[len(page.Prompts)-1].Order
			if next <= 0 || p.indexBefore > 0 && next >= p.indexBefore {
				p.indexError = "提问目录没有推进"
				return
			}
			p.indexBefore = next
		} else {
			p.indexDone = true
		}
	}}) {
		cancel()
		p.indexBusy = false
		p.indexError = "设备忙，请重试加载提问目录"
	}
}

func (v *View) historyPageControl(t *n.Theme, newer bool) {
	d := v.Model.Details[v.Model.SessionID]
	p := v.historyPage
	if d.History == nil || p == nil {
		return
	}
	initial := v.Model.HistoryReads[v.Model.SessionID]
	if p.read != nil || initial != nil && initial.Pending {
		return
	}
	if p.error == "" && (newer || p.indexError == "") {
		return
	}
	if p.error != "" && newer != (p.readNewer && d.History.Newer) {
		return
	}
	label := "重试加载历史"
	q := domain.HistoryQuery{Before: d.History.First}
	if newer {
		q = domain.HistoryQuery{After: d.History.Last}
	}
	if !newer && p.indexError != "" {
		control().KeepFocus().Style(style.Height(20)).Label("重试加载提问目录").Tooltip(p.indexError).Children(func() {
			n.Text("重试加载提问目录").Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
		}).OnClick(func() {
			p.indexError = ""
			v.readHistoryOutline()
			v.bump(v.transcriptRev(v.Model.SessionID))
		})
		return
	}
	if !newer && !d.History.Older && p.error == "" {
		return
	}
	control().KeepFocus().Style(style.Height(20)).Label(label).Tooltip(p.error).Children(func() {
		n.Text(label).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
	}).OnClick(func() {
		if d.History.Invalidated {
			v.requestHistory(domain.HistoryQuery{}, true)
		} else {
			v.requestHistory(q, false)
		}
		v.bump(v.transcriptRev(v.Model.SessionID))
	})
}

func (v *View) positionHistoryTarget(state *transcriptList, rows []transcriptRow) {
	if v.historyTarget == "" {
		return
	}
	for i, row := range rows {
		if row.key == v.historyTarget {
			state.KeepRowWithinContent(i+1, 80)
			v.historyTarget = ""
			return
		}
	}
}

func (v *View) prefetchHistory(state *transcriptList, rows []transcriptRow) {
	d := v.Model.Details[v.Model.SessionID]
	p := v.historyPage
	if d.History != nil {
		if state.FollowingEnd() && !d.History.Newer {
			delete(v.Model.HistoryAnchors, v.Model.SessionID)
		} else if state != nil && state.el != nil {
			first, _ := state.el.Visible()
			at := min(max(0, first-1), len(rows)-1)
			for ; at >= 0; at-- {
				if rows[at].item.ID != "" {
					v.Model.HistoryAnchors[v.Model.SessionID] = rows[at].item.ID
					break
				}
			}
		}
	}
	initial := v.Model.HistoryReads[v.Model.SessionID]
	if d.History == nil || d.History.Invalidated || p == nil || p.read != nil || initial != nil && initial.Pending || p.error != "" || v.historyTarget != "" || v.findState().mode != findClosed || p.direction == 0 || v.frameTime.Sub(p.directionAt) > 350*time.Millisecond {
		return
	}
	before, after := state.ScrollEdges()
	var height float32
	if state != nil && state.el != nil {
		height = state.el.Bounds().H
	}
	// Give earlier pages time to arrive during a fast upward scroll. A page
	// can take several worker round trips when it contains long tool output.
	if p.direction < 0 && d.History.Older && before <= max(240, 2*height) {
		v.requestHistory(domain.HistoryQuery{Before: d.History.First}, false)
	} else if p.direction > 0 && d.History.Newer && after <= max(240, .75*height) {
		v.requestHistory(domain.HistoryQuery{After: d.History.Last}, false)
	}
}

func (v *View) historyInput(ev n.ScrollEvent) bool {
	p := v.historyPage
	if p == nil {
		return false
	}
	if ev.DY != 0 {
		p.direction = ev.DY
		if c := n.TryCurrent(); c != nil {
			p.directionAt = c.Now()
		} else if c := v.uiContext(); c != nil {
			p.directionAt = c.Now()
		} else {
			p.directionAt = time.Now()
		}
		v.bump(v.transcriptRev(v.Model.SessionID))
	}
	return false
}

func historyConnectionEpoch(m *app.Model, connection string) string {
	if state := m.DeviceStates[connection]; state != nil {
		return state.ConnectionEpoch
	}
	return m.ConnectionEpoch
}

func (v *View) readHistorySummary() {
	p := v.historyPage
	d := v.Model.Details[p.session]
	if len(p.summaryIDs) == 0 {
		for _, g := range d.History.Groups {
			p.summaryIDs = append(p.summaryIDs, g.ID)
		}
		h := *d.History
		h.SummaryDirty = 0
		d.History = &h
		v.Model.Details[p.session] = d
	}
	if len(p.summaryIDs) == 0 {
		return
	}
	id := p.summaryIDs[0]
	p.summaryIDs = p.summaryIDs[1:]
	ctx, cancel := context.WithCancel(context.Background())
	p.summaryCancel = cancel
	p.summaryBusy = true
	p.summaryAt = v.frameTime
	q := domain.HistoryQuery{Generation: v.Model.Snapshot.Generation, SessionID: p.session, ThreadID: p.source, AroundID: id, SummaryOnly: true}
	if !v.do(app.Job{Context: ctx, Method: "session.history", Input: q, Apply: func(m *app.Model, b json.RawMessage, err error) {
		defer cancel()
		if v.historyPage != p || ctx.Err() != nil || historyConnectionEpoch(m, p.connection) != p.epoch {
			return
		}
		p.summaryBusy = false
		p.summaryCancel = nil
		current := m.Details[p.session]
		if current.History == nil || current.History.Invalidated || historySessionSource(m, p.session, current) != p.source {
			return
		}
		var page domain.SessionDetail
		if err != nil || json.Unmarshal(b, &page) != nil || page.Session.ID != p.session || page.Session.ThreadID != p.source || page.History == nil {
			p.error = "工具状态更新失败，请重试加载历史"
			return
		}
		if current.History.LiveSequence > page.Sequence {
			h := *current.History
			h.SummaryDirty = current.History.LiveSequence
			current.History = &h
			m.Details[p.session] = current
			if ctx := v.uiContext(); ctx != nil {
				p.summaryAt = ctx.Now()
			} else {
				p.summaryAt = v.frameTime
			}
			return
		}
		h := *current.History
		h.Groups = append([]domain.HistoryToolGroup(nil), h.Groups...)
		for i, g := range h.Groups {
			for _, next := range page.History.Groups {
				if g.ID == next.ID {
					h.Groups[i] = next
				}
			}
		}
		current.History = &h
		m.Details[p.session] = current
	}}) {
		cancel()
		p.summaryBusy = false
		p.error = "设备忙，请重试加载历史"
	}
}

func (v *View) hasHistoryPageControl() bool {
	p := v.historyPage
	d := v.Model.Details[v.Model.SessionID]
	if p == nil || d.History == nil {
		return false
	}
	initial := v.Model.HistoryReads[v.Model.SessionID]
	return (p.error != "" && (!p.readNewer || !d.History.Newer) || p.indexError != "") && p.read == nil && (initial == nil || !initial.Pending)
}
