package ui

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/portforward"
	"shioji/internal/protocol"
)

const remoteTerminalScrollbackBytes = 4 << 20

var (
	terminalClearIcon = svg("M10 15.25h6M3.8 11.05l6.4-6.4a2 2 0 0 1 2.8 0l2.6 2.6a2 2 0 0 1 0 2.8L10.4 15.25H6.2l-2.4-2.4a1.3 1.3 0 0 1 0-1.8ZM7.5 7.35l4.4 4.4")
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
	View(label string, autoFocus bool) n.Element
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

func (b *ghosttyTerminalBackend) View(label string, autoFocus bool) n.Element {
	el := terminal.View(b.term).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Label(label)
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
	postFn         func(func())
	rev            *n.Signal[uint64]
	findOpenSig    *n.Signal[bool]
	findQuerySig   *n.Signal[string]
	findInput      *n.TextInputElement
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
	return &RemoteTerminalWindow{
		owner:        owner.splitRoot(),
		rev:          n.NewSignal(uint64(0)),
		findOpenSig:  n.NewSignal(false),
		findQuerySig: n.NewSignal(""),
	}
}

func (w *RemoteTerminalWindow) ensureSignals() (*n.Signal[uint64], *n.Signal[bool], *n.Signal[string]) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.rev == nil {
		w.rev = n.NewSignal(uint64(0))
	}
	if w.findOpenSig == nil {
		w.findOpenSig = n.NewSignal(w.findOpen)
	}
	if w.findQuerySig == nil {
		w.findQuerySig = n.NewSignal(w.findQuery)
	}
	return w.rev, w.findOpenSig, w.findQuerySig
}

func (w *RemoteTerminalWindow) ensureOpener(connectionID string) remoteTerminalOpener {
	if w.opener != nil {
		return w.opener
	}
	// Capture the model on the UI thread before starting the SSH dial.
	root := w.owner.splitRoot()
	conn, ok := root.remoteConnection(connectionID)
	controller := root.Controller
	connected := ok && controller != nil && root.deviceState(connectionID).Connected
	return func(params remoteTerminalOpenParams) (remoteTerminalBackend, app.RemoteTerminalRoute, error) {
		if !ok {
			return nil, app.RemoteTerminalRoute{}, errors.New("未找到该远程设备的连接配置")
		}
		return openRemoteTerminal(params, controller, conn, connected)
	}
}

func openRemoteTerminal(params remoteTerminalOpenParams, controller *app.Controller, conn app.DeviceConnection, connected bool) (remoteTerminalBackend, app.RemoteTerminalRoute, error) {
	termFont := remoteTerminalFontFromParams(params.Font, params.FontSize)

	// Phase 2: prefer worker-proxied PTY over the authenticated Shioji tunnel.
	// Falls back transparently to Phase 1 direct interactive SSH on older workers
	// or when the SSH transport is reachable but shioji-worker is unavailable.
	if connected {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		stream, route, err := controller.OpenRemoteTerminalStream(ctx, params.ConnectionID, conn, protocol.TerminalOpenRequest{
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
		// Don't start another SSH connection after the opening budget expired.
		var timeout net.Error
		if errors.Is(err, context.Canceled) || errors.As(err, &timeout) && timeout.Timeout() {
			return nil, route, err
		}
		if route.SSH.Target == "" && !errors.Is(err, protocol.ErrTerminalStreamUnsupported) {
			return nil, route, err
		}
	}

	route, err := controller.ResolveRemoteTerminal(params.ConnectionID, conn)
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

func (w *RemoteTerminalWindow) syncNow() {
	rev, findOpenSig, findQuerySig := w.ensureSignals()
	w.mu.Lock()
	findOpen := w.findOpen
	findFocus := w.findFocus
	if findFocus {
		w.findFocus = false
	}
	findQuery := w.findQuery
	findInput := w.findInput
	w.mu.Unlock()

	findOpenSig.Set(findOpen)
	if findQuerySig.Peek() != findQuery {
		findQuerySig.Set(findQuery)
	}
	rev.Set(rev.Peek() + 1)
	if findFocus && findInput != nil {
		findInput.Focus()
	}
}

func (w *RemoteTerminalWindow) postSync() {
	w.mu.Lock()
	win := w.window
	postFn := w.postFn
	w.mu.Unlock()
	if postFn != nil {
		postFn(func() { w.syncNow() })
		return
	}
	if win != nil && !win.IsDestroyed() {
		win.Update(func() {
			if !win.IsDestroyed() {
				w.syncNow()
			}
		})
	}
	// Until mount, only update the locked tab state. The first render reads it directly.
}

func (w *RemoteTerminalWindow) invalidate() {
	w.postSync()
}

func (w *RemoteTerminalWindow) Sync() {
	w.postSync()
}

func (w *RemoteTerminalWindow) Invalidate() {
	w.postSync()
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
	w.findFocus = false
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
	opener := w.ensureOpener(connectionID)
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
		w.mu.Lock()
		current := w.appliedFont
		w.mu.Unlock()
		if current.Family != initialFont.Family || current.Size != initialFont.Size {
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
		w.postSync()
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
			w.postFn = nil
			w.findInput = nil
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
		w.postSync()
	})
}

func (w *RemoteTerminalWindow) closeAllTabs() {
	w.mu.Lock()
	tabs := w.tabs
	w.tabs = nil
	w.activeID = ""
	w.findOpen = false
	w.findFocus = false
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
	}
	root.postSync()
}

var (
	colorTermBg              = style.LightDark(sshTerminalLight.Background, sshTerminalDark.Background)
	colorTermSubBarBg        = style.LightDark(style.Hex("#efefef"), style.Hex("#1b1b1b"))
	colorTermHairline        = style.LightDark(style.RGBA(0, 0, 0, 0.08), style.RGBA(255, 255, 255, 0.08))
	colorTermTabActiveBg     = style.LightDark(style.Hex("#ffffff"), style.RGBA(255, 255, 255, 0.085))
	colorTermTabActiveBorder = style.LightDark(style.RGBA(0, 0, 0, 0.09), style.RGBA(255, 255, 255, 0.09))
	colorTermTabHoverBg      = style.LightDark(style.RGBA(0, 0, 0, 0.045), style.RGBA(255, 255, 255, 0.045))
	colorTermPillBg          = style.LightDark(style.RGBA(0, 0, 0, 0.045), style.RGBA(255, 255, 255, 0.055))
	colorTermFailedBg        = style.LightDark(style.RGBA(211, 47, 47, 0.08), style.RGBA(248, 81, 73, 0.08))
	colorTermFailedBorder    = style.LightDark(style.RGBA(211, 47, 47, 0.24), style.RGBA(248, 81, 73, 0.24))
)

func remoteTerminalBarButton(icon *n.SVG, label, tooltip string) n.Element {
	if tooltip == "" {
		tooltip = label
	}
	return control(6).Style(
		style.Width(toolbarActionSize), style.Height(toolbarActionSize),
		style.TextColor(style.Palette.TextMuted),
		style.Hover(style.TextColor(style.Palette.Text)),
		style.Pressed(style.TextColor(style.Palette.Text)),
	).Label(label).Tooltip(tooltip).Children(func() {
		n.Icon(icon).Style(style.Width(toolbarIconSize), style.Height(toolbarIconSize)).Role(n.RoleNone)
	})
}

type remoteTerminalViewportKey struct {
	activeID    string
	hasBackend  bool
	phase       remoteTerminalPhase
	targetLabel string
	fontFamily  string
}

func (w *RemoteTerminalWindow) applyTerminalTheme(c *n.Context) *n.Theme {
	root := w.owner.splitRoot()
	p := root.Model.Preferences.Normalized()
	w.SyncPreferences()
	t := *applyAppearance(p)
	if t.Dark {
		t.Background = sshTerminalDark.Background
		t.Border = style.Hex("#2e2e2e")
	} else {
		t.Background = sshTerminalLight.Background
		t.Border = style.Hex("#dcdcdc")
	}
	c.SetTheme(&t)
	return &t
}

func (w *RemoteTerminalWindow) View() {
	c := n.Current()
	rev, findOpenSig, findQuerySig := w.ensureSignals()
	w.mu.Lock()
	w.postFn = c.Post
	w.mu.Unlock()
	// The window can reopen on another device after the previous view unmounted.
	// Publish the current state before the find bar subscribes to its signals.
	w.syncNow()
	n.OnCleanup(func() {
		w.mu.Lock()
		w.postFn = nil
		w.findInput = nil
		w.mu.Unlock()
	})

	root := w.owner.splitRoot()
	w.applyTerminalTheme(c)
	n.Watch(rev.Get, func(_, _ uint64) {
		w.applyTerminalTheme(c)
	})

	n.Overlay(func() {})

	// Window-level shortcuts when focus is outside the terminal (e.g. find bar or banners).
	n.Shortcut(n.Cmd, n.KeyF, func() { w.openFind() })
	n.Shortcut(n.Cmd, n.KeyT, func() {
		if active := w.activeTab(); active != nil && root.canOpenRemoteTerminal(active.connectionID) {
			w.Open(active.connectionID, active.workdir)
		}
	})
	n.Shortcut(n.Cmd, n.KeyW, func() {
		if active := w.activeTab(); active != nil {
			w.CloseTab(active.id)
		}
	})
	n.Shortcut(n.Cmd|n.Shift, n.KeyBracketLeft, func() { w.stepTab(-1) })
	n.Shortcut(n.Cmd|n.Shift, n.KeyBracketRight, func() { w.stepTab(1) })
	n.Shortcut(0, n.KeyEscape, func() {
		if w.isFindOpen() {
			w.closeFind()
		}
	})

	barReader := c.TitleBar()

	n.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(colorTermBg)).Label("远程 SSH 终端窗口").Children(func() {
		// Unified seamless titlebar + multi-tab strip aligned with native window controls via c.TitleBar().
		n.Row().Key("terminal-titlebar").Style(
			style.Width(style.Fill),
			style.Dynamic(func() style.Attr {
				bar := barReader.Get()
				barHeight := max(bar.Height, 40)
				leftPad := float32(12)
				if bar.Left > 0 {
					leftPad = bar.Left + 12
				}
				rightPad := float32(10)
				if bar.Right > 0 {
					rightPad = bar.Right + 10
				}
				return style.Of(style.Height(barHeight), style.Padding(0, rightPad, 0, leftPad))
			}),
			style.NoShrink(true), style.Gap(6), style.Align(style.Center),
			style.Background(colorTermBg), style.BorderColor(colorTermHairline), style.BorderWidth(0, 0, .5, 0),
		).DragWindow().Label("终端顶栏").Children(func() {
			n.Row().Key("terminal-tabs").Style(style.MinWidth(0), style.Grow(1), style.Height(style.Fill), style.Gap(3), style.Align(style.Center)).Children(func() {
				n.Dynamic(func() {
					rev.Get()
					t := c.Theme()
					w.mu.Lock()
					tabs := append([]*remoteTerminalTab(nil), w.tabs...)
					active := w.activeTabLocked()
					w.mu.Unlock()
					for i, tab := range tabs {
						tab := tab
						isActive := active != nil && tab.id == active.id
						if i > 0 && !isActive && (active == nil || tabs[i-1].id != active.id) {
							n.Box().Key("sep:"+tab.id).Style(style.Width(1), style.Height(14), style.Background(colorTermHairline), style.NoShrink(true)).Role(n.RoleNone)
						}
						_, phase, _, _, targetLabel, _, _, _ := tab.snapshot()
						dotColor := style.Palette.TextMuted
						switch phase {
						case remoteTermRunning:
							dotColor = style.Palette.Success
						case remoteTermConnecting:
							dotColor = style.Palette.Warning
						case remoteTermFailed:
							dotColor = style.Palette.Danger
						}
						title := tab.displayTitle()
						chip := n.Row().Key("tab:"+tab.id).Group().Style(
							style.Height(26), style.MaxWidth(280), style.MinWidth(112), style.Shrink(1),
							style.Padding(0, 5, 0, 10), style.Gap(6), style.Radius(7), style.Align(style.Center),
						).Label("终端标签：" + title).Tooltip(targetLabel)
						if isActive {
							chip.Style(style.Background(colorTermTabActiveBg), style.BorderWidth(.5), style.BorderColor(colorTermTabActiveBorder))
							if !t.Dark {
								chip.Style(style.Shadow(style.BoxShadow{X: 0, Y: .5, Blur: 2, Spread: 0, Color: style.RGBA(0, 0, 0, .06)}))
							}
						} else {
							chip.Style(style.Hover(style.Background(colorTermTabHoverBg)), controlTransition)
						}
						chip.Children(func() {
							selectBtn := n.Row().Key("select").Style(style.MinWidth(0), style.Grow(1), style.Height(style.Fill), style.Gap(7), style.Align(style.Center)).Label("切换到终端：" + title)
							selectBtn.Children(func() {
								n.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(dotColor), style.NoShrink(true)).Role(n.RoleNone)
								textColor := style.Palette.TextMuted
								weight := style.Weight(400)
								if isActive {
									textColor = style.Palette.Text
									weight = style.Weight(500)
								}
								n.Text(title).Style(style.MinWidth(0), style.Grow(1), style.FontSize(12), style.FontWeight(weight), style.FixedLineHeight(18), style.SingleLine(true), style.Ellipsis("…"), style.TextColor(textColor))
							})
							selectBtn.OnClick(func() {
								w.SelectTab(tab.id)
							})
							restAlpha := float32(0.32)
							if isActive {
								restAlpha = 0.52
							}
							closeBtn := control(4).Key("close").Style(
								style.Width(16), style.Height(16),
								style.TextColor(t.TextMuted.Alpha(restAlpha)),
								style.GroupHover(style.TextColor(t.TextMuted.Alpha(0.92))),
								style.Hover(style.TextColor(style.Palette.Text)),
							).Label("关闭终端标签：" + title).Tooltip("关闭标签").Children(func() {
								n.Icon(closeIcon).Style(style.Width(cornerIconSize), style.Height(cornerIconSize)).Role(n.RoleNone)
							})
							closeBtn.OnClick(func() {
								w.CloseTab(tab.id)
							})
						})
					}

					// New tab launcher: opens directly when 1 remote device is online, or shows picker menu.
					connected := root.connectedRemoteConnections()
					if len(connected) == 1 {
						remoteTerminalBarButton(plus, "新建远程终端标签", "新建标签 (⌘T)").Key("new-tab-single").Style(style.Margin(0, 0, 0, 2)).OnClick(func() {
							workdir := ""
							if active != nil && active.connectionID == connected[0].ID {
								workdir = active.workdir
							}
							w.Open(connected[0].ID, workdir)
						})
					} else if len(connected) > 1 {
						addBtn := remoteTerminalBarButton(plus, "新建远程终端标签", "选择远程设备新建标签").Key("new-tab-menu").Style(style.Margin(0, 0, 0, 2))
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
						root.choiceMenu(t, "remote-terminal-new-tab", addBtn, choices)
					}
				})
			})

			// Right-side quiet route capsule + utility cluster: Search, Reconnect, Clear Screen.
			n.Dynamic(func() {
				rev.Get()
				active := w.activeTab()
				if active == nil {
					return
				}
				_, _, _, activeRouteKind, activeTargetLabel, _, _, _ := active.snapshot()
				n.Row().Key("terminal-actions").Style(style.NoShrink(true), style.Align(style.Center), style.Gap(2)).Children(func() {
					if activeRouteKind != "" {
						badge := activeRouteKind
						if badge == "直连 SSH" {
							badge = "SSH"
						}
						n.Row().Key("term-route").Style(style.Height(22), style.Padding(0, 8), style.Gap(5), style.Radius(11), style.Align(style.Center), style.Background(colorTermPillBg)).Tooltip(activeTargetLabel).Children(func() {
							n.Icon(root.deviceGlyph(active.connectionID)).Style(style.Width(11), style.Height(11), style.TextColor(style.Palette.TextMuted), style.NoShrink(true)).Role(n.RoleNone)
							n.Text(badge).Style(style.FontSize(11), style.FontWeight(500), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
						})
						n.Box().Style(style.Width(1), style.Height(14), style.Margin(0, 6), style.Background(colorTermHairline), style.NoShrink(true)).Role(n.RoleNone)
					}
					findBtn := remoteTerminalBarButton(searchIcon, "查找终端输出", "查找 (⌘F)").Key("term-find-btn")
					findBtn.Style(style.Dynamic(func() style.Attr {
						if findOpenSig.Get() {
							return style.Of(style.Background(colorTermTabActiveBg), style.TextColor(style.Palette.Text))
						}
						return style.Of()
					}))
					findBtn.OnClick(func() {
						if w.isFindOpen() {
							w.closeFind()
						} else {
							w.openFind()
						}
					})
					remoteTerminalBarButton(refreshIcon, "重新连接终端", "重新连接").Key("term-reconnect").OnClick(func() {
						w.startTab(active)
					})
					remoteTerminalBarButton(terminalClearIcon, "清屏", "清屏 (⌘K)").Key("term-clear").OnClick(func() {
						if b, _, _, _, _, _, _, _ := active.snapshot(); b != nil {
							b.ClearScreen()
						}
					})
				})
			})
		})

		// Inline find bar (Cmd+F) — mounted via n.Show on findOpenSig so input never loses focus.
		n.Show(func() bool {
			rev.Get()
			return findOpenSig.Get() && w.activeTab() != nil
		}, func() {
			findBarMotion := style.Of(
				style.Enter(style.Collapse(true), style.Opacity(0), style.Y(-4)),
				style.Exit(style.Collapse(true), style.Opacity(0), style.Y(-4)),
				n.Animate(&n.Transition{
					Animation:    n.Animation{Duration: 160 * time.Millisecond, Ease: snappyEase},
					ExitDuration: 120 * time.Millisecond,
					ExitEase:     n.EaseOut,
					Size:         true,
					Pose:         true,
					Opacity:      true,
					Colors:       true,
				}),
			)
			n.Row().Key("terminal-find-bar").Style(
				style.Width(style.Fill), style.Height(36), style.NoShrink(true), style.Overflow(style.Clip),
				style.Padding(0, 12), style.Gap(6), style.Align(style.Center),
				style.Background(colorTermSubBarBg), style.BorderColor(colorTermHairline), style.BorderWidth(0, 0, .5, 0),
				findBarMotion,
			).Label("终端查找栏").Children(func() {
				n.Icon(searchIcon).Style(style.Width(14), style.Height(14), style.TextColor(style.Palette.TextMuted), style.NoShrink(true)).Role(n.RoleNone)
				var input *n.TextInputElement
				input = textField(findQuerySig).Placeholder("查找终端输出…").OnSubmit(func() {
					if input != nil && input.Composing() {
						return
					}
					if q := findQuerySig.Peek(); q != "" {
						if active := w.activeTab(); active != nil {
							if b, _, _, _, _, _, _, _ := active.snapshot(); b != nil {
								b.SearchNext()
							}
						}
					}
				})
				input.Key("term-find-input").AutoFocus().Style(style.MinWidth(160), style.MaxWidth(320), style.Grow(1), style.Height(26), style.FontSize(12), style.Background(colorTermBg)).Label("查找终端输出")
				input.OnKey(func(ev n.KeyEvent) bool {
					if ev.Key == n.KeyEscape && ev.Mods == 0 {
						w.closeFind()
						return true
					}
					if ev.Key == n.KeyEnter && ev.Mods == n.Shift {
						if q := findQuerySig.Peek(); q != "" {
							if active := w.activeTab(); active != nil {
								if b, _, _, _, _, _, _, _ := active.snapshot(); b != nil {
									b.SearchPrevious()
									return true
								}
							}
						}
					}
					return false
				})
				w.mu.Lock()
				w.findInput = input
				w.mu.Unlock()
				n.OnCleanup(func() {
					w.mu.Lock()
					if w.findInput == input {
						w.findInput = nil
					}
					w.mu.Unlock()
				})
				n.Effect(func() {
					query := findQuerySig.Get()
					rev.Get()
					active := w.activeTab()
					if active == nil {
						return
					}
					w.mu.Lock()
					w.findQuery = query
					needApply := query != w.findApplied || active.id != w.findAppliedTab
					if needApply {
						w.findApplied = query
						w.findAppliedTab = active.id
					}
					w.mu.Unlock()
					if needApply {
						if b, _, _, _, _, _, _, _ := active.snapshot(); b != nil {
							if query == "" {
								b.EndSearch()
							} else {
								b.Search(query)
							}
						}
					}
				})

				n.Show(func() bool {
					rev.Get()
					return findQuerySig.Get() != ""
				}, func() {
					n.Text(func() string {
						rev.Get()
						query := findQuerySig.Get()
						if query == "" {
							return ""
						}
						active := w.activeTab()
						if active == nil {
							return ""
						}
						_, _, _, _, _, _, _, searchStatus := active.snapshot()
						if searchStatus.Total > 0 {
							return fmt.Sprintf("%d / %d", searchStatus.Selected, searchStatus.Total)
						}
						if !searchStatus.Searching {
							return "无匹配"
						}
						return "搜索中…"
					}).Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
				})
				iconButton(terminalPrevIcon, "上一个匹配").Key("term-find-prev").Disabled(func() bool {
					rev.Get()
					active := w.activeTab()
					if active == nil {
						return true
					}
					b, _, _, _, _, _, _, st := active.snapshot()
					return b == nil || st.Total == 0
				}).OnClick(func() {
					if active := w.activeTab(); active != nil {
						if b, _, _, _, _, _, _, _ := active.snapshot(); b != nil {
							b.SearchPrevious()
						}
					}
				})
				iconButton(terminalNextIcon, "下一个匹配").Key("term-find-next").Disabled(func() bool {
					rev.Get()
					active := w.activeTab()
					if active == nil {
						return true
					}
					b, _, _, _, _, _, _, st := active.snapshot()
					return b == nil || st.Total == 0
				}).OnClick(func() {
					if active := w.activeTab(); active != nil {
						if b, _, _, _, _, _, _, _ := active.snapshot(); b != nil {
							b.SearchNext()
						}
					}
				})
				n.Spacer().Style(style.Grow(1))
				iconButton(closeIcon, "关闭查找").Key("term-find-close").OnClick(func() {
					w.closeFind()
				})
			})
		})

		// Lifecycle status banners (connecting, disconnected with preserved scrollback, error).
		n.Dynamic(func() {
			rev.Get()
			t := c.Theme()
			active := w.activeTab()
			if active == nil {
				return
			}
			_, phase, _, routeKind, targetLabel, exitCode, errText, _ := active.snapshot()
			switch phase {
			case remoteTermConnecting:
				n.Row().Key("terminal-connecting").Style(
					style.Width(style.Fill), style.Height(34), style.NoShrink(true),
					style.Padding(0, 14), style.Gap(8), style.Align(style.Center),
					style.Background(colorTermSubBarBg), style.BorderColor(colorTermHairline), style.BorderWidth(0, 0, .5, 0),
				).Label("终端连接中横幅").Children(func() {
					serviceSpinner("正在连接", n.Font{Family: t.Font, Size: 12}, t.TextMuted)
					msg := fmt.Sprintf("正在通过 %s 连接 %s", routeKind, active.deviceName)
					if targetLabel != "" {
						msg += " (" + targetLabel + ")"
					}
					n.Text(msg+"…").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"))
				})
			case remoteTermDisconnected:
				n.Row().Key("terminal-disconnected").Style(
					style.Width(style.Fill), style.Height(36), style.NoShrink(true),
					style.Padding(0, 14), style.Gap(10), style.Align(style.Center),
					style.Background(colorTermSubBarBg), style.BorderColor(colorTermHairline), style.BorderWidth(0, 0, .5, 0),
				).Label("终端断线横幅").Children(func() {
					n.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(style.Palette.TextMuted), style.NoShrink(true)).Role(n.RoleNone)
					n.Textf("SSH 会话已结束（退出码 %d）· 历史输出仍可滚动复制", exitCode).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.MinWidth(0), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"))
					configurationAction("重新连接").OnClick(func() {
						w.startTab(active)
					})
				})
			case remoteTermFailed:
				n.Row().Key("terminal-failed").Style(
					style.Width(style.Fill), style.MinHeight(40), style.NoShrink(true),
					style.Padding(6, 14), style.Gap(10), style.Align(style.Center),
					style.Background(colorTermFailedBg), style.BorderColor(colorTermFailedBorder), style.BorderWidth(0, 0, 1, 0),
				).Label("终端连接失败横幅").Children(func() {
					n.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(style.Palette.Danger), style.NoShrink(true)).Role(n.RoleNone)
					text := errText
					if text == "" {
						text = "无法建立 SSH 终端连接"
					}
					n.Text(text).Style(style.FontSize(12), style.TextColor(style.Palette.Danger), style.MinWidth(0), style.Grow(1))
					configurationAction("设备详情").OnClick(func() {
						w.revealDeviceDetails(active.connectionID)
					})
					configurationAction("重试").OnClick(func() {
						w.startTab(active)
					})
				})
			}
		})

		// Terminal viewport (kept mounted on disconnect so scrollback stays readable & copyable;
		// keyed on tab identity & backend presence so title/search updates never remount the PTY).
		n.DynamicOn(func() remoteTerminalViewportKey {
			rev.Get()
			active := w.activeTab()
			if active == nil {
				return remoteTerminalViewportKey{}
			}
			backend, phase, _, _, targetLabel, _, _, _ := active.snapshot()
			p := root.Model.Preferences.Normalized()
			return remoteTerminalViewportKey{
				activeID:    active.id,
				hasBackend:  backend != nil,
				phase:       phase,
				targetLabel: targetLabel,
				fontFamily:  p.EffectiveTerminalFont(),
			}
		}, func(key remoteTerminalViewportKey) {
			if key.activeID == "" {
				n.Column().Style(style.Width(style.Fill), style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
					n.Text("暂无打开的远程终端会话").Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
				})
				return
			}
			active := w.activeTab()
			if active == nil || active.id != key.activeID {
				return
			}
			backend, phase, _, _, targetLabel, _, _, _ := active.snapshot()
			if backend != nil {
				w.mu.Lock()
				focusTerminal := w.focusTerminal
				if focusTerminal {
					w.focusTerminal = false
				}
				findOpen := w.findOpen
				w.mu.Unlock()
				backend.View("远程 SSH 终端："+active.displayTitle(), focusTerminal && !findOpen).Key("vt:" + active.id)
			} else if phase == remoteTermConnecting {
				n.Column().Style(style.Width(style.Fill), style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(6)).Children(func() {
					n.Text("正在建立安全的 SSH 终端通道…").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
					if targetLabel != "" {
						n.Text(targetLabel).Style(style.Font(key.fontFamily+", monospace"), style.FontSize(11), style.TextColor(style.Palette.TextMuted))
					}
				})
			} else if phase == remoteTermFailed {
				n.Column().Style(style.Width(style.Fill), style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(8), style.Padding(24)).Children(func() {
					n.Text("严格主机指纹校验与安全策略已启用，不会静默跳过验证。").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
					n.Text("请在「设备详情」确认主机指纹、SSH 密钥或 Tailnet 网络状态后重试。").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				})
			}
		})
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
