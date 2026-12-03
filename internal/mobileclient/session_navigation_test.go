package mobileclient

import (
	"testing"

	"shioji/internal/domain"
)

func TestBrowseSessionCatalogScopesRowsAndRequestsToOwner(t *testing.T) {
	const device = "one"
	catalog := domain.Snapshot{
		DeviceID: device,
		Workspaces: []domain.Workspace{
			{ID: "w", DeviceID: device, Name: "test"},
			{ID: "old", DeviceID: device, Name: "archived", Archived: true},
			{ID: "foreign", DeviceID: "two"},
		},
		Sessions: []domain.Session{
			{ID: "s", WorkspaceID: "w", Context: domain.LaunchContext{DeviceID: device}},
			{ID: "legacy", WorkspaceID: "w"},
			{ID: "old-session", WorkspaceID: "old"},
			{ID: "archived-session", WorkspaceID: "w", Archived: true},
			{ID: "foreign-session", WorkspaceID: "foreign"},
			{ID: "foreign-context", WorkspaceID: "w", Context: domain.LaunchContext{DeviceID: "two"}},
			{ID: "no-workspace", WorkspaceID: "missing"},
		},
		PendingRequests: []domain.PendingRequest{
			{ID: "r1", SessionID: "s"},
			{ID: "r2", SessionID: "s", State: "submitting"},
			{ID: "r3", SessionID: "s", State: "resolved"},
		},
	}
	rows := BrowseSessionCatalog(catalog, WorkspaceLocation{}, false)
	if len(rows) != 2 || rows[0].Session.ID != "s" || rows[0].Pending != 2 || rows[1].Session.ID != "legacy" {
		t.Fatalf("visible rows = %+v", rows)
	}
	if rows := BrowseSessionCatalog(catalog, WorkspaceLocation{DeviceID: "two", WorkspaceID: "w"}, false); len(rows) != 0 {
		t.Fatalf("colliding workspace from another device = %+v", rows)
	}
	rows = BrowseSessionCatalog(catalog, WorkspaceLocation{DeviceID: device, WorkspaceID: "w"}, true)
	if len(rows) != 1 || rows[0].Session.ID != "archived-session" {
		t.Fatalf("archived rows in workspace = %+v", rows)
	}
}

func TestBrowseSessionCatalogSupportsDeviceOnlyScope(t *testing.T) {
	const device = "mac-work"
	catalog := domain.Snapshot{
		DeviceID: device,
		Workspaces: []domain.Workspace{
			{ID: "w1", DeviceID: device, Name: "shioji"},
			{ID: "w2", DeviceID: device, Name: "cage"},
			{ID: "w3", DeviceID: device, Name: "archived", Archived: true},
			{ID: "foreign", DeviceID: "mac-home", Name: "other"},
		},
		Sessions: []domain.Session{
			{ID: "s1", WorkspaceID: "w1", Context: domain.LaunchContext{DeviceID: device}},
			{ID: "s2", WorkspaceID: "w2", Context: domain.LaunchContext{DeviceID: device}},
			{ID: "s3", WorkspaceID: "w3", Context: domain.LaunchContext{DeviceID: device}},
			{ID: "s4", WorkspaceID: "w1", Archived: true, Context: domain.LaunchContext{DeviceID: device}},
			{ID: "s5", WorkspaceID: "foreign", Context: domain.LaunchContext{DeviceID: "mac-home"}},
		},
	}
	rows := BrowseSessionCatalog(catalog, WorkspaceLocation{DeviceID: device}, false)
	if len(rows) != 2 || rows[0].Session.ID != "s1" || rows[1].Session.ID != "s2" {
		t.Fatalf("device-scoped active rows = %+v, want [s1 s2]", rows)
	}
	if rows := BrowseSessionCatalog(catalog, WorkspaceLocation{DeviceID: "mac-home"}, false); len(rows) != 0 {
		t.Fatalf("other device scope matched rows = %+v", rows)
	}
	if rows := BrowseSessionCatalog(catalog, WorkspaceLocation{WorkspaceID: "w1"}, false); len(rows) != 0 {
		t.Fatalf("workspace without device matched rows = %+v", rows)
	}
	archived := BrowseSessionCatalog(catalog, WorkspaceLocation{DeviceID: device}, true)
	if len(archived) != 2 || archived[0].Session.ID != "s3" || archived[1].Session.ID != "s4" {
		t.Fatalf("device-scoped archived rows = %+v, want [s3 s4]", archived)
	}
}
