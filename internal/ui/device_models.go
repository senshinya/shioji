package ui

import (
	"encoding/json"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"slices"
	"strconv"
	"strings"
	"time"
)

const modelStarPath = "m10 2 2.4 4.9 5.4.8-3.9 3.8.9 5.4L10 14.3l-4.8 2.6.9-5.4L2.2 7.7l5.4-.8z"

var modelStar = svg(modelStarPath)
var modelStarFilled = n.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><path fill="currentColor" stroke="currentColor" stroke-width="1.2" stroke-linejoin="round" d="` + modelStarPath + `"/></svg>`))
var modelGrip = dotIcon("M7 4h.1M13 4h.1M7 10h.1M13 10h.1M7 16h.1M13 16h.1")

type deviceModelDrag struct{ device, harness, id string }

func toggleModelValue(values []string, id string) []string {
	out := slices.Clone(values)
	if i := slices.Index(out, id); i >= 0 {
		return slices.Delete(out, i, i+1)
	}
	return append(out, id)
}
func modelOrderAt(models []domain.Model, from string, index int) []string {
	order := make([]string, 0, len(models))
	for _, m := range models {
		if m.ID != from {
			order = append(order, m.ID)
		}
	}
	index = max(0, min(index, len(order)))
	return slices.Insert(order, index, from)
}
func modelCapabilityTip(m domain.Model) string {
	var lines []string
	if m.ID != modelName(m) {
		lines = append(lines, m.ID)
	}
	if m.MaxInputTokens > 0 {
		lines = append(lines, "最大输入 "+strconv.FormatInt(m.MaxInputTokens, 10)+" tokens")
	}
	if m.MaxOutputTokens > 0 {
		lines = append(lines, "最大输出 "+strconv.FormatInt(m.MaxOutputTokens, 10)+" tokens")
	}
	for _, entry := range []struct {
		name string
		flag *bool
	}{{"图片输入", m.ImageInput}, {"工具调用", m.ToolCalls}} {
		if entry.flag != nil {
			prefix := "支持"
			if !*entry.flag {
				prefix = "不支持"
			}
			lines = append(lines, prefix+entry.name)
		}
	}
	return strings.Join(lines, "\n")
}

func modelName(m domain.Model) string {
	if m.Name != "" {
		return m.Name
	}
	return m.ID
}

func (v *View) deviceModels(t *n.Theme, key string, info domain.HarnessInfo, setupDevice ...string) {
	v.deviceModelsDyn(t, key, func() domain.HarnessInfo { return info }, setupDevice...)
}

func (v *View) deviceModelsDyn(t *n.Theme, key string, infoFn func() domain.HarnessInfo, setupDevice ...string) {
	v.deviceModelList(t, key, infoFn, nil, setupDevice...)
}
func (v *View) deviceModelList(t *n.Theme, key string, infoFn func() domain.HarnessInfo, editor *deviceAgentEditor, setupDevice ...string) {
	c := n.Current()
	info := n.Untrack(infoFn)
	device := v.Model.ConnectionDeviceID(key)
	if len(setupDevice) > 0 {
		device = setupDevice[0]
	}
	stale := info.State == domain.RuntimeUnavailable || info.State == domain.RuntimeRefreshing
	headerAttrs := []s.Attr{s.Width(s.Fill), s.Height(configurationSectionHeader), s.Align(s.Start)}
	if len(setupDevice) > 0 {
		headerAttrs = []s.Attr{s.Width(s.Fill), s.Height(28), s.Align(s.Baseline)}
	}
	n.Row().Style(headerAttrs...).Children(func() {
		size, line, weight := float32(14), float32(28), s.Weight(500)
		if len(setupDevice) > 0 {
			size, line, weight = 13, 20, 400
		}
		n.Text("模型").Style(s.FontSize(size), s.FontWeight(weight), s.FixedLineHeight(line), s.Grow(1))
		if info.ModelRefresh != nil {
			label, tip := app.ModelRefreshStatus(info.ModelRefresh)
			n.Text(label).Style(s.FontSize(12), s.FixedLineHeight(line), s.TextColor(s.Palette.TextMuted), s.MarginEnd(8)).Tooltip(tip)
		} else if stale {
			n.Text("上次读取").Style(s.FontSize(12), s.FixedLineHeight(line), s.TextColor(s.Palette.TextMuted), s.MarginEnd(8))
		}
		connected := v.deviceState(key).Connected
		if len(setupDevice) > 0 && key == "" {
			connected = v.sshCheck == sshSelecting || v.sshCheck == sshSaving
		}
		refresh := configurationAction("刷新").Disabled(v.Controller == nil || !connected)
		if len(setupDevice) == 0 {
			refresh.Style(s.MarginEnd(-configurationHoverInset))
		}
		refresh.OnClick(func() {
			if len(setupDevice) > 0 {
				v.recheckWelcomeAgent(key, info.ID)
			} else {
				v.checkAgent(key, info.ID, editor)
			}
		})
	})

	preview := n.NewSignalFunc([]string(nil), slices.Equal)
	modelRev := n.NewSignal(uint64(0))
	orderedModels := func() []domain.Model {
		cur := infoFn()
		pref := v.Model.ModelPreference(device, cur.ID)
		if order := preview.Peek(); len(order) > 0 {
			return (app.ModelMenuPreferences{Order: order}).Ordered(cur.Models, false)
		}
		return pref.Ordered(cur.Models, false)
	}
	targetHeight := func() float32 {
		h := float32(len(infoFn().Models)) * configurationRowHeight
		if len(setupDevice) > 0 {
			h = min(float32(configurationListHeight), h)
		}
		return h
	}
	heightAnim := n.AnimateTo(targetHeight, motionAnimation(180*time.Millisecond))
	var viewport n.Element
	if len(setupDevice) > 0 {
		viewport = n.ScrollView().Key("model-list-scroll").Style(
			s.Width(s.Fill),
			s.Height(func() s.Length { return s.Px(heightAnim.Get()) }),
		).Label("模型列表滚动区")
	} else {
		viewport = n.Column().Key("model-list-scroll").Style(
			s.AlignSelf(s.Stretch),
			s.Margin(0, -configurationHoverInset, 0, -configurationHoverInset),
			s.NoShrink(true),
			s.Overflow(s.Clip),
			s.Height(func() s.Length { return s.Px(heightAnim.Get()) }),
		).Label("模型列表区域")
	}
	rowMoveAnim := n.Animate(&n.Transition{
		Position:  true,
		Animation: motionAnimation(160 * time.Millisecond),
	})
	rowStyle := s.Of(
		s.Width(s.Fill),
		s.Padding(0, configurationHoverInset, 0, configurationHoverInset),
		s.Height(40),
		s.Gap(8),
		s.Align(s.Center),
		s.Radius(5),
		s.Hover(s.Background(s.Palette.Text.Alpha(.035))),
		s.FocusWithin(s.Background(s.Palette.Text.Alpha(.035))),
		s.Enter(s.Opacity(0)),
		s.Exit(s.Opacity(0)),
		rowMoveAnim,
	)
	viewport.Children(func() {
		list := n.Column().Key("model-list").Style(s.Width(s.Fill)).Label("模型列表")
		list.OnDragOver(func(d deviceModelDrag, over bool) {
			if !over {
				preview.Set(nil)
			}
		})
		list.OnDrop(func(dropped deviceModelDrag, at n.Point) {
			if stale || dropped.device != device || dropped.harness != info.ID {
				preview.Set(nil)
				return
			}
			cur := orderedModels()
			pref := v.Model.ModelPreference(device, info.ID)
			ordering := pref
			y := at.Y - list.Bounds().Y
			pref.Order = modelOrderAt(cur, dropped.id, int(y/40))
			for _, id := range ordering.Order {
				if !slices.Contains(pref.Order, id) {
					pref.Order = append(pref.Order, id)
				}
			}
			v.Model.SetModelPreferences(device, info.ID, pref)
			preview.Set(nil)
			modelRev.Set(modelRev.Peek() + 1)
			v.bump(v.signals().devicesRev, v.signals().composerRev)
		})
		list.Children(func() {
			n.DynamicOn(func() struct {
				rev     uint64
				preview string
			} {
				order := preview.Get()
				sig := ""
				for _, id := range order {
					sig += id + "\x00"
				}
				return struct {
					rev     uint64
					preview string
				}{rev: modelRev.Get(), preview: sig}
			}, func(struct {
				rev     uint64
				preview string
			}) {
				pref := v.Model.ModelPreference(device, info.ID)
				ordering := pref
				models := orderedModels()
				_ = c
				for index, model := range models {
					index, model := index, model
					row := n.Row().Key(model.ID).Group().Style(rowStyle).Label("模型：" + modelName(model))
					row.OnDragOver(func(d deviceModelDrag, over bool) {
						if !stale && over && d.device == device && d.harness == info.ID {
							preview.Set(modelOrderAt(models, d.id, index))
						}
					})
					row.Children(func() {
						starred := slices.Contains(pref.Favorites, model.ID)
						icon := modelStar
						starColor := s.Palette.TextMuted
						if starred {
							icon = modelStarFilled
							starColor = s.Palette.Text
						}
						starAttrs := []s.Attr{s.TextColor(starColor)}
						if len(setupDevice) == 0 {
							starAttrs = append(starAttrs, s.MarginStart(-6))
						}
						star := iconButton(icon, "收藏 "+modelName(model)).Disabled(stale).Style(starAttrs...)
						star.OnClick(func() {
							curPref := v.Model.ModelPreference(device, info.ID)
							curPref.Favorites = toggleModelValue(curPref.Favorites, model.ID)
							v.Model.SetModelPreferences(device, info.ID, curPref)
							modelRev.Set(modelRev.Peek() + 1)
							v.bump(v.signals().devicesRev, v.signals().composerRev)
						})
						nameColor := s.Palette.Text
						if stale || slices.Contains(pref.Hidden, model.ID) {
							nameColor = s.Palette.TextMuted
						}
						name := n.Text(modelName(model)).Style(s.FontSize(12), s.FixedLineHeight(20), s.SingleLine(true), s.Grow(1), s.TextColor(nameColor))
						if tip := modelCapabilityTip(model); tip != "" {
							name.Tooltip(tip)
						} else {
							name.TooltipTruncated()
						}
						if ctxLabel := domain.FormatContextWindow(model.ContextWindow); ctxLabel != "" {
							_, manual := info.ContextWindowOverrides[model.ID]
							tip := "上下文窗口 " + strconv.FormatInt(model.ContextWindow, 10) + " tokens（自动探测）"
							fg := s.Palette.TextMuted
							if manual {
								tip = "上下文窗口 " + strconv.FormatInt(model.ContextWindow, 10) + " tokens（手工配置）"
								fg = s.Palette.Text
							}
							n.Text(ctxLabel).Key("ctx-badge").Style(s.FontSize(11), s.FixedLineHeight(18), s.Padding(0, 6, 0, 6), s.Radius(4), s.Background(s.Palette.Text.Alpha(.06)), s.TextColor(fg), s.NoShrink(true)).Tooltip(tip)
						}
						dragging := n.NewSignal(false)
						moveModel := func(delta int) {
							target := index + delta
							if target < 0 || target >= len(models) {
								return
							}
							curPref := v.Model.ModelPreference(device, info.ID)
							curPref.Order = modelOrderAt(models, model.ID, target)
							for _, id := range ordering.Order {
								if !slices.Contains(curPref.Order, id) {
									curPref.Order = append(curPref.Order, id)
								}
							}
							v.Model.SetModelPreferences(device, info.ID, curPref)
							modelRev.Set(modelRev.Peek() + 1)
							v.bump(v.signals().devicesRev, v.signals().composerRev)
						}
						grip := iconButton(modelGrip, "调整 "+modelName(model)+" 顺序").
							Disabled(stale).
							Style(
								s.Cursor(s.CursorGrab),
								s.Opacity(0),
								s.GroupHover(s.Opacity(1)),
								s.GroupFocusWithin(s.Opacity(1)),
								s.When(dragging.Get, s.Opacity(1)),
							).
							Drag(deviceModelDrag{device, info.ID, model.ID}).
							OnDragging(dragging.Set).
							Tooltip("拖动排序，或使用上下方向键").
							OnShortcut(0, n.KeyUp, func() { moveModel(-1) }).
							OnShortcut(0, n.KeyDown, func() { moveModel(1) })
						_ = grip
						shownSig := n.NewSignal(!slices.Contains(pref.Hidden, model.ID))
						configurationSwitch(shownSig).Disabled(stale).Label("在模型菜单显示 " + modelName(model)).Tooltip("在模型菜单显示").OnChange(func() {
							curPref := v.Model.ModelPreference(device, info.ID)
							curPref.Hidden = toggleModelValue(curPref.Hidden, model.ID)
							v.Model.SetModelPreferences(device, info.ID, curPref)
							modelRev.Set(modelRev.Peek() + 1)
							v.bump(v.signals().devicesRev, v.signals().composerRev)
						})
					})
				}
			})
		})
	})
}

func (v *View) recheckAgent(key, id string) {
	v.checkAgent(key, id, nil)
}

func (v *View) checkAgent(key, id string, editor *deviceAgentEditor) {
	epoch := v.deviceState(key).ConnectionEpoch
	v.do(app.Job{ConnectionID: key, Method: "runtime.check", Input: protocol.RuntimeConfiguration{HarnessID: id, RefreshModels: editor != nil}, Apply: func(m *app.Model, b json.RawMessage, err error) {
		defer func() {
			v.bump(v.signals().devicesRev, v.signals().composerRev)
			v.Sync()
		}()
		current := m.DeviceStates[key]
		if current == nil || current.ConnectionEpoch != epoch {
			return
		}
		if err != nil {
			if editor != nil && editor.openID == id {
				editor.error = err.Error()
			} else {
				current.Error = err.Error()
			}
			return
		}
		var ready domain.Readiness
		if json.Unmarshal(b, &ready) == nil {
			if editor != nil && editor.openID == id {
				editor.error = ""
				for _, h := range ready.Harnesses {
					if h.ID == id && h.ModelRefresh != nil {
						editor.error = h.ModelRefresh.Message
					}
				}
			}
			ready.Sessions = current.Readiness.Sessions
			current.Readiness = ready
			m.RefreshDevices()
		}
	}})
}
