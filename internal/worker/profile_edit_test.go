package worker

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"shioji/internal/domain"
	"shioji/internal/harness/claudecode"
	"shioji/internal/harness/codex"
	"shioji/internal/protocol"
)

func TestProfileCustomExecutableEditAndRestart(t *testing.T) {
	root := t.TempDir()
	bin := func(name string) string {
		p := filepath.Join(root, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\necho --restricted --permission-prompts --replay-user-messages\n"), 0700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	first, second := bin("claude-one"), bin("claude-two")
	s, _ := memoryWorker(t, memoryHarness{id: "memory"}, claudecode.NewAPIAdapter(root))
	profile := domain.AgentProfile{ID: domain.NewID(), Name: "Work", HarnessID: domain.AgentAnthropic, Mode: domain.AgentProfileAPI, Executable: first}
	if _, err := s.createAgentProfile(profile); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.agentProfile(profile.ID); got.Executable != first {
		t.Fatalf("lost creation override %q", got.Executable)
	}
	if _, err := s.createAgentProfile(profile); err != nil {
		t.Fatal(err)
	}
	if err := s.bindAgentProfile(profile.ID); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"id": profile.ID, "previous": profile, "name": "Review", "executable": second, "usageNotes": "audit", "systemPrompt": "review"})
	if _, err := s.handle("runtime.profile.edit", body); err != nil {
		t.Fatal(err)
	}
	stale, _ := json.Marshal(map[string]any{"id": profile.ID, "previous": profile, "name": "Stale", "executable": first})
	if _, err := s.handle("runtime.profile.edit", stale); err == nil {
		t.Fatal("stale profile edit accepted")
	}
	check := func(s *Server) {
		t.Helper()
		got, _ := s.agentProfile(profile.ID)
		adapter := s.adapter(profile.ID).(claudecode.Adapter)
		if !got.Authorized || got.Name != "Review" || got.UsageNotes != "audit" || got.SystemPrompt != "review" || got.Executable != second || adapter.Executable != second || adapter.Descriptor().Name != "Review" {
			t.Fatalf("profile after edit: %+v binary=%q", got, adapter.Executable)
		}
	}
	check(s)
	next := &Server{ctx: context.Background(), config: s.config}
	if err := next.configureAdapters(); err != nil {
		t.Fatal(err)
	}
	check(next)
	if err := os.Remove(second); err != nil {
		t.Fatal(err)
	}
	saved, _ := s.agentProfile(profile.ID)
	if _, err := s.createAgentProfile(saved); err != nil {
		t.Fatal("replaying an existing create should not probe a removed binary", err)
	}
	// Removing the binary can trigger a concurrent catalog refresh.
	// Wait for that writer before retrying the unchanged draft.
	clear := protocol.ProfileEditInput{ID: profile.ID, Previous: saved, Name: saved.Name}
	_, err := s.editAgentProfile(clear)
	if err == errCatalogRefreshing {
		gate := s.catalogGate(profile.ID)
		gate.RLock()
		gate.RUnlock()
		_, err = s.editAgentProfile(clear)
	}
	if err != nil {
		t.Fatal("clearing an unavailable executable", err)
	}
	if got, _ := s.agentProfile(profile.ID); got.Executable != "" || !got.Authorized {
		t.Fatalf("automatic discovery lost binding: %+v", got)
	}
}

func TestProfileCustomExecutableRejectsInvalidBeforeCreation(t *testing.T) {
	s, _ := memoryWorker(t, memoryHarness{id: "memory"}, claudecode.NewAPIAdapter(t.TempDir()))
	for _, path := range []string{"relative", t.TempDir(), "/usr/bin/true"} {
		p := domain.AgentProfile{ID: domain.NewID(), Name: "API", HarnessID: domain.AgentAnthropic, Mode: domain.AgentProfileAPI, Executable: path}
		if _, err := s.createAgentProfile(p); err == nil {
			t.Errorf("accepted invalid executable %s", path)
		}
		if _, ok := s.agentProfile(p.ID); ok {
			t.Error("invalid path left a Profile behind")
		}
	}
}

func TestDirectoryBrowserExecutableFilter(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "tool"), nil, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "data"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("tool", filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "bin"), 0700); err != nil {
		t.Fatal(err)
	}
	var q protocol.DirectoryQuery
	raw, _ := json.Marshal(map[string]any{"path": root, "executables": true})
	if err := json.Unmarshal(raw, &q); err != nil {
		t.Fatal(err)
	}
	page, err := (&Server{}).directories(q)
	if err != nil || len(page.Entries) != 3 || page.Entries[0].Name != "alias" || page.Entries[1].Name != "bin" || page.Entries[2].Name != "tool" {
		t.Fatal(page, err)
	}
}

func TestProfileCustomResponsesRespectsSelectedExecutable(t *testing.T) {
	binary, err := exec.LookPath("codex")
	if err != nil {
		t.Skip("no local Codex CLI")
	}
	s, _ := memoryWorker(t, memoryHarness{id: "memory"}, codex.NewResponsesAdapter("/not-installed", t.TempDir()))
	profile := domain.AgentProfile{ID: domain.NewID(), Name: "Responses", Mode: domain.AgentProfileAPI, HarnessID: domain.AgentResponses, Executable: binary}
	result, err := s.createAgentProfile(profile)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, info := range result.Catalog {
		if info.ID == profile.ID {
			found = true
			if info.Installation == nil || info.Installation.Executable != binary {
				t.Fatalf("selected binary missing: %+v", info.Installation)
			}
		}
	}
	if !found {
		t.Fatal("missing profile")
	}
	if _, err := s.configureRuntime(protocol.RuntimeConfiguration{HarnessID: profile.ID, Options: &domain.RuntimeOptions{Instructions: "preserved"}}); err != nil {
		t.Fatal(err)
	}
	changed := protocol.ProfileEditInput{Previous: profile, Name: "Renamed", ID: profile.ID, Executable: binary}
	if _, err := s.editAgentProfile(changed); err != nil {
		t.Fatal(err)
	}
	next := &Server{ctx: context.Background(), config: s.config}
	if err := next.configureAdapters(); err != nil {
		t.Fatal(err)
	}
	installation := next.adapter(profile.ID).(codex.Adapter).Installation()
	if installation.Executable != binary || installation.Options.Instructions != "preserved" {
		t.Fatal("lost advanced options or path", installation)
	}
}
