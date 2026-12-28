package ui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func sidebarInkBounds(t *testing.T, frame *image.RGBA, box n.Rect, scale float32, background color.RGBA) image.Rectangle {
	t.Helper()
	left, top, right, bottom := frame.Bounds().Max.X, frame.Bounds().Max.Y, -1, -1
	for y := int(box.Y * scale); y < int((box.Y+box.H)*scale); y++ {
		for x := int(box.X * scale); x < int((box.X+box.W)*scale); x++ {
			pixel := frame.RGBAAt(x, y)
			if max(absChannel(pixel.R, background.R), absChannel(pixel.G, background.G), absChannel(pixel.B, background.B)) > 30 {
				left, top, right, bottom = min(left, x), min(top, y), max(right, x), max(bottom, y)
			}
		}
	}
	if right < left {
		t.Fatalf("missing sidebar ink in %+v", box)
	}
	return image.Rect(left, top, right+1, bottom+1)
}

func TestSidebarNavigationColumnsShareVisibleAxes(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%t", dark), func(t *testing.T) {
			now := time.Now()
			m, v := buildReferenceAuditFixture(now)
			if dark {
				m.Preferences.Appearance = "dark"
			} else {
				m.Preferences.Appearance = "light"
			}
			ui := n.NewTester(v.View, 1280, 800)
			ui.SetDark(dark)
			ui.SetScale(2)
			ui.Advance(400 * time.Millisecond)

			// Titlebar buttons sit at mainWindowTopInset (8 DIP, centerY=22), aligned with
			// macOS traffic lights ({X:16, Y:16}), the conversation toolbar, and the right inspector header.
			for _, label := range []string{"收起侧栏", "后退", "前进", "搜索", "新建会话"} {
				r, ok := ui.Find(label)
				if !ok || math.Abs(float64(r.Y-mainWindowTopInset)) > .5 {
					t.Fatalf("titlebar button %s misaligned: %+v (want Y=%d)", label, r, mainWindowTopInset)
				}
			}

			// Every flat session row across 待我处理 / 进行中 / 今天 / 昨天 shares one left axis,
			// and "展开其余 1 项" aligns to the session title column.
			var firstX float32
			for i, title := range []string{"审批权限回调核对", "Codex app-server 升级", "图片超出宽度修复", "历史修改散沙退场优化"} {
				r, ok := ui.Find(title)
				if !ok {
					t.Fatalf("missing flat row %s", title)
				}
				if i == 0 {
					firstX = r.X
				} else if math.Abs(float64(r.X-firstX)) > .5 {
					t.Fatalf("row %s X=%.1f differs from %.1f", title, r.X, firstX)
				}
			}
			more, ok := ui.Find("展开其余 2 项")
			if !ok {
				t.Fatal("missing 展开其余 2 项 button")
			}
			// Inner button padding is 6 DIP; its text left edge aligns with row titles (leftInset 6 + 16 + 7 = 29).
			if math.Abs(float64((more.X+6)-(firstX+29))) > 1.5 {
				t.Fatalf("展开其余 2 项 text left=%.1f not aligned with title axis=%.1f", more.X+6, firstX+29)
			}
		})
	}
}

func TestSidebarFirstGroupSpacing(t *testing.T) {
	for _, pinned := range []bool{false, true} {
		m := navigationFixture()
		label, gap := "筛选范围：全部设备", float32(4)
		if pinned {
			label, gap = "置顶", 8
			m.Navigation.Pinned = []app.SessionLocation{{DeviceID: "A", WorkspaceID: "w", SessionID: "s"}}
		}
		v := New(m, nil, "")
		ui := n.NewTester(macViewWithTrafficLights(v), 1280, 800)
		ui.SetScale(2)
		ui.Advance(time.Second)
		saveNativeSkillImage(t, ui, fmt.Sprintf("sidebar-first-pinned-%t.png", pinned))
		button, foundButton := ui.Find("新建会话")
		first, foundFirst := ui.Find(label)
		if !foundButton || !foundFirst || first.Y != button.Y+button.H+gap {
			t.Errorf("%s should start %g DIP below the toolbar, got button=%v first=%v", label, gap, button, first)
		}
		ui.Close()
	}
}

func TestSessionNavigationInkAlignment(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%t", dark), func(t *testing.T) {
			m := navigationFixture()
			m.Snapshot.Sessions[0].HarnessID = "claude"
			m.Snapshot.Sessions[0].Status = domain.ExecutionRunning
			v := New(m, nil, "")
			ui := n.NewTester(v.View, 1280, 800)
			ui.SetDark(dark)
			ui.SetScale(2)
			v.Sync()
			ui.Advance(400 * time.Millisecond)

			slot, ok := ui.Find("会话运行状态：s")
			row, ok2 := ui.Find("Layout")
			if !ok || !ok2 {
				t.Fatalf("missing slot (%v) or row (%v)", ok, ok2)
			}
			slotCenter := slot.Y + slot.H/2
			rowCenter := row.Y + row.H/2
			if math.Abs(float64(slotCenter-rowCenter)) > 2.5 {
				t.Fatalf("harness icon center %.1f offset from row center %.1f", slotCenter, rowCenter)
			}
			_ = app.SessionLocation{}
		})
	}
}

func TestNavigationDisclosureInkStaysCenteredWhenFolded(t *testing.T) {
	const scale = 2
	for _, dark := range []bool{false, true} {
		m := layoutModel()
		if dark {
			m.Preferences.Appearance = "dark"
		} else {
			m.Preferences.Appearance = "light"
		}
		v := New(m, nil, "")
		w := m.Snapshot.Workspaces[0]
		w.Name = "Shioji 工作区"
		var open [3]image.Rectangle
		for _, folded := range []bool{false, true} {
			v.collapsedWorkspaces[w.ID] = folded
			v.collapsedGroups["project"] = folded
			v.collapsedGroups[navigationGroupToday] = folded
			ui := n.NewTester(func() {
				theme := applyAppearance(m.Preferences)
				n.Column().Style(s.Width(254), s.Height(100), s.Padding(6, 8), s.Background(s.Palette.Background)).Children(func() {
					v.navigationRow(theme, navigationRow{kind: navigationLiveHeading, title: "今天", groupKey: navigationGroupToday, presence: 1})
					v.navigationRow(theme, navigationRow{kind: navigationGroup, title: "Development", groupKey: "project", presence: 1})
					v.navigationRow(theme, navigationRow{kind: navigationWorkspace, workspace: w, presence: 1})
				})
			}, 254, 100)
			ui.SetDark(dark)
			ui.SetScale(scale)
			ui.Advance(time.Second)
			frame := ui.Image()
			for i, label := range []string{"分区：今天", "分组：Development", w.Name} {
				row, ok := ui.Find(label)
				if !ok {
					t.Fatal("missing row", label)
				}
				// The date follows its caption. Group and workspace arrows lead the title.
				slot := n.Rect{X: row.X + 2, Y: row.Y, W: sidebarIconColumnWidth, H: row.H}
				if i == 0 {
					slot.X, slot.W = row.X+row.W-12, 12
				}
				ink := sidebarInkBounds(t, frame, slot, scale, frame.RGBAAt(0, 0))
				if !folded {
					open[i] = ink
					continue
				}
				prev := open[i]
				dx := float64(ink.Min.X+ink.Max.X-prev.Min.X-prev.Max.X) / (2 * scale)
				dy := float64(ink.Min.Y+ink.Max.Y-prev.Min.Y-prev.Max.Y) / (2 * scale)
				if prev.Dx() <= prev.Dy() || ink.Dx() >= ink.Dy() || math.Abs(dx) > .25 || math.Abs(dy) > .25 {
					t.Errorf("%s dark=%t: open %v folded %v, shift (%g, %g) DIP", label, dark, prev, ink, dx, dy)
				}
			}
			ui.Close()
		}
	}
}
