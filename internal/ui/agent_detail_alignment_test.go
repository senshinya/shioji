package ui

import (
	"fmt"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestAgentDetailPagesAlignmentForCodexAndAntigravity(t *testing.T) {
	reset := time.Date(2026, 11, 30, 17, 27, 0, 0, time.Local)
	codex := domain.HarnessInfo{
		ID: "codex", Name: "Codex", Icon: "openai", Configured: true, State: domain.RuntimeReady,
		Capabilities: domain.HarnessCapabilities{SkillManagement: true, ToolServices: true, HookManagement: true},
		Models: []domain.Model{
			{ID: "gpt-5.4", Name: "GPT-5.4", Default: true},
			{ID: "gpt-5.4-mini", Name: "GPT-5.4 mini"},
		},
		Account: &domain.RuntimeAccount{Mode: "account", State: "authenticated", Label: "ChatGPT", Identity: "developer@example.com", Subscription: "Pro"},
		Installation: &domain.RuntimeInstallation{
			Executable:    "/Applications/Codex.app/Contents/Resources/codex",
			Configurable:  true,
			SignInMethods: []domain.SignInMethod{domain.SignInBrowser, domain.SignInDeviceCode},
			OptionsSupported: domain.RuntimeOptionSupport{
				Arguments: true, Directory: true, Environment: true, Instructions: true, TitleModel: true,
			},
			Options: domain.RuntimeOptions{
				Environment: []domain.EnvironmentVariable{{Name: "OPENAI_ORG", Value: "team"}, {Name: "RUST_LOG", Value: "info"}},
			},
		},
	}
	antigravity := domain.HarnessInfo{
		ID: "antigravity", Name: "Antigravity", Icon: "antigravity", Configured: true, State: domain.RuntimeReady,
		Capabilities: domain.HarnessCapabilities{SkillManagement: true, ToolServices: true, HookManagement: true},
		Models: []domain.Model{
			{ID: "gemini-3-pro", Name: "Gemini 3 Pro", Default: true},
			{ID: "claude-sonnet", Name: "Claude Sonnet"},
		},
		Account: &domain.RuntimeAccount{
			Mode: "account", State: "authenticated", Label: "Antigravity", Subscription: "Google AI Pro",
			QuotaWindows: []domain.RuntimeQuotaWindow{
				{Group: "Gemini Models", DurationSeconds: 604800, UsedPercent: 1, ResetsAt: &reset},
			},
		},
		Installation: &domain.RuntimeInstallation{
			Executable:    "/opt/homebrew/bin/agy",
			Configurable:  true,
			SignInMethods: []domain.SignInMethod{domain.SignInBrowser},
		},
	}

	for _, tc := range []struct {
		name string
		info domain.HarnessInfo
		dark bool
	}{
		{"codex-light", codex, false},
		{"codex-dark", codex, true},
		{"antigravity-light", antigravity, false},
		{"antigravity-dark", antigravity, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := deviceUIModel()
			state := m.DeviceStates["local"]
			state.WorkerMinor = protocol.SignInManualCodeMinor
			state.Readiness.Harnesses = []domain.HarnessInfo{codex, antigravity}
			v := New(m, app.NewController(""), "")
			e := agentEditor(state.Readiness.Harnesses)
			e.edit(tc.info)
			e.draft.login = true
			ui := n.NewTester(func() {
				c := n.Current()
				n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Surface)).Children(func() {
					v.deviceAgentPage(c.Theme(), "local", "本机", state, e, tc.info)
				})
			}, 950, 670)
			ui.SetDark(tc.dark)
			ui.Advance(time.Second)

			// 1. Header optical alignment between 20px title and 12px status.
			title, okTitle := ui.Find(tc.info.Name)
			status, okStatus := ui.Find("已就绪")
			if !okTitle || !okStatus {
				t.Fatalf("missing header title or status: title=%v status=%v", okTitle, okStatus)
			}
			// Status sits near the vertical center of the 20px title rather than bottom baseline.
			if math.Abs(float64((status.Y+status.H/2)-(title.Y+title.H/2))) > 4 {
				t.Fatalf("header status not optically centered with title: title=%+v status=%+v", title, status)
			}

			// 2. General tab reading edges.
			accountLabel, okAcc := ui.Find("账号")
			execLabel, okExec := ui.Find("可执行文件")
			execField, okField := ui.Find(tc.info.Name + " 可执行文件")
			if !okAcc || !okExec || !okField {
				t.Fatalf("missing general rows: %v", ui.Texts())
			}
			if math.Abs(float64(accountLabel.X-execLabel.X)) > 1 {
				t.Fatalf("general row left edges differ: account=%+v exec=%+v", accountLabel, execLabel)
			}
			if math.Abs(float64(950-configurationInset-execField.X-execField.W)) > 1 {
				t.Fatalf("executable field right edge drifted: field=%+v", execField)
			}

			if tc.info.ID == "antigravity" {
				// Single-method label aligns with the 8 DIP text inset of adjacent controls.
				methodText, ok := ui.Find("浏览器授权")
				if !ok {
					t.Fatal("missing single-method label")
				}
				if math.Abs(float64(methodText.X-(execField.X+configurationFieldInset))) > 1 {
					t.Fatalf("single-method text edge %v differs from control text edge %v", methodText.X, execField.X+configurationFieldInset)
				}
				if !ui.HasText("Google AI Pro") {
					t.Fatalf("missing Antigravity subscription tier: %v", ui.Texts())
				}
				if ui.HasText("额度") {
					t.Fatalf("Antigravity agent page should not show quota row: %v", ui.Texts())
				}
			}
			auditCapture(t, ui, fmt.Sprintf("agent-%s-general", tc.name))

			// 3. Models tab alignment.
			if err := ui.Click("模型"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			auditCapture(t, ui, fmt.Sprintf("agent-%s-models", tc.name))

			// 4. Advanced tab alignment (Codex).
			if tc.info.ID == "codex" {
				if err := ui.Click("高级"); err != nil {
					t.Fatal(err)
				}
				ui.Advance(time.Second)
				argsLabel, ok := ui.Find("启动参数")
				if !ok {
					t.Fatal("missing advanced arguments row")
				}
				if math.Abs(float64(argsLabel.Y-accountLabel.Y)) > 1 {
					t.Fatalf("advanced first row Y %v differs from general first row Y %v", argsLabel.Y, accountLabel.Y)
				}
				envLabel, okEnv := ui.Find("环境变量")
				addEnv, okAdd := ui.Find("添加变量")
				if !okEnv || !okAdd {
					t.Fatal("missing environment row")
				}
				if math.Abs(float64(envLabel.Y-addEnv.Y)) > 8 {
					t.Fatalf("environment label drifted from top row: env=%+v add=%+v", envLabel, addEnv)
				}
				auditCapture(t, ui, fmt.Sprintf("agent-%s-advanced", tc.name))
			}
		})
	}
}

func TestAgentDetailAndProfileAlignmentForClaudeCode(t *testing.T) {
	prevOpen := openAuthorizationURL
	openAuthorizationURL = func(string) error { return nil }
	defer func() { openAuthorizationURL = prevOpen }()

	claudeAuth := domain.HarnessInfo{
		ID:           domain.AgentClaude,
		Name:         "Claude Code",
		Icon:         "claude",
		Configured:   true,
		State:        domain.RuntimeReady,
		ProfileModes: []domain.AgentProfileMode{domain.AgentProfileAccount},
		Account: &domain.RuntimeAccount{
			Mode: "account", State: "authenticated", Label: "Claude Code",
			Identity: "user@example.com", Subscription: "Claude Max",
		},
		Installation: &domain.RuntimeInstallation{
			Executable:    "/opt/homebrew/bin/claude",
			Configurable:  true,
			AutoInstall:   true,
			NoReSignIn:    true,
			SignInMethods: []domain.SignInMethod{domain.SignInBrowser},
		},
	}

	renderAgent := func(info domain.HarnessInfo, openLogin bool) (*app.Model, *View, *n.Tester) {
		m := deviceUIModel()
		state := m.DeviceStates["local"]
		state.WorkerMinor = protocol.SignInManualCodeMinor
		state.Readiness.Harnesses = []domain.HarnessInfo{info}
		v := New(m, app.NewController(""), "")
		e := agentEditor(state.Readiness.Harnesses)
		e.edit(info)
		if openLogin {
			e.draft.login = true
		}
		ui := n.NewTester(func() {
			c := n.Current()
			n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Surface)).Children(func() {
				v.deviceAgentPage(c.Theme(), "local", "本机", state, e, info)
			})
		}, 950, 670)
		v.Sync()
		ui.Advance(time.Second)
		return m, v, ui
	}

	// 1. Authenticated Claude Code (NoReSignIn): identity text aligns with 8 DIP reading edge.
	_, _, uiAuth := renderAgent(claudeAuth, true)
	execField, okField := uiAuth.Find("Claude Code 可执行文件")
	identityText, okID := uiAuth.Find("u…@example.com")
	if !okField || !okID {
		t.Fatalf("missing auth elements: field=%v id=%v texts=%v", okField, okID, uiAuth.Texts())
	}
	if math.Abs(float64(identityText.X-(execField.X+configurationFieldInset))) > 1 {
		t.Fatalf("authenticated identity edge %v differs from control text edge %v", identityText.X, execField.X+configurationFieldInset)
	}

	// 2. Repair-runtime Claude Code: identity text also aligns with 8 DIP reading edge.
	claudeRepair := claudeAuth
	claudeRepair.State = domain.RuntimeUnavailable
	repairInst := *claudeAuth.Installation
	repairInst.Issue = domain.RuntimeMissing
	repairInst.CanRepair = true
	claudeRepair.Installation = &repairInst
	_, _, uiRepair := renderAgent(claudeRepair, false)
	execRepair, okField := uiRepair.Find("Claude Code 可执行文件")
	idRepair, okID := uiRepair.Find("u…@example.com")
	if !okField || !okID {
		t.Fatalf("missing repair elements: field=%v id=%v", okField, okID)
	}
	if math.Abs(float64(idRepair.X-(execRepair.X+configurationFieldInset))) > 1 {
		t.Fatalf("repair identity edge %v differs from control text edge %v", idRepair.X, execRepair.X+configurationFieldInset)
	}

	// 3. Manual-code waiting state: top gap between action row and manual code field is 8 DIP.
	claudeUnauth := claudeAuth
	claudeUnauth.State = domain.RuntimeUnavailable
	claudeUnauth.Account = &domain.RuntimeAccount{Mode: "account", State: "required", Label: "Claude Code"}
	unauthInst := *claudeAuth.Installation
	unauthInst.Issue = domain.RuntimeMissing
	claudeUnauth.Installation = &unauthInst
	_, vWait, uiWait := renderAgent(claudeUnauth, true)
	vWait.agentSignIns = map[string]*agentSignInUI{
		vWait.signInDevice("local") + "/" + domain.AgentClaude: {
			key: "local", device: vWait.signInDevice("local"),
			status: domain.SignInStatus{
				ID: "op-wait", HarnessID: domain.AgentClaude, Phase: domain.SignInWaiting,
				Challenge: domain.SignInChallenge{URL: "https://claude.ai/oauth/authorize", ManualCode: true},
			},
		},
	}
	vWait.Sync()
	uiWait.Frame()
	uiWait.Advance(time.Second)
	openBtn, okBtn := uiWait.Find("打开授权页")
	codeField, okCode := uiWait.Find("授权码")
	if !okBtn || !okCode {
		t.Fatalf("missing waiting controls: btn=%v code=%v texts=%v", okBtn, okCode, uiWait.Texts())
	}
	// Find("打开授权页") resolves the button's inner text; compute the 28-DIP button bottom edge.
	openBtnBottom := openBtn.Y + openBtn.H/2 + configurationControlHeight/2
	if gap := codeField.Y - openBtnBottom; math.Abs(float64(gap-8)) > 1 {
		t.Fatalf("expected 8 DIP vertical gap above manual code input, got %v (openBtn=%+v codeField=%+v)", gap, openBtn, codeField)
	}

	// 4. Create Profile page: auth hint aligns with 8 DIP text edge, and waiting manual code stays inside 320px right column.
	m := deviceUIModel()
	state := m.DeviceStates["local"]
	state.WorkerMinor = protocol.SignInManualCodeMinor
	v := New(m, app.NewController(""), "")
	e := agentEditor([]domain.HarnessInfo{claudeUnauth})
	p := &deviceProfileEditor{key: "local", device: v.signInDevice("local"), agentChoice: domain.AgentClaude}
	p.selectAgent(claudeUnauth)
	uiProfile := n.NewTester(func() {
		c := n.Current()
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Surface)).Children(func() {
			v.deviceProfilePage(c.Theme(), "local", "本机", state, e, p)
		})
	}, 920, 640)
	v.Sync()
	uiProfile.Advance(time.Second)
	methodVal, okMethod := uiProfile.Find("浏览器授权")
	hintText, okHint := uiProfile.Find("将在浏览器中打开授权页。")
	if !okMethod || !okHint {
		t.Fatalf("missing profile fields: method=%v hint=%v texts=%v", okMethod, okHint, uiProfile.Texts())
	}
	if math.Abs(float64(hintText.X-methodVal.X)) > 1 {
		t.Fatalf("profile auth hint X %v differs from auth method value X %v", hintText.X, methodVal.X)
	}

	// Simulate waiting manual code on profile page and verify right-column alignment.
	p.info = claudeUnauth
	p.info.ID = "claude-work"
	p.info.Name = "Claude 工作"
	p.info.Profile = &domain.AgentProfile{ID: "claude-work", Name: "Claude 工作", HarnessID: domain.AgentClaude, Mode: domain.AgentProfileAccount}
	v.agentSignIns = map[string]*agentSignInUI{
		p.device + "/" + p.info.ID: {
			key: "local", device: p.device,
			status: domain.SignInStatus{
				ID: "op-prof", HarnessID: p.info.ID, Phase: domain.SignInWaiting,
				Challenge: domain.SignInChallenge{URL: "https://claude.ai/oauth/authorize", ManualCode: true},
			},
		},
	}
	v.Sync()
	uiProfile.Frame()
	uiProfile.Advance(time.Second)
	profileCode, okProfCode := uiProfile.Find("授权码")
	statusMsg, okStatusMsg := uiProfile.Find("等待账号授权")
	if !okProfCode || !okStatusMsg {
		t.Fatalf("missing profile waiting elements: code=%v status=%v texts=%v", okProfCode, okStatusMsg, uiProfile.Texts())
	}
	expectedControlLeft := float32(920 - configurationInset - 320)
	if math.Abs(float64(profileCode.X-expectedControlLeft)) > 1 {
		t.Fatalf("profile manual code X %v not aligned with 320px right column %v", profileCode.X, expectedControlLeft)
	}
	lockedMethod, okLocked := uiProfile.Find("浏览器授权")
	if !okLocked {
		t.Fatalf("missing locked auth method value: %v", uiProfile.Texts())
	}
	// Both deviceProfileValue and profile-status use FillWidth().PaddingX(configurationFieldInset),
	// so their outer boxes share expectedControlLeft while their painted glyphs start at +8 DIP.
	if math.Abs(float64(statusMsg.X-lockedMethod.X)) > 1 {
		t.Fatalf("profile waiting status X %v differs from locked field X %v", statusMsg.X, lockedMethod.X)
	}
}
