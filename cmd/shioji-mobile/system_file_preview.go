//go:build ios || android

package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/attachments"
	"shioji/internal/domain"
)

type mobileFileTransfer struct {
	root        *mobileApp
	parent      *mygo.Window
	name        string
	current     func() bool
	cancel, off func()
	retry       func()
	problem     string
	choice      func()
	total, done atomic.Int64
}

func (a *mobileApp) beginFileTransfer(parent *mygo.Window, source domain.Session, name string, cancel func()) *mobileFileTransfer {
	root := a.splitRoot()
	if previous := root.filePreviewTransfer; previous != nil {
		previous.dismiss()
	}
	model, epoch := a.model, a.model.ConnectionEpoch
	controller, device, generation := a.controller, model.Snapshot.DeviceID, model.Snapshot.Generation
	t := &mobileFileTransfer{root: root, parent: parent, name: name, cancel: cancel,
		current: func() bool {
			return a.model == model && a.controller == controller && model.Snapshot.DeviceID == device && model.Snapshot.Generation == generation && model.ConnectionEpoch == epoch && a.visibleLinkSource(parent, source)
		},
	}
	t.off = parent.OnClosed(t.dismiss)
	root.filePreviewTransfer = t
	a.bump(a.signals().overlayRev)
	return t
}

func (t *mobileFileTransfer) finish() {
	if t.root.filePreviewTransfer == t {
		t.root.filePreviewTransfer = nil
		t.off()
		t.root.bump(t.root.signals().overlayRev)
	}
}

func (t *mobileFileTransfer) dismiss() {
	t.cancel()
	t.finish()
}

func (a *mobileApp) fileTransferDialog(parent *mygo.Window) {
	c := ui.Current()
	activeTransfer := func() *mobileFileTransfer {
		t := a.splitRoot().filePreviewTransfer
		if t == nil || t.parent != parent {
			return nil
		}
		if !t.current() {
			t.dismiss()
			return nil
		}
		return t
	}
	open := ui.NewSignal(activeTransfer() != nil)
	ui.Watch(a.signals().overlayRev.Get, func(_, _ uint64) {
		open.Set(activeTransfer() != nil)
	})
	ui.Watch(open.Get, func(isOpen, wasOpen bool) {
		if wasOpen && !isOpen {
			if t := a.splitRoot().filePreviewTransfer; t != nil && t.parent == parent {
				t.dismiss()
			}
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		size := c.Size()
		backdrop.Style(s.Background(s.RGBA(0, 0, 0, .28)))
		panelMotion := s.Of(
			s.Enter(s.Scale(.94), s.Opacity(0)),
			s.Exit(s.Scale(.96), s.Opacity(0)),
			ui.Animate(&ui.Transition{
				Animation:    ui.Animation{Duration: mobilePanelDuration, Ease: ui.EaseOut},
				ExitDuration: 120 * time.Millisecond,
				ExitEase:     ui.EaseOut,
				Pose:         true,
				Opacity:      true,
			}),
		)
		panel.Style(
			s.Width(func() s.Length { return s.Px(min(float32(360), max(0, size.Get().Width-32))) }),
			s.Radius(panelRadius),
			s.Background(mobilePalette.floating),
			s.BorderWidth(1),
			s.BorderColor(mobilePalette.line),
			s.Padding(16),
			s.Overflow(s.Clip),
			panelMotion,
		).Label("打开文件")
		tick := ui.NewSignal(uint64(0))
		var cancelTimer func()
		var schedule func()
		schedule = func() {
			if cancelTimer != nil {
				cancelTimer()
				cancelTimer = nil
			}
			t := a.splitRoot().filePreviewTransfer
			if t == nil || t.parent != parent || t.choice != nil || t.problem != "" {
				return
			}
			cancelTimer = c.After(80*time.Millisecond, func() {
				tick.Update(func(v uint64) uint64 { return v + 1 })
				schedule()
			})
		}
		schedule()
		ui.Watch(a.signals().overlayRev.Get, func(_, _ uint64) { schedule() })
		ui.OnCleanup(func() {
			if cancelTimer != nil {
				cancelTimer()
			}
		})
		bodyFrame := ui.Column().Key("file-preview-height").Style(s.Width(s.Fill), s.Overflow(s.Clip))
		mobilePanelPresenceReactive(bodyFrame, func() bool { return true }, mobilePanelDuration, func() {
			ui.Dynamic(func() {
				_ = a.signals().overlayRev.Get()
				_ = tick.Get()
				t := activeTransfer()
				if t == nil {
					return
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
					oneLine(t.name, controlTextSize, mobilePalette.ink).Style(s.FontWeight(650))
					if t.choice != nil {
						t.choice()
						return
					}
					if t.problem != "" {
						label(t.problem, captionTextSize, mobilePalette.warning)
					} else if total, done := t.total.Load(), t.done.Load(); total > 0 {
						label(fmt.Sprintf("已下载 %s / %s", transferSize(done), transferSize(total)), captionTextSize, mobilePalette.secondary).Role(ui.RoleStatus)
						ui.ProgressBar(float64(done)/float64(total)).Style(s.Width(s.Fill), s.TextColor(mobilePalette.secondary))
					} else {
						ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.Spinner().Style(s.Width(14), s.Height(14), s.TextColor(mobilePalette.secondary))
							label("正在连接所属设备…", captionTextSize, mobilePalette.secondary).Role(ui.RoleStatus)
						})
					}
					ui.Row().Style(s.Gap(6), s.Justify(s.End)).Children(func() {
						secondaryAction("取消", t.dismiss).Label("取消文件下载")
						if t.problem != "" {
							primaryAction("重试", t.retry)
						}
					})
				})
			})
		})
	})
}

func transferSize(size int64) string {
	if size >= 1<<20 {
		return fmt.Sprintf("%.1f MB", float64(size)/(1<<20))
	}
	return snapshotSize(size)
}

func mobileMarkdownFile(name, mime string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".markdown":
		return true
	}
	return strings.EqualFold(strings.TrimSpace(strings.SplitN(mime, ";", 2)[0]), "text/markdown")
}

func (a *mobileApp) previewAttachment(parent *mygo.Window, session domain.Session, item domain.Attachment, fallback func()) {
	if !a.visibleLinkSource(parent, session) || a.directory == "" {
		return
	}
	model := a.model
	epoch, device, dial := model.ConnectionEpoch, model.Snapshot.DeviceID, a.transcriptAssetDial()
	cache := a.displayAttachmentCache(a.directory)
	originals := attachments.New(filepath.Join(a.directory, "attachments"))
	worker := app.RemoteAttachmentTarget(device, session.WorkspaceID, func(ctx context.Context) (net.Conn, error) {
		if dial == nil {
			return nil, errors.New("连接所属设备后再打开附件")
		}
		return dial(ctx)
	})
	current := func() bool {
		return !a.closed && a.model == model && epoch == model.ConnectionEpoch &&
			a.visibleLinkSource(parent, session)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	unregister := parent.OnClosed(cancel)
	go func() {
		defer cancel()
		var shown *bool
		err := cache.Read(ctx, worker, originals, item, func(local string) error {
			var args map[string]any
			mygo.RunOnMain(func() {
				if current() {
					args = mobilePreviewArgs(parent, local, item.Name, item.MIME)
				}
			})
			if args == nil {
				return nil
			}
			// The cache stays pinned until Quick Look owns its temporary link.
			return uikit.Call(ctx, "quickLook", args, &shown)
		})
		mygo.RunOnMain(func() {
			unregister()
			if !current() {
				return
			}
			if err != nil {
				if a.preview && a.previewResources == nil {
					fallback()
					return
				}
				a.linkError(err)
			} else if shown != nil && !*shown {
				fallback()
			}
		})
	}()
}
