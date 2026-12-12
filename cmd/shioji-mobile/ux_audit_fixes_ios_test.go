package main

import (
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestFriendlyMobileErrorRedactsAndTranslates(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"timeout", "dial tcp 10.0.0.5:22: i/o timeout", "连接超时"},
		{"deadline", "rpc failed: context deadline exceeded", "连接超时"},
		{"refused", "dial tcp 127.0.0.1:2222: connect: connection refused", "无法连接到设备"},
		{"ssh_auth", "ssh: handshake failed: ssh: unable to authenticate", "SSH 验证失败"},
		{"no_route", "dial tcp 100.64.0.1:22: connect: no route to host", "无法到达目标主机"},
		{"dns", "dial tcp: lookup bad.invalid: no such host", "无法解析主机地址"},
		{"eof", "read tcp: EOF", "连接已断开"},
		{"broken_pipe", "write tcp: broken pipe", "连接已中断"},
		{"permission", "open /root/file: permission denied", "没有操作权限"},
		{"missing_file", "open /tmp/missing: no such file or directory", "找不到对应的文件或目录"},
		{"chinese_preserved", "请填写名称并选择主目录", "请填写名称并选择主目录"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := friendlyMobileError(tc.in)
			if tc.want == "" {
				if got != "" {
					t.Fatalf("got %q, want empty", got)
				}
				return
			}
			if !strings.Contains(got, tc.want) {
				t.Fatalf("friendlyMobileError(%q) = %q, want substring %q", tc.in, got, tc.want)
			}
		})
	}
	// Secrets in unmapped diagnostic strings must still be redacted.
	redacted := friendlyMobileError("调用失败: Authorization: Bearer sk-secret-token-12345")
	if strings.Contains(redacted, "sk-secret-token-12345") {
		t.Fatalf("secret leaked in friendlyMobileError: %q", redacted)
	}
}

func TestMobileToolEditorDirtyAndSecretProtection(t *testing.T) {
	service := domain.ToolService{
		ID:       "svc-1",
		Name:     "docs",
		Editable: true,
		Configuration: &domain.ToolServiceConfiguration{
			Name:      "docs",
			Transport: "command",
			Command:   "npx",
			Enabled:   true,
			Environment: []domain.ToolServiceValue{
				{Name: "API_TOKEN", Retained: true},
			},
		},
	}
	catalog := domain.ToolServiceCatalog{Revision: "rev-1", Services: []domain.ToolService{service}}

	editor := newMobileToolEditor(catalog, &service)
	if editor.dirty() || editor.hasTypedSecrets() {
		t.Fatal("freshly opened MCP editor should not be dirty")
	}

	editor.env[0].replace = true
	editor.env[0].Value = "super-secret"
	if !editor.hasTypedSecrets() || !editor.dirty() {
		t.Fatal("typing a new secret must mark MCP editor dirty and secret-bearing")
	}

	editor.clearSecrets()
	if editor.hasTypedSecrets() {
		t.Fatal("clearSecrets must wipe typed secret values")
	}

	// Read-only services are never dirty so back navigation stays instant.
	ro := service
	ro.Editable = false
	roEditor := newMobileToolEditor(catalog, &ro)
	if roEditor.dirty() {
		t.Fatal("read-only MCP editor should never report dirty")
	}

	// Blank new MCP service is clean until user types something.
	blank := newMobileToolEditor(catalog, nil)
	if blank.dirty() {
		t.Fatal("untouched new MCP editor should not be dirty")
	}
	blank.config.Name = "github"
	if !blank.dirty() {
		t.Fatal("edited new MCP editor must be dirty")
	}
}

func TestAgentMobileSignInMethodsAllowsAPIRotation(t *testing.T) {
	agent := domain.HarnessInfo{
		ID: "codex-api",
		Account: &domain.RuntimeAccount{
			Mode:       "api",
			State:      "authenticated",
			Endpoint:   "https://api.example.com/v1",
			Credential: "configured",
		},
		Installation: &domain.RuntimeInstallation{
			APISetup: true,
		},
	}
	methods := agentMobileSignInMethods(agent, 25)
	if len(methods) != 1 || methods[0] != domain.SignInAPI {
		t.Fatalf("authorized API agent should allow SignInAPI rotation, got %v", methods)
	}
	// Older workers without APISetup support remain read-only.
	if got := agentMobileSignInMethods(agent, 20); len(got) != 0 {
		t.Fatalf("worker minor 20 should not expose SignInAPI, got %v", got)
	}
}

func TestMobileRequestPanelPinsFooterOutsideScroll(t *testing.T) {
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	a.model.Connected = true
	minOne := 1
	requests := []domain.PendingRequest{{
		ID:        "tall-form",
		SessionID: "session",
		Title:     "发布前检查配置",
		Text:      "发布脚本需要确认本次检查项、回滚策略、灰度比例与通知开关。\n影响范围：production-east / gateway",
		Revision:  1,
		Kind:      "form",
		State:     domain.RequestPending,
		Fields: []domain.FormField{
			{ID: "checks", Title: "检查项", Description: "至少选择一项发布前检查", Type: "array", Required: true, MinItems: &minOne, Options: []domain.FormOption{
				{Value: "transport", Label: "连接检查"},
				{Value: "schema", Label: "数据结构校验"},
				{Value: "smoke", Label: "核心路径冒烟"},
			}},
			{ID: "cache", Title: "启用发布缓存", Description: "勾选后将保留构建产物", Type: "boolean", Required: true},
			{ID: "notes", Title: "变更说明", Description: "记录本次发布的核心变更与回滚步骤", Type: "string"},
			{ID: "channel", Title: "通知频道", Description: "发布完成后同步通知目标群组", Type: "string"},
		},
	}}
	pager := mobileRequestPager{}
	var panelRect ui.Rect
	tester := ui.NewTester(func() {
		c := ui.Current()
		c.SetZoom(mobileBaselineZoom)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16)).Children(func() {
			ui.Column().Key("panel-wrap").Style(s.Width(s.Fill)).DrawOver(func(_ *ui.Painter, r ui.Rect) {
				panelRect = r
			}).Children(func() {
				a.renderRequestPanel(nil, "session", "", false, requests, 0, -1, &pager)
			})
		})
	}, 390, 844)
	tester.Advance(time.Second)

	// tester.Find returns window coordinates (scaled by mobileBaselineZoom), while DrawOver receives
	// layout coordinates before zoom.
	panelBottom := (panelRect.Y + panelRect.H) * mobileBaselineZoom
	confirmRect, ok := tester.Find("确认表单")
	if !ok {
		t.Fatalf("confirm button not found; controls=%v", tester.Texts())
	}
	if confirmRect.H < 36 {
		t.Fatalf("confirm button clipped or collapsed: rect=%+v panel=%+v", confirmRect, panelRect)
	}
	if confirmRect.Y+confirmRect.H+panelInset*mobileBaselineZoom > panelBottom+1 {
		t.Fatalf("confirm button overflows request panel bottom: confirm=%+v panelBottom=%v", confirmRect, panelBottom)
	}
	if !tester.HasText("检查项的值不符合要求") {
		t.Fatalf("validation message should remain pinned above actions; texts=%v", tester.Texts())
	}
}

func TestMobileRequestPanelEditsLegacyOtherAnswerOnPhone(t *testing.T) {
	const question = "上游 github.com/egoist/mygo 尚未发布正式 v1.0.0 tag。此次升级希望使用哪个上游版本？"
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	a.model.Connected = true
	requests := []domain.PendingRequest{{
		ID: "question", SessionID: "session", Title: "Antigravity 提问",
		Revision: 1, Kind: "form", State: domain.RequestPending,
		Fields: []domain.FormField{
			{ID: "q1", Title: question, Type: "string", Options: []domain.FormOption{
				{Value: "1", Label: "使用最新 tag"}, {Value: "2", Label: "使用 main"},
			}},
			{ID: "q1_other", Title: "其他答案 · " + question, Type: "string"},
		},
	}}
	pager := mobileRequestPager{}
	tester := ui.NewTester(func() {
		ui.Current().SetZoom(mobileBaselineZoom)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16)).Children(func() {
			a.renderRequestPanel(nil, "session", "", false, requests, 0, -1, &pager)
		})
	}, 390, 844)
	tester.Advance(time.Second)

	if tester.HasText("其他答案 · " + question) {
		t.Error("custom answer label repeated the question")
	}
	option, found := tester.AccessByRole(ui.RoleButton, "使用 main")
	if !found || option.Bounds.W == 0 {
		t.Fatalf("the question's options are missing or clipped: %+v", option)
	}
	field, ok := tester.AccessByRole(ui.RoleTextField, "其他答案")
	if !ok || field.Bounds.W < option.Bounds.W-1 || field.Bounds.H < 32 {
		t.Fatalf("custom answer is not a visible full-width editor: %+v", field)
	}
	tester.ClickAt(ui.Point{X: field.Bounds.X + field.Bounds.W/2, Y: field.Bounds.Y + field.Bounds.H/2})
	tester.Type("使用指定提交")
	field, ok = tester.AccessByRole(ui.RoleTextField, "其他答案")
	if !ok || field.Value != "使用指定提交" {
		t.Fatalf("editor did not retain typed answer: %+v", field)
	}
}

func TestSessionArchiveAlertContent(t *testing.T) {
	active := domain.Session{ID: "s1", Title: "测试断线重连"}
	title, detail, confirm := sessionArchiveAlertContent(active, "Shioji iOS")
	if title != "归档会话？" || confirm != "归档会话" {
		t.Fatalf("unexpected archive alert labels: title=%q confirm=%q", title, confirm)
	}
	if !strings.Contains(detail, "“测试断线重连” · Shioji iOS") || !strings.Contains(detail, "结束其运行环境") {
		t.Fatalf("unexpected archive alert detail: %q", detail)
	}

	archived := domain.Session{ID: "s1", Title: "测试断线重连", Archived: true}
	title, detail, confirm = sessionArchiveAlertContent(archived, "Shioji iOS")
	if title != "恢复会话？" || confirm != "恢复会话" {
		t.Fatalf("unexpected restore alert labels: title=%q confirm=%q", title, confirm)
	}
	if !strings.Contains(detail, "“测试断线重连” · Shioji iOS") || !strings.Contains(detail, "活跃列表") {
		t.Fatalf("unexpected restore alert detail: %q", detail)
	}
}
