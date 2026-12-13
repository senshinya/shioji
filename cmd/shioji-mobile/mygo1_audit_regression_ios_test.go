package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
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

func TestMobileNewConversationFirstSubmissionDoesNotFreeze(t *testing.T) {
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	a.preview = true
	a.previewConversationMotion = "motion-steer-held"
	a.model.Connected = true
	a.model.ConnectionEpoch = "epoch-1"
	a.model.Snapshot.DeviceID = "dev-1"
	a.model.Snapshot.Workspaces = []domain.Workspace{
		{ID: "ws-1", DeviceID: "dev-1", Name: "Workspace A"},
		{ID: "ws-2", DeviceID: "dev-1", Name: "Workspace B"},
	}
	a.model.WorkspaceID = "ws-1"
	a.model.Readiness = domain.Readiness{
		HarnessID: "codex",
		State:     domain.RuntimeReady,
		Models:    []domain.Model{{ID: "gpt-5.4", Name: "GPT-5.4"}},
		Harnesses: []domain.HarnessInfo{{
			ID: "codex", Name: "Codex", State: domain.RuntimeReady,
			Models: []domain.Model{{ID: "gpt-5.4", Name: "GPT-5.4"}},
		}},
	}
	a.model.Configs[a.model.DraftKey()] = domain.RunConfig{Model: "gpt-5.4"}
	a.model.Drafts[a.model.DraftKey()] = "核对新会话的准备状态"

	page := &mygo.Window{}
	a.windows = map[*mygo.Window]bool{page: true}
	a.draftPage = page
	a.draftOwner = a
	a.Sync()

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.newConversationView(false)
		})
	}, 390, 844)
	tester.Advance(100 * time.Millisecond)

	if err := tester.Click("发送"); err != nil {
		t.Fatalf("click send failed: %v", err)
	}
	tester.Advance(500 * time.Millisecond)
	if !a.firstSubmissionVisible(page) {
		btn, _ := tester.AccessByRole(ui.RoleButton, "发送")
		t.Fatalf("expected firstSubmissionVisible(page) == true; key=%q hasDraft=%v ready=%+v btn=%+v err=%q newSend=%+v", a.model.DraftKey(), a.model.HasDraftContent(a.model.DraftKey()), a.model.RunReadiness(), btn, a.model.Error, a.newSessionSend)
	}
	if !tester.HasText("核对新会话的准备状态") {
		t.Fatalf("expected provisional first submission text in transcript")
	}
}

func TestMobileNewConversationWorkspaceSelectionUpdatesEchoSameAndCrossDevice(t *testing.T) {
	root := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	root.preview = true
	root.endpoint = mobileclient.Endpoint{DeviceID: "dev-1"}
	root.focusedDeviceID = "dev-1"
	root.model.Connected = true
	root.model.ConnectionEpoch = "epoch-1"
	root.model.Snapshot.DeviceID = "dev-1"
	root.model.Snapshot.Workspaces = []domain.Workspace{
		{ID: "ws-1", DeviceID: "dev-1", Name: "Workspace A"},
		{ID: "ws-2", DeviceID: "dev-1", Name: "Workspace B"},
	}
	root.model.WorkspaceID = "ws-1"

	dev2 := &mobileApp{mobileShared: root.mobileShared, owner: root, model: app.NewModel()}
	dev2.endpoint = mobileclient.Endpoint{DeviceID: "dev-2"}
	dev2.model.Connected = true
	dev2.model.ConnectionEpoch = "epoch-2"
	dev2.model.Snapshot.DeviceID = "dev-2"
	dev2.model.Snapshot.Workspaces = []domain.Workspace{
		{ID: "ws-3", DeviceID: "dev-2", Name: "Workspace C"},
		{ID: "ws-4", DeviceID: "dev-2", Name: "Workspace D"},
	}
	dev2.model.WorkspaceID = "ws-3"

	root.savedDevices = savedMobileDevices{
		Devices: []savedMobileDevice{
			{Endpoint: root.endpoint, Name: "Mac A"},
			{Endpoint: dev2.endpoint, Name: "Mac B"},
		},
	}
	root.poolDevices = map[string]*mobileApp{
		"dev-1": root,
		"dev-2": dev2,
	}
	root.sessionCatalogs = map[string]mobileclient.DeviceCatalog{
		"dev-1": {Name: "Mac A", Snapshot: root.model.Snapshot},
		"dev-2": {Name: "Mac B", Snapshot: dev2.model.Snapshot},
	}

	page := &mygo.Window{}
	root.windows = map[*mygo.Window]bool{page: true}
	root.draftPage = page
	root.draftOwner = root
	root.Sync()

	tester := ui.NewTester(func() {
		sig := root.signals()
		ui.DynamicOn(func() *mobileApp {
			sig.detailRev.Get()
			if root.draftOwner != nil {
				return root.draftOwner
			}
			return root.focusDevice()
		}, func(owner *mobileApp) {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				owner.newConversationView(false)
			})
		})
	}, 390, 844)
	tester.Advance(100 * time.Millisecond)

	// 1. Same-device workspace switch: Workspace A -> Workspace B.
	if err := tester.Click("选择工作区，Workspace A"); err != nil {
		t.Fatalf("open workspace menu (A) failed: %v", err)
	}
	if err := tester.ChooseMenuItem("Workspace B · Mac A"); err != nil {
		t.Fatalf("choose Workspace B failed: %v (menu=%v)", err, tester.Menu())
	}
	tester.Advance(100 * time.Millisecond)
	if root.model.WorkspaceID != "ws-2" {
		t.Fatalf("expected root.model.WorkspaceID == ws-2, got %q", root.model.WorkspaceID)
	}
	if _, ok := tester.Find("选择工作区，Workspace B"); !ok {
		t.Fatalf("expected UI echo to update to Workspace B")
	}

	// 2. Cross-device workspace switch while focusDevice stays on dev-1: Workspace B -> Workspace C (Mac B).
	if err := tester.Click("选择工作区，Workspace B"); err != nil {
		t.Fatalf("open workspace menu (B) failed: %v", err)
	}
	if err := tester.ChooseMenuItem("Workspace C · Mac B"); err != nil {
		t.Fatalf("choose Workspace C failed: %v (menu=%v)", err, tester.Menu())
	}
	tester.Advance(100 * time.Millisecond)
	if root.draftOwner != dev2 {
		t.Fatalf("expected draftOwner == dev2 after cross-device switch")
	}
	if dev2.model.WorkspaceID != "ws-3" {
		t.Fatalf("expected dev2.model.WorkspaceID == ws-3, got %q", dev2.model.WorkspaceID)
	}
	if _, ok := tester.Find("选择工作区，Workspace C"); !ok {
		t.Fatalf("expected UI echo to update to Workspace C on Mac B")
	}

	// 3. Subsequent same-device switch on non-focused draftOwner (dev-2): Workspace C -> Workspace D.
	if err := tester.Click("选择工作区，Workspace C"); err != nil {
		t.Fatalf("open workspace menu (C) failed: %v", err)
	}
	if err := tester.ChooseMenuItem("Workspace D · Mac B"); err != nil {
		t.Fatalf("choose Workspace D failed: %v (menu=%v)", err, tester.Menu())
	}
	tester.Advance(100 * time.Millisecond)
	if dev2.model.WorkspaceID != "ws-4" {
		t.Fatalf("expected dev2.model.WorkspaceID == ws-4, got %q", dev2.model.WorkspaceID)
	}
	if _, ok := tester.Find("选择工作区，Workspace D"); !ok {
		t.Fatalf("expected UI echo to update to Workspace D on Mac B")
	}
}
