package ui

import (
	"bytes"
	"math"
	"strings"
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

// Disk/network timing must not change the duration or the curve of the
// reorder. A large arriving transcript must not mount during its frames.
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
	start := ui.Now()
	const body = "完整历史已载入"
	for frame := 1; frame <= 12; frame++ {
		if frame == 3 {
			m.Details["other"] = domain.SessionDetail{
				Session: m.Snapshot.Sessions[1], HistoryLoaded: true,
				Items: []domain.Item{{ID: "reply", Kind: "assistant", Final: true, Text: strings.Repeat("一段较长的 Markdown 正文。\n\n", 40) + body}},
			}
			v.Sync()
		}
		ui.Frame()
		progress := min(1, float32(ui.Now().Sub(start))/float32(180*time.Millisecond))
		// Cross the running group and five newer rows in Today.
		want := before + (26+6*32)*n.EaseOut(progress)
		if got := y("Other session"); math.Abs(float64(got-want)) > .1 {
			t.Fatalf("frame %d: row reached %.1f, want %.1f", frame, got, want)
		}
		if frame >= 3 && progress < 1 {
			if _, ok := ui.Find("会话正文加载骨架"); !ok || ui.HasText(body) {
				t.Fatalf("frame %d mounted long history during the reorder", frame)
			}
		}
	}
	if v.signals().sidebarRev.Peek() != rev {
		t.Fatal("motion refreshed the session catalog")
	}
	ui.Advance(150 * time.Millisecond)
	if _, ok := ui.Find("分区：待我处理"); ok || y("Other session") <= y("分区：今天") || len(v.navigationGeometry.offsets) != 0 {
		t.Fatal("session did not settle in Today")
	}
	if !ui.HasText(body) || v.loadingBlocksComposer() || !v.lists["other"].AtEnd() {
		t.Fatal("history did not open at the latest reply with the composer ready")
	}
}

func TestSidebarCompletionWithShortFinalMessage(t *testing.T) {
	for _, mode := range []string{"cached", "arriving", "previous-turn", "reduced"} {
		t.Run(mode, func(t *testing.T) {
			m := navigationFixture()
			m.WorkerMinor = 39
			now := time.Date(2026, 12, 17, 15, 0, 0, 0, time.Local)
			s := m.Snapshot.Sessions[1]
			s.Completion = &domain.ReplyCompletion{ID: "done", TurnID: "t", Order: 2, CompletedAt: now, Unread: true}
			m.Snapshot.Sessions[1] = s
			m.ApplySnapshot(m.Snapshot)
			const end = "代码已生成"
			code := domain.Item{ID: "code", TurnID: "t", Kind: "assistant", Final: true,
				Text: "```go\n" + strings.Repeat("fmt.Println(42)\n", 80) + "```"}
			prompt := domain.Item{ID: "prompt", TurnID: "t", Kind: "user", Text: "生成代码", Final: true}
			items := []domain.Item{prompt, code, {ID: "final", TurnID: "t", Kind: "assistant", Final: true, Text: end}}
			if mode == "previous-turn" {
				code.TurnID = "previous"
				items[0], items[1] = code, prompt
			}
			detail := domain.SessionDetail{Session: s, HistoryLoaded: true, Items: items}
			if mode != "arriving" {
				m.Details[s.ID] = detail
			}
			v := New(m, app.NewController(""), "")
			ui := n.NewTesterWith(v.View, 1280, 800, n.TesterOptions{Now: now})
			t.Cleanup(ui.Close)
			ui.SetPreferences(n.Preferences{ReduceMotion: mode == "reduced"})
			v.Sync()
			ui.Advance(time.Second)
			if err := ui.Click(s.Title); err != nil {
				t.Fatal(err)
			}
			if m.SessionID != s.ID || m.SessionHasUnreadCompletion(s) {
				t.Fatal("selection or acknowledgement waited for layout")
			}
			if mode == "arriving" {
				ui.Frame()
				ui.Frame()
				m.Details[s.ID] = detail
				v.Sync()
				ui.Frame()
			}
			if mode == "cached" || mode == "arriving" {
				if _, ok := ui.Find("会话正文加载骨架"); !ok || ui.HasText(end) {
					t.Fatal("short final message exposed the preceding code during the reorder")
				}
				ui.Advance(navigationMoveDuration + 50*time.Millisecond)
			}
			if !ui.HasText(end) || !v.lists[s.ID].AtEnd() {
				t.Fatal("latest reply did not appear on time at the end of the transcript")
			}
		})
	}
}

func TestSidebarCompletionHistoryDoesNotWaitForOtherReorders(t *testing.T) {
	for _, mode := range []string{"short", "reduced", "retargeted"} {
		t.Run(mode, func(t *testing.T) {
			m := navigationFixture()
			m.WorkerMinor = 39
			now := time.Now()
			s := m.Snapshot.Sessions[1]
			s.Completion = &domain.ReplyCompletion{ID: "done", TurnID: "t", Order: 1, CompletedAt: now, Unread: true}
			m.Snapshot.Sessions[1] = s
			m.ApplySnapshot(m.Snapshot)
			const body = "结尾的回复"
			text := body
			if mode != "short" {
				text = strings.Repeat("一段较长的 Markdown 正文。\n\n", 40) + body
			}
			m.Details[s.ID] = domain.SessionDetail{Session: s, HistoryLoaded: true,
				Items: []domain.Item{{ID: "reply", Kind: "assistant", Final: true, Text: text}}}
			v := New(m, app.NewController(""), "")
			ui := n.NewTester(v.View, 1280, 800)
			t.Cleanup(ui.Close)
			ui.SetPreferences(n.Preferences{ReduceMotion: mode == "reduced"})
			v.Sync()
			ui.Advance(time.Second)
			if err := ui.Click(s.Title); err != nil {
				t.Fatal(err)
			}
			if mode == "retargeted" {
				ui.Advance(80 * time.Millisecond)
				if ui.HasText(body) || v.loadingBlocksComposer() {
					t.Fatal("only heavy transcript layout should wait for the sidebar")
				}
				m.Snapshot.Sessions[2].Status = domain.ExecutionCompleted
				v.Sync()
				ui.Render()
				ui.Advance(100 * time.Millisecond)
			}
			if !ui.HasText(body) {
				t.Fatal("opening the session unnecessarily delayed the reply")
			}
		})
	}
}

func TestSidebarArchiveKeepsLongHistoryOffCollapseFrames(t *testing.T) {
	for _, mode := range []string{"cached", "arriving", "short", "reduced", "background"} {
		t.Run(mode, func(t *testing.T) {
			m := mygo1BudgetModel(100)
			m.WorkerMinor = 40
			next := m.Snapshot.Sessions[1]
			const end = "相邻会话末尾"
			body := end
			if mode != "short" {
				body = strings.Repeat("## 进度\n\n一段较长的 **Markdown** 正文。\n\n", 40) + end
			}
			detail := domain.SessionDetail{Session: next, HistoryLoaded: true,
				Items: []domain.Item{{ID: "reply", Kind: "assistant", Final: true, Text: body}}}
			if mode != "arriving" {
				m.Details[next.ID] = detail
			}
			if mode == "background" {
				m.SessionID = next.ID
			}
			v := New(m, app.NewController(""), "")
			ui := n.NewTester(v.View, 1280, 800)
			t.Cleanup(ui.Close)
			ui.SetPreferences(n.Preferences{ReduceMotion: mode == "reduced"})
			v.Sync()
			ui.Advance(time.Second)
			y := func() float32 {
				t.Helper()
				row, ok := ui.Find(next.Title)
				if !ok {
					t.Fatal("missing adjacent session")
				}
				return row.Y
			}
			before := y()
			if err := ui.RightClick("Session 00"); err != nil {
				t.Fatal(err)
			}
			feedbackClick(t, ui, "归档会话")
			job := feedbackJob(t, v, "session.archive")
			if m.SessionID != next.ID {
				t.Fatal("selection waited for the archive")
			}
			if mode == "short" || mode == "reduced" || mode == "background" {
				if !ui.HasText(end) {
					t.Fatal("unnecessarily hid adjacent history")
				}
				return
			}
			start := ui.Now()
			for frame := 0; frame <= 12; frame++ {
				if frame == 3 {
					rev := v.signals().sidebarRev.Peek()
					m.Snapshot.Sessions[0].Archived = true
					m.Details[next.ID] = detail
					job.Apply(m, nil, nil)
					v.Sync()
					ui.Render()
					if delta := v.signals().sidebarRev.Peek() - rev; delta != 1 {
						t.Fatalf("one archive receipt caused %d sidebar refreshes", delta)
					}
				}
				progress := min(1, float32(ui.Now().Sub(start))/float32(navigationMoveDuration))
				want := before - 32*n.EaseInOut(progress)
				if got := y(); math.Abs(float64(got-want)) > .1 {
					t.Fatalf("frame %d: adjacent row reached %.2f, want %.2f", frame, got, want)
				}
				if frame >= 3 || mode == "cached" {
					if ui.HasText(end) {
						t.Fatalf("frame %d mounted long history during archive", frame)
					}
					if _, ok := ui.Find("会话正文加载骨架"); !ok {
						t.Fatalf("frame %d lost the placeholder", frame)
					}
					// A cold read begins its normal composer fade at zero opacity.
					if (mode == "cached" || frame > 3) && v.loadingBlocksComposer() {
						t.Fatalf("frame %d blocked input", frame)
					}
				}
				ui.Frame()
			}
			if !ui.HasText(end) || !v.lists[next.ID].AtEnd() {
				t.Fatal("adjacent session did not open at the latest reply after collapse")
			}
		})
	}
}
