package richtext

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

func TestPlainTextDisablesFormattingAndSubstitutesAttachmentNamesOnCopyCut(t *testing.T) {
	chip := &Attachment{Name: "@README.md", Width: 64, Height: 20, Descent: 4}
	initial := NewText("check ").
		Append(string(ObjectReplacement), Attributes{Attachment: chip}).
		Append(" now", Attributes{})
	doc := NewDocument(initial)
	tt := ui.NewTester(func() {
		EditorBase(doc, EditorOptions{
			Label:     "composer",
			PlainText: true,
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
	}, 360, 140)
	if err := tt.Click("composer"); err != nil {
		t.Fatal(err)
	}
	ed := doc.shown

	// Select all and verify formatting commands and shortcuts are rejected.
	doc.SetSelection(0, doc.Text().Len())
	tt.Frame()
	if ed.Command("bold", false) || ed.Command("bold", true) {
		t.Fatal("PlainText editor accepted bold command")
	}
	if ed.Command("heading1", false) || ed.Command("heading1", true) {
		t.Fatal("PlainText editor accepted heading1 command")
	}
	tt.Key(ui.Cmd, ui.KeyB)
	if doc.Formatting().Bold != FormatOff {
		t.Fatalf("Cmd+B formatted text in PlainText editor: %+v", doc.Formatting())
	}

	// Copy substitutes Attachment.Name in plain text.
	if !ed.Command("copy", true) {
		t.Fatal("copy command failed")
	}
	if got := tt.Clipboard(); got != "check @README.md now" {
		t.Fatalf("PlainText copy = %q, want %q", got, "check @README.md now")
	}

	// Cut also substitutes Attachment.Name and removes the selection.
	if !ed.Command("cut", true) {
		t.Fatal("cut command failed")
	}
	if got := tt.Clipboard(); got != "check @README.md now" {
		t.Fatalf("PlainText cut = %q, want %q", got, "check @README.md now")
	}
	if got := doc.Text().String(); got != "" {
		t.Fatalf("text after cut = %q, want empty", got)
	}

	// Paste in PlainText mode forces matchStyle=true (ignores rich HTML formatting).
	rich := transfer.New(transfer.NewItem(
		transfer.Bytes(transfer.HTML, []byte("<h1><b>Rich</b></h1>")),
		transfer.Bytes(transfer.Text, []byte("Plain")),
	))
	tt.SetClipboardData(rich)
	if !ed.Command("paste", true) {
		t.Fatal("paste command failed")
	}
	if got := doc.Text().String(); got != "Plain" {
		t.Fatalf("PlainText paste = %q, want %q", got, "Plain")
	}
	doc.SetSelection(0, doc.Text().Len())
	if f := doc.Formatting(); f.Bold != FormatOff || f.Paragraph.Heading != 0 {
		t.Fatalf("PlainText paste applied rich formatting: %+v", f)
	}
	assertNoUntracked(t, tt)
}

func TestOnPasteAndPasteAndMatchStyleCommandRouting(t *testing.T) {
	doc := NewDocument(NewText("hi "))
	var pasted []string
	var commands []string
	interceptPaste := true
	interceptCmd := false

	tt := ui.NewTester(func() {
		EditorBase(doc, EditorOptions{
			Label:     "composer",
			PlainText: true,
			OnPaste: func(s string) bool {
				pasted = append(pasted, s)
				return interceptPaste
			},
			OnCommand: func(name string) bool {
				commands = append(commands, name)
				return interceptCmd
			},
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
	}, 320, 120)
	if err := tt.Click("composer"); err != nil {
		t.Fatal(err)
	}
	doc.SetSelection(doc.Text().Len(), doc.Text().Len())
	tt.SetClipboard("clipboard-payload")

	// OnPaste returning true consumes the paste without inserting text.
	tt.Key(ui.Cmd, ui.KeyV)
	if len(pasted) != 1 || pasted[0] != "clipboard-payload" {
		t.Fatalf("OnPaste received %v, want [clipboard-payload]", pasted)
	}
	if got := doc.Text().String(); got != "hi " {
		t.Fatalf("text changed when OnPaste consumed paste: %q", got)
	}

	// Shift+Cmd+V must route through Command("pasteAndMatchStyle", true), invoking OnCommand.
	interceptCmd = true
	commands = nil
	tt.Key(ui.Cmd|ui.Shift, ui.KeyV)
	if len(commands) != 1 || commands[0] != "pasteAndMatchStyle" {
		t.Fatalf("Shift+Cmd+V commands = %v, want [pasteAndMatchStyle]", commands)
	}

	// Shift+Alt+Cmd+V also routes through Command("pasteAndMatchStyle", true).
	commands = nil
	tt.Key(ui.Cmd|ui.Alt|ui.Shift, ui.KeyV)
	if len(commands) != 1 || commands[0] != "pasteAndMatchStyle" {
		t.Fatalf("Shift+Alt+Cmd+V commands = %v, want [pasteAndMatchStyle]", commands)
	}

	// When OnCommand and OnPaste both return false, default paste inserts text.
	interceptCmd = false
	interceptPaste = false
	tt.Key(ui.Cmd|ui.Shift, ui.KeyV)
	if got := doc.Text().String(); got != "hi clipboard-payload" {
		t.Fatalf("fallthrough paste = %q, want %q", got, "hi clipboard-payload")
	}
	assertNoUntracked(t, tt)
}

func TestInlineAttachmentDescentClickTooltipCursorAndKeepsFocus(t *testing.T) {
	var clicked []ui.Rect
	var drawn ui.Rect
	chip := &Attachment{
		Name:    "@main.go",
		Tooltip: "/repo/cmd/main.go",
		Width:   72,
		Height:  20,
		Descent: 4,
		Draw: func(_ *ui.Painter, r ui.Rect) {
			drawn = r
		},
		OnClick: func(r ui.Rect) {
			clicked = append(clicked, r)
		},
	}

	// Verify clipAttachment JSON round-trip preserves Descent.
	raw, err := json.Marshal(NewText("").Append(string(ObjectReplacement), Attributes{Attachment: chip}))
	if err != nil {
		t.Fatal(err)
	}
	var decoded Text
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if got := decoded.AttributesAt(0).Attachment; got == nil || got.Descent != 4 || got.Height != 20 || got.Width != 72 {
		t.Fatalf("JSON round-trip attachment = %+v, want W=72 H=20 Descent=4", got)
	}

	doc := NewDocument(NewText("see ").
		Append(string(ObjectReplacement), Attributes{Attachment: chip}).
		Append(" end", Attributes{}))
	var edEl ui.Element
	tt := ui.NewTester(func() {
		edEl = EditorBase(doc, EditorOptions{
			Label:           "composer",
			PlainText:       true,
			FontSize:        14,
			LineHeight:      24.0 / 14.0,
			ExactLineHeight: true,
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
	}, 360, 120)
	tt.Frame()

	ed := doc.shown
	if drawn.W != 72 || drawn.H != 20 {
		t.Fatalf("painted attachment rect = %+v, want W=72 H=20", drawn)
	}

	// Verify layout passed ObjectHeight = H - Descent and ObjectDescent = Descent.
	pv := ed.rows[seqAt(ed.text.seq(), 0).id]
	if pv == nil || len(pv.runs) < 2 {
		t.Fatalf("missing paragraph view runs: %+v", pv)
	}
	rl := pv.runs[1]
	if rl.ow != 72 || rl.oh != 20 || rl.od != 4 {
		t.Fatalf("runLook object metrics = (ow=%v oh=%v od=%v), want (72, 20, 4)", rl.ow, rl.oh, rl.od)
	}

	// attachmentAt hits the exact painted rect.
	center := drawn.Center()
	hit, hitRect := ed.attachmentAt(center)
	if hit != chip || hitRect != drawn {
		t.Fatalf("attachmentAt(%v) = (%v, %+v), want (%v, %+v)", center, hit, hitRect, chip, drawn)
	}

	// PointerCursor and KeepsFocusAtPoint use editor-local coordinates.
	eb := edEl.LayoutBounds()
	local := ui.Point{X: center.X - eb.X, Y: center.Y - eb.Y}
	if cur := ed.PointerCursor(local.X, local.Y); cur != style.CursorPointer {
		t.Fatalf("PointerCursor on clickable chip = %v, want CursorPointer", cur)
	}
	if !ed.KeepsFocusAtPoint(local) {
		t.Fatal("KeepsFocusAtPoint returned false on clickable attachment")
	}
	if ed.KeepsFocusAtPoint(ui.Point{X: 2, Y: local.Y}) {
		t.Fatal("KeepsFocusAtPoint returned true over plain text")
	}

	// Hover updates tooltip signal to Attachment.Tooltip, and moving off clears it.
	tt.MoveTo(center)
	if got := ed.hoverTip.Peek(); got != "/repo/cmd/main.go" {
		t.Fatalf("hoverTip over chip = %q, want %q", got, "/repo/cmd/main.go")
	}
	tt.MoveTo(ui.Point{X: eb.X + 2, Y: center.Y})
	if got := ed.hoverTip.Peek(); got != "" {
		t.Fatalf("hoverTip over plain text = %q, want empty", got)
	}

	// Short tap (<4px) dispatches OnClick with the chip's rect.
	tt.ClickAt(center)
	if len(clicked) != 1 || clicked[0] != drawn {
		t.Fatalf("tap clicked = %+v, want [%+v]", clicked, drawn)
	}

	// Dragging across the chip (>=4px) selects text and does NOT fire OnClick.
	tt.Drag(center, ui.Point{X: center.X + 40, Y: center.Y})
	if len(clicked) != 1 {
		t.Fatalf("drag unexpectedly fired OnClick: count=%d", len(clicked))
	}
	assertNoUntracked(t, tt)
}

func TestMaxLinesAutoGrowsClampsAndReflows(t *testing.T) {
	const lineH = float32(24)
	const padY = float32(6)
	doc := NewDocument(NewText("line 1"))
	var edEl ui.Element
	widthSig := ui.NewSignal[float32](320)

	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			edEl = EditorBase(doc, EditorOptions{
				Label:           "composer",
				PlainText:       true,
				MaxLines:        3,
				FontSize:        14,
				LineHeight:      lineH / 14.0,
				ExactLineHeight: true,
				Theme:           &Theme{Padding: [2]float32{8, padY}},
			}).Style(style.Width(widthSig))
		})
	}, 400, 300)
	tt.Frame()

	wantH := func(lines int) float32 { return float32(lines)*lineH + 2*padY }
	checkH := func(label string, lines int) {
		t.Helper()
		got := edEl.LayoutBounds().H
		want := wantH(lines)
		if math.Abs(float64(got-want)) > 1 {
			t.Fatalf("%s: height = %v, want %v (%d lines + padY)", label, got, want, lines)
		}
	}

	checkH("1 line", 1)

	doc.SetText(NewText("line 1\nline 2"))
	tt.Frame()
	checkH("2 lines", 2)

	doc.SetText(NewText("line 1\nline 2\nline 3\nline 4\nline 5"))
	tt.Frame()
	checkH("clamped at MaxLines=3", 3)

	// Shrinking back to 1 long line and narrowing width triggers wrap growth.
	doc.SetText(NewText(strings.Repeat("word ", 12)))
	tt.Frame()
	wideH := edEl.LayoutBounds().H
	widthSig.Set(100)
	tt.Frame()
	narrowH := edEl.LayoutBounds().H
	if narrowH <= wideH {
		t.Fatalf("narrowing width did not grow wrapped MaxLines editor: wide=%v narrow=%v", wideH, narrowH)
	}
	if narrowH > wantH(3)+1 {
		t.Fatalf("narrowed height %v exceeded MaxLines=3 cap %v", narrowH, wantH(3))
	}
	assertNoUntracked(t, tt)
}

func TestExactLineHeightKeepsMixedCJKAdvanceUniform(t *testing.T) {
	const lineH = float32(24)
	latinDoc := NewDocument(NewText("hello\nworld"))
	mixedDoc := NewDocument(NewText("hello 中文混排\n第二行 English"))
	var latinEl, mixedEl ui.Element

	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			latinEl = EditorBase(latinDoc, EditorOptions{
				Label:           "latin",
				PlainText:       true,
				MaxLines:        5,
				FontSize:        14,
				LineHeight:      lineH / 14.0,
				ExactLineHeight: true,
			}).Style(style.Width(300))
			mixedEl = EditorBase(mixedDoc, EditorOptions{
				Label:           "mixed",
				PlainText:       true,
				MaxLines:        5,
				FontSize:        14,
				LineHeight:      lineH / 14.0,
				ExactLineHeight: true,
			}).Style(style.Width(300))
		})
	}, 360, 260)
	tt.Frame()

	lh := latinEl.LayoutBounds().H
	mh := mixedEl.LayoutBounds().H
	if math.Abs(float64(lh-2*lineH)) > 1 {
		t.Fatalf("latin 2-line height = %v, want %v", lh, 2*lineH)
	}
	if math.Abs(float64(mh-lh)) > 0.5 {
		t.Fatalf("mixed CJK height = %v differs from Latin height %v under ExactLineHeight", mh, lh)
	}
	assertNoUntracked(t, tt)
}

func TestWrapWidthUsesFullRowWidthWithoutCaretInset(t *testing.T) {
	sample := "The quick brown fox jumps over the lazy dog"
	doc := NewDocument(NewText(sample))

	// First lay out wide to read the exact unwrapped line width.
	tt := ui.NewTester(func() {
		EditorBase(doc, EditorOptions{
			Label:     "editor",
			PlainText: true,
			FontSize:  14,
		}).Style(style.Width(500), style.Height(80))
	}, 520, 100)
	tt.Frame()
	pv := doc.shown.rows[seqAt(doc.shown.text.seq(), 0).id]
	exactW, singleH := pv.t.size()

	// Now place the same text in an editor whose exact width is ceil(exactW).
	// Without the -1 wrap inset, it must still stay on 1 line!
	doc2 := NewDocument(NewText(sample))
	fitW := float32(math.Ceil(float64(exactW)))
	tt2 := ui.NewTester(func() {
		EditorBase(doc2, EditorOptions{
			Label:     "fit",
			PlainText: true,
			FontSize:  14,
		}).Style(style.Width(fitW), style.Height(80))
	}, fitW+20, 100)
	if err := tt2.Click("fit"); err != nil {
		t.Fatal(err)
	}
	doc2.SetSelection(doc2.Text().Len(), doc2.Text().Len())
	tt2.Frame()
	pv2 := doc2.shown.rows[seqAt(doc2.shown.text.seq(), 0).id]
	_, fittedH := pv2.t.size()
	if fittedH > singleH+1 {
		t.Fatalf("exact-width editor wrapped into extra line: singleH=%v fittedH=%v (exactW=%v fitW=%v)", singleH, fittedH, exactW, fitW)
	}
	assertNoUntracked(t, tt)
	assertNoUntracked(t, tt2)
}

func TestEditorBaseOnFocusChainAndPlaceholderFunc(t *testing.T) {
	doc := NewDocument(NewText(""))
	externalFocus := false
	var painted string
	placeholderSig := ui.NewSignal("first placeholder")
	tt := ui.NewTester(func() {
		EditorBase(doc, EditorOptions{
			Label:     "chained-editor",
			PlainText: true,
			PlaceholderFunc: func() string {
				painted = placeholderSig.Peek()
				return painted
			},
		}).Style(style.Width(style.Fill), style.Height(style.Fill)).OnFocus(func(in bool) {
			externalFocus = in
		})
	}, 320, 120)

	if err := tt.Focus("chained-editor"); err != nil {
		t.Fatalf("focus failed: %v", err)
	}
	tt.Frame()
	if !externalFocus {
		t.Fatal("expected external OnFocus handler to be invoked")
	}
	if !doc.shown.focused {
		t.Fatal("expected EditorBase internal focused state to remain true when caller chains OnFocus")
	}
	placeholderSig.Set("second placeholder")
	doc.RepaintPlaceholder()
	tt.Frame()
	if got := painted; got != "second placeholder" {
		t.Fatalf("expected PlaceholderFunc to return updated placeholder, got %q", got)
	}
}
