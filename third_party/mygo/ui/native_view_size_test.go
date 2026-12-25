package ui

import (
	"math"
	"testing"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/style"
)

type bitmapView struct{ integral bool }

func (b bitmapView) NativeView() uintptr                  { return 1 }
func (b bitmapView) NativeViewRequiresIntegralSize() bool { return b.integral }

func testBitmapView(integral bool, w, h, scale float32) *Tester {
	return newTesterWith(func(h *testHost) {
		h.plat.embed = func(uintptr, func()) platform.WebView { return &struct{ platform.WebView }{} }
	}, func() {
		NativeView(bitmapView{integral}).Style(
			style.Position(style.Absolute), style.Left(0), style.Top(0),
			style.Width(w), style.Height(h), style.Scale(scale),
		)
	}, 1200, 1000)
}

func TestNativeBitmapViewClipsWithoutResampling(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		w, h, zoom, scale          float32
		clipW, clipH, wantW, wantH float64
	}{
		{"odd retina", 1081.5, 968.5, 1, 2, 1081.5, 968.5, 1082, 969},
		{"round down by bridge", 1081.34, 968.6, 1, 2, 1081.5, 968.5, 1082, 969},
		{"zoomed", 325, 200, 1.1, 2, 357.5, 220, 358, 220},
		{"whole retina", 400, 302, 1, 2, 400, 302, 400, 302},
		{"standard density", 400.4, 302.7, 1, 1, 400, 303, 400, 303},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt := testBitmapView(true, tc.w, tc.h, 1)
			defer tt.Close()
			tt.SetScale(tc.scale)
			tt.SetZoom(tc.zoom)
			if len(tt.h.plat.placed) != 1 {
				t.Fatal("missing native view")
			}
			p := tt.h.plat.placed[0]
			if math.Abs(p.Clip.W-tc.clipW) > .001 || math.Abs(p.Clip.H-tc.clipH) > .001 ||
				p.Frame.W != tc.wantW || p.Frame.H != tc.wantH || p.Width != tc.wantW || p.Height != tc.wantH {
				t.Fatalf("clip %+v, frame %+v, page %g x %g", p.Clip, p.Frame, p.Width, p.Height)
			}
			x, y := p.ToPage(tc.clipW-.25, tc.clipH-.25)
			if x != tc.clipW-.25 || y != tc.clipH-.25 || !p.At(x, y) || p.At(tc.clipW+.25, y) || p.At(x, tc.clipH+.25) {
				t.Fatalf("pointer outside visible page or shifted: %g %g", x, y)
			}
		})
	}
}

func TestNativeViewKeepsFractionalLayoutAndExplicitTransforms(t *testing.T) {
	regular := testBitmapView(false, 300.25, 201.25, 1)
	defer regular.Close()
	regular.SetScale(2)
	if p := regular.h.plat.placed[0]; p.Width != 300.25 || p.Height != 201.25 {
		t.Fatalf("ordinary view resized: %+v", p)
	}
	scaled := testBitmapView(true, 300, 200, .5)
	defer scaled.Close()
	if sx, sy := scaled.h.plat.placed[0].Scale(); sx != .5 || sy != .5 {
		t.Fatalf("explicit transform lost: %g, %g", sx, sy)
	}
}

type hostedTestView struct {
	platform.WebView
	closes int
}

func (v *hostedTestView) Close() { v.closes++ }

func TestNativeViewDetachAroundWindowClose(t *testing.T) {
	for _, order := range []string{"window first", "view first"} {
		t.Run(order, func(t *testing.T) {
			var detach func()
			view := &hostedTestView{}
			tt := newTesterWith(func(h *testHost) {
				h.plat.embed = func(_ uintptr, gone func()) platform.WebView {
					detach = gone
					return view
				}
			}, func() {
				NativeView(bitmapView{true}).Style(style.Width(80), style.Height(60))
			}, 100, 100)
			defer tt.Close()
			if detach == nil || len(tt.h.plat.placed) != 1 {
				t.Fatal("view was not embedded")
			}
			if order == "window first" {
				// The app releases its board from the window's OnClosed callback.
				tt.Close()
				detach()
			} else {
				detach()
				tt.Frame()
				if len(tt.h.plat.placed) != 0 {
					t.Fatal("detached view still visible")
				}
			}
			if view.closes != 1 {
				t.Fatalf("host view closed %d times, want once", view.closes)
			}
		})
	}
}
