package ui

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func TestTranscriptActivityMetrics(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprint("dark=", dark), func(t *testing.T) {
			m := layoutModel()
			sid := "s"
			if dark {
				m.Preferences.Appearance = "dark"
			} else {
				m.Preferences.Appearance = "light"
			}
			m.Preferences.CollapseLatestTools = true
			d := m.Details[sid]
			d.Session.Status = domain.ExecutionCompleted
			m.Snapshot.Sessions[0] = d.Session
			d.Turns = []domain.Turn{{ID: "t", Status: domain.ExecutionCompleted}}
			d.Items = []domain.Item{
				{ID: "u", Kind: "user", Text: "检查会话排版", Status: "sent"},
				{ID: "a", Kind: "tool", Presentation: "command", Name: "git status", Status: "failed"},
				{ID: "b", Kind: "tool", Presentation: "command", Name: "git log", Status: "completed"},
				{ID: "report", Kind: "delegation_batch_report", DelegationReport: &domain.DelegationBatchReport{Events: []domain.DelegationReportEntry{{ChildSessionID: "c", Title: "审查 HTTP 兼容性", State: domain.DelegatedStateCompleted}}}},
				{ID: "c", Kind: "tool", Presentation: "command", Name: "git diff", Status: "completed"},
				{ID: "req", Kind: "request", Presentation: "approval", Name: "执行命令", Text: "执行命令", Status: "resolved"},
				{ID: "reply", Kind: "assistant", Text: "检查结束。"},
			}
			for i := range d.Items {
				it := &d.Items[i]
				it.TurnID = "t"
				it.Order = int64(i + 1)
				it.Final = true
			}
			d.History = &domain.HistoryWindow{First: 1, Last: int64(len(d.Items))}
			m.Details[sid] = d
			v := New(m, nil, "")
			tt := ui.NewTester(v.View, 1100, 760)
			v.Sync()

			tt.SetDark(dark)
			tt.SetScale(2)
			tt.Advance(time.Second)
			saveNativeSkillImage(t, tt, fmt.Sprintf("activity-rows-%v.png", dark))
			img := tt.Image()
			var first ui.Rect
			for i, name := range []string{"2 次工具调用", "子会话已完成 · 审查 HTTP 兼容性", "1 次工具调用", "执行命令 · 已结束"} {
				r, ok := tt.Find(name)
				if !ok {
					t.Fatalf("missing %s in %v", name, tt.Texts())
				}
				if i == 0 {
					first = r
				}
				if r.X != first.X || r.H != 20 || math.Abs(float64(r.Y-first.Y-float32(i*28))) > 0.5 {
					t.Errorf("%s bounds %+v, first heading %+v", name, r, first)
				}
				// Check visible text independently of the button's full-width hit region.
				bg := img.RGBAAt(int(r.X+17)*2, int(r.Y)*2)
				text := sidebarInkBounds(t, img, ui.Rect{X: r.X + 17, Y: r.Y, W: 70, H: r.H}, 2, bg)
				left := float32(text.Min.X)/2 - r.X
				if left < 22 || left > 24 || text.Dy() < 19 || text.Dy() > 24 {
					t.Errorf("%s ink %+v starts %.1f DIP from heading", name, text, left)
				}
			}
		})
	}
}
