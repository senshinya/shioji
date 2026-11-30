package ui

import (
	"time"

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
	s.services.Invalidate()
	if s.window != nil {
		s.window.Invalidate()
	}
}

func (s *Settings) appUpdateSettings(c *n.Context, t *n.Theme) {
	u := s.AppUpdates
	if u == nil {
		return
	}
	n.Column(c.Key("app-updates")).FillWidth().Margin(configurationSectionGap, 0, 0, 0).Children(func() {
		settingsHeading(c, t, "App 更新")
		actionLabel := "检查"
		if !s.updateCheckedAt.IsZero() && c.Now().Sub(s.updateCheckedAt) < 3*time.Second {
			c.After(3*time.Second - c.Now().Sub(s.updateCheckedAt))
			actionLabel = "已发起检查"
		}
		button := configurationRowControl(c, 6).Height(configurationRowHeight).Label("检查 App 更新").Children(func() { settingsLinkContent(c, t, "检查更新", actionLabel) })
		s.revealSetting(c, "检查更新", button)
		n.Column(c).FillWidth().Height(.5).Background(t.Border)
		if button.Clicked() {
			s.updateCheckedAt = c.Now()
			u.Check()
		}
		enabled := u.Enabled()
		s.row(c, "自动检查更新", func() {
			on := enabled && u.AutomaticChecks()
			if configurationSwitch(c, &on).Label("自动检查 App 更新").Disabled(!enabled).Changed() {
				s.error = ""
				if err := u.SetAutomaticChecks(on); err != nil {
					s.error = "无法保存更新设置：" + err.Error()
				}
			}
		})
		if !enabled {
			n.Text(c, "当前构建未启用自动更新（如开发版或未签名版本）。").FillWidth().FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted).Margin(6, 0, 0, 0)
		}
	})
}
