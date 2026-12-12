package ui

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/protocol"
)

var serviceSpinnerIcon = svg("M10 2a8 8 0 1 1-8 8")

// The element key and clock belong to the loading run, never to its caption.
// Paint rotates around the actual inline glyph center rather than rotating a
// line-height box (which also moves the icon up and down relative to CJK ink).
func serviceSpinner(label string, font n.Font, color s.Color) n.Element {
	c := n.Current()
	m := inlineFontMetrics(label, font)
	started := c.Now()
	reduced := n.Untrack(c.Preferences).ReduceMotion
	return n.RichText(func() {
		n.Box().Style(
			s.Width(14),
			s.Height(14),
			s.BaselineShift(m.center-7),
		).Draw(func(p *n.Painter, r n.Rect) {
			angle := float32(0)
			if !reduced {
				angle = float32(math.Mod(p.Now().Sub(started).Seconds()/1.3, 1) * 360)
				p.AnimationFrameRate(60)
			}
			p.Transform(n.Rotation(angle).Around(r.X+r.W/2, r.Y+r.H/2), func() {
				p.Icon(serviceSpinnerIcon, r, color)
			})
		})
	}).Style(fontStyleAttr(font), s.FixedLineHeight(20), s.SingleLine(true), s.NoShrink(true)).Role(n.RoleNone)
}

func (v *View) servicePreparationVisible(p *app.ServicePreparation) bool {
	return p != nil && v.welcome != nil && v.welcome.step == welcomeSSH && v.welcome.key == "" && strings.TrimSpace(v.sshTarget) == p.SSH.Target && migrationPort(v.sshPort) == p.SSH.Port && v.sshCheck.open()
}

type servicePreparationUI struct {
	pending bool
	from    app.ServicePreparationPhase
	next    time.Time
}

func (v *View) preparationUI(p *app.ServicePreparation) *servicePreparationUI {
	if v.servicePreparations == nil {
		v.servicePreparations = map[string]*servicePreparationUI{}
	}
	state := v.servicePreparations[p.Info.DeviceID]
	if state == nil {
		state = &servicePreparationUI{}
		v.servicePreparations[p.Info.DeviceID] = state
	}
	return state
}

func (v *View) currentServicePreparation() *app.ServicePreparation {
	for _, p := range v.Model.ServicePreparations {
		if p.SSH.Target == strings.TrimSpace(v.sshTarget) && p.SSH.Port == migrationPort(v.sshPort) {
			return p
		}
	}
	return nil
}

func (v *View) acceptServicePreparation(p *app.ServicePreparation) {
	if v.Model.ServicePreparations == nil {
		v.Model.ServicePreparations = map[string]*app.ServicePreparation{}
	}
	if previous := v.Model.ServicePreparations[p.Info.DeviceID]; previous != nil && previous.ID != p.ID && previous.Phase != app.ServiceFailed {
		// A checked alias may resume observation, but never replace the old build
		// pair, operation ID or dispatch intent for the same authoritative device.
		previous.SSH = p.SSH
		previous.Name = p.Name
		p = previous
		if p.Phase == app.ServiceInterrupted {
			p.Phase = app.ServiceObserving
		}
	}
	v.Model.ServicePreparations[p.Info.DeviceID] = p
	v.Model.ServicePreparationDeviceID = p.Info.DeviceID
	v.sshSetup.Info = p.Info
	v.sshError = ""
	v.sshCheck = sshPreparing
	v.retireSSHSetupTerminal()
	now := v.frameTime
	if c := n.TryCurrent(); c != nil {
		now = c.Now()
	}
	v.preparationUI(p).next = now
	if v.Saver != nil {
		v.queueState()
	}
	v.post(func() {
		v.bump(v.signals().devicesRev, v.signals().welcomeRev)
		v.Sync()
	})
}

func servicePreparationCaption(p *app.ServicePreparation) string {
	switch p.Phase {
	case app.ServiceStaging, app.ServiceReadyToUpdate:
		return "正在准备更新"
	case app.ServiceWaiting:
		return "设备仍有任务或待处理请求"
	case app.ServiceDispatching:
		return "正在更新设备服务"
	case app.ServiceReconnecting:
		return "正在重新连接"
	case app.ServiceObserving:
		return "正在核对更新结果"
	case app.ServiceInterrupted:
		return "连接已中断，尚未确认更新结果"
	case app.ServiceFailed:
		return "服务准备未完成"
	}
	return "正在检查设备服务"
}

func servicePreparationAction(p *app.ServicePreparation) (string, bool) {
	if p.Phase == app.ServiceInterrupted {
		return "重新连接", false
	}
	if p.Phase == app.ServiceFailed {
		return "重试准备", false
	}
	if p.Phase == app.ServiceWaiting {
		return "等待空闲", true
	}
	return "正在准备", true
}

func (v *View) retryServicePreparation() {
	p := v.currentServicePreparation()
	if p == nil || v.preparationUI(p).pending {
		return
	}
	if p.Phase == app.ServiceInterrupted {
		p.Phase = app.ServiceObserving
	} else if p.Phase == app.ServiceFailed {
		delete(v.Model.ServicePreparations, p.Info.DeviceID)
		if v.Saver != nil {
			v.queueState()
		}
		v.checkSSHDevice()
		v.Sync()
		v.bump(v.signals().devicesRev, v.signals().welcomeRev)
		return
	}
	p.Message = ""
	now := v.frameTime
	if c := n.TryCurrent(); c != nil {
		now = c.Now()
	}
	v.preparationUI(p).next = now
	if v.Saver != nil {
		v.queueState()
	}
	v.post(func() {
		v.bump(v.signals().devicesRev, v.signals().welcomeRev)
		v.Sync()
	})
}

func (v *View) requestServicePreparation(p *app.ServicePreparation, action string) {
	if p == nil || v.preparationUI(p).pending || v.Controller == nil {
		return
	}
	u := v.preparationUI(p)
	u.from = p.Phase
	if action == "update" {
		p.Phase = app.ServiceDispatching
		p.RequestedAt = time.Now()
	}
	in := *p
	var prepare func() error
	if action == "update" && v.Saver != nil {
		v.queueState()
		prepare = v.Saver.FlushLatest
	}
	u.pending = true
	v.bump(v.signals().devicesRev, v.signals().welcomeRev)
	job := app.Job{Method: "$device.prepare-service", Input: app.PrepareService{Action: action, Preparation: in}, Prepare: prepare, Apply: func(m *app.Model, b json.RawMessage, err error) {
		u.pending = false
		now := v.frameTime
		if c := n.TryCurrent(); c != nil {
			now = c.Now()
		}
		u.next = now.Add(time.Second)
		current := m.ServicePreparations[in.Info.DeviceID]
		if current == nil || current.ID != in.ID {
			v.bump(v.signals().devicesRev, v.signals().welcomeRev)
			return
		}
		if err != nil {
			var remote *protocol.RemoteError
			if action != "observe" && errors.As(err, &remote) {
				current.Phase = app.ServiceFailed
			} else {
				current.Phase = app.ServiceInterrupted
			}
			current.Message = err.Error()
		} else {
			var result app.ServicePreparationResult
			if json.Unmarshal(b, &result) != nil || result.Preparation.ID != in.ID || result.Preparation.Info.DeviceID != in.Info.DeviceID || result.Preparation.Candidate.BuildID != in.Candidate.BuildID {
				current.Phase = app.ServiceInterrupted
				current.Message = "设备准备回执身份不一致"
			} else if result.Preparation.Phase == app.ServiceReady {
				if result.Check == nil || result.Check.Info.DeviceID != in.Info.DeviceID {
					current.Phase = app.ServiceInterrupted
					current.Message = "Agent 目录回执身份不一致"
				} else {
					visible := v.servicePreparationVisible(current)
					delete(m.ServicePreparations, in.Info.DeviceID)
					if m.ServicePreparationDeviceID == in.Info.DeviceID {
						m.ServicePreparationDeviceID = ""
					}
					if visible {
						v.sshSetup = *result.Check
						v.finishSSHSetup(*result.Check)
					}
				}
			} else {
				current.Phase = result.Preparation.Phase
				current.Message = result.Preparation.Message
			}
		}
		if v.Saver != nil {
			v.queueState()
		}
		v.Sync()
		v.bump(v.signals().devicesRev, v.signals().welcomeRev)
	}}
	if !v.Controller.Do(job) {
		u.pending = false
		if action == "observe" {
			p.Phase = app.ServiceInterrupted
		} else {
			p.Phase = app.ServiceFailed
		}
		p.Message = "操作队列繁忙，请重试"
		if v.Saver != nil {
			v.queueState()
		}
		v.Sync()
		v.bump(v.signals().devicesRev, v.signals().welcomeRev)
	}
}

func (v *View) syncServicePreparation() {
	c := n.Current()
	now := time.Now()
	if c != nil {
		now = c.Now()
	}
	if !v.servicePreparationRestored {
		v.servicePreparationRestored = true
		if p := v.Model.ServicePreparations[v.Model.ServicePreparationDeviceID]; p != nil && v.Model.FirstRun && v.setupFlow().step == welcomeDevice {
			f := v.setupFlow()
			f.key = ""
			f.step = welcomeSSH
			v.sshTarget = p.SSH.Target
			v.sshName = p.Name
			v.sshPort = ""
			if p.SSH.Port != 0 {
				v.sshPort = strconv.Itoa(p.SSH.Port)
			}
			v.sshSetup.Info = p.Info
			v.sshCheck = sshPreparing
		}
	}
	ordered := make([]*app.ServicePreparation, 0, len(v.Model.ServicePreparations))
	current := v.currentServicePreparation()
	if current != nil {
		ordered = append(ordered, current)
	}
	keys := make([]string, 0, len(v.Model.ServicePreparations))
	for id, p := range v.Model.ServicePreparations {
		if p != nil && p != current {
			keys = append(keys, id)
		}
	}
	slices.Sort(keys)
	for _, id := range keys {
		ordered = append(ordered, v.Model.ServicePreparations[id])
	}
	for _, p := range ordered {
		u := v.preparationUI(p)
		if u.pending {
			continue
		}
		if v.servicePreparationVisible(p) && v.sshCheck != sshChecking {
			v.sshCheck = sshPreparing
		}
		action := p.NextAction()
		if action == "" {
			continue
		}
		if now.Before(u.next) {
			if c != nil {
				c.After(u.next.Sub(now), func() {
					v.syncServicePreparation()
					v.bump(v.signals().devicesRev, v.signals().welcomeRev)
				})
			}
			continue
		}
		v.requestServicePreparation(p, action)
	}
}

func (v *View) sshServiceContent(t *n.Theme) {
	type sshServiceState struct {
		caption, message string
		loading, failed  bool
	}
	compute := func() sshServiceState {
		v.signals().devicesRev.Get()
		v.signals().welcomeRev.Get()
		var st sshServiceState
		if p := v.currentServicePreparation(); v.servicePreparationVisible(p) && v.sshCheck == sshPreparing {
			st.caption = servicePreparationCaption(p)
			if v.preparationUI(p).pending && v.preparationUI(p).from == app.ServiceWaiting {
				st.caption = "设备仍有任务或待处理请求"
			}
			st.message = p.Message
			st.loading = p.NextAction() != ""
			st.failed = p.Phase == app.ServiceFailed
		} else if v.sshCheck == sshChecking {
			st.caption = "正在检查设备服务"
			st.loading = true
		} else if flow := v.setupMigration(); flow != nil && (v.sshCheck == sshLegacyUpgrade || v.sshCheck == sshMigrating) {
			st.caption = migrationCaption(flow)
			st.message = migrationMessage(flow)
			st.loading = flow.phase == migrationViewInspecting || flow.phase == migrationViewFollowing || flow.phase == migrationViewRechecking
			if flow.target.Status != nil && !flow.target.Status.Phase.Active() {
				st.loading = false
			}
		}
		return st
	}

	initState := n.Untrack(compute)
	retained := n.NewSignal(initState.caption)
	retainedMessage := n.NewSignal(initState.message)
	retainedFailed := n.NewSignal(initState.failed)
	loadingSig := n.NewSignal(initState.loading)
	visibleSig := n.NewSignal(initState.caption != "")

	n.Watch(compute, func(st, _ sshServiceState) {
		loadingSig.Set(st.loading)
		visibleSig.Set(st.caption != "")
		if st.caption != "" {
			retained.Set(st.caption)
			retainedMessage.Set(st.message)
			retainedFailed.Set(st.failed)
		}
	})

	frame := n.Column().Key("ssh-service-progress").Style(s.Width(s.Fill), s.Overflow(s.Clip))
	// Keep the row alive while height closes, without replaying its entrance
	// when another loading phase follows the current one.
	animatedContentHeight(frame, visibleSig.Get, 240*time.Millisecond, func() {
		n.Show(retainedFailed.Get, func() {
			n.Column().Style(s.Width(s.Fill), s.Padding(12, 0, 0)).Children(func() {
				n.DynamicOn(func() [2]string {
					return [2]string{retained.Get(), retainedMessage.Get()}
				}, func(pair [2]string) {
					configurationInlineError(pair[0], pair[1], "", nil).Key("ssh-service-error")
				})
			})
		}, func() {
			n.Column().Style(s.Width(s.Fill), s.Gap(4), s.Padding(12, 0, 0)).Children(func() {
				n.Row().Key("progress-line").Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Baseline)).Children(func() {
					font := n.Font{Family: t.Font, Size: 13, Weight: 400}
					n.Show(loadingSig.Get, func() {
						serviceSpinner(retained.Peek(), font, s.Palette.TextMuted).Key("ssh-service-spinner").Label("服务准备进度图标")
					})
					n.Text(retained).Key("progress-caption").Style(s.FontSize(13), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), s.MinWidth(0), s.Grow(1)).Tooltip(retainedMessage).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
				})
				n.Show(func() bool {
					msg := retainedMessage.Get()
					return msg != "" && msg != retained.Get()
				}, func() {
					n.Text(retainedMessage).Key("progress-detail").Style(s.Width(s.Fill), s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted)).Selectable().ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
				})
			})
		})
	})
}
