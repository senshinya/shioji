package ui

import (
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

type backgroundChange struct {
	epoch, previous string
	enable          bool
}

type backgroundSnapshot struct {
	service     *domain.BackgroundService
	reachable   bool
	enabled     bool
	busy        bool
	unavailable bool
	pending     bool
	phase       string
	message     string
	change      backgroundChange
	epoch       string
}

func (v *View) backgroundSwitch(t *n.Theme, key string, state *app.DeviceState, setup ...bool) {
	sig := v.signals()
	root := v.splitRoot()
	title := "登录后启动服务"
	if state != nil && state.WorkerService != nil && state.WorkerService.Build != nil && state.WorkerService.Build.OS == "linux" {
		title = "开机后保持运行"
	}
	row := func(label string, control func()) {
		deviceSettingRow(label, "", "", func() {
			size := n.Current().Size()
			n.Column().Style(s.Width(func() s.Length {
				return s.Px(configurationControlWidthFor(configurationDeviceForm, size.Get().Width))
			})).Children(control)
		})
	}
	if len(setup) > 0 && setup[0] {
		row = setupRow
	}

	readSnap := func() backgroundSnapshot {
		sig.devicesRev.Get()
		cur := state
		if live := v.Model.DeviceStates[key]; live != nil {
			cur = live
		}
		var service *domain.BackgroundService
		if cur != nil && cur.WorkerService != nil {
			service = cur.WorkerService.Background
		}
		enabled, busy, unavailable := false, false, true
		phase := ""
		if service != nil {
			phase = service.State
			enabled = service.State == "enabled" || service.State == "requiresApproval"
			busy = service.State == "enabling" || service.State == "disabling"
			unavailable = service.State == "unsupported" || service.State == "unavailable"
		}
		reachable := cur != nil && cur.TransportReachable()
		epoch := ""
		if cur != nil {
			epoch = cur.ConnectionEpoch
		}
		change, pending := root.backgroundChanges[key]
		if pending && (!reachable || epoch != change.epoch || phase != change.previous) {
			delete(root.backgroundChanges, key)
			pending = false
		}
		if phase == "disabling" {
			enabled = true
		}
		message := ""
		if service != nil {
			if service.State != "unavailable" && service.State != "unsupported" {
				message = service.Message
			}
			if service.State == "enabling" {
				message = "正在启用后台服务"
			}
			if service.State == "disabling" {
				message = "正在关闭后台服务"
			}
		}
		if pending {
			message = "正在关闭后台服务"
			if change.enable {
				message = "正在启用后台服务"
			}
		}
		return backgroundSnapshot{
			service:     service,
			reachable:   reachable,
			enabled:     enabled,
			busy:        busy,
			unavailable: unavailable,
			pending:     pending,
			phase:       phase,
			message:     message,
			change:      change,
			epoch:       epoch,
		}
	}

	n.DynamicOn(func() bool { return readSnap().reachable }, func(reachable bool) {
		if !reachable {
			row(title, func() {
				n.Text(func() string {
					switch readSnap().phase {
					case "enabled":
						return "上次已开启"
					case "notRegistered", "notInstalled":
						return "上次未开启"
					case "requiresApproval":
						return "上次等待系统批准"
					default:
						return "状态未知"
					}
				}).Style(s.Width(s.Fill), s.TextAlign(s.End), s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
			})
			return
		}

		initial := n.Untrack(readSnap)
		enabledSig := n.NewSignal(initial.enabled)
		retainedMsg := n.NewSignal(initial.message)
		n.Watch(func() bool { return readSnap().enabled }, func(next, _ bool) {
			if enabledSig.Peek() != next {
				enabledSig.Set(next)
			}
		})
		n.Watch(func() string { return readSnap().message }, func(msg, _ string) {
			if msg != "" {
				retainedMsg.Set(msg)
			}
		})

		row(title, func() {
			n.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
				confirmedConfigurationSwitch(enabledSig, func() bool { return readSnap().enabled }).
					Tooltip(func() string {
						snap := readSnap()
						if snap.unavailable && snap.service != nil {
							return snap.service.Message
						}
						return ""
					}).
					Label(title + "开关").
					Disabled(func() bool {
						snap := readSnap()
						return v.Controller == nil || snap.pending || snap.busy || snap.unavailable
					}).
					OnChange(func() {
						snap := n.Untrack(readSnap)
						want := enabledSig.Peek()
						method := "$background.disable"
						if want {
							method = "$background.enable"
						}
						if v.do(app.Job{ConnectionID: key, Method: method}) {
							if root.backgroundChanges == nil {
								root.backgroundChanges = map[string]backgroundChange{}
							}
							root.backgroundChanges[key] = backgroundChange{epoch: snap.epoch, previous: snap.phase, enable: want}
						} else {
							enabledSig.Set(snap.enabled)
							v.Model.Error = "设备操作繁忙，请重试"
						}
						v.Sync()
					})
			})
		})

		frame := n.Column().Key("message").Style(s.Width(s.Fill), s.Overflow(s.Clip)).Label("后台服务详情")
		animatedContentHeight(frame, func() bool { return readSnap().message != "" }, 180*time.Millisecond, func() {
			n.Column().Style(s.Width(s.Fill), s.Gap(4), fadeStyle(160*time.Millisecond)).Children(func() {
				n.Text(retainedMsg).Style(s.Width(s.Fill), s.FontSize(11), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted)).
					ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
				n.Show(func() bool {
					snap := readSnap()
					return snap.service != nil && (snap.service.State == "requiresApproval" || snap.service.State == "failed" || snap.service.State == "notFound")
				}, func() {
					n.Row().Style(s.Gap(6)).Children(func() {
						n.Show(func() bool {
							snap := readSnap()
							return key == "local" && snap.service != nil && snap.service.State == "requiresApproval"
						}, func() {
							configurationAction("打开系统设置").OnClick(func() {
								if err := mygo.Shell.OpenExternal("x-apple.systempreferences:com.apple.LoginItems-Settings.extension"); err != nil {
									v.Model.Error = err.Error()
									v.Sync()
								}
							})
						})
						configurationAction("重新检测").Label("重新检测后台服务").Disabled(v.Controller == nil).OnClick(func() {
							v.do(app.Job{ConnectionID: key, Method: "$background.status"})
							v.Sync()
						})
					})
				})
			})
		})
	})
}
