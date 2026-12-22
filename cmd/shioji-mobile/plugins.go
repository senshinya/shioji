//go:build ios || android

package main

import (
	"encoding/json"
	"fmt"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"slices"
	"strconv"
	"strings"
	"time"
)

type mobilePlugins struct {
	epoch, key string
	list       []domain.Plugin
	err        string
	rev        *ui.Signal[uint64]
}

func mobilePluginAPI(api domain.APIConfiguration) domain.APIConfiguration {
	if api.PluginID != "" {
		api.Endpoint = ""
		api.Credential = ""
	}
	return api
}
func (st *mobilePlugins) providers() []domain.PluginAction {
	var out []domain.PluginAction
	for _, p := range st.list {
		if p.Provider && p.Config.Enabled {
			out = append(out, domain.PluginAction{ID: p.ID, Name: p.Name})
		}
	}
	return out
}
func (st *mobilePlugins) current(a *mobileApp) bool {
	return a.model.Connected && st.epoch == a.model.ConnectionEpoch && st.key == a.model.ActiveConnection
}
func (a *mobileApp) loadPlugins() *mobilePlugins {
	if a.model.WorkerMinor < protocol.PluginMinor || a.controller == nil {
		return nil
	}
	st := &mobilePlugins{epoch: a.model.ConnectionEpoch, key: a.model.ActiveConnection, rev: ui.NewSignal(uint64(0))}
	if !a.model.Connected || !a.controller.Do(app.Job{Method: "plugins.manage", Input: domain.PluginRequest{Action: "list"}, ConnectionID: st.key, ConnectionEpoch: st.epoch, Apply: func(_ *app.Model, body json.RawMessage, err error) {
		if a.closed || !st.current(a) {
			return
		}
		var res domain.PluginResult
		if err == nil {
			err = json.Unmarshal(body, &res)
		}
		if err == nil {
			st.list = res.Plugins
		} else {
			st.err = friendlyMobileError(err.Error())
		}
		st.rev.Set(st.rev.Peek() + 1)
	}}) {
		st.err = "连接设备后重试"
	}
	return st
}
func (a *mobileApp) openPlugins(parent *mygo.Window) {
	st := a.loadPlugins()
	if st == nil {
		return
	}
	var w *mygo.Window
	query := ui.NewSignal("")
	w = a.page("插件", func() {
		mobilePageWithFooter(func() {
			mobilePageContext(a.deviceName())
			formField("搜索", "名称或标识", query)
			ui.Dynamic(func() {
				st.rev.Get()
				a.signals().devicesRev.Get()
				if !st.current(a) {
					mobileMessage("请重新连接并打开插件页")
					return
				}
				if st.err != "" {
					mobileMessage(st.err)
					return
				}
				if st.rev.Peek() == 0 {
					mobileMessage("正在载入…")
					return
				}
				if len(st.list) == 0 {
					mobileMessage("还没有安装插件")
					return
				}
				mobileGroupHeading("已安装")
				for _, p := range st.list {
					if strings.Contains(strings.ToLower(p.Name+" "+p.ID), strings.ToLower(strings.TrimSpace(query.Get()))) {
						mobileRow(p.Name, p.Version, app.PluginStatus(p), layersSymbol, func() { a.mobilePluginPage(w, st, p, false) })
					}
				}
			})
		}, func() {
			primaryAction("安装插件", func() {
				if st.current(a) {
					a.mobilePluginPage(w, st, domain.Plugin{}, true)
				}
			})
		})
	})
	a.pushNativePage(parent, w, nativePageOptions{})
}
func (a *mobileApp) mobilePluginPage(parent *mygo.Window, st *mobilePlugins, item domain.Plugin, install bool) {
	var w *mygo.Window
	title := item.Name
	if install {
		title = "安装插件"
	}
	p := app.PluginDraft(item)
	var preview *domain.Plugin
	var probe *domain.PluginPanel
	req := mobileRequest{}
	source := ui.NewSignal(p.Source)
	trust, clean := ui.NewSignal(false), ui.NewSignal(false)
	remove := false
	call := func(q domain.PluginRequest) {
		if !st.current(a) {
			return
		}
		a.pageJob(w, &req, "plugins.manage", q, decodePage(func(r domain.PluginResult) error {
			if !st.current(a) {
				return nil
			}
			st.list = r.Plugins
			st.rev.Set(st.rev.Peek() + 1)
			if q.Action == "probe" {
				probe = r.Panel
				return nil
			}
			if q.Action == "inspect" {
				preview = r.Preview
				trust.Set(false)
				return nil
			}
			w.Pop()
			return nil
		}))
	}
	w = a.page(title, func() {
		mobilePageWithFooter(func() {
			ui.Dynamic(func() {
				req.signal().Get()
				a.signals().devicesRev.Get()
				if !st.current(a) {
					mobileMessage("设备连接已变化，请返回后重试")
					return
				}
				mobilePageContext(a.deviceName())
				req.status()
				if remove {
					mobileGroupHeading("移除 " + p.Name)
					mobileMessage("删除配置和授权，等待当前调用结束后移除插件。")
					mobileToggle("同时删除插件数据", clean, nil).Disabled(req.busy)
					return
				}
				if install {
					formField("插件目录", "设备上的绝对路径", source).Disabled(req.busy)
					mobileRow("选择目录", "", "", filesSymbol, func() {
						if !req.busy {
							a.openDirectory(w, source.Peek(), func(path string) {
								if st.current(a) {
									source.Set(path)
									preview = nil
									req.bump()
								}
							})
						}
					})
					secondaryAction("检查清单", func() {
						preview = nil
						call(domain.PluginRequest{Action: "inspect", Source: strings.TrimSpace(source.Peek())})
					}).Disabled(req.busy)
					if preview != nil {
						mobileGroupHeading(preview.Name)
						mobileMetadataField("版本", preview.Version, "")
						mobileMetadataField("标识", preview.ID, "")
						mobileMetadataField("入口", preview.Entry, "")
						mobileMetadataField("SHA-256", preview.Digest, "")
						mobileMessage(app.PluginCapabilities(*preview))
						mobileMessage(app.PluginTrust)
						mobileToggle("信任此来源", trust, nil).Disabled(req.busy)
						mobileMessage("安装后保持停用，请核对授权后再启用。")
					}
					return
				}
				mobileMetadataField("版本", p.Version, "")
				mobileMetadataField("来源", p.Source, "")
				mobileMessage(app.PluginCapabilities(p))
				if p.Pending != "" {
					mobileMessage(app.PluginStatus(p))
					return
				}
				toggle := func(label string, on bool, set func(bool)) {
					sig := ui.NewSignal(on)
					mobileToggle(label, sig, func() { set(sig.Peek()) }).Disabled(req.busy)
				}
				scope := func(name, id string, ids *[]string) {
					toggle(name, slices.Contains(*ids, id), func(x bool) { app.SetPluginScope(ids, id, x) })
				}
				toggle("启用插件", p.Config.Enabled, func(x bool) { p.Config.Enabled = x })
				if !p.Provider {
					mobileGroupHeading("工作区")
					for _, ws := range a.model.Snapshot.Workspaces {
						if !ws.Archived {
							toggle(ws.Name, app.PluginWorkspaceGranted(p.Config, ws), func(on bool) { app.SetPluginWorkspace(&p.Config, ws, on) })
						}
					}
				}
				if len(p.Tools) > 0 {
					mobileGroupHeading("工具授权")
					for _, info := range a.model.Readiness.Harnesses {
						if info.Capabilities.PluginTools && !info.IsCustomProfileProvider() {
							scope(info.Name, info.ID, &p.Config.Profiles)
						}
					}
				}
				if len(p.Events) > 0 {
					mobileGroupHeading("自动化")
					for _, id := range p.Events {
						scope(app.PluginEventName(id), id, &p.Config.Events)
					}
				}
				if len(p.Settings) > 0 {
					mobileGroupHeading("设置")
					for _, f := range p.Settings {
						if f.Type == "bool" {
							toggle(f.Name, p.Config.Settings[f.ID] == "true", func(x bool) { p.Config.Settings[f.ID] = strconv.FormatBool(x) })
						} else {
							sig := ui.NewSignal(p.Config.Settings[f.ID])
							ui.Watch(sig.Get, func(next, _ string) { p.Config.Settings[f.ID] = next })
							formField(f.Name, "", sig).Disabled(req.busy)
						}
					}
				}
				if p.Provider {
					mobileGroupHeading("供应商")
					secondaryAction("重新检测", func() { probe = nil; call(domain.PluginRequest{Action: "probe", ID: item.ID, Revision: item.Revision}) }).Disabled(req.busy || !item.Config.Enabled)
					if probe != nil {
						for _, r := range probe.Rows {
							mobileMetadataField(r.ID, r.Name, "")
						}
						for _, m := range probe.Models {
							mobileMetadataField(m.Name, m.ID, "")
						}
					}
				}
				mobileGroupHeading("管理")
				mobileRow("更新插件", "", "", layersSymbol, func() {
					if !req.busy {
						install = true
						req.bump()
					}
				})
				mobileRow("移除插件", "", "", filesSymbol, func() {
					if !req.busy {
						remove = true
						req.bump()
					}
				})
				if len(p.History) > 0 {
					mobileGroupHeading("运行记录")
					for _, r := range p.History {
						status := "成功"
						if r.Failed {
							status = "失败"
						}
						mobileMetadataField(time.UnixMilli(r.At).Format("01-02 15:04")+" · "+r.Kind, fmt.Sprintf("%s · %d ms", status, r.Millis), "")
					}
				}
			})
		}, func() {
			ui.Dynamic(func() {
				req.signal().Get()
				a.signals().devicesRev.Get()
				if !st.current(a) || p.Pending != "" {
					return
				}
				if remove {
					primaryAction("确认移除", func() {
						q := app.PluginChange(item, "remove")
						q.Config = domain.PluginConfig{}
						q.Clean = clean.Peek()
						call(q)
					}).Disabled(req.busy)
				} else if install {
					primaryAction("确认安装", func() {
						if preview == nil {
							return
						}
						action := "install"
						if item.ID != "" {
							action = "update"
						}
						call(domain.PluginRequest{Action: action, Operation: domain.NewID(), ID: preview.ID, Revision: item.Revision, Digest: preview.Digest, Source: preview.Source, Trust: trust.Peek()})
					}).Disabled(func() bool {
						return req.busy || preview == nil || !trust.Get() || item.ID != "" && item.ID != preview.ID || strings.TrimRight(strings.TrimSpace(source.Get()), "/") != preview.Source
					})
				} else {
					primaryAction("保存", func() { call(app.PluginChange(p, "save")) }).Disabled(req.busy)
				}
			})
		})
	})
	a.pushNativePage(parent, w, nativePageOptions{})
}
func (a *mobileApp) mobilePluginCommands(parent *mygo.Window, st *mobilePlugins, sid string) {
	if st == nil {
		return
	}
	ui.DynamicOn(st.rev.Get, func(uint64) {
		session := a.sessionByID(sid)
		for _, p := range st.list {
			if !p.Allows(session.WorkspaceID) || p.Config.Directories[session.WorkspaceID] != session.Context.CWD || session.Archived {
				continue
			}
			for _, c := range p.Commands {
				mobileRow(c.Name, p.Name, "", layersSymbol, func() {
					if !st.current(a) {
						return
					}
					req := mobileRequest{}
					var panel *domain.PluginPanel
					var w *mygo.Window
					w = a.page(c.Name, func() {
						mobilePageWithFooter(func() {
							ui.DynamicOn(req.signal().Get, func(uint64) {
								req.status()
								if panel == nil {
									return
								}
								mobileGroupHeading(panel.Title)
								for _, row := range panel.Rows {
									mobileMetadataField(row.ID, row.Name, "")
								}
								mobileMessage(panel.Text)
							})
						}, func() {
							primaryAction("插入草稿", func() {
								if !st.current(a) || a.model.SessionID != sid || panel == nil || a.model.ActiveQueueEdit(sid).ID != "" {
									return
								}
								key := a.model.DraftKey()
								if a.model.Drafts[key] != "" {
									a.model.Drafts[key] += "\n"
								}
								a.model.Drafts[key] += panel.Text
								a.save()
								a.refresh()
								w.Pop()
							}).Disabled(func() bool {
								req.signal().Get()
								return panel == nil || panel.Text == "" || a.model.ActiveQueueEdit(sid).ID != ""
							})
						})
					})
					a.pushNativePage(parent, w, nativePageOptions{})
					a.pageJob(w, &req, "plugins.manage", domain.PluginRequest{Action: "command", ID: p.ID, Revision: p.Revision, CommandID: c.ID, WorkspaceID: session.WorkspaceID, SessionID: sid}, decodePage(func(out domain.PluginResult) error { panel = out.Panel; return nil }))
				})
			}
		}
	})
}
