package main

import (
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func TestMobileConversationTopOverlayDoesNotShiftBodyBounds(t *testing.T) {
	m := app.NewModel()
	m.Connected = false
	m.ConnectionPhase = app.ConnectionUnavailable
	m.ConnectionError = "dial tcp: timeout"
	m.Snapshot = domain.Snapshot{
		DeviceID: "dev-mac",
		Sessions: []domain.Session{{ID: "s1", WorkspaceID: "w1", Title: "Demo"}},
	}
	// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
	a := &mobileApp{
		mobileShared: newMobileShared(),
		model:        m,
		endpoint:     mobileclient.Endpoint{DeviceID: "dev-mac", Address: "mac.local"},
		history:      map[string]*mobileTranscriptList{},
	}
	showNotice := ui.NewSignal(false)

	tester := ui.NewTester(func() {
		ui.Box().Key("stage").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Key("body").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.Text("transcript content")
			})
			ui.Dynamic(func() {
				a.conversationTopOverlay(nil, domain.Session{ID: "s1"}, domain.SessionDetail{}, nil, false, showNotice.Get(), true)
			})
		})
	}, 390, 844)
	tester.Advance(time.Second)
	before, ok := tester.Find("transcript content")
	if !ok {
		t.Fatal("expected transcript content before overlay")
	}

	showNotice.Set(true)
	tester.Frame()
	tester.Advance(time.Second)

	after, ok := tester.Find("transcript content")
	if !ok {
		t.Fatal("expected transcript content after overlay")
	}
	if before.Y != after.Y {
		t.Fatalf("overlay caused transcript layout shift: before=%v after=%v", before.Y, after.Y)
	}
	if _, ok := tester.Find("连接不可用"); !ok {
		t.Fatal("expected overlay connectionNotice to render inside conversationTopOverlay")
	}
}

func TestMobileParallelHistoryShowsOneLoadingOrFailureNotice(t *testing.T) {
	session := domain.Session{ID: "right", ThreadID: "thread", Status: domain.ExecutionCompleted}
	m := app.NewModel()
	m.Connected, m.WorkerMinor, m.SessionID = true, 37, "left"
	m.HistoryReads[session.ID] = &app.HistoryRead{Pending: true}
	controller := app.NewController(t.TempDir())
	page := &mygo.Window{}
	// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
	a := &mobileApp{mobileShared: newMobileShared(), model: m, controller: controller, history: make(map[string]*mobileTranscriptList)}
	a.detail, a.parallel = page, session.ID
	a.windows[page] = true
	tester := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			// TODO(mygo 1.0): conversationBody no longer takes a context: give the key to the element it makes with .Key
			a.conversationBody(page, session, domain.SessionDetail{}, nil, nil, true, firstSubmissionView{})
			a.conversationTopOverlay(page, session, domain.SessionDetail{}, nil, true, false, false)
		})
	}, 390, 640)
	tester.Advance(250 * time.Millisecond)
	if texts := tester.Texts(); !slices.Contains(texts, "正在读取会话") || slices.Contains(texts, "正在读取历史…") {
		t.Fatalf("expected one loading notice in the right pane: %v", texts)
	}

	m.HistoryReads[session.ID] = &app.HistoryRead{Error: "connection reset"}
	a.Sync()
	tester.Frame()
	if texts := tester.Texts(); !slices.Contains(texts, "无法读取会话历史") || slices.Contains(texts, "connection reset") {
		t.Fatalf("expected one history failure in the right pane: %v", texts)
	}
	tester.Click("重试")
	select {
	case job := <-controller.Jobs:
		query, ok := job.Input.(domain.HistoryQuery)
		if job.Method != "session.history" || !ok || query.SessionID != session.ID || query.ThreadID != session.ThreadID {
			t.Fatalf("retry did not target the right pane's history: %s %+v", job.Method, job.Input)
		}
	default:
		t.Fatal("retry did not queue a history read")
	}
}

func TestMobileForegroundResumeTriggers3sStaleSocketRebuildOnPathChange(t *testing.T) {
	// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
	root := &mobileApp{
		mobileShared: newMobileShared(),
		model:        app.NewModel(),
		history:      map[string]*mobileTranscriptList{},
	}
	t0 := time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)
	root.handleNetworkPathChanged(mygo.NetworkStatus{Online: true, Metered: false})
	root.backgroundedAt = t0
	// Switch Wi-Fi -> 5G while backgrounded marks networkPathDirty.
	root.handleNetworkPathChanged(mygo.NetworkStatus{Online: true, Metered: true})
	if !root.networkPathDirty {
		t.Fatal("expected networkPathDirty=true after metered switch while backgrounded")
	}
	root.handleForegroundResume(t0.Add(3 * time.Second))
	if root.backgroundResyncAt.IsZero() {
		t.Fatal("expected 3s foreground resume with dirty network path to trigger resync")
	}
	if root.networkPathDirty {
		t.Fatal("expected networkPathDirty to reset after foreground resume")
	}
}

func TestMobileFeatureAcceptanceScreenshots(t *testing.T) {
	dir := os.Getenv("SHIOJI_CAPTURE_VERIFY_DIR")
	if dir == "" {
		t.Skip("set SHIOJI_CAPTURE_VERIFY_DIR to capture iOS feature acceptance screenshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 4, 15, 30, 0, 0, time.Local)
	sent1 := now.Add(-6 * time.Minute)
	sent2 := now.Add(-2 * time.Minute)

	makeApp := func(mode string) *mobileApp {
		ws := domain.Workspace{
			ID:       "ws-shioji",
			DeviceID: "dev-mac",
			Name:     "shioji",
			Folders:  []string{"/Users/shinya/src/shioji"},
		}
		sess := domain.Session{
			ID:          "s-mobile-1",
			WorkspaceID: ws.ID,
			Title:       "移动端重连防抖与顶部浮层",
			HarnessID:   "codex",
			Status:      domain.ExecutionIdle,
			Revision:    14,
			GitBranch:   "feat/lody-t3code-audit",
			Context: domain.LaunchContext{
				DeviceID: "dev-mac",
				CWD:      "/Users/shinya/src/shioji",
				Branch:   "feat/lody-t3code-audit",
			},
		}
		detail := domain.SessionDetail{
			Session:       sess,
			HistoryLoaded: true,
			Items: []domain.Item{
				{
					ID:     "m-u1",
					Kind:   "user",
					Text:   "检查 iOS 端弱网重连时顶部横幅是否会把正文顶下去。",
					SentAt: &sent1,
					Final:  true,
				},
				{
					ID:     "m-a1",
					Kind:   "assistant",
					Text:   "已将连接状态、历史同步失败与会话内查找统一收进 `conversationTopOverlay` 顶部浮层：\n\n- 使用 `Absolute().Top(0)` 与 `PassThrough()`，正文和滚动位置零跳动\n- 重连加入 400ms 延迟显现与 600ms 最短驻留，避免瞬断闪屏\n- Wi-Fi / 5G 切换后后台挂起超过 3 秒主动重建通道",
					TurnID: "turn-1",
					Final:  true,
				},
				{
					ID:     "m-u2",
					Kind:   "user",
					Text:   "顺便确认历史同步失败与会话查找也共用同一个 Overlay 层。",
					SentAt: &sent2,
					Final:  true,
				},
				{
					ID:     "m-a2",
					Kind:   "assistant",
					Text:   "已统一挂入同一个顶部浮层容器，深浅色均复用 `floatingSurface` 卡片质感与柔和投影。",
					TurnID: "turn-2",
					Final:  true,
				},
			},
		}
		m := app.NewModel()
		m.Snapshot = domain.Snapshot{
			DeviceID:   "dev-mac",
			ObservedAt: now.Add(-1 * time.Minute),
			Workspaces: []domain.Workspace{ws},
			Sessions:   []domain.Session{sess},
		}
		m.Details = map[string]domain.SessionDetail{sess.ID: detail}
		m.WorkspaceID = ws.ID
		m.SessionID = sess.ID
		m.Readiness = domain.Readiness{
			Harnesses: []domain.HarnessInfo{
				{
					ID:    "codex",
					Name:  "Codex",
					State: domain.RuntimeReady,
					Models: []domain.Model{
						{ID: "gpt-5.4", Name: "GPT-5.4", Default: true, Efforts: []string{"medium", "high"}, DefaultEffort: "medium"},
					},
				},
			},
		}
		ep := mobileclient.Endpoint{DeviceID: "dev-mac", Address: "mbp.local:22"}
		// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
		a := &mobileApp{
			mobileShared: newMobileShared(),
			model:        m,
			controller:   &app.Controller{},
			endpoint:     ep,
			history:      map[string]*mobileTranscriptList{},
		}
		a.savedDevices.Devices = []savedMobileDevice{
			{Slot: "dev-mac", Name: "MacBook Pro", Endpoint: ep},
		}
		switch mode {
		case "reconnect":
			a.model.Connected = false
			a.model.ConnectionPhase = app.ConnectionUnavailable
			a.model.ConnectionError = "网络切换后通道超时，正在等待重连"
		case "history_fail":
			a.model.Connected = true
			stale := detail
			stale.Session.Revision = 12
			a.model.Details[sess.ID] = stale
			a.model.HistoryReads = map[string]*app.HistoryRead{
				sess.ID: {Error: "连接中断，仍可继续查看已加载内容"},
			}
		}
		return a
	}

	renderBoth := func(name, mode string) {
		for _, dark := range []bool{false, true} {
			theme := "light"
			if dark {
				theme = "dark"
			}
			a := makeApp(mode)
			tester := ui.NewTester(func() {
				a.conversation(nil, true)
			}, 390, 844)
			tester.SetDark(dark)
			tester.SetScale(2)
			tester.SetPreferences(ui.Preferences{ReduceMotion: true})
			tester.Frame()
			tester.Advance(time.Second)
			img := tester.Image()
			outPath := filepath.Join(dir, name+"-"+theme+".png")
			f, err := os.Create(outPath)
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, img); err != nil {
				_ = f.Close()
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}

	renderBoth("08-ios-top-overlay-reconnect", "reconnect")
	renderBoth("09-ios-top-overlay-history-fail", "history_fail")
}
