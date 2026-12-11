package conversationui

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"

	"shioji/internal/domain"
)

func assertTesterClean(t *testing.T, tt *n.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if st := tt.StaticEffects(); len(st) > 0 {
		t.Fatalf("static effects: %v", st)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}

func TestUsageLimitNoticeDoesNotReplayEntranceOnSessionMount(t *testing.T) {
	turn := domain.Turn{ID: "existing-limit", Status: domain.ExecutionFailed, UsageLimit: &domain.UsageLimit{}}
	var height float32
	tester := n.NewTester(func() {
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ComposerNotice(ComposerNoticeOptions{
				Warning:   func() (domain.Turn, string) { return turn, "" },
				Surface:   s.Hex("#f1f1f3"),
				Ink:       s.Hex("#18181b"),
				Muted:     s.Hex("#66666e"),
				TideWidth: 76,
				BottomGap: 8,
			}).Key("usage-limit")
			n.Box().Key("below").Style(s.Width(s.Fill), s.Height(10)).DrawOver(func(_ *n.Painter, r n.Rect) { height = r.Y })
		})
	}, 420, 200)
	defer tester.Close()

	// An already-present usage limit on initial mount (e.g. switching sessions) must appear
	// settled at its full height immediately instead of replaying a 220ms entrance + 420ms tide.
	if height < 48 {
		t.Fatalf("existing usage limit started collapsed at height %g instead of settled", height)
	}
	if tester.FrameRequested() || tester.Timers() > 0 {
		t.Fatalf("existing usage limit replayed animation frames or timers on mount: frame=%v timers=%d", tester.FrameRequested(), tester.Timers())
	}
	assertTesterClean(t, tester)
}

func TestComposerNoticeAnimatesEntranceExitAndCountdown(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	reset := now.Add(5 * time.Second)
	activeTurn := n.NewSignalFunc(domain.Turn{}, nil)
	var height float32
	var retried bool

	tester := n.NewTesterWith(func() {
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ComposerNotice(ComposerNoticeOptions{
				Warning:   func() (domain.Turn, string) { return activeTurn.Get(), "" },
				Surface:   s.Hex("#f1f1f3"),
				Ink:       s.Hex("#18181b"),
				Muted:     s.Hex("#66666e"),
				TideWidth: 76,
				BottomGap: 8,
				OnRetry:   func(n.Rect) { retried = true },
			})
			n.Box().Key("below").Style(s.Width(s.Fill), s.Height(10)).DrawOver(func(_ *n.Painter, r n.Rect) { height = r.Y })
		})
	}, 420, 200, n.TesterOptions{Now: now})
	defer tester.Close()

	if height != 0 {
		t.Fatalf("inactive notice occupied height %g", height)
	}

	activeTurn.Set(domain.Turn{ID: "t1", Status: domain.ExecutionFailed, UsageLimit: &domain.UsageLimit{ResetAt: &reset}})
	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	if height <= 0 || height >= 56 {
		t.Fatalf("expected mid-entrance height, got %g", height)
	}
	tester.Advance(500 * time.Millisecond)
	if height < 48 || !tester.HasText("预计 00:00:05 后重置") {
		t.Fatalf("expected settled notice with countdown, height=%g texts=%v", height, tester.Texts())
	}
	if err := tester.Click("重试"); err != nil {
		t.Fatalf("click retry: %v", err)
	}
	if !retried {
		t.Fatal("expected retry callback to fire")
	}

	tester.Advance(5 * time.Second)
	if !tester.HasText("预计重置时间已到") {
		t.Fatalf("expected expired countdown text, got %v", tester.Texts())
	}

	activeTurn.Set(domain.Turn{})
	tester.Frame()
	tester.Advance(300 * time.Millisecond)
	if height > 0.5 {
		t.Fatalf("expected collapsed notice height 0, got %g", height)
	}
	assertTesterClean(t, tester)
}
