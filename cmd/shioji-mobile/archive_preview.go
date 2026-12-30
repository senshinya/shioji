//go:build ios || android

package main

import (
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"net"
	"runtime"
	"slices"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

const (
	archivePreviewCacheLimit       = 24
	archivePreviewInitialMaxRounds = 3
	archivePreviewFillMaxRounds    = 4
)

type archivePreviewCacheKey struct {
	deviceID   string
	sessionID  string
	threadID   string
	generation string
}

type archivePreviewStamp struct {
	revision        int64
	status          domain.ExecutionState
	completionID    string
	completionOrder int64
}

func makeArchivePreviewStamp(session domain.Session) archivePreviewStamp {
	stamp := archivePreviewStamp{
		revision: session.Revision,
		status:   session.Status,
	}
	if session.Completion != nil {
		stamp.completionID = session.Completion.ID
		stamp.completionOrder = session.Completion.Order
	}
	return stamp
}

// A running turn can produce new items without changing the session revision.
// Don't show a cached page if we are about to replace it with a fresh read.
func (stamp archivePreviewStamp) usable(current archivePreviewStamp, online bool) bool {
	if !online {
		return stamp.revision == current.revision
	}
	return stamp == current && !current.status.Active()
}

// The live model replaces entries in these slices as events arrive. Keep the
// same items and turn receipts for the lifetime of this read-only list.
func snapshotPreviewDetail(d domain.SessionDetail) domain.SessionDetail {
	d.Items = slices.Clone(d.Items)
	d.Turns = slices.Clone(d.Turns)
	d.Requests = slices.Clone(d.Requests)
	d.Works = slices.Clone(d.Works)
	if d.History != nil {
		h := *d.History
		h.Groups = slices.Clone(h.Groups)
		d.History = &h
	}
	return d
}

type archivePreviewCacheEntry struct {
	key    archivePreviewCacheKey
	stamp  archivePreviewStamp
	detail domain.SessionDetail
}

type archivePreviewCache struct {
	limit int
	ll    *list.List
	items map[archivePreviewCacheKey]*list.Element
}

func newArchivePreviewCache(limit int) *archivePreviewCache {
	if limit <= 0 {
		limit = archivePreviewCacheLimit
	}
	return &archivePreviewCache{
		limit: limit,
		ll:    list.New(),
		items: make(map[archivePreviewCacheKey]*list.Element, limit),
	}
}

func (c *archivePreviewCache) lookup(key archivePreviewCacheKey) (domain.SessionDetail, archivePreviewStamp, bool) {
	if c == nil || key.deviceID == "" || key.sessionID == "" {
		return domain.SessionDetail{}, archivePreviewStamp{}, false
	}
	el, ok := c.items[key]
	if !ok {
		return domain.SessionDetail{}, archivePreviewStamp{}, false
	}
	c.ll.MoveToFront(el)
	entry := el.Value.(*archivePreviewCacheEntry)
	return entry.detail, entry.stamp, true
}

func (c *archivePreviewCache) store(key archivePreviewCacheKey, stamp archivePreviewStamp, detail domain.SessionDetail) {
	if c == nil || key.deviceID == "" || key.sessionID == "" {
		return
	}
	if el, ok := c.items[key]; ok {
		entry := el.Value.(*archivePreviewCacheEntry)
		entry.stamp = stamp
		entry.detail = detail
		c.ll.MoveToFront(el)
		return
	}
	entry := &archivePreviewCacheEntry{key: key, stamp: stamp, detail: detail}
	c.items[key] = c.ll.PushFront(entry)
	for c.ll.Len() > c.limit {
		back := c.ll.Back()
		if back == nil {
			break
		}
		ev := c.ll.Remove(back).(*archivePreviewCacheEntry)
		delete(c.items, ev.key)
	}
}

func (a *mobileApp) previewHistoryCache() *archivePreviewCache {
	if a.archivePreviewCache == nil {
		a.archivePreviewCache = newArchivePreviewCache(archivePreviewCacheLimit)
	}
	return a.archivePreviewCache
}

func previewHistoryRounds(configured int, before int64) int {
	if configured <= 0 {
		configured = domain.DefaultHistoryRounds
	}
	limit := archivePreviewInitialMaxRounds
	if before > 0 {
		limit = archivePreviewFillMaxRounds
	}
	return max(1, min(configured, limit))
}

type archiveConversationPreview struct {
	window  *mygo.Window
	cancel  context.CancelFunc
	request string
}

type archiveTranscript struct {
	ctx         *ui.Context
	page        *ui.Signal[*domain.SessionDetail]
	list        *mobileTranscriptList
	runtime     mobileTranscriptRuntime
	timeline    mobileToolTimeline
	compaction  mobileCompaction
	fillEarlier func()
	fitHeight   func(float32)
}

// History callbacks can arrive in the owning session window or outside
// any window. The retained list must recompute in the preview's context.
func (p *archiveTranscript) showPage(detail domain.SessionDetail) {
	p.ctx.Batch(func() { p.page.Set(&detail) })
}

// The read-only card has no way to open individual groups. Keep the
// latest progress and one count for the current input. Use projected spans
// so partially loaded groups retain their history totals. The preview owns
// these rows and groups, but shares the original items with the conversation.
func (p *mobileTranscriptProjection) compactPreview() {
	if len(p.groups) == 0 {
		return
	}
	progress := func(item domain.Item) bool {
		return item.Kind == "assistant" && item.Phase == "commentary" && len(item.Questions) == 0 &&
			item.PlanProposal == nil && item.McpApp == nil && item.SystemNotice == nil && item.AutoApprovalReview == nil &&
			item.DelegationReport == nil && len(item.Attachments) == 0
	}
	summary, note, count := -1, -1, 0
	var turn string
	answered := false
	for _, row := range p.rows {
		if row.Footer != "" {
			continue
		}
		item := p.items[row.First]
		if item.TurnID != turn || item.Kind == "user" || item.Kind == "command" {
			turn, answered = item.TurnID, false
			summary, note, count = -1, -1, 0
		}
		if item.Kind == "assistant" && item.Phase == "final_answer" {
			answered = true
			summary, note = -1, -1
		}
		if answered {
			continue
		}
		if g, ok := p.groups[row.First]; ok {
			summary, count = row.First, count+g.Count
		} else if progress(item) {
			note = row.First
		} else if item.Kind == "assistant" && !domain.HistorySpacer(item) {
			summary, note, count = -1, -1, 0
		}
	}
	p.rows = slices.DeleteFunc(p.rows, func(row mobileclient.TranscriptRow) bool {
		if row.Footer != "" {
			return false
		}
		if g, ok := p.groups[row.First]; ok {
			if row.First != summary {
				delete(p.groups, row.First)
				return true
			}
			g.Count = count
			p.groups[row.First] = g
			return false
		}
		return row.First != note && progress(p.items[row.First])
	})
}

func (p *archiveConversationPreview) close() {
	if p != nil {
		p.cancel()
		p.window.Close()
	}
}

func (a *mobileApp) startArchiveConversationPreview(owner *mygo.Window, location app.SessionLocation, session domain.Session, request string) *archiveConversationPreview {
	ctx, cancel := context.WithCancel(context.Background())
	preview := &archiveConversationPreview{cancel: cancel, request: request}
	transcript := archiveTranscript{
		page:       ui.NewSignal[*domain.SessionDetail](nil),
		list:       newMobileTranscriptList(),
		timeline:   mobileToolTimeline{thread: session.ThreadID, bodies: make(map[string]*bool)},
		compaction: mobileCompaction{thread: session.ThreadID},
	}
	history := app.NewModel()
	status := ui.NewSignal("正在读取会话…")
	poolDev := a.poolDevice(location.DeviceID)
	if a.preview {
		poolDev = a.focusDevice()
	}
	local := poolDev != nil && location.DeviceID != "" && location.DeviceID == poolDev.model.Snapshot.DeviceID
	renderer := poolDev
	var m *app.Model
	if poolDev != nil {
		m = poolDev.model
	}
	device, signer, route := a.savedDevice(location.DeviceID), a.signer, a.routeDial()
	catalog := a.sessionCatalog(location.DeviceID)
	var epoch string
	if m != nil {
		epoch = m.ConnectionEpoch
	}
	generation := catalog.Snapshot.Generation
	remote := !local && device.Endpoint.DeviceID == location.DeviceID && signer != nil
	if remote {
		directory, _ := a.deviceDirectory(device)
		renderer = &mobileApp{mobileShared: a.mobileShared, model: history, directory: directory,
			previewResources: &previewImageResources{context: ctx, dial: func(ctx context.Context) (net.Conn, error) {
				last := errors.New("没有已验证的连接路径")
				for _, endpoint := range device.Endpoints() {
					if endpoint.DeviceID != location.DeviceID {
						continue
					}
					dial, cancel := context.WithTimeout(ctx, 5*time.Second)
					stream, err := a.splitRoot().sshPool.DialRoute(dial, endpoint, signer, route)
					cancel()
					if err == nil {
						return stream, nil
					}
					last = err
				}
				return nil, last
			}}}
		history.Preferences = a.preferences
		history.Snapshot.DeviceID = location.DeviceID
	}
	if renderer == nil {
		renderer = a.focusDevice()
	}
	var pending, failed bool
	canRead := func() bool {
		if failed || a.preview || ctx.Err() != nil || !a.pageCurrent(owner) {
			return false
		}
		if remote {
			return a.savedDevice(location.DeviceID).Endpoint.DeviceID == location.DeviceID
		}
		return local && !poolDev.closed && poolDev.model == m && m.Connected && m.ConnectionEpoch == epoch && m.Snapshot.Generation == generation
	}
	belongs := func(detail domain.SessionDetail) bool {
		return detail.Session.ID == session.ID && detail.Session.WorkspaceID == session.WorkspaceID &&
			detail.Session.ThreadID == session.ThreadID &&
			(detail.Session.Context.DeviceID == "" || detail.Session.Context.DeviceID == location.DeviceID)
	}
	cacheKey := archivePreviewCacheKey{
		deviceID:   location.DeviceID,
		sessionID:  session.ID,
		threadID:   session.ThreadID,
		generation: generation,
	}
	previewStamp := makeArchivePreviewStamp(session)
	read := func(before int64) {
		if pending || !canRead() {
			return
		}
		pending = true
		query := domain.HistoryQuery{SessionID: session.ID, ThreadID: session.ThreadID, Generation: generation,
			Before: before, Rounds: previewHistoryRounds(a.preferences.Normalized().HistoryPageRounds, before)}
		apply := func(page domain.SessionDetail, err error) {
			if !canRead() {
				return
			}
			pending = false
			failed = err != nil || !belongs(page) || page.History == nil || before > 0 && (page.History.First >= before || page.History.Last >= before)
			if !failed {
				failed = history.MergeHistoryPage(page, history.BeginHistoryRead(session.ID), before == 0, query) != nil
			}
			if failed {
				// A failed prefix read must leave the visible page intact.
				status.Set("无法读取记录，轻点可打开会话")
				return
			}
			history.Connected = true
			merged := history.Details[session.ID]
			if before == 0 {
				previewStamp = makeArchivePreviewStamp(merged.Session)
			}
			a.previewHistoryCache().store(cacheKey, previewStamp, merged)
			transcript.showPage(merged)
		}
		if remote {
			pool := a.splitRoot().sshPool
			go func() {
				read, cancel := context.WithTimeout(mobileclient.WithSSHPool(ctx, pool), sessionCatalogTimeout)
				defer cancel()
				page, err := mobileclient.ReadDeviceSessionHistory(read, device, signer, route, location, query)
				mygo.RunOnMain(func() { apply(page, err) })
			}()
			return
		}
		if poolDev == nil || poolDev.controller == nil || !poolDev.controller.Do(app.Job{Context: ctx, Method: "session.history", Input: query, ConnectionEpoch: epoch,
			Apply: func(current *app.Model, data json.RawMessage, err error) {
				if current != m {
					return
				}
				var page domain.SessionDetail
				if err == nil {
					err = json.Unmarshal(data, &page)
				}
				apply(page, err)
			},
		}) {
			apply(domain.SessionDetail{}, errors.New("连接执行设备后读取会话"))
		}
	}
	transcript.fillEarlier = func() {
		if h := history.Details[session.ID].History; h != nil && h.Older && h.First > 0 {
			read(h.First)
		}
	}
	var detail domain.SessionDetail
	if m != nil {
		detail = m.Details[session.ID]
	}
	cachedDetail, cachedStamp, cachedOK := a.previewHistoryCache().lookup(cacheKey)
	needRead := false
	switch {
	case local && belongs(detail) && detail.HasLoadedHistory() &&
		(detail.History == nil || !detail.History.Newer && !detail.History.Invalidated):
		history.Details[session.ID] = snapshotPreviewDetail(detail)
		history.Connected = true
	case cachedOK && belongs(cachedDetail) && cachedDetail.HasLoadedHistory() && cachedStamp.usable(previewStamp, canRead()):
		history.Details[session.ID] = cachedDetail
		history.Connected = true
	case !canRead():
		status.Set("连接设备后可预览会话记录")
	default:
		needRead = true
	}
	if initial, ok := history.Details[session.ID]; ok {
		transcript.showPage(initial)
		previewStamp = makeArchivePreviewStamp(initial.Session)
	}
	preview.window = a.page(session.Title, func() {
		c := ui.Current()
		transcript.ctx = c
		p := mobilePalette
		zoom := c.Zoom()
		c.Root().Style(s.Background(s.Transparent))
		// Keep the title and list bottom-aligned on the measurement surface.
		// UIKit owns the presentation, including changes to the menu size.
		height := ui.NewAnimated(88/zoom, ui.Animation{Duration: 260 * time.Millisecond, Ease: ui.EaseInOut})
		var contentBottom, lastHeight float32
		transcript.fitHeight = func(bottom float32) { contentBottom = bottom / zoom }
		card := ui.Column().Style(s.Position(s.Absolute), s.Bottom(0), s.Width(s.Fill), s.Height(height.Get), s.MaxHeight(s.Percent(100)), s.Background(p.canvas), s.Radius(24/zoom), s.Overflow(s.Clip))
		card.DrawOver(func(_ *ui.Painter, r ui.Rect) {
			if ctx.Err() != nil || runtime.GOOS == "ios" && pending && transcript.page.Peek() == nil {
				return
			}
			if needed := min(contentBottom-r.Y, c.Size().Peek().Height); needed > height.Target()+0.5 {
				if runtime.GOOS == "ios" {
					// Only reveal the list after the virtual rows have been
					// measured at the new height, never at an intermediate size.
					height.Jump(needed)
					return
				}
				if a.preferences.ReduceMotion {
					height.Jump(needed)
				} else {
					height.Set(needed)
				}
			}
			if visible := r.H * zoom; visible != lastHeight {
				lastHeight = visible
				a.callUIKit("fitContextPreview", map[string]any{
					"window": owner.NativeHandle(), "request": request, "height": visible,
				}, nil)
			}
		})
		card.Children(func() {
			label(session.Title, bodyTextSize, p.ink).Key("preview-title").Style(
				s.FontWeight(640), s.MaxLines(2), s.Padding(14, pageInset, 8),
			).Role(ui.RoleHeading)
			// Mount once. Older pages update the keyed rows of this same list.
			ui.Show(func() bool { return transcript.page.Get() != nil }, func() {
				renderer.renderTranscript(preview.window, session, *transcript.page.Peek(), false, nil, &transcript, nil, ui.Element{}, firstSubmissionView{})
			}, func() {
				ui.DynamicOn(status.Get, func(message string) {
					label(message, controlTextSize, p.secondary).Key("preview-status").Style(
						s.Padding(4, pageInset, transcriptItemGap),
					).Role(ui.RoleStatus).
						DrawOver(func(_ *ui.Painter, r ui.Rect) { transcript.fitHeight((r.Y + r.H) * zoom) })
				})
			})
		})
	})
	if needRead {
		read(0)
	}
	a.callUIKit("mountContextPreview", map[string]any{
		"window": owner.NativeHandle(), "preview": preview.window.NativeHandle(), "request": request,
	}, nil)
	return preview
}
