package conversationui

import (
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"

	"shioji/internal/domain"
)

func TestTranscriptRefreshMotionAnimatesFullPageSwapAndOverlap(t *testing.T) {
	detail := domain.SessionDetail{
		Session:       domain.Session{ID: "s1", ThreadID: "t1", Status: domain.ExecutionRunning},
		HistoryLoaded: true,
		History:       &domain.HistoryWindow{First: 1, Last: 2},
		Items: []domain.Item{
			{ID: "m1", Order: 1, Kind: "user", Text: "old question", Final: true},
			{ID: "m2", Order: 2, Kind: "assistant", Text: "old reply", Final: true},
		},
		Turns: []domain.Turn{{ID: "turn-1", Order: 1, Status: domain.ExecutionRunning}},
	}
	var swapping bool
	var motionActive bool
	tester := n.NewTester(func(c *n.Context) {
		n.Column(c).Fill().Children(func() {
			frame := n.Column(c.Key("transcript")).Fill()
			motion := n.Local(frame, "refresh", func() TranscriptRefreshMotion { return TranscriptRefreshMotion{} })
			motion.Observe(c, frame, "s1", detail, detail.Items, !c.Preferences().ReduceMotion, false)
			swapping = motion.Swapping()
			motionActive = motion.active
			frame.Children(func() {
				n.Box(c.Key("content")).FillWidth().Height(80)
			})
		})
	}, 320, 480)

	if motionActive || swapping {
		t.Fatalf("unexpected initial refresh motion: active=%v swapping=%v", motionActive, swapping)
	}

	// Snapshot invalidates the loaded history window while keeping old items on screen.
	detail.History = &domain.HistoryWindow{First: 1, Last: 2, Invalidated: true}
	tester.Frame()
	if motionActive || swapping {
		t.Fatalf("invalidating history must not trigger entrance early: active=%v swapping=%v", motionActive, swapping)
	}

	// Non-overlapping fresh history page arrives (many turns elapsed while backgrounded).
	detail.Session.Status = domain.ExecutionCompleted
	detail.History = &domain.HistoryWindow{First: 20, Last: 21}
	detail.Items = []domain.Item{
		{ID: "m20", Order: 20, Kind: "user", Text: "latest question", Final: true},
		{ID: "m21", Order: 21, Kind: "assistant", Text: "latest answer", Final: true},
	}
	detail.Turns = []domain.Turn{{ID: "turn-9", Order: 9, Status: domain.ExecutionCompleted}}
	tester.Frame()
	if !swapping || !motionActive {
		t.Fatalf("expected full-window swap transition to start: swapping=%v active=%v", swapping, motionActive)
	}
	if !tester.FramePending() {
		t.Fatal("expected pending animation frame during full-window swap transition")
	}

	tester.Advance(100 * time.Millisecond)
	if !motionActive || !swapping {
		t.Fatalf("expected transition still active mid-flight: active=%v swapping=%v", motionActive, swapping)
	}

	tester.Advance(300 * time.Millisecond)
	if motionActive || swapping {
		t.Fatalf("expected transition settled after duration: active=%v swapping=%v", motionActive, swapping)
	}
	if tester.FramePending() {
		t.Fatal("settled refresh motion must not keep requesting frames")
	}

	// Overlapping refresh (tail keeps m21 and appends m22): fade without swap rise.
	detail.History = &domain.HistoryWindow{First: 20, Last: 21, Invalidated: true}
	tester.Frame()
	detail.History = &domain.HistoryWindow{First: 20, Last: 22}
	detail.Items = append(detail.Items, domain.Item{ID: "m22", Order: 22, Kind: "assistant", Text: "appended", Final: true})
	tester.Frame()
	if swapping || !motionActive {
		t.Fatalf("overlapping refresh should cross-fade without swap rise: swapping=%v active=%v", swapping, motionActive)
	}
	tester.Advance(300 * time.Millisecond)
	if motionActive {
		t.Fatal("overlapping refresh did not settle")
	}

	// Unchanged content after invalidation must remain completely still.
	detail.History = &domain.HistoryWindow{First: 20, Last: 22, Invalidated: true}
	tester.Frame()
	detail.History = &domain.HistoryWindow{First: 20, Last: 22}
	tester.Frame()
	if motionActive || swapping {
		t.Fatalf("unchanged history refresh must not animate: active=%v swapping=%v", motionActive, swapping)
	}
}

func TestDeferredNoticeVisibleDelaysTransientAndShowsErrorsImmediately(t *testing.T) {
	active := true
	deferring := true
	visible := false
	tester := n.NewTester(func(c *n.Context) {
		n.Column(c).Fill().Children(func() {
			visible = DeferredNoticeVisible(c, "conn:dev1", active, deferring, 450*time.Millisecond)
		})
	}, 320, 200)

	if visible {
		t.Fatal("transient reconnect notice should stay hidden initially")
	}
	tester.Advance(200 * time.Millisecond)
	if visible {
		t.Fatal("transient reconnect notice appeared before 450ms delay")
	}
	tester.Advance(300 * time.Millisecond)
	if !visible {
		t.Fatal("transient reconnect notice did not appear after 450ms delay")
	}

	// Connection recovers: resets timer so the next transient reconnect delays again.
	active = false
	tester.Frame()
	if visible {
		t.Fatal("notice stayed visible when inactive")
	}
	active, deferring = true, true
	tester.Frame()
	if visible {
		t.Fatal("subsequent transient reconnect notice did not delay after reset")
	}

	// Error state (deferring == false) must show immediately without waiting.
	deferring = false
	tester.Frame()
	if !visible {
		t.Fatal("error notice must display immediately without delay")
	}
}
