package ui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"
	"time"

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
