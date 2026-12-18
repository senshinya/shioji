package claudecode

import (
	"encoding/json"
	"fmt"
	"strings"

	"shioji/internal/domain"
)

func (r *runtime) openApproval(turn *activeTurn, in frame) error {
	req := domain.PendingRequest{
		ID: domain.NewID(), SessionID: r.session.ID, Kind: "approval",
		Title: r.redact(in.ToolName), Revision: 1, State: domain.RequestPending,
		Choices: []domain.RequestChoice{{ID: "accept", Label: "允许"}, {ID: "decline", Label: "拒绝"}},
	}
	p := approval{native: in.RequestID, agent: in.AgentID}
	var plan bool
	var permission string
	if p.agent == "" {
		if turn == nil {
			return r.reply(p.native, false, nil)
		}
		req.TurnID, req.ItemID, plan, permission = turn.turn.ID, turn.tools[in.ToolUseID], turn.plan, turn.permission
	} else if work, ok := r.work[p.agent]; ok {
		req.WorkID, req.TurnID, plan, permission = work.ID, work.TurnID, r.workPlan[p.agent], r.workPermission[p.agent]
	} else {
		return r.reply(p.native, false, nil)
	}
	if permission == "" {
		permission = r.launchedPermission
	}
	permission = normalizePermission(permission)
	p.request = req
	if !r.canAnswer(p) {
		return r.reply(p.native, false, nil)
	}
	if in.ToolName == "ExitPlanMode" {
		if p.agent == "" {
			if err := r.publishPlan(turn, in.ToolUseID, in.Input); err != nil {
				return err
			}
		}
		return r.reply(p.native, false, nil)
	}
	if isChecklistTool(in.ToolName) {
		return r.reply(p.native, true, nil)
	}
	readOnlyTool := in.ToolName == "AskUserQuestion" || in.ToolName == "Read" || in.ToolName == "Glob" || in.ToolName == "Grep"
	if plan && !readOnlyTool {
		return r.reply(p.native, false, nil)
	}
	if permission == permissionReadOnly {
		allowReadOnly := readOnlyTool || (in.ToolName == "Bash" && r.launchedPermission == permissionReadOnly && !bashDisablesSandbox(in.Input))
		if !allowReadOnly {
			return r.reply(p.native, false, nil)
		}
	}
	if in.ToolName == "AskUserQuestion" {
		if len(in.Input) > 64<<10 {
			return r.reply(p.native, false, nil)
		}
		native, questions, err := questionRequest(in.Input, r.config.Key)
		if err != nil {
			return r.reply(p.native, false, nil)
		}
		p.questions = native
		p.request.Kind, p.request.Title, p.request.Text = "questions", "需要回答", ""
		p.request.Questions, p.request.Choices = questions, nil
	} else if permission == permissionAutoApprove || permission == permissionYOLO || permission == permissionReadOnly {
		return r.reply(p.native, true, nil)
	} else {
		text, ok := approvalText(in.ToolName, in.Input)
		if !ok {
			return r.reply(p.native, false, nil)
		}
		p.request.AllowOnce = "accept"
		if p.agent == "" || r.work[p.agent].CanStop {
			p.request.DenyAndStop = domain.NewID()
		}
		p.request.Text = r.redact(text)
		if in.DecisionReason != "" {
			p.request.DecisionReason = boundedText(r.redact(in.DecisionReason), 1024)
		}
		if in.BlockedPath != "" {
			p.request.BlockedPath = boundedText(r.redact(in.BlockedPath), 1024)
		}
		if len(in.Suggestions) > 0 {
			p.suggestions = make(map[string]json.RawMessage, len(in.Suggestions))
			for i, raw := range in.Suggestions {
				if i >= 8 || len(raw) > 4096 {
					break
				}
				id, suggestion := parsePermissionSuggestion(i, raw)
				if id == "" {
					continue
				}
				suggestion.Label = boundedText(r.redact(suggestion.Label), 256)
				p.suggestions[id] = raw
				p.request.Suggestions = append(p.request.Suggestions, suggestion)
			}
		}
	}
	if r.approvals == nil {
		r.approvals = make(map[string]approval)
	}
	r.approvals[p.request.ID] = p
	return r.emit(domain.Event{Type: "request.open", Request: &p.request})
}

func bashDisablesSandbox(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var args struct {
		DangerouslyDisableSandbox bool `json:"dangerouslyDisableSandbox"`
	}
	return json.Unmarshal(raw, &args) == nil && args.DangerouslyDisableSandbox
}

func approvalText(tool string, raw json.RawMessage) (string, bool) {
	body := strings.TrimSpace(string(raw))
	if len(body) <= 4000 || tool == "Bash" && len(body) <= 64<<10 {
		return body, true
	}
	if tool != "Write" && tool != "Edit" {
		return "", false
	}
	var args struct {
		FilePath string `json:"file_path"`
		Path     string `json:"path"`
	}
	if json.Unmarshal(raw, &args) != nil {
		return "", false
	}
	path := args.FilePath
	if path == "" {
		path = args.Path
	}
	text := fmt.Sprintf("目标文件 %q\n修改内容见工具记录。", path)
	return text, path != "" && len(text) <= 4000
}

func parsePermissionSuggestion(index int, raw json.RawMessage) (string, domain.PermissionSuggestion) {
	var parsed struct {
		Type        string `json:"type"`
		Destination string `json:"destination"`
		Behavior    string `json:"behavior"`
		Mode        string `json:"mode"`
		Rules       []struct {
			ToolName    string `json:"toolName"`
			RuleContent string `json:"ruleContent"`
		} `json:"rules"`
		Directories []string `json:"directories"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return "", domain.PermissionSuggestion{}
	}
	id := fmt.Sprintf("suggestion:%d", index)
	scope := parsed.Destination
	if scope == "" {
		scope = "session"
	}
	scopeLabel := map[string]string{
		"session":         "本会话",
		"localSettings":   "当前项目",
		"projectSettings": "项目配置",
		"userSettings":    "全局",
	}[scope]
	if scopeLabel == "" {
		scopeLabel = scope
	}
	label := "始终允许"
	switch {
	case len(parsed.Rules) > 0 && parsed.Rules[0].ToolName != "":
		rule := parsed.Rules[0]
		if rule.RuleContent != "" {
			label = fmt.Sprintf("允许 %s (%s)", rule.ToolName, rule.RuleContent)
		} else {
			label = fmt.Sprintf("始终允许 %s", rule.ToolName)
		}
	case len(parsed.Directories) > 0:
		label = "允许访问目录 " + parsed.Directories[0]
	case parsed.Mode != "":
		label = "切换到 " + parsed.Mode + " 模式"
	}
	return id, domain.PermissionSuggestion{
		ID:    id,
		Label: label + " · " + scopeLabel,
		Scope: scope,
	}
}
