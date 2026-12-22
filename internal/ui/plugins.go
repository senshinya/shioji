package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type pluginDevice struct {
	epoch, device           string
	operation               string
	list                    []domain.Plugin
	loaded, busy, requested bool
	err                     string
	rev                     *n.Signal[uint64]
	page                    *n.Signal[string]
	source, search          *n.Signal[string]
	preview                 *domain.Plugin
	draft                   domain.Plugin
	trust, clean            *n.Signal[bool]
	panel                   *domain.PluginPanel
}

func (st *pluginDevice) bump()            { st.rev.Set(st.rev.Peek() + 1) }
func (st *pluginDevice) show(page string) { st.err = ""; st.page.Set(page) }
func (st *pluginDevice) edit(p domain.Plugin) {
	st.draft = app.PluginDraft(p)
	st.panel = nil
	st.show("detail")
	st.bump()
}
func (st *pluginDevice) install(path string) {
	st.source.Set(path)
	st.preview = nil
	st.trust.Set(false)
	st.show("install")
	st.bump()
}
func (v *View) pluginsFor(key string) *pluginDevice {
	root := v.splitRoot()
	if root.pluginDevices == nil {
		root.pluginDevices = map[string]*pluginDevice{}
	}
	ds := v.deviceState(key)
	st := root.pluginDevices[key]
	if st == nil || ds.Snapshot.DeviceID != "" && ds.Snapshot.DeviceID != st.device {
		st = &pluginDevice{device: ds.Snapshot.DeviceID, rev: n.NewSignal(uint64(0)), page: n.NewSignal("list"), source: n.NewSignal(""), search: n.NewSignal(""), trust: n.NewSignal(false), clean: n.NewSignal(false)}
		root.pluginDevices[key] = st
	}
	if st.epoch != ds.ConnectionEpoch {
		st.epoch = ds.ConnectionEpoch
		st.requested = false
		st.busy = false
		st.preview = nil
		st.trust.Set(false)
	}
	return st
}
func (v *View) ensurePlugins(key string) *pluginDevice {
	st := v.pluginsFor(key)
	ds := v.deviceState(key)
	if !st.requested && ds.Connected && ds.WorkerMinor >= protocol.PluginMinor && v.Controller != nil {
		st.requested = true
		v.pluginCall(key, domain.PluginRequest{Action: "list", Operation: st.operation}, nil)
	}
	return st
}
func (v *View) pluginCall(key string, q domain.PluginRequest, done func(domain.PluginResult, error)) {
	st := v.pluginsFor(key)
	if st.busy {
		if done != nil {
			done(domain.PluginResult{}, errors.New("插件操作进行中，请稍后重试"))
		}
		return
	}
	epoch := st.epoch
	if q.Action == "list" {
		q.Operation = st.operation
	} else if q.Operation != "" {
		st.operation = q.Operation
	}
	st.busy = true
	st.err = ""
	st.bump()
	if !v.do(app.Job{Method: "plugins.manage", ConnectionID: key, Input: q, Apply: func(_ *app.Model, raw json.RawMessage, err error) {
		if st != v.pluginsFor(key) || st.epoch != epoch {
			return
		}
		st.busy = false
		var result domain.PluginResult
		if err == nil {
			err = json.Unmarshal(raw, &result)
		}
		if err != nil {
			st.err = err.Error()
		} else {
			st.list = result.Plugins
			st.loaded = true
			if q.Operation != "" {
				if result.Receipt == "pending" || result.Receipt == "unknown" {
					st.err = "操作尚未确认，请重新载入以核对"
				} else {
					st.operation = ""
					if result.Receipt == "failed" {
						st.err = "上次插件操作未完成"
					}
				}
			}
		}
		if done != nil {
			done(result, err)
		}
		st.bump()
	}}) {
		st.busy = false
		st.err = "设备忙，请重新载入"
		if done != nil {
			done(domain.PluginResult{}, errors.New(st.err))
		}
		st.bump()
	}
}
func (v *View) pluginTabAction(key string) {
	st := v.pluginsFor(key)
	n.DynamicOn(st.page.Get, func(page string) {
		if page == "list" {
			deviceTabAction("安装插件").Disabled(func() bool { st.rev.Get(); return st.busy || !v.deviceState(key).Connected }).OnClick(func() { st.draft = domain.Plugin{}; st.install("") })
		}
	})
}
func (v *View) devicePlugins(key string) {
	st := v.ensurePlugins(key)
	configurationTabPanel(func() (string, int) {
		page := st.page.Get()
		return page, slices.Index([]string{"list", "detail", "install", "remove"}, page)
	}, configurationPanelFit, func(page string) {
		n.Dynamic(func() {
			st.rev.Get()
			v.signals().devicesRev.Get()
			ds := v.deviceState(key)
			disabled := st.busy || !ds.Connected
			reload := func() {
				v.pluginCall(key, domain.PluginRequest{Action: "list"}, func(res domain.PluginResult, err error) {
					if err != nil {
						return
					}
					for _, p := range res.Plugins {
						if p.ID == st.draft.ID && page == "detail" {
							st.edit(p)
							return
						}
					}
					st.show("list")
				})
			}
			n.Column().Style(s.Width(s.Fill)).Children(func() {
				if page != "list" {
					configurationBackAction("插件", "返回插件列表").Disabled(st.busy).OnClick(func() {
						if (page == "install" || page == "remove") && st.draft.ID != "" {
							st.show("detail")
						} else {
							st.show("list")
						}
					})
				}
				if !ds.Connected {
					configurationFieldError("设备离线，重连后可修改插件")
				}
				if st.err != "" {
					configurationInlineError("", st.err, "", func() { configurationAction("重新载入").Disabled(disabled).OnClick(reload) })
				}
				switch page {
				case "list":
					deviceHeading("已安装", func() { configurationAction("刷新").Disabled(disabled).OnClick(reload) })
					if !st.loaded {
						if st.busy {
							deviceInfo("正在读取插件…", "")
						}
						return
					}
					if len(st.list) == 0 {
						deviceInfo("还没有安装插件", "")
						return
					}
					deviceConfigRow("搜索", func() { configurationTextField(st.search).Placeholder("名称或标识").Label("搜索插件") })
					n.DynamicOn(st.search.Get, func(q string) {
						found := false
						for _, p := range st.list {
							if !strings.Contains(strings.ToLower(p.Name+" "+p.ID), strings.ToLower(strings.TrimSpace(q))) {
								continue
							}
							found = true
							deviceDivider()
							deviceSettingRow(p.Name, p.Version+" · "+app.PluginStatus(p), app.PluginCapabilities(p), func() {
								configurationAction("管理").OnClick(func() {
									if st.draft.ID == p.ID && st.draft.Revision == p.Revision {
										st.show("detail")
									} else {
										st.edit(p)
									}
								})
							})
						}
						if !found {
							deviceInfo("未找到插件", "")
						}
					})
				case "install":
					v.pluginInstall(key, st, disabled)
				case "detail":
					v.pluginDetail(key, ds, st, disabled, reload)
				case "remove":
					p := st.draft
					deviceHeading("移除 "+p.Name, nil)
					deviceSettingRow("同时删除插件数据", "配置和授权会一并移除。已开始的调用可继续完成。", "", func() { configurationSwitch(st.clean).Label("同时删除插件数据").Disabled(disabled) })
					deviceDivider()
					deviceHeading("移除后将无法调用此插件", func() {
						configurationAction("确认移除").Disabled(disabled).OnClick(func() {
							q := app.PluginChange(p, "remove")
							q.Clean = st.clean.Peek()
							q.Config = domain.PluginConfig{}
							v.pluginCall(key, q, func(_ domain.PluginResult, e error) {
								if e == nil {
									st.draft = domain.Plugin{}
									st.show("list")
								}
							})
						})
					})
				}
			})
		})
	})
}
func (v *View) pluginInstall(key string, st *pluginDevice, disabled bool) {
	action, label := "install", "安装插件"
	if st.draft.ID != "" {
		action, label = "update", "更新插件"
	}
	deviceHeading(label, nil)
	deviceConfigRow("插件目录", func() {
		n.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			configurationTextField(st.source).Placeholder("设备上的绝对路径").Style(s.Grow(1), s.MinWidth(0)).Label("插件目录").Disabled(disabled)
			configurationAction("选择…").Disabled(disabled).OnClick(func() {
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
	})
	deviceDivider()
	deviceSettingRow("检查清单", "支持 plugin.json 或兼容的 OpenCode 供应商包。检查时不运行插件。", "", func() {
		configurationAction("检查").Disabled(func() bool { return disabled || strings.TrimSpace(st.source.Get()) == "" }).OnClick(func() {
			st.preview = nil
			st.trust.Set(false)
			v.pluginCall(key, domain.PluginRequest{Action: "inspect", Source: strings.TrimSpace(st.source.Peek())}, func(r domain.PluginResult, err error) {
				if err == nil {
					st.preview = r.Preview
				}
			})
		})
	})
	p := st.preview
	if p == nil {
		return
	}
	n.Show(func() bool { return strings.TrimRight(strings.TrimSpace(st.source.Get()), "/") == p.Source }, func() {
		deviceDivider()
		deviceHeading(p.Name, nil)
		deviceMeta("标识", p.ID)
		deviceMeta("版本", p.Version)
		deviceMeta("入口", p.Entry)
		deviceMeta("SHA-256", p.Digest)
		deviceSettingRow("声明的能力", app.PluginCapabilities(*p), "", func() {})
		if action == "update" && st.draft.ID != p.ID {
			configurationFieldError("插件标识不匹配，请重新选择")
			return
		}
		deviceDivider()
		deviceSettingRow("信任此来源", app.PluginTrust, "", func() { configurationSwitch(st.trust).Label("信任此来源").Disabled(disabled) })
		deviceSettingRow("安装后保持停用", "请核对配置与授权后再启用。", "", func() {
			configurationAction("确认" + label).Disabled(func() bool { return disabled || !st.trust.Get() }).OnClick(func() {
				q := domain.PluginRequest{Action: action, Source: p.Source, ID: p.ID, Digest: p.Digest, Operation: domain.NewID(), Trust: st.trust.Peek(), Revision: st.draft.Revision}
				v.pluginCall(key, q, func(r domain.PluginResult, err error) {
					if err == nil {
						for _, item := range r.Plugins {
							if item.ID == q.ID {
								st.edit(item)
								return
							}
						}
					}
				})
			})
		})
	})
}
func pluginHairline() {
	n.Column().Style(s.Width(s.Fill), s.Height(.5), s.Background(s.Palette.Border))
}
func pluginToggle(title, hint string, on, disabled bool, set func(bool)) {
	sig := n.NewSignal(on)
	n.Watch(sig.Get, func(x, prev bool) {
		if x != prev {
			set(x)
		}
	})
	deviceSettingRow(title, hint, "", func() { configurationSwitch(sig).Label("允许 " + title).Disabled(disabled) })
}
func (v *View) pluginDetail(key string, ds *app.DeviceState, st *pluginDevice, disabled bool, reload func()) {
	p := &st.draft
	deviceHeading(p.Name, func() { configurationAction("重新载入").Disabled(disabled).OnClick(reload) })
	if p.Pending != "" {
		deviceInfo("状态", app.PluginStatus(*p))
		return
	}
	pluginToggle("启用插件", app.PluginCapabilities(*p), p.Config.Enabled, disabled, func(on bool) { p.Config.Enabled = on })
	pluginHairline()
	deviceMeta("版本", p.Version)
	pluginHairline()
	deviceMeta("来源", p.Source)
	group := func(label string) { deviceDivider(); deviceHeading(label, nil) }
	scope := func(label, hint, id string, ids *[]string) {
		pluginToggle(label, hint, slices.Contains(*ids, id), disabled, func(on bool) { app.SetPluginScope(ids, id, on) })
	}
	if !p.Provider {
		group("工作区")
		count := 0
		for _, w := range ds.Snapshot.Workspaces {
			if !w.Archived {
				if count > 0 {
					pluginHairline()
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
				pluginToggle(w.Name, hint, granted, disabled, func(x bool) { app.SetPluginWorkspace(&p.Config, w, x) })
			}
		}
		if count == 0 {
			deviceInfo("暂无工作区", "")
		}
	}
	if len(p.Tools) > 0 {
		group("工具授权")
		count := 0
		for _, h := range ds.Readiness.Harnesses {
			if h.Capabilities.PluginTools && !h.IsCustomProfileProvider() {
				if count > 0 {
					pluginHairline()
				}
				count++
				scope(h.Name, "下次启动运行环境时加载", h.ID, &p.Config.Profiles)
			}
		}
	}
	if len(p.Events) > 0 {
		group("自动化")
		for i, id := range p.Events {
			if i > 0 {
				pluginHairline()
			}
			scope(app.PluginEventName(id), "仅发送事件标识、状态和时间", id, &p.Config.Events)
		}
	}
	if len(p.Settings) > 0 {
		group("设置")
		for i, f := range p.Settings {
			if i > 0 {
				pluginHairline()
			}
			if f.Type == "bool" {
				pluginToggle(f.Name, "", p.Config.Settings[f.ID] == "true", disabled, func(on bool) { p.Config.Settings[f.ID] = strconv.FormatBool(on) })
				continue
			}
			field := n.NewSignal(p.Config.Settings[f.ID])
			n.Watch(field.Get, func(next, _ string) { p.Config.Settings[f.ID] = next })
			deviceConfigRow(f.Name, func() { configurationTextField(field).Label(f.Name).Disabled(disabled) })
		}
	}
	deviceDivider()
	deviceHeading("配置", func() {
		configurationAction("保存").Disabled(disabled).OnClick(func() {
			v.pluginCall(key, app.PluginChange(*p, "save"), func(res domain.PluginResult, e error) {
				if e == nil {
					for _, entry := range res.Plugins {
						if entry.ID == p.ID {
							st.edit(entry)
							st.show("list")
							return
						}
					}
				}
			})
		})
	})
	if p.Provider {
		group("供应商")
		deviceSettingRow("可用模型", "在自定义 Profile 的 Responses API 中选择此来源。", "", func() {
			configurationAction("重新检测").Disabled(disabled).OnClick(func() {
				st.panel = nil
				v.pluginCall(key, domain.PluginRequest{Action: "probe", ID: p.ID, Revision: p.Revision}, func(r domain.PluginResult, _ error) { st.panel = r.Panel })
			})
		})
		if st.panel != nil {
			for _, row := range st.panel.Rows {
				deviceMeta(row.ID, row.Name)
			}
			for _, model := range st.panel.Models {
				deviceMeta(model.Name, model.ID)
			}
		}
	}
	group("管理")
	deviceSettingRow("更新插件", "更新后需重新授权并启用。", "", func() {
		configurationAction("选择目录…").Disabled(disabled).OnClick(func() { st.install(p.Source) })
	})
	pluginHairline()
	deviceSettingRow("移除插件", fmt.Sprintf("%d 个工作区 · %d 个工具授权 · %d 项运行中", len(p.Config.Workspaces), len(p.Config.Profiles), p.Active), "", func() {
		configurationAction("移除…").Disabled(disabled).OnClick(func() { st.clean.Set(false); st.show("remove") })
	})
	group("运行记录")
	if len(p.History) == 0 {
		deviceInfo("暂无记录", "")
	}
	for i, r := range p.History {
		if i > 0 {
			pluginHairline()
		}
		result := "成功"
		if r.Failed {
			result = "失败"
		}
		deviceInfo(time.UnixMilli(r.At).Format("01-02 15:04")+" · "+r.Kind+" "+r.ID, fmt.Sprintf("%s · %d ms", result, r.Millis))
	}
}
