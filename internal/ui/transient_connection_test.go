package ui

import (
	"encoding/json"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestTransientReconnectDefersActiveTurnAndCompactionNotices(t *testing.T) {
	m := layoutModel()
	m.Connected = true
	m.ConnectionPhase = app.ConnectionIdle
	d := m.Details["s"]
	now := time.Now().Add(-2 * time.Second)
	d.Turns = []domain.Turn{{ID: "t", Status: domain.ExecutionRunning, StartedAt: &now}}
	d.Items = []domain.Item{
		{ID: "u1", Order: 1, TurnID: "t", Kind: "user", Text: "检查连接过渡态", Final: true},
		{ID: "c1", Order: 2, TurnID: "t", Kind: "activity", Presentation: "compaction", Name: "正在压缩上下文"},
	}
	m.Details["s"] = d

	v := New(m, app.NewController(""), "")
	ui := n.NewTester(v.View, 1240, 820)
	v.Sync()
	ui.Frame()
	if !ui.HasText("正在压缩上下文") || ui.HasText("压缩状态待确认") || ui.HasText("暂时无法查看回复进度") {
		t.Fatalf("expected live compaction before reconnect, got %v", ui.Texts())
	}

	// Brief ConnectionReconnecting inside transientConnectionGrace keeps live presentation.
	m.Connected = false
	m.ConnectionPhase = app.ConnectionReconnecting
	v.Sync()
	ui.Frame()
	ui.Advance(200 * time.Millisecond)
	if ui.HasText("压缩状态待确认") || ui.HasText("暂时无法查看回复进度") {
		t.Fatalf("transient reconnect prematurely flashed offline turn/compaction status: %v", ui.Texts())
	}

	// Fast recovery clears timer without ever flashing disconnected copy.
	m.Connected = true
	m.ConnectionPhase = app.ConnectionIdle
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if ui.HasText("压缩状态待确认") || ui.HasText("暂时无法查看回复进度") {
		t.Fatalf("recovered session retained disconnected status: %v", ui.Texts())
	}

	// Prolonged reconnect past transientConnectionGrace surfaces both notices.
	m.Connected = false
	m.ConnectionPhase = app.ConnectionReconnecting
	v.Sync()
	ui.Frame()
	ui.Advance(transientConnectionGrace + 150*time.Millisecond)
	if !ui.HasText("压缩状态待确认") {
		t.Fatalf("prolonged reconnect did not surface compaction pending status: %v", ui.Texts())
	}

	// Hard ConnectionUnavailable surfaces immediately without grace delay.
	m.Connected = true
	m.ConnectionPhase = app.ConnectionIdle
	v.Sync()
	ui.Frame()
	m.Connected = false
	m.ConnectionPhase = app.ConnectionUnavailable
	v.Sync()
	ui.Frame()
	if !ui.HasText("压缩状态待确认") {
		t.Fatalf("hard ConnectionUnavailable did not surface immediately: %v", ui.Texts())
	}
}

func TestTransientReconnectDefersReplyFooterDisconnectedCopy(t *testing.T) {
	m := layoutModel()
	m.Connected = true
	m.ConnectionPhase = app.ConnectionIdle
	d := m.Details["s"]
	now := time.Now().Add(-2 * time.Second)
	d.Turns = []domain.Turn{{ID: "t", Status: domain.ExecutionRunning, StartedAt: &now}}
	d.Items = []domain.Item{
		{ID: "u1", Order: 1, TurnID: "t", Kind: "user", Text: "正在运行", Final: true},
		{ID: "a1", Order: 2, TurnID: "t", Kind: "assistant", Text: "部分回复"},
	}
	m.Details["s"] = d

	v := New(m, app.NewController(""), "")
	ui := n.NewTester(v.View, 1240, 820)
	v.Sync()
	ui.Frame()
	if ui.HasText("暂时无法查看回复进度") {
		t.Fatalf("unexpected disconnected footer while connected: %v", ui.Texts())
	}

	m.Connected = false
	m.ConnectionPhase = app.ConnectionSwitching
	v.Sync()
	ui.Frame()
	ui.Advance(200 * time.Millisecond)
	if ui.HasText("暂时无法查看回复进度") {
		t.Fatalf("brief route switch flashed disconnected reply footer: %v", ui.Texts())
	}

	ui.Advance(transientConnectionGrace)
	if !ui.HasText("暂时无法查看回复进度") {
		t.Fatalf("prolonged route switch did not surface disconnected reply footer: %v", ui.Texts())
	}
}

func TestDeviceSceneTransientPhasesAvoidUnknownAndUnconfiguredBadges(t *testing.T) {
	v := readyDeviceSceneView()
	v.Controller = app.NewController("")
	state := v.Model.DeviceStates["air"]
	now := time.Now()

	// Connected + empty Readiness (waiting for catalog) -> 检测中, not 待配置.
	state.Connected = true
	state.ConnectionPhase = app.ConnectionIdle
	state.Readiness = domain.Readiness{}
	p := v.deviceSceneProjection("air", state, now)
	if p.Title != "正在确认 Agent" || p.AgentStatus != "检测中" || !p.AgentBusy || !p.WorkerReady {
		t.Fatalf("empty connected readiness projected as %+v", p)
	}

	// ConnectionSyncing keeps Worker ready and marks Agent 检测中 instead of dual 状态未知.
	state.Connected = true
	state.ConnectionPhase = app.ConnectionSyncing
	state.Readiness = domain.Readiness{}
	p = v.deviceSceneProjection("air", state, now)
	if p.Title != "正在同步会话" || !p.WorkerReady || p.WorkerStatus != "可用" || !p.AgentBusy || p.AgentStatus != "检测中" {
		t.Fatalf("ConnectionSyncing projected as %+v", p)
	}

	// ConnectionSwitching shows busy 连接中 / 检测中 instead of dual 状态未知.
	state.Connected = false
	state.ConnectionPhase = app.ConnectionSwitching
	state.Paths[0].Phase = app.PathSwitching
	p = v.deviceSceneProjection("air", state, now)
	if p.Title != "正在切换线路" || p.WorkerReady || !p.Busy || !p.AgentBusy || p.WorkerStatus != "连接中" || p.AgentStatus != "检测中" {
		t.Fatalf("ConnectionSwitching projected as %+v", p)
	}

	// ConnectionUnavailable still shows 状态未知 with Busy=false.
	state.Connected = false
	state.ConnectionPhase = app.ConnectionUnavailable
	for i := range state.Paths {
		state.Paths[i].Phase = app.PathUnavailable
	}
	p = v.deviceSceneProjection("air", state, now)
	if p.Title != "连接不可用" || p.Busy || p.AgentBusy || p.WorkerStatus != "状态未知" || p.AgentStatus != "状态未知" {
		t.Fatalf("ConnectionUnavailable projected as %+v", p)
	}
}

func TestTransientReconnectDefersHooksAndSkillsOfflineNotice(t *testing.T) {
	v, ui := hookUIFixture(t, false)
	body, _ := json.Marshal(hookUICatalog(false))
	welcomeJob(t, v.Controller, "runtime.hooks.list").Apply(v.Model, body, nil)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)

	v.Model.DeviceStates["local"].Connected = false
	v.Model.DeviceStates["local"].ConnectionPhase = app.ConnectionReconnecting
	v.Sync()
	ui.Frame()
	ui.Advance(200 * time.Millisecond)
	if ui.HasText("设备未连接，显示上次结果") {
		t.Fatalf("brief reconnect flashed hooks offline notice: %v", ui.Texts())
	}

	ui.Advance(transientConnectionGrace)
	if !ui.HasText("设备未连接，显示上次结果") {
		t.Fatalf("prolonged reconnect did not show hooks offline notice: %v", ui.Texts())
	}
}
