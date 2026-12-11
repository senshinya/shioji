package richtext

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func assertNoUntracked(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("owned signal writes: %v", w)
	}
}

func TestSpaceKeyIsLeftToTheTextInputClient(t *testing.T) {
	doc := NewDocument(NewText("one"))
	tt := ui.NewTester(func() {
		ui.ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			EditorBase(doc, EditorOptions{Label: "input", PlainText: true}).
				Style(style.Width(style.Fill), style.Height(30))
			ui.Box().Style(style.Height(160))
		})
	}, 220, 61)
	if err := tt.Click("input"); err != nil {
		t.Fatal(err)
	}
	doc.SetSelection(3, 3)
	tt.Frame()
	before, _ := tt.Find("input")
	for _, mods := range []ui.Modifiers{0, ui.Shift} {
		client := doc.shown
		if client.key(ui.KeyEvent{Key: ui.KeySpace, Mods: mods}) {
			t.Fatalf("rich-text editor consumed Space before native text input (modifiers: %v)", mods)
		}
		tt.Key(mods, ui.KeySpace)
		tt.Type(" ")
	}
	if got := doc.Text().String(); got != "one  " {
		t.Fatalf("native space commits produced %q, want %q", got, "one  ")
	}
	if after, ok := tt.Find("input"); !ok || before.Y != after.Y {
		t.Fatalf("typing spaces paged the surrounding scroll area: before=%v after=%v", before, after)
	}
	assertNoUntracked(t, tt)
}

func TestCaretScrollReachesNextLineOverSeveralFrames(t *testing.T) {
	doc := NewDocument(NewText("one\ntwo\nthree\nfour\nfive\n"))
	doc.SetSelection(0, 0)
	duration := 140 * time.Millisecond
	scroll := ui.NewScrollState()
	tt := ui.NewTester(func() {
		EditorBase(doc, EditorOptions{
			Label:               "input",
			PlainText:           true,
			FontSize:            14,
			LineHeight:          20.0 / 14.0,
			ExactLineHeight:     true,
			CaretScrollDuration: duration,
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).TrackScroll(scroll)
	}, 220, 61)
	if err := tt.Click("input"); err != nil {
		t.Fatal(err)
	}
	initial := ui.Untrack(scroll.Y)
	next := len("one\ntwo\nthree\n")
	doc.SetSelection(next, next)
	// First frame starts the glide from the current scroll offset.
	tt.Advance(duration / 2)
	midpoint := ui.Untrack(scroll.Y)
	tt.Advance(duration)
	final := ui.Untrack(scroll.Y)
	if midpoint <= initial || final <= midpoint {
		t.Fatalf("expected progressive scrolling, got initial=%v midpoint=%v final=%v", initial, midpoint, final)
	}
	if caret, ok := doc.CaretRect(); !ok || caret.Y+caret.H > 61.5 {
		t.Fatalf("the caret stayed outside the editor: %+v, %v", caret, ok)
	}
	assertNoUntracked(t, tt)
}

func TestCaretScrollRespectsReduceMotion(t *testing.T) {
	doc := NewDocument(NewText("one\ntwo\nthree\nfour\nfive\n"))
	doc.SetSelection(0, 0)
	scroll := ui.NewScrollState()
	tt := ui.NewTester(func() {
		EditorBase(doc, EditorOptions{
			Label:               "input",
			PlainText:           true,
			FontSize:            14,
			LineHeight:          20.0 / 14.0,
			ExactLineHeight:     true,
			CaretScrollDuration: 140 * time.Millisecond,
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).TrackScroll(scroll)
	}, 220, 61)
	tt.SetReduceMotion(true)
	if err := tt.Click("input"); err != nil {
		t.Fatal(err)
	}
	next := len("one\ntwo\nthree\n")
	doc.SetSelection(next, next)
	tt.Frame()
	if caret, ok := doc.CaretRect(); !ok || caret.Y+caret.H > 61.5 {
		t.Fatalf("reduced motion should reveal caret immediately, got %+v, %v (scroll=%v)", caret, ok, ui.Untrack(scroll.Y))
	}
	assertNoUntracked(t, tt)
}

func TestEndedPreeditReleasesApplicationKeys(t *testing.T) {
	for _, unmark := range []bool{false, true} {
		name := "empty-marked-text"
		if unmark {
			name = "native-unmark"
		}
		t.Run(name, func(t *testing.T) {
			doc := NewDocument(NewText("draft"))
			sent := 0
			tt := ui.NewTester(func() {
				EditorBase(doc, EditorOptions{
					Label:     "input",
					PlainText: true,
					OnKey: func(key ui.Key, mods ui.Modifiers) bool {
						if key == ui.KeyEnter && mods == 0 {
							sent++
							return true
						}
						return false
					},
				}).Style(style.Width(style.Fill), style.Height(style.Fill))
			}, 500, 200)
			if err := tt.Click("input"); err != nil {
				t.Fatal(err)
			}
			client := doc.shown
			client.SetMarkedText(nil, "中", ui.TextInputRange{Start: 1, End: 1})
			if !doc.Composing() {
				t.Fatal("active preedit was not reported")
			}
			// During active preedit, Enter must NOT invoke application OnKey.
			client.key(ui.KeyEvent{Key: ui.KeyEnter, Mods: 0})
			if sent != 0 {
				t.Fatalf("OnKey fired during active preedit: sent=%d", sent)
			}
			// Reset marked text for the post-preedit check.
			client.SetMarkedText(nil, "中", ui.TextInputRange{Start: 1, End: 1})
			if unmark {
				client.UnmarkText()
			} else {
				client.SetMarkedText(nil, "", ui.TextInputRange{})
			}
			if doc.Composing() {
				t.Error("ended preedit still reports composition")
			}
			before := doc.Text().String()
			tt.Key(0, ui.KeyEnter)
			if sent != 1 || doc.Text().String() != before {
				t.Fatalf("Enter bypassed application: sent=%d text=%q want=%q", sent, doc.Text().String(), before)
			}
			assertNoUntracked(t, tt)
		})
	}
}

func TestUnmarkThenReplacementRetainsSingleUndoStep(t *testing.T) {
	doc := NewDocument(NewText(""))
	tt := ui.NewTester(func() {
		EditorBase(doc, EditorOptions{Label: "input", PlainText: true}).
			Style(style.Width(style.Fill), style.Height(style.Fill))
	}, 500, 200)
	if err := tt.Click("input"); err != nil {
		t.Fatal(err)
	}
	client := doc.shown
	client.SetMarkedText(nil, "你", ui.TextInputRange{Start: 1, End: 1})
	client.UnmarkText()
	client.ReplaceText(&ui.TextInputRange{Start: 0, End: 1}, "你好")
	if got := doc.Text().String(); got != "你好" {
		t.Fatal("replacement lost committed text", got)
	}
	doc.Undo()
	if got := doc.Text().String(); got != "" {
		t.Fatal("unmark and replacement split undo", got)
	}
	doc.Redo()
	if got := doc.Text().String(); got != "你好" {
		t.Fatal("redo lost replacement", got)
	}
	assertNoUntracked(t, tt)
}
