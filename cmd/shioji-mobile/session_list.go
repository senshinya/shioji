//go:build ios || android

package main

import (
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

type mobileSessionGroup struct {
	key, title string
	rows       []mobileSessionRow
}

type sessionWorkspaceChoice struct {
	location     mobileclient.WorkspaceLocation
	name, device string
}

type sessionDeviceChoice struct {
	deviceID string
	name     string
	icon     app.DeviceIcon
}

const sessionListMoveDuration = 240 * time.Millisecond

const sessionListBusyDelay = 250 * time.Millisecond

type sessionListBusyDelayState struct {
	label string
	since time.Time
}

// The same curve reveals the row and moves its neighbours into place.
// Position owns the displacement, so a second height tween can't delay them.
var sessionListItemStyle = style.Dynamic(func() style.Attr {
	if ui.Current().Preferences().ReduceMotion {
		return style.Of()
	}
	return sessionListMoveStyle
})

var sessionListMoveStyle = style.Of(
	style.Enter(style.Opacity(0), style.ClipInset(style.Inset{Bottom: 100, Percent: true})),
	style.Exit(style.Opacity(0), style.ClipInset(style.Inset{Bottom: 100, Percent: true})),
	ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: sessionListMoveDuration, Ease: ui.EaseOut},
		Position:  true,
		ClipInset: true,
		Opacity:   true,
		Colors:    true,
	}),
)

var sessionListStatusStyle = style.Of(
	style.Enter(style.Opacity(0)),
	style.Exit(style.Opacity(0)),
	ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut},
		Opacity:   true,
	}),
)

var sessionListEmptyStyle = style.Of(
	style.Enter(style.Opacity(0)),
	style.Exit(style.Opacity(0)),
	ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: sessionListMoveDuration, Ease: ui.EaseOut},
		Position:  true,
		Opacity:   true,
	}),
)

func (a *mobileApp) sessionGroupExpandedSig(key string) *ui.Signal[bool] {
	root := a.splitRoot()
	if root.sessionGroupExpanded == nil {
		root.sessionGroupExpanded = make(map[string]*ui.Signal[bool])
	}
	sig := root.sessionGroupExpanded[key]
	if sig == nil {
		sig = ui.NewSignal(true)
		root.sessionGroupExpanded[key] = sig
	}
	return sig
}

func sessionWorkspaceChoices(catalogs []mobileclient.DeviceCatalog) []sessionWorkspaceChoice {
	var choices []sessionWorkspaceChoice
	for _, catalog := range catalogs {
		for _, workspace := range catalog.Snapshot.Workspaces {
			if workspace.Archived || workspace.ID == "" || workspace.DeviceID != catalog.Snapshot.DeviceID {
				continue
			}
			choices = append(choices, sessionWorkspaceChoice{
				location: mobileclient.WorkspaceLocation{DeviceID: workspace.DeviceID, WorkspaceID: workspace.ID},
				name:     workspace.Name, device: mobileDeviceName(catalog.Name, catalog.Address),
			})
		}
	}
	return choices
}

func (a *mobileApp) sessionDeviceChoices(catalogs []mobileclient.DeviceCatalog) []sessionDeviceChoice {
	root := a.splitRoot()
	byID := make(map[string]mobileclient.DeviceCatalog, len(catalogs))
	for _, catalog := range catalogs {
		if id := catalog.Snapshot.DeviceID; id != "" {
			byID[id] = catalog
		}
	}
	var choices []sessionDeviceChoice
	included := make(map[string]bool, len(root.savedDevices.Devices)+len(catalogs))
	for _, saved := range root.savedDevices.Devices {
		id := saved.Endpoint.DeviceID
		if id == "" || included[id] {
			continue
		}
		name := mobileDeviceName(saved.Name, saved.Endpoint.Address)
		if catalog, ok := byID[id]; ok && (catalog.Name != "" || catalog.Address != "") {
			name = mobileDeviceName(catalog.Name, catalog.Address)
		}
		choices = append(choices, sessionDeviceChoice{
			deviceID: id,
			name:     name,
			icon:     saved.Icon,
		})
		included[id] = true
	}
	for _, catalog := range catalogs {
		id := catalog.Snapshot.DeviceID
		if id == "" || included[id] {
			continue
		}
		choices = append(choices, sessionDeviceChoice{
			deviceID: id,
			name:     mobileDeviceName(catalog.Name, catalog.Address),
			icon:     root.savedDevice(id).Icon,
		})
		included[id] = true
	}
	return choices
}

func (a *mobileApp) sessionList() {
	c := ui.Current()
	root := a.splitRoot()
	sig := root.signals()
	p := mobilePalette
	subscribeList := func() {
		sig.sessionsRev.Get()
		sig.devicesRev.Get()
		sig.requestsRev.Get()
		sig.padLayoutRev.Get()
		sig.activeSessionID.Get()
		sig.parallelSessionID.Get()
		sig.focusedDeviceID.Get()
	}
	type listSnapshot struct {
		groups []mobileSessionGroup
		count  int
	}
	snapshot := ui.NewMemo(func() *listSnapshot {
		subscribeList()
		groups, n := a.sessionListRows(a.browseCatalogs(), c.Now().In(time.Local), false)
		return &listSnapshot{groups, n}
	})
	layout := &sessionListLayout{}
	var undo ui.Element
	var scrollViewport ui.Rect
	ui.Dynamic(func() {
		subscribeList()
		a.maintainSessionCatalogs()
		now := c.Now().In(time.Local)
		ui.OnCleanup(c.After(mobileclient.StartOfDay(now).AddDate(0, 0, 1).Sub(now), func() { root.bump(sig.sessionsRev) }))
		catalogs := a.browseCatalogs()
		devices := a.sessionDeviceChoices(catalogs)
		global := a.filter == (mobileclient.WorkspaceLocation{})
		a.sessionListToolbar(devices, global)
	})
	// Keep the toolbar gap outside the viewport. Virtual headers pin to the
	// content inset, while ordinary sticky headers pin to the viewport edge.
	topInset := float32(pageTopInset)
	if runtime.GOOS == "ios" && !isTablet() {
		topInset = 2
	}
	ui.Column().Key("session-list-body").Style(style.Grow(1), style.Basis(0), style.MinHeight(0), style.PaddingTop(topInset)).Children(func() {
		state := ui.NewScrollState()
		// Unmeasured virtual rows have estimated heights. Change containers
		// only at the top so a refresh cannot move the reader's anchor.
		virtual := false
		ui.DynamicOn(func() bool {
			large := snapshot.Get().count > sessionVirtualThreshold
			if large != virtual && (state.Y() > 0 || state.Scrolling()) {
				return virtual
			}
			return large
		}, func(large bool) {
			virtual = large
			layout = &sessionListLayout{}
			scroll := a.sessionScroll(layout, large, func() []mobileSessionGroup { return snapshot.Get().groups })
			scroll.Key("session-list-scroll").TrackScroll(state).Style(style.Width(style.Fill), style.Height(style.Fill), style.Dynamic(func() style.Attr {
				sig.padLayoutRev.Get()
				bottom := float32(28)
				if a.landscapePad() {
					return style.Padding(0, 12, padDockClearance/c.Zoom())
				} else if a.wide {
					bottom = 12
				} else if !a.prominentCompose {
					bottom = max(bottom, mobileTapSize()+20)
				}
				return style.Padding(0, 16, bottom)
			}))
			mobilePullToRefresh(scroll, func() bool { return false }, func() {
				a.refreshSessionCatalogs()
				a.retryDisconnectedPoolDevices()
				a.refresh()
			})
			scroll.DrawOver(func(_ *ui.Painter, viewport ui.Rect) {
				scrollViewport = viewport
			})
		})
		ui.Dynamic(func() {
			subscribeList()
			if snapshot.Get().count != 0 {
				return
			}
			noDevice := !a.hasSavedDevices() && !a.preview
			message := "暂无会话"
			if noDevice {
				message = "尚未添加执行设备"
			}
			empty := ui.Column().Key("session-list-empty").Style(
				style.Position(style.Absolute), style.Width(style.Fill), style.Height(style.Fill),
				style.Padding(0, 16, 0, 16), style.Gap(12), style.Align(style.Center), style.Justify(style.Center),
				sessionListEmptyStyle,
			)
			if !noDevice {
				empty.IgnoreInput(true)
			}
			empty.Children(func() {
				ui.Icon(emptyInboxSymbol).Style(style.Width(36), style.Height(36), style.TextColor(p.secondary)).PassThrough(true)
				oneLine(message, 15, p.secondary).Role(ui.RoleStatus)
				if noDevice {
					primaryAction("添加执行设备", func() { a.openPair(a.home, mobileclient.Endpoint{}) }).Key("empty-add-device")
				}
			})
		})
		ui.Dynamic(func() {
			sig.toastRev.Get()
			sig.sessionsRev.Get()
			status := a.sessionListStatus(snapshot.Get().count)
			if status == "" {
				return
			}
			insetRight := float32(16)
			if !a.prominentCompose {
				insetRight = max(insetRight, 16+mobileTapSize()+12)
			}
			justifyAttr := style.Of()
			if a.prominentCompose {
				justifyAttr = style.Justify(style.Center)
			}
			overlay := ui.Row().Key("session-list-status").Style(
				style.Position(style.Absolute), style.Left(16), style.Right(insetRight), style.Bottom(16), style.ZIndex(2),
				justifyAttr, sessionListStatusStyle,
			).IgnoreInput(true)
			overlay.Children(func() {
				pill := floatingSurface(ui.Row().Key("session-list-status-pill").
					Style(style.Padding(7, 12), style.Align(style.Center), style.MaxWidth(style.Percent(100))), cardRadius)
				pill.Children(func() {
					label(status, captionTextSize, p.secondary).Role(ui.RoleStatus)
				})
			})
		})
		a.sessionListUndoToast(&undo)
	}).DrawOver(func(_ *ui.Painter, _ ui.Rect) {
		if !a.searching && a.home != nil {
			menu := layout.visibleMenu(scrollViewport)
			menu.excludeRect(undo.Bounds())
			if !a.prominentCompose {
				menu.excludeRect(a.homeComposeBounds)
			}
			a.sessionListMenu.publish(a, a.home, menu, scrollViewport)
		}
	})
}

func (a *mobileApp) sessionListStatus(count int) string {
	c := ui.Current()
	root := a.splitRoot()
	status := a.sessionListNotice
	if status == "" {
		switch {
		case a.workspaceArchiveRequest.err != "":
			status = a.workspaceArchiveRequest.err
		case a.sessionArchiveRequest.err != "":
			status = a.sessionArchiveRequest.err
		}
	}
	busyStatus := ""
	switch {
	case a.workspaceArchiveRequest.busy:
		busyStatus = "正在归档工作区…"
	case a.sessionArchiveRequest.busy:
		busyStatus = "正在更新会话归档…"
	}
	busyTimer := &root.sessionListBusy
	if busyStatus == "" {
		busyTimer.label, busyTimer.since = "", time.Time{}
	} else {
		if busyTimer.label != busyStatus || busyTimer.since.IsZero() {
			busyTimer.label, busyTimer.since = busyStatus, c.Now()
		}
		if status == "" {
			elapsed := c.Now().Sub(busyTimer.since)
			if elapsed >= sessionListBusyDelay {
				status = busyStatus
			} else {
				cancel := c.After(sessionListBusyDelay-elapsed, func() {
					root.bump(root.signals().toastRev)
				})
				ui.OnCleanup(cancel)
			}
		}
	}
	if status == "" && count == 0 && a.hasSavedDevices() && a.sessionOpening == nil {
		status = a.emptySessionListConnectionStatus()
	}
	return status
}

func (a *mobileApp) emptySessionListConnectionStatus() string {
	root := a.splitRoot()
	var devices []savedMobileDevice
	if a.filter.DeviceID != "" {
		if saved := root.savedDevice(a.filter.DeviceID); saved.Endpoint.DeviceID != "" {
			devices = []savedMobileDevice{saved}
		}
	} else {
		devices = root.savedDevices.Devices
	}
	if len(devices) == 0 {
		return mobileConnectionLabel(a.focusDevice().connectionPhase())
	}
	var syncing, connecting, waitingNetwork, connected, workerUnavailable, syncFailed, unavailable bool
	var pausedLabel string
	for _, saved := range devices {
		id := saved.Endpoint.DeviceID
		if id == "" {
			continue
		}
		live := root.poolDevice(id)
		if live != nil && live.model.Connected {
			if live.connectionPhase() == app.ConnectionSyncing {
				syncing = true
			} else {
				connected = true
			}
			continue
		}
		if live != nil && live.connectionPhase() == app.ConnectionWorkerUnavailable {
			workerUnavailable = true
			continue
		}
		switch root.deviceTailnetState(saved) {
		case deviceTailnetStarting:
			waitingNetwork = true
			continue
		case deviceTailnetPaused:
			if pausedLabel == "" {
				pausedLabel = root.tailnetPausedRowLabel()
			}
			continue
		case deviceTailnetPeerOffline:
			unavailable = true
			continue
		}
		if live != nil {
			switch live.connectionPhase() {
			case app.ConnectionSyncing:
				syncing = true
			case app.ConnectionOpening, app.ConnectionReconnecting, app.ConnectionSwitching:
				connecting = true
			case app.ConnectionSyncFailed:
				syncFailed = true
			case app.ConnectionUnavailable:
				unavailable = true
			}
			continue
		}
		catalog := root.sessionCatalogs[id]
		if root.sessionCatalogCancels[id] != nil || catalog.CheckedAt.IsZero() {
			connecting = true
		} else if catalog.RequestedAt.IsZero() {
			unavailable = true
		} else {
			connected = true
		}
	}
	switch {
	case syncing:
		return "正在同步会话"
	case connecting:
		return "正在连接"
	case waitingNetwork:
		return "等待网络"
	case connected:
		return ""
	case pausedLabel != "":
		return pausedLabel
	case workerUnavailable:
		return "服务未就绪"
	case syncFailed:
		return "会话同步受阻"
	case unavailable:
		return "连接不可用"
	default:
		return mobileConnectionLabel(a.focusDevice().connectionPhase())
	}
}

func (a *mobileApp) sessionSearchResults() {
	c := ui.Current()
	search := &a.inlineSearch
	if strings.TrimSpace(search.query) != "" {
		hits := search.hits()
		filtered := a.filterInlineSearchHits(hits)
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Gap(4), style.Padding(0, 16, 28)).Children(func() {
			if a.filter.DeviceID != "" || slices.ContainsFunc(hits, func(h mobileclient.DeviceSearchHit) bool { return h.Archived }) {
				segments := []mobileSegment{{title: "全部"}}
				scopeLabel := ""
				if a.filter.WorkspaceID != "" {
					scopeLabel = "当前工作区"
				} else if a.filter.DeviceID != "" {
					scopeLabel = "当前设备"
				}
				if scopeLabel != "" {
					segments = append(segments, mobileSegment{title: scopeLabel})
				}
				segments = append(segments, mobileSegment{title: "仅活跃"})
				selected := "全部"
				switch a.inlineSearchScope {
				case "device", "workspace":
					if scopeLabel != "" {
						selected = scopeLabel
					}
				case "active":
					selected = "仅活跃"
				}
				mobileSegments(segments, func() string { return selected }, func(choice string) {
					switch choice {
					case "当前设备", "当前工作区":
						a.inlineSearchScope = "device"
					case "仅活跃":
						a.inlineSearchScope = "active"
					default:
						a.inlineSearchScope = ""
					}
					a.bump(a.signals().sessionsRev)
				})
			}
			search.status(a, a.home, len(filtered))
			search.resultList(a, a.home, filtered, a.searching)
		})
		return
	}
	groups, count := a.sessionListRows(a.browseCatalogs(), c.Now(), true)
	if count == 0 {
		return
	}
	layout := sessionListLayout{zoom: c.Zoom()}
	a.sessionScroll(&layout, count > sessionVirtualThreshold, func() []mobileSessionGroup { return groups }).
		Key("search-recent").Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(0, 16, 28)).DrawOver(func(_ *ui.Painter, viewport ui.Rect) {
		if a.searching && a.home != nil && strings.TrimSpace(search.query) == "" {
			a.sessionListMenu.publish(a, a.home, layout.visibleMenu(viewport), viewport)
		}
	})
}

func (a *mobileApp) filterInlineSearchHits(hits []mobileclient.DeviceSearchHit) []mobileclient.DeviceSearchHit {
	switch a.inlineSearchScope {
	case "device", "workspace":
		if a.filter.DeviceID == "" {
			return hits
		}
		var out []mobileclient.DeviceSearchHit
		for _, hit := range hits {
			if hit.DeviceID == a.filter.DeviceID && (a.filter.WorkspaceID == "" || hit.WorkspaceID == a.filter.WorkspaceID) {
				out = append(out, hit)
			}
		}
		return out
	case "active":
		var out []mobileclient.DeviceSearchHit
		for _, hit := range hits {
			if !hit.Archived {
				out = append(out, hit)
			}
		}
		return out
	default:
		return hits
	}
}

func (a *mobileApp) sessionListToolbar(devices []sessionDeviceChoice, global bool) {
	c := ui.Current()
	p := mobilePalette
	title, scopeIcon := "全部设备", layersSymbol
	if !global {
		title, scopeIcon = "设备", deviceSymbol
		for _, device := range devices {
			if device.deviceID == a.filter.DeviceID {
				title = device.name
				_, scopeIcon = mobileDeviceIcon(device.icon)
				break
			}
		}
	}
	attentionCount := a.totalAttentionCount()
	size := mobileHeaderSize()
	barHeight := size
	if a.wide {
		barHeight = padBarHeight()
	}
	bar := ui.Row().Key("session-list-toolbar").Style(style.Height(barHeight), style.NoShrink(true), style.ZIndex(1), style.Padding(0, 16, 0, 16), style.Gap(8), style.Align(style.Center))
	bar.Children(func() {
		var picker ui.Element
		if a.landscapePad() {
			picker = iconAction(title, "切换会话范围", nil, 0, downSymbol, 15, 19, 650, nil).Style(style.Padding(0), style.Shrink(1))
		} else {
			picker = mobileHeaderPicker(title, "切换会话范围", scopeIcon)
		}
		picker.Menu(func(m *ui.Menu) {
			m.Item("全部设备").Icon(mobileMenuIcon(layersSymbol)).Checked(global).OnClick(func() {
				a.selectListScope(mobileclient.WorkspaceLocation{})
			})
			if len(devices) > 0 {
				m.Separator()
			}
			for _, device := range devices {
				icon := mobileDeviceMenuIcon(device.icon)
				scope := mobileclient.WorkspaceLocation{DeviceID: device.deviceID}
				m.Item(device.name).Icon(icon).Checked(a.filter == scope).OnClick(func() {
					a.selectListScope(scope)
				})
			}
		})
		ui.Spacer().Style(style.MinWidth(0))
		viewIcon := filterSymbol
		if a.landscapePad() {
			viewIcon = moreSymbol
		} else {
			mobileHeaderButton("搜索会话", searchSymbol, func() { a.toggleSessionSearch(true) }).
				DrawOver(func(_ *ui.Painter, bounds ui.Rect) { a.searchAnchor = mobileWindowRect(bounds, c.Zoom()) })
		}
		viewSlot := ui.Box().Key("session-view-slot").Style(style.NoShrink(true))
		viewSlot.Children(func() {
			a.padHeaderButton("会话视图", viewIcon, nil).Menu(func(m *ui.Menu) {
				if a.filter.WorkspaceID == "" {
					m.Item("排列置顶会话").Disabled(len(a.pinnedRows()) < 2).OnClick(func() {
						a.arrangePins()
					})
					m.Separator()
				} else if commands := a.workspaceListCommands(a.filter); len(commands) > 0 {
					for _, command := range commands {
						m.Item(command.Title).Disabled(command.Disabled).OnClick(func() {
							command.run()
						})
					}
					m.Separator()
				}
				menuChoice(m, "归档", false, func() { a.openArchive(a.home) })
				menuChoice(m, "全文搜索", false, func() { a.openContentSearch(a.home, "") })
				menuChoice(m, "待我处理", false, func() { a.openAttention(a.home) })
				m.Item("最近操作").OnClick(func() {
					a.openRecentOperations(a.home)
				})
			})
			if attentionCount > 0 {
				ui.Box().Key("attention-dot").Style(style.Position(style.Absolute), style.Top(6), style.Right(6), style.Width(8), style.Height(8), style.Radius(4), style.Background(p.warning)).PassThrough(true)
			}
		})
	})
	if a.landscapePad() {
		ui.ButtonBase().Key("pad-session-search").Style(style.Height(mobileTapSize), style.NoShrink(true), style.Margin(0, 12, 6), style.Radius(cardRadius), style.Background(p.inset), style.Align(style.Center), style.Justify(style.Start), style.Padding(0, 11), style.Gap(8)).
			Role(ui.RoleButton).Label("搜索会话").OnClick(func() { a.toggleSessionSearch(true) }).
			Children(func() {
				ui.Icon(searchSymbol).Style(style.Width(16), style.Height(16), style.TextColor(p.secondary)).PassThrough(true)
				oneLine("搜索会话", 14, p.secondary).PassThrough(true)
			}).DrawOver(func(_ *ui.Painter, bounds ui.Rect) { a.searchAnchor = mobileWindowRect(bounds, c.Zoom()) })
	}
}

func (a *mobileApp) sessionListRows(catalogs []mobileclient.DeviceCatalog, now time.Time, flat bool) ([]mobileSessionGroup, int) {
	groups := []mobileSessionGroup{{}}
	if !flat {
		groups[0] = mobileSessionGroup{key: "pinned", title: "置顶", rows: a.pinnedRows()}
		groups = append(groups,
			mobileSessionGroup{key: "attention", title: "待我处理"},
			mobileSessionGroup{key: "running", title: "进行中"},
			mobileSessionGroup{key: "time:today", title: "今天"},
			mobileSessionGroup{key: "time:yesterday", title: "昨天"},
			mobileSessionGroup{key: "time:earlier", title: "更早"},
		)
	}
	count := len(groups[0].rows)
	for _, catalog := range catalogs {
		id := catalog.Snapshot.DeviceID
		live := a.poolDevice(id)
		for _, entry := range mobileclient.BrowseSessionCatalog(catalog.Snapshot, a.filter, a.archive) {
			session, workspace := entry.Session, entry.Workspace
			row := mobileSessionRow{
				session:   session,
				workspace: workspace,
				requests:  entry.Pending,
				cached:    live == nil && catalog.RequestedAt.IsZero(),
				updatedAt: mobileclient.SessionUpdatedAt(session, catalog.Snapshot.SessionInputTimes),
			}
			var sending bool
			if live != nil {
				if since := live.model.SendingSince(session); !since.IsZero() {
					row.updatedAt, sending = since, true
				}
			}
			if a.filter.DeviceID == "" && len(catalogs) > 1 {
				row.address = mobileDeviceName(catalog.Name, catalog.Address)
			}
			if flat {
				groups[0].rows = append(groups[0].rows, row)
				count++
				continue
			}
			if a.isSessionPinned(app.SessionLocation{SessionID: session.ID, WorkspaceID: workspace.ID, DeviceID: id}) {
				continue
			}
			day := mobileclient.InputDay(row.updatedAt, now)
			if day != mobileclient.SessionInputUnknown {
				stamp := row.updatedAt.In(now.Location())
				switch day {
				case mobileclient.SessionInputToday:
					row.dateLabel = stamp.Format("15:04")
				case mobileclient.SessionInputYesterday:
					row.dateLabel = "昨天"
				case mobileclient.SessionInputEarlier:
					if stamp.Year() != now.Year() {
						row.dateLabel = stamp.Format("2006/01")
					} else {
						row.dateLabel = stamp.Format("1月2日")
					}
				}
			}
			var group int
			switch {
			case entry.Pending > 0:
				group = 1
			case sending || session.Status.Active():
				group = 2
			case a.sessionIconUnread(catalog, session):
				group = 1
			case day == mobileclient.SessionInputToday:
				group = 3
			case day == mobileclient.SessionInputYesterday:
				group = 4
			default:
				group = 5
			}
			groups[group].rows = append(groups[group].rows, row)
			count++
		}
	}
	if flat {
		slices.SortStableFunc(groups[0].rows, func(a, b mobileSessionRow) int {
			return b.updatedAt.Compare(a.updatedAt)
		})
	} else {
		for i := 1; i < len(groups); i++ {
			if len(groups[i].rows) < 2 {
				continue
			}
			if i == 1 {
				slices.SortStableFunc(groups[i].rows, func(a, b mobileSessionRow) int {
					ap, bp := a.requests > 0, b.requests > 0
					if ap != bp {
						if ap {
							return -1
						}
						return 1
					}
					return b.updatedAt.Compare(a.updatedAt)
				})
				continue
			}
			slices.SortStableFunc(groups[i].rows, func(a, b mobileSessionRow) int {
				return b.updatedAt.Compare(a.updatedAt)
			})
		}
	}
	return groups, count
}

// Keep headers and sessions in one keyed sequence. A session moving between
// groups retains its button, title transition and current on-screen position.
type sessionListOrder struct {
	section   string
	updatedAt time.Time
}

type sessionListItem struct {
	order                              sessionListOrder
	key, group, title, value, metadata string
	ref                                app.SessionLocation
	pending                            int
	selected, muted, pinned, wide      bool
	marker                             sessionListMarker
	trailing                           sessionListTrailing
}

type sessionListMarker struct {
	token                                   string
	glyph                                   *ui.SVG
	color                                   style.Color
	pending                                 int
	active, live, unread, failed, completed bool
	cutout                                  style.Color
}

type sessionListTrailing struct {
	text  string
	color style.Color
	since time.Time
}

// Ordinary lists keep the full enter/exit transitions. For large catalogs
// List owns scrolling, sticky headers and moves, and mounts only nearby rows.
const sessionVirtualThreshold = 512

func (a *mobileApp) sessionScroll(layout *sessionListLayout, large bool, groups func() []mobileSessionGroup) ui.Element {
	if !large {
		return ui.ScrollView().Children(func() {
			ui.Column().Style(style.NoShrink(true)).Children(func() { a.sessionGroups(layout, groups) })
		})
	}
	layout.nodes = make(map[string]*sessionMenuRow)
	type catalog struct {
		keys  []string
		items []sessionListItem
		index map[string]int
	}
	data := ui.NewMemo(func() *catalog {
		items := a.sessionItems(layout, groups())
		d := &catalog{keys: make([]string, len(items)), items: items, index: make(map[string]int, len(items))}
		for i := range items {
			d.keys[i] = items[i].key
			d.index[items[i].key] = i
		}
		return d
	})
	// Key the virtual list by identity alone. A title or status change must
	// update the mounted store without replacing its button or live marker.
	lookup := func(key string) sessionListItem {
		d := data.Get()
		if i, ok := d.index[key]; ok {
			return d.items[i]
		}
		return sessionListItem{}
	}
	list := ui.List(func() []string { return data.Get().keys }, func(key string) string { return key }, func(key string, _ ui.ListRow) {
		read := func() sessionListItem { return lookup(key) }
		store := ui.NewStore(ui.Untrack(read))
		ui.Watch(read, func(item, _ sessionListItem) {
			if item.key != "" {
				store.Set(item)
			}
		})
		a.mountSessionItem(layout, store)
	}).Header(func(key string) bool { return lookup(key).group != "" }).
		KeepOffset(true).
		EstimatedRowHeight(max(46, mobileHeaderSize()) + 2).
		MoveAnimation(ui.Animation{Duration: sessionListMoveDuration, Ease: ui.EaseOut})
	layout.visible = func() []string {
		first, end := list.Visible()
		keys := data.Peek().keys
		return keys[min(first, len(keys)):min(end, len(keys))]
	}
	return list.Element
}

func (a *mobileApp) sessionGroups(layout *sessionListLayout, groups func() []mobileSessionGroup) {
	layout.nodes = make(map[string]*sessionMenuRow)
	ui.ForStore(func() []sessionListItem {
		return a.sessionItems(layout, groups())
	}, func(item sessionListItem) string { return item.key }, func(store *ui.Store[sessionListItem]) {
		a.mountSessionItem(layout, store)
	})
}

func (a *mobileApp) sessionItems(layout *sessionListLayout, groups []mobileSessionGroup) []sessionListItem {
	c := ui.Current()
	var items []sessionListItem
	layout.zoom = c.Zoom()
	layout.targets = make(map[string]contextMenuTarget)
	layout.rows = layout.rows[:0]
	layout.headers = layout.headers[:0]
	for _, group := range groups {
		if len(group.rows) == 0 {
			continue
		}
		if group.key != "" {
			header := sessionListItem{wide: a.landscapePad(), key: "header:" + group.key, group: group.key, title: group.title}
			for _, row := range group.rows {
				header.pending += row.requests
			}
			items = append(items, header)
			layout.headers = append(layout.headers, header.key)
			if !a.sessionGroupExpandedSig(group.key).Get() {
				continue
			}
		}
		for _, row := range group.rows {
			item, target := a.sessionListItem(row)
			item.order = sessionListOrder{group.key, row.updatedAt}
			layout.targets[item.key] = target
			layout.rows = append(layout.rows, item.key)
			items = append(items, item)
		}
	}
	layout.movingUntil = c.Now().Add(sessionListMoveDuration)
	return items
}

func (a *mobileApp) mountSessionItem(layout *sessionListLayout, store *ui.Store[sessionListItem]) {
	item := store.Peek()
	var entry *sessionMenuRow
	if item.group != "" {
		entry = a.sessionHeader(store)
	} else {
		entry = a.sessionRow(store, func() {
			if target, ok := layout.targets[item.key]; ok {
				target.open()
			}
		})
	}
	entry.node = strconv.FormatUint(entry.button.ID(), 10)
	layout.nodes[item.key] = entry
	ui.OnCleanup(func() {
		if layout.nodes[item.key] == entry {
			delete(layout.nodes, item.key)
		}
	})
}

func (a *mobileApp) sessionHeader(store *ui.Store[sessionListItem]) *sessionMenuRow {
	p := mobilePalette
	group := store.Peek()
	expanded := a.sessionGroupExpandedSig(group.group)
	mounted := false
	ui.Watch(expanded.Get, func(_, _ bool) {
		if mounted {
			mygo.Haptics.Selection()
		}
		mounted = true
	})
	angle := ui.AnimateTo(func() float32 {
		if expanded.Get() {
			return 0
		}
		return -90
	}, ui.Animation{Duration: sessionListMoveDuration, Ease: ui.EaseOut})
	bg := func() style.Color {
		if store.Get().wide {
			return p.panel
		}
		return p.canvas
	}
	value := func() string {
		g := store.Get()
		if !expanded.Get() && g.pending > 0 {
			return fmt.Sprintf("%d 项待处理", g.pending)
		}
		return ""
	}
	var entry sessionMenuRow
	ui.Box().Key(group.key).Style(style.Width(style.Fill), style.Position(style.Sticky), style.Top(0), style.Background(bg), sessionListItemStyle).Children(func() {
		header := ui.CollapsibleBase(expanded).Trigger.Style(
			style.Width(style.Fill), style.MinHeight(mobileTapSize()+4), style.Padding(4, 0), style.Gap(8), style.Align(style.Center), style.Background(bg),
		).Role(ui.RoleButton).Label(group.title).Value(value).Children(func() {
			oneLine(group.title, 13, p.secondary).Style(style.FontWeight(640), style.Grow(1), style.MinWidth(0)).PassThrough(true)
			ui.Show(func() bool { return !expanded.Get() && store.Get().pending > 0 }, func() {
				oneLineDyn(func() string { return fmt.Sprint(store.Get().pending) }, 12, p.warning).PassThrough(true)
			})
			ui.Icon(downSymbol).Key("group-chevron").Style(style.Width(12), style.Height(12), style.NoShrink(true), style.TextColor(p.secondary), style.Rotate(angle.Get)).PassThrough(true)
		})
		entry.button = header
	})
	return &entry
}

func (a *mobileApp) workspaceListCommands(scope mobileclient.WorkspaceLocation) []contextMenuCommand {
	if scope.WorkspaceID == "" {
		return nil
	}
	snapshot := a.sessionCatalog(scope.DeviceID).Snapshot
	index := slices.IndexFunc(snapshot.Workspaces, func(workspace domain.Workspace) bool {
		return !workspace.Archived && scope.Includes(workspace)
	})
	if index < 0 {
		return nil
	}
	workspace := snapshot.Workspaces[index]
	open := func(action string) func() {
		return func() {
			a.openSessionListTarget(sessionListTarget{
				location: app.SessionLocation{DeviceID: scope.DeviceID, WorkspaceID: scope.WorkspaceID},
				action:   action,
			})
		}
	}
	live := a.poolDevice(workspace.DeviceID)
	return []contextMenuCommand{
		{ID: "workspace-compose", Title: "新建会话", Symbol: "square.and.pencil", run: open("")},
		{ID: workspaceTerminalAction, Title: "打开终端", Symbol: "terminal", run: open(workspaceTerminalAction)},
		{ID: workspaceSettingsAction, Title: "工作区设置", Symbol: "gearshape", run: open(workspaceSettingsAction)},
		{ID: workspaceImportAction, Title: "导入会话", Symbol: "square.and.arrow.down", run: open(workspaceImportAction)},
		{ID: workspaceArchiveAction, Title: "归档工作区", Symbol: "archivebox", run: open(workspaceArchiveAction),
			Disabled: a.workspaceArchiveRequest.busy || live != nil && !live.canChangeWorkspaceArchive(workspace)},
	}
}

func (a *mobileApp) sessionListItem(item mobileSessionRow) (sessionListItem, contextMenuTarget) {
	p := mobilePalette
	session, requests := item.session, item.requests
	ref := app.SessionLocation{DeviceID: item.workspace.DeviceID, WorkspaceID: item.workspace.ID, SessionID: session.ID}
	rowKey := ref.DeviceID + ":" + ref.WorkspaceID + ":" + ref.SessionID
	pinned := item.pin.SessionID != ""
	live := a.poolDevice(ref.DeviceID)
	var sendingSince time.Time
	if live != nil {
		sendingSince = live.model.SendingSince(session)
		if !sendingSince.IsZero() {
			session.Status = domain.ExecutionStarting
		}
	}
	// Compact rows only show press feedback, even while a pushed conversation is open.
	selected := false
	if a.wide {
		focus := a.focusDevice()
		if review := focus.currentSplitReview(); review.right {
			selected = ref.DeviceID == review.owner.model.Snapshot.DeviceID &&
				ref.WorkspaceID == review.state.session.WorkspaceID && ref.SessionID == review.state.session.ID
		} else {
			selected = ref.DeviceID == focus.model.Snapshot.DeviceID && ref.SessionID == focus.model.SessionID
		}
	}
	status, name, glyph := p.secondary, "空闲", (*ui.SVG)(nil)
	unread := session.Status == domain.ExecutionCompleted && a.sessionIconUnread(a.sessionCatalog(ref.DeviceID), session)
	liveActive := false
	switch {
	case session.ReadOnlyHistory():
		name, glyph = "只读会话", readOnlySymbol
	case requests > 0:
		name, status = fmt.Sprintf("%d 项待处理", requests), p.warning
	case session.Status.Active():
		name = "进行中"
		if !item.cached && (live == nil || live.presentationConnected()) {
			status = p.active
			liveActive = true
		}
	case session.Status == domain.ExecutionCompleted:
		name, glyph = "已完成", checkSymbol
		if unread {
			status = p.active
		}
	case session.Status == domain.ExecutionInterrupted || session.Status == domain.ExecutionAbandoned:
		name, glyph = "已停止", stopSymbol
	case session.Status == domain.ExecutionFailed:
		name, glyph, status = "执行失败", closeSymbol, p.diffRemoved
	case session.Status == domain.ExecutionUnknown:
		name, glyph = "执行状态待确认", infoSymbol
	}
	metadata := item.metadata()
	value := strings.Trim(metadata+" · "+item.dateLabel+" · "+name, " ·")
	if item.cached {
		value += " · 上次读取"
	}
	target := sessionListTarget{location: ref, pinned: pinned, archived: session.Archived || item.workspace.Archived}
	open := func() { a.openSessionListTarget(target) }
	descIcon := ""
	if live != nil {
		descIcon = live.model.SessionReadiness(session).Descriptor().Icon
	}
	cutout := p.canvas
	if a.wide {
		cutout = p.panel
	}
	if selected {
		cutout = p.selected
	}
	marker := sessionListMarker{
		token: mobileSessionHarnessToken(session.HarnessID, descIcon), glyph: glyph, color: status,
		cutout: cutout, pending: requests, active: session.Status.Active(), live: liveActive, failed: session.Status == domain.ExecutionFailed, completed: session.Status == domain.ExecutionCompleted,
		unread: unread,
	}
	trailing := sessionListTrailing{text: item.dateLabel, color: p.secondary}
	switch {
	case marker.pending > 0:
		trailing.text, trailing.color = "待确认", p.warning
	case !sendingSince.IsZero():
		trailing.since, trailing.text = sendingSince, ""
	case marker.active:
		if since, ok := a.mobileSessionElapsedStart(session, item.updatedAt); ok {
			trailing.since = since
			trailing.text = ""
		}
	case marker.failed:
		trailing.text, trailing.color = "失败", p.diffRemoved
	}
	return sessionListItem{key: rowKey, ref: ref, title: session.Title, value: value, metadata: metadata,
			wide: a.wide, selected: selected, pinned: pinned,
			muted: a.splitRoot().preferences.SessionMuted(session.ID), marker: marker, trailing: trailing},
		contextMenuTarget{location: ref, session: item.session, open: open, commands: a.sessionRowCommands(target, item)}
}

func (a *mobileApp) sessionRow(store *ui.Store[sessionListItem], open func()) *sessionMenuRow {
	p := mobilePalette
	item := store.Peek()
	ref := item.ref
	title := func() string { return store.Get().title }
	selected := func() bool { return store.Get().selected }
	// Keep the changing session legible as it crosses other rows and headers.
	c := ui.Current()
	lifted := ui.NewSignal(false)
	ui.Watch(func() sessionListOrder { return store.Get().order }, func(_, prev sessionListOrder) {
		if prev.section == "" || ui.Untrack(c.Preferences).ReduceMotion {
			lifted.Set(false)
			return
		}
		lifted.Set(true)
		ui.OnCleanup(c.After(sessionListMoveDuration, func() { lifted.Set(false) }))
	})
	entry := sessionMenuRow{lifted: lifted}
	button := ui.ButtonBase().Key(item.key).Style(
		style.AlignSelf(style.Stretch), style.MinHeight(max(46, mobileHeaderSize())),
		style.Dynamic(func() style.Attr {
			row := store.Get()
			if row.wide && row.pinned {
				return style.Padding(6, mobileTapSize()+4, 6, 10)
			}
			return style.Padding(6, 10)
		}), style.Margin(1, -10), style.Align(style.Center), style.Justify(style.Center),
		style.Radius(10), style.ZIndex(func() int {
			if lifted.Get() {
				return 1
			}
			return 0
		}), style.Background(func() style.Color {
			if selected() {
				return p.selected
			}
			if store.Get().wide {
				return p.panel
			}
			return p.canvas
		}),
		style.Pressed(style.Background(p.selected)), sessionListItemStyle,
	).Role(ui.RoleButton).Label(title).Value(func() string { return store.Get().value }).AccessSelected(selected).
		Description("长按预览会话").OnClick(func() { mygo.Haptics.Selection(); open() })
	landscape := a.landscapePad()
	if landscape {
		button.Style(style.Margin(1, 0))
	}
	entry.button = button
	button.Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(3)).Children(func() {
			ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
				sessionRowMarker(store)
				oneLineDyn(title, 15, p.ink).Style(style.Grow(1)).ContentTransition(ui.ContentTransition{Animation: mobileTitleMotion})
				sessionRowTrailing(store)
			})
			ui.Show(func() bool { return store.Get().metadata != "" }, func() {
				meta := oneLineDyn(func() string { return store.Get().metadata }, 11.5, p.secondary)
				meta.Style(style.Margin(0, 0, 0, mobileSessionMarkerSlot+10))
				if !landscape {
					meta.Style(style.Font("monospace"))
				}
			})
		})
		ui.DynamicOn(func() bool {
			row := store.Get()
			return row.wide && row.pinned
		}, func(show bool) {
			entry.grip = ui.Element{}
			if show {
				entry.grip = mobileOrderGrip("拖动置顶会话排序", ref).Style(style.Position(style.Absolute), style.Top(2), style.Right(0))
				mobileOrderDrop(button, ref, func(from app.SessionLocation) { a.movePin(from, ref) })
			}
		})
	})
	return &entry
}

func sessionRowMarker(store *ui.Store[sessionListItem]) {
	p := mobilePalette
	font := mobileStatusFont(15)
	ui.Box().Style(style.Width(mobileSessionMarkerSlot), style.Height(mobileSessionMarkerSlot), style.NoShrink(true)).PassThrough(true).Children(func() {
		ui.DynamicOn(func() sessionListMarker { return store.Get().marker }, func(m sessionListMarker) {
			row := store.Peek()
			ui.Box().Style(style.Width(mobileSessionMarkerSlot), style.Height(mobileSessionMarkerSlot), style.Align(style.Center), style.Justify(style.Center), sessionListStatusStyle).PassThrough(true).Children(func() {
				if m.token != "" {
					renderMobileSessionHarnessMarker(p, row.title, font, m.token, m.pending, m.active, m.live, m.unread, m.failed, m.completed, m.cutout)
				} else if m.glyph != nil {
					alignedSymbol(m.glyph, row.title, font, 12, m.color)
				} else {
					pulse := m.live && !ui.Untrack(ui.Current().Preferences).ReduceMotion
					ui.Box().Style(style.Width(4), style.Height(4), style.Y(inkCenterOffset(row.title, font))).PassThrough(true).Draw(func(painter *ui.Painter, r ui.Rect) {
						painter.Fill(r, mobileBreathingInk(painter, m.color, pulse), 2)
					})
				}
			})
		})
	})
}

func sessionRowTrailing(store *ui.Store[sessionListItem]) {
	p := mobilePalette
	ui.Show(func() bool {
		r := store.Get()
		return r.muted || r.trailing.text != "" || !r.trailing.since.IsZero()
	}, func() {
		ui.Row().Key("session-meta-right").Style(style.Gap(5), style.Align(style.Center), style.NoShrink(true), sessionListStatusStyle).Children(func() {
			ui.Show(func() bool { return store.Get().muted }, func() {
				ui.Icon(bellOffSymbol).Style(style.Width(12), style.Height(12), style.TextColor(p.secondary.Alpha(.75))).PassThrough(true)
			})
			ui.DynamicOn(func() sessionListTrailing { return store.Get().trailing }, func(t sessionListTrailing) {
				if !t.since.IsZero() {
					mobileLiveClock(mobileStatusFont(captionTextSize), t.color, true, func(now time.Time) (string, time.Duration) {
						d := max(time.Duration(0), now.Sub(t.since))
						return mobileFormatSidebarElapsed(d), mobileNextSecondTick(d)
					}).Style(sessionListStatusStyle).PassThrough(true)
				} else if t.text != "" {
					oneLine(t.text, captionTextSize, t.color).Style(style.FontFeatures("tnum"), style.NoShrink(true), sessionListStatusStyle)
				}
			})
		})
	})
}

func (a *mobileApp) mobileSessionElapsedStart(s domain.Session, fallback time.Time) (time.Time, bool) {
	checkTurns := func(turns []domain.Turn) time.Time {
		for i := len(turns) - 1; i >= 0; i-- {
			turn := turns[i]
			if turn.StartedAt != nil && !turn.StartedAt.IsZero() && (turn.Status.Active() || turn.CompletedAt == nil) {
				return *turn.StartedAt
			}
		}
		return time.Time{}
	}
	if d, ok := a.model.Details[s.ID]; ok {
		if started := checkTurns(d.Turns); !started.IsZero() {
			return started, true
		}
	}
	if dev := a.poolDevice(s.Context.DeviceID); dev != nil && dev.model != nil {
		if d, ok := dev.model.Details[s.ID]; ok {
			if started := checkTurns(d.Turns); !started.IsZero() {
				return started, true
			}
		}
	}
	return fallback, !fallback.IsZero()
}

func (a *mobileApp) sessionRowCommands(target sessionListTarget, row mobileSessionRow) []contextMenuCommand {
	ref := target.location
	var commands []contextMenuCommand
	focus := a.focusDevice()
	live := a.poolDevice(ref.DeviceID)
	if !target.archived {
		if a.isSessionPinned(ref) {
			commands = a.pinCommands(ref)
		} else {
			commands = append(commands, contextMenuCommand{ID: "pin", Title: "置顶会话", Symbol: "pin",
				run: func() { a.pinFeedback(a.setSessionPin(ref, true)) }})
		}
		if a.wide && (ref.DeviceID != focus.model.Snapshot.DeviceID || focus.model.SessionID != ref.SessionID) {
			commands = append(commands, contextMenuCommand{ID: "parallel", Title: "在右侧查看", Symbol: "rectangle.split.2x1",
				run: func() {
					if err := a.openParallelSession(ref); err != nil {
						a.sessionListNotice = err.Error()
						a.bump(a.signals().sessionsRev, a.signals().toastRev)
					}
				}})
		}
	}
	commands = append(commands, contextMenuCommand{ID: "manage", Title: "会话操作", Symbol: "ellipsis.circle",
		run: func() {
			operation := target
			operation.action = "manage"
			a.openSessionListTarget(operation)
		}})
	root := a.splitRoot()
	muted := root.preferences.SessionMuted(ref.SessionID)
	muteTitle, muteSym := "静音此会话通知", "bell.slash"
	if muted {
		muteTitle, muteSym = "取消静音通知", "bell"
	}
	commands = append(commands, contextMenuCommand{ID: "mute", Title: muteTitle, Symbol: muteSym,
		run: func() {
			root.preferences.SetSessionMuted(ref.SessionID, !muted)
			_ = root.savePreferences()
			root.bump(root.signals().sessionsRev)
		}})
	if !row.workspace.Archived && (live == nil || live.model.Connected) {
		title, icon := "归档会话", "archivebox"
		if row.session.Archived {
			title, icon = "恢复会话", "arrow.uturn.backward"
		}
		commands = append(commands, contextMenuCommand{ID: "archive", Title: title, Symbol: icon,
			Disabled: a.sessionArchiveRequest.busy,
			run: func() {
				operation := target
				operation.action = "archive"
				a.openSessionListTarget(operation)
			}})
	}
	return commands
}

func (a *mobileApp) sessionCompletionUnread(catalog mobileclient.DeviceCatalog, session domain.Session) bool {
	if live := a.poolDevice(catalog.Snapshot.DeviceID); live != nil {
		return live.model.Connected && live.model.HasCompletedReply(session.ID)
	}
	if catalog.RequestedAt.IsZero() {
		return false
	}
	return mobileclient.UnreadReplySince(session, a.focusDevice().model.CompletionCutoffForSnapshot(catalog.Snapshot, catalog.RequestedAt))
}

// sessionIconUnread reports whether a completed session row should keep its
// native harness brand color until the user actually opens and reads it.
// Unlike sessionCompletionUnread (which excludes pre-launch completions from
// startup attention jumps), this honors the worker's authoritative
// Completion.Unread state across cold starts, background resumes, and brief
// reconnects.
func (a *mobileApp) sessionIconUnread(catalog mobileclient.DeviceCatalog, session domain.Session) bool {
	if session.Lineage.IsDelegated() || session.Archived || session.Status != domain.ExecutionCompleted {
		return false
	}
	if live := a.poolDevice(catalog.Snapshot.DeviceID); live != nil {
		return live.model.SessionHasUnreadCompletion(session)
	}
	if c := session.Completion; c != nil {
		return !c.Pending && c.ID != "" && c.HistoryRef == session.ThreadID && c.Unread
	}
	return a.sessionCompletionUnread(catalog, session)
}
