package ui

import (
	"fmt"
	"math"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestLongToolGroupExpandAndCollapseHaveNoDeadFrames(t *testing.T) {
	m := app.NewModel()
	m.Connected = true
	m.Preferences.CollapseLatestTools = true
	ws := domain.Workspace{ID: "w1", Name: "Shioji"}
	sess := domain.Session{ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Title: "Long tool group"}
	m.Snapshot = domain.Snapshot{
		DeviceID:   "d1",
		Workspaces: []domain.Workspace{ws},
		Sessions:   []domain.Session{sess},
	}
	m.SessionID = "s1"

	items := []domain.Item{
		{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "Run full suite", Status: "sent", Final: true},
	}
	for i := 0; i < 200; i++ {
		items = append(items, domain.Item{
			ID:           fmt.Sprintf("tool-%03d", i),
			TurnID:       "t1",
			Order:        int64(10 + i),
			Kind:         "tool",
			Presentation: "command",
			Name:         fmt.Sprintf("check-%03d", i),
			Text:         "ok",
			Final:        true,
		})
	}
	items = append(items, domain.Item{
		ID:     "a2",
		TurnID: "t1",
		Order:  300,
		Kind:   "assistant",
		Text:   "All 200 checks passed.",
		Final:  true,
	})
	m.Details["s1"] = domain.SessionDetail{
		Session:  sess,
		Sequence: 1,
		Turns:    []domain.Turn{{ID: "t1", Status: domain.ExecutionCompleted}},
		Items:    items,
		History:  &domain.HistoryWindow{First: 1, Last: 300},
	}

	view := New(m, nil, "")
	tester := n.NewTester(view.View, 1000, 720)
	view.Sync()
	tester.Advance(time.Second)

	collapsedReply, ok := tester.Find("All 200 checks passed.")
	if !ok {
		t.Fatal("reply should be visible before expanding")
	}

	if err := tester.Click("200 次工具调用"); err != nil {
		t.Fatalf("expand click failed: %v", err)
	}
	tester.Advance(48 * time.Millisecond)
	midExpand, ok := tester.Find("All 200 checks passed.")
	if !ok || midExpand.Y <= collapsedReply.Y+50 || midExpand.Y >= 720 {
		t.Fatalf("expected reply to glide visibly on expand, found=%v y=%v collapsed=%v", ok, midExpand.Y, collapsedReply.Y)
	}
	if tester.HasText("check-150") {
		t.Fatal("offscreen tool row check-150 should stay virtualized")
	}

	tester.Advance(300 * time.Millisecond)
	if err := tester.Click("200 次工具调用"); err != nil {
		t.Fatalf("collapse click failed: %v", err)
	}
	tester.Advance(48 * time.Millisecond)
	earlyCollapse, ok := tester.Find("All 200 checks passed.")
	if !ok || earlyCollapse.Y >= 720 {
		t.Fatalf("reply should re-enter viewport immediately during early collapse, found=%v y=%v", ok, earlyCollapse.Y)
	}

	tester.Advance(300 * time.Millisecond)
	settledReply, ok := tester.Find("All 200 checks passed.")
	if !ok || math.Abs(float64(settledReply.Y-collapsedReply.Y)) > 1 {
		t.Fatalf("collapsed reply settled at y=%v, want %v", settledReply.Y, collapsedReply.Y)
	}
}

// One frame of the native tester is 16 ms. A full-height scroll should
// decelerate into the content boundary, including when closing the group.
func TestLongTailDisclosureFrames(t *testing.T) {
	v := completedTailToolFixture(200)
	ui := n.NewTester(v.View, 1240, 760)
	defer ui.Close()
	ui.Advance(time.Second)
	const heading = "200 次工具调用"
	for _, opening := range []bool{true, false} {
		before := ui.Stats().Made
		if err := ui.Click(heading); err != nil {
			t.Fatal(err)
		}
		// The mounted commands already have a reactive opacity binding.
		// Closing needs the heading and controls, not a new tree per command.
		if made := ui.Stats().Made - before; !opening && made > 100 {
			t.Errorf("collapse click rebuilt the visible tools (%d new nodes)", made)
		}
		rev := v.transcriptRev("s").Peek()
		prev, _ := ui.Find(heading)
		var steps []float32
		for frame := range 10 {
			ui.Frame()
			cur, ok := ui.Find(heading)
			if !ok {
				t.Fatal("lost heading", frame)
			}
			step := cur.Y - prev.Y
			if opening {
				step = -step
			}
			if step < -0.5 {
				t.Fatalf("opening=%v frame=%d scroll reversed by %v", opening, frame, step)
			}
			steps = append(steps, step)
			prev = cur
			if frame == 5 && rev != v.transcriptRev("s").Peek() {
				t.Errorf("opening=%v disclosure invalidated the entire transcript on a motion-only frame", opening)
			}
		}
		if steps[2] < 1 || steps[9] >= steps[8] || steps[9] > steps[5]/2 {
			t.Errorf("opening=%v expected movement by frame 3 and a gentle landing, got %v", opening, steps)
		}
		ui.Advance(time.Second)
	}
}

func TestLongTailDisclosureRefreshesDuringMotion(t *testing.T) {
	v := completedTailToolFixture(200)
	ui := n.NewTester(v.View, 1240, 760)
	defer ui.Close()
	ui.Advance(time.Second)
	if err := ui.Click("200 次工具调用"); err != nil {
		t.Fatal(err)
	}
	ui.Frame()
	ui.Frame()
	d := v.Model.Details["s"]
	d.Items = append(d.Items, domain.Item{ID: "extra", TurnID: "t", Kind: "tool", Name: "additional command", Presentation: "command", Final: true})
	v.Model.Details["s"] = d
	v.Sync()
	ui.Frame()
	if !ui.HasText("201 次工具调用") || !v.toolsAnimating {
		t.Fatal("new call did not update the heading during expansion")
	}
	ui.Advance(time.Second)
	if err := ui.Click("201 次工具调用"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	if ui.HasText("go test ./internal/ui -run Step0") || v.toolsAnimating {
		t.Fatal("updated disclosure did not settle closed")
	}
}
