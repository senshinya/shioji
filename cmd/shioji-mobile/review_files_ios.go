package main

import (
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type mobileReviewFileBrowser struct {
	query        string
	directories  map[string]protocol.WorkspaceFilesResult
	dirRequests  map[string]*mobileRequest
	search       mobileRequest
	searched     string
	truncated    bool
	loaded       bool
	files        []domain.WorkspaceFile
	expanded     map[string]bool
	selectedPath string
	selectedRoot string
	fileLines    []string
	reader       *editor.State
	fileErr      string
	rangeStart   int // 1-based inclusive; 0 means none
	rangeEnd     int // 1-based inclusive
	commentDraft string
	commentAdded string
	req          mobileRequest
}

type mobileFileTreeNode struct {
	name      string
	fullPath  string
	isDir     bool
	file      domain.WorkspaceFile
	children  []*mobileFileTreeNode
	fileCount int
	gitStatus string
}

type mobileFileTreeRow struct {
	node  *mobileFileTreeNode
	depth int
}

func buildMobileFileTree(files []domain.WorkspaceFile) []*mobileFileTreeNode {
	root := &mobileFileTreeNode{isDir: true}
	dirs := map[string]*mobileFileTreeNode{"": root}
	ensureDir := func(dirPath string) *mobileFileTreeNode {
		if n, ok := dirs[dirPath]; ok {
			return n
		}
		parts := strings.Split(dirPath, "/")
		cur := root
		curPath := ""
		for _, part := range parts {
			if part == "" || part == "." {
				continue
			}
			if curPath == "" {
				curPath = part
			} else {
				curPath += "/" + part
			}
			next, ok := dirs[curPath]
			if !ok {
				next = &mobileFileTreeNode{
					name:     part,
					fullPath: curPath,
					isDir:    true,
				}
				dirs[curPath] = next
				cur.children = append(cur.children, next)
			}
			cur = next
		}
		return cur
	}
	for _, f := range files {
		clean := strings.TrimPrefix(path.Clean(f.Path), "./")
		if clean == "" || clean == "." {
			continue
		}
		dir := path.Dir(clean)
		parent := root
		if dir != "." && dir != "" {
			parent = ensureDir(dir)
		}
		parent.children = append(parent.children, &mobileFileTreeNode{
			name:      path.Base(clean),
			fullPath:  clean,
			isDir:     false,
			file:      f,
			fileCount: 1,
		})
	}
	var sortAndCount func(n *mobileFileTreeNode) int
	sortAndCount = func(n *mobileFileTreeNode) int {
		if !n.isDir {
			return 1
		}
		sort.Slice(n.children, func(i, j int) bool {
			a, b := n.children[i], n.children[j]
			if a.isDir != b.isDir {
				return a.isDir
			}
			return strings.ToLower(a.name) < strings.ToLower(b.name)
		})
		total := 0
		for _, ch := range n.children {
			total += sortAndCount(ch)
		}
		n.fileCount = total
		return total
	}
	sortAndCount(root)
	return root.children
}

func flattenMobileFileTree(nodes []*mobileFileTreeNode, expanded map[string]bool) []mobileFileTreeRow {
	var rows []mobileFileTreeRow
	var walk func(list []*mobileFileTreeNode, depth int)
	walk = func(list []*mobileFileTreeNode, depth int) {
		for _, n := range list {
			rows = append(rows, mobileFileTreeRow{node: n, depth: depth})
			if n.isDir && expanded[n.fullPath] {
				walk(n.children, depth+1)
			}
		}
	}
	walk(nodes, 0)
	return rows
}

func (a *mobileApp) reviewModeSwitcher(c *ui.Context, selected string, onChange func(string)) {
	p := palette(c)
	dark := c.Theme().Dark
	trackBg := p.panel
	thumbBg := p.canvas
	if dark {
		trackBg = p.panel
		thumbBg = p.selected
	}
	tabs := []string{"改动", "文件"}
	selIdx := 0
	for i, t := range tabs {
		if t == selected {
			selIdx = i
			break
		}
	}
	ui.Column(c).FillWidth().Padding(0, 3).Children(func() {
		ui.Box(c.Key("track")).Absolute().Left(0).Right(0).Top(2).Bottom(2).
			Radius(10).Background(trackBg).Border(0.5, p.line).ZIndex(-2).PassThrough()
		ui.Row(c).FillWidth().Children(func() {
			width := 100 / float32(len(tabs))
			thumb := ui.Box(c.Key("thumb")).Absolute().Top(5).Bottom(5).WidthPercent(width).
				Radius(8).Background(thumbBg).Border(0.5, p.floatingEdge).
				Shadow(0, 1, 3, 0, p.floatingShadow).ZIndex(-1).PassThrough()
			target := float32(selIdx) * width
			if c.Preferences().ReduceMotion {
				thumb.Jump("review-seg", target)
				thumb.LeftPercent(target)
			} else {
				pos := thumb.AnimateTo("review-seg", target, ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond}})
				thumb.LeftPercent(pos)
			}
			for _, title := range tabs {
				title := title
				active := title == selected
				ink, weight := p.secondary, 500
				if active {
					ink, weight = p.ink, 620
				}
				btn := ui.ButtonBase(c.Key(title)).Grow(1).Basis(0).MinWidth(0).Height(38).
					Radius(8).AlignItems(ui.Center).Justify(ui.Center).
					Role(ui.RoleTab).Label(title).AccessSelected(active).OnClick(func() {
					if !active {
						mygo.Haptics.Selection()
						onChange(title)
					}
				})
				applyButtonPress(btn)
				tabInk := btn.AnimateColor("review-seg-ink", ink, mobileNonMotion(140*time.Millisecond))
				btn.Children(func() {
					oneLine(c, title, 13.5, tabInk).FontWeight(weight).PassThrough()
				})
			}
		})
	})
}

func (a *mobileApp) ensureReviewFileBrowser(r *reviewState) *mobileReviewFileBrowser {
	if r.fileBrowser == nil {
		r.fileBrowser = &mobileReviewFileBrowser{
			expanded: map[string]bool{},
		}
	}
	if r.fileBrowser.expanded == nil {
		r.fileBrowser.expanded = map[string]bool{}
	}
	return r.fileBrowser
}

func (a *mobileApp) buildReviewFileReader(fb *mobileReviewFileBrowser, filePath, content string) {
	buf := editor.NewBuffer(content)
	buf.SetLanguage(editor.LanguageFor(filePath))
	fb.reader = &editor.State{
		Buffer:          buf,
		ReadOnly:        true,
		SoftWrap:        true,
		NoActiveLine:    true,
		NoScrollPastEnd: true,
		NoIndentGuides:  true,
		Label:           "只读文件内容：" + path.Base(filePath),
		OnGutterClick: func(line int) {
			lineNo := line + 1
			if fb.rangeStart == 0 || fb.rangeEnd != fb.rangeStart {
				fb.rangeStart, fb.rangeEnd = lineNo, lineNo
			} else {
				fb.rangeEnd = lineNo
			}
			mygo.Haptics.Selection()
			a.refresh()
		},
	}
}

func (a *mobileApp) loadReviewWorkspaceFiles(r *reviewState) {
	fb := a.ensureReviewFileBrowser(r)
	if a.preview {
		fb.loaded = true
		fb.files = []domain.WorkspaceFile{
			{Root: "/Users/shinya/src/shioji", Path: "cmd/shioji-mobile/main_ios.go"},
			{Root: "/Users/shinya/src/shioji", Path: "cmd/shioji-mobile/quote_sidechat_ios.go"},
			{Root: "/Users/shinya/src/shioji", Path: "cmd/shioji-mobile/review_files_ios.go"},
			{Root: "/Users/shinya/src/shioji", Path: "cmd/shioji-mobile/top_overlay_ios.go"},
			{Root: "/Users/shinya/src/shioji", Path: "internal/mobileclient/reconnect_hysteresis.go"},
			{Root: "/Users/shinya/src/shioji", Path: "internal/mobileclient/reconnect_hysteresis_test.go"},
			{Root: "/Users/shinya/src/shioji", Path: "internal/worker/worktree_lifecycle.go"},
			{Root: "/Users/shinya/src/shioji", Path: "internal/worker/server.go"},
			{Root: "/Users/shinya/src/shioji", Path: "docs/agent-model.md"},
			{Root: "/Users/shinya/src/shioji", Path: "docs/composer-references.md"},
			{Root: "/Users/shinya/src/shioji", Path: "AGENTS.md"},
			{Root: "/Users/shinya/src/shioji", Path: "go.mod"},
		}
		if len(fb.expanded) == 0 {
			fb.expanded["cmd"] = true
			fb.expanded["cmd/shioji-mobile"] = true
			fb.expanded["internal"] = true
			fb.expanded["internal/mobileclient"] = true
		}
		return
	}
	a.loadReviewDirectory(r, "")
}

func (a *mobileApp) loadReviewDirectory(r *reviewState, directory string) {
	fb := a.ensureReviewFileBrowser(r)
	if fb.dirRequests == nil {
		fb.dirRequests = make(map[string]*mobileRequest)
		fb.directories = make(map[string]protocol.WorkspaceFilesResult)
	}
	req := fb.dirRequests[directory]
	if req == nil {
		req = &mobileRequest{}
		fb.dirRequests[directory] = req
	}
	if a.model.Connected && a.model.WorkerMinor < protocol.WorkspaceFilesMinor {
		req.err = "所属设备暂不支持浏览文件树"
		return
	}
	q := protocol.WorkspaceFilesQuery{WorkspaceID: r.session.WorkspaceID, SessionID: r.session.ID, Path: directory}
	a.pageJob(r.parent, req, "workspace.files.list", q, decodePage(func(res protocol.WorkspaceFilesResult) error {
		if res.Path != directory || res.Root == "" {
			return fmt.Errorf("设备返回的目录与请求不一致")
		}
		fb.directories[directory] = res
		return nil
	}))
}

func (a *mobileApp) searchReviewFiles(r *reviewState) {
	fb := r.fileBrowser
	query := strings.TrimSpace(fb.query)
	if a.preview || query == "" || fb.search.busy {
		return
	}
	git := protocol.GitQuery{WorkspaceID: r.session.WorkspaceID, SessionID: r.session.ID}
	a.pageJob(r.parent, &fb.search, "file.search", protocol.FileSearchQuery{GitQuery: git, Query: query}, decodePage(func(res domain.FileSearchResult) error {
		fb.searched, fb.files, fb.truncated = query, res.Files, res.Truncated
		if root := fb.directories[""].Root; root != "" {
			fb.files = slices.DeleteFunc(fb.files, func(file domain.WorkspaceFile) bool { return file.Root != root })
		}
		return nil
	}))
}

func (fb *mobileReviewFileBrowser) directoryRows(directory string, depth int, rows []mobileFileTreeRow) []mobileFileTreeRow {
	page := fb.directories[directory]
	for _, entry := range page.Entries {
		node := &mobileFileTreeNode{name: entry.Name, fullPath: entry.Path, isDir: entry.IsDir,
			file: domain.WorkspaceFile{Root: page.Root, Path: entry.Path}, gitStatus: entry.GitStatus}
		rows = append(rows, mobileFileTreeRow{node: node, depth: depth})
		if entry.IsDir && fb.expanded[entry.Path] {
			rows = fb.directoryRows(entry.Path, depth+1, rows)
		}
	}
	return rows
}

func (a *mobileApp) openReviewWorkspaceFile(r *reviewState, file domain.WorkspaceFile) {
	fb := a.ensureReviewFileBrowser(r)
	if fb.req.busy {
		return
	}
	fb.selectedRoot = file.Root
	fb.selectedPath = file.Path
	fb.fileErr = ""
	fb.reader = nil
	fb.rangeStart, fb.rangeEnd = 0, 0
	fb.commentDraft = ""
	fb.commentAdded = ""
	if a.preview {
		fb.fileLines = []string{
			"package mobileclient",
			"",
			"import \"time\"",
			"",
			"const (",
			"\tReconnectShowDelay = 400 * time.Millisecond",
			"\tReconnectMinHold   = 600 * time.Millisecond",
			")",
			"",
			"type ReconnectHysteresis struct {",
			"\tdisconnectedSince time.Time",
			"\tshownSince        time.Time",
			"\tvisible           bool",
			"}",
			"",
			"func (h *ReconnectHysteresis) Observe(connected bool, now time.Time) bool {",
			"\tif connected {",
			"\t\tif h.visible && now.Sub(h.shownSince) < ReconnectMinHold {",
			"\t\t\treturn true",
			"\t\t}",
			"\t\th.visible = false",
			"\t\treturn false",
			"\t}",
			"\tif h.disconnectedSince.IsZero() {",
			"\t\th.disconnectedSince = now",
			"\t}",
			"\tif now.Sub(h.disconnectedSince) >= ReconnectShowDelay {",
			"\t\th.visible = true",
			"\t\th.shownSince = now",
			"\t}",
			"\treturn h.visible",
			"}",
		}
		a.buildReviewFileReader(fb, file.Path, strings.Join(fb.fileLines, "\n"))
		fb.rangeStart, fb.rangeEnd = 16, 22
		return
	}
	q := protocol.WorkspaceFileReadQuery{
		WorkspaceID: r.session.WorkspaceID,
		SessionID:   r.session.ID,
		Path:        file.Path,
	}
	a.pageJob(r.parent, &fb.req, "workspace.files.read", q, decodePage(func(res protocol.WorkspaceFileContent) error {
		if fb.selectedPath != file.Path || res.Path != file.Path {
			return nil
		}
		if res.Binary {
			fb.fileErr = "二进制文件不支持行内预览"
			fb.fileLines = nil
			fb.reader = nil
			return nil
		}
		fb.fileLines = strings.Split(res.Content, "\n")
		a.buildReviewFileReader(fb, file.Path, res.Content)
		return nil
	}))
}

func (a *mobileApp) attachReviewLineComment(r *reviewState) {
	fb := a.ensureReviewFileBrowser(r)
	if fb.selectedPath == "" || fb.rangeStart <= 0 {
		return
	}
	lo, hi := fb.rangeStart, fb.rangeEnd
	if hi < lo {
		lo, hi = hi, lo
	}
	if lo < 1 {
		lo = 1
	}
	if hi > len(fb.fileLines) {
		hi = len(fb.fileLines)
	}
	loc := fmt.Sprintf("%s:%d-%d", path.Base(fb.selectedPath), lo, hi)
	if lo == hi {
		loc = fmt.Sprintf("%s:%d", path.Base(fb.selectedPath), lo)
	}
	if hi < lo || lo > len(fb.fileLines) {
		return
	}
	excerpt := strings.Join(fb.fileLines[lo-1:hi], "\n")
	file := path.Join(fb.selectedRoot, fb.selectedPath)
	var body strings.Builder
	fmt.Fprintf(&body, "文件位置：%s (%d-%d)\n", file, lo, hi)
	if note := strings.TrimSpace(fb.commentDraft); note != "" {
		fmt.Fprintf(&body, "评论：%s\n", note)
	}
	fmt.Fprintf(&body, "```\n%s\n```", excerpt)
	selected, draft := fb.selectedPath, fb.commentDraft
	a.stageDraftExcerpt(r.parent, r.session.ID, loc, "item:file:"+file, body.String(), func() {
		if fb.selectedPath == selected && fb.commentDraft == draft {
			fb.commentAdded = fmt.Sprintf("已将 %s 加入当前草稿", loc)
			fb.commentDraft = ""
		}
	})
}

type mobileCodeCommentConfig struct {
	key         string
	badge       string
	subtitle    string
	draft       *string
	placeholder string
	fieldLabel  string
	closeLabel  string
	submitLabel string
	canSubmit   bool
	busy        bool
	statusText  string
	extraStatus func(*ui.Context)
	onClose     func()
	onSubmit    func()
}

// mobileCodeCommentCard is the shared floating code-comment composer used by
// both the iOS Diff review pane and the iOS read-only File reader pane.
func (a *mobileApp) mobileCodeCommentCard(c *ui.Context, cfg mobileCodeCommentConfig) {
	p := palette(c)
	ui.Column(c.Key(cfg.key+"-wrap")).FillWidth().Padding(6, pageInset, 8, pageInset).Shrink(0).
		Transition(mobilePanelTransition).Children(func() {
		floatingSurface(c.Key(cfg.key+"-card"), ui.Column(c.Key(cfg.key+"-col")).FillWidth().Shrink(0), 20).
			Padding(8, 8, 8, 14).Gap(4).Children(func() {
			ui.Row(c.Key(cfg.key + "-head")).FillWidth().Height(22).AlignItems(ui.Center).Gap(6).Children(func() {
				oneLine(c, cfg.badge, 11.5, p.ink).Font("monospace").FontWeight(600).Shrink(0)
				if cfg.subtitle != "" {
					oneLine(c, cfg.subtitle, 11.5, p.secondary).Grow(1).MinWidth(0).Ellipsis("…")
				} else {
					ui.Spacer(c).Grow(1)
				}
				closeBtn := ui.ButtonBase(c.Key(cfg.key+"-close")).Size(24, 24).Radius(12).
					AlignItems(ui.Center).Justify(ui.Center).Disabled(cfg.busy).KeepFocus().
					Role(ui.RoleButton).Label(cfg.closeLabel).OnClick(func() {
					mygo.Haptics.Light()
					if cfg.onClose != nil {
						cfg.onClose()
					}
				})
				applyButtonPress(closeBtn)
				closeBtn.Children(func() {
					ui.Icon(c, closeSymbol).Size(11.5, 11.5).TextColor(p.secondary).PassThrough()
				})
			})
			ui.Row(c.Key(cfg.key + "-row")).FillWidth().Gap(8).AlignItems(ui.End).Children(func() {
				ui.TextAreaBase(c.Key(cfg.key+"-in"), cfg.draft).Multiline(true).
					Placeholder(cfg.placeholder).
					FontSize(13.5*c.Preferences().TextScale).
					TextColor(p.ink).PlaceholderColor(p.secondary).
					Height(40).Grow(1).MinWidth(0).Padding(2, 0).Disabled(cfg.busy).Label(cfg.fieldLabel)
				btnBg := p.ink
				btnFg := p.canvas
				if !cfg.canSubmit || cfg.busy {
					btnBg = p.selected
					btnFg = p.secondary
				}
				addBtn := ui.ButtonBase(c.Key(cfg.key+"-add")).Size(32, 32).Radius(16).
					Disabled(!cfg.canSubmit || cfg.busy).KeepFocus().
					AlignItems(ui.Center).Justify(ui.Center).
					Role(ui.RoleButton).Label(cfg.submitLabel).OnClick(func() {
					if cfg.canSubmit && !cfg.busy && cfg.onSubmit != nil {
						mygo.Haptics.Light()
						cfg.onSubmit()
					}
				})
				addBtn.Background(addBtn.AnimateColor("add-bg", btnBg, mobileNonMotion(140*time.Millisecond)))
				addFg := addBtn.AnimateColor("add-fg", btnFg, mobileNonMotion(140*time.Millisecond))
				applyButtonPress(addBtn)
				addBtn.Children(func() {
					ui.Icon(c, sendSymbol).Size(14, 14).TextColor(addFg).PassThrough()
				})
			})
			if cfg.statusText != "" {
				oneLine(c.Key(cfg.key+"-ok"), cfg.statusText, 11.5, p.secondary)
			}
			if cfg.extraStatus != nil {
				cfg.extraStatus(c)
			}
		})
	})
}

// reviewWorkspaceFilesView renders the redesigned read-only workspace file
// browser, native syntax-highlighted code reader, and floating line-range
// comment composer inside the Review sheet/inspector.
func (a *mobileApp) reviewWorkspaceFilesView(c *ui.Context, r *reviewState) {
	fb := a.ensureReviewFileBrowser(r)
	if a.preview && !fb.loaded || !a.preview && fb.dirRequests[""] == nil {
		a.loadReviewWorkspaceFiles(r)
	}
	p := palette(c)
	dark := c.Theme().Dark

	// Keep the file tree mounted underneath while the read-only code reader slides
	// in from the right (matching iOS Diff file detail transition).
	ui.Box(c.Key("review-files-stack")).Fill().Clip().Background(p.canvas).Children(func() {
		// Base layer: hierarchical collapsible workspace file tree
		a.reviewWorkspaceFileTreeLayer(c, r, fb)

		// Overlay layer: read-only syntax-highlighted code viewer + floating comment card
		if fb.selectedPath != "" {
			dir := path.Dir(fb.selectedPath)
			if dir == "." {
				dir = ""
			}
			readerLayer := ui.Column(c.Key("review-file-reader:" + fb.selectedPath)).Absolute().Fill().Background(p.canvas)
			if c.Preferences().ReduceMotion {
				readerLayer.Transition(mobileFeedbackFade(100 * time.Millisecond))
			} else {
				pose := ui.Motion{XPercent: 100, Opacity: 1}
				readerLayer.Transition(ui.ElementTransition{
					Duration: mobileTabDuration, Ease: ui.EaseOut, Colors: true,
					Enter: &pose, Exit: &pose,
				})
			}
			readerLayer.Children(func() {
				// Compact single-row file breadcrumb bar (no gray pill boxes)
				ui.Row(c.Key("rf-head")).FillWidth().Padding(2, pageInset, 8, max(0, pageInset-12)).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
					backBtn := ui.ButtonBase(c.Key("rf-back")).Size(mobileTapSize(c), mobileTapSize(c)).Radius(mobileTapSize(c) / 2).
						AlignItems(ui.Center).Justify(ui.Center).Role(ui.RoleButton).Label("返回文件列表").OnClick(func() {
						mygo.Haptics.Light()
						fb.selectedPath = ""
						fb.reader = nil
						fb.rangeStart, fb.rangeEnd = 0, 0
						a.refresh()
					})
					applyButtonPress(backBtn)
					backBtn.Children(func() {
						ui.Icon(c, backSymbol).Size(14, 14).TextColor(p.secondary).PassThrough()
					})
					ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
						oneLine(c, path.Base(fb.selectedPath), 14, p.ink).FontWeight(600)
						if dir != "" {
							oneLine(c, dir, 11.5, p.secondary).Font("monospace").Ellipsis("…")
						}
					})
					oneLine(c, "只读", 11.5, p.secondary).Shrink(0)
				})
				ui.Row(c).FillWidth().Height(1).Background(p.line).Shrink(0)

				// Native syntax-highlighted read-only code viewer (pure canvas background, SoftWrap)
				switch {
				case fb.req.busy:
					ui.Column(c).Grow(1).Basis(0).Padding(16, pageInset).Children(func() {
						oneLine(c, "正在读取文件内容…", 13, p.secondary)
					})
				case fb.fileErr != "" || fb.req.err != "":
					ui.Column(c).Grow(1).Basis(0).Padding(16, pageInset).Children(func() {
						message := fb.fileErr
						if message == "" {
							message = fb.req.err
						}
						label(c, message, 13, p.warning)
						action(c, "重试", func() {
							a.openReviewWorkspaceFile(r, domain.WorkspaceFile{Root: fb.selectedRoot, Path: fb.selectedPath})
						}).AlignSelf(ui.Start)
					})
				case fb.reader != nil:
					th := editor.DefaultTheme(c.Theme())
					th.Background = p.canvas
					th.Text = p.ink
					th.LineNumber = p.secondary
					th.ActiveLineNumber = p.secondary
					th.Selection = p.ink.Alpha(0.14)
					th.InactiveSelection = p.ink.Alpha(0.10)
					fb.reader.Theme = th
					fb.reader.Font = ui.Font{Family: a.codeFont(), Size: 12 * c.Preferences().TextScale}
					fb.reader.LineHeight = 1.62
					if fb.rangeStart > 0 {
						lo, hi := fb.rangeStart, fb.rangeEnd
						if hi < lo {
							lo, hi = hi, lo
						}
						if lo < 1 {
							lo = 1
						}
						if hi > len(fb.fileLines) {
							hi = len(fb.fileLines)
						}
						hl := p.ink.Alpha(0.05)
						if dark {
							hl = p.ink.Alpha(0.10)
						}
						fb.reader.LineBackgrounds = []editor.LineBackground{
							{First: lo - 1, Last: hi - 1, Color: hl},
						}
						fb.reader.GutterMarks = nil
					} else {
						fb.reader.LineBackgrounds = nil
						fb.reader.GutterMarks = nil
					}
					editor.View(c.Key("rf-editor"), fb.reader).FillWidth().Grow(1).Basis(0).MinHeight(0)
				}

				// Shared floating native comment composer (identical to iOS Diff comment card)
				if fb.rangeStart > 0 {
					lo, hi := fb.rangeStart, fb.rangeEnd
					if hi < lo {
						lo, hi = hi, lo
					}
					rangeLabel := fmt.Sprintf("L%d", lo)
					if hi > lo {
						rangeLabel = fmt.Sprintf("L%d–L%d", lo, hi)
					}
					a.mobileCodeCommentCard(c, mobileCodeCommentConfig{
						key:         "rf-comment",
						badge:       rangeLabel,
						subtitle:    "· " + path.Base(fb.selectedPath),
						draft:       &fb.commentDraft,
						placeholder: "写下对所选代码行的评论…",
						fieldLabel:  "代码行评论",
						closeLabel:  "清除选区",
						submitLabel: "将所选代码行加入草稿",
						canSubmit:   true,
						statusText:  fb.commentAdded,
						onClose: func() {
							fb.rangeStart, fb.rangeEnd = 0, 0
							a.refresh()
						},
						onSubmit: func() {
							a.attachReviewLineComment(r)
						},
					})
				}
			})
		}
	})
}

func (a *mobileApp) reviewWorkspaceFileTreeLayer(c *ui.Context, r *reviewState, fb *mobileReviewFileBrowser) {
	p := palette(c)
	// Hierarchical collapsible workspace file tree
	changedKinds := map[string]string{}
	for _, cf := range r.files {
		clean := strings.TrimPrefix(path.Clean(cf.Path), "./")
		changedKinds[clean] = cf.Kind
	}
	if a.preview {
		if _, ok := changedKinds["cmd/shioji-mobile/quote_sidechat_ios.go"]; !ok {
			changedKinds["cmd/shioji-mobile/quote_sidechat_ios.go"] = "added"
		}
		if _, ok := changedKinds["cmd/shioji-mobile/review_files_ios.go"]; !ok {
			changedKinds["cmd/shioji-mobile/review_files_ios.go"] = "modified"
		}
		if _, ok := changedKinds["internal/mobileclient/reconnect_hysteresis.go"]; !ok {
			changedKinds["internal/mobileclient/reconnect_hysteresis.go"] = "added"
		}
	}
	gitBadge := func(kind string) (string, ui.Color) {
		switch strings.ToLower(strings.TrimSpace(kind)) {
		case "added", "new", "untracked":
			return "A", p.active
		case "deleted", "removed":
			return "D", p.danger
		case "modified", "renamed", "changed":
			return "M", p.secondary
		default:
			return "", p.secondary
		}
	}

	ui.Column(c.Key("review-file-tree")).Fill().Background(p.canvas).Children(func() {
		// Compact search bar matching the segmented control above
		ui.Column(c.Key("rf-search-bar")).FillWidth().Padding(2, pageInset, 8, pageInset).Shrink(0).Children(func() {
			var in ui.Element
			searchRow := ui.Row(c.Key("rf-filter-box")).FillWidth().Height(36).Padding(0, 10).Gap(7).
				Radius(10).Background(p.panel).Border(0.5, p.line).AlignItems(ui.Center)
			searchRow.Children(func() {
				ui.Icon(c, searchSymbol).Size(14, 14).TextColor(p.secondary).Shrink(0).PassThrough()
				in = ui.TextInputBase(c.Key("rf-filter-in"), &fb.query).Grow(1).MinWidth(0).Height(34).PaddingX(0).
					FontSize(13.5 * c.Preferences().TextScale).TextColor(p.ink).PlaceholderColor(p.secondary).
					Label("过滤工作区文件").Placeholder("筛选文件名或路径…")
				if fb.query != "" {
					clr := ui.ButtonBase(c.Key("rf-filter-clear")).Size(24, 24).Radius(12).
						AlignItems(ui.Center).Justify(ui.Center).Role(ui.RoleButton).Label("清除筛选").OnClick(func() {
						fb.query = ""
						a.refresh()
					}).KeepFocus()
					applyButtonPress(clr)
					clr.Children(func() {
						ui.Icon(c, closeSymbol).Size(12, 12).TextColor(p.secondary).PassThrough()
					})
				}
			})
			if in.Focused() {
				searchRow.Border(1, p.secondary)
			}
			if in.Submitted() {
				a.searchReviewFiles(r)
			}
		})
		ui.Row(c).FillWidth().Height(1).Background(p.line).Shrink(0)

		ui.Scroll(c.Key("rf-list-scroll")).Grow(1).Basis(0).Padding(4, 0, 36, 0).Children(func() {
			needle := strings.ToLower(strings.TrimSpace(fb.query))
			if needle != "" {
				// Flat filtered results showing filename + parent directory
				shown := 0
				for _, f := range fb.files {
					if !strings.Contains(strings.ToLower(f.Path), needle) {
						continue
					}
					shown++
					dir := path.Dir(f.Path)
					if dir == "." {
						dir = ""
					}
					fileCopy := f
					row := ui.ButtonBase(c.Key("rf-flat:"+f.Path)).FillWidth().MinHeight(46).
						Padding(6, pageInset).Gap(10).AlignItems(ui.Center).
						Role(ui.RoleButton).Label(f.Path).OnClick(func() {
						mygo.Haptics.Light()
						a.openReviewWorkspaceFile(r, fileCopy)
					})
					applyButtonPress(row)
					row.Children(func() {
						ui.Icon(c, fileCodeSymbol).Size(15, 15).TextColor(p.secondary).Shrink(0).PassThrough()
						ui.Column(c).Grow(1).MinWidth(0).Gap(1).PassThrough().Children(func() {
							oneLine(c, path.Base(f.Path), 14, p.ink).Ellipsis("…")
							if dir != "" {
								oneLine(c, dir, 11.5, p.secondary).Font("monospace").Ellipsis("…")
							}
						})
						if code, col := gitBadge(changedKinds[strings.TrimPrefix(path.Clean(f.Path), "./")]); code != "" {
							oneLine(c, code, 11.5, col).Font("monospace").FontWeight(600).Shrink(0).PassThrough()
						}
					})
					ui.Row(c).FillWidth().Padding(0, 0, 0, pageInset+25).Children(func() {
						ui.Row(c).FillWidth().Height(0.5).Background(p.line)
					})
				}
				fb.search.status(c)
				if shown == 0 && !fb.search.busy && fb.search.err == "" {
					ui.Column(c).FillWidth().PaddingX(pageInset).Children(func() {
						if !a.preview && !strings.EqualFold(fb.searched, needle) {
							action(c, "搜索工作区文件", func() { a.searchReviewFiles(r) }).AlignSelf(ui.Start).PaddingX(0)
						} else {
							mobileMessage(c, "没有匹配的工作区文件")
						}
					})
				}
				if fb.truncated && strings.EqualFold(fb.searched, needle) {
					ui.Column(c).FillWidth().PaddingX(pageInset).Children(func() {
						mobileMessage(c, "搜索结果已截断，请缩小查询范围")
					})
				}
				return
			}

			// Collapsible tree view with vertical indent guides
			rows := fb.directoryRows("", 0, nil)
			if a.preview {
				rows = flattenMobileFileTree(buildMobileFileTree(fb.files), fb.expanded)
			}
			if req := fb.dirRequests[""]; req != nil {
				ui.Column(c).FillWidth().PaddingX(pageInset).Children(func() {
					req.status(c)
					if req.err != "" && (!a.model.Connected || a.model.WorkerMinor >= protocol.WorkspaceFilesMinor) {
						action(c, "重试", func() { a.loadReviewDirectory(r, "") }).AlignSelf(ui.Start).PaddingX(0)
					}
				})
				if req.busy || req.err != "" {
					return
				}
			}
			if len(rows) == 0 {
				ui.Column(c).FillWidth().PaddingX(pageInset).Children(func() {
					mobileMessage(c, "工作区暂无文件")
				})
				return
			}
			for _, tr := range rows {
				node := tr.node
				depth := tr.depth
				isOpen := node.isDir && fb.expanded[node.fullPath]
				row := ui.ButtonBase(c.Key("rf-tree:"+node.fullPath)).FillWidth().Height(40).
					Padding(0, pageInset).Gap(0).AlignItems(ui.Center).
					Role(ui.RoleButton).Label(node.fullPath).OnClick(func() {
					if node.isDir {
						mygo.Haptics.Selection()
						fb.expanded[node.fullPath] = !fb.expanded[node.fullPath]
						if !a.preview && fb.expanded[node.fullPath] {
							if _, loaded := fb.directories[node.fullPath]; !loaded {
								a.loadReviewDirectory(r, node.fullPath)
							}
						}
						a.refresh()
						return
					}
					mygo.Haptics.Light()
					a.openReviewWorkspaceFile(r, node.file)
				})
				if depth > 0 {
					row.Transition(mobilePanelTransition)
				}
				applyButtonPress(row)
				row.Children(func() {
					// Ancestor indentation guides aligned under parent folder chevrons
					for d := 0; d < depth; d++ {
						ui.Box(c.Key(fmt.Sprintf("g-%d", d))).Width(18).FillHeight().Shrink(0).PassThrough().Children(func() {
							ui.Box(c).Absolute().Left(6).Top(0).Bottom(0).Width(1).Background(p.line).PassThrough()
						})
					}
					ui.Row(c).Grow(1).MinWidth(0).Gap(7).AlignItems(ui.Center).PassThrough().Children(func() {
						if node.isDir {
							target := float32(-90)
							if isOpen {
								target = 0
							}
							angle := row.AnimateTo("tree-chev", target, ui.Animation{Duration: mobileToolDisclosureDuration, Ease: ui.EaseOut})
							ui.Row(c).Width(14).Justify(ui.Center).AlignItems(ui.Center).Shrink(0).PassThrough().Children(func() {
								ui.Icon(c, downSymbol).Size(12, 12).TextColor(p.secondary).Transform(ui.Rotation(angle)).PassThrough()
							})
							ui.Icon(c, folderSymbol).Size(15, 15).TextColor(p.secondary).Shrink(0).PassThrough()
							oneLine(c, node.name, 14, p.ink).FontWeight(500).Grow(1).MinWidth(0).Ellipsis("…").PassThrough()
							if a.preview {
								oneLine(c, fmt.Sprintf("%d", node.fileCount), 11.5, p.secondary).Font("monospace").Shrink(0).PassThrough()
							}
						} else {
							ui.Box(c).Width(14).Height(14).Shrink(0).PassThrough()
							ui.Icon(c, fileCodeSymbol).Size(15, 15).TextColor(p.secondary).Shrink(0).PassThrough()
							oneLine(c, node.name, 14, p.ink).Grow(1).MinWidth(0).Ellipsis("…").PassThrough()
							code, col := gitBadge(changedKinds[node.fullPath])
							if node.gitStatus != "" {
								code = node.gitStatus
							}
							if code != "" {
								oneLine(c, code, 11.5, col).Font("monospace").FontWeight(600).Shrink(0).PassThrough()
							}
						}
					})
				})
				if req := fb.dirRequests[node.fullPath]; isOpen && req != nil && (req.busy || req.err != "") {
					ui.Column(c.Key("rf-dir-status:" + node.fullPath)).PaddingX(pageInset + float32(depth+1)*18).Children(func() {
						req.status(c)
						if req.err != "" {
							action(c, "重试", func() { a.loadReviewDirectory(r, node.fullPath) }).AlignSelf(ui.Start)
						}
					})
				}
			}
		})
	})
}
