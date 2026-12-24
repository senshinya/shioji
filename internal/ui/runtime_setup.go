package ui

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
	"strconv"
	"strings"
)

func runtimeSetupLabel(info domain.HarnessInfo, connected bool) string {
	if !connected {
		return "未连接"
	}
	if info.State == domain.RuntimeRefreshing {
		if info.ProbeQueued {
			return "等待检测"
		}
		return "正在检测"
	}
	if info.Installation != nil {
		switch info.Installation.Issue {
		case domain.RuntimeMissing:
			return "未安装"
		case domain.RuntimeSignInRequired:
			return "需要登录"
		case domain.RuntimeAuthenticationExpired:
			return "登录已失效"
		case domain.RuntimeIncompatible:
			return "版本不兼容"
		}
	}
	if info.State == domain.RuntimeReady {
		return "已就绪"
	}
	if info.ProbeRetryAt > 0 {
		return "等待重试"
	}
	return "未就绪"
}
func shellArgument(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'" }
func (v *View) agentGuidance(key string, info domain.HarnessInfo) {
	c := n.Current()
	install := info.Installation
	if install == nil {
		return
	}
	n.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Baseline)).Children(func() {
		n.Text(install.Guide).Style(s.Grow(1), s.MinWidth(0), s.FontSize(11), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
		if len(install.SignInCommand) > 0 && (install.Issue == domain.RuntimeSignInRequired || install.Issue == domain.RuntimeAuthenticationExpired) {
			configurationAction("复制登录命令").Style(s.NoShrink(true)).OnClick(func() {
				command := v.agentLoginCommand(key, install.SignInCommand)
				c.WriteClipboard(command)
			})
		}
		if install.Documentation != "" {
			configurationAction("安装说明").Style(s.NoShrink(true)).OnClick(func() {
				if err := mygo.Shell.OpenExternal(install.Documentation); err != nil {
					v.Model.Error = err.Error()
					v.bump(v.signals().devicesRev)
					v.Sync()
				}
			})
		}
	})
}

func (v *View) agentLoginCommand(key string, argv []string) string {
	parts := []string{}
	for _, arg := range argv {
		parts = append(parts, shellArgument(arg))
	}
	command := strings.Join(parts, " ")
	target, port := "", 0
	if key == "" {
		target = strings.TrimSpace(v.sshTarget)
		port, _ = strconv.Atoi(strings.TrimSpace(v.sshPort))
	}
	for _, conn := range v.Model.Connections {
		if conn.ID == key {
			target, port = conn.SSH.Target, conn.SSH.Port
		}
	}
	if target != "" {
		prefix := "ssh -t "
		if port > 0 {
			prefix += "-p " + strconv.Itoa(port) + " "
		}
		command = prefix + "-- " + shellArgument(target) + " " + shellArgument(command)
	}
	return command
}
