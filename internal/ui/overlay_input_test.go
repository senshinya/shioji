package ui

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/protocol"
)

func TestOverlaySurfacesBlockUnderlyingClicks(t *testing.T) {
	const width = 800
	full := func() float32 { return width }
	panel := func() float32 { return 360 }
	for _, tc := range []struct {
		label  string
		render func(*View, *n.Theme)
	}{
		{"会话内查找", func(v *View, th *n.Theme) {
			v.openConversationFind()
			v.conversationFindBar(th, full)
		}},
		{"检查器悬浮入口", func(v *View, th *n.Theme) {
			v.floatingInspectorRail(func() float32 { return 0 }, panel, full)
		}},
		{"更改侧栏", func(v *View, th *n.Theme) {
			v.Model.Inspectors[v.Model.SessionID] = true
			v.unifiedInspector(th, true, panel, panel, full, func() float32 { return 1 })
		}},
		{"选区操作", func(v *View, th *n.Theme) {
			v.quoteSelection = &quoteSelectionState{SessionID: v.Model.SessionID, Text: "正文", Anchor: n.Rect{X: 200, Y: 200, W: 40, H: 20}, Pinned: true}
			v.selectionQuoteOverlay(th)
		}},
		{"设备连接提示", func(v *View, th *n.Theme) {
			v.pathNotice = devicePathNotice{text: "已连接", at: n.Current().Now()}
			v.devicePathFeedback(th)
		}},
		{"会话状态面板", func(v *View, th *n.Theme) {
			v.renderConversationStatus(th, conversationStatus{id: "offline", title: "设备已离线", compact: true, icon: quickDeviceIcon}, 1, 0)
		}},
		{"临时旁聊", func(v *View, th *n.Theme) {
			v.sideChatFor(v.Model.SessionID).Open = true
			v.sideChatDocked(th)
		}},
		{"消息编辑器", func(v *View, th *n.Theme) { v.composer(th, false) }},
	} {
		t.Run(tc.label, func(t *testing.T) {
			v := New(layoutModel(), nil, "")
			visible := n.NewSignal(true)
			clicks := 0
			ui := n.NewTester(func() {
				n.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					n.Box().Style(s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill)).OnClick(func() { clicks++ })
					n.Show(visible.Get, func() { tc.render(v, n.Current().Theme()) })
				})
			}, width, 600)
			ui.Advance(time.Second)
			r, ok := ui.Find(tc.label)
			if !ok || r.H <= 0 || r.W <= 0 {
				t.Fatal("missing surface", r)
			}
			p := n.Point{X: r.X + r.W/2, Y: r.Y + 2}
			if tc.label == "更改侧栏" {
				// The draggable title bar already takes presses. Check the drawer body.
				p.Y = r.Y + r.H/2
			}
			ui.ClickAt(p)
			if clicks != 0 {
				t.Fatal("click reached the control behind the surface", r, p)
			}
			visible.Set(false)
			ui.Advance(time.Second)
			ui.ClickAt(p)
			if clicks != 1 {
				t.Fatal("underlying control still blocked after dismissal", r, p)
			}
		})
	}
}

func TestWorkspaceFilePreviewBlocksFileTreeClicks(t *testing.T) {
	v := New(layoutModel(), nil, "")
	state := v.changesFor(v.Model.SessionID)
	fb := state.filesBrowser()
	fb.Dirs[""] = []protocol.WorkspaceFileEntry{{Name: "a.go", Path: "a.go"}, {Name: "b.go", Path: "b.go"}}
	ui := n.NewTester(func() { v.workspaceFilesView(n.Current().Theme(), state, 360) }, 360, 520)
	b, ok := ui.Find("b.go")
	if !ok {
		t.Fatal("second file missing")
	}
	if err := ui.Click("a.go"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	point := n.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
	ui.ClickAt(point)
	if fb.SelectedPath != "a.go" {
		t.Fatal("preview click opened covered file", fb.SelectedPath)
	}
	if err := ui.Click("返回文件列表"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	ui.ClickAt(point)
	if fb.SelectedPath != "b.go" {
		t.Fatal("file tree still blocked after returning", fb.SelectedPath)
	}
}
