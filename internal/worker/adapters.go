package worker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"shioji/internal/domain"
	"shioji/internal/harness"
	"strings"
	"sync"
	"time"
)

func (s *Server) configureAdapters() error {
	adapters := s.config.Harnesses
	if len(adapters) == 0 {
		adapters = SystemAdapters("", s.config.Directory)
	}
	s.adapters = map[string]harness.Adapter{}
	s.baseAdapters = map[string]harness.Adapter{}
	s.profileProviders = map[string]harness.AgentProfileProvider{}
	for _, a := range adapters {
		d := a.Descriptor()
		if d.ID == "" || d.ID == "." || d.ID == ".." || filepath.Base(d.ID) != d.ID || d.Name == "" {
			return errors.New("invalid harness descriptor")
		}
		if _, exists := s.adapters[d.ID]; exists {
			return fmt.Errorf("duplicate harness %q", d.ID)
		}
		s.adapters[d.ID] = a
		s.baseAdapters[d.ID] = a
		if provider, ok := a.(harness.AgentProfileProvider); ok {
			s.profileProviders[d.ID] = provider
		}
		s.adapterOrder = append(s.adapterOrder, d.ID)
	}
	if s.config.DefaultHarnessID == "" {
		for _, id := range s.adapterOrder {
			if !s.adapters[id].Descriptor().ProfileOnly {
				s.config.DefaultHarnessID = id
				break
			}
		}
	}
	if adapter := s.adapters[s.config.DefaultHarnessID]; adapter == nil || adapter.Descriptor().ProfileOnly {
		return errors.New("default harness is not configured")
	}
	if err := s.loadCatalogOwner(); err != nil {
		return err
	}
	s.catalogs = map[string]harness.Runtime{}
	s.catalogErrors = map[string]error{}
	s.runtimeSettingErrors = map[string]error{}
	s.catalogStates = map[string]catalogState{}
	s.installations = map[string]domain.RuntimeInstallation{}
	s.catalogGates = map[string]*sync.RWMutex{}
	for _, id := range s.adapterOrder {
		s.catalogGates[id] = &sync.RWMutex{}
	}
	if err := s.loadAgentProfiles(); err != nil {
		return err
	}
	if err := s.loadSystemAgentProfiles(); err != nil {
		return err
	}
	return s.loadRuntimeSettings()
}

func (s *Server) adapterIDs() []string {
	s.runtimeMu.RLock()
	defer s.runtimeMu.RUnlock()
	return append([]string(nil), s.adapterOrder...)
}

func (s *Server) catalogGate(id string) *sync.RWMutex {
	s.runtimeMu.RLock()
	defer s.runtimeMu.RUnlock()
	return s.catalogGates[id]
}

// Installation discovery may read a login shell and inspect the native harness.
// Run it at configuration/catalog boundaries, never on a status-polling request.
// Callers serialize adapter replacement with the catalog gate, or at startup.
func (s *Server) refreshInstallation(id string, adapter harness.Adapter) {
	provider, ok := adapter.(harness.InstallationProvider)
	if !ok {
		return
	}
	installation := provider.Installation()
	s.runtimeMu.Lock()
	s.installations[id] = installation
	s.runtimeMu.Unlock()
}
func (s *Server) catalogDirectory(id string) string {
	if id == s.rootCatalogID {
		return s.config.Directory
	} // Existing ownership records stay valid.
	return filepath.Join(s.config.Directory, "catalogs", id)
}
func (s *Server) catalogRuntime(id string) harness.Runtime {
	s.runtimeMu.RLock()
	defer s.runtimeMu.RUnlock()
	if id == s.config.DefaultHarnessID || id == "" {
		return s.runtime
	}
	return s.catalogs[id]
}
func (s *Server) harnessDisplayName(id string) string {
	if a := s.adapter(id); a != nil {
		if name := strings.TrimSpace(a.Descriptor().Name); name != "" {
			return name
		}
	}
	return id
}
func (s *Server) validateHandoffTarget(id string, catalog harness.Runtime) error {
	if !s.agentEnabled(id) {
		return errors.New("目标 Agent 未启用")
	}
	if err := s.runtimeSettingError(id); err != nil {
		return err
	}
	if !catalog.Readiness().Capabilities.AcceptsHandoff {
		return harness.Unsupported("accepts-handoff")
	}
	return nil
}

func (s *Server) inputHarness(in domain.Submission) (string, error) {
	id, _, _, err := s.submissionHarness(in, false)
	return id, err
}
func (s *Server) submissionHarness(in domain.Submission, allowSwitch bool) (string, bool, string, error) {
	id := in.HarnessID
	switching := false
	fromID := ""
	if in.SessionID != "" {
		session, err := s.store.SessionRecord(in.SessionID)
		if err != nil {
			return "", false, "", err
		}
		fromID = session.HarnessID
		if id != "" && id != session.HarnessID {
			if !allowSwitch {
				return "", false, "", errors.New("session harness cannot change")
			}
			switching = true
		} else {
			id = session.HarnessID
		}
		if id == "" {
			return "", false, "", errors.New("saved session has no harness identity")
		}
	} else if id == "" {
		id = s.config.DefaultHarnessID
	}
	if s.adapter(id) == nil {
		return "", false, "", fmt.Errorf("harness %q is unavailable", id)
	}
	return id, switching, fromID, nil
}
func (s *Server) inputRuntime(in domain.Submission) (harness.Runtime, error) {
	id, err := s.inputHarness(in)
	if err != nil {
		return nil, err
	}
	if in.SessionID != "" {
		if own := s.currentRuntime(in.SessionID); own != nil && !own.Stopped() {
			return own, nil
		}
	}
	if !s.agentEnabled(id) {
		return nil, errors.New("Agent 未启用")
	}
	r := s.catalogRuntime(id)
	s.runtimeMu.RLock()
	state := s.catalogStates[id]
	s.runtimeMu.RUnlock()
	if r == nil || r.Stopped() || state.phase == domain.RuntimeRefreshing || state.phase == domain.RuntimeUnavailable || s.ctx.Err() != nil {
		return nil, errors.New("runtime unavailable")
	}
	return r, nil
}
func (s *Server) openCatalog(ctx context.Context, id string, stop bool) (harness.Runtime, error) {
	if r := s.catalogRuntime(id); r != nil && !r.Stopped() {
		return r, nil
	}
	gate := s.catalogGate(id)
	if gate == nil || !gate.TryLock() {
		return nil, errCatalogRefreshing
	}
	defer gate.Unlock()
	// Recovery releases dispatchMu before this call. It must respect the same
	// device-wide limit as startup and an explicit check.
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.ctx.Done():
		return nil, s.ctx.Err()
	case s.probeSlots <- struct{}{}:
	}
	defer func() { <-s.probeSlots }()
	if gate != s.catalogGate(id) {
		return nil, errCatalogRefreshing
	}
	revision, err := s.catalogSourceVersion(id)
	if err != nil {
		return nil, err
	}
	s.runtimeMu.RLock()
	state := s.catalogStates[id]
	s.runtimeMu.RUnlock()
	if time.Now().Before(state.limitedUntil) || !stop && state.phase == domain.RuntimeUnavailable && state.revision == revision && (state.permanent || time.Now().Before(state.retryAt)) {
		return nil, s.catalogFailure(id)
	}
	s.dispatchMu.Lock()
	err = s.markCatalogRefreshing(id, revision)
	s.dispatchMu.Unlock()
	if err != nil {
		return nil, err
	}
	return s.startCatalog(ctx, id, stop, revision, false)
}
func (s *Server) runtimeReadiness(sessions ...string) domain.Readiness {
	return s.runtimeProfiles(sessions, false)
}
func (s *Server) runtimeProfiles(sessions []string, allAdapters bool) domain.Readiness {
	var all []domain.HarnessInfo
	for _, id := range s.adapterIDs() {
		enabled := s.agentEnabled(id)
		if !allAdapters && !enabled {
			continue
		}
		descriptor := s.adapter(id).Descriptor()
		info := domain.HarnessInfo{Configured: enabled, ID: id, Name: descriptor.Name, Icon: descriptor.Icon, State: domain.RuntimeUnavailable}
		if profile, ok := s.agentProfile(id); ok {
			info.Profile = &profile
			if profile.Authorized && profile.SupportsEffortOverrides() {
				info.EffortOverrides, _ = harness.ReadProfileEfforts(s.agentProfileHome(id))
			}
			if profile.Authorized && profile.SupportsContextWindowOverrides() {
				info.ContextWindowOverrides, _ = harness.ReadProfileContextWindows(s.agentProfileHome(id))
			}
			if profile.Icon != "" {
				info.Icon = profile.Icon
			}
		} else if provider, ok := s.adapter(id).(harness.AgentProfileProvider); ok {
			info.ProfileModes = provider.ProfileModes()
		}
		if r := s.catalogRuntime(id); r != nil {
			ready := r.Readiness()
			info.Account = ready.Account
			info.State, info.Error, info.Models, info.Permissions, info.PermissionChoices, info.Plan, info.Capabilities = ready.State, ready.Error, ready.Models, ready.Permissions, ready.PermissionChoices, ready.Plan, ready.Capabilities
		} else {
			s.runtimeMu.RLock()
			err := s.catalogErrors[id]
			s.runtimeMu.RUnlock()
			if err != nil {
				info.Error = err.Error()
			}
		}
		s.runtimeMu.RLock()
		state := s.catalogStates[id]
		err := s.catalogErrors[id]
		_, info.SystemProfile = s.systemAgentProfiles[id]
		s.runtimeMu.RUnlock()
		info.ProbeQueued = state.queued
		if !state.retryAt.IsZero() {
			info.ProbeRetryAt = state.retryAt.UnixMilli()
		}
		info.ModelRefresh = state.models.failure
		if state.models.authFailed {
			info.State = domain.RuntimeUnavailable
			info.Error = state.models.failure.Message
			err = &harness.SetupError{Issue: domain.RuntimeAuthenticationExpired, Account: info.Account, Message: info.Error}
		}
		if state.phase == domain.RuntimeRefreshing || state.phase == domain.RuntimeUnavailable {
			if len(state.previous.Models) > 0 {
				info.Models, info.Permissions, info.PermissionChoices, info.Plan, info.Capabilities = state.previous.Models, state.previous.Permissions, state.previous.PermissionChoices, state.previous.Plan, state.previous.Capabilities
			}
			info.State = state.phase
			if err != nil {
				info.Error = err.Error()
			}
		}
		s.runtimeMu.RLock()
		installation, hasInstallation := s.installations[id]
		if hasInstallation {
			if failure := s.runtimeSettingErrors[id]; failure != nil {
				installation.Options = s.runtimeOptions[id]
				installation.Override = s.runtimeSettings[id]
				installation.Guide = "请修正该设备上的 Agent 配置后保存：" + failure.Error()
				installation.SignInCommand = nil
				installation.SignInMethods = nil
			}
		}
		s.runtimeMu.RUnlock()
		if hasInstallation {
			if err != nil {
				var setup *harness.SetupError
				if errors.As(err, &setup) {
					installation.Issue = setup.Issue
					info.Account = setup.Account
				} else {
					installation.Issue = domain.RuntimeUnavailableIssue
				}
			}
			info.Installation = &installation
			applyProfileBinding(&info)
		}
		if s.plugins != nil && info.Profile != nil {
			info.PluginUsage = s.plugins.SupportsUsage(info.Profile.PluginID)
			if failure := s.plugins.ProviderError(info.Profile.PluginID); failure != nil {
				info.State = domain.RuntimeUnavailable
				info.Error = failure.Error()
				info.Models = nil
			}
		}
		all = append(all, info)
	}
	result := domain.Readiness{HarnessID: s.config.DefaultHarnessID, Harnesses: all}
	selected := domain.Readiness{State: domain.RuntimeUnavailable, Error: "请在设备详情启用 Agent"}
	if len(all) > 0 {
		var ok bool
		selected, ok = result.ForHarness(s.config.DefaultHarnessID)
		if !ok {
			selected, _ = result.ForHarness(all[0].ID)
		}
	}
	for _, id := range sessions {
		if r := s.currentRuntime(id); r != nil && !r.Stopped() {
			ready := r.Readiness()
			profile, ok := ready.ForHarness(ready.HarnessID)
			if !ok {
				continue
			}
			if selected.Sessions == nil {
				selected.Sessions = map[string]domain.HarnessInfo{}
			}
			d := ready.Descriptor()
			info := domain.HarnessInfo{ID: profile.HarnessID, Name: d.Name, Icon: d.Icon, State: profile.State, Error: profile.Error, Models: profile.Models, Permissions: profile.Permissions, PermissionChoices: profile.PermissionChoices, Plan: profile.Plan, Capabilities: profile.Capabilities}
			if configured, ok := s.agentProfile(profile.HarnessID); ok {
				info.Profile = &configured
				if configured.Icon != "" {
					info.Icon = configured.Icon
				}
			}
			selected.Sessions[id] = info
		}
	}
	return selected
}

// Adapters report agent activity, not authoritative workspace/session commands.
// Bind events to the configured harness and owned session before persistence.
func (s *Server) onHarnessEvent(harnessID, sessionID string, e domain.Event) error {
	if e.Type == "quota.updated" && e.Quota != nil {
		s.recordQuotaPush(harnessID, *e.Quota)
		return nil
	}
	if e.SessionID == "" {
		return nil
	}
	if sessionID != "" && e.SessionID != sessionID {
		return errors.New("harness event belongs to another session")
	}
	if sessionID == "" {
		session, err := s.store.SessionRecord(e.SessionID)
		if err != nil {
			return err
		}
		if session.HarnessID != harnessID {
			return errors.New("harness event belongs to another harness")
		}
	}
	if e.Workspace != nil || e.Session != nil || e.Operation != nil || e.Queue != nil || e.HistoryTurnOrder != nil {
		return errors.New("harness event contains worker-owned mutation")
	}
	if e.Request != nil && e.Request.SessionID != "" && e.Request.SessionID != e.SessionID {
		return errors.New("request belongs to another session")
	}
	switch e.Type {
	case "session.title", "context.usage", "goal", "turn", "item.upsert", "item.delta", "prompt.suggestion", "request.open", "request.resolve", "plan", "plan.text", "runtime.lost", "work.upsert", "work.item":
	default:
		return errors.New("harness event cannot mutate worker-owned state")
	}
	if e.Work != nil {
		observed := *e.Work
		observed.Retired = false // runtime ownership is worker metadata, not adapter input
		e.Work = &observed
	}
	if err := s.onEvent(e); err != nil {
		return err
	}
	if e.Type == "turn" && e.Turn != nil && e.Turn.Status == domain.ExecutionFailed &&
		e.Turn.Failure != nil && e.Turn.Failure.Class == "auth" &&
		(e.Turn.Failure.Code == "authentication_failed" || e.Turn.Failure.Code == "401") {
		if rt := s.currentRuntime(e.SessionID); rt != nil {
			msg := strings.TrimSpace(e.Turn.Error)
			if msg == "" {
				msg = "账号登录已过期，请重新登录"
			}
			s.reportRuntimeSetup(e.SessionID, rt, &harness.SetupError{
				Issue:   domain.RuntimeAuthenticationExpired,
				Message: msg,
			})
		}
	}
	return nil
}

// The legacy root process record has one durable owner. Selecting a different
// default never reassigns that process to another adapter.
func (s *Server) loadCatalogOwner() error {
	path := filepath.Join(s.config.Directory, "catalog-owner")
	data, err := os.ReadFile(path)
	if err == nil {
		id := strings.TrimSpace(string(data))
		if id == "" || id == "." || id == ".." || filepath.Base(id) != id {
			return errors.New("invalid catalog owner record")
		}
		s.rootCatalogID = id
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	id := s.config.DefaultHarnessID
	if _, err := os.Stat(filepath.Join(s.config.Directory, "runtime-process.json")); err == nil {
		id = legacyCatalogHarnessID()
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	file, err := os.CreateTemp(s.config.Directory, "catalog-owner-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.WriteString(id + "\n")
	if writeErr == nil {
		writeErr = file.Sync()
	}
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	s.rootCatalogID = id
	return nil
}
