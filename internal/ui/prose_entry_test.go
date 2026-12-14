package ui

import (
	"math"
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"

	"shioji/internal/domain"
)

func TestFirstProseLayout(t *testing.T) {
	for _, mode := range []string{"new", "empty", "final", "folded", "expanded", "receipt"} {
		t.Run(mode, func(t *testing.T) {
			m, _ := indicatorHandoffModel(mode != "expanded")
			d := m.Details["s"]
			d.Turns = append([]domain.Turn{{ID: "past", Status: "completed"}}, d.Turns...)
			d.Items = append([]domain.Item{{ID: "past", TurnID: "past", Kind: "assistant", Order: 1, Text: strings.Repeat("上一轮核对了工具组的运行状态。\n\n", 36), Final: true}}, d.Items...)
			d.Items[1].Order = 2
			tool := mode == "folded" || mode == "expanded"
			if tool {
				d.Items = append(d.Items, domain.Item{ID: "tool", TurnID: "t", Order: 3, ActivityOrder: 3, Kind: "tool", Presentation: "command", Name: "go test", Status: "running"})
			}
			d.Sequence++
			m.Details["s"] = d
			v := New(m, nil, "")
			tt := n.NewTester(v.View, 1200, 820)
			defer tt.Close()
			v.Sync()
			tt.Advance(time.Second)
			list := v.lists["s"]
			scroll := list.ScrollState()
			if tool {
				d.Items = append([]domain.Item(nil), d.Items...)
				d.Items[2].Final = true
				d.Items[2].Status = "completed"
			}
			if mode == "receipt" {
				d.Items = append(d.Items, domain.Item{ID: "receipt", TurnID: "t", Kind: "request_result", Text: "已提交回答", Final: true, Order: 3, Parts: []domain.ContentPart{{Label: "选择哪一种？", Text: "逐项检查"}}})
				d.Sequence++
				v.Model.Details["s"] = d
				v.Sync()
				tt.Advance(50 * time.Millisecond)
			}
			d.Items = append(d.Items, domain.Item{ID: "body", Order: 4, TurnID: "t", Kind: "assistant", Final: mode == "final"})
			if mode == "empty" {
				d.Sequence++
				v.Model.Details["s"] = d
				v.Sync()
				tt.Advance(time.Second)
				d.Items = append([]domain.Item(nil), d.Items...)
			}
			before, beforeY := scroll.MaxY(), scroll.Y()
			if before < 30 {
				t.Fatalf("fixture does not overflow: %.1f", before)
			}
			d.Items[len(d.Items)-1].Text = "我会先检查工具调用的状态。"
			d.Sequence++
			v.Model.Details["s"] = d
			v.Sync()
			tt.Render()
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
				// A receipt already has an in-flight scroll before prose arrives.
				if mode != "receipt" && math.Abs(float64(end-scroll.Y())) > 1 {
					t.Fatalf("follow lagged behind: %.1f vs %.1f", scroll.Y(), end)
				}
				previous = end
			}
			distance := float32(math.Abs(float64(previous - first)))
			if math.Abs(float64(scroll.MaxY()-scroll.Y())) > 1 || moving < 4 || largest > distance*.35+1 || !list.FollowingEnd() {
				t.Fatalf("prose did not open continuously: %.1f -> %.1f in %d frames, largest step %.1f", first, previous, moving, largest)
			}
		})
	}
}
