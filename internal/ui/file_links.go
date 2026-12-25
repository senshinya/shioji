package ui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/app"
	"shioji/internal/attachments"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type fileLinkState struct {
	action                                 fileLinkAction
	choice                                 *protocol.FileChoice
	snapshot                               *domain.Attachment
	previewSnapshot                        func()
	connection                             string
	origin                                 n.Rect
	thumbnail                              n.ImageSource
	session, workspace, epoch, path, error string
	destination                            string
	loading, saving, openPending           bool
	cancel                                 context.CancelFunc
	bytes, total                           atomic.Int64
	result                                 *app.LinkedFile
	position                               fileLinkPosition
}

type fileLinkAction uint8

const (
	fileLinkPreview fileLinkAction = iota
	fileLinkSave
	fileLinkOpen
	fileLinkBrowser
)

type fileLinkPosition = app.FileLinkPosition

func fileLinkPath(dest string) (string, error) {
	path, _, err := app.FileLinkTarget(dest)
	return path, err
}

func fileLinkTarget(dest string) (string, fileLinkPosition, error) {
	return app.FileLinkTarget(dest)
}
func (v *View) fileLinkCurrent(s *fileLinkState) bool {
	if v.parent != nil && v.parent.Model.SecondarySessionID != s.session {
		return false
	}
	return v.fileLink == s && (s.connection == "" || s.connection == v.Model.WorkspaceConnection(s.workspace)) && v.Model.SessionID == s.session && v.Model.ConnectionEpoch == s.epoch && v.Model.Details[s.session].Session.WorkspaceID == s.workspace
}
func (v *View) bindMarkdownLinks(options *markdown.Options) {
	bindMermaid(options, &v.mermaid, v.Model.SessionID+"|"+v.Model.ConnectionEpoch, true)
	if v.mermaid != nil {
		v.mermaid.onHeightDelta = func(float32) {
			if list := v.lists[v.Model.SessionID]; list != nil {
				list.ClearFollowAnimation()
			}
		}
	}
	sig := v.signals()
	n.Watch(func() string {
		sid := sig.activeSessionID.Get()
		// A first history page can supply the owning session after selection
		// without changing the composer. Refresh before replies copy the options.
		_ = v.transcriptRev(sid).Get()
		_ = sig.composerRev.Get()
		s := v.Model.Details[sid].Session
		return sid + "\x00" + s.WorkspaceID + "\x00" + v.Model.ConnectionEpoch + "\x00" + s.Context.CWD + "\x00" + strings.Join(s.Context.AdditionalDirectories, "\x00")
	}, func(_, _ string) {
		source := v.Model.Details[v.Model.SessionID].Session
		v.bindMarkdownImages(options, source)
		v.bindMarkdownDestinations(options, source)
	})
}

// The shared Markdown options outlive the session that mounted the window.
// Bind each copy to the displayed session, including its context menu.
func (v *View) bindMarkdownDestinations(options *markdown.Options, source domain.Session) {
	c := n.Current()
	anchorSig := n.NewSignal("")
	options.Anchor = anchorSig.Get
	options.LinkMenu = v.forwardLinkMenu(source)
	options.OnLink = func(dest string) {
		if v.tryOpenArtideckLink(dest) {
			v.Sync()
			return
		}
		if n.SafeToOpen(dest) {
			c.OpenURL(dest)
			return
		}
		if strings.HasPrefix(dest, "#") {
			if anchorSig.Peek() == dest {
				anchorSig.Set("")
			}
			anchorSig.Set(dest)
			return
		}
		path, position, err := fileLinkTarget(dest)
		if err != nil {
			v.Model.Error = err.Error()
			v.Sync()
			return
		}
		v.startFileDestination(source, path, fileLinkPreview, position, dest)
	}
}
func (v *View) linkedFileDirectory() string {
	return filepath.Join(filepath.Dir(v.StatePath), "cache", "linked-files")
}
func (v *View) cancelFileLink() {
	if s := v.fileLink; s != nil {
		if s.cancel != nil {
			s.cancel()
		}
		v.fileLink = nil
		v.bump(v.signals().overlayRev)
	}
}

func (v *View) startFileLink(source domain.Session, path string) {
	v.startLinkResource(source, path, fileLinkPreview)
}

func (v *View) startLinkResource(source domain.Session, path string, action fileLinkAction) {
	v.startFileDestination(source, path, action, fileLinkPosition{}, "")
}

func (v *View) startFileDestination(source domain.Session, path string, action fileLinkAction, position fileLinkPosition, dest string) {
	if action != fileLinkSave && position.Line == 0 && app.IsHTMLFile(path) && !strings.HasPrefix(path, "http://") && !strings.HasPrefix(path, "https://") {
		action = fileLinkBrowser
	}
	s := &fileLinkState{action: action, session: source.ID, workspace: source.WorkspaceID, epoch: v.Model.ConnectionEpoch, path: path, loading: true}
	s.position, s.destination = position, dest
	s.connection = v.Model.WorkspaceConnection(s.workspace)
	v.cancelFileLink()
	v.fileLink = s
	v.startLinkedFile(source, s)
}

func (v *View) startLinkedFile(source domain.Session, s *fileLinkState) {
	if v.attachmentPreview != nil {
		v.attachmentPreview.close()
	}
	s.loading = true
	v.bump(v.signals().overlayRev)
	if v.Controller == nil || v.StatePath == "" || !v.Model.Connected {
		s.loading = false
		s.error = "设备未连接，无法读取文件"
		v.bump(v.signals().overlayRev)
		return
	}
	target, err := v.Model.AttachmentTarget(v.Controller.Directory, source.WorkspaceID)
	if err != nil {
		s.loading = false
		s.error = err.Error()
		v.bump(v.signals().overlayRev)
		return
	}
	inspect := s.choice == nil && s.action != fileLinkSave && !strings.HasPrefix(s.path, "http://") && !strings.HasPrefix(s.path, "https://")
	timeout := 10 * time.Minute
	if inspect {
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	s.cancel = cancel
	if !inspect && s.action == fileLinkBrowser {
		v.openLinkedHTML(ctx, target, s)
		return
	}
	directory, controller := v.linkedFileDirectory(), v.Controller
	var cache *app.AttachmentCache
	var originals *attachments.Repository
	if s.snapshot != nil {
		cache, originals = v.displayCache(), v.staging()
	}
	path, action := s.path, s.action
	v.Controller.AttachmentTask(func() app.Update {
		defer cancel()
		var result app.LinkedFile
		if target.SSH != nil {
			var routed = *target.SSH
			routed, err = controller.TailnetSSH(routed)
			target.SSH = &routed
		}
		if inspect {
			var choice protocol.FileChoice
			if err == nil {
				choice, err = target.InspectFile(ctx, source.ID, path)
			}
			return func(*app.Model) {
				if !v.fileLinkCurrent(s) {
					return
				}
				s.loading = false
				if err != nil {
					s.error = err.Error()
				} else {
					s.choice = &choice
				}
				v.bump(v.signals().overlayRev)
			}
		}
		if err == nil {
			progress := func(meta domain.FileResource, done int64) { s.total.Store(meta.Size); s.bytes.Store(done) }
			if s.snapshot != nil {
				if s.snapshot.Kind == domain.ToolAudioResource {
					result, err = cache.LinkedAudio(ctx, target, originals, *s.snapshot, directory)
				} else {
					result, err = cache.LinkedSnapshot(ctx, target, originals, *s.snapshot, directory)
				}
			} else if s.choice != nil {
				result, err = target.FetchChosenFile(ctx, directory, source.ID, *s.choice, progress)
			} else if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
				result, err = target.FetchURL(ctx, directory, path, progress)
			} else {
				result, err = target.FetchFile(ctx, directory, source.ID, path, progress)
			}
		}
		var preview *attachmentPreview
		if err == nil && ctx.Err() == nil && action == fileLinkPreview {
			preview, err = prepareLinkedPreview(result, source.WorkspaceID, source.ID, s.epoch)
			if preview != nil {
				preview.Position = s.position
				if s.thumbnail != nil {
					preview.Source, preview.Image, preview.Thumbnail = s.origin, s.thumbnail, s.thumbnail
					preview.Origin = &attachmentPreviewOrigin{Radius: 8}
				}
				if preview.isMarkdown() && s.position.Line > 0 {
					preview.Markdown = &markdownPreview{mode: "source"}
				}
			}
		}
		if err == nil {
			err = ctx.Err()
		}
		return func(*app.Model) {
			if !v.fileLinkCurrent(s) {
				return
			}
			s.loading = false
			if err != nil {
				s.error = err.Error()
				v.bump(v.signals().overlayRev)
				return
			}
			s.result = &result
			if action == fileLinkSave {
				v.saveLinkedFile(s)
				return
			}
			if action == fileLinkOpen {
				v.openLinkedFile(s)
				return
			}
			if preview != nil {
				v.fileLink = nil
				v.attachmentPreview = preview
				return
			}
			s.error = "此文件无法在 Shioji 中预览"
			v.bump(v.signals().overlayRev)
		}
	})
}

// Ask Launch Services for the HTTPS handler. The HTML document association
// can point at an editor instead of the user's preferred browser.
var openHTMLInBrowser = func(ctx context.Context, address string) error {
	browser, err := mygo.Shell.DefaultApp("https://localhost/")
	if err != nil {
		return err
	}
	return exec.CommandContext(ctx, "/usr/bin/open", "-a", browser.Path, "-u", address).Run()
}

func (v *View) openLinkedHTML(ctx context.Context, target app.AttachmentTarget, s *fileLinkState) {
	controller := v.Controller
	connection := v.Model.WorkspaceConnection(s.workspace)
	finish := func(err error) app.Update {
		return func(*app.Model) {
			s.cancel()
			if !v.fileLinkCurrent(s) {
				return
			}
			s.loading = false
			if err != nil {
				s.error = "无法打开网页：" + err.Error()
			} else {
				v.fileLink = nil
			}
			v.bump(v.signals().overlayRev)
		}
	}
	controller.AttachmentTask(func() app.Update {
		var page *url.URL
		var err error
		if connection == "local" {
			var path string
			path, err = target.ResolveLocalHTML(ctx, s.session, s.path)
			page = &url.URL{Scheme: "file", Path: path}
		} else {
			page, err = controller.RemoteHTMLPreview(ctx, connection, target, s.session, s.path)
		}
		if err != nil {
			return finish(err)
		}
		address := app.HTMLPreviewAddress(page, s.destination)
		return func(*app.Model) {
			if !v.fileLinkCurrent(s) {
				s.cancel()
				return
			}
			if v.Model.WorkspaceConnection(s.workspace) != connection {
				v.cancelFileLink()
				return
			}
			controller.AttachmentTask(func() app.Update {
				return finish(openHTMLInBrowser(ctx, address))
			})
		}
	})
}

func prepareLinkedPreview(result app.LinkedFile, workspace, session, epoch string) (*attachmentPreview, error) {
	return prepareLinkedFile(result, workspace, session, epoch, false)
}

func prepareLinkedFile(result app.LinkedFile, workspace, session, epoch string, thumbnail bool) (*attachmentPreview, error) {
	meta := result.Resource
	if systemFilePreview(result.Path) && !strings.HasPrefix(meta.MIME, "image/") {
		return nil, nil
	}
	if meta.Size < 0 || meta.Size > 8<<20 {
		return nil, nil
	}
	data, err := os.ReadFile(result.Path)
	if err != nil {
		return nil, err
	}
	a, err := attachments.Describe(meta.Name, data)
	if len(data) == 0 && markdownFileName(meta.Name) {
		hash := sha256.Sum256(data)
		a = domain.Attachment{ID: domain.NewID(), Name: meta.Name, MIME: "text/plain", SHA256: hex.EncodeToString(hash[:])}
		err = nil
	}
	if err != nil {
		return nil, nil
	}
	if a.SHA256 != result.SHA256 || a.Size != meta.Size {
		return nil, errors.New("文件副本已改变，请重新打开")
	}
	p := &attachmentPreview{Attachment: a, WorkspaceID: workspace, LocalPath: result.Path, SourcePath: meta.Path, SourceSessionID: session, SourceEpoch: epoch, presence: previewOpening}
	if strings.HasPrefix(a.MIME, "image/") {
		if thumbnail {
			p.LoadedImage, err = decodeAttachmentBitmap(bytes.NewReader(data), 512)
		} else {
			p.LoadedImage, p.gif, err = decodePreviewImage(data, a.MIME)
		}
	} else {
		p.Text = string(data)
	}
	return p, err
}

func systemFilePreview(path string) bool {
	// Launch Services chooses the handler from the cached filename. Infer its
	// type locally: a peer's MIME must never authorize an executable extension.
	mime, _, err := mime.ParseMediaType(mime.TypeByExtension(strings.ToLower(filepath.Ext(path))))
	if err != nil {
		return false
	}
	return strings.HasPrefix(mime, "video/") || strings.HasPrefix(mime, "audio/") || strings.HasPrefix(mime, "image/") || mime == "application/pdf" || mime == "application/rtf" || strings.HasPrefix(mime, "application/vnd.openxmlformats-officedocument.") || strings.HasPrefix(mime, "application/vnd.oasis.opendocument.")
}
func (v *View) openLinkedFile(s *fileLinkState) {
	if !v.fileLinkCurrent(s) || s.result == nil || !(systemFilePreview(s.result.Path) || s.action == fileLinkOpen && defaultFileApplication(s.result.Path)) {
		return
	}
	s.openPending = true
	v.bump(v.signals().overlayRev)
}

func defaultFileApplication(path string) bool {
	if systemFilePreview(path) {
		return true
	}
	// Launch Services sees a cached file's extension, not the peer's MIME.
	// Only explicit document/source types extend left-click's media preview.
	switch strings.ToLower(filepath.Ext(path)) {
	case ".txt", ".thrift", ".proto", ".md", ".markdown", ".go", ".rs", ".c", ".h", ".cc", ".cpp", ".hpp", ".swift", ".css", ".html", ".htm", ".json", ".yaml", ".yml", ".toml", ".xml", ".csv", ".tsv", ".log", ".sql", ".tex":
		return true
	}
	return false
}
func (v *View) fileLinkDialog(t *n.Theme) {
	c := n.Current()
	// Browser previews need no download UI. Only show the dialog on failure.
	visible := func() bool {
		s := v.fileLink
		return s != nil && (s.action != fileLinkBrowser || !s.loading)
	}
	open := n.NewSignal(visible())
	n.Watch(v.signals().overlayRev.Get, func(_, _ uint64) {
		s := v.fileLink
		if s != nil && !v.fileLinkCurrent(s) {
			v.cancelFileLink()
			s = nil
		}
		if s != nil && s.openPending && s.result != nil {
			s.openPending = false
			address := (&url.URL{Scheme: "file", Path: s.result.Path}).String()
			c.OpenURLThen(address, func(err error) {
				if !v.fileLinkCurrent(s) {
					return
				}
				if err != nil {
					s.error = "无法打开文件：" + err.Error()
				} else {
					v.fileLink = nil
				}
				v.bump(v.signals().overlayRev)
			})
		}
		open.Set(visible())
	})
	n.Watch(open.Get, func(isOpen, wasOpen bool) {
		if wasOpen && !isOpen && visible() {
			v.cancelFileLink()
		}
	})
	compactDialog(t, open, 360, func(panel n.Element) {
		panel.Label("文件链接")
		panel.Children(func() {
			bodyFrame := n.Column().Key("file-link-height-frame").Style(style.Width(style.Fill), style.Overflow(style.Clip))
			animatedContentHeight(bodyFrame, func() bool { return true }, 180*time.Millisecond, func() {
				n.Column().Key("file-link-body").Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					n.Dynamic(func() {
						_ = v.signals().overlayRev.Get()
						s := v.fileLink
						if s == nil {
							return
						}
				if s.choice != nil && !s.loading && s.result == nil && s.error == "" {
					v.fileOpenChoice(t, s)
					return
				}
				n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					title := filepath.Base(s.path)
					if s.result != nil {
						title = s.result.Resource.Name
					}
					n.Text(title).Style(style.FontSize(14), style.MinWidth(0), style.Grow(1), style.SingleLine(true), style.Ellipsis("…")).Tooltip(s.path)
					iconButton(closeIcon, "关闭文件链接").OnClick(func() {
						v.cancelFileLink()
					})
				})
				if s.loading {
					progressTick := n.NewSignal(uint64(0))
					var cancel func()
					var tick func()
					tick = func() {
						cancel = c.After(80*time.Millisecond, func() {
							progressTick.Update(func(x uint64) uint64 { return x + 1 })
							if s.loading && v.fileLinkCurrent(s) {
								tick()
							}
						})
					}
					tick()
					n.OnCleanup(func() {
						if cancel != nil {
							cancel()
						}
					})
					n.Text(func() string {
						_ = progressTick.Get()
						total, done := s.total.Load(), s.bytes.Load()
						if total > 0 {
							return "已下载 " + storageCapacity(done) + " / " + storageCapacity(total)
						}
						if done > 0 {
							return "已下载 " + storageCapacity(done)
						}
						return "正在连接所属设备…"
					}).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
					n.Show(func() bool {
						_ = progressTick.Get()
						return s.total.Load() > 0
					}, func() {
						n.ProgressBar(func() float64 {
							_ = progressTick.Get()
							total := s.total.Load()
							if total <= 0 {
								return 0
							}
							return float64(s.bytes.Load()) / float64(total)
						}).Style(style.Width(style.Fill))
					})
					configurationAction("取消").Style(style.MarginStart(-configurationHoverInset)).Label("取消文件下载").OnClick(func() {
						v.cancelFileLink()
					})
					return
				}
				if s.error != "" {
					n.Text(s.error).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
				}
				if s.result != nil {
					n.Text(storageCapacity(s.result.Resource.Size)).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
					n.Row().Style(style.AlignSelf(style.Stretch), style.Margin(0, -8, 0, -8), style.Wrap(true), style.Justify(style.SpaceBetween), style.Gap(8)).Children(func() {
						if defaultFileApplication(s.result.Path) {
							configurationAction(systemFileLabel).OnClick(func() {
								s.action = fileLinkOpen
								v.openLinkedFile(s)
							})
						}
						configurationAction("打开所在文件夹").OnClick(func() {
							address := (&url.URL{Scheme: "file", Path: filepath.Dir(s.result.Path)}).String()
							c.OpenURLThen(address, func(err error) {
								if v.fileLinkCurrent(s) && err != nil {
									s.error = err.Error()
									v.bump(v.signals().overlayRev)
								}
							})
						})
						configurationAction("另存到本机").Disabled(s.saving).OnClick(func() {
							v.saveLinkedFile(s)
						})
					})
				} else {
					configurationAction("重试").Style(style.MarginStart(-configurationHoverInset)).OnClick(func() {
						if s.snapshot != nil {
							v.chooseSnapshot(*s.snapshot, s.previewSnapshot)
						} else {
							v.startFileDestination(v.Model.Details[s.session].Session, s.path, s.action, s.position, s.destination)
						}
					})
				}
					})
				})
			})
		})
	})
}
func (v *View) saveLinkedFile(s *fileLinkState) {
	if s.saving || s.result == nil || v.Controller == nil {
		return
	}
	s.saving = true
	v.bump(v.signals().overlayRev)
	source, name, parent := s.result.Path, s.result.Resource.Name, v.nativeWindow
	v.Controller.AttachmentTask(func() app.Update {
		destination, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: parent, Title: "另存为", DefaultPath: name, CreateDirectories: true})
		if err == nil && destination != "" {
			err = copyLinkedFile(source, destination)
		}
		return func(*app.Model) {
			s.saving = false
			if v.fileLinkCurrent(s) && err != nil {
				s.error = err.Error()
			} else if v.fileLinkCurrent(s) && s.action == fileLinkSave {
				v.cancelFileLink()
			}
			v.bump(v.signals().overlayRev)
		}
	})
}
func copyLinkedFile(source, destination string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.CreateTemp(filepath.Dir(destination), ".shioji-save-*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	defer out.Close()
	if _, err = io.Copy(out, in); err != nil {
		return err
	}
	if err = out.Sync(); err != nil {
		return err
	}
	if err = out.Close(); err != nil {
		return err
	}
	return os.Rename(out.Name(), destination)
}
