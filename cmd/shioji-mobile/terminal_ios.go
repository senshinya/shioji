package main

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"shioji/internal/mobileclient"
	"shioji/internal/protocol"
	"shioji/internal/terminalvt"
)

type mobileTerminalPhase uint8

const (
	mobileTerminalConnecting mobileTerminalPhase = iota
	mobileTerminalConnected
	mobileTerminalExited
	mobileTerminalFailed
)

type mobileTerminalSession struct {
	app      *mobileApp
	window   *mygo.Window
	endpoint mobileclient.Endpoint
	device   string
	route    string

	screen *terminalvt.Screen
	input  mobileclient.TerminalInputState

	mu           sync.Mutex
	stream       mobileclient.TerminalStream
	cancel       context.CancelFunc
	closed       bool
	phase        mobileTerminalPhase
	transportTag string
	errMessage   string
	exitCode     int
	title        string
	cols         int
	rows         int

	// UI state accessed only on the main thread.
	renderer        mobileTerminalRenderer
	imeBuffer       string
	imeFocused      bool
	focusRequested  bool
	refocusPending  bool
	blurRequested   bool
	scrollOffset    int
	showTitleDetail bool

	// Touch scrollback / tap state on the terminal canvas.
	touchActive    bool
	touchDidDrag   bool
	touchDownY     float32
	touchLastY     float32
	touchDragAccum float32
}

type terminalDockPalette struct {
	canvas     ui.Color
	barBG      ui.Color
	stripBG    ui.Color
	line       ui.Color
	segTrack   ui.Color
	segActive  ui.Color
	segInk     ui.Color
	segMuted   ui.Color
	keyBG      ui.Color
	modKeyBG   ui.Color
	activeBG   ui.Color
	activeInk  ui.Color
	ink        ui.Color
	muted      ui.Color
	iconActive ui.Color
}

func terminalPalette(dark bool) terminalDockPalette {
	if dark {
		return terminalDockPalette{
			canvas:     ui.Hex("#151515"),
			barBG:      ui.Hex("#1b1b1f"),
			stripBG:    ui.Hex("#1e1e22"),
			line:       ui.RGBA(255, 255, 255, 0.09),
			segTrack:   ui.Hex("#2a2a2f"),
			segActive:  ui.Hex("#48484f"),
			segInk:     ui.Hex("#ffffff"),
			segMuted:   ui.Hex("#9b9ba2"),
			keyBG:      ui.Hex("#2f2f35"),
			modKeyBG:   ui.Hex("#25252a"),
			activeBG:   ui.Hex("#e9e9ec"),
			activeInk:  ui.Hex("#151515"),
			ink:        ui.Hex("#ececef"),
			muted:      ui.Hex("#9b9ba2"),
			iconActive: ui.RGBA(255, 255, 255, 0.12),
		}
	}
	return terminalDockPalette{
		canvas:     ui.Hex("#f5f5f5"),
		barBG:      ui.Hex("#eceef1"),
		stripBG:    ui.Hex("#f2f3f6"),
		line:       ui.RGBA(0, 0, 0, 0.09),
		segTrack:   ui.Hex("#dfe2e7"),
		segActive:  ui.Hex("#ffffff"),
		segInk:     ui.Hex("#18181b"),
		segMuted:   ui.Hex("#6b7280"),
		keyBG:      ui.Hex("#ffffff"),
		modKeyBG:   ui.Hex("#dfe3e8"),
		activeBG:   ui.Hex("#1c1c1e"),
		activeInk:  ui.Hex("#ffffff"),
		ink:        ui.Hex("#18181b"),
		muted:      ui.Hex("#6b7280"),
		iconActive: ui.RGBA(0, 0, 0, 0.08),
	}
}

func (a *mobileApp) openRemoteTerminal(parent *mygo.Window) {
	if a.terminalPage != nil && a.pageCurrent(a.terminalPage) {
		return
	}
	endpoint := a.activeEndpoint()
	routeLabel := "直连"
	if endpoint.TailnetPeerID != "" {
		routeLabel = "Tailnet"
	}

	s := &mobileTerminalSession{
		app:      a,
		endpoint: endpoint,
		device:   a.deviceName(),
		route:    routeLabel,
		screen:   terminalvt.New(80, 24),
		input:    mobileclient.NewTerminalInputState(),
		phase:    mobileTerminalConnecting,
		cols:     80,
		rows:     24,
	}
	s.screen.OnReply = func(reply []byte) { s.sendBytes(reply) }
	s.screen.OnTitle = func(title string) {
		s.mu.Lock()
		s.title = title
		s.mu.Unlock()
		s.invalidate()
	}

	w := a.page("远程终端", func(c *ui.Context) {
		s.draw(c)
	})
	s.window = w
	a.terminalPage = w

	w.OnClosed(func() {
		s.shutdown()
		if a.terminalPage == w {
			a.terminalPage = nil
		}
	})

	// Start connecting immediately in parallel with the modal transition.
	s.connect()

	a.callUIKit("presentImmersive", map[string]any{
		"window":       w.NativeHandle(),
		"reduceMotion": a.preferences.ReduceMotion,
		"background":   [2]int{0xf5f5f5, 0x151515},
	}, func(err error) {
		if err != nil {
			s.shutdown()
			if a.terminalPage == w {
				a.terminalPage = nil
			}
			w.Close()
			return
		}
		// Focus the native IME input once the modal presentation has completed
		// and the view is mounted in the key window.
		if s.input.Mode == mobileclient.TerminalInputSystem {
			s.focusRequested = true
			s.invalidate()
		}
	})
}

func (s *mobileTerminalSession) dismiss() {
	s.shutdown()
	if s.window != nil {
		s.app.callUIKit("dismissImmersive", map[string]uintptr{"window": s.window.NativeHandle()}, nil)
	}
}

func (s *mobileTerminalSession) invalidate() {
	w := s.window
	if w == nil {
		return
	}
	mygo.RunOnMain(func() {
		if s.app.pageCurrent(w) {
			w.Invalidate()
		}
	})
}

func (s *mobileTerminalSession) shutdown() {
	s.mu.Lock()
	s.closed = true
	cancel := s.cancel
	stream := s.stream
	s.cancel = nil
	s.stream = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if stream != nil {
		_ = stream.Close()
	}
}

func (s *mobileTerminalSession) connect() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	prevCancel := s.cancel
	prevStream := s.stream
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.stream = nil
	s.phase = mobileTerminalConnecting
	s.errMessage = ""
	s.transportTag = ""
	cols, rows := s.cols, s.rows
	s.mu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}
	if prevStream != nil {
		_ = prevStream.Close()
	}
	s.invalidate()

	signer, err := s.app.identity()
	if err != nil {
		s.fail(friendlyMobileError(err.Error()))
		return
	}
	routeDial := s.app.routeDial()
	endpoint := s.endpoint

	go func() {
		stream, tag, err := endpoint.OpenTerminal(ctx, signer, routeDial, protocol.TerminalOpenRequest{
			Cols: cols,
			Rows: rows,
			Term: "xterm-256color",
		})
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.fail(friendlyMobileError(err.Error()))
			return
		}

		s.mu.Lock()
		if s.closed || ctx.Err() != nil {
			s.mu.Unlock()
			_ = stream.Close()
			return
		}
		s.stream = stream
		s.phase = mobileTerminalConnected
		s.transportTag = tag
		curCols, curRows := s.cols, s.rows
		s.mu.Unlock()

		if curCols != cols || curRows != rows {
			_ = stream.Resize(curCols, curRows)
		}
		s.invalidate()

		buf := make([]byte, 4096)
		for {
			n, readErr := stream.Read(buf)
			if n > 0 {
				_, _ = s.screen.Write(buf[:n])
				s.invalidate()
			}
			if readErr != nil {
				if ctx.Err() != nil {
					return
				}
				code, hasCode := stream.ExitCode()
				s.mu.Lock()
				if s.stream == stream {
					s.stream = nil
					if hasCode || readErr == io.EOF {
						s.phase = mobileTerminalExited
						s.exitCode = code
					} else {
						s.phase = mobileTerminalFailed
						s.errMessage = friendlyMobileError(readErr.Error())
					}
				}
				s.mu.Unlock()
				_ = stream.Close()
				s.invalidate()
				return
			}
		}
	}()
}

func (s *mobileTerminalSession) fail(msg string) {
	s.mu.Lock()
	s.phase = mobileTerminalFailed
	s.errMessage = msg
	s.mu.Unlock()
	s.invalidate()
}

func (s *mobileTerminalSession) sendBytes(data []byte) {
	if len(data) == 0 {
		return
	}
	s.mu.Lock()
	stream := s.stream
	s.mu.Unlock()
	if stream == nil {
		return
	}
	s.scrollOffset = 0
	payload := append([]byte(nil), data...)
	go func() {
		_, _ = stream.Write(payload)
	}()
}

func (s *mobileTerminalSession) syncGridSize(cols, rows int) {
	if cols <= 0 || rows <= 0 {
		return
	}
	s.mu.Lock()
	if s.cols == cols && s.rows == rows {
		s.mu.Unlock()
		return
	}
	s.cols, s.rows = cols, rows
	stream := s.stream
	s.mu.Unlock()

	s.screen.Resize(cols, rows)
	if stream != nil {
		go func() { _ = stream.Resize(cols, rows) }()
	}
	s.invalidate()
}

func (s *mobileTerminalSession) statusSnapshot() (mobileTerminalPhase, string, string, int, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.phase, s.transportTag, s.errMessage, s.exitCode, s.title
}

func (s *mobileTerminalSession) requestKeyboard(keyboardOpen bool) {
	if s.input.Mode != mobileclient.TerminalInputSystem {
		s.input.Mode = mobileclient.TerminalInputSystem
	}
	s.blurRequested = false
	if s.imeFocused && !keyboardOpen {
		// Force Active true -> false -> true so UIKit resets keyboardDismissed
		// and reopens the system keyboard reliably.
		s.refocusPending = true
	} else {
		s.focusRequested = true
	}
	s.invalidate()
}

func (s *mobileTerminalSession) scrollByPixels(dy float32, snap terminalvt.Snapshot) {
	stepH := s.renderer.cellH
	if stepH <= 0 {
		stepH = 18
	}
	s.touchDragAccum += dy
	lines := int(s.touchDragAccum / stepH)
	if lines == 0 {
		return
	}
	s.touchDragAccum -= float32(lines) * stepH
	if snap.AltScreen {
		// In alternate screen apps (less, vim, tmux), map vertical drags to arrow keys.
		key := terminalvt.KeyDown
		count := lines
		if lines > 0 {
			key = terminalvt.KeyUp
		} else {
			count = -lines
		}
		for range min(count, 6) {
			s.sendBytes(terminalvt.EncodeSpecialKey(key, false, false, false, snap.AppCursor))
		}
		return
	}
	if snap.ScrollbackLen <= 0 {
		s.scrollOffset = 0
		return
	}
	next := s.scrollOffset + lines
	if next < 0 {
		next = 0
	}
	if next > snap.ScrollbackLen {
		next = snap.ScrollbackLen
	}
	if next != s.scrollOffset {
		s.scrollOffset = next
		s.invalidate()
	}
}

func (s *mobileTerminalSession) pasteFromClipboard(snap terminalvt.Snapshot) {
	if text := mygo.Clipboard.ReadText(); text != "" {
		s.sendBytes(s.input.EncodePaste(text, snap.BracketedPaste))
	}
}

func (s *mobileTerminalSession) draw(c *ui.Context) {
	p := palette(c)
	dark := c.Theme().Dark
	tp := terminalPalette(dark)

	// Unify c.Root() with the terminal canvas so there is zero color seam
	// behind the status bar or home indicator.
	c.Root().Background(tp.canvas)

	// MyGo's engine.padInsets already pads c.Root() by (topSafe, rightSafe,
	// max(bottomSafe, keyboardHeight), leftSafe). Only use bottomSafe to
	// distinguish keyboard-open vs home-indicator-only for the bottom dock.
	_, _, bottomSafe, _ := c.SafeArea()
	keyboardOpen := mobileclient.ComposerKeyboardVisible(bottomSafe * c.Zoom())
	if s.window != nil && !keyboardOpen && s.app.composerKeyboardDismissed == s.window.NativeHandle() {
		s.app.composerKeyboardDismissed = 0
	}

	phase, transportTag, errMsg, exitCode, oscTitle := s.statusSnapshot()
	snap := s.screen.Snapshot(s.scrollOffset)
	if s.scrollOffset > snap.ScrollbackLen {
		s.scrollOffset = snap.ScrollbackLen
	}

	fontSize := s.input.FontSize
	if fontSize <= 0 {
		fontSize = mobileclient.DefaultMobileTerminalFontSize
	}

	btnSize := min(float32(36), mobileHeaderSize(c))
	canvasTop := btnSize + 10
	activeCursor := s.input.Mode == mobileclient.TerminalInputKeys || (s.imeFocused && keyboardOpen)

	root := ui.Box(c.Key("mobile-terminal-root")).Fill().Background(tp.canvas)
	root.Children(func() {
		// Main vertical layout: edge-to-edge VT canvas + bottom dock.
		ui.Column(c.Key("mobile-terminal-layout")).Fill().Children(func() {
			// Direct Painter cell-grid terminal viewport with touch scrollback & tap-to-focus.
			viewport := ui.Box(c.Key("mobile-terminal-viewport")).FillWidth().Grow(1).Basis(0).MinHeight(0).
				Clip().KeepFocus()
			viewport.Draw(func(painter *ui.Painter, r ui.Rect) {
				cols, rows := s.renderer.paint(
					painter, r, snap, s.app.codeFont(), fontSize, canvasTop,
					dark, tp.canvas, activeCursor, s.scrollOffset,
				)
				if cols > 0 && rows > 0 {
					s.syncGridSize(cols, rows)
				}
			})
			viewport.HandleInput(func(ev ui.InputEvent) bool {
				switch ev.Kind {
				case ui.InputPointerDown:
					if ev.Button != 0 {
						return false
					}
					s.touchActive = true
					s.touchDidDrag = false
					s.touchDownY = ev.Y
					s.touchLastY = ev.Y
					s.touchDragAccum = 0
					return true
				case ui.InputPointerMove:
					if !s.touchActive {
						return false
					}
					dy := ev.Y - s.touchLastY
					s.touchLastY = ev.Y
					if !s.touchDidDrag {
						delta := ev.Y - s.touchDownY
						if delta < 0 {
							delta = -delta
						}
						if delta > 6 {
							s.touchDidDrag = true
						}
					}
					if s.touchDidDrag {
						s.scrollByPixels(dy, snap)
					}
					return true
				case ui.InputPointerUp:
					if !s.touchActive {
						return false
					}
					wasDrag := s.touchDidDrag
					s.touchActive = false
					s.touchDidDrag = false
					s.touchDragAccum = 0
					if !ev.Canceled && !wasDrag && s.input.Mode == mobileclient.TerminalInputSystem && !keyboardOpen {
						s.requestKeyboard(keyboardOpen)
					}
					return true
				case ui.InputScroll:
					s.scrollByPixels(-ev.DY, snap)
					return true
				}
				return false
			})

			// Floating scroll-to-bottom pill when reading scrollback history.
			if s.scrollOffset > 0 {
				ui.Row(c.Key("scroll-bottom-row")).FillWidth().Shrink(0).Justify(ui.Center).Padding(0, 12, 6).Children(func() {
					pill := floatingSurface(c, mobileButton(c.Key("jump-bottom"), "回到底部", func() {
						s.scrollOffset = 0
					}).KeepFocus().Padding(5, 12), 16)
					pill.Children(func() {
						oneLine(c, fmt.Sprintf("↑ 已上翻 %d 行 · 回到底部", s.scrollOffset), 11.5, p.ink)
					})
				})
			}

			// Connection / exit status banner when not connected.
			if phase != mobileTerminalConnected {
				s.drawStatusBanner(c, phase, errMsg, exitCode)
			}

			// Bottom input surface: System IME + shortcut dock OR 6-row Keys keyboard.
			if s.input.Mode == mobileclient.TerminalInputKeys {
				s.drawKeysDock(c, tp, snap, bottomSafe, keyboardOpen)
			} else {
				s.drawSystemIMEDock(c, tp, snap, bottomSafe, keyboardOpen)
			}
		})

		// Immersive floating glass top bar anchored directly inside c.Root() (below status bar).
		s.drawFloatingTopBar(c, btnSize, phase, transportTag, oscTitle)
	})
}

func (s *mobileTerminalSession) drawFloatingTopBar(c *ui.Context, btnSize float32, phase mobileTerminalPhase, transportTag, oscTitle string) {
	p := palette(c)
	radius := btnSize / 2
	bar := ui.Row(c.Key("floating-top-bar")).Absolute().Top(4).Left(12).Right(12).ZIndex(30).
		AlignItems(ui.Center).Gap(8)
	bar.Children(func() {
		// Left: circular floating glass Back button.
		backBtn := floatingSurface(c, mobileButton(c.Key("terminal-back"), "关闭远程终端", func() {
			s.dismiss()
		}).Size(btnSize, btnSize).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).KeepFocus(), radius)
		backBtn.Children(func() {
			ui.Icon(c, backSymbol).Size(16, 16).TextColor(p.ink).PassThrough()
		})

		// Center: folded floating glass device & status pill.
		ui.Row(c.Key("terminal-pill-wrap")).Grow(1).MinWidth(0).Justify(ui.Center).Children(func() {
			dotColor := p.warning
			switch phase {
			case mobileTerminalConnected:
				dotColor = p.active
			case mobileTerminalFailed:
				dotColor = p.danger
			case mobileTerminalExited:
				dotColor = p.secondary
			}
			pill := floatingSurface(c, mobileButton(c.Key("terminal-device-pill"), s.device+" 终端状态", func() {
				s.showTitleDetail = !s.showTitleDetail
			}).Height(btnSize-2).MaxWidthPercent(96).Padding(0, 12).AlignItems(ui.Center).Gap(7).KeepFocus(), (btnSize-2)/2)
			pill.Children(func() {
				ui.Box(c.Key("status-dot")).Size(7, 7).Radius(3.5).Shrink(0).Background(dotColor).PassThrough()
				title := s.device + " · " + s.route
				if s.showTitleDetail && oscTitle != "" {
					title = oscTitle
				}
				oneLine(c, title, 12, p.ink).Bold()
				if s.showTitleDetail && transportTag != "" {
					oneLine(c, transportTag, 10.5, p.secondary).Shrink(0)
				}
			})
		})

		// Right: circular floating glass More menu button.
		moreBtn := floatingSurface(c, mobileButton(c.Key("terminal-more"), "终端更多操作", nil).
			Size(btnSize, btnSize).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).KeepFocus(), radius)
		moreBtn.Menu(func(m *ui.Menu) {
			if m.Item("粘贴").Chosen() {
				s.pasteFromClipboard(s.screen.Snapshot(0))
			}
			if m.Item("复制全部输出").Chosen() {
				copyTextWithFeedback(c, "copy-terminal", s.screen.PlainText(), "已复制终端输出")
			}
			if m.Item("清屏").Chosen() {
				s.screen.ClearScrollbackAndScreen()
				s.scrollOffset = 0
				s.sendBytes([]byte{0x0c}) // Ctrl+L redraw prompt
			}
			m.Separator()
			if m.Item("放大字号").Chosen() {
				s.input.ZoomIn()
			}
			if m.Item("缩小字号").Chosen() {
				s.input.ZoomOut()
			}
			if m.Item("默认字号").Chosen() {
				s.input.ResetZoom()
			}
			m.Separator()
			if m.Item("向上翻页").Chosen() {
				snap := s.screen.Snapshot(s.scrollOffset)
				s.scrollOffset = min(snap.ScrollbackLen, s.scrollOffset+max(6, snap.Rows/2))
			}
			if m.Item("向下翻页").Chosen() {
				snap := s.screen.Snapshot(s.scrollOffset)
				s.scrollOffset = max(0, s.scrollOffset-max(6, snap.Rows/2))
			}
			m.Separator()
			if m.Item("重新连接").Chosen() {
				s.connect()
			}
			if m.Item("关闭终端").Chosen() {
				s.dismiss()
			}
		})
		moreBtn.Children(func() {
			ui.Icon(c, moreSymbol).Size(16, 16).TextColor(p.ink).PassThrough()
		})
	})
}

func (s *mobileTerminalSession) drawStatusBanner(c *ui.Context, phase mobileTerminalPhase, errMsg string, exitCode int) {
	p := palette(c)
	ui.Row(c.Key("terminal-status-banner")).FillWidth().Shrink(0).Padding(4, 12, 6).Children(func() {
		banner := floatingSurface(c, ui.Row(c.Key("banner-card")).FillWidth().Padding(8, 12).
			AlignItems(ui.Center).Gap(10), 12)
		banner.Children(func() {
			switch phase {
			case mobileTerminalConnecting:
				oneLine(c, "正在建立远程 PTY 连接…", 12, p.secondary).Grow(1)
			case mobileTerminalExited:
				oneLine(c, fmt.Sprintf("终端会话已退出（退出码 %d）", exitCode), 12, p.ink).Grow(1)
				action(c.Key("reconnect"), "重新连接", func() { s.connect() }).KeepFocus()
			case mobileTerminalFailed:
				msg := errMsg
				if msg == "" {
					msg = "无法连接远程终端"
				}
				label(c, msg, 12, p.danger).Grow(1)
				action(c.Key("retry"), "重试", func() { s.connect() }).KeepFocus()
			}
		})
	})
}

func (s *mobileTerminalSession) drawDockControlRow(
	c *ui.Context,
	tp terminalDockPalette,
	snap terminalvt.Snapshot,
	keyboardOpen bool,
	extraBottom float32,
	marginBottom float32,
) {
	inKeys := s.input.Mode == mobileclient.TerminalInputKeys
	row := ui.Row(c.Key("terminal-control-row")).FillWidth().Shrink(0).Background(tp.barBG).
		BorderWidth(1, 0, 0, 0).BorderColor(tp.line).
		Padding(5, 8, extraBottom+5, 8).
		Margin(0, 0, marginBottom, 0).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6)
	row.Children(func() {
		// Left utility buttons: Paste + Shortcut strip toggle (in text mode).
		ui.Row(c.Key("ctrl-left")).Width(68).AlignItems(ui.Center).Gap(4).Children(func() {
			s.dockIconButton(c.Key("dock-paste"), "粘贴", copySymbol, false, func() {
				s.pasteFromClipboard(snap)
			}, tp)
			if !inKeys {
				s.dockIconButton(c.Key("dock-strip-toggle"), "切换快捷按键栏", terminalSymbol, !s.input.ShortcutsCollapsed, func() {
					s.input.ToggleShortcuts()
				}, tp)
			}
		})

		// Center segmented mode switch: 文字 (System IME) | 按键 (6-row Keys).
		ui.Row(c.Key("mode-seg")).Height(28).Width(132).Padding(2).Radius(8).Background(tp.segTrack).AlignItems(ui.Center).Children(func() {
			s.modeSegmentButton(c.Key("seg-text"), "文字", !inKeys, tp, func() {
				if inKeys {
					s.input.Mode = mobileclient.TerminalInputSystem
					s.requestKeyboard(keyboardOpen)
				} else if !keyboardOpen {
					s.requestKeyboard(keyboardOpen)
				}
			})
			s.modeSegmentButton(c.Key("seg-keys"), "按键", inKeys, tp, func() {
				if !inKeys {
					s.input.Mode = mobileclient.TerminalInputKeys
					s.blurRequested = true
					s.refocusPending = false
					s.focusRequested = false
				}
			})
		})

		// Right keyboard control: Dismiss keyboard / Keys OR Reopen keyboard.
		ui.Row(c.Key("ctrl-right")).Width(68).Justify(ui.End).AlignItems(ui.Center).Gap(4).Children(func() {
			if inKeys {
				s.dockIconButton(c.Key("dock-hide-keys"), "收起按键键盘", downSymbol, false, func() {
					s.input.Mode = mobileclient.TerminalInputSystem
					s.blurRequested = true
					s.focusRequested = false
					s.refocusPending = false
				}, tp)
			} else if keyboardOpen {
				s.dockIconButton(c.Key("dock-hide-kb"), "收起键盘", downSymbol, false, func() {
					s.blurRequested = true
					s.focusRequested = false
					s.refocusPending = false
				}, tp)
			} else {
				s.dockIconButton(c.Key("dock-show-kb"), "打开键盘", keyboardSymbol, false, func() {
					s.requestKeyboard(keyboardOpen)
				}, tp)
			}
		})
	})
}

func (s *mobileTerminalSession) modeSegmentButton(c *ui.Context, title string, active bool, tp terminalDockPalette, onClick func()) {
	bg := ui.Color{}
	ink := tp.segMuted
	if active {
		bg = tp.segActive
		ink = tp.segInk
	}
	btn := mobileButton(c, title, onClick).KeepFocus().Grow(1).Basis(0).MinWidth(0).Height(24).
		Radius(6).Background(bg).AlignItems(ui.Center).Justify(ui.Center)
	btn.Children(func() {
		t := oneLine(c, title, 11.5, ink)
		if active {
			t.Bold()
		}
	})
}

func (s *mobileTerminalSession) dockIconButton(c *ui.Context, title string, symbol *ui.SVG, active bool, onClick func(), tp terminalDockPalette) {
	bg := ui.Color{}
	ink := tp.ink
	if active {
		bg = tp.iconActive
	}
	btn := mobileButton(c, title, onClick).KeepFocus().Size(32, 30).Radius(7).Background(bg).
		AlignItems(ui.Center).Justify(ui.Center).Shrink(0)
	btn.Children(func() {
		ui.Icon(c, symbol).Size(15, 15).TextColor(ink).PassThrough()
	})
}

func (s *mobileTerminalSession) drawSystemIMEDock(c *ui.Context, tp terminalDockPalette, snap terminalvt.Snapshot, bottomSafe float32, keyboardOpen bool) {
	p := palette(c)

	// Native system IME capture: disables autocapitalization and autocorrection
	// for terminal commands while preserving full Chinese/CJK IME composition.
	imeRow := ui.Row(c.Key("ime-capture-row")).FillWidth().Shrink(0).Padding(0, 12, 0).AlignItems(ui.Center)
	var composing bool
	imeRow.Children(func() {
		var field ui.Element
		field = ui.TextInputBase(c.Key("terminal-ime-input"), &s.imeBuffer).
			Label("终端键盘输入").
			Capitalize(ui.CapitalizeNone).
			Autocorrect(false).
			Grow(1).MinWidth(0).FontSize(13).TextColor(p.ink).
			OnPaste(func(text string) bool {
				if text == "" {
					return false
				}
				s.sendBytes(s.input.EncodePaste(text, snap.BracketedPaste))
				return true
			}).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Composing() {
					return false
				}
				if b := s.encodeTextKey(k, snap.AppCursor); len(b) > 0 {
					s.sendBytes(b)
					if k.Text() != "" {
						k.SetText("")
					}
					return true
				}
				return false
			}).
			OnChange(func() {
				if s.imeBuffer != "" && !field.Composing() {
					committed := s.imeBuffer
					s.imeBuffer = ""
					s.sendBytes(s.input.EncodeText(committed))
				}
			})

		s.imeFocused = field.Focused()
		composing = field.Composing()
		if s.imeBuffer != "" && !composing {
			committed := s.imeBuffer
			s.imeBuffer = ""
			s.sendBytes(s.input.EncodeText(committed))
		}
		if composing {
			field.Height(30).Padding(4, 10).Radius(8).Background(p.floating).Border(1, p.floatingEdge)
		} else {
			// Keep the native input mounted for iOS UITextInput without consuming visible space.
			field.Height(1).Opacity(0.01)
		}
		if s.refocusPending {
			c.Root().Focus(ui.FocusOptions{PreventScroll: true})
			s.refocusPending = false
			s.focusRequested = true
			c.After(16 * time.Millisecond)
		} else if s.focusRequested {
			field.Focus(ui.FocusOptions{PreventScroll: true})
			s.focusRequested = false
		}
		if s.blurRequested {
			c.Root().Focus(ui.FocusOptions{PreventScroll: true})
			s.blurRequested = false
		}
	})
	if composing {
		imeRow.Padding(0, 12, 6)
	}

	// Optional horizontally scrollable terminal shortcut strip above the control row.
	if !s.input.ShortcutsCollapsed {
		strip := ui.Row(c.Key("shortcut-strip-bar")).FillWidth().Shrink(0).Background(tp.stripBG).
			BorderWidth(1, 0, 0, 0).BorderColor(tp.line).Padding(5, 8, 5, 8).AlignItems(ui.Center).Gap(6)
		strip.Children(func() {
			ui.ScrollHorizontal(c.Key("shortcut-strip")).Grow(1).Basis(0).MinWidth(0).Scrollbars(false).Children(func() {
				ui.Row(c.Key("shortcut-keys")).AlignItems(ui.Center).Gap(5).Children(func() {
					s.shortcutPill(c.Key("k-esc"), "Esc", false, tp, func() {
						s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyEsc, snap.AppCursor))
					})
					s.shortcutPill(c.Key("k-tab"), "Tab", false, tp, func() {
						s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyTab, snap.AppCursor))
					})
					s.shortcutPill(c.Key("k-ctrl"), "Ctrl", s.input.CtrlLatched, tp, func() {
						s.input.ToggleCtrl()
					})
					s.shortcutPill(c.Key("k-alt"), "Alt", s.input.AltLatched, tp, func() {
						s.input.ToggleAlt()
					})
					s.shortcutPill(c.Key("k-up"), "↑", false, tp, func() {
						s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyUp, snap.AppCursor))
					})
					s.shortcutPill(c.Key("k-down"), "↓", false, tp, func() {
						s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyDown, snap.AppCursor))
					})
					s.shortcutPill(c.Key("k-left"), "←", false, tp, func() {
						s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyLeft, snap.AppCursor))
					})
					s.shortcutPill(c.Key("k-right"), "→", false, tp, func() {
						s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyRight, snap.AppCursor))
					})
					s.shortcutPill(c.Key("k-ctrlc"), "^C", false, tp, func() {
						s.sendBytes([]byte{0x03})
					})
					s.shortcutPill(c.Key("k-ctrld"), "^D", false, tp, func() {
						s.sendBytes([]byte{0x04})
					})
					s.shortcutPill(c.Key("k-pipe"), "|", false, tp, func() {
						s.sendBytes(s.input.EncodeText("|"))
					})
					s.shortcutPill(c.Key("k-slash"), "/", false, tp, func() {
						s.sendBytes(s.input.EncodeText("/"))
					})
					s.shortcutPill(c.Key("k-dash"), "-", false, tp, func() {
						s.sendBytes(s.input.EncodeText("-"))
					})
					s.shortcutPill(c.Key("k-tilde"), "~", false, tp, func() {
						s.sendBytes(s.input.EncodeText("~"))
					})
					s.shortcutPill(c.Key("k-home"), "Home", false, tp, func() {
						s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyHome, snap.AppCursor))
					})
					s.shortcutPill(c.Key("k-end"), "End", false, tp, func() {
						s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyEnd, snap.AppCursor))
					})
				})
			})
		})
	}

	// When keyboard is open, c.Root() already pads above the keyboard, so add
	// zero extra bottom padding/margin. When closed, extend the control row
	// seamlessly under the home indicator using MyGo's full-bleed bar idiom.
	var extraBottom, marginBottom float32
	if !keyboardOpen && bottomSafe > 0 {
		extraBottom = bottomSafe
		marginBottom = -bottomSafe
	}
	s.drawDockControlRow(c, tp, snap, keyboardOpen, extraBottom, marginBottom)
}

func (s *mobileTerminalSession) shortcutPill(c *ui.Context, title string, active bool, tp terminalDockPalette, onClick func()) {
	bg := tp.keyBG
	ink := tp.ink
	if active {
		bg = tp.activeBG
		ink = tp.activeInk
	}
	btn := mobileButton(c, title, onClick).KeepFocus().Height(28).MinWidth(32).
		Padding(0, 8).Radius(7).Background(bg).AlignItems(ui.Center).Justify(ui.Center).Shrink(0)
	btn.Children(func() {
		oneLine(c, title, 11.5, ink).Bold()
	})
}

func (s *mobileTerminalSession) drawKeysDock(c *ui.Context, tp terminalDockPalette, snap terminalvt.Snapshot, bottomSafe float32, keyboardOpen bool) {
	if s.blurRequested {
		c.Root().Focus(ui.FocusOptions{PreventScroll: true})
		s.blurRequested = false
	}
	s.imeFocused = false

	// Control row sits cleanly on top of the 6-row Keys keyboard.
	s.drawDockControlRow(c, tp, snap, keyboardOpen, 0, 0)

	var extraBottom, marginBottom float32
	if !keyboardOpen && bottomSafe > 0 {
		extraBottom = bottomSafe
		marginBottom = -bottomSafe
	}

	kb := ui.Column(c.Key("keys-keyboard")).FillWidth().Shrink(0).Background(tp.barBG).
		Padding(6, 5, extraBottom+6, 5).Margin(0, 0, marginBottom, 0).Gap(5)
	kb.Children(func() {
		// Row 1: Navigation & editing keys.
		ui.Row(c.Key("kb-row-1")).FillWidth().Gap(4).Children(func() {
			s.keyCap(c.Key("esc"), "Esc", 1, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyEsc, snap.AppCursor)) })
			s.keyCap(c.Key("tab"), "Tab", 1, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyTab, snap.AppCursor)) })
			s.keyCap(c.Key("home"), "Home", 1.1, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyHome, snap.AppCursor)) })
			s.keyCap(c.Key("end"), "End", 1, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyEnd, snap.AppCursor)) })
			s.keyCap(c.Key("pgup"), "PgUp", 1.1, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyPageUp, snap.AppCursor)) })
			s.keyCap(c.Key("pgdn"), "PgDn", 1.1, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyPageDown, snap.AppCursor)) })
			s.keyCap(c.Key("del"), "Del", 1, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyDelete, snap.AppCursor)) })
		})

		// Row 2: Numbers & punctuation + Backspace.
		s.drawRuneRow(c.Key("kb-row-2"), tp, [][2]string{
			{"`", "~"}, {"1", "!"}, {"2", "@"}, {"3", "#"}, {"4", "$"}, {"5", "%"},
			{"6", "^"}, {"7", "&"}, {"8", "*"}, {"9", "("}, {"0", ")"}, {"-", "_"}, {"=", "+"},
		}, func() {
			s.keyCap(c.Key("bs"), "⌫", 1.4, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyBackspace, snap.AppCursor)) })
		})

		// Row 3: QWERTY + brackets.
		s.drawRuneRow(c.Key("kb-row-3"), tp, [][2]string{
			{"q", "Q"}, {"w", "W"}, {"e", "E"}, {"r", "R"}, {"t", "T"}, {"y", "Y"},
			{"u", "U"}, {"i", "I"}, {"o", "O"}, {"p", "P"}, {"[", "{"}, {"]", "}"}, {"\\", "|"},
		}, nil)

		// Row 4: ASDF + Enter.
		s.drawRuneRow(c.Key("kb-row-4"), tp, [][2]string{
			{"a", "A"}, {"s", "S"}, {"d", "D"}, {"f", "F"}, {"g", "G"}, {"h", "H"},
			{"j", "J"}, {"k", "K"}, {"l", "L"}, {";", ":"}, {"'", "\""},
		}, func() {
			s.keyCap(c.Key("ret"), "⏎", 1.7, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyEnter, snap.AppCursor)) })
		})

		// Row 5: Shift + ZXCV + Up arrow.
		ui.Row(c.Key("kb-row-5")).FillWidth().Gap(3.5).Children(func() {
			s.keyCap(c.Key("shift"), "⇧", 1.3, true, s.input.ShiftLatched, tp, func() { s.input.ToggleShift() })
			for _, pair := range [][2]string{
				{"z", "Z"}, {"x", "X"}, {"c", "C"}, {"v", "V"}, {"b", "B"},
				{"n", "N"}, {"m", "M"}, {",", "<"}, {".", ">"}, {"/", "?"},
			} {
				lower, shifted := pair[0], pair[1]
				shown := lower
				if s.input.ShiftLatched {
					shown = shifted
				}
				s.keyCap(c.Key(lower), shown, 1, false, false, tp, func() {
					s.sendBytes(s.input.EncodeKeyRune(lower, shifted))
				})
			}
			s.keyCap(c.Key("up"), "↑", 1.2, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyUp, snap.AppCursor)) })
		})

		// Row 6: Modifiers + ^C + Space + Arrows.
		ui.Row(c.Key("kb-row-6")).FillWidth().Gap(4).Children(func() {
			s.keyCap(c.Key("ctrl"), "Ctrl", 1.25, true, s.input.CtrlLatched, tp, func() { s.input.ToggleCtrl() })
			s.keyCap(c.Key("alt"), "Alt", 1.15, true, s.input.AltLatched, tp, func() { s.input.ToggleAlt() })
			s.keyCap(c.Key("ctrl-c"), "^C", 1.1, true, false, tp, func() { s.sendBytes([]byte{0x03}) })
			s.keyCap(c.Key("space"), "Space", 3.4, false, false, tp, func() { s.sendBytes(s.input.EncodeText(" ")) })
			s.keyCap(c.Key("left"), "←", 1.15, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyLeft, snap.AppCursor)) })
			s.keyCap(c.Key("down"), "↓", 1.15, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyDown, snap.AppCursor)) })
			s.keyCap(c.Key("right"), "→", 1.15, true, false, tp, func() { s.sendBytes(s.input.EncodeSpecial(terminalvt.KeyRight, snap.AppCursor)) })
		})
	})
}

func (s *mobileTerminalSession) drawRuneRow(c *ui.Context, tp terminalDockPalette, pairs [][2]string, trailing func()) {
	ui.Row(c).FillWidth().Gap(3.5).Children(func() {
		for _, pair := range pairs {
			lower, shifted := pair[0], pair[1]
			shown := lower
			if s.input.ShiftLatched {
				shown = shifted
			}
			s.keyCap(c.Key(lower), shown, 1, false, false, tp, func() {
				s.sendBytes(s.input.EncodeKeyRune(lower, shifted))
			})
		}
		if trailing != nil {
			trailing()
		}
	})
}

func (s *mobileTerminalSession) keyCap(c *ui.Context, title string, weight float32, modifier, active bool, tp terminalDockPalette, onClick func()) {
	bg := tp.keyBG
	if modifier {
		bg = tp.modKeyBG
	}
	ink := tp.ink
	if active {
		bg = tp.activeBG
		ink = tp.activeInk
	}
	btn := mobileButton(c, title, onClick).KeepFocus().Grow(weight).Basis(0).MinWidth(0).Height(34).
		Radius(6).Background(bg).AlignItems(ui.Center).Justify(ui.Center)
	btn.Children(func() {
		t := oneLine(c, title, 12, ink)
		if active {
			t.Bold()
		}
	})
}

func (s *mobileTerminalSession) encodeTextKey(k ui.TextKey, appCursor bool) []byte {
	ctrl := k.Mods&ui.Ctrl != 0 || s.input.CtrlLatched
	alt := k.Mods&ui.Alt != 0 || s.input.AltLatched
	shift := k.Mods&ui.Shift != 0 || s.input.ShiftLatched

	sendSpecial := func(sk terminalvt.SpecialKey) []byte {
		s.input.ClearModifiers()
		return terminalvt.EncodeSpecialKey(sk, ctrl, alt, shift, appCursor)
	}
	switch k.Key {
	case ui.KeyEnter:
		return sendSpecial(terminalvt.KeyEnter)
	case ui.KeyBackspace:
		return sendSpecial(terminalvt.KeyBackspace)
	case ui.KeyDelete:
		return sendSpecial(terminalvt.KeyDelete)
	case ui.KeyTab:
		return sendSpecial(terminalvt.KeyTab)
	case ui.KeyEscape:
		return sendSpecial(terminalvt.KeyEsc)
	case ui.KeyUp:
		return sendSpecial(terminalvt.KeyUp)
	case ui.KeyDown:
		return sendSpecial(terminalvt.KeyDown)
	case ui.KeyLeft:
		return sendSpecial(terminalvt.KeyLeft)
	case ui.KeyRight:
		return sendSpecial(terminalvt.KeyRight)
	case ui.KeyHome:
		return sendSpecial(terminalvt.KeyHome)
	case ui.KeyEnd:
		return sendSpecial(terminalvt.KeyEnd)
	case ui.KeyPageUp:
		return sendSpecial(terminalvt.KeyPageUp)
	case ui.KeyPageDown:
		return sendSpecial(terminalvt.KeyPageDown)
	case ui.KeyF1:
		return sendSpecial(terminalvt.KeyF1)
	case ui.KeyF2:
		return sendSpecial(terminalvt.KeyF2)
	case ui.KeyF3:
		return sendSpecial(terminalvt.KeyF3)
	case ui.KeyF4:
		return sendSpecial(terminalvt.KeyF4)
	case ui.KeyF5:
		return sendSpecial(terminalvt.KeyF5)
	case ui.KeyF6:
		return sendSpecial(terminalvt.KeyF6)
	case ui.KeyF7:
		return sendSpecial(terminalvt.KeyF7)
	case ui.KeyF8:
		return sendSpecial(terminalvt.KeyF8)
	case ui.KeyF9:
		return sendSpecial(terminalvt.KeyF9)
	case ui.KeyF10:
		return sendSpecial(terminalvt.KeyF10)
	case ui.KeyF11:
		return sendSpecial(terminalvt.KeyF11)
	case ui.KeyF12:
		return sendSpecial(terminalvt.KeyF12)
	}
	// Hardware keyboard Ctrl+A..Z shortcut passthrough.
	if ctrl && k.Key >= ui.KeyA && k.Key <= ui.KeyZ {
		ch := string(rune('a' + (k.Key - ui.KeyA)))
		s.input.ClearModifiers()
		return terminalvt.EncodeTextWithModifiers(ch, true, alt)
	}
	return nil
}
