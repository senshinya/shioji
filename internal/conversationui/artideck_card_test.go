package conversationui

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"
	"testing/synctest"

	"shioji/internal/protocol"
)

func TestArtideckCardRefresh(t *testing.T) {
	var c ArtideckCard
	c.ObserveReply("first")
	old := &protocol.ArtideckArtifact{Type: "artboard", ModifiedAt: "v1", BoardCount: 16, Pages: make([]protocol.ArtideckPageRef, 4)}
	c.Apply(protocol.ArtideckCardResult{Meta: old, PreviewJPEG: "old"}, true, false)
	first := c.SnapshotVersion()
	c.ObserveReply("first")
	if !c.MetaLoaded || !c.LightLoaded || c.SnapshotVersion() != first {
		t.Fatal("same reply reloaded")
	}
	c.ObserveReply("next")
	if c.MetaLoaded || c.LightLoaded || c.Meta != old {
		t.Fatal("new reply should revalidate without losing title")
	}
	latest := &protocol.ArtideckArtifact{Type: "artboard", ModifiedAt: "v2", BoardCount: 400, Pages: make([]protocol.ArtideckPageRef, 47)}
	c.Apply(protocol.ArtideckCardResult{Meta: latest}, false, false)
	if !c.MetaLoaded || c.LightJPEG != "" || c.LightLoaded || first == c.SnapshotVersion() {
		t.Fatal("old preview survived revision change")
	}
	c.Apply(protocol.ArtideckCardResult{Meta: latest, PreviewJPEG: "new"}, true, true)
	version := c.SnapshotVersion()
	c.Reconnect()
	if c.MetaLoaded || c.DarkLoaded {
		t.Fatal("reconnect did not revalidate")
	}
	c.Apply(protocol.ArtideckCardResult{Meta: latest}, false, false)
	if version != c.SnapshotVersion() {
		t.Fatal("reconnecting changed snapshot identity")
	}
	c.Apply(protocol.ArtideckCardResult{}, false, false)
	if c.Meta != nil || c.DarkJPEG != "" || !c.LightLoaded || !c.DarkLoaded {
		t.Fatal("removed artifact retained stale content")
	}
}

func TestArtideckSnapshotRejectsEmptyCover(t *testing.T) {
	for _, bg := range []uint8{250, 30} {
		img := image.NewNRGBA(image.Rect(0, 0, 560, 503))
		paint := func(r image.Rectangle, v uint8) {
			draw.Draw(img, r, image.NewUniform(color.NRGBA{v, v, v, 255}), image.Point{}, draw.Src)
		}
		paint(img.Bounds(), bg)
		if artideckSnapshotHasContent(img) {
			t.Fatal("solid background accepted")
		}
		paint(image.Rect(0, 0, 560, 24), 120)
		paint(image.Rect(0, 475, 560, 503), 100)
		if artideckSnapshotHasContent(img) {
			t.Fatal("toolbar outside card crop accepted")
		}
		paint(image.Rect(255, 228, 305, 275), 110)
		if artideckSnapshotHasContent(img) {
			t.Fatal("centered loading indicator accepted")
		}
		paint(image.Rect(160, 198, 240, 207), 110)
		paint(image.Rect(268, 253, 391, 260), 110)
		if !artideckSnapshotHasContent(img) {
			t.Fatal("loaded board rejected")
		}
	}
}

func TestArtideckCaptureWaitsForContentAndStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		img := image.NewNRGBA(image.Rect(0, 0, 560, 503))
		draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
		capture := func() ([]byte, error) {
			var b bytes.Buffer
			err := png.Encode(&b, img)
			return b.Bytes(), err
		}
		calls := 0
		got := CaptureArtideckPreview(t.Context(), func() ([]byte, error) {
			calls++
			if calls == 3 {
				draw.Draw(img, image.Rect(160, 210, 250, 230), image.Black, image.Point{}, draw.Src)
			}
			return capture()
		})
		if got == nil || calls != 3 {
			t.Fatalf("unexpected result after %d attempts", calls)
		}
		draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
		calls = 0
		got = CaptureArtideckPreview(t.Context(), func() ([]byte, error) { calls++; return capture() })
		if got != nil || calls != 4 {
			t.Fatalf("empty preview not discarded after %d attempts", calls)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		got = CaptureArtideckPreview(ctx, func() ([]byte, error) { t.Fatal("captured closed viewer"); return nil, nil })
		if got != nil {
			t.Fatal("preview survived close")
		}
	})
}
