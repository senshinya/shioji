package ui

import (
	"fmt"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

// Equal icon slots do not imply equal visible ink. The file outline previously
// occupied only 12/20 of its slot, making Diff smaller than its neighbours.
func TestInspectorDiffIconVisibleSize(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, scale := range []float32{1, 2, 3} {
			t.Run(fmt.Sprintf("dark=%v/scale=%g", dark, scale), func(t *testing.T) {
				v := New(layoutModel(), nil, "")
				icons := []struct {
					label string
					icon  *n.SVG
				}{{"Diff", changesIcon}, {"Agent", agentActivityIcon}, {"刷新", refreshIcon}}
				ui := n.NewTester(func() {
					theme := applyAppearance(v.Model.Preferences)
					// TODO(mygo 1.0): .Background(theme.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					n.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Gap(8), s.Background(theme.Background)).Children(func() {
						for _, icon := range icons {
							iconButton(icon.icon, icon.label)
						}
					})
				}, 160, 60)
				ui.SetDark(dark)
				ui.SetScale(scale)
				ui.Advance(time.Second)
				var diffHeight, diffCenter float64
				for i, icon := range icons {
					button, ok := ui.Find(icon.label)
					if !ok || button.W != 28 || button.H != 28 {
						t.Fatal("compact icon hit area changed", icon.label, button)
					}
					im := ui.Image()
					bg := im.RGBAAt(int(button.X*scale), int(button.Y*scale))
					low, high := im.Bounds().Max.Y, -1
					for y := int(button.Y * scale); y < int((button.Y+button.H)*scale); y++ {
						for x := int(button.X * scale); x < int((button.X+button.W)*scale); x++ {
							p := im.RGBAAt(x, y)
							if max(absChannel(p.R, bg.R), absChannel(p.G, bg.G), absChannel(p.B, bg.B)) > 30 {
								low, high = min(low, y), max(high, y)
							}
						}
					}
					if high < 0 {
						t.Fatal("icon has no visible ink", icon.label)
					}
					height := float64(high-low+1) / float64(scale)
					center := float64(low+high+1)/float64(2*scale) - float64(button.Y)
					t.Log(icon.label, "height", height, "center", center)
					if i == 0 {
						diffHeight, diffCenter = height, center
					} else if (icon.label == "刷新" && math.Abs(diffHeight-height) > 1) || math.Abs(diffCenter-center) > 1 {
						t.Errorf("Diff ink is smaller or off-centre: height %.2f vs %.2f, centre %.2f vs %.2f (%s)", diffHeight, height, diffCenter, center, icon.label)
					}
				}
			})
		}
	}
}

func TestArtideckStageToolbarIconAlignment(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, scale := range []float32{1, 2, 3} {
			t.Run(fmt.Sprintf("dark=%v/scale=%g", dark, scale), func(t *testing.T) {
				v := New(layoutModel(), nil, "")
				icons := []struct {
					label string
					icon  *n.SVG
				}{
					{"刷新当前视图", refreshIcon},
					{"在浏览器中打开", artideckOpenExternalIcon},
				}
				ui := n.NewTester(func() {
					theme := applyAppearance(v.Model.Preferences)
					// TODO(mygo 1.0): .Background(theme.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					n.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Gap(6), s.Align(s.Center), s.Background(theme.Background)).Children(func() {
						for _, icon := range icons {
							iconButton(icon.icon, icon.label)
						}
					})
				}, 110, 56)
				ui.SetDark(dark)
				ui.SetScale(scale)
				ui.Advance(time.Second)

				type metrics struct {
					width, height, centerX, centerY float64
				}
				measured := make([]metrics, len(icons))
				for i, icon := range icons {
					button, ok := ui.Find(icon.label)
					if !ok || button.W != 28 || button.H != 28 {
						t.Fatalf("compact icon hit area changed for %s: %+v", icon.label, button)
					}
					im := ui.Image()
					bg := im.RGBAAt(int(button.X*scale), int(button.Y*scale))
					minX, maxX := im.Bounds().Max.X, -1
					minY, maxY := im.Bounds().Max.Y, -1
					for y := int(button.Y * scale); y < int((button.Y+button.H)*scale); y++ {
						for x := int(button.X * scale); x < int((button.X+button.W)*scale); x++ {
							p := im.RGBAAt(x, y)
							if max(absChannel(p.R, bg.R), absChannel(p.G, bg.G), absChannel(p.B, bg.B)) > 30 {
								minX, maxX = min(minX, x), max(maxX, x)
								minY, maxY = min(minY, y), max(maxY, y)
							}
						}
					}
					if maxY < 0 {
						t.Fatalf("icon %s has no visible ink", icon.label)
					}
					measured[i] = metrics{
						width:   float64(maxX-minX+1) / float64(scale),
						height:  float64(maxY-minY+1) / float64(scale),
						centerX: float64(minX+maxX+1)/float64(2*scale) - float64(button.X),
						centerY: float64(minY+maxY+1)/float64(2*scale) - float64(button.Y),
					}
					t.Logf("%s: w=%.2f h=%.2f cx=%.2f cy=%.2f", icon.label, measured[i].width, measured[i].height, measured[i].centerX, measured[i].centerY)
				}
				if math.Abs(measured[0].height-measured[1].height) > 1 {
					t.Errorf("Artideck stage toolbar icon heights diverge: %.2f vs %.2f DIP", measured[0].height, measured[1].height)
				}
				if math.Abs(measured[0].width-measured[1].width) > 1 {
					t.Errorf("Artideck stage toolbar icon widths diverge: %.2f vs %.2f DIP", measured[0].width, measured[1].width)
				}
				if math.Abs(measured[0].centerY-measured[1].centerY) > 1 {
					t.Errorf("Artideck stage toolbar icon vertical centers diverge: %.2f vs %.2f DIP", measured[0].centerY, measured[1].centerY)
				}
			})
		}
	}
}
