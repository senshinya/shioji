package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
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
		manifest, err := os.ReadFile("../../examples/plugins/change-summary/plugin.json")
		if err != nil {
			t.Fatal(err)
		}
		sample := domain.Plugin{Source: "/Users/dev/plugins/change-summary", Revision: 1, Config: domain.PluginConfig{Enabled: true, Workspaces: []string{"a"}, Directories: map[string]string{"a": "/Users/dev/shioji"}}}
		if err := json.Unmarshal(manifest, &sample.PluginManifest); err != nil {
			t.Fatal(err)
		}
		st.list = []domain.Plugin{sample}
		state.Readiness.Harnesses = []domain.HarnessInfo{{ID: "custom", Name: "Custom Agent"}}
		state.Readiness.Harnesses[0].Capabilities.PluginTools = true
		ui := n.NewTester(v.View, float32(width), 720)
		ui.SetDark(width == 860)
		v.Sync()
		ui.Advance(time.Second)
		saveNativeSkillImage(t, ui, fmt.Sprintf("plugins-%d.png", width))
		visit := func(target, shot string) {
			t.Helper()
			if err := ui.Click(target); err != nil {
				t.Fatal(target, err, ui.Texts())
			}
			ui.MoveTo(n.Point{X: 1, Y: 1})
			ui.Advance(time.Second)
			if shot != "" {
				saveNativeSkillImage(t, ui, fmt.Sprintf("plugin-%s-%d.png", shot, width))
			}
		}
		fullWidth := func(label string, reserved float32) {
			t.Helper()
			rect, ok := ui.Find(label)
			left := float32(configurationInset)
			if width >= 900 {
				left += 232
			}
			if !ok || rect.X < left-4 || rect.X > left+4 || rect.W < float32(width)-left-configurationInset-reserved-4 {
				t.Fatalf("%s did not fill device pane: %+v", label, rect)
			}
		}
		visit("查看插件：变更摘要", "detail")
		if !ui.HasText("插件详情") || !ui.HasText("扩展点") || !ui.HasText("生成变更摘要") || ui.HasText("摘要标题") || ui.HasText("Playground") || ui.HasText("Team Skills") {
			t.Fatal(ui.Texts())
		}
		fullWidth("插件详情内容", 0)
		if r, ok := ui.Find("运行记录"); !ok || r.X+r.W > float32(width)-configurationInset+1 || r.X+r.W < float32(width)-configurationInset-1 {
			t.Fatal("header action", r)
		}
		if r, ok := ui.Find("停用"); !ok || r.Y < 640 || r.X+r.W < float32(width)-configurationInset-2 {
			t.Fatal("footer", r)
		}
		// The blank center of each overview row must remain the page surface.
		body, _ := ui.Find("插件详情内容")
		start, _ := ui.Find("工作区与权限")
		end, _ := ui.Find("扩展点")
		if start.H == 0 || end.Y <= start.Y {
			t.Fatal("missing overview rows", start, end)
		}
		shot := ui.Image()
		x := int(body.X + body.W/2)
		for y := int(start.Y); y < int(end.Y); y++ {
			if shot.RGBAAt(x, y) != shot.RGBAAt(x, int(start.Y)) {
				t.Fatalf("unexpected divider at %d", y)
			}
		}
		visit("工作区与权限", "rights")
		visit("允许 Playground", "")
		if !st.draft.Allows("b") || st.list[0].Allows("b") {
			t.Fatal("draft isolation")
		}
		visit("取消", "")
		visit("插件设置", "settings")
		if !ui.HasText("摘要标题") || ui.HasText("Playground") || st.draft.Allows("b") {
			t.Fatal(ui.Texts())
		}
		fullWidth("摘要标题", 0)
		visit("取消", "")
		visit("运行记录", "history")
		visit("返回插件详情", "")
		visit("停用", "pause")
		visit("取消", "")
		visit("移除", "remove")
		visit("取消", "")
		visit("选择更新包", "")
		visit("返回插件详情", "")
		visit("返回插件列表", "")
		visit("安装插件", "install")
		fullWidth("插件目录", 90)
		st.source.Set(st.list[0].Source)
		preview := st.list[0]
		preview.Revision = 0
		preview.Digest = "0580e6a0820f3599a6d177fdf67460ba937698f846333dd11a90d3e101c4cbff"
		preview.Entry = "main.mjs"
		preview.Config = domain.PluginConfig{}
		reply := func(action string, res domain.PluginResult) domain.PluginRequest {
			t.Helper()
			job := welcomeJob(t, v.Controller, "plugins.manage")
			q := job.Input.(domain.PluginRequest)
			if job.ConnectionID != "air" || q.Action != action {
				t.Fatal(job.ConnectionID, q.Action)
			}
			b, err := json.Marshal(res)
			if err != nil {
				t.Fatal(err)
			}
			job.Apply(m, b, nil)
			ui.Advance(time.Second)
			return q
		}
		visit("检查", "")
		if q := reply("inspect", domain.PluginResult{Preview: &preview}); q.Source != preview.Source {
			t.Fatal(q)
		}

		saveNativeSkillImage(t, ui, fmt.Sprintf("plugin-inspect-%d.png", width))
		visit("继续", "trust")
		if !ui.HasText("信任此来源") || !ui.HasText("信任并安装") {
			t.Fatal(ui.Texts())
		}
		visit("允许 Playground", "")
		visit("信任此来源", "")
		if !st.trust.Peek() || !app.PluginWorkspaceGranted(st.draft.Config, state.Snapshot.Workspaces[1]) {
			t.Fatal("missing grant")
		}
		visit("返回安装插件", "")
		visit("继续", "")
		if st.trust.Peek() {
			t.Fatal("reused trust")
		}
		visit("信任此来源", "")
		visit("信任并安装", "")
		installed := preview
		installed.Config = st.draft.Config
		installed.Revision = 2
		q := reply("install", domain.PluginResult{Plugins: []domain.Plugin{installed}})
		if !q.Trust || q.Config.Enabled || !app.PluginWorkspaceGranted(q.Config, state.Snapshot.Workspaces[1]) || q.Digest != preview.Digest || q.Revision != 0 {
			t.Fatal(q)
		}

		saveNativeSkillImage(t, ui, fmt.Sprintf("plugin-configure-%d.png", width))
		if !ui.HasText("保存并启用") || !ui.HasText("摘要标题") {
			t.Fatal(ui.Texts())
		}
		visit("允许 只看暂存区", "")
		visit("保存并启用", "")
		enabled := app.PluginDraft(installed)
		enabled.Config.Enabled = true
		enabled.Config.Settings["staged"] = "true"
		enabled.Revision++
		q = reply("save", domain.PluginResult{Plugins: []domain.Plugin{enabled}})
		if !q.Config.Enabled || q.Config.Settings["staged"] != "true" || q.Revision != installed.Revision || !ui.HasText("已启用") || !ui.HasText("插件详情") {
			t.Fatal(q, ui.Texts())
		}
		for i := 0; i < 30; i++ {
			enabled.Commands = append(enabled.Commands, domain.PluginAction{ID: fmt.Sprint(i), Name: fmt.Sprintf("命令 %d", i)})
		}
		st.edit(enabled)
		ui.Advance(time.Second)
		if r, ok := ui.Find("停用"); !ok || r.Y < 640 || r.Y+r.H > 720 {
			t.Fatal("footer moved with long content", r)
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
