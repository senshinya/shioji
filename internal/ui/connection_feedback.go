package ui

import (
	"slices"
	"time"

	n "github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

const transientConnectionGrace = 450 * time.Millisecond

func isTransientConnectionPhase(phase app.ConnectionPhase) bool {
	switch phase {
	case app.ConnectionOpening, app.ConnectionSwitching, app.ConnectionReconnecting, app.ConnectionSyncing:
		return true
	}
	return false
}

func readinessCheckPending(readiness domain.Readiness) bool {
	return readiness.State == domain.RuntimeRefreshing ||
		(readiness.State == "" && len(readiness.Harnesses) == 0 && readiness.Error == "")
}

type disconnectWait struct {
	start  time.Time
	cancel func()
}

func (v *View) transientDisconnectMap() map[string]*disconnectWait {
	root := v
	if root.parent != nil {
		root = root.parent
	}
	if root.transientDisconnect == nil {
		root.transientDisconnect = map[string]*disconnectWait{}
	}
	return root.transientDisconnect
}

func (v *View) deviceTransientDeferred(key string, connected bool, rawPhase app.ConnectionPhase, paths []app.DevicePathStatus) bool {
	c := n.TryCurrent()
	if c == nil {
		c = v.uiContext()
	}
	m := v.transientDisconnectMap()
	wait := m[key]
	if connected || v.Controller == nil && rawPhase == app.ConnectionIdle ||
		!isTransientConnectionPhase(connectionPhase(connected, rawPhase, paths)) {
		if wait != nil && wait.cancel != nil {
			wait.cancel()
		}
		delete(m, key)
		return false
	}
	now := v.frameTime
	if c != nil {
		now = c.Now()
	}
	if now.IsZero() {
		return false
	}
	if wait == nil {
		wait = &disconnectWait{start: now}
		m[key] = wait
	}
	remaining := transientConnectionGrace - now.Sub(wait.start)
	if remaining <= 0 {
		return false
	}
	if c != nil && wait.cancel == nil {
		wait.cancel = c.After(remaining, func() {
			if m[key] != wait {
				return
			}
			wait.cancel = nil
			s := v.signals()
			sid := ""
			if v.Model != nil {
				sid = v.Model.SessionID
			}
			v.bump(v.transcriptRev(sid), s.bannerRev, s.composerRev, s.devicesRev, s.hooksRev, s.skillsRev, s.headerRev)
			v.Sync()
		})
	}
	return true
}

func (v *View) currentPresentationConnected() bool {
	m := v.Model
	deferred := v.deviceTransientDeferred(m.ConnectionID(), m.Connected, m.ConnectionPhase, m.DevicePaths)
	return m.Connected || deferred
}

func (v *View) devicePresentationConnected(key string) bool {
	state := v.deviceState(key)
	deferred := v.deviceTransientDeferred(key, state.Connected, state.ConnectionPhase, state.Paths)
	return state.Connected || deferred
}

func connectionPhase(connected bool, phase app.ConnectionPhase, paths []app.DevicePathStatus) app.ConnectionPhase {
	if !connected && len(paths) != 0 {
		if !slices.ContainsFunc(paths, func(path app.DevicePathStatus) bool { return path.Phase != app.PathUnavailable }) {
			return app.ConnectionUnavailable
		}
		hasReady := slices.ContainsFunc(paths, func(path app.DevicePathStatus) bool {
			return path.Phase == app.PathActive || path.Phase == app.PathReady || path.Phase == app.PathSwitching
		})
		hasWorkerUnavailable := slices.ContainsFunc(paths, func(path app.DevicePathStatus) bool {
			return path.Phase == app.PathWorkerUnavailable
		})
		if !hasReady && hasWorkerUnavailable {
			return app.ConnectionWorkerUnavailable
		}
	}
	hasActive := slices.ContainsFunc(paths, func(path app.DevicePathStatus) bool { return path.Phase == app.PathActive })
	if (!connected || !hasActive) && slices.ContainsFunc(paths, func(path app.DevicePathStatus) bool { return path.Phase == app.PathSwitching }) {
		return app.ConnectionSwitching
	}
	if phase == app.ConnectionIdle && !connected {
		return app.ConnectionOpening
	}
	return phase
}

func (v *View) currentConnectionPhase() app.ConnectionPhase {
	m := v.Model
	return connectionPhase(m.Connected, m.ConnectionPhase, m.DevicePaths)
}

func connectionPhaseLabel(phase app.ConnectionPhase) string {
	switch phase {
	case app.ConnectionOpening:
		return "正在连接"
	case app.ConnectionSwitching:
		return "正在切换线路"
	case app.ConnectionReconnecting:
		return "正在重连"
	case app.ConnectionSyncing:
		return "正在同步会话"
	case app.ConnectionSyncFailed:
		return "会话同步受阻"
	case app.ConnectionWorkerUnavailable:
		return "服务未就绪"
	case app.ConnectionUnavailable:
		return "连接不可用"
	}
	return ""
}

func (v *View) connectionRecoveryAction() statusAction {
	if v.currentConnectionPhase() == app.ConnectionSyncFailed {
		return statusAction{label: "设备详情", run: func() {
			v.showFeedbackDevice()
			v.Sync()
		}}
	}
	if v.currentConnectionPhase() == app.ConnectionWorkerUnavailable {
		return statusAction{label: "检查服务", run: func() {
			if v.Controller != nil {
				v.do(app.Job{ConnectionID: v.Model.ConnectionID(), Method: "$worker.check"})
			}
			v.showFeedbackDevice()
			v.Sync()
		}}
	}
	return statusAction{label: "重试连接", disabled: v.Controller == nil, run: func() {
		v.do(app.Job{Method: "$reconnect"})
		v.Sync()
	}}
}

func (v *View) localHandoff() string {
	m := v.Model
	if m.ConnectionID() != "local" || m.ConnectionPhase == app.ConnectionSyncFailed || m.ConnectionPhase == app.ConnectionUnavailable || m.WorkerService == nil || m.WorkerService.Phase != app.WorkerUpdating {
		return ""
	}
	return m.WorkerService.LocalProgress()
}

func (v *View) connectionBlocker() string {
	if v.localHandoff() != "" {
		return ""
	}
	switch v.currentConnectionPhase() {
	case app.ConnectionWorkerUnavailable:
		return v.Model.CurrentDeviceName() + " 执行服务未就绪"
	case app.ConnectionUnavailable:
		return "暂时连不上 " + v.Model.CurrentDeviceName()
	case app.ConnectionSyncFailed:
		return "无法同步会话"
	}
	return ""
}

func (v *View) agentCheckPending() bool {
	m := v.Model
	return m.Connected && v.currentConnectionPhase() == app.ConnectionIdle &&
		(readinessCheckPending(m.Readiness) || m.RunReadiness().State == domain.RuntimeRefreshing)
}

func (v *View) agentBlocker() (title, details string) {
	m := v.Model
	ready := m.RunReadiness()
	if !m.Connected || v.currentConnectionPhase() != app.ConnectionIdle || v.agentCheckPending() || ready.State == domain.RuntimeReady {
		return "", ""
	}
	for _, info := range m.Readiness.Harnesses {
		if info.ID != ready.HarnessID || info.Installation == nil {
			continue
		}
		switch info.Installation.Issue {
		case domain.RuntimeMissing:
			return "未安装 " + info.Name, ready.Error
		case domain.RuntimeSignInRequired, domain.RuntimeAuthenticationExpired:
			return info.Name + " 需要登录", ready.Error
		case domain.RuntimeIncompatible:
			return info.Name + " 版本不兼容", ready.Error
		}
	}
	if m.SessionHarnessMissing(m.SessionID) {
		if m.CanSwitchHarness() {
			return "此会话关联的 Profile 已删除", "历史记录已保留，可切换其他可用 Agent 继续对话。"
		}
		return "此会话关联的 Profile 已删除", "历史记录已保留，请在设备设置中新增或启用可用 Profile。"
	}
	if m.Readiness.State == "" && m.Readiness.Error != "" {
		return "无法读取 Agent 状态", m.Readiness.Error
	}
	return "当前 Agent 无法运行", ready.Error
}
