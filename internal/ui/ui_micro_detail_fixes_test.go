package ui

import (
	"image"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func testInkHorizontalMargins(img *image.RGBA, rect n.Rect, scale float32) (left, right float64, ok bool) {
	b := img.Bounds()
	x0 := max(b.Min.X, int(math.Floor(float64(rect.X*scale))))
	y0 := max(b.Min.Y, int(math.Floor(float64(rect.Y*scale))))
	x1 := min(b.Max.X, int(math.Ceil(float64((rect.X+rect.W)*scale))))
	y1 := min(b.Max.Y, int(math.Ceil(float64((rect.Y+rect.H)*scale))))
	if x1 <= x0+4 || y1 <= y0+4 {
		return 0, 0, false
	}
	ref := img.RGBAAt(x0+2, y0+2)
	minX, maxX := x1, x0
	diff := func(a, b uint8) int {
		if a > b {
			return int(a - b)
		}
		return int(b - a)
	}
	for y := y0 + 2; y < y1-2; y++ {
		for x := x0 + 2; x < x1-2; x++ {
			c := img.RGBAAt(x, y)
			if diff(c.R, ref.R)+diff(c.G, ref.G)+diff(c.B, ref.B) > 45 {
				ok = true
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
			}
		}
	}
	if !ok {
		return 0, 0, false
	}
	return float64(minX)/float64(scale) - float64(rect.X), float64(rect.X+rect.W) - float64(maxX)/float64(scale), true
}

func TestDeviceTabActionLabelIsHorizontallyCentered(t *testing.T) {
	m := deviceUIModel()
	m.ApplyDeviceUpdate("air", func(dm *app.Model) { dm.Connected = false })
	v := New(m, nil, "")
	v.devices = true
	v.deviceSelected = "air"
	ui := n.NewTester(v.View, 1100, 760)
	ui.SetScale(2)
	v.Sync()
	ui.Advance(time.Second)

	btn, ok := ui.Find("重新连接设备")
	if !ok {
		t.Fatal("missing 重新连接设备 button")
	}
	ui.MoveTo(n.Point{X: btn.X + btn.W/2, Y: btn.Y + btn.H/2})
	ui.Advance(200 * time.Millisecond)

	left, right, found := testInkHorizontalMargins(ui.Image(), btn, 2)
	if !found {
		t.Fatal("no ink found inside 重新连接设备 button")
	}
	if math.Abs(left-right) > 1.5 {
		t.Fatalf("deviceTabAction label off-center inside button box: left=%.2f right=%.2f (btn=%+v)", left, right, btn)
	}
}

func TestSettingsSearchRowsAreLeftAligned(t *testing.T) {
	m := layoutModel()
	v := New(m, nil, "")
	s := NewSettings(v)
	s.query = "字体"
	ui := n.NewTester(s.View, 780, 620)
	ui.SetScale(2)
	ui.Advance(time.Second)

	row, ok := ui.Find("外观 · 界面字体")
	if !ok {
		t.Fatal("missing settings search result row")
	}
	left, _, found := testInkHorizontalMargins(ui.Image(), row, 2)
	if !found {
		t.Fatal("no ink found inside settings search row")
	}
	if left > 24 {
		t.Fatalf("settings search result appears centered instead of left-aligned: inkLeft=%.2f row=%+v", left, row)
	}
}

func TestWorkspaceFileTreeNonDirectoryAlignedWithDirectory(t *testing.T) {
	m := layoutModel()
	v := New(m, nil, "")
	st := &changesState{Path: "main.go"}
	fb := st.filesBrowser()
	fb.Root = "/repo"
	fb.Dirs[""] = []protocol.WorkspaceFileEntry{
		{Name: "internal", Path: "internal", IsDir: true},
		{Name: "main.go", Path: "main.go", IsDir: false, GitStatus: "M"},
	}
	ui := n.NewTester(func() {
		th := applyAppearance(m.Preferences)
		n.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			v.workspaceFilesView(th, st, 320)
		})
	}, 320, 400)
	ui.SetScale(2)
	ui.Advance(time.Second)

	dirRow, ok1 := ui.Find("internal")
	fileRow, ok2 := ui.Find("main.go")
	if !ok1 || !ok2 {
		t.Fatalf("missing rows dir=%v file=%v", ok1, ok2)
	}
	img := ui.Image()
	dirLeft, _, okDir := testInkHorizontalMargins(img, dirRow, 2)
	fileLeft, _, okFile := testInkHorizontalMargins(img, fileRow, 2)
	if !okDir || !okFile {
		t.Fatalf("missing ink in tree rows dir=%v file=%v", okDir, okFile)
	}
	// File row skips the 12px chevron so its folder/file icon starts ~18px right of dir's chevron, never ~120px.
	if fileLeft-dirLeft > 30 {
		t.Fatalf("non-directory file shifted too far right (Spacer Grow leak): dirLeft=%.2f fileLeft=%.2f", dirLeft, fileLeft)
	}
}

func TestWorktreeDaySegmentKeepsActiveLabelVisible(t *testing.T) {
	m := layoutModel()
	v := New(m, nil, "")
	ws := m.Snapshot.Workspaces[0]
	ws.Worktree = &domain.WorktreePolicy{AutoCleanup: true, IdleDays: 30, RequireMerged: true}
	v.workspaceEditor = &workspaceEditor{
		Workspace: ws,
		Worktree:  &workspaceWorktreeState{Loaded: true, Status: protocol.WorktreeStatusResult{}},
	}
	ui := n.NewTester(func() {
		th := applyAppearance(m.Preferences)
		n.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(24)).Children(func() {
			v.workspaceWorktreeTab(th, v.workspaceEditor)
		})
	}, 700, 320)
	ui.SetScale(2)
	v.Sync()
	ui.Advance(time.Second)

	b30, ok := ui.Find("30 天")
	if !ok {
		t.Fatal("missing 30 天 segment button")
	}
	_, _, hasInk := testInkHorizontalMargins(ui.Image(), b30, 2)
	if !hasInk {
		t.Fatalf("active 30 天 segment label occluded by thumb pill (rect=%+v)", b30)
	}
}

func TestWorkerWaitingButtonsKeepGap(t *testing.T) {
	m := deviceUIModel()
	m.ApplyDeviceUpdate("local", func(dm *app.Model) {
		dm.WorkerService = &app.WorkerService{
			Build:       &domain.WorkerBuild{BuildID: "old", SafeUpdate: true, Lifecycle: 1},
			Available:   &domain.WorkerBuild{BuildID: "new", Lifecycle: 1},
			Phase:       app.WorkerWaiting,
			OperationID: "op-1",
		}
	})
	v := New(m, nil, "")
	v.devices = true
	v.deviceSelected = "local"
	v.deviceTab = "settings"
	ui := n.NewTester(v.View, 1100, 760)
	v.Sync()
	ui.Advance(time.Second)

	b1, ok1 := ui.Find("取消执行服务更新")
	b2, ok2 := ui.Find("立即更新执行服务")
	if !ok1 || !ok2 {
		t.Fatalf("missing buttons cancel=%v now=%v", ok1, ok2)
	}
	if gap := b2.X - (b1.X + b1.W); gap < 6 {
		t.Fatalf("worker waiting buttons touch each other: gap=%.2f (cancel=%+v now=%+v)", gap, b1, b2)
	}
}

func TestArchiveSearchClearButtonFitsInsideInputBorder(t *testing.T) {
	m := layoutModel()
	v := New(m, nil, "")
	v.openArchive()
	v.archive.query = "test"
	ui := n.NewTester(v.View, 1100, 760)
	v.Sync()
	ui.Advance(time.Second)

	clearBtn, ok := ui.Find("清除归档搜索")
	if !ok {
		t.Fatal("missing 清除归档搜索")
	}
	if clearBtn.H > 24 {
		t.Fatalf("archive clear button overflows 26px inner search field height: %+v", clearBtn)
	}
}

func TestGitComposerTopAndBottomTextIncludingIconsMatch(t *testing.T) {
	m := layoutModel()
	m.Readiness = domain.Readiness{
		State:       domain.RuntimeReady,
		Permissions: []string{"default", "read-only"},
		Models:      []domain.Model{{ID: "gpt-5.4", Default: true, Efforts: []string{"high"}}},
	}
	m.Snapshot.Sessions[0].Config = domain.RunConfig{Model: "gpt-5.4", Effort: "high", Permission: "default"}
	m.Snapshot.Sessions[0].GitBranch = "main"
	m.Snapshot.Sessions[0].GitHead = "eacc2482"
	m.Snapshot.Sessions[0].Context.Repository = "/Users/dev/shioji"
	m.Configs[m.DraftKey()] = m.Snapshot.Sessions[0].Config
	v := New(m, nil, "")
	key, _ := v.gitQuery()
	m.GitStatuses[key] = domain.GitStatus{Applicable: true, Repository: "/Users/dev/shioji", Branch: "main", Head: "eacc2482", Branches: []string{"main"}}

	ui := n.NewTester(v.View, 1140, 720)
	ui.SetScale(2)
	v.Sync()
	ui.Advance(time.Second)

	frame, ok := ui.Find("消息编辑器")
	if !ok {
		t.Fatal("missing composer frame")
	}
	img := ui.Image()
	const scale = 2
	fx0, fy0 := int(frame.X*scale), int(frame.Y*scale)
	fy1 := int((frame.Y + frame.H) * scale)
	bg := img.RGBAAt(fx0+12, fy0+12)
	diff := func(a, b uint8) int {
		if a > b {
			return int(a - b)
		}
		return int(b - a)
	}
	topMinY := fy1
	for y := fy0 + 6; y < fy0+64; y++ {
		for x := fx0 + 24; x < fx0+320; x++ {
			c := img.RGBAAt(x, y)
			if diff(c.R, bg.R)+diff(c.G, bg.G)+diff(c.B, bg.B) > 35 && y < topMinY {
				topMinY = y
			}
		}
	}
	botMaxY := fy0
	for y := fy1 - 64; y < fy1-6; y++ {
		for x := fx0 + 80; x < fx0+320; x++ {
			c := img.RGBAAt(x, y)
			if diff(c.R, bg.R)+diff(c.G, bg.G)+diff(c.B, bg.B) > 35 && y > botMaxY {
				botMaxY = y
			}
		}
	}
	topDist := float64(topMinY-fy0) / scale
	botDist := float64(fy1-1-botMaxY) / scale
	if math.Abs(topDist-botDist) > 1.0 {
		t.Fatalf("Git composer top (icon+text) and bottom (icon+text) vertical margins diverge: top=%.1f bot=%.1f", topDist, botDist)
	}
}

func TestComposerTabBadgeAlignsWithFirstLine(t *testing.T) {
	m := layoutModel()
	m.PromptSuggestions = map[string]string{"s": "检查 Tab 徽章与首行文本居中对齐"}
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1140, 720)
	v.Sync()
	ui.Advance(time.Second)

	frame, ok1 := ui.Find("消息编辑器")
	input, ok2 := ui.Find("消息输入")
	tabBadge, ok3 := ui.Find("按 Tab 采纳建议")
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("missing composer nodes frame=%v input=%v tab=%v", ok1, ok2, ok3)
	}
	if math.Abs(float64((input.Y-frame.Y)-11)) > 0.5 {
		t.Fatalf("non-Git composer top inset shifted unexpectedly: inputRelY=%.2f", input.Y-frame.Y)
	}
	lineCenter := input.Y + 11
	badgeCenter := tabBadge.Y + tabBadge.H/2
	if math.Abs(float64(lineCenter-badgeCenter)) > 1.5 {
		t.Fatalf("prompt suggestion Tab badge misaligned with first line: lineCenter=%.2f badgeCenter=%.2f", lineCenter, badgeCenter)
	}
}

func TestHistoryEditorConfirmButtonHasSymmetricCornerInset(t *testing.T) {
	m := layoutModel()
	m.Readiness.Capabilities.Restart = true
	d := m.Details["s"]
	d.Turns = []domain.Turn{{ID: "t1", Order: 1, Status: domain.ExecutionCompleted}}
	d.Items = []domain.Item{{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "Edit me", Status: "sent", Final: true}}
	m.Details["s"] = d
	m.HistoryEdits["s"] = app.HistoryEdit{ItemID: "u1"}
	m.Drafts[m.HistoryDraftKey()] = "Edit me"

	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1140, 720)
	v.Sync()
	ui.Advance(time.Second)

	panel, ok1 := ui.Find("历史消息编辑器")
	confirmBtn, ok2 := ui.Find("保存并重新开始")
	if !ok1 || !ok2 {
		t.Fatalf("missing history editor nodes panel=%v confirm=%v", ok1, ok2)
	}
	botDist := (panel.Y + panel.H) - (confirmBtn.Y + confirmBtn.H)
	rightDist := (panel.X + panel.W) - (confirmBtn.X + confirmBtn.W)
	if math.Abs(float64(botDist-rightDist)) > 0.5 {
		t.Fatalf("history editor confirm button corner inset asymmetric: bot=%.2f right=%.2f", botDist, rightDist)
	}
}
