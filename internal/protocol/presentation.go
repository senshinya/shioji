package protocol

// PresentationQuery names two persisted items in the same turn. It cannot
// select a filesystem path or an arbitrary attachment by resource ID.
type PresentationQuery struct {
	SessionID   string `json:"sessionId"`
	WorkspaceID string `json:"workspaceId"`
	ItemID      string `json:"itemId"`
	SourceID    string `json:"sourceId"`
	Revision    string `json:"revision"`
	Offset      int    `json:"offset"`
}
type PresentationPage struct {
	Data  []byte `json:"data"`
	CSV   bool   `json:"csv"`
	Total int    `json:"total"`
}
