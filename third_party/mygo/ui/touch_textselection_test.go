package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/internal/text"
)

func TestReadOnlyTouchSelectionExtendsAcrossParagraphs(t *testing.T) {
	tester := NewTester(func(c *Context) {
		Column(c).Fill().Padding(28).Gap(12).Selectable().Children(func() {
			Text(c, "alpha beta gamma").FontSize(18)
			Text(c, "中文片段和后文").FontSize(18)
		})
	}, 350, 170)
	first, second := tester.rt.texts[0], tester.rt.texts[1]
	caret := func(s *state, index int) (float32, float32, float32) {
		ed := s.editor
		x, y, h := ed.layout.CaretAt(text.CaretPosition{Index: index})
		return s.x + ed.originX + x, s.y + ed.originY + y, h
	}
	x, y, h := caret(first, 7)
	tester.FingerDown(x, y+h/2)
	tester.Advance(600 * time.Millisecond)
	tester.FingerUp(x, y+h/2)
	tester.Command("copy")
	if got := tester.Clipboard(); got != "beta" {
		t.Fatalf("long press selected %q, want beta", got)
	}

	x, y, h = caret(first, 10)
	nextX, nextY, nextH := caret(second, 4)
	tester.FingerDown(x, y+h+4)
	tester.FingerMove(nextX, nextY+nextH/2+12)
	tester.FingerUp(nextX, nextY+nextH/2+12)
	tester.Command("copy")
	if got := tester.Clipboard(); got != "beta gamma\n中文片段" {
		t.Fatalf("dragging the handle copied %q, want both paragraphs up to the handle", got)
	}
}
