package ui

import (
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
)

func TestTranscriptFollowGesture(t *testing.T) {
	v, ui := progressFollowFixture()
	defer ui.Close()
	l := v.lists["s"]
	wheel := func(d float32) { ui.Wheel(n.Point{X: 800, Y: 350}, 0, d, true, 0); ui.Frame() }
	wheel(-3)
	ui.Advance(time.Second)
	wheel(-5)
	if !l.FollowingEnd() {
		t.Fatal("separate small gestures interrupted following")
	}
	wheel(1)
	wheel(-4)
	wheel(-3)
	if !l.FollowingEnd() {
		t.Fatal("reversal did not reset the threshold")
	}
	wheel(-1)
	if l.FollowingEnd() {
		t.Fatal("8 DIP did not interrupt following")
	}
	if _, after := l.ScrollEdges(); after != 8 {
		t.Fatalf("lost buffered displacement: %g", after)
	}
	wheel(30)
	if !l.FollowingEnd() {
		t.Fatal("returning to end didn't resume following")
	}
}

func TestShortFirstMessageCannotScrollOutOfFollow(t *testing.T) {
	v, ui, job := sendFixture(t, true)
	defer ui.Close()
	id := acceptSend(t, v, job, true)
	ui.Frame()
	ui.Advance(time.Second)
	ui.Wheel(n.Point{X: 800, Y: 350}, 0, -25, true, 0)
	ui.Frame()
	if !v.lists[id].FollowingEnd() {
		t.Fatal("empty scroll range interrupted first message")
	}
}

func TestLatestButtonShowsForPausedListAtBottom(t *testing.T) {
	v, ui := progressFollowFixture()
	defer ui.Close()
	l := v.lists["s"]
	l.KeepRowWithinContent(1, -1e4)
	ui.Frame()
	ui.Advance(time.Second)
	if !l.AtEnd() || l.FollowingEnd() {
		t.Fatal("fixture must be paused at end")
	}
	if err := ui.Click("回到最新"); err != nil {
		t.Fatal(err)
	}
	ui.Frame()
	if !l.FollowingEnd() {
		t.Fatal("click must immediately follow")
	}
}

func TestToolCollapseResumesOnlyUninterruptedFollow(t *testing.T) {
	for _, manual := range []bool{false, true} {
		v := completedTailToolFixture(28)
		ui := n.NewTester(v.View, 1240, 700)
		defer ui.Close()
		ui.Advance(time.Second)
		toggle := func() {
			if err := ui.Click("28 次工具调用"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			ui.Frame()
		}
		toggle()
		if l := v.lists["s"]; l.FollowingEnd() || l.AtEnd() {
			t.Fatal("long disclosure should pause at heading")
		}
		if manual {
			ui.Scroll(n.Point{X: 1000, Y: 300}, 0, -50)
			ui.Frame()
		}
		toggle()
		appendFollowProgress(v, "新的回复")
		ui.Frame()
		ui.Advance(time.Second)
		if v.lists["s"].FollowingEnd() == manual {
			t.Fatalf("wrong follow after disclosure, manual=%v", manual)
		}
	}
}

func TestLongLiveToolGroupPausesAtHeading(t *testing.T) {
	v := toolTailFixture(28)
	v.Model.Preferences.CollapseLatestTools = true
	ui := n.NewTester(v.View, 1240, 700)
	defer ui.Close()
	v.Sync()
	ui.Advance(time.Second)
	if err := ui.Click("28 次工具调用"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	ui.Frame()
	if l := v.lists["s"]; l.FollowingEnd() || l.AtEnd() || !ui.HasText("28 次工具调用") {
		t.Fatal("long live tools must remain readable")
	}
}

func TestSlowPanWithinOneGesturePausesFollowing(t *testing.T) {
	v, ui := progressFollowFixture()
	defer ui.Close()
	l := v.lists["s"]
	ui.FingerDown(n.Point{X: 800, Y: 300})
	ui.FingerMove(n.Point{X: 800, Y: 320}) // pan recognition
	ui.FingerMove(n.Point{X: 800, Y: 324})
	ui.Advance(250 * time.Millisecond)
	if !l.FollowingEnd() {
		t.Fatal("a small pan interrupted following")
	}
	ui.FingerMove(n.Point{X: 800, Y: 328})
	ui.Frame()
	if l.FollowingEnd() {
		t.Fatal("a slow continuous pan was split into separate gestures")
	}
	ui.FingerUp(n.Point{X: 800, Y: 328})
}
