package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
)

// Regression: typing into the conversation composer must keep richtext.EditorBase
// mounted in retained mode without losing focus or reordering characters, even
// while OnChange publishes the draft and bumps composerRev/mentionRev.
func TestMobileComposerTypingKeepsFocusAndOrderWithoutRemount(t *testing.T) {
	sid := "sess-typing"
	detail := makeFilledAuditDetail(sid, 2, false)
	a, draft := newAuditMobileApp(sid, detail)
	page := &mygo.Window{}
	a.windows = map[*mygo.Window]bool{page: true}
	draft.target = a.draftTarget()
	draft.Sync(a.model, draft.target.key, nil)

	// 1. Test drawComposer with a real page handle so OnChange exercises
	// b.current(a, page) -> b.Publish -> a.save -> a.bump(composerRev, mentionRev).
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.drawComposer(page, a.session(), draft, false, false)
		})
	}, 390, 780)
	tester.Advance(150 * time.Millisecond)

	if err := tester.Focus("消息"); err != nil {
		t.Fatalf("focus composer failed: %v", err)
	}
	tester.Frame()
	if !tester.Focused("消息") {
		t.Fatalf("expected composer to remain focused immediately after Focus")
	}

	for _, ch := range []string{"h", "e", "l", "l", "o", " ", "世", "界"} {
		tester.Type(ch)
		tester.Frame()
		if !tester.Focused("消息") {
			t.Fatalf("composer lost focus after typing %q (doc=%q)", ch, draft.Doc.Text().String())
		}
		if active, _ := tester.TextInputActive(); !active {
			t.Fatalf("text input session deactivated after typing %q", ch)
		}
	}

	// Simulate IME composition (pinyin -> committed Chinese text) without losing
	// focus or scrambling order.
	tester.Compose("nihao", 5)
	tester.Frame()
	if !tester.Focused("消息") {
		t.Fatalf("composer lost focus during IME composition")
	}
	tester.Type("你好")
	tester.Frame()

	const want = "hello 世界你好"
	if got := draft.Doc.Text().String(); got != want {
		t.Fatalf("expected typed text %q in exact order, got %q", want, got)
	}
	if got := a.model.Drafts[draft.target.key]; got != want {
		t.Fatalf("expected published draft %q, got %q", want, got)
	}
	if start, end := draft.Doc.Selection(); start != 10 || end != 10 {
		t.Fatalf("expected caret at end (10,10) after typing, got (%d,%d)", start, end)
	}

	// 2. Also verify full conversationBody dock does not remount the editor when
	// composerRev/mentionRev/transcriptRev bump during typing.
	a2, draft2 := newAuditMobileApp("sess-typing-body", makeFilledAuditDetail("sess-typing-body", 2, false))
	bodyTester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a2.conversationBody(nil, a2.session(), a2.model.Details["sess-typing-body"], nil, draft2, false, firstSubmissionView{})
		})
	}, 390, 780)
	bodyTester.Advance(150 * time.Millisecond)
	if err := bodyTester.Focus("消息"); err != nil {
		t.Fatalf("focus body composer failed: %v", err)
	}
	bodyTester.Frame()
	for _, ch := range []string{"a", "b", "c", "1", "2", "3"} {
		bodyTester.Type(ch)
		draft2.Publish(a2.model, draft2.target.key)
		a2.bump(a2.signals().composerRev, a2.signals().mentionRev, a2.transcriptRev("sess-typing-body"))
		bodyTester.Frame()
		if !bodyTester.Focused("消息") {
			t.Fatalf("conversationBody composer lost focus after typing %q", ch)
		}
	}
	if got := draft2.Doc.Text().String(); got != "abc123" {
		t.Fatalf("expected body typed text %q, got %q", "abc123", got)
	}
}

// Regression: collapsed presence panels in the conversation dock must stay
// Hidden(true) so they do not add ~80pt of phantom flex gap between the queue
// panel and the composer surface.
func TestMobileConversationDockNoPhantomGapBetweenQueueAndComposer(t *testing.T) {
	sid := "sess-dock-gap"
	detail := makeFilledAuditDetail(sid, 2, true)
	detail.Queue = domain.QueueState{
		SessionID: sid,
		Revision:  1,
		Items: []domain.QueueItem{
			{ID: "q1", Input: domain.Submission{OperationID: "op-1", Text: "排队消息 1"}},
			{ID: "q2", Input: domain.Submission{OperationID: "op-2", Text: "排队消息 2"}},
		},
	}
	a, draft := newAuditMobileApp(sid, detail)

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.conversationBody(nil, a.session(), a.model.Details[sid], nil, draft, false, firstSubmissionView{})
		})
	}, 390, 780)
	tester.Advance(300 * time.Millisecond)

	queueBox, ok := tester.Find("待发队列 · 2 条")
	if !ok {
		t.Fatalf("missing queue header in dock")
	}
	composerBox := draft.sendScroll.composerBounds
	if composerBox.H <= 0 {
		t.Fatalf("expected non-empty composer bounds, got %+v", composerBox)
	}
	queueListBox, ok := tester.Find("待发消息列表")
	if !ok {
		t.Fatalf("missing queue items list in dock")
	}
	if queueBox.Y >= composerBox.Y {
		t.Fatalf("expected queue above composer, queue=%+v composer=%+v", queueBox, composerBox)
	}
	gap := composerBox.Y - (queueListBox.Y + queueListBox.H)
	if gap > float32(composerPanelGap)+4 || gap < 0 {
		t.Fatalf("unexpected gap %.1fpt between queue bottom (%.1f) and composer top (%.1f); want <= %.1fpt (composerPanelGap=%.1f)",
			gap, queueListBox.Y+queueListBox.H, composerBox.Y, float32(composerPanelGap)+4, float32(composerPanelGap))
	}
}

// Regression: keyboard safe-area inset updates must reactively move the
// composer bottom inset without remounting the editor.
func TestMobileComposerSafeAreaInsetUpdatesReactively(t *testing.T) {
	sid := "sess-safe-area"
	detail := makeFilledAuditDetail(sid, 1, false)
	a, draft := newAuditMobileApp(sid, detail)

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.conversationBody(nil, a.session(), a.model.Details[sid], nil, draft, false, firstSubmissionView{})
		})
	}, 390, 780)
	tester.Advance(150 * time.Millisecond)

	before := draft.sendScroll.composerBounds
	if before.H <= 0 {
		t.Fatalf("expected non-empty composer bounds before keyboard, got %+v", before)
	}

	tester.SetInsets(0, 0, 300, 0)
	tester.Advance(150 * time.Millisecond)
	after := draft.sendScroll.composerBounds
	if after.Y >= before.Y {
		t.Fatalf("expected composer to lift with keyboard bottom inset: before=%+v after=%+v", before, after)
	}
}
