package claudecode

import (
	"context"
	_ "embed"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness/modelapi"
)

//go:embed model-sdk.mjs
var modelSDK string

const (
	permissionReadOnly    = "read-only"
	permissionDefault     = "default"
	permissionAutoApprove = "auto-approve"
	permissionYOLO        = "yolo"

	capabilitiesCacheFile    = "capabilities.json"
	capabilitiesCacheVersion = 4
	accountProbeTTL          = 5 * time.Minute
)

var allowedEffortLevels = []string{"low", "medium", "high", "xhigh", "max"}

type nativeModel struct {
	Value, DisplayName, ResolvedModel string
	SupportsFastMode, SupportsEffort  bool
	SupportedEffortLevels             []string
}

type sdkPermissionCapabilities struct {
	ReadOnly          bool `json:"readOnly"`
	Default           bool `json:"default"`
	AutoApprove       bool `json:"autoApprove"`
	AcceptEdits       bool `json:"acceptEdits"`
	YOLO              bool `json:"yolo"`
	BypassPermissions bool `json:"bypassPermissions"`
	BypassRestricted  bool `json:"bypassRestricted"`
}

type sdkCapabilities struct {
	Probed      bool                      `json:"probed"`
	Account     *sdkAccountInfo           `json:"account,omitempty"`
	Models      []nativeModel             `json:"models,omitempty"`
	Permissions sdkPermissionCapabilities `json:"permissions"`
	Usage       json.RawMessage           `json:"usage,omitempty"`
}

type cachedCapabilities struct {
	Schema         int                            `json:"schema"`
	AccountKey     string                         `json:"accountKey,omitempty"`
	Endpoint       string                         `json:"endpoint"`
	Model          string                         `json:"model"`
	RuntimeVersion string                         `json:"runtimeVersion"`
	API            modelapi.AnthropicCapabilities `json:"api"`
	SDK            sdkCapabilities                `json:"sdk"`
	ProbedAt       time.Time                      `json:"probedAt"`
}

func normalizePermission(value string) string {
	if value == "" {
		return permissionDefault
	}
	return value
}

func permissionChoices(caps sdkPermissionCapabilities) ([]string, []domain.OptionChoice) {
	var permissions []string
	var choices []domain.OptionChoice
	if caps.ReadOnly {
		permissions = append(permissions, permissionReadOnly)
		choices = append(choices, domain.OptionChoice{ID: permissionReadOnly, Name: "只读", Description: "仅查看"})
	}
	permissions = append(permissions, permissionDefault)
	choices = append(choices, domain.OptionChoice{ID: permissionDefault, Name: "默认权限", Description: "按需请求批准"})
	if caps.AutoApprove {
		permissions = append(permissions, permissionAutoApprove)
		choices = append(choices, domain.OptionChoice{ID: permissionAutoApprove, Name: "自动批准", Description: "沙盒内自动批准"})
	}
	if caps.YOLO && caps.BypassPermissions {
		permissions = append(permissions, permissionYOLO)
		choices = append(choices, domain.OptionChoice{ID: permissionYOLO, Name: "YOLO", Description: "不限制沙盒或批准"})
	}
	return permissions, choices
}

func officialEndpoint(value string) bool {
	endpoint, err := url.Parse(value)
	return err == nil && endpoint.Scheme == "https" && strings.EqualFold(endpoint.Hostname(), "api.anthropic.com") &&
		(endpoint.Port() == "" || endpoint.Port() == "443") &&
		(endpoint.Path == "" || endpoint.Path == "/" || endpoint.Path == "/v1") &&
		endpoint.User == nil && endpoint.RawQuery == "" && endpoint.Fragment == ""
}

func mergeModelOptions(model domain.Model, options []nativeModel) domain.Model {
	at := slices.IndexFunc(options, func(native nativeModel) bool { return model.ID == native.Value })
	if at < 0 {
		at = slices.IndexFunc(options, func(native nativeModel) bool { return model.ID == native.ResolvedModel })
	}
	if at < 0 {
		return model
	}
	native := options[at]
	if native.SupportsEffort {
		model = model.WithEfforts(claudeEffortLevels(native.SupportedEffortLevels))
	}
	model.Fast = native.SupportsFastMode
	return model
}

func claudeEffortLevels(levels []string) []string {
	return slices.DeleteFunc(modelapi.NormalizeEfforts(levels), func(level string) bool {
		return !slices.Contains(allowedEffortLevels, level)
	})
}

func subscriptionModels(nativeModels []nativeModel) []domain.Model {
	if len(nativeModels) == 0 {
		return nil
	}
	out := make([]domain.Model, 0, len(nativeModels))
	seen := make(map[string]struct{}, len(nativeModels))
	for _, nm := range nativeModels {
		id := strings.TrimSpace(nm.Value)
		if id == "" {
			id = strings.TrimSpace(nm.ResolvedModel)
		}
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		name := strings.TrimSpace(nm.DisplayName)
		if name == "" {
			name = id
		}
		m := domain.Model{ID: id, Name: name, Fast: nm.SupportsFastMode}
		if nm.SupportsEffort {
			m = m.WithEfforts(claudeEffortLevels(nm.SupportedEffortLevels))
		}
		out = append(out, m)
	}
	return out
}

func probeSDKCapabilities(ctx context.Context, node, sdk, binary, model string) sdkCapabilities {
	if node == "" || sdk == "" {
		return sdkCapabilities{}
	}
	dir, err := os.MkdirTemp("", "shioji-claude-models-")
	if err != nil {
		return sdkCapabilities{}
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	strictMcp := "1"
	if hasManagedMCPConfig() {
		strictMcp = "0"
	}
	cmd := exec.CommandContext(ctx, node, "--input-type=module", "--eval", modelSDK, "--", binary, sdk, model, "api", strictMcp)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "CLAUDE_CONFIG_DIR=" + filepath.Join(dir, "profile"),
		"ANTHROPIC_BASE_URL=http://127.0.0.1:1", "ANTHROPIC_API_KEY=shioji-model-catalog",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	out, err := cmd.Output()
	if err != nil {
		return sdkCapabilities{}
	}
	var probed sdkCapabilities
	if json.Unmarshal(out, &probed) == nil && probed.Probed {
		return probed
	}
	var legacy []nativeModel
	if json.Unmarshal(out, &legacy) == nil {
		return sdkCapabilities{Models: legacy}
	}
	return sdkCapabilities{}
}

func probeAccountSDKCapabilities(ctx context.Context, node, sdk, binary string, env []string, usageOnly bool) sdkCapabilities {
	mode := "account"
	if usageOnly {
		mode = "usageOnly"
	}
	return probeAccountSDK(ctx, node, sdk, binary, env, mode)
}
func probeAccountSDK(ctx context.Context, node, sdk, binary string, env []string, mode string) sdkCapabilities {
	if node == "" || sdk == "" || binary == "" {
		return sdkCapabilities{}
	}
	dir, err := os.MkdirTemp("", "shioji-claude-account-")
	if err != nil {
		return sdkCapabilities{}
	}
	defer os.RemoveAll(dir)
	timeout := 25 * time.Second
	if mode != "account" {
		timeout = 20 * time.Second
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	strictMcp := "1"
	if hasManagedMCPConfig() {
		strictMcp = "0"
	}
	cmd := exec.CommandContext(probeCtx, node, "--input-type=module", "--eval", modelSDK, "--", binary, sdk, "", mode, strictMcp)
	cmd.Dir = dir
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
	out, err := cmd.Output()
	if err != nil {
		return sdkCapabilities{}
	}
	var probed sdkCapabilities
	if json.Unmarshal(out, &probed) == nil && probed.Probed {
		return probed
	}
	return sdkCapabilities{}
}

func loadCapabilitiesCache(home, endpoint, model string) (cachedCapabilities, bool) {
	return loadAccountCapabilitiesCache(home, "", endpoint, model)
}

func loadAccountCapabilitiesCache(home, accountKey, endpoint, model string) (cachedCapabilities, bool) {
	var cache cachedCapabilities
	if home == "" {
		return cache, false
	}
	p := filepath.Join(home, capabilitiesCacheFile)
	stat, err := os.Lstat(p)
	if err != nil || !stat.Mode().IsRegular() || stat.Mode().Perm()&0077 != 0 || stat.Size() > 128<<10 {
		return cache, false
	}
	raw, err := os.ReadFile(p)
	if err != nil || json.Unmarshal(raw, &cache) != nil {
		return cache, false
	}
	if cache.Schema != capabilitiesCacheVersion || cache.AccountKey != accountKey || cache.Endpoint != endpoint || cache.Model != model {
		return cachedCapabilities{}, false
	}
	return cache, true
}

func saveCapabilitiesCache(home string, cache cachedCapabilities) {
	if home == "" {
		return
	}
	cache.Schema = capabilitiesCacheVersion
	cache.ProbedAt = time.Now().UTC()
	if raw, err := json.Marshal(cache); err == nil {
		_ = savePrivate(filepath.Join(home, capabilitiesCacheFile), raw)
	}
}
