//go:build ios || android

package main

import (
	"fmt"
	"slices"

	"shioji/internal/app"
	"shioji/internal/mobileclient"
)

func (a *mobileApp) openParallelSession(ref app.SessionLocation) error {
	root := a.splitRoot()
	if !root.wide || root.detail == nil {
		return fmt.Errorf("展开会话区后再并排查看")
	}
	snapshot := root.sessionCatalog(ref.DeviceID).Snapshot
	scope := mobileclient.WorkspaceLocation{DeviceID: ref.DeviceID, WorkspaceID: ref.WorkspaceID}
	if !slices.ContainsFunc(mobileclient.BrowseSessionCatalog(snapshot, scope, false), func(entry mobileclient.SessionCatalogEntry) bool {
		return entry.Session.ID == ref.SessionID
	}) {
		return fmt.Errorf("所属设备的会话已变化，请重新选择")
	}
	left := root.focusDevice()
	if ref.DeviceID == left.model.Snapshot.DeviceID {
		if ref.SessionID == left.model.SessionID {
			return fmt.Errorf("该会话已在左栏显示")
		}
		if err := root.closeParallelDevice(); err != nil {
			return err
		}
		left.openParallel(ref.SessionID)
		return nil
	}

	if pane := root.parallelDevice; pane != nil && pane.endpoint.DeviceID == ref.DeviceID {
		pane.selectSession(ref.SessionID)
		return nil
	}
	dev, err := root.acquireDevice(ref.DeviceID, acquireParallel)
	if err != nil {
		return err
	}
	if root.parallelDevice != nil && root.parallelDevice != dev {
		if err := root.closeParallelDevice(); err != nil {
			return err
		}
	}
	left.setParallel("")
	root.parallelDevice = dev
	dev.model.WorkspaceID = ref.WorkspaceID
	dev.selectSession(ref.SessionID)
	root.syncPadSidebarForDetail()
	root.refresh()
	return nil
}

func (a *mobileApp) closeParallelDevice() error {
	root := a.splitRoot()
	pane := root.parallelDevice
	if pane == nil {
		return nil
	}
	if editor := pane.parallelEditor; editor != nil && editor.Doc != nil && !editor.Doc.Composing() {
		editor.Publish(pane.model, editor.target.key)
	}
	if err := pane.flushDrafts(); err != nil {
		return fmt.Errorf("右侧会话的草稿尚未保存，请重试保存后再关闭")
	}
	pane.suspendParallelFind()
	pane.replaceReview(nil)
	root.parallelDevice = nil
	root.syncPadSidebarForDetail()
	root.enforceConnectionLimit()
	return nil
}
