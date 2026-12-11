package conversationui

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"

	"shioji/internal/domain"
)

func TestAntigravityQuotaHistoryRequiresFinalProviderWarning(t *testing.T) {
	const warning = "⚠ Individual quota reached. Please upgrade your subscription to increase your limits."
	now := time.Unix(1_000_000, 0)
	completed := now.Add(-time.Minute)
	for _, tc := range []struct {
		name, harness, kind, text, want string
		final                           bool
		completed                       *time.Time
	}{
		{"no reset", "antigravity", "assistant", warning, "重置时间暂未知", true, &completed},
		{"invalid reset", "antigravity", "assistant", warning + " Resets in later.", "重置时间暂未知", true, &completed},
		{"no completion date", "antigravity", "assistant", warning + " Resets in 3h50m52s.\r\n", "重置时间暂未知", true, nil},
		{"zero delay", "antigravity", "assistant", warning + " Resets in 0s.", "预计重置时间已到", true, &completed},
		{"ordinary inline text", "antigravity", "assistant", "Example: " + warning, "", true, &completed},
		{"warning quoted before prose", "antigravity", "assistant", warning + "\nMore details.", "", true, &completed},
		{"other harness", "codex", "assistant", warning, "", true, &completed},
		{"user message", "antigravity", "user", warning, "", true, &completed},
		{"streaming text", "antigravity", "assistant", warning, "", false, &completed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := domain.Item{ID: "reply", TurnID: "turn", Kind: tc.kind, Text: tc.text, Final: tc.final}
			body, _, found := SplitAntigravityQuotaWarning(tc.harness, item)
			detail := domain.SessionDetail{
				Session: domain.Session{HarnessID: tc.harness},
				Turns:   []domain.Turn{{ID: "turn", Status: domain.ExecutionCompleted, CompletedAt: tc.completed}},
				Items:   []domain.Item{item},
			}
			turn, source := ComposerWarning(detail, domain.Turn{}, detail.Session.HarnessID)
			if tc.want == "" {
				if found || body != tc.text || turn.UsageLimit != nil || source != "" {
					t.Fatalf("ordinary content changed: %q", body)
				}
				return
			}
			if !found || body != "" || turn.UsageLimit == nil || source != item.ID {
				t.Fatalf("standalone warning was not recognized: %q", body)
			}
			tester := n.NewTesterWith(func() {
				ComposerNotice(ComposerNoticeOptions{
					Warning:     func() (domain.Turn, string) { return turn, source },
					Surface:     s.Hex("#f1f1f3"),
					Ink:         s.Hex("#18181b"),
					Muted:       s.Hex("#66666e"),
					TideWidth:   52,
					RetryHeight: func() float32 { return 44 },
				})
			}, 350, 100, n.TesterOptions{Now: now})
			defer tester.Close()
			if !tester.HasText(tc.want) || tester.FrameRequested() || tester.Timers() > 0 {
				t.Fatalf("expected %q without a pending countdown (frame=%v timers=%d texts=%v)", tc.want, tester.FrameRequested(), tester.Timers(), tester.Texts())
			}
			assertTesterClean(t, tester)
		})
	}
}
