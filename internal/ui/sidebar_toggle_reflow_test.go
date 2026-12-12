package ui

import (
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func sidebarToggleReflowModel() *app.Model {
	m := layoutModel()
	sid := m.SessionID
	m.InspectorWidth = 300
	m.Preferences.ReplySize = 14
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	longReply := strings.Repeat("这段较长的历史回复包含多个自然段与较长语句，用来验证侧栏展开和收起过程中正文宽度连续变化时，首屏上沿被部分滚出视口的已完成回复不会出现单帧裁切、空白断层或高度卡死。\n\n", 14) +
		"- `TestMobileToolGroupRespectsCollapsePreferenceAndStreamsWhenExpanded`、`TestMobileToolCall`、`TestMobileToolResult`、`TestMobileDisclosure`。\n- `go test ./internal/conversationui/... ./internal/ui/...` 全部通过。"

	items := []domain.Item{
		{ID: "u1", TurnID: "t1", Kind: "user", Status: "sent", Final: true, SentAt: &now, Order: 1, Text: "第一轮需求说明，用来满足对话大纲至少四条已发送消息的显示条件。"},
		{ID: "a1", TurnID: "t1", Kind: "assistant", Final: true, Order: 2, Text: "第一轮回复摘要。"},
		{ID: "u2", TurnID: "t2", Kind: "user", Status: "sent", Final: true, SentAt: &now, Order: 3, Text: "第二轮补充上下文与排查约束。"},
		{ID: "a2", TurnID: "t2", Kind: "assistant", Final: true, Order: 4, Text: "第二轮排查结论。"},
		{ID: "u3", TurnID: "t3", Kind: "user", Status: "sent", Final: true, SentAt: &now, Order: 5, Text: "第三轮请输出完整对齐方案并核对所有测试用例。"},
		{ID: "a3", TurnID: "t3", Kind: "assistant", Final: true, Order: 6, Text: longReply},
		{ID: "u4", TurnID: "t4", Kind: "user", Status: "sent", Final: true, SentAt: &now, Order: 7, Text: "commit and push 到双端"},
		{ID: "a4", TurnID: "t4", Kind: "assistant", Final: true, Order: 8, Text: "已完成提交并推送到双端：\n\n- Commit: `5dea9a5` — 对齐工具组间距、标题文案与首行图标对齐\n- Push: `origin/main` 与 `upstream/main` 已同步"},
	}
	turns := []domain.Turn{
		{ID: "t1", Status: "completed"},
		{ID: "t2", Status: "completed"},
		{ID: "t3", Status: "completed"},
		{ID: "t4", Status: "completed"},
	}
	d := m.Details[sid]
	d.Items = items
	d.Turns = turns
	m.Details[sid] = d
	return m
}

func countNonBackgroundPixels(img *image.RGBA, x0, y0, x1, y1 int, dark bool) int {
	b := img.Bounds()
	x0, y0 = max(x0, b.Min.X), max(y0, b.Min.Y)
	x1, y1 = min(x1, b.Max.X), min(y1, b.Max.Y)
	bg := img.RGBAAt(b.Min.X+260, b.Min.Y+52)
	diff := func(a, c uint8) int {
		if a > c {
			return int(a - c)
		}
		return int(c - a)
	}
	threshold := 14
	if dark {
		threshold = 12
	}
	count := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			off := img.PixOffset(x, y)
			r, g, bl := img.Pix[off], img.Pix[off+1], img.Pix[off+2]
			if diff(r, bg.R) > threshold || diff(g, bg.G) > threshold || diff(bl, bg.B) > threshold {
				count++
			}
		}
	}
	return count
}

func TestSidebarToggleTranscriptReflowHasNoBlankVoidOrBubbleClipping(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, reduced := range []bool{false, true} {
			name := fmt.Sprintf("dark=%v/reduced=%v", dark, reduced)
			t.Run(name, func(t *testing.T) {
				m := sidebarToggleReflowModel()
				v := New(m, nil, "")
				ui := n.NewTester(v.View, 1280, 800)
				ui.SetDark(dark)
				ui.SetPreferences(n.Preferences{ReduceMotion: reduced})
				ui.Advance(500 * time.Millisecond)
				ui.Frame()

				beforeA3, ok := v.historyRowBounds["a3"]
				if !ok || beforeA3.H <= 0 {
					t.Fatalf("missing initial a3 bounds: %+v", v.historyRowBounds)
				}
				if beforeA3.Y >= 0 || beforeA3.Y+beforeA3.H <= 80 {
					t.Fatalf("fixture should place a3 partially above the viewport: %+v", beforeA3)
				}

				checkBubbleAligned := func(phase string, step int) {
					t.Helper()
					u4Row, okRow := v.historyRowBounds["u4"]
					textRect, okText := ui.Find("commit and push 到双端")
					if !okRow || !okText || u4Row.W <= 0 || textRect.W <= 0 {
						t.Fatalf("%s step %d: missing visible u4 row or bubble text (row=%+v ok=%v text=%+v ok=%v)",
							phase, step, u4Row, okRow, textRect, okText)
					}
					rowRight := u4Row.X + u4Row.W
					// The user bubble is right-aligned in u4Row with 16px horizontal padding;
					// if bubble.Transition(Position+Size) fought conversation-pane's transition,
					// textRect would either overflow rowRight (clipped on open) or detach >20px left (on close).
					expectedTextRight := rowRight - userMessagePaddingX
					if math.Abs(float64((textRect.X+textRect.W)-expectedTextRight)) > 4 {
						t.Fatalf("%s step %d: user bubble text misaligned/clipped relative to row: textRight=%.1f want=%.1f (text=%+v row=%+v)",
							phase, step, textRect.X+textRect.W, expectedTextRight, textRect, u4Row)
					}
				}

				topBandY0 := int(max(56, beforeA3.Y+beforeA3.H-90))
				topBandY1 := int(beforeA3.Y + beforeA3.H - 4)
				beforeInk := countNonBackgroundPixels(ui.Image(), 250, topBandY0, 960, topBandY1, dark)
				if beforeInk < 200 {
					t.Fatalf("expected visible ink in top reply band before open, got %d", beforeInk)
				}

				if err := ui.Click("更改"); err != nil {
					t.Fatalf("open sidebar: %v", err)
				}
				for f := 1; f <= 18; f++ {
					ui.Advance(time.Second / 60)
					checkBubbleAligned("open", f)
					ink := countNonBackgroundPixels(ui.Image(), 250, topBandY0, 860, topBandY1, dark)
					if ink < beforeInk/3 {
						t.Fatalf("open frame %d: top reply band flickered/clipped (ink=%d before=%d)", f, ink, beforeInk)
					}
				}
				ui.Advance(300 * time.Millisecond)
				ui.Frame()

				if err := ui.Click("关闭更改侧栏"); err != nil {
					t.Fatalf("close sidebar: %v", err)
				}
				for f := 1; f <= 18; f++ {
					ui.Advance(time.Second / 60)
					checkBubbleAligned("close", f)
					ink := countNonBackgroundPixels(ui.Image(), 250, topBandY0, 960, topBandY1, dark)
					if ink < beforeInk/3 {
						t.Fatalf("close frame %d: top reply band vanished into blank void (ink=%d before=%d)", f, ink, beforeInk)
					}
				}
				ui.Advance(300 * time.Millisecond)
				ui.Frame()

				afterA3 := v.historyRowBounds["a3"]
				if math.Abs(float64(afterA3.H-beforeA3.H)) > 1 {
					t.Fatalf("a3 height stuck stale after sidebar round-trip: before=%.1f after=%.1f", beforeA3.H, afterA3.H)
				}
			})
		}
	}
}

func TestSidebarToggleKeepsLatestPillStableAcrossOutlineThreshold(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%v", dark), func(t *testing.T) {
			m := sidebarToggleReflowModel()
			m.InspectorWidth = 340
			v := New(m, nil, "")
			ui := n.NewTester(v.View, 1280, 800)
			ui.SetDark(dark)
			v.Sync()
			ui.Advance(500 * time.Millisecond)

			for i := 0; i < 6; i++ {
				ui.Scroll(n.Point{X: 640, Y: 400}, 0, -240)
				ui.Frame()
			}
			ui.Advance(250 * time.Millisecond)

			if _, ok := ui.Find("对话导航"); !ok {
				t.Fatal("expected outline rail visible before narrowing below 880px")
			}
			initialBtn, ok := ui.Find("回到最新")
			if !ok {
				t.Fatal("expected return-to-latest pill visible when scrolled up")
			}

			if err := ui.Click("更改"); err != nil {
				t.Fatalf("open sidebar: %v", err)
			}
			for f := 1; f <= 16; f++ {
				ui.Advance(time.Second / 60)
				btn, ok := ui.Find("回到最新")
				if !ok {
					t.Fatalf("open frame %d: return-to-latest pill disappeared", f)
				}
				if math.Abs(float64(btn.Y-initialBtn.Y)) > 0.5 {
					t.Fatalf("open frame %d: return-to-latest pill remounted/jumped vertically (Y=%.2f initial=%.2f)", f, btn.Y, initialBtn.Y)
				}
			}
			ui.Advance(300 * time.Millisecond)
			if _, ok := ui.Find("对话导航"); ok {
				t.Fatal("expected outline rail hidden once conversation pane narrowed below 880px")
			}

			if err := ui.Click("关闭更改侧栏"); err != nil {
				t.Fatalf("close sidebar: %v", err)
			}
			for f := 1; f <= 16; f++ {
				ui.Advance(time.Second / 60)
				btn, ok := ui.Find("回到最新")
				if !ok {
					t.Fatalf("close frame %d: return-to-latest pill disappeared", f)
				}
				if math.Abs(float64(btn.Y-initialBtn.Y)) > 0.5 {
					t.Fatalf("close frame %d: return-to-latest pill remounted/jumped vertically (Y=%.2f initial=%.2f)", f, btn.Y, initialBtn.Y)
				}
			}
		})
	}
}

func TestSidebarCollapseExpandKeepsToggleAndHistoryButtonsStationary(t *testing.T) {
	const frameStep = time.Second/60 + time.Microsecond
	for _, sidebarW := range []float32{0, sidebarMinWidth} {
		for _, dark := range []bool{false, true} {
			for _, reduced := range []bool{false, true} {
				name := fmt.Sprintf("w=%.0f/dark=%v/reduced=%v", sidebarW, dark, reduced)
				t.Run(name, func(t *testing.T) {
					m := sidebarToggleReflowModel()
					m.SidebarWidth = sidebarW
					v := New(m, nil, "")
					ui := n.NewTester(v.View, 1280, 800)
					ui.SetDark(dark)
					ui.SetScale(2)
					ui.SetPreferences(n.Preferences{ReduceMotion: reduced})
					v.Sync()
					ui.Advance(500 * time.Millisecond)
					ui.Frame()

					mustFind := func(label string) n.Rect {
						t.Helper()
						r, ok := ui.Find(label)
						if !ok {
							t.Fatalf("missing %q", label)
						}
						return r
					}
					countLabel := func(label string) int {
						n := 0
						for _, txt := range ui.Texts() {
							if txt == label {
								n++
							}
						}
						return n
					}

					initialToggle := mustFind("收起侧栏")
					initialBack := mustFind("后退")
					initialForward := mustFind("前进")

					checkStationary := func(phase string, frame int, collapsed bool) {
						t.Helper()
						toggleLabel := "收起侧栏"
						otherLabel := "展开侧栏"
						if collapsed {
							toggleLabel, otherLabel = "展开侧栏", "收起侧栏"
						}
						if got := countLabel(toggleLabel); got != 1 {
							t.Fatalf("%s frame %d: expected 1 %q button, got %d", phase, frame, toggleLabel, got)
						}
						if got := countLabel(otherLabel); got != 0 {
							t.Fatalf("%s frame %d: unexpected %q button count=%d", phase, frame, otherLabel, got)
						}
						if got := countLabel("后退"); got != 1 {
							t.Fatalf("%s frame %d: expected 1 后退 button, got %d", phase, frame, got)
						}
						if got := countLabel("前进"); got != 1 {
							t.Fatalf("%s frame %d: expected 1 前进 button, got %d", phase, frame, got)
						}
						toggle := mustFind(toggleLabel)
						back := mustFind("后退")
						forward := mustFind("前进")
						if toggle != initialToggle {
							t.Fatalf("%s frame %d: toggle button moved/resized: initial=%+v now=%+v", phase, frame, initialToggle, toggle)
						}
						if back != initialBack {
							t.Fatalf("%s frame %d: back button moved/resized: initial=%+v now=%+v", phase, frame, initialBack, back)
						}
						if forward != initialForward {
							t.Fatalf("%s frame %d: forward button moved/resized: initial=%+v now=%+v", phase, frame, initialForward, forward)
						}
						if heading, ok := ui.Find("会话名称"); ok {
							if heading.X < forward.X+forward.W+11.5 {
								t.Fatalf("%s frame %d: conversation heading collided with fixed forward button: forward=%+v heading=%+v", phase, frame, forward, heading)
							}
						}
						if search, ok := ui.Find("搜索"); ok && search.W > 0 {
							if search.X < forward.X+forward.W {
								t.Fatalf("%s frame %d: sidebar search button slid into fixed forward button: forward=%+v search=%+v", phase, frame, forward, search)
							}
						}
					}

					if err := ui.Click("收起侧栏"); err != nil {
						t.Fatal(err)
					}
					for frame := 0; frame <= 24; frame++ {
						if frame > 0 {
							ui.Advance(frameStep)
						}
						checkStationary("collapse", frame, true)
					}

					if err := ui.Click("展开侧栏"); err != nil {
						t.Fatal(err)
					}
					for frame := 0; frame <= 24; frame++ {
						if frame > 0 {
							ui.Advance(frameStep)
						}
						checkStationary("expand", frame, false)
					}
				})
			}
		}
	}
}

func TestSidebarToggleNativeRecording(t *testing.T) {
	dir := os.Getenv("SHIOJI_SIDEBAR_RECORDING")
	if dir == "" {
		t.Skip("opt-in native sidebar toggle recording")
	}
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		out := filepath.Join(dir, mode)
		if err := os.MkdirAll(out, 0o755); err != nil {
			t.Fatal(err)
		}
		m := sidebarToggleReflowModel()
		v := New(m, nil, "")
		ui := n.NewTester(v.View, 1280, 800)
		ui.SetDark(dark)
		ui.Advance(500 * time.Millisecond)
		ui.Frame()

		idx := 0
		capture := func() {
			f, err := os.Create(filepath.Join(out, fmt.Sprintf("frame_%03d.png", idx)))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, ui.Image()); err != nil {
				_ = f.Close()
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			idx++
		}

		// Hold initial state, open sidebar, hold, close sidebar, hold.
		for i := 0; i < 6; i++ {
			capture()
		}
		if err := ui.Click("更改"); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 20; i++ {
			ui.Advance(time.Second / 60)
			capture()
		}
		for i := 0; i < 6; i++ {
			capture()
		}
		if err := ui.Click("关闭更改侧栏"); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 20; i++ {
			ui.Advance(time.Second / 60)
			capture()
		}
		for i := 0; i < 6; i++ {
			capture()
		}
	}
}
