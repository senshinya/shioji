package ui

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
)

func commandMotionFixture(t *testing.T, dark, reduce bool) (*View, *n.Tester, func(func(*[]domain.Item))) {
	t.Helper()
	v := New(layoutModel(), nil, "")
	itemsSig := n.NewSignalFunc([]domain.Item{{ID: "first", Kind: "tool", Presentation: "command", Name: "first command", Text: strings.Repeat("retained command output\n", 10), Status: "completed", Final: true}}, func(_, _ []domain.Item) bool { return false })
	latest := ""
	syncOutputs := func(items []domain.Item) {
		ids := make([]string, 0, len(items))
		for _, item := range items {
			ids = append(ids, item.ID)
		}
		v.syncCommandOutputs(ids, &latest, "")
	}
	syncOutputs(itemsSig.Peek())
	ui := n.NewTester(func() {
		c := n.Current()
		n.WatchFunc(itemsSig.Get, func(items, _ []domain.Item) {
			syncOutputs(items)
		}, func(_, _ []domain.Item) bool { return false })
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Gap(8), s.Background(s.Palette.Background)).Children(func() {
			n.For(func() []string {
				items := itemsSig.Get()
				ids := make([]string, len(items))
				for i, item := range items {
					ids[i] = item.ID
				}
				return ids
			}, func(id string) string { return id }, func(id string) {
				n.Column().Key(id).Style(s.Width(s.Fill), s.Gap(8)).Label(id + " block").Children(func() {
					n.DynamicOn(func() string {
						for _, item := range itemsSig.Get() {
							if item.ID == id {
								return fmt.Sprintf("%s:%d:%s:%v", item.Text, len(item.Parts), item.Status, item.Final)
							}
						}
						return ""
					}, func(_ string) {
						for _, item := range itemsSig.Peek() {
							if item.ID == id {
								v.item(c.Theme(), item)
								return
							}
						}
					})
				})
			})
			n.Text("following content")
		})
	}, 620, 400)
	ui.SetDark(dark)
	ui.SetPreferences(n.Preferences{ReduceMotion: reduce})
	ui.Advance(time.Second)
	ui.Click("first command")
	ui.Advance(time.Second)
	update := func(fn func(*[]domain.Item)) {
		next := append([]domain.Item(nil), itemsSig.Peek()...)
		fn(&next)
		itemsSig.Set(next)
	}
	return v, ui, update
}
func TestCommandOutputCollapseRetainsHeightUntilAnimationEnds(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, automatic := range []bool{false, true} {
			t.Run(fmt.Sprintf("dark=%v/automatic=%v", dark, automatic), func(t *testing.T) {
				_, ui, update := commandMotionFixture(t, dark, false)
				before, _ := ui.Find("first block")
				if automatic {
					update(func(items *[]domain.Item) {
						*items = append(*items, domain.Item{ID: "next", Kind: "tool", Presentation: "command", Name: "next command", Status: "running"})
					})
					ui.Render()
				} else if err := ui.Click("first command"); err != nil {
					t.Fatal(err)
				}
				start, _ := ui.Find("first block")
				if math.Abs(float64(start.H-before.H)) > .5 {
					t.Errorf("collapse removed layout immediately: %.1f -> %.1f", before.H, start.H)
				}
				ui.Advance(44 * time.Millisecond)
				middle, _ := ui.Find("first block")
				saveNativeSkillImage(t, ui, fmt.Sprintf("command-close-%v-%v.png", dark, automatic))
				if middle.H <= 20 || middle.H >= before.H || toolLabelContrast(ui.Image(), n.Rect{X: before.X + 10, Y: before.Y + 28, W: 200, H: 20}, dark) < 50 {
					t.Error("collapse has no retained intermediate output", before, middle)
				}
				// Reversing via Click advances one 16ms frame before firing; verify
				// continuity without jumping to open/closed and upward growth next frame.
				at, _ := ui.Find("first block")
				if err := ui.Click("first command"); err != nil {
					t.Fatal(err)
				}
				reversed, _ := ui.Find("first block")
				if reversed.H <= 20.5 || reversed.H > at.H+.5 || at.H-reversed.H > 25 {
					t.Error("rapid reversal jumped", at, reversed)
				}
				ui.Frame()
				reopening, _ := ui.Find("first block")
				if reopening.H <= reversed.H+.5 {
					t.Error("reversal did not resume opening from current height", reversed, reopening)
				}
				ui.Advance(time.Second)
				opened, _ := ui.Find("first block")
				if math.Abs(float64(opened.H-before.H)) > .5 {
					t.Error("reopening lost original output height", before, opened)
				}
				ui.Click("first command")
				ui.Advance(time.Second)
				closed, _ := ui.Find("first block")
				if closed.H > 20.5 || ui.HasText("retained command output") {
					t.Error("closed output still occupies layout or remains mounted", closed)
				}
			})
		}
	}
}
func TestCommandOutputCollapseHonorsReducedMotion(t *testing.T) {
	_, ui, _ := commandMotionFixture(t, false, true)
	ui.Click("first command")
	ui.Frame()
	closed, _ := ui.Find("first block")
	if closed.H > 20.5 || ui.HasText("retained command output") {
		t.Fatal("reduced motion waits for collapse", closed)
	}
}
func TestChildCommandOutputCollapseMovesFollowingMessageContinuously(t *testing.T) {
	for _, automatic := range []bool{false, true} {
		t.Run(fmt.Sprint(automatic), func(t *testing.T) {
			v, ui := sessionWorkFixture(t)
			key := v.Model.WorkKey("s", "agent-a")
			d := v.Model.WorkDetails[key]
			d.Items = []domain.WorkItem{{Item: domain.Item{ID: "child-command", Kind: "tool", Presentation: "command", Name: "child command", Text: strings.Repeat("retained child output\n", 4), Final: true}}, {Item: domain.Item{ID: "after", Kind: "assistant", Text: "after child output", Final: true}}}
			v.Model.WorkDetails[key] = d
			ui.Click("查看子 Agent：检查边界条件")
			v.Sync()
			ui.Advance(time.Second)
			if err := ui.Click("1 次工具调用"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			ui.Click("child command")
			ui.Advance(time.Second)
			before, ok := ui.Find("after child output")
			if !ok {
				t.Fatal("missing following child message")
			}
			heading, _ := ui.Find("child command")
			if automatic {
				d.Items = append(d.Items, domain.WorkItem{Item: domain.Item{ID: "new-child-command", Kind: "tool", Presentation: "command", Name: "next child command"}})
				v.Model.WorkDetails[key] = d
				v.Sync()
				ui.Render()
			} else {
				ui.Click("child command")
			}
			start, _ := ui.Find("after child output")
			if math.Abs(float64(start.Y-before.Y)) > .5 {
				t.Error("child output dropped immediately", before, start)
			}
			ui.Advance(32 * time.Millisecond)
			middle, _ := ui.Find("after child output")
			if middle.Y >= before.Y || toolLabelContrast(ui.Image(), n.Rect{X: heading.X + 2, Y: heading.Y + 24, W: 200, H: 20}, false) < 50 {
				t.Error("child output has no closing transition", before, middle)
			}
			ui.Advance(time.Second)
			end, _ := ui.Find("after child output")
			if end.Y >= middle.Y || ui.HasText("retained child output") {
				t.Error("child collapse did not finish", middle, end)
			}
		})
	}
}

func TestCommandMetadataSharesExistingDisclosure(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		t.Run(fmt.Sprintf("reduce=%v", reduce), func(t *testing.T) {
			_, ui, update := commandMotionFixture(t, false, reduce)
			update(func(items *[]domain.Item) {
				(*items)[0].Parts = []domain.ContentPart{{Kind: "text", Label: "退出详情", Text: "回归通过"}}
			})
			ui.Frame()
			ui.Advance(time.Second)
			open, found := ui.Find("following content")
			if !found || !ui.HasText("退出详情") || !ui.HasText("回归通过") {
				t.Fatal("command metadata is not part of the existing disclosure")
			}
			if err := ui.Click("first command"); err != nil {
				t.Fatal(err)
			}
			if !reduce {
				start, _ := ui.Find("following content")
				if math.Abs(float64(start.Y-open.Y)) > .5 {
					t.Fatalf("the disclosure jumped on collapse: %+v -> %+v", open, start)
				}
				ui.Advance(60 * time.Millisecond)
				middle, _ := ui.Find("following content")
				ui.Advance(time.Second)
				closed, _ := ui.Find("following content")
				if middle.Y >= open.Y || middle.Y <= closed.Y {
					t.Fatalf("the disclosure skipped its intermediate height: %+v -> %+v -> %+v", open, middle, closed)
				}
			}
			if ui.HasText("回归通过") {
				t.Fatal("closed command still shows its metadata")
			}
		})
	}
}
