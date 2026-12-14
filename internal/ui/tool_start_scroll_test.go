package ui

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func TestToolPhaseChangeAtBottomKeepsReadingPosition(t *testing.T) {
	for _, dark := range []bool{false, true} {
		v, ui := progressFollowFixture()
		ui.SetDark(dark)
		v.Model.Preferences.CollapseLatestTools = true
		d := v.Model.Details["s"]
		d.Items = append(d.Items, domain.Item{ID: "tool", TurnID: "turn", Kind: "tool", Presentation: "mcp", Name: "检查执行设备", Status: "completed", Final: true})
		v.Model.Details["s"] = d
		v.Sync()
		ui.Frame()
		ui.Advance(time.Second)
		before, ok := ui.Find("进度 35")
		if !ok || !ui.HasText("进行中") {
			t.Fatal("fixture has no quiet tool status")
		}
		d.Items[len(d.Items)-1].Status, d.Items[len(d.Items)-1].Final = "running", false
		v.Model.Details["s"] = d
		v.Sync()
		ui.Frame()
		for frame := 0; frame < 60; frame++ {
			current, visible := ui.Find("进度 35")
			if !visible || math.Abs(float64(current.Y-before.Y)) > 1 {
				t.Errorf("status-only change moves existing content: frame=%d before=%+v after=%+v", frame, before, current)
				break
			}
			ui.Advance(time.Second / 60)
		}
	}
}

// At the end of the list, the status stays put even as an expanded group
// reveals its details above it. Compact replacements also keep history still.
func TestProgressReplacementAtBottomKeepsReadingPosition(t *testing.T) {
	for _, kind := range []string{"tool", "expanded", "compaction"} {
		for _, dark := range []bool{false, true} {
			for _, reduced := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/dark=%v/reduced=%v", kind, dark, reduced), func(t *testing.T) {
					v, ui := progressFollowFixture()
					ui.SetDark(dark)
					v.Model.Preferences.CollapseLatestTools = kind != "expanded"
					ui.SetPreferences(n.Preferences{ReduceMotion: reduced})
					v.Sync()
					ui.Advance(time.Second)
					ui.Scroll(n.Point{X: 800, Y: 350}, 0, 10000)
					ui.Frame()
					ui.Advance(time.Second)
					before, ok := ui.Find("进度 35")
					if !ok || !v.lists["s"].AtEnd() || !v.lists["s"].FollowingEnd() {
						t.Fatal("fixture did not reach the bottom")
					}
					if dir := os.Getenv("SHIOJI_TOOL_START_CAPTURE"); dir != "" {
						t.Setenv("SHIOJI_SKILL_SNAPSHOTS", filepath.Join(dir, fmt.Sprintf("%s-dark-%v-reduced-%v", kind, dark, reduced)))
					}
					// Bounds don't include the post-layout glide applied to the dot and caption.
					dotY := func() float32 {
						t.Helper()
						dots := detectRenderedGreenDots(ui.Image(), before.X-24, before.X+24, before.Y, before.Y+90, 1)
						if len(dots) != 1 {
							t.Fatalf("expected one live dot at the bottom, got %+v", dots)
						}
						return dots[0].yCenter
					}
					startY := dotY()
					saveNativeSkillImage(t, ui, "frame-0000.png")
					d := v.Model.Details["s"]
					item := domain.Item{ID: "tool", TurnID: "turn", Kind: "tool", Presentation: "mcp", Name: "检查执行设备", Status: "running"}
					label := "正在执行工具"
					if kind == "compaction" {
						item = domain.Item{ID: "compact", TurnID: "turn", Kind: "activity", Presentation: "compaction", Name: "正在压缩上下文", Status: "running"}
						label = "正在压缩上下文"
					}
					d.Items = append(d.Items, item)
					v.Model.Details["s"] = d
					v.Sync()
					ui.Frame()
					worst, drift := float32(0), float32(0)
					for frame := 0; frame < 60; frame++ {
						current, visible := ui.Find("进度 35")
						if !visible {
							t.Fatal("progress replacement loses the previous reading marker", frame)
						}
						drift = max(drift, float32(math.Abs(float64(dotY()-startY))))
						if kind == "tool" && ui.HasText(item.Name) {
							t.Fatalf("frame %d: folded group exposed its tool", frame)
						}
						worst = max(worst, float32(math.Abs(float64(current.Y-before.Y))))
						saveNativeSkillImage(t, ui, fmt.Sprintf("frame-%04d.png", frame+1))
						ui.Advance(time.Second / 60)
					}
					if drift > 1 {
						t.Errorf("live status drifted %g DIP at the bottom", drift)
					}
					if kind == "expanded" {
						if !ui.HasText(item.Name) {
							t.Error("expanded group did not reveal its tool")
						}
					} else if worst > 1 {
						t.Errorf("progress replacement moves visible history: %g DIP", worst)
					}
					if !ui.HasText(label) || !v.lists["s"].FollowingEnd() || !v.lists["s"].AtEnd() {
						t.Fatal("progress replacement did not settle at its live status")
					}
				})
			}
		}
	}
}
