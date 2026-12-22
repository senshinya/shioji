package ui

import (
	"encoding/json"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestProfileModelChoicesAndSessionMenu(t *testing.T) {
	models := []domain.Model{
		{ID: "deepseek-v4.1-flash", Name: "DeepSeek V4.1 Flash", ContextWindow: 1048576},
		{ID: "kimi-k3.1-pro", Name: "Kimi K3.1 Pro", ContextWindow: 256000},
		{ID: "glm-5.4", Name: "GLM 5.4", ContextWindow: 1048576},
		{ID: "doubao-seed-2.2-turbo", Name: "Doubao Seed 2.2 Turbo", ContextWindow: 256000},
	}
	m := deviceUIModel()
	state := m.DeviceStates["local"]
	state.ConnectionEpoch = ""
	state.WorkerMinor = protocol.Minor
	state.Readiness.Harnesses = []domain.HarnessInfo{
		{ID: domain.AgentResponses, Name: "Responses API", ProfileModes: []domain.AgentProfileMode{domain.AgentProfileAPI}, Installation: &domain.RuntimeInstallation{APISetup: true}},
		{ID: domain.AgentAnthropic, Name: "Anthropic API", ProfileModes: []domain.AgentProfileMode{domain.AgentProfileAPI}, Installation: &domain.RuntimeInstallation{APISetup: true}},
	}
	v := New(m, app.NewController(""), "")
	v.devices, v.deviceSelected, v.deviceTab = true, "local", "agents"
	ui := n.NewTester(v.View, 1100, 780)
	ui.SetScale(2)
	click := func(label string) {
		t.Helper()
		ui.Advance(time.Second)
		if err := ui.Click(label); err != nil {
			t.Fatal(label, err, ui.Texts())
		}
		ui.Advance(time.Second)
	}
	click("新增 Profile")
	click("选择 Agent")
	click("自定义")
	click("Profile 名称")
	ui.Type("开发网关")
	click("输入 API 地址")
	ui.Type("https://gateway.example.com/v1")
	click("输入 API Key")
	ui.Type("fixture-example")
	click("获取模型")
	job := welcomeJob(t, v.Controller, "runtime.profile.models")
	body, _ := json.Marshal(models)
	job.Apply(m, body, nil)
	v.Sync()
	ui.Advance(time.Second)
	p := v.deviceProfile
	if p.profileAPI().Model != models[0].ID || !ui.HasText("已选 4 / 4") {
		t.Fatal("missing automatic default", ui.Texts())
	}
	click("显示 " + models[0].ID)
	if p.profileAPI().Model != models[1].ID || !ui.HasText("已选 3 / 4") {
		t.Fatal("hidden default", ui.Texts())
	}
	click("全选")
	click("显示 " + models[3].ID)
	click(models[2].ID)
	if p.profileAPI().Model != models[2].ID || !ui.HasText("已选 3 / 4") {
		t.Fatal("default did not change", ui.Texts())
	}
	for _, dark := range []bool{false, true} {
		ui.MoveTo(n.Point{X: 410, Y: 320})
		ui.SetDark(dark)
		ui.Advance(time.Second)
		saveNativeSkillImage(t, ui, map[bool]string{true: "profile-models-dark.png", false: "profile-models.png"}[dark])
	}
	click("创建并连接")
	create := welcomeJob(t, v.Controller, "runtime.profile.create")
	draft := create.Input.(domain.AgentProfile)
	info := domain.HarnessInfo{ID: draft.ID, Name: draft.Name, Profile: &draft, Installation: &domain.RuntimeInstallation{APISetup: true}}
	catalog := append(state.Readiness.Harnesses, info)
	body, _ = json.Marshal(protocol.AgentSetupResult{Ready: true, Catalog: catalog, Readiness: domain.Readiness{Harnesses: catalog}})
	create.Apply(m, body, nil)
	start := welcomeJob(t, v.Controller, "runtime.signin.start")
	in := start.Input.(protocol.SignInInput)
	if in.API == nil || in.API.Model != models[2].ID {
		t.Fatal("wrong verification target")
	}
	draft.Authorized = true
	info.Models, info.State = models, domain.RuntimeReady
	body, _ = json.Marshal(domain.SignInStatus{ID: in.ID, HarnessID: in.HarnessID, Phase: domain.SignInCompleted, Profile: &info})
	start.Apply(m, body, nil)
	v.Sync()
	ui.Advance(time.Second)
	prefs := m.ModelPreference(m.LocalDeviceID, draft.ID)
	if len(prefs.Hidden) != 1 || prefs.Hidden[0] != models[3].ID {
		t.Fatal("profile did not save its model menu", prefs)
	}
	ui.Close()

	m = layoutModel()
	m.Readiness.Models = models
	m.Readiness.Models[2].Default = true
	m.Readiness.HarnessID = "gateway"
	m.Snapshot.Workspaces[0].Name = "Shioji"
	session := m.Snapshot.Sessions[0]
	session.Title = "整理多设备连接逻辑"
	session.Config.Model = models[2].ID
	m.Snapshot.Sessions[0] = session
	m.Details["s"] = domain.SessionDetail{Session: session, HistoryLoaded: true, Items: []domain.Item{
		{ID: "q", Kind: "user", Text: "梳理一下设备连接和工作区的关系。"},
		{ID: "a", Kind: "assistant", Text: "每个工作区只属于一台执行设备。切换连接方式时，工作区和会话仍沿用原来的设备标识。", Final: true},
	}}
	m.SetModelPreferences("mac", "gateway", prefs)
	m.LocalDeviceID = "mac"
	v = New(m, nil, "")
	ui = n.NewTester(v.View, 1100, 780)
	defer ui.Close()
	ui.SetScale(2)
	v.Sync()
	click("运行配置")
	click("模型")
	if !ui.HasText(models[1].Name) || ui.HasText(models[3].Name) {
		t.Fatal("menu choices", ui.Texts())
	}
	ui.MoveTo(n.Point{X: 410, Y: 320})
	ui.Advance(time.Second)
	saveNativeSkillImage(t, ui, "session-models.png")
	click(models[1].Name)
	if m.Config().Model != models[1].ID {
		t.Fatal("session model did not switch", m.Config())
	}
}
