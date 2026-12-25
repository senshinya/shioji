//go:build ios || android

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"shioji/internal/app"
	"shioji/internal/attachments"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type mobileLinkedPreview struct {
	target      string
	choice      *protocol.FileChoice
	system      bool
	retryChoice func()
	position    app.FileLinkPosition
	snapshot    *domain.Attachment
	file        app.LinkedFile
	req         mobileRequest
	transfer    *mobileFileTransfer
	cancel      context.CancelFunc
	options     markdown.Options
	reader      *editor.State
	text, mode  string
	first, last int
	markdown    bool
}

func (a *mobileApp) bindMobileFileLinks(parent *mygo.Window, source domain.Session, sourcePath string, options *markdown.Options) {
	anchorSig := ui.NewSignal("")
	options.Anchor = anchorSig.Get
	options.LinkMenu = func(menu *ui.Menu, dest string) {
		a.conversationLinkMenu(menu, parent, source, sourcePath, dest)
	}
	options.OnLink = func(dest string) {
		if strings.HasPrefix(dest, "#") {
			if anchorSig.Peek() == dest {
				anchorSig.Set("")
			}
			anchorSig.Set(dest)
			return
		}
		a.activateConversationLink(parent, source, sourcePath, dest)
	}
}

func mobileFileLinkTarget(sourcePath, dest string) (string, app.FileLinkPosition, error) {
	target, position, err := app.FileLinkTarget(dest)
	if err == nil && sourcePath != "" && !path.IsAbs(target) {
		target = path.Join(path.Dir(sourcePath), target)
	}
	return target, position, err
}

func (a *mobileApp) replaceReview(r *reviewState) {
	if a.review == r {
		return
	}
	if r != nil && !a.isParallelPane() && !a.reviewBelongsToParallel(r) {
		a.suspendRightPaneFind()
		if pane := a.parallelDevice; pane != nil {
			pane.replaceReview(nil)
		}
	}
	if a.review != nil && a.review.linked != nil {
		a.review.linked.stop()
	}
	if a.review != nil && a.review.comment != nil {
		a.review.comment.stop()
	}
	a.review = r
	if r != nil && a.wide {
		root := a.splitRoot()
		root.padInspectorOpen = true
		root.padInspectorTab = padInspectorChanges
		root.syncPadSidebarForDetail()
	}
	a.bump(a.signals().reviewRev, a.signals().padLayoutRev)
}

func (p *mobileLinkedPreview) stop() {
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
		p.req.busy = false
	}
}

func forwardChosenHTML(choice protocol.FileChoice, position app.FileLinkPosition) bool {
	return choice.Challenge == "" && position.Line == 0 && app.IsHTMLFile(choice.Resource.Path)
}

func (a *mobileApp) inspectLinkedFile(parent *mygo.Window, source domain.Session, sourcePath, dest, target string, position app.FileLinkPosition) {
	if !a.visibleLinkSource(parent, source) || a.controller == nil || !a.model.Connected {
		return
	}
	device := a.model.Snapshot.DeviceID
	if device == "" || source.Context.DeviceID != "" && source.Context.DeviceID != device {
		a.linkError(fmt.Errorf("请重新连接会话所属设备"))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t := a.beginFileTransfer(parent, source, path.Base(target), cancel)
	worker := app.RemoteAttachmentTarget(device, source.WorkspaceID, a.controller.DialDeviceStream)
	t.retry = func() {
		if t.current() {
			a.inspectLinkedFile(parent, source, sourcePath, dest, target, position)
		} else {
			t.dismiss()
		}
	}
	go func() {
		defer cancel()
		choice, err := worker.InspectFile(ctx, source.ID, target)
		mygo.RunOnMain(func() {
			if t.root.filePreviewTransfer != t || !t.current() {
				t.finish()
				return
			}
			defer a.bump(a.signals().overlayRev)
			if err != nil {
				t.problem = err.Error()
				return
			}
			f := choice.Resource
			t.name = f.Name
			open := func(system bool) {
				if t.root.filePreviewTransfer != t || !t.current() {
					t.finish()
					return
				}
				t.finish()
				if system && forwardChosenHTML(choice, position) {
					a.openConversationPage(parent, source, conversationPage{dest: dest, htmlPath: f.Path})
					return
				}
				a.openLinkedFile(parent, source, sourcePath, &mobileLinkedPreview{target: f.Path, position: position, choice: &choice, system: system, retryChoice: t.retry})
			}
			t.choice = func() {
				mobileFileChoices(a.deviceName(), choice, position, open, func() {
					if t.root.filePreviewTransfer == t && t.current() {
						t.finish()
						a.exportConversationLink(parent, source, f.Path, false)
					}
				}, t.dismiss)
			}
		})
	}()
}

func mobileFileChoices(device string, choice protocol.FileChoice, position app.FileLinkPosition, open func(bool), save, cancel func()) {
	f := choice.Resource
	label(device+" · "+transferSize(f.Size), captionTextSize, mobilePalette.secondary)
	ui.ScrollView().Style(s.MaxHeight(84)).Children(func() { label(f.Path, captionTextSize, mobilePalette.secondary) })
	if choice.Challenge != "" {
		label("文件在会话允许的目录外。仅本次读取此文件，不允许访问同目录的其他文件。", captionTextSize, mobilePalette.warning)
	}
	preview, external, download := "", "", ""
	if app.IsHTMLFile(f.Path) {
		preview = "查看 HTML 源码"
		download = "仅保存 HTML 文件"
	}
	if forwardChosenHTML(choice, position) {
		external = "在浏览器中打开，转发页面引用的资源"
	} else if choice.Challenge != "" {
		external = "仅传递所选文件的副本"
	}
	mobileRow("在 Shioji 中预览", preview, "", filesSymbol, func() { open(false) })
	mobileRow("通过系统应用打开", external, "", markupArrowSymbol, func() { open(true) })
	if choice.Challenge == "" {
		mobileRow("另存为…", download, "", downloadSymbol, save)
	}
	secondaryAction("取消", cancel)
}

func (a *mobileApp) openLinkedFile(parent *mygo.Window, source domain.Session, sourcePath string, p *mobileLinkedPreview) {
	if !a.visibleLinkSource(parent, source) {
		return
	}
	r := &reviewState{parent: parent, session: source, linked: p}
	if p.choice == nil && (mobileMarkdownFile(p.target, p.file.Resource.MIME) || (p.position.Line > 0 && app.IsHTMLFile(p.target))) {
		a.showLinkedFile(r, sourcePath)
		return
	}
	show := func() {
		if p.choice != nil {
			f := p.file.Resource
			if p.system {
				a.callUIKit("openSystemFile", mobilePreviewArgs(parent, p.file.Path, f.Name, f.MIME), nil)
				return
			}
			if p.reader != nil || !(strings.HasPrefix(f.MIME, "image/") || f.MIME == "application/pdf") {
				a.showLinkedFile(r, sourcePath)
				return
			}
		}
		if p.file.Path == "" || p.req.err != "" || mobileMarkdownFile(p.file.Resource.Name, p.file.Resource.MIME) {
			a.showLinkedFile(r, sourcePath)
			return
		}
		a.tryNativeFilePreview(parent, p.file.Path, p.file.Resource.Name, p.file.Resource.MIME, func(shown *bool, err error) {
			if a.visibleLinkSource(parent, source) && (err != nil || shown != nil && !*shown) {
				a.showLinkedFile(r, sourcePath)
			}
		})
	}
	if p.file.Path != "" {
		show()
	} else if a.preview {
		a.loadLinkedFile(r, show)
	} else {
		transfer := a.beginFileTransfer(parent, source, path.Base(p.target), p.stop)
		p.transfer = transfer
		if p.snapshot != nil {
			transfer.total.Store(p.snapshot.Size)
		}
		a.loadLinkedFile(r, func() {
			if a.splitRoot().filePreviewTransfer != transfer {
				return
			}
			p.transfer = nil
			if p.req.err != "" {
				transfer.problem = p.req.err
				transfer.retry = func() { a.openLinkedFile(parent, source, sourcePath, p) }
				if p.retryChoice != nil {
					transfer.retry = p.retryChoice
				}
				a.bump(a.signals().overlayRev)
				return
			}
			transfer.finish()
			show()
		})
	}
}

func (a *mobileApp) showLinkedFile(r *reviewState, sourcePath string) {
	parent, p := r.parent, r.linked
	if a.wide && parent == a.detail {
		if current := a.review; current != nil && current.session.ID == r.session.ID &&
			current.linked != nil && current.linked.file.Resource.Path == sourcePath && sourcePath != "" {
			r.previous = current
		}
		a.replaceReview(r)
	} else {
		window := a.page(path.Base(p.target), func() { a.linkedFileView(r, nil) })
		r.parent = window
		window.OnClosed(p.stop)
		a.pushNative(parent, window)
	}
	if p.file.Path == "" && p.req.err == "" {
		a.loadLinkedFile(r, nil)
	}
	a.refresh()
}

func (a *mobileApp) loadLinkedFile(r *reviewState, ready func()) {
	p := r.linked
	if p.req.busy {
		return
	}
	if a.preview {
		if file := a.previewLinkedResource; file.Path != "" && p.target == file.Resource.Path {
			p.apply(file, "", false)
		} else {
			file, text, err := previewLinkedFile(p.target)
			if err != nil {
				p.req.err = err.Error()
			} else {
				p.apply(file, text, true)
			}
		}
		if ready != nil {
			ready()
		}
		a.refresh()
		return
	}
	if !a.model.Connected || a.controller == nil || a.directory == "" {
		p.req.err = "连接所属设备后再打开文件"
		if ready != nil {
			ready()
		}
		a.refresh()
		return
	}
	device, owner, epoch := a.model.Snapshot.DeviceID, a.controller, a.model.ConnectionEpoch
	dir := filepath.Join(a.directory, "cache", "linked-files")
	staging := filepath.Join(a.directory, "attachments")
	name, snapshot := p.target, p.snapshot
	transfer := p.transfer
	target := app.RemoteAttachmentTarget(device, r.session.WorkspaceID, owner.DialDeviceStream)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	unregister := r.parent.OnClosed(cancel)
	p.cancel = cancel
	p.req.busy, p.req.err = true, ""
	a.refresh()
	go func() {
		var file app.LinkedFile
		var err error
		if snapshot == nil {
			var progress func(domain.FileResource, int64)
			if transfer != nil {
				progress = func(resource domain.FileResource, done int64) {
					transfer.total.Store(resource.Size)
					transfer.done.Store(done)
				}
			}
			if p.choice != nil {
				file, err = target.FetchChosenFile(ctx, dir, r.session.ID, *p.choice, progress)
			} else {
				file, err = target.FetchFile(ctx, dir, r.session.ID, name, progress)
			}
		} else {
			// Resolve by the saved attachment identity. The original file may
			// have moved or changed since the tool completed.
			var progress func(int64)
			if transfer != nil {
				progress = transfer.done.Store
			}
			file.Path, err = target.DownloadProgress(ctx, attachments.New(staging), *snapshot, progress)
			file.Resource = domain.FileResource{Name: snapshot.Name, MIME: snapshot.MIME, Size: snapshot.Size}
		}
		var text string
		var isText bool
		if err == nil && file.Resource.Size <= 2<<20 && !strings.HasPrefix(file.Resource.MIME, "image/") {
			data, readErr := os.ReadFile(file.Path)
			if readErr == nil && utf8.Valid(data) && !bytes.ContainsRune(data, 0) {
				text, isText = string(data), true
			}
		}
		mygo.RunOnMain(func() {
			defer cancel()
			unregister()
			if ctx.Err() == context.Canceled || p.cancel == nil || !a.pageCurrent(r.parent) ||
				(ready == nil && r.parent == a.detail && a.review != r) ||
				(ready != nil && !a.visibleLinkSource(r.parent, r.session)) {
				if transfer != nil {
					transfer.finish()
				}
				return
			}
			p.cancel = nil
			p.req.busy = false
			if owner != a.controller || epoch != a.model.ConnectionEpoch {
				p.req.err = "连接已改变，请重试"
			} else if err != nil {
				p.req.err = err.Error()
			} else {
				p.apply(file, text, isText)
				if ready == nil && r.parent != a.detail {
					r.parent.SetTitle(file.Resource.Name)
				}
			}
			if ready != nil {
				ready()
			}
			a.refresh()
		})
	}()
}

func (p *mobileLinkedPreview) apply(file app.LinkedFile, text string, isText bool) {
	p.file, p.text = file, text
	if !isText {
		return
	}
	p.markdown = mobileMarkdownFile(file.Resource.Name, file.Resource.MIME)
	p.mode = "源码"
	if p.markdown && p.position.Line == 0 {
		p.mode = "预览"
	}
	buffer := editor.NewBuffer(text)
	buffer.SetLanguage(editor.LanguageFor(file.Resource.Name))
	p.reader = &editor.State{
		Buffer: buffer, ReadOnly: true, SoftWrap: true, NoActiveLine: true, NoScrollPastEnd: true,
		NoIndentGuides: true, Label: "文件内容：" + file.Resource.Name,
	}
	if p.position.Line > 0 {
		p.first = min(p.position.Line, buffer.LineCount())
		p.last = min(max(p.position.LastLine, p.first), buffer.LineCount())
		p.reader.GoTo(editor.Pos{Line: p.first - 1, Col: max(p.position.Column-1, 0)})
	}
}

func (a *mobileApp) linkedFileView(r *reviewState, close func()) {
	c := ui.Current()
	p := r.linked
	root := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.Background(mobilePalette.canvas))
	root.Children(func() {
		if close != nil {
			ui.Row().Style(s.MinHeight(55), s.Padding(0, 8, 0, 8), s.Gap(5), s.Align(s.Center)).Children(func() {
				if r.previous != nil {
					iconButton("返回上一个文件", backSymbol, toolbarIconSize, func() { a.replaceReview(r.previous); a.refresh() })
				}
				oneLine(path.Base(p.target), conversationTitle, mobilePalette.ink).Style(s.Grow(1), s.Padding(0, 8, 0, 8), s.FontWeight(650))
				iconButton("关闭文件预览", closeSymbol, toolbarIconSize, close)
			})
		}
		ui.Dynamic(func() {
			_ = a.signals().reviewRev.Get()
			_ = a.signals().appearanceSig.Get()
			_ = c.Theme()
			prefs := c.Preferences()
			ink := palette()
			mobilePageContent(4).Style(s.Gap(5)).Children(func() {
				if p.snapshot != nil {
					oneLine(snapshotSize(p.snapshot.Size), captionTextSize, mobilePalette.secondary)
				} else {
					oneLine(p.target, captionTextSize, mobilePalette.secondary).Style(s.Font("monospace"))
				}
				if p.first != 0 {
					location := fmt.Sprintf("第 %d 行", p.first)
					if p.last > p.first {
						location = fmt.Sprintf("第 %d–%d 行", p.first, p.last)
					} else if p.position.Column > 0 {
						location = fmt.Sprintf("第 %d 行，第 %d 列", p.first, p.position.Column)
					}
					label(location, captionTextSize, mobilePalette.secondary)
				}
				if p.markdown {
					mobileSegments([]mobileSegment{{title: "预览"}, {title: "源码"}},
						func() string {
							_ = a.signals().reviewRev.Get()
							return p.mode
						}, func(title string) {
							p.mode = title
							a.bump(a.signals().reviewRev)
						})
				}
				if p.req.busy {
					ui.Row().Key("loading-file").Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Spinner().Style(s.Width(14), s.Height(14), s.TextColor(mobilePalette.secondary)).PassThrough(true)
						oneLine("正在读取文件…", captionTextSize, mobilePalette.secondary).Style(s.Grow(1))
						action("取消", func() {
							p.stop()
							p.req.err = "已取消读取"
							a.bump(a.signals().reviewRev)
						}).Style(s.Padding(0, 4, 0, 4))
					})
				} else if p.req.err != "" {
					p.req.status()
					action("重新读取", func() { a.loadLinkedFile(r, nil) }).Style(s.AlignSelf(s.Start))
				}
			})
			mobileSettingsPanel(func() (string, int) {
				_ = a.signals().reviewRev.Get()
				switch {
				case p.mode == "预览":
					return "preview", 0
				case p.reader != nil:
					return "source", 1
				default:
					return "fallback", 0
				}
			}, func(tab string) {
				switch tab {
				case "preview":
					ui.ScrollView().Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
						mobileContent(contentMaxWidth).Style(s.Padding(8, pageInset, 24, pageInset)).Children(func() {
							p.options.WrapCode = true
							p.options.Theme = mobileMarkdownTheme(markdown.Theme{FontSize: bodyTextSize * prefs.TextScale, CodeFont: a.codeFont()})
							if p.file.Resource.Path != "" {
								a.bindMobileFileLinks(r.parent, r.session, p.file.Resource.Path, &p.options)
								a.bindMobileMarkdownImages(r.parent, r.session, p.file.Resource.Path, &p.options, nil)
							}
							a.bindMobileDiagrams(root, p.target, &p.options)
							markdown.View(p.text, &p.options).Selectable()
						})
					})
				case "source":
					if p.reader == nil {
						return
					}
					p.reader.Font = editor.Font{Family: a.codeFont(), Size: captionTextSize * prefs.TextScale}
					p.reader.Theme = editor.DefaultTheme(c.Theme())
					p.reader.Theme.Background, p.reader.Theme.Text = ink.canvas, ink.ink
					if p.first != 0 {
						p.reader.LineBackgrounds = []editor.LineBackground{{First: p.first - 1, Last: p.last - 1, Color: ink.inset}}
					}
					p.reader.Refresh()
					editor.View(p.reader).Style(s.Grow(1), s.Basis(0), s.MinHeight(0))
				default:
					if p.file.Path != "" {
						reason := "当前文件不支持内联文本预览"
						if p.file.Resource.Size > 2<<20 {
							reason = fmt.Sprintf("文件大小 %s（超过 2 MB），不支持内联预览", snapshotSize(p.file.Resource.Size))
						}
						ui.Column().Key("fallback-preview").Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Padding(24, pageInset), s.Align(s.Center), s.Justify(s.Center), s.Gap(10)).Children(func() {
							ui.Icon(filesSymbol).Style(s.Width(28), s.Height(28), s.TextColor(mobilePalette.secondary)).PassThrough(true)
							oneLine(p.file.Resource.Name, bodyTextSize, mobilePalette.ink).Style(s.FontWeight(600))
							label(reason, captionTextSize, mobilePalette.secondary)
						})
					} else {
						ui.Spacer()
					}
				}
			})
			if p.file.Path != "" {
				mobileContent(contentMaxWidth).Style(s.Padding(4, pageInset, 8, pageInset)).Children(func() {
					ui.Row().Style(s.Wrap(true), s.Gap(8)).Children(func() {
						if !mobileMarkdownFile(p.file.Resource.Name, p.file.Resource.MIME) {
							action("原生预览", func() {
								a.openNativeFilePreview(r.parent, p.file.Path, p.file.Resource.Name, p.file.Resource.MIME)
							})
						}
						action("另存为…", func() {
							go func() {
								saved, err := mygo.Dialog.SaveCopy(p.file.Path, p.file.Resource.Name)
								mygo.RunOnMain(func() {
									if err != nil {
										p.req.err = "另存为失败：" + err.Error()
										a.bump(a.signals().reviewRev)
									} else if saved != "" {
										c.AddToast(ui.Toast{ID: "file-saved", Title: "已保存文件", Timeout: 1800 * time.Millisecond})
									}
								})
							}()
						})
					})
				})
			}
		})
	})
}
