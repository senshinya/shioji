package claudecode

import (
	"testing"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

func TestClaudeSystemNoticesRetryAndPromptSuggestion(t *testing.T) {
	var events []domain.Event
	r := runtime{
		turn:    sdkTestTurn("turn-1"),
		session: domain.Session{ThreadID: "thread-1"},
		opts: harness.StartOptions{
			OnEvent: func(e domain.Event) error {
				events = append(events, e)
				return nil
			},
		},
	}

	feedSDK(t, &r,
		`{"type":"system","subtype":"compact_boundary","uuid":"c1","compact_metadata":{"trigger":"auto","pre_tokens":145000,"post_tokens":32000}}`,
		`{"type":"system","subtype":"api_retry","attempt":2,"max_retries":5,"retry_delay_ms":4000,"reason":"529 overloaded"}`,
		`{"type":"system","subtype":"hook_started","hook_name":"format","summary":"Formatting Go files"}`,
		`{"type":"system","subtype":"hook_response","hook_name":"format","status":"completed","summary":"Formatted 3 files"}`,
		`{"type":"result","subtype":"success","total_cost_usd":0.0425,"model":"claude-sonnet-4-5","usage":{"input_tokens":1200,"output_tokens":300,"cache_read_input_tokens":500,"cache_creation_input_tokens":200}}`,
		`{"type":"prompt_suggestion","session_id":"other","suggestion":"wrong thread"}`,
		`{"type":"prompt_suggestion","session_id":"thread-1","suggestion":"Run go test ./... to verify"}`,
		`{"type":"prompt_suggestion","session_id":"thread-1","suggestion":"duplicate"}`,
	)

	var (
		gotCompact    *domain.SystemNotice
		gotRetry      *domain.TurnRetry
		gotSuggestion string
		gotFinalTurn  *domain.Turn
	)
	for _, ev := range events {
		if ev.Item != nil && ev.Item.SystemNotice != nil {
			switch ev.Item.SystemNotice.Category {
			case "compaction":
				gotCompact = ev.Item.SystemNotice
			case "hook":
				t.Fatalf("ordinary hook notification entered the transcript: %+v", ev.Item.SystemNotice)
			}
		}
		if ev.Turn != nil && ev.Turn.Retry != nil {
			gotRetry = ev.Turn.Retry
		}
		if ev.Type == "prompt.suggestion" {
			if gotFinalTurn == nil || ev.SuggestionTurnID != gotFinalTurn.ID || gotSuggestion != "" {
				t.Fatal("prediction was unbound, early or duplicated")
			}
			gotSuggestion = ev.PromptSuggestion
		}
		if ev.Turn != nil && ev.Turn.Status == domain.ExecutionCompleted {
			gotFinalTurn = ev.Turn
		}
	}

	if gotCompact == nil || gotCompact.Trigger != "auto" || gotCompact.BeforeTokens == nil || *gotCompact.BeforeTokens != 145000 || gotCompact.AfterTokens == nil || *gotCompact.AfterTokens != 32000 {
		t.Fatalf("unexpected compaction SystemNotice: %+v", gotCompact)
	}
	if gotRetry == nil || gotRetry.Attempt != 2 || gotRetry.MaxAttempts != 5 || gotRetry.DelayMS != 4000 || gotRetry.Reason != "529 overloaded" {
		t.Fatalf("unexpected TurnRetry: %+v", gotRetry)
	}
	if gotSuggestion != "Run go test ./... to verify" {
		t.Fatalf("unexpected prompt suggestion: %q", gotSuggestion)
	}
	if gotFinalTurn == nil || gotFinalTurn.CostUSD == nil || *gotFinalTurn.CostUSD != 0.0425 || gotFinalTurn.CacheWriteTokens == nil || *gotFinalTurn.CacheWriteTokens != 200 {
		t.Fatalf("unexpected final turn usage metadata: %+v", gotFinalTurn)
	}
}

func TestClaudeFallbackAndWarningsBelongToCurrentTurn(t *testing.T) {
	var notices []domain.SystemNotice
	var actual string
	r := runtime{session: domain.Session{ThreadID: "live", Config: domain.RunConfig{Model: "chosen"}}, turn: sdkTestTurn("now"),
		opts: harness.StartOptions{OnEvent: func(e domain.Event) error {
			if e.Item != nil && e.Item.SystemNotice != nil {
				notices = append(notices, *e.Item.SystemNotice)
			}
			if e.Turn != nil {
				actual = e.Turn.Model
			}
			return nil
		}}}
	feedSDK(t, &r,
		`{"type":"system","subtype":"model_refusal_fallback","session_id":"live","uuid":"old","isReplay":true,"original_model":"chosen","fallback_model":"old"}`,
		`{"type":"system","subtype":"model_refusal_fallback","session_id":"other","uuid":"foreign","original_model":"chosen","fallback_model":"foreign"}`,
		`{"type":"system","subtype":"model_refusal_fallback","session_id":"live","uuid":"late","refused_user_message_uuid":"previous","original_model":"chosen","fallback_model":"late"}`,
		`{"type":"system","subtype":"model_refusal_fallback","session_id":"live","uuid":"local","scope":"local","original_model":"chosen","fallback_model":"side"}`,
		`{"type":"system","subtype":"informational","session_id":"live","uuid":"passive","level":"notice","content":"Stop says: ok"}`,
		`{"type":"system","subtype":"informational","session_id":"live","uuid":"quiet","level":"info","content":"ok"}`)
	if len(notices) != 1 || r.turn.model != "" {
		t.Fatal("unexpected session change", notices, r.turn.model)
	}
	feedSDK(t, &r,
		`{"type":"system","subtype":"model_refusal_fallback","session_id":"live","uuid":"fallback","original_model":"chosen","fallback_model":"actual","content":"Retry"}`,
		`{"type":"system","subtype":"informational","session_id":"live","uuid":"blocked","level":"notice","content":"Stop says: blocked","prevent_continuation":true}`,
		`{"type":"system","subtype":"informational","session_id":"live","uuid":"blocked","level":"warning","content":"duplicate"}`,
		`{"type":"result","subtype":"success"}`)
	if actual != "actual" || r.session.Config.Model != "chosen" || len(notices) != 3 || notices[1].Detail != "Retry" || notices[2].Level != "warning" {
		t.Fatalf("actual=%q selection=%q notices=%+v", actual, r.session.Config.Model, notices)
	}
}
