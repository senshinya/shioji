package ui

import (
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"time"
)

func (v *View) outputImage(t *n.Theme, a domain.Attachment) float32 {
	v.capturePost()
	return v.outputImageCard(conversationui.CurrentContentHeight(), a, func() *attachmentImage {
		return v.loadAttachmentImage(a, v.Model.WorkspaceID, 512)
	}, func(source n.Rect) {
		workspace := v.Model.WorkspaceID
		v.chooseSnapshot(a, func() { v.openAttachment(a, workspace, source, attachmentPreviewOrigin{Radius: 8}) })
	}, func() {
		delete(v.attachmentImages, a.ID)
		v.Sync()
	})
}

// Tool results and Markdown use the same thumbnail geometry and transitions.
// Their resource ownership and loading remain with their respective sources.
func (v *View) outputImageCard(parentCH *conversationui.ContentHeight, a domain.Attachment, load func() *attachmentImage, open func(n.Rect), retry func()) float32 {
	sig := v.signals()
	readCached := func() *attachmentImage {
		_ = sig.overlayRev.Get()
		cached := load()
		if cached != nil {
			cached.Used = v.replyFrame
		}
		return cached
	}
	heightOf := func(cached *attachmentImage) float32 {
		height := float32(80)
		if cached != nil && cached.Image != nil {
			w, h := n.ImageSize(cached.Image)
			if w > 0 {
				height = min(180, max(80, 224*h/w))
			}
		}
		return height
	}
	initCached := n.Untrack(readCached)
	initHeight := heightOf(initCached)
	c := n.Current()
	heightAnim := n.NewAnimated(initHeight, motionAnimation(180*time.Millisecond))
	n.Watch(func() float32 { return heightOf(readCached()) }, func(h, _ float32) {
		if n.Untrack(c.Preferences).ReduceMotion {
			heightAnim.Jump(h)
			return
		}
		heightAnim.Animate(h, motionAnimation(180*time.Millisecond))
	})
	if parentCH != nil {
		n.Watch(heightAnim.Get, func(h, prev float32) {
			if prev > 0 && h != prev {
				parentCH.AddChildDelta(h - prev)
			}
		})
	}

	frame := n.Column().Key("output-image:"+a.ID).Style(
		s.Width(s.Fill), s.MaxWidth(224),
		s.Height(func() s.Length { return s.Px(heightAnim.Get()) }),
		s.Overflow(s.Clip), s.Radius(8), s.Background(colorCodeSurface),
	)
	var button n.Element
	frame.Children(func() {
		button = n.ButtonBase().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(0), s.Radius(8)).
			Label("预览图片：" + a.Name).Tooltip(a.Name).
			Disabled(func() bool {
				cached := readCached()
				// A failed automatic thumbnail can still be opened explicitly.
				return cached == nil || cached.Image == nil && cached.phase != attachmentImageFailed
			})
		button.Children(func() {
			n.Show(func() bool {
				cached := readCached()
				return cached != nil && cached.Image != nil
			}, func() {
				n.Image(func() n.ImageSource {
					if cached := readCached(); cached != nil {
						return cached.Image
					}
					return nil
				}).Fit(n.Cover).Key("image").Style(
					s.Width(s.Fill), s.Height(s.Fill),
					// Hand off to the moving image in one frame. Only loading
					// the thumbnail should use the fade transition.
					n.LiveOpacity(func() float32 {
						_ = sig.overlayRev.Get()
						if button.Valid() && v.previewOwnsThumbnail(a.ID, button.Bounds()) {
							return 0
						}
						return 1
					}),
					fadeStyle(160*time.Millisecond),
				)
			}, func() {
				n.Text(func() string {
					if cached := readCached(); cached != nil && cached.phase == attachmentImageFailed {
						return "图片加载失败"
					}
					return "图片加载中…"
				}).Key("placeholder").Style(
					s.FontSize(11), s.TextColor(s.Palette.TextMuted),
					fadeStyle(160*time.Millisecond),
				).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
			})
		})
	})
	button.OnClick(func() {
		open(button.Bounds())
		v.Sync()
	})
	n.Row().Key("caption").Style(s.Width(s.Fill), s.MaxWidth(224), s.Gap(6), s.Align(s.Baseline)).Children(func() {
		n.Text(a.Name).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		n.Show(func() bool {
			cached := readCached()
			return cached != nil && cached.phase == attachmentImageFailed
		}, func() {
			ghost("重试图片").Style(s.FontSize(11), fadeStyle(160*time.Millisecond)).Tooltip(func() string {
				if cached := readCached(); cached != nil {
					return cached.Error
				}
				return ""
			}).OnClick(func() {
				retry()
				v.Sync()
			})
		})
	})
	if previous := frame.LayoutBounds(); previous.W > 0 {
		return initHeight - previous.H
	}
	return 0
}
