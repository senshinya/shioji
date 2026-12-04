package main

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestMobileHistoryMessageHeightAnimatesFromPreEditBaseline(t *testing.T) {
	editing := false
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			mobileHistoryMessageHeight(c, editing, false, func(body *ui.Context, _ bool) {
				h := float32(44)
				if editing {
					h = 148
				}
				ui.Box(body.Key("body")).FillWidth().Height(h)
			})
			label(c.Key("below"), "below", 13, ui.Hex("#111111"))
		})
	}, 320, 320)

	tester.Frame()
	before, ok := tester.Find("below")
	if !ok || before.Y < 43 || before.Y > 45 {
		t.Fatalf("expected resting below Y near 44, got %+v (ok=%v)", before, ok)
	}

	// Opening inline edit must start animating from the pre-edit 44pt baseline,
	// not snap immediately to 148pt on the first frame.
	editing = true
	tester.Frame()
	firstEdit, ok := tester.Find("below")
	if !ok {
		t.Fatal("missing below marker on first edit frame")
	}
	if firstEdit.Y > 60 {
		t.Fatalf("edit open snapped immediately to Y=%.1f instead of starting near pre-edit 44pt", firstEdit.Y)
	}

	tester.Advance(100 * time.Millisecond)
	mid, _ := tester.Find("below")
	if mid.Y <= 48 || mid.Y >= 144 {
		t.Fatalf("expected smooth intermediate height mid-animation, got below Y=%.1f", mid.Y)
	}

	tester.Advance(300 * time.Millisecond)
	settled, _ := tester.Find("below")
	if settled.Y < 146 || settled.Y > 150 {
		t.Fatalf("expected settled edit height near 148, got below Y=%.1f", settled.Y)
	}
}

func TestMobileHistoryEditorOmitsImpactHint(t *testing.T) {
	m := app.NewModel()
	m.Connected = true
	m.ConnectionEpoch = "epoch-1"
	ws := domain.Workspace{ID: "w1", DeviceID: "dev", Name: "Shioji"}
	sess := domain.Session{ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Title: "Edit", Status: domain.ExecutionCompleted}
	m.Snapshot = domain.Snapshot{DeviceID: "dev", Workspaces: []domain.Workspace{ws}, Sessions: []domain.Session{sess}}
	m.WorkspaceID = "w1"
	m.SessionID = "s1"
	m.Details["s1"] = domain.SessionDetail{
		Session: sess,
		Turns: []domain.Turn{
			{ID: "t1", Order: 1, Status: domain.ExecutionCompleted},
			{ID: "t2", Order: 2, Status: domain.ExecutionCompleted},
		},
		Items: []domain.Item{
			{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "原始问题", Status: "sent", Final: true},
			{ID: "a1", TurnID: "t1", Order: 2, Kind: "assistant", Text: "原始回复", Final: true},
			{ID: "u2", TurnID: "t2", Order: 3, Kind: "user", Text: "追问", Status: "sent", Final: true},
		},
		History: &domain.HistoryWindow{First: 1, Last: 3},
	}
	if err := m.BeginSessionHistoryEdit("s1", m.Details["s1"].Items[0]); err != nil {
		t.Fatalf("BeginSessionHistoryEdit: %v", err)
	}

	a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*ui.ListState)}
	w := &mygo.Window{}
	a.chat = w
	a.windows[w] = true
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Background(ui.Hex("#ffffff")).Children(func() {
			a.historyEditor(c, w, sess, m.Details["s1"].Items[0])
		})
	}, 390, 320)
	tester.Frame()

	for _, txt := range tester.Texts() {
		if strings.Contains(txt, "将重新生成此轮回复") || strings.Contains(txt, "将清除后续") {
			t.Fatalf("inline history editor rendered unnecessary impact notice %q (all texts: %v)", txt, tester.Texts())
		}
	}
	if _, ok := tester.AccessByRole(ui.RoleButton, "取消"); !ok {
		t.Fatalf("expected 取消 button in history editor, got %v", tester.Texts())
	}
	if _, ok := tester.AccessByRole(ui.RoleButton, "确认修改并重开"); !ok {
		t.Fatalf("expected 确认修改并重开 button in history editor, got %v", tester.Texts())
	}
}

func TestMobileHistoryStatusSuppressesTransientDockNoticesDuringRestart(t *testing.T) {
	m := app.NewModel()
	m.Connected = true
	m.ConnectionEpoch = "epoch-1"
	ws := domain.Workspace{ID: "w1", DeviceID: "dev", Name: "Shioji"}
	sess := domain.Session{ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Title: "Edit", Status: domain.ExecutionCompleted}
	m.Snapshot = domain.Snapshot{DeviceID: "dev", Workspaces: []domain.Workspace{ws}, Sessions: []domain.Session{sess}}
	m.WorkspaceID = "w1"
	m.SessionID = "s1"
	m.Details["s1"] = domain.SessionDetail{
		Session: sess,
		Items:   []domain.Item{{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "hello", Status: "sent", Final: true}},
		History: &domain.HistoryWindow{First: 1, Last: 1},
	}

	a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*ui.ListState)}
	key := m.WorkKey("s1", "")
	req := a.historyRequest(key)

	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Background(ui.Hex("#ffffff")).Children(func() {
			a.historyStatus(c, nil, sess)
		})
	}, 390, 200)

	// Phase 1: Normal restart RPC in flight with active visual handoff.
	// Dock must NOT flash "正在处理…".
	m.HistoryActions["s1"] = domain.HistoryChange{OperationID: "op-1", SessionID: "s1", Restart: true, ItemID: "u1"}
	req.busy = true
	req.visual = &mobileHistoryVisual{
		input: m.HistoryActions["s1"],
		epoch: "epoch-1",
		sent:  true,
	}
	tester.Frame()
	if _, ok := tester.Find("正在处理…"); ok {
		t.Fatalf("dock flashed unnecessary 正在处理… during normal restart visual: %v", tester.Texts())
	}

	// Phase 2: RPC returned HistoryComplete (req.busy = false, visual.confirmed = true)
	// while waiting for the journal Operation{State: "confirmed"} to clear HistoryActions.
	// Dock must NOT flash recovery buttons ("核对重开回执" / "取消本次操作").
	req.busy = false
	req.visual.confirmed = true
	tester.Frame()
	if _, ok := tester.Find("核对重开回执"); ok {
		t.Fatalf("dock flashed 核对重开回执 between RPC return and journal confirmation: %v", tester.Texts())
	}

	// Phase 3: Real recovery case (e.g., HistoryForked or relaunched app with visual == nil).
	// Dock MUST show recovery buttons.
	req.visual = nil
	tester.Frame()
	tester.Advance(220 * time.Millisecond)
	if _, ok := tester.Find("核对重开回执"); !ok {
		t.Fatalf("expected 核对重开回执 when pending action has no active visual, got %v", tester.Texts())
	}
	if _, ok := tester.Find("取消本次操作"); !ok {
		t.Fatalf("expected 取消本次操作 when pending action has no active visual, got %v", tester.Texts())
	}

	// Phase 4: Local validation error while inline editor is open and no pending op.
	// Inline editor owns the error, so dock must NOT duplicate it.
	delete(m.HistoryActions, "s1")
	if err := m.BeginSessionHistoryEdit("s1", m.Details["s1"].Items[0]); err != nil {
		t.Fatalf("BeginSessionHistoryEdit: %v", err)
	}
	req.err = "当前会话无法修改这条历史消息"
	tester.Frame()
	tester.Advance(220 * time.Millisecond)
	if _, ok := tester.Find(req.err); ok {
		t.Fatalf("dock duplicated inline editor error %q: %v", req.err, tester.Texts())
	}
}

func TestMobileHistoryRestartKeepsRunningIndicatorContinuousAcrossInputAndTurnStart(t *testing.T) {
	m := app.NewModel()
	m.Connected = true
	m.ConnectionEpoch = "epoch-1"
	ws := domain.Workspace{ID: "w1", DeviceID: "dev", Name: "Shioji"}
	sess := domain.Session{ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Title: "Restart", Status: domain.ExecutionCompleted}
	m.Snapshot = domain.Snapshot{DeviceID: "dev", Workspaces: []domain.Workspace{ws}, Sessions: []domain.Session{sess}}
	m.WorkspaceID = "w1"
	m.SessionID = "s1"
	m.Readiness = domain.Readiness{
		State: domain.RuntimeReady,
		Harnesses: []domain.HarnessInfo{{
			ID:           "codex",
			Capabilities: domain.HarnessCapabilities{Restart: true, Fork: true},
		}},
	}
	m.Details["s1"] = domain.SessionDetail{
		Session:  sess,
		Sequence: 1,
		Turns: []domain.Turn{
			{ID: "t1", Order: 1, Status: domain.ExecutionCompleted},
		},
		Items: []domain.Item{
			{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "旧消息", Status: "sent", Final: true},
			{ID: "a1", TurnID: "t1", Order: 2, Kind: "assistant", Text: "旧回复", Final: true},
		},
		History: &domain.HistoryWindow{First: 1, Last: 2},
	}
	if err := m.BeginSessionHistoryEdit("s1", m.Details["s1"].Items[0]); err != nil {
		t.Fatalf("BeginSessionHistoryEdit: %v", err)
	}

	a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*ui.ListState)}
	w := &mygo.Window{}
	a.chat = w
	a.windows[w] = true
	req := a.historyRequest(m.WorkKey("s1", ""))
	in := domain.HistoryChange{
		OperationID: "op-restart-1",
		SessionID:   "s1",
		Revision:    sess.Revision,
		ItemID:      "u1",
		Restart:     true,
		Text:        "修改后的消息",
	}
	dispatched := 0
	a.animateHistoryExit(w, sess, req, in, func() {
		dispatched++
		req.busy = true
		m.HistoryActions["s1"] = in
	})

	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Background(ui.Hex("#ffffff")).Children(func() {
			s := a.session()
			a.renderTranscript(c, nil, s, a.model.Details[s.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)

	// Frame 0: shatter just started -> dispatch has NOT fired yet, no "进行中" yet.
	tester.Frame()
	if dispatched != 0 {
		t.Fatalf("expected dispatch to wait for exit animation, got dispatched=%d", dispatched)
	}
	if _, ok := tester.Find("进行中"); ok {
		t.Fatalf("did not expect 进行中 before shatter completes: %v", tester.Texts())
	}

	// After shatter completes (1150ms) and during collapse -> "进行中" appears as a
	// separate transcriptProgressKey row before dispatch.
	tester.Advance(conversationui.HistoryShatterDuration + 20*time.Millisecond)
	if dispatched != 0 {
		t.Fatalf("expected dispatch to wait until collapse finishes, got dispatched=%d", dispatched)
	}
	runningBefore, ok := tester.Find("进行中")
	if !ok {
		t.Fatalf("expected 进行中 progress row after shatter, got %v", tester.Texts())
	}

	// After collapse completes -> frame-driven dispatch fires exactly once.
	tester.Advance(conversationui.HistoryCollapseDuration + 20*time.Millisecond)
	if dispatched != 1 {
		t.Fatalf("expected frame-driven dispatch to fire once after collapse, got dispatched=%d", dispatched)
	}

	// Simulate worker history.reset: old items/turns cleared, History.Invalidated = true, new ThreadID.
	sess.ThreadID = "th2"
	sess.Status = domain.ExecutionIdle
	m.Snapshot.Sessions[0] = sess
	m.Details["s1"] = domain.SessionDetail{
		Session:  sess,
		Sequence: 2,
		History:  &domain.HistoryWindow{Invalidated: true},
	}
	tester.Frame()
	if _, ok := tester.Find("进行中"); !ok {
		t.Fatalf("进行中 vanished after history.reset: %v", tester.Texts())
	}
	if _, ok := tester.Find("修改后的消息"); !ok {
		t.Fatalf("revised preview bubble vanished after history.reset: %v", tester.Texts())
	}

	// Simulate worker submission event (input:<opID> arrives BEFORE turn.started)
	// and RPC HistoryComplete returning.
	req.busy = false
	if req.visual != nil {
		req.visual.confirmed = true
	}
	m.Details["s1"] = domain.SessionDetail{
		Session:  sess,
		Sequence: 3,
		Items: []domain.Item{
			{ID: "input:op-restart-1", Order: 1, Kind: "user", Text: "修改后的消息", Status: "dispatching", Final: true},
		},
		History: &domain.HistoryWindow{Invalidated: true},
	}
	tester.Frame()
	runningAfterInput, ok := tester.Find("进行中")
	if !ok {
		t.Fatalf("进行中 flickered out between input:<opID> and turn.started: %v", tester.Texts())
	}
	if req.visual == nil {
		t.Fatal("expected history visual to stay alive until new turn starts")
	}

	// Simulate turn.started arriving with new turn ID "t2".
	started := time.Now()
	sess.Status = domain.ExecutionRunning
	m.Snapshot.Sessions[0] = sess
	delete(m.HistoryEdits, "s1")
	delete(m.HistoryActions, "s1")
	m.Details["s1"] = domain.SessionDetail{
		Session:  sess,
		Sequence: 4,
		Turns: []domain.Turn{
			{ID: "t2", Order: 1, Status: domain.ExecutionRunning, StartedAt: &started},
		},
		Items: []domain.Item{
			{ID: "input:op-restart-1", TurnID: "t2", Order: 1, Kind: "user", Text: "修改后的消息", Status: "sent", Final: true},
		},
		History: &domain.HistoryWindow{Invalidated: true},
	}
	tester.Frame()
	runningAfterTurn, ok := tester.Find("进行中")
	if !ok {
		t.Fatalf("进行中 vanished when turn.started arrived: %v", tester.Texts())
	}
	if req.visual != nil {
		t.Fatal("expected history visual to release once new turn t2 arrived")
	}
	if req.restartedThread != "th2" {
		t.Fatalf("expected restartedThread=th2 to suppress post-restart refresh flash, got %q", req.restartedThread)
	}
	_ = runningBefore
	_ = runningAfterInput
	_ = runningAfterTurn

	// Simulate background invalidation reload completing for th2.
	// TranscriptRefreshMotion must NOT trigger a fade/rise flash.
	m.Details["s1"] = domain.SessionDetail{
		Session:       sess,
		Sequence:      5,
		HistoryLoaded: true,
		Turns: []domain.Turn{
			{ID: "t2", Order: 1, Status: domain.ExecutionRunning, StartedAt: &started},
		},
		Items: []domain.Item{
			{ID: "u-new", TurnID: "t2", Order: 1, Kind: "user", Text: "修改后的消息", Status: "sent", Final: true},
		},
		History: &domain.HistoryWindow{First: 1, Last: 1, Invalidated: false},
	}
	tester.Frame()
	if req.restartedThread != "" {
		t.Fatalf("expected restartedThread to clear after invalidation reload settled, got %q", req.restartedThread)
	}
}

func TestMobileContextUsageStripReservesSlotHeightAcrossResetAndArrival(t *testing.T) {
	m := app.NewModel()
	sess := domain.Session{
		ID:          "s1",
		WorkspaceID: "w1",
	}
	a := &mobileApp{mobileShared: newMobileShared(), model: m}

	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Gap(composerPanelGap).Children(func() {
			a.mobileContextUsageStrip(c.Key("context-quota"), sess)
			label(c.Key("below"), "composer", 13, ui.Hex("#111111"))
		})
	}, 360, 200)

	// Initial empty state: slot reserves height without showing stale/empty text.
	tester.Frame()
	initial, ok := tester.Find("composer")
	if !ok || initial.Y <= 0 {
		t.Fatalf("expected reserved strip height above composer when empty, got %+v (ok=%v)", initial, ok)
	}
	for _, txt := range tester.Texts() {
		if strings.Contains(txt, "上下文") {
			t.Fatalf("did not expect context text before data arrives, got %v", tester.Texts())
		}
	}

	// Context data arrives: composer Y stays completely fixed, label appears.
	used, limit := int64(42000), int64(200000)
	sess.ContextUsage = &domain.ContextUsage{UsedTokens: &used, LimitTokens: &limit}
	tester.Frame()
	tester.Advance(200 * time.Millisecond)
	withData, _ := tester.Find("composer")
	if withData.Y != initial.Y {
		t.Fatalf("composer shifted when context data arrived: initial=%.1f withData=%.1f", initial.Y, withData.Y)
	}
	if _, ok := tester.Find("上下文 21% · 42K / 200K"); !ok {
		t.Fatalf("expected context label once data arrived, got %v", tester.Texts())
	}

	// history.reset clears ContextUsage: slot stays reserved (zero layout shift),
	// label fades out smoothly and clears while waiting for new turn data.
	sess.ContextUsage = nil
	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	mid, _ := tester.Find("composer")
	if mid.Y != initial.Y {
		t.Fatalf("composer shifted during context fade-out: initial=%.1f mid=%.1f", initial.Y, mid.Y)
	}
	if _, ok := tester.Find("上下文 21% · 42K / 200K"); !ok {
		t.Fatalf("expected context label to fade out rather than vanishing on frame 1: %v", tester.Texts())
	}

	tester.Advance(200 * time.Millisecond)
	afterReset, _ := tester.Find("composer")
	if afterReset.Y != initial.Y {
		t.Fatalf("composer shifted after context cleared: initial=%.1f afterReset=%.1f", initial.Y, afterReset.Y)
	}
	if _, ok := tester.Find("上下文 21% · 42K / 200K"); ok {
		t.Fatalf("expected stale context label to clear while waiting for new data, got %v", tester.Texts())
	}

	// New turn reports ContextUsage: slot fills again with zero layout shift.
	used2 := int64(24000)
	sess.ContextUsage = &domain.ContextUsage{UsedTokens: &used2, LimitTokens: &limit}
	tester.Frame()
	tester.Advance(200 * time.Millisecond)
	afterNew, _ := tester.Find("composer")
	if afterNew.Y != initial.Y {
		t.Fatalf("composer shifted when new context data arrived: initial=%.1f afterNew=%.1f", initial.Y, afterNew.Y)
	}
	if _, ok := tester.Find("上下文 12% · 24K / 200K"); !ok {
		t.Fatalf("expected updated context label, got %v", tester.Texts())
	}
}

func TestMobileContextUsageFadesOutWithoutSnapWhenQuotaRemains(t *testing.T) {
	m := app.NewModel()
	m.ActiveConnection = "dev"
	rem := 72.0
	m.ApplyQuotaResult(
		app.QuotaTarget{ConnectionID: "dev", ProfileID: "codex"}.Normalized(),
		domain.QuotaKindCodex,
		protocol.QuotaResult{
			Snapshot: &domain.QuotaSnapshot{
				HarnessID: "codex",
				Kind:      domain.QuotaKindCodex,
				Version:   1,
				Windows:   []domain.QuotaWindow{{ID: "primary", Label: "5h", RemainingPercent: &rem}},
			},
		},
		nil,
		time.Now(),
	)
	used, limit := int64(42000), int64(200000)
	sess := domain.Session{
		ID:           "s1",
		WorkspaceID:  "w1",
		HarnessID:    "codex",
		ContextUsage: &domain.ContextUsage{UsedTokens: &used, LimitTokens: &limit},
	}
	a := &mobileApp{mobileShared: newMobileShared(), model: m}

	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Gap(composerPanelGap).Children(func() {
			a.mobileContextUsageStrip(c.Key("context-quota"), sess)
			label(c.Key("below"), "composer", 13, ui.Hex("#111111"))
		})
	}, 360, 200)

	tester.Frame()
	before, ok := tester.Find("composer")
	if !ok || before.Y <= 0 {
		t.Fatalf("expected composer below visible context+quota strip, got %+v (ok=%v)", before, ok)
	}
	if _, ok := tester.Find("上下文 21% · 42K / 200K"); !ok {
		t.Fatalf("expected initial context label, got %v", tester.Texts())
	}

	// Clearing ContextUsage on history.reset while quota remains must keep composer Y steady
	// AND fade out the context label smoothly instead of vanishing on frame 1.
	sess.ContextUsage = nil
	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	midComposer, _ := tester.Find("composer")
	if midComposer.Y != before.Y {
		t.Fatalf("composer shifted while quota remained visible: before=%.1f mid=%.1f", before.Y, midComposer.Y)
	}
	if _, ok := tester.Find("上下文 21% · 42K / 200K"); !ok {
		t.Fatalf("context label vanished immediately instead of fading out while quota remained: %v", tester.Texts())
	}

	// After fade finishes, stale context label is removed while quota stays visible.
	tester.Advance(200 * time.Millisecond)
	if _, ok := tester.Find("上下文 21% · 42K / 200K"); ok {
		t.Fatalf("expected stale context label to finish fading out, still present in %v", tester.Texts())
	}
	if _, ok := tester.Find("5h 剩余 72%"); !ok {
		t.Fatalf("expected quota label to remain visible, got %v", tester.Texts())
	}
}
