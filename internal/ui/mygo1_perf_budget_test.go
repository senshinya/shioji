package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"shioji/internal/app"
	"shioji/internal/domain"

	n "github.com/egoist/mygo/ui"
)

func mygo1BudgetModel(sessionCount int) *app.Model {
	m := layoutModel()
	sessions := make([]domain.Session, 0, sessionCount)
	now := time.Now()
	for i := range sessionCount {
		id := fmt.Sprintf("s-%02d", i)
		if i == 0 {
			id = "s"
		}
		sessions = append(sessions, domain.Session{
			ID:          id,
			WorkspaceID: "w",
			Title:       fmt.Sprintf("Session %02d", i),
			Status:      domain.ExecutionCompleted,
		})
	}
	m.Snapshot.Sessions = sessions
	d := m.Details["s"]
	d.Session = sessions[0]
	d.Turns = []domain.Turn{{ID: "t1", Order: 1, Status: domain.ExecutionRunning, StartedAt: &now}}
	d.Items = []domain.Item{
		{ID: "u1", TurnID: "t1", Kind: "user", Text: "Explain retained-mode signals.", Final: true, Order: 1},
		{ID: "a1", TurnID: "t1", Kind: "assistant", Text: "Initial streaming reply.", Final: false, Order: 2},
	}
	m.Details["s"] = d
	return m
}

func TestMyGo1ReactivityHygieneAcrossViews(t *testing.T) {
	m := mygo1BudgetModel(12)
	v := New(m, nil, "")
	tt := n.NewTester(v.View, 1440, 900)
	t.Cleanup(tt.Close)
	v.Sync()
	tt.Advance(250 * time.Millisecond)

	// 1. Streaming delta in conversation view
	d := m.Details["s"]
	d.Items[1].Text += " More streamed prose arriving cleanly."
	m.Details["s"] = d
	v.Sync()
	tt.Advance(250 * time.Millisecond)

	// 2. Toggle inspector
	m.Inspectors["s"] = true
	v.Sync()
	tt.Advance(250 * time.Millisecond)
	m.Inspectors["s"] = false
	v.Sync()
	tt.Advance(250 * time.Millisecond)

	// 3. Switch to Home and back
	m.SessionID = ""
	v.Sync()
	tt.Advance(250 * time.Millisecond)
	m.SessionID = "s"
	v.Sync()
	tt.Advance(250 * time.Millisecond)

	// 4. Open Devices page and close
	v.devices = true
	v.Sync()
	tt.Advance(250 * time.Millisecond)
	v.devices = false
	v.Sync()
	tt.Advance(250 * time.Millisecond)

	if got := tt.Untracked(); len(got) > 0 {
		t.Errorf("untracked signal reads (%d):\n%v", len(got), got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Errorf("owned signal writes (%d):\n%v", len(got), got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Errorf("static effects (%d):\n%v", len(got), got)
	}
}

func TestMyGo1HotPathStreamingDividend(t *testing.T) {
	m := mygo1BudgetModel(20)
	v := New(m, nil, "")
	tt := n.NewTester(v.View, 1440, 900)
	t.Cleanup(tt.Close)
	tt.SetPreferences(n.Preferences{ReduceMotion: true})
	v.Sync()
	tt.Advance(250 * time.Millisecond)

	// Warm up one delta so markdown.Stream paragraph is mounted and settled.
	d := m.Details["s"]
	d.Items[1].Text += " warm"
	m.Details["s"] = d
	v.Sync()
	tt.Frame()

	before := tt.Stats()
	const deltas = 30
	for i := range deltas {
		d = m.Details["s"]
		d.Items[1].Text += fmt.Sprintf(" tok%d", i)
		m.Details["s"] = d
		v.Sync()
		tt.Frame()
	}
	after := tt.Stats()

	made := after.Made - before.Made
	bindings := after.Bindings - before.Bindings
	t.Logf("30 streaming token deltas (20 sidebar sessions): Made=%d Bindings=%d Painted=%d Reused=%d",
		made, bindings, after.Painted-before.Painted, after.Reused-before.Reused)

	// Retained markdown.Stream updates the mounted paragraph's text signal in place
	// without rebuilding toolbar, sidebar, composer, or transcript list rows.
	if made > 0 {
		t.Fatalf("expected 0 new UI nodes across %d streaming prose deltas, got Made=%d", deltas, made)
	}
	if bindings > deltas*20 {
		t.Fatalf("excessive reactive bindings across %d streaming deltas: Bindings=%d", deltas, bindings)
	}
	if after.Reused <= before.Reused {
		t.Fatalf("expected retained scene subtree reuse during streaming, Reused delta=%d", after.Reused-before.Reused)
	}
}

func TestMyGo1HotPathHoverZeroBindingsAndNodes(t *testing.T) {
	m := mygo1BudgetModel(15)
	v := New(m, nil, "")
	tt := n.NewTester(v.View, 1440, 900)
	t.Cleanup(tt.Close)
	tt.SetPreferences(n.Preferences{ReduceMotion: true})
	v.Sync()
	tt.Advance(250 * time.Millisecond)

	row1, ok := tt.Find("Session 01")
	if !ok {
		t.Fatal("missing sidebar row Session 01")
	}
	row2, ok := tt.Find("Session 02")
	if !ok {
		t.Fatal("missing sidebar row Session 02")
	}
	sendBtn, ok := tt.Find("发送")
	if !ok {
		t.Fatal("missing composer send button")
	}

	// Prime pointer position before measuring steady-state hover transitions.
	tt.MoveTo(n.Point{X: 10, Y: 10})
	before := tt.Stats()
	for range 5 {
		tt.MoveTo(row1.Center())
		tt.MoveTo(row2.Center())
		tt.MoveTo(sendBtn.Center())
		tt.MoveTo(n.Point{X: 10, Y: 10})
	}
	after := tt.Stats()

	made := after.Made - before.Made
	bindings := after.Bindings - before.Bindings
	t.Logf("20 hover transitions: Made=%d Bindings=%d Painted=%d Reused=%d",
		made, bindings, after.Painted-before.Painted, after.Reused-before.Reused)

	if made != 0 {
		t.Fatalf("expected 0 nodes made during hover transitions, got Made=%d", made)
	}
	if bindings != 0 {
		t.Fatalf("expected 0 reactive bindings during s.Hover transitions, got Bindings=%d", bindings)
	}
}

func TestMyGo1HotPathSidebarRowSignalIsolation(t *testing.T) {
	m := mygo1BudgetModel(25)
	v := New(m, nil, "")
	tt := n.NewTester(v.View, 1440, 900)
	t.Cleanup(tt.Close)
	tt.SetPreferences(n.Preferences{ReduceMotion: true})
	v.Sync()
	tt.Advance(250 * time.Millisecond)

	before := tt.Stats()
	for i := range 10 {
		m.Snapshot.Sessions[1].Title = fmt.Sprintf("Updated Title %d", i)
		v.Sync()
		tt.Frame()
	}
	after := tt.Stats()

	made := after.Made - before.Made
	bindings := after.Bindings - before.Bindings
	t.Logf("10 single-session title updates (25 sessions): Made=%d Bindings=%d Painted=%d Reused=%d",
		made, bindings, after.Painted-before.Painted, after.Reused-before.Reused)

	if made != 0 {
		t.Fatalf("expected 0 nodes made on single sidebar title updates, got Made=%d", made)
	}
	if bindings > 60 {
		t.Fatalf("excessive bindings on 10 single-row title updates: Bindings=%d", bindings)
	}
}

func TestMyGo1EvictedHistoryPrunesStreamItemSignalCache(t *testing.T) {
	m := mygo1BudgetModel(3)
	largeReply := strings.Repeat("历史回复内容", 32*1024)
	m.Details["s-01"] = domain.SessionDetail{
		Session: m.Snapshot.Sessions[1],
		Turns:   []domain.Turn{{ID: "t-bg", Status: domain.ExecutionCompleted}},
		Items: []domain.Item{
			{ID: "a-bg", TurnID: "t-bg", Kind: "assistant", Text: largeReply, Final: true, Order: 1},
		},
	}
	v := New(m, nil, "")
	v.Sync()

	bgKey := streamItemKey("s-01", "a-bg")
	sig := v.signals().streamItems[bgKey]
	if sig == nil || sig.text.Peek() != largeReply {
		t.Fatalf("expected streamItems[%q] to hold large reply before eviction", bgKey)
	}

	// Evict background session history from model cache.
	delete(m.Details, "s-01")
	v.Sync()

	if _, exists := v.signals().streamItems[bgKey]; exists {
		t.Fatalf("expected evicted session streamItems[%q] to be pruned", bgKey)
	}
	if got := sig.text.Peek(); got != "" {
		t.Fatalf("expected evicted signal text to be cleared, got len=%d", len(got))
	}
}

func TestMyGo1TurnUsageUpdateRefreshesReplyFooter(t *testing.T) {
	m := mygo1BudgetModel(2)
	in1 := int64(1212)
	out1 := int64(300)
	dur1 := int64(2000)
	completed := time.Now()
	m.Details["s"] = domain.SessionDetail{
		Session: m.Snapshot.Sessions[0],
		Turns: []domain.Turn{{
			ID:           "t1",
			Status:       domain.ExecutionCompleted,
			CompletedAt:  &completed,
			DurationMS:   &dur1,
			InputTokens:  &in1,
			OutputTokens: &out1,
		}},
		Items: []domain.Item{
			{ID: "u1", TurnID: "t1", Kind: "user", Text: "hello", Final: true, Order: 1},
			{ID: "a1", TurnID: "t1", Kind: "assistant", Text: "world", Final: true, Order: 2},
		},
	}
	v := New(m, nil, "")
	tt := n.NewTester(v.View, 1280, 800)
	t.Cleanup(tt.Close)
	tt.SetPreferences(n.Preferences{ReduceMotion: true})
	v.Sync()
	tt.Advance(200 * time.Millisecond)

	hasText := func(substr string) bool {
		for _, txt := range tt.Texts() {
			if strings.Contains(txt, substr) {
				return true
			}
		}
		return false
	}
	if !hasText("1.2k") {
		t.Fatalf("expected initial formatted input tokens (1.2k) in reply footer, texts=%v", tt.Texts())
	}

	revBefore := v.transcriptRev("s").Peek()
	in2 := int64(4321)
	d := m.Details["s"]
	d.Turns[0].InputTokens = &in2
	m.Details["s"] = d
	v.Sync()
	tt.Frame()

	if v.transcriptRev("s").Peek() == revBefore {
		t.Fatal("expected transcriptRev to bump when turn InputTokens is corrected")
	}
	if !hasText("4.3k") {
		t.Fatalf("expected corrected input tokens (4.3k) in reply footer, texts=%v", tt.Texts())
	}
	if hasText("1.2k") {
		t.Fatalf("expected stale input tokens (1.2k) to be replaced, texts=%v", tt.Texts())
	}
}
