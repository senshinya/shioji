package ui

import (
	"testing"
	"time"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/tailnet"

	n "github.com/egoist/mygo/ui"
)

func TestDesktopConversationFindTypingKeepsFocus(t *testing.T) {
	m := mygo1BudgetModel(2)
	d := m.Details["s"]
	d.Items[0].Text = "find needle alpha"
	d.Items[1].Text = "reply needle beta"
	m.Details["s"] = d

	v := New(m, nil, "")
	tt := n.NewTester(v.View, 1280, 820)
	t.Cleanup(tt.Close)
	v.Sync()
	tt.Advance(200 * time.Millisecond)

	v.openConversationFind()
	v.Sync()
	tt.Advance(200 * time.Millisecond)

	if !tt.Focused("在会话中查找") {
		if err := tt.Focus("在会话中查找"); err != nil {
			t.Fatalf("focus find input failed: %v", err)
		}
		tt.Frame()
	}

	for _, ch := range []string{"n", "e", "e", "d", "l", "e"} {
		tt.Type(ch)
		tt.Frame()
		if !tt.Focused("在会话中查找") {
			t.Fatalf("desktop conversation find lost focus after typing %q", ch)
		}
	}
	if got := v.findState().query; got != "needle" {
		t.Fatalf("expected desktop find query %q, got %q", "needle", got)
	}
	if !tt.HasText("1/2") {
		t.Fatalf("expected reactive match count 1/2 to update without remounting input")
	}
}

func TestDesktopSideChatTypingSurvivesReplyBump(t *testing.T) {
	m := mygo1BudgetModel(2)
	v := New(m, nil, "")
	if v.sideChats == nil {
		v.sideChats = map[string]*sideChatDrawerState{}
	}
	st := &sideChatDrawerState{Open: true, Collapsed: false, FocusInput: true}
	v.sideChats["s"] = st

	tt := n.NewTester(v.View, 1280, 820)
	t.Cleanup(tt.Close)
	v.Sync()
	tt.Advance(250 * time.Millisecond)

	if err := tt.Focus("临时旁聊输入框"); err != nil {
		t.Fatalf("focus side-chat input failed: %v", err)
	}
	tt.Frame()
	tt.Type("hello")
	// Simulate an incoming answer bumping sideChatRev while typing.
	st.Entries = append(st.Entries, sideChatEntry{ID: "e1", Question: "q", Answer: "answered"})
	v.bump(v.signals().sideChatRev)
	tt.Frame()
	if !tt.Focused("临时旁聊输入框") {
		t.Fatalf("desktop side-chat input lost focus when sideChatRev bumped")
	}
	tt.Type(" world")
	tt.Frame()
	if st.Draft != "hello world" {
		t.Fatalf("expected side-chat draft %q, got %q", "hello world", st.Draft)
	}
}

func TestDesktopDisclosureOpenSigPreservesSubscriber(t *testing.T) {
	m := mygo1BudgetModel(1)
	v := New(m, nil, "")
	sig1 := v.disclosureOpenSig("tool:1", false)
	v.setDisclosureOpen("tool:1", true)
	if !sig1.Peek() {
		t.Fatalf("expected setDisclosureOpen to update the subscribed signal in place")
	}
	sig2 := v.disclosureOpenSig("tool:1", true)
	if sig1 != sig2 {
		t.Fatalf("disclosureOpenSig replaced matching signal pointer unnecessarily")
	}
}

func TestDesktopHashSidebarDetectsCollapseFalseAndPendingRequests(t *testing.T) {
	m := mygo1BudgetModel(2)
	v := New(m, nil, "")

	v.collapsedWorkspaces["w"] = true
	h1 := v.hashSidebar()
	// Setting an existing key to false keeps len(v.collapsedWorkspaces) identical,
	// so hashSidebar must inspect actual true keys.
	v.collapsedWorkspaces["w"] = false
	h2 := v.hashSidebar()
	if h1 == h2 {
		t.Fatalf("hashSidebar did not change when collapsedWorkspaces[w] flipped true -> false")
	}

	m.Snapshot.PendingRequests = []domain.PendingRequest{{
		ID:        "req-1",
		SessionID: "s",
		State:     domain.RequestPending,
	}}
	h3 := v.hashSidebar()
	if h2 == h3 {
		t.Fatalf("hashSidebar did not change when PendingRequests was added")
	}
}

func TestDesktopHashDevicesAndTailnetDetectRTTUpdates(t *testing.T) {
	m := mygo1BudgetModel(1)
	v := New(m, nil, "")
	now := time.Now()
	m.DeviceStates["dev-1"] = &app.DeviceState{
		Connected: true,
		Timing:    &app.DeviceTiming{Milliseconds: 12, ObservedAt: now},
		Paths:     []app.DevicePathStatus{{ID: "p1", Timing: &app.DeviceTiming{Milliseconds: 12, ObservedAt: now}}},
	}
	u := &agentSignInUI{device: "dev-1", status: domain.SignInStatus{ID: "si-1", Phase: domain.SignInWaiting}}
	if v.agentSignIns == nil {
		v.agentSignIns = map[string]*agentSignInUI{}
	}
	v.agentSignIns["dev-1:codex"] = u

	h1 := v.hashDevices()
	// Typing manualCode must NOT bump devicesRev (would remount manual auth input).
	u.manualCode = "secret-code"
	if h2 := v.hashDevices(); h1 != h2 {
		t.Fatalf("hashDevices changed on manualCode keystroke, risking focus loss")
	}
	// Updating RTT timing MUST change hashDevices.
	m.DeviceStates["dev-1"].Paths[0].Timing = &app.DeviceTiming{Milliseconds: 48, ObservedAt: now.Add(time.Second)}
	if h3 := v.hashDevices(); h3 == h1 {
		t.Fatalf("hashDevices did not change when device path RTT updated")
	}

	m.Tailnet.Peers = []tailnet.Peer{{
		ID:          "peer-1",
		Name:        "mac",
		Online:      true,
		Measurement: &tailnet.Measurement{Path: "direct", Milliseconds: 15, ObservedAt: now},
	}}
	t1 := v.hashTailnet()
	m.Tailnet.Peers[0].Measurement = &tailnet.Measurement{Path: "derp", Region: "tok", RegionName: "Tokyo", Milliseconds: 52, ObservedAt: now.Add(time.Second)}
	if t2 := v.hashTailnet(); t1 == t2 {
		t.Fatalf("hashTailnet did not change when peer RTT/path updated")
	}
}

func TestDesktopDraftQuoteTrayReactive(t *testing.T) {
	m := mygo1BudgetModel(1)
	v := New(m, nil, "")
	tt := n.NewTester(v.View, 1280, 820)
	t.Cleanup(tt.Close)
	v.Sync()
	tt.Advance(200 * time.Millisecond)

	if tt.HasText("引用回复片段") {
		t.Fatalf("did not expect quote tray before any quote attachment exists")
	}
	key := m.DraftKey()
	v.rememberQuoteExcerpt("q-1", "quoted excerpt text")
	m.Attachments[key] = append(m.Attachments[key], app.DraftAttachment{
		Ready: true,
		Attachment: domain.Attachment{
			ID:         "q-1",
			Kind:       domain.QuotedExcerptResource,
			Name:       "quote.txt",
			SourcePath: "item:a1",
		},
	})
	v.Sync()
	tt.Advance(250 * time.Millisecond)

	if !tt.HasText("引用回复片段") {
		t.Fatalf("expected draftQuoteTrayReactive to display newly added quote attachment without remounting composer")
	}
}
