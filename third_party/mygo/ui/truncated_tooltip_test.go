package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
)

func TestTruncatedKeyboardLabelsShareOneControlHint(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		tt := NewTester(func() {
			popupTestTheme()
			button := ButtonBase().Label("control").Style(style.Width(120))
			if explicit {
				button.Tooltip("Control help")
			}
			button.Children(func() {
				Column().Style(style.Width(80)).Children(func() {
					Text("First long label").Style(style.SingleLine(true)).TooltipTruncated()
					Text("Second long label").Style(style.SingleLine(true)).TooltipTruncated()
				})
			})
		}, 400, 200)
		tt.Advance(time.Second)
		tt.Key(0, KeyTab)
		if !tt.Focused("control") {
			t.Fatal("control lacks keyboard focus")
		}
		tips, ok := tt.e.tips.(*tipState)
		if !ok || !tips.l.open {
			t.Fatal("focused control lost its hint")
		}
		got := tips.text.Peek()
		if explicit && got != "Control help" {
			t.Fatalf("explicit control hint displaced: got %q", got)
		}
		if !explicit && got != "First long label" {
			t.Fatalf("expected first truncated label hint, got %q", got)
		}
	}
}
