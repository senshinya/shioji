package conversationui

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"shioji/internal/domain"
)

// TurnUsageSubrow is a subset breakdown row belonging to an input or output total.
type TurnUsageSubrow struct {
	Label   string
	Value   string
	Percent string
}

// TurnUsageGroup is a top-level token group (input or output) with optional nested subsets.
type TurnUsageGroup struct {
	Label    string
	Value    string
	Children []TurnUsageSubrow
}

// TurnUsageDetails is the Layer-2 tree breakdown derived from a Turn's reported metrics.
type TurnUsageDetails struct {
	Cost   string
	Groups []TurnUsageGroup
	Total  string
	Model  string
}

// CompactTokenCount formats a token counter for Layer-1 inline footers (e.g. 6.1M, 81.9k, 320, —).
func CompactTokenCount(value *int64) string {
	if value == nil {
		return "—"
	}
	v := *value
	if v >= 999_950 {
		return fmt.Sprintf("%.1fM", float64(v)/1_000_000)
	}
	if v > 1000 {
		return fmt.Sprintf("%.1fk", float64(v)/1_000)
	}
	return strconv.FormatInt(v, 10)
}

// ExactTokenCount formats a token counter with thousands separators for Layer-2 detail cards.
func ExactTokenCount(value *int64) string {
	if value == nil {
		return "—"
	}
	return FormatIntegerWithCommas(*value)
}

// FormatIntegerWithCommas formats an integer with ASCII thousands separators.
func FormatIntegerWithCommas(v int64) string {
	neg := v < 0
	if neg {
		v = -v
	}
	s := strconv.FormatInt(v, 10)
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	for i, ch := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(ch)
	}
	return b.String()
}

// FormatCompactCostUSD formats USD cost compactly for Layer-1 inline summaries,
// preserving 4 decimal places for sub-cent turns so they never round to $0.00.
func FormatCompactCostUSD(cost float64) string {
	if cost >= 0.01 {
		return fmt.Sprintf("$%.2f", cost)
	}
	return fmt.Sprintf("$%.4f", cost)
}

// FormatExactCostUSD formats USD cost to 4 decimal places for Layer-2 detail cards.
func FormatExactCostUSD(cost float64) string {
	return fmt.Sprintf("$%.4f", cost)
}

// HasTurnUsage reports whether a turn carries any confirmed usage or cost metric worth disclosing.
func HasTurnUsage(turn domain.Turn) bool {
	return turn.InputTokens != nil ||
		turn.OutputTokens != nil ||
		turn.CachedInputTokens != nil ||
		turn.ReasoningOutputTokens != nil ||
		turn.CacheWriteTokens != nil ||
		(turn.CostUSD != nil && *turn.CostUSD > 0)
}

// TurnUsageSummary formats the compact Layer-1 inline summary shown in the desktop reply footer.
func TurnUsageSummary(turn domain.Turn) string {
	summary := fmt.Sprintf("输入 %s · 输出 %s", CompactTokenCount(turn.InputTokens), CompactTokenCount(turn.OutputTokens))
	if turn.CostUSD != nil && *turn.CostUSD > 0 {
		summary += " · " + FormatCompactCostUSD(*turn.CostUSD)
	}
	return summary
}

// BuildTurnUsageDetails builds the Layer-2 grouped tree breakdown for a turn.
// Following Shioji's Codex-normalized domain convention, cached reads and cache
// writes are subsets of InputTokens, and reasoning is a subset of OutputTokens.
func BuildTurnUsageDetails(turn domain.Turn) TurnUsageDetails {
	var out TurnUsageDetails
	if turn.CostUSD != nil && *turn.CostUSD > 0 {
		out.Cost = FormatExactCostUSD(*turn.CostUSD)
	}

	inputGroup := TurnUsageGroup{
		Label: "输入",
		Value: ExactTokenCount(turn.InputTokens),
	}
	hasCacheRead := turn.CachedInputTokens != nil && *turn.CachedInputTokens > 0
	hasCacheWrite := turn.CacheWriteTokens != nil && *turn.CacheWriteTokens > 0
	if hasCacheRead || hasCacheWrite {
		var totalInput int64
		if turn.InputTokens != nil {
			totalInput = *turn.InputTokens
		}
		var cacheRead, cacheWrite int64
		if hasCacheRead {
			cacheRead = *turn.CachedInputTokens
			inputGroup.Children = append(inputGroup.Children, TurnUsageSubrow{
				Label:   "缓存读取",
				Value:   FormatIntegerWithCommas(cacheRead),
				Percent: usagePercent(cacheRead, totalInput),
			})
		}
		if hasCacheWrite {
			cacheWrite = *turn.CacheWriteTokens
			inputGroup.Children = append(inputGroup.Children, TurnUsageSubrow{
				Label:   "缓存写入",
				Value:   FormatIntegerWithCommas(cacheWrite),
				Percent: usagePercent(cacheWrite, totalInput),
			})
		}
		if turn.InputTokens != nil {
			if regular := totalInput - cacheRead - cacheWrite; regular > 0 {
				inputGroup.Children = append(inputGroup.Children, TurnUsageSubrow{
					Label:   "常规输入",
					Value:   FormatIntegerWithCommas(regular),
					Percent: usagePercent(regular, totalInput),
				})
			}
		}
	}

	outputGroup := TurnUsageGroup{
		Label: "输出",
		Value: ExactTokenCount(turn.OutputTokens),
	}
	if turn.ReasoningOutputTokens != nil && *turn.ReasoningOutputTokens > 0 {
		var totalOutput int64
		if turn.OutputTokens != nil {
			totalOutput = *turn.OutputTokens
		}
		reasoning := *turn.ReasoningOutputTokens
		outputGroup.Children = append(outputGroup.Children, TurnUsageSubrow{
			Label:   "思考",
			Value:   FormatIntegerWithCommas(reasoning),
			Percent: usagePercent(reasoning, totalOutput),
		})
		if turn.OutputTokens != nil {
			if direct := totalOutput - reasoning; direct > 0 {
				outputGroup.Children = append(outputGroup.Children, TurnUsageSubrow{
					Label:   "正文与工具",
					Value:   FormatIntegerWithCommas(direct),
					Percent: usagePercent(direct, totalOutput),
				})
			}
		}
	}

	out.Groups = []TurnUsageGroup{inputGroup, outputGroup}
	if turn.InputTokens != nil && turn.OutputTokens != nil {
		out.Total = "总计 " + FormatIntegerWithCommas(*turn.InputTokens+*turn.OutputTokens)
	}
	out.Model = strings.TrimSpace(turn.Model)
	if out.Model != "" {
		for _, part := range []string{turn.Effort, turn.ServiceTier} {
			if part != "" {
				out.Model += " · " + part
			}
		}
	}
	return out
}

// FormatTurnUsageDialogMessage renders TurnUsageDetails as clean hierarchical text for mobile alerts.
func FormatTurnUsageDialogMessage(turn domain.Turn) string {
	details := BuildTurnUsageDetails(turn)
	var lines []string
	for _, g := range details.Groups {
		lines = append(lines, g.Label+" "+g.Value)
		for _, sub := range g.Children {
			line := "  · " + sub.Label + " " + sub.Value
			if sub.Percent != "" {
				line += " (" + sub.Percent + ")"
			}
			lines = append(lines, line)
		}
	}
	if details.Total != "" {
		lines = append(lines, details.Total)
	}
	if details.Cost != "" {
		lines = append(lines, "费用 "+details.Cost)
	}
	if details.Model != "" {
		lines = append(lines, "模型 "+details.Model)
	}
	return strings.Join(lines, "\n")
}

func usagePercent(part, total int64) string {
	if part <= 0 || total <= 0 {
		return ""
	}
	pct := int(math.Round(float64(part) * 100 / float64(total)))
	if pct <= 0 {
		return "<1%"
	}
	if pct > 100 {
		pct = 100
	}
	return fmt.Sprintf("%d%%", pct)
}
