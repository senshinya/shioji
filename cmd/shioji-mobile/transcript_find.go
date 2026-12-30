//go:build ios || android

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

const (
	inConversationFind = "在会话中查找"
	inParallelFind     = "在右栏会话中查找"
)

type mobileFindLocation struct {
	app.SessionLocation
	thread string
}

type mobileConversationFind struct {
	model      *app.Model
	owner      *mygo.Window
	source     domain.Session
	location   mobileFindLocation
	generation string
	right      bool
	query      string
	querySig   *ui.Signal[string]
	focus      bool
	ctx        *ui.Context
	run        *transcriptFindRun
}

func (f *mobileConversationFind) querySignal() *ui.Signal[string] {
	if f.querySig == nil {
		f.querySig = ui.NewSignal(f.query)
	}
	return f.querySig
}

type transcriptFindRun struct {
	term, epoch   string
	remote        bool
	revision      int64
	ready         time.Time
	cancelDelay   func()
	ctx           context.Context
	cancel        context.CancelFunc
	stopRead      func()
	busy, more    bool
	after         int64
	indexRevision int64
	matches       []domain.HistoryMatch
	total         int
	current       int
	item          string
	occurrence    int
	message       string
	readError     string
	mark          *transcriptFindMark
}

type transcriptFindMark struct {
	item       string
	text       string
	start, end int
	reveal     bool
	aligned    bool
	row        int
}

func (a *mobileApp) findLocation(s domain.Session) mobileFindLocation {
	return mobileFindLocation{app.SessionLocation{DeviceID: a.model.Snapshot.DeviceID,
		WorkspaceID: s.WorkspaceID, SessionID: s.ID}, s.ThreadID}
}

func (a *mobileApp) findVisible(owner *mygo.Window, sid string, right bool) bool {
	if sid == "" || !a.pageCurrent(owner) {
		return false
	}
	if !right {
		return a.model.SessionID == sid
	}
	root := a.splitRoot()
	left := root.focusDevice()
	if owner != root.detail || !root.wide || left.review != nil && !left.reviewBelongsToParallel(left.review) ||
		left.model.SessionID == "" {
		return false
	}
	if a.isParallelPane() {
		return a.model.SessionID == sid
	}
	return root.parallelDevice == nil && a.parallel == sid && a.model.SessionID != sid
}

func (a *mobileApp) findSlot(right bool) **mobileConversationFind {
	if right {
		return &a.parallelFind
	}
	return &a.find
}

func (a *mobileApp) openConversationFind(owner *mygo.Window, source domain.Session, right bool) {
	if !a.findVisible(owner, source.ID, right) {
		return
	}
	slot := a.findSlot(right)
	if f := *slot; f != nil && f.matchesScope(a, owner, source) {
		f.focus = true
	} else {
		closeFind(slot)
		*slot = a.newConversationFind(owner, source, right)
		(*slot).focus = true
	}
	a.refresh()
}

func (a *mobileApp) openConversationFindFromActions(page, parent *mygo.Window, sid string) {
	if !a.pageCurrent(page) || a.sessionByID(sid).ID == "" {
		return
	}
	if a.wide && a.detail != nil && a.chat == nil {
		a.openSession(sid)
		a.openConversationFind(a.detail, a.session(), false)
		if parent == a.home {
			// Actions opened from the sidebar are on its own navigation stack.
			a.callUIKit("showPage", map[string]uintptr{"window": a.home.NativeHandle()}, nil)
		}
		a.callUIKit("showPage", map[string]uintptr{"window": a.detail.NativeHandle()}, nil)
		return
	}
	a.openSessionFrom(page, sid)
	if a.chat != nil {
		a.openConversationFind(a.chat, a.session(), false)
	}
}

func (a *mobileApp) newConversationFind(owner *mygo.Window, source domain.Session, right bool) *mobileConversationFind {
	return &mobileConversationFind{owner: owner, model: a.model, source: source, location: a.findLocation(source),
		generation: a.model.Snapshot.Generation, right: right}
}

func (a *mobileApp) closeConversationFind() { closeFind(&a.find) }

func (a *mobileApp) takeFindShortcut(owner *mygo.Window) bool {
	if owner == nil || a.findShortcutPage != owner {
		return false
	}
	a.findShortcutPage = nil
	return a.pageCurrent(owner)
}

func closeFind(slot **mobileConversationFind) {
	if f := *slot; f != nil {
		f.stop()
		*slot = nil
	}
}

func (a *mobileApp) suspendParallelFind() {
	if f := a.parallelFind; f != nil {
		root := a.splitRoot()
		if root.parallelFindQueries == nil {
			root.parallelFindQueries = make(map[mobileFindLocation]string)
		}
		root.parallelFindQueries[f.location] = f.query
		closeFind(&a.parallelFind)
	}
}

func (a *mobileApp) suspendRightPaneFind() {
	if pane := a.parallelDevice; pane != nil {
		pane.suspendParallelFind()
	} else {
		a.suspendParallelFind()
	}
}

func (r *transcriptFindRun) stopDelay() {
	if r.cancelDelay != nil {
		r.cancelDelay()
		r.cancelDelay = nil
	}
}

func (f *mobileConversationFind) stop() {
	if r := f.run; r != nil {
		r.stopDelay()
		r.cancel()
		if r.stopRead != nil {
			r.stopRead()
		}
	}
}

func (f *mobileConversationFind) matchesScope(a *mobileApp, owner *mygo.Window, source domain.Session) bool {
	return f.owner == owner && a.findVisible(owner, source.ID, f.right) && f.model == a.model &&
		f.generation == a.model.Snapshot.Generation && a.findLocation(source) == f.location
}

func (a *mobileApp) resolveConversationFind(parent *mygo.Window, source domain.Session, detail domain.SessionDetail,
	right bool, shortcut func(ui.Modifiers, ui.Key) bool) *mobileConversationFind {
	slot := a.findSlot(right)
	f := *slot
	if f != nil && !f.matchesScope(a, parent, source) {
		closeFind(slot)
		f = nil
	}
	if f == nil && right && a.findVisible(parent, source.ID, true) {
		root := a.splitRoot()
		key := a.findLocation(source)
		if query, ok := root.parallelFindQueries[key]; ok {
			delete(root.parallelFindQueries, key)
			f = a.newConversationFind(parent, source, true)
			f.query = query
			*slot = f
		}
	}
	// A focused MyGo surface can receive the hardware key before UIKit's command.
	if shortcut(ui.Cmd, ui.KeyF) && (f == nil || !f.focus) {
		a.openConversationFind(parent, source, right)
		f = *slot
	}
	if f == nil {
		return nil
	}
	f.refresh(a, source.Revision, detail)
	if shortcut(ui.Cmd, ui.KeyG) {
		f.step(a, 1)
	}
	if shortcut(ui.Cmd|ui.Shift, ui.KeyG) {
		f.step(a, -1)
	}
	return f
}

func (a *mobileApp) conversationFind(parent *mygo.Window, source domain.Session, detail domain.SessionDetail,
	right bool, shortcut func(ui.Modifiers, ui.Key) bool) *mobileConversationFind {
	f := a.resolveConversationFind(parent, source, detail, right, shortcut)
	if f != nil {
		a.renderConversationFindBar(parent, source, detail, right, f)
	}
	return f
}

func (a *mobileApp) renderConversationFindBar(parent *mygo.Window, source domain.Session, detail domain.SessionDetail,
	right bool, f *mobileConversationFind) {
	c := ui.Current()
	if f == nil {
		return
	}
	slot := a.findSlot(right)
	closePanel := func() {
		closeFind(slot)
		a.bump(a.signals().findRev)
	}
	fieldLabel, closeLabel, buttonPrefix := inConversationFind, "关闭会话查找", ""
	if right {
		fieldLabel, closeLabel, buttonPrefix = inParallelFind, "关闭右栏查找", "右栏"
	}
	p := palette()
	qSig := f.querySignal()
	liveSessionDetail := func() (domain.Session, domain.SessionDetail) {
		cur := source
		if cur.ID != "" {
			if latest := a.sessionByID(cur.ID); latest.ID != "" {
				cur = latest
			}
		}
		curDetail := detail
		if cur.ID != "" && a.model != nil {
			curDetail = a.model.Details[cur.ID]
		}
		return cur, curDetail
	}
	controls := mobileContent(contentMaxWidth).Style(
		style.Padding(4, pageInset, 2, pageInset),
		style.Gap(4),
		mobileLiftFadeStyle(180*time.Millisecond, -8),
	)
	controls.Children(func() {
		row := mobileOverlayCardStyle(
			ui.Row().Key("find-field").Style(style.Width(style.Fill), style.MinHeight(mobileTapSize()), style.Padding(0, 1, 0, 10), style.Align(style.Center), style.Gap(6)),
			p,
		)
		row.Children(func() {
			ui.Icon(searchSymbol).Style(style.Width(16), style.Height(16), style.TextColor(mobilePalette.secondary), style.NoShrink(true)).PassThrough(true)
			field := ui.TextInputBase(qSig).Placeholder("查找…").
				OnChange(func() {
					f.query = qSig.Peek()
					a.bump(a.signals().findRev)
				}).
				OnTextKey(func(key ui.TextKey) bool {
					switch key.Key {
					case ui.KeyEnter:
						cur, curDetail := liveSessionDetail()
						r := f.run
						typed := strings.TrimSpace(key.Text())
						if r == nil || typed != r.term || !r.ready.IsZero() {
							f.query = key.Text()
							qSig.Set(f.query)
							f.refresh(a, cur.Revision, curDetail)
							if f.run != nil && !f.run.ready.IsZero() {
								f.run.ready = c.Now()
								f.refresh(a, cur.Revision, curDetail)
							}
							a.bump(a.signals().findRev, a.transcriptRev(cur.ID))
							return true
						}
						step := 1
						if key.Mods&ui.Shift != 0 {
							step = -1
						}
						f.step(a, step)
						a.bump(a.signals().findRev, a.transcriptRev(cur.ID))
						return true
					case ui.KeyEscape:
						closePanel()
						return true
					}
					return false
				}).Key("find-query").Label(fieldLabel).
				Style(
					style.Grow(1),
					style.MinWidth(0),
					style.Height(mobileTapSize()),
					style.Padding(0, 0, 0, 0),
					style.FontSize(mobileScaledSize(controlTextSize)),
					style.TextColor(mobilePalette.ink),
					style.PlaceholderColor(mobilePalette.secondary),
				)

			if f.focus {
				field.AutoFocus()
				f.focus = false
			}
			ui.Dynamic(func() {
				sig := a.signals()
				sig.findRev.Get()
				a.transcriptRev(source.ID).Get()
				q := qSig.Get()
				r := f.run
				showCount := r != nil && r.current >= 0
				if q != "" {
					iconButton("清除查找内容", closeSymbol, 13, func() {
						f.query = ""
						qSig.Set("")
						f.focus = true
						field.Focus()
						a.bump(a.signals().findRev, a.transcriptRev(source.ID))
					}).Style(style.Width(34), style.Height(34), style.MinWidth(34), style.MinHeight(34)).KeepFocus()
				}
				if showCount {
					total := fmt.Sprint(r.total)
					if r.more || r.busy {
						total += "+"
					}
					count := fmt.Sprintf("%d / %s", r.current+1, total)
					oneLine(count, captionTextSize, mobilePalette.secondary).Style(style.NoShrink(true))
				}
				for _, delta := range []int{-1, 1} {
					title, icon := "上一处匹配", upSymbol
					if delta > 0 {
						title, icon = "下一处匹配", downSymbol
					}
					index := 0
					if r != nil {
						index = r.current + delta
					}
					disabled := !showCount || r.more && (index < 0 || index >= r.total)
					d := delta
					iconButton(buttonPrefix+title, icon, 15, func() {
						f.step(a, d)
						a.bump(a.signals().findRev, a.transcriptRev(source.ID))
					}).Style(style.Width(mobileHeaderSize()), style.Height(mobileHeaderSize()), style.MinWidth(mobileHeaderSize()), style.MinHeight(mobileHeaderSize())).KeepFocus().Disabled(disabled)
				}
			})
			mobileHeaderButton(closeLabel, closeSymbol, closePanel)
		})
		type findStatus struct {
			caption string
			retry   bool
		}
		ui.DynamicOn(func() findStatus {
			sig := a.signals()
			sig.findRev.Get()
			sig.detailRev.Get()
			a.transcriptRev(source.ID).Get()
			_, curDetail := liveSessionDetail()
			r := f.run
			if r == nil {
				return findStatus{}
			}
			showCount := r.current >= 0
			caption := r.message
			switch {
			case r.readError != "":
				caption = r.readError
			case !r.ready.IsZero() || (r.more || r.busy) && !showCount:
				caption = "正在查找…"
			case r.stopRead != nil:
				caption = "正在读取匹配消息…"
			case caption == "" && r.term != "" && !showCount:
				caption = "没有匹配"
			}
			if r.term != "" && !r.remote && !a.preview && curDetail.History != nil && (curDetail.History.Older || curDetail.History.Newer) {
				if caption != "" {
					caption += " · "
				}
				caption += "仅查找已加载的消息"
			}
			return findStatus{caption, r.message != "" && r.remote || r.readError != "" && r.item != ""}
		}, func(status findStatus) {
			if status.caption != "" {
				ui.Row().Key("find-status").Style(
					style.MinHeight(20),
					style.Padding(0, 10, 0, 10),
					style.Gap(6),
					style.Align(style.Center),
					mobileLiftFadeStyle(140*time.Millisecond, -4),
				).Children(func() {
					label(status.caption, captionTextSize, mobilePalette.secondary).Style(style.Grow(1), style.MinWidth(0))
					if status.retry {
						action("重试查找", func() {
							r := f.run
							if r == nil {
								return
							}
							if r.readError != "" {
								f.selectMatch(a, r.current)
							} else if r.remote && len(r.matches) > 0 {
								r.message = ""
								r.more = true
								f.readMatches(a, r)
							} else {
								f.stop()
								f.run = nil
							}
							a.bump(a.signals().findRev, a.transcriptRev(source.ID))
						}).KeepFocus()
					}
				})
			}
		})
	})
}

func (f *mobileConversationFind) refresh(a *mobileApp, revision int64, detail domain.SessionDetail) {
	c := ui.TryCurrent()
	if c == nil {
		c = f.ctx
	}
	if c != nil {
		f.ctx = c
	}
	now := time.Now()
	if c != nil {
		now = c.Now()
	}
	term := strings.TrimSpace(f.query)
	remote := a.model.Connected && a.model.WorkerMinor >= 37 && a.controller != nil
	r := f.run
	sameQuery := r != nil && r.term == term && r.remote == remote && r.epoch == a.model.ConnectionEpoch
	changedHistory := sameQuery && r.ready.IsZero() && r.revision != revision && !r.busy && !r.more && r.message == "" && r.stopRead == nil
	if !sameQuery || changedHistory {
		f.stop()
		ctx, cancel := context.WithCancel(context.Background())
		old := r
		r = &transcriptFindRun{term: term, epoch: a.model.ConnectionEpoch, remote: remote, revision: revision,
			ctx: ctx, cancel: cancel, current: -1}
		if changedHistory {
			r.item, r.occurrence, r.mark = old.item, old.occurrence, old.mark
		}
		f.run = r
		switch {
		case term == "":
		case len(term) > 256 || !utf8.ValidString(term):
			r.message = "查找内容最多 256 字节"
		default:
			r.ready = now.Add(160 * time.Millisecond)
		}
	}
	if !r.ready.IsZero() {
		if wait := r.ready.Sub(now); wait > 0 {
			if c != nil && r.cancelDelay == nil {
				r.cancelDelay = c.After(wait, func() {
					r.cancelDelay = nil
					a.bump(a.signals().findRev, a.transcriptRev(f.source.ID))
				})
			}
			return
		}
		r.stopDelay()
		r.ready = time.Time{}
		r.revision = revision
		if !r.remote {
			if a.previewFind {
				detail.Items = append(previewFindWindow(detail, "older-reply").Items, previewFindWindow(detail, "").Items...)
			}
			r.matches, r.total = findLoadedMessages(detail, term)
			f.selectInitialMatch(a, r)
		} else {
			r.more = true
		}
	}
	if r.more && !r.busy && r.message == "" {
		f.readMatches(a, r)
	}
}

func findLoadedMessages(detail domain.SessionDetail, term string) ([]domain.HistoryMatch, int) {
	var matches []domain.HistoryMatch
	total := 0
	needle := strings.ToLower(term)
	for _, item := range mobileclient.ConversationItems(detail) {
		if domain.HookNotice(item) || domain.HistorySpacer(item) {
			continue
		}
		if item.Kind != "user" && item.Kind != "assistant" {
			continue
		}
		if item.Kind == "assistant" && (item.PlanProposal != nil || domain.BrowserCompleteDirective(item.Text)) {
			continue
		}
		count := strings.Count(strings.ToLower(item.Text), needle)
		if count > 0 {
			matches = append(matches, domain.HistoryMatch{ID: item.ID, Kind: item.Kind, Order: item.Order, Count: count})
			total += count
		}
	}
	return matches, total
}

func (f *mobileConversationFind) readMatches(a *mobileApp, r *transcriptFindRun) {
	q := domain.HistorySearchQuery{HistoryQuery: domain.HistoryQuery{SessionID: f.source.ID, ThreadID: f.source.ThreadID,
		Generation: f.generation, After: r.after}, Query: r.term}
	r.busy = true
	if a.controller.Do(app.Job{Context: r.ctx, ConnectionEpoch: r.epoch, Method: "session.matches", Input: q,
		Apply: func(m *app.Model, data json.RawMessage, err error) {
			if !f.current(a, r) {
				return
			}
			r.busy = false
			var page domain.HistoryMatches
			if err == nil {
				err = json.Unmarshal(data, &page)
			}
			if err == nil && (page.SessionID != q.SessionID || page.ThreadID != q.ThreadID || page.Query != q.Query) {
				err = errors.New("查找结果与会话不匹配")
			}
			if err == nil && page.More && len(page.Matches) == 0 {
				err = errors.New("查找结果未继续推进")
			}
			if err == nil && r.after > 0 && page.Revision != r.indexRevision {
				r.busy, r.more, r.revision = false, false, -1
				a.bump(a.signals().findRev, a.transcriptRev(f.source.ID))
				return
			}
			after := r.after
			for _, match := range page.Matches {
				if match.Order <= after || match.Count < 1 || match.ID == "" {
					err = errors.New("查找结果未继续推进")
					break
				}
				after = match.Order
			}
			if err != nil {
				r.more, r.message = false, err.Error()
				a.bump(a.signals().findRev)
				return
			}
			r.after, r.more, r.indexRevision = after, page.More, page.Revision
			detail := m.Details[q.SessionID]
			hidden := hiddenFindItems(detail)
			for _, match := range page.Matches {
				if match.Kind != "" && match.Kind != "user" && match.Kind != "assistant" {
					continue
				}
				if !hidden[match.ID] {
					r.matches = append(r.matches, match)
					r.total += match.Count
				}
			}
			f.selectInitialMatch(a, r)
			a.bump(a.signals().findRev, a.transcriptRev(f.source.ID))
		},
	}) {
		return
	}
	r.busy, r.more, r.message = false, false, "设备忙，请重试查找"
	a.bump(a.signals().findRev)
}

func hiddenFindItems(detail domain.SessionDetail) map[string]bool {
	hidden := make(map[string]bool)
	visible := make(map[string]bool)
	for _, item := range mobileclient.ConversationItems(detail) {
		visible[item.ID] = true
	}
	for _, item := range detail.Items {
		if !visible[item.ID] {
			hidden[item.ID] = true
		}
	}
	for _, work := range detail.Works {
		if work.SourceItemID != "" {
			hidden[work.SourceItemID] = true
		}
	}
	return hidden
}

func (f *mobileConversationFind) current(a *mobileApp, r *transcriptFindRun) bool {
	return r != nil && *a.findSlot(f.right) == f && f.run == r && r.ctx.Err() == nil &&
		r.term == strings.TrimSpace(f.query) && r.epoch == a.model.ConnectionEpoch &&
		f.matchesScope(a, f.owner, a.sessionByID(f.source.ID))
}

func (f *mobileConversationFind) step(a *mobileApp, delta int) {
	r := f.run
	if r == nil || r.current < 0 {
		return
	}
	index := r.current + delta
	if r.more && (index < 0 || index >= r.total) {
		return
	}
	f.selectMatch(a, (index+r.total)%r.total)
}

func (f *mobileConversationFind) selectInitialMatch(a *mobileApp, r *transcriptFindRun) {
	if r.current >= 0 {
		return
	}
	offset := 0
	for _, entry := range r.matches {
		if entry.ID == r.item {
			f.selectMatch(a, offset+min(r.occurrence, entry.Count-1))
			return
		}
		offset += entry.Count
	}
	if r.total > 0 && (r.item == "" || !r.more) {
		f.selectMatch(a, 0)
	} else if !r.more {
		r.mark = nil
	}
}

func (f *mobileConversationFind) selectMatch(a *mobileApp, index int) {
	r := f.run
	if !f.current(a, r) || index < 0 || index >= r.total {
		return
	}
	if r.stopRead != nil {
		r.stopRead()
		r.stopRead = nil
	}
	r.current, r.readError = index, ""
	for i, entry := range r.matches {
		if index < entry.Count {
			f.locateMatch(a, r, i, index)
			return
		}
		index -= entry.Count
	}
}

func (f *mobileConversationFind) locateMatch(a *mobileApp, r *transcriptFindRun, index, occurrence int) {
	entry := r.matches[index]
	r.item, r.occurrence = entry.ID, occurrence
	locate := func() {
		if !f.current(a, r) || r.item != entry.ID {
			return
		}
		items := mobileclient.ConversationItems(a.model.Details[f.source.ID])
		if i := slices.IndexFunc(items, func(item domain.Item) bool { return item.ID == entry.ID }); i >= 0 {
			if items[i].Kind != "user" && items[i].Kind != "assistant" || domain.HookNotice(items[i]) || domain.HistorySpacer(items[i]) ||
				items[i].Kind == "assistant" && (items[i].PlanProposal != nil || domain.BrowserCompleteDirective(items[i].Text)) {
				current := r.current - occurrence
				r.matches = slices.Delete(r.matches, index, index+1)
				r.total -= entry.Count
				r.current = -1
				if r.total != 0 {
					f.selectMatch(a, min(current, r.total-1))
				} else {
					r.mark = nil
				}
				return
			}
			start, end := domain.FindLiteral(items[i].Text, r.term, occurrence)
			if r.mark == nil || r.mark.item != entry.ID || r.mark.text != items[i].Text || r.mark.start != start {
				r.mark = &transcriptFindMark{item: entry.ID, text: items[i].Text, start: start, end: end, reveal: true}
			}
			if start < 0 {
				r.readError = "匹配位置超出当前可读内容"
			}
		}
	}
	detail := a.model.Details[f.source.ID]
	if slices.ContainsFunc(mobileclient.ConversationItems(detail), func(item domain.Item) bool { return item.ID == entry.ID }) {
		locate()
		return
	}
	r.mark = nil
	detail.Session = a.sessionByID(f.source.ID)
	current := func() bool { return f.current(a, r) && r.item == entry.ID }
	r.stopRead = a.beginTranscriptHistory(f.source.ID, detail, domain.HistoryQuery{AroundID: entry.ID}, f.owner, current, func(err error) {
		r.stopRead = nil
		if !f.current(a, r) {
			return
		}
		switch {
		case err == errTranscriptItemHidden:
			current := r.current - occurrence
			r.matches = slices.Delete(r.matches, index, index+1)
			r.total -= entry.Count
			r.current = -1
			if r.total != 0 {
				f.selectMatch(a, min(current, r.total-1))
			}
		case err != nil:
			r.readError = err.Error()
		default:
			locate()
		}
	})
	if r.stopRead == nil && r.mark == nil && r.current >= 0 && r.readError == "" {
		r.readError = "暂时无法读取匹配消息"
	}
}

func (f *mobileConversationFind) decoration(item domain.Item, state *mobileTranscriptList, bounds func() ui.Rect) *markdown.RangeDecoration {
	c := ui.Current()
	mark := f.run.mark
	if mark == nil || item.ID != mark.item || mark.text != item.Text || mark.start < 0 {
		return nil
	}
	highlight := style.RGBA(255, 212, 56, .58)
	if ui.Untrack(c.Theme).Dark {
		highlight = style.RGBA(255, 201, 38, .37)
	}
	align := func(box ui.Rect) {
		if f.run == nil || f.run.mark != mark || mark.aligned || state == nil {
			return
		}
		var viewport ui.Rect
		if state.el != nil && state.el.Valid() {
			viewport = state.el.LayoutBounds()
		}
		row := bounds()
		if viewport.H <= 0 || row.H <= 0 {
			return
		}
		mark.aligned = true
		if box.Y < viewport.Y+4 || box.Y+box.H > viewport.Y+viewport.H-4 {
			y := max(8, viewport.H*.25) - (box.Y - row.Y)
			state.ScrollToRowWithinContent(mark.row, y, mobilePositionMotion())
		}
	}
	return &markdown.RangeDecoration{Start: mark.start, End: mark.end, Locate: align, Draw: func(p *ui.Painter, box ui.Rect) {
		if f.run == nil || f.run.mark != mark {
			return
		}
		align(box)
		p.Fill(ui.Rect{X: box.X - 1, Y: box.Y, W: box.W + 2, H: box.H}, highlight, 3)
	}}
}

func decorateTranscriptText(el ui.Element, text string, mark *markdown.RangeDecoration, displayOffset func(int, bool) int) {
	if mark == nil || mark.Start < 0 || mark.End > len(text) {
		return
	}
	start, end := utf8.RuneCountInString(text[:mark.Start]), utf8.RuneCountInString(text[:mark.End])
	if displayOffset != nil {
		start, end = displayOffset(start, false), displayOffset(end, true)
	}
	el.Draw(func(p *ui.Painter, _ ui.Rect) {
		for _, box := range el.TextRangeRects(start, end) {
			mark.Draw(p, box)
		}
	})
}
