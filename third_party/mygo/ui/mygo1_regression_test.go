package ui

import (
	"math"
	"testing"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/style"
)

func TestDismissKeyboardEndsEditing(t *testing.T) {
	value := NewSignal("")
	tt := NewTester(func() {
		TextInput(value).Label("draft")
	}, 300, 100)
	defer tt.Close()
	if err := tt.Focus("draft"); err != nil {
		t.Fatal(err)
	}
	tt.Compose("Pro", 3)
	tt.e.event(platform.SurfaceEvent{Kind: platform.TextInputDismissed})
	tt.Frame()
	if tt.Focused("draft") || tt.TextInputState().Active || value.Peek() != "Pro" {
		t.Fatalf("dismissed keyboard left focus=%v, text=%q", tt.Focused("draft"), value.Peek())
	}
	if err := tt.Click("draft"); err != nil || !tt.TextInputState().Active {
		t.Fatalf("tapping after dismissal should reactivate input: %v", err)
	}
}

func TestTextInputCommitOnBlur(t *testing.T) {
	for _, keep := range []bool{false, true} {
		value := NewSignal("MacBook ")
		tt := NewTester(func() {
			Column().Children(func() {
				field := TextInput(value)
				field.Label("name")
				if keep {
					field.CommitOnBlur()
				}
				Button("confirm")
			})
		}, 300, 120)
		defer tt.Close()
		if err := tt.Focus("name"); err != nil {
			t.Fatal(err)
		}
		tt.Key(0, KeyEnd)
		tt.Compose("Pro", 3)
		if err := tt.Focus("confirm"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		want := "MacBook "
		if keep {
			want += "Pro"
		}
		if got := value.Peek(); got != want {
			t.Fatalf("commitOnBlur=%v: got %q, want %q", keep, got, want)
		}
	}
}

func TestElementOnFocusChainsHandlers(t *testing.T) {
	var events []string
	tt := NewTester(func() {
		Column().Children(func() {
			Box().Label("target").Focusable().
				Style(style.Width(100), style.Height(40)).
				OnFocus(func(in bool) {
					if in {
						events = append(events, "first:in")
					} else {
						events = append(events, "first:out")
					}
				}).
				OnFocus(func(in bool) {
					if in {
						events = append(events, "second:in")
					} else {
						events = append(events, "second:out")
					}
				})
			Box().Label("other").Focusable().Style(style.Width(100), style.Height(40))
		})
	}, 200, 100)

	if err := tt.Focus("target"); err != nil {
		t.Fatalf("focus failed: %v", err)
	}
	tt.Frame()
	if len(events) != 2 || events[0] != "first:in" || events[1] != "second:in" {
		t.Fatalf("expected both chained OnFocus handlers to fire on focus, got %v", events)
	}
	if err := tt.Focus("other"); err != nil {
		t.Fatalf("focus other failed: %v", err)
	}
	tt.Frame()
	if len(events) != 4 || events[2] != "first:out" || events[3] != "second:out" {
		t.Fatalf("expected both chained OnFocus handlers to fire on blur, got %v", events)
	}
}

func TestSafeAreaDropToZeroClearsUnderAndUnderTop(t *testing.T) {
	var scroll Element
	tt := NewTester(func() {
		scroll = ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			Column().Style(style.Width(style.Fill)).Children(func() {
				Text("top-anchor").Style(style.Height(30))
				Box().Style(style.Height(600))
			})
		})
	}, 400, 700)

	tt.SetInsets(96, 0, 336, 0)
	tt.Frame()
	topBefore, ok := tt.Find("top-anchor")
	if !ok || math.Abs(float64(topBefore.Y-96)) > 1 {
		t.Fatalf("expected top-anchor shifted by Top inset 96, got %+v (ok=%v)", topBefore, ok)
	}
	x := scroll.c.e.ext[scroll.node()]
	if x == nil || x.under != 336 {
		t.Fatalf("expected under=336 when bottom safe area is 336, got %+v", x)
	}

	// Dropping insets back to 0 without resizing viewport must clear both under and underTop.
	tt.SetInsets(0, 0, 0, 0)
	tt.Frame()
	x = scroll.c.e.ext[scroll.node()]
	if x != nil && (x.underTop != 0 || x.under != 0) {
		t.Fatalf("expected underTop=0 under=0 after insets cleared, got underTop=%v under=%v", x.underTop, x.under)
	}
	topAfter, ok := tt.Find("top-anchor")
	if !ok || math.Abs(float64(topAfter.Y)) > 1 {
		t.Fatalf("expected top-anchor back at Y=0 after insets cleared, got %+v (ok=%v)", topAfter, ok)
	}
}

func TestExtendUnderTopLocalChildDirtyPreservesOffset(t *testing.T) {
	labelSig := NewSignal("initial")
	tt := NewTester(func() {
		ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			Column().Style(style.Width(style.Fill)).Children(func() {
				Text(labelSig.Get).Key("top-label").Style(style.Height(24))
				Box().Style(style.Height(900))
			})
		})
	}, 400, 700)

	// Top inset > 0 with Bottom == 0 (e.g. iPad navigation bar without keyboard).
	tt.SetInsets(88, 0, 0, 0)
	tt.Frame()
	r1, ok := tt.Find("initial")
	if !ok || math.Abs(float64(r1.Y-88)) > 1 {
		t.Fatalf("expected initial label at Y=88, got %+v (ok=%v)", r1, ok)
	}

	// Mutating a descendant signal triggers a local single-dirty layout pass;
	// it must NOT lose the extendUnderTop offset.
	labelSig.Set("updated")
	tt.Frame()
	r2, ok := tt.Find("updated")
	if !ok || math.Abs(float64(r2.Y-88)) > 1 {
		t.Fatalf("expected updated label to remain at Y=88 after local dirty, got %+v (ok=%v)", r2, ok)
	}
}
