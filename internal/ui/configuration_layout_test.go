package ui

import (
	"fmt"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"math"
	"shioji/internal/app"
	"shioji/internal/domain"
	"testing"
	"time"
)

func TestConfigurationRowsShareRhythmAndSwitchAlignment(t *testing.T) {
	for _, dark := range []bool{false, true} {
		ui := n.NewTester(func() {
			c := n.Current()
			value := n.NewSignal(true)
			n.Column().Style(s.Width(560)).Children(func() {
				settingsRow(c.Theme(), "系统通知", func() { configurationSwitch(value).Label("设置开关") })
				deviceConfigRow("登录后启动服务", func() {
					n.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() { configurationSwitch(value).Label("设备开关") })
				})
				setupRow("前台也通知", func() {
					n.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() { configurationSwitch(value).Label("配置开关") })
				})
			})
		}, 560, 160)
		ui.SetDark(dark)
		ui.Advance(time.Second)
		var prev n.Rect
		for i, label := range []string{"设置开关", "设备开关", "配置开关"} {
			r, ok := ui.Find(label)
			if !ok {
				t.Fatal("missing switch", label)
			}
			if i > 0 && (math.Abs(float64(r.Y-prev.Y-40)) > 1 || math.Abs(float64(r.X+r.W-prev.X-prev.W)) > 1) {
				t.Fatal("forms differ in rhythm or right edge", dark, label, prev, r)
			}
			prev = r
		}
	}
}

func TestNarrowDeviceHeaderAndBodyShareLeftEdge(t *testing.T) {
	v := New(deviceUIModel(), nil, "")
	v.devices = true
	v.deviceSelected = "local"
	v.deviceTab = "settings"
	ui := n.NewTester(v.View, 850, 600)
	v.Sync()
	ui.Advance(time.Second)
	title, _ := ui.Find(v.Model.LocalName())
	icon, iconOK := ui.Find("设备图标")
	body, ok := ui.Find("执行服务")
	if !ok || !iconOK || math.Abs(float64(icon.X+8-body.X)) > 1 || title.X < icon.X+icon.W {
		t.Fatal("narrow header group and body are not aligned", icon, title, body)
	}
}

func TestNarrowDeviceBackActionClearsNativeWindowControls(t *testing.T) {
	v := New(deviceUIModel(), nil, "")
	v.devices = true
	v.deviceSelected = "local"
	ui := n.NewTester(v.View, 850, 600)
	v.Sync()
	ui.Advance(time.Second)
	back, ok := ui.Find("返回设备列表")
	if !ok || back.X < 80 && back.Y < 32 {
		t.Fatal("compact toolbar overlaps native traffic lights", back)
	}
}

func TestWideDevicePagesShareHeaderAndBodyEdges(t *testing.T) {
	for _, width := range []float32{1240, 1800} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%.0f-dark-%v", width, dark), func(t *testing.T) {
				m := deviceUIModel()
				m.DeviceStates["air"].ConnectionEpoch = ""
				m.DeviceStates["air"].WorkerMinor = 22
				m.DeviceStates["air"].Readiness.Harnesses = []domain.HarnessInfo{{ID: "custom", Name: "Custom Agent", Configured: true, State: domain.RuntimeReady, Installation: &domain.RuntimeInstallation{Configurable: true}}}
				v := New(m, nil, "")
				v.devices = true
				v.deviceSelected = "air"
				v.deviceTab = "agents"
				ui := n.NewTester(v.View, width, 820)
				ui.SetDark(dark)
				v.Sync()
				ui.Advance(time.Second)
				arrow, ok := ui.Find("打开 Custom Agent 配置")
				if !ok || math.Abs(float64(width-configurationInset-8-arrow.X-arrow.W)) > 1 {
					t.Fatal("agent list does not reach header right edge", width, arrow)
				}
				saveNativeSkillImage(t, ui, fmt.Sprintf("device-width-agents-%.0f-dark-%v.png", width, dark))
				ui.Click("设备设置")
				ui.Advance(time.Second)
				heading, _ := ui.Find("执行服务")
				if math.Abs(float64(width-configurationInset-heading.X-heading.W)) > 1 {
					t.Fatal("device settings section does not share page edges", width, heading)
				}
				saveNativeSkillImage(t, ui, fmt.Sprintf("device-width-settings-%.0f-dark-%v.png", width, dark))
				ui.Click("Agent")
				ui.Advance(time.Second)
				ui.Click("打开 Custom Agent 配置")
				ui.Advance(time.Second)
				field, ok := ui.Find("Custom Agent 可执行文件")
				if !ok || math.Abs(float64(width-configurationInset-field.X-field.W)) > 1 {
					t.Fatal("agent configuration does not share header right edge", width, field)
				}
				saveNativeSkillImage(t, ui, fmt.Sprintf("device-width-config-%.0f-dark-%v.png", width, dark))
			})
		}
	}
}

func TestWideWorkspaceSettingsUsesAvailableWidth(t *testing.T) {
	for _, width := range []int{850, 1240, 1800} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("width-%d-dark-%v", width, dark), func(t *testing.T) {
				m := deviceUIModel()
				m.LocalDeviceName = "MacMini at Home"
				m.DeviceStates["local"].WorkerMinor = 5
				v := New(m, app.NewController(""), "")
				v.editWorkspace(m.Snapshot.Workspaces[0])
				v.workspaceEditor.Workspace.Name = "shioji"
				v.workspaceEditor.Workspace.Folders = []string{"/Users/shinya/Downloads/tahuna", "/Users/shinya/Projects/红黑树与边界条件/very-long-workspace-directory/another-folder"}
				v.workspaceEditor.Main = v.workspaceEditor.Workspace.Folders[0]
				ui := n.NewTester(v.View, float32(width), 820)
				ui.SetDark(dark)
				v.Sync()
				ui.Advance(time.Second)
				field, ok := ui.Find("工作区名称")
				title, _ := ui.Find("shioji")
				back, backOK := ui.Find("返回会话")
				cancel, _ := ui.Find("取消工作区编辑")
				add, _ := ui.Find("添加目录")
				frame := ui.Image()
				background := frame.RGBAAt(int(field.X-6), int(title.Y+title.H/2))
				headerRight := sidebarInkBounds(t, frame, n.Rect{X: field.X + field.W - 180, Y: title.Y, W: 180, H: title.H}, 1, background).Max.X
				if !ok || math.Abs(float64(float32(width)-configurationInset-field.X-field.W)) > 1 || math.Abs(float64(title.X-field.X)) > 1 || math.Abs(float64(cancel.X-field.X)) > 1 {
					t.Fatal("workspace settings lost its full width or original shared left edge", title, field, cancel)
				}
				if !backOK || math.Abs(float64(back.X-field.X)) > 1 {
					t.Errorf("workspace back label does not share the form's left edge: back=%+v form=%+v", back, field)
				}
				for _, path := range v.workspaceEditor.Workspace.Folders {
					remove, _ := ui.Find("移除目录：" + path)
					if math.Abs(float64(remove.X+remove.W/2-add.X-add.W/2)) > 1 {
						t.Error("directory icon buttons do not share one visual center column", remove, add)
					}
					if x := sidebarInkBounds(t, frame, remove, 1, background).Max.X; math.Abs(float64(x-headerRight)) > 1 {
						t.Errorf("remove directory ink ends at %d, want header's trailing edge %d", x, headerRight)
					}
				}
				if x := sidebarInkBounds(t, frame, add, 1, background).Max.X; math.Abs(float64(x-headerRight)) > 1 {
					t.Errorf("add directory ink ends at %d, want header's trailing edge %d", x, headerRight)
				}
				saveNativeSkillImage(t, ui, fmt.Sprintf("workspace-fullwidth-%d-dark-%v.png", width, dark))
				last := "移除目录：" + v.workspaceEditor.Workspace.Folders[1]
				remove, _ := ui.Find(last)
				ui.ClickAt(n.Point{X: remove.X + remove.W - 2, Y: remove.Y + remove.H/2})
				if len(v.workspaceEditor.Workspace.Folders) != 1 {
					t.Error("the workspace tab clips the directory button's trailing hit area", remove)
				}
			})
		}
	}
}

func TestErrorPlacementAlignsWithContext(t *testing.T) {
	t.Run("welcome workspace directory error sits under directory field", func(t *testing.T) {
		m := welcomeModel()
		v := New(m, app.NewController(""), "")
		v.welcome = &welcomeFlow{key: "local", step: welcomeWorkspace, error: "请选择或填写工作区主目录"}
		ui := n.NewTester(v.View, 1280, 800)
		v.Sync()
		ui.Advance(time.Second)
		field, ok := ui.Find("工作区主目录")
		if !ok {
			t.Fatal("missing workspace directory field")
		}
		errBox, ok := ui.Find("请选择或填写工作区主目录")
		if !ok {
			t.Fatal("missing directory error text")
		}
		extra, ok := ui.Find("附加目录")
		if !ok {
			t.Fatal("missing extra directory label")
		}
		if errBox.X < field.X-2 || errBox.Y < field.Y+field.H || errBox.Y >= extra.Y {
			t.Fatalf("directory validation error must sit beneath directory field and above 附加目录: field=%+v err=%+v extra=%+v", field, errBox, extra)
		}
	})

	t.Run("profile validation error aligns with right control column", func(t *testing.T) {
		m := deviceUIModel()
		m.DeviceStates["air"].WorkerMinor = 25
		m.DeviceStates["air"].Readiness.Harnesses = []domain.HarnessInfo{{
			ID:           "claude",
			Name:         "Claude Code",
			State:        domain.RuntimeReady,
			ProfileModes: []domain.AgentProfileMode{domain.AgentProfileAccount, domain.AgentProfileAPI},
		}}
		ctrl := app.NewController("")
		v := New(m, ctrl, "")
		v.devices = true
		v.deviceSelected = "air"
		v.deviceTab = "agents"
		v.openDeviceProfile("air", nil)
		v.deviceProfile.agentChoice = "claude"
		v.deviceProfile.draft = domain.AgentProfile{HarnessID: "claude", Name: "Staging", Mode: domain.AgentProfileAPI}
		v.deviceProfile.request = domain.AgentProfile{ID: "req-1", HarnessID: "claude", Name: "Staging", Mode: domain.AgentProfileAPI}
		v.deviceProfile.error = "请填写服务地址或 API Key 后重试。"
		ui := n.NewTester(v.View, 1240, 860)
		v.Sync()
		ui.Frame()
		for len(ctrl.Jobs) > 0 {
			job := <-ctrl.Jobs
			if job.Method == "harness.list" && job.Apply != nil {
				job.Apply(m, []byte(`{"catalog":[{"id":"claude","name":"Claude Code","state":"ready","profileModes":["account","api"]}]}`), nil)
			}
		}
		v.Sync()
		ui.Frame()
		ui.Advance(time.Second)
		apiField, ok := ui.Find("API 地址")
		if !ok {
			t.Fatalf("missing API endpoint field; texts=%v", ui.Texts())
		}
		errBox, ok := ui.Find("请填写服务地址或 API Key 后重试。")
		if !ok {
			t.Fatalf("missing profile validation error; texts=%v", ui.Texts())
		}
		if errBox.X < apiField.X-4 {
			t.Fatalf("profile error must align with right control column, not far left: apiField=%+v err=%+v", apiField, errBox)
		}
	})

	t.Run("device error banner appears above connection diagram", func(t *testing.T) {
		v := devicePathsView()
		v.Model.DeviceStates["air"].Connected = false
		v.Model.DeviceStates["air"].Error = "连接超时：无法访问 192.168.7.119:22"
		ui := n.NewTester(v.View, 1240, 960)
		v.Sync()
		ui.Advance(time.Second)
		errBox, ok := ui.Find("连接超时：无法访问 192.168.7.119:22")
		if !ok {
			t.Fatal("missing device error banner")
		}
		diagram, ok := ui.Find("设备连接图")
		if !ok {
			t.Fatal("missing connection diagram")
		}
		if errBox.Y+errBox.H > diagram.Y {
			t.Fatalf("device-level error must appear above connection diagram instead of buried below storage: err=%+v diagram=%+v", errBox, diagram)
		}
	})
}
