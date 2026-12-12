package ui

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestLiveClockCountdownAndRelativeBoundaries(t *testing.T) {
	t.Run("countdown transitions cleanly across minute and second boundaries", func(t *testing.T) {
		rem := 2*time.Minute + 500*time.Millisecond
		got := formatCountdown(rem)
		if got != "2m" {
			t.Fatalf("initial = %q, want 2m", got)
		}
		wait := nextCountdownBoundary(rem)
		rem -= wait
		if got = formatCountdown(rem); got != "1m" {
			t.Fatalf("after %v: got %q, want 1m (rem=%v)", wait, got, rem)
		}
		wait = nextCountdownBoundary(rem)
		rem -= wait
		if got = formatCountdown(rem); got != "59s" {
			t.Fatalf("after %v: got %q, want 59s (rem=%v)", wait, got, rem)
		}
		wait = nextCountdownBoundary(rem)
		rem -= wait
		if got = formatCountdown(rem); got != "58s" {
			t.Fatalf("after %v: got %q, want 58s (rem=%v)", wait, got, rem)
		}
	})

	t.Run("retry countdown transitions to 即将重试", func(t *testing.T) {
		text, wait := formatRetryCountdown(3200 * time.Millisecond)
		if text != "4s 后" {
			t.Fatalf("got %q, want 4s 后", text)
		}
		rem := 3200*time.Millisecond - wait
		text, _ = formatRetryCountdown(rem)
		if text != "3s 后" {
			t.Fatalf("got %q, want 3s 后", text)
		}
		text, wait = formatRetryCountdown(0)
		if text != "即将重试" || wait != 0 {
			t.Fatalf("at 0: got (%q, %v), want (即将重试, 0)", text, wait)
		}
	})

	t.Run("relative ago boundary wakes at 30s and 1m", func(t *testing.T) {
		d := 10 * time.Second
		if formatRelativeAgo(d) != "刚刚" {
			t.Fatalf("got %q", formatRelativeAgo(d))
		}
		wait := nextRelativeAgoBoundary(d)
		d += wait
		if formatRelativeAgo(d) != "0m前" {
			t.Fatalf("after %v: got %q, want 0m前", wait, formatRelativeAgo(d))
		}
		wait = nextRelativeAgoBoundary(d)
		d += wait
		if formatRelativeAgo(d) != "1m前" {
			t.Fatalf("after %v: got %q, want 1m前", wait, formatRelativeAgo(d))
		}
	})
}

func TestGoalElapsedTicksLocallyWithoutWorkerRefresh(t *testing.T) {
	v, ui := goalLayout(true, false)
	s := &v.Model.Snapshot.Sessions[0]
	goal := *s.Goal
	goal.State = domain.GoalActive
	goal.ElapsedSeconds = 58
	s.Goal = &goal
	d := v.Model.Details[s.ID]
	d.Session = *s
	v.Model.Details[s.ID] = d
	v.Sync()

	ui.Frame()
	r0, ok := ui.Find("58 秒")
	if !ok {
		t.Fatalf("expected initial 58 秒, got %v", ui.Texts())
	}
	// Advance 2s + 50ms: crosses 59 秒 -> 1 分 0 秒, triggering layout invalidation on width growth.
	ui.Advance(2*time.Second + 50*time.Millisecond)
	r1, ok := ui.Find("1 分 0 秒")
	if !ok {
		t.Fatalf("expected live goal clock to advance locally to 1 分 0 秒, got %v", ui.Texts())
	}
	if r1.W <= r0.W {
		t.Fatalf("expected width growth from 58 秒 (%v) to 1 分 0 秒 (%v)", r0, r1)
	}
	// Advance 1 more second (same width): GPU repaints pixels without full View rebuild.
	beforeTick := ui.Image()
	ui.Advance(time.Second)
	if differentPixels(beforeTick, ui.Image(), rectToImage(r1)) == 0 {
		t.Fatal("expected GPU painter to repaint 1 分 0 秒 -> 1 分 1 秒 without worker refresh")
	}
	ui.Frame()
	if _, ok := ui.Find("1 分 1 秒"); !ok {
		t.Fatalf("expected live goal clock to read 1 分 1 秒 after frame, got %v", ui.Texts())
	}

	// Pausing freezes the clock at the reported ElapsedSeconds.
	goal.State = domain.GoalPaused
	s.Goal = &goal
	d.Session = *s
	v.Model.Details[s.ID] = d
	v.Sync()
	ui.Frame()
	ui.Advance(3 * time.Second)
	if _, ok := ui.Find("58 秒"); !ok {
		t.Fatalf("expected paused goal clock to remain frozen at 58 秒, got %v", ui.Texts())
	}
}

func TestWorkDurationTicksLocallyEvenWithInterimDurationMS(t *testing.T) {
	v, ui := sessionWorkFixture(t)
	ui.Frame()
	started := ui.Now().Add(-58 * time.Second)
	interimMS := int64(58_000)
	d := v.Model.Details["s"]
	d.Works = []domain.WorkActivity{
		{
			ID:         "agent-live",
			Kind:       "agent",
			TurnID:     "t",
			Title:      "检查实时计时",
			State:      "running",
			StartedAt:  &started,
			DurationMS: &interimMS, // simulates Claude Code task_progress interim DurationMS
		},
	}
	v.Model.Details["s"] = d
	v.Model.InspectorLayout.Groups = []app.InspectorGroup{{Views: []string{"agents", "background", "changes"}, Selected: "agents"}}
	v.changesFor("s").WorkGroups = nil
	v.Sync()

	ui.Frame()
	if _, ok := ui.Find("58秒"); !ok {
		t.Fatalf("expected initial 58秒, got %v", ui.Texts())
	}
	// Advance 2s + 50ms without any worker event: clock crosses 59秒 -> 1分00秒 and invalidates layout on width growth.
	ui.Advance(2*time.Second + 50*time.Millisecond)
	r1, ok := ui.Find("1分00秒")
	if !ok {
		t.Fatalf("expected running work row to tick locally to 1分00秒 despite interim DurationMS, got %v", ui.Texts())
	}
	beforeTick := ui.Image()
	ui.Advance(time.Second)
	if differentPixels(beforeTick, ui.Image(), rectToImage(r1)) == 0 {
		t.Fatal("expected GPU painter to repaint work duration 1分00秒 -> 1分01秒")
	}
	ui.Frame()
	if _, ok := ui.Find("1分01秒"); !ok {
		t.Fatalf("expected running work row to read 1分01秒 after frame, got %v", ui.Texts())
	}

	// Open detail view and verify header live clock also ticks locally.
	if err := ui.Click("查看子 Agent：检查实时计时"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(2 * time.Second)
	ui.Frame()
	if _, ok := ui.Find("1分03秒"); !ok {
		t.Fatalf("expected running work detail header to tick locally to 1分03秒, got %v", ui.Texts())
	}
}

func TestTurnRetryBannerCountsDownLocallyWithoutWorkerRefresh(t *testing.T) {
	m := layoutModel()
	now := time.Now()
	d := m.Details["s"]
	d.Session.Status = domain.ExecutionRunning
	m.Snapshot.Sessions[0].Status = domain.ExecutionRunning
	d.Turns = []domain.Turn{
		{
			ID:        "t-retry",
			Status:    domain.ExecutionRunning,
			StartedAt: &now,
			Retry: &domain.TurnRetry{
				Attempt:     2,
				MaxAttempts: 5,
				DelayMS:     5000,
				Reason:      "529 overloaded",
			},
		},
	}
	d.Items = []domain.Item{
		{ID: "u1", TurnID: "t-retry", Kind: "user", Text: "继续", Status: "sent", Final: true},
	}
	m.Details["s"] = d
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1100, 760)
	v.Sync()
	ui.Frame()

	if _, ok := ui.Find("5s 后"); !ok {
		t.Fatalf("expected initial 5s 后 countdown, got %v", ui.Texts())
	}
	ui.Advance(2 * time.Second)
	ui.Frame()
	if _, ok := ui.Find("3s 后"); !ok {
		t.Fatalf("expected retry countdown to advance to 3s 后, got %v", ui.Texts())
	}
	ui.Advance(4 * time.Second)
	ui.Frame()
	if _, ok := ui.Find("即将重试"); !ok {
		t.Fatalf("expected retry countdown to settle on 即将重试, got %v", ui.Texts())
	}
}

func TestQuotaPanelResetCountdownTicksLocallyAcrossBoundary(t *testing.T) {
	m := layoutModel()
	target := app.QuotaTarget{ConnectionID: "local", ProfileID: "codex"}.Normalized()
	m.QuotaPanel = app.QuotaPanelPreferences{
		Targets:   []app.QuotaTarget{target},
		ActiveTab: target.Key(),
	}
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1100, 760)
	v.Sync()
	ui.Frame()

	resetAt := ui.Now().Add(61 * time.Second)
	rem := 72.0
	mins := int64(300)
	m.ApplyQuotaResult(target, domain.QuotaKindCodex, protocol.QuotaResult{
		Snapshot: &domain.QuotaSnapshot{
			HarnessID: "codex",
			Kind:      domain.QuotaKindCodex,
			FetchedAt: ui.Now(),
			Windows: []domain.QuotaWindow{
				{ID: "primary", WindowMinutes: &mins, RemainingPercent: &rem, ResetAt: &resetAt},
			},
		},
	}, nil, ui.Now())
	if err := ui.Click("额度"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(300 * time.Millisecond)
	ui.Frame()

	if _, ok := ui.Find("1m后重置"); !ok {
		t.Fatalf("expected 1m后重置 initially, got %v", ui.Texts())
	}
	// Advance 3s: crosses 60s -> 58s without requiring a 15s poll or worker refresh.
	ui.Advance(3 * time.Second)
	ui.Frame()
	if _, ok := ui.Find("58s后重置"); !ok {
		t.Fatalf("expected quota reset countdown to transition locally to 58s后重置, got %v", ui.Texts())
	}
}

func rectToImage(r n.Rect) image.Rectangle {
	return image.Rect(int(r.X), int(r.Y), int(r.X+r.W)+1, int(r.Y+r.H)+1)
}

func TestScheduleRunningHistoryRowTicksLocally(t *testing.T) {
	m := layoutModel()
	v := New(m, nil, "")
	var started time.Time
	task := domain.Schedule{
		ID:          "sched-1",
		Name:        "每日回归",
		WorkspaceID: "w",
		Zone:        "UTC",
		Enabled:     true,
	}
	g := &schedulePageState{}
	ui := n.NewTester(func() {
		c := n.Current()
		if started.IsZero() {
			started = c.Now().Add(-5 * time.Second)
		}
		run := domain.ScheduleRun{
			ID:         "run-live",
			ScheduleID: task.ID,
			At:         started,
			StartedAt:  started,
			State:      domain.ScheduleRunning,
		}
		n.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(12), style.Background(style.Palette.Background)).Children(func() {
			v.scheduleHistoryRow(c.Theme(), g, task, run)
		})
	}, 420, 80)
	ui.Frame()

	if _, ok := ui.Find("持续 5s"); !ok {
		t.Fatalf("expected initial 持续 5s for running schedule, got %v", ui.Texts())
	}
	ui.Advance(3 * time.Second)
	ui.Frame()
	if _, ok := ui.Find("持续 8s"); !ok {
		t.Fatalf("expected running schedule elapsed to tick locally to 持续 8s, got %v", ui.Texts())
	}
}
