//go:build ios || android

package main

import (
	"encoding/json"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func (a *mobileApp) workerBackgroundControls(parent *mygo.Window, req *mobileRequest, endpoint mobileclient.Endpoint) {
	if endpoint.DeviceID == "" {
		return
	}
	ui.Dynamic(func() {
		a.signals().devicesRev.Get()
		req.signal().Get()
		var state domain.BackgroundService
		if service := a.model.WorkerService; service != nil && service.Background != nil {
			state = *service.Background
		}
		title := "登录后启动服务"
		if endpoint.LinuxArch != "" {
			title = "开机后保持运行"
		}
		ready := a.model.Connected && a.model.ConnectionEpoch != "" && a.model.Snapshot.DeviceID == endpoint.DeviceID ||
			a.connectionPhase() == app.ConnectionWorkerUnavailable
		busy := req.busy || state.State == "enabling" || state.State == "disabling"
		submit := func(method string) {
			if !a.preview && a.activeEndpoint() == endpoint {
				a.workerServiceJob(parent, req, method, nil)
			}
		}
		switch state.State {
		case "enabled", "requiresApproval", "notRegistered", "notInstalled", "enabling", "disabling":
			enabled := ui.NewSignal(state.State == "enabled" || state.State == "requiresApproval" || state.State == "disabling")
			plainFormRow(title, func() {
				mobileSwitch(title, enabled, func() {
					method := "$background.disable"
					if enabled.Peek() {
						method = "$background.enable"
					}
					submit(method)
				}).Disabled(!ready || busy || a.preview)
			})
		default:
			status := "待核对"
			if ready && state.State == "" {
				status = "正在检测…"
			}
			if state.State == "unavailable" || state.State == "unsupported" {
				status = "不可用"
			}
			plainFormRow(title, func() { label(status, controlTextSize, mobilePalette.secondary) })
		}
		message := req.err
		if message == "" {
			message = state.Message
		}
		if message == "" && busy {
			message = "正在核对后台服务…"
		}
		if message != "" {
			label(mobileclient.RedactOperationDiagnostics(message), captionTextSize, mobilePalette.secondary).
				Role(ui.RoleStatus).Style(s.Padding(6, 0))
		}
		if ready && (req.err != "" || state.State == "failed" || state.State == "notFound" || state.State == "requiresApproval") {
			action("重新检测后台服务", func() { submit("$background.status") }).
				Style(s.AlignSelf(s.Start), s.Padding(0, 0, 0, 0)).Disabled(busy || a.preview)
		}
	})
}

func (a *mobileApp) workerServiceJob(w *mygo.Window, req *mobileRequest, method string, input any) {
	if req.busy || !a.pageCurrent(w) {
		return
	}
	controller := a.controller
	if controller == nil {
		req.err = "请先连接执行设备"
		req.bump()
		return
	}
	req.busy, req.err = true, ""
	if !controller.Do(app.Job{Method: method, Input: input, ConnectionEpoch: a.model.ConnectionEpoch,
		Apply: func(_ *app.Model, _ json.RawMessage, err error) {
			req.busy = false
			if !a.pageCurrent(w) || a.controller != controller {
				return
			}
			if err != nil {
				req.err = err.Error()
			}
			req.bump()
			a.bump(a.signals().devicesRev)
		},
	}) {
		req.busy, req.err = false, "请求繁忙，请稍后重试"
	}
	req.bump()
}
