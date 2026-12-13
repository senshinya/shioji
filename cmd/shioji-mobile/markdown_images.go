//go:build ios || android

package main

import (
	"context"
	"path"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func (a *mobileApp) releaseMarkdownImages(session string) {
	if a.transcriptImages == nil {
		return
	}
	for key, entry := range a.transcriptImages.entries {
		if key.session != "" && (session == "" || key.session == session) {
			if entry.cancel != nil {
				entry.cancel()
			}
			delete(a.transcriptImages.entries, key)
		}
	}
}

// resetMarkdownImageFetches cancels in-flight fetches and clears failed entries
// when the connection epoch changes, while keeping already-decoded bitmaps so
// reconnects do not collapse and re-expand visible images.
func (a *mobileApp) resetMarkdownImageFetches() {
	if a.transcriptImages == nil {
		return
	}
	for key, entry := range a.transcriptImages.entries {
		if key.session == "" {
			continue
		}
		if entry.image != nil {
			continue
		}
		if entry.cancel != nil {
			entry.cancel()
		}
		delete(a.transcriptImages.entries, key)
	}
}

func (a *mobileApp) bindMobileMarkdownImages(parent *mygo.Window, source domain.Session, sourcePath string, options *markdown.Options, owners ...*float32) {
	options.Image = func(dest, name string) {
		c := ui.Current()
		target, _, err := mobileFileLinkTarget(sourcePath, dest)
		if name == "" {
			name = "图片"
			if err == nil {
				name = path.Base(target)
			}
		}
		if err != nil {
			label(name, captionTextSize, palette().secondary).Selectable()
			return
		}
		scope := source.Context.CWD + "\x00" + strings.Join(source.Context.AdditionalDirectories, "\x00")
		key := mobileImageKey{workspace: source.WorkspaceID, session: source.ID, target: target, scope: scope}
		if source.ID != "" && source.WorkspaceID != "" && a.transcriptImages != nil && a.transcriptImages.directory == a.directory {
			if cached := a.transcriptImages.entries[key]; cached != nil && cached.image != nil {
				cached.used = c.Now()
				delta := mobileImageCard(name, ui.NewSignal(mobileImageView{image: cached.image, state: "图片已加载"}), false, func() {
					if a.transcriptImages == nil || a.transcriptImages.entries[key] != cached {
						return
					}
					a.openLinkedFile(parent, source, sourcePath, &mobileLinkedPreview{target: target, file: cached.file})
				})
				if len(owners) > 0 && owners[0] != nil {
					*owners[0] += delta
				}
				return
			}
		}
		dial := a.transcriptAssetDial()
		if dial == nil || a.directory == "" || source.ID == "" || source.WorkspaceID == "" {
			mobileImageCard(name, ui.NewSignal(mobileImageView{state: "连接设备后读取图片"}), false, nil)
			return
		}
		cache := a.imageCache()
		routed := app.RemoteAttachmentTarget(a.model.Snapshot.DeviceID, source.WorkspaceID, dial)
		directory := filepath.Join(a.directory, "cache", "linked-files")
		view := a.requestImage(cache, key, func(ctx context.Context) (*ui.Bitmap, app.LinkedFile, error) {
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			file, err := routed.FetchFile(ctx, directory, source.ID, target, func(meta domain.FileResource, _ int64) {
				if meta.Size <= 0 || meta.Size > 8<<20 || !strings.HasPrefix(meta.MIME, "image/") {
					cancel()
				}
			})
			if err != nil || ctx.Err() != nil {
				if err == nil {
					err = ctx.Err()
				}
				return nil, app.LinkedFile{}, err
			}
			image, err := readMobileThumbnail(file.Path)
			if err != nil {
				return nil, app.LinkedFile{}, err
			}
			return image, file, nil
		})
		delta := mobileImageCard(name, view, false, func() {
			entry := view.Peek().entry
			if entry == nil || cache != a.transcriptImages || cache.entries[key] != entry {
				return
			}
			if entry.image != nil {
				a.openLinkedFile(parent, source, sourcePath, &mobileLinkedPreview{target: target, file: entry.file})
			} else if entry.cancel == nil {
				delete(cache.entries, key)
				entry.changed.Notify()
			}
		})
		if len(owners) > 0 && owners[0] != nil {
			*owners[0] += delta
		}
	}
}
