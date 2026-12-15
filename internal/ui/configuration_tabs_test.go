package ui

import (
	mygostyle "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"math"
	"shioji/internal/domain"
	"testing"
	"time"
)

func TestWelcomeConfigurationTabsSlideInBothDirections(t *testing.T) {
	v := New(welcomeModel(), nil, "")
	f := v.setupFlow()
	f.step = welcomeAgentOptions
	f.agents = agentEditor(setupCatalog())
	f.agents.edit(f.agents.catalog[0])
	f.agents.tab = "常规"
	ui := n.NewTester(v.View, 1240, 820)
	ui.Advance(time.Second)
	if err := ui.Click("高级"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(60 * time.Millisecond)
	mid, ok := ui.Find("启动参数")
	if !ok {
		t.Fatal(ui.Texts())
	}
	ui.Advance(400 * time.Millisecond)
	end, _ := ui.Find("启动参数")
	if mid.X <= end.X+1 {
		t.Fatal("forward tab content does not slide from the right", mid, end)
	}
	ui.Click("常规")
	ui.Advance(60 * time.Millisecond)
	mid, ok = ui.Find("可执行文件")
	if !ok {
		t.Fatal(ui.Texts())
	}
	ui.Advance(400 * time.Millisecond)
	end, _ = ui.Find("可执行文件")
	if mid.X >= end.X-1 && mid.W >= end.W-1 {
		t.Fatal("reverse tab content does not slide from the left", mid, end)
	}
}

func TestDeviceTabsSlideAndVerticalSettingsStayInstant(t *testing.T) {
	t.Run("device", func(t *testing.T) {
		v := New(deviceUIModel(), nil, "")
		v.devices = true
		v.deviceSelected = "local"
		ui := n.NewTester(v.View, 1240, 820)
		v.Sync()
		ui.Advance(time.Second)
		nav, _ := ui.Find("Agent")
		ui.Click("Agent")
		ui.Advance(60 * time.Millisecond)
		mid, _ := ui.Find("暂无 Agent")
		stationary, _ := ui.Find("Agent")
		ui.Advance(400 * time.Millisecond)
		end, _ := ui.Find("暂无 Agent")
		if mid.X <= end.X+1 || nav != stationary {
			t.Fatal("device tab motion missing or navigation moved", mid, end, nav, stationary)
		}
		ui.Click("设备设置")
		ui.Advance(60 * time.Millisecond)
		mid, _ = ui.Find("执行服务")
		ui.Advance(400 * time.Millisecond)
		end, _ = ui.Find("执行服务")
		if mid.X >= end.X-1 && mid.W >= end.W-1 {
			t.Fatal("return to the first device tab does not slide from the left", mid, end)
		}
	})
	t.Run("settings", func(t *testing.T) {
		s := NewSettings(New(layoutModel(), nil, ""))
		ui := n.NewTester(s.View, 968, 756)
		ui.Advance(time.Second)
		ui.Click("通知")
		ui.Advance(60 * time.Millisecond)
		mid, ok := ui.Find("系统通知")
		if !ok {
			t.Fatal(ui.Texts())
		}
		ui.Advance(400 * time.Millisecond)
		end, _ := ui.Find("系统通知")
		if mid.X != end.X || mid.Y != end.Y {
			t.Fatal("vertical settings categories unexpectedly animate", mid, end)
		}
	})
}

func TestSharedTabsMoveSelectionAndKeepSlidingContentOpaque(t *testing.T) {
	for _, style := range []configurationTabStyle{configurationUnderline, configurationSidebar, configurationSegmented} {
		selected := n.NewSignal("a")
		items := []configurationTabItem{{ID: "a", Label: "常规"}, {ID: "b", Label: "其他设置"}}
		ui := n.NewTester(func() {
			n.Column().Style(mygostyle.Width(320)).Children(func() {
				configurationTabs(selected, items, style, false)
				configurationTabPanel(func() (string, int) {
					cur := selected.Get()
					return cur, configurationTabIndex(items, cur)
				}, configurationPanelFit, func(key string) {
					color := mygostyle.Hex("#0000ff")
					if key == "b" {
						color = mygostyle.Hex("#ff0000")
					}
					n.Box().Style(mygostyle.Width(40), mygostyle.Height(40), mygostyle.Background(color)).Label("不透明内容")
				})
			})
		}, 400, 240)
		ui.Advance(time.Second)
		marker := func() float32 {
			im := ui.Image()
			lo, hi := 400, -1
			for i := 0; i < 320; i++ {
				x, y := i, 35
				if style == configurationSidebar {
					x, y = 300, i
					if i >= 68 {
						break
					}
				}
				if style == configurationSegmented {
					y = 4
					if i < 2 || i >= 318 {
						continue
					}
				}
				px := im.RGBAAt(x, y)
				hit := px.R < 120
				if style == configurationUnderline {
					for row := 32; row < 36; row++ {
						px := im.RGBAAt(i, row)
						hit = hit || px.R < 120
					}
				}
				if style == configurationSidebar {
					hit = px.R < 210
				}
				if style == configurationSegmented {
					hit = px.R > 250 && px.G > 250 && px.B > 250
				}
				if hit {
					lo = min(lo, i)
					hi = max(hi, i)
				}
			}
			if hi < 0 {
				t.Fatal("missing visible selection", style)
			}
			return float32(lo+hi) / 2
		}
		before := marker()
		ui.Click("其他设置")
		ui.MoveTo(n.Point{X: -10, Y: -10})
		ui.Advance(60 * time.Millisecond)
		mid := marker()
		pane, _ := ui.Find("不透明内容")
		px := ui.Image().RGBAAt(int(pane.X+pane.W/2), int(pane.Y+pane.H/2))
		if pane.W > 1 && (px.R != 255 || px.G != 0 || px.B != 0) {
			t.Fatal("sliding panel faded", style, pane, px)
		}
		ui.Advance(400 * time.Millisecond)
		end := marker()
		a, m, z := before, mid, end
		if style == configurationSidebar {
			if m != z || m == a {
				t.Fatal("vertical category selection animated", a, m, z)
			}
		} else if m <= a+1 || m >= z-1 {
			t.Fatal("selection jumps instead of travelling", style, before, mid, end)
		}
		ui.Key(0, n.KeyHome)
		ui.Advance(400 * time.Millisecond)
		if selected.Get() != "a" {
			t.Fatal("native tab keyboard navigation lost", style, selected.Get())
		}
	}
}

func TestTabPanelsReduceMotionAndRapidReversal(t *testing.T) {
	selected := n.NewSignal("a")
	items := []configurationTabItem{{ID: "a", Label: "常规"}, {ID: "b", Label: "高级"}}
	ui := n.NewTester(func() {
		n.Column().Style(mygostyle.Width(320)).Children(func() {
			configurationTabs(selected, items, configurationUnderline, false)
			configurationTabPanel(func() (string, int) {
				cur := selected.Get()
				return cur, configurationTabIndex(items, cur)
			}, configurationPanelFit, func(key string) {
				n.Box().Style(mygostyle.Width(40), mygostyle.Height(40)).Label("当前内容-" + key)
			})
		})
	}, 400, 200)
	ui.Advance(time.Second)
	ui.Click("高级")
	ui.Advance(60 * time.Millisecond)
	ui.Click("常规")
	ui.Advance(30 * time.Millisecond)
	geometry, ok := ui.Find("当前内容-a")
	if !ok || geometry.X >= -1 || geometry.X <= -319 {
		t.Fatal("reverse selection does not continue the visible motion", geometry)
	}
	ui.Advance(time.Second)
	ui.SetPreferences(n.Preferences{ReduceMotion: true})
	ui.Click("高级")
	ui.Frame()
	geometry, _ = ui.Find("当前内容-b")
	if geometry.X != 0 || geometry.W != 40 {
		t.Fatal("reduced motion still slides the page", geometry)
	}
}

func TestFittedTabReversalKeepsDisplayedPosition(t *testing.T) {
	v := New(welcomeModel(), nil, "")
	f := v.setupFlow()
	f.step = welcomeAgentOptions
	f.agents = agentEditor(setupCatalog())
	f.agents.edit(f.agents.catalog[0])
	f.agents.tab = "常规"
	ui := n.NewTester(v.View, 1240, 820)
	defer ui.Close()
	ui.Advance(time.Second)
	start, _ := ui.Find("保存")
	ui.Click("高级")
	for range 3 {
		ui.Frame()
	}
	before, _ := ui.Find("保存")
	incoming, _ := ui.Find("启动参数")
	ui.Click("常规")
	after, _ := ui.Find("保存")
	page, ok := ui.Find("可执行文件")
	if before.Y <= start.Y || after.Y < before.Y-1 || after.Y-before.Y > 20 {
		t.Errorf("footer jumped at reversal: %v -> %v -> %v", start, before, after)
	}
	// The two pages share an edge, even as they change direction.
	if !ok || math.Abs(float64(page.X+560-incoming.X)) > 85 {
		t.Errorf("returning page restarted offscreen: %v -> %v", incoming, page)
	}
	ui.Frame()
	back, _ := ui.Find("保存")
	if back.Y >= after.Y {
		t.Fatalf("footer did not reverse: %v -> %v", after, back)
	}
}

func TestFittedTabHeightMovesFooterWithContent(t *testing.T) {
	selected := n.NewSignal("short")
	ui := n.NewTester(func() {
		n.Column().Style(mygostyle.Width(320)).Children(func() {
			configurationTabPanel(func() (string, int) {
				cur := selected.Get()
				if cur == "tall" {
					return cur, 1
				}
				return cur, 0
			}, configurationPanelFit, func(key string) {
				height := float32(40)
				if key == "tall" {
					height = 160
				}
				n.Box().Style(mygostyle.Height(height), mygostyle.Width(mygostyle.Fill))
			})
			n.Text("下方操作")
		})
	}, 400, 300)
	ui.Advance(time.Second)
	before, _ := ui.Find("下方操作")
	selected.Set("tall")
	ui.Frame()
	ui.Advance(60 * time.Millisecond)
	mid, _ := ui.Find("下方操作")
	ui.Advance(time.Second)
	end, _ := ui.Find("下方操作")
	if mid.Y <= before.Y+1 || mid.Y >= end.Y-1 {
		t.Fatal("fitted page height snaps footer", before, mid, end)
	}
}

func TestSegmentedSelectionNeverCoversItsText(t *testing.T) {
	selected := n.NewSignal("account")
	ui := n.NewTester(func() {
		n.Column().Style(mygostyle.Width(320)).Children(func() {
			configurationTabs(selected, []configurationTabItem{{ID: "account", Label: "账号授权"}, {ID: "api", Label: "自定义 API"}}, configurationSegmented, false)
		})
	}, 400, 100)
	ui.Advance(time.Second)
	ui.Click("自定义 API")
	ui.MoveTo(n.Point{X: -10, Y: -10})
	ui.Advance(time.Second)
	r, _ := ui.Find("自定义 API")
	im := ui.Image()
	ink := 0
	for y := int(r.Y) + 3; y < int(r.Y+r.H)-3; y++ {
		for x := int(r.X) + 3; x < int(r.X+r.W)-3; x++ {
			p := im.RGBAAt(x, y)
			if p.R < 80 && p.G < 80 && p.B < 80 {
				ink++
			}
		}
	}
	if ink < 10 {
		t.Fatal("selected background covers tab text", r, ink)
	}
}

func TestWelcomeTabMovesFormFeedbackAndKeepsSharedFooter(t *testing.T) {
	v := New(welcomeModel(), nil, "")
	f := v.setupFlow()
	f.step = welcomeAgentOptions
	f.agents = agentEditor(setupCatalog())
	f.agents.edit(f.agents.catalog[0])
	f.agents.tab = "常规"
	f.agents.error = "配置错误"
	ui := n.NewTester(v.View, 1240, 820)
	ui.Advance(time.Second)
	ui.Click("高级")
	ui.Advance(80 * time.Millisecond)
	saveMid, _ := ui.Find("保存")
	errorMid, _ := ui.Find("配置错误")
	ui.Advance(time.Second)
	saveEnd, _ := ui.Find("保存")
	errorEnd, _ := ui.Find("配置错误")
	if math.Abs(float64(saveMid.X-saveEnd.X)) > 1 || saveMid.W != saveEnd.W || saveMid.H != saveEnd.H || errorMid.X <= errorEnd.X+1 {
		t.Fatal("form should move while the shared footer remains outside the slide", saveMid, saveEnd, errorMid, errorEnd)
	}
}

func TestDialogTabPanelsMoveWholePage(t *testing.T) {
	selected := n.NewSignal("a")
	open := n.NewSignal(true)
	items := []configurationTabItem{{ID: "a", Label: "常规"}, {ID: "b", Label: "高级"}}
	ui := n.NewTester(func() {
		n.DialogBase(open, func(_, panel n.Element) {
			panel.Style(mygostyle.Width(360), mygostyle.Padding(20)).Children(func() {
				configurationTabs(selected, items, configurationUnderline, false)
				configurationTabPanel(func() (string, int) {
					cur := selected.Get()
					return cur, configurationTabIndex(items, cur)
				}, configurationPanelFit, func(_ string) {
					n.Column().Style(mygostyle.Height(120)).Children(func() {
						n.Box().Style(mygostyle.Width(32), mygostyle.Height(32), mygostyle.Background(mygostyle.Hex("#ff0000"))).Label("页面首项")
						n.Box().Style(mygostyle.Width(32), mygostyle.Height(32), mygostyle.Background(mygostyle.Hex("#00ff00"))).Label("页面末项")
					})
				})
			})
		})
	}, 640, 480)
	ui.Advance(time.Second)
	ui.Click("高级")
	ui.Advance(60 * time.Millisecond)
	first, _ := ui.Find("页面首项")
	last, _ := ui.Find("页面末项")
	ui.Advance(400 * time.Millisecond)
	end, _ := ui.Find("页面首项")
	if first.X <= end.X+1 || first.X != last.X {
		t.Fatal("dialog reflow erased or split the whole-page translation", first, last, end)
	}
}

func TestAddDeviceTabsKeepSharedFooterOutsideSlide(t *testing.T) {
	m := welcomeModel()
	m.FirstRun = false
	v := New(m, nil, "")
	v.devices = true
	v.sshCheck = sshSelecting
	f := v.setupFlow()
	f.key = ""
	f.step = welcomeAgentOptions
	f.agents = agentEditor(setupCatalog())
	v.sshAgents = f.agents
	v.sshSetup.Info.Minor = 18
	f.agents.edit(f.agents.catalog[0])
	f.agents.tab = "常规"
	ui := n.NewTester(v.View, 1240, 820)
	v.Sync()
	ui.Advance(time.Second)
	for _, tab := range []string{"高级", "常规"} {
		ui.Click(tab)
		if tab == "高级" {
			ui.Advance(60 * time.Millisecond)
		} else {
			ui.Advance(180 * time.Millisecond)
		}
		label := "启动参数"
		if tab == "常规" {
			label = "可执行文件"
		}
		mid, ok := ui.Find(label)
		if !ok {
			t.Fatal(ui.Texts())
		}
		footer, _ := ui.Find("取消")
		ui.Advance(400 * time.Millisecond)
		end, _ := ui.Find(label)
		footerEnd, _ := ui.Find("取消")
		delta := mid.X - end.X
		footerDelta := footer.X - footerEnd.X
		if tab == "常规" {
			delta = mid.X + mid.W - end.X - end.W
			footerDelta = footer.X + footer.W - footerEnd.X - footerEnd.W
		}
		if tab == "高级" && delta <= 1 || tab == "常规" && delta >= -1 || math.Abs(float64(footerDelta)) > 1 || footer.W != footerEnd.W || footer.H != footerEnd.H {
			t.Fatal("add-device form should move without sliding or clipping the shared footer", tab, mid, end, footer, footerEnd)
		}
	}
}

func TestPopoverFollowsAnimatedAnchorWithoutErasingPageMotion(t *testing.T) {
	open := n.NewSignal(true)
	changed := n.NewSignal(false)
	ui := n.NewTester(func() {
		anchor := n.Box().Key("anchor").Style(
			mygostyle.Position(mygostyle.Absolute),
			mygostyle.Left(func() mygostyle.Length {
				if changed.Get() {
					return mygostyle.Px(120)
				}
				return mygostyle.Px(20)
			}),
			mygostyle.Top(20),
			mygostyle.Width(28),
			mygostyle.Height(28),
			n.Animate(&n.Transition{Animation: n.Animation{Duration: configurationTabDuration, Ease: n.EaseOut}, Position: true}),
		).Label("移动锚点")
		n.PopoverBase(anchor, open, func(panel n.Element) {
			panel.Style(mygostyle.Width(320)).Label("跟随浮层").Children(func() {
				configurationTabPanel(func() (string, int) {
					if changed.Get() {
						return "b", 1
					}
					return "a", 0
				}, configurationPanelFit, func(_ string) {
					n.Box().Style(mygostyle.Width(32), mygostyle.Height(32)).Label("浮层内容")
				})
			})
		})
	}, 640, 480)
	ui.Advance(time.Second)
	changed.Set(true)
	ui.Frame()
	ui.Advance(60 * time.Millisecond)
	anchor, _ := ui.Find("移动锚点")
	panel, _ := ui.Find("跟随浮层")
	content, _ := ui.Find("浮层内容")
	if math.Abs(float64(panel.X-anchor.X)) > 1 || content.X <= panel.X+1 {
		t.Fatal("popover lost anchor tracking or child translation", anchor, panel, content)
	}
}

func TestWelcomeAccountDisclosureDoesNotClipFooter(t *testing.T) {
	v := New(welcomeModel(), nil, "")
	f := v.setupFlow()
	f.step = welcomeAgentOptions
	catalog := setupCatalog()
	catalog[0].Installation.SignInMethods = []domain.SignInMethod{domain.SignInBrowser, domain.SignInDeviceCode}
	catalog[0].Account = &domain.RuntimeAccount{State: "authenticated", Label: "Profile", Subscription: "Plus"}
	f.agents = agentEditor(catalog)
	f.agents.edit(catalog[0])
	f.agents.tab = "常规"
	v.deviceState("local").WorkerMinor = 22
	ui := n.NewTester(v.View, 1240, 820)
	ui.Advance(time.Second)
	save, _ := ui.Find("保存")
	cancel, _ := ui.Find("取消")
	for cycle := 0; cycle < 2; cycle++ {
		if err := ui.Click("管理账号"); err != nil {
			t.Fatal(err, ui.Texts())
		}
		for frame := 0; frame < 22; frame++ {
			ui.Advance(time.Second / 60)
			s, _ := ui.Find("保存")
			b, _ := ui.Find("取消")
			if math.Abs(float64(s.W-save.W)) > 1 || math.Abs(float64(s.H-save.H)) > 1 || math.Abs(float64(b.W-cancel.W)) > 1 || math.Abs(float64(b.H-cancel.H)) > 1 {
				t.Fatal("account disclosure clips the shared footer", cycle, frame, save, s, cancel, b)
			}
		}
	}
}

func TestWelcomeAgentConfigurationExitsOppositeIncomingPage(t *testing.T) {
	v := New(welcomeModel(), nil, "")
	f := v.setupFlow()
	f.step = welcomeAgents
	catalog := setupCatalog()
	// The remaining page ink must still be inside the viewport at the sampled
	// time. The full-row entry no longer has a separate right-aligned label.
	catalog[0].Name = "Custom Agent With A Long Configuration Name"
	f.agents = agentEditor(catalog)
	ui := n.NewTester(func() {
		c := n.Current()
		v.frameTime = c.Now()
		n.Themed(func() *n.Theme {
			theme := *c.Theme()
			theme.Text = mygostyle.Hex("#ff0000")
			return &theme
		}).Children(func() { v.welcomeStage(c.Theme(), f, false) })
	}, 900, 700)
	ui.Advance(time.Second)
	edgeInRange := func(rightEdge bool, minX, maxX, maxY int) float64 {
		im := ui.Image()
		edge, count := maxX, 0
		if rightEdge {
			edge = minX
		}
		yEnd := min(maxY, im.Bounds().Dy())
		xStart := max(0, minX)
		xEnd := min(maxX, im.Bounds().Dx())
		for y := 0; y < yEnd; y++ {
			for x := xStart; x < xEnd; x++ {
				p := im.RGBAAt(x, y)
				if p.R > 180 && p.G < 80 && p.B < 80 {
					if rightEdge {
						edge = max(edge, x)
					} else {
						edge = min(edge, x)
					}
					count++
				}
			}
		}
		if count == 0 {
			t.Fatal("missing outgoing page pixels", rightEdge, xStart, xEnd)
		}
		return float64(edge)
	}
	old := edgeInRange(true, 0, 900, 260)
	ui.Click("配置 " + catalog[0].Name)
	ui.Advance(60 * time.Millisecond)
	incoming, ok := ui.Find("常规")
	if !ok {
		t.Fatal("missing incoming options page")
	}
	if mid := edgeInRange(true, 0, int(incoming.X)-10, 260); mid >= old-1 {
		t.Fatal("forward navigation sends old page right", old, mid, incoming)
	}
	ui.Advance(time.Second)
	settledIn, _ := ui.Find("常规")
	if incoming.X <= settledIn.X+1 {
		t.Fatal("incoming options page did not enter from right", incoming, settledIn)
	}
	old = edgeInRange(false, 0, 900, 260)
	ui.Click("取消")
	ui.Advance(60 * time.Millisecond)
	backIn, ok := ui.Find("配置 " + catalog[0].Name)
	if !ok {
		t.Fatal("missing incoming agents page")
	}
	if mid := edgeInRange(false, int(backIn.X+backIn.W)+10, 900, 260); mid <= old+1 {
		t.Fatal("cancel sends old page left", old, mid, backIn)
	}
	ui.Advance(time.Second)
	settledBack, _ := ui.Find("配置 " + catalog[0].Name)
	if backIn.X >= settledBack.X-1 {
		t.Fatal("incoming agents page did not enter from left", backIn, settledBack)
	}
}

func TestConfigurationPanelFirstMountStaysInPlace(t *testing.T) {
	mounted := n.NewSignal(false)
	ui := n.NewTester(func() {
		n.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).Children(func() {
			n.Show(mounted.Get, func() {
				configurationTabPanel(func() (string, int) { return "first", 0 }, configurationPanelFit, func(_ string) {
					n.Text("First mounted page")
				})
			})
		})
	}, 400, 300)
	ui.Advance(time.Second)
	mounted.Set(true)
	ui.Frame()
	ui.Advance(50 * time.Millisecond)
	first, ok := ui.Find("First mounted page")
	if !ok {
		t.Fatal("initial page is outside its panel")
	}
	ui.Advance(300 * time.Millisecond)
	settled, _ := ui.Find("First mounted page")
	if first.X != settled.X {
		t.Fatal("first mount plays a tab-switch entrance", first, settled)
	}
}
