package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	goruntime "runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"shioji/internal/domain"
)

const cliAuthProbeTimeout = 8 * time.Second

// Aligned with Lody apps/cli/src/agent/claude-env-conflict.ts,
// packages/shared/src/subscription-quota.ts, and t3code ClaudeHome.ts.
var subscriptionScrubbedEnvKeys = map[string]struct{}{
	"CLAUDE_CONFIG_DIR":                       {},
	"ANTHROPIC_API_KEY":                       {},
	"ANTHROPIC_AUTH_TOKEN":                    {},
	"ANTHROPIC_CUSTOM_HEADERS":                {},
	"ANTHROPIC_BASE_URL":                      {},
	"ANTHROPIC_BEDROCK_BASE_URL":              {},
	"ANTHROPIC_VERTEX_BASE_URL":               {},
	"ANTHROPIC_FOUNDRY_BASE_URL":              {},
	"ANTHROPIC_FOUNDRY_RESOURCE":              {},
	"ANTHROPIC_FOUNDRY_API_KEY":               {},
	"CLAUDE_CODE_USE_BEDROCK":                 {},
	"CLAUDE_CODE_USE_VERTEX":                  {},
	"CLAUDE_CODE_USE_FOUNDRY":                 {},
	"CLAUDE_CODE_SKIP_BEDROCK_AUTH":           {},
	"CLAUDE_CODE_SKIP_VERTEX_AUTH":            {},
	"CLAUDE_CODE_SKIP_FOUNDRY_AUTH":           {},
	"AWS_BEARER_TOKEN_BEDROCK":                {},
	"ANTHROPIC_VERTEX_PROJECT_ID":             {},
	"CLOUD_ML_REGION":                         {},
	"ANTHROPIC_MODEL":                         {},
	"ANTHROPIC_DEFAULT_OPUS_MODEL":            {},
	"ANTHROPIC_DEFAULT_SONNET_MODEL":          {},
	"ANTHROPIC_DEFAULT_HAIKU_MODEL":           {},
	"ANTHROPIC_SMALL_FAST_MODEL":              {},
	"CLAUDE_CODE_SUBAGENT_MODEL":              {},
	"CLAUDE_CODE_OAUTH_TOKEN":                 {},
	"CLAUDE_CODE_OAUTH_REFRESH_TOKEN":         {},
	"CLAUDE_CODE_CUSTOM_OAUTH_URL":            {},
	"CLAUDE_CODE_OAUTH_CLIENT_ID":             {},
	"CLAUDE_CODE_SESSION_ACCESS_TOKEN":        {},
	"CLAUDE_CODE_HOST_AUTH_ENV_VAR":           {},
	"CLAUDE_CODE_HOST_CREDS_FILE":             {},
	"CLAUDE_CODE_GATEWAY_TOKEN_FILE_DESCRIPTOR": {},
	"CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR": {},
	"CLAUDE_CODE_API_KEY_FILE_DESCRIPTOR":     {},
	"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": {},
	// 12 nested host session vars from t3code ClaudeHome.ts
	"CLAUDECODE":                      {},
	"CLAUDE_CODE_SESSION_ID":          {},
	"CLAUDE_CODE_HOST_SESSION_ID":     {},
	"CLAUDE_CODE_CHILD_SESSION":       {},
	"CLAUDE_CODE_SESSION_ATTENDED":    {},
	"CLAUDE_CODE_MESSAGING_SOCKET":    {},
	"CLAUDE_CODE_MESSAGING_TOKEN":     {},
	"CLAUDE_CODE_EXECPATH":            {},
	"CLAUDE_CODE_DESKTOP_APP_VERSION": {},
	"CLAUDE_EFFORT":                   {},
	"CLAUDE_PID":                      {},
	"CLAUDE_AGENT_SDK_VERSION":        {},
	// Runtime hygiene
	"ELECTRON_RUN_AS_NODE": {},
	"FORCE_COLOR":          {},
	"DISABLE_AUTOUPDATER":  {},
	"CI":                   {},
}

// buildSubscriptionEnv strips conflicting API/gateway/nested-session variables
// while preserving real HOME (required for macOS Keychain). For isolated
// subscription profiles, configDir is set verbatim as CLAUDE_CONFIG_DIR.
func buildSubscriptionEnv(base []string, configDir string, forProbe bool) []string {
	env := slices.DeleteFunc(slices.Clone(base), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		upper := strings.ToUpper(name)
		if _, drop := subscriptionScrubbedEnvKeys[upper]; drop {
			return true
		}
		return strings.HasPrefix(upper, "NODE_")
	})
	env = append(env, "DISABLE_AUTOUPDATER=1")
	if configDir != "" {
		env = append(env, "CLAUDE_CONFIG_DIR="+configDir)
	}
	if forProbe {
		env = append(env,
			"ENABLE_CLAUDEAI_MCP_SERVERS=false",
			"CLAUDE_CODE_AUTO_CONNECT_IDE=0",
			"CLAUDE_CODE_IDE_SKIP_AUTO_INSTALL=1",
		)
	}
	return env
}

// cliAuthStatus matches `claude auth status --json` (acp-extension-claude/src/auth-status.ts).
type cliAuthStatus struct {
	LoggedIn         bool   `json:"loggedIn"`
	AuthMethod       string `json:"authMethod,omitempty"`
	APIProvider      string `json:"apiProvider,omitempty"`
	APIKeySource     string `json:"apiKeySource,omitempty"`
	Email            string `json:"email,omitempty"`
	OrgID            string `json:"orgId,omitempty"`
	OrgName          string `json:"orgName,omitempty"`
	SubscriptionType string `json:"subscriptionType,omitempty"`
	PlanTier         string `json:"planTier,omitempty"`
}

// sdkAccountInfo matches Claude Agent SDK initializationResult().account.
type sdkAccountInfo struct {
	Email            string `json:"email,omitempty"`
	Organization     string `json:"organization,omitempty"`
	SubscriptionType string `json:"subscriptionType,omitempty"`
	TokenSource      string `json:"tokenSource,omitempty"`
	APIKeySource     string `json:"apiKeySource,omitempty"`
	APIProvider      string `json:"apiProvider,omitempty"`
}

func parseCLIAuthStatus(stdout []byte) (cliAuthStatus, bool) {
	trimmed := bytes.TrimSpace(stdout)
	if len(trimmed) == 0 {
		return cliAuthStatus{}, false
	}
	// Verify loggedIn is explicitly present and boolean, matching acp-extension-claude.
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &probe); err != nil {
		return cliAuthStatus{}, false
	}
	rawLoggedIn, ok := probe["loggedIn"]
	if !ok {
		return cliAuthStatus{}, false
	}
	var b bool
	if err := json.Unmarshal(rawLoggedIn, &b); err != nil {
		return cliAuthStatus{}, false
	}
	var out cliAuthStatus
	if err := json.Unmarshal(trimmed, &out); err != nil {
		return cliAuthStatus{}, false
	}
	return out, true
}

// probeCLIAuthStatus runs `claude auth status --json`.
// Logged-out Claude Code exits with code 1 while still writing valid JSON to stdout.
// Returns (status, known, err); timeouts yield (zero, false, nil) so callers keep cached state.
func probeCLIAuthStatus(ctx context.Context, binary string, env []string) (cliAuthStatus, bool, error) {
	probeCtx, cancel := context.WithTimeout(ctx, cliAuthProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, binary, "auth", "status", "--json")
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cmd.Dir = home
	}
	cmd.Env = append(slices.Clone(env), "NO_COLOR=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	err := cmd.Run()
	if probeCtx.Err() != nil {
		if ctx.Err() != nil {
			return cliAuthStatus{}, false, ctx.Err()
		}
		return cliAuthStatus{}, false, nil
	}
	if status, ok := parseCLIAuthStatus(stdout.Bytes()); ok {
		return status, true, nil
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return cliAuthStatus{}, false, nil
		}
		return cliAuthStatus{}, false, err
	}
	return cliAuthStatus{}, false, nil
}

var externalProviderLabels = map[string]string{
	"bedrock":              "AWS Bedrock",
	"vertex":               "Google Vertex AI",
	"foundry":              "Azure AI Foundry",
	"anthropicAws":         "Anthropic on AWS",
	"anthropicGoogleCloud": "Anthropic on Google Cloud",
	"mantle":               "Mantle",
}

func hasRealAPIKeySource(source string) bool {
	s := strings.TrimSpace(source)
	return s != "" && !strings.EqualFold(s, "none")
}

func normalizeClaudePlanLabel(subscriptionType, planTier string) string {
	tier := strings.ToLower(strings.TrimSpace(planTier))
	if tier == "max_20x" {
		return "Claude Ultra"
	}
	if tier == "max_5x" {
		return "Claude Max"
	}
	norm := strings.NewReplacer(" ", "", "_", "", "-", "").Replace(strings.ToLower(strings.TrimSpace(subscriptionType)))
	switch norm {
	case "":
		return ""
	case "claudemax20xsubscription", "max20":
		return "Claude Ultra"
	case "claudemaxsubscription", "claudemax5xsubscription", "max", "maxplan", "max5":
		return "Claude Max"
	case "claudeenterprisesubscription", "enterprise":
		return "Claude Enterprise"
	case "claudeteamsubscription", "team":
		return "Claude Team"
	case "claudeprosubscription", "pro":
		return "Claude Pro"
	case "claudefreesubscription", "free":
		return "Claude Free"
	}
	words := strings.FieldsFunc(strings.TrimSpace(subscriptionType), func(r rune) bool {
		return r == ' ' || r == '_' || r == '-'
	})
	for i, w := range words {
		if len(w) > 0 {
			words[i] = strings.ToUpper(w[:1]) + strings.ToLower(w[1:])
		}
	}
	titled := strings.Join(words, " ")
	if strings.HasPrefix(strings.ToLower(titled), "claude ") || strings.EqualFold(titled, "claude") {
		return titled
	}
	return "Claude " + titled
}

// resolveSubscriptionAccount merges CLI `auth status --json` and SDK `init.account`
// following t3code ClaudeProvider.ts and acp-extension-claude auth-status.ts rules.
func resolveSubscriptionAccount(cli *cliAuthStatus, sdk *sdkAccountInfo) (*domain.RuntimeAccount, bool) {
	var apiProvider, apiKeySource, email, subType, planTier, tokenSource, authMethod string
	var cliLoggedIn bool
	if cli != nil {
		cliLoggedIn = cli.LoggedIn
		authMethod = strings.TrimSpace(cli.AuthMethod)
		apiProvider = strings.TrimSpace(cli.APIProvider)
		apiKeySource = strings.TrimSpace(cli.APIKeySource)
		email = strings.TrimSpace(cli.Email)
		subType = strings.TrimSpace(cli.SubscriptionType)
		planTier = strings.TrimSpace(cli.PlanTier)
	}
	if sdk != nil {
		if v := strings.TrimSpace(sdk.APIProvider); v != "" {
			apiProvider = v
		}
		if hasRealAPIKeySource(sdk.APIKeySource) {
			apiKeySource = strings.TrimSpace(sdk.APIKeySource)
		}
		if v := strings.TrimSpace(sdk.Email); v != "" {
			email = v
		}
		if v := strings.TrimSpace(sdk.SubscriptionType); v != "" {
			subType = v
		}
		tokenSource = strings.TrimSpace(sdk.TokenSource)
	}

	// 1. Third-party backend (Bedrock, Vertex, Foundry...) -> non-subscription API mode.
	if apiProvider != "" && apiProvider != "firstParty" {
		label := externalProviderLabels[apiProvider]
		if label == "" {
			label = apiProvider
		}
		return &domain.RuntimeAccount{
			Mode:  "api",
			State: "configured",
			Label: label,
		}, true
	}

	// 2. API key / apiKeyHelper outranks subscription login.
	if hasRealAPIKeySource(apiKeySource) {
		return &domain.RuntimeAccount{
			Mode:       "api",
			State:      "configured",
			Label:      "Anthropic API Key",
			Credential: apiKeySource,
		}, true
	}

	// 3. First-party OAuth subscription check.
	sdkExplicitlyNone := sdk != nil && strings.EqualFold(tokenSource, "none") && email == "" && subType == ""
	authenticated := false
	if sdk != nil && !sdkExplicitlyNone {
		if tokenSource != "" && !strings.EqualFold(tokenSource, "none") {
			authenticated = true
		} else if email != "" || subType != "" {
			authenticated = true
		}
	}
	if !authenticated && cli != nil && cliLoggedIn && !strings.EqualFold(authMethod, "none") && !sdkExplicitlyNone {
		authenticated = true
	}
	if !authenticated {
		return nil, false
	}

	plan := normalizeClaudePlanLabel(subType, planTier)
	return &domain.RuntimeAccount{
		Mode:         "account",
		State:        "authenticated",
		Label:        "Claude Code",
		Identity:     email,
		Subscription: plan,
	}, true
}

func hasManagedMCPConfig() bool {
	var path string
	switch goruntime.GOOS {
	case "darwin":
		path = "/Library/Application Support/ClaudeCode/managed-mcp.json"
	case "windows":
		path = `C:\Program Files\ClaudeCode\managed-mcp.json`
	default:
		path = "/etc/claude-code/managed-mcp.json"
	}
	_, err := os.Stat(path)
	return err == nil
}
