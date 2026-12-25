package ui

import (
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

var filesTreeIcon = svg("M3 5.5A1.5 1.5 0 0 1 4.5 4h3.9a1.5 1.5 0 0 1 1.15.54l.9 1.08c.28.34.7.53 1.15.53h3.9A1.5 1.5 0 0 1 17 7.65v6.85A1.5 1.5 0 0 1 15.5 16h-11A1.5 1.5 0 0 1 3 14.5v-9Z")
var fileItemIcon = svg("M5 3h6l4 4v10a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1Zm5 1v4h4")
var openExternalIcon = svg("M11 4h5v5M16 4l-7 7M14 11v4a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h4")

type workspaceFilesState struct {
	rev             *n.Signal[uint64]
	filterSig       *n.Signal[string]
	commentDraftSig *n.Signal[string]

	Root        string
	Expanded    map[string]bool
	Dirs        map[string][]protocol.WorkspaceFileEntry
	LoadingDirs map[string]bool
	Error       string
	Filter      string
	ShowHidden  bool

	SelectedPath  string
	ViewerContent *protocol.WorkspaceFileContent
	ViewerLoading bool
	ViewerError   string
	ViewerRequest uint64
	DirGeneration uint64
	cachedSource  string
	cachedLines   []string

	// Read-only line selection for inserting inline comments into the composer.
	SelectStartLine int
	SelectEndLine   int
	CommentOpen     bool
	CommentDraft    string
}

func (fb *workspaceFilesState) signal() *n.Signal[uint64] {
	if fb.rev == nil {
		fb.rev = n.NewSignal(uint64(0))
	}
	return fb.rev
}

func (fb *workspaceFilesState) bump() {
	sig := fb.signal()
	sig.Set(sig.Peek() + 1)
}

func (fb *workspaceFilesState) filterSignal() *n.Signal[string] {
	if fb.filterSig == nil {
		fb.filterSig = n.NewSignal(fb.Filter)
	}
	return fb.filterSig
}

func (fb *workspaceFilesState) commentDraftSignal() *n.Signal[string] {
	if fb.commentDraftSig == nil {
		fb.commentDraftSig = n.NewSignal(fb.CommentDraft)
	}
	return fb.commentDraftSig
}

type workspaceFileRow struct {
	Entry protocol.WorkspaceFileEntry
	Depth int
}

func (s *changesState) filesBrowser() *workspaceFilesState {
	if s.FilesBrowser == nil {
		s.FilesBrowser = &workspaceFilesState{
			Expanded:    map[string]bool{"": true},
			Dirs:        map[string][]protocol.WorkspaceFileEntry{},
			LoadingDirs: map[string]bool{},
		}
	}
	return s.FilesBrowser
}

func (v *View) loadWorkspaceFilesDir(state *changesState, dir string, force bool) {
	fb := state.filesBrowser()
	m := v.Model
	if v.Controller == nil || !m.Connected || m.WorkerMinor < protocol.WorkspaceFilesMinor || m.WorkspaceID == "" {
		return
	}
	if !force {
		if _, loaded := fb.Dirs[dir]; loaded {
			return
		}
	}
	if force && dir == "" {
		fb.DirGeneration++
		clear(fb.LoadingDirs)
	} else if fb.LoadingDirs[dir] {
		return
	}
	dirGen := fb.DirGeneration
	fb.LoadingDirs[dir] = true
	if dir == "" {
		fb.Error = ""
	}
	fb.bump()
	wsID, sessID := m.WorkspaceID, m.SessionID
	connID := m.WorkspaceConnection(wsID)
	v.do(app.Job{
		ConnectionID: connID,
		Method:       "workspace.files.list",
		Input: protocol.WorkspaceFilesQuery{
			WorkspaceID: wsID,
			SessionID:   sessID,
			Path:        dir,
			ShowHidden:  fb.ShowHidden,
		},
		Apply: func(m *app.Model, body json.RawMessage, err error) {
			if fb.DirGeneration != dirGen {
				return
			}
			delete(fb.LoadingDirs, dir)
			if err != nil {
				if dir == "" {
					fb.Error = err.Error()
				}
				fb.bump()
				v.bump(v.signals().inspectorRev)
				return
			}
			var res protocol.WorkspaceFilesResult
			if decErr := json.Unmarshal(body, &res); decErr != nil {
				if dir == "" {
					fb.Error = decErr.Error()
				}
				fb.bump()
				v.bump(v.signals().inspectorRev)
				return
			}
			if res.Root != "" {
				fb.Root = res.Root
			}
			fb.Dirs[dir] = res.Entries
			if dir == "" {
				fb.Error = ""
			}
			fb.bump()
			v.bump(v.signals().inspectorRev)
		},
	})
}

func (v *View) openWorkspaceFileReadOnly(state *changesState, relPath string) {
	fb := state.filesBrowser()
	m := v.Model
	fb.ViewerRequest++
	reqID := fb.ViewerRequest
	fb.SelectedPath = relPath
	fb.ViewerLoading = true
	fb.ViewerError = ""
	fb.ViewerContent = nil
	fb.cachedSource = ""
	fb.cachedLines = nil
	fb.SelectStartLine, fb.SelectEndLine = 0, 0
	fb.CommentOpen = false
	fb.CommentDraft = ""
	fb.commentDraftSignal().Set("")
	if v.Controller == nil || !m.Connected || m.WorkerMinor < protocol.WorkspaceFilesMinor || m.WorkspaceID == "" {
		fb.ViewerLoading = false
		fb.ViewerError = "当前未连接到所属设备执行服务"
		fb.bump()
		return
	}
	fb.bump()
	wsID, sessID := m.WorkspaceID, m.SessionID
	connID := m.WorkspaceConnection(wsID)
	v.do(app.Job{
		ConnectionID: connID,
		Method:       "workspace.files.read",
		Input: protocol.WorkspaceFileReadQuery{
			WorkspaceID: wsID,
			SessionID:   sessID,
			Path:        relPath,
		},
		Apply: func(m *app.Model, body json.RawMessage, err error) {
			if fb.ViewerRequest != reqID || fb.SelectedPath != relPath {
				return
			}
			fb.ViewerLoading = false
			if err != nil {
				fb.ViewerError = err.Error()
				fb.bump()
				return
			}
			var content protocol.WorkspaceFileContent
			if decErr := json.Unmarshal(body, &content); decErr != nil {
				fb.ViewerError = decErr.Error()
				fb.bump()
				return
			}
			fb.ViewerContent = &content
			fb.cachedSource = ""
			fb.cachedLines = nil
			fb.ViewerError = ""
			fb.bump()
		},
	})
}

func (v *View) flattenWorkspaceFileRows(fb *workspaceFilesState) []workspaceFileRow {
	filter := strings.ToLower(strings.TrimSpace(fb.Filter))
	var rows []workspaceFileRow
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		entries := fb.Dirs[dir]
		for _, entry := range entries {
			if filter != "" && !entry.IsDir {
				if !strings.Contains(strings.ToLower(entry.Path), filter) && !strings.Contains(strings.ToLower(entry.Name), filter) {
					continue
				}
			}
			rows = append(rows, workspaceFileRow{Entry: entry, Depth: depth})
			if entry.IsDir && (fb.Expanded[entry.Path] || filter != "") {
				walk(entry.Path, depth+1)
			}
		}
	}
	walk("", 0)
	return rows
}

func (v *View) insertWorkspaceFileLineComment(state *changesState, note string) {
	fb := state.filesBrowser()
	if fb.ViewerContent == nil || fb.SelectStartLine <= 0 {
		return
	}
	startLine, endLine := fb.SelectStartLine, fb.SelectEndLine
	if endLine < startLine {
		startLine, endLine = endLine, startLine
	}
	lines := strings.Split(fb.ViewerContent.Content, "\n")
	if startLine < 1 {
		startLine = 1
	}
	if endLine > len(lines) {
		endLine = len(lines)
	}
	snippet := strings.Join(lines[startLine-1:endLine], "\n")
	loc := fmt.Sprintf("%s:%d", path.Base(fb.ViewerContent.Path), startLine)
	if endLine > startLine {
		loc = fmt.Sprintf("%s:%d-%d", path.Base(fb.ViewerContent.Path), startLine, endLine)
	}
	var payload strings.Builder
	fmt.Fprintf(&payload, "文件位置：%s (%d-%d)\n", fb.ViewerContent.Path, startLine, endLine)
	if trimmed := strings.TrimSpace(note); trimmed != "" {
		fmt.Fprintf(&payload, "评论：%s\n", trimmed)
	}
	fmt.Fprintf(&payload, "```\n%s\n```", snippet)

	key := v.Model.DraftKey()
	if v.Controller != nil && v.StatePath != "" {
		store := v.staging()
		raw := []byte(payload.String())
		v.Controller.AttachmentTask(func() app.Update {
			a, err := store.SaveInlineReference(domain.QuotedExcerptResource, loc, fb.ViewerContent.Path, raw)
			return func(m *app.Model) {
				if err != nil {
					m.Error = err.Error()
					return
				}
				v.appendAttachments(key, []app.DraftAttachment{{Attachment: a, WorkspaceID: m.WorkspaceID, DeviceID: v.referenceDeviceID()}})
			}
		})
	} else {
		// Fallback when staging store is unavailable in offline/headless unit tests.
		cur := v.Model.Drafts[key]
		if cur != "" && !strings.HasSuffix(cur, "\n") {
			cur += "\n"
		}
		v.Model.Drafts[key] = cur + payload.String()
	}
	fb.CommentOpen = false
	fb.CommentDraft = ""
	fb.commentDraftSignal().Set("")
	fb.SelectStartLine, fb.SelectEndLine = 0, 0
	v.focusComposer = true
	fb.bump()
	v.Sync()
}

type workspaceFileViewerLine struct {
	no   int
	text string
}

func (v *View) workspaceFilesView(t *n.Theme, state *changesState, width float32) {
	fb := state.filesBrowser()
	v.loadWorkspaceFilesDir(state, "", false)
	filterSig := fb.filterSignal()
	commentDraftSig := fb.commentDraftSignal()

	n.Box().Key("workspace-files-root").Style(style.Width(style.Fill), style.Height(style.Fill), style.Overflow(style.Clip)).Children(func() {
		// Base layer: read-only workspace file tree (kept mounted underneath slide-in viewer).
		viewingFile := func() bool {
			fb.signal().Get()
			return fb.SelectedPath != ""
		}
		tree := n.Column().Key("workspace-files-tree").Style(style.Width(style.Fill), style.Height(style.Fill))
		tree.IgnoreInput(viewingFile).AccessHidden(viewingFile).Children(func() {
			n.Row().Style(style.Width(style.Fill), style.Padding(4, 12, 6, 12), style.Gap(6), style.Align(style.Center)).Children(func() {
				filterInput := n.TextInput(filterSig).Placeholder("筛选文件名…").OnChange(func() {
					fb.Filter = filterSig.Peek()
					fb.bump()
				})
				fieldFeedback(filterInput.Key("files-filter").Style(
					style.Grow(1), style.MinWidth(0), style.Height(26), style.Padding(0, 8),
					style.FontSize(12), style.Radius(6), style.Background(style.Palette.Surface),
				).Label("筛选工作区文件"))
			})
			n.Show(func() bool {
				fb.signal().Get()
				return fb.Error != ""
			}, func() {
				n.Text(func() string {
					fb.signal().Get()
					return fb.Error
				}).Style(style.Padding(8, 12), style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			})
			n.Show(func() bool {
				fb.signal().Get()
				filterSig.Get()
				return fb.Error == "" && len(v.flattenWorkspaceFileRows(fb)) == 0
			}, func() {
				n.Text(func() string {
					fb.signal().Get()
					q := filterSig.Get()
					if fb.LoadingDirs[""] {
						return "正在读取工作区文件…"
					}
					if q != "" {
						return "没有匹配的文件"
					}
					return "目录为空"
				}).Style(style.Padding(12, 12), style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			})
			n.Show(func() bool {
				fb.signal().Get()
				filterSig.Get()
				return fb.Error == "" && len(v.flattenWorkspaceFileRows(fb)) > 0
			}, func() {
				n.List(func() []workspaceFileRow {
					fb.signal().Get()
					filterSig.Get()
					return v.flattenWorkspaceFileRows(fb)
				}, func(r workspaceFileRow) string {
					return r.Entry.Path
				}, func(row workspaceFileRow, _ n.ListRow) {
					entry := row.Entry
					indent := float32(12 + row.Depth*14)
					btn := control(5).Style(
						style.Width(style.Fill), style.Height(26), style.Padding(0, 10, 0, indent),
						style.Align(style.Center), style.Gap(6),
						style.Dynamic(func() style.Attr {
							fb.signal().Get()
							if !entry.IsDir && entry.Path == fb.SelectedPath {
								return style.Background(style.Palette.SurfacePressed)
							}
							return style.Of()
						}),
					).Label(entry.Path)
					btn.Children(func() {
						if entry.IsDir {
							angle := n.AnimateTo(func() float32 {
								fb.signal().Get()
								if fb.Expanded[entry.Path] {
									return 90
								}
								return 0
							}, motionAnimation(180*time.Millisecond))
							n.Icon(disclosureRight).Style(
								style.Width(12), style.Height(12), style.TextColor(style.Palette.TextMuted),
								style.Rotate(angle.Get),
							)
							n.Icon(filesTreeIcon).Style(style.Width(14), style.Height(14), style.TextColor(style.Palette.TextMuted))
						} else {
							n.Box().Style(style.Width(12), style.NoShrink(true))
							n.Icon(fileItemIcon).Style(style.Width(14), style.Height(14), style.TextColor(style.Palette.TextMuted))
						}
						n.Text(entry.Name).Style(style.Grow(1), style.MinWidth(0), style.FontSize(12), style.FixedLineHeight(18), style.TextColor(style.Palette.Text), style.SingleLine(true)).TooltipTruncated()
						if entry.GitStatus != "" {
							n.Text(entry.GitStatus).Style(
								style.Font(func() string {
									v.signals().appearanceSig.Get()
									return v.Model.Preferences.CodeFont
								}),
								style.FontSize(11), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted),
							)
						}
					})
					btn.OnClick(func() {
						if entry.IsDir {
							fb.Expanded[entry.Path] = !fb.Expanded[entry.Path]
							if fb.Expanded[entry.Path] {
								v.loadWorkspaceFilesDir(state, entry.Path, false)
							}
							fb.bump()
						} else {
							v.openWorkspaceFileReadOnly(state, entry.Path)
						}
					})
				}).Key("workspace-files-list").Style(style.Width(style.Fill), style.Height(style.Fill))
			})
		})

		// Slide-in read-only file viewer (strictly read-only; no edit mode).
		n.DynamicOn(func() string {
			fb.signal().Get()
			return fb.SelectedPath
		}, func(selectedPath string) {
			if selectedPath == "" {
				return
			}
			viewerSlideStyle := style.Of(
				style.Enter(style.X(width)),
				style.Exit(style.X(width)),
				n.Animate(&n.Transition{
					Animation: motionAnimation(260 * time.Millisecond),
					Position:  true,
					Pose:      true,
					Colors:    true,
				}),
			)
			viewer := n.Column().Key("workspace-file-viewer:"+selectedPath).Style(
				style.Position(style.Absolute), style.Width(style.Fill), style.Height(style.Fill),
				style.Background(style.Palette.Background),
				viewerSlideStyle,
			).Label("只读文件预览")
			viewer.Children(func() {
				// Viewer header: Back + filename + Open-In picker + Read-only badge.
				n.Row().Style(style.Width(style.Fill), style.Height(36), style.NoShrink(true), style.Padding(0, 10, 0, 8), style.Gap(6), style.Align(style.Center)).Children(func() {
					back := control(5).Style(style.Width(toolbarActionSize), style.Height(toolbarActionSize)).Label("返回文件列表").Tooltip("返回文件列表").Children(func() {
						n.Icon(disclosureRight).Style(style.Width(toolbarIconSize), style.Height(toolbarIconSize), style.TextColor(style.Palette.TextMuted), style.Rotate(180))
					})
					back.OnClick(func() {
						fb.SelectedPath = ""
						fb.CommentOpen = false
						fb.SelectStartLine, fb.SelectEndLine = 0, 0
						fb.bump()
					})
					n.Text(path.Base(selectedPath)).Style(style.Grow(1), style.MinWidth(0), style.FontSize(12), style.FontWeight(500), style.SingleLine(true)).TooltipTruncated()
					n.Show(func() bool {
						fb.signal().Get()
						return fb.SelectStartLine > 0
					}, func() {
						commentBtn := control(5).Style(style.Height(24), style.Padding(0, 8, 0, 8)).Label("添加行评论到输入框").Children(func() {
							n.Text("评论选中行").Style(style.FontSize(11), style.TextColor(style.Palette.Text))
						})
						commentBtn.OnClick(func() {
							fb.CommentOpen = !fb.CommentOpen
							fb.bump()
						})
					})
					if ws, ok := v.currentWorkspace(); ok {
						openBtn := iconButton(openExternalIcon, "在外部应用中打开")
						openBtn.ContextMenu(func(menu *n.Menu) {
							v.populateOpenInMenu(menu, ws, selectedPath, fb.SelectStartLine, 0)
						})
						openBtn.OnClick(func() {
							targets := detectOpenInTargets(v.Model.Preferences.EditorList(), nil)
							if len(targets) > 0 {
								v.launchOpenIn(targets[0], v.openInRequestForWorkspace(ws, selectedPath, fb.SelectStartLine, 0))
							}
						})
					}
				})
				n.Box().Style(style.Width(style.Fill), style.Height(1), style.NoShrink(true), style.Background(style.Palette.Border))

				n.Show(func() bool {
					fb.signal().Get()
					return fb.CommentOpen && fb.SelectStartLine > 0
				}, func() {
					name := path.Base(selectedPath)
					positionText := func() string {
						fb.signal().Get()
						startLine, endLine := fb.SelectStartLine, fb.SelectEndLine
						if endLine < startLine {
							startLine, endLine = endLine, startLine
						}
						if startLine == endLine {
							return fmt.Sprintf(":%d", startLine)
						}
						return fmt.Sprintf(":%d–%d", startLine, endLine)
					}
					n.Column().Key("file-comment-shell").Style(style.Width(style.Fill), style.NoShrink(true), style.Overflow(style.Clip), disclosureStyle(180*time.Millisecond)).Children(func() {
						n.Column().Key("file-comment-wrap").Style(style.Width(style.Fill), style.Padding(8, 12)).Children(func() {
							n.Column().Key("file-comment-box").Style(
								style.Width(style.Fill), style.Padding(6, 12), style.Radius(8),
								style.BorderWidth(1), style.BorderColor(style.Palette.Border),
								style.Background(style.Palette.Background), style.Overflow(style.Clip),
							).Label("代码评论编辑器").Children(func() {
								n.Row().Key("file-comment-header").Style(style.Width(style.Fill), style.Height(22), style.NoShrink(true), style.Align(style.Center), style.Gap(6)).Children(func() {
									locator := n.Row().Key("file-comment-ref").Style(
										style.MinWidth(0), style.Shrink(1), style.Height(22), style.Padding(2, 6),
										style.Radius(4), style.Background(style.Palette.Surface), style.Align(style.Center),
									).Tooltip(func() string { return selectedPath + positionText() + " · 只读" })
									locator.Children(func() {
										n.Text(name).Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.MinWidth(0), style.Shrink(1), style.SingleLine(true), style.Ellipsis("…"))
										n.Text(positionText).Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
									})
									n.Spacer().Style(style.Grow(1))
									n.Text("只读").Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
								})
								n.Column().Key("file-comment-body").Style(style.Width(style.Fill), style.Padding(4, 0, 0, 0)).Children(func() {
									field := n.TextAreaBase(commentDraftSig).Placeholder("添加评论…")
									field.OnChange(func() {
										fb.CommentDraft = commentDraftSig.Peek()
									}).OnTextKey(func(k n.TextKey) bool {
										if field.Composing() {
											return false
										}
										if k.Key == n.KeyEscape {
											fb.CommentOpen = false
											fb.bump()
											return true
										}
										if k.Key == n.KeyEnter && k.Mods == n.Cmd {
											v.insertWorkspaceFileLineComment(state, commentDraftSig.Peek())
											return true
										}
										return false
									})
									field.Key("file-comment-input").Style(style.Width(style.Fill), style.Height(52), style.Padding(0), style.FontSize(13), style.FixedLineHeight(20)).FocusRing(false).Label("代码评论内容")
								})
								n.Row().Key("file-comment-footer").Style(style.Width(style.Fill), style.Height(32), style.Padding(4, 0, 0, 0), style.Gap(6), style.Align(style.Center), style.Justify(style.End)).Children(func() {
									ghost("取消").Style(style.Height(28)).Label("取消评论").OnClick(func() {
										fb.CommentOpen = false
										fb.bump()
									})
									controlFeedback(n.Button("加入消息").Key("file-comment-submit").Style(style.Radius(5)), 5, true).Label("提交代码评论").Style(
										style.Height(28), style.Padding(0, 8), style.FontSize(12), style.FontWeight(500),
										style.Background(style.Palette.Text), style.BorderWidth(0), style.BorderColor(style.Transparent),
										style.TextColor(style.Palette.Background),
									).OnClick(func() {
										v.insertWorkspaceFileLineComment(state, commentDraftSig.Peek())
									})
								})
							})
						})
						n.Box().Style(style.Width(style.Fill), style.Height(1), style.NoShrink(true), style.Background(style.Palette.Border))
					})
				})

				type viewerContentKey struct {
					loading bool
					err     string
					content *protocol.WorkspaceFileContent
				}
				n.DynamicOn(func() viewerContentKey {
					fb.signal().Get()
					return viewerContentKey{
						loading: fb.ViewerLoading,
						err:     fb.ViewerError,
						content: fb.ViewerContent,
					}
				}, func(vk viewerContentKey) {
					contentFade := fadeStyle(150 * time.Millisecond)
					if vk.loading {
						n.Text("正在加载只读预览…").Key("vf-loading").Style(style.Padding(12, 12), style.FontSize(12), style.TextColor(style.Palette.TextMuted), contentFade)
						return
					}
					if vk.err != "" {
						n.Text(vk.err).Key("vf-error").Style(style.Padding(12, 12), style.FontSize(12), style.TextColor(style.Palette.TextMuted), contentFade)
						return
					}
					if vk.content == nil {
						return
					}
					if vk.content.Binary {
						n.Textf("二进制文件（%s，%d 字节），不支持文本预览。", vk.content.MIME, vk.content.Size).Key("vf-binary").Style(style.Padding(12, 12), style.FontSize(12), style.TextColor(style.Palette.TextMuted), contentFade)
						return
					}
					n.Column().Key("vf-content").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), contentFade).Children(func() {
						if vk.content.Truncated {
							n.Text("文件超过 512 KiB，当前仅显示前部只读内容。").Style(style.Padding(6, 12), style.FontSize(11), style.TextColor(style.Palette.TextMuted))
						}
						if fb.cachedSource != vk.content.Content || len(fb.cachedLines) == 0 {
							fb.cachedSource = vk.content.Content
							fb.cachedLines = strings.Split(vk.content.Content, "\n")
						}
						lines := make([]workspaceFileViewerLine, len(fb.cachedLines))
						for i, line := range fb.cachedLines {
							lines[i] = workspaceFileViewerLine{no: i + 1, text: line}
						}
						n.List(lines, func(l workspaceFileViewerLine) int {
							return l.no
						}, func(item workspaceFileViewerLine, _ n.ListRow) {
							lineNo := item.no
							row := n.Row().Key(fmt.Sprintf("fl:%d", lineNo)).Style(
								style.Width(style.Fill), style.Padding(0, 10, 0, 8), style.Gap(8), style.Align(style.Start),
								style.Dynamic(func() style.Attr {
									fb.signal().Get()
									selStart, selEnd := fb.SelectStartLine, fb.SelectEndLine
									if selEnd < selStart {
										selStart, selEnd = selEnd, selStart
									}
									if selStart > 0 && lineNo >= selStart && lineNo <= selEnd {
										return style.Background(style.Palette.SurfacePressed)
									}
									return style.Of()
								}),
							)
							row.Children(func() {
								gutter := n.ButtonBase().Key(fmt.Sprintf("fg:%d", lineNo)).Style(style.Width(34), style.NoShrink(true), style.Justify(style.End)).Label(fmt.Sprintf("选择第 %d 行", lineNo)).Children(func() {
									n.Textf("%d", lineNo).Style(
										style.Font(func() string {
											v.signals().appearanceSig.Get()
											return v.Model.Preferences.CodeFont
										}),
										style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted),
									)
								})
								gutter.OnClick(func() {
									if fb.SelectStartLine > 0 && fb.SelectStartLine == fb.SelectEndLine && lineNo != fb.SelectStartLine {
										fb.SelectEndLine = lineNo
									} else {
										fb.SelectStartLine = lineNo
										fb.SelectEndLine = lineNo
									}
									fb.bump()
								})
								n.Text(item.text).Style(
									style.Grow(1), style.MinWidth(0),
									style.Font(func() string {
										v.signals().appearanceSig.Get()
										return v.Model.Preferences.CodeFont
									}),
									style.FontSize(12), style.FixedLineHeight(18), style.TextColor(style.Palette.Text),
								).Selectable()
							})
						}).Key("workspace-file-scroll").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Padding(6, 0))
					})
				})
			})
		})
	})
}

func (v *View) currentWorkspace() (domain.Workspace, bool) {
	for _, w := range v.Model.Snapshot.Workspaces {
		if w.ID == v.Model.WorkspaceID {
			return w, true
		}
	}
	return domain.Workspace{}, false
}
