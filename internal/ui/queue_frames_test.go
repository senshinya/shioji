package ui

import (
	"encoding/json"
	"fmt"
	"math"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func TestFirstQueueArrivalAfterIdle(t *testing.T) {
	v, ui := nativeQueueFixture()
	defer ui.Close()
	q := v.Model.Queue()
	q.Items = nil
	q.Revision++
	v.Model.SetQueue(q)
	delete(v.Model.QueueExpanded, "s")
	v.Sync()
	ui.Advance(time.Second)
	if err := ui.Click("消息输入"); err != nil {
		t.Fatal(err)
	}
	ui.Type("先看这个问题")
	// No model change while the user pauses before pressing Enter.
	ui.Advance(time.Second)
	ui.Key(0, n.KeyEnter)
	job := feedbackJob(t, v, "turn.enqueue")
	in := job.Input.(domain.Submission)
	prev, _ := ui.Find("待发送队列")
	for i := range 26 {
		if i == 6 {
			q.Revision++
			q.Items = []domain.QueueItem{{ID: in.OperationID, Input: domain.Submission{OperationID: "dispatch", Text: in.Text}}}
			v.Model.SetQueue(q)
			b, _ := json.Marshal(domain.Operation{ID: in.OperationID, SessionID: "s", State: domain.OperationConfirmed})
			job.Apply(v.Model, b, nil)
			v.Sync()
		}
		ui.Frame()
		cur, ok := ui.Find("待发送队列")
		if !ok || cur.H < prev.H-.1 || cur.H > prev.H+12 {
			t.Errorf("frame %d: queue jumped from %v to %v", i, prev, cur)
		}
		saveNativeSkillImage(t, ui, fmt.Sprintf("idle-%02d.png", i))
		prev = cur
	}
	if prev.H < 83 || !ui.HasText(in.Text) || len(v.queueArrivals) > 0 {
		t.Errorf("arrival did not settle: %v, %d active", prev, len(v.queueArrivals))
	}
}

func TestQueueFramesKeepTranscriptStable(t *testing.T) {
	v, ui := nativeQueueFixture()
	defer ui.Close()
	if err := ui.Click("待发送 2"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	submitNativeQueueDraft(t, v, ui, "慢回执")
	rev := v.transcriptRev("s")
	before := rev.Peek()
	ui.Advance(time.Second)
	if got := rev.Peek() - before; got != 0 {
		t.Errorf("pending receipt invalidated transcript %d times", got)
	}
}

func TestQueueDisclosureReusesRows(t *testing.T) {
	v, ui := nativeQueueFixture()
	defer ui.Close()
	v.Model.QueueExpanded["s"] = true
	v.Sync()
	ui.Advance(time.Second)
	for _, name := range []string{"close", "open"} {
		prev, _ := ui.Find("待发送队列")
		if err := ui.Click("待发送 2"); err != nil {
			t.Fatal(err)
		}
		before := ui.Stats().Made
		for i := range 15 {
			ui.Frame()
			cur, _ := ui.Find("待发送队列")
			if math.Abs(float64(cur.H-prev.H)) > 14 {
				t.Errorf("%s frame %d moved more than a fifth of the body: %v -> %v", name, i, prev, cur)
			}
			saveNativeSkillImage(t, ui, fmt.Sprintf("%s-%02d.png", name, i))
			prev = cur
		}
		if made := ui.Stats().Made - before; made != 0 {
			t.Errorf("%s rebuilt %d nodes", name, made)
		}
	}
}

func TestImmediateQueueSendKeepsComposerAnchoredAfterHomeSend(t *testing.T) {
	for _, count := range []int{1, 2} {
		t.Run(fmt.Sprintf("queued=%d", count), func(t *testing.T) {
			v, ui, first := sendFixture(t, true)
			defer ui.Close()
			v.Model.WorkerMinor = 2
			sid := acceptSend(t, v, first, true)
			ui.Advance(time.Second)

			// Keep the composer that descended from Home mounted for the next send.
			d := v.Model.Details[sid]
			d.Turns = []domain.Turn{{ID: "active", Status: domain.ExecutionRunning}}
			d.Queue = domain.QueueState{SessionID: sid, Revision: 1, Items: []domain.QueueItem{
				{ID: "one", Input: domain.Submission{OperationID: "dispatch-one", Text: "先发这条"}},
				{ID: "two", Input: domain.Submission{OperationID: "dispatch-two", Text: "继续排队"}},
			}[:count]}
			v.Model.Details[sid] = d
			v.Model.QueueExpanded[sid] = true
			v.Sync()
			ui.Advance(time.Second)

			editor, _ := ui.Find("消息编辑器")
			input, _ := ui.Find("消息输入")
			feedbackClick(t, ui, "立即发送待发消息 1")
			job := feedbackJob(t, v, "queue.send")
			var maxShift float64
			for frame := range 60 {
				if frame == 5 {
					in := d.Queue.Items[0].Input
					d.Items = append(d.Items, domain.Item{ID: "input:" + in.OperationID, Kind: "user", TurnID: "active", Text: in.Text, Status: "sent", Final: true})
					v.Model.Details[sid] = d
					d.Queue.Items = d.Queue.Items[1:]
					d.Queue.Revision++
					body, _ := json.Marshal(d.Queue)
					job.Apply(v.Model, body, nil)
					v.Sync()
				}
				ui.Frame()
				box, visible := ui.Find("消息编辑器")
				field, shown := ui.Find("消息输入")
				if !visible || !shown {
					t.Fatalf("frame %d: composer disappeared", frame)
				}
				maxShift = max(maxShift, math.Abs(float64(box.Y-editor.Y)), math.Abs(float64(field.Y-input.Y)))
			}
			if maxShift > .5 {
				t.Errorf("immediate dispatch moved the composer by %.1f DIP", maxShift)
			}
			if ui.HasText(fmt.Sprintf("待发送 %d", count)) || !ui.HasText("先发这条") {
				t.Fatal("queued message did not enter the conversation")
			}
		})
	}
}
