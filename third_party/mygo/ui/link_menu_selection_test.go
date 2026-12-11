package ui

import "testing"

func TestInlineLinkMenuRetainsSelectedParagraphEditingItems(t *testing.T) {
	tt := NewTester(func() {
		popupTestTheme()
		Column().Selectable().Children(func() {
			RichText(func() {
				Text("before ")
				Link("link", "").ContextMenu(func(m *Menu) { m.Item("copy link"); m.EditItems() })
				Text(" after")
			}).Label("paragraph")
		})
	}, 480, 240)
	p, _ := tt.Find("paragraph")
	tt.ClickAt(Point{p.X + 3, p.Y + p.H/2})
	tt.Key(Cmd, KeyA)
	tt.Key(Cmd, KeyC)
	if tt.Clipboard() != "before link after" {
		t.Fatal("fixture did not select paragraph", tt.Clipboard())
	}
	r, _ := tt.Find("link")
	tt.RightClickAt(Point{r.X + 3, r.Y + r.H/2})
	if err := tt.Click("Copy"); err != nil {
		t.Fatal("link displaced selected text commands", err, tt.Texts())
	}
	if tt.Clipboard() != "before link after" {
		t.Fatal("link right click cleared selection", tt.Clipboard())
	}
}
