package richtext

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestRichTextLongPressAndHandleDrag(t *testing.T) {
	doc := NewDocument(NewText("alpha beta gamma"))
	var box ui.Rect
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Padding(24).Children(func() {
			e := EditorBase(c, doc, EditorOptions{
				Label:      "composer",
				PlainText:  true,
				NoMarkdown: true,
				MaxLines:   4,
				Font:       ui.Font{Size: 16},
				LineHeight: 22,
			}).FillWidth()
			box = e.LayoutBounds()
		})
	}, 340, 180)
	tt.Frame()

	client := doc.shownIn.Value()
	if client == nil {
		t.Fatal("editor view was not bound")
	}
	// Locate the middle of "beta" (UTF-16 offsets 6..10).
	bMid, _, ok := client.BoundsForRange(ui.TextInputRange{Start: 8, End: 8})
	if !ok {
		t.Fatal("missing bounds for middle of beta")
	}
	pressX := box.X + bMid.X
	pressY := box.Y + bMid.Y + bMid.H/2

	// Long-press inside richtext should select the word "beta" (not trigger context menu).
	tt.FingerDown(pressX, pressY)
	tt.Advance(600 * time.Millisecond)
	tt.FingerUp(pressX, pressY)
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
	startGrabX := box.X + endRect.X
	startGrabY := box.Y + endRect.Y + endRect.H + 4
	tt.FingerDown(startGrabX, startGrabY)
	tt.FingerMove(box.X+gammaEnd.X+4, startGrabY)
	tt.FingerUp(box.X+gammaEnd.X+4, startGrabY)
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
	startHandleX := box.X + startRect.X
	startHandleY := box.Y + startRect.Y + startRect.H
	tt.FingerDown(startHandleX, startHandleY)
	tt.FingerMove(box.X+alphaStart.X, startHandleY)
	tt.FingerUp(box.X+alphaStart.X, startHandleY)
	tt.Frame()

	sel = client.Selection().Range
	if got, _ := client.TextForRange(sel); got != "alpha beta gamma" {
		t.Fatalf("dragging start handle selected %q (%+v), want %q", got, sel, "alpha beta gamma")
	}
}

func TestRichTextSetTextSelectionSurrogateAndComposition(t *testing.T) {
	doc := NewDocument(NewText("a😀b"))
	tt := ui.NewTester(func(c *ui.Context) {
		EditorBase(c, doc, EditorOptions{Label: "composer", PlainText: true}).Fill()
	}, 260, 120)
	if err := tt.Click("composer"); err != nil {
		t.Fatal(err)
	}
	client := doc.shownIn.Value()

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
}

func TestRichTextHandleNotStolenByAdjacentButton(t *testing.T) {
	doc := NewDocument(NewText("hello world"))
	buttonClicks := 0
	var box ui.Rect
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Fill().Padding(20).Gap(4).AlignItems(ui.Center).Children(func() {
			e := EditorBase(c, doc, EditorOptions{
				Label:      "composer",
				PlainText:  true,
				NoMarkdown: true,
				MaxLines:   3,
				Font:       ui.Font{Size: 16},
				LineHeight: 22,
			}).Width(180)
			box = e.LayoutBounds()
			if ui.Button(c, "Send").Width(60).Height(32).Clicked() {
				buttonClicks++
			}
		})
	}, 320, 140)
	tt.Frame()

	client := doc.shownIn.Value()
	wordMid, _, ok := client.BoundsForRange(ui.TextInputRange{Start: 8, End: 8})
	if !ok {
		t.Fatal("missing bounds for world")
	}
	tt.FingerDown(box.X+wordMid.X, box.Y+wordMid.Y+wordMid.H/2)
	tt.Advance(600 * time.Millisecond)
	tt.FingerUp(box.X+wordMid.X, box.Y+wordMid.Y+wordMid.H/2)
	tt.Frame()

	sel := client.Selection().Range
	endRect, _, ok := client.BoundsForRange(ui.TextInputRange{Start: sel.End, End: sel.End})
	if !ok {
		t.Fatal("missing end handle bounds")
	}
	// Touch slightly right of the end handle (within handleReach and also near the Send button).
	grabX := box.X + endRect.X + 4
	grabY := box.Y + endRect.Y + endRect.H + 4
	tt.FingerDown(grabX, grabY)
	tt.FingerMove(box.X+wordMid.X, grabY)
	tt.FingerUp(box.X+wordMid.X, grabY)
	tt.Frame()

	if buttonClicks != 0 {
		t.Fatalf("adjacent button received %d clicks while dragging text handle", buttonClicks)
	}
	if after := client.Selection().Range; after == sel {
		t.Fatalf("end handle drag did not update selection: stayed %+v", after)
	}
}
