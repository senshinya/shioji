package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/internal/text"
	"github.com/egoist/mygo/style"
)

func TestReadOnlyTouchSelectionExtendsAcrossParagraphs(t *testing.T) {
	var firstEl, secondEl Element
	tester := NewTester(func() {
		Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(28), style.Gap(12)).Selectable().Children(func() {
			firstEl = Text("alpha beta gamma").Style(style.FontSize(18))
			secondEl = Text("中文片段和后文").Style(style.FontSize(18))
		})
	}, 350, 170)
	tester.e.enableTouch()
	caret := func(id nodeID, index int) (float32, float32, float32) {
		r := tester.e.absRect(id)
		l, top, rr, _ := tester.e.style(id).edges()
		lay := tester.e.shape(id, max(r.W-l-rr, 0))
		x, y, h := lay.CaretAt(text.CaretPosition{Index: index})
		return r.X + l + x, r.Y + top + y, h
	}
	x, y, h := caret(firstEl.id, 7)
	tester.FingerDown(Point{x, y + h/2})
	tester.Advance(600 * time.Millisecond)
	tester.FingerUp(Point{x, y + h/2})
	tester.Command("copy")
	if got := tester.Clipboard(); got != "beta" {
		t.Fatalf("long press selected %q, want beta", got)
	}

	x, y, h = caret(firstEl.id, 10)
	nextX, nextY, nextH := caret(secondEl.id, 4)
	tester.FingerDown(Point{x, y + h + 4})
	tester.FingerMove(Point{nextX, nextY + nextH/2 + 12})
	tester.FingerUp(Point{nextX, nextY + nextH/2 + 12})
	tester.Command("copy")
	if got := tester.Clipboard(); got != "beta gamma\n中文片段" {
		t.Fatalf("dragging the handle copied %q, want both paragraphs up to the handle", got)
	}
}
