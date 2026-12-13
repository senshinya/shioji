//go:build ios || android

package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestMobileQueueArrivalKeepsMountedRows(t *testing.T) {
	session := domain.Session{ID: "queue-frames", Status: domain.ExecutionRunning}
	m := app.NewModel()
	m.SessionID = session.ID
	m.Snapshot = domain.Snapshot{DeviceID: "device", Sessions: []domain.Session{session}}
	m.Details[session.ID] = domain.SessionDetail{Session: session}
	a := &mobileApp{mobileShared: newMobileShared(), model: m}
	editor := &mobileDraftEditor{model: m}
	a.Sync()
	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			a.queue(nil, session, editor, &mobileRequest{}, false)
			ui.Text("editor")
		})
	}, 390, 640)
	defer tt.Close()
	empty, _ := tt.Find("editor")
	in := domain.Submission{OperationID: "first", Text: "待发消息"}
	m.Pending[in.OperationID] = in
	editor.queueMotion.enqueueSubmission(in, ui.Rect{W: 300, H: 40})
	tt.Frame()
	start, ok := tt.Find("editor")
	if !ok || !tt.HasText(in.Text) {
		t.Fatal("missing first queue item", tt.Texts())
	}
	rev := editor.queueMotion.rev()
	initial := rev.Peek()
	before := tt.Stats()
	for range 12 {
		tt.Frame()
	}
	mid, _ := tt.Find("editor")
	if got := rev.Peek() - initial; got != 0 {
		t.Errorf("arrival triggered %d shared updates", got)
	}
	if got := tt.Stats().Made - before.Made; got != 0 {
		t.Errorf("arrival rebuilt %d nodes", got)
	}
	// A receipt can replace the operation ID for dispatch. The incoming
	// row should continue from the same point under the worker's ID.
	d := m.Details[session.ID]
	d.Queue = domain.QueueState{SessionID: session.ID, Revision: 1, Items: []domain.QueueItem{
		{ID: in.OperationID, Input: domain.Submission{OperationID: "dispatch", Text: in.Text}},
	}}
	delete(m.Pending, in.OperationID)
	m.Details[session.ID] = d
	a.Sync()
	tt.Render()
	if confirmed, _ := tt.Find("editor"); confirmed.Y != mid.Y {
		t.Fatalf("receipt moved queue: %v -> %v", mid, confirmed)
	}
	tt.Advance(time.Second)
	end, _ := tt.Find("editor")
	if !(start.Y < mid.Y && mid.Y < end.Y && tt.HasText(in.Text)) {
		t.Fatalf("first arrival stalled: %v -> %v -> %v", start, mid, end)
	}

	if len(editor.queueMotion.arrivals) != 0 {
		t.Fatal("confirmed arrival did not retire")
	}

	d.Queue = domain.QueueState{SessionID: session.ID, Revision: 2}
	m.Details[session.ID] = d
	a.Sync()
	tt.Frame()
	before = tt.Stats()
	tt.Frame()
	closing, _ := tt.Find("editor")
	if closing.Y >= end.Y || closing.Y <= empty.Y || tt.Stats().Made != before.Made {
		t.Fatalf("queue did not collapse in place: %v -> %v", end, closing)
	}
	tt.Advance(time.Second)
	if closed, _ := tt.Find("editor"); closed.Y != empty.Y || tt.HasText(in.Text) {
		t.Fatalf("queue did not release its space: %v -> %v", empty, closed)
	}
}
