package ui

import (
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"slices"
	"strings"
)

func (v *View) workspacePlugins(w domain.Workspace) {
	if w.ID != "" {
		v.pluginGrants(v.Model.WorkspaceConnection(w.ID), w.ID, false, false)
	}
}
func (v *View) pluginGrants(key, id string, tools, disabled bool) {
	if v.deviceState(key).WorkerMinor < protocol.PluginMinor {
		return
	}
	st := v.ensurePlugins(key)
	n.DynamicOn(st.rev.Get, func(uint64) {
		first := true
		for _, p := range st.list {
			if p.Provider || tools && len(p.Tools) == 0 {
				continue
			}
			if first {
				deviceDivider()
				label := "插件"
				if tools {
					label = "插件工具"
				}
				deviceHeading(label, nil)
				first = false
			} else {
				pluginHairline()
			}
			var ws domain.Workspace
			for _, w := range v.deviceState(key).Snapshot.Workspaces {
				if w.ID == id {
					ws = w
					break
				}
			}
			granted := app.PluginWorkspaceGranted(p.Config, ws)
			if tools {
				granted = slices.Contains(p.Config.Profiles, id)
			}
			hint := app.PluginStatus(p)
			if tools {
				hint += " · " + app.PluginCapabilities(p)
			}
			pluginToggle(p.Name, hint, granted, disabled || st.busy || p.Pending != "" || !v.deviceState(key).Connected, func(on bool) {
				copy := app.PluginDraft(p)
				if tools {
					app.SetPluginScope(&copy.Config.Profiles, id, on)
				} else {
					app.SetPluginWorkspace(&copy.Config, ws, on)
				}
				v.pluginCall(key, app.PluginChange(copy, "save"), nil)
			})
		}
		if first && !tools && st.loaded {
			deviceInfo("暂无可授权的插件", "")
		}
		if (!first || !tools) && st.err != "" {
			configurationFieldError(st.err)
		}
	})
}
func (p *deviceProfileEditor) profileAPI() *domain.APIConfiguration {
	api := &domain.APIConfiguration{Endpoint: strings.TrimSpace(p.auth.apiEndpoint), Credential: p.auth.apiCredential, Model: strings.TrimSpace(p.auth.apiModel), InstallRuntime: p.installRequested}
	if p.auth.pluginID != "" {
		api.PluginID = p.auth.pluginID
		api.Endpoint = ""
		api.Credential = ""
	}
	return api
}
func (v *View) pluginProfileSource(t *n.Theme, p *deviceProfileEditor, disabled bool, bump func()) {
	if v.deviceState(p.key).WorkerMinor < protocol.PluginMinor {
		return
	}
	st := v.ensurePlugins(p.key)
	n.DynamicOn(st.rev.Get, func(uint64) {
		options := []domain.PluginAction{{Name: "手动输入"}}
		selected := "手动输入"
		if p.auth.pluginID != "" {
			selected = p.auth.pluginID + "（不可用）"
		}
		for _, item := range st.list {
			if !item.Provider || !item.Config.Enabled {
				continue
			}
			options = append(options, domain.PluginAction{ID: item.ID, Name: item.Name})
			if p.auth.pluginID == item.ID {
				selected = item.Name
			}
		}
		if len(options) == 1 && p.auth.pluginID == "" {
			return
		}
		deviceProfileRow("来源", func() {
			open := n.NewSignal(false)
			trigger := configurationChoiceField("模型来源", selected, disabled).OnClick(func() { open.Set(!open.Peek()) })
			popover(trigger, open, func(panel n.Element) {
				compactMenuSurface(panel, t).Style(s.Width(248)).Role(n.RoleMenu).Children(func() {
					for _, a := range options {
						control(compactMenuRowRadius).Style(s.Width(s.Fill), s.MinHeight(compactMenuRowHeight), s.Padding(0, compactMenuRowInset)).Label(a.Name).Role(n.RoleMenuItemRadio).Checked(p.auth.pluginID == a.ID).Children(func() { compactMenuChoiceText(t, a.Name, a.ID) }).OnClick(func() {
							open.Set(false)
							if p.auth.pluginID == a.ID {
								return
							}
							p.auth.pluginID = a.ID
							p.auth.apiModel = ""
							p.models = nil
							p.modelError = ""
							p.loadingModels = false
							p.modelRequest++
							bump()
						})
					}
				})
			})
		})
	})
}

type pluginPresentation struct {
	session, key, epoch, title, message string
	result                              *domain.PluginPanel
}

func (v *View) pluginCommands(menu *n.Menu, session domain.Session) {
	key := v.Model.WorkspaceConnection(session.WorkspaceID)
	ds := v.deviceState(key)
	if ds.WorkerMinor < protocol.PluginMinor || session.Archived {
		return
	}
	st := v.ensurePlugins(key)
	for _, p := range st.list {
		if !p.Allows(session.WorkspaceID) || p.Config.Directories[session.WorkspaceID] != session.Context.CWD {
			continue
		}
		for _, a := range p.Commands {
			menu.Item(p.Name + " · " + a.Name).Disabled(st.busy || !ds.Connected || session.ID != v.Model.SessionID).OnClick(func() {
				x := &pluginPresentation{session: session.ID, key: key, epoch: st.epoch, title: a.Name, message: "正在执行…"}
				v.pluginResult = x
				v.bump(v.signals().overlayRev)
				v.pluginCall(key, domain.PluginRequest{Action: "command", ID: p.ID, SessionID: session.ID, WorkspaceID: session.WorkspaceID, CommandID: a.ID, Revision: p.Revision}, func(r domain.PluginResult, e error) {
					if v.pluginResult != x {
						return
					}
					x.message = ""
					if e != nil {
						x.message = e.Error()
					} else {
						x.result = r.Panel
						if r.Panel != nil && r.Panel.Title != "" {
							x.title = r.Panel.Title
						}
					}
					v.bump(v.signals().overlayRev)
				})
			})
		}
	}
}
func (v *View) insertPluginText(x *pluginPresentation) {
	if x == nil || x.result == nil || v.Model.SessionID != x.session || v.deviceState(x.key).ConnectionEpoch != x.epoch || v.Model.ActiveQueueEdit(x.session).ID != "" {
		return
	}
	key := v.Model.DraftKey()
	b := v.composerDocument(key)
	end := n.Untrack(b.doc.Text).Len()
	text := x.result.Text
	if end > 0 {
		text = "\n" + text
	}
	b.doc.Edit(func(edit *richtext.Edit) { edit.ReplaceString(end, end, text, richtext.Attributes{}) })
	v.publishComposer(key, b)
	v.Sync()
}
func (v *View) pluginPanel(t *n.Theme) {
	open := n.NewSignal(v.pluginResult != nil)
	n.Watch(v.signals().overlayRev.Get, func(_, _ uint64) { open.Set(v.pluginResult != nil) })
	n.Watch(open.Get, func(on, was bool) {
		if was && !on {
			v.pluginResult = nil
		}
	})
	trackPopupOpen(open)
	size := n.Current().Size()
	n.DialogBase(open, func(backdrop, panel n.Element) {
		backdrop.Style(s.Align(s.End), s.Padding(8), s.Background(s.RGBA(0, 0, 0, dialogBackdropOpacity)))
		dialogSurface(panel, t).Style(s.Height(s.Fill), s.Width(func() s.Length { return s.Px(min(400, max(0, size.Get().Width-2*compactDialogWindowInset))) }), s.Padding(18, 20), s.Gap(12), popupMotionStyle()).Label("插件结果").Children(func() {
			n.Dynamic(func() {
				v.signals().overlayRev.Get()
				v.signals().devicesRev.Get()
				x := v.pluginResult
				if x == nil {
					return
				}
				deviceHeading(x.title, func() { configurationAction("关闭").OnClick(func() { open.Set(false) }) })
				if v.deviceState(x.key).ConnectionEpoch != x.epoch {
					configurationFieldError("设备连接已变化，请重新执行")
					return
				}
				if x.message != "" {
					n.Text(x.message).Style(s.FontSize(13))
					return
				}
				if x.result == nil {
					return
				}
				deviceDivider()
				n.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
					n.Column().Style(s.Width(s.Fill)).Children(func() {
						for _, row := range x.result.Rows {
							deviceMeta(row.ID, row.Name)
						}
						n.Text(x.result.Text).Style(s.Width(s.Fill), s.FontSize(13), s.FixedLineHeight(21)).Selectable()
					})
				})
				if x.result.Text != "" {
					configurationAction("插入草稿").Style(s.AlignSelf(s.End)).Disabled(v.Model.SessionID != x.session || v.Model.ActiveQueueEdit(x.session).ID != "" || v.deviceState(x.key).ConnectionEpoch != x.epoch).OnClick(func() { v.insertPluginText(x); open.Set(false) })
				}
			})
		})
	})
}
