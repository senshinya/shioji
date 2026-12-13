package ui

import (
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func TestLiveReplyKeepsPrefixWhenNextToolStarts(t *testing.T) {
	for _, phase := range []string{"streaming", "final", "settled"} {
		t.Run(phase, func(t *testing.T) {
			v := liveCompletionModel()
			m := v.Model
			m.Preferences.CollapseLatestTools = true
			d := m.Details["s"]
			d.Items = d.Items[:1]
			m.Details["s"] = d
			ui := n.NewTester(v.View, 1100, 700)
			syncView := func() {
				m.Details["s"] = d
				v.Sync()
				ui.Frame()
			}
			body := []rune("三端" + strings.Repeat("测试进度", 21))
			visible := func() int {
				for _, text := range ui.Texts() {
					if strings.HasPrefix(text, "三") {
						return len([]rune(text))
					}
				}
				return 0
			}
			// The first nonempty delta mounts the row. Later packets reach
			// Markdown directly, without rebuilding it until a tool follows.
			d.Items = append(d.Items, domain.Item{ID: "live", TurnID: "t", Kind: "assistant", Phase: "commentary", Order: 2, Status: "running"})
			for _, end := range []int{0, 2, 8, 25, 38, 55, 68, 76, 85, 86} {
				d.Items[1].Text = string(body[:end])
				syncView()
				ui.Advance(48 * time.Millisecond)
			}
			if phase != "streaming" {
				d.Items[1].Status, d.Items[1].Final = "completed", true
				syncView()
			}
			if phase == "settled" {
				ui.Advance(time.Second)
			}
			before := visible()
			if before <= 2 || (before == len(body)) != (phase == "settled") {
				t.Fatalf("unexpected visible prefix before tool: %d", before)
			}
			d.Items = append(d.Items, domain.Item{ID: "tool", TurnID: "t", Kind: "tool", Presentation: "command", Name: "go test", Order: 3, Status: "running"})
			m.Details["s"] = d
			v.Sync()
			for frame := 0; frame < 60; frame++ {
				ui.Frame()
				after := visible()
				if after < before || (frame == 0 && before < len(body) && after == len(body)) {
					t.Fatalf("tool arrival replayed or skipped text at frame %d: %d → %d", frame, before, after)
				}
				before = after
			}
			if !ui.HasText(string(body)) {
				t.Fatal("reply did not finish revealing")
			}
		})
	}
}
