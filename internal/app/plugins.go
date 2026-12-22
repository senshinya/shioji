package app

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"shioji/internal/domain"
)

func PluginDraft(p domain.Plugin) domain.Plugin {
	c := &p.Config
	c.Workspaces = slices.Clone(c.Workspaces)
	c.Profiles = slices.Clone(c.Profiles)
	c.Events = slices.Clone(c.Events)
	c.Directories = maps.Clone(c.Directories)
	c.Settings = maps.Clone(c.Settings)
	if c.Settings == nil {
		c.Settings = map[string]string{}
	}
	return p
}
func SetPluginScope(ids *[]string, id string, on bool) {
	i := slices.Index(*ids, id)
	if on && i < 0 {
		*ids = append(*ids, id)
	}
	if !on && i >= 0 {
		*ids = slices.Delete(*ids, i, i+1)
	}
}
func PluginCapabilities(p domain.Plugin) string {
	var names []string
	if p.Provider {
		names = append(names, "OpenCode 供应商 · Responses API")
	}
	for _, a := range p.Commands {
		names = append(names, "命令「"+a.Name+"」")
	}
	for _, a := range p.Tools {
		names = append(names, "工具「"+a.Name+"」")
	}
	for _, e := range p.Events {
		names = append(names, PluginEventName(e))
	}
	return strings.Join(names, "、")
}
func PluginEventName(id string) string {
	if id == "turn.completed" {
		return "回复完成"
	}
	return "任务失败"
}
func PluginStatus(p domain.Plugin) string {
	if p.Pending != "" {
		return fmt.Sprintf("等待 %d 项调用结束", p.Active)
	}
	if p.Config.Enabled {
		return "已启用"
	}
	return "已停用"
}

const PluginTrust = "插件将以此设备的用户身份执行代码，可访问文件和网络。工作区授权只限制 Shioji 提供的接口。"

func PluginChange(p domain.Plugin, action string) domain.PluginRequest {
	return domain.PluginRequest{Action: action, ID: p.ID, Revision: p.Revision, Operation: domain.NewID(), Config: p.Config}
}

func PluginWorkspaceGranted(c domain.PluginConfig, w domain.Workspace) bool {
	return len(w.Folders) > 0 && slices.Contains(c.Workspaces, w.ID) && c.Directories[w.ID] == w.Folders[0]
}
func SetPluginWorkspace(c *domain.PluginConfig, w domain.Workspace, on bool) {
	if c.Directories == nil {
		c.Directories = map[string]string{}
	}
	SetPluginScope(&c.Workspaces, w.ID, on)
	if on && len(w.Folders) > 0 {
		c.Directories[w.ID] = w.Folders[0]
	} else {
		delete(c.Directories, w.ID)
	}
}
