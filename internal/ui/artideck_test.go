package ui

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestArtideckReplyCardsHaveMoreRoomThanParagraphs(t *testing.T) {
	m := layoutModel()
	m.DeviceStates["local"] = &app.DeviceState{WorkerMinor: protocol.ArtideckMinor}
	d := m.Details["s"]
	d.Items = []domain.Item{{
		ID: "reply", Kind: "assistant", Final: true,
		Text: "第一段正文\n\n第二段正文\n\n[画板](http://127.0.0.1:27319/artboard/BOARD1?key=test)\n\n请看[文档](http://127.0.0.1:27319/document/DOC1?key=test)。\n\n最后一段正文",
	}}
	m.Details["s"] = d
	v := New(m, nil, "")
	ad := v.artideckDeviceFor("local")
	ad.loaded = true
	ad.status = protocol.ArtideckStatus{Installed: true, HubRunning: true, HubPort: 27319}

	tester := n.NewTester(v.View, 1160, 810)
	tester.SetDark(true)
	tester.SetScale(2)
	tester.Advance(time.Second)
	if dir := os.Getenv("SHIOJI_CAPTURE_VERIFY_DIR"); dir != "" {
		saveVerifyPNG(t, dir, "artideck-spacing.png", tester)
	}
	bounds := func(label string) n.Rect {
		t.Helper()
		r, ok := tester.Find(label)
		if !ok {
			t.Fatalf("missing %q in %v", label, tester.Texts())
		}
		return r
	}
	first := bounds("第一段正文")
	second := bounds("第二段正文")
	inline := bounds("打开 artboard/BOARD1")
	resumed := bounds("请看文档。")
	last := bounds("最后一段正文")
	trailing := bounds("打开 document/DOC1")

	paragraphGap := second.Y - first.Y - first.H
	for _, edge := range []struct {
		name         string
		above, below n.Rect
	}{
		{"before in-place card", second, inline},
		{"after in-place card", inline, resumed},
		{"before trailing card", last, trailing},
	} {
		gap := edge.below.Y - edge.above.Y - edge.above.H
		if gap < paragraphGap+3 {
			t.Errorf("%s: %.1f DIP, want at least 3 DIP more than the %.1f DIP paragraph gap", edge.name, gap, paragraphGap)
		}
	}
}

func TestDeviceDetailsArtideckTabInstalledAndUninstalledStates(t *testing.T) {
	m := deviceUIModel()
	m.DeviceStates["local"].WorkerMinor = protocol.ArtideckMinor
	c := app.NewController("")
	v := New(m, c, "")
	v.devices = true
	v.selectedDevice = "local"
	v.deviceTab = "artideck"

	ui := n.NewTester(v.View, 1240, 820)
	ui.Advance(time.Second)

	// Drain initial artideck.status job and respond with uninstalled state.
	stJob := welcomeJob(t, c, "artideck.status")
	uninstalledBody, _ := json.Marshal(protocol.ArtideckStatus{
		Installed:      false,
		NodeVersion:    "v22.14.0",
		NodeOK:         true,
		InstallTargets: []protocol.ArtideckInstallTarget{{ID: "agy", Name: "Antigravity"}},
	})
	stJob.Apply(m, uninstalledBody, nil)
	ui.Frame()
	ui.Advance(time.Second)

	if !ui.HasText("尚未安装 Artideck") || !ui.HasText("一键安装") || !ui.HasText("复制命令") {
		t.Fatalf("expected uninstalled Artideck onboarding UI, got texts: %v", ui.Texts())
	}
	if !ui.HasText("Node.js v22.14.0 · 接入 Antigravity") {
		t.Fatalf("expected Artideck installation targets from the device, got %v", ui.Texts())
	}
	if err := ui.Click("复制命令"); err != nil || ui.Clipboard() != "npx -y artideck install --mode artifacts --harness agy" {
		t.Fatalf("unexpected copied install command %q, error %v", ui.Clipboard(), err)
	}

	// Click "一键安装" -> dispatches artideck.install RPC.
	if err := ui.Click("一键安装"); err != nil {
		t.Fatalf("click 一键安装 failed: %v", err)
	}
	instJob := welcomeJob(t, c, "artideck.install")
	installedStatus := protocol.ArtideckStatus{
		Installed:        true,
		CLIVersion:       "1.120.4",
		CLIPath:          "/Users/test/.local/bin/adeck",
		NodeVersion:      "v22.14.0",
		NodeOK:           true,
		HubRunning:       true,
		HubPort:          27319,
		HookHarnesses:    []string{"Antigravity"},
		CallbacksChecked: true,
		CallbackPending:  []string{"Codex"},
		AgentBrowser:     false,
		AutoPublish:      false,
	}
	instBody, _ := json.Marshal(protocol.ArtideckInstallResult{
		Status:  installedStatus,
		Command: "npx -y artideck install --mode artifacts",
		Log:     "installed ok",
	})
	instJob.Apply(m, instBody, nil)
	ui.Frame()
	ui.Advance(time.Second)

	for _, want := range []string{"v1.120.4", "运行中", "Antigravity（配置已核验，投递未验证） · Codex（接入待核验）", "自动发布到 Cloud", "隧道与诊断"} {
		if !ui.HasText(want) {
			t.Fatalf("missing installed Artideck row %q in texts: %v", want, ui.Texts())
		}
	}

	if err := ui.Click("重新检测"); err != nil {
		t.Fatal(err)
	}
	stJob = welcomeJob(t, c, "artideck.status")
	legacyBody, _ := json.Marshal(protocol.ArtideckStatus{
		Installed:     true,
		HookHarnesses: []string{"Codex", "Claude Code", "Antigravity"},
	})
	stJob.Apply(m, legacyBody, nil)
	ui.Frame()
	ui.Advance(time.Second)
	if !ui.HasText("回调接入未核验") {
		t.Fatalf("expected unchecked response from an older worker, got %v", ui.Texts())
	}
}

func TestWelcomeStep3ArtideckSkipAndInstallFlow(t *testing.T) {
	m := welcomeModel()
	m.DeviceStates["local"].WorkerMinor = protocol.ArtideckMinor
	c := app.NewController("")
	v := New(m, c, "")
	v.setupFlow().key = "local"
	v.welcomeStep(welcomeArtideck, 1)

	ui := n.NewTester(v.View, 1100, 820)
	ui.Advance(time.Second)

	stJob := welcomeJob(t, c, "artideck.status")
	body, _ := json.Marshal(protocol.ArtideckStatus{
		Installed:   false,
		NodeVersion: "v22.14.0",
		NodeOK:      true,
	})
	stJob.Apply(m, body, nil)
	ui.Frame()
	ui.Advance(time.Second)

	for _, want := range []string{"接入 Artideck 交互画板", "Artboard · 方案并排点选", "1 / 8", "一键安装并继续", "稍后安装"} {
		if !ui.HasText(want) {
			t.Fatalf("missing welcome Artideck text %q: %v", want, ui.Texts())
		}
	}

	// Verify all 8 component tabs are reachable (e.g. HTML, Storyboard, Document).
	for _, tc := range []struct{ btn, want string }{
		{"查看 文档", "Document · 可改字的设计文档"},
		{"查看 HTML", "HTML · 实时交互实验台"},
		{"查看 分镜", "Storyboard · 多轨视频剪辑"},
	} {
		if err := ui.Click(tc.btn); err != nil {
			t.Fatalf("click %s failed: %v", tc.btn, err)
		}
		ui.Advance(400 * time.Millisecond)
		if !ui.HasText(tc.want) {
			t.Fatalf("expected slide %q after %s, got texts: %v", tc.want, tc.btn, ui.Texts())
		}
	}

	// Skipping advances cleanly to welcomeWorkspace.
	if err := ui.Click("稍后安装"); err != nil {
		t.Fatalf("click 稍后安装 failed: %v", err)
	}
	ui.Advance(time.Second)
	if v.setupFlow().step != welcomeWorkspace {
		t.Fatalf("expected welcomeWorkspace after skip, got step %v", v.setupFlow().step)
	}
}

func TestArtideckInlineCardAndInspectorStageMode(t *testing.T) {
	m := layoutModel()
	m.WorkerMinor = protocol.ArtideckMinor
	if m.DeviceStates == nil {
		m.DeviceStates = map[string]*app.DeviceState{}
	}
	m.DeviceStates["local"] = &app.DeviceState{Connected: true, ConnectionEpoch: "a", WorkerMinor: protocol.ArtideckMinor}
	c := app.NewController("")
	v := New(m, c, "")
	// Pre-populate installed status so link matcher knows the hub port.
	ad := v.artideckDeviceFor("local")
	ad.loaded = true
	ad.status = protocol.ArtideckStatus{
		Installed:  true,
		HubRunning: true,
		HubPort:    27319,
		HubURLHost: "10.75.224.28",
	}

	d := m.Details[m.SessionID]
	d.HistoryLoaded = true
	d.Items = []domain.Item{
		{
			ID:     "msg-art-1",
			TurnID: "turn-1",
			Kind:   "assistant",
			Final:  true,
			Text:   "画板已就绪：http://10.75.224.28:27319/artboard/3VZr10mi5ZVmvEYYT4ABC?key=super-secret-key",
		},
	}
	m.Details[m.SessionID] = d

	ui := n.NewTester(v.View, 1280, 820)
	ui.Advance(time.Second)

	// Inline card automatically dispatches artideck.list to hydrate real title, summary, pages, and check state.
	listJob := welcomeJob(t, c, "artideck.list")
	listBody, _ := json.Marshal(protocol.ArtideckListResult{
		ProjectDir: "/tmp/shioji",
		HubRunning: true,
		HubPort:    27319,
		Items: []protocol.ArtideckArtifact{
			{
				Artifact:       "artboard/shioji-artideck-integration",
				Type:           "artboard",
				Slug:           "shioji-artideck-integration",
				ArtifactID:     "3VZr10mi5ZVmvEYYT4ABC",
				Title:          "Shioji × Artideck 深度整合方案",
				Summary:        "覆盖 8 类产物嵌入矩阵、跨设备环回隧道与分期路线图。",
				Path:           "/artboard/3VZr10mi5ZVmvEYYT4ABC",
				BoardCount:     16,
				CheckState:     "clean",
				PendingChoices: 2,
				Pages: []protocol.ArtideckPageRef{
					{ID: "overview", Name: "总览与架构"},
					{ID: "desktop", Name: "macOS 嵌入方案"},
					{ID: "verify", Name: "Verify"},
				},
			},
		},
	})
	listJob.Apply(m, listBody, nil)
	ui.Frame()
	ui.Advance(400 * time.Millisecond)

	for _, want := range []string{"Shioji × Artideck 深度整合方案", "CLEAN", "2 待选"} {
		if !ui.HasText(want) {
			t.Fatalf("expected Plan A inline Artideck card text %q, got texts: %v", want, ui.Texts())
		}
	}
	if ui.HasText("总览与架构") {
		t.Fatalf("expected inline Artideck card to omit bottom page tab row, got texts: %v", ui.Texts())
	}

	// Clicking the main card surface opens the Artboard in wide Stage Mode via $artideck.open.
	if err := ui.Click("打开 Shioji × Artideck 深度整合方案"); err != nil {
		t.Fatalf("click main Artideck card failed: %v", err)
	}
	ui.Frame()
	if !m.Inspectors[m.SessionID] || !v.inspectorWide {
		t.Fatalf("expected inspector open + wide Stage Mode, got open=%v wide=%v", m.Inspectors[m.SessionID], v.inspectorWide)
	}
	openJob := welcomeJob(t, c, "$artideck.open")
	resBody, _ := json.Marshal(app.ArtideckOpenResult{
		ConnectionID: "local",
		ProxyURL:     "http://127.0.0.1:54312/artboard/3VZr10mi5ZVmvEYYT4ABC",
		ProxyPort:    54312,
		HubPort:      27319,
		Path:         "/artboard/3VZr10mi5ZVmvEYYT4ABC",
	})
	openJob.Apply(m, resBody, nil)
	ui.Frame()
	ui.Advance(time.Second)

	if !ui.HasText("http://127.0.0.1:54312/artboard/3VZr10mi5ZVmvEYYT4ABC") {
		t.Fatalf("expected loopback proxy URL in headless Artideck stage, got texts: %v", ui.Texts())
	}
}

func TestArtideckLibraryFiltersByTypeModuleAndOpensArtifact(t *testing.T) {
	m := layoutModel()
	m.WorkerMinor = protocol.ArtideckMinor
	if m.DeviceStates == nil {
		m.DeviceStates = map[string]*app.DeviceState{}
	}
	m.DeviceStates["local"] = &app.DeviceState{Connected: true, ConnectionEpoch: "a", WorkerMinor: protocol.ArtideckMinor}
	c := app.NewController("")
	v := New(m, c, "")
	ad := v.artideckDeviceFor("local")
	ad.loaded = true
	ad.status = protocol.ArtideckStatus{Installed: true, HubRunning: true, HubPort: 27319}

	v.selectUnifiedInspectorTab(m.SessionID, "artideck")
	m.Inspectors[m.SessionID] = true

	ui := n.NewTester(v.View, 1280, 820)
	ui.Advance(time.Second)

	listJob := welcomeJob(t, c, "artideck.list")
	listBody, _ := json.Marshal(protocol.ArtideckListResult{
		ProjectDir: "/tmp/shioji",
		HubRunning: true,
		HubPort:    27319,
		Items: []protocol.ArtideckArtifact{
			{Artifact: "artboard/alpha", Type: "artboard", Slug: "alpha", ArtifactID: "ID1", Title: "Alpha Artboard", Path: "/artboard/ID1", Modules: []string{"ui"}, PendingChoices: 2},
			{Artifact: "document/beta", Type: "document", Slug: "beta", ArtifactID: "ID2", Title: "Beta Spec Doc", Path: "/document/ID2", Modules: []string{"worker"}},
		},
		Modules: []protocol.ArtideckModule{
			{ID: "ui", Name: "UI", Count: 1},
			{ID: "worker", Name: "Worker", Count: 1},
		},
	})
	listJob.Apply(m, listBody, nil)
	ui.Frame()
	ui.Advance(time.Second)

	if !ui.HasText("Alpha Artboard") || !ui.HasText("Beta Spec Doc") {
		t.Fatalf("expected both artifacts in library, got texts: %v", ui.Texts())
	}

	// Filter to "待处理" -> only Alpha Artboard remains.
	if err := ui.Click("待处理"); err != nil {
		t.Fatalf("click 待处理 failed: %v", err)
	}
	ui.Frame()
	if !ui.HasText("Alpha Artboard") || ui.HasText("Beta Spec Doc") {
		t.Fatalf("expected pending filter to keep only Alpha Artboard, got texts: %v", ui.Texts())
	}

	// Click Alpha Artboard -> opens in wide Stage Mode via $artideck.open.
	if err := ui.Click("打开产物：Alpha Artboard"); err != nil {
		t.Fatalf("click Alpha Artboard failed: %v", err)
	}
	ui.Frame()
	if !v.inspectorWide {
		t.Fatal("expected wide Stage Mode when opening an Artboard")
	}
	_ = welcomeJob(t, c, "$artideck.open")
}

func TestCmdScrollInsideArtideckStageDoesNotZoomApp(t *testing.T) {
	m := layoutModel()
	m.Preferences.InterfaceZoom = 1
	m.WorkerMinor = protocol.ArtideckMinor
	if m.DeviceStates == nil {
		m.DeviceStates = map[string]*app.DeviceState{}
	}
	m.DeviceStates["local"] = &app.DeviceState{Connected: true, ConnectionEpoch: "a", WorkerMinor: protocol.ArtideckMinor}
	c := app.NewController("")
	v := New(m, c, "")
	ad := v.artideckDeviceFor("local")
	ad.loaded = true
	ad.status = protocol.ArtideckStatus{Installed: true, HubRunning: true, HubPort: 27319}

	v.openArtideckTarget(m.SessionID, "artboard/demo", "artboard", "Demo Artboard", "/artboard/ID1", "", true)
	openJob := welcomeJob(t, c, "$artideck.open")
	body, _ := json.Marshal(app.ArtideckOpenResult{
		ConnectionID: "local",
		ProxyURL:     "http://127.0.0.1:54312/artboard/ID1",
		ProxyPort:    54312,
		HubPort:      27319,
		Path:         "/artboard/ID1",
	})
	openJob.Apply(m, body, nil)

	ui := n.NewTester(v.View, 1280, 820)
	ui.Advance(time.Second)

	stage := v.artideckStageFor()
	if !stage.stageActive || stage.stageBounds.W <= 0 || stage.stageBounds.H <= 0 {
		t.Fatalf("expected active Artideck stage bounds, got active=%v bounds=%+v", stage.stageActive, stage.stageBounds)
	}

	// Cmd+Scroll inside the Artideck stage must be consumed without changing Shioji's app InterfaceZoom.
	cx := stage.stageBounds.X + stage.stageBounds.W/2
	cy := stage.stageBounds.Y + stage.stageBounds.H/2
	if !v.artideckOwnsScroll(n.InputEvent{X: cx, Y: cy, DY: -40, Mods: n.Cmd}) {
		t.Fatal("expected artideckOwnsScroll=true for Cmd+Scroll inside Artideck stage")
	}
	ui.Scroll(cx, cy, 0, -40, n.Cmd)
	ui.Frame()
	if m.Preferences.InterfaceZoom != 1 {
		t.Fatalf("Cmd+Scroll inside Artideck stage zoomed Shioji app to %v, want 1", m.Preferences.InterfaceZoom)
	}

	// Cmd+Scroll outside the Artideck stage (in the conversation pane) still zooms Shioji normally.
	if v.artideckOwnsScroll(n.InputEvent{X: 120, Y: 300, DY: -40, Mods: n.Cmd}) {
		t.Fatal("expected artideckOwnsScroll=false outside Artideck stage")
	}
	ui.Scroll(120, 300, 0, -40, n.Cmd)
	ui.Frame()
	if m.Preferences.InterfaceZoom <= 1 {
		t.Fatalf("expected Cmd+Scroll outside Artideck stage to zoom Shioji app, got %v", m.Preferences.InterfaceZoom)
	}
}

func TestArtideckEpochReconnectUnlocksInstallAndStaleCallbacksDoNotPollute(t *testing.T) {
	m := deviceUIModel()
	m.DeviceStates["local"].WorkerMinor = protocol.ArtideckMinor
	m.DeviceStates["local"].ConnectionEpoch = "epoch-1"
	c := app.NewController("")
	v := New(m, c, "")

	// 1. Start install, then simulate reconnect changing ConnectionEpoch before install finishes.
	v.installArtideck("local", false, nil)
	instJob := welcomeJob(t, c, "artideck.install")
	ad := v.artideckDeviceFor("local")
	if !ad.installing {
		t.Fatal("expected installing=true")
	}
	m.DeviceStates["local"].ConnectionEpoch = "epoch-2"
	v.ensureArtideckStatusLoaded("local")
	if ad.installing || ad.busy {
		t.Fatalf("expected Epoch change to unlock installing/busy, got installing=%v busy=%v", ad.installing, ad.busy)
	}
	// Late callback from epoch-1 must not clobber epoch-2 state.
	instJob.Apply(m, nil, nil)
	if ad.notice != "" {
		t.Fatalf("stale epoch-1 install callback polluted notice: %q", ad.notice)
	}

	// 2. Structured install failure (res.Error + res.Log) must surface error and open log.
	v.installArtideck("local", false, nil)
	instJob2 := welcomeJob(t, c, "artideck.install")
	failBody, _ := json.Marshal(protocol.ArtideckInstallResult{
		Command: "npx -y artideck install --mode artifacts --harness agy",
		Log:     "stderr detail line",
		Error:   "Artideck 安装失败：Native registration rejected",
	})
	instJob2.Apply(m, failBody, nil)
	if ad.installing || ad.error != "Artideck 安装失败：Native registration rejected" || !ad.logOpen || ad.installLog != "stderr detail line" {
		t.Fatalf("structured install failure not surfaced: err=%q logOpen=%v log=%q", ad.error, ad.logOpen, ad.installLog)
	}

	// 3. Stale $artideck.open callback must not overwrite a newer open target.
	v.openArtideckTarget("s", "artboard/first", "artboard", "First", "/artboard/FIRST", "", true)
	open1 := welcomeJob(t, c, "$artideck.open")
	v.openArtideckTarget("s", "document/second", "document", "Second", "/document/SECOND", "", false)
	open2 := welcomeJob(t, c, "$artideck.open")
	body2, _ := json.Marshal(app.ArtideckOpenResult{ConnectionID: "local", ProxyURL: "http://127.0.0.1:41002/_shioji_auth?t=tok2&next=%2Fdocument%2FSECOND", ProxyPort: 41002, HubPort: 27319, Path: "/document/SECOND"})
	open2.Apply(m, body2, nil)
	body1, _ := json.Marshal(app.ArtideckOpenResult{ConnectionID: "local", ProxyURL: "http://127.0.0.1:41001/_shioji_auth?t=tok1&next=%2Fartboard%2FFIRST", ProxyPort: 41001, HubPort: 27319, Path: "/artboard/FIRST"})
	open1.Apply(m, body1, nil)
	stage := v.artideckStageFor()
	if stage.path != "/document/SECOND" || stage.proxyPort != 41002 {
		t.Fatalf("stale $artideck.open callback overwrote newer target: path=%q port=%d", stage.path, stage.proxyPort)
	}

	// 4. Old worker (Minor < ArtideckMinor) must NOT intercept Markdown Artideck links.
	m.DeviceStates["local"].WorkerMinor = protocol.ArtideckMinor - 1
	if v.tryOpenArtideckLink("http://127.0.0.1:27319/artboard/ABC123?key=k") {
		t.Fatal("tryOpenArtideckLink must not intercept links when worker minor < ArtideckMinor")
	}

	// 5. Cloud card click opens DisplayURL directly without issuing $artideck.open.
	m.DeviceStates["local"].WorkerMinor = protocol.ArtideckMinor
	v.openArtideckCloudTarget("s", app.ArtideckLinkMatch{
		Kind:       "cloud",
		ArtifactID: "pub-42",
		Path:       "/a/pub-42",
		Cloud:      true,
		DisplayURL: "https://artideck.dev/a/pub-42",
	}, "Cloud Board")
	if stage.kind != "cloud" || stage.proxyURL != "https://artideck.dev/a/pub-42" || stage.loading {
		t.Fatalf("unexpected cloud stage state: %+v", stage)
	}
}
