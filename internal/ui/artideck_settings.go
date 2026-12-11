package ui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/protocol"
	"shioji/internal/ui/assets"
)

var (
	artideckTabIcon        = svg("M3 3h6v6H3zM11 3h6v6h-6zM3 11h6v6H3zM11 11h6v6h-6z")
	artideckDocIcon          = svg("M5 3h7l4 4v10H5zM12 3v4h4M8 10h6M8 13.5h4")
	artideckWhiteboardIcon   = svg("M3 4h14v10H3zM7 18l3-4 3 4M6.5 8.5h3v2.5h-3zM11.5 9.5h2.5")
	artideckVerifyIcon       = svg("M10 2.5l6 2.5v4.5c0 3.7-2.6 6.8-6 8-3.4-1.2-6-4.3-6-8V5zM7.5 10l1.8 1.8 3.5-3.6")
	artideckOpenExternalIcon = svg("M11 3h5.75v6M16.75 3 9 10.75M8.25 4.25h-4a1 1 0 0 0-1 1V16a1 1 0 0 0 1 1h10.5a1 1 0 0 0 1-1v-4")
)

type artideckDeviceState struct {
	epoch      string
	loaded     bool
	fullLoaded bool
	loading    bool
	installing bool
	busy       bool
	status     protocol.ArtideckStatus
	mode       string // "artifacts" or "full"
	installLog string
	installCmd string
	error      string
	notice     string
	diagOpen   bool
	logOpen    bool
	proxyPort  int
}

func (v *View) artideckDeviceFor(key string) *artideckDeviceState {
	root := v.splitRoot()
	if root.artideckDevices == nil {
		root.artideckDevices = map[string]*artideckDeviceState{}
	}
	if key == "" {
		key = "local"
	}
	st := root.artideckDevices[key]
	if st == nil {
		st = &artideckDeviceState{mode: "artifacts"}
		root.artideckDevices[key] = st
	}
	return st
}

func (v *View) resetArtideckEpochIfChanged(key string) (*artideckDeviceState, *app.DeviceState) {
	st := v.artideckDeviceFor(key)
	ds := v.deviceState(key)
	if ds.ConnectionEpoch != "" && st.epoch != ds.ConnectionEpoch {
		st.epoch = ds.ConnectionEpoch
		st.loaded = false
		st.fullLoaded = false
		st.loading = false
		st.installing = false
		st.busy = false
		st.error = ""
	}
	return st, ds
}

func (v *View) ensureArtideckStatusLoaded(key string) *artideckDeviceState {
	st, ds := v.resetArtideckEpochIfChanged(key)
	if !st.loaded && !st.loading && st.error == "" && ds.Connected && ds.WorkerMinor >= protocol.ArtideckMinor && v.Controller != nil {
		v.refreshArtideckStatusMode(key, true)
	}
	return st
}

func (v *View) ensureArtideckFullStatusLoaded(key string) *artideckDeviceState {
	st, ds := v.resetArtideckEpochIfChanged(key)
	if !st.fullLoaded && !st.loading && st.error == "" && ds.Connected && ds.WorkerMinor >= protocol.ArtideckMinor && v.Controller != nil {
		v.refreshArtideckStatusMode(key, false)
	}
	return st
}

func (v *View) refreshArtideckStatus(key string) {
	v.refreshArtideckStatusMode(key, false)
}

func (v *View) refreshArtideckStatusMode(key string, quick bool) {
	st := v.artideckDeviceFor(key)
	if st.loading || v.Controller == nil {
		return
	}
	ds := v.deviceState(key)
	epoch := ds.ConnectionEpoch
	st.loading = true
	st.error = ""
	var input any
	if quick {
		input = protocol.ArtideckStatusQuery{Quick: true}
	}
	if !v.do(app.Job{
		ConnectionID: key,
		Method:       "artideck.status",
		Input:        input,
		Apply: func(_ *app.Model, body json.RawMessage, err error) {
			if v.deviceState(key).ConnectionEpoch != epoch {
				return
			}
			st.loading = false
			if err != nil {
				st.error = err.Error()
				return
			}
			var res protocol.ArtideckStatus
			if json.Unmarshal(body, &res) == nil {
				st.loaded = true
				if !quick {
					st.fullLoaded = true
					st.status = res
				} else if !st.fullLoaded {
					st.status = res
				} else {
					st.status.Installed = res.Installed
					st.status.CLIPath = res.CLIPath
					st.status.HubRunning = res.HubRunning
					st.status.HubPort = res.HubPort
					st.status.HubPID = res.HubPID
					st.status.HubVersion = res.HubVersion
					st.status.HubHost = res.HubHost
					st.status.HubURLHost = res.HubURLHost
					st.status.CloudOrigin = res.CloudOrigin
				}
			}
		},
	}) {
		st.loading = false
	}
}

func artideckInstallCommand(mode string, targets []protocol.ArtideckInstallTarget) string {
	if mode != "full" {
		mode = "artifacts"
	}
	ids := make([]string, 0, len(targets))
	for _, target := range targets {
		ids = append(ids, target.ID)
	}
	if len(ids) == 0 {
		ids = append(ids, "none")
	}
	return "npx -y artideck install --mode " + mode + " --harness " + strings.Join(ids, ",")
}

func (v *View) installArtideck(key string, update bool, onDone func()) {
	st := v.artideckDeviceFor(key)
	if st.installing || st.busy || v.Controller == nil {
		return
	}
	ds := v.deviceState(key)
	epoch := ds.ConnectionEpoch
	st.installing = true
	st.error = ""
	st.notice = ""
	st.installLog = ""
	mode := st.mode
	if mode != "full" {
		mode = "artifacts"
	}
	if !v.do(app.Job{
		ConnectionID: key,
		Method:       "artideck.install",
		Input: protocol.ArtideckInstallInput{
			Mode:   mode,
			Update: update,
		},
		Apply: func(_ *app.Model, body json.RawMessage, err error) {
			if v.deviceState(key).ConnectionEpoch != epoch {
				return
			}
			st.installing = false
			var res protocol.ArtideckInstallResult
			if len(body) > 0 && json.Unmarshal(body, &res) == nil {
				st.loaded = true
				st.fullLoaded = true
				st.status = res.Status
				st.installCmd = res.Command
				st.installLog = res.Log
			}
			if err != nil || res.Error != "" {
				if err != nil {
					v.refreshArtideckStatus(key)
					st.error = err.Error()
				} else {
					st.error = res.Error
				}
				st.logOpen = st.installLog != ""
				return
			}
			if update {
				st.notice = "Artideck 已更新"
			} else {
				st.notice = "Artideck 安装完成"
			}
			if res.Warning != "" {
				st.notice += "（" + res.Warning + "）"
			}
			if onDone != nil {
				onDone()
			}
		},
	}) {
		st.installing = false
		st.error = "设备操作繁忙，请重试"
	}
}

func (v *View) restartArtideckHub(key string, restart bool) {
	st := v.artideckDeviceFor(key)
	if st.busy || st.installing || v.Controller == nil {
		return
	}
	ds := v.deviceState(key)
	epoch := ds.ConnectionEpoch
	st.busy = true
	st.error = ""
	if !v.do(app.Job{
		ConnectionID: key,
		Method:       "$artideck.open",
		Input: app.ArtideckOpenInput{
			ConnectionID: key,
			DeviceID:     v.connectionDeviceID(key),
			Restart:      restart,
		},
		Apply: func(_ *app.Model, body json.RawMessage, err error) {
			if v.deviceState(key).ConnectionEpoch != epoch {
				return
			}
			st.busy = false
			if err != nil {
				st.error = err.Error()
				return
			}
			var res app.ArtideckOpenResult
			if json.Unmarshal(body, &res) == nil {
				st.proxyPort = res.ProxyPort
				st.status.HubRunning = true
				st.status.HubPort = res.HubPort
				if res.Version != "" {
					st.status.HubVersion = res.Version
				}
			}
		},
	}) {
		st.busy = false
		st.error = "设备操作繁忙，请重试"
	}
}

func (v *View) setArtideckAutoPublish(key string, on bool) {
	st := v.artideckDeviceFor(key)
	if st.busy || v.Controller == nil {
		return
	}
	ds := v.deviceState(key)
	epoch := ds.ConnectionEpoch
	st.busy = true
	st.error = ""
	if !v.do(app.Job{
		ConnectionID: key,
		Method:       "artideck.config",
		Input:        protocol.ArtideckConfigInput{AutoPublish: &on},
		Apply: func(_ *app.Model, body json.RawMessage, err error) {
			if v.deviceState(key).ConnectionEpoch != epoch {
				return
			}
			st.busy = false
			if err != nil {
				st.error = err.Error()
				return
			}
			var res protocol.ArtideckStatus
			if json.Unmarshal(body, &res) == nil {
				st.loaded = true
				st.fullLoaded = true
				st.status = res
			}
		},
	}) {
		st.busy = false
	}
}

func (v *View) connectionDeviceID(key string) string {
	if key == "" || key == "local" {
		return v.Model.LocalDeviceID
	}
	for _, conn := range v.Model.Connections {
		if conn.ID == key {
			return conn.DeviceID
		}
	}
	return ""
}

// deviceArtideckTabAction renders the right-aligned action in the Device Details
// tab bar, matching sibling tabs (设备设置 / Profile / 工作区 / Team Skills).
func (v *View) deviceArtideckTabAction(c *n.Context, key string, state *app.DeviceState) {
	ad := v.ensureArtideckFullStatusLoaded(key)
	if ad.status.Installed || !ad.fullLoaded {
		label := "重新检测"
		if ad.loading {
			label = "检测中…"
		}
		if deviceTabAction(c.Key("recheck-artideck"), label).Disabled(!state.Connected || ad.loading || ad.installing).Clicked() {
			v.refreshArtideckStatus(key)
		}
		return
	}
	if deviceTabAction(c.Key("copy-artideck-cmd"), "复制命令").Disabled(ad.status.InstallTargets == nil).Clicked() {
		c.WriteClipboard(artideckInstallCommand(ad.mode, ad.status.InstallTargets))
		ad.notice = "已复制安装命令"
	}
}

// deviceArtideck renders the Device Details -> Artideck tab with the same
// flat 40-DIP row rhythm and minimal dividers used across sibling tabs.
func (v *View) deviceArtideck(c *n.Context, t *n.Theme, key string, state *app.DeviceState) {
	ad := v.ensureArtideckFullStatusLoaded(key)
	n.Column(c.Key("device-artideck:" + key)).FillWidth().Gap(0).Label("设备 Artideck 设置").Children(func() {
		if ad.error != "" {
			action := ""
			var onAction func()
			if !ad.fullLoaded && state.Connected && !ad.loading {
				action = "重新检测"
				onAction = func() { v.refreshArtideckStatus(key) }
			}
			n.Column(c).FillWidth().Padding(0, 0, 12).Children(func() {
				configurationInlineError(c.Key("artideck-error"), "", ad.error, action, onAction)
			})
		}

		if ad.loading && !ad.fullLoaded {
			n.Row(c).FillWidth().MinHeight(configurationRowHeight).AlignItems(n.Center).Children(func() {
				n.Text(c, "正在检测 Artideck 状态…").FontSize(12).TextColor(t.TextMuted)
			})
			return
		}

		if !ad.fullLoaded {
			return
		}

		if !ad.status.Installed {
			v.deviceArtideckUninstalled(c, t, key, state, ad)
			return
		}

		// Installed state: 5 concise single-line rows, zero per-row dividers,
		// followed by 1 hairline divider and the collapsible tunnel diagnostics.
		versionText := ad.status.CLIVersion
		if versionText == "" {
			versionText = "已安装"
		} else if !strings.HasPrefix(versionText, "v") {
			versionText = "v" + versionText
		}
		deviceConfigRow(c, "版本", func() {
			n.Row(c).FillWidth().Justify(n.End).AlignItems(n.Center).Gap(12).Children(func() {
				n.Text(c, versionText).FontSize(12).FixedLineHeight(20).Selectable()
				act := "检查更新"
				if ad.installing {
					act = "更新中…"
				}
				if configurationAction(c.Key("update-artideck"), act).MarginEnd(-configurationHoverInset).Disabled(!state.Connected || ad.installing || ad.busy).Clicked() {
					v.installArtideck(key, true, nil)
				}
			})
		})

		deviceConfigRow(c, "本地服务", func() {
			n.Row(c).FillWidth().Justify(n.End).AlignItems(n.Center).Gap(12).Children(func() {
				if ad.status.HubRunning {
					n.Row(c).AlignItems(n.Baseline).Gap(6).Children(func() {
						statusDot(c, "运行中", n.Font{Family: t.Font, Size: 12, Weight: 400}, t.Success, false)
						n.Text(c, "运行中").FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted)
					})
					act := "重启"
					if ad.busy {
						act = "重启中…"
					}
					if configurationAction(c.Key("restart-hub"), act).MarginEnd(-configurationHoverInset).Disabled(!state.Connected || ad.busy).Clicked() {
						v.restartArtideckHub(key, true)
					}
				} else {
					n.Text(c, "未启动").FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted)
					act := "启动"
					if ad.busy {
						act = "启动中…"
					}
					if configurationAction(c.Key("start-hub"), act).MarginEnd(-configurationHoverInset).Disabled(!state.Connected || ad.busy).Clicked() {
						v.restartArtideckHub(key, false)
					}
				}
			})
		})

		deviceConfigRow(c, "无头检查", func() {
			n.Row(c).FillWidth().Justify(n.End).AlignItems(n.Center).Gap(12).Children(func() {
				if ad.status.AgentBrowser {
					n.Text(c, "agent-browser 已就绪").FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted)
				} else {
					n.Text(c, "未安装 agent-browser").FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted)
					if configurationAction(c.Key("copy-browser-cmd"), "复制安装命令").MarginEnd(-configurationHoverInset).Clicked() {
						c.WriteClipboard("npm i -g agent-browser && agent-browser install")
						ad.notice = "已复制 agent-browser 安装命令"
					}
				}
			})
		})

		autoPub := ad.status.AutoPublish
		deviceConfigRow(c, "自动发布到 Cloud", func() {
			n.Row(c).FillWidth().Justify(n.End).AlignItems(n.Center).Children(func() {
				sw := confirmedConfigurationSwitch(c.Key("artideck-autopublish"), &autoPub, ad.status.AutoPublish).Label("自动发布到 Artideck Cloud").Disabled(!state.Connected || ad.busy)
				if sw.Changed() {
					v.setArtideckAutoPublish(key, autoPub)
				}
			})
		})

		if ad.notice != "" {
			n.Row(c).FillWidth().Padding(4, 0, 8).Children(func() {
				n.Text(c, ad.notice).FontSize(12).TextColor(t.TextMuted)
			})
		}

		n.Column(c).FillWidth().Padding(8, 0, 4).Children(func() {
			deviceDivider(c)
		})

		deviceDisclosure(c.Key("artideck-diag"), "隧道与诊断", &ad.diagOpen, func() {
			if ad.proxyPort > 0 && ad.status.HubPort > 0 {
				deviceMeta(c, "本机环回代理", fmt.Sprintf("127.0.0.1:%d → 127.0.0.1:%d", ad.proxyPort, ad.status.HubPort))
			} else if ad.status.HubPort > 0 {
				deviceMeta(c, "远端 Hub 端口", fmt.Sprintf("127.0.0.1:%d（打开产物时自动建隧道）", ad.status.HubPort))
			}
			if ad.status.CLIPath != "" {
				deviceMeta(c, "CLI 路径", ad.status.CLIPath)
			}
			if ad.status.NodeVersion != "" {
				deviceMeta(c, "Node.js", ad.status.NodeVersion)
			}
		})
	})
}

func (v *View) deviceArtideckUninstalled(c *n.Context, t *n.Theme, key string, state *app.DeviceState, ad *artideckDeviceState) {
	// Concise flat rows matching Shioji sibling tabs, with only 1 divider before status/log.
	n.Row(c.Key("artideck-uninstalled-head")).FillWidth().MinHeight(configurationRowHeight).PaddingY(6).Gap(16).AlignItems(n.Center).Children(func() {
		n.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			n.Text(c, "尚未安装 Artideck").FontSize(configurationLabelSize).FixedLineHeight(configurationTextLine)
			n.Text(c, "建议安装以开启端内画板、设计文档与验收能力，仅在本地运行。").FontSize(12).FixedLineHeight(18).TextColor(t.TextMuted)
		})
		btnLabel := "一键安装"
		if ad.installing {
			btnLabel = "安装中…"
		}
		if n.PrimaryButton(c.Key("install-artideck"), btnLabel).Height(configurationControlHeight).PaddingX(12).Radius(6).FontSize(12).Disabled(!state.Connected || ad.installing || (ad.loaded && ad.status.NodeVersion != "" && !ad.status.NodeOK)).Clicked() {
			v.installArtideck(key, false, nil)
		}
	})

	deviceConfigRow(c, "安装模式", func() {
		n.Row(c).FillWidth().Justify(n.End).AlignItems(n.Center).Children(func() {
			n.Column(c).Width(200).Children(func() {
				ad.mode = configurationTabs(c.Key("artideck-mode"), ad.mode, []configurationTabItem{
					{ID: "artifacts", Label: "仅 Artifacts"},
					{ID: "full", Label: "完整工作流"},
				}, configurationSegmented, ad.installing)
			})
		})
	})

	envSummary := app.ArtideckInstallEnvironment(ad.status, ad.loaded)
	configurationFormRow(c, "运行环境", configurationDeviceForm, func() {
		n.Text(c, envSummary).FillWidth().PaddingY(4).FontSize(12).FixedLineHeight(20).TextAlign(n.End).Selectable()
	}, true)

	if ad.installing || ad.notice != "" || ad.installLog != "" {
		n.Column(c).FillWidth().Padding(8, 0, 4).Children(func() {
			deviceDivider(c)
		})
		if ad.installing {
			n.Row(c).FillWidth().MinHeight(configurationRowHeight).AlignItems(n.Baseline).Gap(8).Children(func() {
				statusDot(c, "正在目标设备上安装", n.Font{Family: t.Font, Size: 12, Weight: 400}, t.Success, true)
				n.Text(c, "正在目标设备上安装 Artideck…").FontSize(12).TextColor(t.TextMuted)
			})
		} else if ad.notice != "" {
			n.Row(c).FillWidth().MinHeight(configurationRowHeight).AlignItems(n.Center).Children(func() {
				n.Text(c, ad.notice).FontSize(12).TextColor(t.TextMuted)
			})
		}
		if ad.installLog != "" {
			deviceDisclosure(c.Key("artideck-install-log"), "安装日志", &ad.logOpen, func() {
				n.Text(c, ad.installLog).FillWidth().FontSize(11).Font(v.Model.Preferences.CodeFont).TextColor(t.TextMuted).Selectable()
			})
		}
	}
}

type welcomeArtideckCarouselState struct {
	index       int
	lastAdvance time.Time
	initialized bool
}

// welcomeArtideck renders Welcome flow Step 3: official Artideck showcase
// image carousel, install mode selection, and one-click install / skip footer.
func (v *View) welcomeArtideck(c *n.Context, t *n.Theme, f *welcomeFlow) {
	ad := v.ensureArtideckFullStatusLoaded(f.key)
	v.welcomeHeading(c, t, "接入 Artideck 交互画板", f.key, false)
	n.Text(c, "让 Agent 把方案画出来，而不是堆成大段 Markdown。直接在端内点选、批注、共绘并验收，所有反馈自动回流会话。").
		FillWidth().FontSize(13).FixedLineHeight(20).TextColor(t.TextMuted).Margin(0, 0, 14)

	slides := []struct {
		id, short, title, desc string
	}{
		{id: "artboard", short: "画板", title: "Artboard · 方案并排点选", desc: "多个设计方案同屏对比并标出推荐项，点选或标点评论直达会话。"},
		{id: "document", short: "文档", title: "Document · 可改字的设计文档", desc: "行内问答与划词批注合一，人类改字与 Agent 编辑实时合并。"},
		{id: "whiteboard", short: "白板", title: "Whiteboard · 人机共绘白板", desc: "双方同画架构框图与连线，圈选草图提问，答复直接落在原位旁。"},
		{id: "html", short: "HTML", title: "HTML · 实时交互实验台", desc: "带真实滑杆与开关的单页调试台，Agent 改写页面仍保留你的参数值。"},
		{id: "slides", short: "演示", title: "Slides · 可演讲的幻灯片", desc: "支持全屏演示与演讲者备注模式，可手动微调任意一页或标评论。"},
		{id: "report", short: "报告", title: "Report · 实时脚本数据报告", desc: "在目标设备跑脚本生成真实图表与表格，支持一键刷新与针对数据点批注。"},
		{id: "storyboard", short: "分镜", title: "Storyboard · 多轨视频剪辑", desc: "按镜头规划配音与画面，在多轨时间线上剪辑并导出完整演示视频。"},
		{id: "verify", short: "验收", title: "Verify · 实机对照与裁决", desc: "设计基准与实机截图、命令输出证据并排核对，一键 Pass / Reject。"},
	}

	carouselBox := n.Column(c.Key("welcome-artideck-carousel")).FillWidth().Radius(10).
		Background(t.Surface).Border(1, t.Border).Clip().Margin(0, 0, 14)
	car := n.Local(carouselBox, "carousel-state", func() welcomeArtideckCarouselState {
		return welcomeArtideckCarouselState{}
	})
	if !car.initialized {
		car.initialized = true
		car.lastAdvance = c.Now()
	}

	// Auto-advance every 4.5s unless hovered or Reduce Motion is enabled.
	hovered := carouselBox.Hovered()
	if !c.Preferences().ReduceMotion && !hovered {
		const interval = 4500 * time.Millisecond
		elapsed := c.Now().Sub(car.lastAdvance)
		if elapsed >= interval {
			car.index = (car.index + 1) % len(slides)
			car.lastAdvance = c.Now()
			c.After(interval)
		} else {
			c.After(interval - elapsed)
		}
	}

	active := slides[car.index]
	imgSurface := n.Hex("#f7f7f7")
	if t.Dark {
		imgSurface = n.Hex("#141414")
	}

	carouselBox.Children(func() {
		// Top image stage with smooth horizontal slide transition (260ms EaseOut).
		n.Box(c.Key("carousel-stage")).FillWidth().Height(220).Background(imgSurface).Clip().Children(func() {
			configurationTabPanel(c.Key("carousel-panel"), active.id, car.index, configurationPanelFill, func() {
				if img := assets.ArtideckShowcaseImage(active.id, t.Dark); img != nil {
					n.Image(c.Key("slide-img:"+active.id), img).Fill().Fit(n.Contain)
				}
			}, false)

			// Subtle prev / next overlay buttons.
			prevBtn := control(c.Key("carousel-prev"), 14).Absolute().Left(10).Top(96).Size(28, 28).Radius(14).
				Background(t.Background.Alpha(.88)).Border(1, t.Border).AlignItems(n.Center).Justify(n.Center).Label("上一张")
			prevBtn.Children(func() {
				n.Icon(c, deviceBackIcon).Size(13, 13).TextColor(t.Text).Role(n.RoleNone)
			})
			if prevBtn.Clicked() {
				car.index = (car.index + len(slides) - 1) % len(slides)
				car.lastAdvance = c.Now().Add(4 * time.Second)
			}

			nextBtn := control(c.Key("carousel-next"), 14).Absolute().Right(10).Top(96).Size(28, 28).Radius(14).
				Background(t.Background.Alpha(.88)).Border(1, t.Border).AlignItems(n.Center).Justify(n.Center).Label("下一张")
			nextBtn.Children(func() {
				n.Icon(c, disclosureRight).Size(13, 13).TextColor(t.Text).Role(n.RoleNone)
			})
			if nextBtn.Clicked() {
				car.index = (car.index + 1) % len(slides)
				car.lastAdvance = c.Now().Add(4 * time.Second)
			}
		})

		// Caption + 8-component selector strip below image.
		n.Column(c.Key("carousel-caption")).FillWidth().Padding(10, 14, 10).Gap(8).
			BorderWidth(1, 0, 0, 0).BorderColor(t.Border).Children(func() {
			n.Row(c).FillWidth().AlignItems(n.Baseline).Justify(n.SpaceBetween).Gap(8).Children(func() {
				n.Text(c.Key("slide-title"), active.title).FontSize(12).FontWeight(500).FixedLineHeight(18).SingleLine().
					ContentTransition(n.ContentTransition{Animation: animationPointer(c, 160*time.Millisecond)})
				n.Text(c.Key("slide-counter"), fmt.Sprintf("%d / %d", car.index+1, len(slides))).FontSize(11).FixedLineHeight(16).TextColor(t.TextMuted).Shrink(0)
			})
			n.Text(c.Key("slide-desc"), active.desc).FontSize(11).FixedLineHeight(16).TextColor(t.TextMuted).SingleLine().Ellipsis("…").
				ContentTransition(n.ContentTransition{Animation: animationPointer(c, 160*time.Millisecond)})
			n.Row(c.Key("carousel-dots")).FillWidth().Gap(4).AlignItems(n.Center).Justify(n.SpaceBetween).Children(func() {
				for i, sl := range slides {
					i, sl := i, sl
					btn := control(c.Key("dot:"+sl.id), 5).Height(22).Grow(1).AlignItems(n.Center).Justify(n.Center).Label("查看 " + sl.short).TextColor(t.TextMuted)
					if i == car.index {
						btn.Background(t.SurfacePressed).TextColor(t.Text)
					}
					btn.Children(func() {
						n.Text(c, sl.short).FontSize(11).FixedLineHeight(16).SingleLine()
					})
					if btn.Clicked() {
						car.index = i
						car.lastAdvance = c.Now().Add(4 * time.Second)
					}
				}
			})
		})
	})

	if ad.error != "" {
		action := ""
		var onAction func()
		if !ad.fullLoaded && !ad.loading {
			action = "重新检测"
			onAction = func() { v.refreshArtideckStatus(f.key) }
		}
		n.Column(c).FillWidth().Padding(0, 0, 10).Children(func() {
			configurationInlineError(c.Key("welcome-artideck-error"), "", ad.error, action, onAction)
		})
	}

	// Clean divider-free flat rows matching Settings/Device rhythm.
	if !ad.status.Installed {
		n.Row(c.Key("welcome-artideck-mode")).FillWidth().MinHeight(configurationRowHeight).AlignItems(n.Center).Justify(n.SpaceBetween).Children(func() {
			n.Text(c, "安装模式").FontSize(configurationLabelSize).FixedLineHeight(configurationTextLine)
			n.Column(c).Width(200).Children(func() {
				ad.mode = configurationTabs(c.Key("welcome-mode-tabs"), ad.mode, []configurationTabItem{
					{ID: "artifacts", Label: "仅 Artifacts"},
					{ID: "full", Label: "完整工作流"},
				}, configurationSegmented, ad.installing)
			})
		})
	}

	envText := "正在检测环境…"
	if ad.fullLoaded {
		if ad.status.Installed {
			ver := ad.status.CLIVersion
			if ver != "" && !strings.HasPrefix(ver, "v") {
				ver = "v" + ver
			}
			envText = "已安装 Artideck " + ver + " · 仅本地运行"
		} else if ad.status.NodeVersion != "" {
			envText = "Node.js " + ad.status.NodeVersion + " · 仅本地运行，关闭自动上云"
		} else {
			envText = "未检测到 Node.js（需要 ≥ 20.12），可跳过后手动安装"
		}
	} else if ad.error != "" {
		envText = "环境检测失败，可重新检测或稍后安装"
	}
	n.Row(c.Key("welcome-artideck-env")).FillWidth().MinHeight(36).AlignItems(n.Center).Justify(n.SpaceBetween).Children(func() {
		n.Text(c, "接入环境").FontSize(configurationLabelSize).FixedLineHeight(configurationTextLine)
		n.Text(c, envText).FontSize(12).FixedLineHeight(20).TextColor(t.TextMuted)
	})

	// Unified bottom footer with ONE primary button.
	renderFooter := func() {
		n.Row(c.Key("welcome-artideck-footer")).FillWidth().MinHeight(32).Margin(configurationSectionGap, 0, 0).Justify(n.SpaceBetween).AlignItems(n.Center).Children(func() {
			if configurationAction(c.Key("back"), "上一步").MarginStart(-8).Disabled(ad.installing).Clicked() {
				v.welcomeStep(welcomeAgents, -1)
			}
			n.Row(c).Gap(10).AlignItems(n.Center).Children(func() {
				if !ad.status.Installed {
					if configurationAction(c.Key("skip"), "稍后安装").Disabled(ad.installing).Clicked() {
						v.welcomeStep(welcomeWorkspace, 1)
					}
					primaryLabel := "一键安装并继续"
					if ad.installing {
						primaryLabel = "正在安装…"
					}
					disabled := ad.installing || (ad.fullLoaded && !ad.status.NodeOK)
					if n.PrimaryButton(c.Key("install-continue"), primaryLabel).Height(32).PaddingX(14).Radius(6).FontSize(13).Disabled(disabled).Clicked() {
						v.installArtideck(f.key, false, func() {
							if v.welcome == f && f.step == welcomeArtideck {
								v.welcomeStep(welcomeWorkspace, 1)
							}
						})
					}
				} else {
					if n.PrimaryButton(c.Key("next"), "下一步").Height(32).PaddingX(14).Radius(6).FontSize(13).Clicked() {
						v.welcomeStep(welcomeWorkspace, 1)
					}
				}
			})
		})
	}
	if f.collectFooter {
		f.footer = renderFooter
	} else {
		renderFooter()
	}
}

// Keep time imported if used for animations.
var _ = time.Millisecond
