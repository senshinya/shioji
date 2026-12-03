package ui

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/portforward"
	"shioji/internal/protocol"
)

const remoteTerminalScrollbackBytes = 4 << 20

var (
	terminalClearIcon = svg("M11 16h6M4.8 11.8l6.4-6.4a2 2 0 0 1 2.8 0l2.6 2.6a2 2 0 0 1 0 2.8L11.4 16H7.2l-2.4-2.4a1.3 1.3 0 0 1 0-1.8ZM8.5 8.1l4.4 4.4")
	terminalPrevIcon  = svg("M6 12l4-4 4 4")
	terminalNextIcon  = svg("M6 8l4 4 4-4")
)

type remoteTerminalPhase uint8

const (
	remoteTermConnecting remoteTerminalPhase = iota
	remoteTermRunning
	remoteTermDisconnected
	remoteTermFailed
	remoteTermClosed
)

type remoteTerminalBackend interface {
	View(c *n.Context, label string, autoFocus bool) n.Element
	SetFont(font terminal.Font)
	Search(text string)
	SearchNext()
	SearchPrevious()
	EndSearch()
	SearchStatus() terminal.SearchStatus
	ClearScreen() bool
	Close() error
}

type ghosttyTerminalBackend struct {
	term *terminal.Terminal
}

func (b *ghosttyTerminalBackend) View(c *n.Context, label string, autoFocus bool) n.Element {
	el := terminal.View(c, b.term).FillWidth().Grow(1).MinHeight(0).Label(label)
	if autoFocus {
		el.AutoFocus()
	}
	return el
}
func (b *ghosttyTerminalBackend) SetFont(font terminal.Font)          { b.term.SetFont(font) }
func (b *ghosttyTerminalBackend) Search(text string)                  { b.term.Search(text) }
func (b *ghosttyTerminalBackend) SearchNext()                         { b.term.SearchNext() }
func (b *ghosttyTerminalBackend) SearchPrevious()                     { b.term.SearchPrevious() }
func (b *ghosttyTerminalBackend) EndSearch()                          { b.term.EndSearch() }
func (b *ghosttyTerminalBackend) SearchStatus() terminal.SearchStatus { return b.term.SearchStatus() }
func (b *ghosttyTerminalBackend) ClearScreen() bool                   { return b.term.ClearScreen() }
func (b *ghosttyTerminalBackend) Close() error                        { return b.term.Close() }

type remoteTerminalOpenParams struct {
	ConnectionID string
	DeviceID     string
	DeviceName   string
	Workdir      string
	Font         string
	FontSize     float32
	OnTitle      func(string)
	OnExit       func(int)
	OnSearch     func(terminal.SearchStatus)
	OpenLink     func(string) bool
	OnKey        func(n.Modifiers, n.Key) bool
}

func remoteTerminalFont(p app.ClientPreferences) terminal.Font {
	p = p.Normalized()
	family := strings.TrimSpace(p.EffectiveTerminalFont())
	if family != "" {
		family += ", "
	}
	family += "monospace"
	return terminal.Font{
		Family:     family,
		Size:       float32(p.TerminalFontSize),
		LineHeight: 1.18,
	}
}

func remoteTerminalFontFromParams(family string, size float32) terminal.Font {
	family = strings.TrimSpace(family)
	if family != "" {
		family += ", "
	}
	family += "monospace"
	if size < float32(app.MinTerminalFontSize) || size > float32(app.MaxTerminalFontSize) {
		size = float32(app.DefaultTerminalFontSize)
	}
	return terminal.Font{
		Family:     family,
		Size:       size,
		LineHeight: 1.18,
	}
}

type remoteTerminalOpener func(params remoteTerminalOpenParams) (remoteTerminalBackend, app.RemoteTerminalRoute, error)

type remoteTerminalTab struct {
	mu sync.Mutex

	id           string
	connectionID string
	deviceID     string
	deviceName   string
	workdir      string
	routeKind    string
	targetLabel  string
	title        string

	generation uint64
	phase      remoteTerminalPhase
	exitCode   int
	errText    string
	backend    remoteTerminalBackend

	searchStatus terminal.SearchStatus
}

func (t *remoteTerminalTab) snapshot() (remoteTerminalBackend, remoteTerminalPhase, string, string, string, int, string, terminal.SearchStatus) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.backend, t.phase, t.title, t.routeKind, t.targetLabel, t.exitCode, t.errText, t.searchStatus
}

func (t *remoteTerminalTab) displayTitle() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if s := strings.TrimSpace(t.title); s != "" {
		return s
	}
	name := strings.TrimSpace(t.deviceName)
	if name == "" {
		name = t.targetLabel
	}
	if name == "" {
		name = t.connectionID
	}
	if t.workdir != "" {
		base := path.Base(strings.TrimRight(t.workdir, "/"))
		if base != "" && base != "." && base != "/" {
			return name + " · " + base
		}
	}
	return name
}

// RemoteTerminalWindow manages an independent multi-tab native terminal window
// for connected remote devices. Output stays strictly in memory and all backing
// SSH processes are cleaned up when tabs or the window close.
type RemoteTerminalWindow struct {
	owner          *View
	opener         remoteTerminalOpener
	noNativeWindow bool

	mu             sync.Mutex
	window         *mygo.Window
	services       n.Services
	tabs           []*remoteTerminalTab
	activeID       string
	nextID         atomic.Uint64
	focusTerminal  bool
	findOpen       bool
	findFocus      bool
	findQuery      string
	findApplied    string
	findAppliedTab string
	appliedFontSet bool
	appliedFont    terminal.Font
}

func newRemoteTerminalWindow(owner *View) *RemoteTerminalWindow {
	return &RemoteTerminalWindow{owner: owner.splitRoot()}
}

func (w *RemoteTerminalWindow) ensureOpener() remoteTerminalOpener {
	if w.opener != nil {
		return w.opener
	}
	return w.defaultOpen
}

func (w *RemoteTerminalWindow) defaultOpen(params remoteTerminalOpenParams) (remoteTerminalBackend, app.RemoteTerminalRoute, error) {
	root := w.owner.splitRoot()
	conn, ok := root.remoteConnection(params.ConnectionID)
	if !ok {
		return nil, app.RemoteTerminalRoute{}, errors.New("未找到该远程设备的连接配置")
	}
	termFont := remoteTerminalFontFromParams(params.Font, params.FontSize)

	// Phase 2: prefer worker-proxied PTY over the authenticated Shioji tunnel.
	// Falls back transparently to Phase 1 direct interactive SSH on older workers
	// or when the SSH transport is reachable but shioji-worker is unavailable.
	if root.Controller != nil && root.deviceState(params.ConnectionID).Connected {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		stream, route, err := root.Controller.OpenRemoteTerminalStream(ctx, params.ConnectionID, conn, protocol.TerminalOpenRequest{
			Workdir: params.Workdir,
			Cols:    100,
			Rows:    32,
		})
		cancel()
		if err == nil {
			onExit := params.OnExit
			term, terr := terminal.New(terminal.Options{
				Conn:          stream,
				Font:          termFont,
				Padding:       terminal.Padding{X: 14, Y: 10},
				Theme:         sshTerminalLight,
				DarkTheme:     sshTerminalDark,
				Cursor:        terminal.CursorBlock,
				Scrollback:    remoteTerminalScrollbackBytes,
				ImageLimit:    -1,
				ClipboardRead: terminal.ClipboardDeny,
				NoExitMessage: true,
				OnTitle:       params.OnTitle,
				OnExit: func(code int) {
					if exitCode, ok := stream.ExitCode(); ok {
						code = exitCode
					}
					if onExit != nil {
						onExit(code)
					}
				},
				OnSearch: params.OnSearch,
				OpenLink: params.OpenLink,
				OnKey:    params.OnKey,
			})
			if terr != nil {
				_ = stream.Close()
				return nil, route, terr
			}
			return &ghosttyTerminalBackend{term: term}, route, nil
		}
		if !errors.Is(err, protocol.ErrTerminalStreamUnsupported) {
			// Fall back to direct SSH only when worker protocol lacks PTY streams;
			// surface real auth/network failures directly.
			if route.SSH.Target == "" {
				return nil, route, err
			}
			// If the worker bridge itself isn't running/compatible, still attempt direct SSH.
		}
	}

	var (
		route app.RemoteTerminalRoute
		err   error
	)
	if root.Controller != nil {
		route, err = root.Controller.ResolveRemoteTerminal(params.ConnectionID, conn)
	} else {
		var nilController *app.Controller
		route, err = nilController.ResolveRemoteTerminal(params.ConnectionID, conn)
	}
	if err != nil {
		return nil, app.RemoteTerminalRoute{}, err
	}
	command, err := route.SSH.InteractiveShellCommand(params.Workdir)
	if err != nil {
		return nil, route, err
	}
	term, err := terminal.New(terminal.Options{
		Command:       command,
		Font:          termFont,
		Padding:       terminal.Padding{X: 14, Y: 10},
		Theme:         sshTerminalLight,
		DarkTheme:     sshTerminalDark,
		Cursor:        terminal.CursorBlock,
		Scrollback:    remoteTerminalScrollbackBytes,
		ImageLimit:    -1,
		ClipboardRead: terminal.ClipboardDeny,
		NoExitMessage: true,
		OnTitle:       params.OnTitle,
		OnExit:        params.OnExit,
		OnSearch:      params.OnSearch,
		OpenLink:      params.OpenLink,
		OnKey:         params.OnKey,
	})
	if err != nil {
		return nil, route, err
	}
	return &ghosttyTerminalBackend{term: term}, route, nil
}

func (w *RemoteTerminalWindow) invalidate() {
	w.mu.Lock()
	win := w.window
	svc := w.services
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.Invalidate()
	}
	svc.Invalidate()
}

func (w *RemoteTerminalWindow) Invalidate() {
	w.invalidate()
}

// SyncPreferences updates font family and font size across all open terminal tabs
// whenever the user changes terminal typography preferences.
func (w *RemoteTerminalWindow) SyncPreferences() {
	font := remoteTerminalFont(w.owner.splitRoot().Model.Preferences)
	w.mu.Lock()
	changed := !w.appliedFontSet || w.appliedFont.Family != font.Family || w.appliedFont.Size != font.Size
	w.appliedFontSet = true
	w.appliedFont = font
	tabs := append([]*remoteTerminalTab(nil), w.tabs...)
	w.mu.Unlock()
	if !changed {
		return
	}
	for _, tab := range tabs {
		if backend, _, _, _, _, _, _, _ := tab.snapshot(); backend != nil {
			backend.SetFont(font)
		}
	}
	w.invalidate()
}

func (w *RemoteTerminalWindow) Open(connectionID, workdir string) bool {
	root := w.owner.splitRoot()
	if !root.canOpenRemoteTerminal(connectionID) {
		return false
	}
	conn, _ := root.remoteConnection(connectionID)
	route := conn.ActiveSSH()
	routeKind := "直连 SSH"
	if route.TailnetPeer != "" {
		routeKind = "Tailnet"
	}
	id := fmt.Sprintf("term-%d", w.nextID.Add(1))
	tab := &remoteTerminalTab{
		id:           id,
		connectionID: connectionID,
		deviceID:     conn.DeviceID,
		deviceName:   conn.Name,
		workdir:      strings.TrimSpace(workdir),
		routeKind:    routeKind,
		targetLabel:  route.Target,
		phase:        remoteTermConnecting,
	}

	w.mu.Lock()
	w.tabs = append(w.tabs, tab)
	w.activeID = id
	w.focusTerminal = true
	w.findOpen = false
	w.findQuery = ""
	w.findApplied = ""
	w.findAppliedTab = ""
	w.mu.Unlock()

	w.startTab(tab)
	w.showWindow()
	return true
}

func (w *RemoteTerminalWindow) startTab(tab *remoteTerminalTab) {
	tab.mu.Lock()
	if tab.phase == remoteTermClosed {
		tab.mu.Unlock()
		return
	}
	oldBackend := tab.backend
	tab.backend = nil
	tab.generation++
	gen := tab.generation
	tab.phase = remoteTermConnecting
	tab.errText = ""
	tab.exitCode = 0
	tab.searchStatus = terminal.SearchStatus{}
	connectionID := tab.connectionID
	deviceID := tab.deviceID
	deviceName := tab.deviceName
	workdir := tab.workdir
	tab.mu.Unlock()

	if oldBackend != nil {
		_ = oldBackend.Close()
	}
	w.invalidate()

	prefs := w.owner.splitRoot().Model.Preferences.Normalized()
	font := prefs.EffectiveTerminalFont()
	fontSize := float32(prefs.TerminalFontSize)
	initialFont := remoteTerminalFont(prefs)
	w.mu.Lock()
	if !w.appliedFontSet {
		w.appliedFontSet = true
		w.appliedFont = initialFont
	}
	w.mu.Unlock()
	opener := w.ensureOpener()
	params := remoteTerminalOpenParams{
		ConnectionID: connectionID,
		DeviceID:     deviceID,
		DeviceName:   deviceName,
		Workdir:      workdir,
		Font:         font,
		FontSize:     fontSize,
		OnTitle: func(title string) {
			tab.mu.Lock()
			if tab.generation == gen && tab.phase != remoteTermClosed {
				tab.title = strings.TrimSpace(title)
			}
			tab.mu.Unlock()
			w.invalidate()
		},
		OnExit: func(code int) {
			tab.mu.Lock()
			if tab.generation == gen && tab.phase != remoteTermClosed {
				tab.phase = remoteTermDisconnected
				tab.exitCode = code
			}
			tab.mu.Unlock()
			w.invalidate()
		},
		OnSearch: func(status terminal.SearchStatus) {
			tab.mu.Lock()
			if tab.generation == gen && tab.phase != remoteTermClosed {
				tab.searchStatus = status
			}
			tab.mu.Unlock()
			w.invalidate()
		},
		OpenLink: func(link string) bool {
			return w.openTerminalLink(connectionID, link)
		},
		OnKey: func(mods n.Modifiers, key n.Key) bool {
			return w.handleTerminalKey(mods, key)
		},
	}

	go func() {
		backend, resolved, err := opener(params)
		tab.mu.Lock()
		if tab.phase == remoteTermClosed || tab.generation != gen {
			tab.mu.Unlock()
			if backend != nil {
				_ = backend.Close()
			}
			return
		}
		if resolved.RouteKind != "" {
			tab.routeKind = resolved.RouteKind
		}
		if resolved.TargetLabel != "" {
			tab.targetLabel = resolved.TargetLabel
		}
		if resolved.DeviceName != "" {
			tab.deviceName = resolved.DeviceName
		}
		if resolved.DeviceID != "" {
			tab.deviceID = resolved.DeviceID
		}
		if err != nil {
			tab.phase = remoteTermFailed
			tab.errText = err.Error()
			tab.mu.Unlock()
			w.invalidate()
			return
		}
		tab.backend = backend
		if tab.phase == remoteTermConnecting {
			tab.phase = remoteTermRunning
		}
		tab.mu.Unlock()
		if current := remoteTerminalFont(w.owner.splitRoot().Model.Preferences); current.Family != initialFont.Family || current.Size != initialFont.Size {
			backend.SetFont(current)
		}
		w.invalidate()
	}()
}

func (w *RemoteTerminalWindow) openTerminalLink(connectionID, link string) bool {
	if _, err := portforward.URLTarget(link); err != nil {
		return false
	}
	return w.owner.splitRoot().openDeviceForwardedLink(connectionID, link)
}

// remoteTerminalTrafficLightPosition aligns the native macOS traffic lights
// vertically with the compact 42pt single-row terminal tab titlebar.
func remoteTerminalTrafficLightPosition() *mygo.Point { return &mygo.Point{X: 14, Y: 13} }

func (w *RemoteTerminalWindow) showWindow() {
	if w.noNativeWindow {
		w.invalidate()
		return
	}
	w.mu.Lock()
	win := w.window
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.Show()
		win.Focus()
		win.Invalidate()
		return
	}
	win = mygo.NewWindow(mygo.WindowOptions{
		Title:                "Shioji 终端",
		Width:                960,
		Height:               620,
		MinWidth:             580,
		MinHeight:            380,
		TitleBarStyle:        mygo.TitleBarHidden,
		TrafficLightPosition: remoteTerminalTrafficLightPosition(),
		Content:              n.View(w.View),
	})
	w.mu.Lock()
	w.window = win
	w.mu.Unlock()
	win.OnClosed(func() {
		w.mu.Lock()
		if w.window == win {
			w.window = nil
		}
		w.mu.Unlock()
		w.closeAllTabs()
	})
	win.OnFocus(func() {
		w.mu.Lock()
		if !w.findOpen {
			w.focusTerminal = true
		}
		w.mu.Unlock()
		win.Invalidate()
	})
}

func (w *RemoteTerminalWindow) closeAllTabs() {
	w.mu.Lock()
	tabs := w.tabs
	w.tabs = nil
	w.activeID = ""
	w.findOpen = false
	w.findQuery = ""
	w.findApplied = ""
	w.findAppliedTab = ""
	w.mu.Unlock()
	for _, tab := range tabs {
		closeRemoteTerminalTab(tab)
	}
}

func closeRemoteTerminalTab(tab *remoteTerminalTab) {
	if tab == nil {
		return
	}
	tab.mu.Lock()
	if tab.phase == remoteTermClosed {
		tab.mu.Unlock()
		return
	}
	tab.phase = remoteTermClosed
	tab.generation++
	backend := tab.backend
	tab.backend = nil
	tab.mu.Unlock()
	if backend != nil {
		_ = backend.Close()
	}
}

func (w *RemoteTerminalWindow) Close() {
	w.closeAllTabs()
	w.mu.Lock()
	win := w.window
	w.window = nil
	w.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.Close()
	}
}

func (w *RemoteTerminalWindow) CloseTab(id string) {
	w.mu.Lock()
	idx := -1
	for i, tab := range w.tabs {
		if tab.id == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		w.mu.Unlock()
		return
	}
	removed := w.tabs[idx]
	w.tabs = append(w.tabs[:idx], w.tabs[idx+1:]...)
	if w.activeID == id {
		if idx < len(w.tabs) {
			w.activeID = w.tabs[idx].id
		} else if len(w.tabs) > 0 {
			w.activeID = w.tabs[len(w.tabs)-1].id
		} else {
			w.activeID = ""
		}
		w.focusTerminal = !w.findOpen
	}
	remaining := len(w.tabs)
	win := w.window
	w.mu.Unlock()

	closeRemoteTerminalTab(removed)
	if remaining == 0 {
		if win != nil && !win.IsDestroyed() {
			win.Close()
		}
		return
	}
	w.invalidate()
}

func (w *RemoteTerminalWindow) SelectTab(id string) {
	w.mu.Lock()
	prev := w.activeTabLocked()
	for _, tab := range w.tabs {
		if tab.id == id {
			w.activeID = id
			w.focusTerminal = !w.findOpen
			break
		}
	}
	next := w.activeTabLocked()
	findOpen := w.findOpen
	query := w.findQuery
	w.mu.Unlock()
	if prev != nil && prev != next {
		if b, _, _, _, _, _, _, _ := prev.snapshot(); b != nil {
			b.EndSearch()
		}
	}
	if findOpen && next != nil && query != "" {
		if b, _, _, _, _, _, _, _ := next.snapshot(); b != nil {
			b.Search(query)
		}
	}
	w.invalidate()
}

func (w *RemoteTerminalWindow) activeTabLocked() *remoteTerminalTab {
	for _, tab := range w.tabs {
		if tab.id == w.activeID {
			return tab
		}
	}
	if len(w.tabs) > 0 {
		return w.tabs[0]
	}
	return nil
}

func (w *RemoteTerminalWindow) activeTab() *remoteTerminalTab {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.activeTabLocked()
}

func (w *RemoteTerminalWindow) openFind() {
	w.mu.Lock()
	w.findOpen = true
	w.findFocus = true
	w.focusTerminal = false
	w.mu.Unlock()
	w.invalidate()
}

func (w *RemoteTerminalWindow) closeFind() {
	w.mu.Lock()
	w.findOpen = false
	w.findFocus = false
	w.findQuery = ""
	w.findApplied = ""
	w.findAppliedTab = ""
	w.focusTerminal = true
	tab := w.activeTabLocked()
	w.mu.Unlock()
	if tab != nil {
		if b, _, _, _, _, _, _, _ := tab.snapshot(); b != nil {
			b.EndSearch()
		}
	}
	w.invalidate()
}

func (w *RemoteTerminalWindow) handleTerminalKey(mods n.Modifiers, key n.Key) bool {
	if mods == n.Cmd {
		switch key {
		case n.KeyF:
			w.openFind()
			return true
		case n.KeyT:
			if tab := w.activeTab(); tab != nil && w.owner.splitRoot().canOpenRemoteTerminal(tab.connectionID) {
				w.Open(tab.connectionID, tab.workdir)
				return true
			}
			return false
		case n.KeyW:
			if tab := w.activeTab(); tab != nil {
				w.CloseTab(tab.id)
				return true
			}
			return false
		case n.KeyK:
			if tab := w.activeTab(); tab != nil {
				if b, _, _, _, _, _, _, _ := tab.snapshot(); b != nil {
					b.ClearScreen()
					return true
				}
			}
			return false
		case n.KeyG:
			if w.isFindOpen() {
				if tab := w.activeTab(); tab != nil {
					if b, _, _, _, _, _, _, _ := tab.snapshot(); b != nil {
						b.SearchNext()
						return true
					}
				}
			}
		}
		if key >= n.Key1 && key <= n.Key9 {
			index := int(key - n.Key1)
			w.mu.Lock()
			var target string
			if index >= 0 && index < len(w.tabs) {
				target = w.tabs[index].id
			}
			w.mu.Unlock()
			if target != "" {
				w.SelectTab(target)
				return true
			}
		}
	}
	if mods == n.Cmd|n.Shift {
		switch key {
		case n.KeyBracketLeft:
			w.stepTab(-1)
			return true
		case n.KeyBracketRight:
			w.stepTab(1)
			return true
		case n.KeyG:
			if w.isFindOpen() {
				if tab := w.activeTab(); tab != nil {
					if b, _, _, _, _, _, _, _ := tab.snapshot(); b != nil {
						b.SearchPrevious()
						return true
					}
				}
			}
		}
	}
	return false
}

func (w *RemoteTerminalWindow) isFindOpen() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.findOpen
}

func (w *RemoteTerminalWindow) stepTab(delta int) {
	w.mu.Lock()
	count := len(w.tabs)
	if count < 2 {
		w.mu.Unlock()
		return
	}
	cur := 0
	for i, tab := range w.tabs {
		if tab.id == w.activeID {
			cur = i
			break
		}
	}
	next := (cur + delta + count) % count
	target := w.tabs[next].id
	w.mu.Unlock()
	w.SelectTab(target)
}

func (w *RemoteTerminalWindow) revealDeviceDetails(connectionID string) {
	root := w.owner.splitRoot()
	root.closeSchedulePage()
	root.deviceSelected = connectionID
	root.deviceList = false
	root.devices = true
	if root.nativeWindow != nil && !root.nativeWindow.IsDestroyed() {
		root.nativeWindow.Show()
		root.nativeWindow.Focus()
		root.nativeWindow.Invalidate()
	}
	root.services.Invalidate()
}

func remoteTerminalBarButton(c *n.Context, icon *n.SVG, iconSize float32, label, tooltip string) n.Element {
	if tooltip == "" {
		tooltip = label
	}
	btn := control(c, 6).Size(26, 26).Label(label).Tooltip(tooltip)
	ink := c.Theme().TextMuted
	if btn.Hovered() || btn.Pressed() {
		ink = c.Theme().Text
	}
	return btn.TextColor(ink).Children(func() {
		n.Icon(c, icon).Size(iconSize, iconSize).Role(n.RoleNone)
	})
}

func (w *RemoteTerminalWindow) View(c *n.Context) {
	w.mu.Lock()
	w.services = c.Services()
	tabs := append([]*remoteTerminalTab(nil), w.tabs...)
	active := w.activeTabLocked()
	findOpen := w.findOpen
	findFocus := w.findFocus
	if findFocus {
		w.findFocus = false
	}
	focusTerminal := w.focusTerminal
	if focusTerminal {
		w.focusTerminal = false
	}
	w.mu.Unlock()

	root := w.owner.splitRoot()
	p := root.Model.Preferences.Normalized()
	w.SyncPreferences()
	c.ReduceMotion(p.ReduceMotion)
	t := *applyAppearance(c, p)
	termBg := sshTerminalLight.Background
	subBarBg := n.Hex("#efefef")
	hairline := n.RGBA(0, 0, 0, 0.08)
	tabActiveBg := n.Hex("#ffffff")
	tabActiveBorder := n.RGBA(0, 0, 0, 0.09)
	tabHoverBg := n.RGBA(0, 0, 0, 0.045)
	pillBg := n.RGBA(0, 0, 0, 0.045)
	border := n.Hex("#dcdcdc")
	if t.Dark {
		termBg = sshTerminalDark.Background
		subBarBg = n.Hex("#1b1b1b")
		hairline = n.RGBA(255, 255, 255, 0.08)
		tabActiveBg = n.RGBA(255, 255, 255, 0.085)
		tabActiveBorder = n.RGBA(255, 255, 255, 0.09)
		tabHoverBg = n.RGBA(255, 255, 255, 0.045)
		pillBg = n.RGBA(255, 255, 255, 0.055)
		border = n.Hex("#2e2e2e")
	}
	t.Background = termBg
	t.Border = border
	c.SetTheme(&t)
	n.Overlay(c, func() {})

	// Window-level shortcuts when focus is outside the terminal (e.g. find bar or banners).
	if c.Shortcut(n.Cmd, n.KeyF) {
		w.openFind()
		findOpen = true
		findFocus = true
	} else if c.Shortcut(n.Cmd, n.KeyT) && active != nil && root.canOpenRemoteTerminal(active.connectionID) {
		w.Open(active.connectionID, active.workdir)
	} else if c.Shortcut(n.Cmd, n.KeyW) && active != nil {
		w.CloseTab(active.id)
	} else if c.Shortcut(n.Cmd|n.Shift, n.KeyBracketLeft) {
		w.stepTab(-1)
	} else if c.Shortcut(n.Cmd|n.Shift, n.KeyBracketRight) {
		w.stepTab(1)
	} else if findOpen && c.Shortcut(0, n.KeyEscape) {
		w.closeFind()
		findOpen = false
	}

	var activeRouteKind, activeTargetLabel string
	if active != nil {
		_, _, _, activeRouteKind, activeTargetLabel, _, _, _ = active.snapshot()
	}

	n.Column(c).Fill().Background(termBg).Label("远程 SSH 终端窗口").Children(func() {
		// Unified seamless titlebar + multi-tab strip aligned with native window controls via c.TitleBar().
		bar := c.TitleBar()
		barHeight := max(bar.Height, 40)
		leftPad := float32(12)
		if bar.Left > 0 {
			leftPad = bar.Left + 12
		}
		rightPad := float32(10)
		if bar.Right > 0 {
			rightPad = bar.Right + 10
		}
		n.Row(c.Key("terminal-titlebar")).FillWidth().Height(barHeight).Shrink(0).Padding(0, rightPad, 0, leftPad).Gap(6).AlignItems(n.Center).Background(termBg).BorderWidth(0, 0, .5, 0).BorderColor(hairline).DragWindow().Label("终端顶栏").Children(func() {
			n.Row(c.Key("terminal-tabs")).MinWidth(0).Grow(1).FillHeight().Gap(3).AlignItems(n.Center).Children(func() {
				for i, tab := range tabs {
					isActive := active != nil && tab.id == active.id
					if i > 0 && !isActive && (active == nil || tabs[i-1].id != active.id) {
						n.Box(c.Key("sep:"+tab.id)).Size(1, 14).Background(hairline).Shrink(0).Role(n.RoleNone)
					}
					_, phase, _, _, targetLabel, _, _, _ := tab.snapshot()
					dotColor := t.TextMuted
					switch phase {
					case remoteTermRunning:
						dotColor = t.Success
					case remoteTermConnecting:
						dotColor = t.Warning
					case remoteTermFailed:
						dotColor = t.Danger
					}
					title := tab.displayTitle()
					chip := n.Row(c.Key("tab:"+tab.id)).Height(26).MaxWidth(280).MinWidth(112).Shrink(1).Padding(0, 5, 0, 10).Gap(6).Radius(7).AlignItems(n.Center).Label("终端标签：" + title).Tooltip(targetLabel)
					hovered := chip.Hovered()
					if isActive {
						chip.Background(tabActiveBg).Border(.5, tabActiveBorder)
						if !t.Dark {
							chip.Shadow(0, .5, 2, 0, n.RGBA(0, 0, 0, .06))
						}
					} else if hovered {
						chip.Background(tabHoverBg)
					}
					chip.Children(func() {
						selectBtn := n.Row(c.Key("select")).MinWidth(0).Grow(1).FillHeight().Gap(7).AlignItems(n.Center).Label("切换到终端：" + title)
						selectBtn.Children(func() {
							n.Box(c).Size(6, 6).Radius(3).Background(dotColor).Shrink(0).Role(n.RoleNone)
							textColor := t.TextMuted
							weight := 400
							if isActive {
								textColor = t.Text
								weight = 500
							}
							n.Text(c, title).MinWidth(0).Grow(1).FontSize(12).FontWeight(weight).FixedLineHeight(18).SingleLine().Ellipsis("…").TextColor(textColor)
						})
						if selectBtn.Clicked() {
							w.SelectTab(tab.id)
						}
						closeBtn := control(c.Key("close"), 4).Size(16, 16).Label("关闭终端标签：" + title).Tooltip("关闭标签")
						closeAlpha := float32(0.32)
						if isActive {
							closeAlpha = 0.52
						}
						if hovered || closeBtn.Hovered() {
							closeAlpha = 0.92
						}
						closeInk := t.TextMuted.Alpha(closeAlpha)
						if closeBtn.Hovered() {
							closeInk = t.Text
						}
						closeBtn.TextColor(closeInk).Children(func() {
							n.Icon(c, closeIcon).Size(9, 9).Role(n.RoleNone)
						})
						if closeBtn.Clicked() {
							w.CloseTab(tab.id)
						}
					})
				}

				// New tab launcher: opens directly when 1 remote device is online, or shows picker menu.
				connected := root.connectedRemoteConnections()
				if len(connected) == 1 {
					if remoteTerminalBarButton(c.Key("new-tab"), plus, 13, "新建远程终端标签", "新建标签 (⌘T)").Margin(0, 0, 0, 2).Clicked() {
						workdir := ""
						if active != nil && active.connectionID == connected[0].ID {
							workdir = active.workdir
						}
						w.Open(connected[0].ID, workdir)
					}
				} else if len(connected) > 1 {
					addBtn := remoteTerminalBarButton(c.Key("new-tab-menu"), plus, 13, "新建远程终端标签", "选择远程设备新建标签").Margin(0, 0, 0, 2)
					choices := make([]menuChoice, 0, len(connected))
					for _, conn := range connected {
						id := conn.ID
						label := conn.Name
						if label == "" {
							label = conn.ActiveSSH().Target
						}
						choices = append(choices, menuChoice{
							id:   id,
							name: label,
							icon: root.deviceGlyph(id),
							choose: func() {
								w.Open(id, "")
							},
						})
					}
					root.choiceMenu(c, &t, "remote-terminal-new-tab", addBtn, choices)
				}
			})

			// Right-side quiet route capsule + utility cluster: Search, Reconnect, Clear Screen.
			if active != nil {
				n.Row(c.Key("terminal-actions")).Shrink(0).AlignItems(n.Center).Gap(2).Children(func() {
					if activeRouteKind != "" {
						badge := activeRouteKind
						if badge == "直连 SSH" {
							badge = "SSH"
						}
						n.Row(c.Key("term-route")).Height(22).Padding(0, 8).Gap(5).Radius(11).AlignItems(n.Center).Background(pillBg).Tooltip(activeTargetLabel).Children(func() {
							n.Icon(c, root.deviceGlyph(active.connectionID)).Size(11, 11).TextColor(t.TextMuted).Shrink(0).Role(n.RoleNone)
							n.Text(c, badge).FontSize(11).FontWeight(500).FixedLineHeight(16).TextColor(t.TextMuted).Shrink(0)
						})
						n.Box(c).Size(1, 14).Margin(0, 6).Background(hairline).Shrink(0).Role(n.RoleNone)
					}
					findBtn := remoteTerminalBarButton(c.Key("term-find"), searchIcon, 14, "查找终端输出", "查找 (⌘F)")
					if findOpen {
						findBtn.Background(tabActiveBg).TextColor(t.Text)
					}
					if findBtn.Clicked() {
						if findOpen {
							w.closeFind()
							findOpen = false
						} else {
							w.openFind()
							findOpen = true
							findFocus = true
						}
					}
					if remoteTerminalBarButton(c.Key("term-reconnect"), refreshIcon, 14, "重新连接终端", "重新连接").Clicked() {
						w.startTab(active)
					}
					if remoteTerminalBarButton(c.Key("term-clear"), terminalClearIcon, 14, "清屏", "清屏 (⌘K)").Clicked() {
						if b, _, _, _, _, _, _, _ := active.snapshot(); b != nil {
							b.ClearScreen()
						}
					}
				})
			}
		})

		if active == nil {
			n.Column(c).FillWidth().Grow(1).AlignItems(n.Center).Justify(n.Center).Gap(8).Children(func() {
				n.Text(c, "暂无打开的远程终端会话").FontSize(13).TextColor(t.TextMuted)
			})
			return
		}

		backend, phase, _, routeKind, targetLabel, exitCode, errText, searchStatus := active.snapshot()

		// Inline find bar (Cmd+F).
		if findOpen {
			w.mu.Lock()
			query := w.findQuery
			w.mu.Unlock()
			n.Row(c.Key("terminal-find-bar")).FillWidth().Height(36).Shrink(0).Padding(0, 12).Gap(6).AlignItems(n.Center).Background(subBarBg).BorderWidth(0, 0, .5, 0).BorderColor(hairline).Label("终端查找栏").Children(func() {
				n.Icon(c, searchIcon).Size(14, 14).TextColor(t.TextMuted).Shrink(0).Role(n.RoleNone)
				input := textField(c.Key("find-input"), &query).MinWidth(160).MaxWidth(320).Grow(1).Height(26).FontSize(12).Label("查找终端输出").Placeholder("查找终端输出…").Background(termBg)
				if findFocus {
					input.Focus()
				}
				w.mu.Lock()
				w.findQuery = query
				needApply := query != w.findApplied || active.id != w.findAppliedTab
				if needApply {
					w.findApplied = query
					w.findAppliedTab = active.id
				}
				w.mu.Unlock()
				if needApply && backend != nil {
					if query == "" {
						backend.EndSearch()
					} else {
						backend.Search(query)
					}
				}
				if input.Submitted() && !input.Composing() && backend != nil && query != "" {
					backend.SearchNext()
				}
				if input.Shortcut(n.Shift, n.KeyEnter) && backend != nil && query != "" {
					backend.SearchPrevious()
				}
				if input.Shortcut(0, n.KeyEscape) {
					w.closeFind()
				}
				matchLabel := ""
				if query != "" {
					if searchStatus.Total > 0 {
						matchLabel = fmt.Sprintf("%d / %d", searchStatus.Selected, searchStatus.Total)
					} else if !searchStatus.Searching {
						matchLabel = "无匹配"
					} else {
						matchLabel = "搜索中…"
					}
				}
				if matchLabel != "" {
					n.Text(c, matchLabel).FontSize(11).FontFeatures("tnum").TextColor(t.TextMuted).Shrink(0)
				}
				if iconButton(c.Key("find-prev"), terminalPrevIcon, "上一个匹配").Disabled(backend == nil || searchStatus.Total == 0).Clicked() {
					backend.SearchPrevious()
				}
				if iconButton(c.Key("find-next"), terminalNextIcon, "下一个匹配").Disabled(backend == nil || searchStatus.Total == 0).Clicked() {
					backend.SearchNext()
				}
				n.Spacer(c).Grow(1)
				if iconButton(c.Key("find-close"), closeIcon, "关闭查找").Clicked() {
					w.closeFind()
				}
			})
		}

		// Lifecycle status banners (connecting, disconnected with preserved scrollback, error).
		switch phase {
		case remoteTermConnecting:
			n.Row(c.Key("terminal-connecting")).FillWidth().Height(34).Shrink(0).Padding(0, 14).Gap(8).AlignItems(n.Center).Background(subBarBg).BorderWidth(0, 0, .5, 0).BorderColor(hairline).Label("终端连接中横幅").Children(func() {
				serviceSpinner(c.Key("spinner"), "正在连接", n.Font{Family: t.Font, Size: 12}, t.TextMuted)
				msg := fmt.Sprintf("正在通过 %s 连接 %s", routeKind, active.deviceName)
				if targetLabel != "" {
					msg += " (" + targetLabel + ")"
				}
				n.Text(c, msg+"…").FontSize(12).TextColor(t.TextMuted).SingleLine().Ellipsis("…")
			})
		case remoteTermDisconnected:
			n.Row(c.Key("terminal-disconnected")).FillWidth().Height(36).Shrink(0).Padding(0, 14).Gap(10).AlignItems(n.Center).Background(subBarBg).BorderWidth(0, 0, .5, 0).BorderColor(hairline).Label("终端断线横幅").Children(func() {
				n.Box(c).Size(6, 6).Radius(3).Background(t.TextMuted).Shrink(0).Role(n.RoleNone)
				n.Text(c, fmt.Sprintf("SSH 会话已结束（退出码 %d）· 历史输出仍可滚动复制", exitCode)).FontSize(12).TextColor(t.TextMuted).MinWidth(0).Grow(1).SingleLine().Ellipsis("…")
				if configurationAction(c.Key("reconnect"), "重新连接").Clicked() {
					w.startTab(active)
				}
			})
		case remoteTermFailed:
			n.Row(c.Key("terminal-failed")).FillWidth().MinHeight(40).Shrink(0).Padding(6, 14).Gap(10).AlignItems(n.Center).Background(t.Danger.Alpha(0.08)).BorderWidth(0, 0, 1, 0).BorderColor(t.Danger.Alpha(0.24)).Label("终端连接失败横幅").Children(func() {
				n.Box(c).Size(6, 6).Radius(3).Background(t.Danger).Shrink(0).Role(n.RoleNone)
				text := errText
				if text == "" {
					text = "无法建立 SSH 终端连接"
				}
				n.Text(c, text).FontSize(12).TextColor(t.Danger).MinWidth(0).Grow(1)
				if configurationAction(c.Key("open-device"), "设备详情").Clicked() {
					w.revealDeviceDetails(active.connectionID)
				}
				if configurationAction(c.Key("retry"), "重试").Clicked() {
					w.startTab(active)
				}
			})
		}

		// Terminal viewport (kept mounted on disconnect so scrollback stays readable & copyable).
		if backend != nil {
			backend.View(c.Key("vt:"+active.id), "远程 SSH 终端："+active.displayTitle(), focusTerminal && !findOpen)
		} else if phase == remoteTermConnecting {
			n.Column(c).FillWidth().Grow(1).AlignItems(n.Center).Justify(n.Center).Gap(6).Children(func() {
				n.Text(c, "正在建立安全的 SSH 终端通道…").FontSize(12).TextColor(t.TextMuted)
				if targetLabel != "" {
					n.Text(c, targetLabel).Font(p.EffectiveTerminalFont() + ", monospace").FontSize(11).TextColor(t.TextMuted)
				}
			})
		} else if phase == remoteTermFailed {
			n.Column(c).FillWidth().Grow(1).AlignItems(n.Center).Justify(n.Center).Gap(8).Padding(24).Children(func() {
				n.Text(c, "严格主机指纹校验与安全策略已启用，不会静默跳过验证。").FontSize(12).TextColor(t.TextMuted)
				n.Text(c, "请在「设备详情」确认主机指纹、SSH 密钥或 Tailnet 网络状态后重试。").FontSize(12).TextColor(t.TextMuted)
			})
		}
	})
}

func (v *View) remoteConnection(connectionID string) (app.DeviceConnection, bool) {
	for _, conn := range v.Model.Connections {
		if conn.ID == connectionID {
			return conn.Normalized(), true
		}
	}
	return app.DeviceConnection{}, false
}

func (v *View) canOpenRemoteTerminal(connectionID string) bool {
	if connectionID == "" || connectionID == "local" {
		return false
	}
	if _, ok := v.remoteConnection(connectionID); !ok {
		return false
	}
	return v.deviceState(connectionID).TransportReachable()
}

func (v *View) connectedRemoteConnections() []app.DeviceConnection {
	var out []app.DeviceConnection
	for _, conn := range v.Model.Connections {
		if conn.ID != "" && conn.ID != "local" && v.deviceState(conn.ID).TransportReachable() {
			out = append(out, conn.Normalized())
		}
	}
	return out
}

func (v *View) currentRemoteWorkdir(connectionID string) string {
	if connectionID == "" || connectionID == "local" {
		return ""
	}
	wsID := v.Model.WorkspaceID
	if wsID == "" {
		return ""
	}
	if v.Model.WorkspaceConnection(wsID) != connectionID {
		return ""
	}
	if detail, ok := v.Model.Details[v.Model.SessionID]; ok && detail.Session.WorkspaceID == wsID {
		if cwd := strings.TrimSpace(detail.Session.Context.CWD); cwd != "" {
			return cwd
		}
	}
	for _, ws := range v.Model.Snapshot.Workspaces {
		if ws.ID == wsID && len(ws.Folders) > 0 {
			return strings.TrimSpace(ws.Folders[0])
		}
	}
	return ""
}

func (v *View) ensureRemoteTerminal() *RemoteTerminalWindow {
	root := v.splitRoot()
	if root.remoteTerminal == nil {
		root.remoteTerminal = newRemoteTerminalWindow(root)
	}
	return root.remoteTerminal
}

func (v *View) openRemoteTerminal(connectionID, workdir string) bool {
	return v.ensureRemoteTerminal().Open(connectionID, workdir)
}
