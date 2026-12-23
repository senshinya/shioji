//go:build ios || android

package main

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func (a *mobileApp) settingsView() {
	a.capturePost()
	sig := a.signals()
	version := mygo.App.Version()
	if version == "" {
		version = "开发版"
	}
	root := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(mobilePalette.canvas))
	scroll := ui.NewScrollState()
	querySig := a.stringSignal("settings-query", &a.settingsQuery)
	resetScroll := func() {
		scroll.ScrollTo(0, 0, ui.Animation{})
	}
	root.Children(func() {
		mobilePageContent(0).Style(s.NoShrink(true)).Children(func() {
			mobileSearchField(ui.Row().Key("settings-search"), querySig, "搜索设置", "搜索设置", func() {
				ui.Show(func() bool { return querySig.Get() != "" }, func() {
					iconButton("清除设置搜索", closeSymbol, 13, func() {
						a.settingsQuery = ""
						querySig.Set("")
						resetScroll()
					}).Key("clear-settings-search").KeepFocus().Style(s.Margin(0, -9, 0, 0))
				})
			}).OnChange(func() {
				a.settingsQuery = querySig.Peek()
				resetScroll()
			})
		})
		mobilePageBody(func() {
			ui.Dynamic(func() {
				sig.settingsRev.Get()
				q := querySig.Get()
				if query := strings.Fields(strings.ToLower(q)); len(query) != 0 {
					a.settingsResults(query, version)
					return
				}
				mobileSection("偏好")
				mobileRow(settingsAppearance, "", "", appearanceSymbol, func() { a.openInputSettings(a.settings, "") }).Key("row-appearance")
				mobileRow(settingsConnections, "", fmt.Sprintf("最多 %d 台", a.connectionLimit()), linkSymbol, func() { a.openConnectionSettings(a.settings, "") }).Key("row-connections")
				mobileRow("通知偏好", "", "", infoSymbol, func() { a.openNotificationSettings(a.settings, "") }).Key("row-notifications")
				mobileRow(settingsShortcuts, "", "", keyboardSymbol, func() { a.openKeyboardSettings(a.settings, "") }).Key("row-shortcuts")
				mobileRow(settingsLocalStorage, "预览与缩略图缓存", "", filesSymbol, func() { a.openLocalStorage(a.settings) }).Key("row-storage")
				mobileGroupHeading(settingsAbout)
				mobileRow("版本", "", version, infoSymbol, nil).Key("row-version")
				a.appUpdateRow()
				mobileRow("第三方许可", "", "", filesSymbol, func() { a.openThirdPartyLicenses(a.settings) }).Key("row-licenses")
			})
		}).Key("settings-body").Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).TrackScroll(scroll)
	})
}

func appearanceName(appearance string) string {
	switch appearance {
	case "light":
		return "浅色"
	case "dark":
		return "深色"
	default:
		return "跟随系统"
	}
}

func (a *mobileApp) openConnectionSettings(parent *mygo.Window, target string) {
	w := a.page(settingsConnections, func() {
		sig := a.signals()
		mobilePageBody(func() {
			ui.Dynamic(func() {
				sig.settingsRev.Get()
				sig.devicesRev.Get()
				a.drawConnectionSettingsBody(&target)
			})
		})
	})
	a.pushNative(parent, w)
}

func (a *mobileApp) drawConnectionSettingsBody(target *string) {
	p := mobilePalette
	limit := a.connectionLimit()
	mobileSection("多设备连接")
	revealSetting(target, "connection-limit", formChoice("同时连接设备上限", fmt.Sprintf("%d 台", limit), func(m *ui.Menu) {
		choices := []int{1, 2, 3, 5, 8, 10}
		found := false
		for _, n := range choices {
			if n == limit {
				found = true
			}
			choice := n
			label := fmt.Sprintf("%d 台", choice)
			if choice == app.DefaultMobileMaxConnections {
				label += "（默认）"
			}
			menuChoice(m, label, choice == limit, func() {
				a.setConnectionLimit(choice)
			})
		}
		if !found {
			menuChoice(m, fmt.Sprintf("%d 台", limit), true, func() {})
		}
	}).Key("connection-limit"))
	label("同时保持实时连接的远程设备数量。超出上限的设备会按最近使用顺序休眠，仅保留后台会话目录同步，打开会话或设备详情时自动连接。", captionTextSize, p.secondary).Style(s.Padding(8, 0, 12))
	savedCount := len(a.savedDevices.Devices)
	if savedCount > 0 {
		active := a.devicePool.Len()
		connected := a.connectedDeviceCount()
		status := fmt.Sprintf("活跃连接 %d / %d（已在线 %d / 共 %d 台）", active, limit, connected, savedCount)
		mobileRow("当前连接池", status, "", deviceSymbol, nil).Key("connection-pool-status")
	}
	if a.preferencesSaveFailed() {
		label("偏好尚未保存", captionTextSize, p.warning).Style(s.Padding(6, 0, 0)).Role(ui.RoleStatus)
	}
}

func (a *mobileApp) openInputSettings(parent *mygo.Window, target string) {
	var shortcutError string
	var showPreview bool
	var w *mygo.Window
	w = a.page(settingsAppearance, func() {
		sig := a.signals()
		mobilePageBody(func() {
			ui.Dynamic(func() {
				sig.settingsRev.Get()
				a.drawInputSettingsBody(w, &target, &shortcutError, &showPreview)
			})
		})
	})
	a.pushNative(parent, w)
}

func (a *mobileApp) drawInputSettingsBody(host *mygo.Window, target *string, shortcutError *string, showPreview *bool) {
	c := ui.Current()
	commit := func() {
		_ = a.savePreferences()
		a.refresh()
	}
	prefs := &a.preferences
	chooseTheme := func(theme string) {
		prefs.Appearance = theme
		mygo.Theme.SetSource(mygo.ThemeSource(theme))
		commit()
	}
	if a.landscapePad() && host == a.detail {
		mobileSection("主题")
		revealSetting(target, "theme", padThemeChoices(appearanceName(prefs.Appearance), chooseTheme))
		mobileGroupHeading("文字与显示")
	} else {
		mobileSection("外观")
		revealSetting(target, "theme", formChoice("主题", appearanceName(prefs.Appearance), func(m *ui.Menu) {
			for _, theme := range []string{"system", "light", "dark"} {
				menuChoice(m, appearanceName(theme), prefs.Appearance == theme, func() { chooseTheme(theme) })
			}
		}).Key("theme"))
	}
	revealSetting(target, "interface-zoom", a.interfaceZoom().Key("interface-zoom"))
	revealSetting(target, "interface-font", formRow("界面字体", func() {
		name := interfaceFontName(prefs.Normalized().InterfaceFont)
		iconAction(name, "界面字体", nil, 0, rightSymbol, pickerIconSize, bodyTextSize, 400,
			func() { a.openInterfaceFont(host, commit) }).
			Style(s.Padding(0, 0, 0, 0), s.MaxWidth(s.Percent(62))).Value(name)
	}).Key("interface-font"))
	revealSetting(target, "reply-size", formChoice("会话字号", fmt.Sprint(prefs.ReplySize)+" pt", func(m *ui.Menu) {
		for size := 12; size <= 20; size++ {
			size := size
			menuChoice(m, fmt.Sprint(size)+" pt", size == prefs.ReplySize, func() {
				prefs.ReplySize = size
				commit()
			})
		}
	}).Key("reply-size"))
	fontName := prefs.Normalized().CodeFont
	if fontName == "SF Mono" {
		fontName = "系统等宽字体"
	}
	revealSetting(target, "code-font", formChoice("代码字体", fontName, func(m *ui.Menu) {
		choose := func(name, family string) {
			menuChoice(m, name, prefs.Normalized().CodeFont == family, func() {
				prefs.CodeFont = family
				commit()
			})
		}
		choose("系统等宽字体", "SF Mono")
		for _, family := range ui.FontFamilies() {
			if !family.Registered && family.Monospaced && family.Name != "SF Mono" {
				choose(family.Name, family.Name)
			}
		}
	}).Key("code-font"))
	motion := "跟随系统"
	if prefs.ReduceMotion {
		motion = "开启"
	}
	revealSetting(target, "motion", formChoice("减少动态效果", motion, func(m *ui.Menu) {
		menuChoice(m, "跟随系统", !prefs.ReduceMotion, func() {
			prefs.ReduceMotion = false
			a.callUIKit("tabMotion", map[string]bool{"reduceMotion": false}, nil)
			commit()
		})
		menuChoice(m, "开启", prefs.ReduceMotion, func() {
			prefs.ReduceMotion = true
			a.callUIKit("tabMotion", map[string]bool{"reduceMotion": true}, nil)
			commit()
		})
	}).Key("motion"))
	revealSetting(target, "appearance-preview", a.appearancePreview(host, showPreview))
	mobileGroupHeading("会话")
	revealSetting(target, "history-rounds", formChoice("每次加载轮次", fmt.Sprint(prefs.HistoryPageRounds), func(m *ui.Menu) {
		for _, rounds := range []int{5, 10, 20, 50, 100} {
			rounds := rounds
			menuChoice(m, fmt.Sprint(rounds), rounds == prefs.HistoryPageRounds, func() {
				prefs.HistoryPageRounds = rounds
				_ = a.savePreferences()
				a.refresh()
			})
		}
	}).Key("history-rounds"))
	revealSetting(target, "process-mode", formChoice("会话显示方式", prefs.ProcessMode.Label(), func(menu *ui.Menu) {
		for _, mode := range app.ProcessModes {
			menuChoice(menu, mode.Label(), prefs.ProcessMode == mode, func() { prefs.ProcessMode = mode; _ = a.savePreferences(); a.refresh() })
		}
	}).Key("process-mode"))
	showToolsSig := ui.NewSignal(!prefs.CollapseLatestTools)
	revealSetting(target, "tools", mobileToggle("自动展开最新工具调用", showToolsSig, func() {
		prefs.CollapseLatestTools = !showToolsSig.Peek()
		_ = a.savePreferences()
		a.refresh()
	}).Key("tools"))
	mobileGroupHeading("消息输入")
	suggest := ui.NewSignal(!prefs.DisablePromptSuggestions)
	revealSetting(target, "prompt-suggestions", mobileToggle("输入预测", suggest, func() {
		prefs.DisablePromptSuggestions = !suggest.Peek()
		commit()
	}).Key("prompt-suggestions"))
	mobileGroupHeading("硬件键盘")
	bindings := prefs.MobileShortcuts()
	for _, item := range []struct{ id, title, binding string }{
		{"send", "发送或加入队列", bindings.Send},
		{"newline", "换行", bindings.Newline},
		{"steer", "立即介入当前轮", bindings.Steer},
	} {
		item := item
		revealSetting(target, item.id, formChoice(item.title, mobileBindingLabel(item.binding), func(menu *ui.Menu) {
			for _, binding := range app.ComposerBindings {
				binding := binding
				menuChoice(menu, mobileBindingLabel(binding), item.binding == binding, func() {
					swapped, err := a.preferences.SwapMobileShortcut(item.id, binding)
					if err != nil {
						*shortcutError = err.Error()
						a.bump(a.signals().settingsRev)
						return
					}
					*shortcutError = ""
					if swapped != "" {
						c.AddToast(ui.Toast{ID: "shortcut-swapped", Title: "已与“" + swapped + "”互换按键", Timeout: 1800 * time.Millisecond})
					}
					_ = a.savePreferences()
					a.refresh()
				})
			}
		}).Key("shortcut:"+item.id))
	}
	message := *shortcutError
	if a.preferencesSaveFailed() {
		message = "偏好尚未保存"
	}
	if message != "" {
		label(message, captionTextSize, mobilePalette.warning).Style(s.Padding(6, 0, 0)).Role(ui.RoleStatus)
	}
	revealSetting(target, "restore-shortcuts", action("恢复默认按键", func() {
		a.preferences.ResetMobileShortcuts()
		*shortcutError = ""
		_ = a.savePreferences()
		a.refresh()
	}).Key("restore-shortcuts").Style(s.AlignSelf(s.Start), s.Padding(0, 0, 0, 0)))
	label("软件键盘的 Return 用于换行。", captionTextSize, mobilePalette.secondary)
}

func (a *mobileApp) appearancePreview(owner *mygo.Window, expanded *bool) ui.Element {
	p := mobilePalette
	expSig := ui.NewSignal(*expanded)
	angle := ui.AnimateTo(func() float32 {
		if expSig.Get() {
			return 0
		}
		return -90
	}, ui.Animation{Duration: mobileToolDisclosureDuration, Ease: ui.EaseOut})
	row := mobileButton("对话预览", func() {
		*expanded = !*expanded
		expSig.Set(*expanded)
	}).Key("appearance-preview").Style(s.Width(s.Fill), s.MinHeight(max(formRowHeight, mobileTapSize())), s.Align(s.Center), s.Gap(8)).Expanded(expSig.Get)
	rowDivider(row, p.line).Children(func() {
		label("对话预览", bodyTextSize, p.ink).Style(s.Grow(1)).PassThrough(true)
		ui.Icon(downSymbol).Style(s.Width(pickerIconSize), s.Height(pickerIconSize), s.TextColor(p.secondary), s.Rotate(angle.Get)).PassThrough(true)
	})
	mobileDisclosureBody(expSig.Get, func() {
		const sample = "Shioji 已保存改动。下次运行会采用新配置。\n\n```go\nfmt.Println(\"Shioji\")\n```"
		ui.Column().Style(s.Padding(10, 0, 4)).Children(func() {
			a.drawTranscriptMarkdown(owner, domain.Session{}, float32(a.preferences.ReplySize), nil,
				func(options *markdown.Options) { markdown.View(sample, options).Selectable() })
		})
	})
	return row
}

func mobileBindingLabel(binding string) string {
	if runtime.GOOS == "android" {
		return strings.NewReplacer("Cmd+", "Ctrl + ", "Ctrl+", "Meta + ", "Shift+", "Shift + ", "Alt+", "Alt + ").Replace(binding)
	}
	return strings.NewReplacer("Cmd+", "⌘ ", "Shift+", "⇧ ", "Ctrl+", "⌃ ", "Alt+", "⌥ ", "Enter", "Return").Replace(binding)
}

func (a *mobileApp) openNotificationSettings(parent *mygo.Window, target string) {
	ctx, cancel := context.WithCancel(context.Background())
	var w *mygo.Window
	var authorization, message string
	var authorizing, sending bool
	localRev := ui.NewSignal(uint64(0))
	bumpLocal := func() { localRev.Set(localRev.Peek() + 1) }
	call := func(method string, result any, done func(error)) {
		go func() {
			err := uikit.Call(ctx, method, nil, result)
			mygo.RunOnMain(func() {
				if ctx.Err() == nil {
					done(err)
				}
			})
		}()
	}
	checkAuthorization := func() {
		if authorizing {
			return
		}
		var result struct{ Authorization string }
		call("notificationSettings", &result, func(err error) {
			if err == nil && !authorizing {
				if authorization == "allowed" && result.Authorization != "allowed" {
					message = ""
				}
				authorization = result.Authorization
				bumpLocal()
			}
		})
	}
	update := func() { _ = a.savePreferences(); a.refresh(); bumpLocal() }
	authorize := func() {
		authorizing, message = true, ""
		bumpLocal()
		// The system prompt stays open until the user answers.
		call("authorizeNotifications", nil, func(err error) {
			authorizing = false
			if err == nil {
				authorization = "allowed"
				a.preferences.Notifications.Enabled = true
				update()
			} else {
				var failure *mygo.NativeError
				if errors.As(err, &failure) && failure.Code == "NotificationsDenied" {
					authorization = "denied"
				} else {
					message = "无法请求通知授权"
				}
			}
			bumpLocal()
		})
	}
	sendTest := func() {
		sending, message = true, ""
		bumpLocal()
		notice := mygo.NewNotification(mygo.NotificationOptions{
			ID: "shioji-settings-test", Title: "Shioji", Body: "通知已准备就绪", Silent: !a.preferences.Notifications.Sound,
		})
		go func() {
			err := notice.ShowContext(ctx)
			mygo.RunOnMain(func() {
				if ctx.Err() != nil {
					return
				}
				sending = false
				if err == nil {
					message = "测试通知已发送"
				} else {
					message = "无法发送测试通知"
					checkAuthorization()
				}
				bumpLocal()
			})
		}()
	}
	w = a.page(settingsNotices, func() {
		sig := a.signals()
		mobilePageBody(func() {
			ui.Dynamic(func() {
				localRev.Get()
				sig.settingsRev.Get()
				prefs := a.preferences.Notifications
				mobileSection("系统通知")
				enabledSig := ui.NewSignal(prefs.Enabled || authorizing)
				revealSetting(&target, "allow", formRow("允许通知", func() {
					mobileSwitch("允许通知", enabledSig, func() {
						if enabledSig.Peek() {
							authorize()
						} else {
							prefs.Enabled = false
							message = ""
							update()
						}
					}).Disabled(authorizing || sending)
				}).Key("notif-allow"))
				fgSig := a.boolSignal("notif-foreground", &prefs.Foreground)
				soundSig := a.boolSignal("notif-sound", &prefs.Sound)
				completedSig := a.boolSignal("notif-completed", &prefs.Completed)
				attentionSig := a.boolSignal("notif-attention", &prefs.Attention)
				failedSig := a.boolSignal("notif-failed", &prefs.Failed)
				revealSetting(&target, "foreground", mobileToggle("前台也通知", fgSig, update).Key("notif-foreground").Disabled(!prefs.Enabled))
				revealSetting(&target, "sound", mobileToggle("提示音", soundSig, update).Key("notif-sound").Disabled(!prefs.Enabled))
				mobileGroupHeading("事件")
				revealSetting(&target, "completed", mobileToggle("回复完成", completedSig, update).Key("notif-completed").Disabled(!prefs.Enabled))
				revealSetting(&target, "attention", mobileToggle("需要回答或授权", attentionSig, update).Key("notif-attention").Disabled(!prefs.Enabled))
				revealSetting(&target, "failed", mobileToggle("执行失败", failedSig, update).Key("notif-failed").Disabled(!prefs.Enabled))
				ui.Column().Key("actions").Style(s.Width(s.Fill), s.Margin(12, 0, 0)).Children(func() {
					const testTitle, settingsTitle = "发送测试通知", "打开系统通知设置"
					row := mobileButton(testTitle, sendTest).Key("test-notice").Disabled(!prefs.Enabled || authorization != "allowed" || authorizing || sending)
					mobileRowContent(row, testTitle, "", infoSymbol, false, nil)
					revealSetting(&target, "test-notice", row)
					revealSetting(&target, "system-settings", mobileRow(settingsTitle, "", "", gearSymbol, func() {
						call("openNotificationSettings", nil, func(err error) {
							if err != nil {
								message = "无法打开系统通知设置"
								bumpLocal()
							}
						})
					}).Key("system-settings"))
				})
				status := message
				switch {
				case a.preferencesSaveFailed():
					status = "偏好尚未保存"
				case authorizing:
					status = "等待系统授权…"
				case sending:
					status = "正在发送测试通知…"
				case authorization == "denied" && (message == "" || message == "无法发送测试通知"):
					status = "请在系统设置中允许 Shioji 通知"
				}
				if status != "" {
					label(status, controlTextSize, mobilePalette.secondary).Key("notif-status").Style(s.Padding(8, 0, 0)).Role(ui.RoleStatus)
				}
			})
		})
	})
	off := mygo.App.OnDidBecomeActive(checkAuthorization)
	w.OnClosed(func() { off(); cancel() })
	a.pushNative(parent, w)
	checkAuthorization()
}
