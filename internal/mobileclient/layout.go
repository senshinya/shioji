// Package mobileclient contains the iOS and iPadOS client's platform-neutral code.
package mobileclient

const QueueRowHeight float32 = 44
const SidebarMinWidth = 840
const (
	PadSidebarWidth          float32 = 304
	PadThreeColumnMinWidth   float32 = 1320
	PadInspectorMinWidth     float32 = 360
	PadInspectorMaxWidth     float32 = 620
	PadInspectorDefaultRatio float32 = 0.415
	PadConversationMinWidth  float32 = 420
)
const (
	ComposerEditorPadding = 10
	ComposerControlInset  = 5
	ComposerControlGap    = 2
	ComposerModelSendGap  = 8
)

// QueueViewport leaves the third row partially visible to indicate overflow.
func QueueViewport(count int) float32 {
	return min(float32(count), 2.5) * QueueRowHeight
}

func UsesSidebar(tablet bool, width float32) bool {
	return tablet && width >= SidebarMinWidth
}

// PadShouldAutoHideSidebar returns true when an iPad regular-width window is
// too narrow for persistent 3-column layout (e.g. 11" landscape 1194pt), so
// opening the right inspector or parallel conversation should auto-hide the
// primary sidebar (matching Lody's adaptive column budget).
func PadShouldAutoHideSidebar(sceneWidth float32) bool {
	return sceneWidth > 0 && sceneWidth < PadThreeColumnMinWidth
}

// PadInspectorWidth computes the clamped right-inspector width for an iPad
// regular-width detail pane while reserving readable room for the conversation.
func PadInspectorWidth(detailWidth, preferred float32) float32 {
	if detailWidth <= 0 {
		return PadInspectorMinWidth
	}
	maxAllowed := min(PadInspectorMaxWidth, detailWidth-PadConversationMinWidth)
	if maxAllowed < PadInspectorMinWidth {
		maxAllowed = min(detailWidth*0.52, PadInspectorMaxWidth)
	}
	minAllowed := min(PadInspectorMinWidth, maxAllowed)
	width := preferred
	if width <= 0 {
		width = detailWidth * PadInspectorDefaultRatio
	}
	if width < minAllowed {
		width = minAllowed
	}
	if width > maxAllowed {
		width = maxAllowed
	}
	return width
}

type ComposerMetrics struct {
	Height, ControlsY              float32
	TextInset, TextTop, TextRight  float32
	EditorHeight, ControlsProgress float32
	ControlsOpacity                float32
}

func ComposerGeometry(progress float32, draft bool, lineHeight, touchSize float32) ComposerMetrics {
	progress = max(0, min(progress, 1))
	// The compact editor shares the row with the attachment and send targets.
	inlineControls := touchSize + ComposerControlInset + ComposerControlGap
	textSide := 12 + (inlineControls-12)*(1-progress)
	metrics := ComposerMetrics{
		Height: 56 + 52*progress, ControlsY: 6 + 52*progress,
		TextInset: textSide, TextTop: 8 - 4*progress,
		TextRight:    textSide,
		EditorHeight: 44 + 11*progress, ControlsProgress: progress,
	}
	// When an enlarged line no longer fits in the compact editor, put the
	// controls on their own row and reserve room for the actual font metrics.
	extra := max(0, lineHeight+2*ComposerEditorPadding-44) * (1 + progress)
	if draft || extra > 0 {
		metrics.Height, metrics.ControlsY = 96+12*progress, 46+12*progress
		metrics.TextInset, metrics.TextTop, metrics.TextRight, metrics.ControlsProgress = 12, 4, 12, 1
	}
	metrics.Height += extra
	metrics.ControlsY += extra
	metrics.EditorHeight += extra
	startSpace := max(0, touchSize-44)
	metrics.Height += startSpace
	inlineSpace := startSpace * (1 - metrics.ControlsProgress)
	metrics.EditorHeight += inlineSpace
	metrics.TextTop += inlineSpace / 2
	// Reveal the options after the editor starts clearing their row.
	metrics.ControlsOpacity = max(0, 2*metrics.ControlsProgress-1)
	return metrics
}
