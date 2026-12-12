package ui

import (
	"context"
	"encoding/json"
	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/richtext"
	"math"
	"os"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"slices"
	"strings"
	"time"
)

var diffCommentIcon = svg("M17.5 9.5c0 3.6-3.1 6.5-7 6.5H6l-3.5 1.5v-8C2.5 5.9 5.6 3 9.5 3h1c3.9 0 7 2.9 7 6.5Z")

type diffCommentKey struct {
	Comparison domain.DiffComparison
	Path       string
}
type diffCommentDraft struct {
	textSig *n.Signal[string]
	rev     *n.Signal[uint64]

	UIKey, Original              string
	Location                     string
	Bubble                       commentBubbleMotion
	MeasureText                  string
	MeasureWidth, MeasuredHeight float32
	Versions                     domain.FileVersions
	Closing                      bool

	Selection           editor.DiffTextSelection
	Snapshot            domain.Attachment
	Text, Error         string
	Open, Saving, Focus bool
	Retaining           bool
	Editing             domain.Attachment
}

func (d *diffCommentDraft) textSignal() *n.Signal[string] {
	if d.textSig == nil {
		d.textSig = n.NewSignal(d.Text)
	}
	return d.textSig
}

func (d *diffCommentDraft) signal() *n.Signal[uint64] {
	if d.rev == nil {
		d.rev = n.NewSignal(uint64(0))
	}
	return d.rev
}

func (d *diffCommentDraft) bump() {
	if d.textSig != nil && d.textSig.Peek() != d.Text {
		d.textSig.Set(d.Text)
	}
	sig := d.signal()
	sig.Set(sig.Peek() + 1)
}

type diffCommentInsertion struct {
	key, token, session, epoch string
	ref                        app.DraftAttachment
	draft                      *diffCommentDraft
	state                      *changesState
}
type diffCommentNote struct {
	Draft  *diffCommentDraft
	Ref    app.DraftAttachment
	Record domain.DiffCommentRecord
}
type diffCommentResource struct {
	Record  domain.DiffCommentRecord
	Loading bool
	Error   string
}

func (s *changesState) commentDraft() *diffCommentDraft {
	if s.CommentDrafts == nil {
		s.CommentDrafts = map[diffCommentKey]*diffCommentDraft{}
	}
	return s.CommentDrafts[diffCommentKey{s.Comparison, s.Path}]
}
func (v *View) configureDiffComments(t *n.Theme, state *changesState) {
	state.Diff.Annotations = nil
	state.Diff.TextHighlights = nil
	if !state.Diff.TextSelection {
		return
	}
	state.Diff.FullWidthAnnotations = true
	state.Diff.OnTextSelection = func(editor.DiffTextSelection) {
		state.SuppressSelectionAction = false
		state.bump()
	}
	var highlighted []domain.CodeSelection
	draft := state.commentDraft()
	present := map[string]bool{}
	for _, ref := range v.Model.Attachments[v.Model.DraftKey()] {
		if ref.Attachment.Kind != domain.DiffCommentResource || ref.DeviceID != v.referenceDeviceID() || ref.WorkspaceID != v.Model.WorkspaceID {
			continue
		}
		resource := v.loadCommentResource(ref)
		record := resource.Record
		if resource.Loading || resource.Error != "" || record.Content.Comparison != state.Comparison || record.Content.Path != state.Path || record.Snapshot.SHA256 != state.Versions.Snapshot.SHA256 {
			continue
		}
		highlighted = append(highlighted, record.Content.Fragments...)
		present[ref.Attachment.ID] = true
		found := false
		for i := range state.CommentNotes {
			note := &state.CommentNotes[i]
			if note.Ref.Attachment.ID == ref.Attachment.ID {
				note.Record = record
				found = true
				break
			}
		}
		if !found {
			d := commentDraftFromRecord(state, ref, record)
			state.CommentNotes = append(state.CommentNotes, diffCommentNote{Ref: ref, Record: record, Draft: d})
		}
	}
	state.Diff.TextHighlights = diffCommentHighlights(highlighted, t.Dark)
	keep := state.CommentNotes[:0]
	for _, note := range state.CommentNotes {
		if note.Record.Content.Comparison != state.Comparison || note.Record.Content.Path != state.Path {
			keep = append(keep, note)
			continue
		}
		if len(note.Record.Content.Fragments) == 0 {
			continue
		}
		if note.Draft == nil {
			note.Draft = commentDraftFromRecord(state, note.Ref, note.Record)
		}
		height := diffCommentBubbleHeight(t, note.Draft, present[note.Ref.Attachment.ID], state.CommentWidth)
		if note.Draft.Closing && !note.Draft.Open && note.Draft.Bubble.shown.footer == 0 {
			note.Draft.Closing = false
			state.PinnedSnapshot = false
			state.Updated = time.Time{}
		}
		if height <= 0 && !present[note.Ref.Attachment.ID] {
			continue
		}
		keep = append(keep, note)
		appendCommentAnnotation(state, note.Draft, height)
	}
	state.CommentNotes = keep
	if draft != nil && draft.Editing.ID == "" && len(draft.Selection.Fragments) > 0 {
		if draft.UIKey == "" {
			draft.UIKey = "editor"
		}
		height := diffCommentBubbleHeight(t, draft, draft.Open, state.CommentWidth)
		if height > 0 {
			appendCommentAnnotation(state, draft, height)
		} else if draft.Closing {
			draft.Closing = false
			state.PinnedSnapshot = false
			state.Updated = time.Time{}
		}
	}
	state.Diff.RenderAnnotation = func(a editor.DiffAnnotation) {
		if draft != nil && draft.Editing.ID == "" && a.Key == draft.UIKey {
			v.diffCommentEditor(t, state, draft)
			return
		}
		for _, note := range state.CommentNotes {
			if note.Draft != nil && note.Draft.UIKey == a.Key {
				v.diffCommentEditor(t, state, note.Draft)
				return
			}
		}
	}
}

func (v *View) diffHasAnimatingBubbles(state *changesState) bool {
	if draft := state.commentDraft(); draft != nil && draft.Bubble.animating {
		return true
	}
	for _, note := range state.CommentNotes {
		if note.Draft != nil && note.Draft.Bubble.animating {
			return true
		}
	}
	return false
}

func (v *View) diffSelectionAction(t *n.Theme, state *changesState, viewer n.Element) {
	c := n.Current()

	// Drive bubble open/close height animations cleanly via a single component-owned FrameLoop.
	bubbleLoop := n.OnFrame(func(n.Frame) bool {
		state.bump()
		return v.diffHasAnimatingBubbles(state)
	})
	if !v.diffHasAnimatingBubbles(state) {
		bubbleLoop.Stop()
	}
	n.Watch(state.signal().Get, func(_, _ uint64) {
		if v.diffHasAnimatingBubbles(state) {
			bubbleLoop.Start()
		}
	})

	// Smooth scroll-to-comment locator animation driven by a single component-owned FrameLoop.
	var lastLocateSeq uint64
	var locateStarted, animStart time.Time
	var initialized bool
	var startScroll, targetScroll, lastScroll float64
	var attempts int
	const (
		maxMeasuredLocateAttempts   = 6
		maxUnmeasuredLocateAttempts = 30
		maxLocateWait               = 500 * time.Millisecond
		locateDuration              = 220 * time.Millisecond
	)
	locateLoop := n.OnFrame(func(f n.Frame) bool {
		if !state.Locating || state.LocateSequence != lastLocateSeq {
			return false
		}
		target, ok := state.Diff.TextSelectionScrollTarget()
		if state.LocateFragment != nil {
			target, ok = state.Diff.TextFragmentScrollTarget(*state.LocateFragment)
		}
		if ok {
			current := state.Diff.ScrollY()
			if initialized && math.Abs(current-lastScroll) > 1 {
				state.Locating = false
				state.LocateFragment = nil
				return false
			}
			if !initialized {
				initialized = true
				startScroll = current
				targetScroll = target
				animStart = f.Now
				if c.Preferences().ReduceMotion {
					state.Diff.SetScrollY(targetScroll)
					state.Locating = false
					state.LocateFragment = nil
					return false
				}
			}
			p := float64(f.Now.Sub(animStart)) / float64(locateDuration)
			if p >= 1 {
				state.Diff.SetScrollY(targetScroll)
				state.Locating = false
				state.LocateFragment = nil
				return false
			}
			u := 1 - max(0, p)
			eased := 1 - u*u*u
			shown := startScroll + (targetScroll-startScroll)*eased
			state.Diff.SetScrollY(shown)
			lastScroll = state.Diff.ScrollY()
			if math.Abs(shown-targetScroll) < .5 {
				state.Diff.SetScrollY(targetScroll)
				state.Locating = false
				state.LocateFragment = nil
				return false
			}
			return true
		}
		attempts++
		if (viewer.Bounds().H > 0 && attempts >= maxMeasuredLocateAttempts) ||
			attempts >= maxUnmeasuredLocateAttempts ||
			f.Now.Sub(locateStarted) >= maxLocateWait {
			state.Locating = false
			state.LocateFragment = nil
			return false
		}
		return true
	})
	startLocate := func() {
		if !state.Locating || state.LocateSequence == lastLocateSeq {
			return
		}
		lastLocateSeq = state.LocateSequence
		locateStarted = c.Now()
		initialized = false
		startScroll, targetScroll, lastScroll = 0, 0, 0
		attempts = 0
		locateLoop.Start()
	}
	if state.Locating {
		startLocate()
	} else {
		locateLoop.Stop()
	}
	n.Watch(state.signal().Get, func(_, _ uint64) {
		if state.Locating && state.LocateSequence != lastLocateSeq {
			startLocate()
		}
	})

	selBoundsSig := n.NewSignal(n.Rect{})
	viewer.DrawOver(func(_ *n.Painter, _ n.Rect) {
		var b n.Rect
		if sel, ok := state.Diff.SelectedText(); ok {
			b = sel.Bounds
		}
		if b != selBoundsSig.Peek() {
			selBoundsSig.Set(b)
		}
	})

	n.Dynamic(func() {
		state.signal().Get()
		selBounds := selBoundsSig.Get()
		selection, ok := state.Diff.SelectedText()
		draft := state.commentDraft()
		if !ok || selection.Dragging || state.SuppressSelectionAction || draft != nil && draft.Open || state.Versions.Snapshot.ID == "" {
			return
		}
		bounds := selection.Bounds
		if bounds.H <= 0 {
			bounds = selBounds
		}
		area := viewer.Bounds()
		if bounds.H <= 0 || bounds.Y < area.Y || bounds.Y+bounds.H > area.Y+area.H {
			return
		}
		n.Overlay(func() {
			x := min(max(bounds.X+bounds.W+6, area.X+8), area.X+area.W-36)
			y := bounds.Y + bounds.H + 6
			if y+28 > area.Y+area.H {
				y = bounds.Y - 34
			}
			button := iconButton(diffCommentIcon, "添加代码评论").Key("diff-selection-action").Style(
				style.Position(style.Absolute), style.Left(x), style.Top(y),
				style.Width(28), style.Height(28),
				style.Background(colorRaised), style.BorderWidth(1), style.BorderColor(style.Palette.Border),
				style.Radius(6),
				style.Shadow(style.BoxShadow{X: 0, Y: 2, Blur: 8, Spread: 0, Color: style.RGBA(0, 0, 0, .10)}),
				fadeStyle(140*time.Millisecond),
			)
			button.OnClick(func() {
				selection.Fragments = slices.Clone(selection.Fragments)
				key := diffCommentKey{state.Comparison, state.Path}
				draft := &diffCommentDraft{UIKey: domain.NewID(), Selection: selection, Snapshot: state.Versions.Snapshot, Versions: state.Versions, Open: true, Focus: true}
				state.CommentDrafts[key] = draft
				v.retainCommentDraft(state, key, draft)
				v.bumpChanges(state)
			})
		})
	})
}
func (v *View) diffCommentEditor(t *n.Theme, state *changesState, draft *diffCommentDraft) {
	if draft != nil {
		v.diffCommentBubble(t, state, draft)
	}
}

func (v *View) retainCommentDraft(state *changesState, key diffCommentKey, draft *diffCommentDraft) {
	if v.Controller == nil {
		return
	}
	draft.Retaining = true
	_, q := v.gitQuery()
	epoch := v.Model.ConnectionEpoch
	if !v.do(app.Job{Method: "diff.snapshot.retain", Input: protocol.DiffSnapshotInput{GitQuery: q, Snapshot: draft.Snapshot}, Apply: func(m *app.Model, _ json.RawMessage, err error) {
		if m.ConnectionEpoch != epoch || state.CommentDrafts[key] != draft {
			return
		}
		draft.Retaining = false
		if err != nil {
			draft.Error = err.Error()
		}
		draft.bump()
		v.bumpChanges(state)
	}}) {
		draft.Retaining = false
		draft.Error = "连接不可用，请重试"
		draft.bump()
		v.bumpChanges(state)
	}
}

func (v *View) saveDiffComment(state *changesState, draft *diffCommentDraft) {
	if draft.Saving || draft.Retaining || strings.TrimSpace(draft.Text) == "" || v.Controller == nil {
		return
	}
	if draft.UIKey == "" {
		draft.UIKey = domain.NewID()
	}
	count := 0
	for _, ref := range v.Model.Attachments[v.Model.DraftKey()] {
		if ref.Attachment.Kind == domain.DiffCommentResource {
			count++
		}
	}
	if count >= 8 && draft.Editing.ID == "" {
		draft.Error = "最多添加 8 条代码评论"
		draft.bump()
		v.bumpChanges(state)
		return
	}
	key, session, epoch := v.Model.DraftKey(), v.Model.SessionID, v.Model.ConnectionEpoch
	token := v.attachmentPreparationKey(key)
	workspace := v.Model.WorkspaceID
	comparison, path := state.Comparison, state.Path
	v.collectBindings()
	_, q := v.gitQuery()
	in := protocol.DiffCommentInput{GitQuery: q, Snapshot: draft.Snapshot, Comment: draft.Text}
	for _, part := range draft.Selection.Fragments {
		side := "target"
		if part.Side == editor.DiffOld {
			side = "base"
		}
		in.Fragments = append(in.Fragments, domain.CodeSelection{Side: side, Start: part.Start, End: part.End})
	}
	draft.Saving = true
	draft.Error = ""
	draft.bump()
	v.bumpChanges(state)
	if !v.do(app.Job{Method: "diff.comment", Input: in, Apply: func(m *app.Model, data json.RawMessage, err error) {
		draft.Saving = false
		if err != nil {
			draft.Error = err.Error()
			draft.bump()
			v.bumpChanges(state)
			return
		}
		var attachment domain.Attachment
		if err = json.Unmarshal(data, &attachment); err != nil {
			draft.Error = err.Error()
			draft.bump()
			v.bumpChanges(state)
			return
		}
		if m.SessionID != session || m.ConnectionEpoch != epoch || token != v.attachmentPreparationKey(key) {
			draft.Error = "已保留评论，请返回原消息后重试"
			draft.bump()
			v.bumpChanges(state)
			return
		}
		ref := app.DraftAttachment{Attachment: attachment, Ready: true, WorkspaceID: workspace, DeviceID: v.referenceDeviceID()}
		content := domain.CodeCommentContent{Comparison: comparison, Path: path, Comment: in.Comment, FileSnapshot: in.Snapshot.SHA256}
		for i, part := range draft.Selection.Fragments {
			raw := in.Fragments[i]
			raw.StartLine, raw.EndLine, raw.Text = part.StartLine, part.EndLine, part.Text
			content.Fragments = append(content.Fragments, raw)
		}
		if v.commentResources == nil {
			v.commentResources = map[string]*diffCommentResource{}
		}
		v.commentResources[v.commentResourceKey(ref)] = &diffCommentResource{Record: domain.DiffCommentRecord{Content: content, Snapshot: in.Snapshot}}

		v.pendingCommentInsertions = append(v.pendingCommentInsertions, diffCommentInsertion{key: key, token: token, session: session, epoch: epoch, ref: ref, draft: draft, state: state})
		v.flushDiffCommentInsertions()
		draft.bump()
		v.bumpChanges(state)
		v.Sync()
	}}) {
		draft.Saving = false
		draft.bump()
		v.bumpChanges(state)
	}
}
func (v *View) removeCommentReference(id string) {
	key := v.Model.DraftKey()
	binding := v.composerDocument(key)
	for at, run := range binding.doc.Text().Runs(0, binding.doc.Text().Len()) {
		if run.Attributes.Attachment == nil {
			continue
		}
		ref, ok := run.Attributes.Attachment.Data.(composerReference)
		if ok && ref.file.Attachment.ID == id {
			binding.doc.Edit(func(edit *richtext.Edit) { edit.ReplaceString(at, at+1, "", richtext.Attributes{}) })
			v.publishComposer(key, binding)
			v.Sync()
			return
		}
	}
}
func (v *View) editDiffComment(state *changesState, ref app.DraftAttachment, record domain.DiffCommentRecord) {
	if current := state.commentDraft(); current != nil {
		if current.Saving {
			return
		}
		if current.Open && current.Editing.ID != ref.Attachment.ID {
			cancelDiffComment(current)
		}
	}
	for _, note := range state.CommentNotes {
		if note.Ref.Attachment.ID == ref.Attachment.ID && note.Draft != nil {
			d := note.Draft
			d.Text = record.Content.Comment
			d.Original = d.Text
			d.Open = true
			d.Closing = false
			d.Focus = true
			d.Error = ""
			state.CommentDrafts[diffCommentKey{state.Comparison, state.Path}] = d
			d.bump()
			v.bumpChanges(state)
			return
		}
	}
	d := commentDraftFromRecord(state, ref, record)
	d.Open = true
	d.Focus = true
	state.CommentDrafts[diffCommentKey{state.Comparison, state.Path}] = d
	d.bump()
	v.bumpChanges(state)
}

func (v *View) commentResourceKey(ref app.DraftAttachment) string {
	return ref.DeviceID + ":" + ref.WorkspaceID + ":" + ref.Attachment.ID
}
func (v *View) loadCommentResource(ref app.DraftAttachment) *diffCommentResource {
	if v.commentResources == nil {
		v.commentResources = map[string]*diffCommentResource{}
	}
	key := v.commentResourceKey(ref)
	if existing := v.commentResources[key]; existing != nil {
		return existing
	}
	resource := &diffCommentResource{Loading: true}
	v.commentResources[key] = resource
	if len(v.commentResources) > 64 {
		for old := range v.commentResources {
			if old != key {
				delete(v.commentResources, old)
				break
			}
		}
	}
	if v.Controller == nil || v.StatePath == "" {
		resource.Loading = false
		resource.Error = "评论预览不可用"
		return resource
	}
	target, err := v.Model.AttachmentTarget(v.ControllerDirectory(), ref.WorkspaceID)
	if err != nil {
		resource.Loading = false
		resource.Error = err.Error()
		return resource
	}
	cache, store := v.displayCache(), v.staging()
	v.Controller.AttachmentTask(func() app.Update {
		var record domain.DiffCommentRecord
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		err := cache.Read(ctx, target, store, ref.Attachment, func(path string) error {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return json.Unmarshal(data, &record)
		})
		return func(*app.Model) {
			resource.Loading = false
			if err != nil {
				resource.Error = err.Error()
				v.bump(v.signals().inspectorRev, v.signals().composerRev)
				return
			}
			resource.Record = record
			v.bump(v.signals().inspectorRev, v.signals().composerRev)
		}
	})
	return resource
}
func (v *View) diffCommentPopover(t *n.Theme, ref app.DraftAttachment, rect n.Rect) {
	c := n.Current()
	resource := v.loadCommentResource(ref)
	sizeReader := c.Size()
	n.Overlay(func() {
		panel := n.Column().Key("comment-preview:"+ref.Attachment.ID).Style(
			style.Position(style.Absolute),
			style.Dynamic(func() style.Attr {
				sz := sizeReader.Get()
				width, height := sz.Width, sz.Height
				above := max(float32(0), rect.Y-20)
				below := max(float32(0), height-rect.Y-rect.H-20)
				left := max(12, min(rect.X, width-312))
				if above >= 140 || above >= below {
					return style.Of(
						style.Left(left),
						style.Bottom(max(12, height-rect.Y+8)),
						style.MaxHeight(min(300, max(60, above))),
					)
				}
				return style.Of(
					style.Left(left),
					style.Top(max(12, rect.Y+rect.H+8)),
					style.MaxHeight(min(300, max(60, below))),
				)
			}),
			style.Width(300), style.Padding(10), style.Gap(4), style.Radius(8),
			style.Background(colorRaised), style.BorderWidth(1), style.BorderColor(style.Palette.Border),
			style.Shadow(style.BoxShadow{X: 0, Y: 4, Blur: 16, Spread: 0, Color: style.RGBA(0, 0, 0, .10)}),
			fadeStyle(140*time.Millisecond),
		).PassThrough(true).Label("代码评论预览")
		panel.Children(func() {
			inlineIconText(diffCommentIcon, ref.Attachment.Name, n.Font{Family: t.Font, Size: 11}, 13, 6, style.Palette.TextMuted)
			n.Dynamic(func() {
				v.signals().composerRev.Get()
				v.signals().inspectorRev.Get()
				if resource.Loading {
					n.Text("读取评论…").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
					return
				}
				if resource.Error != "" {
					n.Text(resource.Error).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
					return
				}
				content := resource.Record.Content
				n.Text(diffEndpointShortDescription(content.Comparison.Base)+" → "+diffEndpointShortDescription(content.Comparison.Target)).Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.Width(style.Fill), style.MaxHeight(54), style.Overflow(style.Clip))
				side := "目标侧"
				if len(content.Fragments) > 0 && content.Fragments[0].Side == "base" {
					side = "基准侧"
				}
				for _, part := range content.Fragments {
					if part.Side != content.Fragments[0].Side {
						side = "基准侧与目标侧"
						break
					}
				}
				n.Text(side).Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted))
				n.Text(content.Comment).Style(style.FontSize(12), style.FixedLineHeight(20), style.Width(style.Fill), style.MaxHeight(60), style.Overflow(style.Clip))
				texts := []string{}
				for _, part := range content.Fragments {
					texts = append(texts, part.Text)
				}
				n.Text(strings.Join(texts, "\n")).Style(style.Font("Menlo"), style.FontSize(11), style.FixedLineHeight(18), style.Width(style.Fill), style.MaxHeight(72), style.Padding(6, 8), style.Radius(4), style.Background(colorCodeSurface), style.Overflow(style.Clip))
			})
		})
	})
}

type commentHoverTarget struct {
	id   string
	ref  app.DraftAttachment
	rect n.Rect
}

func (v *View) diffCommentInputHover(t *n.Theme, input composerInput) {
	hovered := n.NewSignal(commentHoverTarget{})
	input.Element.OnHover(func(in bool) {
		if !in {
			hovered.Set(commentHoverTarget{})
		}
	}).OnPointerMove(func(x, y float32) {
		box := input.Bounds()
		wx := box.X + x
		wy := box.Y + y
		for _, run := range input.binding.doc.Text().Runs(0, input.binding.doc.Text().Len()) {
			attachment := run.Attributes.Attachment
			if attachment == nil {
				continue
			}
			ref, ok := attachment.Data.(composerReference)
			if !ok || ref.file.Attachment.Kind != domain.DiffCommentResource {
				continue
			}
			rect, known := v.commentTagBounds[attachment]
			if known && wx >= rect.X && wx <= rect.X+rect.W && wy >= rect.Y && wy <= rect.Y+rect.H {
				hovered.Set(commentHoverTarget{id: ref.file.Attachment.ID, ref: ref.file, rect: rect})
				return
			}
		}
		hovered.Set(commentHoverTarget{})
	})
	n.DynamicOn(func() string {
		return hovered.Get().id
	}, func(id string) {
		if id == "" {
			return
		}
		target := hovered.Peek()
		v.diffCommentPopover(t, target.ref, target.rect)
	})
}
func (v *View) locateDiffComment(ref app.DraftAttachment) {
	if v.Controller == nil || v.StatePath == "" || ref.WorkspaceID != v.Model.WorkspaceID || ref.DeviceID != v.referenceDeviceID() {
		return
	}
	v.diffLocateSequence++
	sequence, session, epoch := v.diffLocateSequence, v.Model.SessionID, v.Model.ConnectionEpoch
	target, err := v.Model.AttachmentTarget(v.ControllerDirectory(), ref.WorkspaceID)
	if err != nil {
		v.Model.Error = err.Error()
		return
	}
	cache, store := v.displayCache(), v.staging()
	v.Controller.AttachmentTask(func() app.Update {
		var record domain.DiffCommentRecord
		var versions domain.FileVersions
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		read := func(a domain.Attachment, value any) error {
			return cache.Read(ctx, target, store, a, func(path string) error {
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				return json.Unmarshal(data, value)
			})
		}
		err := read(ref.Attachment, &record)
		if err == nil {
			err = read(record.Snapshot, &versions)
		}
		return func(m *app.Model) {
			if sequence != v.diffLocateSequence || m.SessionID != session || m.ConnectionEpoch != epoch {
				return
			}
			if err != nil {
				m.Error = err.Error()
				return
			}
			state := v.changesFor(session)
			state.ComparisonSequence++
			state.FileSequence++
			state.PendingComparison = nil
			versions.Snapshot = record.Snapshot
			state.Path = versions.Path
			state.Comparison = versions.Comparison
			state.installDiff(versions)
			state.PinnedSnapshot = true
			state.Updated = time.Now()
			state.endLoad(true)
			state.Error = ""
			state.Files = []domain.ChangedFile{{Path: versions.Path}}
			state.Diff.ExpandAll()
			parts := make([]editor.DiffTextFragment, 0, len(record.Content.Fragments))
			for _, part := range record.Content.Fragments {
				side := editor.DiffNew
				if part.Side == "base" {
					side = editor.DiffOld
				}
				parts = append(parts, editor.DiffTextFragment{Side: side, Start: part.Start, End: part.End})
			}
			state.Diff.SetTextSelectionFragments(parts)
			state.Locating = true
			state.LocateSequence = sequence
			state.SuppressSelectionAction = true
			m.Inspectors[session] = true
			m.InspectorLayout.Selected = "changes"
			for i := range m.InspectorLayout.Groups {
				if slices.Contains(m.InspectorLayout.Groups[i].Views, "changes") {
					m.InspectorLayout.Groups[i].Selected = "changes"
				}
			}
			for i := range state.WorkGroups {
				if slices.Contains(state.WorkGroups[i].Views, "changes") {
					state.WorkGroups[i].Selected = "changes"
				}
			}
			v.bumpChanges(state)
		}
	})
}

func (v *View) flushDiffCommentInsertions() {
	now := time.Now()
	if c := n.TryCurrent(); c != nil {
		now = c.Now()
	}
	pending := v.pendingCommentInsertions
	v.pendingCommentInsertions = nil
	for _, in := range pending {
		if v.Model.SessionID != in.session || v.Model.ConnectionEpoch != in.epoch || v.attachmentPreparationKey(in.key) != in.token {
			in.draft.Error = "已保留评论，请返回原消息后重试"
			in.draft.bump()
			continue
		}
		binding := v.composerDocument(in.key)
		text := binding.doc.Text()
		anchor, caret := binding.doc.Selection()
		replacement := -1
		if in.draft.Editing.ID != "" {
			for at, run := range text.Runs(0, text.Len()) {
				if run.Attributes.Attachment != nil {
					ref, ok := run.Attributes.Attachment.Data.(composerReference)
					if ok && ref.file.Attachment.ID == in.draft.Editing.ID {
						replacement = at
						break
					}
				}
			}
		}
		if v.commentTagEntries == nil {
			v.commentTagEntries = map[string]time.Time{}
		}
		v.commentTagEntries[in.ref.Attachment.ID] = now
		attachment := v.referenceAttachment(composerReference{file: in.ref})
		binding.doc.Edit(func(edit *richtext.Edit) {
			if replacement >= 0 {
				edit.ReplaceString(replacement, replacement+1, string(richtext.ObjectReplacement), richtext.Attributes{Attachment: attachment})
				edit.Select(anchor, caret)
				return
			}
			// Adding a comment inserts at the caret without consuming an ordinary
			// text selection that was left in the independent composer.
			edit.ReplaceString(caret, caret, string(richtext.ObjectReplacement), richtext.Attributes{Attachment: attachment})
			edit.Select(caret+1, caret+1)
		})
		v.publishComposer(in.key, binding)
		state := in.state
		state.SuppressSelectionAction = true
		updated := false
		for i := range state.CommentNotes {
			note := &state.CommentNotes[i]
			if note.Draft == in.draft {
				note.Ref = in.ref
				note.Record = v.commentResources[v.commentResourceKey(in.ref)].Record
				updated = true
				break
			}
		}
		if !updated {
			state.CommentNotes = append(state.CommentNotes, diffCommentNote{Ref: in.ref, Record: v.commentResources[v.commentResourceKey(in.ref)].Record, Draft: in.draft})
		}
		in.draft.Open = false
		in.draft.Closing = true
		in.draft.Original = in.draft.Text
		in.draft.Error = ""
		in.draft.Editing = in.ref.Attachment
		in.draft.bump()
		v.bumpChanges(state)
	}
}
