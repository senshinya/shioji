package ui

import (
	"shioji/internal/app"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

var workerUpdateIcon = svg("M10 13V2M6 6l4-4 4 4M3 12v5a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-5")

// Use the existing device-details hit area, insets and row rhythm for both actions.
func devicePopoverAction() n.Element {
	return control().Style(s.AlignSelf(s.Stretch), s.Justify(s.Start), s.Height(26), s.Margin(1, -6, 1, -6), s.Padding(0, 6, 0, 6), s.Radius(4))
}

type deviceWorkerUpdateContent struct {
	label, help  string
	busy, failed bool
}

func deviceWorkerUpdateCaption(state *app.DeviceState) (string, bool) {
	service := state.WorkerService
	if service == nil {
		return "", false
	}
	switch service.Phase {
	case app.WorkerAvailable:
		if state.Connected {
			return "更新执行服务", false
		}
	case app.WorkerWaiting:
		return "等待空闲后更新…", false
	case app.WorkerUpdating:
		if label := service.UploadLabel(); label != "" {
			return label + "…", true
		}
		switch service.OperationPhase {
		case "preparing":
			return "正在准备更新…", true
		case "migrating":
			return "正在迁移数据库…", true
		case "applied":
			return "正在重新连接…", true
		case "", "observing":
			return "正在核对更新结果…", true
		default:
			return "正在更新执行服务…", true
		}
	case app.WorkerUpdateFailed:
		return "更新失败，重试", false
	case app.WorkerLegacy:
		if state.Connected && service.Available != nil && (service.Build == nil || service.Build.BuildID != service.Available.BuildID) {
			return "更新执行服务…", false
		}
	}
	return "", false
}

func (v *View) deviceWorkerUpdateAction(t *n.Theme, key string, open *n.Signal[bool]) {
	type updateSnapshot struct {
		content  deviceWorkerUpdateContent
		visible  bool
		disabled bool
	}
	retained := n.NewSignal(deviceWorkerUpdateContent{}).OwnedWrite()
	readSnapshot := func() updateSnapshot {
		v.signals().devicesRev.Get()
		state := v.deviceState(key)
		service := state.WorkerService
		label, busy := deviceWorkerUpdateCaption(state)
		visible := label != ""
		cur := retained.Peek()
		if visible {
			help := service.Message
			if help != "" {
				help += "\n"
			}
			help += "当前构建：" + app.WorkerBuildLabel(service.Build)
			if service.Available != nil {
				help += "\n可用构建：" + app.WorkerBuildLabel(service.Available)
			}
			cur = deviceWorkerUpdateContent{label: label, help: help, busy: busy, failed: service.Phase == app.WorkerUpdateFailed}
			retained.Set(cur)
		}
		disabled := v.Controller == nil || busy || !visible
		if service != nil && service.Phase == app.WorkerWaiting {
			disabled = disabled || !state.Connected || service.OperationID == "" || service.Available == nil
		}
		if service != nil && !state.Connected && service.OperationID == "" {
			disabled = true
		}
		return updateSnapshot{content: cur, visible: visible, disabled: disabled}
	}
	// The row owns the real height. Its siblings and the anchored popup follow
	// directly; do not also ease the popup's size. Padding retains hover insets.
	frame := n.Column().Style(s.AlignSelf(s.Stretch), s.Margin(0, -6, 0, -6), s.Overflow(s.Clip))
	animatedContentHeight(frame, func() bool {
		return readSnapshot().visible
	}, 180*time.Millisecond, func() {
		n.DynamicOn(readSnapshot, func(snap updateSnapshot) {
			cur := snap.content
			label := cur.label
			n.Column().Style(s.Width(s.Fill), s.Padding(0, 6, 0, 6)).Children(func() {
				action := devicePopoverAction().Label("浮层执行服务更新").Tooltip(cur.help).Disabled(snap.disabled).Children(func() {
					color := s.Palette.TextMuted
					if cur.failed {
						color = s.Palette.Danger
					}
					font := n.Font{Family: t.Font, Size: 12, Weight: 400}
					if cur.busy {
						n.Row().Style(s.Gap(6), s.Align(s.Baseline)).Children(func() {
							serviceSpinner(label, font, color).Label("浮层更新图标")
							n.Text(label).Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(color)).Label("浮层更新文字")
						})
					} else {
						inlineIconText(workerUpdateIcon, label, font, 14, 6, color)
					}
				})
				action.OnClick(func() {
					state := v.deviceState(key)
					service := state.WorkerService
					if l, _ := deviceWorkerUpdateCaption(state); l == "" || service == nil {
						return
					}
					switch service.Phase {
					case app.WorkerWaiting:
						if open != nil {
							open.Set(false)
						}
						if service.RequiresSchemaMigration() {
							v.deviceSelected, v.deviceList, v.devices = key, false, true
							v.Sync()
							return
						}
						v.beginWorkerUpdateConfirmation(key, state, true)
					case app.WorkerLegacy:
						if open != nil {
							open.Set(false)
						}
						v.deviceSelected, v.deviceList, v.devices = key, false, true
						v.Sync()
					default:
						if service.RequiresSchemaMigration() && open != nil {
							open.Set(false)
						}
						v.requestWorkerUpdate(key, state)
					}
				})
			})
		})
	})
}
