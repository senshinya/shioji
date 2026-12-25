//go:build ios || android

package main

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"

	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/portforward"
)

func (a *mobileApp) forwardingDevice(id string) (savedMobileDevice, bool) {
	for _, device := range a.savedDevices.Devices {
		if id != "" && device.Endpoint.DeviceID == id {
			return device, true
		}
	}
	return savedMobileDevice{}, false
}

func (a *mobileApp) forwardDial(id string) portforward.Dial {
	root := a.splitRoot()
	type routePlan struct {
		device    savedMobileDevice
		preferred mobileclient.Endpoint
		signer    ssh.Signer
		tailnet   mobileclient.RouteDial
	}
	return func(ctx context.Context, target portforward.Target) (net.Conn, error) {
		// Resolve current enrolled routes per stream. The mapping keeps its
		// device ID even when a different session or device becomes visible.
		plan := make(chan routePlan, 1)
		mygo.RunOnMain(func() {
			device, _ := root.forwardingDevice(id)
			preferred := device.Endpoint
			if live := root.poolDevice(id); live != nil {
				preferred = live.activeEndpoint()
			}
			plan <- routePlan{device, preferred, root.signer, root.routeDial()}
		})
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case current := <-plan:
			if current.signer == nil || current.device.Endpoint.DeviceID != id {
				return nil, errors.New("转发设备的 SSH 连接不可用")
			}
			return mobileclient.OpenDeviceTCP(ctx, current.device, current.preferred, current.signer, current.tailnet, target)
		}
	}
}

func (a *mobileApp) openPortForwards(parent *mygo.Window) *mygo.Window {
	initialDeviceID := a.focusDevice().endpoint.DeviceID
	if initialDeviceID == "" && len(a.savedDevices.Devices) != 0 {
		initialDeviceID = a.savedDevices.Devices[0].Endpoint.DeviceID
	}
	initialPort, initialLocal := "", ""
	if a.preview {
		initialPort, initialLocal = "4173", "4173"
	}
	deviceIDSig := ui.NewSignal(initialDeviceID)
	hostSig := ui.NewSignal("127.0.0.1")
	portSig := ui.NewSignal(initialPort)
	localSig := ui.NewSignal(initialLocal)
	problemSig := ui.NewSignal("")
	pendingSig := ui.NewSignal("")
	retryingSig := ui.NewSignal("")
	revSig := ui.NewSignal(uint64(0))
	bump := func() { revSig.Update(func(v uint64) uint64 { return v + 1 }) }
	var w *mygo.Window
	create := func() {
		if pendingSig.Get() != "" || !a.pageCurrent(w) {
			return
		}
		targetPort, _ := strconv.Atoi(strings.TrimSpace(portSig.Get()))
		target, err := (portforward.Target{Host: strings.TrimSpace(hostSig.Get()), Port: targetPort}).Normalize()
		if err != nil {
			problemSig.Set(err.Error())
			return
		}
		localPort := target.Port
		if entered := strings.TrimSpace(localSig.Get()); entered != "" {
			localPort, err = strconv.Atoi(entered)
			if err != nil || localPort < 1 || localPort > 65535 {
				problemSig.Set("本机端口须介于 1 和 65535")
				return
			}
		}
		manager := a.forwards
		deviceID := deviceIDSig.Get()
		device, known := a.forwardingDevice(deviceID)
		if manager == nil || !known {
			problemSig.Set("请选择已添加的远程设备")
			return
		}
		req := portforward.Request{ID: domain.NewID(), DeviceID: deviceID, Name: device.Endpoint.Address,
			Target: target, LocalPort: localPort}
		pendingSig.Set(req.ID)
		problemSig.Set("")
		dial := a.forwardDial(deviceID)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		unregister := w.OnClosed(cancel)
		go func() {
			mapping, err := manager.Create(ctx, req, dial)
			a.post(func() {
				defer cancel()
				defer unregister()
				if !a.pageCurrent(w) {
					if mapping.ID == req.ID {
						go manager.CloseID(req.ID)
					}
					return
				}
				pendingSig.Set("")
				if err != nil {
					problemSig.Set(friendlyMobileError(err.Error()))
				}
				bump()
			})
		}()
	}
	w = a.page("端口转发", func() {
		a.capturePost()
		mobilePageBody(func() {
			mobileSection("新建")
			ui.Dynamic(func() {
				_ = a.signals().devicesRev.Get()
				deviceID := deviceIDSig.Get()
				pending := pendingSig.Get()
				device, available := a.forwardingDevice(deviceID)
				deviceName := "选择设备"
				if available {
					deviceName = mobileclient.DeviceLabel(device.Name, device.Endpoint.Address)
				}
				formChoice("转发设备", deviceName, func(m *ui.Menu) {
					for _, choice := range a.savedDevices.Devices {
						id := choice.Endpoint.DeviceID
						if id != "" {
							menuChoice(m, mobileclient.DeviceLabel(choice.Name, choice.Endpoint.Address), id == deviceID, func() { deviceIDSig.Set(id) })
						}
					}
				}).Key("pf-device").Disabled(pending != "")
			})
			formRow("远程监听地址", func() {
				formInput("远程监听地址", "127.0.0.1", hostSig).Disabled(func() bool { return pendingSig.Get() != "" })
			}).Key("pf-host")
			formRow("远程端口", func() {
				formInput("远程端口", "4173", portSig).Disabled(func() bool { return pendingSig.Get() != "" })
			}).Key("pf-port")
			formRow("本机端口", func() {
				formInput("本机端口", "同远程端口", localSig).Disabled(func() bool { return pendingSig.Get() != "" })
			}).Key("pf-local")
			ui.Show(func() bool { return problemSig.Get() != "" }, func() {
				labelDyn(problemSig.Get, controlTextSize, mobilePalette.secondary).Style(s.Padding(10, 0))
			})
			ui.Dynamic(func() {
				pending := pendingSig.Get()
				title := "建立转发"
				if pending != "" {
					title = "正在建立…"
				}
				primaryAction(title, create).Key("pf-create").Style(s.Margin(pageInset, 0, 0)).
					Disabled(pending != "" || deviceIDSig.Get() == "")
			})
			mobileGroupHeading("当前转发")
			ui.Dynamic(func() {
				_ = a.signals().devicesRev.Get()
				_ = revSig.Get()
				retrying := retryingSig.Get()
				var mappings []portforward.Mapping
				if a.forwards != nil {
					mappings = a.forwards.Snapshot()
				}
				for _, mapping := range mappings {
					mapping := mapping
					a.mobileForwardRow(w, mapping, retrying == mapping.ID, func() {
						if retryingSig.Get() != "" {
							return
						}
						retryingSig.Set(mapping.ID)
						go func() {
							ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
							_ = a.forwards.Retry(ctx, mapping.ID)
							cancel()
							a.post(func() {
								retryingSig.Set("")
								bump()
							})
						}()
					}, func(err error) {
						if err != nil {
							problemSig.Set(err.Error())
						}
					})
				}
				if len(mappings) == 0 {
					mobileMessage("暂无转发")
				}
			})
		})
	})
	a.pushNative(parent, w)
	return w
}

func (a *mobileApp) mobileForwardRow(w *mygo.Window, mapping portforward.Mapping, retrying bool, retry func(), result func(error)) {
	state := map[string]string{"available": "可用", "connecting": "连接中", "unavailable": "无法连接", "closing": "正在关闭"}[mapping.State]
	if retrying {
		state = "正在重试"
	}
	address := mapping.LocalAddress()
	if mapping.LocalPort == 0 {
		address = "正在分配本机端口"
	}
	ui.Column().Key("pf-row-" + mapping.ID).Children(func() {
		ui.Row().Key("mapping").Style(s.Align(s.Center)).Children(func() {
			var open func()
			if mapping.State == "available" {
				open = func() { a.openManagedForward(w, mapping.ID, result) }
			}
			mobileDetailRow(address, a.deviceLabel(mapping.DeviceID, mapping.Name)+" · "+mapping.Target.Address(),
				"打开转发："+address, nil, open, nil).Key("open").Style(s.Grow(1), s.MinWidth(0))
			if mapping.State == "unavailable" {
				action("重试", retry).Key("retry").Style(s.Padding(0, 5, 0, 5)).Disabled(retrying)
			}
			iconButton("转发操作："+address, moreSymbol, 17, nil).Key("more").Menu(func(menu *ui.Menu) {
				menu.Item("复制本机地址").Disabled(mapping.LocalPort == 0).OnClick(func() {
					copyTextWithFeedback("copy-pf-local", mapping.LocalAddress(), "已复制本机地址")
				})
				menu.Item("复制目标地址").OnClick(func() {
					copyTextWithFeedback("copy-pf-target", mapping.Target.Address(), "已复制目标地址")
				})
			})
			iconButton("关闭转发："+address, closeSymbol, 16, func() {
				manager := a.forwards
				target := mapping.Target.Address()
				id := mapping.ID
				go func() {
					res, err := mygo.Dialog.Message(mygo.MessageOptions{
						Parent:             w,
						Type:               mygo.MessageWarning,
						Message:            "停止端口转发？",
						Detail:             "将断开 " + address + " → " + target + " 的转发连接。",
						Buttons:            []string{"取消", "停止转发"},
						DestructiveButtons: []int{1},
					})
					if err == nil && res.Button == 1 {
						a.post(func() {
							manager.CancelID(id)
							go manager.CloseID(id)
						})
					}
				}()
			}).Key("close").Disabled(mapping.State == "closing")
		})
		if state != "" {
			label(state, captionTextSize, mobilePalette.secondary).Role(ui.RoleStatus).Style(s.Padding(0, 0, 6))
		}
		if mapping.Error != "" && !retrying {
			mobileMessage(friendlyMobileError(mapping.Error))
		}
	})
}

func (a *mobileApp) openManagedForward(w *mygo.Window, id string, result func(error)) {
	if a.forwardedPageOpen || !a.pageCurrent(w) {
		return
	}
	a.forwardedPageOpen = true
	ctx, cancel := context.WithCancel(context.Background())
	unregister := w.OnClosed(cancel)
	window, manager := w.NativeHandle(), a.forwards
	go func() {
		err := showManagedForward(ctx, window, manager, id, "")
		mygo.RunOnMain(func() {
			defer cancel()
			defer unregister()
			a.forwardedPageOpen = false
			if ctx.Err() == nil && a.pageCurrent(w) {
				result(err)
			}
		})
	}()
}

func showManagedForward(ctx context.Context, window uintptr, manager *portforward.Manager, id, destination string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var address string
	if err := manager.Open(id, destination, func(value string) error {
		address = value
		return nil
	}); err != nil {
		return err
	}
	return showForwardedPage(ctx, window, address)
}

func showForwardedPage(ctx context.Context, window uintptr, address string) error {
	return uikit.Call(ctx, "openForwardedPage", map[string]any{"window": window, "url": address}, nil)
}
