package ui

import (
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

// AppUpdateControls keeps updater implementation and preference ownership out
// of presentation and the workspace/worker model.
type AppUpdateControls struct {
	Enabled            func() bool
	Check              func()
	AutomaticChecks    func() bool
	SetAutomaticChecks func(bool) error
}

func (s *Settings) Invalidate() {
	s.postSync()
}

func (s *Settings) appUpdateSettings(t *n.Theme) {
	c := n.Current()
	u := s.AppUpdates
	if u == nil {
		return
	}
	n.Column().Key("app-updates").Style(style.Width(style.Fill), style.Margin(configurationSectionGap, 0, 0, 0)).Children(func() {
		settingsHeading(t, "App 更新")
		actionLabel := func() string {
			s.rev.Get()
			if !s.updateCheckedAt.IsZero() && c.Now().Sub(s.updateCheckedAt) < 3*time.Second {
				return "已发起检查"
			}
			return "检查"
		}
		button := configurationRowControl(6).Key("check-app-update").Style(style.Height(configurationRowHeight)).Label("检查 App 更新").Children(func() {
			settingsLinkContentDyn(t, "检查更新", actionLabel)
		})
		s.revealSetting("检查更新", button)
		button.OnClick(func() {
			s.updateCheckedAt = c.Now()
			if s.updateStop != nil {
				s.updateStop()
			}
			s.updateStop = c.After(3*time.Second, func() {
				s.updateStop = nil
				s.Sync()
			})
			s.Sync()
			u.Check()
		})
		s.group(func() {
			s.groupRows = 1 // Keep inter-row divider above 自动检查更新 without a trailing divider below it.
			s.row("自动检查更新", func() {
				onSig := n.NewSignal(u.Enabled() && u.AutomaticChecks())
				n.Watch(func() bool {
					s.rev.Get()
					return u.Enabled() && u.AutomaticChecks()
				}, func(on, _ bool) {
					onSig.Set(on)
				})
				configurationSwitch(onSig).Label("自动检查 App 更新").Disabled(func() bool {
					s.rev.Get()
					return !u.Enabled()
				}).OnChange(func() {
					s.error = ""
					if err := u.SetAutomaticChecks(onSig.Peek()); err != nil {
						s.error = "无法保存更新设置：" + err.Error()
						onSig.Set(u.Enabled() && u.AutomaticChecks())
					}
					s.Sync()
				})
			})
		})
		n.Show(func() bool {
			s.rev.Get()
			return !u.Enabled()
		}, func() {
			n.Text("当前构建未启用自动更新（如开发版或未签名版本）。").Style(style.Width(style.Fill), style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.Margin(6, 0, 0, 0))
		})
	})
}
