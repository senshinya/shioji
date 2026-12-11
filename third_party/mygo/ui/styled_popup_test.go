package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
)

func popupTestTheme() {
	c := Current()
	c.SetMenuPresentation(PopoverMenus)
	c.SetMenuStyle(MenuStyle{
		Panel:        style.Of(style.Background(style.Hex("#ffffff")), style.Padding(3), style.Radius(7), style.FontSize(13)),
		Item:         style.Of(style.Height(26), style.Padding(3, 7), style.Radius(4), style.Gap(8), style.FontSize(13), style.FixedLineHeight(20)),
		Separator:    style.Margin(3, 4),
		Highlight:    style.Background(style.Hex("#eeeeee")),
		SubmenuDelay: 200 * time.Millisecond,
	})
	c.SetTooltipStyle(style.Of(
		style.Background(style.Palette.Background),
		style.TextColor(style.Palette.Text),
		style.BorderWidth(1),
		style.BorderColor(style.Palette.Border),
		style.Radius(6),
		style.Padding(6, 10),
		style.FontSize(12),
		style.FixedLineHeight(18),
		style.MaxWidth(320),
	))
}

func TestStyledAutomaticEditingMenuPreservesSelectedText(t *testing.T) {
	draft := NewSignal("hello world")
	tt := NewTester(func() {
		popupTestTheme()
		TextInput(draft).Label("draft").Style(style.Width(220), style.Height(32))
	}, 400, 240)
	tt.Click("draft")
	tt.Key(Cmd, KeyA)
	tt.RightClick("draft")
	if !tt.HasText("Copy") {
		t.Fatal("automatic menu still uses platform renderer", tt.Menu())
	}
	if err := tt.Click("Copy"); err != nil {
		t.Fatal(err)
	}
	if tt.Clipboard() != "hello world" {
		t.Fatal("selection lost", tt.Clipboard())
	}
	if !tt.Focused("draft") {
		t.Fatal("menu did not restore editing focus")
	}
}

func TestStyledVirtualTextEditingMenuUsesSameRenderer(t *testing.T) {
	items := make([]int, 100)
	for i := range items {
		items[i] = i
	}
	tt := NewTester(func() {
		popupTestTheme()
		List(items, func(i int) int { return i }, func(i int, _ ListRow) {
			Text("selectable virtual row").Style(style.Height(28)).Selectable()
		}).Style(style.Width(300), style.Height(150))
	}, 400, 240)
	tt.RightClick("selectable virtual row")
	if !tt.HasText("Copy") {
		t.Fatal("virtual text escaped to platform menu", tt.Menu())
	}
}

func TestStyledMenuClosesOnBlurAndOutsideScroll(t *testing.T) {
	var windowOpen, buttonOpen bool
	tt := NewTester(func() {
		popupTestTheme()
		c := Current()
		b := ButtonBase().Label("source").Style(style.Width(120), style.Height(28)).ContextMenu(func(m *Menu) { m.Item("action") })
		Effect(func() {
			windowOpen = c.MenuOpen()
			buttonOpen = b.MenuOpen()
		})
	}, 400, 240)
	if windowOpen || buttonOpen {
		t.Fatal("menu reported open before opening")
	}
	tt.RightClick("source")
	if !windowOpen || !buttonOpen {
		t.Fatal("MenuOpen signal did not update when menu opened", windowOpen, buttonOpen)
	}
	tt.SetFocused(false)
	if tt.HasText("action") {
		t.Fatal("menu survived window blur")
	}
	if windowOpen || buttonOpen {
		t.Fatal("MenuOpen signal stayed true after blur")
	}
	tt.SetFocused(true)
	tt.RightClick("source")
	tt.Scroll(Point{300, 150}, 0, 40)
	if tt.HasText("action") {
		t.Fatal("menu survived outside scrolling")
	}
}

func TestStyledMenuSubmenuWaitsWithoutStealingFocus(t *testing.T) {
	tt := NewTester(func() {
		popupTestTheme()
		ButtonBase().Label("source").Style(style.Width(120), style.Height(28)).ContextMenu(func(m *Menu) {
			m.Submenu("more", func(m *Menu) { m.Item("child") })
			m.Item("last")
		})
	}, 400, 240)
	tt.RightClick("source")
	r, _ := tt.Find("more")
	tt.MoveTo(Point{r.X + 10, r.Y + 10})
	tt.Advance(150 * time.Millisecond)
	if tt.HasText("child") {
		t.Fatal("submenu opened without hover delay")
	}
	tt.Advance(50 * time.Millisecond)
	if !tt.HasText("child") {
		t.Fatal("delayed submenu never opened")
	}
	tt.Key(0, KeyEscape)
	if tt.HasText("child") {
		t.Fatal("Escape did not close submenu")
	}
	tt.Key(0, KeyEscape)
	if tt.HasText("more") {
		t.Fatal("root Escape did not close menu")
	}
}

func TestStyledTooltipExplainsDisabledWithoutOfferingAction(t *testing.T) {
	clicks := 0
	tt := NewTester(func() {
		popupTestTheme()
		ButtonBase().Label("disabled").Style(style.Width(120), style.Height(28)).Disabled(true).Tooltip("not connected").OnClick(func() {
			clicks++
		})
	}, 400, 240)
	r, _ := tt.Find("disabled")
	tt.MoveTo(Point{r.X + 10, r.Y + 10})
	tt.Advance(601 * time.Millisecond)
	if !tt.HasText("not connected") {
		t.Fatal("disabled reason cannot be discovered")
	}
	tt.ClickAt(Point{r.X + 10, r.Y + 10})
	if clicks != 0 {
		t.Fatal("disabled explanation enabled action")
	}
}

func TestTooltipSuppressedWhileMenuOpen(t *testing.T) {
	tt := NewTester(func() {
		popupTestTheme()
		Row().Children(func() {
			ButtonBase().Label("source").Style(style.Width(100), style.Height(28)).ContextMenu(func(m *Menu) { m.Item("action") })
			ButtonBase().Label("other").Style(style.Width(100), style.Height(28)).Tooltip("other tip")
		})
	}, 400, 240)
	tt.RightClick("source")
	r, _ := tt.Find("other")
	tt.MoveTo(Point{r.X + 10, r.Y + 10})
	tt.Advance(time.Second)
	if tt.HasText("other tip") {
		t.Fatal("plain tooltip showed while content menu was open")
	}
}

func TestLongTooltipFitsWholeLinesBesideItsAnchor(t *testing.T) {
	const width, height = 240, 225
	command := "/bin/zsh -lc 'printf example\n" + strings.Repeat("printf %s \"Shioji 命令详情\"\n", 30) + "'"
	for _, top := range []float32{12, 100, 191} {
		tt := NewTester(func() {
			popupTestTheme()
			ButtonBase().Style(style.Position(style.Absolute), style.Top(top), style.Left(12), style.Width(100), style.Height(22)).Label("command").Tooltip(command)
		}, width, height)
		tt.MoveTo(Point{50, top + 10})
		tt.Advance(time.Second)

		tips, ok := tt.e.tips.(*tipState)
		if !ok || !tips.l.open || tips.plainText == 0 {
			t.Fatal("command tooltip did not open")
		}
		tipID := tips.l.root
		labelID := tips.plainText
		tl := tt.e.tcache[labelID].l
		if tl == nil || !tl.Truncated || len(tl.Lines) < 2 {
			t.Fatalf("long tooltip should end with a truncated preview of whole lines: tl=%v", tl)
		}
		bounds := tt.e.absRect(tipID)
		labelBounds := tt.e.absRect(labelID)
		_, ct, _, _ := tt.e.style(labelID).edges()
		textBottom := labelBounds.Y + ct + tl.Height
		if bounds.X < layerMargin || bounds.X+bounds.W > width-layerMargin ||
			bounds.Y < layerMargin || bounds.Y+bounds.H > height-layerMargin ||
			textBottom > bounds.Y+bounds.H+0.5 {
			t.Fatalf("tooltip text overflows at anchor y=%g: bounds=%+v, text bottom=%g", top, bounds, textBottom)
		}
		if top == 12 && bounds.Y < top+22 || top == 191 && bounds.Y+bounds.H > top {
			t.Fatalf("tooltip does not use the open side of anchor y=%g: %+v", top, bounds)
		}
	}
}

func TestSubmenuPointerHandoffRoutesKeysToHoveredLevel(t *testing.T) {
	chosen := ""
	tt := NewTester(func() {
		popupTestTheme()
		ButtonBase().Label("source").Style(style.Width(120), style.Height(28)).ContextMenu(func(m *Menu) {
			m.Submenu("more", func(m *Menu) {
				m.Item("child1").OnClick(func() { chosen = "child1" })
				m.Item("child2").OnClick(func() { chosen = "child2" })
			})
			m.Item("last").OnClick(func() { chosen = "last" })
		})
	}, 500, 300)
	tt.RightClick("source")
	r, _ := tt.Find("more")
	tt.MoveTo(Point{r.X + 8, r.Y + 10})
	tt.Advance(200 * time.Millisecond)
	child, ok := tt.Find("child1")
	if !ok {
		t.Fatal("submenu did not open")
	}
	tt.MoveTo(Point{child.X + 8, child.Y + 10})
	tt.Key(0, KeyDown)
	tt.Key(0, KeyEnter)
	if chosen != "child2" {
		t.Fatal("keyboard followed parent after pointer entered child", chosen)
	}
}

func TestMenuKeyboardNavigationDoesNotCommitPlainInputComposition(t *testing.T) {
	draft := NewSignal("")
	tt := NewTester(func() {
		popupTestTheme()
		Column().Children(func() {
			TextArea(draft).Label("draft").Style(style.Width(220), style.Height(60))
			ButtonBase().Label("object").Style(style.Width(120), style.Height(28)).ContextMenu(func(m *Menu) { m.Item("action") })
		})
	}, 500, 300)
	tt.Click("draft")
	tt.Compose("ni", 2)
	tt.RightClick("object")
	tt.Key(0, KeyDown)
	tt.Key(0, KeyEscape)
	tt.Compose("", 0)
	if draft.Peek() != "" {
		t.Fatal("menu navigation committed composition", draft.Peek())
	}
}
