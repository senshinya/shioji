package main

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/protocol"
)

func TestMobileHistoryMessageHeightAnimatesFromPreEditBaseline(t *testing.T) {
	editing := ui.NewSignal(false)
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			mobileHistoryMessageHeightReactive(editing.Get, func() bool { return false }, func(active bool) {
				h := float32(44)
				if active {
					h = 148
				}
				ui.Box().Key("body").Style(style.Width(style.Fill), style.Height(h))
			})
			label("below", 13, style.Hex("#111111"))
		})
	}, 320, 320)

	tester.Frame()
	before, ok := tester.Find("below")
	if !ok || before.Y < 43 || before.Y > 45 {
		t.Fatalf("expected resting below Y near 44, got %+v (ok=%v)", before, ok)
	}

	// Opening inline edit must start animating from the pre-edit 44pt baseline,
	// not snap immediately to 148pt on the first frame.
	editing.Set(true)
	tester.Render()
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

	a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}
	w := &mygo.Window{}
	a.chat = w
	a.windows[w] = true
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			a.historyEditor(w, sess, m.Details["s1"].Items[0])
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

	a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}
	key := m.WorkKey("s1", "")
	req := a.historyRequest(key)

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			a.historyStatus(nil, sess)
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
	a.Sync()
	tester.Frame()
	if _, ok := tester.Find("正在处理…"); ok {
		t.Fatalf("dock flashed unnecessary 正在处理… during normal restart visual: %v", tester.Texts())
	}

	// Phase 2: RPC returned HistoryComplete (req.busy = false, visual.confirmed = true)
	// while waiting for the journal Operation{State: "confirmed"} to clear HistoryActions.
	// Dock must NOT flash recovery buttons ("核对重开回执" / "取消本次操作").
	req.busy = false
	req.visual.confirmed = true
	a.Sync()
	tester.Frame()
	if _, ok := tester.Find("核对重开回执"); ok {
		t.Fatalf("dock flashed 核对重开回执 between RPC return and journal confirmation: %v", tester.Texts())
	}

	// Phase 3: Real recovery case (e.g., HistoryForked or relaunched app with visual == nil).
	// Dock MUST show recovery buttons.
	req.visual = nil
	a.Sync()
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
	a.Sync()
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

	a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}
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

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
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
	a.Sync()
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
	a.Sync()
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
	a.Sync()
	tester.Frame()
	runningAfterTurn, ok := tester.Find("进行中")
	if !ok {
		t.Fatalf("进行中 vanished when turn.started arrived: %v", tester.Texts())
	}
	if req.visual != nil {
		t.Fatal("expected history visual to release once new turn t2 arrived")
	}
	_ = runningBefore
	_ = runningAfterInput
	_ = runningAfterTurn

	// The history read takes over the revised message when it catches up.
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
	a.Sync()
	tester.Frame()
	if !tester.HasText("修改后的消息") || tester.HasText("旧消息") || tester.HasText("旧回复") {
		t.Fatalf("history refresh should keep the revised conversation visible: %v", tester.Texts())
	}
}

func TestMobileContextUsageStripCollapsesWhenEmptyAndAnimatesAcrossTransitions(t *testing.T) {
	m := app.NewModel()
	sess := domain.Session{
		ID:          "s1",
		WorkspaceID: "w1",
	}
	rev := ui.NewSignal(0)
	a := &mobileApp{mobileShared: newMobileShared(), model: m}

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Gap(composerPanelGap)).Children(func() {
			a.mobileContextUsageStripReactive(func() domain.Session {
				rev.Get()
				return sess
			})
			label("composer", 13, style.Hex("#111111"))
		})
	}, 360, 200)

	// Initial empty state: collapses to zero height without phantom gap above composer.
	tester.Frame()
	initial, ok := tester.Find("composer")
	if !ok || initial.Y != 0 {
		t.Fatalf("expected zero strip height above composer when empty, got %+v (ok=%v)", initial, ok)
	}
	for _, txt := range tester.Texts() {
		if strings.Contains(txt, "上下文") {
			t.Fatalf("did not expect context text before data arrives, got %v", tester.Texts())
		}
	}

	// Context data arrives: strip expands smoothly and label appears.
	used, limit := int64(42000), int64(200000)
	sess.ContextUsage = &domain.ContextUsage{UsedTokens: &used, LimitTokens: &limit}
	rev.Set(rev.Peek() + 1)
	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	expanding, _ := tester.Find("composer")
	tester.Advance(200 * time.Millisecond)
	withData, _ := tester.Find("composer")
	if expanding.Y <= initial.Y || expanding.Y >= withData.Y || withData.Y <= 0 {
		t.Fatalf("expected smooth strip expansion: initial=%.1f expanding=%.1f withData=%.1f", initial.Y, expanding.Y, withData.Y)
	}
	if _, ok := tester.Find("上下文 21% · 42K / 200K"); !ok {
		t.Fatalf("expected context label once data arrived, got %v", tester.Texts())
	}

	// Clearing ContextUsage without quota (e.g., harness switch): smoothly collapses
	// back to zero height so no phantom empty gap remains above the composer.
	sess.ContextUsage = nil
	rev.Set(rev.Peek() + 1)
	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	mid, _ := tester.Find("composer")
	if mid.Y <= initial.Y || mid.Y >= withData.Y {
		t.Fatalf("expected smooth strip collapse: initial=%.1f mid=%.1f withData=%.1f", initial.Y, mid.Y, withData.Y)
	}
	if _, ok := tester.Find("上下文 21% · 42K / 200K"); !ok {
		t.Fatalf("expected context label to fade out rather than vanishing on frame 1: %v", tester.Texts())
	}

	tester.Advance(200 * time.Millisecond)
	afterReset, _ := tester.Find("composer")
	if afterReset.Y != initial.Y {
		t.Fatalf("expected empty strip to reclaim full height and gap: initial=%.1f afterReset=%.1f", initial.Y, afterReset.Y)
	}
	if _, ok := tester.Find("上下文 21% · 42K / 200K"); ok {
		t.Fatalf("expected stale context label to clear while waiting for new data, got %v", tester.Texts())
	}

	// New turn reports ContextUsage: strip smoothly expands again.
	used2 := int64(24000)
	sess.ContextUsage = &domain.ContextUsage{UsedTokens: &used2, LimitTokens: &limit}
	rev.Set(rev.Peek() + 1)
	tester.Frame()
	tester.Advance(200 * time.Millisecond)
	afterNew, _ := tester.Find("composer")
	if afterNew.Y != withData.Y {
		t.Fatalf("expected expanded height to match previous data state: withData=%.1f afterNew=%.1f", withData.Y, afterNew.Y)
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
	rev := ui.NewSignal(0)
	a := &mobileApp{mobileShared: newMobileShared(), model: m}

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Gap(composerPanelGap)).Children(func() {
			a.mobileContextUsageStripReactive(func() domain.Session {
				rev.Get()
				return sess
			})
			label("composer", 13, style.Hex("#111111"))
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
	rev.Set(rev.Peek() + 1)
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

func TestMobileStoppedReplyFooterFitsSingleLineOnPhone(t *testing.T) {
	m := app.NewModel()
	sess := domain.Session{
		ID:          "s1",
		WorkspaceID: "w1",
		Status:      domain.ExecutionInterrupted,
	}
	m.Snapshot.Sessions = []domain.Session{sess}
	completed := time.Date(2026, 12, 5, 23, 46, 0, 0, time.Local)
	dur := int64((4*time.Minute + 48*time.Second).Milliseconds())
	inTok, outTok := int64(1200), int64(340)
	turn := domain.Turn{
		ID:           "t1",
		Status:       domain.ExecutionInterrupted,
		CompletedAt:  &completed,
		DurationMS:   &dur,
		InputTokens:  &inTok,
		OutputTokens: &outTok,
	}
	receipt := mobileclient.ReplyReceipt{
		Reply: []string{"已中止回复内容"},
	}
	a := &mobileApp{mobileShared: newMobileShared(), model: m}
	parent := &mygo.Window{}

	// 316pt matches a 390pt iPhone at 1.12 baseline zoom after 2*16pt horizontal insets.
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.replyFooter(parent, sess.ID, turn, receipt, true, "已停止", false)
		})
	}, 316, 120)

	for _, textScale := range []float32{1, 1.6} {
		tester.SetPreferences(ui.Preferences{TextScale: textScale})
		tester.Frame()
		status, hasStatus := tester.Find("已停止")
		elapsed, hasElapsed := tester.Find("用时 4分48秒")
		copy, hasCopy := tester.Find("复制回复")
		more, hasMore := tester.Find("更多回执操作")
		if !hasStatus || !hasElapsed || !hasCopy || !hasMore || tester.HasText("23:46") {
			t.Fatalf("expected status and duration, with time behind More: %v", tester.Texts())
		}
		for _, button := range []ui.Rect{copy, more} {
			if button.W < 44 || button.H < 44 || button.X < 0 || button.X+button.W > 316 {
				t.Fatalf("expected the full touch target inside the receipt: %+v", button)
			}
		}
		if textScale == 1 && (status.Y != elapsed.Y || elapsed.X+elapsed.W > copy.X || more.Y != copy.Y) {
			t.Fatalf("standard text should leave room for actions on the same row: status=%+v elapsed=%+v copy=%+v more=%+v", status, elapsed, copy, more)
		}
		if textScale > 1 && copy.Y < status.Y+status.H {
			t.Fatalf("large text should put the actions beneath the receipt: status=%+v copy=%+v", status, copy)
		}
	}
	if err := tester.Click("更多回执操作"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(tester.Menu(), ","); !strings.Contains(got, "引用此回复") || !strings.Contains(got, "本轮详情") {
		t.Fatalf("expected quote and details in More, got %q", got)
	}
	failed := replyReceiptDetails(domain.Turn{Status: domain.ExecutionFailed,
		Failure: &domain.TurnFailure{Detail: "工作区校验失败。"}}, "本轮失败", "—", false)
	for _, want := range []string{"结束时间 未知", "用时 未知", "失败原因 工作区校验失败。", "用量 未知"} {
		if !strings.Contains(failed, want) {
			t.Errorf("missing %q in failure details: %s", want, failed)
		}
	}
}

func TestMobileBoundarySystemNoticeCentersAndAnimatesOnHarnessSwitch(t *testing.T) {
	noticeItem := domain.Item{
		ID:    "switch:op-1",
		Order: 2,
		Kind:  "system",
		SystemNotice: &domain.SystemNotice{
			Category: "harness_switch",
			Title:    "已切换至 Claude Code",
			Level:    "info",
		},
	}

	// Verify centered horizontal alignment of boundary notice text.
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.mobileSystemNoticeItem(noticeItem)
		})
	}, 320, 120)
	tester.Frame()
	titleRect, ok := tester.Find("已切换至 Claude Code")
	if !ok {
		t.Fatalf("expected boundary notice title, got %v", tester.Texts())
	}
	center := titleRect.X + titleRect.W/2
	if center < 140 || center > 180 {
		t.Fatalf("expected boundary notice title centered near x=160, got rect=%+v (center=%.1f)", titleRect, center)
	}

	handoffItem := domain.Item{
		ID:    "handoff:1",
		Order: 3,
		Kind:  "system",
		Text:  "跨设备会话已交接 · Mac Studio · shioji → MacBook Pro · shioji",
		SystemNotice: &domain.SystemNotice{
			Category: "session_migration",
			Title:    "跨设备会话已交接 · Mac Studio · shioji → MacBook Pro · shioji",
			Level:    "info",
		},
	}
	handoffTester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.mobileSystemNoticeItem(handoffItem)
		})
	}, 460, 120)
	handoffTester.Frame()
	handoffRect, ok := handoffTester.Find("跨设备会话已交接 · Mac Studio · shioji → MacBook Pro · shioji")
	if !ok {
		t.Fatalf("expected session_migration boundary title, got %v", handoffTester.Texts())
	}
	handoffCenter := handoffRect.X + handoffRect.W/2
	if handoffCenter < 210 || handoffCenter > 250 {
		t.Fatalf("expected session_migration boundary title centered near x=230, got rect=%+v (center=%.1f)", handoffRect, handoffCenter)
	}

	// Verify mid-session harness switch (ThreadID change + switch notice order <= previousOrder)
	// still triggers the reveal entrance instead of resetting or snapping.
	var tail replyTail
	t0 := time.Date(2026, 12, 5, 23, 50, 0, 0, time.UTC)
	initialItems := []domain.Item{
		{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "first"},
		{ID: "a1", TurnID: "t1", Order: 3, Kind: "assistant", Text: "stopped reply", Final: true},
	}
	scope1 := replyHistoryScope{session: "s1", thread: "th1", connection: "dev", snapshot: 1, activation: 1}
	tail.observe(t0, scope1, 3, initialItems, mobileReplyMotion{stream: true, arrivals: true}, nil, nil)

	switchedItems := []domain.Item{
		initialItems[0],
		initialItems[1],
		noticeItem, // Order 2 <= previousOrder 3
	}
	scope2 := replyHistoryScope{session: "s1", thread: "th2", connection: "dev", snapshot: 1, activation: 1}
	t1 := t0.Add(50 * time.Millisecond)
	tail.observe(t1, scope2, 3, switchedItems, mobileReplyMotion{stream: true, arrivals: true}, nil, nil)
	if !tail.continuous {
		t.Fatal("expected replyTail to stay continuous across mid-session ThreadID change")
	}
	if !tail.freshItems[noticeItem.ID] {
		t.Fatalf("expected newly inserted harness switch notice to be marked fresh, got %v", tail.freshItems)
	}
}

func TestMobileToolTimelinePreservesStateAcrossMidSessionHarnessSwitch(t *testing.T) {
	m := app.NewModel()
	sess := domain.Session{
		ID:          "s1",
		WorkspaceID: "w1",
		ThreadID:    "th1",
	}
	m.Details["s1"] = domain.SessionDetail{
		Session:       sess,
		HistoryLoaded: true,
		History:       &domain.HistoryWindow{First: 1, Last: 3, Invalidated: false},
	}
	a := &mobileApp{mobileShared: newMobileShared(), model: m}
	first := a.toolTimeline(sess)

	// Mid-session harness switch changes ThreadID while loaded history remains valid.
	sess.ThreadID = "th2"
	m.Details["s1"] = domain.SessionDetail{
		Session:       sess,
		HistoryLoaded: true,
		History:       &domain.HistoryWindow{First: 1, Last: 4, Invalidated: false},
	}
	second := a.toolTimeline(sess)
	if second != first {
		t.Fatal("expected toolTimeline to preserve state across mid-session ThreadID change")
	}
	if second.thread != "th2" {
		t.Fatalf("expected toolTimeline thread updated to th2, got %q", second.thread)
	}
}
