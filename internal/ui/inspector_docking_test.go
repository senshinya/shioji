package ui

import (
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"path/filepath"
	"shioji/internal/app"
	"shioji/internal/domain"
	"testing"
	"time"
)

func dockingUI(t *testing.T) (*View, *n.Tester) {
	t.Helper()
	m := layoutModel()
	m.Inspectors["s"] = true
	m.InspectorWidth = 360
	m.Drafts["session:s"] = "keep draft"
	d := m.Details["s"]
	d.Plan = &domain.Plan{TurnID: "t", Steps: []domain.PlanStep{{Text: "接入任务事件", Status: "running"}}}
	m.Details["s"] = d
	v := New(m, nil, "")
	s := v.changesFor("s")
	s.load = changesLoaded
	s.selectFile("main.go")
	s.Files = []domain.ChangedFile{{Path: "main.go"}}
	s.receiveFile(domain.FileVersions{Path: "main.go", Old: "old\n", New: "new\n"})
	s.Diff = &editor.DiffState{Old: editor.NewBuffer("old\n"), New: editor.NewBuffer("new\n"), Layout: editor.DiffUnified}
	return v, n.NewTester(v.View, 1440, 900)
}

func mergeTaskTab(t *testing.T, ui *n.Tester) {
	t.Helper()
	task, ok := ui.Find("Todo")
	if !ok {
		t.Fatal("task icon missing")
	}
	// The fixed top-left icon stays available while a file diff is open.
	pane, _ := ui.Find("更改侧栏")
	ui.Press(task.X+task.W/2, task.Y+task.H/2)
	ui.Move(pane.X+26, 24)
	ui.Release(pane.X+26, 24)
	ui.Advance(300 * time.Millisecond)
}

func TestInspectorTabContextMenuWorksWithTheKeyboard(t *testing.T) {
	v, ui := dockingUI(t)
	if err := ui.Click("Todo"); err != nil {
		t.Fatal(err)
	}
	ui.Key(n.Shift, n.KeyF10)
	if err := ui.ChooseMenuItem("合并到同一标签组"); err != nil {
		t.Fatal(err, ui.Menu())
	}
	ui.Advance(time.Second)
	if !v.Model.InspectorLayout.Joined || !ui.Focused("Todo") {
		t.Fatal("keyboard merge lost the layout or the selected tab's focus")
	}
	ui.Key(n.Shift, n.KeyF10)
	if err := ui.ChooseMenuItem("拆分到下方"); err != nil {
		t.Fatal(err, ui.Menu())
	}
	ui.Advance(time.Second)
	if v.Model.InspectorLayout.Joined || !ui.Focused("Todo") || v.changesFor("s").Path != "main.go" || v.Model.Drafts["session:s"] != "keep draft" {
		t.Fatal("keyboard split lost the file, the draft, or the tab's focus")
	}
}

func TestWorkInspectorCanMoveAndMergeTabsFromTheKeyboard(t *testing.T) {
	v, ui := dockingUI(t)
	v.Model.InspectorLayout.Groups = []app.InspectorGroup{
		{Views: []string{"changes", "agents"}, Selected: "changes"},
		{Views: []string{"tasks", "background"}, Selected: "tasks"},
	}
	ui.Advance(time.Second)
	for i := 0; i < 64 && !ui.Focused("Todo"); i++ {
		ui.Key(0, n.KeyTab)
	}
	choose := func(label string) {
		t.Helper()
		if !ui.Focused("Todo") {
			rect, _ := ui.Find("Todo")
			t.Fatalf("task tab is not focused before %s: %v %v", label, rect, ui.Texts())
		}
		ui.Key(n.Shift, n.KeyF10)
		if err := ui.ChooseMenuItem(label); err != nil {
			t.Fatal(err, ui.Menu())
		}
		ui.Advance(time.Second)
		if !ui.Focused("Todo") {
			t.Fatal("layout command did not keep focus on the moved tab")
		}
	}
	choose("移到另一标签组")
	groups := v.Model.InspectorLayout.Groups
	if len(groups) != 2 || groups[0].Selected != "tasks" || len(groups[1].Views) != 1 {
		t.Fatal(groups)
	}
	choose("合并到同一标签组")
	if groups = v.Model.InspectorLayout.Groups; len(groups) != 1 || len(groups[0].Views) != 4 {
		t.Fatal(groups)
	}
	choose("拆分到下方")
	if groups = v.Model.InspectorLayout.Groups; len(groups) != 2 || groups[1].Selected != "tasks" || v.changesFor("s").Path != "main.go" {
		t.Fatal("split lost the existing file selection", groups)
	}
}

func TestInspectorDragMergesWithoutLosingFileOrComposer(t *testing.T) {
	v, ui := dockingUI(t)
	mergeTaskTab(t, ui)
	tasks, ok := ui.Find("Todo 面板")
	if !ok || tasks.H != 900 {
		t.Fatal("dropping task icon next to Diff did not merge", tasks)
	}
	if _, ok := ui.Find("调整侧栏分区高度"); ok {
		t.Fatal("merged group still has horizontal splitter")
	}
	if err := ui.Click("文件更改"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(300 * time.Millisecond)
	if _, ok := ui.Find("返回更改列表"); !ok {
		t.Fatal("merged tab switch lost selected diff")
	}
	if v.changesFor("s").Path != "main.go" || v.Model.Drafts["session:s"] != "keep draft" {
		t.Fatal("docking changed file or composer")
	}
}

func TestInspectorDropPreviewCommitsOnlyOnRelease(t *testing.T) {
	_, ui := dockingUI(t)
	mergeTaskTab(t, ui)
	tab, ok := ui.Find("文件更改")
	if !ok {
		t.Fatal("merged Diff icon missing")
	}
	pane, _ := ui.Find("更改侧栏")
	x, y := pane.X+pane.W/2, float32(850)
	ui.Press(tab.X+tab.W/2, tab.Y+tab.H/2)
	ui.Move(x, y)
	ui.Advance(100 * time.Millisecond)
	preview, ok := ui.Find("下方分屏预览")
	if !ok || preview.Y < 450 || preview.X < pane.X {
		t.Fatal("bottom docking preview missing", preview)
	}
	if tasks, _ := ui.Find("Todo 面板"); tasks.H != 900 {
		t.Fatal("preview mutates layout before release", tasks)
	}
	ui.Release(x, y)
	ui.Advance(300 * time.Millisecond)
	tasks, _ := ui.Find("Todo 面板")
	diff, _ := ui.Find("文件更改区域")
	if tasks.Y != 0 || tasks.H != 450 || diff.Y != 450 || diff.H != 450 {
		t.Fatal("dragged Diff did not move to lower split", tasks, diff)
	}
	if _, ok := ui.Find("下方分屏预览"); ok {
		t.Fatal("preview remains after drop")
	}
}

func TestInspectorDragEscapeAndOutsideReleaseKeepLayout(t *testing.T) {
	for _, escape := range []bool{true, false} {
		_, ui := dockingUI(t)
		mergeTaskTab(t, ui)
		tab, ok := ui.Find("文件更改")
		if !ok {
			t.Fatal("merged Diff icon missing")
		}
		pane, _ := ui.Find("更改侧栏")
		ui.Press(tab.X+tab.W/2, tab.Y+tab.H/2)
		ui.Move(pane.X+100, 850)
		ui.Advance(100 * time.Millisecond)
		if escape {
			ui.Key(0, n.KeyEscape)
		} else {
			ui.Move(500, 500)
		}
		ui.Release(500, 500)
		ui.Advance(300 * time.Millisecond)
		if tasks, _ := ui.Find("Todo 面板"); tasks.H != 900 {
			t.Fatal("cancel/outside drop changed layout", escape, tasks)
		}
		if _, ok := ui.Find("下方分屏预览"); ok {
			t.Fatal("cancel leaves preview", escape)
		}
	}
}

func TestInspectorMergedTabSelectsTasks(t *testing.T) {
	_, ui := dockingUI(t)
	mergeTaskTab(t, ui)
	ui.Click("文件更改")
	ui.Advance(300 * time.Millisecond)
	ui.Click("Todo")
	ui.Advance(300 * time.Millisecond)
	if tasks, ok := ui.Find("Todo 面板"); !ok || tasks.H != 900 {
		t.Fatal("task entry leaves merged Diff selected", tasks)
	}
}

func TestInspectorDockLayoutRestoresAfterRestart(t *testing.T) {
	for _, joined := range []bool{false, true} {
		v, ui := dockingUI(t)
		mergeTaskTab(t, ui)
		if !joined {
			tab, _ := ui.Find("文件更改")
			panel, _ := ui.Find("更改侧栏")
			ui.Press(tab.X+14, tab.Y+14)
			ui.Move(panel.X+100, 850)
			ui.Release(panel.X+100, 850)
			ui.Advance(300 * time.Millisecond)
		}
		path := filepath.Join(t.TempDir(), "client.json")
		if err := v.Model.Save(path); err != nil {
			t.Fatal(err)
		}
		restored, _ := dockingUI(t)
		if err := restored.Model.Load(path); err != nil {
			t.Fatal(err)
		}
		reopened := n.NewTester(restored.View, 1440, 900)
		tasks, ok := reopened.Find("Todo 面板")
		want := float32(450)
		if joined {
			want = 900
		}
		if !ok || tasks.H != want {
			t.Fatal("restart lost group/split layout", joined, tasks)
		}
		if !joined {
			if diff, _ := reopened.Find("文件更改区域"); diff.Y != 450 {
				t.Fatal("restart lost lower Diff", diff)
			}
		}
	}
}

func TestInspectorWithoutPlanKeepsDiffAndRestoresDockWhenPlanReturns(t *testing.T) {
	v, ui := dockingUI(t)
	mergeTaskTab(t, ui)
	d := v.Model.Details["s"]
	saved := d.Plan
	d.Plan = nil
	v.Model.Details["s"] = d
	ui.Frame()
	ui.Advance(300 * time.Millisecond)
	if diff, ok := ui.Find("文件更改区域"); !ok || diff.H != 900 {
		t.Fatal("absent plan hides Diff", diff)
	}
	d.Plan = saved
	v.Model.Details["s"] = d
	ui.Frame()
	ui.Advance(300 * time.Millisecond)
	if tasks, ok := ui.Find("Todo 面板"); !ok || tasks.H != 900 {
		t.Fatal("plan arrival loses merged selection", tasks)
	}
}

func TestInspectorMergedTabsKeepKeyboardSelection(t *testing.T) {
	_, ui := dockingUI(t)
	mergeTaskTab(t, ui)
	ui.Click("Todo")
	ui.Key(0, n.KeyLeft)
	ui.Advance(300 * time.Millisecond)
	if _, ok := ui.Find("返回更改列表"); !ok {
		t.Fatal("keyboard arrow cannot select merged Diff")
	}
	ui.Key(0, n.KeyRight)
	ui.Advance(300 * time.Millisecond)
	if tasks, ok := ui.Find("Todo 面板"); !ok || tasks.H != 900 {
		t.Fatal("keyboard arrow cannot select merged task", tasks)
	}
}

func TestInspectorDockRespectsReducedMotion(t *testing.T) {
	_, ui := dockingUI(t)
	ui.SetPreferences(n.Preferences{ReduceMotion: true})
	tab, _ := ui.Find("Todo")
	pane, _ := ui.Find("更改侧栏")
	ui.Press(tab.X+14, tab.Y+14)
	ui.Move(pane.X+26, 24)
	ui.Release(pane.X+26, 24)
	ui.Frame()
	if tasks, ok := ui.Find("Todo 面板"); !ok || tasks.H != 900 {
		t.Fatal("reduced-motion merge animates geometry", tasks)
	}
	tab, _ = ui.Find("文件更改")
	ui.Press(tab.X+14, tab.Y+14)
	ui.Move(pane.X+100, 850)
	ui.Release(pane.X+100, 850)
	ui.Frame()
	if diff, ok := ui.Find("文件更改区域"); !ok || diff.Y != 450 || diff.H != 450 {
		t.Fatal("reduced-motion split animates geometry", diff)
	}
}

func TestInspectorNewSplitUsesHalfHeightForPreviewAndDrop(t *testing.T) {
	v, ui := dockingUI(t)
	// A previous custom size must not make the next newly created split tiny.
	v.Model.InspectorSplitHeight = 200
	ui.Frame()
	mergeTaskTab(t, ui)
	tab, _ := ui.Find("文件更改")
	pane, _ := ui.Find("更改侧栏")
	ui.Press(tab.X+14, tab.Y+14)
	ui.Move(pane.X+100, 850)
	ui.Advance(120 * time.Millisecond)
	preview, ok := ui.Find("下方分屏预览")
	if !ok || preview.Y != 456 || preview.H != 438 {
		t.Fatal("new split preview is not half-height", preview)
	}
	ui.Release(pane.X+100, 850)
	ui.Advance(300 * time.Millisecond)
	tasks, _ := ui.Find("Todo 面板")
	diff, _ := ui.Find("文件更改区域")
	if tasks.H != 450 || diff.Y != 450 || diff.H != 450 {
		t.Fatal("new split is not half-height", tasks, diff)
	}
}

func TestWorkInspectorDragReordersTabsWithinGroupAndAcrossGroups(t *testing.T) {
	v, ui := sessionWorkFixture(t)
	v.Model.InspectorLayout.Groups = []app.InspectorGroup{
		{Views: []string{"changes", "agents"}, Selected: "changes"},
		{Views: []string{"tasks", "background"}, Selected: "tasks"},
	}
	ui.Frame()
	ui.Advance(time.Second)

	changesBefore, ok := ui.Find("更改")
	if !ok {
		t.Fatal("missing 更改 tab")
	}
	agentsBefore, ok := ui.Find("子 Agent")
	if !ok {
		t.Fatal("missing 子 Agent tab")
	}
	if !(changesBefore.X < agentsBefore.X) {
		t.Fatalf("expected 更改 left of 子 Agent, got %v %v", changesBefore, agentsBefore)
	}

	// Dragging 子 Agent over 更改 previews the swap without mutating layout, and Escape cancels it.
	ui.Press(agentsBefore.X+agentsBefore.W/2, agentsBefore.Y+agentsBefore.H/2)
	ui.Move(changesBefore.X+4, changesBefore.Y+changesBefore.H/2)
	ui.Advance(220 * time.Millisecond)
	saveNativeSkillImage(t, ui, "work-reorder-drag.png")
	if got := v.Model.InspectorLayout.Groups[0].Views; got[0] != "changes" || got[1] != "agents" {
		t.Fatalf("drag preview mutated layout before release: %v", got)
	}
	if previewChanges, _ := ui.Find("更改"); !(previewChanges.X > changesBefore.X+10) {
		t.Fatalf("expected 更改 to slide right during reorder preview: before=%v preview=%v", changesBefore, previewChanges)
	}
	ui.Key(0, n.KeyEscape)
	ui.Release(changesBefore.X+4, changesBefore.Y+changesBefore.H/2)
	ui.Advance(300 * time.Millisecond)
	if got := v.Model.InspectorLayout.Groups[0].Views; got[0] != "changes" || got[1] != "agents" {
		t.Fatalf("escape should keep original tab order: %v", got)
	}

	// Commit same-group reorder: move 子 Agent before 更改, preserving active selection ("changes").
	ui.Press(agentsBefore.X+agentsBefore.W/2, agentsBefore.Y+agentsBefore.H/2)
	ui.Move(changesBefore.X+4, changesBefore.Y+changesBefore.H/2)
	ui.Release(changesBefore.X+4, changesBefore.Y+changesBefore.H/2)
	ui.Advance(300 * time.Millisecond)
	if got := v.Model.InspectorLayout.Groups[0]; len(got.Views) != 2 || got.Views[0] != "agents" || got.Views[1] != "changes" || got.Selected != "changes" {
		t.Fatalf("same-group reorder failed: %+v", got)
	}
	agentsAfter, _ := ui.Find("子 Agent")
	changesAfter, _ := ui.Find("更改")
	if !(agentsAfter.X < changesAfter.X) {
		t.Fatalf("reordered tabs did not move visually: agents=%v changes=%v", agentsAfter, changesAfter)
	}

	// Cross-group drop to the left of the first tab inserts at index 0.
	todoTab, ok := ui.Find("Todo")
	if !ok {
		t.Fatal("missing Todo tab")
	}
	ui.Press(todoTab.X+todoTab.W/2, todoTab.Y+todoTab.H/2)
	ui.Move(agentsAfter.X+4, agentsAfter.Y+agentsAfter.H/2)
	ui.Release(agentsAfter.X+4, agentsAfter.Y+agentsAfter.H/2)
	ui.Advance(300 * time.Millisecond)
	if got := v.Model.InspectorLayout.Groups[0]; len(got.Views) != 3 || got.Views[0] != "tasks" || got.Views[1] != "agents" || got.Views[2] != "changes" || got.Selected != "tasks" {
		t.Fatalf("cross-group insert before first tab failed: %+v", got)
	}

	// Merge the remaining tab and reorder across a 4-tab merged bar.
	bgTab, ok := ui.Find("后台任务")
	if !ok {
		t.Fatal("missing 后台任务 tab")
	}
	headerChanges, _ := ui.Find("更改")
	ui.Press(bgTab.X+bgTab.W/2, bgTab.Y+bgTab.H/2)
	ui.Move(headerChanges.X+headerChanges.W+20, headerChanges.Y+headerChanges.H/2)
	ui.Release(headerChanges.X+headerChanges.W+20, headerChanges.Y+headerChanges.H/2)
	ui.Advance(300 * time.Millisecond)
	if got := v.Model.InspectorLayout.Groups; len(got) != 1 || len(got[0].Views) != 4 || got[0].Views[3] != "background" {
		t.Fatalf("expected 4 merged tabs with background last, got %+v", got)
	}

	// Drag 后台任务 (index 3) to index 1 (slot of 子 Agent).
	bgMerged, _ := ui.Find("后台任务")
	agentsMerged, _ := ui.Find("子 Agent")
	ui.Press(bgMerged.X+bgMerged.W/2, bgMerged.Y+bgMerged.H/2)
	ui.Move(agentsMerged.X+agentsMerged.W/2, agentsMerged.Y+agentsMerged.H/2)
	ui.Release(agentsMerged.X+agentsMerged.W/2, agentsMerged.Y+agentsMerged.H/2)
	ui.Advance(300 * time.Millisecond)
	want := []string{"tasks", "background", "agents", "changes"}
	if got := v.Model.InspectorLayout.Groups[0].Views; len(got) != 4 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] || got[3] != want[3] {
		t.Fatalf("4-tab reorder got %v, want %v", got, want)
	}

	// Reordering while Todo is hidden preserves hidden tasks in the persisted order.
	d := v.Model.Details["s"]
	savedPlan := d.Plan
	d.Plan = nil
	v.Model.Details["s"] = d
	ui.Frame()
	ui.Advance(300 * time.Millisecond)
	changesHidden, _ := ui.Find("更改")
	bgHidden, _ := ui.Find("后台任务")
	ui.Press(changesHidden.X+changesHidden.W/2, changesHidden.Y+changesHidden.H/2)
	ui.Move(bgHidden.X+4, bgHidden.Y+bgHidden.H/2)
	ui.Release(bgHidden.X+4, bgHidden.Y+bgHidden.H/2)
	ui.Advance(300 * time.Millisecond)
	d.Plan = savedPlan
	v.Model.Details["s"] = d
	ui.Frame()
	ui.Advance(300 * time.Millisecond)
	gotAfterHidden := v.Model.InspectorLayout.Groups[0].Views
	if len(gotAfterHidden) != 4 || gotAfterHidden[0] != "tasks" || gotAfterHidden[1] != "changes" || gotAfterHidden[2] != "background" || gotAfterHidden[3] != "agents" {
		t.Fatalf("reorder with hidden tasks lost or misplaced views: %v", gotAfterHidden)
	}

	// Order persists across Save/Load.
	path := filepath.Join(t.TempDir(), "client.json")
	if err := v.Model.Save(path); err != nil {
		t.Fatal(err)
	}
	restored, _ := sessionWorkFixture(t)
	if err := restored.Model.Load(path); err != nil {
		t.Fatal(err)
	}
	reopened := n.NewTester(restored.View, 1440, 900)
	reopened.Advance(300 * time.Millisecond)
	t0, _ := reopened.Find("Todo")
	t1, _ := reopened.Find("更改")
	t2, _ := reopened.Find("后台任务")
	t3, _ := reopened.Find("子 Agent")
	if !(t0.X < t1.X && t1.X < t2.X && t2.X < t3.X) {
		t.Fatalf("reopened tab order mismatch: %v %v %v %v", t0, t1, t2, t3)
	}
}

func TestInspectorMergedTabsDragReorderAndMergeBeforeFirst(t *testing.T) {
	v, ui := dockingUI(t)
	diffBefore, ok := ui.Find("文件更改")
	if !ok {
		t.Fatal("missing 文件更改 tab")
	}
	todoBefore, ok := ui.Find("Todo")
	if !ok {
		t.Fatal("missing Todo tab")
	}

	// Merge Todo BEFORE 文件更改 by dropping on the left half of 文件更改.
	ui.Press(todoBefore.X+todoBefore.W/2, todoBefore.Y+todoBefore.H/2)
	ui.Move(diffBefore.X+4, diffBefore.Y+diffBefore.H/2)
	ui.Release(diffBefore.X+4, diffBefore.Y+diffBefore.H/2)
	ui.Advance(300 * time.Millisecond)
	if !v.Model.InspectorLayout.Joined || v.Model.InspectorLayout.First != "tasks" || v.Model.InspectorLayout.Selected != "tasks" {
		t.Fatalf("merge before first tab failed: %+v", v.Model.InspectorLayout)
	}
	todoMerged, _ := ui.Find("Todo")
	diffMerged, _ := ui.Find("文件更改")
	if !(todoMerged.X < diffMerged.X) {
		t.Fatalf("expected Todo left of 文件更改 after left-side merge: todo=%v diff=%v", todoMerged, diffMerged)
	}

	// Reorder inside the merged 2-tab bar: drag 文件更改 before Todo.
	ui.Press(diffMerged.X+diffMerged.W/2, diffMerged.Y+diffMerged.H/2)
	ui.Move(todoMerged.X+4, todoMerged.Y+todoMerged.H/2)
	ui.Advance(220 * time.Millisecond)
	if v.Model.InspectorLayout.First != "tasks" {
		t.Fatalf("preview mutated layout before release: %+v", v.Model.InspectorLayout)
	}
	if previewTodo, _ := ui.Find("Todo"); !(previewTodo.X > todoMerged.X+10) {
		t.Fatalf("expected Todo to slide right during reorder preview: before=%v preview=%v", todoMerged, previewTodo)
	}
	ui.Release(todoMerged.X+4, todoMerged.Y+todoMerged.H/2)
	ui.Advance(300 * time.Millisecond)
	if !v.Model.InspectorLayout.Joined || v.Model.InspectorLayout.First != "changes" || v.Model.InspectorLayout.Selected != "tasks" {
		t.Fatalf("merged 2-tab reorder failed: %+v", v.Model.InspectorLayout)
	}
	diffAfter, _ := ui.Find("文件更改")
	todoAfter, _ := ui.Find("Todo")
	if !(diffAfter.X < todoAfter.X) {
		t.Fatalf("expected 文件更改 left of Todo after reorder: diff=%v todo=%v", diffAfter, todoAfter)
	}

	// Drag 文件更改 back to the right of Todo.
	ui.Press(diffAfter.X+diffAfter.W/2, diffAfter.Y+diffAfter.H/2)
	ui.Move(todoAfter.X+todoAfter.W/2, todoAfter.Y+todoAfter.H/2)
	ui.Release(todoAfter.X+todoAfter.W/2, todoAfter.Y+todoAfter.H/2)
	ui.Advance(300 * time.Millisecond)
	if v.Model.InspectorLayout.First != "tasks" {
		t.Fatalf("dragging first tab right did not reorder: %+v", v.Model.InspectorLayout)
	}
}
