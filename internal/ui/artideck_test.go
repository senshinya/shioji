package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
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
	inline := bounds("打开 画板")
	resumed := bounds("请看文档。")
	last := bounds("最后一段正文")
	trailing := bounds("打开 文档")

	if inline.H < 180 {
		t.Errorf("artboard card should reserve fixed hero height from frame 1, got %.1f DIP", inline.H)
	}
	if trailing.H >= 120 {
		t.Errorf("document card should stay compact 2-row height, got %.1f DIP", trailing.H)
	}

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

	for _, want := range []string{"v1.120.4", "运行中", "无头检查", "自动发布到 Cloud", "隧道与诊断"} {
		if !ui.HasText(want) {
			t.Fatalf("missing installed Artideck row %q in texts: %v", want, ui.Texts())
		}
	}
	if ui.HasText("回调接入") {
		t.Fatalf("did not expect unactionable 回调接入 row in installed Artideck view: %v", ui.Texts())
	}

	if err := ui.Click("重新检测"); err != nil {
		t.Fatal(err)
	}
	_ = welcomeJob(t, c, "artideck.status")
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

	// Clicking the main card surface opens the Artboard in Stage Mode via $artideck.open.
	if err := ui.Click("打开 Shioji × Artideck 深度整合方案"); err != nil {
		t.Fatalf("click main Artideck card failed: %v", err)
	}
	ui.Frame()
	if !m.Inspectors[m.SessionID] || !v.artideckStageOpen(m.SessionID) || v.inspectorWide {
		t.Fatalf("expected inspector open in default Stage Mode (not full-cover maximized), got open=%v stageOpen=%v wide=%v", m.Inspectors[m.SessionID], v.artideckStageOpen(m.SessionID), v.inspectorWide)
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

	// Click Alpha Artboard -> opens in Stage Mode via $artideck.open.
	if err := ui.Click("打开产物：Alpha Artboard"); err != nil {
		t.Fatalf("click Alpha Artboard failed: %v", err)
	}
	ui.Frame()
	if !v.artideckStageOpen(m.SessionID) || v.inspectorWide {
		t.Fatalf("expected default Stage Mode when opening an Artboard, got stageOpen=%v wide=%v", v.artideckStageOpen(m.SessionID), v.inspectorWide)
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

func TestArtideckCardFixedHeightBoundedHydrationRetryAndV73Fallback(t *testing.T) {
	// Tiny valid JPEG payload for preview assertions.
	tinyJPEG := "/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAgGBgcGBQgHBwcJCQgKDBQNDAsLDBkSEw8UHRofHh0aHBwgJC4nICIsIxwcKDcpLDAxNDQ0Hyc5PTgyPC4zNDL/wAALCAABAAEBAREA/8QAFAABAAAAAAAAAAAAAAAAAAAACf/EABQQAQAAAAAAAAAAAAAAAAAAAAD/2gAIAQEAAD8AVN//2Q=="

	m := layoutModel()
	m.WorkerMinor = protocol.ArtideckCardMinor
	m.DeviceStates["local"] = &app.DeviceState{
		Connected:       true,
		ConnectionEpoch: "ep-1",
		WorkerMinor:     protocol.ArtideckCardMinor,
	}
	d := m.Details["s"]
	d.Items = []domain.Item{{
		ID:    "reply-1",
		Kind:  "assistant",
		Final: true,
		Text: strings.Join([]string{
			"先看两个产物：",
			"[主画板](http://127.0.0.1:27319/artboard/BOARD1?key=k)",
			"[方案文档](http://127.0.0.1:27319/document/DOC1?key=k)",
			"[云端链接](https://artideck.dev/a/CLOUD9)",
		}, "\n"),
	}}
	m.Details["s"] = d

	c := app.NewController("")
	v := New(m, c, "")
	ad := v.artideckDeviceFor("local")
	ad.loaded = true
	ad.status = protocol.ArtideckStatus{Installed: true, HubRunning: true, HubPort: 27319}

	ui := n.NewTester(v.View, 1160, 820)
	ui.SetDark(true)
	ui.Frame()

	// 1. Frame 1: artboard already has full Hero height (>= 180 DIP), document & cloud are compact (< 100 DIP),
	//    and only 1 artideck.card request is in-flight at a time (bounded serialization).
	boardBefore, ok := ui.Find("打开 主画板")
	if !ok || boardBefore.H < 180 {
		t.Fatalf("expected fixed hero height on frame 1 for artboard, ok=%v rect=%+v", ok, boardBefore)
	}
	docBefore, ok := ui.Find("打开 方案文档")
	if !ok || docBefore.H >= 100 {
		t.Fatalf("expected compact 2-row height on frame 1 for document, ok=%v rect=%+v", ok, docBefore)
	}
	cloudBefore, ok := ui.Find("打开 云端链接")
	if !ok || cloudBefore.H >= 100 {
		t.Fatalf("expected compact 2-row height on frame 1 for cloud link, ok=%v rect=%+v", ok, cloudBefore)
	}

	firstJob := welcomeJob(t, c, "artideck.card")
	// Queue must not dispatch a second concurrent artideck.* read while first is in flight.
	for len(c.Jobs) > 0 {
		extra := <-c.Jobs
		if strings.HasPrefix(extra.Method, "artideck.") {
			t.Fatalf("expected at most 1 artideck.card in flight per connection, got extra %q", extra.Method)
		}
	}

	// 2. Transient notSent failure on first card must NOT permanently lock it; reconnecting retries and succeeds.
	firstJob.Apply(m, nil, &protocol.RemoteError{Code: "notSent", Message: "queue busy"})
	// Second queued card (document) pumps immediately after first finishes.
	docJob := welcomeJob(t, c, "artideck.card")
	docQuery, ok := docJob.Input.(protocol.ArtideckCardQuery)
	if !ok || docQuery.Path != "/document/DOC1" || docQuery.IncludePreview {
		t.Fatalf("expected document artideck.card with IncludePreview=false, got %+v", docJob.Input)
	}
	docResp, _ := json.Marshal(protocol.ArtideckCardResult{
		Path: "/document/DOC1",
		Meta: &protocol.ArtideckArtifact{
			Artifact:   "document/android-plan",
			Type:       "document",
			Slug:       "android-plan",
			ArtifactID: "DOC1",
			Title:      "Shioji Android 方案",
			Path:       "/document/DOC1",
			CheckState: "clean",
		},
	})
	docJob.Apply(m, docResp, nil)
	ui.Frame()

	// Cloud card must never have queued a worker RPC.
	for len(c.Jobs) > 0 {
		extra := <-c.Jobs
		if strings.HasPrefix(extra.Method, "artideck.") {
			t.Fatalf("unexpected RPC after local cards drained (cloud must not query worker): %q", extra.Method)
		}
	}

	// Document card updated its title in place with ZERO height change!
	docAfter, ok := ui.Find("打开 Shioji Android 方案")
	if !ok {
		t.Fatalf("expected updated document title, got texts: %v", ui.Texts())
	}
	if diff := docAfter.H - docBefore.H; diff < -0.5 || diff > 0.5 {
		t.Fatalf("document card height shifted on metadata arrival: before=%.1f after=%.1f", docBefore.H, docAfter.H)
	}

	// 3. Reconnect (epoch change) clears backoff and retries the previously failed artboard card.
	m.DeviceStates["local"].ConnectionEpoch = "ep-2"
	ui.Frame()
	retryJob := welcomeJob(t, c, "artideck.card")
	boardQuery, ok := retryJob.Input.(protocol.ArtideckCardQuery)
	if !ok || boardQuery.Path != "/artboard/BOARD1" || !boardQuery.IncludePreview || boardQuery.Theme != "dark" {
		t.Fatalf("expected artboard retry with IncludePreview=true Theme=dark, got %+v", retryJob.Input)
	}
	boardResp, _ := json.Marshal(protocol.ArtideckCardResult{
		Path: "/artboard/BOARD1",
		Meta: &protocol.ArtideckArtifact{
			Artifact:       "artboard/home",
			Type:           "artboard",
			Slug:           "home",
			ArtifactID:     "BOARD1",
			Title:          "首页视觉画板",
			Path:           "/artboard/BOARD1",
			BoardCount:     4,
			PendingChoices: 1,
		},
		PreviewJPEG: tinyJPEG,
		Theme:       "dark",
	})
	retryJob.Apply(m, boardResp, nil)
	ui.Advance(250 * time.Millisecond)

	// Artboard card updated title + preview image with ZERO height shift from Frame 1!
	boardAfter, ok := ui.Find("打开 首页视觉画板")
	if !ok {
		t.Fatalf("expected updated artboard title, got texts: %v", ui.Texts())
	}
	if diff := boardAfter.H - boardBefore.H; diff < -0.5 || diff > 0.5 {
		t.Fatalf("artboard hero height shifted after preview arrival: before=%.1f after=%.1f", boardBefore.H, boardAfter.H)
	}

	// 4. Legacy v73 worker must NOT call artideck.card and instead uses artideck.list + artideck.thumbnail.
	m73 := layoutModel()
	m73.WorkerMinor = protocol.ArtideckMinor
	m73.DeviceStates["local"] = &app.DeviceState{
		Connected:       true,
		ConnectionEpoch: "ep-73",
		WorkerMinor:     protocol.ArtideckMinor,
	}
	d73 := m73.Details["s"]
	d73.Items = []domain.Item{{
		ID:    "reply-73",
		Kind:  "assistant",
		Final: true,
		Text:  "[旧端画板](http://127.0.0.1:27319/artboard/OLD73?key=k)",
	}}
	m73.Details["s"] = d73
	c73 := app.NewController("")
	v73 := New(m73, c73, "")
	ad73 := v73.artideckDeviceFor("local")
	ad73.loaded = true
	ad73.status = protocol.ArtideckStatus{Installed: true, HubRunning: true, HubPort: 27319}
	ui73 := n.NewTester(v73.View, 1160, 820)
	ui73.Frame()

	sawList, sawThumb := false, false
	for len(c73.Jobs) > 0 {
		j := <-c73.Jobs
		if j.Method == "artideck.card" {
			t.Fatal("v73 worker must not receive artideck.card RPC")
		}
		if j.Method == "artideck.list" {
			sawList = true
		}
		if j.Method == "artideck.thumbnail" {
			sawThumb = true
		}
	}
	if !sawList || !sawThumb {
		t.Fatalf("expected v73 fallback to dispatch artideck.list and artideck.thumbnail, got list=%v thumb=%v", sawList, sawThumb)
	}
}

func TestArtideckLiveStandalonePromotionKeepsProseStableAndZeroHeroShift(t *testing.T) {
	m := layoutModel()
	m.WorkerMinor = protocol.ArtideckCardMinor
	m.DeviceStates["local"] = &app.DeviceState{
		Connected:       true,
		ConnectionEpoch: "ep-live",
		WorkerMinor:     protocol.ArtideckCardMinor,
	}
	d := m.Details["s"]
	d.Items = []domain.Item{{
		ID:    "live-reply",
		Kind:  "assistant",
		Final: false,
		Text:  "第一段正文\n\nhttp://127.0.0.1:27319/artboard/LIVE1",
	}}
	m.Details["s"] = d

	c := app.NewController("")
	v := New(m, c, "")
	ad := v.artideckDeviceFor("local")
	ad.loaded = true
	ad.status = protocol.ArtideckStatus{Installed: true, HubRunning: true, HubPort: 27319}

	ui := n.NewTester(v.View, 1160, 820)
	ui.SetPreferences(n.Preferences{ReduceMotion: true})
	ui.Frame()

	proseBefore, ok := ui.Find("第一段正文")
	if !ok {
		t.Fatalf("missing initial prose in %v", ui.Texts())
	}

	// Stream closes the standalone URL line and appends following prose.
	d.Items[0].Text = "第一段正文\n\nhttp://127.0.0.1:27319/artboard/LIVE1?key=k\n\n后续正文"
	m.Details["s"] = d
	ui.Frame()

	proseAfter, ok := ui.Find("第一段正文")
	if !ok {
		t.Fatalf("missing prose after promotion in %v", ui.Texts())
	}
	if diff := proseAfter.Y - proseBefore.Y; diff < -0.5 || diff > 0.5 {
		t.Fatalf("preceding prose shifted on link promotion: before=%.1f after=%.1f", proseBefore.Y, proseAfter.Y)
	}
	cardBefore, ok := ui.Find("打开 画板")
	if !ok || cardBefore.H < 180 {
		t.Fatalf("promoted artboard card did not reserve hero height immediately: ok=%v rect=%+v", ok, cardBefore)
	}

	cardJob := welcomeJob(t, c, "artideck.card")
	resp, _ := json.Marshal(protocol.ArtideckCardResult{
		Path: "/artboard/LIVE1",
		Meta: &protocol.ArtideckArtifact{
			Artifact:   "artboard/live-board",
			Type:       "artboard",
			Slug:       "live-board",
			ArtifactID: "LIVE1",
			Title:      "实时画板",
			Path:       "/artboard/LIVE1",
			BoardCount: 3,
		},
	})
	cardJob.Apply(m, resp, nil)
	ui.Frame()

	cardAfter, ok := ui.Find("打开 实时画板")
	if !ok {
		t.Fatalf("expected hydrated title after artideck.card, got texts: %v", ui.Texts())
	}
	if diff := cardAfter.H - cardBefore.H; diff < -0.5 || diff > 0.5 {
		t.Fatalf("promoted artboard card changed height after hydration: before=%.1f after=%.1f", cardBefore.H, cardAfter.H)
	}
}

func TestArtideckCardContextMenuOpensInSystemBrowser(t *testing.T) {
	m := layoutModel()
	m.WorkerMinor = protocol.ArtideckCardMinor
	m.DeviceStates["local"] = &app.DeviceState{
		Connected:       true,
		ConnectionEpoch: "ep-ctx",
		WorkerMinor:     protocol.ArtideckCardMinor,
	}
	d := m.Details["s"]
	d.Items = []domain.Item{{
		ID:    "reply-ctx",
		Kind:  "assistant",
		Final: true,
		Text: strings.Join([]string{
			"[主画板](http://127.0.0.1:27319/artboard/BOARD1?page=p2&key=secret-key)",
			"[方案文档](http://127.0.0.1:27319/document/DOC1?key=secret-key)",
			"[云端链接](https://artideck.dev/a/CLOUD9)",
		}, "\n"),
	}}
	m.Details["s"] = d

	c := app.NewController("")
	v := New(m, c, "")
	ad := v.artideckDeviceFor("local")
	ad.loaded = true
	ad.status = protocol.ArtideckStatus{Installed: true, HubRunning: true, HubPort: 27319}

	ui := n.NewTester(v.View, 1160, 820)
	ui.Frame()

	// Drain initial card hydration job.
	for len(c.Jobs) > 0 {
		<-c.Jobs
	}

	// 1. Right-click local/remote Artboard card -> "在系统浏览器中打开" opens authenticated loopback proxy URL without opening inspector.
	if err := ui.RightClick("打开 主画板"); err != nil {
		t.Fatalf("right click artboard card failed: %v", err)
	}
	if err := ui.Click("在系统浏览器中打开"); err != nil {
		t.Fatalf("click 在系统浏览器中打开 failed: %v", err)
	}
	if m.Inspectors["s"] {
		t.Fatal("opening in system browser should not open the right inspector")
	}
	openJob := welcomeJob(t, c, "$artideck.open")
	in, ok := openJob.Input.(app.ArtideckOpenInput)
	if !ok || in.Path != "/artboard/BOARD1" || in.Page != "p2" {
		t.Fatalf("unexpected $artideck.open input: %+v", openJob.Input)
	}
	proxyURL := "http://127.0.0.1:52123/_shioji_auth?t=tok&next=%2Fartboard%2FBOARD1%3Fpage%3Dp2"
	body, _ := json.Marshal(app.ArtideckOpenResult{
		ConnectionID: "local",
		ProxyURL:     proxyURL,
		ProxyPort:    52123,
		HubPort:      27319,
		Path:         "/artboard/BOARD1",
	})
	openJob.Apply(m, body, nil)
	if got := ui.OpenedURLs(); len(got) != 1 || got[0] != proxyURL {
		t.Fatalf("expected system browser to open loopback proxy URL %q, got %v", proxyURL, got)
	}

	// 2. Right-click Cloud card -> "在系统浏览器中打开" opens Cloud URL directly with zero worker RPC.
	if err := ui.RightClick("打开 云端链接"); err != nil {
		t.Fatalf("right click cloud card failed: %v", err)
	}
	if err := ui.Click("在系统浏览器中打开"); err != nil {
		t.Fatalf("click 在系统浏览器中打开 on cloud card failed: %v", err)
	}
	for len(c.Jobs) > 0 {
		if j := <-c.Jobs; j.Method == "$artideck.open" {
			t.Fatal("cloud card browser open must not dispatch $artideck.open")
		}
	}
	if got := ui.OpenedURLs(); len(got) != 2 || got[1] != "https://artideck.dev/a/CLOUD9" {
		t.Fatalf("expected cloud URL opened in system browser, got %v", got)
	}

	// 3. Right-click compact document card -> "复制链接" copies sanitized URL without ?key=.
	if err := ui.RightClick("打开 方案文档"); err != nil {
		t.Fatalf("right click document card failed: %v", err)
	}
	if err := ui.Click("复制链接"); err != nil {
		t.Fatalf("click 复制链接 failed: %v", err)
	}
	if got := ui.Clipboard(); got != "http://127.0.0.1:27319/document/DOC1" {
		t.Fatalf("expected sanitized URL in clipboard, got %q", got)
	}
}

func TestArtideckStatusErrorDoesNotMarkUninstalledOrHideCapability(t *testing.T) {
	m := deviceUIModel()
	m.DeviceStates["local"].WorkerMinor = protocol.ArtideckMinor
	c := app.NewController("")
	v := New(m, c, "")
	v.devices = true
	v.selectedDevice = "local"
	v.deviceTab = "artideck"

	ui := n.NewTester(v.View, 1240, 820)
	ui.Advance(time.Second)

	stJob := welcomeJob(t, c, "artideck.status")
	stJob.Apply(m, nil, errors.New("status probe timed out"))
	ui.Frame()
	ui.Advance(time.Second)

	if ad := v.artideckDeviceFor("local"); ad.loaded {
		t.Fatal("failed artideck.status must not mark device status as loaded")
	}
	if !v.hasArtideckCapability("s") {
		t.Fatal("failed artideck.status must not hide the Artideck inspector tab")
	}
	if !ui.HasText("status probe timed out") {
		t.Fatalf("expected status error banner, got texts: %v", ui.Texts())
	}
	if ui.HasText("尚未安装 Artideck") {
		t.Fatalf("failed artideck.status must not render uninstalled onboarding UI, got texts: %v", ui.Texts())
	}
	if err := ui.Click("重新检测"); err != nil {
		t.Fatalf("expected clickable 重新检测 after status failure: %v", err)
	}
	_ = welcomeJob(t, c, "artideck.status")

	// Opening the inspector sidebar must NOT eagerly dispatch artideck.status when artideck.list succeeds with artifacts or a live Hub.
	m2 := layoutModel()
	m2.DeviceStates["local"] = &app.DeviceState{
		Connected:       true,
		ConnectionEpoch: "ep-1",
		WorkerMinor:     protocol.ArtideckCardMinor,
	}
	m2.Inspectors["s"] = true
	c2 := app.NewController("")
	v2 := New(m2, c2, "")
	v2.selectUnifiedInspectorTab("s", "artideck")

	ui2 := n.NewTester(v2.View, 1280, 820)
	ui2.Advance(time.Second)

	var listJob *app.Job
	for len(c2.Jobs) > 0 {
		j := <-c2.Jobs
		switch j.Method {
		case "artideck.status":
			t.Fatalf("inspector must not eagerly dispatch artideck.status before artideck.list finishes empty")
		case "artideck.list":
			jj := j
			listJob = &jj
		}
	}
	if listJob == nil {
		t.Fatal("expected artideck.list job from inspector")
	}
	listBody, _ := json.Marshal(protocol.ArtideckListResult{
		ProjectDir: "/repo",
		HubRunning: true,
		HubPort:    27319,
		Items: []protocol.ArtideckArtifact{{
			Artifact:   "artboard/alpha",
			Type:       "artboard",
			Slug:       "alpha",
			ArtifactID: "ALPHA1",
			Path:       "/artboard/ALPHA1",
			Title:      "Alpha Board",
		}},
	})
	listJob.Apply(m2, listBody, nil)
	ui2.Frame()
	if !ui2.HasText("Alpha Board") || ui2.HasText("此设备尚未安装 Artideck") {
		t.Fatalf("expected inspector library to show loaded artifact without status probe, got %v", ui2.Texts())
	}
	for len(c2.Jobs) > 0 {
		if j := <-c2.Jobs; j.Method == "artideck.status" {
			t.Fatal("inspector must not dispatch artideck.status when Hub is running and items exist")
		}
	}

	// Only when artideck.list returns empty AND HubRunning=false should the inspector lazily run a quick status check.
	m3 := layoutModel()
	m3.DeviceStates["local"] = &app.DeviceState{
		Connected:       true,
		ConnectionEpoch: "ep-2",
		WorkerMinor:     protocol.ArtideckCardMinor,
	}
	m3.Inspectors["s"] = true
	c3 := app.NewController("")
	v3 := New(m3, c3, "")
	v3.selectUnifiedInspectorTab("s", "artideck")
	ui3 := n.NewTester(v3.View, 1280, 820)
	ui3.Advance(time.Second)
	emptyListJob := welcomeJob(t, c3, "artideck.list")
	emptyBody, _ := json.Marshal(protocol.ArtideckListResult{ProjectDir: "/repo", HubRunning: false})
	emptyListJob.Apply(m3, emptyBody, nil)
	ui3.Frame()
	quickJob := welcomeJob(t, c3, "artideck.status")
	if q, ok := quickJob.Input.(protocol.ArtideckStatusQuery); !ok || !q.Quick {
		t.Fatalf("expected lazy inspector artideck.status to use Quick mode, got %#v", quickJob.Input)
	}
	quickJob.Apply(m3, nil, errors.New("status probe timed out"))
	ui3.Frame()
	if ui3.HasText("此设备尚未安装 Artideck") || !v3.hasArtideckCapability("s") {
		t.Fatalf("failed lazy status check must not hide inspector or claim uninstalled: %v", ui3.Texts())
	}
}

func TestArtideckStageDefaultMinWidthMaximizeAndRestore(t *testing.T) {
	m := layoutModel()
	m.InspectorWidth = inspectorMinWidth
	m.WorkerMinor = protocol.ArtideckCardMinor
	m.DeviceStates = map[string]*app.DeviceState{
		"local": {Connected: true, ConnectionEpoch: "ep-1", WorkerMinor: protocol.ArtideckCardMinor},
	}
	d := m.Details["s"]
	d.Items = []domain.Item{{
		ID:     "a1",
		Kind:   "assistant",
		Status: "completed",
		Final:  true,
		Text:   "设计文档：\n\n[方案文档](http://127.0.0.1:27319/document/DOC1)",
	}}
	m.Details["s"] = d
	c := app.NewController("")
	v := New(m, c, "")
	ad := v.artideckDeviceFor("local")
	ad.loaded = true
	ad.status = protocol.ArtideckStatus{Installed: true, HubRunning: true, HubPort: 27319}

	const winW = 1440
	ui := n.NewTester(v.View, winW, 860)
	ui.Advance(time.Second)

	// 1. Opening the Artideck library (no artifact open) uses the normal inspectorMinWidth.
	v.selectUnifiedInspectorTab("s", "artideck")
	m.Inspectors["s"] = true
	ui.Frame()
	ui.Advance(time.Second)

	panel, ok := ui.Find("更改侧栏")
	if !ok {
		t.Fatal("expected inspector panel to be rendered")
	}
	if panel.W != inspectorMinWidth {
		t.Fatalf("Artideck library width = %.1f, want normal inspectorMinWidth %d", panel.W, inspectorMinWidth)
	}

	// 2. Opening a Document artifact from the conversation card uses the wide stage minimum width by default.
	available := float32(winW) - v.currentSidebarWidth
	limit := available - inspectorMinConversationWidth
	wantStageMin := artideckStageMinWidth(available, limit)

	if err := ui.Click("打开 方案文档"); err != nil {
		t.Fatalf("click document card failed: %v", err)
	}
	ui.Frame()
	ui.Advance(time.Second)

	panel, ok = ui.Find("更改侧栏")
	if !ok {
		t.Fatal("expected Artideck stage panel")
	}
	if panel.W < wantStageMin-1 || panel.W > wantStageMin+1 {
		t.Fatalf("default Artideck artifact width = %.1f, want stage minimum %.1f", panel.W, wantStageMin)
	}
	if !ui.HasText("设计文档：") {
		t.Fatal("expected conversation pane to remain visible alongside default Artideck stage width")
	}

	// 3. Clicking the maximize button ("占满会话区") expands the stage to cover the entire conversation area.
	if err := ui.Click("占满会话区"); err != nil {
		t.Fatalf("click 占满会话区 failed: %v", err)
	}
	ui.Frame()
	ui.Advance(time.Second)

	panel, ok = ui.Find("更改侧栏")
	if !ok {
		t.Fatal("expected maximized Artideck stage panel")
	}
	if panel.W < available-1 || panel.W > available+1 {
		t.Fatalf("maximized Artideck stage width = %.1f, want full conversation area %.1f", panel.W, available)
	}
	if ui.HasText("设计文档：") {
		t.Fatal("expected conversation pane to be completely covered when Artideck stage is maximized")
	}

	// 4. Clicking "恢复默认宽度" returns to the stage minimum width and reveals the conversation again.
	if err := ui.Click("恢复默认宽度"); err != nil {
		t.Fatalf("click 恢复默认宽度 failed: %v", err)
	}
	ui.Frame()
	ui.Advance(time.Second)

	panel, _ = ui.Find("更改侧栏")
	if panel.W < wantStageMin-1 || panel.W > wantStageMin+1 {
		t.Fatalf("restored Artideck stage width = %.1f, want stage minimum %.1f", panel.W, wantStageMin)
	}
	if !ui.HasText("设计文档：") {
		t.Fatal("expected conversation pane visible again after restoring stage width")
	}

	// 5. Maximizing again and clicking "‹ 产物库" restores normal inspectorMinWidth.
	if err := ui.Click("占满会话区"); err != nil {
		t.Fatalf("click 占满会话区 failed: %v", err)
	}
	ui.Frame()
	ui.Advance(time.Second)
	if err := ui.Click("‹ 产物库"); err != nil {
		t.Fatalf("click ‹ 产物库 failed: %v", err)
	}
	ui.Frame()
	ui.Advance(time.Second)

	panel, _ = ui.Find("更改侧栏")
	if panel.W != inspectorMinWidth {
		t.Fatalf("returning to Artideck library width = %.1f, want normal inspectorMinWidth %d", panel.W, inspectorMinWidth)
	}

	// 6. Opening an artifact from the library ALSO starts at wantStageMin, and switching to Changes restores inspectorMinWidth.
	v.openArtideckTarget("s", "document/spec", "document", "Spec Doc", "/document/SPEC", "", false)
	ui.Frame()
	ui.Advance(time.Second)
	panel, _ = ui.Find("更改侧栏")
	if panel.W < wantStageMin-1 || panel.W > wantStageMin+1 {
		t.Fatalf("library-opened artifact width = %.1f, want stage minimum %.1f", panel.W, wantStageMin)
	}
	if err := ui.Click("更改"); err != nil {
		t.Fatalf("switch to 更改 tab failed: %v", err)
	}
	ui.Frame()
	ui.Advance(time.Second)
	panel, _ = ui.Find("更改侧栏")
	if panel.W != inspectorMinWidth {
		t.Fatalf("switching to Changes tab width = %.1f, want normal inspectorMinWidth %d", panel.W, inspectorMinWidth)
	}
}

func TestArtideckStageAcceptanceCapture(t *testing.T) {
	outDir := os.Getenv("SHIOJI_ARTIDECK_ACCEPTANCE_DIR")
	if outDir == "" {
		t.Skip("set SHIOJI_ARTIDECK_ACCEPTANCE_DIR to render native Artideck acceptance screenshots and motion frames")
	}

	writePNG := func(path string, img image.Image) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, img); err != nil {
			f.Close()
			t.Fatal(err)
		}
		f.Close()
	}

	drainArtideckJobs := func(c *app.Controller, m *app.Model) {
		for len(c.Jobs) > 0 {
			j := <-c.Jobs
			switch j.Method {
			case "artideck.list":
				body, _ := json.Marshal(protocol.ArtideckListResult{
					ProjectDir: "/Users/bytedance/Downloads/shioji",
					HubRunning: true,
					HubPort:    27319,
					Items: []protocol.ArtideckArtifact{
						{Artifact: "artboard/alpha", Type: "artboard", Slug: "alpha", ArtifactID: "ALPHA1", Title: "Alpha Artboard", Summary: "核心画板布局与交互稿", Path: "/artboard/ALPHA1", BoardCount: 6, PendingChoices: 2, CheckState: "clean"},
						{Artifact: "document/spec", Type: "document", Slug: "spec", ArtifactID: "DOC1", Title: "方案文档", Summary: "Artideck 侧栏宽度与图标对齐说明", Path: "/document/DOC1"},
					},
				})
				if j.Apply != nil {
					j.Apply(m, body, nil)
				}
			case "$artideck.open":
				in, _ := j.Input.(app.ArtideckOpenInput)
				path := in.Path
				if path == "" {
					path = "/document/DOC1"
				}
				body, _ := json.Marshal(app.ArtideckOpenResult{
					ConnectionID: "local",
					ProxyURL:     "http://127.0.0.1:54312" + path,
					ProxyPort:    54312,
					HubPort:      27319,
					Artifact:     in.Artifact,
					Path:         path,
					Version:      "1.144.0",
				})
				if j.Apply != nil {
					j.Apply(m, body, nil)
				}
			}
		}
	}

	buildFixture := func(dark bool) (*app.Model, *app.Controller, *View) {
		m := layoutModel()
		m.InspectorWidth = inspectorMinWidth
		m.WorkerMinor = protocol.ArtideckCardMinor
		if dark {
			m.Preferences.Appearance = "dark"
		} else {
			m.Preferences.Appearance = "light"
		}
		m.DeviceStates = map[string]*app.DeviceState{
			"local": {Connected: true, ConnectionEpoch: "ep-acc", WorkerMinor: protocol.ArtideckCardMinor},
		}
		d := m.Details["s"]
		d.Items = []domain.Item{
			{ID: "u1", Kind: "user", Final: true, Text: "整理一下 Artideck 侧栏宽度和图标对齐方案"},
			{
				ID:     "a1",
				Kind:   "assistant",
				Status: "completed",
				Final:  true,
				Text:   "已整理好文档与画板：\n\n[方案文档](http://127.0.0.1:27319/document/DOC1)\n\n[Alpha Artboard](http://127.0.0.1:27319/artboard/ALPHA1)",
			},
		}
		m.Details["s"] = d
		c := app.NewController("")
		v := New(m, c, "")
		ad := v.artideckDeviceFor("local")
		ad.loaded = true
		ad.status = protocol.ArtideckStatus{Installed: true, HubRunning: true, HubPort: 27319}
		return m, c, v
	}

	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}

		// 1. High-DPI (2x Retina) static acceptance screenshots.
		t.Run("screenshots-"+theme, func(t *testing.T) {
			m, c, v := buildFixture(dark)
			ui := n.NewTester(macViewWithTrafficLights(v), 1440, 860)
			ui.SetDark(dark)
			ui.SetScale(2)
			ui.Frame()
			drainArtideckJobs(c, m)
			ui.Advance(time.Second)

			// 01: Artideck library at normal 312 DIP width
			v.selectUnifiedInspectorTab("s", "artideck")
			m.Inspectors["s"] = true
			ui.Frame()
			ui.Advance(time.Second)
			drainArtideckJobs(c, m)
			ui.Frame()
			ui.Advance(200 * time.Millisecond)
			writePNG(filepath.Join(outDir, "screenshots", fmt.Sprintf("01-library-312-%s.png", theme)), ui.Image())

			// 02: Opened artifact from conversation card -> default wide stage minimum width (~792 DIP) + aligned toolbar icons
			if err := ui.Click("打开 方案文档"); err != nil {
				t.Fatalf("click document card: %v", err)
			}
			ui.Frame()
			drainArtideckJobs(c, m)
			ui.Advance(time.Second)
			stageImg := ui.Image()
			writePNG(filepath.Join(outDir, "screenshots", fmt.Sprintf("02-stage-default-wide-%s.png", theme)), stageImg)

			// Crop 2x close-up of the aligned refresh + open-in-browser icons in the Artideck stage sub-toolbar.
			if rReload, ok1 := ui.Find("刷新当前视图"); ok1 {
				if rExt, ok2 := ui.Find("在浏览器中打开"); ok2 {
					pad := float32(14)
					rect := image.Rect(
						int((rReload.X-pad)*2),
						int((rReload.Y-pad)*2),
						int((rExt.X+rExt.W+pad)*2),
						int((rExt.Y+rExt.H+pad)*2),
					).Intersect(stageImg.Bounds())
					writePNG(filepath.Join(outDir, "screenshots", fmt.Sprintf("05-toolbar-icons-closeup-%s.png", theme)), stageImg.SubImage(rect))
				}
			}

			// 03: Click "占满会话区" -> covers entire conversation area (1200 DIP)
			if err := ui.Click("占满会话区"); err != nil {
				t.Fatalf("click 占满会话区: %v", err)
			}
			ui.Frame()
			ui.Advance(time.Second)
			writePNG(filepath.Join(outDir, "screenshots", fmt.Sprintf("03-stage-maximized-%s.png", theme)), ui.Image())

			// 04: Switch to Changes tab -> restores normal 312 DIP width & conversation visible
			if err := ui.Click("更改"); err != nil {
				t.Fatalf("click 更改: %v", err)
			}
			ui.Frame()
			ui.Advance(time.Second)
			writePNG(filepath.Join(outDir, "screenshots", fmt.Sprintf("04-changes-restored-312-%s.png", theme)), ui.Image())
		})

		// 2. Real-time 30fps native interaction video frames (1440x860 @ 1x -> H.264 MP4).
		t.Run("video-"+theme, func(t *testing.T) {
			frameDir := filepath.Join(outDir, "frames-"+theme)
			if err := os.MkdirAll(frameDir, 0o755); err != nil {
				t.Fatal(err)
			}
			m, c, v := buildFixture(dark)
			v.selectUnifiedInspectorTab("s", "artideck")
			m.Inspectors["s"] = true
			ui := n.NewTester(macViewWithTrafficLights(v), 1440, 860)
			ui.SetDark(dark)
			ui.SetScale(1)
			ui.Frame()
			drainArtideckJobs(c, m)
			ui.Advance(500 * time.Millisecond)

			const fps = 30
			step := time.Second / fps
			totalFrames := 270 // 9.0 seconds @ 30fps
			for frame := 0; frame < totalFrames; frame++ {
				switch frame {
				case 25: // 0.83s: Open Document artifact from conversation card -> default stage min width
					_ = ui.Click("打开 方案文档")
					ui.Frame()
					drainArtideckJobs(c, m)
				case 75: // 2.50s: Click "占满会话区" -> completely covers conversation pane
					_ = ui.Click("占满会话区")
					ui.Frame()
				case 125: // 4.17s: Click "恢复默认宽度" -> returns to default stage min width
					_ = ui.Click("恢复默认宽度")
					ui.Frame()
				case 165: // 5.50s: Click "‹ 产物库" -> returns to normal 312 DIP library width
					_ = ui.Click("‹ 产物库")
					ui.Frame()
					drainArtideckJobs(c, m)
				case 205: // 6.83s: Open Alpha Artboard from library -> expands to default stage min width
					_ = ui.Click("打开产物：Alpha Artboard")
					ui.Frame()
					drainArtideckJobs(c, m)
				case 240: // 8.00s: Switch to "更改" tab -> restores normal 312 DIP width
					_ = ui.Click("更改")
					ui.Frame()
				}
				ui.Advance(step)
				drainArtideckJobs(c, m)
				writePNG(filepath.Join(frameDir, fmt.Sprintf("frame-%04d.png", frame)), ui.Image())
			}
		})
	}
}
