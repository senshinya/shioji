package ui

import (
	"fmt"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"testing"
	"time"
)

func TestPluginDevicePages(t *testing.T) {
	for _, width := range []int{860, 1240} {
		m := deviceUIModel()
		state := m.DeviceStates["air"]
		state.WorkerMinor = protocol.PluginMinor
		state.Snapshot.Workspaces = []domain.Workspace{{ID: "a", Name: "Shioji", Folders: []string{"/Users/dev/shioji"}}, {ID: "b", Name: "Playground", Folders: []string{"/Users/dev/playground"}}}
		v := New(m, app.NewController(""), "")
		v.devices, v.deviceSelected, v.deviceTab = true, "air", "plugins"
		st := v.pluginsFor("air")
		st.loaded = true
		st.requested = true
		st.list = []domain.Plugin{{PluginManifest: domain.PluginManifest{ID: "summary", Name: "变更摘要", Version: "1.0.0", Commands: []domain.PluginAction{{ID: "summary", Name: "生成摘要"}}, Settings: []domain.PluginField{{PluginAction: domain.PluginAction{ID: "format", Name: "摘要格式"}, Type: "text"}}, Events: []string{"turn.completed"}}, Source: "/Users/dev/plugins/summary", Revision: 1, Config: domain.PluginConfig{Enabled: true, Workspaces: []string{"a"}, Directories: map[string]string{"a": "/Users/dev/shioji"}}}}
		ui := n.NewTester(v.View, float32(width), 720)
		ui.SetDark(width == 860)
		v.Sync()
		ui.Advance(time.Second)
		saveNativeSkillImage(t, ui, fmt.Sprintf("plugins-%d.png", width))
		if err := ui.Click("管理"); err != nil {
			t.Fatal(err, ui.Texts())
		}
		ui.Advance(time.Second)
		saveNativeSkillImage(t, ui, fmt.Sprintf("plugin-detail-%d.png", width))
		if !ui.HasText("摘要格式") || !ui.HasText("Shioji") {
			t.Fatal(ui.Texts())
		}
		if err := ui.Click("允许 Playground"); err != nil {
			t.Fatal(err)
		}
		ui.Frame()
		if !st.draft.Allows("b") || st.list[0].Allows("b") {
			t.Fatal("draft isolation", st.draft.Config, st.list[0].Config, st.busy)
		}
		if err := ui.Click("返回插件列表"); err != nil {
			t.Fatal(err)
		}
		ui.Advance(time.Second)
		if err := ui.Click("安装插件"); err != nil {
			t.Fatal(err)
		}
		ui.Advance(time.Second)
		saveNativeSkillImage(t, ui, fmt.Sprintf("plugin-install-%d.png", width))
		st.source.Set(st.list[0].Source)
		preview := st.list[0]
		preview.Digest = "0580e6a0820f3599a6d177fdf67460ba937698f846333dd11a90d3e101c4cbff"
		preview.Entry = "main.mjs"
		st.preview = &preview
		st.bump()
		ui.Advance(time.Second)
		saveNativeSkillImage(t, ui, fmt.Sprintf("plugin-trust-%d.png", width))
		if !ui.HasText("信任此来源") || !ui.HasText("确认安装插件") {
			t.Fatal(ui.Texts())
		}
		if !ui.HasText("插件目录") {
			t.Fatal(ui.Texts())
		}
	}
}

func TestPluginInsert(t *testing.T) {
	v, ui := nativeQueueFixture()
	key := v.Model.DraftKey()
	v.Model.Drafts[key] = "已有草稿"
	v.Sync()
	ui.Frame()
	x := &pluginPresentation{session: v.Model.SessionID, key: "local", epoch: v.deviceState("local").ConnectionEpoch, title: "变更摘要", result: &domain.PluginPanel{Text: "新增插件管理和工作区授权"}}
	v.pluginResult = x
	v.bump(v.signals().overlayRev)
	ui.Advance(time.Second)
	saveNativeSkillImage(t, ui, "plugin-panel.png")
	if v.Model.Drafts[key] != "已有草稿" {
		t.Fatal("automatic insert")
	}
	if err := ui.Click("插入草稿"); err != nil {
		t.Fatal(err, ui.Texts())
	}
	ui.Frame()
	if got := v.Model.Drafts[key]; got != "已有草稿\n新增插件管理和工作区授权" {
		t.Fatal(got)
	}
	x.session = "other"
	v.insertPluginText(x)
	if got := v.Model.Drafts[key]; got != "已有草稿\n新增插件管理和工作区授权" {
		t.Fatal("cross session")
	}
}
func TestPluginProfileKeyIsolation(t *testing.T) {
	p := &deviceProfileEditor{auth: runtimeOptionDraft{apiEndpoint: "private", apiCredential: "secret", apiModel: "m", pluginID: "sample"}}
	if cfg := p.profileAPI(); cfg.Endpoint != "" || cfg.Credential != "" || cfg.Model != "m" || cfg.PluginID != "sample" {
		t.Fatal("manual credentials mixed with plugin")
	}
}
