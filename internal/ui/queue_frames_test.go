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
