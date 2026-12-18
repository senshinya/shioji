package ui

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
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
func (r *orchStubRuntime) Validate(domain.RunConfig) error { return nil }
func (r *orchStubRuntime) Create(context.Context, domain.Session) (string, error) {
	return "thr-" + domain.NewID(), nil
}
func (r *orchStubRuntime) Resume(context.Context, domain.Session) error { return nil }
func (r *orchStubRuntime) Submit(context.Context, domain.Session, string, harness.TurnInput) (string, error) {
	return "turn-" + domain.NewID(), nil
}
func (r *orchStubRuntime) Steer(context.Context, domain.Session, string, string, harness.TurnInput) error {
	return nil
}
func (r *orchStubRuntime) Respond(domain.Answer) error                             { return nil }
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
		"子会话已完成 · 实现 JWT 刷新",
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
	if tester.HasText("2000ms 合批窗口") || tester.HasText("24 项单测通过") {
		t.Fatalf("compact Option A report must omit coalesce window jargon and inline summary prose")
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

func TestDelegationGroupTracksInspectorStatus(t *testing.T) {
	m := app.NewModel()
	m.Connected, m.ActiveConnection = true, "local"
	m.Snapshot.DeviceID = "mac"
	m.WorkspaceID, m.SessionID = "ws", "parent"
	m.Snapshot.Workspaces = []domain.Workspace{{ID: "ws", DeviceID: "mac", Name: "shioji", Folders: []string{"/tmp/shioji"}}}
	parent := domain.Session{ID: m.SessionID, WorkspaceID: m.WorkspaceID, Title: "ACK 稳定性评审", HarnessID: "codex", Status: domain.ExecutionRunning}
	m.Snapshot.Sessions = []domain.Session{parent}
	m.Inspectors[parent.ID] = true
	m.InspectorLayout.Groups = []app.InspectorGroup{{Views: []string{"changes", "agents"}, Selected: "agents"}}

	first := domain.DelegatedChild{ID: "a", ParentSessionID: parent.ID, DeviceID: "mac", SessionID: "deepseek",
		Title: "ACK 稳定性评审 · DeepSeek", HarnessID: "deepseek", Branch: "main", State: domain.DelegatedStateRunning, Phase: "已启动受管子会话"}
	second := first
	second.ID, second.SessionID, second.Title, second.HarnessID = "b", "gpt", "ACK 稳定性评审 · GPT", "codex"
	// Dispatch history and the worker's current projection are independent.
	group := &domain.DelegationGroup{Children: []domain.DelegatedChild{first, second}}
	m.Details[parent.ID] = domain.SessionDetail{
		Session: parent, HistoryLoaded: true, DelegatedChildren: []domain.DelegatedChild{second, first},
		Items: []domain.Item{{ID: "group", Kind: "delegation_group", Order: 1, Final: true, DelegationGroup: group}},
	}
	v := New(m, app.NewController(""), "")
	ui := n.NewTester(v.View, 1360, 760)
	defer ui.Close()
	defer v.CloseTransient()
	v.Sync()
	ui.Advance(time.Second)
	check := func(label string, count int) {
		t.Helper()
		got := 0
		for _, text := range ui.Texts() {
			if text == label {
				got++
			}
		}
		if got != count {
			t.Fatalf("got %d copies of %q, want %d: %v", got, label, count, ui.Texts())
		}
	}
	check("运行中", 4)
	update := func(state, phase string) {
		t.Helper()
		second.State, second.Phase = state, phase
		second.Revision++
		if err := m.ApplyEvent(domain.Event{Sequence: m.Sequence + 1, Type: "delegation.child", SessionID: parent.ID, DelegatedChild: &second}); err != nil {
			t.Fatal(err)
		}
		v.Sync()
		ui.Advance(time.Second)
	}
	update(domain.DelegatedStateCompleted, "已完成")
	check("已完成", 2)
	check("运行中", 2)
	check("已启动受管子会话 · main", 1)
	check("进行中状态", 2)
	row, ok := ui.Find("查看受管子会话：" + second.Title)
	status, found := ui.Find("已完成")
	if !ok || !found || !row.Contains(status.Center()) {
		t.Fatalf("completed status not on the GPT transcript row: row=%v status=%v", row, status)
	}
	update(domain.DelegatedStateRunning, "执行中")
	check("运行中", 4)
	check("执行中 · main", 1)
	update(domain.DelegatedStateCompleted, "已完成")
	second.Cleared = true
	update(domain.DelegatedStateCompleted, "已完成")
	check("未知", 1)
	check("运行中", 2)
	if group.Children[1].State != domain.DelegatedStateRunning || group.Children[1].Phase != first.Phase {
		t.Fatal("live updates rewrote the dispatch history")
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
		"interim":                          "进行中",
		"progress":                         "进行中",
		"blocked":                          "已阻塞",
		domain.DelegatedStateRunning:       "运行中",
		domain.DelegatedStateWaiting:       "等待中",
		domain.DelegatedStateCompleted:     "已完成",
		domain.DelegatedStateFailed:        "失败",
		domain.DelegatedStateStopped:       "已停止",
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
		changed := false
		for {
			select {
			case fn := <-ctrl.Updates:
				fn(m)
				changed = true
			default:
				if changed {
					v.Sync()
				}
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
	v.Sync()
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
		v.Sync()
		tester.Advance(20 * time.Millisecond)
		for _, s := range m.Snapshot.Sessions {
			if s.Lineage.IsDelegated() && tester.HasText(s.Title) {
				// Child title should only appear inside transcript/inspector, never as a top-level sidebar row.
				// Verify directly against navigationRows as well.
			}
		}
		var navRows []navigationRow
		probe := n.NewTester(func() {
			navRows = v.navigationRows()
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
		tester := n.NewTester(func() {
			tTheme := applyAppearance(m.Preferences)
			// TODO(mygo 1.0): .Background(tTheme.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			n.Column().Style(style.Width(style.Fill), style.Background(tTheme.Background)).Children(func() {
				visible = v.orchestratedChildrenSection(tTheme, m.DelegatedChildren("ses-parent"))
			})
		}, 360, 500)
		tester.SetPreferences(n.Preferences{ReduceMotion: reduceMotion})
		v.Sync()
		tester.Advance(time.Second)

		if !visible || !tester.HasText("已完成的子任务") || !tester.HasText("运行中的子任务") {
			t.Fatalf("reduceMotion=%v: expected both children visible initially", reduceMotion)
		}
		doneRect, _ := tester.Find("已完成的子任务")
		doneBand := n.Rect{X: 0, Y: doneRect.Y - 18, W: 360, H: doneRect.H + 46}
		rectInk := func(r n.Rect) int {
			im := tester.Image()
			b := im.Bounds()
			bg := im.RGBAAt(b.Max.X-2, b.Max.Y-2)
			x0 := max(b.Min.X, int(r.X))
			y0 := max(b.Min.Y, int(r.Y))
			x1 := min(b.Max.X, int(r.X+r.W))
			y1 := min(b.Max.Y, int(r.Y+r.H))
			count := 0
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					if im.RGBAAt(x, y) != bg {
						count++
					}
				}
			}
			return count
		}

		// Clear the completed child and advance halfway through the 180ms exit animation.
		d := m.Details["ses-parent"]
		d.DelegatedChildren = []domain.DelegatedChild{runningChild}
		m.Details["ses-parent"] = d
		v.Sync()
		tester.Advance(40 * time.Millisecond)

		if reduceMotion {
			if tester.HasText("已完成的子任务") || rectInk(doneBand) != 0 {
				t.Fatal("reduceMotion=true: cleared child should disappear immediately without lingering exit")
			}
		} else {
			midInk := rectInk(doneBand)
			if midInk == 0 {
				t.Fatal("reduceMotion=false: expected cleared child to remain visually exiting mid-exit at 90ms")
			}
			// Complete the 180ms exit animation.
			tester.Advance(150 * time.Millisecond)
			if tester.HasText("已完成的子任务") || rectInk(doneBand) != 0 {
				t.Fatalf("reduceMotion=false: cleared child should be fully gone after 180ms exit completes (ink=%d)", rectInk(doneBand))
			}
		}
		if !tester.HasText("运行中的子任务") {
			t.Fatalf("reduceMotion=%v: remaining running child should still be visible", reduceMotion)
		}

		// Clear the last child and verify section collapses out cleanly.
		nonBgPixels := func() int {
			im := tester.Image()
			b := im.Bounds()
			return rectInk(n.Rect{X: float32(b.Min.X), Y: float32(b.Min.Y), W: float32(b.Dx()), H: float32(b.Dy())})
		}
		d.DelegatedChildren = nil
		m.Details["ses-parent"] = d
		v.Sync()
		if !reduceMotion {
			tester.Advance(74 * time.Millisecond)
			if nonBgPixels() == 0 {
				t.Fatal("reduceMotion=false: section should remain visually animating out while final child exits")
			}
		}
		tester.Advance(220 * time.Millisecond)
		if tester.HasText("运行中的子任务") || tester.HasText("受管编排子会话") || nonBgPixels() != 0 {
			t.Fatalf("reduceMotion=%v: section should be fully gone once exit completes (pixels=%d)", reduceMotion, nonBgPixels())
		}
	}
	runCase(false)
	runCase(true)
}

func TestDelegationGroupClickOpensFocusesAndHighlightsChild(t *testing.T) {
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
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
				Title:       "并行改造",
				HarnessID:   "claude",
				Status:      domain.ExecutionRunning,
			}
			m.Snapshot.Sessions = []domain.Session{sess}
			m.WorkspaceID = "ws-1"
			m.SessionID = "ses-parent"
			// Inspector starts CLOSED and with no saved InspectorLayout.Groups or native Works.
			m.Inspectors["ses-parent"] = false

			children := []domain.DelegatedChild{
				{
					ID:              "ch-1",
					ParentSessionID: "ses-parent",
					DeviceID:        "mac-studio",
					WorkspaceID:     "ws-1",
					SessionID:       "ses-c1",
					Title:           "子任务 Alpha",
					HarnessID:       "codex",
					State:           domain.DelegatedStateRunning,
					StartedAt:       time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC),
				},
				{
					ID:              "ch-2",
					ParentSessionID: "ses-parent",
					DeviceID:        "mac-studio",
					WorkspaceID:     "ws-1",
					SessionID:       "ses-c2",
					Title:           "子任务 Beta",
					HarnessID:       "codex",
					State:           domain.DelegatedStateRunning,
					StartedAt:       time.Date(2026, 12, 8, 10, 1, 0, 0, time.UTC),
				},
			}
			m.Details["ses-parent"] = domain.SessionDetail{
				Session:           sess,
				HistoryLoaded:     true,
				DelegatedChildren: children,
				Items: []domain.Item{{
					ID:              "it-del-1",
					Kind:            "delegation_group",
					Order:           1,
					Final:           true,
					DelegationGroup: &domain.DelegationGroup{Children: children},
				}},
			}

			v := New(m, app.NewController(""), "")
			tester := n.NewTester(v.View, 1280, 900)
			tester.SetDark(dark)
			v.Sync()
			tester.Advance(time.Second)

			// 1. Inspector is closed: clicking child Beta opens inspector directly to "agents"
			//    and visibly highlights child Beta with two distinct flashes.
			if err := tester.Click("查看受管子会话：子任务 Beta"); err != nil {
				t.Fatalf("click child Beta when closed: %v", err)
			}
			tester.Advance(180 * time.Millisecond)

			if !m.Inspectors["ses-parent"] {
				t.Fatal("expected inspector to open after clicking delegated child")
			}
			if !tester.HasText("受管编排子会话（2）") {
				t.Fatal("expected agents tab with orchestrated children to be visible")
			}
			if v.delegatedHighlight == nil || v.delegatedHighlight.ChildID != "ch-2" {
				t.Fatalf("expected delegatedHighlight to target ch-2, got %+v", v.delegatedHighlight)
			}
			alphaRect, ok := tester.Find("受管子会话：子任务 Alpha")
			if !ok {
				t.Fatal("expected Alpha card in inspector")
			}
			betaRect, ok := tester.Find("受管子会话：子任务 Beta")
			if !ok {
				t.Fatal("expected Beta card in inspector")
			}
			img := tester.Image()
			alphaBg := img.RGBAAt(int(alphaRect.X+alphaRect.W-6), int(alphaRect.Y+alphaRect.H-6))
			betaBg := img.RGBAAt(int(betaRect.X+betaRect.W-6), int(betaRect.Y+betaRect.H-6))
			if alphaBg == betaBg {
				t.Fatalf("expected pulse 1 Beta card surface (%v) to differ from resting Alpha card (%v)", betaBg, alphaBg)
			}
			// Valley between flash 1 and flash 2 (~470ms from start -> +290ms).
			tester.Advance(290 * time.Millisecond)
			valleyImg := tester.Image()
			valleyAlpha := valleyImg.RGBAAt(int(alphaRect.X+alphaRect.W-6), int(alphaRect.Y+alphaRect.H-6))
			valleyBeta := valleyImg.RGBAAt(int(betaRect.X+betaRect.W-6), int(betaRect.Y+betaRect.H-6))
			if valleyBeta != valleyAlpha {
				t.Fatalf("expected valley between flashes to return to resting surface (%v vs %v)", valleyBeta, valleyAlpha)
			}
			// Flash 2 peak (~680ms from start -> +210ms).
			tester.Advance(210 * time.Millisecond)
			pulse2Img := tester.Image()
			pulse2Alpha := pulse2Img.RGBAAt(int(alphaRect.X+alphaRect.W-6), int(alphaRect.Y+alphaRect.H-6))
			pulse2Beta := pulse2Img.RGBAAt(int(betaRect.X+betaRect.W-6), int(betaRect.Y+betaRect.H-6))
			if pulse2Beta == pulse2Alpha {
				t.Fatalf("expected pulse 2 Beta surface (%v) to highlight again vs Alpha (%v)", pulse2Beta, pulse2Alpha)
			}

			// 2. Highlight fades out cleanly after full two-flash duration.
			tester.Advance(800 * time.Millisecond)
			if v.delegatedHighlight != nil {
				t.Fatalf("expected highlight to clear after duration, got %+v", v.delegatedHighlight)
			}
			settledImg := tester.Image()
			settledAlphaBg := settledImg.RGBAAt(int(alphaRect.X+alphaRect.W-6), int(alphaRect.Y+alphaRect.H-6))
			settledBetaBg := settledImg.RGBAAt(int(betaRect.X+betaRect.W-6), int(betaRect.Y+betaRect.H-6))
			if settledAlphaBg != settledBetaBg {
				t.Fatalf("expected settled Beta surface (%v) to match resting Alpha surface (%v)", settledBetaBg, settledAlphaBg)
			}

			// 3. Inspector ALREADY OPEN on "agents": clicking child Alpha highlights Alpha.
			if err := tester.Click("查看受管子会话：子任务 Alpha"); err != nil {
				t.Fatalf("click child Alpha when open on agents: %v", err)
			}
			tester.Advance(150 * time.Millisecond)
			if v.delegatedHighlight == nil || v.delegatedHighlight.ChildID != "ch-1" {
				t.Fatalf("expected highlight to switch to ch-1, got %+v", v.delegatedHighlight)
			}
			seq1 := v.delegatedHighlight.Sequence
			img2 := tester.Image()
			alphaHi := img2.RGBAAt(int(alphaRect.X+alphaRect.W-6), int(alphaRect.Y+alphaRect.H-6))
			betaRest := img2.RGBAAt(int(betaRect.X+betaRect.W-6), int(betaRect.Y+betaRect.H-6))
			if alphaHi == betaRest {
				t.Fatalf("expected Alpha to be highlighted (%v) vs resting Beta (%v)", alphaHi, betaRest)
			}

			// 4. Re-clicking the SAME child Alpha re-triggers a fresh highlight sequence.
			if err := tester.Click("查看受管子会话：子任务 Alpha"); err != nil {
				t.Fatalf("re-click child Alpha: %v", err)
			}
			tester.Frame()
			if v.delegatedHighlight == nil || v.delegatedHighlight.Sequence <= seq1 {
				t.Fatalf("expected re-click to advance highlight sequence beyond %d, got %+v", seq1, v.delegatedHighlight)
			}

			// 5. Inspector ALREADY OPEN on another tab ("changes"): clicking child Beta
			//    switches back to "agents" and highlights Beta.
			for i := range m.InspectorLayout.Groups {
				if m.InspectorLayout.Groups[i].Selected == "agents" {
					m.InspectorLayout.Groups[i].Selected = "changes"
				}
			}
			v.changesFor("ses-parent").WorkGroups = app.CloneInspectorGroups(m.InspectorLayout.Groups)
			tester.Advance(400 * time.Millisecond)
			if err := tester.Click("查看受管子会话：子任务 Beta"); err != nil {
				t.Fatalf("click child Beta when inspector open on changes: %v", err)
			}
			tester.Advance(300 * time.Millisecond)
			if !tester.HasText("受管编排子会话（2）") {
				t.Fatal("expected inspector to switch from changes back to agents tab")
			}
			if v.delegatedHighlight == nil || v.delegatedHighlight.ChildID != "ch-2" {
				t.Fatalf("expected highlight on ch-2 after switching tab, got %+v", v.delegatedHighlight)
			}
		})
	}
}

func TestDelegationGroupClickExitsWorkDetailAndScrollsIntoView(t *testing.T) {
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
		Title:       "长子会话列表",
		HarnessID:   "claude",
		Status:      domain.ExecutionRunning,
	}
	m.Snapshot.Sessions = []domain.Session{sess}
	m.WorkspaceID = "ws-1"
	m.SessionID = "ses-parent"
	m.Inspectors["ses-parent"] = true
	m.InspectorLayout = app.InspectorLayout{
		Groups: []app.InspectorGroup{{Views: []string{"changes", "agents"}, Selected: "agents"}},
	}

	var children []domain.DelegatedChild
	for i := 0; i < 8; i++ {
		children = append(children, domain.DelegatedChild{
			ID:              "ch-" + string(rune('1'+i)),
			ParentSessionID: "ses-parent",
			DeviceID:        "mac-studio",
			WorkspaceID:     "ws-1",
			SessionID:       "ses-c" + string(rune('1'+i)),
			Title:           "并行子任务 #" + string(rune('1'+i)),
			HarnessID:       "codex",
			Branch:          "shioji/wt-" + string(rune('1'+i)),
			State:           domain.DelegatedStateRunning,
			StartedAt:       time.Date(2026, 12, 8, 10, i, 0, 0, time.UTC),
		})
	}
	m.Details["ses-parent"] = domain.SessionDetail{
		Session:           sess,
		HistoryLoaded:     true,
		DelegatedChildren: children,
		Items: []domain.Item{{
			ID:              "it-del-scroll",
			Kind:            "delegation_group",
			Order:           1,
			Final:           true,
			DelegationGroup: &domain.DelegationGroup{Children: children},
		}},
	}

	v := New(m, app.NewController(""), "")
	// Simulate being drilled into a native subagent detail while inspector is open.
	p := v.workPanel("agents")
	p.selected = "native-sub-1"

	tester := n.NewTester(v.View, 1280, 560)
	tester.SetPreferences(n.Preferences{ReduceMotion: true})
	v.Sync()
	tester.Advance(500 * time.Millisecond)

	// Click the last child (#8) which is below the fold of the 560px viewport.
	if err := tester.Click("查看受管子会话：并行子任务 #8"); err != nil {
		t.Fatalf("click child #8: %v", err)
	}
	tester.Advance(100 * time.Millisecond)

	if p.selected != "" {
		t.Fatalf("expected native subagent detail selection to clear, got %q", p.selected)
	}
	if v.delegatedHighlight == nil || v.delegatedHighlight.ChildID != "ch-8" {
		t.Fatalf("expected highlight on ch-8, got %+v", v.delegatedHighlight)
	}
	scrollRect, ok := tester.Find("受管编排子会话列表")
	if !ok {
		t.Fatal("expected orchestrated children scroll container")
	}
	cardRect, ok := tester.Find("受管子会话：并行子任务 #8")
	if !ok {
		t.Fatal("expected card #8 in inspector")
	}
	if cardRect.Y < scrollRect.Y || cardRect.Y+cardRect.H > scrollRect.Y+scrollRect.H+1 {
		t.Fatalf("expected card #8 (%+v) to scroll within viewport (%+v)", cardRect, scrollRect)
	}

	// Under ReduceMotion, highlight clears cleanly after delegatedHighlightReducedDuration.
	tester.Advance(delegatedHighlightReducedDuration + 50*time.Millisecond)
	if v.delegatedHighlight != nil {
		t.Fatalf("expected ReduceMotion highlight to clear, got %+v", v.delegatedHighlight)
	}
}

// TestDelegationChildHighlightRecording captures native Retina frame sequences
// (light and dark) demonstrating clicking managed child sessions in the
// conversation when the right sidebar is closed, open on "子 Agent" (including
// scroll-into-view and re-click), and open on "更改".
func TestDelegationChildHighlightRecording(t *testing.T) {
	dir := os.Getenv("SHIOJI_DELEGATION_HIGHLIGHT_RECORDING")
	if dir == "" {
		t.Skip("set SHIOJI_DELEGATION_HIGHLIGHT_RECORDING to capture native frames")
	}
	for _, dark := range []bool{false, true} {
		themeName := "light"
		if dark {
			themeName = "dark"
		}
		t.Run(themeName, func(t *testing.T) {
			outDir := filepath.Join(dir, themeName)
			t.Setenv("SHIOJI_SKILL_SNAPSHOTS", outDir)

			m := app.NewModel()
			m.Connected = true
			m.ActiveConnection = "local"
			m.Snapshot.DeviceID = "mac-studio"
			m.Snapshot.Workspaces = []domain.Workspace{{
				ID:       "ws-1",
				DeviceID: "mac-studio",
				Name:     "shioji-server",
				Folders:  []string{"/Users/dev/shioji-server"},
			}}
			sess := domain.Session{
				ID:          "ses-parent",
				WorkspaceID: "ws-1",
				Title:       "并行重构认证链路",
				HarnessID:   "claude",
				Status:      domain.ExecutionRunning,
			}
			m.Snapshot.Sessions = []domain.Session{sess}
			m.WorkspaceID = "ws-1"
			m.SessionID = "ses-parent"
			m.Inspectors["ses-parent"] = false

			baseTime := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
			children := []domain.DelegatedChild{
				{
					ID:              "ch-1",
					ParentSessionID: "ses-parent",
					DeviceID:        "mac-studio",
					WorkspaceID:     "ws-1",
					SessionID:       "ses-c1",
					Title:           "前端 E2E 快照",
					HarnessID:       "codex",
					Branch:          "shioji/wt-e2e",
					Phase:           "等待审批执行命令",
					State:           domain.DelegatedStateApproval,
					StartedAt:       baseTime,
				},
				{
					ID:              "ch-2",
					ParentSessionID: "ses-parent",
					DeviceID:        "mac-studio",
					WorkspaceID:     "ws-1",
					SessionID:       "ses-c2",
					Title:           "实现 JWT 刷新",
					HarnessID:       "codex",
					Branch:          "shioji/wt-jwt",
					Phase:           "编写 refresh token 轮换单测",
					State:           domain.DelegatedStateRunning,
					StartedAt:       baseTime.Add(time.Minute),
				},
				{
					ID:              "ch-3",
					ParentSessionID: "ses-parent",
					DeviceID:        "mac-studio",
					WorkspaceID:     "ws-1",
					SessionID:       "ses-c3",
					Title:           "并发压测",
					HarnessID:       "codex",
					Branch:          "shioji/wt-bench",
					Phase:           "检查连接池上限",
					State:           domain.DelegatedStateRunning,
					StartedAt:       baseTime.Add(2 * time.Minute),
				},
				{
					ID:              "ch-4",
					ParentSessionID: "ses-parent",
					DeviceID:        "mac-studio",
					WorkspaceID:     "ws-1",
					SessionID:       "ses-c4",
					Title:           "审计日志脱敏",
					HarnessID:       "codex",
					Branch:          "shioji/wt-audit",
					Phase:           "过滤私密请求头",
					State:           domain.DelegatedStateRunning,
					StartedAt:       baseTime.Add(3 * time.Minute),
				},
				{
					ID:              "ch-5",
					ParentSessionID: "ses-parent",
					DeviceID:        "mac-studio",
					WorkspaceID:     "ws-1",
					SessionID:       "ses-c5",
					Title:           "会话迁移校验",
					HarnessID:       "codex",
					Branch:          "shioji/wt-migrate",
					Isolation:       domain.IsolationWorktree,
					Phase:           "全部用例通过",
					State:           domain.DelegatedStateCompleted,
					StartedAt:       baseTime.Add(4 * time.Minute),
				},
				{
					ID:              "ch-6",
					ParentSessionID: "ses-parent",
					DeviceID:        "mac-studio",
					WorkspaceID:     "ws-1",
					SessionID:       "ses-c6",
					Title:           "归档策略校验",
					HarnessID:       "codex",
					Branch:          "shioji/wt-archive",
					Isolation:       domain.IsolationWorktree,
					Phase:           "已核对归档回收语义",
					State:           domain.DelegatedStateCompleted,
					StartedAt:       baseTime.Add(5 * time.Minute),
				},
			}
			m.Details["ses-parent"] = domain.SessionDetail{
				Session:           sess,
				HistoryLoaded:     true,
				DelegatedChildren: children,
				Items: []domain.Item{
					{
						ID:     "it-user-1",
						TurnID: "turn-1",
						Kind:   "user",
						Order:  1,
						Final:  true,
						Text:   "把认证链路改造、并发压测、日志脱敏和归档校验拆成并行子会话推进。",
					},
					{
						ID:     "it-asst-1",
						TurnID: "turn-1",
						Kind:   "assistant",
						Order:  2,
						Final:  true,
						Text:   "已将 6 项独立任务派发为受管子会话并行执行，点击下方任意子会话可在右侧检查器定位并高亮。",
					},
					{
						ID:              "it-del-1",
						TurnID:          "turn-1",
						Kind:            "delegation_group",
						Order:           3,
						Final:           true,
						DelegationGroup: &domain.DelegationGroup{Children: children},
					},
				},
			}

			v := New(m, app.NewController(""), "")
			ui := n.NewTester(v.View, 1240, 740)
			ui.SetScale(2)
			ui.SetDark(dark)
			v.Sync()
			ui.Advance(time.Second)

			hoverLabel := func(label string) {
				t.Helper()
				r, ok := ui.Find(label)
				if !ok {
					t.Fatalf("missing hover target %q", label)
				}
				ui.MoveTo(n.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
			}
			clickLabel := func(label string) {
				t.Helper()
				if err := ui.Click(label); err != nil {
					t.Fatalf("click %q: %v", label, err)
				}
			}

			const totalFrames = 390 // 13s @ 30fps
			for frame := range totalFrames {
				switch frame {
				case 10:
					// Hover child #2 while inspector is closed.
					hoverLabel("查看受管子会话：实现 JWT 刷新")
				case 24:
					// Click child #2 -> inspector opens to "子 Agent" and highlights child #2.
					clickLabel("查看受管子会话：实现 JWT 刷新")
				case 90:
					// Hover child #1 while inspector is already open on "子 Agent".
					hoverLabel("查看受管子会话：前端 E2E 快照")
				case 102:
					// Click child #1 -> immediately highlights child #1.
					clickLabel("查看受管子会话：前端 E2E 快照")
				case 150:
					// Hover child #6 (below fold in inspector).
					hoverLabel("查看受管子会话：归档策略校验")
				case 162:
					// Click child #6 -> scrolls overflowing list into view + highlights child #6.
					clickLabel("查看受管子会话：归档策略校验")
				case 228:
					// Re-click child #6 -> re-triggers highlight pulse.
					clickLabel("查看受管子会话：归档策略校验")
				case 288:
					// Switch inspector to "更改" tab while keeping inspector open.
					clickLabel("更改")
				case 304:
					hoverLabel("查看受管子会话：并发压测")
				case 315:
					// Click child #3 while inspector is open on "更改" -> switches back to "子 Agent",
					// scrolls to child #3, and highlights it.
					clickLabel("查看受管子会话：并发压测")
				}
				ui.Advance(time.Second / 30)
				saveNativeSkillImage(t, ui, fmt.Sprintf("frame-%04d.png", frame))
			}
		})
	}
}
