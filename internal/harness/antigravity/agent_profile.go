package antigravity

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/systemexec"
)

func (a Adapter) ProfileModes() []domain.AgentProfileMode {
	if a.profileID != "" {
		return nil
	}
	return []domain.AgentProfileMode{domain.AgentProfileAccount}
}

func (a Adapter) WithAgentProfile(id, name, directory string, mode domain.AgentProfileMode) (harness.Adapter, error) {
	if !slices.Contains(a.ProfileModes(), mode) {
		return nil, harness.Unsupported("agent-profile")
	}
	return Adapter{Executable: a.Executable, profileID: id, profileName: name, profileDirectory: directory}, nil
}

func (a Adapter) profileTokenPath() string {
	return filepath.Join(a.profileDirectory, "antigravity-cli", "acp_token.json")
}

func (a Adapter) accountAlreadyBound() bool {
	_, err := os.Lstat(a.profileTokenPath())
	return !errors.Is(err, os.ErrNotExist)
}

func (a Adapter) profileAuthReady() bool {
	info, err := os.Lstat(a.profileTokenPath())
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

// antigravitySharedConfigPaths mirrors t3code's linkAntigravityUserConfig plus
// hooks/plugins so isolated Antigravity profiles isolate only account credentials
// (antigravity-cli/acp_token.json) and session state while sharing ~/.gemini
// rules, skills, plugins, hooks, and MCP servers.
var antigravitySharedConfigPaths = []string{
	"AGENTS.md",
	"GEMINI.md",
	filepath.Join("config", "skills.json"),
	filepath.Join("config", "mcp_config.json"),
	filepath.Join("config", "hooks.json"),
	filepath.Join("config", "config.json"),
	filepath.Join("config", "skills"),
	filepath.Join("antigravity-cli", "skills"),
	"skills",
	filepath.Join("config", "plugins"),
}

func userGeminiDirectory(userHome string) string {
	if !filepath.IsAbs(userHome) {
		return ""
	}
	dir := filepath.Join(userHome, ".gemini")
	if resolved, err := filepath.EvalSymlinks(dir); err == nil && filepath.IsAbs(resolved) {
		return resolved
	}
	return dir
}

func syncProfileUserConfig(profileDir, userHome string) {
	sourceDir := userGeminiDirectory(userHome)
	if sourceDir == "" || !filepath.IsAbs(profileDir) {
		return
	}
	harness.SyncSharedConfigLinks(profileDir, sourceDir, antigravitySharedConfigPaths)
}

func (a Adapter) environment(ctx context.Context) ([]string, error) {
	env, err := systemexec.Environment(ctx, nil)
	env = slices.DeleteFunc(env, func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		if name == "AGY_CLI_DISABLE_AUTO_UPDATE" {
			return true
		}
		if a.profileID == "" {
			return false
		}
		switch name {
		case "AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "GEMINI_HOME", "SSH_CONNECTION", "GCLOUD_PROJECT", "CLOUDSDK_CORE_PROJECT", "GOOGLE_APPLICATION_CREDENTIALS", "GOOGLE_API_KEY":
			return true
		}
		for _, prefix := range []string{"GEMINI_", "GOOGLE_CLOUD_", "GOOGLE_GENAI_", "GOOGLE_GEMINI_", "AGY_ACP_"} {
			if strings.HasPrefix(name, prefix) {
				return true
			}
		}
		return false
	})
	env = append(env, "AGY_CLI_DISABLE_AUTO_UPDATE=true")
	if a.profileID == "" {
		return env, err
	}
	// New and older agy versions use different switches for file-backed OAuth.
	// Never let a managed profile reuse the terminal account in the OS keychain.
	return append(env, "GEMINI_HOME="+a.profileDirectory, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1",
		"AGY_ACP_FORCE_FILE_STORAGE=1", "SSH_CONNECTION=127.0.0.1 0 127.0.0.1 0"), err
}
