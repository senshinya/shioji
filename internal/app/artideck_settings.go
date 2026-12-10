package app

import (
	"strings"

	"shioji/internal/protocol"
)

func ArtideckCallbackSummary(status protocol.ArtideckStatus) string {
	var parts []string
	if status.CallbacksChecked && len(status.HookHarnesses) > 0 {
		parts = append(parts, strings.Join(status.HookHarnesses, "、")+"（配置已核验，投递未验证）")
	}
	if len(status.CallbackPending) > 0 {
		parts = append(parts, strings.Join(status.CallbackPending, "、")+"（接入待核验）")
	}
	if len(parts) > 0 {
		return strings.Join(parts, " · ")
	}
	if status.CallbacksChecked {
		return "未核验到已接入的 Agent"
	}
	return "回调接入未核验"
}

func ArtideckInstallEnvironment(status protocol.ArtideckStatus, loaded bool) string {
	switch {
	case !loaded:
		return "正在检测 Node.js…"
	case status.NodeVersion == "":
		return "未检测到 Node.js（需要 ≥ 20.12）"
	case !status.NodeOK:
		return "Node.js " + status.NodeVersion + "（需升级至 ≥ 20.12）"
	}
	node := "Node.js " + status.NodeVersion
	if status.InstallTargets == nil {
		return node
	}
	if len(status.InstallTargets) == 0 {
		return node + " · 仅安装 CLI"
	}
	names := make([]string, 0, len(status.InstallTargets))
	for _, target := range status.InstallTargets {
		names = append(names, target.Name)
	}
	return node + " · 接入 " + strings.Join(names, "、")
}
