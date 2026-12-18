package ui

import (
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"math"
	"testing"
)

func TestSharedConfigurationFieldPreservesNativeSelectionAndUndo(t *testing.T) {
	value := n.NewSignal("check")
	ui := n.NewTester(func() {
		n.Column().Style(s.Width(320)).Children(func() { configurationTextField(value).Label("配置输入") })
	}, 400, 160)
	ui.Click("配置输入")
	ui.Key(n.Cmd, n.KeyA)
	ui.Type("design")
	if value.Get() != "design" {
		t.Fatal("native selection was not replaced", value.Get())
	}
	ui.Key(n.Cmd, n.KeyZ)
	if value.Get() != "check" {
		t.Fatal("native undo history was lost", value.Get())
	}
}

func TestConfigurationWarningAlignsWithFirstLine(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, scale := range []float32{1, 2} {
			ui := n.NewTester(func() {
				n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Surface)).Children(func() {
					configurationInlineError("SSH 连接失败", "请检查设备地址。", "", nil)
					configurationFieldError("Invalid address")
				})
			}, 320, 110)
			ui.SetDark(dark)
			ui.SetScale(scale)
			for _, tc := range []struct {
				title string
				gap   float32
			}{{"SSH 连接失败", 8}, {"Invalid address", 5}} {
				caption, ok := ui.Find(tc.title)
				if !ok {
					t.Fatal("missing", tc.title)
				}
				im := ui.Image()
				bg := im.RGBAAt(int((caption.X-2)*scale), int((caption.Y+1)*scale))
				icon := n.Rect{X: caption.X - tc.gap - 12, Y: caption.Y, W: 12, H: 18}
				mark := sidebarInkBounds(t, im, icon, scale, bg)
				text := sidebarInkBounds(t, im, caption, scale, bg)
				delta := float64(mark.Min.Y+mark.Max.Y-text.Min.Y-text.Max.Y) / (2 * float64(scale))
				if math.Abs(delta) > 1 || float32(mark.Dy())/scale > 11 {
					t.Errorf("%s dark=%t scale=%g: warning %v vs title %v", tc.title, dark, scale, mark, text)
				}
			}
			ui.Close()
		}
	}
}
