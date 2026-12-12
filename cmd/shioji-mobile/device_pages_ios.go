package main

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/protocol"
	"shioji/internal/transport"
)

func (a *mobileApp) openDevice(parent *mygo.Window) {
	deviceID := a.endpoint.DeviceID
	var w *mygo.Window
	w = a.page(a.deviceName(), func(c *ui.Context) {
		mobilePageBody(c, func() {
			a.drawDeviceDetailBody(c, w)
		})
	})
	if deviceID != "" && a.splitRoot().savedDevice(deviceID).Endpoint.DeviceID == deviceID {
		mygo.SetBarItems(w, mygo.BarItem{Title: "编辑设备", Symbol: "pencil", OnClick: func() {
			if a.pageCurrent(w) && a.endpoint.DeviceID == deviceID {
				a.openDeviceAppearance(w, deviceID)
			}
		}})
	}
	a.pushNative(parent, w)
}

func (a *mobileApp) drawDeviceDetailBody(c *ui.Context, parent *mygo.Window) {
	p := palette(c)
	mobileSection(c, "连接")
	connection := a.connectionPresentation(c)
	phase := connection.phase
	status, statusInk := mobileConnectionLabel(phase), p.secondary
	diagnostic := mobileclient.RedactOperationDiagnostics(a.model.ConnectionError)
	if connection.recovering() {
		diagnostic = ""
	}
	if phase == app.ConnectionIdle {
		status, statusInk = "已连接", p.active
		diagnostic = ""
	} else if phase == app.ConnectionWorkerUnavailable {
		status, statusInk = "仅 SSH", p.warning
		diagnostic = ""
	} else if !a.model.Connected {
		switch connection.tailnet {
		case deviceTailnetStarting:
			status, statusInk = "等待网络", p.secondary
			diagnostic = "内置 Tailnet 正在启动，就绪后自动连接"
		case deviceTailnetPaused:
			status, statusInk = a.tailnetPausedRowLabel(), p.warning
			diagnostic = "前往 Tailnet 恢复连接后可重新访问此设备"
		}
	}
	mobileDetailRow(c, "连接状态", diagnostic, "连接状态", infoSymbol, nil, func() {
		oneLine(c, status, 13, statusInk)
	})
	endpoint := a.activeEndpoint()
	transportLive := a.model.Connected || phase == app.ConnectionWorkerUnavailable
	route := a.deviceRouteDisplay(endpoint, a.activeDeviceTiming(endpoint.RouteID()), transportLive, c.Now())
	if endpoint.TailnetPeerID != "" {
		devicePathRow(c, "当前线路", route.summary())
		devicePathRow(c, "连接方式", route.tailnet.Mode)
		if route.tailnet.Region != "" {
			devicePathRow(c, "DERP 区域", route.tailnet.Region)
		}
	} else {
		devicePathRow(c, "当前线路", route.name)
		latency := route.latency
		if latency == "" {
			latency = "尚未测得"
		}
		mobileRow(c, "往返延迟", "", latency, clockSymbol, nil)
	}
	host := deviceHost(endpoint)
	mobileDetailRow(c, "主机", "", "主机", deviceSymbol, nil, func() {
		oneLine(c, host, 11.5, p.secondary).Font("monospace").MaxWidthPercent(64)
	})
	mobileRow(c, "管理连接", "", "", linkSymbol, func() { a.openDevicePaths(parent) })
	mobileRow(c, "设备诊断", "", "", infoSymbol, func() { a.openDeviceHealth(parent) })
	mobileGroupHeading(c, "运行环境")
	terminalRouteLabel := "直连"
	if endpoint.TailnetPeerID != "" {
		terminalRouteLabel = "Tailnet"
	}
	mobileRow(c, "远程终端", "", terminalRouteLabel, terminalSymbol, func() {
		a.openRemoteTerminal(parent)
	})
	workerStatus := status
	if phase == app.ConnectionWorkerUnavailable {
		workerStatus = "未运行"
	}
	if service := a.model.WorkerService; service != nil && service.Phase != app.WorkerCurrent {
		workerStatus = service.Label()
	}
	mobileRow(c, "Shioji Worker", "", workerStatus, terminalSymbol, func() { a.openWorker(parent) })
	if a.model.WorkerMinor >= protocol.AgentProfileMinor {
		mobileRow(c.Key("device-profiles"), "Profile", "", "", mobileHarnessSymbol("profile-sliders"), func() {
			a.openRemoteAgents(parent)
		})
	} else {
		agentStatus := readinessName(a.model.Readiness.State)
		if phase == app.ConnectionWorkerUnavailable {
			agentStatus = "不可用"
		} else if a.agentSetupNeedsPreparation() {
			agentStatus = "执行服务需要更新"
		} else if a.agentReadinessPending() && (a.model.Connected || a.controller != nil && isMobileTransientPhase(phase)) {
			agentStatus = "正在检查"
		}
		mobileRow(c, "远程 Agent", "", agentStatus, terminalSymbol, func() {
			if a.agentSetupNeedsPreparation() {
				a.openWorker(parent)
				return
			}
			a.openRemoteAgents(parent)
		})
	}
	if a.model.WorkerMinor >= protocol.OrchestrationMinor {
		mobileRow(c, "Team Skills", "", "", layersSymbol, func() {
			a.openDeviceTeamSkills(parent)
		})
	}
	if a.model.WorkerMinor >= protocol.ArtideckMinor {
		mobileRow(c, "Artideck", "", "", layersSymbol, func() {
			a.openDeviceArtideck(parent)
		})
	}
	mobileGroupHeading(c, "工作区")
	for _, workspace := range a.model.Snapshot.Workspaces {
		if workspace.Archived {
			continue
		}
		mobileRow(c.Key(workspace.ID), workspace.Name, "", "", folderSymbol, func() { a.openWorkspace(parent, workspace) })
	}
	mobileRow(c, "新建工作区", "", "", folderSymbol, func() { a.openWorkspace(parent, domain.Workspace{}) })
	mobileGroupHeading(c, "自动化")
	mobileRow(c, "定时任务", "", "", clockSymbol, func() { a.openSchedules(parent, a.endpoint.DeviceID) })
}

func (a *mobileApp) openDevicePaths(parent *mygo.Window) {
	deviceID := a.endpoint.DeviceID
	var menu mobileContextMenu
	var confirming, removed bool
	var problem string
	var w *mygo.Window
	remove := func(endpoint mobileclient.Endpoint) {
		if confirming || !a.pageCurrent(w) || a.endpoint.DeviceID != deviceID {
			return
		}
		confirming, problem = true, ""
		controller := a.controller
		ctx, cancel := context.WithCancel(context.Background())
		unregister := w.OnClosed(cancel)
		args := map[string]any{"window": w.NativeHandle(), "title": "移除此连接？", "detail": endpoint.User + " · " + endpoint.Address}
		go func() {
			defer cancel()
			var accepted bool
			err := uikit.Call(ctx, "confirmDevicePathRemoval", args, &accepted)
			mygo.RunOnMain(func() {
				unregister()
				confirming = false
				if !a.pageCurrent(w) || a.endpoint.DeviceID != deviceID || a.controller != controller {
					return
				}
				if err == nil && accepted {
					err = a.removeDevicePath(deviceID, endpoint.RouteID())
					if err == nil {
						removed = true
						parent.SetTitle(a.deviceName())
					}
				}
				if err != nil {
					problem = friendlyMobileError(err.Error())
				}
				w.Invalidate()
			})
		}()
	}
	w = a.page("连接路径", func(c *ui.Context) {
		if removed {
			c.AddToast(ui.Toast{ID: "device-path-removed", Title: "连接已移除", Timeout: 2500 * time.Millisecond})
			removed = false
		}
		frame := contextMenuFrame{zoom: c.Zoom()}
		mobilePageWithFooter(c, func() {
			mobilePageContext(c, a.deviceName())
			if problem != "" {
				label(c, problem, captionTextSize, palette(c).warning).Role(ui.RoleStatus).Padding(6, 0)
			}
			for _, endpoint := range a.splitRoot().savedDevice(deviceID).Endpoints() {
				route := endpoint.RouteID()
				method := "直接 SSH"
				if endpoint.TailnetPeerID != "" {
					method = "Tailnet SSH"
				}
				state := "正在检查"
				for _, measured := range a.model.DevicePaths {
					if measured.ID == route {
						state = map[app.DevicePathPhase]string{app.PathActive: "当前", app.PathReady: "可用",
							app.PathWorkerUnavailable: "仅 SSH", app.PathConnecting: "正在检查",
							app.PathSwitching: "正在切换", app.PathUnavailable: "不可用"}[measured.Phase]
						break
					}
				}
				accessibilityName := method + "，" + endpoint.Address + "，" + state
				canRemove := !confirming && a.controller != nil && a.controller.CanRemoveAuthenticatedDevicePath(route)
				row := mobileDetailRow(c.Key(route), method, endpoint.User+" · "+endpoint.Address, accessibilityName, linkSymbol, func() {
					page := a.page(method, func(c *ui.Context) {
						mobilePageBody(c, func() {
							mobilePageContext(c, endpoint.Address, endpoint.User)
							if endpoint.TailnetPeerID != "" {
								observed := a.tailnetObservation(endpoint, true, c.Now())
								devicePathRow(c, "路径", observed.Path)
								mobileRow(c, "往返延迟", "", observed.Latency, clockSymbol, nil)
							}
							mobileSection(c, "主机公钥指纹")
							label(c, endpoint.HostFingerprint, captionTextSize, palette(c).secondary).Font("monospace").Selectable()
							mobileGroupHeading(c, "执行服务路径")
							label(c, endpoint.WorkerPath, captionTextSize, palette(c).secondary).Font("monospace").Selectable()
						})
					})
					a.pushNative(w, page)
				}, func() {
					label(c, state, captionTextSize, palette(c).secondary)
					if canRemove {
						frame.exclude(iconButton(c.Key("remove-"+route), "移除连接："+endpoint.Address, trashSymbol, 16, func() {
							remove(endpoint)
						}))
					}
				})
				frame.add(row, route, contextMenuTarget{commands: []contextMenuCommand{{
					ID: "remove-path", Title: "移除此连接", Symbol: "trash", Destructive: true,
					Disabled: !canRemove,
					run:      func() { remove(endpoint) },
				}}})
			}
		}, func() {
			primaryAction(c, "添加连接路径", func() {
				a.openPair(w, mobileclient.Endpoint{DeviceID: a.endpoint.DeviceID, User: a.activeEndpoint().User})
			})
		}).DrawOver(func(_ *ui.Painter, viewport ui.Rect) { menu.publish(a, w, frame, viewport) })
	})
	menu.listen(a, w)
	a.pushNative(parent, w)
}

func (a *mobileApp) removeDevicePath(deviceID, routeID string) error {
	root := a.splitRoot()
	controller := a.controller
	if a.endpoint.DeviceID != deviceID || controller == nil || controller.ExpectedDeviceID != deviceID {
		return fmt.Errorf("设备的连接路径已变化")
	}
	for index, saved := range root.savedDevices.Devices {
		if saved.Endpoint.DeviceID != deviceID {
			continue
		}
		var updated savedMobileDevice
		err := controller.RemoveAuthenticatedDevicePath(routeID, func(replacement string) error {
			var err error
			updated, err = saved.WithoutRoute(routeID, replacement)
			if err != nil {
				return err
			}
			next := root.savedDevices
			next.Devices = slices.Clone(next.Devices)
			next.Devices[index] = updated
			if err := root.saveDeviceRegistry(next); err != nil {
				return fmt.Errorf("无法保存连接：%w", err)
			}
			return nil
		})
		if err != nil {
			return err
		}
		a.endpoint = updated.Endpoint
		root.updateChatHeader()
		a.refresh()
		return nil
	}
	return fmt.Errorf("设备的连接路径已变化")
}

func devicePathRow(c *ui.Context, title, path string) {
	mobileDetailRow(c, title, "", title, branchSymbol, nil, func() {
		label(c, path, 13, palette(c).secondary).MaxWidthPercent(65).MaxLines(2).Ellipsis("…")
	})
}

func (a *mobileApp) agentSetupNeedsPreparation() bool {
	return a.model.Connected && a.model.WorkerMinor > 0 && a.model.WorkerMinor < app.AgentSetupWorkerMinor
}

func (a *mobileApp) openWorker(parent *mygo.Window) {
	var w *mygo.Window
	var stop context.CancelFunc
	req, background := mobileRequest{}, mobileRequest{}
	w = a.page("执行服务", func(c *ui.Context) {
		scope := a.connectionName()
		if a.endpoint.HostFingerprint != "" {
			scope = "SSH 身份已验证"
		}
		requiresPreparation := a.agentSetupNeedsPreparation()
		state, detail := "尚未连接执行服务", "检查已保存的 SSH 连接和执行服务路径。"
		if a.model.Connected {
			state = "执行服务已就绪"
			detail = fmt.Sprintf("协议 2.%d · 保留设备身份、工作区与会话。", a.model.WorkerMinor)
		} else if phase := a.connectionPhase(); phase == app.ConnectionWorkerUnavailable {
			state = "执行服务未运行"
			detail = ""
		} else if a.controller != nil && isMobileTransientPhase(phase) {
			state = mobileConnectionLabel(phase)
			detail = "连接恢复后将自动核对执行服务状态。"
		}
		if requiresPreparation {
			state, detail = "执行服务需要更新", "请在目标 Mac 上更新 Shioji 后重新检查。"
		}
		workerSetupView(c, a.deviceName(), scope, state, detail, &req, func() {
			if service := a.model.WorkerService; service != nil && service.Build != nil {
				mobileRow(c, "当前构建", "", app.WorkerBuildLabel(service.Build), nil, nil)
			}
			a.workerBackgroundControls(c, w, &background, req.busy)
		}, func() {
			if a.model.Connected && !requiresPreparation {
				primaryAction(c, "配置远程 Agent", func() { a.openRemoteAgents(w) })
			} else {
				actionTitle := "检查连接"
				if a.connectionPhase() == app.ConnectionWorkerUnavailable {
					actionTitle = "检查服务"
				}
				if requiresPreparation {
					actionTitle = "重新检查"
				}
				primaryAction(c, actionTitle, func() {
					stop = a.runWorkerSetup(w, a.activeEndpoint(), "", &req, func(verified mobileclient.Endpoint, _ *transport.WorkerInfo) {
						if _, err := a.enrollDevice(verified); err != nil {
							req.err = friendlyMobileError(err.Error())
						}
					})
				}).Disabled(a.preview || a.endpoint.Address == "" || req.busy)
			}
		})
	})
	w.OnClosed(func() {
		if stop != nil {
			stop()
		}
	})
	a.pushNative(parent, w)
}

func deviceLoadRow(c *ui.Context, title, subtitle, value string, icon *ui.SVG) {
	mobileRowContent(c, ui.Row(c).MinHeight(max(formRowHeight, mobileTapSize(c))), title, subtitle, icon, false, func() {
		oneLine(c, value, 13, palette(c).secondary).Shrink(0)
	})
}

func (a *mobileApp) openDeviceHealth(parent *mygo.Window) {
	device := a.model.Snapshot.DeviceID
	var report *domain.DeviceHealth
	if a.preview {
		now := time.Now()
		report = &domain.DeviceHealth{DeviceID: device, ObservedAt: now, KeepAwake: domain.KeepAwakeState{Available: true}}
		previewCPU := []float64{12, 12, 29, 38, 24, 27, 15, 18}
		for i, cpu := range previewCPU {
			report.Samples = append(report.Samples, domain.DeviceLoad{
				At:  now.Add(-time.Duration(len(previewCPU)-1-i) * 4 * time.Second),
				CPU: new(cpu),
				Memory: &domain.DeviceMemory{
					UsedBytes: (766 + uint64(2*i)) * (1 << 30) / 100, TotalBytes: 16 << 30,
				},
			})
		}
	}
	req := mobileRequest{}
	var checkAfter time.Time
	storage := a.deviceStorage()
	var w *mygo.Window
	accept := decodePage(func(in domain.DeviceHealth) error {
		if in.DeviceID != device || in.DeviceID != a.model.Snapshot.DeviceID {
			return fmt.Errorf("诊断结果来自其他设备")
		}
		a.model.SetDeviceHealth(in, time.Now())
		return nil
	})
	w = a.page("设备诊断", func(c *ui.Context) {
		mobilePageBody(c, func() {
			m := a.model
			current := m.DeviceHealth
			if current != nil && current.DeviceID == device {
				report = current
			}
			now := c.Now()
			fresh := a.preview || current != nil && current == report && m.Connected &&
				!current.ObservedAt.After(now) && now.Sub(current.ObservedAt) < 8*time.Second
			if fresh && !a.preview {
				c.After(current.ObservedAt.Add(8 * time.Second).Sub(now))
			}
			scope := a.connectionName()
			phase := a.connectionPhase()
			transportLive := m.Connected || phase == app.ConnectionWorkerUnavailable
			if observed := a.tailnetObservation(a.activeEndpoint(), transportLive, now); observed.Measured {
				scope += " · " + observed.Latency
			}
			mobilePageContext(c, a.deviceName(), scope)
			mobileSection(c, "当前负载")
			var samples []domain.DeviceLoad
			if report != nil {
				samples = report.Samples
				if !fresh || a.preview {
					now = report.ObservedAt
				}
			}
			sample := domain.DeviceLoad{}
			if fresh && len(samples) != 0 {
				last := samples[len(samples)-1]
				if age := now.Sub(last.At); age >= 0 && age < 8*time.Second {
					sample = last
				}
			}
			cpu, used, total := "未知", "未知", ""
			if sample.CPU != nil {
				cpu = fmt.Sprintf("%.0f%%", *sample.CPU)
			}
			if memory := sample.Memory; app.DeviceLoadPercent(sample, true) != nil {
				used = fmt.Sprintf("%.1f GB", float64(memory.UsedBytes)/(1<<30))
				total = fmt.Sprintf("%.0f GB 总量", float64(memory.TotalBytes)/(1<<30))
			}
			deviceLoadRow(c.Key("cpu-value"), "CPU", "", cpu, processorSymbol)
			mobileDeviceLoadChart(c.Key("cpu-history"), "CPU", samples, now, false, fresh)
			deviceLoadRow(c.Key("memory-value"), "内存", total, used, memorySymbol)
			mobileDeviceLoadChart(c.Key("memory-history"), "内存", samples, now, true, fresh)
			if report != nil {
				if !fresh {
					if phase == app.ConnectionWorkerUnavailable {
						mobileMessage(c, "服务未就绪 · 上次采样")
					} else {
						mobileMessage(c, "上次采样")
					}
				}
				state := report.KeepAwake
				if state.Available {
					enabled := state.Enabled
					checking := !checkAfter.IsZero() && !report.ObservedAt.After(checkAfter)
					change := func() {
						if a.preview {
							report.KeepAwake.Enabled = enabled
							return
						}
						input := domain.KeepAwakeInput{Enabled: enabled, Revision: state.Revision}
						a.runPageJobResult(nil, w, &req, "device.keepAwake", input, nil, func(data json.RawMessage, err error) error {
							if err == nil {
								err = accept(data)
							}
							if err != nil {
								checkAfter = time.Now()
							}
							return err
						})
					}
					formRow(c.Key("keep-awake"), "保持唤醒", func() {
						mobileSwitch(c, "保持唤醒", &enabled, change).Disabled(!fresh || req.busy || checking)
					})
				}
				if state.Error != "" {
					mobileMessage(c, state.Error)
				}
			}
			a.deviceStorageView(c, w, storage)
			mobileGroupHeading(c, "服务")
			workerDetail, workerStatus := "", "未连接"
			if a.model.Connected {
				workerStatus = "已连接"
			} else if phase == app.ConnectionWorkerUnavailable {
				workerStatus = "未运行"
			} else if label := mobileConnectionLabel(phase); label != "" {
				workerStatus = label
			}
			if a.preview {
				workerDetail, workerStatus = "协议 2.60", "已连接"
			} else if service := a.model.WorkerService; service != nil {
				workerDetail, workerStatus = app.WorkerBuildLabel(service.Build), service.Label()
			} else if a.model.WorkerMinor != 0 {
				workerDetail = fmt.Sprintf("协议 2.%d", a.model.WorkerMinor)
			}
			mobileRow(c, "执行服务", workerDetail, workerStatus, serverSymbol, nil)
			if a.model.Connected || a.preview {
				agentStatus := readinessName(a.model.Readiness.State)
				if !a.preview && a.agentReadinessPending() {
					agentStatus = "正在检查"
				}
				mobileRow(c, "Agent 就绪状态", "", agentStatus, infoSymbol, nil)
			}
			mobileRow(c, "查看执行服务", "", "", serverSymbol, func() {
				a.openWorker(w)
			})
			req.status(c)
		})
	})
	a.pushNative(parent, w)
}

func mobileDeviceLoadChart(c *ui.Context, title string, samples []domain.DeviceLoad, at time.Time, memory, fresh bool) {
	p := palette(c)
	lines := app.DeviceLoadSegments(samples, at, memory)
	color := p.secondary
	if !fresh {
		color = color.Alpha(.45)
	}
	ui.Box(c).FillWidth().Height(46).Margin(0, 0, 8).Role(ui.RoleImage).Label(title + " 负载折线图").
		Draw(func(painter *ui.Painter, r ui.Rect) {
			for _, fraction := range []float32{0, .5, 1} {
				y := r.Y + 2 + (r.H-4)*fraction
				painter.Line(r.X, y, r.X+r.W, y, .5, p.line)
			}
			for _, line := range lines {
				var path ui.Path
				for i, point := range line {
					x, y := r.X+2+point.X*(r.W-4), r.Y+2+point.Y*(r.H-4)
					if i == 0 {
						path.MoveTo(x, y)
					} else {
						path.LineTo(x, y)
					}
				}
				if len(line) > 1 {
					painter.StrokePath(&path, 1.25, color)
				}
			}
			if len(lines) != 0 {
				line := lines[len(lines)-1]
				end := line[len(line)-1]
				var dot ui.Path
				dot.Circle(r.X+2+end.X*(r.W-4), r.Y+2+end.Y*(r.H-4), 1.75)
				painter.FillPath(&dot, color)
			}
		})
}

func (a *mobileApp) openRemoteAgents(parent *mygo.Window) {
	var refreshed *domain.Readiness
	var requestedEpoch, catalogEpoch string
	req := mobileRequest{}
	var w *mygo.Window
	load := func() {
		epoch := a.model.ConnectionEpoch
		requestedEpoch = epoch
		a.pageJob(w, &req, "runtime.catalog", nil, decodePage(func(r domain.Readiness) error {
			if a.model.ConnectionEpoch == epoch {
				r = redactRuntimeReadiness(r)
				refreshed, catalogEpoch = &r, epoch
			}
			return nil
		}))
	}
	change := func(id string, enabled bool) {
		m := a.model
		epoch := m.ConnectionEpoch
		if !m.Connected || epoch == "" || catalogEpoch != epoch || m.WorkerMinor < protocol.RuntimeAgentSelectionMinor {
			return
		}
		a.pageJob(w, &req, "runtime.agent.selection", protocol.RuntimeAgentSelection{HarnessID: id, Enabled: &enabled},
			decodePage(func(result protocol.AgentSetupResult) error {
				if a.model != m || m.ConnectionEpoch != epoch {
					return nil
				}
				if !result.Ready {
					if result.Error != "" {
						return fmt.Errorf("%s", friendlyMobileError(result.Error))
					}
					return fmt.Errorf("设备尚未确认 Agent 设置")
				}
				if !slices.ContainsFunc(result.Catalog, func(agent domain.HarnessInfo) bool {
					return agent.ID == id && agent.Configured == enabled
				}) {
					return fmt.Errorf("设备返回的 Agent 设置与请求不一致")
				}
				catalog := redactRuntimeReadiness(domain.Readiness{Harnesses: result.Catalog})
				refreshed = &catalog
				result.Readiness.Sessions = m.Readiness.Sessions
				m.Readiness = redactRuntimeReadiness(result.Readiness)
				a.refresh()
				return nil
			}))
	}
	title := "远程 Agent"
	if a.model.WorkerMinor >= protocol.AgentProfileMinor {
		title = "Profile"
	}
	w = a.page(title, func(c *ui.Context) {
		m := a.model
		if w != nil && !a.preview && !req.busy && m.Connected && m.ConnectionEpoch != "" && requestedEpoch != m.ConnectionEpoch {
			load()
		}
		scroll := mobilePageBody(c, func() {
			ready := m.Readiness
			if refreshed != nil && catalogEpoch == m.ConnectionEpoch {
				ready = *refreshed
			}
			catalog := ready.Harnesses
			if refreshed != nil && catalogEpoch == m.ConnectionEpoch {
				catalog = slices.Clone(catalog)
				for _, active := range m.Readiness.Harnesses {
					index := slices.IndexFunc(catalog, func(info domain.HarnessInfo) bool { return info.ID == active.ID })
					if index >= 0 {
						catalog[index] = active
					} else {
						catalog = append(catalog, active)
					}
				}
				for i := range catalog {
					info := &catalog[i]
					if info.Profile != nil && m.Connected {
						_, info.Configured = m.Readiness.ForHarness(info.ID)
					}
				}
			}
			if len(catalog) == 0 && ready.HarnessID != "" {
				catalog = []domain.HarnessInfo{{ID: ready.HarnessID, Name: ready.Descriptor().Name, State: ready.State, Models: ready.Models, Account: ready.Account}}
			}
			managedProfiles := m.WorkerMinor >= protocol.AgentProfileMinor
			if managedProfiles && catalogEpoch == m.ConnectionEpoch {
				providers := mobileDeviceProviders(catalog, m.WorkerMinor)
				if len(providers) != 0 {
					ui.Row(c).FillWidth().Justify(ui.End).Children(func() {
						action(c, "新增 Profile", func() {
							a.openCreateAgentProfile(w, providers, func(result protocol.AgentSetupResult) {
								current := redactRuntimeReadiness(domain.Readiness{Harnesses: result.Catalog})
								refreshed = &current
								result.Readiness.Sessions = m.Readiness.Sessions
								m.Readiness = redactRuntimeReadiness(result.Readiness)
								a.refresh()
								w.Invalidate()
							})
						}).Disabled(req.busy || !m.Connected)
					})
				}
			}
			profileCount := 0
			for _, info := range catalog {
				if info.IsCustomProfileProvider() || managedProfiles && info.Profile == nil && !mobileHasSystemProfile(info, m.WorkerMinor) {
					continue
				}
				agent := a.signedInAgent(info)
				status := readinessName(agent.State)
				enabled := info.Configured
				if refreshed != nil && !enabled {
					status = "未启用"
				}
				open := func() {
					if profile := agent.Profile; profile != nil && domain.IsCustomAgent(profile.HarnessID) && (!profile.Authorized || agent.CanRepairRuntime()) {
						a.openCreateAgentProfile(w, catalog, func(result protocol.AgentSetupResult) {
							next := redactRuntimeReadiness(domain.Readiness{Harnesses: result.Catalog})
							refreshed = &next
							result.Readiness.Sessions = m.Readiness.Sessions
							m.Readiness = redactRuntimeReadiness(result.Readiness)
							a.refresh()
						}, agent)
						return
					}
					a.openAgentSettingsAt(w, agent, "常规", "", func() {
						if !a.preview && m.Connected {
							load()
						}
					})
				}
				symbol := mobileHarnessSymbol(agent.Icon)
				if managedProfiles {
					profileCount++
					detail := "系统"
					if profile := info.Profile; profile != nil {
						providerName := profile.HarnessID
						if index := slices.IndexFunc(catalog, func(h domain.HarnessInfo) bool { return h.ID == providerName }); index >= 0 {
							providerName = catalog[index].Name
						}
						method := mobileProfileModeLabel(profile.Mode)
						if agent.Installation != nil && agent.Installation.APIKeyOnly {
							method = "API Key"
						}
						detail = providerName + " · " + method
						if domain.IsCustomAgent(profile.HarnessID) {
							detail = mobileCustomAPILabel(profile.HarnessID)
						}
					}
					if agent.State == domain.RuntimeReady {
						status = ""
					}
					row := c.Key(agent.ID)
					if picture := app.AgentProfileIconImage(agent.Icon); picture != nil {
						button := mobileButton(row, agent.Name, open).MinHeight(max(contentRowHeight, mobileTapSize(c)))
						mobileRowContent(row, button, agent.Name, detail, nil, true, func() {
							if status != "" {
								oneLine(c, status, 13, palette(c).secondary).PassThrough()
							}
						}, ui.NewBitmap(picture))
					} else {
						mobileRow(row, agent.Name, detail, status, symbol, open)
					}
					continue
				}
				if m.WorkerMinor < protocol.RuntimeAgentSelectionMinor {
					mobileRow(c.Key(agent.ID), agent.Name, "", status, symbol, open)
					continue
				}
				row := c.Key(agent.ID)
				ui.Row(row).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Box(row).Absolute().Height(1).Left(30).Right(0).Bottom(0).Background(palette(c).line).PassThrough()
					detail := ui.ButtonBase(row.Key("details")).MinHeight(max(contentRowHeight, mobileTapSize(c))).Grow(1).MinWidth(0).
						Role(ui.RoleButton).Label(agent.Name).Value(status).OnClick(open)
					mobileRowContent(row.Key("details"), detail, agent.Name, status, symbol, false, nil)
					mobileSwitch(row.Key("enabled"), "启用 "+agent.Name, &enabled, func() { change(agent.ID, enabled) }).
						Disabled(req.busy || !m.Connected || catalogEpoch == "" || catalogEpoch != m.ConnectionEpoch || agent.Installation == nil)
					ui.Icon(row, rightSymbol).Size(13, 13).TextColor(palette(c).secondary).PassThrough()
				})
			}
			if (len(catalog) == 0 || managedProfiles && profileCount == 0) && !req.busy {
				message := "正在连接执行服务…"
				if a.model.Connected {
					message = "该设备未报告可用的 Agent"
					if managedProfiles {
						message = "还没有 Profile"
					}
				} else if a.model.ConnectionError != "" {
					message = a.model.ConnectionError
				}
				mobileMessage(c, message)
			}
			if m.Connected && m.WorkerMinor > 0 && m.WorkerMinor < protocol.RuntimeAgentSelectionMinor {
				mobileMessage(c, "更新设备执行服务后可启用或停用 Agent")
			}
			action(c, "刷新 Agent", load).Disabled(req.busy || !a.model.Connected)
			req.status(c)
		})
		mobilePullToRefresh(c, scroll, "remote-agents", req.busy, func() {
			if !a.preview && m.Connected {
				load()
			}
		})
	})
	a.pushNative(parent, w)
}

func (a *mobileApp) openAgentSettings(parent *mygo.Window, agent domain.HarnessInfo) {
	a.openAgentSettingsAt(parent, agent, "常规", "", nil)
}

func (a *mobileApp) openAgentSettingsAt(parent *mygo.Window, agent domain.HarnessInfo, tab, detailID string, onReturn func()) {
	req := mobileRequest{}
	account := mobileAgentAccountDraft{}
	draftKey := [2]string{a.model.Snapshot.DeviceID, agent.ID}
	tools := mobileToolServices{harness: agent.ID, draft: a.mcpDrafts[draftKey]}
	skills := mobileManagedSkills{harness: agent.ID}
	hooks := mobileHooks{harness: agent.ID}
	switch tab {
	case "Skills":
		skills.detail = detailID
	case "Hooks":
		hooks.detail = detailID
	}
	tabs := []mobileSegment{{title: "常规"}, {title: "模型"}, {title: "Skills"}, {title: "MCP"}, {title: "Hooks"}, {title: "高级"}}
	delete(a.mcpDrafts, draftKey)
	var w *mygo.Window
	settings := a.agentSettingsDrafts[draftKey]
	if settings == nil {
		settings = &mobileAgentSettingsDraft{}
		if install := agent.Installation; install != nil {
			settings.accept(protocol.RuntimeSettings{Executable: install.Executable, Override: install.Override})
		}
	}
	delete(a.agentSettingsDrafts, draftKey)
	usesRuntimeSettings := func() bool { return !a.preview && a.model.WorkerMinor >= protocol.RuntimeSettingsMinor }
	acceptSettings := func(next protocol.RuntimeSettings) {
		settings.accept(next)
		if agent.Installation != nil {
			installation := *agent.Installation
			installation.Override, installation.Executable = next.Override, next.Executable
			agent.Installation = &installation
		}
	}
	settingsEpoch, accountEpoch := "", ""
	effortModel := ""
	if tab == "模型" && detailID != "" {
		effortModel = detailID
	}
	effortDrafts := make(map[string]*app.ProfileEffortDraft)
	contextWindowDrafts := make(map[string]*app.ProfileContextWindowDraft)
	contextWindowError := ""
	loadSettings := func(discard bool) {
		epoch := a.model.ConnectionEpoch
		settingsEpoch = epoch
		a.pageJob(w, &req, "runtime.settings", protocol.RuntimeSettingsQuery{HarnessID: agent.ID}, decodePage(func(next protocol.RuntimeSettings) error {
			if a.model.ConnectionEpoch != epoch {
				return nil
			}
			if next.Revision == "" {
				return fmt.Errorf("设备未返回运行设置的版本")
			}
			keepPath := false
			path := settings.path
			if !discard && settings.changed() {
				previous := settings.base
				if previous.Revision == next.Revision {
					settings.stale = false
					return nil
				}
				if previous.Revision != "" || previous.Override != next.Override {
					settings.stale = true
					return fmt.Errorf("设备上的运行设置已更新，草稿已保留")
				}
				keepPath = true
			}
			acceptSettings(next)
			if keepPath {
				settings.path = path
			}
			return nil
		}))
	}
	applyAgent := func(r domain.Readiness) bool {
		for _, next := range r.Harnesses {
			if next.ID == agent.ID {
				agent = redactRuntimeEnvironment(next)
				delete(a.agentSignIns, agent.ID)
				return true
			}
		}
		return false
	}
	applyReadiness := decodePage(func(r domain.Readiness) error {
		if !applyAgent(r) {
			// Readiness contains only enabled Agents. A disabled Agent still
			// has a configuration in the full device catalog.
			a.pageJob(w, &req, "runtime.catalog", nil, decodePage(func(catalog domain.Readiness) error {
				if !applyAgent(catalog) {
					return fmt.Errorf("设备未返回该 Agent 的设置")
				}
				return nil
			}))
		}
		return nil
	})
	save := func() {
		if usesRuntimeSettings() {
			a.saveRuntimeSettings(w, &req, agent.ID, settings, acceptSettings)
			return
		}
		a.pageJob(w, &req, "runtime.configure", protocol.RuntimeConfiguration{HarnessID: agent.ID, Executable: strings.TrimSpace(settings.path)},
			func(data json.RawMessage) error {
				err := applyReadiness(data)
				if err == nil {
					settings.base.Override = strings.TrimSpace(settings.path)
				}
				return err
			})
	}
	refetch := func() {
		accountEpoch = a.model.ConnectionEpoch
		a.pageJob(w, &req, "runtime.check", protocol.RuntimeConfiguration{HarnessID: agent.ID}, applyReadiness)
	}
	title := agent.Name
	if title == "" {
		title = agent.ID
	}
	w = a.page(title, func(c *ui.Context) {
		current := a.signedInAgent(agent)
		attempt := a.agentSignIns[agent.ID]
		authBusy := attempt != nil && attempt.status.Phase.Active()
		configured := current.Installation != nil && current.Installation.Configurable
		modern := usesRuntimeSettings()
		epoch := a.model.ConnectionEpoch
		if w != nil && modern && configured && !req.busy && a.model.Connected && epoch != "" && settingsEpoch != epoch {
			loadSettings(false)
		}
		if w != nil && !a.preview && tab == "常规" && !req.busy && a.model.Connected && epoch != "" &&
			current.Account == nil && current.Installation != nil && accountEpoch != epoch {
			refetch()
		}
		unsaved := configured && settings.changed()
		blocked := req.busy || !a.model.Connected || a.model.WorkerMinor < 16
		settingsBlocked := blocked || authBusy || modern && (settings.base.Revision == "" || settings.stale)
		apiSetup := tab == "常规" && account.selected(agentMobileSignInMethods(current, a.model.WorkerMinor)) == domain.SignInAPI &&
			(current.Account == nil || current.Account.Mode != "api" || account.reauthorize)
		tools.visible = tab == "MCP"
		settingsContent := func() {
			switch tab {
			case "常规":
				if current.Profile != nil && domain.IsCustomAgent(current.Profile.HarnessID) {
					formRow(c, "图标", func() {
						mobileProfileIcon(c, current.Icon, blocked || authBusy, func(icon string) {
							in := protocol.ProfileIconInput{ID: current.ID, Previous: current.Profile.Icon, Icon: icon}
							a.pageJob(w, &req, "runtime.profile.icon", in, decodePage(func(out protocol.AgentSetupResult) error {
								if !out.Ready || !applyAgent(domain.Readiness{Harnesses: out.Catalog}) {
									return fmt.Errorf("设备未确认图标修改")
								}
								if onReturn != nil {
									onReturn()
								}
								return nil
							}))
						})
					})
				}
				mobileSection(c, "账户")
				a.agentAccountView(c, w, current, &account, blocked || unsaved, refetch)
				if unsaved {
					mobileMessage(c, "保存运行设置后可登录")
				}
				if current.Error != "" && !authBusy {
					mobileMessage(c, current.Error)
				}
				if mobileCanDeleteProfile(current, a.model.WorkerMinor) {
					confirmDelete := ui.Local(c.Root(), "delete-profile:"+current.ID, func() bool { return false })
					mobileSection(c, "管理")
					if *confirmDelete {
						confirmMsg := "删除后将移除该 Profile 的隔离配置目录，不会删除历史会话记录。"
						if current.Profile == nil {
							confirmMsg = "移除后将不再在 Shioji 中使用此系统配置，不会删除目标 Mac 上的原生配置目录与历史会话。"
						}
						mobileMessage(c, confirmMsg)
						ui.Row(c.Key("confirm-delete-profile-row")).FillWidth().Gap(8).Children(func() {
							action(c, "取消", func() { *confirmDelete = false }).Grow(1).Disabled(req.busy)
							action(c, "确认删除", func() {
								epoch := a.model.ConnectionEpoch
								a.pageJob(w, &req, "runtime.profile.delete", protocol.ProfileDeleteInput{ID: current.ID}, decodePage(func(out protocol.AgentSetupResult) error {
									if a.model.ConnectionEpoch != epoch {
										return fmt.Errorf("连接已变化，请重新查看 Profile 列表")
									}
									*confirmDelete = false
									out.Readiness.Sessions = a.model.Readiness.Sessions
									a.model.Readiness = out.Readiness
									a.model.RefreshDevices()
									if onReturn != nil {
										onReturn()
									}
									w.Pop()
									return nil
								}))
							}).Grow(1).Disabled(blocked || authBusy)
						})
					} else {
						row := ui.ButtonBase(c.Key("delete-profile")).Role(ui.RoleButton).Label("删除此 Profile").Disabled(blocked || authBusy).OnClick(func() {
							mygo.Haptics.Selection()
							*confirmDelete = true
						})
						applyRowPress(c, row)
						mobileRowContent(c, row.MinHeight(max(contentRowHeight, mobileTapSize(c))), "删除此 Profile", "", nil, false, nil)
					}
				}
			case "模型":
				a.agentModels(c, w, draftKey[0], current, req.busy || authBusy, refetch)
				if a.model.WorkerMinor >= protocol.ProfileEffortsMinor {
					mobileProfileEfforts(c, current, &effortModel, effortDrafts, blocked || authBusy, func(in protocol.ProfileEffortInput) {
						if a.preview {
							if agent.EffortOverrides == nil {
								agent.EffortOverrides = map[string][]string{}
							}
							if in.Efforts == nil {
								delete(agent.EffortOverrides, in.Model)
							} else {
								agent.EffortOverrides[in.Model] = slices.Clone(*in.Efforts)
							}
							delete(effortDrafts, in.Model)
							w.Invalidate()
							return
						}
						epoch := a.model.ConnectionEpoch
						a.pageJob(w, &req, "runtime.profile.effort", in, decodePage(func(out protocol.AgentSetupResult) error {
							if a.model.ConnectionEpoch != epoch {
								return fmt.Errorf("连接已变化，请刷新模型以确认保存结果")
							}
							if !out.Ready || !applyAgent(domain.Readiness{Harnesses: out.Catalog}) {
								return fmt.Errorf("设备未确认推理档位修改")
							}
							delete(effortDrafts, in.Model)
							out.Readiness.Sessions = a.model.Readiness.Sessions
							a.model.Readiness = out.Readiness
							a.model.RefreshDevices()
							return nil
						}))
					})
				}
				if a.model.WorkerMinor >= protocol.ProfileContextWindowMinor {
					mobileProfileContextWindow(c, current, &effortModel, contextWindowDrafts, &contextWindowError, blocked || authBusy, func(in protocol.ProfileContextWindowInput) {
						if a.preview {
							if agent.ContextWindowOverrides == nil {
								agent.ContextWindowOverrides = map[string]int64{}
							}
							if in.ContextWindow == nil {
								delete(agent.ContextWindowOverrides, in.Model)
							} else {
								agent.ContextWindowOverrides[in.Model] = *in.ContextWindow
								for idx := range agent.Models {
									if agent.Models[idx].ID == in.Model {
										agent.Models[idx].ContextWindow = *in.ContextWindow
									}
								}
							}
							delete(contextWindowDrafts, in.Model)
							contextWindowError = ""
							w.Invalidate()
							return
						}
						epoch := a.model.ConnectionEpoch
						a.pageJob(w, &req, "runtime.profile.context_window", in, decodePage(func(out protocol.AgentSetupResult) error {
							if a.model.ConnectionEpoch != epoch {
								return fmt.Errorf("连接已变化，请刷新模型以确认保存结果")
							}
							if !out.Ready || !applyAgent(domain.Readiness{Harnesses: out.Catalog}) {
								return fmt.Errorf("设备未确认上下文窗口修改")
							}
							delete(contextWindowDrafts, in.Model)
							contextWindowError = ""
							out.Readiness.Sessions = a.model.Readiness.Sessions
							a.model.Readiness = out.Readiness
							a.model.RefreshDevices()
							return nil
						}))
					})
				}
				if modern && settings.base.Support.TitleModel {
					ui.Spacer(c).Height(12)
					settings.titleModel(c, current.Models, settingsBlocked || current.State != domain.RuntimeReady || len(current.Models) == 0)
				}
			case "高级":
				mobileSection(c, "启动")
				if install := current.Installation; install != nil {
					reportedPath := install.Executable
					if modern && settings.base.Revision != "" {
						reportedPath = settings.base.Executable
					}
					p := palette(c)
					rowDivider(ui.Column(c).Padding(10, 0).Gap(3), p.line).Children(func() {
						label(c, "当前可执行文件", bodyTextSize, p.ink)
						if reportedPath != "" {
							label(c, reportedPath, captionTextSize, p.secondary).Font("monospace").Selectable()
						}
					})
					if install.Configurable {
						if current.Profile == nil {
							formField(c, "覆盖路径", "自动发现", &settings.path).Disabled(authBusy || req.busy)
						}
						if modern {
							a.runtimeSettingsFields(c, w, agent.ID, settings, authBusy || req.busy)
						}
					}
				}
			}
		}
		saved := modern && settings.saved && !settings.changed() && req.err == ""
		connect := apiSetup && !unsaved
		canShowSave := configured && (unsaved || tab == "高级")
		var footer func()
		if req.busy || req.err != "" || modern && settings.stale || saved || connect || canShowSave {
			footer = func() {
				req.status(c)
				if modern && settings.stale {
					action(c, "放弃修改并重新读取", func() { loadSettings(true) }).AlignSelf(ui.Start).Disabled(blocked)
				} else if modern && settings.base.Revision == "" && req.err != "" {
					action(c, "重新读取运行设置", func() { loadSettings(false) }).AlignSelf(ui.Start).Disabled(blocked)
				}
				if saved {
					oneLine(c, "已保存运行设置", captionTextSize, palette(c).secondary).PaddingY(8).Role(ui.RoleStatus)
				}
				if connect {
					primaryAction(c, "连接 API", func() { a.connectAgentAPI(current, &account) }).
						Disabled(blocked || authBusy || !mobileAPICanConnect(current, &account))
				} else if canShowSave {
					if unsaved && (tab == "Skills" || tab == "MCP" || tab == "Hooks") {
						action(c, "放弃未保存修改", func() {
							settings.accept(settings.base)
							req.err = ""
							w.Invalidate()
						}).AlignSelf(ui.Start).Disabled(blocked || authBusy)
					}
					primaryAction(c, "保存", save).Disabled(settingsBlocked)
				}
			}
		}
		ui.Column(c).Fill().Background(palette(c).canvas).Children(func() {
			mobilePageContent(c.Key("agent-header"), 8).Shrink(0).Children(func() {
				mobilePageContext(c, a.deviceName())
				mobileSegments(c, tabs, tab, func(value string) { tab = value })
			})
			mobileSettingsPanel(c.Key("agent-tabs"), tab, mobileSegmentIndex(tabs, tab), func() {
				switch tab {
				case "Skills":
					skills.view(a, c, w, current, nil, unsaved || req.busy)
				case "MCP":
					tools.view(a, c, w, unsaved || req.busy)
				case "Hooks":
					hooks.view(a, c, w, current, nil, unsaved || req.busy)
				default:
					mobilePageWithFooter(c, settingsContent, footer)
				}
			})
			if unsaved && (tab == "Skills" || tab == "MCP" || tab == "Hooks") {
				mobilePageFooter(c, footer)
			}
		})
	})
	w.OnClosed(func() {
		tools.closeForward()
		if !a.preview && draftKey[0] != "" && settings.changed() {
			settings.clearPrivateValues()
			if a.agentSettingsDrafts == nil {
				a.agentSettingsDrafts = make(map[[2]string]*mobileAgentSettingsDraft)
			}
			a.agentSettingsDrafts[draftKey] = settings
		}
		if draft := tools.draft; draft != nil && !draft.readOnly && draftKey[0] != "" {
			draft.clearSecrets()
			if a.mcpDrafts == nil {
				a.mcpDrafts = make(map[[2]string]*mobileToolEditor)
			}
			a.mcpDrafts[draftKey] = draft
		}
		tools.draft = nil
		if onReturn != nil && a.pageCurrent(parent) {
			onReturn()
		}
	})
	a.pushNative(parent, w)
}

func (a *mobileApp) openWorkspace(parent *mygo.Window, workspace domain.Workspace) {
	a.openWorkspaceTab(parent, workspace, "常规", nil)
}

func (a *mobileApp) openWorkspaceTab(parent *mygo.Window, workspace domain.Workspace, initialTab string, initialWorktree *mobileWorktreeState) {
	workspace.Folders = slices.Clone(workspace.Folders)
	originalPrimary := ""
	if len(workspace.Folders) > 0 {
		originalPrimary = workspace.Folders[0]
	}
	newWorkspace := workspace.ID == ""
	title := "工作区设置"
	if newWorkspace {
		title = "新建工作区"
	}
	req := mobileRequest{}
	tab := initialTab
	if tab == "" {
		tab = "常规"
	}
	tabs := []mobileSegment{{title: "常规"}, {title: "Worktree"}, {title: "Skills"}, {title: "MCP"}, {title: "Hooks"}}
	worktree := initialWorktree
	if worktree == nil {
		worktree = &mobileWorktreeState{}
	}
	tools := mobileWorkspaceTools{workspaceID: workspace.ID}
	skills := mobileManagedSkills{workspace: workspace.ID}
	hooks := mobileHooks{workspace: workspace.ID}
	var directoryMenu mobileContextMenu
	var w *mygo.Window
	save := func() {
		if !a.pageCurrent(w) || req.busy {
			return
		}
		if len(workspace.Folders) == 0 || strings.TrimSpace(workspace.Name) == "" {
			req.err = "请填写名称并选择主目录"
			w.Invalidate()
			return
		}
		draft := workspace
		draft.Name, draft.Folders = strings.TrimSpace(workspace.Name), slices.Clone(workspace.Folders)
		method, input := "workspace.update", any(draft)
		if newWorkspace {
			method, input = "workspace.create", protocol.WorkspaceInput{Name: draft.Name, Folders: draft.Folders}
		}
		a.pageJob(w, &req, method, input, func(_ json.RawMessage) error {
			if !newWorkspace && draft.Folders[0] != originalPrimary {
				key := "workspace:" + draft.ID
				delete(a.model.GitStatuses, key)
				delete(a.model.GitEpochs, key)
				if state := a.gitLoads[key]; state != nil {
					state.tag = ""
				}
				a.requestGit(draft.ID, true)
			}
			w.Pop()
			return nil
		})
	}
	w = a.page(title, func(c *ui.Context) {
		menus := contextMenuFrame{zoom: c.Zoom()}
		publishDirectoryMenu := func(_ *ui.Painter, bounds ui.Rect) { directoryMenu.publish(a, w, menus, bounds) }
		general := func() {
			editFolders := func() bool { return !req.busy && tab == "常规" && a.pageCurrent(w) }
			formField(c, "名称", "工作区名称", &workspace.Name).Disabled(req.busy)
			current := a.workspace(workspace.ID)
			if git := a.model.GitStatuses["workspace:"+workspace.ID]; git.Applicable &&
				len(current.Folders) != 0 && len(workspace.Folders) != 0 && current.Folders[0] == workspace.Folders[0] {
				formRow(c, "默认分支", func() {
					oneLine(c, git.DefaultBranch, 15, palette(c).secondary).MaxWidthPercent(58)
				})
			}
			mobileGroupHeading(c, "目录")
			for index, path := range workspace.Folders {
				title := "附加目录"
				if index == 0 {
					title = "主目录"
				}
				row := c.Key(path)
				promoteFolder := func() {
					if i := slices.Index(workspace.Folders, path); i > 0 && editFolders() {
						copy(workspace.Folders[1:i+1], workspace.Folders[:i])
						workspace.Folders[0] = path
						w.Invalidate()
					}
				}
				removeFolder := func() {
					if i := slices.Index(workspace.Folders, path); i >= 0 && len(workspace.Folders) > 1 && editFolders() {
						workspace.Folders = slices.Delete(workspace.Folders, i, i+1)
						w.Invalidate()
					}
				}
				var trailing func()
				if !req.busy && len(workspace.Folders) > 1 {
					trailing = func() {
						menus.exclude(iconButton(row.Key("folder-actions"), "更多目录操作", moreSymbol, 16, nil).Menu(func(m *ui.Menu) {
							if index > 0 && m.Item("设为主目录").Chosen() {
								promoteFolder()
							}
							if m.Item("移除目录").Chosen() {
								removeFolder()
							}
						}))
					}
				}
				folder := mobileDetailRow(row, title, path, title, folderSymbol, func() {
					a.openDirectory(w, path, func(value string) {
						if i := slices.Index(workspace.Folders, path); i >= 0 && editFolders() && !slices.Contains(workspace.Folders, value) {
							workspace.Folders[i] = value
						}
					})
				}, trailing).Value(path).Disabled(req.busy).Transition(mobilePanelTransition)
				if !req.busy && len(workspace.Folders) > 1 {
					var commands []contextMenuCommand
					if index > 0 {
						commands = append(commands, contextMenuCommand{ID: "primary", Title: "设为主目录", Symbol: "checkmark.circle", run: promoteFolder})
					}
					commands = append(commands, contextMenuCommand{ID: "remove", Title: "移除目录", Symbol: "minus.circle", Destructive: true, run: removeFolder})
					menus.add(folder, path, contextMenuTarget{commands: commands})
				}
			}
			addDirectory := "添加附加目录"
			if len(workspace.Folders) == 0 {
				addDirectory = "添加主目录"
			}
			mobileRow(c, addDirectory, "", "", plusSymbol, func() {
				a.openDirectory(w, "", func(value string) {
					if editFolders() && !slices.Contains(workspace.Folders, value) {
						workspace.Folders = append(workspace.Folders, value)
					}
				})
			}).Disabled(req.busy)
			if !newWorkspace {
				mobileGroupHeading(c, "终端")
				terminalDir := workspacePrimaryFolder(workspace)
				if terminalDir == "" {
					terminalDir = workspacePrimaryFolder(current)
				}
				mobileRow(c, "打开终端", terminalDir, "", terminalSymbol, func() {
					a.openRemoteTerminalInDir(w, terminalDir)
				})
				mobileGroupHeading(c, "会话")
				mobileRow(c, "导入会话", "浏览该设备上的历史", "", filesSymbol, func() { a.openConversationImport(w, workspace) })
				mobileDetailRow(c.Key("archive-workspace"), "归档工作区", "", "归档工作区", filesSymbol, func() {
					a.confirmWorkspaceArchive(w, &req, current, func() { w.Pop() })
				}, nil).Disabled(req.busy || current.Archived || !a.canChangeWorkspaceArchive(current))
			}
			req.status(c)
		}
		if newWorkspace {
			mobilePageBody(c, func() {
				mobilePageContext(c, a.deviceName())
				general()
			}).DrawOver(publishDirectoryMenu)
			return
		}
		ui.Column(c).Fill().Background(palette(c).canvas).Children(func() {
			mobilePageContent(c.Key("workspace-header"), 8).Shrink(0).Children(func() {
				mobilePageContext(c, a.deviceName())
				mobileSegments(c, tabs, tab, func(next string) {
					tab = next
					if tab != "常规" {
						directoryMenu.publish(a, w, contextMenuFrame{}, ui.Rect{})
					}
				})
			})
			mobileSettingsPanel(c.Key("workspace-tabs"), tab, mobileSegmentIndex(tabs, tab), func() {
				switch tab {
				case "Worktree":
					a.mobileWorkspaceWorktreeTab(c, w, &workspace, worktree, req.busy)
				case "Skills":
					skills.workspaceView(a, c, w)
				case "MCP":
					tools.view(a, c, w)
				case "Hooks":
					hooks.workspaceView(a, c, w)
				default:
					mobilePageBody(c, general).DrawOver(publishDirectoryMenu)
				}
				if tab != "常规" && (req.busy || req.err != "") {
					mobileContent(c.Key("workspace-save-status"), contentMaxWidth).PaddingX(pageInset).Children(func() { req.status(c) })
				}
			})
		})
	})
	directoryMenu.listen(a, w)
	a.pushWithCommit(parent, w, "保存工作区", save)
}

func (a *mobileApp) openDirectory(parent *mygo.Window, initial string, accept func(string)) {
	req := mobileRequest{}
	current := domain.DirectoryPage{}
	var back []string
	var requested protocol.DirectoryQuery
	var retry func()
	var w *mygo.Window
	input := initial
	hidden := false
	direction := 1
	read := func(name string, offset, move int) {
		if req.busy {
			return
		}
		requested = protocol.DirectoryQuery{Path: name, Offset: offset, Hidden: hidden}
		apply := func(next domain.DirectoryPage) error {
			if offset > 0 {
				if next.Path != current.Path {
					return fmt.Errorf("远程目录已改变")
				}
				next.Entries = append(current.Entries, next.Entries...)
			} else if current.Path != "" && current.Path != next.Path {
				switch {
				case move < 0:
					back = back[:len(back)-1]
				default:
					back = append(back, current.Path)
				}
			}
			direction = 1
			if move < 0 || name == current.Parent {
				direction = -1
			}
			current, input = next, next.Path
			return nil
		}
		retry = func() { a.pageJob(w, &req, "device.directories", requested, decodePage(apply)) }
		if !a.preview {
			retry()
			return
		}
		if name == "" {
			name = "/Users/shinya/work"
		}
		next := domain.DirectoryPage{Path: name, Parent: filepath.Dir(name), Home: "/Users/shinya"}
		names := map[string][]string{"shinya": {"work"}, "work": {"Shioji", "Design tools", "archive"}, "Shioji": {"internal", "scripts", "docs"}}
		entries := names[filepath.Base(name)]
		if hidden {
			entries = append(slices.Clone(entries), ".config")
		}
		for _, child := range entries {
			next.Entries = append(next.Entries, domain.DirectoryEntry{Name: child, Path: filepath.Join(name, child)})
		}
		_ = apply(next)
		w.Invalidate()
	}
	w = a.page("选择远程目录", func(c *ui.Context) {
		p := palette(c)
		ui.Column(c).Fill().Background(p.canvas).Children(func() {
			mobilePageContent(c, 0).Children(func() {
				mobilePageContext(c, a.deviceName())
				ui.Row(c.Key("directory-controls")).FillWidth().AlignItems(ui.Center).Gap(2).Children(func() {
					iconButton(c.Key("previous"), "返回上一目录", backSymbol, inlineIconSize, func() {
						read(back[len(back)-1], 0, -1)
					}).Disabled(req.busy || len(back) == 0)
					iconButton(c.Key("parent"), "上一级目录", parentFolderSymbol, inlineIconSize, func() {
						read(current.Parent, 0, 1)
					}).Disabled(req.busy || current.Parent == "" || current.Parent == current.Path)
					iconButton(c.Key("home"), "用户目录", folderSymbol, inlineIconSize, func() {
						read(current.Home, 0, 1)
					}).Disabled(req.busy || current.Home == "" || current.Home == current.Path)
					goToPath := func() {
						if name := strings.TrimSpace(input); name != "" && name != current.Path {
							read(name, 0, 1)
						}
					}
					ui.TextInputBase(c.Key("path"), &input).Grow(1).MinWidth(0).MinHeight(mobileTapSize(c)).
						PaddingX(6).Font("monospace").FontSize(captionTextSize * c.Preferences().TextScale).Label("远程目录路径").
						Capitalize(ui.CapitalizeNone).Autocorrect(false).ReturnKey(ui.ReturnGo).OnSubmit(goToPath)
					if name := strings.TrimSpace(input); name != "" && name != current.Path {
						iconButton(c.Key("go-to-path"), "前往目录", rightSymbol, inlineIconSize, goToPath).
							Disabled(req.busy)
					}
				})
				toggle := hidden
				formRow(c.Key("hidden"), "显示隐藏文件夹", func() {
					mobileSwitch(c, "显示隐藏文件夹", &toggle, func() {
						hidden = toggle
						read(current.Path, 0, 0)
					}).Disabled(req.busy || current.Path == "")
				})
				req.status(c)
				if req.err != "" && retry != nil {
					action(c.Key("retry"), "重试", retry)
				}
			})
			ui.Box(c.Key("directory-stack")).FillWidth().Grow(1).Basis(0).MinHeight(0).Clip().Children(func() {
				list := ui.Scroll(c.Key("folder:" + current.Path)).Fill()
				if !c.Preferences().ReduceMotion {
					list.Transition(ui.ElementTransition{Duration: mobileTabDuration, Ease: ui.EaseOut,
						Enter: &ui.Motion{XPercent: float32(direction) * 100, Opacity: 1},
						Exit:  &ui.Motion{XPercent: float32(-direction) * 100, Opacity: 1}})
				}
				list.Children(func() {
					mobileContent(c, contentMaxWidth).Padding(0, pageInset, pageInset).Children(func() {
						for _, entry := range current.Entries {
							mobileRow(c.Key(entry.Path), entry.Name, "", "", folderSymbol, func() { read(entry.Path, 0, 1) }).Disabled(req.busy)
						}
						if current.Path != "" && len(current.Entries) == 0 && !req.busy && req.err == "" {
							mobileMessage(c, "此目录为空，仍可选择。")
						}
						if current.More {
							action(c, "加载更多", func() { read(current.Path, current.Next, 0) }).Disabled(req.busy)
						}
					})
				})
			})
			mobilePageFooter(c, func() {
				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
					secondaryAction(c, "取消", w.Pop)
					primaryAction(c, "选择此目录", func() {
						accept(current.Path)
						parent.Invalidate()
						w.Pop()
					}).Disabled(current.Path == "" || req.busy || req.err != "")
				})
			})
		})
	})
	read(initial, 0, 0)
	a.pushNative(parent, w)
}

func readinessName(state domain.ReadinessState) string {
	switch state {
	case domain.RuntimeReady:
		return "就绪"
	case domain.RuntimeRefreshing:
		return "正在检查"
	case domain.RuntimeUnavailable:
		return "不可用"
	default:
		return "待核对"
	}
}
