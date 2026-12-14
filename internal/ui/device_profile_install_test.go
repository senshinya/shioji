package ui

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestProfileInstallOnOwningDevice(t *testing.T) {
	for _, tc := range []struct {
		key, id, name, icon string
		mode                domain.AgentProfileMode
		dark                bool
	}{
		{"air", domain.AgentClaude, "Claude Code", "claude", domain.AgentProfileSystem, false},
		{"local", "codex", "Codex", "openai", domain.AgentProfileSystem, true},
		{"local", "codex", "Codex", "openai", domain.AgentProfileAccount, true},
		{"air", "codex", "Codex", "openai", domain.AgentProfileAPI, false},
	} {
		t.Run(tc.id+"-"+string(tc.mode), func(t *testing.T) {
			m := deviceUIModel()
			state := m.DeviceStates[tc.key]
			state.WorkerMinor = protocol.SystemProfileLifecycleMinor
			state.ConnectionEpoch = ""
			agent := domain.HarnessInfo{ID: tc.id, Name: tc.name, Icon: tc.icon, State: domain.RuntimeUnavailable, ProfileModes: []domain.AgentProfileMode{domain.AgentProfileAccount},
				Installation: &domain.RuntimeInstallation{Issue: domain.RuntimeMissing, AutoInstall: true, SignInMethods: []domain.SignInMethod{domain.SignInBrowser}}}
			if tc.id == "codex" {
				agent.ProfileModes = append(agent.ProfileModes, domain.AgentProfileAPI)
				agent.Installation.APISetup = true
				agent.Installation.SignInMethods = append(agent.Installation.SignInMethods, domain.SignInDeviceCode)
			}
			state.Readiness.Harnesses = []domain.HarnessInfo{agent}
			v := New(m, app.NewController(""), "")
			v.devices, v.deviceSelected, v.deviceTab = true, tc.key, "agents"
			ui := n.NewTester(v.View, 968, 625)
			ui.SetScale(2)
			ui.SetDark(tc.dark)
			step := func() { ui.Advance(330 * time.Millisecond) }
			click := func(label string) {
				t.Helper()
				if err := ui.Click(label); err != nil {
					t.Fatal(err, ui.Texts())
				}
				step()
			}
			shot := func(name string) { saveNativeSkillImage(t, ui, tc.id+"-"+string(tc.mode)+"-"+name+".png") }
			apply := func(job app.Job, result any) {
				t.Helper()
				if job.ConnectionID != tc.key {
					t.Fatal("wrong device", job.ConnectionID)
				}
				b, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				job.Apply(m, b, nil)
				ui.Frame()
				step()
			}
			step()
			click("新增 Profile")
			click("选择 Agent")
			click(tc.name)
			probe := welcomeJob(t, v.Controller, "runtime.profile.probe_system")
			apply(probe, agent)
			system := tc.mode == domain.AgentProfileSystem
			api := tc.mode == domain.AgentProfileAPI
			if !system {
				click(profileModeLabel(tc.mode))
				click("Profile 名称")
				ui.Type("工作账号")
				step()
				if api {
					click("API 地址")
					ui.Type("https://api.example.com/v1")
					click("输入 API Key")
					ui.Type("fixture-key")
					step()
				}
			}
			action := "安装并登录"
			if api {
				action = "安装并连接"
			}
			if !ui.HasText(action) || !ui.HasText("未安装") {
				t.Fatal(ui.Texts())
			}
			label, ok := ui.Find("运行环境")
			card, found := ui.Find("运行环境状态")
			if !ok || !found || math.Abs(float64(label.Y-card.Y)) > 1 {
				t.Fatalf("top alignment: label=%v card=%v", label, card)
			}
			shot("missing")
			click(action)
			added := agent
			added.Configured = true
			if system {
				job := welcomeJob(t, v.Controller, "runtime.profile.add_system")
				if job.Input.(protocol.SystemProfileInput).HarnessID != tc.id {
					t.Fatal("wrong system agent")
				}
				added.SystemProfile = true
				apply(job, protocol.AgentSetupResult{Ready: true, Catalog: []domain.HarnessInfo{added}, Readiness: domain.Readiness{Harnesses: []domain.HarnessInfo{added}}})
			} else {
				job := welcomeJob(t, v.Controller, "runtime.profile.create")
				draft := job.Input.(domain.AgentProfile)
				if draft.Mode != tc.mode || draft.Name != "工作账号" || draft.HarnessID != tc.id {
					t.Fatal(draft)
				}
				added.Profile, added.ID, added.Name = &draft, draft.ID, draft.Name
				catalog := []domain.HarnessInfo{agent, added}
				apply(job, protocol.AgentSetupResult{Ready: true, Catalog: catalog, Readiness: domain.Readiness{Harnesses: []domain.HarnessInfo{added}}})
			}
			start := welcomeJob(t, v.Controller, "runtime.signin.start")
			in := start.Input.(protocol.SignInInput)
			if in.HarnessID != added.ID || in.Configuration != nil {
				t.Fatal("expected saved adapter", in.HarnessID)
			}
			if api {
				if in.Method != domain.SignInAPI || in.API == nil || !in.API.InstallRuntime || in.API.Endpoint != "https://api.example.com/v1" {
					t.Fatal("missing API install intent")
				}
			} else if in.Method != domain.SignInBrowser || in.API != nil {
				t.Fatal("wrong auth mode")
			}
			status := domain.SignInStatus{ID: in.ID, HarnessID: added.ID, Phase: domain.SignInStarting, Setup: &domain.RuntimeSetupProgress{Phase: "downloading", Downloaded: 62, Total: 100}}
			apply(start, status)
			if !ui.HasText("62%") || !ui.HasText("取消安装") {
				t.Fatal(ui.Texts())
			}
			shot("download")
			click("取消安装")
			stop := welcomeJob(t, v.Controller, "runtime.signin.cancel")
			if stop.Input.(protocol.SignInInput).ID != in.ID {
				t.Fatal("cancel targeted wrong operation")
			}
			status.Phase = domain.SignInCanceled
			apply(stop, status)
			if !ui.HasText("已取消") || !ui.HasText(action) {
				t.Fatal(ui.Texts())
			}
			shot("cancelled")
			click(action)
			retry := welcomeJob(t, v.Controller, "runtime.signin.start")
			next := retry.Input.(protocol.SignInInput)
			if next.ID == in.ID || next.HarnessID != in.HarnessID || api && next.API.Credential != "fixture-key" {
				t.Fatal("retry lost profile or credentials")
			}
			status.ID, status.Phase, status.Message = next.ID, domain.SignInFailed, "下载超时，请检查设备网络后重试。"
			apply(retry, status)
			if !ui.HasText("重试安装") || !ui.HasText("安装失败") {
				t.Fatal(ui.Texts())
			}
			shot("retry")
			click("重试安装")
			retry = welcomeJob(t, v.Controller, "runtime.signin.start")
			next = retry.Input.(protocol.SignInInput)
			status.ID, status.Phase, status.Message = next.ID, domain.SignInWaiting, ""
			status.Setup = &domain.RuntimeSetupProgress{Phase: "verifying"}
			if !api {
				status.Challenge = domain.SignInChallenge{URL: "https://example.test/authorize", ManualCode: tc.id == domain.AgentClaude}
				v.agentSignIn(tc.key, added.ID).autoOpen = false
				apply(retry, status)
				if !ui.HasText("打开授权页") || !ui.HasText("已安装") {
					t.Fatal(ui.Texts())
				}
				shot("authorize")
				if system {
					click("取消授权")
					cancel := welcomeJob(t, v.Controller, "runtime.signin.cancel")
					status.Phase, status.Challenge = domain.SignInCanceled, domain.SignInChallenge{}
					apply(cancel, status)
					if ui.HasText("安装并登录") || !ui.HasText("已安装") {
						t.Fatal("canceling login lost installed runtime", ui.Texts())
					}
					click("继续授权")
					retry = welcomeJob(t, v.Controller, "runtime.signin.start")
					next = retry.Input.(protocol.SignInInput)
				} else {
					ui.Advance(time.Second)
					retry = welcomeJob(t, v.Controller, "runtime.signin.status")
				}
			}
			added.State = domain.RuntimeReady
			added.Installation = &domain.RuntimeInstallation{AutoInstall: true}
			added.SystemProfile = false // Sign-in receipt does not carry device selection.
			if added.Profile != nil {
				added.Profile.Authorized = true
			}
			apply(retry, domain.SignInStatus{ID: next.ID, HarnessID: added.ID, Phase: domain.SignInCompleted, Profile: &added})
			if v.deviceProfile != nil || !ui.HasText(added.Name) || system && !state.Readiness.Harnesses[0].HasExplicitSystemProfile() {
				t.Fatal("profile missing after completion", ui.Texts())
			}
		})
	}
}
