package main

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

func TestMobileForkKeepsSuffixInvisibleThroughImmediateHandoff(t *testing.T) {
	source := makeFilledAuditDetail("source", 2, false)
	source.Turns[0].Order, source.Turns[1].Order = 1, 2
	const kept, suffix = "Reply kept by the fork", "Following reply that must not flash"
	source.Items[1].Text, source.Items[3].Text = kept, suffix
	target := source
	target.Session.ID, target.Session.ThreadID = "fork", "fork-thread"
	target.Items, target.Turns = source.Items[:2], source.Turns[:1]
	a, _ := newAuditMobileApp(source.Session.ID, source)
	a.model.Details[target.Session.ID] = target
	a.model.Snapshot.Sessions = append(a.model.Snapshot.Sessions, target.Session)
	a.Sync()
	tester := ui.NewTester(func() {
		a.capturePost()
		sig := a.signals()
		ui.DynamicOn(sig.activeSessionID.Get, func(sid string) {
			if sid == "" {
				sid = a.model.SessionID
			}
			detail := a.model.Details[sid]
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#ffffff"))).Children(func() {
				a.renderTranscript(nil, detail.Session, detail, true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
			})
		})
	}, 390, 620)
	tester.Frame()
	suffixBounds, ok := tester.Find(suffix)
	if !ok {
		t.Fatalf("source suffix is missing: %v", tester.Texts())
	}
	ink := func() uint8 {
		frame := tester.Image()
		darkest := uint8(255)
		for y := int(suffixBounds.Y); y < int(suffixBounds.Y+suffixBounds.H); y++ {
			for x := int(suffixBounds.X); x < int(suffixBounds.X+suffixBounds.W); x++ {
				darkest = min(darkest, frame.RGBAAt(x, y).R)
			}
		}
		return darkest
	}
	if before := ink(); before > 130 {
		t.Fatalf("suffix is already faint before the fork: ink=%d", before)
	}

	key := a.model.WorkKey(source.Session.ID, "")
	visual := &mobileHistoryVisual{
		input:  domain.HistoryChange{SessionID: source.Session.ID, TurnID: source.Turns[0].ID},
		suffix: map[string]bool{source.Turns[1].ID: true},
	}
	visual.dispatch = func() {
		visual.sent = true
		delete(a.historyRequests, key)
		a.model.SessionID = target.Session.ID
		a.Sync()
	}
	a.historyRequest(key).visual = visual
	a.Sync()
	tester.Render()
	tester.Advance(conversationui.HistoryForkFadeDuration * 4 / 5)
	if mid := ink(); mid < 175 {
		t.Fatalf("suffix did not fade: ink=%d", mid)
	}
	tester.Advance(conversationui.HistoryForkFadeDuration / 5)
	if last := ink(); last < 240 {
		t.Fatalf("suffix flashed when the fork was accepted: ink=%d", last)
	}
	tester.Advance(20 * time.Millisecond)
	if last := ink(); last < 240 {
		t.Fatalf("suffix flashed while handing off to the fork: ink=%d", last)
	}
	if a.model.SessionID != target.Session.ID {
		t.Fatal("the completed fade did not hand off to the fork")
	}
	if _, ok := tester.Find(kept); !ok {
		t.Fatalf("the fork did not show the shared reply: %v", tester.Texts())
	}
}
