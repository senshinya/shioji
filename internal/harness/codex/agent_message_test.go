package codex

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"shioji/internal/domain"
	"shioji/internal/harness/codex/wire"
)

func TestBrowserCompleteDirectiveStreamingSuppressed(t *testing.T) {
	n := NewNormalizer()
	n.Bind("thread", "session", true)
	workFeed(t, n, `{"method":"turn/started","params":{"threadId":"thread","turn":{"id":"turn","status":"inProgress"}}}`)
	started := workFeed(t, n, `{"method":"item/started","params":{"threadId":"thread","turnId":"turn","item":{"id":"msg","type":"agentMessage","phase":"commentary","text":""}}}`)
	if len(started) != 1 || started[0].Item == nil || started[0].Item.Text != "" {
		t.Fatalf("unexpected started event: %+v", started)
	}
	for _, chunk := range []string{"::", "browser", "-complete", `{title="`, "复现作者明细为空", `"}`} {
		packet, _ := json.Marshal(map[string]any{
			"method": "item/agentMessage/delta",
			"params": map[string]any{"threadId": "thread", "turnId": "turn", "itemId": "msg", "delta": chunk},
		})
		events, _, err := n.Feed(packet)
		if err != nil {
			t.Fatal(err)
		}
		if len(events) != 0 {
			t.Fatalf("delta %q leaked directive text: %+v", chunk, events)
		}
	}
	completed := workFeed(t, n, `{"method":"item/completed","params":{"threadId":"thread","turnId":"turn","item":{"id":"msg","type":"agentMessage","phase":"commentary","text":"::browser-complete{title=\"复现作者明细为空\"}"}}}`)
	if len(completed) != 1 || completed[0].Item == nil {
		t.Fatalf("unexpected completed events: %+v", completed)
	}
	item := *completed[0].Item
	if item.Kind != "assistant" || !item.Final || item.Text != "" || !domain.HistorySpacer(item) {
		t.Fatalf("completed browser-complete item = %+v, want empty finalized spacer", item)
	}
}

func TestBrowserCompletePrefixDivergenceFlushesImmediately(t *testing.T) {
	n := NewNormalizer()
	n.Bind("thread", "session", true)
	workFeed(t, n, `{"method":"item/started","params":{"threadId":"thread","turnId":"turn","item":{"id":"msg1","type":"agentMessage","phase":"commentary","text":""}}}`)
	if events := workFeed(t, n, `{"method":"item/agentMessage/delta","params":{"threadId":"thread","turnId":"turn","itemId":"msg1","delta":":"}}`); len(events) != 0 {
		t.Fatalf("ambiguous ':' prefix was not held: %+v", events)
	}
	events := workFeed(t, n, `{"method":"item/agentMessage/delta","params":{"threadId":"thread","turnId":"turn","itemId":"msg1","delta":"warning: check logs"}}`)
	if len(events) != 1 || events[0].Item == nil || events[0].Item.Text != ":warning: check logs" {
		t.Fatalf("diverged prefix did not flush immediately: %+v", events)
	}

	// A message that completes as a bare ":" must still be emitted verbatim on completion.
	workFeed(t, n, `{"method":"item/started","params":{"threadId":"thread","turnId":"turn","item":{"id":"msg2","type":"agentMessage","phase":"commentary","text":""}}}`)
	workFeed(t, n, `{"method":"item/agentMessage/delta","params":{"threadId":"thread","turnId":"turn","itemId":"msg2","delta":":"}}`)
	completed := workFeed(t, n, `{"method":"item/completed","params":{"threadId":"thread","turnId":"turn","item":{"id":"msg2","type":"agentMessage","phase":"commentary","text":":"}}}`)
	if len(completed) != 1 || completed[0].Item == nil || completed[0].Item.Text != ":" {
		t.Fatalf("completed short colon message = %+v, want ':'", completed)
	}
}

func TestBrowserCompleteDirectiveWithProseCodeFenceAndPhase(t *testing.T) {
	cases := []struct {
		name  string
		phase string
		text  string
		want  string
	}{
		{
			name:  "standalone commentary directive",
			phase: "commentary",
			text:  `::browser-complete{title="复现作者明细为空"}`,
			want:  "",
		},
		{
			name:  "omitted phase standalone directive",
			phase: "",
			text:  `::browser-complete{title="Stopped browser work"}`,
			want:  "",
		},
		{
			name:  "leading directive before prose",
			phase: "commentary",
			text:  "::browser-complete{title=\"复现作者明细为空\"}\n\n接下来排查后端接口。",
			want:  "接下来排查后端接口。",
		},
		{
			name:  "trailing directive after prose",
			phase: "commentary",
			text:  "先完成页面复现。\n::browser-complete{title=\"复现作者明细为空\"}",
			want:  "先完成页面复现。",
		},
		{
			name:  "inline mention preserved",
			phase: "commentary",
			text:  `正文出现 ::browser-complete{title="复现作者明细为空"}`,
			want:  `正文出现 ::browser-complete{title="复现作者明细为空"}`,
		},
		{
			name:  "fenced code block preserved",
			phase: "commentary",
			text:  "示例：\n```\n::browser-complete{title=\"复现作者明细为空\"}\n```",
			want:  "示例：\n```\n::browser-complete{title=\"复现作者明细为空\"}\n```",
		},
		{
			name:  "final answer preserved verbatim",
			phase: "final_answer",
			text:  "::browser-complete{title=\"复现作者明细为空\"}\n\n说明",
			want:  "::browser-complete{title=\"复现作者明细为空\"}\n\n说明",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rawItem := map[string]any{"id": "m", "type": "agentMessage", "text": tc.text}
			if tc.phase != "" {
				rawItem["phase"] = tc.phase
			}
			encoded, _ := json.Marshal(rawItem)
			var source wire.Item
			if err := json.Unmarshal(encoded, &source); err != nil {
				t.Fatal(err)
			}
			if got := normalizeItem(source, true).Text; got != tc.want {
				t.Fatalf("normalizeItem text = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBrowserCompleteDirectiveInChildWorkDoesNotPolluteLatest(t *testing.T) {
	n := NewNormalizer()
	n.Bind("root", "session", false)
	workFeed(t, n, `{"method":"turn/started","params":{"threadId":"root","turn":{"id":"parent-turn","status":"inProgress"}}}`)
	workFeed(t, n, `{"method":"item/completed","params":{"threadId":"root","turnId":"parent-turn","item":{"type":"collabAgentToolCall","id":"spawn","tool":"spawnAgent","status":"completed","senderThreadId":"root","receiverThreadIds":["child"],"prompt":"Inspect page","agentsStates":{"child":{"status":"running"}}}}}`)
	es := workFeed(t, n, `{"method":"item/completed","params":{"threadId":"child","turnId":"child-turn","item":{"type":"mcpToolCall","id":"cua","server":"cua_repl","tool":"js","status":"completed"}}}`)
	var latest string
	for _, e := range es {
		if e.Work != nil {
			latest = e.Work.Latest
		}
	}
	if latest != "cua_repl · js" {
		t.Fatalf("child latest = %q, want cua_repl · js", latest)
	}
	workFeed(t, n, `{"method":"item/started","params":{"threadId":"child","turnId":"child-turn","item":{"type":"agentMessage","id":"close","phase":"commentary","text":"","status":"inProgress"}}}`)
	if deltaEvents := workFeed(t, n, `{"method":"item/agentMessage/delta","params":{"threadId":"child","turnId":"child-turn","itemId":"close","delta":"::browser-complete{title=\"Checked\"}"}}`); len(deltaEvents) != 0 {
		t.Fatalf("child browser-complete delta leaked events: %+v", deltaEvents)
	}
	completed := workFeed(t, n, `{"method":"item/completed","params":{"threadId":"child","turnId":"child-turn","item":{"type":"agentMessage","id":"close","phase":"commentary","text":"::browser-complete{title=\"Checked\"}","status":"completed"}}}`)
	for _, e := range completed {
		if e.Work != nil && (strings.Contains(e.Work.Latest, "browser-complete") || e.Work.Latest != "cua_repl · js") {
			t.Fatalf("child browser-complete overwrote latest: %q", e.Work.Latest)
		}
		if e.WorkItem != nil && e.WorkItem.Text != "" {
			t.Fatalf("child browser-complete item text leaked: %q", e.WorkItem.Text)
		}
	}
}

func TestConversationImportOmitsBrowserCompleteDirectives(t *testing.T) {
	r := &Runtime{
		protocol: &protocolSupport{methods: map[string]bool{"thread/read": true, "thread/turns/list": true}},
		pending:  map[string]chan wire.Message{},
		done:     make(chan struct{}),
	}
	r.stdin = workInputWriter{write: func(b []byte) (int, error) {
		var q wire.Message
		json.Unmarshal(b, &q)
		var result any
		switch q.Method {
		case "thread/read":
			result = map[string]any{"thread": map[string]any{"id": "source", "cwd": "/project", "preview": "排查作者为空", "status": map[string]any{"type": "idle"}}}
		case "thread/turns/list":
			result = map[string]any{"data": []any{
				map[string]any{
					"id":        "t-1",
					"status":    "completed",
					"itemsView": "full",
					"items": []any{
						map[string]any{"id": "tool-1", "type": "mcpToolCall", "server": "cua_repl", "tool": "js", "status": "completed"},
						map[string]any{"id": "bc-1", "type": "agentMessage", "phase": "commentary", "text": `::browser-complete{title="复现作者明细为空"}`},
						map[string]any{"id": "tool-2", "type": "commandExecution", "command": "git status", "status": "completed"},
						map[string]any{"id": "reply-1", "type": "agentMessage", "phase": "final_answer", "text": "找到原因了。"},
					},
				},
			}}
		default:
			t.Fatalf("unexpected RPC %s", q.Method)
		}
		encoded, _ := json.Marshal(result)
		r.mu.Lock()
		ch := r.pending[string(q.ID)]
		r.mu.Unlock()
		ch <- wire.Message{Result: encoded}
		return len(b), nil
	}}
	preview, err := r.ReadConversation(context.Background(), domain.LaunchContext{CWD: "/project"}, "source")
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Items) != 3 {
		t.Fatalf("imported items = %+v, want 3 items without browser-complete", preview.Items)
	}
	for _, item := range preview.Items {
		if strings.Contains(item.Text, "browser-complete") {
			t.Fatalf("imported item leaked browser-complete: %+v", item)
		}
	}
}
