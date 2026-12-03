package claudecode

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

func TestSteerRejectionReasonsAndHeldResultRelease(t *testing.T) {
	cases := []struct {
		name      string
		holdFirst bool
		stopping  bool
		frame     string
		want      string
	}{
		{
			name:      "turn_ended_releases_held_result",
			holdFirst: true,
			frame:     `{"type":"command_lifecycle","state":"refused","reason":"turn_ended","command_uuid":%q}`,
			want:      "Claude Code 当前轮次已经结束",
		},
		{
			name:      "turn_settling",
			holdFirst: true,
			frame:     `{"type":"command_lifecycle","state":"refused","reason":"turn_settling","command_uuid":%q}`,
			want:      "Claude Code 当前轮次正在收尾，追加输入未发送",
		},
		{
			name:  "turn_changed",
			frame: `{"type":"command_lifecycle","state":"refused","reason":"turn_changed","command_uuid":%q}`,
			want:  "Claude Code 当前轮次已变化，追加输入未发送",
		},
		{
			name:  "thread_changed",
			frame: `{"type":"command_lifecycle","state":"refused","reason":"thread_changed","command_uuid":%q}`,
			want:  "Claude Code 会话已变化，追加输入未发送",
		},
		{
			name:  "skill_not_loaded",
			frame: `{"type":"command_lifecycle","state":"refused","reason":"skill_not_loaded","command_uuid":%q}`,
			want:  "Claude Code 未加载所选 Skill",
		},
		{
			name:  "interrupted_reason",
			frame: `{"type":"command_lifecycle","state":"cancelled","reason":"interrupted","command_uuid":%q}`,
			want:  "当前轮次已停止，追加输入未执行",
		},
		{
			name:     "stopping_without_reason",
			stopping: true,
			frame:    `{"type":"command_lifecycle","state":"cancelled","command_uuid":%q}`,
			want:     "当前轮次已停止，追加输入未执行",
		},
		{
			name:      "native_discarded_after_held_result",
			holdFirst: true,
			frame:     `{"type":"command_lifecycle","state":"discarded","command_uuid":%q}`,
			want:      "Claude Code 当前轮次已经结束，追加输入未执行",
		},
		{
			name:  "native_cancelled",
			frame: `{"type":"command_lifecycle","state":"cancelled","command_uuid":%q}`,
			want:  "Claude Code 已取消这条追加输入",
		},
		{
			name:  "native_discarded",
			frame: `{"type":"command_lifecycle","state":"discarded","command_uuid":%q}`,
			want:  "Claude Code 丢弃了这条追加输入",
		},
		{
			name:  "native_refused",
			frame: `{"type":"command_lifecycle","state":"refused","command_uuid":%q}`,
			want:  "Claude Code 拒绝了这条追加输入",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in, out := io.Pipe()
			defer in.Close()
			defer out.Close()
			go io.Copy(io.Discard, in)

			session := domain.Session{ID: "session", ThreadID: "thread-1", Config: domain.RunConfig{Model: "claude-sonnet"}}
			var terminal []domain.Turn
			r := runtime{
				session: session,
				home:    t.TempDir(),
				process: &exec.Cmd{},
				input:   out,
				done:    make(chan struct{}),
				config:  configuration{Model: "claude-sonnet"},
				opts: harness.StartOptions{OnEvent: func(event domain.Event) error {
					if event.Turn != nil && !event.Turn.Status.Active() {
						terminal = append(terminal, *event.Turn)
					}
					return nil
				}},
			}
			ctx := context.Background()
			turn, _, err := r.SubmitDeferred(ctx, session, "primary", harness.TurnInput{Text: "primary"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			receipt, err := r.SteerDeferred(ctx, session, turn, "steer-1", harness.TurnInput{Text: "steer"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if tc.stopping {
				r.turn.stopping = true
			}
			if tc.holdFirst {
				if err := r.processFrame(frame{Type: "result", Subtype: "success", UUID: "res-1"}); err != nil {
					t.Fatal(err)
				}
				if len(terminal) != 0 || r.turn == nil || r.turn.heldResult == nil {
					t.Fatalf("expected held result while steer disposition is pending")
				}
			}
			native := nativeInputID(session.ThreadID, "steer-1")
			raw := strings.Replace(tc.frame, "%q", `"`+native+`"`, 1)
			var msg frame
			if err := json.Unmarshal([]byte(raw), &msg); err != nil {
				t.Fatal(err)
			}
			if err := r.processFrame(msg); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-receipt:
				if err == nil {
					t.Fatal("expected rejection error, got nil")
				}
				if harness.IsUncertain(err) {
					t.Fatalf("expected definite rejection, got uncertain: %v", err)
				}
				if err.Error() != tc.want {
					t.Fatalf("got %q, want %q", err.Error(), tc.want)
				}
			default:
				t.Fatal("steer receipt was not resolved")
			}
			if tc.holdFirst && (len(terminal) != 1 || r.turn != nil) {
				t.Fatalf("held result was not released after steer rejection: terminal=%+v active=%v", terminal, r.turn)
			}
		})
	}
}

func TestSteerTargetDistinguishesSettlingAndStopping(t *testing.T) {
	in, out := io.Pipe()
	defer in.Close()
	defer out.Close()
	go io.Copy(io.Discard, in)

	session := domain.Session{ID: "session", ThreadID: "thread-1", Config: domain.RunConfig{Model: "claude-sonnet"}}
	r := runtime{
		session: session,
		home:    t.TempDir(),
		process: &exec.Cmd{},
		input:   out,
		done:    make(chan struct{}),
		config:  configuration{Model: "claude-sonnet"},
	}
	ctx := context.Background()
	turn, _, err := r.SubmitDeferred(ctx, session, "primary", harness.TurnInput{Text: "primary"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.SteerDeferred(ctx, session, turn, "steer-1", harness.TurnInput{Text: "first"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := r.processFrame(frame{Type: "result", Subtype: "success", UUID: "res-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SteerDeferred(ctx, session, turn, "steer-2", harness.TurnInput{Text: "second"}, nil); err == nil || err.Error() != "Claude Code 当前轮次正在收尾，追加输入未发送" {
		t.Fatalf("expected settling rejection, got %v", err)
	}

	r.turn.heldResult = nil
	r.turn.stopping = true
	if _, err := r.SteerDeferred(ctx, session, turn, "steer-3", harness.TurnInput{Text: "third"}, nil); err == nil || err.Error() != "当前轮次已停止，追加输入未执行" {
		t.Fatalf("expected stopping rejection, got %v", err)
	}
}

func TestAgentSDKBridgeReenablesSteerAfterSegmentedResult(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	sdk := filepath.Join(t.TempDir(), "mock-segmented-steer-sdk.mjs")
	fixture := `export function query({ prompt }) {
  return {
    async initializationResult() { return { commands: [] }; },
    async mcpServerStatus() { return []; },
    async setMcpServers() { return {}; },
    async reloadPlugins({ addPlugins }) {
      if (addPlugins?.includes("missing-skill")) {
        return { commands: [] };
      }
      return { commands: [] };
    },
    async setPermissionMode() {},
    async applyFlagSettings() {},
    async getContextUsage() { return { totalTokens: 100, rawMaxTokens: 200000 }; },
    async interrupt({ cancelQueued }) {
      if (!cancelQueued) throw new Error("expected cancelQueued");
      return { cancelled: [], still_queued: [] };
    },
    async *[Symbol.asyncIterator]() {
      const iter = prompt[Symbol.asyncIterator]();
      const first = await iter.next();
      if (first.done) return;
      const primary = first.value;

      // Primary turn is streaming when steer #1 arrives, then primary emits its segment result.
      yield { type: "assistant", user_message_uuid: primary.uuid, message: { id: "m1", content: [{ type: "text", text: "Primary reply" }] }, session_id: "thread-1" };
      const steer1 = (await iter.next()).value;
      yield { type: "result", uuid: "res-primary", user_message_uuid: primary.uuid, subtype: "success", num_turns: 1, session_id: "thread-1" };

      // Steer #1 starts and continues the same logical turn.
      yield { type: "command_lifecycle", command_uuid: steer1.uuid, state: "started", session_id: "thread-1" };
      yield { type: "assistant", user_message_uuid: steer1.uuid, message: { id: "m2", content: [{ type: "text", text: "Handling steer 1" }] }, session_id: "thread-1" };

      // Steer #2 arrives while steer #1 is running — bridge must accept it instead of keeping acceptsSteers=false.
      const steer2 = (await iter.next()).value;
      yield { type: "command_lifecycle", command_uuid: steer2.uuid, state: "started", session_id: "thread-1" };
      yield { type: "assistant", user_message_uuid: steer2.uuid, message: { id: "m3", content: [{ type: "text", text: "Handling steer 2" }] }, session_id: "thread-1" };
      yield { type: "result", uuid: "res-final", user_message_uuids: [steer1.uuid, steer2.uuid], subtype: "success", num_turns: 2, session_id: "thread-1" };

      // Keep the stream alive briefly so post-turn refusal checks can run against the idle connection.
      await iter.next();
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
			t.Fatalf("invalid bridge JSON %q: %v", read.Text(), err)
		}
		return out
	}

	send(map[string]any{"type": "start", "thread": "thread-1", "binary": "/bin/echo", "model": "claude-sonnet"})
	for {
		if msg := nextFrame(); msg["type"] == "ready" {
			break
		}
	}
	send(map[string]any{"type": "prompt", "thread": "thread-1", "uuid": "primary-1", "content": []map[string]any{{"type": "text", "text": "start"}}})

	var sawSteer2Started, sawFinalResult bool
	var sentSteer1, sentSteer2 bool
	for !sawFinalResult {
		msg := nextFrame()
		switch msg["type"] {
		case "assistant":
			inner, _ := msg["message"].(map[string]any)
			if inner["id"] == "m1" && !sentSteer1 {
				sentSteer1 = true
				send(map[string]any{"type": "steer", "thread": "thread-1", "turn": "primary-1", "uuid": "steer-1", "content": []map[string]any{{"type": "text", "text": "first steer"}}})
			}
			if inner["id"] == "m2" && !sentSteer2 {
				sentSteer2 = true
				send(map[string]any{"type": "steer", "thread": "thread-1", "turn": "primary-1", "uuid": "steer-2", "content": []map[string]any{{"type": "text", "text": "second steer"}}})
			}
		case "command_lifecycle":
			if msg["command_uuid"] == "steer-2" {
				if msg["state"] == "refused" {
					t.Fatalf("second steer after segmented result was refused: %+v", msg)
				}
				if msg["state"] == "started" {
					sawSteer2Started = true
				}
			}
		case "result":
			if msg["uuid"] == "res-final" {
				sawFinalResult = true
			}
		}
	}
	if !sawSteer2Started {
		t.Fatal("expected second steer to start after first steer resumed the turn")
	}

	// Verify explicit refusal reasons after turn completion and mismatches.
	refusalChecks := []struct {
		payload map[string]any
		uuid    string
		want    string
	}{
		{
			payload: map[string]any{"type": "steer", "thread": "thread-1", "turn": "primary-1", "uuid": "steer-ended", "content": []map[string]any{{"type": "text", "text": "late"}}},
			uuid:    "steer-ended",
			want:    "turn_ended",
		},
		{
			payload: map[string]any{"type": "steer", "thread": "thread-1", "turn": "other-turn", "uuid": "steer-turn", "content": []map[string]any{{"type": "text", "text": "wrong turn"}}},
			uuid:    "steer-turn",
			want:    "turn_changed",
		},
		{
			payload: map[string]any{"type": "steer", "thread": "other-thread", "turn": "primary-1", "uuid": "steer-thread", "content": []map[string]any{{"type": "text", "text": "wrong thread"}}},
			uuid:    "steer-thread",
			want:    "thread_changed",
		},
	}
	for _, check := range refusalChecks {
		send(check.payload)
		for {
			msg := nextFrame()
			if msg["type"] == "command_lifecycle" && msg["command_uuid"] == check.uuid {
				if msg["state"] != "refused" || msg["reason"] != check.want {
					t.Fatalf("check %s: got %+v, want refused/%s", check.uuid, msg, check.want)
				}
				break
			}
		}
	}
}

func TestAgentSDKBridgeSteerSkillSettlingAndInterruptReasons(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	sdk := filepath.Join(t.TempDir(), "mock-steer-reasons-sdk.mjs")
	fixture := `export function query({ prompt }) {
  let releaseSettling;
  let queuedSteerUUID = "";
  return {
    async initializationResult() { return { commands: [] }; },
    async mcpServerStatus() { return []; },
    async setMcpServers() { return {}; },
    async reloadPlugins() { return { commands: [] }; },
    async setPermissionMode() {},
    async applyFlagSettings() {},
    async getContextUsage() { return { totalTokens: 100, rawMaxTokens: 200000 }; },
    async interrupt({ cancelQueued }) {
      if (!cancelQueued) throw new Error("expected cancelQueued");
      return { cancelled: queuedSteerUUID ? [queuedSteerUUID] : [], still_queued: [] };
    },
    async *[Symbol.asyncIterator]() {
      const iter = prompt[Symbol.asyncIterator]();
      const first = (await iter.next()).value;
      yield { type: "assistant", user_message_uuid: first.uuid, message: { id: "m1", content: [{ type: "text", text: "running" }] }, session_id: "thread-1" };

      // Steer 1 arrives, then primary emits result before steer 1 starts -> settling window.
      const steer1 = (await iter.next()).value;
      queuedSteerUUID = steer1.uuid;
      yield { type: "result", uuid: "res-1", user_message_uuid: first.uuid, subtype: "success", num_turns: 1, session_id: "thread-1" };

      // Wait until the test finishes checking turn_settling and interrupts the turn.
      await new Promise((resolve) => { releaseSettling = resolve; });
    },
    close() { releaseSettling?.(); },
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
			t.Fatalf("invalid bridge JSON %q: %v", read.Text(), err)
		}
		return out
	}

	send(map[string]any{"type": "start", "thread": "thread-1", "binary": "/bin/echo", "model": "claude-sonnet"})
	for {
		if msg := nextFrame(); msg["type"] == "ready" {
			break
		}
	}
	send(map[string]any{"type": "prompt", "thread": "thread-1", "uuid": "primary-1", "content": []map[string]any{{"type": "text", "text": "start"}}})
	for {
		if msg := nextFrame(); msg["type"] == "assistant" {
			break
		}
	}

	// 1. Missing skill on steer -> refused/skill_not_loaded.
	send(map[string]any{
		"type":          "steer",
		"thread":        "thread-1",
		"turn":          "primary-1",
		"uuid":          "steer-bad-skill",
		"skill_command": "missing",
		"skill_plugins": []string{"missing"},
		"content":       []map[string]any{{"type": "text", "text": "/missing"}},
	})
	for {
		msg := nextFrame()
		if msg["type"] == "command_lifecycle" && msg["command_uuid"] == "steer-bad-skill" {
			if msg["state"] != "refused" || msg["reason"] != "skill_not_loaded" {
				t.Fatalf("skill refusal: got %+v, want refused/skill_not_loaded", msg)
			}
			break
		}
	}

	// 2. Enqueue steer-1, wait for primary result -> settling window.
	send(map[string]any{"type": "steer", "thread": "thread-1", "turn": "primary-1", "uuid": "steer-1", "content": []map[string]any{{"type": "text", "text": "one"}}})
	for {
		if msg := nextFrame(); msg["type"] == "result" && msg["uuid"] == "res-1" {
			break
		}
	}

	// 3. Steer arriving during settling window -> refused/turn_settling.
	send(map[string]any{"type": "steer", "thread": "thread-1", "turn": "primary-1", "uuid": "steer-settling", "content": []map[string]any{{"type": "text", "text": "two"}}})
	for {
		msg := nextFrame()
		if msg["type"] == "command_lifecycle" && msg["command_uuid"] == "steer-settling" {
			if msg["state"] != "refused" || msg["reason"] != "turn_settling" {
				t.Fatalf("settling refusal: got %+v, want refused/turn_settling", msg)
			}
			break
		}
	}

	// 4. Interrupt cancels queued steer-1 with reason=interrupted.
	send(map[string]any{"type": "interrupt", "thread": "thread-1", "uuid": "primary-1"})
	for {
		msg := nextFrame()
		if msg["type"] == "command_lifecycle" && msg["command_uuid"] == "steer-1" {
			if msg["state"] != "cancelled" || msg["reason"] != "interrupted" {
				t.Fatalf("interrupt cancellation: got %+v, want cancelled/interrupted", msg)
			}
			break
		}
	}
}

func TestAbortedResultWithPendingSteerDoesNotHoldResult(t *testing.T) {
	for _, reason := range []string{"aborted_tools", "aborted_streaming"} {
		t.Run(reason, func(t *testing.T) {
			in, out := io.Pipe()
			defer in.Close()
			defer out.Close()
			go io.Copy(io.Discard, in)

			session := domain.Session{ID: "session", ThreadID: "thread-1", Config: domain.RunConfig{Model: "claude-sonnet"}}
			var terminal []domain.Turn
			r := runtime{
				session: session,
				home:    t.TempDir(),
				process: &exec.Cmd{},
				input:   out,
				done:    make(chan struct{}),
				config:  configuration{Model: "claude-sonnet"},
				opts: harness.StartOptions{OnEvent: func(event domain.Event) error {
					if event.Turn != nil && !event.Turn.Status.Active() {
						terminal = append(terminal, *event.Turn)
					}
					return nil
				}},
			}
			ctx := context.Background()
			turn, _, err := r.SubmitDeferred(ctx, session, "primary", harness.TurnInput{Text: "primary"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			receipt, err := r.SteerDeferred(ctx, session, turn, "steer-1", harness.TurnInput{Text: "steer"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := r.processFrame(frame{Type: "result", Subtype: "success", UUID: "res-abort", TerminalReason: reason}); err != nil {
				t.Fatal(err)
			}
			if r.turn != nil {
				t.Fatalf("aborted result with pending steer should finish immediately, not hold turn")
			}
			if len(terminal) != 1 || terminal[0].Status != domain.ExecutionInterrupted {
				t.Fatalf("expected interrupted turn, got %+v", terminal)
			}
			select {
			case err := <-receipt:
				if !harness.IsUncertain(err) {
					t.Fatalf("expected uncertain receipt for unconfirmed steer on aborted result, got %v", err)
				}
			default:
				t.Fatal("pending steer receipt was not settled")
			}
		})
	}
}

func TestOversizedAndWriteFailedFramesLeaveRuntimeClean(t *testing.T) {
	in, out := io.Pipe()
	defer in.Close()
	defer out.Close()
	go io.Copy(io.Discard, in)

	session := domain.Session{ID: "session", ThreadID: "thread-1", Config: domain.RunConfig{Model: "claude-sonnet"}}
	r := runtime{
		session: session,
		home:    t.TempDir(),
		process: &exec.Cmd{},
		input:   out,
		done:    make(chan struct{}),
		config:  configuration{Model: "claude-sonnet"},
	}
	ctx := context.Background()
	oversized := strings.Repeat("a", maxClaudeFrame+64)

	// 1. Oversized prompt fails deterministically without wedging r.turn.
	if _, _, err := r.SubmitDeferred(ctx, session, "too-big", harness.TurnInput{Text: oversized}, nil); err == nil || harness.IsUncertain(err) {
		t.Fatalf("expected definite delivery error for oversized prompt, got %v", err)
	}
	if r.turn != nil {
		t.Fatalf("oversized prompt left active turn behind: %+v", r.turn)
	}

	// 2. Normal prompt succeeds after oversized prompt failure.
	turn, _, err := r.SubmitDeferred(ctx, session, "primary", harness.TurnInput{Text: "ok"}, nil)
	if err != nil {
		t.Fatalf("normal prompt after oversized failure failed: %v", err)
	}

	// 3. Oversized steer fails deterministically without leaving zombie pendingSteer.
	if _, err := r.SteerDeferred(ctx, session, turn, "steer-big", harness.TurnInput{Text: oversized}, nil); err == nil || harness.IsUncertain(err) {
		t.Fatalf("expected definite delivery error for oversized steer, got %v", err)
	}
	if len(r.turn.pendingSteer) != 0 {
		t.Fatalf("oversized steer left zombie pendingSteer: %+v", r.turn.pendingSteer)
	}

	// 4. Write failure on steer returns uncertain and cleans up pendingSteer.
	_ = in.Close()
	if _, err := r.SteerDeferred(ctx, session, turn, "steer-io", harness.TurnInput{Text: "hello"}, nil); !harness.IsUncertain(err) {
		t.Fatalf("expected uncertain error on pipe write failure, got %v", err)
	}
	if len(r.turn.pendingSteer) != 0 {
		t.Fatalf("failed write left zombie pendingSteer: %+v", r.turn.pendingSteer)
	}
}

func TestOwnsFrameMatchesControlUUIDsExplicitly(t *testing.T) {
	turn := &activeTurn{
		uuid:          "turn-1",
		pendingSteer:  map[string]steerInput{"steer-pending": {}},
		acceptedSteer: map[string]string{"steer-accepted": "op-1"},
	}
	cases := []struct {
		name string
		in   frame
		want bool
	}{
		{"command_lifecycle_empty_uuid", frame{Type: "command_lifecycle", State: "started"}, false},
		{"command_lifecycle_foreign_uuid", frame{Type: "command_lifecycle", CommandUUID: "other-turn", State: "started"}, false},
		{"command_lifecycle_turn_uuid", frame{Type: "command_lifecycle", CommandUUID: "turn-1", State: "started"}, true},
		{"command_lifecycle_pending_steer", frame{Type: "command_lifecycle", CommandUUID: "steer-pending", State: "refused"}, true},
		{"command_lifecycle_accepted_steer", frame{Type: "command_lifecycle", CommandUUID: "steer-accepted", State: "started"}, true},
		{"input_refused_foreign", frame{Type: "input_refused", UUID: "other-turn"}, false},
		{"input_refused_owned", frame{Type: "input_refused", UUID: "turn-1"}, true},
		{"interrupt_applied_empty", frame{Type: "interrupt_applied"}, false},
		{"interrupt_applied_foreign", frame{Type: "interrupt_applied", UUID: "other-turn"}, false},
		{"interrupt_applied_owned", frame{Type: "interrupt_applied", UUID: "turn-1"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := turn.ownsFrame(tc.in); got != tc.want {
				t.Fatalf("ownsFrame(%+v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestInputRefusedRespectsExplicitReasonWithGoal(t *testing.T) {
	cases := []struct {
		name       string
		reason     string
		wantSubstr string
	}{
		{"skill_not_loaded_with_goal", "skill_not_loaded", "未加载所选 Skill"},
		{"goal_tool_unavailable", "goal_tool_unavailable", "目标"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in, out := io.Pipe()
			defer in.Close()
			defer out.Close()
			go io.Copy(io.Discard, in)

			session := domain.Session{ID: "session", ThreadID: "thread-1", Config: domain.RunConfig{Model: "claude-sonnet"}}
			r := runtime{
				session: session,
				home:    t.TempDir(),
				process: &exec.Cmd{},
				input:   out,
				done:    make(chan struct{}),
				config:  configuration{Model: "claude-sonnet"},
			}
			ctx := context.Background()
			_, receipt, err := r.SubmitDeferred(ctx, session, "primary", harness.TurnInput{Text: "primary"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			// Simulate goal present on the active turn.
			r.turn.goal = &domain.GoalProgress{}
			if err := r.processFrame(frame{Type: "input_refused", UUID: r.turn.uuid, Reason: tc.reason}); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-receipt:
				if err == nil || harness.IsUncertain(err) {
					t.Fatalf("expected definite delivery error, got %v", err)
				}
				if !strings.Contains(err.Error(), tc.wantSubstr) {
					t.Fatalf("got error %q, want substring %q", err.Error(), tc.wantSubstr)
				}
			default:
				t.Fatal("prompt receipt was not resolved")
			}
		})
	}
}

func TestAgentSDKBridgeSettlingContextUsageInterruptResetAndPromptReason(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	sdk := filepath.Join(t.TempDir(), "mock-state-machine-sdk.mjs")
	fixture := `export function query({ prompt }) {
  let queuedSteerUUID = "";
  let releaseInterrupt;
  return {
    async initializationResult() { return { commands: [] }; },
    async mcpServerStatus() { return []; },
    async setMcpServers() { return {}; },
    async reloadPlugins() { return { commands: [] }; },
    async setPermissionMode() {},
    async applyFlagSettings() {},
    async getContextUsage() { return { totalTokens: 4321, rawMaxTokens: 200000 }; },
    async interrupt({ cancelQueued }) {
      if (!cancelQueued) throw new Error("expected cancelQueued");
      const cancelled = queuedSteerUUID ? [queuedSteerUUID] : [];
      queuedSteerUUID = "";
      releaseInterrupt?.();
      return { cancelled, still_queued: [] };
    },
    async *[Symbol.asyncIterator]() {
      const iter = prompt[Symbol.asyncIterator]();

      // Turn 1: steer-1 is discarded after primary result -> bridge must emit context_usage AFTER command_lifecycle.
      const turn1 = (await iter.next()).value;
      yield { type: "assistant", user_message_uuid: turn1.uuid, message: { id: "m1", content: [{ type: "text", text: "turn 1" }] }, session_id: "thread-1" };
      const steer1 = (await iter.next()).value;
      yield { type: "result", uuid: "res-1", user_message_uuid: turn1.uuid, subtype: "success", num_turns: 1, session_id: "thread-1" };
      // Task starting during settling window should still be observed without breaking state.
      yield { type: "system", subtype: "task_started", task_id: "task-1", run_id: "run-1", session_id: "thread-1" };
      yield { type: "command_lifecycle", command_uuid: steer1.uuid, state: "discarded", session_id: "thread-1" };

      // Turn 2: steer-2 is cancelled via interrupt during settling window -> interrupting flag must reset afterward.
      const turn2 = (await iter.next()).value;
      yield { type: "assistant", user_message_uuid: turn2.uuid, message: { id: "m2", content: [{ type: "text", text: "turn 2" }] }, session_id: "thread-1" };
      const steer2 = (await iter.next()).value;
      queuedSteerUUID = steer2.uuid;
      yield { type: "result", uuid: "res-2", user_message_uuid: turn2.uuid, subtype: "success", num_turns: 1, session_id: "thread-1" };
      await new Promise((resolve) => { releaseInterrupt = resolve; });

      // Keep stream open for follow-up checks.
      await iter.next();
    },
    close() { releaseInterrupt?.(); },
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
			t.Fatalf("invalid bridge JSON %q: %v", read.Text(), err)
		}
		return out
	}

	send(map[string]any{"type": "start", "thread": "thread-1", "binary": "/bin/echo", "model": "claude-sonnet"})
	for {
		if msg := nextFrame(); msg["type"] == "ready" {
			break
		}
	}

	// 1. Prompt with missing skill emits explicit reason=skill_not_loaded.
	send(map[string]any{
		"type":          "prompt",
		"thread":        "thread-1",
		"uuid":          "prompt-bad-skill",
		"skill_command": "missing",
		"skill_plugins": []string{"missing"},
		"content":       []map[string]any{{"type": "text", "text": "/missing"}},
	})
	for {
		msg := nextFrame()
		if msg["type"] == "input_refused" && msg["uuid"] == "prompt-bad-skill" {
			if msg["reason"] != "skill_not_loaded" {
				t.Fatalf("prompt input_refused reason = %v, want skill_not_loaded", msg["reason"])
			}
			break
		}
	}

	// 2. Turn 1 settling -> steer-1 discarded -> context_usage emitted AFTER command_lifecycle.
	send(map[string]any{"type": "prompt", "thread": "thread-1", "uuid": "primary-1", "content": []map[string]any{{"type": "text", "text": "one"}}})
	for {
		if msg := nextFrame(); msg["type"] == "assistant" {
			break
		}
	}
	send(map[string]any{"type": "steer", "thread": "thread-1", "turn": "primary-1", "uuid": "steer-1", "content": []map[string]any{{"type": "text", "text": "s1"}}})
	var sawDiscarded, sawContextUsage bool
	for !sawContextUsage {
		msg := nextFrame()
		switch msg["type"] {
		case "command_lifecycle":
			if msg["command_uuid"] == "steer-1" && msg["state"] == "discarded" {
				sawDiscarded = true
			}
		case "context_usage":
			if !sawDiscarded {
				t.Fatalf("context_usage arrived before command_lifecycle(discarded): %+v", msg)
			}
			if msg["uuid"] != "res-1" {
				t.Fatalf("context_usage uuid = %v, want res-1", msg["uuid"])
			}
			sawContextUsage = true
		}
	}

	// 3. Turn 2 settling + interrupt -> subsequent late steer must report turn_ended (not stale interrupted).
	send(map[string]any{"type": "prompt", "thread": "thread-1", "uuid": "primary-2", "content": []map[string]any{{"type": "text", "text": "two"}}})
	for {
		if msg := nextFrame(); msg["type"] == "assistant" {
			break
		}
	}
	send(map[string]any{"type": "steer", "thread": "thread-1", "turn": "primary-2", "uuid": "steer-2", "content": []map[string]any{{"type": "text", "text": "s2"}}})
	for {
		if msg := nextFrame(); msg["type"] == "result" && msg["uuid"] == "res-2" {
			break
		}
	}
	send(map[string]any{"type": "interrupt", "thread": "thread-1", "uuid": "primary-2"})
	for {
		msg := nextFrame()
		if msg["type"] == "command_lifecycle" && msg["command_uuid"] == "steer-2" && msg["state"] == "cancelled" {
			break
		}
	}
	send(map[string]any{"type": "steer", "thread": "thread-1", "turn": "primary-2", "uuid": "steer-after-interrupt", "content": []map[string]any{{"type": "text", "text": "late"}}})
	for {
		msg := nextFrame()
		if msg["type"] == "command_lifecycle" && msg["command_uuid"] == "steer-after-interrupt" {
			if msg["state"] != "refused" || msg["reason"] != "turn_ended" {
				t.Fatalf("steer after settled interrupt: got %+v, want refused/turn_ended", msg)
			}
			break
		}
	}
}
