package ui

import (
	"image"
	"math"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func testInkHorizontalMargins(img *image.RGBA, rect n.Rect, scale float32) (left, right float64, ok bool) {
	b := img.Bounds()
	x0 := max(b.Min.X, int(math.Floor(float64(rect.X*scale))))
	y0 := max(b.Min.Y, int(math.Floor(float64(rect.Y*scale))))
	x1 := min(b.Max.X, int(math.Ceil(float64((rect.X+rect.W)*scale))))
	y1 := min(b.Max.Y, int(math.Ceil(float64((rect.Y+rect.H)*scale))))
	if x1 <= x0+4 || y1 <= y0+4 {
		return 0, 0, false
	}
	ref := img.RGBAAt(x0+2, y0+2)
	minX, maxX := x1, x0
	diff := func(a, b uint8) int {
		if a > b {
			return int(a - b)
		}
		return int(b - a)
	}
	for y := y0 + 2; y < y1-2; y++ {
		for x := x0 + 2; x < x1-2; x++ {
			c := img.RGBAAt(x, y)
			if diff(c.R, ref.R)+diff(c.G, ref.G)+diff(c.B, ref.B) > 45 {
				ok = true
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
			}
		}
	}
	if !ok {
		return 0, 0, false
	}
	return float64(minX)/float64(scale) - float64(rect.X), float64(rect.X+rect.W) - float64(maxX)/float64(scale), true
}

func TestDeviceTabActionLabelIsHorizontallyCentered(t *testing.T) {
	m := deviceUIModel()
	m.ApplyDeviceUpdate("air", func(dm *app.Model) { dm.Connected = false })
	v := New(m, nil, "")
	v.devices = true
	v.deviceSelected = "air"
	ui := n.NewTester(v.View, 1100, 760)
	ui.SetScale(2)
	ui.Advance(time.Second)

	btn, ok := ui.Find("重新连接设备")
	if !ok {
		t.Fatal("missing 重新连接设备 button")
	}
	ui.Move(btn.X+btn.W/2, btn.Y+btn.H/2)
	ui.Advance(200 * time.Millisecond)

	left, right, found := testInkHorizontalMargins(ui.Image(), btn, 2)
	if !found {
		t.Fatal("no ink found inside 重新连接设备 button")
	}
	if math.Abs(left-right) > 1.5 {
		t.Fatalf("deviceTabAction label off-center inside button box: left=%.2f right=%.2f (btn=%+v)", left, right, btn)
	}
}

func TestSettingsSearchRowsAreLeftAligned(t *testing.T) {
	m := layoutModel()
	v := New(m, nil, "")
	s := NewSettings(v)
	s.query = "字体"
	ui := n.NewTester(s.View, 780, 620)
	ui.SetScale(2)
	ui.Advance(time.Second)

	row, ok := ui.Find("外观 · 界面字体")
	if !ok {
		t.Fatal("missing settings search result row")
	}
	left, _, found := testInkHorizontalMargins(ui.Image(), row, 2)
	if !found {
		t.Fatal("no ink found inside settings search row")
	}
	if left > 24 {
		t.Fatalf("settings search result appears centered instead of left-aligned: inkLeft=%.2f row=%+v", left, row)
	}
}

func TestWorkspaceFileTreeNonDirectoryAlignedWithDirectory(t *testing.T) {
	m := layoutModel()
	v := New(m, nil, "")
	st := &changesState{Path: "main.go"}
	fb := st.filesBrowser()
	fb.Root = "/repo"
	fb.Dirs[""] = []protocol.WorkspaceFileEntry{
		{Name: "internal", Path: "internal", IsDir: true},
		{Name: "main.go", Path: "main.go", IsDir: false, GitStatus: "M"},
	}
	ui := n.NewTester(func(c *n.Context) {
		th := applyAppearance(c, m.Preferences)
		n.Column(c).Fill().Children(func() {
			v.workspaceFilesView(c, th, st, 320)
		})
	}, 320, 400)
	ui.SetScale(2)
	ui.Advance(time.Second)

	dirRow, ok1 := ui.Find("internal")
	fileRow, ok2 := ui.Find("main.go")
	if !ok1 || !ok2 {
		t.Fatalf("missing rows dir=%v file=%v", ok1, ok2)
	}
	img := ui.Image()
	dirLeft, _, okDir := testInkHorizontalMargins(img, dirRow, 2)
	fileLeft, _, okFile := testInkHorizontalMargins(img, fileRow, 2)
	if !okDir || !okFile {
		t.Fatalf("missing ink in tree rows dir=%v file=%v", okDir, okFile)
	}
	// File row skips the 12px chevron so its folder/file icon starts ~18px right of dir's chevron, never ~120px.
	if fileLeft-dirLeft > 30 {
		t.Fatalf("non-directory file shifted too far right (Spacer Grow leak): dirLeft=%.2f fileLeft=%.2f", dirLeft, fileLeft)
	}
}

func TestWorktreeDaySegmentKeepsActiveLabelVisible(t *testing.T) {
	m := layoutModel()
	v := New(m, nil, "")
	ws := m.Snapshot.Workspaces[0]
	ws.Worktree = &domain.WorktreePolicy{AutoCleanup: true, IdleDays: 30, RequireMerged: true}
	v.workspaceEditor = &workspaceEditor{
		Workspace: ws,
		Worktree:  &workspaceWorktreeState{Loaded: true, Status: protocol.WorktreeStatusResult{}},
	}
	ui := n.NewTester(func(c *n.Context) {
		th := applyAppearance(c, m.Preferences)
		n.Column(c).Fill().Padding(24).Children(func() {
			v.workspaceWorktreeTab(c, th, v.workspaceEditor)
		})
	}, 700, 320)
	ui.SetScale(2)
	ui.Advance(time.Second)

	b30, ok := ui.Find("30 天")
	if !ok {
		t.Fatal("missing 30 天 segment button")
	}
	_, _, hasInk := testInkHorizontalMargins(ui.Image(), b30, 2)
	if !hasInk {
		t.Fatalf("active 30 天 segment label occluded by thumb pill (rect=%+v)", b30)
	}
}

func TestWorkerWaitingButtonsKeepGap(t *testing.T) {
	m := deviceUIModel()
	m.ApplyDeviceUpdate("local", func(dm *app.Model) {
		dm.WorkerService = &app.WorkerService{
			Build:       &domain.WorkerBuild{BuildID: "old", SafeUpdate: true, Lifecycle: 1},
			Available:   &domain.WorkerBuild{BuildID: "new", Lifecycle: 1},
			Phase:       app.WorkerWaiting,
			OperationID: "op-1",
		}
	})
	v := New(m, nil, "")
	v.devices = true
	v.deviceSelected = "local"
	v.deviceTab = "settings"
	ui := n.NewTester(v.View, 1100, 760)
	ui.Advance(time.Second)

	b1, ok1 := ui.Find("取消执行服务更新")
	b2, ok2 := ui.Find("立即更新执行服务")
	if !ok1 || !ok2 {
		t.Fatalf("missing buttons cancel=%v now=%v", ok1, ok2)
	}
	if gap := b2.X - (b1.X + b1.W); gap < 6 {
		t.Fatalf("worker waiting buttons touch each other: gap=%.2f (cancel=%+v now=%+v)", gap, b1, b2)
	}
}

func TestArchiveSearchClearButtonFitsInsideInputBorder(t *testing.T) {
	m := layoutModel()
	v := New(m, nil, "")
	v.openArchive()
	v.archive.query = "test"
	ui := n.NewTester(v.View, 1100, 760)
	ui.Advance(time.Second)

	clearBtn, ok := ui.Find("清除归档搜索")
	if !ok {
		t.Fatal("missing 清除归档搜索")
	}
	if clearBtn.H > 24 {
		t.Fatalf("archive clear button overflows 26px inner search field height: %+v", clearBtn)
	}
}
