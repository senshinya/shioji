package ui

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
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

var settingsNavBackground = style.LightDark(style.Hex("#ededed"), style.Hex("#111111"))

type settingsCategory struct {
	id, title string
	icon      *n.SVG
}

var settingsCategories = []settingsCategory{{"appearance", "外观", settingsSun}, {"conversation", "对话", settingsConversation}, {"notifications", "通知", settingsBell}, {"shortcuts", "快捷键", settingsKeyboard}, {"about", "关于", settingsInfo}}

const archiveRetentionTitle = "归档保留期"

type settingsPreviewKey struct {
	appearance string
	dark       bool
	uiFont     string
	codeFont   string
	replySize  int
}

// Settings shares the client model and writer with the conversation window.
// It owns only its own navigation, popup and native-window presentation state.
type Settings struct {
	AppUpdates              *AppUpdateControls
	AuthorizeFullDiskAccess func() error
	FullDiskAccessGranted   func() bool
	saveError               string
	feedback                conversationFeedback
	owner                   *View
	window                  *mygo.Window
	page, query, error      string
	settingToReveal         string
	highlightedSetting      string
	highlightUntil          time.Time
	shortcutNotice          string
	shortcutNoticeUntil     time.Time
	updateCheckedAt         time.Time
	menus                   View
	fonts                   []n.FontFamily
	fontResults             chan []n.FontFamily
	preview                 markdown.Options
	licenses                bool
	license                 int
	notificationPending     bool
	notificationMessage     string
	fullDiskAccessGranted   bool

	rev          *n.Signal[uint64]
	feedbackRev  *n.Signal[uint64]
	sectionSig   *n.Signal[string]
	searchSig    *n.Signal[string]
	postFn       func(func())
	lastErrSig   string
	shortcutStop func()
	updateStop   func()
}

func NewSettings(owner *View) *Settings {
	s := &Settings{owner: owner.splitRoot(), page: "appearance", license: -1}
	s.ensureSignals()
	s.owner.settings = s
	return s
}

func (s *Settings) ensureSignals() {
	if s.rev == nil {
		s.rev = n.NewSignal(uint64(0))
	}
	if s.feedbackRev == nil {
		s.feedbackRev = n.NewSignal(uint64(0))
	}
	if s.sectionSig == nil {
		page := s.page
		if page == "" {
			page = "appearance"
		}
		s.sectionSig = n.NewSignal(page)
	}
	if s.searchSig == nil {
		s.searchSig = n.NewSignal(s.query)
	}
}

func (s *Settings) Sync() {
	if s == nil {
		return
	}
	s.ensureSignals()
	if s.page == "" {
		s.page = "appearance"
	}
	if s.sectionSig.Peek() != s.page {
		s.sectionSig.Set(s.page)
	}
	if s.searchSig.Peek() != s.query {
		s.searchSig.Set(s.query)
	}
	s.syncFeedbackErrors()
	s.rev.Set(s.rev.Peek() + 1)
}

func (s *Settings) postSync() {
	if s == nil {
		return
	}
	if s.postFn != nil {
		s.postFn(func() { s.Sync() })
		return
	}
	if s.window != nil && !s.window.IsDestroyed() {
		s.window.Update(func() { s.Sync() })
		return
	}
	s.Sync()
}

func (s *Settings) Show() {
	s.refreshSystemPermissions()
	if s.window != nil && !s.window.IsDestroyed() {
		s.window.Show()
		s.window.Focus()
		s.postSync()
		return
	}
	s.query, s.error = "", ""
	s.feedback.messages = nil
	s.lastErrSig = ""
	s.ensureSignals()
	s.searchSig.Set("")
	s.sectionSig.Set(s.page)
	s.window = mygo.NewWindow(mygo.WindowOptions{Title: "Shioji 设置", Width: 968, Height: 756, MinWidth: 760, MinHeight: 600, TitleBarStyle: mygo.TitleBarHidden, TrafficLightPosition: WindowTrafficLightPosition(), Content: n.View(s.View)})
	s.window.OnClose(func(e *mygo.CloseEvent) {
		if err := s.owner.Flush(); err != nil {
			e.PreventDefault()
			s.error = "无法保存设置：" + err.Error()
			s.feedback.messages = nil
			s.lastErrSig = ""
			s.Sync()
		}
	})
	s.window.OnClosed(func() { s.window = nil })
	s.window.OnFocus(func() {
		s.refreshSystemPermissions()
		s.Sync()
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
	s.postSync()
}

func (s *Settings) changed() {
	s.error = ""
	root := s.owner
	if root.remoteTerminal != nil {
		root.remoteTerminal.SyncPreferences()
		root.syncRemoteTerminal()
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
	root.postSync()
	s.Sync()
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
	if s.menus.sig != nil {
		for _, sig := range s.menus.sig.menuOpenSigs {
			sig.Set(false)
		}
	}
	s.Sync()
}

func (s *Settings) selectArchiveRetention() {
	s.selectPage("conversation")
	s.settingToReveal = archiveRetentionTitle
	s.Sync()
}

func (s *Settings) applySettingsTheme() *n.Theme {
	c := n.Current()
	if s.owner != nil && s.owner.Saver != nil {
		s.owner.watchStateWriter()
	}
	p := &s.owner.Model.Preferences
	*p = p.Normalized()
	patchSettingsTheme := func(base n.Theme) n.Theme {
		if base.Dark {
			base.Background = style.Hex("#151515")
			base.Surface = style.Hex("#1e1e1e")
			base.Border = style.Hex("#353535")
			base.Selection = style.Hex("#2b2b2b")
		} else {
			base.Background = style.Hex("#fafafa")
			base.Surface = style.Hex("#ffffff")
			base.Border = style.Hex("#dedede")
			base.Selection = style.Hex("#dedede")
		}
		return base
	}
	base := *c.Theme()
	applyAppearance(*p)
	if p.Appearance == "system" || p.Appearance == "" {
		light := patchSettingsTheme(buildShiojiTheme(base, *p, false))
		dark := patchSettingsTheme(buildShiojiTheme(base, *p, true))
		c.SetThemes(&light, &dark)
	} else {
		t := patchSettingsTheme(buildShiojiTheme(base, *p, p.Appearance == "dark"))
		c.SetTheme(&t)
	}
	t := *c.Theme()
	s.syncFeedbackErrors()
	return &t
}

func (s *Settings) syncFeedbackErrors() {
	if s.owner != nil && s.owner.Saver != nil {
		_, err := s.owner.Saver.Result()
		s.saveError = ""
		if err != nil {
			s.saveError = "无法保存设置：" + err.Error()
		}
	}
	s.syncErrorMessage("settings-save", s.saveError)
	otherError := s.error
	if otherError == s.saveError {
		otherError = ""
	}
	s.syncErrorMessage("settings-action", otherError)
	sig := s.saveError + "\x00" + otherError
	if sig != s.lastErrSig {
		s.lastErrSig = sig
		if s.feedbackRev != nil {
			s.feedbackRev.Set(s.feedbackRev.Peek() + 1)
		}
	}
}

func (s *Settings) View() {
	c := n.Current()
	if s.page == "" {
		s.page = "appearance"
	}
	s.ensureSignals()
	s.postFn = c.Post
	n.OnCleanup(func() {
		s.postFn = nil
		if s.shortcutStop != nil {
			s.shortcutStop()
			s.shortcutStop = nil
		}
		if s.updateStop != nil {
			s.updateStop()
			s.updateStop = nil
		}
	})

	initPage, initQuery := s.page, s.query
	if s.sectionSig.Peek() != initPage || s.searchSig.Peek() != initQuery {
		n.Watch(func() [2]string { return [2]string{initPage, initQuery} }, func(next, _ [2]string) {
			if s.sectionSig.Peek() != next[0] {
				s.sectionSig.Set(next[0])
			}
			if s.searchSig.Peek() != next[1] {
				s.searchSig.Set(next[1])
			}
		})
	}

	n.Watch(s.sectionSig.Get, func(next, _ string) {
		if next != s.page {
			s.selectPage(next)
		}
	})
	n.Watch(s.searchSig.Get, func(next, _ string) {
		s.query = next
	})

	n.Watch(s.rev.Get, func(_, _ uint64) {
		s.applySettingsTheme()
	})

	n.Overlay(func() {})
	if s.fontResults == nil {
		s.fontResults = make(chan []n.FontFamily, 1)
		post := c.Post
		go func() {
			families := n.FontFamilies()
			post(func() {
				s.fonts = families
				s.Sync()
			})
		}()
	}

	n.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background)).Children(func() {
		n.Column().Key("settings-navigation").Style(style.Width(184), style.Height(style.Fill), style.Background(settingsNavBackground), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 1, 0, 0)).Children(func() {
			n.Column().Key("settings-navigation-content").Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(16, 8, 24, 16)).Children(func() {
				n.Row().Style(style.Width(style.Fill), style.Height(32)).DragWindow()
				fieldFeedback(n.Row().Key("settings-search-field").Style(style.Width(style.Fill), style.Height(28), style.Padding(0, 8, 0, 8), style.Gap(8), style.Align(style.Center), style.Radius(6), style.Background(style.Palette.Surface))).Children(func() {
					n.Icon(searchIcon).Style(style.Width(16), style.Height(16), style.TextColor(style.Palette.TextMuted))
					n.TextInputBase(s.searchSig).Placeholder("搜索设置").OnTextKey(func(key n.TextKey) bool {
						if key.Key != n.KeyEscape || s.searchSig.Peek() == "" {
							return false
						}
						s.query = ""
						s.searchSig.Set("")
						return true
					}).Key("settings-search").Style(style.Grow(1), style.MinWidth(0), style.Height(24), style.FontSize(12), style.FixedLineHeight(18)).Label("搜索设置")
					n.Show(func() bool { return s.searchSig.Get() != "" }, func() {
						iconButton(closeIcon, "清除设置搜索").Style(style.Width(20), style.Height(20)).KeepFocus().OnClick(func() {
							s.query = ""
							s.searchSig.Set("")
						})
					})
				})
				n.Column().Style(style.Width(style.Fill), style.Margin(12, 0, 0, 0)).Children(func() {
					items := make([]configurationTabItem, 0, len(settingsCategories))
					for _, category := range settingsCategories {
						items = append(items, configurationTabItem{ID: category.id, Label: category.title, Icon: category.icon})
					}
					configurationTabs(s.sectionSig, items, configurationSidebar, false)
				})
				n.Spacer().Style(style.Grow(1))
				version := mygo.App.Version()
				if version == "" {
					version = "开发版"
				}
				n.Text("Shioji "+version).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.Padding(0, 8, 0, 8))
			})
		})
		n.Column().Style(style.Grow(1), style.Height(style.Fill), style.MinWidth(0), style.Overflow(style.Clip)).Children(func() {
			n.Row().Style(style.Width(style.Fill), style.Height(configurationSectionGap), style.NoShrink(true)).DragWindow()
			activeSection := func() string {
				if strings.TrimSpace(s.searchSig.Get()) != "" {
					return "search"
				}
				return s.sectionSig.Get()
			}
			n.DynamicOn(activeSection, func(key string) {
				if key == "about" {
					aboutSelected := func() (string, int) {
						s.rev.Get()
						if !s.licenses {
							return "about", 0
						}
						if s.license >= 0 {
							return fmt.Sprintf("license:%d", s.license), 2
						}
						return "licenses", 1
					}
					configurationTabPanel(aboutSelected, configurationPanelFill, func(_ string) {
						n.ScrollView().Key("settings-page:about").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Label("设置内容").Children(func() {
							n.Column().Style(style.Width(style.Fill), style.Padding(0, configurationInset, configurationSectionGap, configurationInset)).Children(func() {
								settingsPageHeading("关于")
								s.about(n.Untrack(c.Theme))
							})
						})
					}, false).Key("settings-about-panel")
					return
				}
				n.ScrollView().Key("settings-page:"+key).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Label("设置内容").Children(func() {
					n.Column().Style(style.Width(style.Fill), style.Padding(0, configurationInset, configurationSectionGap, configurationInset)).Children(func() {
						if key == "search" {
							settingsPageHeading("搜索设置")
							n.DynamicOn(func() string { return strings.ToLower(strings.TrimSpace(s.searchSig.Get())) }, func(_ string) {
								s.search(n.Untrack(c.Theme))
							})
							return
						}
						title := ""
						for _, category := range settingsCategories {
							if category.id == key {
								title = category.title
							}
						}
						settingsPageHeading(title)
						switch key {
						case "appearance":
							s.appearance(n.Untrack(c.Theme))
						case "conversation":
							s.conversation(n.Untrack(c.Theme))
						case "notifications":
							s.notifications(n.Untrack(c.Theme))
						case "shortcuts", "input":
							s.shortcuts(n.Untrack(c.Theme))
						}
					})
				})
			})
		})
	})

	n.DynamicOn(func() uint64 { return s.feedbackRev.Get() }, func(_ uint64) {
		s.owner.renderMessageOverlay(n.Untrack(c.Theme), &s.feedback, "设置")
	})
}

func (s *Settings) syncErrorMessage(id, message string) {
	now := time.Now()
	if c := n.TryCurrent(); c != nil {
		now = c.Now()
	}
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
	s.feedback.put(f, now, false)
}

func settingsPageHeading(title string) {
	n.Row().Style(style.Margin(0, -configurationInset, configurationHeadingGap), style.Padding(0, configurationInset, 0, configurationInset)).DragWindow().Children(func() {
		n.Text(title).Style(style.FontSize(configurationTitleSize), style.FontWeight(400), style.FixedLineHeight(configurationTitleLine))
	})
}

func settingsHeading(_ *n.Theme, label string) n.Element {
	return configurationSectionTitle(label).Style(style.TextColor(style.Palette.Text), style.Margin(0, 0, 8, 0))
}

func settingsGroup(_ *n.Theme, build func()) {
	n.Column().Style(style.Width(style.Fill)).Children(build)
}

func settingsRow(_ *n.Theme, label string, build func()) n.Element {
	return configurationFormRow(label, configurationSettingsForm, build)
}

func (s *Settings) row(label string, build func()) {
	s.revealSetting(label, settingsRow(nil, label, build))
}

func (s *Settings) revealSetting(label string, target n.Element) {
	c := n.Current()
	alpha := n.NewAnimated(0, nonMotionAnimation(400*time.Millisecond))
	var cancelFade func()
	stopFade := func() {
		if cancelFade != nil {
			cancelFade()
			cancelFade = nil
		}
	}
	n.OnCleanup(stopFade)

	trigger := func() {
		if s.settingToReveal == "" || s.settingToReveal != label {
			return
		}
		align := style.Center
		if label == archiveRetentionTitle {
			align = style.Start
		}
		target.ScrollIntoView(n.ScrollIntoViewOptions{Align: align})
		s.settingToReveal = ""
		s.highlightedSetting = label
		s.highlightUntil = c.Now().Add(1200 * time.Millisecond)
		stopFade()
		alpha.Jump(.55)
		cancelFade = c.After(800*time.Millisecond, func() {
			cancelFade = nil
			alpha.Set(0)
		})
	}
	n.Watch(s.rev.Get, func(_, _ uint64) {
		trigger()
	})
	target.Style(style.Dynamic(func() style.Attr {
		a := alpha.Get()
		if a <= 0.001 {
			return style.Attr{}
		}
		return style.Of(
			style.Background(style.Palette.Selection.Alpha(a)),
			style.Radius(6),
			style.Margin(0, -6),
			style.Padding(0, 6),
		)
	}))
}

func (s *Settings) pickerDyn(t *n.Theme, label string, value func() string, choices func() []menuChoice) {
	s.choicePickerDyn(t, label, "设置"+label, value, nil, choices)
}

func (s *Settings) choicePickerDyn(t *n.Theme, id, label string, value func() string, disabled func() bool, choices func() []menuChoice) {
	button := configurationChoiceFieldDyn(label, value, disabled).Key("settings-picker:"+id).Style(style.Width(160), style.Background(colorCodeSurface), style.BorderWidth(0), style.BorderColor(style.Transparent))
	s.menus.choiceMenuDyn(t, "settings:"+id, button, choices)
}

func archiveRetentionLabel(days int) string {
	if days == 0 {
		return "永久保留"
	}
	return fmt.Sprintf("%d 天", days)
}

func (s *Settings) archiveRetentionKey() string {
	m := s.owner.Model
	var b strings.Builder
	for _, device := range m.ArchiveRetentionDevices() {
		b.WriteString(device.ConnectionID)
		b.WriteByte('|')
		b.WriteString(device.DeviceID)
		b.WriteByte('|')
		b.WriteString(device.Name)
		b.WriteByte('|')
		if device.Connected {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
		if device.Supported {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
		if device.Policy != nil {
			fmt.Fprintf(&b, "|%d", device.Policy.Days)
		} else {
			b.WriteString("|nil")
		}
		if change, pending := m.ArchivePolicyChanges[device.DeviceID]; pending {
			fmt.Fprintf(&b, "|p:%d:%s", change.Days, change.Error)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func (s *Settings) archiveRetention(t *n.Theme) {
	m := s.owner.Model
	settingsHeading(t, archiveRetentionTitle)
	n.DynamicOn(func() string {
		s.rev.Get()
		return s.archiveRetentionKey()
	}, func(_ string) {
		for _, device := range m.ArchiveRetentionDevices() {
			device := device
			n.Column().Key("archive-retention:" + device.ConnectionID).Style(style.Width(style.Fill)).Children(func() {
				value := "待确认"
				if device.Policy != nil {
					value = archiveRetentionLabel(device.Policy.Days)
					if !device.Connected {
						value = "上次确认 " + value
					}
				}
				s.row(device.Name, func() {
					var choices []menuChoice
					for _, days := range []int{7, 14, 30, 0} {
						days := days
						choices = append(choices, menuChoice{id: fmt.Sprint(days), name: archiveRetentionLabel(days), checked: device.Policy != nil && device.Policy.Days == days, choose: func() {
							if err := m.SetDeviceArchiveRetention(device.DeviceID, days); err != nil {
								s.error = err.Error()
								s.Sync()
								return
							}
							s.changed()
						}})
					}
					s.choicePickerDyn(t, "retention:"+device.ConnectionID, "设置"+archiveRetentionTitle+" · "+device.Name, func() string { return value }, func() bool { return !device.CanSet() }, func() []menuChoice { return choices })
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
					n.Text(status).Style(style.Width(style.Fill), style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.Margin(4, 0, 0, 0))
				}
			})
		}
	})
	n.Text("各设备按自己的保留期清理归档。从归档时起计时，到期永久删除会话和工作区，保留原项目文件。").Style(style.Width(style.Fill), style.FontSize(11), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.Margin(8, 0, 0, 0))
}

func (s *Settings) appearance(t *n.Theme) {
	c := n.Current()
	p := &s.owner.Model.Preferences
	s.revealSetting("主题", settingsHeading(t, "主题"))
	n.Row().Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
		for _, item := range []struct {
			id, label string
			icon      *n.SVG
		}{{"light", "浅色", settingsSun}, {"dark", "深色", settingsMoon}, {"system", "跟随系统", monitor}} {
			item := item
			isSelected := func() bool {
				s.rev.Get()
				return p.Appearance == item.id
			}
			button := control(8).Key("theme:"+item.id).Style(
				style.Grow(1),
				style.MinWidth(0),
				style.Padding(4),
				style.Radius(8),
				style.Background(style.Palette.Surface),
				style.TextColor(style.Palette.Text),
				style.BorderWidth(1),
				style.BorderColor(func() style.Color {
					if isSelected() {
						return style.Palette.Text
					}
					return style.Palette.Border
				}),
			).Label("外观" + item.label).Checked(isSelected).Role(n.RoleRadio)
			button.Children(func() {
				n.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					n.Column().Style(style.Width(style.Fill), style.Height(132), style.Radius(4), style.Overflow(style.Clip)).Draw(func(paint *n.Painter, r n.Rect) { drawThemeSample(paint, r, item.id) })
					n.Row().Style(style.Width(style.Fill), style.Padding(0, 4, 0, 4), style.Align(style.Baseline)).Children(func() {
						inlineIconText(item.icon, item.label, n.Font{Family: n.Untrack(c.Theme).Font, Size: 12, Weight: 400}, 14, 6, style.Palette.Text).Style(style.Grow(1))
						n.Show(isSelected, func() {
							inlineSymbol(check, item.label, n.Font{Family: n.Untrack(c.Theme).Font, Size: 12, Weight: 400}, 12, style.Palette.Text)
						})
					})
				})
			})
			button.OnClick(func() {
				p.Appearance = item.id
				s.changed()
			})
		}
	})
	n.Column().Style(style.Width(style.Fill), style.Margin(configurationSectionGap, 0, 0, 0)).Children(func() {
		settingsHeading(t, "文字")
		settingsGroup(t, func() {
			s.row("界面字体", func() { s.fontPicker(t, false) })
			s.row("回复字号", func() {
				s.pickerDyn(t, "回复字号", func() string {
					s.rev.Get()
					return fmt.Sprintf("%d px", p.ReplySize)
				}, func() []menuChoice {
					choices := make([]menuChoice, 0, 9)
					for size := 12; size <= 20; size++ {
						size := size
						choices = append(choices, menuChoice{id: fmt.Sprint(size), name: fmt.Sprintf("%d px", size), checked: p.ReplySize == size, choose: func() { p.ReplySize = size; s.changed() }})
					}
					return choices
				})
			})
			s.row("代码字体", func() { s.fontPicker(t, true) })
		})
	})
	n.Column().Style(style.Width(style.Fill), style.Margin(configurationSectionGap, 0, 0, 0), style.Radius(8), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Overflow(style.Clip)).Children(func() {
		n.Row().Style(style.Height(32), style.Padding(0, 14, 0, 14), style.Width(style.Fill), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			n.Text("对话预览").Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.Grow(1))
			n.Text(func() string {
				s.rev.Get()
				norm := p.Normalized()
				theme := replyTheme(norm)
				codeSize := int(theme.CodeSize*theme.FontSize + .5)
				return fmt.Sprintf("%d px · %s %d px", norm.ReplySize, norm.CodeFont, codeSize)
			}).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
		})
		n.Column().Style(style.Width(style.Fill), style.Padding(14, 16, 16, 16)).Children(func() {
			n.DynamicOn(func() settingsPreviewKey {
				s.rev.Get()
				norm := p.Normalized()
				return settingsPreviewKey{
					appearance: norm.Appearance,
					dark:       c.Theme().Dark,
					uiFont:     norm.InterfaceFont,
					codeFont:   norm.CodeFont,
					replySize:  norm.ReplySize,
				}
			}, func(_ settingsPreviewKey) {
				s.preview.Theme = replyTheme(p.Normalized())
				markdown.View("旋转只改变局部结构，节点的大小顺序保持不变。\n\n```go\nfunc rotateLeft(root *Node) *Node { /* … */ }\n```", &s.preview).Style(style.Width(style.Fill))
			})
		})
	})
	n.Column().Style(style.Width(style.Fill), style.Margin(configurationSectionGap, 0, 0, 0)).Children(func() {
		settingsHeading(t, "终端")
		settingsGroup(t, func() {
			s.row("终端字体", func() { s.terminalFontPicker(t) })
			s.row("终端字号", func() {
				s.pickerDyn(t, "终端字号", func() string {
					s.rev.Get()
					return fmt.Sprintf("%d px", p.TerminalFontSize)
				}, func() []menuChoice {
					choices := make([]menuChoice, 0, app.MaxTerminalFontSize-app.MinTerminalFontSize+1)
					for size := app.MinTerminalFontSize; size <= app.MaxTerminalFontSize; size++ {
						size := size
						choices = append(choices, menuChoice{
							id:      fmt.Sprint(size),
							name:    fmt.Sprintf("%d px", size),
							checked: p.TerminalFontSize == size,
							choose:  func() { p.TerminalFontSize = size; s.changed() },
						})
					}
					return choices
				})
			})
		})
	})
	n.Column().Style(style.Width(style.Fill), style.Margin(configurationSectionGap, 0, 0, 0), style.Radius(8), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Overflow(style.Clip)).Children(func() {
		n.Row().Style(style.Height(32), style.Padding(0, 14, 0, 14), style.Width(style.Fill), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			n.Text("终端预览").Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.Grow(1))
			n.Text(func() string {
				s.rev.Get()
				norm := p.Normalized()
				return fmt.Sprintf("%s %d px", norm.EffectiveTerminalFont(), norm.TerminalFontSize)
			}).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
		})
		termPalette := func() *terminalThemeColors {
			s.rev.Get()
			if c.Theme().Dark {
				return &terminalThemeColors{bg: sshTerminalDark.Background, fg: sshTerminalDark.Foreground}
			}
			return &terminalThemeColors{bg: sshTerminalLight.Background, fg: sshTerminalLight.Foreground}
		}
		termLineStyle := style.Dynamic(func() style.Attr {
			s.rev.Get()
			norm := p.Normalized()
			termFamily := norm.EffectiveTerminalFont() + ", monospace"
			termSize := float32(norm.TerminalFontSize)
			termLine := termSize * 1.45
			pal := termPalette()
			return style.Of(
				style.Font(termFamily),
				style.FontSize(termSize),
				style.FixedLineHeight(termLine),
				style.TextColor(pal.fg),
				style.SingleLine(true),
				style.Ellipsis("…"),
			)
		})
		n.Column().Style(
			style.Width(style.Fill),
			style.Padding(12, 16, 14, 16),
			style.Gap(2),
			style.Background(func() style.Color { return termPalette().bg }),
		).Children(func() {
			n.Text(" ~/shioji  main").Style(termLineStyle)
			n.Text("❯ git status -sb  # 终端字体与图标预览").Style(termLineStyle)
		})
	})
	n.Column().Style(style.Width(style.Fill), style.Margin(configurationSectionGap, 0, 0, 0)).Children(func() {
		settingsHeading(t, "动态效果")
		settingsGroup(t, func() {
			s.row("减少动态效果", func() {
				s.pickerDyn(t, "减少动态效果", func() string {
					s.rev.Get()
					if p.ReduceMotion {
						return "开启"
					}
					return "跟随系统"
				}, func() []menuChoice {
					return []menuChoice{
						{id: "system", name: "跟随系统", checked: !p.ReduceMotion, choose: func() { p.ReduceMotion = false; s.changed() }},
						{id: "reduce", name: "开启", checked: p.ReduceMotion, choose: func() { p.ReduceMotion = true; s.changed() }},
					}
				})
			})
		})
	})
}

type terminalThemeColors struct {
	bg, fg style.Color
}

func (s *Settings) conversation(t *n.Theme) {
	p := &s.owner.Model.Preferences
	n.Column().Style(style.Width(style.Fill)).Children(func() {
		settingsHeading(t, "历史与显示")
		settingsGroup(t, func() {
			s.row("每次加载轮次", func() {
				s.pickerDyn(t, "每次加载轮次", func() string {
					s.rev.Get()
					return fmt.Sprintf("%d 轮", p.HistoryPageRounds)
				}, func() []menuChoice {
					choices := make([]menuChoice, 0, 5)
					for _, count := range []int{5, 10, 20, 50, 100} {
						count := count
						choices = append(choices, menuChoice{id: fmt.Sprint(count), name: fmt.Sprintf("%d 轮", count), checked: p.HistoryPageRounds == count, choose: func() { p.HistoryPageRounds = count; s.changed() }})
					}
					return choices
				})
			})
			s.row("自动展开最新工具调用", func() {
				expandSig := n.NewSignal(!p.CollapseLatestTools)
				n.Watch(func() bool {
					s.rev.Get()
					return !p.CollapseLatestTools
				}, func(on, _ bool) {
					expandSig.Set(on)
				})
				configurationSwitch(expandSig).Label("自动展开最新工具调用开关").OnChange(func() {
					p.CollapseLatestTools = !expandSig.Peek()
					s.changed()
				})
			})
		})
	})
	retention := n.Column().Key("archive-retention-settings").Style(style.Width(style.Fill), style.Margin(configurationSectionGap, 0, 0, 0))
	s.revealSetting(archiveRetentionTitle, retention)
	retention.Children(func() {
		s.archiveRetention(t)
	})
}

func drawThemeSample(p *n.Painter, r n.Rect, kind string) {
	light, dark := style.Hex("#ffffff"), style.Hex("#191919")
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
	navColor := style.Hex("#ededed")
	if kind == "dark" {
		navColor = style.Hex("#111111")
	}
	p.Fill(nav, navColor, 0)
	for i := 0; i < 3; i++ {
		p.Fill(n.Rect{X: r.X + 7, Y: r.Y + 12 + float32(i)*10, W: max(8, nav.W-14), H: 4}, style.Hex("#999999"), 2)
	}
	x := r.X + nav.W + 12
	ink := style.Hex("#777777")
	if kind == "dark" {
		ink = style.Hex("#bdbdbd")
	}
	for i := 0; i < 3; i++ {
		width := (r.W - nav.W - 24) * []float32{.62, 1, .78}[i]
		p.Fill(n.Rect{X: x, Y: r.Y + 14 + float32(i)*11, W: max(4, width), H: 3}, ink, 1.5)
	}
	box := n.Rect{X: x, Y: r.Y + r.H - 26, W: max(4, r.W-nav.W-24), H: 16}
	fill := style.Hex("#eeeeee")
	if kind == "dark" {
		fill = style.Hex("#2b2b2b")
	}
	p.Fill(box, fill, 3)
	if kind == "system" {
		right := box.X + box.W
		box.X = max(box.X, r.X+r.W/2)
		box.W = max(0, right-box.X)
		p.Fill(box, style.Hex("#2b2b2b"), 0)
	}
}

func (s *Settings) fontPicker(t *n.Theme, code bool) {
	p := &s.owner.Model.Preferences
	label := "界面字体"
	if code {
		label = "代码字体"
	}
	s.pickerDyn(t, label, func() string {
		s.rev.Get()
		value := p.InterfaceFont
		if code {
			value = p.CodeFont
		}
		if value == "system-ui" {
			return "系统字体"
		}
		return value
	}, func() []menuChoice {
		value := p.InterfaceFont
		if code {
			value = p.CodeFont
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
		return choices
	})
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

func (s *Settings) terminalFontPicker(t *n.Theme) {
	p := &s.owner.Model.Preferences
	s.pickerDyn(t, "终端字体", func() string {
		s.rev.Get()
		if p.TerminalFont == "" {
			return "跟随代码字体"
		}
		return p.TerminalFont
	}, func() []menuChoice {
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
		return choices
	})
}

func bindingLabel(binding string) string {
	return strings.NewReplacer("Cmd+", "⌘ ", "Shift+", "⇧ ", "Ctrl+", "⌃ ", "Alt+", "⌥ ", "Enter", "↩").Replace(binding)
}

func (s *Settings) shortcuts(t *n.Theme) {
	c := n.Current()
	p := &s.owner.Model.Preferences
	n.Row().Style(style.Width(style.Fill), style.Height(configurationSectionHeader), style.Align(style.Start)).Children(func() {
		n.Text("消息输入").Style(style.FontSize(configurationSectionSize), style.FontWeight(500), style.FixedLineHeight(configurationTitleLine), style.Grow(1))
		configurationAction("恢复默认按键").Style(style.MarginEnd(-8)).OnClick(func() {
			p.Shortcuts = app.DefaultShortcuts()
			s.shortcutNotice = ""
			if s.shortcutStop != nil {
				s.shortcutStop()
				s.shortcutStop = nil
			}
			s.changed()
		})
	})
	items := []struct {
		id, label string
		value     *string
	}{
		{"send", "发送或加入队列", &p.Shortcuts.Send},
		{"newline", "换行", &p.Shortcuts.Newline},
		{"steer", "立即介入当前轮", &p.Shortcuts.Steer},
	}
	settingsGroup(t, func() {
		for _, item := range items {
			item := item
			s.row(item.label, func() {
				font := n.Font{Family: n.Untrack(c.Theme).Font, Size: configurationValueSize, Weight: 400}
				labelFn := func() string {
					s.rev.Get()
					return bindingLabel(*item.value)
				}
				button := control(configurationFieldRadius).Key("shortcut:"+item.id).Style(style.Height(configurationControlHeight), style.Padding(0, configurationFieldInset, 0, configurationFieldInset), style.Background(colorCodeSurface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Radius(configurationFieldRadius)).Label("修改" + item.label + "按键").Children(func() {
					n.Row().Style(
						style.Gap(6),
						style.Align(style.Baseline),
						style.Y(func() float32 { return inlineCenterOffset(labelFn(), font) }),
					).Children(func() {
						n.Text(labelFn).Style(style.FontSize(configurationValueSize), style.FixedLineHeight(configurationTextLine))
						inlineSymbol(chevron, n.Untrack(labelFn), font, 12, style.Palette.TextMuted)
					})
				})
				s.menus.choiceMenuDyn(t, "binding:"+item.id, button, func() []menuChoice {
					current := *item.value
					choices := make([]menuChoice, 0, len(app.ComposerBindings))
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
							if s.shortcutStop != nil {
								s.shortcutStop()
								s.shortcutStop = nil
							}
							if swappedWith != "" {
								s.shortcutNotice = fmt.Sprintf("已与「%s」互换按键", swappedWith)
								s.shortcutNoticeUntil = c.Now().Add(3 * time.Second)
								s.shortcutStop = c.After(3*time.Second, func() {
									s.shortcutStop = nil
									s.shortcutNotice = ""
									s.Sync()
								})
							} else {
								s.shortcutNotice = ""
							}
							s.changed()
						}})
					}
					return choices
				})
			})
		}
	})
	n.Text(func() string {
		s.rev.Get()
		if s.shortcutNotice != "" && c.Now().Before(s.shortcutNoticeUntil) {
			return s.shortcutNotice
		}
		return "选择已被占用的按键时将自动与原动作互换"
	}).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.Margin(8, 0, 0, 0))

	n.Column().Style(style.Width(style.Fill), style.Margin(configurationSectionGap, 0, 0, 0)).Children(func() {
		settingsHeading(t, "会话导航")
		settingsGroup(t, func() {
			for _, item := range []struct{ label, key string }{{"新建会话", "⌘ N"}, {"搜索会话", "⌘ K"}, {"下一个待处理", "⌘ ⇧ J"}, {"返回上一个会话", "⌘ ⇧ H"}} {
				item := item
				s.row(item.label, func() {
					n.Text(item.key).Style(style.FontSize(configurationValueSize), style.FixedLineHeight(configurationTextLine), style.Padding(2, 8), style.Background(colorCodeSurface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Radius(5))
				})
			}
		})
	})
}

func settingsLinkContent(t *n.Theme, label, action string) {
	settingsLinkContentDyn(t, label, func() string { return action })
}

func settingsLinkContentDyn(t *n.Theme, label string, action func() string) {
	font := n.Font{Family: t.Font, Size: 13, Weight: 400}
	n.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Baseline), style.Y(inlineCenterOffset(label, font))).Children(func() {
		n.Text(label).Style(style.FontSize(13), style.FixedLineHeight(20), style.Grow(1))
		n.Text(action).Style(style.FontSize(12), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted))
		inlineSymbol(disclosureRight, n.Untrack(action), n.Font{Family: t.Font, Size: 12, Weight: 400}, 13, style.Palette.TextMuted)
	})
}

func (s *Settings) about(t *n.Theme) {
	if s.licenses {
		s.licenseView(t)
		return
	}
	n.Text("Shioji").Style(style.FontSize(32), style.FontWeight(500), style.FixedLineHeight(40), style.Margin(8, 0, 0, 0))
	n.Text("潮路 / しおじ").Style(style.FontSize(13), style.FixedLineHeight(configurationTextLine), style.TextColor(style.Palette.TextMuted), style.Margin(4, 0, 0, 0))
	version := mygo.App.Version()
	if version == "" {
		version = "开发版"
	}
	s.revealSetting("版本", n.Text("版本 "+version).Style(style.FontSize(configurationValueSize), style.FixedLineHeight(configurationTextLine), style.TextColor(style.Palette.TextMuted), style.Margin(16, 0, 0, 0)))
	s.appUpdateSettings(t)
	n.Column().Key("full-disk-access").Style(style.Width(style.Fill), style.Margin(configurationSectionGap, 0, 0, 0)).Children(func() {
		s.fullDiskAccessSetting(t)
	})
	n.Column().Style(style.Width(style.Fill), style.Margin(configurationSectionGap, 0, 0, 0)).Children(func() {
		settingsHeading(t, "信息")
		settingsGroup(t, func() {
			platform := "macOS · Apple Silicon"
			if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
				platform = runtime.GOOS + " · " + runtime.GOARCH
			}
			s.row("运行平台", func() {
				n.Text(platform).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			})
			button := configurationRowControl(6).Key("open-licenses").Style(style.Height(configurationRowHeight)).Label("查看第三方许可").Children(func() {
				settingsLinkContent(t, "第三方许可", "查看")
			})
			s.revealSetting("第三方许可", button)
			n.Column().Style(style.Width(style.Fill), style.Height(.5), style.Background(style.Palette.Border))
			button.OnClick(func() {
				s.licenses = true
				s.Sync()
			})
		})
	})
}

func (s *Settings) search(t *n.Theme) {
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
		entry := entry
		category := settingsCategories[slices.IndexFunc(settingsCategories, func(x settingsCategory) bool { return x.id == entry.page })]
		if !strings.Contains(strings.ToLower(entry.label+" "+category.title+" "+entry.keywords), query) {
			continue
		}
		found = true
		label := category.title + " · " + entry.label
		configurationRowControl(6).Key("search:"+entry.page+":"+entry.label).Style(style.Justify(style.Start), style.Height(configurationRowHeight)).Label(label).Children(func() {
			inlineIconText(category.icon, label, n.Font{Family: t.Font, Size: configurationLabelSize, Weight: 400}, 16, 8, style.Palette.Text)
		}).OnClick(func() {
			s.selectPage(entry.page)
			s.settingToReveal = entry.label
			if entry.label == "通知" {
				s.settingToReveal = "系统通知"
			}
			s.Sync()
		})
	}
	if !found {
		n.Text("没有匹配的设置").Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
	}
}
