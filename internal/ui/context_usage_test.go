package ui

import (
	"bytes"
	"fmt"
	n "github.com/egoist/mygo/ui"
	"image"
	"math"
	"shioji/internal/domain"
	"testing"
	"time"
)

func contextReport(meterUsed, meterLimit int64) *domain.ContextUsage {
	return &domain.ContextUsage{TurnID: "turn", UsedTokens: &meterUsed, LimitTokens: &meterLimit, UpdatedAt: time.Now()}
}
func contextPixels(ui *n.Tester, r n.Rect) []byte {
	im := ui.Image()
	var out []byte
	b := image.Rect(int(r.X), int(r.Y), int(r.X+r.W), int(r.Y+r.H)).Intersect(im.Bounds())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			p := im.RGBAAt(x, y)
			out = append(out, p.R, p.G, p.B)
		}
	}
	return out
}

func hoverContextMeter(t *testing.T, ui *n.Tester) {
	t.Helper()
	ui.MoveTo(n.Point{X: 0, Y: 0})
	ui.Advance(400 * time.Millisecond)
	meter, ok := ui.Find("上下文用量")
	if !ok {
		t.Fatal("context meter missing")
	}
	ui.MoveTo(n.Point{X: meter.X + meter.W/2, Y: meter.Y + meter.H/2})
}

func TestContextDetailsFollowHoverWithoutTakingComposerFocus(t *testing.T) {
	m := layoutModel()
	m.Snapshot.Sessions[0].ContextUsage = contextReport(7000, 100000)
	ui := n.NewTester(New(m, nil, "").View, 1240, 820)
	ui.Click("消息输入")
	ui.Type("keep draft")
	meter, _ := ui.Find("上下文用量")
	model, _ := ui.Find("运行配置")
	if meter.X+meter.W > model.X || model.X-(meter.X+meter.W) != 6 {
		t.Fatal("context ring must precede model with the shared gap", meter, model)
	}
	ui.MoveTo(n.Point{X: meter.X + meter.W/2, Y: meter.Y + meter.H/2})
	ui.Advance(200 * time.Millisecond)
	panel, ok := ui.Find("上下文详情")
	if !ok {
		t.Fatal("hover did not reveal context details")
	}
	if !ui.Focused("消息输入") {
		t.Fatal("hover stole composer focus")
	}
	ui.MoveTo(n.Point{X: meter.X + meter.W/2, Y: meter.Y - 3})
	ui.Advance(40 * time.Millisecond)
	ui.MoveTo(n.Point{X: panel.X + panel.W/2, Y: panel.Y + panel.H/2})
	ui.Advance(300 * time.Millisecond)
	if _, ok := ui.Find("上下文详情"); !ok {
		t.Fatal("details closed while crossing the gap into the panel")
	}
	ui.MoveTo(n.Point{X: 0, Y: 0})
	ui.Advance(400 * time.Millisecond)
	if _, ok := ui.Find("上下文详情"); ok {
		t.Fatal("details remained pinned after pointer left")
	}
	if !ui.Focused("消息输入") || m.Drafts[m.DraftKey()] != "keep draft" {
		t.Fatal("hover changed focus or draft")
	}
}

func TestContextMeterUpdatesWithoutMovingComposerOrLosingDraft(t *testing.T) {
	for _, width := range []int{1240, 850} {
		for _, dark := range []bool{false, true} {
			m := layoutModel()
			m.Snapshot.Sessions[0].ContextUsage = contextReport(25000, 100000)
			v := New(m, nil, "")
			ui := n.NewTester(v.View, float32(width), 820)
			ui.SetDark(dark)
			v.Sync()
			ui.Advance(time.Second)
			if _, ok := ui.Find("上下文用量"); !ok {
				t.Fatal("context meter missing")
			}
			ui.Click("消息输入")
			ui.Type("keep draft")
			ui.Advance(time.Second)
			dock, _ := ui.Find("消息编辑器")
			meter, _ := ui.Find("上下文用量")
			ring, ok := ui.Find("上下文圆环")
			if !ok {
				t.Fatal("context ring missing")
			}
			before := contextPixels(ui, ring)
			m.Snapshot.Sessions[0].ContextUsage = contextReport(75000, 100000)
			v.Sync()
			ui.Render()
			first := contextPixels(ui, ring)
			ui.Advance(200 * time.Millisecond)
			middle := contextPixels(ui, ring)
			ui.Advance(time.Second)
			last := contextPixels(ui, ring)
			if !bytes.Equal(before, first) || bytes.Equal(first, middle) || bytes.Equal(middle, last) {
				t.Fatal("context ring skipped interpolation", width, dark)
			}
			end, _ := ui.Find("消息编辑器")
			after, _ := ui.Find("上下文用量")
			if dock != end || meter != after || !ui.Focused("消息输入") || m.Drafts[m.DraftKey()] != "keep draft" {
				t.Fatal("usage update moved composer or stole draft/focus")
			}
			hoverContextMeter(t, ui)
			ui.Advance(40 * time.Millisecond)
			entering, _ := ui.Find("上下文详情")
			ui.Advance(200 * time.Millisecond)
			settled, _ := ui.Find("上下文详情")
			if entering.W >= settled.W || settled.Y+settled.H > meter.Y+1 {
				t.Fatal("context popover did not expand above its trigger", entering, settled, meter)
			}
			if settled.X+settled.W > meter.X+meter.W+1 {
				t.Fatal("context popover escaped the composer instead of aligning to its trigger", settled, meter)
			}
			for _, text := range []string{"已用", "剩余", "上限", "75,000", "25,000", "100,000"} {
				if _, ok := ui.Find(text); !ok {
					t.Fatal("missing context detail", text, ui.Texts())
				}
			}
		}
	}
}

func TestContextMeterKeepsUnknownValuesAndStopsCompactingOnTurnEnd(t *testing.T) {
	m := layoutModel()
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1240, 820)
	ui.Advance(time.Second)
	if _, ok := ui.Find("上下文用量"); !ok {
		t.Fatal("unknown context meter missing")
	}
	hoverContextMeter(t, ui)
	ui.Advance(time.Second)
	if _, ok := ui.Find("尚未报告上下文用量"); !ok {
		t.Fatal("unknown context presented as zero", ui.Texts())
	}
	m.Snapshot.Sessions[0].Status = "running"
	d := m.Details["s"]
	d.Turns = []domain.Turn{{ID: "turn", Status: "running"}}
	d.Items = append(d.Items, domain.Item{ID: "compact", TurnID: "turn", Kind: "activity", Presentation: "compaction", Status: "running"})
	m.Details["s"] = d
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if _, ok := ui.Find("压缩中"); !ok {
		t.Fatal("active compaction not reflected in composer")
	}
	dock, _ := ui.Find("消息编辑器")
	d.Turns[0].Status = "interrupted"
	m.Details["s"] = d
	m.Snapshot.Sessions[0].Status = "interrupted"
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if _, ok := ui.Find("压缩中"); ok {
		t.Fatal("ended turn left compaction spinner running")
	}
	end, _ := ui.Find("消息编辑器")
	if dock != end {
		t.Fatal("compaction status moved composer")
	}
	m.Snapshot.Sessions[0].ContextUsage = contextReport(25000, 100000)
	m.Snapshot.Sessions[0].ContextUsage.LimitTokens = nil
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if _, ok := ui.Find("上限未知"); !ok {
		t.Fatal("unknown limit invented a percentage", ui.Texts())
	}
}

func TestOpenContextPopoverKeepsItsHeightDuringCompactionAndUnknownUpdates(t *testing.T) {
	m := layoutModel()
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1240, 820)
	hoverContextMeter(t, ui)
	ui.Advance(time.Second)
	before, _ := ui.Find("上下文详情")
	m.Snapshot.Sessions[0].ContextUsage = contextReport(25000, 100000)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	known, _ := ui.Find("上下文详情")
	if before.H != known.H {
		t.Fatal("new context data jumped open popover height", before, known)
	}
	m.Snapshot.Sessions[0].Status = "running"
	d := m.Details["s"]
	d.Turns = []domain.Turn{{ID: "turn", Status: "running"}}
	d.Items = append(d.Items, domain.Item{ID: "compact", TurnID: "turn", Kind: "activity", Presentation: "compaction", Status: "running"})
	m.Details["s"] = d
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	active, _ := ui.Find("上下文详情")
	if known.H != active.H {
		t.Fatal("compaction state jumped open popover height", known, active)
	}
}

func TestWorkspaceContextActivityDoesNotStartCompactionSpinner(t *testing.T) {
	m := layoutModel()
	m.Snapshot.Sessions[0].Status = "running"
	d := m.Details["s"]
	d.Turns = []domain.Turn{{ID: "turn", Status: "running"}}
	d.Items = append(d.Items, domain.Item{ID: "hook", TurnID: "turn", Kind: "activity", Presentation: "context", Status: "running", Name: "已补充工作区上下文"})
	m.Details["s"] = d
	ui := n.NewTester(New(m, nil, "").View, 1240, 820)
	ui.Advance(time.Second)
	if _, ok := ui.Find("压缩中"); ok {
		t.Fatal("workspace context activity was treated as compaction")
	}
}

func TestContextRingStaysCompactAcrossStates(t *testing.T) {
	for _, width := range []int{850, 1240} {
		m := layoutModel()
		v := New(m, nil, "")
		ui := n.NewTester(v.View, float32(width), 820)
		var previousRing, previousSend n.Rect
		for i, label := range []string{"—", "7%", "100%", "压缩中"} {
			if i == 1 {
				m.Snapshot.Sessions[0].ContextUsage = contextReport(7000, 100000)
			}
			if i == 2 {
				m.Snapshot.Sessions[0].ContextUsage = contextReport(100000, 100000)
			}
			if i == 3 {
				m.Snapshot.Sessions[0].Status = "running"
				d := m.Details["s"]
				d.Turns = []domain.Turn{{ID: "turn", Status: "running"}}
				d.Items = append(d.Items, domain.Item{ID: "compact", TurnID: "turn", Kind: "activity", Presentation: "compaction", Status: "running"})
				m.Details["s"] = d
			}
			v.Sync()
			ui.Frame()
			ui.MoveTo(n.Point{X: 0, Y: 0})
			ui.Advance(time.Second)
			if _, ok := ui.Find(label); ok {
				t.Fatal("context label is exposed outside details", label)
			}
			send, ok := ui.Find("发送")
			if !ok {
				send, ok = ui.Find("停止当前轮")
			}
			if !ok {
				t.Fatal("primary send/stop button missing")
			}
			ring, _ := ui.Find("上下文圆环")
			trigger, _ := ui.Find("上下文用量")
			if trigger.W < 28 || trigger.H != 28 || ring.W != 16 {
				t.Fatal("context trigger geometry broke", trigger, ring)
			}
			if i > 0 && send != previousSend {
				t.Fatal("state change moved send button", label, send)
			}
			previousRing, previousSend = ring, send
			_ = previousRing
			model, _ := ui.Find("运行配置")
			if model.X-(trigger.X+trigger.W) != 6 || send.X-(model.X+model.W) != 6 {
				t.Fatal("context/model/send spacing differs", width, trigger, model, send)
			}
			hoverContextMeter(t, ui)
			ui.Advance(time.Second)
			if _, ok := ui.Find(label); !ok {
				t.Fatal("context details lost their state", label)
			}
			ui.Key(0, n.KeyEscape)
			ui.Advance(time.Second)
		}
	}
}

// Catch the ring using different font metrics from the neighboring run control,
// or painting an oversized glyph inside an otherwise compact trigger.
func TestContextRingInkAlignsWithRunControl(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, model := range []string{"gpt-6.1-sol", "中文模型"} {
			t.Run(fmt.Sprintf("%v/%s", dark, model), func(t *testing.T) {
				m := layoutModel()
				m.Snapshot.Sessions[0].ContextUsage = contextReport(100, 100)
				m.Readiness.Models = []domain.Model{{ID: model, Default: true}}
				m.Snapshot.Sessions[0].Config = domain.RunConfig{Model: model, Effort: "medium"}
				ui := n.NewTester(New(m, nil, "").View, 1240, 820)
				ui.SetDark(dark)
				ui.Advance(time.Second)
				ring, _ := ui.Find("上下文圆环")
				run, _ := ui.Find("运行配置")
				ink := func(r n.Rect) image.Rectangle {
					im := ui.Image()
					bg := im.RGBAAt(int(r.X), int(r.Y))
					bounds := image.Rectangle{}
					for y := int(r.Y); y < int(r.Y+r.H); y++ {
						for x := int(r.X); x < int(r.X+r.W); x++ {
							p := im.RGBAAt(x, y)
							if math.Abs(float64(int(p.R)-int(bg.R))) > 40 {
								bounds = bounds.Union(image.Rect(x, y, x+1, y+1))
							}
						}
					}
					if bounds.Empty() {
						t.Fatal("missing painted glyph", r)
					}
					return bounds
				}
				r := ink(ring)
				icon := ink(n.Rect{X: run.X + 6, Y: run.Y, W: 20, H: run.H})
				// A 14 DIP circle can cover 15 raster pixels at fractional origins.
				if r.Dx() > 15 || r.Dy() > 15 {
					t.Errorf("context ring is oversized: %v", r.Size())
				}
				if math.Abs(float64(r.Min.Y+r.Max.Y-icon.Min.Y-icon.Max.Y)/2) > 1 {
					t.Errorf("ring and run glyph have different visual centers: ring=%v run=%v", r, icon)
				}
			})
		}
	}
}

func TestContextHoverCardDoesNotOpenOrFlickerRunMenuWhileRunMenuIsOpen(t *testing.T) {
	m := layoutModel()
	m.Snapshot.Sessions[0].ContextUsage = contextReport(12000, 128000)
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1240, 820)
	v.Sync()
	ui.Advance(time.Second)

	if err := ui.Click("运行配置"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(400 * time.Millisecond)
	menuBefore, ok := ui.Find("运行配置菜单")
	if !ok {
		t.Fatal("run menu did not open")
	}

	// Hovering the context meter while the run menu is open must not open the
	// context hover card behind it or re-mount / flicker the run menu.
	meter, ok := ui.Find("上下文用量")
	if !ok {
		t.Fatal("missing context meter")
	}
	ui.MoveTo(n.Point{X: meter.X + meter.W/2, Y: meter.Y + meter.H/2})
	ui.Advance(30 * time.Millisecond)
	if _, found := ui.Find("上下文详情"); found {
		t.Fatal("context hover card opened while run menu was open")
	}
	menuMid, ok := ui.Find("运行配置菜单")
	if !ok || menuMid != menuBefore {
		t.Fatalf("run menu flickered or shifted while hovering context meter: before=%+v mid=%+v ok=%v", menuBefore, menuMid, ok)
	}
	ui.Advance(300 * time.Millisecond)
	if _, found := ui.Find("上下文详情"); found {
		t.Fatal("context hover card appeared after dwell while run menu remained open")
	}

	// Once the run menu closes and the pointer re-enters, context details work normally.
	ui.Key(0, n.KeyEscape)
	ui.Advance(300 * time.Millisecond)
	ui.MoveTo(n.Point{X: 10, Y: 10})
	ui.Advance(50 * time.Millisecond)
	ui.MoveTo(n.Point{X: meter.X + meter.W/2, Y: meter.Y + meter.H/2})
	ui.Advance(200 * time.Millisecond)
	if _, found := ui.Find("上下文详情"); !found {
		t.Fatal("context hover card did not reopen after run menu closed")
	}
}
