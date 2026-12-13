//go:build ios || android

package main

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type mobileChildInput struct {
	presented             string
	presentedAt           time.Time
	key                   app.WorkKey
	draftKey, receiptKey  string
	draft, message        string
	draftSig              *ui.Signal[string]
	focusedSig            *ui.Signal[bool]
	revSig                *ui.Signal[uint64]
	pending               domain.WorkInput
	local, stopped        bool
	ready, busy, checking bool
	focused               bool
	controller            *app.Controller
	epoch                 string
}

func newMobileChildInput(m *app.Model, key app.WorkKey) mobileChildInput {
	suffix := key.SessionID + ":" + key.ID
	s := mobileChildInput{
		key:        key,
		draftKey:   "work:" + suffix,
		receiptKey: "work-receipt:" + suffix,
	}
	s.draft = m.Drafts[s.draftKey]
	s.draftSig = ui.NewSignal(s.draft)
	s.focusedSig = ui.NewSignal(false)
	s.revSig = ui.NewSignal(uint64(0))
	var saved domain.WorkInput
	if json.Unmarshal([]byte(m.Drafts[s.receiptKey]), &saved) == nil && s.owns(saved) {
		s.pending, s.local = saved, true
	}
	return s
}

func (s *mobileChildInput) ensureSignals() {
	if s.draftSig == nil {
		s.draftSig = ui.NewSignal(s.draft)
	}
	if s.focusedSig == nil {
		s.focusedSig = ui.NewSignal(s.focused)
	}
	if s.revSig == nil {
		s.revSig = ui.NewSignal(uint64(0))
	}
}

func (s *mobileChildInput) bump() {
	if s.revSig != nil {
		s.revSig.Set(s.revSig.Peek() + 1)
	}
}

func (s *mobileChildInput) setDraft(value string) {
	s.draft = value
	if s.draftSig != nil && s.draftSig.Peek() != value {
		s.draftSig.Set(value)
	}
}

func (s *mobileChildInput) owns(in domain.WorkInput) bool {
	return in.OperationID != "" && in.SessionID == s.key.SessionID && in.WorkID == s.key.ID
}

func (s *mobileChildInput) observe(a *mobileApp) {
	d := a.model.WorkDetails[s.key]
	if remote := d.PendingInput; s.ready && s.pending.OperationID == "" && remote != nil &&
		s.owns(remote.Input) && remote.State.Unsettled() {
		s.pending, s.stopped, s.message = remote.Input, remote.ExecutionStopped, ""
	}
	if s.pending.OperationID == "" {
		return
	}
	id := "input:" + s.pending.OperationID
	for _, entry := range d.Items {
		if item := entry.Item; item.ID == id && item.Kind == "user" && item.Status == "sent" && item.Text == s.pending.Text {
			s.finish(a, true)
			return
		}
	}
}

func (s *mobileChildInput) finish(a *mobileApp, confirmed bool) {
	m := a.model
	if s.local {
		delete(m.Drafts, s.receiptKey)
		if confirmed {
			s.presented, s.presentedAt = "input:"+s.pending.OperationID, time.Now()
		}
		if confirmed && s.draft == s.pending.Text {
			s.setDraft("")
			delete(m.Drafts, s.draftKey)
		}
		a.save()
	}
	d := m.WorkDetails[s.key]
	if d.PendingInput != nil && d.PendingInput.Input == s.pending {
		d.PendingInput = nil
		m.WorkDetails[s.key] = d
	}
	s.pending = domain.WorkInput{}
	s.busy, s.local, s.stopped = false, false, false
	s.message = ""
	s.bump()
}

func childInputMode(work domain.WorkActivity) (mode, title string) {
	if work.Kind != "agent" {
		return "", ""
	}
	switch {
	case work.Active() && work.CanSteer:
		return "steer", "介入子 Agent"
	case (work.State == "completed" || work.State == "stopped") && work.CanContinue:
		return "continue", "接续子 Agent"
	default:
		return "", ""
	}
}

func (s *mobileChildInput) handlesStop(work domain.WorkActivity) bool {
	if s.pending.OperationID != "" {
		return false
	}
	mode, _ := childInputMode(work)
	return mode != "" && work.Active() && work.CanStop
}

func (s *mobileChildInput) view(a *mobileApp, w *mygo.Window, source domain.Session,
	workFn func() domain.WorkActivity, stopBusyFn func() bool, onStop func()) {
	s.ensureSignals()
	sig := a.signals()
	type childInputKey struct {
		pending      bool
		mode         string
		blockedDraft bool
	}
	ui.DynamicOn(func() childInputKey {
		a.transcriptRev(source.ID).Get()
		sig.devicesRev.Get()
		s.revSig.Get()
		work := workFn()
		if work.Kind != "agent" {
			return childInputKey{}
		}
		if s.busy && (s.controller != a.controller || s.epoch != a.model.ConnectionEpoch) {
			s.busy = false
		}
		s.observe(a)
		if s.pending.OperationID != "" {
			return childInputKey{pending: true}
		}
		mode, _ := childInputMode(work)
		if mode == "" {
			return childInputKey{blockedDraft: s.draftSig.Get() != ""}
		}
		return childInputKey{mode: mode}
	}, func(k childInputKey) {
		if k.pending {
			ui.Dynamic(func() {
				sig.devicesRev.Get()
				s.revSig.Get()
				if s.pending.OperationID == "" {
					return
				}
				mobileInlinePanel().Style(style.Padding(panelInset, panelInset, 0), style.Gap(panelContentGap)).Children(func() {
					message := s.message
					if s.busy {
						message = "正在发送…"
						if s.checking {
							message = "正在核对输入…"
						}
					} else if message == "" {
						message = "尚未确认是否接收"
						if s.stopped {
							message = "旧执行已停止，消息接纳结果未确认"
						}
					}
					label(message, captionTextSize, mobilePalette.secondary)
					label(s.pending.Text, controlTextSize, mobilePalette.ink).Selectable()
					ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
						action("核对子 Agent 输入回执", func() {
							s.submit(a, w, source, "")
						}).Style(style.Padding(0, 0, 0, 0)).Disabled(s.busy || !a.model.Connected)
						if !s.busy && s.local {
							action("放弃重发", func() {
								s.finish(a, false)
							}).Style(style.Padding(0, 0, 0, 0))
						}
					})
				})
			})
			return
		}
		if k.blockedDraft {
			ui.Dynamic(func() {
				s.revSig.Get()
				draft := s.draftSig.Get()
				if draft == "" {
					return
				}
				mobileInlinePanel().Style(style.Padding(panelInset, panelInset, panelInset), style.Gap(panelContentGap)).Children(func() {
					label("此子 Agent 当前无法接收新输入，草稿已保留：", captionTextSize, mobilePalette.secondary)
					label(draft, controlTextSize, mobilePalette.ink).Selectable()
					ui.Row().Style(style.Gap(12)).Children(func() {
						action("复制草稿", func() {
							copyTextWithFeedback("child-draft-copied", draft, "已复制草稿")
						}).Style(style.Padding(0, 0, 0, 0))
						action("清除草稿", func() {
							s.setDraft("")
							delete(a.model.Drafts, s.draftKey)
							a.save()
							s.bump()
						}).Style(style.Padding(0, 0, 0, 0))
					})
				})
			})
			return
		}
		if k.mode != "" {
			surface, geometryMemo := mobileComposerSurface(
				s.draftKey, false,
				func() bool { return s.focusedSig.Get() || s.draftSig.Get() != "" },
				nil, nil, nil,
			)
			surface.Children(func() {
				ui.Column().Style(
					style.Dynamic(func() style.Attr {
						g := geometryMemo.Get()
						textRight := 12 + (mobileTapSize()+5-12)*(1-g.ControlsProgress)
						return style.Of(
							style.Margin(g.TextTop, textRight, 0, 12),
							style.Padding(8, 4),
							style.Height(g.EditorHeight),
						)
					}),
				).Children(func() {
					var field *ui.TextAreaElement
					field = ui.TextAreaBase(s.draftSig).
						Placeholder("补充给子 Agent…").
						ReturnKey(ui.ReturnNewLine).
						OnTextKey(func(key ui.TextKey) bool {
							if key.Key != ui.KeyEnter {
								return false
							}
							work := workFn()
							curMode, _ := childInputMode(work)
							switch action := a.model.Preferences.MobileShortcutAction(mobileComposerBinding(key.Mods)); action {
							case "newline":
								if key.Mods == 0 || key.Mods == ui.Shift {
									return false
								}
								if field != nil {
									start, end := field.TextSelection()
									field.ReplaceText(start, end, "\n")
								}
							case "send", "steer":
								if curMode != "" && (action != "steer" || work.Active()) {
									s.setDraft(key.Text())
									a.model.Drafts[s.draftKey] = s.draft
									s.submit(a, w, source, curMode)
								}
							}
							return true
						})
					field.Key("child-draft").Label("补充给子 Agent").
						Multiline(true).
						Style(
							style.Width(style.Fill),
							style.Height(style.Fill),
							style.FontSize(mobileScaledSize(bodyTextSize)),
							style.TextColor(mobilePalette.ink),
							style.PlaceholderColor(mobilePalette.secondary),
						).
						OnChange(func() {
							s.draft = s.draftSig.Peek()
							a.model.Drafts[s.draftKey] = s.draft
							a.save()
						})
					ui.Watch(field.Focused, func(focused, _ bool) {
						s.focused = focused
						if s.focusedSig.Peek() != focused {
							s.focusedSig.Set(focused)
						}
					})
				})
				ui.Row().Style(
					style.Position(style.Absolute),
					style.Right(5),
					style.Top(func() style.Length { return style.Px(geometryMemo.Get().ControlsY) }),
					style.Height(mobileTapSize()),
				).Children(func() {
					ui.Dynamic(func() {
						a.transcriptRev(source.ID).Get()
						sig.devicesRev.Get()
						s.revSig.Get()
						stopBusy := stopBusyFn()
						work := workFn()
						curMode, title := childInputMode(work)
						canStop := work.Active() && work.CanStop && onStop != nil
						showStop := canStop && strings.TrimSpace(s.draftSig.Get()) == ""
						if showStop {
							sendButton("停止任务", stopSymbol, false, stopBusy || !a.model.Connected, onStop).KeepFocus()
						} else {
							sendButton(title, sendSymbol, false, curMode == "" || !s.ready || !a.model.Connected || strings.TrimSpace(s.draftSig.Get()) == "",
								func() { s.submit(a, w, source, curMode) }).KeepFocus()
						}
					})
				})
			})
		}
		ui.Dynamic(func() {
			s.revSig.Get()
			if s.message != "" {
				label(s.message, captionTextSize, mobilePalette.warning)
			}
		})
	})
}

// A receipt lookup uses the original input. It never issues a new send.
func (s *mobileChildInput) submit(a *mobileApp, w *mygo.Window, source domain.Session, mode string) {
	controller, m := a.controller, a.model
	if s.busy || controller == nil || !m.Connected || !a.pageCurrent(w) || m.WorkKey(source.ID, s.key.ID) != s.key ||
		a.sessionByID(source.ID).ThreadID != source.ThreadID {
		return
	}
	query := mode == ""
	method := "session.work.operation"
	var prepare func() error
	if query {
		if s.pending.OperationID == "" {
			return
		}
	} else {
		if !s.ready || a.stateWriter == nil || s.pending.OperationID != "" || strings.TrimSpace(s.draft) == "" {
			return
		}
		in := domain.WorkInput{OperationID: domain.NewID(), SessionID: s.key.SessionID, WorkID: s.key.ID, Mode: mode, Text: s.draft}
		encoded, err := json.Marshal(in)
		if err != nil {
			s.message = err.Error()
			s.bump()
			return
		}
		s.pending, s.local = in, true
		m.Drafts[s.receiptKey] = string(encoded)
		a.save()
		method, prepare = "session.work.send", a.stateWriter.FlushLatest
	}
	in, epoch := s.pending, m.ConnectionEpoch
	s.busy, s.checking, s.message, s.controller, s.epoch = true, query, "", controller, epoch
	s.bump()
	if !controller.Do(app.Job{Method: method, Input: in, ConnectionEpoch: epoch, Prepare: prepare,
		Apply: func(current *app.Model, data json.RawMessage, err error) {
			if !a.pageCurrent(w) || a.model != m || current != m || a.controller != controller ||
				s.pending != in || m.ConnectionEpoch != epoch || a.sessionByID(source.ID).ThreadID != source.ThreadID {
				return
			}
			s.busy = false
			if err != nil {
				var remote *protocol.RemoteError
				if errors.As(err, &remote) && (!query && remote.Code == "notSent" || query && remote.Code == "notFound") {
					s.finish(a, false)
				}
				s.message = err.Error()
				s.bump()
				return
			}
			var op domain.WorkInputOperation
			if json.Unmarshal(data, &op) != nil || op.Input != in {
				s.message = "子 Agent 输入回执与当前任务不一致"
			} else {
				switch op.State {
				case domain.OperationConfirmed:
					s.finish(a, true)
				case domain.OperationRejected, domain.OperationAbandoned:
					s.finish(a, false)
					s.message = op.Error
				default:
					s.stopped = op.ExecutionStopped
				}
			}
			s.bump()
		},
	}) {
		s.busy = false
		if !query {
			s.finish(a, false)
		}
		s.message = "请求繁忙，请稍后重试"
		s.bump()
	}
}
