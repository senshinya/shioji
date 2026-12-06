package modelapi

import (
	"encoding/json"
	"math"

	"shioji/internal/domain"
)

// ContextWindowMetadata parses declared input context window sizes from
// Anthropic-compatible and OpenAI Responses-compatible model catalogs.
// Output limit fields such as max_tokens and max_output_tokens are intentionally
// excluded so they cannot be mistaken for an input context window.
type ContextWindowMetadata struct {
	MaxInputTokens  json.RawMessage `json:"max_input_tokens"`
	InputTokenLimit json.RawMessage `json:"input_token_limit"`
	ContextWindow   json.RawMessage `json:"context_window"`
	ContextLength   json.RawMessage `json:"context_length"`
}

// Resolve returns the first valid context window in priority order
// (max_input_tokens -> input_token_limit -> context_window -> context_length),
// bounded by [domain.MinContextWindow, domain.MaxContextWindow].
func (m ContextWindowMetadata) Resolve() int64 {
	for _, raw := range []json.RawMessage{
		m.MaxInputTokens,
		m.InputTokenLimit,
		m.ContextWindow,
		m.ContextLength,
	} {
		if tokens, ok := parseContextWindowJSON(raw); ok && domain.ValidContextWindow(tokens) {
			return tokens
		}
	}
	return 0
}

func (m ContextWindowMetadata) Apply(model domain.Model) domain.Model {
	if tokens := m.Resolve(); tokens > 0 {
		model.ContextWindow = tokens
	}
	return model
}

func parseContextWindowJSON(raw json.RawMessage) (int64, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	var i int64
	if json.Unmarshal(raw, &i) == nil {
		return i, i > 0
	}
	var f float64
	if json.Unmarshal(raw, &f) == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f > 0 && f == math.Trunc(f) {
		return int64(f), true
	}
	return 0, false
}
