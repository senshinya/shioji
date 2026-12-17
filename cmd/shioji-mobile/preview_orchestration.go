//go:build ios || android

package main

import (
	"strings"
	"time"

	"github.com/egoist/mygo"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func (a *mobileApp) seedOrchestrationPreview() (domain.Workspace, domain.Session, []domain.DelegatedChild) {
	a.previewDeviceName = "Mac Studio"
	m := a.model
	m.Connected = true
	m.WorkerMinor = protocol.OrchestrationMinor
	m.Snapshot.DeviceID = "mac-studio"
	ws := domain.Workspace{
		ID:       "ws-orch",
		DeviceID: "mac-studio",
		Name:     "shioji-server",
		Folders:  []string{"/Users/developer/shioji-server"},
		Revision: 1,
	}
	m.Snapshot.Workspaces = []domain.Workspace{ws}
	m.WorkspaceID = ws.ID
	m.Readiness = domain.Readiness{
		State:       domain.RuntimeReady,
		HarnessID:   "claude",
		Models:      []domain.Model{{ID: "claude-opus-4-6", Name: "Claude Opus 4.6", Default: true}},
		Permissions: []string{"read-only", "default", "auto-approve", "yolo"},
		Capabilities: domain.HarnessCapabilities{
			Steer: true, Interrupt: true, Resume: true, Continue: true, Skills: true, SkillManagement: true,
		},
		Harnesses: []domain.HarnessInfo{
			{
				ID: "claude", Name: "Claude Code", Configured: true, State: domain.RuntimeReady,
				Models:       []domain.Model{{ID: "claude-opus-4-6", Name: "Claude Opus 4.6", Default: true}},
				Permissions:  []string{"read-only", "default", "auto-approve", "yolo"},
				Capabilities: domain.HarnessCapabilities{Steer: true, Interrupt: true, Resume: true, Skills: true, SkillManagement: true},
			},
			{
				ID: "codex", Name: "Codex", Configured: true, State: domain.RuntimeReady,
				Models:       []domain.Model{{ID: "gpt-5.4", Name: "GPT-5.4", Default: true}},
				Permissions:  []string{"read-only", "default", "auto-approve", "yolo"},
				Capabilities: domain.HarnessCapabilities{Steer: true, Interrupt: true, Resume: true, Skills: true, SkillManagement: true},
			},
		},
	}
	now := time.Now().UTC()
	started := now.Add(-96 * time.Second)
	parent := domain.Session{
		ID:                   "ses-orch-parent",
		WorkspaceID:          ws.ID,
		Title:                "重构认证链路并补全 E2E",
		HarnessID:            "claude",
		ThreadID:             "thr-orch-parent",
		OrchestrationEnabled: true,
		Status:               domain.ExecutionCompleted,
		GitBranch:            "main",
		Context:              domain.LaunchContext{DeviceID: "mac-studio", CWD: ws.Folders[0], Branch: "main"},
		Config:               domain.RunConfig{Model: "claude-opus-4-6", Permission: "default"},
	}
	childLocal := domain.Session{
		ID:          "ses-orch-c1",
		WorkspaceID: ws.ID,
		Title:       "实现 JWT 刷新与中间件鉴权",
		HarnessID:   "codex",
		ThreadID:    "thr-orch-c1",
		Status:      domain.ExecutionRunning,
		GitBranch:   "shioji/wt-auth-c1",
		Lineage:     &domain.SessionLineage{ParentSessionID: parent.ID, RootSessionID: parent.ID, Depth: 1},
		Context:     domain.LaunchContext{DeviceID: "mac-studio", CWD: ws.Folders[0] + "-wt-c1", Branch: "shioji/wt-auth-c1"},
		Config:      domain.RunConfig{Model: "gpt-5.4", Permission: "default"},
	}
	m.Snapshot.Sessions = []domain.Session{parent, childLocal}
	m.SessionID = parent.ID

	children := []domain.DelegatedChild{
		{
			ID:                  "ch-mob-2",
			ParentSessionID:     parent.ID,
			RootSessionID:       parent.ID,
			Depth:               1,
			DeviceID:            "mac-mini",
			DeviceName:          "Mac mini · 11ms",
			Remote:              true,
			WorkspaceID:         "shioji-web",
			SessionID:           "ses-orch-c2",
			Title:               "更新前端登录态与 E2E 快照",
			HarnessID:           "antigravity",
			Branch:              "shioji/wt-web-c2",
			Isolation:           domain.IsolationWorktree,
			Permission:          "default",
			State:               domain.DelegatedStateApproval,
			Phase:               "等待你直连 Mac mini 审批 pnpm test:e2e",
			PendingRequestCount: 1,
			StartedAt:           started,
		},
		{
			ID:                  "ch-mob-3",
			ParentSessionID:     parent.ID,
			RootSessionID:       parent.ID,
			Depth:               1,
			DeviceID:            "mac-studio",
			WorkspaceID:         ws.ID,
			SessionID:           "ses-orch-c3",
			Title:               "高并发刷新压测回归",
			HarnessID:           "codex",
			Branch:              "shioji/wt-bench-c3",
			Isolation:           domain.IsolationWorktree,
			Permission:          "default",
			State:               domain.DelegatedStateCircuitBroken,
			Phase:               "已熔断（Circuit 3/3）· 连续构建失败 3 次",
			ConsecutiveFailures: 3,
			CircuitBroken:       true,
			StartedAt:           started.Add(10 * time.Second),
		},
		{
			ID:              "ch-mob-1",
			ParentSessionID: parent.ID,
			RootSessionID:   parent.ID,
			Depth:           1,
			DeviceID:        "mac-studio",
			WorkspaceID:     ws.ID,
			SessionID:       childLocal.ID,
			Title:           "实现 JWT 刷新与中间件鉴权",
			HarnessID:       "codex",
			Branch:          "shioji/wt-auth-c1",
			Isolation:       domain.IsolationWorktree,
			Permission:      "default",
			State:           domain.DelegatedStateCompleted,
			Phase:           "已完成 · 24 项单测与竞态测试全部通过",
			AddedLines:      184,
			DeletedLines:    32,
			StartedAt:       started.Add(20 * time.Second),
		},
	}

	m.Details[childLocal.ID] = domain.SessionDetail{
		Session:       childLocal,
		HistoryLoaded: true,
		Items: []domain.Item{
			{
				ID:     "cu-1",
				TurnID: "ct-1",
				Kind:   "user",
				Text:   "在独立 worktree `shioji/wt-auth-c1` 实现 JWT Refresh Token 轮换与中间件鉴权，补齐并发刷新竞态单测，完成后汇报改动摘要。",
				Status: "sent",
				Final:  true,
				SentAt: &started,
				Order:  1,
			},
			{
				ID:           "ctool-0",
				TurnID:       "ct-1",
				Kind:         "tool",
				Presentation: "file-read",
				Name:         "读取 internal/auth/refresh.go",
				Status:       "completed",
				Final:        true,
				Order:        2,
			},
			{
				ID:           "ctool-1",
				TurnID:       "ct-1",
				Kind:         "tool",
				Presentation: "command",
				Name:         "go test -race ./internal/auth/...",
				Text:         "=== RUN   TestRefreshRotationConcurrent\n--- PASS: TestRefreshRotationConcurrent (0.14s)\n=== RUN   TestMiddlewareRejectsRevokedToken\n--- PASS: TestMiddlewareRejectsRevokedToken (0.02s)\nPASS\nok  \tshioji/internal/auth\t1.84s",
				Status:       "completed",
				Final:        true,
				Order:        3,
			},
			{
				ID:     "ca-1",
				TurnID: "ct-1",
				Kind:   "assistant",
				Text:   "已完成 `internal/auth/refresh.go` 与 `internal/auth/middleware.go` 的轮换鉴权实现，24 项单测与 `-race` 并发用例全部通过。正在执行最终静态检查后向父会话回报。",
				Final:  false,
				Order:  4,
			},
		},
	}
	m.Details[parent.ID] = domain.SessionDetail{
		Session:           parent,
		HistoryLoaded:     true,
		DelegatedChildren: children,
		Works: []domain.WorkActivity{
			{
				ID:        "w-mob-native",
				Kind:      "agent",
				TurnID:    "t-1",
				Title:     "代码库符号索引检索",
				State:     "completed",
				Latest:    "已定位全部 SessionVerifier 调用点并交回主上下文",
				StartedAt: &started,
			},
			{
				ID:        "w-mob-bg",
				Kind:      "background",
				TurnID:    "t-1",
				Title:     "go test -race ./internal/auth/...",
				State:     "running",
				Phase:     "running",
				StartedAt: &started,
			},
		},
		Items: []domain.Item{
			{
				ID:     "mu-1",
				TurnID: "t-1",
				Kind:   "user",
				Text:   "服务端鉴权刷新与并发压测放到独立 worktree，前端快照派给 Mac mini，完成后合批汇总。",
				Skills: []domain.SkillReference{{ID: "shioji:team:feature-team", Name: "feature-team"}},
				Status: "sent",
				Final:  true,
				Order:  1,
			},
			{
				ID:     "ma-1",
				TurnID: "t-1",
				Kind:   "assistant",
				Text:   "已通过内部免审批编排工具分派 3 个受管子会话并行执行；子会话实时状态与操作统一收敛在右上角「会话活动」。",
				Final:  true,
				Order:  2,
			},
		},
	}
	return ws, parent, children
}

func (a *mobileApp) openOrchestrationPreviewBoard(board string) bool {
	if !strings.HasPrefix(board, "orch-") {
		return false
	}
	ws, parent, children := a.seedOrchestrationPreview()
	switch board {
	case "orch-transcript":
		d := a.model.Details[parent.ID]
		d.Items = activityMetricsItems()
		d.Turns = []domain.Turn{{ID: "t", Status: domain.ExecutionCompleted}}
		a.model.Details[parent.ID] = d
		a.model.Preferences.CollapseLatestTools = true
		a.openSession(parent.ID)
	case "orch-activity":
		a.openActivity(a.home, parent.ID)
	case "orch-agents":
		a.openWorkList(a.home, parent.ID, "agent", "子 Agent")
	case "orch-child-local":
		localRunning := children[2]
		localRunning.State = domain.DelegatedStateRunning
		localRunning.Phase = "正在跑 go test -race ./internal/auth/..."
		a.openDelegatedChildDetail(a.home, localRunning)
	case "orch-child-remote":
		a.openDelegatedChildDetail(a.home, children[0])
	case "orch-team-skills-list", "orch-team-skill-editor":
		agent := a.model.Readiness.Harnesses[0]
		skills := &mobileManagedSkills{
			workspace: ws.ID,
			harness:   agent.ID,
			requests:  &mobileSkillRequests{detail: &mobileRequest{}},
			loaded:    true,
			catalog: domain.SkillInventory{
				Revision: "rev-orch",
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
						Description:    "双高推理模型评审委员会（严格只读辩论收敛）",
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
						SkillReference: domain.SkillReference{ID: "build-check", Name: "build-check"},
						Description:    "检查项目构建和回归测试",
						Scope:          domain.SkillProject,
						Directory:      ws.Folders[0] + "/.agents/skills",
						Path:           ws.Folders[0] + "/.agents/skills/build-check/SKILL.md",
						Enabled:        true,
						CanEnable:      true,
					},
				},
			},
		}
		pageTitle := "Skills"
		if board == "orch-team-skill-editor" {
			md := "---\nname: feature-team\ndescription: 拆分前后端并行开发，再拉独立审查员复核 Diff\n---\n\n1. **后端实现（独立 worktree）**：选匹配「后端 / Go」的 Profile 并行实现并补单测。\n2. **前端实现（跨机 Mac mini）**：选匹配「UI / 前端」的 Profile 适配页面与快照。\n3. **独立只读审查（不同模型家族）**：以 read-only 复核 Diff，严禁修改文件。"
			skills.detail = "shioji:team:feature-team"
			skills.document = domain.SkillDocument{ID: skills.detail, Text: md}
			skills.standaloneDetail = true
			skills.editingTeam = true
			skills.editDraft = md
			pageTitle = "feature-team"
		}
		var w *mygo.Window
		w = a.page(pageTitle, func() {
			skills.scope = skills.currentScope(a, agent)
			skills.view(a, w, agent, a.model.Readiness.Harnesses, false)
		})
		if board == "orch-team-skill-editor" {
			mygo.SetBarItems(w, mygo.BarItem{Title: "取消", OnClick: func() {
				skills.editingTeam = false
				a.bump(a.signals().skillsRev)
			}})
		}
		a.pushNative(a.home, w)
	case "orch-pad-inspector":
		a.openSession(parent.ID)
		if a.wide {
			a.openPadInspector(padInspectorAgents)
		} else {
			a.openWorkList(a.home, parent.ID, "agent", "子 Agent")
		}
	default:
		return false
	}
	return true
}

func (a *mobileApp) conversationHost() *mygo.Window {
	if a.wide && a.detail != nil {
		return a.detail
	}
	if a.chat != nil {
		return a.chat
	}
	return a.home
}

// activityMetricsItems places same-level headings next to each other in the
// native transcript so the list's own spacing participates in visual checks.
func activityMetricsItems() []domain.Item {
	items := []domain.Item{
		{ID: "u", Kind: "user", Text: "审查体服转派修复与状态机兼容性。", Status: "sent"},
		{ID: "a", Kind: "tool", Presentation: "command", Name: "git status", Text: "working tree clean", Status: "completed"},
		{ID: "b", Kind: "tool", Presentation: "command", Name: "go test ./...", Text: "FAIL", Status: "failed"},
		{ID: "report", Kind: "delegation_batch_report", DelegationReport: &domain.DelegationBatchReport{Events: []domain.DelegationReportEntry{{ChildSessionID: "ses-orch-c1", Title: "审查体服转派修复与状态机兼容性", State: domain.DelegatedStateCompleted}}}},
		{ID: "c", Kind: "tool", Presentation: "command", Name: "git diff", Status: "completed"},
		{ID: "req", Kind: "request", Presentation: "approval", Name: "执行命令", Text: "执行命令", Status: "resolved"},
		{ID: "failed", Kind: "delegation_batch_report", DelegationReport: &domain.DelegationBatchReport{Events: []domain.DelegationReportEntry{{ChildSessionID: "ses-orch-c2", Title: "检查 HTTP 重试", State: domain.DelegatedStateFailed}}}},
		{ID: "reply", Kind: "assistant", Text: "状态机兼容性检查通过。HTTP 重试测试失败，需检查超时配置。"},
	}
	for i := range items {
		items[i].TurnID = "t"
		items[i].Order = int64(i + 1)
		items[i].Final = true
	}
	return items
}
