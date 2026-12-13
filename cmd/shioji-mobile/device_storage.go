//go:build ios || android

package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

type mobileDeviceStorage struct {
	device, epoch string
	remote        *mobileStorageReport
	local         mobileStorageReport
	localStarted  bool
}

type mobileStorageReport struct {
	report         *domain.StorageReport
	err            error
	busy, cleaning bool
	confirming     bool
	failuresOpen   *ui.Signal[bool]
	rev            *ui.Signal[uint64]
}

func (s *mobileStorageReport) ensureSignals() {
	if s.rev == nil {
		s.rev = ui.NewSignal(uint64(0))
	}
	if s.failuresOpen == nil {
		s.failuresOpen = ui.NewSignal(false)
	}
}

func (s *mobileStorageReport) bump() {
	s.ensureSignals()
	s.rev.Update(func(v uint64) uint64 { return v + 1 })
}

func (a *mobileApp) deviceStorage() *mobileDeviceStorage {
	s := &mobileDeviceStorage{remote: &mobileStorageReport{}}
	s.remote.ensureSignals()
	s.local.ensureSignals()
	if a.preview {
		s.remote.report = &domain.StorageReport{Usage: domain.StorageUsage{
			RetainedBytes: 1610 << 20, UploadBytes: 280 << 20, LogBytes: 32 << 20,
		}}
		s.local.report = &domain.StorageReport{Usage: domain.StorageUsage{PreviewBytes: 38 << 20}}
	}
	return s
}

func (a *mobileApp) deviceStorageReason() (string, string, string, *app.Controller) {
	device, epoch, owner := a.model.Snapshot.DeviceID, a.model.ConnectionEpoch, a.controller
	reason := ""
	if !a.preview {
		if !a.model.Connected || owner == nil || device == "" {
			if owner != nil && device != "" && isMobileTransientPhase(a.connectionPhase()) {
				reason = mobileConnectionLabel(a.connectionPhase())
			} else {
				reason = "设备未连接"
			}
		} else if a.model.WorkerMinor < 31 {
			reason = "更新执行服务后可管理存储"
		}
	}
	return reason, device, epoch, owner
}

func (a *mobileApp) deviceStorageView(w *mygo.Window, s *mobileDeviceStorage) {
	s.remote.ensureSignals()
	s.local.ensureSignals()
	a.capturePost()

	remoteRun := func(clean, refresh bool) {
		reason, device, epoch, owner := a.deviceStorageReason()
		valid := func() bool {
			return a.pageCurrent(w) && (a.preview || a.model.Connected &&
				a.model.Snapshot.DeviceID == device && a.model.ConnectionEpoch == epoch && a.controller == owner)
		}
		if reason != "" || !valid() || s.remote.busy {
			return
		}
		if a.preview {
			s.remote.preview(clean)
			s.remote.bump()
			return
		}
		target := app.RemoteStorageTarget(device, owner.DialDeviceStream)
		s.remote.run(a, clean, true, valid, func() (domain.StorageReport, error) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			return target.Read(ctx, clean, refresh)
		})
	}
	localRun := func(clean bool) {
		if !a.pageCurrent(w) || s.local.busy {
			return
		}
		if a.preview {
			s.local.preview(clean)
			s.local.bump()
			return
		}
		targets := a.displayStorageTargets()
		s.local.run(a, clean, true, func() bool { return a.pageCurrent(w) }, func() (domain.StorageReport, error) {
			return readMobileDisplayStorage(targets, clean)
		})
	}

	type storageEpochKey struct {
		reason, device, epoch string
	}
	readEpoch := func() storageEpochKey {
		_ = a.signals().devicesRev.Get()
		reason, device, epoch, _ := a.deviceStorageReason()
		return storageEpochKey{reason: reason, device: device, epoch: epoch}
	}
	triggerRemoteForEpoch := func(k storageEpochKey) {
		if k.reason == "" && !a.preview && (s.device != k.device || s.epoch != k.epoch) {
			s.device, s.epoch = k.device, k.epoch
			s.remote = &mobileStorageReport{}
			s.remote.ensureSignals()
			remoteRun(false, false)
		}
	}
	ui.Watch(readEpoch, func(next, _ storageEpochKey) {
		triggerRemoteForEpoch(next)
	})
	if initial := ui.Untrack(readEpoch); initial.reason == "" && !a.preview && (s.device != initial.device || s.epoch != initial.epoch) {
		a.post(func() { triggerRemoteForEpoch(initial) })
	}
	if !a.preview && !s.localStarted {
		s.localStarted = true
		a.post(func() { localRun(false) })
	}

	ui.Column().Key("remote-storage").Children(func() {
		ui.Dynamic(func() {
			_ = a.signals().devicesRev.Get()
			s.remote.ensureSignals()
			_ = s.remote.rev.Get()
			reason, device, epoch, owner := a.deviceStorageReason()
			valid := func() bool {
				return a.pageCurrent(w) && (a.preview || a.model.Connected &&
					a.model.Snapshot.DeviceID == device && a.model.ConnectionEpoch == epoch && a.controller == owner)
			}
			s.remote.heading("存储", reason == "", true, func() { remoteRun(false, true) })
			s.remote.usageRow("会话与附件", func(u domain.StorageUsage) int64 { return u.RetainedBytes })
			s.remote.usageRow("可重建预览", func(u domain.StorageUsage) int64 { return u.PreviewBytes })
			s.remote.usageRow("过期未完成上传", func(u domain.StorageUsage) int64 { return u.UploadBytes })
			s.remote.usageRow("历史日志", func(u domain.StorageUsage) int64 { return u.LogBytes })
			s.remote.cleanupRow("清理缓存", reason, func(clean bool) {
				if !clean {
					remoteRun(false, true)
					return
				}
				if !valid() || s.remote.confirming {
					return
				}
				s.remote.confirming = true
				ctx, cancel := context.WithCancel(context.Background())
				unregister := w.OnClosed(cancel)
				args := map[string]any{"window": w.NativeHandle(), "title": "清理设备缓存？",
					"detail": "将清理可重建预览、过期未完成上传和历史日志。"}
				go func() {
					defer cancel()
					var confirmed bool
					err := uikit.Call(ctx, "confirmStorageCleanup", args, &confirmed)
					a.post(func() {
						unregister()
						if !valid() {
							return
						}
						s.remote.confirming = false
						if err != nil {
							s.remote.err, s.remote.cleaning = err, true
							s.remote.bump()
						} else if confirmed {
							remoteRun(true, false)
						}
					})
				}()
			})
		})
	})
	ui.Column().Key("local-storage").Children(func() {
		ui.Dynamic(func() {
			s.local.ensureSignals()
			_ = s.local.rev.Get()
			s.local.heading("本机显示缓存", true, false, func() { localRun(false) })
			s.local.usageRow("预览与缩略图", func(u domain.StorageUsage) int64 { return u.PreviewBytes })
			s.local.cleanupRow("清理本机显示缓存", "", localRun)
		})
	})
}

func (s *mobileStorageReport) run(a *mobileApp, clean, notify bool, current func() bool, read func() (domain.StorageReport, error)) {
	s.ensureSignals()
	s.err, s.busy, s.cleaning = nil, true, clean
	if notify {
		s.failuresOpen.Set(false)
		s.bump()
	}
	go func() {
		report, err := read()
		a.post(func() {
			s.busy = false
			if !current() {
				return
			}
			s.err = err
			if err == nil {
				s.report = &report
			}
			s.bump()
		})
	}()
}

func (s *mobileStorageReport) preview(clean bool) {
	s.ensureSignals()
	s.cleaning = clean
	s.failuresOpen.Set(false)
	if clean && s.report != nil {
		s.report = &domain.StorageReport{
			Usage:      domain.StorageUsage{RetainedBytes: s.report.Usage.RetainedBytes},
			FreedBytes: s.report.Usage.Reclaimable(),
		}
	}
}

func (s *mobileStorageReport) heading(title string, available, showTotal bool, refresh func()) {
	ui.Spacer().Key("heading-top").Style(style.Height(17), style.NoShrink(true))
	ui.Row().Key("heading").Style(style.MinHeight(mobileTapSize), style.Align(style.Center), style.Gap(8)).Children(func() {
		label(title, controlTextSize, mobilePalette.ink).Style(style.FontWeight(620), style.Grow(1), style.MinWidth(0))
		if showTotal && s.report != nil {
			oneLine("共 "+mobileStorageCapacity(s.report.Usage.Total()), captionTextSize, mobilePalette.secondary)
		}
		iconButton("刷新"+title+"统计", refreshSymbol, 16, refresh).Disabled(!available || s.busy)
	})
}

func (s *mobileStorageReport) usageRow(title string, measure func(domain.StorageUsage) int64) {
	capacity := "—"
	if s.report != nil {
		capacity = mobileStorageCapacity(measure(s.report.Usage))
	}
	deviceLoadRow(title, "", capacity, nil).Key("usage-" + title)
}

func (s *mobileStorageReport) cleanupRow(title, unavailable string, run func(bool)) {
	s.ensureSignals()
	capacity := "—"
	if s.report != nil {
		capacity = mobileStorageCapacity(s.report.Usage.Reclaimable())
	}
	caption := "无需清理"
	canClean, retry := s.report != nil && s.report.Usage.Reclaimable() > 0, s.err != nil
	switch {
	case unavailable != "":
		caption = unavailable
	case s.busy && s.cleaning:
		caption = "清理中…"
	case s.busy:
		caption = "正在统计…"
	case retry && s.cleaning:
		caption = "清理失败 · 重试"
	case retry:
		caption = "统计失败 · 重试"
	case s.cleaning && s.report != nil:
		caption = "已释放 " + mobileStorageCapacity(s.report.FreedBytes)
	case canClean:
		caption = title
	}
	ui.Row().Key("cleanup").Style(style.MinHeight(func() float32 { return max(formRowHeight, mobileTapSize()) }), style.Align(style.Center), style.Gap(8)).Children(func() {
		ui.Row().Key("reclaimable").Style(style.Grow(1), style.Gap(6), style.Align(style.Baseline), style.MinWidth(0), style.Wrap(true)).Children(func() {
			label("可回收", controlTextSize, mobilePalette.ink)
			oneLine(capacity, captionTextSize, mobilePalette.secondary)
		})
		if unavailable == "" && !s.busy && (retry || canClean && !s.cleaning) {
			action(caption, func() { run(!retry || s.cleaning) }).Key("cleanup-action").Style(style.Padding(0, 0, 0, 0))
		} else {
			label(caption, controlTextSize, mobilePalette.secondary).Key("cleanup-status").Role(ui.RoleStatus)
		}
	})

	var failures []domain.StorageFailure
	if s.err != nil {
		failures = []domain.StorageFailure{{Reason: friendlyMobileError(s.err.Error())}}
	} else if s.report != nil {
		failures = s.report.Failures
	}
	if len(failures) == 0 {
		return
	}
	ui.Row().Key("failures").Style(style.MinHeight(mobileTapSize), style.Align(style.Center), style.Gap(12)).Children(func() {
		headingTitle := "查看原因"
		if s.err == nil {
			headingTitle = fmt.Sprintf("%d 项未清理", len(failures))
		}
		action(headingTitle, func() { s.failuresOpen.Set(!s.failuresOpen.Get()) }).Style(style.Padding(0, 0, 0, 0), style.Grow(1), style.Justify(style.Start))
		if s.err == nil {
			action("重试", func() { run(true) }).Key("failures-retry").Disabled(unavailable != "" || s.busy)
		}
	})
	mobileDisclosureBody(s.failuresOpen.Get, func() {
		for i, failure := range failures {
			reason := failure.Reason
			if failure.Name != "" {
				reason = failure.Name + " · " + reason
			}
			label(reason, controlTextSize, mobilePalette.secondary).Key(fmt.Sprintf("failure-%d", i)).Style(style.Padding(10, 0))
		}
	})
}

func mobileStorageCapacity(count int64) string {
	switch {
	case count < 1<<10:
		return fmt.Sprintf("%d B", count)
	case count < 1<<20:
		return fmt.Sprintf("%.1f KB", float64(count)/(1<<10))
	case count < 1<<30:
		return fmt.Sprintf("%.0f MB", float64(count)/(1<<20))
	default:
		return fmt.Sprintf("%.2f GB", float64(count)/(1<<30))
	}
}

type mobileDisplayStorage struct {
	attachments *app.AttachmentCache
	linkedFiles string
}

func (a *mobileApp) openLocalStorage(parent *mygo.Window) {
	storage := a.deviceStorage()
	var w *mygo.Window
	local := func(clean bool) {
		if !a.pageCurrent(w) || storage.local.busy {
			return
		}
		if a.preview {
			storage.local.preview(clean)
			storage.local.bump()
			return
		}
		targets := a.displayStorageTargets()
		storage.local.run(a, clean, true, func() bool { return a.pageCurrent(w) }, func() (domain.StorageReport, error) {
			return readMobileDisplayStorage(targets, clean)
		})
	}
	w = a.page(settingsLocalStorage, func() {
		a.capturePost()
		if !a.preview && !storage.localStarted {
			storage.localStarted = true
			a.post(func() { local(false) })
		}
		mobilePageBody(func() {
			ui.Dynamic(func() {
				storage.local.ensureSignals()
				_ = storage.local.rev.Get()
				storage.local.heading("本机显示缓存", true, false, func() { local(false) })
				storage.local.usageRow("预览与缩略图", func(u domain.StorageUsage) int64 { return u.PreviewBytes })
				storage.local.cleanupRow("清理本机显示缓存", "", local)
				mobileMessage("清理本机缓存不会删除远程设备上的会话或文件，需要时会重新加载。")
			})
		})
	})
	a.pushNative(parent, w)
}

func (a *mobileApp) displayStorageTargets() []mobileDisplayStorage {
	root := a.splitRoot()
	directories := map[string]bool{}
	targets := make([]mobileDisplayStorage, 0, len(root.savedDevices.Devices)+1)
	add := func(directory string) {
		if directory == "" || directories[directory] {
			return
		}
		directories[directory] = true
		targets = append(targets, mobileDisplayStorage{
			attachments: a.displayAttachmentCache(directory),
			linkedFiles: filepath.Join(directory, "cache", "linked-files"),
		})
	}
	add(a.directory)
	add(root.rootDirectory)
	for _, device := range root.savedDevices.Devices {
		if directory, err := mobileDeviceDirectory(root.rootDirectory, device.Slot); err == nil {
			add(directory)
		}
	}
	return targets
}

func readMobileDisplayStorage(targets []mobileDisplayStorage, clean bool) (domain.StorageReport, error) {
	var report domain.StorageReport
	var errs error
	merge := func(part domain.StorageReport, err error) {
		report.Usage.PreviewBytes += part.Usage.PreviewBytes
		report.FreedBytes += part.FreedBytes
		report.Failures = append(report.Failures, part.Failures...)
		errs = errors.Join(errs, err)
	}
	for _, target := range targets {
		merge(target.attachments.Storage(clean))
		merge(app.LinkedFileStorage(target.linkedFiles, clean))
	}
	return report, errs
}
