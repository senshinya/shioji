//go:build ios || android

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/tailnet"
)

const (
	sessionCatalogTimeout  = 15 * time.Second
	sessionCatalogInterval = 25 * time.Second
)

const (
	workspaceTerminalAction = "workspace-terminal"
	workspaceSettingsAction = "workspace-settings"
	workspaceImportAction   = "workspace-import"
	workspaceArchiveAction  = "workspace-archive"
)

type sessionListTarget struct {
	location     app.SessionLocation
	action       string
	pinned       bool
	archived     bool
	notification *mobileNotificationRoute
	attention    *attentionTarget
	title        string
	scope        string
	problem      string
	attempt      uint64
	retry        bool
}

type sessionGrouping string

const (
	groupByStatus    sessionGrouping = "status"
	groupByTime      sessionGrouping = "time"
	groupByWorkspace sessionGrouping = "workspace"
)

type sessionGroupingSettings struct {
	Global    sessionGrouping `json:"global,omitempty"`
	Workspace sessionGrouping `json:"workspace,omitempty"`
}

func (a *mobileApp) groupingForScope(global bool) sessionGrouping {
	group := a.sessionGroupings.Global
	if !global && a.filter.WorkspaceID != "" {
		group = a.sessionGroupings.Workspace
	}
	if group == groupByTime || a.filter.WorkspaceID == "" && group == groupByWorkspace {
		return group
	}
	return groupByStatus
}

func (a *mobileApp) groupingFile() string {
	return filepath.Join(a.rootDirectory, "session-groupings.json")
}

func (a *mobileApp) loadSessionBrowsing() {
	if a.rootDirectory != "" {
		a.loadNavigationOrder()
	}
	if value, err := os.ReadFile(a.groupingFile()); err == nil {
		_ = json.Unmarshal(value, &a.sessionGroupings)
	} else if os.IsNotExist(err) {
		if legacy, err := os.ReadFile(filepath.Join(a.rootDirectory, "workspace-grouping")); err == nil && strings.TrimSpace(string(legacy)) == "true" {
			a.sessionGroupings.Global = groupByWorkspace
		}
	}
	a.sessionCatalogs = make(map[string]mobileclient.DeviceCatalog)
	for _, device := range a.savedDevices.Devices {
		id := device.Endpoint.DeviceID
		if id == "" {
			continue
		}
		if directory, err := a.deviceDirectory(device); err == nil {
			cached := readCachedCatalog(directory, id)
			a.sessionCatalogs[id] = mobileclient.DeviceCatalog{Snapshot: cached.Snapshot, Address: device.Endpoint.Address}
		}
	}
	for _, catalog := range a.browseCatalogs() {
		a.observeNavigationOrder(catalog.Snapshot)
	}
}

func (a *mobileApp) setSessionGrouping(group sessionGrouping, global bool) {
	if a.groupingForScope(global) == group {
		return
	}
	settings := a.sessionGroupings
	if global || a.filter.WorkspaceID == "" {
		settings.Global = group
	} else {
		settings.Workspace = group
	}
	if !a.preview && a.rootDirectory != "" {
		data, _ := json.Marshal(settings)
		if err := app.WriteState(a.groupingFile(), data); err != nil {
			a.sessionListNotice = "无法保存会话分组"
			a.bump(a.signals().sessionsRev, a.signals().toastRev)
			return
		}
	}
	a.sessionGroupings = settings
	a.bump(a.signals().sessionsRev)
}

func (a *mobileApp) cacheSessionCatalog() {
	id := a.endpoint.DeviceID
	if a.sessionCatalogs == nil || id == "" || id != a.model.Snapshot.DeviceID {
		return
	}
	// Do not replace a verified browse result with an older disk snapshot
	// when leaving a device that still cannot be reached.
	if a.model.Connected || a.sessionCatalogs[id].Snapshot.DeviceID == "" {
		catalog := a.sessionCatalog(id)
		catalog.Snapshot.Operations = nil
		catalog.RouteID = a.activeEndpoint().RouteID()
		catalog.Timing = a.activeDeviceTiming(catalog.RouteID)
		catalog.CheckedAt = time.Now()
		if a.model.Connected && catalog.RequestedAt.IsZero() {
			catalog.RequestedAt = catalog.CheckedAt
		}
		a.sessionCatalogs[id] = catalog
	}
}

func (a *mobileApp) sessionCatalog(id string) mobileclient.DeviceCatalog {
	root := a.splitRoot()
	name := root.savedDevice(id).Name
	if live := root.poolDevice(id); live != nil && live.model.Snapshot.DeviceID == id {
		catalog := mobileclient.DeviceCatalog{Snapshot: live.model.Snapshot, Address: live.activeEndpoint().Address, Name: name, Minor: live.model.WorkerMinor}
		if live.preview {
			catalog.Address = live.deviceName()
		}
		if live.model.Connected {
			catalog.RequestedAt = catalog.Snapshot.ObservedAt
		}
		return catalog
	}
	catalog := root.sessionCatalogs[id]
	catalog.Name = name
	return catalog
}

func (a *mobileApp) browseCatalogs() []mobileclient.DeviceCatalog {
	root := a.splitRoot()
	var catalogs []mobileclient.DeviceCatalog
	included := make(map[string]bool, len(root.savedDevices.Devices)+1)
	for _, saved := range root.savedDevices.Devices {
		id := saved.Endpoint.DeviceID
		catalog := root.sessionCatalog(id)
		if catalog.Snapshot.DeviceID == id && id != "" {
			catalogs = append(catalogs, catalog)
			included[id] = true
		}
	}
	for _, dev := range root.allPoolDevices() {
		if id := dev.model.Snapshot.DeviceID; id != "" && !included[id] {
			catalogs = append(catalogs, root.sessionCatalog(id))
			included[id] = true
		}
	}
	return catalogs
}

const backgroundCatalogGrace = 3 * time.Second

func (a *mobileApp) cancelSessionCatalogRefreshes() {
	root := a.splitRoot()
	for id, cancel := range root.sessionCatalogCancels {
		if cancel != nil {
			cancel()
		}
		delete(root.sessionCatalogCancels, id)
	}
}

func deviceHasDirectRoute(device savedMobileDevice) bool {
	for _, ep := range device.Endpoints() {
		if ep.TailnetPeerID == "" && ep.Address != "" {
			return true
		}
	}
	return false
}

func deviceHasTailnetRoute(device savedMobileDevice) bool {
	for _, ep := range device.Endpoints() {
		if ep.TailnetPeerID != "" {
			return true
		}
	}
	return false
}

func (a *mobileApp) refreshSessionCatalogs() {
	root := a.splitRoot()
	if root.signer == nil || root.sessionCatalogs == nil {
		return
	}
	root.catalogNextRefresh = time.Now().Add(sessionCatalogInterval)
	if root.sessionCatalogCancels == nil {
		root.sessionCatalogCancels = make(map[string]context.CancelFunc)
	}
	if root.sessionCatalogSeq == nil {
		root.sessionCatalogSeq = make(map[string]uint64)
	}
	activeOverflow := make(map[string]bool, len(root.savedDevices.Devices))
	for _, device := range root.savedDevices.Devices {
		id := device.Endpoint.DeviceID
		if id != "" && root.poolDevice(id) == nil {
			activeOverflow[id] = true
		}
	}
	for id, cancel := range root.sessionCatalogCancels {
		if !activeOverflow[id] {
			if cancel != nil {
				cancel()
			}
			delete(root.sessionCatalogCancels, id)
		}
	}
	signer, route := root.signer, root.routeDial()
	for _, device := range root.savedDevices.Devices {
		id := device.Endpoint.DeviceID
		if id == "" || root.poolDevice(id) != nil {
			continue
		}
		if root.sessionCatalogCancels[id] != nil {
			continue
		}
		tnState := root.deviceTailnetState(device)
		if tnState == deviceTailnetPaused || (tnState == deviceTailnetStarting && !deviceHasDirectRoute(device)) {
			continue
		}
		refresh, cancel := context.WithCancel(context.Background())
		root.sessionCatalogSeq[id]++
		seq := root.sessionCatalogSeq[id]
		root.sessionCatalogCancels[id] = cancel
		dev := device
		go func() {
			ctx, stop := context.WithTimeout(mobileclient.WithSSHPool(refresh, root.sshPool), sessionCatalogTimeout)
			defer stop()
			catalog, err := mobileclient.ReadDeviceCatalog(ctx, dev, signer, route)
			mygo.RunOnMain(func() {
				if root.sessionCatalogSeq[id] == seq {
					delete(root.sessionCatalogCancels, id)
				}
				if refresh.Err() != nil || root.poolDevice(id) != nil {
					return
				}
				root.applySessionCatalogResult(dev, catalog, err)
				root.refresh()
			})
		}()
	}
}

func (a *mobileApp) applySessionCatalogResult(device savedMobileDevice, catalog mobileclient.DeviceCatalog, err error) {
	root := a.splitRoot()
	id := device.Endpoint.DeviceID
	if err == nil && catalog.Snapshot.DeviceID == id {
		catalog.Snapshot.Operations = nil
		root.sessionCatalogs[id] = catalog
		root.observeNavigationOrder(catalog.Snapshot)
		root.updateArchivedBrowseScope(catalog.Snapshot)
		root.saveBrowseCatalog(device, catalog.Snapshot)
		return
	}
	// Local Tailnet starting or paused is not evidence that the remote device is offline.
	if errors.Is(err, tailnet.ErrTailnetStarting) || errors.Is(err, tailnet.ErrTailnetPaused) {
		return
	}
	// Right after a long background resume, Tailnet ReSTUN / interface recovery may
	// still be settling; avoid stamping a false offline verdict and retry shortly.
	if deviceHasTailnetRoute(device) && !errors.Is(err, tailnet.ErrTailnetPeerOffline) &&
		!root.backgroundResyncAt.IsZero() && time.Since(root.backgroundResyncAt) < backgroundCatalogGrace {
		retryAt := time.Now().Add(backgroundCatalogGrace)
		if root.catalogNextRefresh.IsZero() || retryAt.Before(root.catalogNextRefresh) {
			root.catalogNextRefresh = retryAt
		}
		return
	}
	last := root.sessionCatalogs[id]
	last.RequestedAt = time.Time{}
	last.CheckedAt = time.Now()
	root.sessionCatalogs[id] = last
}

func (a *mobileApp) maintainSessionCatalogs() {
	c := ui.Current()
	root := a.splitRoot()
	if root.preview || root.signer == nil || len(root.savedDevices.Devices) <= root.devicePool.Len() || !ui.Untrack(c.WindowActive().Get) || !mygo.App.IsActive() {
		return
	}
	if !c.Now().Before(root.catalogNextRefresh) {
		root.refreshSessionCatalogs()
	}
	if delay := root.catalogNextRefresh.Sub(c.Now()); delay > 0 {
		cancel := c.After(delay, func() {
			root.bump(root.signals().devicesRev, root.signals().sessionsRev)
		})
		ui.OnCleanup(cancel)
	}
}

func (a *mobileApp) saveBrowseCatalog(device savedMobileDevice, snapshot domain.Snapshot) {
	directory, err := a.deviceDirectory(device)
	if err != nil {
		return
	}
	cached := readCachedCatalog(directory, snapshot.DeviceID)
	if cached.Snapshot.Generation == snapshot.Generation && cached.Snapshot.Sequence > snapshot.Sequence {
		return
	}
	cached.Snapshot = snapshot
	if data, err := json.Marshal(cached); err == nil {
		_ = app.WriteState(filepath.Join(directory, "catalog.json"), data)
	}
}

func (a *mobileApp) selectListScope(scope mobileclient.WorkspaceLocation) {
	a.cancelSessionListOpening()
	a.sessionListNotice = ""
	if !a.workspaceArchiveRequest.busy {
		a.workspaceArchiveRequest.err = ""
	}
	if !a.sessionArchiveRequest.busy {
		a.sessionArchiveRequest.err = ""
	}
	a.filter, a.archive = scope, false
	if a.filter.DeviceID == "" && (a.inlineSearchScope == "device" || a.inlineSearchScope == "workspace") {
		a.inlineSearchScope = ""
	}
}

func (a *mobileApp) updateArchivedBrowseScope(snapshot domain.Snapshot) {
	if a.filter.WorkspaceID == "" || a.filter.DeviceID != snapshot.DeviceID {
		return
	}
	for _, workspace := range snapshot.Workspaces {
		if workspace.Archived && a.filter.Includes(workspace) {
			a.selectListScope(mobileclient.WorkspaceLocation{})
			return
		}
	}
}

func (a *mobileApp) openSessionListTarget(target sessionListTarget) {
	root := a.splitRoot()
	if root.searching {
		root.callUIKit("closeSearch", nil, nil)
	}
	waiting := root.sessionListOpening != nil
	root.cancelSessionListOpening()
	root.sessionListNotice = ""
	ref := target.location
	dev, err := root.acquireDevice(ref.DeviceID, acquireFocus)
	if err != nil {
		root.sessionListNotice = err.Error()
		root.bump(root.signals().sessionsRev, root.signals().toastRev)
		return
	}
	canOpen := dev.model.Connected || root.preview || (!target.pinned && !waiting)
	if target.notification != nil || (target.attention != nil || target.action == "archive" || target.action == workspaceArchiveAction) && !root.preview {
		canOpen = dev.model.Connected && dev.model.ConnectionEpoch != "" && dev.endpoint.DeviceID == ref.DeviceID
	}
	if ref.DeviceID == dev.model.Snapshot.DeviceID && canOpen {
		dev.presentSessionListTarget(target)
		root.bump(root.signals().sessionsRev, root.signals().toastRev)
		return
	}
	if ref.SessionID != "" && target.action == "" && target.notification == nil && target.attention == nil && root.chat == nil {
		// The browse catalog supplies the destination header until the
		// owning device confirms the session and returns its history.
		catalog := root.sessionCatalog(ref.DeviceID)
		for _, session := range catalog.Snapshot.Sessions {
			if session.ID == ref.SessionID && session.WorkspaceID == ref.WorkspaceID {
				target.title = session.Title
				if target.title == "" {
					target.title = "会话"
				}
				for _, workspace := range catalog.Snapshot.Workspaces {
					if workspace.ID == ref.WorkspaceID && workspace.DeviceID == ref.DeviceID {
						target.scope = conversationHeaderScope(workspace.Name, root.deviceLabel(ref.DeviceID, catalog.Address))
						break
					}
				}
				break
			}
		}
	}
	root.setFocusedDevice(dev)
	if target.title != "" {
		root.sessionOpening = &target
		root.awaitSessionListTarget(&target)
		if !root.wide {
			dev.pushConversation(root.home)
		}
	} else {
		root.sessionListNotice = "正在连接所属设备…"
		root.awaitSessionListTarget(&target)
	}
}

func (a *mobileApp) awaitSessionListTarget(target *sessionListTarget) {
	a.sessionListOpening = target
	target.attempt++
	attempt := target.attempt
	a.refresh()
	time.AfterFunc(sessionCatalogTimeout, func() {
		mygo.RunOnMain(func() {
			if a.sessionListOpening == target && target.attempt == attempt {
				a.sessionListOpening = nil
				if a.sessionOpening == target {
					target.problem = "暂时连不上所属设备"
					target.retry = true
				} else {
					a.sessionListNotice = "无法连接所属设备"
				}
				a.refresh()
			}
		})
	})
}

func (a *mobileApp) cancelSessionListOpening() {
	a.cancelAttentionShortcut()
	if a.sessionListOpening != nil {
		a.sessionListOpening, a.sessionListNotice = nil, ""
	}
	if a.sessionOpening != nil {
		a.sessionOpening = nil
		if a.chat != nil {
			a.chat.Close()
		}
	}
}

func (a *mobileApp) completeSessionListOpening() {
	target := a.sessionListOpening
	if target == nil || !a.model.Connected || a.model.Snapshot.DeviceID != target.location.DeviceID ||
		a.endpoint.DeviceID != target.location.DeviceID || (target.notification != nil || target.attention != nil || target.action == workspaceArchiveAction) && a.model.ConnectionEpoch == "" {
		return
	}
	a.sessionListOpening, a.sessionListNotice = nil, ""
	inConversation := a.sessionOpening == target
	if inConversation {
		a.sessionLoadingTarget = target.location.SessionID
		a.sessionOpening = nil
	}
	a.presentSessionListTarget(*target)
	if inConversation && a.sessionListNotice != "" {
		target.problem = a.sessionListNotice
		a.sessionLoadingTarget = ""
		a.sessionOpening, a.sessionListNotice = target, ""
	}
}

func (a *mobileApp) presentSessionListTarget(target sessionListTarget) {
	ref := target.location
	if target.pinned && !a.isSessionPinned(ref) {
		if target.title != "" {
			a.sessionListNotice = "会话已取消置顶"
		}
		return
	}
	workspace := a.workspace(ref.WorkspaceID)
	if workspace.ID == "" || workspace.DeviceID != ref.DeviceID || (workspace.Archived && !target.archived && target.notification == nil) {
		a.sessionListNotice = "工作区已归档或移除"
		return
	}
	if ref.SessionID == "" {
		parent := a.home
		if a.wide && a.detail != nil {
			parent = a.detail
		}
		switch target.action {
		case workspaceTerminalAction:
			a.openRemoteTerminalInDir(parent, workspacePrimaryFolder(workspace))
		case workspaceSettingsAction:
			a.openWorkspace(parent, workspace)
		case workspaceImportAction:
			a.openConversationImport(parent, workspace)
		case workspaceArchiveAction:
			if a.canChangeWorkspaceArchive(workspace) {
				a.confirmWorkspaceArchive(a.home, &a.workspaceArchiveRequest, workspace, nil)
			} else {
				a.sessionListNotice = "需要连接并更新执行服务"
			}
		default:
			a.model.WorkspaceID = workspace.ID
			a.presentDraft(a.home, false)
		}
		return
	}
	session := a.sessionByID(ref.SessionID)
	if session.ID == "" || session.WorkspaceID != workspace.ID ||
		(session.Context.DeviceID != "" && session.Context.DeviceID != ref.DeviceID) ||
		target.notification == nil && (session.Archived || workspace.Archived) != target.archived {
		a.sessionListNotice = "会话已改变或移除"
		return
	}
	if target.notification != nil {
		a.presentNotificationTarget(*target.notification, session, session.Archived || workspace.Archived)
		return
	}
	if target.attention != nil {
		if notice := a.openAttentionTarget(a.home, *target.attention); notice != "" {
			a.sessionListNotice = notice
		}
		return
	}
	switch target.action {
	case "manage":
		a.openSessionActions(a.home, session.ID)
		return
	case "archive":
		if a.canChangeSessionArchive(session) {
			a.confirmSessionArchive(a.home, &a.sessionArchiveRequest, session)
		}
		return
	}
	a.openSession(session.ID)
}
