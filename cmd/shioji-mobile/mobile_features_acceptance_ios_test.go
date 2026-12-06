package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/markup"
	"shioji/internal/mobileclient"
	"shioji/internal/protocol"
)

func makeDemoMarkupImageBytes(t *testing.T) ([]byte, image.Image) {
	t.Helper()
	w, h := 680, 440
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	// Clean light neutral mock UI card so annotations stand out crisply.
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.NRGBA{246, 247, 249, 255}
			if y < 44 {
				c = color.NRGBA{235, 237, 240, 255}
			} else if x >= 32 && x < w-32 && y >= 72 && y < 220 {
				c = color.NRGBA{255, 255, 255, 255}
			} else if x >= 32 && x < w-32 && y >= 244 && y < 396 {
				c = color.NRGBA{255, 255, 255, 255}
			}
			// Subtle 1px card borders
			if (x >= 32 && x < w-32 && (y == 72 || y == 219 || y == 244 || y == 395)) ||
				((x == 32 || x == w-33) && ((y >= 72 && y < 220) || (y >= 244 && y < 396))) {
				c = color.NRGBA{214, 218, 224, 255}
			}
			// Simulated header bars / text lines inside cards
			if x >= 56 && x < 260 && y >= 98 && y < 110 {
				c = color.NRGBA{52, 56, 66, 255}
			}
			if x >= 56 && x < 540 && y >= 132 && y < 140 {
				c = color.NRGBA{156, 163, 175, 255}
			}
			if x >= 56 && x < 460 && y >= 156 && y < 164 {
				c = color.NRGBA{156, 163, 175, 255}
			}
			if x >= 56 && x < 320 && y >= 274 && y < 286 {
				c = color.NRGBA{52, 56, 66, 255}
			}
			if x >= 56 && x < 580 && y >= 310 && y < 318 {
				c = color.NRGBA{156, 163, 175, 255}
			}
			if x >= 56 && x < 490 && y >= 334 && y < 342 {
				c = color.NRGBA{156, 163, 175, 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), img
}

func makeMobileFeatureFixtureApp() *mobileApp {
	now := time.Date(2026, 12, 4, 16, 10, 0, 0, time.Local)
	sent1 := now.Add(-14 * time.Minute)
	done1 := now.Add(-13 * time.Minute)
	dur1 := int64(24800)
	sent2 := now.Add(-5 * time.Minute)
	done2 := now.Add(-4 * time.Minute)
	dur2 := int64(18200)

	ws1 := domain.Workspace{
		ID:       "ws-shioji",
		DeviceID: "dev-mac",
		Name:     "shioji",
		Folders:  []string{"/Users/shinya/src/shioji"},
		Worktree: &domain.WorktreePolicy{
			PrewarmEnabled: true,
			PrewarmPaths:   []string{"node_modules", ".venv"},
			AutoCleanup:    true,
			IdleDays:       14,
			RequireMerged:  true,
		},
	}
	ws2 := domain.Workspace{
		ID:       "ws-design",
		DeviceID: "dev-mac",
		Name:     "shioji-design",
		Folders:  []string{"/Users/shinya/src/shioji-design"},
	}
	s1 := domain.Session{
		ID:          "s-mobile-main",
		WorkspaceID: ws1.ID,
		Title:       "重连防抖与多引用交互实现",
		HarnessID:   "codex",
		Status:      domain.ExecutionIdle,
		Revision:    18,
		GitBranch:   "feat/lody-t3code-audit",
		Context: domain.LaunchContext{
			DeviceID: "dev-mac",
			CWD:      "/Users/shinya/src/shioji",
			Branch:   "feat/lody-t3code-audit",
		},
	}
	s2 := domain.Session{
		ID:          "s-mobile-wt",
		WorkspaceID: ws1.ID,
		Title:       "Worktree APFS 克隆与清理策略",
		HarnessID:   "codex",
		Status:      domain.ExecutionIdle,
		Revision:    9,
		GitBranch:   "feat/worktree-auto",
	}
	s3 := domain.Session{
		ID:          "s-mobile-review",
		WorkspaceID: ws2.ID,
		Title:       "只读文件树与行评论交互",
		HarnessID:   "claudecode",
		Status:      domain.ExecutionIdle,
		Revision:    5,
		GitBranch:   "main",
	}
	detail := domain.SessionDetail{
		Session:       s1,
		HistoryLoaded: true,
		Turns: []domain.Turn{
			{ID: "turn-1", Status: domain.ExecutionIdle, CompletedAt: &done1, DurationMS: &dur1},
			{ID: "turn-2", Status: domain.ExecutionIdle, CompletedAt: &done2, DurationMS: &dur2},
		},
		Items: []domain.Item{
			{
				ID:     "u1",
				Kind:   "user",
				Text:   "帮我核对弱网重连滞回、多段引用与旁聊抽屉在 iOS 端的交互细节。",
				SentAt: &sent1,
				Final:  true,
			},
			{
				ID:     "a1",
				Kind:   "assistant",
				Text:   "已完成移动端核心对齐：\n\n1. 回复底栏新增「引用」按钮，多段引用自动收敛为可展开的引用托盘。\n2. `@` 候选列表同步检索同设备未归档会话与工作区文件，避免跨设备误引用。\n3. `/btw` 旁聊停靠在输入框上方，可折叠、清空并保持独立滚动。",
				TurnID: "turn-1",
				Final:  true,
			},
			{
				ID:     "u2",
				Kind:   "user",
				Text:   "顺便确认大段日志粘贴是否会自动转成 `粘贴文本.txt` 附件？",
				SentAt: &sent2,
				Final:  true,
			},
			{
				ID:     "a2",
				Kind:   "assistant",
				Text:   "是的，超过 32 KiB 或 400 行粘贴时自动转为 `粘贴文本.txt` 附件并随草稿上传，不会卡顿输入框。",
				TurnID: "turn-2",
				Final:  true,
			},
		},
	}

	m := app.NewModel()
	m.Connected = true
	m.WorkerMinor = protocol.Minor
	m.Snapshot = domain.Snapshot{
		DeviceID:   "dev-mac",
		ObservedAt: now,
		Workspaces: []domain.Workspace{ws1, ws2},
		Sessions:   []domain.Session{s1, s2, s3},
	}
	m.Details = map[string]domain.SessionDetail{s1.ID: detail}
	m.WorkspaceID = ws1.ID
	m.SessionID = s1.ID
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
	a := &mobileApp{
		mobileShared: newMobileShared(),
		model:        m,
		controller:   &app.Controller{},
		endpoint:     ep,
		history:      map[string]*ui.ListState{},
	}
	a.preview = true
	a.savedDevices.Devices = []savedMobileDevice{
		{Slot: "dev-mac", Name: "MacBook Pro", Endpoint: ep},
		{Slot: "dev-mba", Name: "MBA at Home", Endpoint: mobileclient.Endpoint{DeviceID: "dev-mba", Address: "mba.local:22"}},
	}
	return a
}

func saveMobileTestPNG(t *testing.T, dir, name string, dark bool, render func(c *ui.Context)) {
	t.Helper()
	theme := "light"
	if dark {
		theme = "dark"
	}
	tester := ui.NewTester(render, 390, 844)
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

func TestMobileAllNewFeaturesLogic(t *testing.T) {
	a := makeMobileFeatureFixtureApp()
	// #1 Quote staging & deduplication
	a.stageReplyQuote(nil, "s-mobile-main", "a1", "多段引用自动收敛为可展开的引用托盘")
	a.stageReplyQuote(nil, "s-mobile-main", "a2", "超过 32 KiB 自动转为粘贴文本.txt")
	key := a.model.DraftKey()
	if got := len(a.model.Attachments[key]); got != 2 {
		t.Fatalf("expected 2 staged quotes, got %d", got)
	}

	// #9 Same-device session mention filtering
	matches := a.matchingDeviceSessions("s-mobile-main", "Worktree")
	if len(matches) != 1 || matches[0].session.ID != "s-mobile-wt" {
		t.Fatalf("expected 1 matching same-device session s-mobile-wt, got %+v", matches)
	}

	// #6 /btw side-chat preview Q&A
	a.openSideChat("s-mobile-main", "400ms 延迟阈值在哪里定义？")
	sc := a.sideChatFor("s-mobile-main")
	if !sc.open || len(sc.messages) != 2 {
		t.Fatalf("expected open sidechat with 2 messages, got open=%v len=%d", sc.open, len(sc.messages))
	}

	// #21 Archive undo toast & focus continuity
	a.showArchiveUndoToast(a.model.Snapshot.Sessions[0])
	if a.undoToast == nil || a.model.SessionID != "s-mobile-wt" {
		t.Fatalf("expected undo toast and focus shift to s-mobile-wt, got toast=%v sid=%q", a.undoToast != nil, a.model.SessionID)
	}
}

func TestMobileAllNewFeatureScreenshots(t *testing.T) {
	dir := os.Getenv("SHIOJI_CAPTURE_VERIFY_DIR")
	if dir == "" {
		t.Skip("set SHIOJI_CAPTURE_VERIFY_DIR to capture all mobile feature acceptance screenshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	baseBytes, baseImg := makeDemoMarkupImageBytes(t)

	for _, dark := range []bool{false, true} {
		// 10: #1 Multi-Quote Tray + #4 Large Paste (粘贴文本.txt) + #9 @ Session Reference
		saveMobileTestPNG(t, dir, "10-ios-quote-paste-mention", dark, func(c *ui.Context) {
			a := makeMobileFeatureFixtureApp()
			key := a.model.DraftKey()
			a.stageReplyQuote(nil, "s-mobile-main", "a1", "多段引用自动收敛为可展开的引用托盘，保留单条移除与一键清空")
			a.stageReplyQuote(nil, "s-mobile-main", "a2", "超过 32 KiB 或 400 行自动转为 粘贴文本.txt 附件并随草稿上传")
			a.quoteTrayExpanded = map[string]bool{key: true}
			a.model.Attachments[key] = append(a.model.Attachments[key],
				app.DraftAttachment{
					Attachment:  domain.Attachment{ID: "paste-1", Name: "粘贴文本.txt", MIME: "text/plain", Size: 42180},
					DeviceID:    "dev-mac",
					WorkspaceID: "ws-shioji",
					Ready:       true,
				},
				app.DraftAttachment{
					Attachment:  makeSessionReferenceAttachment(a.model.Snapshot.Sessions[1], "shioji"),
					DeviceID:    "dev-mac",
					WorkspaceID: "ws-shioji",
					Ready:       true,
				},
			)
			a.model.Drafts[key] = "结合 @Worktree APFS 克隆与清理策略 与日志，补充一下测试边界。"
			a.conversation(c, nil, true)
		})

		// 11: #6 Docked Collapsible /btw Side-Chat Panel
		saveMobileTestPNG(t, dir, "11-ios-btw-sidechat", dark, func(c *ui.Context) {
			a := makeMobileFeatureFixtureApp()
			sc := a.sideChatFor("s-mobile-main")
			sc.open = true
			sc.collapsed = false
			sc.messages = []protocol.SideChatMessage{
				{Role: "user", Text: "400ms 重连显示阈值和 600ms 最短驻留时间在哪定义？"},
				{Role: "assistant", Text: "定义在 `internal/mobileclient/reconnect_hysteresis.go` 的 `ReconnectShowDelay` 与 `ReconnectMinHold` 常量中。"},
				{Role: "user", Text: "后台切网超过多久会主动重建连接？"},
				{Role: "assistant", Text: "当 NWPathMonitor 检测到 Wi-Fi/5G 切换且后台挂起满 3 秒，回到前台会触发 `handleForegroundResume` 立即重建通道。"},
			}
			sc.draft = "如何单独测试滞回状态机？"
			a.conversation(c, nil, true)
		})

		// 12: #5 Non-Destructive 5-Tool Image Markup Editor
		saveMobileTestPNG(t, dir, "12-ios-image-markup", dark, func(c *ui.Context) {
			a := makeMobileFeatureFixtureApp()
			doc := markup.NewDocument("img-1")
			doc.Annotations = []markup.Annotation{
				{ID: "a1", Tool: markup.ToolRect, Color: "#E5484D", StrokeWidth: 0.009, Points: []markup.Point{{X: 0.06, Y: 0.17}, {X: 0.94, Y: 0.50}}},
				{ID: "a2", Tool: markup.ToolArrow, Color: "#2563EB", StrokeWidth: 0.009, Points: []markup.Point{{X: 0.72, Y: 0.68}, {X: 0.45, Y: 0.36}}},
				{ID: "a3", Tool: markup.ToolStep, Color: "#E5484D", StrokeWidth: 0.009, Points: []markup.Point{{X: 0.11, Y: 0.24}}, StepNumber: 1},
				{ID: "a4", Tool: markup.ToolStep, Color: "#2563EB", StrokeWidth: 0.009, Points: []markup.Point{{X: 0.76, Y: 0.72}}, StepNumber: 2},
				{ID: "a5", Tool: markup.ToolText, Color: "#111113", StrokeWidth: 0.009, Points: []markup.Point{{X: 0.14, Y: 0.64}}, Text: "FIX PADDING"},
			}
			st := &mobileImageMarkupState{
				draftKey:     "session:s-mobile-main",
				attachmentID: "img-1",
				baseBytes:    baseBytes,
				baseName:     "screenshot.png",
				baseSrc:      baseImg,
				imgWidth:     680,
				imgHeight:    440,
				doc:          doc,
				activeTool:   markup.ToolArrow,
				activeColor:  "#E5484D",
				strokeWidth:  0.009,
			}
			a.mobileImageMarkupView(c, st, func() {})
		})

		// 13: #11 Idle Session Cross-Workspace Migration
		saveMobileTestPNG(t, dir, "13-ios-session-migration", dark, func(c *ui.Context) {
			a := makeMobileFeatureFixtureApp()
			st := &mobileMigrationState{
				session:       a.model.Snapshot.Sessions[0],
				sourceWS:      a.model.Snapshot.Workspaces[0],
				sourceDevice:  "MacBook Pro",
				selectedIndex: 0,
				targets: []mobileMigrationTarget{
					{deviceID: "dev-mac", deviceName: "MacBook Pro", workspaceID: "ws-design", workspaceName: "shioji-design", sameDevice: true, connected: true},
					{deviceID: "dev-mac", deviceName: "MacBook Pro", workspaceID: "ws-docs", workspaceName: "shioji-docs", sameDevice: true, connected: true},
					{deviceID: "dev-mba", deviceName: "MBA at Home", workspaceID: "ws-mba-shioji", workspaceName: "shioji", sameDevice: false, connected: true},
				},
			}
			a.mobileSessionMigrationView(c, st, func() {})
		})

		// 14: #12 Read-Only Workspace File Browser & Line-Range Comments
		saveMobileTestPNG(t, dir, "14-ios-review-files", dark, func(c *ui.Context) {
			a := makeMobileFeatureFixtureApp()
			r := &reviewState{
				session: a.model.Snapshot.Sessions[0],
				mode:    "文件",
			}
			a.loadReviewWorkspaceFiles(r)
			a.openReviewWorkspaceFile(r, domain.WorkspaceFile{
				Root: "/Users/shinya/src/shioji",
				Path: "internal/mobileclient/reconnect_hysteresis.go",
			})
			r.fileBrowser.commentDraft = "确认最短驻留是否需要重置 disconnectedSince"
			a.reviewContent(c, r, func() {})
		})

		// 15: #14 Workspace Worktree Automation Settings
		saveMobileTestPNG(t, dir, "15-ios-worktree-settings", dark, func(c *ui.Context) {
			a := makeMobileFeatureFixtureApp()
			ws := a.model.Snapshot.Workspaces[0]
			st := &mobileWorktreeState{
				showScriptDetail: true,
				showCandidates:   true,
			}
			a.mobileWorkspaceWorktreeTab(c, nil, &ws, st, false)
		})

		// 16: #21 Mobile Session List with Archive Undo Toast
		saveMobileTestPNG(t, dir, "16-ios-undo-toast", dark, func(c *ui.Context) {
			a := makeMobileFeatureFixtureApp()
			a.undoToast = &mobileUndoToast{
				message:   "已归档「旧调试会话」",
				expiresAt: time.Now().Add(time.Minute),
				undo:      func() {},
			}
			a.sessionList(c)
		})
	}
}
