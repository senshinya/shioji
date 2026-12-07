package conversationui

import (
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
)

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

	// Flipping deferring back to true while the notice is already visible must
	// not hide it again and replay the delay window.
	deferring = true
	tester.Frame()
	if !visible {
		t.Fatal("already-visible notice must stay visible when deferring turns true")
	}
}
