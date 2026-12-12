package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/markup"
	"shioji/internal/protocol"
	"shioji/internal/transport"
)

func featureAcceptanceBaseView(t *testing.T, now time.Time) *View {
	t.Helper()
	m := app.NewModel()
	m.LocalDeviceID = "dev-local"
	m.LocalDeviceName = "这台 Mac"
	m.ActiveConnection = "local"
	m.Connected = true
	m.Connections = []app.DeviceConnection{
		{
			ID:       "remote-air",
			DeviceID: "dev-air",
			Name:     "MacBook Air",
			SSH:      transport.SSH{Target: "shinya@macbook-air.local", Worker: "/usr/local/bin/shioji-worker"},
		},
	}

	wsLocal := domain.Workspace{
		ID:       "ws-shioji",
		DeviceID: "dev-local",
		Name:     "shioji",
		Folders:  []string{"/Users/shinya/src/shioji"},
		Worktree: &domain.WorktreePolicy{
			PrewarmEnabled: true,
			PrewarmPaths:   []string{"node_modules", ".venv"},
			AutoCleanup:    true,
			IdleDays:       7,
			RequireMerged:  true,
		},
	}
	wsOtherLocal := domain.Workspace{
		ID:       "ws-mygo",
		DeviceID: "dev-local",
		Name:     "mygo",
		Folders:  []string{"/Users/shinya/src/mygo"},
	}
	wsRemote := domain.Workspace{
		ID:       "ws-air-app",
		DeviceID: "dev-air",
		Name:     "shioji-mobile",
		Folders:  []string{"/Users/shinya/src/shioji-mobile"},
	}

	sMain := domain.Session{
		ID:          "s-main",
		WorkspaceID: wsLocal.ID,
		Title:       "重连防抖与工作区检查器改造",
		HarnessID:   "codex",
		Status:      domain.ExecutionIdle,
		Revision:    14,
		GitBranch:   "feat/lody-t3code-audit",
		Context: domain.LaunchContext{
			DeviceID: "dev-local",
			CWD:      "/Users/shinya/src/shioji",
			Branch:   "feat/lody-t3code-audit",
		},
	}
	sOther := domain.Session{
		ID:          "s-auth",
		WorkspaceID: wsLocal.ID,
		Title:       "SSH 主机指纹校验与 Tailnet 路径探测",
		HarnessID:   "codex",
		Status:      domain.ExecutionIdle,
		Revision:    8,
		GitBranch:   "main",
		Context: domain.LaunchContext{
			DeviceID: "dev-local",
			CWD:      "/Users/shinya/src/shioji",
			Branch:   "main",
		},
	}
	sThird := domain.Session{
		ID:          "s-archive-candidate",
		WorkspaceID: wsOtherLocal.ID,
		Title:       "MyGo 原生阴影与暗色材质核对",
		HarnessID:   "codex",
		Status:      domain.ExecutionIdle,
		Revision:    4,
		GitBranch:   "main",
		Context: domain.LaunchContext{
			DeviceID: "dev-local",
			CWD:      "/Users/shinya/src/mygo",
			Branch:   "main",
		},
	}

	localSnap := domain.Snapshot{
		DeviceID:   "dev-local",
		Workspaces: []domain.Workspace{wsLocal, wsOtherLocal},
		Sessions:   []domain.Session{sMain, sOther, sThird},
	}
	remoteSnap := domain.Snapshot{
		DeviceID:   "dev-air",
		Workspaces: []domain.Workspace{wsRemote},
	}

	quoteAtt := domain.Attachment{
		ID:         "att-q-sent",
		Kind:       domain.QuotedExcerptResource,
		Name:       "引用：内部工作树清理须满足三守卫",
		MIME:       "text/plain",
		SourcePath: "item:i-assistant-1",
	}
	sessAtt := domain.Attachment{
		ID:         "att-s-sent",
		Kind:       domain.SessionReferenceResource,
		Name:       "会话：SSH 主机指纹校验",
		MIME:       "text/plain",
		SourcePath: "session:" + sOther.ID,
	}

	sent1 := now.Add(-12 * time.Minute)
	sent2 := now.Add(-5 * time.Minute)
	detail := domain.SessionDetail{
		Session:       sMain,
		HistoryLoaded: true,
		Items: []domain.Item{
			{
				ID:     "i-user-1",
				Kind:   "user",
				Text:   "梳理一下这次 Worktree 清理守卫和右侧只读文件树的实现边界。",
				SentAt: &sent1,
				Final:  true,
			},
			{
				ID:     "i-assistant-1",
				Kind:   "assistant",
				Text:   "已完成两项核心边界收敛：\n\n1. **Worktree 自动化**：采用 macOS APFS CoW（`cp -cR`）预热依赖；内部工作树清理必须同时满足三项守卫：会话闲置无活动轮、工作区干净无未提交更改、且可选要求分支已合并；`.shioji/worktree.json` 脚本须先通过 SHA256 显式信任。\n2. **右侧检查器只读文件树**：作为第 5 个可拖拽图标 Tab 挂载，严格只读，支持行范围评论回插输入框与 Open-In 外部打开。",
				TurnID: "turn-1",
				Final:  true,
			},
			{
				ID:     "i-user-2",
				Kind:   "user",
				Text:   "参考这条策略 并结合 补齐单测。",
				SentAt: &sent2,
				Final:  true,
				Attachments: []domain.Attachment{
					quoteAtt,
					sessAtt,
				},
				ReferencePositions: []domain.ReferencePosition{
					{Position: 7, AttachmentID: quoteAtt.ID},
					{Position: 11, AttachmentID: sessAtt.ID},
				},
			},
			{
				ID:     "i-assistant-2",
				Kind:   "assistant",
				Text:   "已为三项守卫、APFS CoW 克隆路径校验以及 SHA256 脚本变更后自动失效补齐回归单测，全部通过。",
				TurnID: "turn-2",
				Final:  true,
			},
		},
		Plan: &domain.Plan{
			TurnID: "turn-2",
			Steps: []domain.PlanStep{
				{Text: "落地 Worktree APFS CoW 预热与三守卫清理", Status: "completed"},
				{Text: "接入检查器第 5 个只读 Files Tab 与 Open-In", Status: "completed"},
				{Text: "生成原生渲染验收截图并更新 Artideck 画板", Status: "in_progress"},
			},
		},
	}

	readiness := domain.Readiness{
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

	m.Snapshot = localSnap
	m.Details = map[string]domain.SessionDetail{sMain.ID: detail}
	m.WorkspaceID = wsLocal.ID
	m.SessionID = sMain.ID
	m.Readiness = readiness
	m.WorkerMinor = protocol.WorktreeAutomationMinor
	m.DeviceStates = map[string]*app.DeviceState{
		"local": {
			Connected:   true,
			WorkerMinor: protocol.WorktreeAutomationMinor,
			Snapshot:    localSnap,
			Readiness:   readiness,
		},
		"remote-air": {
			Connected:   true,
			WorkerMinor: protocol.WorktreeAutomationMinor,
			Snapshot:    remoteSnap,
			Readiness:   readiness,
		},
	}

	ctrl := app.NewController(t.TempDir())
	v := New(m, ctrl, "")
	return v
}

func sampleMarkupPNG(t *testing.T) []byte {
	t.Helper()
	w, h := 640, 400
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{244, 245, 248, 255}
	card := color.RGBA{255, 255, 255, 255}
	border := color.RGBA{218, 222, 230, 255}
	bar := color.RGBA{233, 236, 242, 255}
	accent := color.RGBA{56, 62, 74, 255}
	muted := color.RGBA{165, 172, 186, 255}

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, bg)
		}
	}
	fillRect := func(x0, y0, x1, y1 int, c color.RGBA) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				if x >= 0 && x < w && y >= 0 && y < h {
					img.SetRGBA(x, y, c)
				}
			}
		}
	}
	fillRect(28, 24, 612, 376, border)
	fillRect(30, 26, 610, 374, card)
	fillRect(30, 26, 610, 62, bar)
	fillRect(30, 62, 185, 374, color.RGBA{249, 250, 252, 255})
	fillRect(185, 62, 186, 374, border)
	fillRect(46, 84, 165, 96, accent)
	fillRect(46, 112, 150, 122, muted)
	fillRect(46, 136, 158, 146, muted)
	fillRect(212, 86, 580, 182, color.RGBA{246, 247, 250, 255})
	fillRect(228, 104, 420, 116, accent)
	fillRect(228, 130, 540, 140, muted)
	fillRect(228, 150, 490, 160, muted)
	fillRect(212, 294, 580, 354, border)
	fillRect(214, 296, 578, 352, card)
	fillRect(228, 316, 410, 326, muted)

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestLodyT3CodeFeatureAcceptanceScreenshots(t *testing.T) {
	dir := os.Getenv("SHIOJI_CAPTURE_VERIFY_DIR")
	if dir == "" {
		t.Skip("set SHIOJI_CAPTURE_VERIFY_DIR to capture feature acceptance screenshots")
	}
	now := time.Date(2026, 12, 4, 15, 30, 0, 0, time.Local)
	const scale = 2

	renderBoth := func(name string, build func(dark bool) *View) {
		for _, dark := range []bool{false, true} {
			theme := "light"
			if dark {
				theme = "dark"
			}
			v := build(dark)
			tester := n.NewTester(v.View, 1280, 800)
			tester.SetDark(dark)
			tester.SetScale(scale)
			tester.SetPreferences(n.Preferences{ReduceMotion: true})
			tester.Frame()
			tester.Advance(time.Second)
			saveVerifyPNG(t, dir, name+"-"+theme+".png", tester)
		}
	}

	// 1. #1 Selection Quote (floating toolbar + compact multi-quote tray + sent quote card) + #9 @ Session Mention + #4 Large Paste pill
	renderBoth("01-quote-mention-paste", func(dark bool) *View {
		v := featureAcceptanceBaseView(t, now)
		v.rememberQuoteExcerpt("att-q-sent", "内部工作树清理必须同时满足三项守卫：会话闲置无活动轮、工作区干净无未提交更改、且可选要求分支已合并。")
		key := v.Model.DraftKey()
		v.quoteExcerptToComposer(quoteSelectionState{
			SessionID: "s-main",
			ItemID:    "i-assistant-1",
			Source:    "reply",
			Text:      "采用 macOS APFS CoW（cp -cR）预热依赖；内部工作树清理必须同时满足三项守卫：会话闲置无活动轮、工作区干净无未提交更改。",
		})
		v.quoteExcerptToComposer(quoteSelectionState{
			SessionID: "s-main",
			ItemID:    "i-assistant-1",
			Source:    "reply",
			Text:      "右侧检查器只读文件树作为第 5 个可拖拽图标 Tab 挂载，严格只读，支持行范围评论回插输入框。",
		})
		v.quoteSelection = &quoteSelectionState{
			SessionID: "s-main",
			ItemID:    "i-assistant-1",
			Source:    "reply",
			Text:      "采用 macOS APFS CoW（cp -cR）预热依赖；内部工作树清理必须同时满足三项守卫",
			Anchor:    n.Rect{X: 740, Y: 196, W: 220, H: 20},
			Pinned:    true,
		}
		sessAtt := domain.Attachment{
			ID:         "att-s-draft",
			Kind:       domain.SessionReferenceResource,
			Name:       "会话：SSH 主机指纹校验",
			MIME:       "text/plain",
			SourcePath: "session:s-auth",
		}
		pasteAtt := domain.Attachment{
			ID:   "att-paste-1",
			Name: "粘贴文本.txt",
			MIME: "text/plain",
			Size: 42 * 1024,
		}
		v.Model.Attachments[key] = append(v.Model.Attachments[key],
			app.DraftAttachment{Attachment: sessAtt, WorkspaceID: "ws-shioji", DeviceID: "dev-local", Ready: true},
			app.DraftAttachment{Attachment: pasteAtt, WorkspaceID: "ws-shioji", DeviceID: "dev-local", Ready: true},
		)
		v.Model.Drafts[key] = "请结合这几处上下文补充回归测试并核对边界"
		return v
	})

	// 2. #5 Non-destructive 5-tool image markup modal
	basePNG := sampleMarkupPNG(t)
	baseDecoded, _, err := image.Decode(bytes.NewReader(basePNG))
	if err != nil {
		t.Fatal(err)
	}
	baseBitmap := n.NewBitmap(markup.RenderToImage(baseDecoded, markup.NewDocument("att-shot-1")))
	renderBoth("02-image-markup-editor", func(dark bool) *View {
		v := featureAcceptanceBaseView(t, now)
		doc := markup.NewDocument("att-shot-1")
		doc.Annotations = []markup.Annotation{
			{ID: "a1", Tool: markup.ToolRect, Color: "#ef4444", StrokeWidth: 0.008, Points: []markup.Point{{X: 0.33, Y: 0.21}, {X: 0.91, Y: 0.46}}},
			{ID: "a2", Tool: markup.ToolArrow, Color: "#ef4444", StrokeWidth: 0.008, Points: []markup.Point{{X: 0.23, Y: 0.63}, {X: 0.35, Y: 0.43}}},
			{ID: "a3", Tool: markup.ToolStep, Color: "#ef4444", StrokeWidth: 0.008, Points: []markup.Point{{X: 0.32, Y: 0.21}}, StepNumber: 1},
			{ID: "a4", Tool: markup.ToolStep, Color: "#3b82f6", StrokeWidth: 0.008, Points: []markup.Point{{X: 0.33, Y: 0.74}}, StepNumber: 2},
			{ID: "a5", Tool: markup.ToolText, Color: "#111827", StrokeWidth: 0.008, Points: []markup.Point{{X: 0.38, Y: 0.54}}, Text: "Check padding & shadow"},
		}
		v.imageMarkupModal = &imageMarkupEditorState{
			DraftKey:     v.Model.DraftKey(),
			AttachmentID: "att-shot-1",
			BaseBytes:    basePNG,
			BaseName:     "ui-capture.png",
			BaseImage:    baseBitmap,
			ImgWidth:     640,
			ImgHeight:    400,
			Doc:          doc,
			ActiveTool:   markup.ToolArrow,
			ActiveColor:  "#ef4444",
			StrokeWidth:  0.008,
		}
		return v
	})

	// 3. #6 Ephemeral read-only /btw side-chat drawer (Option B)
	renderBoth("03-sidechat-btw-drawer", func(dark bool) *View {
		v := featureAcceptanceBaseView(t, now)
		st := v.sideChatFor("s-main")
		st.Open = true
		st.SnapshotRevision = 14
		st.Draft = "确认 .shioji/worktree.json 变更后会失效吗？"
		st.Entries = []sideChatEntry{
			{
				ID:       "btw-1",
				Question: "/btw 三项清理守卫具体怎么判定分支是否已合并？",
				Answer:   "在 `internal/worker/worktree_automation.go` 中通过 `git merge-base --is-ancestor <branch> <base>` 判定：\n\n- 只检查由 Shioji 登记拥有的 worktree\n- 任何活动轮、待确认请求、后台任务或未提交改动都会直接阻断删除\n- 实际删除调用普通 `git worktree remove`（永不传 `--force`）",
				Revision: 14,
				Model:    "GPT-5.4",
			},
		}
		return v
	})

	// 4. #12 Right inspector 5th draggable read-only Files tab (file viewer + line comment)
	renderBoth("04-inspector-readonly-files", func(dark bool) *View {
		v := featureAcceptanceBaseView(t, now)
		v.Model.Inspectors["s-main"] = true
		v.Model.InspectorWidth = 420
		v.Model.InspectorLayout = app.InspectorLayout{
			Groups: []app.InspectorGroup{
				{Views: []string{"files", "changes", "tasks"}, Selected: "files"},
			},
		}
		cs := &changesState{}
		fb := cs.filesBrowser()
		fb.Root = "/Users/shinya/src/shioji"
		fb.Dirs[""] = []protocol.WorkspaceFileEntry{
			{Path: "internal", Name: "internal", IsDir: true},
			{Path: "cmd", Name: "cmd", IsDir: true},
			{Path: "AGENTS.md", Name: "AGENTS.md", Size: 18420},
		}
		fb.SelectedPath = "internal/worker/worktree_automation.go"
		fb.SelectStartLine = 4
		fb.SelectEndLine = 7
		fb.CommentOpen = true
		fb.CommentDraft = "确认这里遇到符号链接逃逸仓库根目录时直接拒绝。"
		fb.ViewerContent = &protocol.WorkspaceFileContent{
			Path: "internal/worker/worktree_automation.go",
			Size: 1248,
			Content: `package worker

func prewarmWorktreePaths(repoRoot, wtDir string, relPaths []string) []string {
	for _, raw := range relPaths {
		rel, err := validateRelativePrewarmPath(repoRoot, raw)
		if err != nil {
			continue // 拒绝绝对路径、.. 与符号链接逃逸
		}
		_ = exec.Command("/bin/cp", "-cR", src, dst).Run()
	}
	return warmed
}`,
		}
		if v.changes == nil {
			v.changes = map[string]*changesState{}
		}
		v.changes["s-main"] = cs
		return v
	})

	// 5. #21 Archive 5s Undo Toast + #17 Title Regen sidebar context
	renderBoth("05-archive-undo-toast", func(dark bool) *View {
		v := featureAcceptanceBaseView(t, now)
		v.showUndoArchive("local", "ws-mygo", "s-archive-candidate", "MyGo 原生阴影与暗色材质核对", 4, app.SessionLocation{
			DeviceID:    "dev-local",
			WorkspaceID: "ws-mygo",
			SessionID:   "s-archive-candidate",
		})
		return v
	})

	// 6. #11 Idle Session Cross-Workspace Migration Modal
	renderBoth("06-session-migration-modal", func(dark bool) *View {
		v := featureAcceptanceBaseView(t, now)
		v.migrationModal = &sessionMigrationModalState{
			Session:             v.Model.Snapshot.Sessions[0],
			SourceConnection:    "local",
			SelectedWorkspaceID: "ws-air-app",
			ArchiveSource:       true,
		}
		return v
	})

	// 7. #14 Workspace Settings -> Dedicated Worktree Tab (创建时 + 清理)
	renderBoth("07-worktree-automation-settings", func(dark bool) *View {
		v := featureAcceptanceBaseView(t, now)
		v.editWorkspace(v.Model.Snapshot.Workspaces[0])
		v.workspaceEditor.Tab = "Worktree"
		v.workspaceEditor.Worktree = &workspaceWorktreeState{
			Loaded:           true,
			PrewarmPathsText: "node_modules, .venv",
			ShowCandidates:   false,
			Status: protocol.WorktreeStatusResult{
				Exists:        true,
				ConfigPath:    ".shioji/worktree.json",
				SHA256:        "8f4c2a19d7b604e3f1a8c5d920b14e7a9c63d2f8a1e45b0c7d3e9f2a1b4c6d8e",
				Trusted:       false,
				OnCreate:      []string{"pnpm install --frozen-lockfile --prefer-offline"},
				OnCleanup:     []string{"rm -rf .tmp-cache"},
				EligibleCount: 1,
				Candidates: []protocol.WorktreeCleanupCandidate{
					{
						Path:     "/Users/shinya/src/shioji/.worktrees/feat-old-sidebar",
						Branch:   "feat/old-sidebar",
						IdleDays: 11,
						Clean:    true,
						Merged:   true,
						Eligible: true,
					},
					{
						Path:       "/Users/shinya/src/shioji/.worktrees/wip-tailnet-probe",
						Branch:     "wip/tailnet-probe",
						IdleDays:   2,
						Clean:      false,
						Merged:     false,
						Eligible:   false,
						SkipReason: "存在未提交改动",
					},
				},
			},
		}
		return v
	})
}

func TestBtwSlashCommandAndMultiQuoteTray(t *testing.T) {
	now := time.Date(2026, 12, 4, 15, 30, 0, 0, time.Local)
	v := featureAcceptanceBaseView(t, now)

	// 1. `/btw` appears in built-in slash commands for active sessions, not on Home.
	cmds := v.slashCommands(v.Model.DraftKey(), 0, "b")
	foundBtw := false
	for _, cmd := range cmds {
		if cmd == slashBtw {
			foundBtw = true
		}
	}
	if !foundBtw {
		t.Fatalf("expected /btw in slashCommands for active session, got %v", cmds)
	}
	v.Model.SessionID = ""
	if homeCmds := v.slashCommands(v.Model.DraftKey(), 0, "b"); len(homeCmds) != 0 {
		t.Fatalf("expected no /btw on home draft, got %v", homeCmds)
	}
	v.Model.SessionID = "s-main"

	// 2. Typing `/btw` opens the docked panel above the composer without leaking into main draft.
	key := v.Model.DraftKey()
	v.Model.Drafts[key] = "/btw"
	if !v.tryBtwCommand() {
		t.Fatal("expected tryBtwCommand to intercept /btw")
	}
	if v.Model.Drafts[key] != "" {
		t.Fatalf("expected main draft cleared after /btw, got %q", v.Model.Drafts[key])
	}
	st := v.sideChatFor("s-main")
	if !st.Open || st.Collapsed {
		t.Fatalf("expected docked sidechat open and expanded, got open=%v collapsed=%v", st.Open, st.Collapsed)
	}

	// 3. Multi-quote tray stages 2 quotes and renders cleanly with docked sidechat.
	v.quoteExcerptToComposer(quoteSelectionState{SessionID: "s-main", ItemID: "i-assistant-1", Source: "reply", Text: "第一段引用"})
	v.quoteExcerptToComposer(quoteSelectionState{SessionID: "s-main", ItemID: "i-assistant-2", Source: "reply", Text: "第二段引用"})
	if got := len(v.Model.Attachments[key]); got != 2 {
		t.Fatalf("expected 2 staged quote attachments, got %d", got)
	}
	tester := n.NewTester(v.View, 1280, 800)
	tester.SetPreferences(n.Preferences{ReduceMotion: true})
	v.Sync()
	tester.Frame()
	if v.dockHeight <= 0 {
		t.Fatalf("expected conversation-dock height measured with docked sidechat, got %v", v.dockHeight)
	}

	// 4. Collapsed sidechat strip also renders cleanly without panic.
	st.Collapsed = true
	tester.Frame()

	// 5. Dedicated Worktree tab renders cleanly inside workspace settings.
	v.editWorkspace(v.Model.Snapshot.Workspaces[0])
	v.workspaceEditor.Tab = "Worktree"
	v.workspaceEditor.Worktree = &workspaceWorktreeState{
		Loaded:           true,
		PrewarmPathsText: "node_modules",
	}
	v.Sync()
	tester.Frame()
	if !v.workspaceEditor.Workspace.Worktree.PrewarmEnabled {
		t.Fatal("expected non-empty PrewarmPathsText to enable PrewarmEnabled")
	}
	v.workspaceEditor.Worktree.PrewarmPathsText = ""
	v.Sync()
	tester.Frame()
	if v.workspaceEditor.Workspace.Worktree.PrewarmEnabled {
		t.Fatal("expected empty PrewarmPathsText to disable PrewarmEnabled")
	}
}
