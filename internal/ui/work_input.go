package ui

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

var workInputSurface = style.LightDark(style.Palette.Background, style.Palette.Surface)

type workInputPhase uint8

const (
	workInputReady workInputPhase = iota
	workInputSending
	workInputUnknown
	workInputChecking
)

type workInputUI struct {
	draft       string
	draftSig    *n.Signal[string]
	retry       string
	open, focus bool
	phase       workInputPhase
	operation   domain.WorkInput
	preview     domain.WorkInput
	presentedID string
	started     time.Time
	departed    bool
	error       string
	epoch       string
	settledID   string
	height      float32
}

func (s *workInputUI) locked() bool { return s.phase != workInputReady }

func (s *workInputUI) syncDraftSig() {
	if s.draftSig != nil && s.draftSig.Peek() != s.draft {
		s.draftSig.Set(s.draft)
	}
}

func (s *workInputUI) confirm(in domain.WorkInput) {
	s.settledID = in.OperationID
	if !s.departed && s.draft == in.Text {
		s.draft = ""
		s.syncDraftSig()
	}
	s.phase, s.error, s.departed = workInputReady, "", false
	s.operation = domain.WorkInput{}
}

func (s *workInputUI) reject(in domain.WorkInput, message string) {
	s.settledID = in.OperationID
	if s.departed {
		if s.draft == "" {
			s.draft = in.Text
			s.syncDraftSig()
		} else {
			s.retry = in.Text
		}
	}
	s.phase, s.error, s.departed = workInputReady, message, false
	s.operation, s.preview = domain.WorkInput{}, domain.WorkInput{}
}

func (s *workInputUI) project(detail domain.WorkDetail, now time.Time) domain.WorkDetail {
	in := s.preview
	if in.OperationID == "" {
		return detail
	}
	id := "input:" + in.OperationID
	if s.observe(detail) {
		return detail
	}
	if s.started.IsZero() {
		s.started = now
	}
	item := domain.Item{ID: id, Kind: "user", Text: in.Text, Status: "dispatching", Final: true}
	detail.Items = append(slices.Clone(detail.Items), domain.WorkItem{Item: item})
	return detail
}

func (s *workInputUI) observe(detail domain.WorkDetail) bool {
	in := s.preview
	if in.OperationID != "" && slices.ContainsFunc(detail.Items, func(row domain.WorkItem) bool {
		return row.Item.ID == "input:"+in.OperationID && row.Item.Kind == "user" && row.Item.Text == in.Text
	}) {
		s.preview = domain.WorkInput{}
		if s.operation == in {
			s.confirm(in)
		}
		return true
	}
	return false
}

func (s *workInputUI) messagePose(bubble n.Element, id string) {
	c := n.Current()
	if id != s.presentedID || s.started.IsZero() || n.Untrack(c.Preferences).ReduceMotion {
		return
	}
	elapsed := c.Now().Sub(s.started)
	if elapsed >= 160*time.Millisecond {
		return
	}
	progress := max(float32(0), min(float32(elapsed)/float32(160*time.Millisecond), 1))
	startY := 8 * (1 - n.EaseOut(progress))
	yAnim := n.NewAnimated(startY, motionAnimation(160*time.Millisecond-elapsed))
	yAnim.Set(0)
	bubble.Style(n.LivePose(n.AnimatedPose{Y: yAnim}))
}

func (s *workInputUI) result(in domain.WorkInput, b json.RawMessage, err error, query bool) {
	if s.operation != in {
		return
	}
	if err != nil {
		var remote *protocol.RemoteError
		if errors.As(err, &remote) && (remote.Code == "notSent" || query && remote.Code == "notFound") {
			s.reject(in, err.Error())
		} else {
			s.phase = workInputUnknown
		}
		s.error = err.Error()
		return
	}
	var op domain.WorkInputOperation
	if json.Unmarshal(b, &op) != nil || op.Input != in {
		s.phase = workInputUnknown
		s.error = "消息回执与请求不一致"
		return
	}
	switch op.State {
	case "confirmed":
		s.confirm(in)
	case "rejected":
		s.reject(in, op.Error)
	default:
		s.phase = workInputUnknown
		s.error = "尚未确认是否接收"
	}
}

func workInputAllowed(w domain.WorkActivity) bool {
	return w.Kind == "agent" && (w.Active() && w.CanSteer || !w.Active() && w.CanContinue)
}

func (v *View) sendChildInput(w domain.WorkActivity, u *workDetailUI, query bool) {
	v.sendChildInputText(w, u, u.input.draft, query, false)
}

func (v *View) sendChildInputText(w domain.WorkActivity, u *workDetailUI, text string, query, retry bool) {
	s := &u.input
	if !v.Model.Connected || s.phase == workInputSending || s.phase == workInputChecking {
		return
	}
	in := s.operation
	if query {
		if s.phase != workInputUnknown || in.OperationID == "" {
			return
		}
		s.phase = workInputChecking
	} else {
		if s.locked() || s.preview.OperationID != "" || !workInputAllowed(w) || strings.TrimSpace(text) == "" {
			return
		}
		mode := "continue"
		if w.Active() {
			mode = "steer"
		}
		in = domain.WorkInput{OperationID: domain.NewID(), SessionID: v.Model.SessionID, WorkID: w.ID, Mode: mode, Text: text}
		s.operation = in
		s.preview, s.presentedID, s.started = in, "input:"+in.OperationID, time.Time{}
		s.phase, s.error, s.departed = workInputSending, "", true
		if retry {
			s.retry = ""
		} else {
			s.draft = ""
			s.syncDraftSig()
		}
	}
	method := "session.work.send"
	s.epoch = v.Model.ConnectionEpoch
	if query {
		method = "session.work.operation"
	}
	v.bump(v.signals().orchestrationRev)
	key := v.Model.WorkKey(in.SessionID, in.WorkID)
	if !v.do(app.Job{Method: method, Input: in, Apply: func(model *app.Model, b json.RawMessage, err error) {
		if s.operation == in && s.preview == in {
			s.observe(model.WorkDetails[key])
		}
		s.result(in, b, err, query)
		if s.settledID == in.OperationID {
			d := model.WorkDetails[key]
			if d.PendingInput != nil && d.PendingInput.Input.OperationID == in.OperationID {
				d.PendingInput = nil
				model.WorkDetails[key] = d
			}
		}
		v.bump(v.signals().orchestrationRev)
	}}) {
		if query {
			s.phase = workInputUnknown
		} else {
			s.reject(in, "未能连接设备，草稿已保留")
		}
		s.error = "未能连接设备，草稿已保留"
		v.bump(v.signals().orchestrationRev)
	}
}

func (v *View) syncWorkInputState(w domain.WorkActivity, u *workDetailUI) {
	s := &u.input
	if pending := v.Model.WorkDetails[v.Model.WorkKey(v.Model.SessionID, w.ID)].PendingInput; pending != nil && s.operation.OperationID == "" && pending.Input.OperationID != s.settledID && pending.Input.SessionID == v.Model.SessionID && pending.Input.WorkID == w.ID {
		s.operation = pending.Input
		s.phase = workInputUnknown
		s.epoch = v.Model.ConnectionEpoch
		if s.draft == "" {
			s.draft = pending.Input.Text
			s.syncDraftSig()
		}
		s.error = "尚未确认是否接收"
		if pending.ExecutionStopped {
			s.error = "旧执行已停止，消息接纳结果未确认"
		}
	}
	if s.operation.OperationID != "" && (s.epoch != v.Model.ConnectionEpoch || !v.Model.Connected) && s.phase != workInputUnknown {
		s.phase = workInputUnknown
		s.epoch = v.Model.ConnectionEpoch
		s.error = "连接已变化，尚未确认是否接收"
	}
}

func (v *View) workInput(t *n.Theme, w domain.WorkActivity, u *workDetailUI) {
	s := &u.input
	sid := v.Model.SessionID
	wID := w.ID
	currentWork := func() domain.WorkActivity {
		for _, item := range v.Model.Details[sid].Works {
			if item.ID == wID {
				return v.displayedWork(item)
			}
		}
		return v.displayedWork(w)
	}
	v.syncWorkInputState(currentWork(), u)
	n.Effect(func() {
		v.signals().orchestrationRev.Get()
		v.signals().devicesRev.Get()
		v.syncWorkInputState(currentWork(), u)
	})

	available := func() bool { return workInputAllowed(currentWork()) }
	openSig := v.boolSignal("work-input-open:"+sid+":"+wID, &s.open)
	draftSig := v.stringSignal("work-input-draft:"+sid+":"+wID, &s.draft)
	s.draftSig = draftSig
	n.OnCleanup(func() {
		if s.draftSig == draftSig {
			s.draftSig = nil
		}
	})

	isUnavailable := func() bool {
		v.signals().orchestrationRev.Get()
		v.signals().devicesRev.Get()
		return !available() && !openSig.Get() && draftSig.Get() == "" && s.retry == "" && s.operation.OperationID == ""
	}

	n.Show(isUnavailable, func() {
		n.Text(func() string {
			v.signals().devicesRev.Get()
			if !v.currentPresentationConnected() {
				return "设备已断开"
			}
			return "此子 Agent 暂不可发送"
		}).Key("unavailable-input").Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.Padding(0, 12, 12, 12))
	}, func() {
		heightSig := n.NewSignal(s.height)
		heightAnim := n.AnimateTo(func() float32 {
			if openSig.Get() {
				return max(82, heightSig.Get())
			}
			return 28
		}, motionAnimation(240*time.Millisecond))
		editing := n.NewMemo(func() bool {
			return openSig.Get() || heightAnim.Get() > 28.5
		})

		n.Column().Key("child-input-dock").Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(0, 12, 12, 12), style.Gap(0)).Children(func() {
			frame := n.Column().Key("child-input-frame").Style(
				style.Width(style.Fill),
				style.NoShrink(true),
				style.Overflow(style.Clip),
				style.Radius(14),
				style.Background(workInputSurface),
				style.BorderWidth(1),
				style.BorderColor(style.Palette.Border),
				style.Shadow(style.BoxShadow{X: 0, Y: 4, Blur: 14, Spread: 0, Color: style.RGBA(0, 0, 0, .04)}),
				style.Height(func() style.Length { return style.Px(heightAnim.Get()) }),
			).Label("子 Agent 输入区")
			frame.Children(func() {
				labelText := func() string {
					v.signals().orchestrationRev.Get()
					cur := currentWork()
					if !cur.Active() && cur.CanContinue {
						return "继续执行"
					}
					return "发送消息"
				}
				placeholderText := func() string {
					v.signals().orchestrationRev.Get()
					if !currentWork().Active() {
						return "继续执行"
					}
					return "补充指令…"
				}
				var field *n.TextAreaElement
				n.Show(func() bool { return !editing.Get() }, func() {
					trigger := n.ButtonBase().Key("open-child-input").Style(style.Width(style.Fill), style.Height(26), style.Padding(0, 12, 0, 12), style.Radius(13), style.Justify(style.Start)).Label(labelText)
					trigger.Children(func() {
						n.Spacer().Style(style.Grow(1))
						n.Icon(arrow).Style(style.Width(toolbarIconSize), style.Height(toolbarIconSize), style.TextColor(style.Palette.TextMuted))
					})
					trigger.OnClick(func() {
						s.open = true
						s.focus = true
						openSig.Set(true)
					})
				}, func() {
					content := n.Column().Key("child-editor-content").Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Padding(10, 12, 8, 12), style.Gap(4)).IgnoreInput(func() bool {
						return !openSig.Get()
					})
					contentSize := content.Size()
					n.Watch(func() float32 { return contentSize.Get().Height }, func(h, _ float32) {
						if h > 0 && s.height != h {
							s.height = h
							heightSig.Set(h)
						}
					})
					content.Children(func() {
						field = n.TextAreaBase(draftSig).Lines(1, 3).Placeholder(n.Untrack(placeholderText)).OnTextKey(func(k n.TextKey) bool {
							if k.Key == n.KeyEscape {
								s.open = false
								openSig.Set(false)
								return true
							}
							if k.Key == n.KeyEnter {
								bind := composerBinding(k.Mods)
								if bind == v.Model.Preferences.Shortcuts.Newline {
									return false
								}
								if bind == v.Model.Preferences.Shortcuts.Send || bind == v.Model.Preferences.Shortcuts.Steer {
									s.draft = k.Text()
									draftSig.Set(s.draft)
									v.sendChildInput(currentWork(), u, false)
									return true
								}
							}
							return false
						})
						field.Key("child-message").Style(style.Width(style.Fill), style.MinHeight(32), style.MaxHeight(72), style.Padding(0, 2), style.FontSize(12), style.FixedLineHeight(20), style.PlaceholderColor(style.Transparent)).Label("子 Agent 消息输入")
						if s.focus && s.open {
							field.AutoFocus()
							s.focus = false
						}
						n.Row().Key("child-input-controls").Style(style.Width(style.Fill), style.Height(28), style.Gap(6), style.Align(style.Center)).Children(func() {
							statusLabel := func() string {
								v.signals().orchestrationRev.Get()
								v.signals().devicesRev.Get()
								lbl := "追加指令"
								if !currentWork().Active() {
									lbl = ""
								}
								if s.phase == workInputSending {
									lbl = "正在发送"
								} else if s.phase == workInputChecking {
									lbl = "正在查询"
								} else if s.phase == workInputUnknown {
									lbl = "尚未确认"
								} else if !v.currentPresentationConnected() {
									lbl = "设备已断开"
								}
								return lbl
							}
							n.Show(func() bool {
								v.signals().orchestrationRev.Get()
								return s.phase == workInputSending || s.phase == workInputChecking
							}, func() {
								n.Row().Style(style.Gap(6), style.Align(style.Baseline)).Children(func() {
									serviceSpinner(n.Untrack(statusLabel), n.Font{Family: t.Font, Size: 11}, style.Palette.TextMuted)
									n.Text(statusLabel).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
								})
							}, func() {
								n.Show(func() bool { return statusLabel() != "" }, func() {
									n.Text(statusLabel).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
								})
							})
							n.Spacer().Style(style.Grow(1))
							control().Key("collapse-child-input").Style(style.Height(24), style.Padding(0, 4, 0, 4)).Label("收起子 Agent 输入").Children(func() {
								n.Text("收起").Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
							}).OnClick(func() {
								s.open = false
								openSig.Set(false)
							})
							isSendDisabled := func() bool {
								v.signals().orchestrationRev.Get()
								v.signals().devicesRev.Get()
								return s.locked() || s.preview.OperationID != "" || !available() || !v.Model.Connected || v.Controller == nil || strings.TrimSpace(draftSig.Get()) == ""
							}
							sendFill := n.AnimateColorTo(func() style.Color {
								if isSendDisabled() {
									return colorSubtle
								}
								return style.Palette.Accent
							}, nonMotionAnimation(140*time.Millisecond))
							send := controlFeedback(n.ButtonBase().Key("send-child-input"), 14, true).Style(
								style.Width(28),
								style.Height(28),
								style.Radius(14),
								style.TextColor(style.Palette.AccentText),
								style.Background(sendFill.Get),
							).Disabled(isSendDisabled).Label("发送给子 Agent")
							send.Children(func() {
								n.Icon(arrow).Style(style.Width(toolbarIconSize), style.Height(toolbarIconSize))
							})
							send.OnClick(func() {
								v.sendChildInput(currentWork(), u, false)
							})
						})
					})
				})
				// The same text stays mounted from the collapsed affordance to the
				// native field's placeholder, so neither endpoint swaps or duplicates it.
				font := n.Font{Family: t.Font, Size: 12, Weight: 400}
				// Center ink in the bordered 26-DIP interior; the open position
				// matches the editor's 10-DIP top / 12-DIP horizontal inset and 2-DIP field padding.
				closedY := (float32(28)-2-20)/2 + inlineCenterOffset(n.Untrack(labelText), font)
				anim := motionAnimation(240 * time.Millisecond)
				xAnim := n.AnimateTo(func() float32 {
					if openSig.Get() {
						return 14
					}
					return 12
				}, anim)
				yAnim := n.AnimateTo(func() float32 {
					if openSig.Get() {
						return 10
					}
					return closedY
				}, anim)
				colorAnim := n.AnimateColorTo(func() style.Color {
					if openSig.Get() {
						return colorSubtle
					}
					return style.Palette.TextMuted
				}, anim)
				n.Text(func() string {
					if editing.Get() {
						return placeholderText()
					}
					return labelText()
				}).Key("child-input-prompt").Style(
					style.Position(style.Absolute),
					style.Right(32),
					style.Height(20),
					style.SingleLine(true),
					style.Font(t.Font),
					style.FontSize(12),
					style.FixedLineHeight(20),
					style.Left(func() style.Length { return style.Px(xAnim.Get()) }),
					style.Top(func() style.Length { return style.Px(yAnim.Get()) }),
					style.TextColor(colorAnim.Get),
					n.LiveOpacity(func() float32 {
						if editing.Get() && (draftSig.Get() != "" || (field != nil && field.Composing())) {
							return 0
						}
						return 1
					}),
				).PassThrough(true).Role(n.RoleNone).Label("子 Agent 输入提示")
			})
			feedback := n.Column().Key("child-input-feedback").Style(style.Width(style.Fill), style.NoShrink(true), style.Overflow(style.Clip))
			animatedContentHeight(feedback, func() bool {
				v.signals().orchestrationRev.Get()
				return s.error != "" || s.phase == workInputUnknown || s.retry != ""
			}, 180*time.Millisecond, func() {
				n.Row().Style(style.Width(style.Fill), style.Padding(6, 2, 0, 2), style.Gap(6), style.Align(style.Baseline)).Children(func() {
					n.Text(func() string {
						v.signals().orchestrationRev.Get()
						if s.error != "" {
							return s.error
						}
						return "尚未确认是否接收"
					}).Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.MinWidth(0))
					n.Show(func() bool {
						v.signals().orchestrationRev.Get()
						return s.phase == workInputUnknown
					}, func() {
						control().Key("query-child-input").Style(style.Height(24), style.Padding(0)).Disabled(func() bool {
							v.signals().devicesRev.Get()
							return !v.Model.Connected
						}).Label("查询子 Agent 发送状态").Children(func() {
							n.Text("查询状态").Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
						}).OnClick(func() {
							v.sendChildInput(currentWork(), u, true)
						})
					}, func() {
						n.Show(func() bool {
							v.signals().orchestrationRev.Get()
							return s.retry != ""
						}, func() {
							ghost("重试上次消息").Key("retry-child-input").Style(style.Height(24), style.FontSize(11)).Disabled(func() bool {
								v.signals().orchestrationRev.Get()
								v.signals().devicesRev.Get()
								return s.locked() || !available() || !v.Model.Connected || v.Controller == nil
							}).OnClick(func() {
								v.sendChildInputText(currentWork(), u, s.retry, false, true)
							})
						})
					})
				})
			})
		})
	})
}
