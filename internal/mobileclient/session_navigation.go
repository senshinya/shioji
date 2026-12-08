package mobileclient

import "shioji/internal/domain"

// WorkspaceLocation describes a device or workspace filter. Its zero value
// includes every workspace across all devices, a DeviceID without WorkspaceID
// includes every workspace on that device, and neither selects an execution target.
type WorkspaceLocation struct {
	DeviceID    string
	WorkspaceID string
}

func (l WorkspaceLocation) Includes(workspace domain.Workspace) bool {
	if l.DeviceID == "" {
		return l.WorkspaceID == ""
	}
	if l.DeviceID != workspace.DeviceID {
		return false
	}
	return l.WorkspaceID == "" || l.WorkspaceID == workspace.ID
}

type SessionCatalogEntry struct {
	Session   domain.Session
	Workspace domain.Workspace
	Pending   int
}

func BrowseSessionCatalog(catalog domain.Snapshot, scope WorkspaceLocation, archived bool) []SessionCatalogEntry {
	if catalog.DeviceID == "" || (scope.DeviceID != "" && scope.DeviceID != catalog.DeviceID) {
		return nil
	}
	workspaces := make(map[string]domain.Workspace)
	for _, workspace := range catalog.Workspaces {
		if workspace.ID != "" && workspace.DeviceID == catalog.DeviceID && scope.Includes(workspace) {
			workspaces[workspace.ID] = workspace
		}
	}
	parentByChild := make(map[string]string)
	for _, session := range catalog.Sessions {
		if session.Lineage.IsDelegated() && session.Lineage.ParentSessionID != "" {
			parentByChild[session.ID] = session.Lineage.ParentSessionID
		}
	}
	requests := make(map[string]int)
	for _, request := range catalog.PendingRequests {
		if request.State == "" || request.State.AwaitingResolution() {
			requests[request.SessionID]++
			if parentID := parentByChild[request.SessionID]; parentID != "" {
				requests[parentID]++
			}
		}
	}
	var rows []SessionCatalogEntry
	for _, session := range catalog.Sessions {
		workspace, ok := workspaces[session.WorkspaceID]
		if !ok || session.ID == "" || (workspace.Archived || session.Archived) != archived ||
			(!archived && session.Lineage.IsDelegated()) ||
			(session.Context.DeviceID != "" && session.Context.DeviceID != catalog.DeviceID) {
			continue
		}
		rows = append(rows, SessionCatalogEntry{Session: session, Workspace: workspace, Pending: requests[session.ID]})
	}
	return rows
}
