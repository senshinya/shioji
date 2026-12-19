package ui

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestConversationCardsRenderNewMessageTypesAndComposerChips(t *testing.T) {
	m := layoutModel()
	m.WorkerMinor = protocol.QuestionReplyMinor
	m.Snapshot.DeviceID = "device"
	m.Snapshot.Workspaces[0].DeviceID = m.Snapshot.DeviceID
	m.Readiness.Harnesses = []domain.HarnessInfo{{ID: "codex", State: domain.RuntimeReady, Models: m.Readiness.Models}}

	beforeTok := int64(120_000)
	afterTok := int64(28_000)
	usedTok := int64(64_000)
	limitTok := int64(200_000)

	d := m.Details["s"]
	d.Session.HarnessID = "codex"
	d.Session.ThreadID = "thread"
	d.Session.ContextUsage = &domain.ContextUsage{UsedTokens: &usedTok, LimitTokens: &limitTok}
	m.Snapshot.Sessions[0] = d.Session
	m.PromptSuggestions = map[string]string{"s": "继续运行单元测试"}
	d.Turns = []domain.Turn{
		{
			ID:     "t-fail",
			Status: domain.ExecutionFailed,
			Failure: &domain.TurnFailure{
				Class:           "safety_verification",
				Code:            "AUTH_VERIFY",
				Detail:          "请在浏览器完成账号安全验证",
				VerificationURL: "https://example.com/verify",
			},
		},
	}
	d.Items = []domain.Item{
		{
			ID:     "notice-1",
			TurnID: "t-fail",
			Kind:   "activity",
			Final:  true,
			SystemNotice: &domain.SystemNotice{
				Category:     "compaction",
				Level:        "info",
				Title:        "上下文已压缩",
				Trigger:      "auto",
				BeforeTokens: &beforeTok,
				AfterTokens:  &afterTok,
			},
		},
		{
			ID:           "review-1",
			TurnID:       "t-fail",
			Kind:         "request",
			Presentation: domain.AutomaticApprovalPresentation,
			Final:        true,
			AutoApprovalReview: &domain.AutoApprovalReview{
				Status:        "approved",
				Risk:          "low",
				Action:        "运行 go test",
				Authorization: "workspace",
				Rationale:     "只读测试命令",
			},
		},
		{
			ID:     "plan-1",
			TurnID: "t-fail",
			Kind:   "assistant",
			Final:  true,
			PlanProposal: &domain.PlanProposal{
				Title:  "重构认证流程",
				Status: "pending",
				Steps:  []string{"拆分 token 校验", "补充回归测试"},
				Files:  []string{"internal/auth/verify.go"},
			},
		},
		{
			ID:     "mcp-1",
			TurnID: "t-fail",
			Kind:   "activity",
			Final:  true,
			McpApp: &domain.McpAppSurface{
				Server:      "design",
				Tool:        "preview_board",
				ResourceURI: "https://example.com/board/1",
				Summary:     "可视化设计画板",
			},
		},
	}
	m.Details["s"] = d

	c := app.NewController("")
	tester := n.NewTester(New(m, c, "").View, 980, 900)
	tester.Advance(time.Second)

	for _, want := range []string{
		"上下文已压缩",
		"120.0k → 28.0k tokens",
		"运行 go test",
		"自动放行",
		"重构认证流程",
		"批准并开始执行",
		"preview_board",
		"需要安全验证",
		"前往验证",
		"Tab",
	} {
		if !tester.HasText(want) {
			t.Fatalf("expected conversation UI to render %q", want)
		}
	}

	if err := tester.Click("按 Tab 采纳建议"); err != nil {
		t.Fatalf("clicking prompt suggestion Tab hint failed: %v", err)
	}
	if m.Drafts["session:s"] != "继续运行单元测试" {
		t.Fatalf("expected prompt suggestion click to populate draft, got %q", m.Drafts["session:s"])
	}
}

func TestSafeExternalURLRejectsUnsafeSchemes(t *testing.T) {
	if !safeExternalURL("https://example.com/verify") {
		t.Fatal("expected https URL to be accepted")
	}
	if !safeExternalURL("http://localhost:8080/oauth") {
		t.Fatal("expected http URL to be accepted")
	}
	for _, bad := range []string{"javascript:alert(1)", "file:///etc/passwd", "data:text/html,hi", "https:///no-host", ""} {
		if safeExternalURL(bad) {
			t.Fatalf("safeExternalURL(%q) = true, want false", bad)
		}
	}
}

func TestMCPStartupWarningDisappearsOnRecovery(t *testing.T) {
	m := layoutModel()
	const failed = "MCP · codex_apps 启动失败"
	const ready = "MCP · codex_apps 已就绪"
	item := domain.Item{ID: "mcp", TurnID: "t1", Kind: "activity", Presentation: "context", Final: true,
		Status: "failed", Name: failed, SystemNotice: &domain.SystemNotice{Category: "mcp_startup", Level: "warning", Title: failed}}
	d := m.Details["s"]
	d.Items = append(d.Items, item)
	m.Details["s"] = d
	v := New(m, nil, "")
	tester := n.NewTester(v.View, 980, 700)
	tester.Advance(time.Second)
	if !tester.HasText(failed) {
		t.Fatal("startup warning missing")
	}
	item.Status, item.Name = "completed", ready
	item.SystemNotice = &domain.SystemNotice{Category: "mcp_startup", Level: "info", Title: ready}
	if err := m.ApplyEvent(domain.Event{Sequence: m.Sequence + 1, Type: "item.upsert", SessionID: "s", Item: &item}); err != nil {
		t.Fatal(err)
	}
	v.Sync()
	tester.Advance(time.Second)
	if tester.HasText(failed) || tester.HasText(ready) || !tester.HasText("Aligned reply") {
		t.Fatalf("unexpected transcript after recovery: %v", tester.Texts())
	}
}

func TestSystemNoticeBoundaryVsInlineLayout(t *testing.T) {
	m := layoutModel()
	d := m.Details["s"]
	d.Items = []domain.Item{
		{
			ID: "switch-1", TurnID: "t1", Kind: "system", Presentation: "system_notice", Final: true,
			SystemNotice: &domain.SystemNotice{Category: "harness_switch", Level: "info", Title: "已切换 Agent · Codex → Claude Code", Detail: "上下文已交接"},
		},
		{
			ID: "handoff-1", TurnID: "t1", Kind: "system", Presentation: "system_notice", Final: true,
			SystemNotice: &domain.SystemNotice{Category: "session_migration", Level: "info", Title: "跨设备会话已交接 · Mac Studio · shioji → MacBook Pro · shioji"},
		},
		{
			ID: "hook-ok", TurnID: "t1", Kind: "activity", Final: true,
			SystemNotice: &domain.SystemNotice{Category: "hook", Level: "info", Title: "PreToolUse · 检查通过", Detail: "hook-ok-detail"},
		},
		{
			ID: "mcp-1", TurnID: "t1", Kind: "activity", Final: true,
			SystemNotice: &domain.SystemNotice{Category: "mcp_signin", Level: "info", Title: "github 登录已完成", Detail: "mcp-detail"},
		},
		{
			ID: "warn-1", TurnID: "t1", Kind: "activity", Final: true,
			SystemNotice: &domain.SystemNotice{Category: "config_warning", Level: "warning", Title: "配置项已弃用", Detail: "warn-detail"},
		},
	}
	m.Details["s"] = d

	tester := n.NewTester(New(m, app.NewController(""), "").View, 980, 700)
	tester.Advance(time.Second)

	if tester.HasText("PreToolUse · 检查通过") || tester.HasText("hook-ok-detail") {
		t.Fatal("standalone hook SystemNotice should not render in conversation transcript")
	}
	boundary, ok := tester.Find("上下文已交接")
	if !ok {
		t.Fatal("missing boundary notice detail")
	}
	switchRect, ok := tester.Find("已切换 Agent · Codex → Claude Code")
	if !ok {
		t.Fatal("missing harness switch boundary title")
	}
	handoffRect, ok := tester.Find("跨设备会话已交接 · Mac Studio · shioji → MacBook Pro · shioji")
	if !ok {
		t.Fatal("missing cross-device handoff boundary title")
	}
	switchCenter := switchRect.X + switchRect.W/2
	handoffCenter := handoffRect.X + handoffRect.W/2
	if diff := switchCenter - handoffCenter; diff < -2 || diff > 2 {
		t.Fatalf("expected session_migration boundary to share centered divider alignment with harness_switch: switch=%.1f handoff=%.1f", switchCenter, handoffCenter)
	}
	for _, tc := range []struct {
		title, detail string
	}{
		{"github 登录已完成", "mcp-detail"},
		{"配置项已弃用", "warn-detail"},
	} {
		if !tester.HasText(tc.title) {
			t.Fatalf("missing inline notice title %q", tc.title)
		}
		rect, ok := tester.Find(tc.detail)
		if !ok {
			t.Fatalf("missing inline notice detail %q", tc.detail)
		}
		if rect.X >= boundary.X-40 {
			t.Fatalf("inline notice %q should be left-aligned relative to centered boundary: inline.X=%.1f boundary.X=%.1f", tc.title, rect.X, boundary.X)
		}
	}
}

func TestCaptureSystemNoticeStyles(t *testing.T) {
	outDir := os.Getenv("SHIOJI_SYSTEM_NOTICE_PREVIEW_DIR")
	if outDir == "" {
		t.Skip("set SHIOJI_SYSTEM_NOTICE_PREVIEW_DIR to capture SystemNotice style previews")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	savePNG := func(path string, im *image.RGBA) {
		t.Helper()
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		err = png.Encode(f, im)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
	}

	buildModel := func() *app.Model {
		m := layoutModel()
		m.Snapshot.DeviceID = "local"
		m.ActiveConnection = "local"
		m.Snapshot.Workspaces = []domain.Workspace{{ID: "w", DeviceID: "local", Name: "shioji"}}
		m.Readiness.Harnesses = []domain.HarnessInfo{
			{ID: "codex", Name: "Codex", Icon: "openai", State: domain.RuntimeReady, Models: m.Readiness.Models},
			{ID: "claude", Name: "Claude Code", Icon: "claude", State: domain.RuntimeReady, Models: []domain.Model{{ID: "claude-sonnet-4-5", Default: true}}},
		}
		beforeTok := int64(128_400)
		afterTok := int64(31_200)
		d := m.Details["s"]
		d.Session = domain.Session{
			ID:          "s",
			WorkspaceID: "w",
			Title:       "SystemNotice 样式对比",
			HarnessID:   "claude",
			ThreadID:    "thread-claude-1",
			Status:      domain.ExecutionCompleted,
		}
		m.Snapshot.Sessions = []domain.Session{d.Session}
		d.Turns = []domain.Turn{
			{ID: "t1", Status: domain.ExecutionCompleted},
			{ID: "t2", Status: domain.ExecutionCompleted},
		}
		d.Items = []domain.Item{
			{ID: "u1", TurnID: "t1", Kind: "user", Text: "帮我检查一下 session_runtime.go 的切换边界条件", Status: "sent", Final: true},
			{ID: "a1", TurnID: "t1", Kind: "assistant", Text: "已核对 `openSessionRuntime` 和 `prepareSubmissionLocked`，确认活动轮与待审批状态下都会拦截跨 Agent 切换。", Final: true},
			{
				ID: "n-compact", TurnID: "t1", Kind: "activity", Final: true,
				SystemNotice: &domain.SystemNotice{
					Category:     "compaction",
					Level:        "info",
					Title:        "上下文已自动压缩",
					Trigger:      "auto",
					BeforeTokens: &beforeTok,
					AfterTokens:  &afterTok,
				},
			},
			{
				ID: "n-handoff", TurnID: "t2", Kind: "system", Presentation: "system_notice", Final: true,
				Text: "跨设备会话已交接 · Mac Studio · shioji → MacBook Pro · shioji",
				SystemNotice: &domain.SystemNotice{
					Category: "session_migration",
					Level:    "info",
					Title:    "跨设备会话已交接 · Mac Studio · shioji → MacBook Pro · shioji",
				},
			},
			{
				ID: "n-switch", TurnID: "t2", Kind: "system", Presentation: "system_notice", Final: true,
				Text: "已切换 Agent · Codex → Claude Code",
				SystemNotice: &domain.SystemNotice{
					Category: "harness_switch",
					Level:    "info",
					Title:    "已切换 Agent · Codex → Claude Code",
				},
			},
			{ID: "u2", TurnID: "t2", Kind: "user", Text: "继续用 Claude Code 补上回归测试并跑一遍", Status: "sent", Final: true},
			{
				ID: "n-hook-ok", TurnID: "t2", Kind: "activity", Final: true,
				SystemNotice: &domain.SystemNotice{
					Category: "hook",
					Level:    "info",
					Title:    "PreToolUse · 检查通过",
					Detail:   "工作区写入白名单校验通过",
				},
			},
			{
				ID: "n-hook-err", TurnID: "t2", Kind: "activity", Final: true,
				SystemNotice: &domain.SystemNotice{
					Category: "hook",
					Level:    "error",
					Title:    "PostToolUse · 执行失败",
					Detail:   "golangci-lint 退出码 1：internal/store/store.go:652",
				},
			},
			{
				ID: "n-mcp", TurnID: "t2", Kind: "activity", Final: true,
				SystemNotice: &domain.SystemNotice{
					Category: "mcp_signin",
					Level:    "info",
					Title:    "MCP 服务器 github 登录已完成",
				},
			},
			{
				ID: "n-cfg", TurnID: "t2", Kind: "activity", Final: true,
				SystemNotice: &domain.SystemNotice{
					Category: "config_warning",
					Level:    "warning",
					Title:    "配置文件存在已弃用字段",
					Detail:   "~/.codex/config.toml 中的 sandbox_mode 建议迁移为 approval_policy",
				},
			},
			{
				ID: "n-reroute", TurnID: "t2", Kind: "activity", Final: true,
				SystemNotice: &domain.SystemNotice{
					Category: "model_rerouted",
					Level:    "info",
					Title:    "模型已切换 · gpt-5 → gpt-5-codex",
					Detail:   "服务端自动路由至可用模型",
				},
			},
			{ID: "a2", TurnID: "t2", Kind: "assistant", Text: "回归测试已补齐，`TestWorkerMidSessionHarnessSwitchLifecycle` 与布局测试均通过。", Final: true},
		}
		m.Details["s"] = d
		return m
	}

	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		m := buildModel()
		tester := n.NewTester(New(m, app.NewController(""), "").View, 1080, 920)
		tester.SetScale(2)
		tester.SetDark(dark)
		tester.Advance(time.Second)
		savePNG(filepath.Join(outDir, "system-notice-"+theme+".png"), tester.Image())
	}
}

func TestCaptureConversationUpgradesAcceptance(t *testing.T) {
	outDir := os.Getenv("SHIOJI_CONVERSATION_VERIFY_DIR")
	if outDir == "" {
		t.Skip("set SHIOJI_CONVERSATION_VERIFY_DIR to capture acceptance screenshots and recordings")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	const (
		winW  = 1180
		winH  = 860
		scale = 2
	)

	savePNG := func(path string, im *image.RGBA) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		err = png.Encode(f, im)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
	}

	baseModel := func(title, harnessID string) *app.Model {
		m := layoutModel()
		m.WorkerMinor = protocol.QuestionReplyMinor
		m.Snapshot.DeviceID = "local"
		m.ActiveConnection = "local"
		m.Snapshot.Workspaces = []domain.Workspace{{ID: "w", DeviceID: "local", Name: "shioji"}}
		m.Readiness.Harnesses = []domain.HarnessInfo{
			{ID: "codex", Name: "Codex", Icon: "openai", State: domain.RuntimeReady, Models: m.Readiness.Models},
			{ID: "claude", Name: "Claude Code", Icon: "claude", State: domain.RuntimeReady, Models: []domain.Model{{ID: "claude-sonnet-4-5", Default: true}}},
			{ID: "agy", Name: "Antigravity", Icon: "antigravity", State: domain.RuntimeReady, Models: []domain.Model{{ID: "gemini-2.5-pro", Default: true}}},
		}
		rem := 64.0
		win5h := int64(300)
		resetAt := time.Now().Add(2*time.Hour + 15*time.Minute)
		m.ReceiveQuotaPush("local", domain.QuotaSnapshot{
			HarnessID: harnessID,
			Kind:      domain.QuotaKindCodex,
			Source:    domain.QuotaSourcePush,
			PlanType:  "pro",
			FetchedAt: time.Now(),
			Windows:   []domain.QuotaWindow{{ID: "primary", Label: "5h", WindowMinutes: &win5h, RemainingPercent: &rem, ResetAt: &resetAt}},
		}, time.Now())

		usedTok := int64(82_400)
		limitTok := int64(200_000)
		d := m.Details["s"]
		d.Session = domain.Session{
			ID:           "s",
			WorkspaceID:  "w",
			Title:        title,
			HarnessID:    harnessID,
			ThreadID:     "thread-1",
			Status:       domain.ExecutionCompleted,
			ContextUsage: &domain.ContextUsage{UsedTokens: &usedTok, LimitTokens: &limitTok},
		}
		m.Snapshot.Sessions = []domain.Session{d.Session}
		m.Details["s"] = d
		return m
	}

	// Scene 1: Transcript new cards (SystemNotice, AutoApprovalReview, ProposedPlanCard, McpAppSurface, TurnFailure, Context+Quota+PromptSuggestion)
	buildCardsModel := func() *app.Model {
		m := baseModel("多引擎会话协议升级验收", "codex")
		beforeTok := int64(148_000)
		afterTok := int64(34_200)
		d := m.Details["s"]
		m.PromptSuggestions = map[string]string{"s": "运行全部回归测试并检查覆盖率"}
		d.Turns = []domain.Turn{
			{
				ID:     "t-1",
				Status: domain.ExecutionFailed,
				Failure: &domain.TurnFailure{
					Class:           "safety_verification",
					Code:            "VALIDATION_REQUIRED",
					Detail:          "服务端要求完成一次性浏览器安全验证后继续执行当前会话。",
					VerificationURL: "https://auth.example.com/verify?session=demo",
				},
			},
		}
		d.Items = []domain.Item{
			{
				ID:     "user-1",
				TurnID: "t-1",
				Kind:   "user",
				Text:   "帮我审查认证模块改动、给出分步重构计划，并打开预览画板核对。",
				Status: "sent",
				Final:  true,
			},
			{
				ID:     "notice-1",
				TurnID: "t-1",
				Kind:   "activity",
				Final:  true,
				SystemNotice: &domain.SystemNotice{
					Category:     "compaction",
					Level:        "info",
					Title:        "上下文已自动压缩",
					Trigger:      "auto",
					BeforeTokens: &beforeTok,
					AfterTokens:  &afterTok,
				},
			},
			{
				ID:           "review-1",
				TurnID:       "t-1",
				Kind:         "request",
				Presentation: domain.AutomaticApprovalPresentation,
				Final:        true,
				AutoApprovalReview: &domain.AutoApprovalReview{
					Status:        "approved",
					Risk:          "low",
					Action:        "go test ./internal/auth/...",
					Authorization: "workspace read-only",
					Rationale:     "该命令仅在当前工作区执行只读单元测试，无网络访问及文件写入副作用。",
				},
			},
			{
				ID:     "plan-1",
				TurnID: "t-1",
				Kind:   "assistant",
				Final:  true,
				PlanProposal: &domain.PlanProposal{
					Title:  "认证模块解耦重构计划",
					Status: "pending",
					Steps: []string{
						"抽离 OAuth 回调状态校验至独立 verifier",
						"统一三端 TurnFailure 错误码与验证链接白名单",
						"补齐单元测试并执行端到端验证",
					},
					Files: []string{"internal/auth/verify.go", "internal/harness/codex/usage_limit.go"},
				},
			},
			{
				ID:     "mcp-1",
				TurnID: "t-1",
				Kind:   "activity",
				Final:  true,
				McpApp: &domain.McpAppSurface{
					Server:      "artideck",
					Tool:        "open_design_board",
					ResourceURI: "https://artideck.local/board/auth-flow",
					Summary:     "认证链路架构与错误恢复交互画板（已同步最新字段）",
				},
			},
		}
		m.Details["s"] = d
		return m
	}

	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		m := buildCardsModel()
		c := app.NewController("")
		tester := n.NewTester(New(m, c, "").View, winW, 960)
		tester.SetScale(scale)
		tester.SetDark(dark)
		tester.Advance(time.Second)
		savePNG(filepath.Join(outDir, "cards-"+theme+".png"), tester.Image())
	}

	// Scene 2: Requests panel upgrades (Permissions + SecurityWarning + DecisionReason + BlockedPath + Suggestions + Feedback)
	buildPermRequestModel := func() *app.Model {
		m := baseModel("权限请求与建议策略验收", "claude")
		d := m.Details["s"]
		d.Items = []domain.Item{
			{ID: "u-req", TurnID: "t-req", Kind: "user", Text: "更新依赖并同步本地配置文件", Status: "sent", Final: true},
			{ID: "a-req", TurnID: "t-req", Kind: "assistant", Text: "执行前需要确认以下文件系统与网络权限范围：", Final: true},
		}
		d.Requests = []domain.PendingRequest{
			{
				ID:              "req-perm",
				SessionID:       "s",
				TurnID:          "t-req",
				Kind:            "permissions",
				State:           domain.RequestPending,
				Title:           "请求扩展执行权限",
				Text:            "允许在本轮或当前会话内访问以下目录与网络资源。",
				SecurityWarning: "检测到命令可能修改工作区外的环境变量文件，请确认授权范围。",
				DecisionReason:  "触发规则：写入受保护路径需人工复核",
				BlockedPath:     "/Users/dev/.config/shioji/runtime.json",
				Choices: []domain.RequestChoice{
					{ID: "fs.read:/workspace", Label: "读取 /workspace/**"},
					{ID: "fs.write:/workspace/go.mod", Label: "写入 /workspace/go.mod"},
					{ID: "net.enabled", Label: "允许出站网络访问 (proxy.golang.org)"},
					{ID: "fs.deny:/etc/hosts", Label: "禁止写入 /etc/hosts", Restriction: true},
				},
				Suggestions: []domain.PermissionSuggestion{
					{ID: "sug-1", Label: "始终允许当前工作区 go test"},
					{ID: "sug-2", Label: "仅允许只读模式"},
				},
			},
		}
		m.Details["s"] = d
		return m
	}

	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		m := buildPermRequestModel()
		c := app.NewController("")
		tester := n.NewTester(New(m, c, "").View, winW, winH)
		tester.SetScale(scale)
		tester.SetDark(dark)
		tester.Advance(time.Second)
		savePNG(filepath.Join(outDir, "requests-perms-"+theme+".png"), tester.Image())
	}

	// Scene 3: External URL elicitation request panel
	{
		m := baseModel("MCP 外部授权引导验收", "codex")
		d := m.Details["s"]
		d.Items = []domain.Item{
			{ID: "u-ext", TurnID: "t-ext", Kind: "user", Text: "连接 GitHub MCP 并拉取最新 PR 评审意见", Status: "sent", Final: true},
		}
		d.Requests = []domain.PendingRequest{
			{
				ID:        "req-ext",
				SessionID: "s",
				TurnID:    "t-ext",
				Kind:      "external",
				State:     domain.RequestPending,
				Title:     "需要外部 OAuth 登录",
				Text:      "请在浏览器中完成 github-mcp 服务器的授权登录，完成后会自动继续当前工具调用。",
				URL:       "https://github.com/login/oauth/authorize?client_id=shioji-mcp",
			},
		}
		m.Details["s"] = d
		c := app.NewController("")
		tester := n.NewTester(New(m, c, "").View, winW, 760)
		tester.SetScale(scale)
		tester.Advance(time.Second)
		savePNG(filepath.Join(outDir, "requests-external-light.png"), tester.Image())
	}

	// Scene 4: Async questions upgraded (Header + MultiSelect + Preview + Secret password input)
	buildAsyncQModel := func() *app.Model {
		m := baseModel("异步问题多选 / 预览 / 敏感输入验收", "codex")
		d := m.Details["s"]
		d.Items = []domain.Item{
			{ID: "u-q", TurnID: "t-q", Kind: "user", Text: "配置部署流水线与签名密钥", Status: "sent", Final: true},
			{
				ID:     "ask-q",
				TurnID: "t-q",
				Kind:   "assistant",
				Text:   "在生成发布脚本之前，请先确认以下两项部署参数：",
				Final:  true,
				Questions: []domain.Question{
					{
						ID:          "q-targets",
						Header:      "目标环境（多选）",
						Text:        "需要同步生成哪些发布环境的 CI 配置？",
						MultiSelect: true,
						Custom:      true,
						Options: []domain.Option{
							{Label: "Staging 预发环境", Description: "自动触发集成测试与金丝雀校验", Preview: "env: staging\nreplicas: 2\nhealthcheck: /readyz"},
							{Label: "Production 生产环境", Description: "需人工审批后蓝绿切换", Preview: "env: prod\nstrategy: blue-green"},
						},
					},
					{
						ID:     "q-secret",
						Header: "签名凭据（敏感输入）",
						Text:   "请输入临时发布签名 Token（仅内存提交，不落盘缓存）",
						Secret: true,
					},
				},
			},
		}
		m.Details["s"] = d
		return m
	}

	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		m := buildAsyncQModel()
		c := app.NewController("")
		tester := n.NewTester(New(m, c, "").View, winW, winH)
		tester.SetScale(scale)
		tester.SetDark(dark)
		tester.Advance(time.Second)
		savePNG(filepath.Join(outDir, "async-questions-"+theme+".png"), tester.Image())
	}

	// Scene 5: Commentary + Tool metadata (DurationMS, Cwd, Locations, SearchResults, NonExecutionKind, UserFeedback) + TurnRetryBanner + Work telemetry
	buildToolsModel := func() *app.Model {
		m := baseModel("工具元数据 · 重试状态 · 子 Agent 遥测", "agy")
		m.Preferences.CollapseLatestTools = false
		dur1 := int64(1420)
		dur2 := int64(380)
		toolUses := 7
		totalTok := int64(18_450)
		now := time.Now()
		started := now.Add(-18 * time.Second)
		d := m.Details["s"]
		d.Session.Status = domain.ExecutionRunning
		m.Snapshot.Sessions[0] = d.Session
		d.Turns = []domain.Turn{
			{
				ID:        "t-live",
				Status:    domain.ExecutionRunning,
				StartedAt: &started,
				Retry: &domain.TurnRetry{
					Attempt:     2,
					MaxAttempts: 5,
					DelayMS:     4000,
					Reason:      "529 overloaded · 自动退避中",
				},
			},
		}
		d.Items = []domain.Item{
			{ID: "u-tool", TurnID: "t-live", Kind: "user", Text: "排查移动端请求面板布局与工具位置信息", Status: "sent", Final: true},
			{ID: "c-1", TurnID: "t-live", Kind: "assistant", Phase: "commentary", Text: "先检索 `requests_ios.go` 和 `conversation_cards.go` 的字段映射关系，再确认未执行工具的中性状态展示。", Final: true},
			{
				ID:           "tool-search",
				TurnID:       "t-live",
				Kind:         "tool",
				Presentation: "tool",
				Name:         "代码检索 · AutoApprovalReview",
				Status:       "completed",
				Final:        true,
				DurationMS:   &dur1,
				Cwd:          "/Users/dev/shioji",
				Locations: []domain.ItemLocation{
					{Path: "internal/ui/conversation_cards.go", Line: 251},
					{Path: "cmd/shioji-mobile/conversation_cards_ios.go", Line: 255},
				},
				SearchResults: []domain.SearchResultEntry{
					{Title: "autoApprovalReviewCard", Path: "internal/ui/conversation_cards.go", Line: 251, Snippet: "renders Risk pill, Status badge and collapsible Rationale disclosure"},
					{Title: "mobileAutoApprovalReviewCard", Path: "cmd/shioji-mobile/conversation_cards_ios.go", Line: 255, Snippet: "1:1 mobile card with mobileDisclosureBody animation"},
				},
				UserFeedback: "请优先保留移动端 44pt 触控热区",
			},
			{
				ID:               "tool-declined",
				TurnID:           "t-live",
				Kind:             "tool",
				Presentation:     "tool",
				Name:             "rm -rf build-cache",
				Status:           "declined",
				NonExecutionKind: "declined",
				Final:            true,
				DurationMS:       &dur2,
				Text:             "用户已拒绝此清理命令，改为保留本地缓存继续执行。",
			},
		}
		d.Works = []domain.WorkActivity{
			{
				ID:           "work-agent-1",
				Kind:         "agent",
				TurnID:       "t-live",
				Title:        "核对三端协议字段映射",
				State:        "running",
				Phase:        "analyzing",
				LastToolName: "Grep",
				ToolUses:     &toolUses,
				TotalTokens:  &totalTok,
				Latest:       "已确认 18 个新增字段在 Domain/Store/UI 一致",
				StartedAt:    &started,
			},
		}
		m.Details["s"] = d
		return m
	}

	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		m := buildToolsModel()
		c := app.NewController("")
		tester := n.NewTester(New(m, c, "").View, 1280, winH)
		tester.SetScale(scale)
		tester.SetDark(dark)
		tester.Advance(time.Second)
		_ = tester.Click("2 次工具调用")
		tester.Advance(300 * time.Millisecond)
		_ = tester.Click("代码检索 · AutoApprovalReview")
		tester.Advance(300 * time.Millisecond)
		_ = tester.Click("展开侧栏")
		tester.Advance(300 * time.Millisecond)
		_ = tester.Click("子 Agent")
		tester.Advance(300 * time.Millisecond)
		savePNG(filepath.Join(outDir, "tools-commentary-"+theme+".png"), tester.Image())
	}

	// Recording 1: Interactive AutoApprovalReview disclosure + PromptSuggestion Tab click + Plan revision
	{
		recDir := filepath.Join(outDir, "rec-cards-interaction")
		m := buildCardsModel()
		c := app.NewController("")
		tester := n.NewTester(New(m, c, "").View, winW, 960)
		tester.SetScale(scale)
		tester.Advance(time.Second)

		frame := 0
		recordFrames := func(count int, dt time.Duration) {
			for i := 0; i < count; i++ {
				if dt > 0 {
					tester.Advance(dt)
				} else {
					tester.Frame()
				}
				savePNG(filepath.Join(recDir, fmt.Sprintf("frame_%04d.png", frame)), tester.Image())
				frame++
			}
		}

		// Hold initial settled state (~0.7s at 30fps)
		recordFrames(20, 33*time.Millisecond)
		// Expand AutoApprovalReview rationale (smooth 180ms disclosure)
		if err := tester.Click("展开审查依据"); err != nil {
			t.Fatalf("recording click expand rationale: %v", err)
		}
		recordFrames(18, 33*time.Millisecond)
		// Hold expanded state (~0.6s)
		recordFrames(18, 33*time.Millisecond)
		// Collapse rationale back
		if err := tester.Click("收起审查依据"); err != nil {
			t.Fatalf("recording click collapse rationale: %v", err)
		}
		recordFrames(16, 33*time.Millisecond)
		// Click Tab hint to accept PromptSuggestion into composer
		if err := tester.Click("按 Tab 采纳建议"); err != nil {
			t.Fatalf("recording click prompt suggestion: %v", err)
		}
		recordFrames(22, 33*time.Millisecond)
		// Click "提出修改意见" on ProposedPlanCard
		if err := tester.Click("提出修改意见"); err != nil {
			t.Fatalf("recording click revise plan: %v", err)
		}
		recordFrames(26, 33*time.Millisecond)
	}

	// Recording 2: AsyncQuestion MultiSelect checkboxes + custom answer
	{
		recDir := filepath.Join(outDir, "rec-questions-interaction")
		m := buildAsyncQModel()
		c := app.NewController("")
		tester := n.NewTester(New(m, c, "").View, winW, winH)
		tester.SetScale(scale)
		tester.Advance(time.Second)

		frame := 0
		recordFrames := func(count int, dt time.Duration) {
			for i := 0; i < count; i++ {
				if dt > 0 {
					tester.Advance(dt)
				} else {
					tester.Frame()
				}
				savePNG(filepath.Join(recDir, fmt.Sprintf("frame_%04d.png", frame)), tester.Image())
				frame++
			}
		}

		recordFrames(18, 33*time.Millisecond)
		if err := tester.Click("Staging 预发环境"); err != nil {
			t.Fatalf("recording click first option: %v", err)
		}
		recordFrames(16, 33*time.Millisecond)
		if err := tester.Click("Production 生产环境"); err != nil {
			t.Fatalf("recording click second option: %v", err)
		}
		recordFrames(16, 33*time.Millisecond)
		if err := tester.Click("自定义答案"); err == nil {
			tester.Type("canary-eu")
		}
		recordFrames(30, 33*time.Millisecond)
	}
}

func TestConversationShowsOnlyAuthoritativeHookStops(t *testing.T) {
	const reason = "PreCompact · 项目 Hook：请先保存检查点。"
	for _, tc := range []struct {
		name   string
		status domain.ExecutionState
		stop   bool
	}{
		{"interrupted", domain.ExecutionInterrupted, true},
		{"completed-with-hook-stop", domain.ExecutionCompleted, true},
		{"ordinary-completion", domain.ExecutionCompleted, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := layoutModel()
			d := m.Details["s"]
			d.Session.Status = tc.status
			m.Snapshot.Sessions[0] = d.Session
			turn := domain.Turn{ID: "compact", Status: tc.status, Presentation: "compaction"}
			d.Items = []domain.Item{
				{ID: "context-command:preview", TurnID: turn.ID, Kind: "command", Presentation: "compact", Name: "压缩上下文", Final: true},
				{ID: "legacy-hook", TurnID: turn.ID, Kind: "activity", Name: "Hook · Hook", Final: true,
					SystemNotice: &domain.SystemNotice{Category: "hook", Title: "Hook · Hook"}},
				{ID: "old-verbose-hook", TurnID: turn.ID, Kind: "activity", Name: "SessionStart · 用户 Hook", Final: true,
					SystemNotice: &domain.SystemNotice{Category: "hook", Title: "SessionStart · 用户 Hook"}},
				{ID: "legacy-hook-context", TurnID: turn.ID, Kind: "activity", Presentation: "context", Name: "已补充工作区上下文", Text: "legacy-hook-text", Final: true},
				{ID: "hook-context", TurnID: turn.ID, Kind: "activity", Presentation: "hook-context", Name: "已补充工作区上下文", Text: "hook-text", Final: true},
			}
			d.Session.ContextAction = &domain.ContextAction{OperationID: "preview", TurnID: turn.ID, State: tc.status}
			if tc.stop {
				turn.StopReason = reason
				d.Session.ContextAction.State = domain.ExecutionInterrupted
			} else {
				d.Items = append(d.Items, domain.Item{ID: "compaction-result", TurnID: turn.ID, Kind: "activity",
					Presentation: "compaction", Name: "上下文已压缩", Status: "completed", Final: true})
			}
			d.Turns = []domain.Turn{turn}
			m.Details["s"] = d
			m.Snapshot.Sessions[0] = d.Session

			v := New(m, nil, "")
			tester := n.NewTester(v.View, 1000, 496)
			tester.SetScale(2)
			tester.SetDark(true)
			v.Sync()
			tester.Advance(time.Second)
			if tester.HasText("Hook · Hook") || tester.HasText("SessionStart · 用户 Hook") ||
				tester.HasText("已补充工作区上下文") || tester.HasText("legacy-hook-text") || tester.HasText("hook-text") ||
				tester.HasText(reason) != tc.stop || tester.HasText("已中断") != (tc.status == domain.ExecutionInterrupted) ||
				tester.HasText("上下文已压缩") == tc.stop || tester.HasText("上下文压缩已停止") {
				t.Fatalf("wrong conversation outcome: %v", tester.Texts())
			}
			saveNativeSkillImage(t, tester, "hook-"+tc.name+".png")
			tester.SetDark(false)
			tester.Advance(time.Second)
			saveNativeSkillImage(t, tester, "hook-"+tc.name+"-light.png")
		})
	}
}
