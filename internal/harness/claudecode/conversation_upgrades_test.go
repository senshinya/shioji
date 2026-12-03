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
		`{"type":"prompt_suggestion","suggestion":"Run go test ./... to verify"}`,
		`{"type":"result","subtype":"success","total_cost_usd":0.0425,"model":"claude-sonnet-4-5","usage":{"input_tokens":1200,"output_tokens":300,"cache_read_input_tokens":500,"cache_creation_input_tokens":200}}`,
	)

	var (
		gotCompact    *domain.SystemNotice
		gotRetry      *domain.TurnRetry
		gotHookFinal  *domain.SystemNotice
		gotSuggestion string
		gotFinalTurn  *domain.Turn
	)
	for _, ev := range events {
		if ev.Item != nil && ev.Item.SystemNotice != nil {
			switch ev.Item.SystemNotice.Category {
			case "compaction":
				gotCompact = ev.Item.SystemNotice
			case "hook":
				if ev.Item.Final {
					gotHookFinal = ev.Item.SystemNotice
				}
			}
		}
		if ev.Turn != nil && ev.Turn.Retry != nil {
			gotRetry = ev.Turn.Retry
		}
		if ev.Type == "prompt.suggestion" {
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
	if gotHookFinal == nil || gotHookFinal.Level != "info" {
		t.Fatalf("unexpected hook SystemNotice: %+v", gotHookFinal)
	}
	if gotSuggestion != "Run go test ./... to verify" {
		t.Fatalf("unexpected prompt suggestion: %q", gotSuggestion)
	}
	if gotFinalTurn == nil || gotFinalTurn.CostUSD == nil || *gotFinalTurn.CostUSD != 0.0425 || gotFinalTurn.CacheWriteTokens == nil || *gotFinalTurn.CacheWriteTokens != 200 {
		t.Fatalf("unexpected final turn usage metadata: %+v", gotFinalTurn)
	}
}
