//go:build ios || android

package main

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
)

func TestTranscriptActivityMetrics(t *testing.T) {
	for _, tc := range []struct{ width, scale float32 }{{390, 1}, {320, 1.5}, {1024, 1}} {
		t.Run(fmt.Sprintf("width=%g/scale=%g", tc.width, tc.scale), func(t *testing.T) {
			a, sid, _ := newMobileIndicatorTestApp(true)
			m := a.model
			d := m.Details[sid]
			d.Session.Status = domain.ExecutionCompleted
			m.Snapshot.Sessions[0] = d.Session
			d.Turns = []domain.Turn{{ID: "t", Status: domain.ExecutionCompleted}}
			d.Items = activityMetricsItems()
			d.History = &domain.HistoryWindow{First: 1, Last: int64(len(d.Items))}
			m.Details[sid] = d
			tt := ui.NewTester(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(mobilePalette.canvas)).Children(func() {
					a.renderTranscript(nil, a.session(), m.Details[sid], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
				})
			}, tc.width, 800)
			tt.SetPreferences(ui.Preferences{TextScale: tc.scale})
			tt.Advance(time.Second)
			const report = "子会话已完成 · 审查体服转派修复与状态机兼容性"
			check := func() {
				t.Helper()
				var first ui.Rect
				for i, name := range []string{"2 次工具调用", report, "1 次工具调用", "执行命令 · 已结束", "子会话回报 · 检查 HTTP 重试 · 失败"} {
					r, ok := tt.Find(name)
					if !ok {
						t.Fatalf("missing %s in %v", name, tt.Texts())
					}
					if i == 0 {
						first = r
						if tc.scale == 1 && r.H != 20 || tc.scale > 1 && r.H <= 20 {
							t.Errorf("unexpected heading height %.2f at scale %.2f", r.H, tc.scale)
						}
					}
					wantX := first.X
					// Plain text starts after the icon. Other rows are buttons.
					if i == 3 {
						wantX += 22
					}
					if math.Abs(float64(r.X-wantX)) > 0.5 || math.Abs(float64(r.H-first.H)) > 0.5 || math.Abs(float64(r.Y-first.Y-float32(i)*(first.H+4))) > 0.5 {
						t.Errorf("%s bounds %+v, first heading %+v", name, r, first)
					}
				}
			}
			check()
			for range 2 {
				if err := tt.Click(report); err != nil {
					t.Fatal(err)
				}
				tt.Advance(time.Second)
			}
			check()
		})
	}
}
