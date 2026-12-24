package ui

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/ui/assets"
)

type deviceProfileEditor struct {
	key, device                                string
	draft                                      domain.AgentProfile
	info                                       domain.HarnessInfo
	request                                    domain.AgentProfile
	auth                                       runtimeOptionDraft
	method                                     domain.SignInMethod
	agentChoice                                string
	working                                    bool
	modelRequest                               uint64
	loadingModels                              bool
	models                                     []domain.Model
	hiddenModels                               []string
	modelError, modelEndpoint, modelCredential string
	apiDrafts                                  map[string]runtimeOptionDraft
	executableDrafts                           map[string]string
	editing                                    bool
	installRequested                           bool
	confirmDelete                              bool
	seenSignIn                                 string
	systemProbeID                              string
	systemProbing                              bool
	systemProbe                                *domain.HarnessInfo
	systemProbeError                           string
	error                                      string
}

func profileModeLabel(mode domain.AgentProfileMode) string {
	switch mode {
	case domain.AgentProfileSystem:
		return "系统配置"
	case domain.AgentProfileAPI:
		return "自定义 API"
	default:
		return "账号授权"
	}
}

func deviceProfileProviders(e *deviceAgentEditor) []domain.HarnessInfo {
	return deviceProfileProvidersFor(e, e.workerMinor)
}

func deviceProfileProvidersFor(e *deviceAgentEditor, workerMinor int) []domain.HarnessInfo {
	var agents []domain.HarnessInfo
	custom := false
	for _, info := range e.catalog {
		install := info.Installation
		if info.IsCustomProfileProvider() {
			custom = custom || slices.Contains(info.ProfileModes, domain.AgentProfileAPI)
			continue
		}
		if info.Profile != nil || install == nil || install.Issue == domain.RuntimeMissing && !install.AutoInstall || install.Issue == domain.RuntimeIncompatible {
			continue
		}
		var modes []domain.AgentProfileMode
		if workerMinor >= protocol.SystemProfileLifecycleMinor && !info.SystemProfile {
			modes = append(modes, domain.AgentProfileSystem)
		}
		for _, mode := range info.ProfileModes {
			if mode == domain.AgentProfileAPI && install.APISetup || mode == domain.AgentProfileAccount && len(profileSignInMethods(info)) != 0 {
				modes = append(modes, mode)
			}
		}
		if len(modes) != 0 {
			info.ProfileModes = modes
			agents = append(agents, info)
		}
	}
	if custom {
		agents = append(agents, domain.HarnessInfo{ID: customProfileChoice, Name: "自定义", Icon: "profile-sliders", ProfileModes: []domain.AgentProfileMode{domain.AgentProfileAPI}})
	}
	return agents
}

func profileModelsPending(info domain.HarnessInfo) bool {
	return info.Profile != nil && info.Profile.Authorized && info.State == domain.RuntimeUnavailable &&
		accountAuthenticated(info.Account) && (info.Installation == nil || info.Installation.Issue == "" || info.Installation.Issue == domain.RuntimeUnavailableIssue)
}

func (v *View) canContinueDeviceProfile(key string, info domain.HarnessInfo) bool {
	if info.Profile == nil || info.Installation == nil {
		return false
	}
	if info.Profile.Authorized {
		return info.CanRepairRuntime() || info.Configured && profileModelsPending(info)
	}
	if domain.IsCustomAgent(info.Profile.HarnessID) {
		return true
	}
	if info.Installation.Issue == domain.RuntimeMissing && !info.Installation.AutoInstall || info.Installation.Issue == domain.RuntimeIncompatible {
		return false
	}
	if info.Profile.Mode == domain.AgentProfileAPI {
		return slices.Contains(v.agentSignInMethods(key, info), domain.SignInAPI)
	}
	return len(profileSignInMethods(info)) != 0
}

func (v *View) openDeviceProfile(key string, info *domain.HarnessInfo) {
	p := &deviceProfileEditor{key: key, device: v.signInDevice(key)}
	if info != nil && info.Profile != nil {
		p.draft, p.info = *info.Profile, *info
		if op := v.agentSignIn(key, info.ID); info.Profile.Authorized && op != nil && op.status.Phase == domain.SignInCompleted {
			p.seenSignIn = op.status.ID
		}
	}
	v.deviceProfile = p
}

func (p *deviceProfileEditor) selectAgent(info domain.HarnessInfo) {
	p.apiDrafts = nil
	p.executableDrafts = nil
	p.models, p.hiddenModels = nil, nil
	p.modelRequest++
	p.loadingModels = false
	p.modelError = ""
	p.systemProbeID = ""
	p.systemProbing = false
	p.systemProbe = nil
	p.systemProbeError = ""
	p.draft = domain.AgentProfile{HarnessID: info.ID, Mode: info.ProfileModes[0]}
	if info.ID == customProfileChoice {
		p.draft.HarnessID, p.draft.Icon = domain.AgentResponses, assets.DefaultProfileIcon
	}
	p.auth = runtimeOptionDraft{}
	p.method, p.error = "", ""
}

func (v *View) syncDeviceProfile() {
	p := v.deviceProfile
	if p != nil && (!v.devices || v.deviceSelected != p.key || v.deviceTab != "agents" || v.signInDevice(p.key) != p.device) {
		v.closeDeviceProfile(p)
	}
}

func (v *View) closeDeviceProfile(p *deviceProfileEditor) {
	if op := v.agentSignIns[p.device+"/"+p.info.ID]; op != nil && op.status.Phase.Active() {
		// Keep polling an explicit operation after leaving the device page.
		// A challenge arriving later is available when the profile is reopened.
		op.autoOpen = false
	}
	p.auth = runtimeOptionDraft{}
	delete(v.menuOpen, "profile-method:"+p.key)
	delete(v.menuOpen, "profile-agent:"+p.key)
	delete(v.menuOpen, "profile-icon:"+p.key)
	p.models, p.apiDrafts, p.modelCredential = nil, nil, ""
	if v.deviceProfile == p {
		v.deviceProfile = nil
	}
}

func (v *View) returnFromDeviceProfile(e *deviceAgentEditor, p *deviceProfileEditor) {
	if p.info.ID != "" {
		e.profileAnchor, e.revealProfile = p.info.ID, true
	} else {
		e.focusProfileEntry = true
	}
	v.closeDeviceProfile(p)
}

func (v *View) deleteDeviceProfile(key string, state *app.DeviceState, e *deviceAgentEditor, info domain.HarnessInfo, p *deviceProfileEditor) {
	if e.busy || (p != nil && p.working) {
		return
	}
	e.busy = true
	e.error = ""
	if p != nil {
		p.working = true
		p.error = ""
	}
	if !v.do(app.Job{
		ConnectionID: key,
		Method:       "runtime.profile.delete",
		Input:        protocol.ProfileDeleteInput{ID: info.ID},
		Apply: func(m *app.Model, b json.RawMessage, err error) {
			defer func() {
				v.bump(v.signals().devicesRev)
				v.Sync()
			}()
			e.busy = false
			if p != nil {
				p.working = false
			}
			current := m.DeviceStates[key]
			if current == nil || current.ConnectionEpoch != e.epoch {
				return
			}
			if err != nil {
				if p != nil {
					p.error = err.Error()
					p.confirmDelete = false
				} else {
					e.error = err.Error()
					e.deletingProfileID = ""
				}
				return
			}
			var result protocol.AgentSetupResult
			if err = json.Unmarshal(b, &result); err != nil {
				msg := "设备返回的删除结果无效"
				if p != nil {
					p.error = msg
				} else {
					e.error = msg
				}
				return
			}
			next := agentEditor(result.Catalog)
			e.catalog, e.paths, e.options, e.optionSupport = next.catalog, next.paths, next.options, next.optionSupport
			e.deletingProfileID = ""
			if e.pageID == info.ID {
				e.pageID = ""
			}
			if e.openID == info.ID {
				e.openID = ""
			}
			if p != nil {
				v.closeDeviceProfile(p)
			}
			current.Readiness = result.Readiness
			m.RefreshDevices()
		},
	}) {
		e.busy = false
		if p != nil {
			p.working = false
			p.error = "设备操作繁忙，请重试"
		} else {
			e.error = "设备操作繁忙，请重试"
		}
	}
}

func (v *View) deviceProfileEntry(key string, state *app.DeviceState, e *deviceAgentEditor) {
	if state.WorkerMinor < protocol.AgentProfileMinor {
		return
	}
	agents := deviceProfileProvidersFor(e, state.WorkerMinor)
	if len(agents) == 0 {
		return
	}
	button := deviceTabAction("新增 Profile").Disabled(!state.Connected || e.busy || e.loading || v.Controller == nil)
	if e.focusProfileEntry {
		e.focusProfileEntry = false
		button.AutoFocus()
	}
	button.OnClick(func() {
		e.profileAnchor = ""
		v.openDeviceProfile(key, nil)
		v.bump(v.signals().devicesRev)
		v.Sync()
	})
}

func (v *View) probeDeviceSystemProfile(key string, state *app.DeviceState, p *deviceProfileEditor, harnessID string) {
	if p == nil || harnessID == "" || !state.Connected || state.WorkerMinor < protocol.SystemProfileLifecycleMinor || v.Controller == nil {
		return
	}
	if p.systemProbeID == harnessID {
		return
	}
	p.systemProbeID = harnessID
	p.systemProbing = true
	p.systemProbe = nil
	p.systemProbeError = ""
	epoch := state.ConnectionEpoch
	if !v.do(app.Job{
		ConnectionID: key,
		Method:       "runtime.profile.probe_system",
		Input:        protocol.SystemProfileInput{HarnessID: harnessID},
		Apply: func(m *app.Model, data json.RawMessage, err error) {
			defer func() {
				v.bump(v.signals().devicesRev)
				v.Sync()
			}()
			if p.systemProbeID != harnessID {
				return
			}
			p.systemProbing = false
			current := m.DeviceStates[key]
			if current == nil || current.ConnectionEpoch != epoch || m.ConnectionDeviceID(key) != p.device {
				p.systemProbeID = ""
				return
			}
			if err != nil {
				p.systemProbeError = err.Error()
				return
			}
			var info domain.HarnessInfo
			if err := json.Unmarshal(data, &info); err != nil || info.ID != harnessID {
				p.systemProbeError = "设备返回的检测结果无效"
				return
			}
			p.systemProbe = &info
		},
	}) {
		p.systemProbing = false
		p.systemProbeError = "设备操作繁忙，请重试"
	}
}

func (v *View) addDeviceSystemProfile(key string, state *app.DeviceState, e *deviceAgentEditor, p *deviceProfileEditor) {
	harnessID, epoch := strings.TrimSpace(p.draft.HarnessID), state.ConnectionEpoch
	if harnessID == "" {
		p.error = "请先选择 Agent"
		return
	}
	p.working = true
	p.error = ""
	if !v.do(app.Job{
		ConnectionID: key,
		Method:       "runtime.profile.add_system",
		Input:        protocol.SystemProfileInput{HarnessID: harnessID},
		Apply: func(m *app.Model, data json.RawMessage, err error) {
			defer func() {
				v.bump(v.signals().devicesRev, v.signals().overlayRev)
				v.Sync()
			}()
			p.working = false
			current := m.DeviceStates[key]
			if current == nil || current.ConnectionEpoch != epoch || m.ConnectionDeviceID(key) != p.device {
				p.error = "添加结果待确认，连接恢复后可重试"
				return
			}
			var result protocol.AgentSetupResult
			if err == nil {
				err = json.Unmarshal(data, &result)
			}
			if err != nil {
				p.error = err.Error()
				return
			}
			if !result.Ready {
				p.error = result.Error
				return
			}
			e.applyDeviceProfileCatalog(m, current, result)
			idx := slices.IndexFunc(result.Catalog, func(info domain.HarnessInfo) bool {
				return info.ID == harnessID && info.HasExplicitSystemProfile()
			})
			if idx < 0 {
				p.error = "设备未返回已添加的系统配置"
				return
			}
			added := result.Catalog[idx]
			if added.State == domain.RuntimeReady {
				v.pathNotice = devicePathNotice{text: "Profile「" + added.Name + "」已就绪", at: migrationNow()}
				e.profileAnchor, e.revealProfile = added.ID, true
				v.closeDeviceProfile(p)
				return
			}
			// Continue only for the same editor, device, and explicitly requested action.
			if v.deviceProfile != p || !v.devices || v.deviceSelected != key || v.deviceTab != "agents" || !current.Connected {
				return
			}
			install := added.Installation
			canLogin := !accountAuthenticated(added.Account) && len(profileSignInMethods(added)) > 0
			if canLogin && (install.Issue == domain.RuntimeSignInRequired ||
				install.Issue == domain.RuntimeMissing && install.AutoInstall && p.installRequested) {
				p.info = added
				p.installRequested = install.Issue == domain.RuntimeMissing
				v.connectDeviceProfile(p)
				return
			}
			if added.CanRepairRuntime() && p.installRequested {
				p.info = added
				v.startAgentRuntimeRepair(key, e, added)
				return
			}
			// Other configuration issues still need the general page.
			v.closeDeviceProfile(p)
			e.edit(added)
			e.tab = "常规"
			e.pageID = added.ID
		},
	}) {
		p.working = false
		p.error = "设备操作繁忙，请重试"
	}
}

func (v *View) submitDeviceProfile(key string, state *app.DeviceState, e *deviceAgentEditor, p *deviceProfileEditor) {
	p.error = ""
	if p.draft.Mode == domain.AgentProfileSystem && p.info.ID == "" {
		p.installRequested = p.autoInstallRuntime(e) && p.needsRuntime(e)
		v.addDeviceSystemProfile(key, state, e, p)
		return
	}
	if p.info.CanRepairRuntime() {
		p.installRequested = true
		v.beginAgentSignIn(key, nil, protocol.SignInInput{HarnessID: p.info.ID, Method: domain.SignInAPI,
			API: &domain.APIConfiguration{InstallRuntime: true}}, true)
		return
	}
	if p.info.Profile != nil && p.info.Profile.Authorized {
		v.refreshDeviceProfileModels(key, state, e, p)
		return
	}
	keyOnly := p.info.Installation != nil && p.info.Installation.APIKeyOnly
	for _, info := range e.catalog {
		if info.ID == p.draft.HarnessID && info.Installation != nil && info.Installation.APIKeyOnly {
			keyOnly = true
			break
		}
	}
	if keyOnly && p.auth.pluginID == "" && strings.TrimSpace(p.auth.apiCredential) == "" {
		p.error = "请输入 API Key"
		return
	}
	if p.draft.Mode == domain.AgentProfileAPI && !keyOnly && !domain.IsCustomAgent(p.draft.HarnessID) && strings.TrimSpace(p.auth.apiEndpoint) == "" {
		p.error = "请输入 API 地址"
		return
	}
	if domain.IsCustomAgent(p.draft.HarnessID) && p.auth.pluginID == "" {
		if strings.TrimSpace(p.auth.apiEndpoint) == "" {
			p.error = "请输入 API 地址"
			return
		}
		if strings.TrimSpace(p.auth.apiCredential) == "" {
			p.error = "请输入 API Key"
			return
		}
	}
	if p.info.ID == "" && strings.TrimSpace(p.draft.HarnessID) == "" {
		p.error = "请先选择 Agent"
		return
	}
	p.installRequested = (domain.IsCustomAgent(p.draft.HarnessID) || p.autoInstallRuntime(e)) && p.needsRuntime(e)
	if p.draft.HarnessID == domain.AgentResponses && strings.TrimSpace(p.draft.Executable) != "" {
		p.installRequested = false
	}
	if p.info.ID != "" {
		v.connectDeviceProfile(p)
		return
	}
	draft := p.draft
	draft.Name = strings.TrimSpace(draft.Name)
	draft.Executable = strings.TrimSpace(draft.Executable)
	if keyOnly {
		draft.Name = draft.HarnessID
	}
	if draft.Name == "" || len(draft.Name) > 256 || strings.ContainsFunc(draft.Name, unicode.IsControl) {
		p.error = "请输入有效的 Profile 名称"
		return
	}
	firstAttempt := p.request.ID == ""
	if firstAttempt {
		draft.ID = domain.NewID()
		p.request = draft
	}
	v.createDeviceProfile(key, state, e, p, firstAttempt)
}

func (v *View) createDeviceProfile(key string, state *app.DeviceState, e *deviceAgentEditor, p *deviceProfileEditor, firstAttempt bool) {
	request, epoch := p.request, state.ConnectionEpoch
	p.working = true
	v.bump(v.signals().devicesRev)
	if !v.do(app.Job{ConnectionID: key, Method: "runtime.profile.create", Input: request, Apply: func(m *app.Model, data json.RawMessage, err error) {
		defer func() {
			v.bump(v.signals().devicesRev)
			v.Sync()
		}()
		p.working = false
		current := m.DeviceStates[key]
		if current == nil || current.ConnectionEpoch != epoch || m.ConnectionDeviceID(key) != p.device {
			p.error = "创建结果待确认，连接恢复后可重试"
			return
		}
		var result protocol.AgentSetupResult
		if err == nil {
			err = json.Unmarshal(data, &result)
		}
		if err != nil {
			var remote *protocol.RemoteError
			if errors.As(err, &remote) {
				if firstAttempt {
					p.request = domain.AgentProfile{}
				}
				p.error = remote.Message
			} else {
				p.error = "创建结果待确认，重试会核对同一个 Profile"
			}
			return
		}
		if !result.Ready {
			if firstAttempt {
				p.request = domain.AgentProfile{}
			}
			p.error = result.Error
			return
		}
		e.applyDeviceProfileCatalog(m, current, result)
		i := slices.IndexFunc(result.Catalog, func(info domain.HarnessInfo) bool {
			a := info.Profile
			return info.ID == request.ID && a != nil && a.ID == request.ID &&
				a.Name == request.Name && (request.Executable == "" || a.Executable == request.Executable) && a.Mode == request.Mode && a.HarnessID == request.HarnessID
		})
		if i < 0 {
			p.error = "设备未返回新建的 Profile，重试会核对同一个 Profile"
			return
		}
		p.info, p.draft = result.Catalog[i], request
		if v.deviceProfile == p && v.devices && v.deviceSelected == key && v.deviceTab == "agents" && current.Connected {
			v.connectDeviceProfile(p)
		}
	}}) {
		p.working = false
		if firstAttempt {
			p.request = domain.AgentProfile{}
		}
		p.error = "设备操作繁忙，请重试"
	}
}

func profileSignInMethods(info domain.HarnessInfo) []domain.SignInMethod {
	var methods []domain.SignInMethod
	if info.Installation != nil {
		for _, method := range info.Installation.SignInMethods {
			switch method {
			case domain.SignInBrowser, domain.SignInDeviceCode:
				methods = append(methods, method)
			}
		}
	}
	return methods
}

func (v *View) connectDeviceProfile(p *deviceProfileEditor) {
	info := p.info
	if !info.HasExplicitSystemProfile() && (info.Profile == nil || info.Profile.Authorized) {
		return
	}
	in := protocol.SignInInput{HarnessID: info.ID}
	if p.draft.Mode == domain.AgentProfileAPI {
		if methods := v.agentSignInMethods(p.key, info); !slices.Contains(methods, domain.SignInAPI) && !domain.IsCustomAgent(p.draft.HarnessID) {
			p.error = "此 Profile 当前无法连接 API，请检查设备的 Agent"
			return
		}
		in.Method = domain.SignInAPI
		in.API = p.profileAPI()
	} else {
		in.Method = agentSignInMethod(p.key, &deviceAgentEditor{signInMethod: p.method}, profileSignInMethods(info))
		if in.Method == "" {
			p.error = "此 Profile 当前没有可用的授权方式，请检查设备的 Agent"
			return
		}
	}
	// A Profile already has its own saved adapter configuration on the worker.
	v.beginAgentSignIn(p.key, nil, in, p.draft.Mode == domain.AgentProfileAPI)
}

func (v *View) syncDeviceProfileSetup(state *app.DeviceState, e *deviceAgentEditor, p *deviceProfileEditor) {
	if p.editing {
		return
	}
	if p.info.ID == "" {
		return
	}
	if op := v.agentSignIn(p.key, p.info.ID); op != nil && op.status.Phase == domain.SignInCompleted && p.seenSignIn != op.status.ID {
		p.seenSignIn = op.status.ID
		info := op.status.Profile
		system := p.info.HasExplicitSystemProfile()
		if info != nil && info.ID == p.info.ID && (system && info.Profile == nil || !system && info.Profile != nil && info.Profile.ID == p.info.ID && info.Profile.Authorized) {
			if !system && domain.IsCustomAgent(p.draft.HarnessID) {
				v.Model.ApplyProfileModelChoices(p.device, info.ID, p.modelChoices(), p.profileAPI().Model)
			}
			updated := *info
			updated.SystemProfile = system
			e.refresh([]domain.HarnessInfo{updated})
			for i, previous := range state.Readiness.Harnesses {
				if previous.ID == info.ID {
					state.Readiness.Harnesses[i] = updated
					state.Readiness.Harnesses[i].Configured = previous.Configured
					break
				}
			}
			v.Model.RefreshDevices()
			if system {
				if updated.State == domain.RuntimeReady {
					v.pathNotice = devicePathNotice{text: "Profile「" + updated.Name + "」已就绪", at: migrationNow()}
					v.returnFromDeviceProfile(e, p)
				} else {
					v.closeDeviceProfile(p)
					e.edit(updated)
					e.tab, e.pageID = "常规", updated.ID
				}
				return
			}
		} else {
			p.error = "设备未确认此 Profile 已接入，请重新检测"
		}
	}

	if p.info.Profile == nil {
		v.syncProfileInstallation(p)
		return
	}
	// The owning device can publish a binding without this client's receipt.
	// Never regress a confirmed binding while a catalog refresh is in flight.
	if i := slices.IndexFunc(e.catalog, func(info domain.HarnessInfo) bool { return info.ID == p.info.ID }); i >= 0 {
		current := e.catalog[i]
		if current.Profile != nil && (!p.info.Profile.Authorized || current.Profile.Authorized) {
			if current.Profile.Authorized && !p.info.Profile.Authorized {
				p.auth, p.error = runtimeOptionDraft{}, ""
			}
			p.info = current
		}
	}
	if state.Connected && p.info.Profile.Authorized && p.info.State == domain.RuntimeReady {
		v.pathNotice = devicePathNotice{text: "Profile「" + p.info.Name + "」已就绪", at: migrationNow()}
		v.returnFromDeviceProfile(e, p)
	}
	v.syncProfileInstallation(p)
}

// A challenge or API verification confirms installation even if the user
// cancels authorization. The device catalog may still predate this operation.
func (v *View) syncProfileInstallation(p *deviceProfileEditor) {
	op := v.agentSignIn(p.key, p.info.ID)
	if op == nil || p.info.Installation == nil || p.info.Installation.Issue != domain.RuntimeMissing || p.info.CanRepairRuntime() {
		return
	}
	if op.status.Phase == domain.SignInWaiting || op.status.Setup != nil && op.status.Setup.Phase == "verifying" {
		installation := *p.info.Installation
		installation.Issue = domain.RuntimeSignInRequired
		p.info.Installation = &installation
		p.installRequested = false
	}
}

func (v *View) refreshDeviceProfileModels(key string, state *app.DeviceState, e *deviceAgentEditor, p *deviceProfileEditor) {
	p.working = true
	v.bump(v.signals().devicesRev)
	epoch, id := state.ConnectionEpoch, p.info.ID
	if !v.do(app.Job{ConnectionID: key, Method: "runtime.check", Input: protocol.RuntimeConfiguration{HarnessID: id}, Apply: func(m *app.Model, data json.RawMessage, err error) {
		defer func() {
			v.bump(v.signals().devicesRev, v.signals().overlayRev)
			v.Sync()
		}()
		p.working = false
		current := m.DeviceStates[key]
		if current == nil || current.ConnectionEpoch != epoch || m.ConnectionDeviceID(key) != p.device {
			p.error = "连接已变化，请重新检测模型"
			return
		}
		var ready domain.Readiness
		if err == nil {
			err = json.Unmarshal(data, &ready)
		}
		if err != nil {
			p.error = err.Error()
			return
		}
		i := slices.IndexFunc(ready.Harnesses, func(info domain.HarnessInfo) bool { return info.ID == id })
		if i < 0 {
			p.error = "设备未返回模型状态，请确认此 Profile 已启用"
			return
		}
		ready.Sessions = current.Readiness.Sessions
		current.Readiness, p.info = ready, ready.Harnesses[i]
		e.refresh([]domain.HarnessInfo{p.info})
		m.RefreshDevices()
		if v.deviceProfile == p && p.info.State == domain.RuntimeReady {
			v.pathNotice = devicePathNotice{text: "Profile「" + p.info.Name + "」已就绪", at: migrationNow()}
			v.returnFromDeviceProfile(e, p)
		}
	}}) {
		p.working = false
		p.error = "设备操作繁忙，请重试"
		v.bump(v.signals().devicesRev)
	}
}

func (v *View) setDeviceProfileEnabled(key string, e *deviceAgentEditor, id string, enabled bool) {
	e.busy, e.error = true, ""
	v.bump(v.signals().devicesRev)
	if !v.do(app.Job{ConnectionID: key, Method: "runtime.agent.selection", Input: protocol.RuntimeAgentSelection{HarnessID: id, Enabled: &enabled}, Apply: func(m *app.Model, data json.RawMessage, err error) {
		defer func() {
			v.bump(v.signals().devicesRev)
			v.Sync()
		}()
		e.busy = false
		state := m.DeviceStates[key]
		if state == nil || state.ConnectionEpoch != e.epoch {
			return
		}
		var result protocol.AgentSetupResult
		if err == nil {
			err = json.Unmarshal(data, &result)
		}
		if err == nil && !result.Ready {
			err = errors.New(result.Error)
		}
		if err != nil {
			e.error = err.Error()
			return
		}
		e.applyDeviceProfileCatalog(m, state, result)
	}}) {
		e.busy = false
		e.error = "设备操作繁忙，请重试"
	}
}

func (e *deviceAgentEditor) applyDeviceProfileCatalog(m *app.Model, state *app.DeviceState, result protocol.AgentSetupResult) {
	next := agentEditor(result.Catalog)
	e.catalog, e.paths, e.options, e.optionSupport = next.catalog, next.paths, next.options, next.optionSupport
	result.Readiness.Sessions = state.Readiness.Sessions
	state.Readiness = result.Readiness
	m.RefreshDevices()
}
