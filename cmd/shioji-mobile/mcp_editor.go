//go:build ios || android

package main

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/domain"
)

type mobileToolEditor struct {
	id, revision, reason  string
	message, timeout      string
	inherited             string
	config                domain.ToolServiceConfiguration
	original              *domain.ToolServiceConfiguration
	args                  []*string
	env, headers          []*mobileToolValue
	readOnly, basic       bool
	advanced, confirmDrop bool
}

type mobileToolValue struct {
	domain.ToolServiceValue
	replace bool
}

func newMobileToolEditor(catalog domain.ToolServiceCatalog, service *domain.ToolService) *mobileToolEditor {
	d := &mobileToolEditor{revision: catalog.Revision, basic: catalog.BasicEditing, config: domain.ToolServiceConfiguration{Transport: "command", Enabled: true}}
	if service != nil {
		d.id, d.readOnly, d.reason = service.ID, !service.Editable, service.ReadOnlyReason
		d.config = *service.Configuration
		for _, arg := range d.config.Arguments {
			d.args = append(d.args, new(string(arg)))
		}
		copyPublicNames := func(values []domain.ToolServiceValue) []*mobileToolValue {
			var rows []*mobileToolValue
			for _, value := range values {
				rows = append(rows, &mobileToolValue{ToolServiceValue: domain.ToolServiceValue{Name: value.Name, Retained: true}})
			}
			return rows
		}
		d.env, d.headers = copyPublicNames(d.config.Environment), copyPublicNames(d.config.Headers)
		d.inherited = strings.Join(d.config.InheritedEnvironment, " ")
		d.config.Arguments, d.config.Environment, d.config.Headers = nil, nil, nil
	}
	if d.config.StartupSeconds > 0 {
		d.timeout = strconv.FormatFloat(d.config.StartupSeconds, 'f', -1, 64)
	}
	if change, err := d.change(); err == nil {
		d.original = change.Configuration
	}
	return d
}

func (d *mobileToolEditor) hasTypedSecrets() bool {
	for _, rows := range [][]*mobileToolValue{d.env, d.headers} {
		for _, row := range rows {
			if row.Value != "" {
				return true
			}
		}
	}
	return false
}

func (d *mobileToolEditor) dirty() bool {
	if d.readOnly {
		return false
	}
	if d.hasTypedSecrets() {
		return true
	}
	if d.id == "" {
		return strings.TrimSpace(d.config.Name) != "" || strings.TrimSpace(d.config.Command) != "" ||
			strings.TrimSpace(d.config.URL) != "" || len(d.args) > 0 || len(d.env) > 0 || len(d.headers) > 0 ||
			strings.TrimSpace(d.inherited) != "" || strings.TrimSpace(d.config.Directory) != "" || strings.TrimSpace(d.timeout) != ""
	}
	change, err := d.change()
	return err != nil || !reflect.DeepEqual(change.Configuration, d.original)
}

func (s *mobileToolServices) requestDiscard(w *mygo.Window) {
	if s.draft == nil {
		return
	}
	if !s.draft.dirty() {
		s.discardDraft()
		s.bump()
		return
	}
	detail := "尚未保存的 MCP 配置更改将会丢失。"
	if s.draft.hasTypedSecrets() {
		detail = "尚未保存的 MCP 配置和已输入的私密值将会丢失。"
	}
	go func() {
		res, err := mygo.Dialog.Message(mygo.MessageOptions{
			Parent:             w,
			Type:               mygo.MessageWarning,
			Message:            "放弃未保存的 MCP 更改？",
			Detail:             detail,
			Buttons:            []string{"继续编辑", "放弃更改"},
			DestructiveButtons: []int{1},
		})
		if err == nil && res.Button == 1 {
			mygo.RunOnMain(func() {
				s.discardDraft()
				s.bump()
			})
		}
	}()
}

func (s *mobileToolServices) discardDraft() {
	if s.draft != nil {
		s.draft.clearSecrets()
	}
	s.draft = nil
}

func (d *mobileToolEditor) clearSecrets() {
	for _, rows := range [][]*mobileToolValue{d.env, d.headers} {
		for _, row := range rows {
			row.Value = ""
		}
	}
	d.confirmDrop = false
}

func (d *mobileToolEditor) change() (domain.ToolServiceChange, error) {
	config := d.config
	config.Name = strings.TrimSpace(config.Name)
	if config.Name == "" {
		return domain.ToolServiceChange{}, errors.New("请输入服务名称")
	}
	if d.timeout != "" {
		timeout, err := strconv.ParseFloat(strings.TrimSpace(d.timeout), 64)
		if err != nil || math.IsNaN(timeout) || timeout < 0 || timeout > 600 {
			return domain.ToolServiceChange{}, errors.New("启动超时须在 0 到 600 秒之间")
		}
		config.StartupSeconds = timeout
	} else {
		config.StartupSeconds = 0
	}
	values := func(rows []*mobileToolValue) []domain.ToolServiceValue {
		var out []domain.ToolServiceValue
		for _, entry := range rows {
			value := entry.ToolServiceValue
			if entry.replace && value.Value != "" {
				value.Retained = false
			}
			out = append(out, value)
		}
		return out
	}
	if config.Transport == "command" {
		if strings.TrimSpace(config.Command) == "" {
			return domain.ToolServiceChange{}, errors.New("请输入执行命令")
		}
		for _, arg := range d.args {
			config.Arguments = append(config.Arguments, *arg)
		}
		config.Environment, config.InheritedEnvironment = values(d.env), strings.Fields(d.inherited)
		config.URL, config.TokenEnvironment = "", ""
	} else {
		config.URL = strings.TrimSpace(config.URL)
		u, err := url.Parse(config.URL)
		if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
			(u.Scheme != "https" && u.Scheme != "http") {
			return domain.ToolServiceChange{}, errors.New("请输入不含凭据的 HTTP 或 HTTPS 地址")
		}
		config.Headers = values(d.headers)
		config.Command, config.Directory, config.InheritedEnvironment = "", "", nil
	}
	return domain.ToolServiceChange{Action: "save", ServiceID: d.id, Revision: d.revision, Configuration: &config}, nil
}

func (s *mobileToolServices) editor(a *mobileApp, w *mygo.Window) {
	d := s.draft
	if d == nil {
		return
	}
	stale := s.loaded && d.revision != s.catalog.Revision
	writable := !d.readOnly && !stale && s.authorizedWrite(a, w)
	title := "添加服务"
	if d.id != "" {
		title = "编辑服务"
	}
	mobileContent(contentMaxWidth).Key("editor").Style(style.Height(style.Fill), style.Padding(0, pageInset, 0, pageInset), mobileHorizontalStyle(100)).
		Children(func() {
			ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
				iconButton("返回 MCP 列表", backSymbol, 16, func() { s.requestDiscard(w) }).KeepFocus().Disabled(s.write.busy)
				label(title, 15, mobilePalette.ink).Style(style.FontWeight(620), style.Grow(1))
				if d.id != "" && !d.readOnly {
					action("删除 MCP 服务", func() { d.confirmDrop = true; s.bump() }).KeepFocus().Disabled(!writable)
				}
			})
			ui.ScrollView().Key("mcp-editor-scroll").Style(style.Grow(1), style.Basis(0), style.MinHeight(0), style.Padding(0, 0, pageInset, 0)).Label("MCP 配置内容").Children(func() {
				editable := !d.readOnly && !s.write.busy
				selection := "远程命令"
				if d.config.Transport == "http" {
					selection = "HTTP"
				}
				ui.Column().Style(style.Padding(8, 0)).Children(func() {
					mobileSegments([]mobileSegment{{title: "远程命令", disabled: !editable}, {title: "HTTP", disabled: !editable}}, func() string { return selection }, func(value string) {
						d.config.Transport = "command"
						if value == "HTTP" {
							d.config.Transport = "http"
						}
						s.bump()
					})
				})
				toolField("名称", "MCP 名称", "", &d.config.Name, editable)
				if d.config.Transport == "command" {
					toolField("命令", "MCP 执行命令", "", &d.config.Command, editable)
					d.arguments(editable, s.bump)
				} else {
					toolField("服务地址", "MCP 服务地址", "https://…/mcp", &d.config.URL, editable)
					if !d.basic {
						toolField("令牌环境变量", "MCP 令牌环境变量", "可选", &d.config.TokenEnvironment, editable)
					}
				}
				arrow := rightSymbol
				if d.advanced {
					arrow = downSymbol
				}
				iconAction("高级选项", "高级选项", nil, 0, arrow, 12, 14, 400, func() { d.advanced = !d.advanced; s.bump() }).
					Style(style.AlignSelf(style.Start), style.Padding(0, 0, 0, 0)).KeepFocus()
				if d.advanced {
					ui.Column().Key("mcp-advanced").Style(mobilePanelStyle).Children(func() {
						if d.config.Transport == "command" {
							toolValueRows("环境变量", &d.env, editable, s.bump)
							if !d.basic {
								toolField("继承环境变量", "MCP 继承环境变量", "PATH HOME", &d.inherited, editable)
							}
							toolField("工作目录", "MCP 工作目录", "Agent 默认目录", &d.config.Directory, editable)
						} else {
							toolValueRows("请求头", &d.headers, editable, s.bump)
						}
						if !d.basic {
							toolField("启动超时（秒）", "MCP 启动超时", "默认", &d.timeout, editable)
						}
					})
				}
				enabledSig := ui.NewSignal(d.config.Enabled)
				ui.Watch(enabledSig.Get, func(next, _ bool) { d.config.Enabled = next })
				formRow("启用", func() { mobileSwitch("启用 MCP 服务", enabledSig, nil).Disabled(!editable) })
				if d.readOnly && d.reason != "" {
					mobileMessage(d.reason)
				}
				if d.id != "" && d.config.Transport == "http" {
					s.editorAuthorization(a, w, d)
				}
			})
			if d.message != "" {
				label(d.message, 13, mobilePalette.warning).Style(style.Padding(4, 0))
			}
			if stale {
				mobileMessage("配置已变化，请返回列表后重新打开")
			}
			s.feedback(a.model.Connected)
			ui.Row().Key("mcp-footer").Style(style.Wrap(true), style.MinHeight(mobileTapSize()), style.Padding(4, 0), style.Align(style.Center), style.Gap(8)).Children(func() {
				if d.confirmDrop && writable {
					label("删除 "+d.config.Name+"？", 13, mobilePalette.ink).Style(style.Grow(1))
					action("取消", func() { d.confirmDrop = false; s.bump() }).KeepFocus().Style(style.Padding(0, 6, 0, 6))
					primaryAction("确认删除 MCP", func() {
						s.change(a, w, domain.ToolServiceChange{Action: "delete", ServiceID: d.id, Revision: d.revision})
					}).KeepFocus()
					return
				}
				if s.needsCheck || s.read.err != "" {
					action("刷新核对", func() { s.load(a, w, false) }).Disabled(!s.available(a, w) || s.write.busy || s.read.busy)
				}
				ui.Spacer().Style(style.Grow(1))
				action("取消编辑 MCP", func() { s.requestDiscard(w) }).KeepFocus().Disabled(s.write.busy)
				if !d.readOnly {
					primaryAction("保存 MCP 服务", func() {
						change, err := d.change()
						if err != nil {
							d.message = err.Error()
							s.bump()
							return
						}
						d.message = ""
						s.change(a, w, change)
					}).KeepFocus().Disabled(!writable)
				}
			})
		})
}

func (s *mobileToolServices) editorAuthorization(a *mobileApp, w *mygo.Window, d *mobileToolEditor) {
	for _, service := range s.catalog.Services {
		if service.ID != d.id || !service.CanAuthorize || service.State == domain.ToolServiceDisabled {
			continue
		}
		status := s.catalog.Authorization
		if status != nil && status.ServiceID == d.id && (status.Phase.Active() || status.Message != "") {
			s.authorizationView(a, w, status)
		}
		if s.authorizationActive() {
			return
		}
		change, err := d.change()
		dirty := err != nil || !reflect.DeepEqual(change.Configuration, d.original)
		mobileRow("授权", "", mobileToolLabel(service), nil, nil)
		if dirty {
			mobileMessage("保存后授权")
		} else {
			action("授权 "+service.Name, func() { s.startAuthorization(a, w, d.id) }).Style(style.AlignSelf(style.Start)).
				Disabled(!s.available(a, w) || s.read.busy || s.write.busy || s.needsCheck || s.authRequest.busy)
		}
	}
}

func toolField(title, access, placeholder string, value *string, editable bool) {
	sig := ui.NewSignal(*value)
	ui.Watch(sig.Get, func(next, _ string) { *value = next })
	formRow(title, func() {
		formInput(access, placeholder, sig).Autocorrect(false).Capitalize(ui.CapitalizeNone).
			ReturnKey(ui.ReturnNext).Disabled(!editable)
	})
}

func (d *mobileToolEditor) arguments(editable bool, bump func()) {
	if len(d.args) > 0 {
		mobileSection("参数")
	}
	for i, arg := range d.args {
		idx := i
		ui.Row().Key(arg).Style(style.MinHeight(mobileTapSize()), style.Align(style.Center), style.Gap(6)).Children(func() {
			toolRowField("MCP 参数 "+strconv.Itoa(idx+1), "", arg, editable, false)
			iconButton("移除参数 "+strconv.Itoa(idx+1), closeSymbol, 14, func() {
				d.args = slices.Delete(d.args, idx, idx+1)
				bump()
			}).Disabled(!editable).KeepFocus()
		})
	}
	action("添加参数", func() {
		d.args = append(d.args, new(string))
		bump()
	}).Style(style.AlignSelf(style.Start), style.Padding(0, 0, 0, 0)).KeepFocus().Disabled(!editable)
}

func toolValueRows(title string, rows *[]*mobileToolValue, editable bool, bump func()) {
	if len(*rows) > 0 {
		mobileSection(title)
	}
	for i, item := range *rows {
		idx := i
		entry := item
		name := fmt.Sprintf("%s %d", title, idx+1)
		rowDivider(ui.Column().Key(entry).Style(style.Width(style.Fill), style.Padding(6, 0), style.Gap(6)), mobilePalette.line).Children(func() {
			ui.Row().Key("name-row").Style(style.Width(style.Fill), style.MinHeight(mobileTapSize()), style.Align(style.Center), style.Gap(6)).Children(func() {
				if entry.Retained {
					oneLine(entry.Name, 14, mobilePalette.ink).Style(style.Grow(1), style.MinWidth(0))
				} else {
					toolRowField(name+" 名称", "名称", &entry.Name, editable, false)
				}
				iconButton("移除 "+name, closeSymbol, 14, func() {
					entry.Value = ""
					*rows = slices.Delete(*rows, idx, idx+1)
					bump()
				}).KeepFocus().Disabled(!editable)
			})
			ui.Row().Key("value-row").Style(style.Width(style.Fill), style.MinHeight(mobileTapSize()), style.Align(style.Center), style.Gap(6)).Children(func() {
				if entry.Retained && !entry.replace {
					oneLine("已保留", 12, mobilePalette.secondary).Style(style.Grow(1))
					action("替换", func() {
						entry.replace = true
						bump()
					}).KeepFocus().Style(style.Padding(0, 6, 0, 6)).Disabled(!editable)
				} else {
					placeholder := "私密值"
					if entry.Retained {
						placeholder = "留空保留"
					}
					toolRowField(name+" 私密值", placeholder, &entry.Value, editable, true)
				}
			})
		})
	}
	action("添加"+title, func() {
		*rows = append(*rows, &mobileToolValue{})
		bump()
	}).Style(style.AlignSelf(style.Start), style.Padding(0, 0, 0, 0)).KeepFocus().Disabled(!editable)
}

func toolRowField(title, placeholder string, value *string, editable, password bool) ui.Element {
	sig := ui.NewSignal(*value)
	ui.Watch(sig.Get, func(next, _ string) { *value = next })
	el := ui.TextInputBase(sig).Placeholder(placeholder).
		Autocorrect(false).Capitalize(ui.CapitalizeNone).ReturnKey(ui.ReturnNext)
	if password {
		el.Password(true)
	}
	return el.Label(title).Style(
		style.FontSize(mobileScaledSize(controlTextSize)),
		style.PlaceholderColor(mobilePalette.secondary),
		style.TextColor(mobilePalette.ink),
		style.Padding(0, 7, 0, 7),
		style.Radius(7),
		style.Background(mobilePalette.inset),
		style.Grow(1),
		style.Basis(0),
		style.MinWidth(0),
		style.MinHeight(mobileTapSize()),
	).Disabled(!editable)
}
