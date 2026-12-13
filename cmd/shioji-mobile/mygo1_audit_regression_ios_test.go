package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestMobileConversationFindTypingKeepsFocusWithoutRemount(t *testing.T) {
	sid := "sess-find-focus"
	detail := makeFilledAuditDetail(sid, 4, false)
	detail.Items[0].Text = "alpha needle first"
	detail.Items[1].Text = "beta needle second"
	a, _ := newAuditMobileApp(sid, detail)
	page := &mygo.Window{}
	a.windows = map[*mygo.Window]bool{page: true}
	a.detail = page
	a.openConversationFind(page, a.session(), false)

	tester := ui.NewTester(func() {
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.conversationTopOverlay(page, a.session(), a.model.Details[sid], *a.findSlot(false), false, false, false)
		})
	}, 390, 780)
	tester.Advance(100 * time.Millisecond)

	if err := tester.Focus(inConversationFind); err != nil {
		t.Fatalf("focus find field failed: %v", err)
	}
	tester.Frame()
	for _, ch := range []string{"n", "e", "e", "d", "l", "e"} {
		tester.Type(ch)
		// Also simulate streaming transcript updates arriving while typing.
		a.bump(a.transcriptRev(sid))
		tester.Frame()
		if !tester.Focused(inConversationFind) {
			t.Fatalf("conversation find lost focus after typing %q", ch)
		}
	}
	f := *a.findSlot(false)
	if f == nil || f.query != "needle" {
		t.Fatalf("expected find query %q, got %#v", "needle", f)
	}
}

func TestMobileSideChatInputSurvivesOverlayRevBump(t *testing.T) {
	sid := "sess-sidechat-focus"
	detail := makeFilledAuditDetail(sid, 2, false)
	a, _ := newAuditMobileApp(sid, detail)
	st := a.sideChatFor(sid)
	st.open = true
	st.collapsed = false

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.mobileSideChatPanel(sid)
		})
	}, 390, 780)
	tester.Advance(250 * time.Millisecond)

	if err := tester.Focus("旁聊问题"); err != nil {
		t.Fatalf("focus side-chat input failed: %v", err)
	}
	tester.Frame()
	tester.Type("abc")
	// Simulate an incoming side-chat reply / overlayRev bump.
	st.messages = append(st.messages, protocol.SideChatMessage{Role: "assistant", Text: "旁聊回复"})
	a.bump(a.signals().overlayRev)
	tester.Frame()
	if !tester.Focused("旁聊问题") {
		t.Fatalf("side-chat input lost focus after overlayRev bump")
	}
	tester.Type("def")
	tester.Frame()
	if st.draft != "abcdef" {
		t.Fatalf("expected side-chat draft %q, got %q", "abcdef", st.draft)
	}
}

func TestMobileRequestPanelSurvivesTranscriptStreaming(t *testing.T) {
	sid := "sess-req-focus"
	detail := makeFilledAuditDetail(sid, 2, false)
	a, draft := newAuditMobileApp(sid, detail)
	page := &mygo.Window{}
	a.windows = map[*mygo.Window]bool{page: true}
	draft.target = a.draftTarget()
	draft.Sync(a.model, draft.target.key, nil)

	a.model.Snapshot.PendingRequests = []domain.PendingRequest{{
		ID:        "req-1",
		SessionID: sid,
		Kind:      "form",
		Title:     "确认选项",
		Revision:  1,
		State:     domain.RequestPending,
		Fields: []domain.FormField{
			{ID: "answer", Title: "补充说明", Type: "string"},
		},
	}}
	a.Sync()

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.drawComposer(page, a.session(), draft, false, false)
		})
	}, 390, 780)
	tester.Advance(300 * time.Millisecond)

	field, ok := tester.AccessByRole(ui.RoleTextField, "补充说明")
	if !ok || field.Bounds.W <= 0 {
		t.Fatalf("expected request panel form field to be visible, got %+v", field)
	}
	tester.ClickAt(ui.Point{X: field.Bounds.X + field.Bounds.W/2, Y: field.Bounds.Y + field.Bounds.H/2})
	tester.Frame()
	tester.Type("hello")
	// Stream chunks while user is typing in the request panel.
	a.bump(a.transcriptRev(sid), a.signals().composerRev, a.signals().detailRev)
	tester.Frame()
	if !tester.Focused("补充说明") {
		t.Fatalf("request panel form input lost focus during transcript streaming")
	}
}

func TestMobileQueueHidesCleanlyWithoutBorderSliver(t *testing.T) {
	sid := "sess-queue-hide"
	detail := makeFilledAuditDetail(sid, 2, false)
	detail.Queue = domain.QueueState{
		SessionID: sid,
		Revision:  1,
		Items: []domain.QueueItem{
			{ID: "q1", Input: domain.Submission{Text: "first queued"}},
			{ID: "q2", Input: domain.Submission{Text: "second queued"}},
		},
	}
	a, draft := newAuditMobileApp(sid, detail)
	a.model.Preferences.ReduceMotion = true
	a.Sync()

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.queueReactive(nil, a.session(), draft, a.queueRequest(sid), func() bool { return false })
		})
	}, 390, 400)
	tester.Advance(50 * time.Millisecond)

	if !tester.HasText("待发队列 · 2 条") {
		t.Fatalf("expected queue panel to render 2 queued items")
	}

	// Remove all queued items and advance; queue panel must completely hide (0px height, no border sliver).
	d := a.model.Details[sid]
	d.Queue = domain.QueueState{Revision: 2}
	a.model.Details[sid] = d
	a.Sync()
	tester.Advance(350 * time.Millisecond)

	if tester.HasText("待发队列") {
		t.Fatalf("expected queue panel to be completely hidden after last queued item was deleted")
	}
}

func TestMobileSignalsEvictsClosedSessionHash(t *testing.T) {
	sid := "sess-evict"
	detail := makeFilledAuditDetail(sid, 2, false)
	a, _ := newAuditMobileApp(sid, detail)
	a.Sync()
	if _, ok := a.lastTranscriptHash[sid]; !ok {
		t.Fatalf("expected lastTranscriptHash entry for active session %q", sid)
	}
	prevRev := a.transcriptRev(sid).Peek()

	// Evict the session from active state and m.Details.
	a.model.SessionID = ""
	delete(a.model.Details, sid)
	a.Sync()

	if _, stillPresent := a.lastTranscriptHash[sid]; stillPresent {
		t.Fatalf("expected evicted session %q to be removed from lastTranscriptHash", sid)
	}
	revAfterEvict := a.transcriptRev(sid).Peek()
	if revAfterEvict <= prevRev {
		t.Fatalf("expected one-time transcriptRev bump on eviction (%d -> %d)", prevRev, revAfterEvict)
	}
	// Subsequent Sync calls must not bump or re-insert the evicted session.
	a.Sync()
	if a.transcriptRev(sid).Peek() != revAfterEvict {
		t.Fatalf("expected no further transcriptRev bumps for evicted session")
	}
	if _, readded := a.lastTranscriptHash[sid]; readded {
		t.Fatalf("expected evicted session not to be re-inserted into lastTranscriptHash")
	}
	_ = app.SessionLocation{}
}
