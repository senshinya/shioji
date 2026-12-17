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

func TestMyGo1SyncIsO1InCollapsedHistorySize(t *testing.T) {
	m := mygo1BudgetModel(10)
	for i := range 50000 {
		m.Collapsed[fmt.Sprintf("tool-group:hist-%05d/item-%05d", i/20, i)] = true
	}
	for i := range 5 {
		sid := m.Snapshot.Sessions[i].ID
		m.Details[sid] = domain.SessionDetail{
			Session: m.Snapshot.Sessions[i],
			Turns:   []domain.Turn{{ID: "t1", Status: domain.ExecutionCompleted}},
			Items: []domain.Item{
				{ID: "u1", TurnID: "t1", Kind: "user", Text: "prompt", Final: true, Order: 1},
				{ID: "a1", TurnID: "t1", Kind: "assistant", Text: "reply", Final: true, Order: 2},
			},
		}
	}
	v := New(m, nil, "")
	v.Sync()

	start := time.Now()
	for range 10 {
		v.Sync()
	}
	elapsed := time.Since(start)
	t.Logf("10 Sync() calls with 50,000 Collapsed entries across 5 cached sessions: %v", elapsed)
	if elapsed > 25*time.Millisecond {
		t.Fatalf("v.Sync() scaled with Model.Collapsed size: 10 calls took %v (want < 25ms)", elapsed)
	}

	// SetToolDisclosure must still invalidate transcriptRev via CollapsedVersion.
	revBefore := v.transcriptRev("s").Peek()
	m.SetToolDisclosure("tool-group:s/g1", app.ToolOpenedBeforeProse)
	v.Sync()
	if got := v.transcriptRev("s").Peek(); got <= revBefore {
		t.Fatalf("expected SetToolDisclosure to bump transcriptRev (before=%d after=%d)", revBefore, got)
	}
}

func TestBackgroundStatusSyncSkipsUnchangedToolOutput(t *testing.T) {
	m := mygo1BudgetModel(100)
	d := m.Details["s"]
	d.Items = nil
	for i := range 512 {
		d.Items = append(d.Items, domain.Item{
			ID: fmt.Sprint(i), Kind: "command", Final: true,
			Text:  strings.Repeat("output\n ", 2048),
			Parts: []domain.ContentPart{{Kind: "text", Text: strings.Repeat("details ", 2048)}},
		})
	}
	m.Details["s"] = d
	v := New(m, nil, "")
	rev := v.transcriptRev("s")
	v.Sync()
	before := rev.Peek()
	// Take the best of several updates so an unrelated scheduling pause
	// cannot fail the budget for a background status change.
	best := time.Second
	for i := range 6 {
		status := domain.ExecutionRunning
		if i%2 != 0 {
			status = domain.ExecutionCompleted
		}
		m.Snapshot.Sessions[12].Status = status
		start := time.Now()
		v.Sync()
		best = min(best, time.Since(start))
	}
	t.Logf("best status sync with 16 MiB of unchanged tool output: %v", best)
	if best > 5*time.Millisecond {
		t.Errorf("background status sync exceeded 5 ms: %v", best)
	}
	if rev.Peek() != before {
		t.Fatal("background status invalidated the current transcript")
	}
}

func TestTranscriptDetectsToolOutputEdits(t *testing.T) {
	m := mygo1BudgetModel(2)
	d := m.Details["s"]
	d.Items = []domain.Item{{ID: "cmd", Kind: "command", Text: "abc",
		Parts: []domain.ContentPart{{Kind: "text", Text: "old"}}}}
	m.Details["s"] = d
	v := New(m, nil, "")
	rev := v.transcriptRev("s")
	v.Sync()
	check := func() {
		t.Helper()
		before := rev.Peek()
		m.Details["s"] = d
		v.Sync()
		if rev.Peek() == before {
			t.Fatal("tool output change did not refresh the transcript")
		}
	}
	d.Items[0].Text = "abd"
	check()
	d.Items[0].Parts[0].Text = "new"
	check()
	d.Items[0].Text += " more"
	check()
	d.Items = nil
	check()
}

func TestMyGo1FloatingInspectorRailHideShowAnimatesAndExpandKeepsToolbarStable(t *testing.T) {
	m := mygo1BudgetModel(3)
	m.Snapshot.Sessions[0].Title = "这是一个很长的测试会话标题用来验证右边栏展开时标题不会闪烁"
	v := New(m, nil, "")
	tt := n.NewTester(v.View, 1280, 820)
	t.Cleanup(tt.Close)
	v.Sync()
	tt.Advance(300 * time.Millisecond)

	railStart, ok := tt.Find("检查器悬浮入口")
	if !ok {
		t.Fatal("missing floating inspector rail before hide")
	}

	// 1. Clicking hide must smoothly animate the rail out (not teleport in 1 frame).
	if err := tt.Click("收起悬浮轨"); err != nil {
		t.Fatalf("click hide rail: %v", err)
	}
	tt.Advance(80 * time.Millisecond)
	railMid, railMidOK := tt.Find("检查器悬浮入口")
	edgeMid, edgeMidOK := tt.Find("显示检查器悬浮轨")
	if !railMidOK || !edgeMidOK {
		t.Fatalf("expected both rail and edge handle to cross-animate mid-hide (rail=%v edge=%v)", railMidOK, edgeMidOK)
	}
	if railMid.X <= railStart.X+2 {
		t.Fatalf("expected floating rail to slide right during hide animation (startX=%.1f midX=%.1f)", railStart.X, railMid.X)
	}
	_ = edgeMid

	tt.Advance(250 * time.Millisecond)
	if _, stillVisible := tt.Find("检查器悬浮入口"); stillVisible {
		t.Fatal("expected floating rail to unmount after hide animation settles")
	}

	// 2. Clicking show must smoothly animate the rail back in.
	if err := tt.Click("显示检查器悬浮轨"); err != nil {
		t.Fatalf("click show rail: %v", err)
	}
	tt.Advance(80 * time.Millisecond)
	railBackMid, railBackMidOK := tt.Find("检查器悬浮入口")
	if !railBackMidOK || railBackMid.X <= railStart.X+2 {
		t.Fatalf("expected floating rail to slide back from right during show animation (ok=%v startX=%.1f midX=%.1f)", railBackMidOK, railStart.X, railBackMid.X)
	}
	tt.Advance(250 * time.Millisecond)
	railBackEnd, ok := tt.Find("检查器悬浮入口")
	if !ok || railBackEnd.X < railStart.X-1 || railBackEnd.X > railStart.X+1 {
		t.Fatalf("expected floating rail to settle back at original X (ok=%v startX=%.1f endX=%.1f)", ok, railStart.X, railBackEnd.X)
	}

	// 3. Expanding the right sidebar must NOT bump headerRev, must keep the
	// toolbar title strictly inside its heading container (no overflow/flicker),
	// and must settle with FrameRequested()==false.
	d := m.Details["s"]
	d.Turns[0].Status = domain.ExecutionCompleted
	d.Items[1].Final = true
	m.Details["s"] = d
	m.Snapshot.Sessions[0].Title = "开一个新分支做 mygo 升级 1.0.0，迁移指南和完整功能回归验证并且包含较长的会话标题"
	m.Snapshot.Sessions[0].GitBranch = "deps/mygo-v1.0.0"
	v.Sync()
	tt.Resize(1240, 820)
	tt.Advance(300 * time.Millisecond)

	findToolbarTitle := func() (n.Rect, bool) {
		for _, node := range tt.Access().Nodes {
			if node.Label == m.Snapshot.Sessions[0].Title && node.Bounds.X > 250 {
				return n.Rect{
					X: float32(node.Bounds.X),
					Y: float32(node.Bounds.Y),
					W: float32(node.Bounds.W),
					H: float32(node.Bounds.H),
				}, true
			}
		}
		return n.Rect{}, false
	}

	headerRevBefore := v.signals().headerRev.Peek()
	if err := tt.Click("更改"); err != nil {
		t.Fatalf("click inspector changes tab on rail: %v", err)
	}
	if got := v.signals().headerRev.Peek(); got != headerRevBefore {
		t.Fatalf("expanding right inspector must not bump headerRev (before=%d after=%d)", headerRevBefore, got)
	}
	for i := range 25 {
		tt.Frame()
		heading, okH := tt.Find("会话名称")
		titleRect, okT := findToolbarTitle()
		if !okH || !okT {
			t.Fatalf("frame %d: missing heading (%v) or toolbar title (%v)", i, okH, okT)
		}
		if titleRect.X+titleRect.W > heading.X+heading.W+1 {
			t.Fatalf("frame %d: toolbar title [%.1f..%.1f] overflowed heading [%.1f..%.1f]",
				i, titleRect.X, titleRect.X+titleRect.W, heading.X, heading.X+heading.W)
		}
	}
	if tt.FrameRequested() {
		t.Fatal("expected FrameRequested()==false after right sidebar expansion settled")
	}
	if got := v.signals().headerRev.Peek(); got != headerRevBefore {
		t.Fatalf("headerRev bumped during right inspector expansion (before=%d after=%d)", headerRevBefore, got)
	}
}
