package main

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func newAuditMobileApp(sid string, detail domain.SessionDetail) (*mobileApp, *mobileDraftEditor) {
	m := app.NewModel()
	m.Snapshot = domain.Snapshot{
		DeviceID: "device-audit",
		Sessions: []domain.Session{detail.Session},
	}
	m.SessionID = sid
	m.Connected = true
	m.ConnectionEpoch = "epoch-1"
	m.Details[sid] = detail
	a := &mobileApp{
		mobileShared: newMobileShared(),
		model:        m,
		history:      make(map[string]*mobileTranscriptList),
	}
	editor := &mobileDraftEditor{
		model: m,
		target: mobileDraftTarget{
			key:       m.DraftKey(),
			workspace: detail.Session.WorkspaceID,
			session:   sid,
		},
	}
	editor.Sync(m, editor.target.key, nil)
	return a, editor
}

func makeFilledAuditDetail(sid string, turnCount int, active bool) domain.SessionDetail {
	now := time.Now().Add(-30 * time.Second)
	status := domain.ExecutionCompleted
	if active {
		status = domain.ExecutionRunning
	}
	session := domain.Session{ID: sid, WorkspaceID: "work", ThreadID: "t1", Status: status}
	turns := make([]domain.Turn, 0, turnCount)
	items := make([]domain.Item, 0, turnCount*2)
	order := int64(1)
	for i := 1; i <= turnCount; i++ {
		tid := fmt.Sprintf("turn-%d", i)
		ts := domain.ExecutionCompleted
		if active && i == turnCount {
			ts = domain.ExecutionRunning
		}
		t := now.Add(time.Duration(i) * time.Second)
		turns = append(turns, domain.Turn{ID: tid, Status: ts, StartedAt: &t})
		items = append(items, domain.Item{
			ID:     fmt.Sprintf("u-%d", i),
			TurnID: tid,
			Order:  order,
			Kind:   "user",
			Text:   fmt.Sprintf("历史问题 %d：请说明会话页单主控滚动机制", i),
			Status: "sent",
			SentAt: &t,
			Final:  true,
		})
		order++
		replyFinal := ts != domain.ExecutionRunning
		items = append(items, domain.Item{
			ID:     fmt.Sprintf("a-%d", i),
			TurnID: tid,
			Order:  order,
			Kind:   "assistant",
			Text:   fmt.Sprintf("历史回复 %d：同一帧内仅允许一个几何主控推进列表位置，避免 Reveal 与 ScrollToEnd 叠加产生抖动。", i),
			Final:  replyFinal,
		})
		order++
	}
	return domain.SessionDetail{
		Session:  session,
		Sequence: 1,
		History:  &domain.HistoryWindow{First: 1, Last: order - 1},
		Turns:    turns,
		Items:    items,
	}
}

func TestMobileWideFirstSubmissionCanHandOffAfterSelectingSession(t *testing.T) {
	model := app.NewModel()
	model.WorkspaceID, model.SessionID = "work", "session"
	model.ConnectionEpoch = "connection"
	input := domain.Submission{OperationID: "first", WorkspaceID: "work"}
	model.Pending[input.OperationID] = input
	a := &mobileApp{mobileShared: newMobileShared(), model: model,
		newSessionSend: &mobileFirstSubmission{input: input, session: "session",
			mobileSendScroll: mobileSendScroll{operation: "first", workspace: "work", epoch: "connection"}},
	}
	a.wide, a.detail = true, &mygo.Window{}
	a.padRoute = padRouteSessions
	if !a.firstSubmissionVisible(a.detail) {
		t.Fatal("selecting the accepted session hid its first submission before handoff")
	}
	model.SessionID = "elsewhere"
	if a.firstSubmissionVisible(a.detail) {
		t.Fatal("the local bubble must not follow a different session")
	}
}

func TestMobilePendingBubbleSurvivesReconnectToSameJournal(t *testing.T) {
	m := app.NewModel()
	m.Snapshot.DeviceID, m.Snapshot.Generation = "device", "journal"
	m.ConnectionEpoch = "before"
	m.Pending["send"] = domain.Submission{OperationID: "send", SessionID: "session"}
	item := &domain.Item{ID: "input:send", Kind: "user", Text: "保留发送气泡"}
	var scroll mobileSendScroll
	scroll.setProvisional(item, m.ConversationGeneration())
	m.ConnectionEpoch = "after"
	if scroll.syncProvisional(m, nil, nil) != item {
		t.Fatal("same-journal reconnect removed the local bubble")
	}
	m.Snapshot.Generation = "new journal"
	if scroll.syncProvisional(m, nil, nil) != nil {
		t.Fatal("a different journal retained an unrelated local bubble")
	}
}

func TestMobileNextSubmissionPreservesEarlierBubbleUntilItsJournalRow(t *testing.T) {
	model := app.NewModel()
	model.Snapshot.DeviceID, model.Snapshot.Generation = "device", "journal"
	model.Resolved["previous"] = true
	previous := &domain.Item{ID: "input:previous", Kind: "user"}
	now := &domain.Item{ID: "input:current", Kind: "user"}
	var scroll mobileSendScroll
	scroll.setProvisional(previous, model.ConversationGeneration())
	scroll.begin("current", model.ConversationGeneration(), ui.Rect{}, false, false)
	scroll.setProvisional(now, model.ConversationGeneration())
	noFailure := func(string) bool { return false }
	if rows := scroll.syncPreviousInputs(model, nil, noFailure); len(rows) != 1 || rows[0].item != previous {
		t.Fatalf("the earlier bubble disappeared between sends: %+v", rows)
	}
	if rows := scroll.syncPreviousInputs(model, []domain.Item{*previous}, noFailure); len(rows) != 0 {
		t.Fatalf("the authoritative row did not replace its local bubble: %+v", rows)
	}
}

// T1: Normal send uses single-owner flight (no ListReveal on sent row, no secondary
// 280ms replay after landing, non-zero provisional SentAt, and EndOverlayRelease).
func TestAuditMobileSendSingleOwnerNoReplayOrZeroClock(t *testing.T) {
	sid := "s-audit-send"
	detail := makeFilledAuditDetail(sid, 6, false)
	a, editor := newAuditMobileApp(sid, detail)

	const opID = "op-send-1"
	const sentText = "这是单主控发送审计消息"
	var observedReveals int
	var observedEndOverlayRelease float32
	var sawFollowDuringFlight bool
	var sentYAfterSettle []float32

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, editor, ui.Element{}, firstSubmissionView{})
			a.drawComposer(nil, s, editor, false, false)
			ui.OnFrame(func(ui.Frame) bool {
				if st := a.history[sid]; st != nil {
					observedReveals += len(st.Reveals())
					if editor.sendScroll.started && editor.sendScroll.progress < 1 {
						if st.FollowAnimation() != nil {
							sawFollowDuringFlight = true
						}
						if rel := st.EndOverlayRelease(); rel > observedEndOverlayRelease {
							observedEndOverlayRelease = rel
						}
					}
				}
				return true
			})
		})
	}, 390, 720)

	// Settle initial transcript at bottom.
	tester.Advance(400 * time.Millisecond)

	// Simulate multiline expanded composer collapsing on send.
	editor.sendScroll.composerProgress = 1
	editor.sendScroll.extraHeight = 44
	editor.sendScroll.begin(opID, a.model.ConnectionEpoch, ui.Rect{X: 24, Y: 620, W: 300, H: 44}, false, false)
	editor.sendScroll.provisional = &domain.Item{
		ID:     "input:" + opID,
		Kind:   "user",
		Text:   sentText,
		Status: "dispatching",
	}
	a.model.Pending[opID] = domain.Submission{
		OperationID: opID,
		WorkspaceID: "work",
		SessionID:   sid,
		Text:        sentText,
	}

	// Render first frame with provisional row.
	a.Sync()
	tester.Frame()
	if editor.sendScroll.provisional.SentAt == nil || editor.sendScroll.provisional.SentAt.IsZero() {
		t.Fatalf("provisional SentAt should be stamped with non-zero render time")
	}
	if tester.HasText("发送时间未知") {
		t.Fatalf("provisional send row should not show unknown timestamp: %v", tester.Texts())
	}
	tester.Advance(260 * time.Millisecond)
	beforeReceipt, ok := tester.Find(sentText)
	if !ok || !editor.sendScroll.flying("input:"+opID) {
		t.Fatal("expected the provisional message to be in flight before the receipt")
	}

	// Now worker echoes the accepted user item and starts the turn.
	d := a.model.Details[sid]
	sentAt := time.Now()
	d.Session.Status = domain.ExecutionRunning
	d.Turns = append(d.Turns, domain.Turn{ID: "turn-7", Status: domain.ExecutionRunning, StartedAt: &sentAt})
	d.Items = append(d.Items, domain.Item{
		ID:     "input:" + opID,
		TurnID: "turn-7",
		Order:  d.History.Last + 1,
		Kind:   "user",
		Text:   sentText,
		Status: "sent",
		SentAt: &sentAt,
		Final:  true,
	})
	d.History.Last++
	a.model.Details[sid] = d
	delete(a.model.Pending, opID)
	a.model.Snapshot.Sessions[0] = d.Session
	a.Sync()
	tester.Frame()
	if after, ok := tester.Find(sentText); !ok || after.X < beforeReceipt.X-1 {
		t.Fatalf("receipt moved the bubble back towards the composer: before=%+v after=%+v", beforeReceipt, after)
	}

	// Step at 60Hz for 900ms.
	var prevProgress float32
	for step := 0; step < 56; step++ {
		tester.Advance(16 * time.Millisecond)
		p := editor.sendScroll.progress
		if editor.sendScroll.operation == opID && p+0.001 < prevProgress {
			t.Fatalf("sendScroll progress moved backwards at step %d: prev=%.3f cur=%.3f", step, prevProgress, p)
		}
		if editor.sendScroll.operation == opID {
			prevProgress = p
		}
		// After the 480ms flight settles (step >= 34 => >=544ms), sample the bubble Y.
		if step >= 34 {
			if rect, ok := tester.Find(sentText); ok {
				sentYAfterSettle = append(sentYAfterSettle, rect.Y)
			}
		}
	}

	if observedReveals != 0 {
		t.Fatalf("sent user row must not register ListReveals (single-owner motion), got %d reveals", observedReveals)
	}
	if sawFollowDuringFlight {
		t.Fatalf("list.FollowAnimation must remain nil while sendScroll drives ScrollToEnd")
	}
	if observedEndOverlayRelease <= 0 {
		t.Fatalf("normal send with collapsing composer must populate EndOverlayRelease, got %.2f", observedEndOverlayRelease)
	}
	if len(sentYAfterSettle) < 5 {
		t.Fatalf("expected settled sent message to remain visible, got %d samples", len(sentYAfterSettle))
	}
	// Verify no secondary 280ms replay drift after flight lands.
	baseY := sentYAfterSettle[0]
	for i, y := range sentYAfterSettle {
		if math.Abs(float64(y-baseY)) > 1.5 {
			t.Fatalf("sent bubble drifted after landing (possible secondary transition replay): sample[%d]=%.2f base=%.2f", i, y, baseY)
		}
	}
}

// T2: Prose steer holds dispatching input until acceptance, runs 180ms handoff
// holding post-steer replies, marks afterToolFooter (300ms flight), and emits zero ListReveals.
func TestAuditMobileProseSteerHandoffAndAfterToolFooter(t *testing.T) {
	sid := "s-audit-prose-steer"
	detail := makeFilledAuditDetail(sid, 4, true)
	a, editor := newAuditMobileApp(sid, detail)

	const opID = "op-steer-prose"
	const steerText = "插入追问：请补充说明边界条件"
	const postReplyText = "好的，补充边界条件说明如下。"
	var sawSteerReveal bool

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, editor, ui.Element{}, firstSubmissionView{})
			if st := a.history[sid]; st != nil && len(st.Reveals()) > 0 {
				sawSteerReveal = true
			}
		})
	}, 390, 720)

	// Settle initial active turn so running-footer is observed by steerFooterHandoff.
	tester.Advance(300 * time.Millisecond)

	// 1. Local dispatching steer arrives before worker confirms.
	editor.sendScroll.begin(opID, a.model.ConnectionEpoch, ui.Rect{X: 24, Y: 620, W: 300, H: 40}, true, false)
	d := a.model.Details[sid]
	sentAt := time.Now()
	d.Items = append(d.Items, domain.Item{
		ID:     "input:" + opID,
		TurnID: "turn-4",
		Order:  d.History.Last + 1,
		Kind:   "user",
		Text:   steerText,
		Status: "dispatching",
		SentAt: &sentAt,
	})
	d.History.Last++
	a.model.Details[sid] = d
	a.Sync()

	tester.Frame()
	tester.Advance(32 * time.Millisecond)
	if tester.HasText(steerText) {
		t.Fatalf("dispatching prose steer should be held out of transcript until accepted")
	}
	if editor.sendScroll.started {
		t.Fatalf("sendScroll must not start flight while steer is still dispatching")
	}

	// 2. Worker accepts steer and immediately starts emitting a post-steer reply item.
	d = a.model.Details[sid]
	d.Items[len(d.Items)-1].Status = "sent"
	d.Items[len(d.Items)-1].Final = true
	d.Items = append(d.Items, domain.Item{
		ID:     "a-post-steer",
		TurnID: "turn-4",
		Order:  d.History.Last + 1,
		Kind:   "assistant",
		Text:   postReplyText,
		Final:  false,
	})
	d.History.Last++
	a.model.Details[sid] = d
	a.Sync()

	// During the 180ms prose handoff window, steer row & post-steer reply stay held.
	tester.Frame()
	tester.Advance(80 * time.Millisecond)
	if tester.HasText(steerText) {
		t.Fatalf("accepted prose steer should wait for 180ms footer handoff before entering")
	}
	if tester.HasText(postReplyText) {
		t.Fatalf("post-steer reply must be held during 180ms handoff")
	}
	if !editor.sendScroll.afterToolFooter {
		t.Fatalf("prose steer handoff should mark sendScroll.afterToolFooter=true")
	}
	wantDuration := mobileSteerScrollAnimation.Duration - mobileReplyFade
	if got := editor.sendScroll.animation().Duration; got != wantDuration {
		t.Fatalf("expected shortened post-handoff flight duration %v, got %v", wantDuration, got)
	}

	// After 180ms handoff finishes, steer mounts and starts flight cleanly.
	tester.Advance(140 * time.Millisecond)
	if !tester.HasText(steerText) {
		t.Fatalf("steered message should be visible after 180ms handoff completes")
	}
	// Finish flight and reply stream.
	tester.Advance(800 * time.Millisecond)
	if !tester.HasText(postReplyText) {
		t.Fatalf("post-steer reply should stream cleanly after handoff release, texts=%v", tester.Texts())
	}
	if sawSteerReveal {
		t.Fatalf("prose steer must not emit ListReveals for steer row or Receipt.BeforeInput")
	}
}

// T3: Tool-group steer runs toolOnly phased fade (0..90ms old tool status 1->0,
// 90..180ms new running footer 0->1) so two status dots are never visible simultaneously.
func TestAuditMobileToolGroupSteerToolOnlyPhasedFade(t *testing.T) {
	sid := "s-audit-tool-steer"
	now := time.Now().Add(-10 * time.Second)
	session := domain.Session{ID: sid, WorkspaceID: "work", ThreadID: "t1", Status: domain.ExecutionRunning}
	detail := domain.SessionDetail{
		Session:  session,
		Sequence: 1,
		History:  &domain.HistoryWindow{First: 1, Last: 2},
		Turns:    []domain.Turn{{ID: "turn-1", Status: domain.ExecutionRunning, StartedAt: &now}},
		Items: []domain.Item{
			{ID: "u-1", TurnID: "turn-1", Order: 1, Kind: "user", Text: "检查代码", Status: "sent", SentAt: &now, Final: true},
			{ID: "t-1", TurnID: "turn-1", Order: 2, Kind: "tool", Presentation: "files", Name: "读取 views_ios.go", Status: "running", ActivityOrder: 1},
		},
	}
	a, editor := newAuditMobileApp(sid, detail)

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, editor, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 720)

	tester.Advance(200 * time.Millisecond)

	// Trigger accepted same-turn steer after live tool group.
	const opID = "op-tool-steer"
	const steerText = "顺便检查 send_scroll_ios.go"
	editor.sendScroll.begin(opID, a.model.ConnectionEpoch, ui.Rect{X: 24, Y: 620, W: 300, H: 40}, true, false)
	d := a.model.Details[sid]
	sentAt := time.Now()
	d.Items = append(d.Items, domain.Item{
		ID:     "input:" + opID,
		TurnID: "turn-1",
		Order:  3,
		Kind:   "user",
		Text:   steerText,
		Status: "sent",
		SentAt: &sentAt,
		Final:  true,
	})
	d.History.Last = 3
	a.model.Details[sid] = d
	a.Sync()

	tester.Frame()
	if !tester.HasText(steerText) {
		t.Fatalf("toolOnly steer should mount immediately without 180ms hidden delay")
	}

	// Verify phased opacity curve: first half (32ms) outgoing>0 & incoming==0,
	// second half (128ms) outgoing==0 & incoming>0.
	h := &steerFooterHandoff{
		insertion: "input:" + opID,
		toolOnly:  true,
		tool:      &steerToolStatus{groupKey: "t-1", phase: "正在处理", started: &now},
	}
	var startClock time.Time
	var firstHalfOut, firstHalfIn float32 = -1, -1
	var secondHalfOut, secondHalfIn float32 = -1, -1
	probe := ui.NewTester(func() {
		c := ui.Current()
		startClock = c.Now()
		h.started = startClock
		ui.OnFrame(func(f ui.Frame) bool {
			elapsed := f.Now.Sub(startClock)
			if elapsed >= 30*time.Millisecond && elapsed <= 60*time.Millisecond && firstHalfOut < 0 {
				firstHalfOut = h.outgoingOpacity()
				firstHalfIn = h.incomingOpacity()
			}
			if elapsed >= 120*time.Millisecond && elapsed <= 150*time.Millisecond && secondHalfOut < 0 {
				secondHalfOut = h.outgoingOpacity()
				secondHalfIn = h.incomingOpacity()
			}
			return h.active(f.Now)
		})
	}, 100, 100)
	for i := 0; i < 12; i++ {
		probe.Advance(16 * time.Millisecond)
		probe.Frame()
	}
	if !(firstHalfOut > 0.1 && firstHalfIn == 0) {
		t.Fatalf("expected first half outgoing>0 & incoming==0, got out=%.3f in=%.3f", firstHalfOut, firstHalfIn)
	}
	if !(secondHalfOut == 0 && secondHalfIn > 0.1) {
		t.Fatalf("expected second half outgoing==0 & incoming>0, got out=%.3f in=%.3f", secondHalfOut, secondHalfIn)
	}

	tester.Advance(600 * time.Millisecond)
	if !tester.HasText(steerText) {
		t.Fatalf("steered message missing after toolOnly handoff settled")
	}
}

// T4: Rapid consecutive sends preserve the first flight inside sendScroll.previous
// and advance both flights independently to completion.
func TestAuditMobileRapidConsecutiveSendsPreviousQueue(t *testing.T) {
	var send mobileSendScroll
	m := app.NewModel()
	epoch := "epoch-1"
	m.ConnectionEpoch = epoch
	src := ui.Rect{X: 20, Y: 600, W: 280, H: 40}
	items := []domain.Item{
		{ID: "input:op-1", Kind: "user", Text: "第一条", Status: "sent", Final: true},
		{ID: "input:op-2", Kind: "user", Text: "第二条", Status: "sent", Final: true},
	}
	rows := []mobileclient.TranscriptRow{{First: 0, End: 1}, {First: 1, End: 2}}

	tester := ui.NewTester(func() {
		frame := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill))
		tick := send.ensureTick()
		ui.Effect(func() {
			tick.Get()
			if send.operation != "" {
				send.advance(frame)
			}
			send.advancePrevious(frame, m, items, rows, true)
		})
	}, 320, 480)

	// Start op-1 after tester's initial settle pass.
	send.begin("op-1", epoch, src, false, false)
	send.bumpTick()
	tester.Render()

	// Advance op-1 ~160ms (mid-flight).
	tester.Advance(160 * time.Millisecond)
	p1Mid := send.progress
	if p1Mid <= 0.05 || p1Mid >= 0.95 {
		t.Fatalf("expected op-1 mid-flight at 160ms, got progress=%.3f", p1Mid)
	}

	// Fire op-2 while op-1 is still flying.
	send.begin("op-2", epoch, src, false, false)
	send.bumpTick()
	tester.Render()

	prev := send.motionFor("input:op-1")
	cur := send.motionFor("input:op-2")
	if prev == nil || cur != &send {
		t.Fatalf("expected op-1 in previous queue and op-2 as current: prev=%v cur=%v", prev, cur)
	}

	// Advance another 160ms: both op-1 and op-2 should advance independently.
	tester.Advance(160 * time.Millisecond)
	if prev.progress <= p1Mid {
		t.Fatalf("previous flight op-1 did not advance: before=%.3f after=%.3f", p1Mid, prev.progress)
	}
	if cur.progress <= 0.05 || cur.progress >= 0.95 {
		t.Fatalf("current flight op-2 should be mid-flight: progress=%.3f", cur.progress)
	}

	// Advance 400ms more: op-1 should be pruned from previous and op-2 settled.
	tester.Advance(400 * time.Millisecond)
	if len(send.previous) != 0 {
		t.Fatalf("completed previous flights should be pruned, got %d remaining", len(send.previous))
	}
	if send.progress < 1 {
		t.Fatalf("current flight op-2 should settle to 1, got %.3f", send.progress)
	}
}

// T5: Independent mobileRowToolGap decouples tool-group spacing from user row transitions,
// and toolStopMotion smoothly reveals the interrupted footer after stopping a live tool group.
func TestAuditMobileToolGapAndToolStopMotion(t *testing.T) {
	sid := "s-audit-tool-stop"
	now := time.Now().Add(-15 * time.Second)
	session := domain.Session{ID: sid, WorkspaceID: "work", ThreadID: "t1", Status: domain.ExecutionRunning}
	detail := domain.SessionDetail{
		Session:  session,
		Sequence: 1,
		History:  &domain.HistoryWindow{First: 1, Last: 5},
		Turns: []domain.Turn{
			{ID: "turn-1", Status: domain.ExecutionRunning, StartedAt: &now},
		},
		Items: []domain.Item{
			{ID: "u-0", TurnID: "turn-0", Order: 1, Kind: "user", Text: "导入历史问题", Status: "sent", SentAt: &now, Final: true},
			{ID: "t-0", TurnID: "turn-0", Order: 2, Kind: "tool", Presentation: "files", Name: "读取 a.go", Status: "completed", Final: true, ActivityOrder: 1},
			{ID: "u-1", TurnID: "turn-1", Order: 3, Kind: "user", Text: "当前轮问题", Status: "sent", SentAt: &now, Final: true},
			{ID: "t-1", TurnID: "turn-1", Order: 4, Kind: "tool", Presentation: "files", Name: "执行测试", Status: "running", ActivityOrder: 1},
		},
	}
	a, editor := newAuditMobileApp(sid, detail)

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, editor, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 720)
	tester.Advance(200 * time.Millisecond)

	// Verify mobileRowToolGap is emitted between the tool group t-0 and following user message u-1.
	key := a.model.WorkKey(sid, "")
	tl := a.toolTimelines[key]
	if tl == nil {
		t.Fatalf("expected tool timeline to be initialized")
	}
	hasGapRow := false
	for _, row := range tl.cachedDisplay {
		if row.kind == mobileRowToolGap {
			hasGapRow = true
			break
		}
	}
	if !hasGapRow {
		t.Fatalf("expected an independent mobileRowToolGap row between tool group and following user message")
	}
	if tl.runningGroup == "" || tl.runningTurn != "turn-1" {
		t.Fatalf("expected runningGroup for turn-1 to be tracked, got group=%q turn=%q", tl.runningGroup, tl.runningTurn)
	}

	// Simulate user tapping Stop while tool group is running.
	a.sessionStops = map[app.WorkKey]*mobileSessionStop{
		key: {
			generation: a.model.ConversationGeneration(),
			thread:     session.ThreadID,
			turn:       "turn-1",
			toolGroup:  tl.runningGroup,
			items: map[string]domain.Item{
				"u-1": detail.Items[2],
				"t-1": detail.Items[3],
			},
		},
	}
	a.Sync()
	tester.Frame()
	if !tester.HasText("正在停止") {
		t.Fatalf("expected pending tool stop footer to display 正在停止, texts=%v", tester.Texts())
	}

	// Now worker completes interruption.
	d := a.model.Details[sid]
	d.Session.Status = domain.ExecutionInterrupted
	d.Turns[0].Status = domain.ExecutionInterrupted
	d.Items[3].Status = "interrupted"
	d.Items[3].Final = true
	a.model.Details[sid] = d
	a.model.Snapshot.Sessions[0] = d.Session
	delete(a.sessionStops, key)
	a.Sync()

	tester.Frame()
	tester.Advance(64 * time.Millisecond)
	if tl.toolStop == nil {
		t.Fatalf("expected toolStopMotion to be active mid-fade after tool group interruption")
	}
	tester.Advance(300 * time.Millisecond)
	if !tester.HasText("已停止") {
		t.Fatalf("expected interrupted footer 已停止 after toolStopMotion settles, texts=%v", tester.Texts())
	}
}

// T6: Multi-arrival queue motion tracks concurrent 360ms arrivals independently
// instead of snapping or overwriting the first arrival when a second item is queued.
func TestAuditMobileQueueMultiArrivalMotion(t *testing.T) {
	sid := "s-audit-queue"
	detail := makeFilledAuditDetail(sid, 2, true)
	a, editor := newAuditMobileApp(sid, detail)
	src := ui.Rect{X: 20, Y: 620, W: 300, H: 40}

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			req := a.queueRequest(sid)
			a.queue(nil, s, editor, req, false)
		})
	}, 390, 640)

	// Enqueue first item and deliver queue snapshot.
	editor.queueMotion.enqueue("op-q1", src)
	d := a.model.Details[sid]
	d.Queue = domain.QueueState{
		SessionID: sid,
		Revision:  1,
		Items: []domain.QueueItem{
			{ID: "qi-1", Input: domain.Submission{OperationID: "op-q1", Text: "第一条待发消息"}},
		},
	}
	a.model.Details[sid] = d
	a.Sync()

	tester.Frame()
	// Advance 96ms (~26% of 360ms).
	for i := 0; i < 6; i++ {
		tester.Advance(16 * time.Millisecond)
	}
	if editor.queueMotion.arrivalFor("op-q1") == nil {
		t.Fatalf("expected op-q1 arrival to still be active at 96ms of 360ms")
	}

	// Enqueue second item while first is still arriving.
	editor.queueMotion.enqueue("op-q2", src)
	d = a.model.Details[sid]
	d.Queue.Revision = 2
	d.Queue.Items = append(d.Queue.Items, domain.QueueItem{
		ID:    "qi-2",
		Input: domain.Submission{OperationID: "op-q2", Text: "第二条待发消息"},
	})
	a.model.Details[sid] = d
	a.Sync()

	tester.Frame()
	tester.Advance(64 * time.Millisecond)
	if editor.queueMotion.arrivalFor("op-q1") == nil || editor.queueMotion.arrivalFor("op-q2") == nil {
		t.Fatalf("expected both op-q1 and op-q2 arrivals active concurrently: len=%d", len(editor.queueMotion.arrivals))
	}

	// Advance 400ms more: both arrivals should settle and clear cleanly.
	tester.Advance(400 * time.Millisecond)
	if len(editor.queueMotion.arrivals) != 0 {
		t.Fatalf("expected all queue arrivals to finish and clear after 360ms, got %d remaining", len(editor.queueMotion.arrivals))
	}
	if !tester.HasText("第一条待发消息") || !tester.HasText("第二条待发消息") {
		t.Fatalf("expected both queued items visible after arrival settles, texts=%v", tester.Texts())
	}
}

func TestMobileManualQueueSendLiftsTheRowBeforeReceiptWithoutReplaying(t *testing.T) {
	const sid, text = "manual-queue", "现在发送这条待发消息"
	detail := makeFilledAuditDetail(sid, 2, true)
	entry := domain.QueueItem{ID: "queue-entry", Input: domain.Submission{OperationID: "queue-input", Text: text}}
	detail.Queue = domain.QueueState{SessionID: sid, Revision: 1, Items: []domain.QueueItem{entry}}
	a, draft := newAuditMobileApp(sid, detail)
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.conversationBody(nil, a.session(), a.model.Details[sid], nil, draft, false, firstSubmissionView{})
		})
	}, 390, 720)
	tester.Advance(200 * time.Millisecond)
	if source := draft.queueMotion.sources[entry.Input.OperationID]; source.bounds.W <= 0 {
		t.Fatalf("visible queue row did not record its origin: %+v", source)
	}

	turn := detail.Turns[len(detail.Turns)-1].ID
	draft.queueMotion.beginManual(entry, detail.Queue.Revision, turn, a.model.ConversationGeneration(), &draft.sendScroll)
	tester.Frame()
	for range 10 {
		tester.Advance(16 * time.Millisecond)
	}
	itemID := "input:" + entry.Input.OperationID
	if !draft.sendScroll.flying(itemID) || draft.sendScroll.bubbleDuration == 0 {
		t.Fatal("the queued message must lift from its measured source before the worker replies")
	}
	if a.history[sid].EndOverlayRelease() <= 0 {
		t.Fatal("the sole queue row must release the dock height during the same flight")
	}
	if _, exists := draft.queueMotion.sources[entry.Input.OperationID]; exists {
		t.Fatal("the pending worker queue must not recreate an already lifted source")
	}
	if len(a.model.Details[sid].Queue.Items) != 1 {
		t.Fatal("the first frame must leave the authoritative queue intact")
	}

	tester.Advance(3 * time.Second)
	local := *draft.queueMotion.manualInput(a.model.ConversationGeneration(), detail.Items)
	local.Status = "sent"
	local.Order = detail.Items[len(detail.Items)-1].Order + 1
	detail.Items = append(detail.Items, local)
	detail.History.Last = local.Order
	a.model.Details[sid] = detail
	a.Sync()
	tester.Frame()
	if draft.sendScroll.flying(itemID) || draft.sendScroll.operation != "" || draft.queueMotion.manual != nil {
		t.Fatal("the authoritative item replayed a settled flight")
	}
	if !tester.HasText(text) {
		t.Fatal("the authoritative item should take over the visible message")
	}
}

func TestMobileQueueSendShowsTheWorkerRestoredRowAfterFailure(t *testing.T) {
	entry := domain.QueueItem{ID: "queued", Input: domain.Submission{OperationID: "send"}}
	queue := domain.QueueState{SessionID: "session", Revision: 2, Items: []domain.QueueItem{entry}}
	var motion mobileQueueMotion
	var send mobileSendScroll
	rev := ui.NewSignal(0)
	tester := ui.NewTester(func() {
		motionRev := motion.rev()
		ui.Effect(func() {
			rev.Get()
			motionRev.Get()
			motion.observe(queue, nil, "journal", &send, true)
		})
	}, 390, 720)
	motion.beginManual(entry, queue.Revision, "", "journal", &send)
	tester.Frame()
	if shown := motion.projectQueue(queue.SessionID, queue); len(shown.Items) != 0 {
		t.Fatal("the queue must release the locally dispatched row")
	}
	queue.Items[0].State = domain.QueueItemFailed
	queue.Revision++
	rev.Set(rev.Peek() + 1)
	tester.Frame()
	if shown := motion.projectQueue(queue.SessionID, queue); len(shown.Items) != 1 || motion.manual != nil || send.operation != "" {
		t.Fatalf("the worker's failed queue row must become visible again: %+v", shown.Items)
	}
}

// T7: Queued items that auto-dispatch while the reader is at the bottom scroll to
// the end smoothly, matching macOS send_motion.go (!s.queued || list.AtEnd()).
func TestAuditMobileAutoQueuedDispatchScrollsAtBottom(t *testing.T) {
	sid := "s-audit-auto-dispatch"
	detail := makeFilledAuditDetail(sid, 12, false)
	a, editor := newAuditMobileApp(sid, detail)

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, editor, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 260)
	tester.Advance(200 * time.Millisecond)

	list := a.history[sid]
	if list == nil || !list.AtEnd() {
		t.Fatalf("expected initial transcript list to sit at end")
	}

	// Simulate an auto-dispatched queued item entering the transcript while at bottom.
	now := time.Now()
	d := a.model.Details[sid]
	d.Sequence++
	d.Items = append(d.Items, domain.Item{
		ID:     "input:op-auto-1",
		TurnID: "turn-auto",
		Order:  int64(len(d.Items) + 1),
		Kind:   "user",
		Text:   "自动派发的待发消息\n第二行\n第三行\n第四行",
		Status: "sent",
		SentAt: &now,
		Final:  true,
	})
	d.History.Last = d.Items[len(d.Items)-1].Order
	a.model.Details[sid] = d

	src := ui.Rect{X: 20, Y: 520, W: 300, H: 40}
	if editor.queueMotion.sources == nil {
		editor.queueMotion.sources = make(map[string]mobileQueueSource)
	}
	editor.queueMotion.sources["op-auto-1"] = mobileQueueSource{
		bounds: src,
	}
	editor.sendScroll.begin("op-auto-1", a.model.ConnectionEpoch, src, false, true)

	tester.Frame()
	tester.Advance(600 * time.Millisecond)
	if !list.AtEnd() {
		t.Fatalf("expected list to remain at end after auto-dispatched queued message settles")
	}
}

// T8: Enqueue projects a provisional queued item immediately before worker confirmation,
// holds composerHeightUntil for 360ms, and matches worker QueueItem.ID == operationID
// even when worker assigns a fresh dispatch Input.OperationID.
func TestAuditMobileQueueProvisionalProjectionAndWorkerIDMatch(t *testing.T) {
	sid := "s-audit-provisional-queue"
	detail := makeFilledAuditDetail(sid, 2, true)
	a, editor := newAuditMobileApp(sid, detail)
	src := ui.Rect{X: 20, Y: 620, W: 300, H: 40}

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			req := a.queueRequest(sid)
			a.queue(nil, s, editor, req, false)
		})
	}, 390, 640)

	// Project locally before worker snapshot arrives.
	sub := domain.Submission{OperationID: "op-enqueue-1", Text: "即时投影的待发消息"}
	if a.model.Pending == nil {
		a.model.Pending = make(map[string]domain.Submission)
	}
	a.model.Pending[sub.OperationID] = sub
	arr := editor.queueMotion.enqueueSubmission(sub, src)
	if arr == nil || !arr.provisional {
		t.Fatalf("expected provisional arrival to be recorded immediately")
	}

	tester.Frame()
	if !tester.HasText("即时投影的待发消息") {
		t.Fatalf("expected provisional queued item to render before worker snapshot, texts=%v", tester.Texts())
	}
	if editor.queueMotion.composerHeightUntil.IsZero() {
		t.Fatalf("expected composerHeightUntil to be held during queue arrival")
	}

	tester.Advance(80 * time.Millisecond)
	startedBefore := arr.started

	// Worker confirms with QueueItem{ID: "op-enqueue-1", Input: Submission{OperationID: "dispatch-new-id"}}.
	d := a.model.Details[sid]
	d.Queue = domain.QueueState{
		SessionID: sid,
		Revision:  1,
		Items: []domain.QueueItem{
			{ID: "op-enqueue-1", Input: domain.Submission{OperationID: "dispatch-new-id", Text: "即时投影的待发消息"}},
		},
	}
	a.model.Details[sid] = d
	delete(a.model.Pending, sub.OperationID)
	arr.confirmed = true
	arr.provisional = false
	a.Sync()

	tester.Frame()
	matched := editor.queueMotion.arrivalForItem(d.Queue.Items[0])
	if matched == nil {
		t.Fatalf("expected worker-confirmed queue item to match arrival by QueueItem.ID")
	}
	if !matched.started.Equal(startedBefore) {
		t.Fatalf("expected arrival animation start to remain continuous across worker confirmation")
	}

	tester.Advance(360 * time.Millisecond)
	if len(editor.queueMotion.arrivals) != 0 {
		t.Fatalf("expected arrival to finish cleanly after 360ms, got %d remaining", len(editor.queueMotion.arrivals))
	}
}

func TestMobileQueueContextPreviewAndCompactHeader(t *testing.T) {
	sid := "s-queue-preview"
	detail := makeFilledAuditDetail(sid, 1, true)
	fullText := "第一行完整待发消息内容\n第二行详细补充说明，确保长按预览能看到全文而不是被单行截断"
	detail.Queue = domain.QueueState{
		SessionID: sid,
		Revision:  3,
		Items: []domain.QueueItem{
			{
				ID: "qi-full",
				Input: domain.Submission{
					OperationID: "op-full",
					Text:        fullText,
					Attachments: []domain.Attachment{{Name: "report.pdf"}},
				},
			},
		},
	}
	a, editor := newAuditMobileApp(sid, detail)

	var menu mobileContextMenu
	defer menu.cancelPending()
	tester := ui.NewTester(func() {
		menu.drawQueues(a, nil)
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			req := a.queueRequest(sid)
			a.queue(nil, s, editor, req, false)
		})
	}, 390, 640)
	tester.Advance(time.Second)

	headerRect, ok := tester.Find("待发队列 · 1 条")
	if !ok {
		t.Fatalf("missing queue header, texts=%v", tester.Texts())
	}
	listRect, ok := tester.Find("待发消息列表")
	if !ok {
		t.Fatal("missing queue item list")
	}
	headerBand := listRect.Y - headerRect.Y
	if headerBand > 26 {
		t.Fatalf("queue header is taller than expected compact band: header=%v list=%v band=%g", headerRect, listRect, headerBand)
	}

	if len(menu.lastRows) != 1 {
		t.Fatalf("expected 1 context menu row for queued item, got %v", menu.lastRows)
	}
	row := menu.lastRows[0]
	if row.Message == nil || row.Message.Text != fullText {
		t.Fatalf("context preview message text = %+v, want full text %q", row.Message, fullText)
	}
	if len(row.Message.Attachments) != 1 || row.Message.Attachments[0] != "report.pdf" {
		t.Fatalf("context preview attachments = %v, want [report.pdf]", row.Message.Attachments)
	}

	// Clicking / pressing down must not open a MyGo popup menu on touch-down;
	// otherwise it cancels UIKit's UIContextMenuInteraction long-press preview.
	if err := tester.Click("第一行完整待发消息内容 第二行详细补充说明，确保长按预览能看到全文而不是被单行截断"); err != nil {
		t.Fatal(err)
	}
	if items := tester.Menu(); len(items) != 0 {
		t.Fatalf("queued item opened a touch-down popup menu %v instead of deferring to UIContextMenuInteraction", items)
	}
}

// T9: Live tool group expand while following end keeps bottom-follow active with FromEnd=true;
// folded completed tool group expand schedules pendingReveal and applies KeepRowRevealWithinContent.
func TestAuditMobileToolDisclosureLiveFollowAndClampedReveal(t *testing.T) {
	sid := "s-audit-tool-disclosure"
	now := time.Now().Add(-20 * time.Second)
	session := domain.Session{ID: sid, WorkspaceID: "work", ThreadID: "t1", Status: domain.ExecutionRunning}
	detail := domain.SessionDetail{
		Session:  session,
		Sequence: 1,
		History:  &domain.HistoryWindow{First: 1, Last: 6},
		Turns: []domain.Turn{
			{ID: "turn-0", Status: domain.ExecutionCompleted, StartedAt: &now},
			{ID: "turn-1", Status: domain.ExecutionRunning, StartedAt: &now},
		},
		Items: []domain.Item{
			{ID: "u-0", TurnID: "turn-0", Order: 1, Kind: "user", Text: "历史问题", Status: "sent", SentAt: &now, Final: true},
			{ID: "t-0a", TurnID: "turn-0", Order: 2, Kind: "tool", Presentation: "files", Name: "读取 a.go", Status: "completed", Final: true, ActivityOrder: 1},
			{ID: "t-0b", TurnID: "turn-0", Order: 3, Kind: "tool", Presentation: "files", Name: "读取 b.go", Status: "completed", Final: true, ActivityOrder: 2},
			{ID: "a-0", TurnID: "turn-0", Order: 4, Kind: "assistant", Text: "第一轮完成。", Status: "completed", Final: true},
			{ID: "u-1", TurnID: "turn-1", Order: 5, Kind: "user", Text: "运行中问题", Status: "sent", SentAt: &now, Final: true},
			{ID: "t-1a", TurnID: "turn-1", Order: 6, Kind: "tool", Presentation: "files", Name: "执行构建", Status: "running", ActivityOrder: 1},
		},
	}
	a, editor := newAuditMobileApp(sid, detail)
	a.model.Preferences.CollapseLatestTools = false

	var latestShown bool
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			latest := a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, editor, ui.Element{}, firstSubmissionView{})
			latestShown = latest != nil
		})
	}, 390, 272) // Include the 12 pt reserved below the live indicator to keep the previous heading tappable.
	tester.Advance(200 * time.Millisecond)

	key := a.model.WorkKey(sid, "")
	tl := a.toolTimelines[key]
	list := a.history[sid]
	if tl == nil || list == nil {
		t.Fatalf("expected timeline and list state to be initialized")
	}
	if !list.FollowingEnd() {
		t.Fatalf("expected list to follow end initially")
	}

	// Collapsing and re-expanding the live bottom group while following end must
	// both animate with fromEnd=true, keep FollowingEnd/AtEnd active, and never
	// flash the return-to-latest pill.
	liveKey := tl.runningGroup
	if liveKey == "" {
		t.Fatalf("expected live running tool group key")
	}
	for _, phase := range []string{"collapse", "expand"} {
		if err := tester.Click("1 次工具调用"); err != nil {
			t.Fatalf("%s live tool group heading: %v", phase, err)
		}
		m := tl.motions[liveKey]
		if m == nil || !m.fromEnd {
			t.Fatalf("expected live group %s at bottom to animate with fromEnd=true, got %+v", phase, m)
		}
		if tl.pendingReveal != nil {
			t.Fatalf("expected live bottom-follow %s not to schedule clamped pendingReveal", phase)
		}
		for frame := 0; frame < 20; frame++ {
			if tester.HasText("最新消息") {
				t.Fatalf("live group %s frame %d flashed return-to-latest (atEnd=%t following=%t)", phase, frame, list.AtEnd(), list.FollowingEnd())
			}
			if !list.FollowingEnd() || !list.AtEnd() {
				t.Fatalf("live group %s frame %d lost bottom pin (atEnd=%t following=%t)", phase, frame, list.AtEnd(), list.FollowingEnd())
			}
			tester.Advance(time.Second / 60)
		}
	}

	// Expanding the folded completed group must schedule and consume pendingReveal on layout.
	if err := tester.Click("2 次工具调用"); err != nil {
		t.Fatalf("click completed tool group heading: %v", err)
	}
	if tl.pendingReveal != nil {
		t.Fatalf("expected pendingReveal to be consumed by applyPendingToolReveal during layout")
	}
	tester.Advance(300 * time.Millisecond)
	_ = latestShown
	if !tester.HasText("读取 a.go") || !tester.HasText("读取 b.go") {
		t.Fatalf("expected completed tool group items to be visible after expand, texts=%v", tester.Texts())
	}
}

// T10: When the first live open tool group arrives replacing a reply footer,
// keepStatus is set and revealEvents reveals heading and tool items in parallel
// while leaving the trailing status row unclipped.
func TestAuditMobileFirstToolArrivalFromReplyFooterKeepsStatusUnclipped(t *testing.T) {
	sid := "s-audit-first-tool"
	now := time.Now().Add(-5 * time.Second)
	session := domain.Session{ID: sid, WorkspaceID: "work", ThreadID: "t1", Status: domain.ExecutionRunning}
	detail := domain.SessionDetail{
		Session:  session,
		Sequence: 1,
		History:  &domain.HistoryWindow{First: 1, Last: 1},
		Turns: []domain.Turn{
			{ID: "turn-1", Status: domain.ExecutionRunning, StartedAt: &now},
		},
		Items: []domain.Item{
			{ID: "u-1", TurnID: "turn-1", Order: 1, Kind: "user", Text: "检查一下代码", Status: "sent", SentAt: &now, Final: true},
		},
	}
	a, editor := newAuditMobileApp(sid, detail)
	a.model.Preferences.CollapseLatestTools = false

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, editor, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 260)
	tester.Advance(200 * time.Millisecond)

	key := a.model.WorkKey(sid, "")
	tl := a.toolTimelines[key]
	if tl == nil || tl.activeTurn != "turn-1" || tl.runningGroup != "" {
		t.Fatalf("expected turn-1 active on reply footer before first tool arrives, got %+v", tl)
	}

	// Deliver first live tool item for turn-1.
	d := a.model.Details[sid]
	a.model.Sequence = d.Sequence + 1
	history := *d.History
	history.LiveSequence = a.model.Sequence
	d.History = &history
	d.Items = append(d.Items, domain.Item{
		ID:            "t-1",
		TurnID:        "turn-1",
		Order:         2,
		Kind:          "tool",
		Presentation:  "files",
		Name:          "读取 main.go",
		Status:        "running",
		ActivityOrder: 1,
	})
	d.History.Last = 2
	a.model.Details[sid] = d
	a.Sync()

	tester.Render()
	if !tl.keepStatus[tl.runningGroup] {
		t.Fatalf("expected keepStatus=true for first live tool group arriving from reply footer")
	}
	list := a.history[sid]
	if list == nil || len(list.Reveals()) < 2 {
		t.Fatalf("expected split heading + tool-item reveals while leaving status row unclipped, got %+v", list.Reveals())
	}
}

// T11: Weak-network send keeps the provisional user message visible after the
// 480ms flight and 60ms settle grace finish while awaiting worker receipt, across
// RPC confirmation before journal delivery, and cleans up on rejection or handoff.
func TestAuditMobileWeakNetworkSendKeepsProvisionalMessageUntilReceipt(t *testing.T) {
	sid := "s-audit-weak-send"
	detail := makeFilledAuditDetail(sid, 4, false)
	a, editor := newAuditMobileApp(sid, detail)

	const opID = "op-weak-send-1"
	const sentText = "弱网下发送的消息不能在动画结束后消失"
	var replayedEntrance bool

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, editor, ui.Element{}, firstSubmissionView{})
			a.drawComposer(nil, s, editor, false, false)
			list := a.history[sid]
			for _, reveal := range list.Reveals() {
				for index := reveal.First; index < reveal.End; index++ {
					if list.Key(index) == "input:"+opID {
						replayedEntrance = true
					}
				}
			}
		})
	}, 390, 720)
	tester.Advance(200 * time.Millisecond)

	editor.sendScroll.begin(opID, a.model.ConnectionEpoch, ui.Rect{X: 24, Y: 620, W: 300, H: 44}, false, false)
	editor.sendScroll.setProvisional(&domain.Item{
		ID:     "input:" + opID,
		Kind:   "user",
		Text:   sentText,
		Status: "dispatching",
		Final:  true,
	}, a.model.ConnectionEpoch)
	a.model.Pending[opID] = domain.Submission{
		OperationID: opID,
		WorkspaceID: "work",
		SessionID:   sid,
		Text:        sentText,
	}
	a.Sync()
	tester.Frame()

	// Run well past the 480ms flight + 60ms settle grace (2.5 seconds) with NO worker ack yet.
	for step := 0; step < 50; step++ {
		tester.Advance(50 * time.Millisecond)
		if !tester.HasText(sentText) {
			t.Fatalf("provisional sent message disappeared at %dms while still pending (texts=%v)", (step+1)*50, tester.Texts())
		}
		if !tester.HasText("正在发送") {
			t.Fatalf("expected 正在发送 caption to remain visible at %dms (texts=%v)", (step+1)*50, tester.Texts())
		}
	}
	if editor.sendScroll.operation != "" {
		t.Fatalf("expected ephemeral flight motion to have finished after 2.5s, got operation=%q", editor.sendScroll.operation)
	}
	if editor.sendScroll.provisional == nil {
		t.Fatalf("expected provisional item to remain retained independently of finished flight")
	}

	// Simulate RPC confirmation arriving 600ms before the event stream delivers the item.
	delete(a.model.Pending, opID)
	a.model.Resolved[opID] = true
	a.Sync()
	tester.Frame()
	for step := 0; step < 12; step++ {
		tester.Advance(50 * time.Millisecond)
		if !tester.HasText(sentText) {
			t.Fatalf("provisional message vanished between RPC confirmation and journal arrival at step %d", step)
		}
		if !tester.HasText("进行中") {
			t.Fatalf("expected 进行中 caption while awaiting journal after RPC confirmation at step %d", step)
		}
	}

	// Now worker delivers the authoritative item and active turn.
	before, visible := tester.Find(sentText)
	if !visible {
		t.Fatal("expected the provisional message to be visible before the handoff")
	}
	d := a.model.Details[sid]
	sentAt := time.Now()
	d.Session.Status = domain.ExecutionRunning
	d.Turns = append(d.Turns, domain.Turn{ID: "turn-5", Status: domain.ExecutionRunning, StartedAt: &sentAt})
	d.Items = append(d.Items, domain.Item{
		ID:     "input:" + opID,
		TurnID: "turn-5",
		Order:  d.History.Last + 1,
		Kind:   "user",
		Text:   sentText,
		Status: "sent",
		SentAt: &sentAt,
		Final:  true,
	})
	d.History.Last++
	a.model.Details[sid] = d
	a.model.Snapshot.Sessions[0] = d.Session
	a.Sync()

	tester.Frame()
	if replayedEntrance {
		t.Fatal("the already visible message replayed its row entrance on journal handoff")
	}
	after, visible := tester.Find(sentText)
	if !visible || math.Abs(float64(after.X-before.X)) > 1 || math.Abs(float64(after.Y-before.Y)) > 1 {
		t.Fatalf("authoritative message moved during handoff: before=%+v after=%+v", before, after)
	}
	if editor.sendScroll.provisional != nil {
		t.Fatalf("provisional item should clear once authoritative item is present")
	}
}

// T12: Strong-network CompleteInput -> turn.started gap keeps the progress row
// continuously mounted and keeps the composer send button from flashing back to
// a disabled send arrow before session.Status becomes active.
func TestAuditMobileStrongNetworkCompleteInputToTurnStartedNoFlicker(t *testing.T) {
	sid := "s-audit-strong-gap"
	detail := makeFilledAuditDetail(sid, 3, false)
	a, editor := newAuditMobileApp(sid, detail)

	const opID = "op-strong-gap-1"
	const sentText = "强网下回执早于 turn.started 不能闪烁"

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, editor, ui.Element{}, firstSubmissionView{})
			a.drawComposer(nil, s, editor, false, false)
		})
	}, 390, 720)
	tester.Advance(200 * time.Millisecond)

	editor.sendScroll.begin(opID, a.model.ConnectionEpoch, ui.Rect{X: 24, Y: 620, W: 300, H: 44}, false, false)
	editor.sendScroll.setProvisional(&domain.Item{
		ID:     "input:" + opID,
		Kind:   "user",
		Text:   sentText,
		Status: "dispatching",
		Final:  true,
	}, a.model.ConnectionEpoch)
	a.model.Pending[opID] = domain.Submission{OperationID: opID, WorkspaceID: "work", SessionID: sid, Text: sentText}
	a.Sync()

	tester.Frame()
	if !tester.HasText("正在发送") {
		t.Fatalf("expected initial 正在发送 caption")
	}

	// Stage 1: CompleteInput commits item.Status="sent" with TurnID="turn-4" and
	// resolves Pending BEFORE turn.started adds turn-4 to detail.Turns and BEFORE
	// session.Status flips from completed to running.
	d := a.model.Details[sid]
	sentAt := time.Now()
	d.Items = append(d.Items, domain.Item{
		ID:     "input:" + opID,
		TurnID: "turn-4",
		Order:  d.History.Last + 1,
		Kind:   "user",
		Text:   sentText,
		Status: "sent",
		SentAt: &sentAt,
		Final:  true,
	})
	d.History.Last++
	a.model.Details[sid] = d
	delete(a.model.Pending, opID)
	a.model.Resolved[opID] = true
	a.Sync()

	tester.Frame()
	if !tester.HasText("进行中") {
		t.Fatalf("progress row must stay mounted with 进行中 during CompleteInput->turn.started gap, texts=%v", tester.Texts())
	}
	if !editor.sendScroll.awaitingTurn {
		t.Fatalf("expected awaitingTurn=true while session.Status is not yet active and turn-4 is not yet in detail.Turns")
	}

	// Stage 2: turn.started arrives and session.Status flips to running.
	d = a.model.Details[sid]
	d.Session.Status = domain.ExecutionRunning
	d.Turns = append(d.Turns, domain.Turn{ID: "turn-4", Status: domain.ExecutionRunning, StartedAt: &sentAt})
	a.model.Details[sid] = d
	a.model.Snapshot.Sessions[0] = d.Session
	a.Sync()

	tester.Frame()
	if !tester.HasText("进行中") {
		t.Fatalf("progress row must transition seamlessly into live turn-4 progress, texts=%v", tester.Texts())
	}
	if editor.sendScroll.awaitingTurn {
		t.Fatalf("expected awaitingTurn=false once turn-4 is present in detail.Turns")
	}
}

// T13: Weak-network steer survives >15s pending without losing its flight motion,
// hides the composer placeholder before ack, and survives a >180ms confirmation->journal gap.
func TestAuditMobileWeakNetworkSteerSurvivesSlowAckAndHidesPlaceholder(t *testing.T) {
	sid := "s-audit-weak-steer"
	detail := makeFilledAuditDetail(sid, 3, true)
	a, editor := newAuditMobileApp(sid, detail)

	const opID = "op-weak-steer-1"
	const steerText = "弱网下的插话消息"

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, editor, ui.Element{}, firstSubmissionView{})
			a.drawComposer(nil, s, editor, false, false)
		})
	}, 390, 720)
	tester.Advance(200 * time.Millisecond)

	editor.sendScroll.begin(opID, a.model.ConnectionEpoch, ui.Rect{X: 24, Y: 620, W: 300, H: 44}, true, false)
	a.model.Pending[opID] = domain.Submission{OperationID: opID, WorkspaceID: "work", SessionID: sid, Text: steerText}
	a.Sync()

	tester.Frame()
	if !editor.sendScroll.hidingPlaceholder() {
		t.Fatalf("expected steer awaiting ack to hide composer placeholder")
	}

	// Simulate 20 seconds of slow weak-network ack while Pending is active.
	tester.Advance(20 * time.Second)
	tester.Frame()
	if editor.sendScroll.operation != opID {
		t.Fatalf("expected pending steer motion to survive >15s while Pending is active, got operation=%q", editor.sendScroll.operation)
	}

	// RPC confirms 500ms before journal item arrives (previously wiped after 180ms).
	delete(a.model.Pending, opID)
	a.model.Resolved[opID] = true
	a.Sync()
	tester.Frame()
	tester.Advance(500 * time.Millisecond)
	tester.Frame()
	if editor.sendScroll.operation != opID {
		t.Fatalf("expected confirmed steer motion to survive 500ms receipt-before-journal gap, got operation=%q", editor.sendScroll.operation)
	}

	// Journal delivers the accepted steer item -> after the 180ms reply footer
	// handoff finishes, steer flight starts and completes cleanly.
	d := a.model.Details[sid]
	now := time.Now()
	d.Items = append(d.Items, domain.Item{
		ID:     "input:" + opID,
		TurnID: "turn-3",
		Order:  d.History.Last + 1,
		Kind:   "user",
		Text:   steerText,
		Status: "sent",
		SentAt: &now,
		Final:  true,
	})
	d.History.Last++
	a.model.Details[sid] = d
	a.Sync()

	tester.Frame()
	tester.Advance(mobileReplyFade + 32*time.Millisecond)
	if !editor.sendScroll.started {
		t.Fatalf("expected steer flight to start once reply footer handoff completes")
	}
	tester.Advance(600 * time.Millisecond)
	if editor.sendScroll.operation != "" {
		t.Fatalf("expected steer flight to finish cleanly after settle grace, got operation=%q", editor.sendScroll.operation)
	}
	if editor.sendScroll.hidingPlaceholder() {
		t.Fatalf("expected composer placeholder to restore after steer finishes")
	}
}

// T14: First submission stamps a non-zero began clock, survives slow ack >15s while
// Pending, and respects the settle grace before clearing a.newSessionSend.
func TestAuditMobileFirstSubmissionSlowAckAndTimestamp(t *testing.T) {
	sid := "s-audit-first"
	detail := makeFilledAuditDetail(sid, 1, false)
	a, editor := newAuditMobileApp(sid, detail)

	const opID = "op-first-1"
	const text = "新会话首条慢回执消息"
	sub := domain.Submission{OperationID: opID, WorkspaceID: "work", Text: text}
	a.model.Pending[opID] = sub
	a.newSessionSend = &mobileFirstSubmission{
		mobileSendScroll: mobileSendScroll{
			operation: opID,
			epoch:     a.model.ConnectionEpoch,
			workspace: "work",
			source:    ui.Rect{X: 24, Y: 620, W: 300, H: 44},
		},
		input: sub,
		list:  *newMobileTranscriptList(),
	}

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			d := a.model.Details[s.ID]
			a.renderTranscript(nil, s, d, true, nil, nil, editor, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 720)

	tester.Frame()
	if a.newSessionSend == nil || a.newSessionSend.began.IsZero() {
		t.Fatalf("expected first submission began timestamp to be initialized lazily when zero")
	}
	tester.Advance(20 * time.Second)
	tester.Frame()
	if a.newSessionSend == nil {
		t.Fatalf("expected pending first submission to survive >15s slow ack")
	}
}

// T16: Send bubble retains From/Lift for the 60ms settle grace when mounted
// during flight, syncs bubbleDuration to remaining flight time on late mount,
// and never starts a late flight if it never mounted while progress < 1.
func TestAuditMobileSendBubbleSettleGraceAndLateMountDuration(t *testing.T) {
	var s mobileSendScroll
	s.begin("op-grace", "epoch-1", ui.Rect{X: 20, Y: 600, W: 280, H: 44}, false, false)
	s.started = true
	s.elapsed = 0.5
	s.progress = 0.7

	if !s.bubbleActive("input:op-grace") {
		t.Fatalf("expected bubbleActive=true while progress < 1")
	}

	// Late mount at elapsed=0.5 should compute ~240ms remaining duration.
	tester := ui.NewTester(func() {
		b := ui.Column().Style(style.Width(100), style.Height(40))
		s.bubble(b, "input:op-grace")
	}, 390, 720)
	tester.Frame()
	if s.bubbleDuration < 200*time.Millisecond || s.bubbleDuration > 280*time.Millisecond {
		t.Fatalf("expected late-mounted bubbleDuration near 240ms, got %v", s.bubbleDuration)
	}

	// Once progress reaches 1, bubbleActive stays true during the 60ms settle grace
	// while flying() is already false, and settled() flips true after 60ms.
	now := time.Now()
	s.progress = 1
	s.settledAt = now
	if s.flying("input:op-grace") {
		t.Fatalf("expected flying() to be false once progress == 1")
	}
	if !s.bubbleActive("input:op-grace") {
		t.Fatalf("expected bubbleActive() to stay true during 60ms settle grace")
	}
	if s.settled(now.Add(30 * time.Millisecond)) {
		t.Fatalf("expected settled()=false at 30ms into settle grace")
	}
	if !s.settled(now.Add(mobileSendSettleGrace)) {
		t.Fatalf("expected settled()=true after 60ms settle grace")
	}

	// If a row never mounted while flying (bubbleDuration == 0), bubbleActive must
	// be false at progress == 1 so it never starts a bogus late flight.
	var unmounted mobileSendScroll
	unmounted.begin("op-unmounted", "epoch-1", ui.Rect{X: 20, Y: 600, W: 280, H: 44}, false, false)
	unmounted.started = true
	unmounted.progress = 1
	if unmounted.bubbleActive("input:op-unmounted") {
		t.Fatalf("expected unmounted row with progress == 1 not to activate bubble transition")
	}
	if !unmounted.settled(now) {
		t.Fatalf("expected unmounted row with progress == 1 to settle immediately")
	}
}

// T15: History visual clears on weak-network reconnect (ConnectionEpoch change)
// even after visual.sent == true, preventing permanently wedged suffix hiding.
func TestAuditMobileHistoryVisualClearsOnReconnectEpoch(t *testing.T) {
	sid := "s-audit-history-epoch"
	detail := makeFilledAuditDetail(sid, 2, false)
	a, _ := newAuditMobileApp(sid, detail)

	key := a.model.WorkKey(sid, "")
	req := a.historyRequest(key)
	req.busy = true
	req.visual = &mobileHistoryVisual{
		input:  domain.HistoryChange{OperationID: "op-hist-1", SessionID: sid, Restart: true, ItemID: "u-2"},
		epoch:  "epoch-1",
		suffix: map[string]bool{"turn-2": true},
		sent:   true,
	}

	// Same epoch: visual remains active while request is in flight.
	if _, vis := a.historyVisualDetail(detail, sid); vis == nil {
		t.Fatalf("expected history visual to stay active on same connection epoch")
	}

	// Weak-network reconnect advances ConnectionEpoch -> visual must clear.
	a.model.ConnectionEpoch = "epoch-2"
	if _, vis := a.historyVisualDetail(detail, sid); vis != nil {
		t.Fatalf("expected history visual to clear after ConnectionEpoch change")
	}
	if req.visual != nil {
		t.Fatalf("expected req.visual to be cleared on epoch mismatch")
	}
}
