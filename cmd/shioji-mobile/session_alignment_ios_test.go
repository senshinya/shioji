package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func newAlignmentTestApp(session domain.Session, detail domain.SessionDetail) *mobileApp {
	m := app.NewModel()
	m.Connected = true
	m.ConnectionEpoch = "epoch-1"
	m.ConnectionPhase = app.ConnectionIdle
	m.SessionID = session.ID
	m.Snapshot = domain.Snapshot{
		DeviceID:   "dev-1",
		Generation: "gen-1",
		Sequence:   max(int64(1), detail.Sequence),
		Sessions:   []domain.Session{session},
	}
	m.Details[session.ID] = detail
	return &mobileApp{
		mobileShared: newMobileShared(),
		model:        m,
		history:      make(map[string]*mobileTranscriptList),
	}
}

func TestMobileReconnectCatchupGentlyRevealsNewTextAndToolsWithoutFadingRetained(t *testing.T) {
	now := time.Now()
	baseItems := []domain.Item{
		{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "Status?", Final: true},
		{ID: "a1", TurnID: "t1", Order: 2, Kind: "assistant", Text: "Retained paragraph.", Final: true},
		{ID: "a2", TurnID: "t1", Order: 3, Kind: "assistant", Text: "First sentence.", Final: false},
	}
	var tail replyTail
	scope1 := replyHistoryScope{session: "s1", thread: "th1", connection: "epoch-1", snapshot: 3, activation: 1}
	tail.observe(now, scope1, 3, baseItems, mobileReplyMotion{stream: true, arrivals: true}, &mobileTranscriptProjection{}, nil)
	// Mark items as drawn on frame 1 so retained vs grown suffix is accurately distinguished.
	for _, entry := range tail.streams {
		entry.drawnAt = now
	}

	// Disconnect across a transient network drop (enabled=false).
	now = now.Add(50 * time.Millisecond)
	scopeOff := replyHistoryScope{session: "s1", thread: "th1", connection: "", snapshot: 3, activation: 1}
	tail.observe(now, scopeOff, 3, baseItems, mobileReplyMotion{recovering: true}, &mobileTranscriptProjection{}, nil)

	// Reconnect on a new epoch with overlapping history:
	// - a1 unchanged (must stay completely steady)
	// - a2 grew a suffix (stream reveal suffix)
	// - tool1 is a newly caught-up tool item (marked fresh for smooth reveal)
	// - a3 is a newly caught-up final reply (gentle catchupAt reveal)
	now = now.Add(50 * time.Millisecond)
	catchupItems := []domain.Item{
		baseItems[0],
		baseItems[1],
		{ID: "a2", TurnID: "t1", Order: 3, Kind: "assistant", Text: "First sentence. Second sentence.", Final: true},
		{ID: "tool1", TurnID: "t1", Order: 4, Kind: "tool", Presentation: "command", Name: "Bash", Text: "go test ./...", Status: "completed", Final: true},
		{ID: "a3", TurnID: "t1", Order: 5, Kind: "assistant", Text: "Caught up reply.", Final: true},
	}
	scope2 := replyHistoryScope{session: "s1", thread: "th1", connection: "epoch-2", snapshot: 5, activation: 1}
	tail.observe(now, scope2, 5, catchupItems, mobileReplyMotion{stream: true, arrivals: true}, &mobileTranscriptProjection{}, nil)

	if entry := tail.streams["a1"]; entry == nil || entry.stream.live || !entry.catchupAt.IsZero() {
		t.Fatalf("retained reply a1 should not stream or fade: %+v", entry)
	}
	if entry := tail.streams["a2"]; entry == nil || !entry.stream.live {
		t.Fatalf("appended reply a2 should stream-reveal its caught-up suffix: %+v", entry)
	}
	if entry := tail.streams["a3"]; entry == nil || entry.catchupAt.IsZero() {
		t.Fatalf("newly caught-up final reply a3 should gently reveal via catchupAt: %+v", entry)
	}
	if !tail.freshItems["tool1"] {
		t.Fatalf("newly caught-up tool1 should be marked fresh for smooth expansion: %+v", tail.freshItems)
	}

	// Disjoint history replacement must NOT trigger catchupAt or live streaming.
	now = now.Add(50 * time.Millisecond)
	scope3 := replyHistoryScope{session: "s1", thread: "th1", connection: "epoch-3", snapshot: 40, activation: 1}
	disjoint := []domain.Item{{ID: "a40", TurnID: "t20", Order: 40, Kind: "assistant", Text: "Disjoint jump.", Final: true}}
	tail.observe(now, scope3, 40, disjoint, mobileReplyMotion{stream: true, arrivals: true}, &mobileTranscriptProjection{}, nil)
	if entry := tail.streams["a40"]; entry == nil || entry.stream.live || !entry.catchupAt.IsZero() {
		t.Fatalf("disjoint history jump should render steady without catch-up animation: %+v", entry)
	}

	// End-to-end render check: caught-up final reply is immediately mounted and animates gently.
	session := domain.Session{ID: "s1", ThreadID: "th1", Status: domain.ExecutionCompleted}
	detail := domain.SessionDetail{
		Session:       session,
		Sequence:      3,
		HistoryLoaded: true,
		History:       &domain.HistoryWindow{First: 1, Last: 3},
		Turns:         []domain.Turn{{ID: "t1", Order: 1, Status: domain.ExecutionRunning}},
		Items:         baseItems,
	}
	a := newAlignmentTestApp(session, detail)
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#ffffff"))).Children(func() {
			a.renderTranscript(nil, a.model.Details[session.ID].Session, a.model.Details[session.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)
	tester.Frame()
	a.model.Connected = false
	a.model.ConnectionEpoch = ""
	a.Sync()
	tester.Advance(50 * time.Millisecond)
	tester.Frame()
	a.model.Connected = true
	a.model.ConnectionEpoch = "epoch-2"
	a.model.Snapshot.Sequence = 5
	a.model.Details[session.ID] = domain.SessionDetail{
		Session:       session,
		Sequence:      detail.Sequence,
		HistoryLoaded: true,
		History:       &domain.HistoryWindow{First: 1, Last: 5, LiveSequence: 5},
		Turns:         []domain.Turn{{ID: "t1", Order: 1, Status: domain.ExecutionCompleted}},
		Items:         catchupItems,
	}
	a.Sync()
	tester.Frame()
	if !tester.HasText("Caught up reply.") {
		t.Fatalf("newly caught-up final reply should be mounted on frame 0: %v", tester.Texts())
	}
	if !tester.FrameRequested() {
		t.Fatal("expected gentle catch-up animation frame to be scheduled")
	}
}

func TestMobileDisconnectedActiveTurnShowsMutedProgressMessage(t *testing.T) {
	now := time.Now().Add(-3 * time.Second)
	session := domain.Session{ID: "s1", ThreadID: "th1", Status: domain.ExecutionRunning}
	detail := domain.SessionDetail{
		Session:       session,
		Sequence:      2,
		HistoryLoaded: true,
		Turns:         []domain.Turn{{ID: "t1", Order: 1, Status: domain.ExecutionRunning, StartedAt: &now}},
		Items: []domain.Item{
			{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "Run build", Final: true},
			{ID: "a1", TurnID: "t1", Order: 2, Kind: "assistant", Text: "Checking workspace...", Final: false},
		},
	}
	a := newAlignmentTestApp(session, detail)
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#ffffff"))).Children(func() {
			a.renderTranscript(nil, session, a.model.Details[session.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)
	tester.Frame()
	if !tester.HasText("正在回复") {
		t.Fatalf("expected live status while connected, got %v", tester.Texts())
	}

	// A connection that cannot recover should show muted progress.
	a.model.Connected = false
	a.model.ConnectionEpoch = ""
	a.model.ConnectionPhase = app.ConnectionUnavailable
	a.Sync()
	tester.Frame()
	if !tester.HasText("暂时无法查看回复进度") {
		t.Fatalf("expected muted disconnected progress text, got %v", tester.Texts())
	}
	if tester.HasText("正在回复") || tester.HasText("进行中") {
		t.Fatalf("disconnected active turn should not show live progress: %v", tester.Texts())
	}

	// Reconnect restores the live turn progress footer.
	a.model.Connected = true
	a.model.ConnectionEpoch = "epoch-2"
	a.model.ConnectionPhase = app.ConnectionIdle
	a.Sync()
	tester.Advance(50 * time.Millisecond)
	tester.Frame()
	if !tester.HasText("正在回复") || tester.HasText("暂时无法查看回复进度") {
		t.Fatalf("reconnected active turn should restore live status: %v", tester.Texts())
	}
}

func TestMobileDidBecomeActivePreservesActivationWhenConnected(t *testing.T) {
	session := domain.Session{ID: "s1", ThreadID: "th1", Status: domain.ExecutionRunning}
	a := newAlignmentTestApp(session, domain.SessionDetail{Session: session, HistoryLoaded: true})
	a.replyActivation = 4

	a.handleDidBecomeActive()
	if a.replyActivation != 4 {
		t.Fatalf("connected foreground activation should not bump replyActivation: got %d, want 4", a.replyActivation)
	}

	a.model.Connected = false
	a.handleDidBecomeActive()
	if a.replyActivation != 5 {
		t.Fatalf("disconnected foreground activation should bump replyActivation: got %d, want 5", a.replyActivation)
	}

	a.model.Connected = true
	a.model.ConnectionEpoch = ""
	a.handleDidBecomeActive()
	if a.replyActivation != 6 {
		t.Fatalf("missing connection epoch on foreground activation should bump replyActivation: got %d, want 6", a.replyActivation)
	}
}

func TestMobileStandaloneLiveCompactionHandoffDoesNotDuplicateStatus(t *testing.T) {
	now := time.Now().Add(-2 * time.Second)
	session := domain.Session{ID: "s1", ThreadID: "th1", Status: domain.ExecutionRunning}
	detail := domain.SessionDetail{
		Session:       session,
		Sequence:      1,
		HistoryLoaded: true,
		Turns:         []domain.Turn{{ID: "t1", Order: 1, Status: domain.ExecutionRunning, StartedAt: &now}},
		Items: []domain.Item{
			{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "Compact this thread", Final: true},
		},
	}
	a := newAlignmentTestApp(session, detail)
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#ffffff"))).Children(func() {
			a.renderTranscript(nil, session, a.model.Details[session.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)
	tester.Frame()
	if !tester.HasText("进行中") {
		t.Fatalf("expected initial 进行中 footer: %v", tester.Texts())
	}

	// Transition directly from plain 进行中 into standalone live compaction.
	a.model.Details[session.ID] = domain.SessionDetail{
		Session:       session,
		Sequence:      2,
		HistoryLoaded: true,
		Turns:         detail.Turns,
		Items: []domain.Item{
			detail.Items[0],
			{ID: "cmp1", TurnID: "t1", Order: 2, ActivityOrder: 2, Kind: "activity", Presentation: "compaction", Status: string(domain.ExecutionRunning)},
		},
	}
	a.Sync()
	tester.Render()

	count := 0
	for _, text := range tester.Texts() {
		if strings.Contains(text, "正在压缩上下文") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected exactly one 正在压缩上下文 label during live compaction, got %d in %v", count, tester.Texts())
	}
	tl := a.toolTimelines[a.model.WorkKey(session.ID, "")]
	if tl == nil || len(tl.handoffs) == 0 {
		t.Fatalf("expected single-slot indicator handoff from 进行中 into standalone live compaction")
	}
	tester.Advance(300 * time.Millisecond)
	tester.Frame()
	count = 0
	for _, text := range tester.Texts() {
		if strings.Contains(text, "正在压缩上下文") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected exactly one 正在压缩上下文 label after handoff settles, got %d in %v", count, tester.Texts())
	}
}

func TestMobileExpandedToolGroupStopAnimatesStatusFadeAndFooterTransition(t *testing.T) {
	started := time.Now().Add(-3 * time.Second)
	session := domain.Session{ID: "s1", ThreadID: "th1", Status: domain.ExecutionRunning}
	detail := domain.SessionDetail{
		Session:       session,
		Sequence:      2,
		HistoryLoaded: true,
		History:       &domain.HistoryWindow{First: 1, Last: 2},
		Turns:         []domain.Turn{{ID: "t1", Order: 1, Status: domain.ExecutionRunning, StartedAt: &started}},
		Items: []domain.Item{
			{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "Run suite", Status: "sent", Final: true},
			{ID: "cmd1", TurnID: "t1", Order: 2, ActivityOrder: 2, Kind: "tool", Presentation: "command", Name: "Bash", Text: "go test ./...", Status: "running", Final: false},
		},
	}
	a := newAlignmentTestApp(session, detail)
	a.model.Preferences.CollapseLatestTools = false
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#ffffff"))).Children(func() {
			a.renderTranscript(nil, a.model.Details[session.ID].Session, a.model.Details[session.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)
	tester.Frame()

	key := a.model.WorkKey(session.ID, "")
	tl := a.toolTimelines[key]
	if tl == nil || tl.runningGroup == "" {
		t.Fatalf("expected tracked running tool group, got %+v", tl)
	}
	if !tl.lastOpen[tl.runningGroup] {
		t.Fatal("expected running tool group to start expanded")
	}

	// Trigger session stop while the tool group is EXPANDED.
	a.sessionStops = map[app.WorkKey]*mobileSessionStop{
		key: {
			generation: a.model.ConversationGeneration(),
			thread:     session.ThreadID,
			turn:       "t1",
			toolGroup:  tl.runningGroup,
			duringTool: true,
			items: map[string]domain.Item{
				"u1":   detail.Items[0],
				"cmd1": detail.Items[1],
			},
		},
	}
	a.Sync()
	tester.Frame()
	if !tester.FrameRequested() {
		t.Fatal("expected expanded tool stop transition to animate")
	}
	if tl.toolStop == nil {
		t.Fatal("expected toolStop handoff for expanded running tool group")
	}
	if tl.toolStop.folded {
		t.Fatal("expected toolStop.folded == false for expanded tool group")
	}
	if !tester.HasText("正在停止") {
		t.Fatalf("expected 正在停止 footer during stop handoff, got %v", tester.Texts())
	}

	// Finish stopping -> 已停止.
	a.sessionStops = nil
	endedSession := session
	endedSession.Status = domain.ExecutionInterrupted
	a.model.Details[session.ID] = domain.SessionDetail{
		Session:       endedSession,
		Sequence:      4,
		HistoryLoaded: true,
		History:       &domain.HistoryWindow{First: 1, Last: 2},
		Turns:         []domain.Turn{{ID: "t1", Order: 1, Status: domain.ExecutionInterrupted, StartedAt: &started}},
		Items: []domain.Item{
			detail.Items[0],
			{ID: "cmd1", TurnID: "t1", Order: 2, ActivityOrder: 2, Kind: "tool", Presentation: "command", Name: "Bash", Text: "go test ./...", Status: "interrupted", Final: true},
		},
	}
	a.Sync()
	tester.Advance(300 * time.Millisecond)
	tester.Frame()
	if !tester.HasText("已停止") {
		t.Fatalf("expected 已停止 footer after interruption, got %v", tester.Texts())
	}
}

func TestMobileSteerHandoffSurvivesSequenceUpdates(t *testing.T) {
	items := []domain.Item{
		{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "Start", Final: true},
		{ID: "a1", TurnID: "t1", Order: 2, Kind: "assistant", Text: "Working on it", Final: true},
		{ID: "u2", TurnID: "t1", Order: 3, Kind: "user", Text: "Also check tests", Status: "sent", Final: true},
	}
	beforeRows := []mobileclient.TranscriptRow{
		{First: 0, End: 1},
		{First: 1, End: 2},
		{Footer: "t1", Receipt: mobileclient.ReplyReceipt{Reply: []string{"Working on it"}}},
	}
	afterRows := []mobileclient.TranscriptRow{
		{First: 0, End: 1},
		{First: 1, End: 2},
		{Footer: "t1", Receipt: mobileclient.ReplyReceipt{Reply: []string{"Working on it"}, BeforeInput: "u2"}},
		{First: 2, End: 3},
		{Footer: "t1", Receipt: mobileclient.ReplyReceipt{AfterInput: "u2"}},
	}

	var steer steerFooterHandoff
	phase := ui.NewSignal(0)
	var activeInsertion string
	tester := ui.NewTester(func() {
		ui.Effect(func() {
			switch phase.Get() {
			case 0:
				scope := replyHistoryScope{session: "s1", connection: "epoch-1", snapshot: 1, activation: 1}
				steer.project(scope, beforeRows, items[:2], nil, true, nil, "")
				steer.observeRunning(beforeRows[2])
			case 1:
				scope := replyHistoryScope{session: "s1", connection: "epoch-1", snapshot: 2, activation: 1}
				steer.project(scope, afterRows, items, nil, true, nil, "u2")
				activeInsertion = steer.insertion
			case 2:
				// A subsequent detail.Sequence bump during the 180ms handoff must NOT wipe steer.insertion.
				scope := replyHistoryScope{session: "s1", connection: "epoch-1", snapshot: 3, activation: 1}
				steer.project(scope, afterRows, items, nil, true, nil, "u2")
				activeInsertion = steer.insertion
			}
		})
	}, 320, 200)

	tester.Frame()
	phase.Set(1)
	tester.Advance(20 * time.Millisecond)
	tester.Frame()
	if activeInsertion != "u2" {
		t.Fatalf("expected steer handoff insertion u2 on phase 1, got %q", activeInsertion)
	}
	phase.Set(2)
	tester.Advance(40 * time.Millisecond)
	tester.Frame()
	if activeInsertion != "u2" {
		t.Fatalf("sequence update wiped active steer handoff: got %q, want u2", activeInsertion)
	}
}

func TestMobileHistoryVisualGuardsMatchMacOS(t *testing.T) {
	visual := &mobileHistoryVisual{
		input: domain.HistoryChange{
			Restart:     true,
			ItemID:      "u1",
			OperationID: "op-42",
		},
		sent:          true,
		originalTurns: map[string]bool{"t1": true},
		suffix:        map[string]bool{"t1": true},
	}

	spacerOnly := domain.SessionDetail{
		Turns: []domain.Turn{{ID: "t2", Order: 2, Status: domain.ExecutionRunning}},
		Items: []domain.Item{
			{ID: "sp1", TurnID: "t2", Order: 10, Kind: "reasoning", Text: "", Final: true},
		},
	}
	if !domain.HistorySpacer(spacerOnly.Items[0]) {
		t.Fatal("expected test item sp1 to be treated as a history spacer")
	}
	if visual.hasNewTurn(spacerOnly) {
		t.Fatal("hasNewTurn should stay false when new turn only has a history spacer")
	}

	withVisible := spacerOnly
	withVisible.Items = append(slices.Clone(spacerOnly.Items), domain.Item{
		ID: "input:op-42", TurnID: "t2", Order: 11, Kind: "user", Text: "Edited prompt", Final: true,
	})
	if !visual.hasNewTurn(withVisible) {
		t.Fatal("hasNewTurn should become true once a visible non-spacer item arrives in the new turn")
	}

	items := []domain.Item{
		{ID: "input:op-42", TurnID: "t1", Kind: "user"},
		{ID: "a1", TurnID: "t1", Kind: "assistant"},
	}
	if visual.rowExits(mobileclient.TranscriptRow{First: 0, End: 1}, items) {
		t.Fatal("rowExits must not mark input:<OperationID> as exiting")
	}
	if !visual.rowExits(mobileclient.TranscriptRow{First: 1, End: 2}, items) {
		t.Fatal("rowExits should still mark suffix assistant items as exiting")
	}
}

func TestMobileSessionReentryFoldsHistoricalToolGroups(t *testing.T) {
	session := domain.Session{ID: "s1", ThreadID: "th1", Status: domain.ExecutionCompleted}
	detail := domain.SessionDetail{
		Session:       session,
		Sequence:      3,
		HistoryLoaded: true,
		Turns:         []domain.Turn{{ID: "t1", Order: 1, Status: domain.ExecutionCompleted}},
		Items: []domain.Item{
			{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "Inspect files", Final: true},
			{ID: "tool1", TurnID: "t1", Order: 2, Kind: "tool", Presentation: "command", Name: "Bash", Text: "ls -la", Status: "completed", Final: true},
			{ID: "a1", TurnID: "t1", Order: 3, Kind: "assistant", Text: "Done.", Final: true},
		},
	}
	a := newAlignmentTestApp(session, detail)
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#ffffff"))).Children(func() {
			a.renderTranscript(nil, session, a.model.Details[session.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)
	tester.Frame()

	tl := a.toolTimelines[a.model.WorkKey(session.ID, "")]
	if tl == nil || tl.projection == nil {
		t.Fatal("expected cached tool timeline projection")
	}
	var groupKey string
	for _, g := range tl.projection.groups {
		groupKey = g.Key
		if g.Open {
			t.Fatal("historical tool group should start folded")
		}
	}
	if groupKey == "" {
		t.Fatal("expected a historical tool group")
	}

	// Manually open the historical tool group.
	tl.Toggle(groupKey)
	tl.disclosureVersion++
	tester.Frame()
	tester.Advance(300 * time.Millisecond)
	tester.Frame()
	if !tester.HasText("执行命令") {
		t.Fatalf("manually opened tool group should display its command row: %v", tester.Texts())
	}

	// Background history reload without FoldToolHistory preserves manual disclosure.
	nextDetail := detail
	nextDetail.Sequence = 4
	a.model.Details[session.ID] = nextDetail
	a.Sync()
	tester.Advance(50 * time.Millisecond)
	tester.Frame()
	if !tester.HasText("执行命令") {
		t.Fatalf("background history update should preserve manual disclosure: %v", tester.Texts())
	}

	// Leaving and re-entering the same session sets FoldToolHistory[sid] = true.
	a.model.FoldToolHistory[session.ID] = true
	a.Sync()
	tester.Advance(50 * time.Millisecond)
	tester.Frame()
	if a.model.FoldToolHistory[session.ID] {
		t.Fatal("expected FoldToolHistory flag to be consumed on re-entry render")
	}
	for _, g := range tl.projection.groups {
		if g.Open {
			t.Fatal("expected historical tool group to fold closed on session re-entry")
		}
	}
	if tester.HasText("执行命令") {
		t.Fatalf("folded tool group should hide command row on session re-entry: %v", tester.Texts())
	}
}

func TestMobileExternalRequestsAnimateAndUserMessagesAppearInPlace(t *testing.T) {
	session := domain.Session{ID: "s1", ThreadID: "th1", Status: domain.ExecutionRunning}
	detail := domain.SessionDetail{
		Session:       session,
		Sequence:      2,
		HistoryLoaded: true,
		Turns:         []domain.Turn{{ID: "t1", Order: 1, Status: domain.ExecutionRunning}},
		Items: []domain.Item{
			{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "Initial prompt", Final: true},
			{ID: "a1", TurnID: "t1", Order: 2, Kind: "assistant", Text: "Checking...", Final: true},
		},
	}
	a := newAlignmentTestApp(session, detail)
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#ffffff"))).Children(func() {
			a.renderTranscript(nil, session, a.model.Details[session.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)
	tester.Frame()

	// Inject live external sync events from another client/worker on the same history snapshot:
	// - request source row
	// - out-of-order/fresh request_result row
	// - external user message in a new turn (not locally sent via sendMotion)
	updated := detail
	updated.Turns = []domain.Turn{
		{ID: "t1", Order: 1, Status: domain.ExecutionCompleted},
		{ID: "t2", Order: 2, Status: domain.ExecutionRunning},
	}
	updated.Items = append(slices.Clone(detail.Items),
		domain.Item{ID: "req1", TurnID: "t1", Order: 3, Kind: "request", Name: "Approve command", Status: "pending", Final: true},
		domain.Item{ID: "res1", TurnID: "t1", Order: 2, Kind: "request_result", Name: "已批准", Text: "允许本轮", Final: true},
		domain.Item{ID: "u-ext", TurnID: "t2", Order: 5, Kind: "user", Text: "Sent from Mac", Final: true},
	)
	a.model.Details[session.ID] = updated
	a.Sync()
	tester.Render()

	state := a.history[session.ID]
	if state == nil || len(state.Reveals()) != 2 {
		t.Fatal("only the request and its result should animate into the transcript")
	}
	if !tester.HasText("Sent from Mac") {
		t.Fatal("the other device's message should be shown at once")
	}
	if !tester.FrameRequested() {
		t.Fatal("expected external arrival animation frame to be scheduled")
	}
}

func TestMobileRunningComposerSendOptionsUsesNativeMenuAndSteerCopy(t *testing.T) {
	session := domain.Session{
		ID:          "s1",
		WorkspaceID: "w1",
		ThreadID:    "th1",
		Status:      domain.ExecutionRunning,
		HarnessID:   "codex",
	}
	detail := domain.SessionDetail{
		Session:       session,
		Sequence:      1,
		HistoryLoaded: true,
		Turns:         []domain.Turn{{ID: "t1", Order: 1, Status: domain.ExecutionRunning}},
		Items:         []domain.Item{{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "Working", Final: true}},
	}
	a := newAlignmentTestApp(session, detail)
	a.model.WorkspaceID = "w1"
	a.model.Snapshot.Workspaces = []domain.Workspace{{ID: "w1", DeviceID: "dev-1", Name: "Shioji", Folders: []string{"/repo"}}}
	a.model.Readiness = domain.Readiness{
		State:        domain.RuntimeReady,
		HarnessID:    "codex",
		Models:       []domain.Model{{ID: "gpt-5", Name: "GPT-5", Default: true}},
		Permissions:  []string{"default"},
		Capabilities: domain.HarnessCapabilities{Steer: true, Interrupt: true},
		Harnesses: []domain.HarnessInfo{{
			ID:           "codex",
			State:        domain.RuntimeReady,
			Models:       []domain.Model{{ID: "gpt-5", Name: "GPT-5", Default: true}},
			Permissions:  []string{"default"},
			Capabilities: domain.HarnessCapabilities{Steer: true, Interrupt: true},
		}},
	}
	a.model.Drafts[a.model.DraftKey()] = "补充一条说明"
	editor := &mobileDraftEditor{
		model: a.model,
		target: mobileDraftTarget{
			key:       a.model.DraftKey(),
			workspace: session.WorkspaceID,
			session:   session.ID,
		},
	}
	editor.Sync(a.model, editor.target.key, nil)

	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#ffffff"))).Children(func() {
			a.drawComposer(nil, session, editor, false, false)
		})
	}, 390, 320)
	tester.Frame()

	btn, ok := tester.AccessByRole(ui.RoleMenuButton, "发送选项")
	if !ok {
		t.Fatalf("expected native RoleMenuButton 发送选项, got texts=%v", tester.Texts())
	}
	tester.ClickAt(ui.Point{X: btn.Bounds.X + btn.Bounds.W/2, Y: btn.Bounds.Y + btn.Bounds.H/2})
	tester.Frame()

	want := []string{"立即介入", "加入队列", "停止当前"}
	got := tester.Menu()
	if !slices.Equal(got, want) {
		t.Fatalf("running composer send options menu = %v, want %v", got, want)
	}
	// Native UIKit menu must not be drawn as an in-window MyGo popover text node.
	if tester.HasText("立即介入") || tester.HasText("加入队列") {
		t.Fatalf("expected native system menu instead of in-window PopoverMenuButton, got texts=%v", tester.Texts())
	}
}
