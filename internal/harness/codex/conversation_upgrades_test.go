package codex

import (
	"encoding/json"
	"testing"

	"shioji/internal/domain"
)

func TestCodexSystemNoticesAndAutoApprovalReview(t *testing.T) {
	n := NewNormalizer()
	n.Bind("thread-1", "session:1", true)

	feed := func(raw string) []domain.Event {
		t.Helper()
		events, _, err := n.Feed(json.RawMessage(raw))
		if err != nil {
			t.Fatalf("Feed(%s): %v", raw, err)
		}
		return events
	}

	// 1. configWarning -> SystemNotice
	ev := feed(`{"method":"configWarning","params":{"threadId":"thread-1","turnId":"turn-1","summary":"Deprecated flag","details":"Use --new-flag instead"}}`)
	if len(ev) != 1 || ev[0].Item == nil || ev[0].Item.SystemNotice == nil {
		t.Fatalf("expected configWarning SystemNotice item, got %+v", ev)
	}
	if got := ev[0].Item.SystemNotice; got.Category != "config_warning" || got.Level != "warning" || got.Title != "Deprecated flag" || got.Detail != "Use --new-flag instead" {
		t.Fatalf("unexpected configWarning notice: %+v", got)
	}

	// 2. mcpServer/oauthLogin/completed -> SystemNotice
	ev = feed(`{"method":"mcpServer/oauthLogin/completed","params":{"threadId":"thread-1","turnId":"turn-1","serverName":"github","success":true}}`)
	if len(ev) != 1 || ev[0].Item == nil || ev[0].Item.SystemNotice == nil || ev[0].Item.SystemNotice.Category != "mcp_signin" {
		t.Fatalf("expected mcp oauth SystemNotice, got %+v", ev)
	}

	// 3. item/autoApprovalReview/started + completed -> AutoApprovalReview
	ev = feed(`{"method":"item/autoApprovalReview/started","params":{"threadId":"thread-1","turnId":"turn-1","reviewId":"rev-1","action":"Run go test"}}`)
	if len(ev) != 1 || ev[0].Item == nil || ev[0].Item.AutoApprovalReview == nil || ev[0].Item.AutoApprovalReview.Status != "pending" {
		t.Fatalf("expected pending AutoApprovalReview, got %+v", ev)
	}
	ev = feed(`{"method":"item/autoApprovalReview/completed","params":{"threadId":"thread-1","turnId":"turn-1","reviewId":"rev-1","status":"approved","riskLevel":"low","authorization":"workspace","rationale":"Read-only test command","action":"Run go test"}}`)
	if len(ev) != 1 || ev[0].Item == nil || !ev[0].Item.Final || ev[0].Item.AutoApprovalReview == nil {
		t.Fatalf("expected settled AutoApprovalReview, got %+v", ev)
	}
	rev := ev[0].Item.AutoApprovalReview
	if rev.Status != "approved" || rev.Risk != "low" || rev.Authorization != "workspace" || rev.Rationale != "Read-only test command" {
		t.Fatalf("unexpected AutoApprovalReview payload: %+v", rev)
	}
}

func TestOnlyHookStopsWithAnExplicitReasonArePublishedOnTheMatchingTerminalTurn(t *testing.T) {
	for _, tc := range []struct {
		name, method, hookThread, hookTurn, status, kind, text, terminal, want string
	}{
		{"stopped then interrupted", "completed", "thread", "turn", "stopped", "stop", "Save a checkpoint.", "interrupted", "PreCompact · 项目 Hook：Save a checkpoint."},
		{"stopped then completed", "completed", "thread", "turn", "stopped", "stop", "Save a checkpoint.", "completed", "PreCompact · 项目 Hook：Save a checkpoint."},
		{"ordinary start", "started", "thread", "turn", "running", "stop", "Ignored", "completed", ""},
		{"success", "completed", "thread", "turn", "completed", "stop", "Ignored", "completed", ""},
		{"failed hook", "completed", "thread", "turn", "failed", "error", "Ignored", "failed", ""},
		{"blocked hook", "completed", "thread", "turn", "blocked", "stop", "Ignored", "completed", ""},
		{"warning only", "completed", "thread", "turn", "stopped", "warning", "Ignored", "interrupted", ""},
		{"missing reason", "completed", "thread", "turn", "stopped", "stop", " ", "interrupted", ""},
		{"wrong turn", "completed", "thread", "other-turn", "stopped", "stop", "Ignored", "completed", ""},
		{"wrong thread", "completed", "other", "turn", "stopped", "stop", "Ignored", "completed", ""},
		{"thread scoped", "completed", "thread", "", "stopped", "stop", "Ignored", "completed", ""},
		{"turn failed separately", "completed", "thread", "turn", "stopped", "stop", "Ignored", "failed", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := NewNormalizer()
			n.Bind("thread", "session", true)
			n.Bind("other", "another", true)
			feed := func(raw string) []domain.Event {
				t.Helper()
				events, _, err := n.Feed([]byte(raw))
				if err != nil {
					t.Fatal(err)
				}
				return events
			}
			feed(`{"method":"turn/started","params":{"threadId":"thread","turn":{"id":"turn","status":"inProgress"}}}`)
			run := `{"method":"hook/` + tc.method + `","params":{"threadId":"` + tc.hookThread + `","turnId":"` + tc.hookTurn + `","run":{"id":"hook-1","eventName":"preCompact","source":"project","status":"` + tc.status + `","entries":[{"kind":"warning","text":"Other detail"},{"kind":"` + tc.kind + `","text":"` + tc.text + `"}]}}}`
			if got := feed(run); len(got) != 0 {
				t.Fatalf("hook published before terminal: %+v", got)
			}
			end := `{"method":"turn/completed","params":{"threadId":"thread","turn":{"id":"turn","status":"` + tc.terminal + `"}}}`
			got := feed(end)
			if len(got) != 1 || got[0].Turn == nil || string(got[0].Turn.Status) != tc.terminal {
				t.Fatalf("unexpected terminal events: %+v", got)
			}
			raw, _ := json.Marshal(got[0].Turn)
			var rendered struct{ StopReason string }
			if err := json.Unmarshal(raw, &rendered); err != nil || rendered.StopReason != tc.want {
				t.Fatalf("terminal stop reason = %q, want %q (%v)", rendered.StopReason, tc.want, err)
			}
			if late := feed(run); len(late) != 0 {
				t.Fatalf("late hook published: %+v", late)
			}
		})
	}
}
