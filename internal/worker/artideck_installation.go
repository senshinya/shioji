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

type artideckReport struct {
	Schema  string
	Command string
	Error   struct{ Message string }
	Data    struct {
		URL     string
		Checks  []struct{ Component, Status string }
		Targets []struct{ Harness, Status, Error string }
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
	for _, target := range r.Data.Targets {
		if target.Status == "failed" && target.Error != "" {
			reasons = append(reasons, target.Harness+" · "+target.Error)
		}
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

func inspectArtideckCallbacks(ctx context.Context, env []string, cli string, status *protocol.ArtideckStatus) {
	report, _, _ := runArtideckReport(ctx, env, cli, "doctor", "--json")
	status.CallbacksChecked = report.Command == "doctor" && report.Data.Checks != nil
	checks := make(map[string]string, len(report.Data.Checks))
	for _, check := range report.Data.Checks {
		checks[check.Component] = check.Status
	}
	for _, target := range artideckHarnesses {
		if checks[target.id] == "ok" && checks[target.id+" hook"] == "ok" {
			status.HookHarnesses = append(status.HookHarnesses, target.name)
		} else if checks[target.id] != "" || (target.id == "codex" && codexArtideckConfigured()) {
			status.CallbackPending = append(status.CallbackPending, target.name)
		}
	}
}
