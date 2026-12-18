package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/appupdate"
	"shioji/internal/chromium"
)

// One renderer belongs to the controlling Mac, independent of the selected
// connection, worker status and Artideck CLI installation.
type artideckEngineUI struct {
	rev       *n.Signal[int]
	version   string
	available *appupdate.EngineUpdate
	cancel    context.CancelFunc
	progress  string
	failure   string
	notice    string
	pending   bool
	fallback  bool
}

func (v *View) engineState() *artideckEngineUI {
	root := v.splitRoot()
	if root.artideckEngine == nil {
		root.artideckEngine = &artideckEngineUI{rev: n.NewSignal(0), version: chromium.Version, fallback: chromium.StartupError != nil}
	}
	return root.artideckEngine
}
func (st *artideckEngineUI) bump() { st.rev.Set(st.rev.Peek() + 1) }

// A mounted or retained board is already the resident renderer. Only
// prepare a blank one when the Mac has no Chromium board yet.
func (v *View) syncArtideckResidency() {
	root := v.splitRoot()
	stage := root.artideckRendererStage
	resident := !root.Model.Preferences.ChromiumOnDemand
	if stage != nil && stage.chromium != nil {
		if !resident && !stage.stageActive {
			root.closeArtideckWebView()
		}
		return
	}
	chromium.SetStandby(resident && chromium.Available() && !root.engineState().fallback)
}

func (v *View) watchEngine(ctx context.Context) {
	if chromium.Version == "" || !mygo.ComponentUpdatesEnabled() {
		return
	}
	v.changeEngine("auto")
	go func() {
		tick := time.NewTicker(24 * time.Hour)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				v.post(func() {
					if ctx.Err() == nil {
						v.changeEngine("auto")
					}
				})
			}
		}
	}()
}

func (v *View) changeEngine(action string) {
	st := v.engineState()
	if st.pending || st.cancel != nil || (action == "auto" && !updater.AutomaticChecks()) {
		return
	}
	parent := v.notificationContext
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	st.cancel = cancel
	st.failure, st.notice = "", ""
	check := action == "check" || action == "auto"
	st.progress = "正在检查…"
	if !check {
		st.progress = "准备下载…"
		if action == "remove" {
			st.progress = "正在卸载…"
		}
	}
	st.bump()
	// Install the exact version shown when the user clicked Update.
	candidate := st.available
	go func() {
		defer cancel()
		var err error
		if action == "remove" {
			err = chromium.Uninstall()
		} else if action != "update" || candidate == nil {
			candidate, err = appupdate.CheckEngine(ctx)
		}
		if err == nil && !check && action != "remove" && candidate != nil {
			last := -1
			err = candidate.Install(ctx, func(done, total int64) {
				if total <= 0 {
					return
				}
				percent := int(done * 100 / total)
				if percent == last {
					return
				}
				last = percent
				v.post(func() {
					if st.cancel == nil {
						return
					}
					st.progress = fmt.Sprintf("下载中 %d%%", percent)
					if percent >= 100 {
						st.progress = "正在验证…"
					}
					st.bump()
				})
			})
		}
		canceled := ctx.Err() != nil
		v.post(func() {
			st.progress = ""
			st.cancel = nil
			switch {
			case err != nil:
				if !canceled && action != "auto" {
					st.failure = err.Error()
				}
			case check || (candidate == nil && action != "remove"):
				st.available = candidate
				if candidate == nil && action != "auto" {
					st.notice = "已是最新版本"
				}
			default:
				st.pending = true
				st.available = nil
			}
			st.bump()
		})
	}()
}

func (v *View) artideckEngineRow() {
	root := v.splitRoot()
	st := root.engineState()
	n.Dynamic(func() {
		st.rev.Get()
		deviceConfigRow("画板渲染引擎", func() {
			n.Row().Key("artideck-engine").Style(s.Width(s.Fill), s.Justify(s.End), s.Align(s.Center), s.Gap(8)).Children(func() {
				text := func(label string) {
					n.Text(label).Style(s.FontSize(configurationValueSize), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
				}
				act := func(label, action string) {
					configurationAction(label).Style(s.MarginEnd(-configurationHoverInset)).Key("artideck-engine-" + action).OnClick(func() { root.changeEngine(action) })
				}
				switch {
				case st.pending:
					text("重启后生效")
					configurationAction("重启 Shioji").Key("artideck-engine-relaunch").OnClick(func() { mygo.App.Relaunch() })
				case st.progress != "":
					text(st.progress)
					configurationAction("取消").Key("artideck-engine-cancel").OnClick(func() {
						if st.cancel != nil {
							st.cancel()
						}
					})
				case st.version == "":
					text("系统 WebView")
					act("安装 Chromium", "install")
				default:
					label, full := "Chromium "+st.version, "Chromium "+st.version
					if st.available != nil {
						full += " → " + st.available.Version
						from, _, _ := strings.Cut(st.version, ".")
						to, _, _ := strings.Cut(st.available.Version, ".")
						if from == to {
							label = "Chromium " + st.available.Version
						} else {
							label = "Chromium " + from + " → " + to
						}
					}
					n.Text(label).Style(s.FontSize(configurationValueSize), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…")).Tooltip(full)
					if st.available != nil {
						act("更新", "update")
					} else {
						act("检查更新", "check")
					}
					act("卸载", "remove")
				}
			})
		})
		if st.failure != "" {
			configurationInlineError("", st.failure, "", nil)
		} else if st.fallback && !st.pending {
			configurationInlineError("", "Chromium 不可用，正在使用系统 WebView。", "", nil)
		} else if st.notice != "" {
			n.Text(st.notice).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		}
		if st.version != "" {
			deviceConfigRow("允许引擎常驻", func() {
				n.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Align(s.Center), s.Gap(12)).Children(func() {
					n.Text("随 Shioji 启动").Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
					on := n.NewSignal(!root.Model.Preferences.ChromiumOnDemand)
					configurationSwitch(on).Key("artideck-engine-resident").Label("允许引擎常驻开关").OnChange(func() {
						root.Model.Preferences.ChromiumOnDemand = !on.Peek()
						root.queueState()
						root.syncArtideckResidency()
					})
				})
			})
		}
	})
}
