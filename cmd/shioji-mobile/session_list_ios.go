package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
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

type sessionListRowTransitionFn func(groupKey string, visible bool, row mobileSessionRow) ui.ElementTransition

const sessionListBusyDelay = 250 * time.Millisecond

type sessionListBusyDelayState struct {
	label string
	since time.Time
}

var sessionListItemTransition = ui.ElementTransition{
	Position: true,
	Duration: 240 * time.Millisecond,
	Enter:    &ui.Motion{Collapse: true},
	Exit:     &ui.Motion{Collapse: true},
}

var sessionListFoldTransition = ui.ElementTransition{
	Colors:   true,
	Duration: 240 * time.Millisecond,
	Enter:    &ui.Motion{Collapse: true},
	Exit:     &ui.Motion{Collapse: true},
}

var sessionListStatusTransition = ui.ElementTransition{
	Duration: 180 * time.Millisecond,
	Enter:    &ui.Motion{},
	Exit:     &ui.Motion{},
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

func (a *mobileApp) sessionList(c *ui.Context) {
	a.maintainSessionCatalogs(c)
	p := palette(c)
	catalogs := a.browseCatalogs()
	devices := a.sessionDeviceChoices(catalogs)
	workspaces := a.orderedWorkspaces(catalogs)
	global := a.filter == (mobileclient.WorkspaceLocation{})
	scope := sessionListScope{a.filter, a.groupingForScope(global), false}
	now := c.Now().In(time.Local)
	if scope.grouping == groupByTime {
		c.After(mobileclient.StartOfDay(now).AddDate(0, 0, 1).Sub(now))
	}
	a.sessionListToolbar(c, devices, workspaces, global)
	groups, count := a.sessionListRows(catalogs, workspaces, global, now, false)
	status := a.sessionListStatus(c, count)
	menu := contextMenuFrame{zoom: c.Zoom()}
	if !a.prominentCompose {
		menu.excludeRect(a.homeComposeBounds)
	}
	top := float32(6)
	bottom := float32(28)
	if a.wide {
		bottom = 12
	} else if !a.prominentCompose {
		bottom = max(bottom, mobileTapSize(c)+20)
	}
	var scrollViewport ui.Rect
	ui.Column(c.Key("session-list-body")).Grow(1).Basis(0).MinHeight(0).Children(func() {
		scroll := ui.Scroll(c.Key("session-list-scroll")).Fill().Padding(top, 16, bottom)
		mobilePullToRefresh(c, scroll, "sessions", false, func() {
			a.refreshSessionCatalogs()
			a.retryDisconnectedPoolDevices()
			a.refresh()
		})
		scroll.Children(func() {
			list := c.Key(scope)
			pruneSessionGroupFolding(c, groups)
			motion := ui.Local(c.Root(), "session-list-motion", func() sessionListMotionState {
				return sessionListMotionState{filter: a.filter, grouping: scope.grouping}
			})
			groupingChanged := motion.filter == a.filter && motion.grouping != scope.grouping
			prevGroups := motion.groups
			if motion.filter != a.filter {
				prevGroups = nil
			}
			nextGroups := make(map[app.SessionLocation]string, count)
			rowTransition := func(groupKey string, visible bool, row mobileSessionRow) ui.ElementTransition {
				if groupKey == "" {
					groupKey = "flat"
				}
				t := sessionListItemTransition
				if !visible {
					return t
				}
				ref := app.SessionLocation{DeviceID: row.workspace.DeviceID, WorkspaceID: row.workspace.ID, SessionID: row.session.ID}
				nextGroups[ref] = groupKey
				if groupingChanged || prevGroups[ref] == "" || prevGroups[ref] == groupKey {
					t.Match = sessionRowMatchKey{filter: a.filter, ref: ref}
				}
				return t
			}
			ui.Column(list).Shrink(0).Children(func() {
				for _, group := range groups {
					if len(group.rows) == 0 {
						continue
					}
					if group.key == "" {
						for _, row := range group.rows {
							a.sessionRow(list, &menu, row).Transition(rowTransition("", true, row))
						}
					} else {
						a.sessionGroupWithTransition(list, &menu, group, rowTransition)
					}
				}
			})
			motion.filter, motion.grouping, motion.groups = a.filter, scope.grouping, nextGroups
		}).DrawOver(func(_ *ui.Painter, viewport ui.Rect) {
			scrollViewport = viewport
		})
		if count == 0 {
			noDevice := !a.hasSavedDevices() && !a.preview
			message := "暂无会话"
			if noDevice {
				message = "尚未添加执行设备"
			}
			empty := ui.Column(c.Key("session-list-empty")).Absolute().Fill().PaddingX(16).Gap(12).
				AlignItems(ui.Center).Justify(ui.Center).
				Transition(ui.ElementTransition{Position: true, Duration: 240 * time.Millisecond, Enter: &ui.Motion{}, Exit: &ui.Motion{}})
			if !noDevice {
				empty.IgnoreInput(true)
			}
			empty.Children(func() {
				ui.Icon(c, emptyInboxSymbol).Size(36, 36).TextColor(p.secondary).PassThrough()
				oneLine(c, message, 15, p.secondary).Role(ui.RoleStatus)
				if noDevice {
					primaryAction(c.Key("first-run-connect"), "添加执行设备", func() { a.openPair(a.home, mobileclient.Endpoint{}) })
				}
			})
		}
		if status != "" {
			insetRight := float32(16)
			if !a.prominentCompose {
				insetRight = max(insetRight, 16+mobileTapSize(c)+12)
			}
			overlay := ui.Row(c.Key("session-list-status")).Absolute().Left(16).Right(insetRight).Bottom(16).
				ZIndex(2).IgnoreInput(true).Transition(sessionListStatusTransition)
			if a.prominentCompose {
				overlay.Justify(ui.Center)
			}
			overlay.Children(func() {
				pill := floatingSurface(c, ui.Row(c.Key("session-list-status-pill")).
					Padding(7, 12).AlignItems(ui.Center).MaxWidthPercent(100), cardRadius)
				pill.Children(func() {
					label(c, status, captionTextSize, p.secondary).Role(ui.RoleStatus)
				})
			})
		}
		a.sessionListUndoToast(c, &menu)
	}).DrawOver(func(_ *ui.Painter, _ ui.Rect) {
		if !a.searching && a.home != nil {
			a.sessionListMenu.publish(a, a.home, menu, scrollViewport)
		}
	})
}

func (a *mobileApp) sessionListStatus(c *ui.Context, count int) string {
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
	busyTimer := ui.Local(c.Root(), "session-list-busy-delay", func() sessionListBusyDelayState {
		return sessionListBusyDelayState{}
	})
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
				c.After(sessionListBusyDelay - elapsed)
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

func (a *mobileApp) sessionSearchResults(c *ui.Context) {
	search := &a.inlineSearch
	if strings.TrimSpace(search.query) != "" {
		hits := search.hits()
		filtered := a.filterInlineSearchHits(hits)
		ui.Column(c).Fill().Padding(0, 16, 28).Gap(4).Children(func() {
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
				mobileSegments(c.Key("inline-search-scope"), segments, selected, func(choice string) {
					switch choice {
					case "当前设备", "当前工作区":
						a.inlineSearchScope = "device"
					case "仅活跃":
						a.inlineSearchScope = "active"
					default:
						a.inlineSearchScope = ""
					}
					a.home.Invalidate()
				})
			}
			search.status(c, a, a.home, len(filtered))
			search.resultList(c, a, a.home, filtered, a.searching)
		})
		return
	}
	groups, count := a.sessionListRows(a.browseCatalogs(), nil, a.filter == (mobileclient.WorkspaceLocation{}), c.Now(), true)
	if count == 0 {
		return
	}
	menu := contextMenuFrame{zoom: c.Zoom()}
	ui.Scroll(c.Key("search-recent")).Fill().Padding(0, 16, 28).Children(func() {
		for _, row := range groups[0].rows {
			a.sessionRow(c, &menu, row)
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

func (a *mobileApp) sessionListToolbar(c *ui.Context, devices []sessionDeviceChoice, workspaces []sessionWorkspaceChoice, global bool) {
	p := palette(c)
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
	size := mobileHeaderSize(c)
	barHeight := size
	if a.wide {
		barHeight = padBarHeight(c)
	}
	bar := ui.Row(c.Key("session-list-toolbar")).Height(barHeight).Shrink(0).ZIndex(1).PaddingX(16).Gap(8).AlignItems(ui.Center)
	bar.Children(func() {
		mobileHeaderPicker(c, title, "切换会话范围", scopeIcon).
			Menu(func(m *ui.Menu) {
				if m.Item("全部设备").Icon(mobileMenuIcon(layersSymbol)).Checked(global).Chosen() {
					a.selectListScope(mobileclient.WorkspaceLocation{})
				}
				if len(devices) > 0 {
					m.Separator()
				}
				for _, device := range devices {
					icon := mobileDeviceMenuIcon(device.icon)
					scope := mobileclient.WorkspaceLocation{DeviceID: device.deviceID}
					if m.Item(device.name).Icon(icon).Checked(a.filter == scope).Chosen() {
						a.selectListScope(scope)
					}
				}
			})
		ui.Spacer(c).MinWidth(0)
		mobileHeaderButton(c, "搜索会话", searchSymbol, func() { a.toggleSessionSearch(true) }).
			DrawOver(func(_ *ui.Painter, bounds ui.Rect) { a.searchAnchor = mobileWindowRect(bounds, c.Zoom()) })
		viewSlot := ui.Box(c.Key("session-view-slot")).Shrink(0)
		viewSlot.Children(func() {
			mobileHeaderButton(c, "会话视图", filterSymbol, nil).Menu(func(m *ui.Menu) {
				if a.filter.WorkspaceID == "" {
					if m.Item("排列置顶会话").Disabled(len(a.pinnedRows()) < 2).Chosen() {
						a.arrangePins()
					}
					m.Separator()
				} else if commands := a.workspaceListCommands(a.filter); len(commands) > 0 {
					for _, command := range commands {
						if m.Item(command.Title).Disabled(command.Disabled).Chosen() {
							command.run()
						}
					}
					m.Separator()
				}
				menuChoice(m, "归档", false, func() { a.openArchive(a.home) })
				menuChoice(m, "全文搜索", false, func() { a.openContentSearch(a.home, "") })
				menuChoice(m, "待我处理", false, func() { a.openAttention(a.home) })
				if m.Item("最近操作").Chosen() {
					a.openRecentOperations(a.home)
				}
			})
			if attentionCount > 0 {
				ui.Box(c.Key("attention-dot")).Absolute().Top(6).Right(6).Size(8, 8).Radius(4).Background(p.warning).PassThrough()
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

func pruneSessionGroupFolding(c *ui.Context, groups []mobileSessionGroup) {
	folding := ui.Local(c.Root(), "session-group-folding", func() map[string]bool { return map[string]bool{} })
	active := make(map[string]bool, len(groups))
	for _, group := range groups {
		if len(group.rows) > 0 && group.key != "" {
			active[group.key] = true
			// Pre-register any group whose toggle happened before this render pass so
			// sibling groups rendered earlier in the list also switch to sessionListFoldTransition
			// on frame 1 instead of running a competing Position spring.
			expanded := ui.Local(c.Root(), "session-group-expanded:"+group.key, func() bool { return true })
			wasExpanded := ui.Local(c.Root(), "session-group-prev-expanded:"+group.key, func() bool { return *expanded })
			if *wasExpanded != *expanded {
				(*folding)[group.key] = true
			}
		}
	}
	for key := range *folding {
		if !active[key] {
			delete(*folding, key)
		}
	}
}

func (a *mobileApp) sessionGroup(c *ui.Context, menu *contextMenuFrame, group mobileSessionGroup) {
	a.sessionGroupWithTransition(c, menu, group, nil)
}

func (a *mobileApp) sessionGroupWithTransition(c *ui.Context, menu *contextMenuFrame, group mobileSessionGroup, rowTransition sessionListRowTransitionFn) {
	p := palette(c)
	bg := p.canvas
	if a.wide {
		bg = p.panel
	}
	section := c.Key(group.key)
	expanded := ui.Local(c.Root(), "session-group-expanded:"+group.key, func() bool { return true })
	wasExpanded := ui.Local(c.Root(), "session-group-prev-expanded:"+group.key, func() bool { return *expanded })
	folding := ui.Local(c.Root(), "session-group-folding", func() map[string]bool { return map[string]bool{} })
	toggled := *wasExpanded != *expanded
	if toggled {
		*wasExpanded = *expanded
		(*folding)[group.key] = true
		mygo.Haptics.Selection()
	}
	transition := sessionListItemTransition
	if len(*folding) > 0 {
		// CollapsibleBase owns the 250ms fold geometry; skip sibling Position easing while folding.
		transition = sessionListFoldTransition
	}
	ui.Column(section).Margin(2, 0, 2).Transition(transition).Children(func() {
		pending := 0
		if !*expanded {
			for _, row := range group.rows {
				pending += row.requests
			}
		}
		value := group.device
		if pending > 0 {
			value = pendingSessionDescription(value, pending)
		}
		disclosure := ui.CollapsibleBase(section, expanded)
		progress := disclosure.Progress()
		if progress > 0 && progress < 1 {
			(*folding)[group.key] = true
		} else if !toggled {
			delete(*folding, group.key)
		}
		ui.Box(section.Key("group-header")).FillWidth().Sticky().Top(0).Background(bg).Children(func() {
			header := disclosure.Trigger.FillWidth().MinHeight(mobileTapSize(c)).PaddingY(2).Gap(8).AlignItems(ui.Center).Background(bg).
				Role(ui.RoleButton).Label(group.title).Value(value).Children(func() {
				oneLine(section, group.title, 13, p.secondary).FontWeight(640).Grow(1).MinWidth(0).PassThrough()
				if group.device != "" {
					_, glyph := mobileDeviceIcon(a.savedDevice(group.workspace.DeviceID).Icon)
					alignedSymbol(section, glyph, group.device, mobileStatusFont(section, 11.5), 11, p.secondary)
					oneLine(section, group.device, 11.5, p.secondary).MaxWidth(130).PassThrough()
				}
				if pending != 0 {
					oneLine(section.Key("group-pending"), fmt.Sprint(pending), 12, p.warning).PassThrough()
				}
				angle := -90 * (1 - disclosure.Progress())
				ui.Icon(section.Key("group-chevron"), downSymbol).Size(12, 12).Shrink(0).Transform(ui.Rotation(angle)).TextColor(p.secondary).PassThrough()
			})
			if group.workspace.WorkspaceID != "" {
				if a.wide {
					header.Padding(2, mobileTapSize(c)+4, 2, 0)
					grip := mobileOrderGrip(section.Key("reorder"), "拖动工作区排序", group.workspace).
						Absolute().Right(0).Top(0)
					menu.exclude(grip)
					mobileOrderDrop(section, header, group.workspace, func(from mobileclient.WorkspaceLocation) {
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
		disclosure.Panel(func() {
			for _, row := range group.rows {
				transition := sessionListItemTransition
				if rowTransition != nil {
					transition = rowTransition(group.key, *expanded, row)
				}
				a.sessionRow(section, menu, row).Transition(transition)
			}
		}).IgnoreInput(!*expanded).AccessHidden(!*expanded)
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

func (a *mobileApp) sessionRow(c *ui.Context, menu *contextMenuFrame, item mobileSessionRow) ui.Element {
	p := palette(c)
	session, requests := item.session, item.requests
	ref := app.SessionLocation{DeviceID: item.workspace.DeviceID, WorkspaceID: item.workspace.ID, SessionID: session.ID}
	row := c.Key(ref.DeviceID + ":" + ref.WorkspaceID + ":" + ref.SessionID)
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
		if !item.cached && (live == nil || live.presentationConnected(c)) {
			status = p.active
			liveActive = true
			pulse = !c.Preferences().ReduceMotion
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
		button := ui.ButtonBase(row).AlignSelf(ui.Stretch).MinHeight(max(46, mobileHeaderSize(c))).Padding(6, 10).Margin(1, -10).AlignItems(ui.Center).Justify(ui.Center).Radius(10).
			Role(ui.RoleButton).Label(session.Title).Value(value).AccessSelected(selected).
			Description("长按预览会话").OnClick(func() {
			mygo.Haptics.Selection()
			open()
		})
		rowBg := bg
		if !selected && button.Pressed() {
			rowBg = p.selected
		}
		surfaceBg := p.canvas
		if a.wide {
			surfaceBg = p.panel
		}
		dotCutoutTarget := surfaceBg
		if selected || button.Pressed() {
			dotCutoutTarget = p.selected
		}
		dotCutout := button.AnimateColor("row-dot-bg", dotCutoutTarget, mobileNonMotion(140*time.Millisecond))
		button.Background(button.AnimateColor("row-bg", rowBg, mobileNonMotion(140*time.Millisecond))).Children(func() {
			ui.Column(row).WidthPercent(100).Gap(3).Children(func() {
				ui.Row(row).Gap(10).AlignItems(ui.Center).Children(func() {
					font := mobileStatusFont(row, 15)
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
						renderMobileSessionHarnessMarker(row, p, session.Title, font, token, item.requests, active, liveActive, unread, failed, session.Status == domain.ExecutionCompleted, dotCutout)
					} else if glyph != nil {
						ui.Box(row).Size(mobileSessionMarkerSlot, mobileSessionMarkerSlot).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).PassThrough().Children(func() {
							alignedSymbol(row, glyph, session.Title, font, 12, status)
						})
					} else {
						ui.Box(row).Size(mobileSessionMarkerSlot, mobileSessionMarkerSlot).Shrink(0).PassThrough().Draw(func(p *ui.Painter, r ui.Rect) {
							p.Fill(ui.Rect{X: r.X + (r.W-4)/2, Y: r.Y + (r.H-4)/2 + inkCenterOffset(session.Title, font), W: 4, H: 4}, mobileBreathingInk(p, status, pulse), 2)
						})
					}
					oneLine(row.Key("session-title"), session.Title, 15, p.ink).Grow(1).
						ContentTransition(ui.ContentTransition{Animation: &mobileTitleMotion})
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
						ui.Row(row.Key("session-meta-right")).Gap(5).AlignItems(ui.Center).Shrink(0).Children(func() {
							if muted {
								ui.Icon(row, bellOffSymbol).Size(12, 12).TextColor(p.secondary.Alpha(.75)).PassThrough()
							}
							if hasLiveElapsed {
								clockFont := mobileStatusFont(row, captionTextSize)
								mobileLiveClock(row.Key("session-elapsed"), clockFont, trailingColor, true, func(now time.Time) (string, time.Duration) {
									d := max(time.Duration(0), now.Sub(liveSince))
									return mobileFormatSidebarElapsed(d), mobileNextSecondTick(d)
								}).PassThrough()
							} else if trailingText != "" {
								oneLine(row, trailingText, captionTextSize, trailingColor).FontFeatures("tnum").Shrink(0)
							}
						})
					}
				})
				meta := item.metadata()
				if meta != "" {
					oneLine(row, meta, 11.5, p.secondary).Font("monospace").Margin(0, 0, 0, mobileSessionMarkerSlot+10)
				}
			})
		})
		if a.wide && (pinned || item.inGroup) {
			button.Padding(6, mobileTapSize(c)+4, 6, 10)
		}
		if a.wide && pinned {
			grip := mobileOrderGrip(row.Key("reorder"), "拖动置顶会话排序", item.pin).Absolute().Top(2).Right(0)
			menu.exclude(grip)
			mobileOrderDrop(row, button, item.pin, func(from app.SessionLocation) { a.movePin(from, item.pin) })
		} else if a.wide && item.inGroup {
			grip := mobileOrderGrip(row.Key("reorder"), "拖动工作区会话排序", mobileWorkspaceSessionDrag{ref}).Absolute().Top(2).Right(0)
			menu.exclude(grip)
			mobileOrderDrop(row, button, mobileWorkspaceSessionDrag{ref}, func(from mobileWorkspaceSessionDrag) {
				a.moveWorkspaceSession(from.ref, ref)
			})
		}
		menu.add(button, ref.DeviceID+":"+ref.WorkspaceID+":"+ref.SessionID, contextMenuTarget{
			location: ref, session: session, open: open, commands: a.sessionRowCommands(target, item),
		})
		return button
	}
	if !a.wide || !pinned && !item.inGroup {
		return draw()
	}
	return ui.Box(row.Key("row-controls")).FillWidth().Children(func() { draw() })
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
						a.home.Invalidate()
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
			a.home.Invalidate()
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
