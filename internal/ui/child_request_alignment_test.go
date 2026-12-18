package ui

import (
	"fmt"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"math"
	"shioji/internal/domain"
	"testing"
	"time"
)

// Check visible pixels rather than equal SVG viewBoxes or layout box centers.
func TestChildDetailStatusIconAlignsToItsCaptionInk(t *testing.T) {
	cases := []struct{ state, kind, label string }{{"running", "questions", "等待回答"}, {"running", "approval", "等待授权"}, {"running", "", "进行中"}, {"completed", "", "已完成"}, {"unknown", "", "状态未知"}}
	for _, dark := range []bool{false, true} {
		for _, scale := range []float32{1, 2} {
			for _, tc := range cases {
				t.Run(fmt.Sprintf("dark=%v/scale=%g/%s", dark, scale, tc.label), func(t *testing.T) {
					v, ui := childRequestsFixture(t)
					ui.SetDark(dark)
					ui.SetScale(scale)
					ui.SetPreferences(n.Preferences{ReduceMotion: true})
					d := v.Model.Details["s"]
					d.Works[0].State = tc.state
					if tc.kind == "" {
						d.Requests = nil
					} else {
						d.Requests[0].Kind = tc.kind
					}
					v.Model.Details["s"] = d
					v.Sync()
					ui.Frame()
					ui.Advance(time.Second)
					if err := ui.Click("查看子 Agent：检查边界条件"); err != nil {
						t.Fatal(err)
					}
					ui.Advance(time.Second)
					caption, ok := ui.Find(tc.label)
					if !ok {
						t.Fatal("missing status caption", ui.Texts())
					}
					icon := n.Rect{X: caption.X - 22, Y: caption.Y, W: 16, H: 20}
					im := ui.Image()
					bg := im.RGBAAt(int((caption.X-24)*scale), int((caption.Y+1)*scale))
					mark := sidebarInkBounds(t, im, icon, scale, bg)
					text := sidebarInkBounds(t, im, caption, scale, bg)
					if delta := float64(mark.Min.Y+mark.Max.Y-text.Min.Y-text.Max.Y) / (2 * float64(scale)); math.Abs(delta) > 1 {
						t.Fatal("status glyph is offset from its caption", delta, mark, text)
					}
					width, height := float32(mark.Dx())/scale, float32(mark.Dy())/scale
					switch {
					case tc.state == "completed":
						if width < 8 || width > 10 || height < 6 || height > 8 {
							t.Errorf("completion check ink %g × %g DIP", width, height)
						}
					case tc.kind != "":
						if width > 11 || height > 11 {
							t.Errorf("request marker too large: %g × %g DIP", width, height)
						}
					default:
						if width > 7 || height > 7 {
							t.Errorf("status dot too large: %g × %g DIP", width, height)
						}
					}
				})
			}
		}
	}
}
func absChannel(a, b uint8) int {
	d := int(a) - int(b)
	if d < 0 {
		return -d
	}
	return d
}

func TestChildWorkListMarkerAlignsToFirstLineInk(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, name := range []string{"HHH", "国国国", "国 H 国", "国\n第二行"} {
			t.Run(fmt.Sprintf("dark=%v/%s", dark, name), func(t *testing.T) {
				v, ui := childRequestsFixture(t)
				ui.SetDark(dark)
				ui.SetPreferences(n.Preferences{ReduceMotion: true})
				d := v.Model.Details["s"]
				d.Works[0].Title = name
				v.Model.Details["s"] = d
				v.Sync()
				ui.Frame()
				ui.Advance(time.Second)
				row, ok := ui.Find("查看子 Agent：" + name)
				if !ok {
					t.Fatal("missing work row")
				}
				// The marker and title share the first 20px reading line of this two-line row.
				im := ui.Image()
				bg := im.RGBAAt(int(row.X+1), int(row.Y+1))
				center := func(x, w float32) float64 {
					top, bottom := im.Bounds().Max.Y, -1
					for y := int(row.Y + 8); y < int(row.Y+28); y++ {
						for xx := int(x); xx < int(x+w); xx++ {
							p := im.RGBAAt(xx, y)
							if max(absChannel(p.R, bg.R), absChannel(p.G, bg.G), absChannel(p.B, bg.B)) > 30 {
								top = min(top, y)
								bottom = max(bottom, y)
							}
						}
					}
					if bottom < 0 {
						t.Fatal("missing first-line ink")
					}
					return float64(top+bottom) / 2
				}
				if delta := center(row.X+6, 16) - center(row.X+30, 23); math.Abs(delta) > 1 {
					t.Fatal("work marker is offset from first title line", delta)
				}
			})
		}
	}
}

func TestChildWorkStatusKeepsOneColumnAcrossStates(t *testing.T) {
	v, _ := childRequestsFixture(t)
	states := []string{"running", "waiting", "completed", "unknown"}
	var expected float32
	for i, state := range states {
		w := v.Model.Details["s"].Works[0]
		w.State = state
		d := v.Model.Details["s"]
		if state != "waiting" {
			d.Requests = nil
		}
		v.Model.Details["s"] = d
		if state == "waiting" {
			d.Requests = []domain.PendingRequest{{WorkID: w.ID, State: "pending", Kind: "questions"}}
			v.Model.Details["s"] = d
		}
		ui := n.NewTester(func() {
			c := n.Current()
			theme := c.Theme()
			n.Row().Style(s.Padding(20), s.Gap(6), s.Align(s.Baseline)).Children(func() {
				v.workStatus(theme, w, "国", n.Font{Family: theme.Font, Size: 11, Weight: 400})
				n.Text("国").Style(s.FontSize(11), s.FixedLineHeight(20)).Label("状态文字")
			})
		}, 200, 80)
		text, _ := ui.Find("状态文字")
		if i == 0 {
			expected = text.X
		} else if text.X != expected {
			t.Fatal("status shape changes move the adjacent text column", state, expected, text.X)
		}
	}
}

func TestInspectorCompletedMarksMatchAcrossLists(t *testing.T) {
	for _, dark := range []bool{false, true} {
		v, ui := sessionWorkFixture(t)
		ui.SetDark(dark)
		const scale = 2
		ui.SetScale(scale)
		if dark {
			v.Model.Preferences.Appearance = "dark"
		} else {
			v.Model.Preferences.Appearance = "light"
		}
		d := v.Model.Details["s"]
		d.Works[1].State = "completed"
		d.Works[1].Revision++
		d.Plan.Steps = []domain.PlanStep{{Text: "检查 SSH 连接", Status: "completed"}}
		v.Model.Details["s"] = d
		v.Sync()
		ui.Advance(time.Second)
		for _, tc := range []struct {
			tab, label string
			inset      float32
		}{{"后台任务", "查看后台任务：运行回归测试", 6}, {"Todo", "已完成：检查 SSH 连接", 12}} {
			if err := ui.Click(tc.tab); err != nil {
				t.Fatal(err)
			}
			ui.MoveTo(n.Point{X: 600, Y: 350})
			ui.Advance(time.Second)
			row, ok := ui.Find(tc.label)
			if !ok {
				t.Fatal("missing", tc.label)
			}
			im := ui.Image()
			bg := im.RGBAAt(int((row.X+1)*scale), int((row.Y+1)*scale))
			slot := n.Rect{X: row.X + tc.inset, Y: row.Y + 8, W: 16, H: 20}
			mark := sidebarInkBounds(t, im, slot, scale, bg)
			title := sidebarInkBounds(t, im, n.Rect{X: slot.X + 24, Y: slot.Y, W: 55, H: 20}, scale, bg)
			dx := float32(mark.Min.X+mark.Max.X)/(2*scale) - (slot.X + slot.W/2)
			dy := float32(mark.Min.Y+mark.Max.Y-title.Min.Y-title.Max.Y) / (2 * scale)
			if mark.Dx() > 10*scale || mark.Dy() > 8*scale || math.Abs(float64(dx)) > 1 || math.Abs(float64(dy)) > 1 {
				t.Errorf("%s dark=%t: check %v, offset (%g,%g) DIP", tc.tab, dark, mark, dx, dy)
			}
		}
		ui.Close()
	}
}
