package main

import (
	"math"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

func TestMobileSplitColumnHasNoDoubleEasingWithSizeTransition(t *testing.T) {
	showChanges := ui.NewSignal(false)
	tester := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			splitColumn(func() bool { return true }, func() {
				ui.Box().Key("left-body").Style(s.Width(s.Fill), s.Height(s.Fill)).Label("left-pane")
			})
			panelW := ui.AnimateTo(func() float32 {
				if showChanges.Get() {
					return 300
				}
				return 0
			}, mobileLayoutMotion)
			ui.Column().Key("changes-panel").Style(
				s.Overflow(s.Clip), s.NoShrink(true), s.Height(s.Percent(100)), s.Width(panelW.Get),
			).Label("changes-panel")
		})
	}, 800, 400)
	tester.Advance(time.Second)

	showChanges.Set(true)
	tester.Frame()
	tester.Advance(120 * time.Millisecond)
	left, okL := tester.Find("left-pane")
	panel, okR := tester.Find("changes-panel")
	if !okL || !okR {
		t.Fatalf("missing split panes mid-animation: left=%v panel=%v", okL, okR)
	}
	// With mobileLayoutMotion as the single geometry owner, left pane and changes-panel meet seamlessly.
	// Stacking a 200ms Size/Position transition on splitColumn makes left-pane lag behind changes-panel.
	if gap := math.Abs(float64((left.X + left.W) - panel.X)); gap > 1.5 {
		t.Fatalf("splitColumn double easing caused seam drift of %g pt: left=%+v panel=%+v", gap, left, panel)
	}
}

func TestMobileComposerExtraHeightTracksProgressWithoutLag(t *testing.T) {
	draft := &mobileDraftEditor{inputBounds: ui.Rect{W: 300, H: 40}}
	multiline := strings.Repeat("多行草稿测试文本内容，用于触发输入区额外高度。\n", 4)
	progress := ui.NewSignal(float32(0))
	var extra float32

	tester := ui.NewTester(func() {
		growthFor := mobileComposerGrowth(&draft.sendScroll, func() bool { return true }, func() float32 {
			return mobileComposerExtraHeight(draft.inputBounds.W, draft, multiline, 40)
		})
		ui.Dynamic(func() { extra = growthFor(progress.Get()) })
	}, 360, 200)
	tester.Advance(time.Second)
	if extra != 0 {
		t.Fatalf("at progress 0, expected extra=0, got %g", extra)
	}

	// Simulate the outer composer controls progress reaching 1 over two frames (32ms).
	progress.Set(0.5)
	tester.Frame()
	tester.Advance(16 * time.Millisecond)
	progress.Set(1.0)
	tester.Frame()
	tester.Advance(16 * time.Millisecond)

	// Because the multiline text did not change, extra must reach full 26pt in lockstep with progress
	// instead of restarting a 180ms EaseOut curve every frame.
	if extra < 25.5 {
		t.Fatalf("mobileComposerExtraHeight lagged behind progress=1 due to double easing: got %g, want 26", extra)
	}
}

func TestMobileSessionGroupFoldDoesNotTriggerSiblingPositionLag(t *testing.T) {
	m := app.NewModel()
	a := &mobileApp{mobileShared: newMobileShared(), model: m}
	groups := []mobileSessionGroup{
		{
			key:   "g1",
			title: "工作区一",
			rows: []mobileSessionRow{
				{workspace: domain.Workspace{ID: "w1", DeviceID: "d1"}, session: domain.Session{ID: "s1", WorkspaceID: "w1", Title: "会话一"}},
				{workspace: domain.Workspace{ID: "w1", DeviceID: "d1"}, session: domain.Session{ID: "s2", WorkspaceID: "w1", Title: "会话二"}},
				{workspace: domain.Workspace{ID: "w1", DeviceID: "d1"}, session: domain.Session{ID: "s3", WorkspaceID: "w1", Title: "会话三"}},
			},
		},
		{
			key:   "g2",
			title: "工作区二",
			rows: []mobileSessionRow{
				{workspace: domain.Workspace{ID: "w2", DeviceID: "d1"}, session: domain.Session{ID: "s4", WorkspaceID: "w2", Title: "会话四"}},
			},
		},
	}
	menu := sessionListLayout{}
	tester := ui.NewTester(func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Key("groups").Style(s.Width(s.Fill), s.Padding(0, 16, 0, 16)).Children(func() {
				a.sessionGroups(&menu, func() []mobileSessionGroup { return groups })
			})
		})
	}, 390, 700)
	tester.Advance(time.Second)

	g1Start, _ := tester.Find("工作区一")
	g2Start, _ := tester.Find("工作区二")
	if err := tester.Click("工作区一"); err != nil {
		t.Fatal(err)
	}
	// CollapsibleBase takes 250ms. Advance 260ms so group 1 has completely collapsed;
	// if group 2 has a secondary 240ms Position transition restarted each frame, it will
	// still be lagging far below group 1 and still requesting animation frames.
	tester.Advance(260 * time.Millisecond)
	g2After, ok := tester.Find("工作区二")
	if !ok {
		t.Fatal("missing second group header")
	}
	tester.Advance(time.Second)
	g2Settled, _ := tester.Find("工作区二")
	if math.Abs(float64(g2After.Y-g2Settled.Y)) > 2 {
		t.Fatalf("second sessionGroup lagged past CollapsibleBase 250ms due to double Position transition: start=%g at260ms=%g settled=%g (g1=%g)",
			g2Start.Y, g2After.Y, g2Settled.Y, g1Start.Y)
	}
}

func TestMobileToolResultPanelClearsListFollowAnimationDuringDisclosure(t *testing.T) {
	m := app.NewModel()
	session := domain.Session{ID: "s1", WorkspaceID: "w1"}
	item := domain.Item{ID: "tool-1", Kind: "activity", Name: "读取文件", Text: "文件内容输出第一行\n第二行\n第三行", Final: true}
	open := false
	a := &mobileApp{mobileShared: newMobileShared(), model: m}
	list := newMobileTranscriptList()

	tester := ui.NewTester(func() {
		list.SetFollowAnimation(&conversationui.TranscriptFollowAnimation)
		items := []mobileTranscriptItem{{key: item.ID, idx: 0}}
		el := ui.List(items, func(it mobileTranscriptItem) string { return it.key }, func(mobileTranscriptItem, ui.ListRow) {
			a.toolItem(nil, session, item, &open, nil, false, list)
		}).FollowEnd()
		list.attach(el)
		el.Style(s.Width(s.Fill), s.Height(s.Fill))
	}, 360, 400)
	tester.Advance(time.Second)

	if err := tester.Click("读取文件"); err != nil {
		t.Fatal(err)
	}
	tester.Advance(40 * time.Millisecond)
	if !open || list.FollowAnimation() != nil {
		t.Fatal("toolItem disclosure did not clear list.FollowAnimation while animating its height")
	}
}

func TestMobilePanelTransitionFadesConditionalPanelInAndOut(t *testing.T) {
	show := ui.NewSignal(false)
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#ffffff"))).Children(func() {
			ui.Show(show.Get, func() {
				mobileInlinePanel().Key("inline-panel").Style(s.Width(120), s.Height(40), s.Background(s.Hex("#18181b")))
			})
		})
	}, 200, 120)
	tester.Advance(time.Second)

	show.Set(true)
	tester.Frame()
	tester.Advance(45 * time.Millisecond)
	midPending := tester.FrameRequested()
	midPx := tester.Image().RGBAAt(40, 20)
	tester.Advance(time.Second)
	endPx := tester.Image().RGBAAt(40, 20)

	if !midPending || midPx.R <= endPx.R+15 {
		t.Fatalf("mobilePanelTransition snapped in without Enter fade: midPending=%v mid=%v end=%v", midPending, midPx, endPx)
	}
}

func TestMobileReasoningOmitsCompletedLabelAndMorphsInPlace(t *testing.T) {
	if got := mobileReasoningStatus(domain.Item{Status: "completed", Final: true}); got != "" {
		t.Fatalf("completed reasoning status should be empty, got %q", got)
	}
	if got := mobileReasoningStatus(domain.Item{Status: "interrupted", Final: true}); got != "已中断" {
		t.Fatalf("interrupted reasoning status = %q, want 已中断", got)
	}
	empty, ok := liveEmptyReasoningItem([]domain.Item{
		{ID: "u", TurnID: "t", Kind: "user", Text: "检查", Status: "sent", Final: true},
		{ID: "r", TurnID: "t", Kind: "activity", Presentation: "reasoning", Name: "思考摘要", Status: "running", ActivityOrder: 1},
	}, "t")
	if !ok || empty.ID != "r" {
		t.Fatalf("expected empty running reasoning to be detected for in-place morph: ok=%v item=%+v", ok, empty)
	}

	m := app.NewModel()
	session := domain.Session{ID: "s1", WorkspaceID: "w1"}
	started := time.Now().Add(-4 * time.Second)
	item := domain.Item{ID: "r", TurnID: "t", Kind: "activity", Presentation: "reasoning", Name: "思考摘要", Status: "running"}
	live := true
	open := false
	rev := ui.NewSignal(0)
	a := &mobileApp{mobileShared: newMobileShared(), model: m}
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16)).Children(func() {
			ui.Dynamic(func() {
				rev.Get()
				a.reasoningItem(nil, session, item, &open, nil, live, "正在思考", &started, nil, nil)
			})
		})
	}, 360, 200)
	tester.Advance(time.Second)
	if !tester.HasText("正在思考") || tester.HasText("思考摘要") {
		t.Fatalf("expected live reasoning to show only 正在思考: %v", tester.Texts())
	}

	item.Parts = []domain.ContentPart{{Kind: "text", Text: "核对状态与动画。"}}
	item.Status = "completed"
	item.Final = true
	live = false
	rev.Set(1)
	tester.Frame()
	tester.Advance(100 * time.Millisecond)
	if !tester.FrameRequested() {
		t.Fatal("reasoning morph settled too early instead of animating across frames")
	}
	tester.Advance(time.Second)
	if !tester.HasText("思考摘要") || tester.HasText("已完成") || tester.HasText("正在思考") {
		t.Fatalf("settled reasoning should show 思考摘要 without 已完成: %v", tester.Texts())
	}
}
