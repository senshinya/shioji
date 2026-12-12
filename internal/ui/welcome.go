package ui

import (
	"encoding/json"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"strconv"
	"strings"
	"time"
)

type welcomeStep uint8

const (
	welcomeDevice welcomeStep = iota
	welcomeSSH
	welcomeAgents
	welcomeAgentOptions
	welcomeArtideck
	welcomeWorkspace
	welcomeImport
	welcomeDone
	welcomeTailnetJoin
	welcomeTailnetPeers
)

type welcomeRoute uint8

const (
	welcomeRouteLocal welcomeRoute = iota
	welcomeRouteSSH
	welcomeRouteTailnet
)

type welcomeFooterSpec struct {
	back, next     string
	disabled       bool
	onBack, onNext func()
}

type welcomeFlow struct {
	icon            app.DeviceIcon
	footer          func()
	collectFooter   bool
	footerSlot      *n.Signal[*welcomeFooterSpec]
	workspace       domain.Workspace
	contentTop      float32
	changed         time.Time
	step            welcomeStep
	key, error      string
	route           welcomeRoute
	agents          *deviceAgentEditor
	localAgents     *deviceAgentEditor
	remoteAgents    map[string]*deviceAgentEditor
	directSSH       welcomeSSHInput
	tailnetSSH      map[string]welcomeSSHInput
	sshOptions      bool
	workspaceOwner  string
	workspaceDrafts map[string]welcomeWorkspaceInput
	agentDrafts     map[welcomeAgentKey]welcomeAgentInput
	name, directory string
	directories     []welcomeDirectory
	nextDirectory   int
	busy            bool
	width           float32
}

type welcomeAgentKey struct{ device, harness string }
type welcomeAgentInput struct {
	path, tab string
	draft     runtimeOptionDraft
}

// These are only connection form drafts. Verified host keys, authentication,
// service preparation and requests remain owned by the shared SSH flow.
type welcomeSSHInput struct {
	icon               app.DeviceIcon
	target, name, port string
	options            bool
}

type welcomeWorkspaceInput struct {
	workspace       domain.Workspace
	name, directory string
	directories     []welcomeDirectory
	nextDirectory   int
}
type welcomeDirectory struct {
	id      int
	path    string
	removed time.Time
	added   bool
}

func (v *View) setupFlow() *welcomeFlow {
	if v.welcome == nil {
		v.welcome = &welcomeFlow{key: "local", width: 560}
	}
	return v.welcome
}
func (v *View) welcomeStep(step welcomeStep, direction float32) {
	f := v.setupFlow()
	if f.step == step {
		return
	}
	f.step, f.changed = step, migrationNow()
	f.error = ""
	v.bump(v.signals().welcomeRev, v.signals().devicesRev)
	v.Sync()
}
func (v *View) welcomeView(t *n.Theme) {
	c := n.Current()
	f := v.setupFlow()
	size := c.Size()
	if f.localAgents != nil && f.key == "local" && (f.step == welcomeAgents || f.step == welcomeAgentOptions) {
		v.syncWelcomeLocalAgents()
	}
	widthFn := func() float32 {
		w := min(float32(560), max(float32(0), size.Get().Width-40))
		f.width = w
		return w
	}
	// Initialize width synchronously for children that read f.width on first pass.
	f.width = min(float32(560), max(float32(0), size.Peek().Width-40))
	topTarget := func() float32 {
		_ = v.signals().welcomeRev.Get()
		height := size.Get().Height
		top := max(float32(112), min(height/2-208, 256))
		if f.step == welcomeImport {
			top = 112
		}
		// Preserve room for the form and footer in short or zoomed windows.
		return min(top, max(float32(56), height-300))
	}
	topAnim := n.AnimateTo(topTarget, motionAnimation(configurationTabDuration))
	n.Column().Key("welcome").Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(s.Palette.Background),
		s.Dynamic(func() s.Attr {
			if c.Preferences().ReduceMotion {
				return s.Exit(s.X(float32(0)))
			}
			return s.Exit(s.X(-size.Get().Width))
		}),
		n.Animate(&n.Transition{Pose: true, Animation: motionAnimation(260 * time.Millisecond)}),
	).Children(func() {
		n.Row().Style(s.Width(s.Fill), s.Height(56)).DragWindow()
		n.ScrollView().Key("welcome-scroll").Style(
			s.Width(s.Fill),
			s.Grow(1),
			s.PaddingTop(func() float32 {
				top := topAnim.Get()
				f.contentTop = top
				return top - 56
			}),
			s.PaddingBottom(24),
		).Children(func() {
			n.Column().Style(s.Width(widthFn), s.AlignSelf(s.Center)).Label("欢迎内容").Children(func() {
				v.welcomeSteps(t, f, false)
				v.welcomeStage(t, f, false)
			})
		})
	})
}
func (v *View) welcomeSupportsImport(key string) bool {
	return key != "" && len(v.importHarnesses(key)) > 0
}
func (v *View) welcomeSteps(t *n.Theme, f *welcomeFlow, add bool) {
	n.DynamicOn(func() any {
		return [4]any{
			v.signals().welcomeRev.Get(),
			v.signals().devicesRev.Get(),
			v.signals().tailnetRev.Get(),
			v.signals().route.Get(),
		}
	}, func(_ any) {
		index := 0
		if f.step == welcomeAgents || f.step == welcomeAgentOptions {
			index = 1
		}
		hasArtideckStep := !add && f.key != "" && v.deviceState(f.key).WorkerMinor >= protocol.ArtideckMinor
		labels := []string{"设备", "Agent", "工作区", "导入"}
		if hasArtideckStep {
			labels = []string{"设备", "Agent", "Artideck", "工作区", "导入"}
			if f.step == welcomeArtideck {
				index = 2
			}
			if f.step == welcomeWorkspace {
				index = 3
			}
			if f.step == welcomeImport {
				index = 4
			}
			if f.step != welcomeImport && index >= 1 && !v.welcomeSupportsImport(f.key) {
				labels = labels[:4]
			}
		} else {
			if f.step == welcomeWorkspace {
				index = 2
			}
			if f.step == welcomeImport {
				index = 3
			}
			if !add && f.step != welcomeImport && index >= 1 && f.key != "" && !v.welcomeSupportsImport(f.key) {
				labels = labels[:3]
			}
		}
		if add {
			labels = []string{"连接", "Agent"}
			if v.sshCheck == sshSelecting || v.sshCheck == sshSaving {
				index = 1
			}
		}
		gap := float32(20)
		if !add || f.step == welcomeTailnetJoin || f.step == welcomeTailnetPeers {
			gap = 12
		}
		stepBusy := f.busy || f.agents != nil && f.agents.busy || v.sshCheck.busy()
		substep := ""
		if !add && index == 0 {
			switch f.step {
			case welcomeTailnetJoin:
				substep = " · Tailnet"
			case welcomeTailnetPeers:
				substep = " · 选择节点"
			case welcomeSSH:
				substep = " · SSH"
			}
		}
		n.Row().Style(s.Width(s.Fill), s.Height(20), s.Gap(10), s.Align(s.Baseline), s.Margin(0, 0, gap, 0)).Children(func() {
			for i, label := range labels {
				if i > 0 {
					inlineSymbol(disclosureRight, label, n.Font{Family: t.Font, Size: 12, Weight: 400}, 10, s.Palette.TextMuted)
				}
				switch {
				case i < index && !add:
					stepIdx := i
					btn := control(4).Key("step:"+label).Style(s.Height(20), s.Padding(0, 4, 0, 4), s.Margin(0, -4, 0, -4)).Label("返回" + label).Disabled(stepBusy).Children(func() {
						n.Row().Style(s.Gap(4), s.Align(s.Baseline)).Children(func() {
							inlineSymbol(check, label, n.Font{Family: t.Font, Size: 12, Weight: 400}, 11, s.Palette.TextMuted)
							n.Text(label).Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
						})
					})
					btn.OnClick(func() {
						v.jumpToWelcomeStep(f, stepIdx)
					})
				case i < index:
					n.Row().Style(s.Gap(4), s.Align(s.Baseline)).Children(func() {
						inlineSymbol(check, label, n.Font{Family: t.Font, Size: 12, Weight: 400}, 11, s.Palette.TextMuted)
						n.Text(label).Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
					})
				case i == index:
					n.Row().Style(s.Align(s.Baseline)).Children(func() {
						n.Text(label).Style(s.FontSize(12), s.FontWeight(500), s.FixedLineHeight(20), s.TextColor(s.Palette.Text))
						if substep != "" {
							n.Text(substep).Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
						}
					})
				default:
					n.Text(label).Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), s.Opacity(.6))
				}
			}
		})
	})
}
func (v *View) jumpToWelcomeStep(f *welcomeFlow, stepIndex int) {
	switch stepIndex {
	case 0:
		if f.agents != nil {
			f.agents.openID = ""
		}
		if f.key == "" || f.key != "local" {
			f.key = ""
			v.sshCheck = sshEditing
			v.welcomeStep(welcomeSSH, -1)
		} else {
			v.welcomeStep(welcomeDevice, -1)
		}
	case 1:
		if f.agents != nil {
			f.agents.openID = ""
		}
		v.welcomeStep(welcomeAgents, -1)
	case 2:
		v.welcomeStep(welcomeWorkspace, -1)
	}
}
func (v *View) welcomeHeading(t *n.Theme, title, key string, device bool) {
	gap := float32(configurationHeadingGap)
	if v.Model.FirstRun {
		gap = 12
	}
	fontSize := float32(14)
	if v.Model.FirstRun {
		fontSize = configurationTitleSize
	}
	n.Row().Style(s.Width(s.Fill), s.MinHeight(configurationTitleLine), s.Align(s.Baseline), s.Gap(16), s.Margin(0, 0, gap, 0)).Children(func() {
		n.Text(title).Style(s.FontSize(fontSize), s.FontWeight(400), s.FixedLineHeight(configurationTitleLine), s.Grow(1))
		if device {
			v.welcomeDeviceIcon(t, key, "设备图标", true)
		}
	})
}
func setupRow(label string, body func()) {
	configurationFormRow(label, configurationSetupForm, body)
}
func setupField(label string, value *n.Signal[string], placeholder string, disabled bool) *n.TextInputElement {
	field := configurationTextField(value).Placeholder(placeholder)
	field.Label(label).Disabled(disabled).Style(s.Background(s.Palette.Background))
	return field
}
func (v *View) welcomeFooter(back, next string, disabled bool, onBack, onNext func()) {
	f := v.setupFlow()
	spec := &welcomeFooterSpec{
		back:     back,
		next:     next,
		disabled: disabled,
		onBack:   onBack,
		onNext:   onNext,
	}
	if f.footerSlot != nil {
		n.Watch(func() *welcomeFooterSpec { return spec }, func(nextSpec, _ *welcomeFooterSpec) {
			f.footerSlot.Set(nextSpec)
		})
		return
	}
	specSig := n.NewSignalFunc(spec, func(a, b *welcomeFooterSpec) bool { return a == nil && b == nil })
	v.renderWelcomeFooter(specSig)
}
func welcomeFooterHasArrow(next string) bool {
	return next == "继续" || next == "下一步" || next == "开始使用" || next == "连接并准备服务" || next == "添加设备"
}
func (v *View) renderWelcomeFooter(specSig *n.Signal[*welcomeFooterSpec]) {
	c := n.Current()
	f := v.setupFlow()
	n.Row().Key("welcome-footer").Style(
		s.Width(s.Fill),
		s.MinHeight(32),
		s.Justify(s.SpaceBetween),
		s.Align(s.Center),
		s.Margin(configurationSectionGap, 0, 0, 0),
	).Children(func() {
		n.DynamicOn(func() string {
			if spec := specSig.Get(); spec != nil {
				return spec.back
			}
			return ""
		}, func(_ string) {
			spec := specSig.Peek()
			if spec == nil || spec.back == "" {
				n.Spacer().Style(s.Grow(1))
				return
			}
			configurationAction(spec.back).Style(s.MarginStart(-8)).Disabled(func() bool {
				_ = v.signals().welcomeRev.Get()
				_ = v.signals().devicesRev.Get()
				return v.setupFlow().busy || v.setupFlow().agents != nil && v.setupFlow().agents.busy
			}).OnClick(func() {
				if cur := specSig.Peek(); cur != nil && cur.onBack != nil {
					cur.onBack()
				}
			})
		})
		button := n.PrimaryButton("").Style(
			s.Height(32),
			s.Padding(0, 14, 0, 14),
			s.Radius(6),
			n.Animate(&n.Transition{
				Size:      true,
				Colors:    true,
				Animation: motionAnimation(160 * time.Millisecond),
			}),
		).Label(func() string {
			if spec := specSig.Get(); spec != nil {
				return spec.next
			}
			return ""
		}).Disabled(func() bool {
			spec := specSig.Get()
			return spec == nil || spec.disabled
		}).Children(func() {
			n.Row().Style(s.Gap(8), s.Align(s.Baseline)).Children(func() {
				n.Text(func() string {
					if spec := specSig.Get(); spec != nil {
						return spec.next
					}
					return ""
				}).Key("action-label").Style(
					s.FontSize(13),
					s.FontWeight(400),
					s.FixedLineHeight(20),
					s.SingleLine(true),
				)
				n.Show(func() bool {
					spec := specSig.Get()
					return spec != nil && welcomeFooterHasArrow(spec.next)
				}, func() {
					n.Box().Style(fadeStyle(140 * time.Millisecond)).Children(func() {
						inlineSymbol(disclosureRight, "继续", n.Font{Family: n.Untrack(c.Theme).Font, Size: 13, Weight: 400}, 14, s.Palette.AccentText)
					})
				})
			})
		})
		_ = f
		button.OnClick(func() {
			if spec := specSig.Peek(); spec != nil && spec.onNext != nil {
				spec.onNext()
			}
		})
	})
}
func (v *View) welcomeError(message string) {
	v.welcomeErrorDynamic(func() string { return message })
}
func (v *View) welcomeErrorDynamic(msg func() string) {
	last := n.NewSignal(n.Untrack(msg))
	n.Watch(msg, func(m, _ string) {
		if m != "" {
			last.Set(m)
		}
	})
	box := n.Column().Key("setup-error").Style(s.Width(s.Fill), s.Overflow(s.Clip))
	animatedContentHeight(box, func() bool { return msg() != "" }, 180*time.Millisecond, func() {
		n.Column().Style(s.Width(s.Fill), s.Padding(10, 0, 0, 0)).Children(func() {
			n.Dynamic(func() {
				configurationInlineError("", last.Get(), "", nil)
			})
		})
	})
}
func (v *View) welcomePage(t *n.Theme, f *welcomeFlow, step welcomeStep, add bool) {
	c := n.Current()
	size := c.Size()
	switch step {
	case welcomeDevice:
		v.welcomeHeading(t, "选择执行位置", "", false)
		n.Column().Style(s.Width(s.Fill)).Children(func() {
			for _, entry := range []struct {
				name string
				icon *n.SVG
				open func()
			}{
				{"这台 Mac", v.deviceGlyph("local"), v.beginWelcomeLocal},
				{"通过 SSH 连接", terminalIcon, v.beginWelcomeSSH},
				{"从 Tailnet 添加", tailscaleMark, v.beginTailnet},
			} {
				entry := entry
				control(6).Key("welcome-entry:"+entry.name).Style(
					s.Width(func() float32 {
						_ = size.Get()
						return f.width + 16
					}),
					s.Margin(0, -8, 0, -8),
					s.Height(48),
					s.Padding(0, 8, 0, 8),
				).Label(entry.name).Children(func() {
					n.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Baseline)).Children(func() {
						inlineIconText(entry.icon, entry.name, n.Font{Family: t.Font, Size: 13, Weight: 400}, 16, 12, s.Palette.Text)
						n.Spacer().Style(s.Grow(1))
						inlineSymbol(disclosureRight, entry.name, n.Font{Family: t.Font, Size: 13, Weight: 400}, 14, s.Palette.TextMuted)
					})
				}).OnClick(func() {
					entry.open()
				})
			}
		})
	case welcomeTailnetJoin:
		v.tailnetJoinPage(t)
	case welcomeTailnetPeers:
		v.tailnetPeerPage(t)
	case welcomeSSH:
		v.welcomeHeading(t, "连接设备", f.key, true)
		v.welcomeSSHFields(t, f)
	case welcomeAgents:
		v.welcomeHeading(t, "选择 Agent", f.key, true)
		v.welcomeAgents(t, f, add)
	case welcomeAgentOptions:
		v.welcomeAgentOptions(t, f, add)
	case welcomeArtideck:
		v.welcomeArtideck(t, f)
	case welcomeWorkspace:
		v.welcomeWorkspace(t, f)
	case welcomeImport:
		v.welcomeHeading(t, "导入会话", f.key, true)
		n.Column().Style(
			s.Width(s.Fill),
			s.Height(func() float32 {
				return max(float32(240), size.Get().Height-f.contentTop-112)
			}),
		).Children(func() {
			if v.conversationImport != nil {
				v.conversationImportBody(t, v.conversationImport)
			}
		})
	}
}

func (v *View) beginWelcomeLocal() {
	f := v.setupFlow()
	v.saveWelcomeSSHInput()
	v.cancelSSHCheck()
	v.sshTailnetPeer = ""
	f.route, f.key = welcomeRouteLocal, "local"
	v.syncWelcomeLocalAgents()
	f.agents = f.localAgents
	v.welcomeStep(welcomeAgents, 1)
}

func carryWelcomeAgentSelections(next, previous *deviceAgentEditor) {
	if previous == nil {
		return
	}
	for i := range next.catalog {
		info := &next.catalog[i]
		for _, old := range previous.catalog {
			if old.ID == info.ID {
				info.Configured = old.Configured
				next.paths[info.ID] = previous.paths[info.ID]
				next.options[info.ID] = previous.options[info.ID]
				break
			}
		}
	}
}

func (v *View) syncWelcomeLocalAgents() {
	f, state := v.setupFlow(), v.deviceState("local")
	if f.localAgents != nil && f.localAgents.epoch == state.ConnectionEpoch {
		return
	}
	previous := f.localAgents
	if previous != nil && previous.openID != "" {
		v.keepWelcomeAgentDraft(previous, previous.openID)
	}
	catalog := state.Readiness.Harnesses
	if len(catalog) == 0 && previous != nil {
		catalog = previous.catalog
	}
	e := agentEditor(append([]domain.HarnessInfo(nil), catalog...))
	carryWelcomeAgentSelections(e, previous)
	e.epoch = state.ConnectionEpoch
	f.localAgents, f.agents = e, e
	if previous != nil && previous.openID != "" {
		for _, info := range e.catalog {
			if info.ID == previous.openID {
				v.openWelcomeAgent(info)
				break
			}
		}
	}
	if v.Controller == nil || !state.Connected || state.ConnectionPhase == app.ConnectionSyncing {
		return
	}
	e.loading = true
	epoch := state.ConnectionEpoch
	if !v.do(app.Job{ConnectionID: "local", Method: "runtime.catalog", Apply: func(m *app.Model, b json.RawMessage, err error) {
		if v.welcome != f || f.localAgents != e || v.deviceState("local").ConnectionEpoch != epoch {
			return
		}
		e.loading = false
		if err != nil {
			e.error = err.Error()
			v.bump(v.signals().welcomeRev, v.signals().devicesRev)
			return
		}
		var ready domain.Readiness
		if json.Unmarshal(b, &ready) != nil {
			e.error = "设备返回的 Agent 列表无效"
			v.bump(v.signals().welcomeRev, v.signals().devicesRev)
			return
		}
		next := agentEditor(ready.Harnesses)
		carryWelcomeAgentSelections(next, e)
		e.catalog, e.paths, e.options, e.optionSupport = next.catalog, next.paths, next.options, next.optionSupport
		if f.key == "local" && f.agents == e && f.step == welcomeAgentOptions {
			for _, info := range e.catalog {
				if info.ID == e.openID {
					v.openWelcomeAgent(info)
					return
				}
			}
			v.welcomeStep(welcomeAgents, -1)
			return
		}
		v.bump(v.signals().welcomeRev, v.signals().devicesRev)
	}}) {
		e.loading = false
		e.error = "设备操作繁忙，请重试"
		v.bump(v.signals().welcomeRev, v.signals().devicesRev)
	}
}

func (v *View) welcomeAgentDraftKey(id string) welcomeAgentKey {
	device := v.Model.ConnectionDeviceID(v.setupFlow().key)
	if v.setupFlow().key == "" {
		device = v.sshSetup.Info.DeviceID
	}
	return welcomeAgentKey{device, id}
}

func (v *View) keepWelcomeAgentDraft(e *deviceAgentEditor, id string) {
	f := v.setupFlow()
	if f.agentDrafts == nil {
		f.agentDrafts = map[welcomeAgentKey]welcomeAgentInput{}
	}
	draft := e.draft
	draft.environment = append([]runtimeEnvironmentDraft(nil), draft.environment...)
	f.agentDrafts[v.welcomeAgentDraftKey(id)] = welcomeAgentInput{e.path, e.tab, draft}
}

func (v *View) openWelcomeAgent(info domain.HarnessInfo) {
	f := v.setupFlow()
	e := f.agents
	e.edit(info)
	e.setup, e.tab = true, "常规"
	if draft, ok := f.agentDrafts[v.welcomeAgentDraftKey(info.ID)]; ok {
		e.path, e.tab, e.draft = draft.path, draft.tab, draft.draft
	}
	v.welcomeStep(welcomeAgentOptions, 1)
}

func (v *View) saveWelcomeSSHInput() {
	f := v.setupFlow()
	draft := welcomeSSHInput{icon: f.icon, target: v.sshTarget, name: v.sshName, port: v.sshPort, options: f.sshOptions}
	if f.route == welcomeRouteSSH {
		f.directSSH = draft
	} else if f.route == welcomeRouteTailnet && v.sshTailnetPeer != "" {
		if f.tailnetSSH == nil {
			f.tailnetSSH = map[string]welcomeSSHInput{}
		}
		f.tailnetSSH[v.sshTailnetPeer] = draft
	}
}

func (v *View) beginWelcomeSSH() {
	f := v.setupFlow()
	v.saveWelcomeSSHInput()
	v.cancelSSHCheck()
	f.route, f.key = welcomeRouteSSH, ""
	v.sshTailnetPeer, v.sshError, v.sshCheck = "", "", sshEditing
	draft := f.directSSH
	f.icon = draft.icon
	v.sshTarget, v.sshName, v.sshPort, f.sshOptions = draft.target, draft.name, draft.port, draft.options
	v.welcomeStep(welcomeSSH, 1)
}
func (v *View) finishWelcome() {
	v.conversationImport = nil
	f := v.setupFlow()
	f.step = welcomeDone
	f.changed = migrationNow()
	v.Model.FirstRun = false
	v.home()
	v.focusComposer = true
	v.bump(v.signals().welcomeRev, v.signals().sidebarRev, v.signals().devicesRev)
	v.Sync()
}
func (v *View) welcomeSSHFields(t *n.Theme, f *welcomeFlow) {
	c := n.Current()
	size := c.Size()
	v.syncSSHSetupTerminal()
	disabledFn := func() bool {
		_ = v.signals().welcomeRev.Get()
		_ = v.signals().devicesRev.Get()
		return v.sshCheck.busy() || v.sshCheck == sshAwaitingTrust || v.sshCheck == sshConfiguring || v.sshCheck == sshLegacyUpgrade || v.sshCheck == sshMigrating || v.sshCheck == sshPreparing
	}
	targetSig := v.stringSignal("welcome-ssh-target", &v.sshTarget)
	nameSig := v.stringSignal("welcome-ssh-name", &v.sshName)
	portSig := v.stringSignal("welcome-ssh-port", &v.sshPort)
	openSig := v.boolSignal("welcome-ssh-options", &f.sshOptions)

	n.Show(func() bool {
		_ = v.signals().welcomeRev.Get()
		_ = v.signals().devicesRev.Get()
		return !v.Model.FirstRun && (f.route == welcomeRouteTailnet || v.sshTailnetPeer != "")
	}, func() {
		n.Row().Key("tailnet-step-back").Style(s.Width(s.Fill), s.Margin(0, 0, 8, 0)).Children(func() {
			configurationBackAction("重新选择 Tailnet 设备", "返回选择网络设备").Disabled(disabledFn).OnClick(func() {
				v.saveWelcomeSSHInput()
				v.cancelSSHCheck()
				v.sshCheck = sshEditing
				v.welcomeStep(welcomeTailnetPeers, -1)
			})
		})
	})
	setupRow("SSH 地址", func() {
		field := setupField("SSH 地址", targetSig, "用户名@主机或别名", false)
		field.Disabled(disabledFn)
		n.Show(func() bool {
			_ = v.signals().welcomeRev.Get()
			target := strings.TrimSpace(targetSig.Get())
			return v.sshTailnetPeer != "" && target != "" && !strings.Contains(target, "@")
		}, func() {
			n.Text(func() string {
				return "若目标 Mac 用户名与本机不同，请填写 用户名@" + strings.TrimSpace(targetSig.Get())
			}).Style(s.FontSize(11), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted), s.Padding(4, 0, 0, 0))
		})
	})
	toggle := control().Key("connection-options-toggle").Style(
		s.Width(func() float32 {
			_ = size.Get()
			return f.width + 16
		}),
		s.Margin(0, -8, 0, -8),
		s.Height(40),
		s.Padding(0, 8, 0, 8),
	).Label("连接选项").Children(func() {
		n.Row().Style(s.Width(s.Fill), s.Align(s.Baseline)).Children(func() {
			n.Text("连接选项").Style(s.FontSize(13), s.FixedLineHeight(20), s.Grow(1), s.TextColor(s.Palette.TextMuted))
			inlineSymbolRotated(chevron, "连接选项", n.Font{Family: t.Font, Size: 13, Weight: 400}, 16, s.Palette.TextMuted, motionAnimation(160*time.Millisecond), func() float32 {
				if openSig.Get() {
					return 0
				}
				return -90
			})
		})
	})
	toggle.Disabled(disabledFn).OnClick(func() {
		openSig.Set(!openSig.Peek())
	})
	frame := n.Column().Key("connection-options").Style(s.Width(s.Fill), s.Overflow(s.Clip))
	animatedContentHeight(frame, openSig.Get, 240*time.Millisecond, func() {
		setupRow("设备名称", func() {
			setupField("远程设备名称", nameSig, "自动识别", false).Disabled(disabledFn)
		})
		setupRow("SSH 端口", func() {
			setupField("SSH 端口", portSig, "默认", false).Disabled(disabledFn)
		})
	})
	v.sshSetupContent(t)
	v.sshServiceContent(t)
	v.welcomeErrorDynamic(func() string {
		_ = v.signals().welcomeRev.Get()
		_ = v.signals().devicesRev.Get()
		return v.sshError
	})
	n.DynamicOn(func() any {
		return [3]any{
			v.signals().welcomeRev.Get(),
			v.signals().devicesRev.Get(),
			strings.TrimSpace(targetSig.Get()) == "",
		}
	}, func(_ any) {
		disabled := v.sshCheck.busy() || v.sshCheck == sshAwaitingTrust || v.sshCheck == sshConfiguring || v.sshCheck == sshLegacyUpgrade || v.sshCheck == sshMigrating || v.sshCheck == sshPreparing
		label := "连接并准备服务"
		if disabled {
			label = "正在连接"
		}
		if v.sshCheck == sshAwaitingTrust {
			label = "信任并继续"
		}
		if v.sshCheck == sshNeedsKey {
			label = "设置 SSH 密钥"
		}
		if v.sshCheck == sshConfiguring {
			label = "正在设置密钥"
		}
		migrationDisabled := false
		if v.sshCheck == sshLegacyUpgrade || v.sshCheck == sshMigrating {
			label, migrationDisabled = migrationAction(v.setupMigration())
		}
		if v.sshCheck == sshPreparing && v.currentServicePreparation() != nil {
			label, migrationDisabled = servicePreparationAction(v.currentServicePreparation())
			if v.preparationUI(v.currentServicePreparation()).pending && v.preparationUI(v.currentServicePreparation()).from == app.ServiceWaiting {
				label = "等待空闲"
				migrationDisabled = true
			}
		}
		back := "返回"
		if !v.Model.FirstRun {
			back = "取消"
		}
		nextDisabled := disabled && v.sshCheck != sshAwaitingTrust && v.sshCheck != sshLegacyUpgrade && v.sshCheck != sshMigrating && v.sshCheck != sshPreparing || migrationDisabled || v.Controller == nil || strings.TrimSpace(v.sshTarget) == ""
		v.welcomeFooter(back, label, nextDisabled, func() {
			if !v.Model.FirstRun {
				v.dismissDeviceSetup()
				return
			}
			v.saveWelcomeSSHInput()
			v.cancelSSHCheck()
			if f.route == welcomeRouteTailnet || v.sshTailnetPeer != "" {
				v.welcomeStep(welcomeTailnetPeers, -1)
			} else if v.Model.FirstRun {
				f.key = "local"
				v.welcomeStep(welcomeDevice, -1)
			} else {
				v.welcome = nil
				v.bump(v.signals().welcomeRev, v.signals().devicesRev)
				v.Sync()
			}
		}, func() {
			if v.sshCheck == sshPreparing {
				v.retryServicePreparation()
			} else if v.sshCheck == sshLegacyUpgrade || v.sshCheck == sshMigrating {
				v.performMigrationAction(v.setupMigration())
			} else if v.sshCheck == sshNeedsKey {
				v.startSSHKeySetup()
			} else {
				v.checkSSHDevice()
			}
			if v.sshCheck.busy() || v.sshCheck == sshConfiguring {
				openSig.Set(false)
			}
			v.bump(v.signals().welcomeRev, v.signals().devicesRev)
		})
	})
}
func (v *View) welcomeAgents(t *n.Theme, f *welcomeFlow, add bool) {
	c := n.Current()
	size := c.Size()
	catalogFrame := n.Column().Key("agent-catalog").Style(
		s.Width(func() float32 {
			_ = size.Get()
			return f.width + 16
		}),
		s.Margin(0, -8, 0, -8),
		s.Overflow(s.Clip),
	)
	animatedContentHeight(catalogFrame, func() bool { return true }, 200*time.Millisecond, func() {
		n.DynamicOn(func() any {
			return [2]uint64{v.signals().welcomeRev.Get(), v.signals().devicesRev.Get()}
		}, func(_ any) {
			e := f.agents
			if e == nil {
				n.Text("正在检测").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				return
			}
			state := v.deviceState(f.key)
			phase := connectionPhase(state.Connected, state.ConnectionPhase, state.Paths)
			connected := f.key != "" && state.Connected && phase == app.ConnectionIdle || v.sshCheck == sshSelecting || v.sshCheck == sshSaving
			n.Column().Style(s.Width(s.Fill), s.Padding(0, 8, 0, 8)).Children(func() {
				shown := 0
				for i := range e.catalog {
					info := &e.catalog[i]
					if info.IsCustomProfileProvider() {
						continue
					}
					shown++
					infoVal := *info
					header := n.Row().Key(info.ID).Style(
						s.Width(func() float32 {
							_ = size.Get()
							return f.width + 16
						}),
						s.Margin(0, -8, 0, -8),
						s.Padding(0, 8, 0, 8),
						s.Height(56),
						s.Gap(12),
						s.Align(s.Center),
						s.Radius(6),
						fadeStyle(160*time.Millisecond),
					)
					controlFeedback(header, 6)
					header.Children(func() {
						label := runtimeSetupLabel(infoVal, connected)
						if e.loading {
							label = "正在检测"
						} else if !connected && phase != app.ConnectionIdle {
							label = connectionPhaseLabel(phase)
						}
						n.ButtonBase().Key("open").Style(s.Height(48), s.Grow(1)).Label("配置 " + infoVal.Name).Disabled(e.busy || e.loading || infoVal.Installation == nil).Children(func() {
							n.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Baseline)).Children(func() {
								inlineIconText(harnessIcon(domain.HarnessDescriptor{ID: infoVal.ID, Name: infoVal.Name, Icon: infoVal.Icon}), infoVal.Name, n.Font{Family: t.Font, Size: 13, Weight: 400}, 20, 12, s.Palette.Text).
									Style(s.MinWidth(0), s.Shrink(1)).TooltipTruncated()
								systemProfileBadge(infoVal)
								n.Spacer().Style(s.Grow(1))
								n.Text(label).Key("runtime-status").Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
								inlineSymbol(disclosureRight, infoVal.Name, n.Font{Family: t.Font, Size: 13, Weight: 400}, 14, s.Palette.TextMuted)
							})
						}).OnClick(func() {
							v.openWelcomeAgent(infoVal)
						})
						enabledSig := v.boolSignal("welcome-agent-enabled:"+f.key+":"+infoVal.ID, &info.Configured)
						configurationSwitch(enabledSig).Label("启用 " + infoVal.Name).Disabled(e.busy || e.loading || !connected).OnChange(func() {
							on := enabledSig.Peek()
							info.Configured = on
							if on && e.error == "请至少启用一个 Agent" {
								e.error = ""
							}
							v.bump(v.signals().welcomeRev, v.signals().devicesRev)
						})
					})
				}
				if shown == 0 {
					label := "暂无可用 Agent"
					if e.loading {
						label = "正在检测 Agent"
					} else if !connected && phase != app.ConnectionIdle {
						label = connectionPhaseLabel(phase)
					} else if e.error != "" {
						return
					}
					n.Text(label).Key("empty-catalog").Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), fadeStyle(160*time.Millisecond))
				}
			})
		})
	})
	v.welcomeErrorDynamic(func() string {
		_ = v.signals().welcomeRev.Get()
		_ = v.signals().devicesRev.Get()
		if f.key == "" && v.sshError != "" {
			return v.sshError
		}
		if f.agents != nil {
			return f.agents.error
		}
		return ""
	})
	n.DynamicOn(func() any {
		return [2]uint64{v.signals().welcomeRev.Get(), v.signals().devicesRev.Get()}
	}, func(_ any) {
		e := f.agents
		if e == nil {
			return
		}
		state := v.deviceState(f.key)
		phase := connectionPhase(state.Connected, state.ConnectionPhase, state.Paths)
		connected := f.key != "" && state.Connected && phase == app.ConnectionIdle || v.sshCheck == sshSelecting || v.sshCheck == sshSaving
		back := "返回"
		next := "继续"
		if add {
			next = "添加设备"
		}
		if e.busy {
			next = "正在检查"
		}
		v.welcomeFooter(back, next, e.loading || e.busy || !connected || v.Controller == nil, func() {
			if f.key == "" || v.Model.FirstRun && f.key != "local" {
				f.key = ""
				v.sshCheck = sshEditing
				v.welcomeStep(welcomeSSH, -1)
			} else {
				v.welcomeStep(welcomeDevice, -1)
			}
		}, func() {
			if len(e.input().Agents) == 0 {
				e.error = "请至少启用一个 Agent"
				v.bump(v.signals().welcomeRev)
				return
			}
			if f.key == "" {
				v.completeSSHDevice()
			} else {
				v.admitWelcomeAgents(f)
			}
		})
	})
}
func (v *View) admitWelcomeAgents(f *welcomeFlow) {
	e := f.agents
	if e == nil || e.busy {
		return
	}
	e.busy = true
	v.bump(v.signals().welcomeRev, v.signals().devicesRev)
	key, epoch := f.key, v.deviceState(f.key).ConnectionEpoch
	if !v.do(app.Job{ConnectionID: key, Method: "runtime.agents", Input: e.input(), Apply: func(m *app.Model, b json.RawMessage, err error) {
		e.busy = false
		if v.welcome != f || f.step != welcomeAgents || v.deviceState(key).ConnectionEpoch != epoch {
			v.bump(v.signals().welcomeRev, v.signals().devicesRev)
			return
		}
		if err != nil {
			e.error = err.Error()
			v.bump(v.signals().welcomeRev, v.signals().devicesRev)
			return
		}
		var result protocol.AgentSetupResult
		if json.Unmarshal(b, &result) != nil {
			e.error = "设备返回的配置结果无效"
			v.bump(v.signals().welcomeRev, v.signals().devicesRev)
			return
		}
		if !result.Ready {
			e.error = result.Error
			v.bump(v.signals().welcomeRev, v.signals().devicesRev)
			return
		}
		state := v.deviceState(key)
		state.Readiness = result.Readiness
		m.RefreshDevices()
		if state.WorkerMinor >= protocol.ArtideckMinor {
			v.ensureArtideckFullStatusLoaded(key)
			v.welcomeStep(welcomeArtideck, 1)
		} else {
			v.welcomeStep(welcomeWorkspace, 1)
		}
	}}) {
		e.busy = false
		e.error = "设备操作繁忙，请重试"
		v.bump(v.signals().welcomeRev, v.signals().devicesRev)
	}
}

func (v *View) welcomeStage(t *n.Theme, f *welcomeFlow, add bool) {
	c := n.Current()
	size := c.Size()
	slot := n.NewSignalFunc[*welcomeFooterSpec](nil, func(a, b *welcomeFooterSpec) bool {
		return a == nil && b == nil
	}).OwnedWrite()
	customSlot := n.NewSignalFunc[func()](nil, func(a, b func()) bool {
		return a == nil && b == nil
	}).OwnedWrite()
	prevSlot := f.footerSlot
	f.footerSlot = slot
	n.OnCleanup(func() {
		if f.footerSlot == slot {
			f.footerSlot = prevSlot
		}
	})
	stepDepth := func(step welcomeStep) int {
		switch step {
		case welcomeTailnetJoin:
			return 1
		case welcomeTailnetPeers:
			return 2
		case welcomeSSH:
			return 3
		case welcomeAgents:
			return 4
		case welcomeAgentOptions, welcomeArtideck:
			return 5
		case welcomeWorkspace:
			return 6
		case welcomeImport:
			return 7
		default:
			return 0
		}
	}
	n.Watch(func() [2]uint64 {
		return [2]uint64{v.signals().devicesRev.Get(), v.signals().welcomeRev.Get()}
	}, func(_, _ [2]uint64) {
		if f.key == "local" && f.localAgents != nil && f.agents == f.localAgents && (f.step == welcomeAgents || f.step == welcomeAgentOptions) {
			v.syncWelcomeLocalAgents()
		}
	})
	n.Column().Key("stage").Style(
		s.Width(func() float32 {
			_ = size.Get()
			return f.width + 16
		}),
		s.Margin(0, -8, 0, -8),
	).Children(func() {
		// Both branches converge before Agent setup. A route depth determines
		// direction, while the shared panel owns actual height and exit copies.
		configurationTabPanel(func() (string, int) {
			_ = v.signals().welcomeRev.Get()
			_ = v.signals().devicesRev.Get()
			return strconv.Itoa(int(f.step)), stepDepth(f.step)
		}, configurationPanelFit, func(stepKey string) {
			slot.Set(nil)
			customSlot.Set(nil)
			f.collectFooter = true
			f.footer = nil
			stepNum, _ := strconv.Atoi(stepKey)
			step := welcomeStep(stepNum)
			n.Column().Style(s.Width(s.Fill), s.Padding(0, 8, 0, 8)).Children(func() {
				if add && step == welcomeSSH {
					v.welcomeSSHFields(t, f)
				} else if add && step == welcomeAgents {
					v.welcomeAgents(t, f, true)
				} else {
					v.welcomePage(t, f, step, add)
				}
			})
			f.collectFooter = false
			if f.footer != nil {
				customSlot.Set(f.footer)
				f.footer = nil
			}
		}, false)
	})
	if !add {
		v.welcomeErrorDynamic(func() string {
			_ = v.signals().welcomeRev.Get()
			_ = v.signals().devicesRev.Get()
			_ = v.signals().route.Get()
			if v.Model.ConnectionError != "" {
				return v.Model.ConnectionError
			}
			return v.Model.Error
		})
	}
	n.Show(func() bool { return slot.Get() != nil }, func() {
		v.renderWelcomeFooter(slot)
	})
	n.Dynamic(func() {
		if fn := customSlot.Get(); fn != nil {
			fn()
		}
	})
}

func (v *View) welcomeDeviceName(key string) string {
	name := v.Model.LocalName()
	if key != "local" {
		name = v.sshName
		if name == "" {
			name = v.sshTarget
		}
		for _, d := range v.Model.Connections {
			if d.ID == key {
				name = d.Name
			}
		}
	}
	return name
}
