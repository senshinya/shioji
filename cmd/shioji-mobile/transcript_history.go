//go:build ios || android

package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

type transcriptEdge uint8

const (
	transcriptOlder transcriptEdge = iota
	transcriptNewer
	transcriptRefresh
)

type transcriptTurnKey string
type transcriptReplyKey string

var errTranscriptItemHidden = errors.New("此条记录不在会话正文中")

type transcriptPrefetch struct {
	direction float32
	inputAt   time.Time
	edge      transcriptEdge
	cancel    func()
}

type transcriptRefreshPosition struct {
	thread     string
	stale      *domain.HistoryWindow
	sequence   int64
	preserveAt time.Time
}

func (p *transcriptRefreshPosition) preserve(now time.Time, detail domain.SessionDetail, reconnecting bool, snapshotSequence int64) bool {
	if p.thread != detail.Session.ThreadID {
		*p = transcriptRefreshPosition{thread: detail.Session.ThreadID}
	}
	window := detail.History
	switch {
	case window == nil:
		p.stale = nil
	case (reconnecting || window.Invalidated) && detail.HasLoadedHistory():
		p.stale = window
		p.sequence = max(detail.Sequence, window.LiveSequence)
	case p.stale != nil:
		refreshed := p.stale.Invalidated || snapshotSequence > p.sequence && detail.Sequence > p.sequence
		if refreshed && window.First <= p.stale.Last && window.Last > p.stale.Last {
			p.preserveAt = now
		}
		p.stale = nil
	}
	return p.preserveAt == now
}

func (p *transcriptPrefetch) stop() {
	p.direction = 0
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
}

func (a *mobileApp) historyRefreshNotice(session domain.Session, detail domain.SessionDetail, interactive bool) {
	sid := session.ID
	if sid == "" || (!a.preview && a.controller == nil) || !a.model.Connected ||
		a.connectionPresentation().recovering() ||
		a.latestSessionEntry == sid || a.sessionLoadingTarget == sid ||
		len(detail.Items) == 0 || hasFreshLatestSessionHistory(detail, session) {
		return
	}
	read := a.model.HistoryReads[sid]
	if read == nil || read.Pending || read.Error == "" {
		return
	}
	p := palette()
	reason := friendlyMobileError(read.Error)
	mobileOverlayCardStyle(
		ui.Row().Style(s.Margin(3, pageInset), s.Padding(0, 10, 0, 10), s.MinHeight(mobileTapSize()), s.Gap(7), s.Align(s.Center)),
		p,
	).Children(func() {
		ui.Icon(wifiOffSymbol).Style(s.Width(15), s.Height(15), s.TextColor(mobilePalette.secondary)).PassThrough(true)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2), s.Padding(5, 0, 5, 0)).Children(func() {
			label("会话历史同步失败", captionTextSize, mobilePalette.warning).Role(ui.RoleStatus)
			if reason != "" {
				label(reason, captionTextSize, mobilePalette.secondary).Style(s.MaxLines(2), s.Ellipsis("…"))
			}
		})
		action("重试", func() {
			if a.controller == nil || !a.model.Connected {
				return
			}
			delete(a.model.HistoryReads, sid)
			if interactive || a.model.WorkerMinor < 37 {
				a.controller.Select(sid)
			} else {
				a.readTranscriptHistory(sid, detail, domain.HistoryQuery{})
			}
			a.refresh()
		}).Style(s.Padding(0, 2, 0, 2))
	})
}

func (a *mobileApp) reloadInvalidatedTranscript(parent *mygo.Window, detail domain.SessionDetail, p *transcriptPrefetch,
	current func() bool, allow bool) {
	h := detail.History
	if !allow || a.preview || a.controller == nil || h == nil || !h.Invalidated ||
		!a.model.Connected || a.model.ConnectionPhase != app.ConnectionIdle || a.model.WorkerMinor < 37 {
		return
	}
	sid := detail.Session.ID
	if sid == "" {
		return
	}
	if read := a.model.HistoryReads[sid]; read != nil && (read.Pending || read.Error != "") {
		return
	}
	p.stop()
	p.edge = transcriptRefresh
	p.cancel = a.beginTranscriptHistory(sid, detail, domain.HistoryQuery{}, parent, current, func(error) { p.cancel = nil })
}

func (a *mobileApp) prefetchTranscript(list ui.Element, state *mobileTranscriptList, p *transcriptPrefetch,
	parent *mygo.Window, detail domain.SessionDetail, current func() bool, allow bool) {
	c := ui.Current()
	ui.OnCleanup(p.stop)
	h := detail.History
	// A refresh of the displayed page owns the read until it completes.
	if h != nil && h.Invalidated && p.edge == transcriptRefresh && a.model.Connected {
		return
	}
	if !allow || h == nil || h.Invalidated || (!h.Older && !h.Newer) || !a.model.Connected || (!a.preview && a.model.WorkerMinor < 37) {
		p.stop()
		return
	}
	sid := detail.Session.ID
	list.OnScroll(func(event ui.ScrollEvent) bool {
		read := a.model.HistoryReads[sid]
		if event.DY != 0 && (read == nil || !read.Pending && read.Error == "") {
			p.direction, p.inputAt = event.DY, c.Now()
			a.bump(a.transcriptRev(sid))
		}
		return false
	})
	before, after := state.ScrollEdges()
	var height float32
	if state != nil && state.el != nil && state.el.Valid() {
		height = state.el.LayoutBounds().H
	}
	if height <= 0 && list.Valid() {
		height = list.LayoutBounds().H
	}
	read := a.model.HistoryReads[sid]
	if height <= 0 || p.direction == 0 || c.Now().Sub(p.inputAt) > 350*time.Millisecond || read != nil && (read.Pending || read.Error != "") {
		return
	}
	if p.direction < 0 && h.Older && before <= max(240, 2*height) {
		a.startTranscriptPage(p, parent, detail, transcriptOlder, current)
	} else if p.direction > 0 && h.Newer && after <= max(240, .75*height) {
		a.startTranscriptPage(p, parent, detail, transcriptNewer, current)
	}
}

func (a *mobileApp) startTranscriptPage(p *transcriptPrefetch, parent *mygo.Window, detail domain.SessionDetail, edge transcriptEdge, current func() bool) {
	p.edge, p.direction = edge, 0
	var query domain.HistoryQuery
	if !detail.History.Invalidated {
		if edge == transcriptOlder {
			query.Before = detail.History.First
		} else {
			query.After = detail.History.Last
		}
	}
	p.cancel = a.beginTranscriptHistory(detail.Session.ID, detail, query, parent, current, func(error) { p.cancel = nil })
}

func (a *mobileApp) transcriptHistoryControl(parent *mygo.Window, detail domain.SessionDetail,
	p *transcriptPrefetch, edge transcriptEdge, current func() bool) {
	sid := detail.Session.ID
	read := a.model.HistoryReads[sid]
	failedEdge := p.edge
	if !detail.History.Older {
		failedEdge = transcriptNewer
	} else if !detail.History.Newer {
		failedEdge = transcriptOlder
	}
	if read != nil && read.Pending && edge == p.edge {
		mobileContent(contentMaxWidth).Style(s.Padding(6, pageInset)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Spinner().Style(s.Width(14), s.Height(14), s.TextColor(mobilePalette.secondary)).PassThrough(true)
				text := "正在加载更早历史…"
				if edge == transcriptNewer {
					text = "正在加载更新历史…"
				}
				label(text, captionTextSize, mobilePalette.secondary).Role(ui.RoleStatus)
			})
		})
		return
	}
	if read == nil || read.Pending || read.Error == "" || edge != failedEdge || a.connectionPresentation().recovering() {
		ui.Spacer().Key(edge).Style(s.Height(0))
		return
	}
	control := mobileContent(contentMaxWidth).Style(s.Padding(0, pageInset))
	control.Children(func() {
		label(read.Error, captionTextSize, mobilePalette.warning)
		action("重试加载历史", func() { a.startTranscriptPage(p, parent, detail, edge, current) }).
			Style(s.AlignSelf(s.Start), s.Padding(0, 0, 0, 0)).Disabled(!a.model.Connected)
	})
}

func (a *mobileApp) readTranscriptHistory(sid string, detail domain.SessionDetail, query domain.HistoryQuery) {
	a.requestTranscriptHistory(sid, detail, query, nil, nil)
}

func (a *mobileApp) requestTranscriptHistory(sid string, detail domain.SessionDetail, query domain.HistoryQuery,
	owner *mygo.Window, done func(error)) {
	a.beginTranscriptHistory(sid, detail, query, owner, func() bool { return a.model.SessionID == sid }, done)
}

// A targeted read belongs to the surface that started it. Cancelling the
// read also releases the pending slot so another target can load immediately.
func (a *mobileApp) beginTranscriptHistory(sid string, detail domain.SessionDetail, query domain.HistoryQuery,
	owner *mygo.Window, current func() bool, done func(error)) func() {
	m := a.model
	if !m.Connected || m.HistoryReads[sid] != nil && m.HistoryReads[sid].Pending {
		return nil
	}
	query.SessionID, query.ThreadID = sid, detail.Session.ThreadID
	query.Generation, query.Rounds = m.Snapshot.Generation, m.Preferences.Normalized().HistoryPageRounds
	epoch := m.ConnectionEpoch
	latest := query.Before == 0 && query.After == 0 && query.AroundID == ""
	read := m.BeginHistoryRead(sid)
	ctx := context.Background()
	cleanup := func() {}
	abort := func() {}
	if owner != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		abort = func() {
			cancel()
			if m.HistoryReads[sid] == read {
				delete(m.HistoryReads, sid)
			}
		}
		unregister := owner.OnClosed(abort)
		cleanup = func() { unregister(); cancel() }
		stop := abort
		abort = func() { stop(); unregister() }
	}
	finish := func(page domain.SessionDetail, err error) {
		defer cleanup()
		if m.HistoryReads[sid] != read {
			return
		}
		if owner != nil && (!a.pageCurrent(owner) || !current() || m.Snapshot.Generation != query.Generation || m.ConnectionEpoch != epoch) {
			delete(m.HistoryReads, sid)
			return
		}
		read.Pending = false
		if err == nil {
			if page.Session.ID != sid || page.Session.WorkspaceID != detail.Session.WorkspaceID || page.Session.ThreadID != detail.Session.ThreadID {
				err = errors.New("会话历史已改变，请重试")
			} else if query.AroundID != "" && !slices.ContainsFunc(mobileclient.ConversationItems(page), func(item domain.Item) bool {
				return item.ID == query.AroundID
			}) {
				err = errTranscriptItemHidden
			} else {
				err = m.MergeHistoryPage(page, read, latest || query.AroundID != "", query)
				if err == nil && latest && detail.History != nil && detail.History.Newer && a.history[sid] != nil {
					a.history[sid].ScrollToEnd()
				}
			}
		}
		if err == errTranscriptItemHidden && owner != nil {
			delete(m.HistoryReads, sid)
		} else if err != nil {
			read.Error = err.Error()
			m.HistoryReads[sid] = read
		}
		if done != nil {
			done(err)
		}
	}
	if a.preview {
		if a.previewFind && (latest || query.AroundID != "" || query.After != 0) {
			finish(previewFindWindow(detail, query.AroundID), nil)
		} else if query.After != 0 {
			finish(previewRecentTranscript(detail), nil)
		} else if latest {
			if detail.History != nil && detail.History.Newer {
				detail = previewRecentTranscript(detail)
			}
			finish(detail, nil)
		} else {
			older := previewOlderTranscript(detail)
			if query.AroundID != "" {
				older.History.Newer = true
			}
			finish(older, nil)
		}
	} else if a.controller == nil || !a.controller.Do(app.Job{Context: ctx, Method: "session.history", Input: query, ConnectionEpoch: epoch,
		Apply: func(current *app.Model, data json.RawMessage, err error) {
			if current != m || a.model != m {
				cleanup()
				return
			}
			var page domain.SessionDetail
			if err == nil {
				err = json.Unmarshal(data, &page)
			}
			finish(page, err)
		},
	}) {
		finish(domain.SessionDetail{}, errors.New("设备忙，请重试加载历史"))
	}
	a.refresh()
	if !read.Pending {
		return nil
	}
	return abort
}
