package localmcp

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"shioji/internal/domain"
)

type stubHistoryReader struct{}

func (stubHistoryReader) ListTurns(q domain.SessionHistoryListQuery) ([]domain.SessionHistoryTurnSummary, error) {
	return []domain.SessionHistoryTurnSummary{{Order: 1, TurnID: "t1", HarnessID: "codex", UserPreview: "hello"}}, nil
}

func (stubHistoryReader) SearchHistory(q domain.SessionHistorySearchQuery) ([]domain.SessionHistorySearchHit, error) {
	return []domain.SessionHistorySearchHit{{TurnOrder: 1, TurnID: "t1", Kind: "assistant", Snippet: "matched " + q.Query}}, nil
}

func (stubHistoryReader) ReadTurn(q domain.SessionHistoryReadQuery) (domain.SessionHistoryTurnDetail, error) {
	return domain.SessionHistoryTurnDetail{Order: q.TurnOrder, TurnID: "t1", Items: []domain.SessionHistoryItemDetail{{ID: "a1", Kind: "assistant", Text: "full detail"}}}, nil
}

func TestHistoryServerAuthAndToolCalls(t *testing.T) {
	srv, err := StartHistoryServer(stubHistoryReader{})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	// Unauthenticated request must fail with 401.
	resp, err := http.Post(srv.URL, "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	callRPC := func(payload map[string]any) map[string]any {
		b, _ := json.Marshal(payload)
		req, _ := http.NewRequest(http.MethodPost, srv.URL, bytes.NewReader(b))
		req.Header.Set("Authorization", srv.AuthHeader())
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", res.StatusCode)
		}
		var out map[string]any
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	listOut := callRPC(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	tools := listOut["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 3 {
		t.Fatalf("expected 3 history tools, got %d", len(tools))
	}

	readOut := callRPC(map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/call",
		"params":  map[string]any{"name": ToolHistoryRead, "arguments": map[string]any{"turnOrder": 1}},
	})
	content := readOut["result"].(map[string]any)["content"].([]any)
	text := content[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "full detail") {
		t.Fatalf("unexpected tool output: %s", text)
	}
}
