package domain

import "testing"

func TestBrowserCompleteDirective(t *testing.T) {
	cases := []struct {
		name string
		text string
		want bool
	}{
		{name: "standard chinese title", text: `::browser-complete{title="复现作者明细为空"}`, want: true},
		{name: "standard english title", text: `::browser-complete{title="Stopped browser work"}`, want: true},
		{name: "surrounding whitespace", text: "  ::browser-complete{title=\"Done\"}\n", want: true},
		{name: "escaped quote and braces in value", text: `::browser-complete{title="Checked {foo} \"bar\""}`, want: true},
		{name: "single quoted value", text: `::browser-complete{title='Done'}`, want: true},
		{name: "empty attributes", text: `::browser-complete{}`, want: true},
		{name: "trailing prose", text: `::browser-complete{title="Done"} extra`, want: false},
		{name: "inline prose mention", text: `正文出现 ::browser-complete{title="复现作者明细为空"}`, want: false},
		{name: "backtick quoted", text: "`::browser-complete{title=\"Done\"}`", want: false},
		{name: "unclosed brace", text: `::browser-complete{title="Done"`, want: false},
		{name: "unclosed quote", text: `::browser-complete{title="Done}`, want: false},
		{name: "multiline", text: "::browser-complete{title=\"Done\"\n}", want: false},
		{name: "other directive", text: `::artifact-template{display_name="Deck"}`, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := BrowserCompleteDirective(tc.text); got != tc.want {
				t.Fatalf("BrowserCompleteDirective(%q) = %v, want %v", tc.text, got, tc.want)
			}
		})
	}
}

func TestHistorySpacerBrowserCompleteDirective(t *testing.T) {
	directive := `::browser-complete{title="复现作者明细为空"}`
	if !HistorySpacer(Item{Kind: "assistant", Text: directive, Final: true}) {
		t.Fatal("standalone browser-complete assistant item should be a history spacer")
	}
	if HistorySpacer(Item{Kind: "user", Text: directive, Final: true}) {
		t.Fatal("user item must not be treated as a history spacer")
	}
	if HistorySpacer(Item{Kind: "assistant", Text: "正文出现 " + directive, Final: true}) {
		t.Fatal("prose mentioning browser-complete must not be treated as a history spacer")
	}
	if HistorySpacer(Item{Kind: "assistant", Text: directive, Final: true, Parts: []ContentPart{{Text: "keep"}}}) {
		t.Fatal("assistant item with parts must not be treated as a history spacer")
	}
	if HistorySpacer(Item{Kind: "assistant", Text: directive, Final: true, Questions: []Question{{Text: "Q?"}}}) {
		t.Fatal("assistant item with questions must not be treated as a history spacer")
	}
}

func TestHistorySpacerKeepsStructuredCards(t *testing.T) {
	cases := []struct {
		name string
		item Item
	}{
		{
			name: "plan proposal without text",
			item: Item{Kind: "assistant", Final: true, PlanProposal: &PlanProposal{Title: "Plan", Steps: []string{"Step 1"}}},
		},
		{
			name: "system notice without text",
			item: Item{Kind: "system", Final: true, SystemNotice: &SystemNotice{Category: "compaction", Title: "上下文已压缩"}},
		},
		{
			name: "auto approval review on request item",
			item: Item{Kind: "request", Presentation: AutomaticApprovalPresentation, Final: true, AutoApprovalReview: &AutoApprovalReview{Status: "approved", Risk: "low"}},
		},
		{
			name: "mcp app card without text",
			item: Item{Kind: "activity", Final: true, McpApp: &McpAppSurface{Server: "docs", Tool: "open_doc", ResourceURI: "ui://docs/1"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if HistorySpacer(tc.item) {
				t.Fatalf("HistorySpacer(%+v) = true, want false", tc.item)
			}
		})
	}
}
