package editor

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestDiffAnnotationIdentityDoesNotDependOnPrecedingHeight(t *testing.T) {
	d := DiffState{
		Old:    NewBuffer(""),
		New:    NewBuffer("line\n"),
		Layout: DiffUnified,
		Annotations: []DiffAnnotation{
			{Side: DiffNew, Line: 0, Height: 40, Key: "first"},
			{Side: DiffNew, Line: 0, Height: 40, Key: "second"},
		},
	}
	created := 0
	d.RenderAnnotation = func(a DiffAnnotation) {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill))
		if a.Key == "second" {
			created++
		}
	}
	tester := ui.NewTester(func() { DiffView(&d).Style(style.Width(style.Fill), style.Height(style.Fill)) }, 400, 240)
	if created != 1 {
		t.Fatal("initial identity", created)
	}
	d.Annotations[0].Height = 80
	d.Refresh()
	tester.Frame()
	if created != 1 {
		t.Fatal("preceding height remounted the following annotation", created)
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
}

func TestDiffFullWidthAnnotationsSpanGutter(t *testing.T) {
	var box ui.Element
	d := DiffState{
		Old:         NewBuffer(""),
		New:         NewBuffer("line\n"),
		Layout:      DiffUnified,
		Annotations: []DiffAnnotation{{Side: DiffNew, Line: 0, Height: 40, Key: "ann"}},
		RenderAnnotation: func(a DiffAnnotation) {
			box = ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill))
		},
	}
	tester := ui.NewTester(func() { DiffView(&d).Style(style.Width(style.Fill), style.Height(style.Fill)) }, 400, 240)
	defaultBounds := box.LayoutBounds()
	if defaultBounds.X <= 0 {
		t.Fatalf("default annotation should be inset past gutter, got %+v", defaultBounds)
	}
	d.FullWidthAnnotations = true
	d.Refresh()
	tester.Frame()
	fullBounds := box.LayoutBounds()
	if fullBounds.X != 0 || fullBounds.W <= defaultBounds.W {
		t.Fatalf("full-width annotation expected X=0 and wider than %g, got %+v", defaultBounds.W, fullBounds)
	}
}
