package ui

import (
	"encoding/json"
	"errors"
	"strings"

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
	selected                domain.Plugin
	draft                   domain.Plugin
	trust, clean            *n.Signal[bool]
	panel                   *domain.PluginPanel
}

func (st *pluginDevice) bump()            { st.rev.Set(st.rev.Peek() + 1) }
func (st *pluginDevice) show(page string) { st.err = ""; st.page.Set(page) }
func (st *pluginDevice) edit(p domain.Plugin) {
	st.selected = p
	st.panel = nil
	st.show("detail")
	st.bump()
}

func (st *pluginDevice) configure(page string) {
	st.draft = app.PluginDraft(st.selected)
	st.show(page)
}

func (st *pluginDevice) install(path string) {
	st.source.Set(path)
	st.trust.Set(false)
	st.show("install")
}

func (st *pluginDevice) inspect(p domain.Plugin) {
	st.draft = app.PluginDraft(p)
	st.trust.Set(false)
	st.show("inspect")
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
		if page := st.page.Peek(); page == "inspect" || page == "grant" {
			st.show("install")
		}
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

func pluginToggle(title, hint string, on, disabled bool, set func(bool)) {
	sig := n.NewSignal(on)
	n.Watch(sig.Get, func(x, prev bool) {
		if x != prev {
			set(x)
		}
	})
	deviceSettingRow(title, hint, "", func() { configurationSwitch(sig).Label("允许 " + title).Disabled(disabled) })
}

func (v *View) pluginTabAction(key string) {
	st := v.pluginsFor(key)
	deviceTabAction("安装插件").Disabled(func() bool { st.rev.Get(); return st.busy || !v.deviceState(key).Connected }).OnClick(func() {
		st.selected = domain.Plugin{}
		st.install("")
	})
}

func (v *View) pluginFeedback(key string, st *pluginDevice, disabled bool) {
	if !v.deviceState(key).Connected {
		configurationFieldError("设备离线，重连后可修改插件")
	}
	if st.err != "" {
		configurationInlineError("", st.err, "", func() {
			configurationAction("重新载入").Disabled(disabled).OnClick(func() { v.reloadPlugins(key, st) })
		})
	}
}

func (v *View) reloadPlugins(key string, st *pluginDevice) {
	v.pluginCall(key, domain.PluginRequest{Action: "list"}, func(res domain.PluginResult, err error) {
		if err != nil || st.err != "" {
			return
		}
		if st.page.Peek() != "list" {
			for _, p := range res.Plugins {
				if p.ID == st.selected.ID {
					if st.page.Peek() == "history" {
						st.selected = p
						return
					}
					st.edit(p)
					return
				}
			}
			st.show("list")
		}
	})
}

func (v *View) devicePlugins(key string) {
	st := v.ensurePlugins(key)
	n.Row().Style(s.Width(s.Fill), s.Height(36), s.PaddingBottom(8), s.Align(s.Center), s.Gap(8)).Children(func() {
		configurationTextField(st.search).Placeholder("搜索已安装插件").Label("搜索插件").Style(s.Grow(1), s.MaxWidth(300))
		n.Spacer().Style(s.Grow(1))
		iconButton(refreshIcon, "刷新插件").Disabled(func() bool {
			st.rev.Get()
			v.signals().devicesRev.Get()
			return st.busy || !v.deviceState(key).Connected
		}).OnClick(func() { v.reloadPlugins(key, st) })
	})
	n.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1)).Label("插件列表").Children(func() {
		n.Dynamic(func() {
			st.rev.Get()
			v.signals().devicesRev.Get()
			v.pluginFeedback(key, st, st.busy || !v.deviceState(key).Connected)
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
			deviceHeading("已安装", nil)
			q := strings.ToLower(strings.TrimSpace(st.search.Get()))
			found := false
			for _, p := range st.list {
				if !strings.Contains(strings.ToLower(p.Name+" "+p.ID), q) {
					continue
				}
				found = true
				configurationRowControl(6).Style(s.Height(60)).Label("查看插件：" + p.Name).Disabled(st.busy).OnClick(func() { st.edit(p) }).Children(func() {
					pluginIdentity(p, true, true)
				})
			}
			if !found {
				deviceInfo("未找到插件", "")
			}
		})
	})
}
