package ui

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
	"shioji/internal/portforward"
	"shioji/internal/protocol"
)

func TestInspectorFilesViewerSlidesInWithPoseTransition(t *testing.T) {
	m := layoutModel()
	m.WorkerMinor = protocol.WorkspaceFilesMinor
	m.Inspectors["s"] = true
	m.InspectorLayout.Selected = "files"
	v := New(m, nil, "")
	state := v.changesFor("s")
	state.FilesBrowser = &workspaceFilesState{
		Dirs: map[string][]protocol.WorkspaceFileEntry{
			"": {{Name: "main.go", Path: "main.go"}},
		},
	}

	tester := n.NewTester(v.View, 1280, 800)
	v.Sync()
	tester.Advance(time.Second)

	state.FilesBrowser.SelectedPath = "main.go"
	state.FilesBrowser.ViewerContent = &protocol.WorkspaceFileContent{
		Path:    "main.go",
		Content: "package main\nfunc main() {}\n",
	}
	state.FilesBrowser.bump()
	tester.Frame()
	tester.Advance(60 * time.Millisecond)

	mid, ok := tester.Find("只读文件预览")
	if !ok {
		t.Fatal("expected 只读文件预览 to mount")
	}
	if !tester.FrameRequested() {
		t.Fatalf("expected file viewer slide to be animating at 60ms, bounds=%+v", mid)
	}
	tester.Advance(300 * time.Millisecond)
	settled, ok := tester.Find("只读文件预览")
	if !ok {
		t.Fatal("expected 只读文件预览 after settling")
	}
	if settled.W <= 0 || settled.H <= 0 {
		t.Fatalf("unexpected settled viewer bounds: %+v", settled)
	}
}

func TestNarrowDeviceListDetailUsesSlideTransition(t *testing.T) {
	m := deviceUIModel()
	v := New(m, nil, "")
	v.devices = true
	v.deviceList = true
	tester := n.NewTester(v.View, 780, 680)
	v.Sync()
	tester.Advance(time.Second)

	if _, ok := tester.Find("设备列表"); !ok {
		t.Fatal("expected 设备列表 in narrow mode when deviceList=true")
	}
	if err := tester.Click("选择设备：MacBook Air"); err != nil {
		t.Fatalf("failed to select device in narrow list: %v", err)
	}
	tester.Frame()
	tester.Advance(80 * time.Millisecond)
	if !tester.FrameRequested() {
		t.Fatal("expected narrow device list -> detail slide animation to be in progress at 80ms")
	}
	tester.Advance(300 * time.Millisecond)
	if _, ok := tester.Find("返回设备列表"); !ok {
		t.Fatal("expected 返回设备列表 after detail settled")
	}
	if err := tester.Click("选择设备：MacBook Air"); err == nil {
		t.Fatal("expected underlying device list to ignore clicks while detail is open")
	}
}

func TestSidebarDaySectionCollapseAnimatesSmoothly(t *testing.T) {
	now := time.Now()
	m := groupingFixture(now)
	v := New(m, nil, "")
	tester := n.NewTester(v.View, 1280, 800)
	v.Sync()
	tester.Advance(time.Second)

	if err := tester.Click("分区：更早"); err != nil {
		t.Fatalf("failed to click 更早 heading: %v", err)
	}
	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	if !tester.FrameRequested() {
		t.Fatal("expected sidebar day-section collapse to animate at 60ms")
	}
	tester.Advance(300 * time.Millisecond)
	st := v.navVisibility["group-open:"+navigationGroupEarlier]
	if st == nil || st.To != 0 {
		t.Fatalf("expected group-open visibility state to settle at To=0, got %+v", st)
	}

	if err := tester.Click("分区：更早"); err != nil {
		t.Fatalf("failed to click 更早 heading to expand: %v", err)
	}
	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	if !tester.FrameRequested() {
		t.Fatal("expected sidebar day-section expand to animate at 60ms")
	}
	tester.Advance(300 * time.Millisecond)
	st = v.navVisibility["group-open:"+navigationGroupEarlier]
	if st == nil || st.To != 1 {
		t.Fatalf("expected group-open visibility state to settle at To=1, got %+v", st)
	}
}

func saveDesktopMotionFrame(t *testing.T, tester *n.Tester, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, tester.Image()); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestMotionContinuityDesktopRecording(t *testing.T) {
	dir := os.Getenv("SHIOJI_DESKTOP_MOTION_RECORDING_DIR")
	if dir == "" {
		t.Skip("opt-in desktop motion acceptance recording")
	}

	// 1. Desktop Main: Sidebar day-group collapse/expand + Inspector Files Viewer slide + Port Forward dialog exit
	t.Run("desktop_main", func(t *testing.T) {
		now := time.Now()
		m := groupingFixture(now)
		m.WorkerMinor = protocol.WorkspaceFilesMinor
		m.Inspectors["s-recent"] = true
		m.InspectorLayout.Selected = "files"
		m.Details["s-recent"] = domain.SessionDetail{
			Session:       m.Snapshot.Sessions[0],
			Sequence:      1,
			HistoryLoaded: true,
			History:       &domain.HistoryWindow{First: 1, Last: 2},
			Items: []domain.Item{
				{ID: "u1", Order: 1, Kind: "user", Text: "检查侧栏日分组折叠、右侧文件只读预览滑入与端口转发弹窗退场动画。", Final: true},
				{ID: "a1", Order: 2, Kind: "assistant", Text: "已完成连续动效改造：侧栏日分组平滑收起/展开，文件查看器启用 Pose 滑入，端口转发弹窗保留退场快照。", Final: true},
			},
		}
		m.PortForwards = []portforward.Mapping{
			{ID: "pf1", DeviceID: "local", Name: "这台 Mac", Target: portforward.Target{Host: "localhost", Port: 3000}, LocalPort: 3000, State: "available"},
		}
		v := New(m, nil, "")
		state := v.changesFor("s-recent")
		state.FilesBrowser = &workspaceFilesState{
			Dirs: map[string][]protocol.WorkspaceFileEntry{
				"": {
					{Name: "internal", Path: "internal", IsDir: true},
					{Name: "main.go", Path: "main.go"},
					{Name: "motion.go", Path: "motion.go"},
					{Name: "README.md", Path: "README.md"},
				},
			},
		}
		tester := n.NewTester(v.View, 1280, 800)
		tester.SetScale(2)
		v.Sync()
		tester.Advance(time.Second)

		out := filepath.Join(dir, "desktop_main")
		for frame := range 210 {
			switch frame {
			case 15:
				_ = tester.Click("分区：更早")
				tester.Frame()
			case 45:
				_ = tester.Click("分区：更早")
				tester.Frame()
			case 75:
				state.FilesBrowser.SelectedPath = "motion.go"
				state.FilesBrowser.ViewerContent = &protocol.WorkspaceFileContent{
					Path:    "motion.go",
					Content: "package ui\n\n// Smooth Pose: true slide transition for read-only viewer.\nfunc viewerSlideStyle() {\n\t// 220ms EaseOut with Clip + Fade\n}\n",
				}
				state.FilesBrowser.bump()
				tester.Frame()
			case 115:
				state.FilesBrowser.SelectedPath = ""
				state.FilesBrowser.ViewerContent = nil
				state.FilesBrowser.bump()
				tester.Frame()
			case 140:
				_ = tester.Click("端口转发")
				tester.Frame()
			case 160:
				_ = tester.Click("创建端口转发")
				tester.Frame()
			case 185:
				_ = tester.Click("取消")
				tester.Frame()
			}
			tester.Advance(time.Second / 30)
			saveDesktopMotionFrame(t, tester, filepath.Join(out, fmt.Sprintf("frame-%04d.png", frame)))
		}
	})

	// 2. Desktop Narrow Devices: list <-> detail right-edge slide transition
	t.Run("desktop_narrow_devices", func(t *testing.T) {
		m := deviceUIModel()
		v := New(m, nil, "")
		v.devices = true
		v.deviceList = true
		tester := n.NewTester(v.View, 780, 680)
		tester.SetScale(2)
		v.Sync()
		tester.Advance(time.Second)

		out := filepath.Join(dir, "desktop_narrow_devices")
		for frame := range 120 {
			switch frame {
			case 20:
				_ = tester.Click("选择设备：MacBook Air")
				tester.Frame()
			case 65:
				_ = tester.Click("返回设备列表")
				tester.Frame()
			}
			tester.Advance(time.Second / 30)
			saveDesktopMotionFrame(t, tester, filepath.Join(out, fmt.Sprintf("frame-%04d.png", frame)))
		}
	})
}
