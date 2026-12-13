//go:build ios || android

package main

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func (s *mobileHooks) view(a *mobileApp, w *mygo.Window, agent domain.HarnessInfo, agents []domain.HarnessInfo, unsaved bool) {
	binding := s.currentBinding(a, agent)
	mobileContent(contentMaxWidth).Style(style.Grow(1), style.Basis(0), style.MinHeight(0), style.Padding(0, pageInset, 0, pageInset)).Children(func() {
		switch {
		case unsaved:
			mobileMessage("保存 Agent 配置后查看 Hooks")
		case a.model.Connected && a.model.WorkerMinor < mobileHookMinor:
			mobileMessage("更新设备执行服务后可管理 Hooks")
		case binding.slot.device == "":
			message := "此范围没有可检查的 Hooks"
			if !a.model.Connected {
				message = "连接执行设备后查看 Hooks"
			}
			mobileMessage(message)
		default:
			s.bind(a, binding)
			if !s.visited && a.model.Connected {
				s.refresh(a, w, agent)
			}
			mobileSettingsPanel(func() (string, int) {
				_ = s.signal().Get()
				if s.review {
					return "review", 1
				}
				if s.detail != "" {
					return "detail", 1
				}
				return "list", 0
			}, func(page string) {
				switch page {
				case "review":
					ui.Dynamic(func() {
						_ = s.signal().Get()
						_ = a.signals().hooksRev.Get()
						s.showReview(a, w, agent)
					})
				case "detail":
					ui.Dynamic(func() {
						_ = s.signal().Get()
						_ = a.signals().hooksRev.Get()
						s.showDetail(a, w, agent)
					})
				default:
					s.showList(a, w, agent, agents)
				}
			}).Key("hooks-panel")
		}
	})
}

func (s *mobileHooks) feedback(a *mobileApp, w *mygo.Window, agent domain.HarnessInfo) {
	pending := s.receipts.pending
	message := s.message
	recovery, recovering := a.inlineConnectionRecovery()
	switch {
	case recovering:
		message = recovery
	case !a.presentationConnected():
		message = "设备未连接，显示上次结果"
	case s.request == "runtime.hooks.change":
		message = "正在保存…"
	case s.request == "runtime.hooks.operation":
		message = "正在查询操作回执…"
	case s.request == "runtime.hooks.list" && message == "":
		message = "正在读取 Hooks…"
	}
	if message != "" {
		ui.Column().Key("hook-notice").Style(mobilePanelStyle).Children(func() { mobileMessage(message) })
	}
	if pending != nil && s.request == "" {
		ui.Row().Key("hook-recovery").Style(style.Gap(6)).Children(func() {
			action("查询操作回执", func() {
				s.operation(a, w, agent, "runtime.hooks.operation", *pending)
			}).Disabled(!a.model.Connected).Style(style.Padding(0, 4, 0, 4))
			action("核对最新定义", func() { s.load(a, w, agent, true) }).Disabled(!a.model.Connected).Style(style.Padding(0, 4, 0, 4))
		})
	} else if len(s.receipts.unconfirmed) > 0 && s.request == "" {
		action("查询未确认回执", nil).Style(style.AlignSelf(style.Start), style.Padding(0, 4, 0, 4)).
			Disabled(!a.model.Connected).Menu(func(m *ui.Menu) {
			for i, in := range s.receipts.unconfirmed {
				reqIn := in
				title := fmt.Sprintf("未确认的操作 %d", i+1)
				m.Item(title).OnClick(func() {
					s.operation(a, w, agent, "runtime.hooks.operation", reqIn)
				})
			}
		})
	}
}

func (s *mobileHooks) refreshButton(a *mobileApp, w *mygo.Window, agent domain.HarnessInfo) {
	action("刷新", func() { s.refresh(a, w, agent) }).Label("刷新 Hooks").KeepFocus().Style(style.Padding(0, 4, 0, 4)).
		Disabled(!a.model.Connected || s.request != "")
}

func (s *mobileHooks) entries() []domain.HookEntry {
	var entries []domain.HookEntry
	for _, h := range s.catalog.Entries {
		if s.workspace != "" || h.Scope != domain.HookProject {
			entries = append(entries, h)
		}
	}
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.Scope != b.Scope {
			return mobileHookScopeOrder(a.Scope) < mobileHookScopeOrder(b.Scope)
		}
		if a.SourcePath != b.SourcePath {
			return a.SourcePath < b.SourcePath
		}
		return a.Title() < b.Title()
	})
	return entries
}

func (s *mobileHooks) reviewable() []domain.HookEntry {
	if s.binding.archived {
		return nil
	}
	var list []domain.HookEntry
	for _, h := range s.entries() {
		if s.owned(h) && h.CanTrust && h.DefinitionRevision != "" {
			list = append(list, h)
		}
	}
	return list
}

func (s *mobileHooks) showList(a *mobileApp, w *mygo.Window, agent domain.HarnessInfo, agents []domain.HarnessInfo) {
	querySig := s.querySignal()
	ui.Watch(querySig.Get, func(next, _ string) { s.query = next })
	ui.Row().Style(style.Align(style.Center), style.Gap(6), style.Margin(0, 0, 8, 0)).Children(func() {
		ui.TextInputBase(querySig).Placeholder("搜索 Hooks").Key("search").Label("搜索 Hooks").
			Style(style.TextColor(mobilePalette.ink), style.PlaceholderColor(mobilePalette.secondary), style.FontSize(mobileScaledSize(controlTextSize)), style.MinHeight(mobileTapSize()), style.Grow(1), style.MinWidth(0), style.Padding(0, 10, 0, 10), style.Radius(10), style.Background(mobilePalette.inset))
		ui.Dynamic(func() {
			_ = s.signal().Get()
			_ = a.signals().hooksRev.Get()
			if count := len(s.reviewable()); count != 0 && a.model.WorkerMinor >= protocol.HookBatchMinor {
				action(fmt.Sprintf("待审核 %d", count), func() {
					s.review = true
					s.selected = make(map[string]bool)
					s.reviewScroll = ui.NewScrollState()
					s.bump()
				}).Label("审核待审批 Hooks").Style(style.Padding(0, 4, 0, 4))
			}
			s.refreshButton(a, w, agent)
		})
	})
	if len(agents) > 1 {
		iconAction(agent.Name, "Hooks Agent", nil, 0, pickerSymbol, 12, 13, 400, nil).
			Style(style.AlignSelf(style.End), style.Padding(0, 3, 0, 3)).Menu(func(m *ui.Menu) {
			for _, item := range agents {
				menuChoice(m, item.Name, item.ID == agent.ID, func() {
					s.harness = item.ID
					s.bump()
					a.bump(a.signals().hooksRev)
				})
			}
		})
	}
	ui.Dynamic(func() {
		_ = s.signal().Get()
		_ = a.signals().hooksRev.Get()
		s.feedback(a, w, agent)
		if s.session != "" {
			status := "会话加载状态未知"
			if s.loaded && a.model.Connected && s.catalog.RuntimeKnown {
				status = "已核对当前会话"
			}
			label(status, 12, mobilePalette.secondary).Style(style.Padding(6, 0, 6, 0))
		}
	})
	ui.ScrollView().Key("list").Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).TrackScroll(s.listScrollState()).Label("Hooks 列表").Children(func() {
		ui.Dynamic(func() {
			_ = s.signal().Get()
			_ = a.signals().hooksRev.Get()
			query := strings.ToLower(strings.TrimSpace(querySig.Get()))
			count := 0
			var last [2]string
			for _, h := range s.entries() {
				if !strings.Contains(strings.ToLower(h.Title()+" "+h.Event+" "+h.SourcePath+" "+h.Source+" "+mobileHookDefinition(h)+" "+h.Matcher), query) {
					continue
				}
				group := [2]string{string(h.Scope), h.SourcePath}
				if count == 0 || group != last {
					last = group
					ui.Row().Key(group).Style(style.MinHeight(32), style.Align(style.Center), style.Gap(7)).Children(func() {
						name := mobileHookScopeName(h.Scope)
						if s.inherited(h) {
							name += " · 继承"
						}
						oneLine(name, 12, mobilePalette.secondary).Style(style.FontWeight(600), style.NoShrink(true))
						oneLine(h.SourcePath, 11, mobilePalette.secondary).Style(style.Grow(1), style.MinWidth(0), style.TextAlign(style.End))
						if s.inherited(h) {
							action("管理", func() { s.manageDevice(a, w, agent, "") }).Label("管理继承的 Hooks").
								Disabled(!a.model.Connected).Style(style.Padding(0, 2, 0, 2))
						}
					})
				}
				count++
				enabled := "已停用"
				if h.Enabled {
					enabled = "已启用"
				}
				status := mobileHookTrust(h.Trust)
				hookID := h.ID
				rowDivider(mobileButton("查看 Hook："+h.Title(), func() {
					s.detail, s.metadata, s.detailScroll = hookID, false, ui.NewScrollState()
					s.bump()
				}).Key(h.ID).KeepFocus().Style(style.MinHeight(56), style.Padding(8, 0, 8, 0), style.Gap(6), style.Align(style.Center)), mobilePalette.line).
					Value(status + " · " + enabled).Children(func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).PassThrough(true).Children(func() {
						oneLine(h.Title(), bodyTextSize, mobilePalette.ink).PassThrough(true)
						oneLine(mobileHookDefinition(h), 12, mobilePalette.secondary).Style(style.Font("monospace")).PassThrough(true)
					})
					ui.Column().Style(style.Align(style.End), style.Gap(3), style.NoShrink(true)).PassThrough(true).Children(func() {
						oneLine(status, 12, mobilePalette.secondary).PassThrough(true)
						oneLine(enabled, 11, mobilePalette.secondary).PassThrough(true)
					})
					ui.Icon(rightSymbol).Style(style.Width(13), style.Height(13), style.TextColor(mobilePalette.secondary)).PassThrough(true)
				})
			}
			if count == 0 && s.loaded {
				message := "没有 Hook"
				if query != "" {
					message = "没有匹配的 Hook"
				}
				mobileMessage(message)
			}
			for _, warning := range s.catalog.Warnings {
				mobileMessage(warning)
			}
		})
	})
}

func (s *mobileHooks) subpageHeader(a *mobileApp, w *mygo.Window, agent domain.HarnessInfo, title string, back func()) {
	rowDivider(ui.Row().Style(style.MinHeight(mobileTapSize()), style.Gap(4), style.Align(style.Center)), mobilePalette.line).Children(func() {
		iconButton("返回 Hooks 列表", backSymbol, 18, back)
		oneLine(title, 16, mobilePalette.ink).Style(style.FontWeight(550), style.Grow(1), style.MinWidth(0))
		s.refreshButton(a, w, agent)
	})
}

func (s *mobileHooks) showDetail(a *mobileApp, w *mygo.Window, agent domain.HarnessInfo) {
	h := domain.HookEntry{}
	if i := slices.IndexFunc(s.catalog.Entries, func(entry domain.HookEntry) bool { return entry.ID == s.detail }); i >= 0 {
		h = s.catalog.Entries[i]
	}
	title := h.Title()
	if title == "" {
		title = "Hook"
	}
	s.subpageHeader(a, w, agent, title, func() { s.detail = ""; s.bump() })
	s.feedback(a, w, agent)
	ui.ScrollView().Key("detail").Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).TrackScroll(s.detailScrollState()).Label("Hook 定义").Children(func() {
		if h.ID == "" {
			if s.loaded {
				mobileMessage("定义已变化，请返回列表重新审核")
			}
			return
		}
		label(mobileHookTrust(h.Trust), 13, mobilePalette.secondary).Style(style.Padding(9, 0, 9, 0))
		a.codeResult(mobileHookDefinition(h))
		mobileMetadataField("来源", h.SourcePath, "复制 Hook 来源路径")
		mobileMetadataField("匹配", h.Matcher, "")
		if h.StatusMessage != "" {
			mobileMessage(h.StatusMessage)
		}
		iconAction("详细信息", "Hook 详细信息", nil, 0, pickerSymbol, 12, 13, 500,
			func() { s.metadata = !s.metadata; s.bump() }).Expanded(s.metadata).Style(style.AlignSelf(style.Start), style.Padding(0, 0, 0, 0))
		if s.metadata {
			ui.Column().Key("details").Style(mobilePanelStyle).Children(func() {
				mobileMetadataField("设备", a.deviceName(), "")
				mobileMetadataField("执行目录", s.catalog.Directory, "")
				mobileMetadataField("类型", h.Kind, "")
				if h.TimeoutSeconds != 0 {
					mobileMetadataField("超时", fmt.Sprintf("%d 秒", h.TimeoutSeconds), "")
				}
				mode := "同步"
				if h.Async {
					mode = "异步"
				}
				mobileMetadataField("执行方式", mode, "")
				mobileMetadataField("插件", h.Plugin, "")
				mobileMetadataField("指纹", h.Fingerprint, "")
			})
		}
		if h.ReadOnlyReason != "" && !s.inherited(h) {
			mobileMessage(h.ReadOnlyReason)
		}
	})
	revision := s.catalog.Revision
	if h.ID != "" && (s.inherited(h) || s.owned(h) && !s.binding.archived && (h.CanEnable || h.CanTrust)) {
		ui.Row().Key("actions").Style(style.MinHeight(mobileTapSize()), style.Align(style.Center), style.Gap(8), style.NoShrink(true), style.BorderColor(mobilePalette.line), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			if s.inherited(h) {
				ui.Spacer().Style(style.Grow(1))
				action("在设备设置中管理", func() { s.manageDevice(a, w, agent, h.ID) }).
					Label("管理设备 Hooks").Disabled(!a.model.Connected)
				return
			}
			if h.CanEnable {
				enabledSig := ui.NewSignal(h.Enabled)
				label("启用", 13, mobilePalette.secondary)
				mobileSwitch("启停 Hook："+h.Title(), enabledSig, func() {
					s.change(a, w, agent, revision, domain.HookChange{Action: domain.HookSetEnabled, ID: h.ID,
						DefinitionRevision: h.DefinitionRevision, Enabled: enabledSig.Peek()})
				}).Disabled(!s.writable(a))
			}
			ui.Spacer().Style(style.Grow(1))
			if h.CanTrust {
				action("信任此版本", func() {
					s.change(a, w, agent, revision, domain.HookChange{Action: domain.HookTrustDefinition,
						ID: h.ID, DefinitionRevision: h.DefinitionRevision})
				}).Disabled(!s.writable(a))
			}
		})
	}
}

func (s *mobileHooks) manageDevice(a *mobileApp, w *mygo.Window, agent domain.HarnessInfo, id string) {
	a.openAgentSettingsAt(w, agent, "Hooks", id, func() { s.refresh(a, w, agent) })
}

func (s *mobileHooks) showReview(a *mobileApp, w *mygo.Window, agent domain.HarnessInfo) {
	hooks := s.reviewable()
	var all, selected []domain.HookDefinitionRef
	writable := s.writable(a) && a.model.WorkerMinor >= protocol.HookBatchMinor
	revision := s.catalog.Revision
	s.subpageHeader(a, w, agent, "待审核", func() { s.review = false; clear(s.selected); s.bump() })
	s.feedback(a, w, agent)
	ui.ScrollView().Key("review").Style(style.Grow(1), style.Basis(0), style.MinHeight(0)).TrackScroll(s.reviewScrollState()).Label("待审核的 Hook 定义").Children(func() {
		for _, h := range hooks {
			hookID := h.ID
			definition := domain.HookDefinitionRef{ID: h.ID, DefinitionRevision: h.DefinitionRevision}
			all = append(all, definition)
			if s.selected[h.ID] {
				selected = append(selected, definition)
			}
			ui.Column().Key(h.ID).Style(style.Gap(3), style.Padding(7, 0, 7, 0)).Children(func() {
				remoteChoiceRow(h.Title(), mobileHookTrust(h.Trust), func() bool {
					_ = s.signal().Get()
					return s.selected[hookID]
				}, func() {
					if s.selected == nil {
						s.selected = make(map[string]bool)
					}
					s.selected[hookID] = !s.selected[hookID]
					s.bump()
				}).Label("选择 Hook：" + h.Title()).Disabled(!writable)
				a.codeResult(mobileHookDefinition(h))
				if h.SourcePath != "" {
					label(h.SourcePath, 12, mobilePalette.secondary).Style(style.Font("monospace"), style.Padding(3, 0, 3, 0)).Selectable()
				}
				if h.Matcher != "" {
					label("匹配 "+h.Matcher, 12, mobilePalette.secondary).Selectable()
				}
			})
		}
		if len(hooks) == 0 && s.loaded {
			mobileMessage("没有待审核的 Hooks")
		}
	})
	ui.Row().Style(style.MinHeight(mobileTapSize()), style.Gap(8), style.Justify(style.End), style.NoShrink(true), style.BorderColor(mobilePalette.line), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		allTitle, selectedTitle := "信任全部", "信任所选"
		if len(all) > 0 {
			allTitle = fmt.Sprintf("信任全部（%d）", len(all))
		}
		if len(selected) > 0 {
			selectedTitle = fmt.Sprintf("信任所选（%d）", len(selected))
		}
		action(allTitle, func() {
			if len(all) <= 1 {
				s.change(a, w, agent, revision, domain.HookChange{Action: domain.HookTrustDefinitions, Definitions: all})
				return
			}
			defs := slices.Clone(all)
			go func() {
				res, err := mygo.Dialog.Message(mygo.MessageOptions{
					Parent:             w,
					Type:               mygo.MessageWarning,
					Message:            fmt.Sprintf("信任全部 %d 个待审核 Hook？", len(defs)),
					Detail:             "受信任的 Hook 将在对应事件触发时自动执行。请确认已检查命令内容。",
					Buttons:            []string{"取消", "信任全部"},
					DestructiveButtons: []int{1},
				})
				if err == nil && res.Button == 1 {
					mygo.RunOnMain(func() {
						if a.pageCurrent(w) {
							s.change(a, w, agent, revision, domain.HookChange{Action: domain.HookTrustDefinitions, Definitions: defs})
						}
					})
				}
			}()
		}).Label("信任全部").Disabled(!writable || len(all) == 0)
		action(selectedTitle, func() {
			s.change(a, w, agent, revision, domain.HookChange{Action: domain.HookTrustDefinitions, Definitions: selected})
		}).Label("信任所选").Disabled(!writable || len(selected) == 0)
	})
}

func mobileHookScopeOrder(scope domain.HookScope) int {
	switch scope {
	case domain.HookProject:
		return 0
	case domain.HookUser:
		return 1
	case domain.HookPlugin:
		return 2
	case domain.HookManaged:
		return 3
	default:
		return 4
	}
}

func mobileHookScopeName(scope domain.HookScope) string {
	return [...]string{"项目级", "用户级", "插件", "受管理", "来源未知"}[mobileHookScopeOrder(scope)]
}

func mobileHookTrust(trust domain.HookTrust) string {
	switch trust {
	case domain.HookTrusted:
		return "已信任"
	case domain.HookModified:
		return "已修改"
	case domain.HookNativeManaged:
		return "Agent 管理"
	case domain.HookPolicy:
		return "策略管理"
	case domain.HookUntrusted:
		return "待审核"
	default:
		return "信任状态未知"
	}
}

func mobileHookDefinition(h domain.HookEntry) string {
	switch {
	case h.Kind == "command" && h.Command != "":
		return h.Command
	case h.Kind == "tool" && h.Service != "" && h.Tool != "":
		return h.Service + " / " + h.Tool
	default:
		return "无法读取完整定义"
	}
}
