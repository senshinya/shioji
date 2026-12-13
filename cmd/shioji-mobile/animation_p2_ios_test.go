package main

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestMobileSwitchSettlesWithMotionPreference(t *testing.T) {
	for _, test := range []struct {
		name         string
		reduceMotion bool
	}{
		{name: "spring"},
		{name: "reduce motion", reduceMotion: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			on := ui.NewSignal(false)
			options := ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: test.reduceMotion}}
			tester := ui.NewTesterWith(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					mobileSwitch("示例开关", on, nil)
				})
			}, 120, 80, options)
			tester.Advance(time.Second)

			on.Set(true)
			tester.Frame()
			// The colors settle after 160ms. The 280ms thumb spring only runs with motion enabled.
			tester.Advance(180 * time.Millisecond)
			if wantPending := !test.reduceMotion; tester.FrameRequested() != wantPending {
				t.Fatalf("animation pending at 180ms = %v, want %v", tester.FrameRequested(), wantPending)
			}
			// The spring settles when both its position and velocity reach the rest threshold.
			tester.Advance(620 * time.Millisecond)
			if tester.FrameRequested() {
				t.Fatal("switch still animating at 800ms")
			}
		})
	}
}

func TestMobileTranscriptLatestAnimatesWidthGrowthAndEntrance(t *testing.T) {
	m := app.NewModel()
	a := &mobileApp{mobileShared: newMobileShared(), model: m}
	list := newMobileTranscriptList()
	prefetch := transcriptPrefetch{}
	caption := ui.NewSignal("最新消息")
	live := ui.NewSignal(false)
	show := ui.NewSignal(false)

	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			dock := ui.Box().Key("dock").Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0), s.Height(40))
			ui.Show(show.Get, func() {
				a.transcriptLatestReactive(dock, "s1", domain.SessionDetail{}, list, &prefetch, false, caption.Get, nil, live.Get)
			})
		})
	}, 360, 400)
	tester.Advance(time.Second)

	// 1. Appearing must trigger an enter transition.
	show.Set(true)
	tester.Frame()
	tester.Advance(50 * time.Millisecond)
	if !tester.FrameRequested() {
		t.Fatal("transcriptLatest snapped in without an enter transition")
	}
	tester.Advance(time.Second)

	before, ok := tester.Find("回到最新消息")
	if !ok {
		t.Fatal("missing transcriptLatest button")
	}

	// 2. Growing caption width must animate smoothly rather than snapping via max(target, shown).
	caption.Set("正在执行一段较长的命令输出任务")
	live.Set(true)
	tester.Frame()
	tester.Advance(40 * time.Millisecond)
	mid, _ := tester.Find("回到最新消息")
	tester.Advance(time.Second)
	end, _ := tester.Find("回到最新消息")
	if end.W <= before.W+20 {
		t.Fatalf("caption did not grow button width enough: before=%g end=%g", before.W, end.W)
	}
	if math.Abs(float64(mid.W-end.W)) < 3 {
		t.Fatalf("transcriptLatest snapped to full grown width instead of animating: before=%g mid=%g end=%g", before.W, mid.W, end.W)
	}
}

func TestMobileHistoryMessageHeightClearsActiveAfterEditCancels(t *testing.T) {
	editing := ui.NewSignal(false)
	tall := ui.NewSignal(false)
	var below ui.Element
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			mobileHistoryMessageHeightReactive(editing.Get, func() bool { return false }, func(_ bool) {
				ui.Box().Key("msg").Style(s.Width(s.Fill), s.Height(func() float32 {
					if tall.Get() {
						return 90
					}
					return 40
				}))
			})
			below = ui.Box().Key("below").Style(s.Width(s.Fill), s.Height(10))
		})
	}, 320, 200)
	editing.Set(true)
	tester.Frame()
	tester.Advance(400 * time.Millisecond)
	editing.Set(false)
	tester.Frame()
	tester.Advance(400 * time.Millisecond)

	tall.Set(true)
	tester.Frame()
	tester.Advance(30 * time.Millisecond)
	heightAt30ms := below.LayoutBounds().Y
	// If *active was cleared after settling, the plain wrapper grows directly to 90 without
	// being permanently stuck in a 280ms AnimatedContentHeight clip.
	if heightAt30ms < 89 {
		t.Fatalf("mobileHistoryMessageHeight stayed permanently stuck in AnimatedContentHeight clip after edit ended: y=%g", heightAt30ms)
	}
}

func TestMobileCopyButtonShowsFeedbackAfterIdle(t *testing.T) {
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			// TODO(mygo 1.0): mobileCopyButton no longer takes a context: give the key to the element it makes with .Key
			mobileCopyButton("复制地址", "https://example.com")
		})
	}, 160, 80)
	// Simulate the user sitting idle for 5 seconds without rebuilding frames.
	tester.Advance(5 * time.Second)
	if _, ok := tester.Find("复制地址"); !ok {
		t.Fatal("missing copy button")
	}
	tester.Click("复制地址")
	tester.Frame()
	if _, ok := tester.Find("已复制"); !ok {
		t.Fatal("copy button failed to show 已复制 feedback after idling >2s (stale c.Now() capture)")
	}
	tester.Advance(2100 * time.Millisecond)
	if _, ok := tester.Find("已复制"); ok {
		t.Fatal("copy button feedback did not clear after 2s")
	}
}

func TestMobileSessionListPrunesFoldingWhenGroupRemoved(t *testing.T) {
	showSecond := ui.NewSignal(true)
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Dynamic(func() {
				groups := []mobileSessionGroup{
					{key: "ws:1", title: "Alpha", rows: []mobileSessionRow{{session: domain.Session{ID: "s1", Title: "One"}}}},
				}
				if showSecond.Get() {
					groups = append(groups, mobileSessionGroup{key: "ws:2", title: "Beta", rows: []mobileSessionRow{{session: domain.Session{ID: "s2", Title: "Two"}}}})
				}
				menu := sessionListLayout{zoom: 1}
				a.sessionGroups(&menu, func() []mobileSessionGroup { return groups })
			})
		})
	}, 320, 320)
	tester.Advance(time.Second)

	// Start collapsing the second group, then remove it mid-fold.
	if _, ok := tester.Find("Beta"); !ok {
		t.Fatal("missing Beta group header")
	}
	tester.Click("Beta")
	tester.Advance(30 * time.Millisecond)
	if a.sessionGroupExpandedSig("ws:2").Peek() {
		t.Fatal("expected ws:2 to begin collapsing on click")
	}
	showSecond.Set(false)
	tester.Frame()
	tester.Advance(time.Second)
	if _, ok := tester.Find("Beta"); ok {
		t.Fatal("removed group Beta should no longer be visible")
	}
	if tester.FrameRequested() {
		t.Fatal("removed group left a pending animation frame")
	}
}
