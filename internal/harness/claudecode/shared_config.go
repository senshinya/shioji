package claudecode

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"shioji/internal/harness"
)

// claudeSharedConfigPaths lists user-level configuration entries under ~/.claude
// that are safe to symlink into isolated Claude Code profiles (Subscription and
// Anthropic API). Credentials (.credentials.json), settings.json (which may carry
// env.ANTHROPIC_BASE_URL / ANTHROPIC_API_KEY / apiKeyHelper), and session/history
// state are deliberately excluded.
var claudeSharedConfigPaths = []string{
	"CLAUDE.md",
	"rules",
	"skills",
	"agents",
	"commands",
	"output-styles",
	"plugins",
}

// claudeSafeSharedSettingsKeys lists non-credential, non-provider, non-sandbox
// settings keys from ~/.claude/settings.json that are safe to forward to isolated
// Claude Code profiles via inline settings.
var claudeSafeSharedSettingsKeys = []string{
	"enabledPlugins",
	"extraKnownMarketplaces",
	"outputStyle",
	"language",
	"alwaysThinkingEnabled",
	"statusLine",
	"attribution",
	"includeCoAuthoredBy",
	"respectGitignore",
}

func syncProfileUserConfig(profileDir, externalHome string) {
	if !filepath.IsAbs(profileDir) || !filepath.IsAbs(externalHome) {
		return
	}
	harness.SyncSharedConfigLinks(profileDir, externalHome, claudeSharedConfigPaths)
}

func (r *runtime) effectiveConfigDir() string {
	if r.configDir != "" {
		return r.configDir
	}
	return r.externalHome
}

// sharedExternalSettings extracts safe non-credential user settings (including
// hooks not explicitly disabled in Shioji) from ~/.claude/settings.json for
// isolated profiles whose CLAUDE_CONFIG_DIR differs from ~/.claude.
func (r *runtime) sharedExternalSettings() (map[string]any, error) {
	if r.title || r.externalHome == "" || !filepath.IsAbs(r.externalHome) {
		return nil, nil
	}
	effective := r.effectiveConfigDir()
	if effective == "" || filepath.Clean(effective) == filepath.Clean(r.externalHome) {
		// Claude CLI already loads ~/.claude/settings.json natively via settingSources.
		return nil, nil
	}
	path := filepath.Join(r.externalHome, "settings.json")
	raw, err := readConfigFile(path)
	if err != nil || len(raw) == 0 {
		return nil, nil
	}
	var doc map[string]json.RawMessage
	if json.Unmarshal(raw, &doc) != nil || doc == nil {
		return nil, nil
	}
	out := map[string]any{}
	for _, key := range claudeSafeSharedSettingsKeys {
		val, ok := doc[key]
		if !ok || len(val) == 0 {
			continue
		}
		var decoded any
		if json.Unmarshal(val, &decoded) == nil {
			out[key] = decoded
		}
	}
	if hooks := r.sharedExternalHooks(raw, path); len(hooks) > 0 {
		out["hooks"] = hooks
	}
	return out, nil
}

func (r *runtime) sharedExternalHooks(raw []byte, path string) map[string][]hookSetting {
	var settings struct {
		DisableAllHooks bool                     `json:"disableAllHooks"`
		Hooks           map[string][]hookSetting `json:"hooks"`
	}
	if json.Unmarshal(raw, &settings) != nil || settings.DisableAllHooks || len(settings.Hooks) == 0 {
		return nil
	}
	approved, _ := r.hookTrust()
	out := map[string][]hookSetting{}
	for _, event := range slices.Sorted(maps.Keys(settings.Hooks)) {
		for group, bucket := range settings.Hooks[event] {
			var kept []json.RawMessage
			for index, hRaw := range bucket.Hooks {
				if r.config.Key != "" && strings.Contains(string(hRaw), r.config.Key) {
					continue
				}
				id := digestText(path, event, bucket.Matcher, strconv.Itoa(group), strconv.Itoa(index))
				fingerprint := digestText(event, bucket.Matcher, string(hRaw))
				if state, ok := approved[id]; ok && state.Revision == fingerprint && !state.Enabled {
					continue
				}
				kept = append(kept, hRaw)
			}
			if len(kept) > 0 {
				out[event] = append(out[event], hookSetting{Matcher: bucket.Matcher, Hooks: kept})
			}
		}
	}
	return out
}

const maxClaudeJSONSize = 32 << 20

// readUserClaudeJSONMCP reads only top-level "mcpServers" from ~/.claude.json
// without exposing any account, OAuth, or project-specific fields.
func readUserClaudeJSONMCP(userHome string) mcpDocument {
	doc := mcpDocument{fields: map[string]json.RawMessage{}, servers: map[string]json.RawMessage{}}
	if !filepath.IsAbs(userHome) {
		return doc
	}
	path := filepath.Join(userHome, ".claude.json")
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxClaudeJSONSize {
		return doc
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return doc
	}
	var parsed struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if json.Unmarshal(raw, &parsed) != nil || len(parsed.MCPServers) == 0 {
		return doc
	}
	doc.servers = parsed.MCPServers
	encoded, _ := json.Marshal(parsed.MCPServers)
	doc.revision = digestText(path, string(encoded))
	return doc
}
