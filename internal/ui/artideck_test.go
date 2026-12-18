package ui

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/appupdate"
	"shioji/internal/chromium"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestArtideckCoversSlowChromiumUntilFirstFrame(t *testing.T) {
	ready, checks := false, 0
	ui := n.NewTester(func() {
		artideckFirstFrameCover(n.Current().Now().Add(-time.Minute), func() bool {
			checks++
			return ready
		}, func() { t.Fatal("idle time counted against the first page") })
	}, 540, 720)
	ui.Advance(6 * time.Second)
	if !ui.HasText("正在加载 Artideck…") {
		t.Fatal("slow cold start exposed the empty native view")
	}
	if _, ok := ui.Find("Artideck 加载曲线"); !ok {
		t.Fatal("no loading curve while waiting for Chromium")
	}
	ready = true
	ui.Advance(40 * time.Millisecond)
	if ui.HasText("正在加载 Artideck…") {
		t.Fatal("first frame still covered")
	}
	if _, ok := ui.Find("Artideck 加载曲线"); ok {
		t.Fatal("curve still visible over Chromium")
	}
	atPaint := checks
	ui.Advance(time.Second)
	if checks != atPaint {
		t.Fatal("still polling after the first frame")
	}
}

func TestArtideckTimeoutStartsAtNavigation(t *testing.T) {
	failures := 0
	ui := n.NewTester(func() {
		artideckFirstFrameCover(n.Current().Now().Add(-time.Hour), func() bool { return false }, func() { failures++ })
	}, 540, 720)
	ui.Advance(14 * time.Second)
	if failures != 0 {
		t.Fatal("idle renderer timed out too early")
	}
	ui.Advance(2 * time.Second)
	if failures != 1 {
		t.Fatalf("stalled renderer failures = %d", failures)
	}
}

func TestArtideckLoadingCurveMotion(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		v := New(layoutModel(), nil, "")
		stage := &artideckStageUI{loading: true}
		ui := n.NewTester(func() {
			v.artideckStageContent(n.Current().Theme(), stage)
		}, 540, 720)
		ui.SetPreferences(n.Preferences{ReduceMotion: reduced})
		ui.Advance(400 * time.Millisecond)
		r, ok := ui.Find("Artideck 加载曲线")
		if !ok || r.W != 168 || r.H != 168 || r.X+r.W/2 != 270 {
			t.Fatalf("missing or misaligned Artideck loader: %+v", r)
		}
		before := copyFrame(ui)
		ui.Advance(300 * time.Millisecond)
		area := image.Rect(int(r.X), int(r.Y), int(r.X+r.W), int(r.Y+r.H))
		changed := differentPixels(before, ui.Image(), area)
		if reduced && changed != 0 || !reduced && changed < 100 {
			t.Fatalf("Artideck loader motion: reduced=%v changed=%d", reduced, changed)
		}
	}
}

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
	v.Sync()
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
	v.Sync()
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
	v.Sync()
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
	v.Sync()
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
	v.Sync()
	ui.Advance(time.Second)

	stJob := welcomeJob(t, c, "artideck.status")
	body, _ := json.Marshal(protocol.ArtideckStatus{
		Installed:   false,
		NodeVersion: "v22.14.0",
		NodeOK:      true,
	})
	stJob.Apply(m, body, nil)
	v.Sync()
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

func TestArtideckDirectLinkKeepsIDInPathOnly(t *testing.T) {
	m := layoutModel()
	m.DeviceStates["local"] = &app.DeviceState{Connected: true, WorkerMinor: protocol.ArtideckMinor}
	c := app.NewController("")
	v := New(m, c, "")
	for _, path := range []string{"/artboard/M4lTUDhjcxSZV02vhxRfE", "/verify/abc123", "/document/Ab_c-D"} {
		if !v.tryOpenArtideckLink("http://127.0.0.1:27319" + path + "?key=secret&page=verify") {
			t.Fatalf("did not handle %s", path)
		}
		in := welcomeJob(t, c, "$artideck.open").Input.(app.ArtideckOpenInput)
		if in.Artifact != "" || in.Path != path || in.Page != "verify" || in.SessionID != m.SessionID {
			t.Fatalf("link ID must stay in the viewer path: %+v", in)
		}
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
	v.Sync()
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
	v.Sync()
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
	if in := openJob.Input.(app.ArtideckOpenInput); in.Artifact != "artboard/shioji-artideck-integration" || in.Path != "/artboard/3VZr10mi5ZVmvEYYT4ABC" {
		t.Fatalf("loaded card must keep its project slug and viewer path: %+v", in)
	}
	resBody, _ := json.Marshal(app.ArtideckOpenResult{
		ConnectionID: "local",
		ProxyURL:     "http://127.0.0.1:54312/artboard/3VZr10mi5ZVmvEYYT4ABC",
		ProxyPort:    54312,
		HubPort:      27319,
		Path:         "/artboard/3VZr10mi5ZVmvEYYT4ABC",
	})
	openJob.Apply(m, resBody, nil)
	v.Sync()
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
	v.Sync()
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
	v.Sync()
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
	v.Sync()
	ui.Advance(time.Second)

	stage := v.artideckStageFor("s")
	if !stage.stageActive || stage.stageBounds.W <= 0 || stage.stageBounds.H <= 0 {
		t.Fatalf("expected active Artideck stage bounds, got active=%v bounds=%+v", stage.stageActive, stage.stageBounds)
	}

	// Cmd+Scroll inside the Artideck stage must be consumed without changing Shioji's app InterfaceZoom.
	cx := stage.stageBounds.X + stage.stageBounds.W/2
	cy := stage.stageBounds.Y + stage.stageBounds.H/2
	if !v.artideckOwnsScroll(n.ScrollEvent{X: cx, Y: cy, DY: -40, Mods: n.Cmd}) {
		t.Fatal("expected artideckOwnsScroll=true for Cmd+Scroll inside Artideck stage")
	}
	ui.Wheel(n.Point{X: cx, Y: cy}, 0, -40, true, n.Cmd)
	ui.Frame()
	if m.Preferences.InterfaceZoom != 1 {
		t.Fatalf("Cmd+Scroll inside Artideck stage zoomed Shioji app to %v, want 1", m.Preferences.InterfaceZoom)
	}

	// Cmd+Scroll outside the Artideck stage (in the conversation pane) still zooms Shioji normally.
	if v.artideckOwnsScroll(n.ScrollEvent{X: 120, Y: 300, DY: -40, Mods: n.Cmd}) {
		t.Fatal("expected artideckOwnsScroll=false outside Artideck stage")
	}
	ui.Wheel(n.Point{X: 120, Y: 300}, 0, -40, true, n.Cmd)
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
	stage := v.artideckStageFor("s")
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

	m.Preferences.Appearance = "dark"
	ui := n.NewTester(v.View, 1160, 820)
	ui.SetDark(true)
	v.Sync()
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
	v.Sync()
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

	// 3. Reconnect (epoch change) clears backoff and retries the previously failed artboard card
	//    in two phases: fast metadata (IncludePreview=false) first, then async preview (IncludePreview=true).
	m.DeviceStates["local"].ConnectionEpoch = "ep-2"
	v.Sync()
	ui.Frame()
	retryMetaJob := welcomeJob(t, c, "artideck.card")
	boardMetaQuery, ok := retryMetaJob.Input.(protocol.ArtideckCardQuery)
	if !ok || boardMetaQuery.Path != "/artboard/BOARD1" || boardMetaQuery.IncludePreview {
		t.Fatalf("expected artboard retry metadata first with IncludePreview=false, got %+v", retryMetaJob.Input)
	}
	boardMetaResp, _ := json.Marshal(protocol.ArtideckCardResult{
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
	})
	retryMetaJob.Apply(m, boardMetaResp, nil)
	v.Sync()
	ui.Frame()

	// Title and badges hydrate immediately while preview is still loading asynchronously.
	boardAfterMeta, ok := ui.Find("打开 首页视觉画板")
	if !ok {
		t.Fatalf("expected updated artboard title before preview arrival, got texts: %v", ui.Texts())
	}
	if diff := boardAfterMeta.H - boardBefore.H; diff < -0.5 || diff > 0.5 {
		t.Fatalf("artboard hero height shifted after metadata arrival: before=%.1f after=%.1f", boardBefore.H, boardAfterMeta.H)
	}

	retryPreviewJob := welcomeJob(t, c, "artideck.card")
	boardQuery, ok := retryPreviewJob.Input.(protocol.ArtideckCardQuery)
	if !ok || boardQuery.Path != "/artboard/BOARD1" || !boardQuery.IncludePreview || boardQuery.Theme != "dark" {
		t.Fatalf("expected artboard preview second with IncludePreview=true Theme=dark, got %+v", retryPreviewJob.Input)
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
	retryPreviewJob.Apply(m, boardResp, nil)
	v.Sync()
	ui.Advance(250 * time.Millisecond)

	// Artboard card retains exact hero height through preview arrival.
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
	v.Sync()
	ui.Frame()

	proseBefore, ok := ui.Find("第一段正文")
	if !ok {
		t.Fatalf("missing initial prose in %v", ui.Texts())
	}

	// Stream closes the standalone URL line and appends following prose.
	d.Items[0].Text = "第一段正文\n\nhttp://127.0.0.1:27319/artboard/LIVE1?key=k\n\n后续正文"
	m.Details["s"] = d
	v.Sync()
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
	v.Sync()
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
	v.Sync()
	ui.Advance(time.Second)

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
	if !ok || in.Artifact != "" || in.Path != "/artboard/BOARD1" || in.Page != "p2" {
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
	v.Sync()
	ui.Advance(time.Second)

	stJob := welcomeJob(t, c, "artideck.status")
	stJob.Apply(m, nil, errors.New("status probe timed out"))
	v.Sync()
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
	v.Sync()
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
	v.Sync()
	ui3.Frame()
	quickJob := welcomeJob(t, c3, "artideck.status")
	if q, ok := quickJob.Input.(protocol.ArtideckStatusQuery); !ok || !q.Quick {
		t.Fatalf("expected lazy inspector artideck.status to use Quick mode, got %#v", quickJob.Input)
	}
	quickJob.Apply(m3, nil, errors.New("status probe timed out"))
	v.Sync()
	ui3.Frame()
	if ui3.HasText("此设备尚未安装 Artideck") || !v3.hasArtideckCapability("s") {
		t.Fatalf("failed lazy status check must not hide inspector or claim uninstalled: %v", ui3.Texts())
	}
}

func artideckSessionModel() *app.Model {
	m := layoutModel()
	for _, id := range []string{"second", "third"} {
		session := domain.Session{ID: id, WorkspaceID: m.WorkspaceID, Title: id, Status: "completed"}
		m.Snapshot.Sessions = append(m.Snapshot.Sessions, session)
		m.Details[id] = domain.SessionDetail{Session: session, HistoryLoaded: true}
	}
	m.WorkerMinor = protocol.ArtideckCardMinor
	m.DeviceStates = map[string]*app.DeviceState{
		"local": {Connected: true, ConnectionEpoch: "a", WorkerMinor: m.WorkerMinor, Snapshot: m.Snapshot, Readiness: m.Readiness},
	}
	return m
}

func TestArtideckStageFollowsInspectorSession(t *testing.T) {
	m := artideckSessionModel()
	v := New(m, nil, "")
	open := func(id, title string) {
		v.focusedView().openArtideckCloudTarget(id, app.ArtideckLinkMatch{
			ArtifactID: id, DisplayURL: "https://artideck.dev/a/" + id,
		}, title)
	}
	open("s", "First board")
	ui := n.NewTester(v.View, 1440, 860)
	v.Sync()
	ui.Advance(time.Second)
	check := func(want, absent string) {
		t.Helper()
		ui.Advance(time.Second)
		if !ui.HasText(want) || ui.HasText(absent) {
			t.Fatalf("session %s wants %q without %q, got %v", v.focusedSessionID(), want, absent, ui.Texts())
		}
	}
	check("First board", "工作区产物库")
	first := v.artideckStageFor("s")
	first.chromium = &chromium.Board{}
	v.navigateSession("second", "w")
	ui.Advance(time.Second)
	if err := ui.Click("Artideck"); err != nil {
		t.Fatal(err)
	}
	check("工作区产物库", "First board")
	if _, badge := v.hasArtideckPendingBadge("second"); badge || v.artideckStageOpen("second") || ui.HasText("返回画布") {
		t.Fatal("fresh session inherited a board action or badge")
	}
	open("second", "Second board")
	check("Second board", "First board")
	if first.chromium != nil || first.stageActive || v.artideckRendererStage != v.artideckStageFor("second") {
		t.Fatal("renderer did not transfer to the second session")
	}
	v.navigateSession("s", "w")
	check("First board", "Second board")
	if err := ui.Click("‹ 产物库"); err != nil {
		t.Fatal(err)
	}
	check("返回画布", "First board")
	v.openParallel("second")
	check("Second board", "First board")
	m.Inspectors["third"] = true
	v.navigateSession("third", "w")
	check("工作区产物库", "Second board")
	v.closeParallel()
	check("返回画布", "Second board")
	if err := ui.Click("返回画布"); err != nil {
		t.Fatal(err)
	}
	check("First board", "Second board")
}

func TestArtideckLibraryClearsPreviousSessionWhileOffline(t *testing.T) {
	m := artideckSessionModel()
	c := app.NewController("")
	v := New(m, c, "")
	v.refreshArtideckLibrary("s")
	body, _ := json.Marshal(protocol.ArtideckListResult{
		Items: []protocol.ArtideckArtifact{{Title: "First board", PendingChoices: 1}},
	})
	welcomeJob(t, c, "artideck.list").Apply(m, body, nil)
	if _, badge := v.hasArtideckPendingBadge("second"); badge {
		t.Fatal("pending badge belongs to the first session")
	}
	v.refreshArtideckLibrary("s")
	late := welcomeJob(t, c, "artideck.list")
	m.DeviceStates["local"].Connected = false
	v.refreshArtideckLibrary("second")
	late.Apply(m, body, nil)
	if lib := v.artideckLibraryFor(); lib.loading || len(lib.result.Items) != 0 {
		t.Fatal("offline library retained the previous session's result")
	}
}

func TestArtideckLateOpenStaysInOriginalSession(t *testing.T) {
	m := artideckSessionModel()
	c := app.NewController("")
	v := New(m, c, "")
	open := func(id string) app.Job {
		v.openArtideckTarget(id, "artboard/"+id, "artboard", "Board "+id, "/artboard/"+id, "", true)
		return welcomeJob(t, c, "$artideck.open")
	}
	first := open("s")
	v.navigateSession("second", "w")
	second := open("second")
	for _, job := range []app.Job{second, first} {
		in := job.Input.(app.ArtideckOpenInput)
		body, _ := json.Marshal(app.ArtideckOpenResult{ProxyURL: "http://127.0.0.1:54312" + in.Path})
		job.Apply(m, body, nil)
	}
	for _, id := range []string{"s", "second"} {
		stage := v.artideckStageFor(id)
		if stage.loading || stage.proxyURL != "http://127.0.0.1:54312/artboard/"+id || stage.title != "Board "+id {
			t.Fatalf("session %s lost its target after out-of-order replies", id)
		}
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
	v.Sync()
	ui.Advance(time.Second)

	// 1. Opening the Artideck library (no artifact open) uses the normal inspectorMinWidth.
	v.selectUnifiedInspectorTab("s", "artideck")
	m.Inspectors["s"] = true
	v.Sync()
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

func TestInspectorReopensAfterArtideckWithoutOvershoot(t *testing.T) {
	m := layoutModel()
	const winW, wantWidth = 1440, 326
	m.InspectorWidth = wantWidth
	m.WorkerMinor = protocol.ArtideckCardMinor
	m.DeviceStates["local"] = &app.DeviceState{Connected: true, WorkerMinor: protocol.ArtideckCardMinor}
	v := New(m, nil, "")
	ui := n.NewTester(v.View, winW, 860)
	v.Sync()
	ui.Advance(time.Second)
	v.openArtideckTarget("s", "document/spec", "document", "Spec", "/document/SPEC", "", false)
	ui.Advance(time.Second)
	if panel, ok := ui.Find("更改侧栏"); !ok || panel.W <= m.InspectorWidth {
		t.Fatalf("expected wide Artideck stage, got %+v", panel)
	}
	if err := ui.Click("关闭更改侧栏"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	if err := ui.Click("更改"); err != nil {
		t.Fatal(err)
	}

	var previous float32
	var sawIntermediate bool
	for frame := range 18 {
		ui.Frame()
		panel, ok := ui.Find("更改侧栏")
		if !ok {
			continue
		}
		// The column clips the panel at the window edge while opening.
		visible := winW - panel.X
		if visible > wantWidth+1 || visible < previous-1 {
			t.Fatalf("frame %d: visible width went from %.1f to %.1f on the way to %d", frame, previous, visible, wantWidth)
		}
		sawIntermediate = sawIntermediate || (visible > 0 && visible < wantWidth)
		previous = visible
	}
	if !sawIntermediate || previous != wantWidth {
		t.Fatalf("expected animated opening to %d DIP, got %.1f", wantWidth, previous)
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
			v.Sync()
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
			v.Sync()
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

func makeArtideckDemoPreviewJPEG(t *testing.T, dark bool) string {
	t.Helper()
	const w, h = 440, 148
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{244, 246, 250, 255}
	cardA := color.RGBA{255, 255, 255, 255}
	accent := color.RGBA{56, 128, 255, 255}
	accent2 := color.RGBA{42, 188, 128, 255}
	bar := color.RGBA{214, 222, 234, 255}
	if dark {
		bg = color.RGBA{22, 25, 31, 255}
		cardA = color.RGBA{34, 39, 48, 255}
		accent = color.RGBA{92, 156, 255, 255}
		accent2 = color.RGBA{64, 214, 152, 255}
		bar = color.RGBA{64, 72, 86, 255}
	}
	fillRect := func(x0, y0, x1, y1 int, col color.RGBA) {
		for y := max(0, y0); y < min(h, y1); y++ {
			for x := max(0, x0); x < min(w, x1); x++ {
				img.SetRGBA(x, y, col)
			}
		}
	}
	fillRect(0, 0, w, h, bg)
	// Two mock artboard canvases side by side.
	fillRect(20, 18, 206, 130, cardA)
	fillRect(230, 18, 420, 130, cardA)
	fillRect(34, 32, 140, 44, accent)
	fillRect(34, 54, 186, 62, bar)
	fillRect(34, 70, 168, 78, bar)
	fillRect(34, 92, 110, 114, accent2)
	fillRect(244, 32, 356, 44, accent2)
	fillRect(244, 54, 402, 114, bar)

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func cropHeroPixels(img *image.RGBA, cardRect n.Rect, scale int) *image.RGBA {
	x0 := int(cardRect.X)*scale + 2*scale
	y0 := int(cardRect.Y)*scale + 2*scale
	x1 := int(cardRect.X+cardRect.W)*scale - 2*scale
	y1 := int(cardRect.Y+144) * scale
	b := img.Bounds()
	x0, y0 = max(b.Min.X, x0), max(b.Min.Y, y0)
	x1, y1 = min(b.Max.X, x1), min(b.Max.Y, y1)
	out := image.NewRGBA(image.Rect(0, 0, max(1, x1-x0), max(1, y1-y0)))
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			out.SetRGBA(x-x0, y-y0, img.RGBAAt(x, y))
		}
	}
	return out
}

func imageMeanAbsDiff(a, b *image.RGBA) float64 {
	bounds := a.Bounds()
	if bounds != b.Bounds() || bounds.Empty() {
		return 0
	}
	var sum float64
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			ca, cb := a.RGBAAt(x, y), b.RGBAAt(x, y)
			sum += float64(absInt(int(ca.R)-int(cb.R)) + absInt(int(ca.G)-int(cb.G)) + absInt(int(ca.B)-int(cb.B)))
		}
	}
	return sum / float64(bounds.Dx()*bounds.Dy()*3)
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func imagePixelSpread(img *image.RGBA) int {
	b := img.Bounds()
	minLum, maxLum := 255, 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			lum := (int(c.R)*299 + int(c.G)*587 + int(c.B)*114) / 1000
			if lum < minLum {
				minLum = lum
			}
			if lum > maxLum {
				maxLum = lum
			}
		}
	}
	return maxLum - minLum
}

func TestArtideckHeroCardSpoilerAndUnspoiler(t *testing.T) {
	captureDir := os.Getenv("SHIOJI_SPOILER_CAPTURE_DIR")
	for _, dark := range []bool{true, false} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		t.Run(mode, func(t *testing.T) {
			m := layoutModel()
			if dark {
				m.Preferences.Appearance = "dark"
			} else {
				m.Preferences.Appearance = "light"
			}
			m.WorkerMinor = protocol.ArtideckCardMinor
			m.DeviceStates = map[string]*app.DeviceState{
				"local": {Connected: true, ConnectionEpoch: "ep-spoiler", WorkerMinor: protocol.ArtideckCardMinor},
			}
			c := app.NewController("")
			v := New(m, c, "")
			ad := v.artideckDeviceFor("local")
			ad.loaded = true
			ad.status = protocol.ArtideckStatus{Installed: true, HubRunning: true, HubPort: 27319}

			d := m.Details[m.SessionID]
			d.HistoryLoaded = true
			d.Items = []domain.Item{{
				ID:     "msg-spoiler",
				TurnID: "turn-1",
				Kind:   "assistant",
				Final:  true,
				Text:   "新画板已生成：\n\nhttp://127.0.0.1:27319/artboard/SPOIL1?key=secret",
			}}
			m.Details[m.SessionID] = d

			const scale = 2
			ui := n.NewTester(v.View, 1160, 760)
			ui.SetDark(dark)
			ui.SetScale(scale)
			v.Sync()
			ui.Frame()

			cardRect, ok := ui.Find("打开 画板")
			if !ok || cardRect.H < 180 {
				t.Fatalf("expected fixed hero card geometry on frame 1, ok=%v rect=%+v", ok, cardRect)
			}

			// While artideck.card is still in flight, the hero area displays animated Telegram-style spoiler particles + mist.
			shotSpoil0 := cropHeroPixels(ui.Image(), cardRect, scale)
			if spread := imagePixelSpread(shotSpoil0); spread < 20 {
				t.Fatalf("%s spoiler frame should show mist + sparkle contrast, got luminance spread=%d", mode, spread)
			}
			if captureDir != "" {
				saveVerifyPNG(t, captureDir, fmt.Sprintf("spoiler-%s-01-loading-t0.png", mode), ui)
			}

			ui.Advance(260 * time.Millisecond)
			shotSpoil1 := cropHeroPixels(ui.Image(), cardRect, scale)
			if diff := imageMeanAbsDiff(shotSpoil0, shotSpoil1); diff < 0.3 {
				t.Fatalf("%s spoiler particles should drift and twinkle while loading, got mean diff=%.3f", mode, diff)
			}
			if captureDir != "" {
				saveVerifyPNG(t, captureDir, fmt.Sprintf("spoiler-%s-02-loading-t260ms.png", mode), ui)
			}

			// Phase 1: fast metadata arrives first (IncludePreview=false) -> footer hydrates immediately
			// while the Hero preview area remains in Telegram Spoiler state.
			metaJob := welcomeJob(t, c, "artideck.card")
			metaQuery, ok := metaJob.Input.(protocol.ArtideckCardQuery)
			if !ok || metaQuery.IncludePreview {
				t.Fatalf("expected metadata-only first artideck.card (IncludePreview=false), got %+v", metaJob.Input)
			}
			metaObj := &protocol.ArtideckArtifact{
				Artifact:   "artboard/spoiler-demo",
				Type:       "artboard",
				ArtifactID: "SPOIL1",
				Title:      "交互方案对比画板",
				Path:       "/artboard/SPOIL1",
				BoardCount: 6,
				CheckState: "clean",
			}
			metaResp, _ := json.Marshal(protocol.ArtideckCardResult{
				Path: "/artboard/SPOIL1",
				Meta: metaObj,
			})
			metaJob.Apply(m, metaResp, nil)
			v.Sync()
			ui.Frame()

			if _, ok := ui.Find("打开 交互方案对比画板"); !ok {
				t.Fatalf("expected footer title to hydrate immediately after metadata-only RPC, got texts: %v", ui.Texts())
			}

			// Phase 2: async preview JPEG arrives -> triggers Telegram unspoiler animation.
			previewJob := welcomeJob(t, c, "artideck.card")
			previewQuery, ok := previewJob.Input.(protocol.ArtideckCardQuery)
			if !ok || !previewQuery.IncludePreview || previewQuery.Theme != mode {
				t.Fatalf("expected second artideck.card to request preview (IncludePreview=true Theme=%s), got %+v", mode, previewJob.Input)
			}
			resp, _ := json.Marshal(protocol.ArtideckCardResult{
				Theme:       mode,
				Path:        "/artboard/SPOIL1",
				Meta:        metaObj,
				PreviewJPEG: makeArtideckDemoPreviewJPEG(t, dark),
			})
			previewJob.Apply(m, resp, nil)
			v.Sync()
			ui.Frame()

			ui.Advance(140 * time.Millisecond)
			if captureDir != "" {
				saveVerifyPNG(t, captureDir, fmt.Sprintf("spoiler-%s-03-unspoil-140ms.png", mode), ui)
			}
			shotUnspoilEarly := cropHeroPixels(ui.Image(), cardRect, scale)

			ui.Advance(100 * time.Millisecond) // 240ms into Telegram unspoiler circular wipe
			if captureDir != "" {
				saveVerifyPNG(t, captureDir, fmt.Sprintf("spoiler-%s-04-unspoil-240ms.png", mode), ui)
			}
			shotUnspoilMid := cropHeroPixels(ui.Image(), cardRect, scale)

			ui.Advance(460 * time.Millisecond) // 700ms -> fully revealed
			if captureDir != "" {
				saveVerifyPNG(t, captureDir, fmt.Sprintf("spoiler-%s-05-revealed.png", mode), ui)
			}
			shotRevealed := cropHeroPixels(ui.Image(), cardRect, scale)

			cardAfter, ok := ui.Find("打开 交互方案对比画板")
			if !ok {
				t.Fatalf("expected hydrated title after card response, got texts: %v", ui.Texts())
			}
			if dH := cardAfter.H - cardRect.H; dH < -0.5 || dH > 0.5 {
				t.Fatalf("hero card height shifted during spoiler->unspoiler: before=%.1f after=%.1f", cardRect.H, cardAfter.H)
			}
			if diff := imageMeanAbsDiff(shotUnspoilEarly, shotRevealed); diff < 2.0 {
				t.Fatalf("%s early unspoiler frame should still be blurred/veiled compared to final revealed image (diff=%.3f)", mode, diff)
			}
			if diff := imageMeanAbsDiff(shotUnspoilMid, shotRevealed); diff < 0.4 {
				t.Fatalf("%s mid unspoiler frame should still be transitioning into final image (diff=%.3f)", mode, diff)
			}
		})
	}
}

func TestArtideckHeroCardSpoilerVideoCapture(t *testing.T) {
	outDir := os.Getenv("SHIOJI_SPOILER_VIDEO_DIR")
	if outDir == "" {
		t.Skip("set SHIOJI_SPOILER_VIDEO_DIR to record 60fps native Artideck spoiler/unspoiler MP4 videos")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	loadShowcaseB64 := func(name string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join("assets", "artideck", name))
		if err != nil {
			t.Fatal(err)
		}
		return base64.StdEncoding.EncodeToString(raw)
	}

	const (
		winW        = 960
		winH        = 740
		scale       = 2
		fps         = 60
		totalFrames = 330 // 5.5s @ 60fps
	)
	step := time.Second / fps

	for _, dark := range []bool{true, false} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		t.Run(mode, func(t *testing.T) {
			m := layoutModel()
			m.Preferences.Appearance = mode
			m.WorkerMinor = protocol.ArtideckCardMinor
			m.DeviceStates = map[string]*app.DeviceState{
				"local": {Connected: true, ConnectionEpoch: "ep-video", WorkerMinor: protocol.ArtideckCardMinor},
			}
			c := app.NewController("")
			v := New(m, c, "")
			ad := v.artideckDeviceFor("local")
			ad.loaded = true
			ad.status = protocol.ArtideckStatus{Installed: true, HubRunning: true, HubPort: 27319}

			d := m.Details[m.SessionID]
			d.HistoryLoaded = true
			d.Items = nil
			m.Details[m.SessionID] = d

			ui := n.NewTester(macViewWithTrafficLights(v), winW, winH)
			ui.SetDark(dark)
			ui.SetScale(scale)
			v.Sync()
			ui.Frame()

			// Begin live streaming assistant reply with Card 1's URL having just passed '?':
			// metadata prefetches BEFORE Card 1 even promotes into the conversation!
			d.Items = []domain.Item{{
				ID:     "msg-spoiler-video",
				TurnID: "turn-1",
				Kind:   "assistant",
				Final:  false,
				Text:   "已生成两份 Artideck 视觉产物，点击卡片即可在右侧画布展开：\n\nhttp://127.0.0.1:27319/artboard/BOARDV1?key=pre",
			}}
			m.Details[m.SessionID] = d
			v.Sync()
			ui.Frame()

			boardB64 := loadShowcaseB64("artboard-" + mode + ".jpg")
			whiteboardB64 := loadShowcaseB64("whiteboard-" + mode + ".jpg")
			boardMeta := &protocol.ArtideckArtifact{
				Artifact:       "artboard/ui-directions",
				Type:           "artboard",
				ArtifactID:     "BOARDV1",
				Title:          "Shioji 交互方案对比画板",
				Path:           "/artboard/BOARDV1",
				BoardCount:     8,
				CheckState:     "clean",
				PendingChoices: 2,
			}
			wbMeta := &protocol.ArtideckArtifact{
				Artifact:   "whiteboard/system-flow",
				Type:       "whiteboard",
				ArtifactID: "WBV1",
				Title:      "多设备状态同步架构白板",
				Path:       "/whiteboard/WBV1",
				CheckState: "clean",
			}
			boardMetaResp, _ := json.Marshal(protocol.ArtideckCardResult{Path: "/artboard/BOARDV1", Meta: boardMeta})
			wbMetaResp, _ := json.Marshal(protocol.ArtideckCardResult{Path: "/whiteboard/WBV1", Meta: wbMeta})
			boardPreviewResp, _ := json.Marshal(protocol.ArtideckCardResult{Theme: mode, Path: "/artboard/BOARDV1", Meta: boardMeta, PreviewJPEG: boardB64})
			wbPreviewResp, _ := json.Marshal(protocol.ArtideckCardResult{Theme: mode, Path: "/whiteboard/WBV1", Meta: wbMeta, PreviewJPEG: whiteboardB64})

			mp4Path := filepath.Join(outDir, fmt.Sprintf("artideck-spoiler-%s.mp4", mode))
			ff := exec.Command(
				"ffmpeg", "-y",
				"-f", "rawvideo",
				"-pix_fmt", "rgba",
				"-s", fmt.Sprintf("%dx%d", winW*scale, winH*scale),
				"-r", fmt.Sprintf("%d", fps),
				"-i", "-",
				"-c:v", "libx264",
				"-pix_fmt", "yuv420p",
				"-crf", "17",
				"-preset", "fast",
				"-movflags", "+faststart",
				mp4Path,
			)
			stdin, err := ff.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			ff.Stderr = &stderr
			if err := ff.Start(); err != nil {
				t.Fatalf("start ffmpeg: %v", err)
			}

			var boardMetaJob, wbMetaJob, boardPreviewJob, wbPreviewJob *app.Job
			drainPending := func() {
				for {
					select {
					case job := <-c.Jobs:
						q, ok := job.Input.(protocol.ArtideckCardQuery)
						if !ok {
							continue
						}
						j := job
						switch {
						case q.Path == "/artboard/BOARDV1" && !q.IncludePreview && boardMetaJob == nil:
							boardMetaJob = &j
						case q.Path == "/whiteboard/WBV1" && !q.IncludePreview && wbMetaJob == nil:
							wbMetaJob = &j
						case q.Path == "/artboard/BOARDV1" && q.IncludePreview && boardPreviewJob == nil:
							boardPreviewJob = &j
						case q.Path == "/whiteboard/WBV1" && q.IncludePreview && wbPreviewJob == nil:
							wbPreviewJob = &j
						}
					default:
						return
					}
				}
			}

			drainPending()
			for frame := 0; frame < totalFrames; frame++ {
				switch frame {
				case 4: // ~0.07s: Card 1 prefetched metadata completes BEFORE Card 1 promotes
					drainPending()
					if boardMetaJob != nil {
						boardMetaJob.Apply(m, boardMetaResp, nil)
						boardMetaJob = nil
					}
					ui.Frame()
					drainPending()
				case 18: // 0.30s: Card 1 line finishes (true prefix append) -> Card 1 smoothly expands & enters with REAL title already ready!
					d := m.Details[m.SessionID]
					d.Items[0].Text += "fix-secret\n\n"
					m.Details[m.SessionID] = d
					v.Sync()
					ui.Frame()
					drainPending()
				case 48: // 0.80s: Card 2 arrives (after Card 1 settled) -> Card 1 stays rock-steady while Card 2 smoothly expands & fades in metadata!
					d := m.Details[m.SessionID]
					d.Items[0].Text += "http://127.0.0.1:27319/whiteboard/WBV1?key=secret"
					d.Items[0].Final = true
					m.Details[m.SessionID] = d
					v.Sync()
					ui.Frame()
					drainPending()
				case 51: // 0.85s (50ms after Card 2 appears): Card 2 fast metadata arrives -> direct fade-in without "白板" flash!
					drainPending()
					if wbMetaJob != nil {
						wbMetaJob.Apply(m, wbMetaResp, nil)
						wbMetaJob = nil
					}
					ui.Frame()
					drainPending()
				case 138: // 2.30s: Artboard preview arrives -> Telegram unspoiler starts
					drainPending()
					if boardPreviewJob != nil {
						boardPreviewJob.Apply(m, boardPreviewResp, nil)
						boardPreviewJob = nil
					}
					ui.Frame()
					drainPending()
				case 204: // 3.40s: Whiteboard preview arrives -> Telegram unspoiler starts
					drainPending()
					if wbPreviewJob != nil {
						wbPreviewJob.Apply(m, wbPreviewResp, nil)
						wbPreviewJob = nil
					}
					ui.Frame()
					drainPending()
				}
				img := ui.Image()
				if _, err := stdin.Write(img.Pix); err != nil {
					t.Fatalf("write frame %d: %v (%s)", frame, err, stderr.String())
				}
				ui.Advance(step)
			}

			_ = stdin.Close()
			if err := ff.Wait(); err != nil {
				t.Fatalf("ffmpeg failed: %v\n%s", err, stderr.String())
			}
		})
	}
}

func TestArtideckStreamingPrefetchesMetadataBeforeCardPromotes(t *testing.T) {
	m := layoutModel()
	m.WorkerMinor = protocol.ArtideckCardMinor
	m.DeviceStates["local"] = &app.DeviceState{
		Connected:       true,
		ConnectionEpoch: "ep-prefetch",
		WorkerMinor:     protocol.ArtideckCardMinor,
	}
	c := app.NewController("")
	v := New(m, c, "")
	ad := v.artideckDeviceFor("local")
	ad.loaded = true
	ad.status = protocol.ArtideckStatus{Installed: true, HubRunning: true, HubPort: 27319}

	// 1. Streaming reply has received `/artboard/PRE1?key=abc` but NO newline yet:
	//    the card has NOT promoted into the UI yet, yet metadata prefetch is ALREADY dispatched!
	d := m.Details["s"]
	d.Items = []domain.Item{{
		ID:    "reply-prefetch",
		Kind:  "assistant",
		Final: false,
		Text:  "正在生成画板：\n\nhttp://127.0.0.1:27319/artboard/PRE1?key=part",
	}}
	m.Details["s"] = d

	ui := n.NewTester(v.View, 1160, 820)
	v.Sync()
	ui.Advance(time.Second)

	if _, ok := ui.Find("打开 画板"); ok {
		t.Fatal("incomplete streaming URL line should not have promoted into a card yet")
	}
	metaJob := welcomeJob(t, c, "artideck.card")
	metaQuery, ok := metaJob.Input.(protocol.ArtideckCardQuery)
	if !ok || metaQuery.Path != "/artboard/PRE1" || metaQuery.IncludePreview {
		t.Fatalf("expected pre-appearance metadata prefetch (IncludePreview=false), got %+v", metaJob.Input)
	}
	metaResp, _ := json.Marshal(protocol.ArtideckCardResult{
		Path: "/artboard/PRE1",
		Meta: &protocol.ArtideckArtifact{
			Artifact:   "artboard/prefetched-board",
			Type:       "artboard",
			ArtifactID: "PRE1",
			Title:      "预热完成的画板",
			Path:       "/artboard/PRE1",
			BoardCount: 5,
			CheckState: "clean",
		},
	})
	metaJob.Apply(m, metaResp, nil)

	// 2. Now the trailing newline arrives and the card promotes into view:
	//    on the VERY FIRST frame the card appears, its real title & CLEAN badge are already shown!
	d.Items[0].Text += "ial-secret\n"
	m.Details["s"] = d
	v.Sync()
	ui.Frame()

	if !ui.HasText("预热完成的画板") || !ui.HasText("CLEAN") {
		t.Fatalf("expected prefetched title and CLEAN badge on frame 1 of card appearance, got texts: %v", ui.Texts())
	}
	// Preview request now dispatches asynchronously while the top Hero area shows Telegram Spoiler.
	previewJob := welcomeJob(t, c, "artideck.card")
	previewQuery, ok := previewJob.Input.(protocol.ArtideckCardQuery)
	if !ok || previewQuery.Path != "/artboard/PRE1" || !previewQuery.IncludePreview {
		t.Fatalf("expected async preview fetch after promoted card mounts, got %+v", previewJob.Input)
	}
}

func TestArtideckRemoteDeviceExcludesControllerEngine(t *testing.T) {
	m := deviceUIModel()
	m.DeviceStates["air"].WorkerMinor = protocol.ArtideckMinor
	v := New(m, app.NewController(""), "")
	v.devices = true
	v.deviceSelected = "air"
	v.deviceTab = "artideck"
	ad := v.artideckDeviceFor("air")
	ad.epoch = m.DeviceStates["air"].ConnectionEpoch
	ad.loaded, ad.fullLoaded = true, true
	ad.status = protocol.ArtideckStatus{Installed: true, CLIVersion: "1.156.0", HubRunning: true, HubPort: 27319}
	v.engineState().version = "156.0.8078.149"

	ui := n.NewTester(v.View, 1140, 760)
	ui.SetDark(true)
	ui.SetScale(2)
	v.Sync()
	ui.Advance(time.Second)
	if dir := os.Getenv("SHIOJI_CAPTURE_VERIFY_DIR"); dir != "" {
		saveVerifyPNG(t, dir, "artideck-remote.png", ui)
	}
	if !ui.HasText("v1.156.0") || !ui.HasText("运行中") || !ui.HasText("检查更新") {
		t.Fatalf("missing remote CLI or Hub controls: %v", ui.Texts())
	}
	if ui.HasText("Chromium 156.0.8078.149") || ui.HasText("卸载") || ui.HasText("允许引擎常驻") {
		t.Fatalf("remote device shows controller engine: %v", ui.Texts())
	}
}

func TestArtideckLocalEngineStates(t *testing.T) {
	for _, dark := range []bool{false, true} {
		m := deviceUIModel()
		m.DeviceStates["local"].WorkerMinor = protocol.ArtideckMinor
		v := New(m, app.NewController(""), "")
		v.devices = true
		v.selectedDevice = "local"
		v.deviceTab = "artideck"
		ad := v.artideckDeviceFor("local")
		ad.epoch = m.DeviceStates["local"].ConnectionEpoch
		ad.fullLoaded = true
		ad.loaded = true
		ad.status = protocol.ArtideckStatus{Installed: true, CLIVersion: "1.156.0", HubRunning: true, HubPort: 27319, AgentBrowser: true}
		state := v.engineState()
		ui := n.NewTester(v.View, 1140, 760)
		ui.SetDark(dark)
		ui.SetScale(2)
		v.Sync()
		ui.Advance(time.Second)
		capture := func(name string, labels ...string) {
			t.Helper()
			state.bump()
			ui.Frame()
			ui.Advance(time.Second)
			for _, label := range labels {
				if !ui.HasText(label) {
					t.Fatalf("missing %s: %v", label, ui.Texts())
				}
			}
			if dir := os.Getenv("SHIOJI_CAPTURE_VERIFY_DIR"); dir != "" {
				mode := "light"
				if dark {
					mode = "dark"
				}
				saveVerifyPNG(t, dir, "engine-"+name+"-"+mode+".png", ui)
			}
		}
		capture("standard", "系统 WebView", "安装 Chromium")
		if ui.HasText("允许引擎常驻") {
			t.Fatal("system WebView has no resident Chromium")
		}
		state.version = "156.0.8078.149"
		capture("installed", "Chromium 156.0.8078.149", "卸载", "允许引擎常驻", "随 Shioji 启动")
		state.fallback = true
		capture("fallback", "Chromium 不可用，正在使用系统 WebView。", "卸载")
		state.fallback = false
		state.available = &appupdate.EngineUpdate{Version: "157.0.8100.1"}
		capture("upgrade", "更新", "卸载")
		state.progress = "下载中 65%"
		capture("download", "下载中 65%", "取消")
		state.progress = ""
		state.pending = true
		capture("restart", "重启后生效", "重启 Shioji")
	}
}

func TestArtideckEngineResidencyPreference(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte(`{"preferences":{"appearance":"dark"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, want := range []bool{true, false, true} {
		m := app.NewModel()
		if err := m.Load(path); err != nil {
			t.Fatal(err)
		}
		v := New(m, nil, path)
		t.Cleanup(v.Saver.Close)
		v.engineState().version = "156.0.8078.149"
		ui := n.NewTester(v.artideckEngineRow, 620, 240)
		ui.Advance(time.Second)
		const toggle = "允许引擎常驻开关"
		if ui.Checked(toggle) != want {
			t.Fatalf("resident after load = %t, want %t", ui.Checked(toggle), want)
		}
		if err := ui.Click(toggle); err != nil {
			t.Fatal(err)
		}
		ui.Advance(time.Second)
		if ui.Checked(toggle) == want {
			t.Fatal("resident toggle did not change")
		}
		if err := v.Saver.FlushLatest(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestArtideckRendererLifetimeFollowsStage(t *testing.T) {
	for _, onDemand := range []bool{true, false} {
		v := New(layoutModel(), nil, "")
		stage := v.artideckStageFor("s")
		stage.showingList = false
		stage.proxyURL = "http://127.0.0.1:1234/"
		board := &chromium.Board{}
		stage.chromium = board
		visible := n.NewSignal(true)
		ui := n.NewTester(func() {
			n.Show(visible.Get, func() { v.artideckStageContent(n.Untrack(n.Current().Theme), stage) })
		}, 540, 720)
		ui.Frame()
		v.Model.Preferences.ChromiumOnDemand = onDemand
		v.syncArtideckResidency()
		if stage.chromium == nil {
			t.Fatal("changing residency interrupted an open board")
		}
		visible.Set(false)
		ui.Advance(time.Second)
		if (stage.chromium == nil) != onDemand {
			t.Fatalf("hidden renderer retained=%v, on demand=%v", stage.chromium != nil, onDemand)
		}
		if !onDemand {
			visible.Set(true)
			ui.Advance(time.Second)
			if !stage.stageActive || stage.chromium != board {
				t.Fatal("reopening the stage lost its resident renderer")
			}
		}
	}
}

func TestArtideckRendererFailureNeedsExplicitChoice(t *testing.T) {
	for _, dark := range []bool{false, true} {
		v := New(layoutModel(), nil, "")
		stage := v.artideckStageFor("s")
		stage.proxyURL = "http://127.0.0.1:1234/artboard/test"
		stage.title = "工作区设置"
		stage.showingList = false
		board := &chromium.Board{}
		stage.chromium = board
		ui := n.NewTester(func() { v.artideckStageContent(applyAppearance(v.Model.Preferences), stage) }, 508, 442)
		ui.SetDark(dark)
		ui.SetScale(2)
		ui.Frame()
		v.artideckChromiumFailed(board, false)
		ui.Advance(20 * time.Second)
		if !ui.HasText("Chromium 意外退出") || !ui.HasText("切换到系统 WebView") || v.engineState().fallback || stage.chromium != nil || stage.webView != nil {
			t.Fatalf("expected manual recovery after crash: %v", ui.Texts())
		}
		if dir := os.Getenv("SHIOJI_CAPTURE_VERIFY_DIR"); dir != "" {
			saveVerifyPNG(t, dir, fmt.Sprintf("renderer-crash-dark-%t.png", dark), ui)
		}
		if err := ui.Click("重试 Chromium"); err != nil {
			t.Fatal(err)
		}
		ui.Frame()
		if ui.HasText("Chromium 意外退出") || !ui.HasText("工作区设置") {
			t.Fatalf("retry lost target: %v", ui.Texts())
		}
		next := &chromium.Board{}
		stage.chromium = next
		v.artideckChromiumFailed(board, false)
		if stage.chromium != next {
			t.Fatal("stale crash closed new renderer")
		}
		v.artideckChromiumFailed(next, false)
		ui.Frame()
		if !ui.HasText("Chromium 再次退出") {
			t.Fatalf("retry failure: %v", ui.Texts())
		}
		if err := ui.Click("切换到系统 WebView"); err != nil {
			t.Fatal(err)
		}
		ui.Frame()
		if !ui.HasText("工作区设置") || !stage.useSystemWebView || v.engineState().fallback || v.Model.Preferences.ChromiumOnDemand {
			t.Fatal("switch changed global settings or lost target")
		}
		v.openArtideckCloudTarget(stage.scope.sessionID, app.ArtideckLinkMatch{ArtifactID: "second", DisplayURL: "https://example.test/artboard/second"}, "第二张画板")
		if stage.useSystemWebView || stage.rendererError != "" || stage.retriedChromium {
			t.Fatal("manual renderer choice leaked into the next board")
		}
	}
}
