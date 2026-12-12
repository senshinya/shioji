package main

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
)

func (a *mobileApp) supportsPathAttachments(target mobileDraftTarget) bool {
	m := a.model
	if m.WorkerMinor < 47 {
		return false
	}
	if target.session != "" {
		session := a.sessionByID(target.session)
		return session.ID != "" && m.SessionReadiness(session).Capabilities.PathAttachments
	}
	return m.RunReadiness().Capabilities.PathAttachments
}

func (a *mobileApp) pathAttachmentPanel(parent *mygo.Window, editor *mobileDraftEditor) {
	sig := a.signals()
	type pathPanelSnap struct {
		files          []app.DraftAttachment
		waitingConsent bool
	}
	readSnap := func() pathPanelSnap {
		sig.composerRev.Get()
		m, target := a.model, editor.target
		var files []app.DraftAttachment
		waitingConsent := false
		for _, entry := range m.Attachments[target.key] {
			if entry.Attachment.Kind == domain.PathAttachmentResource && !entry.Ready && draftAttachmentOwner(entry, target) {
				files = append(files, entry)
				waitingConsent = waitingConsent || !entry.UploadApproved
			}
		}
		if len(files) == 0 {
			editor.rememberPathUpload = false
		}
		return pathPanelSnap{files: files, waitingConsent: waitingConsent}
	}
	var retained pathPanelSnap
	isPresent := func() bool {
		snap := readSnap()
		if len(snap.files) > 0 {
			retained = snap
			return true
		}
		return false
	}
	shell := ui.Column().Key("path-upload-presence:"+editor.target.key).Style(s.Width(s.Fill), s.Overflow(s.Clip), s.NoShrink(true))
	conversationui.AnimatedContentHeight(shell, isPresent, ui.Untrack(isPresent), mobileReplyFade, func() {
		ui.Dynamic(func() {
			snap := readSnap()
			if len(snap.files) > 0 {
				retained = snap
			}
			files := retained.files
			waitingConsent := retained.waitingConsent
			if len(files) == 0 {
				return
			}
			m, target := a.model, editor.target
			pending := func(entry app.DraftAttachment) bool {
				return entry.Attachment.Kind == domain.PathAttachmentResource && !entry.Ready && draftAttachmentOwner(entry, target)
			}
			canUpload := m.Connected && a.controller != nil && a.supportsPathAttachments(target)
			title := "上传到 " + a.deviceName()
			if waitingConsent {
				title = "上传文件到 " + a.deviceName() + "？"
			}
			mobileInlinePanel().Key("path-upload-panel").Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(8, 10), s.Gap(2)).Label("远程附件上传").Children(func() {
				label(title, controlTextSize, mobilePalette.ink).Style(s.FontWeight(600))
				if waitingConsent {
					label("Agent 将收到文件在该设备上的路径。", captionTextSize, mobilePalette.secondary)
				}
				ui.ScrollView().Key("files").Style(s.Width(s.Fill), s.MaxHeight(112), s.Overflow(s.Clip)).Label("待上传文件").Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
						for _, entry := range files {
							a.pathAttachmentRow(parent, editor, entry, canUpload)
						}
					})
				})
				if !canUpload {
					hint := "连接执行设备后继续上传"
					if m.Connected {
						hint = "当前执行服务或 Agent 不支持远程路径引用"
					}
					label(hint, captionTextSize, mobilePalette.secondary).Role(ui.RoleStatus)
				}
				if waitingConsent {
					rememberSig := a.boolSignal("path-upload-remember:"+target.key, &editor.rememberPathUpload)
					mobileToggle("对此设备不再提示", rememberSig, a.refresh)
				}
				ui.Row().Key("actions").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Spacer()
					cancel := "取消上传"
					if waitingConsent {
						cancel = "取消"
					}
					action(cancel, func() {
						if !editor.current(a, parent) {
							return
						}
						for _, entry := range files {
							a.removeDraftAttachment(parent, editor, entry)
						}
					}).Key("cancel-path-upload").Label("取消远程附件上传").KeepFocus()
					if waitingConsent {
						primaryAction("上传并引用", func() {
							if !editor.current(a, parent) || !m.Connected || !a.supportsPathAttachments(target) {
								return
							}
							var approved []domain.Attachment
							for i, entry := range m.Attachments[target.key] {
								if pending(entry) && !entry.UploadApproved {
									m.Attachments[target.key][i].UploadApproved = true
									approved = append(approved, entry.Attachment)
								}
							}
							if len(approved) == 0 {
								return
							}
							if editor.rememberPathUpload {
								m.RemotePathUploads[target.device] = true
							}
							editor.rememberPathUpload = false
							a.save()
							for _, item := range approved {
								a.uploadDraftAttachment(target, item)
							}
							a.refresh()
						}).Key("confirm-path-upload").Style(s.MinHeight(mobileTapSize())).KeepFocus().Disabled(!canUpload)
					}
				})
			})
		})
	})
}

func (a *mobileApp) pathAttachmentRow(parent *mygo.Window, editor *mobileDraftEditor, entry app.DraftAttachment, canUpload bool) {
	c := ui.Current()
	item, target := entry.Attachment, editor.target
	sending := a.draftAttachmentUploads[draftUploadKey(target, item.ID)] != nil
	status := snapshotSize(item.Size)
	switch {
	case sending:
		status = snapshotSize(entry.Transferred) + " / " + status
	case entry.Error != "":
		status = "上传失败 · " + status
	case entry.UploadApproved:
		status = "等待上传 · " + status
	}
	scale := float32(1)
	if c != nil {
		scale = ui.Untrack(func() float32 { return c.Preferences().TextScale })
	}
	ui.Column().Key(item.ID).Style(s.Width(s.Fill)).Children(func() {
		ui.Row().Style(s.MinHeight(mobileTapSize()), s.Align(s.Center), s.Gap(5)).Children(func() {
			mobileButton("预览草稿附件 "+item.Name,
				func() { a.previewDraftAttachment(parent, editor, entry) }).Value(status).
				Style(s.MinHeight(mobileTapSize()), s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(8)).Children(func() {
				alignedSymbol(filesSymbol, item.Name, ui.Font{Size: captionTextSize * scale}, 14, mobilePalette.secondary)
				ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					oneLine(item.Name, controlTextSize, mobilePalette.ink)
					oneLine(status, captionTextSize, mobilePalette.secondary)
				})
			})
			if entry.UploadApproved && !sending {
				action("重试", func() {
					if editor.current(a, parent) {
						a.uploadDraftAttachment(target, item)
					}
				}).Key("retry").KeepFocus().Label("重试上传 " + item.Name).Disabled(!canUpload)
			}
			iconButton("移除 "+item.Name, closeSymbol, 12,
				func() { a.removeDraftAttachment(parent, editor, entry) }).Key("remove").KeepFocus()
		})
		if sending {
			ui.ProgressBar(float64(entry.Transferred)/float64(max(int64(1), item.Size))).Key("progress").
				Style(s.Width(s.Fill), s.Height(3), s.TextColor(mobilePalette.secondary)).Label("上传 " + item.Name)
		}
	})
}
