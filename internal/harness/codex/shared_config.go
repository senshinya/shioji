package codex

import (
	"os"
	"path/filepath"
	"strings"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

const (
	sharedMCPBlockStart = "# BEGIN SHIOJI SHARED MCP"
	sharedMCPBlockEnd   = "# END SHIOJI SHARED MCP"
)

// isCodexIsolatedEntry reports whether a top-level entry in ~/.codex must stay
// private to each isolated profile rather than being symlinked from ~/.codex.
//
// This mirrors t3code's CodexHomeLayout PRIVATE_ENTRY_NAMES + SHADOW_LOCAL_ENTRY_NAMES
// and additionally excludes Codex/Shioji per-profile session, history, sqlite, and
// lock files so conversations and credentials never leak across accounts.
func isCodexIsolatedEntry(name string, mode domain.AgentProfileMode) bool {
	if mode == domain.AgentProfileAPI && name == "config.toml" {
		return true
	}
	switch name {
	// Account credentials and account-scoped model cache (t3code PRIVATE_ENTRY_NAMES).
	case "auth.json", "auth.lock", "models_cache.json":
		return true
	// Local transient/cache state (t3code SHADOW_LOCAL_ENTRY_NAMES).
	case "log", "logs", "memories", "tmp", ".tmp", ".DS_Store", "cache":
		return true
	// Per-profile conversation, history, sqlite, and lock state.
	case "sessions", "archived_sessions", "sqlite", "history.jsonl",
		"shell_snapshots", "worktrees", "thread-writer-locks",
		"mcp-oauth-locks", ".sqlite-maintenance.lock", "effort-overrides.json":
		return true
	}
	if strings.HasPrefix(name, "models_cache.") && strings.HasSuffix(name, ".json") {
		return true
	}
	// Keep each database and its SQLite sidecar files in the same Profile.
	switch filepath.Ext(name) {
	case ".sqlite", ".sqlite-wal", ".sqlite-shm", ".sqlite-journal":
		return true
	}
	if strings.HasPrefix(name, "state_") && strings.Contains(name, ".sqlite") {
		return true
	}
	if strings.HasPrefix(name, "shioji-") {
		return true
	}
	return false
}

func userCodexHome(env []string) string {
	home := environmentValue(env, "HOME")
	if !filepath.IsAbs(home) {
		var err error
		home, err = os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return ""
		}
	}
	return filepath.Join(home, ".codex")
}

func (a Adapter) syncProfileSharedConfig(env []string) {
	if a.profileMode == "" || !filepath.IsAbs(a.Home) {
		return
	}
	sourceDir := userCodexHome(env)
	if sourceDir == "" {
		return
	}
	harness.SyncSharedDirectory(a.Home, sourceDir, func(name string) bool {
		return isCodexIsolatedEntry(name, a.profileMode)
	})
	if a.profileMode == domain.AgentProfileAPI {
		syncSharedMCPConfig(a.Home, sourceDir)
	}
}

// syncSharedMCPConfig copies [mcp_servers.*] tables from ~/.codex/config.toml into
// an isolated API profile's private 0600 config.toml inside a delimited managed
// block. Any server already defined in the profile's own config is left untouched,
// and ~/.codex/config.toml is never modified.
func syncSharedMCPConfig(profileDir, sourceDir string) {
	if sameCodexDir(profileDir, sourceDir) {
		return
	}
	profilePath := filepath.Join(profileDir, "config.toml")
	// Never write through a symlink for an API profile.
	if info, err := os.Lstat(profilePath); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return
		}
	} else if !os.IsNotExist(err) {
		return
	}

	sourceRaw, err := os.ReadFile(filepath.Join(sourceDir, "config.toml"))
	sourceBlocks := []tomlTableBlock(nil)
	if err == nil {
		sourceBlocks = extractMCPServerBlocks(string(sourceRaw))
	}

	existingRaw, err := os.ReadFile(profilePath)
	if err != nil && !os.IsNotExist(err) {
		return
	}
	existing := string(existingRaw)
	base, ok := stripManagedMCPBlock(existing)
	if !ok {
		return
	}
	hadBlock := base != existing

	if len(sourceBlocks) == 0 && !hadBlock {
		return
	}

	// If the profile defines inline root `mcp_servers = ...`, skip merging to avoid duplicate keys.
	if hasInlineRootMCPServers(base) {
		if !hadBlock {
			return
		}
		writePrivateProfileConfig(profileDir, profilePath, strings.TrimRight(base, "\r\n")+"\n")
		return
	}

	definedServers, hasRootMCPTable := profileMCPServers(base)
	var rendered []string
	for _, block := range sourceBlocks {
		if block.server == "" {
			if hasRootMCPTable {
				continue
			}
		} else if definedServers[block.server] {
			continue
		}
		rendered = append(rendered, strings.TrimRight(block.text, "\r\n"))
	}

	var updated string
	trimmedBase := strings.TrimRight(base, "\r\n")
	if len(rendered) == 0 {
		if !hadBlock {
			return
		}
		if trimmedBase != "" {
			updated = trimmedBase + "\n"
		}
	} else {
		managed := sharedMCPBlockStart + "\n" + strings.Join(rendered, "\n\n") + "\n" + sharedMCPBlockEnd + "\n"
		if trimmedBase == "" {
			updated = managed
		} else {
			updated = trimmedBase + "\n\n" + managed
		}
	}

	if updated == existing {
		return
	}
	writePrivateProfileConfig(profileDir, profilePath, updated)
}

func sameCodexDir(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

func writePrivateProfileConfig(profileDir, profilePath, content string) {
	if err := os.MkdirAll(profileDir, 0o700); err != nil {
		return
	}
	tmp, err := os.CreateTemp(profileDir, ".config.toml.shioji-*")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return
	}
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		return
	}
	if err := tmp.Close(); err != nil {
		return
	}
	if err := os.Rename(tmpName, profilePath); err != nil {
		return
	}
	ok = true
}

// Codex can insert private tables before the trailing END comment when it
// writes config.toml. Only mcp_servers tables inside a complete block belong
// to sync. Leave the file untouched if the markers are unbalanced.
func stripManagedMCPBlock(content string) (string, bool) {
	lines := strings.Split(content, "\n")
	var out []string
	inBlock, skipTable := false, false
	multiline := ""
	for _, line := range lines {
		if multiline == "" {
			switch strings.TrimSpace(line) {
			case sharedMCPBlockStart:
				if inBlock {
					return content, false
				}
				inBlock = true
				continue
			case sharedMCPBlockEnd:
				if !inBlock {
					return content, false
				}
				inBlock, skipTable = false, false
				continue
			}
			if inBlock {
				if header, ok := parseTOMLTableHeader(line); ok {
					skipTable = header[0] == "mcp_servers"
				}
			}
		}
		multiline = advanceTOMLMultilineState(line, multiline)
		if !skipTable {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n"), !inBlock
}

type tomlTableBlock struct {
	server string // empty for bare [mcp_servers], server name for [mcp_servers.<name>...]
	text   string
}

func extractMCPServerBlocks(content string) []tomlTableBlock {
	blocks := splitTOMLTables(content)
	var out []tomlTableBlock
	for _, block := range blocks {
		if len(block.header) == 0 || block.header[0] != "mcp_servers" {
			continue
		}
		server := ""
		if len(block.header) >= 2 {
			server = block.header[1]
		}
		out = append(out, tomlTableBlock{server: server, text: block.text})
	}
	return out
}

func profileMCPServers(content string) (map[string]bool, bool) {
	servers := map[string]bool{}
	hasRoot := false
	for _, block := range splitTOMLTables(content) {
		if len(block.header) == 0 || block.header[0] != "mcp_servers" {
			continue
		}
		if len(block.header) == 1 {
			hasRoot = true
		} else {
			servers[block.header[1]] = true
		}
	}
	return servers, hasRoot
}

func hasInlineRootMCPServers(content string) bool {
	blocks := splitTOMLTables(content)
	for _, block := range blocks {
		if len(block.header) != 0 {
			continue
		}
		for _, line := range strings.Split(block.text, "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			key, _, ok := strings.Cut(trimmed, "=")
			if !ok {
				continue
			}
			segs, ok := parseTOMLKeyPath(strings.TrimSpace(key))
			if ok && len(segs) > 0 && segs[0] == "mcp_servers" {
				return true
			}
		}
	}
	return false
}

type parsedTOMLBlock struct {
	header []string // nil for root section before any [table]
	text   string
}

func splitTOMLTables(content string) []parsedTOMLBlock {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	var blocks []parsedTOMLBlock
	var currentHeader []string
	var currentLines []string
	multiline := ""

	flush := func() {
		if currentHeader != nil || len(currentLines) > 0 {
			blocks = append(blocks, parsedTOMLBlock{
				header: currentHeader,
				text:   strings.Join(currentLines, "\n"),
			})
		}
	}

	for _, line := range lines {
		if multiline == "" {
			if header, ok := parseTOMLTableHeader(line); ok {
				flush()
				currentHeader = header
				currentLines = []string{line}
				continue
			}
		}
		currentLines = append(currentLines, line)
		multiline = advanceTOMLMultilineState(line, multiline)
	}
	flush()
	return blocks
}

func parseTOMLTableHeader(line string) ([]string, bool) {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "[") {
		return nil, false
	}
	double := strings.HasPrefix(trimmed, "[[")
	openLen := 1
	closeToken := "]"
	if double {
		openLen = 2
		closeToken = "]]"
	}
	rest := trimmed[openLen:]
	// Find matching closing bracket outside quotes.
	quote := byte(0)
	escaped := false
	end := -1
	for i := 0; i < len(rest); i++ {
		ch := rest[i]
		if quote != 0 {
			if quote == '"' && escaped {
				escaped = false
				continue
			}
			if quote == '"' && ch == '\\' {
				escaped = true
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if strings.HasPrefix(rest[i:], closeToken) {
			end = i
			break
		}
	}
	if end < 0 {
		return nil, false
	}
	after := strings.TrimSpace(rest[end+len(closeToken):])
	if after != "" && !strings.HasPrefix(after, "#") {
		return nil, false
	}
	return parseTOMLKeyPath(strings.TrimSpace(rest[:end]))
}

func parseTOMLKeyPath(path string) ([]string, bool) {
	var segments []string
	i := 0
	for i < len(path) {
		for i < len(path) && (path[i] == ' ' || path[i] == '\t') {
			i++
		}
		if i >= len(path) {
			return nil, false
		}
		var seg strings.Builder
		switch path[i] {
		case '"':
			i++
			escaped := false
			closed := false
			for i < len(path) {
				ch := path[i]
				i++
				if escaped {
					seg.WriteByte(ch)
					escaped = false
					continue
				}
				if ch == '\\' {
					escaped = true
					continue
				}
				if ch == '"' {
					closed = true
					break
				}
				seg.WriteByte(ch)
			}
			if !closed {
				return nil, false
			}
		case '\'':
			i++
			closed := false
			for i < len(path) {
				ch := path[i]
				i++
				if ch == '\'' {
					closed = true
					break
				}
				seg.WriteByte(ch)
			}
			if !closed {
				return nil, false
			}
		default:
			start := i
			for i < len(path) && (path[i] >= 'A' && path[i] <= 'Z' || path[i] >= 'a' && path[i] <= 'z' || path[i] >= '0' && path[i] <= '9' || path[i] == '_' || path[i] == '-') {
				i++
			}
			if i == start {
				return nil, false
			}
			seg.WriteString(path[start:i])
		}
		segments = append(segments, seg.String())
		for i < len(path) && (path[i] == ' ' || path[i] == '\t') {
			i++
		}
		if i == len(path) {
			break
		}
		if path[i] != '.' {
			return nil, false
		}
		i++
		if i == len(path) {
			return nil, false
		}
	}
	return segments, len(segments) > 0
}

func advanceTOMLMultilineState(line, state string) string {
	for i := 0; i < len(line); {
		if state != "" {
			if state == `"""` && line[i] == '\\' {
				i += 2
				continue
			}
			if strings.HasPrefix(line[i:], state) {
				i += len(state)
				state = ""
				continue
			}
			i++
			continue
		}
		switch line[i] {
		case '#':
			return ""
		case '"':
			if strings.HasPrefix(line[i:], `"""`) {
				state = `"""`
				i += 3
				continue
			}
			i++
			for i < len(line) {
				if line[i] == '\\' {
					i += 2
					continue
				}
				if line[i] == '"' {
					i++
					break
				}
				i++
			}
		case '\'':
			if strings.HasPrefix(line[i:], `'''`) {
				state = `'''`
				i += 3
				continue
			}
			i++
			for i < len(line) {
				if line[i] == '\'' {
					i++
					break
				}
				i++
			}
		default:
			i++
		}
	}
	return state
}
