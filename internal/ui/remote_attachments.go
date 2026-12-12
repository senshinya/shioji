package ui

import (
	"context"
	"fmt"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"slices"
	"time"
)

type remoteUploadJob struct {
	key, preparation, device, workspace, id string
	cancel                                  context.CancelFunc
}

func (v *View) remoteUploadKey(key string, a app.DraftAttachment) string {
	return key + ":" + a.DeviceID + ":" + a.WorkspaceID + ":" + a.Attachment.ID
}

func (v *View) remoteRememberKey(key string) string {
	return v.attachmentPreparationKey(key) + ":" + v.Model.WorkspaceID + ":" + v.referenceDeviceID()
}

func (v *View) ownsRemoteAttachment(a app.DraftAttachment) bool {
	return a.WorkspaceID == v.Model.WorkspaceID && a.DeviceID != "" && a.DeviceID == v.referenceDeviceID()
}

func (v *View) pendingRemoteAttachments(key string) []app.DraftAttachment {
	var files []app.DraftAttachment
	for _, a := range v.Model.Attachments[key] {
		if a.Attachment.Kind == domain.PathAttachmentResource && (!a.Ready || !v.ownsRemoteAttachment(a)) {
			files = append(files, a)
		}
	}
	return files
}

func (v *View) remoteDeviceName(id string) string {
	for _, device := range v.Model.Connections {
		if device.DeviceID == id && device.Name != "" {
			return device.Name
		}
	}
	return "远程设备"
}

func (v *View) confirmRemoteAttachments(key string, remember bool) {
	m := v.Model
	if !m.Connected || m.WorkerMinor < 47 || !m.RunReadiness().Capabilities.PathAttachments {
		return
	}
	for i, a := range m.Attachments[key] {
		if a.Attachment.Kind != domain.PathAttachmentResource || a.Ready || !v.ownsRemoteAttachment(a) {
			continue
		}
		a.UploadApproved, a.Error = true, ""
		m.Attachments[key][i] = a
		if remember {
			root := v.persistenceModel()
			if root.RemotePathUploads == nil {
				root.RemotePathUploads = map[string]bool{}
			}
			root.RemotePathUploads[a.DeviceID] = true
			m.RemotePathUploads = root.RemotePathUploads
		}
	}
	delete(v.remoteUploadRemember, v.remoteRememberKey(key))
	v.bump(v.signals().composerRev)
}

func (v *View) removeRemoteAttachment(key, id string) {
	for _, a := range v.Model.Attachments[key] {
		if a.Attachment.Kind == domain.PathAttachmentResource && a.Attachment.ID == id {
			jobKey := v.remoteUploadKey(key, a)
			if job := v.remoteUploadJobs[jobKey]; job != nil {
				job.cancel()
				delete(v.remoteUploadJobs, jobKey)
			}
		}
	}
	v.Model.Attachments[key] = slices.DeleteFunc(slices.Clone(v.Model.Attachments[key]), func(a app.DraftAttachment) bool {
		return a.Attachment.Kind == domain.PathAttachmentResource && a.Attachment.ID == id
	})
	v.bump(v.signals().composerRev)
}

func (v *View) cancelRemoteAttachments(key string) {
	for _, a := range v.pendingRemoteAttachments(key) {
		v.removeRemoteAttachment(key, a.Attachment.ID)
	}
	delete(v.remoteUploadRemember, v.remoteRememberKey(key))
	v.bump(v.signals().composerRev)
}

// A job can only update the exact staged resource and edit generation that
// authorized it. Removing/retrying a resource invalidates the old job pointer.
func (v *View) remoteUploadDraft(m *app.Model, jobKey string, job *remoteUploadJob) int {
	if v.remoteUploadJobs[jobKey] != job || v.attachmentPreparationKey(job.key) != job.preparation {
		return -1
	}
	for i, a := range m.Attachments[job.key] {
		if a.Attachment.ID == job.id && a.WorkspaceID == job.workspace && a.DeviceID == job.device && a.UploadApproved && !a.Ready {
			return i
		}
	}
	return -1
}

func (v *View) startRemoteUpload(key string, draft app.DraftAttachment) {
	m := v.Model
	index := slices.IndexFunc(m.Attachments[key], func(current app.DraftAttachment) bool {
		return current.Attachment == draft.Attachment && current.WorkspaceID == draft.WorkspaceID && current.DeviceID == draft.DeviceID
	})
	if index < 0 {
		return
	}
	draft = m.Attachments[key][index]
	if v.Controller == nil || !m.Connected || !draft.UploadApproved || draft.Ready || draft.Error != "" || !v.ownsRemoteAttachment(draft) || m.WorkerMinor < 47 || !m.RunReadiness().Capabilities.PathAttachments {
		return
	}
	if v.remoteUploadJobs == nil {
		v.remoteUploadJobs = map[string]*remoteUploadJob{}
	}
	jobKey := v.remoteUploadKey(key, draft)
	if v.remoteUploadJobs[jobKey] != nil {
		return
	}
	target, err := m.AttachmentTarget(v.ControllerDirectory(), draft.WorkspaceID)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	job := &remoteUploadJob{key: key, preparation: v.attachmentPreparationKey(key), device: draft.DeviceID, workspace: draft.WorkspaceID, id: draft.Attachment.ID, cancel: cancel}
	v.remoteUploadJobs[jobKey] = job
	store := v.staging()
	v.Controller.AttachmentTransfer(func(report func(app.Update)) app.Update {
		defer cancel()
		err := target.UploadProgress(ctx, store, draft.Attachment, func(offset int64) {
			report(func(m *app.Model) {
				if i := v.remoteUploadDraft(m, jobKey, job); i >= 0 {
					m.Attachments[key][i].Transferred = offset
				}
			})
		})
		return func(m *app.Model) {
			i := v.remoteUploadDraft(m, jobKey, job)
			if v.remoteUploadJobs[jobKey] == job {
				delete(v.remoteUploadJobs, jobKey)
			}
			if i < 0 {
				return
			}
			a := m.Attachments[key][i]
			a.Ready = err == nil
			if err != nil {
				a.Error = feedbackDetails(err.Error())
			} else {
				a.Transferred = a.Attachment.Size
			}
			m.Attachments[key][i] = a
		}
	})
}

func (v *View) remoteAttachmentsPanel(t *n.Theme, key string) {
	c := n.Current()
	sig := v.signals()

	cleanupJobs := func() {
		for jobKey, job := range v.remoteUploadJobs {
			if v.remoteUploadDraft(v.Model, jobKey, job) < 0 {
				job.cancel()
				delete(v.remoteUploadJobs, jobKey)
			}
		}
	}
	cleanupJobs()

	initFiles := v.pendingRemoteAttachments(key)
	retained := n.NewSignalFunc(slices.Clone(initFiles), func(_, _ []app.DraftAttachment) bool { return false })
	var clearTimer func()
	stopClearTimer := func() {
		if clearTimer != nil {
			clearTimer()
			clearTimer = nil
		}
	}
	n.OnCleanup(stopClearTimer)

	startApproved := func(files []app.DraftAttachment) {
		for _, a := range files {
			if v.ownsRemoteAttachment(a) {
				v.startRemoteUpload(key, a)
			}
		}
	}
	startApproved(initFiles)

	n.Watch(sig.composerRev.Get, func(_, _ uint64) {
		cleanupJobs()
		files := v.pendingRemoteAttachments(key)
		if len(files) > 0 {
			stopClearTimer()
			retained.Set(slices.Clone(files))
			startApproved(files)
		} else if len(retained.Peek()) > 0 {
			if c.Preferences().ReduceMotion {
				stopClearTimer()
				retained.Set(nil)
			} else if clearTimer == nil {
				clearTimer = c.After(240*time.Millisecond, func() {
					clearTimer = nil
					if len(v.pendingRemoteAttachments(key)) == 0 {
						retained.Set(nil)
					}
				})
			}
		}
	})

	visible := func() bool {
		_ = sig.composerRev.Get()
		return len(v.pendingRemoteAttachments(key)) > 0
	}

	frame := n.Column().Key("remote-attachment-panel:"+key).Style(s.Width(s.Fill), s.Overflow(s.Clip))
	animatedContentHeight(frame, visible, 240*time.Millisecond, func() {
		n.Show(func() bool { return len(retained.Get()) > 0 }, func() {
			type panelSummary struct {
				title      string
				unapproved bool
				failed     bool
				foreign    bool
			}
			summary := n.NewMemo(func() panelSummary {
				shown := retained.Get()
				if len(shown) == 0 {
					return panelSummary{}
				}
				unapproved, failed, foreign := false, false, false
				for _, a := range shown {
					unapproved = unapproved || !a.UploadApproved
					failed = failed || a.Error != ""
					foreign = foreign || !v.ownsRemoteAttachment(a)
				}
				name := v.remoteDeviceName(shown[0].DeviceID)
				title := "正在上传到 " + name
				if unapproved {
					title = "上传文件到 " + name + "？"
				} else if failed {
					title = "有文件未上传"
				}
				if foreign {
					title = "附件属于其他工作区"
				}
				return panelSummary{title: title, unapproved: unapproved, failed: failed, foreign: foreign}
			})

			const descriptionLine = 20
			panel := processingPanelSurface(
				n.Column().Key("panel").Style(
					s.Width(s.Fill),
					s.Padding(processingPanelHeadingInset, processingPanelInset, processingPanelExpandedInset, processingPanelInset),
					s.Gap(messageFooterGap),
					s.Margin(0, 0, 8, 0),
				).Label("远程附件上传"),
				t,
			)
			panel.Children(func() {
				n.Text(func() string { return summary.Get().title }).Style(s.FontSize(13), s.FontWeight(500), s.FixedLineHeight(processingPanelHeadingLine))
				n.Show(func() bool {
					sm := summary.Get()
					return sm.foreign || sm.unapproved
				}, func() {
					n.Text(func() string {
						if summary.Get().foreign {
							return "请返回原工作区继续，或移除这些附件。"
						}
						return "将上传文件内容，并将远程路径提供给 Agent。"
					}).Style(s.FontSize(12), s.FixedLineHeight(descriptionLine), s.TextColor(s.Palette.TextMuted))
				})

				n.ScrollView().Key("files").Style(
					s.Width(s.Fill),
					s.MaxHeight(func() s.Length {
						h := c.Size().Get().Height
						fileListHeight := h / 4
						sm := summary.Get()
						if sm.unapproved || sm.foreign {
							fileListHeight -= descriptionLine + messageFooterGap
						}
						return s.Px(max(processingPanelActionHeight, min(192, fileListHeight)))
					}),
				).Label("待上传文件列表").Children(func() {
					n.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						fileIDs := func() []string {
							list := retained.Get()
							ids := make([]string, len(list))
							for i, a := range list {
								ids[i] = a.Attachment.ID
							}
							return ids
						}
						n.For(fileIDs, func(id string) string { return id }, func(attID string) {
							attOf := func() app.DraftAttachment {
								for _, a := range retained.Get() {
									if a.Attachment.ID == attID {
										return a
									}
								}
								return app.DraftAttachment{}
							}
							initial := attOf()
							row := n.Column().Key(attID).Style(s.Width(s.Fill), s.Gap(3))
							row.Children(func() {
								n.Row().Style(s.Width(s.Fill), s.Height(28), s.Gap(8), s.Align(s.Center)).Children(func() {
									inlineIconText(fileAttachmentIcon, initial.Attachment.Name, n.Font{Family: t.Font, Size: 12, Weight: 400}, 14, 8, t.Text).
										Style(s.Grow(1), s.MinWidth(0), s.Ellipsis("…")).
										Tooltip(initial.Attachment.Name)
									n.Text(func() string {
										a := attOf()
										label := attachmentSize(a.Attachment.Size)
										if a.UploadApproved && !a.Ready && a.Error == "" {
											return attachmentSize(a.Transferred) + " / " + label
										}
										return label
									}).Style(s.FontSize(11), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted), s.FontFeatures("tnum"))
									iconButton(queueRemoveIcon, "移除远程附件："+initial.Attachment.Name).
										Style(s.Width(28), s.Height(28)).
										Tooltip("取消上传并移除此文件").
										OnClick(func() {
											v.removeRemoteAttachment(key, attID)
										})
								})
								n.Show(func() bool { return attOf().Error != "" }, func() {
									n.Text("上传失败，请重试").Style(s.FontSize(11), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted), s.PaddingStart(22)).Tooltip(func() string { return attOf().Error })
								})
								n.Show(func() bool {
									a := attOf()
									return a.Error == "" && a.UploadApproved && !summary.Get().foreign
								}, func() {
									ratioOf := func() float32 {
										a := attOf()
										if a.Attachment.Size <= 0 {
											return 0
										}
										return min(1, max(0, float32(a.Transferred)/float32(a.Attachment.Size)))
									}
									progAnim := n.NewAnimated(ratioOf(), motionAnimation(240*time.Millisecond))
									n.Watch(ratioOf, func(r, _ float32) {
										progAnim.Animate(r, motionAnimation(240*time.Millisecond))
									})
									var progress n.Element
									progress = n.Box().Ref(&progress).Key("progress").Style(s.Width(s.Fill), s.Height(2), s.Margin(0, 0, 5, 22)).Draw(func(p *n.Painter, r n.Rect) {
										th := p.Theme()
										p.Fill(r, th.Border, 1)
										r.W *= progAnim.Peek()
										p.Fill(r, th.TextMuted, 1)
									})
									n.Watch(progAnim.Get, func(_, _ float32) { progress.Repaint() })
								})
							})
						})
					})
				})

				n.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(messageFooterGap), s.Align(s.Center)).Children(func() {
					rememberKeyFn := func() string {
						_ = sig.composerRev.Get()
						_ = sig.activeWorkspaceID.Get()
						return v.remoteRememberKey(key)
					}
					if v.remoteUploadRemember == nil {
						v.remoteUploadRemember = map[string]bool{}
					}
					rememberSig := n.NewSignal(v.remoteUploadRemember[n.Untrack(rememberKeyFn)])
					n.Watch(rememberKeyFn, func(rk, _ string) {
						if v.remoteUploadRemember == nil {
							v.remoteUploadRemember = map[string]bool{}
						}
						rememberSig.Set(v.remoteUploadRemember[rk])
					})
					n.Watch(rememberSig.Get, func(val, _ bool) {
						if v.remoteUploadRemember == nil {
							v.remoteUploadRemember = map[string]bool{}
						}
						v.remoteUploadRemember[n.Untrack(rememberKeyFn)] = val
					})
					n.Show(func() bool {
						sm := summary.Get()
						return sm.unapproved && !sm.foreign
					}, func() {
						configurationCheckbox(rememberSig, "对此设备不再提示", n.Font{Family: t.Font, Size: 12, Weight: 400})
					})
					n.Row().Style(s.Grow(1))
					controlFeedback(n.Button(func() string {
						sm := summary.Get()
						if sm.unapproved || sm.foreign {
							return "取消"
						}
						return "取消上传"
					}), n.Untrack(c.Theme).Radius).Style(
						s.FontWeight(400),
						s.Justify(s.Start),
						s.Background(s.Transparent),
						s.BorderWidth(0),
						s.BorderColor(s.Transparent),
						s.FontSize(12),
						s.Height(processingPanelActionHeight),
					).Label("取消远程附件上传").OnClick(func() {
						v.cancelRemoteAttachments(key)
					})
					n.Show(func() bool {
						sm := summary.Get()
						return sm.unapproved && !sm.foreign
					}, func() {
						controlFeedback(n.Button("上传并引用").Style(s.Radius(6)), 6, true).Style(
							s.Height(configurationControlHeight),
							s.Padding(0, configurationHoverInset),
							s.FontSize(configurationValueSize),
							s.FontWeight(500),
							s.Background(s.Palette.Text),
							s.BorderWidth(0),
							s.BorderColor(s.Transparent),
							s.TextColor(s.Palette.Background),
						).Disabled(func() bool {
							_ = sig.composerRev.Get()
							return !v.Model.Connected || v.Model.WorkerMinor < 47 || !v.Model.RunReadiness().Capabilities.PathAttachments
						}).OnClick(func() {
							v.confirmRemoteAttachments(key, rememberSig.Peek())
						})
					})
					n.Show(func() bool {
						sm := summary.Get()
						return !sm.unapproved && sm.failed && !sm.foreign
					}, func() {
						configurationAction("重试上传").Style(s.Justify(s.Center), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).
							Disabled(func() bool {
								_ = sig.composerRev.Get()
								return !v.Model.Connected
							}).
							OnClick(func() {
								for i, a := range v.Model.Attachments[key] {
									if a.Attachment.Kind == domain.PathAttachmentResource && !a.Ready && v.ownsRemoteAttachment(a) && a.UploadApproved {
										v.Model.Attachments[key][i].Error = ""
										v.startRemoteUpload(key, v.Model.Attachments[key][i])
									}
								}
								v.bump(sig.composerRev)
							})
					})
				})
			})
		})
	})
	// A zero-height column still contributes its parent's gap. Hide it once
	// its own exit is complete, including the initial empty history editor.
	frame.Hidden(func() bool {
		return !visible() && len(retained.Get()) == 0
	})
}

func remoteUploadMetadata(name string, a domain.Attachment) string {
	return fmt.Sprintf("已上传至 %s · %s\n发送时将向 Agent 提供远程路径。", name, attachmentSize(a.Size))
}
