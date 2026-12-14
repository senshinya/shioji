//go:build ios || android

package main

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func mountRecentTranscript(t *testing.T, archived bool, controller *app.Controller) (*mobileApp, *ui.Tester, func()) {
	t.Helper()
	session := domain.Session{ID: "s", WorkspaceID: "work", ThreadID: "thread", Archived: archived, Status: domain.ExecutionCompleted}
	detail := previewRecentTranscript(domain.SessionDetail{Session: session, HistoryLoaded: true})
	m := app.NewModel()
	m.Connected, m.SessionID, m.WorkerMinor = true, session.ID, 37
	m.Snapshot.Sessions = []domain.Session{session}
	m.Details[session.ID] = detail
	a := &mobileApp{mobileShared: newMobileShared(), model: m, controller: controller, history: make(map[string]*mobileTranscriptList)}
	a.chat = &mygo.Window{}
	a.windows[a.chat] = true
	a.preview = controller == nil
	mounted := ui.NewSignal(false)
	tester := ui.NewTester(func() {
		ui.Show(mounted.Get, func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				a.renderTranscript(a.chat, session, detail, true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
			})
		})
	}, 390, 720)
	// Disable application read receipts in the isolated tester.
	tester.SetWindowActive(false)
	mounted.Set(true)
	tester.Advance(time.Second)
	if !a.history[session.ID].AtEnd() || !m.Details[session.ID].History.Older {
		t.Fatal("expected a recent page at the bottom")
	}
	return a, tester, func() { mounted.Set(false); tester.Frame() }
}

func TestMobileTranscriptPagesEarlierOnScroll(t *testing.T) {
	for _, tc := range []struct {
		name            string
		archived, wheel bool
		row             int
	}{
		{"archive-touch", true, false, 3},
		{"archive-wheel", true, true, 3},
		{"archive-at-top", true, false, 0},
		{"active-touch", false, false, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tester, _ := mountRecentTranscript(t, tc.archived, nil)
			sid := a.model.SessionID
			a.history[sid].ScrollTo(tc.row, style.Start)
			tester.Frame()
			if !a.model.Details[sid].History.Older {
				t.Fatal("programmatic positioning must not request another page")
			}
			if tc.wheel {
				tester.Scroll(ui.Point{X: 180, Y: 180}, 0, -60)
				tester.Scroll(ui.Point{X: 180, Y: 180}, 0, -500)
			} else {
				tester.FingerDown(ui.Point{X: 180, Y: 180})
				for y := float32(210); y <= 660; y += 15 {
					tester.FingerMove(ui.Point{X: 180, Y: y})
				}
				tester.FingerUp(ui.Point{X: 180, Y: 660})
			}
			tester.Advance(time.Second)
			if h := a.model.Details[sid].History; h.First != 5 || h.Older || h.Last != 25 {
				t.Fatalf("earlier page did not merge: %+v", h)
			}
			if b, ok := tester.Find("排查断线前的记录。"); !ok || b.Y < 0 || b.Y+b.H > 720 {
				t.Fatalf("earliest message not visible after release: %v", b)
			}
		})
	}
}

func TestArchivedHistoryReadLivesUntilCompletionOrUnmount(t *testing.T) {
	for _, mode := range []string{"delayed", "unmount"} {
		t.Run(mode, func(t *testing.T) {
			controller := app.NewController(t.TempDir())
			a, tester, unmount := mountRecentTranscript(t, true, controller)
			m, sid := a.model, a.model.SessionID
			detail := m.Details[sid]
			a.history[sid].ScrollTo(3, style.Start)
			tester.Frame()
			tester.Scroll(ui.Point{X: 180, Y: 180}, 0, -60)
			tester.Scroll(ui.Point{X: 180, Y: 180}, 0, -30)
			tester.Advance(time.Second)
			if len(controller.Jobs) != 1 {
				t.Fatalf("expected one outstanding page, got %d", len(controller.Jobs))
			}
			job := <-controller.Jobs
			query, ok := job.Input.(domain.HistoryQuery)
			if !ok || query.Before != 8 || query.SessionID != sid || query.ThreadID != detail.Session.ThreadID || job.Context.Err() != nil {
				t.Fatalf("lost history read: %+v, err=%v", query, job.Context.Err())
			}
			if mode == "unmount" {
				unmount()
				if job.Context.Err() == nil || m.HistoryReads[sid] != nil {
					t.Fatal("unmount did not release the pending read")
				}
				return
			}
			before, ok := tester.Find("稍后的消息 11")
			data, err := json.Marshal(previewOlderTranscript(detail))
			if err != nil {
				t.Fatal(err)
			}
			job.Apply(m, data, nil)
			a.Sync()
			tester.Frame()
			if m.Details[sid].History.First != 5 {
				t.Fatal("delayed page did not merge")
			}
			if after, found := tester.Find("稍后的消息 11"); !ok || !found || math.Abs(float64(after.Y-before.Y)) > 1 {
				t.Fatalf("page shifted the reading position: %v -> %v", before, after)
			}
		})
	}
}
