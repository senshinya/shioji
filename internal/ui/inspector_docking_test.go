package ui

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"shioji/internal/app"
	"shioji/internal/domain"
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

func TestInspectorTabContextMenuReordersWithoutSplitting(t *testing.T) {
	v, ui := dockingUI(t)
	ui.Advance(300 * time.Millisecond)
	if _, ok := ui.Find("调整侧栏分区高度"); ok {
		t.Fatal("unified inspector should not expose upper/lower split divider")
	}
	if err := ui.RightClick("Todo"); err != nil {
		t.Fatal(err)
	}
	if err := ui.Click("左移一位"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(300 * time.Millisecond)
	views, _ := v.unifiedInspectorViews("s")
	if slices.Index(views, "tasks") != 0 {
		t.Fatalf("expected Todo reordered to index 0, got %v", views)
	}
	if _, ok := ui.Find("返回更改列表"); !ok || v.Model.Drafts["session:s"] != "keep draft" {
		t.Fatal("reordering tabs lost open file or composer draft")
	}
}

func TestInspectorDragReordersTabsAndPersistsAfterRestart(t *testing.T) {
	v, ui := dockingUI(t)
	ui.Advance(300 * time.Millisecond)
	task, ok := ui.Find("Todo")
	if !ok {
		t.Fatal("missing Todo tab")
	}
	changes, ok := ui.Find("更改")
	if !ok {
		t.Fatal("missing 更改 tab")
	}
	ui.Press(n.Point{X: task.X + task.W/2, Y: task.Y + task.H/2}, 0)
	ui.MoveTo(n.Point{X: changes.X + 4, Y: changes.Y + changes.H/2})
	ui.Release(n.Point{X: changes.X + 4, Y: changes.Y + changes.H/2})
	ui.Advance(300 * time.Millisecond)
	views, _ := v.unifiedInspectorViews("s")
	if slices.Index(views, "tasks") != 0 {
		t.Fatalf("dragging Todo before 更改 did not reorder: %v", views)
	}

	path := filepath.Join(t.TempDir(), "state.json")
	if err := v.Model.Save(path); err != nil {
		t.Fatal(err)
	}
	restored := app.NewModel()
	if err := restored.Load(path); err != nil {
		t.Fatal(err)
	}
	restoredViews, _ := app.FlattenInspectorOrder(restored.InspectorLayout, []string{"changes", "tasks", "agents", "background", "terminal"})
	if slices.Index(restoredViews, "tasks") != 0 {
		t.Fatalf("persisted tab order lost on restart: %v", restoredViews)
	}
}

func TestInspectorUnifiedTabsSwitchAndKeepKeyboardSelection(t *testing.T) {
	v, ui := dockingUI(t)
	ui.Advance(300 * time.Millisecond)
	if err := ui.Click("Todo"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(300 * time.Millisecond)
	if !ui.HasText("接入任务事件") {
		t.Fatal("Todo tab did not display plan steps")
	}
	if err := ui.Click("更改"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(300 * time.Millisecond)
	if _, ok := ui.Find("返回更改列表"); !ok || v.Model.Drafts["session:s"] != "keep draft" {
		t.Fatal("switching back to 更改 lost file diff or draft")
	}
}
