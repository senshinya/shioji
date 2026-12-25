//go:build ios || android

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"shioji/internal/app"
	"shioji/internal/attachments"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/protocol"
)

type mobileDraftTarget struct {
	key, session, workspace, device, harness, queueEdit string
	history                                             bool
}

func (a *mobileApp) draftTarget() mobileDraftTarget {
	return mobileDraftTarget{
		key: a.model.DraftKey(), session: a.model.SessionID, workspace: a.model.WorkspaceID,
		device: a.model.Snapshot.DeviceID, harness: a.model.HarnessID(),
		queueEdit: a.model.ActiveQueueEdit(a.model.SessionID).Token,
	}
}

func (a *mobileApp) parallelDraftTarget() mobileDraftTarget {
	if !a.wide || a.review != nil && !a.reviewBelongsToParallel(a.review) || a.parallel == "" || a.parallel == a.model.SessionID {
		return mobileDraftTarget{}
	}
	s := a.sessionByID(a.parallel)
	if s.ID == "" {
		return mobileDraftTarget{}
	}
	return mobileDraftTarget{key: "session:" + s.ID, session: s.ID, workspace: s.WorkspaceID,
		device: a.model.Snapshot.DeviceID, harness: a.model.SessionHarnessID(s), queueEdit: a.model.ActiveQueueEdit(s.ID).Token}
}

func (a *mobileApp) openReferences(parent *mygo.Window, target mobileDraftTarget, skillsAvailable bool, choose func(mobileclient.DraftReference) error) {
	if parent == nil {
		return
	}
	req := mobileRequest{}
	var files []domain.WorkspaceFile
	var skills []domain.Skill
	var w *mygo.Window
	querySig := ui.NewSignal("")
	showSkillsSig := ui.NewSignal(false)
	revSig := ui.NewSignal(uint64(0))
	bump := func() { revSig.Set(revSig.Peek() + 1) }

	q := protocol.GitQuery{WorkspaceID: target.workspace, SessionID: target.session}
	load := func() {
		if showSkillsSig.Peek() {
			a.runPageJobResult(nil, w, &req, "skills.list", protocol.SkillQuery{GitQuery: q, HarnessID: target.harness}, nil,
				func(data json.RawMessage, err error) error {
					defer bump()
					if err != nil {
						return err
					}
					return decodePage(func(catalog domain.SkillCatalog) error {
						skills = catalog.Skills
						return nil
					})(data)
				})
		} else {
			a.runPageJobResult(nil, w, &req, "file.search", protocol.FileSearchQuery{GitQuery: q, Query: strings.TrimSpace(querySig.Peek())}, nil,
				func(data json.RawMessage, err error) error {
					defer bump()
					if err != nil {
						return err
					}
					return decodePage(func(result domain.FileSearchResult) error {
						files = result.Files
						return nil
					})(data)
				})
		}
		bump()
	}
	insert := func(ref mobileclient.DraftReference) error {
		if choose != nil {
			if err := choose(ref); err != nil {
				return err
			}
		}
		w.Pop()
		return nil
	}
	attach := func(in domain.Attachment) error {
		return insert(mobileclient.DraftReference{File: app.DraftAttachment{
			Attachment: in, DeviceID: target.device, WorkspaceID: target.workspace, Ready: true,
		}})
	}
	w = a.page("插入引用", func() {
		sig := a.signals()
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(mobilePalette.canvas)).Children(func() {
			mobilePageBody(func() {
				if session := a.sessionByID(target.session); session.ID != "" {
					ui.Row().Style(style.MinHeight(48), style.Align(style.Center), style.Gap(10)).Children(func() {
						ui.Icon(layersSymbol).Style(style.Width(17), style.Height(17), style.TextColor(mobilePalette.secondary))
						ui.Column().Style(style.MinWidth(0), style.Grow(1)).Children(func() {
							oneLine(session.Title, 14, mobilePalette.ink).Style(style.FontWeight(600))
							oneLine(a.workspace(target.workspace).Name+" · "+a.deviceName(), 12, mobilePalette.secondary)
						})
						action("编辑草稿", func() { w.Pop() }).Style(style.Padding(0, 0, 0, 0))
					})
				}
				mobileSegments([]mobileSegment{
					{title: "文件"},
					{title: "Skill", disabled: !skillsAvailable},
				}, func() string {
					if showSkillsSig.Get() {
						return "Skill"
					}
					return "文件"
				}, func(title string) {
					if req.busy {
						return
					}
					nextSkills := title == "Skill"
					if nextSkills != showSkillsSig.Peek() {
						showSkillsSig.Set(nextSkills)
						querySig.Set("")
						load()
					}
				})
				ui.Row().Style(
					style.MinHeight(mobileTapSize()),
					style.Padding(0, 12, 0, 0),
					style.Margin(12, 0, 5),
					style.Radius(22),
					style.Background(mobilePalette.inset),
					style.Align(style.Center),
				).Children(func() {
					iconButton("搜索", searchSymbol, 16, load).Disabled(func() bool {
						revSig.Get()
						return req.busy
					})
					ui.TextInputBase(querySig).
						Placeholder("搜索远程文件或 Skill").
						OnTextKey(func(key ui.TextKey) bool {
							if key.Key != ui.KeyEnter || req.busy {
								return false
							}
							querySig.Set(key.Text())
							load()
							return true
						}).Style(
						style.Grow(1),
						style.MinWidth(0),
						style.MinHeight(mobileTapSize()),
						style.Padding(0, 0, 0, 0),
						style.FontSize(mobileScaledSize(14)),
						style.TextColor(mobilePalette.ink),
						style.PlaceholderColor(mobilePalette.secondary),
					).Label("搜索引用")
				})
				mobileInlineSlidePanel(func() (string, int) {
					if showSkillsSig.Get() {
						return "skills", 1
					}
					return "files", 0
				}, func(tab string) {
					showSkills := tab == "skills"
					ui.Dynamic(func() {
						revSig.Get()
						sig.composerRev.Get()
						query := querySig.Get()
					if showSkills {
						for _, skill := range skills {
							skill := skill
							if query != "" && !strings.Contains(strings.ToLower(skill.Name), strings.ToLower(query)) {
								continue
							}
							sym := terminalSymbol
							desc := skill.Description
							if skill.Team {
								sym = branchSymbol
								if desc != "" {
									desc = "团队 · " + desc
								} else {
									desc = "团队编排剧本"
								}
							}
							mobileRow(skill.Name, desc, "", sym, func() {
								if err := insert(mobileclient.DraftReference{Skill: app.DraftSkill{
									Reference: skill.SkillReference, WorkspaceID: target.workspace, DeviceID: target.device, HarnessID: target.harness,
								}}); err != nil {
									req.err = err.Error()
									bump()
								}
							}).Key("skill:" + skill.ID + ":" + skill.Name)
						}
					} else {
						mobileSection("工作区文件")
						for _, file := range files {
							file := file
							mobileRow(filepath.Base(file.Path), file.Path, "", filesSymbol, func() {
								if a.preview {
									if err := attach(domain.Attachment{ID: "preview:" + file.Path, Name: filepath.Base(file.Path), SourcePath: file.Path}); err != nil {
										req.err = err.Error()
										bump()
									}
									return
								}
								a.runPageJobResult(nil, w, &req, "file.snapshot", protocol.FileSnapshotQuery{GitQuery: q, Root: file.Root, Path: file.Path}, nil,
									func(data json.RawMessage, err error) error {
										defer bump()
										if err != nil {
											return err
										}
										return decodePage(attach)(data)
									})
								bump()
							}).Key("file:" + file.Root + "/" + file.Path)
						}
					}
					if !req.busy && req.err == "" && (showSkills && len(skills) == 0 || !showSkills && len(files) == 0) {
						mobileMessage("没有找到引用")
					}
					if !showSkills {
						mobileRow("选择本机附件", "", "", plusSymbol, func() { a.localAttachment(w, target, nil) })
						if a.model.Error != "" {
							label(a.model.Error, captionTextSize, mobilePalette.warning).Style(style.Padding(6, 0)).Role(ui.RoleStatus)
						}
						var staged []app.DraftAttachment
						for _, entry := range a.model.Attachments[target.key] {
							if !entry.Attachment.InlineReference() && draftAttachmentOwner(entry, target) {
								staged = append(staged, entry)
							}
						}
						if len(staged) > 0 {
							mobileGroupHeading(fmt.Sprintf("已添加的本机附件（%d）", len(staged)))
							for _, entry := range staged {
								status := "已上传"
								switch {
								case a.draftAttachmentUploads[draftUploadKey(target, entry.Attachment.ID)] != nil:
									status = "上传中…"
								case entry.Error != "":
									status = "上传失败：" + entry.Error
								case !entry.Ready:
									status = "等待上传"
								}
								mobileRow(entry.Attachment.Name, status, "", filesSymbol, nil).Key("staged:" + entry.Attachment.ID)
							}
						}
					}
					req.status()
					})
				})
			})
			ui.Column().Style(style.Padding(7, 16, 0)).Children(func() {
				primaryAction("返回草稿", func() { w.Pop() })
			})
		})
	})
	if a.preview {
		files = []domain.WorkspaceFile{
			{Root: "/Users/shinya/work/Shioji", Path: "internal/transport/connection.go"},
			{Root: "/Users/shinya/work/Shioji", Path: "internal/worker/worker.go"},
		}
	} else {
		load()
	}
	a.pushNative(parent, w)
}

func (a *mobileApp) localAttachment(parent *mygo.Window, target mobileDraftTarget, editor *mobileDraftEditor) {
	a.stageLocalAttachments(parent, target, editor, func(staging *attachments.Repository) ([]domain.Attachment, error) {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: parent, Title: "添加附件", Multiple: true,
		})
		if err != nil {
			return nil, err
		}
		if len(paths) > domain.MaxMessageAttachments {
			return nil, errors.New("每条消息最多添加 8 个附件")
		}
		var files []domain.Attachment
		for _, path := range paths {
			item, err := stageAttachmentFile(staging, path)
			if err != nil {
				return nil, fmt.Errorf("%s：%w", filepath.Base(path), err)
			}
			files = append(files, item)
		}
		return files, nil
	})
}

func stageAttachmentFile(staging *attachments.Repository, path string) (domain.Attachment, error) {
	file, err := os.Open(path)
	if err != nil {
		return domain.Attachment{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, (8<<20)+1))
	if err != nil {
		return domain.Attachment{}, err
	}
	name := filepath.Base(path)
	item, err := staging.Save(name, data)
	if errors.Is(err, attachments.ErrUnsupportedType) {
		return staging.SavePathResource(name, data)
	}
	return item, err
}

func (a *mobileApp) stageLocalAttachment(parent *mygo.Window, target mobileDraftTarget, editor *mobileDraftEditor, read func() (string, []byte, error)) bool {
	return a.stageLocalAttachments(parent, target, editor, func(staging *attachments.Repository) ([]domain.Attachment, error) {
		name, data, err := read()
		if err != nil || name == "" {
			return nil, err
		}
		item, err := staging.Save(name, data)
		return []domain.Attachment{item}, err
	})
}

func (a *mobileApp) stageLocalAttachments(parent *mygo.Window, target mobileDraftTarget, editor *mobileDraftEditor,
	prepare func(*attachments.Repository) ([]domain.Attachment, error), onStaged ...func()) bool {
	m, owner := a.model, a.controller
	currentDraft := func() bool {
		return a.model == m && a.controller == owner && a.visibleAttachmentDraft(parent, target)
	}
	if a.preview || target.key == "" || !currentDraft() || editor != nil && editor.pending() {
		return false
	}
	report := func(message string) {
		if editor != nil {
			editor.attachmentError = message
		} else if message != "" {
			m.Error = message
		}
		a.refresh()
	}
	if owner == nil || !m.Connected || a.directory == "" || target.workspace == "" {
		report("连接工作区所属设备后可添加附件")
		return false
	}
	if m.WorkerMinor < 6 {
		report("请升级执行服务后添加附件")
		return false
	}
	if editor != nil {
		editor.preparingAttachment = true
	}
	report("")
	staging := attachments.New(filepath.Join(a.directory, "attachments"))
	go func() {
		staged, err := prepare(staging)
		mygo.RunOnMain(func() {
			if editor != nil {
				editor.preparingAttachment = false
			}
			if !currentDraft() {
				a.refresh()
				return
			}
			if err != nil {
				report(err.Error())
				return
			}
			if len(staged) == 0 {
				a.refresh()
				return
			}
			current := m.Attachments[target.key]
			files := make([]domain.Attachment, 0, len(current)+len(staged))
			for _, entry := range current {
				files = append(files, entry.Attachment)
			}
			if err := (domain.Submission{Attachments: append(files, staged...)}).ValidateContent(); err != nil {
				report(err.Error())
				return
			}
			canUploadPaths := a.supportsPathAttachments(target)
			for _, item := range staged {
				if item.Kind == domain.PathAttachmentResource && !canUploadPaths {
					report("当前执行服务或 Agent 不支持远程路径引用，请升级或更换 Agent")
					return
				}
			}
			for _, item := range staged {
				entry := app.DraftAttachment{Attachment: item, WorkspaceID: target.workspace, DeviceID: target.device}
				entry.UploadApproved = item.Kind != domain.PathAttachmentResource || m.RemotePathUploads[target.device]
				m.Attachments[target.key] = append(m.Attachments[target.key], entry)
			}
			a.save()
			for _, item := range staged {
				a.uploadDraftAttachment(target, item)
			}
			for _, done := range onStaged {
				done()
			}
			a.refresh()
		})
	}()
	return true
}

func (a *mobileApp) stageDraftExcerpt(parent *mygo.Window, sid, name, sourcePath, body string, onStaged ...func()) bool {
	target := a.draftTarget()
	if target.session != sid {
		target = a.parallelDraftTarget()
	}
	if target.session != sid {
		return false
	}
	if a.preview {
		item, err := attachments.DescribeInlineReference(domain.QuotedExcerptResource, name, []byte(body))
		if err != nil {
			return false
		}
		item.SourcePath = sourcePath
		a.model.Attachments[target.key] = append(a.model.Attachments[target.key], app.DraftAttachment{
			Attachment: item, DeviceID: target.device, WorkspaceID: target.workspace, Ready: true,
		})
		for _, done := range onStaged {
			done()
		}
		a.refresh()
		return true
	}
	editor := a.conversationEditor
	if editor == nil || editor.target != target {
		editor = a.parallelEditor
	}
	if editor != nil && editor.target != target {
		editor = nil
	}
	return a.stageLocalAttachments(parent, target, editor, func(staging *attachments.Repository) ([]domain.Attachment, error) {
		item, err := staging.SaveInlineReference(domain.QuotedExcerptResource, name, sourcePath, []byte(body))
		return []domain.Attachment{item}, err
	}, onStaged...)
}

func (a *mobileApp) openAttachment(parent *mygo.Window, session domain.Session, item domain.Attachment) {
	a.attachmentPage(parent, session, item, true)
}

func (a *mobileApp) attachmentPage(parent *mygo.Window, session domain.Session, item domain.Attachment, showLocal bool) {
	if item.Kind == domain.DiffCommentResource {
		a.openSavedDiffComment(parent, session, item, nil)
		return
	}
	if !mobileMarkdownFile(item.Name, item.MIME) {
		a.previewAttachment(parent, session, item, func() { a.attachmentDetailsPage(parent, session, item, showLocal) })
		return
	}
	a.attachmentDetailsPage(parent, session, item, showLocal)
}

func (a *mobileApp) attachmentDetailsPage(parent *mygo.Window, session domain.Session, item domain.Attachment, showLocal bool) {
	req := mobileRequest{}
	text := ""
	isMarkdown := mobileMarkdownFile(item.Name, item.MIME)
	options := &markdown.Options{WrapCode: true}
	var w *mygo.Window
	var localPath string
	var load func()
	revSig := ui.NewSignal(uint64(0))
	bump := func() { revSig.Set(revSig.Peek() + 1) }

	target := a.draftTarget()
	title := "附件预览"
	if showLocal {
		title = "附件"
	}
	w = a.page(title, func() {
		sig := a.signals()
		ui.Dynamic(func() {
			revSig.Get()
			sig.composerRev.Get()
			c := ui.Current()
			read := localPath != "" || text != ""
			var footer func()
			switch {
			case localPath != "":
				footer = func() {
					ui.Row().Style(style.Gap(8)).Children(func() {
						secondaryAction("另存为…", func() {
							go func() {
								saved, err := mygo.Dialog.SaveCopy(localPath, item.Name)
								mygo.RunOnMain(func() {
									if err != nil {
										req.err = "另存为失败：" + err.Error()
										bump()
									} else if saved != "" && c != nil {
										c.AddToast(ui.Toast{ID: "attachment-saved", Title: "已保存文件", Timeout: 1800 * time.Millisecond})
									}
								})
							}()
						}).Style(style.Grow(1), style.Basis(0))
						if !isMarkdown {
							primaryAction("原生预览", func() {
								a.openNativeFilePreview(w, localPath, item.Name, item.MIME)
							}).Style(style.Grow(1), style.Basis(0))
						}
					})
				}
			case !read:
				footer = func() {
					button := "读取附件"
					if req.err != "" {
						button = "重试读取"
					}
					primaryAction(button, load).Disabled(req.busy)
				}
			}
			mobilePageWithFooter(func() {
				mobilePageContext(session.Title, a.workspace(session.WorkspaceID).Name, a.deviceName())
				if showLocal {
					mobileSection("远程结果")
				}
				status := "待读取"
				switch {
				case req.busy:
					status = "读取中"
				case req.err != "":
					status = "读取失败"
				case read:
					status = "已读取"
				}
				mobileRow(item.Name, fmt.Sprintf("%d KB", (item.Size+1023)/1024), status, filesSymbol, nil)
				if text != "" && isMarkdown {
					root := ui.Column().Style(style.Margin(8, 0, 0))
					root.Children(func() {
						scale := float32(1)
						if c != nil {
							scale = ui.Untrack(func() float32 { return c.Preferences().TextScale })
						}
						options.Theme = mobileMarkdownTheme(markdown.Theme{FontSize: bodyTextSize * scale, CodeFont: a.codeFont()})
						a.bindMobileDiagrams(root, item.ID, options)
						markdown.View(text, options).Selectable()
					})
				} else if text != "" {
					mobilePanel().Style(style.Margin(8, 0, 0)).Children(func() {
						label(text, controlTextSize, mobilePalette.ink).Selectable().Style(style.Padding(12))
					})
				}
				if req.err != "" {
					req.status()
				}
				if showLocal {
					mobileGroupHeading("草稿附件")
					if a.preview {
						mobileRow("reconnect.png", "196 KB · PNG", "已上传", fileCodeSymbol, nil)
					}
					for _, staged := range a.model.Attachments[target.key] {
						if staged.Attachment.ID == item.ID || staged.Attachment.Kind != "" {
							continue
						}
						status := "待上传"
						if staged.Ready {
							status = "已上传"
						} else if staged.Error != "" {
							status = "上传失败"
						}
						mobileRow(staged.Attachment.Name, "", status, fileCodeSymbol, nil).Key("staged:" + staged.Attachment.ID)
					}
					mobileDetailRow("选择本机文件", "", "选择本机文件", plusSymbol,
						func() { a.localAttachment(w, target, nil) }, nil).
						Disabled(!a.preview && (!a.model.Connected || target.session != session.ID))
				}
			}, footer)
		})
	})
	load = func() {
		if a.preview {
			text = "重连验证\n4 组用例通过。恢复连接后，消息顺序与授权状态保持一致。"
			bump()
			return
		}
		if req.busy || a.directory == "" || !a.model.Connected || a.controller == nil {
			req.err = "连接执行设备后读取附件"
			bump()
			return
		}
		owner := a.controller
		device := a.model.Snapshot.DeviceID
		staging := attachments.New(filepath.Join(a.directory, "attachments"))
		req.busy, req.err = true, ""
		bump()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			worker := app.RemoteAttachmentTarget(device, session.WorkspaceID, owner.DialDeviceStream)
			path, err := worker.Download(ctx, staging, item)
			if err == nil && (item.MIME == "text/plain" || isMarkdown) {
				if bytes, readErr := os.ReadFile(path); readErr == nil {
					mygo.RunOnMain(func() {
						if a.windows[w] && owner == a.controller {
							text = string(bytes)
							bump()
						}
					})
				}
			}
			mygo.RunOnMain(func() {
				if !a.windows[w] || owner != a.controller {
					return
				}
				req.busy = false
				if err != nil {
					req.err = err.Error()
				} else {
					localPath = path
				}
				bump()
			})
		}()
	}
	if !a.preview {
		load()
	}
	a.pushNative(parent, w)
}
