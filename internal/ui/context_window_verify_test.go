package ui

import (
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

func TestContextWindowNativeUIVerification(t *testing.T) {
	outDir := os.Getenv("SHIOJI_CONTEXT_WINDOW_VERIFY_DIR")
	if outDir != "" {
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	saveShot := func(name string, ui *n.Tester) {
		t.Helper()
		if outDir == "" {
			return
		}
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, ui.Image()); err != nil {
			t.Fatal(err)
		}
	}

	claudeProfile := domain.HarnessInfo{
		ID:         "anthropic-gw-1",
		Name:       "Anthropic 网关 (1M)",
		Icon:       "claude",
		Configured: true,
		State:      domain.RuntimeReady,
		Profile: &domain.AgentProfile{
			ID:         "anthropic-gw-1",
			Name:       "Anthropic 网关 (1M)",
			HarnessID:  domain.AgentAnthropic,
			Mode:       domain.AgentProfileAPI,
			Authorized: true,
		},
		Models: []domain.Model{
			{
				ID:            "gemini-4-neon",
				Name:          "gemini-4-neon",
				Default:       true,
				Efforts:       []string{"low", "medium", "high"},
				ContextWindow: 1_048_576,
			},
		},
		Account: &domain.RuntimeAccount{
			Mode:     "api",
			State:    "authenticated",
			Label:    "Anthropic API",
			Identity: "https://gateway.example.internal/anthropic",
		},
		Installation: &domain.RuntimeInstallation{
			Executable:   "/Users/dev/.local/bin/claude",
			Configurable: true,
		},
	}

	codexProfile := domain.HarnessInfo{
		ID:         "codex-gw-1",
		Name:       "Codex 自定义网关",
		Icon:       "openai",
		Configured: true,
		State:      domain.RuntimeReady,
		Profile: &domain.AgentProfile{
			ID:         "codex-gw-1",
			Name:       "Codex 自定义网关",
			HarnessID:  domain.AgentResponses,
			Mode:       domain.AgentProfileAPI,
			Authorized: true,
		},
		Models: []domain.Model{
			{
				ID:            "gemini-4-neon",
				Name:          "gemini-4-neon",
				Default:       true,
				Efforts:       []string{"low", "medium", "high"},
				ContextWindow: 1_048_576,
			},
			{
				ID:            "deepseek-r1",
				Name:          "deepseek-r1",
				Efforts:       []string{"medium", "high"},
				ContextWindow: 128_000,
			},
			{
				ID:            "qwen-coder",
				Name:          "qwen-coder",
				ContextWindow: 0,
			},
		},
		ContextWindowOverrides: map[string]int64{
			"deepseek-r1": 128_000,
		},
		Account: &domain.RuntimeAccount{
			Mode:     "api",
			State:    "authenticated",
			Label:    "OpenAI Responses",
			Identity: "https://gateway.example.internal/v1",
		},
		Installation: &domain.RuntimeInstallation{
			Executable:   "/Applications/Codex.app/Contents/Resources/codex",
			Configurable: true,
		},
	}

	renderAgentModels := func(info domain.HarnessInfo, selectedModel string, dark bool, configure func(*deviceAgentEditor, *n.Tester)) *n.Tester {
		m := deviceUIModel()
		state := m.DeviceStates["local"]
		state.WorkerMinor = protocol.Minor
		state.Readiness.Harnesses = []domain.HarnessInfo{claudeProfile, codexProfile}
		v := New(m, app.NewController(""), "")
		e := agentEditor(state.Readiness.Harnesses)
		e.edit(info)
		e.tab = "模型"
		if selectedModel != "" {
			e.effortModel = selectedModel
		}
		ui := n.NewTester(func() {
			c := n.Current()
			n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Surface)).Children(func() {
				v.deviceAgentPage(c.Theme(), "local", "本机 Mac", state, e, info)
			})
		}, 920, 680)
		ui.SetScale(2)
		ui.SetDark(dark)
		ui.Advance(time.Second)
		if configure != nil {
			configure(e, ui)
			ui.Advance(300 * time.Millisecond)
		}
		return ui
	}

	// 1. Claude Code (Anthropic API): auto-detected 1.05M in light and dark modes.
	claudeLight := renderAgentModels(claudeProfile, "gemini-4-neon", false, nil)
	if !claudeLight.HasText("1.05M") || !claudeLight.HasText("上下文窗口") || !claudeLight.HasText("自动 · 网关 1.05M") {
		t.Fatalf("Claude auto-detected context window UI incomplete: %v", claudeLight.Texts())
	}
	saveShot("claude-auto-light.png", claudeLight)

	claudeDark := renderAgentModels(claudeProfile, "gemini-4-neon", true, nil)
	saveShot("claude-auto-dark.png", claudeDark)

	// 2. Codex (Responses API): multi-model profile with independent per-model override (128K manual on deepseek-r1).
	codexLight := renderAgentModels(codexProfile, "deepseek-r1", false, nil)
	if !codexLight.HasText("1.05M") || !codexLight.HasText("128K") || !codexLight.HasText("手工配置 · 128K") || !codexLight.HasText("恢复自动") {
		t.Fatalf("Codex multi-model override UI incomplete: %v", codexLight.Texts())
	}
	saveShot("codex-multi-manual-light.png", codexLight)

	codexDark := renderAgentModels(codexProfile, "deepseek-r1", true, nil)
	saveShot("codex-multi-manual-dark.png", codexDark)

	// 3. Validation error guard: out-of-range value (8192) rejected with inline error.
	validationLight := renderAgentModels(codexProfile, "qwen-coder", false, func(e *deviceAgentEditor, ui *n.Tester) {
		if e.contextWindowDrafts["qwen-coder"] == nil {
			t.Fatal("missing context window draft for qwen-coder")
		}
		if err := ui.Click("上下文窗口"); err != nil {
			t.Fatalf("focus context window input: %v", err)
		}
		ui.Type("8192")
		ui.Frame()
		if err := ui.Click("保存上下文窗口"); err != nil {
			t.Fatalf("click save context window: %v", err)
		}
	})
	if !validationLight.HasText("上下文窗口需在 32,000 至 2,000,000 之间") {
		t.Fatalf("expected range validation error, got texts: %v", validationLight.Texts())
	}
	saveShot("context-window-validation-light.png", validationLight)

	// 4. Quick preset selection on an undeclared model (1M preset fills draft and shows discard).
	presetDark := renderAgentModels(codexProfile, "qwen-coder", true, func(e *deviceAgentEditor, ui *n.Tester) {
		if err := ui.Click("设为 1M"); err != nil {
			t.Fatalf("click 1M preset: %v", err)
		}
	})
	if !presetDark.HasText("撤销") {
		t.Fatalf("expected discard action after selecting 1M preset, got texts: %v", presetDark.Texts())
	}
	saveShot("context-window-preset-dark.png", presetDark)

	// 5. Create custom API profile with fetched models popover displaying detected context windows.
	renderCreatePopover := func(dark bool) *n.Tester {
		m := deviceUIModel()
		state := m.DeviceStates["local"]
		state.WorkerMinor = protocol.Minor
		catalog := []domain.HarnessInfo{
			{
				ID:           domain.AgentAnthropic,
				Name:         "Anthropic API",
				Icon:         "claude",
				ProfileModes: []domain.AgentProfileMode{domain.AgentProfileAPI},
				Installation: &domain.RuntimeInstallation{APISetup: true},
			},
			{
				ID:           domain.AgentResponses,
				Name:         "OpenAI Responses",
				Icon:         "openai",
				ProfileModes: []domain.AgentProfileMode{domain.AgentProfileAPI},
				Installation: &domain.RuntimeInstallation{APISetup: true},
			},
		}
		state.Readiness.Harnesses = catalog
		v := New(m, app.NewController(""), "")
		e := agentEditor(catalog)
		p := &deviceProfileEditor{
			key:         "local",
			device:      v.signInDevice("local"),
			agentChoice: customProfileChoice,
			draft: domain.AgentProfile{
				Name:      "内部统一网关",
				HarnessID: domain.AgentResponses,
				Mode:      domain.AgentProfileAPI,
			},
			auth: runtimeOptionDraft{
				apiEndpoint:   "https://gateway.example.internal/v1",
				apiCredential: "sk-preview-masked",
				apiModel:      "gemini-4-neon",
			},
			modelEndpoint:   "https://gateway.example.internal/v1",
			modelCredential: "sk-preview-masked",
			models: []domain.Model{
				{ID: "gemini-4-neon", Name: "gemini-4-neon", Default: true, ContextWindow: 1_048_576},
				{ID: "claude-opus-4-6", Name: "claude-opus-4-6", ContextWindow: 200_000},
				{ID: "deepseek-r1", Name: "deepseek-r1", ContextWindow: 128_000},
				{ID: "qwen-coder", Name: "qwen-coder", ContextWindow: 0},
			},
		}
		ui := n.NewTester(func() {
			c := n.Current()
			n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Surface)).Children(func() {
				v.deviceProfilePage(c.Theme(), "local", "本机 Mac", state, e, p)
			})
		}, 920, 640)
		ui.SetScale(2)
		ui.SetDark(dark)
		v.Sync()
		v.menuOpenSignal("profile-api-models:local").Set(true)
		ui.Advance(time.Second)
		return ui
	}

	createLight := renderCreatePopover(false)
	if !createLight.HasText("1.05M") || !createLight.HasText("200K") || !createLight.HasText("128K") {
		t.Fatalf("expected detected context window labels in fetched models popover: %v", createLight.Texts())
	}
	saveShot("create-profile-models-light.png", createLight)

	createDark := renderCreatePopover(true)
	saveShot("create-profile-models-dark.png", createDark)
}
