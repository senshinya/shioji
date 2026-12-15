package ui

import (
	"fmt"
	"image"
	"image/color"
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

type renderedGreenDot struct {
	yMin, yMax float32
	yCenter    float32
	xCenter    float32
	peakGreen  int
	pixelCount int
}

// detectRenderedGreenDots performs 2D connected-component detection of green
// indicator dots inside the given viewport box (never merging two horizontally
// separate dots at the same Y).
func detectRenderedGreenDots(img *image.RGBA, xMinDIP, xMaxDIP, yMinDIP, yMaxDIP, scale float32) []renderedGreenDot {
	b := img.Bounds()
	x0 := max(b.Min.X, int(xMinDIP*scale))
	x1 := min(b.Max.X, int(xMaxDIP*scale))
	y0 := max(b.Min.Y, int(yMinDIP*scale))
	y1 := min(b.Max.Y, int(yMaxDIP*scale))
	if x1 <= x0 || y1 <= y0 {
		return nil
	}
	w, h := x1-x0, y1-y0
	visited := make([]bool, w*h)
	isGreen := func(px, py int) (int, bool) {
		c := img.RGBAAt(px, py)
		maxRB := max(int(c.R), int(c.B))
		g := int(c.G) - maxRB
		return g, g >= 12
	}
	radius := max(2, int(math.Ceil(float64(2.5*scale))))
	type pt struct{ x, y int }
	var queue []pt
	var blobs []renderedGreenDot
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			idx := (py-y0)*w + (px - x0)
			if visited[idx] {
				continue
			}
			g, ok := isGreen(px, py)
			if !ok {
				continue
			}
			visited[idx] = true
			queue = append(queue[:0], pt{px, py})
			peak := g
			xSum, ySum, cnt := 0, 0, 0
			minY, maxY := py, py
			for head := 0; head < len(queue); head++ {
				cur := queue[head]
				cg, _ := isGreen(cur.x, cur.y)
				if cg > peak {
					peak = cg
				}
				xSum += cur.x
				ySum += cur.y
				cnt++
				if cur.y < minY {
					minY = cur.y
				}
				if cur.y > maxY {
					maxY = cur.y
				}
				for ny := max(y0, cur.y-radius); ny <= min(y1-1, cur.y+radius); ny++ {
					for nx := max(x0, cur.x-radius); nx <= min(x1-1, cur.x+radius); nx++ {
						nIdx := (ny-y0)*w + (nx - x0)
						if visited[nIdx] {
							continue
						}
						if _, nok := isGreen(nx, ny); nok {
							visited[nIdx] = true
							queue = append(queue, pt{nx, ny})
						}
					}
				}
			}
			blobs = append(blobs, renderedGreenDot{
				yMin:       float32(minY) / scale,
				yMax:       float32(maxY) / scale,
				yCenter:    float32(ySum) / float32(cnt) / scale,
				xCenter:    float32(xSum) / float32(cnt) / scale,
				peakGreen:  peak,
				pixelCount: cnt,
			})
		}
	}
	return blobs
}

func indicatorHandoffModel(collapseLatest bool) (*app.Model, time.Time) {
	started := time.Now().Add(-3 * time.Second)
	m := layoutModel()
	m.Preferences.CollapseLatestTools = collapseLatest
	d := m.Details["s"]
	d.Turns = []domain.Turn{{ID: "t", Status: domain.ExecutionRunning, StartedAt: &started}}
	d.Items = []domain.Item{
		{ID: "u1", TurnID: "t", Kind: "user", Text: "检查连接恢复逻辑", Status: "sent", Order: 1},
	}
	m.Details["s"] = d
	return m, started
}

func TestLiveIndicatorColorsFollowSystemAppearance(t *testing.T) {
	const scale = 2
	for _, kind := range []string{"footer", "folded", "expanded", "reasoning", "compaction"} {
		t.Run(kind, func(t *testing.T) {
			m, _ := indicatorHandoffModel(kind != "expanded")
			m.Preferences.Appearance = "system"
			if kind != "footer" {
				item := domain.Item{ID: "i1", TurnID: "t", Order: 2, ActivityOrder: 2, Kind: "activity", Presentation: kind, Status: "running"}
				if kind == "folded" || kind == "expanded" {
					item.Kind, item.Presentation, item.Name = "tool", "files", "读取 view.go"
				}
				d := m.Details["s"]
				d.Items = append(d.Items, item)
				m.Details["s"] = d
			}
			// Keep the row mounted across both changes. Disable shimmer and
			// breathing so we can sample fully opaque glyph and dot pixels.
			ui := n.NewTesterWith(New(m, nil, "").View, 820, 580, n.TesterOptions{ReduceMotion: true})
			ui.SetScale(scale)
			for _, dark := range []bool{true, false} {
				ui.SetDark(dark)
				ui.Advance(500 * time.Millisecond)
				clock, ok := ui.Find("运行时长")
				if !ok {
					t.Fatal("missing live clock")
				}
				img := ui.Image()
				dots := detectRenderedGreenDots(img, 220, clock.X, clock.Y, clock.Y+clock.H, scale)
				if len(dots) != 1 {
					t.Fatalf("expected one live dot, got %v", dots)
				}
				wantDot := color.RGBA{0x13, 0x8a, 0x43, 255}
				wantGray := uint8(0x66)
				if dark {
					wantDot = color.RGBA{0x32, 0xd7, 0x69, 255}
					wantGray = 0xab
				}
				if got := img.RGBAAt(int(dots[0].xCenter*scale), int(dots[0].yCenter*scale)); got != wantDot {
					t.Errorf("dark=%v dot %v, want %v", dark, got, wantDot)
				}
				ink := img.RGBAAt(int(clock.X*scale), int(clock.Y*scale))
				for y := int(clock.Y * scale); y < int((clock.Y+clock.H)*scale); y++ {
					for x := int(clock.X * scale); x < int((clock.X+clock.W)*scale); x++ {
						p := img.RGBAAt(x, y)
						if dark && p.R > ink.R || !dark && p.R < ink.R {
							ink = p
						}
					}
				}
				if ink != (color.RGBA{wantGray, wantGray, wantGray, 255}) {
					t.Errorf("dark=%v clock %v, want gray %d", dark, ink, wantGray)
				}
			}
		})
	}
}

func maybeSaveIndicatorFrame(dir, scenario, name string, img *image.RGBA) {
	if dir == "" {
		return
	}
	path := filepath.Join(dir, scenario, name)
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	f, err := os.Create(path)
	if err != nil {
		return
	}
	defer f.Close()
	_ = png.Encode(f, img)
}

// TestInPlaceIndicatorHandoffsKeepStationaryGreenDot verifies that same-slot
// live indicator handoffs from the running footer (to folded completed/running
// tool calls, empty live reasoning, or standalone live compaction) keep the
// green dot completely stationary with continuous brightness/phase and never
// show duplicate dots, blank frames, or vertical slide/clipping flicker.
func TestInPlaceIndicatorHandoffsKeepStationaryGreenDot(t *testing.T) {
	const scale = 2
	const frameStep = time.Second/60 + time.Microsecond
	captureDir := os.Getenv("SHIOJI_INDICATOR_HANDOFF_CAPTURE")

	scenarios := []struct {
		name           string
		setup          func(m *app.Model)
		trigger        func(m *app.Model)
		expectTextEnd  string
		checkTextCross bool
	}{
		{
			name: "running_to_folded_completed_tool",
			trigger: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "tool1", TurnID: "t", Kind: "tool", Presentation: "files",
					Name: "读取 internal/ui/view.go", Status: "completed", Final: true, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			expectTextEnd:  "1 次工具调用",
			checkTextCross: true,
		},
		{
			name: "running_to_folded_running_tool",
			trigger: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "tool1", TurnID: "t", Kind: "tool", Presentation: "files",
					Name: "读取 internal/ui/view.go", Status: "running", Final: false, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			expectTextEnd:  "1 次工具调用",
			checkTextCross: true,
		},
		{
			name: "running_to_folded_3_completed_tools",
			trigger: func(m *app.Model) {
				d := m.Details["s"]
				for i := 1; i <= 3; i++ {
					d.Items = append(d.Items, domain.Item{
						ID: fmt.Sprintf("tool%d", i), TurnID: "t", Kind: "tool", Presentation: "files",
						Name: fmt.Sprintf("读取 file%d.go", i), Status: "completed", Final: true, Order: int64(1 + i), ActivityOrder: int64(1 + i),
					})
				}
				m.Details["s"] = d
			},
			expectTextEnd:  "3 次工具调用",
			checkTextCross: true,
		},
		{
			name: "prose_running_to_folded_completed_tool",
			setup: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "a1", TurnID: "t", Kind: "assistant", Text: "先检查一下代码。", Status: "completed", Final: true, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			trigger: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "tool1", TurnID: "t", Kind: "tool", Presentation: "files",
					Name: "读取 internal/ui/view.go", Status: "completed", Final: true, Order: 3, ActivityOrder: 3,
				})
				m.Details["s"] = d
			},
			expectTextEnd:  "1 次工具调用",
			checkTextCross: true,
		},
		{
			name: "running_to_live_empty_reasoning",
			trigger: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "r1", TurnID: "t", Kind: "activity", Presentation: "reasoning",
					Name: "", Text: "", Status: "running", Final: false, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			expectTextEnd: "正在思考",
		},
		{
			name: "running_to_live_compaction",
			trigger: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "c1", TurnID: "t", Kind: "activity", Presentation: "compaction",
					Name: "正在压缩上下文", Status: "running", Final: false, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			expectTextEnd:  "正在压缩上下文",
			checkTextCross: true,
		},
		{
			name: "live_empty_reasoning_to_settled_empty_footer",
			setup: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "r1", TurnID: "t", Kind: "activity", Presentation: "reasoning",
					Name: "", Text: "", Status: "running", Final: false, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			trigger: func(m *app.Model) {
				d := m.Details["s"]
				d.Items[1].Final = true
				d.Items[1].Status = "completed"
				m.Details["s"] = d
			},
			expectTextEnd: "进行中",
		},
		{
			name: "live_empty_reasoning_to_folded_completed_tool",
			setup: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "r1", TurnID: "t", Kind: "activity", Presentation: "reasoning",
					Name: "", Text: "", Status: "running", Final: false, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			trigger: func(m *app.Model) {
				d := m.Details["s"]
				d.Items[1].Final = true
				d.Items[1].Status = "completed"
				d.Items = append(d.Items, domain.Item{
					ID: "tool1", TurnID: "t", Kind: "tool", Presentation: "files",
					Name: "读取 internal/ui/view.go", Status: "completed", Final: true, Order: 3, ActivityOrder: 3,
				})
				m.Details["s"] = d
			},
			expectTextEnd: "1 次工具调用",
		},
		{
			name: "live_compaction_to_folded_completed_tool",
			setup: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "c1", TurnID: "t", Kind: "activity", Presentation: "compaction",
					Name: "正在压缩上下文", Status: "running", Final: false, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			trigger: func(m *app.Model) {
				d := m.Details["s"]
				d.Items[1].Final = true
				d.Items[1].Status = "completed"
				d.Items[1].Name = "上下文已压缩"
				d.Items = append(d.Items, domain.Item{
					ID: "tool1", TurnID: "t", Kind: "tool", Presentation: "files",
					Name: "读取 internal/ui/view.go", Status: "completed", Final: true, Order: 3, ActivityOrder: 3,
				})
				m.Details["s"] = d
			},
			expectTextEnd: "1 次工具调用",
		},
		{
			name: "live_empty_reasoning_to_live_compaction",
			setup: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "r1", TurnID: "t", Kind: "activity", Presentation: "reasoning",
					Name: "", Text: "", Status: "running", Final: false, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			trigger: func(m *app.Model) {
				d := m.Details["s"]
				d.Items[1].Final = true
				d.Items[1].Status = "completed"
				d.Items = append(d.Items, domain.Item{
					ID: "c1", TurnID: "t", Kind: "activity", Presentation: "compaction",
					Name: "正在压缩上下文", Status: "running", Final: false, Order: 3, ActivityOrder: 3,
				})
				m.Details["s"] = d
			},
			expectTextEnd: "正在压缩上下文",
		},
	}

	for _, sc := range scenarios {
		for _, dark := range []bool{false, true} {
			for _, reduced := range []bool{false, true} {
				name := fmt.Sprintf("%s/dark=%v/reduced=%v", sc.name, dark, reduced)
				t.Run(name, func(t *testing.T) {
					m, _ := indicatorHandoffModel(true)
					v := New(m, nil, "")
					ui := n.NewTester(v.View, 1180, 740)
					ui.SetDark(dark)
					ui.SetScale(scale)
					ui.SetPreferences(n.Preferences{ReduceMotion: reduced})
					ui.Frame()
					ui.Advance(500 * time.Millisecond)

					if sc.setup != nil {
						sc.setup(m)
						v.Sync()
						ui.Frame()
						ui.Advance(600 * time.Millisecond)
					}

					beforeDots := detectRenderedGreenDots(ui.Image(), 280, 480, 60, 600, scale)
					if len(beforeDots) != 1 {
						t.Fatalf("expected 1 green dot before handoff, got %+v", beforeDots)
					}
					anchorDot := beforeDots[0]
					xMin, xMax := anchorDot.xCenter-12, anchorDot.xCenter+12
					saveKey := ""
					if captureDir != "" && !dark && !reduced {
						saveKey = sc.name
						maybeSaveIndicatorFrame(captureDir, saveKey, "frame_before.png", ui.Image())
					}

					sc.trigger(m)
					v.Sync()
					ui.Frame()

					prevGreen := anchorDot.peakGreen
					for frame := 0; frame <= 24; frame++ {
						if frame > 0 {
							ui.Advance(frameStep)
						}
						img := ui.Image()
						if saveKey != "" {
							maybeSaveIndicatorFrame(captureDir, saveKey, fmt.Sprintf("frame_%02d.png", frame), img)
						}
						dots := detectRenderedGreenDots(img, xMin, xMax, 60, 600, scale)
						if len(dots) != 1 {
							t.Fatalf("frame %d (+%dms): expected exactly 1 green dot, got %d (%+v)", frame, frame*16, len(dots), dots)
						}
						if math.Abs(float64(dots[0].yCenter-anchorDot.yCenter)) > 0.75 {
							t.Fatalf("frame %d (+%dms): green dot moved vertically: want y=%.2f got y=%.2f", frame, frame*16, anchorDot.yCenter, dots[0].yCenter)
						}
						if math.Abs(float64(dots[0].xCenter-anchorDot.xCenter)) > 0.75 {
							t.Fatalf("frame %d (+%dms): green dot moved horizontally: want x=%.2f got x=%.2f", frame, frame*16, anchorDot.xCenter, dots[0].xCenter)
						}
						// Breathing pulse varies gently (~1-3 green levels per 16ms); a sudden
						// drop of >15 indicates opacity fading or a pulse-phase reset flash.
						if prevGreen-dots[0].peakGreen > 15 {
							t.Fatalf("frame %d (+%dms): green dot flashed/dimmed abruptly: prev=%d now=%d", frame, frame*16, prevGreen, dots[0].peakGreen)
						}
						for _, txt := range ui.Texts() {
							if strings.Contains(txt, "…") || strings.Contains(txt, "...") {
								t.Fatalf("frame %d (+%dms): unexpected ellipsis truncation during handoff: %q", frame, frame*16, txt)
							}
						}
						prevGreen = dots[0].peakGreen
					}
					ui.Advance(500 * time.Millisecond)
					if !ui.HasText(sc.expectTextEnd) {
						t.Fatalf("expected settled label %q, got texts=%v", sc.expectTextEnd, ui.Texts())
					}
				})
			}
		}
	}
}

// TestContinuousSingleGreenDotAcrossDisclosureAndOwnerChanges verifies that
// live tool expand/collapse, empty reasoning -> body/expanded-tool, and
// standalone compaction -> settled footer never drop to zero green dots or
// show duplicate green dots on any 60Hz frame.
func TestContinuousSingleGreenDotAcrossDisclosureAndOwnerChanges(t *testing.T) {
	const scale = 2
	const frameStep = time.Second/60 + time.Microsecond
	captureDir := os.Getenv("SHIOJI_INDICATOR_HANDOFF_CAPTURE")

	scenarios := []struct {
		name           string
		collapseLatest bool
		setup          func(m *app.Model)
		trigger        func(m *app.Model, ui *n.Tester)
		midActionAt    int
		midAction      func(m *app.Model, ui *n.Tester)
		monotonicDown  bool
		monotonicUp    bool
		stableTitle    string
		checkClock     bool
		checkFrame0Row bool
	}{
		{
			name:           "live_empty_reasoning_to_reasoning_with_body",
			collapseLatest: true,
			setup: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "r1", TurnID: "t", Kind: "activity", Presentation: "reasoning",
					Name: "", Text: "", Status: "running", Final: false, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			trigger: func(m *app.Model, _ *n.Tester) {
				d := m.Details["s"]
				d.Items[1].Name = "思考摘要"
				d.Items[1].Text = "先核对一下状态交接的实现细节。"
				m.Details["s"] = d
			},
			monotonicDown:  true,
			checkClock:     true,
			checkFrame0Row: true,
		},
		{
			name:           "live_compaction_to_settled_with_footer",
			collapseLatest: true,
			setup: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "c1", TurnID: "t", Kind: "activity", Presentation: "compaction",
					Name: "正在压缩上下文", Status: "running", Final: false, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			trigger: func(m *app.Model, _ *n.Tester) {
				d := m.Details["s"]
				d.Items[1].Final = true
				d.Items[1].Status = "completed"
				d.Items[1].Name = "上下文已压缩"
				m.Details["s"] = d
			},
			monotonicDown:  true,
			checkClock:     true,
			checkFrame0Row: true,
		},
		{
			name:           "live_compaction_to_settled_with_prose",
			collapseLatest: true,
			setup: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "c1", TurnID: "t", Kind: "activity", Presentation: "compaction",
					Name: "正在压缩上下文", Status: "running", Final: false, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			trigger: func(m *app.Model, _ *n.Tester) {
				d := m.Details["s"]
				d.Items[1].Final = true
				d.Items[1].Status = "completed"
				d.Items[1].Name = "上下文已压缩"
				d.Items = append(d.Items, domain.Item{
					ID: "a1", TurnID: "t", Kind: "assistant", Text: "压缩完成后继续分析问题。", Status: "running", Final: false, Order: 3, ActivityOrder: 3,
				})
				m.Details["s"] = d
			},
			monotonicDown: true,
			checkClock:    true,
		},
		{
			name:           "folded_1_tool_expand_click",
			collapseLatest: true,
			setup: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "tool1", TurnID: "t", Kind: "tool", Presentation: "files",
					Name: "读取 internal/ui/view.go", Status: "running", Final: false, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			trigger: func(_ *app.Model, ui *n.Tester) {
				_ = ui.Click("1 次工具调用")
			},
			monotonicDown: true,
			stableTitle:   "1 次工具调用",
			checkClock:    true,
		},
		{
			name:           "expanded_1_tool_collapse_click",
			collapseLatest: false,
			setup: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "tool1", TurnID: "t", Kind: "tool", Presentation: "files",
					Name: "读取 internal/ui/view.go", Status: "running", Final: false, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			trigger: func(_ *app.Model, ui *n.Tester) {
				_ = ui.Click("1 次工具调用")
			},
			monotonicUp: true,
			stableTitle: "1 次工具调用",
			checkClock:  true,
		},
		{
			name:           "folded_3_tools_expand_click",
			collapseLatest: true,
			setup: func(m *app.Model) {
				d := m.Details["s"]
				for i := 1; i <= 3; i++ {
					d.Items = append(d.Items, domain.Item{
						ID: fmt.Sprintf("tool%d", i), TurnID: "t", Kind: "tool", Presentation: "files",
						Name: fmt.Sprintf("读取 file%d.go", i), Status: "running", Final: false, Order: int64(1 + i), ActivityOrder: int64(1 + i),
					})
				}
				m.Details["s"] = d
			},
			trigger: func(_ *app.Model, ui *n.Tester) {
				_ = ui.Click("3 次工具调用")
			},
			monotonicDown: true,
			stableTitle:   "3 次工具调用",
			checkClock:    true,
		},
		{
			name:           "expanded_3_tools_collapse_click",
			collapseLatest: false,
			setup: func(m *app.Model) {
				d := m.Details["s"]
				for i := 1; i <= 3; i++ {
					d.Items = append(d.Items, domain.Item{
						ID: fmt.Sprintf("tool%d", i), TurnID: "t", Kind: "tool", Presentation: "files",
						Name: fmt.Sprintf("读取 file%d.go", i), Status: "running", Final: false, Order: int64(1 + i), ActivityOrder: int64(1 + i),
					})
				}
				m.Details["s"] = d
			},
			trigger: func(_ *app.Model, ui *n.Tester) {
				_ = ui.Click("3 次工具调用")
			},
			monotonicUp: true,
			stableTitle: "3 次工具调用",
			checkClock:  true,
		},
		{
			name:           "folded_3_tools_fast_reverse_click",
			collapseLatest: true,
			setup: func(m *app.Model) {
				d := m.Details["s"]
				for i := 1; i <= 3; i++ {
					d.Items = append(d.Items, domain.Item{
						ID: fmt.Sprintf("tool%d", i), TurnID: "t", Kind: "tool", Presentation: "files",
						Name: fmt.Sprintf("读取 file%d.go", i), Status: "running", Final: false, Order: int64(1 + i), ActivityOrder: int64(1 + i),
					})
				}
				m.Details["s"] = d
			},
			trigger: func(_ *app.Model, ui *n.Tester) {
				_ = ui.Click("3 次工具调用")
			},
			midActionAt: 5,
			midAction: func(_ *app.Model, ui *n.Tester) {
				_ = ui.Click("3 次工具调用")
			},
			stableTitle: "3 次工具调用",
			checkClock:  true,
		},
		{
			name:           "live_empty_reasoning_to_expanded_tool",
			collapseLatest: false,
			setup: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "r1", TurnID: "t", Kind: "activity", Presentation: "reasoning",
					Name: "", Text: "", Status: "running", Final: false, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			trigger: func(m *app.Model, _ *n.Tester) {
				d := m.Details["s"]
				d.Items[1].Final = true
				d.Items[1].Status = "completed"
				d.Items = append(d.Items, domain.Item{
					ID: "tool1", TurnID: "t", Kind: "tool", Presentation: "files",
					Name: "读取 internal/ui/view.go", Status: "running", Final: false, Order: 3, ActivityOrder: 3,
				})
				m.Details["s"] = d
			},
			monotonicDown: true,
		},
		{
			name:           "live_compaction_to_live_empty_reasoning",
			collapseLatest: true,
			setup: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "c1", TurnID: "t", Kind: "activity", Presentation: "compaction",
					Name: "正在压缩上下文", Status: "running", Final: false, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			trigger: func(m *app.Model, _ *n.Tester) {
				d := m.Details["s"]
				d.Items[1].Final = true
				d.Items[1].Status = "completed"
				d.Items[1].Name = "上下文已压缩"
				d.Items = append(d.Items, domain.Item{
					ID: "r1", TurnID: "t", Kind: "activity", Presentation: "reasoning",
					Name: "", Text: "", Status: "running", Final: false, Order: 3, ActivityOrder: 3,
				})
				m.Details["s"] = d
			},
			monotonicDown: true,
		},
	}

	for _, sc := range scenarios {
		for _, dark := range []bool{false, true} {
			name := fmt.Sprintf("%s/dark=%v", sc.name, dark)
			t.Run(name, func(t *testing.T) {
				m, _ := indicatorHandoffModel(sc.collapseLatest)
				v := New(m, nil, "")
				ui := n.NewTester(v.View, 1180, 740)
				ui.SetDark(dark)
				ui.SetScale(scale)
				ui.Frame()
				ui.Advance(500 * time.Millisecond)

				sc.setup(m)
				v.Sync()
				ui.Frame()
				ui.Advance(600 * time.Millisecond)

				beforeImg := ui.Image()
				beforeDots := detectRenderedGreenDots(beforeImg, 280, 480, 60, 600, scale)
				if len(beforeDots) != 1 {
					t.Fatalf("expected 1 green dot before transition, got %+v", beforeDots)
				}
				var beforeTitle n.Rect
				if sc.stableTitle != "" {
					var ok bool
					beforeTitle, ok = ui.Find(sc.stableTitle)
					if !ok {
						t.Fatalf("missing stable title %q before transition", sc.stableTitle)
					}
				}
				xMin, xMax := beforeDots[0].xCenter-12, beforeDots[0].xCenter+12
				saveKey := ""
				if captureDir != "" && !dark {
					saveKey = sc.name
					maybeSaveIndicatorFrame(captureDir, saveKey, "frame_before.png", beforeImg)
				}

				sc.trigger(m, ui)
				v.Sync()
				ui.Render()

				if sc.checkFrame0Row {
					// Frame 0 must not prematurely paint the settled row over the
					// departing live indicator at full opacity (stopping shimmer on
					// frame 0 alters ~150-220 highlight pixels; full-opacity overlap
					// alters >1000 pixels).
					rowY := beforeDots[0].yCenter
					if d := indicatorRegionDiff(beforeImg, ui.Image(), xMin, rowY-10, xMax+220, rowY+10, scale); d > 450 {
						t.Fatalf("frame 0 heading overlapped before indicator departed (%d pixels changed)", d)
					}
				}

				prevY := beforeDots[0].yCenter
				prevGreen := beforeDots[0].peakGreen
				for frame := 0; frame <= 24; frame++ {
					if frame > 0 {
						ui.Advance(frameStep)
					}
					if sc.midAction != nil && frame == sc.midActionAt {
						sc.midAction(m, ui)
						v.Sync()
						ui.Frame()
					}
					img := ui.Image()
					if saveKey != "" {
						maybeSaveIndicatorFrame(captureDir, saveKey, fmt.Sprintf("frame_%02d.png", frame), img)
					}
					if sc.stableTitle != "" {
						if curTitle, ok := ui.Find(sc.stableTitle); ok && math.Abs(float64(curTitle.Y-beforeTitle.Y)) > 0.5 {
							t.Fatalf("frame %d (+%dms): title %q shifted vertically: before=%.2f now=%.2f", frame, frame*16, sc.stableTitle, beforeTitle.Y, curTitle.Y)
						}
					}
					if sc.checkClock {
						if _, ok := ui.Find("运行时长"); !ok {
							t.Fatalf("frame %d (+%dms): elapsed clock vanished during vertical handoff", frame, frame*16)
						}
					}
					dots := detectRenderedGreenDots(img, xMin, xMax, 60, 600, scale)
					if len(dots) != 1 {
						t.Fatalf("frame %d (+%dms): expected exactly 1 green dot, got %d (%+v)", frame, frame*16, len(dots), dots)
					}
					if prevGreen-dots[0].peakGreen > 15 {
						t.Fatalf("frame %d (+%dms): green dot flashed/dimmed abruptly: prev=%d now=%d", frame, frame*16, prevGreen, dots[0].peakGreen)
					}
					if sc.monotonicDown && dots[0].yCenter < prevY-1.0 {
						t.Fatalf("frame %d (+%dms): green dot reversed upward: prev=%.2f now=%.2f", frame, frame*16, prevY, dots[0].yCenter)
					}
					if sc.monotonicUp && dots[0].yCenter > prevY+1.0 {
						t.Fatalf("frame %d (+%dms): green dot reversed downward: prev=%.2f now=%.2f", frame, frame*16, prevY, dots[0].yCenter)
					}
					prevY = dots[0].yCenter
					prevGreen = dots[0].peakGreen
				}
			})
		}
	}
}

// TestInPlaceHandoffGlidesElapsedClockContinuously verifies that across in-place
// indicator handoffs (folded tool, empty live reasoning caption change,
// standalone compaction, and empty reasoning returning to the footer), the
// unchanged elapsed clock remains continuously visible and glides smoothly
// horizontally to its new position rather than fading out/in or teleporting.
func TestInPlaceHandoffGlidesElapsedClockContinuously(t *testing.T) {
	const scale = 2
	const frameStep = time.Second/60 + time.Microsecond

	cases := []struct {
		name      string
		setup     func(m *app.Model)
		trigger   func(m *app.Model)
		direction int // +1 = right, -1 = left
		frames    int
	}{
		{
			name: "running_to_folded_completed_tool",
			trigger: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "tool1", TurnID: "t", Kind: "tool", Presentation: "files",
					Name: "读取 internal/ui/view.go", Status: "completed", Final: true, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			direction: +1,
			frames:    24,
		},
		{
			name: "running_to_live_empty_reasoning_caption_change",
			trigger: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "r1", TurnID: "t", Kind: "activity", Presentation: "reasoning",
					Name: "", Text: "", Status: "running", Final: false, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			direction: +1,
			frames:    32, // includes 180ms activityCaptionDelay + 180ms transition
		},
		{
			name: "running_to_live_compaction",
			trigger: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "c1", TurnID: "t", Kind: "activity", Presentation: "compaction",
					Name: "正在压缩上下文", Status: "running", Final: false, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			direction: +1,
			frames:    24,
		},
		{
			name: "live_empty_reasoning_to_settled_empty_footer",
			setup: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "r1", TurnID: "t", Kind: "activity", Presentation: "reasoning",
					Name: "", Text: "", Status: "running", Final: false, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			trigger: func(m *app.Model) {
				d := m.Details["s"]
				d.Items[1].Final = true
				d.Items[1].Status = "completed"
				m.Details["s"] = d
			},
			direction: -1,
			frames:    24,
		},
		{
			name: "live_empty_reasoning_to_folded_completed_tool",
			setup: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "r1", TurnID: "t", Kind: "activity", Presentation: "reasoning",
					Name: "", Text: "", Status: "running", Final: false, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			trigger: func(m *app.Model) {
				d := m.Details["s"]
				d.Items[1].Final = true
				d.Items[1].Status = "completed"
				d.Items = append(d.Items, domain.Item{
					ID: "tool1", TurnID: "t", Kind: "tool", Presentation: "files",
					Name: "读取 internal/ui/view.go", Status: "completed", Final: true, Order: 3, ActivityOrder: 3,
				})
				m.Details["s"] = d
			},
			direction: +1,
			frames:    24,
		},
		{
			name: "live_compaction_to_folded_completed_tool",
			setup: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "c1", TurnID: "t", Kind: "activity", Presentation: "compaction",
					Name: "正在压缩上下文", Status: "running", Final: false, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			trigger: func(m *app.Model) {
				d := m.Details["s"]
				d.Items[1].Final = true
				d.Items[1].Status = "completed"
				d.Items[1].Name = "上下文已压缩"
				d.Items = append(d.Items, domain.Item{
					ID: "tool1", TurnID: "t", Kind: "tool", Presentation: "files",
					Name: "读取 internal/ui/view.go", Status: "completed", Final: true, Order: 3, ActivityOrder: 3,
				})
				m.Details["s"] = d
			},
			direction: +1,
			frames:    24,
		},
		{
			name: "live_empty_reasoning_to_live_compaction",
			setup: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "r1", TurnID: "t", Kind: "activity", Presentation: "reasoning",
					Name: "", Text: "", Status: "running", Final: false, Order: 2, ActivityOrder: 2,
				})
				m.Details["s"] = d
			},
			trigger: func(m *app.Model) {
				d := m.Details["s"]
				d.Items[1].Final = true
				d.Items[1].Status = "completed"
				d.Items = append(d.Items, domain.Item{
					ID: "c1", TurnID: "t", Kind: "activity", Presentation: "compaction",
					Name: "正在压缩上下文", Status: "running", Final: false, Order: 3, ActivityOrder: 3,
				})
				m.Details["s"] = d
			},
			direction: +1,
			frames:    24,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := indicatorHandoffModel(true)
			v := New(m, nil, "")
			ui := n.NewTester(v.View, 1180, 740)
			ui.SetScale(scale)
			ui.Frame()
			ui.Advance(500 * time.Millisecond)
			if tc.setup != nil {
				tc.setup(m)
				v.Sync()
				ui.Frame()
				ui.Advance(time.Second)
			}

			// Compact elapsed clocks bake their 6 DIP leading gap into DrawObjects
			// inset, whereas progressStatus places the 6 DIP gap on its parent Row.
			clockGlyphX := func(r n.Rect) float32 {
				if r.W < 60 {
					return r.X + 6
				}
				return r.X
			}
			beforeImg := ui.Image()
			beforeClock, ok := ui.Find("运行时长")
			if !ok {
				t.Fatal("missing elapsed clock before handoff")
			}
			beforeX := clockGlyphX(beforeClock)

			tc.trigger(m)
			v.Sync()
			ui.Render()

			prevX := beforeX
			movingFrames := 0
			var maxStep float32
			imgs := make([]*image.RGBA, 0, tc.frames+1)
			for frame := 0; frame <= tc.frames; frame++ {
				if frame > 0 {
					ui.Frame()
				}
				imgs = append(imgs, ui.Image())
				clock, ok := ui.Find("运行时长")
				if !ok {
					t.Fatalf("frame %d (+%dms): elapsed clock vanished during handoff", frame, frame*16)
				}
				if math.Abs(float64(clock.Y-beforeClock.Y)) > 1.0 {
					t.Fatalf("frame %d (+%dms): elapsed clock jumped vertically: want %.1f got %.1f", frame, frame*16, beforeClock.Y, clock.Y)
				}
				curX := clockGlyphX(clock)
				dx := curX - prevX
				if tc.direction > 0 && dx < -0.5 {
					t.Fatalf("frame %d (+%dms): elapsed clock reversed left: prev=%.2f now=%.2f", frame, frame*16, prevX, curX)
				}
				if tc.direction < 0 && dx > 0.5 {
					t.Fatalf("frame %d (+%dms): elapsed clock reversed right: prev=%.2f now=%.2f", frame, frame*16, prevX, curX)
				}
				if math.Abs(float64(dx)) > 0.25 {
					movingFrames++
					if absDx := float32(math.Abs(float64(dx))); absDx > maxStep {
						maxStep = absDx
					}
				}
				for _, txt := range ui.Texts() {
					if strings.Contains(txt, "…") || strings.Contains(txt, "...") {
						t.Fatalf("frame %d (+%dms): unexpected ellipsis truncation: %q", frame, frame*16, txt)
					}
				}
				prevX = curX
			}
			totalDelta := float32(math.Abs(float64(prevX - beforeX)))
			if totalDelta < 6 {
				t.Fatalf("expected elapsed clock to move visibly, got delta=%.2f (before=%.2f after=%.2f)", totalDelta, beforeX, prevX)
			}
			if movingFrames < 4 || maxStep > totalDelta*0.6 {
				t.Fatalf("elapsed clock teleported instead of gliding smoothly: delta=%.2f movingFrames=%d maxStep=%.2f", totalDelta, movingFrames, maxStep)
			}
			// Verify the text transition itself produced intermediate animated frames
			// (catching instant 1-frame label swaps like 进行中 -> 正在思考).
			finalImg := imgs[len(imgs)-1]
			interText := 0
			for f := 0; f < len(imgs)-1; f++ {
				dB := indicatorRegionDiff(imgs[f], beforeImg, beforeClock.X-90, beforeClock.Y-4, beforeClock.X+140, beforeClock.Y+22, scale)
				dA := indicatorRegionDiff(imgs[f], finalImg, beforeClock.X-90, beforeClock.Y-4, beforeClock.X+140, beforeClock.Y+22, scale)
				if dB > 20 && dA > 20 {
					interText++
				}
			}
			if interText < 3 {
				t.Fatalf("in-place label snapped without crossfade animation: intermediateFrames=%d", interText)
			}
		})
	}
}

func indicatorRegionDiff(a, b *image.RGBA, x0DIP, y0DIP, x1DIP, y1DIP, scale float32) int {
	ab := a.Bounds()
	x0 := max(ab.Min.X, int(x0DIP*scale))
	y0 := max(ab.Min.Y, int(y0DIP*scale))
	x1 := min(ab.Max.X, int(x1DIP*scale))
	y1 := min(ab.Max.Y, int(y1DIP*scale))
	diff := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c1, c2 := a.RGBAAt(x, y), b.RGBAAt(x, y)
			dr, dg, db := int(c1.R)-int(c2.R), int(c1.G)-int(c2.G), int(c1.B)-int(c2.B)
			if dr < -10 || dr > 10 || dg < -10 || dg > 10 || db < -10 || db > 10 {
				diff++
			}
		}
	}
	return diff
}

// TestFoldedToolLiveExitAnimatesSmoothly verifies that when a live folded tool
// group hands off to prose, turn completion, or disconnect, its heading
// transitions smoothly (multiple intermediate frames) rather than snapping in
// one frame, without creating duplicate green dots.
func TestFoldedToolLiveExitAnimatesSmoothly(t *testing.T) {
	const scale = 2
	const frameStep = time.Second/60 + time.Microsecond

	cases := []struct {
		name         string
		trigger      func(m *app.Model)
		expectDotEnd bool
	}{
		{
			name: "folded_tool_to_prose",
			trigger: func(m *app.Model) {
				d := m.Details["s"]
				d.Items = append(d.Items, domain.Item{
					ID: "a1", TurnID: "t", Kind: "assistant", Text: "已经检查完毕。", Status: "running", Order: 3, ActivityOrder: 3,
				})
				m.Details["s"] = d
			},
			expectDotEnd: true,
		},
		{
			name: "folded_tool_to_turn_completed",
			trigger: func(m *app.Model) {
				d := m.Details["s"]
				d.Turns[0].Status = domain.ExecutionCompleted
				m.Details["s"] = d
			},
			expectDotEnd: false,
		},
		{
			name: "folded_tool_to_disconnect",
			trigger: func(m *app.Model) {
				m.Connected = false
			},
			expectDotEnd: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := indicatorHandoffModel(true)
			d := m.Details["s"]
			d.Items = append(d.Items, domain.Item{
				ID: "tool1", TurnID: "t", Kind: "tool", Presentation: "files",
				Name: "读取 internal/ui/view.go", Status: "completed", Final: true, Order: 2, ActivityOrder: 2,
			})
			m.Details["s"] = d

			v := New(m, nil, "")
			ui := n.NewTester(v.View, 1180, 740)
			ui.SetScale(scale)
			v.Sync()
			ui.Frame()
			ui.Advance(time.Second)

			beforeImg := ui.Image()
			beforeDots := detectRenderedGreenDots(beforeImg, 280, 480, 60, 600, scale)
			if len(beforeDots) != 1 {
				t.Fatalf("expected 1 green dot before exit, got %+v", beforeDots)
			}
			beforeTitle, ok := ui.Find("1 次工具调用")
			if !ok {
				t.Fatal("missing tool title before exit")
			}
			headY := beforeDots[0].yCenter
			xMin, xMax := beforeDots[0].xCenter-12, beforeDots[0].xCenter+12

			tc.trigger(m)
			v.Sync()
			ui.Render()

			imgs := make([]*image.RGBA, 0, 25)
			prevDotY := headY
			dotMovingFrames := 0
			for f := 0; f <= 24; f++ {
				if f > 0 {
					ui.Advance(frameStep)
				}
				img := ui.Image()
				imgs = append(imgs, img)
				if curTitle, ok := ui.Find("1 次工具调用"); ok && math.Abs(float64(curTitle.Y-beforeTitle.Y)) > 0.5 {
					t.Fatalf("frame %d: tool title shifted vertically during live exit: before=%.2f now=%.2f", f, beforeTitle.Y, curTitle.Y)
				}
				dots := detectRenderedGreenDots(img, xMin, xMax, 60, 600, scale)
				if tc.expectDotEnd {
					if _, ok := ui.Find("运行时长"); !ok {
						t.Fatalf("frame %d: elapsed clock vanished during folded-tool-to-prose glide", f)
					}
					if len(dots) != 1 {
						t.Fatalf("frame %d: expected exactly 1 green dot during prose handoff, got %d (%+v)", f, len(dots), dots)
					}
					if dots[0].yCenter < prevDotY-1.0 {
						t.Fatalf("frame %d: green dot reversed upward during prose handoff: prev=%.2f now=%.2f", f, prevDotY, dots[0].yCenter)
					}
					if dots[0].yCenter > prevDotY+0.5 {
						dotMovingFrames++
					}
					prevDotY = dots[0].yCenter
				} else if len(dots) > 1 {
					t.Fatalf("frame %d: unexpected duplicate green dot (%+v)", f, dots)
				}
			}
			if tc.expectDotEnd && dotMovingFrames < 3 {
				t.Fatalf("expected green dot to glide smoothly from heading to prose footer, got movingFrames=%d (start=%.1f end=%.1f)", dotMovingFrames, headY, prevDotY)
			}
			finalImg := imgs[len(imgs)-1]
			inter := 0
			for f := 0; f < len(imgs)-1; f++ {
				dB := indicatorRegionDiff(imgs[f], beforeImg, xMin, headY-12, xMax+260, headY+12, scale)
				dA := indicatorRegionDiff(imgs[f], finalImg, xMin, headY-12, xMax+260, headY+12, scale)
				if dB > 20 && dA > 20 {
					inter++
				}
			}
			if inter < 3 {
				t.Fatalf("folded tool heading snapped without animation: intermediateFrames=%d", inter)
			}
		})
	}
}

// TestMacIndicatorHandoffAuditEdgeCases covers the subtle edge cases surfaced
// during the cross-platform indicator audit:
//   - expanded live tool group -> first prose arrival (continuous glide, no Frame 0 pop)
//   - empty live reasoning -> single-packet Final reasoning summary (no dual green dots)
//   - folded tool group -> tall multiline prose (>160 DIP, exact Frame 0 post-layout start)
//   - long scrollable transcript (fromEnd==true) live tool expand/collapse
//   - mid-disclosure Reduce Motion immediate settle
func TestFoldedToolToParagraphsKeepsMoving(t *testing.T) {
	for _, final := range []bool{false, true} {
		t.Run(fmt.Sprintf("final=%v", final), func(t *testing.T) {
			m, _ := indicatorHandoffModel(true)
			d := m.Details["s"]
			d.Items = append(d.Items, domain.Item{ID: "tool", TurnID: "t", Kind: "tool", Presentation: "command", Name: "go test", Status: "completed", Final: true, Order: 2, ActivityOrder: 2})
			m.Details["s"] = d
			v := New(m, nil, "")
			ui := n.NewTester(v.View, 960, 800)
			defer ui.Close()
			ui.SetScale(2)
			ui.Advance(time.Second)

			d.Items = append(d.Items, domain.Item{ID: "reply", TurnID: "t", Kind: "assistant", Final: final, Order: 3, ActivityOrder: 3,
				Text: strings.Repeat("多行最终回复说明：双端已统一使用共享状态机与 post-layout 坐标计算，在长正文下同样保持零跳变连续滑移。\n\n", 5)})
			m.Details["s"] = d
			v.Sync()
			ui.Render()
			var y [30]float32
			for f := range y {
				dots := detectRenderedGreenDots(ui.Image(), 230, 550, 60, 720, 2)
				if len(dots) != 1 {
					t.Fatalf("frame %d: expected one dot, got %+v", f, dots)
				}
				y[f] = dots[0].yCenter
				if f > 0 && y[f]-y[f-1] > 17 || f >= 5 && y[f]-y[f-5] < 1 {
					t.Fatalf("jump or pause while revealing paragraphs: %v", y[:f+1])
				}
				ui.Frame()
			}
		})
	}
}

func TestMacIndicatorHandoffAuditEdgeCases(t *testing.T) {
	const scale = 2
	const frameStep = time.Second/60 + time.Microsecond

	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("expanded_tool_to_prose/dark=%v", dark), func(t *testing.T) {
			m, _ := indicatorHandoffModel(false)
			v := New(m, nil, "")
			ui := n.NewTester(v.View, 1180, 740)
			ui.SetDark(dark)
			ui.SetScale(scale)
			ui.Frame()
			ui.Advance(400 * time.Millisecond)

			d := m.Details["s"]
			d.Items = append(d.Items,
				domain.Item{ID: "tool1", TurnID: "t", Kind: "tool", Presentation: "files", Name: "读取 a.go", Status: "completed", Final: true, Order: 2, ActivityOrder: 2},
				domain.Item{ID: "tool2", TurnID: "t", Kind: "tool", Presentation: "command", Name: "go test ./...", Status: "running", Order: 3, ActivityOrder: 3},
			)
			m.Details["s"] = d
			v.Sync()
			ui.Frame()
			ui.Advance(600 * time.Millisecond)

			beforeDots := detectRenderedGreenDots(ui.Image(), 280, 700, 60, 680, scale)
			if len(beforeDots) != 1 {
				t.Fatalf("expected 1 green dot on expanded tool group before prose, got %+v", beforeDots)
			}
			startY := beforeDots[0].yCenter

			d = m.Details["s"]
			d.Items[2].Status = "completed"
			d.Items[2].Final = true
			d.Items = append(d.Items, domain.Item{
				ID: "a1", TurnID: "t", Kind: "assistant", Text: "检查完毕，下面整理结论。", Order: 4, ActivityOrder: 4,
			})
			m.Details["s"] = d
			v.Sync()
			ui.Frame()

			for f := 0; f <= 20; f++ {
				if f > 0 {
					ui.Advance(frameStep)
				}
				dots := detectRenderedGreenDots(ui.Image(), 280, 700, 60, 680, scale)
				if len(dots) != 1 {
					t.Fatalf("frame %d: expected exactly 1 green dot during expanded-tool->prose, got %d (%+v)", f, len(dots), dots)
				}
				if f == 0 && math.Abs(float64(dots[0].yCenter-startY)) > 4.0 {
					t.Fatalf("frame 0: expanded-tool->prose jumped immediately from y=%.1f to %.1f instead of gliding", startY, dots[0].yCenter)
				}
			}
		})

		t.Run(fmt.Sprintf("empty_reasoning_to_final_summary/dark=%v", dark), func(t *testing.T) {
			m, _ := indicatorHandoffModel(true)
			v := New(m, nil, "")
			ui := n.NewTester(v.View, 1180, 740)
			ui.SetDark(dark)
			ui.SetScale(scale)
			ui.Frame()
			ui.Advance(400 * time.Millisecond)

			d := m.Details["s"]
			d.Items = append(d.Items, domain.Item{
				ID: "r1", TurnID: "t", Kind: "activity", Presentation: "reasoning", Name: "思考摘要",
				Status: "running", Order: 2, ActivityOrder: 2,
			})
			m.Details["s"] = d
			v.Sync()
			ui.Frame()
			ui.Advance(600 * time.Millisecond)

			beforeDots := detectRenderedGreenDots(ui.Image(), 280, 700, 60, 680, scale)
			if len(beforeDots) != 1 {
				t.Fatalf("expected 1 green dot on empty live reasoning, got %+v", beforeDots)
			}
			// Single-packet Final=true reasoning summary arrives while turn is still active.
			d = m.Details["s"]
			d.Items[1].Text = "单包直达的完整思考结论。"
			d.Items[1].Status = "completed"
			d.Items[1].Final = true
			m.Details["s"] = d
			v.Sync()
			ui.Frame()

			for f := 0; f <= 20; f++ {
				if f > 0 {
					ui.Advance(frameStep)
				}
				dots := detectRenderedGreenDots(ui.Image(), 280, 700, 60, 680, scale)
				if len(dots) != 1 {
					t.Fatalf("frame %d: expected exactly 1 green dot on empty reasoning -> Final summary, got %d (%+v)", f, len(dots), dots)
				}
			}
		})

		t.Run(fmt.Sprintf("folded_tool_to_multiline_prose_over_160dip/dark=%v", dark), func(t *testing.T) {
			m, _ := indicatorHandoffModel(true)
			v := New(m, nil, "")
			ui := n.NewTester(v.View, 1180, 740)
			ui.SetDark(dark)
			ui.SetScale(scale)
			ui.Frame()
			ui.Advance(400 * time.Millisecond)

			d := m.Details["s"]
			d.Items = append(d.Items, domain.Item{
				ID: "tool1", TurnID: "t", Kind: "tool", Presentation: "command", Name: "go test", Status: "completed", Final: true, Order: 2, ActivityOrder: 2,
			})
			m.Details["s"] = d
			v.Sync()
			ui.Frame()
			ui.Advance(600 * time.Millisecond)

			beforeDots := detectRenderedGreenDots(ui.Image(), 280, 700, 60, 680, scale)
			if len(beforeDots) != 1 {
				t.Fatalf("expected 1 green dot before tall prose, got %+v", beforeDots)
			}
			startY := beforeDots[0].yCenter

			tallProse := strings.Repeat("第一段详细说明多行正文高度超过 160 DIP 时的跨行滑移起跳位置必须精准锚定上一帧坐标。\n\n", 10)
			d = m.Details["s"]
			d.Items = append(d.Items, domain.Item{
				ID: "a1", TurnID: "t", Kind: "assistant", Text: tallProse, Order: 3, ActivityOrder: 3,
			})
			m.Details["s"] = d
			v.Sync()
			ui.Render()

			prevY := startY
			for f := 0; f <= 40; f++ {
				if f > 0 {
					ui.Frame()
				}
				dots := detectRenderedGreenDots(ui.Image(), 280, 700, 60, 720, scale)
				if len(dots) != 1 {
					t.Fatalf("frame %d: expected exactly 1 green dot over tall prose, got %d (%+v)", f, len(dots), dots)
				}
				// Frame 0 must start right at the heading Y (not clamped at 160 DIP mid-prose!).
				if f == 0 && math.Abs(float64(dots[0].yCenter-startY)) > 4.0 {
					t.Fatalf("frame 0: tall prose glide started mid-air (startY=%.1f frame0Y=%.1f)", startY, dots[0].yCenter)
				}
				if dots[0].yCenter < prevY-1.0 {
					t.Fatalf("frame %d: dot jumped backward on tall prose (prev=%.1f now=%.1f)", f, prevY, dots[0].yCenter)
				}
				if step := dots[0].yCenter - prevY; step > 17 {
					t.Fatalf("frame %d: prose height snapped by %.1f DIP", f, step)
				}
				prevY = dots[0].yCenter
			}
			if prevY-startY <= 165 {
				t.Fatalf("expected tall prose distance > 165 DIP to exercise unclamped post-layout glide, got %.1f", prevY-startY)
			}
		})

		t.Run(fmt.Sprintf("long_list_fromEnd_live_tool_expand_collapse/dark=%v", dark), func(t *testing.T) {
			m, started := indicatorHandoffModel(true)
			d := m.Details["s"]
			// Fill history so conversation is scrollable (triggers fromEnd==true).
			order := int64(2)
			for i := 0; i < 12; i++ {
				turnID := fmt.Sprintf("old-%d", i)
				d.Turns = append([]domain.Turn{{ID: turnID, Status: domain.ExecutionCompleted, StartedAt: &started}}, d.Turns...)
				d.Items = append([]domain.Item{
					{ID: fmt.Sprintf("ou-%d", i), TurnID: turnID, Kind: "user", Text: fmt.Sprintf("历史问题 %d", i), Status: "sent", Final: true, Order: order},
					{ID: fmt.Sprintf("oa-%d", i), TurnID: turnID, Kind: "assistant", Text: fmt.Sprintf("历史回答 %d，用于填充滚动列表高度以触发 fromEnd 揭示分支。", i), Final: true, Order: order + 1},
				}, d.Items...)
				order += 2
			}
			for i := 0; i < 3; i++ {
				d.Items = append(d.Items, domain.Item{
					ID: fmt.Sprintf("live-tool-%d", i), TurnID: "t", Kind: "tool", Presentation: "files",
					Name: fmt.Sprintf("读取 file%d.go", i), Status: "running", Order: order + int64(i), ActivityOrder: order + int64(i),
				})
			}
			m.Details["s"] = d
			v := New(m, nil, "")
			ui := n.NewTester(v.View, 1180, 740)
			ui.SetDark(dark)
			ui.SetScale(scale)
			v.Sync()
			ui.Frame()
			ui.Advance(700 * time.Millisecond)

			beforeDots := detectRenderedGreenDots(ui.Image(), 280, 700, 60, 680, scale)
			if len(beforeDots) != 1 {
				t.Fatalf("expected 1 green dot in scrollable list, got %+v", beforeDots)
			}
			titleRect, ok := ui.Find("3 次工具调用")
			if !ok {
				t.Fatalf("missing 3 次工具调用 heading")
			}
			ui.ClickAt(n.Point{X: titleRect.X + 20, Y: titleRect.Y + titleRect.H/2})
			ui.Frame()
			for f := 0; f <= 16; f++ {
				if f > 0 {
					ui.Advance(frameStep)
				}
				dots := detectRenderedGreenDots(ui.Image(), 280, 700, 60, 680, scale)
				if len(dots) != 1 {
					t.Fatalf("expand frame %d: expected 1 green dot, got %d (%+v)", f, len(dots), dots)
				}
			}
			titleRect, ok = ui.Find("3 次工具调用")
			if !ok {
				t.Fatalf("missing 3 次工具调用 heading before collapse")
			}
			ui.ClickAt(n.Point{X: titleRect.X + 20, Y: titleRect.Y + titleRect.H/2})
			ui.Frame()
			for f := 0; f <= 16; f++ {
				if f > 0 {
					ui.Advance(frameStep)
				}
				dots := detectRenderedGreenDots(ui.Image(), 280, 700, 60, 680, scale)
				if len(dots) != 1 {
					t.Fatalf("collapse frame %d: expected 1 green dot, got %d (%+v)", f, len(dots), dots)
				}
			}
		})
	}

	t.Run("reduce_motion_mid_disclosure_immediate_settle", func(t *testing.T) {
		m, _ := indicatorHandoffModel(true)
		d := m.Details["s"]
		d.Items = append(d.Items,
			domain.Item{ID: "t1", TurnID: "t", Kind: "tool", Presentation: "files", Name: "读取 a.go", Status: "running", Order: 2, ActivityOrder: 2},
			domain.Item{ID: "t2", TurnID: "t", Kind: "tool", Presentation: "files", Name: "读取 b.go", Status: "running", Order: 3, ActivityOrder: 3},
		)
		m.Details["s"] = d
		v := New(m, nil, "")
		ui := n.NewTester(v.View, 1180, 740)
		ui.SetScale(scale)
		v.Sync()
		ui.Frame()
		ui.Advance(500 * time.Millisecond)

		titleRect, ok := ui.Find("2 次工具调用")
		if !ok {
			t.Fatalf("missing 2 次工具调用 heading")
		}
		ui.ClickAt(n.Point{X: titleRect.X + 20, Y: titleRect.Y + titleRect.H/2})
		ui.Frame()
		ui.Advance(40 * time.Millisecond)
		if len(v.toolMotions) == 0 {
			t.Fatalf("expected active tool disclosure motion mid-flight")
		}
		ui.SetPreferences(n.Preferences{ReduceMotion: true})
		ui.Frame()
		if len(v.toolMotions) != 0 {
			t.Fatalf("expected Reduce Motion to settle toolMotions immediately, still active: %+v", v.toolMotions)
		}
	})
}

// TestRecordMacIndicatorHandoffVideoFrames renders the full choreographed 60fps
// macOS indicator handoff timeline in both Light and Dark themes when
// SHIOJI_INDICATOR_VIDEO_DIR is set, writing raw BGRA/RGBA frame streams +
// metadata for native AVFoundation H.264 MP4 encoding.
func TestRecordMacIndicatorHandoffVideoFrames(t *testing.T) {
	outDir := os.Getenv("SHIOJI_INDICATOR_VIDEO_DIR")
	if outDir == "" {
		t.Skip("set SHIOJI_INDICATOR_VIDEO_DIR to record macOS indicator acceptance videos")
	}
	const (
		widthDIP  = 960
		heightDIP = 680
		scale     = 2
		fps       = 60
		frameStep = time.Second / fps
	)

	for _, dark := range []bool{false, true} {
		themeName := "light"
		if dark {
			themeName = "dark"
		}
		t.Run(themeName, func(t *testing.T) {
			m, started := indicatorHandoffModel(true)
			d := m.Details["s"]
			d.Session.Title = "统一双端活态指示器"
			d.Items[0].Text = "核对双端活态指示器的同位交接、工具展开折叠、快速反向以及跨行连续滑移。"
			m.Details["s"] = d

			v := New(m, nil, "")
			ui := n.NewTester(v.View, widthDIP, heightDIP)
			ui.SetDark(dark)
			ui.SetScale(scale)
			v.Sync()
			ui.Frame()
			ui.Advance(200 * time.Millisecond)

			rawPath := filepath.Join(outDir, fmt.Sprintf("macos-indicator-%s.rgba", themeName))
			f, err := os.Create(rawPath)
			if err != nil {
				t.Fatalf("create raw frame file: %v", err)
			}
			defer f.Close()

			clickToolHeading := func(label string) {
				if r, ok := ui.Find(label); ok {
					ui.ClickAt(n.Point{X: r.X + 24, Y: r.Y + r.H/2})
					ui.Frame()
				}
			}

			totalFrames := 16 * fps // 16.0 seconds at 60fps
			for frame := 0; frame < totalFrames; frame++ {
				ms := frame * 1000 / fps
				switch frame {
				case 72: // 1.2s: footer -> folded tool group (in-place handoff)
					cur := m.Details["s"]
					cur.Items = append(cur.Items, domain.Item{
						ID: "tool-1", TurnID: "t", Order: 2, ActivityOrder: 2, Kind: "tool",
						Presentation: "files", Name: "读取 internal/ui/indicator_motion.go", Status: "running",
					})
					m.Details["s"] = cur
					v.Sync()
					ui.Frame()
				case 150: // 2.5s: 2 more tools arrive -> 3 次工具调用
					cur := m.Details["s"]
					cur.Items[1].Status = "completed"
					cur.Items[1].Final = true
					cur.Items = append(cur.Items,
						domain.Item{
							ID: "tool-2", TurnID: "t", Order: 3, ActivityOrder: 3, Kind: "tool",
							Presentation: "files", Name: "读取 cmd/shioji-mobile/views_ios.go", Status: "completed", Final: true,
						},
						domain.Item{
							ID: "tool-3", TurnID: "t", Order: 4, ActivityOrder: 4, Kind: "tool",
							Presentation: "command", Name: "go test ./internal/conversationui/...", Status: "running",
						},
					)
					m.Details["s"] = cur
					v.Sync()
					ui.Frame()
				case 210: // 3.5s: Expand live tool group
					clickToolHeading("3 次工具调用")
				case 282: // 4.7s: Collapse live tool group
					clickToolHeading("3 次工具调用")
				case 336: // 5.6s: Rapid reverse start (expand)
					clickToolHeading("3 次工具调用")
				case 341: // 5.68s: Rapid mid-flight reverse (collapse)
					clickToolHeading("3 次工具调用")
				case 378: // 6.3s: Re-expand live tool group
					clickToolHeading("3 次工具调用")
				case 438: // 7.3s: Expanded tool group -> first prose arrival (continuous glide)
					cur := m.Details["s"]
					cur.Items[3].Status = "completed"
					cur.Items[3].Final = true
					cur.Items = append(cur.Items, domain.Item{
						ID: "a-1", TurnID: "t", Order: 5, ActivityOrder: 5, Kind: "assistant",
						Text: "已核对工具组展开与收折路径，继续检查上下文压缩与思考摘要交接。",
					})
					m.Details["s"] = cur
					v.Sync()
					ui.Frame()
				case 522: // 8.7s: Standalone live compaction starts
					cur := m.Details["s"]
					cur.Items[4].Final = true
					cur.Items = append(cur.Items, domain.Item{
						ID: "cmp-1", TurnID: "t", Order: 6, ActivityOrder: 6, Kind: "activity",
						Presentation: "compaction", Name: "正在压缩上下文", Status: "running",
					})
					m.Details["s"] = cur
					v.Sync()
					ui.Frame()
				case 606: // 10.1s: Compaction settles + empty live reasoning starts below
					cur := m.Details["s"]
					cur.Items[5].Final = true
					cur.Items[5].Status = "completed"
					cur.Items[5].Name = "上下文已压缩"
					cur.Items = append(cur.Items, domain.Item{
						ID: "r-1", TurnID: "t", Order: 7, ActivityOrder: 7, Kind: "activity",
						Presentation: "reasoning", Name: "思考摘要", Status: "running",
					})
					m.Details["s"] = cur
					v.Sync()
					ui.Frame()
				case 690: // 11.5s: Single-packet Final=true reasoning summary -> downward glide
					cur := m.Details["s"]
					cur.Items[6].Text = "单包直达的完整思考结论：两端共享归属状态机与布局后坐标，保证零双点、零空窗。"
					cur.Items[6].Status = "completed"
					cur.Items[6].Final = true
					m.Details["s"] = cur
					v.Sync()
					ui.Frame()
				case 756: // 12.6s: Second folded tool group arrives
					cur := m.Details["s"]
					cur.Items = append(cur.Items, domain.Item{
						ID: "tool-4", TurnID: "t", Order: 8, ActivityOrder: 8, Kind: "tool",
						Presentation: "command", Name: "go test ./cmd/shioji-mobile", Status: "completed", Final: true,
					})
					m.Details["s"] = cur
					v.Sync()
					ui.Frame()
				case 822: // 13.7s: Tall multiline prose (>160 DIP) -> exact Frame 0 post-layout glide + "已完成"
					cur := m.Details["s"]
					cur.Items = append(cur.Items, domain.Item{
						ID: "a-2", TurnID: "t", Order: 9, ActivityOrder: 9, Kind: "assistant",
						Text: strings.Repeat("多行最终回复说明：双端已统一使用共享状态机与 post-layout 坐标计算，在长正文下同样保持零跳变连续滑移。\n\n", 5),
					})
					m.Details["s"] = cur
					v.Sync()
					ui.Frame()
				case 912: // 15.2s: Turn completes cleanly
					cur := m.Details["s"]
					doneAt := ui.Now()
					dur := doneAt.Sub(started).Milliseconds()
					cur.Items[8].Final = true
					cur.Turns[0].Status = domain.ExecutionCompleted
					cur.Turns[0].CompletedAt = &doneAt
					cur.Turns[0].DurationMS = &dur
					inTok, outTok, cacheTok := int64(3420), int64(810), int64(1920)
					cur.Turns[0].InputTokens = &inTok
					cur.Turns[0].OutputTokens = &outTok
					cur.Turns[0].CachedInputTokens = &cacheTok
					cur.Session.Status = domain.ExecutionCompleted
					m.Details["s"] = cur
					v.Sync()
					ui.Frame()
				}
				_ = ms
				img := ui.Image()
				if frame == 0 || frame == 216 || frame == 444 || frame == 612 || frame == 828 || frame == totalFrames-1 {
					kf, kerr := os.Create(filepath.Join(outDir, fmt.Sprintf("macos-%s-kf-%04d.png", themeName, frame)))
					if kerr == nil {
						_ = png.Encode(kf, img)
						_ = kf.Close()
					}
				}
				if _, err := f.Write(img.Pix); err != nil {
					t.Fatalf("write frame %d: %v", frame, err)
				}
				// Tester.Advance ends with an additional 16 ms frame.
				ui.Advance(frameStep - 16*time.Millisecond)
			}
		})
	}
}

// Exercise the retained transcript, including the first paint after Sync. Finding
// the clock's layout box alone cannot tell whether it was actually painted.
func TestIndicatorRetainedPhaseChanges(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, phase := range []string{"reasoning", "reasoning-to-prose", "compaction-to-reasoning", "reply", "folded", "expanded", "folded-to-reasoning", "folded-to-compaction", "folded-to-next", "expanded-to-next", "compaction-to-expanded"} {
			t.Run(fmt.Sprintf("%s/dark=%v", phase, dark), func(t *testing.T) {
				m, _ := indicatorHandoffModel(phase != "expanded" && phase != "expanded-to-next" && phase != "compaction-to-expanded")
				d := m.Details["s"]
				it := domain.Item{ID: "live", TurnID: "t", Kind: "activity", Presentation: "reasoning", Name: "思考摘要", Status: "running", Order: 2, ActivityOrder: 2}
				switch phase {
				case "compaction-to-reasoning", "compaction-to-expanded":
					it.Presentation, it.Name = "compaction", "正在压缩上下文"
				case "reply":
					it.Kind, it.Presentation, it.Name, it.Text = "assistant", "", "", "开始核对。"
				case "folded", "expanded", "folded-to-reasoning", "folded-to-compaction", "folded-to-next", "expanded-to-next":
					it.Kind, it.Presentation, it.Name = "tool", "command", "go test ./..."
				}
				d.Items = append(d.Items, it)
				m.Details["s"] = d
				v := New(m, nil, "")
				ui := n.NewTester(v.View, 1180, 740)
				ui.SetDark(dark)
				ui.SetScale(2)
				v.Sync()
				ui.Advance(2 * time.Second)
				sample := func(frame int) (float32, float32) {
					img := ui.Image()
					dots := detectRenderedGreenDots(img, 280, 480, 60, 400, 2)
					if len(dots) != 1 {
						t.Fatalf("frame %d: expected one painted dot, got %+v", frame, dots)
					}
					clock, ok := ui.Find("运行时长")
					if !ok {
						t.Fatalf("frame %d: missing clock", frame)
					}
					x := clock.X
					if clock.W < 60 {
						x += 6
					}
					area := image.Rect(int(2*x), int(2*clock.Y), int(2*(x+18)), int(2*(clock.Y+clock.H)))
					if ink := homeStatusInk(img, area); ink < 1000 {
						t.Fatalf("frame %d: elapsed clock disappeared (ink %d, bounds %+v)", frame, ink, clock)
					}
					return dots[0].yCenter, x
				}
				startY, startX := sample(-1)
				d.Items[1].Final, d.Items[1].Status = true, "completed"
				switch phase {
				case "folded-to-reasoning", "folded-to-compaction", "folded-to-next", "expanded-to-next":
					next := domain.Item{ID: "next", TurnID: "t", Kind: "activity", Presentation: "reasoning", Name: "思考摘要", Order: 4, ActivityOrder: 4, Status: "running"}
					switch phase {
					case "folded-to-compaction":
						next.Presentation, next.Name = "compaction", "正在压缩上下文"
					case "folded-to-next", "expanded-to-next":
						next.Kind, next.Presentation, next.Name = "tool", "command", "go build"
					}
					d.Items = append(d.Items, domain.Item{ID: "reply", TurnID: "t", Kind: "assistant", Text: "核对完成。", Order: 3, ActivityOrder: 3, Final: true}, next)
				case "compaction-to-expanded":
					d.Items[1].Name = "上下文已压缩"
					d.Items = append(d.Items, domain.Item{ID: "next", TurnID: "t", Kind: "tool", Presentation: "command", Name: "go test", Order: 3, ActivityOrder: 3, Status: "running"})
				case "reasoning-to-prose":
					d.Items = append(d.Items, domain.Item{ID: "reply", TurnID: "t", Kind: "assistant", Text: "核对完成。", Order: 3, ActivityOrder: 3})
				case "compaction-to-reasoning":
					d.Items[1].Name = "上下文已压缩"
					d.Items = append(d.Items, domain.Item{ID: "thinking", TurnID: "t", Kind: "activity", Presentation: "reasoning", Name: "思考摘要", Status: "running", Order: 3, ActivityOrder: 3})
				}
				m.Details["s"] = d
				v.Sync()
				ui.Render()
				prevY, prevX := startY, startX
				maxY, maxX := 10., 15.
				if strings.HasPrefix(phase, "folded-to-") {
					maxY, maxX = 17, 19
				}
				if phase == "compaction-to-expanded" {
					maxY = 13
				}
				for f := 0; f < 32; f++ {
					if f > 0 {
						ui.Frame()
					}
					y, x := sample(f)
					if f == 0 && (math.Abs(float64(y-startY)) > 1 || math.Abs(float64(x-startX)) > 1) {
						t.Fatalf("handoff jumped from (%.1f,%.1f) to (%.1f,%.1f)", startX, startY, x, y)
					}
					if phase == "expanded-to-next" && y < prevY-1 {
						t.Fatalf("frame %d: indicator reversed during collapse: %.1f -> %.1f", f, prevY, y)
					}
					if math.Abs(float64(y-prevY)) > maxY || math.Abs(float64(x-prevX)) > maxX {
						t.Fatalf("frame %d: jumped from (%.1f,%.1f) to (%.1f,%.1f)", f, prevX, prevY, x, y)
					}
					prevY, prevX = y, x
				}
				if strings.Contains(phase, "-to-") {
					if prevY-startY < 24 {
						t.Fatalf("did not reach next row: %.1f -> %.1f", startY, prevY)
					}
				} else if prevX > startX-8 {
					t.Fatalf("did not reclaim caption width: %.1f -> %.1f", startX, prevX)
				}
				if phase == "compaction-to-reasoning" && !ui.HasText("正在思考") {
					t.Fatal("thinking caption did not settle")
				}
			})
		}
	}
}

func TestIndicatorGlidesOnFirstVisibleStreamDelta(t *testing.T) {
	for _, tools := range []bool{false, true} {
		t.Run(fmt.Sprintf("tools=%v", tools), func(t *testing.T) {
			m, _ := indicatorHandoffModel(true)
			d := m.Details["s"]
			if tools {
				d.Items = append(d.Items, domain.Item{ID: "tool", TurnID: "t", Kind: "tool", Presentation: "command", Name: "go test", Status: "completed", Final: true, Order: 2, ActivityOrder: 2})
			}
			d.Items = append(d.Items, domain.Item{ID: "reply", TurnID: "t", Kind: "assistant", Order: 3, ActivityOrder: 3})
			m.Details["s"] = d
			v := New(m, nil, "")
			ui := n.NewTester(v.View, 1180, 740)
			v.Sync()
			ui.Advance(time.Second)
			dotY := func() float32 {
				t.Helper()
				dots := detectRenderedGreenDots(ui.Image(), 280, 480, 60, 400, 1)
				if len(dots) != 1 {
					t.Fatalf("expected a single live indicator, got %+v", dots)
				}
				return dots[0].yCenter
			}
			before := dotY()
			d.Items[len(d.Items)-1].Text = "核对完成。"
			m.Details["s"] = d
			v.Sync()
			ui.Render()
			if y := dotY(); math.Abs(float64(y-before)) > 1 {
				t.Fatalf("first visible delta teleported the footer from %.1f to %.1f", before, y)
			}
			for range 4 {
				ui.Frame()
			}
			middle := dotY()
			ui.Advance(500 * time.Millisecond)
			if last := dotY(); middle <= before+1 || middle >= last-1 || last-before < 24 || v.runningGroup != "" {
				t.Fatalf("stream did not take over progress: %.1f -> %.1f -> %.1f (owner %q)", before, middle, last, v.runningGroup)
			}
		})
	}
}
