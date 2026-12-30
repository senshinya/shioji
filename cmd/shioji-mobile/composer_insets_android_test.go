package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
)

func TestAndroidComposerShadowClearsNavigationBar(t *testing.T) {
	const height = 844
	a, sid, _ := newMobileIndicatorTestApp(false)
	a.model.WorkspaceID = "w1"
	draft := &mobileDraftEditor{model: a.model, target: a.draftTarget()}
	draft.Sync(a.model, draft.target.key, nil)
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(mobilePalette.canvas)).Children(func() {
			a.conversationBody(nil, a.session(), a.model.Details[sid], nil, draft, false, firstSubmissionView{})
		})
	}, 390, height)
	defer tester.Close()
	// The host reserves the three-button bar outside the canvas, but
	// reports the gesture bar as a bottom inset inside it.
	for _, inset := range []float32{0, 24, 0} {
		tester.SetInsets(40, 0, inset, 0)
		tester.Advance(time.Second)
		box := draft.sendScroll.composerBounds
		x, bottom := int(box.X+box.W/2), int(box.Y+box.H)
		if box.H <= 0 || bottom != height-max(conversationComposerInset, int(inset)) {
			t.Fatalf("inset %g: unexpected composer bounds %+v", inset, box)
		}
		frame := tester.Image()
		if frame.RGBAAt(x, bottom+2).R >= frame.RGBAAt(x, height-1).R {
			t.Fatalf("inset %g: expected shadow to fade below composer", inset)
		}
	}
}

func TestAndroidLandscapeComposerClearsSplitKeyboard(t *testing.T) {
	// OPPO Pad Mini at 420 dpi with the inspector, four queued messages
	// and a split keyboard. Match the app's default zoom in layout units.
	const zoom = mobileBaselineZoom
	const height = 640
	const keyboard = 764 / 2.625
	prev := androidTablet.Swap(true)
	defer androidTablet.Store(prev)
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel(), history: map[string]*mobileTranscriptList{}}
	a.preview = true
	a.seedPreview()
	a.model.SessionID = "review"
	draft := &mobileDraftEditor{model: a.model, target: a.draftTarget()}
	draft.Sync(a.model, draft.target.key, nil)
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.Box().Style(style.Height(padBarHeight()), style.NoShrink(true))
			a.conversationBody(nil, a.session(), a.model.Details["review"], nil, draft, false, firstSubmissionView{})
		})
	}, 558, height)
	tester.SetZoom(zoom)
	tester.SetInsets(40, 0, 7, 0)
	tester.Advance(time.Second)
	checkBottom := func(inset float32) {
		t.Helper()
		b := draft.sendScroll.composerBounds
		bottom := (b.Y + b.H) * zoom
		if b.H <= 0 || bottom > height-inset-composerBottomGap+1 || bottom < height-inset-composerBottomGap-1 {
			t.Fatalf("composer bottom %.1f, expected %.1f above system area at %.1f", bottom, float32(composerBottomGap), height-inset)
		}
	}
	checkBottom(7)
	if err := tester.Focus("消息"); err != nil {
		t.Fatal(err)
	}
	tester.SetInsets(40, 0, keyboard, 0)
	tester.Advance(time.Second)
	tester.Type("PadDraft")
	tester.Advance(time.Second)
	checkBottom(keyboard)
	tester.Type("\n2\n3\n4\n5\n6")
	tester.Advance(time.Second)
	checkBottom(keyboard)
	tester.SetInsets(40, 0, 7, 0)
	tester.Advance(time.Second)
	checkBottom(7)
}

// Android delivers IME insets without an iOS keyboard timing notification.
// Crossing the visibility threshold must not end the focus animation.
func TestAndroidComposerContinuesExpandingPastKeyboardThreshold(t *testing.T) {
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel(), history: map[string]*mobileTranscriptList{}}
	a.preview = true
	a.seedPreview()
	a.model.SessionID = "review"
	draft := &mobileDraftEditor{model: a.model, target: a.draftTarget()}
	draft.Sync(a.model, draft.target.key, nil)
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.conversationBody(nil, a.session(), a.model.Details["review"], nil, draft, false, firstSubmissionView{})
		})
	}, 390, 844)
	tester.SetInsets(40, 0, 24, 0)
	tester.Advance(time.Second)
	compact := draft.sendScroll.composerBounds.H
	if err := tester.Focus("消息"); err != nil {
		t.Fatal(err)
	}
	tester.SetInsets(40, 0, 95, 0)
	first := draft.sendScroll.composerBounds.H
	tester.SetInsets(40, 0, 300, 0)
	tester.Advance(time.Second)
	expanded := draft.sendScroll.composerBounds.H
	if first < compact || first >= expanded || expanded < compact+50 {
		t.Fatalf("composer jumped across IME threshold: %g -> %g -> %g", compact, first, expanded)
	}
	tester.SetInsets(40, 0, 24, 0)
	tester.Advance(time.Second)
	if draft.keyboardVisible {
		t.Fatal("composer still reports a software keyboard after the IME is hidden")
	}
}

func TestAndroidConversationSwitchDoesNotRefocusComposer(t *testing.T) {
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel(), history: map[string]*mobileTranscriptList{}}
	a.preview, a.wide, a.padRoute = true, true, padRouteSessions
	a.seedPreview()
	a.model.SessionID = "keyboard"
	a.Sync()
	tester := ui.NewTester(a.detailView, 960, 720)
	tester.Advance(time.Second)
	if tester.Focused("消息") {
		t.Fatal("opening a conversation focused its composer")
	}
	for _, id := range []string{"work", "keyboard"} {
		if err := tester.Focus("消息"); err != nil {
			t.Fatal(err)
		}
		a.bump(a.signals().detailRev)
		tester.Advance(time.Second)
		if !tester.Focused("消息") {
			t.Fatal("refreshing the current session interrupted typing")
		}
		a.model.SessionID = id
		a.Sync()
		tester.Advance(time.Second)
		if _, ok := tester.Find("消息"); !ok || tester.Focused("消息") {
			t.Fatalf("expected an unfocused composer after switching to %s", id)
		}
	}
}
