//go:build ios || android

package main

import (
	"runtime"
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

func TestMobileQueueEditDockMotion(t *testing.T) {
	for _, mode := range []string{"cancel", "save", "reduced", "reverse", "reopen"} {
		t.Run(mode, func(t *testing.T) {
			a, sid, _ := newMobileIndicatorTestApp(false)
			m := a.model
			m.WorkspaceID = "w1"
			key := m.DraftKey()
			if mode == "save" || mode == "reopen" {
				m.Drafts[key] = "保留普通草稿"
			}
			original := m.Drafts[key]
			item := domain.QueueItem{ID: "queued", Input: domain.Submission{Text: "一\n二\n三\n四\n五\n六", OperationID: "op"}}
			m.SetQueue(domain.QueueState{SessionID: sid, Revision: 1, Items: []domain.QueueItem{item}})
			begin := func() {
				if err := m.EditQueued(item.ID); err != nil {
					t.Fatal(err)
				}
				a.Sync()
			}
			if mode == "reopen" {
				begin()
			}
			a.Sync()
			tt := ui.NewTester(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
					a.conversationBody(nil, a.session(), m.Details[sid], nil, a.bindDraftEditor(a.draftTarget()), false, firstSubmissionView{})
				})
			}, 390, 740)
			defer tt.Close()
			tt.SetPreferences(ui.Preferences{TextScale: 1, ReduceMotion: mode == "reduced"})
			tt.Advance(time.Second)
			measure := func() [2]float32 {
				queue, ok := tt.Find("待发消息列表")
				if !ok {
					t.Fatal(tt.Texts())
				}
				return [2]float32{queue.Y, a.conversationEditor.sendScroll.composerBounds.H}
			}
			if mode == "reopen" {
				if a.conversationEditor.Doc.Text().String() != item.Input.Text {
					t.Fatal("missing restored queue draft")
				}
				m.CancelQueueEdit(sid)
				a.Sync()
				tt.Advance(time.Second)
				if a.conversationEditor.Doc.Text().String() != original {
					t.Fatal("editing on page entry lost the ordinary draft")
				}
				return
			}
			before := measure()
			begin()
			tt.Frame()
			start := measure()
			tt.Advance(100 * time.Millisecond)
			mid := measure()
			if mode == "reverse" {
				m.CancelQueueEdit(sid)
				a.Sync()
				tt.Frame()
				reversed := measure()
				if reversed[1] <= before[1] || reversed[1] > mid[1]+1 {
					t.Fatalf("cancel jumped to an endpoint: %v -> %v -> %v", before, mid, reversed)
				}
				begin()
			}
			tt.Advance(time.Second)
			open := measure()
			if !tt.HasText("正在编辑待发消息") || a.conversationEditor.Doc.Text().String() != item.Input.Text {
				t.Fatalf("missing edit: %v", tt.Texts())
			}
			if mode == "save" {
				m.SuspendQueueEdit(sid)
			} else {
				m.CancelQueueEdit(sid)
			}
			a.Sync()
			tt.Frame()
			closing := measure()
			tt.Advance(100 * time.Millisecond)
			back := measure()
			tt.Advance(time.Second)
			end := measure()
			if end != before || a.conversationEditor.Doc.Text().String() != original || tt.HasText("正在编辑待发消息") {
				t.Fatalf("draft did not recover: %v -> %v, %v", before, end, tt.Texts())
			}
			if mode == "reduced" {
				if start != open || closing != end {
					t.Fatalf("reduced motion delayed: %v %v %v %v", start, open, closing, end)
				}
				return
			}
			between := func(low, sample, high [2]float32) bool {
				return low[0] > sample[0] && sample[0] > high[0] && low[1] < sample[1] && sample[1] < high[1]
			}
			if !between(start, mid, open) || !between(end, back, closing) {
				t.Fatalf("queue top and composer height jumped: %v -> %v -> %v -> %v -> %v -> %v -> %v", before, start, mid, open, closing, back, end)
			}
		})
	}
}

func TestMobileQueuePreviewSurvivesTranscriptRepaint(t *testing.T) {
	a, sid, _ := newMobileIndicatorTestApp(false)
	item := domain.QueueItem{ID: "q", Input: domain.Submission{Text: "第一行\n第二行完整内容", OperationID: "op"}}
	a.model.SetQueue(domain.QueueState{SessionID: sid, Revision: 1, Items: []domain.QueueItem{item}})
	a.Sync()
	var menu mobileContextMenu
	defer menu.cancelPending()
	var sibling ui.Element
	tt := ui.NewTester(func() {
		menu.drawQueues(a, nil)
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			sibling = ui.Text("stream")
			a.conversationBody(nil, a.session(), a.model.Details[sid], nil, a.bindDraftEditor(a.draftTarget()), false, firstSubmissionView{})
		})
	}, 390, 740)
	defer tt.Close()
	wantExcluded := 0
	if runtime.GOOS == "android" {
		wantExcluded = 2
	}
	for i := 0; i < 5; i++ {
		sibling.Repaint()
		tt.Frame()
		if len(menu.lastRows) != 1 || menu.lastRows[0].Message == nil || menu.lastRows[0].Message.Text != item.Input.Text || len(menu.lastExcluded) != wantExcluded {
			t.Fatalf("frame %d: lost queue preview: %+v, exclusions %v, sequence %d", i, menu.lastRows, menu.lastExcluded, menu.sequence)
		}
	}
}
