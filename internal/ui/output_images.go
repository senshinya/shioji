package ui

import (
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
	"time"
)

func (v *View) outputImage(t *n.Theme, a domain.Attachment) float32 {
	cached := v.loadAttachmentImage(a, v.Model.WorkspaceID, 512)
	return v.outputImageCard(t, a, cached, func(source n.Rect) {
		v.openAttachment(a, v.Model.WorkspaceID, source, attachmentPreviewOrigin{Radius: 8})
	}, func() { delete(v.attachmentImages, a.ID) })
}

// Tool results and Markdown use the same thumbnail geometry and transitions.
// Their resource ownership and loading remain with their respective sources.
func (v *View) outputImageCard(t *n.Theme, a domain.Attachment, cached *attachmentImage, open func(n.Rect), retry func()) float32 {
	height := float32(80)
	if cached != nil {
		cached.Used = v.replyFrame
	}
	if cached != nil && cached.Image != nil {
		w, h := n.ImageSize(cached.Image)
		if w > 0 {
			height = min(180, max(80, 224*h/w))
		}
	}
	frame := n.Column().Key("output-image:"+a.ID).Style(
		s.Width(s.Fill), s.MaxWidth(224), s.Height(height),
		s.Overflow(s.Clip), s.Radius(8), s.Background(colorCodeSurface),
		n.Animate(&n.Transition{Animation: motionAnimation(180 * time.Millisecond), Size: true}),
	)
	var button n.Element
	frame.Children(func() {
		button = n.ButtonBase().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(0), s.Radius(8)).Label("预览图片：" + a.Name).Tooltip(a.Name).Disabled(cached == nil || cached.Image == nil)
		button.Children(func() {
			if cached != nil && cached.Image != nil {
				imgSrc := cached.Image
				opacity := float32(1)
				if v.previewOwnsThumbnail(a.ID, button.Bounds()) {
					opacity = 0
				}
				n.Image(func() n.ImageSource { return imgSrc }).Fit(n.Cover).Key("image").Style(
					s.Width(s.Fill), s.Height(s.Fill),
					s.Opacity(opacity),
					fadeStyle(160*time.Millisecond),
				)
			} else {
				label := "图片加载中…"
				if cached != nil && cached.phase == attachmentImageFailed {
					label = "图片加载失败"
				}
				n.Text(label).Key("placeholder").Style(
					s.FontSize(11), s.TextColor(s.Palette.TextMuted),
					fadeStyle(160*time.Millisecond),
				).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
			}
		})
	})
	button.OnClick(func() {
		open(button.Bounds())
		v.Sync()
	})
	n.Row().Key("caption").Style(s.Width(s.Fill), s.MaxWidth(224), s.Gap(6), s.Align(s.Baseline)).Children(func() {
		n.Text(a.Name).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		if cached != nil && cached.phase == attachmentImageFailed {
			ghost("重试图片").Style(s.FontSize(11), fadeStyle(160*time.Millisecond)).Tooltip(cached.Error).OnClick(func() {
				retry()
				v.Sync()
			})
		}
	})
	if previous := frame.LayoutBounds(); previous.W > 0 {
		return height - previous.H
	}
	return 0
}
