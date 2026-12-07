package ui

import (
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

var filesTreeIcon = svg("M3 5.5A1.5 1.5 0 0 1 4.5 4h3.9a1.5 1.5 0 0 1 1.15.54l.9 1.08c.28.34.7.53 1.15.53h3.9A1.5 1.5 0 0 1 17 7.65v6.85A1.5 1.5 0 0 1 15.5 16h-11A1.5 1.5 0 0 1 3 14.5v-9Z")
var fileItemIcon = svg("M5 3h6l4 4v10a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1Zm5 1v4h4")
var openExternalIcon = svg("M11 4h5v5M16 4l-7 7M14 11v4a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h4")

type workspaceFilesState struct {
	Root         string
	Expanded     map[string]bool
	Dirs         map[string][]protocol.WorkspaceFileEntry
	LoadingDirs  map[string]bool
	Error        string
	Filter       string
	ShowHidden   bool
	List         n.ListState
	ViewerScroll n.ScrollState

	SelectedPath  string
	ViewerContent *protocol.WorkspaceFileContent
	ViewerLoading bool
	ViewerError   string
	ViewerRequest uint64
	DirGeneration uint64
	ViewerList    n.ListState
	cachedSource  string
	cachedLines   []string

	// Read-only line selection for inserting inline comments into the composer.
	SelectStartLine int
	SelectEndLine   int
	CommentOpen     bool
	CommentDraft    string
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
				return
			}
			var res protocol.WorkspaceFilesResult
			if decErr := json.Unmarshal(body, &res); decErr != nil {
				if dir == "" {
					fb.Error = decErr.Error()
				}
				return
			}
			if res.Root != "" {
				fb.Root = res.Root
			}
			fb.Dirs[dir] = res.Entries
			if dir == "" {
				fb.Error = ""
			}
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
	fb.ViewerList = n.ListState{}
	fb.cachedSource = ""
	fb.cachedLines = nil
	fb.SelectStartLine, fb.SelectEndLine = 0, 0
	fb.CommentOpen = false
	fb.CommentDraft = ""
	if v.Controller == nil || !m.Connected || m.WorkerMinor < protocol.WorkspaceFilesMinor || m.WorkspaceID == "" {
		fb.ViewerLoading = false
		fb.ViewerError = "当前未连接到所属设备执行服务"
		return
	}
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
				return
			}
			var content protocol.WorkspaceFileContent
			if decErr := json.Unmarshal(body, &content); decErr != nil {
				fb.ViewerError = decErr.Error()
				return
			}
			fb.ViewerContent = &content
			fb.cachedSource = ""
			fb.cachedLines = nil
			fb.ViewerError = ""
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
	fb.SelectStartLine, fb.SelectEndLine = 0, 0
	v.focusComposer = true
}

func (v *View) workspaceFilesView(c *n.Context, t *n.Theme, state *changesState, width float32) {
	fb := state.filesBrowser()
	v.loadWorkspaceFilesDir(state, "", false)

	n.Box(c.Key("workspace-files-root")).Fill().Clip().Children(func() {
		// Base layer: read-only workspace file tree (kept mounted underneath slide-in viewer).
		n.Column(c.Key("workspace-files-tree")).Fill().Children(func() {
			n.Row(c).FillWidth().Padding(4, 12, 6, 12).Gap(6).AlignItems(n.Center).Children(func() {
				filterInput := n.TextInput(c.Key("files-filter"), &fb.Filter).
					Grow(1).MinWidth(0).Height(26).Padding(0, 8).FontSize(12).
					Radius(6).Background(t.Surface).Border(1, t.Border).
					Placeholder("筛选文件名…").Label("筛选工作区文件")
				fieldFeedback(c, filterInput)
				if iconButton(c, refreshIcon, "刷新文件树").Size(26, 26).Disabled(!v.Model.Connected).Clicked() {
					clear(fb.Dirs)
					v.loadWorkspaceFilesDir(state, "", true)
				}
			})
			if fb.Error != "" {
				n.Text(c, fb.Error).Padding(8, 12).FontSize(12).TextColor(t.TextMuted)
				return
			}
			rows := v.flattenWorkspaceFileRows(fb)
			if len(rows) == 0 {
				msg := "目录为空"
				if fb.LoadingDirs[""] {
					msg = "正在读取工作区文件…"
				} else if fb.Filter != "" {
					msg = "没有匹配的文件"
				}
				n.Text(c, msg).Padding(12, 12).FontSize(12).TextColor(t.TextMuted)
				return
			}
			fb.List.Key = func(i int) any { return rows[i].Entry.Path }
			n.List(c.Key("workspace-files-list"), &fb.List, len(rows), func(i int) {
				row := rows[i]
				entry := row.Entry
				indent := float32(12 + row.Depth*14)
				btn := control(c.Key("file-row:"+entry.Path), 5).
					FillWidth().Height(26).Padding(0, 10, 0, indent).
					AlignItems(n.Center).Gap(6).Label(entry.Path)
				if !entry.IsDir && entry.Path == fb.SelectedPath {
					btn.Background(t.SurfacePressed)
				}
				btn.Children(func() {
					if entry.IsDir {
						targetAngle := float32(0)
						if fb.Expanded[entry.Path] {
							targetAngle = 90
						}
						angle := btn.AnimateTo("tree-chev", targetAngle, motionAnimation(c, 180*time.Millisecond))
						n.Icon(c, disclosureRight).Size(12, 12).Transform(n.Rotation(angle)).TextColor(t.TextMuted)
						n.Icon(c, filesTreeIcon).Size(14, 14).TextColor(t.TextMuted)
					} else {
						n.Box(c).Width(12).Shrink(0)
						n.Icon(c, fileItemIcon).Size(14, 14).TextColor(t.TextMuted)
					}
					n.Text(c, entry.Name).Grow(1).MinWidth(0).FontSize(12).FixedLineHeight(18).TextColor(t.Text).SingleLine().TooltipWhenTruncated(entry.Path)
					if entry.GitStatus != "" {
						n.Text(c, entry.GitStatus).Font(v.Model.Preferences.CodeFont).FontSize(11).FixedLineHeight(16).TextColor(t.TextMuted)
					}
				})
				if btn.Clicked() {
					if entry.IsDir {
						fb.Expanded[entry.Path] = !fb.Expanded[entry.Path]
						if fb.Expanded[entry.Path] {
							v.loadWorkspaceFilesDir(state, entry.Path, false)
						}
					} else {
						v.openWorkspaceFileReadOnly(state, entry.Path)
					}
				}
			}).Fill()
		})

		// Slide-in read-only file viewer (strictly read-only; no edit mode).
		if fb.SelectedPath != "" {
			viewerTransition := n.ElementTransition{
				Duration: motionAnimation(c, 260*time.Millisecond).Duration,
				Ease:     n.EaseOut,
				Enter:    &n.Motion{X: width, Opacity: 1},
				Exit:     &n.Motion{X: width, Opacity: 1},
			}
			if c.Preferences().ReduceMotion {
				viewerTransition = fadeMotion(c, 60*time.Millisecond)
			}
			viewer := n.Column(c.Key("workspace-file-viewer:" + fb.SelectedPath)).
				Absolute().Fill().Background(t.Background).Label("只读文件预览").
				Transition(viewerTransition)
			closing := false
			viewer.Children(func() {
				// Viewer header: Back + filename + Open-In picker + Read-only badge.
				n.Row(c).FillWidth().Height(36).Shrink(0).Padding(0, 10, 0, 8).Gap(6).AlignItems(n.Center).Children(func() {
					back := control(c.Key("files-back"), 5).Size(24, 26).Label("返回文件列表").Tooltip("返回文件列表").Children(func() {
						n.Icon(c, disclosureRight).Size(14, 14).Transform(n.Rotation(180)).TextColor(t.TextMuted)
					})
					if back.Clicked() {
						closing = true
					}
					n.Text(c, path.Base(fb.SelectedPath)).Grow(1).MinWidth(0).FontSize(12).FontWeight(500).SingleLine().TooltipWhenTruncated(fb.SelectedPath)
					if fb.SelectStartLine > 0 {
						commentBtn := control(c.Key("file-add-comment"), 5).Height(24).PaddingX(8).Label("添加行评论到输入框").Children(func() {
							n.Text(c, "评论选中行").FontSize(11).TextColor(t.Text)
						})
						if commentBtn.Clicked() {
							fb.CommentOpen = !fb.CommentOpen
						}
					}
					if ws, ok := v.currentWorkspace(); ok {
						openBtn := iconButton(c.Key("file-open-in"), openExternalIcon, "在外部应用中打开")
						openBtn.ContextMenu(func(menu *n.Menu) {
							v.populateOpenInMenu(menu, ws, fb.SelectedPath, fb.SelectStartLine, 0)
						})
						if openBtn.Clicked() {
							targets := detectOpenInTargets(v.Model.Preferences.EditorList(), nil)
							if len(targets) > 0 {
								v.launchOpenIn(targets[0], v.openInRequestForWorkspace(ws, fb.SelectedPath, fb.SelectStartLine, 0))
							}
						}
					}
				})
				n.Box(c).FillWidth().Height(1).Shrink(0).Background(t.Border)

				if fb.CommentOpen && fb.SelectStartLine > 0 {
					startLine, endLine := fb.SelectStartLine, fb.SelectEndLine
					if endLine < startLine {
						startLine, endLine = endLine, startLine
					}
					name := path.Base(fb.SelectedPath)
					position := fmt.Sprintf(":%d–%d", startLine, endLine)
					if startLine == endLine {
						position = fmt.Sprintf(":%d", startLine)
					}
					n.Column(c.Key("file-comment-shell")).FillWidth().Shrink(0).Clip().
						Transition(disclosureMotion(c, 180*time.Millisecond)).Children(func() {
						n.Column(c.Key("file-comment-wrap")).FillWidth().Padding(8, 12).Children(func() {
							n.Column(c.Key("file-comment-box")).FillWidth().Padding(6, 12).Radius(8).
								Border(1, t.Border).Background(t.Background).Clip().Label("代码评论编辑器").Children(func() {
								n.Row(c.Key("file-comment-header")).FillWidth().Height(22).Shrink(0).AlignItems(n.Center).Gap(6).Children(func() {
									locator := n.Row(c.Key("file-comment-ref")).MinWidth(0).Shrink(1).Height(22).Padding(2, 6).Radius(4).Background(t.Surface).AlignItems(n.Center).Tooltip(fb.SelectedPath + position + " · 只读")
									locator.Children(func() {
										n.Text(c, name).FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted).MinWidth(0).Shrink(1).SingleLine().Ellipsis("…")
										n.Text(c, position).FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted).Shrink(0)
									})
									n.Spacer(c).Grow(1)
									n.Text(c, "只读").FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted).Shrink(0)
								})
								n.Column(c.Key("file-comment-body")).FillWidth().Padding(4, 0, 0, 0).Children(func() {
									field := n.TextAreaBase(c.Key("file-comment-input"), &fb.CommentDraft).
										FillWidth().Height(52).Padding(0).FontSize(13).FixedLineHeight(20).
										FocusRing(false).Label("代码评论内容").Placeholder("添加评论…")
									composing := field.Composing()
									field.OnTextKey(func(k n.TextKey) bool {
										if composing {
											return false
										}
										if k.Key == n.KeyEscape {
											fb.CommentOpen = false
											return true
										}
										if k.Key == n.KeyEnter && k.Mods == n.Cmd {
											v.insertWorkspaceFileLineComment(state, fb.CommentDraft)
											return true
										}
										return false
									})
									field.Changed()
								})
								n.Row(c.Key("file-comment-footer")).FillWidth().Height(32).Padding(4, 0, 0, 0).Gap(6).AlignItems(n.Center).Justify(n.End).Children(func() {
									if ghost(c.Key("file-comment-cancel"), "取消").Height(28).Label("取消评论").Clicked() {
										fb.CommentOpen = false
									}
									if controlFeedback(c, n.Button(c.Key("file-comment-submit"), "加入消息").Radius(5), 5, true).Label("提交代码评论").Height(28).Padding(0, 8).FontSize(12).FontWeight(500).
										Background(t.Text).Border(0, n.Transparent).TextColor(t.Background).Clicked() {
										v.insertWorkspaceFileLineComment(state, fb.CommentDraft)
									}
								})
							})
						})
						n.Box(c).FillWidth().Height(1).Shrink(0).Background(t.Border)
					})
				}

				if fb.ViewerLoading {
					n.Text(c, "正在加载只读预览…").Padding(12, 12).FontSize(12).TextColor(t.TextMuted)
					return
				}
				if fb.ViewerError != "" {
					n.Text(c, fb.ViewerError).Padding(12, 12).FontSize(12).TextColor(t.TextMuted)
					return
				}
				if fb.ViewerContent == nil {
					return
				}
				if fb.ViewerContent.Binary {
					n.Text(c, fmt.Sprintf("二进制文件（%s，%d 字节），不支持文本预览。", fb.ViewerContent.MIME, fb.ViewerContent.Size)).Padding(12, 12).FontSize(12).TextColor(t.TextMuted)
					return
				}
				if fb.ViewerContent.Truncated {
					n.Text(c, "文件超过 512 KiB，当前仅显示前部只读内容。").Padding(6, 12).FontSize(11).TextColor(t.TextMuted)
				}
				if fb.cachedSource != fb.ViewerContent.Content || len(fb.cachedLines) == 0 {
					fb.cachedSource = fb.ViewerContent.Content
					fb.cachedLines = strings.Split(fb.ViewerContent.Content, "\n")
				}
				lines := fb.cachedLines
				selStart, selEnd := fb.SelectStartLine, fb.SelectEndLine
				if selEnd < selStart {
					selStart, selEnd = selEnd, selStart
				}
				n.List(c.Key("workspace-file-scroll"), &fb.ViewerList, len(lines), func(idx int) {
					line := lines[idx]
					lineNo := idx + 1
					selected := selStart > 0 && lineNo >= selStart && lineNo <= selEnd
					row := n.Row(c.Key(fmt.Sprintf("fl:%d", lineNo))).FillWidth().Padding(0, 10, 0, 8).Gap(8).AlignItems(n.Start)
					if selected {
						row.Background(t.SurfacePressed)
					}
					row.Children(func() {
						gutter := n.ButtonBase(c.Key(fmt.Sprintf("fg:%d", lineNo))).Width(34).Shrink(0).Justify(n.End).Label(fmt.Sprintf("选择第 %d 行", lineNo)).Children(func() {
							n.Text(c, fmt.Sprintf("%d", lineNo)).Font(v.Model.Preferences.CodeFont).FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted)
						})
						if gutter.Clicked() {
							if fb.SelectStartLine > 0 && fb.SelectStartLine == fb.SelectEndLine && lineNo != fb.SelectStartLine {
								fb.SelectEndLine = lineNo
							} else {
								fb.SelectStartLine = lineNo
								fb.SelectEndLine = lineNo
							}
						}
						n.Text(c, line).Grow(1).MinWidth(0).Font(v.Model.Preferences.CodeFont).FontSize(12).FixedLineHeight(18).TextColor(t.Text).Selectable()
					})
				}).Fill().Padding(6, 0)
			})
			if closing {
				fb.SelectedPath = ""
				fb.ViewerList = n.ListState{}
				fb.CommentOpen = false
				fb.SelectStartLine, fb.SelectEndLine = 0, 0
			}
		}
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
