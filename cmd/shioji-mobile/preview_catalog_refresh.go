//go:build ios || android

package main

import (
	"time"

	"github.com/egoist/mygo"

	"shioji/internal/domain"
)

func (a *mobileApp) seedSessionCatalogRefresh(device string) {
	a.sessionGroupings.Global = groupByWorkspace
	catalog := a.sessionCatalogs[device]
	cached := catalog.Snapshot
	cached.Workspaces = append(cached.Workspaces, domain.Workspace{ID: "old-workspace", DeviceID: device, Name: "旧工作区"})
	cached.Sessions = append(cached.Sessions,
		domain.Session{ID: "old-session", WorkspaceID: "house", Title: "旧会话", Status: domain.ExecutionCompleted},
		domain.Session{ID: "old-workspace-session", WorkspaceID: "old-workspace", Title: "旧工作区的会话", Status: domain.ExecutionCompleted},
	)
	catalog.Snapshot = cached
	catalog.RequestedAt = time.Time{}
	a.sessionCatalogs[device] = catalog
	time.AfterFunc(6*time.Second, func() {
		mygo.RunOnMain(func() {
			fresh := cached
			fresh.Workspaces = []domain.Workspace{cached.Workspaces[0], {ID: "new-workspace", DeviceID: device, Name: "新工作区"}}
			fresh.Sessions = []domain.Session{
				cached.Sessions[0],
				{ID: "new-session", WorkspaceID: "house", Title: "新会话", Status: domain.ExecutionCompleted},
				{ID: "new-workspace-session", WorkspaceID: "new-workspace", Title: "新工作区的会话", Status: domain.ExecutionCompleted},
			}
			catalog.Snapshot = fresh
			catalog.RequestedAt = time.Now()
			a.sessionCatalogs[device] = catalog
			a.observeNavigationOrder(fresh)
			a.refresh()
		})
	})
}

// Exercise simultaneous insert, removal and movement, then an in-place rename.
func (a *mobileApp) seedSessionListMotion(device string) {
	catalog := a.sessionCatalogs[device]
	catalog.RequestedAt = time.Time{}
	catalog.Snapshot.Sessions = []domain.Session{
		{ID: "history", WorkspaceID: "house", Title: "检查归档记录", Status: domain.ExecutionCompleted, HarnessID: "codex"},
		{ID: "stable", WorkspaceID: "house", Title: "家庭设备巡检", Status: domain.ExecutionCompleted, HarnessID: "codex"},
		{ID: "settings", WorkspaceID: "house", Title: "整理工作区偏好", Status: domain.ExecutionCompleted, HarnessID: "codex"},
	}
	a.sessionCatalogs[device] = catalog
	time.AfterFunc(4*time.Second, func() {
		mygo.RunOnMain(func() {
			catalog.RequestedAt = time.Now()
			catalog.Snapshot.SessionInputTimes = map[string]time.Time{"settings": catalog.RequestedAt}
			catalog.Snapshot.Sessions = []domain.Session{
				catalog.Snapshot.Sessions[1],
				{ID: "settings", WorkspaceID: "house", Title: "同步工作区设置", Status: domain.ExecutionRunning, HarnessID: "codex"},
				{ID: "search", WorkspaceID: "house", Title: "改进文件搜索", Status: domain.ExecutionIdle, HarnessID: "codex"},
			}
			a.sessionCatalogs[device] = catalog
			a.refresh()
		})
	})
	time.AfterFunc(6*time.Second, func() {
		mygo.RunOnMain(func() {
			catalog.Snapshot.Sessions[0].Title = "核对 Mac mini 连接"
			catalog.Snapshot.Sessions[0].Status = domain.ExecutionFailed
			a.sessionCatalogs[device] = catalog
			a.refresh()
		})
	})
}
