package ui

import (
	"context"
	"errors"
	"fmt"
	"shioji/internal/app"
	"shioji/internal/domain"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

type storagePhase uint8

const (
	storageUnloaded storagePhase = iota
	storageLoading
	storageReady
	storageCleaning
	storageCleaned
	storagePartial
	storageFailed
)

type deviceStorageState struct {
	phase        storagePhase
	epoch        string
	request      uint64
	report       *domain.StorageReport
	error        string
	failedClean  bool
	failuresOpen bool
}

func (s *deviceStorageState) busy() bool {
	return s.phase == storageLoading || s.phase == storageCleaning
}
func (s *deviceStorageState) finish(report domain.StorageReport, err error, clean bool) {
	if err != nil {
		s.phase = storageFailed
		s.error = err.Error()
		s.failedClean = clean
		return
	}
	s.report = &report
	s.error = ""
	s.failedClean = false
	s.failuresOpen = false
	s.phase = storageReady
	if clean {
		s.phase = storageCleaned
		if len(report.Failures) > 0 {
			s.phase = storagePartial
		}
	}
}

func (v *View) deviceStorage(t *n.Theme, key string, device *app.DeviceState) {
	if v.deviceStorageStates == nil {
		v.deviceStorageStates = map[string]*deviceStorageState{}
	}
	s := v.deviceStorageStates[key]
	if s == nil || s.epoch != device.ConnectionEpoch {
		s = &deviceStorageState{epoch: device.ConnectionEpoch}
		v.deviceStorageStates[key] = s
	}
	reason := ""
	if !device.Connected {
		reason = "设备未连接"
	} else if device.WorkerMinor < 31 {
		reason = "更新执行服务后可管理存储"
	}
	available := reason == "" && v.Controller != nil
	if s.phase == storageUnloaded && available {
		v.readDeviceStorage(key, s, false)
	}
	v.storageGroup(t, "存储用量", s, available, reason, func(clean bool) { v.readDeviceStorage(key, s, clean, true) })
	if key != "local" {
		return
	}
	if v.clientStorageState == nil {
		v.clientStorageState = &deviceStorageState{}
	}
	local := v.clientStorageState
	clientAvailable := v.Controller != nil && v.StatePath != ""
	if local.phase == storageUnloaded && clientAvailable {
		v.readClientStorage(local, false)
	}
	v.storageGroup(t, "本机显示缓存", local, clientAvailable, "", func(clean bool) { v.readClientStorage(local, clean) })
}

func (v *View) readDeviceStorage(key string, s *deviceStorageState, clean bool, refresh ...bool) {
	if v.Controller == nil || s.busy() {
		return
	}
	target, err := v.Model.StorageTarget(v.Controller.Directory, key)
	if err != nil {
		s.finish(domain.StorageReport{}, err, clean)
		return
	}
	s.phase = storageLoading
	if clean {
		s.phase = storageCleaning
	}
	s.error = ""
	s.request++
	request := s.request
	epoch := s.epoch
	v.bump(v.signals().devicesRev)
	controller := v.Controller
	controller.AttachmentTask(func() app.Update {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var report domain.StorageReport
		var err error
		if target.SSH != nil {
			routed, routeErr := controller.TailnetSSH(*target.SSH)
			target.SSH, err = &routed, routeErr
		}
		if err == nil {
			report, err = target.Read(ctx, clean, refresh...)
		}
		return func(m *app.Model) {
			v.applyStorageResult(m, key, s, epoch, request, report, err, clean)
		}
	})
}

func (v *View) applyStorageResult(m *app.Model, key string, s *deviceStorageState, epoch string, request uint64, report domain.StorageReport, err error, clean bool) {
	device := m.DeviceStates[key]
	if v.deviceStorageStates[key] != s || s.epoch != epoch || s.request != request || device == nil || !device.Connected || device.ConnectionEpoch != epoch {
		return
	}
	s.finish(report, err, clean)
	v.bump(v.signals().devicesRev)
}

func (v *View) readClientStorage(s *deviceStorageState, clean bool) {
	if v.Controller == nil || v.StatePath == "" || s.busy() {
		return
	}
	s.phase = storageLoading
	if clean {
		s.phase = storageCleaning
	}
	s.error = ""
	s.request++
	request := s.request
	v.bump(v.signals().devicesRev)
	cache := v.displayCache()
	linkedDirectory := v.linkedFileDirectory()
	v.Controller.AttachmentTask(func() app.Update {
		report, err := cache.Storage(clean)
		linked, linkedErr := app.LinkedFileStorage(linkedDirectory, clean)
		report.Usage.PreviewBytes += linked.Usage.PreviewBytes
		report.FreedBytes += linked.FreedBytes
		report.Failures = append(report.Failures, linked.Failures...)
		err = errors.Join(err, linkedErr)
		return func(*app.Model) {
			if s.request != request {
				return
			}
			s.finish(report, err, clean)
			v.bump(v.signals().devicesRev)
		}
	})
}

func storageCapacity(bytes int64) string {
	if bytes < 1024 {
		return fmt.Sprintf("%d B", bytes)
	}
	if bytes < 1<<20 {
		return fmt.Sprintf("%.1f KB", float64(bytes)/(1<<10))
	}
	if bytes < 1<<30 {
		return fmt.Sprintf("%.0f MB", float64(bytes)/(1<<20))
	}
	return fmt.Sprintf("%.2f GB", float64(bytes)/(1<<30))
}

func (v *View) storageGroup(t *n.Theme, title string, s *deviceStorageState, available bool, reason string, run func(bool)) {
	c := n.Current()
	client := title == "本机显示缓存"
	n.Column().Key(title).Style(style.Width(style.Fill), style.Gap(0)).Label(title + "区域").Children(func() {
		deviceHeading(title, func() {
			n.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
				iconButton(refreshIcon, "刷新"+title+"统计").Disabled(!available || s.busy()).OnClick(func() {
					run(false)
				})
				if !client {
					value := "—"
					if s.report != nil {
						value = "共 " + storageCapacity(s.report.Usage.Total())
					}
					total := storageValue(t, value)
					if s.report != nil && !s.report.MeasuredAt.IsZero() {
						total.Tooltip("统计于 " + s.report.MeasuredAt.Local().Format("15:04:05"))
					}
				}
			})
		})
		if client {
			v.storageUsageRow(t, "预览与缩略图", s, func(u domain.StorageUsage) int64 { return u.PreviewBytes })
		} else {
			v.storageUsageRow(t, "会话与附件", s, func(u domain.StorageUsage) int64 { return u.RetainedBytes })
			v.storageUsageRow(t, "可重建预览", s, func(u domain.StorageUsage) int64 { return u.PreviewBytes })
			v.storageUsageRow(t, "过期未完成上传", s, func(u domain.StorageUsage) int64 { return u.UploadBytes })
			v.storageUsageRow(t, "历史日志", s, func(u domain.StorageUsage) int64 { return u.LogBytes })
		}
		row := n.Row().Key("cleanup-line").Style(style.Width(style.Fill), style.Height(configurationRowHeight), style.Gap(12), style.Align(style.Center))
		row.Children(func() {
			value := "可回收 —"
			if s.report != nil {
				value = "可回收 " + storageCapacity(s.report.Usage.Reclaimable())
			}
			if client {
				value = "这台 Mac"
			}
			storageValue(t, value).Style(style.Grow(1))
			caption := "暂不可用"
			if available {
				caption = "无需清理"
				if s.report != nil && s.report.Usage.Reclaimable() > 0 {
					caption = "清理可回收内容"
					if client {
						caption = "清理缓存"
					}
				}
			}
			switch s.phase {
			case storageLoading:
				caption = "正在统计…"
			case storageCleaning:
				caption = "清理中…"
			case storageCleaned, storagePartial:
				caption = "已释放 " + storageCapacity(s.report.FreedBytes)
			case storageFailed:
				caption = "统计失败 · 重试"
				if s.failedClean {
					caption = "清理失败 · 重试"
				}
			}
			canClean := s.report != nil && s.report.Usage.Reclaimable() > 0 && (s.phase == storageReady || s.phase == storageFailed)
			canRetry := s.phase == storageFailed
			if !available {
				caption = reason
				if reason == "更新执行服务后可管理存储" {
					caption = "需更新执行服务"
				}
				if caption == "" {
					caption = "暂不可用"
				}
			}
			label := "清理设备可回收内容"
			if client {
				label = "清理本机显示缓存"
			}
			// Keep the status outside the disabled hit target so a completed
			// result remains readable and shares the running caption's baseline.
			var button n.Element
			actionable := available && !s.busy() && (canClean || canRetry)
			actionRowAttrs := []style.Attr{style.Height(configurationControlHeight), style.NoShrink(true), style.Align(style.Center), style.Justify(style.End)}
			if actionable {
				actionRowAttrs = append(actionRowAttrs, style.Padding(0, 10), style.Justify(style.Center), style.Radius(configurationFieldRadius), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border))
			}
			actionRow := n.Row().Key("cleanup-action").Style(actionRowAttrs...)
			actionRow.Children(func() {
				button = control(configurationFieldRadius).Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Bottom(0)).Disabled(!actionable).Label(label).Description(caption).Tooltip(reason)
				n.Row().Style(style.Height(20), style.Gap(0), style.Align(style.Baseline), style.Justify(style.End)).Label(title + "清理状态").Children(func() {
					font := n.Font{Family: t.Font, Size: 12, Weight: 400}
					extent := float32(0)
					if s.busy() {
						extent = 1
					}
					serviceSpinner(caption, font, style.Palette.TextMuted).Style(style.Width(20*extent), style.Height(20), style.Overflow(style.Clip), style.Opacity(extent))
					captionColor := style.Palette.TextMuted
					if actionable {
						captionColor = style.Palette.Text
					}
					text := n.Text(caption).Key("caption").Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(captionColor))
					if !n.Untrack(c.Preferences).ReduceMotion {
						text.ContentTransition(n.ContentTransition{Animation: motionAnimation(180 * time.Millisecond)})
					}
				})
			})
			button.OnClick(func() {
				run(s.phase != storageFailed || s.failedClean)
			})
		})
		v.storageFailures(t, s, available, run)
	})
}

func storageValue(t *n.Theme, value string) n.Element {
	c := n.Current()
	e := n.Text(value).Style(style.FontSize(12), style.FixedLineHeight(20), style.FontFeatures("tnum"), style.TextColor(style.Palette.TextMuted))
	if !n.Untrack(c.Preferences).ReduceMotion {
		e.ContentTransition(n.ContentTransition{Numeric: true, Animation: motionAnimation(260 * time.Millisecond)})
	}
	return e
}

func (v *View) storageUsageRow(t *n.Theme, label string, s *deviceStorageState, read func(domain.StorageUsage) int64) {
	note := ""
	if label == "会话与附件" {
		note = "原件保留"
	}
	deviceInfoRow(label, note, func() {
		value := "—"
		if s.report != nil {
			value = storageCapacity(read(s.report.Usage))
		}
		e := storageValue(t, value)
		if label == "会话与附件" {
			e.Tooltip("保留原件，不参与清理")
		}
	})
}

func (v *View) storageFailures(t *n.Theme, s *deviceStorageState, available bool, run func(bool)) {
	var failures []domain.StorageFailure
	if s.report != nil {
		failures = s.report.Failures
	}
	if s.error != "" {
		failures = []domain.StorageFailure{{Reason: s.error}}
	}
	frame := n.Column().Key("failure-area").Style(style.Width(style.Fill), style.Overflow(style.Clip))
	openSig := n.NewSignal(s.failuresOpen)
	animatedContentHeight(frame, func() bool { return len(failures) > 0 }, 260*time.Millisecond, func() {
		if len(failures) == 0 {
			return
		}
		n.Row().Key("failure-header").Style(style.Width(style.Fill), style.Height(32), style.Align(style.Center)).Children(func() {
			caption := fmt.Sprintf("%d 项未清理", len(failures))
			if s.error != "" {
				caption = "查看原因"
			}
			button := control(5).Style(style.Height(28), style.Padding(0, 0, 0, 0)).Label("展开存储清理失败详情").Children(func() {
				n.Row().Style(style.Gap(6), style.Align(style.Baseline)).Children(func() {
					inlineSymbolRotated(chevron, caption, n.Font{Family: t.Font, Size: 12, Weight: 400}, 12, style.Palette.TextMuted, nonMotionAnimation(180*time.Millisecond), func() float32 {
						if openSig.Get() {
							return 0
						}
						return -90
					})
					n.Text(caption).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
				})
			})
			button.OnClick(func() {
				next := !openSig.Peek()
				s.failuresOpen = next
				openSig.Set(next)
			})
			n.Spacer().Style(style.Grow(1))
			configurationAction("重试").Style(style.MarginEnd(-8)).Disabled(!available || s.busy()).OnClick(func() {
				run(s.error == "" || s.failedClean)
			})
		})
		n.Show(openSig.Get, func() {
			n.Column().Key("failure-details").Style(style.Width(style.Fill), style.Radius(6), style.Background(style.Palette.Surface), style.Padding(4, 12, 8, 12), fadeStyle(160*time.Millisecond)).Children(func() {
				for _, failure := range failures {
					n.Row().Style(style.Width(style.Fill), style.MinHeight(32), style.Gap(12), style.Align(style.Baseline)).Children(func() {
						if failure.Name != "" {
							n.Text(failure.Name).Style(style.SingleLine(true), style.MinWidth(0), style.Grow(1), style.FontSize(11)).TooltipTruncated()
						}
						n.Text(failure.Reason).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.Danger), style.MinWidth(0))
					})
				}
			})
		})
	})
}

func (v *View) deviceArchiveRetention(t *n.Theme, key string) {
	m := v.Model
	n.Dynamic(func() {
		v.signals().devicesRev.Get()
		for _, device := range m.ArchiveRetentionDevices() {
			if device.ConnectionID != key {
				continue
			}
			v.archiveRetentionRow(t, device)
			return
		}
	})
}

func (v *View) archiveRetentionRow(t *n.Theme, device app.ArchiveRetentionDevice) {
	m := v.Model
	key := device.ConnectionID
	value, hint, status := "待确认", "", ""
	if device.Policy != nil {
		value = app.ArchiveRetentionLabel(device.Policy.Days)
		hint = app.ArchiveRetentionHint(device.Policy.Days)
		if !device.Connected {
			value = "上次确认 " + value
		}
	}
	change, pending := m.ArchivePolicyChanges[device.DeviceID]
	switch {
	case device.DeviceID == "":
		status = "连接设备后可设置"
	case device.Connected && !device.Supported:
		status = "当前执行服务版本不支持设置归档保留期"
	case pending && (device.Policy == nil || device.Policy.Days != change.Days):
		target := app.ArchiveRetentionLabel(change.Days)
		if change.Days != 0 {
			target = " " + target
		}
		switch {
		case change.Error != "":
			status = "同步失败。" + change.Error
		case !device.Connected:
			status = "重连后同步为" + target
		default:
			status = "待同步为" + target
		}
	case !device.Connected:
		status = "离线"
	}
	var choices []menuChoice
	for _, days := range app.ArchiveRetentionChoices() {
		choices = append(choices, menuChoice{id: fmt.Sprint(days), name: app.ArchiveRetentionLabel(days), checked: device.Policy != nil && device.Policy.Days == days, choose: func() {
			if err := m.SetDeviceArchiveRetention(device.DeviceID, days); err != nil {
				m.Error = err.Error()
			} else {
				root := v.splitRoot()
				root.queueState()
				root.syncArchivePolicies()
			}
			v.bump(v.signals().devicesRev)
		}})
	}
	deviceSettingRow("归档保留期", hint, status, func() {
		button := configurationInlinePicker("设置归档保留期 · "+device.Name, func() string { return value }, func() bool { return !device.CanSet() }).Style(style.NoShrink(true))
		v.choiceMenu(t, "retention:"+key, button, choices)
	})
}
