//go:build ios || android

package main

import (
	"slices"
	"strconv"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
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

func mobileProfileEfforts(agent domain.HarnessInfo, selected *string, drafts map[string]*app.ProfileEffortDraft, disabled bool, save func(protocol.ProfileEffortInput)) {
	if agent.Profile == nil || !agent.Profile.Authorized || !agent.Profile.SupportsEffortOverrides() || len(agent.Models) == 0 {
		return
	}
	selectedSig := ui.NewSignal(*selected)
	ui.Dynamic(func() {
		curSelected := selectedSig.Get()
		i := slices.IndexFunc(agent.Models, func(model domain.Model) bool { return model.ID == curSelected })
		if i < 0 {
			i = max(0, slices.IndexFunc(agent.Models, func(model domain.Model) bool { return model.Default }))
		}
		model := agent.Models[i]
		rowDisabled := disabled || agent.State != domain.RuntimeReady
		draft := drafts[model.ID]
		if draft == nil {
			draft = &app.ProfileEffortDraft{}
			drafts[model.ID] = draft
		}
		draft.Sync(agent, model)
		textSig := ui.NewSignal(draft.Text)
		ui.Watch(textSig.Get, func(next, _ string) { draft.Text = next })
		if len(agent.Models) > 1 {
			profileFormChoice("配置模型", mobileModelName(model), func(menu *ui.Menu) {
				for _, entry := range agent.Models {
					menuChoice(menu, mobileModelName(entry), entry.ID == model.ID, func() {
						*selected = entry.ID
						selectedSig.Set(entry.ID)
					})
				}
			}).Disabled(rowDisabled)
		}
		plainFormRow("推理档位", func() {
			profileFormInput("推理档位", "用逗号分隔", textSig).OnSubmit(func() {
				if !rowDisabled && draft.Changed() {
					save(draft.Input(agent.ID, model.ID, false))
				}
			}).Disabled(rowDisabled)
		}).Key("effort-row:" + model.ID)
		ui.Row().Key("effort-status:"+model.ID).Style(s.Align(s.Center), s.Gap(6)).Children(func() {
			mode := "自动"
			if draft.Manual() {
				mode = "手工配置"
			}
			ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() { oneLine(mode, captionTextSize, mobilePalette.secondary) })
			ui.Show(func() bool {
				_ = textSig.Get()
				return draft.Changed()
			}, func() {
				action("撤销", func() {
					*draft = app.ProfileEffortDraft{}
					draft.Sync(agent, model)
					textSig.Set(draft.Text)
				}).Style(s.Padding(0, 8, 0, 8)).Disabled(rowDisabled)
			})
			if draft.Manual() {
				action("恢复自动", func() { save(draft.Input(agent.ID, model.ID, true)) }).Style(s.Padding(0, 8, 0, 8)).Disabled(rowDisabled)
			}
			action("保存档位", func() { save(draft.Input(agent.ID, model.ID, false)) }).Style(s.Padding(0, 8, 0, 8)).Disabled(func() bool {
				_ = textSig.Get()
				return rowDisabled || draft.Manual() && !draft.Changed()
			})
		})
	})
}

func mobileProfileContextWindow(agent domain.HarnessInfo, selected *string, drafts map[string]*app.ProfileContextWindowDraft, errText *string, disabled bool, save func(protocol.ProfileContextWindowInput)) {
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
	textSig := ui.NewSignal(draft.Text)
	errSig := ui.NewSignal(*errText)
	ui.Watch(textSig.Get, func(next, _ string) { draft.Text = next })
	submit := func() {
		in, err := draft.Input(agent.ID, model.ID, false)
		if err != nil {
			*errText = err.Error()
			errSig.Set(*errText)
			return
		}
		*errText = ""
		errSig.Set("")
		save(in)
	}
	plainFormRow("上下文窗口", func() {
		profileFormInput("上下文窗口", "200000 / 1M", textSig).OnSubmit(func() {
			if !disabled && draft.Changed() {
				submit()
			}
		}).Disabled(disabled)
	}).Key("ctx-row:" + model.ID)
	ui.Row().Key("ctx-presets:"+model.ID).Style(s.Align(s.Center), s.Gap(6), s.Margin(2, 0, 0, 0)).Children(func() {
		for _, preset := range mobileContextWindowPresets {
			presetVal := preset
			labelText := domain.FormatContextWindow(presetVal)
			action(labelText, func() {
				draft.Text = strconv.FormatInt(presetVal, 10)
				textSig.Set(draft.Text)
				*errText = ""
				errSig.Set("")
			}).Key("preset:"+labelText).Style(
				s.Padding(0, 10, 0, 10),
				s.Radius(cardRadius),
				s.Background(func() s.Color {
					parsed, parsedErr := domain.ParseContextWindow(textSig.Get())
					if parsedErr == nil && parsed == presetVal {
						return mobilePalette.inset
					}
					return s.Transparent
				}),
			).Disabled(disabled)
		}
	})
	ui.Row().Key("ctx-status:"+model.ID).Style(s.Align(s.Center), s.Gap(6)).Children(func() {
		mode := "自动"
		if draft.Manual() {
			mode = "手工 · " + domain.FormatContextWindow(model.ContextWindow)
		} else if labelText := domain.FormatContextWindow(model.ContextWindow); labelText != "" {
			mode = "自动 · 网关 " + labelText
		}
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() { oneLine(mode, captionTextSize, mobilePalette.secondary) })
		ui.Show(func() bool {
			_ = textSig.Get()
			return draft.Changed()
		}, func() {
			action("撤销", func() {
				*draft = app.ProfileContextWindowDraft{}
				draft.Sync(agent, model)
				textSig.Set(draft.Text)
				*errText = ""
				errSig.Set("")
			}).Style(s.Padding(0, 8, 0, 8)).Disabled(disabled)
		})
		if draft.Manual() {
			action("恢复自动", func() {
				*errText = ""
				errSig.Set("")
				in, _ := draft.Input(agent.ID, model.ID, true)
				save(in)
			}).Style(s.Padding(0, 8, 0, 8)).Disabled(disabled)
		}
		action("保存窗口", submit).Style(s.Padding(0, 8, 0, 8)).Disabled(func() bool {
			_ = textSig.Get()
			return disabled || !draft.Changed()
		})
	})
	ui.Dynamic(func() {
		if msg := errSig.Get(); msg != "" {
			mobileMessage(msg)
		}
	})
}

func (a *mobileApp) agentModels(w *mygo.Window, deviceID string, agent domain.HarnessInfo, busy bool, refresh func()) {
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

	ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
		ui.Column().Style(s.Grow(1)).Children(func() { mobileSection("可用模型") })
		if agent.ModelRefresh != nil {
			label, tip := app.ModelRefreshStatus(agent.ModelRefresh)
			oneLine(label, captionTextSize, mobilePalette.secondary).Tooltip(tip)
		} else if stale && len(models) > 0 {
			oneLine("上次读取", captionTextSize, mobilePalette.secondary)
		}
		action("刷新模型", refresh).Style(s.Padding(0, 0, 0, 0)).Disabled(busy || !m.Connected || m.WorkerMinor < 16 || a.preview)
	})
	if len(models) == 0 && !busy {
		mobileMessage("尚未读取模型")
	}
	if agent.ModelRefresh != nil {
		_, tip := app.ModelRefreshStatus(agent.ModelRefresh)
		mobileMessage(tip)
	} else if stale && agent.Error != "" {
		mobileMessage(agent.Error)
	}
	for index, model := range models {
		line := rowDivider(ui.Row().Key(model.ID).Style(s.MinHeight(max(contentRowHeight, mobileTapSize())), s.Padding(8, 0, 8, 0), s.Gap(6), s.Align(s.Center), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: mobileToolDisclosureDuration, Ease: ui.EaseOut}, Position: true})), mobilePalette.line)
		line.Children(func() {
			name := mobileModelName(model)
			favorite := slices.Contains(pref.Favorites, model.ID)
			icon, favoriteLabel := modelFavoriteSymbol, "收藏 "+name
			if favorite {
				icon, favoriteLabel = modelFavoritedSymbol, "取消收藏 "+name
			}
			iconButton(favoriteLabel, icon, inlineIconSize, func() {
				next := pref
				next.Favorites = setMobileModelPreference(pref.Favorites, model.ID, !favorite)
				save(next)
			}).Style(s.Margin(0, 0, 0, -14)).AccessSelected(favorite).Disabled(disabled)

			visible := !slices.Contains(pref.Hidden, model.ID)
			visibleSig := ui.NewSignal(visible)
			ink := mobilePalette.ink
			if !visible || stale {
				ink = mobilePalette.secondary
			}
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				label(name, bodyTextSize, ink)
				if sub := mobileModelSubtitle(agent, model); sub != "" {
					oneLine(sub, captionTextSize, mobilePalette.secondary)
				}
			})
			mobileSwitch("在模型菜单显示 "+name, visibleSig, func() {
				next := pref
				next.Hidden = setMobileModelPreference(pref.Hidden, model.ID, !visibleSig.Peek())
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
					mobileOrderGrip("拖动模型排序", target)
					mobileOrderDrop(line, target, func(from mobileModelDrag) {
						if from.device == target.device && from.agent == target.agent {
							move(from.model, target.model)
						}
					})
				}

				iconButton(name+" 模型操作", moreSymbol, inlineIconSize, nil).
					Style(s.Margin(0, -14, 0, 0)).Disabled(disabled).Menu(func(menu *ui.Menu) {
					menu.Item("上移").Disabled(index == 0).OnClick(func() {
						move(model.ID, models[index-1].ID)
					})
					menu.Item("下移").Disabled(index == len(models)-1).OnClick(func() {
						move(model.ID, models[index+1].ID)
					})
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
