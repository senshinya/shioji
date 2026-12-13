package ui

import (
	"fmt"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

// Count structural invalidations, not wall time. A slow receipt can outlive
// every frame of the flight and must not become a perpetual animation.
func TestSendFramesKeepTranscriptStable(t *testing.T) {
	for _, home := range []bool{true, false} {
		t.Run(fmt.Sprintf("home=%v", home), func(t *testing.T) {
			v, ui, job := sendFixture(t, home)
			rev := v.transcriptRev(v.Model.SessionID)
			before := rev.Peek()
			start, ok := ui.Find("用户消息气泡")
			ui.Advance(180 * time.Millisecond)
			mid, visible := ui.Find("用户消息气泡")
			if !ok || !visible || mid.Y >= start.Y {
				t.Fatal("bubble did not leave the editor", start, mid)
			}
			if got := rev.Peek() - before; got != 0 {
				t.Errorf("bubble flight invalidated the transcript %d times", got)
			}
			id := acceptSend(t, v, job, true)
			ui.Frame()
			ui.Advance(time.Second)
			if v.sent != nil || !ui.HasText("Explain a tree rotation.") {
				t.Fatal("receipt did not leave a settled message")
			}
			rev = v.transcriptRev(id)
			before = rev.Peek()
			ui.Advance(time.Second)
			if got := rev.Peek() - before; got != 0 {
				t.Errorf("settled send invalidated the transcript %d times", got)
			}
		})
	}
}

func TestSteerFramesKeepTranscriptStable(t *testing.T) {
	for _, tools := range []bool{false, true} {
		t.Run(fmt.Sprintf("tools=%v", tools), func(t *testing.T) {
			v, ui := steerScrollFixture(false, tools, false)
			d := v.Model.Details["s"]
			if !tools {
				d.Items[len(d.Items)-1].TurnID = "active"
			}
			v.Model.Details["s"] = d
			v.Sync()
			ui.Advance(time.Second)
			feedbackClick(t, ui, "消息输入")
			ui.Type("追加一项检查")
			ui.Key(n.Cmd, n.KeyEnter)
			feedbackJob(t, v, "turn.steer")
			rev := v.transcriptRev("s")
			before := rev.Peek()
			ui.Advance(80 * time.Millisecond)
			if got := rev.Peek() - before; got != 0 {
				t.Errorf("pending steer invalidated the transcript %d times", got)
			}
			in := v.homeSend.in
			item := domain.Item{ID: "input:" + in.OperationID, TurnID: "active", Kind: "user", Text: in.Text, Status: "sent", Final: true}
			if err := v.Model.ApplyEvent(domain.Event{Sequence: 1, Type: "submission", SessionID: "s", Item: &item}); err != nil {
				t.Fatal(err)
			}
			v.Sync()
			ui.Frame()
			before = rev.Peek()
			// Dropping the outgoing tool status changes the bubble's row
			// index. Its entrance must continue from the current position.
			prev, visible := ui.Find(in.Text)
			for frame := range 25 {
				ui.Frame()
				cur, ok := ui.Find(in.Text)
				if tools && (!visible || !ok || cur.Y > prev.Y+1) {
					t.Fatalf("steer restarted at frame %d: %v -> %v", frame, prev, cur)
				}
				prev, visible = cur, ok
			}
			// Allow the boundary between the old reply footer and the new input.
			if got := rev.Peek() - before; got > 2 {
				t.Errorf("steer handoff and flight invalidated the transcript %d times", got)
			}
			ui.Advance(time.Second)
			if !ui.HasText(in.Text) || v.sent != nil || v.steerFooterTransition() != nil || !v.lists["s"].AtEnd() {
				t.Fatal("steer did not settle at the end of the conversation")
			}
			// A retained bubble must follow the active theme even if the
			// conversation was mounted before the switch to dark mode.
			bubble, ok := ui.Find("用户消息气泡")
			if !ok {
				t.Fatal("missing settled bubble")
			}
			fill := ui.Image().RGBAAt(int(bubble.X+8), int(bubble.Y+bubble.H/2))
			if fill.R > 80 {
				t.Fatalf("dark bubble retained a light background: %v", fill)
			}
		})
	}
}
