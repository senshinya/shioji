package ui

import (
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
	"shioji/internal/app"
	"shioji/internal/domain"
)

// Reference positions belong to Shioji input presentation, never to a harness's
// wire input. The native document owns atomic selection and undo, including
// the typed reference metadata carried by each attachment.
type composerReference struct {
	file  app.DraftAttachment
	skill app.DraftSkill
}

func (r composerReference) position() int {
	if r.skill.Reference.ID != "" {
		return r.skill.InlinePosition
	}
	return r.file.InlinePosition
}
func (r composerReference) name() string {
	if r.skill.Reference.ID != "" {
		return r.skill.Reference.Name
	}
	return r.file.Attachment.Name
}

type composerContent struct {
	text   string
	files  []app.DraftAttachment
	skills []app.DraftSkill
}

func (v *View) composerContent(key string) composerContent {
	files := []app.DraftAttachment{}
	for _, file := range v.Model.Attachments[key] {
		if file.Attachment.Kind == domain.PathAttachmentResource && (!file.Ready || !v.ownsRemoteAttachment(file)) {
			continue
		}
		if file.Attachment.InlineReference() && !isSelectionQuoteAttachment(file.Attachment) {
			files = append(files, file)
		}
	}
	return composerContent{v.Model.Drafts[key], files, slices.Clone(v.Model.DraftSkills[key])}
}

func (v *View) composerAttachments(key string, b *composerDocument) []app.DraftAttachment {
	files := v.Model.Attachments[key]
	if b == nil || b.departed == "" || b.departedEdited {
		return files
	}
	in := v.Model.Pending[b.departed]
	return slices.DeleteFunc(slices.Clone(files), func(file app.DraftAttachment) bool {
		return slices.Contains(in.Attachments, file.Attachment)
	})
}
func (a composerContent) equal(b composerContent) bool {
	return a.text == b.text && slices.EqualFunc(a.files, b.files, func(a, b app.DraftAttachment) bool {
		a.Ready, b.Ready = false, false
		a.Error, b.Error = "", ""
		return a == b
	}) && slices.Equal(a.skills, b.skills)
}

type composerDocument struct {
	doc             *richtext.Document
	goalTag         richtext.Attributes
	last            composerContent
	version         uint64
	key, editToken  string
	departed        string
	departedEdited  bool
	departedToQueue bool
}
type composerInput struct {
	n.Element
	binding *composerDocument
}

func (i composerInput) TextAnchorCaret() (int, int) { return i.binding.doc.Selection() }
func (i composerInput) TextSelection() (int, int) {
	a, b := i.TextAnchorCaret()
	return min(a, b), max(a, b)
}
func (i composerInput) SetTextSelection(a, b int) { i.binding.doc.SetSelection(a, b) }
func (i composerInput) Composing() bool           { return i.binding.doc.Composing() }

type composerKey struct {
	Key     n.Key
	Mods    n.Modifiers
	binding *composerDocument
}

func (k composerKey) Text() string { return k.binding.doc.Text().String() }
func (k composerKey) Selection() (int, int) {
	a, b := k.binding.doc.Selection()
	return min(a, b), max(a, b)
}

func (v *View) composerDocument(key string) *composerDocument {
	if v.composerDocuments == nil {
		v.composerDocuments = map[string]*composerDocument{}
	}
	identity := key
	editToken := ""
	if edit := v.Model.ActiveQueueEdit(v.Model.SessionID); edit.ID != "" && key == v.Model.DraftKey() {
		editToken = edit.Token
		identity += ":edit:" + edit.Token
	}
	for id, b := range v.composerDocuments {
		if b.key == key && b.editToken != "" && id != identity {
			delete(v.composerDocuments, id)
		}
	}
	b := v.composerDocuments[identity]
	content := v.composerContent(key)
	if b == nil {
		b = &composerDocument{doc: richtext.NewDocument(richtext.NewText("")), goalTag: goalTagAttributes(), key: key, editToken: editToken}
		v.composerDocuments[identity] = b
	}
	restore := false
	if b.departed != "" {
		if _, pending := v.Model.Pending[b.departed]; !pending || b.departedToQueue && v.queueArrival(b.departed) == nil {
			restore = !b.departedEdited
			b.departed, b.departedEdited = "", false
			b.departedToQueue = false
		}
	}
	if b.version != 0 && !restore {
		v.insertUploadedReferences(b, content)
		content = v.composerContent(key)
	}
	if restore || b.version == 0 || !content.equal(b.last) {
		b.doc.SetText(v.referenceText(content))
		b.last, b.version = content, n.Untrack(b.doc.Version)
		if b.departed != "" {
			b.departedEdited = true
		}
	}
	if b.departed == "" && key == "session:"+v.Model.SessionID && v.Model.SessionID != "" && editToken == "" {
		for id, in := range v.Model.Pending {
			if in.SessionID != v.Model.SessionID || in.Continue || v.Model.SubmissionKeepsDraft(id) || content.text != in.Text || !slices.Equal(v.Model.DraftReferencePositions(key), in.ReferencePositions) {
				continue
			}
			queued := v.queueArrival(id) != nil
			if queued || slices.ContainsFunc(v.homeSendDetail(v.Model.Details[in.SessionID]).Items, func(item domain.Item) bool { return item.ID == "input:"+id }) {
				// The message already has a visible destination. Keep the
				// durable draft until delivery resolves.
				b.doc.SetText(richtext.NewText(""))
				b.version, b.departed, b.departedToQueue = n.Untrack(b.doc.Version), id, queued
				break
			}
		}
	}
	return b
}

// Publish only edits, so an external acceptance/scope change cannot be undone by
// an idle document. Ordinary pasted attachments retain their existing strip.
func (v *View) publishComposer(key string, b *composerDocument) {
	if n.Untrack(b.doc.Version) == b.version || !b.last.equal(v.composerContent(key)) {
		return
	}
	text := n.Untrack(b.doc.Text)
	var plain strings.Builder
	files := []app.DraftAttachment{}
	for _, file := range v.composerAttachments(key, b) {
		if !file.Attachment.InlineReference() || isSelectionQuoteAttachment(file.Attachment) || file.Attachment.Kind == domain.PathAttachmentResource && (!file.Ready || !v.ownsRemoteAttachment(file)) {
			files = append(files, file)
		}
	}
	skills := []app.DraftSkill{}
	commandRunes := 0
	for at, run := range text.Runs(0, text.Len()) {
		if attachment := run.Attributes.Attachment; attachment != nil {
			if attachment.Data == slashGoal {
				plain.WriteString(string(slashGoal))
				commandRunes += len(slashGoal) - 1
				continue
			}
			ref, ok := attachment.Data.(composerReference)
			if !ok {
				continue
			}
			if ref.skill.Reference.ID != "" {
				ref.skill.InlinePosition = at + commandRunes + 1
				if !slices.ContainsFunc(skills, func(s app.DraftSkill) bool {
					return s.Reference == ref.skill.Reference && s.DeviceID == ref.skill.DeviceID && s.WorkspaceID == ref.skill.WorkspaceID && s.HarnessID == ref.skill.HarnessID
				}) {
					skills = append(skills, ref.skill)
				}
			} else {
				for _, current := range v.Model.Attachments[key] {
					if current.Attachment == ref.file.Attachment && current.DeviceID == ref.file.DeviceID && current.WorkspaceID == ref.file.WorkspaceID {
						ref.file = current
						break
					}
				}
				ref.file.InlinePosition = at + commandRunes + 1
				if !slices.ContainsFunc(files, func(a app.DraftAttachment) bool { return a.Attachment == ref.file.Attachment }) {
					files = append(files, ref.file)
				}
			}
		} else {
			plain.WriteString(strings.ReplaceAll(run.Text, string(richtext.ObjectReplacement), ""))
		}
	}
	v.Model.Drafts[key] = plain.String()
	v.Model.Attachments[key] = files
	v.Model.DraftSkills[key] = skills
	content := v.composerContent(key)
	// Undoing a purely visual conversion must be allowed to restore the
	// previous representation without immediately making another undo step.
	if !b.last.equal(content) {
		formatTypedGoal(b)
	}
	b.last, b.version = content, n.Untrack(b.doc.Version)
	b.departedEdited = b.departed != ""
}

func formatTypedGoal(b *composerDocument) {
	if b.goalTag.Attachment == nil || b.doc.Composing() {
		return
	}
	text := n.Untrack(b.doc.Text)
	for at, run := range text.Runs(0, text.Len()) {
		if a := run.Attributes.Attachment; a != nil && a.Data == slashGoal {
			runes := []rune(text.String())
			if strings.TrimSpace(string(runes[:at])) != "" || at+1 < len(runes) && !unicode.IsSpace(runes[at+1]) {
				b.doc.Edit(func(e *richtext.Edit) {
					e.ReplaceString(at, at+1, string(slashGoal), richtext.Attributes{})
				})
			}
			return
		}
	}
	if start, end, ok := goalTagRange(text.String()); ok {
		b.doc.Edit(func(e *richtext.Edit) {
			e.ReplaceString(start, end, string(richtext.ObjectReplacement), b.goalTag)
		})
	}
}

// Transfer completion joins the mounted native document as one undo step.
func (v *View) insertUploadedReferences(b *composerDocument, content composerContent) {
	base := content
	base.files = slices.Clone(content.files)
	var added []app.DraftAttachment
	base.files = slices.DeleteFunc(base.files, func(file app.DraftAttachment) bool {
		fresh := ((file.Attachment.Kind == domain.PathAttachmentResource && file.Ready) || (file.Attachment.Kind == domain.QuotedExcerptResource && !isSelectionQuoteAttachment(file.Attachment))) &&
			file.InlinePosition == 0 &&
			!slices.ContainsFunc(b.last.files, func(old app.DraftAttachment) bool { return old.Attachment.ID == file.Attachment.ID })
		if fresh {
			added = append(added, file)
		}
		return fresh
	})
	if len(added) == 0 || !base.equal(b.last) || n.Untrack(b.doc.Version) != b.version {
		return
	}
	end := n.Untrack(b.doc.Text).Len()
	text := n.Untrack(b.doc.Text).String()
	space := end > 0 && !unicode.IsSpace([]rune(text)[end-1])
	b.last = content
	b.doc.Edit(func(e *richtext.Edit) {
		for _, file := range added {
			if space {
				e.ReplaceString(end, end, " ", richtext.Attributes{})
				end++
			}
			e.ReplaceString(end, end, string(richtext.ObjectReplacement), richtext.Attributes{Attachment: v.referenceAttachment(composerReference{file: file})})
			end++
			space = true
		}
	})
	v.publishComposer(b.key, b)
}

func (v *View) insertReference(b *composerDocument, state *fileMention, ref composerReference) bool {
	text := b.doc.Text().String()
	current, original := []rune(text), []rune(state.text)
	if state.end > len(current) || state.end > len(original) || string(current[state.start:state.end]) != string(original[state.start:state.end]) {
		return false
	}
	anchor, caret := b.doc.Selection()
	addSpace := state.end == len(current) || current[state.end] != ' '
	inserted := 1
	if addSpace {
		inserted++
	}
	adjust := func(p int) int {
		if p <= state.start {
			return p
		}
		if p <= state.end {
			return state.start + 2
		}
		return p - (state.end - state.start) + inserted
	}
	b.doc.Edit(func(e *richtext.Edit) {
		e.ReplaceString(state.start, state.end, string(richtext.ObjectReplacement), richtext.Attributes{Attachment: v.referenceAttachment(ref)})
		if addSpace {
			e.ReplaceString(state.start+1, state.start+1, " ", richtext.Attributes{})
		}
		e.Select(adjust(anchor), adjust(caret))
	})

	v.publishComposer(b.key, b)
	v.bump(v.signals().composerRev, v.signals().mentionRev)
	return true
}

func (v *View) referenceAttachment(ref composerReference) *richtext.Attachment {
	c := n.Current()
	const iconSize = float32(14)
	entry := []time.Time{}
	if born, ok := v.commentTagEntries[ref.file.Attachment.ID]; ok {
		entry = append(entry, born)
	}
	display := ref.name()
	if ref.file.Attachment.Kind == domain.DiffCommentResource {
		display = compactDiffCommentTag(display, n.Font{Family: c.Theme().Font, Size: 12, Weight: 400})
	}
	a := inlineTagAttachmentDisplay(ref.name(), display, fileOrSkillIcon(ref), iconSize, entry...)
	a.Data = ref
	if ref.file.Attachment.Kind == domain.DiffCommentResource {
		draw := a.Draw
		a.Draw = func(p *n.Painter, r n.Rect) {
			draw(p, r)
			if v.nextCommentTagBounds == nil {
				v.nextCommentTagBounds = map[*richtext.Attachment]n.Rect{}
			}
			v.nextCommentTagBounds[a] = r
		}
		a.OnClick = func(n.Rect) { v.locateDiffComment(ref.file) }
		return a
	}
	if ref.file.Attachment.Kind == domain.QuotedExcerptResource && strings.HasPrefix(ref.file.Attachment.SourcePath, "item:") {
		itemID := strings.TrimPrefix(ref.file.Attachment.SourcePath, "item:")
		a.Tooltip = "点击回到引用来源消息"
		a.OnClick = func(n.Rect) { v.locateQuotedItem(itemID, ref.file) }
		return a
	}
	surface := codeSurface(c.Theme())
	if ref.file.Attachment.ID != "" {
		a.Tooltip = ref.file.Attachment.SourcePath
		if ref.file.Attachment.Kind == domain.PathAttachmentResource {
			a.Tooltip = "已上传至 " + v.remoteDeviceName(ref.file.DeviceID) + " · " + ref.file.Attachment.Name
		}
		a.OnClick = func(r n.Rect) {
			if ref.file.Ready && ref.file.DeviceID == v.referenceDeviceID() && ref.file.WorkspaceID == v.Model.WorkspaceID {
				paint := a.Draw
				v.openAttachment(ref.file.Attachment, ref.file.WorkspaceID, r, attachmentPreviewOrigin{Surface: surface, Radius: 5, Content: func() { n.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Draw(paint) }})
			}
		}
	}
	return a
}

func inlineTagAttachment(name string, icon *n.SVG, iconSize float32, entry ...time.Time) *richtext.Attachment {
	return inlineTagAttachmentDisplay(name, name, icon, iconSize, entry...)
}
func inlineTagAttachmentDisplay(name, display string, icon *n.SVG, iconSize float32, entry ...time.Time) *richtext.Attachment {
	c := n.Current()
	fontFamily := n.Untrack(c.Theme).Font
	font := n.Font{Family: fontFamily, Size: 12, Weight: 400}
	layout := n.ShapeText(display, fontStyleAttr(font), 0)
	width := min(layout.Width, 180)
	height := float32(20)
	// Reserve the same cap-to-descender body for every Latin name. Centering
	// each word's ink would move its baseline whenever a g/p/y appears.
	reference := "Hg"
	for _, r := range name {
		if unicode.Is(unicode.Han, r) {
			reference = "国"
			break
		}
	}
	body := font.InkBounds(reference)
	var ascent float32
	if len(layout.Lines) > 0 {
		ascent = layout.Lines[0].Ascent
	}
	textTop := height/2 - (body.Y + body.H/2) - ascent
	outer := inlineFontMetrics(name, n.Font{Family: fontFamily, Size: 14, Weight: 400})
	a := &richtext.Attachment{Name: name, Width: width + 33, Height: height, Descent: height/2 - outer.center}

	animate := len(entry) > 0 && !n.Untrack(c.Preferences).ReduceMotion
	a.Draw = func(p *n.Painter, r n.Rect) {
		progress := float32(1)
		if animate {
			progress = n.EaseOut(min(1, max(0, float32(p.Now().Sub(entry[0]))/float32(180*time.Millisecond))))
			if progress < 1 {
				p.AnimationFrame()
			}
		}
		t := p.Theme()
		p.Fill(r, codeSurface(t).Alpha(progress), 5)
		p.Border(r, t.Border.Alpha(progress), 1, 5)

		p.Icon(icon, n.Rect{X: r.X + 6 + (14-iconSize)/2, Y: r.Y + (r.H-iconSize)/2, W: iconSize, H: iconSize}, t.TextMuted.Alpha(progress))
		p.Clip(n.Rect{X: r.X + 25, Y: r.Y, W: max(0, r.W-30), H: r.H}, 0, func() { p.Text(layout, r.X+25, r.Y+textTop, t.Text.Alpha(progress)) })
	}
	return a
}
func fileOrSkillIcon(ref composerReference) *n.SVG {
	switch ref.file.Attachment.Kind {
	case domain.DiffCommentResource:
		return inlineTagDiffCommentIcon
	case domain.QuotedExcerptResource:
		return inlineTagQuoteIcon
	case domain.SessionReferenceResource:
		return inlineTagSessionIcon
	}
	if ref.skill.Reference.ID != "" {
		return inlineTagSkillIcon
	}
	return inlineTagFileIcon
}

// The same attributed content feeds both editable drafts and selectable sent
// messages. One object rune retains each reference's original text position.
func referenceDocumentText(content composerContent) richtext.Text {
	text := richtext.NewText(content.text)
	var refs []composerReference
	for _, file := range content.files {
		if file.Attachment.InlineReference() && !isSelectionQuoteAttachment(file.Attachment) {
			refs = append(refs, composerReference{file: file})
		}
	}
	for _, skill := range content.skills {
		refs = append(refs, composerReference{skill: skill})
	}
	sort.SliceStable(refs, func(i, j int) bool { return refs[i].position() < refs[j].position() })
	for _, ref := range refs {
		at := ref.position() - 1
		if at < 0 {
			at = text.Len()
		}
		at = min(at, text.Len())
		text = text.ReplaceString(at, at, string(richtext.ObjectReplacement), richtext.Attributes{Attachment: &richtext.Attachment{Name: ref.name(), Data: ref}})
	}
	return text
}
func (v *View) referenceText(content composerContent) richtext.Text {
	text := referenceDocumentText(content)
	out := richtext.NewText("")
	for _, run := range text.Runs(0, text.Len()) {
		attrs := run.Attributes
		if a := attrs.Attachment; a != nil {
			attrs.Attachment = v.referenceAttachment(a.Data.(composerReference))
		}
		out = out.Append(run.Text, attrs)
	}
	if start, end, ok := goalTagRange(out.String()); ok {
		out = out.ReplaceString(start, end, string(richtext.ObjectReplacement), goalTagAttributes())
	}
	return out
}
func referencePlainText(text richtext.Text) string {
	var out strings.Builder
	for _, run := range text.Runs(0, text.Len()) {
		if a := run.Attributes.Attachment; a != nil {
			out.WriteString(a.Name)
		} else {
			out.WriteString(run.Text)
		}
	}
	return out.String()
}
