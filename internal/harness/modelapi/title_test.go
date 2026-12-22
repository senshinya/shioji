package modelapi

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"shioji/internal/domain"
)

func TestAPITitleModelOrder(t *testing.T) {
	for _, tc := range []struct {
		current   string
		ids, want []string
	}{
		{"gpt-main", []string{"claude-haiku", "gpt-main", "gpt-4o-mini", "gpt-5-nano", "GPT-6-LUNA"}, []string{"GPT-6-LUNA", "gpt-5-nano", "gpt-4o-mini", "claude-haiku", "gpt-main"}},
		{"anthropic/claude-opus", []string{"gpt-5-nano", "anthropic/claude-haiku-4", "anthropic/claude-opus"}, []string{"anthropic/claude-haiku-4", "gpt-5-nano", "anthropic/claude-opus"}},
		{"gemini-pro", []string{"gemini-flash", "gemini-2.5-flash-lite", "gemini-pro"}, []string{"gemini-2.5-flash-lite", "gemini-flash", "gemini-pro"}},
		{"deepseek-v4-pro", []string{"deepseek-reasoner", "deepseek-chat", "deepseek-flash", "deepseek-v4-pro"}, []string{"deepseek-flash", "deepseek-chat", "deepseek-v4-pro"}},
		{"qwen-max", []string{"qwen-turbo", "qwen3.5-flash", "qwen-max"}, []string{"qwen3.5-flash", "qwen-turbo", "qwen-max"}},
		{"private", []string{"gpt-image-mini", "gpt-4o-mini-tts", "gemini-flash-image", "qwen-vl-flash", "random-mini", "private"}, []string{"private"}},
		{"removed", []string{"other"}, nil},
		{"gpt-5-mini", []string{"gpt-5-mini", "gpt-main"}, []string{"gpt-5-mini"}},
	} {
		t.Run(tc.current, func(t *testing.T) {
			var models []domain.Model
			for i, id := range tc.ids {
				models = append(models, domain.Model{ID: id, Default: i == 0})
			}
			var got []string
			for _, m := range titleCandidates(models, tc.current) {
				got = append(got, m.ID)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAPITitleRejectionsAreBoundedAndLocal(t *testing.T) {
	var a, b TitleSelector
	models := []domain.Model{{ID: "gpt-main", Default: true}, {ID: "gpt-mini"}, {ID: "gpt-nano"}}
	var calls []string
	run := func(s *TitleSelector, cause error, want ...string) {
		t.Helper()
		calls = nil
		_, err := s.Generate(t.Context(), models, "", func(m domain.Model) (string, error) { calls = append(calls, m.ID); return "", cause })
		if !errors.Is(err, cause) || !slices.Equal(calls, want) {
			t.Fatalf("calls %v, err %v", calls, err)
		}
	}
	run(&a, context.DeadlineExceeded, "gpt-nano")
	run(&a, errors.New("rate limit"), "gpt-nano")
	run(&a, ErrTitleModelRejected, "gpt-nano", "gpt-mini")
	run(&a, nil, "gpt-main")
	run(&b, nil, "gpt-nano")
	a.rejected["gpt-nano"] = time.Now().Add(-time.Second)
	run(&a, nil, "gpt-nano")
	if got := TitleEffort(domain.Model{Efforts: []string{"high", "low", "none"}}); got != "none" {
		t.Fatal(got)
	}
	if got := TitleEffort(domain.Model{Efforts: []string{"custom"}}); got != "" {
		t.Fatal(got)
	}
}
