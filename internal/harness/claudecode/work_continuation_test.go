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
