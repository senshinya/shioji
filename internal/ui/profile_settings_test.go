package ui

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func profileTestPage(t *testing.T, key string, minor int, catalog ...domain.HarnessInfo) (*View, *n.Tester, func(string)) {
	t.Helper()
	m := deviceUIModel()
	state := m.DeviceStates[key]
	state.ConnectionEpoch = ""
	state.WorkerMinor = minor
	state.Readiness.Harnesses = catalog
	v := New(m, app.NewController(""), "")
	v.devices, v.deviceSelected, v.deviceTab = true, key, "agents"
	ui := n.NewTester(v.View, 1180, 820)
	v.Sync()
	ui.Advance(time.Second)
	return v, ui, func(label string) {
		t.Helper()
		if err := ui.Click(label); err != nil {
			t.Fatal(label, err, ui.Texts())
		}
		ui.Advance(time.Second)
	}
}

func TestProfileSaveIsIsolatedAndRetainsFailedDraft(t *testing.T) {
	codex := domain.HarnessInfo{ID: "codex", Name: "Codex", Configured: true, SystemProfile: true, State: domain.RuntimeReady, Installation: &domain.RuntimeInstallation{Configurable: true, Executable: "/bin/codex"}}
	agy := domain.HarnessInfo{ID: "antigravity", Name: "Antigravity", Configured: true, SystemProfile: true, State: domain.RuntimeUnavailable, Installation: &domain.RuntimeInstallation{Issue: domain.RuntimeSignInRequired}}
	v, ui, click := profileTestPage(t, "local", 66, codex, agy)
	click("打开 Codex 配置")
	click("Codex 可执行文件")
	ui.Type("/opt/codey")
	ui.Advance(time.Second)
	click("保存 Codex 路径")
	saveNativeSkillImage(t, ui, "system-save.png")
	job := welcomeJob(t, v.Controller, "runtime.configure")
	if in := job.Input.(protocol.RuntimeConfiguration); in.HarnessID != "codex" || in.Executable != "/opt/codey" {
		t.Fatal(in)
	}
	_ = ui.Click("保存 Codex 路径")
	for len(v.Controller.Jobs) > 0 {
		if extra := <-v.Controller.Jobs; extra.Method == "runtime.configure" {
			t.Error("duplicate submission before worker reply")
		}
	}
	job.Apply(v.Model, nil, errors.New("路径无效"))
	ui.Advance(time.Second)
	if !ui.HasText("路径无效") || !ui.HasText("保存 Codex 路径") {
		t.Fatal(ui.Texts())
	}
	saveNativeSkillImage(t, ui, "system-failure.png")
	click("返回 Agent 列表")
	click("打开 Codex 配置")
	click("Codex 可执行文件")
	if got := ui.TextInputState().Text; got != "/opt/codey" {
		t.Fatal(got)
	}
	click("保存 Codex 路径")
	job = welcomeJob(t, v.Controller, "runtime.configure")
	codex.Installation = &domain.RuntimeInstallation{Configurable: true, Override: "/opt/codey", Executable: "/opt/codey"}
	data, _ := json.Marshal(domain.Readiness{Harnesses: []domain.HarnessInfo{codex, agy}})
	job.Apply(v.Model, data, nil)
	ui.Advance(time.Second)
	if ui.HasText("保存 Codex 路径") || ui.HasText("路径无效") {
		t.Fatal(ui.Texts())
	}
	click("返回 Agent 列表")
	click("返回会话")
	v.devices, v.deviceSelected, v.deviceTab = true, "local", "agents"
	v.Sync()
	ui.Advance(time.Second)
	click("打开 Codex 配置")
	click("Codex 可执行文件")
	if got := ui.TextInputState().Text; got != "/opt/codey" {
		t.Fatal(got)
	}
	saveNativeSkillImage(t, ui, "system-reopen.png")
}

func TestProfileLegacyDeleteExplainsUpdate(t *testing.T) {
	agy := domain.HarnessInfo{ID: "antigravity", Name: "Antigravity", Configured: true, SystemProfile: true, State: domain.RuntimeUnavailable, Installation: &domain.RuntimeInstallation{Issue: domain.RuntimeSignInRequired}}
	for _, minor := range []int{66, 75} {
		v, ui, click := profileTestPage(t, "local", minor, agy)
		if err := ui.RightClick("打开 Antigravity 配置"); err != nil {
			t.Fatal(err)
		}
		ui.Frame()
		if minor == 66 {
			saveNativeSkillImage(t, ui, "legacy-menu.png")
			click("删除 Profile 需更新执行服务…")
			if !ui.HasText("执行服务") {
				t.Fatal(ui.Texts())
			}
		} else {
			click("删除 Profile")
			if !ui.HasText("确认删除「Antigravity」？") {
				t.Fatal(ui.Texts())
			}
			saveNativeSkillImage(t, ui, "delete-confirm.png")
			click("确认删除 Profile")
			if got := welcomeJob(t, v.Controller, "runtime.profile.delete").Input.(protocol.ProfileDeleteInput); got.ID != "antigravity" {
				t.Fatal(got)
			}
		}
	}
}

func TestProfileCustomPathUsesOwningDevice(t *testing.T) {
	var providers []domain.HarnessInfo
	for _, id := range []string{domain.AgentResponses, domain.AgentAnthropic} {
		providers = append(providers, domain.HarnessInfo{ID: id, Name: id, Installation: &domain.RuntimeInstallation{APISetup: true}, ProfileModes: []domain.AgentProfileMode{domain.AgentProfileAPI}})
	}
	v, ui, click := profileTestPage(t, "air", 85, providers...)
	click("新增 Profile")
	click("选择 Agent")
	click("自定义")
	saveNativeSkillImage(t, ui, "custom-create.png")
	click("选择可执行文件")
	job := welcomeJob(t, v.Controller, "device.directories")
	raw, _ := json.Marshal(job.Input)
	var q struct{ Executables bool }
	if json.Unmarshal(raw, &q) != nil || !q.Executables || job.ConnectionID != "air" {
		t.Fatalf("wrong picker: %s", raw)
	}
	job.Apply(v.Model, json.RawMessage(`{"path":"/opt","home":"/home/me","parent":"/","entries":[{"name":"codex","path":"/opt/codex","executable":true},{"name":"bin","path":"/opt/bin"}]}`), nil)
	ui.Advance(time.Second)
	click("文件夹：bin")
	saveNativeSkillImage(t, ui, "remote-choose.png")
	click("选取文件")
	if v.deviceProfile.draft.Executable != "" || v.directoryPicker == nil {
		t.Fatal("accepted folder")
	}
	click("可执行文件：codex")
	click("选取文件")
	click("Anthropic API")
	if v.deviceProfile.draft.Executable != "" {
		t.Fatal("leaked executable across API types")
	}
	click("Responses API")
	saveNativeSkillImage(t, ui, "custom-selected.png")
	if v.deviceProfile.draft.Executable != "/opt/codex" {
		t.Fatal("lost path")
	}
	click("Profile 名称")
	ui.Type("My API")
	click("输入 API 地址")
	ui.Type("https://example.com/v1")
	click("输入 API Key")
	ui.Type("fixture")
	click("创建并连接")
	draft := welcomeJob(t, v.Controller, "runtime.profile.create").Input.(domain.AgentProfile)
	if draft.Executable != "/opt/codex" {
		t.Fatal(draft)
	}
}

func TestProfileCustomEditKeepsBinding(t *testing.T) {
	profile := domain.AgentProfile{ID: domain.NewID(), Name: "Work", Mode: domain.AgentProfileAPI, HarnessID: domain.AgentAnthropic, Authorized: true, Executable: "/opt/claude"}
	info := domain.HarnessInfo{ID: profile.ID, Name: profile.Name, Profile: &profile, Configured: true, State: domain.RuntimeReady, Installation: &domain.RuntimeInstallation{Executable: profile.Executable}}
	v, ui, click := profileTestPage(t, "local", 85, info)
	click("打开 Work 配置")
	saveNativeSkillImage(t, ui, "custom-general.png")
	click("编辑 Profile")
	saveNativeSkillImage(t, ui, "custom-edit.png")
	ui.SetDark(true)
	ui.Advance(time.Second)
	saveNativeSkillImage(t, ui, "custom-edit-dark.png")
	old := openExecutableDialog
	t.Cleanup(func() { openExecutableDialog = old })
	openExecutableDialog = func(opts mygo.OpenDialogOptions) ([]string, error) {
		if opts.Directory || opts.Multiple || opts.DefaultPath != "/opt/claude" {
			t.Fatal(opts)
		}
		return []string{"/local/new-claude"}, nil
	}
	click("选择可执行文件")
	click("Profile 名称")
	ui.Type(" 2")
	click("适用场景说明")
	ui.Type("审查")
	click("编排系统提示词")
	ui.Type("只读")
	click("保存 Profile")
	job := welcomeJob(t, v.Controller, "runtime.profile.edit")
	raw, _ := json.Marshal(job.Input)
	var input struct{ ID, Name, Executable, UsageNotes, SystemPrompt string }
	if json.Unmarshal(raw, &input) != nil || input.ID != profile.ID || input.Name != "Work 2" || input.UsageNotes != "审查" || input.SystemPrompt != "只读" || input.Executable != "/local/new-claude" {
		t.Fatalf("%s", raw)
	}
	job.Apply(v.Model, nil, errors.New("保存失败"))
	ui.Advance(time.Second)
	if !ui.HasText("保存失败") || !ui.HasText("保存 Profile") {
		t.Fatal(ui.Texts())
	}

	click("保存 Profile")
	retry := welcomeJob(t, v.Controller, "runtime.profile.edit")
	saved := profile
	saved.Name, saved.Executable, saved.UsageNotes, saved.SystemPrompt = "Work 2", "/local/new-claude", "审查", "只读"
	info.Profile = &saved
	info.Name = saved.Name
	info.Installation = &domain.RuntimeInstallation{Executable: saved.Executable}
	catalog := []domain.HarnessInfo{info}
	body, _ := json.Marshal(protocol.AgentSetupResult{Ready: true, Catalog: catalog, Readiness: domain.Readiness{Harnesses: catalog}})
	retry.Apply(v.Model, body, nil)
	ui.Advance(time.Second)
	if !ui.HasText("Work 2") || !ui.HasText("/local/new-claude") {
		t.Fatal("missing saved values", ui.Texts())
	}
	saveNativeSkillImage(t, ui, "custom-saved.png")
	click("返回 Agent 列表")
	if err := ui.RightClick("打开 Work 2 配置"); err != nil {
		t.Fatal(err)
	}
	ui.Frame()
	click("编辑 Profile")
	click("适用场景说明")
	if ui.TextInputState().Text != "审查" {
		t.Fatal("notes lost on reopen")
	}
}

func TestProfileExplicitCodexSkipsAutomaticInstallation(t *testing.T) {
	provider := domain.HarnessInfo{ID: domain.AgentResponses, Name: "Responses", Installation: &domain.RuntimeInstallation{APISetup: true, Issue: domain.RuntimeMissing}, ProfileModes: []domain.AgentProfileMode{domain.AgentProfileAPI}}
	v, ui, click := profileTestPage(t, "local", 85, provider)
	click("新增 Profile")
	click("选择 Agent")
	click("自定义")
	click("Profile 可执行文件")
	ui.Type("/local/codex")
	ui.Advance(time.Second)
	if ui.HasText("安装并连接") || !ui.HasText("创建并连接") {
		t.Fatal("explicit Codex should not trigger auto-install", ui.Texts())
	}
	click("Profile 名称")
	ui.Type("Team")
	click("输入 API 地址")
	ui.Type("https://example.com/v1")
	click("输入 API Key")
	ui.Type("fixture")
	click("创建并连接")
	if v.deviceProfile.installRequested {
		t.Fatal("unexpected install")
	}
}
