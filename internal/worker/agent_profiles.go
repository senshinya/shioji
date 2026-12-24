package worker

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/protocol"
)

const agentProfilesFile = "agent-profiles.json"

var agentProfileID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func (s *Server) agentProfile(id string) (domain.AgentProfile, bool) {
	s.runtimeMu.RLock()
	defer s.runtimeMu.RUnlock()
	profile, ok := s.agentProfiles[id]
	return profile, ok
}

// Keep an unsupported saved binding visible and editable. Never open it
// with a different provider or rewrite its original settings on startup.
type unavailableProfile struct {
	descriptor domain.HarnessDescriptor
	err        error
}

func (p unavailableProfile) Descriptor() domain.HarnessDescriptor { return p.descriptor }
func (p unavailableProfile) Start(context.Context, harness.StartOptions) (harness.Runtime, error) {
	return nil, p.err
}

func (s *Server) loadAgentProfiles() error {
	s.agentProfiles = map[string]domain.AgentProfile{}
	data, err := os.ReadFile(filepath.Join(s.config.Directory, agentProfilesFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(data) > 256<<10 {
		return errors.New("Agent 配置过大")
	}
	var profiles []domain.AgentProfile
	if err = json.Unmarshal(data, &profiles); err != nil {
		return err
	}
	for _, profile := range profiles {
		adapter, err := s.prepareAgentProfile(profile)
		if err != nil {
			if !agentProfileID.MatchString(profile.ID) || s.adapter(profile.ID) != nil {
				return err
			}
			adapter = unavailableProfile{domain.HarnessDescriptor{ID: profile.ID, Name: profile.Name}, err}
		} else {
			err = s.checkAgentProfileHome(profile.ID, false)
		}
		s.registerAgentProfile(profile, adapter)
		if err != nil {
			s.runtimeSettingErrors[profile.ID] = err
			s.catalogErrors[profile.ID] = err
			s.catalogStates[profile.ID] = catalogState{phase: domain.RuntimeUnavailable}
		}
	}
	return nil
}

func (s *Server) prepareAgentProfile(in domain.AgentProfile) (harness.Adapter, error) {
	if !agentProfileID.MatchString(in.ID) || in.Name == "" || len(in.Name) > 256 || strings.ContainsFunc(in.Name, unicode.IsControl) {
		return nil, errors.New("请输入有效的 Profile 名称")
	}
	if !domain.ValidProfileIcon(in.Icon) || in.Icon != "" && !domain.IsCustomAgent(in.HarnessID) {
		return nil, errors.New("此 Profile 的图标无效")
	}
	if s.adapter(in.ID) != nil {
		return nil, errors.New("Profile 标识已被使用")
	}
	return s.profileAdapter(in)
}

func (s *Server) profileAdapter(in domain.AgentProfile) (harness.Adapter, error) {
	provider := s.profileProviders[in.HarnessID]
	if provider == nil || !slices.Contains(provider.ProfileModes(), in.Mode) {
		return nil, errors.New("此 Agent 不支持所选登录方式")
	}
	if in.Executable != "" {
		installation, ok := provider.(harness.InstallationProvider)
		if !ok {
			return nil, harness.Unsupported("profile-executable")
		}
		configured, err := installation.WithExecutable(in.Executable)
		if err != nil {
			return nil, err
		}
		provider, ok = configured.(harness.AgentProfileProvider)
		if !ok {
			return nil, harness.Unsupported("agent-profile")
		}
	}
	return provider.WithAgentProfile(in.ID, in.Name, s.agentProfileHome(in.ID), in.Mode)
}

func (s *Server) agentProfileHome(id string) string {
	return filepath.Join(s.config.Directory, "agent-profiles", id)
}

func (s *Server) checkAgentProfileHome(id string, create bool) error {
	directory := s.agentProfileHome(id)
	for _, path := range []string{filepath.Dir(directory), directory} {
		if create {
			if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
		}
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
			return errors.New("设备上的 Profile 目录不可用")
		}
	}
	return nil
}

func (s *Server) registerAgentProfile(profile domain.AgentProfile, adapter harness.Adapter) {
	s.runtimeMu.Lock()
	defer s.runtimeMu.Unlock()
	s.agentProfiles[profile.ID] = profile
	s.adapters[profile.ID] = adapter
	s.adapterOrder = append(s.adapterOrder, profile.ID)
	s.catalogGates[profile.ID] = &sync.RWMutex{}
}

func (s *Server) writeAgentProfile(in domain.AgentProfile) error {
	s.runtimeMu.RLock()
	saved := make([]domain.AgentProfile, 0, len(s.agentProfiles)+1)
	for _, id := range s.adapterOrder {
		if profile, ok := s.agentProfiles[id]; ok {
			if profile.ID == in.ID {
				profile = in
			}
			saved = append(saved, profile)
		}
	}
	if _, exists := s.agentProfiles[in.ID]; !exists {
		saved = append(saved, in)
	}
	s.runtimeMu.RUnlock()
	data, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	if len(data) > 256<<10 {
		return errors.New("Agent 配置过大")
	}
	return writeDeviceFile(s.config.Directory, agentProfilesFile, data)
}

func (s *Server) writeAgentProfilesWithout(removeID string) error {
	s.runtimeMu.RLock()
	saved := make([]domain.AgentProfile, 0, len(s.agentProfiles))
	for _, id := range s.adapterOrder {
		if id == removeID {
			continue
		}
		if profile, ok := s.agentProfiles[id]; ok {
			saved = append(saved, profile)
		}
	}
	s.runtimeMu.RUnlock()
	data, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	return writeDeviceFile(s.config.Directory, agentProfilesFile, data)
}

func (s *Server) deleteAgentProfile(in protocol.ProfileDeleteInput) (protocol.AgentSetupResult, error) {
	id := strings.TrimSpace(in.ID)
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	if err := s.updateAdmission(); err != nil {
		return protocol.AgentSetupResult{}, err
	}
	_, managed := s.agentProfile(id)
	_, isSystem := s.systemAgentProfile(id)
	if !managed && !isSystem {
		return protocol.AgentSetupResult{}, errors.New("未找到指定的 Agent Profile")
	}
	s.signInMu.Lock()
	if signIn := s.signIns[id]; signIn != nil && signIn.status.Phase.Active() {
		s.signInMu.Unlock()
		return protocol.AgentSetupResult{}, errors.New("此 Profile 正在进行授权或安装，请先取消后再删除")
	}
	s.signInMu.Unlock()
	if s.store != nil {
		snap, err := s.store.Snapshot()
		if err != nil {
			return protocol.AgentSetupResult{}, err
		}
		for _, sess := range snap.Sessions {
			if sess.HarnessID == id && sess.Status.Active() {
				return protocol.AgentSetupResult{}, errors.New("此 Profile 仍有运行中的会话，请先停止相关会话后再删除")
			}
		}
	}
	if gate := s.catalogGate(id); gate != nil {
		// A catalog probe takes dispatchMu again to publish its result.
		if !gate.TryLock() {
			return protocol.AgentSetupResult{}, errCatalogRefreshing
		}
		defer gate.Unlock()
	}
	if isSystem {
		return s.deleteSystemAgentProfileLocked(id)
	}
	if err := s.writeAgentProfilesWithout(id); err != nil {
		return protocol.AgentSetupResult{}, err
	}
	s.runtimeMu.Lock()
	oldCatalog := s.catalogs[id]
	delete(s.agentProfiles, id)
	delete(s.adapters, id)
	s.adapterOrder = slices.DeleteFunc(s.adapterOrder, func(candidate string) bool { return candidate == id })
	delete(s.catalogGates, id)
	delete(s.catalogs, id)
	delete(s.catalogStates, id)
	s.readinessChangedLocked()
	delete(s.catalogErrors, id)
	delete(s.installations, id)
	delete(s.runtimeSettingErrors, id)
	delete(s.runtimeSettings, id)
	delete(s.runtimeOptions, id)
	s.runtimeMu.Unlock()
	s.signInMu.Lock()
	delete(s.signIns, id)
	s.signInMu.Unlock()
	s.quotaMu.Lock()
	delete(s.quotaEntries, id)
	s.quotaMu.Unlock()
	if oldCatalog != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = oldCatalog.Close(ctx)
		cancel()
	}
	if agentProfileID.MatchString(id) {
		_ = os.RemoveAll(s.agentProfileHome(id))
	}
	return s.agentSetupResult(), nil
}

// deleteSystemAgentProfileLocked removes a registered system Profile from Shioji
// without touching its native home directory or removing the underlying provider.
// Caller holds dispatchMu and catalogGate(id).
func (s *Server) deleteSystemAgentProfileLocked(id string) (protocol.AgentSetupResult, error) {
	s.runtimeMu.RLock()
	nextSystem := maps.Clone(s.systemAgentProfiles)
	delete(nextSystem, id)
	paths := maps.Clone(s.runtimeSettings)
	delete(paths, id)
	options := cloneRuntimeOptions(s.runtimeOptions)
	delete(options, id)
	// Always write a non-nil selected slice so restarting never falls back to
	// enabling every built-in Agent.
	nextSelected := make([]string, 0, len(nextSystem))
	if s.selectedHarnesses != nil {
		for _, selectedID := range s.selectedHarnesses {
			if selectedID != id {
				nextSelected = append(nextSelected, selectedID)
			}
		}
	} else {
		for _, candidate := range s.adapterOrder {
			if candidate == id {
				continue
			}
			if _, exists := nextSystem[candidate]; exists {
				nextSelected = append(nextSelected, candidate)
			}
		}
	}
	baseAdapter := s.baseAdapters[id]
	s.runtimeMu.RUnlock()

	if paths == nil {
		paths = map[string]string{}
	}
	settingsData, err := json.Marshal(runtimeSettingsDocument{Version: 1, Paths: paths, Selected: nextSelected, Options: options})
	if err != nil {
		return protocol.AgentSetupResult{}, err
	}
	if err := writeDeviceFile(s.config.Directory, "runtime-settings.json", settingsData); err != nil {
		return protocol.AgentSetupResult{}, err
	}
	if err := s.writeSystemAgentProfiles(nextSystem); err != nil {
		return protocol.AgentSetupResult{}, err
	}

	s.runtimeMu.Lock()
	oldCatalog := s.catalogs[id]
	if id == s.config.DefaultHarnessID && s.runtime == oldCatalog {
		s.runtime = nil
	}
	s.systemAgentProfiles = nextSystem
	s.systemAgentProfilesFilePresent = true
	s.selectedHarnesses = nextSelected
	s.runtimeSettings = paths
	s.runtimeOptions = options
	s.runtimeSettingsFilePresent = true
	if baseAdapter != nil {
		s.adapters[id] = baseAdapter
	}
	delete(s.catalogs, id)
	delete(s.catalogStates, id)
	s.readinessChangedLocked()
	delete(s.catalogErrors, id)
	delete(s.runtimeSettingErrors, id)
	s.runtimeMu.Unlock()

	s.signInMu.Lock()
	delete(s.signIns, id)
	s.signInMu.Unlock()
	s.quotaMu.Lock()
	delete(s.quotaEntries, id)
	if s.quotaWake != nil {
		close(s.quotaWake)
		s.quotaWake = make(chan struct{})
	}
	s.quotaMu.Unlock()

	if oldCatalog != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = oldCatalog.Close(ctx)
		cancel()
	}
	_ = os.Remove(filepath.Join(s.catalogDirectory(id), "runtime-process.json"))

	// Keep installation metadata up to date so "新增 Profile" can still detect
	// and manually re-add this built-in Agent later.
	if currentAdapter := s.adapter(id); currentAdapter != nil {
		s.refreshInstallation(id, currentAdapter)
	}
	s.wakeQueue()
	s.recoveryRefresh.Add(1)
	s.wakeRecovery()
	return s.agentSetupResult(), nil
}

func (s *Server) createAgentProfile(in domain.AgentProfile) (protocol.AgentSetupResult, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.PluginID = ""
	in.Disabled, in.Authorized = false, false
	custom := domain.IsCustomAgent(in.HarnessID)
	in.Executable = strings.TrimSpace(in.Executable)
	if !custom {
		in.Executable = ""
	}
	// Avoid holding dispatch while a new binary is probed. An idempotent
	// retry only needs the record already accepted by the owning worker.
	var candidate harness.Adapter
	if in.Executable != "" && s.adapter(in.ID) == nil {
		if err := s.updateAdmission(); err != nil {
			return protocol.AgentSetupResult{}, err
		}
		var err error
		candidate, err = s.prepareAgentProfile(in)
		if err != nil {
			return protocol.AgentSetupResult{}, err
		}
		if err = validateProfileExecutable(candidate, in.Executable); err != nil {
			return protocol.AgentSetupResult{}, err
		}
	}
	s.dispatchMu.Lock()
	if err := s.updateAdmission(); err != nil {
		s.dispatchMu.Unlock()
		return protocol.AgentSetupResult{}, err
	}
	if existing, ok := s.agentProfile(in.ID); ok {
		s.dispatchMu.Unlock()
		existing.PluginID = ""
		existing.Disabled, existing.Authorized = false, false
		if !custom {
			existing.Executable = ""
		}
		if existing != in {
			return protocol.AgentSetupResult{}, errors.New("Profile 标识已被使用")
		}
		return s.agentSetupResult(), nil
	}
	if !custom {
		in.Executable = s.runtimeSettings[in.HarnessID]
	} else if in.Executable != "" && candidate == nil {
		s.dispatchMu.Unlock()
		return protocol.AgentSetupResult{}, errors.New("Profile 已改变，请重新读取")
	}
	adapter := candidate
	var err error
	if adapter == nil {
		adapter, err = s.prepareAgentProfile(in)
	}
	if err == nil {
		err = s.checkAgentProfileHome(in.ID, true)
	}
	if err == nil {
		err = s.writeAgentProfile(in)
	}
	if err != nil {
		s.dispatchMu.Unlock()
		return protocol.AgentSetupResult{}, err
	}
	s.registerAgentProfile(in, adapter)
	s.dispatchMu.Unlock()
	// Creating a profile succeeds even while its native runtime awaits sign-in.
	_, _ = s.recheckRuntime(in.ID)
	s.runtimeMu.RLock()
	_, discovered := s.installations[in.ID]
	s.runtimeMu.RUnlock()
	if !discovered {
		s.refreshInstallation(in.ID, adapter)
	}
	return s.agentSetupResult(), nil
}

func (s *Server) changeProfileIcon(in protocol.ProfileIconInput) (protocol.AgentSetupResult, error) {
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	if err := s.updateAdmission(); err != nil {
		return protocol.AgentSetupResult{}, err
	}
	profile, ok := s.agentProfile(in.ID)
	if !ok || !domain.IsCustomAgent(profile.HarnessID) || !domain.ValidProfileIcon(in.Icon) {
		return protocol.AgentSetupResult{}, errors.New("此 Profile 的图标无效")
	}
	if profile.Icon != in.Previous && profile.Icon != in.Icon {
		return protocol.AgentSetupResult{}, errors.New("图标已被其他客户端修改，请重新读取")
	}
	if profile.Icon != in.Icon {
		profile.Icon = in.Icon
		if err := s.writeAgentProfile(profile); err != nil {
			return protocol.AgentSetupResult{}, err
		}
		s.runtimeMu.Lock()
		s.agentProfiles[in.ID] = profile
		s.runtimeMu.Unlock()
	}
	return s.agentSetupResult(), nil
}

func (s *Server) saveProfileMetadata(in protocol.ProfileMetadataInput) (domain.AgentProfile, error) {
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	if err := s.updateAdmission(); err != nil {
		return domain.AgentProfile{}, err
	}
	if len(in.SystemPrompt) > domain.MaxOrchestrationSystemPromptBytes {
		return domain.AgentProfile{}, errors.New("System prompt 超出 16 KiB 上限")
	}
	if len(in.UsageNotes) > domain.MaxOrchestrationUsageNotesBytes {
		return domain.AgentProfile{}, errors.New("适用场景说明超出 1 KiB 上限")
	}
	profile, ok := s.agentProfile(in.ID)
	if !ok {
		return domain.AgentProfile{}, errors.New("未找到指定的 Agent Profile")
	}
	profile.SystemPrompt = strings.TrimSpace(in.SystemPrompt)
	profile.UsageNotes = strings.TrimSpace(in.UsageNotes)
	if err := s.writeAgentProfile(profile); err != nil {
		return domain.AgentProfile{}, err
	}
	s.runtimeMu.Lock()
	s.agentProfiles[in.ID] = profile
	s.runtimeMu.Unlock()
	return profile, nil
}

// Publish a binding only after the adapter confirms the native authorization.
func (s *Server) bindAgentProfile(id string) error { return s.bindProfileSource(id, "") }
func (s *Server) bindProfileSource(id, pluginID string) error {
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	profile, managed := s.agentProfile(id)
	if !managed || profile.Authorized {
		return nil
	}
	profile.PluginID = pluginID
	profile.Authorized = true
	if err := s.writeAgentProfile(profile); err != nil {
		return err
	}
	s.runtimeMu.Lock()
	s.agentProfiles[id] = profile
	s.runtimeMu.Unlock()
	return nil
}

// Caller holds dispatchMu. Existing live sessions keep their owned runtime.
func (s *Server) setAgentProfileEnabled(profile domain.AgentProfile, enabled bool) (protocol.AgentSetupResult, error) {
	if profile.Disabled == enabled {
		profile.Disabled = !enabled
		if err := s.updateAdmission(); err != nil {
			return protocol.AgentSetupResult{}, err
		}
		if err := s.writeAgentProfile(profile); err != nil {
			return protocol.AgentSetupResult{}, err
		}
		s.runtimeMu.Lock()
		s.agentProfiles[profile.ID] = profile
		s.runtimeMu.Unlock()
		if enabled {
			s.dispatchMu.Unlock()
			_, _ = s.recheckRuntime(profile.ID)
			s.dispatchMu.Lock()
		}
		s.wakeQueue()
		s.wakeRecovery()
	}
	return s.agentSetupResult(), nil
}

func applyProfileBinding(info *domain.HarnessInfo) {
	if info.Profile == nil || !info.Profile.Authorized || info.Installation == nil {
		return
	}
	info.Installation.SignInMethods = nil
	info.Installation.SignInCommand = nil
	info.Installation.APISetup = false
	info.Installation.Guide = "此 Profile 已绑定账号或服务。请为新的账号或服务创建 Profile"
}

// Probe only an explicit user choice. A removed binary must not prevent
// loading the worker and editing the Profile again after a restart.
func validateProfileExecutable(adapter harness.Adapter, path string) error {
	if !filepath.IsAbs(path) || len(path) > 4096 || strings.ContainsAny(path, "\x00\r\n") {
		return errors.New("请输入所属设备上的绝对可执行文件路径")
	}
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 {
		return errors.New("所属设备上不存在可执行的普通文件")
	}
	probe, ok := adapter.(harness.InstallationProvider)
	if !ok || probe.Installation().Executable != path {
		return errors.New("所选可执行文件不可用或与此 Profile 不兼容")
	}
	return nil
}

func (s *Server) editAgentProfile(in protocol.ProfileEditInput) (protocol.AgentSetupResult, error) {
	profile, ok := s.agentProfile(in.ID)
	if !ok || !domain.IsCustomAgent(profile.HarnessID) {
		return protocol.AgentSetupResult{}, errors.New("未找到自定义 Profile")
	}
	next := profile
	next.Name, next.Executable = strings.TrimSpace(in.Name), strings.TrimSpace(in.Executable)
	next.UsageNotes, next.SystemPrompt = strings.TrimSpace(in.UsageNotes), strings.TrimSpace(in.SystemPrompt)
	if next.Name == "" || len(next.Name) > 256 || strings.ContainsFunc(next.Name, unicode.IsControl) {
		return protocol.AgentSetupResult{}, errors.New("请输入有效的 Profile 名称")
	}
	if len(next.SystemPrompt) > domain.MaxOrchestrationSystemPromptBytes || len(next.UsageNotes) > domain.MaxOrchestrationUsageNotesBytes {
		return protocol.AgentSetupResult{}, errors.New("编排系统提示词最多 16 KiB，适用场景说明最多 1 KiB")
	}
	prev := in.Previous
	if prev.ID != profile.ID || prev.Name != profile.Name || prev.Executable != profile.Executable || prev.SystemPrompt != profile.SystemPrompt || prev.UsageNotes != profile.UsageNotes {
		return protocol.AgentSetupResult{}, errors.New("Profile 已被其他客户端修改，请重新打开")
	}
	if err := s.updateAdmission(); err != nil {
		return protocol.AgentSetupResult{}, err
	}
	if err := s.checkAgentProfileHome(in.ID, false); err != nil {
		return protocol.AgentSetupResult{}, err
	}
	adapter, err := s.profileAdapter(next)
	if err != nil {
		return protocol.AgentSetupResult{}, err
	}
	if next.Executable != profile.Executable && next.Executable != "" {
		if err = validateProfileExecutable(adapter, next.Executable); err != nil {
			return protocol.AgentSetupResult{}, err
		}
	}
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	if err := s.updateAdmission(); err != nil {
		return protocol.AgentSetupResult{}, err
	}
	current, exists := s.agentProfile(in.ID)
	if !exists || current != profile {
		return protocol.AgentSetupResult{}, errors.New("Profile 已被其他客户端修改，请重新打开")
	}
	gate := s.catalogGate(in.ID)
	if !gate.TryLock() {
		return protocol.AgentSetupResult{}, errCatalogRefreshing
	}
	defer gate.Unlock()
	s.signInMu.Lock()
	op := s.signIns[in.ID]
	active := op != nil && op.status.Phase.Active()
	s.signInMu.Unlock()
	if active {
		return protocol.AgentSetupResult{}, errors.New("请在授权或安装结束后再编辑 Profile")
	}
	adapter, err = s.applyRuntimeOptions(in.ID, adapter, nil)
	if err != nil {
		return protocol.AgentSetupResult{}, err
	}
	if err = s.writeAgentProfile(next); err != nil {
		return protocol.AgentSetupResult{}, err
	}
	s.runtimeMu.Lock()
	s.agentProfiles[in.ID] = next
	s.adapters[in.ID] = adapter
	s.runtimeMu.Unlock()
	if next.Executable != profile.Executable {
		if err = s.markCatalogRefreshing(in.ID, ""); err != nil {
			return protocol.AgentSetupResult{}, err
		}
		ctx, cancel := context.WithTimeout(s.ctx, 20*time.Second)
		defer cancel()
		_, _ = s.startCatalogOutsideDispatch(ctx, in.ID, false, "", true)
		s.wakeQueue()
		s.recoveryRefresh.Add(1)
		s.wakeRecovery()
	}
	return s.agentSetupResult(), nil
}
