//go:build ios || android

package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func TestDeviceRefreshPreservesProfileInput(t *testing.T) {
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	a.preview = true
	a.model.Connected = true
	a.Sync()
	profile := domain.HarnessInfo{ID: "custom", Profile: &domain.AgentProfile{ID: "custom", Name: "Test", HarnessID: domain.AgentResponses, Mode: domain.AgentProfileAPI}}
	_, draw := a.agentProfileForm(nil, nil, profile)
	tester := ui.NewTester(func() { draw(nil) }, 390, 820)
	defer tester.Close()
	if err := tester.Click("模型 ID"); err != nil {
		t.Fatal(err, tester.Texts())
	}
	tester.Type("ABCD")
	tester.Key(0, ui.KeyLeft)
	tester.Key(0, ui.KeyLeft)
	tester.Compose("pin", 3)
	if before := tester.TextInputState(); !before.Active || before.Start != 2 {
		t.Fatalf("initial input: %+v", before)
	}
	client := tester.TextInputState().Client
	a.agentSignIns = map[string]*mobileAgentSignIn{"other": {status: domain.SignInStatus{Phase: domain.SignInStarting}}}
	a.bump(a.signals().devicesRev)
	tester.Frame()
	if _, marked := client.MarkedRange(); !marked || tester.TextInputState().Client != client {
		t.Fatal("lost active composition")
	}
	tester.Type("拼")
	if after := tester.TextInputState(); !after.Active || after.Text != "AB拼CD" {
		t.Fatalf("input interrupted: %+v", after)
	}

	tester.Key(ui.Shift, ui.KeyRight)
	before := tester.TextInputState()
	a.bump(a.signals().devicesRev)
	tester.Frame()
	if after := tester.TextInputState(); after.Start != before.Start || after.End != before.End || after.Start == after.End {
		t.Fatalf("selection changed: %+v", after)
	}
	tester.Key(ui.Cmd, ui.KeyZ)
	if got := tester.TextInputState().Text; got != "ABCD" {
		t.Fatalf("undo lost: %q", got)
	}
	progress := &domain.RuntimeSetupProgress{Phase: "downloading", Total: 100}
	a.agentSignIns["custom"] = &mobileAgentSignIn{status: domain.SignInStatus{Phase: domain.SignInStarting, Setup: progress}}
	a.Sync()
	tester.Frame()
	if !tester.HasText("正在下载运行环境") {
		t.Fatal(tester.Texts())
	}
	devicesRev := a.signals().devicesRev.Peek()
	progress.Phase = "verifying"
	a.Sync()
	tester.Frame()
	if devicesRev != a.signals().devicesRev.Peek() {
		t.Fatal("authorization progress refreshed unrelated devices")
	}
	if !tester.HasText("正在验证 API 连接") {
		t.Fatal(tester.Texts())
	}
}

func TestDeviceRefreshUpdatesTiming(t *testing.T) {
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	a.preview = true
	a.endpoint = mobileclient.Endpoint{Address: "example.test:22", DeviceID: "air"}
	a.savedDevices.Devices = []savedMobileDevice{{Endpoint: a.endpoint, Name: "Air"}}
	a.model.Connected = true
	a.model.DevicePaths = []app.DevicePathStatus{{ID: a.endpoint.RouteID(), Phase: app.PathActive}}
	a.padSelectedDeviceID = "air"
	for _, draw := range []func(){a.devicesView, func() { a.padDeviceSidebar(false) }, a.padDeviceDetail} {
		tester := ui.NewTesterWith(draw, 650, 800, ui.TesterOptions{Now: time.Now()})
		a.Sync()
		tester.Frame()
		rev := a.signals().devicesRev.Peek()
		for _, ms := range []float64{7, 19} {
			a.model.DevicePaths[0].Timing = &app.DeviceTiming{Milliseconds: ms, ObservedAt: tester.Now()}
			a.Sync()
			tester.Frame()
		}
		if !tester.HasText("直接 SSH · 19 ms") && !tester.HasText("19 ms") {
			t.Error("latency did not update", tester.Texts())
		}
		if rev != a.signals().devicesRev.Peek() {
			t.Error("measurement invalidated all devices")
		}
		tester.Close()
	}
}
