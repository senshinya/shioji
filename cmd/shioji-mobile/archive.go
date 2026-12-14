//go:build ios || android

package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/mobileclient"
)

const archivedSessionSearch = "搜索标题或工作区"

func (a *mobileApp) openArchive(parent *mygo.Window) {
	a.openArchivePage(parent, false)
}

func (a *mobileApp) openArchivePage(parent *mygo.Window, revealRetention bool) {
	if a.wide && parent == a.home && a.detail != nil {
		parent = a.detail
	}
	a.archivePage(parent, mobileclient.WorkspaceLocation{}, "已归档", "会话", revealRetention)
	a.refreshSessionCatalogs()
}

func (a *mobileApp) archivePage(parent *mygo.Window, scope mobileclient.WorkspaceLocation, title, tab string, revealRetention bool) {
	queries := map[string]*ui.Signal[string]{
		"会话":  ui.NewSignal(""),
		"工作区": ui.NewSignal(""),
	}
	tabSig := ui.NewSignal(tab)
	var req mobileRequest
	var w *mygo.Window
	var menu mobileContextMenu
	var opening *mobileclient.ArchivedConversation
	var deadline time.Time
	var retentionRevealed bool
	localRev := ui.NewSignal(uint64(0))
	bumpLocal := func() { localRev.Set(localRev.Peek() + 1) }
	open := func(row mobileclient.ArchivedConversation) {
		if opening != nil {
			return
		}
		if a.preview {
			a.focusDevice().openArchivedConversation(w, row, &req)
			return
		}
		dev, err := a.acquireDevice(row.Device.ID, acquireFocus)
		if err != nil {
			req.err = err.Error()
			req.bump()
			bumpLocal()
			return
		}
		a.setFocusedDevice(dev)
		if dev.model.Connected && dev.model.ConnectionEpoch != "" && dev.model.Snapshot.DeviceID == row.Device.ID && dev.endpoint.DeviceID == row.Device.ID {
			dev.openArchivedConversation(w, row, &req)
			return
		}
		opening, deadline, req.err = &row, time.Now().Add(sessionCatalogTimeout), ""
		req.bump()
		bumpLocal()
	}
	w = a.page(title, func() {
		c := ui.Current()
		sig := a.signals()
		p := mobilePalette
		var lastFrame contextMenuFrame
		isBusy := func() bool {
			localRev.Get()
			req.signal().Get()
			sig.archiveRev.Get()
			deletion := a.archiveDeletion
			return req.busy || opening != nil || deletion != nil && deletion.running
		}
		scroll := mobilePageBody(func() {
			if scope.WorkspaceID == "" {
				tabs := func() {
					mobileSegments([]mobileSegment{{title: "会话"}, {title: "工作区"}}, tabSig.Get, func(title string) { tabSig.Set(title) })
				}
				ui.Show(func() bool { sig.padLayoutRev.Get(); return a.landscapePad() }, func() { mobileContent(180).Children(tabs) }, tabs)
			}
			ui.Dynamic(func() {
				curTab := tabSig.Get()
				querySig := queries[curTab]
				placeholder := archivedSessionSearch
				if scope.WorkspaceID == "" && curTab == "工作区" {
					placeholder = "搜索归档工作区"
				}
				mobileSearchField(ui.Row().Key("archive-search:"+curTab).Style(style.Margin(5, 0, 2)), querySig, placeholder, placeholder, func() {
					ui.Show(func() bool { return querySig.Get() != "" }, func() {
						iconButton("清除归档搜索", closeSymbol, 13, func() { querySig.Set("") }).
							KeepFocus().Style(style.Margin(0, -9, 0, 0))
					})
				})
			})
			ui.Dynamic(func() {
				localRev.Get()
				req.signal().Get()
				sig.archiveRev.Get()
				sig.sessionsRev.Get()
				sig.devicesRev.Get()
				curTab := tabSig.Get()
				query := queries[curTab].Get()
				if opening != nil {
					dev := a.poolDevice(opening.Device.ID)
					switch {
					case dev != nil && dev.model.Connected && dev.model.ConnectionEpoch != "" && dev.model.Snapshot.DeviceID == opening.Device.ID && dev.endpoint.DeviceID == opening.Device.ID:
						row := *opening
						opening = nil
						mygo.RunOnMain(func() {
							a.setFocusedDevice(dev)
							dev.openArchivedConversation(w, row, &req)
						})
					case !c.Now().Before(deadline):
						opening, req.err = nil, "无法连接归档所属的设备"
						req.bump()
					default:
						cancel := c.After(deadline.Sub(c.Now()), bumpLocal)
						ui.OnCleanup(cancel)
					}
				}
				catalogs := a.browseCatalogs()
				rows := mobileclient.CollectArchive(catalogs, scope)
				deletion := a.archiveDeletion
				busy := req.busy || opening != nil || deletion != nil && deletion.running
				frame := contextMenuFrame{zoom: c.Zoom()}
				defer func() { lastFrame = frame }()

				if scope.WorkspaceID != "" {
					if len(rows.Workspaces) == 0 {
						mobileMessage("此工作区已离开归档")
						a.archiveDeletionStatus(deletion)
						return
					}
					row := rows.Workspaces[0]
					ui.Row().Key("workspace-context").Style(style.MinHeight(mobileTapSize()), style.Align(style.Center)).Children(func() {
						oneLine(mobileDeviceName(row.Device.Name, row.Device.Address)+" · 已归档", captionTextSize, p.secondary).Style(style.Grow(1), style.MinWidth(0))
						action("恢复工作区", func() { a.restoreArchiveWorkspace(w, &req, row) }).Disabled(busy || !a.canUseArchiveDevice(row.Device, 5))
						action("彻底删除工作区", func() {
							a.confirmArchiveDeletion(w, []mobileArchiveTarget{archiveWorkspaceTarget(row)}, false, "")
						}).Disabled(busy || !a.canUseArchiveDevice(row.Device, 40))
					})
				}

				workspaceList := scope.WorkspaceID == "" && curTab == "工作区"
				hits := rows.Match(query)
				kind := "会话"
				filtered, total := len(hits.Sessions), len(rows.Sessions)
				if workspaceList {
					kind = "工作区"
					filtered, total = len(hits.Workspaces), len(rows.Workspaces)
				}
				ui.Row().Key("archive-heading").Style(style.MinHeight(mobileTapSize()), style.Align(style.Center), style.Gap(8)).Children(func() {
					countText := fmt.Sprintf("%d 个%s", filtered, kind)
					if query != "" && filtered != total {
						countText = fmt.Sprintf("筛选 %d / 共 %d 个%s", filtered, total, kind)
					}
					oneLine(countText, captionTextSize, p.secondary).Key("archive-count").
						Style(style.FontFeatures("tnum"), style.Grow(1))
					if deletion != nil && deletion.running {
						status := "删除中"
						if deletion.batch {
							status = fmt.Sprintf("删除中 %d/%d", deletion.next, len(deletion.targets))
						}
						oneLine(status, captionTextSize, p.secondary).Key("archive-deleting").
							Style(style.FontFeatures("tnum"), style.Padding(0, 3, 0, 3), style.MaxWidth(style.Percent(60)), style.NoShrink(true)).Role(ui.RoleStatus)
						return
					}
					deleteTitle := "删除全部"
					if query != "" && filtered != total {
						deleteTitle = fmt.Sprintf("删除全部 (%d)", total)
					}
					action(deleteTitle, func() {
						var targets []mobileArchiveTarget
						if workspaceList {
							for _, row := range rows.Workspaces {
								targets = append(targets, archiveWorkspaceTarget(row))
							}
						} else {
							for _, row := range rows.Sessions {
								targets = append(targets, archiveSessionTarget(row))
							}
						}
						scopeName := ""
						if scope.WorkspaceID != "" {
							scopeName = title
						}
						a.confirmArchiveDeletion(w, targets, true, scopeName)
					}).Key("archive-delete-all").Label("删除全部").Style(style.Padding(0, 3, 0, 3)).Disabled(total == 0 || busy)
				})
				a.archiveDeletionStatus(deletion)
				if opening != nil {
					mobileMessage("正在打开 " + mobileDeviceName(opening.Device.Name, opening.Device.Address) + " 的会话…")
				}
				if workspaceList {
					for _, row := range hits.Workspaces {
						row := row
						key := "workspace:" + row.Device.ID + ":" + row.ID
						var restore, remove func()
						if !busy && a.canUseArchiveDevice(row.Device, 5) {
							restore = func() { a.restoreArchiveWorkspace(w, &req, row) }
						}
						if !busy && a.canUseArchiveDevice(row.Device, 40) {
							remove = func() { a.confirmArchiveDeletion(w, []mobileArchiveTarget{archiveWorkspaceTarget(row)}, false, "") }
						}
						a.archiveRow(&frame, key, row.Name, fmt.Sprintf("%s · %d 个会话", mobileDeviceName(row.Device.Name, row.Device.Address), row.Count),
							"恢复工作区", folderSymbol, contextMenuTarget{}, func() {
								a.archivePage(w, mobileclient.WorkspaceLocation{DeviceID: row.Device.ID, WorkspaceID: row.ID}, row.Name, "会话", false)
							}, restore, remove)
					}
				} else {
					for _, row := range hits.Sessions {
						row := row
						s := row.Session
						key := "session:" + row.Device.ID + ":" + row.Workspace.ID + ":" + s.ID
						subtitle := row.Workspace.Name + " · 只读"
						if len(catalogs) > 1 {
							subtitle = row.Workspace.Name + " · " + mobileDeviceName(row.Device.Name, row.Device.Address) + " · 只读"
						}
						var restore, remove func()
						if !busy && s.Archived && !row.Workspace.Archived && a.canUseArchiveDevice(row.Device, 5) {
							restore = func() { a.restoreArchiveSession(w, &req, row) }
						}
						if !busy && a.canUseArchiveDevice(row.Device, 40) {
							remove = func() { a.confirmArchiveDeletion(w, []mobileArchiveTarget{archiveSessionTarget(row)}, false, "") }
						}
						target := contextMenuTarget{session: s, location: app.SessionLocation{
							DeviceID: row.Device.ID, WorkspaceID: row.Workspace.ID, SessionID: s.ID,
						}}
						a.archiveRow(&frame, key, s.Title, subtitle, "恢复会话", filesSymbol, target,
							func() { open(row) }, restore, remove)
					}
				}
				if filtered == 0 {
					message := "没有归档" + kind
					if total != 0 {
						message = "没有匹配的归档内容"
					}
					mobileMessage(message)
				}
				if scope.WorkspaceID == "" {
					var found bool
					policy := ui.Column().Key("archive-retention").Style(style.Width(style.Fill)).Children(func() {
						found = a.archiveRetention(w, &req, busy, catalogs)
						if revealRetention && !found {
							mobileGroupHeading("归档保留期")
							mobileMessage("连接支持归档管理的执行设备后可设置保留期。")
						}
					})
					if revealRetention && (!retentionRevealed || found) {
						policy.ScrollIntoView(ui.ScrollIntoViewOptions{Align: style.Start})
						retentionRevealed = true
						revealRetention = !found
					}
				}
				req.status()
			})
		}).DrawOver(func(_ *ui.Painter, viewport ui.Rect) { menu.publish(a, w, lastFrame, viewport) })
		mobilePullToRefresh(scroll, isBusy, func() {
			a.refreshSessionCatalogs()
			a.refresh()
		})
	})
	menu.listen(a, w)
	if a.archivePages == nil {
		a.archivePages = make(map[uintptr]*mygo.Window)
	}
	handle := w.NativeHandle()
	a.archivePages[handle] = w
	w.OnClosed(func() { delete(a.archivePages, handle) })
	a.pushNative(parent, w)
}

func (a *mobileApp) openArchivedConversation(w *mygo.Window, row mobileclient.ArchivedConversation, req *mobileRequest) {
	if !a.pageCurrent(w) {
		return
	}
	s, workspace := a.sessionByID(row.Session.ID), a.workspace(row.Workspace.ID)
	if workspace.ID == "" || workspace.DeviceID != row.Device.ID || s.ID == "" || s.WorkspaceID != workspace.ID ||
		s.Context.DeviceID != "" && s.Context.DeviceID != row.Device.ID || s.ThreadID != row.Session.ThreadID ||
		!workspace.Archived && !s.Archived {
		req.err = "归档会话已变化，请重新选择"
		req.bump()
		return
	}
	a.openSessionFrom(w, s.ID)
}

func (a *mobileApp) archiveRow(frame *contextMenuFrame, key, title, subtitle, restoreTitle string, icon *ui.SVG,
	target contextMenuTarget, open, restore, remove func()) {
	p := mobilePalette
	target.open = open
	if restore != nil {
		target.commands = append(target.commands, contextMenuCommand{ID: "restore", Title: restoreTitle, Symbol: "arrow.uturn.backward", run: restore})
	}
	if remove != nil {
		target.commands = append(target.commands, contextMenuCommand{ID: "delete", Title: "彻底删除", Symbol: "trash", Destructive: true, run: remove})
	}
	hint := "长按显示归档操作"
	if target.session.ID != "" {
		hint = "长按预览会话"
	}
	if len(target.commands) == 0 {
		row := mobileDetailRow(title, subtitle, title, icon, open, nil).Key(key).Style(style.Width(style.Fill), style.MinWidth(0)).Value(subtitle)
		frame.add(row.Description(hint), key, target)
		return
	}
	container := rowDivider(ui.Row().Key(key).Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(4)), p.line)
	container.Children(func() {
		btn := mobileButton(title, open).Key("open").Style(style.Grow(1), style.MinWidth(0), style.Padding(8, 3), style.Gap(10), style.Align(style.Center)).
			Value(subtitle).Description(hint)
		btn.Children(func() {
			if icon != nil {
				ui.Icon(icon).Style(style.Width(17), style.Height(17), style.NoShrink(true), style.TextColor(p.secondary)).PassThrough(true)
			}
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).PassThrough(true).Children(func() {
				oneLine(title, controlTextSize, p.ink).PassThrough(true)
				if subtitle != "" {
					oneLine(subtitle, captionTextSize, p.secondary).PassThrough(true)
				}
			})
		})
		frame.add(btn, key, target)
		menuBtn := iconButton(title+" 操作", moreSymbol, 16, nil).Key("menu").
			Style(style.Width(mobileTapSize()), style.Height(mobileTapSize()), style.NoShrink(true)).Menu(func(m *ui.Menu) {
			if restore != nil {
				m.Item(restoreTitle).OnClick(restore)
			}
			if remove != nil {
				m.Item("彻底删除").OnClick(remove)
			}
		})
		frame.exclude(menuBtn)
	})
}
