package ui

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/style"
)

func TestVirtualTextSelectionSurvivesUnmountAndCopiesWithoutMountingHistory(t *testing.T) {
	items := make([]string, 200)
	for i := range items {
		items[i] = fmt.Sprintf("message %03d selected text", i)
	}
	rowsSig := NewSignalFunc(intRange(len(items)), nil)
	draft := NewSignal("ordinary draft")
	var list *ListElement[int, int]
	tt := NewTester(func() {
		Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			list = List(rowsSig, func(i int) int { return i }, func(i int, _ ListRow) {
				Column().Style(style.Width(style.Fill), style.Height(40)).
					Selectable().
					SelectionItem(fmt.Sprint(i)).
					Children(func() { Text(items[i]) })
			}).Style(style.Height(320), style.Width(style.Fill))
			list.VirtualTextSelection(func(key string) (string, bool) {
				for i, text := range items {
					if key == fmt.Sprint(i) {
						return text, true
					}
				}
				return "", false
			})
			TextInput(draft).Label("draft").Style(style.Height(32))
		})
	}, 400, 400)
	if err := tt.Click(items[0]); err != nil {
		t.Fatal(err)
	}
	tt.Key(Cmd, KeyA)
	tt.Key(Cmd, KeyC)
	if tt.Clipboard() != items[0] {
		t.Fatal("initial selection failed", tt.Clipboard())
	}
	list.ScrollToEnd()
	tt.Frame()
	if len(list.v.rows) >= 30 || tt.HasText(items[0]) {
		t.Fatal("history stayed mounted", len(list.v.rows))
	}
	tt.SetClipboard("sentinel")
	tt.Key(Cmd, KeyC)
	if tt.Clipboard() != items[0] {
		t.Fatal("unmounted selection was lost", tt.Clipboard())
	}
	list.ScrollTo(0, style.Start)
	tt.Frame()
	tt.Frame()
	tt.SetClipboard("sentinel")
	tt.Command("copy")
	if tt.Clipboard() != items[0] {
		t.Fatal("selection did not restore after remount", tt.Clipboard())
	}
	list.ScrollToEnd()
	tt.Frame()
	if err := tt.Click("draft"); err != nil {
		t.Fatal(err)
	}
	tt.Key(Cmd, KeyA)
	tt.Key(Cmd, KeyC)
	if tt.Clipboard() != draft.Peek() {
		t.Fatal("retained history selection stole composer copy", tt.Clipboard())
	}
}

func TestVirtualTextSelectionDoesNotReuseChangedMessage(t *testing.T) {
	source := NewSignal("original message")
	rowsSig := NewSignalFunc(intRange(100), nil)
	var list *ListElement[int, int]
	tt := NewTester(func() {
		list = List(rowsSig, func(i int) int { return i }, func(i int, _ ListRow) {
			Column().Style(style.Height(40)).
				Selectable().
				SelectionItem(fmt.Sprint(i)).
				Children(func() {
					if i == 0 {
						Text(source)
					} else {
						Text(fmt.Sprint(i))
					}
				})
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
		list.VirtualTextSelection(func(key string) (string, bool) {
			return source.Peek(), key == "0"
		})
	}, 400, 300)
	if err := tt.Click("original message"); err != nil {
		t.Fatal(err)
	}
	tt.Key(Cmd, KeyA)
	list.ScrollToEnd()
	tt.Frame()
	source.Set("replacement")
	tt.Frame()
	tt.SetClipboard("sentinel")
	tt.Key(Cmd, KeyC)
	if tt.Clipboard() != "sentinel" {
		t.Fatal("stale selection copied changed content", tt.Clipboard())
	}
}

func TestRetainedSelectionDoesNotUnmountAnotherFocusedEditor(t *testing.T) {
	rowsSig := NewSignalFunc(intRange(100), nil)
	draft := NewSignal("edit me")
	var list *ListElement[int, int]
	tt := NewTester(func() {
		list = List(rowsSig, func(i int) int { return i }, func(i int, _ ListRow) {
			Column().Style(style.Height(40)).
				Selectable().
				SelectionItem(fmt.Sprint(i)).
				Children(func() {
					if i == 1 {
						TextInput(draft).Label("row editor")
					} else {
						Text(fmt.Sprint(i))
					}
				})
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
		list.VirtualTextSelection(func(key string) (string, bool) { return key, true })
	}, 400, 300)
	if err := tt.Click("0"); err != nil {
		t.Fatal(err)
	}
	tt.Key(Cmd, KeyA)
	if err := tt.Click("row editor"); err != nil {
		t.Fatal(err)
	}
	list.ScrollToEnd()
	tt.Frame()
	tt.Key(Cmd, KeyA)
	tt.Type("preserved editor")
	if draft.Peek() != "preserved editor" {
		t.Fatal("virtual selection stole another editor's focus", draft.Peek())
	}
}
