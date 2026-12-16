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

func TestDeviceArchiveRetentionFollowsOwnerAndConnection(t *testing.T) {
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	a.endpoint = mobileclient.Endpoint{Address: "example.test:22", DeviceID: "air"}
	a.model.Snapshot.DeviceID = "air"
	a.model.Connected = true
	a.model.WorkerMinor = 40
	set := func(id string, days int) {
		a.model.Snapshot.ArchivePolicy = &domain.ArchivePolicy{DeviceID: id, Days: days, Revision: 2}
		a.Sync()
	}
	set("air", 14)
	var req mobileRequest
	tester := ui.NewTester(func() { a.deviceArchiveRetention(nil, &req) }, 390, 820)
	defer tester.Close()
	check := func(want string) {
		t.Helper()
		tester.Advance(time.Second)
		if !tester.HasText(want) {
			t.Fatalf("missing %q in device storage: %v", want, tester.Texts())
		}
	}
	check("14 天")
	set("air", 0)
	check("永久保留")
	check(app.ArchiveRetentionHint(0))
	a.model.Connected = false
	a.Sync()
	check("上次确认 永久保留")
	a.model.Connected = true
	set("mini", 7)
	check("待确认")
	check("尚未获取这台设备的归档保留期。")
	if tester.HasText("7 天") {
		t.Fatal("showed another device's policy")
	}
	a.model.WorkerMinor = 39
	set("air", 7)
	check("当前执行服务版本不支持设置归档保留期")
	for _, entry := range mobileSettings {
		if entry.title == "归档保留期" {
			t.Fatal("obsolete settings search result")
		}
	}
}

func TestDeviceArchiveRetentionRejectsStaleMenu(t *testing.T) {
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	a.preview = true
	a.endpoint.DeviceID = "air"
	a.model.Connected = true
	a.model.ConnectionEpoch = "new"
	policy := domain.ArchivePolicy{DeviceID: "air", Days: 30, Revision: 2}
	a.model.Snapshot.DeviceID = "air"
	a.model.Snapshot.ArchivePolicy = &policy
	var req mobileRequest
	a.setDeviceArchiveRetention(nil, &req, "old", policy, 7)
	other := policy
	other.DeviceID = "mini"
	a.setDeviceArchiveRetention(nil, &req, "new", other, 7)
	if a.model.Snapshot.ArchivePolicy.Days != 30 {
		t.Fatal("updated another connection")
	}
	stale := policy
	stale.Revision--
	a.setDeviceArchiveRetention(nil, &req, "new", stale, 14)
	if req.err == "" || a.model.Snapshot.ArchivePolicy.Days != 30 {
		t.Fatal("overwrote newer policy")
	}
	a.setDeviceArchiveRetention(nil, &req, "new", policy, 0)
	if req.err != "" || a.model.Snapshot.ArchivePolicy.Days != 0 {
		t.Fatal("failed to switch to permanent retention")
	}
}

func TestDeviceDetailGroupsFollowActiveRouteAndService(t *testing.T) {
	for _, tc := range []struct{ name, linux, relay, startup string }{
		{"Mac", "", "", "登录后启动服务"},
		{"Linux", "arm64", "", "开机后保持运行"},
		{"Relay", "", "via", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
			a.preview = true
			a.endpoint = mobileclient.Endpoint{Address: "example.test:22", DeviceID: "air", LinuxArch: tc.linux, RelayID: tc.relay, RelayName: "Mac mini"}
			a.model.Snapshot.DeviceID = "air"
			a.model.Snapshot.ArchivePolicy = &domain.ArchivePolicy{DeviceID: "air", Days: 30, Revision: 1}
			a.model.Connected = true
			service := &app.WorkerService{Phase: app.WorkerCurrent, Build: &domain.WorkerBuild{BuildID: "12345678"},
				Background: &domain.BackgroundService{State: "enabled"}}
			a.model.WorkerService = service
			a.Sync()
			tester := ui.NewTester(func() { a.drawDeviceDetailBody(nil) }, 390, 2000)
			defer tester.Close()
			tester.Frame()
			for _, want := range []string{"常规", "归档保留期", "执行服务", "12345678", "存储用量", "会话与附件"} {
				if !tester.HasText(want) {
					t.Fatalf("missing %q in %v", want, tester.Texts())
				}
			}
			for _, title := range []string{"登录后启动服务", "开机后保持运行", "允许通过这台 Mac 中转", "本机显示缓存"} {
				if tester.HasText(title) != (title == tc.startup) {
					t.Fatalf("unexpected %q visibility in %v", title, tester.Texts())
				}
			}
			service.Background.State = "unsupported"
			a.Sync()
			tester.Frame()
			if tc.startup != "" && !tester.HasText("不可用") {
				t.Fatalf("stale background state: %v", tester.Texts())
			}
			service.Build.BuildID = "87654321"
			a.Sync()
			tester.Frame()
			if !tester.HasText("87654321") || tester.HasText("12345678") {
				t.Fatalf("stale build: %v", tester.Texts())
			}
		})
	}
}

func TestDeviceStorageRequiresMatchingConnectedOwner(t *testing.T) {
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel(), controller: &app.Controller{}}
	a.model.Connected, a.model.WorkerMinor, a.model.ConnectionEpoch = true, 40, "connected"
	a.endpoint.DeviceID = "desktop"
	for _, id := range []string{"other", "desktop"} {
		a.model.Snapshot.DeviceID = id
		reason, _, _, _ := a.deviceStorageReason()
		if (reason == "") != (id == a.endpoint.DeviceID) {
			t.Fatalf("storage availability for %q: %q", id, reason)
		}
	}
	a.model.ConnectionEpoch = ""
	if reason, _, _, _ := a.deviceStorageReason(); reason == "" {
		t.Fatal("storage enabled without connection epoch")
	}
}
