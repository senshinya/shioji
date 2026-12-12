package ui

import (
	"fmt"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

const fullDiskAccessSettingsURL = "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles"

func (s *Settings) refreshSystemPermissions() {
	s.fullDiskAccessGranted = s.FullDiskAccessGranted != nil && s.FullDiskAccessGranted()
	s.Sync()
}

func (s *Settings) fullDiskAccessSetting(t *n.Theme) {
	settingsHeading(t, "系统权限")
	n.Show(func() bool {
		s.rev.Get()
		return s.fullDiskAccessGranted
	}, func() {
		row := settingsRow(t, "完全磁盘访问权限", func() {
			n.Text("已授予").Style(style.FontSize(configurationValueSize), style.FixedLineHeight(configurationTextLine), style.TextColor(style.Palette.TextMuted))
		})
		s.revealSetting("授予完全磁盘访问权限", row)
	}, func() {
		s.fullDiskAccessAction(t, "授予完全磁盘访问权限", "未授予 · 打开系统设置")
	})
	n.Text("授予 Shioji 完全磁盘访问权限后，本机应用与后台服务共用同一授权；远程设备请在对应 Mac 的系统设置中授权。").Style(style.Width(style.Fill), style.FontSize(configurationValueSize), style.FixedLineHeight(configurationTextLine), style.TextColor(style.Palette.TextMuted), style.Margin(8, 0, 0, 0))
}

func (s *Settings) fullDiskAccessAction(t *n.Theme, title, action string) {
	c := n.Current()
	button := configurationRowControl(6).Key("fda-action").Style(style.Height(configurationRowHeight)).Label(title).Children(func() {
		settingsLinkContent(t, title, action)
	})
	s.revealSetting(title, button)
	n.Column().Style(style.Width(style.Fill), style.Height(.5), style.Background(style.Palette.Border))
	button.OnClick(func() {
		s.error = ""
		result := func(err error) {
			if err != nil {
				s.error = fmt.Sprintf("无法打开完全磁盘访问权限设置：%v", err)
			}
			s.Sync()
		}
		if s.AuthorizeFullDiskAccess != nil {
			result(s.AuthorizeFullDiskAccess())
		} else {
			c.OpenURLThen(fullDiskAccessSettingsURL, result)
		}
	})
}
