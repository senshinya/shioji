package ui

import (
	"context"
	"fmt"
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
		name      string
		gapFrames int // frames between report, wakeup, and turn start (mid-reveal vs settled)
	}{
		{name: "settled_between_events", gapFrames: 16},
		{name: "overlapping_mid_reveal", gapFrames: 4},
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
			assertAnchorNeverMovesDown(t, v, tester, anchorKey, &prevY, "report-1", tc.gapFrames)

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
			assertAnchorNeverMovesDown(t, v, tester, anchorKey, &prevY, "report-2", tc.gapFrames)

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
			assertAnchorNeverMovesDown(t, v, tester, anchorKey, &prevY, "wakeup", tc.gapFrames)

			// 4. Turn starts and CompleteInput links TurnID onto the wakeup marker.
			d = m.Details["ses-parent"]
			d.Session.Status = domain.ExecutionRunning
			d.Items[len(d.Items)-1].TurnID = "turn-13"
			d.Items[len(d.Items)-1].Status = "sent"
			d.Turns = append(d.Turns, domain.Turn{ID: "turn-13", Order: 13, Status: domain.ExecutionRunning, StartedAt: &now})
			m.Sequence++
			m.Details["ses-parent"] = d
			assertAnchorNeverMovesDown(t, v, tester, anchorKey, &prevY, "turn-start", tc.gapFrames)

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
		if sawReport && sawWakeupLinked && sawContinuationReply && len(v.lists[parentID].Reveals) == 0 {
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
