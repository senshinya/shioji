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

func TestMobileComposerShadowFadesIntoBottomSafeArea(t *testing.T) {
	const sid = "sess-shadow"
	a, draft := newAuditMobileApp(sid, makeFilledAuditDetail(sid, 1, true))
	page := &mygo.Window{}
	a.preview = true
	a.chat = page
	a.windows = map[*mygo.Window]bool{page: true}
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(mobilePalette.canvas)).Children(func() {
			a.conversationBody(page, a.session(), a.model.Details[sid], nil, draft, false, firstSubmissionView{})
		})
	}, 402, 874)
	defer tester.Close()
	tester.SetInsets(62, 0, 34, 0)
	checkShadow := func() {
		t.Helper()
		tester.Advance(500 * time.Millisecond)
		if _, ok := tester.Find("消息"); !ok {
			t.Fatal("missing composer")
		}
		box := draft.sendScroll.composerBounds
		x, bottom := int(box.X+box.W/2), int(box.Y+box.H)
		if box.H <= 0 || bottom != 874-34 {
			t.Fatalf("unexpected composer bounds %+v", box)
		}
		frame := tester.Image()
		near := frame.RGBAAt(x, bottom+2)
		far := frame.RGBAAt(x, bottom+24)
		if near.R >= far.R {
			t.Errorf("expected shadow below composer to fade into canvas, near=%v far=%v", near, far)
		}
	}
	checkShadow()
	a.openConversationFind(page, a.session(), false)
	a.Sync()
	tester.Advance(500 * time.Millisecond)
	if _, ok := tester.Find("消息"); ok {
		t.Fatal("composer still visible during search")
	}
	a.closeConversationFind()
	a.bump(a.signals().findRev)
	checkShadow()
	tester.SetDark(true)
	checkShadow()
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

// Regression: with bottom safe area (home indicator = 34pt) and context/quota
// strip visible above the composer, the last transcript row must stay cleanly
// above the context strip without overlapping it, even after dirtyWindow updates.
func TestMobileTranscriptBottomClearsContextStripWithBottomSafeArea(t *testing.T) {
	sid := "sess-context-clearance"
	detail := makeFilledAuditDetail(sid, 12, false)
	used := int64(354_000)
	limit := int64(1_000_000)
	detail.Session.ContextUsage = &domain.ContextUsage{
		UsedTokens:  &used,
		LimitTokens: &limit,
	}
	a, draft := newAuditMobileApp(sid, detail)

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.conversationBody(nil, a.session(), a.model.Details[sid], nil, draft, false, firstSubmissionView{})
		})
	}, 390, 844)
	tester.SetInsets(100, 0, 34, 0)
	tester.Advance(350 * time.Millisecond)

	// Trigger a dirtyWindow refresh after extendUnderBottom() has already run
	// on the previous frame (as happens when context/quota updates or replies stream).
	a.bump(a.signals().composerRev, a.signals().detailRev, a.transcriptRev(sid))
	tester.Advance(100 * time.Millisecond)

	ctxBox, ok := tester.Find("上下文 35% · 354K / 1.0M")
	if !ok {
		t.Fatalf("missing context usage strip in dock (texts=%v)", tester.Texts())
	}
	lastReply, ok := tester.Find("历史回复 12：同一帧内仅允许一个几何主控推进列表位置，避免 Reveal 与 ScrollToEnd 叠加产生抖动。")
	if !ok {
		t.Fatalf("missing last reply in transcript")
	}
	lastBottom := lastReply.Y + lastReply.H
	t.Logf("with insets.Bottom=34: lastReply=%+v ctxBox=%+v composer=%+v", lastReply, ctxBox, draft.sendScroll.composerBounds)
	if lastBottom > ctxBox.Y-2 {
		t.Fatalf("last transcript row overlaps context strip: lastBottom=%.1f ctxTop=%.1f (overlap=%.1fpt)",
			lastBottom, ctxBox.Y, lastBottom-ctxBox.Y)
	}
}

// Regression: when the software keyboard pops up (safe-area bottom inset grows
// from 34pt to 336pt) while the transcript is following the end, the followed
// transcript content must rise together with the dock above the keyboard.
func TestMobileTranscriptFollowEndRisesWithKeyboardPopup(t *testing.T) {
	sid := "sess-kb-follow"
	detail := makeFilledAuditDetail(sid, 12, false)
	used := int64(354_000)
	limit := int64(1_000_000)
	detail.Session.ContextUsage = &domain.ContextUsage{
		UsedTokens:  &used,
		LimitTokens: &limit,
	}
	a, draft := newAuditMobileApp(sid, detail)

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.conversationBody(nil, a.session(), a.model.Details[sid], nil, draft, false, firstSubmissionView{})
		})
	}, 390, 844)
	tester.SetInsets(100, 0, 34, 0)
	tester.Advance(350 * time.Millisecond)

	const lastReplyText = "历史回复 12：同一帧内仅允许一个几何主控推进列表位置，避免 Reveal 与 ScrollToEnd 叠加产生抖动。"
	beforeFooter, ok := tester.Find(lastReplyText)
	if !ok {
		t.Fatalf("missing last reply before keyboard")
	}

	// Focus composer and raise keyboard (bottom inset 34 -> 336).
	if err := tester.Focus("消息"); err != nil {
		t.Fatalf("focus composer failed: %v", err)
	}
	tester.SetInsets(100, 0, 336, 0)
	tester.Advance(350 * time.Millisecond)

	// Trigger a dirtyWindow pass while keyboard is open (e.g. typing or streaming).
	tester.Type("a")
	tester.Advance(100 * time.Millisecond)

	ctxBox, ok := tester.Find("上下文 35% · 354K / 1.0M")
	if !ok {
		t.Fatalf("missing context strip with keyboard open (texts=%v)", tester.Texts())
	}
	afterFooter, ok := tester.Find(lastReplyText)
	if !ok {
		t.Fatalf("missing last reply with keyboard open")
	}
	t.Logf("keyboard open: before=%+v after=%+v ctxBox=%+v composer=%+v", beforeFooter, afterFooter, ctxBox, draft.sendScroll.composerBounds)
	if afterFooter.Y >= beforeFooter.Y-250 {
		t.Fatalf("followed transcript did not rise with keyboard: beforeY=%.1f afterY=%.1f", beforeFooter.Y, afterFooter.Y)
	}
	// Dismiss keyboard (336 -> 34) and verify transcript settles cleanly back
	// above the context strip without overlapping it.
	tester.SetInsets(100, 0, 34, 0)
	tester.Advance(350 * time.Millisecond)
	restoredCtx, ok := tester.Find("上下文 35% · 354K / 1.0M")
	if !ok {
		t.Fatalf("missing context strip after keyboard dismiss")
	}
	restoredReply, ok := tester.Find(lastReplyText)
	if !ok {
		t.Fatalf("missing last reply after keyboard dismiss")
	}
	if restoredReply.Y+restoredReply.H > restoredCtx.Y-2 {
		t.Fatalf("after keyboard dismiss, transcript overlaps context strip: bottom=%.1f ctxTop=%.1f",
			restoredReply.Y+restoredReply.H, restoredCtx.Y)
	}
}

// Regression: during an active running turn with context strip visible and
// bottom safe area active, the live status/tool row must not overlap the
// context usage strip.
func TestMobileActiveTurnLiveRowClearsContextStripWithBottomSafeArea(t *testing.T) {
	sid := "sess-active-context"
	detail := makeFilledAuditDetail(sid, 12, true)
	used := int64(393_000)
	limit := int64(1_000_000)
	detail.Session.ContextUsage = &domain.ContextUsage{
		UsedTokens:  &used,
		LimitTokens: &limit,
	}
	a, draft := newAuditMobileApp(sid, detail)

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.conversationBody(nil, a.session(), a.model.Details[sid], nil, draft, false, firstSubmissionView{})
		})
	}, 390, 844)
	tester.SetInsets(100, 0, 34, 0)
	tester.Advance(350 * time.Millisecond)

	// Simulate streaming update (dirtyWindow without root re-arrange).
	d := a.model.Details[sid]
	d.Items[len(d.Items)-1].Text += " 新增流式正文内容。"
	a.model.Details[sid] = d
	a.bump(a.signals().detailRev, a.transcriptRev(sid))
	tester.Advance(200 * time.Millisecond)

	ctxBox, ok := tester.Find("上下文 39% · 393K / 1.0M")
	if !ok {
		t.Fatalf("missing context usage strip (texts=%v)", tester.Texts())
	}
	runningBox, ok := tester.Find("正在回复")
	if !ok {
		t.Fatalf("missing live running footer row (texts=%v)", tester.Texts())
	}
	t.Logf("active turn: runningBox=%+v ctxBox=%+v composer=%+v", runningBox, ctxBox, draft.sendScroll.composerBounds)
	if runningBox.Y+runningBox.H > ctxBox.Y-2 {
		t.Fatalf("active turn live row overlaps context strip: runningBottom=%.1f ctxTop=%.1f (overlap=%.1fpt)",
			runningBox.Y+runningBox.H, ctxBox.Y, runningBox.Y+runningBox.H-ctxBox.Y)
	}
}

// UIKit can start reporting keyboard frames several refreshes after focus.
// Handing over to the keyboard must never rewind the visible composer.
func TestMobileComposerKeyboardTakesOverWithoutReversing(t *testing.T) {
	for _, active := range []bool{false, true} {
		sid := "handoff"
		a, draft := newAuditMobileApp(sid, makeFilledAuditDetail(sid, 12, active))
		var outside ui.Element
		tester := ui.NewTester(func() {
			outside = ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				a.conversationBody(nil, a.session(), a.model.Details[sid], nil, draft, false, firstSubmissionView{})
			})
		}, 390, 844)
		tester.SetInsets(100, 0, 34, 0)
		tester.Advance(350 * time.Millisecond)
		compact := draft.sendScroll.composerBounds
		rev := a.signals().composerRev.Peek()
		if err := tester.Focus("消息"); err != nil {
			t.Fatal(err)
		}
		tester.Advance(320 * time.Millisecond)
		if a.signals().composerRev.Peek() != rev {
			t.Error("focus invalidated unrelated draft and action controls")
		}
		last := draft.sendScroll.composerBounds
		if last != compact {
			t.Errorf("focus moved the empty composer before the keyboard: %+v -> %+v", compact, last)
		}
		a.keyboardMotion = mobileKeyboardMotion{Bottom: 34, Peak: 336, Moving: true, Morphing: true}
		a.bump(a.signals().keyboardRev)
		for _, cover := range []float32{34, 40, 60, 112, 191, 256, 306, 327, 336} {
			tester.SetInsets(100, 0, cover, 0)
			next := draft.sendScroll.composerBounds
			if next.H < last.H-0.5 || next.Y > last.Y+0.5 {
				t.Errorf("active=%v cover=%g: composer reversed from %+v to %+v", active, cover, last, next)
			}
			last = next
		}
		if last.H < compact.H+50 || !tester.Focused("消息") {
			t.Errorf("active=%v: missing focused expansion: %+v -> %+v", active, compact, last)
		}

		a.keyboardMotion.Moving = false
		a.bump(a.signals().keyboardRev)
		tester.Advance(150 * time.Millisecond)
		outside.Focus(ui.FocusOptions{PreventScroll: true})
		tester.Advance(50 * time.Millisecond)
		if next := draft.sendScroll.composerBounds; next != last {
			t.Errorf("blur moved the empty composer before keyboard dismissal: %+v -> %+v", last, next)
		}
		a.keyboardMotion.Moving = true
		a.bump(a.signals().keyboardRev)
		for _, cover := range []float32{336, 330, 275, 186, 97, 56, 37, 34} {
			tester.SetInsets(100, 0, cover, 0)
			next := draft.sendScroll.composerBounds
			if next.H > last.H+0.5 || next.Y < last.Y-0.5 {
				t.Errorf("active=%v cover=%g: dismissal reversed from %+v to %+v", active, cover, last, next)
			}
			last = next
		}
		if last != compact || tester.Focused("消息") {
			t.Errorf("active=%v: dismissal did not restore compact composer: %+v -> %+v", active, compact, last)
		}
	}
}

func TestMobileComposerFocusWithoutSoftwareKeyboard(t *testing.T) {
	const sid = "hardware-keyboard"
	a, draft := newAuditMobileApp(sid, makeFilledAuditDetail(sid, 1, false))
	var c *ui.Context
	tester := ui.NewTester(func() {
		c = ui.Current()
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.drawComposer(nil, a.session(), draft, false, false)
		})
	}, 390, 844)
	tester.SetInsets(100, 0, 34, 0)
	tester.Advance(time.Second)
	compact := draft.sendScroll.composerBounds.H
	if err := tester.Focus("消息"); err != nil {
		t.Fatal(err)
	}
	// A hardware keyboard may show only its shortcut bar. Its final
	// notification must not snap the composer to the expanded endpoint.
	a.keyboardMotion = mobileKeyboardMotion{Bottom: 34, Peak: 75, Moving: true, Morphing: true}
	a.bump(a.signals().keyboardRev)
	tester.SetInsets(100, 0, 75, 0)
	c.After(time.Millisecond, func() {
		a.keyboardMotion.Moving = false
		a.bump(a.signals().keyboardRev)
	})
	tester.Advance(16 * time.Millisecond)
	if got := draft.sendScroll.composerBounds.H; got >= compact+50 {
		t.Errorf("shortcut bar snapped the composer open: %.1f -> %.1f", compact, got)
	}
	tester.Advance(time.Second)
	if got := draft.sendScroll.composerBounds.H; got < compact+50 || !tester.Focused("消息") {
		t.Fatalf("hardware keyboard focus did not expand the composer: %.1f -> %.1f", compact, got)
	}
}

func TestMobileComposerHidesWithKeyboardWhileEditorStillFocused(t *testing.T) {
	const sid = "hide-keyboard"
	a, draft := newAuditMobileApp(sid, makeFilledAuditDetail(sid, 1, false))
	var c *ui.Context
	tester := ui.NewTester(func() {
		c = ui.Current()
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.drawComposer(nil, a.session(), draft, false, false)
		})
	}, 1024, 768)
	tester.SetInsets(40, 0, 20, 0)
	tester.Advance(time.Second)
	compact := draft.sendScroll.composerBounds.H
	if err := tester.Focus("消息"); err != nil {
		t.Fatal(err)
	}
	tester.SetInsets(40, 0, 498, 0)
	tester.Advance(time.Second)
	if draft.sendScroll.composerBounds.H < compact+50 {
		t.Fatal("composer did not expand")
	}

	// The iPad hide key can leave the editor focused with a shortcut
	// bar still visible after the full keyboard has gone.
	a.keyboardMotion = mobileKeyboardMotion{Bottom: 20, Peak: 498, Moving: true, Morphing: true}
	a.bump(a.signals().keyboardRev)
	for _, cover := range []float32{498, 300, 130, 68.5} {
		tester.SetInsets(40, 0, cover, 0)
	}
	last := draft.sendScroll.composerBounds.H
	c.After(time.Millisecond, func() {
		a.keyboardMotion.Moving = false
		a.bump(a.signals().keyboardRev)
	})
	for range 20 {
		tester.Advance(8 * time.Millisecond)
		next := draft.sendScroll.composerBounds.H
		if next > last+0.5 {
			t.Fatalf("keyboard dismissal reopened the composer: %.1f -> %.1f", last, next)
		}
		last = next
	}
	if last != compact || tester.Focused("消息") {
		t.Fatalf("composer did not settle at %.1f after hiding: %.1f", compact, last)
	}
}
