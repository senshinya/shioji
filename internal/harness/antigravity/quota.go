package antigravity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/managedexec"
	"shioji/internal/systemexec"
)

// usage reads HOME/.gemini even if the ACP session has a custom GEMINI_HOME.
// Never expose the terminal login or let a quota probe refresh the live token.
func (a Adapter) Quota(ctx context.Context, _ *managedexec.Scope) (domain.QuotaSnapshot, error) {
	var empty domain.QuotaSnapshot
	env, _ := a.environment(ctx)
	if ctx.Err() != nil {
		return empty, &harness.QuotaError{Message: "Antigravity 额度查询超时"}
	}
	path, err := a.executable(env)
	if err != nil {
		return empty, &harness.QuotaError{Message: err.Error()}
	}
	dir, err := os.MkdirTemp("", "shioji-agy-usage-")
	if err != nil {
		return empty, &harness.QuotaError{Message: "无法创建额度查询临时目录"}
	}
	defer os.RemoveAll(dir)
	var name string
	var token []byte
	if a.profileID != "" {
		name, token, err = readLogin(a.profileDirectory, env)
		if err != nil {
			return empty, &harness.QuotaError{Message: "请登录此 Profile 的 Google 账号", AuthUnavailable: true}
		}
		home := filepath.Join(dir, ".gemini")
		if err := writeLogin(home, name, token); err != nil {
			return empty, &harness.QuotaError{Message: "无法准备独立的额度查询环境"}
		}
		env = systemexec.MergeEnvironment([]string{"HOME=" + dir, "USERPROFILE=" + dir, "GEMINI_HOME=" + home}, env)
	}
	snap, err := queryUsage(ctx, path, dir, env, "usage", "--json")
	if a.profileID == "" {
		var qe *harness.QuotaError
		if errors.As(err, &qe) && qe.Unsupported {
			return queryUsage(ctx, path, dir, env, "--print", "/usage", "--output-format", "json")
		}
		return snap, err
	}
	after, current, readErr := readLogin(a.profileDirectory, env)
	if readErr != nil || after != name || !bytes.Equal(current, token) {
		return empty, &harness.QuotaError{Message: "额度查询期间登录状态已变更，请重试"}
	}
	if err != nil {
		return empty, err
	}
	snap.HarnessID = a.profileID
	return snap, nil
}

func queryUsage(ctx context.Context, path, dir string, env []string, args ...string) (domain.QuotaSnapshot, error) {
	cmd := exec.Command(path, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return domain.QuotaSnapshot{}, &harness.QuotaError{Message: "无法启动 agy 额度探针：" + err.Error()}
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var waitErr error
	select {
	case waitErr = <-done:
	case <-ctx.Done():
		// Terminate the entire process group to prevent orphan agy child processes.
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
		return domain.QuotaSnapshot{}, &harness.QuotaError{Message: "Antigravity 额度查询超时"}
	}
	if waitErr != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = strings.TrimSpace(stdout.String())
		}
		return domain.QuotaSnapshot{}, classifyAntigravityQuotaError(detail)
	}
	return parseAntigravityUsageJSON(stdout.Bytes(), time.Now().UTC())
}

func classifyAntigravityQuotaError(detail string) *harness.QuotaError {
	detail = strings.TrimSpace(detail)
	lower := strings.ToLower(detail)
	if isAntigravityServiceDisabledError(lower) {
		return &harness.QuotaError{
			Message:         "Antigravity 服务在当前账号上已被停用（可能涉及服务条款限制），已暂停自动刷新",
			AuthUnavailable: true,
		}
	}
	if strings.Contains(lower, "unknown subcommand") || strings.Contains(lower, "unknown command") || strings.Contains(lower, "unknown flag") {
		return &harness.QuotaError{Message: "当前 agy 不支持独立额度查询，请升级", Unsupported: true}
	}
	if strings.Contains(lower, "sign in") || strings.Contains(lower, "login") || strings.Contains(lower, "auth") || strings.Contains(lower, "unauthorized") || strings.Contains(lower, "credential") {
		return &harness.QuotaError{Message: "Antigravity 尚未登录或授权已失效", AuthUnavailable: true}
	}
	// Native diagnostics can contain credentials, file paths or account information.
	return &harness.QuotaError{Message: "Antigravity 额度查询失败"}
}

func isAntigravityServiceDisabledError(lower string) bool {
	return strings.Contains(lower, "terms of service") ||
		strings.Contains(lower, "disabled in this account") ||
		strings.Contains(lower, "service has been disabled") ||
		strings.Contains(lower, "account suspended") ||
		strings.Contains(lower, "account has been suspended")
}

type agyUsageOutput struct {
	Status  string `json:"status"`
	Error   string `json:"error"`
	Command *struct {
		Name string `json:"name"`
		Data *struct {
			Groups []struct {
				ID      string `json:"id"`
				Name    string `json:"name"`
				Buckets []struct {
					ID                string   `json:"id"`
					Window            string   `json:"window"`
					Label             string   `json:"label"`
					RemainingFraction *float64 `json:"remaining_fraction"`
					RemainingPercent  *float64 `json:"remaining_percent"`
					UsedFraction      *float64 `json:"used_fraction"`
					UsedPercent       *float64 `json:"used_percent"`
					ResetTime         string   `json:"reset_time"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

func parseAntigravityUsageJSON(raw []byte, now time.Time) (domain.QuotaSnapshot, error) {
	trimmed := bytes.TrimSpace(raw)
	// Some CLI builds print log lines before the JSON object; extract the JSON payload safely.
	if idx := bytes.IndexByte(trimmed, '{'); idx > 0 {
		trimmed = trimmed[idx:]
	}
	var out agyUsageOutput
	if err := json.Unmarshal(trimmed, &out); err != nil {
		return domain.QuotaSnapshot{}, &harness.QuotaError{Message: "Antigravity 额度数据解析失败"}
	}
	if out.Status != "" && !strings.EqualFold(out.Status, "SUCCESS") {
		msg := strings.TrimSpace(out.Error)
		if msg != "" {
			return domain.QuotaSnapshot{}, classifyAntigravityQuotaError(msg)
		}
		return domain.QuotaSnapshot{}, &harness.QuotaError{Message: "Antigravity 额度查询失败"}
	}
	if out.Command == nil || out.Command.Data == nil || out.Command.Name != "" && strings.TrimPrefix(out.Command.Name, "/") != "usage" {
		return domain.QuotaSnapshot{}, &harness.QuotaError{Message: "Antigravity 未返回额度数据"}
	}
	snap := domain.QuotaSnapshot{
		HarnessID: domain.QuotaKindAntigravity,
		Kind:      domain.QuotaKindAntigravity,
		Source:    domain.QuotaSourcePoll,
		FetchedAt: now,
	}
	for _, g := range out.Command.Data.Groups {
		var windows []domain.QuotaWindow
		for _, b := range g.Buckets {
			label := strings.TrimSpace(b.Window)
			if label == "" {
				label = strings.TrimSpace(b.Label)
			}
			w := domain.QuotaWindow{
				ID:    strings.TrimSpace(b.ID),
				Label: label,
			}
			switch {
			case b.RemainingFraction != nil && validFloat(*b.RemainingFraction):
				rem := clampPct(*b.RemainingFraction * 100)
				used := clampPct(100 - rem)
				w.RemainingPercent = &rem
				w.UsedPercent = &used
			case b.RemainingPercent != nil && validFloat(*b.RemainingPercent):
				rem := clampPct(*b.RemainingPercent)
				used := clampPct(100 - rem)
				w.RemainingPercent = &rem
				w.UsedPercent = &used
			case b.UsedFraction != nil && validFloat(*b.UsedFraction):
				used := clampPct(*b.UsedFraction * 100)
				rem := clampPct(100 - used)
				w.UsedPercent = &used
				w.RemainingPercent = &rem
			case b.UsedPercent != nil && validFloat(*b.UsedPercent):
				used := clampPct(*b.UsedPercent)
				rem := clampPct(100 - used)
				w.UsedPercent = &used
				w.RemainingPercent = &rem
			}
			if rt := strings.TrimSpace(b.ResetTime); rt != "" {
				if parsed, err := time.Parse(time.RFC3339, rt); err == nil && parsed.After(time.Unix(0, 0)) {
					utc := parsed.UTC()
					w.ResetAt = &utc
				}
			}
			if w.RemainingPercent != nil {
				windows = append(windows, w)
			}
		}
		if len(windows) > 0 {
			snap.Groups = append(snap.Groups, domain.QuotaWindowGroup{
				ID:      strings.TrimSpace(g.ID),
				Name:    strings.TrimSpace(g.Name),
				Windows: windows,
			})
		}
	}
	if len(snap.Groups) == 0 {
		return snap, errors.New("Antigravity 未返回任何模型分组额度")
	}
	return snap, nil
}

func validFloat(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}
