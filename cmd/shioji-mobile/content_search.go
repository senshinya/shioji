//go:build ios || android

package main

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

type mobileContentSearch struct {
	query, submitted, problem string
	searchAt                  time.Time
	stop                      context.CancelFunc
	pending, failed           int
	results                   [][]mobileclient.DeviceSearchHit
	cursor                    [2]string
	listEl                    *ui.ListElement[mobileclient.DeviceSearchHit, [2]string]
	opening                   *mobileclient.DeviceSearchHit
	openDeadline              time.Time
	openError                 string
	rev                       *ui.Signal[uint64]
}

func (s *mobileContentSearch) signal() *ui.Signal[uint64] {
	if s.rev == nil {
		s.rev = ui.NewSignal(uint64(0))
	}
	return s.rev
}

func (s *mobileContentSearch) bump() {
	if s != nil && s.rev != nil {
		s.rev.Set(s.rev.Peek() + 1)
	}
}

func searchHitKey(hit mobileclient.DeviceSearchHit) [2]string {
	return [2]string{hit.DeviceID, hit.SessionID}
}

func (s *mobileContentSearch) cancel() {
	if s.stop != nil {
		s.stop()
		s.stop = nil
	}
}

func (s *mobileContentSearch) change(query string) {
	term := strings.TrimSpace(query)
	if term == strings.TrimSpace(s.query) {
		s.query = query
		return
	}
	s.cancel()
	rev := s.rev
	*s = mobileContentSearch{query: query, rev: rev}
	if term != "" {
		s.searchAt = time.Now().Add(220 * time.Millisecond)
	}
	s.bump()
}

func (s *mobileContentSearch) read(a *mobileApp, w *mygo.Window) {
	defer s.bump()
	s.cancel()
	rev := s.rev
	*s = mobileContentSearch{query: s.query, submitted: strings.TrimSpace(s.query), rev: rev}
	if s.submitted == "" {
		return
	}
	if len(s.submitted) > 256 || !utf8.ValidString(s.submitted) {
		s.problem = "查找内容最多 256 字节"
		return
	}
	if a.preview {
		var hits []mobileclient.DeviceSearchHit
		model := a.model
		for _, session := range model.Snapshot.Sessions {
			ws := a.workspace(session.WorkspaceID)
			hit := domain.SearchResult{SessionID: session.ID, WorkspaceID: ws.ID,
				Title: session.Title, Archived: session.Archived || ws.Archived}
			for _, item := range model.Details[session.ID].Items {
				if item.Kind != "user" && item.Kind != "assistant" || domain.HookNotice(item) || domain.HistorySpacer(item) ||
					item.Kind == "assistant" && (item.PlanProposal != nil || domain.BrowserCompleteDirective(item.Text)) {
					continue
				}
				if start, _ := domain.FindLiteral(item.Text, s.submitted, 0); start >= 0 {
					hit.ItemID, hit.Snippet = item.ID, item.Text
					break
				}
			}
			if start, _ := domain.FindLiteral(session.Title, s.submitted, 0); hit.ItemID != "" || start >= 0 {
				hits = append(hits, mobileclient.DeviceSearchHit{SearchResult: hit, DeviceID: model.Snapshot.DeviceID,
					DeviceAddress: a.deviceName(), WorkspaceName: ws.Name, ThreadID: session.ThreadID})
			}
		}
		s.results = [][]mobileclient.DeviceSearchHit{hits}
		return
	}
	devices := a.savedDevices.Devices
	if len(devices) == 0 {
		s.problem = "没有可搜索的设备"
		return
	}
	signer, err := a.identity()
	if err != nil {
		s.problem = "无法读取设备连接身份"
		return
	}
	route, term := a.routeDial(), s.submitted
	pool := a.splitRoot().sshPool
	search, cancel := context.WithCancel(context.Background())
	s.stop = cancel
	s.results, s.pending = make([][]mobileclient.DeviceSearchHit, len(devices)), len(devices)
	for index, device := range devices {
		var active mobileclient.Endpoint
		if live := a.poolDevice(device.Endpoint.DeviceID); live != nil {
			active = live.activeEndpoint()
		}
		go func() {
			ctx, cancel := context.WithTimeout(mobileclient.WithSSHPool(search, pool), 15*time.Second)
			defer cancel()
			hits, err := mobileclient.SearchDevice(ctx, device, active, signer, route, term)
			mygo.RunOnMain(func() {
				if search.Err() != nil || !a.pageCurrent(w) {
					return
				}
				s.pending--
				if err != nil {
					s.failed++
				} else {
					s.results[index] = hits
				}
				s.bump()
			})
		}()
	}
}

func (s *mobileContentSearch) open(a *mobileApp, w *mygo.Window, hit mobileclient.DeviceSearchHit) {
	if s.opening != nil || s.submitted == "" || s.submitted != strings.TrimSpace(s.query) {
		return
	}
	defer s.bump()
	s.openError = ""
	if a.preview {
		a.focusDevice().finishContentSearch(w, hit.SearchResult)
		return
	}
	dev, err := a.acquireDevice(hit.DeviceID, acquireFocus)
	if err != nil {
		s.openError = err.Error()
		return
	}
	a.setFocusedDevice(dev)
	s.opening, s.openDeadline = &hit, time.Now().Add(15*time.Second)
}

func (a *mobileApp) finishContentSearch(w *mygo.Window, hit domain.SearchResult) {
	if w == a.home {
		a.callUIKit("closeSearch", nil, nil)
	}
	a.openHistoryMatch(w, hit)
}

func (s *mobileContentSearch) update(a *mobileApp, w *mygo.Window) {
	c := ui.Current()
	if !s.searchAt.IsZero() {
		if delay := s.searchAt.Sub(c.Now()); delay > 0 {
			cancel := c.After(delay, func() { s.bump() })
			ui.OnCleanup(cancel)
		} else {
			s.read(a, w)
		}
	}
	if s.opening == nil {
		return
	}
	hit := *s.opening
	dev := a.poolDevice(hit.DeviceID)
	switch {
	case dev != nil && dev.model.Connected && dev.model.Snapshot.DeviceID == hit.DeviceID:
		s.opening = nil
		source := dev.sessionByID(hit.SessionID)
		if source.ID == "" || source.WorkspaceID != hit.WorkspaceID || source.ThreadID != hit.ThreadID {
			s.openError = "会话历史已改变，请重新搜索"
		} else {
			a.setFocusedDevice(dev)
			dev.finishContentSearch(w, hit.SearchResult)
		}
	case !c.Now().Before(s.openDeadline):
		s.opening, s.openError = nil, "无法连接结果所属的设备"
	default:
		cancel := c.After(s.openDeadline.Sub(c.Now()), func() { s.bump() })
		ui.OnCleanup(cancel)
	}
}

func (s *mobileContentSearch) hits() []mobileclient.DeviceSearchHit {
	var hits []mobileclient.DeviceSearchHit
	for _, group := range s.results {
		hits = append(hits, group...)
	}
	return hits
}

func (s *mobileContentSearch) move(direction int, hits []mobileclient.DeviceSearchHit) bool {
	if s.opening != nil || len(hits) == 0 {
		return false
	}
	index := slices.IndexFunc(hits, func(hit mobileclient.DeviceSearchHit) bool { return searchHitKey(hit) == s.cursor })
	if index < 0 && direction < 0 {
		index = len(hits)
	}
	index = max(0, min(index+direction, len(hits)-1))
	s.cursor = searchHitKey(hits[index])
	if s.listEl != nil {
		s.listEl.ScrollTo(index, 0)
	}
	s.bump()
	return true
}

func (s *mobileContentSearch) submit(a *mobileApp, w *mygo.Window) {
	if s.opening != nil {
		return
	}
	hits := s.hits()
	if len(hits) == 0 {
		if s.pending == 0 {
			s.read(a, w)
		}
		return
	}
	index := slices.IndexFunc(hits, func(hit mobileclient.DeviceSearchHit) bool { return searchHitKey(hit) == s.cursor })
	s.open(a, w, hits[max(index, 0)])
}

func (s *mobileContentSearch) status(a *mobileApp, w *mygo.Window, count int) {
	if s.submitted == "" {
		return
	}
	status := ""
	switch {
	case s.opening != nil:
		status = "正在打开 " + a.deviceLabel(s.opening.DeviceID, s.opening.DeviceAddress) + " 的会话…"
	case s.openError != "":
		status = s.openError
	case s.problem != "":
		status = s.problem
	case s.pending > 0 && count == 0:
		status = "正在搜索…"
	case s.pending > 0:
		status = "正在搜索其他设备…"
	case s.failed > 0 && s.failed == len(s.results):
		status = "无法连接搜索设备"
	case s.failed > 0:
		status = "部分设备搜索失败，结果可能不完整"
	case count == 0:
		status = "没有匹配的会话"
	}
	if status != "" {
		ui.Row().Key("search-status").Style(style.Align(style.Center), style.Padding(0, 8, 0, 8), style.Gap(8), style.NoShrink(true)).Children(func() {
			label(status, captionTextSize, mobilePalette.secondary).Role(ui.RoleStatus).Style(style.Grow(1), style.MinWidth(0))
			if s.pending == 0 && s.failed > 0 && s.opening == nil {
				action("重试搜索", func() { s.read(a, w) })
			}
		})
	}
}

func (s *mobileContentSearch) resultList(a *mobileApp, w *mygo.Window, hits []mobileclient.DeviceSearchHit, focused bool) {
	p := mobilePalette
	listEl := ui.List(hits, searchHitKey, func(hit mobileclient.DeviceSearchHit, _ ui.ListRow) {
		metadata := hit.WorkspaceName + " · " + a.deviceLabel(hit.DeviceID, hit.DeviceAddress)
		if hit.Archived {
			metadata += " · 已归档"
		}
		selected := focused && searchHitKey(hit) == s.cursor
		selStyle := style.Of()
		if selected {
			selStyle = style.Of(style.Background(p.selected), style.Radius(cardRadius))
		}
		button := rowDivider(ui.ButtonBase().Key(searchHitKey(hit)).Style(
			style.Direction(style.Vertical), style.Align(style.Start), style.Width(style.Fill), style.Padding(8), style.Gap(4), selStyle,
		), p.line).
			Role(ui.RoleButton).Label(hit.Title).Value(metadata).Description(hit.Snippet).AccessSelected(selected).
			Disabled(s.opening != nil).OnClick(func() { s.open(a, w, hit) })
		button.Children(func() {
			ui.Row().Key("heading").Style(style.Width(style.Fill), style.Align(style.Baseline), style.Gap(8)).PassThrough(true).Children(func() {
				oneLine(hit.Title, bodyTextSize, p.ink).Style(style.FontWeight(620), style.Grow(1), style.MinWidth(0)).PassThrough(true)
				oneLine(metadata, captionTextSize, p.secondary).Style(style.MaxWidth(style.Percent(55)), style.MinWidth(0), style.Shrink(1), style.TextAlign(style.End)).PassThrough(true)
			})
			if hit.Snippet != "" {
				label(hit.Snippet, 13, p.secondary).Style(style.MaxLines(2), style.Ellipsis("…")).PassThrough(true)
			}
		})
	})
	listEl.Key("search-results").Style(style.Grow(1), style.Basis(0), style.MinHeight(0))
	s.listEl = listEl
}

func (a *mobileApp) openContentSearch(parent *mygo.Window, initial string) {
	if a.wide && parent == a.home {
		parent = a.detail
	}
	var w *mygo.Window
	var search mobileContentSearch
	querySig := ui.NewSignal(initial)
	focusedSig := ui.NewSignal(false)
	w = a.page("全文搜索", func() {
		sig := a.signals()
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(mobilePalette.canvas)).Children(func() {
			mobilePageContent(0).Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
				ui.Column().Key("search-controls").Style(style.Padding(0, 0, searchResultsGap), style.Gap(4)).Children(func() {
					const searchLabel = "搜索会话与对话内容"
					opening := func() bool {
						search.signal().Get()
						return search.opening != nil
					}
					field := mobileSearchField(ui.Row(), querySig, searchLabel, searchLabel, func() {
						action("搜索", func() { search.read(a, w) }).KeepFocus().Disabled(opening)
					})
					field.ReturnKey(ui.ReturnSearch).OnChange(func() {
						search.change(querySig.Peek())
					}).OnSubmit(func() { search.submit(a, w) }).OnTextKey(func(key ui.TextKey) bool {
						if key.Mods != 0 || strings.TrimSpace(key.Text()) != search.submitted {
							return false
						}
						hits := search.hits()
						switch key.Key {
						case ui.KeyDown:
							return search.move(1, hits)
						case ui.KeyUp:
							return search.move(-1, hits)
						default:
							return false
						}
					}).OnFocus(focusedSig.Set).Disabled(opening)
					ui.Dynamic(func() {
						search.signal().Get()
						sig.devicesRev.Get()
						search.update(a, w)
						search.status(a, w, len(search.hits()))
					})
				})
				ui.Dynamic(func() {
					search.signal().Get()
					focused := focusedSig.Get()
					search.resultList(a, w, search.hits(), focused)
				})
			})
		})
	})
	w.OnClosed(search.cancel)
	if initial != "" {
		search.change(initial)
		search.read(a, w)
	}
	a.pushNative(parent, w)
}
