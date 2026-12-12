package ui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func saveAcceptancePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode %s: %v", path, err)
	}
}

func TestCaptureOrchestratorAcceptance(t *testing.T) {
	outDir := os.Getenv("SHIOJI_ORCH_ACCEPTANCE_DIR")
	if outDir == "" {
		t.Skip("set SHIOJI_ORCH_ACCEPTANCE_DIR to capture macOS 2x Retina orchestrator acceptance screenshots")
	}

	const scale = 2.0
	now := time.Now().UTC()
	started := now.Add(-102 * time.Second)

	baseModel := func() *app.Model {
		m := app.NewModel()
		m.Connected = true
		m.ActiveConnection = "local"
		m.LocalDeviceID = "mac-studio"
		m.LocalDeviceName = "Mac Studio"
		m.WorkerMinor = protocol.OrchestrationMinor
		m.Snapshot.DeviceID = "mac-studio"
		m.Snapshot.Workspaces = []domain.Workspace{{
			ID:       "ws-1",
			DeviceID: "mac-studio",
			Name:     "shioji-server",
			Folders:  []string{"/Users/developer/shioji-server"},
			Revision: 1,
		}}
		m.Readiness = domain.Readiness{
			State:       domain.RuntimeReady,
			HarnessID:   "claude",
			Models:      []domain.Model{{ID: "claude-opus-4-6", Name: "Claude Opus 4.6", Default: true, Efforts: []string{"medium", "high"}}},
			Permissions: []string{"read-only", "default", "auto-approve", "yolo"},
			PermissionChoices: []domain.OptionChoice{
				{ID: "read-only", Name: "只读", Description: "仅读取与分析"},
				{ID: "default", Name: "默认", Description: "敏感操作前询问"},
				{ID: "auto-approve", Name: "自动批准", Description: "沙箱内自动执行"},
				{ID: "yolo", Name: "YOLO", Description: "无沙箱完全放行"},
			},
			Plan: true,
			Capabilities: domain.HarnessCapabilities{
				Steer: true, Interrupt: true, Resume: true, Continue: true, Skills: true, SkillManagement: true,
			},
			Harnesses: []domain.HarnessInfo{
				{
					ID:          "claude",
					Name:        "Claude Code",
					Configured:  true,
					State:       domain.RuntimeReady,
					Models:      []domain.Model{{ID: "claude-opus-4-6", Name: "Claude Opus 4.6", Default: true, Efforts: []string{"medium", "high"}}},
					Permissions: []string{"read-only", "default", "auto-approve", "yolo"},
					Plan:        true,
					Capabilities: domain.HarnessCapabilities{
						Steer: true, Interrupt: true, Resume: true, Continue: true, Skills: true, SkillManagement: true,
					},
				},
				{
					ID:          "codex",
					Name:        "Codex",
					Configured:  true,
					State:       domain.RuntimeReady,
					Models:      []domain.Model{{ID: "gpt-5.4", Name: "GPT-5.4", Default: true, Efforts: []string{"medium", "high"}}},
					Permissions: []string{"read-only", "default", "auto-approve", "yolo"},
					Capabilities: domain.HarnessCapabilities{
						Steer: true, Interrupt: true, Resume: true, Continue: true, Skills: true, SkillManagement: true,
					},
				},
				{
					ID:         "prof-plan",
					Name:       "架构与规划",
					Configured: true,
					State:      domain.RuntimeReady,
					Profile: &domain.AgentProfile{
						ID:           "prof-plan",
						HarnessID:    "claude",
						Name:         "架构与规划",
						Mode:         domain.AgentProfileAccount,
						Authorized:   true,
						UsageNotes:   "用于架构设计、根因排查与多方案权衡收敛",
						SystemPrompt: "优先指出隐性边界与状态机漏洞，不做冗余抽象。",
					},
					Models:      []domain.Model{{ID: "claude-opus-4-6", Name: "Claude Opus 4.6", Default: true}},
					Permissions: []string{"read-only", "default"},
					Capabilities: domain.HarnessCapabilities{
						Steer: true, Interrupt: true, Resume: true, Skills: true, SkillManagement: true,
					},
				},
				{
					ID:         "prof-backend",
					Name:       "后端并行实现",
					Configured: true,
					State:      domain.RuntimeReady,
					Profile: &domain.AgentProfile{
						ID:           "prof-backend",
						HarnessID:    "codex",
						Name:         "后端并行实现",
						Mode:         domain.AgentProfileAccount,
						Authorized:   true,
						UsageNotes:   "用于 Go 后端并发实现、单测补齐与重构",
						SystemPrompt: "修改后必跑 go test -race，保持现有代码风格。",
					},
					Models:      []domain.Model{{ID: "gpt-5.4", Name: "GPT-5.4", Default: true}},
					Permissions: []string{"read-only", "default", "auto-approve", "yolo"},
					Capabilities: domain.HarnessCapabilities{
						Steer: true, Interrupt: true, Resume: true, Skills: true, SkillManagement: true,
					},
				},
				{
					ID:         "prof-review",
					Name:       "独立只读审查",
					Configured: true,
					State:      domain.RuntimeReady,
					Profile: &domain.AgentProfile{
						ID:           "prof-review",
						HarnessID:    "codex",
						Name:         "独立只读审查",
						Mode:         domain.AgentProfileAccount,
						Authorized:   true,
						UsageNotes:   "独立审查 Diff、安全边界与遗漏测试（严格只读）",
						SystemPrompt: "只输出可执行缺陷清单与行号证据，严禁改文件。",
					},
					Models:      []domain.Model{{ID: "gpt-5.4", Name: "GPT-5.4", Default: true}},
					Permissions: []string{"read-only"},
					Capabilities: domain.HarnessCapabilities{
						Steer: true, Interrupt: true, Resume: true, Skills: true, SkillManagement: true,
					},
				},
			},
		}
		m.DeviceStates["local"] = &app.DeviceState{
			Connected:       true,
			ConnectionEpoch: "ep-1",
			WorkerMinor:     protocol.OrchestrationMinor,
			Snapshot:        m.Snapshot,
			Readiness:       m.Readiness,
		}
		parent := domain.Session{
			ID:                   "ses-parent",
			WorkspaceID:          "ws-1",
			Title:                "重构认证链路并补全 E2E",
			HarnessID:            "claude",
			ThreadID:             "thr-parent",
			OrchestrationEnabled: true,
			Status:               domain.ExecutionCompleted,
			GitBranch:            "main",
			Context:              domain.LaunchContext{DeviceID: "mac-studio", CWD: "/Users/developer/shioji-server", Branch: "main"},
			Config:               domain.RunConfig{Model: "claude-opus-4-6", Effort: "high", Permission: "default"},
		}
		child1 := domain.Session{
			ID:          "ses-c1",
			WorkspaceID: "ws-1",
			Title:       "实现 JWT 刷新与中间件鉴权",
			HarnessID:   "codex",
			ThreadID:    "thr-c1",
			Status:      domain.ExecutionCompleted,
			GitBranch:   "shioji/wt-auth-c1",
			Lineage:     &domain.SessionLineage{ParentSessionID: "ses-parent", RootSessionID: "ses-parent", Depth: 1},
			Context:     domain.LaunchContext{DeviceID: "mac-studio", CWD: "/Users/developer/shioji-server-wt-c1", Branch: "shioji/wt-auth-c1"},
			Config:      domain.RunConfig{Model: "gpt-5.4", Permission: "default"},
		}
		other := domain.Session{
			ID:          "ses-other",
			WorkspaceID: "ws-1",
			Title:       "修复 Tailnet 断线重连",
			HarnessID:   "codex",
			Status:      domain.ExecutionIdle,
			GitBranch:   "main",
		}
		m.Snapshot.Sessions = []domain.Session{parent, child1, other}
		m.DeviceStates["local"] = &app.DeviceState{
			Connected:       true,
			ConnectionEpoch: "ep-1",
			WorkerMinor:     protocol.OrchestrationMinor,
			Snapshot:        m.Snapshot,
			Readiness:       m.Readiness,
		}
		m.WorkspaceID = "ws-1"
		m.SessionID = "ses-parent"

		children := []domain.DelegatedChild{
			{
				ID:              "ch-1",
				ParentSessionID: "ses-parent",
				RootSessionID:   "ses-parent",
				Depth:           1,
				DeviceID:        "mac-studio",
				WorkspaceID:     "ws-1",
				SessionID:       "ses-c1",
				Title:           "实现 JWT 刷新与中间件鉴权",
				HarnessID:       "codex",
				Branch:          "shioji/wt-auth-c1",
				WorktreePath:    "/Users/developer/shioji-server-wt-c1",
				Isolation:       domain.IsolationWorktree,
				Permission:      "default",
				State:           domain.DelegatedStateCompleted,
				Phase:           "已完成 · 24 个单测与竞态测试全部通过",
				AddedLines:      184,
				DeletedLines:    32,
				StartedAt:       started,
			},
			{
				ID:                  "ch-2",
				ParentSessionID:     "ses-parent",
				RootSessionID:       "ses-parent",
				Depth:               1,
				DeviceID:            "mac-mini",
				DeviceName:          "Mac mini · 11ms",
				Remote:              true,
				WorkspaceID:         "shioji-web",
				SessionID:           "ses-c2",
				Title:               "更新前端登录态与 E2E 快照",
				HarnessID:           "antigravity",
				Branch:              "shioji/wt-web-c2",
				Isolation:           domain.IsolationWorktree,
				Permission:          "default",
				State:               domain.DelegatedStateApproval,
				Phase:               "等待你直连 Mac mini 审批 pnpm test:e2e",
				PendingRequestCount: 1,
				StartedAt:           started.Add(15 * time.Second),
			},
			{
				ID:                  "ch-3",
				ParentSessionID:     "ses-parent",
				RootSessionID:       "ses-parent",
				Depth:               1,
				DeviceID:            "mac-studio",
				WorkspaceID:         "ws-1",
				SessionID:           "ses-c3",
				Title:               "高并发刷新压测回归",
				HarnessID:           "codex",
				Branch:              "shioji/wt-bench-c3",
				Isolation:           domain.IsolationWorktree,
				Permission:          "default",
				State:               domain.DelegatedStateCircuitBroken,
				Phase:               "已熔断（Circuit 3/3）· 构建连续失败 3 次",
				ConsecutiveFailures: 3,
				CircuitBroken:       true,
				StartedAt:           started.Add(30 * time.Second),
			},
		}
		dur := int64(12400)
		inTok, outTok, cacheTok := int64(6200), int64(940), int64(4100)
		m.Details["ses-parent"] = domain.SessionDetail{
			Session:           parent,
			HistoryLoaded:     true,
			DelegatedChildren: children,
			Turns: []domain.Turn{{
				ID:                "t-1",
				Order:             1,
				Status:            domain.ExecutionCompleted,
				DurationMS:        &dur,
				InputTokens:       &inTok,
				OutputTokens:      &outTok,
				CachedInputTokens: &cacheTok,
			}},
			Works: []domain.WorkActivity{
				{
					ID:        "w-native-1",
					Kind:      "agent",
					TurnID:    "t-1",
					Title:     "代码库符号索引检索",
					State:     "completed",
					Latest:    "已定位全部 SessionVerifier 调用点并交回主上下文",
					StartedAt: &started,
				},
				{
					ID:        "w-bg-1",
					Kind:      "background",
					TurnID:    "t-1",
					Title:     "go test -race ./internal/auth/...",
					State:     "running",
					Phase:     "running",
					Latest:    "PASS ok shioji/internal/auth (24 tests)",
					StartedAt: &started,
				},
			},
			Items: []domain.Item{
				{
					ID:     "u-1",
					TurnID: "t-1",
					Kind:   "user",
					Text:   "把服务端鉴权刷新与并发压测放到本机独立 worktree，前端快照派给 Mac mini，完成后合批汇总。",
					Skills: []domain.SkillReference{{ID: "shioji:team:feature-team", Name: "feature-team"}},
					Status: "sent",
					Final:  true,
					Order:  1,
				},
				{
					ID:     "a-1",
					TurnID: "t-1",
					Kind:   "assistant",
					Text:   "已通过 `orch_devices` 与 `orch_runtimes` 核对本机与已配对设备能力，分派 3 个受管子会话并行执行：",
					Final:  true,
					Order:  2,
				},
				{
					ID:              "del-grp-1",
					TurnID:          "t-1",
					Kind:            "delegation_group",
					Text:            "已委派 3 个受管子会话",
					Status:          "completed",
					Final:           true,
					Order:           3,
					DelegationGroup: &domain.DelegationGroup{Children: children},
				},
				{
					ID:     "del-rep-1",
					TurnID: "t-1",
					Kind:   "delegation_batch_report",
					Text:   "已合批接收 2 个子会话汇报",
					Status: "completed",
					Final:  true,
					Order:  4,
					DelegationReport: &domain.DelegationBatchReport{
						CoalesceWindowMS: 2000,
						Events: []domain.DelegationReportEntry{
							{
								ChildSessionID: "ses-c1",
								DeviceID:       "mac-studio",
								Title:          "实现 JWT 刷新与中间件鉴权",
								Branch:         "shioji/wt-auth-c1",
								State:          "completed",
								Summary:        "24 个单测与竞态测试全部通过 (+184 -32)",
							},
							{
								ChildSessionID: "ses-c3",
								DeviceID:       "mac-studio",
								Title:          "高并发刷新压测回归",
								Branch:         "shioji/wt-bench-c3",
								State:          "circuit_broken",
								Summary:        "连续失败 3 次已自动熔断，保留现场日志",
							},
						},
					},
				},
			},
		}
		m.Details["ses-c1"] = domain.SessionDetail{
			Session:       child1,
			HistoryLoaded: true,
			Items: []domain.Item{
				{ID: "cu-1", TurnID: "ct-1", Kind: "user", Text: "在独立 worktree 中实现 RefreshToken 轮换与中间件鉴权，补全单测并回报摘要。", Status: "sent", Final: true, Order: 1},
				{ID: "ca-1", TurnID: "ct-1", Kind: "assistant", Text: "已在 `internal/auth/middleware.go` 和 `internal/auth/refresh.go` 完成轮换窗口与幂等锁实现，`go test -race ./internal/auth/...` 全部 24 项通过，已通过 `orch_report` 汇报给父会话。", Final: true, Order: 2},
			},
		}
		return m
	}

	// 1 & 2: Main Orchestrator Workbench (Light & Dark)
	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		m := baseModel()
		m.Inspectors["ses-parent"] = true
		m.InspectorWidth = 420
		m.InspectorLayout = app.InspectorLayout{
			Groups: []app.InspectorGroup{
				{Views: []string{"changes", "agents", "files"}, Selected: "agents"},
				{Views: []string{"tasks", "background"}, Selected: "background"},
			},
		}
		m.InspectorSplitHeight = 160
		c := app.NewController("")
		tester := n.NewTester(New(m, c, "").View, 1280, 860)
		tester.SetScale(scale)
		tester.SetDark(dark)
		tester.Advance(time.Second)
		saveAcceptancePNG(t, filepath.Join(outDir, "mac-01-workbench-"+theme+".png"), tester.Image())
	}

	// 3 & 4: Delegated Child Session View with "← 返回父会话" + "提升独立" bar (Light & Dark)
	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		m := baseModel()
		m.SessionID = "ses-c1"
		m.Inspectors["ses-c1"] = false
		c := app.NewController("")
		tester := n.NewTester(New(m, c, "").View, 1280, 820)
		tester.SetScale(scale)
		tester.SetDark(dark)
		tester.Advance(time.Second)
		saveAcceptancePNG(t, filepath.Join(outDir, "mac-02-child-back-bar-"+theme+".png"), tester.Image())
	}

	// 5 & 6: Composer "/" Skill Popup with special "团队" badge (Light & Dark)
	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		m := baseModel()
		m.Inspectors["ses-parent"] = false
		c := app.NewController("")
		v := New(m, c, "")
		tester := n.NewTester(v.View, 1280, 820)
		tester.SetScale(scale)
		tester.SetDark(dark)
		v.Sync()
		tester.Advance(time.Second)
		if err := tester.Click("消息输入"); err != nil {
			t.Fatalf("click composer: %v", err)
		}
		tester.Type("/")
		tester.Advance(30 * time.Millisecond)
		dk := m.DraftKey()
		v.fileMention = &fileMention{
			key:          dk,
			context:      v.mentionContext(dk),
			trigger:      '/',
			text:         "/",
			start:        0,
			end:          1,
			commands:     v.slashCommands(dk, 0, ""),
			phase:        mentionShowing,
			present:      true,
			skillsLoaded: true,
			selected:     len(v.slashCommands(dk, 0, "")),
		}
		v.fileMention.skillCatalog = []domain.Skill{
			{SkillReference: domain.SkillReference{ID: "shioji:team:feature-team", Name: "feature-team"}, Description: "前后端并行独立 worktree 实现 + 独立只读审查", Team: true},
			{SkillReference: domain.SkillReference{ID: "shioji:team:committee", Name: "committee"}, Description: "双高推理模型评审委员会（严格只读辩论收敛）", Team: true},
			{SkillReference: domain.SkillReference{ID: "shioji:team:advisor", Name: "advisor"}, Description: "召唤不同模型家族的独立顾问给出第二意见", Team: true},
			{SkillReference: domain.SkillReference{ID: "build-check", Name: "build-check"}, Description: "检查项目构建与单测回归"},
		}
		v.fileMention.filterSkills()
		v.Sync()
		tester.Advance(200 * time.Millisecond)
		if !tester.HasText("团队") {
			t.Fatalf("expected slash team skill popup with 团队 badge; fm=%+v draft=%q focused=%v skillsCap=%v", v.fileMention, m.Drafts[dk], tester.Focused("消息输入"), m.RunReadiness().Capabilities.Skills)
		}
		saveAcceptancePNG(t, filepath.Join(outDir, "mac-03-slash-team-badge-"+theme+".png"), tester.Image())
	}

	// 7, 8, 9: In-App Skill Management List (Team badge) & Team Skill Markdown Editor (Light & Dark)
	seedSkillUI := func(v *View, editing bool) {
		u := v.skillManagementFor("local", "claude", "ws-1")
		u.phase = skillLoaded
		u.catalog = domain.SkillInventory{
			Revision: "rev-1",
			Entries: []domain.ManagedSkill{
				{
					SkillReference: domain.SkillReference{ID: "shioji:team:feature-team", Name: "feature-team"},
					Description:    "拆分前后端并行开独立 worktree 实现，完成后拉不同模型家族独立只读审查",
					Scope:          domain.SkillUser,
					Directory:      "Shioji 团队剧本",
					Path:           "~/Library/Application Support/Shioji/worker/team-skills/feature-team/SKILL.md",
					Enabled:        true,
					CanEnable:      true,
					Team:           true,
					Editable:       true,
					BuiltIn:        true,
				},
				{
					SkillReference: domain.SkillReference{ID: "shioji:team:committee", Name: "committee"},
					Description:    "双高推理模型评审委员会：并行根因分析、互相反驳收敛方案（严格只读）",
					Scope:          domain.SkillUser,
					Directory:      "Shioji 团队剧本",
					Path:           "~/Library/Application Support/Shioji/worker/team-skills/committee/SKILL.md",
					Enabled:        false,
					CanEnable:      true,
					Team:           true,
					Editable:       true,
					BuiltIn:        true,
				},
				{
					SkillReference: domain.SkillReference{ID: "shioji:team:my-release", Name: "my-release"},
					Description:    "项目专属发版团队：全量竞态单测 + 安全审计 + 变更日志",
					Scope:          domain.SkillProject,
					Directory:      "项目团队剧本 (.shioji/team-skills)",
					Path:           "/Users/developer/shioji-server/.shioji/team-skills/my-release/SKILL.md",
					Enabled:        true,
					CanEnable:      true,
					Team:           true,
					Editable:       true,
					BuiltIn:        false,
				},
				{
					SkillReference: domain.SkillReference{ID: "build-check", Name: "build-check"},
					Description:    "检查项目构建和回归测试",
					Scope:          domain.SkillProject,
					Directory:      "/Users/developer/shioji-server/.agents/skills",
					Path:           "/Users/developer/shioji-server/.agents/skills/build-check/SKILL.md",
					Enabled:        true,
					CanEnable:      true,
				},
			},
		}
		if editing {
			md := "---\nname: feature-team\ndescription: 拆分前后端并行开发，再拉独立审查员复核 Diff\n---\n\n先调用 orch_devices 与 orch_runtimes 读取可用 Agent Profile：\n\n1. **后端实现（独立 worktree）**：选匹配「后端 / Go」的 Profile 并行实现并补单测。\n2. **前端实现（跨机 Mac mini）**：选匹配「UI / 前端」的 Profile 适配页面与快照。\n3. **独立只读审查（不同模型家族）**：以 read-only 复核 Diff，严禁修改文件。\n4. **收尾**：汇总全部改动与审查意见交由用户确认，绝不擅自合并 main。"
			u.detailID = "shioji:team:feature-team"
			u.document = domain.SkillDocument{ID: u.detailID, Text: md}
			u.editingTeam = true
			u.editName = "feature-team"
			u.editScope = domain.SkillUser
			u.editBody = md
		}
	}
	for _, scene := range []struct {
		name    string
		dark    bool
		editing bool
	}{
		{"mac-04-skill-list-light.png", false, false},
		{"mac-04-skill-list-dark.png", true, false},
		{"mac-05-skill-editor-light.png", false, true},
		{"mac-06-skill-editor-dark.png", true, true},
	} {
		m := baseModel()
		c := app.NewController("")
		v := New(m, c, "")
		seedSkillUI(v, scene.editing)
		u := v.skillManagementFor("local", "claude", "ws-1")
		tester := n.NewTester(func() {
			tTheme := applyAppearance(m.Preferences)
			n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background), s.Padding(24)).Children(func() {
				v.managedSkillsView(tTheme, u)
			})
		}, 960, 760)
		tester.SetScale(scale)
		tester.SetDark(scene.dark)
		tester.Advance(time.Second)
		saveAcceptancePNG(t, filepath.Join(outDir, scene.name), tester.Image())
	}

	// 10 & 11: Run-Configuration Menu showing one-click Agent Profiles + UsageNotes (Light & Dark)
	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		m := baseModel()
		m.SessionID = "" // Home composer allows choosing Agent/Profile
		c := app.NewController("")
		v := New(m, c, "")
		tester := n.NewTester(v.View, 1280, 820)
		tester.SetScale(scale)
		tester.SetDark(dark)
		v.Sync()
		tester.Advance(time.Second)
		_ = tester.Click("运行配置")
		tester.Advance(300 * time.Millisecond)
		_ = tester.Click("Agent")
		tester.Advance(300 * time.Millisecond)
		saveAcceptancePNG(t, filepath.Join(outDir, "mac-07-run-menu-profile-"+theme+".png"), tester.Image())
	}
}
