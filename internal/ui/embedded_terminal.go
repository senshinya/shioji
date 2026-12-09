package ui

import (
	"context"
	"fmt"
	"os"
	"path"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

var (
	embeddedTerminalTabIcon    = n.MustParseSVG([]byte(`<svg viewBox="0 0 20 20" xmlns="http://www.w3.org/2000/svg"><rect x="3" y="4" width="14" height="12" rx="1.5" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round"/><path d="M6 8l2 2-2 2M11 12h3" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>`))
	terminalLibraryPreloadOnce sync.Once
	terminalLibraryReady       atomic.Bool
)

// PreloadTerminalLibrary warms libghostty-vt in the background during desktop
// startup so opening the first embedded or remote terminal avoids cold dylib
// loading and FFI binding latency.
func PreloadTerminalLibrary() {
	terminalLibraryPreloadOnce.Do(func() {
		go func() {
			if err := terminal.Load(); err == nil {
				terminalLibraryReady.Store(true)
			}
		}()
	})
}

type embeddedTerminalTab struct {
	id          string
	index       int
	mu          sync.Mutex
	title       string
	phase       remoteTerminalPhase
	errText     string
	exitCode    int
	backend     remoteTerminalBackend
	appliedFont terminal.Font
}

func (t *embeddedTerminalTab) snapshot() (remoteTerminalBackend, remoteTerminalPhase, string, string, int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.backend, t.phase, t.title, t.errText, t.exitCode
}

type embeddedTerminalPanel struct {
	mu       sync.Mutex
	tabs     []*embeddedTerminalTab
	activeID string
	nextID   atomic.Uint64
	opened   bool
}

func (v *View) embeddedTerminalFor(sessionID string) *embeddedTerminalPanel {
	root := v.splitRoot()
	if root.embeddedTerminals == nil {
		root.embeddedTerminals = map[string]*embeddedTerminalPanel{}
	}
	p := root.embeddedTerminals[sessionID]
	if p == nil {
		p = &embeddedTerminalPanel{}
		root.embeddedTerminals[sessionID] = p
	}
	return p
}

func (v *View) hasRunningEmbeddedTerminal(sessionID string) bool {
	root := v.splitRoot()
	if root.embeddedTerminals == nil {
		return false
	}
	p := root.embeddedTerminals[sessionID]
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, tab := range p.tabs {
		_, phase, _, _, _ := tab.snapshot()
		if phase == remoteTermRunning {
			return true
		}
	}
	return false
}

func (v *View) syncEmbeddedTerminalPreferences() {
	root := v.splitRoot()
	if root.embeddedTerminals == nil {
		return
	}
	font := remoteTerminalFont(root.Model.Preferences)
	for _, panel := range root.embeddedTerminals {
		if panel == nil {
			continue
		}
		panel.mu.Lock()
		tabs := append([]*embeddedTerminalTab(nil), panel.tabs...)
		panel.mu.Unlock()
		for _, tab := range tabs {
			tab.mu.Lock()
			backend := tab.backend
			changed := backend != nil && (tab.appliedFont.Family != font.Family || tab.appliedFont.Size != font.Size)
			if changed {
				tab.appliedFont = font
			}
			tab.mu.Unlock()
			if changed {
				backend.SetFont(font)
			}
		}
	}
}

func (v *View) embeddedTerminalWorkdir() (connID, deviceName, workdir string) {
	m := v.Model
	connID = m.ConnectionID()
	deviceName = m.CurrentDeviceName()
	if d, ok := m.Details[m.SessionID]; ok && d.Session.Context.CWD != "" {
		workdir = d.Session.Context.CWD
	}
	if workdir == "" {
		for _, w := range m.Snapshot.Workspaces {
			if w.ID == m.WorkspaceID {
				workdir = workspacePrimaryFolder(w)
				break
			}
		}
	}
	return connID, deviceName, workdir
}

func resolveEmbeddedLocalTerminalDir(workdir string) string {
	if workdir == "" {
		return ""
	}
	if resolved, err := resolveLocalTerminalDir(workdir); err == nil {
		return resolved
	}
	home, _ := os.UserHomeDir()
	return home
}

func (v *View) ensureEmbeddedTerminalOpen(sessionID string) {
	if v.Controller == nil || sessionID == "" {
		return
	}
	panel := v.embeddedTerminalFor(sessionID)
	panel.mu.Lock()
	need := !panel.opened && len(panel.tabs) == 0
	panel.mu.Unlock()
	if need {
		v.openEmbeddedTerminalTab(panel)
	}
}

func (v *View) openEmbeddedTerminalTab(panel *embeddedTerminalPanel) {
	connID, deviceName, workdir := v.embeddedTerminalWorkdir()
	seq := int(panel.nextID.Add(1))
	base := "zsh"
	if workdir != "" {
		if b := path.Base(workdir); b != "" && b != "." && b != "/" {
			base = "zsh · " + b
		}
	}
	if seq > 1 {
		base = fmt.Sprintf("%s #%d", base, seq)
	}
	tab := &embeddedTerminalTab{
		id:    fmt.Sprintf("et-%d", seq),
		index: seq,
		title: base,
		phase: remoteTermConnecting,
	}
	panel.mu.Lock()
	panel.tabs = append(panel.tabs, tab)
	panel.activeID = tab.id
	panel.opened = true
	panel.mu.Unlock()

	root := v.splitRoot()
	termFont := remoteTerminalFont(root.Model.Preferences)
	services := root.services
	invalidate := func() {
		services.Invalidate()
	}
	onTitle := func(title string) {
		if title == "" {
			return
		}
		tab.mu.Lock()
		tab.title = title
		tab.mu.Unlock()
		invalidate()
	}
	onExit := func(code int) {
		tab.mu.Lock()
		tab.exitCode = code
		if tab.phase != remoteTermClosed {
			tab.phase = remoteTermDisconnected
		}
		tab.mu.Unlock()
		invalidate()
	}

	// Local Mac workspace: spawn interactive login shell directly via Ghostty PTY.
	// Once libghostty-vt is loaded, terminal.New only allocates VT state (~1ms) and
	// starts the PTY on first paint, so constructing it synchronously avoids an extra
	// spinner frame and goroutine round-trip.
	if connID == "" || connID == "local" {
		opts := terminal.Options{
			Dir:           resolveEmbeddedLocalTerminalDir(workdir),
			Font:          termFont,
			Padding:       terminal.Padding{X: 12, Y: 10},
			Theme:         sshTerminalLight,
			DarkTheme:     sshTerminalDark,
			Cursor:        terminal.CursorBlock,
			Scrollback:    remoteTerminalScrollbackBytes,
			ImageLimit:    -1,
			ClipboardRead: terminal.ClipboardDeny,
			NoExitMessage: true,
			OnTitle:       onTitle,
			OnExit:        onExit,
		}
		attachLocal := func(term *terminal.Terminal, err error, notify bool) {
			tab.mu.Lock()
			if tab.phase == remoteTermClosed {
				tab.mu.Unlock()
				if term != nil {
					_ = term.Close()
				}
				return
			}
			if err != nil {
				tab.phase = remoteTermFailed
				tab.errText = err.Error()
			} else {
				terminalLibraryReady.Store(true)
				tab.backend = &ghosttyTerminalBackend{term: term}
				tab.appliedFont = termFont
				tab.phase = remoteTermRunning
			}
			tab.mu.Unlock()
			if notify {
				invalidate()
			}
		}
		if terminalLibraryReady.Load() {
			term, err := terminal.New(opts)
			attachLocal(term, err, false)
			return
		}
		go func() {
			term, err := terminal.New(opts)
			attachLocal(term, err, true)
		}()
		return
	}

	go func() {
		// Remote SSH / Tailnet device: open worker-proxied PTY stream.
		conn, ok := root.remoteConnection(connID)
		if !ok || root.Controller == nil {
			tab.mu.Lock()
			tab.phase = remoteTermFailed
			tab.errText = "未连接至远程设备 " + deviceName
			tab.mu.Unlock()
			invalidate()
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		stream, _, err := root.Controller.OpenRemoteTerminalStream(ctx, connID, conn, protocol.TerminalOpenRequest{
			Workdir: workdir,
			Cols:    92,
			Rows:    28,
		})
		cancel()
		if err != nil {
			tab.mu.Lock()
			tab.phase = remoteTermFailed
			tab.errText = err.Error()
			tab.mu.Unlock()
			invalidate()
			return
		}
		term, err := terminal.New(terminal.Options{
			Conn:          stream,
			Font:          termFont,
			Padding:       terminal.Padding{X: 12, Y: 10},
			Theme:         sshTerminalLight,
			DarkTheme:     sshTerminalDark,
			Cursor:        terminal.CursorBlock,
			Scrollback:    remoteTerminalScrollbackBytes,
			ImageLimit:    -1,
			ClipboardRead: terminal.ClipboardDeny,
			NoExitMessage: true,
			OnTitle:       onTitle,
			OnExit: func(code int) {
				if exitCode, ok := stream.ExitCode(); ok {
					code = exitCode
				}
				onExit(code)
			},
		})
		tab.mu.Lock()
		if tab.phase == remoteTermClosed {
			tab.mu.Unlock()
			if term != nil {
				_ = term.Close()
			} else {
				_ = stream.Close()
			}
			return
		}
		if err != nil {
			_ = stream.Close()
			tab.phase = remoteTermFailed
			tab.errText = err.Error()
		} else {
			tab.backend = &ghosttyTerminalBackend{term: term}
			tab.appliedFont = termFont
			tab.phase = remoteTermRunning
		}
		tab.mu.Unlock()
		invalidate()
	}()
}

func (v *View) closeEmbeddedTerminalTab(panel *embeddedTerminalPanel, tabID string) {
	var closing *embeddedTerminalTab
	panel.mu.Lock()
	for i, tab := range panel.tabs {
		if tab.id == tabID {
			closing = tab
			panel.tabs = append(panel.tabs[:i], panel.tabs[i+1:]...)
			if panel.activeID == tabID {
				if i < len(panel.tabs) {
					panel.activeID = panel.tabs[i].id
				} else if len(panel.tabs) > 0 {
					panel.activeID = panel.tabs[len(panel.tabs)-1].id
				} else {
					panel.activeID = ""
				}
			}
			break
		}
	}
	panel.mu.Unlock()
	if closing != nil {
		closing.mu.Lock()
		closing.phase = remoteTermClosed
		b := closing.backend
		closing.backend = nil
		closing.mu.Unlock()
		if b != nil {
			go func() { _ = b.Close() }()
		}
	}
}

func (v *View) embeddedTerminalBody(c *n.Context, t *n.Theme, sessionID string) {
	panel := v.embeddedTerminalFor(sessionID)
	panel.mu.Lock()
	needAutoOpen := !panel.opened && len(panel.tabs) == 0 && v.Controller != nil
	tabs := append([]*embeddedTerminalTab(nil), panel.tabs...)
	activeID := panel.activeID
	panel.mu.Unlock()
	if needAutoOpen {
		v.openEmbeddedTerminalTab(panel)
		panel.mu.Lock()
		tabs = append([]*embeddedTerminalTab(nil), panel.tabs...)
		activeID = panel.activeID
		panel.mu.Unlock()
	}

	connID, deviceName, workdir := v.embeddedTerminalWorkdir()
	termFont := remoteTerminalFont(v.splitRoot().Model.Preferences)
	n.Column(c.Key("embedded-terminal:" + sessionID)).Fill().Children(func() {
		// Multi-tab sub-strip (`zsh · shioji` + `+`)
		stripBg := t.Surface
		if t.Dark {
			stripBg = n.Hex("#161618")
		}
		n.Row(c.Key("term-subtabs")).FillWidth().Height(34).Padding(0, 8).Gap(4).AlignItems(n.Center).
			Background(stripBg).BorderWidth(1, 0, 1, 0).BorderColor(t.Border).Children(func() {
			for _, tab := range tabs {
				tab := tab
				_, phase, title, _, _ := tab.snapshot()
				isActive := tab.id == activeID
				chip := control(c.Key("ttab:"+tab.id), 6).Height(24).Padding(0, 6, 0, 8).Radius(6).Label("终端标签：" + title)
				if isActive {
					chip.Background(t.Background).Border(1, t.Border)
				}
				chip.Children(func() {
					n.Row(c).Gap(6).AlignItems(n.Center).Children(func() {
						dotColor := t.TextMuted
						if phase == remoteTermRunning {
							dotColor = t.Success
						} else if phase == remoteTermFailed {
							dotColor = t.Danger
						}
						n.Box(c).Size(5, 5).Radius(2.5).Background(dotColor).Role(n.RoleNone)
						n.Text(c, title).FontSize(11).FixedLineHeight(16).SingleLine().MaxWidth(120).Ellipsis("…").TextColor(func() n.Color {
							if isActive {
								return t.Text
							}
							return t.TextMuted
						}())
						if len(tabs) > 1 {
							closeBtn := control(c.Key("ttab-close:"+tab.id), 4).Size(16, 16).Radius(4).Label("关闭终端标签").Children(func() {
								n.Icon(c, closeIcon).Size(10, 10).TextColor(t.TextMuted).Role(n.RoleNone)
							})
							if closeBtn.Clicked() {
								v.closeEmbeddedTerminalTab(panel, tab.id)
							}
						}
					})
				})
				if chip.Clicked() {
					panel.mu.Lock()
					panel.activeID = tab.id
					panel.mu.Unlock()
				}
			}
			if iconButton(c.Key("term-add"), plus, "新建终端标签").Size(24, 24).Clicked() {
				v.openEmbeddedTerminalTab(panel)
			}
		})

		// Terminal viewport
		termBg := codeSurface(t)
		n.Box(c.Key("term-viewport")).FillWidth().Grow(1).MinHeight(0).Background(termBg).Children(func() {
			var active *embeddedTerminalTab
			for _, tab := range tabs {
				if tab.id == activeID {
					active = tab
					break
				}
			}
			if active == nil {
				n.Column(c).Fill().AlignItems(n.Center).Justify(n.Center).Gap(8).Padding(20).Children(func() {
					n.Text(c, "工作区终端").FontSize(13).TextColor(t.Text)
					n.Text(c, "在当前会话所属设备（"+deviceName+"）直接打开交互式终端").FontSize(12).TextColor(t.TextMuted)
					if ghost(c.Key("term-launch"), "启动终端").Border(1, t.Border).Background(t.Surface).Clicked() {
						v.openEmbeddedTerminalTab(panel)
					}
				})
			} else {
				backend, phase, _, errText, exitCode := active.snapshot()
				if backend != nil {
					active.mu.Lock()
					needSetFont := active.appliedFont.Family != termFont.Family || active.appliedFont.Size != termFont.Size
					if needSetFont {
						active.appliedFont = termFont
					}
					active.mu.Unlock()
					if needSetFont {
						backend.SetFont(termFont)
					}
					backend.View(c, "内嵌工作区终端", false)
				} else if phase == remoteTermConnecting {
					n.Column(c).Fill().AlignItems(n.Center).Justify(n.Center).Gap(8).Children(func() {
						serviceSpinner(c.Key("term-connecting"), "正在连接终端", n.Font{Family: t.Font, Size: 12}, t.TextMuted)
						n.Text(c, "正在连接 "+deviceName+" 终端…").FontSize(12).TextColor(t.TextMuted)
					})
				} else {
					msg := errText
					if msg == "" && phase == remoteTermDisconnected {
						msg = fmt.Sprintf("终端会话已退出（退出码 %d）", exitCode)
					}
					n.Column(c).Fill().AlignItems(n.Center).Justify(n.Center).Gap(8).Padding(20).Children(func() {
						n.Text(c, msg).FontSize(12).TextColor(t.TextMuted)
						if ghost(c.Key("term-retry"), "重新启动").Border(1, t.Border).Background(t.Surface).Clicked() {
							v.closeEmbeddedTerminalTab(panel, active.id)
							v.openEmbeddedTerminalTab(panel)
						}
					})
				}
			}
		})

		// Compact bottom status bar (device + workdir)
		n.Row(c.Key("term-status-bar")).FillWidth().Height(28).Padding(0, 12).Gap(8).AlignItems(n.Center).
			Background(stripBg).BorderWidth(1, 0, 0, 0).BorderColor(t.Border).Children(func() {
			dotColor := t.Success
			if !v.Model.Connected && connID != "" && connID != "local" {
				dotColor = t.Warning
			}
			n.Box(c).Size(5, 5).Radius(2.5).Background(dotColor).Role(n.RoleNone)
			routeLabel := deviceName
			if connID == "" || connID == "local" {
				routeLabel += " · 本机 PTY"
			} else {
				routeLabel += " · 远程 PTY"
			}
			n.Text(c, routeLabel).FontSize(11).TextColor(t.TextMuted).SingleLine()
			n.Spacer(c).Grow(1)
			if workdir != "" {
				n.Text(c, workdir).Font("Menlo").FontSize(11).TextColor(t.TextMuted).SingleLine().MaxWidth(200).Ellipsis("…").TooltipWhenTruncated(workdir)
			}
		})
	})
}

func (v *View) hasActivePlanStep(detail domain.SessionDetail) bool {
	if detail.Plan == nil {
		return false
	}
	for _, s := range detail.Plan.Steps {
		if s.Status == "in_progress" {
			return true
		}
	}
	return false
}
