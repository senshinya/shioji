package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/protocol"
)

type mobileMigrationTarget struct {
	deviceID      string
	deviceName    string
	workspaceID   string
	workspaceName string
	sameDevice    bool
	connected     bool
}

type mobileMigrationState struct {
	session       domain.Session
	sourceWS      domain.Workspace
	sourceDevice  string
	targets       []mobileMigrationTarget
	selectedIndex int
	req           mobileRequest
	doneNotice    string
}

func (a *mobileApp) buildMigrationState(sid string) *mobileMigrationState {
	s := a.sessionByID(sid)
	srcWS := a.workspace(s.WorkspaceID)
	srcDevID := a.model.Snapshot.DeviceID
	st := &mobileMigrationState{
		session:       s,
		sourceWS:      srcWS,
		sourceDevice:  a.deviceName(),
		selectedIndex: -1,
	}
	for _, cat := range a.browseCatalogs() {
		devID := cat.Snapshot.DeviceID
		devName := mobileDeviceName(cat.Name, cat.Address)
		for _, ws := range cat.Snapshot.Workspaces {
			if ws.Archived || ws.ID == "" {
				continue
			}
			if devID == srcDevID && ws.ID == s.WorkspaceID {
				continue
			}
			dev := a.poolDeviceByID(devID)
			st.targets = append(st.targets, mobileMigrationTarget{
				deviceID:      devID,
				deviceName:    devName,
				workspaceID:   ws.ID,
				workspaceName: ws.Name,
				sameDevice:    devID == srcDevID,
				connected:     a.preview || (dev != nil && dev.model.Connected),
			})
		}
	}
	// Sort same-device targets first.
	slices.SortStableFunc(st.targets, func(x, y mobileMigrationTarget) int {
		if x.sameDevice != y.sameDevice {
			if x.sameDevice {
				return -1
			}
			return 1
		}
		return strings.Compare(x.workspaceName, y.workspaceName)
	})
	if len(st.targets) > 0 {
		st.selectedIndex = 0
	}
	return st
}

func (a *mobileApp) openSessionMigration(parent *mygo.Window, sid string) {
	st := a.buildMigrationState(sid)
	var w *mygo.Window
	submit := func() {
		if st.req.busy || st.selectedIndex < 0 || st.selectedIndex >= len(st.targets) {
			return
		}
		target := st.targets[st.selectedIndex]
		if st.session.Status.Active() {
			st.req.err = "请等待当前会话空闲后再迁移"
			w.Invalidate()
			return
		}
		if a.preview {
			st.doneNotice = fmt.Sprintf("已将「%s」迁移至 %s（%s）", st.session.Title, target.workspaceName, target.deviceName)
			w.Invalidate()
			return
		}
		if target.sameDevice {
			input := protocol.SessionMigrateRequest{
				SessionID:         st.session.ID,
				TargetWorkspaceID: target.workspaceID,
				ExpectedRevision:  st.session.Revision,
			}
			a.pageJob(w, &st.req, "session.migrate", input, decodePage(func(updated domain.Session) error {
				if updated.ID != st.session.ID {
					return errors.New("迁移回执不属于当前会话")
				}
				a.applySessionArchiveResult(updated)
				w.Pop()
				return nil
			}))
			return
		}
		// Cross-device handoff: export portable bundle from source, then import on target device.
		targetDev := a.poolDeviceByID(target.deviceID)
		if targetDev == nil || targetDev.controller == nil || !targetDev.model.Connected {
			st.req.err = "目标设备未连接，请先连接后再跨设备迁移"
			w.Invalidate()
			return
		}
		a.pageJob(w, &st.req, "session.export", protocol.SessionExportRequest{SessionID: st.session.ID}, decodePage(func(bundle protocol.SessionHandoffBundle) error {
			if savedSrc := strings.TrimSpace(a.splitRoot().savedDevice(a.endpoint.DeviceID).Name); savedSrc != "" {
				bundle.SourceDeviceName = savedSrc
			} else if strings.TrimSpace(bundle.SourceDeviceName) == "" && st.sourceDevice != "" && st.sourceDevice != "Mac" {
				bundle.SourceDeviceName = st.sourceDevice
			}
			targetDevName := strings.TrimSpace(a.splitRoot().savedDevice(target.deviceID).Name)
			st.req.busy = true
			if !targetDev.controller.Do(app.Job{
				Method: "session.import",
				Input: protocol.SessionImportRequest{
					TargetWorkspaceID: target.workspaceID,
					TargetDeviceName:  targetDevName,
					Bundle:            bundle,
				},
				ConnectionEpoch: targetDev.model.ConnectionEpoch,
				Apply: func(_ *app.Model, _ json.RawMessage, err error) {
					st.req.busy = false
					if err != nil {
						st.req.err = err.Error()
						w.Invalidate()
						return
					}
					st.doneNotice = fmt.Sprintf("已导出并导入至 %s · %s", target.deviceName, target.workspaceName)
					w.Invalidate()
				},
			}) {
				st.req.busy = false
				return errors.New("目标设备请求繁忙，请稍后重试")
			}
			return nil
		}))
	}
	w = a.page("迁移会话", func(c *ui.Context) {
		a.mobileSessionMigrationView(c, st, submit)
	})
	a.pushWithCommit(parent, w, "确认迁移", submit)
}

func (a *mobileApp) poolDeviceByID(deviceID string) *mobileApp {
	for _, dev := range a.splitRoot().allPoolDevices() {
		if dev != nil && (dev.model.Snapshot.DeviceID == deviceID || dev.endpoint.DeviceID == deviceID) {
			return dev
		}
	}
	return nil
}

func (a *mobileApp) mobileSessionMigrationView(c *ui.Context, st *mobileMigrationState, onSubmit func()) {
	p := palette(c)
	ui.Column(c.Key("mobile-session-migration")).Fill().Background(p.canvas).Children(func() {
		mobilePageBody(c, func() {
			// Source session card
			title := strings.TrimSpace(st.session.Title)
			if title == "" {
				title = "未命名会话"
			}
			ui.Column(c.Key("mig-source")).FillWidth().Padding(12, 14).Radius(cardRadius).
				Background(p.panel).Border(1, p.line).Gap(4).Children(func() {
				oneLine(c, "当前会话", captionTextSize, p.secondary)
				oneLine(c, title, 15.5, p.ink).FontWeight(600)
				oneLine(c, fmt.Sprintf("%s · %s", st.sourceWS.Name, st.sourceDevice), 13, p.secondary)
			})

			if st.session.Status.Active() {
				label(c.Key("mig-busy-warn"), "会话正在执行中，请等待空闲后再迁移。", 13, p.warning).Padding(8, 2, 0, 2)
			}

			var sameDev, crossDev []int
			for i, t := range st.targets {
				if t.sameDevice {
					sameDev = append(sameDev, i)
				} else {
					crossDev = append(crossDev, i)
				}
			}

			renderGroup := func(heading, badge string, indices []int) {
				if len(indices) == 0 {
					return
				}
				mobileGroupHeading(c, heading)
				ui.Column(c.Key("mig-group:" + heading)).FillWidth().Gap(8).Children(func() {
					for _, idx := range indices {
						idx := idx
						t := st.targets[idx]
						selected := st.selectedIndex == idx
						bg := p.panel
						borderCol := p.line
						if selected {
							bg = p.selected
							borderCol = p.ink.Alpha(0.35)
						}
						mobileButton(c.Key(fmt.Sprintf("mig-t-%d", idx)), t.workspaceName+" "+t.deviceName, func() {
							st.selectedIndex = idx
						}).FillWidth().Padding(12, 14).Radius(cardRadius).Background(bg).Border(1, borderCol).
							Gap(10).AlignItems(ui.Center).Disabled(!t.connected || st.req.busy).Children(func() {
							ui.Icon(c, folderSymbol).Size(17, 17).TextColor(p.secondary).PassThrough()
							ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
								oneLine(c, t.workspaceName, 15, p.ink).FontWeight(500).PassThrough()
								sub := t.deviceName + " · " + badge
								if !t.connected {
									sub = t.deviceName + " · 未连接"
								}
								oneLine(c, sub, captionTextSize, p.secondary).PassThrough()
							})
							if selected {
								ui.Icon(c, checkSymbol).Size(16, 16).TextColor(p.ink).PassThrough()
							}
						})
					}
				})
			}

			renderGroup("当前设备（原地迁移）", "保留原会话 ID 与历史", sameDev)
			renderGroup("其他设备（跨设备迁移）", "导出并导入便携副本", crossDev)

			if len(st.targets) == 0 {
				mobileMessage(c, "暂无可迁入的其他工作区")
			}

			if st.selectedIndex >= 0 && st.selectedIndex < len(st.targets) {
				t := st.targets[st.selectedIndex]
				note := "原地迁移会保留会话历史与名称，后续轮次将在新工作区目录启动。"
				if !t.sameDevice {
					note = "跨设备迁移会将只读历史副本导入目标工作区，原设备会话保持完整。"
				}
				label(c.Key("mig-note"), note, captionTextSize, p.secondary).Padding(10, 2, 4, 2)
			}

			st.req.status(c)
			if st.doneNotice != "" {
				label(c.Key("mig-done"), st.doneNotice, 13, p.ink).Padding(6, 2)
			}
		})

		// Fixed bottom primary action bar
		canConfirm := !st.req.busy && !st.session.Status.Active() &&
			st.selectedIndex >= 0 && st.selectedIndex < len(st.targets) && st.targets[st.selectedIndex].connected
		ui.Column(c.Key("mig-footer")).FillWidth().Padding(10, pageInset, 22, pageInset).
			Background(p.canvas).BorderWidth(1, 0, 0, 0).BorderColor(p.line).Shrink(0).Children(func() {
			primaryAction(c.Key("mig-confirm"), "确认迁移", onSubmit).Disabled(!canConfirm)
		})
	})
}

func (a *mobileApp) canMigrateSession(s domain.Session) bool {
	if s.ID == "" || s.Archived || s.Status.Active() {
		return false
	}
	if a.preview {
		return true
	}
	return a.model.Connected && a.model.WorkerMinor >= protocol.SessionMigrationMinor
}

// unused import guard for mobileclient if needed
var _ = mobileclient.WorkspaceLocation{}
