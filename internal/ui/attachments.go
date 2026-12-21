package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/richtext"
	"golang.org/x/image/draw"
	"image"
	"io"
	"os"
	"path/filepath"
	"shioji/internal/app"
	"shioji/internal/attachments"
	"shioji/internal/domain"
	"slices"
	"strconv"
	"strings"
	"time"
)

type attachmentPreview struct {
	Attachment                              domain.Attachment
	WorkspaceID                             string
	LocalPath, SourceSessionID, SourceEpoch string
	SourcePath                              string
	presence                                previewPresence
	Loading                                 bool
	Image                                   n.ImageSource
	Thumbnail, LoadedImage                  n.ImageSource
	gif                                     n.VideoDecoder
	imageView                               previewImageView
	Text, Error                             string
	NaturalHeight                           float32
	Source                                  n.Rect
	Reader                                  *editor.State
	Position                                fileLinkPosition
	Markdown                                *markdownPreview
	Saving                                  bool
	SaveError                               string
	Origin                                  *attachmentPreviewOrigin
	onClose                                 func()
}

// Retain the actual compact presentation while the reader comes and goes.
// Content captures immutable values, never a frame's Context or Element.
type attachmentPreviewOrigin struct {
	Surface             s.Color
	Radius, BorderWidth float32
	Content             func()
}

// Presence owns the close snapshot until the native size interpolation ends.
// Closing before first measurement still needs the same initial geometry.
type previewPresence uint8

const (
	previewHidden previewPresence = iota
	previewOpening
	previewShown
	previewClosingUnmeasured
	previewClosing
)

func (p *attachmentPreview) open() bool {
	return p.presence == previewOpening || p.presence == previewShown
}
func (p *attachmentPreview) visible() bool { return p.presence != previewHidden }
func (p *attachmentPreview) motionReady() bool {
	return p.presence != previewOpening && p.presence != previewClosingUnmeasured
}
func (p *attachmentPreview) measured() {
	switch p.presence {
	case previewOpening:
		p.presence = previewShown
	case previewClosingUnmeasured:
		p.presence = previewClosing
	}
}
func (p *attachmentPreview) close() {
	p.cancelMarkdown()
	switch p.presence {
	case previewOpening:
		p.presence = previewClosingUnmeasured
	case previewShown:
		p.presence = previewClosing
	}
	if p.onClose != nil {
		p.onClose()
	}
}

type attachmentImage struct {
	Image n.ImageSource
	phase attachmentImagePhase
	Error string
	Used  uint64
}

type attachmentImagePhase uint8

const (
	attachmentImageReady attachmentImagePhase = iota
	attachmentImageLoading
	attachmentImageFailed
)

var fileAttachmentIcon = svg("M5 2h7l4 4v12H5zM12 2v5h4M8 10h5M8 13h5")
var rotatePreviewIcon = svg("M3 4v5h5M3.5 8.5a6.75 6.75 0 1 1 2 7")

func (v *View) staging() *attachments.Repository {
	if v.attachmentStore == nil {
		v.attachmentStore = attachments.New(filepath.Join(filepath.Dir(v.StatePath), "attachments"))
	}
	return v.attachmentStore
}

func (v *View) displayCache() *app.AttachmentCache {
	if v.parent != nil {
		return v.parent.displayCache()
	}
	if v.attachmentCache == nil {
		v.attachmentCache = app.NewAttachmentCache(filepath.Join(filepath.Dir(v.StatePath), "cache", "attachments"))
	}
	return v.attachmentCache
}
func (v *View) pickAttachments() {
	if v.Controller == nil || v.StatePath == "" {
		return
	}
	key := v.Model.DraftKey()
	token := v.attachmentPreparationKey(key)
	workspace := v.Model.WorkspaceID
	connection := v.Model.WorkspaceConnection(workspace)
	message := "PNG、JPEG、GIF 图片或 UTF-8 文本文件"
	if connection == "local" {
		message += "；不支持的类型将附上路径"
	}
	v.Controller.AttachmentTask(func() app.Update {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: "添加附件", Multiple: true, Message: message})
		return func(_ *app.Model) {
			if err != nil {
				v.Model.Error = err.Error()
				return
			}
			if v.attachmentPreparationKey(key) == token && v.Model.WorkspaceID == workspace && v.Model.WorkspaceConnection(workspace) == connection {
				v.addAttachmentFiles(key, paths)
			}
		}
	})
}
func (v *View) addAttachmentFiles(key string, paths []string) {
	if v.Controller == nil || v.StatePath == "" || len(paths) == 0 {
		return
	}
	store := v.staging()
	token := v.attachmentPreparationKey(key)
	workspace := v.Model.WorkspaceID
	local := v.Model.WorkspaceConnection(workspace) == "local"
	device := v.referenceDeviceID()
	pathUploads := v.Model.WorkerMinor >= 47 && v.Model.RunReadiness().Capabilities.PathAttachments && device != ""
	if v.attachmentPreparing == nil {
		v.attachmentPreparing = map[string]int{}
	}
	v.attachmentPreparing[token]++
	v.Controller.AttachmentTask(func() app.Update {
		var added []app.DraftAttachment
		var pathReferences []string
		var problems []string
		for _, path := range paths {
			file, err := os.Open(path)
			var data []byte
			if err == nil {
				info, e := file.Stat()
				if e != nil {
					err = e
				} else if !info.Mode().IsRegular() {
					err = fmt.Errorf("不支持目录")
				} else {
					data, err = io.ReadAll(io.LimitReader(file, (8<<20)+1))
				}
				file.Close()
			}
			var a domain.Attachment
			if err == nil {
				a, err = store.Save(filepath.Base(path), data)
			}
			if errors.Is(err, attachments.ErrUnsupportedType) {
				if local {
					absolute, pathErr := filepath.Abs(path)
					if pathErr == nil {
						pathReferences = append(pathReferences, strconv.Quote(absolute))
						continue
					}
					err = pathErr
				} else if pathUploads {
					a, err = store.SavePathResource(filepath.Base(path), data)
				} else {
					err = errors.New("当前执行服务或 Agent 不支持远程路径引用，请升级后重试")
				}
			}
			if err != nil {
				problems = append(problems, filepath.Base(path)+"："+err.Error())
				continue
			}
			draft := app.DraftAttachment{Attachment: a}
			if a.Kind == domain.PathAttachmentResource {
				draft.WorkspaceID, draft.DeviceID = workspace, device
			}
			added = append(added, draft)
		}
		return func(_ *app.Model) {
			v.attachmentPreparing[token]--
			if v.attachmentPreparationKey(key) != token {
				return
			}
			if len(pathReferences) > 0 && v.Model.WorkspaceID == workspace && v.Model.WorkspaceConnection(workspace) == "local" {
				if err := v.appendAttachmentPaths(key, pathReferences); err != nil {
					problems = append(problems, err.Error())
				}
			}
			if len(added) > 0 {
				added = slices.DeleteFunc(added, func(a app.DraftAttachment) bool {
					return a.Attachment.Kind == domain.PathAttachmentResource && (v.Model.WorkspaceID != workspace || v.referenceDeviceID() != device)
				})
				for i := range added {
					if added[i].Attachment.Kind == domain.PathAttachmentResource {
						added[i].UploadApproved = v.persistenceModel().RemotePathUploads[device]
					}
				}
				if len(added) > 0 {
					v.appendAttachments(key, added)
				}
			}
			if len(problems) > 0 {
				v.Model.Error = strings.Join(problems, "\n")
			}
		}
	})
}

func (v *View) appendAttachmentPaths(key string, paths []string) error {
	var binding *composerDocument
	for _, candidate := range v.composerDocuments {
		if candidate.key == key && candidate.editToken == v.Model.ActiveQueueEdit(strings.TrimPrefix(key, "session:")).Token && candidate.last.equal(v.composerContent(key)) {
			binding = candidate
			break
		}
	}
	text := v.Model.Drafts[key]
	if binding != nil && binding.departed != "" && !binding.departedEdited {
		text = ""
	}
	addition := strings.Join(paths, "\n")
	if text != "" && !strings.HasSuffix(text, "\n") {
		addition = "\n" + addition
	}
	if err := (domain.Submission{Text: text + addition}).ValidateContent(); err != nil {
		return err
	}
	// Keep insertion in the native document's undo history when it is mounted.
	if binding != nil {
		end := binding.doc.Text().Len()
		binding.doc.Edit(func(e *richtext.Edit) {
			e.ReplaceString(end, end, addition, richtext.Attributes{})
		})
		v.publishComposer(key, binding)
		return nil
	}
	v.Model.Drafts[key] = text + addition
	return nil
}
func validateAddedAttachments(text string, current, added []app.DraftAttachment) error {
	refs := []domain.Attachment{}
	for _, a := range current {
		refs = append(refs, a.Attachment)
	}
	for _, a := range added {
		refs = append(refs, a.Attachment)
	}
	return (domain.Submission{Text: text, Attachments: refs}).ValidateContent()
}
func (v *View) appendAttachments(key string, added []app.DraftAttachment) {
	m := v.Model
	text, files := m.Drafts[key], m.Attachments[key]
	b := v.composerDocuments[key]
	startsNextDraft := false
	if b != nil && b.departed != "" && !b.departedEdited {
		_, startsNextDraft = m.Pending[b.departed]
		if startsNextDraft {
			text, files = "", v.composerAttachments(key, b)
		}
	}
	if err := validateAddedAttachments(text, files, added); err != nil {
		m.Error = err.Error()
		return
	}
	if startsNextDraft {
		// The pending operation still owns the outgoing input and references.
		m.Drafts[key], m.DraftSkills[key] = "", nil
		b.departedEdited = true
	}
	m.Attachments[key] = append(files, added...)
}

var (
	clipboardReadFiles = func() ([]string, error) { return mygo.Clipboard.ReadFiles() }
	clipboardReadImage = func() []byte { return mygo.Clipboard.ReadImage() }
)

func (v *View) pasteAttachments(key, text string) bool {
	plain := v.pastePlainOnce
	v.pastePlainOnce = false
	if v.Controller == nil || v.StatePath == "" {
		return false
	}
	if !plain {
		if files, err := clipboardReadFiles(); err == nil && len(files) > 0 {
			v.addAttachmentFiles(key, files)
			return true
		}
	}
	if text != "" {
		if plain || !domain.IsLargeClipboardText(text) {
			return false
		}
		store := v.staging()
		token := v.attachmentPreparationKey(key)
		if v.attachmentPreparing == nil {
			v.attachmentPreparing = map[string]int{}
		}
		v.attachmentPreparing[token]++
		payload := []byte(text)
		v.Controller.AttachmentTask(func() app.Update {
			a, err := store.Save("粘贴文本.txt", payload)
			return func(m *app.Model) {
				v.attachmentPreparing[token]--
				if v.attachmentPreparationKey(key) != token {
					return
				}
				if err != nil {
					m.Error = err.Error()
					return
				}
				v.appendAttachments(key, []app.DraftAttachment{{Attachment: a}})
			}
		})
		return true
	}
	data := clipboardReadImage()
	if len(data) == 0 {
		return false
	}
	store := v.staging()
	token := v.attachmentPreparationKey(key)
	if v.attachmentPreparing == nil {
		v.attachmentPreparing = map[string]int{}
	}
	v.attachmentPreparing[token]++
	v.Controller.AttachmentTask(func() app.Update {
		a, err := store.Save("粘贴图片.png", data)
		return func(m *app.Model) {
			v.attachmentPreparing[token]--
			if v.attachmentPreparationKey(key) != token {
				return
			}
			if err != nil {
				m.Error = err.Error()
				return
			}
			v.appendAttachments(key, []app.DraftAttachment{{Attachment: a}})
		}
	})
	return true
}
func (v *View) uploadDraft(key string, index int) {
	m := v.Model
	if v.Controller == nil || v.StatePath == "" || !m.Connected || m.WorkerMinor < 6 {
		return
	}
	if v.attachmentUploading == nil {
		v.attachmentUploading = map[string]bool{}
	}
	draft := m.Attachments[key][index]
	if draft.Attachment.Kind == domain.PathAttachmentResource {
		return // Path resources have their own consent and fixed owner.
	}
	workspace := m.WorkspaceID
	target, err := m.AttachmentTarget(v.Controller.Directory, workspace)
	if err != nil {
		return
	}
	token := target.DeviceID + ":" + workspace + ":" + draft.Attachment.ID
	if v.attachmentUploading[token] || (draft.Error != "" && draft.WorkspaceID == workspace && draft.DeviceID == target.DeviceID) {
		return
	}
	v.attachmentUploading[token] = true
	draft.Ready = false
	draft.Error = ""
	draft.WorkspaceID = workspace
	draft.DeviceID = target.DeviceID
	m.Attachments[key][index] = draft
	store := v.staging()
	v.Controller.AttachmentTask(func() app.Update {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		err := target.Upload(ctx, store, draft.Attachment)
		return func(m *app.Model) {
			delete(v.attachmentUploading, token)
			for i, a := range m.Attachments[key] {
				if a.Attachment.ID == draft.Attachment.ID && a.WorkspaceID == workspace && a.DeviceID == target.DeviceID {
					a.Ready = err == nil
					a.DeviceID = target.DeviceID
					a.WorkspaceID = workspace
					a.Error = ""
					if err != nil {
						a.Error = err.Error()
					}
					m.Attachments[key][i] = a
				}
			}
		}
	})
}
func (v *View) draftAttachmentStrip(t *n.Theme) float32 {
	return v.draftAttachmentStripFor(t, v.Model.DraftKey(), 4)
}
func (v *View) draftAttachmentStripReactive(t *n.Theme, key string, gap float32) func() float32 {
	return v.draftAttachmentStripForReactive(t, key, gap)
}
func (v *View) draftAttachmentStripFor(t *n.Theme, key string, gap float32) float32 {
	fn := v.draftAttachmentStripForReactive(t, key, gap)
	return n.Untrack(fn)
}
func (v *View) draftAttachmentStripForReactive(t *n.Theme, key string, gap float32) func() float32 {
	sig := v.signals()
	currentDrafts := func() ([]app.DraftAttachment, int, bool) {
		drafts := v.composerAttachments(key, v.composerDocuments[key])
		regular := 0
		for _, a := range drafts {
			if !a.Attachment.InlineReference() {
				regular++
			}
		}
		preparing := v.attachmentPreparing[v.attachmentPreparationKey(key)] > 0 && (v.fileMention == nil || v.fileMention.key != key || v.fileMention.phase != mentionCapturing)
		return drafts, regular, preparing
	}
	initDrafts, initRegular, initPreparing := currentDrafts()
	initTarget := float32(0)
	if initRegular > 0 || initPreparing {
		initTarget = 1
	}
	initContentTarget := float32(0)
	if initRegular > 0 {
		initContentTarget = 1
	}
	presenceAnim := n.NewAnimated(initTarget, n.Animation{Duration: 360 * time.Millisecond, Ease: composerDescentEase})
	contentOpacity := n.NewAnimated(initContentTarget, motionAnimation(180*time.Millisecond))
	retained := n.NewSignalFunc(slices.Clone(initDrafts), func(_, _ []app.DraftAttachment) bool { return false })

	triggerUploads := func(drafts []app.DraftAttachment, regular int) {
		if regular == 0 {
			return
		}
		m := v.Model
		for i, a := range drafts {
			if a.Attachment.InlineReference() {
				continue
			}
			ready := a.Ready && a.WorkspaceID == m.WorkspaceID
			if target, err := m.AttachmentTarget(v.ControllerDirectory(), m.WorkspaceID); err == nil {
				ready = ready && a.DeviceID == target.DeviceID
			}
			if !ready {
				v.uploadDraft(key, i)
			}
		}
	}
	triggerUploads(initDrafts, initRegular)

	n.Watch(sig.composerRev.Get, func(_, _ uint64) {
		drafts, regular, preparing := currentDrafts()
		target := float32(0)
		if regular > 0 || preparing {
			target = 1
		}
		presenceAnim.Animate(target, n.Animation{Duration: 360 * time.Millisecond, Ease: composerDescentEase})
		ct := float32(0)
		if regular > 0 {
			ct = 1
		}
		contentOpacity.Animate(ct, motionAnimation(180*time.Millisecond))
		if regular > 0 {
			retained.Set(slices.Clone(drafts))
			triggerUploads(drafts, regular)
		}
	})
	n.Watch(func() bool { return presenceAnim.Settled() && presenceAnim.Get() <= 0.001 }, func(empty, _ bool) {
		if empty {
			_, regular, _ := currentDrafts()
			if regular == 0 && len(retained.Peek()) > 0 {
				retained.Set(nil)
			}
		}
	})

	inactive := func() bool {
		_ = sig.composerRev.Get()
		_, regular, preparing := currentDrafts()
		return regular == 0 && !preparing
	}
	strip := n.ScrollView().Key("draft-attachments:"+key).
		Hidden(func() bool { return presenceAnim.Get() <= 0.001 }).
		IgnoreInput(inactive).
		AccessHidden(inactive).
		Style(
			s.Direction(s.Horizontal),
			s.Overflow(s.ScrollX),
			s.Width(s.Fill),
			s.Margin(0, 9, 0, 9),
			s.MarginBottom(func() float32 { return -gap * (1 - presenceAnim.Get()) }),
			s.Height(func() s.Length { return s.Px(76 * presenceAnim.Get()) }),
		)

	strip.Children(func() {
		n.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			regularIDs := func() []string {
				_ = sig.composerRev.Get()
				drafts, regular, _ := currentDrafts()
				list := drafts
				if regular == 0 {
					if presenceAnim.Get() <= 0.001 {
						return nil
					}
					list = retained.Get()
				}
				var ids []string
				for _, a := range list {
					if !a.Attachment.InlineReference() {
						ids = append(ids, a.Attachment.ID)
					}
				}
				return ids
			}

			n.For(regularIDs, func(id string) string { return id }, func(attID string) {
				draftOf := func() (app.DraftAttachment, int) {
					_ = sig.composerRev.Get()
					drafts, regular, _ := currentDrafts()
					list := drafts
					if regular == 0 {
						list = retained.Get()
					}
					for i, a := range list {
						if a.Attachment.ID == attID {
							return a, i
						}
					}
					return app.DraftAttachment{}, -1
				}
				initDraft, _ := draftOf()
				labelOf := func() string {
					a, _ := draftOf()
					m := v.Model
					ready := a.Ready && a.WorkspaceID == m.WorkspaceID
					if target, err := m.AttachmentTarget(v.ControllerDirectory(), m.WorkspaceID); err == nil {
						ready = ready && a.DeviceID == target.DeviceID
					}
					if a.Error != "" {
						return "上传失败"
					}
					if !ready {
						return "准备中…"
					}
					return attachmentSize(a.Attachment.Size)
				}
				tile := n.Column().Key(attID).Style(
					s.Width(136),
					s.Height(64),
					s.Radius(8),
					s.Background(colorCodeSurface),
					s.BorderWidth(1),
					s.BorderColor(s.Palette.Border),
					s.Opacity(contentOpacity.Get),
					s.Enter(s.Opacity(0)),
					s.Exit(s.Opacity(0)),
					n.Animate(&n.Transition{Animation: motionAnimation(180 * time.Millisecond), Position: true, Opacity: true, Colors: true}),
				)
				tile.Children(func() {
					var thumbEl n.Element
					tooltip := initDraft.Attachment.Name
					if initDraft.Attachment.Name == "粘贴文本.txt" {
						tooltip = "粘贴文本.txt（按 Cmd+Shift+V 可直接粘贴纯文本）"
					}
					var button n.Element
					button = control().Ref(&button).Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(7)).
						Label("预览附件：" + initDraft.Attachment.Name).
						Tooltip(tooltip).
						Children(func() {
							thumbEl = v.draftAttachmentContentsDyn(t, initDraft.Attachment, v.Model.WorkspaceID, labelOf)
						})
					button.OnClick(func() {
						a, _ := draftOf()
						curLabel := labelOf()
						var source n.Rect
						if thumbEl.Valid() {
							source = thumbEl.Bounds()
						}
						origin := attachmentPreviewOrigin{Radius: 5}
						if !strings.HasPrefix(a.Attachment.MIME, "image/") {
							source = button.Bounds()
							theme, attachment, workspace := *t, a.Attachment, v.Model.WorkspaceID
							origin = attachmentPreviewOrigin{Surface: codeSurface(t), Radius: 8, BorderWidth: 1, Content: func() {
								n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(7)).Children(func() { v.draftAttachmentContents(&theme, attachment, workspace, curLabel) })
								n.Column().Style(s.Position(s.Absolute), s.Right(1), s.Top(1), s.Width(18), s.Height(18), s.Radius(9), s.Background(colorRaised), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
									n.Icon(queueRemoveIcon).Style(s.Width(cornerIconSize), s.Height(cornerIconSize), s.TextColor(s.Palette.TextMuted))
								})
							}}
						}
						v.openAttachment(a.Attachment, v.Model.WorkspaceID, source, origin)
					})
					control(9).Style(s.Position(s.Absolute), s.Right(1), s.Top(1), s.Width(18), s.Height(18), s.Radius(9), s.Background(colorRaised), s.TextColor(s.Palette.TextMuted)).
						Label("移除附件：" + initDraft.Attachment.Name).
						Tooltip("移除附件：" + initDraft.Attachment.Name).
						Children(func() { n.Icon(queueRemoveIcon).Style(s.Width(cornerIconSize), s.Height(cornerIconSize)) }).
						OnClick(func() {
							var kept []app.DraftAttachment
							for _, a := range v.Model.Attachments[key] {
								if a.Attachment.ID != attID {
									kept = append(kept, a)
								}
							}
							v.Model.Attachments[key] = kept
							v.bump(sig.composerRev)
						})
					if strings.HasPrefix(initDraft.Attachment.MIME, "image/") {
						annotateLabel := func() string {
							_ = sig.overlayRev.Get()
							_ = sig.composerRev.Get()
							if v.imageMarkups != nil && v.imageMarkups[attID] != nil {
								return "继续编辑标注：" + initDraft.Attachment.Name
							}
							return "标注图片：" + initDraft.Attachment.Name
						}
						control(9).Style(s.Position(s.Absolute), s.Right(21), s.Top(1), s.Width(18), s.Height(18), s.Radius(9), s.Background(colorRaised), s.TextColor(s.Palette.TextMuted)).
							Label(annotateLabel).
							Tooltip(annotateLabel).
							Children(func() { n.Icon(markupAnnotateIcon).Style(s.Width(cornerIconSize), s.Height(cornerIconSize)) }).
							OnClick(func() {
								a, _ := draftOf()
								v.openImageMarkupEditor(key, a.Attachment)
							})
					}
				})
				n.Show(func() bool {
					a, _ := draftOf()
					return a.Error != ""
				}, func() {
					ghost("重试").Style(s.FontSize(11)).
						Tooltip(func() string {
							a, _ := draftOf()
							return a.Error
						}).
						OnClick(func() {
							for idx, item := range v.Model.Attachments[key] {
								if item.Attachment.ID == attID {
									item.Error = ""
									v.Model.Attachments[key][idx] = item
									v.uploadDraft(key, idx)
									break
								}
							}
							v.bump(sig.composerRev)
						})
				})
			})
			n.Show(func() bool {
				_ = sig.composerRev.Get()
				_, _, preparing := currentDrafts()
				return preparing
			}, func() {
				n.Text("准备附件…").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
		})
	})
	return func() float32 { return (76 + gap) * presenceAnim.Get() }
}

func (v *View) draftAttachmentContents(t *n.Theme, a domain.Attachment, workspace, label string) n.Element {
	return v.draftAttachmentContentsDyn(t, a, workspace, func() string { return label })
}

func (v *View) draftAttachmentContentsDyn(t *n.Theme, a domain.Attachment, workspace string, label func() string) n.Element {
	var thumbnail n.Element
	n.Row().Style(s.Width(s.Fill), s.Gap(7), s.Align(s.Center)).Children(func() {
		thumbnail = v.attachmentThumbnail(t, a, workspace, 36)
		n.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			n.Text(a.Name).Style(s.SingleLine(true), s.Ellipsis("…"), s.FontSize(12))
			n.Text(label).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		})
	})
	return thumbnail
}
func attachmentSize(size int64) string {
	if size < 1024 {
		return fmt.Sprintf("%d B", size)
	}
	if size < 1<<20 {
		return fmt.Sprintf("%.0f KiB", float64(size)/1024)
	}
	return fmt.Sprintf("%.1f MiB", float64(size)/(1<<20))
}

var attachmentDecodeSlots = make(chan struct{}, 2)

func decodeAttachmentImage(path string, maximum int) (n.ImageSource, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return decodeAttachmentBitmap(f, maximum)
}

// Only full previews decode animation. Keep a separate poster for the
// thumbnail transition and use the same verified bytes for both.
func decodePreviewImage(data []byte, mime string) (n.ImageSource, n.VideoDecoder, error) {
	poster, err := decodeAttachmentBitmap(bytes.NewReader(data), 1600)
	if err != nil || mime != "image/gif" {
		return poster, nil, err
	}
	animation, err := previewGIF(data)
	return poster, animation, err
}

func decodeAttachmentBitmap(f io.ReadSeeker, maximum int) (n.ImageSource, error) {
	attachmentDecodeSlots <- struct{}{}
	defer func() { <-attachmentDecodeSlots }()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 40_000_000 {
		return nil, fmt.Errorf("图片尺寸超出限制")
	}
	if _, err = f.Seek(0, 0); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	scale := min(1, float64(maximum)/float64(max(b.Dx(), b.Dy())))
	small := image.NewNRGBA(image.Rect(0, 0, max(1, int(float64(b.Dx())*scale)), max(1, int(float64(b.Dy())*scale))))
	draw.ApproxBiLinear.Scale(small, small.Bounds(), img, b, draw.Over, nil)
	return n.NewBitmap(small), nil
}
func (v *View) attachmentThumbnail(t *n.Theme, a domain.Attachment, workspace string, size float32) n.Element {
	if !strings.HasPrefix(a.MIME, "image/") {
		return n.Column().Style(s.Width(size), s.Height(size), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			n.Icon(fileAttachmentIcon).Style(s.Width(22), s.Height(22), s.TextColor(s.Palette.TextMuted))
		})
	}
	sig := v.signals()
	cached := v.loadAttachmentImage(a, workspace, 256)
	var thumbnail n.Element
	thumbnail = n.Column().Ref(&thumbnail).Key("thumbnail:"+a.ID).Style(s.Width(size), s.Height(size), s.Radius(5), s.Overflow(s.Clip), s.Background(s.Palette.Border.Alpha(.35)))
	return thumbnail.Children(func() {
		imageOf := func() n.ImageSource {
			_ = sig.composerRev.Get()
			_ = sig.overlayRev.Get()
			if cached != nil {
				cached.Used = v.replyFrame
				return cached.Image
			}
			return nil
		}
		n.Show(func() bool { return imageOf() != nil }, func() {
			n.Image(imageOf).Fit(n.Cover).Key("loaded-image").Style(
				s.Width(size),
				s.Height(size),
				s.Radius(5),
				fadeStyle(160*time.Millisecond),
				n.LiveOpacity(func() float32 {
					_ = sig.overlayRev.Get()
					if thumbnail.Valid() && v.previewOwnsThumbnail(a.ID, thumbnail.Bounds()) {
						return 0
					}
					return 1
				}),
			)
		})
	})
}

// Keep the source node mounted, but let the opaque moving image own its ink.
// Match the clicked box too: the same attachment can occur elsewhere on screen.
func (v *View) previewOwnsThumbnail(id string, source n.Rect) bool {
	c := n.TryCurrent()
	if c == nil {
		c = v.uiContext()
	}
	reduce := v.reduceMotion
	if c != nil {
		reduce = c.Preferences().ReduceMotion
	}
	p := v.attachmentPreview
	return p != nil && p.visible() && p.Attachment.ID == id && p.Image != nil &&
		!reduce && p.Source.W > 0 && p.Source.H > 0 && p.Source == source &&
		(p.Origin == nil || p.Origin.Content == nil)
}

func (v *View) loadAttachmentImage(a domain.Attachment, workspace string, maximum int) *attachmentImage {
	if v.attachmentImages == nil {
		v.attachmentImages = map[string]*attachmentImage{}
	}
	cached := v.attachmentImages[a.ID]
	if cached == nil && v.Controller != nil && v.StatePath != "" {
		if len(v.attachmentImages) >= 32 {
			old := ""
			var oldest uint64 = ^uint64(0)
			for id, e := range v.attachmentImages {
				if e.phase != attachmentImageLoading && e.Used < oldest {
					old, oldest = id, e.Used
				}
			}
			if old != "" {
				delete(v.attachmentImages, old)
			} else {
				return nil
			}
		}
		cached = &attachmentImage{phase: attachmentImageLoading}
		v.attachmentImages[a.ID] = cached
		target, err := v.Model.AttachmentTarget(v.Controller.Directory, workspace)
		store := v.staging()
		cache := v.displayCache()
		entry := cached
		v.Controller.AttachmentTask(func() app.Update {
			var img n.ImageSource
			if err == nil {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				err = cache.Read(ctx, target, store, a, func(path string) error {
					var e error
					img, e = decodeAttachmentImage(path, maximum)
					return e
				})
			}
			return func(*app.Model) {
				entry.phase = attachmentImageReady
				entry.Image = img
				if err != nil {
					entry.Error = err.Error()
					entry.phase = attachmentImageFailed
				}
			}
		})
	}
	return cached
}
func (v *View) openAttachment(a domain.Attachment, workspace string, source n.Rect, origin ...attachmentPreviewOrigin) {
	if v.Controller == nil || v.StatePath == "" {
		return
	}
	if v.attachmentPreview != nil {
		v.attachmentPreview.releaseMarkdown()
	}
	p := &attachmentPreview{Attachment: a, WorkspaceID: workspace, SourceSessionID: v.Model.SessionID, SourceEpoch: v.Model.ConnectionEpoch, presence: previewOpening, Loading: true, Source: source}
	if len(origin) > 0 {
		snapshot := origin[0]
		p.Origin = &snapshot
	}
	if cached := v.attachmentImages[a.ID]; cached != nil {
		p.Image = cached.Image
		p.Thumbnail = cached.Image
	}
	v.attachmentPreview = p
	v.bump(v.signals().overlayRev)
	if a.Kind == domain.PathAttachmentResource {
		p.Loading = false
		device := "远程设备"
		if target, err := v.Model.AttachmentTarget(v.ControllerDirectory(), workspace); err == nil {
			device = v.remoteDeviceName(target.DeviceID)
		}
		p.Text = remoteUploadMetadata(device, a)
		v.bump(v.signals().overlayRev)
		return
	}
	target, err := v.Model.AttachmentTarget(v.Controller.Directory, workspace)
	store := v.staging()
	cache := v.displayCache()
	v.Controller.AttachmentTask(func() app.Update {
		var img n.ImageSource
		var animation n.VideoDecoder
		var text string
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			err = cache.Read(ctx, target, store, a, func(path string) error {
				data, e := os.ReadFile(path)
				if e != nil {
					return e
				}
				if strings.HasPrefix(a.MIME, "image/") {
					img, animation, e = decodePreviewImage(data, a.MIME)
				} else {
					text = string(data)
				}
				return e
			})
		}
		return func(*app.Model) {
			if v.attachmentPreview != p || !p.open() {
				return
			}
			p.Loading = false
			p.gif = animation
			p.LoadedImage = img
			p.Text = text
			if err != nil {
				p.Error = err.Error()
			}
			v.bump(v.signals().overlayRev)
		}
	})
}
func (v *View) attachmentDialog(t *n.Theme) {
	c := n.Current()
	sig := v.signals()

	type attachmentPreviewKey struct {
		visible       bool
		id            string
		localPath     string
		sourceSession string
		sourceEpoch   string
		name          string
		kind          string
		mime          string
	}
	n.DynamicOn(func() attachmentPreviewKey {
		_ = sig.overlayRev.Get()
		_ = sig.activeSessionID.Get()
		_ = sig.composerRev.Get()
		p := v.attachmentPreview
		if p == nil || !p.visible() {
			return attachmentPreviewKey{}
		}
		if (p.LocalPath != "" || p.SourceSessionID != "" || p.SourceEpoch != "") &&
			(v.Model.SessionID != p.SourceSessionID || v.Model.ConnectionEpoch != p.SourceEpoch || v.parent != nil && v.parent.Model.SecondarySessionID != p.SourceSessionID) {
			p.releaseMarkdown()
			p.presence = previewHidden
			return attachmentPreviewKey{}
		}
		return attachmentPreviewKey{
			visible:       true,
			id:            p.Attachment.ID,
			localPath:     p.LocalPath,
			sourceSession: p.SourceSessionID,
			sourceEpoch:   p.SourceEpoch,
			name:          p.Attachment.Name,
			kind:          string(p.Attachment.Kind),
			mime:          p.Attachment.MIME,
		}
	}, func(key attachmentPreviewKey) {
		if !key.visible {
			return
		}
		p := v.attachmentPreview
		if p == nil {
			return
		}
		cur := func() *attachmentPreview {
			if v.attachmentPreview != nil {
				return v.attachmentPreview
			}
			return p
		}
		isImage := strings.HasPrefix(p.Attachment.MIME, "image/")
		isMarkdown := p.isMarkdown()
		reduce := n.Untrack(c.Preferences).ReduceMotion
		hasSource := p.Source.W > 0 && p.Source.H > 0
		cardMorph := !reduce && hasSource && p.Origin != nil && p.Origin.Content != nil
		morph := isImage && !reduce && hasSource && !cardMorph

		openSig := n.NewSignal(true)
		imageViewRev := n.NewSignal(uint64(0))
		naturalHeightSig := n.NewSignal(p.NaturalHeight)

		closePreview := func() {
			cp := cur()
			cp.close()
			if reduce {
				cp.presence = previewHidden
				cp.releaseMarkdown()
				openSig.Set(false)
			}
			v.bump(sig.overlayRev)
		}
		onCloseFn := func() {
			cp := cur()
			if reduce {
				cp.presence = previewHidden
				cp.releaseMarkdown()
				openSig.Set(false)
			}
			v.bump(sig.overlayRev)
		}
		p.onClose = onCloseFn
		n.OnCleanup(func() {
			p.onClose = nil
			p.gif = nil
		})

		n.Watch(openSig.Get, func(on, was bool) {
			if was && !on {
				cp := cur()
				cp.close()
				if reduce || (isImage && !morph && !cardMorph) {
					cp.presence = previewHidden
					cp.releaseMarkdown()
				} else {
					openSig.Set(true)
				}
				v.bump(sig.overlayRev)
			}
		})

		const contentGap, panelChrome = float32(12), float32(30)

		panelWidthOf := func() float32 {
			w := c.Size().Get().Width
			if cur().Attachment.Kind == domain.PathAttachmentResource {
				return min(float32(440), w-48)
			}
			return min(float32(840), w-48)
		}
		fileHeightOf := func() float32 {
			_ = sig.overlayRev.Get()
			h := c.Size().Get().Height
			if isMarkdown {
				return min(float32(688), h-96) - 70
			}
			return min(min(float32(580), h-160), max(float32(120), float32(strings.Count(cur().Text, "\n")+1)*18+16))
		}
		targetPanelHeight := func() float32 {
			_ = sig.overlayRev.Get()
			cp := cur()
			h := c.Size().Get().Height
			ph := float32(86)
			imageAvailable := cp.Loading || cp.Image != nil || cp.LoadedImage != nil
			if isImage && imageAvailable {
				ph = min(580, h-160) + toolbarActionSize + contentGap + panelChrome
			}
			if !isImage && !cp.Loading && cp.Error == "" {
				ph = fileHeightOf() + 66
			}
			if nh := naturalHeightSig.Get(); nh > 0 {
				ph = nh + panelChrome
			}
			return ph
		}

		panelHeightAnim := n.NewAnimated(targetPanelHeight(), motionAnimation(180*time.Millisecond))
		n.Watch(targetPanelHeight, func(h, _ float32) {
			panelHeightAnim.Animate(h, motionAnimation(180*time.Millisecond))
		})

		openAnim := motionAnimation(280 * time.Millisecond)
		openAnim.Ease = composerDescentEase
		initProgress := float32(1)
		if !p.motionReady() && !reduce {
			initProgress = 0
			p.measured()
		}
		progressAnim := n.NewAnimated(initProgress, openAnim)
		if p.open() && initProgress == 0 {
			progressAnim.Animate(1, openAnim)
		}

		n.Watch(sig.overlayRev.Get, func(_, _ uint64) {
			cp := cur()
			if cp.onClose == nil {
				cp.onClose = onCloseFn
			}
			if cp.open() {
				progressAnim.Animate(1, openAnim)
			} else {
				progressAnim.Animate(0, openAnim)
			}
		})

		n.Watch(func() float32 { return progressAnim.Get() }, func(prog, _ float32) {
			cp := cur()
			if cp.open() && prog >= 0.999 && cp.LoadedImage != nil {
				cp.Image = cp.LoadedImage
				cp.LoadedImage = nil
				v.bump(sig.overlayRev)
			}
			if !cp.open() && progressAnim.Settled() && prog <= 0.001 {
				cp.presence = previewHidden
				if cp.Thumbnail != nil {
					cp.Image = cp.Thumbnail
				}
				cp.releaseMarkdown()
				openSig.Set(false)
				v.bump(sig.overlayRev)
			}
		})

		n.DialogBase(openSig, func(backdrop, panel n.Element) {
			backdrop.Style(
				s.Background(func() s.Color {
					if reduce {
						return s.RGBA(0, 0, 0, dialogBackdropOpacity)
					}
					return s.RGBA(0, 0, 0, dialogBackdropOpacity*progressAnim.Get())
				}),
			)
			if reduce {
				backdrop.Style(fadeStyle(60 * time.Millisecond))
			}

			dialogSurface(panel, t).Key("attachment-preview:"+p.Attachment.ID).
				IgnoreInput(func() bool {
					_ = sig.overlayRev.Get()
					return !cur().open() || (isImage && !reduce && hasSource && progressAnim.Get() < 1)
				}).
				Style(
					s.Width(func() s.Length {
						pw := panelWidthOf()
						if cardMorph {
							prog := progressAnim.Get()
							return s.Px(p.Source.W + (pw-p.Source.W)*prog)
						}
						return s.Px(pw)
					}),
					s.Height(func() s.Length {
						ph := panelHeightAnim.Get()
						if cardMorph {
							prog := progressAnim.Get()
							return s.Px(p.Source.H + (ph-p.Source.H)*prog)
						}
						return s.Px(ph)
					}),
					s.MaxHeight(func() s.Length { return s.Px(c.Size().Get().Height - 64) }),
					s.Padding(func() float32 {
						if cardMorph {
							return 0
						}
						return 14
					}),
					s.Overflow(s.Clip),
					s.Shadow(func() s.BoxShadow {
						return s.BoxShadow{X: 0, Y: 8, Blur: 28, Spread: 0, Color: s.RGBA(0, 0, 0, dialogBackdropOpacity*progressAnim.Get())}
					}),
					s.Opacity(func() float32 {
						if morph || (!isImage && !reduce && !hasSource) {
							return progressAnim.Get()
						}
						return 1
					}),
					s.X(func() float32 {
						if reduce || !hasSource {
							return 0
						}
						return (p.Source.X + p.Source.W/2 - c.Size().Get().Width/2) * (1 - progressAnim.Get())
					}),
					s.Y(func() float32 {
						if reduce || !hasSource {
							return 0
						}
						return (p.Source.Y + p.Source.H/2 - c.Size().Get().Height/2) * (1 - progressAnim.Get())
					}),
					s.ScaleX(func() float32 {
						if reduce || !hasSource || cardMorph {
							return 1
						}
						pw := max(1, panelWidthOf())
						prog := progressAnim.Get()
						return p.Source.W/pw + (1-p.Source.W/pw)*prog
					}),
					s.ScaleY(func() float32 {
						if reduce || !hasSource || cardMorph {
							return 1
						}
						ph := max(1, panelHeightAnim.Get())
						prog := progressAnim.Get()
						return p.Source.H/ph + (1-p.Source.H/ph)*prog
					}),
				).Label("附件预览")

			if cardMorph {
				panel.Style(
					s.Background(func() s.Color {
						return p.Origin.Surface.Mix(raised(c.Theme()), progressAnim.Get())
					}),
					s.Radius(func() float32 {
						prog := progressAnim.Get()
						return p.Origin.Radius + (compactDialogRadius-p.Origin.Radius)*prog
					}),
					s.BorderWidth(func() float32 {
						prog := progressAnim.Get()
						return p.Origin.BorderWidth + (compactDialogBorder-p.Origin.BorderWidth)*prog
					}),
				)
			}

			if isImage {
				var bounds n.Rect
				panel.DrawOver(func(_ *n.Painter, _ n.Rect) { bounds = panel.Bounds() })
				root := v.splitRoot()
				root.setImagePreviewScroll(func(ev n.ScrollEvent) bool {
					if ev.Mods != n.Cmd || ev.DY == 0 || !bounds.Contains(n.Point{X: ev.X, Y: ev.Y}) {
						return false
					}
					if p.open() && progressAnim.Peek() >= 0.999 && (p.Image != nil || p.LoadedImage != nil) && !ev.Momentum {
						p.imageView.scroll(ev.DY)
						imageViewRev.Set(imageViewRev.Peek() + 1)
					}
					return true
				})
				n.OnCleanup(func() {
					root.setImagePreviewScroll(nil)
				})
			}

			previewImageOf := func() n.ImageSource {
				_ = sig.overlayRev.Get()
				cp := cur()
				if cp.Image != nil {
					return cp.Image
				}
				return cp.LoadedImage
			}

			// Keep the static poster for the thumbnail transition. The player
			// exists only while the full-size preview is on screen.
			playingGIF := func() bool {
				sig.overlayRev.Get()
				cp := cur()
				return cp.gif != nil && cp.open() && progressAnim.Get() >= .999
			}

			var imageSlot n.Element
			panel.Children(func() {
				if cardMorph {
					n.Show(func() bool { return progressAnim.Get() < 0.999 }, func() {
						n.Column().Key("preview-compact").Style(
							s.Position(s.Absolute), s.Left(0), s.Top(0),
							s.Width(p.Source.W), s.Height(p.Source.H),
							s.Opacity(func() float32 { return 1 - progressAnim.Get() }),
							s.Overflow(s.Clip),
						).IgnoreInput(true).Label("预览缩略内容").Children(func() { p.Origin.Content() })
					})
				}

				expanded := n.Column().Key("preview-expanded").Style(s.Width(s.Fill))
				if cardMorph {
					expanded.Style(
						s.Position(s.Absolute),
						s.Left(14), s.Top(14),
						s.Width(func() s.Length { return s.Px(panelWidthOf() - 28) }),
						s.Opacity(progressAnim.Get),
					)
				}
				expanded.Children(func() {
					var content n.Element
					content = n.Column().Ref(&content).Key("preview-content").Style(s.Width(s.Fill), s.NoShrink(true), s.Gap(contentGap))
					content.DrawOver(func(_ *n.Painter, r n.Rect) {
						cp := cur()
						if content.Valid() && cp.NaturalHeight != r.H {
							cp.NaturalHeight = r.H
							naturalHeightSig.Set(r.H)
						}
					})
					content.Children(func() {
						n.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
							iconButton(queueRemoveIcon, "关闭附件预览").OnClick(closePreview)
							n.Text(p.Attachment.Name).Style(s.FontSize(13), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…")).TooltipTruncated()
							if isMarkdown {
								cur().markdownTabs()
							}
							if isImage {
								if draftKey, ok := v.isDraftImageAttachment(p.Attachment.ID); ok {
									iconButton(markupAnnotateIcon, "标注图片").OnClick(func() {
										att := cur().Attachment
										closePreview()
										v.openImageMarkupEditor(draftKey, att)
									})
								}
								iconButton(rotatePreviewIcon, "逆时针旋转 90°").
									Disabled(func() bool { return previewImageOf() == nil }).
									OnClick(func() {
										cur().imageView.quarterTurns = (cur().imageView.quarterTurns + 1) % 4
										imageViewRev.Set(imageViewRev.Peek() + 1)
									})
							}
							iconButton(saveAttachmentIcon, "另存到本机").
								Disabled(func() bool {
									_ = sig.overlayRev.Get()
									return cur().Saving
								}).
								OnClick(func() {
									v.saveAttachment(cur())
									v.bump(sig.overlayRev)
								})
						})

						n.Show(func() bool {
							_ = sig.overlayRev.Get()
							return cur().SaveError != ""
						}, func() {
							n.Text(func() string {
								_ = sig.overlayRev.Get()
								return cur().SaveError
							}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
						})

						type bodyMode uint8
						const (
							bodyImage bodyMode = iota
							bodyLoading
							bodyError
							bodyFallbackImage
							bodyPathResource
							bodyMarkdown
							bodySource
						)
						modeOf := func() bodyMode {
							_ = sig.overlayRev.Get()
							cp := cur()
							imageAvailable := cp.Loading || cp.Image != nil || cp.LoadedImage != nil
							switch {
							case isImage && imageAvailable:
								return bodyImage
							case cp.Loading:
								return bodyLoading
							case cp.Error != "":
								return bodyError
							case cp.Image != nil:
								return bodyFallbackImage
							case cp.Attachment.Kind == domain.PathAttachmentResource:
								return bodyPathResource
							case isMarkdown:
								return bodyMarkdown
							default:
								return bodySource
							}
						}
						n.DynamicOn(modeOf, func(mode bodyMode) {
							switch mode {
							case bodyImage:
								imageSlot = n.Column().Ref(&imageSlot).Key("image-slot").Style(
									s.Width(s.Fill),
									s.Height(func() s.Length { return s.Px(min(580, c.Size().Get().Height-160)) }),
								).Children(func() {
									n.Show(playingGIF, func() { cur().playGIF(imageViewRev) })
									if !morph {
										n.Show(func() bool { return previewImageOf() != nil && !playingGIF() }, func() {
											var imgEl n.Element
											imgEl = n.Column().Ref(&imgEl).Key("image").Style(s.Width(s.Fill), s.Height(s.Fill)).
												Role(n.RoleImage).Label("图片预览内容").
												Draw(func(painter *n.Painter, r n.Rect) {
													img := previewImageOf()
													if img == nil {
														return
													}
													cp := cur()
													clip, draw := cp.imageView.geometry(n.Rect{}, r, img, 1)
													cp.imageView.paint(painter, img, clip, draw, 0, 1)
												})
											n.Watch(func() uint64 { return imageViewRev.Get() + sig.overlayRev.Get() }, func(_, _ uint64) {
												if imgEl.Valid() {
													imgEl.Repaint()
												}
											})
										})
										n.Show(func() bool { return previewImageOf() == nil }, func() {
											n.Text("加载中…").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
										})
									}
									n.Show(func() bool {
										_ = sig.overlayRev.Get()
										return cur().Error != ""
									}, func() {
										n.Text(func() string {
											_ = sig.overlayRev.Get()
											return cur().Error
										}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
									})
								})
							case bodyLoading:
								n.Text("加载中…").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
							case bodyError:
								n.Text(func() string {
									_ = sig.overlayRev.Get()
									return cur().Error
								}).Style(s.FontSize(12))
							case bodyFallbackImage:
								n.Image(previewImageOf).Fit(n.Contain).Style(
									s.Width(s.Fill),
									s.Height(func() s.Length { return s.Px(min(580, c.Size().Get().Height-160)) }),
								)
							case bodyPathResource:
								n.Text(func() string {
									_ = sig.overlayRev.Get()
									return cur().Text
								}).Style(s.Width(s.Fill), s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted)).Selectable()
							case bodyMarkdown:
								v.markdownPreviewContent(t, cur(), fileHeightOf())
							case bodySource:
								v.previewSource(t, cur()).Style(s.Height(func() s.Length { return s.Px(fileHeightOf()) }))
							}
						})
					})
				})
			})

			if morph {
				n.Show(func() bool { return previewImageOf() != nil && !playingGIF() }, func() {
					n.Overlay(func() {
						radius := float32(5)
						if p.Origin != nil {
							radius = p.Origin.Radius
						}
						geomOf := func() (n.Rect, n.Rect, n.ImageSource, float32) {
							_ = imageViewRev.Get()
							img := previewImageOf()
							prog := progressAnim.Get()
							sz := c.Size().Get()
							pw, ph := panelWidthOf(), panelHeightAnim.Get()
							var destination n.Rect
							if imageSlot.Valid() {
								destination = imageSlot.LayoutBounds()
							}
							if destination.W <= 0 {
								destination = n.Rect{X: (sz.Width-pw)/2 + 15, Y: (sz.Height-ph)/2 + 55, W: pw - 30, H: min(580, sz.Height-160)}
							}
							clip, draw := p.imageView.geometry(p.Source, destination, img, prog)
							return clip, draw, img, prog
						}
						var morphEl n.Element
						morphEl = n.Column().Ref(&morphEl).Key("preview-image-layer").Style(
							s.Position(s.Absolute),
							s.Left(func() s.Length { clip, _, _, _ := geomOf(); return s.Px(clip.X) }),
							s.Top(func() s.Length { clip, _, _, _ := geomOf(); return s.Px(clip.Y) }),
							s.Width(func() s.Length { clip, _, _, _ := geomOf(); return s.Px(clip.W) }),
							s.Height(func() s.Length { clip, _, _, _ := geomOf(); return s.Px(clip.H) }),
						).IgnoreInput(true).Role(n.RoleImage).Label("图片预览内容").Draw(func(painter *n.Painter, _ n.Rect) {
							clip, draw, img, prog := geomOf()
							if img == nil {
								return
							}
							p.imageView.paint(painter, img, clip, draw, radius*(1-prog), prog)
						})
						n.Watch(func() uint64 { return imageViewRev.Get() + sig.overlayRev.Get() }, func(_, _ uint64) {
							if morphEl.Valid() {
								morphEl.Repaint()
							}
						})
					})
				})
			}
		})
	})
}

func (v *View) ControllerDirectory() string {
	if v.Controller != nil {
		return v.Controller.Directory
	}
	return ""
}

func (v *View) attachmentPreparationKey(key string) string {
	edit := v.Model.ActiveQueueEdit(strings.TrimPrefix(key, "session:"))
	return key + "|" + edit.ID + "|" + edit.Token
}
func (v *View) preparingAttachments(key string) bool {
	// Quotes block submission while staging, but never open the file strip.
	token := v.attachmentPreparationKey(key)
	return v.attachmentPreparing[token] > 0 || v.attachmentPreparing["quote:"+token] > 0 || len(v.pendingRemoteAttachments(key)) > 0
}
