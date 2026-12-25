package ui

import (
	"image"
	"testing"
	"time"

	"shioji/internal/app"
)

func TestSessionLoadingConnectionHandoff(t *testing.T) {
	v, ui := switchToLoadingSession(false, false)
	defer ui.Close()
	m := v.Model
	m.Connected, m.ConnectionEpoch, m.ConnectionPhase = false, "", app.ConnectionOpening
	v.Sync()
	ui.Advance(650 * time.Millisecond)
	box, ok := ui.Find("会话加载曲线")
	if !ok || !ui.HasText("等待设备连接后读取会话") {
		t.Fatal("missing connection feedback")
	}
	area := image.Rect(int(box.X), int(box.Y), int(box.X+box.W), int(box.Y+box.H))
	before := ui.Image()
	start := v.sessionLoad.started
	m.Connected, m.ConnectionEpoch, m.ConnectionPhase = true, "next", app.ConnectionIdle
	m.BeginHistoryRead("s")
	v.Sync()
	ui.Render() // Same timestamp: only the caption should change.
	if !ui.HasText("正在读取会话") || v.sessionLoad.epoch != "next" || v.sessionLoad.started != start || differentPixels(before, ui.Image(), area) != 0 {
		t.Fatal("connecting restarted the curve or failed to update the caption")
	}

	// Sample across the end of the 6.4s trace, including a history refresh.
	ui.Advance(5900 * time.Millisecond)
	prev := ui.Image()
	for frame := range 24 {
		if frame == 6 {
			m.BeginHistoryRead("s")
			v.Sync()
		}
		ui.Frame()
		next := ui.Image()
		if !ui.HasText("正在读取会话") || differentPixels(prev, next, area) == 0 {
			t.Fatalf("curve disappeared or stopped moving at frame %d", frame)
		}
		if v.sessionLoadLoop.Running() {
			t.Fatal("steady loading should only repaint the animated elements")
		}
		prev = next
	}
}

func TestSessionLoadingCurveMovesDuringExit(t *testing.T) {
	v, ui := switchToLoadingSession(false, false)
	defer ui.Close()
	ui.Advance(800 * time.Millisecond)
	box, ok := ui.Find("会话加载曲线")
	if !ok {
		t.Fatal("missing curve")
	}
	completeSessionLoading(v)
	ui.Render()
	before := ui.Image()
	ui.Frame()
	after := ui.Image()
	// On the light canvas a frozen trace can only get lighter as it fades.
	// The advancing tip leaves new dark pixels in the otherwise empty area.
	for y := int(box.Y); y < int(box.Y+box.H); y++ {
		for x := int(box.X); x < int(box.X+box.W); x++ {
			if int(before.RGBAAt(x, y).G)-int(after.RGBAAt(x, y).G) > 10 {
				return
			}
		}
	}
	t.Fatal("curve froze when history started fading in")
}

func TestSessionLoadingPathChangeWhileWaiting(t *testing.T) {
	v, ui := switchToLoadingSession(false, false)
	defer ui.Close()
	m := v.Model
	m.Connected = false
	m.DevicePaths = []app.DevicePathStatus{{ID: "ssh", Phase: app.PathSwitching}}
	v.Sync()
	ui.Advance(time.Second)
	if !ui.HasText("等待设备连接后读取会话") {
		t.Fatal("missing connection feedback")
	}
	m.DevicePaths[0].Phase = app.PathUnavailable
	v.Sync()
	ui.Frame()
	if _, ok := ui.Find("会话加载曲线"); ok || !ui.HasText("重试连接") {
		t.Fatal("path failure did not replace the curve with recovery controls")
	}
}
