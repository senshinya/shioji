package codex

import (
	"shioji/internal/domain"
	"strings"
	"testing"
)

func TestTitleModelUsesAnAdvertisedLunaWithoutChangingChatConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name   string
		models []domain.Model
		want   string
	}{
		{"available", []domain.Model{{ID: "gpt-6.1-sol", Default: true}, {ID: "gpt-6-luna", Efforts: []string{"low", "medium"}}}, "gpt-6-luna"},
		{"preferred luna", []domain.Model{{ID: "gpt-5.6-luna"}, {ID: "gpt-6-luna", Default: true}}, "gpt-6-luna"},
		{"no luna", []domain.Model{{ID: "gpt-6.1-sol", Default: true}}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model, err := titleModel(tc.models)
			if tc.want == "" {
				if err == nil {
					t.Fatal("missing Luna silently selected another model", model)
				}
				return
			}
			if err != nil || model.ID != tc.want {
				t.Fatal("did not select the available Luna", model, err)
			}
		})
	}
}

func TestTitleModelRejectionRequiresSpecificTerminalError(t *testing.T) {
	for _, tc := range []struct {
		line     string
		rejected bool
	}{
		{`{"type":"turn.failed","error":{"message":"The model 'gpt-mini' does not exist"}}`, true},
		{`{"type":"turn.failed","error":{"code":"model_access_denied"}}`, true},
		{`{"type":"error","message":"model_not_found"}`, false},
		{`{"type":"turn.failed","error":{"message":"unexpected status 404 Not Found: Unknown error"}}`, false},
		{`{"type":"turn.failed","error":{"message":"unexpected status 403 Forbidden"}}`, false},
		{`{"type":"turn.failed","error":{"message":"429 rate limit","code":"model_not_found"}}`, false},
		{`{"type":"turn.failed","error":{"message":"The model gpt-mini is not available right now"}}`, false},
	} {
		if got := titleModelRejected(strings.NewReader(tc.line), "gpt-mini"); got != tc.rejected {
			t.Errorf("rejected = %t for %s", got, tc.line)
		}
	}
}
