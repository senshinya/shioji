package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"shioji/internal/attachments"
	"shioji/internal/domain"
	"strings"
	"sync"
	"time"
)

type attachmentFlight struct {
	done chan struct{}
	path string
	err  error
}

// Only this dedicated repository is disposable. Legacy mixed attachment files
// stay in originals; their provenance cannot safely be reconstructed.
type AttachmentCache struct {
	// cleanMu serializes destructive Storage(clean=true) against concurrent
	// downloads/decodes (which hold RLock), allowing independent attachments
	// to download and decode in parallel without global mutex contention.
	cleanMu    sync.RWMutex
	inflightMu sync.Mutex
	inflight   map[string]*attachmentFlight
	repository *attachments.Repository
}

func NewAttachmentCache(directory string) *AttachmentCache {
	return &AttachmentCache{
		repository: attachments.New(directory),
		inflight:   map[string]*attachmentFlight{},
	}
}

// Read keeps the file pinned through decoding or Save As. Cleanup cannot race
// a download, an image decode, a text read or an export, while distinct
// attachments download and decode concurrently and duplicate requests for the
// same attachment coalesce into a single transfer.
func (c *AttachmentCache) Read(ctx context.Context, target AttachmentTarget, originals *attachments.Repository, a domain.Attachment, consume func(string) error) error {
	if path, err := originals.Path(attachments.StagingWorkspace, a); err == nil {
		return consume(path)
	}
	c.cleanMu.RLock()
	defer c.cleanMu.RUnlock()

	if path, err := c.repository.Path(attachments.StagingWorkspace, a); err == nil {
		return consume(path)
	}

	key := target.DeviceID + "\x00" + target.WorkspaceID + "\x00" + a.ID + "\x00" + a.SHA256
	for {
		if path, err := c.repository.Path(attachments.StagingWorkspace, a); err == nil {
			return consume(path)
		}
		c.inflightMu.Lock()
		flight, existing := c.inflight[key]
		if !existing {
			flight = &attachmentFlight{done: make(chan struct{})}
			c.inflight[key] = flight
		}
		c.inflightMu.Unlock()

		var path string
		var err error
		if !existing {
			func() {
				defer func() {
					if r := recover(); r != nil {
						flight.err = errors.New("附件下载异常中断")
						c.inflightMu.Lock()
						delete(c.inflight, key)
						c.inflightMu.Unlock()
						close(flight.done)
						panic(r)
					}
					flight.path, flight.err = path, err
					c.inflightMu.Lock()
					delete(c.inflight, key)
					c.inflightMu.Unlock()
					close(flight.done)
				}()
				path, err = target.Download(ctx, c.repository, a)
			}()
		} else {
			select {
			case <-flight.done:
				path, err = flight.path, flight.err
			case <-ctx.Done():
				return ctx.Err()
			}
			// If the coalesced leader failed due to its own cancellation/deadline while
			// this caller is still active, re-enter singleflight so followers elect one leader.
			if err != nil && ctx.Err() == nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
				continue
			}
		}
		if err != nil {
			return err
		}
		return consume(path)
	}
}

func (c *AttachmentCache) Storage(clean bool) (domain.StorageReport, error) {
	if clean {
		c.cleanMu.Lock()
		defer c.cleanMu.Unlock()
	} else {
		c.cleanMu.RLock()
		defer c.cleanMu.RUnlock()
	}
	return c.repository.Storage(time.Now(), clean, true)
}

// LinkedAudio exports a verified snapshot under its media name so Launch
// Services can pick a player. The copy is counted in the linked-files cache.
func (c *AttachmentCache) LinkedAudio(ctx context.Context, target AttachmentTarget, originals *attachments.Repository, a domain.Attachment, directory string) (LinkedFile, error) {
	if a.Kind != domain.ToolAudioResource || strings.ContainsAny(a.Name, "/\\\x00\r\n") ||
		!(a.MIME == "audio/wav" && strings.EqualFold(filepath.Ext(a.Name), ".wav") ||
			a.MIME == "audio/mpeg" && strings.EqualFold(filepath.Ext(a.Name), ".mp3")) {
		return LinkedFile{}, errors.New("无效的工具音频副本")
	}
	return c.LinkedSnapshot(ctx, target, originals, a, directory)
}

func (c *AttachmentCache) LinkedSnapshot(ctx context.Context, target AttachmentTarget, originals *attachments.Repository, a domain.Attachment, directory string) (LinkedFile, error) {
	if a.Name == "" || a.Name == "." || a.Name == ".." || strings.ContainsAny(a.Name, "/\\\x00\r\n") || a.Kind == domain.PathAttachmentResource {
		return LinkedFile{}, errors.New("无效的文件副本")
	}
	identity := sha256.Sum256([]byte(target.DeviceID + "\x00" + target.WorkspaceID + "\x00" + a.ID + "\x00" + a.SHA256))
	folder := filepath.Join(directory, hex.EncodeToString(identity[:]))
	out := LinkedFile{Resource: domain.FileResource{Name: a.Name, MIME: a.MIME, Size: a.Size},
		Path: filepath.Join(folder, a.Name), SHA256: a.SHA256}
	err := c.Read(ctx, target, originals, a, func(path string) error {
		linkedFileCacheMu.RLock()
		defer linkedFileCacheMu.RUnlock()
		if err := os.MkdirAll(folder, 0700); err != nil {
			return err
		}
		return attachments.ExportFile(a, path, out.Path)
	})
	return out, err
}
