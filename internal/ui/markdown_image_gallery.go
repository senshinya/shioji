package ui

import (
	"context"
	"errors"
	"image"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

type markdownImageEntry struct {
	id        string
	thumbnail attachmentImage
	preview   *attachmentPreview
	result    app.LinkedFile
	rev       *n.Signal[uint64]
}

// Read the completion signal inside the mounted thumbnail. Rebuilding the
// whole card on completion would throw away its animated placeholder height.
func (e *markdownImageEntry) readThumbnail() *attachmentImage {
	if e == nil {
		return nil
	}
	if e.rev != nil {
		e.rev.Get()
	}
	return &e.thumbnail
}

// UI-owned, scoped to the accepted session and connection. File reads always
// go through the owning worker; only verified downloaded copies are decoded.
type markdownImageCache struct {
	scope   string
	ctx     context.Context
	cancel  context.CancelFunc
	slots   chan struct{}
	entries map[string]*markdownImageEntry
	rev     *n.Signal[uint64]
}

func (v *View) closeMarkdownImages() {
	if v.markdownImages != nil {
		v.markdownImages.cancel()
		clear(v.markdownImages.entries)
		v.markdownImages = nil
	}
}

func (v *View) bindMarkdownImages(options *markdown.Options, source domain.Session) {
	scope := source.ID + "\x00" + source.WorkspaceID + "\x00" + v.Model.ConnectionEpoch + "\x00" + source.Context.CWD + "\x00" + strings.Join(source.Context.AdditionalDirectories, "\x00") + "\x00" + strconv.FormatBool(v.Model.Connected)
	if v.markdownImages == nil || v.markdownImages.scope != scope {
		v.closeMarkdownImages()
		ctx, cancel := context.WithCancel(context.Background())
		v.markdownImages = &markdownImageCache{
			scope:   scope,
			ctx:     ctx,
			cancel:  cancel,
			slots:   make(chan struct{}, 2),
			entries: map[string]*markdownImageEntry{},
			rev:     n.NewSignal(uint64(0)),
		}
	}
	v.bindMarkdownImageCard(options, source)
}

// Markdown mounts image blocks after the enclosing reply or tool was built.
// Capture its height owner now, while the row is being built.
func (v *View) bindMarkdownImageCard(options *markdown.Options, source domain.Session) {
	cache := v.markdownImages
	parent := conversationui.CurrentContentHeight()
	options.Image = func(dest, label string) {
		c := n.Current()
		path, _ := fileLinkPath(dest)
		card := n.Column().Style(s.Width(224), s.MaxWidth(s.Percent(100)), s.Gap(6))
		menu := v.forwardLinkMenu(source)
		card.ContextMenu(func(m *n.Menu) { menu(m, dest) })
		card.Children(func() {
			n.Dynamic(func() {
				_ = cache.rev.Get()
				entry := v.requestMarkdownImage(cache, source, dest)
				if entry == nil {
					cancel := c.After(50*time.Millisecond, func() {
						cache.rev.Update(func(x uint64) uint64 { return x + 1 })
					})
					n.OnCleanup(cancel)
				}
				if markdownVideoFile(path) {
					v.markdownVideoCard(entry, path, label, func() {
						if v.markdownImages == cache {
							v.startFileLink(source, path)
						}
					})
					return
				}
				if label == "" {
					label = "图片"
				}
				a := domain.Attachment{ID: "markdown:" + dest, Name: label, MIME: "image/png"}
				if entry != nil {
					a.ID = entry.id
				}
				v.outputImageCard(parent, a, entry.readThumbnail, func(rect n.Rect) {
					if entry == nil || entry.preview == nil || v.markdownImages != cache {
						return
					}
					p := *entry.preview
					p.Source, p.Image, p.Thumbnail, p.presence = rect, entry.thumbnail.Image, entry.thumbnail.Image, previewOpening
					p.Origin = &attachmentPreviewOrigin{Radius: 8}
					v.attachmentPreview = &p
					v.Sync()
					// Keep only 512px thumbnails in the gallery. Verify and
					// decode the cached snapshot at viewer size on demand.
					v.Controller.AttachmentTask(func() app.Update {
						full, err := prepareLinkedPreview(entry.result, source.WorkspaceID, source.ID, p.SourceEpoch)
						return func(*app.Model) {
							if cache.ctx.Err() != nil || v.attachmentPreview != &p || !p.open() {
								return
							}
							if err != nil {
								p.Error = err.Error()
							} else if full != nil {
								p.LoadedImage, p.gif = full.LoadedImage, full.gif
							}
							v.bump(v.signals().overlayRev)
						}
					})
				}, func() {
					delete(cache.entries, dest)
					cache.rev.Update(func(x uint64) uint64 { return x + 1 })
				})
			})
		})
	}
}

func (v *View) requestMarkdownImage(cache *markdownImageCache, source domain.Session, dest string) *markdownImageEntry {
	if err := cache.ctx.Err(); err != nil {
		return &markdownImageEntry{thumbnail: attachmentImage{phase: attachmentImageFailed, Error: err.Error()}}
	}
	if entry := cache.entries[dest]; entry != nil {
		entry.thumbnail.Used = v.replyFrame
		return entry
	}
	if len(cache.entries) >= 32 {
		oldest, old := ^uint64(0), ""
		allVisible := true
		for path, entry := range cache.entries {
			allVisible = allVisible && entry.thumbnail.Used == v.replyFrame
			if entry.thumbnail.phase != attachmentImageLoading && entry.thumbnail.Used+1 < v.replyFrame && entry.thumbnail.Used < oldest {
				oldest, old = entry.thumbnail.Used, path
			}
		}
		if old == "" {
			if allVisible {
				return &markdownImageEntry{id: "markdown-limit:" + dest, thumbnail: attachmentImage{phase: attachmentImageFailed, Error: "当前可见图片超出预览数量限制"}}
			}
			return nil
		}
		delete(cache.entries, old)
	}
	entry := &markdownImageEntry{
		id:        domain.NewID(),
		thumbnail: attachmentImage{phase: attachmentImageLoading, Used: v.replyFrame},
		rev:       n.NewSignal(uint64(0)),
	}
	cache.entries[dest] = entry
	path, err := fileLinkPath(dest)
	if err == nil && (v.Controller == nil || v.StatePath == "" || !v.Model.Connected || source.ID == "") {
		err = errors.New("设备未连接，无法读取图片")
	}
	if err != nil {
		entry.thumbnail.phase, entry.thumbnail.Error = attachmentImageFailed, err.Error()
		return entry
	}
	target, err := v.Model.AttachmentTarget(v.Controller.Directory, source.WorkspaceID)
	controller, directory, epoch := v.Controller, v.linkedFileDirectory(), v.Model.ConnectionEpoch
	controller.AttachmentTask(func() app.Update {
		select {
		case cache.slots <- struct{}{}:
			defer func() { <-cache.slots }()
		case <-cache.ctx.Done():
			return nil
		}
		ctx, cancel := context.WithTimeout(cache.ctx, time.Minute)
		defer cancel()
		var result app.LinkedFile
		var preview *attachmentPreview
		var frame *n.YUVImage
		if err == nil && target.SSH != nil {
			routed, e := controller.TailnetSSH(*target.SSH)
			target.SSH, err = &routed, e
		}
		isVideo := markdownVideoFile(path)
		if err == nil {
			prefix := "image/"
			if isVideo {
				prefix = "video/"
			}
			result, err = target.FetchFile(ctx, directory, source.ID, path, func(meta domain.FileResource, _ int64) {
				if meta.Size > 8<<20 || !strings.HasPrefix(meta.MIME, prefix) || (isVideo && !markdownVideoFile(meta.Name)) {
					cancel()
				}
			})
		}
		if err == nil && isVideo {
			frame, err = markdownVideoPoster(result.Path)
		} else if err == nil {
			preview, err = prepareLinkedFile(result, source.WorkspaceID, source.ID, epoch, true)
			if err == nil && (preview == nil || preview.LoadedImage == nil) {
				err = errors.New("此文件不能作为图片预览")
			}
		}
		return func(*app.Model) {
			if cache.ctx.Err() != nil || v.markdownImages != cache {
				return
			}
			entry.thumbnail.phase = attachmentImageReady
			var thumbnail n.ImageSource
			if frame != nil {
				bitmap := n.NewBitmap(&image.RGBA{})
				bitmap.UpdateYUV(frame)
				thumbnail = bitmap
			} else if preview != nil {
				preview.Attachment.ID = entry.id
				thumbnail = preview.LoadedImage
			}
			entry.thumbnail.Image, entry.preview, entry.result = thumbnail, preview, result
			if err != nil {
				entry.thumbnail.phase, entry.thumbnail.Error = attachmentImageFailed, err.Error()
			}
			entry.rev.Update(func(x uint64) uint64 { return x + 1 })
		}
	})
	return entry
}
