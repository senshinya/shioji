//go:build ios || android

package main

import (
	"fmt"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func TestMobileProgressiveHistoryKeepsVisibleMessage(t *testing.T) {
	for _, mode := range []string{"short", "compact", "long", "reading", "reduced"} {
		t.Run(mode, func(t *testing.T) {
			session := domain.Session{ID: "s", ThreadID: "thread", Status: domain.ExecutionCompleted}
			a := newAlignmentTestApp(session, domain.SessionDetail{Session: session})
			m := a.model
			a.latestSessionEntry = session.ID
			read := m.BeginHistoryRead(session.ID)
			query := domain.HistoryQuery{SessionID: session.ID, TailFirst: true, Rounds: 40}
			page := domain.SessionDetail{Session: session, Sequence: 40, History: &domain.HistoryWindow{First: 1, Last: 40, WindowFirst: 1, WindowLast: 40}}
			for i := 1; i <= 40; i++ {
				text := fmt.Sprintf("第 %d 条历史消息", i)
				page.Items = append(page.Items, domain.Item{ID: fmt.Sprint(i), Order: int64(i), Kind: "assistant", Text: text, Final: true})
			}
			if mode == "compact" {
				// Even the complete window can fit when most of the transfer
				// was tool output hidden by collapsed rows.
				page.Items = page.Items[37:]
				page.History.First, page.History.WindowFirst = 38, 38
			}
			tester := ui.NewTesterWith(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					dock := ui.Row().Style(s.Position(s.Absolute), s.Bottom(0), s.Width(s.Fill), s.Height(76))
					a.renderTranscript(nil, session, m.Details[session.ID], true, nil, nil, nil, dock, firstSubmissionView{})
				})
			}, 393, 700, ui.TesterOptions{ReduceMotion: mode == "reduced"})
			defer tester.Close()
			tester.Advance(260 * time.Millisecond)
			if tester.HasText("正在读取会话") {
				t.Error("brief read flashed the progress indicator")
			}
			start := len(page.Items) - 2
			if mode == "long" || mode == "reading" {
				start = 10
			}
			tail := page
			tail.Items = page.Items[start:]
			tail.History = &domain.HistoryWindow{First: page.Items[start].Order, Last: 40, Older: true, WindowFirst: page.History.WindowFirst, WindowLast: 40}
			m.MergeHistoryPreview(tail, read, query)
			a.Sync()
			tester.Render()
			marker := page.Items[len(page.Items)-1].Text
			first, found := tester.Find(marker)
			tester.Advance(200 * time.Millisecond)
			if last, ok := tester.Find(marker); !found || !ok || math.Abs(float64(first.Y-last.Y)) > 1 {
				t.Fatalf("first chunk moved during entry: %v -> %v", first, last)
			}
			if tester.HasText("正在加载更早历史…") {
				t.Error("background history showed the manual paging spinner")
			}
			if mode == "reading" {
				tester.Scroll(ui.Point{X: 180, Y: 300}, 0, -140)
				tester.Frame()
				marker = page.Items[32].Text
			}
			before, ok := tester.Find(marker)
			if !ok || a.history[session.ID].FollowingEnd() == (mode == "reading") {
				t.Fatal("preview did not establish reading position", before, tester.Texts())
			}
			if err := m.MergeHistoryPage(page, read, true, query); err != nil {
				t.Fatal(err)
			}
			a.Sync()
			a.Sync()
			for frame := 0; frame < 36; frame++ {
				tester.Render()
				pos, ok := tester.Find(marker)
				if !ok || math.Abs(float64(pos.Y-before.Y)) > 1 {
					t.Fatalf("frame %d moved %q from %v to %v", frame, marker, before, pos)
				}
				tester.Advance(16 * time.Millisecond)
			}
		})
	}
}

// Refreshing a cached tail is not a request to page up. Adding the paging
// spinner for the duration of the read pushes a short transcript down and
// pulls it back up even when the server returns exactly the same messages.
func TestMobileCachedTailDoesNotScrollDuringOpeningRead(t *testing.T) {
	a, tester, page := cachedMobileTranscript(t)
	defer tester.Close()
	m := a.model
	m.Connected = true
	sid := page.Session.ID
	page.Items = page.Items[38:]
	page.History = &domain.HistoryWindow{First: 39, Last: 40, Older: true}
	m.Details[sid] = page
	m.FoldToolHistory[sid] = true
	a.Sync()
	tester.Frame()
	marker := page.Items[1].Text
	before, ok := tester.Find(marker)
	if !ok {
		t.Fatal("missing cached tail")
	}
	read := m.BeginHistoryRead(sid)
	m.FoldToolHistory[sid] = true
	a.Sync()
	tester.Frame()
	during, visible := tester.Find(marker)
	if err := m.MergeHistoryPage(page, read, true, domain.HistoryQuery{SessionID: sid}); err != nil {
		t.Fatal(err)
	}
	m.FoldToolHistory[sid] = true
	a.Sync()
	tester.Frame()
	after, ok := tester.Find(marker)
	if !visible || !ok || math.Abs(float64(before.Y-during.Y)) > 1 || math.Abs(float64(during.Y-after.Y)) > 1 {
		t.Fatalf("cached tail jumped from %v to %v and back to %v", before, during, after)
	}
}
