//go:build ios || android

package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/protocol"
)

type mobileDraftEditorSlot struct {
	model *app.Model
	key   string
}

var mobileDraftEditors = map[mobileDraftEditorSlot]*mobileDraftEditor{}

type mobileReferenceItem struct {
	key     string
	index   int
	command string
	choice  mobileReferenceChoice
}

type mobileDraftEditor struct {
	mobileclient.DraftDocument
	model               *app.Model
	target              mobileDraftTarget
	focused             bool
	focusRequested      bool
	keyboardVisible     bool
	trackingKeyboard    bool
	keyboardTransition  mobileclient.ComposerKeyboardTransition
	sendScroll          mobileSendScroll
	queueMotion         mobileQueueMotion
	inputBounds         ui.Rect
	query               mobileclient.ReferenceQuery
	dismissed           mobileclient.ReferenceQuery
	queryAt             time.Time
	queryTimerCancel    func()
	search              *mobileRequest
	insertion           *mobileRequest
	choices             []mobileReferenceChoice
	skillCatalog        []domain.Skill
	active              int
	referenceList       *ui.ListElement[mobileReferenceItem, string]
	referenceListHeight float32
	connection          string
	chipColors          colors
	openComment         func(mobileclient.DraftReference)
	openFile            func(mobileclient.DraftReference)
	attachmentMenuOpen  bool
	preparingAttachment bool
	attachmentError     string
	rememberPathUpload  bool
}

type mobileReferenceChoice struct {
	file          domain.WorkspaceFile
	skill         domain.Skill
	session       domain.Session
	workspaceName string
}

func (r mobileReferenceChoice) display() (name, role string, symbol *ui.SVG) {
	if r.skill.ID != "" {
		return r.skill.Name, "引用 Skill ", terminalSymbol
	}
	if r.session.ID != "" {
		title := strings.TrimSpace(r.session.Title)
		if title == "" {
			title = "未命名会话"
		}
		return title, "引用会话 ", conversationsSymbol
	}
	return filepath.Base(r.file.Path), "引用文件 ", filesSymbol
}

func (r mobileReferenceChoice) detail() string {
	if r.skill.ID != "" {
		return r.skill.Description
	}
	if r.session.ID != "" {
		if r.workspaceName != "" {
			return "会话 · " + r.workspaceName
		}
		return "同设备会话"
	}
	return filepath.ToSlash(filepath.Join(filepath.Base(r.file.Root), filepath.Dir(r.file.Path)))
}

func (a *mobileApp) draftEditorSlot(target mobileDraftTarget) *mobileDraftEditor {
	bindingKey := "draft-editor:" + target.device + ":" + target.key
	if target.queueEdit != "" {
		bindingKey += ":queue"
	}
	if target.history {
		bindingKey += ":history"
	}
	slotKey := mobileDraftEditorSlot{model: a.model, key: bindingKey}
	b := mobileDraftEditors[slotKey]
	if b == nil || b.model != a.model ||
		b.target.device != target.device || b.target.key != target.key ||
		b.target.queueEdit != target.queueEdit || b.target.history != target.history {
		b = &mobileDraftEditor{model: a.model, target: target}
		mobileDraftEditors[slotKey] = b
	} else if b.target != target {
		b.target = target
		b.cancelQueryTimer()
		b.search = nil
		b.choices = nil
	}
	return b
}

func (a *mobileApp) bindDraftEditor(target mobileDraftTarget) *mobileDraftEditor {
	c := ui.Current()
	b := a.draftEditorSlot(target)
	b.chipColors = ui.Untrack(palette)
	b.chipColors.canvas = b.chipColors.inset
	scale := float32(1)
	if c != nil {
		scale = ui.Untrack(func() float32 { return c.Preferences().TextScale })
	}
	b.GoalChip = func() *richtext.Attachment { return b.draftChip(scale, mobileclient.GoalCommandText, goalSymbol) }
	chip := b.chipMaker()
	b.Sync(a.model, target.key, chip)
	if b.AdoptPathUploads(a.model, target.key, target.device, target.workspace, chip) {
		a.save()
	}
	return b
}

func (b *mobileDraftEditor) cancelQueryTimer() {
	if b.queryTimerCancel != nil {
		b.queryTimerCancel()
		b.queryTimerCancel = nil
	}
}

func (b *mobileDraftEditor) scrollReferenceIntoView(index int, align style.Alignment) {
	if b.referenceList != nil {
		b.referenceList.ScrollTo(index, align)
	}
}

func (b *mobileDraftEditor) chipMaker() func(mobileclient.DraftReference) *richtext.Attachment {
	c := ui.TryCurrent()
	scale := float32(1)
	if c != nil {
		scale = ui.Untrack(func() float32 { return c.Preferences().TextScale })
	}
	return func(ref mobileclient.DraftReference) *richtext.Attachment {
		name, symbol := ref.File.Attachment.Name, filesSymbol
		if ref.Skill.Reference.ID != "" {
			name, symbol = ref.Skill.Reference.Name, terminalSymbol
		} else if ref.File.Attachment.Kind == domain.DiffCommentResource || ref.File.Attachment.Kind == domain.SessionReferenceResource {
			symbol = conversationsSymbol
		} else if ref.File.Attachment.Kind == domain.QuotedExcerptResource {
			symbol = quoteSymbol
		}
		chip := b.draftChip(scale, name, symbol)
		if ref.File.Attachment.Kind == domain.DiffCommentResource {
			chip.OnClick = func(ui.Rect) {
				if b.openComment != nil {
					b.openComment(ref)
				}
			}
		} else if ref.File.Attachment.Kind == domain.PathAttachmentResource {
			chip.OnClick = func(ui.Rect) {
				if b.openFile != nil {
					b.openFile(ref)
				}
			}
		}
		chip.Data = ref
		return chip
	}
}

func (b *mobileDraftEditor) draftChip(scale float32, name string, symbol *ui.SVG) *richtext.Attachment {
	font := ui.Font{Size: bodyTextSize * scale}
	tagFont := ui.Font{Size: (controlTextSize - 1) * scale}
	chip := sentReferenceChip(name, font, tagFont, symbol)
	return &richtext.Attachment{
		Name: name, Width: chip.width, Height: chip.height, Descent: chip.descent,
		Draw: func(p *ui.Painter, rect ui.Rect) {
			cp := palette()
			cp.canvas = cp.inset
			chip.draw(p, rect, cp)
		},
	}
}

func (b *mobileDraftEditor) current(a *mobileApp, parent *mygo.Window) bool {
	if a.model != b.model || !a.pageCurrent(parent) {
		return false
	}
	current := a.draftTarget()
	if b.target.session != current.session && parent == a.detail {
		current = a.parallelDraftTarget()
	}
	if b.target.history {
		if edit := a.model.HistoryEdits[current.session]; edit.ItemID == "" || edit.OperationID != "" {
			return false
		}
		current.key, current.history = a.model.SessionHistoryDraftKey(current.session), true
	}
	return current == b.target
}

func (b *mobileDraftEditor) promptSuggestion(a *mobileApp) string {
	m, sid, key := b.model, b.target.session, b.target.key
	text := m.PromptSuggestions[sid]
	if text == "" || m != a.model || m.Preferences.DisablePromptSuggestions || b.Doc.Text().Len() != 0 ||
		m.Drafts[key] != "" || len(m.Attachments[key]) != 0 || len(m.DraftSkills[key]) != 0 ||
		m.ActiveQueueEdit(sid).ID != "" || m.HistoryEdits[sid].ItemID != "" || a.activeHistoryVisual(sid) != nil ||
		m.HasPendingInputForSession(sid) || a.sessionByID(sid).Status.Active() {
		return ""
	}
	return text
}

func (b *mobileDraftEditor) messageEditor(a *mobileApp, parent *mygo.Window, opts richtext.EditorOptions) ui.Element {
	if opts.ReadOnly || b.target.session == "" || b.target.history || b.target.queueEdit != "" {
		return richtext.EditorBase(b.Doc, opts)
	}
	sig := a.signals()
	composing := ui.NewSignal(false).OwnedWrite()
	opts.OnCompositionChange = composing.Set
	suggestion := ui.NewMemo(func() string {
		sig.composerRev.Get()
		sig.detailRev.Get()
		sig.queueRev.Get()
		a.transcriptRev(b.target.session).Get()
		if composing.Get() {
			return ""
		}
		return b.promptSuggestion(a)
	})
	placeholder, onChange := opts.Placeholder, opts.OnChange
	opts.PlaceholderMaxLines = 1
	opts.PlaceholderFunc = func() string {
		if text := suggestion.Peek(); text != "" {
			return text
		}
		return placeholder
	}
	accept := func(text string) bool {
		if text == "" || !b.current(a, parent) || b.pending() || b.promptSuggestion(a) != text {
			return false
		}
		b.Doc.InsertText(text)
		delete(b.model.PromptSuggestions, b.target.session)
		onChange()
		return true
	}
	// Both mobile hosts commit hardware space after keydown, just like
	// software keyboards. Consume only that commit, never the key twice.
	opts.OnType = func(text string) bool {
		return text == " " && ui.Current().Modifiers() == 0 && accept(suggestion.Peek())
	}
	e := richtext.EditorBase(b.Doc, opts)
	ui.Watch(suggestion.Get, func(_, _ string) { b.Doc.RepaintPlaceholder() })
	hintWidth := max(mobileTapSize(), 2*ui.Untrack(mobileScaledSize(captionTextSize))+16)
	e.Style(style.PaddingEnd(func() float32 {
		if suggestion.Get() != "" {
			return hintWidth + 4
		}
		return 0
	}))
	ui.DynamicOn(suggestion.Get, func(text string) {
		if text == "" {
			return
		}
		mobileButton("填入建议："+text, func() {
			if accept(text) {
				e.Focus(ui.FocusOptions{PreventScroll: true})
			}
		}).Key("accept-prompt-suggestion").KeepFocus().Style(
			style.Position(style.Absolute), style.Right(4),
			style.Top(mobileclient.ComposerEditorPadding+(composerLineHeight()-mobileTapSize())/2),
			style.Width(hintWidth), style.Align(style.Center), style.Justify(style.Center),
		).Children(func() {
			oneLine("空格", captionTextSize, mobilePalette.secondary).Style(
				style.Padding(1, 6), style.Background(mobilePalette.inset),
				style.BorderWidth(1), style.BorderColor(mobilePalette.line), style.Radius(4),
			).PassThrough(true)
		})
	})
	return e
}

func (b *mobileDraftEditor) field(a *mobileApp, parent *mygo.Window, title, placeholder string, disabled bool, maxLines int, send func(steer bool)) ui.Element {
	c := ui.TryCurrent()
	b.openFile = func(ref mobileclient.DraftReference) {
		if !a.preview && b.current(a, parent) && draftAttachmentOwner(ref.File, b.target) {
			a.previewDraftAttachment(parent, b, ref.File)
		}
	}
	b.openComment = func(ref mobileclient.DraftReference) {
		if disabled || !b.current(a, parent) || b.pending() || ref.File.DeviceID != b.target.device ||
			ref.File.WorkspaceID != b.target.workspace {
			return
		}
		if b.Publish(a.model, b.target.key) {
			a.save()
		}
		if b.Contains(ref) {
			a.openSavedDiffComment(parent, a.sessionByID(b.target.session), ref.File.Attachment, b)
		}
	}
	if b.current(a, parent) && b.Publish(a.model, b.target.key) {
		a.model.Error = ""
		a.save()
	}
	chip := b.chipMaker()
	fontFamily := ui.Untrack(func() string {
		if c == nil {
			return ""
		}
		return c.Theme().Font
	})
	scale := ui.Untrack(func() float32 {
		if c == nil {
			return 1
		}
		return c.Preferences().TextScale
	})
	size := bodyTextSize * scale
	lineH := ui.Untrack(composerLineHeight)
	opts := richtext.EditorOptions{
		PlainText:           true,
		NoMarkdown:          true,
		ReadOnly:            disabled,
		MaxLines:            maxLines,
		ExactLineHeight:     true,
		CaretScrollDuration: 140 * time.Millisecond,
		Label:               title,
		Placeholder:         placeholder,
		Font:                fontFamily,
		FontSize:            size,
		LineHeight:          lineH / max(1, size),
		Theme:               &richtext.Theme{Text: mobilePalette.ink, Muted: mobilePalette.secondary},
		OnChange: func() {
			if b.current(a, parent) && b.Publish(a.model, b.target.key) {
				a.model.Error = ""
				a.save()
			}
			b.trackQuery(a, parent, disabled)
			a.bump(a.signals().composerRev, a.signals().mentionRev)
		},
		OnPaste: func(text string) bool {
			if b.target.history || disabled || b.pending() || !b.current(a, parent) {
				return false
			}
			if text != "" {
				if !domain.IsLargeClipboardText(text) {
					return false
				}
				payload := []byte(text)
				a.stageLocalAttachment(parent, b.target, b, func() (string, []byte, error) {
					return "粘贴文本.txt", payload, nil
				})
				return true
			}
			data := mygo.Clipboard.ReadImage()
			if len(data) == 0 {
				return false
			}
			a.stageLocalAttachment(parent, b.target, b, func() (string, []byte, error) {
				return "粘贴图片.png", data, nil
			})
			return true
		},
		OnKey: func(key ui.Key, mods ui.Modifiers) bool {
			if !b.current(a, parent) || b.Doc.Composing() {
				return false
			}
			if !disabled && b.referenceKey(a, parent, key, mods, chip) {
				return true
			}
			if key != ui.KeyEnter || send == nil || disabled {
				return false
			}
			switch action := b.model.Preferences.MobileShortcutAction(mobileComposerBinding(mods)); action {
			case "newline":
				if mods == 0 || mods == ui.Shift {
					return false
				}
				b.Doc.InsertText("\n")
				if b.Publish(a.model, b.target.key) {
					a.save()
				}
				b.trackQuery(a, parent, disabled)
				a.bump(a.signals().composerRev, a.signals().mentionRev)
			case "send", "steer":
				if mods == 0 {
					if query := b.referenceQuery(); query.Marker != 0 && query != b.dismissed &&
						(len(b.slashCommands(query)) > 0 || b.search != nil && !b.search.busy && len(b.choices) > 0) {
						return true
					}
				}
				if !b.pending() {
					if b.Publish(a.model, b.target.key) {
						a.save()
					}
					send(action == "steer")
				}
			}
			return true
		},
	}
	e := b.messageEditor(a, parent, opts).Key("native-draft").Style(style.Width(style.Fill))
	if maxLines == 0 {
		e.Style(style.Height(style.Fill))
	}
	e.DrawOver(func(_ *ui.Painter, r ui.Rect) { b.inputBounds = r })
	e.OnFocus(func(focused bool) {
		if b.focused == focused {
			return
		}
		b.focused = focused
		previous := b.query
		b.trackQuery(a, parent, disabled)
		sig := a.signals()
		if previous != b.query {
			a.bump(sig.keyboardRev, sig.mentionRev)
		} else {
			a.bump(sig.keyboardRev)
		}
	})
	if b.focusRequested && !disabled {
		e.Focus(ui.FocusOptions{PreventScroll: true})
		b.focusRequested = false
	}
	b.trackQuery(a, parent, disabled)
	return e
}

func (b *mobileDraftEditor) pending() bool {
	return b.preparingAttachment || b.Doc.Composing() || b.insertion != nil && b.insertion.busy
}

func (a *mobileApp) draftSaveRecovery(parent *mygo.Window, editor *mobileDraftEditor) {
	composing := editor.Doc.Composing()
	mobileInlinePanel().Style(style.Padding(0, panelInset, 0, panelInset), style.NoShrink(true)).Children(func() {
		ui.Row().Style(style.MinHeight(mobileTapSize()), style.Align(style.Center), style.Wrap(true)).Children(func() {
			label("草稿尚未保存", captionTextSize, mobilePalette.warning).Style(style.Grow(1)).Role(ui.RoleStatus)
			action("重试保存", func() {
				if editor.current(a, parent) && !editor.Doc.Composing() {
					editor.Publish(a.model, editor.target.key)
					a.save()
				}
			}).Key("retry-draft-save").Style(style.Padding(0, 6, 0, 6)).KeepFocus().Disabled(composing)
			action("复制草稿", func() {
				if !editor.current(a, parent) || editor.Doc.Composing() {
					return
				}
				text := editor.Doc.Text()
				var clipboard strings.Builder
				for _, run := range text.Runs(0, text.Len()) {
					if tag := run.Attributes.Attachment; tag != nil {
						clipboard.WriteString(tag.Name)
					} else {
						clipboard.WriteString(run.Text)
					}
				}
				copyTextWithFeedback("copy-draft", clipboard.String(), "已复制草稿")
			}).Key("copy-draft").Style(style.Padding(0, 6, 0, 6)).KeepFocus().Disabled(composing || editor.Doc.Text().Len() == 0)
		})
	})
}

func (b *mobileDraftEditor) openReferences(a *mobileApp, parent *mygo.Window, chip func(mobileclient.DraftReference) *richtext.Attachment) {
	if !b.current(a, parent) || b.pending() {
		return
	}
	start, end := b.Doc.Selection()
	if !b.focused || a.model.WorkerMinor < 12 {
		start, end = b.Doc.Text().Len(), b.Doc.Text().Len()
	}
	version, connection := b.Doc.Version(), a.model.ConnectionEpoch
	a.openReferences(parent, b.target, b.readiness().Capabilities.Skills, func(ref mobileclient.DraftReference) error {
		if !b.current(a, parent) || version != b.Doc.Version() || connection != a.model.ConnectionEpoch || b.Doc.Composing() {
			return fmt.Errorf("草稿或设备已改变，请重新选择")
		}
		if b.Contains(ref) {
			return fmt.Errorf("已添加此引用")
		}
		b.Insert(min(start, end), max(start, end), chip(ref))
		if b.Publish(a.model, b.target.key) {
			a.save()
		}
		a.bump(a.signals().composerRev, a.signals().mentionRev)
		return nil
	})
}

func (b *mobileDraftEditor) trackQuery(a *mobileApp, parent *mygo.Window, disabled bool) {
	c := ui.TryCurrent()
	now := time.Now()
	if c != nil {
		now = c.Now()
	}
	var query mobileclient.ReferenceQuery
	m := a.model
	if b.focused && !disabled && b.current(a, parent) && !b.Doc.Composing() {
		query = b.referenceQuery()
	}
	if query != b.query || b.connection != m.ConnectionEpoch {
		b.cancelQueryTimer()
		refilter := query.Marker == '/' && b.query.Marker == '/' && query.Start == b.query.Start &&
			b.query != b.dismissed && b.connection == m.ConnectionEpoch && b.search != nil && b.search.err == ""
		b.insertion = nil
		if query.Marker == 0 || query.Marker != b.query.Marker || b.connection != m.ConnectionEpoch {
			b.choices = nil
		}
		if query != b.dismissed {
			b.dismissed = mobileclient.ReferenceQuery{}
		}
		b.query, b.connection, b.active = query, m.ConnectionEpoch, 0
		b.scrollReferenceIntoView(0, style.Start)
		if refilter {
			b.filterReferenceSkills()
		} else {
			b.search, b.skillCatalog = nil, nil
		}
		b.queryAt = now.Add(120 * time.Millisecond)
	}
	if b.query.Marker == 0 || b.query == b.dismissed || b.search != nil {
		return
	}
	if delay := b.queryAt.Sub(now); delay > 0 && c != nil {
		if b.queryTimerCancel == nil {
			b.queryTimerCancel = c.After(delay, func() {
				b.queryTimerCancel = nil
				if b.query.Marker == 0 || b.query == b.dismissed || b.search != nil {
					return
				}
				b.loadReferences(a, parent)
				a.bump(a.signals().mentionRev)
			})
		}
		return
	}
	b.loadReferences(a, parent)
}

func (b *mobileDraftEditor) referenceQuery() mobileclient.ReferenceQuery {
	anchor, caret := b.Doc.Selection()
	if anchor != caret {
		return mobileclient.ReferenceQuery{}
	}
	query, found := mobileclient.ReadReferenceQuery(b.Doc.Text().String(), caret, true)
	if !found {
		return mobileclient.ReferenceQuery{}
	}
	m := b.model
	canSearch := m.Connected && m.WorkerMinor >= 12 && b.target.workspace != "" &&
		(query.Marker == '@' || b.readiness().Capabilities.Skills)
	if !canSearch && len(b.slashCommands(query)) == 0 {
		return mobileclient.ReferenceQuery{}
	}
	return query
}

func (b *mobileDraftEditor) loadReferences(a *mobileApp, parent *mygo.Window) {
	req := &mobileRequest{}
	b.search = req
	if b.query.Marker == '/' && (!a.model.Connected || a.model.WorkerMinor < 12 ||
		b.target.workspace == "" || !b.readiness().Capabilities.Skills) {
		b.choices = nil
		return
	}
	needle := strings.ToLower(b.query.Needle)
	current := func() bool {
		return b.search == req && b.query != b.dismissed && b.current(a, parent) && b.connection == a.model.ConnectionEpoch
	}
	apply := func(results []mobileReferenceChoice) {
		if current() {
			b.choices = results
			count := len(results) + len(b.slashCommands(b.query))
			b.active = min(b.active, max(0, count-1))
			b.scrollReferenceIntoView(b.active, 0)
			a.bump(a.signals().mentionRev)
		}
	}
	files := func(catalog domain.FileSearchResult) error {
		sessions := a.matchingDeviceSessions(b.target.session, needle)
		choices := make([]mobileReferenceChoice, 0, len(sessions)+len(catalog.Files))
		choices = append(choices, sessions...)
		for _, file := range catalog.Files {
			choices = append(choices, mobileReferenceChoice{file: file})
		}
		apply(choices)
		return nil
	}
	skills := func(catalog domain.SkillCatalog) error {
		if current() {
			b.skillCatalog = catalog.Skills
			b.filterReferenceSkills()
			a.bump(a.signals().mentionRev)
		}
		return nil
	}
	if a.preview {
		if b.query.Marker == '/' {
			_ = skills(a.previewReferenceSkills())
		} else {
			_ = files(a.previewReferenceFiles(needle))
		}
		a.bump(a.signals().mentionRev)
		return
	}
	git := protocol.GitQuery{WorkspaceID: b.target.workspace, SessionID: b.target.session}
	if b.query.Marker == '/' {
		a.pageJob(parent, req, "skills.list", protocol.SkillQuery{GitQuery: git, HarnessID: b.target.harness}, decodePage(skills))
	} else {
		a.pageJob(parent, req, "file.search", protocol.FileSearchQuery{GitQuery: git, Query: b.query.Needle}, decodePage(files))
	}
}

func (b *mobileDraftEditor) filterReferenceSkills() {
	needle := strings.ToLower(b.query.Needle)
	b.choices = nil
	for _, skill := range b.skillCatalog {
		if strings.Contains(strings.ToLower(skill.Name+" "+skill.Description), needle) {
			b.choices = append(b.choices, mobileReferenceChoice{skill: skill})
			if len(b.choices) == 40 {
				break
			}
		}
	}
	b.active = min(b.active, max(0, len(b.choices)+len(b.slashCommands(b.query))-1))
	b.scrollReferenceIntoView(b.active, 0)
}

func (b *mobileDraftEditor) readiness() domain.Readiness {
	if b.target.session != "" && b.target.session != b.model.SessionID {
		for _, session := range b.model.Snapshot.Sessions {
			if session.ID == b.target.session {
				return b.model.SessionReadiness(session)
			}
		}
		return domain.Readiness{}
	}
	return b.model.RunReadiness()
}

func (b *mobileDraftEditor) referenceKey(a *mobileApp, parent *mygo.Window, key ui.Key, mods ui.Modifiers, chip func(mobileclient.DraftReference) *richtext.Attachment) bool {
	if mods != 0 {
		return false
	}
	switch key {
	case ui.KeyEscape, ui.KeyUp, ui.KeyDown, ui.KeyEnter, ui.KeyTab:
	default:
		return false
	}
	query := b.referenceQuery()
	if query.Marker == 0 || query == b.dismissed {
		return false
	}
	if key == ui.KeyEscape {
		b.dismissed, b.insertion = query, nil
		b.cancelQueryTimer()
		a.bump(a.signals().mentionRev)
		return true
	}
	if query != b.query {
		if key == ui.KeyEnter {
			return false
		}
		return true
	}
	commands := b.slashCommands(b.query)
	offset := len(commands)
	count := len(b.choices) + offset
	switch key {
	case ui.KeyUp, ui.KeyDown:
		if count == 0 {
			return true
		}
		delta := 1
		if key == ui.KeyUp {
			delta = -1
		}
		b.active = min(count-1, max(0, b.active+delta))
		b.scrollReferenceIntoView(b.active, 0)
	case ui.KeyEnter, ui.KeyTab:
		if b.active < offset {
			b.chooseSlashCommand(a, parent, commands[b.active], key == ui.KeyEnter)
			return true
		}
		if b.active-offset < len(b.choices) && b.search != nil && !b.search.busy && b.search.err == "" {
			b.chooseReference(a, parent, b.choices[b.active-offset], chip)
			a.bump(a.signals().composerRev, a.signals().mentionRev)
			return true
		}
		if key == ui.KeyEnter {
			return false
		}
	}
	a.bump(a.signals().mentionRev)
	return true
}

func (b *mobileDraftEditor) referenceItems() []mobileReferenceItem {
	commands := b.slashCommands(b.query)
	choices := b.choices
	items := make([]mobileReferenceItem, 0, len(commands)+len(choices))
	for i, cmd := range commands {
		items = append(items, mobileReferenceItem{
			key:     "cmd:" + cmd,
			index:   i,
			command: cmd,
		})
	}
	offset := len(commands)
	for i, choice := range choices {
		k := "file:" + choice.file.Root + "/" + choice.file.Path
		if choice.skill.ID != "" {
			k = "skill:" + choice.skill.ID + ":" + choice.skill.Name
		} else if choice.session.ID != "" {
			k = "session:" + choice.session.ID
		}
		items = append(items, mobileReferenceItem{
			key:    k,
			index:  offset + i,
			choice: choice,
		})
	}
	return items
}

func (b *mobileDraftEditor) referencePanel(a *mobileApp, parent *mygo.Window) {
	sig := a.signals()
	chip := b.chipMaker()
	rowHeight := mobileTapSize()

	isPresent := func() bool {
		sig.mentionRev.Get()
		return b.query.Marker != 0 && b.query != b.dismissed
	}
	panelOp := ui.AnimateTo(func() float32 {
		if isPresent() {
			return 1
		}
		return 0
	}, mobileNonMotion(140*time.Millisecond))

	panel := ui.Column().Key("reference-candidates").Style(
		style.Width(style.Fill),
		style.Radius(14),
		style.BorderWidth(1),
		style.BorderColor(mobilePalette.line),
		style.Background(mobilePalette.panel),
		style.Overflow(style.Clip),
		style.NoShrink(true),
		style.Opacity(panelOp.Get),
		style.Y(func() float32 {
			if c := ui.TryCurrent(); c != nil && c.Preferences().ReduceMotion {
				return 0
			}
			return 6 * (1 - panelOp.Get())
		}),
	)

	h := conversationui.AnimatedContentHeight(panel, isPresent, ui.Untrack(isPresent), mobileReplyFade, func() {
		ui.Dynamic(func() {
			sig.mentionRev.Get()
			if b.query.Marker == 0 || b.query == b.dismissed {
				return
			}
			marker := b.query.Marker
			searching := b.search == nil || b.search.busy
			errText := ""
			if b.search != nil {
				errText = b.search.err
			}
			if b.insertion != nil && b.insertion.err != "" {
				errText = b.insertion.err
			}
			items := b.referenceItems()

			ui.Row().Key("ref-header").Style(style.Width(style.Fill), style.Padding(2, 4, 2, 12), style.Align(style.Center), style.Gap(6)).Children(func() {
				heading := "引用文件与会话"
				if marker == '/' {
					heading = "命令与 Skill"
				}
				oneLine(heading, captionTextSize, mobilePalette.secondary)
				if searching {
					ui.Spinner().Style(style.Width(12), style.Height(12), style.TextColor(mobilePalette.secondary)).PassThrough(true)
				}
				ui.Spacer()
				iconButton("关闭引用列表", closeSymbol, 13, func() {
					b.dismissed, b.insertion = b.query, nil
					b.cancelQueryTimer()
					a.bump(sig.mentionRev)
				}).Key("close-ref").KeepFocus()
			})
			if errText != "" {
				label(errText, 13, mobilePalette.warning).Style(style.Padding(0, 12, 9))
			}
			if len(items) == 0 {
				status := "没有找到引用"
				if searching {
					status = "正在查找…"
				}
				if errText == "" {
					label(status, 13, mobilePalette.secondary).Style(style.Padding(0, 12, 9))
				}
				return
			}

			listEl := ui.List(items, func(it mobileReferenceItem) string { return it.key }, func(it mobileReferenceItem, _ ui.ListRow) {
				if it.command != "" {
					command := it.command
					title, access, symbol, reason := "设置目标", "设置目标", goalSymbol, ""
					switch command {
					case "/compact":
						session := a.sessionByID(b.target.session)
						title, access, symbol = "压缩上下文", "压缩上下文命令", compactSymbol
						reason = a.compactionReason(session, a.compaction(session))
					case "/btw":
						title, access, symbol = "旁聊（只读上下文问答）", "打开旁聊", sideChatSymbol
					}
					row := rowDivider(mobileButton(access, func() {
						b.chooseSlashCommand(a, parent, command, true)
					}).Style(style.Width(style.Fill), style.Height(rowHeight), style.Align(style.Center), style.Gap(8), style.Padding(0, 12, 0, 12)).KeepFocus(), mobilePalette.line).
						Disabled(reason != "" || b.pending()).Value(reason)
					b.referenceHighlight(row, it.index, sig)
					row.Children(func() {
						ui.Icon(symbol).Style(style.Width(15), style.Height(15), style.TextColor(mobilePalette.secondary)).PassThrough(true)
						oneLine(title, 14, mobilePalette.ink).Style(style.Grow(1), style.MinWidth(0)).PassThrough(true)
						hint := command
						if reason != "" {
							hint = reason
						}
						oneLine(hint, 11, mobilePalette.secondary).Style(style.MaxWidth(style.Percent(55))).PassThrough(true)
					})
					return
				}
				choice := it.choice
				name, role, symbol := choice.display()
				detail := choice.detail()
				row := ui.Row().Role(ui.RoleButton).Label(role+name).Style(
					style.Width(style.Fill),
					style.Height(rowHeight),
					style.NoShrink(true),
					style.Align(style.Center),
					style.Padding(0, 12, 0, 12),
					style.Gap(8),
				).KeepFocus().
					Disabled(searching || b.pending()).Value(detail).OnClick(func() { b.chooseReference(a, parent, choice, chip) })
				b.referenceHighlight(row, it.index, sig)
				row.Children(func() {
					ui.Icon(symbol).Style(style.Width(15), style.Height(15), style.NoShrink(true), style.TextColor(mobilePalette.secondary)).PassThrough(true)
					oneLine(name, 14, mobilePalette.ink).Style(style.Grow(1), style.MinWidth(0), style.Ellipsis("…")).PassThrough(true)
					if detail != "" {
						oneLine(detail, captionTextSize, mobilePalette.secondary).Style(style.MaxWidth(style.Percent(48)), style.MinWidth(0), style.Ellipsis("…")).PassThrough(true)
					}
				})
			}).RowHeight(rowHeight)
			b.referenceList = listEl
			listEl.Key("candidates").
				Style(
					style.Width(style.Fill),
					style.Height(float32(min(len(items), 3))*rowHeight),
					style.MinHeight(rowHeight),
				).
				DrawOver(func(_ *ui.Painter, bounds ui.Rect) {
					if bounds.H != b.referenceListHeight {
						b.referenceListHeight = bounds.H
						b.scrollReferenceIntoView(b.active, 0)
					}
				})
		})
	})
	mobileDockPanelGap(panel, h)
}

func (b *mobileDraftEditor) referenceHighlight(row ui.Element, index int, sig *mobileSignals) {
	isSelected := func() bool {
		sig.mentionRev.Get()
		return index == b.active
	}
	row.AccessSelected(isSelected)
	row.Style(
		style.Background(func() style.Color {
			if isSelected() {
				return mobilePalette.selected
			}
			return style.Transparent
		}),
		ui.Animate(&ui.Transition{Colors: true, Animation: mobileNonMotion(110 * time.Millisecond)}),
	)
}

func (b *mobileDraftEditor) slashCommands(q mobileclient.ReferenceQuery) []string {
	if q.Marker != '/' || b.target.history || b.target.queueEdit != "" {
		return nil
	}
	runes := []rune(b.Doc.Text().String())
	if q.Start < 0 || q.End > len(runes) || strings.TrimSpace(string(runes[:q.Start])) != "" {
		return nil
	}
	prefix := "/" + strings.ToLower(q.Needle)
	var commands []string
	if b.target.session != "" && strings.HasPrefix("/btw", prefix) && (b.model.Connected && b.model.WorkerMinor >= protocol.SideChatMinor || b.model.WorkerMinor == 0) {
		commands = append(commands, "/btw")
	}
	if strings.HasPrefix("/compact", prefix) {
		commands = append(commands, "/compact")
	}
	if strings.HasPrefix(mobileclient.GoalCommandText, prefix) && b.model.Connected && b.target.workspace != "" &&
		b.model.WorkerMinor >= protocol.GoalMinor && b.readiness().Capabilities.Goals {
		commands = append(commands, mobileclient.GoalCommandText)
	}
	return commands
}

func (b *mobileDraftEditor) chooseSlashCommand(a *mobileApp, parent *mygo.Window, command string, run bool) {
	if !b.current(a, parent) || b.pending() || !slices.Contains(b.slashCommands(b.query), command) {
		return
	}
	sig := a.signals()
	if command == "/btw" {
		q := b.query
		b.Doc.Edit(func(edit *richtext.Edit) { edit.Replace(q.Start, q.End, richtext.NewText("")) })
		b.Doc.SetSelection(q.Start, q.Start)
		b.query, b.search, b.choices = mobileclient.ReferenceQuery{}, nil, nil
		if b.Publish(a.model, b.target.key) {
			a.save()
		}
		a.openSideChat(b.target.session, "")
		a.bump(sig.composerRev, sig.mentionRev, sig.overlayRev)
		return
	}
	if command == mobileclient.GoalCommandText {
		b.InsertGoal(b.query.Start, b.query.End)
		b.query, b.search, b.choices = mobileclient.ReferenceQuery{}, nil, nil
		if b.Publish(a.model, b.target.key) {
			a.model.Error = ""
			a.save()
		}
		a.bump(sig.composerRev, sig.mentionRev)
		return
	}
	s := a.sessionByID(b.target.session)
	if reason := a.compactionReason(s, a.compaction(s)); reason != "" {
		a.model.Error = reason
		a.bump(sig.composerRev, sig.detailRev)
		return
	}
	q := b.query
	b.Doc.Edit(func(edit *richtext.Edit) { edit.Replace(q.Start, q.End, richtext.NewText(command)) })
	b.Doc.SetSelection(q.Start+len(command), q.Start+len(command))
	b.query, b.search, b.choices = mobileclient.ReferenceQuery{}, nil, nil
	b.Publish(a.model, b.target.key)
	a.save()
	if run {
		b.dismissed, _ = mobileclient.ReadReferenceQuery(b.Doc.Text().String(), q.Start+len(command), true)
		a.tryCompactionCommand(b)
	}
	a.bump(sig.composerRev, sig.mentionRev)
}

func (b *mobileDraftEditor) chooseReference(a *mobileApp, parent *mygo.Window, choice mobileReferenceChoice, chip func(mobileclient.DraftReference) *richtext.Attachment) {
	if !b.current(a, parent) || b.pending() || b.search == nil || b.search.busy {
		return
	}
	sig := a.signals()
	query, version, epoch, target := b.query, b.Doc.Version(), b.connection, b.target
	req := &mobileRequest{}
	b.insertion = req
	insert := func(ref mobileclient.DraftReference) error {
		anchor, caret := b.Doc.Selection()
		if b.insertion != req || b.query != query || !b.current(a, parent) || a.model.ConnectionEpoch != epoch ||
			b.Doc.Version() != version || b.Doc.Composing() || anchor != query.End || caret != query.End {
			return nil
		}
		if b.Contains(ref) {
			return fmt.Errorf("已添加此引用")
		}
		b.Insert(query.Start, query.End, chip(ref))
		if b.Publish(a.model, target.key) {
			a.save()
		}
		b.query, b.insertion, b.search, b.choices = mobileclient.ReferenceQuery{}, nil, nil, nil
		a.bump(sig.composerRev, sig.mentionRev)
		return nil
	}
	file := func(item domain.Attachment) error {
		return insert(mobileclient.DraftReference{File: app.DraftAttachment{
			Attachment: item, DeviceID: target.device, WorkspaceID: target.workspace, Ready: true,
		}})
	}
	if choice.skill.ID != "" {
		if err := insert(mobileclient.DraftReference{Skill: app.DraftSkill{Reference: choice.skill.SkillReference, WorkspaceID: target.workspace,
			DeviceID: target.device, HarnessID: target.harness}}); err != nil {
			req.err = err.Error()
			a.bump(sig.mentionRev)
		}
	} else if choice.session.ID != "" {
		if a.preview {
			_ = file(makeSessionReferenceAttachment(choice.session, choice.workspaceName))
		} else {
			a.pageJob(parent, req, "session.reference-snapshot", protocol.SessionReferenceSnapshotQuery{
				WorkspaceID:     target.workspace,
				TargetSessionID: choice.session.ID,
			}, decodePage(file))
		}
	} else if a.preview {
		_ = file(domain.Attachment{ID: "preview-draft-connection", Name: filepath.Base(choice.file.Path), SourcePath: choice.file.Path})
	} else {
		git := protocol.GitQuery{WorkspaceID: target.workspace, SessionID: target.session}
		a.pageJob(parent, req, "file.snapshot", protocol.FileSnapshotQuery{GitQuery: git, Root: choice.file.Root, Path: choice.file.Path}, decodePage(file))
	}
}
