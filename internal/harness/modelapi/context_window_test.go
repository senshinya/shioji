package modelapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"shioji/internal/domain"
)

func TestContextWindowMetadataPriorityAndGuards(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want int64
	}{
		{
			name: "max_input_tokens preferred and max_tokens ignored",
			raw:  `{"max_input_tokens":1048576,"max_tokens":262144,"context_window":200000}`,
			want: 1_048_576,
		},
		{
			name: "input_token_limit supported",
			raw:  `{"input_token_limit":1000000,"max_output_tokens":65536}`,
			want: 1_000_000,
		},
		{
			name: "context_window supported",
			raw:  `{"context_window":256000}`,
			want: 256_000,
		},
		{
			name: "context_length supported",
			raw:  `{"context_length":128000}`,
			want: 128_000,
		},
		{
			name: "output limit fields alone must never be adopted",
			raw:  `{"max_tokens":262144,"max_output_tokens":65536}`,
			want: 0,
		},
		{
			name: "dirty value below 32k is rejected",
			raw:  `{"max_input_tokens":8192,"context_length":4096}`,
			want: 0,
		},
		{
			name: "runaway value above 2M is rejected",
			raw:  `{"max_input_tokens":10000000}`,
			want: 0,
		},
		{
			name: "invalid higher-priority field falls through to next valid field",
			raw:  `{"max_input_tokens":4096,"context_window":1000000}`,
			want: 1_000_000,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var meta ContextWindowMetadata
			if err := json.Unmarshal([]byte(tc.raw), &meta); err != nil {
				t.Fatal(err)
			}
			if got := meta.Resolve(); got != tc.want {
				t.Fatalf("Resolve() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestProbeAnthropicFallsBackToModelListForContextWindow(t *testing.T) {
	// Mirrors real gateways (such as astergate) that return 404 for GET /v1/models/{id}
	// and expose max_input_tokens + max_tokens on GET /v1/models.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/models/gemini-4-neon":
			http.NotFound(w, r)
		case "GET /v1/models":
			fmt.Fprint(w, `{"data":[{"id":"gemini-4-neon","max_input_tokens":1048576,"max_tokens":262144},{"id":"small-dirty","max_input_tokens":8192}]}`)
		case "POST /v1/messages":
			http.Error(w, "invalid", http.StatusBadRequest)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	got := ProbeAnthropic(context.Background(), domain.APIConfiguration{
		Endpoint: server.URL, Model: "gemini-4-neon", Credential: "fixture",
	})
	if got.ContextWindow != 1_048_576 {
		t.Fatalf("ProbeAnthropic ContextWindow = %d, want 1048576", got.ContextWindow)
	}

	models, err := Models(context.Background(), domain.AgentResponses, domain.APIConfiguration{
		Endpoint: server.URL + "/v1", Credential: "fixture",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0].ContextWindow != 1_048_576 || models[1].ContextWindow != 0 {
		t.Fatalf("Models context windows = %+v", models)
	}
}
