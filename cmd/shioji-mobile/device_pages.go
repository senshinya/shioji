//go:build ios || android

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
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
	w = a.page(a.deviceName(), func() {
		mobilePageBody(func() {
			a.drawDeviceDetailBody(w)
		})
	})
	if deviceID != "" && a.splitRoot().savedDevice(deviceID).Endpoint.DeviceID == deviceID {
		mygo.SetBarItems(w, mygo.BarItem{Title: "编辑设备", Icon: toolbarImage(pencilSymbol), OnClick: func() {
			if a.pageCurrent(w) && a.endpoint.DeviceID == deviceID {
				a.openDeviceAppearance(w, deviceID)
			}
		}})
	}
	a.pushNative(parent, w)
}

func (a *mobileApp) drawDeviceDetailBody(parent *mygo.Window) {
	var retention, background mobileRequest
	type detailState struct {
		connection                                mobileConnectionPresentation
		endpoint                                  mobileclient.Endpoint
		problem, readiness, worker, build, paused string
		minor                                     int
		connected, pending                        bool
	}
	c := ui.Current()
	ui.DynamicOn(func() detailState {
		a.signals().devicesRev.Get()
		state := detailState{connection: a.connectionPresentation(), endpoint: a.activeEndpoint(), connected: a.model.Connected,
			problem: a.model.ConnectionError, readiness: string(a.model.Readiness.State), minor: a.model.WorkerMinor, pending: a.agentReadinessPending()}
		if state.endpoint.RelayID != "" && !state.connected {
			for _, path := range a.model.DevicePaths {
				if path.ID == state.endpoint.RouteID() && path.Error != "" {
					state.problem = app.RelayMessage(path.Error)
				}
			}
		}
		if state.connection.tailnet == deviceTailnetPaused {
			state.paused = a.tailnetPausedRowLabel()
		}
		if service := a.model.WorkerService; service != nil {
			if service.Phase != app.WorkerCurrent {
				state.worker = service.Label()
			}
			if service.Build != nil {
				state.build = app.WorkerBuildLabel(service.Build)
			}
		}
		return state
	}, func(state detailState) {
		mobileSection("连接")
		connection := state.connection
		phase := connection.phase
		status, statusInk := mobileConnectionLabel(phase), mobilePalette.secondary
		diagnostic := mobileclient.RedactOperationDiagnostics(a.model.ConnectionError)
		if connection.recovering() {
			diagnostic = ""
		}
		if phase == app.ConnectionIdle {
			status, statusInk = "已连接", mobilePalette.active
			diagnostic = ""
		} else if phase == app.ConnectionWorkerUnavailable {
			status, statusInk = "仅 SSH", mobilePalette.warning
			diagnostic = ""
		} else if !a.model.Connected {
			switch connection.tailnet {
			case deviceTailnetStarting:
				status, statusInk = "等待网络", mobilePalette.secondary
				diagnostic = "内置 Tailnet 正在启动，就绪后自动连接"
			case deviceTailnetPaused:
				status, statusInk = a.tailnetPausedRowLabel(), mobilePalette.warning
				diagnostic = "前往 Tailnet 恢复连接后可重新访问此设备"
			}
		}
		if state.endpoint.RelayID != "" && !state.connected && state.problem != "" && connection.tailnet != deviceTailnetPaused && connection.tailnet != deviceTailnetStarting {
			diagnostic = app.RelayMessage(state.problem)
		}
		if id := a.endpoint.DeviceID; id != "" && diagnostic == "" {
			diagnostic = "设备 ID  " + id
		}
		mobileDetailRow("连接状态", diagnostic, "连接状态", infoSymbol, nil, func() {
			oneLine(status, 13, statusInk)
		})
		endpoint := state.endpoint
		if endpoint.RelayID != "" {
			a.relayScene(endpoint)
			if !state.connected && a.controller != nil {
				mobileRow("重新检测", "", "", linkSymbol, func() {
					if a.controller != nil {
						a.controller.WakeRoutes()
						a.controller.WakeConnect()
					}
				})
			}
		}
		transportLive := a.model.Connected || phase == app.ConnectionWorkerUnavailable
		ui.DynamicOn(func() mobileDeviceRouteDisplay {
			a.signals().devicesRev.Get()
			a.signals().timingRev.Get()
			return a.deviceRouteDisplay(endpoint, a.activeDeviceTiming(endpoint.RouteID()), transportLive, c.Now())
		}, func(route mobileDeviceRouteDisplay) {
			if endpoint.RelayID == "" && endpoint.TailnetPeerID != "" {
				devicePathRow("当前线路", route.summary())
				devicePathRow("连接方式", route.tailnet.Mode)
				if route.tailnet.Region != "" {
					devicePathRow("DERP 区域", route.tailnet.Region)
				}
			} else {
				devicePathRow("当前线路", route.name)
				latency := route.latency
				if latency == "" {
					latency = "尚未测得"
				}
				latencyLabel := "往返延迟"
				if endpoint.RelayID != "" {
					latencyLabel = "端到端延迟"
				}
				mobileRow(latencyLabel, "", latency, clockSymbol, nil)
			}
		})
		host := ""
		if endpoint.RelayID == "" {
			host = deviceHost(endpoint)
		} else {
			mobileRow("中转设备", "", endpoint.RelayName, deviceSymbol, func() {
				if via := a.poolDevice(endpoint.RelayID); via != nil {
					via.openDevice(parent)
				} else {
					a.openDevicePaths(parent)
				}
			})
		}
		mobileDetailRow("管理连接", "", "管理连接", linkSymbol, func() { a.openDevicePaths(parent) }, func() {
			if host != "" {
				oneLine(host, 13, mobilePalette.secondary).Style(s.MaxWidth(s.Percent(58))).PassThrough(true)
			}
		})

		mobileGroupHeading("常规")
		if endpoint.RelayID == "" {
			a.workerBackgroundControls(parent, &background, endpoint)
		}
		a.deviceArchiveRetention(parent, &retention)

		mobileGroupHeading("执行服务")
		workerStatus := status
		if phase == app.ConnectionWorkerUnavailable {
			workerStatus = "未运行"
		}
		if state.worker != "" {
			workerStatus = state.worker
		}
		var manageWorker func()
		if endpoint.RelayID == "" {
			manageWorker = func() { a.openWorker(parent) }
		}
		mobileRow("Shioji Worker", state.build, workerStatus, serverSymbol, manageWorker)
		if a.model.WorkerMinor >= protocol.AgentProfileMinor {
			mobileRow("Profile", "", "", mobileHarnessSymbol("profile-sliders"), func() {
				a.openRemoteAgents(parent)
			}).Key("device-profiles")
		} else {
			agentStatus := readinessName(a.model.Readiness.State)
			if phase == app.ConnectionWorkerUnavailable {
				agentStatus = "不可用"
			} else if a.agentSetupNeedsPreparation() {
				agentStatus = "执行服务需要更新"
			} else if a.agentReadinessPending() && (a.model.Connected || a.controller != nil && isMobileTransientPhase(phase)) {
				agentStatus = "正在检查"
			}
			mobileRow("远程 Agent", "", agentStatus, terminalSymbol, func() {
				if a.agentSetupNeedsPreparation() {
					a.openWorker(parent)
					return
				}
				a.openRemoteAgents(parent)
			})
		}
		if a.model.WorkerMinor >= protocol.OrchestrationMinor {
			mobileRow("团队剧本", "", "", layersSymbol, func() {
				a.openDeviceTeamSkills(parent)
			})
		}
		mobileRow("额度", "", "", layersSymbol, func() { a.openQuotas(parent) })
		if a.model.WorkerMinor >= protocol.ArtideckMinor {
			mobileRow("Artideck", "", "", layersSymbol, func() {
				a.openDeviceArtideck(parent)
			})
		}
		if a.model.WorkerMinor >= protocol.PluginMinor {
			mobileRow("插件", "", "", layersSymbol, func() { a.openPlugins(parent) })
		}
		mobileGroupHeading("设备工具")
		if endpoint.RelayID == "" {
			terminalRouteLabel := "直连"
			if endpoint.TailnetPeerID != "" {
				terminalRouteLabel = "Tailnet"
			}
			mobileRow("远程终端", "", terminalRouteLabel, terminalSymbol, func() {
				a.openRemoteTerminal(parent)
			})
		}
		mobileRow("设备诊断", "", "", infoSymbol, func() { a.openDeviceHealth(parent) })
	})
	a.deviceStorageView(parent)

	mobileGroupHeading("工作区")
	ui.For(func() []domain.Workspace {
		a.signals().devicesRev.Get()
		a.signals().sessionsRev.Get()
		return a.model.Snapshot.Workspaces
	}, func(ws domain.Workspace) string { return ws.ID }, func(ws domain.Workspace) {
		if ws.Archived {
			return
		}
		mobileRow(ws.Name, "", "", folderSymbol, func() { a.openWorkspace(parent, ws) }).Key("ws-" + ws.ID)
	})
	mobileRow("新建工作区", "", "", folderSymbol, func() { a.openWorkspace(parent, domain.Workspace{}) })
	mobileGroupHeading("自动化")
	mobileRow("定时任务", "", "", clockSymbol, func() { a.openSchedules(parent, a.endpoint.DeviceID) })
}

func (a *mobileApp) openDevicePaths(parent *mygo.Window) {
	deviceID := a.endpoint.DeviceID
	var menu mobileContextMenu
	confirmingSig := ui.NewSignal(false)
	removedSig := ui.NewSignal(false)
	problemSig := ui.NewSignal("")
	var w *mygo.Window
	remove := func(endpoint mobileclient.Endpoint) {
		if confirmingSig.Get() || !a.pageCurrent(w) || a.endpoint.DeviceID != deviceID {
			return
		}
		confirmingSig.Set(true)
		problemSig.Set("")
		controller := a.controller
		ctx, cancel := context.WithCancel(context.Background())
		unregister := w.OnClosed(cancel)
		detail := endpoint.User + " · " + endpoint.Address
		if endpoint.RelayID != "" {
			detail = "经 " + endpoint.RelayName
		}
		args := map[string]any{"window": w.NativeHandle(), "title": "移除此连接？", "detail": detail}
		go func() {
			defer cancel()
			var accepted bool
			err := uikit.Call(ctx, "confirmDevicePathRemoval", args, &accepted)
			a.post(func() {
				unregister()
				confirmingSig.Set(false)
				if !a.pageCurrent(w) || a.endpoint.DeviceID != deviceID || a.controller != controller {
					return
				}
				if err == nil && accepted {
					err = a.removeDevicePath(deviceID, endpoint.RouteID())
					if err == nil {
						removedSig.Set(true)
						parent.SetTitle(a.deviceName())
					}
				}
				if err != nil {
					problemSig.Set(friendlyMobileError(err.Error()))
				}
			})
		}()
	}
	w = a.page("连接路径", func() {
		a.capturePost()
		c := ui.Current()
		ui.Watch(removedSig.Get, func(next, _ bool) {
			if next {
				c.AddToast(ui.Toast{ID: "device-path-removed", Title: "连接已移除", Timeout: 2500 * time.Millisecond})
				removedSig.Set(false)
			}
		})
		ui.Dynamic(func() {
			_ = a.signals().devicesRev.Get()
			confirming := confirmingSig.Get()
			problem := problemSig.Get()
			frame := contextMenuFrame{zoom: c.Zoom()}
			mobilePageWithFooter(func() {
				mobilePageContext(a.deviceName())
				if problem != "" {
					label(problem, captionTextSize, mobilePalette.warning).Role(ui.RoleStatus).Style(s.Padding(6, 0))
				}
				for _, endpoint := range a.splitRoot().savedDevice(deviceID).Endpoints() {
					ep := endpoint
					route := ep.RouteID()
					method := "直接 SSH"
					if ep.TailnetPeerID != "" {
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
					description := ep.User + " · " + ep.Address
					if ep.RelayID != "" {
						method = "中转访问"
						description = "经 " + ep.RelayName
					}
					accessibilityName := method + "，" + description + "，" + state
					canRemove := !confirming && a.controller != nil && a.controller.CanRemoveAuthenticatedDevicePath(route)
					row := mobileDetailRow(method, description, accessibilityName, linkSymbol, func() {
						page := a.page(method, func() {
							ui.Dynamic(func() {
								_ = a.signals().devicesRev.Get()
								pc := ui.Current()
								mobilePageBody(func() {
									if ep.RelayID != "" {
										a.relayScene(ep)
										devicePathRow("中转设备", ep.RelayName)
										devicePathRow("目标设备", a.deviceName())
										return
									}
									mobilePageContext(ep.Address, ep.User)
									if ep.TailnetPeerID != "" {
										observed := a.tailnetObservation(ep, true, pc.Now())
										devicePathRow("路径", observed.Path)
										mobileRow("往返延迟", "", observed.Latency, clockSymbol, nil)
									}
									mobileSection("主机公钥指纹")
									label(ep.HostFingerprint, captionTextSize, mobilePalette.secondary).Style(s.Font("monospace")).Selectable()
									mobileGroupHeading("执行服务路径")
									label(ep.WorkerPath, captionTextSize, mobilePalette.secondary).Style(s.Font("monospace")).Selectable()
								})
							})
						})
						a.pushNative(w, page)
					}, func() {
						label(state, captionTextSize, mobilePalette.secondary)
						if canRemove {
							frame.exclude(iconButton("移除连接："+ep.Address, trashSymbol, 16, func() {
								remove(ep)
							}).Key("rm-" + route))
						}
					}).Key("path-" + route)
					frame.add(row, route, contextMenuTarget{commands: []contextMenuCommand{{
						ID: "remove-path", Title: "移除此连接", Symbol: "trash", Destructive: true,
						Disabled: !canRemove,
						run:      func() { remove(ep) },
					}}})
				}
			}, func() {
				primaryAction("添加连接路径", func() {
					a.openPair(w, mobileclient.Endpoint{DeviceID: a.endpoint.DeviceID, User: a.activeEndpoint().User})
				})
			}).DrawOver(func(_ *ui.Painter, viewport ui.Rect) { menu.publish(a, w, frame, viewport) })
		})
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

func devicePathRow(title, path string) {
	mobileDetailRow(title, "", title, branchSymbol, nil, func() {
		label(path, 13, mobilePalette.secondary).Style(s.MaxWidth(s.Percent(65)), s.MaxLines(2), s.Ellipsis("…"))
	})
}

func (a *mobileApp) agentSetupNeedsPreparation() bool {
	return a.model.Connected && a.model.WorkerMinor > 0 && a.model.WorkerMinor < app.AgentSetupWorkerMinor
}

func (a *mobileApp) openWorker(parent *mygo.Window) {
	var w *mygo.Window
	var stop context.CancelFunc
	req := mobileRequest{}
	w = a.page("执行服务", func() {
		a.capturePost()
		ui.Dynamic(func() {
			_ = a.signals().devicesRev.Get()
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
				state, detail = "执行服务需要更新", "请更新目标设备上的执行服务后重新检查。"
			}
			workerSetupView(a.deviceName(), scope, state, detail, &req, func() {
				if service := a.model.WorkerService; service != nil && service.Build != nil {
					mobileRow("当前构建", "", app.WorkerBuildLabel(service.Build), nil, nil)
					if a.model.Connected && !a.preview && service.Build.OS == "linux" && a.endpoint.LinuxArch == service.Build.Arch {
						_ = req.signal().Get()
						if service.Phase == app.WorkerAvailable && service.Available != nil {
							title, method := "空闲时更新", "$worker.update"
							if service.RequiresSchemaMigration() {
								title, method = "迁移数据并更新", "$worker.update.migrate"
							}
							action(title, func() {
								a.workerServiceJob(w, &req, method, app.AuthenticatedWorkerConfirmation{SourceBuild: service.Build.BuildID, TargetBuild: service.Available.BuildID})
							}).Disabled(req.busy)
						} else if service.Phase == app.WorkerWaiting || service.Phase == app.WorkerUpdating || service.Phase == app.WorkerPreparing {
							mobileMessage(service.Label())
						} else {
							action("检查执行服务更新", func() {
								ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
								stop = cancel
								controller, epoch, arch := a.controller, a.model.ConnectionEpoch, service.Build.Arch
								req.busy, req.err = true, ""
								req.bump()
								go func() {
									defer cancel()
									candidate, err := mobileclient.LinuxCandidate(ctx, arch)
									mygo.RunOnMain(func() {
										req.busy = false
										if !a.pageCurrent(w) {
											return
										}
										if controller != a.controller || epoch != a.model.ConnectionEpoch {
											req.err = "连接已变化，请重新检查"
										} else if err != nil {
											req.err = err.Error()
										} else {
											a.workerServiceJob(w, &req, "$worker.check", candidate)
										}
										req.bump()
									})
								}()
							}).Disabled(req.busy)
							if service.Available != nil || service.Message != "" {
								mobileMessage(service.Label() + " " + service.Message)
							}
						}
					}
				}
			}, func() {
				if a.model.Connected && !requiresPreparation {
					primaryAction("配置远程 Agent", func() { a.openRemoteAgents(w) })
				} else {
					actionTitle := "检查连接"
					if a.connectionPhase() == app.ConnectionWorkerUnavailable {
						actionTitle = "检查服务"
					}
					if requiresPreparation {
						actionTitle = "重新检查"
					}
					primaryAction(actionTitle, func() {
						stop = a.runWorkerSetup(w, a.activeEndpoint(), "", &req, func(verified mobileclient.Endpoint, _ *transport.WorkerInfo) {
							if _, err := a.enrollDevice(verified); err != nil {
								req.err = friendlyMobileError(err.Error())
							}
						})
					}).Disabled(a.preview || a.endpoint.Address == "" || req.busy)
				}
			})
		})
	})
	w.OnClosed(func() {
		if stop != nil {
			stop()
		}
	})
	a.pushNative(parent, w)
}

func deviceLoadRow(title, subtitle, value string, icon *ui.SVG) ui.Element {
	return mobileRowContent(ui.Row().Style(s.MinHeight(func() float32 { return max(formRowHeight, mobileTapSize()) })), title, subtitle, icon, false, func() {
		oneLine(value, 13, mobilePalette.secondary).Style(s.NoShrink(true))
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
	revSig := ui.NewSignal(uint64(0))
	bump := func() { revSig.Update(func(v uint64) uint64 { return v + 1 }) }
	var checkAfter time.Time
	var w *mygo.Window
	accept := decodePage(func(in domain.DeviceHealth) error {
		if in.DeviceID != device || in.DeviceID != a.model.Snapshot.DeviceID {
			return fmt.Errorf("诊断结果来自其他设备")
		}
		a.model.SetDeviceHealth(in, time.Now())
		bump()
		return nil
	})
	w = a.page("设备诊断", func() {
		a.capturePost()
		mobilePageBody(func() {
			ui.Dynamic(func() {
				_ = a.signals().devicesRev.Get()
				_ = revSig.Get()
				c := ui.Current()
				m := a.model
				current := m.DeviceHealth
				if current != nil && current.DeviceID == device {
					report = current
				}
				now := c.Now()
				fresh := a.preview || current != nil && current == report && m.Connected &&
					!current.ObservedAt.After(now) && now.Sub(current.ObservedAt) < 8*time.Second
				if fresh && !a.preview {
					if wait := current.ObservedAt.Add(8 * time.Second).Sub(now); wait > 0 {
						cancel := c.After(wait, bump)
						ui.OnCleanup(cancel)
					}
				}
				scope := a.connectionName()
				phase := a.connectionPhase()
				transportLive := m.Connected || phase == app.ConnectionWorkerUnavailable
				if observed := a.tailnetObservation(a.activeEndpoint(), transportLive, now); observed.Measured {
					scope += " · " + observed.Latency
				}
				mobilePageContext(a.deviceName(), scope)
				mobileSection("当前负载")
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
				deviceLoadRow("CPU", "", cpu, processorSymbol).Key("load-cpu")
				mobileDeviceLoadChart("CPU", samples, now, false, fresh).Key("chart-cpu")
				deviceLoadRow("内存", total, used, memorySymbol).Key("load-memory")
				mobileDeviceLoadChart("内存", samples, now, true, fresh).Key("chart-memory")
				if report != nil {
					if !fresh {
						if phase == app.ConnectionWorkerUnavailable {
							mobileMessage("服务未就绪 · 上次采样")
						} else {
							mobileMessage("上次采样")
						}
					}
					state := report.KeepAwake
					if state.Available {
						enabledSig := ui.NewSignal(state.Enabled)
						checking := !checkAfter.IsZero() && !report.ObservedAt.After(checkAfter)
						change := func() {
							enabled := enabledSig.Get()
							if a.preview {
								report.KeepAwake.Enabled = enabled
								bump()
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
								bump()
								return err
							})
						}
						formRow("保持唤醒", func() {
							mobileSwitch("保持唤醒", enabledSig, change).Disabled(!fresh || req.busy || checking)
						}).Key("keep-awake")
					}
					if state.Error != "" {
						mobileMessage(state.Error)
					}
				}
			})
			ui.Dynamic(func() {
				_ = a.signals().devicesRev.Get()
				_ = revSig.Get()
				phase := a.connectionPhase()
				mobileGroupHeading("服务")
				workerDetail, workerStatus := "", "未连接"
				if a.model.Connected {
					workerStatus = "已连接"
				} else if phase == app.ConnectionWorkerUnavailable {
					workerStatus = "未运行"
				} else if labelText := mobileConnectionLabel(phase); labelText != "" {
					workerStatus = labelText
				}
				if a.preview {
					workerDetail, workerStatus = "协议 2.60", "已连接"
				} else if service := a.model.WorkerService; service != nil {
					workerDetail, workerStatus = app.WorkerBuildLabel(service.Build), service.Label()
				} else if a.model.WorkerMinor != 0 {
					workerDetail = fmt.Sprintf("协议 2.%d", a.model.WorkerMinor)
				}
				mobileRow("执行服务", workerDetail, workerStatus, serverSymbol, nil)
				if a.model.Connected || a.preview {
					agentStatus := readinessName(a.model.Readiness.State)
					if !a.preview && a.agentReadinessPending() {
						agentStatus = "正在检查"
					}
					mobileRow("Agent 就绪状态", "", agentStatus, infoSymbol, nil)
				}
				mobileRow("查看执行服务", "", "", serverSymbol, func() {
					a.openWorker(w)
				})
				req.status()
			})
		})
	})
	a.pushNative(parent, w)
}

func mobileDeviceLoadChart(title string, samples []domain.DeviceLoad, at time.Time, memory, fresh bool) ui.Element {
	lines := app.DeviceLoadSegments(samples, at, memory)
	color := mobilePalette.secondary
	if !fresh {
		color = color.Alpha(.45)
	}
	return ui.Box().Style(s.Width(s.Fill), s.Height(46), s.Margin(0, 0, 8)).Role(ui.RoleImage).Label(title + " 负载折线图").
		Draw(func(painter *ui.Painter, r ui.Rect) {
			for _, fraction := range []float32{0, .5, 1} {
				y := r.Y + 2 + (r.H-4)*fraction
				painter.Line(r.X, y, r.X+r.W, y, .5, mobilePalette.line)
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
	revSig := ui.NewSignal(uint64(0))
	bump := func() { revSig.Update(func(v uint64) uint64 { return v + 1 }) }
	var w *mygo.Window
	load := func() {
		epoch := a.model.ConnectionEpoch
		requestedEpoch = epoch
		a.pageJob(w, &req, "runtime.catalog", nil, decodePage(func(r domain.Readiness) error {
			if a.model.ConnectionEpoch == epoch {
				r = redactRuntimeReadiness(r)
				refreshed, catalogEpoch = &r, epoch
			}
			bump()
			return nil
		}))
		bump()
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
				bump()
				return nil
			}))
		bump()
	}
	title := "远程 Agent"
	if a.model.WorkerMinor >= protocol.AgentProfileMinor {
		title = "Profile"
	}
	w = a.page(title, func() {
		a.capturePost()
		maybeLoad := func() {
			m := a.model
			if w != nil && !a.preview && !req.busy && m.Connected && m.ConnectionEpoch != "" && requestedEpoch != m.ConnectionEpoch {
				load()
			}
		}
		ui.Watch(a.signals().devicesRev.Get, func(_, _ uint64) { maybeLoad() })
		a.post(maybeLoad)

		scroll := mobilePageBody(func() {
			ui.Dynamic(func() {
				_ = a.signals().devicesRev.Get()
				_ = revSig.Get()
				m := a.model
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
						ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
							action("新增 Profile", func() {
								a.openCreateAgentProfile(w, providers, func(result protocol.AgentSetupResult) {
									current := redactRuntimeReadiness(domain.Readiness{Harnesses: result.Catalog})
									refreshed = &current
									result.Readiness.Sessions = m.Readiness.Sessions
									m.Readiness = redactRuntimeReadiness(result.Readiness)
									a.refresh()
									bump()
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
								bump()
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
						if picture := app.AgentProfileIconImage(agent.Icon); picture != nil {
							button := mobileButton(agent.Name, open).Key(agent.ID).Style(s.MinHeight(func() float32 { return max(contentRowHeight, mobileTapSize()) }))
							mobileRowContent(button, agent.Name, detail, nil, true, func() {
								if status != "" {
									oneLine(status, 13, mobilePalette.secondary).PassThrough(true)
								}
							}, ui.NewBitmap(picture))
						} else {
							mobileRow(agent.Name, detail, status, symbol, open).Key(agent.ID)
						}
						continue
					}
					if m.WorkerMinor < protocol.RuntimeAgentSelectionMinor {
						mobileRow(agent.Name, "", status, symbol, open).Key(agent.ID)
						continue
					}
					enabledSig := ui.NewSignal(enabled)
					ui.Row().Key(agent.ID).Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Box().Style(s.Position(s.Absolute), s.Height(1), s.Left(30), s.Right(0), s.Bottom(0), s.Background(mobilePalette.line)).PassThrough(true)
						detail := ui.ButtonBase().Key("details").Style(s.MinHeight(func() float32 { return max(contentRowHeight, mobileTapSize()) }), s.Grow(1), s.MinWidth(0)).
							Role(ui.RoleButton).Label(agent.Name).Value(status).OnClick(open)
						mobileRowContent(detail, agent.Name, status, symbol, false, nil)
						mobileSwitch("启用 "+agent.Name, enabledSig, func() { change(agent.ID, enabledSig.Get()) }).
							Disabled(req.busy || !m.Connected || catalogEpoch == "" || catalogEpoch != m.ConnectionEpoch || agent.Installation == nil)
						ui.Icon(rightSymbol).Style(s.Width(13), s.Height(13), s.TextColor(mobilePalette.secondary)).PassThrough(true)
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
					mobileMessage(message)
				}
				if m.Connected && m.WorkerMinor > 0 && m.WorkerMinor < protocol.RuntimeAgentSelectionMinor {
					mobileMessage("更新设备执行服务后可启用或停用 Agent")
				}
				action("刷新 Agent", load).Disabled(req.busy || !a.model.Connected)
				req.status()
			})
		})
		mobilePullToRefresh(scroll, func() bool {
			_ = revSig.Get()
			return req.busy
		}, func() {
			if !a.preview && a.model.Connected {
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
	revSig := ui.NewSignal(uint64(0))
	bump := func() { revSig.Update(func(v uint64) uint64 { return v + 1 }) }
	tabSig := ui.NewSignal(tab)
	confirmDeleteSig := ui.NewSignal(false)
	acceptSettings := func(next protocol.RuntimeSettings) {
		settings.accept(next)
		if agent.Installation != nil {
			installation := *agent.Installation
			installation.Override, installation.Executable = next.Override, next.Executable
			agent.Installation = &installation
		}
		bump()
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
					bump()
					return nil
				}
				if previous.Revision != "" || previous.Override != next.Override {
					settings.stale = true
					bump()
					return fmt.Errorf("设备上的运行设置已更新，草稿已保留")
				}
				keepPath = true
			}
			acceptSettings(next)
			if keepPath {
				settings.path = path
			}
			bump()
			return nil
		}))
		bump()
	}
	applyAgent := func(r domain.Readiness) bool {
		for _, next := range r.Harnesses {
			if next.ID == agent.ID {
				agent = redactRuntimeEnvironment(next)
				delete(a.agentSignIns, agent.ID)
				bump()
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
		bump()
		return nil
	})
	save := func() {
		if usesRuntimeSettings() {
			a.saveRuntimeSettings(w, &req, agent.ID, settings, acceptSettings)
			bump()
			return
		}
		a.pageJob(w, &req, "runtime.configure", protocol.RuntimeConfiguration{HarnessID: agent.ID, Executable: strings.TrimSpace(settings.path)},
			func(data json.RawMessage) error {
				err := applyReadiness(data)
				if err == nil {
					settings.base.Override = strings.TrimSpace(settings.path)
				}
				bump()
				return err
			})
		bump()
	}
	refetch := func() {
		accountEpoch = a.model.ConnectionEpoch
		a.pageJob(w, &req, "runtime.check", protocol.RuntimeConfiguration{HarnessID: agent.ID, RefreshModels: tabSig.Peek() == "模型"}, applyReadiness)
		bump()
	}
	title := agent.Name
	if title == "" {
		title = agent.ID
	}
	w = a.page(title, func() {
		a.capturePost()
		maybeLoad := func() {
			current := a.signedInAgent(agent)
			configured := current.Installation != nil && current.Installation.Configurable
			modern := usesRuntimeSettings()
			epoch := a.model.ConnectionEpoch
			if w != nil && modern && configured && !req.busy && a.model.Connected && epoch != "" && settingsEpoch != epoch {
				loadSettings(false)
			}
			if w != nil && !a.preview && tabSig.Get() == "常规" && !req.busy && a.model.Connected && epoch != "" &&
				current.Account == nil && current.Installation != nil && accountEpoch != epoch {
				refetch()
			}
		}
		device := ui.NewMemo(func() agentFormState { return a.agentFormState(agent.ID) })
		// Track only the selected Profile while this page is open. A status poll
		// must not replace a native settings draft or a newer manual result.
		ui.WatchFunc(func() domain.HarnessInfo {
			a.signals().devicesRev.Get()
			if a.model.Snapshot.DeviceID == draftKey[0] {
				for _, h := range a.model.Readiness.Harnesses {
					if h.ID == agent.ID {
						return h
					}
				}
			}
			return domain.HarnessInfo{}
		}, func(h, _ domain.HarnessInfo) {
			if h.ID != "" {
				agent.Models, agent.ModelRefresh, agent.State, agent.Error = h.Models, h.ModelRefresh, h.State, h.Error
				bump()
			}
		}, func(x, y domain.HarnessInfo) bool { return reflect.DeepEqual(x, y) })
		type agentSyncKey struct {
			device agentFormState
			tab    string
		}
		ui.Watch(func() agentSyncKey {
			return agentSyncKey{device: device.Get(), tab: tabSig.Get()}
		}, func(_, _ agentSyncKey) { maybeLoad() })
		a.post(maybeLoad)
		requestModels := func() {
			if !a.preview && a.controller != nil && a.model.Connected && a.model.Snapshot.DeviceID == draftKey[0] && tabSig.Peek() == "模型" && agent.Configured {
				job := app.ModelRefreshJob("", agent.ID)
				job.ConnectionEpoch = a.model.ConnectionEpoch
				a.controller.Do(job)
			}
		}
		ui.Watch(tabSig.Get, func(_, _ string) { requestModels() })

		renderFooter := func(activeTab string) func() {
			current := a.signedInAgent(agent)
			attempt := a.agentSignIns[agent.ID]
			authBusy := attempt != nil && attempt.status.Phase.Active()
			configured := current.Installation != nil && current.Installation.Configurable
			modern := usesRuntimeSettings()
			unsaved := configured && settings.changed()
			blocked := req.busy || !a.model.Connected || a.model.WorkerMinor < 16
			settingsBlocked := blocked || authBusy || modern && (settings.base.Revision == "" || settings.stale)
			apiSetup := activeTab == "常规" && account.selected(agentMobileSignInMethods(current, a.model.WorkerMinor)) == domain.SignInAPI &&
				(current.Account == nil || current.Account.Mode != "api" || account.reauthorize)
			saved := modern && settings.saved && !settings.changed() && req.err == ""
			connect := apiSetup && !unsaved
			canShowSave := configured && (unsaved || activeTab == "高级")
			if !(req.busy || req.err != "" || modern && settings.stale || saved || connect || canShowSave) {
				return nil
			}
			return func() {
				req.status()
				if modern && settings.stale {
					action("放弃修改并重新读取", func() { loadSettings(true) }).Style(s.AlignSelf(s.Start)).Disabled(blocked)
				} else if modern && settings.base.Revision == "" && req.err != "" {
					action("重新读取运行设置", func() { loadSettings(false) }).Style(s.AlignSelf(s.Start)).Disabled(blocked)
				}
				if saved {
					oneLine("已保存运行设置", captionTextSize, mobilePalette.secondary).Style(s.Padding(8, 0, 8, 0)).Role(ui.RoleStatus)
				}
				if connect {
					primaryAction("连接 API", func() { a.connectAgentAPI(current, &account); bump() }).
						Disabled(blocked || authBusy || !mobileAPICanConnect(current, &account))
				} else if canShowSave {
					if unsaved && (activeTab == "Skills" || activeTab == "MCP" || activeTab == "Hooks") {
						action("放弃未保存修改", func() {
							settings.accept(settings.base)
							req.err = ""
							bump()
						}).Style(s.AlignSelf(s.Start)).Disabled(blocked || authBusy)
					}
					primaryAction("保存", save).Disabled(settingsBlocked)
				}
			}
		}

		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(mobilePalette.canvas)).Children(func() {
			mobilePageContent(8).Key("agent-settings-header").Style(s.NoShrink(true)).Children(func() {
				mobilePageContext(a.deviceName())
				mobileSegments(tabs, tabSig.Get, func(value string) { tabSig.Set(value) })
			})
			mobileSettingsPanel(func() (string, int) {
				t := tabSig.Get()
				return t, mobileSegmentIndex(tabs, t)
			}, func(activeTab string) {
				tools.visible = activeTab == "MCP"
				switch activeTab {
				case "Skills":
					ui.Dynamic(func() {
						device.Get()
						_ = revSig.Get()
						current := a.signedInAgent(agent)
						configured := current.Installation != nil && current.Installation.Configurable
						unsaved := configured && settings.changed()
						skills.view(a, w, current, nil, unsaved || req.busy)
					})
				case "MCP":
					ui.Dynamic(func() {
						device.Get()
						_ = revSig.Get()
						current := a.signedInAgent(agent)
						configured := current.Installation != nil && current.Installation.Configurable
						unsaved := configured && settings.changed()
						tools.view(a, w, unsaved || req.busy)
					})
				case "Hooks":
					ui.Dynamic(func() {
						device.Get()
						_ = revSig.Get()
						current := a.signedInAgent(agent)
						configured := current.Installation != nil && current.Installation.Configurable
						unsaved := configured && settings.changed()
						hooks.view(a, w, current, nil, unsaved || req.busy)
					})
				default:
					ui.Dynamic(func() {
						device.Get()
						_ = revSig.Get()
						current := a.signedInAgent(agent)
						attempt := a.agentSignIns[agent.ID]
						authBusy := attempt != nil && attempt.status.Phase.Active()
						configured := current.Installation != nil && current.Installation.Configurable
						modern := usesRuntimeSettings()
						unsaved := configured && settings.changed()
						blocked := req.busy || !a.model.Connected || a.model.WorkerMinor < 16
						settingsBlocked := blocked || authBusy || modern && (settings.base.Revision == "" || settings.stale)
						footer := renderFooter(activeTab)
						mobilePageWithFooter(func() {
							switch activeTab {
							case "常规":
								if current.Profile != nil && domain.IsCustomAgent(current.Profile.HarnessID) {
									if a.model.WorkerMinor >= protocol.ProfileEditMinor {
										mobileRow("编辑 Profile", "", current.Name, nil, func() {
											a.editCustomProfile(w, current, func(result protocol.AgentSetupResult) {
												applyAgent(domain.Readiness{Harnesses: result.Catalog})
												if onReturn != nil {
													onReturn()
												}
											})
										}).Disabled(blocked || authBusy || unsaved)
									}
									formRow("图标", func() {
										mobileProfileIcon(current.Icon, blocked || authBusy, func(icon string) {
											in := protocol.ProfileIconInput{ID: current.ID, Previous: current.Profile.Icon, Icon: icon}
											a.pageJob(w, &req, "runtime.profile.icon", in, decodePage(func(out protocol.AgentSetupResult) error {
												if !out.Ready || !applyAgent(domain.Readiness{Harnesses: out.Catalog}) {
													return fmt.Errorf("设备未确认图标修改")
												}
												if onReturn != nil {
													onReturn()
												}
												bump()
												return nil
											}))
										})
									})
								}
								mobileSection("账户")
								a.agentAccountView(w, current, &account, blocked || unsaved, refetch, bump)
								if unsaved {
									mobileMessage("保存运行设置后可登录")
								}
								if current.Error != "" && !authBusy {
									mobileMessage(current.Error)
								}
								if mobileCanDeleteProfile(current, a.model.WorkerMinor) {
									mobileSection("管理")
									ui.Show(confirmDeleteSig.Get, func() {
										confirmMsg := "删除后将移除该 Profile 的隔离配置目录，不会删除历史会话记录。"
										if current.Profile == nil {
											confirmMsg = "移除后将不再在 Shioji 中使用此系统配置，不会删除目标设备上的原生配置目录与历史会话。"
										}
										mobileMessage(confirmMsg)
										ui.Row().Key("confirm-delete-profile-row").Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
											action("取消", func() { confirmDeleteSig.Set(false) }).Style(s.Grow(1)).Disabled(req.busy)
											action("确认删除", func() {
												epoch := a.model.ConnectionEpoch
												a.pageJob(w, &req, "runtime.profile.delete", protocol.ProfileDeleteInput{ID: current.ID}, decodePage(func(out protocol.AgentSetupResult) error {
													if a.model.ConnectionEpoch != epoch {
														return fmt.Errorf("连接已变化，请重新查看 Profile 列表")
													}
													confirmDeleteSig.Set(false)
													out.Readiness.Sessions = a.model.Readiness.Sessions
													a.model.Readiness = out.Readiness
													a.model.RefreshDevices()
													if onReturn != nil {
														onReturn()
													}
													w.Pop()
													return nil
												}))
											}).Style(s.Grow(1)).Disabled(blocked || authBusy)
										})
									}, func() {
										row := ui.ButtonBase().Key("delete-profile").Role(ui.RoleButton).Label("删除此 Profile").Disabled(blocked || authBusy).OnClick(func() {
											mygo.Haptics.Selection()
											confirmDeleteSig.Set(true)
										})
										applyRowPress(row)
										mobileRowContent(row.Style(s.MinHeight(func() float32 { return max(contentRowHeight, mobileTapSize()) })), "删除此 Profile", "", nil, false, nil)
									})
								}
							case "模型":
								a.agentModels(w, draftKey[0], current, req.busy || authBusy, refetch)
								if a.model.WorkerMinor >= protocol.ProfileEffortsMinor {
									mobileProfileEfforts(current, &effortModel, effortDrafts, blocked || authBusy, func(in protocol.ProfileEffortInput) {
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
											bump()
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
											bump()
											return nil
										}))
									})
								}
								if a.model.WorkerMinor >= protocol.ProfileContextWindowMinor {
									mobileProfileContextWindow(current, &effortModel, contextWindowDrafts, &contextWindowError, blocked || authBusy, func(in protocol.ProfileContextWindowInput) {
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
											bump()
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
											bump()
											return nil
										}))
									})
								}
								if modern && settings.base.Support.TitleModel {
									ui.Spacer().Style(s.Height(12))
									settings.titleModel(current.Models, settingsBlocked || current.State != domain.RuntimeReady || len(current.Models) == 0)
								}
							case "高级":
								mobileSection("启动")
								if install := current.Installation; install != nil {
									reportedPath := install.Executable
									if modern && settings.base.Revision != "" {
										reportedPath = settings.base.Executable
									}
									rowDivider(ui.Column().Style(s.Padding(10, 0), s.Gap(3)), mobilePalette.line).Children(func() {
										label("当前可执行文件", bodyTextSize, mobilePalette.ink)
										if reportedPath != "" {
											label(reportedPath, captionTextSize, mobilePalette.secondary).Style(s.Font("monospace")).Selectable()
										}
									})
									if install.Configurable {
										if current.Profile == nil {
											pathSig := a.stringSignal("agent-override-path:"+agent.ID, &settings.path)
											formField("覆盖路径", "自动发现", pathSig).Disabled(authBusy || req.busy)
										}
										if modern {
											a.runtimeSettingsFields(w, agent.ID, settings, authBusy || req.busy, bump)
										}
									}
								}
							}
						}, footer)
					})
				}
			}).Key("agent-settings-panel")
			ui.Dynamic(func() {
				device.Get()
				_ = revSig.Get()
				activeTab := tabSig.Get()
				current := a.signedInAgent(agent)
				configured := current.Installation != nil && current.Installation.Configurable
				unsaved := configured && settings.changed()
				if unsaved && (activeTab == "Skills" || activeTab == "MCP" || activeTab == "Hooks") {
					if footer := renderFooter(activeTab); footer != nil {
						mobilePageFooter(footer)
					}
				}
			})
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
	a.workspaceForm(parent, workspace, initialTab, initialWorktree, nil)
}

func (a *mobileApp) workspaceForm(parent *mygo.Window, workspace domain.Workspace, initialTab string, initialWorktree *mobileWorktreeState, picker *draftWorkspacePicker) {
	workspace.Folders = slices.Clone(workspace.Folders)
	originalPrimary := ""
	if len(workspace.Folders) > 0 {
		originalPrimary = workspace.Folders[0]
	}
	newWorkspace := workspace.ID == ""
	modal := picker != nil && picker.form == nil
	paired := picker != nil && !modal
	choosing := ui.NewSignal(paired)
	newName := ui.NewSignal("")
	title := "工作区设置"
	if newWorkspace {
		title = "新建工作区"
	}
	req := mobileRequest{}
	tab := initialTab
	if tab == "" {
		tab = "常规"
	}
	tabSig := ui.NewSignal(tab)
	revSig := ui.NewSignal(uint64(0))
	bump := func() { revSig.Update(func(v uint64) uint64 { return v + 1 }) }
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
		if picker != nil {
			if !picker.current() {
				picker.dismiss()
				return
			}
			workspace.Name = newName.Peek()
		}
		if len(workspace.Folders) == 0 || strings.TrimSpace(workspace.Name) == "" {
			req.err = "请填写名称并选择主目录"
			bump()
			return
		}
		draft := workspace
		draft.Name, draft.Folders = strings.TrimSpace(workspace.Name), slices.Clone(workspace.Folders)
		method, input := "workspace.update", any(draft)
		if newWorkspace {
			method, input = "workspace.create", protocol.WorkspaceInput{Name: draft.Name, Folders: draft.Folders}
		}
		if picker != nil && a.preview {
			if err := picker.created(a, domain.Workspace{ID: domain.NewID(), DeviceID: a.model.Snapshot.DeviceID, Name: draft.Name, Folders: draft.Folders}); err != nil {
				req.err = err.Error()
				bump()
			}
			return
		}
		epoch := a.model.ConnectionEpoch
		a.pageJob(w, &req, method, input, func(data json.RawMessage) error {
			if picker != nil {
				if epoch != a.model.ConnectionEpoch {
					return fmt.Errorf("设备已重连，请核对工作区列表")
				}
				var ws domain.Workspace
				if err := json.Unmarshal(data, &ws); err != nil {
					return err
				}
				return picker.created(a, ws)
			}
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
		bump()
	}
	if paired {
		title = "工作区"
	}
	w = a.page(title, func() {
		a.capturePost()
		c := ui.Current()
		var menus contextMenuFrame
		publishDirectoryMenu := func(_ *ui.Painter, bounds ui.Rect) { directoryMenu.publish(a, w, menus, bounds) }
		general := func() {
			nameSig := newName
			if picker == nil {
				nameSig = a.stringSignal("ws-name:"+workspace.ID, &workspace.Name)
			}
			formField("名称", "工作区名称", nameSig).Disabled(func() bool {
				_ = revSig.Get()
				return req.busy
			})
			ui.Dynamic(func() {
				_ = a.signals().devicesRev.Get()
				_ = revSig.Get()
				menus = contextMenuFrame{zoom: c.Zoom()}
				editFolders := func() bool { return !req.busy && tabSig.Get() == "常规" && a.pageCurrent(w) }
				current := a.workspace(workspace.ID)
				if git := a.model.GitStatuses["workspace:"+workspace.ID]; git.Applicable &&
					len(current.Folders) != 0 && len(workspace.Folders) != 0 && current.Folders[0] == workspace.Folders[0] {
					formRow("默认分支", func() {
						oneLine(git.DefaultBranch, 15, mobilePalette.secondary).Style(s.MaxWidth(s.Percent(58)))
					})
				}
				mobileGroupHeading("目录")
				for index, path := range workspace.Folders {
					idx, pth := index, path
					rowTitle := "附加目录"
					if idx == 0 {
						rowTitle = "主目录"
					}
					promoteFolder := func() {
						if i := slices.Index(workspace.Folders, pth); i > 0 && editFolders() {
							copy(workspace.Folders[1:i+1], workspace.Folders[:i])
							workspace.Folders[0] = pth
							bump()
						}
					}
					removeFolder := func() {
						if i := slices.Index(workspace.Folders, pth); i >= 0 && len(workspace.Folders) > 1 && editFolders() {
							workspace.Folders = slices.Delete(workspace.Folders, i, i+1)
							bump()
						}
					}
					var trailing func()
					if !req.busy && len(workspace.Folders) > 1 {
						trailing = func() {
							menus.exclude(iconButton("更多目录操作", moreSymbol, 16, nil).Key("more-" + pth).Menu(func(m *ui.Menu) {
								if idx > 0 {
									m.Item("设为主目录").OnClick(promoteFolder)
								}
								m.Item("移除目录").OnClick(removeFolder)
							}))
						}
					}
					folder := mobileDetailRow(rowTitle, pth, rowTitle, folderSymbol, func() {
						a.openDirectory(w, pth, func(value string) {
							if i := slices.Index(workspace.Folders, pth); i >= 0 && editFolders() && !slices.Contains(workspace.Folders, value) {
								workspace.Folders[i] = value
								bump()
							}
						})
					}, trailing).Key("folder-" + pth).Value(pth).Disabled(req.busy).Style(mobilePanelStyle)
					if !req.busy && len(workspace.Folders) > 1 {
						var commands []contextMenuCommand
						if idx > 0 {
							commands = append(commands, contextMenuCommand{ID: "primary", Title: "设为主目录", Symbol: "checkmark.circle", run: promoteFolder})
						}
						commands = append(commands, contextMenuCommand{ID: "remove", Title: "移除目录", Symbol: "minus.circle", Destructive: true, run: removeFolder})
						menus.add(folder, pth, contextMenuTarget{commands: commands})
					}
				}
				addDirectory := "添加附加目录"
				if len(workspace.Folders) == 0 {
					addDirectory = "添加主目录"
				}
				mobileRow(addDirectory, "", "", plusSymbol, func() {
					a.openDirectory(w, "", func(value string) {
						if editFolders() && !slices.Contains(workspace.Folders, value) {
							if picker != nil && len(workspace.Folders) == 0 && strings.TrimSpace(newName.Peek()) == "" && value != "/" {
								newName.Set(filepath.Base(value))
							}
							workspace.Folders = append(workspace.Folders, value)
							bump()
						}
					})
				}).Disabled(req.busy)
				if !newWorkspace {
					mobileGroupHeading("终端")
					terminalDir := workspacePrimaryFolder(workspace)
					if terminalDir == "" {
						terminalDir = workspacePrimaryFolder(current)
					}
					mobileRow("打开终端", terminalDir, "", terminalSymbol, func() {
						a.openRemoteTerminalInDir(w, terminalDir)
					})
					mobileGroupHeading("会话")
					mobileRow("导入会话", "浏览该设备上的历史", "", filesSymbol, func() { a.openConversationImport(w, workspace) })
					mobileDetailRow("归档工作区", "", "归档工作区", filesSymbol, func() {
						a.confirmWorkspaceArchive(w, &req, current, func() { w.Pop() })
					}, nil).Key("archive-workspace").Disabled(req.busy || current.Archived || !a.canChangeWorkspaceArchive(current))
				}
				req.status()
			})
		}
		if picker != nil {
			cannotCreate := func() bool {
				revSig.Get()
				a.signals().devicesRev.Get()
				return req.busy || !a.model.Connected || a.connectionPhase() != app.ConnectionIdle || len(workspace.Folders) == 0 || strings.TrimSpace(newName.Get()) == ""
			}
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				if modal {
					picker.header(title, func() {
						mobileHeaderButton("创建工作区", checkSymbol, save).Disabled(cannotCreate)
					})
				}
				connection := ui.NewMemo(func() mobileConnectionPresentation {
					a.signals().devicesRev.Get()
					return a.connectionPresentation()
				})
				ui.Dynamic(func() {
					connection.Get()
					if !a.model.Connected || a.connectionPhase() != app.ConnectionIdle {
						mobilePageBody(func() {
							mobilePageContext(a.deviceName())
							mobileMessage(mobileConnectionLabel(a.connectionPhase()))
							if !isMobileTransientPhase(a.connectionPhase()) {
								secondaryAction("重新连接", a.retryConnection)
							}
						})
						return
					}
					if choosing.Get() {
						a.signals().sessionsRev.Get()
					}
					if choosing.Get() && a.hasActiveWorkspace() {
						mobilePageBody(func() {
							mobilePageContext(a.deviceName())
							for _, ws := range a.model.Snapshot.Workspaces {
								if !ws.Archived && ws.DeviceID == a.model.Snapshot.DeviceID {
									mobileRow(ws.Name, "", "", folderSymbol, func() { picker.selectWorkspace(a, ws.ID) }).Key("select-" + ws.ID)
								}
							}
							mobileRow("新建工作区", "", "", plusSymbol, func() { choosing.Set(false) })
						})
						return
					}
					mobilePageBody(func() {
						mobilePageContext(a.deviceName())
						general()
						if paired {
							primaryAction("创建工作区", save).Disabled(cannotCreate)
						}
					}).DrawOver(publishDirectoryMenu)
				})
			})
			return
		}
		if newWorkspace {
			mobilePageBody(func() {
				mobilePageContext(a.deviceName())
				general()
			}).DrawOver(publishDirectoryMenu)
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(mobilePalette.canvas)).Children(func() {
			mobilePageContent(8).Key("workspace-header").Style(s.NoShrink(true)).Children(func() {
				mobilePageContext(a.deviceName())
				mobileSegments(tabs, tabSig.Get, func(next string) {
					tabSig.Set(next)
					if next != "常规" {
						directoryMenu.publish(a, w, contextMenuFrame{}, ui.Rect{})
					}
				})
			})
			mobileSettingsPanel(func() (string, int) {
				t := tabSig.Get()
				return t, mobileSegmentIndex(tabs, t)
			}, func(activeTab string) {
				switch activeTab {
				case "Worktree":
					a.mobileWorkspaceWorktreeTab(w, &workspace, worktree, req.busy)
				case "Skills":
					skills.workspaceView(a, w)
				case "MCP":
					tools.view(a, w)
				case "Hooks":
					hooks.workspaceView(a, w)
				default:
					mobilePageBody(general).DrawOver(publishDirectoryMenu)
				}
				ui.Dynamic(func() {
					_ = revSig.Get()
					if activeTab != "常规" && (req.busy || req.err != "") {
						mobileContent(contentMaxWidth).Key("ws-req-status").Style(s.Padding(0, pageInset, 0, pageInset)).Children(func() { req.status() })
					}
				})
			}).Key("workspace-panel")
		})
	})
	directoryMenu.listen(a, w)
	if modal {
		picker.present(w)
	} else if paired {
		a.pushNative(parent, w)
	} else {
		a.pushWithCommit(parent, w, "保存工作区", save)
	}
}

func (a *mobileApp) openDirectory(parent *mygo.Window, initial string, accept func(string)) {
	a.openDevicePicker(parent, initial, false, accept)
}

func (a *mobileApp) openDevicePicker(parent *mygo.Window, initial string, executables bool, accept func(string)) {
	title := "选择远程目录"
	if executables {
		title = "选择可执行文件"
	}
	model, epoch := a.model, a.model.ConnectionEpoch
	valid := func() bool { return a.pageCurrent(parent) && a.model == model && model.ConnectionEpoch == epoch }
	req := mobileRequest{}
	revSig := ui.NewSignal(uint64(0))
	bump := func() { revSig.Update(func(v uint64) uint64 { return v + 1 }) }
	current := domain.DirectoryPage{}
	var back []string
	var requested protocol.DirectoryQuery
	var retry func()
	var w *mygo.Window
	inputSig := ui.NewSignal(initial)
	hiddenSig := ui.NewSignal(false)
	direction := 1
	read := func(name string, offset, move int) {
		if req.busy {
			return
		}
		requested = protocol.DirectoryQuery{Path: name, Offset: offset, Hidden: hiddenSig.Get(), Executables: executables}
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
			current = next
			inputSig.Set(next.Path)
			bump()
			return nil
		}
		retry = func() {
			a.pageJob(w, &req, "device.directories", requested, decodePage(apply))
			bump()
		}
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
		if hiddenSig.Get() {
			entries = append(slices.Clone(entries), ".config")
		}
		for _, child := range entries {
			next.Entries = append(next.Entries, domain.DirectoryEntry{Name: child, Path: filepath.Join(name, child)})
		}
		_ = apply(next)
	}
	w = a.page(title, func() {
		a.capturePost()
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(mobilePalette.canvas)).Children(func() {
			mobilePageContent(0).Children(func() {
				mobilePageContext(a.deviceName())
				ui.Row().Key("directory-controls").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(2)).Children(func() {
					iconButton("返回上一目录", backSymbol, inlineIconSize, func() {
						if len(back) > 0 {
							read(back[len(back)-1], 0, -1)
						}
					}).Key("dir-back").Disabled(func() bool {
						_ = revSig.Get()
						return req.busy || len(back) == 0
					})
					iconButton("上一级目录", parentFolderSymbol, inlineIconSize, func() {
						read(current.Parent, 0, 1)
					}).Key("dir-parent").Disabled(func() bool {
						_ = revSig.Get()
						return req.busy || current.Parent == "" || current.Parent == current.Path
					})
					iconButton("用户目录", folderSymbol, inlineIconSize, func() {
						read(current.Home, 0, 1)
					}).Key("dir-home").Disabled(func() bool {
						_ = revSig.Get()
						return req.busy || current.Home == "" || current.Home == current.Path
					})
					goToPath := func() {
						if name := strings.TrimSpace(inputSig.Get()); name != "" && name != current.Path {
							read(name, 0, 1)
						}
					}
					ui.TextInputBase(inputSig).
						Capitalize(ui.CapitalizeNone).Autocorrect(false).ReturnKey(ui.ReturnGo).OnSubmit(goToPath).
						Key("path").Style(
						s.Grow(1), s.MinWidth(0), s.MinHeight(mobileTapSize),
						s.Padding(0, 6, 0, 6), s.Font("monospace"),
						s.FontSize(mobileScaledSize(captionTextSize)),
					).Label("远程目录路径")

					ui.Show(func() bool {
						_ = revSig.Get()
						name := strings.TrimSpace(inputSig.Get())
						return name != "" && name != current.Path
					}, func() {
						iconButton("前往目录", rightSymbol, inlineIconSize, goToPath).Key("dir-go").
							Disabled(func() bool {
								_ = revSig.Get()
								return req.busy
							})
					})
				})
				formRow("显示隐藏文件夹", func() {
					mobileSwitch("显示隐藏文件夹", hiddenSig, func() {
						read(current.Path, 0, 0)
					}).Disabled(func() bool {
						_ = revSig.Get()
						return req.busy || current.Path == ""
					})
				}).Key("dir-hidden")
				ui.Dynamic(func() {
					_ = revSig.Get()
					req.status()
					if req.err != "" && retry != nil {
						action("重试", retry).Key("dir-retry")
					}
				})
			})
			ui.Box().Key("directory-stack").Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0), s.Overflow(s.Clip)).Children(func() {
				ui.Dynamic(func() {
					_ = revSig.Get()
					list := ui.ScrollView().Key("folder:"+current.Path).Style(
						s.Width(s.Fill), s.Height(s.Fill),
						mobileHorizontalStyle(float32(direction)*100),
					)
					list.Children(func() {
						mobileContent(contentMaxWidth).Style(s.Padding(0, pageInset, pageInset)).Children(func() {
							for _, entry := range current.Entries {
								ent := entry
								if executables && ent.Executable {
									mobileRow(ent.Name, "", "", filesSymbol, func() {
										if !valid() {
											req.err = "连接已变化，请重新选择"
											req.bump()
											return
										}
										accept(ent.Path)
										w.Pop()
									}).Key("exec-entry-" + ent.Path).Disabled(req.busy)
									continue
								}
								mobileRow(ent.Name, "", "", folderSymbol, func() { read(ent.Path, 0, 1) }).Key("dir-entry-" + ent.Path).Disabled(req.busy)
							}
							if current.Path != "" && len(current.Entries) == 0 && !req.busy && req.err == "" {
								if executables {
									mobileMessage("此目录没有可执行文件或子目录")
								} else {
									mobileMessage("此目录为空，仍可选择。")
								}
							}
							if current.More {
								action("加载更多", func() { read(current.Path, current.Next, 0) }).Disabled(req.busy)
							}
						})
					})
				})
			})
			mobilePageFooter(func() {
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
					secondaryAction("取消", w.Pop)
					if executables {
						return
					}
					primaryAction("选择此目录", func() {
						if !valid() {
							req.err = "连接已变化，请重新选择"
							req.bump()
							return
						}
						accept(current.Path)
						w.Pop()
					}).Disabled(func() bool {
						_ = revSig.Get()
						return current.Path == "" || req.busy || req.err != ""
					})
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
