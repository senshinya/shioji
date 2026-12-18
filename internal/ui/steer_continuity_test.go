package ui

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

// Exercise a full transcript where the tool status disappears during the
// flight, or the worker starts another paragraph before the bubble lands.
func TestSteerFlightContinuity(t *testing.T) {
	for _, tc := range []struct {
		name                              string
		reply, stream, folded, standalone bool
		lines                             int
	}{
		{name: "expanded", lines: 6},
		{name: "standalone", standalone: true, lines: 6},
		{name: "summary", reply: true, lines: 6},
		{name: "stream", reply: true, stream: true, lines: 1},
		{name: "folded", reply: true, stream: true, folded: true, lines: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, ui := nativeQueueFixture()
			v.Model.Preferences.CollapseLatestTools = tc.folded
			d := v.Model.Details["s"]
			d.Queue.Items = nil
			d.Items = nil
			start := ui.Now().Add(-time.Minute)
			d.Turns[0].StartedAt = &start
			for i := range 25 {
				d.Items = append(d.Items, domain.Item{ID: fmt.Sprint("hist", i), Kind: "assistant", Text: "这是历史消息，正在检查动画。", Final: true})
			}
			d.Items = append(d.Items, domain.Item{ID: "prompt", TurnID: "active", Kind: "user", Text: "检查当前任务。", Status: "sent", Final: true})
			anchor := "prompt"
			if tc.reply {
				anchor = "reply"
				d.Items = append(d.Items, domain.Item{ID: anchor, TurnID: "active", Kind: "assistant", Text: "我先检查当前实现。", Final: true})
			}
			if !tc.standalone {
				d.Items = append(d.Items, domain.Item{ID: "tool", TurnID: "active", Kind: "tool", Presentation: "command", Name: "go test ./internal/ui", Status: "running"})
			}
			v.Model.Details["s"] = d
			v.Sync()
			ui.Frame()
			ui.Advance(time.Second)
			feedbackClick(t, ui, "消息输入")
			ui.Type(strings.TrimSpace(strings.Repeat("追加一条关于当前回复的指令。\n", tc.lines)))
			ui.Advance(time.Second)
			dock, _ := ui.Find("会话底部面板")
			prev := v.historyRowBounds[anchor]
			if !tc.standalone && (v.runningGroup == "" || v.Model.ToolDisclosure(v.runningGroup).Closed() != tc.folded) {
				t.Fatal("expected a live tool in the requested state")
			}
			if prev.H == 0 || !v.lists["s"].AtEnd() {
				t.Fatal("expected a visible anchor at the end")
			}
			ui.Key(n.Cmd, n.KeyEnter)
			job := feedbackJob(t, v, "turn.steer")
			in := job.Input.(protocol.SteerInput).Input
			op := domain.Operation{ID: in.OperationID, SessionID: "s", State: domain.OperationConfirmed}
			body, _ := json.Marshal(op)
			var bubble n.Rect
			var lastStep float32
			for frame := range 60 {
				switch frame {
				case 4:
					job.Apply(v.Model, body, nil)
					v.Sync()
				case 7:
					now := ui.Now()
					item := domain.Item{ID: "input:" + in.OperationID, TurnID: "active", Kind: "user", Text: in.Text, Status: "sent", SentAt: &now, Final: true}
					if err := v.Model.ApplyEvent(domain.Event{Sequence: v.Model.Sequence + 1, Type: "submission", SessionID: "s", Operation: &op, Item: &item}); err != nil {
						t.Fatal(err)
					}
					v.Sync()
				}
				if tc.stream && frame >= 9 && frame < 37 && frame%3 == 0 {
					d = v.Model.Details["s"]
					d.Items = slices.Clone(d.Items)
					if frame == 9 {
						d.Items = append(d.Items, domain.Item{ID: "new", TurnID: "active", Kind: "assistant", Text: "后续正文"})
					} else {
						d.Items[len(d.Items)-1].Text += "续\n\n正文"
					}
					v.Model.Details["s"] = d
					v.Sync()
				}
				ui.Frame()
				row := v.historyRowBounds[anchor]
				if row.Y > prev.Y+1 {
					t.Fatalf("frame %d: preceding row reversed %.2f → %.2f", frame, prev.Y, row.Y)
				}
				next, _ := ui.Find("会话底部面板")
				if tc.standalone {
					clock, ok := ui.Find("运行时长")
					if !ok || clock.Y+clock.H > next.Y {
						t.Fatalf("frame %d: progress clock hidden behind composer: %+v, dock %.2f", frame, clock, next.Y)
					}
				}
				if math.Abs(float64(next.Y-dock.Y)) > 12 {
					t.Errorf("frame %d: composer jumped %.2f → %.2f", frame, dock.Y, next.Y)
				}
				current, _ := ui.Find(in.Text)
				// Compare successive steps: a long bubble can move quickly
				// mid-flight, but must not lurch as the flight ends.
				if tc.stream && bubble.H > 0 {
					step := current.Y - bubble.Y
					if math.Abs(float64(step-lastStep)) > 9 {
						t.Fatalf("frame %d: bubble step changed %.2f → %.2f", frame, lastStep, step)
					}
					lastStep = step
				}
				prev, dock, bubble = row, next, current
			}
			ui.Advance(time.Second)
			if bubble.H == 0 || !v.lists["s"].AtEnd() || !v.lists["s"].FollowingEnd() {
				t.Fatal("message did not land at the followed end")
			}
		})
	}
}
