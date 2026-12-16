package ui

import (
	n "github.com/egoist/mygo/ui"
	"math"
	"shioji/internal/app"
	"shioji/internal/domain"
	"testing"
	"time"
)

func TestAgentHeaderHoverIsOneSurfaceAcrossItsWidth(t *testing.T) {
	for _, dark := range []bool{false, true} {
		v := New(deviceUIModel(), nil, "")
		e := agentEditor([]domain.HarnessInfo{{ID: "custom", Name: "Custom Agent", Configured: true, State: domain.RuntimeReady, Installation: &domain.RuntimeInstallation{Configurable: true}}})
		ui := n.NewTester(func() { c := n.Current(); v.agentRows(c.Theme(), "local", true, e, false, func() {}) }, 800, 220)
		ui.SetDark(dark)
		ui.MoveTo(n.Point{X: 100, Y: 10})
		ui.Advance(time.Second)
		image := ui.Image()
		left, right := image.RGBAAt(100, 50), image.RGBAAt(750, 50)
		if left != right {
			t.Fatal("layered header hover", dark, left, right)
		}
	}
}
func TestDeviceSettingsAlignControlsAndReadOnlyValues(t *testing.T) {
	m := deviceUIModel()
	m.DeviceStates["local"].WorkerService = &app.WorkerService{Phase: app.WorkerCurrent, Build: &domain.WorkerBuild{BuildID: "local-build"}}
	v := New(m, nil, "")
	v.devices = true
	v.deviceSelected = "local"
	v.deviceTab = "settings"
	ui := n.NewTester(v.View, 1100, 820)
	v.Sync()
	ui.Advance(time.Second)
	worker, ok := ui.Find("Shioji worker")
	if !ok {
		t.Fatal("missing worker")
	}
	background, ok := ui.Find("登录后启动服务")
	if !ok {
		t.Fatal("missing background control")
	}
	build, ok := ui.Find("当前构建")
	if !ok {
		t.Fatal("missing inline worker build", ui.Texts())
	}
	process, _ := ui.Find("当前进程")
	if math.Abs(float64(worker.X-background.X)) > 1 || math.Abs(float64(worker.X-build.X)) > 1 || math.Abs(float64(worker.X-process.X)) > 1 {
		t.Fatal("left edges differ", worker, background, build, process)
	}
	if background.Y >= worker.Y || math.Abs(float64(process.Y-build.Y-deviceInfoRowHeight)) > 1 {
		t.Fatal("setting row rhythm differs", worker, background, build, process)
	}
	m.DeviceStates["local"].WorkerService.Build.Managed = true
	v.Sync()
	ui.Advance(time.Second)
	if !ui.HasText("由系统托管") || ui.HasText("独立运行") {
		t.Fatal("running process did not refresh", ui.Texts())
	}
}

func TestWorkerStatusStaysWithIdentityInsteadOfFloatingInControlColumn(t *testing.T) {
	v := New(deviceUIModel(), nil, "")
	v.devices = true
	v.deviceSelected = "local"
	v.deviceTab = "settings"
	ui := n.NewTester(v.View, 1100, 820)
	v.Sync()
	ui.Advance(time.Second)
	name, _ := ui.Find("Shioji worker")
	status, ok := ui.Find("已就绪")
	if !ok {
		t.Fatal("worker state missing")
	}
	gap := status.X - name.X - name.W
	if gap < 7 || gap > 12 {
		t.Fatal("worker status detached from identity", name, status, gap)
	}
	action, _ := ui.Find("检查执行服务更新")
	if action.X <= status.X+status.W {
		t.Fatal("update action overlaps state")
	}
}

func TestDeviceStorageUsesBorderlessRows(t *testing.T) {
	for _, dark := range []bool{false, true} {
		m := deviceUIModel()
		state := m.DeviceStates["air"]
		v := New(m, nil, "")
		ui := n.NewTester(func() { v.deviceStorage(n.Current().Theme(), "air", state) }, 824, 400)
		ui.SetDark(dark)
		ui.Advance(time.Second)
		im := ui.Image()
		first, ok := ui.Find("会话与附件")
		last, found := ui.Find("历史日志")
		if !ok || !found {
			t.Fatal("missing device storage settings", ui.Texts())
		}
		// The space between labels and trailing values must stay clear throughout the usage list.
		const x = 520
		bg := im.RGBAAt(x, int(first.Y))
		for y := int(first.Y); y < int(last.Y+last.H+deviceInfoRowHeight/2); y++ {
			if im.RGBAAt(x, y) != bg {
				t.Fatalf("unexpected storage divider at y=%d (dark=%v)", y, dark)
			}
		}
		ui.Close()
	}
}

func TestDevicePreferencesStayTogetherBelowConnectionDiagram(t *testing.T) {
	for _, width := range []float32{600, 900, 1240} {
		v := readyDeviceSceneView()
		const id = "8fe673c4-d596-4fbe-a05b-c9721583b83a"
		v.Model.Connections[0].DeviceID = id
		state := v.Model.DeviceStates["air"]
		state.Snapshot.DeviceID = id
		state.WorkerMinor = 40
		state.Snapshot.ArchivePolicy = &domain.ArchivePolicy{DeviceID: id, Days: 14, Revision: 1}
		ui := n.NewTester(v.View, width, 1140)
		ui.Advance(time.Second)
		find := func(label string) n.Rect {
			t.Helper()
			r, ok := ui.Find(label)
			if !ok {
				t.Fatal("missing device setting", label, ui.Texts())
			}
			return r
		}
		status, identity, add := find("设备已就绪"), find(id), find("添加连接路径")
		if identity.X <= status.X+status.W || identity.X+identity.W > add.X || math.Abs(float64(identity.Y+identity.H/2-status.Y-status.H/2)) > 1 {
			t.Fatal("device identity must fit the status row", width, status, identity, add)
		}
		general := find("设备常规区域")
		last := general.Y
		for _, label := range []string{"允许通过这台 Mac 中转", "登录后启动服务", "归档保留期"} {
			r := find(label)
			if r.Y < last || r.Y+r.H > general.Y+general.H {
				t.Fatal("setting outside general or out of order", label, r, general)
			}
			last = r.Y + r.H
		}
		ui.Close()
	}
}
