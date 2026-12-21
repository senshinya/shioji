package app

import (
	"errors"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"slices"
	"strings"
	"time"
)

type RecentHarnessConfig struct {
	Config    domain.RunConfig `json:"config"`
	UpdatedAt time.Time        `json:"updatedAt,omitempty"`
}

func (m *Model) sessionByID(id string) (domain.Session, bool) {
	if id == "" {
		return domain.Session{}, false
	}
	var found domain.Session
	ok := false
	for _, s := range m.Snapshot.Sessions {
		if s.ID == id {
			found, ok = s, true
			break
		}
	}
	if d, hasDetail := m.Details[id]; hasDetail && d.Session.ID == id {
		if !ok || d.Session.Revision > found.Revision {
			found, ok = d.Session, true
		}
	}
	return found, ok
}

func (m *Model) deviceReadinessAndMinor(workspaceID string) (domain.Readiness, int) {
	ready, minor := m.Readiness, m.WorkerMinor
	if state := m.DeviceStates[m.WorkspaceConnection(workspaceID)]; state != nil {
		ready, minor = state.Readiness, state.WorkerMinor
	}
	return ready, minor
}

func (m *Model) workspaceArchived(workspaceID string) bool {
	for _, w := range m.Snapshot.Workspaces {
		if w.ID == workspaceID {
			return w.Archived
		}
	}
	return false
}

func (m *Model) sessionCanCarrySwitchDraft(s domain.Session) bool {
	if s.ID == "" {
		return false
	}
	_, minor := m.deviceReadinessAndMinor(s.WorkspaceID)
	if minor < protocol.SessionHarnessSwitchMinor {
		return false
	}
	if s.Archived || s.ReadOnlyHistory() || m.workspaceArchived(s.WorkspaceID) {
		return false
	}
	if m.ActiveQueueEdit(s.ID).ID != "" {
		return false
	}
	// New workers can wait for an idle boundary without discarding the draft.
	return minor >= protocol.QueuedHarnessSwitchMinor || !m.handoffBlocked(s)
}

func (m *Model) handoffBlocked(s domain.Session) bool {
	if s.Status.Active() || s.Status == domain.ExecutionUnknown || s.ExecutionGuard != "" || s.Goal.Active() {
		return true
	}
	if d, ok := m.Details[s.ID]; ok {
		if len(d.Queue.Items) > 0 {
			return true
		}
		for _, req := range d.Requests {
			if req.State.AwaitingResolution() {
				return true
			}
		}
		for _, w := range d.Works {
			if w.Active() && (w.OriginRef == "" || w.OriginRef == s.ThreadID) {
				return true
			}
		}
	}
	for _, req := range m.Snapshot.PendingRequests {
		if req.SessionID == s.ID && req.State.AwaitingResolution() {
			return true
		}
	}
	return false
}

func (m *Model) sessionDraftHarness(s domain.Session) string {
	if input, ok := m.editingQueueInput(s.ID); ok && input.HarnessID != "" {
		return input.HarnessID
	}
	d := m.sessionConfigDrafts[s.ID]
	if d.HarnessID == nil || *d.HarnessID == "" || *d.HarnessID == s.HarnessID {
		return s.HarnessID
	}
	if !m.sessionCanCarrySwitchDraft(s) {
		return s.HarnessID
	}
	return *d.HarnessID
}

func (m *Model) SessionHarnessID(s domain.Session) string {
	return m.sessionDraftHarness(s)
}

func (m *Model) PendingSessionHarness(id string) string {
	s, ok := m.sessionByID(id)
	if !ok {
		return ""
	}
	if h := m.sessionDraftHarness(s); h != s.HarnessID {
		return h
	}
	return ""
}

func (m *Model) SwitchableHarnesses(sessionID string) []domain.HarnessInfo {
	if sessionID == "" {
		return m.Readiness.Harnesses
	}
	s, ok := m.sessionByID(sessionID)
	if !ok || !m.sessionCanCarrySwitchDraft(s) {
		return nil
	}
	ready, _ := m.deviceReadinessAndMinor(s.WorkspaceID)
	var out []domain.HarnessInfo
	for _, h := range ready.Harnesses {
		if h.ID == s.HarnessID || h.Capabilities.AcceptsHandoff {
			out = append(out, h)
		}
	}
	return out
}

func (m *Model) SessionHarnessMissing(sessionID string) bool {
	if sessionID == "" || !m.Connected {
		return false
	}
	s, ok := m.sessionByID(sessionID)
	if !ok {
		return false
	}
	harnessID := m.sessionDraftHarness(s)
	if harnessID == "" {
		return false
	}
	ready, _ := m.deviceReadinessAndMinor(s.WorkspaceID)
	if len(ready.Harnesses) == 0 || ready.State == domain.RuntimeRefreshing {
		return false
	}
	_, exists := ready.ForHarness(harnessID)
	return !exists
}

func (m *Model) CanSwitchSessionHarness(sessionID string) bool {
	if sessionID == "" {
		return len(m.Readiness.Harnesses) > 1
	}
	s, ok := m.sessionByID(sessionID)
	if !ok {
		return false
	}
	for _, h := range m.SwitchableHarnesses(sessionID) {
		if h.ID != s.HarnessID {
			return true
		}
	}
	return false
}

func (m *Model) CanSwitchHarness() bool {
	return m.CanSwitchSessionHarness(m.SessionID)
}

func (m *Model) HarnessID() string {
	if m.SessionID != "" {
		if s, ok := m.sessionByID(m.SessionID); ok && s.HarnessID != "" {
			return m.sessionDraftHarness(s)
		}
	}
	m.initializeHomeDefaults()
	if selected := m.HomeHarnesses[m.WorkspaceID]; selected != "" {
		return selected
	}
	return m.Readiness.HarnessID
}

// Delegated child sessions are spawned by an agent (often with narrower
// permissions or a task-specific harness/model) and must not pollute the
// user's recent harness, model, or permission defaults.
func sessionContributesRecentConfig(s domain.Session) bool {
	return !s.Lineage.IsDelegated()
}

// Snapshots retain the worker's insertion order; metadata updates replace a
// session in place. Sidebar order and local edits to old sessions are separate.
func (m *Model) latestDeviceSession() (domain.Session, bool) {
	device := m.workspaceDevice(m.WorkspaceID)
	if device == "" {
		return domain.Session{}, false
	}
	workspaces := map[string]bool{}
	for _, w := range m.Snapshot.Workspaces {
		if w.DeviceID == device {
			workspaces[w.ID] = true
		}
	}
	for i := len(m.Snapshot.Sessions) - 1; i >= 0; i-- {
		s := m.Snapshot.Sessions[i]
		if !workspaces[s.WorkspaceID] {
			continue
		}
		if d, ok := m.Details[s.ID]; ok && d.Session.ID == s.ID && d.Session.Revision > s.Revision {
			s = d.Session
		}
		if sessionContributesRecentConfig(s) {
			return s, true
		}
	}
	return domain.Session{}, false
}

// PrepareNewSession opens the independent home draft, without creating a
// worker session. Existing input and manual draft choices remain intact.
func (m *Model) PrepareNewSession() {
	m.SessionID = ""
	// Keep the current run choices when leaving an in-flight first send.
	m.homeDefaultsPending = !m.HasPendingInput()
	m.detachHomeSubmission()
	m.RefreshDevices()
}

func (m *Model) initializeHomeDefaults() {
	if m.SessionID != "" {
		return
	}
	legacy := m.homeConfigContext == "" && m.Configs["home"].Model != ""
	configured := legacy || strings.HasPrefix(m.homeConfigContext, m.WorkspaceID+"/") || m.HomeHarnesses[m.WorkspaceID] != ""
	if !m.homeDefaultsPending && configured {
		return
	}
	if configured && (m.HasDraftContent("home") || m.HasPendingInput()) {
		m.homeDefaultsPending = false
		return
	}
	// Cached catalogs can render while disconnected. Wait for the owning
	// worker's fresh snapshot before replacing an empty composer's defaults.
	if !m.Connected || m.workspaceDevice(m.WorkspaceID) == "" {
		return
	}
	m.homeDefaultsPending = false
	latest, ok := m.latestDeviceSession()
	if !ok {
		return
	}
	id := latest.HarnessID
	if id == "" {
		id = m.Readiness.HarnessID
	}
	if m.HomeHarnesses == nil {
		m.HomeHarnesses = map[string]string{}
	}
	m.HomeHarnesses[m.WorkspaceID] = id
	m.syncHomeContext(id)
	m.clearWorkspaceHomeHarnessConfigs(m.WorkspaceID)
	m.Configs["home"] = fillDefaultPermission(latest.Config, m.selectReadiness(m.Readiness, id))
}

func (m *Model) harnessConfigScope(workspaceID string) string {
	if device := m.workspaceDevice(workspaceID); device != "" {
		return "device:" + device
	}
	return "workspace:" + workspaceID
}

func (m *Model) deviceWorkspaces(workspaceID string) map[string]bool {
	workspaces := map[string]bool{}
	if device := m.workspaceDevice(workspaceID); device != "" {
		for _, w := range m.Snapshot.Workspaces {
			if w.DeviceID == device {
				workspaces[w.ID] = true
			}
		}
	}
	if len(workspaces) == 0 && workspaceID != "" {
		workspaces[workspaceID] = true
	}
	return workspaces
}

func (m *Model) effectiveSessionHarness(s domain.Session) string {
	if s.HarnessID != "" {
		return s.HarnessID
	}
	ready, _ := m.deviceReadinessAndMinor(s.WorkspaceID)
	return ready.HarnessID
}

func (m *Model) latestDeviceSessionForHarness(workspaceID, harnessID string) (domain.Session, time.Time, bool) {
	if harnessID == "" {
		return domain.Session{}, time.Time{}, false
	}
	workspaces := m.deviceWorkspaces(workspaceID)
	var best domain.Session
	var bestAt time.Time
	found := false
	for i := len(m.Snapshot.Sessions) - 1; i >= 0; i-- {
		s := m.Snapshot.Sessions[i]
		if !workspaces[s.WorkspaceID] {
			continue
		}
		if d, ok := m.Details[s.ID]; ok && d.Session.ID == s.ID && d.Session.Revision > s.Revision {
			s = d.Session
		}
		if !sessionContributesRecentConfig(s) || m.effectiveSessionHarness(s) != harnessID || s.Config == (domain.RunConfig{}) {
			continue
		}
		at := m.SessionUpdatedAt(s)
		if !found || at.After(bestAt) {
			best, bestAt, found = s, at, true
		}
	}
	return best, bestAt, found
}

func (m *Model) recordRecentHarnessConfig(workspaceID, harnessID string, config domain.RunConfig, at time.Time) {
	if harnessID == "" || config == (domain.RunConfig{}) {
		return
	}
	if m.RecentHarnessConfigs == nil {
		m.RecentHarnessConfigs = map[string]RecentHarnessConfig{}
	}
	key := m.harnessConfigScope(workspaceID) + "/" + harnessID
	if prev, ok := m.RecentHarnessConfigs[key]; ok && prev.UpdatedAt.After(at) {
		return
	}
	m.RecentHarnessConfigs[key] = RecentHarnessConfig{Config: config, UpdatedAt: at}
}

// A queued handoff can arrive while another prompt is being composed. Keep
// its model and permissions scoped to the Agent the draft was written for.
func (m *Model) preserveDraftOnHandoff(prev, next domain.Session) {
	if prev.HarnessID == "" || prev.HarnessID == next.HarnessID || next.HarnessID == "" {
		return
	}
	d := m.sessionConfigDrafts[prev.ID]
	if d.HarnessID != nil || (d == (sessionConfigDraft{}) && !m.HasDraftContent("session:"+prev.ID) && m.QueueEdits[prev.ID].ID == "") {
		return
	}
	ready, minor := m.deviceReadinessAndMinor(prev.WorkspaceID)
	if minor >= protocol.QueuedHarnessSwitchMinor {
		m.storeSessionConfigDraft(prev.ID, sessionSwitchConfigDraft(prev.HarnessID, d.apply(prev.Config), true, selectReadiness(ready, prev.HarnessID, minor)))
	}
}

func (m *Model) noteSessionConfigUpdate(prev domain.Session, existed bool, next domain.Session, live bool) {
	prevEligible := existed && sessionContributesRecentConfig(prev)
	if !sessionContributesRecentConfig(next) {
		if prevEligible && prev.Config != (domain.RunConfig{}) {
			m.recordRecentHarnessConfig(prev.WorkspaceID, m.effectiveSessionHarness(prev), prev.Config, m.SessionUpdatedAt(prev))
		}
		return
	}
	nextHarness := m.effectiveSessionHarness(next)
	prevHarness := ""
	if prevEligible {
		prevHarness = m.effectiveSessionHarness(prev)
	}
	if prevEligible && prevHarness != nextHarness && prev.Config != (domain.RunConfig{}) {
		m.recordRecentHarnessConfig(prev.WorkspaceID, prevHarness, prev.Config, m.SessionUpdatedAt(prev))
	}
	if !existed || (prevEligible && (prevHarness != nextHarness || prev.Config != next.Config)) {
		if next.Config != (domain.RunConfig{}) {
			at := m.SessionUpdatedAt(next)
			if live && prevEligible && prevHarness == nextHarness && prev.Config != next.Config {
				if latest, latestAt, ok := m.latestDeviceSessionForHarness(next.WorkspaceID, nextHarness); ok && latest.ID != next.ID && !at.After(latestAt) {
					if latestAt.IsZero() {
						at = time.Unix(0, 1).UTC()
					} else {
						at = latestAt.Add(time.Nanosecond)
					}
				}
				if prevRec, ok := m.RecentHarnessConfigs[m.harnessConfigScope(next.WorkspaceID)+"/"+nextHarness]; ok && !at.After(prevRec.UpdatedAt) {
					if prevRec.UpdatedAt.IsZero() {
						at = time.Unix(0, 1).UTC()
					} else {
						at = prevRec.UpdatedAt.Add(time.Nanosecond)
					}
				}
			}
			m.recordRecentHarnessConfig(next.WorkspaceID, nextHarness, next.Config, at)
		}
		m.clearStaleHomeHarnessConfigs(next.WorkspaceID, nextHarness)
	}
}

func (m *Model) reconcileRecentHarnessConfigsFromSnapshot(snapshot domain.Snapshot) {
	if len(m.Snapshot.Sessions) == 0 {
		return
	}
	old := make(map[string]domain.Session, len(m.Snapshot.Sessions))
	for _, s := range m.Snapshot.Sessions {
		old[s.ID] = s
	}
	for _, next := range snapshot.Sessions {
		prev, existed := old[next.ID]
		m.preserveDraftOnHandoff(prev, next)
		prevEligible := existed && sessionContributesRecentConfig(prev)
		nextEligible := sessionContributesRecentConfig(next)
		nextHarness := m.effectiveSessionHarness(next)
		if prevEligible {
			prevHarness := m.effectiveSessionHarness(prev)
			if (!nextEligible || prevHarness != nextHarness) && prev.Config != (domain.RunConfig{}) {
				m.recordRecentHarnessConfig(prev.WorkspaceID, prevHarness, prev.Config, m.SessionUpdatedAt(prev))
			}
			if nextEligible && (prevHarness != nextHarness || prev.Config != next.Config) {
				m.clearStaleHomeHarnessConfigs(next.WorkspaceID, nextHarness)
			}
		} else if !existed && nextEligible {
			m.clearStaleHomeHarnessConfigs(next.WorkspaceID, nextHarness)
		}
	}
}

func (m *Model) clearWorkspaceHomeHarnessConfigs(workspaceID string) {
	if workspaceID == "" || len(m.HarnessConfigs) == 0 {
		return
	}
	prefix := workspaceID + "/"
	for key := range m.HarnessConfigs {
		if strings.HasPrefix(key, prefix) {
			delete(m.HarnessConfigs, key)
		}
	}
}

func (m *Model) clearStaleHomeHarnessConfigs(workspaceID, harnessID string) {
	if harnessID == "" || len(m.HarnessConfigs) == 0 {
		return
	}
	for ws := range m.deviceWorkspaces(workspaceID) {
		key := ws + "/" + harnessID
		if m.SessionID == "" && m.homeConfigContext == key {
			continue
		}
		delete(m.HarnessConfigs, key)
	}
}

func (m *Model) recentHarnessConfig(workspaceID, harnessID string) (domain.RunConfig, bool) {
	if harnessID == "" {
		return domain.RunConfig{}, false
	}
	session, sessionAt, hasSession := m.latestDeviceSessionForHarness(workspaceID, harnessID)
	recorded, hasRecorded := m.RecentHarnessConfigs[m.harnessConfigScope(workspaceID)+"/"+harnessID]
	if hasRecorded && recorded.Config == (domain.RunConfig{}) {
		hasRecorded = false
	}
	switch {
	case hasSession && hasRecorded:
		if recorded.UpdatedAt.After(sessionAt) {
			return recorded.Config, true
		}
		return session.Config, true
	case hasSession:
		return session.Config, true
	case hasRecorded:
		return recorded.Config, true
	default:
		return domain.RunConfig{}, false
	}
}

func fillDefaultPermission(config domain.RunConfig, ready domain.Readiness) domain.RunConfig {
	if config.Permission != "" {
		return config
	}
	config.Permission = "default"
	if !slices.Contains(ready.Permissions, config.Permission) && len(ready.Permissions) > 0 {
		config.Permission = ready.Permissions[0]
	}
	return config
}

func sessionSwitchConfigDraft(target string, config domain.RunConfig, hasRecent bool, ready domain.Readiness) sessionConfigDraft {
	draft := sessionConfigDraft{HarnessID: &target}
	if !hasRecent {
		return draft
	}
	normalized := normalizeRunConfig(fillDefaultPermission(config, ready), ready)
	if normalized.Model != "" {
		v := normalized.Model
		draft.Model = &v
	}
	if normalized.Effort != "" {
		v := normalized.Effort
		draft.Effort = &v
	}
	if normalized.Permission != "" {
		v := normalized.Permission
		draft.Permission = &v
	}
	if normalized.Plan {
		v := true
		draft.Plan = &v
	}
	if normalized.Fast {
		v := true
		draft.Fast = &v
	}
	return draft
}

// Explicit choices also freeze an offline draft's defaults while reconnecting.
func (m *Model) SetConfig(key string, config domain.RunConfig) {
	if m.SessionID != "" && key == m.DraftKey() {
		m.setSessionConfig(m.SessionID, m.RunReadiness(), config)
		return
	}
	if id, ok := strings.CutPrefix(key, "session:"); ok && id != "" {
		for _, session := range m.Snapshot.Sessions {
			if session.ID == id {
				m.setSessionConfig(id, m.SessionReadiness(session), config)
				return
			}
		}
	}
	if key == "home" && m.SessionID == "" {
		m.homeDefaultsPending = false
		id := m.HarnessID()
		if m.HomeHarnesses == nil {
			m.HomeHarnesses = map[string]string{}
		}
		m.HomeHarnesses[m.WorkspaceID] = id
	}
	m.Configs[key] = config
}
func (m *Model) SessionReadiness(s domain.Session) domain.Readiness {
	ready, minor := m.deviceReadinessAndMinor(s.WorkspaceID)
	effective := m.sessionDraftHarness(s)
	if effective == s.HarnessID {
		return liveSessionReadiness(ready, minor, s)
	}
	selected := selectReadiness(ready, effective, minor)
	// Changing a draft must never route live controls to the next Agent.
	selected.Capabilities.Interrupt = liveSessionReadiness(ready, minor, s).Capabilities.Interrupt
	selected.Capabilities.Steer = false
	return selected
}

func (m *Model) LiveSessionReadiness(s domain.Session) domain.Readiness {
	ready, minor := m.deviceReadinessAndMinor(s.WorkspaceID)
	return liveSessionReadiness(ready, minor, s)
}

func liveSessionReadiness(ready domain.Readiness, minor int, s domain.Session) domain.Readiness {
	selected := selectReadiness(ready, s.HarnessID, minor)
	if own, ok := ready.Sessions[s.ID]; ok && own.ID == s.HarnessID && own.State == domain.RuntimeReady {
		live := own.Capabilities
		live.Skills = live.Skills && selected.Capabilities.Skills
		live.Fork = live.Fork && selected.Capabilities.Fork
		live.Restart = live.Restart && selected.Capabilities.Restart
		live.Continue = live.Continue && selected.Capabilities.Continue
		live.Reload = live.Reload && selected.Capabilities.Reload
		selected.Capabilities = live
	}
	return selected
}
func (m *Model) RunReadiness() domain.Readiness {
	if s, ok := m.sessionByID(m.SessionID); ok {
		return m.SessionReadiness(s)
	}
	return m.selectReadiness(m.Readiness, m.HarnessID())
}

const ModelUnavailableMessage = domain.ModelUnavailableMessage

func (m *Model) ReadOnlyConversationReason() string {
	for _, s := range m.Snapshot.Sessions {
		if s.ID == m.SessionID && s.ReadOnlyHistory() {
			if s.Origin.Reason != "" {
				return s.Origin.Reason
			}
			return "此导入历史仅可查看"
		}
	}
	return ""
}

func (m *Model) ModelUnavailable() bool {
	return m.RunReadiness().ModelUnavailable(m.Config().Model)
}
func (m *Model) selectReadiness(ready domain.Readiness, id string) domain.Readiness {
	return selectReadiness(ready, id, m.WorkerMinor)
}
func selectReadiness(ready domain.Readiness, id string, minor int) domain.Readiness {
	// Protocol <=9 exposed one fixed runtime and no capability catalog. Keep
	// that negotiated contract usable; never apply it to the new multi-harness API.
	if len(ready.Harnesses) == 0 && minor < 10 {
		ready.Capabilities = domain.HarnessCapabilities{Steer: minor >= 2, Interrupt: true, Recovery: minor >= 7, Continue: minor >= 7, Fork: minor >= 9, Restart: minor >= 9}
		return ready
	}
	if selected, ok := ready.ForHarness(id); ok {
		return selected
	}
	return domain.Readiness{Sessions: ready.Sessions, HarnessID: id, State: domain.RuntimeUnavailable, Error: "所选 Agent 暂不可用，草稿已保留"}
}
func (m *Model) SelectHarness(id string) error {
	return m.SelectSessionHarness(m.SessionID, id)
}

func (m *Model) SelectSessionHarness(sessionID, id string) error {
	if sessionID != "" {
		s, ok := m.sessionByID(sessionID)
		if !ok {
			return errors.New("会话不存在")
		}
		if m.HasPendingInputForSession(sessionID) {
			return errors.New("请等待当前提交确认")
		}
		if m.PermissionChangePending(sessionID) {
			return errors.New("正在更改会话权限")
		}
		if m.ActiveQueueEdit(sessionID).ID != "" {
			return errors.New("编辑待发消息时不能更换 Agent")
		}
		if id == s.HarnessID {
			if d := m.sessionConfigDrafts[sessionID]; d.HarnessID != nil {
				delete(m.sessionConfigDrafts, sessionID)
			}
			return nil
		}
		if !m.sessionCanCarrySwitchDraft(s) {
			return errors.New("当前会话状态暂不支持切换 Agent")
		}
		allowed := false
		for _, info := range m.SwitchableHarnesses(sessionID) {
			if info.ID == id {
				allowed = true
				break
			}
		}
		if !allowed {
			return errors.New("所选 Agent 不支持会话内上下文交接")
		}
		if m.sessionDraftHarness(s) == id {
			return nil
		}
		deviceReady, minor := m.deviceReadinessAndMinor(s.WorkspaceID)
		targetReady := selectReadiness(deviceReady, id, minor)
		recent, hasRecent := m.recentHarnessConfig(s.WorkspaceID, id)
		m.storeSessionConfigDraft(sessionID, sessionSwitchConfigDraft(id, recent, hasRecent, targetReady))
		return nil
	}
	if len(m.Readiness.Harnesses) == 0 {
		return errors.New("执行服务尚未提供 Agent 目录")
	}
	if _, ok := m.Readiness.ForHarness(id); !ok {
		return errors.New("Agent 不在此设备的目录中")
	}
	if m.HasPendingInput() {
		return errors.New("请等待当前提交确认")
	}
	previous := m.HarnessID()
	m.homeDefaultsPending = false
	if m.HomeHarnesses == nil {
		m.HomeHarnesses = map[string]string{}
	}
	if previous == id {
		m.HomeHarnesses[m.WorkspaceID] = id
		return nil
	}
	if m.HarnessConfigs == nil {
		m.HarnessConfigs = map[string]domain.RunConfig{}
	}
	m.Config() // Capture the current context before changing selection.
	m.HomeHarnesses[m.WorkspaceID] = id
	m.Config()
	return nil
}
func (m *Model) PermissionName(id string) string {
	for _, choice := range m.RunReadiness().PermissionChoices {
		if choice.ID == id {
			return choice.Name
		}
	}
	// These are Shioji's legacy permission intents, never native wire policies.
	switch id {
	case "read-only":
		return "只读"
	case "auto-approve":
		return "自动批准"
	case "yolo":
		return "YOLO"
	case "default":
		return "默认权限"
	}
	return id
}

// Only one home composer is visible, but its run choices belong to the owning
// workspace and harness. The ordinary prompt remains one independent draft.
func (m *Model) syncHomeConfiguration() {
	m.syncHomeContext(m.HarnessID())
}

func (m *Model) syncHomeContext(id string) {
	// A disconnected first frame cannot establish a new configuration owner.
	if id == "" && strings.HasPrefix(m.homeConfigContext, m.WorkspaceID+"/") {
		return
	}
	key := m.WorkspaceID + "/" + id
	if m.homeConfigContext == key {
		return
	}
	if m.HarnessConfigs == nil {
		m.HarnessConfigs = map[string]domain.RunConfig{}
	}
	if m.homeConfigContext != "" {
		m.HarnessConfigs[m.homeConfigContext] = m.Configs["home"]
		if config, ok := m.HarnessConfigs[key]; ok {
			m.Configs["home"] = config
		} else if m.homeConfigContext != m.WorkspaceID+"/" {
			if recent, ok := m.recentHarnessConfig(m.WorkspaceID, id); ok {
				deviceReady, minor := m.deviceReadinessAndMinor(m.WorkspaceID)
				m.Configs["home"] = fillDefaultPermission(recent, selectReadiness(deviceReady, id, minor))
			} else {
				delete(m.Configs, "home")
			}
		}
	}
	m.homeConfigContext = key
}

func (m *Model) PermissionDescription(id string) string {
	for _, choice := range m.RunReadiness().PermissionChoices {
		if choice.ID == id {
			return choice.Description
		}
	}
	if m.WorkerMinor < 10 {
		return map[string]string{"read-only": "仅查看", "default": "按需请求批准", "auto-approve": "沙盒内自动批准", "yolo": "不限制沙盒或批准"}[id]
	}
	return ""
}
