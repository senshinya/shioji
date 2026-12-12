package main

import (
	"fmt"
	"slices"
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
	key, title, device string
	workspace          mobileclient.WorkspaceLocation
	rows               []mobileSessionRow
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

type sessionListScope struct {
	workspace mobileclient.WorkspaceLocation
	grouping  sessionGrouping
	archive   bool
}

type sessionRowMatchKey struct {
	filter mobileclient.WorkspaceLocation
	ref    app.SessionLocation
}

type sessionListMotionState struct {
	filter   mobileclient.WorkspaceLocation
	grouping sessionGrouping
	groups   map[app.SessionLocation]string
}

type sessionListRowStyleFn func(groupKey string, visible bool, row mobileSessionRow) style.Attr

const sessionListBusyDelay = 250 * time.Millisecond

type sessionListBusyDelayState struct {
	label string
	since time.Time
}

var sessionListItemStyle = style.Of(
	style.Enter(style.Opacity(0), style.Collapse(true)),
	style.Exit(style.Opacity(0), style.Collapse(true)),
	ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: 240 * time.Millisecond, Ease: ui.EaseOut},
		Position:  true,
		Opacity:   true,
	}),
)

var sessionListFoldStyle = style.Of(
	style.Enter(style.Opacity(0), style.Collapse(true)),
	style.Exit(style.Opacity(0), style.Collapse(true)),
	ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: 240 * time.Millisecond, Ease: ui.EaseOut},
		Colors:    true,
		Opacity:   true,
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
		Animation: ui.Animation{Duration: 240 * time.Millisecond, Ease: ui.EaseOut},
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

func (a *mobileApp) scopedWorkspaces(workspaces []sessionWorkspaceChoice) []sessionWorkspaceChoice {
	if a.filter == (mobileclient.WorkspaceLocation{}) {
		return workspaces
	}
	var filtered []sessionWorkspaceChoice
	for _, workspace := range workspaces {
		if a.filter.Includes(domain.Workspace{ID: workspace.location.WorkspaceID, DeviceID: workspace.location.DeviceID}) {
			filtered = append(filtered, workspace)
		}
	}
	return filtered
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
	var lastCount int
	var lastMenu contextMenuFrame
	var scrollViewport ui.Rect
	ui.Dynamic(func() {
		subscribeList()
		a.maintainSessionCatalogs()
		catalogs := a.browseCatalogs()
		devices := a.sessionDeviceChoices(catalogs)
		workspaces := a.orderedWorkspaces(catalogs)
		global := a.filter == (mobileclient.WorkspaceLocation{})
		a.sessionListToolbar(devices, workspaces, global)
	})
	ui.Column().Key("session-list-body").Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).Children(func() {
		scroll := ui.ScrollView().Key("session-list-scroll").Style(style.Width(style.Fill), style.Height(style.Fill), style.Dynamic(func() style.Attr {
			sig.padLayoutRev.Get()
			top := float32(6)
			bottom := float32(28)
			if a.wide {
				bottom = 12
			} else if !a.prominentCompose {
				bottom = max(bottom, mobileTapSize()+20)
			}
			return style.Padding(top, 16, bottom)
		}))
		mobilePullToRefresh(scroll, func() bool { return false }, func() {
			a.refreshSessionCatalogs()
			a.retryDisconnectedPoolDevices()
			a.refresh()
		})
		scroll.Children(func() {
			ui.Dynamic(func() {
				subscribeList()
				catalogs := a.browseCatalogs()
				workspaces := a.orderedWorkspaces(catalogs)
				global := a.filter == (mobileclient.WorkspaceLocation{})
				scope := sessionListScope{a.filter, a.groupingForScope(global), false}
				now := c.Now().In(time.Local)
				if scope.grouping == groupByTime {
					cancel := c.After(mobileclient.StartOfDay(now).AddDate(0, 0, 1).Sub(now), func() {
						root.bump(sig.sessionsRev)
					})
					ui.OnCleanup(cancel)
				}
				groups, count := a.sessionListRows(catalogs, workspaces, global, now, false)
				lastCount = count
				menu := contextMenuFrame{zoom: c.Zoom()}
				if !a.prominentCompose {
					menu.excludeRect(a.homeComposeBounds)
				}
				motion := &root.sessionListMotion
				groupingChanged := motion.filter == a.filter && motion.grouping != scope.grouping
				prevGroups := motion.groups
				if motion.filter != a.filter {
					prevGroups = nil
				}
				nextGroups := make(map[app.SessionLocation]string, count)
				rowStyle := func(groupKey string, visible bool, row mobileSessionRow) style.Attr {
					if groupKey == "" {
						groupKey = "flat"
					}
					if !visible {
						return sessionListItemStyle
					}
					ref := app.SessionLocation{DeviceID: row.workspace.DeviceID, WorkspaceID: row.workspace.ID, SessionID: row.session.ID}
					nextGroups[ref] = groupKey
					if motion.filter == a.filter || prevGroups[ref] == "" || prevGroups[ref] == groupKey {
						return style.Of(
							style.Enter(style.Opacity(0), style.Collapse(true)),
							style.Exit(style.Opacity(0), style.Collapse(true)),
							ui.Animate(&ui.Transition{
								Animation: ui.Animation{Duration: 240 * time.Millisecond, Ease: ui.EaseOut},
								Position:  true,
								Opacity:   true,
								Match:     sessionRowMatchKey{filter: a.filter, ref: ref},
							}),
						)
					}
					_ = groupingChanged
					return sessionListItemStyle
				}
				ui.Column().Key(scope).Style(style.NoShrink(true)).Children(func() {
					for _, group := range groups {
						if len(group.rows) == 0 {
							continue
						}
						if group.key == "" {
							for _, row := range group.rows {
								a.sessionRow(&menu, row).Style(rowStyle("", true, row))
							}
						} else {
							a.sessionGroupWithStyle(&menu, group, rowStyle)
						}
					}
				})
				motion.filter, motion.grouping, motion.groups = a.filter, scope.grouping, nextGroups
				lastMenu = menu
			})
		}).DrawOver(func(_ *ui.Painter, viewport ui.Rect) {
			scrollViewport = viewport
		})
		ui.Dynamic(func() {
			subscribeList()
			if lastCount != 0 {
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
			status := a.sessionListStatus(lastCount)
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
		a.sessionListUndoToast(&lastMenu)
	}).DrawOver(func(_ *ui.Painter, _ ui.Rect) {
		if !a.searching && a.home != nil {
			a.sessionListMenu.publish(a, a.home, lastMenu, scrollViewport)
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
	groups, count := a.sessionListRows(a.browseCatalogs(), nil, a.filter == (mobileclient.WorkspaceLocation{}), c.Now(), true)
	if count == 0 {
		return
	}
	menu := contextMenuFrame{zoom: c.Zoom()}
	ui.ScrollView().Key("search-recent").Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(0, 16, 28)).Children(func() {
		for _, row := range groups[0].rows {
			a.sessionRow(&menu, row)
		}
	}).DrawOver(func(_ *ui.Painter, viewport ui.Rect) {
		if a.searching && a.home != nil && strings.TrimSpace(search.query) == "" {
			a.sessionListMenu.publish(a, a.home, menu, viewport)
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

func (a *mobileApp) sessionListToolbar(devices []sessionDeviceChoice, workspaces []sessionWorkspaceChoice, global bool) {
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
		mobileHeaderPicker(title, "切换会话范围", scopeIcon).
			Menu(func(m *ui.Menu) {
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
		mobileHeaderButton("搜索会话", searchSymbol, func() { a.toggleSessionSearch(true) }).
			DrawOver(func(_ *ui.Painter, bounds ui.Rect) { a.searchAnchor = mobileWindowRect(bounds, c.Zoom()) })
		viewSlot := ui.Box().Key("session-view-slot").Style(style.NoShrink(true))
		viewSlot.Children(func() {
			mobileHeaderButton("会话视图", filterSymbol, nil).Menu(func(m *ui.Menu) {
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
}

func (a *mobileApp) sessionListRows(catalogs []mobileclient.DeviceCatalog, workspaces []sessionWorkspaceChoice, global bool, now time.Time, flat bool) ([]mobileSessionGroup, int) {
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
			case session.Status.Active():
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

func (a *mobileApp) sessionGroup(menu *contextMenuFrame, group mobileSessionGroup) {
	a.sessionGroupWithStyle(menu, group, nil)
}

func (a *mobileApp) sessionGroupWithStyle(menu *contextMenuFrame, group mobileSessionGroup, rowStyle sessionListRowStyleFn) {
	p := mobilePalette
	bg := p.canvas
	if a.wide {
		bg = p.panel
	}
	expanded := a.sessionGroupExpandedSig(group.key)
	mounted := false
	ui.Watch(expanded.Get, func(_, _ bool) {
		if mounted {
			mygo.Haptics.Selection()
		}
		mounted = true
	})
	chevronAngle := ui.AnimateTo(func() float32 {
		if expanded.Get() {
			return 0
		}
		return -90
	}, ui.Animation{Duration: 240 * time.Millisecond, Ease: ui.EaseOut})

	ui.Column().Key(group.key).Style(style.Margin(2, 0, 2), sessionListFoldStyle).Children(func() {
		totalPending := 0
		for _, row := range group.rows {
			totalPending += row.requests
		}
		collapsedPending := func() int {
			if expanded.Get() {
				return 0
			}
			return totalPending
		}
		value := group.device
		if !expanded.Peek() && totalPending > 0 {
			value = pendingSessionDescription(value, totalPending)
		}
		disclosure := ui.CollapsibleBase(expanded)
		ui.Box().Key("group-header").Style(style.Width(style.Fill), style.Position(style.Sticky), style.Top(0), style.Background(bg)).Children(func() {
			headerPad := style.Padding(2, 0)
			if group.workspace.WorkspaceID != "" && a.wide {
				headerPad = style.Padding(2, mobileTapSize()+4, 2, 0)
			}
			header := disclosure.Trigger.Style(
				style.Width(style.Fill), style.MinHeight(mobileTapSize()), headerPad,
				style.Gap(8), style.Align(style.Center), style.Background(bg),
			).Role(ui.RoleButton).Label(group.title).Value(value).Children(func() {
				oneLine(group.title, 13, p.secondary).Style(style.FontWeight(640), style.Grow(1), style.MinWidth(0)).PassThrough(true)
				if group.device != "" {
					_, glyph := mobileDeviceIcon(a.savedDevice(group.workspace.DeviceID).Icon)
					alignedSymbol(glyph, group.device, mobileStatusFont(11.5), 11, p.secondary)
					oneLine(group.device, 11.5, p.secondary).Style(style.MaxWidth(130)).PassThrough(true)
				}
				ui.Show(func() bool { return collapsedPending() != 0 }, func() {
					oneLine(fmt.Sprint(totalPending), 12, p.warning).PassThrough(true)
				})
				ui.Icon(downSymbol).Key("group-chevron").Style(
					style.Width(12), style.Height(12), style.NoShrink(true),
					style.TextColor(p.secondary), style.Rotate(chevronAngle.Get),
				).PassThrough(true)
			})
			if group.workspace.WorkspaceID != "" {
				if a.wide {
					grip := mobileOrderGrip("拖动工作区排序", group.workspace).
						Style(style.Position(style.Absolute), style.Right(0), style.Top(0))
					menu.exclude(grip)
					mobileOrderDrop(header, group.workspace, func(from mobileclient.WorkspaceLocation) {
						a.moveWorkspace(from, group.workspace)
					})
				}
				menu.add(header.Description("长按显示工作区操作"), group.key, contextMenuTarget{
					commands: a.workspaceListCommands(group.workspace),
				})
			} else {
				menu.exclude(header)
			}
		})
		disclosure.Panel(func(panel ui.Element) {
			panel.Style(sessionListFoldStyle)
			for _, row := range group.rows {
				st := sessionListItemStyle
				if rowStyle != nil {
					st = rowStyle(group.key, true, row)
				}
				a.sessionRow(menu, row).Style(st)
			}
		})
	})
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

func (a *mobileApp) sessionRow(menu *contextMenuFrame, item mobileSessionRow) ui.Element {
	c := ui.Current()
	p := mobilePalette
	session, requests := item.session, item.requests
	ref := app.SessionLocation{DeviceID: item.workspace.DeviceID, WorkspaceID: item.workspace.ID, SessionID: session.ID}
	rowKey := ref.DeviceID + ":" + ref.WorkspaceID + ":" + ref.SessionID
	pinned := item.pin.SessionID != ""
	focus := a.focusDevice()
	live := a.poolDevice(ref.DeviceID)
	selected := ref.DeviceID == focus.model.Snapshot.DeviceID && focus.model.SessionID == session.ID && (a.wide || a.chat != nil)
	if a.wide {
		if review := focus.currentSplitReview(); review.right {
			selected = ref.DeviceID == review.owner.model.Snapshot.DeviceID &&
				ref.WorkspaceID == review.state.session.WorkspaceID && ref.SessionID == review.state.session.ID
		}
	}
	bg := p.canvas.Alpha(0)
	if selected {
		bg = p.selected
	}
	status, name, glyph := p.secondary, "空闲", (*ui.SVG)(nil)
	pulse := false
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
			pulse = !ui.Untrack(c.Preferences).ReduceMotion
		}
	case session.Status == domain.ExecutionCompleted:
		name, glyph = "已完成", checkSymbol
		if a.sessionIconUnread(a.sessionCatalog(ref.DeviceID), session) {
			status = p.active
		}
	case session.Status == domain.ExecutionInterrupted || session.Status == domain.ExecutionAbandoned:
		name, glyph = "已停止", stopSymbol
	case session.Status == domain.ExecutionFailed:
		name, glyph, status = "执行失败", closeSymbol, p.diffRemoved
	case session.Status == domain.ExecutionUnknown:
		name, glyph = "执行状态待确认", infoSymbol
	}
	value := strings.Trim(item.metadata()+" · "+item.dateLabel+" · "+name, " ·")
	if item.cached {
		value += " · 上次读取"
	}
	target := sessionListTarget{location: ref, pinned: pinned, archived: session.Archived || item.workspace.Archived}
	open := func() { a.openSessionListTarget(target) }
	draw := func() ui.Element {
		pad := style.Padding(6, 10)
		if a.wide && (pinned || item.inGroup) {
			pad = style.Padding(6, mobileTapSize()+4, 6, 10)
		}
		surfaceBg := p.canvas
		if a.wide {
			surfaceBg = p.panel
		}
		dotCutout := surfaceBg
		if selected {
			dotCutout = p.selected
		}
		button := ui.ButtonBase().Key(rowKey).Style(
			style.AlignSelf(style.Stretch), style.MinHeight(max(46, mobileHeaderSize())),
			pad, style.Margin(1, -10), style.Align(style.Center), style.Justify(style.Center),
			style.Radius(10), style.Background(bg),
			style.Pressed(style.Background(p.selected)),
			ui.Animate(&ui.Transition{Animation: mobileNonMotion(140 * time.Millisecond), Colors: true}),
		).Role(ui.RoleButton).Label(session.Title).Value(value).AccessSelected(selected).
			Description("长按预览会话").OnClick(func() {
			mygo.Haptics.Selection()
			open()
		})
		button.Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(3)).Children(func() {
				ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
					font := mobileStatusFont(15)
					catalog := a.sessionCatalog(ref.DeviceID)
					unread := session.Status == domain.ExecutionCompleted && a.sessionIconUnread(catalog, session)
					active := session.Status.Active()
					failed := session.Status == domain.ExecutionFailed
					descIcon := ""
					if live := a.poolDevice(ref.DeviceID); live != nil {
						descIcon = live.model.SessionReadiness(session).Descriptor().Icon
					}
					token := mobileSessionHarnessToken(session.HarnessID, descIcon)
					if token != "" {
						renderMobileSessionHarnessMarker(p, session.Title, font, token, item.requests, active, liveActive, unread, failed, session.Status == domain.ExecutionCompleted, dotCutout)
					} else if glyph != nil {
						ui.Box().Style(style.Width(mobileSessionMarkerSlot), style.Height(mobileSessionMarkerSlot), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).PassThrough(true).Children(func() {
							alignedSymbol(glyph, session.Title, font, 12, status)
						})
					} else {
						ui.Box().Style(style.Width(mobileSessionMarkerSlot), style.Height(mobileSessionMarkerSlot), style.NoShrink(true)).PassThrough(true).Draw(func(p *ui.Painter, r ui.Rect) {
							p.Fill(ui.Rect{X: r.X + (r.W-4)/2, Y: r.Y + (r.H-4)/2 + inkCenterOffset(session.Title, font), W: 4, H: 4}, mobileBreathingInk(p, status, pulse), 2)
						})
					}
					oneLine(session.Title, 15, p.ink).Style(style.Grow(1)).
						ContentTransition(ui.ContentTransition{Animation: mobileTitleMotion})
					muted := a.splitRoot().preferences.SessionMuted(session.ID)
					trailingText := item.dateLabel
					trailingColor := p.secondary
					var liveSince time.Time
					hasLiveElapsed := false
					if item.requests > 0 {
						trailingText = "待确认"
						trailingColor = p.warning
					} else if active {
						if since, ok := a.mobileSessionElapsedStart(session, item.updatedAt); ok {
							liveSince = since
							hasLiveElapsed = true
							trailingText = ""
						}
					} else if failed {
						trailingText = "失败"
						trailingColor = p.diffRemoved
					}
					if muted || trailingText != "" || hasLiveElapsed {
						ui.Row().Key("session-meta-right").Style(style.Gap(5), style.Align(style.Center), style.NoShrink(true)).Children(func() {
							if muted {
								ui.Icon(bellOffSymbol).Style(style.Width(12), style.Height(12), style.TextColor(p.secondary.Alpha(.75))).PassThrough(true)
							}
							if hasLiveElapsed {
								clockFont := mobileStatusFont(captionTextSize)
								mobileLiveClock(clockFont, trailingColor, true, func(now time.Time) (string, time.Duration) {
									d := max(time.Duration(0), now.Sub(liveSince))
									return mobileFormatSidebarElapsed(d), mobileNextSecondTick(d)
								}).PassThrough(true)
							} else if trailingText != "" {
								oneLine(trailingText, captionTextSize, trailingColor).Style(style.FontFeatures("tnum"), style.NoShrink(true))
							}
						})
					}
				})
				meta := item.metadata()
				if meta != "" {
					oneLine(meta, 11.5, p.secondary).Style(style.Font("monospace"), style.Margin(0, 0, 0, mobileSessionMarkerSlot+10))
				}
			})
		})
		if a.wide && pinned {
			grip := mobileOrderGrip("拖动置顶会话排序", item.pin).Style(style.Position(style.Absolute), style.Top(2), style.Right(0))
			menu.exclude(grip)
			mobileOrderDrop(button, item.pin, func(from app.SessionLocation) { a.movePin(from, item.pin) })
		} else if a.wide && item.inGroup {
			grip := mobileOrderGrip("拖动工作区会话排序", mobileWorkspaceSessionDrag{ref}).Style(style.Position(style.Absolute), style.Top(2), style.Right(0))
			menu.exclude(grip)
			mobileOrderDrop(button, mobileWorkspaceSessionDrag{ref}, func(from mobileWorkspaceSessionDrag) {
				a.moveWorkspaceSession(from.ref, ref)
			})
		}
		menu.add(button, rowKey, contextMenuTarget{
			location: ref, session: session, open: open, commands: a.sessionRowCommands(target, item),
		})
		return button
	}
	if !a.wide || !pinned && !item.inGroup {
		return draw()
	}
	return ui.Box().Key(rowKey + ":controls").Style(style.Width(style.Fill)).Children(func() { draw() })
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

func pendingSessionDescription(value string, count int) string {
	return strings.Trim(value+" · "+fmt.Sprintf("%d 项待处理", count), " ·")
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
