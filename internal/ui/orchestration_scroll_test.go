package ui

import (
	"context"
	"fmt"
	"image/png"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/protocol"
	"shioji/internal/store"
	"shioji/internal/worker"
)

func makeOverflowingOrchestrationTranscript(lastTurnStatus domain.ExecutionState) (*app.Model, *View, *n.Tester, int64) {
	m := app.NewModel()
	m.FirstRun = false
	m.Connected = true
	m.ActiveConnection = "local"
	m.Snapshot.DeviceID = "dev-1"
	m.Snapshot.Workspaces = []domain.Workspace{{ID: "ws-1", DeviceID: "dev-1", Name: "shioji", Folders: []string{"/tmp/shioji"}}}
	m.WorkspaceID = "ws-1"
	m.SessionID = "ses-parent"
	m.Snapshot.Sessions = []domain.Session{{ID: "ses-parent", WorkspaceID: "ws-1", Title: "Parent", HarnessID: "codex", Status: lastTurnStatus}}

	now := time.Now()
	var items []domain.Item
	var turns []domain.Turn
	var order int64
	for r := 1; r <= 12; r++ {
		tid := fmt.Sprintf("turn-%d", r)
		st := domain.ExecutionCompleted
		if r == 12 {
			st = lastTurnStatus
		}
		turns = append(turns, domain.Turn{ID: tid, Order: int64(r), Status: st, StartedAt: &now, CompletedAt: &now})
		order++
		items = append(items, domain.Item{ID: fmt.Sprintf("u-%d", r), TurnID: tid, Kind: "user", Text: fmt.Sprintf("User prompt %d with detail.", r), Order: order, Final: true, Status: "sent", SentAt: &now})
		order++
		items = append(items, domain.Item{ID: fmt.Sprintf("a-%d", r), TurnID: tid, Kind: "assistant", Text: strings.Repeat(fmt.Sprintf("Assistant reply %d paragraph. ", r), 10), Order: order, Final: true})
	}
	m.Details["ses-parent"] = domain.SessionDetail{
		Session:       m.Snapshot.Sessions[0],
		HistoryLoaded: true,
		History:       &domain.HistoryWindow{First: 1, Last: order},
		Turns:         turns,
		Items:         items,
	}
	v := New(m, nil, "")
	tester := n.NewTester(v.View, 1280, 820)
	for range 8 {
		tester.Advance(16 * time.Millisecond)
	}
	return m, v, tester, order
}

// assertAnchorNeverMovesDown verifies that an existing visible transcript row
// above newly arriving orchestration elements moves monotonically upward (Y
// non-increasing, tolerance 0.5 DIP) as content appends at the bottom—never
// jerking downward/backward when trailing clearance compresses or docks shift.
func assertAnchorNeverMovesDown(t *testing.T, v *View, tester *n.Tester, anchorKey string, prevY *float32, tag string, frames int) {
	t.Helper()
	for f := 0; f < frames; f++ {
		if f == 0 {
			v.Sync()
			tester.Frame()
		} else {
			tester.Advance(16 * time.Millisecond)
		}
		b, ok := v.historyRowBounds[anchorKey]
		if !ok || b.H <= 0 {
			continue
		}
		if *prevY > 0 && b.Y > *prevY+0.5 {
			t.Fatalf("[%s frame=%d] anchor %q jumped downward (backward scroll): %.2f -> %.2f (+%.2f DIP)", tag, f, anchorKey, *prevY, b.Y, b.Y-*prevY)
		}
		*prevY = b.Y
	}
}

func TestOrchestrationReportAndWakeupScrollMonotonically(t *testing.T) {
	for _, tc := range []struct {
		name                                    string
		reportFrames, wakeupFrames, replyFrames int
	}{
		{name: "settled_between_events", reportFrames: 16, wakeupFrames: 16, replyFrames: 16},
		{name: "overlapping_mid_reveal", reportFrames: 4, wakeupFrames: 4, replyFrames: 4},
		// The status finishes revealing before the reply. Cover both sides
		// of the frame where its remaining clearance used to disappear.
		{name: "early_reply", reportFrames: 8, wakeupFrames: 1, replyFrames: 3},
		{name: "mid_reply", reportFrames: 8, wakeupFrames: 1, replyFrames: 4},
		{name: "late_reply", reportFrames: 8, wakeupFrames: 1, replyFrames: 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, v, tester, order := makeOverflowingOrchestrationTranscript(domain.ExecutionCompleted)
			defer v.CloseTransient()
			now := time.Now()

			anchorKey := "turn-footer:turn-12"
			prevY := v.historyRowBounds[anchorKey].Y
			if prevY <= 0 {
				t.Fatalf("expected anchor %q to be visible, bounds=%+v", anchorKey, v.historyRowBounds)
			}

			// 1. Coalesced batch report arrives.
			d := m.Details["ses-parent"]
			order++
			d.Items = append(d.Items, domain.Item{
				ID:     "delegation-report-1",
				Kind:   "delegation_batch_report",
				Text:   "已合批接收 2 个子会话汇报",
				Status: "completed",
				Order:  order,
				Final:  true,
				DelegationReport: &domain.DelegationBatchReport{
					CoalesceWindowMS: 2000,
					Events: []domain.DelegationReportEntry{
						{ChildSessionID: "c1", Title: "子任务 A", State: "completed", Summary: "完成了认证链路审查。"},
						{ChildSessionID: "c2", Title: "子任务 B", State: "completed", Summary: "回归测试全部通过。"},
					},
				},
			})
			d.History.Last = order
			m.Sequence++
			m.Details["ses-parent"] = d
			assertAnchorNeverMovesDown(t, v, tester, anchorKey, &prevY, "report-1", tc.reportFrames)

			// 2. Second batch report arrives (consecutive report cards).
			d = m.Details["ses-parent"]
			order++
			d.Items = append(d.Items, domain.Item{
				ID:     "delegation-report-2",
				Kind:   "delegation_batch_report",
				Text:   "已合批接收 1 个子会话汇报",
				Status: "completed",
				Order:  order,
				Final:  true,
				DelegationReport: &domain.DelegationBatchReport{
					CoalesceWindowMS: 2000,
					Events: []domain.DelegationReportEntry{
						{ChildSessionID: "c3", Title: "子任务 C", State: "completed", Summary: "补充文档校验。"},
					},
				},
			})
			d.History.Last = order
			m.Sequence++
			m.Details["ses-parent"] = d
			assertAnchorNeverMovesDown(t, v, tester, anchorKey, &prevY, "report-2", tc.reportFrames)

			// 3. Auto-continue wakeup marker arrives with session starting.
			d = m.Details["ses-parent"]
			order++
			d.Items = append(d.Items, domain.Item{
				ID:           "input:orch-wakeup-1",
				Kind:         "activity",
				Presentation: domain.WorkContinuationPresentation,
				Name:         "全部受管子会话已完成，自动继续",
				Text:         "[子会话完成汇总] ...",
				Status:       "dispatching",
				Order:        order,
				Final:        true,
				SentAt:       &now,
			})
			d.Session.Status = domain.ExecutionStarting
			d.History.Last = order
			m.Sequence++
			m.Details["ses-parent"] = d
			assertAnchorNeverMovesDown(t, v, tester, anchorKey, &prevY, "wakeup", tc.wakeupFrames)

			// 4. Turn starts and CompleteInput links TurnID onto the wakeup marker.
			d = m.Details["ses-parent"]
			d.Session.Status = domain.ExecutionRunning
			d.Items[len(d.Items)-1].TurnID = "turn-13"
			d.Items[len(d.Items)-1].Status = "sent"
			d.Turns = append(d.Turns, domain.Turn{ID: "turn-13", Order: 13, Status: domain.ExecutionRunning, StartedAt: &now})
			m.Sequence++
			m.Details["ses-parent"] = d
			assertAnchorNeverMovesDown(t, v, tester, anchorKey, &prevY, "turn-start", tc.replyFrames)

			// 5. Continuation reply streams in.
			d = m.Details["ses-parent"]
			order++
			d.Items = append(d.Items, domain.Item{
				ID:     "a-13",
				TurnID: "turn-13",
				Kind:   "assistant",
				Text:   "已汇总全部子会话结论：\n\n1. 子任务 A 完成。\n2. 子任务 B 完成。",
				Order:  order,
				Final:  false,
			})
			d.History.Last = order
			m.Sequence++
			m.Details["ses-parent"] = d
			assertAnchorNeverMovesDown(t, v, tester, anchorKey, &prevY, "reply", 20)
		})
	}
}

func TestWorkContinuationDirectlyAfterTurnFooterScrollsMonotonically(t *testing.T) {
	m, v, tester, order := makeOverflowingOrchestrationTranscript(domain.ExecutionCompleted)
	defer v.CloseTransient()
	now := time.Now()

	anchorKey := "turn-footer:turn-12"
	prevY := v.historyRowBounds[anchorKey].Y
	if prevY <= 0 {
		t.Fatalf("expected anchor %q visible", anchorKey)
	}

	// Continuation marker arrives directly below completed turn-12 footer.
	d := m.Details["ses-parent"]
	order++
	d.Items = append(d.Items, domain.Item{
		ID:           "input:orch-wakeup-direct",
		Kind:         "activity",
		Presentation: domain.WorkContinuationPresentation,
		Name:         "受管子会话已完成，自动继续 · 审查模块",
		Status:       "dispatching",
		Order:        order,
		Final:        true,
		SentAt:       &now,
	})
	d.Session.Status = domain.ExecutionStarting
	d.History.Last = order
	m.Sequence++
	m.Details["ses-parent"] = d
	assertAnchorNeverMovesDown(t, v, tester, anchorKey, &prevY, "direct-wakeup", 16)

	// Turn starts.
	d = m.Details["ses-parent"]
	d.Session.Status = domain.ExecutionRunning
	d.Items[len(d.Items)-1].TurnID = "turn-13"
	d.Items[len(d.Items)-1].Status = "sent"
	d.Turns = append(d.Turns, domain.Turn{ID: "turn-13", Order: 13, Status: domain.ExecutionRunning, StartedAt: &now})
	m.Sequence++
	m.Details["ses-parent"] = d
	assertAnchorNeverMovesDown(t, v, tester, anchorKey, &prevY, "direct-turn-start", 16)

	// Settled spacing between turn-12 footer and continuation marker must remain compact (8 DIP).
	footerBox := v.historyRowBounds["turn-footer:turn-12"]
	wakeBox := v.historyRowBounds["input:orch-wakeup-direct"]
	if footerBox.H <= 0 || wakeBox.H <= 0 {
		t.Fatalf("expected settled footer and wakeup rows visible: footer=%+v wake=%+v", footerBox, wakeBox)
	}
	if gap := wakeBox.Y - (footerBox.Y + footerBox.H - 8); gap < 7.5 || gap > 8.5 {
		t.Fatalf("expected 8 DIP settled spacing between footer and continuation marker, got %.2f (footer=%+v wake=%+v)", gap, footerBox, wakeBox)
	}
}

func TestQueuedOrchestrationWakeupDoesNotExpandComposerDockOrBounceScroll(t *testing.T) {
	m, v, tester, order := makeOverflowingOrchestrationTranscript(domain.ExecutionRunning)
	defer v.CloseTransient()
	now := time.Now()

	anchorKey := "a-12"
	prevY := v.historyRowBounds[anchorKey].Y
	initialDockH := v.dockHeight
	if prevY <= 0 || initialDockH <= 0 {
		t.Fatalf("expected visible anchor and measured dock: anchorY=%.2f dockH=%.2f", prevY, initialDockH)
	}

	// Internal orch-wakeup-* queued while parent turn-12 is still active.
	m.SetQueue(domain.QueueState{
		SessionID: "ses-parent",
		Revision:  1,
		Items: []domain.QueueItem{{
			ID: "orch-wakeup-queued-1",
			Input: domain.Submission{
				OperationID: "orch-wakeup-queued-1",
				SessionID:   "ses-parent",
				Title:       "全部受管子会话已完成，自动继续",
				Text:        "[子会话完成汇总] 受管子会话已全部结束",
			},
		}},
	})
	assertAnchorNeverMovesDown(t, v, tester, anchorKey, &prevY, "queued-wakeup", 16)
	if v.dockHeight > initialDockH+1 {
		t.Fatalf("internal orch-wakeup-* must not expand composer queue dock: before=%.1f after=%.1f", initialDockH, v.dockHeight)
	}
	if tester.HasText("待发送 1") {
		t.Fatalf("internal orch-wakeup-* must not render in user queue disclosure")
	}

	// Parent turn finishes and wakeup dispatches.
	d := m.Details["ses-parent"]
	d.Turns[len(d.Turns)-1].Status = domain.ExecutionCompleted
	d.Session.Status = domain.ExecutionStarting
	order++
	d.Items = append(d.Items, domain.Item{
		ID:           "input:orch-wakeup-queued-1",
		Kind:         "activity",
		Presentation: domain.WorkContinuationPresentation,
		Name:         "全部受管子会话已完成，自动继续",
		Status:       "dispatching",
		Order:        order,
		Final:        true,
		SentAt:       &now,
	})
	d.History.Last = order
	m.Sequence++
	m.Details["ses-parent"] = d
	m.SetQueue(domain.QueueState{SessionID: "ses-parent", Revision: 2})
	assertAnchorNeverMovesDown(t, v, tester, anchorKey, &prevY, "dispatched-wakeup", 16)
}

func TestMidTurnDelegationBatchReportDoesNotCollapseActiveToolGroup(t *testing.T) {
	m, v, tester, order := makeOverflowingOrchestrationTranscript(domain.ExecutionRunning)
	defer v.CloseTransient()

	d := m.Details["ses-parent"]
	order++
	d.Items = append(d.Items, domain.Item{
		ID:           "tool-live-1",
		TurnID:       "turn-12",
		Kind:         "tool",
		Presentation: "command",
		Name:         "Bash",
		Text:         "go test ./...",
		Order:        order,
		Status:       "running",
	})
	d.History.Last = order
	m.Sequence++
	m.Details["ses-parent"] = d
	groupKey := "tool-group:ses-parent/tool-live-1"
	m.SetToolDisclosure(groupKey, app.ToolOpenedBeforeProse)
	v.Sync()
	tester.Frame()
	for range 16 {
		tester.Advance(16 * time.Millisecond)
	}

	anchorKey := "a-12"
	prevY := v.historyRowBounds[anchorKey].Y

	// Background child report flushes while turn-12 is still actively running tools.
	d = m.Details["ses-parent"]
	order++
	d.Items = append(d.Items, domain.Item{
		ID:     "delegation-report-mid-turn",
		Kind:   "delegation_batch_report",
		Text:   "已合批接收 1 个子会话汇报",
		Status: "completed",
		Order:  order,
		Final:  true,
		DelegationReport: &domain.DelegationBatchReport{
			CoalesceWindowMS: 2000,
			Events: []domain.DelegationReportEntry{
				{ChildSessionID: "c1", Title: "子任务 1", State: "completed", Summary: "完成检查"},
			},
		},
	})
	d.History.Last = order
	m.Sequence++
	m.Details["ses-parent"] = d
	assertAnchorNeverMovesDown(t, v, tester, anchorKey, &prevY, "mid-turn-report", 16)

	if m.ToolDisclosure(groupKey).Closed() {
		t.Fatalf("mid-turn delegation_batch_report must not collapse active turn's live tool group %q", groupKey)
	}
}

func TestOrchestrationEndToEndAutoContinueLinksTurnAndScrollsMonotonically(t *testing.T) {
	dir, err := os.MkdirTemp("", "sh-orch-e2e-scroll-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	ws, err := db.CreateWorkspace("orch-e2e", []string{repo})
	if err != nil {
		t.Fatal(err)
	}
	pol := domain.DefaultOrchestrationPolicy()
	pol.CoalesceQuietMS = 200
	pol.CoalesceMaxMS = 400
	if _, err := db.SaveOrchestrationPolicy(pol); err != nil {
		t.Fatal(err)
	}
	op, err := db.Accept(domain.Submission{
		OperationID: "op-e2e-0",
		WorkspaceID: ws.ID,
		HarnessID:   "codex",
		Text:        "Initial prompt",
		Config:      domain.RunConfig{Model: "gpt-5.4", Permission: "default"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = db.CompleteInput(op.ID, domain.DeliveryOutcome(false, false), "", "turn-0")
	parentID := op.SessionID
	now := time.Now()
	_, _ = db.Apply(parentID, domain.Event{Type: "turn", Turn: &domain.Turn{ID: "turn-0", Order: 1, Status: domain.ExecutionCompleted, StartedAt: &now, CompletedAt: &now}})
	for r := 1; r <= 12; r++ {
		tid := fmt.Sprintf("turn-%d", r)
		_, _ = db.Apply(parentID, domain.Event{Type: "turn", Turn: &domain.Turn{ID: tid, Order: int64(r + 1), Status: domain.ExecutionCompleted, StartedAt: &now, CompletedAt: &now}})
		_, _ = db.Apply(parentID, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: fmt.Sprintf("u-%d", r), TurnID: tid, Kind: "user", Text: fmt.Sprintf("Prompt %d", r), Final: true, Status: "sent", SentAt: &now}})
		_, _ = db.Apply(parentID, domain.Event{Type: "item.upsert", Item: &domain.Item{ID: fmt.Sprintf("a-%d", r), TurnID: tid, Kind: "assistant", Text: strings.Repeat(fmt.Sprintf("Reply %d paragraph. ", r), 12), Final: true}})
	}
	db.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server, err := worker.New(ctx, worker.Config{
		Directory: dir,
		Harnesses: []harness.Adapter{orchScrollStubAdapter{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go server.Serve()

	ctrl := app.NewDeviceController(dir, "", nil, "", nil)
	ctrl.SetWorkerAutoUpdate(false)
	done := make(chan struct{})
	go func() { ctrl.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	m := app.NewModel()
	m.FirstRun = false
	m.SessionID = parentID
	m.WorkspaceID = ws.ID
	v := New(m, ctrl, "")
	defer v.CloseTransient()
	tester := n.NewTester(v.View, 1280, 820)

	drain := func() int {
		cnt := 0
		for {
			select {
			case fn := <-ctrl.Updates:
				fn(m)
				cnt++
			default:
				if cnt > 0 {
					v.Sync()
				}
				return cnt
			}
		}
	}

	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		drain()
		tester.Advance(30 * time.Millisecond)
		if m.Connected && m.Details[parentID].HasLoadedHistory() && v.sessionLoad != nil && v.sessionLoad.finished {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	for range 6 {
		drain()
		tester.Advance(16 * time.Millisecond)
	}

	rawConn, err := net.Dial("unix", filepath.Join(dir, "worker.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer rawConn.Close()
	client, err := protocol.Connect(ctx, rawConn, "")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	anchorKey := "a-12"
	prevY := v.historyRowBounds[anchorKey].Y
	if prevY <= 0 {
		t.Fatalf("expected anchor %q visible after hydration", anchorKey)
	}

	if _, err := client.OrchestrationDelegate(ctx, domain.OrchestrationDelegateInput{
		ClientOperationID: "op-e2e-del-1",
		ParentSessionID:   parentID,
		Title:             "端到端测试子任务",
		HarnessID:         "codex",
		Isolation:         domain.IsolationShared,
		Permission:        "read-only",
		Prompt:            "inspect",
	}); err != nil {
		t.Fatal(err)
	}

	var sawReport, sawWakeupLinked, sawContinuationReply bool
	waitUntil := time.Now().Add(6 * time.Second)
	for step := 0; time.Now().Before(waitUntil); step++ {
		time.Sleep(16 * time.Millisecond)
		u := drain()
		if u > 0 {
			tester.Frame()
		} else {
			tester.Advance(16 * time.Millisecond)
		}
		if b, ok := v.historyRowBounds[anchorKey]; ok && b.H > 0 {
			if b.Y > prevY+0.5 {
				t.Fatalf("e2e step=%d anchor %q jumped downward (backward scroll): %.2f -> %.2f (+%.2f DIP)", step, anchorKey, prevY, b.Y, b.Y-prevY)
			}
			prevY = b.Y
		}
		d := m.Details[parentID]
		for _, it := range d.Items {
			if it.Kind == "delegation_batch_report" {
				sawReport = true
			}
			if domain.ContinuationMarker(it) && strings.HasPrefix(it.ID, "input:orch-wakeup-") && it.TurnID != "" && it.Status == "sent" {
				sawWakeupLinked = true
			}
			if it.Kind == "assistant" && strings.HasPrefix(it.ID, "reply-turn-") && it.Final {
				sawContinuationReply = true
			}
		}
		if sawReport && sawWakeupLinked && sawContinuationReply && len(v.lists[parentID].reveals.Get()) == 0 {
			break
		}
	}
	if !sawReport || !sawWakeupLinked || !sawContinuationReply {
		t.Fatalf("incomplete e2e orchestration lifecycle: report=%v wakeupLinked=%v reply=%v", sawReport, sawWakeupLinked, sawContinuationReply)
	}
}

type orchScrollStubAdapter struct{}

func (orchScrollStubAdapter) Descriptor() domain.HarnessDescriptor {
	return domain.HarnessDescriptor{ID: "codex", Name: "Codex", Icon: "codex"}
}
func (orchScrollStubAdapter) Start(_ context.Context, opts harness.StartOptions) (harness.Runtime, error) {
	return &orchScrollStubRuntime{done: make(chan struct{}), emit: opts.OnEvent}, nil
}

type orchScrollStubRuntime struct {
	orchStubRuntime
	done chan struct{}
	emit func(domain.Event) error
}

func (r *orchScrollStubRuntime) Done() <-chan struct{} { return r.done }
func (r *orchScrollStubRuntime) Close(context.Context) error {
	select {
	case <-r.done:
	default:
		close(r.done)
	}
	return nil
}
func (r *orchScrollStubRuntime) Submit(_ context.Context, sess domain.Session, _ string, _ harness.TurnInput) (string, error) {
	turnID := "turn-" + domain.NewID()
	go func() {
		time.Sleep(60 * time.Millisecond)
		now := time.Now()
		_ = r.emit(domain.Event{SessionID: sess.ID, Type: "turn", Turn: &domain.Turn{ID: turnID, Status: domain.ExecutionRunning, StartedAt: &now}})
		time.Sleep(60 * time.Millisecond)
		_ = r.emit(domain.Event{SessionID: sess.ID, Type: "item.upsert", Item: &domain.Item{ID: "reply-" + turnID, TurnID: turnID, Kind: "assistant", Text: "子任务已完成分析。\n\n结果汇总如下：全部检查通过。", Final: false}})
		time.Sleep(50 * time.Millisecond)
		_ = r.emit(domain.Event{SessionID: sess.ID, Type: "item.upsert", Item: &domain.Item{ID: "reply-" + turnID, TurnID: turnID, Kind: "assistant", Text: "子任务已完成分析。\n\n结果汇总如下：全部检查通过。\n\n补充详细总结段落。", Final: true}})
		time.Sleep(50 * time.Millisecond)
		end := time.Now()
		_ = r.emit(domain.Event{SessionID: sess.ID, Type: "turn", Turn: &domain.Turn{ID: turnID, Status: domain.ExecutionCompleted, StartedAt: &now, CompletedAt: &end}})
	}()
	return turnID, nil
}

func TestDelegationReportOptionADisclosureAndInspectorFocus(t *testing.T) {
	m, v, tester, order := makeOverflowingOrchestrationTranscript(domain.ExecutionCompleted)
	defer v.CloseTransient()
	now := time.Now()

	children := []domain.DelegatedChild{
		{
			ID: "ch-1", ParentSessionID: "ses-parent", DeviceID: "dev-1", WorkspaceID: "ws-1",
			SessionID: "ses-c1", Title: "审查认证链路与边界条件", HarnessID: "codex",
			Branch: "worktree/auth-audit", State: domain.DelegatedStateCompleted, Phase: "已完成", StartedAt: now,
		},
		{
			ID: "ch-2", ParentSessionID: "ses-parent", DeviceID: "dev-1", WorkspaceID: "ws-1",
			SessionID: "ses-c2", Title: "构建 iOS 模拟器安装包", HarnessID: "codex",
			Branch: "worktree/ios-build", State: domain.DelegatedStateFailed, Phase: "失败", StartedAt: now,
		},
	}

	d := m.Details["ses-parent"]
	d.DelegatedChildren = children
	order++
	d.Items = append(d.Items, domain.Item{
		ID:     "delegation-report-optA",
		Kind:   "delegation_batch_report",
		Text:   "已合批接收 2 个子会话汇报：\n- 长段原始摘要不应当平铺",
		Status: "completed",
		Order:  order,
		Final:  true,
		DelegationReport: &domain.DelegationBatchReport{
			CoalesceWindowMS: 2000,
			Events: []domain.DelegationReportEntry{
				{ChildSessionID: "ses-c1", DeviceID: "dev-1", Title: "审查认证链路与边界条件", Branch: "worktree/auth-audit", State: domain.DelegatedStateCompleted, Summary: "600字长汇总不直接展开"},
				{ChildSessionID: "ses-c2", DeviceID: "dev-1", Title: "构建 iOS 模拟器安装包", Branch: "worktree/ios-build", State: domain.DelegatedStateFailed, Summary: "xcodebuild 退出码 65"},
			},
		},
	})
	order++
	d.Items = append(d.Items, domain.Item{
		ID:           "input:orch-wakeup-optA",
		TurnID:       "turn-13",
		Kind:         "activity",
		Presentation: domain.WorkContinuationPresentation,
		Name:         "受管子会话进展汇报，自动继续",
		Status:       "sent",
		Order:        order,
		Final:        true,
		SentAt:       &now,
	})
	d.Turns = append(d.Turns, domain.Turn{ID: "turn-13", Order: 13, Status: domain.ExecutionCompleted, StartedAt: &now, CompletedAt: &now})
	order++
	d.Items = append(d.Items, domain.Item{
		ID: "a-13", TurnID: "turn-13", Kind: "assistant",
		Text: "认证审查已完成，但构建子任务失败。", Order: order, Final: true,
	})
	d.History.Last = order
	m.Sequence++
	m.Details["ses-parent"] = d
	v.Sync()
	tester.Frame()
	for range 16 {
		tester.Advance(16 * time.Millisecond)
	}

	// Default state: merged single line, no legacy jargon, no inline summary prose.
	if !tester.HasText("2 个子会话回报（") || !tester.HasText("1 项失败") {
		t.Fatalf("expected merged failure caption, got texts=%v", tester.Texts())
	}
	if tester.HasText("已合批接收") || tester.HasText("2000ms 合批窗口") || tester.HasText("600字长汇总不直接展开") {
		t.Fatalf("legacy card copy or summary prose leaked into Option A row: %v", tester.Texts())
	}
	// Child list starts collapsed.
	toggleBox, ok := tester.Find("2 个子会话回报（1 项失败），自动继续")
	if !ok || toggleBox.H <= 0 || toggleBox.H > 26 {
		t.Fatalf("expected compact single-line merged toggle, got ok=%v box=%+v", ok, toggleBox)
	}

	// Click toggle -> expands indented compact child list smoothly.
	if err := tester.Click("2 个子会话回报（1 项失败），自动继续"); err != nil {
		t.Fatalf("click merged toggle failed: %v", err)
	}
	for range 16 {
		tester.Advance(16 * time.Millisecond)
	}
	childBox, ok := tester.Find("查看受管子会话：审查认证链路与边界条件")
	if !ok || childBox.H <= 0 {
		t.Fatalf("expected expanded child row after clicking toggle, texts=%v", tester.Texts())
	}

	// Click child row -> opens right inspector on "子 Agent" and activates highlight.
	if err := tester.Click("查看受管子会话：审查认证链路与边界条件"); err != nil {
		t.Fatalf("click child row failed: %v", err)
	}
	for range 10 {
		tester.Advance(16 * time.Millisecond)
	}
	if !m.Inspectors["ses-parent"] {
		t.Fatalf("expected clicking child row to open right inspector")
	}
	if v.delegatedHighlight == nil || v.delegatedHighlight.ChildID != "ch-1" {
		t.Fatalf("expected clicking child row to highlight ch-1, got %+v", v.delegatedHighlight)
	}

	// Click toggle again -> collapses smoothly back to single line.
	if err := tester.Click("2 个子会话回报（1 项失败），自动继续"); err != nil {
		t.Fatalf("second toggle click failed: %v", err)
	}
	for range 16 {
		tester.Advance(16 * time.Millisecond)
	}
	if !v.activityCollapsed("delegation-report:ses-parent/input:orch-wakeup-optA") {
		t.Fatalf("expected toggle click to collapse report disclosure")
	}
}

// TestDelegationReportCompactRecording captures 60Hz native frames (to be
// encoded at 15fps = exact 0.25x slow-motion) in light and dark themes showing:
// 1. Live report arrival -> seamless in-place merge with auto-continue wakeup -> streaming reply (zero scroll bounce)
// 2. Smooth expand -> click child row to open & double-flash inspector -> collapse & rapid reverse toggle
// 3. Failure-bearing wave arriving as a single semantic-highlighted line and expanding cleanly.
func TestDelegationReportCompactRecording(t *testing.T) {
	outRoot := os.Getenv("SHIOJI_DELEGATION_REPORT_RECORDING")
	if outRoot == "" {
		t.Skip("set SHIOJI_DELEGATION_REPORT_RECORDING to capture 0.25x native frames")
	}

	writeFrame := func(dir string, idx int, tester *n.Tester) {
		f, err := os.Create(filepath.Join(dir, fmt.Sprintf("frame-%04d.png", idx)))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tester.Image()); err != nil {
			f.Close()
			t.Fatal(err)
		}
		f.Close()
	}

	for _, dark := range []bool{false, true} {
		themeName := "light"
		if dark {
			themeName = "dark"
		}
		t.Run(themeName, func(t *testing.T) {
			dir := filepath.Join(outRoot, themeName)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}

			m := app.NewModel()
			m.FirstRun = false
			m.Connected = true
			m.ActiveConnection = "local"
			m.Snapshot.DeviceID = "mac-studio"
			m.Snapshot.Workspaces = []domain.Workspace{{ID: "ws-1", DeviceID: "mac-studio", Name: "shioji", Folders: []string{"/Users/dev/shioji"}}}
			m.WorkspaceID = "ws-1"
			m.SessionID = "ses-parent"
			if dark {
				m.Preferences.Appearance = "dark"
			} else {
				m.Preferences.Appearance = "light"
			}
			m.Snapshot.Sessions = []domain.Session{{ID: "ses-parent", WorkspaceID: "ws-1", Title: "重构认证与测试链路", HarnessID: "codex", Status: domain.ExecutionCompleted}}

			now := time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC)
			var items []domain.Item
			var turns []domain.Turn
			var order int64
			for r := 1; r <= 8; r++ {
				tid := fmt.Sprintf("turn-%d", r)
				turns = append(turns, domain.Turn{ID: tid, Order: int64(r), Status: domain.ExecutionCompleted, StartedAt: &now, CompletedAt: &now})
				order++
				uText := fmt.Sprintf("第 %d 轮任务说明：检查并梳理对应模块边界。", r)
				if r == 8 {
					uText = "帮我并行审查认证链路并跑一遍回归测试，完成后直接给我结论。"
				}
				items = append(items, domain.Item{ID: fmt.Sprintf("u-%d", r), TurnID: tid, Kind: "user", Text: uText, Order: order, Final: true, Status: "sent", SentAt: &now})
				order++
				aText := fmt.Sprintf("第 %d 轮处理完成，核心改动已验证并通过相关检查。\n\n继续推进下一阶段任务。", r)
				if r == 8 {
					aText = "已派发 2 个受管子会话并行执行认证审查与回归测试，完成后会自动汇总结果。"
				}
				items = append(items, domain.Item{ID: fmt.Sprintf("a-%d", r), TurnID: tid, Kind: "assistant", Text: aText, Order: order, Final: true})
			}

			children := []domain.DelegatedChild{
				{
					ID: "ch-1", ParentSessionID: "ses-parent", DeviceID: "mac-studio", WorkspaceID: "ws-1",
					SessionID: "ses-c1", Title: "审查认证链路与边界条件", HarnessID: "codex",
					Branch: "worktree/auth-audit", State: domain.DelegatedStateCompleted, Phase: "已完成", StartedAt: now,
				},
				{
					ID: "ch-2", ParentSessionID: "ses-parent", DeviceID: "mac-studio", WorkspaceID: "ws-1",
					SessionID: "ses-c2", Title: "运行端到端回归测试", HarnessID: "codex",
					State: domain.DelegatedStateCompleted, Phase: "已完成", StartedAt: now.Add(time.Second),
				},
			}

			m.Details["ses-parent"] = domain.SessionDetail{
				Session:           m.Snapshot.Sessions[0],
				HistoryLoaded:     true,
				History:           &domain.HistoryWindow{First: 1, Last: order},
				DelegatedChildren: children,
				Turns:             turns,
				Items:             items,
			}

			v := New(m, nil, "")
			defer v.CloseTransient()
			tester := n.NewTester(macViewWithTrafficLights(v), 1280, 800)
			tester.SetDark(dark)
			tester.SetScale(1)
			v.Sync()
			tester.Advance(500 * time.Millisecond)

			const fps = 60
			step := time.Second / fps
			const totalFrames = 276 // 4.6s UI time -> 18.4s at 15fps (exact 0.25x)
			var prevAnchorY float32
			var prevReportY float32

			for frame := 0; frame < totalFrames; frame++ {
				switch frame {
				case 20: // 0.33s: delegation_batch_report arrives (worker marks WakesParent=true)
					d := m.Details["ses-parent"]
					order++
					d.Items = append(d.Items, domain.Item{
						ID:     "delegation-report-rec-1",
						Kind:   "delegation_batch_report",
						Text:   "已合批接收 2 个子会话汇报",
						Status: "completed",
						Order:  order,
						Final:  true,
						DelegationReport: &domain.DelegationBatchReport{
							CoalesceWindowMS: 2000,
							WakesParent:      true,
							Events: []domain.DelegationReportEntry{
								{ChildSessionID: "ses-c1", DeviceID: "mac-studio", Title: "审查认证链路与边界条件", Branch: "worktree/auth-audit", State: domain.DelegatedStateCompleted, Summary: "已完成全部认证中间件与 Token 刷新路径的并发安全审查。"},
								{ChildSessionID: "ses-c2", DeviceID: "mac-studio", Title: "运行端到端回归测试", State: domain.DelegatedStateCompleted, Summary: "执行 148 项回归用例全部通过。"},
							},
						},
					})
					d.History.Last = order
					m.Sequence++
					m.Details["ses-parent"] = d
					v.Sync()
					tester.Frame()

				case 28: // 0.47s: orch-wakeup-1 arrives -> seamlessly merges in-place with report!
					d := m.Details["ses-parent"]
					order++
					d.Items = append(d.Items, domain.Item{
						ID:           "input:orch-wakeup-rec-1",
						Kind:         "activity",
						Presentation: domain.WorkContinuationPresentation,
						Name:         "全部受管子会话已完成，自动继续",
						Status:       "dispatching",
						Order:        order,
						Final:        true,
						SentAt:       &now,
					})
					d.Session.Status = domain.ExecutionStarting
					d.History.Last = order
					m.Sequence++
					m.Details["ses-parent"] = d
					v.Sync()
					tester.Frame()

				case 42: // 0.70s: turn-9 starts & links TurnID onto wakeup
					d := m.Details["ses-parent"]
					d.Session.Status = domain.ExecutionRunning
					d.Items[len(d.Items)-1].TurnID = "turn-9"
					d.Items[len(d.Items)-1].Status = "sent"
					d.Turns = append(d.Turns, domain.Turn{ID: "turn-9", Order: 9, Status: domain.ExecutionRunning, StartedAt: &now})
					order++
					d.Items = append(d.Items, domain.Item{
						ID: "a-9", TurnID: "turn-9", Kind: "assistant",
						Text: "两个子会话都已结束：认证链路的 2 处刷新竞态已修复并通过单测，", Order: order, Final: false,
					})
					d.History.Last = order
					m.Sequence++
					m.Details["ses-parent"] = d
					v.Sync()
					tester.Frame()

				case 58: // 0.97s: stream second half of reply
					d := m.Details["ses-parent"]
					d.Items[len(d.Items)-1].Text = "两个子会话都已结束：认证链路的 2 处刷新竞态已修复并通过单测，148 项回归测试全部绿灯。\n\n接下来直接整理变更说明并等待合并确认。"
					m.Sequence++
					m.Details["ses-parent"] = d
					v.Sync()
					tester.Frame()

				case 76: // 1.27s: turn-9 completes
					d := m.Details["ses-parent"]
					d.Items[len(d.Items)-1].Final = true
					d.Turns[len(d.Turns)-1].Status = domain.ExecutionCompleted
					end := now.Add(3600 * time.Millisecond)
					d.Turns[len(d.Turns)-1].CompletedAt = &end
					d.Session.Status = domain.ExecutionCompleted
					m.Sequence++
					m.Details["ses-parent"] = d
					v.Sync()
					tester.Frame()

				case 98: // 1.63s: click merged line to expand compact child list
					if box, ok := tester.Find("2 个子会话已完成，自动继续"); ok {
						tester.MoveTo(n.Point{X: box.X + 28, Y: box.Y + box.H/2})
					}
					_ = tester.Click("2 个子会话已完成，自动继续")

				case 126: // 2.10s: hover & click first child row -> opens inspector & double-flashes
					if box, ok := tester.Find("查看受管子会话：审查认证链路与边界条件"); ok {
						tester.MoveTo(n.Point{X: box.X + 32, Y: box.Y + box.H/2})
					}
					_ = tester.Click("查看受管子会话：审查认证链路与边界条件")

				case 172: // 2.87s: click merged line to start collapsing
					_ = tester.Click("2 个子会话已完成，自动继续")

				case 178: // 2.97s: rapid reverse toggle mid-collapse -> re-expands smoothly
					_ = tester.Click("2 个子会话已完成，自动继续")

				case 198: // 3.30s: collapse cleanly back to single line
					_ = tester.Click("2 个子会话已完成，自动继续")

				case 218: // 3.63s: second wave with a failure arrives -> semantic red highlight
					d := m.Details["ses-parent"]
					d.DelegatedChildren = append(d.DelegatedChildren, domain.DelegatedChild{
						ID: "ch-3", ParentSessionID: "ses-parent", DeviceID: "mac-studio", WorkspaceID: "ws-1",
						SessionID: "ses-c3", Title: "构建 iOS 模拟器安装包", HarnessID: "codex",
						Branch: "worktree/ios-build", State: domain.DelegatedStateFailed, Phase: "失败", StartedAt: now.Add(4 * time.Second),
					})
					order++
					d.Items = append(d.Items, domain.Item{
						ID:     "delegation-report-rec-2",
						Kind:   "delegation_batch_report",
						Text:   "已合批接收 2 个子会话汇报",
						Status: "completed",
						Order:  order,
						Final:  true,
						DelegationReport: &domain.DelegationBatchReport{
							CoalesceWindowMS: 2000,
							WakesParent:      true,
							Events: []domain.DelegationReportEntry{
								{ChildSessionID: "ses-c1", DeviceID: "mac-studio", Title: "审查认证链路与边界条件", Branch: "worktree/auth-audit", State: domain.DelegatedStateCompleted},
								{ChildSessionID: "ses-c3", DeviceID: "mac-studio", Title: "构建 iOS 模拟器安装包", Branch: "worktree/ios-build", State: domain.DelegatedStateFailed},
							},
						},
					})
					order++
					d.Items = append(d.Items, domain.Item{
						ID:           "input:orch-wakeup-rec-2",
						TurnID:       "turn-10",
						Kind:         "activity",
						Presentation: domain.WorkContinuationPresentation,
						Name:         "受管子会话进展汇报，自动继续",
						Status:       "sent",
						Order:        order,
						Final:        true,
						SentAt:       &now,
					})
					d.Turns = append(d.Turns, domain.Turn{ID: "turn-10", Order: 10, Status: domain.ExecutionCompleted, StartedAt: &now, CompletedAt: &now})
					order++
					d.Items = append(d.Items, domain.Item{
						ID: "a-10", TurnID: "turn-10", Kind: "assistant",
						Text: "构建子会话因缺少 iphoneos SDK 失败，可改派远程 Mac 或先合并认证修复。", Order: order, Final: true,
					})
					d.History.Last = order
					m.Sequence++
					m.Details["ses-parent"] = d
					v.Sync()
					tester.Frame()

				case 244: // 4.07s: expand failure wave row to inspect red status dot
					_ = tester.Click("2 个子会话回报（1 项失败），自动继续")
				}

				// Verify zero backward jump and zero sudden vertical teleport across
				// report arrival -> wakeup in-place merge -> turn start -> streaming.
				if frame >= 18 && frame <= 90 {
					if b, ok := v.historyRowBounds["turn-footer:turn-8"]; ok && b.H > 0 {
						if prevAnchorY > 0 {
							if b.Y > prevAnchorY+0.5 {
								t.Fatalf("[%s frame=%d] anchor turn-footer:turn-8 jumped downward: %.2f -> %.2f", themeName, frame, prevAnchorY, b.Y)
							}
							if prevAnchorY-b.Y > 12 {
								t.Fatalf("[%s frame=%d] anchor turn-footer:turn-8 teleported upward: %.2f -> %.2f (delta=%.2f)", themeName, frame, prevAnchorY, b.Y, prevAnchorY-b.Y)
							}
						}
						prevAnchorY = b.Y
					}
					if box, ok := tester.Find("2 个子会话已完成，自动继续"); ok && box.H > 0 {
						if prevReportY > 0 {
							if box.Y > prevReportY+0.5 {
								t.Fatalf("[%s frame=%d] merged report row jumped downward: %.2f -> %.2f", themeName, frame, prevReportY, box.Y)
							}
							if prevReportY-box.Y > 12 {
								t.Fatalf("[%s frame=%d] merged report row teleported upward: %.2f -> %.2f (delta=%.2f)", themeName, frame, prevReportY, box.Y, prevReportY-box.Y)
							}
						}
						prevReportY = box.Y
					}
				}

				writeFrame(dir, frame, tester)
				tester.Advance(step)
			}
		})
	}
}

func TestRepeatedDelegationKeepsFollowingReplyInPlace(t *testing.T) {
	for _, tc := range []struct {
		name             string
		reduced, reading bool
	}{
		{name: "following"},
		{name: "reduced_motion", reduced: true},
		{name: "reading_history", reading: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, v, tester, order := makeOverflowingOrchestrationTranscript(domain.ExecutionRunning)
			defer tester.Close()
			defer v.CloseTransient()
			tester.SetReduceMotion(tc.reduced)
			d := m.Details[m.SessionID]
			const groupID = "delegation-group:ses-parent:turn-12"
			group := func(count int) domain.Item {
				children := make([]domain.DelegatedChild, count)
				for i := range children {
					children[i] = domain.DelegatedChild{
						ID: fmt.Sprintf("child-%d", i), Title: fmt.Sprintf("交叉核验任务 %d", i+1),
						HarnessID: "codex", State: domain.DelegatedStateRunning, Phase: "已启动受管子会话", Branch: "master",
					}
				}
				return domain.Item{ID: groupID, TurnID: "turn-12", Order: order + 1, Kind: "delegation_group",
					Text: fmt.Sprintf("已委派 %d 个受管子会话", count), Status: "completed", Final: true,
					DelegationGroup: &domain.DelegationGroup{Children: children}}
			}
			idx := len(d.Items)
			d.Items = append(d.Items, group(2),
				domain.Item{ID: "later", Order: order + 2, TurnID: "turn-12", Kind: "assistant", Text: "首轮核验已完成。接下来会交叉验证这条路径能否实际触发。", Final: true},
				domain.Item{ID: "tool-live", Order: order + 3, TurnID: "turn-12", Kind: "tool", Name: "orch_delegate", Status: "running"})
			d.History.Last = order + 3
			m.Details[m.SessionID] = d
			m.Sequence++
			v.Sync()
			tester.Advance(time.Second)
			list := v.lists[m.SessionID]
			wantFollow := !tc.reading
			anchorKey := "later"
			if tc.reading {
				tester.Wheel(n.Point{X: 800, Y: 350}, 0, -40, true, 0)
				tester.Frame()
				anchorKey = "a-12" // Visible reply above the growing card.
			}
			anchor := v.historyRowBounds[anchorKey]
			card := v.historyRowBounds[groupID]
			if anchor.Y <= 0 || card.Y <= 0 || list.FollowingEnd() != wantFollow {
				t.Fatalf("expected visible card and reply: card=%+v reply=%+v following=%v", card, anchor, list.FollowingEnd())
			}
			// Update the same item again while its previous expansion is in flight.
			for frame := 0; frame < 30; frame++ {
				if frame == 0 || frame == 4 {
					d.Items[idx] = group(len(d.Items[idx].DelegationGroup.Children) + 1)
					m.Details[m.SessionID] = d
					m.Sequence++
					v.Sync()
				}
				tester.Frame()
				b := v.historyRowBounds[anchorKey]
				if b.H <= 0 || b.Y > anchor.Y+0.5 || b.Y < anchor.Y-0.5 || list.FollowingEnd() != wantFollow {
					t.Fatalf("frame %d: reply %.2f -> %.2f, following=%v", frame, anchor.Y, b.Y, list.FollowingEnd())
				}
			}
			if v.historyRowBounds[groupID].H <= card.H || !tester.HasText("交叉核验任务 4") {
				t.Fatal("card failed to show added children")
			}
		})
	}
}
