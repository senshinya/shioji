package domain

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	// MinContextWindow and MaxContextWindow bound accepted model context window
	// sizes so misreported output limits (such as max_tokens: 8192) or runaway
	// values cannot corrupt auto-compaction thresholds.
	MinContextWindow int64 = 32_000
	MaxContextWindow int64 = 2_000_000
)

// ValidContextWindow reports whether tokens falls inside the safe supported
// context window range. Zero represents automatic / runtime-default behavior.
func ValidContextWindow(tokens int64) bool {
	return tokens >= MinContextWindow && tokens <= MaxContextWindow
}

// ParseContextWindow parses a user-entered context window value (e.g.
// "200000", "1,048,576", "256K", "1M", "1.5M"). Empty input returns (0, nil)
// to represent automatic resolution.
func ParseContextWindow(raw string) (int64, error) {
	cleaned := strings.NewReplacer(",", "", "_", "", " ", "", "\t", "", "\n", "", "\r", "").Replace(strings.TrimSpace(raw))
	if cleaned == "" {
		return 0, nil
	}
	lower := strings.ToLower(cleaned)
	var mult float64 = 1
	numStr := lower
	switch {
	case strings.HasSuffix(lower, "m"):
		mult = 1_000_000
		numStr = strings.TrimSuffix(lower, "m")
	case strings.HasSuffix(lower, "k"):
		mult = 1_000
		numStr = strings.TrimSuffix(lower, "k")
	}
	if numStr == "" {
		return 0, errors.New("请输入有效的上下文窗口数值，例如 200000 或 1M")
	}
	var tokens int64
	if mult == 1 {
		v, err := strconv.ParseInt(numStr, 10, 64)
		if err != nil {
			return 0, errors.New("请输入有效的上下文窗口数值，例如 200000 或 1M")
		}
		tokens = v
	} else {
		f, err := strconv.ParseFloat(numStr, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
			return 0, errors.New("请输入有效的上下文窗口数值，例如 200000 或 1M")
		}
		scaled := f * mult
		if scaled > float64(MaxContextWindow)*2 {
			return 0, errors.New("上下文窗口需在 32,000 至 2,000,000 之间")
		}
		tokens = int64(math.Round(scaled))
	}
	if !ValidContextWindow(tokens) {
		return 0, errors.New("上下文窗口需在 32,000 至 2,000,000 之间")
	}
	return tokens, nil
}

// FormatContextWindow returns a compact human-readable token window label
// (e.g. "128K", "200K", "1M", "1.05M") or "" when undeclared.
func FormatContextWindow(tokens int64) string {
	if !ValidContextWindow(tokens) {
		return ""
	}
	if tokens >= 1_000_000 {
		if tokens%1_000_000 == 0 {
			return fmt.Sprintf("%dM", tokens/1_000_000)
		}
		s := strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", float64(tokens)/1_000_000), "0"), ".")
		return s + "M"
	}
	if tokens%1_000 == 0 {
		return fmt.Sprintf("%dK", tokens/1_000)
	}
	return strconv.FormatInt(tokens, 10)
}

// EffectiveContextWindow looks up the validated context window for modelID in
// models. When modelID is empty, it falls back to the default model.
func EffectiveContextWindow(models []Model, modelID string) int64 {
	if modelID != "" {
		for _, m := range models {
			if m.ID == modelID {
				if ValidContextWindow(m.ContextWindow) {
					return m.ContextWindow
				}
				return 0
			}
		}
		return 0
	}
	for _, m := range models {
		if m.Default {
			if ValidContextWindow(m.ContextWindow) {
				return m.ContextWindow
			}
			return 0
		}
	}
	if len(models) == 1 && ValidContextWindow(models[0].ContextWindow) {
		return models[0].ContextWindow
	}
	return 0
}
