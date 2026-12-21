package ui

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
)

func TestQuoteTrayTracksComposerHeight(t *testing.T) {
	for _, tc := range []struct {
		name, label, remove string
		count               int
	}{{"single", "引用片段", "移除引用", 1}, {"multiple", "引用片段列表", "清空全部引用", 3}} {
		t.Run(tc.name, func(t *testing.T) {
			m := layoutModel()
			v := New(m, nil, "")
			ui := n.NewTester(v.View, 1160, 760)
			defer ui.Close()
			ui.Advance(time.Second)
			base, _ := ui.Find("消息编辑器")
			input, _ := ui.Find("消息输入")
			for range tc.count {
				v.quoteExcerptToComposer(quoteSelectionState{ItemID: "i", Text: "选中回复中的一段文字"})
			}
			v.Sync()
			var inset float32
			for frame := range 18 {
				ui.Frame()
				editor, _ := ui.Find("消息编辑器")
				card, ok := ui.Find(tc.label)
				if frame == 0 {
					inset = card.Y - editor.Y
				}
				if !ok || math.Abs(float64(card.Y-editor.Y-inset)) > 1 {
					t.Errorf("opening frame %d: card did not follow the editor: %v, %v", frame, card, editor)
					break
				}
			}
			ui.Advance(time.Second)
			full, _ := ui.Find("消息编辑器")
			if full.H <= base.H {
				t.Fatal("quote tray did not expand", base, full)
			}
			if err := ui.Click(tc.remove); err != nil {
				t.Fatal(err)
			}
			if len(m.Attachments[m.DraftKey()]) != 0 {
				t.Fatal("exiting quotes still attached to draft")
			}
			prev := full.H
			moving := 0
			for frame := range 20 {
				ui.Frame()
				editor, _ := ui.Find("消息编辑器")
				if editor.H > prev+1 || prev-editor.H > (full.H-base.H)*.35 {
					t.Fatalf("closing frame %d: height jumped %.1f -> %.1f", frame, prev, editor.H)
				}
				if prev-editor.H > .5 {
					moving++
				}
				if got, _ := ui.Find("消息输入"); got != input {
					t.Fatalf("input moved: %v -> %v", input, got)
				}
				if editor.H > base.H+2 && !ui.HasText(tc.label) {
					t.Fatalf("quote vanished before closing frame %d at %.1f", frame, editor.H)
				}
				prev = editor.H
			}
			if moving < 6 || prev != base.H || ui.HasText(tc.label) {
				t.Fatalf("collapse did not settle, steps=%d height=%.1f want %.1f", moving, prev, base.H)
			}
		})
	}
}

func TestQuotePreparationDoesNotOpenFileStrip(t *testing.T) {
	dir := t.TempDir()
	m := layoutModel()
	c := app.NewController(dir)
	v := New(m, c, filepath.Join(dir, "client.json"))
	defer v.Saver.Close()
	ui := n.NewTester(v.View, 1160, 760)
	defer ui.Close()
	ui.Advance(time.Second)
	base, _ := ui.Find("消息编辑器")
	key := m.DraftKey()
	v.quoteExcerptToComposer(quoteSelectionState{ItemID: "i", Text: "选中文本"})
	// Hold the staging receipt until the draft has rendered its pending state.
	select {
	case update := <-c.Updates:
		v.Sync()
		ui.Advance(80 * time.Millisecond)
		if !v.preparingAttachments(key) {
			t.Fatal("submission unblocked before staging")
		}
		if got, _ := ui.Find("消息编辑器"); got != base || ui.HasText("准备附件…") {
			t.Errorf("file strip flashed while staging quote: %v -> %v", base, got)
		}
		update(m)
		v.Sync()
	case <-time.After(3 * time.Second):
		t.Fatal("quote staging did not finish")
	}
	ui.Advance(time.Second)
	if v.preparingAttachments(key) || !ui.HasText("引用片段") {
		t.Fatal("missing staged quote")
	}
}

func TestRemoveQuoteKeepsRemainingRowsInMotion(t *testing.T) {
	v := New(layoutModel(), nil, "")
	for _, text := range []string{"第一段", "第二段", "第三段"} {
		v.quoteExcerptToComposer(quoteSelectionState{ItemID: "i", Text: text})
	}
	ui := n.NewTester(v.View, 1160, 760)
	defer ui.Close()
	ui.Advance(time.Second)
	offset := func() float32 {
		t.Helper()
		row, ok := ui.Find("“第二段”")
		header, listed := ui.Find("引用片段列表")
		if !ok || !listed {
			t.Fatal("missing quote row", ui.Texts())
		}
		return row.Y - header.Y
	}
	before := offset()
	if err := ui.Click("移除引用"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(48 * time.Millisecond)
	mid := offset()
	ui.Advance(time.Second)
	after := offset()
	if !(before > mid && mid > after) || !ui.HasText("已引用 2 段回复") {
		t.Fatalf("remaining quote jumped: %.1f -> %.1f -> %.1f", before, mid, after)
	}
}
