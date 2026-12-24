package ui

import (
	"encoding/json"
	"fmt"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"net/url"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"slices"
	"strings"
	"time"
)

func requestKey(r domain.PendingRequest, id string) string {
	return r.SessionID + "/" + r.ID + "/" + id
}
func (v *View) pruneSecretAnswers(detail domain.SessionDetail) {
	if v.secretAnswers == nil {
		v.secretAnswers = map[string]string{}
		v.secretBindings = map[string]*editBinding{}
	}
	for key := range v.secretAnswers {
		keep := false
		for _, r := range detail.Requests {
			if (r.State.AwaitingResolution()) && strings.HasPrefix(key, r.SessionID+"/"+r.ID+"/") {
				keep = true
				break
			}
		}
		if strings.HasPrefix(key, detail.Session.ID+"/") && !keep {
			delete(v.secretAnswers, key)
			delete(v.secretBindings, key)
		}
	}
}
func (v *View) requestBody(t *n.Theme, r domain.PendingRequest, question int, expanded func() bool) {
	if question >= 0 {
		v.questionField(t, r, r.Questions[question], expanded)
		return
	}
	sig := v.signals()
	if r.SecurityWarning != "" {
		font := n.Font{Family: t.Font, Size: 12, Weight: 500}
		n.Row().Key("security-warning").Style(
			style.Width(style.Fill),
			style.Gap(6),
			style.Padding(6, 10),
			style.Background(style.Palette.Warning.Alpha(.08)),
			style.BorderWidth(1),
			style.BorderColor(style.Palette.Warning.Alpha(.35)),
			style.Radius(6),
			style.Align(style.Baseline),
		).Children(func() {
			transcriptSymbol(transcriptShieldIcon, r.SecurityWarning, font, t.Warning)
			n.Text(r.SecurityWarning).Style(style.Width(style.Fill), style.FontSize(12), style.FixedLineHeight(18), style.TextColor(style.Palette.Warning)).Selectable()
		})
	}
	if r.AlwaysAllowDecision() != "" {
		n.Text(conversationui.AlwaysAllowNotice).Style(style.FontSize(12), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted))
	}
	hasContext := r.DecisionReason != "" || r.BlockedPath != "" || (r.Notice != "" && r.Kind != "external") || r.Text != ""
	if hasContext {
		n.Column().Key("request-context").Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
			if r.DecisionReason != "" {
				n.Text("请求原因："+r.DecisionReason).Key("decision-reason").Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted)).Selectable()
			}
			if r.BlockedPath != "" {
				n.Row().Key("blocked-path").Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Baseline)).Children(func() {
					n.Text("受限路径").Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(colorSubtle), style.NoShrink(true))
					n.Text(r.BlockedPath).Style(
						style.Font(func() string { return sig.appearanceSig.Get().CodeFont }),
						style.FontSize(11),
						style.FixedLineHeight(16),
						style.Padding(1, 5),
						style.Background(style.Palette.Surface),
						style.BorderWidth(1),
						style.BorderColor(style.Palette.Border),
						style.Radius(4),
						style.TextColor(style.Palette.TextMuted),
					).Selectable()
				})
			}
			if r.Notice != "" && r.Kind != "external" {
				n.Text(r.Notice).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
			}
			if r.Text != "" {
				n.Text(r.Text).Style(style.Width(style.Fill), style.FontSize(12), style.FixedLineHeight(20)).Selectable()
			}
		})
	}
	switch r.Kind {
	case "form":
		for i, f := range r.Fields {
			f.Title = conversationui.FormFieldTitle(r.Fields, i)
			v.formField(t, r, f)
		}
	case "permissions":
		if len(r.Choices) > 0 {
			_ = v.requestSelection(r, "permissions", r.Choices)
			n.Column().Key("permission-choices").Style(style.Width(style.Fill)).Children(func() {
				for i, choice := range r.Choices {
					choice := choice
					if i > 0 {
						processingPanelDivider(t)
					}
					if choice.Restriction {
						n.Text(choice.Label).Style(style.FontSize(11), style.FixedLineHeight(requestChoiceLineHeight), style.TextColor(style.Palette.TextMuted), style.Padding(5, requestChoicePaddingX))
						continue
					}
					checkedSig := n.NewSignal(containsSelection(v.requestSelection(r, "permissions", nil), choice.ID))
					n.Watch(sig.requestsRev.Get, func(_, _ uint64) {
						checkedSig.Set(containsSelection(v.requestSelection(r, "permissions", nil), choice.ID))
					})
					controlFeedback(requestCheckbox(t, checkedSig, choice.Label), 4).Key("perm:" + choice.ID).OnChange(func() {
						sel := toggleSelection(v.requestSelection(r, "permissions", nil), choice.ID, checkedSig.Peek())
						v.saveRequestSelection(r, "permissions", sel)
						v.bump(sig.requestsRev)
					})
				}
			})
		}
	case "external":
		if r.URL != "" || r.Notice != "" {
			n.Column().Key("external-meta").Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
				if r.URL != "" {
					n.Text(r.URL).Style(style.FontSize(12), style.FixedLineHeight(20)).Selectable()
				}
				if r.Notice != "" {
					n.Text(r.Notice).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted))
				}
			})
		}
	case "approval":
		var files []domain.FileChange
		for _, item := range v.Model.Details[r.SessionID].Items {
			if item.ID == r.ItemID {
				files = append(files, item.Files...)
			}
		}
		if len(files) > 0 {
			n.Column().Key("approval-files").Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
				for _, file := range files {
					n.Text(file.Path).Style(style.FontSize(12), style.FixedLineHeight(20)).Selectable()
				}
			})
		}
		feedbackKey := requestKey(r, "feedback")
		fb := textBinding(v.customBindings, feedbackKey, v.Model.Answers[feedbackKey])
		fbSig := v.stringSignal("req-feedback:"+feedbackKey, &fb.Text)
		textField(fbSig).Placeholder("补充说明或拒绝理由（可选）…").OnChange(func() {
			val := fbSig.Peek()
			v.Model.Answers[feedbackKey] = val
			fb.Text = val
			fb.LastModel = val
			v.bump(sig.requestsRev)
		}).Key("feedback:"+feedbackKey).Style(style.Width(style.Fill), style.Height(30), style.Padding(4, 8), style.FontSize(12), style.PlaceholderColor(colorSubtle)).Label("补充说明")
	}
}

const (
	initialQuestionOptions     = 3
	requestChoiceIndicatorSize = 14
	requestChoiceIndicatorGap  = 8
	requestChoiceLineHeight    = 18
	requestChoicePaddingY      = 7
	requestChoicePaddingX      = 6
	requestChoiceTextIndent    = requestChoicePaddingX + requestChoiceIndicatorSize + requestChoiceIndicatorGap
)

func requestChoiceIndicator(label string, font n.Font, draw func(p *n.Painter, r n.Rect)) n.Element {
	m := inlineFontMetrics(label, font)
	var box n.Element
	n.RichText(func() {
		box = n.Box().Ref(&box).Style(
			style.Width(requestChoiceIndicatorSize),
			style.Height(m.ascent+m.descent),
			style.BaselineShift(-m.descent),
		).Draw(func(p *n.Painter, r n.Rect) {
			r.Y += m.ascent - (requestChoiceIndicatorSize/2 + m.center)
			r.H = requestChoiceIndicatorSize
			draw(p, r)
		})
	}).Style(fontStyleAttr(font), style.FixedLineHeight(requestChoiceLineHeight), style.SingleLine(true), style.NoShrink(true)).Role(n.RoleNone)
	return box
}

func requestRadio(t *n.Theme, selected *n.Signal[string], value, label string) n.Element {
	font := n.Font{Family: t.Font, Size: 12, Weight: 400}
	hovered := n.NewSignal(false)
	isOn := func() bool { return selected.Get() == value }
	initOn := float32(0)
	if selected.Peek() == value {
		initOn = 1
	}
	onAnim := n.NewAnimated(initOn, nonMotionAnimation(130*time.Millisecond))
	n.Watch(isOn, func(on, _ bool) {
		if on {
			onAnim.Animate(1, nonMotionAnimation(130*time.Millisecond))
		} else {
			onAnim.Animate(0, nonMotionAnimation(130*time.Millisecond))
		}
	})
	var e n.Element
	e = n.RadioBase(selected, value).Ref(&e).Style(
		style.Width(style.Fill),
		style.MinHeight(32),
		style.Padding(requestChoicePaddingY, requestChoicePaddingX),
		style.Gap(requestChoiceIndicatorGap),
		style.Align(style.Baseline),
	).FocusRing(false).Label(label).OnHover(func(in bool) { hovered.Set(in) })
	e.Children(func() {
		ind := requestChoiceIndicator(label, font, func(p *n.Painter, r n.Rect) {
			th := p.Theme()
			prog := onAnim.Peek()
			radius := float32(requestChoiceIndicatorSize) / 2
			fillColor := th.Background.Mix(th.Accent, prog)
			borderColor := th.Border.Mix(th.Text, .25)
			if hovered.Peek() || prog > 0.5 {
				borderColor = th.Accent
			}
			p.Fill(r, fillColor, radius)
			if prog < .99 {
				p.Border(r, borderColor.Alpha(1-prog), 1, radius)
			}
			if prog > .02 {
				dot := float32(6) * (.55 + .45*prog)
				p.Fill(n.Rect{X: r.X + (r.W-dot)/2, Y: r.Y + (r.H-dot)/2, W: dot, H: dot}, th.AccentText.Alpha(prog), dot/2)
			}
			if e.Valid() && e.FocusVisible() {
				p.FocusRing(r, radius)
			}
		})
		n.Watch(func() float32 {
			_ = hovered.Get()
			return onAnim.Get()
		}, func(_, _ float32) {
			if ind.Valid() {
				ind.Repaint()
			}
		})
		if label != "" {
			n.Text(label).Style(style.FontSize(font.Size), style.FixedLineHeight(requestChoiceLineHeight), style.MinWidth(0), style.Shrink(1))
		}
	})
	return e
}

func requestCheckbox(t *n.Theme, checked *n.Signal[bool], label string) n.Element {
	font := n.Font{Family: t.Font, Size: 12, Weight: 400}
	hovered := n.NewSignal(false)
	initOn := float32(0)
	if checked.Peek() {
		initOn = 1
	}
	onAnim := n.NewAnimated(initOn, nonMotionAnimation(130*time.Millisecond))
	n.Watch(checked.Get, func(on, _ bool) {
		if on {
			onAnim.Animate(1, nonMotionAnimation(130*time.Millisecond))
		} else {
			onAnim.Animate(0, nonMotionAnimation(130*time.Millisecond))
		}
	})
	var e n.Element
	e = n.CheckboxBase(checked).Ref(&e).Style(
		style.Width(style.Fill),
		style.MinHeight(32),
		style.Padding(requestChoicePaddingY, requestChoicePaddingX),
		style.Gap(requestChoiceIndicatorGap),
		style.Align(style.Baseline),
	).FocusRing(false).Label(label).OnHover(func(in bool) { hovered.Set(in) })
	e.Children(func() {
		ind := requestChoiceIndicator(label, font, func(p *n.Painter, r n.Rect) {
			th := p.Theme()
			prog := onAnim.Peek()
			const radius float32 = 3
			fillColor := th.Background.Mix(th.Accent, prog)
			borderColor := th.Border.Mix(th.Text, .25)
			if hovered.Peek() || prog > 0.5 {
				borderColor = th.Accent
			}
			p.Fill(r, fillColor, radius)
			if prog < .99 {
				p.Border(r, borderColor.Alpha(1-prog), 1, radius)
			}
			if prog > .02 {
				p.Icon(check, r, th.AccentText.Alpha(prog))
			}
			if e.Valid() && e.FocusVisible() {
				p.FocusRing(r, radius)
			}
		})
		n.Watch(func() float32 {
			_ = hovered.Get()
			return onAnim.Get()
		}, func(_, _ float32) {
			if ind.Valid() {
				ind.Repaint()
			}
		})
		if label != "" {
			n.Text(label).Style(style.FontSize(font.Size), style.FixedLineHeight(requestChoiceLineHeight), style.MinWidth(0), style.Shrink(1))
		}
	})
	return e
}

func (v *View) customQuestionActive(key string) bool {
	switch v.Model.Answers["source:"+key] {
	case "custom":
		return true
	case "preset":
		return false
	}
	value := v.Model.Answers[key]
	return value != "" && value == v.Model.Answers["custom:"+key]
}

func (v *View) useCustomQuestionAnswer(key, value string) {
	v.Model.Answers["source:"+key] = "custom"
	v.Model.Answers["custom:"+key] = value
	v.Model.Answers[key] = value
}

func (v *View) questionAnswer(r domain.PendingRequest, q domain.Question) string {
	key := requestKey(r, q.ID)
	if q.Secret {
		return v.secretAnswers[key]
	}
	return v.Model.Answers[key]
}

func (v *View) questionValues(r domain.PendingRequest, q domain.Question) []string {
	key := requestKey(r, q.ID)
	if q.Secret {
		if strings.TrimSpace(v.secretAnswers[key]) == "" {
			return nil
		}
		return []string{v.secretAnswers[key]}
	}
	if q.MultiSelect {
		var values []string
		for _, selected := range v.requestSelection(r, q.ID, nil) {
			if trimmed := strings.TrimSpace(selected); trimmed != "" && !containsSelection(values, trimmed) {
				values = append(values, trimmed)
			}
		}
		if q.Custom || len(q.Options) == 0 {
			if custom := strings.TrimSpace(v.Model.Answers["custom:"+key]); custom != "" && !containsSelection(values, custom) {
				values = append(values, custom)
			}
		}
		return values
	}
	value := v.Model.Answers[key]
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return []string{value}
}

func (v *View) questionField(t *n.Theme, r domain.PendingRequest, q domain.Question, expanded func() bool) {
	v.questionPrompt(t, q)
	v.questionChoices(t, r, q, expanded, nil)
}

func (v *View) questionPrompt(t *n.Theme, q domain.Question) {
	if q.Header != "" {
		n.Text(q.Header).Key("header").Style(
			style.AlignSelf(style.Start),
			style.FontSize(transcriptCaptionSize),
			style.FixedLineHeight(18),
			style.Padding(1, 6),
			style.Background(style.Palette.Surface),
			style.BorderWidth(1),
			style.BorderColor(style.Palette.Border),
			style.Radius(4),
			style.TextColor(style.Palette.TextMuted),
		)
	}
	n.Text(q.Text).Style(style.FontSize(13), style.FixedLineHeight(20))
}

func (v *View) questionChoices(t *n.Theme, r domain.PendingRequest, q domain.Question, expanded func() bool, answerSurface func(string, n.Element)) {
	sig := v.signals()
	key := requestKey(r, q.ID)
	if q.Secret {
		binding := textBinding(v.secretBindings, key, v.secretAnswers[key])
		secretSig := v.stringSignal("req-secret:"+key, &binding.Text)
		textField(secretSig).Password(true).OnChange(func() {
			val := secretSig.Peek()
			v.secretAnswers[key] = val
			binding.Text = val
			binding.LastModel = val
			v.bump(sig.requestsRev)
		}).Key("secret:"+key).Style(style.Width(style.Fill), style.Height(32), style.Padding(5, 8), style.FontSize(12)).Label("敏感答案")
		return
	}
	if len(q.Options) > 0 {
		headCount := min(initialQuestionOptions, len(q.Options))
		headOptions := q.Options[:headCount]
		tailOptions := q.Options[headCount:]
		if q.MultiSelect {
			renderMultiOption := func(i int, option domain.Option) {
				if i > 0 {
					processingPanelDivider(t)
				}
				checkedSig := n.NewSignal(containsSelection(v.requestSelection(r, q.ID, nil), option.Label))
				n.Watch(sig.requestsRev.Get, func(_, _ uint64) {
					checkedSig.Set(containsSelection(v.requestSelection(r, q.ID, nil), option.Label))
				})
				choice := controlFeedback(requestCheckbox(t, checkedSig, option.Label).Tooltip(option.Description), 4).Key("multi:" + option.Label).OnChange(func() {
					selectedValues := toggleSelection(v.requestSelection(r, q.ID, nil), option.Label, checkedSig.Peek())
					v.saveRequestSelection(r, q.ID, selectedValues)
					v.bump(sig.requestsRev)
				})
				if answerSurface != nil {
					if checkedSig.Peek() {
						answerSurface(option.Label, choice)
					}
					n.Watch(checkedSig.Get, func(on, _ bool) {
						if on {
							answerSurface(option.Label, choice)
						}
					})
				}
				if option.Description != "" {
					n.Text(option.Description).Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.Padding(0, 6, 6, requestChoiceTextIndent))
				}
				if option.Preview != "" {
					n.Row().Key("preview:"+option.Label).Style(style.Width(style.Fill), style.Padding(0, 6, 6, requestChoiceTextIndent)).Children(func() {
						n.Text(option.Preview).Style(
							style.Grow(1),
							style.Font(func() string { return sig.appearanceSig.Get().CodeFont }),
							style.FontSize(11),
							style.FixedLineHeight(16),
							style.Padding(6, 8),
							style.Background(colorCodeSurface),
							style.BorderWidth(1),
							style.BorderColor(style.Palette.Border),
							style.Radius(6),
							style.TextColor(style.Palette.TextMuted),
						).Selectable()
					})
				}
			}
			n.Column().Style(style.Width(style.Fill)).Children(func() {
				for i, option := range headOptions {
					renderMultiOption(i, option)
				}
				if len(tailOptions) > 0 {
					n.Show(expanded, func() {
						n.Column().Key("extra-options").Style(style.Width(style.Fill), style.Overflow(style.Clip), disclosureStyle(160*time.Millisecond)).Children(func() {
							for i, option := range tailOptions {
								renderMultiOption(headCount+i, option)
							}
						})
					})
				}
			})
		} else {
			presetOf := func() string {
				if v.customQuestionActive(key) {
					return ""
				}
				return v.Model.Answers[key]
			}
			selected := textBinding(v.answerBindings, key, presetOf())
			selectedSig := v.stringSignal("req-radio:"+key, &selected.Text)
			n.Watch(sig.requestsRev.Get, func(_, _ uint64) {
				p := presetOf()
				if selectedSig.Peek() != p {
					selected.Text = p
					selected.LastModel = p
					selectedSig.Set(p)
				}
			})
			renderSingleOption := func(i int, option domain.Option) {
				if i > 0 {
					processingPanelDivider(t)
				}
				choice := controlFeedback(requestRadio(t, selectedSig, option.Label, option.Label).Tooltip(option.Description), 4).Key("single:" + option.Label).OnChange(func() {
					val := selectedSig.Peek()
					v.Model.Answers[key] = val
					v.Model.Answers["source:"+key] = "preset"
					selected.Text = val
					selected.LastModel = val
					v.bump(sig.requestsRev)
				})
				if answerSurface != nil {
					if selectedSig.Peek() == option.Label {
						answerSurface(option.Label, choice)
					}
					n.Watch(selectedSig.Get, func(val, _ string) {
						if val == option.Label {
							answerSurface(option.Label, choice)
						}
					})
				}
				if option.Description != "" {
					n.Text(option.Description).Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.Padding(0, 6, 6, requestChoiceTextIndent))
				}
				if option.Preview != "" {
					n.Row().Key("preview:"+option.Label).Style(style.Width(style.Fill), style.Padding(0, 6, 6, requestChoiceTextIndent)).Children(func() {
						n.Text(option.Preview).Style(
							style.Grow(1),
							style.Font(func() string { return sig.appearanceSig.Get().CodeFont }),
							style.FontSize(11),
							style.FixedLineHeight(16),
							style.Padding(6, 8),
							style.Background(colorCodeSurface),
							style.BorderWidth(1),
							style.BorderColor(style.Palette.Border),
							style.Radius(6),
							style.TextColor(style.Palette.TextMuted),
						).Selectable()
					})
				}
			}
			n.Column().Style(style.Width(style.Fill)).Children(func() {
				for i, option := range headOptions {
					renderSingleOption(i, option)
				}
				if len(tailOptions) > 0 {
					n.Show(expanded, func() {
						n.Column().Key("extra-options").Style(style.Width(style.Fill), style.Overflow(style.Clip), disclosureStyle(160*time.Millisecond)).Children(func() {
							for i, option := range tailOptions {
								renderSingleOption(headCount+i, option)
							}
						})
					})
				}
			})
		}
	}
	if q.Custom || len(q.Options) == 0 {
		custom := textBinding(v.customBindings, key, v.Model.Answers["custom:"+key])
		customSig := v.stringSignal("req-custom:"+key, &custom.Text)
		input := n.TextAreaBase(customSig).Lines(1, 4).Placeholder("输入答案…").OnChange(func() {
			val := customSig.Peek()
			if q.MultiSelect {
				v.Model.Answers["custom:"+key] = val
			} else {
				v.useCustomQuestionAnswer(key, val)
			}
			custom.Text = val
			custom.LastModel = val
			v.bump(sig.requestsRev)
		}).Key("answer:"+key).Style(
			style.Width(style.Fill),
			style.MinHeight(32),
			style.MaxHeight(96),
			style.Padding(5, 8),
			style.FontSize(12),
			style.FixedLineHeight(20),
			style.Background(colorRaised),
			style.BorderWidth(1),
			style.BorderColor(style.Palette.Border),
			style.Radius(requestRadius),
			style.PlaceholderColor(colorSubtle),
		).Label("自定义答案")
		fieldFeedback(input)
		if answerSurface != nil {
			trackCustom := func() {
				if (q.MultiSelect || v.customQuestionActive(key) || len(q.Options) == 0) && strings.TrimSpace(customSig.Peek()) != "" {
					answerSurface(strings.TrimSpace(customSig.Peek()), input)
				}
			}
			trackCustom()
			n.Watch(sig.requestsRev.Get, func(_, _ uint64) {
				trackCustom()
			})
		}
	}
}

func (v *View) questionSelectionControls(t *n.Theme, page requestPage, expandedOptions map[string]bool, expandedRev *n.Signal[uint64], position *n.ScrollState) func() string {
	sig := v.signals()
	q := page.request.Questions[page.question]
	if q.Secret {
		return func() string { return "" }
	}
	key := requestKey(page.request, q.ID)
	long := len(q.Options) > initialQuestionOptions
	isExpanded := func() bool {
		if expandedRev != nil {
			_ = expandedRev.Get()
		}
		return expandedOptions[page.key()]
	}
	type selState struct {
		status      string
		canUseDraft bool
	}
	stateMemo := n.NewMemo(func() selState {
		_ = sig.requestsRev.Get()
		exp := isExpanded()
		var st selState
		if q.MultiSelect {
			selected := v.requestSelection(page.request, q.ID, nil)
			hiddenSelected := 0
			for i := initialQuestionOptions; i < len(q.Options); i++ {
				if containsSelection(selected, q.Options[i].Label) {
					hiddenSelected++
				}
			}
			if long && !exp && hiddenSelected > 0 {
				st.status = fmt.Sprintf("已选 %d 项", len(selected))
			}
		} else {
			value, draft := v.Model.Answers[key], v.Model.Answers["custom:"+key]
			custom := v.customQuestionActive(key)
			st.canUseDraft = q.Custom && len(q.Options) > 0 && !custom && strings.TrimSpace(draft) != ""
			index := slices.IndexFunc(q.Options, func(option domain.Option) bool { return option.Label == value })
			if q.Custom && len(q.Options) > 0 && strings.TrimSpace(value) != "" {
				if custom {
					st.status = "将提交自定义答案"
				} else if index >= 0 {
					st.status = "将提交预设「" + value + "」"
				}
			} else if long && !exp && !custom && index >= initialQuestionOptions {
				st.status = "已选「" + value + "」"
			}
		}
		return st
	})

	if long {
		controlFeedback(n.Button(func() string {
			if isExpanded() {
				return "收起选项"
			}
			return fmt.Sprintf("显示其余 %d 项", len(q.Options)-initialQuestionOptions)
		}).Style(style.Radius(6)), 6).Style(
			style.Height(configurationControlHeight),
			style.Padding(0, configurationHoverInset),
			style.FontSize(configurationValueSize),
			style.FontWeight(400),
			style.Justify(style.Start),
			style.Background(style.Transparent),
			style.BorderWidth(0),
			style.BorderColor(style.Transparent),
		).Label(func() string {
			if isExpanded() {
				return "收起选项"
			}
			return fmt.Sprintf("显示全部 %d 个选项", len(q.Options))
		}).Expanded(isExpanded).OnClick(func() {
			wasExpanded := expandedOptions[page.key()]
			expandedOptions[page.key()] = !wasExpanded
			if expandedRev != nil {
				expandedRev.Set(expandedRev.Peek() + 1)
			}
			if wasExpanded && position != nil {
				position.ScrollTo(0, 0)
			}
		})
	}
	n.Show(func() bool { return stateMemo.Get().canUseDraft }, func() {
		configurationAction("使用自定义答案").OnClick(func() {
			v.useCustomQuestionAnswer(key, v.Model.Answers["custom:"+key])
			v.bump(sig.requestsRev)
		})
	})
	return func() string { return stateMemo.Get().status }
}

// Answer feedback shares the action row without adding a line on selection.
func questionStatusText(text func() string) n.Element {
	return n.Text(text).Style(
		style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted),
		style.MinWidth(0), style.Shrink(1), style.SingleLine(true), style.Ellipsis("…"),
	).TooltipTruncated().Role(n.RoleStatus)
}

func (v *View) formField(t *n.Theme, r domain.PendingRequest, f domain.FormField) {
	sig := v.signals()
	key := requestKey(r, f.ID)
	if _, set := v.Model.Answers[key]; !set {
		if len(f.Default) > 0 {
			v.saveRequestSelection(r, f.ID, f.Default)
		} else if f.Type == "array" && f.Required {
			v.saveRequestSelection(r, f.ID, []string{})
		} else if f.Type == "boolean" {
			v.saveRequestSelection(r, f.ID, []string{"false"})
		}
	}
	n.Column().Key("form-field:"+f.ID).Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
		title := f.Title
		if f.Required {
			title += " *"
		}
		if f.Type != "boolean" || f.Description != "" {
			n.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
				if f.Type != "boolean" {
					n.Text(title).Style(style.FontSize(12), style.FixedLineHeight(20))
				}
				if f.Description != "" {
					n.Text(f.Description).Style(style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted))
				}
			})
		}
		if f.Type == "boolean" {
			isTrue := func() bool {
				vals := v.requestSelection(r, f.ID, nil)
				return len(vals) == 1 && vals[0] == "true"
			}
			checkedSig := n.NewSignal(isTrue())
			n.Watch(sig.requestsRev.Get, func(_, _ uint64) { checkedSig.Set(isTrue()) })
			controlFeedback(requestCheckbox(t, checkedSig, title), 4).OnChange(func() {
				value := "false"
				if checkedSig.Peek() {
					value = "true"
				}
				v.saveRequestSelection(r, f.ID, []string{value})
				v.bump(sig.requestsRev)
			})
			return
		}
		if len(f.Options) > 0 {
			n.Column().Style(style.Width(style.Fill)).Children(func() {
				if f.Type == "array" {
					for i, option := range f.Options {
						option := option
						if i > 0 {
							processingPanelDivider(t)
						}
						checkedSig := n.NewSignal(containsSelection(v.requestSelection(r, f.ID, nil), option.Value))
						n.Watch(sig.requestsRev.Get, func(_, _ uint64) {
							checkedSig.Set(containsSelection(v.requestSelection(r, f.ID, nil), option.Value))
						})
						controlFeedback(requestCheckbox(t, checkedSig, option.Label), 4).Key("opt:" + option.Value).OnChange(func() {
							vals := toggleSelection(v.requestSelection(r, f.ID, nil), option.Value, checkedSig.Peek())
							v.saveRequestSelection(r, f.ID, vals)
							v.bump(sig.requestsRev)
						})
					}
				} else {
					curVal := func() string {
						vals := v.requestSelection(r, f.ID, nil)
						if len(vals) > 0 {
							return vals[0]
						}
						return ""
					}
					valSig := n.NewSignal(curVal())
					n.Watch(sig.requestsRev.Get, func(_, _ uint64) { valSig.Set(curVal()) })
					for i, option := range f.Options {
						option := option
						if i > 0 {
							processingPanelDivider(t)
						}
						controlFeedback(requestRadio(t, valSig, option.Value, option.Label), 4).Key("opt:" + option.Value).OnChange(func() {
							v.saveRequestSelection(r, f.ID, []string{valSig.Peek()})
							v.bump(sig.requestsRev)
						})
					}
				}
			})
			return
		}
		values := v.requestSelection(r, f.ID, nil)
		value := ""
		if len(values) > 0 {
			value = values[0]
		}
		binding := textBinding(v.answerBindings, key, value)
		fieldSig := v.stringSignal("req-form:"+key, &binding.Text)
		input := textField(fieldSig).OnChange(func() {
			val := fieldSig.Peek()
			v.saveRequestSelection(r, f.ID, []string{val})
			binding.Text = val
			binding.LastModel = val
			v.bump(sig.requestsRev)
		}).Key("form-input:"+key).Style(style.Width(style.Fill), style.Height(32), style.Padding(5, 8), style.FontSize(12)).Label(f.Title)
		if f.Type == "integer" || f.Type == "number" {
			input.Style(style.MaxWidth(140))
		}
		if hint := formFieldHint(f); hint != "" {
			n.Text(hint).Key("hint").Style(style.FontSize(11), style.FixedLineHeight(16), style.TextColor(colorSubtle))
		}
	})
}

func formFieldHint(f domain.FormField) string {
	var parts []string
	if f.Format != "" {
		parts = append(parts, "格式："+f.Format)
	}
	if f.MinLength != nil && f.MaxLength != nil {
		parts = append(parts, fmt.Sprintf("长度 %d–%d", *f.MinLength, *f.MaxLength))
	} else if f.MinLength != nil {
		parts = append(parts, fmt.Sprintf("至少 %d 字符", *f.MinLength))
	} else if f.MaxLength != nil {
		parts = append(parts, fmt.Sprintf("最多 %d 字符", *f.MaxLength))
	}
	if f.Minimum != nil && f.Maximum != nil {
		parts = append(parts, fmt.Sprintf("范围 %g–%g", *f.Minimum, *f.Maximum))
	} else if f.Minimum != nil {
		parts = append(parts, fmt.Sprintf("最小 %g", *f.Minimum))
	} else if f.Maximum != nil {
		parts = append(parts, fmt.Sprintf("最大 %g", *f.Maximum))
	}
	if f.MinItems != nil && f.MaxItems != nil {
		parts = append(parts, fmt.Sprintf("可选 %d–%d 项", *f.MinItems, *f.MaxItems))
	} else if f.MinItems != nil {
		parts = append(parts, fmt.Sprintf("至少选 %d 项", *f.MinItems))
	} else if f.MaxItems != nil {
		parts = append(parts, fmt.Sprintf("最多选 %d 项", *f.MaxItems))
	}
	return strings.Join(parts, " · ")
}
func containsSelection(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}
func toggleSelection(values []string, value string, selected bool) []string {
	out := []string{}
	for _, v := range values {
		if v != value {
			out = append(out, v)
		}
	}
	if selected {
		out = append(out, value)
	}
	return out
}
func (v *View) requestSelection(r domain.PendingRequest, id string, defaults []domain.RequestChoice) []string {
	key := requestKey(r, id)
	raw, set := v.Model.Answers[key]
	if !set && defaults != nil {
		values := []string{}
		for _, choice := range defaults {
			if !choice.Restriction {
				values = append(values, choice.ID)
			}
		}
		v.saveRequestSelection(r, id, values)
		return values
	}
	var values []string
	json.Unmarshal([]byte(raw), &values)
	return values
}
func (v *View) saveRequestSelection(r domain.PendingRequest, id string, values []string) {
	b, _ := json.Marshal(values)
	v.Model.Answers[requestKey(r, id)] = string(b)
}
func (v *View) formAnswers(r domain.PendingRequest) map[string][]string {
	answers := map[string][]string{}
	for _, f := range r.Fields {
		if values := v.requestSelection(r, f.ID, nil); len(values) > 0 || f.Type == "array" && f.Required {
			answers[f.ID] = values
		}
	}
	return answers
}

func (v *View) requestActions(t *n.Theme, page requestPage, expandedOptions map[string]bool, expandedRev *n.Signal[uint64], position *n.ScrollState, focused func() bool) {
	sig := v.signals()
	r := page.request
	disabledOf := func() bool {
		_ = sig.requestsRev.Get()
		st := v.requestAction(r)
		return !v.Model.Connected || r.State != "pending" || st.busy
	}
	n.Row().Style(style.Width(style.Fill), style.Wrap(page.question < 0), style.Gap(messageFooterGap), style.Align(style.Center)).Children(func() {
		action := func(label, decision string, primary bool, answersFn func() map[string][]string, extraDisabled func() bool) {
			captionOf := func() string {
				_ = sig.requestsRev.Get()
				st := v.requestAction(r)
				if st.busy && st.decision == decision {
					return "正在提交"
				}
				return label
			}
			isDisabled := func() bool {
				return disabledOf() || (extraDisabled != nil && extraDisabled())
			}
			run := func() {
				if isDisabled() {
					return
				}
				var ans map[string][]string
				if answersFn != nil {
					ans = answersFn()
				}
				v.respond(r, domain.Answer{RequestID: r.ID, Revision: r.Revision, Decision: decision, Answers: ans})
				v.bump(sig.requestsRev)
			}
			var button n.Element
			if primary {
				button = controlFeedback(n.PrimaryButton(captionOf).Key("respond:"+decision).Style(style.Radius(requestRadius), style.Height(processingPanelActionHeight), style.FontSize(12)).Disabled(isDisabled), requestRadius, true)
			} else {
				button = controlFeedback(n.Button(captionOf).Key("respond:"+decision).Style(style.Radius(requestRadius)), requestRadius).Style(
					style.FontWeight(400),
					style.Justify(style.Start),
					style.Background(style.Transparent),
					style.BorderWidth(0),
					style.BorderColor(style.Transparent),
					style.Height(processingPanelActionHeight),
					style.FontSize(12),
				).Disabled(isDisabled)
			}
			button.Description(label).OnClick(run)
			if primary && (r.Kind == "form" || len(r.Questions) > 0) {
				n.Shortcut(n.Cmd, n.KeyEnter, func() {
					if focused != nil && focused() && !isDisabled() {
						run()
					}
				})
			}
		}
		switch r.Kind {
		case "approval":
			feedbackOf := func() string { return strings.TrimSpace(v.Model.Answers[requestKey(r, "feedback")]) }
			choices := conversationui.ApprovalChoices(r)
			if len(choices) == 0 && r.Notice == "" {
				choices = []domain.RequestChoice{{ID: "accept", Label: "允许"}, {ID: "decline", Label: "拒绝"}}
			}
			for i, choice := range choices {
				choice := choice
				captionOf := func() string {
					_ = sig.requestsRev.Get()
					st := v.requestAction(r)
					if st.busy && st.decision == choice.ID {
						return "正在提交"
					}
					return choice.Label
				}
				var button n.Element
				if i == 0 && choice.ID != r.DenyAndStop {
					button = controlFeedback(n.PrimaryButton(captionOf).Key("respond:"+choice.ID).Style(style.Radius(requestRadius), style.Height(processingPanelActionHeight), style.FontSize(12)).Disabled(disabledOf), requestRadius, true)
				} else {
					button = controlFeedback(n.Button(captionOf).Key("respond:"+choice.ID).Style(style.Radius(requestRadius)), requestRadius).Style(
						style.FontWeight(400),
						style.Justify(style.Start),
						style.Background(style.Transparent),
						style.BorderWidth(0),
						style.BorderColor(style.Transparent),
						style.Height(processingPanelActionHeight),
						style.FontSize(12),
					).Disabled(disabledOf)
				}
				button.OnClick(func() {
					v.respond(r, domain.Answer{RequestID: r.ID, Revision: r.Revision, Decision: choice.ID, Feedback: feedbackOf()})
					v.bump(sig.requestsRev)
				})
			}
			for _, sug := range r.Suggestions {
				sug := sug
				ghost(sug.Label, requestRadius).Key("suggest:"+sug.ID).Style(style.Height(processingPanelActionHeight), style.FontSize(12)).Disabled(disabledOf).OnClick(func() {
					v.respond(r, domain.Answer{RequestID: r.ID, Revision: r.Revision, Decision: "accept", SuggestionID: sug.ID, Feedback: feedbackOf()})
					v.bump(sig.requestsRev)
				})
			}
		case "permissions":
			selectedOf := func() []string {
				_ = sig.requestsRev.Get()
				return v.requestSelection(r, "permissions", r.Choices)
			}
			answersFn := func() map[string][]string { return map[string][]string{"permissions": selectedOf()} }
			noSelection := func() bool { return len(selectedOf()) == 0 }
			action("允许本轮", "turn", true, answersFn, noSelection)
			action("本会话允许所选项", "session", false, answersFn, noSelection)
			if id := r.AlwaysAllowDecision(); id != "" {
				action(conversationui.SessionAllowLabel, id, false, answersFn, noSelection)
			}
			action("拒绝", "decline", false, nil, nil)
			if r.DenyAndStop != "" {
				action(conversationui.DenyAndStopLabel, r.DenyAndStop, false, nil, nil)
			}
		case "form":
			answersFn := func() map[string][]string {
				_ = sig.requestsRev.Get()
				return v.formAnswers(r)
			}
			invalidForm := func() bool {
				_, err := domain.FormContent(r.Fields, answersFn())
				return err != nil
			}
			action("确认表单", "accept", true, answersFn, invalidForm)
			action("拒绝", "decline", false, nil, nil)
			action("取消", "cancel", false, nil, nil)
		case "external":
			if r.URL != "" {
				u, err := url.Parse(r.URL)
				safe := err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil
				controlFeedback(n.PrimaryButton("在浏览器中继续").Style(style.Radius(requestRadius), style.Height(processingPanelActionHeight), style.FontSize(12)).Disabled(func() bool { return disabledOf() || !safe }), requestRadius, true).OnClick(func() {
					if err := mygo.Shell.OpenExternal(r.URL); err != nil {
						v.Model.Error = err.Error()
						v.bump(sig.bannerRev)
					}
				})
			}
			action("拒绝", "decline", false, nil, nil)
			action("取消", "cancel", false, nil, nil)
		default:
			answersFn := func() map[string][]string {
				_ = sig.requestsRev.Get()
				ans := map[string][]string{}
				for _, q := range r.Questions {
					ans[q.ID] = v.questionValues(r, q)
				}
				return ans
			}
			missing := n.NewMemo(func() int {
				_ = sig.requestsRev.Get()
				count := 0
				for _, q := range r.Questions {
					if len(v.questionValues(r, q)) == 0 {
						count++
					}
				}
				return count
			})
			hasMissing := func() bool { return missing.Get() > 0 }
			action("提交答案", "", true, answersFn, hasMissing)
			if page.question >= 0 {
				status := v.questionSelectionControls(t, page, expandedOptions, expandedRev, position)
				n.Show(func() bool { return status() != "" }, func() { questionStatusText(status) })
				n.Show(hasMissing, func() {
					questionStatusText(func() string { return fmt.Sprintf("还有 %d 个问题未回答", missing.Get()) })
				})
			}
		}
	})
}

func (v *View) openSourceRequest(item domain.Item) {
	page := 0
	for _, r := range v.Model.Details[v.Model.SessionID].Requests {
		if item.ID == "request:"+r.ID {
			if r.State.AwaitingResolution() {
				v.Model.Pager[v.Model.SessionID] = page
				v.Model.SetCollapsed(v.Model.SessionID, false)
				v.bump(v.signals().requestsRev)
			}
			return
		}
		if r.State.AwaitingResolution() {
			page += max(1, len(r.Questions))
		}
	}
}

// Receipts stay in the journal at confirmation time. The transcript renders
// them at the request anchor, including when only that page is loaded.
type inlineRequestReceipt struct {
	kind  string
	parts []domain.ContentPart
}

type requestReceiptIndex map[string]inlineRequestReceipt

func requestReceipts(requests []domain.PendingRequest) requestReceiptIndex {
	receipts := make(requestReceiptIndex)
	for _, r := range requests {
		if domain.HasInlineRequestReceipt(r.Kind) && r.State == domain.RequestAnswered && len(r.Receipt) > 0 {
			receipts["request:"+r.ID] = inlineRequestReceipt{r.Kind, r.Receipt}
		}
	}
	return receipts
}

func (receipts requestReceiptIndex) recordResult(item domain.Item) {
	if anchor := domain.InlineRequestResultAnchor(item); anchor != "" && receipts[anchor].kind == "" && len(item.Parts) > 0 {
		receipts[anchor] = inlineRequestReceipt{item.Presentation, item.Parts}
	}
}

func (receipts requestReceiptIndex) attach(item domain.Item) domain.Item {
	if item.Kind == "request" && item.Status == string(domain.RequestAnswered) {
		if receipt, ok := receipts[item.ID]; ok {
			item.Presentation, item.Parts = receipt.kind, receipt.parts
		}
	}
	return item
}

func (v *View) answeredQuestion(t *n.Theme, item domain.Item, child bool, progress func() float32) {
	key := fmt.Sprintf("question-answer:%s/%t/%s", v.Model.DraftKey(), child, item.ID)
	expandedSig := n.NewSignal(v.Model.Collapsed[key])
	labelOf := func() string {
		exp := expandedSig.Get()
		label := "已回答"
		if len(item.Parts) > 1 {
			label = fmt.Sprintf("已回答 %d 个问题", len(item.Parts))
		} else if !exp {
			if summary := strings.Join(strings.Fields(item.Parts[0].Text), " "); summary != "" {
				label += " · " + summary
			}
		}
		if !child && item.WorkID != "" {
			label = v.requestWork(item.WorkID).Title + " · " + label
		}
		return label
	}
	initLabel := labelOf()
	n.Column().Key("answered-question").Style(style.Width(style.Fill), style.MinWidth(0)).Children(func() {
		button := control().Style(
			style.AlignSelf(style.Start),
			style.MinHeight(20),
			style.MinWidth(0),
			style.Justify(style.Start),
			textHoverStyle(style.Palette.TextMuted),
		).Label(labelOf).Expanded(expandedSig.Get)
		button.Children(func() {
			font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
			n.Row().Style(style.MinWidth(0), style.Gap(toolSummaryGap), style.Align(style.Baseline)).Children(func() {
				transcriptSymbol(transcriptQuestionIcon, initLabel, font, subtle(t))
				text := n.Text(labelOf).Key("answer-summary").Style(
					style.SingleLine(true),
					style.MinWidth(0),
					style.Shrink(1),
					style.Ellipsis("…"),
					style.FontSize(11),
					style.FixedLineHeight(20),
				).TooltipTruncated()

				requestStatusText(text, progress)
				inlineSymbolRotated(transcriptChevron, initLabel, font, 14, subtle(t), motionAnimation(180*time.Millisecond), func() float32 {
					if expandedSig.Get() {
						return 0
					}
					return -90
				}).Style(style.NoShrink(true))
			})
		})
		button.OnClick(func() {
			next := !expandedSig.Peek()
			if next {
				v.Model.SetCollapsed(key, true)
			} else {
				v.Model.ForgetCollapsed(key)
			}
			expandedSig.Set(next)
		})
		n.Show(expandedSig.Get, func() {
			requestReceiptDetails(t, item.Parts)
		})
	})
}

func requestReceiptDetails(t *n.Theme, parts []domain.ContentPart) {
	n.Column().Key("details").Style(
		style.Width(style.Fill),
		style.Padding(4, 0, 0, transcriptGlyphSlot+toolSummaryGap),
		style.Gap(8),
		style.Overflow(style.Clip),
		disclosureStyle(180*time.Millisecond),
	).Children(func() {
		requestReceiptParts(t, parts)
	})
}

func requestReceiptParts(t *n.Theme, parts []domain.ContentPart) {
	for _, part := range parts {
		n.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
			if part.Label != "" {
				n.Text(part.Label).Style(style.FontSize(12), style.FixedLineHeight(20), style.TextColor(style.Palette.TextMuted)).Selectable()
			}
			n.Text(part.Text).Style(style.FontSize(13), style.FixedLineHeight(20)).Selectable()
		})
	}
}

func (v *View) requestResult(t *n.Theme, item domain.Item) {
	v.requestResultWithStream(t, item, v.replyStreams[item.ID], true)
}
func (v *View) requestResultWithStream(t *n.Theme, item domain.Item, stream *replyStream, origin bool) {
	c := n.Current()
	initProgress := float32(1)
	if stream != nil {
		if stream.live() && !n.Untrack(c.Preferences).ReduceMotion {
			initProgress = n.EaseOut(min(1, max(0, float32(c.Now().Sub(stream.changedAt))/float32(receiptEntranceDuration))))
		}
		stream.mount()
	}
	progAnim := n.NewAnimated(initProgress, n.Animation{Duration: receiptEntranceDuration, Ease: n.EaseOut})
	if initProgress < 1 {
		progAnim.Animate(1, n.Animation{Duration: receiptEntranceDuration, Ease: n.EaseOut})
		v.watchReplyReveal(stream, progAnim.Settled)
	}
	n.Column().Key("request-result").Style(
		style.Width(style.Fill),
		style.Padding(0, 0, 0, 12),
		style.Gap(8),
		style.Opacity(progAnim.Get),
		style.Y(func() float32 { return 6 * (1 - progAnim.Get()) }),
	).Label("回答结果").Draw(func(p *n.Painter, r n.Rect) {
		p.Fill(n.Rect{X: r.X, Y: r.Y + 2, W: 1, H: max(0, r.H-4)}, p.Theme().Border, 0)
	}).Children(func() {
		if origin && item.WorkID != "" {
			v.requestOrigin(t, domain.PendingRequest{WorkID: item.WorkID})
		}
		requestReceiptParts(t, item.Parts)
	})
}
