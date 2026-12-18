package ui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/protocol"
	"shioji/internal/ui/assets"
)

var (
	artideckTabIcon          = svg("M3.5 3.5h5v5h-5zM11.5 3.5h5v5h-5zM3.5 11.5h5v5h-5zM11.5 11.5h5v5h-5z")
	artideckDocIcon          = svg("M5 3h7l4 4v10H5zM12 3v4h4M8 10h6M8 13.5h4")
	artideckWhiteboardIcon   = svg("M3 4h14v10H3zM7 18l3-4 3 4M6.5 8.5h3v2.5h-3zM11.5 9.5h2.5")
	artideckVerifyIcon       = svg("M10 2.5l6 2.5v4.5c0 3.7-2.6 6.8-6 8-3.4-1.2-6-4.3-6-8V5zM7.5 10l1.8 1.8 3.5-3.6")
	artideckOpenExternalIcon = svg("M11 3h5.75v6M16.75 3 9 10.75M8.25 4.25h-4a1 1 0 0 0-1 1V16a1 1 0 0 0 1 1h10.5a1 1 0 0 0 1-1v-4")
)

type artideckDeviceState struct {
	rev        *n.Signal[uint64]
	modeSig    *n.Signal[string]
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

func (st *artideckDeviceState) signal() *n.Signal[uint64] {
	if st.rev == nil {
		st.rev = n.NewSignal(uint64(0))
	}
	return st.rev
}

func (st *artideckDeviceState) modeSignal() *n.Signal[string] {
	if st.modeSig == nil {
		if st.mode == "" {
			st.mode = "artifacts"
		}
		st.modeSig = n.NewSignal(st.mode)
	}
	return st.modeSig
}

func (st *artideckDeviceState) bump() {
	if st.modeSig != nil && st.mode != "" && st.modeSig.Peek() != st.mode {
		st.modeSig.Set(st.mode)
	}
	sig := st.signal()
	sig.Set(sig.Peek() + 1)
}

func (v *View) bumpArtideckDevice(st *artideckDeviceState) {
	if st != nil {
		st.bump()
	}
	root := v.splitRoot()
	root.bump(root.signals().artideckRev, root.signals().devicesRev, root.signals().welcomeRev)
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
	v.bumpArtideckDevice(st)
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
				v.bumpArtideckDevice(st)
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
			v.bumpArtideckDevice(st)
		},
	}) {
		st.loading = false
		v.bumpArtideckDevice(st)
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
	v.bumpArtideckDevice(st)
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
				v.bumpArtideckDevice(st)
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
			v.bumpArtideckDevice(st)
			if onDone != nil {
				onDone()
			}
		},
	}) {
		st.installing = false
		st.error = "设备操作繁忙，请重试"
		v.bumpArtideckDevice(st)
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
	v.bumpArtideckDevice(st)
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
				v.bumpArtideckDevice(st)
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
			v.bumpArtideckDevice(st)
		},
	}) {
		st.busy = false
		st.error = "设备操作繁忙，请重试"
		v.bumpArtideckDevice(st)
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
	v.bumpArtideckDevice(st)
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
				v.bumpArtideckDevice(st)
				return
			}
			var res protocol.ArtideckStatus
			if json.Unmarshal(body, &res) == nil {
				st.loaded = true
				st.fullLoaded = true
				st.status = res
			}
			v.bumpArtideckDevice(st)
		},
	}) {
		st.busy = false
		v.bumpArtideckDevice(st)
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
func (v *View) deviceArtideckTabAction(key string, state *app.DeviceState) {
	c := n.Current()
	ad := v.ensureArtideckFullStatusLoaded(key)
	n.Dynamic(func() {
		ad.signal().Get()
		if ad.status.Installed || !ad.fullLoaded {
			label := "重新检测"
			if ad.loading {
				label = "检测中…"
			}
			deviceTabAction(label).Key("artideck-redetect").Disabled(!state.Connected || ad.loading || ad.installing).OnClick(func() {
				v.refreshArtideckStatus(key)
			})
			return
		}
		deviceTabAction("复制命令").Key("artideck-copy-cmd").Disabled(ad.status.InstallTargets == nil).OnClick(func() {
			c.WriteClipboard(artideckInstallCommand(ad.mode, ad.status.InstallTargets))
			ad.notice = "已复制安装命令"
			v.bumpArtideckDevice(ad)
		})
	})
}

// deviceArtideck renders the Device Details -> Artideck tab with the same
// flat 40-DIP row rhythm and minimal dividers used across sibling tabs.
func (v *View) deviceArtideck(t *n.Theme, key string, state *app.DeviceState) {
	c := n.Current()
	ad := v.ensureArtideckFullStatusLoaded(key)
	n.Column().Key("device-artideck:"+key).Style(s.Width(s.Fill), s.Gap(0)).Label("设备 Artideck 设置").Children(func() {
		if key == "local" {
			v.artideckEngineRow()
		}
		n.Dynamic(func() {
			ad.signal().Get()
			if ad.error != "" {
				var trailing func()
				if !ad.fullLoaded && state.Connected && !ad.loading {
					trailing = func() {
						configurationAction("重新检测").OnClick(func() {
							v.refreshArtideckStatus(key)
						})
					}
				}
				n.Column().Style(s.Width(s.Fill), s.Padding(0, 0, 12)).Children(func() {
					configurationInlineError("", ad.error, "", trailing)
				})
			}

			if ad.loading && !ad.fullLoaded {
				n.Row().Style(s.Width(s.Fill), s.MinHeight(configurationRowHeight), s.Align(s.Center)).Children(func() {
					n.Text("正在检测 Artideck 状态…").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				})
				return
			}

			if !ad.fullLoaded {
				return
			}

			if !ad.status.Installed {
				v.deviceArtideckUninstalled(t, key, state, ad)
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
			deviceConfigRow("版本", func() {
				n.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Align(s.Center), s.Gap(12)).Children(func() {
					n.Text(versionText).Style(s.FontSize(12), s.FixedLineHeight(20)).Selectable()
					act := "检查更新"
					if ad.installing {
						act = "更新中…"
					}
					configurationAction(act).Key("artideck-update").Style(s.MarginEnd(-configurationHoverInset)).Disabled(!state.Connected || ad.installing || ad.busy).OnClick(func() {
						v.installArtideck(key, true, nil)
					})
				})
			})

			deviceConfigRow("本地服务", func() {
				n.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Align(s.Center), s.Gap(12)).Children(func() {
					if ad.status.HubRunning {
						n.Row().Style(s.Align(s.Baseline), s.Gap(6)).Children(func() {
							statusDot("运行中", n.Font{Family: t.Font, Size: 12, Weight: 400}, s.Palette.Success, false)
							n.Text("运行中").Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
						})
						act := "重启"
						if ad.busy {
							act = "重启中…"
						}
						configurationAction(act).Key("artideck-restart").Style(s.MarginEnd(-configurationHoverInset)).Disabled(!state.Connected || ad.busy).OnClick(func() {
							v.restartArtideckHub(key, true)
						})
					} else {
						n.Text("未启动").Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
						act := "启动"
						if ad.busy {
							act = "启动中…"
						}
						configurationAction(act).Key("artideck-start").Style(s.MarginEnd(-configurationHoverInset)).Disabled(!state.Connected || ad.busy).OnClick(func() {
							v.restartArtideckHub(key, false)
						})
					}
				})
			})

			deviceConfigRow("无头检查", func() {
				n.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Align(s.Center), s.Gap(12)).Children(func() {
					if ad.status.AgentBrowser {
						n.Text("agent-browser 已就绪").Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
					} else {
						n.Text("未安装 agent-browser").Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
						configurationAction("复制安装命令").Key("artideck-copy-ab").Style(s.MarginEnd(-configurationHoverInset)).OnClick(func() {
							c.WriteClipboard("npm i -g agent-browser && agent-browser install")
							ad.notice = "已复制 agent-browser 安装命令"
							v.bumpArtideckDevice(ad)
						})
					}
				})
			})

			autoPubSig := n.NewSignal(ad.status.AutoPublish)
			deviceConfigRow("自动发布到 Cloud", func() {
				n.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Align(s.Center)).Children(func() {
					sw := confirmedConfigurationSwitch(autoPubSig, func() bool {
						ad.signal().Get()
						return ad.status.AutoPublish
					}).Key("artideck-auto-publish").Label("自动发布到 Artideck Cloud").Disabled(!state.Connected || ad.busy)
					sw.OnChange(func() {
						v.setArtideckAutoPublish(key, autoPubSig.Peek())
					})
				})
			})

			if ad.notice != "" {
				n.Row().Style(s.Width(s.Fill), s.Padding(4, 0, 8)).Children(func() {
					n.Text(ad.notice).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				})
			}

			n.Column().Style(s.Width(s.Fill), s.Padding(8, 0, 4)).Children(func() {
				deviceDivider()
			})

			deviceDisclosure("隧道与诊断", &ad.diagOpen, func() {
				if ad.proxyPort > 0 && ad.status.HubPort > 0 {
					deviceMeta("本机环回代理", fmt.Sprintf("127.0.0.1:%d → 127.0.0.1:%d", ad.proxyPort, ad.status.HubPort))
				} else if ad.status.HubPort > 0 {
					deviceMeta("远端 Hub 端口", fmt.Sprintf("127.0.0.1:%d（打开产物时自动建隧道）", ad.status.HubPort))
				}
				if ad.status.CLIPath != "" {
					deviceMeta("CLI 路径", ad.status.CLIPath)
				}
				if ad.status.NodeVersion != "" {
					deviceMeta("Node.js", ad.status.NodeVersion)
				}
			})
		})
	})
}

func (v *View) deviceArtideckUninstalled(t *n.Theme, key string, state *app.DeviceState, ad *artideckDeviceState) {
	// Concise flat rows matching Shioji sibling tabs, with only 1 divider before status/log.
	n.Row().Key("artideck-uninstalled-head").Style(s.Width(s.Fill), s.MinHeight(configurationRowHeight), s.Padding(6, 0, 6, 0), s.Gap(16), s.Align(s.Center)).Children(func() {
		n.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			n.Text("尚未安装 Artideck").Style(s.FontSize(configurationLabelSize), s.FixedLineHeight(configurationTextLine))
			n.Text("建议安装以开启端内画板、设计文档与验收能力，仅在本地运行。").Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
		})
		btnLabel := "一键安装"
		if ad.installing {
			btnLabel = "安装中…"
		}
		n.PrimaryButton(btnLabel).Key("install-artideck").Style(s.Height(configurationControlHeight), s.Padding(0, 12, 0, 12), s.Radius(6), s.FontSize(12)).Disabled(!state.Connected || ad.installing || (ad.loaded && ad.status.NodeVersion != "" && !ad.status.NodeOK)).OnClick(func() {
			v.installArtideck(key, false, nil)
		})
	})

	modeSig := ad.modeSignal()
	n.Watch(modeSig.Get, func(mode, _ string) {
		ad.mode = mode
	})
	deviceConfigRow("安装模式", func() {
		n.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Align(s.Center)).Children(func() {
			n.Column().Style(s.Width(200)).Children(func() {
				configurationTabs(modeSig, []configurationTabItem{
					{ID: "artifacts", Label: "仅 Artifacts"},
					{ID: "full", Label: "完整工作流"},
				}, configurationSegmented, ad.installing)
			})
		})
	})

	envSummary := app.ArtideckInstallEnvironment(ad.status, ad.loaded)
	configurationFormRow("运行环境", configurationDeviceForm, func() {
		n.Text(envSummary).Style(s.Width(s.Fill), s.Padding(4, 0, 4, 0), s.FontSize(12), s.FixedLineHeight(20), s.TextAlign(s.End)).Selectable()
	}, true)

	if ad.installing || ad.notice != "" || ad.installLog != "" {
		n.Column().Style(s.Width(s.Fill), s.Padding(8, 0, 4)).Children(func() {
			deviceDivider()
		})
		if ad.installing {
			n.Row().Style(s.Width(s.Fill), s.MinHeight(configurationRowHeight), s.Align(s.Baseline), s.Gap(8)).Children(func() {
				statusDot("正在目标设备上安装", n.Font{Family: t.Font, Size: 12, Weight: 400}, s.Palette.Success, true)
				n.Text("正在目标设备上安装 Artideck…").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
		} else if ad.notice != "" {
			n.Row().Style(s.Width(s.Fill), s.MinHeight(configurationRowHeight), s.Align(s.Center)).Children(func() {
				n.Text(ad.notice).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
		}
		if ad.installLog != "" {
			deviceDisclosure("安装日志", &ad.logOpen, func() {
				n.Text(ad.installLog).Style(s.Width(s.Fill), s.FontSize(11), s.Font(v.Model.Preferences.CodeFont), s.TextColor(s.Palette.TextMuted)).Selectable()
			})
		}
	}
}

var (
	colorArtideckCarouselBg  = s.LightDark(s.Hex("#f7f7f7"), s.Hex("#141414"))
	colorArtideckCarouselBtn = s.LightDark(s.Hex("#ffffff").Alpha(.88), s.Hex("#1a1a1a").Alpha(.88))
)

// welcomeArtideck renders Welcome flow Step 3: official Artideck showcase
// image carousel, install mode selection, and one-click install / skip footer.
func (v *View) welcomeArtideck(t *n.Theme, f *welcomeFlow) {
	c := n.Current()
	ad := v.ensureArtideckFullStatusLoaded(f.key)
	v.welcomeHeading(t, "接入 Artideck 交互画板", f.key, false)
	n.Text("让 Agent 把方案画出来，而不是堆成大段 Markdown。直接在端内点选、批注、共绘并验收，所有反馈自动回流会话。").
		Style(s.Width(s.Fill), s.FontSize(13), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), s.Margin(0, 0, 14))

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

	idxSig := n.NewSignal(0)
	hoveredSig := n.NewSignal(false)
	var cancelAuto func()
	var scheduleAuto func(delay time.Duration)
	scheduleAuto = func(delay time.Duration) {
		if cancelAuto != nil {
			cancelAuto()
			cancelAuto = nil
		}
		if c.Preferences().ReduceMotion {
			return
		}
		cancelAuto = c.After(delay, func() {
			if !hoveredSig.Peek() && !c.Preferences().ReduceMotion {
				idxSig.Set((idxSig.Peek() + 1) % len(slides))
			}
			scheduleAuto(4500 * time.Millisecond)
		})
	}
	scheduleAuto(4500 * time.Millisecond)
	n.OnCleanup(func() {
		if cancelAuto != nil {
			cancelAuto()
		}
	})

	carouselBox := n.Column().Key("welcome-artideck-carousel").Style(
		s.Width(s.Fill), s.Radius(10), s.Background(s.Palette.Surface),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Overflow(s.Clip), s.Margin(0, 0, 14),
	).OnHover(func(in bool) {
		hoveredSig.Set(in)
	})

	carouselBox.Children(func() {
		// Top image stage with smooth horizontal slide transition (260ms EaseOut).
		n.Box().Key("carousel-stage").Style(s.Width(s.Fill), s.Height(220), s.Background(colorArtideckCarouselBg), s.Overflow(s.Clip)).Children(func() {
			configurationTabPanel(func() (string, int) {
				idx := idxSig.Get()
				return slides[idx].id, idx
			}, configurationPanelFill, func(slideID string) {
				n.Show(func() bool {
					return assets.ArtideckShowcaseImage(slideID, c.Theme().Dark) != nil
				}, func() {
					n.Image(func() n.ImageSource {
						return assets.ArtideckShowcaseImage(slideID, c.Theme().Dark)
					}).Fit(n.Contain).Key("slide-img:" + slideID).Style(s.Width(s.Fill), s.Height(s.Fill))
				})
			}, false)

			// Subtle prev / next overlay buttons.
			prevBtn := control(14).Key("carousel-prev").Style(
				s.Position(s.Absolute), s.Left(10), s.Top(96), s.Width(28), s.Height(28), s.Radius(14),
				s.Background(colorArtideckCarouselBtn), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
				s.Align(s.Center), s.Justify(s.Center),
			).Label("上一张")
			prevBtn.Children(func() {
				n.Icon(deviceBackIcon).Style(s.Width(toolbarIconSize), s.Height(toolbarIconSize), s.TextColor(s.Palette.Text)).Role(n.RoleNone)
			})
			prevBtn.OnClick(func() {
				idxSig.Set((idxSig.Peek() + len(slides) - 1) % len(slides))
				scheduleAuto(8500 * time.Millisecond)
			})

			nextBtn := control(14).Key("carousel-next").Style(
				s.Position(s.Absolute), s.Right(10), s.Top(96), s.Width(28), s.Height(28), s.Radius(14),
				s.Background(colorArtideckCarouselBtn), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
				s.Align(s.Center), s.Justify(s.Center),
			).Label("下一张")
			nextBtn.Children(func() {
				n.Icon(disclosureRight).Style(s.Width(toolbarIconSize), s.Height(toolbarIconSize), s.TextColor(s.Palette.Text)).Role(n.RoleNone)
			})
			nextBtn.OnClick(func() {
				idxSig.Set((idxSig.Peek() + 1) % len(slides))
				scheduleAuto(8500 * time.Millisecond)
			})
		})

		// Caption + 8-component selector strip below image.
		n.Column().Key("carousel-caption").Style(
			s.Width(s.Fill), s.Gap(8), s.BorderColor(s.Palette.Border), s.BorderWidth(1, 0, 0, 0), s.Padding(10, 14, 10),
		).Children(func() {
			n.Row().Style(s.Width(s.Fill), s.Align(s.Baseline), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
				n.Text(func() string { return slides[idxSig.Get()].title }).Key("slide-title").Style(s.FontSize(12), s.FontWeight(500), s.FixedLineHeight(18), s.SingleLine(true)).
					ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
				n.Text(func() string { return fmt.Sprintf("%d / %d", idxSig.Get()+1, len(slides)) }).Key("slide-counter").Style(s.FontSize(11), s.FixedLineHeight(16), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
			})
			n.Text(func() string { return slides[idxSig.Get()].desc }).Key("slide-desc").Style(s.FontSize(11), s.FixedLineHeight(16), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…")).
				ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
			n.Row().Key("carousel-dots").Style(s.Width(s.Fill), s.Gap(4), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				for i, sl := range slides {
					i, sl := i, sl
					btn := control(5).Key("carousel-dot:"+sl.id).Style(
						s.Height(22), s.Grow(1), s.Align(s.Center), s.Justify(s.Center),
						s.TextColor(s.Palette.TextMuted),
						s.Dynamic(func() s.Attr {
							if idxSig.Get() == i {
								return s.Of(s.Background(s.Palette.SurfacePressed), s.TextColor(s.Palette.Text))
							}
							return s.Of()
						}),
					).Label("查看 " + sl.short)
					btn.Children(func() {
						n.Text(sl.short).Style(s.FontSize(11), s.FixedLineHeight(16), s.SingleLine(true))
					})
					btn.OnClick(func() {
						idxSig.Set(i)
						scheduleAuto(8500 * time.Millisecond)
					})
				}
			})
		})
	})

	n.Dynamic(func() {
		ad.signal().Get()
		if ad.error != "" {
			var trailing func()
			if !ad.fullLoaded && !ad.loading {
				trailing = func() {
					configurationAction("重新检测").OnClick(func() {
						v.refreshArtideckStatus(f.key)
					})
				}
			}
			n.Column().Style(s.Width(s.Fill), s.Padding(0, 0, 10)).Children(func() {
				configurationInlineError("", ad.error, "", trailing)
			})
		}

		if !ad.status.Installed {
			modeSig := ad.modeSignal()
			n.Watch(modeSig.Get, func(mode, _ string) { ad.mode = mode })
			n.Row().Key("welcome-artideck-mode").Style(s.Width(s.Fill), s.MinHeight(configurationRowHeight), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				n.Text("安装模式").Style(s.FontSize(configurationLabelSize), s.FixedLineHeight(configurationTextLine))
				n.Column().Style(s.Width(200)).Children(func() {
					configurationTabs(modeSig, []configurationTabItem{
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
		n.Row().Key("welcome-artideck-env").Style(s.Width(s.Fill), s.MinHeight(36), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			n.Text("接入环境").Style(s.FontSize(configurationLabelSize), s.FixedLineHeight(configurationTextLine))
			n.Text(envText).Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
		})
	})

	// Unified bottom footer with ONE primary button.
	renderFooter := func() {
		n.Row().Key("welcome-artideck-footer").Style(s.Width(s.Fill), s.MinHeight(32), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Margin(configurationSectionGap, 0, 0)).Children(func() {
			configurationAction("上一步").Style(s.MarginStart(-8)).Disabled(func() bool {
				ad.signal().Get()
				return ad.installing
			}).OnClick(func() {
				v.welcomeStep(welcomeAgents, -1)
				v.Sync()
			})
			n.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
				n.Dynamic(func() {
					ad.signal().Get()
					if !ad.status.Installed {
						configurationAction("稍后安装").Disabled(ad.installing).OnClick(func() {
							v.welcomeStep(welcomeWorkspace, 1)
							v.Sync()
						})
						primaryLabel := "一键安装并继续"
						if ad.installing {
							primaryLabel = "正在安装…"
						}
						disabled := ad.installing || (ad.fullLoaded && !ad.status.NodeOK)
						n.PrimaryButton(primaryLabel).Key("install-continue").Style(s.Height(32), s.Padding(0, 14, 0, 14), s.Radius(6), s.FontSize(13)).Disabled(disabled).OnClick(func() {
							v.installArtideck(f.key, false, func() {
								if v.welcome == f && f.step == welcomeArtideck {
									v.welcomeStep(welcomeWorkspace, 1)
									v.Sync()
								}
							})
						})
					} else {
						n.PrimaryButton("下一步").Key("next").Style(s.Height(32), s.Padding(0, 14, 0, 14), s.Radius(6), s.FontSize(13)).OnClick(func() {
							v.welcomeStep(welcomeWorkspace, 1)
							v.Sync()
						})
					}
				})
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
