package ui

import (
	"fmt"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"testing"
	"time"
)

func TestLocalHandoffFeedbackRequiresOperation(t *testing.T) {
	v := &View{Model: app.NewModel()}
	m := v.Model
	m.ConnectionPhase = app.ConnectionWorkerUnavailable
	m.WorkerService = &app.WorkerService{Phase: app.WorkerUpdating, OperationPhase: "switching"}
	if v.connectionBlocker() == "" {
		t.Fatal("unconfirmed incident hidden")
	}
	m.WorkerService.OperationID = "handoff"
	if v.connectionBlocker() != "" {
		t.Fatal("false offline error during switch", v.connectionBlocker())
	}
	state := &app.DeviceState{WorkerService: m.WorkerService, ConnectionPhase: m.ConnectionPhase}
	if got := v.deviceSceneProjection("local", state, time.Now()); got.Title != "正在更新执行服务" || got.WorkerReady {
		t.Fatal(got)
	}
	m.WorkerService.OperationPhase = "applied"
	if got := v.deviceSceneProjection("local", state, time.Now()); got.Title != "正在恢复会话" || got.WorkerReady {
		t.Fatal(got)
	}
	m.WorkerService.Phase = app.WorkerUpdateFailed
	state.Connected = true
	state.ConnectionPhase = app.ConnectionIdle
	if got := v.deviceSceneProjection("local", state, time.Now()); !got.WorkerReady || got.Title != "更新未完成，当前版本可用" {
		t.Fatal(got)
	}
	if v.connectionBlocker() == "" {
		t.Fatal("terminal failure hidden")
	}
}
func TestQueuedProfileLabel(t *testing.T) {
	info := domain.HarnessInfo{State: domain.RuntimeRefreshing, ProbeQueued: true}
	if got := runtimeSetupLabel(info, true); got != "等待检测" {
		t.Fatal(got)
	}
	info.State = domain.RuntimeUnavailable
	info.ProbeRetryAt = time.Now().Add(time.Second).UnixMilli()
	if got := runtimeSetupLabel(info, true); got != "等待重试" {
		t.Fatal(got)
	}
}

func TestLocalHandoffNativeFeedback(t *testing.T) {
	for _, dark := range []bool{false, true} {
		v := readyDeviceSceneView()
		v.deviceSelected = "local"
		s := &app.DeviceState{ConnectionPhase: app.ConnectionWorkerUnavailable, WorkerService: &app.WorkerService{OperationID: "up", OperationPhase: "switching", Phase: app.WorkerUpdating, WaitSeconds: 12}}
		v.Model.DeviceStates["local"] = s
		ui := n.NewTester(v.View, 1240, 900)
		ui.SetDark(dark)
		ui.SetPreferences(n.Preferences{ReduceMotion: true})
		v.Sync()
		ui.Frame()
		ui.Advance(300 * time.Millisecond)
		saveNativeSkillImage(t, ui, fmt.Sprintf("local-handoff-%v.png", dark))
		if !ui.HasText("正在更新执行服务") || ui.HasText("这台 Mac · 服务未就绪") || ui.HasText("重新连接") || !ui.HasText("已等待 12 秒") || !ui.HasText("检查服务") {
			t.Fatal(ui.Texts())
		}
	}
}
