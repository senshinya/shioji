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
	"github.com/egoist/mygo/style"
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
	rev      *n.Signal[uint64]
}

func (p *embeddedTerminalPanel) signal() *n.Signal[uint64] {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.rev == nil {
		p.rev = n.NewSignal(uint64(0))
	}
	return p.rev
}

func (p *embeddedTerminalPanel) bump() {
	sig := p.signal()
	sig.Set(sig.Peek() + 1)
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
	invalidate := func() {
		root.post(func() {
			panel.bump()
			root.bump(root.signals().inspectorRev)
		})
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
			panel.bump()
			root.bump(root.signals().inspectorRev)
			return
		}
		panel.bump()
		root.bump(root.signals().inspectorRev)
		go func() {
			term, err := terminal.New(opts)
			attachLocal(term, err, true)
		}()
		return
	}

	panel.bump()
	root.bump(root.signals().inspectorRev)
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
	panel.bump()
	v.splitRoot().bump(v.splitRoot().signals().inspectorRev)
}

var colorEmbeddedTerminalStrip = style.LightDark(style.Hex("#f5f5f5"), style.Hex("#161618"))

type embeddedTerminalViewKey struct {
	activeID   string
	hasBackend bool
	phase      remoteTerminalPhase
	errText    string
	exitCode   int
	deviceName string
}

func (v *View) embeddedTerminalBody(t *n.Theme, sessionID string) {
	panel := v.embeddedTerminalFor(sessionID)
	panel.mu.Lock()
	needAutoOpen := !panel.opened && len(panel.tabs) == 0 && v.Controller != nil
	panel.mu.Unlock()
	if needAutoOpen {
		v.openEmbeddedTerminalTab(panel)
	}

	n.Column().Key("embedded-terminal:"+sessionID).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		// Multi-tab sub-strip (`zsh · shioji` + `+`)
		n.Row().Key("term-subtabs").Style(
			style.Width(style.Fill), style.Height(34), style.Padding(0, 8), style.Gap(4), style.Align(style.Center),
			style.Background(colorEmbeddedTerminalStrip), style.BorderColor(style.Palette.Border), style.BorderWidth(1, 0, 1, 0),
		).Children(func() {
			n.Dynamic(func() {
				panel.signal().Get()
				panel.mu.Lock()
				tabs := append([]*embeddedTerminalTab(nil), panel.tabs...)
				activeID := panel.activeID
				panel.mu.Unlock()
				for _, tab := range tabs {
					tab := tab
					_, phase, title, _, _ := tab.snapshot()
					isActive := tab.id == activeID
					chip := control(6).Key("etab:"+tab.id).Style(style.Height(24), style.Padding(0, 6, 0, 8), style.Radius(6)).Label("终端标签：" + title)
					if isActive {
						chip.Style(style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border))
					}
					chip.Children(func() {
						n.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
							dotColor := style.Palette.TextMuted
							if phase == remoteTermRunning {
								dotColor = style.Palette.Success
							} else if phase == remoteTermFailed {
								dotColor = style.Palette.Danger
							}
							n.Box().Style(style.Width(5), style.Height(5), style.Radius(2.5), style.Background(dotColor)).Role(n.RoleNone)
							textColor := style.Palette.TextMuted
							if isActive {
								textColor = style.Palette.Text
							}
							n.Text(title).Style(style.FontSize(11), style.FixedLineHeight(16), style.SingleLine(true), style.MaxWidth(120), style.Ellipsis("…"), style.TextColor(textColor))
							if len(tabs) > 1 {
								closeBtn := control(4).Key("etab-close:"+tab.id).Style(style.Width(16), style.Height(16), style.Radius(4)).Label("关闭终端标签").Children(func() {
									n.Icon(closeIcon).Style(style.Width(cornerIconSize), style.Height(cornerIconSize), style.TextColor(style.Palette.TextMuted)).Role(n.RoleNone)
								})
								closeBtn.OnClick(func() {
									v.closeEmbeddedTerminalTab(panel, tab.id)
								})
							}
						})
					})
					chip.OnClick(func() {
						panel.mu.Lock()
						panel.activeID = tab.id
						panel.mu.Unlock()
						panel.bump()
						v.splitRoot().bump(v.splitRoot().signals().inspectorRev)
					})
				}
			})
			iconButton(plus, "新建终端标签").Key("term-add-tab").Style(style.Width(24), style.Height(24)).OnClick(func() {
				v.openEmbeddedTerminalTab(panel)
			})
		})

		// Terminal viewport — keyed on active tab identity & phase so title updates never remount PTY.
		n.Box().Key("term-viewport").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Background(colorCodeSurface)).Children(func() {
			n.DynamicOn(func() embeddedTerminalViewKey {
				panel.signal().Get()
				_, deviceName, _ := v.embeddedTerminalWorkdir()
				panel.mu.Lock()
				var active *embeddedTerminalTab
				for _, tab := range panel.tabs {
					if tab.id == panel.activeID {
						active = tab
						break
					}
				}
				panel.mu.Unlock()
				if active == nil {
					return embeddedTerminalViewKey{deviceName: deviceName}
				}
				backend, phase, _, errText, exitCode := active.snapshot()
				return embeddedTerminalViewKey{
					activeID:   active.id,
					hasBackend: backend != nil,
					phase:      phase,
					errText:    errText,
					exitCode:   exitCode,
					deviceName: deviceName,
				}
			}, func(key embeddedTerminalViewKey) {
				panel.mu.Lock()
				var active *embeddedTerminalTab
				for _, tab := range panel.tabs {
					if tab.id == key.activeID {
						active = tab
						break
					}
				}
				panel.mu.Unlock()
				if active == nil {
					n.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8), style.Padding(20)).Children(func() {
						n.Text("工作区终端").Style(style.FontSize(13), style.TextColor(style.Palette.Text))
						n.Text("在当前会话所属设备（"+key.deviceName+"）直接打开交互式终端").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
						ghost("启动终端").Style(style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Background(style.Palette.Surface)).OnClick(func() {
							v.openEmbeddedTerminalTab(panel)
						})
					})
					return
				}
				backend, phase, _, errText, exitCode := active.snapshot()
				if backend != nil {
					termFont := remoteTerminalFont(v.splitRoot().Model.Preferences)
					active.mu.Lock()
					needSetFont := active.appliedFont.Family != termFont.Family || active.appliedFont.Size != termFont.Size
					if needSetFont {
						active.appliedFont = termFont
					}
					active.mu.Unlock()
					if needSetFont {
						backend.SetFont(termFont)
					}
					backend.View("内嵌工作区终端", false).Key("et-vt:" + active.id)
				} else if phase == remoteTermConnecting {
					n.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
						serviceSpinner("正在连接终端", n.Font{Family: t.Font, Size: 12}, t.TextMuted)
						n.Text("正在连接 "+key.deviceName+" 终端…").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
					})
				} else {
					msg := errText
					if msg == "" && phase == remoteTermDisconnected {
						msg = fmt.Sprintf("终端会话已退出（退出码 %d）", exitCode)
					}
					n.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8), style.Padding(20)).Children(func() {
						n.Text(msg).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
						ghost("重新启动").Style(style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Background(style.Palette.Surface)).OnClick(func() {
							v.closeEmbeddedTerminalTab(panel, active.id)
							v.openEmbeddedTerminalTab(panel)
						})
					})
				}
			})
		})

		// Compact bottom status bar (device + workdir)
		n.Row().Key("term-status-bar").Style(
			style.Width(style.Fill), style.Height(28), style.Padding(0, 12), style.Gap(8), style.Align(style.Center),
			style.Background(colorEmbeddedTerminalStrip), style.BorderColor(style.Palette.Border), style.BorderWidth(1, 0, 0, 0),
		).Children(func() {
			n.Box().Style(style.Width(5), style.Height(5), style.Radius(2.5), style.Background(func() style.Color {
				v.signals().inspectorRev.Get()
				connID, _, _ := v.embeddedTerminalWorkdir()
				if !v.Model.Connected && connID != "" && connID != "local" {
					return style.Palette.Warning
				}
				return style.Palette.Success
			})).Role(n.RoleNone)
			n.Text(func() string {
				v.signals().inspectorRev.Get()
				connID, deviceName, _ := v.embeddedTerminalWorkdir()
				if connID == "" || connID == "local" {
					return deviceName + " · 本机 PTY"
				}
				return deviceName + " · 远程 PTY"
			}).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			n.Spacer().Style(style.Grow(1))
			n.Show(func() bool {
				v.signals().inspectorRev.Get()
				_, _, workdir := v.embeddedTerminalWorkdir()
				return workdir != ""
			}, func() {
				n.Text(func() string {
					v.signals().inspectorRev.Get()
					_, _, workdir := v.embeddedTerminalWorkdir()
					return workdir
				}).Style(style.Font("Menlo"), style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MaxWidth(200), style.Ellipsis("…")).TooltipTruncated()
			})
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
