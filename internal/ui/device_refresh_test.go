package ui

import (
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestDeviceRefreshPreservesProfileInput(t *testing.T) {
	for _, field := range []string{"Profile 名称", "输入 API 地址", "模型 ID"} {
		t.Run(field, func(t *testing.T) {
			m := deviceUIModel()
			state := m.DeviceStates["local"]
			state.ConnectionEpoch = ""
			state.WorkerMinor = protocol.CustomAgentProfileMinor
			state.Readiness.Harnesses = []domain.HarnessInfo{
				{ID: domain.AgentResponses, Name: "Responses API", ProfileModes: []domain.AgentProfileMode{domain.AgentProfileAPI}, Installation: &domain.RuntimeInstallation{APISetup: true, Issue: domain.RuntimeMissing}},
				{ID: domain.AgentAnthropic, Name: "Anthropic API", ProfileModes: []domain.AgentProfileMode{domain.AgentProfileAPI}, Installation: &domain.RuntimeInstallation{APISetup: true, Issue: domain.RuntimeMissing}},
			}
			v := New(m, app.NewController(""), "")
			v.devices, v.deviceSelected, v.deviceTab = true, "local", "agents"
			ui := n.NewTester(v.View, 1100, 700)
			defer ui.Close()
			click := func(label string) {
				t.Helper()
				ui.Advance(time.Second)
				if err := ui.Click(label); err != nil {
					t.Fatal(err, ui.Texts())
				}
				ui.Advance(time.Second)
			}
			click("新增 Profile")
			click("选择 Agent")
			click("自定义")

			remote := m.DeviceStates["air"]
			remote.Timing = &app.DeviceTiming{Milliseconds: 7, ObservedAt: ui.Now()}
			v.Sync()
			ui.Advance(time.Second)
			click(field)
			ui.Type("ABCD")
			ui.Key(0, n.KeyLeft)
			ui.Key(0, n.KeyLeft)
			ui.Compose("pin", 3)
			client := ui.TextInputState().Client
			check := func() {
				t.Helper()
				v.Sync()
				ui.Frame()
				input := ui.TextInputState()
				if _, marked := client.MarkedRange(); !marked || input.Client != client || !ui.Focused(field) || !input.Active || input.Text != "ABCD" || input.Start != 2 || input.End != 2 {
					t.Fatalf("input interrupted: %+v", input)
				}
			}
			remote.Timing = &app.DeviceTiming{Milliseconds: 7, ObservedAt: ui.Now()}
			check()
			state.Timing = &app.DeviceTiming{Milliseconds: 5, ObservedAt: ui.Now()}
			remote.Timing = &app.DeviceTiming{Milliseconds: 9, ObservedAt: ui.Now()}
			check()
			if !ui.HasText("直连 SSH · 9.0 ms") {
				t.Fatal("latency did not update", ui.Texts())
			}
			remote.Connected = false
			check()
			v.bump(v.signals().devicesRev)
			check()
			ui.Type("拼")
			p := v.deviceProfile
			got := map[string]string{"Profile 名称": p.draft.Name, "输入 API 地址": p.auth.apiEndpoint, "模型 ID": p.auth.apiModel}[field]
			if got != "AB拼CD" {
				t.Fatalf("inserted at wrong position: %q", got)
			}
			ui.Key(n.Shift, n.KeyRight)
			selected := ui.TextInputState()
			remote.Connected = true
			v.Sync()
			ui.Frame()
			if after := ui.TextInputState(); after.Start != selected.Start || after.End != selected.End || after.Start == after.End {
				t.Fatalf("selection changed: %+v", after)
			}
			ui.Key(n.Cmd, n.KeyZ)
			if got := ui.TextInputState().Text; got != "ABCD" {
				t.Fatalf("undo lost: %q", got)
			}
		})
	}
}

func TestDeviceRefreshUpdatesOnlyTiming(t *testing.T) {
	v := readyDeviceSceneView()
	ui := n.NewTesterWith(v.View, 1240, 1000, n.TesterOptions{Now: time.Now()})
	defer ui.Close()
	ui.Advance(time.Second)
	v.Sync()
	ui.Frame()
	rev := v.signals().devicesRev.Peek()
	path := &v.Model.DeviceStates["air"].Paths[0]
	path.Timing = &app.DeviceTiming{Milliseconds: 47, ObservedAt: ui.Now()}
	v.Sync()
	ui.Advance(time.Second)
	description := func() string {
		row, ok := ui.AccessNamed("展开连接路径:" + path.ID)
		if !ok {
			t.Fatal("missing path")
		}
		return row.Description
	}
	if !strings.Contains(description(), " · 47 ms · ") || !ui.HasExactText("直连 SSH · 47 ms") {
		t.Fatal("route measurement did not reach detail and sidebar", ui.Texts())
	}
	ui.Advance(15 * time.Second)
	if !strings.Contains(description(), "上次 47 ms") {
		t.Fatal("stale path still live", ui.Texts())
	}
	if rev != v.signals().devicesRev.Peek() {
		t.Fatal("latency or expiry invalidated configuration")
	}
}

func TestDeviceRefreshPreservesAgentModelSelection(t *testing.T) {
	m := deviceUIModel()
	state := m.DeviceStates["local"]
	state.WorkerMinor = protocol.Minor
	info := domain.HarnessInfo{ID: "profile", Name: "Profile", State: domain.RuntimeReady, Configured: true, Profile: &domain.AgentProfile{ID: "profile", HarnessID: domain.AgentResponses, Mode: domain.AgentProfileAPI, Authorized: true}, Models: []domain.Model{{ID: "model", Name: "Model", Default: true}}}
	state.Readiness.Harnesses = []domain.HarnessInfo{info}
	v := New(m, app.NewController(""), "")
	e := agentEditor(state.Readiness.Harnesses)
	e.edit(info)
	e.tab = "模型"
	ui := n.NewTester(func() { v.deviceAgentPage(n.Current().Theme(), "local", "本机 Mac", state, e, info) }, 920, 680)
	defer ui.Close()
	ui.Advance(time.Second)
	if err := ui.Click("上下文窗口"); err != nil {
		t.Fatal(err, ui.Texts())
	}
	ui.Type("200000")
	ui.Key(n.Shift, n.KeyLeft)
	before := ui.TextInputState()
	v.bump(v.signals().devicesRev)
	ui.Frame()
	if after := ui.TextInputState(); !before.Active || after.Start != before.Start || after.End != before.End || before.Client != after.Client || after.Start == after.End {
		t.Fatalf("model draft selection lost: %+v", after)
	}
}
