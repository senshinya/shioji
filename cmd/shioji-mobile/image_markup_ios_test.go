package main

import (
	"image"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"

	"shioji/internal/markup"
)

func TestMobileImageMarkupUsesFingerPositions(t *testing.T) {
	for _, tc := range []struct {
		tool markup.Tool
		name string
		want []markup.Point
	}{
		{markup.ToolArrow, "箭头", []markup.Point{{X: .25, Y: .25}, {X: .75, Y: .75}}},
		{markup.ToolRect, "矩形", []markup.Point{{X: .25, Y: .25}, {X: .75, Y: .75}}},
		{markup.ToolBrush, "画笔", []markup.Point{{X: .25, Y: .25}, {X: .50, Y: .35}, {X: .75, Y: .75}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &mobileImageMarkupState{
				baseSrc: image.NewNRGBA(image.Rect(0, 0, 160, 80)), imgWidth: 160, imgHeight: 80,
				activeTool: markup.ToolArrow, activeColor: markup.Palette[0], strokeWidth: .009,
			}
			a := &mobileApp{}
			tester := ui.NewTester(func() { a.mobileImageMarkupView(st, nil) }, 390, 740)
			tester.SetInsets(58, 0, 32, 0)
			tool, ok := tester.Find(tc.name)
			if !ok {
				t.Fatalf("tool %q is missing", tc.name)
			}
			tester.ClickAt(ui.Point{X: tool.X + tool.W/2, Y: tool.Y + tool.H/2})
			canvas, ok := tester.Find("图片标注画布")
			if !ok {
				t.Fatal("markup canvas is missing")
			}
			imageH := canvas.W / 2
			originY := canvas.Y + (canvas.H-imageH)/2
			tester.FingerDown(ui.Point{X: canvas.X + canvas.W*.25, Y: originY + imageH*.25})
			tester.FingerMove(ui.Point{X: canvas.X + canvas.W*.50, Y: originY + imageH*.35})
			tester.FingerMove(ui.Point{X: canvas.X + canvas.W*.75, Y: originY + imageH*.75})
			tester.FingerUp(ui.Point{X: canvas.X + canvas.W*.75, Y: originY + imageH*.75})
			if len(st.doc.Annotations) != 1 {
				t.Fatalf("expected one committed annotation after drag, got %+v", st.doc.Annotations)
			}
			got := st.doc.Annotations[0]
			if got.Tool != tc.tool || len(got.Points) != len(tc.want) {
				t.Fatalf("annotation = %+v, want %s with points %v", got, tc.tool, tc.want)
			}
			for i, want := range tc.want {
				if pt := got.Points[i]; math.Abs(pt.X-want.X) > .005 || math.Abs(pt.Y-want.Y) > .005 {
					t.Errorf("point %d = %+v, want %+v", i, pt, want)
				}
			}

			tester.FingerDown(ui.Point{X: canvas.X + canvas.W*.25, Y: originY + imageH*.25})
			tester.FingerMove(ui.Point{X: canvas.X + canvas.W*.50, Y: originY + imageH*.60})
			tester.FingerCancel()
			if st.drawing != nil || len(st.doc.Annotations) != 1 {
				t.Fatal("cancelled drag left an annotation or a preview")
			}

			tester.ClickAt(ui.Point{X: canvas.X + canvas.W*.5, Y: canvas.Y + 10})
			if len(st.doc.Annotations) != 1 {
				t.Fatal("tap in the letterbox created an annotation")
			}
		})
	}
}

func TestMobileImageMarkupStepAndTextPlacement(t *testing.T) {
	st := &mobileImageMarkupState{
		baseSrc: image.NewNRGBA(image.Rect(0, 0, 160, 80)), imgWidth: 160, imgHeight: 80,
		activeTool: markup.ToolArrow, activeColor: markup.Palette[0], strokeWidth: .009,
	}
	a := &mobileApp{}
	tester := ui.NewTester(func() { a.mobileImageMarkupView(st, nil) }, 390, 740)
	tester.SetInsets(58, 0, 32, 0)

	canvas, ok := tester.Find("图片标注画布")
	if !ok {
		t.Fatal("markup canvas is missing")
	}
	imageH := canvas.W / 2
	originY := canvas.Y + (canvas.H-imageH)/2

	// Tap + drag with Step tool places badge at the release coordinate.
	stepBtn, ok := tester.Find("序号")
	if !ok {
		t.Fatal("step tool is missing")
	}
	tester.ClickAt(ui.Point{X: stepBtn.X + stepBtn.W/2, Y: stepBtn.Y + stepBtn.H/2})
	beforeBmp := st.renderBitmap()
	tester.FingerDown(ui.Point{X: canvas.X + canvas.W*.30, Y: originY + imageH*.40})
	tester.FingerMove(ui.Point{X: canvas.X + canvas.W*.45, Y: originY + imageH*.55})
	if st.renderBitmap() != beforeBmp {
		t.Fatal("active drag should keep the committed bitmap cached instead of re-rasterizing per move")
	}
	tester.FingerUp(ui.Point{X: canvas.X + canvas.W*.45, Y: originY + imageH*.55})
	if len(st.doc.Annotations) != 1 {
		t.Fatalf("expected one step annotation, got %+v", st.doc.Annotations)
	}
	got := st.doc.Annotations[0]
	if got.Tool != markup.ToolStep || got.StepNumber != 1 || len(got.Points) != 1 {
		t.Fatalf("step annotation = %+v, want step #1", got)
	}
	if math.Abs(got.Points[0].X-.45) > .005 || math.Abs(got.Points[0].Y-.55) > .005 {
		t.Fatalf("step point = %+v, want (0.45, 0.55)", got.Points[0])
	}

	// Tap with Text tool opens pendingTextPos at the finger position.
	textBtn, ok := tester.Find("文字")
	if !ok {
		t.Fatal("text tool is missing")
	}
	tester.ClickAt(ui.Point{X: textBtn.X + textBtn.W/2, Y: textBtn.Y + textBtn.H/2})
	tester.FingerDown(ui.Point{X: canvas.X + canvas.W*.65, Y: originY + imageH*.25})
	tester.FingerUp(ui.Point{X: canvas.X + canvas.W*.65, Y: originY + imageH*.25})
	if st.pendingTextPos == nil {
		t.Fatal("expected pendingTextPos after tapping with text tool")
	}
	if math.Abs(st.pendingTextPos.X-.65) > .005 || math.Abs(st.pendingTextPos.Y-.25) > .005 {
		t.Fatalf("pendingTextPos = %+v, want (0.65, 0.25)", *st.pendingTextPos)
	}
}
