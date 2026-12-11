package richtext

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestRichTextLongPressAndHandleDrag(t *testing.T) {
	doc := NewDocument(NewText("alpha beta gamma"))
	var editorEl ui.Element
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(24)).Children(func() {
			editorEl = EditorBase(doc, EditorOptions{
				Label:           "composer",
				PlainText:       true,
				NoMarkdown:      true,
				MaxLines:        4,
				FontSize:        16,
				LineHeight:      22.0 / 16.0,
				ExactLineHeight: true,
			}).Style(style.Width(style.Fill))
		})
	}, 340, 180)
	tt.Frame()

	box := editorEl.LayoutBounds()
	client := doc.shown
	if client == nil {
		t.Fatal("editor view was not bound")
	}
	// Locate the middle of "beta" (UTF-16 offsets 6..10).
	bMid, _, ok := client.BoundsForRange(ui.TextInputRange{Start: 8, End: 8})
	if !ok {
		t.Fatal("missing bounds for middle of beta")
	}
	press := ui.Point{X: box.X + bMid.X, Y: box.Y + bMid.Y + bMid.H/2}

	// Long-press inside richtext should select the word "beta" (not trigger context menu).
	tt.FingerDown(press)
	tt.Advance(600 * time.Millisecond)
	tt.FingerUp(press)
	tt.Frame()

	sel := client.Selection().Range
	if got, _ := client.TextForRange(sel); got != "beta" {
		t.Fatalf("long press selected %q (%+v), want %q", got, sel, "beta")
	}

	// Grab the end handle and drag right across "gamma".
	endRect, _, ok := client.BoundsForRange(ui.TextInputRange{Start: sel.End, End: sel.End})
	if !ok {
		t.Fatal("missing end handle bounds")
	}
	gammaEnd, _, ok := client.BoundsForRange(ui.TextInputRange{Start: 16, End: 16})
	if !ok {
		t.Fatal("missing gamma end bounds")
	}
	startGrab := ui.Point{X: box.X + endRect.X, Y: box.Y + endRect.Y + endRect.H + 4}
	endDrop := ui.Point{X: box.X + gammaEnd.X + 4, Y: startGrab.Y}
	tt.FingerDown(startGrab)
	tt.FingerMove(endDrop)
	tt.FingerUp(endDrop)
	tt.Frame()

	sel = client.Selection().Range
	if got, _ := client.TextForRange(sel); got != "beta gamma" {
		t.Fatalf("dragging end handle selected %q (%+v), want %q", got, sel, "beta gamma")
	}

	// Grab the start handle and drag left to the beginning of "alpha".
	startRect, _, ok := client.BoundsForRange(ui.TextInputRange{Start: sel.Start, End: sel.Start})
	if !ok {
		t.Fatal("missing start handle bounds")
	}
	alphaStart, _, ok := client.BoundsForRange(ui.TextInputRange{Start: 0, End: 0})
	if !ok {
		t.Fatal("missing alpha start bounds")
	}
	startHandle := ui.Point{X: box.X + startRect.X, Y: box.Y + startRect.Y + startRect.H}
	alphaDrop := ui.Point{X: box.X + alphaStart.X, Y: startHandle.Y}
	tt.FingerDown(startHandle)
	tt.FingerMove(alphaDrop)
	tt.FingerUp(alphaDrop)
	tt.Frame()

	sel = client.Selection().Range
	if got, _ := client.TextForRange(sel); got != "alpha beta gamma" {
		t.Fatalf("dragging start handle selected %q (%+v), want %q", got, sel, "alpha beta gamma")
	}
	assertNoUntracked(t, tt)
}

func TestRichTextSetTextSelectionSurrogateAndComposition(t *testing.T) {
	doc := NewDocument(NewText("a😀b"))
	tt := ui.NewTester(func() {
		EditorBase(doc, EditorOptions{Label: "composer", PlainText: true}).
			Style(style.Width(style.Fill), style.Height(style.Fill))
	}, 260, 120)
	if err := tt.Click("composer"); err != nil {
		t.Fatal(err)
	}
	client := doc.shown

	// Active composition is committed before applying the selection.
	client.SetMarkedText(nil, "x", ui.TextInputRange{Start: 1, End: 1})
	client.SetTextSelection(ui.TextInputRange{Start: 3, End: 1}) // reversed, spans 😀 (UTF-16 units 1..3)
	sel := client.Selection().Range
	if sel.Start != 1 || sel.End != 3 {
		t.Fatalf("SetTextSelection got %+v, want {Start:1 End:3}", sel)
	}
	if got, _ := client.TextForRange(sel); got != "😀" {
		t.Fatalf("selected text = %q, want emoji", got)
	}
	assertNoUntracked(t, tt)
}

func TestRichTextHandleNotStolenByAdjacentButton(t *testing.T) {
	doc := NewDocument(NewText("hello world"))
	buttonClicks := 0
	var editorEl ui.Element
	tt := ui.NewTester(func() {
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(20), style.Gap(4), style.Align(style.Center)).Children(func() {
			editorEl = EditorBase(doc, EditorOptions{
				Label:           "composer",
				PlainText:       true,
				NoMarkdown:      true,
				MaxLines:        3,
				FontSize:        16,
				LineHeight:      22.0 / 16.0,
				ExactLineHeight: true,
			}).Style(style.Width(180))
			ui.Button("Send").Style(style.Width(60), style.Height(32)).OnClick(func() {
				buttonClicks++
			})
		})
	}, 320, 140)
	tt.Frame()

	box := editorEl.LayoutBounds()
	client := doc.shown
	wordMid, _, ok := client.BoundsForRange(ui.TextInputRange{Start: 8, End: 8})
	if !ok {
		t.Fatal("missing bounds for world")
	}
	wordPt := ui.Point{X: box.X + wordMid.X, Y: box.Y + wordMid.Y + wordMid.H/2}
	tt.FingerDown(wordPt)
	tt.Advance(600 * time.Millisecond)
	tt.FingerUp(wordPt)
	tt.Frame()

	sel := client.Selection().Range
	endRect, _, ok := client.BoundsForRange(ui.TextInputRange{Start: sel.End, End: sel.End})
	if !ok {
		t.Fatal("missing end handle bounds")
	}
	// Touch slightly right of the end handle (within handleReach and also near the Send button).
	grab := ui.Point{X: box.X + endRect.X + 4, Y: box.Y + endRect.Y + endRect.H + 4}
	drop := ui.Point{X: box.X + wordMid.X, Y: grab.Y}
	tt.FingerDown(grab)
	tt.FingerMove(drop)
	tt.FingerUp(drop)
	tt.Frame()

	if buttonClicks != 0 {
		t.Fatalf("adjacent button received %d clicks while dragging text handle", buttonClicks)
	}
	if after := client.Selection().Range; after == sel {
		t.Fatalf("end handle drag did not update selection: stayed %+v", after)
	}
	assertNoUntracked(t, tt)
}
