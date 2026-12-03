package app

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestFourViewInspectorLayoutPersistsWithoutDuplicates(t *testing.T) {
	m := NewModel()
	m.InspectorLayout.Groups = []InspectorGroup{{Views: []string{"changes", "agents"}, Selected: "agents"}, {Views: []string{"tasks", "background"}, Selected: "background"}}
	merged := MoveInspectorView(m.InspectorLayout.Groups, "tasks", 0)
	merged = MoveInspectorView(merged, "background", 0)
	if len(merged) != 1 || merged[0].Selected != "background" {
		t.Fatal(merged)
	}
	m.InspectorLayout.Groups = SplitInspectorView(merged, "background")
	path := filepath.Join(t.TempDir(), "state.json")
	if err := m.Save(path); err != nil {
		t.Fatal(err)
	}
	restored := NewModel()
	if err := restored.Load(path); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(restored.InspectorLayout, m.InspectorLayout) {
		t.Fatal("layout lost on restart", restored.InspectorLayout)
	}
	repaired := SanitizeInspectorGroups([]InspectorGroup{{Views: []string{"agents", "agents", "foreign"}, Selected: "foreign"}})
	if len(repaired) != 1 || len(repaired[0].Views) != 4 || repaired[0].Selected != "agents" {
		t.Fatal("invalid persisted tabs not normalized", repaired)
	}
}

func TestMoveInspectorViewBeforeReordersAndInsertsAcrossGroups(t *testing.T) {
	groups := []InspectorGroup{
		{Views: []string{"changes", "agents"}, Selected: "changes"},
		{Views: []string{"tasks", "background"}, Selected: "tasks"},
	}
	reordered := MoveInspectorViewBefore(groups, "agents", 0, "changes", false)
	if !reflect.DeepEqual(reordered[0], InspectorGroup{Views: []string{"agents", "changes"}, Selected: "changes"}) {
		t.Fatalf("same-group reorder broke order or selection: %+v", reordered)
	}
	movedEnd := MoveInspectorViewBefore(reordered, "agents", 0, "", false)
	if !reflect.DeepEqual(movedEnd[0], InspectorGroup{Views: []string{"changes", "agents"}, Selected: "changes"}) {
		t.Fatalf("same-group move to end failed: %+v", movedEnd)
	}
	inserted := MoveInspectorViewBefore(groups, "background", 0, "agents", true)
	want := []InspectorGroup{
		{Views: []string{"changes", "background", "agents"}, Selected: "background"},
		{Views: []string{"tasks"}, Selected: "tasks"},
	}
	if !reflect.DeepEqual(inserted, want) {
		t.Fatalf("cross-group insert got %+v, want %+v", inserted, want)
	}
	merged := MoveInspectorViewBefore(inserted, "tasks", 0, "changes", true)
	wantMerged := []InspectorGroup{
		{Views: []string{"tasks", "changes", "background", "agents"}, Selected: "tasks"},
	}
	if !reflect.DeepEqual(merged, wantMerged) {
		t.Fatalf("cross-group insert dropping empty group got %+v, want %+v", merged, wantMerged)
	}
}
