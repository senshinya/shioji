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

type renderedGreenDot struct {
	yMin, yMax float32
	yCenter    float32
	xCenter    float32
	peakGreen  int
	pixelCount int
}

// detectRenderedGreenDots scans the rendered frame pixels inside the status
// marker column to verify actual visual green dot count, position, and contrast
// (catching alpha/clipping blinks that accessibility-tree checks can miss).
func detectRenderedGreenDots(img *image.RGBA, xMinDIP, xMaxDIP, yMinDIP, yMaxDIP, scale float32) []renderedGreenDot {
	b := img.Bounds()
	x0 := max(b.Min.X, int(xMinDIP*scale))
	x1 := min(b.Max.X, int(xMaxDIP*scale))
	y0 := max(b.Min.Y, int(yMinDIP*scale))
	y1 := min(b.Max.Y, int(yMaxDIP*scale))

	type rowHit struct {
		y         int
		peakGreen int
		xSum      int
		count     int
	}
	var rows []rowHit
	for y := y0; y < y1; y++ {
		peak, xSum, cnt := 0, 0, 0
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			maxRB := max(int(c.R), int(c.B))
			g := int(c.G) - maxRB
			if g >= 12 {
				cnt++
				xSum += x
				if g > peak {
					peak = g
				}
			}
		}
		if cnt > 0 {
			rows = append(rows, rowHit{y: y, peakGreen: peak, xSum: xSum, count: cnt})
		}
	}
	var blobs []renderedGreenDot
	for _, rh := range rows {
		if len(blobs) > 0 && float32(rh.y)/scale-blobs[len(blobs)-1].yMax <= 3.0 {
			last := &blobs[len(blobs)-1]
			last.yMax = float32(rh.y) / scale
			if rh.peakGreen > last.peakGreen {
				last.peakGreen = rh.peakGreen
			}
			total := last.pixelCount + rh.count
			last.xCenter = (last.xCenter*float32(last.pixelCount) + float32(rh.xSum)/scale) / float32(total)
			last.yCenter = (last.yCenter*float32(last.pixelCount) + (float32(rh.y)/scale)*float32(rh.count)) / float32(total)
			last.pixelCount = total
		} else {
			blobs = append(blobs, renderedGreenDot{
				yMin:       float32(rh.y) / scale,
				yMax:       float32(rh.y) / scale,
				yCenter:    float32(rh.y) / scale,
				xCenter:    float32(rh.xSum) / float32(rh.count) / scale,
				peakGreen:  rh.peakGreen,
				pixelCount: rh.count,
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
				ui.Frame()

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
			ui.Frame()

			prevX := beforeX
			movingFrames := 0
			var maxStep float32
			imgs := make([]*image.RGBA, 0, tc.frames+1)
			for frame := 0; frame <= tc.frames; frame++ {
				if frame > 0 {
					ui.Advance(frameStep)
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
			ui.Frame()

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
