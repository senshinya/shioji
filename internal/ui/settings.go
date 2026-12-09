package ui

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"shioji/internal/app"
)

var settingsSun = svg("M10 1v2M10 17v2M1 10h2M17 10h2M4 4l1 1M15 15l1 1M4 16l1-1M15 5l1-1M13 10a3 3 0 1 1-6 0 3 3 0 0 1 6 0")
var settingsMoon = svg("M17 12A8 8 0 0 1 8 3a7.5 7.5 0 1 0 9 9z")
var settingsConversation = svg("M3 5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2v7a2 2 0 0 1-2 2H8l-4 3v-3H5a2 2 0 0 1-2-2z")
var settingsKeyboard = svg("M2 4h16v12H2zM5 7h.1M8 7h.1M11 7h.1M14 7h.1M5 10h.1M8 10h.1M11 10h.1M14 10h.1M6 13h8")
var settingsInfo = svg("M18 10a8 8 0 1 1-16 0 8 8 0 0 1 16 0M10 9v5M10 6h.1")
var settingsBell = svg("M4 14h12l-2-3V7a4 4 0 0 0-8 0v4l-2 3zM8 17h4")

type settingsCategory struct {
	id, title string
	icon      *n.SVG
}

var settingsCategories = []settingsCategory{{"appearance", "外观", settingsSun}, {"conversation", "对话", settingsConversation}, {"notifications", "通知", settingsBell}, {"shortcuts", "快捷键", settingsKeyboard}, {"about", "关于", settingsInfo}}

const archiveRetentionTitle = "归档保留期"

// Settings shares the client model and writer with the conversation window.
// It owns only its own navigation, popup and native-window presentation state.
type Settings struct {
	AppUpdates              *AppUpdateControls
	AuthorizeFullDiskAccess func() error
	FullDiskAccessGranted   func() bool
	services                n.Services
	saveError                  string
	feedback                   conversationFeedback
	owner                      *View
	window                     *mygo.Window
	page, query, error         string
	settingToReveal            string
	highlightedSetting         string
	highlightUntil             time.Time
	shortcutNotice             string
	shortcutNoticeUntil        time.Time
	updateCheckedAt            time.Time
	menus                      View
	fonts                      []n.FontFamily
	fontResults                chan []n.FontFamily
	preview                    markdown.Options
	licenses                   bool
	license                    int
	notificationPending        bool
	notificationMessage        string
	fullDiskAccessGranted      bool
}

func NewSettings(owner *View) *Settings {
	s := &Settings{owner: owner.splitRoot(), page: "appearance", license: -1}
	s.owner.settings = s
	return s
}

func (s *Settings) Show() {
	s.refreshSystemPermissions()
	if s.window != nil && !s.window.IsDestroyed() {
		s.window.Show()
		s.window.Focus()
		s.window.Invalidate()
		return
	}
	s.query, s.error = "", ""
	s.feedback.messages = nil
	s.window = mygo.NewWindow(mygo.WindowOptions{Title: "Shioji 设置", Width: 968, Height: 756, MinWidth: 760, MinHeight: 600, TitleBarStyle: mygo.TitleBarHidden, TrafficLightPosition: WindowTrafficLightPosition(), Content: n.View(s.View)})
	s.window.OnClose(func(e *mygo.CloseEvent) {
		if err := s.owner.Flush(); err != nil {
			e.PreventDefault()
			s.error = "无法保存设置：" + err.Error()
			s.feedback.messages = nil
			s.window.Invalidate()
		}
	})
	s.window.OnClosed(func() { s.window = nil })
	s.window.OnFocus(func() {
		s.refreshSystemPermissions()
		s.window.Invalidate()
	})
}
func (s *Settings) Close() {
	if s.window != nil {
		s.window.Close()
	}
}

func (s *Settings) OpenAbout() {
	s.selectPage("about")
	s.Show()
	if s.window != nil {
		s.window.Invalidate()
	}
}

func (s *Settings) changed() {
	s.error = ""
	root := s.owner
	root.services.Invalidate()
	s.services.Invalidate()
	if root.remoteTerminal != nil {
		root.remoteTerminal.SyncPreferences()
		root.remoteTerminal.Invalidate()
	}
	root.syncEmbeddedTerminalPreferences()
	if root.Saver != nil {
		data, err := root.Model.EncodeState()
		if err != nil {
			s.error = "无法保存设置：" + err.Error()
		} else {
			root.Saver.Queue(data)
		}
	}
	if source := mygo.ThemeSource(root.Model.Preferences.Appearance); s.window != nil && mygo.Theme.Source() != source {
		mygo.Theme.SetSource(source)
	}
	root.syncArchivePolicies()
}

func (s *Settings) selectPage(id string) {
	if id == "input" {
		id = "shortcuts"
	}
	if id == "about" {
		s.refreshSystemPermissions()
	}
	if s.page != id {
		s.notificationMessage = ""
		s.shortcutNotice = ""
	}
	s.page, s.query, s.error = id, "", ""
	s.settingToReveal = ""
	s.highlightedSetting = ""
	s.licenses = false
	s.license = -1
	clear(s.menus.menuOpen)
}

func (s *Settings) selectArchiveRetention() {
	s.selectPage("conversation")
	s.settingToReveal = archiveRetentionTitle
}

func (s *Settings) View(c *n.Context) {
	s.services = c.Services()
	if s.owner.Saver != nil {
		s.owner.watchStateWriter()
		_, err := s.owner.Saver.Result()
		s.saveError = ""
		if err != nil {
			s.saveError = "无法保存设置：" + err.Error()
		}
	}
	p := &s.owner.Model.Preferences
	*p = p.Normalized()
	c.ReduceMotion(p.ReduceMotion)
	t := *applyAppearance(c, *p)
	if t.Dark {
		t.Background = n.Hex("#151515")
		t.Surface = n.Hex("#1e1e1e")
		t.Border = n.Hex("#353535")
		t.Selection = n.Hex("#2b2b2b")
	} else {
		t.Background = n.Hex("#fafafa")
		t.Surface = n.Hex("#ffffff")
		t.Border = n.Hex("#dedede")
		t.Selection = n.Hex("#dedede")
	}
	c.SetTheme(&t)
	n.Overlay(c, func() {})
	if s.fontResults == nil {
		s.fontResults = make(chan []n.FontFamily, 1)
		services := c.Services()
		go func() { s.fontResults <- n.FontFamilies(); services.Invalidate() }()
	}
	select {
	case s.fonts = <-s.fontResults:
	default:
	}
	navColor := n.Hex("#ededed")
	if t.Dark {
		navColor = n.Hex("#111111")
	}
	n.Row(c).Fill().Background(t.Background).Children(func() {
		n.Column(c.Key("settings-navigation")).Width(184).FillHeight().Background(navColor).BorderWidth(0, 1, 0, 0).BorderColor(t.Border).Children(func() {
			n.Column(c.Key("settings-navigation-content")).Fill().Padding(16, 8, 24, 16).Children(func() {
				n.Row(c).FillWidth().Height(32).DragWindow()
				fieldFeedback(c, n.Row(c.Key("settings-search-field")).FillWidth().Height(28).PaddingX(8).Gap(8).AlignItems(n.Center).Radius(6).Background(t.Surface)).Children(func() {
					n.Icon(c, searchIcon).Size(16, 16).TextColor(t.TextMuted)
					n.TextInputBase(c.Key("settings-search"), &s.query).Grow(1).MinWidth(0).Height(24).FontSize(12).FixedLineHeight(18).Label("搜索设置").Placeholder("搜索设置").OnTextKey(func(key n.TextKey) bool {
						if key.Key != n.KeyEscape || s.query == "" {
							return false
						}
						s.query = ""
						return true
					}).Changed()
					if s.query != "" && iconButton(c, closeIcon, "清除设置搜索").Size(20, 20).KeepFocus().Clicked() {
						s.query = ""
					}
				})
				n.Column(c).FillWidth().Margin(12, 0, 0, 0).Children(func() {
					items := make([]configurationTabItem, 0, len(settingsCategories))
					for _, category := range settingsCategories {
						items = append(items, configurationTabItem{ID: category.id, Label: category.title, Icon: category.icon})
					}
					if next := configurationTabs(c, s.page, items, configurationSidebar, false); next != s.page {
						s.selectPage(next)
					}
				})
				n.Spacer(c).Grow(1)
				version := mygo.App.Version()
				if version == "" {
					version = "开发版"
				}
				n.Text(c, "Shioji "+version).FontSize(11).TextColor(t.TextMuted).PaddingX(8)
			})
		})
		n.Column(c).Grow(1).FillHeight().MinWidth(0).Clip().Children(func() {
			n.Row(c).FillWidth().Height(configurationSectionGap).Shrink(0).DragWindow()
			key := s.page
			if strings.TrimSpace(s.query) != "" {
				key = "search"
			}

			buildPage := func() {
				n.Scroll(c.Key("settings-page:" + key)).FillWidth().Grow(1).MinHeight(0).Label("设置内容").Children(func() {
					n.Column(c).FillWidth().Padding(0, configurationInset, configurationSectionGap, configurationInset).Children(func() {
						if key == "search" {
							settingsPageHeading(c, "搜索设置")
							s.search(c, &t)
							return
						}
						title := ""
						for _, category := range settingsCategories {
							if category.id == s.page {
								title = category.title
							}
						}
						settingsPageHeading(c, title)
						switch s.page {
						case "appearance":
							s.appearance(c, &t)
						case "conversation":
							s.conversation(c, &t)
						case "notifications":
							s.notifications(c, &t)
						case "shortcuts", "input":
							s.shortcuts(c, &t)
						case "about":
							s.about(c, &t)
						}
					})
				})
			}
			if key == "about" {
				page, depth := "about", 0
				if s.licenses {
					page, depth = "licenses", 1
					if s.license >= 0 {
						page, depth = fmt.Sprintf("license:%d", s.license), 2
					}
				}
				configurationTabPanel(c.Key("about-navigation"), page, depth, configurationPanelFill, buildPage, false)
			} else {
				buildPage()
			}
		})
	})
	s.syncErrorMessage(c, "settings-save", s.saveError)
	otherError := s.error
	if otherError == s.saveError {
		otherError = ""
	}
	s.syncErrorMessage(c, "settings-action", otherError)
	s.owner.renderMessageOverlay(c, &t, &s.feedback, "设置")
}

func (s *Settings) syncErrorMessage(c *n.Context, id, message string) {
	entry := slices.IndexFunc(s.feedback.messages, func(item conversationMessage) bool { return item.ID == id })
	if message == "" {
		if entry >= 0 {
			s.feedback.messages = slices.Delete(s.feedback.messages, entry, entry+1)
		}
		return
	}
	title, details := "操作未完成", message
	if reason, saving := strings.CutPrefix(message, "无法保存设置："); saving {
		title, details = "无法保存设置", reason
	}
	f := app.Feedback{ID: id, Title: title, Details: feedbackDetails(details)}
	if entry >= 0 {
		if s.feedback.messages[entry].Feedback == f {
			return
		}
		s.feedback.messages = slices.Delete(s.feedback.messages, entry, entry+1)
	}
	s.feedback.put(f, c.Now(), false)
}

func settingsPageHeading(c *n.Context, title string) {
	n.Row(c).Margin(0, -configurationInset, configurationHeadingGap).PaddingX(configurationInset).DragWindow().Children(func() {
		n.Text(c, title).FontSize(configurationTitleSize).FontWeight(400).FixedLineHeight(configurationTitleLine)
	})
}

func settingsHeading(c *n.Context, t *n.Theme, label string) n.Element {
	return configurationSectionTitle(c, label).TextColor(t.Text).Margin(0, 0, 8, 0)
}
func settingsGroup(c *n.Context, t *n.Theme, build func()) {
	n.Column(c).FillWidth().Children(build)
}
func settingsRow(c *n.Context, t *n.Theme, label string, build func()) n.Element {
	return configurationFormRow(c, label, configurationSettingsForm, build)
}
func (s *Settings) row(c *n.Context, label string, build func()) {
	s.revealSetting(c, label, settingsRow(c, c.Theme(), label, build))
}

func (s *Settings) revealSetting(c *n.Context, label string, target n.Element) {
	if s.settingToReveal != "" && s.settingToReveal == label {
		align := n.ScrollCenter
		if label == archiveRetentionTitle {
			align = n.ScrollStart
		}
		target.ScrollIntoView(n.ScrollIntoViewOptions{Block: align})
		s.settingToReveal = ""
		s.highlightedSetting = label
		s.highlightUntil = c.Now().Add(1200 * time.Millisecond)
	}
	if s.highlightedSetting == label && c.Now().Before(s.highlightUntil) {
		remaining := s.highlightUntil.Sub(c.Now())
		const fadeDuration = 400 * time.Millisecond
		alpha := float32(.55)
		if remaining <= fadeDuration {
			alpha = .55 * float32(remaining) / float32(fadeDuration)
			c.AnimationFrame()
		} else {
			c.After(remaining - fadeDuration)
		}
		target.Background(c.Theme().Selection.Alpha(alpha)).Radius(6).MarginX(-6).PaddingX(6)
	}
}

func (s *Settings) picker(c *n.Context, t *n.Theme, label, value string, choices []menuChoice) {
	s.choicePicker(c, t, label, "设置"+label, value, false, choices)
}

func (s *Settings) choicePicker(c *n.Context, t *n.Theme, id, label, value string, disabled bool, choices []menuChoice) {
	button := configurationChoiceField(c.Key("picker:"+id), label, value, disabled).Width(160).Background(codeSurface(t)).Border(0, n.Transparent)
	s.menus.choiceMenu(c, t, "settings:"+id, button, choices)
}

func archiveRetentionLabel(days int) string {
	if days == 0 {
		return "永久保留"
	}
	return fmt.Sprintf("%d 天", days)
}

func (s *Settings) archiveRetention(c *n.Context, t *n.Theme) {
	m := s.owner.Model
	settingsHeading(c, t, archiveRetentionTitle)
	for _, device := range m.ArchiveRetentionDevices() {
		n.Column(c.Key("archive-retention:" + device.ConnectionID)).FillWidth().Children(func() {
			value := "待确认"
			if device.Policy != nil {
				value = archiveRetentionLabel(device.Policy.Days)
				if !device.Connected {
					value = "上次确认 " + value
				}
			}
			s.row(c, device.Name, func() {
				var choices []menuChoice
				for _, days := range []int{7, 14, 30, 0} {
					choices = append(choices, menuChoice{id: fmt.Sprint(days), name: archiveRetentionLabel(days), checked: device.Policy != nil && device.Policy.Days == days, choose: func() {
						if err := m.SetDeviceArchiveRetention(device.DeviceID, days); err != nil {
							s.error = err.Error()
							return
						}
						s.changed()
					}})
				}
				s.choicePicker(c, t, "retention:"+device.ConnectionID, "设置"+archiveRetentionTitle+" · "+device.Name, value, !device.CanSet(), choices)
			})
			change, pending := m.ArchivePolicyChanges[device.DeviceID]
			var status string
			switch {
			case device.DeviceID == "":
				status = "连接设备后可设置"
			case device.Connected && !device.Supported:
				status = "当前执行服务版本不支持设置归档保留期"
			case pending && (device.Policy == nil || device.Policy.Days != change.Days):
				target := archiveRetentionLabel(change.Days)
				if change.Days != 0 {
					target = " " + target
				}
				switch {
				case change.Error != "":
					status = "同步失败。" + change.Error
				case !device.Connected:
					status = "重连后同步为" + target
				default:
					status = "待同步为" + target
				}
			case !device.Connected:
				status = "离线"
			}
			if status != "" {
				n.Text(c, status).FillWidth().FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted).Margin(4, 0, 0, 0)
			}
		})
	}
	n.Text(c, "各设备按自己的保留期清理归档。从归档时起计时，到期永久删除会话和工作区，保留原项目文件。").FillWidth().FontSize(11).FixedLineHeight(18).TextColor(t.TextMuted).Margin(8, 0, 0, 0)
}

func (s *Settings) appearance(c *n.Context, t *n.Theme) {
	p := &s.owner.Model.Preferences
	s.revealSetting(c, "主题", settingsHeading(c, t, "主题"))
	n.Row(c).FillWidth().Gap(12).Children(func() {
		for _, item := range []struct {
			id, label string
			icon      *n.SVG
		}{{"light", "浅色", settingsSun}, {"dark", "深色", settingsMoon}, {"system", "跟随系统", monitor}} {
			selected := p.Appearance == item.id
			button := control(c.Key("theme:"+item.id), 8).Grow(1).MinWidth(0).Padding(4).Radius(8).Background(t.Surface).Label("外观"+item.label).Checked(selected).Role(n.RoleRadio).TextColor(t.Text).Border(1, t.Border)
			if selected {
				button.Border(1, t.Text)
			}
			button.Children(func() {
				n.Column(c).FillWidth().Gap(8).Children(func() {
					n.Column(c).FillWidth().Height(132).Radius(4).Clip().Draw(func(paint *n.Painter, r n.Rect) { drawThemeSample(paint, r, item.id) })
					n.Row(c).FillWidth().PaddingX(4).AlignItems(n.Baseline).Children(func() {
						inlineIconText(c, item.icon, item.label, n.Font{Family: t.Font, Size: 12, Weight: 400}, 14, 6, t.Text).Grow(1)
						if selected {
							inlineSymbol(c, check, item.label, n.Font{Family: t.Font, Size: 12, Weight: 400}, 12, t.Text)
						}
					})
				})
			})
			if button.Clicked() {
				p.Appearance = item.id
				s.changed()
			}
		}
	})
	n.Column(c).FillWidth().Margin(configurationSectionGap, 0, 0, 0).Children(func() {
		settingsHeading(c, t, "文字")
		settingsGroup(c, t, func() {
			s.row(c, "界面字体", func() { s.fontPicker(c, t, false) })
			s.row(c, "回复字号", func() {
				choices := []menuChoice{}
				for size := 12; size <= 20; size++ {
					choices = append(choices, menuChoice{id: fmt.Sprint(size), name: fmt.Sprintf("%d px", size), checked: p.ReplySize == size, choose: func() { p.ReplySize = size; s.changed() }})
				}
				s.picker(c, t, "回复字号", fmt.Sprintf("%d px", p.ReplySize), choices)
			})
			s.row(c, "代码字体", func() { s.fontPicker(c, t, true) })
		})
	})
	n.Column(c).FillWidth().Margin(configurationSectionGap, 0, 0, 0).Radius(8).Background(t.Surface).Border(1, t.Border).Clip().Children(func() {
		theme := replyTheme(*p)
		s.preview.Theme = theme
		codeSize := int(theme.CodeSize*theme.FontSize + .5)
		n.Row(c).Height(32).PaddingX(14).FillWidth().AlignItems(n.Center).BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
			n.Text(c, "对话预览").FontSize(11).TextColor(t.TextMuted).Grow(1)
			n.Text(c, fmt.Sprintf("%d px · %s %d px", p.ReplySize, p.CodeFont, codeSize)).FontSize(11).TextColor(t.TextMuted)
		})
		n.Column(c).FillWidth().Padding(14, 16, 16, 16).Children(func() {
			markdown.View(c, "旋转只改变局部结构，节点的大小顺序保持不变。\n\n```go\nfunc rotateLeft(root *Node) *Node { /* … */ }\n```", &s.preview).FillWidth()
		})
	})
	n.Column(c).FillWidth().Margin(configurationSectionGap, 0, 0, 0).Children(func() {
		settingsHeading(c, t, "终端")
		settingsGroup(c, t, func() {
			s.row(c, "终端字体", func() { s.terminalFontPicker(c, t) })
			s.row(c, "终端字号", func() {
				choices := []menuChoice{}
				for size := app.MinTerminalFontSize; size <= app.MaxTerminalFontSize; size++ {
					size := size
					choices = append(choices, menuChoice{
						id:      fmt.Sprint(size),
						name:    fmt.Sprintf("%d px", size),
						checked: p.TerminalFontSize == size,
						choose:  func() { p.TerminalFontSize = size; s.changed() },
					})
				}
				s.picker(c, t, "终端字号", fmt.Sprintf("%d px", p.TerminalFontSize), choices)
			})
		})
	})
	n.Column(c).FillWidth().Margin(configurationSectionGap, 0, 0, 0).Radius(8).Background(t.Surface).Border(1, t.Border).Clip().Children(func() {
		termFont := p.EffectiveTerminalFont()
		termFamily := termFont + ", monospace"
		termSize := float32(p.TerminalFontSize)
		termLine := termSize * 1.45
		termPalette := sshTerminalLight
		if t.Dark {
			termPalette = sshTerminalDark
		}
		n.Row(c).Height(32).PaddingX(14).FillWidth().AlignItems(n.Center).BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
			n.Text(c, "终端预览").FontSize(11).TextColor(t.TextMuted).Grow(1)
			n.Text(c, fmt.Sprintf("%s %d px", termFont, p.TerminalFontSize)).FontSize(11).TextColor(t.TextMuted)
		})
		n.Column(c).FillWidth().Padding(12, 16, 14, 16).Gap(2).Background(termPalette.Background).Children(func() {
			n.Text(c, " ~/shioji  main").Font(termFamily).FontSize(termSize).FixedLineHeight(termLine).TextColor(termPalette.Foreground).SingleLine().Ellipsis("…")
			n.Text(c, "❯ git status -sb  # 终端字体与图标预览").Font(termFamily).FontSize(termSize).FixedLineHeight(termLine).TextColor(termPalette.Foreground).SingleLine().Ellipsis("…")
		})
	})
	n.Column(c).FillWidth().Margin(configurationSectionGap, 0, 0, 0).Children(func() {
		settingsHeading(c, t, "动态效果")
		settingsGroup(c, t, func() {
			s.row(c, "减少动态效果", func() {
				value := "跟随系统"
				if p.ReduceMotion {
					value = "开启"
				}
				s.picker(c, t, "减少动态效果", value, []menuChoice{{id: "system", name: "跟随系统", checked: !p.ReduceMotion, choose: func() { p.ReduceMotion = false; s.changed() }}, {id: "reduce", name: "开启", checked: p.ReduceMotion, choose: func() { p.ReduceMotion = true; s.changed() }}})
			})
		})
	})
}

func (s *Settings) conversation(c *n.Context, t *n.Theme) {
	p := &s.owner.Model.Preferences
	n.Column(c).FillWidth().Children(func() {
		settingsHeading(c, t, "历史与显示")
		settingsGroup(c, t, func() {
			s.row(c, "每次加载轮次", func() {
				choices := []menuChoice{}
				for _, count := range []int{5, 10, 20, 50, 100} {
					choices = append(choices, menuChoice{id: fmt.Sprint(count), name: fmt.Sprintf("%d 轮", count), checked: p.HistoryPageRounds == count, choose: func() { p.HistoryPageRounds = count; s.changed() }})
				}
				s.picker(c, t, "每次加载轮次", fmt.Sprintf("%d 轮", p.HistoryPageRounds), choices)
			})
			s.row(c, "自动展开最新工具调用", func() {
				expand := !p.CollapseLatestTools
				if configurationSwitch(c, &expand).Label("自动展开最新工具调用开关").Changed() {
					p.CollapseLatestTools = !expand
					s.changed()
				}
			})
		})
	})
	retention := n.Column(c.Key("archive-retention-settings")).FillWidth().Margin(configurationSectionGap, 0, 0, 0)
	s.revealSetting(c, archiveRetentionTitle, retention)
	retention.Children(func() {
		s.archiveRetention(c, t)
	})
}

func drawThemeSample(p *n.Painter, r n.Rect, kind string) {
	light, dark := n.Hex("#ffffff"), n.Hex("#191919")
	bg := light
	if kind == "dark" {
		bg = dark
	}
	p.Fill(r, bg, 4)
	if kind == "system" {
		half := r
		half.X += r.W / 2
		half.W = r.W / 2
		p.Fill(half, dark, 0)
	}
	nav := r
	nav.W = r.W * .25
	navColor := n.Hex("#ededed")
	if kind == "dark" {
		navColor = n.Hex("#111111")
	}
	p.Fill(nav, navColor, 0)
	for i := 0; i < 3; i++ {
		p.Fill(n.Rect{X: r.X + 7, Y: r.Y + 12 + float32(i)*10, W: max(8, nav.W-14), H: 4}, n.Hex("#999999"), 2)
	}
	x := r.X + nav.W + 12
	ink := n.Hex("#777777")
	if kind == "dark" {
		ink = n.Hex("#bdbdbd")
	}
	for i := 0; i < 3; i++ {
		width := (r.W - nav.W - 24) * []float32{.62, 1, .78}[i]
		p.Fill(n.Rect{X: x, Y: r.Y + 14 + float32(i)*11, W: max(4, width), H: 3}, ink, 1.5)
	}
	box := n.Rect{X: x, Y: r.Y + r.H - 26, W: max(4, r.W-nav.W-24), H: 16}
	fill := n.Hex("#eeeeee")
	if kind == "dark" {
		fill = n.Hex("#2b2b2b")
	}
	p.Fill(box, fill, 3)
	if kind == "system" {
		right := box.X + box.W
		box.X = max(box.X, r.X+r.W/2)
		box.W = max(0, right-box.X)
		p.Fill(box, n.Hex("#2b2b2b"), 0)
	}
}

func (s *Settings) fontPicker(c *n.Context, t *n.Theme, code bool) {
	p := &s.owner.Model.Preferences
	label, value := "界面字体", p.InterfaceFont
	if code {
		label, value = "代码字体", p.CodeFont
	}
	choices := []menuChoice{}
	add := func(id, name string) {
		choices = append(choices, menuChoice{id: id, name: name, checked: value == id, choose: func() {
			if code {
				p.CodeFont = id
			} else {
				p.InterfaceFont = id
			}
			s.changed()
		}})
	}
	if !code {
		add("system-ui", "系统字体")
	} else {
		add("SF Mono", "SF Mono")
	}
	for _, font := range s.fonts {
		if font.Name == "SF Mono" && code || font.Name == "system-ui" {
			continue
		}
		if !code || font.Monospaced {
			add(font.Name, font.Name)
		}
	}
	if value == "system-ui" {
		value = "系统字体"
	}
	s.picker(c, t, label, value, choices)
}

func isTerminalFontCandidate(font n.FontFamily) bool {
	if font.Monospaced {
		return true
	}
	lower := strings.ToLower(font.Name)
	for _, hint := range []string{"nerd", " nf", "nf ", "mono", "code", "console", "terminal", "powerline", "meslo", "maple", "fira", "hack", "sarasa", "jetbrains", "cascadia", "iosevka", "geist"} {
		if strings.Contains(lower, hint) {
			return true
		}
	}
	return false
}

func (s *Settings) terminalFontPicker(c *n.Context, t *n.Theme) {
	p := &s.owner.Model.Preferences
	value := p.TerminalFont
	choices := []menuChoice{}
	seen := map[string]bool{}
	add := func(id, name string) {
		if seen[id] {
			return
		}
		seen[id] = true
		choices = append(choices, menuChoice{
			id:      id,
			name:    name,
			checked: value == id,
			choose: func() {
				p.TerminalFont = id
				s.changed()
			},
		})
	}
	add("", "跟随代码字体")
	add("SF Mono", "SF Mono")
	for _, font := range s.fonts {
		if font.Name == "" || font.Name == "system-ui" {
			continue
		}
		if isTerminalFontCandidate(font) {
			add(font.Name, font.Name)
		}
	}
	if value != "" && !seen[value] {
		add(value, value)
	}
	display := value
	if display == "" {
		display = "跟随代码字体"
	}
	s.picker(c, t, "终端字体", display, choices)
}

func bindingLabel(binding string) string {
	return strings.NewReplacer("Cmd+", "⌘ ", "Shift+", "⇧ ", "Ctrl+", "⌃ ", "Alt+", "⌥ ", "Enter", "↩").Replace(binding)
}

func (s *Settings) shortcuts(c *n.Context, t *n.Theme) {
	p := &s.owner.Model.Preferences
	n.Row(c).FillWidth().Height(configurationSectionHeader).AlignItems(n.Start).Children(func() {
		n.Text(c, "消息输入").FontSize(configurationSectionSize).FontWeight(500).FixedLineHeight(configurationTitleLine).Grow(1)
		if configurationAction(c, "恢复默认按键").MarginEnd(-8).Clicked() {
			p.Shortcuts = app.DefaultShortcuts()
			s.shortcutNotice = ""
			s.changed()
		}
	})
	items := []struct {
		id, label string
		value     *string
	}{
		{"send", "发送或加入队列", &p.Shortcuts.Send},
		{"newline", "换行", &p.Shortcuts.Newline},
		{"steer", "立即介入当前轮", &p.Shortcuts.Steer},
	}
	settingsGroup(c, t, func() {
		for _, item := range items {
			current := *item.value
			s.row(c, item.label, func() {
				button := control(c.Key(item.id), configurationFieldRadius).Height(configurationControlHeight).PaddingX(configurationFieldInset).
					Background(codeSurface(t)).Border(1, t.Border).Radius(configurationFieldRadius).Label("修改" + item.label + "按键").Children(func() {
					label := bindingLabel(current)
					font := n.Font{Family: t.Font, Size: configurationValueSize, Weight: 400}
					n.Row(c).Gap(6).AlignItems(n.Baseline).Transform(n.Translation(0, inlineCenterOffset(label, font))).Children(func() {
						n.Text(c, label).FontSize(configurationValueSize).FixedLineHeight(configurationTextLine)
						inlineSymbol(c, chevron, label, font, 12, t.TextMuted)
					})
				})
				choices := []menuChoice{}
				for _, binding := range app.ComposerBindings {
					chosen := binding
					choices = append(choices, menuChoice{id: chosen, name: bindingLabel(chosen), checked: current == chosen, choose: func() {
						if current == chosen {
							return
						}
						swappedWith := ""
						for _, other := range items {
							if other.id != item.id && *other.value == chosen {
								*other.value = current
								swappedWith = other.label
								break
							}
						}
						*item.value = chosen
						if swappedWith != "" {
							s.shortcutNotice = fmt.Sprintf("已与「%s」互换按键", swappedWith)
							s.shortcutNoticeUntil = c.Now().Add(3 * time.Second)
						} else {
							s.shortcutNotice = ""
						}
						s.changed()
					}})
				}
				s.menus.choiceMenu(c, t, "binding:"+item.id, button, choices)
			})
		}
	})
	note := "选择已被占用的按键时将自动与原动作互换"
	if s.shortcutNotice != "" && c.Now().Before(s.shortcutNoticeUntil) {
		c.After(s.shortcutNoticeUntil.Sub(c.Now()))
		note = s.shortcutNotice
	}
	n.Text(c, note).FontSize(11).TextColor(t.TextMuted).Margin(8, 0, 0, 0)

	n.Column(c).FillWidth().Margin(configurationSectionGap, 0, 0, 0).Children(func() {
		settingsHeading(c, t, "会话导航")
		settingsGroup(c, t, func() {
			for _, item := range []struct{ label, key string }{{"新建会话", "⌘ N"}, {"搜索会话", "⌘ K"}, {"下一个待处理", "⌘ ⇧ J"}, {"返回上一个会话", "⌘ ⇧ H"}} {
				s.row(c, item.label, func() {
					n.Text(c, item.key).FontSize(configurationValueSize).FixedLineHeight(configurationTextLine).Padding(2, 8).Background(codeSurface(t)).Border(1, t.Border).Radius(5)
				})
			}
		})
	})
}

func settingsLinkContent(c *n.Context, t *n.Theme, label, action string) {
	font := n.Font{Family: t.Font, Size: 13, Weight: 400}
	n.Row(c).FillWidth().Gap(8).AlignItems(n.Baseline).Transform(n.Translation(0, inlineCenterOffset(label, font))).Children(func() {
		n.Text(c, label).FontSize(13).FixedLineHeight(20).Grow(1)
		n.Text(c, action).FontSize(12).FixedLineHeight(18).TextColor(t.TextMuted)
		inlineSymbol(c, disclosureRight, action, n.Font{Family: t.Font, Size: 12, Weight: 400}, 13, t.TextMuted)
	})
}

func (s *Settings) about(c *n.Context, t *n.Theme) {
	if s.licenses {
		s.licenseView(c, t)
		return
	}
	n.Text(c, "Shioji").FontSize(32).FontWeight(500).FixedLineHeight(40).Margin(8, 0, 0, 0)
	n.Text(c, "潮路 / しおじ").FontSize(13).FixedLineHeight(configurationTextLine).TextColor(t.TextMuted).Margin(4, 0, 0, 0)
	version := mygo.App.Version()
	if version == "" {
		version = "开发版"
	}
	s.revealSetting(c, "版本", n.Text(c, "版本 "+version).FontSize(configurationValueSize).FixedLineHeight(configurationTextLine).TextColor(t.TextMuted).Margin(16, 0, 0, 0))
	s.appUpdateSettings(c, t)
	n.Column(c.Key("full-disk-access")).FillWidth().Margin(configurationSectionGap, 0, 0, 0).Children(func() {
		s.fullDiskAccessSetting(c, t)
	})
	n.Column(c).FillWidth().Margin(configurationSectionGap, 0, 0, 0).Children(func() {
		settingsHeading(c, t, "信息")
		settingsGroup(c, t, func() {
			platform := "macOS · Apple Silicon"
			if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
				platform = runtime.GOOS + " · " + runtime.GOARCH
			}
			s.row(c, "运行平台", func() { n.Text(c, platform).FontSize(12).TextColor(t.TextMuted) })
			button := configurationRowControl(c, 6).Height(configurationRowHeight).Label("查看第三方许可").Children(func() {
				settingsLinkContent(c, t, "第三方许可", "查看")
			})
			s.revealSetting(c, "第三方许可", button)
			n.Column(c).FillWidth().Height(.5).Background(t.Border)
			if button.Clicked() {
				s.licenses = true
			}
		})
	})
}

func (s *Settings) search(c *n.Context, t *n.Theme) {
	query := strings.ToLower(strings.TrimSpace(s.query))
	found := false
	entries := []struct{ page, label, keywords string }{
		{"appearance", "主题", "theme dark light system 深色 浅色 跟随系统 皮肤"},
		{"appearance", "界面字体", "font ui typography 字体"},
		{"appearance", "回复字号", "font size text 字号 大小"},
		{"appearance", "代码字体", "code mono monospace 等宽 字体"},
		{"appearance", "终端字体", "terminal ssh font nerd mono 等宽 字体 终端"},
		{"appearance", "终端字号", "terminal ssh font size 字号 大小 终端"},
		{"appearance", "减少动态效果", "motion animation reduce 动画 动效"},
		{"conversation", "每次加载轮次", "history rounds page 历史 对话 轮次"},
		{"conversation", "自动展开最新工具调用", "tool expand collapse 工具 调用 展开"},
		{"conversation", archiveRetentionTitle, "archive retention cleanup delete 归档 保留 清理"},
		{"shortcuts", "发送或加入队列", "send submit enter keybind shortcut 按键 消息输入"},
		{"shortcuts", "换行", "newline shift enter keybind shortcut 按键 消息输入"},
		{"shortcuts", "立即介入当前轮", "steer interrupt cmd enter keybind shortcut 按键 消息输入"},
		{"shortcuts", "新建会话", "new session shortcut keybind"},
		{"shortcuts", "搜索会话", "search find session shortcut"},
		{"shortcuts", "下一个待处理", "pending attention next shortcut"},
		{"shortcuts", "返回上一个会话", "back previous session shortcut"},
		{"notifications", "通知", "notification alert system 系统通知 提醒"},
		{"notifications", "回复完成", "completed done notification"},
		{"notifications", "需要回答或授权", "attention question permission notification"},
		{"notifications", "执行失败", "failed error notification"},
		{"notifications", "前台也通知", "foreground active window notification"},
		{"notifications", "提示音", "sound audio mute notification 声音"},
		{"about", "版本", "version build about"},
		{"about", "检查更新", "update upgrade check 更新"},
		{"about", "自动检查更新", "auto update 更新"},
		{"about", "授予完全磁盘访问权限", "full disk access fda permission privacy runtime worker background 权限 磁盘 后台"},
		{"about", "第三方许可", "license open source 开源 许可"},
	}
	for _, entry := range entries {
		category := settingsCategories[slices.IndexFunc(settingsCategories, func(x settingsCategory) bool { return x.id == entry.page })]
		if !strings.Contains(strings.ToLower(entry.label+" "+category.title+" "+entry.keywords), query) {
			continue
		}
		found = true
		label := category.title + " · " + entry.label
		if configurationRowControl(c.Key(label), 6).Justify(n.Start).Height(configurationRowHeight).Label(label).Children(func() {
			inlineIconText(c, category.icon, label, n.Font{Family: t.Font, Size: configurationLabelSize, Weight: 400}, 16, 8, t.Text)
		}).Clicked() {
			s.selectPage(entry.page)
			s.settingToReveal = entry.label
			if entry.label == "通知" {
				s.settingToReveal = "系统通知"
			}
		}
	}
	if !found {
		n.Text(c, "没有匹配的设置").FontSize(13).TextColor(t.TextMuted)
	}
}
