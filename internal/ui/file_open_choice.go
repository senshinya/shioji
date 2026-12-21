package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

const (
	previewFileLabel   = "在 Shioji 中预览"
	systemFileLabel    = "用系统默认应用打开"
	outsideFileWarning = "文件不在本会话允许的目录内。授权仅限本次。"
)

// Snapshot cards have no device path to authorize. Keep their verified content
// and zoom origin instead of resolving their display name as a file link.
func (v *View) chooseSnapshot(a domain.Attachment, preview func()) {
	source := v.Model.Details[v.Model.SessionID].Session
	v.cancelFileLink()
	v.fileLink = &fileLinkState{
		session: source.ID, workspace: source.WorkspaceID, epoch: v.Model.ConnectionEpoch,
		connection: v.Model.WorkspaceConnection(source.WorkspaceID),
		path:       a.Name, snapshot: &a, previewSnapshot: preview,
		choice: &protocol.FileChoice{Resource: domain.FileResource{Path: a.SourcePath, Name: a.Name, Size: a.Size, MIME: a.MIME}},
	}
	v.bump(v.signals().overlayRev)
}

func canPreviewFile(m domain.FileResource) bool {
	if m.Size == 0 {
		return markdownFileName(m.Name)
	}
	switch m.MIME {
	case "image/png", "image/gif", "image/jpeg":
		return m.Size <= 8<<20
	}
	if m.Size > 128<<10 || systemFilePreview(m.Name) || m.MIME == "application/pdf" || strings.HasPrefix(m.MIME, "image/") || strings.HasPrefix(m.MIME, "audio/") || strings.HasPrefix(m.MIME, "video/") {
		return false
	}
	return strings.HasPrefix(m.MIME, "text/") || m.MIME == "application/json" || m.MIME == "application/xml" || m.MIME == "application/javascript" || defaultFileApplication(m.Name) || m.MIME == ""
}

func (v *View) confirmFileChoice(link *fileLinkState, action fileLinkAction) {
	if !v.fileLinkCurrent(link) || link.loading || link.choice == nil || link.result != nil || link.error != "" {
		return
	}
	if action == fileLinkPreview && link.previewSnapshot != nil {
		v.cancelFileLink()
		link.previewSnapshot()
		v.Sync()
		return
	}
	// An external HTML file only grants the single document, never its siblings.
	if action == fileLinkOpen && link.action == fileLinkBrowser && link.choice.Challenge == "" {
		action = fileLinkBrowser
	}
	link.action = action
	v.startLinkedFile(v.Model.Details[link.session].Session, link)
}

func (v *View) fileOpenChoice(t *n.Theme, link *fileLinkState) {
	m := link.choice.Resource
	remote := link.connection != "" && link.connection != "local"
	device, glyph := "这台 Mac", laptopDeviceIcon
	if remote {
		device = v.remoteDeviceName(v.Model.ConnectionDeviceID(link.connection))
		glyph = serverDeviceIcon
	}
	preview := canPreviewFile(m)
	if link.snapshot != nil {
		preview = link.snapshot.Kind != domain.ToolAudioResource
	}
	system := defaultFileApplication(m.Name) && (link.snapshot == nil || link.snapshot.Kind != domain.PathAttachmentResource)
	rowFont := n.Font{Family: t.Font, Size: 12}
	n.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Baseline)).Children(func() {
		inlineIconText(inlineTagFileIcon, m.Name, n.Font{Family: t.Font, Size: 15, Weight: 500}, 16, 6, s.Palette.Text).Style(s.MinWidth(0), s.Grow(1), s.Ellipsis("…")).TooltipTruncated()
		inlineIconText(glyph, device, rowFont, 14, 5, s.Palette.TextMuted).Style(s.MaxWidth(128), s.Ellipsis("…")).TooltipTruncated()
	})
	if m.Path != "" {
		n.ScrollView().Key("file-choice-path").Style(s.Width(s.Fill), s.MaxHeight(90)).Children(func() {
			n.Text(m.Path).Style(s.Width(s.Fill), s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted)).Tooltip(m.Path)
		})
	}
	if remote {
		note := "打开或预览时，文件会下载到这台 Mac。"
		if !preview {
			note = "打开时，文件会下载到这台 Mac。"
		}
		n.Text(note).Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
	}
	if link.choice.Challenge != "" {
		n.Row().Style(s.Width(s.Fill), s.Align(s.Baseline), s.Gap(6)).Children(func() {
			inlineSymbol(transcriptWarningIcon, outsideFileWarning, rowFont, 15, s.Palette.Warning)
			n.Text(outsideFileWarning).Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.Warning), s.Grow(1), s.MinWidth(0))
		})
	}
	n.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(6), s.Margin(10, 0, 0, 0)).Children(func() {
		configurationAction("取消").Style(s.FontSize(13)).OnClick(v.cancelFileLink)
		n.Box().Style(s.Grow(1))
		action := func(label string, primary bool, kind fileLinkAction) {
			makeButton := configurationAction
			if primary {
				makeButton = compactDialogPrimary
			}
			b := makeButton(label).Style(s.Height(30), s.FontSize(13), s.Padding(0, 9))
			if !primary {
				b.Style(s.Background(colorCodeSurface), s.Hover(s.Background(s.Palette.SurfaceHover)))
			}
			b.OnClick(func() { v.confirmFileChoice(link, kind) })
		}
		if system {
			action(systemFileLabel, !preview, fileLinkOpen)
		}
		if preview {
			action(previewFileLabel, true, fileLinkPreview)
		}
		if !system && !preview {
			action("另存到本机", true, fileLinkSave)
		}
	})
}
