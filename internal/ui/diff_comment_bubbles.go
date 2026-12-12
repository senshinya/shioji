package ui

import (
	"fmt"
	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"path"
	"shioji/internal/app"
	"shioji/internal/domain"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// One progress value drives all actual heights, including reversals.
type commentBubbleGeometry struct{ body, footer, shell, errorHeight float32 }
type commentBubbleMotion struct {
	from, target, shown commentBubbleGeometry
	startedAt           time.Time
	animating           bool
	initialized         bool
}

// The close path ends at 15.75/20 including its stroke. Keep icons centered
// in their hit slots, but align the reading group's visible edge to the grid.
const commentReadingActionOutset = (22-16)/2.0 + (20-15.75)*16/20

func commentDraftFromRecord(state *changesState, ref app.DraftAttachment, record domain.DiffCommentRecord) *diffCommentDraft {
	d := &diffCommentDraft{UIKey: ref.Attachment.ID, Original: record.Content.Comment, Text: record.Content.Comment, Snapshot: record.Snapshot, Versions: state.Versions, Editing: ref.Attachment}
	for _, part := range record.Content.Fragments {
		side := editor.DiffNew
		if part.Side == "base" {
			side = editor.DiffOld
		}
		d.Selection.Fragments = append(d.Selection.Fragments, editor.DiffTextFragment{Side: side, Start: part.Start, End: part.End, StartLine: part.StartLine, EndLine: part.EndLine, Text: part.Text})
	}
	return d
}

func commentDraftParts(d *diffCommentDraft) []domain.CodeSelection {
	parts := make([]domain.CodeSelection, 0, len(d.Selection.Fragments))
	for _, p := range d.Selection.Fragments {
		side := "target"
		if p.Side == editor.DiffOld {
			side = "base"
		}
		parts = append(parts, domain.CodeSelection{Side: side, Start: p.Start, End: p.End, Text: p.Text})
	}
	return parts
}

func appendCommentAnnotation(s *changesState, d *diffCommentDraft, height float32) {
	if height <= 0 || len(d.Selection.Fragments) == 0 {
		return
	}
	last := d.Selection.Fragments[len(d.Selection.Fragments)-1]
	s.Diff.Annotations = append(s.Diff.Annotations, editor.DiffAnnotation{Side: last.Side, Line: last.EndLine - 1, Height: height, Key: d.UIKey})
}

func diffCommentBubbleHeight(t *n.Theme, d *diffCommentDraft, present bool, width float32) float32 {
	if width <= 0 {
		width = 420
	}
	width = max(1, width-50)
	if d.MeasureText != d.Text || d.MeasureWidth != width || d.MeasuredHeight == 0 {
		d.MeasureText, d.MeasureWidth = d.Text, width
		d.MeasuredHeight = float32(max(1, len(n.ShapeText(d.Text, style.Of(style.Font(t.Font), style.FontSize(13), style.FontWeight(400)), width).Lines))) * 20
	}
	target := commentBubbleGeometry{}
	if present {
		target = commentBubbleGeometry{body: min(120, d.MeasuredHeight), shell: 52}
		if d.Open {
			target.body = max(40, target.body)
			target.footer = 32
			if d.Error != "" {
				target.footer += 24
				target.errorHeight = 24
			}
		}
	}
	now := time.Now()
	reduce := false
	if c := n.TryCurrent(); c != nil {
		now = c.Now()
		reduce = c.Preferences().ReduceMotion
	}
	m := &d.Bubble
	if !m.initialized {
		m.initialized = true
		m.from = target
		m.target = target
		m.shown = target
		m.animating = false
		return m.shown.body + m.shown.footer + m.shown.shell
	}
	if target != m.target {
		m.from = m.shown
		m.target = target
		m.startedAt = now
		m.animating = !reduce
		if reduce {
			m.shown = target
		}
	}
	if m.animating {
		elapsed := now.Sub(m.startedAt)
		const dur = 220 * time.Millisecond
		if elapsed >= dur {
			m.shown = target
			m.animating = false
		} else {
			raw := float32(max(0, elapsed)) / float32(dur)
			u := 1 - raw
			p := 1 - u*u*u
			mix := func(a, b float32) float32 { return a + (b-a)*p }
			m.shown = commentBubbleGeometry{
				body:        mix(m.from.body, target.body),
				footer:      mix(m.from.footer, target.footer),
				shell:       mix(m.from.shell, target.shell),
				errorHeight: mix(m.from.errorHeight, target.errorHeight),
			}
		}
	}
	return m.shown.body + m.shown.footer + m.shown.shell
}

func cancelDiffComment(d *diffCommentDraft) {
	d.Open = false
	d.Closing = true
	d.Error = ""
	d.Text = d.Original
	d.bump()
}

func (v *View) locateVisibleDiffComment(state *changesState, part editor.DiffTextFragment) {
	state.LocateFragment = &part
	state.Locating = true
	state.LocateSequence++
	state.bump()
}

func (v *View) diffCommentBubble(t *n.Theme, state *changesState, d *diffCommentDraft) {
	c := n.Current()
	// Direct editor callers (including initial layout) use the same geometry.
	if !d.Bubble.initialized {
		diffCommentBubbleHeight(t, d, true, state.CommentWidth)
	}
	geomTick := n.NewSignal(uint64(0))
	bubbleLoop := n.OnFrame(func(n.Frame) bool {
		present := d.Open || d.Editing.ID != ""
		if d.Closing && d.Editing.ID == "" {
			present = false
		}
		diffCommentBubbleHeight(c.Theme(), d, present, state.CommentWidth)
		geomTick.Set(geomTick.Peek() + 1)
		return d.Bubble.animating
	})
	if !d.Bubble.animating {
		bubbleLoop.Stop()
	}
	n.Watch(d.signal().Get, func(_, _ uint64) {
		present := d.Open || d.Editing.ID != ""
		if d.Closing && d.Editing.ID == "" {
			present = false
		}
		diffCommentBubbleHeight(c.Theme(), d, present, state.CommentWidth)
		geomTick.Set(geomTick.Peek() + 1)
		if d.Bubble.animating {
			bubbleLoop.Start()
		}
	})
	geom := func() commentBubbleGeometry {
		state.signal().Get()
		d.signal().Get()
		geomTick.Get()
		return d.Bubble.shown
	}
	textSig := d.textSignal()
	n.Column().Key("comment-shell:"+d.UIKey).Style(style.Width(style.Fill), style.Height(style.Fill), style.Overflow(style.Clip), style.Padding(6, 12)).Children(func() {
		panel := n.Column().Key("panel").Style(
			style.Width(style.Fill),
			style.Height(func() style.Length {
				g := geom()
				return style.Px(max(0, g.body+g.footer+40))
			}),
			style.NoShrink(true), style.Padding(6, 12), style.Radius(8),
			style.BorderWidth(1), style.BorderColor(style.Palette.Border),
			style.Background(style.Palette.Background), style.Overflow(style.Clip),
		).Label("代码评论编辑器")
		panel.Children(func() {
			parts := commentDraftParts(d)
			file := state.Path
			if d.Location == "" {
				d.Location = diffCommentLocation(file, parts, d.Versions)
			}
			location := d.Location
			name := path.Base(file)
			position := strings.TrimPrefix(location, name)
			side := "目标侧"
			for i, p := range parts {
				if i == 0 && p.Side == "base" {
					side = "基准侧"
				}
				if i > 0 && p.Side != parts[0].Side {
					side = "基准与目标"
				}
			}
			n.Row().Key("header").Style(style.Width(style.Fill), style.Height(22), style.NoShrink(true), style.Align(style.Center), style.Gap(4)).Children(func() {
				locator := n.ButtonBase().Key("reference").Style(
					style.MinWidth(0), style.Shrink(1), style.Height(22), style.Padding(2, 6), style.Radius(4),
					style.Background(style.Palette.Surface),
					textHoverStyle(style.Palette.TextMuted),
				).Label(location).Tooltip(file + position + " · " + side + " · " + diffEndpointShortDescription(state.Comparison.Base) + " → " + diffEndpointShortDescription(state.Comparison.Target))
				locator.Children(func() {
					n.Text(name).Style(style.FontSize(11), style.FixedLineHeight(18), style.MinWidth(0), style.Shrink(1), style.SingleLine(true), style.Ellipsis("…"))
					n.Text(position).Style(style.FontSize(11), style.FixedLineHeight(18), style.NoShrink(true))
				})
				locator.OnClick(func() {
					if len(d.Selection.Fragments) > 0 {
						v.locateVisibleDiffComment(state, d.Selection.Fragments[0])
					}
				})
				n.Spacer().Style(style.Grow(1))
				n.Row().Key("reading-actions").Style(
					style.Width(48), style.Height(22), style.Gap(4), style.MarginEnd(-commentReadingActionOutset),
					style.Opacity(func() float32 { return 1 - min(1, geom().footer/32) }),
				).Children(func() {
					iconButton(queueEditIcon, "编辑评论").Style(style.Width(22), style.Height(22)).Disabled(func() bool {
						d.signal().Get()
						return d.Open || d.Editing.ID == ""
					}).OnClick(func() {
						v.editDiffComment(state, app.DraftAttachment{Attachment: d.Editing}, domain.DiffCommentRecord{Content: domain.CodeCommentContent{Comment: d.Original}})
					})
					iconButton(closeIcon, "移除评论").Style(style.Width(22), style.Height(22)).Disabled(func() bool {
						d.signal().Get()
						return d.Open || d.Editing.ID == ""
					}).OnClick(func() {
						v.removeCommentReference(d.Editing.ID)
						v.bumpChanges(state)
					})
				})
			})
			n.Column().Key("body").Style(
				style.Width(style.Fill),
				style.Height(func() style.Length { return style.Px(geom().body + 4) }),
				style.NoShrink(true), style.Padding(4, 0, 0, 0), style.Overflow(style.Clip),
			).Children(func() {
				field := n.TextAreaBase(textSig).Placeholder("添加评论…").ReadOnly(func() bool {
					d.signal().Get()
					return !d.Open || d.Saving
				})
				field.OnChange(func() {
					d.Text = textSig.Peek()
					d.bump()
					state.bump()
				}).OnTextKey(func(k n.TextKey) bool {
					if !d.Open || d.Saving || field.Composing() {
						return false
					}
					if k.Key == n.KeyEscape {
						cancelDiffComment(d)
						v.bumpChanges(state)
						return true
					}
					if k.Key == n.KeyEnter && k.Mods == n.Cmd {
						v.saveDiffComment(state, d)
						return true
					}
					return false
				})
				field.Key("comment-text").Style(
					style.Width(style.Fill),
					style.Height(func() style.Length { return style.Px(max(20, geom().body)) }),
					style.Padding(0), style.FontSize(13), style.FixedLineHeight(20),
					style.CaretWidth(func() float32 {
						d.signal().Get()
						if !d.Open {
							return 0
						}
						return 1.5
					}),
				).FocusRing(false).Label("代码评论内容")
				if d.Focus {
					field.AutoFocus()
					d.Focus = false
				}
				n.Effect(func() {
					d.signal().Get()
					if d.Focus {
						d.Focus = false
						field.Focus()
					}
				})
			})
			n.Column().Key("footer").Style(
				style.Width(style.Fill),
				style.Height(func() style.Length { return style.Px(geom().footer) }),
				style.NoShrink(true), style.Overflow(style.Clip),
				style.Opacity(func() float32 { return min(1, geom().footer/32) }),
			).Children(func() {
				n.Column().Key("error").Style(
					style.Width(style.Fill),
					style.Height(func() style.Length { return style.Px(geom().errorHeight) }),
					style.NoShrink(true), style.Overflow(style.Clip),
				).Children(func() {
					n.Text(func() string {
						d.signal().Get()
						return d.Error
					}).Style(style.FontSize(11), style.FixedLineHeight(20), style.Height(24), style.TextColor(style.Palette.Danger))
				})
				n.Row().Style(style.Width(style.Fill), style.Height(32), style.Padding(4, 0, 0, 0), style.Gap(6), style.Align(style.Center), style.Justify(style.End)).Children(func() {
					ghost("取消").Style(style.Height(28)).Label("取消评论").Disabled(func() bool {
						d.signal().Get()
						return !d.Open || d.Saving
					}).OnClick(func() {
						cancelDiffComment(d)
						v.bumpChanges(state)
					})
					submitLabel := func() string {
						d.signal().Get()
						if d.Saving {
							return "保存中…"
						}
						if d.Editing.ID != "" {
							return "保存评论"
						}
						return "加入消息"
					}
					controlFeedback(n.Button(submitLabel).Style(style.Radius(5)), 5, true).Label("提交代码评论").Style(
						style.Height(28), style.Padding(0, 8), style.FontSize(12), style.FontWeight(500),
						style.Background(style.Palette.Text), style.BorderWidth(0), style.BorderColor(style.Transparent),
						style.TextColor(style.Palette.Background),
					).Disabled(func() bool {
						d.signal().Get()
						text := textSig.Get()
						return !d.Open || d.Saving || d.Retaining || strings.TrimSpace(text) == "" || v.Controller == nil
					}).OnClick(func() {
						v.saveDiffComment(state, d)
					})
				})
			})
		})
	})
}

func commentSourceLocation(text string, offset int) (int, int) {
	offset = max(0, min(offset, len(text)))
	prefix := text[:offset]
	start := strings.LastIndexByte(prefix, '\n') + 1
	return strings.Count(prefix, "\n") + 1, utf8.RuneCountInString(prefix[start:]) + 1
}

func diffCommentLocation(file string, parts []domain.CodeSelection, versions domain.FileVersions) string {
	var ranges []string
	for _, part := range parts {
		raw := versions.New
		if part.Side == "base" {
			raw = versions.Old
		}
		sl, sc := commentSourceLocation(raw, part.Start)
		el, ec := commentSourceLocation(raw, part.End)
		ranges = append(ranges, fmt.Sprintf("%d:%d–%d:%d", sl, sc, el, ec))
	}
	return path.Base(file) + ":" + strings.Join(ranges, ", ")
}

func compactDiffCommentTag(name string, font n.Font) string {
	attr := fontStyleAttr(font)
	width := func(s string) float32 {
		return n.ShapeText(s, attr, 0).Width
	}
	if width(name) <= 180 {
		return name
	}
	at := strings.IndexByte(name, ':')
	if at < 0 {
		return name
	}
	elide := func(text string, budget float32) string {
		if width(text) <= budget {
			return text
		}
		runes := []rune(text)
		lo, hi := 0, len(runes)
		for lo < hi {
			mid := (lo + hi + 1) / 2
			if width(string(runes[:mid])+"…") <= budget {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		return string(runes[:lo]) + "…"
	}
	position := elide(name[at:], 150)
	return elide(name[:at], 180-width(position)) + position
}

func diffCommentHighlights(parts []domain.CodeSelection, dark bool) []editor.DiffTextHighlight {
	color := style.RGBA(233, 180, 38, .25)
	if dark {
		color = style.RGBA(233, 180, 38, .28)
	}
	var out []editor.DiffTextHighlight
	for _, part := range parts {
		side := editor.DiffNew
		if part.Side == "base" {
			side = editor.DiffOld
		}
		out = append(out, editor.DiffTextHighlight{Side: side, Start: part.Start, End: part.End, Color: color})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Side != out[j].Side {
			return out[i].Side < out[j].Side
		}
		return out[i].Start < out[j].Start
	})
	merged := out[:0]
	for _, h := range out {
		if len(merged) > 0 {
			last := &merged[len(merged)-1]
			if h.Side == last.Side && h.Start <= last.End {
				last.End = max(last.End, h.End)
				continue
			}
		}
		merged = append(merged, h)
	}
	return merged
}
