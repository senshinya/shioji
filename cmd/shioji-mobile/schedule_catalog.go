//go:build ios || android

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/protocol"
)

const mobileScheduleListRefresh = 10 * time.Second

type mobileScheduleSource struct {
	device          savedMobileDevice
	data            mobileclient.DeviceSchedules
	cached          []byte
	online, reading bool
	err             string
}

func (a *mobileApp) scheduleSource(device savedMobileDevice) *mobileScheduleSource {
	id := device.Endpoint.DeviceID
	source := &mobileScheduleSource{device: device, data: mobileclient.DeviceSchedules{DeviceID: id, Address: device.Endpoint.Address}}
	if dir, err := a.deviceDirectory(device); err == nil {
		if raw, err := os.ReadFile(filepath.Join(dir, "schedule-catalog.json")); err == nil {
			var cached mobileclient.DeviceSchedules
			if json.Unmarshal(raw, &cached) == nil && cached.DeviceID == id {
				source.data, source.cached = cached, raw
			}
		}
	}
	return source
}

func (a *mobileApp) cacheSchedules(source *mobileScheduleSource) {
	dir, err := a.deviceDirectory(source.device)
	if err != nil {
		return
	}
	data := source.data
	data.Tasks = slices.Clone(data.Tasks)
	for i, task := range data.Tasks {
		if task.Latest != nil {
			latest := *task.Latest
			latest.Error = ""
			data.Tasks[i].Latest = &latest
		}
	}
	if raw, err := json.Marshal(data); err == nil && !bytes.Equal(raw, source.cached) {
		if app.WriteState(filepath.Join(dir, "schedule-catalog.json"), raw) == nil {
			source.cached = raw
		}
	}
}

type mobileScheduleSelection struct {
	workspace mobileclient.WorkspaceLocation
	upgrade   bool
	deadline  time.Time
}

func (a *mobileApp) openSchedules(parent *mygo.Window, deviceID string) *mygo.Window {
	var sources []*mobileScheduleSource
	var w *mygo.Window
	var cancel context.CancelFunc
	var opening *mobileScheduleSelection
	var nextRefresh time.Time
	var notice string
	var readProblem string
	var scope mobileclient.WorkspaceLocation
	var status mobileclient.ScheduleStatus
	var inspected [2]string
	var inspector *mobileScheduleDetailView
	revSig := ui.NewSignal(uint64(0))
	bump := func() { revSig.Set(revSig.Peek() + 1) }
	canBrowse := func() bool {
		return opening == nil && (inspector == nil || !inspector.busy())
	}
	closeInspector := func() {
		inspected, inspector = [2]string{}, nil
		bump()
	}
	if a.preview {
		task := a.previewSchedule().Schedule
		task.Text = ""
		sources = []*mobileScheduleSource{{online: true, data: mobileclient.DeviceSchedules{
			DeviceID: task.DeviceID, Address: a.deviceName(), Minor: protocol.ScheduleMinor,
			Workspaces: a.model.Snapshot.Workspaces, Tasks: []domain.Schedule{task},
		}}}
	} else {
		for _, device := range a.savedDevices.Devices {
			if id := device.Endpoint.DeviceID; id != "" && (deviceID == "" || deviceID == id) {
				sources = append(sources, a.scheduleSource(device))
			}
		}
	}
	read := func() {
		if a.preview || len(sources) == 0 {
			bump()
			return
		}
		if cancel != nil {
			cancel()
		}
		nextRefresh = time.Now().Add(mobileScheduleListRefresh)
		signer, err := a.identity()
		if err != nil {
			readProblem = "无法读取设备连接身份"
			bump()
			return
		}
		readProblem = ""
		ctx, stop := context.WithCancel(context.Background())
		cancel = stop
		dial := a.routeDial()
		pool := a.splitRoot().sshPool
		for _, source := range sources {
			source.reading = true
			var active mobileclient.Endpoint
			if live := a.poolDevice(source.device.Endpoint.DeviceID); live != nil {
				active = live.activeEndpoint()
			}
			go func() {
				call, done := context.WithTimeout(mobileclient.WithSSHPool(ctx, pool), 15*time.Second)
				defer done()
				data, err := mobileclient.ReadDeviceSchedules(call, source.device, active, signer, dial)
				mygo.RunOnMain(func() {
					if ctx.Err() != nil || !a.pageCurrent(w) {
						return
					}
					source.reading, source.online = false, err == nil
					if err == nil {
						source.data, source.err = data, ""
						if data.Minor >= protocol.ScheduleMinor {
							a.cacheSchedules(source)
						}
						if scope.DeviceID == data.DeviceID && !slices.ContainsFunc(data.Workspaces, scope.Includes) {
							scope = mobileclient.WorkspaceLocation{}
						}
					} else {
						source.err = err.Error()
					}
					bump()
				})
			}()
		}
		bump()
	}
	open := func(selection mobileScheduleSelection) {
		if !canBrowse() || !a.pageCurrent(w) {
			return
		}
		if !a.preview {
			if _, err := a.acquireDevice(selection.workspace.DeviceID, acquirePage); err != nil {
				notice = err.Error()
				bump()
				return
			}
		}
		closeInspector()
		selection.deadline = time.Now().Add(15 * time.Second)
		notice, opening = "", &selection
		bump()
	}
	remove := func(task domain.Schedule) {
		for _, source := range sources {
			if source.data.DeviceID == task.DeviceID {
				source.data.Tasks = slices.DeleteFunc(source.data.Tasks, func(row domain.Schedule) bool { return row.ID == task.ID })
				if !a.preview {
					a.cacheSchedules(source)
				}
				break
			}
		}
		read()
	}
	w = a.page("定时任务", func() {
		ui.Dynamic(func() {
			_ = revSig.Get()
			_ = a.signals().devicesRev.Get()
			_ = a.signals().schedulesRev.Get()
			c := ui.Current()
			if opening != nil {
				selection := *opening
				target := a.poolDevice(selection.workspace.DeviceID)
				if a.preview {
					target = a.focusDevice()
				}
				switch {
				// The SSH handshake sets Connected before the Worker admits commands.
				case a.preview || target != nil && target.model.Connected && target.model.ConnectionEpoch != "" && selection.workspace.DeviceID == target.model.Snapshot.DeviceID:
					opening = nil
					workspace := target.workspace(selection.workspace.WorkspaceID)
					switch {
					case selection.upgrade || !a.preview && target.model.WorkerMinor < protocol.ScheduleMinor:
						a.post(func() { target.openWorker(w) })
					case workspace.ID == "" || workspace.DeviceID != selection.workspace.DeviceID:
						notice = "工作区已变化，请重新选择"
					case workspace.Archived:
						notice = "请选择未归档的工作区"
					default:
						a.post(func() { target.openScheduleEditor(w, domain.Schedule{WorkspaceID: workspace.ID}, read) })
					}
				case !c.Now().Before(selection.deadline):
					opening, notice = nil, "无法连接任务所属设备"
				default:
					cancelWait := c.After(selection.deadline.Sub(c.Now()), func() { bump() })
					ui.OnCleanup(cancelWait)
				}
			}
			if !nextRefresh.IsZero() && opening == nil && c.WindowActive().Get() && mygo.App.IsActive() {
				if !c.Now().Before(nextRefresh) && !slices.ContainsFunc(sources, func(source *mobileScheduleSource) bool { return source.reading }) {
					a.post(read)
				}
				if remaining := nextRefresh.Sub(c.Now()); remaining > 0 {
					cancelRefresh := c.After(remaining, func() { bump() })
					ui.OnCleanup(cancelRefresh)
				}
			}
			var rows []mobileScheduleTableRow
			reading, incomplete := false, false
			for _, source := range sources {
				if scope.DeviceID != "" && scope.DeviceID != source.data.DeviceID {
					continue
				}
				reading = reading || source.reading
				incomplete = incomplete || source.err != "" || source.online && source.data.Minor < protocol.ScheduleMinor
				for _, row := range mobileclient.BrowseDeviceSchedules(source.data, scope, status, source.online) {
					checking := source.reading && !source.online && source.err == ""
					if checking && status == mobileclient.ScheduleOffline {
						continue
					}
					rows = append(rows, mobileScheduleTableRow{
						ScheduleRow: row,
						device:      a.deviceLabel(source.data.DeviceID, source.data.Address),
						checking:    checking,
					})
				}
			}
			if inspector != nil && !inspector.busy() && !slices.ContainsFunc(rows, func(row mobileScheduleTableRow) bool {
				return mobileScheduleKey(row.Task) == inspected
			}) {
				inspected, inspector = [2]string{}, nil
			}
			width := c.Size().Get().Width
			split := isTablet() && width >= mobileScheduleSplitMin
			listWidth := width
			if inspector != nil {
				if !split {
					inspector.draw()
					return
				}
				listWidth -= mobileScheduleInspectorWidth
			}
			withWorkspace := listWidth >= mobileScheduleFourColumnMin
			drawList := func() {
				mobilePageBody(func() {
					workspaceLabel := "全部工作区"
					for _, source := range sources {
						for _, workspace := range source.data.Workspaces {
							if scope != (mobileclient.WorkspaceLocation{}) && scope.Includes(workspace) {
								workspaceLabel = workspace.Name + " · " + a.deviceLabel(source.data.DeviceID, source.data.Address)
							}
						}
					}
					ui.Row().Key("schedule-filters").Style(s.Margin(8, 0, 0, 0), s.Gap(8), s.Align(s.Center)).Children(func() {
						mobileHeaderPicker(workspaceLabel, "工作区筛选", nil).
							Style(s.MaxWidth(s.Percent(42))).Value(workspaceLabel).Menu(func(m *ui.Menu) {
							menuChoice(m, "全部工作区", scope == (mobileclient.WorkspaceLocation{}), func() {
								if canBrowse() {
									scope = mobileclient.WorkspaceLocation{}
									bump()
								}
							})
							for _, source := range sources {
								for _, workspace := range source.data.Workspaces {
									if !workspace.Archived && workspace.DeviceID == source.data.DeviceID {
										location := mobileclient.WorkspaceLocation{DeviceID: workspace.DeviceID, WorkspaceID: workspace.ID}
										menuChoice(m, workspace.Name+" · "+a.deviceLabel(source.data.DeviceID, source.data.Address), scope == location, func() {
											if canBrowse() {
												scope = location
												bump()
											}
										})
									}
								}
							}
						})
						statusLabel := scheduleFilterName(status)
						mobileHeaderPicker(statusLabel, "状态筛选", nil).
							Style(s.MaxWidth(s.Percent(57))).Value(statusLabel).Menu(func(m *ui.Menu) {
							for _, state := range []mobileclient.ScheduleStatus{"", mobileclient.ScheduleEnabled, mobileclient.SchedulePaused, mobileclient.ScheduleOffline} {
								menuChoice(m, scheduleFilterName(state), state == status, func() {
									if canBrowse() {
										status = state
										bump()
									}
								})
							}
						})
						if len(rows) != 0 {
							ui.Spacer().Style(s.MinWidth(0))
							oneLine(fmt.Sprintf("%d 个任务", len(rows)), captionTextSize, mobilePalette.secondary)
						}
					})
					if opening != nil {
						mobileMessage("正在连接任务所属设备…")
					} else if notice != "" {
						mobileMessage(notice)
					} else if readProblem != "" {
						mobileMessage(readProblem)
					}
					if len(rows) != 0 {
						mobileScheduleTableHeader(withWorkspace)
						for _, row := range rows {
							row := row
							task, key := row.Task, mobileScheduleKey(row.Task)
							drawMobileScheduleRow(row, withWorkspace, key == inspected, !canBrowse(), func() {
								if !canBrowse() || !a.pageCurrent(w) || key == inspected {
									return
								}
								owner := row.Workspace.Name + " · " + row.device
								removed := func() { remove(task) }
								if split {
									view := a.scheduleDetailView(w, w, task, owner, read, removed, closeInspector)
									inspected, inspector = key, &view
									bump()
								} else {
									a.openSchedule(w, task, owner, read, removed)
								}
							})
						}
					}
					if len(rows) == 0 {
						switch {
						case reading:
							mobileMessage("正在载入定时任务…")
						case incomplete:
							mobileMessage("部分设备的任务暂不可读")
						case scope != (mobileclient.WorkspaceLocation{}) || status != "":
							mobileMessage("此筛选下没有定时任务")
						default:
							mobileMessage("还没有定时任务")
						}
					}
					for _, source := range sources {
						source := source
						if source.online && source.data.Minor < protocol.ScheduleMinor {
							mobileRow(a.deviceLabel(source.data.DeviceID, source.data.Address), "更新执行服务后可管理该设备的任务", "需更新", serverSymbol, func() {
								open(mobileScheduleSelection{workspace: mobileclient.WorkspaceLocation{DeviceID: source.data.DeviceID}, upgrade: true})
							})
						} else if source.err != "" {
							mobileRow(a.deviceLabel(source.data.DeviceID, source.data.Address), source.err, "读取失败", infoSymbol, nil)
						}
					}
				})
			}
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.Column().Key("schedule-list-pane").Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(s.Percent(100))).Children(func() {
					drawList()
				})
				if inspector != nil {
					ui.Column().Key(inspected).Style(s.Width(mobileScheduleInspectorWidth), s.NoShrink(true), s.Height(s.Percent(100)), s.BorderColor(mobilePalette.line), s.BorderWidth(s.Pad(0, 0, 0, .5).Logical())).Children(func() {
						inspector.draw()
					})
				}
			})
		})
	})
	mygo.SetBarItems(w, mygo.BarItem{Title: "新建定时任务", Icon: toolbarImage(plusSymbol), OnClick: func() {
		if !canBrowse() {
			return
		}
		var workspaces []domain.Workspace
		address := map[string]string{}
		for _, source := range sources {
			if source.online && source.data.Minor >= protocol.ScheduleMinor {
				address[source.data.DeviceID] = a.deviceLabel(source.data.DeviceID, source.data.Address)
				for _, workspace := range source.data.Workspaces {
					if !workspace.Archived && workspace.DeviceID == source.data.DeviceID {
						workspaces = append(workspaces, workspace)
					}
				}
			}
		}
		if len(workspaces) == 0 {
			notice = "连接有未归档工作区的执行设备后再新建任务"
			bump()
			return
		}
		if len(workspaces) == 1 {
			workspace := workspaces[0]
			open(mobileScheduleSelection{workspace: mobileclient.WorkspaceLocation{DeviceID: workspace.DeviceID, WorkspaceID: workspace.ID}})
			return
		}
		var picker *mygo.Window
		var selected *mobileScheduleSelection
		picker = a.page("选择工作区", func() {
			mobilePageBody(func() {
				for _, workspace := range workspaces {
					location := mobileclient.WorkspaceLocation{DeviceID: workspace.DeviceID, WorkspaceID: workspace.ID}
					mobileRow(workspace.Name, address[workspace.DeviceID], "", folderSymbol, func() {
						selected = &mobileScheduleSelection{workspace: location}
						picker.Pop()
					}).Key(workspace.ID)
				}
			})
		})
		picker.OnClosed(func() {
			if selected != nil {
				open(*selected)
			}
		})
		a.pushNative(w, picker)
	}})
	w.OnClosed(func() {
		if cancel != nil {
			cancel()
		}
	})
	read()
	a.pushNative(parent, w)
	return w
}

func scheduleFilterName(status mobileclient.ScheduleStatus) string {
	switch status {
	case mobileclient.ScheduleEnabled:
		return "已启用"
	case mobileclient.SchedulePaused:
		return "已暂停"
	case mobileclient.ScheduleOffline:
		return "设备离线"
	case mobileclient.ScheduleArchived:
		return "工作区已归档"
	default:
		return "全部状态"
	}
}
