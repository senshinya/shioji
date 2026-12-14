//go:build ios || android

package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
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

func TestMobileLastQueueAutoDispatchClosesPanel(t *testing.T) {
	for _, order := range []string{"together", "queue-first", "message-first", "late-removal", "reduced", "refilled"} {
		t.Run(order, func(t *testing.T) {
			a, sid, _ := newMobileIndicatorTestApp(false)
			m := a.model
			d := m.Details[sid]
			entry := domain.QueueItem{ID: "enqueue", Input: domain.Submission{OperationID: "dispatch", Text: "继续检查移动端"}}
			d.Queue = domain.QueueState{SessionID: sid, Revision: 1, Items: []domain.QueueItem{entry}}
			m.Details[sid] = d
			editor := &mobileDraftEditor{model: m, target: a.draftTarget()}
			editor.Sync(m, editor.target.key, nil)
			a.Sync()
			tt := ui.NewTester(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(mobilePalette.canvas)).Children(func() {
					a.conversationBody(nil, a.session(), m.Details[sid], nil, editor, false, firstSubmissionView{})
				})
			}, 390, 720)
			defer tt.Close()
			tt.SetPreferences(ui.Preferences{ReduceMotion: order == "reduced"})
			tt.Advance(time.Second)
			if !tt.HasText("待发队列 · 1 条") || editor.queueMotion.sources["dispatch"].bounds.W <= 0 {
				t.Fatalf("no source for queued input: %v", tt.Texts())
			}
			empty := func() {
				d.Queue = domain.QueueState{SessionID: sid, Revision: 2}
			}
			sent := func() {
				now := time.Now()
				d.Turns[0].Status = domain.ExecutionCompleted
				d.Turns = append(d.Turns, domain.Turn{ID: "next", Order: 2, Status: domain.ExecutionRunning, StartedAt: &now})
				d.Items = append(d.Items, domain.Item{ID: "input:dispatch", TurnID: "next", Kind: "user", Order: 2, Text: entry.Input.Text, Status: "sent", SentAt: &now, Final: true})
				d.History = &domain.HistoryWindow{First: 1, Last: 2}
			}
			syncDetail := func() {
				d.Sequence++
				m.Details[sid] = d
				a.Sync()
				tt.Render()
			}
			switch order {
			case "queue-first":
				empty()
				syncDetail()
				for range 5 {
					tt.Frame()
				}
				sent()
			case "late-removal":
				// The sent row is authoritative even while the server still
				// lists this operation in the last queue snapshot.
				sent()
			case "message-first":
				sent()
				syncDetail()
				for range 5 {
					tt.Frame()
				}
				empty()
			default:
				empty()
				sent()
			}
			syncDetail()
			var heights []float32
			for frame := range 52 {
				if order == "refilled" && frame == 10 {
					d.Queue = domain.QueueState{SessionID: sid, Revision: 3, Items: []domain.QueueItem{{ID: "second", Input: domain.Submission{OperationID: "next-op", Text: "下一条待发消息"}}}}
					syncDetail()
				}
				tt.Frame()
				heights = append(heights, a.history[sid].queueOverlayRelease)
			}
			if !tt.HasText(entry.Input.Text) {
				t.Fatalf("missing sent input: %v", tt.Texts())
			}
			if order == "refilled" {
				if !tt.HasText("下一条待发消息") || !tt.HasText("待发队列 · 1 条") || a.history[sid].queueOverlayRelease != 0 {
					t.Fatalf("refill lost: %v %v", tt.Texts(), heights)
				}
				return
			}
			if tt.HasText("待发队列 · 1 条") || len(editor.queueMotion.display.Items) != 0 || a.history[sid].queueOverlayRelease != 0 {
				t.Fatalf("panel survived dispatch: displayed=%d, released heights=%v, send=%q", len(editor.queueMotion.display.Items), heights, editor.sendScroll.operation)
			}
			if order == "late-removal" {
				empty()
				syncDetail()
				tt.Frame()
				if editor.sendScroll.operation != "" || tt.HasText("待发队列 · 1 条") {
					t.Fatal("late removal replayed the queued message")
				}
			}
			if order != "reduced" {
				steps := 0
				for i, h := range heights {
					if i > 0 && steps > 0 && h > heights[i-1]+0.01 {
						t.Fatalf("queue reopened during departure: %v", heights)
					}
					if i > 0 && h > 0 && h < heights[i-1] {
						steps++
					}
				}
				if steps < 4 {
					t.Fatalf("no continuous release during flight: %v", heights)
				}
			}
		})
	}
}
