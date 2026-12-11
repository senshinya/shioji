package app

import (
	"strings"

	"shioji/internal/protocol"
)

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
