package main

import (
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func TestMobileReconnectUsesConnectionStatusForCachedContent(t *testing.T) {
	for _, tc := range []struct {
		name, hidden, shown string
		phase               app.ConnectionPhase
	}{
		{name: "compaction", hidden: "压缩状态待确认", shown: "上下文压缩", phase: app.ConnectionReconnecting},
		{name: "continuation", hidden: "当前离线，连接设备后可继续原会话", shown: "上次回复未完成", phase: app.ConnectionReconnecting},
		{name: "empty history", hidden: "无法读取会话历史", phase: app.ConnectionReconnecting},
		{name: "history sync", hidden: "会话历史同步失败", phase: app.ConnectionSyncing},
		{name: "pending receipt", shown: "消息是否送达仍待确认", phase: app.ConnectionReconnecting},
		{name: "session loading", hidden: "暂时连不上所属设备", phase: app.ConnectionUnavailable},
		{name: "branch sync", hidden: "无法读取分支", phase: app.ConnectionSyncing},
		{name: "hooks", hidden: "设备未连接，显示上次结果", phase: app.ConnectionReconnecting},
		{name: "skills", hidden: "设备未连接，显示上次结果", phase: app.ConnectionReconnecting},
		{name: "MCP", hidden: "设备未连接", phase: app.ConnectionReconnecting},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session := domain.Session{ID: "s", WorkspaceID: "w", ThreadID: "thread", Status: domain.ExecutionRunning}
			if tc.name == "continuation" {
				session.Status = domain.ExecutionAbandoned
				session.Recovery = &domain.SessionRecovery{CanContinue: true}
			}
			detail := domain.SessionDetail{
				Session: session, HistoryLoaded: true, History: &domain.HistoryWindow{First: 1, Last: 2},
				Turns: []domain.Turn{{ID: "turn", Status: session.Status}},
				Items: []domain.Item{
					{ID: "input", Kind: "user", TurnID: "turn", Text: "Original message", Final: true},
					{ID: "reply", Kind: "assistant", TurnID: "turn", Text: "Cached reply"},
				},
			}
			switch tc.name {
			case "compaction":
				detail.Items[1] = domain.Item{ID: "compact", Kind: "activity", Presentation: "compaction", TurnID: "turn", Name: "正在压缩上下文"}
			case "empty history":
				detail = domain.SessionDetail{Session: session}
			case "history sync":
				detail.History.Invalidated = true
			}
			a := newAlignmentTestApp(session, detail)
			m := a.model
			m.WorkerMinor = 40
			m.WorkspaceID = session.WorkspaceID
			m.Snapshot.Workspaces = []domain.Workspace{{ID: session.WorkspaceID, DeviceID: m.Snapshot.DeviceID, Name: "Workspace"}}
			a.controller = app.NewController(t.TempDir())
			a.endpoint = mobileclient.Endpoint{DeviceID: m.Snapshot.DeviceID, Address: "100.64.0.1:22", TailnetPeerID: "fixture"}
			a.tailnetStatus.State = "Starting"
			m.Connected, m.ConnectionPhase, m.ConnectionEpoch = tc.phase == app.ConnectionSyncing, tc.phase, ""
			if tc.name == "empty history" || tc.name == "history sync" {
				m.HistoryReads[session.ID] = &app.HistoryRead{Error: "connection reset"}
			}
			if tc.name == "pending receipt" {
				m.Pending = map[string]domain.Submission{"op": {OperationID: "op", WorkspaceID: session.WorkspaceID, SessionID: session.ID}}
				m.PendingDevices = map[string]string{"op": m.ConnectionID()}
				m.UncertainSubmissions = map[string]bool{"op": true}
			}
			if tc.name == "branch sync" {
				m.SessionID = ""
				a.gitLoads = map[string]*mobileGitLoadState{"workspace:w": {problem: tc.hidden, showProblem: true}}
			}
			editor := &mobileDraftEditor{model: m, target: a.draftTarget(), Doc: richtext.NewDocument(richtext.NewText(""))}
			tester := ui.NewTester(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					switch tc.name {
					case "branch sync":
						a.newConversationView(false)
					case "hooks":
						(&mobileHooks{receipts: &mobileHookReceipts{}}).feedback(a, nil, domain.HarnessInfo{})
					case "skills":
						(&mobileManagedSkills{requests: &mobileSkillRequests{}}).notice(a)
					case "MCP":
						(&mobileWorkspaceTools{request: &mobileRequest{}}).feedback(a)
					default:
						a.connectionNotice(nil)
						switch tc.name {
						case "session loading":
							host := ui.Column().Key("body")
							caption, problem, retry := a.disconnectedSessionLoadingState(host)
							host.Children(func() {
								mobileSessionLoading(caption, problem, false, retry)
							})
						default:
							a.conversationBody(nil, session, detail, nil, editor, false, firstSubmissionView{})
							a.historyRefreshNotice(session, detail, true)
						}
					}
				})
			}, 390, 760)
			tester.Advance(backgroundCatalogGrace + time.Second)
			if texts := tester.Texts(); (tc.hidden != "" && slices.Contains(texts, tc.hidden)) ||
				(tc.shown != "" && !slices.Contains(texts, tc.shown)) {
				t.Fatalf("expected %q and suppression of %q during recovery, got %v", tc.shown, tc.hidden, texts)
			}
		})
	}
}

func TestMobileConnectionRecoveryEndsWithActionableStatus(t *testing.T) {
	a := newAlignmentTestApp(domain.Session{}, domain.SessionDetail{})
	a.endpoint = mobileclient.Endpoint{DeviceID: a.model.Snapshot.DeviceID, Address: "100.64.0.1:22", TailnetPeerID: "fixture"}
	a.controller = app.NewController(t.TempDir())
	var now time.Time
	tester := ui.NewTester(func() {
		c := ui.Current()
		now = c.Now()
		a.connectionNotice(nil)
	}, 390, 200)
	a.connectionRecoveryUntil = now.Add(sessionCatalogTimeout)
	m := a.model
	m.Connected, m.ConnectionPhase, m.ConnectionEpoch = false, app.ConnectionUnavailable, ""
	m.ConnectionError = "dial tcp: timeout"
	a.Sync()

	tester.Frame()
	tester.Advance(2 * time.Second)
	if !tester.HasText("正在重连") || tester.HasText("连接不可用") {
		t.Fatalf("one failed dial interrupted the recovery notice: %v", tester.Texts())
	}
	tester.Advance(sessionCatalogTimeout)
	if !tester.HasText("连接不可用") || !tester.HasText("重连") {
		t.Fatalf("connection failure should be actionable after recovery times out: %v", tester.Texts())
	}

	a.tailnetStatus.State = "Starting"
	a.Sync()
	tester.Frame()
	tester.Advance(2 * time.Second)
	if !tester.HasText("正在连接 Tailnet") || tester.HasText("连接不可用") {
		t.Fatalf("the embedded node is still starting: %v", tester.Texts())
	}
	a.tailnetStatus.State = "Stopped"
	a.Sync()
	tester.Frame()
	if !tester.HasText("网络已暂停") {
		t.Fatalf("Tailnet pause should be actionable immediately: %v", tester.Texts())
	}

	m.ConnectionPhase = app.ConnectionWorkerUnavailable
	a.Sync()
	tester.Frame()
	if !tester.HasText("服务未就绪") || !tester.HasText("检查服务") {
		t.Fatalf("worker availability should be reported explicitly: %v", tester.Texts())
	}
}

func TestMobileTailnetOfflineAndPeerOfflineStayRecoveringDuringResumeWindow(t *testing.T) {
	started := time.Now().Add(-3 * time.Second)
	session := domain.Session{ID: "s", WorkspaceID: "w", ThreadID: "thread", Status: domain.ExecutionRunning}
	detail := domain.SessionDetail{
		Session:       session,
		HistoryLoaded: true,
		History:       &domain.HistoryWindow{First: 1, Last: 2},
		Turns:         []domain.Turn{{ID: "turn", Order: 1, Status: domain.ExecutionRunning, StartedAt: &started}},
		Items: []domain.Item{
			{ID: "input", Kind: "user", TurnID: "turn", Order: 1, Text: "Original message", Final: true},
			{ID: "reply", Kind: "assistant", TurnID: "turn", Order: 2, Text: "Cached reply"},
		},
	}
	a := newAlignmentTestApp(session, detail)
	a.endpoint = mobileclient.Endpoint{DeviceID: a.model.Snapshot.DeviceID, Address: "100.64.0.1:22", TailnetPeerID: "fixture"}
	a.savedDevices.Devices = []savedMobileDevice{{Slot: "dev", Endpoint: a.endpoint}}
	a.controller = app.NewController(t.TempDir())
	var now time.Time
	tester := ui.NewTester(func() {
		c := ui.Current()
		now = c.Now()
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			// TODO(mygo 1.0): connectionNotice no longer takes a context: give the key to the element it makes with .Key
			a.connectionNotice(nil)
			// TODO(mygo 1.0): disconnectedReplyProgress no longer takes a context: give the key to the element it makes with .Key
			a.disconnectedReplyProgress()
		})
	}, 390, 240)
	m := a.model
	m.Connected, m.ConnectionPhase, m.ConnectionEpoch = false, app.ConnectionReconnecting, ""

	// Transient Tailnet "Offline" during foreground recovery stays recovering until the window expires.
	a.tailnetStatus.State = "Offline"
	a.connectionRecoveryUntil = now.Add(sessionCatalogTimeout)
	a.Sync()
	tester.Frame()
	tester.Advance(2 * time.Second)
	if !tester.HasText("正在连接 Tailnet") || tester.HasText("网络离线") || tester.HasText("暂时无法查看回复进度") {
		t.Fatalf("transient Tailnet Offline should stay in recovery during resume window: %v", tester.Texts())
	}

	// Stale peer offline right after Tailnet enters Running also stays recovering inside the window.
	a.tailnetStatus.State = "Running"
	a.tailnetStatus.Peers = nil
	a.Sync()
	tester.Frame()
	tester.Advance(time.Second)
	if tester.HasText("连接不可用") || tester.HasText("暂时无法查看回复进度") {
		t.Fatalf("stale peer offline should stay recovering during resume window: %v", tester.Texts())
	}

	// Explicit user-paused Tailnet remains actionable immediately even inside the recovery window.
	a.tailnetStatus.State = "Stopped"
	a.Sync()
	tester.Frame()
	if !tester.HasText("网络已暂停") || !tester.HasText("暂时无法查看回复进度") {
		t.Fatalf("explicitly paused Tailnet should remain immediately actionable: %v", tester.Texts())
	}

	// Once the recovery window expires, transient Offline surfaces as actionable.
	a.tailnetStatus.State = "Offline"
	a.Sync()
	tester.Advance(sessionCatalogTimeout)
	if !tester.HasText("网络离线") || !tester.HasText("暂时无法查看回复进度") {
		t.Fatalf("Tailnet Offline should become actionable after recovery window expires: %v", tester.Texts())
	}
}

func TestMobileResumeRetiresStaleOfflineProgressBeforeControllerUpdate(t *testing.T) {
	for _, tc := range []struct {
		name    string
		away    time.Duration
		tailnet bool
	}{
		{"direct", time.Minute, false},
		{"tailnet", time.Minute, true},
		{"brief direct", time.Second, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := newTestPoolApp(t)
			dev := attachTestPoolDevice(root, "dev", "Studio", false)
			root.focusedDeviceID = dev.endpoint.DeviceID
			if tc.tailnet {
				dev.endpoint.TailnetPeerID = "peer"
				root.savedDevices.Devices[0].Endpoint = dev.endpoint
				root.tailnetStatus.State = "Offline"
			}
			dev.controller = app.NewController(t.TempDir())
			m := dev.model
			session := domain.Session{ID: "s", ThreadID: "thread", Status: domain.ExecutionRunning}
			m.SessionID = session.ID
			m.Snapshot.Sessions = []domain.Session{session}
			m.Details[session.ID] = domain.SessionDetail{
				Session: session, HistoryLoaded: true,
				Turns: []domain.Turn{{ID: "turn", Status: domain.ExecutionRunning}},
				Items: []domain.Item{{ID: "reply", TurnID: "turn", Kind: "assistant", Text: "Cached reply"}},
			}
			m.ConnectionPhase = app.ConnectionUnavailable
			tester := ui.NewTester(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					dev.connectionNotice(nil)
					dev.renderTranscript(nil, session, m.Details[session.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
				})
			}, 390, 640)
			defer tester.Close()
			root.Sync()
			tester.Frame()
			const offline = "暂时无法查看回复进度"
			if !tester.HasText(offline) {
				t.Fatalf("missing initial offline footer: %v", tester.Texts())
			}
			// No controller updates between the last background frame and the
			// first foreground frame. Only the recovery deadline changes.
			root.backgroundedAt = tester.Now().Add(-tc.away)
			root.handleForegroundResume(tester.Now())
			tester.Frame()
			if tester.HasText(offline) || tester.HasText("连接不可用") || tester.HasText("网络离线") {
				t.Fatalf("stale failure on first foreground frame: %v", tester.Texts())
			}
			tester.Advance(backgroundCatalogGrace + time.Second)
			if tester.HasText(offline) || !(tester.HasText("正在重连") || tester.HasText(tailnetStartingLabel)) {
				t.Fatalf("expected only recovery notice: %v", tester.Texts())
			}
			tester.Advance(sessionCatalogTimeout)
			if !tester.HasText(offline) {
				t.Fatalf("missing failure after recovery expired: %v", tester.Texts())
			}
			// An expired deadline must also be replaceable on the next resume.
			root.backgroundedAt = tester.Now().Add(-tc.away)
			root.handleForegroundResume(tester.Now())
			tester.Frame()
			if tester.HasText(offline) {
				t.Fatalf("stale failure on repeated resume: %v", tester.Texts())
			}
			m.Connected, m.ConnectionEpoch, m.ConnectionPhase = true, "fresh", app.ConnectionIdle
			dev.connectionPhaseChanged(app.ConnectionUnavailable)
			root.Sync()
			tester.Frame()
			if !tester.HasText("正在回复") || tester.HasText(offline) {
				t.Fatalf("live progress did not resume: %v", tester.Texts())
			}
		})
	}
}

func TestMobileSyncRetiresOldReadsAndShowsFreshFailures(t *testing.T) {
	session := domain.Session{ID: "s", WorkspaceID: "w", ThreadID: "thread"}
	detail := domain.SessionDetail{
		Session: session, HistoryLoaded: true, History: &domain.HistoryWindow{First: 1, Last: 1, Invalidated: true},
		Items: []domain.Item{{ID: "reply", Kind: "assistant", Text: "Cached reply"}},
	}
	a := newAlignmentTestApp(session, detail)
	a.controller = app.NewController(t.TempDir())
	m := a.model
	m.HistoryReads[session.ID] = &app.HistoryRead{Error: "old history error"}
	a.gitLoads = map[string]*mobileGitLoadState{"workspace:w": {tag: "epoch-1:1", problem: "old git error", showProblem: true}}
	m.ConnectionPhase = app.ConnectionSyncing
	a.connectionPhaseChanged(app.ConnectionIdle)
	if m.HistoryReads[session.ID] != nil || a.gitLoads["workspace:w"].tag != "" || a.gitLoads["workspace:w"].problem != "" {
		t.Fatal("previous read errors must be retired when the new sync starts")
	}
	if !m.Details[session.ID].HasLoadedHistory() {
		t.Fatal("resync must keep the cached transcript")
	}
	m.ConnectionPhase = app.ConnectionIdle
	a.connectionPhaseChanged(app.ConnectionSyncing)
	m.HistoryReads[session.ID] = &app.HistoryRead{Error: "new history error"}
	tester := ui.NewTester(func() {
		a.historyRefreshNotice(session, detail, true)
	}, 390, 150)
	if !tester.HasText("会话历史同步失败") || !tester.HasText("new history error") {
		t.Fatalf("fresh read failures should be actionable after sync: %v", tester.Texts())
	}
}
