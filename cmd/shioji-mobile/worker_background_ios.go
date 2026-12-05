package main

import (
	"encoding/json"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func (a *mobileApp) workerBackgroundControls(c *ui.Context, parent *mygo.Window, req *mobileRequest, disabled bool) {
	if a.preview || a.endpoint.DeviceID == "" {
		return
	}
	var state domain.BackgroundService
	if service := a.model.WorkerService; service != nil && service.Background != nil {
		state = *service.Background
	}
	const title = "登录后启动服务"
	ready := a.model.Connected && a.model.ConnectionEpoch != "" && a.model.Snapshot.DeviceID == a.endpoint.DeviceID ||
		a.connectionPhase() == app.ConnectionWorkerUnavailable
	busy := req.busy || state.State == "enabling" || state.State == "disabling"
	submit := func(method string) {
		a.workerServiceJob(parent, req, method, nil)
	}
	mobileGroupHeading(c, "后台服务")
	switch state.State {
	case "enabled", "requiresApproval", "notRegistered", "notInstalled", "enabling", "disabling":
		enabled := state.State == "enabled" || state.State == "requiresApproval" || state.State == "disabling"
		formRow(c.Key("background-toggle"), title, func() {
			mobileSwitch(c, title, &enabled, func() {
				method := "$background.disable"
				if enabled {
					method = "$background.enable"
				}
				submit(method)
			}).Disabled(!ready || busy || disabled)
		})
	default:
		status := "待核对"
		if ready && state.State == "" {
			status = "正在检测…"
		}
		if state.State == "unavailable" || state.State == "unsupported" {
			status = "不可用"
		}
		mobileRow(c.Key("background-status"), title, "", status, nil, nil)
	}
	message := req.err
	if message == "" {
		message = state.Message
	}
	if message == "" && busy {
		message = "正在核对后台服务…"
	}
	if message != "" {
		label(c, mobileclient.RedactOperationDiagnostics(message), captionTextSize, palette(c).secondary).
			Role(ui.RoleStatus).Padding(6, 0)
	}
	if ready && (req.err != "" || state.State == "failed" || state.State == "notFound" || state.State == "requiresApproval") {
		action(c.Key("background-refresh"), "重新检测后台服务", func() { submit("$background.status") }).
			AlignSelf(ui.Start).PaddingX(0).Disabled(busy)
	}
}

func (a *mobileApp) workerServiceJob(w *mygo.Window, req *mobileRequest, method string, input any) {
	if req.busy || !a.pageCurrent(w) {
		return
	}
	controller := a.controller
	if controller == nil {
		req.err = "请先连接执行设备"
		w.Invalidate()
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
			w.Invalidate()
		},
	}) {
		req.busy, req.err = false, "请求繁忙，请稍后重试"
	}
	w.Invalidate()
}
