package claudecode

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

func TestClaudeWorkContinuationStartsIndependentTurnAndHidesSyntheticXML(t *testing.T) {
	db, sid := sdkTestStore(t)
	r := runtime{
		turn:    sdkTestTurn("turn-1"),
		session: domain.Session{ID: sid, ThreadID: "thread-1"},
		opts: harness.StartOptions{OnEvent: func(e domain.Event) error {
			_, err := db.Apply(sid, e)
			return err
		}},
	}
	if _, err := db.Apply(sid, domain.Event{Type: "turn", Turn: &r.turn.turn}); err != nil {
		t.Fatal(err)
	}

	// Turn 1 spawns two background subagents and finishes while both are still running.
	feedSDK(t, &r,
		`{"type":"system","subtype":"task_started","task_id":"agent-1","task_type":"local_agent","run_id":"run-1","description":"审查会话详情"}`,
		`{"type":"system","subtype":"task_started","task_id":"agent-2","task_type":"local_agent","run_id":"run-2","description":"审查设置与配置"}`,
		`{"type":"assistant","message":{"id":"msg-1","content":[{"type":"text","text":"已派发 2 个后台审查子代理。"}]}}`,
		`{"type":"result","subtype":"success","uuid":"res-1","user_message_uuid":"turn-1"}`,
	)
	if r.turn != nil {
		t.Fatalf("turn 1 should have completed: %+v", r.turn)
	}

	// First subagent finishes -> triggers first independent continuation turn.
	feedSDK(t, &r,
		`{"type":"system","subtype":"task_notification","task_id":"agent-1","run_id":"run-1","status":"completed","summary":"Agent \"审查会话详情\" finished"}`,
		`{"type":"user","isReplay":true,"isSynthetic":true,"origin":{"kind":"task-notification"},"uuid":"cont-1","session_id":"thread-1","message":{"role":"user","content":"<task-notification>\n<task-id>agent-1</task-id>\n<status>completed</status>\n<summary>Agent \"审查会话详情\" finished</summary>\n<result>secret raw xml report</result>\n</task-notification>"}}`,
		`{"type":"stream_event","event":{"type":"message_start","message":{"id":"msg-2"}}}`,
		`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"已收到第一份审查结果，继续等待第二份。"}}}`,
		`{"type":"assistant","message":{"id":"msg-2","content":[{"type":"text","text":"已收到第一份审查结果，继续等待第二份。"}]}}`,
		`{"type":"result","subtype":"success","origin":{"kind":"task-notification"},"uuid":"res-2","session_id":"thread-1","usage":{"input_tokens":100,"output_tokens":40}}`,
	)

	// Second (final) subagent finishes -> triggers second continuation turn with compaction.
	feedSDK(t, &r,
		`{"type":"system","subtype":"task_notification","task_id":"agent-2","run_id":"run-2","status":"completed","summary":"Agent \"审查设置与配置\" finished"}`,
		`{"type":"user","isReplay":true,"isSynthetic":true,"origin":{"kind":"task-notification"},"uuid":"cont-2","session_id":"thread-1","message":{"role":"user","content":"<task-notification>\n<task-id>agent-2</task-id>\n<status>completed</status>\n<summary>Agent \"审查设置与配置\" finished</summary>\n<result>final xml report</result>\n</task-notification>"}}`,
		`{"type":"system","subtype":"compact_boundary","uuid":"cmp-1","session_id":"thread-1"}`,
		`{"type":"assistant","message":{"id":"msg-3","content":[{"type":"text","text":"两份审查已全部汇总完成。"}]}}`,
		`{"type":"result","subtype":"success","origin":{"kind":"task-notification"},"uuid":"res-3","session_id":"thread-1","usage":{"input_tokens":200,"output_tokens":80}}`,
	)

	detail, err := db.Session(sid, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Turns) != 3 {
		t.Fatalf("want 3 turns (initial + 2 continuations), got %d: %+v", len(detail.Turns), detail.Turns)
	}
	if detail.Turns[1].ID != "cont-1" || detail.Turns[1].Presentation != domain.WorkContinuationPresentation || detail.Turns[1].Status != domain.ExecutionCompleted {
		t.Fatalf("unexpected first continuation turn: %+v", detail.Turns[1])
	}
	if detail.Turns[2].ID != "cont-2" || detail.Turns[2].Presentation != domain.WorkContinuationPresentation || detail.Turns[2].Status != domain.ExecutionCompleted {
		t.Fatalf("unexpected second continuation turn: %+v", detail.Turns[2])
	}

	var userItems int
	var markers []domain.Item
	var contReplies []string
	var sawCompaction bool
	for _, item := range detail.Items {
		if strings.Contains(item.Text, "<task-notification>") || strings.Contains(item.Name, "<task-notification>") {
			t.Fatalf("synthetic task-notification XML leaked into transcript item: %+v", item)
		}
		if item.Kind == "user" {
			userItems++
		}
		if item.Presentation == domain.WorkContinuationPresentation {
			markers = append(markers, item)
		}
		if item.TurnID == "cont-2" && item.Presentation == "compaction" {
			sawCompaction = true
		}
		if (item.TurnID == "cont-1" || item.TurnID == "cont-2") && item.Kind == "assistant" {
			contReplies = append(contReplies, item.Text)
		}
	}
	if userItems != 1 {
		t.Fatalf("expected only the initial human user item, got %d user items", userItems)
	}
	if len(markers) != 2 {
		t.Fatalf("expected 2 work-continuation markers, got %+v", markers)
	}
	if markers[0].TurnID != "cont-1" || markers[0].Name != "子代理已完成，自动继续 · 审查会话详情" {
		t.Fatalf("unexpected first marker: %+v", markers[0])
	}
	if markers[1].TurnID != "cont-2" || markers[1].Name != "全部子代理已完成，自动继续 · 审查设置与配置" {
		t.Fatalf("unexpected second marker: %+v", markers[1])
	}
	if !sawCompaction {
		t.Fatalf("compaction boundary inside continuation turn was dropped: %+v", detail.Items)
	}
	if len(contReplies) != 2 || contReplies[0] != "已收到第一份审查结果，继续等待第二份。" || contReplies[1] != "两份审查已全部汇总完成。" {
		t.Fatalf("unexpected continuation replies: %+v", contReplies)
	}
	if detail.Session.Completion == nil || detail.Session.Completion.TurnID != "cont-2" || detail.Session.Completion.Pending || !detail.Session.Completion.Unread {
		t.Fatalf("expected completion attention to settle on final continuation turn, got %+v", detail.Session.Completion)
	}
}

func TestClaudeWorkContinuationDuringActiveHumanTurnDoesNotSplitTurn(t *testing.T) {
	var turns []domain.Turn
	var items []domain.Item
	r := runtime{
		turn:    sdkTestTurn("human-turn"),
		session: domain.Session{ID: "s", ThreadID: "thread-1"},
		opts: harness.StartOptions{OnEvent: func(e domain.Event) error {
			if e.Turn != nil {
				turns = append(turns, *e.Turn)
			}
			if e.Item != nil {
				items = append(items, *e.Item)
			}
			return nil
		}},
	}
	feedSDK(t, &r,
		`{"type":"user","isReplay":true,"isSynthetic":true,"origin":{"kind":"task-notification"},"uuid":"inline-cont","session_id":"thread-1","message":{"role":"user","content":"<task-notification><task-id>a</task-id><status>completed</status></task-notification>"}}`,
		`{"type":"assistant","message":{"id":"msg-1","content":[{"type":"text","text":"主轮次继续回复"}]}}`,
		`{"type":"result","subtype":"success","uuid":"res-1","user_message_uuid":"human-turn"}`,
	)
	if len(turns) != 1 || turns[0].ID != "human-turn" || turns[0].Status != domain.ExecutionCompleted {
		t.Fatalf("active human turn was split by inline task-notification: %+v", turns)
	}
	if len(items) != 1 || items[0].Kind != "assistant" || items[0].TurnID != "human-turn" {
		t.Fatalf("unexpected items emitted during active turn: %+v", items)
	}
}

func TestClaudeSDKBridgeTracksWorkContinuationContextUsageAndInterrupt(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required for the SDK bridge fixture")
	}
	sdk := filepath.Join(t.TempDir(), "sdk.mjs")
	fixture := `
export function query({ prompt }) {
  let interruptResolve;
  let interrupted = false;
  return {
    async initializationResult() { return { commands: [] }; },
    async getContextUsage({ detail }) {
      if (detail !== "summary") throw new Error("context should be local");
      return { totalTokens: 64000, rawMaxTokens: 200000 };
    },
    async interrupt({ cancelQueued }) {
      if (!cancelQueued) throw new Error("expected cancelQueued");
      interrupted = true;
      interruptResolve?.();
      return { cancelled: [], still_queued: [] };
    },
    async *[Symbol.asyncIterator]() {
      for await (const message of prompt) {
        yield { type: "assistant", message: { id: "m1", content: [{ type: "text", text: "Turn 1 done" }] } };
        yield { type: "result", uuid: "res-1", user_message_uuid: message.uuid, subtype: "success" };

        // Continuation 1 completes normally -> bridge must emit context_usage for res-cont-1.
        yield {
          type: "user",
          isReplay: true,
          isSynthetic: true,
          origin: { kind: "task-notification" },
          uuid: "cont-1",
          session_id: "thread-1",
          message: { role: "user", content: "<task-notification><task-id>t1</task-id><status>completed</status></task-notification>" },
        };
        yield { type: "assistant", message: { id: "m2", content: [{ type: "text", text: "Continuation 1" }] } };
        yield { type: "result", uuid: "res-cont-1", origin: { kind: "task-notification" }, subtype: "success" };

        // Continuation 2 stays active until interrupted by the client.
        yield {
          type: "user",
          isReplay: true,
          isSynthetic: true,
          origin: { kind: "task-notification" },
          uuid: "cont-2",
          session_id: "thread-1",
          message: { role: "user", content: "<task-notification><task-id>t2</task-id><status>completed</status></task-notification>" },
        };
        await new Promise((resolve) => {
          if (interrupted) resolve();
          else interruptResolve = resolve;
        });
        yield { type: "result", uuid: "res-cont-2", origin: { kind: "task-notification" }, subtype: "success", terminal_reason: "aborted_streaming" };
      }
    },
    close() {},
  };
}`
	if err := os.WriteFile(sdk, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "agent-sdk.mjs", sdk)
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = input.Close()
		_ = cmd.Wait()
	}()
	send := func(payload map[string]any) {
		t.Helper()
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := input.Write(append(raw, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	read := bufio.NewScanner(output)
	nextFrame := func() map[string]any {
		t.Helper()
		if !read.Scan() {
			t.Fatalf("bridge exited early: %v", read.Err())
		}
		var out map[string]any
		if err := json.Unmarshal(read.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	send(map[string]any{"type": "start", "thread": "thread-1", "binary": "/fixture/claude", "configuration": map[string]any{}})
	if ready := nextFrame(); ready["type"] != "ready" {
		t.Fatalf("expected ready frame, got %+v", ready)
	}
	send(map[string]any{"type": "prompt", "thread": "thread-1", "uuid": "human-1", "content": []map[string]any{{"type": "text", "text": "start"}}})

	var sawCont1Context, sawCont2Interrupt, sawCont2Result bool
	for !(sawCont1Context && sawCont2Interrupt && sawCont2Result) {
		msg := nextFrame()
		switch msg["type"] {
		case "context_usage":
			if msg["uuid"] == "res-cont-1" && msg["used_tokens"] == float64(64000) && msg["limit_tokens"] == float64(200000) {
				sawCont1Context = true
			}
		case "user":
			if msg["uuid"] == "cont-2" {
				send(map[string]any{"type": "interrupt", "thread": "thread-1", "uuid": "cont-2"})
			}
		case "interrupt_applied":
			if msg["uuid"] == "cont-2" {
				sawCont2Interrupt = true
			}
		case "result":
			if msg["uuid"] == "res-cont-2" && msg["terminal_reason"] == "aborted_streaming" {
				sawCont2Result = true
			}
		}
	}
}

func TestClaudeWorkContinuationWithoutUserReplayMatchesRealCLISequence(t *testing.T) {
	db, sid := sdkTestStore(t)
	r := runtime{
		turn:    sdkTestTurn("turn-1"),
		session: domain.Session{ID: sid, ThreadID: "thread-1"},
		opts: harness.StartOptions{OnEvent: func(e domain.Event) error {
			_, err := db.Apply(sid, e)
			return err
		}},
	}
	if _, err := db.Apply(sid, domain.Event{Type: "turn", Turn: &r.turn.turn}); err != nil {
		t.Fatal(err)
	}

	// Root turn spawns 3 background agents and settles while all 3 keep running.
	feedSDK(t, &r,
		`{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"agent-1","task_type":"local_agent"}],"session_id":"thread-1"}`,
		`{"type":"system","subtype":"task_started","task_id":"agent-1","tool_use_id":"call-1","task_type":"local_agent","is_backgrounded":true,"description":"探索后端逻辑","session_id":"thread-1"}`,
		`{"type":"system","subtype":"task_started","task_id":"agent-2","tool_use_id":"call-2","task_type":"local_agent","is_backgrounded":true,"description":"探索前端逻辑","session_id":"thread-1"}`,
		`{"type":"system","subtype":"task_started","task_id":"agent-3","tool_use_id":"call-3","task_type":"local_agent","is_backgrounded":true,"description":"梳理接口定义","session_id":"thread-1"}`,
		`{"type":"assistant","message":{"id":"msg-1","content":[{"type":"text","text":"已派发 3 个后台代理。"}]},"session_id":"thread-1"}`,
		`{"type":"result","subtype":"success","uuid":"res-1","user_message_uuid":"turn-1","num_turns":1,"terminal_reason":"completed","session_id":"thread-1"}`,
	)
	if r.turn != nil {
		t.Fatalf("turn 1 should have completed: %+v", r.turn)
	}

	// Subagent child activity and subagent-owned foreground bash while root is idle must NOT start a continuation turn.
	feedSDK(t, &r,
		`{"type":"stream_event","parent_tool_use_id":"call-1","event":{"type":"message_start","message":{"id":"sub-msg-1"}},"session_id":"thread-1"}`,
		`{"type":"assistant","parent_tool_use_id":"call-1","message":{"id":"sub-msg-1","content":[{"type":"text","text":"subagent working"}]},"session_id":"thread-1"}`,
		`{"type":"system","subtype":"task_started","task_id":"sub-bash-1","owned_by_subagent":true,"is_backgrounded":false,"task_type":"local_bash","description":"git status","session_id":"thread-1"}`,
		`{"type":"system","subtype":"task_notification","task_id":"sub-bash-1","status":"completed","summary":"git status","session_id":"thread-1"}`,
	)
	if r.turn != nil || len(r.pendingWork) != 0 {
		t.Fatalf("subagent activity falsely triggered root continuation: turn=%+v pending=%+v", r.turn, r.pendingWork)
	}

	// Agent 1 finishes: real CLI 2.1.x sequence omits synthetic user(task-notification) replay.
	// It starts immediately on system/status: requesting right after system/init.
	feedSDK(t, &r,
		`{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"agent-2"},{"task_id":"agent-3"}],"session_id":"thread-1"}`,
		`{"type":"system","subtype":"task_updated","task_id":"agent-1","session_id":"thread-1"}`,
		`{"type":"system","subtype":"task_notification","task_id":"agent-1","tool_use_id":"call-1","status":"completed","summary":"后端探索完成","session_id":"thread-1"}`,
		`{"type":"system","subtype":"init","uuid":"init-wake-1","session_id":"thread-1"}`,
		`{"type":"system","subtype":"status","status":"requesting","uuid":"wake-1","session_id":"thread-1"}`,
	)
	if r.turn == nil || !r.turn.workContinuation || r.turn.turn.ID != "wake-1" {
		t.Fatalf("expected continuation turn wake-1 to start on status=requesting, got %+v", r.turn)
	}
	feedSDK(t, &r,
		`{"type":"stream_event","event":{"type":"message_start","message":{"id":"msg-w1"}},"session_id":"thread-1"}`,
		`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}},"session_id":"thread-1"}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"收到后端探索结果，继续等待其余 2 个。"}},"session_id":"thread-1"}`,
		`{"type":"assistant","message":{"id":"msg-w1","content":[{"type":"text","text":"收到后端探索结果，继续等待其余 2 个。"}]},"session_id":"thread-1"}`,
		`{"type":"result","subtype":"success","origin":{"kind":"task-notification"},"num_turns":1,"terminal_reason":"completed","uuid":"res-w1","session_id":"thread-1","usage":{"input_tokens":120,"output_tokens":30}}`,
	)
	if r.turn != nil {
		t.Fatalf("wake-1 should have settled: %+v", r.turn)
	}

	// Agent 2 and Agent 3 both finish before the next wake starts, preceded by an empty num_turns=0 lifecycle result.
	feedSDK(t, &r,
		`{"type":"system","subtype":"task_notification","task_id":"agent-2","tool_use_id":"call-2","status":"completed","summary":"前端探索完成","session_id":"thread-1"}`,
		`{"type":"system","subtype":"task_notification","task_id":"agent-3","tool_use_id":"call-3","status":"completed","summary":"接口梳理完成","session_id":"thread-1"}`,
		`{"type":"system","subtype":"init","uuid":"init-empty","session_id":"thread-1"}`,
		`{"type":"result","subtype":"success","origin":{"kind":"task-notification"},"is_error":false,"num_turns":0,"result":"","terminal_reason":"completed","uuid":"res-empty","session_id":"thread-1"}`,
	)
	if r.turn != nil {
		t.Fatalf("empty num_turns=0 lifecycle result should not open a turn: %+v", r.turn)
	}
	if len(r.pendingWork) != 2 {
		t.Fatalf("empty lifecycle result should preserve pending notifications, got %+v", r.pendingWork)
	}

	// Fallback path: continuation starts directly on stream_event without system/status: requesting.
	feedSDK(t, &r,
		`{"type":"stream_event","uuid":"wake-2","event":{"type":"message_start","message":{"id":"msg-w2"}},"session_id":"thread-1"}`,
		`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}},"session_id":"thread-1"}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"全部 3 个子代理已汇总完成。"}},"session_id":"thread-1"}`,
		`{"type":"assistant","message":{"id":"msg-w2","content":[{"type":"text","text":"全部 3 个子代理已汇总完成。"}]},"session_id":"thread-1"}`,
		`{"type":"result","subtype":"success","origin":{"kind":"task-notification"},"num_turns":1,"terminal_reason":"completed","uuid":"res-w2","session_id":"thread-1","usage":{"input_tokens":240,"output_tokens":60}}`,
	)

	detail, err := db.Session(sid, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Turns) != 3 {
		t.Fatalf("want 3 turns (initial + 2 continuations), got %d: %+v", len(detail.Turns), detail.Turns)
	}
	if detail.Turns[1].ID != "wake-1" || detail.Turns[1].Presentation != domain.WorkContinuationPresentation || detail.Turns[1].Status != domain.ExecutionCompleted {
		t.Fatalf("unexpected wake-1 turn: %+v", detail.Turns[1])
	}
	if detail.Turns[2].ID != "wake-2" || detail.Turns[2].Presentation != domain.WorkContinuationPresentation || detail.Turns[2].Status != domain.ExecutionCompleted {
		t.Fatalf("unexpected wake-2 turn: %+v", detail.Turns[2])
	}

	var markers []domain.Item
	var replies []string
	for _, item := range detail.Items {
		if item.Presentation == domain.WorkContinuationPresentation {
			markers = append(markers, item)
		}
		if (item.TurnID == "wake-1" || item.TurnID == "wake-2") && item.Kind == "assistant" {
			replies = append(replies, item.Text)
		}
	}
	if len(markers) != 2 {
		t.Fatalf("expected 2 continuation markers, got %+v", markers)
	}
	if markers[0].TurnID != "wake-1" || markers[0].Name != "子代理已完成，自动继续 · 探索后端逻辑" {
		t.Fatalf("unexpected first marker: %+v", markers[0])
	}
	if markers[1].TurnID != "wake-2" || markers[1].Name != "全部子代理已完成，自动继续" {
		t.Fatalf("unexpected batched final marker: %+v", markers[1])
	}
	if len(replies) != 2 || replies[0] != "收到后端探索结果，继续等待其余 2 个。" || replies[1] != "全部 3 个子代理已汇总完成。" {
		t.Fatalf("unexpected continuation replies: %+v", replies)
	}
	if detail.Session.Completion == nil || detail.Session.Completion.TurnID != "wake-2" || detail.Session.Completion.Pending || !detail.Session.Completion.Unread {
		t.Fatalf("expected completion attention on wake-2, got %+v", detail.Session.Completion)
	}
}

func TestClaudeLateTaskNotificationDuringActiveTurnTriggersNextContinuation(t *testing.T) {
	var turns []domain.Turn
	var items []domain.Item
	r := runtime{
		turn:    sdkTestTurn("human-1"),
		session: domain.Session{ID: "s", ThreadID: "thread-1"},
		opts: harness.StartOptions{OnEvent: func(e domain.Event) error {
			if e.Turn != nil {
				turns = append(turns, *e.Turn)
			}
			if e.Item != nil {
				items = append(items, *e.Item)
			}
			return nil
		}},
	}

	// Turn 1 spawns agent-1 and agent-2.
	// agent-1 completes early, then Turn 1 has another tool_result round (consuming agent-1).
	// agent-2 completes late right before Turn 1's result (no subsequent tool round).
	feedSDK(t, &r,
		`{"type":"system","subtype":"task_started","task_id":"agent-1","task_type":"local_agent","is_backgrounded":true,"description":"早期代理","session_id":"thread-1"}`,
		`{"type":"system","subtype":"task_started","task_id":"agent-2","task_type":"local_agent","is_backgrounded":true,"description":"尾部代理","session_id":"thread-1"}`,
		`{"type":"system","subtype":"task_notification","task_id":"agent-1","status":"completed","summary":"early done","session_id":"thread-1"}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tool-x","content":"ok"}]},"session_id":"thread-1"}`,
		`{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"主轮次收尾"}]},"session_id":"thread-1"}`,
		`{"type":"system","subtype":"task_notification","task_id":"agent-2","status":"completed","summary":"late done","session_id":"thread-1"}`,
		`{"type":"result","subtype":"success","uuid":"res-1","user_message_uuid":"human-1","num_turns":2,"session_id":"thread-1"}`,
	)
	if r.turn != nil {
		t.Fatalf("turn 1 should have finished: %+v", r.turn)
	}
	if len(r.pendingWork) != 1 || r.pendingWork[0].taskID != "agent-2" {
		t.Fatalf("expected only late agent-2 notification to stay pending across result, got %+v", r.pendingWork)
	}

	// Claude immediately wakes to deliver agent-2's result.
	feedSDK(t, &r,
		`{"type":"system","subtype":"init","uuid":"init-w","session_id":"thread-1"}`,
		`{"type":"system","subtype":"status","status":"requesting","uuid":"wake-late","session_id":"thread-1"}`,
		`{"type":"assistant","message":{"id":"m2","content":[{"type":"text","text":"已处理尾部代理结果"}]},"session_id":"thread-1"}`,
		`{"type":"result","subtype":"success","origin":{"kind":"task-notification"},"num_turns":1,"uuid":"res-w","session_id":"thread-1"}`,
	)
	if len(turns) != 3 {
		t.Fatalf("want 3 turn events (human-1 end, wake-late start, wake-late end), got %+v", turns)
	}
	if turns[1].ID != "wake-late" || turns[1].Presentation != domain.WorkContinuationPresentation || turns[2].Status != domain.ExecutionCompleted {
		t.Fatalf("unexpected continuation lifecycle: %+v", turns)
	}
	var marker string
	for _, item := range items {
		if item.Presentation == domain.WorkContinuationPresentation {
			marker = item.Name
		}
	}
	if marker != "全部子代理已完成，自动继续 · 尾部代理" {
		t.Fatalf("unexpected continuation marker for late agent-2: %q", marker)
	}
}

func TestClaudeSDKBridgeTracksRealSequenceContinuationSteerInterruptAndContext(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required for the SDK bridge fixture")
	}
	sdk := filepath.Join(t.TempDir(), "sdk.mjs")
	fixture := `
export function query({ prompt }) {
  let interruptResolve;
  let interrupted = false;
  let steeredUUID;
  return {
    async initializationResult() { return { commands: [] }; },
    async getContextUsage({ detail }) {
      if (detail !== "summary") throw new Error("context should be local");
      return { totalTokens: 88000, rawMaxTokens: 200000 };
    },
    async interrupt({ cancelQueued }) {
      if (!cancelQueued) throw new Error("expected cancelQueued");
      interrupted = true;
      interruptResolve?.();
      return { cancelled: [], still_queued: [] };
    },
    async *[Symbol.asyncIterator]() {
      const iter = prompt[Symbol.asyncIterator]();
      const first = await iter.next();
      if (first.done) return;
      const message = first.value;

      // Turn 1 spawns two background subagents and ends.
      yield { type: "system", subtype: "task_started", task_id: "a1", task_type: "local_agent", is_backgrounded: true, session_id: "thread-1" };
      yield { type: "system", subtype: "task_started", task_id: "a2", task_type: "local_agent", is_backgrounded: true, session_id: "thread-1" };
      yield { type: "assistant", message: { id: "m1", content: [{ type: "text", text: "Turn 1 done" }] }, session_id: "thread-1" };
      yield { type: "result", uuid: "res-1", user_message_uuid: message.uuid, subtype: "success", num_turns: 1, session_id: "thread-1" };

      // Idle child activity must not start a continuation.
      yield { type: "stream_event", parent_tool_use_id: "call-1", uuid: "child-stream", event: { type: "message_start", message: { id: "cm1" } }, session_id: "thread-1" };
      yield { type: "system", subtype: "task_started", task_id: "sub-bash", owned_by_subagent: true, is_backgrounded: false, task_type: "local_bash", session_id: "thread-1" };
      yield { type: "system", subtype: "task_notification", task_id: "sub-bash", status: "completed", session_id: "thread-1" };

      // Agent 1 finishes: empty num_turns=0 lifecycle result followed by real continuation (NO user replay frame).
      yield { type: "system", subtype: "task_notification", task_id: "a1", status: "completed", session_id: "thread-1" };
      yield { type: "system", subtype: "init", uuid: "init-empty", session_id: "thread-1" };
      yield { type: "result", uuid: "res-empty", origin: { kind: "task-notification" }, subtype: "success", is_error: false, num_turns: 0, result: "", terminal_reason: "completed", session_id: "thread-1" };

      yield { type: "system", subtype: "init", uuid: "init-1", session_id: "thread-1" };
      yield { type: "system", subtype: "status", status: "requesting", uuid: "wake-1", session_id: "thread-1" };
      // Wait for client steer on wake-1.
      const steerMsg = await iter.next();
      steeredUUID = steerMsg.value?.uuid;
      yield { type: "command_lifecycle", command_uuid: steeredUUID, state: "started", session_id: "thread-1" };
      yield { type: "assistant", message: { id: "m2", content: [{ type: "text", text: "Continuation 1 + steer" }] }, session_id: "thread-1" };
      yield { type: "result", uuid: "res-wake-1", origin: { kind: "task-notification" }, user_message_uuids: [steeredUUID], subtype: "success", num_turns: 1, session_id: "thread-1" };

      // Agent 2 finishes: continuation 2 starts on status=requesting and waits for interrupt.
      yield { type: "system", subtype: "task_notification", task_id: "a2", status: "completed", session_id: "thread-1" };
      yield { type: "system", subtype: "init", uuid: "init-2", session_id: "thread-1" };
      yield { type: "system", subtype: "status", status: "requesting", uuid: "wake-2", session_id: "thread-1" };
      await new Promise((resolve) => {
        if (interrupted) resolve();
        else interruptResolve = resolve;
      });
      yield { type: "result", uuid: "res-wake-2", origin: { kind: "task-notification" }, subtype: "success", num_turns: 1, terminal_reason: "aborted_streaming", session_id: "thread-1" };
    },
    close() {},
  };
}`
	if err := os.WriteFile(sdk, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "agent-sdk.mjs", sdk)
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = input.Close()
		_ = cmd.Wait()
	}()
	send := func(payload map[string]any) {
		t.Helper()
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := input.Write(append(raw, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	read := bufio.NewScanner(output)
	nextFrame := func() map[string]any {
		t.Helper()
		if !read.Scan() {
			t.Fatalf("bridge exited early: %v", read.Err())
		}
		var out map[string]any
		if err := json.Unmarshal(read.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	send(map[string]any{"type": "start", "thread": "thread-1", "binary": "/fixture/claude", "configuration": map[string]any{}})
	if ready := nextFrame(); ready["type"] != "ready" {
		t.Fatalf("expected ready frame, got %+v", ready)
	}
	send(map[string]any{"type": "prompt", "thread": "thread-1", "uuid": "human-1", "content": []map[string]any{{"type": "text", "text": "start"}}})

	var sawSteerStarted, sawWake1Context, sawWake2Interrupt, sawWake2Result bool
	for !(sawSteerStarted && sawWake1Context && sawWake2Interrupt && sawWake2Result) {
		msg := nextFrame()
		switch msg["type"] {
		case "system":
			if msg["subtype"] == "status" && msg["status"] == "requesting" {
				switch msg["uuid"] {
				case "wake-1":
					send(map[string]any{
						"type": "steer", "thread": "thread-1", "uuid": "steer-1", "turn": "wake-1",
						"content": []map[string]any{{"type": "text", "text": "顺便也检查一下单测"}},
					})
				case "wake-2":
					send(map[string]any{"type": "interrupt", "thread": "thread-1", "uuid": "wake-2"})
				}
			}
		case "command_lifecycle":
			if msg["command_uuid"] == "steer-1" {
				if msg["state"] == "refused" {
					t.Fatalf("steer on real-sequence continuation turn was refused: %+v", msg)
				}
				if msg["state"] == "started" {
					sawSteerStarted = true
				}
			}
		case "context_usage":
			if msg["uuid"] == "res-empty" {
				t.Fatalf("empty num_turns=0 task-notification result should not trigger context_usage: %+v", msg)
			}
			if msg["uuid"] == "res-wake-1" && msg["used_tokens"] == float64(88000) && msg["limit_tokens"] == float64(200000) {
				sawWake1Context = true
			}
		case "interrupt_applied":
			if msg["uuid"] == "wake-2" {
				sawWake2Interrupt = true
			}
		case "result":
			if msg["uuid"] == "res-wake-2" && msg["terminal_reason"] == "aborted_streaming" {
				sawWake2Result = true
			}
		}
	}
}

func TestClaudeForegroundTaskPromotedToBackgroundViaTaskUpdated(t *testing.T) {
	db, sid := sdkTestStore(t)
	r := runtime{
		turn:    sdkTestTurn("turn-1"),
		session: domain.Session{ID: sid, ThreadID: "thread-1"},
		opts: harness.StartOptions{OnEvent: func(e domain.Event) error {
			_, err := db.Apply(sid, e)
			return err
		}},
	}
	if _, err := db.Apply(sid, domain.Event{Type: "turn", Turn: &r.turn.turn}); err != nil {
		t.Fatal(err)
	}

	// Foreground Bash starts during Turn 1 (is_backgrounded: false), alongside a subagent-owned foreground Bash.
	feedSDK(t, &r,
		`{"type":"assistant","message":{"id":"msg-1","content":[{"type":"tool_use","id":"call-bash","name":"Bash","input":{"command":"go test ./..."}}]},"session_id":"thread-1"}`,
		`{"type":"system","subtype":"task_started","task_id":"b3k3onwwg","run_id":"run-1","tool_use_id":"call-bash","task_type":"local_bash","is_backgrounded":false,"description":"Run go test suite","session_id":"thread-1"}`,
		`{"type":"system","subtype":"task_started","task_id":"sub-bash","run_id":"run-sub","owned_by_subagent":true,"task_type":"local_bash","is_backgrounded":false,"description":"Subagent command","session_id":"thread-1"}`,
	)
	if len(r.work) != 0 {
		t.Fatalf("foreground tasks should not register as active background work before promotion: %+v", r.work)
	}

	// Subagent foreground task moving to background must remain ignored at root scope;
	// root foreground task moving to background via task_updated must promote into r.work.
	feedSDK(t, &r,
		`{"type":"system","subtype":"task_updated","task_id":"sub-bash","run_id":"run-sub","patch":{"is_backgrounded":true},"session_id":"thread-1"}`,
		`{"type":"system","subtype":"task_updated","task_id":"b3k3onwwg","run_id":"run-1","patch":{"is_backgrounded":true},"session_id":"thread-1"}`,
		`{"type":"system","subtype":"task_progress","task_id":"b3k3onwwg","run_id":"run-1","description":"Running tests...","session_id":"thread-1"}`,
		`{"type":"assistant","message":{"id":"msg-2","content":[{"type":"text","text":"测试超时已转后台，等待完成。"}]},"session_id":"thread-1"}`,
		`{"type":"result","subtype":"success","uuid":"res-1","user_message_uuid":"turn-1","num_turns":1,"session_id":"thread-1"}`,
	)
	if r.turn != nil {
		t.Fatalf("turn 1 should have completed: %+v", r.turn)
	}
	if _, ok := r.work["sub-bash"]; ok {
		t.Fatalf("subagent-owned task should not be promoted into root work: %+v", r.work)
	}
	promoted, ok := r.work["b3k3onwwg"]
	if !ok || promoted.Kind != "background" || promoted.State != "running" || promoted.SourceItemID == "" {
		t.Fatalf("expected promoted background task with source item linkage, got ok=%v work=%+v", ok, promoted)
	}

	// Backgrounded Bash fails after Turn 1 -> notification triggers automatic continuation without user replay.
	feedSDK(t, &r,
		`{"type":"system","subtype":"task_notification","task_id":"b3k3onwwg","run_id":"run-1","status":"failed","summary":"Background command failed with exit code 1","session_id":"thread-1"}`,
		`{"type":"system","subtype":"init","uuid":"init-wake","session_id":"thread-1"}`,
		`{"type":"system","subtype":"status","status":"requesting","uuid":"wake-bash","session_id":"thread-1"}`,
		`{"type":"assistant","message":{"id":"msg-wake","content":[{"type":"text","text":"后台测试失败，已定位问题。"}]},"session_id":"thread-1"}`,
		`{"type":"result","subtype":"success","origin":{"kind":"task-notification"},"num_turns":1,"uuid":"res-wake","session_id":"thread-1"}`,
	)
	if r.turn != nil || len(r.work) != 0 {
		t.Fatalf("expected continuation and promoted work to settle cleanly, turn=%+v work=%+v", r.turn, r.work)
	}

	detail, err := db.Session(sid, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Turns) != 2 || detail.Turns[1].ID != "wake-bash" || detail.Turns[1].Status != domain.ExecutionCompleted {
		t.Fatalf("expected completed continuation turn wake-bash, got %+v", detail.Turns)
	}
	var marker string
	for _, item := range detail.Items {
		if item.Presentation == domain.WorkContinuationPresentation {
			marker = item.Name
		}
	}
	if marker != "后台任务执行失败，自动继续 · Run go test suite" {
		t.Fatalf("unexpected continuation marker: %q", marker)
	}
}

func TestClaudeHumanTurnAbsorbedIntoTaskNotificationSettlesWithoutOrphanTool(t *testing.T) {
	db, sid := sdkTestStore(t)
	r := runtime{
		turn:    sdkTestTurn("human-3"),
		session: domain.Session{ID: sid, ThreadID: "thread-1"},
		opts: harness.StartOptions{OnEvent: func(e domain.Event) error {
			_, err := db.Apply(sid, e)
			return err
		}},
	}
	if _, err := db.Apply(sid, domain.Event{Type: "turn", Turn: &r.turn.turn}); err != nil {
		t.Fatal(err)
	}

	// Unrelated task-notification result without matching user_message_uuid(s) must NOT settle human-3.
	feedSDK(t, &r,
		`{"type":"result","subtype":"success","origin":{"kind":"task-notification"},"num_turns":1,"uuid":"res-unrelated","session_id":"thread-1"}`,
	)
	if r.turn == nil || r.turn.turn.ID != "human-3" {
		t.Fatalf("unrelated task-notification result should not settle active human turn: %+v", r.turn)
	}

	// Mid-stream content_block_start/delta arriving before message_start (empty messageID) must not create orphan ::index items.
	feedSDK(t, &r,
		`{"type":"stream_event","event":{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"call-mid","name":"Bash","input":{}}},"session_id":"thread-1"}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"ignored"}},"session_id":"thread-1"}`,
		`{"type":"assistant","message":{"id":"msg-mid","content":[{"type":"tool_use","id":"call-mid","name":"Bash","input":{"command":"git status"}}]},"session_id":"thread-1"}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"call-mid","content":"clean"}]},"session_id":"thread-1"}`,
		`{"type":"stream_event","event":{"type":"message_start","message":{"id":"msg-final"}},"session_id":"thread-1"}`,
		`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}},"session_id":"thread-1"}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"已提交并推送完成。"}},"session_id":"thread-1"}`,
		`{"type":"stream_event","event":{"type":"message_stop"},"session_id":"thread-1"}`,
		`{"type":"assistant","message":{"id":"msg-final","content":[{"type":"text","text":"已提交并推送完成。"}]},"session_id":"thread-1"}`,
		// Terminal result carries origin=task-notification alongside absorbed human-3 in user_message_uuids.
		`{"type":"result","subtype":"success","origin":{"kind":"task-notification"},"user_message_uuid":"human-3","user_message_uuids":["human-3"],"num_turns":2,"uuid":"res-absorbed","session_id":"thread-1","usage":{"input_tokens":300,"output_tokens":90}}`,
		`{"type":"context_usage","session_id":"thread-1","uuid":"res-absorbed","used_tokens":42000,"limit_tokens":200000}`,
	)
	if r.turn != nil {
		t.Fatalf("absorbed human turn should have settled on matching task-notification result: %+v", r.turn)
	}

	detail, err := db.Session(sid, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Session.Status != domain.ExecutionCompleted {
		t.Fatalf("expected session to be completed, got %q", detail.Session.Status)
	}
	if len(detail.Turns) != 1 || detail.Turns[0].Status != domain.ExecutionCompleted {
		t.Fatalf("expected human-3 turn completed, got %+v", detail.Turns)
	}
	if detail.Session.ContextUsage == nil || detail.Session.ContextUsage.UsedTokens == nil || *detail.Session.ContextUsage.UsedTokens != 42000 {
		t.Fatalf("expected context usage to update after absorbed result, got %+v", detail.Session.ContextUsage)
	}
	for _, item := range detail.Items {
		if strings.Contains(item.ID, "::") {
			t.Fatalf("orphan empty-messageID item leaked into transcript: %+v", item)
		}
		if item.Kind == "tool" && (!item.Final || item.Status != "completed") {
			t.Fatalf("expected tool item to be completed and final, got %+v", item)
		}
	}
}

func TestClaudeSDKBridgePromotedBackgroundTaskAndAbsorbedMidTurnResult(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required for the SDK bridge fixture")
	}
	sdk := filepath.Join(t.TempDir(), "sdk.mjs")
	fixture := `
export function query({ prompt }) {
  return {
    async initializationResult() { return { commands: [] }; },
    async getContextUsage({ detail }) {
      if (detail !== "summary") throw new Error("context should be local");
      return { totalTokens: 51000, rawMaxTokens: 200000 };
    },
    async *[Symbol.asyncIterator]() {
      const iter = prompt[Symbol.asyncIterator]();
      const first = await iter.next();
      if (first.done) return;

      // Turn 1: foreground local_bash promoted via task_updated -> finishes -> triggers continuation.
      yield { type: "system", subtype: "task_started", task_id: "fg-bash", run_id: "r1", task_type: "local_bash", is_backgrounded: false, session_id: "thread-1" };
      yield { type: "system", subtype: "task_updated", task_id: "fg-bash", run_id: "r1", patch: { is_backgrounded: true }, session_id: "thread-1" };
      yield { type: "assistant", message: { id: "m1", content: [{ type: "text", text: "Turn 1 done" }] }, session_id: "thread-1" };
      yield { type: "result", uuid: "res-1", user_message_uuid: first.value.uuid, subtype: "success", num_turns: 1, session_id: "thread-1" };

      yield { type: "system", subtype: "task_notification", task_id: "fg-bash", run_id: "r1", status: "failed", session_id: "thread-1" };
      yield { type: "system", subtype: "status", status: "requesting", uuid: "wake-fg", session_id: "thread-1" };
      yield { type: "assistant", message: { id: "m2", content: [{ type: "text", text: "Handled promoted bash" }] }, session_id: "thread-1" };
      yield { type: "result", uuid: "res-wake-fg", origin: { kind: "task-notification" }, subtype: "success", num_turns: 1, session_id: "thread-1" };

      // Turn 2: human prompt absorbed mid-turn into a task-notification turn.
      const second = await iter.next();
      if (second.done) return;
      yield { type: "assistant", message: { id: "m3", content: [{ type: "text", text: "Absorbed reply" }] }, session_id: "thread-1" };
      yield { type: "result", uuid: "res-absorbed", origin: { kind: "task-notification" }, user_message_uuid: second.value.uuid, user_message_uuids: [second.value.uuid], subtype: "success", num_turns: 1, session_id: "thread-1" };
    },
    close() {},
  };
}`
	if err := os.WriteFile(sdk, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "agent-sdk.mjs", sdk)
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = input.Close()
		_ = cmd.Wait()
	}()
	send := func(payload map[string]any) {
		t.Helper()
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := input.Write(append(raw, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	read := bufio.NewScanner(output)
	nextFrame := func() map[string]any {
		t.Helper()
		if !read.Scan() {
			t.Fatalf("bridge exited early: %v", read.Err())
		}
		var out map[string]any
		if err := json.Unmarshal(read.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	send(map[string]any{"type": "start", "thread": "thread-1", "binary": "/fixture/claude", "configuration": map[string]any{}})
	if ready := nextFrame(); ready["type"] != "ready" {
		t.Fatalf("expected ready frame, got %+v", ready)
	}
	send(map[string]any{"type": "prompt", "thread": "thread-1", "uuid": "human-1", "content": []map[string]any{{"type": "text", "text": "run tests"}}})

	var sawWakeContext, sawAbsorbedContext bool
	for !(sawWakeContext && sawAbsorbedContext) {
		msg := nextFrame()
		if msg["type"] == "context_usage" {
			switch msg["uuid"] {
			case "res-wake-fg":
				sawWakeContext = true
				send(map[string]any{"type": "prompt", "thread": "thread-1", "uuid": "human-2", "content": []map[string]any{{"type": "text", "text": "commit and push"}}})
			case "res-absorbed":
				if msg["used_tokens"] == float64(51000) && msg["limit_tokens"] == float64(200000) {
					sawAbsorbedContext = true
				}
			}
		}
	}
}
