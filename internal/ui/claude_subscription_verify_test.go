package ui

import (
	"encoding/json"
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

func TestCaptureClaudeSubscriptionVerifyScreenshots(t *testing.T) {
	outDir := os.Getenv("SHIOJI_CLAUDE_VERIFY_DIR")
	if outDir == "" {
		t.Skip("set SHIOJI_CLAUDE_VERIFY_DIR to capture native acceptance screenshots")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	prevOpen := openAuthorizationURL
	openAuthorizationURL = func(string) error { return nil }
	defer func() { openAuthorizationURL = prevOpen }()

	saveShot := func(name string, ui *n.Tester, cropW float32) {
		t.Helper()
		im := ui.Image()
		var out image.Image = im
		if cropW > 0 {
			maxX := int(cropW * 2)
			if maxX > im.Bounds().Max.X {
				maxX = im.Bounds().Max.X
			}
			out = im.SubImage(image.Rect(0, 0, maxX, im.Bounds().Max.Y))
		}
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, out); err != nil {
			t.Fatal(err)
		}
	}

	claudeInfo := func(state domain.ReadinessState, account *domain.RuntimeAccount, install *domain.RuntimeInstallation) domain.HarnessInfo {
		return domain.HarnessInfo{
			ID:           domain.AgentClaude,
			Name:         "Claude Code",
			Icon:         "claude",
			State:        state,
			ProfileModes: []domain.AgentProfileMode{domain.AgentProfileAccount},
			Account:      account,
			Installation: install,
			Capabilities: domain.HarnessCapabilities{
				SkillManagement:    true,
				ToolServices:       true,
				HookManagement:     true,
				ConversationImport: true,
			},
			Models: []domain.Model{
				{ID: "claude-opus-4-6", Name: "Claude Opus 4.6", Default: true, Efforts: []string{"low", "medium", "high", "max"}, DefaultEffort: "high", Fast: true},
				{ID: "claude-sonnet-4-6", Name: "Claude Sonnet 4.6", Efforts: []string{"low", "medium", "high"}, DefaultEffort: "medium"},
			},
		}
	}

	renderAgentPage := func(info domain.HarnessInfo, dark bool, openLogin bool) (*app.Model, *View, *deviceAgentEditor, *n.Tester) {
		m := deviceUIModel()
		state := m.DeviceStates["local"]
		state.WorkerMinor = protocol.SignInManualCodeMinor
		v := New(m, app.NewController(""), "")
		e := agentEditor([]domain.HarnessInfo{info})
		e.edit(info)
		if openLogin {
			e.draft.login = true
		}
		ui := n.NewTester(func() {
			c := n.Current()
			n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Surface)).Children(func() {
				v.deviceAgentPage(c.Theme(), "local", "Work Mac", state, e, info)
			})
		}, 920, 640)
		ui.SetScale(2)
		ui.SetDark(dark)
		ui.Advance(time.Second)
		return m, v, e, ui
	}

	// 1. Authenticated system Claude Code (Light & Dark) — NoReSignIn hides re-login / copy-command.
	authInfo := claudeInfo(
		domain.RuntimeReady,
		&domain.RuntimeAccount{
			Mode:         "account",
			Label:        "Claude Code",
			Identity:     "user@example.com",
			Subscription: "Claude Max",
			State:        "authenticated",
		},
		&domain.RuntimeInstallation{
			SignInMethods: []domain.SignInMethod{domain.SignInBrowser},
			SignInCommand: []string{"claude", "auth", "login"},
			AutoInstall:   true,
			NoReSignIn:    true,
		},
	)
	_, _, _, uiAuthLight := renderAgentPage(authInfo, false, true)
	saveShot("claude-authenticated-light.png", uiAuthLight, 0)

	_, _, _, uiAuthDark := renderAgentPage(authInfo, true, true)
	saveShot("claude-authenticated-dark.png", uiAuthDark, 0)

	// 2. Authenticated but runtime missing — CanRepairRuntime shows "安装运行环境".
	repairInfo := claudeInfo(
		domain.RuntimeUnavailable,
		&domain.RuntimeAccount{
			Mode:         "account",
			Label:        "Claude Code",
			Identity:     "user@example.com",
			Subscription: "Claude Max",
			State:        "authenticated",
		},
		&domain.RuntimeInstallation{
			Issue:         domain.RuntimeMissing,
			CanRepair:     true,
			SignInMethods: []domain.SignInMethod{domain.SignInBrowser},
			AutoInstall:   true,
			NoReSignIn:    true,
		},
	)
	_, _, _, uiRepair := renderAgentPage(repairInfo, false, false)
	saveShot("claude-repair-light.png", uiRepair, 0)

	// 3. Unauthenticated + AutoInstall (runtime missing) -> "安装并登录" -> Downloading -> Manual code.
	unauthInfo := claudeInfo(
		domain.RuntimeUnavailable,
		&domain.RuntimeAccount{
			Mode:  "account",
			Label: "Claude Code",
			State: "required",
		},
		&domain.RuntimeInstallation{
			Issue:         domain.RuntimeMissing,
			SignInMethods: []domain.SignInMethod{domain.SignInBrowser},
			AutoInstall:   true,
			NoReSignIn:    true,
		},
	)
	mAuto, vAuto, _, uiAuto := renderAgentPage(unauthInfo, false, true)
	saveShot("claude-unauth-autoinstall-light.png", uiAuto, 0)

	feedbackClick(t, uiAuto, "安装并登录")
	job := welcomeJob(t, vAuto.Controller, "runtime.signin.start")
	in := job.Input.(protocol.SignInInput)
	dlRaw, _ := json.Marshal(domain.SignInStatus{
		ID:        in.ID,
		HarnessID: domain.AgentClaude,
		Phase:     domain.SignInStarting,
		Setup:     &domain.RuntimeSetupProgress{Phase: "downloading", Downloaded: 58, Total: 100},
	})
	job.Apply(mAuto, dlRaw, nil)
	uiAuto.Frame()
	uiAuto.Advance(time.Second)
	saveShot("claude-downloading-light.png", uiAuto, 0)

	waitRaw, _ := json.Marshal(domain.SignInStatus{
		ID:        in.ID,
		HarnessID: domain.AgentClaude,
		Phase:     domain.SignInWaiting,
		Challenge: domain.SignInChallenge{
			URL:        "https://claude.ai/oauth/authorize?code_challenge=demo",
			ManualCode: true,
		},
	})
	job.Apply(mAuto, waitRaw, nil)
	uiAuto.Frame()
	uiAuto.Advance(time.Second)
	saveShot("claude-manual-code-light.png", uiAuto, 0)

	// 4. Create isolated Claude Code subscription Profile (missing runtime still selectable via AutoInstall).
	renderProfileCreate := func(dark bool, withDownload bool) *n.Tester {
		m := deviceUIModel()
		state := m.DeviceStates["local"]
		state.WorkerMinor = protocol.SignInManualCodeMinor
		v := New(m, app.NewController(""), "")
		catalog := []domain.HarnessInfo{
			unauthInfo,
			{
				ID:           domain.AgentAnthropic,
				Name:         "Anthropic API",
				Icon:         "claude",
				ProfileModes: []domain.AgentProfileMode{domain.AgentProfileAPI},
				Installation: &domain.RuntimeInstallation{APISetup: true},
			},
		}
		e := agentEditor(catalog)
		p := &deviceProfileEditor{key: "local", device: v.signInDevice("local"), agentChoice: domain.AgentClaude}
		p.selectAgent(unauthInfo)
		p.draft.Name = "Claude 工作账号"
		if withDownload {
			p.info = unauthInfo
			p.info.ID = "claude-work-profile"
			p.info.Name = "Claude 工作账号"
			p.info.Profile = &domain.AgentProfile{
				ID:        "claude-work-profile",
				Name:      "Claude 工作账号",
				HarnessID: domain.AgentClaude,
				Mode:      domain.AgentProfileAccount,
			}
			p.installRequested = true
			if v.agentSignIns == nil {
				v.agentSignIns = map[string]*agentSignInUI{}
			}
			v.agentSignIns[p.device+"/"+p.info.ID] = &agentSignInUI{
				key:    "local",
				device: p.device,
				status: domain.SignInStatus{
					ID:        "op-dl-1",
					HarnessID: p.info.ID,
					Phase:     domain.SignInStarting,
					Setup:     &domain.RuntimeSetupProgress{Phase: "downloading", Downloaded: 64, Total: 100},
				},
			}
		}
		ui := n.NewTester(func() {
			c := n.Current()
			n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Surface)).Children(func() {
				v.deviceProfilePage(c.Theme(), "local", "Work Mac", state, e, p)
			})
		}, 920, 640)
		ui.SetScale(2)
		ui.SetDark(dark)
		ui.Advance(time.Second)
		return ui
	}
	saveShot("claude-profile-create-light.png", renderProfileCreate(false, false), 0)
	saveShot("claude-profile-downloading-dark.png", renderProfileCreate(true, true), 0)

	// 5. Claude Code Subscription Quota Panel (Light, Picker with 订阅 tag, Dark).
	buildQuotaModel := func(now time.Time) *app.Model {
		m := deviceUIModel()
		m.LocalDeviceName = "Work Mac"
		m.DeviceStates = map[string]*app.DeviceState{
			"local": {
				Connected:   true,
				WorkerMinor: protocol.QuotaMinor,
				Readiness: domain.Readiness{Harnesses: []domain.HarnessInfo{
					{
						ID:      domain.AgentClaude,
						Name:    "Claude Code",
						Icon:    "claude",
						State:   domain.RuntimeReady,
						Account: &domain.RuntimeAccount{Mode: "account", State: "authenticated", Subscription: "Claude Max"},
					},
					{
						ID:      "claude-work",
						Name:    "Claude Work",
						Icon:    "claude",
						State:   domain.RuntimeReady,
						Account: &domain.RuntimeAccount{Mode: "account", State: "authenticated", Subscription: "Claude Pro"},
						Profile: &domain.AgentProfile{ID: "claude-work", Name: "Claude Work", HarnessID: domain.AgentClaude, Mode: domain.AgentProfileAccount, Authorized: true},
					},
					{
						ID:      "anth-api",
						Name:    "Anthropic API",
						Icon:    "claude",
						State:   domain.RuntimeReady,
						Profile: &domain.AgentProfile{ID: "anth-api", Name: "Anthropic API", HarnessID: domain.AgentAnthropic, Mode: domain.AgentProfileAPI, Authorized: true},
					},
				}},
			},
		}
		tSys := app.QuotaTarget{ConnectionID: "local", ProfileID: domain.AgentClaude}
		tWork := app.QuotaTarget{ConnectionID: "local", ProfileID: "claude-work"}
		m.ToggleQuotaTarget(tSys)
		m.ToggleQuotaTarget(tWork)
		m.SetQuotaActiveTab("all")

		mins5h := int64(300)
		mins7d := int64(10080)
		rem76 := 76.0
		rem88 := 88.0
		rem32 := 32.0
		rem64 := 64.0
		reset5h := now.Add(2*time.Hour + 45*time.Minute)
		reset7d := now.Add(4*24*time.Hour + 11*time.Hour)
		resetWork5h := now.Add(1*time.Hour + 15*time.Minute)

		m.ReceiveQuotaPush("local", domain.QuotaSnapshot{
			HarnessID: domain.AgentClaude,
			Kind:      domain.QuotaKindClaude,
			Source:    domain.QuotaSourcePush,
			PlanType:  "max",
			Version:   4,
			FetchedAt: now.Add(-10 * time.Second),
			Windows: []domain.QuotaWindow{
				{ID: "primary", WindowMinutes: &mins5h, RemainingPercent: &rem76, ResetAt: &reset5h},
				{ID: "secondary", WindowMinutes: &mins7d, RemainingPercent: &rem88, ResetAt: &reset7d},
			},
		}, now.Add(-10*time.Second))

		m.ApplyQuotaResult(tWork, domain.QuotaKindClaude, protocol.QuotaResult{
			Snapshot: &domain.QuotaSnapshot{
				HarnessID: "claude-work",
				Kind:      domain.QuotaKindClaude,
				Source:    domain.QuotaSourcePoll,
				PlanType:  "pro",
				Version:   1,
				FetchedAt: now.Add(-25 * time.Second),
				Windows: []domain.QuotaWindow{
					{ID: "primary", WindowMinutes: &mins5h, RemainingPercent: &rem32, ResetAt: &resetWork5h},
					{ID: "secondary", WindowMinutes: &mins7d, RemainingPercent: &rem64, ResetAt: &reset7d},
				},
			},
		}, nil, now.Add(-25*time.Second))
		return m
	}

	now := time.Now().UTC()
	const winW, winH = 1040, 680
	const sidebarCropW = 244

	mQuotaLight := buildQuotaModel(now)
	vQuotaLight := New(mQuotaLight, nil, "")
	uiQuotaLight := n.NewTester(vQuotaLight.View, winW, winH)
	uiQuotaLight.SetScale(2)
	uiQuotaLight.SetDark(false)
	uiQuotaLight.Advance(time.Second)
	if err := uiQuotaLight.Click("额度"); err != nil {
		t.Fatal(err)
	}
	uiQuotaLight.Advance(time.Second)
	saveShot("claude-quota-panel-light.png", uiQuotaLight, sidebarCropW)

	if err := uiQuotaLight.Click("Claude Code"); err != nil {
		t.Fatal(err)
	}
	uiQuotaLight.Advance(time.Second)
	saveShot("claude-quota-detail-light.png", uiQuotaLight, sidebarCropW)

	if err := uiQuotaLight.Click("管理展示的 Profile"); err != nil {
		t.Fatal(err)
	}
	uiQuotaLight.Advance(time.Second)
	saveShot("claude-quota-picker-light.png", uiQuotaLight, sidebarCropW)

	mQuotaDark := buildQuotaModel(now)
	vQuotaDark := New(mQuotaDark, nil, "")
	uiQuotaDark := n.NewTester(vQuotaDark.View, winW, winH)
	uiQuotaDark.SetScale(2)
	uiQuotaDark.SetDark(true)
	uiQuotaDark.Advance(time.Second)
	if err := uiQuotaDark.Click("额度"); err != nil {
		t.Fatal(err)
	}
	uiQuotaDark.Advance(time.Second)
	if err := uiQuotaDark.Click("Claude Code"); err != nil {
		t.Fatal(err)
	}
	uiQuotaDark.Advance(time.Second)
	saveShot("claude-quota-panel-dark.png", uiQuotaDark, sidebarCropW)
}
