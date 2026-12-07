package mobileclient

import "testing"

func TestQueueViewportShowsPartialThirdRow(t *testing.T) {
	for _, tc := range []struct {
		count int
		want  float32
	}{{0, 0}, {1, 44}, {2, 88}, {3, 110}, {24, 110}} {
		if got := QueueViewport(tc.count); got != tc.want {
			t.Errorf("QueueViewport(%d) = %g, want %g", tc.count, got, tc.want)
		}
	}
}

func TestPhoneNeverUsesSidebarAndTabletFoldsAtCompactWidth(t *testing.T) {
	if UsesSidebar(false, 950) || UsesSidebar(true, 680) || !UsesSidebar(true, 1000) {
		t.Fatal("split should be reserved for wide iPad windows")
	}
}

func TestComposerGeometryMovesOneSetOfControls(t *testing.T) {
	compact := ComposerGeometry(0, false, 18.6, 44)
	open := ComposerGeometry(1, false, 18.6, 44)
	half := ComposerGeometry(0.5, false, 18.6, 44)
	revealing := ComposerGeometry(0.75, false, 18.6, 44)
	if compact.Height != 56 || compact.ControlsY != 6 || open.Height != 108 || open.ControlsY != 58 {
		t.Fatalf("unexpected endpoint geometry: compact = %+v open = %+v", compact, open)
	}
	if !(half.ControlsY > compact.ControlsY && half.ControlsY < open.ControlsY && half.TextInset < compact.TextInset && half.TextInset > open.TextInset) {
		t.Fatalf("controls or editor jumped at the midpoint: %+v", half)
	}
	if compact.ControlsOpacity != 0 || half.ControlsOpacity != 0 || revealing.ControlsOpacity != .5 || open.ControlsOpacity != 1 {
		t.Fatalf("run controls don't fade with the composer: compact=%+v half=%+v revealing=%+v open=%+v", compact, half, revealing, open)
	}
	if bottom := open.Height - open.ControlsY; revealing.Height-revealing.ControlsY != bottom || half.Height-half.ControlsY != bottom {
		t.Fatal("the options row moves relative to the composer bottom while fading")
	}
}

func TestCompactComposerReservesAttachmentAndSendTargets(t *testing.T) {
	for _, touchSize := range []float32{44, 44 / .75} {
		compact := ComposerGeometry(0, false, 18.6, touchSize)
		want := touchSize + ComposerControlInset + ComposerControlGap
		if compact.TextInset != want || compact.TextRight != want {
			t.Fatalf("touch size %g: editor insets = (%g, %g), want (%g, %g)", touchSize, compact.TextInset, compact.TextRight, want, want)
		}
	}
}

func TestDraftComposerKeepsControlsExpanded(t *testing.T) {
	idle, focused := ComposerGeometry(-1, true, 18.6, 44), ComposerGeometry(2, true, 18.6, 44)
	if idle.Height != 96 || idle.ControlsY != 46 || focused.Height != 108 || focused.ControlsY != 58 {
		t.Fatalf("unexpected draft geometry: idle = %+v focused = %+v", idle, focused)
	}
	for _, metrics := range []ComposerMetrics{idle, focused} {
		if metrics.ControlsProgress != 1 || metrics.ControlsOpacity != 1 || metrics.TextInset != 12 || metrics.TextTop != 4 || metrics.TextRight != 12 {
			t.Fatalf("draft lost its expanded controls or symmetric horizontal insets: %+v", metrics)
		}
		if metrics.Height-metrics.ControlsY != 50 {
			t.Fatalf("draft bottom control clearance drifted: %+v", metrics)
		}
	}
}

func TestExpandedComposerKeepsSymmetricHorizontalInsets(t *testing.T) {
	for _, draft := range []bool{false, true} {
		metrics := ComposerGeometry(1, draft, 18.6, 44)
		if metrics.TextInset != 12 || metrics.TextRight != 12 {
			t.Fatalf("draft=%v expanded composer horizontal insets are asymmetric: %+v", draft, metrics)
		}
	}
}

func TestComposerReservesAnEnlargedLineAboveTheControls(t *testing.T) {
	const lineHeight float32 = 45
	for _, draft := range []bool{false, true} {
		for _, progress := range []float32{0, .5, 1} {
			metrics := ComposerGeometry(progress, draft, lineHeight, 44)
			editorBottom := metrics.TextTop + metrics.EditorHeight - ComposerEditorPadding
			if metrics.EditorHeight-2*ComposerEditorPadding < lineHeight || editorBottom > metrics.ControlsY {
				t.Fatalf("draft=%v progress=%g: %v", draft, progress, metrics)
			}
			if metrics.ControlsProgress != 1 || metrics.TextRight != 12 {
				t.Fatalf("the enlarged editor competes with inline controls: %v", metrics)
			}
		}
	}
}

func TestZoomedOutComposerReservesRoomForTouchTargets(t *testing.T) {
	const touchSize = 44 / .75
	for _, draft := range []bool{false, true} {
		for _, progress := range []float32{0, .5, 1} {
			metrics := ComposerGeometry(progress, draft, 18.6, touchSize)
			if metrics.Height-metrics.ControlsY < touchSize {
				t.Fatalf("draft=%v progress=%g: controls escape their surface: %+v", draft, progress, metrics)
			}
		}
	}
	compact := ComposerGeometry(0, false, 18.6, touchSize)
	textCenter := 1 + compact.TextTop + ComposerEditorPadding + 18.6/2
	ctrlCenter := compact.ControlsY + touchSize/2
	if diff := textCenter - ctrlCenter; diff < -1.5 || diff > 1.5 {
		t.Fatalf("zoomed-out compact placeholder off-center: textCenter=%.2f ctrlCenter=%.2f metrics=%+v", textCenter, ctrlCenter, compact)
	}
}

func TestPadRegularLayoutBudgets(t *testing.T) {
	if !PadShouldAutoHideSidebar(1194) || !PadShouldAutoHideSidebar(1024) {
		t.Fatal("11-inch and Stage Manager widths should auto-hide sidebar when opening secondary panes")
	}
	if PadShouldAutoHideSidebar(1366) || PadShouldAutoHideSidebar(0) {
		t.Fatal("13-inch landscape (1366pt) should support persistent 3-column layout")
	}
	w11 := PadInspectorWidth(1194, 0)
	if w11 < 460 || w11 > 520 {
		t.Fatalf("11-inch default inspector width = %g, want ~495", w11)
	}
	w13 := PadInspectorWidth(1062, 0)
	if w13 < 420 || w13 > 460 {
		t.Fatalf("13-inch 3-column default inspector width = %g, want ~440", w13)
	}
	if got := PadInspectorWidth(1194, 200); got != PadInspectorMinWidth {
		t.Fatalf("below-min preferred width = %g, want %g", got, PadInspectorMinWidth)
	}
	if got := PadInspectorWidth(1194, 900); got != PadInspectorMaxWidth {
		t.Fatalf("above-max preferred width = %g, want %g", got, PadInspectorMaxWidth)
	}
	if got := PadInspectorWidth(900, 620); got != 900-PadConversationMinWidth {
		t.Fatalf("clamped inspector width = %g, want %g", got, 900-PadConversationMinWidth)
	}
}
