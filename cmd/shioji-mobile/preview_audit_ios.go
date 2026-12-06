package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/markup"
	"shioji/internal/mobileclient"
	"shioji/internal/protocol"
)

func buildAuditMarkupDemoImage() ([]byte, image.Image) {
	w, h := 680, 440
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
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
			if (x >= 32 && x < w-32 && (y == 72 || y == 219 || y == 244 || y == 395)) ||
				((x == 32 || x == w-33) && ((y >= 72 && y < 220) || (y >= 244 && y < 396))) {
				c = color.NRGBA{214, 218, 224, 255}
			}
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
	_ = png.Encode(&buf, img)
	return buf.Bytes(), img
}

func (a *mobileApp) seedAuditFeatureFixture() (domain.Workspace, domain.Session) {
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
	ws3 := domain.Workspace{
		ID:       "ws-docs",
		DeviceID: "dev-mac",
		Name:     "shioji-docs",
		Folders:  []string{"/Users/shinya/src/shioji-docs"},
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
			{ID: "turn-1", Status: domain.ExecutionCompleted, CompletedAt: &done1, DurationMS: &dur1},
			{ID: "turn-2", Status: domain.ExecutionCompleted, CompletedAt: &done2, DurationMS: &dur2},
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

	m := a.model
	m.Connected = true
	m.WorkerMinor = protocol.Minor
	m.Snapshot = domain.Snapshot{
		DeviceID:   "dev-mac",
		ObservedAt: now,
		Workspaces: []domain.Workspace{ws1, ws2, ws3},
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
				Capabilities: domain.HarnessCapabilities{
					ToolServices:          true,
					ToolServiceInspection: true,
					SkillManagement:       true,
					HookManagement:        true,
				},
				Models: []domain.Model{
					{ID: "gpt-5.4", Name: "GPT-5.4", Default: true, Efforts: []string{"medium", "high"}, DefaultEffort: "medium"},
				},
			},
		},
	}
	a.endpoint = mobileclient.Endpoint{DeviceID: "dev-mac", Address: "mbp.local:22"}
	a.savedDevices.Devices = []savedMobileDevice{
		{Slot: "dev-mac", Name: "MacBook Pro", Endpoint: a.endpoint},
		{Slot: "dev-mba", Name: "MBA at Home", Endpoint: mobileclient.Endpoint{DeviceID: "dev-mba", Address: "mba.local:22"}},
	}
	return ws1, s1
}

func (a *mobileApp) openAuditPreviewBoard(board string) bool {
	if !strings.HasPrefix(board, "audit-") {
		return false
	}
	ws, s1 := a.seedAuditFeatureFixture()
	switch board {
	case "audit-terminal-tabs":
		a.openRemoteTerminalInDir(a.home, workspacePrimaryFolder(ws))
	case "audit-session-list":
	case "audit-navigation-order":
		a.sessionGroupings.Global = groupByWorkspace
	case "audit-top-overlay-reconnect":
		a.model.Connected = false
		a.model.ConnectionPhase = app.ConnectionUnavailable
		a.model.ConnectionError = "网络切换后通道超时，正在等待重连"
		a.openSession(s1.ID)
	case "audit-top-overlay-history-fail":
		a.model.Connected = true
		stale := a.model.Details[s1.ID]
		stale.Session.Revision = 12
		a.model.Details[s1.ID] = stale
		a.model.HistoryReads = map[string]*app.HistoryRead{
			s1.ID: {Error: "连接中断，仍可继续查看已加载内容"},
		}
		a.openSession(s1.ID)
	case "audit-quote-paste-mention":
		key := "session:" + s1.ID
		a.stageReplyQuote(nil, s1.ID, "a1", "多段引用自动收敛为可展开的引用托盘，保留单条移除与一键清空")
		a.stageReplyQuote(nil, s1.ID, "a2", "超过 32 KiB 或 400 行自动转为 粘贴文本.txt 附件并随草稿上传")
		a.splitRoot().quoteTrayExpanded = map[string]bool{key: true}
		a.model.Attachments[key] = append(a.model.Attachments[key],
			app.DraftAttachment{
				Attachment:  domain.Attachment{ID: "paste-1", Name: "粘贴文本.txt", MIME: "text/plain", Size: 42180},
				DeviceID:    "dev-mac",
				WorkspaceID: ws.ID,
				Ready:       true,
			},
			app.DraftAttachment{
				Attachment:  makeSessionReferenceAttachment(a.model.Snapshot.Sessions[1], ws.Name),
				DeviceID:    "dev-mac",
				WorkspaceID: ws.ID,
				Ready:       true,
			},
		)
		a.model.Drafts[key] = "结合 @Worktree APFS 克隆与清理策略 与日志，补充一下测试边界。"
		a.openSession(s1.ID)
	case "audit-btw-sidechat":
		sc := a.sideChatFor(s1.ID)
		sc.open = true
		sc.collapsed = false
		sc.messages = []protocol.SideChatMessage{
			{Role: "user", Text: "400ms 重连显示阈值和 600ms 最短驻留时间在哪定义？"},
			{Role: "assistant", Text: "定义在 `internal/mobileclient/reconnect_hysteresis.go` 的 `ReconnectShowDelay` 与 `ReconnectMinHold` 常量中。"},
			{Role: "user", Text: "后台切网超过多久会主动重建连接？"},
			{Role: "assistant", Text: "当 NWPathMonitor 检测到 Wi-Fi/5G 切换且后台挂起满 3 秒，回到前台会触发 `handleForegroundResume` 立即重建通道。"},
		}
		sc.draft = "如何单独测试滞回状态机？"
		a.openSession(s1.ID)
	case "audit-image-markup":
		baseBytes, baseImg := buildAuditMarkupDemoImage()
		doc := markup.NewDocument("img-1")
		doc.Annotations = []markup.Annotation{
			{ID: "a1", Tool: markup.ToolRect, Color: "#E5484D", StrokeWidth: 0.009, Points: []markup.Point{{X: 0.06, Y: 0.17}, {X: 0.94, Y: 0.50}}},
			{ID: "a2", Tool: markup.ToolArrow, Color: "#2563EB", StrokeWidth: 0.009, Points: []markup.Point{{X: 0.72, Y: 0.68}, {X: 0.45, Y: 0.36}}},
			{ID: "a3", Tool: markup.ToolStep, Color: "#E5484D", StrokeWidth: 0.009, Points: []markup.Point{{X: 0.11, Y: 0.24}}, StepNumber: 1},
			{ID: "a4", Tool: markup.ToolStep, Color: "#2563EB", StrokeWidth: 0.009, Points: []markup.Point{{X: 0.76, Y: 0.72}}, StepNumber: 2},
			{ID: "a5", Tool: markup.ToolText, Color: "#111113", StrokeWidth: 0.009, Points: []markup.Point{{X: 0.14, Y: 0.64}}, Text: "FIX PADDING"},
		}
		st := &mobileImageMarkupState{
			draftKey:     "session:" + s1.ID,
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
		var w *mygo.Window
		w = a.page("图片标注", func(c *ui.Context) {
			a.mobileImageMarkupView(c, st, func() {})
		})
		parent := a.home
		if a.wide && a.detail != nil {
			a.openSession(s1.ID)
			parent = a.detail
		}
		a.pushWithCommit(parent, w, "完成标注", func() {})
	case "audit-session-migration":
		st := &mobileMigrationState{
			session:       s1,
			sourceWS:      ws,
			sourceDevice:  "MacBook Pro",
			selectedIndex: 0,
			targets: []mobileMigrationTarget{
				{deviceID: "dev-mac", deviceName: "MacBook Pro", workspaceID: "ws-design", workspaceName: "shioji-design", sameDevice: true, connected: true},
				{deviceID: "dev-mac", deviceName: "MacBook Pro", workspaceID: "ws-docs", workspaceName: "shioji-docs", sameDevice: true, connected: true},
				{deviceID: "dev-mba", deviceName: "MBA at Home", workspaceID: "ws-mba-shioji", workspaceName: "shioji", sameDevice: false, connected: true},
			},
		}
		w := a.page("迁移会话", func(c *ui.Context) {
			a.mobileSessionMigrationView(c, st, func() {})
		})
		a.pushWithCommit(a.home, w, "确认迁移", func() {})
	case "audit-review-file-tree":
		r := a.openReview(a.home, s1, nil, nil)
		r.mode = "文件"
		a.loadReviewWorkspaceFiles(r)
	case "audit-review-files":
		r := a.openReview(a.home, s1, nil, nil)
		r.mode = "文件"
		a.loadReviewWorkspaceFiles(r)
		a.openReviewWorkspaceFile(r, domain.WorkspaceFile{
			Root: "/Users/shinya/src/shioji",
			Path: "internal/mobileclient/reconnect_hysteresis.go",
		})
		r.fileBrowser.commentDraft = "确认最短驻留是否需要重置 disconnectedSince"
	case "audit-worktree-settings":
		a.openWorkspaceTab(a.home, ws, "Worktree", &mobileWorktreeState{
			showScriptDetail: true,
			showCandidates:   true,
		})
	case "audit-undo-toast":
		a.splitRoot().undoToast = &mobileUndoToast{
			message:   "已归档「旧调试会话」",
			expiresAt: time.Now().Add(5 * time.Minute),
			undo:      func() {},
		}
	default:
		return false
	}
	a.refresh()
	return true
}
