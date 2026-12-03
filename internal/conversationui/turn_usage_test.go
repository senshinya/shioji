package conversationui

import (
	"strings"
	"testing"

	"shioji/internal/domain"
)

func i64(v int64) *int64       { return &v }
func f64(v float64) *float64   { return &v }

func TestCompactTokenCount(t *testing.T) {
	cases := []struct {
		in   *int64
		want string
	}{
		{nil, "—"},
		{i64(0), "0"},
		{i64(999), "999"},
		{i64(1000), "1000"},
		{i64(1001), "1.0k"},
		{i64(19676), "19.7k"},
		{i64(882383), "882.4k"},
		{i64(999949), "999.9k"},
		{i64(999950), "1.0M"},
		{i64(1000000), "1.0M"},
		{i64(6124361), "6.1M"},
	}
	for _, tc := range cases {
		if got := CompactTokenCount(tc.in); got != tc.want {
			t.Errorf("CompactTokenCount(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestTurnUsageSummaryLayer1(t *testing.T) {
	claude := domain.Turn{
		InputTokens:           i64(6124361),
		OutputTokens:          i64(81924),
		CachedInputTokens:     i64(5756300),
		ReasoningOutputTokens: i64(12929),
		CacheWriteTokens:      i64(194371),
		CostUSD:               f64(8.6495),
	}
	if got, want := TurnUsageSummary(claude), "输入 6.1M · 输出 81.9k · $8.65"; got != want {
		t.Fatalf("claude summary = %q, want %q", got, want)
	}

	tinyCost := domain.Turn{
		InputTokens:  i64(1200),
		OutputTokens: i64(340),
		CostUSD:      f64(0.0042),
	}
	if got, want := TurnUsageSummary(tinyCost), "输入 1.2k · 输出 340 · $0.0042"; got != want {
		t.Fatalf("tiny cost summary = %q, want %q", got, want)
	}

	codex := domain.Turn{
		InputTokens:       i64(882383),
		OutputTokens:      i64(3932),
		CachedInputTokens: i64(847616),
	}
	if got, want := TurnUsageSummary(codex), "输入 882.4k · 输出 3.9k"; got != want {
		t.Fatalf("codex summary = %q, want %q", got, want)
	}

	if got, want := TurnUsageSummary(domain.Turn{}), "输入 — · 输出 —"; got != want {
		t.Fatalf("missing summary = %q, want %q", got, want)
	}
}

func TestBuildTurnUsageDetailsTreeHierarchy(t *testing.T) {
	claude := domain.Turn{
		InputTokens:           i64(6124361),
		OutputTokens:          i64(81924),
		CachedInputTokens:     i64(5756300),
		ReasoningOutputTokens: i64(12929),
		CacheWriteTokens:      i64(194371),
		CostUSD:               f64(8.6495),
		Model:                 "claude-opus-4-6",
	}
	details := BuildTurnUsageDetails(claude)
	if !HasTurnUsage(claude) {
		t.Fatal("expected HasTurnUsage true")
	}
	if details.Cost != "$8.6495" {
		t.Fatalf("cost = %q, want $8.6495", details.Cost)
	}
	if details.Total != "总计 6,206,285" {
		t.Fatalf("total = %q, want 总计 6,206,285", details.Total)
	}
	if details.Model != "claude-opus-4-6" {
		t.Fatalf("model = %q", details.Model)
	}
	if len(details.Groups) != 2 {
		t.Fatalf("groups = %d, want 2", len(details.Groups))
	}
	inGroup := details.Groups[0]
	if inGroup.Label != "输入" || inGroup.Value != "6,124,361" || len(inGroup.Children) != 3 {
		t.Fatalf("unexpected input group: %+v", inGroup)
	}
	if inGroup.Children[0] != (TurnUsageSubrow{Label: "缓存读取", Value: "5,756,300", Percent: "94%"}) ||
		inGroup.Children[1] != (TurnUsageSubrow{Label: "缓存写入", Value: "194,371", Percent: "3%"}) ||
		inGroup.Children[2] != (TurnUsageSubrow{Label: "常规输入", Value: "173,690", Percent: "3%"}) {
		t.Fatalf("unexpected input children: %+v", inGroup.Children)
	}

	outGroup := details.Groups[1]
	if outGroup.Label != "输出" || outGroup.Value != "81,924" || len(outGroup.Children) != 2 {
		t.Fatalf("unexpected output group: %+v", outGroup)
	}
	if outGroup.Children[0] != (TurnUsageSubrow{Label: "思考", Value: "12,929", Percent: "16%"}) ||
		outGroup.Children[1] != (TurnUsageSubrow{Label: "正文与工具", Value: "68,995", Percent: "84%"}) {
		t.Fatalf("unexpected output children: %+v", outGroup.Children)
	}
}

func TestBuildTurnUsageDetailsOmitsEmptyAndGuardsOverflowSubsets(t *testing.T) {
	if HasTurnUsage(domain.Turn{}) {
		t.Fatal("empty turn must not report usage")
	}

	codex := domain.Turn{
		InputTokens:       i64(882383),
		OutputTokens:      i64(3932),
		CachedInputTokens: i64(847616),
		Model:             "gpt-5.4",
	}
	details := BuildTurnUsageDetails(codex)
	if details.Cost != "" {
		t.Fatalf("codex should omit cost, got %q", details.Cost)
	}
	if len(details.Groups[0].Children) != 2 {
		t.Fatalf("codex input children = %+v, want cache read + regular", details.Groups[0].Children)
	}
	if len(details.Groups[1].Children) != 0 {
		t.Fatalf("codex output should omit reasoning children when absent: %+v", details.Groups[1].Children)
	}

	// Guard: if cache subsets exceed reported input, never fabricate a negative regular input.
	skewed := domain.Turn{
		InputTokens:       i64(100),
		CachedInputTokens: i64(120),
	}
	skewedDetails := BuildTurnUsageDetails(skewed)
	if len(skewedDetails.Groups[0].Children) != 1 || skewedDetails.Groups[0].Children[0].Label != "缓存读取" {
		t.Fatalf("skewed input should not emit negative regular input: %+v", skewedDetails.Groups[0].Children)
	}
	if skewedDetails.Total != "" {
		t.Fatalf("partial usage without output must not fabricate total: %q", skewedDetails.Total)
	}

	msg := FormatTurnUsageDialogMessage(codex)
	if !strings.Contains(msg, "缓存读取 847,616 (96%)") || !strings.Contains(msg, "常规输入 34,767 (4%)") || strings.Contains(msg, "费用") {
		t.Fatalf("unexpected dialog message:\n%s", msg)
	}
}
