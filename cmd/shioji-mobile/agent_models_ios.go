package main

import (
	"slices"
	"strconv"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

var mobileContextWindowPresets = []int64{128_000, 200_000, 1_000_000}

const modelFavoritePath = "M12 3l2.8 5.67 6.26.91-4.53 4.41 1.07 6.24L12 17.29l-5.6 2.94 1.07-6.24-4.53-4.41 6.26-.91Z"

var (
	modelFavoriteSymbol  = mobileSymbol(`<path d="` + modelFavoritePath + `"/>`)
	modelFavoritedSymbol = mobileSymbol(`<path fill="currentColor" d="` + modelFavoritePath + `"/>`)
)

func mobileModelName(model domain.Model) string {
	if model.Name != "" {
		return model.Name
	}
	return model.ID
}

func mobileModelSubtitle(agent domain.HarnessInfo, model domain.Model) string {
	ctxLabel := domain.FormatContextWindow(model.ContextWindow)
	if ctxLabel != "" {
		if _, manual := agent.ContextWindowOverrides[model.ID]; manual {
			ctxLabel = "上下文 " + ctxLabel + "（手工）"
		} else {
			ctxLabel = "上下文 " + ctxLabel
		}
	}
	if model.Default && ctxLabel != "" {
		return "默认 · " + ctxLabel
	}
	if model.Default {
		return "默认"
	}
	return ctxLabel
}

func mobileProfileEfforts(c *ui.Context, agent domain.HarnessInfo, selected *string, drafts map[string]*app.ProfileEffortDraft, disabled bool, save func(protocol.ProfileEffortInput)) {
	if agent.Profile == nil || !agent.Profile.Authorized || !agent.Profile.SupportsEffortOverrides() || len(agent.Models) == 0 {
		return
	}
	i := slices.IndexFunc(agent.Models, func(model domain.Model) bool { return model.ID == *selected })
	if i < 0 {
		i = max(0, slices.IndexFunc(agent.Models, func(model domain.Model) bool { return model.Default }))
	}
	model := agent.Models[i]
	disabled = disabled || agent.State != domain.RuntimeReady
	draft := drafts[model.ID]
	if draft == nil {
		draft = &app.ProfileEffortDraft{}
		drafts[model.ID] = draft
	}
	draft.Sync(agent, model)
	if len(agent.Models) > 1 {
		profileFormChoice(c, "配置模型", mobileModelName(model), func(menu *ui.Menu) {
			for _, entry := range agent.Models {
				menuChoice(menu, mobileModelName(entry), entry.ID == model.ID, func() { *selected = entry.ID })
			}
		}).Disabled(disabled)
	}
	var field ui.Element
	plainFormRow(c.Key("effort-row:"+model.ID), "推理档位", func() {
		field = profileFormInput(c.Key(model.ID), "推理档位", "用逗号分隔", &draft.Text).Disabled(disabled)
	})
	if !disabled && field.Submitted() && !field.Composing() && draft.Changed() {
		save(draft.Input(agent.ID, model.ID, false))
	}
	ui.Row(c.Key("effort-status:" + model.ID)).AlignItems(ui.Center).Gap(6).Children(func() {
		mode := "自动"
		if draft.Manual() {
			mode = "手工配置"
		}
		ui.Column(c).Grow(1).MinWidth(0).Children(func() { oneLine(c, mode, captionTextSize, palette(c).secondary) })
		if draft.Changed() {
			action(c, "撤销", func() { *draft = app.ProfileEffortDraft{} }).PaddingX(8).Disabled(disabled)
		}
		if draft.Manual() {
			action(c, "恢复自动", func() { save(draft.Input(agent.ID, model.ID, true)) }).PaddingX(8).Disabled(disabled)
		}
		action(c, "保存档位", func() { save(draft.Input(agent.ID, model.ID, false)) }).PaddingX(8).Disabled(disabled || draft.Manual() && !draft.Changed())
	})
}

func mobileProfileContextWindow(c *ui.Context, agent domain.HarnessInfo, selected *string, drafts map[string]*app.ProfileContextWindowDraft, errText *string, disabled bool, save func(protocol.ProfileContextWindowInput)) {
	if agent.Profile == nil || !agent.Profile.Authorized || !agent.Profile.SupportsContextWindowOverrides() || len(agent.Models) == 0 {
		return
	}
	i := slices.IndexFunc(agent.Models, func(model domain.Model) bool { return model.ID == *selected })
	if i < 0 {
		i = max(0, slices.IndexFunc(agent.Models, func(model domain.Model) bool { return model.Default }))
	}
	model := agent.Models[i]
	disabled = disabled || agent.State != domain.RuntimeReady
	draft := drafts[model.ID]
	if draft == nil {
		draft = &app.ProfileContextWindowDraft{}
		drafts[model.ID] = draft
	}
	draft.Sync(agent, model)
	submit := func() {
		in, err := draft.Input(agent.ID, model.ID, false)
		if err != nil {
			*errText = err.Error()
			return
		}
		*errText = ""
		save(in)
	}
	var field ui.Element
	plainFormRow(c.Key("ctx-row:"+model.ID), "上下文窗口", func() {
		field = profileFormInput(c.Key("ctx:"+model.ID), "上下文窗口", "200000 / 1M", &draft.Text).Disabled(disabled)
	})
	if !disabled && field.Submitted() && !field.Composing() && draft.Changed() {
		submit()
	}
	ui.Row(c.Key("ctx-presets:"+model.ID)).AlignItems(ui.Center).Gap(6).Margin(2, 0, 0).Children(func() {
		parsed, parsedErr := domain.ParseContextWindow(draft.Text)
		for _, preset := range mobileContextWindowPresets {
			label := domain.FormatContextWindow(preset)
			btn := action(c.Key("preset:"+label), label, func() {
				draft.Text = strconv.FormatInt(preset, 10)
				*errText = ""
			}).PaddingX(10).Disabled(disabled)
			if parsedErr == nil && parsed == preset {
				btn.Background(palette(c).inset).Radius(cardRadius)
			}
		}
	})
	ui.Row(c.Key("ctx-status:" + model.ID)).AlignItems(ui.Center).Gap(6).Children(func() {
		mode := "自动"
		if draft.Manual() {
			mode = "手工 · " + domain.FormatContextWindow(model.ContextWindow)
		} else if label := domain.FormatContextWindow(model.ContextWindow); label != "" {
			mode = "自动 · 网关 " + label
		}
		ui.Column(c).Grow(1).MinWidth(0).Children(func() { oneLine(c, mode, captionTextSize, palette(c).secondary) })
		if draft.Changed() {
			action(c, "撤销", func() {
				*draft = app.ProfileContextWindowDraft{}
				*errText = ""
			}).PaddingX(8).Disabled(disabled)
		}
		if draft.Manual() {
			action(c, "恢复自动", func() {
				*errText = ""
				in, _ := draft.Input(agent.ID, model.ID, true)
				save(in)
			}).PaddingX(8).Disabled(disabled)
		}
		action(c, "保存窗口", submit).PaddingX(8).Disabled(disabled || !draft.Changed())
	})
	if *errText != "" {
		mobileMessage(c, *errText)
	}
}

func (a *mobileApp) agentModels(c *ui.Context, w *mygo.Window, deviceID string, agent domain.HarnessInfo, busy bool, refresh func()) {
	m := a.model
	pref := m.ModelPreference(deviceID, agent.ID)
	models := pref.Ordered(agent.Models, false)
	stale := agent.State == domain.RuntimeUnavailable || agent.State == domain.RuntimeRefreshing
	disabled := stale || busy || !m.Connected || deviceID == ""
	save := func(next app.ModelMenuPreferences) {
		if !a.pageCurrent(w) || a.model != m || m.Snapshot.DeviceID != deviceID {
			return
		}
		m.SetModelPreferences(deviceID, agent.ID, next)
		a.save()
		a.refresh()
	}

	ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Column(c).Grow(1).Children(func() { mobileSection(c, "可用模型") })
		if stale && len(models) > 0 {
			oneLine(c, "上次读取", captionTextSize, palette(c).secondary)
		}
		action(c, "刷新模型", refresh).PaddingX(0).Disabled(busy || !m.Connected || m.WorkerMinor < 16 || a.preview)
	})
	if len(models) == 0 && !busy {
		mobileMessage(c, "尚未读取模型")
	}
	if stale && agent.Error != "" {
		mobileMessage(c, agent.Error)
	}
	for index, model := range models {
		row := c.Key(model.ID)
		p := palette(c)
		line := rowDivider(ui.Row(row).MinHeight(max(contentRowHeight, mobileTapSize(c))).PaddingY(8).Gap(6).AlignItems(ui.Center).
			Transition(ui.ElementTransition{Position: true, Duration: mobileToolDisclosureDuration, Ease: ui.EaseOut}), p.line)
		line.Children(func() {
			name := mobileModelName(model)
			favorite := slices.Contains(pref.Favorites, model.ID)
			icon, favoriteLabel := modelFavoriteSymbol, "收藏 "+name
			if favorite {
				icon, favoriteLabel = modelFavoritedSymbol, "取消收藏 "+name
			}
			iconButton(row.Key("favorite"), favoriteLabel, icon, inlineIconSize, func() {
				next := pref
				next.Favorites = setMobileModelPreference(pref.Favorites, model.ID, !favorite)
				save(next)
			}).Margin(0, 0, 0, -14).AccessSelected(favorite).Disabled(disabled)

			visible := !slices.Contains(pref.Hidden, model.ID)
			ink := p.ink
			if !visible || stale {
				ink = p.secondary
			}
			ui.Column(row).Grow(1).MinWidth(0).Gap(2).Children(func() {
				label(row, name, bodyTextSize, ink)
				if sub := mobileModelSubtitle(agent, model); sub != "" {
					oneLine(row, sub, captionTextSize, p.secondary)
				}
			})
			mobileSwitch(row.Key("visible"), "在模型菜单显示 "+name, &visible, func() {
				next := pref
				next.Hidden = setMobileModelPreference(pref.Hidden, model.ID, !visible)
				save(next)
			}).Disabled(disabled)
			if len(models) > 1 {
				move := func(from, to string) {
					var current []string
					for _, entry := range models {
						current = append(current, entry.ID)
					}
					order := moveMobileRow(current, from, to)
					if order == nil {
						return
					}
					for _, id := range pref.Order {
						if !slices.Contains(order, id) {
							order = append(order, id)
						}
					}
					next := pref
					next.Order = order
					save(next)
				}
				if a.splitRoot().wide && !disabled {
					target := mobileModelDrag{device: deviceID, agent: agent.ID, model: model.ID}
					mobileOrderGrip(row.Key("reorder"), "拖动模型排序", target)
					mobileOrderDrop(row, line, target, func(from mobileModelDrag) {
						if from.device == target.device && from.agent == target.agent {
							move(from.model, target.model)
						}
					})
				}

				iconButton(row.Key("order"), name+" 模型操作", moreSymbol, inlineIconSize, nil).
					Margin(0, -14, 0, 0).Disabled(disabled).Menu(func(menu *ui.Menu) {
					if menu.Item("上移").Disabled(index == 0).Chosen() {
						move(model.ID, models[index-1].ID)
					}
					if menu.Item("下移").Disabled(index == len(models)-1).Chosen() {
						move(model.ID, models[index+1].ID)
					}
				})
			}
		})
	}
}

type mobileModelDrag struct{ device, agent, model string }

func setMobileModelPreference(ids []string, id string, enabled bool) []string {
	out := slices.Clone(ids)
	if index := slices.Index(out, id); index >= 0 {
		if !enabled {
			return slices.Delete(out, index, index+1)
		}
	} else if enabled {
		return append(out, id)
	}
	return out
}
