package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/attachments"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

type mobileDraftUploadKey struct {
	target mobileDraftTarget
	id     string
}

type mobileDraftUpload struct {
	cancel context.CancelFunc
}

func (a *mobileApp) visibleAttachmentDraft(parent *mygo.Window, target mobileDraftTarget) bool {
	return target.key != "" && a.pageCurrent(parent) && (target == a.draftTarget() || target == a.parallelDraftTarget())
}

func draftAttachmentOwner(entry app.DraftAttachment, target mobileDraftTarget) bool {
	return entry.DeviceID == target.device && entry.WorkspaceID == target.workspace
}

func draftUploadKey(target mobileDraftTarget, id string) mobileDraftUploadKey {
	target.harness = ""
	return mobileDraftUploadKey{target, id}
}

func (a *mobileApp) cancelDraftUpload(key mobileDraftUploadKey) {
	if upload := a.draftAttachmentUploads[key]; upload != nil {
		delete(a.draftAttachmentUploads, key)
		upload.cancel()
	}
}

func (a *mobileApp) rebindHomeDraftAttachments() {
	m, target := a.model, a.draftTarget()
	workspace := a.workspace(target.workspace)
	if a.preview || target.key != "home" || m.HasPendingInputForSession("") ||
		workspace.ID == "" || workspace.Archived || workspace.DeviceID != target.device {
		return
	}
	files := m.Attachments[target.key]
	var moved []domain.Attachment
	for i, entry := range files {
		if entry.DeviceID != target.device || entry.WorkspaceID == target.workspace || !localDraftAttachment(entry) {
			continue
		}
		source := target
		source.workspace = entry.WorkspaceID
		a.cancelDraftUpload(draftUploadKey(source, entry.Attachment.ID))
		entry.WorkspaceID = target.workspace
		entry.Ready, entry.Error, entry.Transferred = false, "", 0
		files[i] = entry
		moved = append(moved, entry.Attachment)
	}
	if len(moved) == 0 {
		return
	}
	a.save()
	for _, item := range moved {
		a.uploadDraftAttachment(target, item)
	}
}

// Older mobile builds saved a label without storing the quoted bytes.
func legacyMobileQuote(item domain.Attachment) bool {
	return item.Kind == domain.QuotedExcerptResource &&
		(strings.HasPrefix(item.ID, "quote-") || strings.HasPrefix(item.ID, "file-quote-"))
}

func (a *mobileApp) draftAttachmentsReady(target mobileDraftTarget) bool {
	for _, entry := range a.model.Attachments[target.key] {
		if legacyMobileQuote(entry.Attachment) || !entry.Ready || !draftAttachmentOwner(entry, target) ||
			entry.Attachment.Kind == domain.PathAttachmentResource && entry.UploadApproved && entry.InlinePosition == 0 {
			return false
		}
	}
	return true
}

func (a *mobileApp) draftReferences(parent *mygo.Window, editor *mobileDraftEditor) {
	sig := a.signals()
	readEntries := func() []app.DraftAttachment {
		sig.composerRev.Get()
		m, target := a.model, editor.target
		visible := func(entry app.DraftAttachment) bool {
			if isMobileSelectionQuote(entry.Attachment) {
				return false
			}
			if entry.Attachment.Kind == domain.PathAttachmentResource && draftAttachmentOwner(entry, target) {
				return false
			}
			return !entry.Attachment.InlineReference() || !entry.Ready || !draftAttachmentOwner(entry, target)
		}
		return slices.DeleteFunc(slices.Clone(editor.VisibleAttachments(m, target.key)), func(entry app.DraftAttachment) bool { return !visible(entry) })
	}
	var retained []app.DraftAttachment
	isPresent := func() bool {
		entries := readEntries()
		if len(entries) > 0 {
			retained = entries
			return true
		}
		return false
	}
	frame := ui.Column().Key("draft-attachment-presence").Style(s.Width(s.Fill), s.Overflow(s.Clip), s.NoShrink(true))
	conversationui.AnimatedContentHeight(frame, isPresent, ui.Untrack(isPresent), mobileReplyFade, func() {
		ui.Dynamic(func() {
			entries := readEntries()
			if len(entries) > 0 {
				retained = entries
			}
			if len(retained) == 0 {
				return
			}
			m, target := a.model, editor.target
			scale := float32(1)
			if c := ui.TryCurrent(); c != nil {
				scale = ui.Untrack(func() float32 { return c.Preferences().TextScale })
			}
			ui.Row().Key("draft-attachments").Style(s.Wrap(true), s.Gap(4)).Children(func() {
				for _, entry := range retained {
					entry := entry
					item := entry.Attachment
					key := draftUploadKey(target, item.ID)
					busy := a.draftAttachmentUploads[key] != nil
					owned := draftAttachmentOwner(entry, target)
					state := "已上传"
					switch {
					case !owned:
						state = "属于其他工作区"
					case busy:
						state = "上传中"
					case entry.Error != "":
						state = "上传失败"
					case !entry.Ready:
						state = "等待上传"
					}
					ui.Row().Key(item.ID).Style(
						s.MaxWidth(290),
						s.Align(s.Center),
						s.Radius(10),
						s.Background(mobilePalette.inset),
						s.Enter(s.Opacity(0)),
						s.Exit(s.Opacity(0)),
						ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: mobileReplyFade, Ease: ui.EaseOut}}),
					).Children(func() {
						var open func()
						if !item.InlineReference() && !a.preview {
							open = func() { a.previewDraftAttachment(parent, editor, entry) }
						}
						mobileButton("预览草稿附件 "+item.Name, open).Value(state).
							Disabled(open == nil).DimDisabled(false).
							Style(s.MinHeight(mobileTapSize()), s.MinWidth(0), s.Shrink(1), s.Padding(0, 8, 0, 8), s.Gap(7), s.Align(s.Center)).Children(func() {
							alignedSymbol(filesSymbol, item.Name, ui.Font{Size: captionTextSize * scale}, 14, mobilePalette.secondary)
							ui.Column().Style(s.MinWidth(0), s.Shrink(1)).Children(func() {
								oneLine(item.Name, captionTextSize, mobilePalette.ink)
								if state != "已上传" {
									ink := mobilePalette.secondary
									if entry.Error != "" && owned {
										ink = mobilePalette.warning
									}
									oneLine(state, captionTextSize, ink)
								}
							})
						})
						if strings.HasPrefix(item.MIME, "image/") && !item.InlineReference() && !busy {
							iconButton("标注 "+item.Name, pencilSymbol, 13, func() {
								a.openImageMarkup(parent, target, editor, entry)
							}).KeepFocus()
						}
						if canRetryDraftAttachment(entry, target) && !busy {
							action("重试", func() {
								if editor.current(a, parent) {
									a.uploadDraftAttachment(target, item)
								}
							}).Label("重试上传 "+item.Name).KeepFocus().Style(s.NoShrink(true), s.Padding(0, 4, 0, 4), s.MinWidth(mobileTapSize())).Disabled(!m.Connected || m.WorkerMinor < 6 || a.controller == nil)
						}
						iconButton("移除 "+item.Name, closeSymbol, 12,
							func() { a.removeDraftAttachment(parent, editor, entry) }).KeepFocus()
					})
				}
			})
		})
	})
}

func (a *mobileApp) removeDraftAttachment(parent *mygo.Window, editor *mobileDraftEditor, entry app.DraftAttachment) {
	if !editor.current(a, parent) {
		return
	}
	m, target := a.model, editor.target
	files := m.Attachments[target.key]
	index := slices.IndexFunc(files, func(current app.DraftAttachment) bool {
		return current.Attachment == entry.Attachment && current.WorkspaceID == entry.WorkspaceID && current.DeviceID == entry.DeviceID
	})
	if index >= 0 {
		owner := target
		owner.workspace, owner.device = entry.WorkspaceID, entry.DeviceID
		a.cancelDraftUpload(draftUploadKey(owner, entry.Attachment.ID))
		m.Attachments[target.key] = slices.Delete(files, index, index+1)
		a.save()
		a.refresh()
	}
}

func localDraftAttachment(entry app.DraftAttachment) bool {
	return entry.UploadApproved && entry.Attachment.Kind == "" && !entry.Attachment.InlineReference()
}

func stagedDraftUpload(entry app.DraftAttachment) bool {
	return localDraftAttachment(entry) || entry.UploadApproved && entry.Attachment.Kind == domain.QuotedExcerptResource
}

func canRetryDraftAttachment(entry app.DraftAttachment, target mobileDraftTarget) bool {
	return !entry.Ready && stagedDraftUpload(entry) && draftAttachmentOwner(entry, target)
}

func (a *mobileApp) uploadDraftAttachment(target mobileDraftTarget, item domain.Attachment) {
	m, controller := a.model, a.controller
	key := draftUploadKey(target, item.ID)
	if a.preview || controller == nil || !m.Connected || m.WorkerMinor < 6 || a.directory == "" ||
		a.draftAttachmentUploads[key] != nil {
		return
	}
	isPath := item.Kind == domain.PathAttachmentResource
	if isPath && !a.supportsPathAttachments(target) {
		return
	}
	match := func(entry app.DraftAttachment) bool {
		return entry.Attachment == item && !entry.Ready && entry.UploadApproved &&
			draftAttachmentOwner(entry, target) && (isPath || stagedDraftUpload(entry))
	}
	files := m.Attachments[target.key]
	index := slices.IndexFunc(files, match)
	if index < 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	job := &mobileDraftUpload{cancel: cancel}
	if a.draftAttachmentUploads == nil {
		a.draftAttachmentUploads = make(map[mobileDraftUploadKey]*mobileDraftUpload)
	}
	a.draftAttachmentUploads[key] = job
	files[index].Error = ""
	a.save()
	a.refresh()
	staging := attachments.New(filepath.Join(a.directory, "attachments"))
	worker := app.RemoteAttachmentTarget(target.device, target.workspace, controller.DialDeviceStream)
	activeFiles := func() []app.DraftAttachment {
		if a.draftAttachmentUploads[key] != job || a.model != m {
			return nil
		}
		// Ordinary drafts can be displaced while a queued message is being edited.
		edit := m.ActiveQueueEdit(target.session)
		if edit.Token != target.queueEdit {
			if target.queueEdit != "" || edit.ID == "" {
				return nil
			}
			return edit.DisplacedAttachments
		}
		return m.Attachments[target.key]
	}
	var progress func(int64)
	if isPath {
		progress = func(offset int64) {
			mygo.RunOnMain(func() {
				current := activeFiles()
				if i := slices.IndexFunc(current, match); i >= 0 {
					current[i].Transferred = offset
					a.refresh()
				}
			})
		}
	}
	go func() {
		defer cancel()
		err := worker.UploadProgress(ctx, staging, item, progress)
		mygo.RunOnMain(func() {
			if a.draftAttachmentUploads[key] != job {
				return
			}
			current := activeFiles()
			delete(a.draftAttachmentUploads, key)
			if i := slices.IndexFunc(current, match); i >= 0 {
				current[i].Ready = err == nil
				if err != nil {
					current[i].Error = err.Error()
				}
				a.save()
				a.refresh()
			}
		})
	}()
}

func (a *mobileApp) previewDraftAttachment(parent *mygo.Window, editor *mobileDraftEditor, entry app.DraftAttachment) {
	m, target := a.model, editor.target
	current := func() bool {
		return a.model == m && editor.current(a, parent) &&
			slices.ContainsFunc(m.Attachments[target.key], func(active app.DraftAttachment) bool {
				return active.Attachment == entry.Attachment
			})
	}
	if !current() || a.directory == "" {
		return
	}
	item := entry.Attachment
	isMarkdown := mobileMarkdownFile(item.Name, item.MIME)
	controller, connected := a.controller, m.Connected && entry.DeviceID == m.Snapshot.DeviceID
	staging := attachments.New(filepath.Join(a.directory, "attachments"))
	go func() {
		path, err := staging.Path(attachments.StagingWorkspace, item)
		if err != nil && entry.Ready && connected && controller != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			worker := app.RemoteAttachmentTarget(entry.DeviceID, entry.WorkspaceID, controller.DialDeviceStream)
			path, err = worker.Download(ctx, staging, item)
		}
		var text []byte
		if err == nil && isMarkdown {
			text, err = os.ReadFile(path)
		}
		mygo.RunOnMain(func() {
			if !current() {
				return
			}
			if err != nil {
				editor.attachmentError = "无法读取此附件，请重新添加或连接执行设备后重试"
				a.refresh()
				return
			}
			editor.attachmentError = ""
			if isMarkdown {
				preview := &mobileLinkedPreview{target: item.Name}
				preview.apply(app.LinkedFile{
					Path: path, Resource: domain.FileResource{Name: item.Name, MIME: item.MIME, Size: item.Size},
				}, string(text), true)
				a.showLinkedFile(&reviewState{parent: parent, session: a.sessionByID(target.session), linked: preview}, "")
			} else {
				a.openNativeFilePreview(parent, path, item.Name, item.MIME)
			}
			a.refresh()
		})
	}()
}
