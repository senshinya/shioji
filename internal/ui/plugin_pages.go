package ui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

var pluginPackageIcon = svg("M10 1.8 17.3 6v8L10 18.2 2.7 14V6L10 1.8ZM2.7 6 10 10.2 17.3 6M10 10.2v8M6.35 3.9l7.3 4.2")
var pluginEventIcon = svg("M11.7 1.8 3 11h6l-.7 7.2L17 9h-6l.7-7.2Z")

func pluginPageDepth(page string) int {
	switch page {
	case "detail":
		return 1
	case "inspect":
		return 3
	case "grant":
		return 4
	case "configure":
		return 5
	}
	return 2
}

func pluginIdentity(p domain.Plugin, compact, status bool) {
	size, title := float32(46), float32(16)
	if compact {
		size, title = 36, configurationLabelSize
	}
	n.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(14)).Children(func() {
		n.Column().Style(s.Width(size), s.Height(size), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Radius(10), s.Background(colorCodeSurface)).Children(func() {
			n.Icon(pluginPackageIcon).Style(s.Width(size/2), s.Height(size/2))
		})
		n.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			n.Text(p.Name).Style(s.FontSize(title), s.FontWeight(500), s.FixedLineHeight(22), s.SingleLine(true)).TooltipTruncated()
			n.Text(p.ID+"   ·   "+p.Version).Style(s.FontSize(configurationValueSize), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.FixedLineHeight(18)).TooltipTruncated()
		})
		if status {
			label := app.PluginStatus(p)
			color := s.Palette.TextMuted
			if p.Config.Enabled && p.Pending == "" {
				color = s.Palette.Success
			}
			n.Row().Style(s.Align(s.Baseline), s.Gap(8)).Children(func() {
				statusDot(label, n.Font{Family: n.Current().Theme().Font, Size: configurationValueSize, Weight: 400}, color, false)
				n.Text(label).Style(s.FontSize(configurationValueSize), s.FixedLineHeight(configurationTextLine))
			})
		}
		if compact {
			pluginChevron()
		}
	})
}

func pluginChevron() {
	n.Icon(disclosureRight).Style(s.Width(profileChevronSize), s.Height(profileChevronSize), s.TextColor(s.Palette.TextMuted))
}

func pluginButton(label string) n.Element {
	return controlFeedback(n.Button(label).Style(s.Height(configurationControlHeight), s.Radius(configurationFieldRadius), s.Padding(0, 10), s.FontSize(configurationValueSize)), configurationFieldRadius)
}

func pluginHeader(title, device, backLabel, step string, busy bool, back, action func()) {
	size := n.Current().Size()
	n.Column().Style(s.Width(s.Fill), s.PaddingTop(func() float32 {
		if size.Get().Width < 900 {
			return mainWindowTopInset
		}
		return mainPageTopInset
	}), s.PaddingBottom(configurationSectionGap), s.Gap(4)).DragWindow().Children(func() {
		n.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
			iconButton(deviceBackIcon, backLabel).Style(s.MarginStart(func() float32 {
				if size.Get().Width < 900 {
					return 60
				}
				return -6
			})).Disabled(busy).OnClick(back)
			n.Text(title).Style(s.Grow(1), s.FontSize(configurationTitleSize), s.FixedLineHeight(configurationTitleLine), s.FontWeight(500))
			if action != nil {
				action()
			}
			if step != "" {
				n.Text(step).Style(s.FontSize(configurationValueSize), s.TextColor(s.Palette.TextMuted))
			}
		})
		n.Text(device+"   /   插件").Style(s.MarginStart(func() float32 {
			if size.Get().Width < 900 {
				return 92
			}
			return 26
		}), s.FontSize(configurationValueSize), s.FixedLineHeight(configurationTextLine), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).TooltipTruncated()
	})
}

func pluginFooter(note string, buttons func()) {
	n.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.PaddingTop(configurationSubpageHeaderGap)).Children(func() {
		n.Text(note).Style(s.Grow(1), s.MinWidth(0), s.FontSize(configurationValueSize), s.FixedLineHeight(configurationTextLine), s.TextColor(s.Palette.TextMuted))
		buttons()
	})
}

func (v *View) pluginPage(key, device, page string) {
	st := v.ensurePlugins(key)
	n.DynamicOn(func() [2]uint64 { return [2]uint64{st.rev.Get(), v.deviceDetailRevision(key)} }, func(_ [2]uint64) {
		ds := v.deviceState(key)
		disabled := st.busy || !ds.Connected
		p := st.selected
		updating := p.ID != ""
		title := map[string]string{
			"detail": "插件详情", "history": "运行记录", "rights": "工作区与权限",
			"settings": "插件设置", "configure": "插件设置",
			"install": "安装插件", "inspect": "安装插件", "grant": "确认插件权限",
			"pause": "停用插件", "remove": "移除插件",
		}[page]
		back, backLabel := "detail", "返回插件详情"
		step := ""
		var action func()
		switch page {
		case "detail":
			back, backLabel = "list", "返回插件列表"
			action = func() { pluginButton("运行记录").Disabled(st.busy).OnClick(func() { st.show("history") }) }
		case "install", "inspect", "grant":
			if updating {
				if page != "grant" {
					title = "检查更新"
				}
			} else {
				back, backLabel = "list", "返回插件列表"
			}
			if page == "inspect" {
				back, backLabel = "install", "返回选择目录"
				step = "01   /   03"
			}
			if page == "grant" {
				back, backLabel = "inspect", "返回安装插件"
				if updating {
					backLabel = "返回检查更新"
				}
				step = "02   /   03"
			}
		case "configure":
			step = "03   /   03"
		case "history":
			action = func() {
				iconButton(refreshIcon, "刷新运行记录").Disabled(disabled).OnClick(func() { v.reloadPlugins(key, st) })
			}
		}
		goBack := func() { st.show(back) }
		n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.Padding(0, configurationInset, configurationSectionGap)).Children(func() {
			pluginHeader(title, device, backLabel, step, st.busy, goBack, action)
			v.pluginFeedback(key, st, disabled)
			n.ScrollView().Key("plugin:"+page).Label(title+"内容").Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
				n.Column().Style(s.Width(s.Fill), s.Padding(4, 0, configurationHeadingGap)).Children(func() {
					if page == "install" {
						v.pluginSource(key, st, disabled)
						return
					}
					item := p
					if page == "inspect" || page == "grant" {
						item = st.draft
					}
					pluginIdentity(item, false, page == "detail")
					n.Column().Style(s.Width(s.Fill), s.MarginTop(configurationHeadingGap)).Children(func() {
						switch page {
						case "detail":
							v.pluginDetail(key, ds, st, disabled)
						case "history":
							pluginHistory(p)
						case "rights", "grant":
							pluginRights(ds, &st.draft, disabled)
						case "settings", "configure":
							pluginSettings(&st.draft, disabled)
						case "inspect":
							deviceInfo("安装位置", device)
							deviceInfo("来源", item.Source)
							deviceInfo("发布者", "本地目录 · 未验证")
							if updating {
								deviceInfo("版本", p.Version+"   →   "+item.Version)
							}
							deviceInfo("运行方式", "设备上的独立进程 · JavaScript")
							deviceInfo("入口", item.Entry)
							deviceInfo("SHA-256", item.Digest)
							pluginExtensions(item, nil)
						case "pause", "remove":
							deviceInfo("执行设备", device)
							if !p.Provider {
								deviceInfo("工作区", pluginScope(ds, p))
							}
							deviceInfo("活动调用", strconv.Itoa(p.Active))
							deviceInfo("受影响的入口", app.PluginCapabilities(p))
							if page == "remove" {
								pluginGroup("本机数据")
								deviceSettingRow("同时删除插件数据", "保留原目录、会话、草稿和用户文件。", "", func() { configurationSwitch(st.clean).Label("同时删除插件数据").Disabled(disabled) })
							}
						}
					})
				})
			})
			v.pluginPageActions(key, device, page, st, disabled, goBack)
		})
	})
}

func pluginGroup(title string) {
	n.Column().Style(s.Width(s.Fill), s.MarginTop(configurationSectionGap)).Children(func() { deviceHeading(title, nil) })
}

func pluginScope(ds *app.DeviceState, p domain.Plugin) string {
	var names []string
	for _, w := range ds.Snapshot.Workspaces {
		if !w.Archived && app.PluginWorkspaceGranted(p.Config, w) {
			names = append(names, w.Name)
		}
	}
	switch len(names) {
	case 0:
		return "未选择工作区"
	case 1:
		return names[0]
	}
	return fmt.Sprintf("%d 个工作区", len(names))
}

func pluginLink(label, value, target string, open func()) {
	configurationRowControl(6).Style(s.Height(configurationRowHeight)).Label(target).OnClick(open).Children(func() {
		n.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			n.Text(label).Style(s.FontSize(configurationLabelSize), s.NoShrink(true))
			n.Text(value).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.TextAlign(s.End), s.FontSize(configurationLabelSize)).TooltipTruncated()
			pluginChevron()
		})
	})
}

func (v *View) pluginDetail(key string, ds *app.DeviceState, st *pluginDevice, disabled bool) {
	p := st.selected
	if p.Pending != "" {
		deviceSettingRow("状态", app.PluginStatus(p), "", func() { pluginButton("重新载入").Disabled(disabled).OnClick(func() { v.reloadPlugins(key, st) }) })
		return
	}
	if !p.Provider {
		pluginLink("作用范围", pluginScope(ds, p), "工作区与权限", func() { st.configure("rights") })
	}
	if len(p.Settings) > 0 {
		pluginLink("配置", "插件设置", "插件设置", func() { st.configure("settings") })
	}
	deviceSettingRow("版本", "", "", func() {
		n.Text(p.Version).Style(s.FontSize(configurationLabelSize))
		pluginButton("选择更新包").Disabled(disabled).OnClick(func() { st.install(p.Source) })
	})
	pluginExtensions(p, func() { st.configure("rights") })
	if p.Provider {
		deviceSettingRow("可用模型", "在自定义 Profile 的 Responses API 中选择此来源。", "", func() {
			pluginButton("重新检测").Disabled(disabled).OnClick(func() {
				st.panel = nil
				v.pluginCall(key, domain.PluginRequest{Action: "probe", ID: p.ID, Revision: p.Revision}, func(r domain.PluginResult, _ error) { st.panel = r.Panel })
			})
		})
		if st.panel != nil {
			for _, row := range st.panel.Rows {
				deviceInfo(row.ID, row.Name)
			}
			for _, m := range st.panel.Models {
				deviceInfo(m.Name, m.ID)
			}
		}
	}
}

func pluginExtensions(p domain.Plugin, rights func()) {
	title := "扩展点"
	if rights == nil {
		title = "提供的功能"
	}
	pluginGroup(title)
	item := func(icon *n.SVG, name, hint, state string, open func()) {
		var row n.Element
		if open != nil {
			row = control(6).Label("配置：" + name).OnClick(open)
		} else {
			row = n.Row()
		}
		row.Style(s.Width(s.Fill), s.MinHeight(60), s.Align(s.Center), s.Gap(12), s.Padding(6, 0, 6, configurationHoverInset)).Children(func() {
			n.Icon(icon).Style(s.Width(18), s.Height(18))
			n.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				n.Text(name).Style(s.FontSize(configurationLabelSize), s.FontWeight(500), s.FixedLineHeight(configurationTextLine))
				n.Text(hint).Style(s.FontSize(configurationValueSize), s.TextColor(s.Palette.TextMuted), s.FixedLineHeight(18))
			})
			if state != "" {
				n.Text(state).Style(s.FontSize(configurationValueSize))
			}
			if open != nil {
				pluginChevron()
			}
		})
	}
	if p.Provider {
		item(serverDeviceIcon, "模型供应商", "OpenCode · Responses API", "", nil)
	}
	for _, a := range p.Commands {
		item(commandTerminalIcon, a.Name, "会话菜单 · 命令", "", nil)
	}
	for _, a := range p.Tools {
		item(toolServiceIcon, a.Name, "Profile · MCP 工具", "", rights)
	}
	for _, id := range p.Events {
		label := "可选"
		if rights != nil {
			label = "未授权"
			if slices.Contains(p.Config.Events, id) {
				label = "已授权"
			}
		}
		item(pluginEventIcon, app.PluginEventName(id), "自动化 · 事件订阅", label, rights)
	}
}

func pluginHistory(p domain.Plugin) {
	if len(p.History) == 0 {
		deviceInfo("暂无运行记录", "")
		return
	}
	day := ""
	for _, r := range p.History {
		at := time.UnixMilli(r.At)
		if d := at.Format("2006-01-02"); day != d {
			day = d
			deviceHeading(day, nil)
		}
		result := "成功"
		if r.Failed {
			result = "失败"
		}
		deviceInfo(at.Format("15:04")+"   "+r.Kind+" "+r.ID, fmt.Sprintf("%s · %d ms", result, r.Millis))
	}
}

func pluginRights(ds *app.DeviceState, p *domain.Plugin, disabled bool) {
	if p.Provider {
		deviceInfo("模型来源", "自定义 Profile · Responses API")
		return
	}
	deviceHeading("工作区范围", nil)
	count := 0
	for _, w := range ds.Snapshot.Workspaces {
		if w.Archived {
			continue
		}
		count++
		hint := ""
		if len(w.Folders) > 0 {
			hint = w.Folders[0]
		}
		granted := app.PluginWorkspaceGranted(p.Config, w)
		if !granted && slices.Contains(p.Config.Workspaces, w.ID) {
			hint = "主目录已变化，需重新授权 · " + hint
		}
		pluginToggle(w.Name, hint, granted, disabled || len(w.Folders) == 0, func(x bool) { app.SetPluginWorkspace(&p.Config, w, x) })
	}
	if count == 0 {
		deviceInfo("暂无工作区", "")
	}
	if len(p.Tools) > 0 {
		pluginGroup("工具授权")
		found := false
		for _, h := range ds.Readiness.Harnesses {
			if h.Capabilities.PluginTools && !h.IsCustomProfileProvider() {
				found = true
				pluginToggle(h.Name, "下次启动运行环境时加载", slices.Contains(p.Config.Profiles, h.ID), disabled, func(x bool) { app.SetPluginScope(&p.Config.Profiles, h.ID, x) })
			}
		}
		if !found {
			deviceInfo("暂无支持插件工具的 Profile", "")
		}
	}
	if len(p.Events) > 0 {
		pluginGroup("事件订阅")
		for _, id := range p.Events {
			pluginToggle(app.PluginEventName(id), "仅发送事件标识、状态和时间", slices.Contains(p.Config.Events, id), disabled, func(x bool) { app.SetPluginScope(&p.Config.Events, id, x) })
		}
	}
}

func pluginSettings(p *domain.Plugin, disabled bool) {
	if len(p.Settings) == 0 {
		deviceInfo("此插件无需额外设置", "")
		return
	}
	for _, f := range p.Settings {
		if f.Type == "bool" {
			pluginToggle(f.Name, "", p.Config.Settings[f.ID] == "true", disabled, func(on bool) { p.Config.Settings[f.ID] = strconv.FormatBool(on) })
			continue
		}
		field := n.NewSignal(p.Config.Settings[f.ID])
		n.Watch(field.Get, func(next, _ string) { p.Config.Settings[f.ID] = next })
		n.Column().Style(s.Width(s.Fill), s.Gap(6), s.PaddingBottom(configurationSubpageHeaderGap)).Children(func() {
			n.Text(f.Name).Style(s.FontSize(configurationLabelSize), s.FixedLineHeight(configurationTextLine))
			configurationTextField(field).Label(f.Name).Disabled(disabled)
		})
	}
}

func (v *View) pluginSource(key string, st *pluginDevice, disabled bool) {
	deviceHeading("插件目录", nil)
	n.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
		configurationTextField(st.source).Placeholder("设备上的绝对路径").Style(s.Grow(1), s.MinWidth(0)).Label("插件目录").Disabled(disabled)
		pluginButton("选择…").Disabled(disabled).OnClick(func() {
			epoch := st.epoch
			v.chooseWorkspaceDirectory(key, "选择插件目录", st.source.Peek(), false, func() bool {
				return v.pluginsFor(key) == st && st.epoch == epoch && st.page.Peek() == "install" && v.deviceSelected == key && v.deviceTab == "plugins"
			}, func(paths []string) {
				if len(paths) > 0 {
					st.source.Set(paths[0])
				}
			}, func(e error) { st.err = e.Error(); st.bump() })
		})
	})
	n.Text("支持含 plugin.json 的目录或兼容的 OpenCode 供应商包。").Style(s.MarginTop(8), s.FontSize(configurationValueSize), s.TextColor(s.Palette.TextMuted))
}

func (v *View) pluginPageActions(key, device, page string, st *pluginDevice, disabled bool, back func()) {
	p := st.selected
	cancel := func() { configurationAction("取消").Disabled(st.busy).OnClick(back) }
	submit := func(q domain.PluginRequest) {
		v.pluginCall(key, q, func(r domain.PluginResult, err error) {
			if err != nil || st.err != "" {
				return
			}
			for _, item := range r.Plugins {
				if item.ID == q.ID {
					if (q.Action == "install" || q.Action == "update") && item.Pending == "" {
						st.selected = item
						st.panel = nil
						st.configure("configure")
					} else {
						st.edit(item)
					}
					return
				}
			}
			st.show("list")
		})
	}
	switch page {
	case "detail":
		if p.Pending != "" {
			return
		}
		pluginFooter(device+"   ·   本地安装", func() {
			configurationAction("移除").Style(s.TextColor(s.Palette.Danger)).Disabled(disabled).OnClick(func() { st.clean.Set(false); st.show("remove") })
			if p.Config.Enabled {
				pluginButton("停用").Disabled(disabled).OnClick(func() { st.show("pause") })
			} else {
				pluginButton("启用").Disabled(disabled).OnClick(func() { p.Config.Enabled = true; submit(app.PluginChange(p, "save")) })
			}
		})
	case "pause", "remove":
		note, label, action := "停止接收新命令和事件，当前调用可继续完成。", "确认停用", "disable"
		if page == "remove" {
			note, label, action = "移除设备安装副本和授权，当前调用可继续完成。", "确认移除", "remove"
		}
		pluginFooter(note, func() {
			cancel()
			pluginButton(label).Style(s.TextColor(s.Palette.Danger)).Disabled(disabled).OnClick(func() {
				q := app.PluginChange(p, action)
				q.Config = domain.PluginConfig{}
				q.Clean = action == "remove" && st.clean.Peek()
				submit(q)
			})
		})
	case "settings", "rights", "configure":
		label, note := "保存", ""
		if page == "rights" {
			label = "保存权限"
		}
		if page == "configure" {
			note, label = "安装完成，启用前不会接收事件。", "保存并启用"
		}
		pluginFooter(note, func() {
			cancel()
			compactDialogPrimary(label).Disabled(disabled).OnClick(func() {
				q := app.PluginChange(st.draft, "save")
				if page == "configure" {
					q.Config.Enabled = true
				}
				submit(q)
			})
		})
	case "install":
		pluginFooter("检查时只读取包清单，不运行插件代码。", func() {
			cancel()
			compactDialogPrimary("检查").Disabled(func() bool { return disabled || strings.TrimSpace(st.source.Get()) == "" }).OnClick(func() {
				v.pluginCall(key, domain.PluginRequest{Action: "inspect", Source: strings.TrimSpace(st.source.Peek())}, func(r domain.PluginResult, err error) {
					if err != nil || r.Preview == nil {
						return
					}
					if p.ID != "" && p.ID != r.Preview.ID {
						st.err = "插件标识不匹配，请重新选择"
						return
					}
					st.inspect(*r.Preview)
				})
			})
		})
	case "inspect":
		pluginFooter("已读取包清单，尚未运行插件代码。", func() {
			cancel()
			compactDialogPrimary("继续").Disabled(disabled).OnClick(func() { st.trust.Set(false); st.show("grant") })
		})
	case "grant":
		action, label := "install", "信任并安装"
		if p.ID != "" {
			action, label = "update", "信任并更新"
		}
		deviceSettingRow("信任此来源", app.PluginTrust, "", func() { configurationSwitch(st.trust).Label("信任此来源").Disabled(disabled) })
		pluginFooter("安装后保持停用，直至你确认启用。", func() {
			cancel()
			compactDialogPrimary(label).Disabled(func() bool { return disabled || !st.trust.Get() }).OnClick(func() {
				q := app.PluginChange(st.draft, action)
				q.Source, q.Digest, q.Revision, q.Trust = st.draft.Source, st.draft.Digest, p.Revision, st.trust.Peek()
				submit(q)
			})
		})
	}
}
