package claudecode

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/harness/managedagent"
	"shioji/internal/managedexec"
)

type claudeRateLimitPayload struct {
	Status        string   `json:"status,omitempty"`
	RateLimitType string   `json:"rateLimitType,omitempty"`
	Utilization   *float64 `json:"utilization,omitempty"`
	ResetsAt      int64    `json:"resetsAt,omitempty"`
}

type claudeUsageWindow struct {
	Utilization *float64        `json:"utilization"`
	ResetsAt    json.RawMessage `json:"resets_at"`
}

type claudeModelScopedLimit struct {
	ID              string          `json:"id"`
	Model           string          `json:"model"`
	DisplayName     string          `json:"display_name"`
	Utilization     *float64        `json:"utilization"`
	ResetsAt        json.RawMessage `json:"resets_at"`
	OverageIncluded bool            `json:"overage_included"`
}

type claudeMoneyAmount struct {
	AmountMinor int64  `json:"amount_minor"`
	Currency    string `json:"currency"`
	Exponent    int    `json:"exponent"`
}

type claudeUsageSpend struct {
	Enabled  bool               `json:"enabled"`
	Used     *claudeMoneyAmount `json:"used"`
	Limit    *claudeMoneyAmount `json:"limit"`
	ResetsAt json.RawMessage    `json:"resets_at"`
}

type claudeUsageExtraUsage struct {
	IsEnabled    bool            `json:"is_enabled"`
	UsedCredits  *float64        `json:"used_credits"`
	MonthlyLimit *float64        `json:"monthly_limit"`
	Utilization  *float64        `json:"utilization"`
	Currency     string          `json:"currency"`
	ResetsAt     json.RawMessage `json:"resets_at"`
}

type claudeUsageResponse struct {
	RateLimitsAvailable bool `json:"rate_limits_available"`
	RateLimits          *struct {
		FiveHour    *claudeUsageWindow       `json:"five_hour"`
		SevenDay    *claudeUsageWindow       `json:"seven_day"`
		ModelScoped []claudeModelScopedLimit `json:"model_scoped"`
		Spend       *claudeUsageSpend        `json:"spend"`
		ExtraUsage  *claudeUsageExtraUsage   `json:"extra_usage"`
	} `json:"rate_limits"`
}

func convertClaudeUsageResponse(harnessID string, raw json.RawMessage, planType, source string, now time.Time) (domain.QuotaSnapshot, string, error) {
	if len(raw) == 0 {
		return domain.QuotaSnapshot{}, "", &harness.QuotaError{Message: "当前账号不支持订阅额度查询", Unsupported: true}
	}
	var resp claudeUsageResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return domain.QuotaSnapshot{}, "", &harness.QuotaError{Message: "无法解析 Claude Code 订阅额度响应"}
	}
	if !resp.RateLimitsAvailable || resp.RateLimits == nil {
		return domain.QuotaSnapshot{}, "", &harness.QuotaError{Message: "当前账号不支持订阅额度查询", Unsupported: true}
	}

	snap := domain.QuotaSnapshot{
		HarnessID: harnessID,
		Kind:      domain.QuotaKindClaude,
		Source:    source,
		FetchedAt: now.UTC(),
		PlanType:  strings.TrimSpace(planType),
	}

	rl := resp.RateLimits
	if rl.FiveHour != nil && rl.FiveHour.Utilization != nil {
		pct := clampQuotaPercent(*rl.FiveHour.Utilization)
		mins := int64(300)
		snap.Windows = append(snap.Windows, domain.QuotaWindow{
			ID:            "five_hour",
			Label:         "5h",
			WindowMinutes: &mins,
			UsedPercent:   &pct,
			ResetAt:       parseClaudeResetAt(rl.FiveHour.ResetsAt),
		})
	}
	if rl.SevenDay != nil && rl.SevenDay.Utilization != nil {
		pct := clampQuotaPercent(*rl.SevenDay.Utilization)
		mins := int64(10080)
		snap.Windows = append(snap.Windows, domain.QuotaWindow{
			ID:            "seven_day",
			Label:         "7d",
			WindowMinutes: &mins,
			UsedPercent:   &pct,
			ResetAt:       parseClaudeResetAt(rl.SevenDay.ResetsAt),
		})
	}

	var firstScoped, overageScoped string
	for _, entry := range rl.ModelScoped {
		if entry.Utilization == nil {
			continue
		}
		name := strings.TrimSpace(entry.DisplayName)
		if name == "" {
			name = strings.TrimSpace(entry.Model)
		}
		if name == "" {
			name = strings.TrimSpace(entry.ID)
		}
		if name == "" {
			continue
		}
		if firstScoped == "" {
			firstScoped = name
		}
		if entry.OverageIncluded && overageScoped == "" {
			overageScoped = name
		}
		token := sanitizeQuotaToken(name)
		groupID := "seven_day_" + token
		pct := clampQuotaPercent(*entry.Utilization)
		mins := int64(10080)
		snap.Groups = append(snap.Groups, domain.QuotaWindowGroup{
			ID:      groupID,
			Name:    name,
			LimitID: groupID,
			Windows: []domain.QuotaWindow{{
				ID:            groupID,
				Label:         name,
				WindowMinutes: &mins,
				UsedPercent:   &pct,
				ResetAt:       parseClaudeResetAt(entry.ResetsAt),
			}},
		})
	}
	scopedName := overageScoped
	if scopedName == "" {
		scopedName = firstScoped
	}

	if rl.Spend != nil && rl.Spend.Enabled && rl.Spend.Used != nil && rl.Spend.Limit != nil &&
		rl.Spend.Limit.AmountMinor > 0 &&
		strings.EqualFold(rl.Spend.Used.Currency, rl.Spend.Limit.Currency) &&
		rl.Spend.Used.Exponent == rl.Spend.Limit.Exponent {
		usedPct := float64(rl.Spend.Used.AmountMinor) * 100 / float64(rl.Spend.Limit.AmountMinor)
		rem := int(math.Round(clampQuotaPercent(100 - usedPct)))
		snap.SpendLimit = &domain.QuotaSpendLimit{
			Used:             formatClaudeMoney(*rl.Spend.Used),
			Limit:            formatClaudeMoney(*rl.Spend.Limit),
			RemainingPercent: &rem,
			ResetAt:          parseClaudeResetAt(rl.Spend.ResetsAt),
		}
	} else if rl.ExtraUsage != nil && rl.ExtraUsage.IsEnabled {
		spend := &domain.QuotaSpendLimit{
			ResetAt: parseClaudeResetAt(rl.ExtraUsage.ResetsAt),
		}
		currency := strings.TrimSpace(rl.ExtraUsage.Currency)
		if currency == "" {
			currency = "USD"
		}
		if rl.ExtraUsage.UsedCredits != nil {
			spend.Used = formatClaudeMinorFloat(*rl.ExtraUsage.UsedCredits, currency)
		}
		if rl.ExtraUsage.MonthlyLimit != nil && *rl.ExtraUsage.MonthlyLimit > 0 {
			spend.Limit = formatClaudeMinorFloat(*rl.ExtraUsage.MonthlyLimit, currency)
		}
		if rl.ExtraUsage.Utilization != nil {
			rem := int(math.Round(clampQuotaPercent(100 - *rl.ExtraUsage.Utilization)))
			spend.RemainingPercent = &rem
		} else if rl.ExtraUsage.UsedCredits != nil && rl.ExtraUsage.MonthlyLimit != nil && *rl.ExtraUsage.MonthlyLimit > 0 {
			usedPct := (*rl.ExtraUsage.UsedCredits) * 100 / (*rl.ExtraUsage.MonthlyLimit)
			rem := int(math.Round(clampQuotaPercent(100 - usedPct)))
			spend.RemainingPercent = &rem
		}
		if spend.Used != "" || spend.Limit != "" || spend.RemainingPercent != nil {
			snap.SpendLimit = spend
		}
	}

	return snap, scopedName, nil
}

// applyClaudeRateLimitEvent merges a streamed SDK rate_limit_event (where
// utilization is reported on a 0..1 scale) into a QuotaSnapshot.
// Unnamed seven_day_overage_included events are dropped until a probe names them.
func applyClaudeRateLimitEvent(base *domain.QuotaSnapshot, payload claudeRateLimitPayload, overageIncludedName string, now time.Time) (domain.QuotaSnapshot, bool) {
	kind := strings.TrimSpace(payload.RateLimitType)
	if kind == "" || payload.Utilization == nil || math.IsNaN(*payload.Utilization) || math.IsInf(*payload.Utilization, 0) {
		return domain.QuotaSnapshot{}, false
	}
	var snap domain.QuotaSnapshot
	if base != nil {
		snap = base.Clone()
	}
	snap.Kind = domain.QuotaKindClaude
	snap.Source = domain.QuotaSourcePush
	snap.FetchedAt = now.UTC()

	pct := math.Round(clampQuotaPercent(*payload.Utilization*100)*100) / 100
	var resetAt *time.Time
	if payload.ResetsAt > 0 {
		t := time.Unix(payload.ResetsAt, 0).UTC()
		resetAt = &t
	}

	switch {
	case kind == "five_hour":
		mins := int64(300)
		upsertQuotaWindow(&snap.Windows, domain.QuotaWindow{
			ID:            "five_hour",
			Label:         "5h",
			WindowMinutes: &mins,
			UsedPercent:   &pct,
			ResetAt:       resetAt,
		})
		return snap, true
	case kind == "seven_day":
		mins := int64(10080)
		upsertQuotaWindow(&snap.Windows, domain.QuotaWindow{
			ID:            "seven_day",
			Label:         "7d",
			WindowMinutes: &mins,
			UsedPercent:   &pct,
			ResetAt:       resetAt,
		})
		return snap, true
	case kind == "seven_day_overage_included":
		name := strings.TrimSpace(overageIncludedName)
		if name == "" {
			return domain.QuotaSnapshot{}, false
		}
		upsertClaudeScopedGroup(&snap.Groups, name, pct, resetAt)
		return snap, true
	case strings.HasPrefix(kind, "seven_day_"):
		suffix := strings.TrimPrefix(kind, "seven_day_")
		if suffix == "" || suffix == "overage_included" {
			return domain.QuotaSnapshot{}, false
		}
		name := titleCaseToken(suffix)
		upsertClaudeScopedGroup(&snap.Groups, name, pct, resetAt)
		return snap, true
	default:
		return domain.QuotaSnapshot{}, false
	}
}

func upsertQuotaWindow(windows *[]domain.QuotaWindow, win domain.QuotaWindow) {
	for i := range *windows {
		if (*windows)[i].ID == win.ID {
			(*windows)[i] = win
			return
		}
	}
	if win.ID == "five_hour" && len(*windows) > 0 {
		*windows = append([]domain.QuotaWindow{win}, (*windows)...)
		return
	}
	*windows = append(*windows, win)
}

func upsertClaudeScopedGroup(groups *[]domain.QuotaWindowGroup, name string, usedPercent float64, resetAt *time.Time) {
	groupID := "seven_day_" + sanitizeQuotaToken(name)
	mins := int64(10080)
	win := domain.QuotaWindow{
		ID:            groupID,
		Label:         name,
		WindowMinutes: &mins,
		UsedPercent:   &usedPercent,
		ResetAt:       resetAt,
	}
	for i := range *groups {
		if (*groups)[i].ID == groupID || strings.EqualFold((*groups)[i].Name, name) {
			(*groups)[i].ID = groupID
			(*groups)[i].Name = name
			(*groups)[i].LimitID = groupID
			(*groups)[i].Windows = []domain.QuotaWindow{win}
			return
		}
	}
	*groups = append(*groups, domain.QuotaWindowGroup{
		ID:      groupID,
		Name:    name,
		LimitID: groupID,
		Windows: []domain.QuotaWindow{win},
	})
}

func clampQuotaPercent(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if math.IsInf(v, 1) || v > 100 {
		return 100
	}
	return v
}

func parseClaudeResetAt(raw json.RawMessage) *time.Time {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		s = strings.TrimSpace(s)
		if s == "" {
			return nil
		}
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			u := t.UTC()
			return &u
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			u := t.UTC()
			return &u
		}
		return nil
	}
	var num float64
	if json.Unmarshal(raw, &num) == nil && num > 0 {
		sec := int64(num)
		if num > 1e12 {
			sec = int64(num / 1000)
		}
		t := time.Unix(sec, 0).UTC()
		return &t
	}
	return nil
}

func sanitizeQuotaToken(name string) string {
	var b strings.Builder
	prevUnderscore := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevUnderscore = false
		} else if !prevUnderscore && b.Len() > 0 {
			b.WriteByte('_')
			prevUnderscore = true
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "model"
	}
	return out
}

func titleCaseToken(token string) string {
	words := strings.FieldsFunc(strings.TrimSpace(token), func(r rune) bool {
		return r == '_' || r == '-' || r == ' '
	})
	for i, w := range words {
		if len(w) > 0 {
			words[i] = strings.ToUpper(w[:1]) + strings.ToLower(w[1:])
		}
	}
	return strings.Join(words, " ")
}

func formatClaudeMoney(m claudeMoneyAmount) string {
	exp := m.Exponent
	if exp < 0 {
		exp = 0
	}
	divisor := math.Pow10(exp)
	major := float64(m.AmountMinor) / divisor
	return formatCurrencyValue(major, m.Currency, exp)
}

func formatClaudeMinorFloat(minor float64, currency string) string {
	return formatCurrencyValue(minor/100, currency, 2)
}

func formatCurrencyValue(major float64, currency string, decimals int) string {
	cur := strings.ToUpper(strings.TrimSpace(currency))
	format := fmt.Sprintf("%%.%df", decimals)
	val := fmt.Sprintf(format, major)
	switch cur {
	case "", "USD":
		return "$" + val
	case "EUR":
		return "€" + val
	case "GBP":
		return "£" + val
	default:
		return val + " " + cur
	}
}

func (a Adapter) Quota(ctx context.Context, _ *managedexec.Scope) (domain.QuotaSnapshot, error) {
	if !a.subscription {
		return domain.QuotaSnapshot{}, &harness.QuotaError{
			Message:     "自定义 Anthropic API Profile 不支持订阅额度查询",
			Unsupported: true,
		}
	}
	bin, env, err := a.executable(ctx)
	if err != nil {
		return domain.QuotaSnapshot{}, &harness.QuotaError{Message: "尚未安装兼容的 Claude Code 运行环境"}
	}
	node, sdk := managedagent.ClaudeNode.Find(a.State), managedagent.ClaudeSDK.Find(a.State)
	if node == "" || sdk == "" {
		return domain.QuotaSnapshot{}, &harness.QuotaError{Message: "需要在所属设备上安装 Claude Agent SDK"}
	}
	probeEnv := buildSubscriptionEnv(env, a.claudeConfigDir(), true)
	cliStatus, cliKnown, cliErr := probeCLIAuthStatus(ctx, bin, probeEnv)
	if cliErr != nil {
		return domain.QuotaSnapshot{}, cliErr
	}
	var cliPtr *cliAuthStatus
	if cliKnown {
		cliPtr = &cliStatus
		account, auth := resolveSubscriptionAccount(cliPtr, nil)
		if !auth {
			return domain.QuotaSnapshot{}, &harness.QuotaError{
				AuthUnavailable: true,
				Message:         "尚未登录 Claude Code 订阅账号",
			}
		}
		if account != nil && account.Mode == "api" {
			return domain.QuotaSnapshot{}, &harness.QuotaError{
				Unsupported: true,
				Message:     "当前账号不支持订阅额度查询",
			}
		}
	}
	sdkCaps := probeAccountSDKCapabilities(ctx, node, sdk, bin, probeEnv, true)
	account, auth := resolveSubscriptionAccount(cliPtr, sdkCaps.Account)
	if !auth {
		return domain.QuotaSnapshot{}, &harness.QuotaError{
			AuthUnavailable: true,
			Message:         "尚未登录 Claude Code 订阅账号",
		}
	}
	if account != nil && account.Mode == "api" {
		return domain.QuotaSnapshot{}, &harness.QuotaError{
			Unsupported: true,
			Message:     "当前账号不支持订阅额度查询",
		}
	}
	if len(sdkCaps.Usage) == 0 {
		return domain.QuotaSnapshot{}, &harness.QuotaError{Message: "无法获取 Claude Code 订阅额度"}
	}
	plan := ""
	if account != nil {
		plan = account.Subscription
	}
	snap, _, err := convertClaudeUsageResponse(a.harnessID(), sdkCaps.Usage, plan, domain.QuotaSourcePoll, time.Now().UTC())
	return snap, err
}

func (r *runtime) seedInitialQuota() {
	if !r.subscription || len(r.sdkCaps.Usage) == 0 {
		return
	}
	if r.ready.Account != nil && r.ready.Account.Mode == "api" {
		return
	}
	plan := ""
	if r.ready.Account != nil {
		plan = r.ready.Account.Subscription
	}
	snap, scopedName, err := convertClaudeUsageResponse(r.ready.HarnessID, r.sdkCaps.Usage, plan, domain.QuotaSourcePoll, time.Now().UTC())
	if err == nil {
		r.lastQuota = &snap
		if scopedName != "" {
			r.overageIncludedName = scopedName
		}
	}
}

func (r *runtime) ReadQuota(ctx context.Context) (domain.QuotaSnapshot, error) {
	if !r.subscription || (r.ready.Account != nil && r.ready.Account.Mode == "api") {
		return domain.QuotaSnapshot{}, &harness.QuotaError{
			Unsupported: true,
			Message:     "当前账号不支持订阅额度查询",
		}
	}
	plan := ""
	if r.ready.Account != nil {
		plan = r.ready.Account.Subscription
	}
	// If an active SDK session bridge is running, reuse it via get_usage control request.
	r.mu.Lock()
	active := r.process != nil && !r.Stopped() && !r.closing
	var reqID string
	var ch chan json.RawMessage
	if active {
		reqID = domain.NewID()
		ch = make(chan json.RawMessage, 1)
		if r.usageReplies == nil {
			r.usageReplies = make(map[string]chan json.RawMessage)
		}
		r.usageReplies[reqID] = ch
	}
	r.mu.Unlock()

	if active {
		defer func() {
			r.mu.Lock()
			delete(r.usageReplies, reqID)
			r.mu.Unlock()
		}()
		if err := r.send(map[string]any{"type": "get_usage", "request_id": reqID}); err == nil {
			timer := time.NewTimer(15 * time.Second)
			defer timer.Stop()
			select {
			case raw := <-ch:
				if len(raw) > 0 && string(raw) != "null" {
					snap, scopedName, err := convertClaudeUsageResponse(r.ready.HarnessID, raw, plan, domain.QuotaSourcePoll, time.Now().UTC())
					if err == nil {
						r.mu.Lock()
						cloned := snap.Clone()
						r.lastQuota = &cloned
						if scopedName != "" {
							r.overageIncludedName = scopedName
						}
						r.mu.Unlock()
					}
					return snap, err
				}
			case <-r.done:
			case <-timer.C:
			case <-ctx.Done():
				return domain.QuotaSnapshot{}, ctx.Err()
			}
		}
	}

	probeEnv := buildSubscriptionEnv(r.env, r.configDir, true)
	sdkCaps := probeAccountSDKCapabilities(ctx, r.node, r.sdk, r.binary, probeEnv, true)
	if len(sdkCaps.Usage) == 0 {
		return domain.QuotaSnapshot{}, &harness.QuotaError{Message: "无法获取 Claude Code 订阅额度"}
	}
	snap, scopedName, err := convertClaudeUsageResponse(r.ready.HarnessID, sdkCaps.Usage, plan, domain.QuotaSourcePoll, time.Now().UTC())
	if err == nil {
		r.mu.Lock()
		cloned := snap.Clone()
		r.lastQuota = &cloned
		if scopedName != "" {
			r.overageIncludedName = scopedName
		}
		r.mu.Unlock()
	}
	return snap, err
}

var _ harness.QuotaProvider = Adapter{}
var _ harness.QuotaRuntime = (*runtime)(nil)
