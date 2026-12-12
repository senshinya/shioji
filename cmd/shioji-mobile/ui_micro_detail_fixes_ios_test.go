package main

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestSessionListRowMarginsAreSymmetric(t *testing.T) {
	root, _ := newSessionListTestApp(t, 4)
	root.model.SessionID = "s-1"
	tester := ui.NewTester(func() {
		root.homeView()
	}, 390, 500)
	tester.Advance(time.Second)

	row, ok := tester.Find("会话 1")
	if !ok {
		t.Fatal("missing 会话 1 row")
	}
	left := row.X
	right := 390 - (row.X + row.W)
	if math.Abs(float64(left-right)) > 1.5 {
		t.Fatalf("session list row has asymmetric horizontal margins: left=%.2f right=%.2f row=%+v", left, right, row)
	}
}

func TestPadSettingsSearchRoutesWithinSheet(t *testing.T) {
	root, _ := newSessionListTestApp(t, 2)
	root.padSettingsSection = padSettingsAppearance
	root.padSettingsQuery = "通知"

	var selected mobileSetting
	tester := ui.NewTester(func() {
		root.settingsResults([]string{"通知"}, "0.17.0", func(s mobileSetting) {
			selected = s
			root.padSettingsQuery = ""
			if s.group == settingsNotices {
				root.padSettingsSection = padSettingsNotifications
			}
		})
	}, 600, 500)
	tester.Advance(time.Second)

	if err := tester.Click("通知"); err != nil {
		t.Fatal(err)
	}
	tester.Advance(100 * time.Millisecond)
	if selected.group != settingsNotices || root.padSettingsSection != padSettingsNotifications || root.padSettingsQuery != "" {
		t.Fatalf("iPad settings search did not switch section inside sheet: selected=%+v section=%q query=%q",
			selected, root.padSettingsSection, root.padSettingsQuery)
	}
}

func TestDiffHeaderPathButtonLeftAligned(t *testing.T) {
	detail := makeFilledAuditDetail("s-1", 1, false)
	a, _ := newAuditMobileApp("s-1", detail)
	added, removed := 14, 6
	r := &reviewState{
		path:     "internal/ui/device_details.go",
		versions: domain.FileVersions{Old: "old\n", New: "new\n"},
		diff:     &editor.DiffState{Old: editor.NewBuffer("old\n"), New: editor.NewBuffer("new\n"), Layout: editor.DiffUnified},
		files:    []domain.ChangedFile{{Path: "internal/ui/device_details.go", Added: &added, Removed: &removed}},
	}
	tester := ui.NewTester(func() {
		// TODO(mygo 1.0): .Background(palette().canvas) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(palette().canvas)).Children(func() {
			a.reviewDiff(r)
		})
	}, 390, 220)
	tester.Advance(time.Second)

	copyPath, ok1 := tester.Find("复制路径 internal/ui/device_details.go")
	folderText, ok2 := tester.Find("internal/ui")
	if !ok1 || !ok2 {
		t.Fatalf("missing diff path nodes copyPath=%v folderText=%v", ok1, ok2)
	}
	if folderText.X-copyPath.X > 4 {
		t.Fatalf("diff path button text is centered instead of left-aligned: copyPath=%+v folderText=%+v", copyPath, folderText)
	}
	if copyPath.H < 44 {
		t.Fatalf("diff path button height below 44pt touch target: %+v", copyPath)
	}
}

func TestApprovalPanelSuggestionsHaveSurfaceContrast(t *testing.T) {
	detail := makeFilledAuditDetail("s-1", 1, true)
	req := domain.PendingRequest{
		ID:             "req-1",
		SessionID:      "s-1",
		Kind:           "approval",
		Title:          "运行命令",
		Text:           "cat /etc/hosts",
		State:          domain.RequestPending,
		DecisionReason: "访问受限路径",
		BlockedPath:    "/etc/hosts",
		Suggestions: []domain.PermissionSuggestion{
			{ID: "s1", Label: "允许读取 /etc"},
		},
		Choices: []domain.RequestChoice{
			{ID: "decline", Label: "拒绝"},
			{ID: "accept", Label: "允许本轮"},
		},
	}
	a, _ := newAuditMobileApp("s-1", detail)
	a.model.Snapshot.PendingRequests = []domain.PendingRequest{req}
	pager := &mobileRequestPager{direction: 1}
	win := &mygo.Window{}
	tester := ui.NewTester(func() {
		// TODO(mygo 1.0): .Background(palette().canvas) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(16), style.Background(palette().canvas)).Children(func() {
			a.renderRequestPanel(win, "s-1", "", false, []domain.PendingRequest{req}, 0, -1, pager)
		})
	}, 375, 420)
	tester.SetScale(2)
	tester.Advance(time.Second)

	sug, ok := tester.Find("允许读取 /etc")
	if !ok {
		t.Fatal("missing approval suggestion button")
	}
	img := tester.Image()
	inPx := img.RGBAAt(int((sug.X+3)*2), int((sug.Y+3)*2))
	outPx := img.RGBAAt(int((sug.X-4)*2), int((sug.Y+3)*2))
	if inPx == outPx {
		t.Fatalf("approval suggestion button has 0 contrast against mobilePanel: %v == %v", inPx, outPx)
	}
}

func TestTwoToneToolTitleScalesWithDynamicType(t *testing.T) {
	detail := makeFilledAuditDetail("s-1", 1, false)
	item := domain.Item{
		ID:           "read-1",
		TurnID:       "turn-1",
		Kind:         "tool",
		Presentation: "file",
		Name:         "Read",
		Status:       "failed",
		Final:        true,
		Order:        10,
	}
	info := &conversationui.ToolTitleInfo{Verb: "读取", Target: "device_details.go", CodeTarget: true}
	detail.Items = append(detail.Items, item)
	a, _ := newAuditMobileApp("s-1", detail)
	open := false

	measureOutcomeX := func(scale float32) float32 {
		tester := ui.NewTester(func() {
			// TODO(mygo 1.0): .Background(palette().canvas) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(16), style.Background(palette().canvas)).Children(func() {
				a.toolItemWithTitle(nil, detail.Session, item, info, &open, nil, false, nil)
			})
		}, 390, 100)
		tester.SetPreferences(ui.Preferences{TextScale: scale})
		tester.Advance(time.Second)
		r, ok := tester.Find("调用失败")
		if !ok {
			t.Fatalf("missing 调用失败 at scale %.2f", scale)
		}
		return r.X
	}

	x100 := measureOutcomeX(1.0)
	x135 := measureOutcomeX(1.35)
	if x135 <= x100+20 {
		t.Fatalf("two-tone RichText tool title did not scale with Dynamic Type: outcomeX@1.0=%.2f outcomeX@1.35=%.2f", x100, x135)
	}
}

func TestMobileWorktreeDaysSegmentShowsActiveLabelAndFullHeight(t *testing.T) {
	detail := makeFilledAuditDetail("s-1", 1, false)
	a, _ := newAuditMobileApp("s-1", detail)
	ws := domain.Workspace{
		ID:       "ws-1",
		Name:     "Shioji",
		Worktree: &domain.WorktreePolicy{AutoCleanup: true, IdleDays: 30, RequireMerged: true},
	}
	st := &mobileWorktreeState{load: mobileWorktreeLoadTracker{phase: worktreeLoadReady}, status: protocol.WorktreeStatusResult{}}
	tester := ui.NewTester(func() {
		// TODO(mygo 1.0): .Background(palette().canvas) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(16), style.Background(palette().canvas)).Children(func() {
			a.mobileWorkspaceWorktreeTab(nil, &ws, st, false)
		})
	}, 390, 520)
	tester.SetScale(2)
	tester.SetPreferences(ui.Preferences{TextScale: 1.35})
	tester.Advance(time.Second)

	b30, ok := tester.Find("30 天")
	if !ok {
		t.Fatal("missing 30 天 button")
	}
	if b30.H < 36 {
		t.Fatalf("worktree days segment button clipped vertically: %+v", b30)
	}
	img := tester.Image()
	if !hasInk(img, int((b30.X+4)*2), int((b30.Y+4)*2), int((b30.X+b30.W-4)*2), int((b30.Y+b30.H-4)*2)) {
		t.Fatalf("active 30 天 label occluded by thumb pill (rect=%+v)", b30)
	}
}
