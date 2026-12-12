package ui

import (
	"image"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/ui/assets"
)

func TestSystemProfileBadgeAppearsInDeviceAndSetupLists(t *testing.T) {
	catalog := []domain.HarnessInfo{
		{ID: "codex", Name: "Codex", Configured: true, State: domain.RuntimeReady, Installation: &domain.RuntimeInstallation{},
			Account:      &domain.RuntimeAccount{Mode: "account", State: "authenticated"},
			ProfileModes: []domain.AgentProfileMode{domain.AgentProfileAccount}},
		{ID: "work", Name: "Codex 工作", Configured: true, State: domain.RuntimeReady, Installation: &domain.RuntimeInstallation{},
			Profile: &domain.AgentProfile{ID: "work", HarnessID: "codex", Name: "Codex 工作", Authorized: true}},
	}
	for _, scenario := range []struct {
		name        string
		firstRun    bool
		legacy      bool
		unavailable bool
	}{
		{name: "device"},
		{name: "migrated system Profile without a running Agent", unavailable: true},
		{name: "first run", firstRun: true},
		{name: "legacy configuration without profile creation capabilities", legacy: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			m := deviceUIModel()
			m.FirstRun = scenario.firstRun
			state := m.DeviceStates["local"]
			state.WorkerMinor = protocol.AgentProfileMinor
			state.ConnectionEpoch = ""
			state.Readiness.Harnesses = append([]domain.HarnessInfo(nil), catalog...)
			if scenario.legacy {
				state.WorkerMinor = protocol.AgentProfileMinor - 1
				state.Readiness.Harnesses[0].ProfileModes = nil
				state.Readiness.Harnesses[0].Configured = false
			}
			if scenario.unavailable {
				info := &state.Readiness.Harnesses[0]
				info.SystemProfile = true
				info.State, info.Account, info.Configured = domain.RuntimeUnavailable, nil, false
			}
			v := New(m, nil, "")
			if scenario.firstRun {
				m.SessionID = ""
			} else {
				v.devices, v.deviceSelected, v.deviceTab = true, "local", "agents"
			}
			ui := n.NewTester(v.View, 1100, 680)
			v.Sync()
			ui.Advance(time.Second)
			if scenario.firstRun {
				if err := ui.Click("这台 Mac"); err != nil {
					t.Fatal(err)
				}
				ui.Advance(time.Second)
			}
			badge, shown := ui.Find("系统")
			system, hasSystem := ui.Find("Codex")
			independent, hasIndependent := ui.Find("Codex 工作")
			if !shown || !hasSystem || !hasIndependent || badge.X < system.X+system.W-1 || badge.Y < system.Y-1 || badge.Y >= independent.Y {
				t.Fatal("system badge must sit on the native configuration's line", system, badge, independent, ui.Texts())
			}
			count := 0
			for _, label := range ui.Texts() {
				if label == "系统" {
					count++
				}
			}
			if count != 1 {
				t.Fatal("an independent Profile was marked as system-managed", ui.Texts())
			}
			if !scenario.legacy && !scenario.firstRun {
				if err := ui.Click("打开 Codex 配置"); err != nil {
					t.Fatal(err)
				}
				ui.Advance(time.Second)
				if !ui.HasText("常规") || v.deviceProfile != nil {
					t.Fatal("system Profile must open its existing Agent configuration", ui.Texts())
				}
			}
		})
	}
}

func TestAntigravityCatalogIconUsesBrandArtwork(t *testing.T) {
	ready := domain.Readiness{HarnessID: "antigravity", Harnesses: []domain.HarnessInfo{
		{ID: "antigravity", Name: "Antigravity", Icon: "antigravity"},
	}}
	icon := harnessIcon(ready.Descriptor())
	if icon == nil || icon == genericAgentIcon || icon == openAIBlossom {
		t.Fatal("Antigravity needs its own catalog icon")
	}
}

func TestRunMenuUsesSelectedHarnessCatalogAndHidesUnsupportedControls(t *testing.T) {
	m := layoutModel()
	m.SessionID = ""
	m.WorkerMinor = protocol.AgentProfileMinor
	m.Drafts["home"] = "keep draft"
	m.Readiness = domain.Readiness{HarnessID: "alpha", Harnesses: []domain.HarnessInfo{
		{ID: "alpha", Name: "Alpha Agent", State: "ready", ProfileModes: []domain.AgentProfileMode{domain.AgentProfileAccount}, Models: []domain.Model{{ID: "a", Name: "A model", Default: true, Efforts: []string{"normal"}, DefaultEffort: "normal", Fast: true}}, Permissions: []string{"limited"}, Plan: true},
		{ID: "beta", Name: "Beta Agent", State: "ready", Profile: &domain.AgentProfile{ID: "beta", HarnessID: "alpha", Name: "Beta Agent", Authorized: true}, Models: []domain.Model{{ID: "b", Name: "B model", Default: true}}, Permissions: []string{"ask"}, PermissionChoices: []domain.OptionChoice{{ID: "ask", Name: "先询问"}}},
	}}
	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1240, 820)
	v.Sync()
	ui.Advance(time.Second)
	if err := ui.Click("运行配置"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(300 * time.Millisecond)
	if !ui.HasText("Alpha Agent") || ui.HasText("Codex") {
		t.Fatal("menu contains hardcoded harness", ui.Texts())
	}
	if err := ui.Click("Agent"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(configurationTabDuration)
	if _, ok := ui.Find("系统"); !ok {
		t.Fatal("the Agent picker does not distinguish the system Profile", ui.Texts())
	}
	if err := ui.Click("Beta Agent"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(300 * time.Millisecond)
	if m.HarnessID() != "beta" || m.Config().Model != "b" || m.Drafts["home"] != "keep draft" {
		t.Fatal("selection did not bind run configuration")
	}
	if !ui.HasText("Beta Agent") || ui.HasText("推理强度") || ui.HasText("Plan") || ui.HasText("Fast") {
		t.Fatal("unsupported controls remain visible", ui.Texts())
	}
	if ui.HasText("Beta Agent · 系统") {
		t.Fatal("the independent choice inherited the system marker", ui.Texts())
	}
	if err := ui.Click("运行配置"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(300 * time.Millisecond)
	if !ui.HasText("先询问") {
		t.Fatal("permission label did not come from catalog", ui.Texts())
	}
}

func TestSessionRunMenuAllowsMidSessionHarnessSwitch(t *testing.T) {
	m := layoutModel()
	m.WorkerMinor = protocol.SessionHarnessSwitchMinor
	m.Readiness = domain.Readiness{HarnessID: "alpha", Harnesses: []domain.HarnessInfo{
		{ID: "alpha", Name: "Alpha Agent", State: domain.RuntimeReady,
			Models:       []domain.Model{{ID: "a", Name: "A model", Default: true}},
			Permissions:  []string{"limited"},
			Capabilities: domain.HarnessCapabilities{AcceptsHandoff: true}},
		{ID: "beta", Name: "Beta Agent", State: domain.RuntimeReady,
			Models:            []domain.Model{{ID: "b", Name: "B model", Default: true}},
			Permissions:       []string{"ask"},
			PermissionChoices: []domain.OptionChoice{{ID: "ask", Name: "先询问"}},
			Capabilities:      domain.HarnessCapabilities{AcceptsHandoff: true}},
		{ID: "gamma", Name: "Gamma Agent", State: domain.RuntimeReady,
			Models:       []domain.Model{{ID: "g", Name: "G model", Default: true}},
			Permissions:  []string{"default"},
			Capabilities: domain.HarnessCapabilities{AcceptsHandoff: false}},
	}}
	sid := m.SessionID
	for i := range m.Snapshot.Sessions {
		if m.Snapshot.Sessions[i].ID == sid {
			m.Snapshot.Sessions[i].HarnessID = "alpha"
			m.Snapshot.Sessions[i].Status = domain.ExecutionCompleted
			m.Snapshot.Sessions[i].Config = domain.RunConfig{Model: "a", Permission: "limited"}
		}
	}
	if d, ok := m.Details[sid]; ok {
		d.Session.HarnessID = "alpha"
		d.Session.Status = domain.ExecutionCompleted
		d.Session.Config = domain.RunConfig{Model: "a", Permission: "limited"}
		m.Details[sid] = d
	}
	m.Drafts["session:"+sid] = "keep session draft"

	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1240, 820)
	v.Sync()
	ui.Advance(time.Second)

	if err := ui.Click("运行配置"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(300 * time.Millisecond)
	if err := ui.Click("Agent"); err != nil {
		t.Fatal("expected Agent row to be clickable on idle session:", err)
	}
	ui.Advance(configurationTabDuration)
	if !ui.HasText("Beta Agent") || ui.HasText("Gamma Agent") {
		t.Fatalf("expected Beta Agent and no Gamma Agent in session switch menu, got %v", ui.Texts())
	}
	if err := ui.Click("Beta Agent"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(300 * time.Millisecond)
	if m.HarnessID() != "beta" || m.Config().Model != "b" || m.Drafts["session:"+sid] != "keep session draft" {
		t.Fatalf("mid-session Agent switch failed: harness=%q cfg=%+v draft=%q", m.HarnessID(), m.Config(), m.Drafts["session:"+sid])
	}
}

func TestSessionRunMenuCarriesRecentTargetProviderConfigAndPermission(t *testing.T) {
	m := layoutModel()
	m.WorkerMinor = protocol.SessionHarnessSwitchMinor
	m.Readiness = domain.Readiness{HarnessID: "alpha", Harnesses: []domain.HarnessInfo{
		{ID: "alpha", Name: "Alpha Agent", State: domain.RuntimeReady,
			Models:            []domain.Model{{ID: "a", Name: "A model", Default: true}},
			Permissions:       []string{"limited"},
			PermissionChoices: []domain.OptionChoice{{ID: "limited", Name: "受限"}},
			Capabilities:      domain.HarnessCapabilities{AcceptsHandoff: true}},
		{ID: "beta", Name: "Beta Agent", State: domain.RuntimeReady,
			Models: []domain.Model{
				{ID: "b", Name: "B base", Default: true, Efforts: []string{"medium"}, DefaultEffort: "medium"},
				{ID: "b-pro", Name: "B Pro", Efforts: []string{"medium", "high"}, DefaultEffort: "medium", Fast: true},
			},
			Permissions: []string{"ask", "yolo"},
			PermissionChoices: []domain.OptionChoice{
				{ID: "ask", Name: "先询问"},
				{ID: "yolo", Name: "完全信任"},
			},
			Plan:         true,
			Capabilities: domain.HarnessCapabilities{AcceptsHandoff: true}},
	}}
	sid := m.SessionID
	ws := m.WorkspaceID
	for i := range m.Snapshot.Sessions {
		if m.Snapshot.Sessions[i].ID == sid {
			m.Snapshot.Sessions[i].HarnessID = "alpha"
			m.Snapshot.Sessions[i].Status = domain.ExecutionCompleted
			m.Snapshot.Sessions[i].Config = domain.RunConfig{Model: "a", Permission: "limited"}
		}
	}
	m.Snapshot.Sessions = append(m.Snapshot.Sessions, domain.Session{
		ID:          "s-beta-prev",
		WorkspaceID: ws,
		HarnessID:   "beta",
		Status:      domain.ExecutionCompleted,
		Config:      domain.RunConfig{Model: "b-pro", Effort: "high", Permission: "yolo", Plan: true, Fast: true},
	})
	if d, ok := m.Details[sid]; ok {
		d.Session.HarnessID = "alpha"
		d.Session.Status = domain.ExecutionCompleted
		d.Session.Config = domain.RunConfig{Model: "a", Permission: "limited"}
		m.Details[sid] = d
	}

	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1240, 820)
	v.Sync()
	ui.Advance(time.Second)

	if err := ui.Click("运行配置"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(300 * time.Millisecond)
	if err := ui.Click("Agent"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(configurationTabDuration)
	if err := ui.Click("Beta Agent"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(300 * time.Millisecond)

	want := domain.RunConfig{Model: "b-pro", Effort: "high", Permission: "yolo", Plan: true, Fast: true}
	if got := m.Config(); m.HarnessID() != "beta" || got != want {
		t.Fatalf("UI Agent switch did not carry recent beta config/permission: harness=%q got=%+v want=%+v", m.HarnessID(), got, want)
	}
	if !ui.HasText("b-pro · high · Plan · Fast") || !ui.HasText("完全信任") {
		t.Fatalf("composer UI did not reflect carried model and permission: %v", ui.Texts())
	}
}

func TestHarnessColoredAndMonochromeIconSilhouettesMatch(t *testing.T) {
	type iconSpec struct {
		token string
		iconW float32
		iconH float32
	}
	specs := []struct {
		name     string
		slotSize float32
		scale    float32
		items    []iconSpec
	}{
		{
			name:     "mac-sidebar-16",
			slotSize: 16,
			scale:    2,
			items: []iconSpec{
				{"claude", 13.5, 13.5},
				{"openai", 13.5, 13.5},
				{"deepseek", 15, 11.2},
				{"antigravity", 13.5, 12.8},
			},
		},
		{
			name:     "ios-list-20",
			slotSize: 20,
			scale:    3,
			items: []iconSpec{
				{"claude", 17, 17},
				{"openai", 17, 17},
				{"deepseek", 19, 14.2},
				{"antigravity", 17, 16.1},
			},
		},
		{
			name:     "device-agent-22",
			slotSize: 22,
			scale:    2,
			items: []iconSpec{
				{"claude", 22 * 0.84, 22 * 0.84},
				{"openai", 22 * 0.84, 22 * 0.84},
				{"deepseek", 22 * 0.94, 22 * 0.70},
				{"antigravity", 22 * 0.84, 22 * 0.80},
			},
		},
	}

	renderGlyph := func(slotSize, scale, iconW, iconH float32, token string, colored bool) *image.RGBA {
		left := (slotSize - iconW) / 2
		top := (slotSize - iconH) / 2
		tester := n.NewTester(func() {
			c := n.Current()
			t := c.Theme()
			n.Box().Style(s.Width(slotSize), s.Height(slotSize), s.Background(s.Hex("#FFFFFF"))).Children(func() {
				if token == "antigravity" && colored {
					n.Image(assets.AntigravityColor).Style(s.Position(s.Absolute), s.Left(left), s.Top(top), s.Width(iconW), s.Height(iconH)).Role(n.RoleNone)
					return
				}
				icon := harnessIcon(domain.HarnessDescriptor{Icon: token})
				ink := s.Hex("#71717A")
				if colored {
					if brand, ok := assets.HarnessBrandColor(token, t.Dark); ok {
						ink = brand
					}
				}
				n.Icon(icon).Style(s.Position(s.Absolute), s.Left(left), s.Top(top), s.Width(iconW), s.Height(iconH), s.TextColor(ink)).Role(n.RoleNone)
			})
		}, slotSize, slotSize)
		tester.SetScale(scale)
		tester.Frame()
		return tester.Image()
	}

	// Measure ink silhouette on a pure white (#FFFFFF) canvas: any pixel that differs
	// noticeably from white belongs to the rendered glyph silhouette.
	measureSilhouette := func(img *image.RGBA) (rect image.Rectangle, mask []bool) {
		b := img.Bounds()
		w, h := b.Dx(), b.Dy()
		mask = make([]bool, w*h)
		minX, minY, maxX, maxY := w, h, -1, -1
		for y := range h {
			for x := range w {
				px := img.RGBAAt(b.Min.X+x, b.Min.Y+y)
				delta := max(255-int(px.R), max(255-int(px.G), 255-int(px.B)))
				if delta >= 12 {
					mask[y*w+x] = true
					minX = min(minX, x)
					minY = min(minY, y)
					maxX = max(maxX, x)
					maxY = max(maxY, y)
				}
			}
		}
		if maxX < minX {
			return image.Rectangle{}, mask
		}
		return image.Rect(minX, minY, maxX+1, maxY+1), mask
	}

	for _, sc := range specs {
		for _, item := range sc.items {
			monoImg := renderGlyph(sc.slotSize, sc.scale, item.iconW, item.iconH, item.token, false)
			colorImg := renderGlyph(sc.slotSize, sc.scale, item.iconW, item.iconH, item.token, true)
			monoRect, monoMask := measureSilhouette(monoImg)
			colorRect, colorMask := measureSilhouette(colorImg)

			inter, union := 0, 0
			for i := range monoMask {
				if monoMask[i] && colorMask[i] {
					inter++
				}
				if monoMask[i] || colorMask[i] {
					union++
				}
			}
			iou := float64(inter) / float64(max(union, 1))
			if monoRect.Empty() || colorRect.Empty() {
				t.Fatalf("%s/%s: empty glyph silhouette mono=%v color=%v", sc.name, item.token, monoRect, colorRect)
			}
			if math.Abs(float64(monoRect.Dx()-colorRect.Dx())) > 1 || math.Abs(float64(monoRect.Dy()-colorRect.Dy())) > 1 ||
				math.Abs(float64(monoRect.Min.X-colorRect.Min.X)) > 1 || math.Abs(float64(monoRect.Min.Y-colorRect.Min.Y)) > 1 {
				t.Errorf("%s/%s: silhouette bounds mismatch mono=%v color=%v", sc.name, item.token, monoRect, colorRect)
			}
			if iou < 0.95 {
				t.Errorf("%s/%s: silhouette IoU too low: %.4f (mono=%v color=%v)", sc.name, item.token, iou, monoRect, colorRect)
			}
		}
	}
}
