//go:build ios || android

package main

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestMobilePreviewArgsCarriesSourceRect(t *testing.T) {
	setPendingPreviewSourceRect(ui.Rect{X: 24, Y: 140, W: 180, H: 120})
	args := mobilePreviewArgs(nil, "/tmp/demo.png", "demo.png", "image/png")
	raw, ok := args["sourceRect"].(map[string]float32)
	if !ok {
		t.Fatalf("expected sourceRect map in mobilePreviewArgs, got %#v", args["sourceRect"])
	}
	if raw["x"] != 24 || raw["y"] != 140 || raw["w"] != 180 || raw["h"] != 120 {
		t.Fatalf("unexpected sourceRect coordinates: %#v", raw)
	}
	// Second call must not reuse consumed sourceRect.
	second := mobilePreviewArgs(nil, "/tmp/demo2.png", "demo2.png", "image/png")
	if _, leaked := second["sourceRect"]; leaked {
		t.Fatalf("sourceRect leaked into subsequent preview call: %#v", second)
	}
}

func TestMobileInlineSlidePanelAnimatesAndRespectsReduceMotion(t *testing.T) {
	for _, tc := range []struct {
		name         string
		reduceMotion bool
	}{
		{name: "animated", reduceMotion: false},
		{name: "reduce-motion", reduceMotion: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tab := ui.NewSignal(0)
			tester := ui.NewTesterWith(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(mobilePalette.canvas)).Children(func() {
					mobileInlineSlidePanel(func() (string, int) {
						if tab.Get() == 0 {
							return "sessions", 0
						}
						return "workspaces", 1
					}, func(key string) {
						ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
							ui.Text("panel-" + key).Style(s.FontSize(16), s.TextColor(mobilePalette.ink))
						})
					})
				})
			}, 360, 200, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: tc.reduceMotion}})
			tester.Advance(time.Second)

			tab.Set(1)
			tester.Frame()
			tester.Advance(60 * time.Millisecond)
			if !tc.reduceMotion && !tester.FrameRequested() {
				t.Fatal("expected inline slide panel to be animating at 60ms")
			}
			tester.Advance(400 * time.Millisecond)
			if !tester.HasText("panel-workspaces") {
				t.Fatalf("expected panel-workspaces after settle, got %v", tester.Texts())
			}
		})
	}
}

func TestMobileConversationFindToggleKeepsShellMounted(t *testing.T) {
	m := app.NewModel()
	m.Connected = true
	m.ConnectionEpoch = "epoch-1"
	ws := domain.Workspace{ID: "w1", DeviceID: "dev", Name: "Shioji"}
	sess := domain.Session{ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Title: "动效回归", Status: domain.ExecutionCompleted}
	m.Snapshot = domain.Snapshot{DeviceID: "dev", Workspaces: []domain.Workspace{ws}, Sessions: []domain.Session{sess}}
	m.WorkspaceID = "w1"
	m.SessionID = "s1"
	m.Details["s1"] = domain.SessionDetail{
		Session:       sess,
		Sequence:      1,
		HistoryLoaded: true,
		History:       &domain.HistoryWindow{First: 1, Last: 2},
		Items: []domain.Item{
			{ID: "u1", Order: 1, Kind: "user", Text: "检查搜索切换动画是否闪烁", Final: true},
			{ID: "a1", Order: 2, Kind: "assistant", Text: "已经将查找浮层与底部输入区分离，不再重挂载会话壳层。", Final: true},
		},
	}
	owner := new(mygo.Window)
	a := &mobileApp{
		mobileShared: newMobileShared(),
		model:        m,
		history:      make(map[string]*mobileTranscriptList),
	}
	a.chat = owner
	a.preview = true
	a.windows = map[*mygo.Window]bool{owner: true}

	tester := ui.NewTester(func() {
		a.conversation(owner, false)
	}, 393, 852)
	a.Sync()
	tester.Advance(time.Second)

	if !tester.HasText("已经将查找浮层与底部输入区分离，不再重挂载会话壳层。") {
		t.Fatalf("expected conversation transcript mounted before find")
	}

	a.openConversationFind(owner, sess, false)
	a.Sync()
	tester.Frame()
	tester.Advance(80 * time.Millisecond)
	if !tester.FrameRequested() {
		t.Fatal("expected smooth composer/find animation when opening in-conversation find")
	}
	tester.Advance(400 * time.Millisecond)
	if !tester.HasText("已经将查找浮层与底部输入区分离，不再重挂载会话壳层。") {
		t.Fatal("expected transcript to remain intact while find is open")
	}

	a.closeConversationFind()
	a.bump(a.signals().findRev)
	a.Sync()
	tester.Frame()
	tester.Advance(80 * time.Millisecond)
	if !tester.FrameRequested() {
		t.Fatal("expected smooth composer restore animation when closing in-conversation find")
	}
	tester.Advance(400 * time.Millisecond)
}

func TestMobilePadInspectorTabsAnimateSelectionAndSlideBody(t *testing.T) {
	m := app.NewModel()
	m.Connected = true
	m.ConnectionEpoch = "epoch-1"
	ws := domain.Workspace{ID: "w1", DeviceID: "dev", Name: "Shioji"}
	sess := domain.Session{ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Title: "平板检查器", Status: domain.ExecutionCompleted}
	m.Snapshot = domain.Snapshot{DeviceID: "dev", Workspaces: []domain.Workspace{ws}, Sessions: []domain.Session{sess}}
	m.WorkspaceID = "w1"
	m.SessionID = "s1"
	m.Details["s1"] = domain.SessionDetail{
		Session:       sess,
		Sequence:      1,
		HistoryLoaded: true,
		Plan: &domain.Plan{
			Steps: []domain.PlanStep{
				{Text: "验证平板检查器滑块与内容切换", Status: "in_progress"},
			},
		},
		Items: []domain.Item{
			{ID: "u1", Order: 1, Kind: "user", Text: "测试平板检查器", Final: true},
		},
	}
	a := &mobileApp{
		mobileShared: newMobileShared(),
		model:        m,
		history:      make(map[string]*mobileTranscriptList),
	}
	a.wide = true
	a.padRoute = padRouteSessions
	a.padInspectorOpen = true
	a.padInspectorTab = padInspectorChanges
	a.review = &reviewState{
		session:     sess,
		filesLoaded: true,
		files: []domain.ChangedFile{
			{Path: "internal/ui/devices.go", Kind: "modified"},
			{Path: "cmd/shioji-mobile/review.go", Kind: "modified"},
		},
	}

	tester := ui.NewTester(func() {
		a.padDetailView()
	}, 1024, 768)
	a.Sync()
	tester.Advance(time.Second)

	if err := tester.Click("计划"); err != nil {
		t.Fatalf("failed to click 计划 inspector tab: %v", err)
	}
	a.Sync()
	tester.Frame()
	tester.Advance(70 * time.Millisecond)
	if !tester.FrameRequested() {
		t.Fatal("expected pad inspector tab switch to animate at 70ms")
	}
	tester.Advance(400 * time.Millisecond)
	if !tester.HasText("验证平板检查器滑块与内容切换") {
		t.Fatalf("expected plan step after switching to 计划 tab, got %v", tester.Texts())
	}
}

func saveMobileMotionFrame(t *testing.T, tester *ui.Tester, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, tester.Image()); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestMotionContinuityMobileRecording(t *testing.T) {
	dir := os.Getenv("SHIOJI_MOBILE_MOTION_RECORDING_DIR")
	if dir == "" {
		t.Skip("opt-in mobile motion acceptance recording")
	}

	// 1. iPhone Conversation Find + Composer Dock Continuity (393x852)
	t.Run("iphone_find", func(t *testing.T) {
		m := app.NewModel()
		m.Connected = true
		m.ConnectionEpoch = "epoch-1"
		ws := domain.Workspace{ID: "w1", DeviceID: "dev", Name: "Shioji"}
		sess := domain.Session{ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Title: "动效验收 · 会话内查找", Status: domain.ExecutionCompleted}
		m.Snapshot = domain.Snapshot{DeviceID: "dev", Workspaces: []domain.Workspace{ws}, Sessions: []domain.Session{sess}}
		m.WorkspaceID = "w1"
		m.SessionID = "s1"
		m.Details["s1"] = domain.SessionDetail{
			Session:       sess,
			Sequence:      1,
			HistoryLoaded: true,
			History:       &domain.HistoryWindow{First: 1, Last: 4},
			Items: []domain.Item{
				{ID: "u1", Order: 1, Kind: "user", Text: "检查移动端对话内查找打开和关闭时的界面连续性。", Final: true},
				{ID: "a1", Order: 2, Kind: "assistant", Text: "已移除 convShellKey 对查找状态的依赖，打开查找时会话正文保持原位挂载，仅底部输入区与查找浮层平滑切换。", Final: true},
				{ID: "u2", Order: 3, Kind: "user", Text: "草稿输入内容也会保留吗？", Final: true},
				{ID: "a2", Order: 4, Kind: "assistant", Text: "是的，草稿编辑器状态保持绑定，关闭查找后输入区平滑恢复。", Final: true},
			},
		}
		owner := new(mygo.Window)
		a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}
		a.chat = owner
		a.preview = true
		a.windows = map[*mygo.Window]bool{owner: true}
		tester := ui.NewTester(func() { a.conversation(owner, false) }, 393, 852)
		tester.SetScale(2)
		a.Sync()
		tester.Advance(time.Second)

		out := filepath.Join(dir, "iphone_find")
		for frame := range 120 {
			switch frame {
			case 20:
				a.openConversationFind(owner, sess, false)
				a.Sync()
				tester.Frame()
			case 45:
				if f := *a.findSlot(false); f != nil {
					f.query = "平滑"
					a.bump(a.signals().findRev)
				}
				tester.Frame()
			case 80:
				a.closeConversationFind()
				a.bump(a.signals().findRev)
				a.Sync()
				tester.Frame()
			}
			tester.Advance(time.Second / 30)
			saveMobileMotionFrame(t, tester, filepath.Join(out, fmt.Sprintf("frame-%04d.png", frame)))
		}
	})

	// 2. iPhone Review Stage Segmented Toggle + Diff File Directional Stepper (393x852)
	t.Run("iphone_review", func(t *testing.T) {
		m := app.NewModel()
		m.Connected = true
		m.ConnectionEpoch = "epoch-1"
		m.WorkerMinor = protocol.WorkspaceFilesMinor
		ws := domain.Workspace{ID: "w1", DeviceID: "dev", Name: "Shioji"}
		sess := domain.Session{ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Title: "动效验收 · 代码审查", Status: domain.ExecutionCompleted}
		m.Snapshot = domain.Snapshot{DeviceID: "dev", Workspaces: []domain.Workspace{ws}, Sessions: []domain.Session{sess}}
		m.WorkspaceID = "w1"
		m.SessionID = "s1"
		a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}

		v1 := domain.FileVersions{
			Path: "internal/ui/inspector_files_browser.go",
			Old:  "package ui\n\nfunc oldSlide() {\n\t// missing Pose: true\n}\n",
			New:  "package ui\n\nfunc continuousSlide() {\n\t// Pose: true smooth enter/exit\n\t// fadeStyle(150ms) across viewer states\n}\n",
		}
		v2 := domain.FileVersions{
			Path: "cmd/shioji-mobile/review.go",
			Old:  "package main\n\nfunc oldStepper() {\n\t// hard cut between files\n}\n",
			New:  "package main\n\nfunc directionalStepper() {\n\t// Left/right slide by file index\n\t// mobileSettingsPanel directional transition\n}\n",
		}
		r := &reviewState{
			session:     sess,
			filesLoaded: true,
			files: []domain.ChangedFile{
				{Path: v1.Path, Kind: "modified"},
				{Path: v2.Path, Kind: "modified"},
			},
			fileBrowser: &mobileReviewFileBrowser{
				loaded: true,
				directories: map[string]protocol.WorkspaceFilesResult{
					"": {
						Entries: []protocol.WorkspaceFileEntry{
							{Name: "internal", Path: "internal", IsDir: true},
							{Name: "cmd", Path: "cmd", IsDir: true},
							{Name: "AGENTS.md", Path: "AGENTS.md"},
						},
					},
				},
			},
		}
		tester := ui.NewTester(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(mobilePalette.canvas)).Children(func() {
				a.reviewContent(r, func() {})
			})
		}, 393, 852)
		tester.SetScale(2)
		a.Sync()
		tester.Advance(time.Second)

		out := filepath.Join(dir, "iphone_review")
		for frame := range 150 {
			switch frame {
			case 20:
				r.mode = "files"
				r.bump()
				a.bump(a.signals().reviewRev)
				tester.Frame()
			case 50:
				r.mode = "changes"
				r.bump()
				a.bump(a.signals().reviewRev)
				tester.Frame()
			case 75:
				r.path = v1.Path
				r.installReviewFile(v1)
				r.bump()
				a.bump(a.signals().reviewRev)
				tester.Frame()
			case 100:
				r.path = v2.Path
				r.installReviewFile(v2)
				r.bump()
				a.bump(a.signals().reviewRev)
				tester.Frame()
			case 125:
				r.path = ""
				r.diff = nil
				r.versions = domain.FileVersions{}
				r.bump()
				a.bump(a.signals().reviewRev)
				tester.Frame()
			}
			tester.Advance(time.Second / 30)
			saveMobileMotionFrame(t, tester, filepath.Join(out, fmt.Sprintf("frame-%04d.png", frame)))
		}
	})

	// 3. iPad Split Inspector 4-Tab Indicator + Directional Body Slide (1024x768)
	t.Run("ipad_inspector", func(t *testing.T) {
		m := app.NewModel()
		m.Connected = true
		m.ConnectionEpoch = "epoch-1"
		ws := domain.Workspace{ID: "w1", DeviceID: "dev", Name: "Shioji"}
		sess := domain.Session{ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Title: "动效验收 · iPad 检查器", Status: domain.ExecutionCompleted}
		m.Snapshot = domain.Snapshot{DeviceID: "dev", Workspaces: []domain.Workspace{ws}, Sessions: []domain.Session{sess}}
		m.WorkspaceID = "w1"
		m.SessionID = "s1"
		m.Details["s1"] = domain.SessionDetail{
			Session:       sess,
			Sequence:      1,
			HistoryLoaded: true,
			History:       &domain.HistoryWindow{First: 1, Last: 2},
			Plan: &domain.Plan{
				Steps: []domain.PlanStep{
					{Text: "桌面端文件查看器 Pose 滑入", Status: "completed"},
					{Text: "移动端对话内查找连续性", Status: "completed"},
					{Text: "平板检查器 4-Tab 滑动切换", Status: "in_progress"},
				},
			},
			Items: []domain.Item{
				{ID: "u1", Order: 1, Kind: "user", Text: "演示 iPad 检查器 4 个标签页切换时的胶囊过渡与内容方向滑动。", Final: true},
				{ID: "a1", Order: 2, Kind: "assistant", Text: "右侧检查器标签栏的选中胶囊、展开标签与内容主体均已同步为连续过渡。", Final: true},
			},
		}
		a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}
		a.wide = true
		a.padRoute = padRouteSessions
		a.padInspectorOpen = true
		a.padInspectorTab = padInspectorChanges
		a.review = &reviewState{
			session:     sess,
			filesLoaded: true,
			files: []domain.ChangedFile{
				{Path: "internal/ui/devices.go", Kind: "modified"},
				{Path: "cmd/shioji-mobile/pad_layout.go", Kind: "modified"},
				{Path: "cmd/shioji-mobile/views.go", Kind: "modified"},
			},
		}

		tester := ui.NewTester(func() { a.padDetailView() }, 1024, 768)
		tester.SetScale(2)
		a.Sync()
		tester.Advance(time.Second)

		out := filepath.Join(dir, "ipad_inspector")
		for frame := range 150 {
			switch frame {
			case 20:
				_ = tester.Click("计划")
				a.Sync()
				tester.Frame()
			case 50:
				_ = tester.Click("子 Agent")
				a.Sync()
				tester.Frame()
			case 80:
				_ = tester.Click("后台")
				a.Sync()
				tester.Frame()
			case 110:
				_ = tester.Click("改动")
				a.Sync()
				tester.Frame()
			}
			tester.Advance(time.Second / 30)
			saveMobileMotionFrame(t, tester, filepath.Join(out, fmt.Sprintf("frame-%04d.png", frame)))
		}
	})
}
