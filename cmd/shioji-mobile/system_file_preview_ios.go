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
	total, done atomic.Int64
}

func (a *mobileApp) beginFileTransfer(parent *mygo.Window, source domain.Session, name string, cancel func()) *mobileFileTransfer {
	root := a.splitRoot()
	if previous := root.filePreviewTransfer; previous != nil {
		previous.dismiss()
	}
	model, epoch := a.model, a.model.ConnectionEpoch
	t := &mobileFileTransfer{root: root, parent: parent, name: name, cancel: cancel,
		current: func() bool {
			return a.model == model && model.ConnectionEpoch == epoch && a.visibleLinkSource(parent, source)
		},
	}
	t.off = parent.OnClosed(t.dismiss)
	root.filePreviewTransfer = t
	parent.Invalidate()
	return t
}

func (t *mobileFileTransfer) finish() {
	if t.root.filePreviewTransfer == t {
		t.root.filePreviewTransfer = nil
		t.off()
		t.parent.Invalidate()
	}
}

func (t *mobileFileTransfer) dismiss() {
	t.cancel()
	t.finish()
}

func (a *mobileApp) fileTransferDialog(c *ui.Context, parent *mygo.Window) {
	t := a.splitRoot().filePreviewTransfer
	if t == nil || t.parent != parent {
		return
	}
	if !t.current() {
		t.dismiss()
		return
	}
	open := true
	dialog := ui.DialogBase(c.Key("file-transfer"), &open, func(backdrop, panel ui.Element) {
		ink := palette(c)
		width, _ := c.Size()
		backdrop.Background(ui.RGBA(0, 0, 0, .28))
		panel.Width(min(float32(360), width-32)).Radius(panelRadius).
			Background(ink.floating).Border(1, ink.line).Padding(16).Label("文件下载")
		ui.Column(c).FillWidth().Gap(10).Children(func() {
			oneLine(c, t.name, controlTextSize, ink.ink).FontWeight(650)
			if t.problem != "" {
				label(c, t.problem, captionTextSize, ink.warning)
			} else if total, done := t.total.Load(), t.done.Load(); total > 0 {
				label(c, fmt.Sprintf("已下载 %s / %s", transferSize(done), transferSize(total)), captionTextSize, ink.secondary).Role(ui.RoleStatus)
				ui.Progress(c, float64(done)/float64(total)).FillWidth().TextColor(ink.secondary)
			} else {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Spinner(c).Size(14, 14).TextColor(ink.secondary)
					label(c, "正在连接所属设备…", captionTextSize, ink.secondary).Role(ui.RoleStatus)
				})
			}
			ui.Row(c).Gap(6).Justify(ui.End).Children(func() {
				secondaryAction(c, "取消", t.dismiss).Label("取消文件下载")
				if t.problem != "" {
					primaryAction(c, "重试", t.retry)
				}
			})
		})
	})
	if dialog.Dismissed() {
		t.dismiss()
	} else if t.problem == "" {
		c.After(80 * time.Millisecond)
	}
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
