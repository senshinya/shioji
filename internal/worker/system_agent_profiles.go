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
	"strings"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/protocol"
)

const systemAgentProfilesFile = "system-agent-profiles.json"

// A system Profile refers to an explicitly added built-in Agent and its native home.
type systemAgentProfile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s *Server) systemAgentProfile(id string) (systemAgentProfile, bool) {
	s.runtimeMu.RLock()
	defer s.runtimeMu.RUnlock()
	profile, ok := s.systemAgentProfiles[id]
	return profile, ok
}

func (s *Server) loadSystemAgentProfiles() error {
	s.systemAgentProfiles = map[string]systemAgentProfile{}
	s.systemAgentProfilesFilePresent = false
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
		if profile.ID == "" {
			continue
		}
		s.systemAgentProfiles[profile.ID] = profile
	}
	s.systemAgentProfilesFilePresent = true
	return nil
}

func (s *Server) writeSystemAgentProfiles(saved map[string]systemAgentProfile) error {
	profiles := make([]systemAgentProfile, 0, len(saved))
	for _, profile := range saved {
		profiles = append(profiles, profile)
	}
	slices.SortFunc(profiles, func(a, b systemAgentProfile) int { return cmp.Compare(a.ID, b.ID) })
	data, err := json.Marshal(profiles)
	if err != nil {
		return err
	}
	return writeDeviceFile(s.config.Directory, systemAgentProfilesFile, data)
}

func (s *Server) isBuiltInSystemAgent(id string) (harness.Adapter, bool) {
	if id == "" || domain.IsCustomAgent(id) {
		return nil, false
	}
	if _, managed := s.agentProfile(id); managed {
		return nil, false
	}
	adapter := s.adapter(id)
	if adapter == nil || adapter.Descriptor().ProfileOnly {
		return nil, false
	}
	return adapter, true
}

// migrateLegacySavedSystemProfiles performs a one-time upgrade migration only for
// devices that already had runtime-settings.json before system-agent-profiles.json
// existed. It preserves explicitly saved/selected legacy Agents without probing or
// auto-adding unconfigured native installations.
// Caller serializes with runtime settings changes under dispatchMu or before serving.
func (s *Server) migrateLegacySavedSystemProfiles() error {
	s.runtimeMu.RLock()
	alreadyPresent := s.systemAgentProfilesFilePresent
	hasLegacySettings := s.runtimeSettingsFilePresent
	saved := maps.Clone(s.systemAgentProfiles)
	paths := maps.Clone(s.runtimeSettings)
	selected := slices.Clone(s.selectedHarnesses)
	s.runtimeMu.RUnlock()
	if alreadyPresent || !hasLegacySettings {
		return nil
	}
	for _, id := range s.adapterIDs() {
		adapter, ok := s.isBuiltInSystemAgent(id)
		if !ok {
			continue
		}
		_, hasPath := paths[id]
		if hasPath || slices.Contains(selected, id) {
			saved[id] = systemAgentProfile{ID: id, Name: adapter.Descriptor().Name}
		}
	}
	if len(saved) == 0 {
		return nil
	}
	if err := s.writeSystemAgentProfiles(saved); err != nil {
		return err
	}
	s.runtimeMu.Lock()
	s.systemAgentProfiles = saved
	s.systemAgentProfilesFilePresent = true
	s.runtimeMu.Unlock()
	return nil
}

// registerSelectedSystemAgentProfiles persists built-in Agents explicitly chosen
// by the user via setup/agent-selection flows. Caller holds dispatchMu.
func (s *Server) registerSelectedSystemAgentProfiles(selected []string) error {
	s.runtimeMu.RLock()
	saved := maps.Clone(s.systemAgentProfiles)
	before := len(saved)
	s.runtimeMu.RUnlock()
	for _, id := range selected {
		if _, exists := saved[id]; exists {
			continue
		}
		adapter, ok := s.isBuiltInSystemAgent(id)
		if !ok {
			continue
		}
		saved[id] = systemAgentProfile{ID: id, Name: adapter.Descriptor().Name}
	}
	if len(saved) == before {
		return nil
	}
	if err := s.writeSystemAgentProfiles(saved); err != nil {
		return err
	}
	s.runtimeMu.Lock()
	s.systemAgentProfiles = saved
	s.systemAgentProfilesFilePresent = true
	s.runtimeMu.Unlock()
	return nil
}

// addSystemAgentProfile explicitly registers and enables a built-in system Agent
// without modifying its native home directory.
func (s *Server) addSystemAgentProfile(in protocol.SystemProfileInput) (protocol.AgentSetupResult, error) {
	id := strings.TrimSpace(in.HarnessID)
	s.dispatchMu.Lock()
	if err := s.updateAdmission(); err != nil {
		s.dispatchMu.Unlock()
		return protocol.AgentSetupResult{}, err
	}
	adapter, ok := s.isBuiltInSystemAgent(id)
	if !ok {
		s.dispatchMu.Unlock()
		return protocol.AgentSetupResult{}, errors.New("此 Agent 不支持系统配置")
	}
	s.runtimeMu.RLock()
	_, alreadySystem := s.systemAgentProfiles[id]
	alreadyEnabled := s.selectedHarnesses != nil && slices.Contains(s.selectedHarnesses, id)
	saved := maps.Clone(s.systemAgentProfiles)
	paths := maps.Clone(s.runtimeSettings)
	options := cloneRuntimeOptions(s.runtimeOptions)
	var nextSelected []string
	if s.selectedHarnesses != nil {
		nextSelected = slices.Clone(s.selectedHarnesses)
	} else {
		for _, existingID := range s.adapterOrder {
			if _, exists := s.systemAgentProfiles[existingID]; exists {
				nextSelected = append(nextSelected, existingID)
			}
		}
	}
	s.runtimeMu.RUnlock()
	if alreadySystem && alreadyEnabled {
		s.dispatchMu.Unlock()
		return s.agentSetupResult(), nil
	}
	saved[id] = systemAgentProfile{ID: id, Name: adapter.Descriptor().Name}
	if !slices.Contains(nextSelected, id) {
		nextSelected = append(nextSelected, id)
	}
	if paths == nil {
		paths = map[string]string{}
	}
	settingsData, err := json.Marshal(runtimeSettingsDocument{Version: 1, Paths: paths, Selected: nextSelected, Options: options})
	if err != nil {
		s.dispatchMu.Unlock()
		return protocol.AgentSetupResult{}, err
	}
	if len(settingsData) > 256<<10 {
		s.dispatchMu.Unlock()
		return protocol.AgentSetupResult{}, errors.New("运行环境配置过大")
	}
	if err := writeDeviceFile(s.config.Directory, "runtime-settings.json", settingsData); err != nil {
		s.dispatchMu.Unlock()
		return protocol.AgentSetupResult{}, err
	}
	if err := s.writeSystemAgentProfiles(saved); err != nil {
		s.dispatchMu.Unlock()
		return protocol.AgentSetupResult{}, err
	}
	s.runtimeMu.Lock()
	s.systemAgentProfiles = saved
	s.systemAgentProfilesFilePresent = true
	s.selectedHarnesses = nextSelected
	s.runtimeSettings = paths
	s.runtimeOptions = options
	s.runtimeSettingsFilePresent = true
	s.runtimeMu.Unlock()
	s.dispatchMu.Unlock()

	// Adding a system Profile succeeds even while its native CLI awaits sign-in.
	_, _ = s.recheckRuntime(id)
	s.runtimeMu.RLock()
	_, discovered := s.installations[id]
	s.runtimeMu.RUnlock()
	if !discovered {
		s.refreshInstallation(id, adapter)
	}
	s.wakeQueue()
	s.recoveryRefresh.Add(1)
	s.wakeRecovery()
	return s.agentSetupResult(), nil
}

// probeSystemAgentProfile performs a read-only detection of a built-in Agent's
// native installation and authentication status without registering, enabling,
// or persisting a system Profile.
func (s *Server) probeSystemAgentProfile(in protocol.SystemProfileInput) (domain.HarnessInfo, error) {
	id := strings.TrimSpace(in.HarnessID)
	adapter, ok := s.isBuiltInSystemAgent(id)
	if !ok {
		return domain.HarnessInfo{}, errors.New("此 Agent 不支持系统配置")
	}
	descriptor := adapter.Descriptor()
	info := domain.HarnessInfo{
		ID:    id,
		Name:  descriptor.Name,
		Icon:  descriptor.Icon,
		State: domain.RuntimeUnavailable,
	}
	if _, exists := s.systemAgentProfile(id); exists {
		info.SystemProfile = true
	}
	if provider, ok := adapter.(harness.AgentProfileProvider); ok {
		info.ProfileModes = provider.ProfileModes()
	}
	var installation domain.RuntimeInstallation
	hasInstallation := false
	if provider, ok := adapter.(harness.InstallationProvider); ok {
		installation = provider.Installation()
		hasInstallation = true
	}
	if r := s.catalogRuntime(id); r != nil && !r.Stopped() {
		ready := r.Readiness()
		info.Account = ready.Account
		info.State, info.Error = ready.State, ready.Error
		if hasInstallation {
			info.Installation = &installation
		}
		return info, nil
	}
	if hasInstallation && (installation.Issue == domain.RuntimeMissing || installation.Issue == domain.RuntimeIncompatible) {
		info.Installation = &installation
		return info, nil
	}
	tmpDir, err := os.MkdirTemp("", "shioji-sysprobe-*")
	if err != nil {
		if hasInstallation {
			info.Installation = &installation
		}
		return info, nil
	}
	defer os.RemoveAll(tmpDir)
	probeCtx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	defer cancel()
	rt, err := adapter.Start(probeCtx, harness.StartOptions{
		CatalogOnly:      true,
		CatalogDirectory: tmpDir,
		RefreshCatalog:   false,
	})
	if rt != nil {
		ready := rt.Readiness()
		if err == nil {
			info.Account = ready.Account
			info.State, info.Error = ready.State, ready.Error
		}
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = rt.Close(closeCtx)
		closeCancel()
	}
	if err != nil {
		info.Error = err.Error()
		var setup *harness.SetupError
		if errors.As(err, &setup) {
			if hasInstallation {
				installation.Issue = setup.Issue
			}
			info.Account = setup.Account
		} else if hasInstallation && installation.Issue == "" {
			installation.Issue = domain.RuntimeUnavailableIssue
		}
	}
	if hasInstallation {
		info.Installation = &installation
	}
	return info, nil
}
