package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"strings"
)

func (v *View) messageReferenceContent(item domain.Item) composerContent {
	content := composerContent{text: item.Text}
	positions := map[string]int{}
	for _, p := range item.ReferencePositions {
		if p.SkillID != "" {
			positions["skill:"+p.SkillID] = p.Position
		} else {
			positions["file:"+p.AttachmentID] = p.Position
		}
	}
	for _, file := range item.Attachments {
		if file.InlineReference() {
			content.files = append(content.files, app.DraftAttachment{Attachment: file, Ready: true, DeviceID: v.referenceDeviceID(), WorkspaceID: v.Model.WorkspaceID, InlinePosition: positions["file:"+file.ID]})
		}
	}
	for _, skill := range item.Skills {
		content.skills = append(content.skills, app.DraftSkill{Reference: skill, DeviceID: v.referenceDeviceID(), WorkspaceID: v.Model.WorkspaceID, HarnessID: v.Model.HarnessID(), InlinePosition: positions["skill:"+skill.ID]})
	}
	return content
}
func (v *View) messageCopyText(item domain.Item) string {
	if item.Kind == "command" {
		return item.Name
	}
	return referencePlainText(referenceDocumentText(v.messageReferenceContent(item)))
}

func (v *View) commandTagBody(item domain.Item, size, leading float32) {
	a := inlineTagAttachment(item.Name, inlineTagCompactIcon, 14)
	n.Column().Selectable().CopyData(func([]n.SelectedText) transfer.Data { return transfer.TextData(item.Name) }).Children(func() {
		n.RichText(func() {
			n.Box().Style(
				s.Width(a.Width),
				s.Height(a.Height),
				s.BaselineShift(-a.Descent),
			).Draw(func(p *n.Painter, r n.Rect) { a.Draw(p, r) })
		}).Style(s.FontSize(size), s.FixedLineHeight(leading)).Selectable().Label("操作：" + item.Name)
	})
}

func (v *View) messageReferenceBody(t *n.Theme, item domain.Item, size, leading float32) n.Element {
	text := v.referenceText(v.messageReferenceContent(item))
	var body n.Element
	type diffHover struct {
		ref app.DraftAttachment
		tag n.Element
		hov *n.Signal[bool]
	}
	var diffHovers []diffHover
	scope := n.Column().Selectable()
	scope.Children(func() {
		body = n.RichText(func() {
			for _, run := range text.Runs(0, text.Len()) {
				a := run.Attributes.Attachment
				if a == nil {
					v.userMessageLinks(run.Text)
					continue
				}
				att := a
				if att.Data == slashGoal {
					n.Box().Style(
						s.Width(att.Width),
						s.Height(att.Height),
						s.BaselineShift(-att.Descent),
					).Label("命令：/goal").Draw(func(p *n.Painter, r n.Rect) { att.Draw(p, r) })
					continue
				}
				ref := att.Data.(composerReference)
				label := "Skill：" + ref.name()
				if ref.file.Attachment.ID != "" {
					label = "预览引用：" + ref.name()
				}
				tip := att.Name
				if att.Tooltip != "" {
					tip = att.Tooltip
				}
				tag := n.Box().Style(
					s.Width(att.Width),
					s.Height(att.Height),
					s.BaselineShift(-att.Descent),
				).Label(label).Tooltip(tip).Draw(func(p *n.Painter, r n.Rect) { att.Draw(p, r) })
				if ref.file.Attachment.Kind == domain.DiffCommentResource {
					hov := n.NewSignal(false)
					tag.OnHover(func(in bool) { hov.Set(in) })
					diffHovers = append(diffHovers, diffHover{ref: ref.file, tag: tag, hov: hov})
				}
				if att.OnClick != nil {
					tag.Style(s.Cursor(s.CursorPointer)).Role(n.RoleButton)
					tag.OnClick(func() {
						att.OnClick(tag.Bounds())
					})
				}
			}
		}).Style(s.FontSize(size), s.FixedLineHeight(leading)).Label("用户消息正文")
		for _, dh := range diffHovers {
			dh := dh
			n.Show(dh.hov.Get, func() {
				v.diffCommentPopover(t, dh.ref, dh.tag.Bounds())
			})
		}
	})
	scope.CopyData(func(parts []n.SelectedText) transfer.Data {
		var out strings.Builder
		for i, part := range parts {
			if i > 0 {
				out.WriteByte('\n')
			}
			out.WriteString(referencePlainText(text.Slice(part.Start, part.End)))
		}
		return transfer.TextData(out.String())
	})
	// Find offsets refer to ordinary text; map them past the object runes.
	v.decoratePlainFind(body, item, nil, func(offset int, end bool) int {
		plain, raw := 0, 0
		for _, run := range text.Runs(0, text.Len()) {
			if a := run.Attributes.Attachment; a != nil {
				if a.Data == slashGoal {
					if offset >= plain+len(slashGoal) || end && offset > plain {
						raw++
					}
					plain += len(slashGoal)
					continue
				}
				if plain < offset || plain == offset && !end {
					raw++
				}
				continue
			}
			for range []rune(run.Text) {
				if plain < offset {
					raw++
				}
				plain++
			}
		}
		return raw
	})
	return scope
}
