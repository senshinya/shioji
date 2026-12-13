package ui

import (
	"bytes"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestSidebarMotionKeepsCatalogStableBetweenFrames(t *testing.T) {
	m := mygo1BudgetModel(100)
	m.SessionID = ""
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1280, 800)
	t.Cleanup(ui.Close)
	v.Sync()
	ui.Advance(time.Second)
	y := func() float32 {
		t.Helper()
		row, ok := ui.Find("Session 00")
		if !ok {
			t.Fatal("missing following session")
		}
		return row.Y
	}
	for _, archiving := range []bool{false, true} {
		before := y()
		if !archiving {
			m.Snapshot.Sessions = append([]domain.Session{{ID: "incoming", WorkspaceID: "w", Title: "Incoming", Status: domain.ExecutionRunning}}, m.Snapshot.Sessions...)
		} else {
			m.Snapshot.Sessions[0].Archived = true
		}
		v.Sync()
		ui.Render()
		rev := v.signals().sidebarRev.Peek()
		for range 4 {
			ui.Frame()
		}
		mid := y()
		incoming, ok := ui.Find("Incoming")
		if !ok || incoming.X <= 2 || incoming.X >= 8 {
			t.Fatalf("archiving=%t, row missing or snapped: %+v", archiving, incoming)
		}
		if delta := v.signals().sidebarRev.Peek() - rev; delta != 0 {
			t.Fatalf("archiving=%t: %d catalog refreshes in four motion frames", archiving, delta)
		}
		ui.Advance(400 * time.Millisecond)
		end := y()
		if archiving && !(end < mid && mid < before) || !archiving && !(before < mid && mid < end) {
			t.Fatalf("archiving=%t: following row jumped %.1f → %.1f → %.1f", archiving, before, mid, end)
		}
	}
}

func TestSidebarStatusKeepsIconTransitionAcrossGroups(t *testing.T) {
	m := navigationFixture()
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1280, 800)
	t.Cleanup(ui.Close)
	v.Sync()
	ui.Advance(time.Second)
	ink := func(label string) []byte {
		t.Helper()
		r, ok := ui.Find(label + "other")
		if !ok {
			t.Fatal(label)
		}
		// Exclude the breathing dot in the lower right.
		r.W = 9
		return contextPixels(ui, r)
	}
	before := ink("会话图标：")
	m.Snapshot.Sessions[1].Status = domain.ExecutionRunning
	v.Sync()
	ui.Render()
	for range 4 {
		ui.Frame()
	}
	middle := ink("会话运行状态：")
	ui.Advance(300 * time.Millisecond)
	end := ink("会话运行状态：")
	if bytes.Equal(middle, end) || bytes.Equal(before, middle) {
		t.Fatal("session icon skipped its intermediate color while moving between groups")
	}
}

func TestSidebarHomeEntryStartsWhenReceiptArrives(t *testing.T) {
	v, ui, job := sendFixture(t, true)
	t.Cleanup(ui.Close)
	ui.Advance(1500 * time.Millisecond)
	before, _ := ui.Find("Layout")
	acceptSend(t, v, job, true)
	ui.Render()
	start, _ := ui.Find("Layout")
	for range 6 {
		ui.Frame()
	}
	middle, _ := ui.Find("Layout")
	ui.Advance(400 * time.Millisecond)
	end, _ := ui.Find("Layout")
	if start.Y != before.Y || !(start.Y < middle.Y && middle.Y < end.Y) {
		t.Fatalf("delayed receipt skipped the row entrance: %.1f → %.1f → %.1f → %.1f", before.Y, start.Y, middle.Y, end.Y)
	}
}

// Opening a completion can move the selected row past a running section
// and several newer sessions. No single refresh should skip a whole row.
func TestSidebarCompletionMovesContinuouslyIntoToday(t *testing.T) {
	m := navigationFixture()
	m.WorkerMinor = 39
	now := time.Date(2026, 12, 13, 15, 0, 0, 0, time.Local)
	s := &m.Snapshot.Sessions[1]
	s.Revision = 1
	s.Completion = &domain.ReplyCompletion{ID: "done", TurnID: "t", Order: 1, CompletedAt: now.Add(-time.Hour), Unread: true}
	m.Snapshot.SessionInputTimes = map[string]time.Time{"s": now}
	for _, id := range []string{"one", "two", "three", "four"} {
		m.Snapshot.Sessions = append(m.Snapshot.Sessions, domain.Session{ID: id, WorkspaceID: "w", Title: id, Status: domain.ExecutionCompleted})
		m.Snapshot.SessionInputTimes[id] = now.Add(-time.Minute)
	}
	m.ApplySnapshot(m.Snapshot)
	v := New(m, app.NewController(""), "")
	ui := n.NewTesterWith(v.View, 1280, 800, n.TesterOptions{Now: now})
	t.Cleanup(ui.Close)
	v.Sync()
	ui.Advance(time.Second)
	y := func(label string) float32 {
		t.Helper()
		r, ok := ui.Find(label)
		if !ok {
			t.Fatalf("missing %s", label)
		}
		return r.Y
	}
	y("分区：待我处理")
	before := y("Other session")
	if err := ui.Click("Other session"); err != nil {
		t.Fatal(err)
	}
	if m.SessionID != "other" || y("Other session") != before {
		t.Fatal("click must select the session at its previous position")
	}
	rev := v.signals().sidebarRev.Peek()
	last := before
	for frame := range 20 {
		ui.Frame()
		current := y("Other session")
		if current < last || current-last >= 32 || frame < 10 && current == last {
			t.Fatalf("frame %d: selected session jumped or stalled at %.1f → %.1f", frame, last, current)
		}
		last = current
	}
	if _, ok := ui.Find("分区：待我处理"); ok || last <= y("分区：今天") || last-before < 200 || len(v.navigationGeometry.offsets) != 0 {
		t.Fatalf("session did not settle in Today: %.1f → %.1f", before, last)
	}
	if v.signals().sidebarRev.Peek() != rev {
		t.Fatal("motion refreshed the session catalog")
	}
}
