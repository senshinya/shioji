//go:build ios || android

package main

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
)

func TestMobileFirstProseLayout(t *testing.T) {
	for _, mode := range []string{"new", "empty", "tool", "toolEmpty", "expanded", "final", "reader"} {
		t.Run(mode, func(t *testing.T) {
			a, sid, _ := newMobileIndicatorTestApp(mode != "expanded")
			d := a.model.Details[sid]
			d.Turns = append([]domain.Turn{{ID: "history", Order: 0, Status: domain.ExecutionCompleted}}, d.Turns...)
			d.Items = append([]domain.Item{{ID: "history", TurnID: "history", Order: 1, Kind: "assistant", Text: strings.Repeat("上一轮核对了工具组的运行状态。\n\n", 27), Final: true}}, d.Items...)
			d.Items[1].Order = 2
			next := func(it domain.Item) {
				it.TurnID = "t1"
				it.Order = int64(len(d.Items) + 1)
				it.ActivityOrder = it.Order
				d.Items = append(d.Items, it)
			}
			tool := mode == "tool" || mode == "toolEmpty" || mode == "expanded"
			empty := mode == "empty" || mode == "toolEmpty"
			if tool {
				next(domain.Item{ID: "tool", Kind: "tool", Presentation: "command", Name: "go test", Status: "running"})
			}
			if empty {
				next(domain.Item{ID: "body", Kind: "assistant", Status: "running"})
			}
			sync := func() {
				d.Sequence++
				d.History = &domain.HistoryWindow{First: 1, Last: int64(len(d.Items))}
				a.model.Details[sid] = d
				a.Sync()
			}
			sync()
			tt := ui.NewTester(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(mobilePalette.canvas)).Children(func() {
					a.renderTranscript(nil, a.session(), a.model.Details[sid], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
				})
			}, 390, 640)
			defer tt.Close()
			tt.Frame()
			tt.Advance(time.Second)
			list := a.history[sid]
			scroll := list.ScrollState()
			if mode == "reader" {
				tt.Scroll(ui.Point{X: 220, Y: 250}, 0, -170)
				tt.Advance(time.Second)
			}
			d.Items = append([]domain.Item(nil), d.Items...)
			if tool {
				d.Items[2].Final = true
				d.Items[2].Status = "completed"
			}
			if !empty {
				next(domain.Item{ID: "body", Kind: "assistant", Final: mode == "final"})
			}
			before, beforeY := scroll.MaxY(), scroll.Y()
			if before < 30 {
				t.Fatalf("fixture does not overflow: %.1f", before)
			}
			d.Items[len(d.Items)-1].Text = "我会先检查工具调用的状态。"
			sync()
			tt.Render()
			if mode == "reader" {
				tt.Advance(time.Second)
				if list.FollowingEnd() || math.Abs(float64(scroll.Y()-beforeY)) > 1 {
					t.Fatalf("new prose moved the reader: %.1f -> %.1f", beforeY, scroll.Y())
				}
				return
			}
			// A smooth dot can hide an immediate increase in the list's scroll
			// range. Check both the measured end and the actual viewport.
			first := scroll.MaxY()
			if math.Abs(float64(first-before)) > 1 || math.Abs(float64(scroll.Y()-beforeY)) > 1 {
				t.Fatalf("first frame reserved space: end %.1f -> %.1f, y %.1f -> %.1f", before, first, beforeY, scroll.Y())
			}
			previous, moving := first, 0
			var largest float32
			for range 32 {
				tt.Frame()
				end := scroll.MaxY()
				step := float32(math.Abs(float64(end - previous)))
				if step > 0.05 {
					moving++
				}
				largest = max(largest, step)
				if math.Abs(float64(end-scroll.Y())) > 1 {
					t.Fatalf("follow lagged behind: %.1f vs %.1f", scroll.Y(), end)
				}
				previous = end
			}
			distance := float32(math.Abs(float64(previous - first)))
			if moving < 4 || largest > distance*.35+1 || !list.FollowingEnd() {
				t.Fatalf("prose did not open continuously: %.1f -> %.1f in %d frames, largest step %.1f", first, previous, moving, largest)
			}
		})
	}
}
