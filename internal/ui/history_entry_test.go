package ui

import (
	"fmt"
	"math"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func TestHistoryEditorEntryDoesNotRewrapInlineMessageForOneFrame(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, references := range []bool{false, true} {
			t.Run(fmt.Sprintf("dark=%t/references=%t", dark, references), func(t *testing.T) {
				v, ui, item := historyFixture()
				enableReferenceHistory(v)
				item.Text = " 请检查边界条件 "
				if references {
					item.Skills = []domain.SkillReference{{ID: "check", Name: "check"}}
					item.Attachments = []domain.Attachment{{ID: "file", Name: "rotate_test.go", SourcePath: "/project/rotate_test.go", MIME: "text/plain"}}
					item.ReferencePositions = []domain.ReferencePosition{{SkillID: "check", Position: 0}, {AttachmentID: "file", Position: len([]rune(item.Text))}}
				}
				d := v.Model.Details["s"]
				d.Items[0] = item
				v.Model.Details["s"] = d
				ui.SetDark(dark)
				v.Sync()
				ui.Frame()
				ui.Advance(time.Second)
				label := item.Text
				if references {
					label = "用户消息正文"
				}
				before, ok := ui.Find(label)
				if !ok || before.H > 24.5 {
					t.Fatal("fixture is not a one-line message", before, ok)
				}
				if err := ui.Click("修改并重新开始"); err != nil {
					t.Fatal(err)
				}
				first, ok := ui.Find("编辑历史消息")
				if !ok || math.Abs(float64(first.X-before.X)) > .5 || math.Abs(float64(first.Y-before.Y)) > .5 {
					t.Fatal("opening editor shifts text before its width animation", before, first)
				}
				for frame := 0; frame < 24; frame++ {
					binding := v.composerDocuments[v.Model.HistoryDraftKey()]
					for _, paragraph := range binding.doc.VisibleParagraphs() {
						if paragraph.Height > 24.5 {
							t.Fatalf("one-line message flashes as wrapped text during editor entry, frame %d: %+v", frame, paragraph)
						}
					}
					ui.Advance(time.Second / 60)
				}
			})
		}
	}
}

func TestHistoryEditorKeepsVisibleLinesWhileResizing(t *testing.T) {
	v, ui, item := historyFixture()
	v.beginHistoryEdit(item)
	ui.Frame()
	ui.Advance(600 * time.Millisecond)
	ui.Key(n.Cmd, n.KeyA)
	ui.Type("第一行 first\n第二行 second")
	ui.Advance(500 * time.Millisecond)
	doc := v.composerDocuments[v.Model.HistoryDraftKey()].doc
	before, _ := ui.Find("历史消息编辑器")
	for frame := 0; frame < 32; frame++ {
		switch frame {
		case 0, 3:
			ui.Key(0, n.KeyEnter)
			ui.Type("新的一行")
		case 8:
			ui.Key(n.Cmd, n.KeyA)
			ui.Type("第一行 first\n第二行 second")
		}
		ui.Frame()
		lines := doc.VisibleParagraphs()
		if len(lines) < 2 || lines[0].Index != 0 || math.Abs(float64(lines[0].Top)) > .5 {
			t.Fatalf("frame %d: existing lines scrolled away during resize: %+v", frame, lines)
		}
		row, _ := ui.Find("用户消息")
		panel, _ := ui.Find("历史消息编辑器")
		if math.Abs(float64(row.H-panel.H)) > 1 {
			t.Fatalf("frame %d: row height %.1f lags editor %.1f", frame, row.H, panel.H)
		}
		if frame == 3 && (panel.H <= before.H || panel.H >= before.H+2*userMessageLeading) {
			t.Fatalf("editor did not grow smoothly: %.1f -> %.1f", before.H, panel.H)
		}
		ui.Advance(time.Second / 60)
	}
	after, _ := ui.Find("历史消息编辑器")
	if math.Abs(float64(after.H-before.H)) > 1 {
		t.Fatalf("editor did not settle after deletion: %.1f -> %.1f", before.H, after.H)
	}
}
