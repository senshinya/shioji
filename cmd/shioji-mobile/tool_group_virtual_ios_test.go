package main

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestMobileLongToolGroupVirtualizesAndAnimatesWithoutDeadFrames(t *testing.T) {
	m := app.NewModel()
	m.Connected = true
	m.Preferences.CollapseLatestTools = true
	ws := domain.Workspace{ID: "w1", Name: "Shioji"}
	sess := domain.Session{ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Title: "Virtual tool group"}
	m.Snapshot = domain.Snapshot{DeviceID: "device", Workspaces: []domain.Workspace{ws}, Sessions: []domain.Session{sess}}
	m.SessionID = "s1"

	items := []domain.Item{
		{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "Run checks", Status: "sent", Final: true},
	}
	for i := 0; i < 200; i++ {
		items = append(items, domain.Item{
			ID:           fmt.Sprintf("tool-%03d", i),
			TurnID:       "t1",
			Order:        int64(10 + i),
			Kind:         "tool",
			Presentation: "command",
			Name:         fmt.Sprintf("step-%03d command", i),
			Text:         "ok",
			Final:        true,
		})
	}
	items = append(items, domain.Item{
		ID:     "a2",
		TurnID: "t1",
		Order:  300,
		Kind:   "assistant",
		Text:   "All 200 checks finished.",
		Final:  true,
	})
	m.Details["s1"] = domain.SessionDetail{
		Session:  sess,
		Sequence: 1,
		Turns:    []domain.Turn{{ID: "t1", Status: domain.ExecutionCompleted}},
		Items:    items,
		History:  &domain.HistoryWindow{First: 1, Last: 300},
	}
	// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
	a := &mobileApp{
		mobileShared: newMobileShared(),
		model:        m,
		history:      make(map[string]*mobileTranscriptList),
	}

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)
	tester.Advance(time.Second)

	collapsedReply, ok := tester.Find("All 200 checks finished.")
	if !ok {
		t.Fatal("reply should be visible before expanding")
	}

	// Expand and verify progressive movement + virtualization.
	if err := tester.Click("200 次工具调用"); err != nil {
		t.Fatalf("expand click failed: %v", err)
	}
	tester.Advance(48 * time.Millisecond)
	midExpand, ok := tester.Find("All 200 checks finished.")
	if !ok {
		t.Fatal("reply should still be gliding within viewport during early expand")
	}
	if midExpand.Y <= collapsedReply.Y+50 || midExpand.Y >= 640 {
		t.Fatalf("expected reply to glide smoothly inside viewport, got y=%v (collapsed=%v)", midExpand.Y, collapsedReply.Y)
	}
	if !tester.HasText("step-000 command") {
		t.Fatal("first tool row should be visible while expanded")
	}
	if tester.HasText("step-150 command") {
		t.Fatal("offscreen tool row step-150 should stay virtualized, not materialized")
	}

	tester.Advance(300 * time.Millisecond)
	if tester.HasText("step-150 command") {
		t.Fatal("offscreen tool row step-150 should remain virtualized when settled open")
	}

	// Collapse and verify reply returns into view immediately (no dead frames).
	if err := tester.Click("200 次工具调用"); err != nil {
		t.Fatalf("collapse click failed: %v", err)
	}
	tester.Advance(48 * time.Millisecond)
	earlyCollapse, ok := tester.Find("All 200 checks finished.")
	if !ok || earlyCollapse.Y >= 640 {
		t.Fatalf("reply should re-enter viewport immediately during early collapse, found=%v y=%v", ok, earlyCollapse.Y)
	}
	tester.Advance(300 * time.Millisecond)
	settledReply, ok := tester.Find("All 200 checks finished.")
	if !ok || math.Abs(float64(settledReply.Y-collapsedReply.Y)) > 1 {
		t.Fatalf("collapsed reply settled at y=%v, want %v", settledReply.Y, collapsedReply.Y)
	}
}
