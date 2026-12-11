package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
	"shioji/internal/protocol"
	"shioji/internal/systemexec"
)

var artideckHarnesses = []struct {
	id, name, binary string
}{
	{"codex", "Codex", "codex"},
	{"claude-code", "Claude Code", "claude"},
	{"agy", "Antigravity", "agy"},
}

func isValidArtideckInstallHarness(id string) bool {
	if id == "none" {
		return true
	}
	for _, target := range artideckHarnesses {
		if target.id == id {
			return true
		}
	}
	return false
}

func artideckInstallTargets(ctx context.Context, env []string) []protocol.ArtideckInstallTarget {
	found := make([]bool, len(artideckHarnesses))
	var wg sync.WaitGroup
	for i, target := range artideckHarnesses {
		bin := artideckLookPath(env, target.binary)
		if bin == "" || (target.id == "codex" && codexArtideckConfigured()) {
			continue
		}
		wg.Add(1)
		go func(idx int, binPath string) {
			defer wg.Done()
			probe, cancel := context.WithTimeout(ctx, 2*time.Second)
			_, err := runArtideckCmd(probe, env, "", binPath, "--version")
			cancel()
			if err == nil {
				found[idx] = true
			}
		}(i, bin)
	}
	wg.Wait()
	targets := make([]protocol.ArtideckInstallTarget, 0, len(artideckHarnesses))
	for i, target := range artideckHarnesses {
		if found[i] {
			targets = append(targets, protocol.ArtideckInstallTarget{ID: target.id, Name: target.name})
		}
	}
	return targets
}

// The Artideck installer refuses to take ownership of an existing Codex
// plugin. Preserve an enabled user registration and leave its hooks unverified
// until the installer can check them.
func codexArtideckConfigured() bool {
	configHome := os.Getenv("CODEX_HOME")
	if configHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return false
		}
		configHome = filepath.Join(home, ".codex")
	}
	var config struct {
		Plugins map[string]struct{ Enabled bool }
	}
	if _, err := toml.DecodeFile(filepath.Join(configHome, "config.toml"), &config); err != nil {
		return false
	}
	for id, plugin := range config.Plugins {
		name, _, hasMarketplace := strings.Cut(id, "@")
		if hasMarketplace && plugin.Enabled && (name == "ryugi" || name == "adeck" || name == "artideck") {
			return true
		}
	}
	return false
}

// A CLI update can restart the Hub with its project directory. Reuse a project
// the Hub already serves so a launchd worker's cwd (/) never becomes a project.
func artideckUpdateProjectDir(env []string) string {
	home := artideckHomeDir()
	serverDir := systemexec.EnvironmentValue(env, "RYUGI_SERVER_HOME")
	if serverDir == "" {
		serverDir = filepath.Join(home, "server")
	}
	var registry struct {
		Projects []struct {
			Dir        string
			LastUsedAt float64
		}
	}
	raw, err := os.ReadFile(filepath.Join(serverDir, "projects.json"))
	if err == nil && json.Unmarshal(raw, &registry) == nil {
		var project string
		var lastUsed float64
		for _, entry := range registry.Projects {
			dir := filepath.Clean(entry.Dir)
			if !filepath.IsAbs(dir) || dir == "/" || (project != "" && entry.LastUsedAt <= lastUsed) {
				continue
			}
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				project, lastUsed = dir, entry.LastUsedAt
			}
		}
		if project != "" {
			return project
		}
	}
	if info, err := os.Stat(home); err == nil && info.IsDir() {
		return home
	}
	userHome, _ := os.UserHomeDir()
	return userHome
}

type artideckTargetReport struct {
	Harness, Status, Error string
}

type artideckReport struct {
	Schema  string
	Command string
	Error   struct{ Message string }
	Data    struct {
		URL     string
		Checks  []struct{ Component, Status string }
		Targets []artideckTargetReport
		Plugins []artideckTargetReport
		Daemon  struct{ Status, Error string }
		Hub     struct{ Status, Error string }
	}
	Warnings []struct{ Severity, Message string }
}

func runArtideckReport(ctx context.Context, env []string, bin string, args ...string) (artideckReport, string, error) {
	cmd := artideckCommand(ctx, env, "", bin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	var report artideckReport
	if json.Unmarshal(stdout, &report) != nil || report.Schema != "ryugi.cli/v1" {
		return artideckReport{}, strings.TrimSpace(stderr.String() + "\n" + string(stdout)), err
	}
	log := strings.TrimSpace(stderr.String())
	for _, warning := range report.Warnings {
		if warning.Message != "" {
			log = strings.TrimSpace(log + "\n" + warning.Message)
		}
	}
	return report, log, err
}

func (r artideckReport) failure(output string, err error) string {
	var reasons []string
	for _, targets := range [][]artideckTargetReport{r.Data.Targets, r.Data.Plugins} {
		for _, target := range targets {
			if target.Status == "failed" && target.Error != "" {
				reasons = append(reasons, target.Harness+" · "+target.Error)
			}
		}
	}
	if r.Data.Daemon.Status == "failed" && r.Data.Daemon.Error != "" {
		reasons = append(reasons, "后台服务 · "+r.Data.Daemon.Error)
	}
	if r.Data.Hub.Status == "failed" && r.Data.Hub.Error != "" {
		reasons = append(reasons, "Hub · "+r.Data.Hub.Error)
	}
	for _, warning := range r.Warnings {
		if warning.Severity == "error" && warning.Message != "" && !slices.Contains(reasons, warning.Message) {
			reasons = append(reasons, warning.Message)
		}
	}
	if len(reasons) != 0 {
		return truncateSummary(strings.Join(reasons, " / "), 600)
	}
	if r.Error.Message != "" {
		return truncateSummary(r.Error.Message, 600)
	}
	if r.Schema == "" && output != "" {
		lines := strings.Split(output, "\n")
		if line := strings.TrimSpace(lines[len(lines)-1]); line != "" {
			return truncateSummary(line, 600)
		}
	}
	return err.Error()
}
