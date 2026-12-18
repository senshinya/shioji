package ui

import (
	"context"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/attachments"
	"shioji/internal/domain"
)

var saveAttachmentIcon = svg("M10 2v9M6 7l4 4 4-4M4 12v4h12v-4")

func (v *View) outputFile(t *n.Theme, a domain.Attachment) {
	label := "预览文件：" + a.Name
	if a.Kind == domain.ToolAudioResource {
		label = "播放音频：" + a.Name
	}
	surface := codeSurface(t)
	var button n.Element
	button = n.ButtonBase().Key("file:"+a.ID).Style(
		s.Width(s.Fill), s.MaxWidth(360), s.Padding(8, 10), s.Radius(6),
		s.Background(colorCodeSurface),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.FocusVisible(s.Background(s.Palette.SurfaceHover)),
		controlTransition,
	).Label(label)
	button.Children(func() {
		fileResultContents(t, a)
	})
	if p := v.attachmentPreview; p != nil && p.Attachment.ID == a.ID && p.Origin != nil {
		p.Origin.Surface = surface
	}
	button.OnClick(func() {
		if a.Kind == domain.ToolAudioResource {
			source := v.Model.Details[v.Model.SessionID].Session
			v.startLinkedFile(source, &fileLinkState{action: fileLinkOpen, path: a.Name, session: source.ID,
				workspace: source.WorkspaceID, epoch: v.Model.ConnectionEpoch, loading: true}, &a)
			v.Sync()
			return
		}
		theme := *t
		v.openAttachment(a, v.Model.WorkspaceID, button.Bounds(), attachmentPreviewOrigin{Surface: surface, Radius: 6, Content: func() {
			n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(8, 10)).Children(func() { fileResultContents(&theme, a) })
		}})
		v.Sync()
	})
}

func fileResultContents(t *n.Theme, a domain.Attachment) {
	n.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Baseline)).Children(func() {
		font := n.Font{Family: t.Font, Size: 12, Weight: 400}
		inlineSymbol(inlineTagFileIcon, a.Name, font, 14, s.Palette.TextMuted)
		n.Text(a.Name).Style(s.FontSize(12), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Grow(1)).TooltipTruncated()
		n.Text(attachmentSize(a.Size)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	})
}

func (v *View) saveAttachment(p *attachmentPreview) {
	if p.Saving || v.Controller == nil || v.StatePath == "" {
		return
	}
	p.Saving, p.SaveError = true, ""
	target, targetErr := v.Model.AttachmentTarget(v.Controller.Directory, p.WorkspaceID)
	store, parent := v.staging(), v.nativeWindow
	localPath := p.LocalPath
	cache := v.displayCache()
	v.Controller.AttachmentTask(func() app.Update {
		name := p.Attachment.Name
		if filepath.Ext(name) == "" {
			name += map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif"}[p.Attachment.MIME]
		}
		destination, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: parent, Title: "另存到本机", DefaultPath: name, CreateDirectories: true})
		if err == nil && destination != "" && localPath != "" {
			err = attachments.ExportFile(p.Attachment, localPath, destination)
		} else if err == nil && destination != "" {
			err = targetErr
			if err == nil {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				err = cache.Read(ctx, target, store, p.Attachment, func(path string) error {
					return attachments.ExportFile(p.Attachment, path, destination)
				})
			}
		}
		return func(*app.Model) {
			p.Saving = false
			if err != nil {
				p.SaveError = err.Error()
			}
		}
	})
}
