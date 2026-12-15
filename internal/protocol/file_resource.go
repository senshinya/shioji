package protocol

// HTMLPreviewMinor requires scoped resolution and bounded binary reads together.
const HTMLPreviewMinor = 76

type FileResourceQuery struct {
	WorkspaceID      string `json:"workspaceId"`
	SessionID        string `json:"sessionId"`
	Path             string `json:"path"`
	Version          string `json:"version,omitempty"`
	Offset           int64  `json:"offset,omitempty"`
	Length           int64  `json:"length,omitempty"` // Zero streams to EOF.
	PreviewEntry     string `json:"previewEntry,omitempty"`
	PreviewReference bool   `json:"previewReference,omitempty"` // Explicit static reference in the document.
}
