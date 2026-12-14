package conversationui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	_ "image/png"
	"time"

	xdraw "golang.org/x/image/draw"
	"shioji/internal/app"
	"shioji/internal/protocol"
)

// ArtideckCard belongs to one connection, workspace, session and artifact.
// Replies share the card, including the last good image while revalidating.
type ArtideckCard struct {
	Meta                    *protocol.ArtideckArtifact
	MetaLoaded              bool
	LightJPEG, DarkJPEG     string
	LightLoaded, DarkLoaded bool
	NextRetryAt             time.Time
	RetryCount              int
	LastUsed, Generation    uint64
	replyID                 string
}

func (c *ArtideckCard) ObserveReply(id string) {
	if c.replyID != "" && c.replyID != id {
		c.invalidate()
	}
	c.replyID = id
}

// Reconnect clears retry backoff without re-fetching loaded compact documents.
func (c *ArtideckCard) Reconnect() {
	if c.Meta != nil && !app.ArtideckCardShowsHero(c.Meta.Type, false) {
		c.RetryCount = 0
		c.NextRetryAt = time.Time{}
		return
	}
	c.invalidate()
}

func (c *ArtideckCard) invalidate() {
	c.Generation++
	c.MetaLoaded, c.LightLoaded, c.DarkLoaded = false, false, false
	c.RetryCount = 0
	c.NextRetryAt = time.Time{}
}

func (c *ArtideckCard) Apply(r protocol.ArtideckCardResult, preview, dark bool) {
	old := c.SnapshotVersion()
	c.Meta = r.Meta
	c.MetaLoaded = true
	c.RetryCount = 0
	c.NextRetryAt = time.Time{}
	if old != c.SnapshotVersion() || r.Meta == nil {
		c.LightJPEG, c.DarkJPEG = "", ""
		c.LightLoaded, c.DarkLoaded = r.Meta == nil, r.Meta == nil
	}
	if preview && r.Meta != nil {
		if dark {
			c.DarkJPEG, c.DarkLoaded = r.PreviewJPEG, true
		} else {
			c.LightJPEG, c.LightLoaded = r.PreviewJPEG, true
		}
	}
}

// An HTML-only edit may leave canvas.json unchanged. A later reply linking
// the same artifact must not inherit a capture from the preceding reply.
func (c *ArtideckCard) SnapshotVersion() string {
	if c == nil || c.Meta == nil {
		return ""
	}
	return fmt.Sprintf("%s|%s|%d|%d", c.replyID, c.Meta.ModifiedAt, len(c.Meta.Pages), c.Meta.BoardCount)
}

// CaptureArtideckPreview samples only an already open viewer. Remote boards
// can still be painting after the main document's load event.
func CaptureArtideckPreview(ctx context.Context, capture func() ([]byte, error)) *image.NRGBA {
	for _, delay := range []time.Duration{1800 * time.Millisecond, 2 * time.Second, 3 * time.Second, 4 * time.Second} {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		raw, err := capture()
		if ctx.Err() != nil {
			return nil
		}
		if err != nil || len(raw) == 0 {
			continue
		}
		src, _, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			continue
		}
		w, h := src.Bounds().Dx(), src.Bounds().Dy()
		if w <= 0 || h <= 0 {
			continue
		}
		if w > 560 {
			h = max(1, h*560/w)
			w = 560
		}
		dst := image.NewNRGBA(image.Rect(0, 0, w, h))
		xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
		if artideckSnapshotHasContent(dst) {
			return dst
		}
	}
	return nil
}

// Check the part visible under the card's center crop. Ignore a toolbar at
// the edges and the small centered loading indicator on an empty canvas.
func artideckSnapshotHasContent(img *image.NRGBA) bool {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	band := min(h*4/5, w/3)
	mid := h / 2
	var hi [3]uint8
	lo := [3]uint8{255, 255, 255}
	for y := mid - band/2; y < mid+band/2; y++ {
		for x := w / 20; x < w-w/20; x++ {
			if x > w*2/5 && x < w*3/5 {
				continue
			}
			i := y*img.Stride + x*4
			if img.Pix[i+3] == 0 {
				continue
			}
			for k := range 3 {
				v := img.Pix[i+k]
				lo[k] = min(lo[k], v)
				hi[k] = max(hi[k], v)
				if hi[k]-lo[k] >= 16 {
					return true
				}
			}
		}
	}
	return false
}
