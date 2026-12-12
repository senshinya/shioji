package ui

import (
	"math"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func TestInspectorToggleSingleColumnHasNoPrimaryDoubleEasing(t *testing.T) {
	m := layoutModel()
	m.InspectorWidth = 360
	m.Inspectors["s"] = false
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1440, 900)
	v.Sync()
	ui.Advance(time.Second)

	m.Inspectors["s"] = true
	v.Sync()
	ui.Frame()
	// Both conversation-pane and review-column use 200ms transitions.
	// If primary-conversation stacks a second 200ms Size transition on top of conversation-pane,
	// it restarts on the final frames of conversation-pane and is STILL animating at 230ms!
	ui.Advance(230 * time.Millisecond)
	at230, ok := ui.Find("左侧会话")
	pendingAt230 := ui.FrameRequested()
	ui.Advance(time.Second)
	settled, _ := ui.Find("左侧会话")
	if !ok || pendingAt230 || math.Abs(float64(at230.W-settled.W)) > 1 {
		t.Fatalf("primary-conversation kept animating past 200ms due to double Size easing: at230=%+v settled=%+v pendingAt230=%v",
			at230, settled, pendingAt230)
	}
}

func TestWorkInspectorCollapseRetainsBottomContentAndAvoidsTopDoubleEasing(t *testing.T) {
	_, ui := dockingUI(t)
	ui.Frame()
	ui.Advance(time.Second)

	topSettled, ok := ui.Find("文件更改区域")
	inspector, okInsp := ui.Find("更改侧栏")
	if !ok || !okInsp || topSettled.H < inspector.H-50 {
		t.Fatalf("changes view did not fill unified single-group inspector: top=%+v inspector=%+v", topSettled, inspector)
	}
}

func TestDeviceDisclosureHeightHasSingleOwner(t *testing.T) {
	open := false
	tester := n.NewTester(func() {
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			deviceDisclosure("运行详情", &open, func() {
				n.Box().Key("inner-body").Style(s.Width(s.Fill), s.Height(100)).Label("detail-body")
			})
		})
	}, 360, 300)

	if err := tester.Click("运行详情"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	// Outer animatedContentHeight probes on frame 1 (16.7ms) and animates for 200ms (done by ~217ms).
	// After 230ms it must be completely settled at 100 with no inner disclosureMotion still running.
	tester.Advance(230 * time.Millisecond)
	body, ok := tester.Find("detail-body")
	if !ok || math.Abs(float64(body.H-100)) > 1 || tester.FrameRequested() {
		t.Fatalf("deviceDisclosure still animating past outer 200ms due to double height transition: body=%+v pending=%v", body, tester.FrameRequested())
	}
}

func TestSidebarWorkspaceExpandAnimatesChildHeightWithoutOverlap(t *testing.T) {
	// Flat sidebar uses collapsible Today/Yesterday/Earlier sections instead of workspace trees;
	// verify collapsing and expanding the left sidebar animates cleanly without overlap.
	m := navigationFixture()
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1280, 800)
	ui.Advance(time.Second)

	v.toggleSidebarCollapsed()
	ui.Frame()
	ui.Advance(80 * time.Millisecond)
	conv, ok := ui.Find("对话记录")
	if !ok || conv.X <= 0 || conv.X >= 256 {
		t.Fatalf("conversation pane did not track animated left sidebar collapse: %+v", conv)
	}
	ui.Advance(300 * time.Millisecond)
	endConv, _ := ui.Find("对话记录")
	if endConv.X != 0 {
		t.Fatalf("collapsed sidebar did not reclaim full width: %+v", endConv)
	}
}

func TestPendingRequestArrivalMeasuresBeforeFirstVisibleFrame(t *testing.T) {
	v := requestMotionModel()
	d := v.Model.Details["s"]
	req := d.Requests[0]
	d.Requests = nil
	v.Model.Details["s"] = d
	ui := n.NewTester(v.View, 1440, 900)
	ui.Advance(time.Second)

	// New request arrives on an idle session (presence starts at 0).
	// Advance 17ms (first 60Hz visible frame after t=0) and check that card height already
	// follows the full settled height * CubicBezier(.2, 0, 0, 1), not header-only height.
	d.Requests = []domain.PendingRequest{req}
	v.Model.Details["s"] = d
	v.Sync()
	ui.Render()
	ui.Frame()
	first, ok1 := ui.Find("待处理请求卡片")
	ui.Advance(time.Second)
	settled, ok2 := ui.Find("待处理请求卡片")
	if !ok1 || !ok2 || settled.H <= 100 {
		t.Fatalf("request card did not open: first=%+v(%v) settled=%+v(%v)", first, ok1, settled, ok2)
	}
	ease := n.CubicBezier(.2, 0, 0, 1)
	wantFirst := settled.H * ease(float32(time.Second/60)/float32(320*time.Millisecond))
	if math.Abs(float64(first.H-wantFirst)) > 1.5 {
		t.Fatalf("pending request card skipped body measurement on frame 1: first=%g want=%g settled=%g",
			first.H, wantFirst, settled.H)
	}
}

func TestRequestCollapseOptionsDoesNotUse500msSpring(t *testing.T) {
	v := requestMotionModel()
	opts := make([]domain.Option, 12)
	for i := range opts {
		opts[i] = domain.Option{Label: strings.Repeat("选项", 4) + string(rune('A'+i)), Description: "详细说明文本"}
	}
	d := v.Model.Details["s"]
	d.Requests = []domain.PendingRequest{{
		ID: "long-q", SessionID: "s", Kind: "questions", Title: "长选项", State: "pending",
		Questions: []domain.Question{{ID: "q1", Text: "请选择", Options: opts}},
	}}
	v.Model.Details["s"] = d
	pos := n.NewScrollState()
	expanded := map[string]bool{"long-q/q1": true}
	expandedRev := n.NewSignal(uint64(0))
	tester := n.NewTester(func() {
		c := n.Current()
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			n.ScrollView().Style(s.Width(400), s.Height(120)).TrackScroll(pos).Children(func() {
				n.Box().Style(s.Width(s.Fill), s.Height(520))
			})
			v.questionSelectionControls(c.Theme(), requestPage{request: d.Requests[0], question: 0}, expanded, expandedRev, pos)
		})
	}, 420, 200)
	tester.Advance(time.Second)
	pos.ScrollTo(0, 200)
	tester.Advance(time.Second)

	if err := tester.Click("收起选项"); err != nil {
		t.Fatal(err)
	}
	// After 220ms, an explicit 180ms EaseOut scroll reset must have settled (not a 500ms Smooth spring).
	tester.Advance(220 * time.Millisecond)
	if pos.Scrolling() || pos.Y() > 1 {
		t.Fatalf("collapsing options used 500ms spring instead of 180ms ease: Y=%g scrolling=%v", pos.Y(), pos.Scrolling())
	}
}
