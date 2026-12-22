package ui

import (
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

var toolHTTPIcon = svg("M18 10a8 8 0 1 1-16 0 8 8 0 0 1 16 0M2 10h16M10 2c4 5 4 11 0 16M10 2c-4 5-4 11 0 16")
var toolLockIcon = svg("M5 9h10v9H5zM7 9V6a3 3 0 0 1 6 0v3")

type toolArgumentDraft struct {
	id      int
	value   string
	removed time.Time
	added   bool
}
type toolValueDraft struct {
	domain.ToolServiceValue
	id      int
	removed time.Time
	added   bool
}
type toolConfigurationDraft struct {
	config                           domain.ToolServiceConfiguration
	original                         domain.ToolServiceConfiguration
	id, revision, timeout, inherited string
	arguments                        []toolArgumentDraft
	environment, headers             []toolValueDraft
	nextID                           int
	advanced, focus, readOnly, basic bool
	reason                           string
}

func (u *toolServicesUI) editService(service *domain.ToolService) {
	d := &toolConfigurationDraft{config: domain.ToolServiceConfiguration{Transport: "command", Enabled: true}, revision: u.catalog.Revision, timeout: "10", focus: true, basic: u.catalog.BasicEditing}
	if service != nil && service.Configuration != nil {
		d.config = *service.Configuration
		d.id = service.ID
		d.readOnly = !service.Editable
		d.reason = service.ReadOnlyReason
		if d.config.StartupSeconds > 0 {
			d.timeout = strconv.FormatFloat(d.config.StartupSeconds, 'f', -1, 64)
		}
	}
	d.inherited = strings.Join(d.config.InheritedEnvironment, " ")
	d.original = d.config
	if !d.basic && d.original.StartupSeconds == 0 {
		d.original.StartupSeconds = 10
	}
	for _, arg := range d.config.Arguments {
		d.nextID++
		d.arguments = append(d.arguments, toolArgumentDraft{id: d.nextID, value: arg})
	}
	for _, value := range d.config.Environment {
		d.nextID++
		d.environment = append(d.environment, toolValueDraft{ToolServiceValue: value, id: d.nextID})
	}
	for _, value := range d.config.Headers {
		d.nextID++
		d.headers = append(d.headers, toolValueDraft{ToolServiceValue: value, id: d.nextID})
	}
	u.draft = d
	u.message = ""
}

func (d *toolConfigurationDraft) changed() bool {
	current, err := d.value()
	if err != nil {
		return true
	}
	a, _ := json.Marshal(current)
	b, _ := json.Marshal(d.original)
	return string(a) != string(b)
}

func (d *toolConfigurationDraft) value() (domain.ToolServiceConfiguration, error) {
	result := d.config
	result.Arguments = nil
	result.Environment = nil
	result.Headers = nil
	for _, arg := range d.arguments {
		if arg.removed.IsZero() {
			result.Arguments = append(result.Arguments, arg.value)
		}
	}
	for _, entry := range d.environment {
		if entry.removed.IsZero() {
			result.Environment = append(result.Environment, entry.ToolServiceValue)
		}
	}
	for _, entry := range d.headers {
		if entry.removed.IsZero() {
			result.Headers = append(result.Headers, entry.ToolServiceValue)
		}
	}
	result.InheritedEnvironment = strings.Fields(d.inherited)
	if strings.TrimSpace(result.Name) == "" {
		return result, errors.New("请输入服务名称")
	}
	if result.Transport == "command" && strings.TrimSpace(result.Command) == "" {
		return result, errors.New("请输入执行命令")
	}
	if result.Transport == "http" && !strings.HasPrefix(result.URL, "http://") && !strings.HasPrefix(result.URL, "https://") {
		return result, errors.New("请输入 HTTP 或 HTTPS 地址")
	}
	if d.basic {
		return result, nil
	}
	var err error
	result.StartupSeconds, err = strconv.ParseFloat(d.timeout, 64)
	if err != nil || result.StartupSeconds < 0 || result.StartupSeconds > 600 {
		return result, errors.New("启动超时须在 0 到 600 秒之间")
	}
	return result, nil
}

func (v *View) changeToolConfiguration(u *toolServicesUI, change domain.ToolServiceChange) {
	if u.saving || u.saved || v.Controller == nil {
		return
	}
	u.saving = true
	u.mutation++
	mutation := u.mutation
	u.message = ""
	u.mutationID = change.ServiceID
	v.bump(v.signals().toolsRev)
	if !v.toolServiceJob(u, "runtime.tools.change", protocol.ToolServiceInput{HarnessID: u.harness, Change: &change}, func(_ *app.Model, b json.RawMessage, err error) {
		if !v.toolServiceCurrent(u) || mutation != u.mutation || !u.saving {
			return
		}
		u.saving = false
		if err != nil {
			u.message = "保存结果未确认，请刷新后核对"
			var remote *protocol.RemoteError
			if errors.As(err, &remote) {
				u.message = remote.Message
			}
			v.bump(v.signals().toolsRev)
			return
		}
		var result domain.ToolServiceChangeResult
		if json.Unmarshal(b, &result) != nil || !result.Saved {
			u.message = "保存结果未确认，请刷新后核对"
			v.bump(v.signals().toolsRev)
			return
		}
		u.saved = true
		u.draft, u.removingID = nil, ""
		if result.ServiceID != "" {
			u.mutationID = result.ServiceID
		}
		// A refresh started in the editor may have read the old configuration.
		// Replace its request version with a check that starts after this save.
		u.phase = toolServiceIdle
		v.queryToolServices(u, u.catalog.CanRefresh)
	}) {
		u.saving = false
		u.message = "设备操作繁忙，请重试"
		v.bump(v.signals().toolsRev)
	}
}

func toolConfigurationFeedback(t *n.Theme, message string) {
	toolConfigurationFeedbackDyn(t, func() string { return message })
}

func toolConfigurationFeedbackDyn(_ *n.Theme, message func() string) {
	frame := n.Column().Key("feedback").Style(s.Width(s.Fill), s.Overflow(s.Clip))
	retained := n.NewSignal(n.Untrack(message))
	n.Watch(message, func(msg, _ string) {
		if msg != "" {
			retained.Set(msg)
		}
	})
	animatedContentHeight(frame, func() bool { return message() != "" }, 180*time.Millisecond, func() {
		n.Text(retained).Style(s.Width(s.Fill), s.FontSize(12), s.FixedLineHeight(20), s.Padding(8, 0, 8, 0), s.TextColor(s.Palette.TextMuted)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
	})
}

func toolServiceRefreshButton(label string, loading, disabled bool) n.Element {
	return toolServiceRefreshButtonDyn(label, func() bool { return loading }, func() bool { return disabled })
}

func toolServiceRefreshButtonDyn(label string, loading, disabled func() bool) n.Element {
	c := n.Current()
	started := time.Time{}
	button := control(6).Style(s.Width(28), s.Height(28), s.Radius(6), s.TextColor(s.Palette.TextMuted)).Label(label).Tooltip(label).Disabled(func() bool {
		return disabled() || loading()
	})
	return button.Children(func() {
		n.Show(loading, func() {
			started = c.Now()
			reduced := n.Untrack(c.Preferences).ReduceMotion
			n.Box().Key("glyph").Style(s.Width(16), s.Height(16)).Label("MCP 刷新进度").Draw(func(p *n.Painter, r n.Rect) {
				angle := float32(0)
				if !reduced {
					angle = float32(math.Mod(p.Now().Sub(started).Seconds()/1.3, 1) * 360)
					p.AnimationFrameRate(60)
				}
				p.Transform(n.Rotation(angle).Around(r.X+r.W/2, r.Y+r.H/2), func() {
					p.Icon(serviceSpinnerIcon, r, s.Palette.TextMuted)
				})
			})
		}, func() {
			n.Icon(refreshIcon).Key("glyph").Style(s.Width(16), s.Height(16))
		})
	})
}

func (v *View) toolServiceList(t *n.Theme, u *toolServicesUI, disabled, pluginTools bool) {
	isPending := func() bool {
		v.signals().toolsRev.Get()
		return u.saving || u.phase == toolServiceLoading || u.authorization != nil && u.authorization.Phase.Active()
	}
	isBusy := func() bool {
		return isPending() || u.saved
	}
	baseDisabled := disabled || v.Controller == nil

	n.Row().Style(s.Width(s.Fill), s.Height(configurationSectionHeader), s.Align(s.Start), s.Gap(6)).Children(func() {
		configurationSectionTitle("MCP").Style(s.Grow(1))
		font := n.Font{Family: t.Font, Size: configurationSectionSize, Weight: 500}
		n.Row().Key("actions").Style(s.Gap(6), s.Y(-inlineCenterOffset("MCP", font))).Children(func() {
			toolServiceRefreshButtonDyn("刷新 MCP", func() bool {
				v.signals().toolsRev.Get()
				return u.phase == toolServiceLoading
			}, func() bool {
				return baseDisabled || isPending()
			}).Key("mcp-refresh").OnClick(func() {
				v.queryToolServices(u, u.catalog.CanRefresh)
			})
			n.Show(func() bool {
				v.signals().toolsRev.Get()
				v.signals().devicesRev.Get()
				return u.catalog.CanAdd && v.deviceState(u.key).WorkerMinor >= 24
			}, func() {
				iconButton(plus, "添加 MCP 服务").Disabled(func() bool {
					return baseDisabled || isBusy()
				}).OnClick(func() {
					u.editService(nil)
					v.bump(v.signals().toolsRev)
				})
			})
		})
	})
	n.ScrollView().Key("service-list").Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinHeight(0)).Label("MCP 服务列表").Children(func() {
		n.DynamicOn(func() [2]uint64 {
			return [2]uint64{v.signals().toolsRev.Get(), v.signals().devicesRev.Get()}
		}, func(_ [2]uint64) {
			busy := u.saving || u.phase == toolServiceLoading || u.saved || (u.authorization != nil && u.authorization.Phase.Active())
			n.Column().Style(s.Width(s.Fill)).Children(func() {
				if pluginTools {
					v.pluginGrants(u.key, u.harness, true, disabled || busy)
				}
				for _, service := range u.catalog.Services {
					service := service
					row := n.Row().Key(service.ID).Style(
						s.Width(s.Fill),
						s.Height(configurationRowHeight),
						s.Padding(6, 0, 6, 0),
						s.Gap(8),
						s.Align(s.Center),
						s.BorderColor(s.Palette.Border),
						s.BorderWidth(0, 0, .5, 0),
						s.Enter(s.Opacity(0)),
						s.Exit(s.Opacity(0)),
						n.Animate(&n.Transition{
							Animation: motionAnimation(180 * time.Millisecond),
							Position:  true,
							Opacity:   true,
						}),
					).Label("MCP 服务：" + service.Name)
					row.Children(func() {
						if u.removingID == service.ID {
							n.Text("删除 "+service.Name+"？").Style(s.FontSize(12), s.FixedLineHeight(28), s.Grow(1))
							configurationAction("取消").Label("取消删除 MCP").Disabled(u.saving).OnClick(func() {
								u.removingID = ""
								v.bump(v.signals().toolsRev)
							})
							configurationAction("删除").Label("确认删除 MCP").Style(s.TextColor(s.Palette.Danger)).Disabled(baseDisabled || busy).OnClick(func() {
								v.changeToolConfiguration(u, domain.ToolServiceChange{Action: "delete", ServiceID: service.ID, Revision: u.catalog.Revision})
							})
							return
						}
						glyph := terminalIcon
						if service.Transport == "http" {
							glyph = toolHTTPIcon
						}
						inlineSymbol(glyph, service.Name, n.Font{Family: t.Font, Size: 13, Weight: 400}, 16, s.Palette.TextMuted)
						if service.Configuration != nil {
							control(5).Key("edit:"+service.ID).Style(s.Height(28), s.Grow(1), s.MinWidth(0)).Label("编辑 MCP：" + service.Name).Disabled(baseDisabled || busy).Children(func() {
								n.Text(service.Name).Style(s.FontSize(13), s.FixedLineHeight(28), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1))
							}).OnClick(func() {
								u.editService(&service)
								v.bump(v.signals().toolsRev)
							})
						} else {
							n.Text(service.Name).Style(s.FontSize(13), s.FixedLineHeight(28), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…")).Tooltip(service.Origin)
						}
						active := u.authorization != nil && u.authorization.ServiceID == service.ID && u.authorization.Phase.Active()
						caption := toolServiceLabel(service)
						if active {
							caption = "等待授权"
							if u.authorization.Phase == domain.SignInStarting {
								caption = "正在准备授权"
							}
						}
						if u.saving && u.mutationID == service.ID {
							caption = "正在保存"
						}
						checking := u.saved && u.phase == toolServiceLoading && u.mutationID == service.ID
						if checking {
							caption = "已保存，正在检查连接"
						}
						n.Row().Key("status").Style(s.Gap(6), s.Align(s.Baseline)).Children(func() {
							if active || service.State == domain.ToolServiceConnecting || u.saving && u.mutationID == service.ID || checking {
								serviceSpinner(caption, n.Font{Family: t.Font, Size: 12, Weight: 400}, s.Palette.TextMuted).Key("service-spinner:" + service.ID)
							}
							n.Text(caption).Key("caption").Style(s.FontSize(12), s.FixedLineHeight(28), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
						})
						if active && u.authorization.Challenge.URL != "" {
							configurationAction("打开授权页").Disabled(baseDisabled).OnClick(func() {
								if openToolServiceLink(u.authorization.Challenge.URL) != nil {
									u.authorization.Message = "无法打开授权页"
									v.bump(v.signals().toolsRev)
								}
							})
						} else if service.CanAuthorize && (service.State == domain.ToolServiceAuthorizationRequired || service.State == domain.ToolServiceFailed) {
							configurationAction("授权").Label("授权 " + service.Name).Disabled(baseDisabled || busy).OnClick(func() {
								v.startToolAuthorization(u, service)
							})
						}
						if service.Editable && v.deviceState(u.key).WorkerMinor >= 24 {
							enabledSig := n.NewSignal(service.State != domain.ToolServiceDisabled)
							confirmedConfigurationSwitch(enabledSig, func() bool { return service.State != domain.ToolServiceDisabled }).Key("mcp-switch:" + service.ID).Label("启用 MCP：" + service.Name).Style(s.AlignSelf(s.Center)).Disabled(baseDisabled || busy).OnChange(func() {
								v.changeToolConfiguration(u, domain.ToolServiceChange{Action: "setEnabled", ServiceID: service.ID, Revision: u.catalog.Revision, Enabled: enabledSig.Peek()})
							})
							trigger := iconButton(moreActionsIcon, service.Name+" 更多操作").Style(s.AlignSelf(s.Center)).Disabled(baseDisabled || busy)
							checkLabel := "检查连接"
							if u.catalog.BasicEditing {
								checkLabel = "核对设备配置"
							}
							v.choiceMenu(t, "mcp:"+u.device+":"+u.harness+":"+service.ID, trigger, []menuChoice{
								{id: "edit", name: "编辑", choose: func() { u.editService(&service); v.bump(v.signals().toolsRev) }},
								{id: "check", name: checkLabel, choose: func() { v.queryToolServices(u, u.catalog.CanRefresh) }},
								{id: "delete", name: "删除", choose: func() { u.removingID = service.ID; v.bump(v.signals().toolsRev) }},
							})
						} else if service.ReadOnlyReason != "" {
							inlineSymbol(toolLockIcon, service.Name, n.Font{Family: t.Font, Size: 13, Weight: 400}, 14, s.Palette.TextMuted).Tooltip(service.ReadOnlyReason)
						}
					})
				}
				if len(u.catalog.Services) == 0 && u.phase != toolServiceLoading && u.message == "" {
					n.Text("暂无 MCP 服务").Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), s.Padding(8, 0, 8, 0))
				}
			})
		})
	})
	toolConfigurationFeedbackDyn(t, func() string {
		v.signals().toolsRev.Get()
		if u.authorization != nil && u.authorization.Message != "" {
			return u.authorization.Message
		}
		return u.message
	})
}

func (v *View) toolConfigurationEditor(t *n.Theme, u *toolServicesUI, disabled bool) {
	d := u.draft
	if d == nil {
		return
	}
	keyPrefix := "tool:" + u.device + ":" + u.harness + ":" + d.id
	isDisabled := func() bool {
		v.signals().toolsRev.Get()
		authorizing := u.authorization != nil && u.authorization.Phase.Active()
		return disabled || d.readOnly || u.saving || u.saved || authorizing
	}
	n.Row().Style(s.Width(s.Fill), s.Height(configurationControlHeight), s.Gap(8), s.Align(s.Center)).Children(func() {
		configurationBackAction("MCP", "返回 MCP 列表").Key("mcp-editor-back").Disabled(func() bool {
			v.signals().toolsRev.Get()
			return u.saving
		}).OnClick(func() {
			u.draft = nil
			if !u.saved {
				u.message = ""
			}
			v.bump(v.signals().toolsRev)
		})
		label := "添加服务"
		if d.id != "" {
			label = "编辑服务"
		}
		n.Text(label).Style(s.FontSize(14), s.FontWeight(500), s.FixedLineHeight(20))
		n.Spacer().Style(s.Grow(1))
		toolServiceRefreshButtonDyn("刷新 MCP 配置", func() bool {
			v.signals().toolsRev.Get()
			return u.phase == toolServiceLoading
		}, func() bool {
			v.signals().toolsRev.Get()
			authorizing := u.authorization != nil && u.authorization.Phase.Active()
			return u.saving || authorizing || v.Controller == nil
		}).Key("mcp-editor-refresh").OnClick(func() {
			v.queryToolServices(u, u.catalog.CanRefresh)
		})
	})
	transportSig := n.NewSignal(d.config.Transport)
	n.Watch(transportSig.Get, func(next, _ string) {
		if d.config.Transport != next {
			d.config.Transport = next
			v.bump(v.signals().toolsRev)
		}
	})

	n.ScrollView().Key("editor-scroll").Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(12, 0, 0)).Label("MCP 配置内容").Children(func() {
		n.Column().Style(s.Width(s.Fill)).Children(func() {
			deviceConfigRow("名称", func() {
				nameSig := v.stringSignal(keyPrefix+":name", &d.config.Name)
				field := configurationTextField(nameSig).OnChange(func() {
					v.bump(v.signals().toolsRev)
				})
				field.Label("MCP 名称").Disabled(isDisabled)
				if d.focus && !isDisabled() {
					field.AutoFocus()
					d.focus = false
				}
			})
			deviceConfigRow("连接方式", func() {
				configurationTabs(transportSig, []configurationTabItem{{ID: "command", Label: "本地命令", Icon: terminalIcon}, {ID: "http", Label: "HTTP", Icon: toolHTTPIcon}}, configurationSegmented, n.Untrack(isDisabled))
			})
			configurationTabPanel(func() (string, int) {
				tr := transportSig.Get()
				if tr == "http" {
					return "http", 1
				}
				return "command", 0
			}, configurationPanelFit, func(tr string) {
				if tr == "command" {
					deviceConfigRow("命令", func() {
						cmdSig := v.stringSignal(keyPrefix+":cmd", &d.config.Command)
						configurationTextField(cmdSig).Placeholder("npx").OnChange(func() {
							v.bump(v.signals().toolsRev)
						}).Label("MCP 执行命令").Disabled(isDisabled)
					})
					configurationFormRow("参数", configurationDeviceForm, func() { v.toolArgumentFields(t, d, keyPrefix, isDisabled) }, true)
				} else {
					deviceConfigRow("服务地址", func() {
						urlSig := v.stringSignal(keyPrefix+":url", &d.config.URL)
						configurationTextField(urlSig).Placeholder("https://…/mcp").OnChange(func() {
							v.bump(v.signals().toolsRev)
						}).Label("MCP 服务地址").Disabled(isDisabled)
					})
					if !d.basic {
						deviceConfigRow("令牌环境变量", func() {
							tokSig := v.stringSignal(keyPrefix+":token-env", &d.config.TokenEnvironment)
							configurationTextField(tokSig).Placeholder("GITHUB_TOKEN").OnChange(func() {
								v.bump(v.signals().toolsRev)
							}).Label("MCP 令牌环境变量").Disabled(isDisabled)
						})
					}
				}
			}, false).Key("mcp-transport-panel")
			deviceDisclosure("高级选项", &d.advanced, func() {
				n.DynamicOn(transportSig.Get, func(tr string) {
					if tr == "command" {
						configurationFormRow("环境变量", configurationDeviceForm, func() { v.toolValueFields(t, d, &d.environment, keyPrefix+":env", isDisabled) }, true)
						if !d.basic {
							deviceConfigRow("继承环境变量", func() {
								inhSig := v.stringSignal(keyPrefix+":inherited", &d.inherited)
								configurationTextField(inhSig).Placeholder("PATH HOME").OnChange(func() {
									v.bump(v.signals().toolsRev)
								}).Label("MCP 继承环境变量").Disabled(isDisabled)
							})
						}
						deviceConfigRow("工作目录", func() {
							dirSig := v.stringSignal(keyPrefix+":dir", &d.config.Directory)
							configurationTextField(dirSig).Placeholder("Agent 默认目录").OnChange(func() {
								v.bump(v.signals().toolsRev)
							}).Label("MCP 工作目录").Disabled(isDisabled)
						})
					} else {
						configurationFormRow("请求头", configurationDeviceForm, func() { v.toolValueFields(t, d, &d.headers, keyPrefix+":hdr", isDisabled) }, true)
					}
				})
				if !d.basic {
					deviceConfigRow("启动超时（秒）", func() {
						toSig := v.stringSignal(keyPrefix+":timeout", &d.timeout)
						configurationTextField(toSig).OnChange(func() {
							v.bump(v.signals().toolsRev)
						}).Label("MCP 启动超时").Disabled(isDisabled)
					})
				}
			})
			deviceConfigRow("启用", func() {
				enabledSig := v.boolSignal(keyPrefix+":enabled", &d.config.Enabled)
				n.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
					configurationSwitch(enabledSig).Label("启用 MCP 服务").Disabled(isDisabled).OnChange(func() {
						v.bump(v.signals().toolsRev)
					})
				})
			})
			if d.readOnly {
				toolConfigurationFeedback(t, d.reason)
			}
			v.toolConfigurationAuthorization(t, u, d, isDisabled)
			toolConfigurationFeedbackDyn(t, func() string {
				v.signals().toolsRev.Get()
				if u.authorization != nil && u.authorization.ServiceID == d.id && u.authorization.Message != "" {
					return u.authorization.Message
				}
				return u.message
			})
		})
	})
	n.Row().Key("footer").Style(s.Width(s.Fill), s.Height(48), s.Gap(6), s.Align(s.Baseline)).Children(func() {
		n.Show(func() bool {
			v.signals().toolsRev.Get()
			return u.saving
		}, func() {
			serviceSpinner("正在保存", n.Font{Family: t.Font, Size: 12, Weight: 400}, s.Palette.TextMuted).Key("mcp-saving-spinner")
			n.Text("正在保存").Key("caption").Style(s.FontSize(12), s.FixedLineHeight(28), s.TextColor(s.Palette.TextMuted)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
		})
		n.Spacer().Style(s.Grow(1))
		configurationAction("取消").Label("取消编辑 MCP").Disabled(func() bool {
			v.signals().toolsRev.Get()
			return u.saving
		}).OnClick(func() {
			u.draft = nil
			if !u.saved {
				u.message = ""
			}
			v.bump(v.signals().toolsRev)
		})
		if !d.readOnly {
			label := "添加"
			if d.id != "" {
				label = "保存"
			}
			configurationAction(label).Label("保存 MCP 服务").Disabled(func() bool {
				return isDisabled() || v.Controller == nil
			}).OnClick(func() {
				config, err := d.value()
				if err != nil {
					u.message = err.Error()
					v.bump(v.signals().toolsRev)
				} else {
					v.changeToolConfiguration(u, domain.ToolServiceChange{Action: "save", ServiceID: d.id, Revision: d.revision, Configuration: &config})
				}
			})
		}
	})
}

func (v *View) toolConfigurationAuthorization(t *n.Theme, u *toolServicesUI, d *toolConfigurationDraft, isDisabled func() bool) {
	n.DynamicOn(func() uint64 { return v.signals().toolsRev.Get() }, func(_ uint64) {
		if d.id == "" || d.config.Transport != "http" {
			return
		}
		for _, service := range u.catalog.Services {
			service := service
			if service.ID != d.id || !service.CanAuthorize {
				continue
			}
			deviceConfigRow("授权", func() {
				n.Row().Style(s.Width(s.Fill), s.Height(28), s.Gap(6), s.Align(s.Baseline)).Children(func() {
					caption := toolServiceLabel(service)
					dirty := d.changed()
					if dirty {
						caption = "保存后授权"
					}
					active := u.authorization != nil && u.authorization.ServiceID == d.id && u.authorization.Phase.Active()
					if active {
						caption = "等待浏览器授权"
						serviceSpinner(caption, n.Font{Family: t.Font, Size: 12, Weight: 400}, s.Palette.TextMuted).Key("mcp-auth-spinner")
					}
					n.Text(caption).Key("authorization-caption").Style(s.FontSize(12), s.FixedLineHeight(28), s.Grow(1), s.TextColor(s.Palette.TextMuted)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
					if active {
						if u.authorization.Challenge.URL != "" {
							configurationAction("重新打开").OnClick(func() {
								if openToolServiceLink(u.authorization.Challenge.URL) != nil {
									u.authorization.Message = "无法打开授权页"
									v.bump(v.signals().toolsRev)
								}
							})
						}
					} else {
						configurationAction("浏览器授权").Disabled(isDisabled() || dirty || u.phase == toolServiceLoading).OnClick(func() {
							v.startToolAuthorization(u, service)
						})
					}
				})
			})
		}
	})
}

func toolDraftRow(id int, added *bool, removed func() bool, build func()) {
	startH := float32(36)
	if *added {
		startH = 0
		*added = false
	}
	heightAnim := n.NewAnimated(startH, motionAnimation(180*time.Millisecond))
	n.Watch(removed, func(isRemoved, _ bool) {
		if isRemoved {
			heightAnim.Set(0)
		} else {
			heightAnim.Set(36)
		}
	})
	frame := n.Column().Key(id).Style(
		s.Width(s.Fill),
		s.Overflow(s.Clip),
		s.Height(func() s.Length { return s.Px(heightAnim.Get()) }),
	).IgnoreInput(removed)
	frame.Children(func() {
		n.Row().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(36), s.Gap(6), s.Align(s.Center)).Children(build)
	})
}

func (v *View) toolArgumentFields(_ *n.Theme, d *toolConfigurationDraft, keyPrefix string, isDisabled func() bool) {
	c := n.Current()
	n.Column().Style(s.Width(s.Fill)).Children(func() {
		n.DynamicOn(func() string {
			v.signals().toolsRev.Get()
			var b strings.Builder
			now := c.Now()
			for i := range d.arguments {
				entry := &d.arguments[i]
				if !entry.removed.IsZero() && now.Sub(entry.removed) > 240*time.Millisecond {
					continue
				}
				b.WriteString(strconv.Itoa(entry.id))
				b.WriteByte(',')
			}
			return b.String()
		}, func(_ string) {
			now := c.Now()
			for i := range d.arguments {
				i := i
				entry := &d.arguments[i]
				if !entry.removed.IsZero() && now.Sub(entry.removed) > 240*time.Millisecond {
					continue
				}
				removedFn := func() bool {
					v.signals().toolsRev.Get()
					return !entry.removed.IsZero()
				}
				toolDraftRow(entry.id, &entry.added, removedFn, func() {
					argSig := v.stringSignal(keyPrefix+":arg:"+strconv.Itoa(entry.id), &entry.value)
					configurationTextField(argSig).OnChange(func() {
						v.bump(v.signals().toolsRev)
					}).Style(s.Grow(1), s.MinWidth(0)).Label("MCP 参数 " + strconv.Itoa(i+1)).Disabled(isDisabled)
					iconButton(closeIcon, "删除 MCP 参数 "+strconv.Itoa(i+1)).Disabled(isDisabled).OnClick(func() {
						entry.removed = c.Now()
						v.bump(v.signals().toolsRev)
						c.After(250*time.Millisecond, func() {
							v.bump(v.signals().toolsRev)
						})
					})
				})
			}
		})
		toolAddAction("添加参数").Label("添加 MCP 参数").Disabled(isDisabled).OnClick(func() {
			d.nextID++
			d.arguments = append(d.arguments, toolArgumentDraft{id: d.nextID, added: true})
			v.bump(v.signals().toolsRev)
		})
	})
}

func (v *View) toolValueFields(_ *n.Theme, d *toolConfigurationDraft, entries *[]toolValueDraft, keyPrefix string, isDisabled func() bool) {
	c := n.Current()
	n.Column().Style(s.Width(s.Fill)).Children(func() {
		n.DynamicOn(func() string {
			v.signals().toolsRev.Get()
			var b strings.Builder
			now := c.Now()
			for i := range *entries {
				entry := &(*entries)[i]
				if !entry.removed.IsZero() && now.Sub(entry.removed) > 240*time.Millisecond {
					continue
				}
				b.WriteString(strconv.Itoa(entry.id))
				b.WriteByte(',')
			}
			return b.String()
		}, func(_ string) {
			now := c.Now()
			for i := range *entries {
				i := i
				entry := &(*entries)[i]
				if !entry.removed.IsZero() && now.Sub(entry.removed) > 240*time.Millisecond {
					continue
				}
				removedFn := func() bool {
					v.signals().toolsRev.Get()
					return !entry.removed.IsZero()
				}
				toolDraftRow(entry.id, &entry.added, removedFn, func() {
					nameSig := v.stringSignal(keyPrefix+":name:"+strconv.Itoa(entry.id), &entry.Name)
					configurationTextField(nameSig).Placeholder("名称").OnChange(func() {
						v.bump(v.signals().toolsRev)
					}).Style(s.Grow(1), s.MinWidth(0)).Label("MCP 变量名 " + strconv.Itoa(i+1)).Disabled(func() bool {
						v.signals().toolsRev.Get()
						return isDisabled() || entry.Retained
					})
					valSig := v.stringSignal(keyPrefix+":val:"+strconv.Itoa(entry.id), &entry.Value)
					configurationTextField(valSig).Placeholder(func() string {
						v.signals().toolsRev.Get()
						if entry.Retained {
							return "已配置，留空保留"
						}
						return "值"
					}).Password(true).OnChange(func() {
						entry.Retained = false
						v.bump(v.signals().toolsRev)
					}).Style(s.Grow(1), s.MinWidth(0)).Label("MCP 变量值 " + strconv.Itoa(i+1)).Disabled(isDisabled)
					iconButton(closeIcon, "删除 MCP 变量 "+strconv.Itoa(i+1)).Disabled(isDisabled).OnClick(func() {
						entry.removed = c.Now()
						v.bump(v.signals().toolsRev)
						c.After(250*time.Millisecond, func() {
							v.bump(v.signals().toolsRev)
						})
					})
				})
			}
		})
		toolAddAction("添加一项").Label("添加 MCP 变量").Disabled(isDisabled).OnClick(func() {
			d.nextID++
			*entries = append(*entries, toolValueDraft{id: d.nextID, added: true})
			v.bump(v.signals().toolsRev)
		})
	})
}

func toolAddAction(label string) n.Element {
	c := n.Current()
	font := n.Font{Family: n.Untrack(c.Theme).Font, Size: 12, Weight: 400}
	width := n.ShapeText(label, fontStyleAttr(font), 0).Width
	return control(5).Style(s.Width(width+20), s.Height(28), s.Justify(s.Start)).Children(func() {
		inlineIconText(plus, label, font, 14, 6, s.Palette.TextMuted)
	})
}
