package ui

import (
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
)

func TestInspectorTabCursorOnlyGrabsDuringDrag(t *testing.T) {
	for _, work := range []bool{false, true} {
		for _, joined := range []bool{false, true} {
			for _, dark := range []bool{false, true} {
				t.Run(fmt.Sprintf("work=%v/joined=%v/dark=%v", work, joined, dark), func(t *testing.T) {
					fixture := dockingUI
					labels := []string{"更改", "Todo"}
					if work {
						fixture = sessionWorkFixture
						labels = []string{"更改", "子 Agent", "Todo", "后台任务"}
					}
					v, ui := fixture(t)
					if joined {
						if work {
							v.Model.InspectorLayout.Groups = []app.InspectorGroup{{Views: []string{"changes", "agents", "tasks", "background"}, Selected: "agents"}}
						} else {
							v.Model.InspectorLayout = app.InspectorLayout{Joined: true, First: "changes", Selected: "changes"}
						}
					}
					ui.SetDark(dark)
					ui.Frame()
					ui.Advance(time.Second)
					for _, label := range labels {
						tab, ok := ui.Find(label)
						if !ok {
							t.Fatal("missing inspector tab", label)
						}
						x, y := tab.X+tab.W/2, tab.Y+tab.H/2
						check := func(phase string, want s.CursorShape) {
							t.Helper()
							if got := ui.Cursor(); got != want {
								t.Errorf("%s/%s cursor=%v, want=%v", label, phase, got, want)
							}
						}
						ui.MoveTo(n.Point{X: x, Y: y})
						check("hover", s.CursorDefault)
						ui.Press(n.Point{X: x, Y: y}, 0)
						ui.MoveTo(n.Point{X: x + 2, Y: y})
						check("below drag threshold", s.CursorDefault)
						ui.MoveTo(n.Point{X: x + 40, Y: y + 40})
						check("dragging", s.CursorGrabbing)
						ui.MoveTo(n.Point{X: 500, Y: 500})
						check("drag outside tab", s.CursorGrabbing)
						ui.Release(n.Point{X: 500, Y: 500})
						ui.MoveTo(n.Point{X: x, Y: y})
						check("released", s.CursorDefault)
						ui.Press(n.Point{X: x, Y: y}, 0)
						ui.MoveTo(n.Point{X: x + 40, Y: y + 40})
						ui.Key(0, n.KeyEscape)
						ui.Release(n.Point{X: x + 40, Y: y + 40})
						ui.MoveTo(n.Point{X: x, Y: y})
						check("canceled", s.CursorDefault)
					}
				})
			}
		}
	}
}
