//go:build ios || android

package main

import (
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func cachedMobileTranscript(t *testing.T) (*mobileApp, *ui.Tester, domain.SessionDetail) {
	t.Helper()
	m := app.NewModel()
	session := domain.Session{ID: "cached", WorkspaceID: "work", ThreadID: "thread", Status: domain.ExecutionCompleted}
	m.Snapshot = domain.Snapshot{DeviceID: "device", Sessions: []domain.Session{session,
		{ID: "other", WorkspaceID: "work", ThreadID: "other-thread"}}}
	m.SessionID = session.ID
	cached := domain.SessionDetail{Session: session, Sequence: 40, History: &domain.HistoryWindow{First: 1, Last: 40}}
	for i := 1; i <= 40; i++ {
		cached.Items = append(cached.Items, domain.Item{ID: fmt.Sprint("cached-", i), Order: int64(i),
			Kind: "assistant", Text: fmt.Sprintf("缓存消息 %02d", i)})
	}
	m.Details[session.ID] = cached
	a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			session := a.session()
			dock := ui.Row().Style(s.Position(s.Absolute), s.Bottom(0), s.Width(s.Fill), s.Height(40))
			latest := a.renderTranscript(nil, session, m.Details[session.ID], true, nil, nil, nil, dock, firstSubmissionView{})
			latest()
		})
	}, 393, 700)
	return a, tester, cached
}

func TestChildTranscriptRemountPreservesFollowAndReading(t *testing.T) {
	m := app.NewModel()
	m.Connected = true
	a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}
	l := newMobileTranscriptList()
	l.ScrollToEnd()
	timeline := mobileToolTimeline{bodies: make(map[string]*bool)}
	items := []domain.Item{}
	for i := 1; i <= 45; i++ {
		items = append(items, domain.Item{ID: fmt.Sprint(i), Order: int64(i), Kind: "assistant", Text: "消息" + fmt.Sprint(i), Final: true})
	}
	count := ui.NewSignal(40)
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Dynamic(func() {
				a.workHistoryList(nil, domain.Session{ID: "session"}, l, ui.Element{}, nil, items[:count.Get()],
					&timeline, domain.WorkActivity{ID: "id", Kind: "agent"}, false, "", nil, time.Time{},
					&mobileRequest{}, true, func(int64) {}, func() { ui.Text("header") },
					func(item domain.Item) { ui.Text(item.Text).Style(s.Height(32)) }, nil)
			})
		})
	}, 393, 700)
	defer tt.Close()
	check := func(want bool) {
		t.Helper()
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
		if l.FollowingEnd() != want || l.AtEnd() != want {
			t.Fatalf("expected follow=%v, got follow=%v end=%v", want, l.FollowingEnd(), l.AtEnd())
		}
	}
	check(true)
	count.Set(41)
	check(true)
	tt.Scroll(ui.Point{X: 180, Y: 300}, 0, -155)
	check(false)
	count.Set(42)
	check(false)
	l.ScrollToEnd(ui.Smooth)
	check(true)
	count.Set(45)
	check(true)
}

func TestMobileHistoryFollowIntent(t *testing.T) {
	for _, mode := range []string{"reading", "following", "paged"} {
		t.Run(mode, func(t *testing.T) {
			a, tt, d := cachedMobileTranscript(t)
			defer tt.Close()
			m := a.model
			sid := d.Session.ID
			m.Connected = true
			m.Snapshot.Sequence = 40
			d.History.Newer = mode == "paged"
			frame := func() { m.Details[sid] = d; a.Sync(); tt.Frame(); tt.Advance(time.Second); tt.Frame() }
			frame()
			l := a.history[sid]
			if mode == "reading" {
				tt.Scroll(ui.Point{X: 180, Y: 300}, 0, -130)
			}
			if mode != "paged" {
				m.Connected = false
				m.ConnectionPhase = app.ConnectionSyncing
				frame()
				m.Connected = true
				m.ConnectionPhase = app.ConnectionIdle
			}
			for i := int64(41); i <= 43; i++ {
				m.Snapshot.Sequence = i
				d.Sequence = i
				d.Items = append(d.Items, domain.Item{ID: fmt.Sprint("cached-", i), Order: i, Kind: "assistant", Text: fmt.Sprintf("缓存消息 %02d", i)})
				d.History = &domain.HistoryWindow{First: 1, Last: i}
				if i == 41 && mode == "paged" {
					l.ScrollToEnd()
				}
				frame()
				want := mode != "reading"
				if l.FollowingEnd() != want || l.AtEnd() != want {
					t.Fatalf("message %d, follow=%v end=%v", i, l.FollowingEnd(), l.AtEnd())
				}
			}
		})
	}
}

func TestMobileLatestButtonWhileReturningToMissingPage(t *testing.T) {
	a, tt, d := cachedMobileTranscript(t)
	defer tt.Close()
	sid := d.Session.ID
	a.model.Connected = true
	a.controller = app.NewController("")
	d.History.Newer = true
	a.model.Details[sid] = d
	a.Sync()
	tt.Advance(time.Second)
	if err := tt.Click("回到最新消息"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	read := a.model.HistoryReads[sid]
	if read == nil || !read.Pending || !read.ReturningToLatest {
		t.Fatal("latest page was not requested")
	}
	if tt.HasText("回到最新消息") {
		t.Fatal("latest button stayed visible while returning")
	}
	read.Pending = false
	read.Error = "offline"
	a.Sync()
	tt.Advance(time.Second)
	if !tt.HasText("回到最新消息") {
		t.Fatal("latest button did not return after a failed read")
	}
}
