package main

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestMobileFocusHeaderDuringDisclosure(t *testing.T) {
	a, sid, _ := newMobileIndicatorTestApp(true)
	a.model.Preferences.ProcessMode = app.ProcessFocus
	d := a.model.Details[sid]
	d.Items = append(d.Items,
		domain.Item{ID: "note", TurnID: "t1", Order: 2, Kind: "assistant", Phase: "commentary", Text: "检查中。", Final: true},
		domain.Item{ID: "tool", TurnID: "t1", Order: 3, Kind: "tool", Presentation: "command", Name: "git status", Status: "running"})
	d.History.Last = 3
	a.model.Details[sid] = d
	tt := ui.NewTester(func() {
		a.capturePost()
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			a.renderTranscript(nil, a.session(), a.model.Details[sid], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 480)
	defer tt.Close()
	tt.SetScale(2)
	tt.Advance(time.Second)
	summaryX := func() float32 {
		t.Helper()
		r, ok := tt.Find("1 条命令")
		if !ok {
			t.Fatal(tt.Texts())
		}
		return r.X
	}
	closed := summaryX()
	prev := closed
	for i, frames := range []int{14, 14, 3, 2, 14, 14} {
		opening := i%2 == 0
		label := "展开过程"
		if !opening {
			label = "收起过程"
		}
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		// Click already painted the first frame. Sampling only after Frame
		// misses a one-frame jump when the status line mounts.
		if x := summaryX(); math.Abs(float64(x-prev)) > 1 {
			t.Errorf("%s click %d: summary jumped %.2f -> %.2f", label, i, prev, x)
		}
		for frame := range frames {
			tt.Frame()
			x := summaryX()
			if opening && x > prev+1 || !opening && x < prev-1 || x > closed+1 {
				t.Fatalf("%s frame %d: summary reversed %.2f -> %.2f", label, frame, prev, x)
			}
			// Once the live line has moved down, the title must paint in
			// its place. Its button label alone exists even on blank frames.
			if opening && frame >= 2 {
				r, ok := tt.Find("收起过程")
				if !ok || !hasInk(tt.Image(), int(2*r.X), int(2*r.Y), int(2*(r.X+40)), int(2*(r.Y+r.H))) {
					t.Fatalf("frame %d: blank process title", frame)
				}
			}
			prev = x
		}
		if frames == 14 && (opening && prev >= closed-1 || !opening && math.Abs(float64(prev-closed)) > 1) {
			t.Fatalf("%s failed to settle: %.2f (closed %.2f)", label, prev, closed)
		}
	}
}
