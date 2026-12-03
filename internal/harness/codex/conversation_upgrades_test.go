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

	// 2. hook/started + hook/completed -> SystemNotice
	ev = feed(`{"method":"hook/started","params":{"threadId":"thread-1","turnId":"turn-1","hookId":"h1","hookName":"pre-commit","summary":"Running lint"}}`)
	if len(ev) != 1 || ev[0].Item == nil || ev[0].Item.Final || ev[0].Item.SystemNotice == nil {
		t.Fatalf("expected running hook SystemNotice, got %+v", ev)
	}
	ev = feed(`{"method":"hook/completed","params":{"threadId":"thread-1","turnId":"turn-1","hookId":"h1","hookName":"pre-commit","status":"failed","summary":"Lint failed","message":"2 warnings"}}`)
	if len(ev) != 1 || ev[0].Item == nil || !ev[0].Item.Final || ev[0].Item.Status != "failed" || ev[0].Item.SystemNotice.Level != "error" {
		t.Fatalf("expected failed hook SystemNotice, got %+v", ev)
	}

	// 3. mcpServer/oauthLogin/completed -> SystemNotice
	ev = feed(`{"method":"mcpServer/oauthLogin/completed","params":{"threadId":"thread-1","turnId":"turn-1","serverName":"github","success":true}}`)
	if len(ev) != 1 || ev[0].Item == nil || ev[0].Item.SystemNotice == nil || ev[0].Item.SystemNotice.Category != "mcp_signin" {
		t.Fatalf("expected mcp oauth SystemNotice, got %+v", ev)
	}

	// 4. item/autoApprovalReview/started + completed -> AutoApprovalReview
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
