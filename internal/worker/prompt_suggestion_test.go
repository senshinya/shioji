package worker_test

import (
	"testing"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestWorkerDeliversPromptSuggestionWithoutAnotherTurn(t *testing.T) {
	_, client, provider := startServer(t)
	var w domain.Workspace
	call(t, client, "workspace.create", map[string]any{"name": "Prediction", "folders": []string{t.TempDir()}}, &w)
	var ready domain.Readiness
	call(t, client, "readiness", nil, &ready)
	var snapshot domain.Snapshot
	call(t, client, "snapshot", nil, &snapshot)
	var op domain.Operation
	call(t, client, "session.submit", domain.Submission{OperationID: "predict", WorkspaceID: w.ID, Text: "check the tests", RequestPromptSuggestion: true, Config: domain.RunConfig{Model: ready.Models[0].ID, Permission: "read-only"}}, &op)
	after := snapshot.Sequence
	var turn string
	wait(t, func() bool {
		var page protocol.EventPage
		call(t, client, "events.watch", map[string]any{"after": after, "generation": snapshot.Generation, "waitMs": 300}, &page)
		for _, e := range page.Events {
			after = e.Sequence
			if e.SessionID != op.SessionID {
				continue
			}
			if e.Turn != nil && e.Turn.Status == domain.ExecutionCompleted {
				turn = e.Turn.ID
			}
			if e.Type == "prompt.suggestion" {
				if turn == "" || turn != e.SuggestionTurnID || e.PromptSuggestion != "再跑一次测试" || e.SuggestionUsage == nil || e.SuggestionUsage.InputTokens == nil || *e.SuggestionUsage.InputTokens != 11 {
					t.Fatalf("wrong suggestion for %s: %+v", turn, e)
				}
				return true
			}
		}
		return false
	})
	var detail domain.SessionDetail
	call(t, client, "session", protocol.SessionQuery{ID: op.SessionID}, &detail)
	if len(detail.Turns) != 1 || len(detail.Items) != 2 || len(provider.Inputs()) != 1 || len(provider.SuggestionInputs()) != 1 {
		t.Fatalf("turns=%d items=%d user requests=%d predictions=%d", len(detail.Turns), len(detail.Items), len(provider.Inputs()), len(provider.SuggestionInputs()))
	}
}
