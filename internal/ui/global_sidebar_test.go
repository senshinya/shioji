package ui

import (
	"fmt"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/tailnet"
	"shioji/internal/transport"
)

func TestGlobalSidebarPanelsFitContentCapHeightAndPreserveFooter(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprint(dark), func(t *testing.T) {
			m := deviceUIModel()
			m.Tailnet = tailnet.Snapshot{State: "Running", Hostname: "shioji-mac", Address: "100.80.0.2", Peers: []tailnet.Peer{{ID: "one", Name: "Mac mini", Address: "100.80.1.3", Online: true}, {ID: "two", Name: "离线构建机", Address: "100.80.1.4"}}}
			for i := range 24 {
				key := fmt.Sprint("extra-", i)
				m.Connections = append(m.Connections, app.DeviceConnection{ID: key, DeviceID: key, Name: "开发 Mac " + fmt.Sprint(i), SSH: transport.SSH{Target: "dev@mac", Worker: "/worker"}})
			}
			v := New(m, nil, "")
			ui := n.NewTester(v.View, 1240, 820)
			ui.SetDark(dark)
			v.Sync()
			ui.Advance(time.Second)
			footer, ok := ui.Find("全局快捷栏")
			if !ok {
				t.Fatal("global footer missing")
			}
			devices, _ := ui.Find("设备")
			ports, _ := ui.Find("端口转发")
			if err := ui.Click("设备"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			panel, ok := ui.Find("全局快捷面板")
			if !ok || panel.H > 360 || panel.Y+panel.H != footer.Y || v.devices {
				t.Fatal("panel height/position/navigation", panel, footer, v.devices)
			}
			if r, _ := ui.Find("设备"); r != devices {
				t.Fatal("launcher moved", r, devices)
			}
			if err := ui.Click("Tailnet"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			small, _ := ui.Find("全局快捷面板")
			if small.H >= panel.H || !ui.HasText("离线构建机") || !ui.HasText("100.80.0.2") {
				t.Fatal("tailnet did not fit content/all peers", small, ui.Texts())
			}
			if err := ui.Click("端口转发"); err != nil {
				t.Fatal(err)
			}
			ui.Advance(time.Second)
			empty, _ := ui.Find("全局快捷面板")
			if empty.H >= small.H || !ui.HasText("暂无端口转发") {
				t.Fatal("empty panel retained tall height", empty, small)
			}
			if r, _ := ui.Find("端口转发"); r != ports {
				t.Fatal("port launcher moved", r, ports)
			}
			ui.Key(0, n.KeyEscape)
			ui.Advance(time.Second)
			if r, _ := ui.Find("全局快捷栏"); r != footer {
				t.Fatal("footer moved on close", r, footer)
			}
		})
	}
}

func TestQuickQuotaHeadingBlocksSessionClicks(t *testing.T) {
	m := layoutModel()
	for i := range 24 {
		id := fmt.Sprintf("covered-%d", i)
		m.Snapshot.Sessions = append(m.Snapshot.Sessions, domain.Session{
			ID: id, WorkspaceID: m.WorkspaceID, Title: id, Status: "completed",
		})
	}
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1240, 640)
	ui.Advance(time.Second)
	before := m.SessionID
	if err := ui.Click("额度"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	title, ok := ui.Find("额度 概览标题")
	if !ok {
		t.Fatal("missing quota heading")
	}
	point := n.Point{X: title.X + title.W/2, Y: title.Y + title.H/2}
	ui.ClickAt(point)
	if m.SessionID != before {
		t.Fatal("quota title selected the covered session", m.SessionID)
	}
	ui.ClickAt(n.Point{X: title.X + title.W + 12, Y: point.Y})
	if m.SessionID != before {
		t.Fatal("quota heading gap selected the covered session", m.SessionID)
	}
	if err := ui.Click("收起额度面板"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	ui.ClickAt(point)
	if m.SessionID == before {
		t.Fatal("same point should select a session after the panel closes", point)
	}
}

func TestGlobalFooterKeepsOnlyThreeDIPAroundUnchangedTargets(t *testing.T) {
	for _, dark := range []bool{false, true} {
		v := New(deviceUIModel(), nil, "")
		ui := n.NewTester(v.View, 1240, 820)
		ui.SetDark(dark)
		ui.Advance(time.Second)
		footer, _ := ui.Find("全局快捷栏")
		if footer.H != 34 {
			t.Error("footer retains excessive vertical space", footer)
		}
		for _, label := range []string{"设备", "Tailnet", "端口转发", "额度", "设置"} {
			button, ok := ui.Find(label)
			if !ok || math.Abs(float64(button.W-28)) > .01 || button.H != 28 {
				t.Fatal("click target changed", label, button)
			}
			top, bottom := button.Y-footer.Y, footer.Y+footer.H-button.Y-button.H
			if top > 3.5 || bottom > 3.5 || top < 2.5 || bottom < 2.5 {
				t.Error("unequal or excessive vertical inset", label, top, bottom)
			}
		}
		ui.Click("Tailnet")
		ui.Advance(time.Second)
		panel, _ := ui.Find("全局快捷面板")
		if panel.Y+panel.H != footer.Y {
			t.Fatal("compact footer detached the panel", panel, footer)
		}
	}
}

func TestQuickRowsExposeConnectionStateWithoutVisibleStatusLabels(t *testing.T) {
	ui := n.NewTester(func() {
		c := n.Current()
		quickRow(c.Theme(), "设备概览：开发机", "开发机", "SSH", "12 ms", true)
		quickRow(c.Theme(), "Tailnet 对端：构建机", "构建机", "100.80.0.2", "—", false)
	}, 300, 200)
	for _, label := range []string{"设备概览：开发机，在线", "Tailnet 对端：构建机，离线"} {
		if _, ok := ui.Find(label); !ok {
			t.Error("connection state missing from accessible row", label)
		}
	}
	for _, state := range []string{"在线", "离线"} {
		if _, ok := ui.Find(state); ok {
			t.Fatal("status text must only appear on hover", state)
		}
	}
}
func TestGlobalTailnetScrollKeepsNodeAndHeadingFixed(t *testing.T) {
	m := deviceUIModel()
	m.Tailnet = tailnet.Snapshot{State: "Running", Hostname: "shioji-mac", Address: "100.80.0.2"}
	for i := range 30 {
		m.Tailnet.Peers = append(m.Tailnet.Peers, tailnet.Peer{ID: fmt.Sprint(i), Name: fmt.Sprint("peer-", i), Address: fmt.Sprint("100.80.1.", i+1), Online: i%2 == 0})
	}
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 920, 640)
	v.Sync()
	ui.Advance(time.Second)
	ui.Click("Tailnet")
	ui.Advance(time.Second)
	node, _ := ui.Find("shioji-mac")
	heading, _ := ui.Find("对端")
	list, ok := ui.Find("Tailnet 对端列表")
	if !ok {
		t.Fatal("peer scrollport missing")
	}
	ui.Scroll(n.Point{X: list.X + list.W/2, Y: list.Y + list.H/2}, 0, 400)
	ui.Advance(time.Second)
	if after, _ := ui.Find("shioji-mac"); after != node {
		t.Fatal("node scrolled", node, after)
	}
	if after, _ := ui.Find("对端"); after != heading {
		t.Fatal("heading scrolled", heading, after)
	}
	panel, _ := ui.Find("全局快捷面板")
	if panel.H > 360 || panel.Y < 40 {
		t.Fatal("height cap", panel)
	}
}
func TestQuickSidebarLatencyNeverUsesStaleOrUnknownAsCurrent(t *testing.T) {
	now := time.Now()
	p := tailnet.Peer{Online: true, Measurement: &tailnet.Measurement{Milliseconds: 12, ObservedAt: now}}
	if got := quickPeerLatency(p, now); got != "12 ms" {
		t.Fatal(got)
	}
	p.Measurement.ObservedAt = now.Add(-time.Minute)
	if got := quickPeerLatency(p, now); got != "—" {
		t.Fatal("stale RTT", got)
	}
	p.Measurement.ObservedAt = now
	p.Online = false
	if got := quickPeerLatency(p, now); got != "—" {
		t.Fatal("offline RTT", got)
	}
}
func TestQuickPanelClosedReopenHasNoResidualHorizontalMotion(t *testing.T) {
	v := New(deviceUIModel(), nil, "")
	ui := n.NewTester(v.View, 1240, 820)
	ui.Advance(time.Second)
	ui.Click("设备")
	ui.Advance(time.Second)
	ui.Click("设备")
	ui.Advance(time.Second)
	ui.Click("Tailnet")
	ui.Advance(80 * time.Millisecond)
	panel, ok := ui.Find("全局快捷面板")
	title, found := ui.Find("Tailnet 概览标题")
	if !ok || !found || math.Abs(float64(title.X-panel.X-12)) > 1 {
		t.Fatal("closed reopen slides horizontally", panel, title)
	}
}

func TestGlobalDockIconsHaveEqualVisibleExtentAndOpticalCenter(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, scale := range []float32{1, 2} {
			icons := []*n.SVG{quickDeviceIcon, tailscaleMark, quickForwardIcon, quickQuotaIcon, settingsIcon}
			ui := n.NewTester(func() {
				n.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Gap(8), s.Background(s.Palette.Surface), s.Align(s.Start)).Children(func() {
					// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					for i, icon := range icons {
						n.Column().Style(s.Width(28), s.Height(28), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
							n.Icon(icon).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.TextMuted)).Label(fmt.Sprint("glyph", i))
						})
					}
				})
			}, 220, 60)
			ui.SetDark(dark)
			ui.SetScale(scale)
			var firstCenter, firstHeight float64
			for i := range len(icons) {
				box, _ := ui.Find(fmt.Sprint("glyph", i))
				lo, hi := nativeQuickInkY(t, ui, box, scale)
				center := float64(lo+hi) / (2 * float64(scale))
				height := float64(hi-lo+1) / float64(scale)
				if i == 0 {
					firstCenter, firstHeight = center, height
				} else if math.Abs(center-firstCenter) > 1 || math.Abs(height-firstHeight) > 1 {
					t.Fatal("dock icon ink mismatch", dark, scale, i, center, height, firstCenter, firstHeight)
				}
			}
		}
	}
}

func TestQuickHeadingActionsStayCompactAndAlignToTitleInk(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, scale := range []float32{1, 2} {
			for _, kind := range []string{"devices", "tailnet", "ports", "quota"} {
				t.Run(fmt.Sprintf("%v/%g/%s", dark, scale, kind), func(t *testing.T) {
					v := New(deviceUIModel(), nil, "")
					ui := n.NewTester(func() {
						c := n.Current()
						n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Surface)).Children(func() {
							v.quickHeading(c.Theme(), kind)
							n.Box().Style(s.Width(s.Fill), s.Height(8)).Label("面板内容起点")
						})
					}, 260, 50)
					ui.SetDark(dark)
					ui.SetScale(scale)
					title, actions := "设备", []string{"打开设备页", "收起设备面板"}
					if kind == "tailnet" {
						title, actions = "Tailnet", []string{"打开 Tailnet 配置", "收起Tailnet面板"}
					}
					if kind == "ports" {
						title, actions = "端口转发", []string{"创建端口转发", "收起端口转发面板"}
					}
					if kind == "quota" {
						title, actions = "额度", []string{"管理展示的 Profile", "刷新额度", "收起额度面板"}
					}
					caption, _ := ui.Find(title + " 概览标题")
					body, ok := ui.Find("面板内容起点")
					if top, bottom := caption.Y, body.Y-caption.Y-caption.H; !ok || math.Abs(float64(top-2)) > .5 || math.Abs(float64(bottom-2)) > .5 {
						t.Errorf("heading insets are not 2 DIP: top=%g bottom=%g", top, bottom)
					}
					a, b := nativeQuickInkY(t, ui, caption, scale)
					minCenter, maxCenter := math.Inf(1), math.Inf(-1)
					for i, label := range actions {
						box, ok := ui.Find(label)
						if !ok {
							t.Fatal("missing heading action", label)
						}
						if math.Abs(float64(box.W-28)) > .01 || math.Abs(float64(box.H-28)) > .01 {
							t.Error("compact glyph lost its click target", label, box)
						}
						lo, hi := nativeQuickInkY(t, ui, box, scale)
						height := float32(hi-lo+1) / scale
						minH, maxH := float32(7), float32(9)
						switch label {
						case "创建端口转发", "管理展示的 Profile":
							minH, maxH = 8, 10
						case "刷新额度":
							minH, maxH = 9, 11
						}
						if i == len(actions)-1 {
							minH, maxH = 4, 6
							if box.X+box.W != 260-sidebarTrailingInset {
								t.Error("collapse button misses the sidebar trailing inset", label, box)
							}
						}
						if height < minH || height > maxH {
							t.Errorf("%s ink height %g, want %g–%g DIP", label, height, minH, maxH)
						}
						center := float64(lo+hi) / (2 * float64(scale))
						minCenter, maxCenter = math.Min(minCenter, center), math.Max(maxCenter, center)
						if math.Abs(float64(lo+hi-a-b)/(2*float64(scale))) > 1 {
							t.Error("heading action is off the title ink center", label, lo, hi, a, b)
						}
					}
					if maxCenter-minCenter > 1 {
						t.Errorf("heading action centers differ by %g DIP", maxCenter-minCenter)
					}
				})
			}
		}
	}
}

func TestQuickDeviceTerminalSharesSidebarActionColumn(t *testing.T) {
	v, harness := remoteTerminalTestView()
	defer v.CloseTransient()
	v.Model.SessionID = ""
	ui := n.NewTester(v.View, 1280, 800)
	defer ui.Close()
	ui.SetScale(2)
	v.Sync()
	ui.Advance(time.Second)
	if err := ui.Click("设备"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	settings, ok := ui.Find("设置")
	if !ok {
		t.Fatal("missing settings")
	}
	for _, label := range []string{"收起设备面板", "打开 SSH 终端：MacBook Air"} {
		box, ok := ui.Find(label)
		if !ok || box.W != 28 || box.H != 28 || box.X+box.W/2 != settings.X+settings.W/2 {
			t.Errorf("%s target %+v should share the settings column %+v", label, box, settings)
		}
	}
	terminal, _ := ui.Find("打开 SSH 终端：MacBook Air")
	for i, y := range []float32{terminal.Y + 1, terminal.Y + terminal.H - 2} {
		ui.ClickAt(n.Point{X: terminal.X + terminal.W/2, Y: y})
		waitForCondition(t, time.Second, func() bool { return harness.count() == i+1 })
	}
}

func TestQuickStatusDotsAlignToFirstLineChineseAndLatinInk(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, name := range []string{"HHH", "国国国", "国 H 国"} {
			ui := n.NewTester(func() {
				c := n.Current()
				n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Surface)).Children(func() { quickRow(c.Theme(), "row", name, "100.80.0.2", "12 ms", true) })
			}, 240, 60)
			ui.SetDark(dark)
			dot, _ := ui.Find("连接状态点")
			text, _ := ui.Find(name)
			lo, hi := nativeQuickInkY(t, ui, dot, 1)
			a, b := nativeQuickInkY(t, ui, text, 1)
			if math.Abs(float64(lo+hi-a-b)/2) > 1 {
				t.Fatal("status dot misses first-line ink", dark, name, dot, text, lo, hi, a, b)
			}
		}
	}
}
func nativeQuickInkY(t *testing.T, ui *n.Tester, box n.Rect, scale float32) (int, int) {
	t.Helper()
	im := ui.Image()
	bg := im.RGBAAt(0, 0)
	lo, hi := im.Bounds().Max.Y, -1
	for y := int(math.Floor(float64(box.Y * scale))); y < int(math.Ceil(float64((box.Y+box.H)*scale))); y++ {
		for x := int(math.Floor(float64(box.X * scale))); x < int(math.Ceil(float64((box.X+box.W)*scale))); x++ {
			p := im.RGBAAt(x, y)
			if max(absChannel(p.R, bg.R), absChannel(p.G, bg.G), absChannel(p.B, bg.B)) > 30 {
				lo = min(lo, y)
				hi = max(hi, y)
			}
		}
	}
	if hi < 0 {
		t.Fatal("native ink missing", box)
	}
	return lo, hi
}
