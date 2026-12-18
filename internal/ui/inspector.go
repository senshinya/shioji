package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"slices"
	"strings"
	"time"
)

const (
	inspectorMinWidth             = 312
	inspectorMaxWidth             = 960
	inspectorMinConversationWidth = 360
)

type changesState struct {
	rev           *n.Signal[uint64]
	baseOpenSig   *n.Signal[bool]
	targetOpenSig *n.Signal[bool]
	refSearchSig  *n.Signal[string]

	FailedComparison *domain.DiffComparison
	RefFocusFirst    bool

	CommentNotes []diffCommentNote
	CommentWidth float32

	Locating                bool
	LocateFragment          *editor.DiffTextFragment
	LocateSequence          uint64
	SuppressSelectionAction bool

	Comparison           domain.DiffComparison
	PendingComparison    *domain.DiffComparison
	ComparisonSequence   uint64
	comparisonEpoch      string
	FileSequence         uint64
	Refs                 []domain.DiffEndpoint
	refsLoading          bool
	refsEpoch            string
	BaseOpen, TargetOpen bool
	RefSearch            string
	CommentDrafts        map[diffCommentKey]*diffCommentDraft
	PinnedSnapshot       bool

	Files         []domain.ChangedFile
	load          changesLoadPhase
	Error         string
	NonRepository bool
	Updated       time.Time
	Path          string
	file          fileDiffPhase
	Versions      domain.FileVersions
	Diff          *editor.DiffState
	FilesBrowser  *workspaceFilesState
	DockSeen      bool
	WorkGroups    []app.InspectorGroup
}

func (s *changesState) signal() *n.Signal[uint64] {
	if s.rev == nil {
		s.rev = n.NewSignal(uint64(0))
	}
	return s.rev
}

func (s *changesState) bump() {
	sig := s.signal()
	sig.Set(sig.Peek() + 1)
}

func (s *changesState) baseOpenSignal() *n.Signal[bool] {
	if s.baseOpenSig == nil {
		s.baseOpenSig = n.NewSignal(s.BaseOpen)
	}
	return s.baseOpenSig
}

func (s *changesState) targetOpenSignal() *n.Signal[bool] {
	if s.targetOpenSig == nil {
		s.targetOpenSig = n.NewSignal(s.TargetOpen)
	}
	return s.targetOpenSig
}

func (s *changesState) refSearchSignal() *n.Signal[string] {
	if s.refSearchSig == nil {
		s.refSearchSig = n.NewSignal(s.RefSearch)
	}
	return s.refSearchSig
}

func (s *changesState) syncPickerSignals() {
	if s.baseOpenSig != nil && s.baseOpenSig.Peek() != s.BaseOpen {
		s.baseOpenSig.Set(s.BaseOpen)
	}
	if s.targetOpenSig != nil && s.targetOpenSig.Peek() != s.TargetOpen {
		s.targetOpenSig.Set(s.TargetOpen)
	}
	if s.refSearchSig != nil && s.refSearchSig.Peek() != s.RefSearch {
		s.refSearchSig.Set(s.RefSearch)
	}
}

func (v *View) bumpChanges(state *changesState) {
	if state != nil {
		state.syncPickerSignals()
		state.bump()
	}
	v.bump(v.signals().inspectorRev)
}

type changesLoadPhase uint8

const (
	changesUnloaded changesLoadPhase = iota
	changesLoading
	changesLoaded
	changesRefreshing
)

func (s *changesState) loading() bool { return s.load == changesLoading || s.load == changesRefreshing }
func (s *changesState) loaded() bool  { return s.load == changesLoaded || s.load == changesRefreshing }
func (s *changesState) beginLoad() {
	if s.loaded() {
		s.load = changesRefreshing
	} else {
		s.load = changesLoading
	}
}
func (s *changesState) endLoad(success bool) {
	if success || s.loaded() {
		s.load = changesLoaded
	} else {
		s.load = changesUnloaded
	}
	if success {
		s.NonRepository = false
	}
}

func (s *changesState) failChanges(err error) {
	s.Error = err.Error()
	var remote *protocol.RemoteError
	s.NonRepository = errors.As(err, &remote) && remote.Code == "notGitRepository"
	// Workers predating the structured error return this fixed diagnostic.
	s.NonRepository = s.NonRepository || s.Error == "not a Git repository"
	if s.NonRepository {
		s.Files, s.Refs = nil, nil
		s.BaseOpen, s.TargetOpen = false, false
		s.closeFile()
	}
}

type fileDiffPhase uint8

const (
	fileUnselected fileDiffPhase = iota
	fileAwaiting
	fileAvailable
	fileRefreshing
	fileFailed
	fileFailedWithCache
)

func (s *changesState) fileAvailable() bool {
	return s.file == fileAvailable || s.file == fileRefreshing || s.file == fileFailedWithCache
}
func (s *changesState) selectFile(path string) {
	s.Path = path
	s.file = fileAwaiting
	if s.Versions.Path == path {
		s.file = fileRefreshing
	}
}
func (s *changesState) failFile() {
	if s.Versions.Path == s.Path {
		s.file = fileFailedWithCache
	} else {
		s.file = fileFailed
	}
}
func (s *changesState) receiveFile(versions domain.FileVersions) {
	s.Versions = versions
	s.file = fileAwaiting
	if versions.Path == s.Path {
		s.file = fileAvailable
	}
}
func (s *changesState) closeFile() {
	s.Path, s.file = "", fileUnselected
	s.bump()
}

var refreshIcon = svg("M16 7a7 7 0 1 0 1 5M16 3v4h-4")
var changesIcon = svg("M4 3h8l4 4v10H4zM12 3v4h4M7 10h6M10 8v4M7 14.5h6")
var tasksIcon = svg("M3 4h1M8 4h9M3 10h1M8 10h9M3 16h1M8 16h9")

func (v *View) changesFor(id string) *changesState {
	if v.changes == nil {
		v.changes = map[string]*changesState{}
	}
	state := v.changes[id]
	if state == nil {
		state = &changesState{Comparison: domain.DefaultDiffComparison(), Diff: &editor.DiffState{}}
		v.changes[id] = state
	}
	return state
}
func (v *View) refreshChanges() {
	v.requestChanges(true)
	if v.Model.WorkerMinor < 33 {
		if state := v.changesFor(v.Model.SessionID); state.Path != "" {
			v.openChangedFile(state.Path)
		}
	}
}
func (v *View) requestChanges(force bool) {
	m := v.Model
	if v.Controller == nil || m.SessionID == "" {
		return
	}
	state := v.changesFor(m.SessionID)
	if state.PendingComparison != nil && (!m.Connected || state.comparisonEpoch != m.ConnectionEpoch) {
		state.ComparisonSequence++
		state.finishComparison()
	}
	if !m.Connected {
		return
	}
	if m.WorkerMinor >= 33 {
		draft := state.commentDraft()
		if state.loading() || state.PinnedSnapshot && !force || draft != nil && (draft.Open || draft.Closing) && !force || !force && time.Since(state.Updated) < 3*time.Second {
			return
		}
		next := state.Comparison
		if state.FailedComparison != nil && !state.NonRepository {
			if !force {
				return
			}
			next = *state.FailedComparison
		}
		if force {
			next = unpinDiffComparison(next)
		}
		v.requestComparison(state, next)
		return
	}
	if state.loading() || (!force && time.Since(state.Updated) < 3*time.Second) {
		return
	}
	state.beginLoad()
	_, q := v.gitQuery()
	if !v.do(app.Job{Method: "git.changes", Input: q, Apply: func(m *app.Model, b json.RawMessage, err error) {
		state.endLoad(false)
		state.Updated = time.Now()
		if err != nil {
			state.failChanges(err)
			v.bumpChanges(state)
			return
		}
		state.Error = ""
		if err = json.Unmarshal(b, &state.Files); err != nil {
			state.failChanges(err)
			v.bumpChanges(state)
			return
		}
		state.endLoad(true)
		v.bumpChanges(state)
	}}) {
		state.endLoad(false)
		v.bumpChanges(state)
	}
}
func (v *View) openChangedFile(path string) {
	if v.Controller == nil || !v.Model.Connected {
		return
	}
	state := v.changesFor(v.Model.SessionID)
	state.selectFile(path)
	state.PinnedSnapshot = false
	v.bumpChanges(state)
	if state.PendingComparison != nil && v.Model.WorkerMinor >= 33 {
		v.requestComparison(state, *state.PendingComparison)
		return
	}
	state.FileSequence++
	sequence, epoch := state.FileSequence, v.Model.ConnectionEpoch
	comparisonSequence := state.ComparisonSequence
	state.Error = ""
	_, q := v.gitQuery()
	if v.Model.WorkerMinor >= 33 {
		pair := state.Comparison
		q.Comparison = &pair
	}
	v.do(app.Job{Method: "git.file", Input: protocol.FileQuery{GitQuery: q, Path: path}, Apply: func(m *app.Model, b json.RawMessage, err error) {
		if state.Path != path || state.FileSequence != sequence || state.ComparisonSequence != comparisonSequence || m.ConnectionEpoch != epoch {
			return
		}
		if err != nil {
			state.Error = err.Error()
			state.failFile()
			v.bumpChanges(state)
			return
		}
		var versions domain.FileVersions
		if err = json.Unmarshal(b, &versions); err != nil {
			state.Error = err.Error()
			state.failFile()
			v.bumpChanges(state)
			return
		}
		state.acceptComparedFile(versions)
		v.bumpChanges(state)
	}})
}

func (v *View) scheduleInspectorChangesPoll(c *n.Context) {
	var cancel func()
	var schedule func()
	schedule = func() {
		cancel = c.After(3*time.Second, func() {
			v.requestChanges(false)
			schedule()
		})
	}
	schedule()
	n.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
}

func (v *View) inspector(t *n.Theme, drawer bool, width, limit float32) {
	c := n.Current()
	id := v.Model.SessionID
	state := v.changesFor(id)
	detail := v.Model.Details[id]
	all := domain.SessionWorks(detail)
	works := visibleSessionWorks(detail, all)
	prior := state.DockSeen
	state.DockSeen = true
	if len(all) > 0 || len(v.Model.DelegatedChildren(id)) > 0 || len(v.Model.InspectorLayout.Groups) > 0 || state.WorkGroups != nil {
		v.workInspector(t, drawer, width, limit, state, works, prior)
		return
	}
	v.requestChanges(false)
	v.scheduleInspectorChangesPoll(c)

	sizeReader := c.Size()
	splitDragOver := n.NewSignal(false)
	splitDragValid := n.NewSignal(false)
	closingKind := n.NewSignal("")

	computeLayout := func() (plan *domain.Plan, hasTasks, hasFiles, split bool, first, topKind string, tabs []string, splitHeight, splitLimit, newSplitHeight float32) {
		height := sizeReader.Get().Height
		if height <= 0 {
			height = 600
		}
		plan = v.Model.Details[id].Plan
		hasTasks = plan != nil && (len(plan.Steps) > 0 || plan.Narrative != "")
		splitHeight = v.Model.InspectorSplitHeight
		if splitHeight == 0 {
			splitHeight = height / 2
		}
		splitLimit = max(float32(120), height-240)
		splitHeight = min(max(splitHeight, 120), splitLimit)
		newSplitHeight = min(max(height/2, 120), splitLimit)
		layout := v.Model.InspectorLayout
		first = layout.First
		if first == "" {
			first = "changes"
		}
		topKind = first
		if layout.Joined {
			topKind = layout.Selected
			if topKind == "" {
				topKind = first
			}
		}
		hasFiles = v.Model.WorkerMinor >= protocol.WorkspaceFilesMinor && v.Model.WorkspaceID != ""
		if !hasTasks && topKind == "tasks" {
			topKind = "changes"
		}
		if !hasFiles && topKind == "files" {
			topKind = "changes"
		}
		split = hasTasks && !layout.Joined
		tabs = []string{topKind}
		if hasTasks && layout.Joined {
			tabs = []string{first, otherInspectorView(first)}
		}
		if hasFiles && !slices.Contains(tabs, "files") {
			tabs = append(tabs, "files")
		}
		return
	}

	panel := n.Column().Key("changes-inspector:"+id).Style(
		style.Width(func() style.Length {
			v.signals().inspectorRev.Get()
			w := v.Model.InspectorWidth
			if w <= 0 {
				w = width
			}
			return style.Px(min(max(w, inspectorMinWidth), min(limit, inspectorMaxWidth)))
		}),
		style.NoShrink(true), style.Height(style.Fill), style.Overflow(style.Clip), style.Background(style.Palette.Background),
	).Label("更改侧栏")
	if drawer {
		panel.Style(
			style.Position(style.Absolute), style.Right(0), style.Top(0), style.Bottom(0),
			style.Shadow(style.BoxShadow{X: -4, Y: 0, Blur: 14, Spread: 0, Color: style.RGBA(0, 0, 0, .12)}),
		)
		if !v.splitRoot().resizingInspector {
			panel.Style(drawerMotionStyle())
		}
	}

	applyDrop := func(next app.InspectorLayout) {
		v.Model.InspectorLayout = next
		v.Sync()
		v.bumpChanges(state)
	}

	panel.OnDragOver(func(d inspectorTabDrag, over bool) {
		splitDragValid.Set(over && d.session == id)
		if !over {
			splitDragOver.Set(false)
		}
	}).OnDragMove(func(d inspectorTabDrag, at n.Point) {
		if d.session != id {
			splitDragOver.Set(false)
			return
		}
		b := panel.Bounds()
		height := sizeReader.Get().Height
		splitDragOver.Set(at.Y-b.Y > height*.6)
	}).OnDrop(func(d inspectorTabDrag, at n.Point) {
		splitDragValid.Set(false)
		splitDragOver.Set(false)
		_, hasTasks, _, _, _, _, _, _, _, newSplitHeight := computeLayout()
		if !hasTasks || !v.Model.InspectorLayout.Joined || d.session != id {
			return
		}
		b := panel.Bounds()
		height := sizeReader.Get().Height
		if at.Y-b.Y > height*.6 {
			v.Model.InspectorSplitHeight = newSplitHeight
			applyDrop(app.InspectorLayout{First: otherInspectorView(d.kind), Selected: d.kind})
		}
	})

	extent := n.AnimateTo(func() float32 {
		v.signals().inspectorRev.Get()
		_, _, _, split, _, _, _, _, _, _ := computeLayout()
		if split {
			return 1
		}
		return 0
	}, motionAnimation(200*time.Millisecond))

	type closingState struct {
		set  bool
		kind string
	}
	n.Watch(func() closingState {
		v.signals().inspectorRev.Get()
		_, _, _, split, first, _, _, _, _, _ := computeLayout()
		if split {
			return closingState{set: true, kind: otherInspectorView(first)}
		}
		if extent.Get() <= .01 {
			return closingState{set: true, kind: ""}
		}
		return closingState{}
	}, func(st, _ closingState) {
		if st.set {
			closingKind.Set(st.kind)
		}
	})

	panel.Children(func() {
		type topPaneKey struct {
			kind      string
			tabs      string
			draggable bool
			width     float32
		}
		n.DynamicOn(func() topPaneKey {
			v.signals().inspectorRev.Get()
			_, hasTasks, _, _, _, topKind, tabs, _, _, _ := computeLayout()
			curWidth := width
			if v.Model.InspectorWidth > 0 {
				curWidth = min(max(v.Model.InspectorWidth, inspectorMinWidth), min(limit, inspectorMaxWidth))
			}
			return topPaneKey{
				kind:      topKind,
				tabs:      strings.Join(tabs, ","),
				draggable: hasTasks || len(tabs) > 1,
				width:     curWidth,
			}
		}, func(k topPaneKey) {
			plan, _, _, _, _, _, tabs, _, _, _ := computeLayout()
			v.inspectorPane(n.Untrack(c.Theme), state, plan, "top", k.kind, tabs, k.draggable, mainToolbarHeight, k.width, applyDrop)
		})

		bottom := n.Column().Key("inspector-bottom").Style(
			style.Width(style.Fill),
			style.Height(func() style.Length {
				v.signals().inspectorRev.Get()
				_, _, _, _, _, _, _, splitHeight, _, _ := computeLayout()
				return style.Px(splitHeight * extent.Get())
			}),
			style.NoShrink(true), style.Overflow(style.Clip),
		).IgnoreInput(func() bool {
			v.signals().inspectorRev.Get()
			_, _, _, split, _, _, _, _, _, _ := computeLayout()
			return !split
		})
		bottom.Children(func() {
			type bottomPaneKey struct {
				show  bool
				split bool
				kind  string
				width float32
			}
			n.DynamicOn(func() bottomPaneKey {
				v.signals().inspectorRev.Get()
				_, _, _, split, first, topKind, _, _, _, _ := computeLayout()
				curWidth := width
				if v.Model.InspectorWidth > 0 {
					curWidth = min(max(v.Model.InspectorWidth, inspectorMinWidth), min(limit, inspectorMaxWidth))
				}
				if !split {
					ck := closingKind.Get()
					if extent.Get() > .01 && ck != "" {
						k := ck
						if ck == topKind {
							k = ""
						}
						return bottomPaneKey{show: true, split: false, kind: k, width: curWidth}
					}
					return bottomPaneKey{}
				}
				return bottomPaneKey{show: true, split: true, kind: otherInspectorView(first), width: curWidth}
			}, func(k bottomPaneKey) {
				if !k.show {
					return
				}
				plan, _, _, _, _, _, _, _, _, _ := computeLayout()
				if !k.split {
					if k.kind != "" {
						v.inspectorPane(n.Untrack(c.Theme), state, plan, "bottom", k.kind, []string{k.kind}, true, 36, k.width, nil)
					}
					n.Column().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Height(1), style.Background(style.Palette.Border)).PassThrough(true)
					return
				}
				v.inspectorPane(n.Untrack(c.Theme), state, plan, "bottom", k.kind, []string{k.kind}, true, 36, k.width, applyDrop)
				n.Column().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Height(1), style.Background(style.Palette.Border)).PassThrough(true)

				grip := n.Column().Key("task-panel-resize").Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Height(6), style.Cursor(style.CursorResizeNS)).Focusable().Role(n.RoleSplitter).Label("调整侧栏分区高度")
				var dragging bool
				var startY, startHeight float32
				grip.OnPointer(func(ev n.PointerEvent) {
					_, _, _, _, _, _, _, curSplitHeight, splitLimit, _ := computeLayout()
					switch ev.Kind {
					case n.PointerPress:
						if ev.Button == 0 {
							dragging = true
							startY = ev.Window.Y
							startHeight = curSplitHeight
						}
					case n.PointerMove:
						if dragging {
							delta := startY - ev.Window.Y
							v.Model.InspectorSplitHeight = min(max(startHeight+delta, 120), splitLimit)
							v.bump(v.signals().inspectorRev)
						}
					case n.PointerRelease, n.PointerCancel:
						dragging = false
					}
				}).OnShortcut(0, n.KeyUp, func() {
					_, _, _, _, _, _, _, curSplitHeight, splitLimit, _ := computeLayout()
					v.Model.InspectorSplitHeight = min(max(curSplitHeight+10, 120), splitLimit)
					v.bump(v.signals().inspectorRev)
				}).OnShortcut(0, n.KeyDown, func() {
					_, _, _, _, _, _, _, curSplitHeight, splitLimit, _ := computeLayout()
					v.Model.InspectorSplitHeight = min(max(curSplitHeight-10, 120), splitLimit)
					v.bump(v.signals().inspectorRev)
				})
			})
		})

		n.Row().Key("inspector-actions").Style(style.Position(style.Absolute), style.Right(12), style.Top(mainWindowTopInset), style.Height(toolbarActionSize), style.Gap(6), style.Align(style.Center), style.Background(style.Palette.Background)).Children(func() {
			iconButton(refreshIcon, "刷新更改").Disabled(func() bool {
				v.signals().inspectorRev.Get()
				return !v.Model.Connected
			}).OnClick(func() {
				v.refreshChanges()
				v.Sync()
			})
			iconButton(closeIcon, "关闭更改侧栏").OnClick(func() {
				v.Model.Inspectors[id] = false
				v.Sync()
			})
		})

		n.Show(func() bool {
			v.signals().inspectorRev.Get()
			_, hasTasks, _, _, _, _, _, _, _, _ := computeLayout()
			return hasTasks && v.Model.InspectorLayout.Joined && splitDragValid.Get() && splitDragOver.Get()
		}, func() {
			n.Column().Key("inspector-split-preview").Style(
				style.Position(style.Absolute), style.Left(6), style.Right(6), style.Bottom(6),
				style.Height(func() style.Length {
					_, _, _, _, _, _, _, _, _, newSplitHeight := computeLayout()
					return style.Px(max(0, newSplitHeight-12))
				}),
				style.Radius(6),
				style.Background(colorInspectorDropFill),
				style.BorderWidth(1), style.BorderColor(colorInspectorDropBorder),
				fadeStyle(100*time.Millisecond),
			).PassThrough(true).Label("下方分屏预览")
		})

		n.Column().Style(style.Width(1), style.Position(style.Absolute), style.Left(0), style.Top(0), style.Bottom(0), style.Background(style.Palette.Border)).PassThrough(true)
		grip := n.Column().Key("inspector-resize").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Bottom(0), style.Width(6), style.Cursor(style.CursorResizeEW)).Focusable().Role(n.RoleSplitter).Label("调整右侧栏宽度")
		var dragStartX, dragStartW float32
		grip.OnPointer(func(ev n.PointerEvent) {
			switch ev.Kind {
			case n.PointerPress:
				if ev.Button == 0 {
					v.splitRoot().resizingInspector = true
					dragStartX = ev.Window.X
					dragStartW = v.Model.InspectorWidth
					if dragStartW <= 0 {
						dragStartW = width
					}
					v.bump(v.signals().inspectorRev)
				}
			case n.PointerMove:
				if v.splitRoot().resizingInspector {
					delta := dragStartX - ev.Window.X
					v.Model.InspectorWidth = min(max(dragStartW+delta, inspectorMinWidth), min(limit, inspectorMaxWidth))
					v.bump(v.signals().inspectorRev)
				}
			case n.PointerRelease, n.PointerCancel:
				if v.splitRoot().resizingInspector {
					v.splitRoot().resizingInspector = false
					v.bump(v.signals().inspectorRev)
				}
			}
		}).OnShortcut(0, n.KeyLeft, func() {
			cur := v.Model.InspectorWidth
			if cur <= 0 {
				cur = width
			}
			v.Model.InspectorWidth = min(max(cur+10, inspectorMinWidth), min(limit, inspectorMaxWidth))
			v.bump(v.signals().inspectorRev)
		}).OnShortcut(0, n.KeyRight, func() {
			cur := v.Model.InspectorWidth
			if cur <= 0 {
				cur = width
			}
			v.Model.InspectorWidth = min(max(cur-10, inspectorMinWidth), min(limit, inspectorMaxWidth))
			v.bump(v.signals().inspectorRev)
		})
	})
}

var (
	colorInspectorDropFill   = style.LightDark(style.RGBA(0, 0, 0, .07), style.RGBA(255, 255, 255, .07))
	colorInspectorDropBorder = style.LightDark(style.RGBA(0, 0, 0, .35), style.RGBA(255, 255, 255, .35))
)

// The same two view bodies move between the upper/lower group or a shared tab
// group. Their file selection and scroll state remain owned by changesState.
func (v *View) inspectorPane(t *n.Theme, state *changesState, plan *domain.Plan, key, kind string, tabs []string, draggable bool, headerHeight, width float32, onDrop func(app.InspectorLayout)) {
	pane := n.Column().Key("inspector-pane:"+key).Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1), style.Overflow(style.Clip), style.Background(style.Palette.Background))
	if headerHeight > 0 {
		pane.Style(fadeStyle(200 * time.Millisecond))
	}
	pane.Children(func() {
		mergeSlot := n.NewSignal(false)
		var topInset, bottomInset float32
		right := float32(12)
		if key == "top" {
			topInset, bottomInset, right = mainWindowTopInset, mainToolbarBottomInset, 80
		}
		leftInsetFor := func() float32 {
			inset := float32(12)
			if draggable {
				extra := 0
				if mergeSlot.Get() {
					extra = 1
				}
				inset += float32((len(tabs)+extra)*30) + 6
			}
			return inset
		}
		if draggable {
			defer v.inspectorTabs(t, tabs, kind, (headerHeight+topInset-bottomInset)/2, onDrop, mergeSlot)
		}
		header := func(file bool) {
			if headerHeight == 0 && !file {
				return
			}
			height, headerTop, headerBottom := headerHeight, topInset, bottomInset
			if file && v.Model.WorkerMinor >= 33 {
				height, headerTop, headerBottom = 36, 0, 0
			}
			if height == 0 {
				height = 36
			}
			rightInset := right
			if file && v.Model.WorkerMinor >= 33 {
				rightInset = 12
			}
			n.Row().Style(
				style.Width(style.Fill), style.Height(height), style.NoShrink(true),
				style.Dynamic(func() style.Attr {
					li := leftInsetFor()
					if file && v.Model.WorkerMinor >= 33 {
						li = 12
					}
					return style.Padding(headerTop, rightInset, headerBottom, li)
				}),
				style.Gap(6), style.Align(style.Center),
			).Children(func() {
				if file {
					back := control(5).Style(style.Width(toolbarActionSize), style.Height(toolbarActionSize)).Label("返回更改列表").Tooltip("返回更改列表").Children(func() {
						n.Icon(disclosureRight).Style(style.Width(toolbarIconSize), style.Height(toolbarIconSize), style.TextColor(style.Palette.TextMuted), style.Rotate(180))
					})
					back.OnClick(func() {
						state.closeFile()
						v.bumpChanges(state)
					})
					n.Text(func() string {
						state.signal().Get()
						return state.Path
					}).Style(style.SingleLine(true), style.Grow(1), style.MinWidth(0), style.Ellipsis("…"), style.FontSize(12)).TooltipTruncated()
				} else if kind == "tasks" {
					n.Text("Todo").Label("Todo 标题").Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
				} else if kind == "files" {
					n.Text("文件").Label("文件标题").Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
				} else if draggable {
					n.Text("更改").Label("更改标题").Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
				} else {
					inlineIconText(changesIcon, "更改", n.Font{Family: t.Font, Size: 12, Weight: 400}, 16, 8, style.Palette.TextMuted).Style(style.Grow(1))
				}
			})
		}

		// Each view keeps its own fade snapshot; only the selected view uses live list state.
		view := n.Column().Key("inspector-view:"+kind).Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1), style.Background(style.Palette.Background))
		if headerHeight > 0 {
			view.Style(fadeStyle(140 * time.Millisecond))
		}
		view.Children(func() {
			if kind == "tasks" {
				pane.Label("Todo 面板")
				n.Column().Key("task-body").Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1)).Children(func() {
					header(false)
					v.inspectorTaskList(t, state, plan)
				})
				return
			}
			if kind == "files" {
				pane.Label("文件浏览面板")
				n.Column().Key("files-body").Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1)).Children(func() {
					header(false)
					v.workspaceFilesView(t, state, width)
				})
				return
			}
			pane.Label("文件更改区域")
			modern := v.Model.WorkerMinor >= 33
			fileTop := float32(0)
			if modern {
				fileTop = headerHeight + 38
			}

			n.DynamicOn(func() bool {
				state.signal().Get()
				return state.NonRepository
			}, func(nonRepo bool) {
				if nonRepo {
					header(false)
					n.Column().Key("non-git-directory").Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1), style.Padding(24), style.Gap(12), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						n.Icon(workspaceIcon).Style(style.Width(24), style.Height(24), style.TextColor(style.Palette.TextMuted))
						n.Text("当前目录不是 Git 仓库").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.TextAlign(style.Center))
					})
					return
				}

				if modern {
					header(false)
					v.diffComparisonBar(t, state, width)
				}

				n.Column().Key("inspector-list").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).IgnoreInput(func() bool {
					state.signal().Get()
					return state.Path != ""
				}).Children(func() {
					if !modern {
						header(false)
					}
					n.Show(func() bool {
						state.signal().Get()
						return state.Error != ""
					}, func() {
						n.Text(func() string {
							state.signal().Get()
							return state.Error
						}).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Padding(12))
					})
					n.Show(func() bool {
						state.signal().Get()
						return (state.loading() && !state.loaded()) || (state.loaded() && len(state.Files) == 0 && state.Error == "")
					}, func() {
						n.Text(func() string {
							state.signal().Get()
							if state.loading() && !state.loaded() {
								return "读取更改…"
							}
							return "没有文件更改"
						}).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Padding(12))
					})
					n.List(func() []domain.ChangedFile {
						state.signal().Get()
						return state.Files
					}, func(f domain.ChangedFile) string {
						return f.Path
					}, func(file domain.ChangedFile, _ n.ListRow) {
						row := control(0).Style(style.Width(style.Fill), style.Height(28), style.Padding(0, 12, 0, 12)).Label("查看文件:" + file.Path).Children(func() {
							n.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
								n.Text(file.Path).Style(style.SingleLine(true), style.Grow(1), style.MinWidth(0), style.FontSize(12)).TooltipTruncated()
								a, d := "", ""
								if file.Added != nil && *file.Added != 0 {
									a = fmt.Sprintf("+%d", *file.Added)
								}
								if file.Removed != nil && *file.Removed != 0 {
									d = fmt.Sprintf("−%d", *file.Removed)
								}
								leftColor, rightColor := colorGitAdded, colorGitDeleted
								switch file.Kind {
								case "add":
									if file.Added != nil {
										a = fmt.Sprintf("+%d", *file.Added)
									}
									d, rightColor = "新增", style.Palette.TextMuted
								case "delete":
									a, leftColor = "删除", style.Palette.TextMuted
									if file.Removed != nil {
										d = fmt.Sprintf("−%d", *file.Removed)
									}
								}
								if a == "" && d == "" {
									d, rightColor = "—", style.Palette.TextMuted
								}
								n.Text(a).Style(style.Font("Menlo"), style.FontSize(11), style.FixedLineHeight(18), style.MinWidth(38), style.SingleLine(true), style.NoShrink(true), style.TextAlign(style.End), style.TextColor(leftColor))
								n.Text(d).Style(style.Font("Menlo"), style.FontSize(11), style.FixedLineHeight(18), style.MinWidth(38), style.SingleLine(true), style.NoShrink(true), style.TextAlign(style.End), style.TextColor(rightColor))
							})
						})
						row.OnClick(func() {
							v.openChangedFile(file.Path)
						})
					}).Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1))
				})

				n.Column().Key("inspector-file-layer").Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(fileTop), style.Bottom(0), style.Overflow(style.Clip)).PassThrough(true).Children(func() {
					n.Show(func() bool {
						state.signal().Get()
						return state.Path != ""
					}, func() {
						fileSlideStyle := style.Of(
							style.Enter(style.X(width)),
							style.Exit(style.X(width)),
							n.Animate(&n.Transition{
								Animation: motionAnimation(260 * time.Millisecond),
								Position:  true,
								Pose:      true,
								Colors:    true,
							}),
						)
						n.Column().Key("inspector-file").Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background), fileSlideStyle).Children(func() {
							header(true)
							v.diffBody(t, state)
						})
					})
				})
			})
		})
	})
}

type inspectorTaskRow struct {
	key         string
	kind        string // "explanation", "step", "truncated"
	narrative   string
	explanation string
	step        domain.PlanStep
}

func (v *View) inspectorTaskList(t *n.Theme, state *changesState, plan *domain.Plan) {
	c := n.Current()
	sessionID := v.Model.SessionID
	n.List(func() []inspectorTaskRow {
		v.signals().inspectorRev.Get()
		p := plan
		if cur := v.Model.Details[sessionID].Plan; cur != nil {
			p = cur
		}
		if p == nil {
			return nil
		}
		rows := make([]inspectorTaskRow, 0, len(p.Steps)+2)
		if p.Explanation != "" || p.Narrative != "" {
			rows = append(rows, inspectorTaskRow{
				key:         "explanation",
				kind:        "explanation",
				narrative:   p.Narrative,
				explanation: p.Explanation,
			})
		}
		for i, step := range p.Steps {
			rows = append(rows, inspectorTaskRow{
				key:  fmt.Sprintf("%d:%s", i, step.Text),
				kind: "step",
				step: step,
			})
		}
		if p.Truncated {
			rows = append(rows, inspectorTaskRow{key: "truncated", kind: "truncated"})
		}
		return rows
	}, func(r inspectorTaskRow) string {
		return r.key
	}, func(row inspectorTaskRow, _ n.ListRow) {
		switch row.kind {
		case "truncated":
			n.Text("Todo 内容过长，已截断显示").Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.Padding(8, 12))
			return
		case "explanation":
			n.Column().Style(style.Width(style.Fill), style.Padding(8, 12), style.Gap(8)).Children(func() {
				if row.narrative != "" {
					n.Text(row.narrative).Style(style.FontSize(12), style.FixedLineHeight(20)).Selectable()
				}
				if row.explanation != "" {
					n.Text(row.explanation).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
				}
			})
			return
		}
		step := row.step
		status, color := "待处理", style.Palette.TextMuted
		switch step.Status {
		case "completed":
			status = "已完成"
		case "running", "in_progress":
			status, color = "进行中", style.Palette.Text
		}
		font := n.Font{Family: n.Untrack(c.Theme).Font, Size: transcriptCaptionSize, Weight: 400}
		n.Row().Style(style.Width(style.Fill), style.Padding(8, 12), style.Gap(8), style.Align(style.Baseline)).Label(status + "：" + step.Text).Children(func() {
			switch step.Status {
			case "running", "in_progress":
				transcriptStatusDot(step.Text, font, style.Palette.Success, true)
			case "completed":
				taskStatusSymbol(check, step.Text, font, color)
			default:
				transcriptStatusDot(step.Text, font, style.Palette.TextMuted, false)
			}
			text := n.Text(step.Text).Style(style.Grow(1), style.MinWidth(0), style.FontSize(transcriptCaptionSize), style.FixedLineHeight(20), style.TextColor(color))
			if step.Status == "running" || step.Status == "in_progress" {
				shimmer(text, style.Palette.TextMuted, style.Palette.Text)
			}
		})
	}).Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1)).Label("Todo 列表")
}

type diffBodyViewKey struct {
	phase     fileDiffPhase
	errText   string
	unchanged bool
	sameText  bool
	diffPtr   *editor.DiffState
}

func (v *View) diffBody(t *n.Theme, state *changesState) {
	c := n.Current()
	n.DynamicOn(func() diffBodyViewKey {
		state.signal().Get()
		return diffBodyViewKey{
			phase:     state.file,
			errText:   state.Error,
			unchanged: state.Versions.Unchanged,
			sameText:  state.Versions.Old == state.Versions.New,
			diffPtr:   state.Diff,
		}
	}, func(key diffBodyViewKey) {
		if key.errText != "" && !state.fileAvailable() {
			n.Text(key.errText).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Padding(14))
			return
		}
		if !state.fileAvailable() {
			n.Text("读取文件…").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Padding(14))
			return
		}
		if key.unchanged || key.sameText {
			n.Column().Key("diff-unchanged").Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				message := "此文件在当前比较中没有差异"
				if !key.unchanged {
					message = "此文件没有文本差异"
				}
				n.Text(message).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted)).Label("当前文件无差异")
			})
			return
		}

		syncDiff := func() {
			theme := c.Theme()
			added, deleted, addedFill, deletedFill := gitColors(theme)
			state.Diff.Font = editor.Font{Family: v.Model.Preferences.CodeFont, Size: 11, Weight: 400}
			state.Diff.LineHeight = 23.0 / 11
			state.Diff.Inline = editor.DiffInlineNone
			state.Diff.Indicators = editor.DiffClassic
			state.Diff.Theme = &editor.Theme{
				Background:        theme.Background,
				Text:              theme.Text,
				LineNumber:        subtle(theme),
				Added:             added,
				Deleted:           deleted,
				AddedBackground:   addedFill,
				DeletedBackground: deletedFill,
				Selection:         theme.Text.Alpha(.15),
				InactiveSelection: theme.Text.Alpha(.12),
			}
			state.Diff.TextSelection = v.Model.WorkerMinor >= 33 && state.Versions.Snapshot.ID != ""
			v.configureDiffComments(theme, state)
			state.Diff.Refresh()
		}

		syncDiff()
		var viewer n.Element
		state.Diff.OnView = func() {
			if w := viewer.Bounds().W; w > 0 && w != state.CommentWidth {
				state.CommentWidth = w
				state.bump()
			}
		}
		viewer = editor.DiffView(state.Diff).Key("diff").Style(style.Width(style.Fill), style.Height(style.Fill), style.Grow(1)).Label("原生文件差异")
		n.Effect(func() {
			state.signal().Get()
			v.signals().inspectorRev.Get()
			v.signals().composerRev.Get()
			v.signals().appearanceSig.Get()
			syncDiff()
		})
		v.diffSelectionAction(t, state, viewer)
	})
}
