package ui

import (
	"encoding/json"
	"fmt"
	"github.com/egoist/mygo"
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
func (v *View) requestBody(c *n.Context, t *n.Theme, r domain.PendingRequest, question int, expanded bool) {
	if question >= 0 {
		v.questionField(c, t, r, r.Questions[question], expanded)
		return
	}
	if r.SecurityWarning != "" {
		font := n.Font{Family: t.Font, Size: 12, Weight: 500}
		n.Row(c.Key("security-warning")).FillWidth().Gap(6).Padding(6, 10).
			Background(t.Warning.Alpha(.08)).Border(1, t.Warning.Alpha(.35)).Radius(6).AlignItems(n.Baseline).Children(func() {
			transcriptSymbol(c, transcriptShieldIcon, r.SecurityWarning, font, t.Warning)
			n.Text(c, r.SecurityWarning).FillWidth().FontSize(12).FixedLineHeight(18).TextColor(t.Warning).Selectable()
		})
	}
	hasContext := r.DecisionReason != "" || r.BlockedPath != "" || (r.Notice != "" && r.Kind != "external") || r.Text != ""
	if hasContext {
		n.Column(c.Key("request-context")).FillWidth().Gap(4).Children(func() {
			if r.DecisionReason != "" {
				n.Text(c.Key("decision-reason"), "请求原因："+r.DecisionReason).FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted).Selectable()
			}
			if r.BlockedPath != "" {
				n.Row(c.Key("blocked-path")).FillWidth().Gap(6).AlignItems(n.Baseline).Children(func() {
					n.Text(c, "受限路径").FontSize(11).FixedLineHeight(16).TextColor(subtle(t)).Shrink(0)
					n.Text(c, r.BlockedPath).Font(v.Model.Preferences.CodeFont).FontSize(11).FixedLineHeight(16).Padding(1, 5).Background(t.Surface).Border(1, t.Border).Radius(4).TextColor(t.TextMuted).Selectable()
				})
			}
			if r.Notice != "" && r.Kind != "external" {
				n.Text(c, r.Notice).FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted)
			}
			if r.Text != "" {
				n.Text(c, r.Text).FillWidth().FontSize(12).FixedLineHeight(20).Selectable()
			}
		})
	}
	switch r.Kind {
	case "form":
		for i, f := range r.Fields {
			f.Title = conversationui.FormFieldTitle(r.Fields, i)
			v.formField(c.Key(f.ID), t, r, f)
		}
	case "permissions":
		selected := v.requestSelection(r, "permissions", r.Choices)
		if len(r.Choices) > 0 {
			n.Column(c.Key("permission-choices")).FillWidth().Children(func() {
				for i, choice := range r.Choices {
					if i > 0 {
						processingPanelDivider(c, t)
					}
					if choice.Restriction {
						n.Text(c, choice.Label).FontSize(11).FixedLineHeight(requestChoiceLineHeight).TextColor(t.TextMuted).
							Padding(5, requestChoicePaddingX)
						continue
					}
					checked := containsSelection(selected, choice.ID)
					if controlFeedback(c, requestCheckbox(c.Key(choice.ID), t, &checked, choice.Label), 4).Changed() {
						selected = toggleSelection(selected, choice.ID, checked)
						v.saveRequestSelection(r, "permissions", selected)
					}
				}
			})
		}
	case "external":
		if r.URL != "" || r.Notice != "" {
			n.Column(c.Key("external-meta")).FillWidth().Gap(4).Children(func() {
				if r.URL != "" {
					n.Text(c, r.URL).FontSize(12).FixedLineHeight(20).Selectable()
				}
				if r.Notice != "" {
					n.Text(c, r.Notice).FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted)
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
			n.Column(c.Key("approval-files")).FillWidth().Gap(2).Children(func() {
				for _, file := range files {
					n.Text(c, file.Path).FontSize(12).FixedLineHeight(20).Selectable()
				}
			})
		}
		feedbackKey := requestKey(r, "feedback")
		fb := textBinding(v.customBindings, feedbackKey, v.Model.Answers[feedbackKey])
		input := textField(c.Key("approval-feedback:"+feedbackKey), &fb.Text).FillWidth().Height(30).Padding(4, 8).FontSize(12).Label("补充说明").Placeholder("补充说明或拒绝理由（可选）…").PlaceholderColor(subtle(t))
		if input.Changed() {
			v.Model.Answers[feedbackKey] = fb.Text
			fb.LastModel = fb.Text
		}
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

func requestChoiceIndicator(c *n.Context, label string, font n.Font, draw func(p *n.Painter, r n.Rect)) n.Element {
	m := inlineFontMetrics(label, font)
	return n.RichText(c, n.Span{Text: string(rune(0xFFFC)), ObjectWidth: requestChoiceIndicatorSize, ObjectHeight: m.ascent, ObjectDescent: m.descent}).
		Font(font.Family).FontSize(font.Size).FontWeight(font.Weight).FixedLineHeight(requestChoiceLineHeight).
		Role(n.RoleNone).Shrink(0).
		DrawObjects(func(p *n.Painter, _ int, r n.Rect) {
			r.Y += m.ascent - (requestChoiceIndicatorSize/2 + m.center)
			r.W, r.H = requestChoiceIndicatorSize, requestChoiceIndicatorSize
			draw(p, r)
		})
}

func requestRadio(c *n.Context, t *n.Theme, selected *string, value, label string) n.Element {
	font := n.Font{Family: t.Font, Size: 12, Weight: 400}
	e := n.RadioBase(c, selected, value).FillWidth().MinHeight(32).Padding(requestChoicePaddingY, requestChoicePaddingX).
		Gap(requestChoiceIndicatorGap).AlignItems(n.Baseline).FocusRing(false).Label(label)
	on := *selected == value
	focused := e.FocusVisible()
	hovered := e.Hovered()
	targetOn := float32(0)
	if on {
		targetOn = 1
	}
	onProgress := e.AnimateTo("radio-on", targetOn, nonMotionAnimation(c, 130*time.Millisecond))
	borderTarget := t.Border.Mix(t.Text, .25)
	if hovered || on {
		borderTarget = t.Accent
	}
	borderColor := e.AnimateColor("radio-border", borderTarget, nonMotionAnimation(c, 120*time.Millisecond))
	fillColor := t.Background.Mix(t.Accent, onProgress)
	e.Children(func() {
		requestChoiceIndicator(c, label, font, func(p *n.Painter, r n.Rect) {
			radius := float32(requestChoiceIndicatorSize) / 2
			p.Fill(r, fillColor, radius)
			if onProgress < .99 {
				p.Stroke(r, borderColor.Alpha(1-onProgress), radius, 1)
			}
			if onProgress > .02 {
				dot := float32(6) * (.55 + .45*onProgress)
				p.Fill(n.Rect{X: r.X + (r.W-dot)/2, Y: r.Y + (r.H-dot)/2, W: dot, H: dot}, t.AccentText.Alpha(onProgress), dot/2)
			}
			if focused {
				p.FocusRing(r, [4]float32{radius, radius, radius, radius})
			}
		})
		if label != "" {
			n.Text(c, label).FontSize(font.Size).FixedLineHeight(requestChoiceLineHeight).MinWidth(0).Shrink(1)
		}
	})
	return e
}

func requestCheckbox(c *n.Context, t *n.Theme, checked *bool, label string) n.Element {
	font := n.Font{Family: t.Font, Size: 12, Weight: 400}
	e := n.CheckboxBase(c, checked).FillWidth().MinHeight(32).Padding(requestChoicePaddingY, requestChoicePaddingX).
		Gap(requestChoiceIndicatorGap).AlignItems(n.Baseline).FocusRing(false).Label(label)
	on := *checked
	focused := e.FocusVisible()
	hovered := e.Hovered()
	targetOn := float32(0)
	if on {
		targetOn = 1
	}
	onProgress := e.AnimateTo("check-on", targetOn, nonMotionAnimation(c, 130*time.Millisecond))
	borderTarget := t.Border.Mix(t.Text, .25)
	if hovered || on {
		borderTarget = t.Accent
	}
	borderColor := e.AnimateColor("check-border", borderTarget, nonMotionAnimation(c, 120*time.Millisecond))
	fillColor := t.Background.Mix(t.Accent, onProgress)
	e.Children(func() {
		requestChoiceIndicator(c, label, font, func(p *n.Painter, r n.Rect) {
			const radius float32 = 3
			p.Fill(r, fillColor, radius)
			if onProgress < .99 {
				p.Stroke(r, borderColor.Alpha(1-onProgress), radius, 1)
			}
			if onProgress > .02 {
				p.Icon(check, r, t.AccentText.Alpha(onProgress))
			}
			if focused {
				p.FocusRing(r, [4]float32{radius, radius, radius, radius})
			}
		})
		if label != "" {
			n.Text(c, label).FontSize(font.Size).FixedLineHeight(requestChoiceLineHeight).MinWidth(0).Shrink(1)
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

func (v *View) questionField(c *n.Context, t *n.Theme, r domain.PendingRequest, q domain.Question, expanded bool) {
	key := requestKey(r, q.ID)
	if q.Header != "" {
		n.Text(c.Key("header"), q.Header).AlignSelf(n.Start).FontSize(transcriptCaptionSize).FixedLineHeight(18).
			Padding(1, 6).Background(t.Surface).Border(1, t.Border).Radius(4).TextColor(t.TextMuted)
	}
	n.Text(c, q.Text).FontSize(13).FixedLineHeight(20)
	if q.Secret {
		binding := textBinding(v.secretBindings, key, v.secretAnswers[key])
		input := textField(c.Key("secret:"+key), &binding.Text).Password().FillWidth().Height(32).Padding(5, 8).FontSize(12).Label("敏感答案")
		if input.Changed() {
			v.secretAnswers[key] = binding.Text
			binding.LastModel = binding.Text
		}
		return
	}
	if len(q.Options) > 0 {
		headCount := min(initialQuestionOptions, len(q.Options))
		headOptions := q.Options[:headCount]
		tailOptions := q.Options[headCount:]
		if q.MultiSelect {
			selectedValues := v.requestSelection(r, q.ID, nil)
			renderMultiOption := func(i int, option domain.Option) {
				if i > 0 {
					processingPanelDivider(c, t)
				}
				checked := containsSelection(selectedValues, option.Label)
				if controlFeedback(c, requestCheckbox(c.Key(option.Label), t, &checked, option.Label).Tooltip(option.Description), 4).Changed() {
					selectedValues = toggleSelection(selectedValues, option.Label, checked)
					v.saveRequestSelection(r, q.ID, selectedValues)
				}
				if option.Description != "" {
					n.Text(c, option.Description).FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted).Padding(0, 6, 6, requestChoiceTextIndent)
				}
				if option.Preview != "" {
					n.Row(c.Key("preview:"+option.Label)).FillWidth().Padding(0, 6, 6, requestChoiceTextIndent).Children(func() {
						n.Text(c, option.Preview).Grow(1).Font(v.Model.Preferences.CodeFont).FontSize(11).FixedLineHeight(16).
							Padding(6, 8).Background(codeSurface(t)).Border(1, t.Border).Radius(6).TextColor(t.TextMuted).Selectable()
					})
				}
			}
			n.Column(c).FillWidth().Children(func() {
				for i, option := range headOptions {
					renderMultiOption(i, option)
				}
				if expanded && len(tailOptions) > 0 {
					n.Column(c.Key("extra-options")).FillWidth().Clip().Transition(disclosureMotion(c, 160*time.Millisecond)).Children(func() {
						for i, option := range tailOptions {
							renderMultiOption(headCount+i, option)
						}
					})
				}
			})
		} else {
			preset := v.Model.Answers[key]
			if v.customQuestionActive(key) {
				preset = ""
			}
			selected := textBinding(v.answerBindings, key, preset)
			renderSingleOption := func(i int, option domain.Option) {
				if i > 0 {
					processingPanelDivider(c, t)
				}
				if controlFeedback(c, requestRadio(c.Key(option.Label), t, &selected.Text, option.Label, option.Label).Tooltip(option.Description), 4).Changed() {
					v.Model.Answers[key] = selected.Text
					v.Model.Answers["source:"+key] = "preset"
					selected.LastModel = selected.Text
				}
				if option.Description != "" {
					n.Text(c, option.Description).FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted).Padding(0, 6, 6, requestChoiceTextIndent)
				}
				if option.Preview != "" {
					n.Row(c.Key("preview:"+option.Label)).FillWidth().Padding(0, 6, 6, requestChoiceTextIndent).Children(func() {
						n.Text(c, option.Preview).Grow(1).Font(v.Model.Preferences.CodeFont).FontSize(11).FixedLineHeight(16).
							Padding(6, 8).Background(codeSurface(t)).Border(1, t.Border).Radius(6).TextColor(t.TextMuted).Selectable()
					})
				}
			}
			n.Column(c).FillWidth().Children(func() {
				for i, option := range headOptions {
					renderSingleOption(i, option)
				}
				if expanded && len(tailOptions) > 0 {
					n.Column(c.Key("extra-options")).FillWidth().Clip().Transition(disclosureMotion(c, 160*time.Millisecond)).Children(func() {
						for i, option := range tailOptions {
							renderSingleOption(headCount+i, option)
						}
					})
				}
			})
		}
	}
	if q.Custom || len(q.Options) == 0 {
		custom := textBinding(v.customBindings, key, v.Model.Answers["custom:"+key])
		input := n.TextAreaBase(c.Key("answer:"+key), &custom.Text).FillWidth().Lines(1, 4).MinHeight(32).MaxHeight(96).Padding(5, 8).FontSize(12).FixedLineHeight(20).Background(raised(t)).Border(1, t.Border).Radius(requestRadius).Label("自定义答案").Placeholder("输入答案…").PlaceholderColor(subtle(t))
		fieldFeedback(c, input)
		if input.Changed() {
			if q.MultiSelect {
				v.Model.Answers["custom:"+key] = custom.Text
			} else {
				v.useCustomQuestionAnswer(key, custom.Text)
			}
			custom.LastModel = custom.Text
		}
	}
}

func (v *View) questionSelectionControls(c *n.Context, t *n.Theme, page requestPage, expandedOptions map[string]bool, position *n.ScrollState) {
	q := page.request.Questions[page.question]
	if q.Secret {
		return
	}
	key := requestKey(page.request, q.ID)
	long := len(q.Options) > initialQuestionOptions
	expanded := expandedOptions[page.key()]
	status := ""
	canUseDraft := false
	if q.MultiSelect {
		selected := v.requestSelection(page.request, q.ID, nil)
		hiddenSelected := 0
		for i := initialQuestionOptions; i < len(q.Options); i++ {
			if containsSelection(selected, q.Options[i].Label) {
				hiddenSelected++
			}
		}
		if long && !expanded && hiddenSelected > 0 {
			status = fmt.Sprintf("已选 %d 项", len(selected))
		}
	} else {
		value, draft := v.Model.Answers[key], v.Model.Answers["custom:"+key]
		custom := v.customQuestionActive(key)
		canUseDraft = q.Custom && len(q.Options) > 0 && !custom && strings.TrimSpace(draft) != ""
		index := slices.IndexFunc(q.Options, func(option domain.Option) bool { return option.Label == value })
		if q.Custom && len(q.Options) > 0 && strings.TrimSpace(value) != "" {
			if custom {
				status = "将提交自定义答案"
			} else if index >= 0 {
				status = "将提交预设「" + value + "」"
			}
		} else if long && !expanded && !custom && index >= initialQuestionOptions {
			status = "已选「" + value + "」"
		}
	}
	if long {
		label := fmt.Sprintf("显示全部 %d 个选项", len(q.Options))
		text := fmt.Sprintf("显示其余 %d 项", len(q.Options)-initialQuestionOptions)
		if expanded {
			label, text = "收起选项", "收起选项"
		}
		if configurationAction(c.Key("question-option-count"), text).Label(label).Expanded(expanded).Clicked() {
			expandedOptions[page.key()] = !expanded
			if expanded && position != nil {
				position.ScrollTo(0, 0, motionAnimation(c, 180*time.Millisecond))
			}
		}
	}
	if canUseDraft && configurationAction(c.Key("activate-custom-answer"), "使用自定义答案").Clicked() {
		v.useCustomQuestionAnswer(key, v.Model.Answers["custom:"+key])
		c.Services().Invalidate()
	}
	if status != "" {
		n.Text(c, status).FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted).Role(n.RoleStatus)
	}
}
func (v *View) formField(c *n.Context, t *n.Theme, r domain.PendingRequest, f domain.FormField) {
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
	values := v.requestSelection(r, f.ID, nil)
	n.Column(c).FillWidth().Gap(4).Children(func() {
		title := f.Title
		if f.Required {
			title += " *"
		}
		if f.Type != "boolean" || f.Description != "" {
			n.Column(c).FillWidth().Gap(2).Children(func() {
				if f.Type != "boolean" {
					n.Text(c, title).FontSize(12).FixedLineHeight(20)
				}
				if f.Description != "" {
					n.Text(c, f.Description).FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted)
				}
			})
		}
		if f.Type == "boolean" {
			checked := len(values) == 1 && values[0] == "true"
			if controlFeedback(c, requestCheckbox(c, t, &checked, title), 4).Changed() {
				value := "false"
				if checked {
					value = "true"
				}
				v.saveRequestSelection(r, f.ID, []string{value})
			}
			return
		}
		if len(f.Options) > 0 {
			n.Column(c).FillWidth().Children(func() {
				for i, option := range f.Options {
					if i > 0 {
						processingPanelDivider(c, t)
					}
					if f.Type == "array" {
						checked := containsSelection(values, option.Value)
						if controlFeedback(c, requestCheckbox(c.Key(option.Value), t, &checked, option.Label), 4).Changed() {
							values = toggleSelection(values, option.Value, checked)
							v.saveRequestSelection(r, f.ID, values)
						}
					} else {
						value := ""
						if len(values) > 0 {
							value = values[0]
						}
						if controlFeedback(c, requestRadio(c.Key(option.Value), t, &value, option.Value, option.Label), 4).Changed() {
							values = []string{value}
							v.saveRequestSelection(r, f.ID, values)
						}
					}
				}
			})
			return
		}
		value := ""
		if len(values) > 0 {
			value = values[0]
		}
		binding := textBinding(v.answerBindings, key, value)
		input := textField(c.Key("form:"+key), &binding.Text).FillWidth().Height(32).Padding(5, 8).FontSize(12).Label(f.Title)
		if f.Type == "integer" || f.Type == "number" {
			input.MaxWidth(140)
		}
		if input.Changed() {
			v.saveRequestSelection(r, f.ID, []string{binding.Text})
			binding.LastModel = binding.Text
		}
		if hint := formFieldHint(f); hint != "" {
			n.Text(c.Key("hint"), hint).FontSize(11).FixedLineHeight(16).TextColor(subtle(t))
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
func (v *View) requestActions(c *n.Context, t *n.Theme, page requestPage, expandedOptions map[string]bool, position *n.ScrollState, focused bool) {
	r := page.request
	state := v.requestAction(r)
	disabled := !v.Model.Connected || r.State != "pending" || state.busy
	n.Row(c).FillWidth().Wrap().Gap(messageFooterGap).AlignItems(n.Center).Children(func() {
		action := func(label, decision string, primary bool, answers map[string][]string, extraDisabled bool) {
			var button n.Element
			caption := label
			if state.busy && state.decision == decision {
				caption = "正在提交"
			}
			actionKey := c.Key("respond:" + decision)
			if primary {
				button = controlFeedback(c, n.PrimaryButton(actionKey, caption).Radius(requestRadius).Height(processingPanelActionHeight).FontSize(12).Disabled(disabled || extraDisabled), requestRadius, true)
			} else {
				button = ghost(actionKey, caption, requestRadius).Height(processingPanelActionHeight).FontSize(12).Disabled(disabled || extraDisabled)
			}
			if caption != label {
				button.Description(label)
			}
			if button.Clicked() || primary && !disabled && !extraDisabled &&
				(r.Kind == "form" || len(r.Questions) > 0) && focused && c.Shortcut(n.Cmd, n.KeyEnter) {
				v.respond(r, domain.Answer{RequestID: r.ID, Revision: r.Revision, Decision: decision, Answers: answers})
			}
		}
		switch r.Kind {
		case "approval":
			feedback := strings.TrimSpace(v.Model.Answers[requestKey(r, "feedback")])
			choices := r.Choices
			if len(choices) == 0 && r.Notice == "" {
				choices = []domain.RequestChoice{{ID: "accept", Label: "允许这一次"}, {ID: "decline", Label: "拒绝"}}
			}
			for i, choice := range choices {
				choice := choice
				var button n.Element
				caption := choice.Label
				if state.busy && state.decision == choice.ID {
					caption = "正在提交"
				}
				actionKey := c.Key("respond:" + choice.ID)
				if i == 0 {
					button = controlFeedback(c, n.PrimaryButton(actionKey, caption).Radius(requestRadius).Height(processingPanelActionHeight).FontSize(12).Disabled(disabled), requestRadius, true)
				} else {
					button = ghost(actionKey, caption, requestRadius).Height(processingPanelActionHeight).FontSize(12).Disabled(disabled)
				}
				if button.Clicked() {
					v.respond(r, domain.Answer{RequestID: r.ID, Revision: r.Revision, Decision: choice.ID, Feedback: feedback})
				}
			}
			for _, s := range r.Suggestions {
				s := s
				btn := ghost(c.Key("suggest:"+s.ID), s.Label, requestRadius).Height(processingPanelActionHeight).FontSize(12).Disabled(disabled)
				if btn.Clicked() {
					v.respond(r, domain.Answer{RequestID: r.ID, Revision: r.Revision, Decision: "accept", SuggestionID: s.ID, Feedback: feedback})
				}
			}
		case "permissions":
			selected := v.requestSelection(r, "permissions", r.Choices)
			answers := map[string][]string{"permissions": selected}
			action("允许本轮", "turn", true, answers, len(selected) == 0)
			action("允许本会话", "session", false, answers, len(selected) == 0)
			action("拒绝", "decline", false, nil, false)
		case "form":
			answers := v.formAnswers(r)
			_, err := domain.FormContent(r.Fields, answers)
			action("确认表单", "accept", true, answers, err != nil)
			action("拒绝", "decline", false, nil, false)
			action("取消", "cancel", false, nil, false)
		case "external":
			if r.URL != "" {
				u, err := url.Parse(r.URL)
				safe := err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil
				if controlFeedback(c, n.PrimaryButton(c, "在浏览器中继续").Radius(requestRadius).Height(processingPanelActionHeight).FontSize(12).Disabled(disabled || !safe), requestRadius, true).Clicked() {
					if err := mygo.Shell.OpenExternal(r.URL); err != nil {
						v.Model.Error = err.Error()
					}
				}
			}
			action("拒绝", "decline", false, nil, false)
			action("取消", "cancel", false, nil, false)
		default:
			answers := map[string][]string{}
			missing := 0
			for _, q := range r.Questions {
				values := v.questionValues(r, q)
				if len(values) == 0 {
					missing++
				}
				answers[q.ID] = values
			}
			action("提交答案", "", true, answers, missing > 0)
			if page.question >= 0 {
				v.questionSelectionControls(c, t, page, expandedOptions, position)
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
				v.Model.Collapsed[v.Model.SessionID] = false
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

func (v *View) answeredQuestion(c *n.Context, t *n.Theme, item domain.Item, child bool, progress float32) {
	key := fmt.Sprintf("question-answer:%s/%t/%s", v.Model.DraftKey(), child, item.ID)
	expanded := v.Model.Collapsed[key]
	label := "已回答"
	if len(item.Parts) > 1 {
		label = fmt.Sprintf("已回答 %d 个问题", len(item.Parts))
	} else if !expanded {
		if summary := strings.Join(strings.Fields(item.Parts[0].Text), " "); summary != "" {
			label += " · " + summary
		}
	}
	if !child && item.WorkID != "" {
		label = v.requestWork(item.WorkID).Title + " · " + label
	}
	n.Column(c.Key("answered-question")).FillWidth().MinWidth(0).Children(func() {
		button := control(c.Key("summary")).AlignSelf(n.Start).MinHeight(20).MinWidth(0).Justify(n.Start).Label(label).Expanded(expanded)
		button.Children(func() {
			font := n.Font{Family: t.Font, Size: transcriptCaptionSize, Weight: 400}
			color := textHoverColor(c, button, t.TextMuted)
			n.Row(c).MinWidth(0).Gap(7).AlignItems(n.Baseline).Children(func() {
				transcriptSymbol(c.Key("question-icon"), transcriptQuestionIcon, label, font, subtle(t))
				text := n.Text(c.Key("answer-summary"), label).SingleLine().MinWidth(0).Shrink(1).Ellipsis("…").TooltipWhenTruncated(label).
					FontSize(11).FixedLineHeight(20).TextColor(color)
				requestStatusText(text, progress)
				angle := float32(-90)
				if expanded {
					angle = 0
				}
				inlineSymbol(c.Key("answer-disclosure"), transcriptChevron, label, font, 14, subtle(t), angle).Shrink(0)
			})
		})
		if button.Clicked() {
			if expanded {
				delete(v.Model.Collapsed, key)
			} else {
				v.Model.Collapsed[key] = true
			}
		}
		if expanded {
			requestReceiptDetails(c, t, item.Parts)
		}
	})
}

func requestReceiptDetails(c *n.Context, t *n.Theme, parts []domain.ContentPart) {
	n.Column(c.Key("details")).FillWidth().Padding(4, 0, 0, transcriptGlyphSlot+7).Gap(8).Clip().Transition(disclosureMotion(c, 180*time.Millisecond)).Children(func() {
		requestReceiptParts(c, t, parts)
	})
}

func requestReceiptParts(c *n.Context, t *n.Theme, parts []domain.ContentPart) {
	for _, part := range parts {
		n.Column(c).FillWidth().Gap(2).Children(func() {
			if part.Label != "" {
				n.Text(c, part.Label).FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted).Selectable()
			}
			n.Text(c, part.Text).FontSize(13).FixedLineHeight(20).Selectable()
		})
	}
}

func (v *View) requestResult(c *n.Context, t *n.Theme, item domain.Item) {
	v.requestResultWithStream(c, t, item, v.replyStreams[item.ID], true)
}
func (v *View) requestResultWithStream(c *n.Context, t *n.Theme, item domain.Item, stream *replyStream, origin bool) {
	progress := float32(1)
	if stream != nil {
		if stream.live() && !c.Preferences().ReduceMotion {
			progress = n.EaseOut(min(1, max(0, float32(c.Now().Sub(stream.changedAt))/float32(receiptEntranceDuration))))
		}
		stream.mount()
		stream.seen, stream.revealing = v.replyFrame, progress < 1
		if stream.revealing {
			c.AnimationFrame()
		}
	}
	// A newly virtualized row is born with all its parents, so an element
	// Enter transition is deliberately skipped by MyGo. Drive live receipts
	// from their arrival clock instead; old/remounted rows stay settled.
	n.Column(c.Key("request-result")).FillWidth().Padding(0, 0, 0, 12).Gap(8).Label("回答结果").Opacity(progress).Transform(n.Translation(0, 6*(1-progress))).Draw(func(p *n.Painter, r n.Rect) {
		p.Fill(n.Rect{X: r.X, Y: r.Y + 2, W: 1, H: max(0, r.H-4)}, t.Border, 0)
	}).Children(func() {
		if origin && item.WorkID != "" {
			v.requestOrigin(c, t, domain.PendingRequest{WorkID: item.WorkID})
		}
		requestReceiptParts(c, t, item.Parts)
	})
}
