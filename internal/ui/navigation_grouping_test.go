package ui

import (
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func groupingFixture(now time.Time) *app.Model {
	m := layoutModel()
	m.LocalDeviceID = "A"
	m.LocalDeviceName = "这台 Mac"
	m.Snapshot.DeviceID = "A"
	m.Snapshot.Workspaces = []domain.Workspace{
		{ID: "w", DeviceID: "A", Name: "Example"},
		{ID: "remote", DeviceID: "B", Name: "Remote workspace"},
	}
	m.Connections = []app.DeviceConnection{{ID: "air", DeviceID: "B", Name: "MacBook Air"}}
	m.Snapshot.Sessions = []domain.Session{
		{ID: "s-attention", WorkspaceID: "w", Title: "Needs approval", Status: domain.ExecutionRunning, HarnessID: "claude"},
		{ID: "s-running", WorkspaceID: "remote", Title: "Remote running", Status: domain.ExecutionRunning, HarnessID: "codex"},
		{ID: "s-complete", WorkspaceID: "w", Title: "Fresh reply", Status: domain.ExecutionCompleted, HarnessID: "antigravity"},
		{ID: "s-recent", WorkspaceID: "w", Title: "Older idle", Status: domain.ExecutionIdle, HarnessID: "deepseek"},
		{ID: "s-pinned", WorkspaceID: "remote", Title: "Pinned task", Status: domain.ExecutionRunning, HarnessID: "claude"},
	}
	req := domain.PendingRequest{ID: "req-1", SessionID: "s-attention", Kind: "approval", Title: "Allow command", State: domain.RequestPending}
	m.Snapshot.PendingRequests = []domain.PendingRequest{req}
	m.Details["s-attention"] = domain.SessionDetail{
		Session:  m.Snapshot.Sessions[0],
		Requests: []domain.PendingRequest{req},
	}
	m.CompletedReplies = map[string]app.CompletedReply{
		"s-complete": {Unread: true},
	}
	today := app.StartOfDay(now)
	m.Snapshot.SessionInputTimes = map[string]time.Time{
		"s-attention": today.Add(9*time.Hour + 15*time.Minute),
		"s-running":   today.Add(11*time.Hour + 40*time.Minute),
		"s-complete":  today.AddDate(0, 0, -1).Add(19*time.Hour + 5*time.Minute),
		"s-recent":    today.AddDate(0, 0, -10).Add(8 * time.Hour),
		"s-pinned":    today.Add(12 * time.Hour),
	}
	m.WorkspaceID = "w"
	m.SessionID = "s-recent"
	m.Drafts["home"], m.Drafts["session:s-recent"] = "home draft", "recent draft"
	return m
}

func TestFlatSidebarSectionsOrderAndDescendingSort(t *testing.T) {
	now := time.Now()
	today := app.StartOfDay(now)
	m := groupingFixture(now)
	m.Navigation.Pinned = []app.SessionLocation{{DeviceID: "B", WorkspaceID: "remote", SessionID: "s-pinned"}}
	m.Snapshot.Sessions = append(m.Snapshot.Sessions,
		domain.Session{ID: "s-today-early", WorkspaceID: "w", Title: "Today early", Status: domain.ExecutionCompleted, HarnessID: "codex"},
		domain.Session{ID: "s-today-late", WorkspaceID: "w", Title: "Today late", Status: domain.ExecutionCompleted, HarnessID: "claude"},
		domain.Session{ID: "s-yesterday-read", WorkspaceID: "w", Title: "Yesterday read", Status: domain.ExecutionCompleted, HarnessID: "codex"},
	)
	m.Snapshot.SessionInputTimes["s-today-early"] = today.Add(8 * time.Hour)
	m.Snapshot.SessionInputTimes["s-today-late"] = today.Add(10 * time.Hour)
	m.Snapshot.SessionInputTimes["s-yesterday-read"] = today.AddDate(0, 0, -1).Add(14 * time.Hour)

	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1280, 800)
	v.Sync()
	ui.Advance(400 * time.Millisecond)

	order := []string{"置顶", "Pinned task", "分区：待我处理", "Needs approval", "Fresh reply", "分区：进行中", "Remote running", "分区：今天", "Today late", "Today early", "分区：昨天", "Yesterday read", "分区：更早", "Older idle"}
	prevY := float32(-1)
	for _, label := range order {
		r, ok := ui.Find(label)
		if !ok {
			t.Fatalf("missing flat sidebar element %q in %v", label, ui.Texts())
		}
		if r.Y <= prevY {
			t.Fatalf("element %q at Y=%.1f not below previous Y=%.1f", label, r.Y, prevY)
		}
		prevY = r.Y
	}
}

func TestFlatSidebarEmptyState(t *testing.T) {
	m := layoutModel()
	m.Snapshot.Sessions = nil
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1280, 800)
	v.Sync()
	ui.Advance(300 * time.Millisecond)
	if !ui.HasText("暂无会话") {
		t.Fatalf("expected empty sidebar placeholder, got %v", ui.Texts())
	}
}

func TestFlatSidebarDayHeadingCollapseAndStatusFLIP(t *testing.T) {
	now := time.Now()
	m := groupingFixture(now)
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1280, 800)
	ui.Advance(400 * time.Millisecond)

	// Unread completed session starts in 待我处理; opening it returns it to 昨天.
	attHeading, okAtt := ui.Find("分区：待我处理")
	runHeading, okRun := ui.Find("分区：进行中")
	freshBefore, okFresh := ui.Find("Fresh reply")
	if !okAtt || !okRun || !okFresh || freshBefore.Y <= attHeading.Y || freshBefore.Y >= runHeading.Y {
		t.Fatalf("expected unread completed session Fresh reply inside 待我处理 before open: att=%.1f fresh=%.1f run=%.1f", attHeading.Y, freshBefore.Y, runHeading.Y)
	}
	if err := ui.Click("Fresh reply"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(400 * time.Millisecond)
	yestHeading, okYest := ui.Find("分区：昨天")
	freshAfter, okFreshAfter := ui.Find("Fresh reply")
	if !okYest || !okFreshAfter || freshAfter.Y <= yestHeading.Y {
		t.Fatalf("expected opened Fresh reply to return to 昨天: yest=%.1f fresh=%.1f", yestHeading.Y, freshAfter.Y)
	}
	// Switch away so Fresh reply appears only in the sidebar when verifying collapse.
	if err := ui.Click("Older idle"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(300 * time.Millisecond)

	if err := ui.Click("分区：昨天"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(300 * time.Millisecond)
	if ui.HasText("Fresh reply") {
		t.Fatal("expected yesterday session hidden after collapsing 昨天 heading")
	}
	if err := ui.Click("分区：昨天"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(300 * time.Millisecond)
	if !ui.HasText("Fresh reply") {
		t.Fatal("expected yesterday session restored after re-expanding 昨天")
	}

	// Resolving pending request moves Needs approval smoothly from 待我处理 -> 进行中.
	before, _ := ui.Find("Needs approval")
	delete(m.Details, "s-attention")
	m.Snapshot.PendingRequests = nil
	v.Sync()
	ui.Frame()
	ui.Advance(60 * time.Millisecond)
	mid, ok := ui.Find("Needs approval")
	if !ok {
		t.Fatal("moving session vanished mid-FLIP")
	}
	ui.Advance(300 * time.Millisecond)
	after, _ := ui.Find("Needs approval")
	if after.Y == before.Y {
		t.Fatalf("session did not move to 进行中: before=%.1f mid=%.1f after=%.1f", before.Y, mid.Y, after.Y)
	}
}

func TestUnreadWorkerCompletionEntersAttentionAndReturnsToTimeGroupOnOpen(t *testing.T) {
	now := time.Now()
	today := app.StartOfDay(now)
	m := layoutModel()
	m.Snapshot.Sessions = []domain.Session{
		{ID: "s-open", WorkspaceID: "w", Title: "Current session", Status: domain.ExecutionIdle, HarnessID: "codex"},
		{
			ID:          "s-done",
			WorkspaceID: "w",
			Title:       "Just finished",
			ThreadID:    "thread-done",
			Status:      domain.ExecutionCompleted,
			HarnessID:   "claude",
			Completion: &domain.ReplyCompletion{
				ID:          "comp-1",
				HistoryRef:  "thread-done",
				Unread:      true,
				CompletedAt: today.AddDate(0, 0, -1).Add(10 * time.Hour),
			},
		},
	}
	m.Snapshot.SessionInputTimes = map[string]time.Time{
		"s-open": today.Add(9 * time.Hour),
		"s-done": today.AddDate(0, 0, -1).Add(10 * time.Hour),
	}
	m.SessionID = "s-open"
	ctrl := app.NewController("")
	v := New(m, ctrl, "")
	ui := n.NewTester(v.View, 1280, 800)
	v.Sync()
	ui.Advance(400 * time.Millisecond)

	// Even with a pre-launch Completion.Unread timestamp (mirroring icon color),
	// the unopened completed session belongs in 待我处理 until opened.
	att, okAtt := ui.Find("分区：待我处理")
	todayH, okToday := ui.Find("分区：今天")
	doneBefore, okDone := ui.Find("Just finished")
	if !okAtt || !okToday || !okDone || doneBefore.Y <= att.Y || doneBefore.Y >= todayH.Y {
		t.Fatalf("expected unread completed session in 待我处理: att=%.1f done=%.1f today=%.1f", att.Y, doneBefore.Y, todayH.Y)
	}
	if ui.HasText("分区：昨天") {
		t.Fatal("yesterday heading should not appear while its only session is in 待我处理")
	}

	// Opening the session immediately returns it to 昨天 and removes the empty 待我处理 section.
	if err := ui.Click("Just finished"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(400 * time.Millisecond)
	if ui.HasText("分区：待我处理") {
		t.Fatalf("待我处理 section should disappear after opening its only unread session: %v", ui.Texts())
	}
	yest, okYest := ui.Find("分区：昨天")
	doneAfter, okDoneAfter := ui.Find("Just finished")
	if !okYest || !okDoneAfter || doneAfter.Y <= yest.Y {
		t.Fatalf("opened session did not move back to 昨天: yest=%.1f done=%.1f", yest.Y, doneAfter.Y)
	}
}
