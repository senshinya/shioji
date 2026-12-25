package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/portforward"
)

var openForwardURL = mygo.Shell.OpenExternal

type portForwardDraft struct {
	id                                     string
	connection, host, remote, local, error string
	open, busy                             bool
	cancel                                 context.CancelFunc
	attempt                                uint64
}

func (v *View) beginPortForward() {
	if v.parent != nil {
		v.parent.beginPortForward()
		return
	}
	key := v.Model.ConnectionID()
	if key == "local" || key == "" {
		if len(v.Model.Connections) > 0 {
			key = v.Model.Connections[0].ID
		} else {
			key = ""
		}
	}
	v.portForward = &portForwardDraft{id: domain.NewID(), connection: key, host: "localhost", remote: "3000", local: "3000", open: true}
	v.bump(v.signals().overlayRev)
}
func (v *View) cancelPortForward(d *portForwardDraft) {
	if d.cancel != nil {
		d.cancel()
		if v.Controller != nil {
			v.Controller.Do(app.Job{Method: "$forward.close", Input: app.ForwardInput{ID: d.id}})
		}
	}
	if v.portForward == d {
		v.portForward = nil
		v.bump(v.signals().overlayRev)
	}
}
func (v *View) submitPortForward(d *portForwardDraft) {
	if d.busy || v.Controller == nil {
		return
	}
	remote, err := strconv.Atoi(strings.TrimSpace(d.remote))
	if err != nil {
		d.error = "目标端口应在 1–65535 之间"
		v.bump(v.signals().overlayRev)
		return
	}
	local, err := strconv.Atoi(strings.TrimSpace(d.local))
	if err != nil || local < 1 || local > 65535 {
		d.error = "本机端口应在 1–65535 之间"
		v.bump(v.signals().overlayRev)
		return
	}
	target, err := (portforward.Target{Host: strings.TrimSpace(d.host), Port: remote}).Normalize()
	if err != nil {
		d.error = err.Error()
		v.bump(v.signals().overlayRev)
		return
	}
	var device, name string
	for _, c := range v.Model.Connections {
		if c.ID == d.connection {
			device, name = c.DeviceID, c.Name
		}
	}
	if device == "" {
		d.error = "请选择已添加的远程设备"
		v.bump(v.signals().overlayRev)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	d.busy = true
	d.attempt++
	attempt := d.attempt
	d.error = ""
	v.bump(v.signals().overlayRev)
	req := portforward.Request{ID: d.id, DeviceID: device, ConnectionID: d.connection, Name: name, Target: target, LocalPort: local}
	if !v.Controller.Do(app.Job{Context: ctx, ConnectionID: d.connection, Method: "$forward.create", Input: app.ForwardInput{Request: req}, Apply: func(m *app.Model, body json.RawMessage, err error) {
		if v.portForward != d || !d.busy || attempt != d.attempt {
			return
		}
		d.busy = false
		d.cancel = nil
		cancel()
		if err != nil {
			d.error = err.Error()
			v.bump(v.signals().overlayRev)
			return
		}
		v.portForward = nil
		var item portforward.Mapping
		json.Unmarshal(body, &item)
		v.revealForward(item.ID)
		v.bump(v.signals().overlayRev)
	}}) {
		cancel()
		d.busy = false
		d.error = "操作繁忙，请重试"
		v.bump(v.signals().overlayRev)
	}
}
func (v *View) revealForward(id string) {
	root := v
	if root.parent != nil {
		root = root.parent
	}
	if root.quickUI().selected != "ports" {
		root.selectQuick("ports")
	}
	for i, item := range root.Model.PortForwards {
		if item.ID == id {
			if root.quickUI().ports != nil {
				root.quickUI().ports.ScrollTo(i, 0)
			}
			break
		}
	}
}
func (v *View) portForwardDialog(t *n.Theme) {
	sig := v.signals()
	openSig := n.NewSignal(v.portForward != nil && v.portForward.open)
	var activeDraft *portForwardDraft
	if v.portForward != nil && v.portForward.open {
		activeDraft = v.portForward
	}
	n.Watch(sig.overlayRev.Get, func(_, _ uint64) {
		if v.portForward != nil && v.portForward.open {
			activeDraft = v.portForward
			openSig.Set(true)
		} else {
			openSig.Set(false)
		}
	})
	n.Watch(openSig.Get, func(on, was bool) {
		if was && !on {
			if d := v.portForward; d != nil {
				d.open = false
				v.cancelPortForward(d)
			}
		}
	})

	compactDialog(t, openSig, 380, func(panel n.Element) {
		d := activeDraft
		if v.portForward != nil {
			d = v.portForward
		}
		if d == nil {
			return
		}
		hostSig := v.stringSignal("pf-host:"+d.id, &d.host)
		remoteSig := v.stringSignal("pf-remote:"+d.id, &d.remote)
		localSig := v.stringSignal("pf-local:"+d.id, &d.local)
		lastRemote := d.remote

		panel.Key("port-forward-dialog").Children(func() {
			compactDialogContent("创建端口转发", func() {
				n.Column().Style(s.Width(s.Fill)).Children(func() {
					configurationFormRow("设备", configurationSettingsForm, func() {
						nameOf := func() string {
							_ = sig.overlayRev.Get()
							_ = sig.devicesRev.Get()
							for _, conn := range v.Model.Connections {
								if conn.ID == d.connection {
									return conn.Name
								}
							}
							return "选择设备"
						}
						disabledOf := func() bool {
							_ = sig.overlayRev.Get()
							_ = sig.devicesRev.Get()
							return d.busy || len(v.Model.Connections) == 0
						}
						trigger := configurationChoiceFieldDyn("转发设备", nameOf, disabledOf).Style(s.Width(210))
						v.choiceMenuDyn(t, "port-forward-device", trigger, func() []menuChoice {
							var choices []menuChoice
							for _, conn := range v.Model.Connections {
								id := conn.ID
								choices = append(choices, menuChoice{
									id:      id,
									name:    conn.Name,
									checked: id == d.connection,
									choose: func() {
										d.connection = id
										v.bump(sig.overlayRev)
									},
								})
							}
							return choices
						})
					})

					for _, row := range []struct {
						label     string
						sig       *n.Signal[string]
						autoFocus bool
						isRemote  bool
					}{
						{"目标地址", hostSig, true, false},
						{"目标端口", remoteSig, false, true},
						{"本机端口", localSig, false, false},
					} {
						row := row
						configurationFormRow(row.label, configurationSettingsForm, func() {
							input := configurationTextField(row.sig).Label("转发" + row.label).Disabled(func() bool {
								_ = sig.overlayRev.Get()
								return d.busy
							})
							if row.autoFocus {
								input.AutoFocus()
							}
							if row.isRemote {
								input.OnChange(func() {
									next := remoteSig.Peek()
									if d.local == lastRemote || d.local == "" {
										d.local = next
										localSig.Set(next)
									}
									lastRemote = next
								})
							}
							input.Style(s.Width(210))
						})
					}

					n.Show(func() bool {
						_ = sig.overlayRev.Get()
						return d.error != ""
					}, func() {
						n.Text(func() string {
							_ = sig.overlayRev.Get()
							return d.error
						}).Style(s.Width(s.Fill), s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), s.Margin(8, 0, 0, 0))
					})
				})
			}, func() {
				n.Spacer().Style(s.Grow(1))
				configurationAction("取消").OnClick(func() {
					v.cancelPortForward(d)
				})
				controlFeedback(n.Button(func() string {
					_ = sig.overlayRev.Get()
					if d.busy {
						return "正在创建"
					}
					return "创建"
				}).Style(s.Radius(6)), 6, true).Style(
					s.Height(configurationControlHeight),
					s.MinWidth(78),
					s.Padding(0, 12),
					s.FontSize(configurationValueSize),
					s.FontWeight(500),
					s.Justify(s.Center),
					s.Background(s.Palette.Text),
					s.BorderWidth(0),
					s.BorderColor(s.Transparent),
					s.TextColor(s.Palette.Background),
				).Label("创建").Disabled(func() bool {
					_ = sig.overlayRev.Get()
					_ = sig.devicesRev.Get()
					return d.busy || v.Controller == nil || len(v.Model.Connections) == 0
				}).OnClick(func() {
					v.submitPortForward(d)
				})
			})
		})
	})
}
func (v *View) forwardAction(method string, item portforward.Mapping, open func(string) error) {
	if v.Controller == nil {
		return
	}
	if !v.Controller.Do(app.Job{Method: "$forward." + method, Input: app.ForwardInput{ID: item.ID, OpenURL: open}, Apply: func(m *app.Model, _ json.RawMessage, err error) {
		if err != nil {
			m.Error = err.Error()
		}
	}}) {
		v.persistenceModel().Error = "操作繁忙，请重试"
		v.bump(v.signals().bannerRev)
	}
}
func (v *View) quickPorts(t *n.Theme) {
	c := n.Current()
	sig := v.signals()
	itemsFn := func() []portforward.Mapping {
		_ = sig.sidebarRev.Get()
		_ = sig.devicesRev.Get()
		return v.persistenceModel().PortForwards
	}
	n.Show(func() bool { return len(itemsFn()) == 0 }, func() {
		n.Text("暂无端口转发").Style(s.FontSize(11), s.FixedLineHeight(16), s.TextColor(s.Palette.TextMuted), s.Padding(6, 12), s.Height(32))
	})
	n.Show(func() bool { return len(itemsFn()) > 0 }, func() {
		v.quickUI().ports = n.List(itemsFn, func(item portforward.Mapping) string { return item.ID }, func(item portforward.Mapping, _ n.ListRow) {
			title := fmt.Sprintf("%d → %s", item.LocalPort, item.Target.Address())
			if item.LocalPort == 0 {
				title = "— → " + item.Target.Address()
			}
			detail := item.Name
			switch item.State {
			case "connecting":
				detail += " · 连接中"
			case "unavailable":
				detail += " · 无法连接"
			case "closing":
				detail += " · 正在关闭"
			}
			n.Row().Style(s.Height(44), s.Width(s.Fill), s.Padding(4, 8, 4, 12), s.Gap(4), s.Align(s.Start)).Children(func() {
				var destination n.Element
				if item.State == "available" {
					destination = control(4).Key("forward-destination").Label("打开转发：" + item.LocalAddress()).OnClick(func() {
						v.forwardAction("open", item, openForwardURL)
					})
				} else {
					destination = n.Row().Key("forward-destination").Label("端口转发：" + item.LocalAddress())
				}
				destination.Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Height(36)).Tooltip(title + "\n" + item.Name + "\n" + item.Error).Children(func() {
					n.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Shrink(1)).Children(func() {
						n.Text(title).Style(s.FontSize(12), s.FixedLineHeight(18), s.SingleLine(true), s.Ellipsis("…"), s.Width(s.Fill))
						n.Text(detail).Style(s.FontSize(11), s.FixedLineHeight(16), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.Width(s.Fill))
					})
				})
				destination.ContextMenu(func(menu *n.Menu) {
					v.quickUI().menuOpen = true
					v.quickUI().menuEvent = true
					menu.Item("打开").Disabled(item.State != "available").OnClick(func() {
						v.forwardAction("open", item, openForwardURL)
					})
					menu.Item("以 Artideck 标注预览").Disabled(item.State != "available").OnClick(func() {
						v.openArtideckPreviewForPort(item)
					})
					menu.Item("复制本机地址").OnClick(func() {
						c.WriteClipboard(item.LocalAddress())
					})
					menu.Item("复制目标地址").OnClick(func() {
						c.WriteClipboard(item.Target.Address())
					})
					if item.State == "unavailable" {
						menu.Item("重试").OnClick(func() {
							v.forwardAction("retry", item, nil)
						})
					}
					menu.Separator()
					menu.Item("关闭").OnClick(func() {
						v.forwardAction("close", item, nil)
					})
				})
				if item.State == "unavailable" {
					label := "重试转发：" + item.Name + " · " + strconv.Itoa(item.LocalPort)
					configurationAction("重试").Label(label).Tooltip(item.Error).
						Style(s.NoShrink(true), s.AlignSelf(s.Center)).Disabled(v.Controller == nil).OnClick(func() {
						v.forwardAction("retry", item, nil)
					})
				}
				iconButton(closeIcon, "关闭转发："+item.Name+" · "+strconv.Itoa(item.LocalPort)).Style(s.NoShrink(true), s.AlignSelf(s.Center)).Disabled(item.State == "closing").OnClick(func() {
					v.forwardAction("close", item, nil)
				})
			})
		}).RowHeight(44).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Label("端口转发列表")
	})
}
