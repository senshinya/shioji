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
