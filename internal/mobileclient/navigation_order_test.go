package mobileclient

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"shioji/internal/domain"
)

func TestWorkspacePickerKeepsLegacyOrderWithoutTrackingSessionActivity(t *testing.T) {
	const saved = `[{"location":{"DeviceID":"B","WorkspaceID":"shared"},"sessions":["one"],"inputs":{"one":"2026-11-21T10:00:00Z"}},{"location":{"DeviceID":"A","WorkspaceID":"shared"}}]`
	var order NavigationOrder
	if err := json.Unmarshal([]byte(saved), &order); err != nil {
		t.Fatal(err)
	}
	catalog := domain.Snapshot{
		DeviceID:          "A",
		Workspaces:        []domain.Workspace{{ID: "shared", DeviceID: "A"}},
		Sessions:          []domain.Session{{ID: "new-session", WorkspaceID: "shared", Status: domain.ExecutionRunning}},
		SessionInputTimes: map[string]time.Time{"new-session": time.Now()},
	}
	if _, changed := order.Observe(catalog); changed {
		t.Fatal("session activity changed the workspace picker order")
	}
	catalog.Workspaces = append(catalog.Workspaces, domain.Workspace{DeviceID: "A", ID: "new"}, domain.Workspace{DeviceID: "A", ID: "new"}, domain.Workspace{DeviceID: "B", ID: "foreign"})
	next, changed := order.Observe(catalog)
	want := []WorkspaceLocation{{"B", "shared"}, {"A", "shared"}, {"A", "new"}}
	if !changed || !slices.Equal(next.Locations(), want) || len(order) != 2 {
		t.Fatalf("locations = %v; original = %v", next, order)
	}
	if _, changed := next.Observe(catalog); changed {
		t.Fatal("repeated catalog changed the order")
	}
	data, err := json.Marshal(next)
	if err != nil {
		t.Fatal(err)
	}
	var restored NavigationOrder
	if err := json.Unmarshal(data, &restored); err != nil || !slices.Equal(restored.Locations(), want) {
		t.Fatal(err, restored)
	}
}

func TestReorderVisiblePreservesMissingSlotsAndRejectsDuplicateRows(t *testing.T) {
	full := []string{"a", "temporarily unavailable", "b", "c"}
	next, err := ReorderVisible(full, []string{"a", "b", "c"}, []string{"b", "c", "a"})
	if err != nil || !slices.Equal(next, []string{"b", "temporarily unavailable", "c", "a"}) ||
		!slices.Equal(full, []string{"a", "temporarily unavailable", "b", "c"}) {
		t.Fatal(next, full, err)
	}
	if _, err := ReorderVisible(full, []string{"a", "b", "c"}, []string{"a", "a", "c"}); err == nil {
		t.Fatal("a malformed response could duplicate an item")
	}
}
