package ui

import (
	"errors"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

func (s *Settings) testNotification(enable bool) {
	if s.window == nil || !mygo.NotificationsSupported() {
		s.error = "请启动 Shioji.app 后开启系统通知"
		s.Sync()
		return
	}
	if s.notificationPending {
		return
	}
	s.notificationPending = true
	s.notificationMessage = "等待 macOS 通知授权…"
	s.Sync()
	window := s.window
	silent := !s.owner.Model.Preferences.Notifications.Sound
	go func() {
		err := mygo.NewNotification(mygo.NotificationOptions{ID: "shioji-settings-test", Title: "Shioji", Body: "通知已准备就绪", Silent: silent}).Show()
		window.Update(func() { s.finishNotificationTest(enable, err) })
	}()
}

func (s *Settings) finishNotificationTest(enable bool, err error) {
	s.notificationPending = false
	if err != nil {
		s.notificationMessage = ""
		s.reportNotificationError(err)
		return
	}
	if enable {
		s.owner.Model.Preferences.Notifications.Enabled = true
		s.notificationMessage = "已开启系统通知"
		s.changed()
		return
	}
	s.notificationMessage = "测试通知已发送"
	s.Sync()
}

func (s *Settings) reportNotificationError(err error) {
	if errors.Is(err, mygo.ErrNotificationsDenied) {
		s.error = "macOS 未允许通知，请在系统通知设置中允许 Shioji"
	} else {
		s.error = "无法发送通知：" + err.Error()
	}
	s.Sync()
}

func (s *Settings) notifications(t *n.Theme) {
	p := s.owner.Model.Preferences.Notifications
	notEnabled := func() bool {
		s.rev.Get()
		return !p.Enabled
	}
	settingsGroup(t, func() {
		s.row("系统通知", func() {
			enabledSig := n.NewSignal(p.Enabled || s.notificationPending)
			n.Watch(func() bool {
				s.rev.Get()
				return p.Enabled || s.notificationPending
			}, func(on, _ bool) {
				enabledSig.Set(on)
			})
			configurationSwitch(enabledSig).Label("启用系统通知").Disabled(func() bool {
				s.rev.Get()
				return s.notificationPending
			}).OnChange(func() {
				if enabledSig.Peek() {
					s.testNotification(true)
				} else {
					p.Enabled = false
					s.notificationMessage = ""
					s.changed()
				}
			})
		})
	})
	n.Column().Style(style.Width(style.Fill), style.Margin(configurationSectionGap, 0, 0, 0)).Children(func() {
		settingsHeading(t, "提醒时机")
		settingsGroup(t, func() {
			for _, item := range []struct {
				label string
				value *bool
			}{{"回复完成", &p.Completed}, {"需要回答或授权", &p.Attention}, {"执行失败", &p.Failed}} {
				item := item
				s.row(item.label, func() {
					sig := n.NewSignal(*item.value)
					n.Watch(func() bool {
						s.rev.Get()
						return *item.value
					}, func(on, _ bool) {
						sig.Set(on)
					})
					configurationSwitch(sig).Disabled(notEnabled).Label("通知：" + item.label).OnChange(func() {
						*item.value = sig.Peek()
						s.changed()
					})
				})
			}
		})
	})
	n.Column().Style(style.Width(style.Fill), style.Margin(configurationSectionGap, 0, 0, 0)).Children(func() {
		settingsHeading(t, "显示与声音")
		settingsGroup(t, func() {
			s.row("前台也通知", func() {
				sig := n.NewSignal(p.Foreground)
				n.Watch(func() bool {
					s.rev.Get()
					return p.Foreground
				}, func(on, _ bool) {
					sig.Set(on)
				})
				configurationSwitch(sig).Disabled(notEnabled).Label("通知：前台也通知").Tooltip("包含正在前台查看的会话").OnChange(func() {
					p.Foreground = sig.Peek()
					s.changed()
				})
			})
			s.row("提示音", func() {
				sig := n.NewSignal(p.Sound)
				n.Watch(func() bool {
					s.rev.Get()
					return p.Sound
				}, func(on, _ bool) {
					sig.Set(on)
				})
				configurationSwitch(sig).Disabled(notEnabled).Label("通知提示音").OnChange(func() {
					p.Sound = sig.Peek()
					s.changed()
				})
			})
		})
	})
	n.Row().Style(style.Width(style.Fill), style.Gap(4), style.Margin(configurationSectionGap, 0, 0, 0)).Children(func() {
		configurationAction("发送测试通知").Style(style.MarginStart(-8)).Disabled(func() bool {
			s.rev.Get()
			return !p.Enabled || s.notificationPending
		}).OnClick(func() {
			s.testNotification(false)
		})
		configurationAction("系统通知设置…").OnClick(func() {
			if err := mygo.Shell.OpenExternal("x-apple.systempreferences:com.apple.preference.notifications"); err != nil {
				s.error = err.Error()
				s.Sync()
			}
		})
	})
	n.Show(func() bool {
		s.rev.Get()
		return s.notificationMessage != ""
	}, func() {
		n.Text(func() string {
			s.rev.Get()
			return s.notificationMessage
		}).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.Margin(8, 0, 0, 0))
	})
}
