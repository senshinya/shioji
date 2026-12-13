//go:build ios || android

package main

import (
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type mobileReviewFileBrowser struct {
	query        string
	querySig     *ui.Signal[string]
	rev          *ui.Signal[uint64]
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

func (fb *mobileReviewFileBrowser) signal() *ui.Signal[uint64] {
	if fb.rev == nil {
		fb.rev = ui.NewSignal(uint64(0))
	}
	return fb.rev
}

func (fb *mobileReviewFileBrowser) bump() {
	if fb != nil && fb.rev != nil {
		fb.rev.Set(fb.rev.Peek() + 1)
	}
}

func (fb *mobileReviewFileBrowser) querySignal() *ui.Signal[string] {
	if fb.querySig == nil {
		fb.querySig = ui.NewSignal(fb.query)
	}
	return fb.querySig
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

func (a *mobileApp) reviewModeSwitcher(selected func() string, onChange func(string)) {
	trackBg := mobilePalette.panel
	thumbBg := s.LightDark(lightColors.canvas, darkColors.selected)
	tabs := []string{"改动", "文件"}
	width := 100 / float32(len(tabs))
	leftPct := ui.AnimateTo(func() float32 {
		cur := selected()
		for i, t := range tabs {
			if t == cur {
				return float32(i) * width
			}
		}
		return 0
	}, ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond}})
	inkAnim := ui.Animate(&ui.Transition{Animation: mobileNonMotion(140 * time.Millisecond), Colors: true})

	ui.Column().Style(s.Width(s.Fill), s.Padding(0, 3)).Children(func() {
		ui.Box().Key("track").Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(2), s.Bottom(2), s.Radius(10), s.Background(trackBg), s.BorderWidth(0.5), s.BorderColor(mobilePalette.line), s.ZIndex(-2)).PassThrough(true)
		ui.Row().Style(s.Width(s.Fill)).Children(func() {
			ui.Box().Key("thumb").Style(
				s.Position(s.Absolute),
				s.Top(5), s.Bottom(5),
				s.Width(s.Percent(width)),
				s.Left(func() s.Length { return s.Percent(leftPct.Get()) }),
				s.Radius(8), s.Background(thumbBg),
				s.BorderWidth(0.5), s.BorderColor(mobilePalette.floatingEdge),
				s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: mobilePalette.floatingShadow}),
				s.ZIndex(-1),
			).PassThrough(true)
			for _, title := range tabs {
				title := title
				isActive := func() bool { return selected() == title }
				btn := ui.ButtonBase().Key(title).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(38), s.Radius(8), s.Align(s.Center), s.Justify(s.Center)).
					Role(ui.RoleTab).Label(title).AccessSelected(isActive).OnClick(func() {
					if title != ui.Untrack(selected) {
						mygo.Haptics.Selection()
						onChange(title)
					}
				})
				applyButtonPress(btn)
				btn.Children(func() {
					oneLine(title, 13.5, mobilePalette.secondary).Style(
						s.TextColor(func() s.Color {
							if isActive() {
								return mobilePalette.ink
							}
							return mobilePalette.secondary
						}),
						s.FontWeight(func() s.Weight {
							if isActive() {
								return 620
							}
							return 500
						}),
						inkAnim,
					).PassThrough(true)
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
			fb.bump()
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
		fb.bump()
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
		fb.bump()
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
		fb.bump()
		return
	}
	q := protocol.WorkspaceFileReadQuery{
		WorkspaceID: r.session.WorkspaceID,
		SessionID:   r.session.ID,
		Path:        file.Path,
	}
	fb.bump()
	a.pageJob(r.parent, &fb.req, "workspace.files.read", q, decodePage(func(res protocol.WorkspaceFileContent) error {
		if fb.selectedPath != file.Path || res.Path != file.Path {
			return nil
		}
		if res.Binary {
			fb.fileErr = "二进制文件不支持行内预览"
			fb.fileLines = nil
			fb.reader = nil
			fb.bump()
			return nil
		}
		fb.fileLines = strings.Split(res.Content, "\n")
		a.buildReviewFileReader(fb, file.Path, res.Content)
		fb.bump()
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
			fb.bump()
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
	canSubmit   func(string) bool
	busy        func() bool
	statusText  string
	extraStatus func()
	onClose     func()
	onSubmit    func()
}

// mobileCodeCommentCard is the shared floating code-comment composer used by
// both the iOS Diff review pane and the iOS read-only File reader pane.
func (a *mobileApp) mobileCodeCommentCard(cfg mobileCodeCommentConfig) {
	draftSig := ui.NewSignal(*cfg.draft)
	ui.Watch(draftSig.Get, func(next, _ string) { *cfg.draft = next })
	isBusy := func() bool {
		if cfg.busy != nil {
			return cfg.busy()
		}
		return false
	}
	isSubmitReady := func() bool {
		if isBusy() {
			return false
		}
		if cfg.canSubmit != nil {
			return cfg.canSubmit(draftSig.Get())
		}
		return true
	}
	colorAnim := ui.Animate(&ui.Transition{Animation: mobileNonMotion(140 * time.Millisecond), Colors: true})

	ui.Column().Key(cfg.key+"-wrap").Style(s.Width(s.Fill), s.Padding(6, pageInset, 8, pageInset), s.NoShrink(true), mobilePanelStyle).Children(func() {
		floatingSurface(ui.Column().Key(cfg.key+"-col").Style(s.Width(s.Fill), s.NoShrink(true)), 20).
			Style(s.Padding(8, 8, 8, 14), s.Gap(4)).Children(func() {
			ui.Row().Key(cfg.key+"-head").Style(s.Width(s.Fill), s.Height(22), s.Align(s.Center), s.Gap(6)).Children(func() {
				oneLine(cfg.badge, 11.5, mobilePalette.ink).Style(s.Font("monospace"), s.FontWeight(600), s.NoShrink(true))
				if cfg.subtitle != "" {
					oneLine(cfg.subtitle, 11.5, mobilePalette.secondary).Style(s.Grow(1), s.MinWidth(0), s.Ellipsis("…"))
				} else {
					ui.Spacer().Style(s.Grow(1))
				}
				closeBtn := ui.ButtonBase().Key(cfg.key+"-close").Style(s.Width(24), s.Height(24), s.Radius(12), s.Align(s.Center), s.Justify(s.Center)).Disabled(isBusy).KeepFocus().
					Role(ui.RoleButton).Label(cfg.closeLabel).OnClick(func() {
					mygo.Haptics.Light()
					if cfg.onClose != nil {
						cfg.onClose()
					}
				})
				applyButtonPress(closeBtn)
				closeBtn.Children(func() {
					ui.Icon(closeSymbol).Style(s.Width(11.5), s.Height(11.5), s.TextColor(mobilePalette.secondary)).PassThrough(true)
				})
			})
			ui.Row().Key(cfg.key+"-row").Style(s.Width(s.Fill), s.Gap(8), s.Align(s.End)).Children(func() {
				ui.TextAreaBase(draftSig).
					Placeholder(cfg.placeholder).Key(cfg.key+"-in").
					Style(s.FontSize(mobileScaledSize(13.5)), s.TextColor(mobilePalette.ink), s.PlaceholderColor(mobilePalette.secondary), s.Height(40), s.Grow(1), s.MinWidth(0), s.Padding(2, 0)).Disabled(isBusy).Label(cfg.fieldLabel)
				addBtn := ui.ButtonBase().Key(cfg.key+"-add").Style(
					s.Width(32), s.Height(32), s.Radius(16), s.Align(s.Center), s.Justify(s.Center),
					s.Background(func() s.Color {
						if isSubmitReady() {
							return mobilePalette.ink
						}
						return mobilePalette.selected
					}),
					colorAnim,
				).Disabled(func() bool { return !isSubmitReady() }).KeepFocus().
					Role(ui.RoleButton).Label(cfg.submitLabel).OnClick(func() {
					if ui.Untrack(isSubmitReady) && cfg.onSubmit != nil {
						mygo.Haptics.Light()
						cfg.onSubmit()
					}
				})
				applyButtonPress(addBtn)
				addBtn.Children(func() {
					ui.Icon(sendSymbol).Style(
						s.Width(14), s.Height(14),
						s.TextColor(func() s.Color {
							if isSubmitReady() {
								return mobilePalette.canvas
							}
							return mobilePalette.secondary
						}),
						colorAnim,
					).PassThrough(true)
				})
			})
			if cfg.statusText != "" {
				oneLine(cfg.statusText, 11.5, mobilePalette.secondary)
			}
			if cfg.extraStatus != nil {
				cfg.extraStatus()
			}
		})
	})
}

// reviewWorkspaceFilesView renders the redesigned read-only workspace file
// browser, native syntax-highlighted code reader, and floating line-range
// comment composer inside the Review sheet/inspector.
func (a *mobileApp) reviewWorkspaceFilesView(r *reviewState) {
	fb := a.ensureReviewFileBrowser(r)
	if a.preview && !fb.loaded || !a.preview && fb.dirRequests[""] == nil {
		a.loadReviewWorkspaceFiles(r)
	}

	// Keep the file tree mounted underneath while the read-only code reader slides
	// in from the right (matching iOS Diff file detail transition).
	ui.Box().Key("review-files-stack").Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip), s.Background(mobilePalette.canvas)).Children(func() {
		// Base layer: hierarchical collapsible workspace file tree
		a.reviewWorkspaceFileTreeLayer(r, fb)

		// Overlay layer: read-only syntax-highlighted code viewer + floating comment card
		ui.Dynamic(func() {
			_ = fb.signal().Get()
			_ = fb.req.signal().Get()
			_ = a.signals().reviewRev.Get()
			if fb.selectedPath == "" {
				return
			}
			c := ui.Current()
			p := palette()
			dark := c.Theme().Dark
			dir := path.Dir(fb.selectedPath)
			if dir == "." {
				dir = ""
			}
			readerLayer := ui.Column().Key("review-file-reader:"+fb.selectedPath).Style(s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill), s.Background(mobilePalette.canvas), mobileHorizontalStyle(100))
			readerLayer.Children(func() {
				// Compact single-row file breadcrumb bar (no gray pill boxes)
				ui.Row().Key("rf-head").Style(s.Width(s.Fill), s.Padding(2, pageInset, 8, max(0, pageInset-12)), s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
					backBtn := ui.ButtonBase().Key("rf-back").Style(s.Width(mobileTapSize()), s.Height(mobileTapSize()), s.Radius(mobileTapSize()/2), s.Align(s.Center), s.Justify(s.Center)).Role(ui.RoleButton).Label("返回文件列表").OnClick(func() {
						mygo.Haptics.Light()
						fb.selectedPath = ""
						fb.reader = nil
						fb.rangeStart, fb.rangeEnd = 0, 0
						fb.bump()
						a.refresh()
					})
					applyButtonPress(backBtn)
					backBtn.Children(func() {
						ui.Icon(backSymbol).Style(s.Width(14), s.Height(14), s.TextColor(mobilePalette.secondary)).PassThrough(true)
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
						oneLine(path.Base(fb.selectedPath), 14, mobilePalette.ink).Style(s.FontWeight(600))
						if dir != "" {
							oneLine(dir, 11.5, mobilePalette.secondary).Style(s.Font("monospace"), s.Ellipsis("…"))
						}
					})
					oneLine("只读", 11.5, mobilePalette.secondary).Style(s.NoShrink(true))
				})
				ui.Row().Style(s.Width(s.Fill), s.Height(1), s.Background(mobilePalette.line), s.NoShrink(true))

				// Native syntax-highlighted read-only code viewer (pure canvas background, SoftWrap)
				switch {
				case fb.req.busy:
					ui.Column().Style(s.Grow(1), s.Basis(0), s.Padding(16, pageInset)).Children(func() {
						oneLine("正在读取文件内容…", 13, mobilePalette.secondary)
					})
				case fb.fileErr != "" || fb.req.err != "":
					ui.Column().Style(s.Grow(1), s.Basis(0), s.Padding(16, pageInset)).Children(func() {
						message := fb.fileErr
						if message == "" {
							message = fb.req.err
						}
						label(message, 13, mobilePalette.warning)
						action("重试", func() {
							a.openReviewWorkspaceFile(r, domain.WorkspaceFile{Root: fb.selectedRoot, Path: fb.selectedPath})
						}).Style(s.AlignSelf(s.Start))
					})
				case fb.reader != nil:
					th := editor.DefaultTheme(ui.Untrack(c.Theme))
					th.Background = p.canvas
					th.Text = p.ink
					th.LineNumber = p.secondary
					th.ActiveLineNumber = p.secondary
					th.Selection = p.ink.Alpha(0.14)
					th.InactiveSelection = p.ink.Alpha(0.10)
					fb.reader.Theme = th
					fb.reader.Font = editor.Font{Family: a.codeFont(), Size: 12 * ui.Untrack(c.Preferences).TextScale}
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
					editor.View(fb.reader).Key("rf-editor").Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0))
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
					a.mobileCodeCommentCard(mobileCodeCommentConfig{
						key:         "rf-comment",
						badge:       rangeLabel,
						subtitle:    "· " + path.Base(fb.selectedPath),
						draft:       &fb.commentDraft,
						placeholder: "写下对所选代码行的评论…",
						fieldLabel:  "代码行评论",
						closeLabel:  "清除选区",
						submitLabel: "将所选代码行加入草稿",
						statusText:  fb.commentAdded,
						onClose: func() {
							fb.rangeStart, fb.rangeEnd = 0, 0
							fb.bump()
							a.refresh()
						},
						onSubmit: func() {
							a.attachReviewLineComment(r)
						},
					})
				}
			})
		})
	})
}

func (a *mobileApp) reviewWorkspaceFileTreeLayer(r *reviewState, fb *mobileReviewFileBrowser) {
	querySig := fb.querySignal()
	ui.Watch(querySig.Get, func(next, _ string) { fb.query = next })

	gitBadge := func(kind string) (string, s.Color) {
		switch strings.ToLower(strings.TrimSpace(kind)) {
		case "added", "new", "untracked":
			return "A", mobilePalette.active
		case "deleted", "removed":
			return "D", mobilePalette.danger
		case "modified", "renamed", "changed":
			return "M", mobilePalette.secondary
		default:
			return "", mobilePalette.secondary
		}
	}

	ui.Column().Key("review-file-tree").Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(mobilePalette.canvas)).Children(func() {
		// Compact search bar matching the segmented control above
		ui.Column().Key("rf-search-bar").Style(s.Width(s.Fill), s.Padding(2, pageInset, 8, pageInset), s.NoShrink(true)).Children(func() {
			searchRow := ui.Row().Key("rf-filter-box").Style(
				s.Width(s.Fill), s.Height(36), s.Padding(0, 10), s.Gap(7), s.Radius(10),
				s.Background(mobilePalette.panel), s.BorderWidth(0.5), s.BorderColor(mobilePalette.line),
				s.Align(s.Center),
				s.FocusWithin(s.BorderWidth(1), s.BorderColor(mobilePalette.secondary)),
			)
			searchRow.Children(func() {
				ui.Icon(searchSymbol).Style(s.Width(14), s.Height(14), s.TextColor(mobilePalette.secondary), s.NoShrink(true)).PassThrough(true)
				ui.TextInputBase(querySig).
					Placeholder("筛选文件名或路径…").OnSubmit(func() {
					a.searchReviewFiles(r)
				}).Key("rf-filter-in").Style(s.Grow(1), s.MinWidth(0), s.Height(34), s.Padding(0, 0, 0, 0), s.FontSize(mobileScaledSize(13.5)), s.TextColor(mobilePalette.ink), s.PlaceholderColor(mobilePalette.secondary)).
					Label("过滤工作区文件")
				ui.Show(func() bool { return querySig.Get() != "" }, func() {
					clr := ui.ButtonBase().Key("rf-filter-clear").Style(s.Width(24), s.Height(24), s.Radius(12), s.Align(s.Center), s.Justify(s.Center)).Role(ui.RoleButton).Label("清除筛选").OnClick(func() {
						fb.query = ""
						querySig.Set("")
						fb.bump()
						a.refresh()
					}).KeepFocus()
					applyButtonPress(clr)
					clr.Children(func() {
						ui.Icon(closeSymbol).Style(s.Width(12), s.Height(12), s.TextColor(mobilePalette.secondary)).PassThrough(true)
					})
				})
			})
		})
		ui.Row().Style(s.Width(s.Fill), s.Height(1), s.Background(mobilePalette.line), s.NoShrink(true))

		ui.ScrollView().Key("rf-list-scroll").Style(s.Grow(1), s.Basis(0), s.Padding(4, 0, 36, 0)).Children(func() {
			ui.Dynamic(func() {
				_ = fb.signal().Get()
				_ = fb.search.signal().Get()
				_ = a.signals().reviewRev.Get()
				for _, req := range fb.dirRequests {
					if req != nil {
						_ = req.signal().Get()
					}
				}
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
				needle := strings.ToLower(strings.TrimSpace(querySig.Get()))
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
						row := ui.ButtonBase().Key("rf-flat:"+f.Path).Style(s.Width(s.Fill), s.MinHeight(46), s.Padding(6, pageInset), s.Gap(10), s.Align(s.Center)).
							Role(ui.RoleButton).Label(f.Path).OnClick(func() {
							mygo.Haptics.Light()
							a.openReviewWorkspaceFile(r, fileCopy)
						})
						applyButtonPress(row)
						row.Children(func() {
							ui.Icon(fileCodeSymbol).Style(s.Width(15), s.Height(15), s.TextColor(mobilePalette.secondary), s.NoShrink(true)).PassThrough(true)
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).PassThrough(true).Children(func() {
								oneLine(path.Base(f.Path), 14, mobilePalette.ink).Style(s.Ellipsis("…"))
								if dir != "" {
									oneLine(dir, 11.5, mobilePalette.secondary).Style(s.Font("monospace"), s.Ellipsis("…"))
								}
							})
							if code, col := gitBadge(changedKinds[strings.TrimPrefix(path.Clean(f.Path), "./")]); code != "" {
								oneLine(code, 11.5, col).Style(s.Font("monospace"), s.FontWeight(600), s.NoShrink(true)).PassThrough(true)
							}
						})
						ui.Row().Style(s.Width(s.Fill), s.Padding(0, 0, 0, pageInset+25)).Children(func() {
							ui.Row().Style(s.Width(s.Fill), s.Height(0.5), s.Background(mobilePalette.line))
						})
					}
					fb.search.status()
					if shown == 0 && !fb.search.busy && fb.search.err == "" {
						ui.Column().Style(s.Width(s.Fill), s.Padding(0, pageInset, 0, pageInset)).Children(func() {
							if !a.preview && !strings.EqualFold(fb.searched, needle) {
								action("搜索工作区文件", func() { a.searchReviewFiles(r) }).Style(s.AlignSelf(s.Start), s.Padding(0, 0, 0, 0))
							} else {
								mobileMessage("没有匹配的工作区文件")
							}
						})
					}
					if fb.truncated && strings.EqualFold(fb.searched, needle) {
						ui.Column().Style(s.Width(s.Fill), s.Padding(0, pageInset, 0, pageInset)).Children(func() {
							mobileMessage("搜索结果已截断，请缩小查询范围")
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
					ui.Column().Style(s.Width(s.Fill), s.Padding(0, pageInset, 0, pageInset)).Children(func() {
						req.status()
						if req.err != "" && (!a.model.Connected || a.model.WorkerMinor >= protocol.WorkspaceFilesMinor) {
							action("重试", func() { a.loadReviewDirectory(r, "") }).Style(s.AlignSelf(s.Start), s.Padding(0, 0, 0, 0))
						}
					})
					if req.busy || req.err != "" {
						return
					}
				}
				if len(rows) == 0 {
					ui.Column().Style(s.Width(s.Fill), s.Padding(0, pageInset, 0, pageInset)).Children(func() {
						mobileMessage("工作区暂无文件")
					})
					return
				}
				for _, tr := range rows {
					node := tr.node
					depth := tr.depth
					isOpen := node.isDir && fb.expanded[node.fullPath]
					row := ui.ButtonBase().Key("rf-tree:"+node.fullPath).Style(s.Width(s.Fill), s.Height(40), s.Padding(0, pageInset), s.Gap(0), s.Align(s.Center)).
						Role(ui.RoleButton).Label(node.fullPath).OnClick(func() {
						if node.isDir {
							mygo.Haptics.Selection()
							fb.expanded[node.fullPath] = !fb.expanded[node.fullPath]
							if !a.preview && fb.expanded[node.fullPath] {
								if _, loaded := fb.directories[node.fullPath]; !loaded {
									a.loadReviewDirectory(r, node.fullPath)
								}
							}
							fb.bump()
							a.refresh()
							return
						}
						mygo.Haptics.Light()
						a.openReviewWorkspaceFile(r, node.file)
					})
					if depth > 0 {
						row.Style(mobilePanelStyle)
					}
					applyButtonPress(row)
					row.Children(func() {
						// Ancestor indentation guides aligned under parent folder chevrons
						for d := 0; d < depth; d++ {
							ui.Box().Key(fmt.Sprintf("g-%d", d)).Style(s.Width(18), s.Height(s.Fill), s.NoShrink(true)).PassThrough(true).Children(func() {
								ui.Box().Style(s.Position(s.Absolute), s.Left(6), s.Top(0), s.Bottom(0), s.Width(1), s.Background(mobilePalette.line)).PassThrough(true)
							})
						}
						ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(7), s.Align(s.Center)).PassThrough(true).Children(func() {
							if node.isDir {
								target := float32(-90)
								if isOpen {
									target = 0
								}
								ui.Row().Style(s.Width(14), s.Justify(s.Center), s.Align(s.Center), s.NoShrink(true)).PassThrough(true).Children(func() {
									ui.Icon(downSymbol).Style(
										s.Width(12), s.Height(12),
										s.TextColor(mobilePalette.secondary),
										s.Rotate(target),
										ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: mobileToolDisclosureDuration, Ease: ui.EaseOut}, Pose: true}),
									).PassThrough(true)
								})
								ui.Icon(folderSymbol).Style(s.Width(15), s.Height(15), s.TextColor(mobilePalette.secondary), s.NoShrink(true)).PassThrough(true)
								oneLine(node.name, 14, mobilePalette.ink).Style(s.FontWeight(500), s.Grow(1), s.MinWidth(0), s.Ellipsis("…")).PassThrough(true)
								if a.preview {
									oneLine(fmt.Sprintf("%d", node.fileCount), 11.5, mobilePalette.secondary).Style(s.Font("monospace"), s.NoShrink(true)).PassThrough(true)
								}
							} else {
								ui.Box().Style(s.Width(14), s.Height(14), s.NoShrink(true)).PassThrough(true)
								ui.Icon(fileCodeSymbol).Style(s.Width(15), s.Height(15), s.TextColor(mobilePalette.secondary), s.NoShrink(true)).PassThrough(true)
								oneLine(node.name, 14, mobilePalette.ink).Style(s.Grow(1), s.MinWidth(0), s.Ellipsis("…")).PassThrough(true)
								code, col := gitBadge(changedKinds[node.fullPath])
								if node.gitStatus != "" {
									code = node.gitStatus
								}
								if code != "" {
									oneLine(code, 11.5, col).Style(s.Font("monospace"), s.FontWeight(600), s.NoShrink(true)).PassThrough(true)
								}
							}
						})
					})
					if req := fb.dirRequests[node.fullPath]; isOpen && req != nil && (req.busy || req.err != "") {
						ui.Column().Key("rf-dir-status:" + node.fullPath).Style(s.Padding(0, pageInset+float32(depth+1)*18, 0, pageInset+float32(depth+1)*18)).Children(func() {
							req.status()
							if req.err != "" {
								action("重试", func() { a.loadReviewDirectory(r, node.fullPath) }).Style(s.AlignSelf(s.Start))
							}
						})
					}
				}
			})
		})
	})
}
