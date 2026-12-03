package worker

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"shioji/internal/harness"
)

const systemAgentProfilesFile = "system-agent-profiles.json"

// A system Profile refers to the original Agent selector and its native home.
type systemAgentProfile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s *Server) loadSystemAgentProfiles() error {
	s.systemAgentProfiles = map[string]systemAgentProfile{}
	data, err := os.ReadFile(filepath.Join(s.config.Directory, systemAgentProfilesFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var profiles []systemAgentProfile
	if err := json.Unmarshal(data, &profiles); err != nil {
		return err
	}
	for _, profile := range profiles {
		s.systemAgentProfiles[profile.ID] = profile
	}
	return nil
}

// The caller serializes migration with runtime settings changes under dispatchMu,
// or calls it before the worker starts serving commands.
func (s *Server) migrateSystemAgentProfiles() error {
	s.runtimeMu.RLock()
	saved := maps.Clone(s.systemAgentProfiles)
	s.runtimeMu.RUnlock()
	before := len(saved)
	for _, info := range s.runtimeProfiles(nil, true).Harnesses {
		if info.SystemProfile || info.Profile != nil || s.adapter(info.ID).Descriptor().ProfileOnly {
			continue
		}
		if _, configured := s.runtimeSettings[info.ID]; configured || info.HasSystemProfile() {
			saved[info.ID] = systemAgentProfile{ID: info.ID, Name: info.Name}
		}
	}
	if len(saved) == before {
		return nil
	}
	profiles := slices.SortedFunc(maps.Values(saved), func(a, b systemAgentProfile) int { return cmp.Compare(a.ID, b.ID) })
	data, err := json.Marshal(profiles)
	if err != nil {
		return err
	}
	if err := writeDeviceFile(s.config.Directory, systemAgentProfilesFile, data); err != nil {
		return err
	}
	s.runtimeMu.Lock()
	s.systemAgentProfiles = saved
	s.runtimeMu.Unlock()
	return nil
}

func (s *Server) needsLegacySystemAgentDiscovery(id string) bool {
	s.runtimeMu.RLock()
	defer s.runtimeMu.RUnlock()
	adapter := s.adapters[id]
	if adapter == nil || adapter.Descriptor().ProfileOnly {
		return false
	}
	if s.selectedHarnesses == nil || slices.Contains(s.selectedHarnesses, id) {
		return false
	}
	if _, exists := s.systemAgentProfiles[id]; exists {
		return false
	}
	return s.runtimeSettingErrors[id] == nil
}

// discoverLegacySystemAgent performs a non-blocking startup probe for a newly
// introduced built-in system Agent on devices whose runtime-settings.json
// predates it. Only an already-authenticated native installation is auto-enabled
// and recorded in system-agent-profiles.json.
func (s *Server) discoverLegacySystemAgent(id string) {
	defer s.wg.Done()
	ctx, cancel := context.WithTimeout(s.ctx, 15*time.Second)
	defer cancel()
	r, err := s.openCatalog(ctx, id, false)
	confirmed := false
	if err == nil && r != nil {
		confirmed = confirmedAccount(r.Readiness().Account)
	} else {
		var setup *harness.SetupError
		if errors.As(err, &setup) && confirmedAccount(setup.Account) {
			confirmed = true
		}
	}
	if !confirmed || s.ctx.Err() != nil {
		return
	}
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	if s.updateAdmission() != nil {
		return
	}
	s.runtimeMu.RLock()
	if s.selectedHarnesses == nil || slices.Contains(s.selectedHarnesses, id) {
		s.runtimeMu.RUnlock()
		_ = s.migrateSystemAgentProfiles()
		return
	}
	if _, exists := s.systemAgentProfiles[id]; exists {
		s.runtimeMu.RUnlock()
		return
	}
	nextSelected := append(slices.Clone(s.selectedHarnesses), id)
	paths := maps.Clone(s.runtimeSettings)
	options := cloneRuntimeOptions(s.runtimeOptions)
	s.runtimeMu.RUnlock()
	data, err := json.Marshal(runtimeSettingsDocument{Version: 1, Paths: paths, Selected: nextSelected, Options: options})
	if err != nil || len(data) > 256<<10 {
		return
	}
	if err := writeDeviceFile(s.config.Directory, "runtime-settings.json", data); err != nil {
		return
	}
	_ = s.migrateSystemAgentProfiles()
	s.runtimeMu.Lock()
	s.selectedHarnesses = nextSelected
	s.runtimeMu.Unlock()
	s.wakeQueue()
	s.recoveryRefresh.Add(1)
	s.wakeRecovery()
}
