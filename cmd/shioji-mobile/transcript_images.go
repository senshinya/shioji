//go:build ios || android

package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/attachments"
	"shioji/internal/domain"
)

type mobileImageKey struct {
	workspace              string
	attachment             domain.Attachment
	session, target, scope string
}

type mobileImageEntry struct {
	image       *ui.Bitmap
	file        app.LinkedFile
	err         string
	epoch       string
	cancel      context.CancelFunc
	used        time.Time
	failures    int
	nextRetryAt time.Time
}

type mobileImageCache struct {
	directory       string
	files           *app.AttachmentCache
	originals       *attachments.Repository
	entries         map[mobileImageKey]*mobileImageEntry
	inFlight        int
	frame, previous time.Time
}

type previewImageResources struct {
	context context.Context
	dial    func(context.Context) (net.Conn, error)
}

func (a *mobileApp) transcriptAssetDial() func(context.Context) (net.Conn, error) {
	if !a.model.Connected {
		return nil
	}
	if a.previewResources != nil {
		return a.previewResources.dial
	}
	if a.controller != nil {
		return a.controller.DialDeviceStream
	}
	return nil
}

func (a *mobileApp) imageCache() *mobileImageCache {
	cache := a.transcriptImages
	if cache == nil || cache.directory != a.directory {
		cache = &mobileImageCache{
			directory: a.directory,
			files:     a.displayAttachmentCache(a.directory),
			originals: attachments.New(filepath.Join(a.directory, "attachments")),
			entries:   make(map[mobileImageKey]*mobileImageEntry),
		}
		a.transcriptImages = cache
	}
	return cache
}

func (a *mobileApp) displayAttachmentCache(directory string) *app.AttachmentCache {
	cacheRoot, err := os.UserCacheDir()
	if err != nil {
		cacheRoot = filepath.Join(directory, "cache")
	}
	key := filepath.Join(cacheRoot, "ShiojiMobile", "attachments", fmt.Sprintf("%x", sha256.Sum256([]byte(directory))))
	root := a.splitRoot()
	if root.displayAttachmentCaches == nil {
		root.displayAttachmentCaches = make(map[string]*app.AttachmentCache)
	}
	cache := root.displayAttachmentCaches[key]
	if cache == nil {
		cache = app.NewAttachmentCache(key)
		root.displayAttachmentCaches[key] = cache
	}
	return cache
}

func (a *mobileApp) requestImage(cache *mobileImageCache, key mobileImageKey,
	load func(context.Context) (*ui.Bitmap, app.LinkedFile, error)) (*mobileImageEntry, string) {
	c := ui.Current()
	now := c.Now()
	if cache.frame != now {
		cache.previous, cache.frame = cache.frame, now
	}
	wallNow := time.Now()
	prevFailures := 0
	entry := cache.entries[key]
	if entry != nil {
		entry.used = now
		if entry.image != nil {
			return entry, "图片已加载"
		}
		if entry.cancel != nil {
			return entry, "正在读取图片"
		}
		if entry.epoch == a.model.ConnectionEpoch {
			prevFailures = entry.failures
			if entry.failures >= 3 || (!entry.nextRetryAt.IsZero() && wallNow.Before(entry.nextRetryAt)) {
				if entry.err != "" {
					return entry, entry.err
				}
				return entry, "图片加载失败，点按重试"
			}
		}
	}
	if cache.inFlight >= 2 {
		return nil, "正在读取图片"
	}
	if entry == nil && len(cache.entries) >= 24 {
		// Evict failed entries first so transient image fetch failures never
		// displace successfully decoded bitmaps from the cache.
		var evictFailedKey mobileImageKey
		var evictFailedAt time.Time
		for k, candidate := range cache.entries {
			if candidate.cancel == nil && candidate.image == nil && (evictFailedKey.workspace == "" || candidate.used.Before(evictFailedAt)) {
				evictFailedKey, evictFailedAt = k, candidate.used
			}
		}
		if evictFailedKey.workspace != "" {
			delete(cache.entries, evictFailedKey)
		} else {
			var oldestKey mobileImageKey
			oldest := cache.previous
			revisit := false
			for k, candidate := range cache.entries {
				revisit = revisit || candidate.used.Before(now)
				if candidate.cancel == nil && candidate.used.Before(oldest) {
					oldestKey, oldest = k, candidate.used
				}
			}
			// Keep this and the previous frame's entries so an image near the
			// start of a long reply is not repeatedly evicted by later images.
			if oldestKey.workspace == "" {
				if revisit {
					c.After(50*time.Millisecond, func() { a.refresh() })
				}
				return nil, "图片暂不可用"
			}
			delete(cache.entries, oldestKey)
		}
	}
	parent := context.Background()
	if a.previewResources != nil {
		parent = a.previewResources.context
	}
	ctx, cancel := context.WithTimeout(parent, 45*time.Second)
	entry = &mobileImageEntry{epoch: a.model.ConnectionEpoch, cancel: cancel, used: now}
	cache.entries[key] = entry
	cache.inFlight++
	go func() {
		defer cancel()
		image, file, err := load(ctx)
		mygo.RunOnMain(func() {
			cache.inFlight--
			if cache.entries[key] == entry {
				entry.cancel, entry.image, entry.file = nil, image, file
				if err != nil {
					entry.err = "图片加载失败，点按重试"
					entry.failures = prevFailures + 1
					backoff := min(60*time.Second, 10*time.Second<<min(entry.failures-1, 3))
					entry.nextRetryAt = time.Now().Add(backoff)
				} else {
					entry.err = ""
					entry.failures = 0
					entry.nextRetryAt = time.Time{}
				}
			}
			if !a.closed && a.transcriptImages == cache && a.directory == cache.directory {
				a.refresh()
			}
		})
	}()
	return entry, "正在读取图片"
}

func (a *mobileApp) loadTranscriptImage(session domain.Session, item domain.Attachment) (*mobileImageEntry, *mobileImageCache, mobileImageKey, string) {
	if a.directory == "" || session.WorkspaceID == "" || item.Size <= 0 {
		return nil, nil, mobileImageKey{}, "图片暂不可用"
	}
	cache := a.imageCache()
	dial, device := a.transcriptAssetDial(), a.model.Snapshot.DeviceID
	target := app.RemoteAttachmentTarget(device, session.WorkspaceID, func(ctx context.Context) (net.Conn, error) {
		if dial == nil || device == "" {
			return nil, errors.New("连接执行设备后读取图片")
		}
		return dial(ctx)
	})
	key := mobileImageKey{workspace: session.WorkspaceID, attachment: item}
	entry, state := a.requestImage(cache, key, func(ctx context.Context) (*ui.Bitmap, app.LinkedFile, error) {
		var image *ui.Bitmap
		err := cache.files.Read(ctx, target, cache.originals, item, func(path string) error {
			var err error
			image, err = readMobileThumbnail(path)
			return err
		})
		return image, app.LinkedFile{}, err
	})
	return entry, cache, key, state
}

func imageAttachment(item domain.Attachment) bool {
	return item.Size > 0 && strings.HasPrefix(item.MIME, "image/")
}

func (a *mobileApp) transcriptImageAttachment(parent *mygo.Window, session domain.Session, item domain.Attachment, compact bool) {
	entry, cache, key, state := a.loadTranscriptImage(session, item)
	var image *ui.Bitmap
	if entry != nil {
		image = entry.image
	}
	name := item.Name
	if name == "" {
		name = "图片"
	}
	mobileImageCard(name, state, image, compact, func() {
		if entry != nil && entry.image == nil && entry.cancel == nil && cache != nil && cache == a.transcriptImages {
			delete(cache.entries, key)
			a.refresh()
			return
		}
		if parent != nil && a.pageCurrent(parent) {
			a.attachmentPage(parent, session, item, false)
		}
	})
}

func mobileImageCard(name, state string, image *ui.Bitmap, compact bool, open func()) float32 {
	button := mobileButton("预览 "+name, open).Style(s.AlignSelf(s.Start), s.MaxWidth(s.Percent(100)), s.MinWidth(0)).Value(state).Disabled(open == nil)
	if compact {
		button.Style(s.Gap(8), s.Padding(4, 8, 4, 4), s.Radius(8), s.Background(mobilePalette.canvas)).Children(func() {
			box := ui.Box().Style(s.Width(48), s.Height(48), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Overflow(s.Clip), s.Radius(6), s.Background(mobilePalette.inset))
			box.Children(func() {
				transcriptPicture(box, image)
			})
			oneLine(name, captionTextSize, mobilePalette.ink).Style(s.MinWidth(0), s.Shrink(1))
		})
		return 0
	}
	var delta float32
	button.Style(s.Width(224)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(5)).Children(func() {
			target := float32(128)
			if image == nil {
				target = 80
			}
			box := ui.Box().Style(
				s.Width(s.Fill),
				s.Height(target),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Overflow(s.Clip),
				s.Radius(8),
				s.Background(mobilePalette.inset),
				ui.Animate(&ui.Transition{
					Animation: ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut},
					Size:      true,
				}),
			)
			if bounds := box.LayoutBounds(); bounds.W > 0 {
				delta = target - bounds.H
			}
			box.Children(func() {
				transcriptPicture(box, image)
				if image == nil {
					label(state, captionTextSize, mobilePalette.secondary).Style(
						s.Padding(6),
						s.Position(s.Absolute),
						s.Bottom(8),
						mobileFeedbackFade(160*time.Millisecond),
					).ContentTransition(ui.ContentTransition{Animation: mobileTitleMotion})
				}
			})
			oneLine(name, captionTextSize, mobilePalette.secondary).Style(s.MinWidth(0), s.MaxWidth(s.Percent(100)))
		})
	})
	return delta
}

func transcriptPicture(_ ui.Element, image *ui.Bitmap) {
	transcriptPictureReactive(func() *ui.Bitmap { return image })
}

func transcriptPictureReactive(image func() *ui.Bitmap) {
	c := ui.Current()
	ui.DynamicOn(image, func(img *ui.Bitmap) {
		if img == nil {
			ui.Icon(filesSymbol).Style(s.Width(17), s.Height(17), s.TextColor(mobilePalette.secondary))
			return
		}
		bitmap := ui.Image(img).Fit(ui.Contain).Key("bitmap").Style(s.Width(s.Fill), s.Height(s.Fill))
		if !ui.Untrack(c.Preferences).ReduceMotion {
			bitmap.Style(
				s.Enter(s.Opacity(0)),
				ui.Animate(&ui.Transition{
					Animation: ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut},
					Opacity:   true,
				}),
			)
		}
	})
}
