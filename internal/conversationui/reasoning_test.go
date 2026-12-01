package conversationui

import (
	"strings"
	"testing"

	"shioji/internal/domain"
)

func TestReasoningStreamingHoldsTrailingNewlinesUntilMeaningfulContent(t *testing.T) {
	chunks := []struct {
		raw  string
		want string
	}{
		{"   ", ""},
		{"   \n\n", ""},
		{"   \n\n\t ", ""},
		{"First paragraph.", "First paragraph."},
		{"First paragraph.\n", "First paragraph."},
		{"First paragraph.\n\n\n", "First paragraph."},
		{"First paragraph.\n\n\n  \t\r\n", "First paragraph."},
		{"First paragraph.\n\n\nSecond paragraph.\n\n\n", "First paragraph.\n\n\nSecond paragraph."},
		{"First paragraph.\n\n\nSecond paragraph.\n\n\n\n", "First paragraph.\n\n\nSecond paragraph."},
	}
	for _, tc := range chunks {
		item := domain.Item{Kind: "activity", Presentation: "reasoning", Text: tc.raw}
		if got := ReasoningForDisplay(item).Text; got != tc.want {
			t.Errorf("ReasoningForDisplay(%q).Text = %q, want %q", tc.raw, got, tc.want)
		}
		if got := ReasoningSummaryText(item); got != tc.want {
			t.Errorf("ReasoningSummaryText(%q) = %q, want %q", tc.raw, got, tc.want)
		}
		partItem := domain.Item{Kind: "activity", Presentation: "reasoning", Parts: []domain.ContentPart{{Kind: "text", Text: tc.raw}}}
		displayParts := ReasoningForDisplay(partItem).Parts
		gotPart := ""
		if len(displayParts) > 0 {
			gotPart = displayParts[0].Text
		}
		if gotPart != tc.want {
			t.Errorf("ReasoningForDisplay(part %q) = %q, want %q", tc.raw, gotPart, tc.want)
		}
		if got := ReasoningSummaryText(partItem); got != tc.want {
			t.Errorf("ReasoningSummaryText(part %q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	// Verify strict prefix monotonicity across arbitrary streaming increments,
	// including leading spaces, same-line trailing spaces, and multi-newlines.
	increments := []string{"  ", "\n", "Alpha", "  ", "\n", "   ", "\n\n", "Beta ", "gamma", "\r\n", "\n"}
	var cumulative, prev string
	for _, delta := range increments {
		cumulative += delta
		got := ReasoningForDisplay(domain.Item{Kind: "activity", Presentation: "reasoning", Text: cumulative}).Text
		if !strings.HasPrefix(got, prev) {
			t.Fatalf("display text shrank or broke prefix monotonicity: prev=%q next=%q (raw=%q)", prev, got, cumulative)
		}
		prev = got
	}
	if prev != "  \nAlpha  \n   \n\nBeta gamma" {
		t.Fatalf("final streamed text = %q, want trailing newlines dropped", prev)
	}
}
