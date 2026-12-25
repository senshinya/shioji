package ui

import (
	"encoding/json"
	"errors"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"path"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"strconv"
	"strings"
	"time"
)

type directoryPhase uint8

const (
	directoryLoading directoryPhase = iota
	directoryReady
	directoryFailed
	directoryClosing
)

type directoryPicker struct {
	key, device, epoch, title           string
	input, selected, message, requested string
	page                                domain.DirectoryPage
	history                             []string
	scroll                              map[string]*n.ScrollState
	hidden, executables                 bool
	loadedHidden                        bool
	phase                               directoryPhase
	closingFrom                         directoryPhase
	request                             uint64
	index                               int
	closed                              time.Time
	valid                               func() bool
	apply                               func([]string)
}

var openWorkspaceDirectoryDialog = mygo.Dialog.Open
var directoryUpIcon = svg("M10 18V4M4 10l6-6 6 6")
var directoryHomeIcon = svg("M2 8.25l8-7 8 7M4 7.25v10h12V7.25M8 17.25v-6h4v6")
var directoryHiddenIcon = svg("M2 10s3-5 8-5 8 5 8 5-3 5-8 5-8-5-8-5zM12.5 10a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0M3 3l14 14")
var directoryVisibleIcon = svg("M2 10s3-5 8-5 8 5 8 5-3 5-8 5-8-5-8-5zM12.5 10a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0")

const (
	directoryListInset   = 8
	directoryRowIconSize = 16
	// Center the 28-DIP targets over the directory rows' 16-DIP icon column.
	directoryActionInset = configurationDialogInset - (configurationControlHeight-directoryRowIconSize)/2
	// The back and folder paths begin at x=7 and x=2 in their 20-unit viewBoxes.
	directoryNavigationInset = directoryActionInset - (7-2)*directoryRowIconSize/20
)

const directoryHeaderHeight = 44

func (v *View) chooseRemoteWorkspaceDirectory(extra bool) {
	key, request := v.remoteWorkspaceConnection, v.remoteWorkspaceRequest
	title := "选择主目录"
	if extra {
		title = "选择附加目录"
	}
	v.chooseWorkspaceDirectory(key, title, v.remoteWorkspacePath, extra, func() bool {
		return v.remoteWorkspaceOpen && !v.remoteWorkspaceBusy && v.remoteWorkspaceConnection == key && v.remoteWorkspaceRequest == request
	}, func(paths []string) {
		if !extra {
			v.remoteWorkspacePath = paths[0]
			if strings.TrimSpace(v.remoteWorkspaceName) == "" {
				v.remoteWorkspaceName = path.Base(paths[0])
			}
			v.bump(v.signals().overlayRev, v.signals().devicesRev)
			v.Sync()
			return
		}
		current := strings.TrimSpace(v.remoteWorkspaceExtra)
		for _, folder := range paths {
			duplicate := folder == v.remoteWorkspacePath
			for _, old := range strings.Split(current, "\n") {
				if strings.TrimSpace(old) == folder {
					duplicate = true
				}
			}
			if duplicate {
				continue
			}
			if current != "" {
				current += "\n"
			}
			current += folder
		}
		v.remoteWorkspaceExtra = current
		v.bump(v.signals().overlayRev, v.signals().devicesRev)
		v.Sync()
	}, func(err error) {
		v.remoteWorkspaceError = err.Error()
		v.bump(v.signals().overlayRev, v.signals().devicesRev)
	})
}

func (v *View) chooseWorkspaceDirectory(key, title, current string, multiple bool, valid func() bool, apply func([]string), failed func(error)) {
	if key == "local" {
		paths, err := openWorkspaceDirectoryDialog(mygo.OpenDialogOptions{Parent: v.nativeWindow, Title: title, DefaultPath: current, Directory: true, Multiple: multiple})
		if !valid() {
			return
		}
		if err != nil {
			failed(err)
		} else if len(paths) > 0 {
			apply(paths)
		}
		return
	}
	state := v.deviceState(key)
	p := &directoryPicker{key: key, device: v.Model.ConnectionDeviceID(key), epoch: state.ConnectionEpoch, title: title, valid: valid, apply: apply}
	v.directoryPicker = p
	start := ""
	if path.IsAbs(current) {
		start = path.Dir(current)
		p.selected = current
	}
	v.readDirectory(p, start, 0, 0)
	v.bump(v.signals().overlayRev)
	v.Sync()
}
func (v *View) directoryCurrent(p *directoryPicker) bool {
	return v.directoryPicker == p && p.phase != directoryClosing && p.valid() && v.Model.ConnectionDeviceID(p.key) == p.device && v.deviceState(p.key).ConnectionEpoch == p.epoch
}
func (v *View) readDirectory(p *directoryPicker, name string, offset, direction int) {
	if !v.directoryCurrent(p) {
		return
	}
	p.request++
	request := p.request
	p.phase, p.message = directoryLoading, ""
	if offset == 0 {
		p.input = name
		p.requested = name
		p.index += direction
	}
	state := v.deviceState(p.key)
	if !state.Connected {
		p.phase, p.message = directoryFailed, "设备已断开"
		v.bump(v.signals().overlayRev)
		v.Sync()
		return
	}
	if state.WorkerMinor < 23 {
		p.phase, p.message = directoryFailed, "更新设备执行服务后才能浏览目录"
		v.bump(v.signals().overlayRev)
		v.Sync()
		return
	}
	v.bump(v.signals().overlayRev)
	v.Sync()
	q := protocol.DirectoryQuery{Path: name, Offset: offset, Hidden: p.hidden, Executables: p.executables}
	if !v.do(app.Job{ConnectionID: p.key, Method: "device.directories", Input: q, Apply: func(_ *app.Model, body json.RawMessage, err error) {
		if !v.directoryCurrent(p) || p.request != request {
			return
		}
		if !v.deviceState(p.key).Connected {
			err = errors.New("设备已断开")
		}
		var page domain.DirectoryPage
		if err == nil && (json.Unmarshal(body, &page) != nil || !path.IsAbs(page.Path) || !path.IsAbs(page.Home)) {
			err = errors.New("设备返回的目录无效")
		}
		if err != nil {
			p.phase, p.message = directoryFailed, err.Error()
			v.bump(v.signals().overlayRev)
			v.Sync()
			return
		}
		if offset > 0 {
			if page.Path != p.page.Path {
				p.phase, p.message = directoryFailed, "目录已改变，请重新读取"
				v.bump(v.signals().overlayRev)
				v.Sync()
				return
			}
			// Directory contents may change between offset-based pages. Keep
			// one native row per device path if the next page overlaps.
			entries := append([]domain.DirectoryEntry(nil), p.page.Entries...)
			seen := make(map[string]bool, len(entries)+len(page.Entries))
			for _, entry := range entries {
				seen[entry.Path] = true
			}
			for _, entry := range page.Entries {
				if !seen[entry.Path] {
					entries = append(entries, entry)
					seen[entry.Path] = true
				}
			}
			page.Entries = entries
		}
		found := p.selected == page.Path
		for _, entry := range page.Entries {
			found = found || entry.Path == p.selected
		}
		if !found {
			p.selected = ""
		}
		p.page, p.input, p.phase = page, page.Path, directoryReady
		p.loadedHidden = q.Hidden
		v.bump(v.signals().overlayRev)
		v.Sync()
	}}) {
		p.phase, p.message = directoryFailed, "设备操作繁忙，请重试"
		v.bump(v.signals().overlayRev)
		v.Sync()
	}
}
func (v *View) navigateDirectory(p *directoryPicker, name string, direction int) {
	if p.page.Path != "" && p.page.Path != name {
		p.history = append(p.history, p.page.Path)
	}
	p.selected = ""
	v.readDirectory(p, name, 0, direction)
}
func (v *View) closeDirectoryPicker(p *directoryPicker) {
	if v.directoryPicker != p || p.phase == directoryClosing {
		return
	}
	p.closingFrom = p.phase
	p.phase, p.closed = directoryClosing, migrationNow()
	if c := n.TryCurrent(); c != nil {
		if c.Preferences().ReduceMotion {
			v.directoryPicker = nil
		} else {
			c.After(160*time.Millisecond, func() {
				if v.directoryPicker == p {
					v.directoryPicker = nil
					v.bump(v.signals().overlayRev)
					v.Sync()
				}
			})
		}
	} else {
		v.directoryPicker = nil
	}
	v.bump(v.signals().overlayRev)
	v.Sync()
}
func (v *View) directoryDialog(t *n.Theme) {
	n.DynamicOn(func() *directoryPicker {
		_ = v.signals().overlayRev.Get()
		_ = v.signals().devicesRev.Get()
		_ = v.signals().welcomeRev.Get()
		_ = v.signals().workspaceEditorRev.Get()
		p := v.directoryPicker
		if p == nil {
			return nil
		}
		if !p.valid() {
			return nil
		}
		return p
	}, func(_ *directoryPicker) {
		c := n.Current()
		p := v.directoryPicker
		if p == nil || !p.valid() {
			return
		}
		size := c.Size()
		openSig := n.NewSignal(true)
		n.Watch(func() [2]uint64 {
			return [2]uint64{v.signals().overlayRev.Get(), v.signals().devicesRev.Get()}
		}, func(_, _ [2]uint64) {
			if v.directoryPicker != p {
				openSig.Set(false)
				return
			}
			if !p.valid() {
				v.directoryPicker = nil
				openSig.Set(false)
				v.bump(v.signals().overlayRev)
				return
			}
			if p.phase == directoryClosing {
				openSig.Set(false)
				return
			}
			if v.deviceState(p.key).ConnectionEpoch != p.epoch || !v.deviceState(p.key).Connected {
				if p.phase != directoryFailed || p.message != "设备连接已改变，请重新打开目录选择器" {
					p.phase, p.message = directoryFailed, "设备连接已改变，请重新打开目录选择器"
					v.bump(v.signals().overlayRev)
				}
			}
		})
		n.Watch(openSig.Get, func(on, was bool) {
			if was && !on {
				v.closeDirectoryPicker(p)
			}
		})
		inputSig := v.stringSignal("directory-input:"+p.key+":"+p.epoch, &p.input)
		closingFn := func() bool {
			_ = v.signals().overlayRev.Get()
			return p.phase == directoryClosing
		}
		dialogLabel := "远程文件夹选择器"
		if p.executables {
			dialogLabel = "远程可执行文件选择器"
		}
		n.DialogBase(openSig, func(backdrop, panel n.Element) {
			backdrop.Style(
				s.Background(s.RGBA(0, 0, 0, dialogBackdropOpacity)),
				s.Enter(s.Opacity(0)),
				s.Exit(s.Opacity(0)),
				n.Animate(&n.Transition{Opacity: true, Animation: motionAnimation(180 * time.Millisecond)}),
			)
			dialogSurface(panel, t).Style(
				s.Width(func() float32 { return min(float32(640), size.Get().Width-48) }),
				s.Height(func() float32 { return min(float32(444), size.Get().Height-48) }),
				s.Overflow(s.Clip),
				fadeStyle(180 * time.Millisecond),
			).IgnoreInput(closingFn).AccessHidden(closingFn).Label(dialogLabel)
			panel.Children(func() {
				// Header stays fixed while only the directory list slides.
				n.Row().Style(s.Width(s.Fill), s.Height(directoryHeaderHeight), s.Padding(0, directoryActionInset, 0, configurationDialogInset), s.Gap(12), s.Align(s.Center)).Children(func() {
					n.Row().Style(s.Grow(1), s.Gap(12), s.Align(s.Baseline)).Children(func() {
						n.Text(func() string {
							_ = v.signals().overlayRev.Get()
							return p.title
						}).Style(s.FontSize(14), s.FontWeight(500), s.FixedLineHeight(20), s.Grow(1))
						name := v.Model.DeviceName(p.device)
						inlineIconText(monitor, name, n.Font{Family: t.Font, Size: 12, Weight: 400}, 16, 8, s.Palette.TextMuted)
					})
					iconButton(closeIcon, "关闭目录选择器").OnClick(func() {
						v.closeDirectoryPicker(p)
					})
				})
				// Path bar stays fixed.
				v.directoryLocation(t, p, inputSig)
				// Only the directory list slides horizontally on navigation.
				n.Column().Style(s.Width(s.Fill), s.MinHeight(0), s.Grow(1)).Children(func() {
					configurationTabPanel(func() (string, int) {
						_ = v.signals().overlayRev.Get()
						return strconv.Itoa(p.index), p.index
					}, configurationPanelFill, func(_ string) {
						v.directoryContents(t, p)
					}, false)
				})
				// Footer stays fixed.
				n.Row().Style(s.Width(s.Fill), s.Height(52), s.Padding(8, configurationDialogInset), s.BorderColor(s.Palette.Border), s.Justify(s.SpaceBetween), s.Align(s.Center), s.BorderWidth(1, 0, 0, 0)).Children(func() {
					configurationAction("取消").Label("取消选择目录").Style(s.MarginStart(-8)).OnClick(func() {
						v.closeDirectoryPicker(p)
					})
					label := "选择文件夹"
					if p.executables {
						label = "选取文件"
					} else if p.title == "选择附加目录" {
						label = "添加文件夹"
					}
					n.PrimaryButton(label).Style(s.Height(32), s.Padding(0, 14, 0, 14), s.Radius(6), s.FontSize(13)).Disabled(func() bool {
						_ = v.signals().overlayRev.Get()
						_ = v.signals().devicesRev.Get()
						curInput := inputSig.Get()
						return !(p.phase == directoryReady && v.directoryCurrent(p) && curInput == p.page.Path && (!p.executables || p.selectedExecutable()))
					}).OnClick(func() {
						if !v.directoryCurrent(p) || p.executables && !p.selectedExecutable() {
							return
						}
						selected := p.selected
						if selected == "" {
							selected = p.page.Path
						}
						if p.valid() {
							p.apply([]string{selected})
						}
						v.closeDirectoryPicker(p)
					})
				})
			})
		})
	})
}
func (v *View) directoryLocation(t *n.Theme, p *directoryPicker, inputSig *n.Signal[string]) {
	n.Row().Style(s.Width(s.Fill), s.Height(40), s.Padding(0, directoryActionInset, 4, directoryNavigationInset), s.Gap(4), s.Align(s.Center), s.BorderColor(s.Palette.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		loadingFn := func() bool {
			_ = v.signals().overlayRev.Get()
			return p.visiblePhase() == directoryLoading
		}
		iconButton(deviceBackIcon, "返回上一目录").Disabled(func() bool {
			return loadingFn() || len(p.history) == 0
		}).OnClick(func() {
			if len(p.history) == 0 {
				return
			}
			previous := p.history[len(p.history)-1]
			p.history = p.history[:len(p.history)-1]
			p.selected = ""
			v.readDirectory(p, previous, 0, -1)
		})
		iconButton(directoryUpIcon, "上一级目录").Disabled(func() bool {
			return loadingFn() || p.page.Path == "" || p.page.Path == "/"
		}).OnClick(func() {
			v.navigateDirectory(p, p.page.Parent, -1)
		})
		iconButton(directoryHomeIcon, "用户目录").Disabled(func() bool {
			return loadingFn() || p.page.Home == ""
		}).OnClick(func() {
			v.navigateDirectory(p, p.page.Home, -1)
		})
		n.Row().Style(s.MinWidth(0), s.Grow(1), s.Height(28), s.MarginStart(4), s.Padding(0, 8, 0, 8), s.Gap(8), s.Radius(5), s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Align(s.Baseline)).Children(func() {
			inlineSymbol(workspaceIcon, "/", n.Font{Family: "monospace", Size: 12, Weight: 400}, 16, s.Palette.TextMuted)
			field := n.TextInputBase(inputSig).OnTextKey(func(k n.TextKey) bool {
				if k.Key == n.KeyEnter && k.Mods == 0 {
					text := k.Text()
					p.input = text
					inputSig.Set(text)
					v.navigateDirectory(p, strings.TrimSpace(text), 1)
					return true
				}
				return false
			})
			field.Style(s.MinWidth(0), s.Grow(1), s.Height(26), s.Font("monospace"), s.FontSize(12), s.FixedLineHeight(20)).Label("远程目录路径")
			field.OverlayShortcut(n.Cmd|n.Shift, n.KeyG, func() {
				field.Focus()
			})
		})
		n.DynamicOn(func() bool {
			_ = v.signals().overlayRev.Get()
			return p.hidden
		}, func(hidden bool) {
			hiddenIcon := directoryHiddenIcon
			if hidden {
				hiddenIcon = directoryVisibleIcon
			}
			toggle := iconButton(hiddenIcon, "显示隐藏文件夹").Disabled(func() bool {
				return loadingFn() || p.page.Path == ""
			})
			if hidden {
				toggle.Style(s.Background(s.Palette.Selection)).Tooltip("不显示隐藏文件夹")
			}
			toggle.OnClick(func() {
				p.hidden = !p.hidden
				p.selected = ""
				v.readDirectory(p, p.page.Path, 0, 0)
			})
		})
	})
}
func (v *View) directoryContents(t *n.Theme, p *directoryPicker) {
	type dirContentKey struct {
		phase        directoryPhase
		path         string
		requested    string
		loadedHidden bool
		entries      int
		more         bool
		message      string
	}
	n.DynamicOn(func() dirContentKey {
		_ = v.signals().overlayRev.Get()
		_ = v.signals().devicesRev.Get()
		return dirContentKey{
			phase:        p.visiblePhase(),
			path:         p.page.Path,
			requested:    p.requested,
			loadedHidden: p.loadedHidden,
			entries:      len(p.page.Entries),
			more:         p.page.More,
			message:      p.message,
		}
	}, func(_ dirContentKey) {
		if p.visiblePhase() == directoryFailed || p.page.Path == "" || len(p.page.Entries) == 0 || (p.visiblePhase() == directoryLoading && p.requested != p.page.Path) {
			n.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(12)).Children(func() {
				if p.visiblePhase() == directoryFailed {
					n.Icon(workspaceIcon).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.TextMuted))
					n.Text(p.message).Style(s.MaxWidth(400), s.FontSize(13), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
					configurationAction("重试").OnClick(func() {
						v.readDirectory(p, p.input, 0, 0)
					})
				} else if p.visiblePhase() == directoryLoading {
					n.Row().Style(s.Gap(8), s.Align(s.Baseline)).Children(func() {
						serviceSpinner("正在读取", n.Font{Family: t.Font, Size: 13, Weight: 400}, s.Palette.TextMuted)
						n.Text("正在读取").Style(s.FontSize(13), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
					})
				} else {
					empty := "此文件夹为空"
					if p.executables {
						empty = "没有可选的文件或文件夹"
					}
					n.Text(empty).Style(s.FontSize(13), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
				}
			})
			return
		}
		key := p.page.Path + ":" + strconv.FormatBool(p.loadedHidden)
		if p.scroll == nil {
			p.scroll = make(map[string]*n.ScrollState)
		}
		scroll := p.scroll[key]
		if scroll == nil {
			scroll = n.NewScrollState()
			p.scroll[key] = scroll
		}
		n.ScrollView().Key("folders:"+key).TrackScroll(scroll).Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(6, directoryListInset)).Children(func() {
			n.Column().Style(s.Width(s.Fill)).FocusGroup(n.Vertical).Children(func() {
				for _, entry := range p.page.Entries {
					entry := entry
					prefix, icon := "文件夹：", workspaceIcon
					if entry.Executable {
						prefix, icon = "可执行文件：", fileItemIcon
					}
					row := control(5).Key(entry.Path).Style(
						s.Width(s.Fill),
						s.Height(32),
						s.Radius(5),
						s.Padding(0, configurationDialogInset-directoryListInset, 0, configurationDialogInset-directoryListInset),
						s.Align(s.Center),
						s.When(func() bool {
							_ = v.signals().overlayRev.Get()
							return p.selected == entry.Path
						}, s.Background(s.Palette.Selection)),
					).Label(prefix + entry.Name).Disabled(p.visiblePhase() == directoryLoading)
					row.Children(func() {
						n.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Baseline)).Children(func() {
							font := n.Font{Family: t.Font, Size: 13, Weight: 400}
							inlineSymbol(icon, entry.Name, font, directoryRowIconSize, s.Palette.TextMuted)
							n.Text(entry.Name).Style(s.FontSize(13), s.FixedLineHeight(20), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"))
							if !entry.Executable {
								inlineSymbol(disclosureRight, entry.Name, font, directoryRowIconSize, s.Palette.TextMuted)
							}
						})
					})
					row.OnClick(func() {
						if p.selected != entry.Path {
							p.selected = entry.Path
							v.bump(v.signals().overlayRev)
						}
					})
					row.OnFocus(func(focused bool) {
						if focused && p.selected != entry.Path {
							p.selected = entry.Path
							v.bump(v.signals().overlayRev)
						}
					})
					open := func() {
						if !v.directoryCurrent(p) || p.phase != directoryReady {
							return
						}
						if !entry.Executable {
							v.navigateDirectory(p, entry.Path, 1)
							return
						}
						if p.executables {
							p.apply([]string{entry.Path})
							v.closeDirectoryPicker(p)
						}
					}
					row.OnPointer(func(ev n.PointerEvent) {
						if ev.Kind == n.PointerPress && ev.Button == 0 && ev.Clicks >= 2 {
							open()
						}
					})
					row.OnShortcut(0, n.KeyEnter, open)
					if !entry.Executable {
						row.OnShortcut(0, n.KeyRight, open)
					}
				}
				if p.page.More {
					configurationAction("载入更多").Disabled(p.visiblePhase() == directoryLoading).OnClick(func() {
						v.readDirectory(p, p.page.Path, p.page.Next, 0)
					})
				}
			})
		})
	})
}

func (p *directoryPicker) visiblePhase() directoryPhase {
	if p.phase == directoryClosing {
		return p.closingFrom
	}
	return p.phase
}

func (p *directoryPicker) selectedExecutable() bool {
	for _, entry := range p.page.Entries {
		if entry.Path == p.selected {
			return entry.Executable
		}
	}
	return false
}
