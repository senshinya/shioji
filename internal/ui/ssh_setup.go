package ui

import (
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/transport"
)

type sshTerminalPhase uint8

const (
	sshTerminalLoading sshTerminalPhase = iota
	sshTerminalRunning
	sshTerminalFinished
	sshTerminalFailed
	sshTerminalClosed
)

// A UI-owned, transient PTY. Only this setup program is closed; worker and
// conversation processes are never owned by this view. No transcript is saved.
type sshSetupTerminal struct {
	mu    sync.Mutex
	term  *terminal.Terminal
	phase sshTerminalPhase
	code  int
	err   error
}

// Keep terminal colors independent of form controls, with neutral selections in
// both appearances. ANSI program colors retain the terminal's normal palette.
var sshTerminalLight, sshTerminalDark = func() (*terminal.Theme, *terminal.Theme) {
	light, dark := terminal.LightTheme(), terminal.DarkTheme()
	light.Background, light.Foreground = style.Hex("#f5f5f5"), style.Hex("#252525")
	light.Cursor, light.CursorText = light.Foreground, light.Background
	light.Selection, light.SelectionText = style.Hex("#d8d8d8"), light.Foreground
	dark.Background, dark.Foreground = style.Hex("#151515"), style.Hex("#dedede")
	dark.Cursor, dark.CursorText = dark.Foreground, dark.Background
	dark.Selection, dark.SelectionText = style.Hex("#414141"), style.Hex("#ffffff")
	return light, dark
}()

func newSSHSetupTerminal(command []string, font string, invalidate func()) *sshSetupTerminal {
	return newSSHSetupTerminalWithSize(command, font, float32(app.DefaultTerminalFontSize), invalidate)
}

func newSSHSetupTerminalWithSize(command []string, font string, fontSize float32, invalidate func()) *sshSetupTerminal {
	s := &sshSetupTerminal{}
	font = strings.TrimSpace(font)
	if font != "" {
		font += ", "
	}
	font += "monospace"
	if fontSize < float32(app.MinTerminalFontSize) || fontSize > float32(app.MaxTerminalFontSize) {
		fontSize = float32(app.DefaultTerminalFontSize)
	}
	go func() {
		t, err := terminal.New(terminal.Options{Command: command, Font: terminal.Font{Family: font, Size: fontSize, LineHeight: 1.15}, Padding: terminal.Padding{X: 14, Y: 12}, Theme: sshTerminalLight, DarkTheme: sshTerminalDark, Cursor: terminal.CursorBlock, Scrollback: 128 << 10, ImageLimit: -1, NoClipboardWrite: true, ClipboardRead: terminal.ClipboardDeny, OnExit: func(code int) {
			s.mu.Lock()
			if s.phase != sshTerminalClosed {
				s.phase = sshTerminalFinished
				s.code = code
			}
			s.mu.Unlock()
			invalidate()
		}})
		s.mu.Lock()
		if s.phase == sshTerminalClosed {
			s.mu.Unlock()
			if t != nil {
				t.Close()
			}
			return
		}
		s.term, s.err = t, err
		if err != nil {
			s.phase = sshTerminalFailed
		} else if s.phase != sshTerminalFinished {
			s.phase = sshTerminalRunning
		}
		s.mu.Unlock()
		invalidate()
	}()
	return s
}
func (s *sshSetupTerminal) snapshot() (*terminal.Terminal, sshTerminalPhase, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.term, s.phase, s.code, s.err
}
func (s *sshSetupTerminal) close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.phase == sshTerminalClosed {
		s.mu.Unlock()
		return
	}
	s.phase = sshTerminalClosed
	t := s.term
	s.term = nil
	s.mu.Unlock()
	if t != nil {
		t.Close()
	}
}
func (v *View) retireSSHSetupTerminal() {
	if s := v.sshTerminal; s != nil {
		v.sshTerminal = nil
		time.AfterFunc(260*time.Millisecond, s.close)
	}
}

// CloseTransient releases UI-owned work when the window exits.
func (v *View) CloseTransient() {
	for key, wait := range v.transientDisconnect {
		if wait.cancel != nil {
			wait.cancel()
		}
		delete(v.transientDisconnect, key)
	}
	v.closeSchedulePage()
	v.stopQuotaTimers()
	for key, job := range v.remoteUploadJobs {
		job.cancel()
		delete(v.remoteUploadJobs, key)
	}
	if v.mermaid != nil {
		v.mermaid.close()
	}
	v.cancelPagedHistory()
	v.cancelFileLink()
	v.closeMarkdownImages()
	if v.attachmentPreview != nil {
		v.attachmentPreview.presence = previewHidden
		v.attachmentPreview.releaseMarkdown()
	}
	if v.secondary != nil {
		v.secondary.CloseTransient()
	}
	if v.sshTerminal != nil {
		v.sshTerminal.close()
		v.sshTerminal = nil
	}
	if v.remoteTerminal != nil {
		v.remoteTerminal.Close()
		v.remoteTerminal = nil
	}
}
func (v *View) startSSHKeySetup() {
	port, _ := strconv.Atoi(strings.TrimSpace(v.sshPort))
	ssh := v.setupSSH(port)
	command, err := ssh.KeySetupCommand()
	if err != nil {
		v.sshError = err.Error()
		v.bump(v.signals().devicesRev, v.signals().welcomeRev)
		return
	}
	if v.sshTerminal != nil {
		v.sshTerminal.close()
	}
	v.sshError = ""
	v.sshCheck = sshConfiguring
	prefs := v.Model.Preferences.Normalized()
	v.sshTerminal = newSSHSetupTerminalWithSize(command, prefs.EffectiveTerminalFont(), float32(prefs.TerminalFontSize), func() {
		v.post(func() {
			v.syncSSHSetupTerminal()
			v.bump(v.signals().devicesRev, v.signals().welcomeRev, v.signals().overlayRev)
		})
	})
	v.bump(v.signals().devicesRev, v.signals().welcomeRev, v.signals().overlayRev)
	v.Sync()
}
func (v *View) syncSSHSetupTerminal() {
	if v.sshTerminal == nil || v.sshCheck != sshConfiguring {
		return
	}
	_, phase, code, err := v.sshTerminal.snapshot()
	switch phase {
	case sshTerminalFinished:
		if code == 0 {
			v.checkSSHDevice()
		} else {
			v.sshCheck = sshNeedsKey
			v.sshError = "SSH 密钥设置未完成"
		}
	case sshTerminalFailed:
		v.sshCheck = sshNeedsKey
		v.sshError = "无法启动终端：" + err.Error()
	}
}
func (v *View) sshSetupContent(t *n.Theme) {
	c := n.Current()
	size := c.Size()
	review := n.Column().Key("host-key-review").Style(style.Width(style.Fill), style.Overflow(style.Clip))
	lastKey := n.NewSignal(v.sshHostKey)
	n.Watch(func() *transport.SSHHostKey {
		v.signals().devicesRev.Get()
		v.signals().welcomeRev.Get()
		return v.sshHostKey
	}, func(k, _ *transport.SSHHostKey) {
		if k != nil {
			lastKey.Set(k)
		}
	})
	animatedContentHeight(review, func() bool {
		v.signals().devicesRev.Get()
		v.signals().welcomeRev.Get()
		return v.sshHostKey != nil
	}, 240*time.Millisecond, func() {
		n.DynamicOn(lastKey.Get, func(hostKey *transport.SSHHostKey) {
			if hostKey == nil {
				return
			}
			n.Column().Style(style.Width(style.Fill), style.Padding(12), style.Gap(8), style.Radius(6), style.Background(style.Palette.Surface), style.Margin(8, 0, 0, 0)).Children(func() {
				n.Row().Style(style.Width(style.Fill), style.Align(style.Baseline)).Children(func() {
					n.Text("核对主机指纹").Style(style.FontSize(13), style.FixedLineHeight(20), style.Grow(1))
					configurationAction("复制核对命令").Tooltip("在目标 Mac 上运行并比对指纹").OnClick(func() {
						c.WriteClipboard(`for file in /etc/ssh/ssh_host_*_key.pub; do ssh-keygen -lf "$file" -E sha256; done`)
					})
				})
				n.Text(hostKey.Fingerprints).Style(
					style.Width(style.Fill),
					style.Font(func() string { return v.signals().appearanceSig.Get().CodeFont + ", monospace" }),
					style.FontSize(12),
					style.FixedLineHeight(20),
				).Selectable()
			})
		})
	})
	keyNote := n.Column().Key("ssh-key-hint").Style(style.Width(style.Fill), style.Overflow(style.Clip))
	animatedContentHeight(keyNote, func() bool {
		v.signals().devicesRev.Get()
		v.signals().welcomeRev.Get()
		return v.sshCheck == sshNeedsKey || v.sshCheck == sshConfiguring
	}, 180*time.Millisecond, func() {
		n.Text("首次设置免密登录需在终端输入目标 Mac 的登录密码，完成后将自动继续。").Style(style.Width(style.Fill), style.FontSize(12), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.Padding(8, 0, 0, 0))
	})
	panel := n.Column().Key("ssh-terminal-panel").Style(style.Width(style.Fill), style.Overflow(style.Clip))
	retainedTerm := n.NewSignal(v.sshTerminal)
	termBg := style.LightDark(sshTerminalLight.Background, sshTerminalDark.Background)
	termHeader := style.LightDark(style.Hex("#ebebeb"), style.Hex("#202020"))
	termBorder := style.LightDark(style.Hex("#d9d9d9"), style.Hex("#363636"))
	n.Watch(func() *sshSetupTerminal {
		v.signals().devicesRev.Get()
		v.signals().welcomeRev.Get()
		v.signals().overlayRev.Get()
		return v.sshTerminal
	}, func(term, _ *sshSetupTerminal) {
		if term != nil {
			retainedTerm.Set(term)
		}
	})
	animatedContentHeight(panel, func() bool {
		v.signals().devicesRev.Get()
		v.signals().welcomeRev.Get()
		v.signals().overlayRev.Get()
		return v.sshTerminal != nil
	}, 240*time.Millisecond, func() {
		n.DynamicOn(func() struct {
			term *sshSetupTerminal
			hasT bool
		} {
			v.signals().devicesRev.Get()
			v.signals().welcomeRev.Get()
			v.signals().overlayRev.Get()
			st := retainedTerm.Get()
			if st == nil {
				return struct {
					term *sshSetupTerminal
					hasT bool
				}{}
			}
			active, _, _, _ := st.snapshot()
			return struct {
				term *sshSetupTerminal
				hasT bool
			}{term: st, hasT: active != nil}
		}, func(snap struct {
			term *sshSetupTerminal
			hasT bool
		}) {
			if snap.term == nil {
				return
			}
			active, _, _, _ := snap.term.snapshot()
			captionFn := func() string {
				v.signals().devicesRev.Get()
				v.signals().welcomeRev.Get()
				v.signals().overlayRev.Get()
				_, phase, _, _ := snap.term.snapshot()
				if phase == sshTerminalLoading {
					return "正在准备终端"
				}
				return "ssh-copy-id"
			}
			n.Column().Style(style.Width(style.Fill), style.Padding(12, 0, 0, 0)).Children(func() {
				box := n.Column().Style(
					style.Width(style.Fill),
					style.Height(func() style.Length { return style.Px(min(240, max(160, size.Get().Height-420))) }),
					style.Radius(6),
					style.Overflow(style.Clip),
					style.Background(termBg),
					style.BorderWidth(1),
					style.BorderColor(termBorder),
				)
				box.Children(func() {
					n.Row().Key("terminal-caption").Style(style.Width(style.Fill), style.Height(30), style.Padding(0, 14), style.Gap(8), style.Align(style.Center), style.Background(termHeader)).Children(func() {
						inlineSymbol(terminalIcon, "ssh-copy-id", n.Font{Family: "monospace", Size: 11, Weight: 400}, 14, style.Palette.TextMuted)
						n.Text(captionFn).Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(400), style.TextColor(style.Palette.TextMuted)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
					})
					n.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(termBorder))
					if active != nil {
						terminal.View(active).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), fadeStyle(160*time.Millisecond)).AutoFocus().Label("SSH 设置终端")
					}
				})
			})
		})
	})
}
