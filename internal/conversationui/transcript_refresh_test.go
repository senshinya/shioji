package conversationui

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

func TestDeferredNoticeVisibleDelaysTransientAndShowsErrorsImmediately(t *testing.T) {
	active := n.NewSignal(true)
	deferring := n.NewSignal(true)
	var notice *DeferredNotice

	tester := n.NewTester(func() {
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			notice = NewDeferredNotice(func() (bool, bool, time.Duration) {
				return active.Get(), deferring.Get(), 450 * time.Millisecond
			})
			n.Show(notice.Visible, func() {
				n.Text("正在恢复连接")
			})
		})
	}, 320, 200)
	defer tester.Close()

	if notice.Peek() || tester.HasText("正在恢复连接") {
		t.Fatal("transient reconnect notice should stay hidden initially")
	}
	tester.Advance(200 * time.Millisecond)
	if notice.Peek() || tester.HasText("正在恢复连接") {
		t.Fatal("transient reconnect notice appeared before 450ms delay")
	}
	tester.Advance(300 * time.Millisecond)
	if !notice.Peek() || !tester.HasText("正在恢复连接") {
		t.Fatal("transient reconnect notice did not appear after 450ms delay")
	}

	// Connection recovers: resets timer so the next transient reconnect delays again.
	active.Set(false)
	tester.Frame()
	if notice.Peek() || tester.HasText("正在恢复连接") {
		t.Fatal("notice stayed visible when inactive")
	}
	active.Set(true)
	deferring.Set(true)
	tester.Frame()
	if notice.Peek() || tester.HasText("正在恢复连接") {
		t.Fatal("subsequent transient reconnect notice did not delay after reset")
	}

	// Error state (deferring == false) must show immediately without waiting.
	deferring.Set(false)
	tester.Frame()
	if !notice.Peek() || !tester.HasText("正在恢复连接") {
		t.Fatal("error notice must display immediately without delay")
	}

	// Flipping deferring back to true while the notice is already visible must
	// not hide it again and replay the delay window.
	deferring.Set(true)
	tester.Frame()
	if !notice.Peek() || !tester.HasText("正在恢复连接") {
		t.Fatal("already-visible notice must stay visible when deferring turns true")
	}

	assertTesterClean(t, tester)
}
