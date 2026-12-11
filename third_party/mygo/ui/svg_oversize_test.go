package ui

import (
	"math"
	"testing"

	"github.com/egoist/mygo/internal/scene"
	"github.com/egoist/mygo/style"
)

func TestDrawSVGClampsOversizeRasterProportionally(t *testing.T) {
	svg := MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="400" height="2000" viewBox="0 0 400 2000"><rect width="400" height="2000" fill="#123456"/></svg>`))
	tt := NewTester(func() {
		Image(svg).Style(style.Width(400), style.Height(2000))
	}, 400, 600)
	tt.SetScale(3)

	var found *scene.Op
	for i := range tt.h.last.Ops {
		op := &tt.h.last.Ops[i]
		if op.Kind == scene.OpImage {
			found = op
			break
		}
	}
	if found == nil || found.Image == nil {
		t.Fatal("oversize SVG was dropped instead of clamped")
	}
	if found.Image.H != 4096 || found.Image.W != 819 {
		t.Fatalf("unexpected clamped raster size: got %dx%d, want 819x4096", found.Image.W, found.Image.H)
	}
	if found.Rect.W != 1200 || found.Rect.H != 6000 {
		t.Fatalf("destination rect lost layout size: %+v", found.Rect)
	}
	if math.Abs(float64(found.Src.W-float32(found.Image.W))) > 0.5 || math.Abs(float64(found.Src.H-float32(found.Image.H))) > 0.5 {
		t.Fatalf("source rect mismatch: src=%+v img=%dx%d", found.Src, found.Image.W, found.Image.H)
	}
}

func TestDrawSVGClampedCoverMapsClippedSource(t *testing.T) {
	svg := MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="400" height="2000" viewBox="0 0 400 2000"><rect width="400" height="2000" fill="#123456"/></svg>`))
	tt := NewTester(func() {
		Image(svg).Fit(Cover).Style(style.Width(400), style.Height(500))
	}, 400, 500)
	tt.SetScale(3)

	var found *scene.Op
	for i := range tt.h.last.Ops {
		op := &tt.h.last.Ops[i]
		if op.Kind == scene.OpImage {
			found = op
			break
		}
	}
	if found == nil || found.Image == nil {
		t.Fatal("oversize Cover SVG was dropped")
	}
	if found.Image.H != 4096 || found.Image.W != 819 {
		t.Fatalf("unexpected clamped raster size: got %dx%d", found.Image.W, found.Image.H)
	}
	// Destination box is 1200x1500 centered vertically inside 1200x6000 (middle 25%).
	wantSrcY := float32(4096) * 0.375
	wantSrcH := float32(4096) * 0.25
	if math.Abs(float64(found.Src.Y-wantSrcY)) > 2 || math.Abs(float64(found.Src.H-wantSrcH)) > 2 {
		t.Fatalf("clipped Src not scaled into clamped texture: got %+v, want Y≈%.1f H≈%.1f", found.Src, wantSrcY, wantSrcH)
	}
}
