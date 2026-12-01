package claudecode

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/store"
)

func newTaskTestRuntime(t *testing.T, home string, events *[]domain.Event) (*runtime, *activeTurn) {
	t.Helper()
	now := time.Now().UTC()
	turn := &activeTurn{
		turn:  domain.Turn{ID: "turn-1", Status: domain.ExecutionRunning, StartedAt: &now},
		uuid:  "turn-1",
		items: map[string]domain.Item{},
		tools: map[string]string{},
	}
	r := &runtime{
		config:  configuration{Key: "secret-api-key"},
		home:    home,
		session: domain.Session{ID: "sess-1", ThreadID: "11111111-1111-1111-1111-111111111111"},
		turn:    turn,
		done:    make(chan struct{}),
		opts: harness.StartOptions{OnEvent: func(e domain.Event) error {
			*events = append(*events, e)
			return nil
		}},
	}
	return r, turn
}

func TestClaudeTodoWriteProjectsPlanAndSuppressesToolItem(t *testing.T) {
	var events []domain.Event
	r, _ := newTaskTestRuntime(t, t.TempDir(), &events)

	// Streaming content_block_start for TodoWrite must not emit a tool item.
	if err := r.processFrame(frame{
		Type:            "stream_event",
		UserMessageUUID: "turn-1",
		Event: struct {
			Type         string
			Index        int
			Message      struct{ ID string }
			ContentBlock content `json:"content_block"`
			Delta        struct{ Type, Text, Thinking string }
		}{
			Type:         "content_block_start",
			Index:        0,
			ContentBlock: content{Type: "tool_use", ID: "toolu_todo_1", Name: "TodoWrite"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 {
		t.Fatalf("expected no events on streaming TodoWrite start, got %+v", events)
	}

	// Complete assistant tool_use publishes plan with activeForm for in_progress and redacts secrets.
	if err := r.processFrame(frame{
		Type:            "assistant",
		UserMessageUUID: "turn-1",
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			ID: "msg-1",
			Content: contentBlocks{{
				Type: "tool_use",
				ID:   "toolu_todo_1",
				Name: "TodoWrite",
				Input: json.RawMessage(`{"todos":[
					{"content":"Inspect secret-api-key config","status":"completed","activeForm":"Inspecting config"},
					{"content":"Run tests","status":"in_progress","activeForm":"Running tests for secret-api-key"},
					{"content":"Ship change","status":"pending","activeForm":"Shipping change"}
				]}`),
			}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// tool_result for TodoWrite must also be suppressed.
	if err := r.processFrame(frame{
		Type:            "user",
		UserMessageUUID: "turn-1",
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			Content: contentBlocks{{
				Type:      "tool_result",
				ToolUseID: "toolu_todo_1",
				Content:   json.RawMessage(`"Todos have been modified successfully"`),
			}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Empty todos clears the checklist.
	if err := r.processFrame(frame{
		Type:            "assistant",
		UserMessageUUID: "turn-1",
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			ID: "msg-2",
			Content: contentBlocks{{
				Type:  "tool_use",
				ID:    "toolu_todo_2",
				Name:  "TodoWrite",
				Input: json.RawMessage(`{"todos":[]}`),
			}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	if len(events) != 2 {
		t.Fatalf("expected 2 plan events and zero tool items, got %d: %+v", len(events), events)
	}
	for _, ev := range events {
		if ev.Type != "plan" || ev.Plan == nil {
			t.Fatalf("expected only plan events, got %+v", ev)
		}
	}
	wantFirst := []domain.PlanStep{
		{Text: "Inspect •••• config", Status: "completed"},
		{Text: "Running tests for ••••", Status: "running"},
		{Text: "Ship change", Status: "pending"},
	}
	if !slices.Equal(events[0].Plan.Steps, wantFirst) {
		t.Fatalf("unexpected first TodoWrite steps:\n got: %+v\nwant: %+v", events[0].Plan.Steps, wantFirst)
	}
	if len(events[1].Plan.Steps) != 0 || events[1].Plan.Steps == nil {
		t.Fatalf("expected empty non-nil steps slice on clear, got %#v", events[1].Plan.Steps)
	}
}

func TestClaudeTaskToolsLifecycleParallelTextAndErrors(t *testing.T) {
	var events []domain.Event
	r, _ := newTaskTestRuntime(t, t.TempDir(), &events)

	// TaskCreate with structured sidecar.
	if err := r.processFrame(frame{
		Type:            "assistant",
		UserMessageUUID: "turn-1",
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			ID: "msg-1",
			Content: contentBlocks{{
				Type:  "tool_use",
				ID:    "toolu_c1",
				Name:  "TaskCreate",
				Input: json.RawMessage(`{"subject":"Audit adapter","activeForm":"Auditing adapter"}`),
			}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 {
		t.Fatalf("TaskCreate tool_use must not emit item or plan before tool_result: %+v", events)
	}
	if err := r.processFrame(frame{
		Type:            "user",
		UserMessageUUID: "turn-1",
		ToolUseResult:   json.RawMessage(`{"task":{"id":"1","subject":"Audit adapter"}}`),
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			Content: contentBlocks{{
				Type:      "tool_result",
				ToolUseID: "toolu_c1",
				Content:   json.RawMessage(`"Task #1 created successfully: Audit adapter"`),
			}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Parallel TaskCreate + TaskUpdate + TaskGet in a single frame (sidecar unavailable -> plain-text fallback).
	if err := r.processFrame(frame{
		Type:            "assistant",
		UserMessageUUID: "turn-1",
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			ID: "msg-2",
			Content: contentBlocks{
				{
					Type:  "tool_use",
					ID:    "toolu_c2",
					Name:  "TaskCreate",
					Input: json.RawMessage(`{"subject":"Add unit tests","activeForm":"Adding unit tests"}`),
				},
				{
					Type:  "tool_use",
					ID:    "toolu_u1",
					Name:  "TaskUpdate",
					Input: json.RawMessage(`{"taskId":"1","status":"in_progress"}`),
				},
				{
					Type:  "tool_use",
					ID:    "toolu_g1",
					Name:  "TaskGet",
					Input: json.RawMessage(`{"taskId":"1"}`),
				},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.processFrame(frame{
		Type:            "user",
		UserMessageUUID: "turn-1",
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			Content: contentBlocks{
				{
					Type:      "tool_result",
					ToolUseID: "toolu_c2",
					Content:   json.RawMessage(`"Task #2 created successfully: Add unit tests"`),
				},
				{
					Type:      "tool_result",
					ToolUseID: "toolu_u1",
					Content:   json.RawMessage(`"Updated task #1 status"`),
				},
				{
					Type:      "tool_result",
					ToolUseID: "toolu_g1",
					Content:   json.RawMessage(`"Task #1: Audit adapter"`),
				},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Failed TaskUpdate (both structured success:false and plain-text not found) must not mutate state.
	if err := r.processFrame(frame{
		Type:            "assistant",
		UserMessageUUID: "turn-1",
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			ID: "msg-3",
			Content: contentBlocks{
				{Type: "tool_use", ID: "toolu_bad1", Name: "TaskUpdate", Input: json.RawMessage(`{"taskId":"1","status":"deleted"}`)},
				{Type: "tool_use", ID: "toolu_bad2", Name: "TaskUpdate", Input: json.RawMessage(`{"taskId":"2","status":"completed"}`)},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.processFrame(frame{
		Type:            "user",
		UserMessageUUID: "turn-1",
		ToolUseResult:   json.RawMessage(`{"success":false,"taskId":"1","error":"Task #1 not found"}`),
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			Content: contentBlocks{{Type: "tool_result", ToolUseID: "toolu_bad1", Content: json.RawMessage(`"Task #1 not found"`)}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.processFrame(frame{
		Type:            "user",
		UserMessageUUID: "turn-1",
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			Content: contentBlocks{{Type: "tool_result", ToolUseID: "toolu_bad2", Content: json.RawMessage(`"Task #2 not found"`)}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// TaskList plain-text reconciliation preserves cached activeForm and strips owner / blocked-by metadata.
	if err := r.processFrame(frame{
		Type:            "assistant",
		UserMessageUUID: "turn-1",
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			ID:      "msg-4",
			Content: contentBlocks{{Type: "tool_use", ID: "toolu_list", Name: "TaskList", Input: json.RawMessage(`{}`)}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.processFrame(frame{
		Type:            "user",
		UserMessageUUID: "turn-1",
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			Content: contentBlocks{{
				Type:      "tool_result",
				ToolUseID: "toolu_list",
				Content:   json.RawMessage(`"#1 [completed] Audit adapter (lead)\n#2 [in_progress] Add unit tests (worker-1) [blocked by #1]"`),
			}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Delete task #1 via TaskUpdate.
	if err := r.processFrame(frame{
		Type:            "assistant",
		UserMessageUUID: "turn-1",
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			ID:      "msg-5",
			Content: contentBlocks{{Type: "tool_use", ID: "toolu_del", Name: "TaskUpdate", Input: json.RawMessage(`{"taskId":"1","status":"deleted"}`)}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.processFrame(frame{
		Type:            "user",
		UserMessageUUID: "turn-1",
		ToolUseResult:   json.RawMessage(`{"success":true,"taskId":"1","statusChange":{"from":"completed","to":"deleted"}}`),
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			Content: contentBlocks{{Type: "tool_result", ToolUseID: "toolu_del", Content: json.RawMessage(`"Updated task #1 status"`)}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// TaskList plain-text "No tasks found" clears remaining tasks.
	if err := r.processFrame(frame{
		Type:            "assistant",
		UserMessageUUID: "turn-1",
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			ID:      "msg-6",
			Content: contentBlocks{{Type: "tool_use", ID: "toolu_empty", Name: "TaskList", Input: json.RawMessage(`{}`)}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.processFrame(frame{
		Type:            "user",
		UserMessageUUID: "turn-1",
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			Content: contentBlocks{{Type: "tool_result", ToolUseID: "toolu_empty", Content: json.RawMessage(`"No tasks found"`)}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	for _, ev := range events {
		if ev.Type != "plan" || ev.Plan == nil {
			t.Fatalf("expected only plan events (all task tool items suppressed), got %+v", ev)
		}
	}
	// Expect: after c1, after c2, after u1, after list, after del, after empty = 6 plan events.
	if len(events) != 6 {
		t.Fatalf("expected 6 plan events, got %d: %+v", len(events), events)
	}
	// After u1: #1 uses activeForm ("Auditing adapter"), #2 is pending.
	wantAfterU1 := []domain.PlanStep{
		{Text: "Auditing adapter", Status: "running"},
		{Text: "Add unit tests", Status: "pending"},
	}
	if !slices.Equal(events[2].Plan.Steps, wantAfterU1) {
		t.Fatalf("unexpected steps after u1:\n got: %+v\nwant: %+v", events[2].Plan.Steps, wantAfterU1)
	}
	// After TaskList: #1 completed uses subject, #2 running retains cached activeForm ("Adding unit tests").
	wantAfterList := []domain.PlanStep{
		{Text: "Audit adapter", Status: "completed"},
		{Text: "Adding unit tests", Status: "running"},
	}
	if !slices.Equal(events[3].Plan.Steps, wantAfterList) {
		t.Fatalf("unexpected steps after TaskList:\n got: %+v\nwant: %+v", events[3].Plan.Steps, wantAfterList)
	}
	// After delete #1: only #2 remains.
	wantAfterDel := []domain.PlanStep{
		{Text: "Adding unit tests", Status: "running"},
	}
	if !slices.Equal(events[4].Plan.Steps, wantAfterDel) {
		t.Fatalf("unexpected steps after delete:\n got: %+v\nwant: %+v", events[4].Plan.Steps, wantAfterDel)
	}
	// After "No tasks found": empty non-nil steps.
	if len(events[5].Plan.Steps) != 0 || events[5].Plan.Steps == nil {
		t.Fatalf("expected empty non-nil steps after No tasks found, got %#v", events[5].Plan.Steps)
	}
}

func TestClaudeTaskListDiskFallbackOnResume(t *testing.T) {
	home := t.TempDir()
	var events []domain.Event
	r, _ := newTaskTestRuntime(t, home, &events)

	taskDir := filepath.Join(home, "tasks", r.session.ThreadID)
	if err := os.MkdirAll(taskDir, 0700); err != nil {
		t.Fatal(err)
	}
	writeTask := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(taskDir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeTask("10.json", `{"id":"10","subject":"Tenth task","status":"pending"}`)
	writeTask("2.json", `{"id":"2","subject":"Second task","status":"pending","activeForm":"Working on second"}`)
	writeTask("1.json", `{"id":"1","subject":"First task","status":"completed"}`)
	writeTask("3.json", `{"id":"3","subject":"Internal","status":"pending","metadata":{"_internal":true}}`)
	writeTask("4.json", `{"id":"4","subject":"Deleted","status":"deleted"}`)

	// After resume, first task tool is TaskUpdate without a preceding TaskList.
	if err := r.processFrame(frame{
		Type:            "assistant",
		UserMessageUUID: "turn-1",
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			ID:      "msg-1",
			Content: contentBlocks{{Type: "tool_use", ID: "toolu_u2", Name: "TaskUpdate", Input: json.RawMessage(`{"taskId":"2","status":"in_progress"}`)}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.processFrame(frame{
		Type:            "user",
		UserMessageUUID: "turn-1",
		ToolUseResult:   json.RawMessage(`{"success":true,"taskId":"2"}`),
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			Content: contentBlocks{{Type: "tool_result", ToolUseID: "toolu_u2", Content: json.RawMessage(`"Updated task #2 status"`)}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	if len(events) != 1 || events[0].Type != "plan" || events[0].Plan == nil {
		t.Fatalf("expected 1 plan event, got %+v", events)
	}
	want := []domain.PlanStep{
		{Text: "First task", Status: "completed"},
		{Text: "Working on second", Status: "running"},
		{Text: "Tenth task", Status: "pending"},
	}
	if !slices.Equal(events[0].Plan.Steps, want) {
		t.Fatalf("disk fallback steps mismatch:\n got: %+v\nwant: %+v", events[0].Plan.Steps, want)
	}
}

func TestClaudeSubagentTaskToolsSyncPlanAndSuppressWorkItems(t *testing.T) {
	var events []domain.Event
	r, _ := newTaskTestRuntime(t, t.TempDir(), &events)
	r.work = map[string]domain.WorkActivity{
		"agent-1": {ID: "work-1", TurnID: "turn-1", Kind: "agent", State: "running"},
	}
	r.workCalls = map[string]string{"toolu_agent": "agent-1"}

	// Subagent invokes TodoWrite (ignored for main plan & suppressed) and TaskCreate (synced to main plan & suppressed).
	if err := r.processFrame(frame{
		Type:            "assistant",
		ParentToolUseID: "toolu_agent",
		AgentID:         "agent-1",
		UUID:            "sub-1",
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			ID: "sub-msg-1",
			Content: contentBlocks{
				{Type: "tool_use", ID: "sub_todo", Name: "TodoWrite", Input: json.RawMessage(`{"todos":[{"content":"Private subagent note","status":"in_progress"}]}`)},
				{Type: "tool_use", ID: "sub_create", Name: "TaskCreate", Input: json.RawMessage(`{"subject":"Shared subagent task","activeForm":"Running subagent task"}`)},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.processFrame(frame{
		Type:            "user",
		ParentToolUseID: "toolu_agent",
		AgentID:         "agent-1",
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			Content: contentBlocks{
				{Type: "tool_result", ToolUseID: "sub_todo", Content: json.RawMessage(`"ok"`)},
				{Type: "tool_result", ToolUseID: "sub_create", Content: json.RawMessage(`"Task #1 created successfully: Shared subagent task"`)},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	if len(events) != 1 || events[0].Type != "plan" || events[0].Plan == nil {
		t.Fatalf("expected 1 plan event and no work.item events, got %+v", events)
	}
	want := []domain.PlanStep{{Text: "Shared subagent task", Status: "pending"}}
	if !slices.Equal(events[0].Plan.Steps, want) {
		t.Fatalf("subagent plan mismatch:\n got: %+v\nwant: %+v", events[0].Plan.Steps, want)
	}

	// Untracked/synchronous subagent (no entry in r.work) still syncs shared TaskUpdate.
	if err := r.processFrame(frame{
		Type:            "assistant",
		ParentToolUseID: "toolu_sync_agent",
		UUID:            "sub-2",
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			ID:      "sub-msg-2",
			Content: contentBlocks{{Type: "tool_use", ID: "sub_update", Name: "TaskUpdate", Input: json.RawMessage(`{"taskId":"1","status":"completed"}`)}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.processFrame(frame{
		Type:            "user",
		ParentToolUseID: "toolu_sync_agent",
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			Content: contentBlocks{{Type: "tool_result", ToolUseID: "sub_update", Content: json.RawMessage(`"Updated task #1 status"`)}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || len(events[1].Plan.Steps) != 1 || events[1].Plan.Steps[0].Status != "completed" {
		t.Fatalf("expected untracked subagent TaskUpdate to complete task, got %+v", events)
	}
}

func TestClaudeChecklistToolsCoexistWithExitPlanModeInStore(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ws, err := st.CreateWorkspace("W", []string{"/tmp"})
	if err != nil {
		t.Fatal(err)
	}
	op, err := st.Accept(domain.Submission{
		OperationID: "op-1",
		WorkspaceID: ws.ID,
		HarnessID:   "claude",
		Text:        "plan and track",
	})
	if err != nil {
		t.Fatal(err)
	}

	var events []domain.Event
	r, turn := newTaskTestRuntime(t, t.TempDir(), &events)
	r.session.ID = op.SessionID
	turn.plan = true

	if err := r.processFrame(frame{
		Type:            "assistant",
		UserMessageUUID: "turn-1",
		Message: struct {
			ID      string
			Content contentBlocks
		}{
			ID: "msg-1",
			Content: contentBlocks{
				{Type: "tool_use", ID: "toolu_todo", Name: "TodoWrite", Input: json.RawMessage(`{"todos":[{"content":"Step A","status":"in_progress"}]}`)},
				{Type: "tool_use", ID: "toolu_exit", Name: "ExitPlanMode", Input: json.RawMessage(`{"plan":"## Proposal\n- Do Step A"}`)},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if _, err := st.Apply(op.SessionID, ev); err != nil {
			t.Fatalf("store.Apply(%s): %v", ev.Type, err)
		}
	}
	detail, err := st.Session(op.SessionID, 0, 20)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Plan == nil || detail.Plan.Narrative != "## Proposal\n- Do Step A" || len(detail.Plan.Steps) != 1 || detail.Plan.Steps[0].Text != "Step A" {
		t.Fatalf("expected both narrative and steps to persist together, got %+v", detail.Plan)
	}
}

func TestClaudeChecklistToolsAutoApprovedInAllModesAndExposedBySDKBridge(t *testing.T) {
	// Verify openApproval auto-approves checklist tools even in default, read-only, and plan modes.
	for _, tc := range []struct {
		name       string
		permission string
		plan       bool
		tool       string
	}{
		{name: "default-TodoWrite", permission: permissionDefault, tool: "TodoWrite"},
		{name: "read-only-TaskCreate", permission: permissionReadOnly, tool: "TaskCreate"},
		{name: "plan-TaskUpdate", permission: permissionDefault, plan: true, tool: "TaskUpdate"},
		{name: "plan-TaskList", permission: permissionReadOnly, plan: true, tool: "TaskList"},
		{name: "default-TaskGet", permission: permissionDefault, tool: "TaskGet"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read, write := io.Pipe()
			defer read.Close()
			defer write.Close()

			var decoded map[string]any
			done := make(chan struct{})
			go func() {
				defer close(done)
				_ = json.NewDecoder(read).Decode(&decoded)
			}()

			var events []domain.Event
			turn := &activeTurn{
				turn:       domain.Turn{ID: "turn-1"},
				plan:       tc.plan,
				permission: tc.permission,
				items:      map[string]domain.Item{},
				tools:      map[string]string{},
			}
			r := runtime{
				input:              write,
				done:               make(chan struct{}),
				turn:               turn,
				launchedPermission: tc.permission,
				approvals:          map[string]approval{},
				opts: harness.StartOptions{OnEvent: func(e domain.Event) error {
					events = append(events, e)
					return nil
				}},
			}
			if err := r.openApproval(turn, frame{
				RequestID: "req-1", ToolName: tc.tool, ToolUseID: "toolu_1", Input: json.RawMessage(`{}`),
			}); err != nil {
				t.Fatal(err)
			}
			_ = write.Close()
			<-done
			if decoded["allow"] != true || len(events) != 0 {
				t.Fatalf("%s must auto-approve without opening request card: wire=%v events=%+v", tc.name, decoded, events)
			}
		})
	}

	// Verify agent-sdk.mjs exposes checklist tools in both default and read-only modes.
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js runs the bridge fixture")
	}
	for _, perm := range []string{permissionDefault, permissionReadOnly} {
		t.Run("bridge-"+perm, func(t *testing.T) {
			cwd := t.TempDir()
			profiles := filepath.Join(cwd, "private-profiles")
			profile := filepath.Join(profiles, "current")
			sdk := filepath.Join(t.TempDir(), "fixture.mjs")
			body := `
export function query({ options }) {
  return {
    async initializationResult() {
      for (const tool of ["TodoWrite", "TaskCreate", "TaskUpdate", "TaskList", "TaskGet"]) {
        if (!options.tools.includes(tool)) throw new Error("missing checklist tool: " + tool);
      }
      return { commands: [] };
    },
    async *[Symbol.asyncIterator]() { await new Promise(() => {}); },
    close() { process.stdin.destroy(); },
  };
}`
			if err := os.WriteFile(sdk, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			sdkCaps := sdkCapabilities{
				Probed: true,
				Permissions: sdkPermissionCapabilities{
					ReadOnly: true, Default: true, AutoApprove: true,
				},
			}
			perms, choices := permissionChoices(sdkCaps.Permissions)
			r := runtime{
				config:          configuration{Endpoint: "http://127.0.0.1:1", Model: "fixture"},
				ready:           domain.Readiness{Permissions: perms, PermissionChoices: choices, Models: []domain.Model{{ID: "fixture"}}},
				sdkCaps:         sdkCaps,
				home:            profile,
				privateProfiles: profiles,
				node:            node,
				sdk:             sdk,
				opts:            harness.StartOptions{SessionDirectory: t.TempDir()},
				done:            make(chan struct{}),
			}
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			defer func() { _ = r.Close(ctx) }()
			s := domain.Session{
				ID:      domain.NewID(),
				Config:  domain.RunConfig{Model: "fixture", Permission: perm},
				Context: domain.LaunchContext{CWD: cwd},
			}
			if _, err := r.Create(ctx, s); err != nil {
				t.Fatal(err)
			}
		})
	}
}
