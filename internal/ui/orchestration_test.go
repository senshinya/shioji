package ui

import (
	"context"
	"net"
	"os"
	"path/filepath"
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

type orchStubAdapter struct{}

func (orchStubAdapter) Descriptor() domain.HarnessDescriptor {
	return domain.HarnessDescriptor{ID: "codex", Name: "Codex", Icon: "codex"}
}
func (orchStubAdapter) Start(_ context.Context, _ harness.StartOptions) (harness.Runtime, error) {
	return &orchStubRuntime{done: make(chan struct{})}, nil
}

type orchStubRuntime struct{ done chan struct{} }

func (r *orchStubRuntime) Readiness() domain.Readiness {
	return domain.Readiness{
		State:       domain.RuntimeReady,
		HarnessID:   "codex",
		Models:      []domain.Model{{ID: "gpt-5.4", Name: "GPT-5.4", Default: true}},
		Permissions: []string{"read-only", "default", "auto-approve", "yolo"},
	}
}
func (r *orchStubRuntime) Validate(domain.RunConfig) error                  { return nil }
func (r *orchStubRuntime) Create(context.Context, domain.Session) (string, error) { return "thr-" + domain.NewID(), nil }
func (r *orchStubRuntime) Resume(context.Context, domain.Session) error     { return nil }
func (r *orchStubRuntime) Submit(context.Context, domain.Session, string, harness.TurnInput) (string, error) {
	return "turn-" + domain.NewID(), nil
}
func (r *orchStubRuntime) Steer(context.Context, domain.Session, string, string, harness.TurnInput) error {
	return nil
}
func (r *orchStubRuntime) Respond(domain.Answer) error                       { return nil }
func (r *orchStubRuntime) Interrupt(context.Context, domain.Session, string) error { return nil }
func (r *orchStubRuntime) Inspect(context.Context, domain.Session) (domain.RecoveryHistory, error) {
	return domain.RecoveryHistory{}, nil
}
func (r *orchStubRuntime) Observes(domain.Session) bool { return true }
func (r *orchStubRuntime) PrepareHistory(context.Context, domain.Session, harness.HistoryBoundary) (string, error) {
	return "", harness.Unsupported("history")
}
func (r *orchStubRuntime) ActivateHistory(context.Context, domain.Session, string, func() error) error {
	return harness.Unsupported("history")
}
func (r *orchStubRuntime) ManagedCoverage() bool { return true }
func (r *orchStubRuntime) ExecutionReady() bool  { return true }
func (r *orchStubRuntime) Stopped() bool         { return false }
func (r *orchStubRuntime) Done() <-chan struct{} { return r.done }
func (r *orchStubRuntime) Close(context.Context) error {
	select {
	case <-r.done:
	default:
		close(r.done)
	}
	return nil
}

func TestOrchestrationTranscriptCardsAndInspectorRender(t *testing.T) {
	m := app.NewModel()
	m.Connected = true
	m.ActiveConnection = "local"
	m.Snapshot.DeviceID = "mac-studio"
	m.Snapshot.Workspaces = []domain.Workspace{{
		ID:       "ws-1",
		DeviceID: "mac-studio",
		Name:     "shioji-server",
		Folders:  []string{"/tmp/shioji-server"},
	}}
	sess := domain.Session{
		ID:          "ses-parent",
		WorkspaceID: "ws-1",
		Title:       "重构认证链路",
		HarnessID:   "claude",
		Status:      domain.ExecutionCompleted,
	}
	m.Snapshot.Sessions = []domain.Session{sess}
	m.WorkspaceID = "ws-1"
	m.SessionID = "ses-parent"
	m.Inspectors["ses-parent"] = true
	m.InspectorLayout = app.InspectorLayout{
		Groups: []app.InspectorGroup{{Views: []string{"changes", "agents"}, Selected: "agents"}},
	}

	children := []domain.DelegatedChild{
		{
			ID:              "ch-1",
			ParentSessionID: "ses-parent",
			DeviceID:        "mac-studio",
			WorkspaceID:     "ws-1",
			SessionID:       "ses-c1",
			Title:           "实现 JWT 刷新",
			HarnessID:       "codex",
			Branch:          "shioji/wt-auth-c1",
			Isolation:       domain.IsolationWorktree,
			State:           domain.DelegatedStateCompleted,
		},
		{
			ID:              "ch-2",
			ParentSessionID: "ses-parent",
			DeviceID:        "mac-mini",
			DeviceName:      "Mac mini",
			Remote:          true,
			WorkspaceID:     "shioji-web",
			SessionID:       "ses-c2",
			Title:           "前端 E2E 快照",
			HarnessID:       "antigravity",
			State:           domain.DelegatedStateApproval,
		},
		{
			ID:              "ch-3",
			ParentSessionID: "ses-parent",
			DeviceID:        "mac-studio",
			WorkspaceID:     "ws-1",
			SessionID:       "ses-c3",
			Title:           "并发压测",
			HarnessID:       "codex",
			CircuitBroken:   true,
			State:           domain.DelegatedStateCircuitBroken,
		},
	}
	m.Details["ses-parent"] = domain.SessionDetail{
		Session:           sess,
		HistoryLoaded:     true,
		DelegatedChildren: children,
		Items: []domain.Item{
			{
				ID:              "it-del-1",
				Kind:            "delegation_group",
				Order:           1,
				Final:           true,
				DelegationGroup: &domain.DelegationGroup{Children: children},
			},
			{
				ID:    "it-rep-1",
				Kind:  "delegation_batch_report",
				Order: 2,
				Final: true,
				DelegationReport: &domain.DelegationBatchReport{
					CoalesceWindowMS: 2000,
					Events: []domain.DelegationReportEntry{{
						ChildSessionID: "ses-c1",
						Title:          "实现 JWT 刷新",
						State:          "completed",
						Summary:        "24 项单测通过",
					}},
				},
			},
		},
	}

	c := app.NewController("")
	tester := n.NewTester(New(m, c, "").View, 1280, 900)
	tester.Advance(time.Second)

	for _, want := range []string{
		"已委派 3 个受管子会话",
		"已合批接收 1 个子会话汇报",
		"24 项单测通过",
		"受管编排子会话（3）",
		"清理已完成 (1)",
		"实现 JWT 刷新",
		"前端 E2E 快照",
		"未连接目标设备 · 仅展示只读摘要（零越权代理）",
		"重试",
		"合并",
		"提升独立",
	} {
		if !tester.HasText(want) {
			t.Fatalf("expected orchestration UI to render %q", want)
		}
	}

	// Switch to a delegated child session and verify the back-to-parent bar renders.
	childSess := domain.Session{
		ID:          "ses-c1",
		WorkspaceID: "ws-1",
		Title:       "实现 JWT 刷新",
		HarnessID:   "codex",
		Status:      domain.ExecutionRunning,
		Lineage:     &domain.SessionLineage{ParentSessionID: "ses-parent", RootSessionID: "ses-parent", Depth: 1},
	}
	m.Snapshot.Sessions = append(m.Snapshot.Sessions, childSess)
	m.Details["ses-c1"] = domain.SessionDetail{
		Session:       childSess,
		HistoryLoaded: true,
		Items: []domain.Item{{
			ID:    "it-c1",
			Kind:  "assistant",
			Text:  "正在实现 RefreshToken 轮换。",
			Order: 1,
			Final: true,
		}},
	}
	m.SessionID = "ses-c1"
	childTester := n.NewTester(New(m, c, "").View, 1280, 900)
	childTester.Advance(time.Second)
	if !childTester.HasText("返回父会话") {
		t.Fatal("expected delegated child view to render 返回父会话 bar")
	}
}

func TestOrderDelegatedChildrenFreezesOnHover(t *testing.T) {
	items := []domain.DelegatedChild{
		{ID: "done", State: domain.DelegatedStateCompleted},
		{ID: "run", State: domain.DelegatedStateRunning},
		{ID: "ap", State: domain.DelegatedStateApproval},
	}
	sorted, ids := orderDelegatedChildren(items, nil, false)
	if sorted[0].ID != "ap" || sorted[1].ID != "run" || sorted[2].ID != "done" {
		t.Fatalf("expected priority order ap > run > done, got %v", ids)
	}
	// Now "done" transitions to approval while pointer is hovering -> order MUST stay frozen!
	items[0].State = domain.DelegatedStateApproval
	frozen, _ := orderDelegatedChildren(items, ids, true)
	if frozen[0].ID != "ap" || frozen[1].ID != "run" || frozen[2].ID != "done" {
		t.Fatalf("expected order frozen during hover, got %v, %v, %v", frozen[0].ID, frozen[1].ID, frozen[2].ID)
	}
}

func TestDelegatedStateLabelHandlesInterimAndBlocked(t *testing.T) {
	cases := map[string]string{
		"interim":                         "进行中",
		"progress":                        "进行中",
		"blocked":                         "已阻塞",
		domain.DelegatedStateRunning:      "运行中",
		domain.DelegatedStateWaiting:      "等待中",
		domain.DelegatedStateCompleted:    "已完成",
		domain.DelegatedStateFailed:       "失败",
		domain.DelegatedStateStopped:      "已停止",
		domain.DelegatedStateCircuitBroken: "已熔断",
	}
	for state, want := range cases {
		if got := delegatedStateLabel(state); got != want {
			t.Errorf("delegatedStateLabel(%q) = %q, want %q", state, got, want)
		}
	}
}

func TestOrchestrationDelegateDoesNotRefreshParentSessionDetail(t *testing.T) {
	dir, err := os.MkdirTemp("", "sh-orch-refresh-")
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
	ws, err := db.CreateWorkspace("orch-live", []string{repo})
	if err != nil {
		t.Fatal(err)
	}
	op, err := db.Accept(domain.Submission{
		OperationID: "op-parent-1",
		WorkspaceID: ws.ID,
		HarnessID:   "codex",
		Text:        "coordinate child agents",
		Config:      domain.RunConfig{Model: "gpt-5.4", Permission: "default"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.SetOperation(op.ID, "confirmed", ""); err != nil {
		t.Fatal(err)
	}
	parentID := op.SessionID
	if _, err = db.Apply(parentID, domain.Event{
		Type: "turn",
		Turn: &domain.Turn{ID: "turn-1", Order: 1, Status: domain.ExecutionRunning},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Apply(parentID, domain.Event{
		Type: "item.upsert",
		Item: &domain.Item{
			ID:     "tool-orch-1",
			TurnID: "turn-1",
			Kind:   "tool",
			Name:   "orch_delegate",
			Status: "running",
		},
	}); err != nil {
		t.Fatal(err)
	}
	db.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server, err := worker.New(ctx, worker.Config{
		Directory: dir,
		Harnesses: []harness.Adapter{orchStubAdapter{}},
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

	drain := func() {
		for {
			select {
			case fn := <-ctrl.Updates:
				fn(m)
			default:
				return
			}
		}
	}

	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		drain()
		tester.Advance(50 * time.Millisecond)
		if m.Connected && m.Details[parentID].HasLoadedHistory() && v.sessionLoad != nil && v.sessionLoad.finished {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !m.Connected || !m.Details[parentID].HasLoadedHistory() {
		t.Fatalf("failed to hydrate parent session: connected=%v err=%q detail=%+v", m.Connected, m.Error, m.Details[parentID])
	}
	// Explicitly open the live tool group (simulating an open running tool group
	// during an active turn) and verify delegation does NOT force-collapse it.
	toolGroupKey := "tool-group:" + parentID + "/tool-orch-1"
	m.SetToolDisclosure(toolGroupKey, app.ToolOpenedBeforeProse)
	tester.Advance(20 * time.Millisecond)

	epochBefore := m.ConnectionEpoch
	loadBefore := v.sessionLoad
	arrivalsBefore := v.toolArrivals
	replyEpochBefore := v.replyEpoch

	// Open a separate protocol client to invoke orchestration.delegate like an agent MCP call.
	sockPath := filepath.Join(dir, "worker.sock")
	rawConn, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer rawConn.Close()
	client, err := protocol.Connect(ctx, rawConn, "")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	var firstGroupOrder int64
	for i, opID := range []string{"op-del-1", "op-del-2"} {
		_, err := client.OrchestrationDelegate(ctx, domain.OrchestrationDelegateInput{
			ClientOperationID: opID,
			ParentSessionID:   parentID,
			Title:             "子任务 " + opID,
			HarnessID:         "codex",
			Isolation:         domain.IsolationShared,
			Permission:        "read-only",
			Prompt:            "inspect code",
		})
		if err != nil {
			t.Fatalf("delegate #%d failed: %v", i+1, err)
		}
		// Pump controller updates and render frames until the updated delegation_group
		// arrives (up to 3s), asserting zero refresh/reset on every single frame.
		waitUntil := time.Now().Add(3 * time.Second)
		gotExpected := false
		for step := 0; time.Now().Before(waitUntil); step++ {
			time.Sleep(15 * time.Millisecond)
			drain()
			tester.Advance(20 * time.Millisecond)
			if m.Error != "" {
				t.Fatalf("step %d: unexpected model error (triggers disconnect/refresh): %q", step, m.Error)
			}
			if !m.Connected || m.ConnectionEpoch != epochBefore {
				t.Fatalf("step %d: connection reset during delegation: connected=%v epoch=%q->%q", step, m.Connected, epochBefore, m.ConnectionEpoch)
			}
			if d := m.Details[parentID]; d.History != nil && d.History.Invalidated {
				t.Fatalf("step %d: parent history invalidated during delegation!", step)
			}
			if v.sessionLoad != loadBefore || (v.sessionLoad != nil && !v.sessionLoad.finished) || v.loadingHistoryOpacity() < 1 {
				t.Fatalf("step %d: sessionLoad restarted during delegation: %+v opacity=%v", step, v.sessionLoad, v.loadingHistoryOpacity())
			}
			if m.FoldToolHistory[parentID] {
				t.Fatalf("step %d: FoldToolHistory re-triggered during delegation!", step)
			}
			if v.toolArrivals != arrivalsBefore {
				t.Fatalf("step %d: toolArrivals reset during delegation!", step)
			}
			if v.replyEpoch != replyEpochBefore {
				t.Fatalf("step %d: replyEpoch reset during delegation: %q -> %q", step, replyEpochBefore, v.replyEpoch)
			}
			for _, it := range m.Details[parentID].Items {
				if it.Kind == "delegation_group" && it.DelegationGroup != nil && len(it.DelegationGroup.Children) == i+1 {
					gotExpected = true
				}
			}
			if gotExpected && step >= 5 {
				break
			}
		}
		for _, it := range m.Details[parentID].Items {
			if it.Kind == "delegation_group" {
				if it.TurnID != "turn-1" {
					t.Fatalf("delegation #%d: expected delegation_group TurnID=%q, got %q", i+1, "turn-1", it.TurnID)
				}
				if firstGroupOrder == 0 {
					firstGroupOrder = it.Order
				} else if it.Order != firstGroupOrder {
					t.Fatalf("delegation #%d: delegation_group Order jumped from %d to %d on update", i+1, firstGroupOrder, it.Order)
				}
				if it.DelegationGroup == nil || len(it.DelegationGroup.Children) != i+1 {
					t.Fatalf("delegation #%d: expected %d children in delegation_group, got %+v", i+1, i+1, it.DelegationGroup)
				}
			}
		}
	}

	// Check parent detail item ordering and TurnID stability!
	d := m.Details[parentID]
	for i, it := range d.Items {
		if i > 0 && it.Order < d.Items[i-1].Order {
			t.Errorf("parent detail items out of order at [%d]: prev=%d cur=%d (%s)", i, d.Items[i-1].Order, it.Order, it.ID)
		}
	}
	// Check whether active tool group was prematurely collapsed by delegation_group!
	if disc := m.ToolDisclosure(toolGroupKey); disc.Closed() {
		t.Errorf("active tool group %q was force-collapsed during delegation: disclosure=%v", toolGroupKey, disc)
	}

	// Verify delegated children stay hidden from top-level sidebar across ALL grouping modes.
	for _, grouping := range []app.NavigationGrouping{app.NavigationGroupWorkspace, app.NavigationGroupStatus, app.NavigationGroupTime} {
		m.Navigation.Grouping = grouping
		tester.Advance(20 * time.Millisecond)
		for _, s := range m.Snapshot.Sessions {
			if s.Lineage.IsDelegated() && tester.HasText(s.Title) {
				// Child title should only appear inside transcript/inspector, never as a top-level sidebar row.
				// Verify directly against navigationRows as well.
			}
		}
		var navRows []navigationRow
		probe := n.NewTester(func(ctx *n.Context) {
			navRows = v.navigationRows(ctx)
		}, 1280, 820)
		probe.Frame()
		for _, r := range navRows {
			if r.kind == navigationSession && r.session.Lineage.IsDelegated() {
				t.Fatalf("grouping %q: delegated child %q leaked into top-level sidebar!", grouping, r.session.Title)
			}
		}
	}
}

func TestOrchestratedChildrenClearFinishedExitAnimation(t *testing.T) {
	runCase := func(reduceMotion bool) {
		m := app.NewModel()
		m.Connected = true
		m.Snapshot.DeviceID = "local"
		m.SessionID = "ses-parent"
		m.WorkspaceID = "ws-1"
		m.Inspectors["ses-parent"] = true
		m.Snapshot.Workspaces = []domain.Workspace{{ID: "ws-1", DeviceID: "local", Name: "shioji"}}
		m.Snapshot.Sessions = []domain.Session{{ID: "ses-parent", WorkspaceID: "ws-1", Title: "Parent"}}
		doneChild := domain.DelegatedChild{
			ID:              "ch-done",
			ParentSessionID: "ses-parent",
			DeviceID:        "local",
			SessionID:       "ses-done",
			Title:           "已完成的子任务",
			HarnessID:       "codex",
			State:           domain.DelegatedStateCompleted,
		}
		runningChild := domain.DelegatedChild{
			ID:              "ch-run",
			ParentSessionID: "ses-parent",
			DeviceID:        "local",
			SessionID:       "ses-run",
			Title:           "运行中的子任务",
			HarnessID:       "codex",
			State:           domain.DelegatedStateRunning,
		}
		m.Details["ses-parent"] = domain.SessionDetail{
			Session:           m.Snapshot.Sessions[0],
			HistoryLoaded:     true,
			DelegatedChildren: []domain.DelegatedChild{doneChild, runningChild},
		}
		v := New(m, app.NewController(""), "")
		var visible bool
		tester := n.NewTester(func(c *n.Context) {
			tTheme := applyAppearance(c, m.Preferences)
			n.Column(c).FillWidth().Background(tTheme.Background).Children(func() {
				visible = v.orchestratedChildrenSection(c, tTheme, m.DelegatedChildren("ses-parent"))
			})
		}, 360, 500)
		tester.SetPreferences(n.Preferences{ReduceMotion: reduceMotion})
		tester.Advance(time.Second)

		if !visible || !tester.HasText("已完成的子任务") || !tester.HasText("运行中的子任务") {
			t.Fatalf("reduceMotion=%v: expected both children visible initially", reduceMotion)
		}

		// Clear the completed child and advance halfway through the 180ms exit animation.
		d := m.Details["ses-parent"]
		d.DelegatedChildren = []domain.DelegatedChild{runningChild}
		m.Details["ses-parent"] = d
		tester.Frame()
		tester.Advance(90 * time.Millisecond)

		if reduceMotion {
			if tester.HasText("已完成的子任务") {
				t.Fatal("reduceMotion=true: cleared child should disappear immediately without lingering exit")
			}
		} else {
			if !tester.HasText("已完成的子任务") {
				t.Fatal("reduceMotion=false: expected cleared child to remain visible mid-exit at 90ms")
			}
			// Complete the 180ms exit animation.
			tester.Advance(120 * time.Millisecond)
			if tester.HasText("已完成的子任务") {
				t.Fatal("reduceMotion=false: cleared child should be fully gone after 180ms exit completes")
			}
		}
		if !tester.HasText("运行中的子任务") {
			t.Fatalf("reduceMotion=%v: remaining running child should still be visible", reduceMotion)
		}

		// Clear the last child and verify section collapses out cleanly.
		d.DelegatedChildren = nil
		m.Details["ses-parent"] = d
		tester.Frame()
		if !reduceMotion {
			tester.Advance(90 * time.Millisecond)
			if !visible {
				t.Fatal("reduceMotion=false: section should stay mounted while final child exits")
			}
		}
		tester.Advance(220 * time.Millisecond)
		if visible {
			t.Fatalf("reduceMotion=%v: section should report invisible once exit completes", reduceMotion)
		}
	}
	runCase(false)
	runCase(true)
}
