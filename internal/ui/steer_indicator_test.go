package ui

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

// Check painted pixels, not just the two footer bounds. A perfectly stable
// layout can still hide the live indicator throughout the message flight.
func TestSteerIndicatorIntermediateFrames(t *testing.T) {
	for _, source := range []string{"running", "reply", "stream", "full", "tool", "folded", "reasoning", "summary", "reply-tool", "reply-folded", "reply-reasoning"} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/dark=%v", source, dark), func(t *testing.T) {
				v, ui := nativeQueueFixture()
				ui.SetDark(dark)
				d := v.Model.Details["s"]
				start := ui.Now().Add(-12 * time.Second)
				d.Turns[0].StartedAt = &start
				d.Queue.Items = nil
				d.Items = []domain.Item{{ID: "prompt", TurnID: "active", Kind: "user", Text: "检查当前任务。", Status: "sent", Final: true}}
				switch source {
				case "full":
					d.Items = append(d.Items, domain.Item{ID: "reply", TurnID: "active", Kind: "assistant", Text: strings.Repeat("正在核对请求顺序。\n\n", 36), Status: "running"})
				case "reply", "stream", "reply-tool", "reply-folded", "reply-reasoning":
					d.Items = append(d.Items, domain.Item{ID: "reply", TurnID: "active", Kind: "assistant", Text: "我先检查现有实现。", Final: source != "stream"})
				}
				switch source {
				case "reasoning", "reply-reasoning", "summary":
					item := domain.Item{ID: "reason", TurnID: "active", Kind: "reasoning"}
					if source == "summary" {
						item.Text = "分析当前实现"
					}
					d.Items = append(d.Items, item)
				case "tool", "folded", "reply-tool", "reply-folded":
					d.Items = append(d.Items, domain.Item{ID: "tool", TurnID: "active", Kind: "tool", Presentation: "command", Name: "go test ./internal/ui", Status: "running"})
				}
				v.Model.Details["s"] = d
				v.Sync()
				ui.Frame()
				ui.Advance(time.Second)
				if source == "folded" || source == "reply-folded" {
					feedbackClick(t, ui, "1 次工具调用")
					ui.Advance(time.Second)
				}
				feedbackClick(t, ui, "消息输入")
				ui.Type("再检查一下。")
				ui.Advance(time.Second)
				if v.steerFooterTransition() != nil {
					t.Fatal("the initial user input started a steer")
				}
				x := v.historyRowBounds["prompt"].X
				if source == "full" {
					x = v.historyRowBounds["reply"].X
					if before, _ := v.lists["s"].ScrollEdges(); before <= 0 || !v.lists["s"].FollowingEnd() {
						t.Fatal("expected a full transcript")
					}
				}
				var first, prev, clockOffset float32
				phase := v.indicatorState.VisualPhase
				moving := 0
				check := func(frame int) {
					t.Helper()
					saveNativeSkillImage(t, ui, fmt.Sprintf("indicator-%s-%v-%03d.png", source, dark, frame))
					dock, _ := ui.Find("会话底部面板")
					dots := detectRenderedGreenDots(ui.Image(), x, x+transcriptGlyphSlot, 56, dock.Y, 1)
					clock, ok := ui.Find("运行时长")
					if len(dots) != 1 || !ok {
						t.Fatalf("frame %d: need exactly one green dot and its clock, got %+v clock=%v", frame, dots, clock)
					}
					y := dots[0].yCenter
					if frame == 0 {
						first, clockOffset = y, y-clock.Y
					} else {
						if source == "full" && math.Abs(float64(y-first)) > 1 {
							t.Fatalf("frame %d: full transcript indicator moved %.1f → %.1f", frame, first, y)
						}
						step := y - prev
						if step < -1 || step > 41 {
							t.Fatalf("frame %d: indicator jumped %.1f → %.1f", frame, prev, y)
						}
						if step > .5 {
							moving++
						}
					}
					if !v.indicatorState.VisualPhase.Equal(phase) {
						t.Fatalf("frame %d: the breathing phase restarted", frame)
					}
					if math.Abs(float64(y-clock.Y-clockOffset)) > 1 {
						t.Fatalf("frame %d: clock detached from dot at %.1f: %+v", frame, y, clock)
					}
					prev = y
				}
				check(0)
				ui.Key(n.Cmd, n.KeyEnter)
				job := feedbackJob(t, v, "turn.steer")
				in := job.Input.(protocol.SteerInput).Input
				op := domain.Operation{ID: in.OperationID, SessionID: "s", State: domain.OperationConfirmed}
				body, _ := json.Marshal(op)
				receipt := func() { job.Apply(v.Model, body, nil) }
				event := func() {
					now := ui.Now()
					item := domain.Item{ID: "input:" + in.OperationID, TurnID: "active", Kind: "user", Text: in.Text, Status: "sent", SentAt: &now, Final: true}
					if err := v.Model.ApplyEvent(domain.Event{Sequence: v.Model.Sequence + 1, Type: "submission", SessionID: "s", Operation: &op, Item: &item}); err != nil {
						t.Fatal(err)
					}
				}
				firstUpdate, secondUpdate := receipt, event
				if dark {
					firstUpdate, secondUpdate = event, receipt
				}
				updateFrame := 5
				if source == "running" {
					// Keep the dispatch pending beyond both motion clocks.
					updateFrame = 35
				}
				for frame := 1; frame <= 46; frame++ {
					switch frame {
					case updateFrame:
						firstUpdate()
						v.Sync()
						ui.Render()
					case updateFrame + 3:
						secondUpdate()
						v.Sync()
						ui.Render()
					}
					check(frame)
					ui.Frame()
				}
				footer := v.historyRowBounds["turn-footer:active"]
				if source == "full" {
					if !ui.HasText(in.Text) || !v.lists["s"].AtEnd() {
						t.Fatal("steer did not settle at the end")
					}
					return
				}
				if moving < 5 || prev-first < 40 || math.Abs(float64(prev-clockOffset-footer.Y)) > 1 {
					t.Fatalf("incomplete glide: %d steps %.1f → %.1f footer=%v", moving, first, prev, footer)
				}
			})
		}
	}
}
