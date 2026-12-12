package ui

import (
	"encoding/json"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"math"
	"path/filepath"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"testing"
	"time"
)

func TestFileDiffReplacesListInsideSingleInspector(t *testing.T) {
	m := layoutModel()
	m.Inspectors["s"] = true
	v := New(m, app.NewController(""), "")
	state := v.changesFor("s")
	state.load = changesLoaded
	state.Updated = time.Now()
	state.Files = []domain.ChangedFile{{Path: "main.go"}}
	ui := n.NewTester(v.View, 1440, 900)
	before, _ := ui.Find("更改侧栏")
	history, _ := ui.Find("对话记录")
	ui.Click("查看文件:main.go")
	var file app.Job
	for len(v.Controller.Jobs) > 0 {
		job := <-v.Controller.Jobs
		if job.Method == "git.file" {
			file = job
		}
	}
	if file.Apply == nil {
		t.Fatal("file selection did not request a diff")
	}
	body, _ := json.Marshal(domain.FileVersions{Path: "main.go", Old: "old\n", New: "new\n"})
	file.Apply(m, body, nil)
	v.Sync()
	ui.Frame()
	ui.Advance(250 * time.Millisecond)
	panel, _ := ui.Find("更改侧栏")
	diff, ok := ui.Find("原生文件差异")
	afterHistory, _ := ui.Find("对话记录")
	if !ok || panel != before || afterHistory != history || diff.X < panel.X || diff.X+diff.W > panel.X+panel.W {
		t.Fatal("diff does not replace list within the same panel", before, panel, history, afterHistory, diff)
	}
	if _, extra := ui.Find("文件差异阅读器"); extra {
		t.Fatal("opening a file creates a second sidebar")
	}
	if list, ok := ui.Find("查看文件:main.go"); !ok || list.X < panel.X || list.X+list.W > panel.X+panel.W {
		t.Fatal("changes list is not retained underneath the file view", panel, list)
	}
	if err := ui.Click("返回更改列表"); err != nil {
		t.Fatal(err)
	}
	ui.Frame()
	if _, ok := ui.Find("查看文件:main.go"); !ok {
		t.Fatal("Back did not restore the global changes list")
	}
	if got, _ := ui.Find("更改侧栏"); got != before {
		t.Fatal("Back changed inspector width", before, got)
	}
}

func TestFileDiffSlidesFromRightWithoutMovingInspector(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		m := layoutModel()
		m.Inspectors["s"] = true
		m.InspectorWidth = 500
		v := New(m, nil, "")
		state := v.changesFor("s")
		state.load = changesLoaded
		state.Files = []domain.ChangedFile{{Path: "main.go"}, {Path: "README.md"}}
		state.Versions = domain.FileVersions{Path: "file.go", Old: "old\n", New: "new\n"}
		state.Diff = &editor.DiffState{Old: editor.NewBuffer("old\n"), New: editor.NewBuffer("new\n"), Layout: editor.DiffUnified}
		ui := n.NewTester(v.View, 1440, 900)
		ui.SetPreferences(n.Preferences{ReduceMotion: reduced})
		panel, _ := ui.Find("更改侧栏")
		refresh, _ := ui.Find("刷新更改")
		close, _ := ui.Find("关闭更改侧栏")
		list, _ := ui.Find("查看文件:main.go")
		state.selectFile("file.go")
		v.bumpChanges(state)
		v.Sync()
		ui.Frame()
		ui.Advance(80 * time.Millisecond)
		diff, ok := ui.Find("原生文件差异")
		if !ok || !reduced && (diff.X <= panel.X || diff.X >= panel.X+panel.W) || reduced && diff.X != panel.X {
			t.Fatal("file diff did not slide in from right / honor Reduce Motion", reduced, panel, diff)
		}
		back, _ := ui.Find("返回更改列表")
		if got, _ := ui.Find("刷新更改"); got != refresh {
			t.Fatal("refresh moves with file content", refresh, got)
		}
		if got, _ := ui.Find("关闭更改侧栏"); got != close {
			t.Fatal("close moves with file content", close, got)
		}
		if got, ok := ui.Find("查看文件:main.go"); !ok || got != list {
			t.Fatal("original changes list disappears on file selection", list, got)
		}
		if math.Abs(float64(back.X-diff.X-12)) > 1 {
			t.Fatal("file header does not move with diff body", back, diff)
		}
		ui.Advance(300 * time.Millisecond)
		diff, _ = ui.Find("原生文件差异")
		if diff.X != panel.X || diff.W != panel.W {
			t.Fatal("file diff did not fill inspector", panel, diff)
		}
		x, y := int(panel.X+panel.W-10), int(diff.Y+10)
		filePixel := ui.Image().RGBAAt(x, y)
		ui.Click("返回更改列表")
		ui.Advance(80 * time.Millisecond)
		if got, _ := ui.Find("更改侧栏"); got != panel {
			t.Fatal("Back moved inspector", got, panel)
		}
		movingFrame := ui.Image()
		movingPixel := movingFrame.RGBAAt(x, y)
		if !reduced {
			for px := int(panel.X + panel.W - 45); px < int(panel.X+panel.W-10); px++ {
				for py := int(diff.Y + 5); py < int(diff.Y+18); py++ {
					if got := movingFrame.RGBAAt(px, py); got != filePixel {
						t.Fatal("restored list paints over departing diff", px, py, got, filePixel)
					}
				}
			}
		}
		ui.Advance(300 * time.Millisecond)
		listPixel := ui.Image().RGBAAt(x, y)
		if !reduced && (movingPixel != filePixel || movingPixel == listPixel) {
			t.Fatal("file diff disappears or fades instead of sliding out to right", filePixel, movingPixel, listPixel)
		}
	}
}

func TestInspectorDividerTracksDragAndPersistsWidth(t *testing.T) {
	m := layoutModel()
	m.Inspectors["s"] = true
	m.Drafts["session:s"] = "keep draft"
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1440, 900)
	before, _ := ui.Find("更改侧栏")
	grip, ok := ui.Find("调整右侧栏宽度")
	if !ok {
		t.Fatal("inspector has no resize handle")
	}
	x, y := grip.X+grip.W/2, grip.Y+100
	ui.Press(n.Point{X: x, Y: y}, 0)
	ui.MoveTo(n.Point{X: x - 150, Y: y})
	v.Sync()
	ui.Frame()
	during, _ := ui.Find("更改侧栏")
	if math.Abs(float64(during.W-before.W-150)) > 1 {
		t.Fatal("inspector does not follow the divider while dragging", before, during)
	}
	ui.Release(n.Point{X: x - 150, Y: y})
	ui.Advance(250 * time.Millisecond)
	history, _ := ui.Find("对话记录")
	if history.X+history.W > during.X+.5 {
		t.Fatal("resized inspector overlaps conversation", history, during)
	}
	if m.Drafts["session:s"] != "keep draft" {
		t.Fatal("resizing changes composer draft")
	}
	path := filepath.Join(t.TempDir(), "state.json")
	if err := m.Save(path); err != nil {
		t.Fatal(err)
	}
	restored := layoutModel()
	if err := restored.Load(path); err != nil {
		t.Fatal(err)
	}
	restored.SessionID = "s"
	reopened := n.NewTester(New(restored, nil, "").View, 1440, 900)
	panel, _ := reopened.Find("更改侧栏")
	if math.Abs(float64(panel.W-during.W)) > .5 {
		t.Fatal("inspector width does not survive reopening", during, panel)
	}
}

func TestInspectorResizeBoundsInListAndFileViews(t *testing.T) {
	for _, layout := range []struct {
		width int
		limit float32
	}{
		{850, 610}, // Compact drawer leaves navigation uncovered.
		{900, 316}, // Docked inspector leaves a 360-point conversation.
		{1100, 504},
		{1440, 824},
	} {
		for _, file := range []bool{false, true} {
			m := layoutModel()
			m.Inspectors["s"] = true
			v := New(m, nil, "")
			if file {
				v.changesFor("s").selectFile("main.go")
			}
			ui := n.NewTester(v.View, float32(layout.width), 900)
			grip, _ := ui.Find("调整右侧栏宽度")
			x, y := grip.X+3, grip.Y+100
			ui.Press(n.Point{X: x, Y: y}, 0)
			ui.MoveTo(n.Point{X: x - 2000, Y: y})
			ui.Release(n.Point{X: x - 2000, Y: y})
			v.Sync()
			ui.Advance(250 * time.Millisecond)
			panel, _ := ui.Find("更改侧栏")
			if panel.W != layout.limit {
				t.Fatal("resize did not stop at the available width", layout.width, file, panel)
			}
			grip, _ = ui.Find("调整右侧栏宽度")
			x = grip.X + 3
			ui.Press(n.Point{X: x, Y: y}, 0)
			ui.MoveTo(n.Point{X: x + 2000, Y: y})
			ui.Release(n.Point{X: x + 2000, Y: y})
			ui.Advance(250 * time.Millisecond)
			panel, _ = ui.Find("更改侧栏")
			if panel.W != inspectorMinWidth {
				t.Fatal("resize lost minimum readable width", layout.width, file, panel)
			}
		}
	}
}

func TestSidebarAndInspectorMinWidthHeaderButtonsUnclipped(t *testing.T) {
	m := layoutModel()
	minor := max(protocol.WorkspaceFilesMinor, protocol.ArtideckMinor)
	m.WorkerMinor = minor
	m.DeviceStates = map[string]*app.DeviceState{"local": {Connected: true, WorkerMinor: minor}}
	m.SidebarWidth = sidebarMinWidth
	m.InspectorWidth = inspectorMinWidth
	m.Inspectors["s"] = true
	d := m.Details["s"]
	d.Plan = &domain.Plan{
		TurnID: "t1",
		Steps:  []domain.PlanStep{{Text: "检查侧栏顶部按钮", Status: "in_progress"}},
	}
	m.Details["s"] = d

	ui := n.NewTester(New(m, nil, "").View, 1280, 900)
	ui.Advance(400 * time.Millisecond)

	mustFind := func(label string) n.Rect {
		t.Helper()
		r, ok := ui.Find(label)
		if !ok {
			t.Fatalf("missing %q", label)
		}
		return r
	}

	// Left sidebar at sidebarMinWidth: all 5 topbar buttons remain full size, clear traffic lights,
	// keep separation between left/right groups, and stay inside symmetric right outer margin.
	leftButtons := []string{"收起侧栏", "后退", "前进", "搜索", "新建会话"}
	leftRects := make([]n.Rect, len(leftButtons))
	for i, label := range leftButtons {
		r := mustFind(label)
		if r.W != toolbarActionSize || r.H != toolbarActionSize {
			t.Fatalf("left sidebar button %q squeezed/clipped: %+v", label, r)
		}
		leftRects[i] = r
	}
	if leftRects[0].X < 68 {
		t.Fatalf("left sidebar collapse button overlaps traffic lights: %+v", leftRects[0])
	}
	for i := 1; i < len(leftRects); i++ {
		if leftRects[i].X < leftRects[i-1].X+leftRects[i-1].W {
			t.Fatalf("left sidebar buttons %q and %q overlap: %+v vs %+v", leftButtons[i-1], leftButtons[i], leftRects[i-1], leftRects[i])
		}
	}
	if leftRects[3].X <= leftRects[2].X+leftRects[2].W {
		t.Fatalf("left sidebar left/right button groups touch: %+v vs %+v", leftRects[2], leftRects[3])
	}
	if wantRight := sidebarMinWidth - 1 - sidebarTrailingInset; leftRects[4].X+leftRects[4].W != wantRight {
		t.Fatalf("left sidebar rightmost button right edge = %.1f, want %.1f", leftRects[4].X+leftRects[4].W, wantRight)
	}

	// Right inspector at inspectorMinWidth with all 7 tabs (including Artideck) and all 3 action buttons visible:
	// none of the buttons may be clipped, squeezed, or pushed into the right edge.
	panel := mustFind("更改侧栏")
	if panel.W != inspectorMinWidth {
		t.Fatalf("inspector width = %.1f, want %d", panel.W, inspectorMinWidth)
	}
	inspButtons := []string{"更改", "文件", "Todo", "子 Agent", "后台任务", "终端", "Artideck", "刷新更改", "临时放大宽度", "关闭更改侧栏"}
	inspRects := make([]n.Rect, len(inspButtons))
	for i, label := range inspButtons {
		r := mustFind(label)
		if r.W != toolbarActionSize || r.H != toolbarActionSize {
			t.Fatalf("inspector header button %q squeezed/clipped: %+v (panel=%+v)", label, r, panel)
		}
		if r.X < panel.X || r.X+r.W > panel.X+panel.W-12+.5 {
			t.Fatalf("inspector header button %q overflows panel margin: %+v (panel=%+v)", label, r, panel)
		}
		inspRects[i] = r
	}
	for i := 1; i < len(inspRects); i++ {
		if inspRects[i].X < inspRects[i-1].X+inspRects[i-1].W {
			t.Fatalf("inspector header buttons %q and %q overlap: %+v vs %+v", inspButtons[i-1], inspButtons[i], inspRects[i-1], inspRects[i])
		}
	}
	if inspRects[7].X-inspRects[6].X-inspRects[6].W < 12 {
		t.Fatalf("inspector header tab group and action group too close: %+v vs %+v", inspRects[6], inspRects[7])
	}

	// Switching to the files tab must reuse the single header refresh button instead of rendering a duplicate one.
	if err := ui.Click("文件"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(300 * time.Millisecond)
	refresh := mustFind("刷新文件树")
	if _, dup := ui.Find("刷新更改"); dup {
		t.Fatal("header kept a duplicate 刷新更改 button on the files tab")
	}
	filter := mustFind("筛选工作区文件")
	if refresh.Y >= filter.Y {
		t.Fatalf("files refresh button should live in the header above the filter input: refresh=%+v filter=%+v", refresh, filter)
	}
	if filter.X+filter.W < panel.X+panel.W-16 {
		t.Fatalf("filter input should span full width without a duplicate refresh button: filter=%+v panel=%+v", filter, panel)
	}
}
