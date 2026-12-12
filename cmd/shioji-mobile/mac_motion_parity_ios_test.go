package main

import (
	"fmt"
	"image"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func TestMobileToolToProseHandoffReclaimsSlotAfterFade(t *testing.T) {
	tl := &mobileToolTimeline{
		runningGroup: "group:1",
		runningTurn:  "t1",
		rowBounds: map[any]ui.Rect{
			"group:1": {X: 16, Y: 120, W: 320, H: 20},
		},
	}
	groups := map[int]mobileclient.ToolGroup{
		0: {Key: "group:1", Count: 2, Live: true},
	}
	foldedOwner := conversationui.IndicatorOwner{Kind: conversationui.IndicatorOwnerFoldedTool, Key: "group:1"}
	stage := ui.NewSignal(0)
	var startedAt time.Time
	tester := ui.NewTester(func() {
		c := ui.Current()
		ui.Effect(func() {
			switch stage.Get() {
			case 0:
				// Folded live tool group owns live status (no prose yet).
				tl.syncProgressHandoff("group:1", "t1", "t1", foldedOwner, groups, true, "", false, true)
			case 1:
				// Assistant prose arrives in the same turn, gliding live status smoothly downward.
				if startedAt.IsZero() {
					startedAt = c.Now()
				}
				tl.runningGroup = ""
				tl.syncProgressHandoff("group:1", "t1", "t1", foldedOwner, groups, false, "", true, true)
			case 2:
				tl.syncProgressHandoff("", "t1", "t1", conversationui.IndicatorOwner{}, groups, false, "", true, true)
			}
		})
	}, 320, 120)

	tester.Frame()
	if tl.handoff != nil {
		t.Fatalf("did not expect handoff while tool still owns live status")
	}

	stage.Set(1)
	tester.Frame()
	if tl.handoff == nil {
		t.Fatalf("expected tool->prose progress handoff to start")
	}
	if !tl.handoff.FromFold || tl.handoff.OriginY != 120 || tl.handoff.OriginX <= 0 {
		t.Fatalf("expected folded origin coordinates captured, got %+v", tl.handoff)
	}

	// Midpoint of the unified 180ms glide: fraction is ~0.5 and slotExtent is shrinking smoothly.
	midGlide := startedAt.Add(conversationui.IndicatorGlideDuration / 2)
	if got := tl.handoff.Fraction(midGlide); got <= 0.4 || got >= 0.6 {
		t.Fatalf("expected midpoint glide fraction near 0.5, got %.3f", got)
	}
	if got := tl.handoff.SlotExtent(midGlide); got <= 0.05 || got >= 0.95 {
		t.Fatalf("expected intermediate slotExtent during glide, got %.3f", got)
	}

	// After glide completes, handoff clears cleanly.
	tester.Advance(mobileProgressFadeDuration + mobileProgressReclaimDuration + 20*time.Millisecond)
	stage.Set(2)
	tester.Frame()
	if tl.handoff != nil {
		t.Fatalf("expected handoff to settle and clear after fade+reclaim")
	}
}

func TestMobileFoldedToolGroupStopFadesInlineStatusAndExpandsFooter(t *testing.T) {
	started := time.Now().Add(-2 * time.Second)
	m := app.NewModel()
	m.Connected = true
	m.ConnectionEpoch = "epoch-1"
	ws := domain.Workspace{ID: "w1", DeviceID: "dev", Name: "Shioji"}
	sess := domain.Session{ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Title: "StopFold", Status: domain.ExecutionRunning}
	m.Snapshot = domain.Snapshot{DeviceID: "dev", Workspaces: []domain.Workspace{ws}, Sessions: []domain.Session{sess}}
	m.WorkspaceID = "w1"
	m.SessionID = "s1"
	m.Details["s1"] = domain.SessionDetail{
		Session:       sess,
		Sequence:      1,
		HistoryLoaded: true,
		Turns:         []domain.Turn{{ID: "t1", Order: 1, Status: domain.ExecutionRunning, StartedAt: &started}},
		Items: []domain.Item{
			{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "run checks", Status: "sent", Final: true},
			{ID: "cmd1", TurnID: "t1", Order: 2, Kind: "tool", Presentation: "command", Name: "Bash", Text: "go test ./...", Status: "running", Final: false},
		},
		History: &domain.HistoryWindow{First: 1, Last: 2},
	}

	a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}
	tester := ui.NewTester(func() {
		a.capturePost()
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)

	tester.Frame()
	key := m.WorkKey("s1", "")
	tl := a.toolTimelines[key]
	if tl == nil || tl.runningGroup == "" {
		t.Fatalf("expected tracked running tool group before stop, got %+v", tl)
	}
	// Ensure the running tool group is folded before triggering stop.
	if tl.lastOpen[tl.runningGroup] {
		heading, ok := tester.AccessByRole(ui.RoleButton, "1 次工具调用")
		if !ok {
			t.Fatalf("expected tool group heading button, got texts=%v", tester.Texts())
		}
		tester.ClickAt(ui.Point{X: heading.Bounds.X + heading.Bounds.W/2, Y: heading.Bounds.Y + heading.Bounds.H/2})
		tester.Advance(300 * time.Millisecond)
	}

	// Trigger session stop while the tool group is folded.
	a.sessionStops = map[app.WorkKey]*mobileSessionStop{
		key: {
			generation: m.ConversationGeneration(),
			thread:     sess.ThreadID,
			turn:       "t1",
			toolGroup:  tl.runningGroup,
			duringTool: true,
			items: map[string]domain.Item{
				"u1":   m.Details["s1"].Items[0],
				"cmd1": m.Details["s1"].Items[1],
			},
		},
	}
	a.Sync()
	tester.Frame()
	if !tester.FrameRequested() {
		t.Fatalf("expected folded tool stop transition to animate")
	}
	if tl.toolStop == nil || !tl.toolStop.folded {
		t.Fatalf("expected folded tool stop motion state, got %+v", tl.toolStop)
	}
	if _, ok := tester.Find("回复状态：正在停止"); !ok {
		t.Fatalf("expected 正在停止 footer row when stopping a folded tool group, got %v", tester.Texts())
	}
	tester.Advance(300 * time.Millisecond)
	if footer, ok := tester.Find("回复状态：正在停止"); !ok || footer.H <= 0 {
		t.Fatalf("expected 正在停止 footer to be visible and expanded after folded stop settles, ok=%v bounds=%+v texts=%v", ok, footer, tester.Texts())
	}
}

func TestMobileSessionStopMatchesStartingToRunningTurnTransition(t *testing.T) {
	sess := domain.Session{ID: "s1", ThreadID: "th1", Status: domain.ExecutionStarting}
	stop := mobileSessionStop{
		generation: "gen-1",
		thread:     "th1",
		turn:       "",
	}
	if !stop.matches("gen-1", sess, nil) {
		t.Fatalf("expected stop without turn ID to match starting session")
	}
	// Turn ID arrives as session moves from ExecutionStarting to ExecutionRunning.
	sess.Status = domain.ExecutionRunning
	turns := []domain.Turn{{ID: "t1", Order: 1, Status: domain.ExecutionRunning}}
	if !stop.matches("gen-1", sess, turns) {
		t.Fatalf("expected stop requested before turn ID existed to remain active once turn starts")
	}
	// Once turn completes and session goes idle, stop clears.
	sess.Status = domain.ExecutionCompleted
	turns[0].Status = domain.ExecutionCompleted
	if stop.matches("gen-1", sess, turns) {
		t.Fatalf("expected stop to clear once session is no longer active")
	}
}

func TestMobilePanelPresenceClipsFrameZeroOpen(t *testing.T) {
	visible := ui.NewSignal(false)
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			frame := ui.Column().Key("panel").Style(style.Width(style.Fill))
			mobilePanelPresenceReactive(frame, visible.Get, 180*time.Millisecond, func() {
				ui.Box().Key("content").Style(style.Width(style.Fill), style.Height(100))
			})
			label("below", 13, style.Hex("#111111"))
		})
	}, 320, 300)

	tester.Frame()
	closedBelow, ok := tester.Find("below")
	if !ok || closedBelow.Y > 1 {
		t.Fatalf("expected below at Y=0 when closed, got %+v", closedBelow)
	}

	// Open the panel: on frame 0, cached height is 0 so below must NOT flash to Y>=100.
	visible.Set(true)
	tester.Render()
	openFrame0, ok := tester.Find("below")
	if !ok {
		t.Fatal("missing below marker on open frame 0")
	}
	if openFrame0.Y > 10 {
		t.Fatalf("mobilePanelPresence flashed unclipped height on frame 0: below.Y=%.1f", openFrame0.Y)
	}

	tester.Advance(90 * time.Millisecond)
	midBelow, _ := tester.Find("below")
	if midBelow.Y <= openFrame0.Y || midBelow.Y >= 99 {
		t.Fatalf("expected smooth intermediate height mid-open, got below.Y=%.1f", midBelow.Y)
	}

	tester.Advance(200 * time.Millisecond)
	settledBelow, _ := tester.Find("below")
	if settledBelow.Y < 99 {
		t.Fatalf("expected settled height near 100, got below.Y=%.1f", settledBelow.Y)
	}
}

func TestMobileSteerProseAfterToolPreservesOutgoingToolFadeAndEaseOut(t *testing.T) {
	started := time.Unix(1_700_000_000, 0)
	scope := replyHistoryScope{session: "s1", thread: "th1", connection: "e1", snapshot: 1}
	handoff := &steerFooterHandoff{}

	// Initial state: active turn with delegated tool status.
	itemsBefore := []domain.Item{
		{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "first", Status: "sent", Final: true},
		{ID: "cmd1", TurnID: "t1", Order: 2, Kind: "tool", Presentation: "command", Name: "Bash", Text: "ls", Status: "running"},
	}
	rowsBefore := []mobileclient.TranscriptRow{
		{First: 0, End: 1},
		{First: 1, End: 2},
		{Footer: "t1", Receipt: mobileclient.ReplyReceipt{AfterInput: "u1"}},
	}

	var easeAtQuarter float32
	stepSig := ui.NewSignal(0)
	handoff.onTick = func() {
		stepSig.Set(stepSig.Peek() + 1)
	}
	tester := ui.NewTester(func() {
		ui.Effect(func() {
			step := stepSig.Get()
			if step == 0 {
				handoff.project(scope, rowsBefore, itemsBefore, nil, true, nil, "")
				handoff.observeDelegated("t1", "u1", &steerToolStatus{groupKey: "g1", phase: "正在执行工具", started: &started}, nil)
			} else {
				// Prose + accepted steer user message arrive in the same turn.
				itemsAfter := []domain.Item{
					{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "first", Status: "sent", Final: true},
					{ID: "cmd1", TurnID: "t1", Order: 2, Kind: "tool", Presentation: "command", Name: "Bash", Text: "ls", Status: "completed", Final: true},
					{ID: "a1", TurnID: "t1", Order: 3, Kind: "assistant", Text: "interim prose", Final: true},
					{ID: "input:op2", TurnID: "t1", Order: 4, Kind: "user", Text: "steer now", Status: "sent", Final: true},
				}
				rowsAfter := []mobileclient.TranscriptRow{
					{First: 0, End: 1},
					{First: 1, End: 2},
					{First: 2, End: 3},
					{Footer: "t1", Receipt: mobileclient.ReplyReceipt{AfterInput: "u1", BeforeInput: "input:op2", Reply: []string{"interim prose"}}},
					{First: 3, End: 4},
					{Footer: "t1", Receipt: mobileclient.ReplyReceipt{AfterInput: "input:op2"}},
				}
				handoff.project(scope, rowsAfter, itemsAfter, nil, true, nil, "")
				easeAtQuarter = handoff.progress()
			}
		})
	}, 320, 200)

	tester.Frame()
	stepSig.Set(1)
	tester.Render()
	if handoff.insertion != "input:op2" {
		t.Fatalf("expected prose steer handoff to activate for input:op2, got %q", handoff.insertion)
	}
	if handoff.toolOnly {
		t.Fatalf("expected prose steer handoff (toolOnly=false)")
	}
	if handoff.tool == nil || handoff.tool.groupKey != "g1" {
		t.Fatalf("expected prose steer after delegated tool to preserve outgoing tool status for fade-out, got %+v", handoff.tool)
	}
	// At 1/4 duration (45ms of 180ms), ui.EaseOut must be strictly ahead of linear 0.25.
	tester.Advance(mobileReplyFade / 4)
	if easeAtQuarter <= 0.30 || easeAtQuarter >= 0.90 {
		t.Fatalf("expected EaseOut progress at 1/4 duration > 0.30, got %.3f", easeAtQuarter)
	}
}

func TestMobileSendScrollFallbackEntranceWhenSourceUnmeasured(t *testing.T) {
	send := &mobileSendScroll{
		operation: "op-remote",
		epoch:     "e1",
		started:   true,
		steer:     true,
		elapsed:   0.25,
		progress:  0.25,
		source:    ui.Rect{}, // Unmeasured source (remote steer / auto-dispatched queue)
	}

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			el := ui.Box().Key("bubble").Style(style.Width(200), style.Height(44))
			send.bubble(el, "input:op-remote")
		})
	}, 320, 200)

	tester.Frame()
	// actionsOpacity must stay at 0 early in the entrance rather than snapping to 1.
	if op := send.actionsOpacity("input:op-remote"); op != 0 {
		t.Fatalf("expected actionsOpacity=0 early in fallback entrance, got %.3f", op)
	}
	// Near the end of the entrance, actionsOpacity fades in smoothly.
	send.elapsed, send.progress = 0.90, 0.90
	if op := send.actionsOpacity("input:op-remote"); op <= 0.05 || op >= 0.99 {
		t.Fatalf("expected intermediate actionsOpacity near end of fallback entrance, got %.3f", op)
	}
}

func TestMobileRequestSourceStatusTransitionAndInlineReceiptChevron(t *testing.T) {
	m := app.NewModel()
	m.Connected = true
	sess := domain.Session{ID: "s1", WorkspaceID: "w1", ThreadID: "th1"}
	m.Snapshot = domain.Snapshot{Sessions: []domain.Session{sess}}
	a := &mobileApp{mobileShared: newMobileShared(), model: m}

	reqItem := domain.Item{
		ID:     "request:r1",
		Kind:   "request",
		Name:   "执行命令",
		Status: string(domain.RequestPending),
	}
	pending := []domain.PendingRequest{{ID: "r1", SessionID: "s1", Title: "执行命令", State: domain.RequestPending}}

	receiptItem := domain.Item{
		ID:           "request:r2",
		Kind:         "request",
		Name:         "回答问题",
		Presentation: "questions",
		Status:       string(domain.RequestAnswered),
		Parts: []domain.ContentPart{
			{Kind: "text", Text: "选择方案 A"},
			{Kind: "text", Text: "补充说明"},
		},
	}

	reqRev := ui.NewSignal(0)
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.DynamicOn(reqRev.Get, func(int) {
				a.requestSource(nil, "s1", reqItem, pending, true, 1, nil)
			})
			a.requestSource(nil, "s1", receiptItem, nil, true, 1, nil)
		})
	}, 360, 400)

	tester.Frame()
	if _, ok := tester.Find("执行命令"); !ok {
		t.Fatalf("expected pending request title")
	}

	// Transition pending request to resolved: must animate status change smoothly.
	pending = nil
	reqItem.Status = string(domain.RequestResolved)
	reqRev.Set(1)
	tester.Frame()
	if !tester.FrameRequested() {
		t.Fatalf("expected requestSource status transition to animate")
	}
	if _, ok := tester.Find("执行命令 · 已结束"); !ok {
		t.Fatalf("expected resolved status text, got %v", tester.Texts())
	}
	tester.Advance(mobileReceiptEntrance + 20*time.Millisecond)

	// Toggle inline receipt expansion: chevron rotates & body opens smoothly.
	btn, ok := tester.AccessByRole(ui.RoleButton, "已回答 2 个问题")
	if !ok {
		t.Fatalf("expected inline receipt disclosure button, got texts=%v", tester.Texts())
	}
	tester.ClickAt(ui.Point{X: btn.Bounds.X + btn.Bounds.W/2, Y: btn.Bounds.Y + btn.Bounds.H/2})
	tester.Frame()
	if !tester.FrameRequested() {
		t.Fatalf("expected inline receipt chevron/body disclosure to animate")
	}
	tester.Advance(300 * time.Millisecond)
	if _, ok := tester.Find("补充说明"); !ok {
		t.Fatalf("expected expanded inline receipt detail text, got %v", tester.Texts())
	}
}

func TestMobileAsyncQuestionCardAnimatesHeightOnSubmit(t *testing.T) {
	m := app.NewModel()
	m.Connected = true
	ws := domain.Workspace{ID: "w1", DeviceID: "dev", Name: "Shioji"}
	sess := domain.Session{ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Status: domain.ExecutionIdle}
	m.Snapshot = domain.Snapshot{DeviceID: "dev", Workspaces: []domain.Workspace{ws}, Sessions: []domain.Session{sess}}
	a := &mobileApp{mobileShared: newMobileShared(), model: m}
	w := &mygo.Window{}
	a.chat = w
	a.windows[w] = true

	item := domain.Item{
		ID:    "a-q1",
		Kind:  "assistant",
		Final: true,
		Questions: []domain.Question{{
			ID:     "q1",
			Header: "选择方案",
			Text:   "需要采用哪种方式？",
			Options: []domain.Option{
				{Label: "方案 A", Description: "保持等高"},
				{Label: "方案 B", Description: "动态缩放"},
				{Label: "方案 C", Description: "固定高度"},
			},
		}},
	}
	q1Status := ui.NewSignal("")

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.asyncQuestionMessageReactive(w, sess, item, func(qid string) string {
				if qid == "q1" {
					return q1Status.Get()
				}
				return ""
			}, true)
			label("below", 13, style.Hex("#111111"))
		})
	}, 360, 500)

	tester.Frame()
	openBelow, ok := tester.Find("below")
	if !ok || openBelow.Y < 160 {
		t.Fatalf("expected tall interactive async question card, got below.Y=%.1f", openBelow.Y)
	}

	// Mark question answered: card must animate height down smoothly instead of snapping on frame 0.
	q1Status.Set("sent")
	tester.Render()
	tester.Advance(60 * time.Millisecond)
	midBelow, _ := tester.Find("below")
	tester.Advance(250 * time.Millisecond)
	settledBelow, _ := tester.Find("below")

	if settledBelow.Y >= openBelow.Y-40 {
		t.Fatalf("expected answered card to be noticeably shorter: open=%.1f settled=%.1f", openBelow.Y, settledBelow.Y)
	}
	if midBelow.Y <= settledBelow.Y+5 || midBelow.Y >= openBelow.Y-5 {
		t.Fatalf("expected smooth intermediate height during async question submit collapse: open=%.1f mid=%.1f settled=%.1f",
			openBelow.Y, midBelow.Y, settledBelow.Y)
	}
}

func TestMobileReplyTailInterruptedTurnDoesNotWipeSiblingStreams(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	scope := replyHistoryScope{session: "s1", thread: "th1", connection: "e1", snapshot: 1}
	tail := &replyTail{}

	items := []domain.Item{
		{ID: "a-old", TurnID: "t1", Order: 1, Kind: "assistant", Text: "stopped text", Final: true},
		{ID: "a-live", TurnID: "t2", Order: 2, Kind: "assistant", Text: "hello", Final: false},
	}
	turns := map[string]domain.Turn{
		"t1": {ID: "t1", Order: 1, Status: domain.ExecutionInterrupted},
		"t2": {ID: "t2", Order: 2, Status: domain.ExecutionRunning},
	}

	// Initial baseline observation; mark a-live as mounted on screen.
	tail.observe(now, scope, 2, items, mobileReplyMotion{stream: true, arrivals: true}, nil, nil, turns)
	if entry := tail.streams["a-live"]; entry != nil {
		entry.drawnAt = now
	}
	// Stream delta arrives on t2 while t1 remains interrupted.
	items[1].Text = "hello world"
	tail.observe(now.Add(50*time.Millisecond), scope, 2, items, mobileReplyMotion{stream: true, arrivals: true}, nil, nil, turns)

	if entry := tail.streams["a-old"]; entry == nil || entry.stream.live {
		t.Fatalf("expected interrupted turn item a-old to stay non-live, got %+v", entry)
	}
	if entry := tail.streams["a-live"]; entry == nil || !entry.stream.live {
		t.Fatalf("expected active turn item a-live to keep streaming even when another turn is interrupted, got %+v", entry)
	}
}

func TestMobileCompactionUnifiedRowStoppingTitle(t *testing.T) {
	started := time.Now().Add(-3 * time.Second)
	m := app.NewModel()
	m.Connected = true
	m.ConnectionEpoch = "epoch-1"
	ws := domain.Workspace{ID: "w1", DeviceID: "dev", Name: "Shioji"}
	sess := domain.Session{ID: "s1", WorkspaceID: "w1", ThreadID: "th1", Status: domain.ExecutionRunning}
	m.Snapshot = domain.Snapshot{DeviceID: "dev", Workspaces: []domain.Workspace{ws}, Sessions: []domain.Session{sess}}
	m.Details["s1"] = domain.SessionDetail{
		Session: sess,
		Turns:   []domain.Turn{{ID: "t1", Order: 1, Status: domain.ExecutionRunning, StartedAt: &started}},
		Items: []domain.Item{
			{ID: "c1", TurnID: "t1", Order: 1, Kind: "activity", Presentation: "compaction", Status: string(domain.ExecutionRunning)},
		},
	}
	a := &mobileApp{mobileShared: newMobileShared(), model: m}

	// Before stopping, currentLiveCompaction identifies c1.
	detail := m.Details["s1"]
	if got := a.currentLiveCompaction(sess, detail, detail.Items, true); got != "c1" {
		t.Fatalf("expected live compaction ID c1, got %q", got)
	}

	// Mark stopping: currentLiveCompaction yields and compactionRow renders stopping title.
	key := m.WorkKey("s1", "")
	a.sessionStops = map[app.WorkKey]*mobileSessionStop{
		key: {
			generation: m.ConversationGeneration(),
			thread:     sess.ThreadID,
			turn:       "t1",
			duringTool: true,
		},
	}
	if got := a.currentLiveCompaction(sess, detail, detail.Items, true); got != "" {
		t.Fatalf("expected live compaction ID to clear while stopping, got %q", got)
	}

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			// TODO(mygo 1.0): compactionRow no longer takes a context: give the key to the element it makes with .Key
			a.compactionRow(sess, m.Details["s1"].Items[0], true, m.Details["s1"].Turns[0], &started, true, nil, nil, nil, started, true)
		})
	}, 360, 120)
	tester.Frame()
	if _, ok := tester.Find("正在停止上下文压缩"); !ok {
		t.Fatalf("expected 正在停止上下文压缩 title while stopping compaction, got %v", tester.Texts())
	}
}

func TestMobileLeadingReasoningToolMergeCollapsesContinuouslyWithoutTwoStages(t *testing.T) {
	const longText = "先检查移动端工具组合并前置思考摘要的边界条件与折行宽度，确认两者归属同一轮次且中间没有正文或其他非工具事件。\n\n" +
		"接下来核对独立思考块收起曲线与工具到达后的单一连续 Hermite 衔接，确保底部绿色状态点一路顺滑滑入标题槽，零停顿、零重排、零分段。"

	greenCenterY := func(img *image.RGBA) (float64, int) {
		b := img.Bounds()
		sumY, cnt := 0.0, 0
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < min(b.Max.X, b.Min.X+160); x++ {
				c := img.RGBAAt(x, y)
				if int(c.G)-max(int(c.R), int(c.B)) >= 12 {
					sumY += float64(y)
					cnt++
				}
			}
		}
		if cnt == 0 {
			return -1, 0
		}
		return sumY / float64(cnt), cnt
	}

	step := time.Second/60 + time.Microsecond

	for _, preFrames := range []int{0, 4} {
		t.Run(fmt.Sprintf("preFrames=%d", preFrames), func(t *testing.T) {
			started := time.Now().Add(-4 * time.Second)
			m := app.NewModel()
			m.Preferences.CollapseLatestTools = true
			session := domain.Session{ID: "s", WorkspaceID: "w", ThreadID: "th", Status: domain.ExecutionRunning}
			m.SessionID, m.Connected = session.ID, true
			m.Snapshot = domain.Snapshot{DeviceID: "dev", Sessions: []domain.Session{session}}
			detail := domain.SessionDetail{
				Session:  session,
				Sequence: 1,
				History:  &domain.HistoryWindow{First: 1, Last: 2},
				Turns:    []domain.Turn{{ID: "t", Order: 1, Status: domain.ExecutionRunning, StartedAt: &started}},
				Items: []domain.Item{
					{ID: "u1", TurnID: "t", Order: 1, Kind: "user", Text: "检查移动端折叠动效", Status: "sent", Final: true},
					{ID: "r1", TurnID: "t", Order: 2, ActivityOrder: 2, Kind: "activity", Presentation: "reasoning", Name: "思考摘要", Text: longText, Status: "running", Final: false},
				},
			}
			m.Details[session.ID] = detail
			a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}
			a.preferences.CollapseLatestTools = true

			invalidate := func() {
				a.Sync()
			}
			tester := ui.NewTester(func() {
				a.capturePost()
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
					a.renderTranscript(nil, session, m.Details[session.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
				})
			}, 390, 760)
			tester.SetDark(true)
			tester.SetScale(2)
			tester.Frame()
			tester.Advance(500 * time.Millisecond)

			if preFrames > 0 {
				d := m.Details[session.ID]
				d.Items[1].Final, d.Items[1].Status = true, "completed"
				d.Sequence++
				m.Details[session.ID] = d
				invalidate()
				for i := 0; i < preFrames; i++ {
					tester.Advance(step)
				}
			}

			beforeY, beforeCnt := greenCenterY(tester.Image())
			if beforeCnt == 0 {
				t.Fatal("expected visible green indicator dot before merge")
			}

			d := m.Details[session.ID]
			d.Items[1].Final, d.Items[1].Status = true, "completed"
			d.Items = append(d.Items, domain.Item{
				ID: "t1", TurnID: "t", Order: 3, ActivityOrder: 3,
				Kind: "tool", Presentation: "files", Name: "读取 tool_transcript_ios.go", Status: "running", Final: false,
			})
			d.History = &domain.HistoryWindow{First: 1, Last: 3}
			d.Sequence++
			m.Details[session.ID] = d
			invalidate()

			prevY := beforeY
			prevDelta := 1e9
			movedFrames := 0
			for f := 0; f < 26; f++ {
				tester.Advance(step)
				curY, cnt := greenCenterY(tester.Image())
				if cnt == 0 {
					t.Fatalf("frame %d: green dot disappeared", f)
				}
				if curY > prevY+1.5 {
					t.Fatalf("frame %d: green dot reversed downward: prev=%.2f now=%.2f", f, prevY, curY)
				}
				upStep := prevY - curY
				if preFrames > 0 && f == 0 && upStep < 2.0 {
					t.Fatalf("frame 0: collapse stalled for 1 frame on tool arrival (upStep=%.2f)", upStep)
				}
				if preFrames > 0 && f > 0 && upStep > prevDelta+4.0 {
					t.Fatalf("frame %d: mid-collapse speed-up / jump detected: prevStep=%.2f nowStep=%.2f (%.2f -> %.2f)", f, prevDelta, upStep, prevY, curY)
				}
				if upStep > 0.5 {
					movedFrames++
				}
				prevDelta = upStep
				prevY = curY
			}
			if movedFrames < 8 {
				t.Fatalf("expected smooth multi-frame collapse, got only %d moving frames", movedFrames)
			}
			if math.Abs(beforeY-prevY) < 60 {
				t.Fatalf("expected green dot to travel up to heading, moved only %.2f px", beforeY-prevY)
			}
		})
	}
}
