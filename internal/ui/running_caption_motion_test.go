package ui

import (
	"fmt"
	"image"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func runningCaptionFixture(kind string) (*View, *n.Tester) {
	v := toolTailFixture(1)
	v.runningGroup = "tools"
	ui := n.NewTester(func() {
		c := n.Current()
		if v.runningProgress == nil {
			v.runningProgress = &runningProgress{started: c.Now(), label: "进行中"}
		}
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Background(s.Palette.Background)).Children(func() {
			if kind == "tools" {
				v.toolGroupTitle(c.Theme(), transcriptRow{group: "tools", count: 1, item: domain.Item{TurnID: "t"}}, 0)
			} else {
				v.progressStatus(c.Theme(), runningActivity{label: v.runningProgress.label, started: v.Model.Details["s"].Turns[0].StartedAt}, v.runningProgress)
			}
		})
	}, 600, 80)
	v.Sync()
	ui.Advance(time.Second)
	return v, ui
}

func TestConversationProgressMovesSmoothlyAsReplyGrows(t *testing.T) {
	v := liveCompletionModel()
	d := v.Model.Details["s"]
	d.Items = []domain.Item{{ID: "body", TurnID: "t", Kind: "assistant", Text: "初始回复。"}}
	v.Model.Details["s"] = d
	ui := n.NewTester(v.View, 1200, 820)
	ui.Advance(time.Second)
	before, ok := ui.Find("回复信息")
	if !ok {
		t.Fatal("fixture has no live progress")
	}
	d.Items[0].Text += "\n\n" + strings.Repeat("新增回复内容。\n\n", 3)
	v.Model.Details["s"] = d
	v.Sync()
	ui.Frame()
	first, _ := ui.Find("回复信息")
	if math.Abs(float64(first.Y-before.Y)) > 1 {
		t.Fatal("streamed reply immediately jumps live progress", before, first)
	}
	previous, largest := first.Y, float32(0)
	for frame := 0; frame < 90; frame++ {
		ui.Advance(time.Second / 60)
		r, _ := ui.Find("回复信息")
		largest = max(largest, float32(math.Abs(float64(r.Y-previous))))
		previous = r.Y
	}
	if previous-before.Y < 40 || largest > 12 {
		t.Fatal("reply growth moves progress in discrete line-height steps", before.Y, previous, largest)
	}
}

func TestConversationProgressMovesSmoothlyWhenToolIsAdded(t *testing.T) {
	v := toolTailFixture(1)
	ui := n.NewTester(v.View, 1200, 820)
	ui.Advance(time.Second)
	before, _ := ui.Find("工具组运行状态")
	d := v.Model.Details["s"]
	d.Items = append(d.Items, domain.Item{ID: "second", TurnID: "t", Kind: "tool", Presentation: "command", Name: "go vet ./...", Text: "checking", Status: "running"})
	v.Model.Details["s"] = d
	v.Sync()
	ui.Render()
	first, _ := ui.Find("工具组运行状态")
	if math.Abs(float64(first.Y-before.Y)) > 1 {
		t.Fatal("new tool immediately jumps the live summary", before, first)
	}
	previous, largest, moving := first.Y, float32(0), 0
	for frame := 0; frame < 36; frame++ {
		ui.Advance(time.Second / 60)
		r, _ := ui.Find("工具组运行状态")
		step := float32(math.Abs(float64(r.Y - previous)))
		largest = max(largest, step)
		if step > .1 {
			moving++
		}
		previous = r.Y
	}
	if previous-before.Y < 20 || moving < 4 || largest > (previous-before.Y)/2 {
		t.Fatal("new tool jumps rather than moving the live summary", before.Y, previous, moving, largest)
	}
}

func TestConversationProgressMovesSmoothlyWhenFirstToolArrives(t *testing.T) {
	v := toolTailFixture(1)
	d := v.Model.Details["s"]
	d.Items = d.Items[:1]
	v.Model.Details["s"] = d
	ui := n.NewTester(v.View, 1200, 820)
	v.Sync()
	ui.Advance(time.Second)
	before, ok := ui.Find("进行中状态")
	if !ok {
		t.Fatal("running progress is missing before the first tool")
	}
	d.Items = append(d.Items, domain.Item{ID: "first", TurnID: "t", Kind: "tool", Presentation: "command", Name: "go vet ./...", Text: "checking", Status: "running"})
	v.Model.Details["s"] = d
	v.Sync()
	ui.Render()
	first, ok := ui.Find("进行中状态")
	if !ok || first.H < before.H-1 {
		t.Fatalf("running progress is missing or clipped when the first tool arrives: %v", first)
	}
	if math.Abs(float64(first.Y-before.Y)) > 1 {
		t.Fatal("first tool jumps the live progress slot", before, first)
	}
	previous, largest, moving := first.Y, float32(0), 0
	for frame := 0; frame < 36; frame++ {
		ui.Advance(time.Second / 60)
		r, ok := ui.Find("进行中状态")
		if !ok || r.H < before.H-1 {
			t.Fatalf("running progress is missing or clipped on animation frame %d: %v", frame+1, r)
		}
		step := float32(math.Abs(float64(r.Y - previous)))
		largest = max(largest, step)
		if step > .1 {
			moving++
		}
		previous = r.Y
	}
	if previous-before.Y < 20 || moving < 4 || largest > (previous-before.Y)/2 {
		t.Fatal("first tool moves live progress in discrete steps", before.Y, previous, moving, largest)
	}
	if _, ok := ui.Find("工具组运行状态"); !ok {
		t.Fatal("running progress did not settle in the tool group")
	}
}

func TestConversationProgressNativeRecording(t *testing.T) {
	dir := os.Getenv("SHIOJI_PROGRESS_RECORDING")
	if dir == "" {
		t.Skip("opt-in native conversation progress recording")
	}
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprint(dark), func(t *testing.T) {
			t.Setenv("SHIOJI_SKILL_SNAPSHOTS", fmt.Sprintf("%s/%v", dir, dark))
			v := toolTailFixture(3)
			quiet := func() {
				d := v.Model.Details["s"]
				d.Items[len(d.Items)-1].Final = true
				v.Model.Details["s"] = d
			}
			quiet()
			ui := n.NewTester(v.View, 1200, 820)
			ui.SetDark(dark)
			ui.Advance(time.Second)
			// A quiet all-finished group mounts folded by default; explicitly
			// open it before recording phase changes in both disclosure states.
			if !ui.HasText("go test ./internal/ui -run Check0") {
				if err := ui.Click("3 次工具调用"); err != nil {
					t.Fatal(err)
				}
				ui.Advance(time.Second)
			}
			for frame := 0; frame < 300; frame++ {
				switch frame {
				case 15, 78, 84, 165:
					latestMotionPhase(v, "tool")
				case 45, 81, 135:
					quiet()
				case 60:
					d := v.Model.Details["s"]
					d.Items = append(d.Items, domain.Item{ID: "added-tool", TurnID: "t", Kind: "tool", Presentation: "command", Name: "go vet ./...", Text: "检查代码", Status: "running"})
					v.Model.Details["s"] = d
				case 75, 87:
					latestMotionPhase(v, "command")
				case 105:
					if err := ui.Click("4 次工具调用"); err != nil {
						t.Fatal(err)
					}
				case 195:
					if err := ui.Click("4 次工具调用"); err != nil {
						t.Fatal(err)
					}
				case 225:
					d := v.Model.Details["s"]
					d.Items = append(d.Items, domain.Item{ID: "reply", TurnID: "t", Kind: "assistant", Text: "检查完成，正在整理结果。"})
					v.Model.Details["s"] = d
				case 240:
					d := v.Model.Details["s"]
					d.Items[len(d.Items)-1].Text += "\n\n" + strings.Repeat("新增正文时，进度指示器随实际高度移动。\n\n", 3)
					v.Model.Details["s"] = d
				case 255:
					d := v.Model.Details["s"]
					d.Turns[0].Status, d.Session.Status = "completed", "completed"
					d.Items[len(d.Items)-1].Final = true
					v.Model.Details["s"] = d
				}
				ui.Frame()
				ui.Advance(time.Second / 30)
				saveNativeSkillImage(t, ui, fmt.Sprintf("frame-%04d.png", frame))
			}
		})
	}
}

func TestConversationProgressCaptionCrossfadesAndMovesClockSmoothly(t *testing.T) {
	for _, kind := range []string{"footer", "tools"} {
		t.Run(kind, func(t *testing.T) {
			v, ui := runningCaptionFixture(kind)
			before, _ := ui.Find("运行时长")
			v.runningProgress.label = "正在执行命令"
			capRev := v.runningProgress.ensureCaptionRev()
			capRev.Set(capRev.Peek() + 1)
			v.Sync()
			ui.Render()
			// Advance(d) adds a trailing 16ms Frame; 164ms reaches exact 180ms caption delay.
			ui.Advance(164 * time.Millisecond)
			first, _ := ui.Find("运行时长")
			ui.Advance(60 * time.Millisecond)
			middle, _ := ui.Find("运行时长")
			ui.Advance(time.Second)
			end, _ := ui.Find("运行时长")
			if math.Abs(float64(first.X-before.X)) > 1 || middle.X <= before.X+1 || middle.X >= end.X-1 {
				t.Error("phase growth jumps the adjacent clock", before, first, middle, end)
			}
			r, _ := ui.Find("正在执行命令")
			firstPixels, middlePixels, endPixels, remaining := captionCrossfadeInk(ui, r, func() {
				v.runningProgress.label = "正在执行工具"
				capRev := v.runningProgress.ensureCaptionRev()
				capRev.Set(capRev.Peek() + 1)
			})
			if endPixels < 500 || firstPixels > endPixels/10 || middlePixels < 100 || remaining < 100 {
				t.Fatal("conversation phase text replaces immediately", firstPixels, endPixels)
			}
		})
	}
}

func TestToolPhaseKeepsPrefixAndClock(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%v", dark), func(t *testing.T) {
			v, ui := runningCaptionFixture("tools")
			defer ui.Close()
			ui.SetScale(2)
			ui.SetDark(dark)
			change := func(label string) {
				v.runningProgress.label = label
				rev := v.runningProgress.ensureCaptionRev()
				rev.Set(rev.Peek() + 1)
				ui.Render()
			}
			change("正在执行命令")
			ui.Advance(time.Second)
			for _, next := range []string{"正在执行工具", "正在执行命令"} {
				before, ok := ui.Find("运行时长")
				if !ok {
					t.Fatal("lost tool group clock")
				}
				ink := func(first, last int) int {
					left := before.X - 6*transcriptCaptionSize
					x := func(i int) int { return int(2 * (left + float32(i)*transcriptCaptionSize)) }
					return homeStatusInk(ui.Image(), image.Rect(x(first), int(2*before.Y), x(last), int(2*(before.Y+before.H))))
				}
				prefix, suffix := ink(0, 4), ink(4, 6)
				minPrefix, minSuffix := prefix, suffix
				change(next)
				for range 45 {
					ui.Frame()
					clock, ok := ui.Find("运行时长")
					if !ok || math.Abs(float64(before.X-clock.X)) > 1 {
						t.Fatalf("clock moved from %v to %v", before, clock)
					}
					minPrefix, minSuffix = min(minPrefix, ink(0, 4)), min(minSuffix, ink(4, 6))
				}
				if !ui.HasText(next) || prefix == 0 || minPrefix*2 < prefix || minSuffix*2 >= suffix {
					t.Fatalf("%s: prefix %d→%d, suffix %d→%d", next, prefix, minPrefix, suffix, minSuffix)
				}
				ui.Advance(time.Second)
			}
		})
	}
}
