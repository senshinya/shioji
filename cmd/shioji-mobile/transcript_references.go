//go:build ios || android

package main

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func (a *mobileApp) sentMessageBody(parent *mygo.Window, session domain.Session, runs []mobileclient.SentMessageRun,
	text string, mark *markdown.RangeDecoration) {
	c := ui.Current()
	size := float32(a.model.Preferences.ReplySize)
	if len(runs) == 1 && !runs[0].Inline() && !mobileMessageURL.MatchString(runs[0].Text) {
		if runs[0].Text != "" {
			el := label(runs[0].Text, size, mobilePalette.ink).Style(s.FixedLineHeight(mobileScaledSize(transcriptLeading * size))).Selectable()
			decorateTranscriptText(el, text, mark, nil)
		}
		return
	}
	refByOffset := make(map[int]mobileclient.SentMessageRun)
	scale := ui.Untrack(c.Preferences).TextScale
	font := ui.Font{Family: ui.Untrack(c.Theme).Font, Size: size * scale}
	tagFont := ui.Font{Family: ui.Untrack(c.Theme).Font, Size: (controlTextSize - 1) * scale}
	column := ui.Column().Selectable()
	column.Children(func() {
		body := ui.RichText(func() {
			offset := 0
			for i, run := range runs {
				if !run.Inline() {
					a.messageTextLinks(parent, session, run.Text)
					offset += utf8.RuneCountInString(run.Text)
					continue
				}
				icon := terminalSymbol
				if run.Goal {
					icon = goalSymbol
				} else if run.Attachment != nil {
					icon = filesSymbol
					if run.Attachment.Kind == domain.DiffCommentResource {
						icon = conversationsSymbol
					}
				}
				chip := sentReferenceChip(run.Text, font, tagFont, icon)
				refByOffset[offset] = run
				runCopy := run
				tag := ui.Box().Key(i).Style(
					s.Width(chip.width),
					s.Height(chip.height),
					s.BaselineShift(-chip.descent),
				).Draw(func(painter *ui.Painter, rect ui.Rect) {
					chip.draw(painter, rect, palette())
				})
				if runCopy.Attachment != nil && parent != nil && session.ID != "" {
					tag.Role(ui.RoleButton).Label("预览引用：" + runCopy.Text).OnClick(func() {
						a.attachmentPage(parent, session, *runCopy.Attachment, false)
					})
				}
				offset++
			}
		}).Label(sentMessageText(runs)).Style(
			s.FontSize(font.Size),
			s.FixedLineHeight(transcriptLeading*font.Size),
			s.TextColor(mobilePalette.ink),
		).Selectable()
		decorateTranscriptText(body, text, mark, func(offset int, end bool) int {
			source, display := 0, 0
			for _, run := range runs {
				if run.Goal {
					length := utf8.RuneCountInString(run.Text)
					if offset < source+length || end && offset == source+length {
						if end && offset > source {
							return display + 1
						}
						return display
					}
					source += length
					display++
					continue
				}
				if run.Inline() {
					if end && source == offset {
						return display
					}
					display++
					continue
				}
				length := utf8.RuneCountInString(run.Text)
				if offset < source+length || end && offset == source+length {
					return display + offset - source
				}
				source += length
				display += length
			}
			return display
		})
	})
	column.CopyData(func(parts []ui.SelectedText) transfer.Data {
		var out strings.Builder
		for i, part := range parts {
			if i != 0 {
				out.WriteByte('\n')
			}
			offset := part.Start
			text := []rune(part.Text)
			for _, r := range text[part.Start:part.End] {
				if ref, exists := refByOffset[offset]; exists {
					out.WriteString(ref.Text)
				} else {
					out.WriteRune(r)
				}
				offset++
			}
		}
		return transfer.TextData(out.String())
	})
}

type mobileReferenceChip struct {
	width, height, descent float32
	draw                   func(*ui.Painter, ui.Rect, colors)
}

func sentReferenceChip(name string, font, tagFont ui.Font, icon *ui.SVG) mobileReferenceChip {
	const maxLabelWidth = 156
	tagAttr := fontStyleAttr(tagFont)
	layout := ui.ShapeText(name, tagAttr, 0)
	width := layout.Width
	if width > maxLabelWidth {
		glyphs := []rune(name)
		end := sort.Search(len(glyphs), func(i int) bool {
			return ui.ShapeText(string(glyphs[:i+1])+"…", tagAttr, 0).Width > maxLabelWidth
		})
		layout = ui.ShapeText(string(glyphs[:end])+"…", tagAttr, 0)
		width = layout.Width
	}
	const inset, gap float32 = 5, 4
	height := max(19, tagFont.Size+5)
	iconSize := min(17, tagFont.Size)
	measure := "Hg"
	for _, r := range name {
		if unicode.Is(unicode.Han, r) {
			measure = "国"
			break
		}
	}
	textInk := tagFont.InkBounds(measure)
	messageInk := font.InkBounds(measure)
	var ascent float32
	if len(layout.Lines) > 0 {
		ascent = layout.Lines[0].Ascent
	} else {
		ascent = tagFont.Metrics().Ascent
	}
	textTop := height/2 - (textInk.Y + textInk.H/2) - ascent
	descent := max(0, height/2+messageInk.Y+messageInk.H/2)
	return mobileReferenceChip{
		width:   width + iconSize + gap + inset*2,
		height:  height,
		descent: descent,
		draw: func(painter *ui.Painter, r ui.Rect, p colors) {
			painter.Fill(r, p.canvas, 5)
			paintCenteredSymbol(painter, icon, ui.Rect{X: r.X + inset, Y: r.Y + (r.H-iconSize)/2, W: iconSize, H: iconSize}, p.secondary)
			painter.Text(layout, r.X+inset+iconSize+gap, r.Y+textTop, p.ink)
		},
	}
}

func sentMessageText(runs []mobileclient.SentMessageRun) string {
	var out strings.Builder
	for _, run := range runs {
		out.WriteString(run.Text)
	}
	return out.String()
}

func queueMessagePreview(input domain.Submission) {
	c := ui.Current()
	runs := mobileclient.SentMessageRuns(domain.Item{
		Text: input.Text, Attachments: input.Attachments, Skills: input.Skills, ReferencePositions: input.ReferencePositions,
	})
	readable := strings.Join(strings.Fields(sentMessageText(runs)), " ")
	if len(runs) == 1 && runs[0].Attachment == nil && runs[0].Skill == nil {
		oneLine(readable, controlTextSize, mobilePalette.ink)
		return
	}
	scale := ui.Untrack(c.Preferences).TextScale
	family := ui.Untrack(c.Theme).Font
	font, tagFont := ui.Font{Family: family, Size: controlTextSize * scale}, ui.Font{Family: family, Size: captionTextSize * scale}
	ui.RichText(func() {
		for i, run := range runs {
			if run.Attachment == nil && run.Skill == nil {
				text := strings.NewReplacer("\n", " ", "\r", "", "\t", " ").Replace(run.Text)
				ui.Text(text).Key(i)
				continue
			}
			symbol := terminalSymbol
			if run.Attachment != nil {
				symbol = filesSymbol
			}
			chip := sentReferenceChip(run.Text, font, tagFont, symbol)
			ui.Box().Key(i).Style(
				s.Width(chip.width),
				s.Height(chip.height),
				s.BaselineShift(-chip.descent),
			).Draw(func(painter *ui.Painter, rect ui.Rect) {
				chip.draw(painter, rect, palette())
			})
		}
	}).Label(readable).Style(
		s.FontSize(font.Size),
		s.TextColor(mobilePalette.ink),
		s.SingleLine(true),
		s.Ellipsis("…"),
	)
}
