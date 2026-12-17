//go:build ios || android

package main

import (
	"fmt"
	"image"
	"math"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

type mobileRenderedGreenDot struct {
	yMin, yMax float32
	yCenter    float32
	xCenter    float32
	peakGreen  int
	pixelCount int
}

// detectMobileGreenDots2D finds 2D connected components of green indicator
// pixels inside the viewport box so horizontally adjacent duplicate dots are
// never merged into a single hit.
func detectMobileGreenDots2D(img *image.RGBA, xMinPt, xMaxPt, yMinPt, yMaxPt, scale float32) []mobileRenderedGreenDot {
	b := img.Bounds()
	x0 := max(b.Min.X, int(xMinPt*scale))
	x1 := min(b.Max.X, int(xMaxPt*scale))
	y0 := max(b.Min.Y, int(yMinPt*scale))
	y1 := min(b.Max.Y, int(yMaxPt*scale))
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
	var blobs []mobileRenderedGreenDot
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
			blobs = append(blobs, mobileRenderedGreenDot{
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

func newMobileIndicatorTestApp(collapseLatest bool) (*mobileApp, string, time.Time) {
	sid := "s-ind"
	started := time.Now().Add(-3 * time.Second)
	m := app.NewModel()
	m.Connected = true
	m.Preferences.CollapseLatestTools = collapseLatest
	ws := domain.Workspace{ID: "w1", Name: "Shioji"}
	sess := domain.Session{ID: sid, WorkspaceID: "w1", ThreadID: "th1", Title: "Indicator parity", Status: domain.ExecutionRunning}
	m.Snapshot = domain.Snapshot{DeviceID: "dev", Workspaces: []domain.Workspace{ws}, Sessions: []domain.Session{sess}}
	m.SessionID = sid
	m.Details[sid] = domain.SessionDetail{
		Session:       sess,
		Sequence:      1,
		HistoryLoaded: true,
		History:       &domain.HistoryWindow{First: 1, Last: 1},
		Turns:         []domain.Turn{{ID: "t1", Order: 1, Status: domain.ExecutionRunning, StartedAt: &started}},
		Items: []domain.Item{
			{ID: "u1", TurnID: "t1", Order: 1, Kind: "user", Text: "检查双端指示器交接", Status: "sent", SentAt: &started, Final: true},
		},
	}
	a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}
	return a, sid, started
}

func TestMobileInPlaceIndicatorHandoffsKeepStationarySingleGreenDot(t *testing.T) {
	const scale = 2
	const frameStep = time.Second/60 + time.Microsecond

	cases := []struct {
		name    string
		setup   func(a *mobileApp, sid string)
		trigger func(a *mobileApp, sid string)
	}{
		{
			name: "running_to_folded_tool",
			trigger: func(a *mobileApp, sid string) {
				d := a.model.Details[sid]
				d.Sequence++
				d.Items = append(d.Items, domain.Item{
					ID: "tool1", TurnID: "t1", Order: 2, ActivityOrder: 2, Kind: "tool", Presentation: "files",
					Name: "读取 view.go", Status: "running",
				})
				d.History.Last = 2
				a.model.Details[sid] = d
			},
		},
		{
			name: "prose_to_folded_tool",
			setup: func(a *mobileApp, sid string) {
				d := a.model.Details[sid]
				d.Sequence++
				d.Items = append(d.Items, domain.Item{ID: "body", TurnID: "t1", Order: 2, Kind: "assistant", Text: "正在检查工作区。", Status: "running"})
				d.History.Last = 2
				a.model.Details[sid] = d
			},
			trigger: func(a *mobileApp, sid string) {
				d := a.model.Details[sid]
				d.Sequence++
				d.Items[1].Final = true
				d.Items[1].Status = "completed"
				d.Items = append(d.Items, domain.Item{ID: "tool1", TurnID: "t1", Order: 3, ActivityOrder: 3, Kind: "tool", Presentation: "files", Name: "读取 view.go", Status: "running"})
				d.History.Last = 3
				a.model.Details[sid] = d
			},
		},
		{
			name: "running_to_empty_reasoning",
			trigger: func(a *mobileApp, sid string) {
				d := a.model.Details[sid]
				d.Sequence++
				d.Items = append(d.Items, domain.Item{
					ID: "r1", TurnID: "t1", Order: 2, ActivityOrder: 2, Kind: "activity", Presentation: "reasoning",
					Name: "思考摘要", Status: "running",
				})
				d.History.Last = 2
				a.model.Details[sid] = d
			},
		},
		{
			name: "running_to_live_compaction",
			trigger: func(a *mobileApp, sid string) {
				d := a.model.Details[sid]
				d.Sequence++
				d.Items = append(d.Items, domain.Item{
					ID: "cmp1", TurnID: "t1", Order: 2, ActivityOrder: 2, Kind: "activity", Presentation: "compaction",
					Status: "running",
				})
				d.History.Last = 2
				a.model.Details[sid] = d
			},
		},
		{
			name: "empty_reasoning_to_settled_empty_footer",
			setup: func(a *mobileApp, sid string) {
				d := a.model.Details[sid]
				d.Sequence++
				d.Items = append(d.Items, domain.Item{
					ID: "r1", TurnID: "t1", Order: 2, ActivityOrder: 2, Kind: "activity", Presentation: "reasoning",
					Name: "思考摘要", Status: "running",
				})
				d.History.Last = 2
				a.model.Details[sid] = d
			},
			trigger: func(a *mobileApp, sid string) {
				d := a.model.Details[sid]
				d.Sequence++
				d.Items[1].Final = true
				d.Items[1].Status = "completed"
				a.model.Details[sid] = d
			},
		},
	}

	for _, tc := range cases {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/dark=%v", tc.name, dark), func(t *testing.T) {
				a, sid, _ := newMobileIndicatorTestApp(true)
				tester := ui.NewTester(func() {
					a.capturePost()
					bg := style.Hex("#ffffff")
					if dark {
						bg = style.Hex("#111113")
					}
					ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(bg)).Children(func() {
						s := a.session()
						a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
					})
				}, 390, 640)
				tester.SetDark(dark)
				tester.SetScale(scale)
				tester.Frame()
				tester.Advance(400 * time.Millisecond)

				if tc.setup != nil {
					tc.setup(a, sid)
					a.Sync()
					tester.Frame()
					tester.Advance(600 * time.Millisecond)
				}

				beforeDots := detectMobileGreenDots2D(tester.Image(), 0, 390, 0, 640, scale)
				if len(beforeDots) != 1 {
					t.Fatalf("expected 1 green dot before handoff, got %+v", beforeDots)
				}
				baseX, baseY := beforeDots[0].xCenter, beforeDots[0].yCenter

				tc.trigger(a, sid)
				a.Sync()
				tester.Render()

				for f := 0; f <= 18; f++ {
					if f > 0 {
						tester.Advance(frameStep)
					}
					dots := detectMobileGreenDots2D(tester.Image(), 0, 390, 0, 640, scale)
					if len(dots) != 1 {
						t.Fatalf("frame %d (+%dms): expected exactly 1 green dot, got %d (%+v)", f, f*16, len(dots), dots)
					}
					if math.Abs(float64(dots[0].xCenter-baseX)) > 1.0 || math.Abs(float64(dots[0].yCenter-baseY)) > 1.0 {
						t.Fatalf("frame %d (+%dms): green dot shifted during in-place handoff: before=(%.1f,%.1f) now=(%.1f,%.1f)",
							f, f*16, baseX, baseY, dots[0].xCenter, dots[0].yCenter)
					}
				}
			})
		}
	}

	// Verify that when the 200ms running -> folded tool handoff finishes and
	// hands over to captionSized, "1 次工具调用" never flashes (opacity dip).
	t.Run("folded_tool_title_no_post_handoff_flash", func(t *testing.T) {
		a, sid, started := newMobileIndicatorTestApp(true)
		tester := ui.NewTester(func() {
			a.capturePost()
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
				s := a.session()
				a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
			})
		}, 390, 640)
		tester.SetScale(scale)
		tester.Frame()
		tester.Advance(400 * time.Millisecond)

		d := a.model.Details[sid]
		d.Sequence++
		d.Items = append(d.Items, domain.Item{
			ID: "tool1", TurnID: "t1", Order: 2, ActivityOrder: 2, Kind: "tool", Presentation: "files",
			Name: "读取 view.go", Status: "running",
		})
		d.History.Last = 2
		a.model.Details[sid] = d
		a.Sync()
		tester.Frame()

		// No other model updates arrive while the prefix slides into place.
		clockX := func() float32 {
			clock, ok := tester.Find("本轮计时，开始于 " + started.Local().Format("15:04:05"))
			if !ok {
				t.Fatalf("missing elapsed clock during tool handoff: %v", tester.Texts())
			}
			return clock.X
		}
		startX := clockX()
		tester.Advance(100 * time.Millisecond)
		midX := clockX()
		tester.Advance(83 * time.Millisecond)
		endX := clockX()
		if midX <= startX+1 || midX >= endX-1 {
			t.Fatalf("tool title did not progressively push the clock right: %g -> %g -> %g", startX, midX, endX)
		}
		titleRect, ok := tester.Find("1 次工具调用")
		if !ok {
			t.Fatalf("missing 1 次工具调用 heading at handoff end")
		}
		countInk := func(img *image.RGBA, r ui.Rect) int {
			b := img.Bounds()
			x0, x1 := max(b.Min.X, int(r.X*scale)), min(b.Max.X, int((r.X+r.W)*scale))
			y0, y1 := max(b.Min.Y, int(r.Y*scale)), min(b.Max.Y, int((r.Y+r.H)*scale))
			n := 0
			for py := y0; py < y1; py++ {
				for px := x0; px < x1; px++ {
					c := img.RGBAAt(px, py)
					if int(c.R)+int(c.G)+int(c.B) < 3*235 {
						n++
					}
				}
			}
			return n
		}
		baselineInk := countInk(tester.Image(), titleRect)
		if baselineInk < 40 {
			t.Fatalf("expected visible title ink before handoff settle, got %d pixels", baselineInk)
		}
		previousX := endX
		for f := 1; f <= 8; f++ {
			tester.Advance(frameStep)
			x := clockX()
			if x < previousX-1 {
				t.Fatalf("clock reversed during phase change: %g -> %g", previousX, x)
			}
			previousX = x
			curInk := countInk(tester.Image(), titleRect)
			if curInk < baselineInk*7/10 {
				t.Fatalf("post-handoff frame +%d: title flashed/dimmed when handing over to captionSized (baseline=%d now=%d)", f, baselineInk, curInk)
			}
		}
		if previousX <= endX+1 {
			t.Fatalf("delayed phase snapped to its final width at the end of the title reveal: %g -> %g", endX, previousX)
		}
	})
}

func TestMobileToolTitleKeepsInlineGlyphsDuringReveal(t *testing.T) {
	const title = "1 次工具调用"
	for _, fraction := range []float32{0.5, 1} {
		painted := false
		tester := ui.NewTester(func() {
			font := mobileStatusFont(mobileToolTextSize)
			width := mobileSingleLineTextWidth(title, font)
			// The title slides behind a clip. Even near full width a pixel
			// boundary can leave the slot slightly narrower than its contents.
			ui.Column().Style(style.Width(width*fraction-0.25), style.Overflow(style.Clip)).Children(func() {
				mobileInlineText(title, font, width, func(*ui.Painter, ui.Rect, float32) {
					painted = true
				})
			})
		}, 390, 60)
		tester.SetScale(3)
		tester.Frame()
		tester.Image()
		if !painted {
			t.Fatalf("reveal %.0f%%: native line layout replaced the tool title with an ellipsis", fraction*100)
		}
	}
}

func TestExpandedToolProseUsesOneStartTime(t *testing.T) {
	const key = "tools"
	var timeline mobileToolTimeline
	tt := ui.NewTester(func() {
		// A live model update can run between refreshes. Wall time advances
		// between the ownership change and building the disclosure.
		timeline.lastOpen = map[string]bool{key: true}
		timeline.handoff = &mobileProgressHandoff{Group: key, FromKind: conversationui.IndicatorOwnerExpandedTool, FadeAt: ui.Current().Now().Add(-20 * time.Microsecond)}
		timeline.groupRevealProgress(mobileclient.ToolGroup{Key: key}, nil, false, 400)
	}, 390, 640)
	defer tt.Close()
	tt.Frame()
	if timeline.closingProseGroup() == nil {
		t.Fatal("prose and automatic collapse are running on separate clocks")
	}
}

func TestMobileLiveToolDisclosureContinuousGlideNoDeadZone(t *testing.T) {
	const scale = 2
	const frameStep = time.Second/60 + time.Microsecond

	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("expand_collapse_reverse/dark=%v", dark), func(t *testing.T) {
			a, sid, _ := newMobileIndicatorTestApp(true)
			d := a.model.Details[sid]
			d.Sequence = 2
			d.Items = append(d.Items,
				domain.Item{ID: "t1", TurnID: "t1", Order: 2, ActivityOrder: 2, Kind: "tool", Presentation: "files", Name: "读取 a.go", Status: "completed", Final: true},
				domain.Item{ID: "t2", TurnID: "t1", Order: 3, ActivityOrder: 3, Kind: "tool", Presentation: "files", Name: "读取 b.go", Status: "completed", Final: true},
				domain.Item{ID: "t3", TurnID: "t1", Order: 4, ActivityOrder: 4, Kind: "tool", Presentation: "command", Name: "go test ./...", Status: "running"},
			)
			d.History.Last = 4
			a.model.Details[sid] = d

			tester := ui.NewTester(func() {
				bg := style.Hex("#ffffff")
				if dark {
					bg = style.Hex("#111113")
				}
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(bg)).Children(func() {
					s := a.session()
					a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
				})
			}, 390, 640)
			tester.SetDark(dark)
			tester.SetScale(scale)
			tester.Frame()
			tester.Advance(600 * time.Millisecond)

			beforeDots := detectMobileGreenDots2D(tester.Image(), 0, 390, 0, 640, scale)
			if len(beforeDots) != 1 {
				t.Fatalf("expected 1 green dot before expand, got %+v", beforeDots)
			}
			headRect, ok := tester.Find("3 次工具调用")
			if !ok {
				t.Fatalf("missing 3 次工具调用 heading")
			}

			// 1. Expand click: must NEVER hit a 0.25 dead-zone or show 2 dots!
			tester.ClickAt(ui.Point{X: headRect.X + 20, Y: headRect.Y + headRect.H/2})
			tester.Frame()
			prevY := beforeDots[0].yCenter
			for f := 0; f <= 16; f++ {
				if f > 0 {
					tester.Advance(frameStep)
				}
				dots := detectMobileGreenDots2D(tester.Image(), 0, 390, 0, 640, scale)
				if len(dots) != 1 {
					t.Fatalf("expand frame %d (+%dms): expected exactly 1 green dot (no 0.25 dead-zone), got %d (%+v)", f, f*16, len(dots), dots)
				}
				if dots[0].yCenter < prevY-1.0 {
					t.Fatalf("expand frame %d: dot jumped upward (prev=%.1f now=%.1f)", f, prevY, dots[0].yCenter)
				}
				prevY = dots[0].yCenter
			}
			if prevY <= beforeDots[0].yCenter+20 {
				t.Fatalf("expected dot to glide down into trailing status row, start=%.1f end=%.1f", beforeDots[0].yCenter, prevY)
			}

			// 2. Collapse click, then reverse mid-flight at frame 4!
			headRect, _ = tester.Find("3 次工具调用")
			tester.ClickAt(ui.Point{X: headRect.X + 20, Y: headRect.Y + headRect.H/2})
			tester.Frame()
			for f := 0; f <= 18; f++ {
				if f > 0 {
					tester.Advance(frameStep)
				}
				if f == 4 {
					hr, _ := tester.Find("3 次工具调用")
					tester.ClickAt(ui.Point{X: hr.X + 20, Y: hr.Y + hr.H/2})
					tester.Frame()
				}
				dots := detectMobileGreenDots2D(tester.Image(), 0, 390, 0, 640, scale)
				if len(dots) != 1 {
					t.Fatalf("reverse frame %d (+%dms): expected exactly 1 green dot, got %d (%+v)", f, f*16, len(dots), dots)
				}
			}

			// Sample immediately before the trailing row hands the dot back to
			// the heading. A full refresh step can skip the last moving frame.
			tester.Advance(time.Second)
			headRect, _ = tester.Find("3 次工具调用")
			tester.ClickAt(ui.Point{X: headRect.X + 20, Y: headRect.Y + headRect.H/2})
			tester.Render()
			// Advance includes a final 16 ms refresh.
			tester.Advance(mobileToolDisclosureDuration - 16*time.Millisecond - 100*time.Microsecond)
			for range 2 {
				dots := detectMobileGreenDots2D(tester.Image(), 0, 390, 0, 640, scale)
				if len(dots) != 1 || math.Abs(float64(dots[0].yCenter-beforeDots[0].yCenter)) > .75 {
					t.Fatalf("collapse overshot heading at %.2f: %+v", beforeDots[0].yCenter, dots)
				}
				tester.Frame()
			}
		})
	}
}

func TestMobileCrossRowIndicatorGlidesSingleGreenDot(t *testing.T) {
	const scale = 2
	const frameStep = time.Second/60 + time.Microsecond

	cases := []struct {
		name           string
		collapseLatest bool
		setup          func(a *mobileApp, sid string)
		trigger        func(a *mobileApp, sid string)
		minTravelY     float32
	}{
		{
			name:           "folded_tool_to_tall_multiline_prose",
			collapseLatest: true,
			setup: func(a *mobileApp, sid string) {
				d := a.model.Details[sid]
				d.Sequence++
				d.Items = append(d.Items, domain.Item{
					ID: "tool1", TurnID: "t1", Order: 2, ActivityOrder: 2, Kind: "tool", Presentation: "command",
					Name: "go test ./...", Status: "completed", Final: true,
				})
				d.History.Last = 2
				a.model.Details[sid] = d
			},
			trigger: func(a *mobileApp, sid string) {
				d := a.model.Details[sid]
				d.Sequence++
				d.Items = append(d.Items, domain.Item{
					ID: "a1", TurnID: "t1", Order: 3, ActivityOrder: 3, Kind: "assistant",
					Text: strings.Repeat("移动端 375pt 窄屏下多行正文高度轻松超过 160pt，跨行滑移必须从首帧精准起跳。\n\n", 7),
				})
				d.History.Last = 3
				a.model.Details[sid] = d
			},
			minTravelY: 160,
		},
		{
			name:           "expanded_tool_to_prose",
			collapseLatest: false,
			setup: func(a *mobileApp, sid string) {
				d := a.model.Details[sid]
				d.Sequence++
				d.Items = append(d.Items,
					domain.Item{ID: "tool1", TurnID: "t1", Order: 2, ActivityOrder: 2, Kind: "tool", Presentation: "files", Name: "读取 a.go", Status: "completed", Final: true},
					domain.Item{ID: "tool2", TurnID: "t1", Order: 3, ActivityOrder: 3, Kind: "tool", Presentation: "command", Name: "go test", Status: "running"},
				)
				d.History.Last = 3
				a.model.Details[sid] = d
			},
			trigger: func(a *mobileApp, sid string) {
				d := a.model.Details[sid]
				d.Sequence++
				d.Items[2].Status = "completed"
				d.Items[2].Final = true
				d.Items = append(d.Items, domain.Item{
					ID: "a1", TurnID: "t1", Order: 4, ActivityOrder: 4, Kind: "assistant",
					Text: "检查完毕，继续生成说明。",
				})
				d.History.Last = 4
				a.model.Details[sid] = d
			},
		},
		{
			name:           "empty_reasoning_to_final_summary",
			collapseLatest: true,
			setup: func(a *mobileApp, sid string) {
				d := a.model.Details[sid]
				d.Sequence++
				d.Items = append(d.Items, domain.Item{
					ID: "r1", TurnID: "t1", Order: 2, ActivityOrder: 2, Kind: "activity", Presentation: "reasoning",
					Name: "思考摘要", Status: "running",
				})
				d.History.Last = 2
				a.model.Details[sid] = d
			},
			trigger: func(a *mobileApp, sid string) {
				d := a.model.Details[sid]
				d.Sequence++
				d.Items[1].Text = "单包直达的完整思考结论。"
				d.Items[1].Status = "completed"
				d.Items[1].Final = true
				a.model.Details[sid] = d
			},
		},
		{
			name:           "live_compaction_to_footer",
			collapseLatest: true,
			setup: func(a *mobileApp, sid string) {
				d := a.model.Details[sid]
				d.Sequence++
				d.Items = append(d.Items, domain.Item{
					ID: "cmp1", TurnID: "t1", Order: 2, ActivityOrder: 2, Kind: "activity", Presentation: "compaction",
					Status: "running",
				})
				d.History.Last = 2
				a.model.Details[sid] = d
			},
			trigger: func(a *mobileApp, sid string) {
				d := a.model.Details[sid]
				d.Sequence++
				d.Items[1].Status = "completed"
				d.Items[1].Final = true
				d.Items[1].Name = "上下文已压缩"
				a.model.Details[sid] = d
			},
		},
	}

	for _, tc := range cases {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/dark=%v", tc.name, dark), func(t *testing.T) {
				a, sid, _ := newMobileIndicatorTestApp(tc.collapseLatest)
				tester := ui.NewTester(func() {
					a.capturePost()
					bg := style.Hex("#ffffff")
					if dark {
						bg = style.Hex("#111113")
					}
					ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(bg)).Children(func() {
						s := a.session()
						a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
					})
				}, 390, 740)
				tester.SetDark(dark)
				tester.SetScale(scale)
				tester.Frame()
				tester.Advance(400 * time.Millisecond)

				tc.setup(a, sid)
				a.Sync()
				tester.Frame()
				tester.Advance(600 * time.Millisecond)

				beforeDots := detectMobileGreenDots2D(tester.Image(), 0, 390, 0, 740, scale)
				if len(beforeDots) != 1 {
					t.Fatalf("expected 1 green dot before transition, got %+v", beforeDots)
				}
				startY := beforeDots[0].yCenter

				tc.trigger(a, sid)
				a.Sync()
				tester.Render()

				endY := startY
				for f := 0; f <= 18; f++ {
					if f > 0 {
						tester.Advance(frameStep)
					}
					dots := detectMobileGreenDots2D(tester.Image(), 0, 390, 0, 740, scale)
					if len(dots) != 1 {
						t.Fatalf("frame %d (+%dms): expected exactly 1 green dot, got %d (%+v)", f, f*16, len(dots), dots)
					}
					if f == 0 && tc.minTravelY > 0 && math.Abs(float64(dots[0].yCenter-startY)) > 4.0 {
						t.Fatalf("frame 0: tall glide jumped mid-air (startY=%.1f frame0Y=%.1f)", startY, dots[0].yCenter)
					}
					endY = dots[0].yCenter
				}
				if tc.minTravelY > 0 && endY-startY < tc.minTravelY {
					t.Fatalf("expected glide travel >= %.1fpt, got %.1fpt", tc.minTravelY, endY-startY)
				}
			})
		}
	}
}

func TestMobileNarrowScreenDynamicTypePhaseLabelFit(t *testing.T) {
	a, sid, _ := newMobileIndicatorTestApp(true)
	d := a.model.Details[sid]
	d.Sequence = 2
	for i := 0; i < 12; i++ {
		d.Items = append(d.Items, domain.Item{
			ID: fmt.Sprintf("tool-%d", i), TurnID: "t1", Order: int64(2 + i), ActivityOrder: int64(2 + i),
			Kind: "tool", Presentation: "command", Name: fmt.Sprintf("cmd %d", i), Status: "running",
		})
	}
	d.History.Last = 13
	a.model.Details[sid] = d

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 375, 640)
	tester.SetScale(2)
	tester.SetPreferences(ui.Preferences{TextScale: 1.6})
	tester.Frame()
	tester.Advance(600 * time.Millisecond)

	// Under 375pt width + 1.6x Dynamic Type, L2 lossless compact label ("执行中")
	// protects the dot, elapsed clock, and disclosure chevron from clipping.
	if !tester.HasText("执行中") && !tester.HasText("正在执行命令") {
		t.Fatalf("expected phase label visible under 1.6x Dynamic Type, got %v", tester.Texts())
	}
	dots := detectMobileGreenDots2D(tester.Image(), 0, 375, 0, 640, 2)
	if len(dots) != 1 {
		t.Fatalf("expected 1 visible green dot at 375pt + 1.6x Dynamic Type, got %d (%+v)", len(dots), dots)
	}
}

func TestMobileLongToolGroupFastPathCachesDisplayRowsDuringDisclosure(t *testing.T) {
	a, sid, _ := newMobileIndicatorTestApp(true)
	d := a.model.Details[sid]
	d.Sequence = 2
	for i := 0; i < 60; i++ {
		d.Items = append(d.Items, domain.Item{
			ID: fmt.Sprintf("tool-%d", i), TurnID: "t1", Order: int64(2 + i), ActivityOrder: int64(2 + i),
			Kind: "tool", Presentation: "files", Name: fmt.Sprintf("读取 pkg%d/handler.go", i), Status: "running",
		})
	}
	d.History.Last = 61
	a.model.Details[sid] = d

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
			s := a.session()
			a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 640)
	tester.SetScale(2)
	tester.Frame()
	tester.Advance(500 * time.Millisecond)

	headRect, ok := tester.Find("60 次工具调用")
	if !ok {
		t.Fatalf("missing 60 次工具调用 heading")
	}
	tester.ClickAt(ui.Point{X: headRect.X + 20, Y: headRect.Y + headRect.H/2})
	tester.Frame()

	tl := a.toolTimeline(a.session())
	if !tl.motionDisplayValid {
		t.Fatalf("expected motionDisplayValid fast path active during 60-tool disclosure")
	}
	firstSlicePtr := &tl.motionDisplay[0]
	// Frame steps one 16 ms refresh. Advance also adds a refresh, which
	// would sample after the 60-row group has pushed the status offscreen.
	for f := 1; f <= 6; f++ {
		tester.Frame()
		if tl.motionDisplayValid && &tl.motionDisplay[0] != firstSlicePtr {
			t.Fatalf("frame %d: motionDisplay was reallocated instead of updated in place", f)
		}
		dots := detectMobileGreenDots2D(tester.Image(), 0, 390, 0, 640, 2)
		if len(dots) != 1 {
			t.Fatalf("frame %d: expected 1 green dot during 60-tool expand, got %d", f, len(dots))
		}
	}
}

func TestMobileIndicatorFirstFrameAndTravel(t *testing.T) {
	for _, source := range []string{"expanded", "folded", "reasoning", "footer", "reasoningToReply", "firstDelta", "toolFirstDelta", "followTool", "followExpanded", "followReason", "followSecond", "followProse", "compactionSteer", "compactionToThinking", "compactionToFold", "compactionToFooter", "reasoningToSummary", "compactionToNext", "compactionToExpanded", "foldToReason", "foldToCompaction", "foldToNext", "expandedToNext"} {
		t.Run(source, func(t *testing.T) {
			a, sid, _ := newMobileIndicatorTestApp(source != "expanded" && source != "expandedToNext" && source != "followExpanded" && source != "compactionToExpanded")
			d := a.model.Details[sid]
			next := func(it domain.Item) {
				it.TurnID = "t1"
				it.Order = int64(len(d.Items) + 1)
				it.ActivityOrder = it.Order
				d.Items = append(d.Items, it)
			}
			switch source {
			case "foldToReason", "foldToCompaction", "foldToNext", "expandedToNext", "expanded", "folded", "toolFirstDelta", "followTool", "followProse", "followReason", "followExpanded", "followSecond":
				next(domain.Item{ID: "tool", Kind: "tool", Presentation: "command", Name: "go test", Status: "running"})
			case "reasoning", "reasoningToReply", "reasoningToSummary":
				next(domain.Item{ID: "reason", Kind: "activity", Presentation: "reasoning", Status: "running"})
			case "compactionSteer", "compactionToThinking", "compactionToFold", "compactionToFooter", "compactionToExpanded", "compactionToNext":
				next(domain.Item{ID: "compact", Kind: "activity", Presentation: "compaction", Name: "正在压缩上下文", Status: "running"})
			}
			if source == "firstDelta" || source == "toolFirstDelta" {
				next(domain.Item{ID: "a", Kind: "assistant", Status: "running"})
			}
			sync := func() {
				d.Sequence++
				d.History = &domain.HistoryWindow{First: 1, Last: int64(len(d.Items))}
				a.model.Details[sid] = d
				a.Sync()
			}
			sync()
			tt := ui.NewTester(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#ffffff"))).Children(func() {
					a.renderTranscript(nil, a.session(), a.model.Details[sid], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
				})
			}, 394, 700)
			defer tt.Close()
			tt.SetScale(2)
			tt.Frame()
			tt.Advance(time.Second)
			var ys []float32
			sample := func() {
				dots := detectMobileGreenDots2D(tt.Image(), 0, 120, 0, 650, 2)
				if len(dots) != 1 {
					t.Fatalf("wanted one live indicator after %v, got %+v", ys, dots)
				}
				ys = append(ys, dots[0].yCenter)
			}
			sample()
			d.Items = append([]domain.Item(nil), d.Items...)
			switch source {
			case "compactionToThinking", "compactionToFold", "compactionToFooter", "compactionToExpanded", "compactionToNext":
				d.Items[1].Final = true
				d.Items[1].Name = "上下文已压缩"
				d.Items[1].Status = "completed"
				if source == "compactionToThinking" {
					next(domain.Item{ID: "reason", Kind: "activity", Presentation: "reasoning", Name: "思考摘要", Status: "running"})
				} else if source == "compactionToNext" {
					next(domain.Item{ID: "next", Kind: "activity", Presentation: "compaction", Name: "正在压缩上下文", Status: "running"})
				} else if source == "compactionToFold" || source == "compactionToExpanded" {
					next(domain.Item{ID: "tool", Kind: "tool", Presentation: "command", Name: "go test", Status: "running"})
				}
			case "foldToReason", "foldToCompaction", "foldToNext", "expandedToNext":
				// No intermediate footer is mounted when both items arrive together.
				d.Items[1].Final, d.Items[1].Status = true, "completed"
				next(domain.Item{ID: "a", Kind: "assistant", Text: "核对完成。", Final: true})
				switch source {
				case "foldToReason":
					next(domain.Item{ID: "next", Kind: "activity", Presentation: "reasoning", Status: "running"})
				case "foldToCompaction":
					next(domain.Item{ID: "next", Kind: "activity", Presentation: "compaction", Name: "正在压缩上下文", Status: "running"})
				case "foldToNext", "expandedToNext":
					next(domain.Item{ID: "next", Kind: "tool", Presentation: "command", Name: "go build", Status: "running"})
				}
			case "reasoningToSummary":
				d.Items[1].Final = true
				d.Items[1].Status = "completed"
				d.Items[1].Text = "这是结论。"
			case "reasoningToReply":
				d.Items[1].Final = true
				d.Items[1].Status = "completed"
				next(domain.Item{ID: "a", Kind: "assistant", Text: "检查已经完成。"})
			case "firstDelta", "toolFirstDelta":
				d.Items[len(d.Items)-1].Text = "检查已经完成。"
			default:
				now := tt.Now()
				next(domain.Item{ID: "input:remote", Kind: "user", Text: "请把断线恢复也一起检查。", Status: "sent", SentAt: &now, Final: true})
			}
			sync()
			tt.Render()
			sample()
			for frame := range 16 {
				if frame == 3 {
					d.Items = append([]domain.Item(nil), d.Items...)
					switch source {
					case "followTool", "followExpanded":
						next(domain.Item{ID: "next", Kind: "tool", Presentation: "command", Name: "go build", Status: "running"})
					case "followProse":
						next(domain.Item{ID: "next", Kind: "assistant", Text: "收到消息。"})
					case "followReason":
						next(domain.Item{ID: "next", Kind: "activity", Presentation: "reasoning", Status: "running"})
					case "followSecond":
						next(domain.Item{ID: "input:r2", Kind: "user", Text: "再插入。", Status: "sent", Final: true})
					}
					sync()
				}
				tt.Frame()
				sample()
			}
			t.Logf("%s %v", source, ys)
			// A settled compaction merged into the next tool group shares
			// its heading slot. No travel should occur on this path.
			if source == "compactionToFold" || source == "compactionSteer" {
				if source == "compactionToFold" && !tt.HasText("1 次工具调用") {
					t.Fatal("missing folded group")
				}
				for _, y := range ys {
					if math.Abs(float64(y-ys[0])) > 1 {
						t.Fatalf("same-slot indicator drifted: %v", ys)
					}
				}
				return
			}
			distance := ys[len(ys)-1] - ys[0]
			if distance < 18 || math.Abs(float64(ys[1]-ys[0])) > 3 {
				t.Fatalf("incorrect first frame or no travel: %v", ys)
			}
			for i, y := range ys[1:] {
				if y-ys[i] > distance*.34+1 || y < ys[i]-3 {
					t.Fatalf("jump on frame %d: %v", i, ys)
				}
			}
		})
	}
}

func TestMobileToolPhaseAfterHandoff(t *testing.T) {
	phases := []string{"进行中", "正在思考", "正在执行命令", "正在执行工具", "正在压缩上下文"}
	for _, folded := range []bool{true, false} {
		for _, from := range phases {
			for _, phase := range phases {
				if from == phase {
					continue
				}
				t.Run(fmt.Sprintf("folded=%v/%s→%s", folded, from, phase), func(t *testing.T) {
					checkMobileToolPhase(t, folded, from, phase)
				})
			}
		}
	}
}

func checkMobileToolPhase(t *testing.T, folded bool, from, phase string) {
	a, sid, start := newMobileIndicatorTestApp(folded)
	d := a.model.Details[sid]
	d.Items = append(d.Items, domain.Item{ID: "first", TurnID: "t1", Order: 2, ActivityOrder: 2, Kind: "tool", Presentation: "files", Name: "读取文件", Final: true, Status: "completed"})
	d.History.Last = 2
	a.model.Details[sid] = d
	a.Sync()
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(mobilePalette.canvas)).Children(func() {
			a.renderTranscript(nil, a.session(), a.model.Details[sid], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 394, 480)
	defer tt.Close()
	tt.SetScale(2)
	tt.Frame()
	tt.Advance(time.Second)
	// Hydration folds a completed call regardless of the preference.
	// Open the actual group before observing its next live phase.
	timeline := a.toolTimeline(a.session())
	wantOwner := conversationui.IndicatorOwnerFoldedTool
	if !folded {
		wantOwner = conversationui.IndicatorOwnerExpandedTool
		timeline.Toggle(timeline.indicatorState.PrevOwner.Key)
		a.Sync()
		tt.Render()
		tt.Advance(time.Second)
	}
	clock := func() ui.Rect {
		if got := timeline.indicatorState.PrevOwner.Kind; got != wantOwner {
			t.Fatalf("indicator owner %v, want %v", got, wantOwner)
		}
		r, ok := tt.Find("本轮计时，开始于 " + start.Local().Format("15:04:05"))
		if !ok {
			t.Fatalf("lost clock: %v", tt.Texts())
		}
		return r
	}
	clockX := func() float32 { return clock().X }
	advance := func(phase string) {
		d.Items = append([]domain.Item(nil), d.Items...)
		last := &d.Items[len(d.Items)-1]
		last.Status, last.Final = "completed", true
		if last.Presentation == "compaction" {
			last.Name = "上下文已压缩"
		}
		if phase != "进行中" {
			order := int64(len(d.Items) + 1)
			next := domain.Item{ID: fmt.Sprint(order), TurnID: "t1", Order: order, ActivityOrder: order, Kind: "tool", Status: "running"}
			switch phase {
			case "正在思考":
				next.Kind, next.Presentation = "activity", "reasoning"
			case "正在执行命令":
				next.Presentation, next.Name = "command", "go test"
			case "正在执行工具":
				next.Presentation, next.Name = "files", "读取文件"
			case "正在压缩上下文":
				next.Kind, next.Presentation, next.Name = "activity", "compaction", phase
			}
			d.Items = append(d.Items, next)
		}
		d.History = &domain.HistoryWindow{First: 1, Last: int64(len(d.Items))}
		d.Sequence++
		a.model.Details[sid] = d
		a.Sync()
		tt.Render()
	}
	if from != "进行中" {
		advance(from)
		for range 30 {
			tt.Frame()
		}
		tt.Advance(time.Second)
	}
	before := clockX()
	if !tt.HasText(from) || timeline.indicatorState.PrevLabel != from {
		t.Fatalf("expected settled tool phase %q: %v", from, tt.Texts())
	}
	// The command/tool pair shares four glyphs and has equal width. Follow
	// the clock vertically as the expanded group adds a row underneath it.
	ink := func(first, last int) int {
		r, img := clock(), tt.Image()
		left := r.X - mobileToolSummaryGap - 6*mobileToolTextSize
		x := func(i int) int { return int(2 * (left + float32(i)*mobileToolTextSize)) }
		total := 0
		for y := int(2 * r.Y); y < int(2*(r.Y+r.H)); y++ {
			bg := img.RGBAAt(0, y).G
			for i := x(first); i < x(last); i++ {
				total += int(math.Abs(float64(img.RGBAAt(i, y).G) - float64(bg)))
			}
		}
		return total
	}
	sameWidth := len(from) == len(phase)
	var prefix, suffix, minPrefix, minSuffix int
	if sameWidth {
		prefix, suffix = ink(0, 4), ink(4, 6)
		minPrefix, minSuffix = prefix, suffix
	}
	advance(phase)
	fading := false
	var xs []float32
	for range 30 {
		xs = append(xs, clockX())
		if fade := timeline.phaseFade; fade != nil && fade.FromLabel == from && tt.HasText(phase) {
			fading = true
			if sameWidth {
				minPrefix, minSuffix = min(minPrefix, ink(0, 4)), min(minSuffix, ink(4, 6))
			}
		}
		if dots := detectMobileGreenDots2D(tt.Image(), 0, 120, 0, 400, 2); len(dots) != 1 {
			t.Fatalf("expected one green dot, got %v", dots)
		}
		tt.Frame()
	}
	end := clockX()
	if !fading || !tt.HasText(phase) || timeline.indicatorState.PrevLabel != phase || math.Abs(float64(xs[0]-before)) > 1 {
		t.Fatalf("phase replacement fading=%v %v -> %v: %v, %v", fading, before, end, xs, tt.Texts())
	}
	// The standalone Android test binary has no Java Paint host. Still check
	// geometry there, and require both ink checks inside the Android app.
	checkInk := runtime.GOOS != "android" || prefix+suffix > 0
	if sameWidth && checkInk && (prefix == 0 || minPrefix*2 < prefix || minSuffix*2 >= suffix) {
		t.Fatalf("prefix ink %d→%d, suffix ink %d→%d", prefix, minPrefix, suffix, minSuffix)
	}
	mid := 0
	for i, x := range xs {
		if sameWidth && math.Abs(float64(x-before)) > 1 {
			t.Fatalf("equal-width replacement moved clock: %v", xs)
		}
		if i > 0 && math.Abs(float64(x-xs[i-1])) > math.Abs(float64(end-before))*.5+0.5 {
			t.Fatalf("tool caption jumped: %v", xs)
		}
		if x > min(before, end)+1 && x < max(before, end)-1 {
			mid++
		}
	}
	// All fixture captions use full-width Chinese glyphs. Equal
	// widths should still fade, without moving the clock.
	if len(from) != len(phase) && mid < 3 {
		t.Fatalf("tool caption snapped: %v", xs)
	}
}

func TestMobileFullProseSteerKeepsIndicatorAtEnd(t *testing.T) {
	for _, mode := range []string{"remote", "local", "pending", "keyboard"} {
		t.Run(mode, func(t *testing.T) {
			a, sid, _ := newMobileIndicatorTestApp(true)
			d := a.model.Details[sid]
			d.Items = append(d.Items, domain.Item{ID: "body", Kind: "assistant", TurnID: "t1", Order: 2, Text: strings.Repeat("正在核对请求顺序。\n\n", 30), Status: "running"})
			d.History.Last = 2
			a.model.Details[sid] = d
			var editor *mobileDraftEditor
			if mode != "remote" {
				editor = &mobileDraftEditor{model: a.model, target: mobileDraftTarget{key: a.model.DraftKey(), workspace: "w1", session: sid}}
				editor.Sync(a.model, editor.target.key, nil)
			}
			width := float32(390)
			if mode == "keyboard" {
				width = 834
			}
			tt := ui.NewTester(func() {
				a.renderTranscript(nil, a.session(), a.model.Details[sid], true, nil, nil, editor, ui.Element{}, firstSubmissionView{})
			}, width, 540)
			defer tt.Close()
			tt.Advance(time.Second)
			list := a.history[sid]
			if before, _ := list.ScrollEdges(); before <= 0 || !list.FollowingEnd() {
				t.Fatal("expected a full transcript")
			}
			now := tt.Now()
			item := domain.Item{ID: "input:insert", TurnID: "t1", Order: 3, Kind: "user", Text: "先说怎么修。", Status: "sent", SentAt: &now, Final: true}
			if editor != nil {
				editor.sendScroll.begin("insert", a.model.ConversationGeneration(), ui.Rect{X: 24, Y: 530, W: 300, H: 40}, true, false)
			}
			if mode == "keyboard" {
				editor.sendScroll.keyboardComposer = true
			}
			indicator := func(frame int) float32 {
				t.Helper()
				dots := detectMobileGreenDots2D(tt.Image(), 0, width/2, 0, 540, 1)
				if len(dots) != 1 {
					t.Fatalf("frame %d: expected one live indicator, got %v", frame, dots)
				}
				return dots[0].yCenter
			}
			pin := indicator(-1)
			for f := range 70 {
				if f == 0 && mode == "pending" {
					pending := item
					pending.Status = "dispatching"
					editor.sendScroll.setProvisional(&pending, a.model.ConversationGeneration())
					a.model.Pending["insert"] = domain.Submission{OperationID: "insert", SessionID: sid, WorkspaceID: "w1", Text: item.Text}
					a.Sync()
				}
				if f == 9 {
					delete(a.model.Pending, "insert")
					d.Items = append(d.Items, item)
					if mode == "keyboard" {
						d.Items = append(d.Items, domain.Item{ID: "next", TurnID: "t1", Order: 4, Kind: "assistant", Text: "我先给出修改建议。", Status: "running"})
						d.History.Last++
					}
					d.Sequence++
					d.History.Last++
					a.model.Details[sid] = d
					a.Sync()
				}
				tt.Frame()
				if y := indicator(f); math.Abs(float64(y-pin)) > 1 {
					t.Fatalf("frame %d: indicator moved %.2f → %.2f", f, pin, y)
				}
			}
			if !tt.HasText(item.Text) || !list.AtEnd() {
				t.Fatal("steer did not settle at the end")
			}
		})
	}
}

func TestMobileFoldedToolKeepsIndicatorAcrossBackgroundHandoff(t *testing.T) {
	a, sid, start := newMobileIndicatorTestApp(true)
	d := a.model.Details[sid]
	d.Items = append(d.Items,
		domain.Item{ID: "first", TurnID: "t1", Order: 2, ActivityOrder: 2, Kind: "tool", Status: "completed", Final: true},
		domain.Item{ID: "last", TurnID: "t1", Order: 3, ActivityOrder: 3, Kind: "tool", Presentation: "command", Status: "running"},
	)
	d.History = &domain.HistoryWindow{First: 1, Last: 3, Groups: []domain.HistoryToolGroup{
		{ID: "first", TurnID: "t1", First: 2, Last: 3, Count: 2},
	}}
	a.model.Details[sid] = d
	a.Sync()
	tt := ui.NewTester(func() {
		a.capturePost()
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(mobilePalette.canvas)).Children(func() {
			a.renderTranscript(nil, a.session(), a.model.Details[sid], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
		})
	}, 390, 320)
	defer tt.Close()
	tt.SetScale(2)
	tt.Frame()
	tt.Advance(time.Second)
	check := func(phase string) {
		t.Helper()
		d.Sequence++
		a.model.Details[sid] = d
		a.Sync()
		tt.Render()
		for frame := 0; frame < 60; frame++ {
			tt.Frame()
			title, found := tt.Find("2 次工具调用")
			clock, timed := tt.Find("本轮计时，开始于 " + start.Local().Format("15:04:05"))
			dots := detectMobileGreenDots2D(tt.Image(), 0, 390, 0, 320, 2)
			if !found || !timed || len(dots) != 1 || dots[0].yCenter < title.Y || dots[0].yCenter > title.Y+title.H ||
				clock.Y >= title.Y+title.H || clock.Y+clock.H <= title.Y {
				t.Fatalf("%s frame %d: title=%v dots=%v clock=%v texts=%v", phase, frame, title, dots, clock, tt.Texts())
			}
		}
		if !tt.HasText(phase) {
			t.Fatalf("missing %s: %v", phase, tt.Texts())
		}
	}
	check("正在执行命令")
	d.Items = append(d.Items, domain.Item{ID: "thinking", TurnID: "t1", Order: 4, ActivityOrder: 4, Kind: "activity", Presentation: "reasoning"})
	d.History.Last = 4
	check("正在思考")
	d.Works = []domain.WorkActivity{{ID: "task", TurnID: "t1", Kind: "background", SourceItemID: "last"}}
	check("正在思考")
	d.Items = append([]domain.Item(nil), d.Items...)
	d.Items[3].Final = true
	check("进行中")
}
