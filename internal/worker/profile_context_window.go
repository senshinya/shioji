package worker

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/protocol"
)

func (s *Server) changeProfileContextWindow(in protocol.ProfileContextWindowInput) (protocol.AgentSetupResult, error) {
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	if err := s.updateAdmission(); err != nil {
		return protocol.AgentSetupResult{}, err
	}
	profile, ok := s.agentProfile(in.ID)
	if !ok || !profile.SupportsContextWindowOverrides() {
		return protocol.AgentSetupResult{}, errors.New("此 Profile 不支持手工配置上下文窗口")
	}
	if !profile.Authorized {
		return protocol.AgentSetupResult{}, errors.New("请先连接此 Profile")
	}
	if in.Model == "" || len(in.Model) > 256 || strings.ContainsAny(in.Model, "\x00\r\n") {
		return protocol.AgentSetupResult{}, errors.New("请选择有效的模型")
	}
	if in.ContextWindow != nil && !domain.ValidContextWindow(*in.ContextWindow) {
		return protocol.AgentSetupResult{}, errors.New("上下文窗口需在 32,000 至 2,000,000 之间")
	}
	if err := s.checkAgentProfileHome(in.ID, false); err != nil {
		return protocol.AgentSetupResult{}, err
	}
	home := s.agentProfileHome(in.ID)
	overrides, err := harness.ReadProfileContextWindows(home)
	if err != nil {
		return protocol.AgentSetupResult{}, err
	}
	current, exists := overrides[in.Model]
	if profileContextWindowMatch(current, exists, in.ContextWindow) {
		return s.agentSetupResult(), nil
	}
	if !profileContextWindowMatch(current, exists, in.Previous) {
		return protocol.AgentSetupResult{}, errors.New("上下文窗口已被其他客户端修改，请重新读取")
	}
	if in.ContextWindow != nil {
		runtime := s.catalogRuntime(in.ID)
		if runtime == nil || !slices.ContainsFunc(runtime.Readiness().Models, func(m domain.Model) bool { return m.ID == in.Model }) {
			return protocol.AgentSetupResult{}, errors.New("设备未报告此模型，请刷新模型目录")
		}
		if overrides == nil {
			overrides = make(map[string]int64)
		}
		overrides[in.Model] = *in.ContextWindow
	} else {
		delete(overrides, in.Model)
	}
	data, err := json.Marshal(overrides)
	if err != nil || len(data) > 64<<10 {
		return protocol.AgentSetupResult{}, errors.New("上下文窗口配置过大")
	}
	if err := writeDeviceFile(home, harness.ProfileContextWindowsFile, data); err != nil {
		return protocol.AgentSetupResult{}, err
	}
	s.wakeQueue()
	return s.agentSetupResult(), nil
}

func profileContextWindowMatch(current int64, exists bool, expected *int64) bool {
	if expected == nil {
		return !exists
	}
	return exists && current == *expected
}
